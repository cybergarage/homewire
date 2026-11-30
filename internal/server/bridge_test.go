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

package server

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"

	"github.com/cybergarage/homewire/internal/auth"
	"github.com/cybergarage/homewire/internal/bridge"
	"github.com/cybergarage/homewire/internal/hub"
)

type fakeBridge struct {
	mu        sync.Mutex
	status    bridge.Status
	exposed   map[uint64]bool
	windowErr error
	removed   []uint8
	removeErr error
}

func (b *fakeBridge) Status() (bridge.Status, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.status, nil
}

func (b *fakeBridge) SetExposed(n hub.Node, exposed bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.exposed[n.ID] = exposed
	return nil
}

func (b *fakeBridge) OpenPairingWindow() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.windowErr != nil {
		return b.windowErr
	}
	b.status.CommissioningWindowOpen = true
	return nil
}

func (b *fakeBridge) ClosePairingWindow() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.status.CommissioningWindowOpen = false
	return nil
}

func (b *fakeBridge) RemoveEcosystem(index uint8) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.removed = append(b.removed, index)
	return b.removeErr
}

func decodeBody(t *testing.T, res *http.Response) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	return body
}

var authorized = map[string]string{"Authorization": "Bearer " + testToken}

func bridgeServer(b BridgeState) *Server {
	return New(Config{
		Auth:         auth.NewAuthenticator(testToken, true),
		AllowedHosts: nil,
		Hub:          &fakeHub{fabric: hub.Fabric{FabricID: 1}, nodes: []hub.Node{{ID: 0x11, Status: hub.StatusOnline}}},
		Bridge:       b,
	})
}

func TestBridgeAPI(t *testing.T) {
	// Without the bridge.
	res := do(newServer(false), call{method: "GET", path: "/api/v1/bridge"})
	if body := decodeBody(t, res); res.StatusCode != http.StatusOK || body["enabled"] != false || body["manualCode"] != nil {
		t.Fatalf("GET /api/v1/bridge without the bridge = %d %v", res.StatusCode, body)
	}
	for _, c := range []call{
		{method: "POST", path: "/api/v1/bridge/window"},
		{method: "DELETE", path: "/api/v1/bridge/ecosystems/1"},
		{method: "PUT", path: "/api/v1/nodes/0000000000000011/bridge", body: `{"exposed": true}`},
	} {
		if res := do(newServer(false), c); res.StatusCode != http.StatusConflict || errorCode(t, res) != "bridge_disabled" {
			t.Errorf("%s %s without the bridge: %d", c.method, c.path, res.StatusCode)
		}
	}

	b := &fakeBridge{
		status: bridge.Status{
			Port: 5540, CommissioningWindowOpen: false, ManualCode: "34970112332", QRCode: "MT:Y.K90AFN00KA0648G00",
			Ecosystems: []bridge.Ecosystem{{Index: 1, VendorID: 0x6006, Name: "Google Home"}},
			Exposed:    []string{"0000000000000011"},
		},
		exposed: map[uint64]bool{},
	}
	s := bridgeServer(b)
	if res := do(s, call{method: "GET", path: "/api/v1/bridge"}); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /api/v1/bridge without the token: status %d", res.StatusCode)
	}
	res = do(s, call{method: "GET", path: "/api/v1/bridge", headers: authorized})
	if res.StatusCode != http.StatusOK || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("status %d, Cache-Control %q", res.StatusCode, res.Header.Get("Cache-Control"))
	}
	body := decodeBody(t, res)
	ecosystems, _ := body["ecosystems"].([]any)
	if body["enabled"] != true || body["port"] != float64(5540) || body["manualCode"] != "34970112332" || len(ecosystems) != 1 || ecosystems[0].(map[string]any)["name"] != "Google Home" {
		t.Fatalf("GET /api/v1/bridge = %v", body)
	}

	// The pairing window.
	res = do(s, call{method: "POST", path: "/api/v1/bridge/window", headers: authorized})
	if body := decodeBody(t, res); res.StatusCode != http.StatusOK || body["commissioningWindowOpen"] != true {
		t.Fatalf("POST /api/v1/bridge/window = %d %v", res.StatusCode, body)
	}
	b.windowErr = bridge.ErrWindowOpen
	if res := do(s, call{method: "POST", path: "/api/v1/bridge/window", headers: authorized}); res.StatusCode != http.StatusConflict || errorCode(t, res) != "busy" {
		t.Fatalf("opening an open window: %d", res.StatusCode)
	}
	if res := do(s, call{method: "DELETE", path: "/api/v1/bridge/window", headers: authorized}); res.StatusCode != http.StatusNoContent || b.status.CommissioningWindowOpen {
		t.Fatalf("DELETE /api/v1/bridge/window: %d", res.StatusCode)
	}

	// Removing an ecosystem.
	if res := do(s, call{method: "DELETE", path: "/api/v1/bridge/ecosystems/1", headers: authorized}); res.StatusCode != http.StatusNoContent || len(b.removed) != 1 || b.removed[0] != 1 {
		t.Fatalf("DELETE an ecosystem: %d, %v", res.StatusCode, b.removed)
	}
	b.removeErr = bridge.ErrNoFabric
	if res := do(s, call{method: "DELETE", path: "/api/v1/bridge/ecosystems/7", headers: authorized}); res.StatusCode != http.StatusNotFound {
		t.Fatalf("DELETE an ecosystem the bridge is not on: %d", res.StatusCode)
	}
	if res := do(s, call{method: "DELETE", path: "/api/v1/bridge/ecosystems/x", headers: authorized}); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("DELETE an ecosystem x: %d", res.StatusCode)
	}

	// Showing a node.
	res = do(s, call{method: "PUT", path: "/api/v1/nodes/0000000000000011/bridge", body: `{"exposed": true}`, headers: authorized})
	if res.StatusCode != http.StatusOK || !b.exposed[0x11] {
		t.Fatalf("PUT exposed: %d, %v", res.StatusCode, b.exposed)
	}
	if res := do(s, call{method: "PUT", path: "/api/v1/nodes/0000000000000011/bridge", body: `{}`, headers: authorized}); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("PUT without exposed: %d", res.StatusCode)
	}
	if res := do(s, call{method: "PUT", path: "/api/v1/nodes/0000000000000099/bridge", body: `{"exposed": true}`, headers: authorized}); res.StatusCode != http.StatusNotFound {
		t.Fatalf("PUT exposed of an unknown node: %d", res.StatusCode)
	}
}
