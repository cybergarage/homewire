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
	"net/http"

	"github.com/cybergarage/homewire/internal/bridge"
)

// BridgeState is what the API reads from the Matter bridge.
type BridgeState interface {
	Status() (bridge.Status, error)
}

// bridgeResponse is the answer of GET /api/v1/bridge.
type bridgeResponse struct {
	// Enabled tells whether the bridge runs (homewire serve -bridge).
	Enabled bool `json:"enabled"`
	*bridge.Status
}

// handleBridge answers the state of the bridge, with the codes which add
// it to an ecosystem; they are not cached.
func (s *Server) handleBridge(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.bridge == nil {
		writeJSON(w, http.StatusOK, bridgeResponse{Enabled: false, Status: nil})
		return
	}
	st, err := s.bridge.Status()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, bridgeResponse{Enabled: true, Status: &st})
}
