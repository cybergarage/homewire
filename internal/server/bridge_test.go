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
	"testing"

	"github.com/cybergarage/homewire/internal/auth"
	"github.com/cybergarage/homewire/internal/bridge"
)

type fakeBridge struct{ status bridge.Status }

func (b fakeBridge) Status() (bridge.Status, error) { return b.status, nil }

func TestBridgeAPI(t *testing.T) {
	decode := func(res *http.Response) map[string]any {
		t.Helper()
		var body map[string]any
		if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	// Without the bridge.
	res := do(newServer(false), call{method: "GET", path: "/api/v1/bridge"})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d", res.StatusCode)
	}
	if body := decode(res); body["enabled"] != false || body["manualCode"] != nil {
		t.Fatalf("GET /api/v1/bridge without the bridge = %v", body)
	}

	s := New(Config{
		Auth:         auth.NewAuthenticator(testToken, true),
		AllowedHosts: nil,
		Bridge:       fakeBridge{status: bridge.Status{Port: 5540, CommissioningWindowOpen: true, ManualCode: "34970112332", QRCode: "MT:Y.K90AFN00KA0648G00"}},
	})
	if res := do(s, call{method: "GET", path: "/api/v1/bridge"}); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /api/v1/bridge without the token: status %d", res.StatusCode)
	}
	res = do(s, call{method: "GET", path: "/api/v1/bridge", headers: map[string]string{"Authorization": "Bearer " + testToken}})
	if res.StatusCode != http.StatusOK || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("status %d, Cache-Control %q", res.StatusCode, res.Header.Get("Cache-Control"))
	}
	body := decode(res)
	if body["enabled"] != true || body["port"] != float64(5540) || body["commissioningWindowOpen"] != true || body["manualCode"] != "34970112332" || body["qrCode"] != "MT:Y.K90AFN00KA0648G00" {
		t.Fatalf("GET /api/v1/bridge = %v", body)
	}
}
