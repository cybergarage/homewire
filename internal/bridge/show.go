// Copyright (C) 2026 The homewire Authors. All rights reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//    http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package bridge

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/cybergarage/go-matter/matter/device"
	"github.com/cybergarage/go-matter/matter/protocol/im"
	"github.com/cybergarage/homewire/internal/hub"
)

// Relay carries a command an ecosystem sent to an endpoint of a bridged
// device on to the device: the node, and the node's endpoint.
type Relay func(nodeID uint64, endpoint uint16, c *device.Cluster, req *device.CommandRequest) im.CommandResult

// Exposed reports whether the bridge shows a node, as SetExposed set it.
func (b *Bridge) Exposed(nodeID uint64) bool {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	rec, ok := b.devices.Nodes[nodeIDKey(nodeID)]
	return ok && rec.Exposed
}

// SetExposed sets whether the bridge shows a node, and keeps it. Showing
// it builds its endpoints from n, the node's state in the hub, or leaves
// them until Show when the hub has not read it yet; hiding it removes
// them.
func (b *Bridge) SetExposed(n hub.Node, exposed bool) error {
	b.mutex.Lock()
	rec := b.devices.record(n.ID)
	rec.Exposed = exposed
	err := b.devices.save()
	b.mutex.Unlock()
	if err != nil {
		return err
	}
	if !exposed {
		return b.Hide(n.ID)
	}
	if err := b.Show(n); err != nil && !errors.Is(err, ErrNotReady) {
		return err
	}
	return nil
}

// Forget hides a node and forgets it, with the endpoints it had: for a
// node removed from the hub.
func (b *Bridge) Forget(nodeID uint64) error {
	err := b.Hide(nodeID)
	b.mutex.Lock()
	defer b.mutex.Unlock()
	delete(b.devices.Nodes, nodeIDKey(nodeID))
	return errors.Join(err, b.devices.save())
}

// Show builds the endpoints of a node the bridge is to show, from its
// state in the hub, unless they are there already: a Bridged Node under
// the Aggregator with the node's Bridged Device Basic Information, and
// the node's endpoints with their device types and server clusters, and
// the values the hub has. A node of one top-level endpoint is shown on
// its Bridged Node, the endpoints under it under that; a node of several
// on endpoints under a Bridged Node of their own (Device Library 2.5.6).
// It returns ErrNotReady for a node the hub has not read yet.
func (b *Bridge) Show(n hub.Node) error {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	rec, ok := b.devices.Nodes[nodeIDKey(n.ID)]
	if !ok || !rec.Exposed {
		return nil
	}
	if _, shown := b.shown[n.ID]; shown {
		return nil
	}
	attrs := attributesOf(n)
	endpoints, err := shapeOf(attrs)
	if err != nil {
		return err
	}
	parents := parentsOf(endpoints)
	var top []uint16
	for id := range endpoints {
		if _, has := parents[id]; !has {
			top = append(top, id)
		}
	}
	slices.Sort(top)
	if len(top) == 0 {
		return fmt.Errorf("node %016X: %w: it has no endpoint but 0", n.ID, ErrNotReady)
	}

	// The bridge's endpoints, kept across restarts.
	number := func(key string) (im.EndpointID, error) {
		if id, ok := rec.Endpoints[key]; ok {
			return im.EndpointID(id), nil
		}
		id, err := b.dev.NewEndpointID()
		if err != nil {
			return 0, err
		}
		rec.Endpoints[key] = uint16(id)
		return id, nil
	}
	shown := &shownNode{bridged: nil, endpoints: map[uint16]*device.Endpoint{}}
	relay := func(endpoint uint16) device.EndpointCommandHandler {
		return func(c *device.Cluster, req *device.CommandRequest) im.CommandResult {
			if b.relay == nil {
				return im.CommandStatus(im.StatusFailure)
			}
			return b.relay(n.ID, endpoint, c, req)
		}
	}
	add := func(parent *device.Endpoint, real *realEndpoint) (*device.Endpoint, error) {
		id, err := number(endpointKey(real.id))
		if err != nil {
			return nil, err
		}
		ep, err := parent.AddEndpoint(id, real.deviceTypes...)
		if err != nil {
			return nil, err
		}
		return ep, b.addClusters(n.ID, ep, real, relay(real.id))
	}
	var addUnder func(parent *device.Endpoint, id uint16) error
	addUnder = func(parent *device.Endpoint, id uint16) error {
		children := []uint16{}
		for child, p := range parents {
			if p == id {
				children = append(children, child)
			}
		}
		slices.Sort(children)
		for _, child := range children {
			ep, err := add(parent, endpoints[child])
			if err != nil {
				return err
			}
			shown.endpoints[child] = ep
			if err := addUnder(ep, child); err != nil {
				return err
			}
		}
		return nil
	}

	info := infoOf(attrs)
	build := func() error {
		if len(top) == 1 {
			real := endpoints[top[0]]
			id, err := number(endpointKey(real.id))
			if err != nil {
				return err
			}
			node, err := b.aggregator.AddBridgedNode(id, info, real.deviceTypes...)
			if err != nil {
				return err
			}
			shown.bridged = node
			shown.endpoints[real.id] = node.Endpoint
			if err := b.addClusters(n.ID, node.Endpoint, real, relay(real.id)); err != nil {
				return err
			}
			return addUnder(node.Endpoint, real.id)
		}
		id, err := number(nodeKey)
		if err != nil {
			return err
		}
		node, err := b.aggregator.AddBridgedNode(id, info)
		if err != nil {
			return err
		}
		shown.bridged = node
		for _, t := range top {
			ep, err := add(node.Endpoint, endpoints[t])
			if err != nil {
				return err
			}
			shown.endpoints[t] = ep
			if err := addUnder(ep, t); err != nil {
				return err
			}
		}
		return nil
	}
	err = build()
	if saveErr := b.devices.save(); saveErr != nil && err == nil {
		err = saveErr
	}
	if err != nil {
		if shown.bridged != nil {
			_ = b.dev.RemoveEndpoint(shown.bridged.ID())
		}
		return fmt.Errorf("show node %016X: %w", n.ID, err)
	}
	b.shown[n.ID] = shown
	for _, a := range n.Attributes {
		if a.Status != nil {
			continue
		}
		if ep, ok := shown.endpoints[a.Endpoint]; ok {
			if err := b.setAttribute(ep, a.AttributePath, a.Value); err != nil {
				slog.Debug("bridge: an attribute is not shown", "node", nodeIDKey(n.ID), "endpoint", a.Endpoint, "cluster", a.Cluster, "attribute", a.Attribute, "error", err)
			}
		}
	}
	slog.Info("bridge: showing a device", "node", nodeIDKey(n.ID), "endpoint", shown.bridged.ID())
	return nil
}

// addClusters adds the server clusters of a node's endpoint to the
// bridge's endpoint.
func (b *Bridge) addClusters(nodeID uint64, ep *device.Endpoint, real *realEndpoint, h device.EndpointCommandHandler) error {
	omitted, err := ep.AddClustersFrom(real.clusters, h)
	for _, o := range omitted {
		slog.Debug("bridge: not shown", "node", nodeIDKey(nodeID), "endpoint", real.id, "element", o.String())
	}
	return err
}

// Hide removes the endpoints of a node the bridge shows; the node keeps
// its numbers for when it is shown again.
func (b *Bridge) Hide(nodeID uint64) error {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	shown, ok := b.shown[nodeID]
	if !ok {
		return nil
	}
	delete(b.shown, nodeID)
	return b.dev.RemoveEndpoint(shown.bridged.ID())
}

// Shown returns the Bridged Node of a node the bridge shows.
func (b *Bridge) Shown(nodeID uint64) (*device.BridgedNode, bool) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	shown, ok := b.shown[nodeID]
	if !ok {
		return nil, false
	}
	return shown.bridged, true
}

// Update sets the attributes of a node the bridge shows to the values the
// hub received.
func (b *Bridge) Update(nodeID uint64, attrs []hub.Attribute) {
	b.mutex.Lock()
	shown, ok := b.shown[nodeID]
	b.mutex.Unlock()
	if !ok {
		return
	}
	for _, a := range attrs {
		if a.Status != nil {
			continue
		}
		if ep, ok := shown.endpoints[a.Endpoint]; ok {
			if err := b.setAttribute(ep, a.AttributePath, a.Value); err != nil {
				slog.Debug("bridge: an attribute is not shown", "node", nodeIDKey(nodeID), "endpoint", a.Endpoint, "cluster", a.Cluster, "attribute", a.Attribute, "error", err)
			}
		}
	}
}
