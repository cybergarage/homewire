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
	"slices"
	"testing"

	"github.com/cybergarage/go-matter/matter/device"
	"github.com/cybergarage/go-matter/matter/protocol/im"
	"github.com/cybergarage/homewire/internal/hub"
)

const (
	onOffCluster    = 0x0006
	identifyCluster = 0x0003
	groupsCluster   = 0x0004
)

// node returns the state of a node with the attributes given by path.
func node(id uint64, attrs map[hub.AttributePath]any) hub.Node {
	n := hub.Node{ID: id, Status: hub.StatusOnline}
	for p, v := range attrs {
		n.Attributes = append(n.Attributes, hub.Attribute{AttributePath: p, Value: v})
	}
	return n
}

func path(endpoint uint16, cluster, attribute uint32) hub.AttributePath {
	return hub.AttributePath{Endpoint: endpoint, Cluster: cluster, Attribute: attribute}
}

func deviceTypes(pairs ...uint64) []any {
	var list []any
	for i := 0; i < len(pairs); i += 2 {
		list = append(list, map[string]any{"0": pairs[i], "1": pairs[i+1]})
	}
	return list
}

func uints(ns ...uint64) []any {
	list := make([]any, len(ns))
	for i, n := range ns {
		list[i] = n
	}
	return list
}

// onOffEndpoint adds the attributes of an On/Off endpoint of a device type.
func onOffEndpoint(attrs map[hub.AttributePath]any, ep uint16, deviceType uint64, parts ...uint64) {
	attrs[path(ep, descriptorCluster, deviceTypeListAttribute)] = deviceTypes(deviceType, 3)
	attrs[path(ep, descriptorCluster, serverListAttribute)] = uints(identifyCluster, groupsCluster, onOffCluster, descriptorCluster)
	attrs[path(ep, descriptorCluster, partsListAttribute)] = uints(parts...)
	attrs[path(ep, identifyCluster, featureMapAttribute)] = uint64(0)
	attrs[path(ep, identifyCluster, attributeListAttribute)] = uints(0, 1, 0xFFFC, 0xFFFD)
	attrs[path(ep, identifyCluster, acceptedCommandsAttribute)] = uints(0)
	attrs[path(ep, identifyCluster, 0)] = uint64(0)
	attrs[path(ep, identifyCluster, 1)] = uint64(2)
	attrs[path(ep, groupsCluster, attributeListAttribute)] = uints(0)
	attrs[path(ep, onOffCluster, featureMapAttribute)] = uint64(1)
	attrs[path(ep, onOffCluster, attributeListAttribute)] = uints(0, 0x4000, 0x4001, 0x4002, 0x4003, 0xFFFC, 0xFFFD)
	attrs[path(ep, onOffCluster, acceptedCommandsAttribute)] = uints(0, 1, 2)
	attrs[path(ep, onOffCluster, 0)] = true
	attrs[path(ep, onOffCluster, 0x4003)] = nil
}

func lightNode(id uint64) hub.Node {
	attrs := map[hub.AttributePath]any{
		path(0, descriptorCluster, partsListAttribute): uints(1),
		path(0, basicInformationCluster, 0x0001):       "Acme",
		path(0, basicInformationCluster, 0x0002):       uint64(0xFFF1),
		path(0, basicInformationCluster, 0x0003):       "Bulb",
		path(0, basicInformationCluster, 0x0012):       "uid-bulb",
	}
	onOffEndpoint(attrs, 1, 0x0100)
	return node(id, attrs)
}

func newBridge(t *testing.T, dir string, relay Relay) *Bridge {
	t.Helper()
	b, err := New(Config{DataDir: dir, Address: ":0", Relay: relay})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func onOffOf(t *testing.T, ep *device.Endpoint) any {
	t.Helper()
	c, ok := ep.ClusterByID(onOffCluster)
	if !ok {
		t.Fatal("no On/Off")
	}
	v, err := c.Get("OnOff")
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestShowALight(t *testing.T) {
	dir := t.TempDir()
	var relayed []string
	b := newBridge(t, dir, func(nodeID uint64, endpoint uint16, c *device.Cluster, req *device.CommandRequest) im.CommandResult {
		relayed = append(relayed, req.Name)
		return im.CommandStatus(im.StatusSuccess)
	})
	n := lightNode(0x11)
	if err := b.Show(n); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.Shown(n.ID); ok {
		t.Fatal("a node not exposed is shown")
	}
	if err := b.SetExposed(n, true); err != nil {
		t.Fatal(err)
	}
	if !b.Exposed(n.ID) {
		t.Fatal("not exposed")
	}
	bridged, ok := b.Shown(n.ID)
	if !ok {
		t.Fatal("not shown")
	}
	if bridged.ID() != 2 {
		t.Fatalf("the Bridged Node is endpoint %d, want 2", bridged.ID())
	}
	if p, ok := bridged.Parent(); !ok || p != aggregatorEndpoint {
		t.Fatalf("the Bridged Node's parent = %d, %v", p, ok)
	}
	if got := bridged.DeviceTypes(); !slices.Equal(got, []device.DeviceType{device.BridgedNodeDeviceType, {ID: 0x0100, Revision: 3}}) {
		t.Fatalf("device types = %v", got)
	}
	if v, _ := bridged.Info.Get("UniqueID"); v != "uid-bulb" {
		t.Fatalf("UniqueID = %#v", v)
	}
	if v, _ := bridged.Info.Get("ProductName"); v != "Bulb" {
		t.Fatalf("ProductName = %#v", v)
	}
	if v := onOffOf(t, bridged.Endpoint); v != true {
		t.Fatalf("OnOff = %#v", v)
	}
	if _, ok := bridged.ClusterByID(groupsCluster); ok {
		t.Fatal("Groups, whose groups are each fabric's, is shown")
	}
	if got := bridged.AcceptedCommands(onOffCluster); len(got) != 3 {
		t.Fatalf("On/Off AcceptedCommands = %v", got)
	}
	if _, ok := bridged.ClusterByID(identifyCluster); !ok {
		t.Fatal("no Identify")
	}

	// A report.
	b.Update(n.ID, []hub.Attribute{{AttributePath: path(1, onOffCluster, 0), Value: false}})
	if v := onOffOf(t, bridged.Endpoint); v != false {
		t.Fatalf("OnOff after a report = %#v", v)
	}

	// Hidden and shown again, on the same endpoint.
	if err := b.SetExposed(n, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.Shown(n.ID); ok {
		t.Fatal("a hidden node is shown")
	}
	if err := b.SetExposed(n, true); err != nil {
		t.Fatal(err)
	}
	if again, _ := b.Shown(n.ID); again.ID() != 2 {
		t.Fatalf("shown again on endpoint %d, want 2", again.ID())
	}

	// After a restart, the record says to show it, on the same endpoint.
	restarted := newBridge(t, dir, nil)
	if !restarted.Exposed(n.ID) {
		t.Fatal("the exposure is not kept")
	}
	if err := restarted.Show(n); err != nil {
		t.Fatal(err)
	}
	if again, _ := restarted.Shown(n.ID); again.ID() != 2 {
		t.Fatalf("shown after a restart on endpoint %d, want 2", again.ID())
	}

	// Forgotten: a node shown later gets a new endpoint.
	if err := restarted.Forget(n.ID); err != nil {
		t.Fatal(err)
	}
	if restarted.Exposed(n.ID) {
		t.Fatal("a forgotten node is exposed")
	}
	other := lightNode(0x22)
	if err := restarted.SetExposed(other, true); err != nil {
		t.Fatal(err)
	}
	if got, _ := restarted.Shown(other.ID); got.ID() == 2 {
		t.Fatal("endpoint 2 is given to another device")
	}
}

func TestShowComposedDevices(t *testing.T) {
	b := newBridge(t, t.TempDir(), nil)
	// A power strip: two plugs, each a top-level endpoint.
	attrs := map[hub.AttributePath]any{path(0, descriptorCluster, partsListAttribute): uints(1, 2)}
	onOffEndpoint(attrs, 1, 0x010A)
	onOffEndpoint(attrs, 2, 0x010A)
	strip := node(0x31, attrs)
	if err := b.SetExposed(strip, true); err != nil {
		t.Fatal(err)
	}
	bridged, ok := b.Shown(strip.ID)
	if !ok {
		t.Fatal("not shown")
	}
	if got := bridged.DeviceTypes(); !slices.Equal(got, []device.DeviceType{device.BridgedNodeDeviceType}) {
		t.Fatalf("the strip's Bridged Node is of %v", got)
	}
	shown := b.shown[strip.ID]
	for _, real := range []uint16{1, 2} {
		ep := shown.endpoints[real]
		if p, _ := ep.Parent(); p != bridged.ID() {
			t.Fatalf("plug %d is under %d", real, p)
		}
		if v := onOffOf(t, ep); v != true {
			t.Fatalf("plug %d OnOff = %#v", real, v)
		}
	}

	// A light with a part under it, listed by both endpoint 0 and 1.
	attrs = map[hub.AttributePath]any{path(0, descriptorCluster, partsListAttribute): uints(1, 2)}
	onOffEndpoint(attrs, 1, 0x0100, 2)
	onOffEndpoint(attrs, 2, 0x0100)
	lamp := node(0x32, attrs)
	if err := b.SetExposed(lamp, true); err != nil {
		t.Fatal(err)
	}
	lampNode, _ := b.Shown(lamp.ID)
	part := b.shown[lamp.ID].endpoints[2]
	if p, _ := part.Parent(); p != lampNode.ID() || b.shown[lamp.ID].endpoints[1] != lampNode.Endpoint {
		t.Fatalf("the part is under %d, the Bridged Node is %d", p, lampNode.ID())
	}
}

func TestShowANodeNotReadYet(t *testing.T) {
	b := newBridge(t, t.TempDir(), nil)
	n := hub.Node{ID: 0x41, Status: hub.StatusConnecting}
	if err := b.SetExposed(n, true); err != nil {
		t.Fatalf("exposing a node not read yet: %v", err)
	}
	if err := b.Show(n); !errors.Is(err, ErrNotReady) {
		t.Fatalf("Show = %v, want ErrNotReady", err)
	}
	if _, ok := b.Shown(n.ID); ok {
		t.Fatal("shown")
	}
	if err := b.Show(lightNode(0x41)); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.Shown(n.ID); !ok {
		t.Fatal("not shown once read")
	}
}

func TestFieldValue(t *testing.T) {
	b := newBridge(t, t.TempDir(), nil)
	n := lightNode(0x51)
	if err := b.SetExposed(n, true); err != nil {
		t.Fatal(err)
	}
	bridged, _ := b.Shown(n.ID)
	// A structure keyed by context tags, and octets in hexadecimal.
	if _, err := bridged.AddCluster("Fixed Label"); err != nil {
		t.Fatal(err)
	}
	labels := []any{map[string]any{"0": "room", "1": "kitchen"}}
	if err := b.setAttribute(bridged.Endpoint, path(1, 0x0040, 0), labels); err != nil {
		t.Fatal(err)
	}
	c, _ := bridged.ClusterByID(0x0040)
	v, _ := c.Get("LabelList")
	got, _ := v.([]any)
	if len(got) != 1 || got[0].(device.Fields)["Label"] != "room" || got[0].(device.Fields)["Value"] != "kitchen" {
		t.Fatalf("LabelList = %#v", v)
	}
}

// fakeHub is a NodeSource.
type fakeHub struct {
	nodes    map[uint64]hub.Node
	listener func(hub.Change)
}

func (h *fakeHub) Nodes() []hub.Node {
	var ns []hub.Node
	for _, n := range h.nodes {
		ns = append(ns, n)
	}
	return ns
}

func (h *fakeHub) Node(id uint64) (hub.Node, bool) {
	n, ok := h.nodes[id]
	return n, ok
}

func (h *fakeHub) Listen(fn func(hub.Change)) func() {
	h.listener = fn
	return func() { h.listener = nil }
}

func TestAttach(t *testing.T) {
	dir := t.TempDir()
	b := newBridge(t, dir, nil)
	shownAtStart, readLater := lightNode(0x61), lightNode(0x62)
	for _, n := range []hub.Node{shownAtStart, readLater} {
		if err := b.SetExposed(hub.Node{ID: n.ID}, true); err != nil {
			t.Fatal(err)
		}
	}
	h := &fakeHub{nodes: map[uint64]hub.Node{shownAtStart.ID: shownAtStart, readLater.ID: {ID: readLater.ID}, 0x63: lightNode(0x63)}}
	detach := b.Attach(h)
	if _, ok := b.Shown(shownAtStart.ID); !ok {
		t.Fatal("an exposed node the hub has read is not shown")
	}
	if _, ok := b.Shown(readLater.ID); ok {
		t.Fatal("a node the hub has not read is shown")
	}
	// The hub reads it.
	h.nodes[readLater.ID] = readLater
	h.listener(hub.Change{NodeID: readLater.ID, Kind: hub.ChangeAttributes, Priming: true, Attributes: readLater.Attributes})
	if _, ok := b.Shown(readLater.ID); !ok {
		t.Fatal("a node is not shown once the hub read it")
	}
	// A report of a shown node.
	h.listener(hub.Change{NodeID: shownAtStart.ID, Kind: hub.ChangeAttributes, Attributes: []hub.Attribute{{AttributePath: path(1, onOffCluster, 0), Value: false}}})
	bridged, _ := b.Shown(shownAtStart.ID)
	if v := onOffOf(t, bridged.Endpoint); v != false {
		t.Fatalf("OnOff = %#v", v)
	}
	// Node 0x63 is not exposed.
	h.listener(hub.Change{NodeID: 0x63, Kind: hub.ChangeAttributes})
	if _, ok := b.Shown(0x63); ok {
		t.Fatal("a node not exposed is shown")
	}
	// Removed from the hub.
	h.listener(hub.Change{NodeID: readLater.ID, Kind: hub.ChangeNodeRemoved})
	if _, ok := b.Shown(readLater.ID); ok || b.Exposed(readLater.ID) {
		t.Fatal("a removed node is still shown")
	}
	detach()
	if h.listener != nil {
		t.Fatal("not detached")
	}
}
