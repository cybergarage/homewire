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
	"errors"
	"net/http"
	"strconv"

	"github.com/cybergarage/homewire/internal/bridge"
	"github.com/cybergarage/homewire/internal/hub"
)

// BridgeState is what the API reads from, and does with, the Matter
// bridge.
type BridgeState interface {
	Status() (bridge.Status, error)
	// SetExposed sets whether the bridge shows a node of the hub.
	SetExposed(n hub.Node, exposed bool) error
	// OpenPairingWindow and ClosePairingWindow open and close the window
	// in which another ecosystem adds the bridge.
	OpenPairingWindow() error
	ClosePairingWindow() error
	// RemoveEcosystem removes the bridge from an ecosystem's fabric.
	RemoveEcosystem(index uint8) error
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

// enabledBridge answers 409 bridge_disabled when the bridge does not run.
func (s *Server) enabledBridge(w http.ResponseWriter) bool {
	if s.bridge == nil {
		writeError(w, http.StatusConflict, "bridge_disabled", "the Matter bridge is off: start the hub with -bridge")
		return false
	}
	return true
}

// handleExposeNode sets whether the bridge shows a node: a body of
// {"exposed": true} or false.
func (s *Server) handleExposeNode(w http.ResponseWriter, r *http.Request) {
	id, ok := nodeID(w, r)
	if !ok || !s.enabledBridge(w) {
		return
	}
	var body struct {
		Exposed *bool `json:"exposed"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Exposed == nil {
		writeError(w, http.StatusBadRequest, "bad_request", "exposed is required")
		return
	}
	if s.hub == nil {
		writeError(w, http.StatusServiceUnavailable, "not_ready", "the hub has not started")
		return
	}
	n, ok := s.hub.Node(id)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "no such node")
		return
	}
	if err := s.bridge.SetExposed(n, *body.Exposed); err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"exposed": *body.Exposed})
}

// handleOpenBridgeWindow opens the bridge's pairing window for another
// ecosystem, and answers the state with the codes.
func (s *Server) handleOpenBridgeWindow(w http.ResponseWriter, r *http.Request) {
	if !s.enabledBridge(w) {
		return
	}
	if err := s.bridge.OpenPairingWindow(); err != nil {
		if errors.Is(err, bridge.ErrWindowOpen) {
			writeError(w, http.StatusConflict, "busy", "the pairing window is open already")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	s.handleBridge(w, r)
}

// handleCloseBridgeWindow closes the bridge's pairing window.
func (s *Server) handleCloseBridgeWindow(w http.ResponseWriter, _ *http.Request) {
	if !s.enabledBridge(w) {
		return
	}
	if err := s.bridge.ClosePairingWindow(); err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleRemoveEcosystem removes the bridge from an ecosystem's fabric.
func (s *Server) handleRemoveEcosystem(w http.ResponseWriter, r *http.Request) {
	if !s.enabledBridge(w) {
		return
	}
	index, err := strconv.ParseUint(r.PathValue("index"), 10, 8)
	if err != nil || index == 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "a fabric index is 1 to 254")
		return
	}
	if err := s.bridge.RemoveEcosystem(uint8(index)); err != nil {
		if errors.Is(err, bridge.ErrNoFabric) {
			writeError(w, http.StatusNotFound, "not_found", "the bridge is on no such fabric")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
