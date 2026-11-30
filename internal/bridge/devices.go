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
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
)

const devicesFileName = "devices.json"

// nodeKey is the key of the node within the bridge's own endpoints
// record: the endpoint of a Bridged Node which carries no endpoint of the
// device itself, for a device of several top-level endpoints.
const nodeKey = "node"

// deviceRecord is what the bridge keeps of a node of the hub: whether it
// shows it, and the endpoints it gave its endpoints, so that a node keeps
// its numbers across restarts and when it is hidden and shown again.
type deviceRecord struct {
	Exposed bool `json:"exposed"`
	// Endpoints are the bridge's endpoints by the node's endpoint, in
	// decimal, or by nodeKey.
	Endpoints map[string]uint16 `json:"endpoints"`
}

// devices is the record of the nodes, kept in a file of the bridge's
// directory.
type devices struct {
	path  string
	Nodes map[string]*deviceRecord `json:"nodes"`
}

func nodeIDKey(id uint64) string {
	return fmt.Sprintf("%016X", id)
}

func loadDevices(path string) (*devices, error) {
	d := &devices{path: path, Nodes: map[string]*deviceRecord{}}
	b, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return d, nil
	case err != nil:
		return nil, err
	}
	if err := json.Unmarshal(b, d); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if d.Nodes == nil {
		d.Nodes = map[string]*deviceRecord{}
	}
	return d, nil
}

func (d *devices) save() error {
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	tmp := d.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, d.path)
}

// record returns the record of a node, made if it has none.
func (d *devices) record(nodeID uint64) *deviceRecord {
	key := nodeIDKey(nodeID)
	rec, ok := d.Nodes[key]
	if !ok {
		rec = &deviceRecord{Exposed: false, Endpoints: map[string]uint16{}}
		d.Nodes[key] = rec
	}
	if rec.Endpoints == nil {
		rec.Endpoints = map[string]uint16{}
	}
	return rec
}

func endpointKey(endpoint uint16) string {
	return strconv.Itoa(int(endpoint))
}
