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

package hub

import (
	"context"
	"fmt"

	"github.com/cybergarage/go-matter/matter/encoding/tlv"
)

// session returns the session the hub keeps with a node.
func (h *Hub) session(nodeID uint64) (Session, error) {
	h.mu.Lock()
	w, ok := h.nodes[nodeID]
	h.mu.Unlock()
	if !ok {
		return nil, ErrUnknownNode
	}
	sess := w.currentSession()
	if sess == nil {
		return nil, ErrNodeOffline
	}
	return sess, nil
}

// RelayCommand invokes a command on a node with fields encoded already,
// such as those an ecosystem sent the bridge, and returns the node's
// answer whole, for the bridge to answer with. It returns ErrUnknownNode
// or ErrNodeOffline when the hub cannot reach the node.
func (h *Hub) RelayCommand(ctx context.Context, nodeID uint64, endpoint uint16, cluster, command uint32, fields []byte, timed bool) (InvokeResult, error) {
	sess, err := h.session(nodeID)
	if err != nil {
		return InvokeResult{}, err
	}
	res, err := sess.InvokeCommand(ctx, endpoint, cluster, command, fields, timed)
	if err != nil {
		return InvokeResult{}, err
	}
	h.log.Debug("command relayed", "node", hexID(nodeID), "endpoint", endpoint,
		"cluster", fmt.Sprintf("0x%04X", cluster), "command", fmt.Sprintf("0x%02X", command), "status", res.Status.IMStatus)
	return res, nil
}

// RelayWrite writes an attribute of a node, such as one an ecosystem
// wrote on the bridge, and returns the status the node answered with.
func (h *Hub) RelayWrite(ctx context.Context, nodeID uint64, path AttributePath, encode func(enc tlv.Encoder, tag tlv.Tag) error) (InvokeStatus, error) {
	sess, err := h.session(nodeID)
	if err != nil {
		return InvokeStatus{}, err
	}
	return sess.WriteAttribute(ctx, path, encode)
}
