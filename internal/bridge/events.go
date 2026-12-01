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
	"fmt"
	"log/slog"
	"strconv"

	"github.com/cybergarage/go-matter/matter/datamodel/command"
	"github.com/cybergarage/go-matter/matter/device"
	"github.com/cybergarage/go-matter/matter/protocol/im"
	"github.com/cybergarage/homewire/internal/hub"
)

// Emit emits on the bridge the events a shown node emitted, such as a
// switch's InitialPress, on the node's endpoint's bridged endpoint, for
// the ecosystems which subscribe to them. A fabric-sensitive event, which
// belongs to the hub's fabric, is not.
func (b *Bridge) Emit(nodeID uint64, events []hub.Event) {
	b.mutex.Lock()
	shown, ok := b.shown[nodeID]
	b.mutex.Unlock()
	if !ok {
		return
	}
	for _, e := range events {
		ep, ok := shown.endpoints[e.Endpoint]
		if !ok {
			continue
		}
		if err := b.emit(ep, e); err != nil {
			slog.Debug("bridge: an event is not relayed", "node", nodeIDKey(nodeID), "endpoint", e.Endpoint,
				"cluster", e.Cluster, "event", e.Event, "error", err)
		}
	}
}

func (b *Bridge) emit(ep *device.Endpoint, e hub.Event) error {
	c, ok := ep.ClusterByID(im.ClusterID(e.Cluster))
	if !ok {
		return fmt.Errorf("the cluster 0x%04X is not shown", e.Cluster)
	}
	for _, def := range c.Definition().Definition.NamedChildren("event") {
		code, err := strconv.ParseUint(def.Property("code"), 0, 32)
		if err != nil || uint32(code) != e.Event {
			continue
		}
		if def.Property("isFabricSensitive") == "true" {
			return fmt.Errorf("the event is the hub fabric's")
		}
		break
	}
	f, err := command.EventField(b.catalog, im.ClusterID(e.Cluster), im.EventID(e.Event))
	if err != nil {
		return err
	}
	data := e.Data
	if data == nil {
		data = map[string]any{}
	}
	v, err := fieldValue(f, data)
	if err != nil {
		return err
	}
	fields, _ := v.(device.Fields)
	_, err = c.Emit(f.Name, fields)
	return err
}
