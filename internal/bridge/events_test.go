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
	"testing"

	"github.com/cybergarage/homewire/internal/hub"
)

const switchCluster = 0x003B

// switchNode returns a node with a momentary Generic Switch on endpoint 1.
func switchNode(id uint64) hub.Node {
	attrs := map[hub.AttributePath]any{
		path(0, descriptorCluster, partsListAttribute): uints(1),
		path(0, basicInformationCluster, 0x0001):       "Acme",
		path(0, basicInformationCluster, 0x0002):       uint64(0xFFF1),
		path(0, basicInformationCluster, 0x0003):       "Button",
		path(0, basicInformationCluster, 0x0012):       "uid-button",
	}
	attrs[path(1, descriptorCluster, deviceTypeListAttribute)] = deviceTypes(0x000F, 3)
	attrs[path(1, descriptorCluster, serverListAttribute)] = uints(identifyCluster, switchCluster, descriptorCluster)
	attrs[path(1, descriptorCluster, partsListAttribute)] = uints()
	attrs[path(1, identifyCluster, featureMapAttribute)] = uint64(0)
	attrs[path(1, identifyCluster, attributeListAttribute)] = uints(0, 1, 0xFFFC, 0xFFFD)
	attrs[path(1, identifyCluster, acceptedCommandsAttribute)] = uints(0)
	attrs[path(1, identifyCluster, 0)] = uint64(0)
	attrs[path(1, identifyCluster, 1)] = uint64(2)
	attrs[path(1, switchCluster, featureMapAttribute)] = uint64(2)
	attrs[path(1, switchCluster, attributeListAttribute)] = uints(0, 1, 0xFFFC, 0xFFFD)
	attrs[path(1, switchCluster, 0)] = uint64(2)
	attrs[path(1, switchCluster, 1)] = uint64(0)
	return node(id, attrs)
}

func TestEmitRelaysEvents(t *testing.T) {
	b := newBridge(t, t.TempDir(), nil)
	n := switchNode(0x72)
	if err := b.SetExposed(n, true); err != nil {
		t.Fatal(err)
	}
	ep := b.shown[n.ID].endpoints[1]
	if ep == nil {
		t.Fatal("the switch is not shown")
	}
	// InitialPress (0x01) with NewPosition (0).
	if err := b.emit(ep, hub.Event{Endpoint: 1, Cluster: switchCluster, Event: 0x01, Data: map[string]any{"0": uint64(1)}}); err != nil {
		t.Fatal(err)
	}
	// An event of a cluster which is not shown, or which is not known.
	if err := b.emit(ep, hub.Event{Endpoint: 1, Cluster: onOffCluster, Event: 0x00}); err == nil {
		t.Error("an event of a cluster not shown is relayed")
	}
	if err := b.emit(ep, hub.Event{Endpoint: 1, Cluster: switchCluster, Event: 0x7F}); err == nil {
		t.Error("an unknown event is relayed")
	}
	// A node or endpoint not shown is ignored.
	b.Emit(0x99, []hub.Event{{Endpoint: 1, Cluster: switchCluster, Event: 0x01}})
	b.Emit(n.ID, []hub.Event{{Endpoint: 5, Cluster: switchCluster, Event: 0x01}})
}
