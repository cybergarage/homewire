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
	"context"
	"log/slog"
	"time"

	"github.com/cybergarage/go-matter/matter/datamodel/command"
	"github.com/cybergarage/go-matter/matter/device"
	"github.com/cybergarage/go-matter/matter/encoding/tlv"
	"github.com/cybergarage/go-matter/matter/protocol/im"
	"github.com/cybergarage/homewire/internal/hub"
)

const (
	// ResponseTimeout is how long the bridge waits for the device to
	// answer a command or a write it relays. The ecosystem waits for the
	// bridge's answer about 2 s beyond the round trip (the SDK's
	// kExpectedIMProcessingTime), so the bridge answers FAILURE before.
	ResponseTimeout = 1500 * time.Millisecond
	// unreachableAfter is how many relays in a row fail before the bridge
	// tells the ecosystems the device is unreachable: one late answer is
	// not enough, the spec letting Reachable be late or wrong at times.
	unreachableAfter = 3
)

// Relayer is what the bridge relays the ecosystems' commands and writes
// through: the hub, with its sessions with the devices.
type Relayer interface {
	RelayCommand(ctx context.Context, nodeID uint64, endpoint uint16, cluster, command uint32, fields []byte, timed bool) (hub.InvokeResult, error)
	RelayWrite(ctx context.Context, nodeID uint64, path hub.AttributePath, encode func(enc tlv.Encoder, tag tlv.Tag) error) (hub.InvokeStatus, error)
}

// commandFields returns the fields of a command an ecosystem sent, an
// anonymous structure, as the device is to be sent them: tagged
// ContextTag(1) (10.7.10. CommandDataIB).
func commandFields(data []byte) []byte {
	if len(data) == 0 || data[0] != 0x15 { // anonymous structure
		return nil
	}
	fields := make([]byte, 0, len(data)+1)
	fields = append(fields, 0x35, 0x01) // structure, context tag 1
	return append(fields, data[1:]...)
}

// relayCommand relays a command an ecosystem sent to an endpoint of a
// shown node, and answers with the device's answer.
func (b *Bridge) relayCommand(nodeID uint64, endpoint uint16, c *device.Cluster, req *device.CommandRequest) im.CommandResult {
	if b.relayer == nil {
		return im.CommandStatus(im.StatusFailure)
	}
	ctx, cancel := context.WithTimeout(context.Background(), ResponseTimeout)
	defer cancel()
	res, err := b.relayer.RelayCommand(ctx, nodeID, endpoint, uint32(c.ID()), uint32(req.Command), commandFields(req.Data), req.Timed)
	b.relayed(nodeID, err)
	if err != nil {
		slog.Debug("bridge: a command was not relayed", "node", nodeIDKey(nodeID), "endpoint", endpoint, "command", req.Name, "error", err)
		return im.CommandStatus(im.StatusFailure)
	}
	if res.Fields != nil {
		return im.CommandResponse(im.CommandID(res.CommandID), res.Fields)
	}
	if res.Status.ClusterStatus != 0 {
		return im.CommandClusterStatus(im.Status(res.Status.IMStatus), res.Status.ClusterStatus)
	}
	return im.CommandStatus(im.Status(res.Status.IMStatus))
}

// handleWrites relays the writes of the writable attributes of a shown
// endpoint's clusters to the device; the value is kept only when the
// device takes it.
func (b *Bridge) handleWrites(nodeID uint64, ep *device.Endpoint, real *realEndpoint) {
	for _, cd := range real.clusters {
		c, ok := ep.ClusterByID(cd.ID)
		if !ok {
			continue
		}
		def := c.Definition()
		for _, id := range cd.Attributes {
			a, ok := def.Attribute(id)
			if !ok || !a.Writable {
				continue
			}
			f, err := command.AttributeField(b.catalog, cd.ID, id)
			if err != nil || f.FabricScoped || (f.Elem != nil && f.Elem.FabricScoped) {
				continue
			}
			p := hub.AttributePath{Endpoint: real.id, Cluster: uint32(cd.ID), Attribute: uint32(id)}
			_ = c.HandleWrite(a.Name, func(_ *im.AttributeWriteRequest, v any) im.Status {
				return b.relayWrite(nodeID, p, f, v)
			})
		}
	}
}

func (b *Bridge) relayWrite(nodeID uint64, p hub.AttributePath, f command.Field, v any) im.Status {
	if b.relayer == nil {
		return im.StatusFailure
	}
	ctx, cancel := context.WithTimeout(context.Background(), ResponseTimeout)
	defer cancel()
	status, err := b.relayer.RelayWrite(ctx, nodeID, p, func(enc tlv.Encoder, tag tlv.Tag) error {
		return f.EncodeValue(enc, tag, v)
	})
	b.relayed(nodeID, err)
	if err != nil {
		slog.Debug("bridge: a write was not relayed", "node", nodeIDKey(nodeID), "endpoint", p.Endpoint, "cluster", p.Cluster, "attribute", p.Attribute, "error", err)
		return im.StatusFailure
	}
	return im.Status(status.IMStatus)
}

// relayed counts the relays to a node which failed in a row: past
// unreachableAfter, the node is unreachable until one succeeds.
func (b *Bridge) relayed(nodeID uint64, err error) {
	b.mutex.Lock()
	if err == nil {
		delete(b.failures, nodeID)
	} else {
		b.failures[nodeID]++
	}
	failures := b.failures[nodeID]
	b.mutex.Unlock()
	switch {
	case err == nil:
		b.setReachable(nodeID, true)
	case unreachableAfter <= failures:
		b.setReachable(nodeID, false)
	}
}

// setReachable sets the Reachable attribute of a shown node.
func (b *Bridge) setReachable(nodeID uint64, reachable bool) {
	node, ok := b.Shown(nodeID)
	if !ok {
		return
	}
	if err := node.SetReachable(reachable); err != nil {
		slog.Warn("bridge: setting Reachable", "node", nodeIDKey(nodeID), "error", err)
	}
}
