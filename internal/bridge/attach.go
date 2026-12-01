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
	"log/slog"

	"github.com/cybergarage/homewire/internal/hub"
)

// NodeSource is where the bridge reads the nodes it shows: the hub.
type NodeSource interface {
	Nodes() []hub.Node
	Node(id uint64) (hub.Node, bool)
	Listen(fn func(hub.Change)) (remove func())
}

// Attach keeps the bridge in step with the hub: it shows the nodes to be
// shown as soon as the hub has read them, sets their attributes as the
// hub receives them, and forgets the nodes removed from the hub. It
// returns a function which stops it.
func (b *Bridge) Attach(src NodeSource) (detach func()) {
	remove := src.Listen(func(c hub.Change) {
		switch c.Kind {
		case hub.ChangeAttributes:
			if !b.Exposed(c.NodeID) {
				return
			}
			if _, shown := b.Shown(c.NodeID); shown {
				b.Update(c.NodeID, c.Attributes)
				return
			}
			if n, ok := src.Node(c.NodeID); ok {
				b.show(n)
			}
		case hub.ChangeEvents:
			b.Emit(c.NodeID, c.Events)
		case hub.ChangeNodeRemoved:
			if err := b.Forget(c.NodeID); err != nil {
				slog.Warn("bridge: forgetting a removed device", "node", nodeIDKey(c.NodeID), "error", err)
			}
		case hub.ChangeStatus:
			// The hub's subscription tells best whether the device is
			// reachable: it is lost after the hub's own retries.
			switch c.Status {
			case hub.StatusOnline:
				b.setReachable(c.NodeID, true)
			case hub.StatusOffline:
				b.setReachable(c.NodeID, false)
			case hub.StatusConnecting:
			}
		case hub.ChangeNodeAdded, hub.ChangeCommissioning:
		}
	})
	for _, n := range src.Nodes() {
		if b.Exposed(n.ID) {
			b.show(n)
		}
	}
	return remove
}

func (b *Bridge) show(n hub.Node) {
	if err := b.Show(n); err != nil && !errors.Is(err, ErrNotReady) {
		slog.Warn("bridge: showing a device", "node", nodeIDKey(n.ID), "error", err)
	}
}
