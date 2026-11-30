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
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/cybergarage/go-matter/matter/datamodel/command"
	"github.com/cybergarage/go-matter/matter/device"
	"github.com/cybergarage/go-matter/matter/encoding/tlv"
	"github.com/cybergarage/go-matter/matter/protocol/im"
	"github.com/cybergarage/homewire/internal/hub"
)

// fakeRelayer answers the relays as told, and records them.
type fakeRelayer struct {
	mu       sync.Mutex
	result   hub.InvokeResult
	status   hub.InvokeStatus
	err      error
	block    bool
	commands []relayedCommand
	writes   [][]byte
}

type relayedCommand struct {
	nodeID           uint64
	endpoint         uint16
	cluster, command uint32
	fields           []byte
	timed            bool
}

func (r *fakeRelayer) RelayCommand(ctx context.Context, nodeID uint64, endpoint uint16, cluster, cmd uint32, fields []byte, timed bool) (hub.InvokeResult, error) {
	r.mu.Lock()
	r.commands = append(r.commands, relayedCommand{nodeID, endpoint, cluster, cmd, fields, timed})
	block, res, err := r.block, r.result, r.err
	r.mu.Unlock()
	if block {
		<-ctx.Done()
		return hub.InvokeResult{}, ctx.Err()
	}
	return res, err
}

func (r *fakeRelayer) RelayWrite(ctx context.Context, _ uint64, _ hub.AttributePath, encode func(enc tlv.Encoder, tag tlv.Tag) error) (hub.InvokeStatus, error) {
	enc := tlv.NewEncoder()
	if err := encode(enc, tlv.NewAnonymousTag()); err != nil {
		return hub.InvokeStatus{}, err
	}
	r.mu.Lock()
	r.writes = append(r.writes, enc.Bytes())
	status, err := r.status, r.err
	r.mu.Unlock()
	return status, err
}

// request returns a command an ecosystem sent, with its fields as the
// bridge's IM server hands them: an anonymous structure.
func request(cluster *device.Cluster, cmd im.CommandID, name string, fields func(enc tlv.Encoder)) *device.CommandRequest {
	enc := tlv.NewEncoder()
	enc.BeginStructure(tlv.NewAnonymousTag())
	if fields != nil {
		fields(enc)
	}
	_ = enc.EndContainer()
	return &device.CommandRequest{
		CommandRequest: &im.CommandRequest{Endpoint: 2, Cluster: cluster.ID(), Command: cmd, Data: enc.Bytes()},
		Name:           name,
		Fields:         device.Fields{},
	}
}

func shownLight(t *testing.T, relayer Relayer) (*Bridge, hub.Node, *device.BridgedNode, *device.Cluster) {
	t.Helper()
	b := newBridge(t, t.TempDir(), relayer)
	n := lightNode(0x71)
	if err := b.SetExposed(n, true); err != nil {
		t.Fatal(err)
	}
	bridged, _ := b.Shown(n.ID)
	c, _ := bridged.ClusterByID(onOffCluster)
	return b, n, bridged, c
}

func TestRelayCommands(t *testing.T) {
	r := &fakeRelayer{}
	b, n, _, c := shownLight(t, r)

	// A command, its fields as the device is to have them, and a status.
	identify, _ := b.shown[n.ID].endpoints[1].ClusterByID(identifyCluster)
	res := b.relayCommand(n.ID, 1, identify, request(identify, 0x00, "Identify", func(enc tlv.Encoder) { enc.PutUnsigned2(tlv.NewContextTag(0), 10) }))
	if res.Status != im.StatusSuccess || res.HasResponse {
		t.Fatalf("Identify = %+v", res)
	}
	got := r.commands[0]
	want := tlv.NewEncoder()
	want.BeginStructure(tlv.NewContextTag(1))
	want.PutUnsigned2(tlv.NewContextTag(0), 10)
	_ = want.EndContainer()
	if got.nodeID != n.ID || got.endpoint != 1 || got.cluster != identifyCluster || got.command != 0 || !bytes.Equal(got.fields, want.Bytes()) {
		t.Fatalf("relayed %+v, fields want %x", got, want.Bytes())
	}
	// A command without fields.
	r.result = hub.InvokeResult{Status: hub.InvokeStatus{IMStatus: uint8(im.StatusConstraintError), ClusterStatus: 0}}
	if res := b.relayCommand(n.ID, 1, c, &device.CommandRequest{CommandRequest: &im.CommandRequest{Command: 0x01}, Name: "On"}); res.Status != im.StatusConstraintError {
		t.Fatalf("On answered by the device with CONSTRAINT_ERROR = %+v", res)
	}
	if r.commands[1].fields != nil {
		t.Fatalf("the fields of On = %x", r.commands[1].fields)
	}
	// A response command.
	fields := []byte{0x35, 0x01, 0x24, 0x00, 0x00, 0x18}
	r.result = hub.InvokeResult{Status: hub.InvokeStatus{}, CommandID: 0x01, Fields: fields}
	if res := b.relayCommand(n.ID, 1, c, request(c, 0x02, "Toggle", nil)); !res.HasResponse || res.ResponseCommand != 0x01 || !bytes.Equal(res.Fields, fields) {
		t.Fatalf("a response = %+v", res)
	}
	// A cluster status.
	r.result = hub.InvokeResult{Status: hub.InvokeStatus{IMStatus: uint8(im.StatusFailure), ClusterStatus: 3}}
	if res := b.relayCommand(n.ID, 1, c, request(c, 0x02, "Toggle", nil)); res.Status != im.StatusFailure || res.ClusterStatus == nil || *res.ClusterStatus != 3 {
		t.Fatalf("a cluster status = %+v", res)
	}
	// Timed.
	req := request(c, 0x02, "Toggle", nil)
	req.Timed = true
	r.result = hub.InvokeResult{}
	b.relayCommand(n.ID, 1, c, req)
	if !r.commands[len(r.commands)-1].timed {
		t.Fatal("a timed command was relayed untimed")
	}
}

func TestRelayTimesOutAndReachable(t *testing.T) {
	r := &fakeRelayer{block: true}
	b, n, bridged, c := shownLight(t, r)
	if !bridged.Reachable() {
		t.Fatal("an online node starts unreachable")
	}
	start := time.Now()
	res := b.relayCommand(n.ID, 1, c, request(c, 0x02, "Toggle", nil))
	if elapsed := time.Since(start); res.Status != im.StatusFailure || elapsed < ResponseTimeout || 2*ResponseTimeout < elapsed {
		t.Fatalf("a device which does not answer: %+v after %v", res, elapsed)
	}
	// One late answer, or two, does not make it unreachable; three do.
	r.mu.Lock()
	r.block, r.err = false, hub.ErrNodeOffline
	r.mu.Unlock()
	b.relayCommand(n.ID, 1, c, request(c, 0x02, "Toggle", nil))
	if !bridged.Reachable() {
		t.Fatal("unreachable after two failures")
	}
	b.relayCommand(n.ID, 1, c, request(c, 0x02, "Toggle", nil))
	if bridged.Reachable() {
		t.Fatal("reachable after three failures in a row")
	}
	// One success makes it reachable again.
	r.mu.Lock()
	r.err = nil
	r.mu.Unlock()
	b.relayCommand(n.ID, 1, c, request(c, 0x02, "Toggle", nil))
	if !bridged.Reachable() {
		t.Fatal("unreachable after a success")
	}
	// The hub's status: offline, then online.
	h := &fakeHub{nodes: map[uint64]hub.Node{n.ID: n}}
	defer b.Attach(h)()
	h.listener(hub.Change{NodeID: n.ID, Kind: hub.ChangeStatus, Status: hub.StatusOffline})
	if bridged.Reachable() {
		t.Fatal("reachable while the hub has the node offline")
	}
	h.listener(hub.Change{NodeID: n.ID, Kind: hub.ChangeStatus, Status: hub.StatusOnline})
	if !bridged.Reachable() {
		t.Fatal("unreachable once the hub has the node online")
	}
}

func TestShowAnOfflineNodeUnreachable(t *testing.T) {
	b := newBridge(t, t.TempDir(), nil)
	n := lightNode(0x72)
	n.Status = hub.StatusOffline
	if err := b.SetExposed(n, true); err != nil {
		t.Fatal(err)
	}
	if bridged, _ := b.Shown(n.ID); bridged.Reachable() {
		t.Fatal("an offline node is shown reachable")
	}
}

func TestRelayWrites(t *testing.T) {
	r := &fakeRelayer{}
	b, n, _, _ := shownLight(t, r)
	f, err := command.AttributeField(b.catalog, onOffCluster, 0x4003) // StartUpOnOff
	if err != nil {
		t.Fatal(err)
	}
	p := hub.AttributePath{Endpoint: 1, Cluster: onOffCluster, Attribute: 0x4003}
	if s := b.relayWrite(n.ID, p, f, uint64(2)); s != im.StatusSuccess {
		t.Fatalf("write = %#x", uint8(s))
	}
	if len(r.writes) != 1 || !bytes.Equal(r.writes[0], []byte{0x04, 0x02}) {
		t.Fatalf("written %x", r.writes)
	}
	r.status = hub.InvokeStatus{IMStatus: uint8(im.StatusConstraintError)}
	if s := b.relayWrite(n.ID, p, f, uint64(2)); s != im.StatusConstraintError {
		t.Fatalf("a write the device refused = %#x", uint8(s))
	}
	r.err = errors.New("lost")
	if s := b.relayWrite(n.ID, p, f, uint64(2)); s != im.StatusFailure {
		t.Fatalf("a write not relayed = %#x", uint8(s))
	}
}
