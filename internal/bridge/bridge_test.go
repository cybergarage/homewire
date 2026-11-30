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
	"os"
	"path/filepath"
	"testing"

	"github.com/cybergarage/go-matter/matter/encoding"
	"github.com/cybergarage/homewire/internal/hub"
)

func TestSetupIsMadeOnceAndKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), setupFileName)
	s, err := loadOrCreateSetup(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.validate(); err != nil {
		t.Fatalf("a made setup code is invalid: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the setup file: %v, %v", info, err)
	}
	again, err := loadOrCreateSetup(path)
	if err != nil || again != s {
		t.Fatalf("the setup code read back = %+v, %v; want %+v", again, err, s)
	}
	for _, bad := range []string{`{"passcode": 12345678, "discriminator": 1}`, `{"passcode": 1, "discriminator": 4096}`, `{`} {
		if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadOrCreateSetup(path); err == nil {
			t.Errorf("the setup file %s is accepted", bad)
		}
	}
}

func TestNewSetupIsRandomAndValid(t *testing.T) {
	seen := map[Setup]bool{}
	for range 100 {
		s, err := newSetup()
		if err != nil {
			t.Fatal(err)
		}
		if err := s.validate(); err != nil {
			t.Fatal(err)
		}
		seen[s] = true
	}
	if len(seen) < 95 {
		t.Fatalf("%d setup codes of 100 differ", len(seen))
	}
}

func TestBridge(t *testing.T) {
	dir := t.TempDir()
	b, err := New(Config{DataDir: dir, Address: ":0"})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Stop() })
	if b.Aggregator().ID() != aggregatorEndpoint {
		t.Fatalf("the Aggregator is on endpoint %d", b.Aggregator().ID())
	}
	st, err := b.Status()
	if err != nil {
		t.Fatal(err)
	}
	if st.Port == 0 || !st.CommissioningWindowOpen {
		t.Fatalf("Status = %+v: a new bridge listens and is commissionable", st)
	}
	setup, err := loadOrCreateSetup(filepath.Join(dir, DirName, setupFileName))
	if err != nil {
		t.Fatal(err)
	}
	code, err := encoding.NewPairingCodeFromString(st.ManualCode)
	if err != nil {
		t.Fatal(err)
	}
	if uint32(code.Passcode()) != setup.Passcode {
		t.Fatalf("the manual code's passcode %d, want %d", code.Passcode(), setup.Passcode)
	}
	qr, err := encoding.NewQRPayloadFromString(st.QRCode)
	if err != nil {
		t.Fatal(err)
	}
	if uint16(qr.Discriminator()) != setup.Discriminator || uint32(qr.Passcode()) != setup.Passcode {
		t.Fatalf("the QR code's discriminator %d and passcode %d, want %+v", qr.Discriminator(), qr.Passcode(), setup)
	}
	if err := b.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := b.Stop(); err != nil {
		t.Fatalf("stopping twice: %v", err)
	}
}

func TestPairingWindowAndEcosystems(t *testing.T) {
	b, err := New(Config{DataDir: t.TempDir(), Address: ":0"})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Stop() })
	// A new bridge waits to be added.
	if err := b.OpenPairingWindow(); !errors.Is(err, ErrWindowOpen) {
		t.Fatalf("opening the window of a new bridge: %v", err)
	}
	if err := b.ClosePairingWindow(); err != nil {
		t.Fatal(err)
	}
	if err := b.ClosePairingWindow(); err != nil {
		t.Fatalf("closing a closed window: %v", err)
	}
	if b.CommissioningWindowOpen() {
		t.Fatal("the window is open")
	}
	if err := b.OpenPairingWindow(); err != nil {
		t.Fatal(err)
	}
	st, err := b.Status()
	if err != nil {
		t.Fatal(err)
	}
	if !st.CommissioningWindowOpen || len(st.Ecosystems) != 0 || len(st.Exposed) != 0 {
		t.Fatalf("Status = %+v", st)
	}
	if err := b.RemoveEcosystem(1); !errors.Is(err, ErrNoFabric) {
		t.Fatalf("removing an ecosystem the bridge is not on: %v", err)
	}
	if err := b.SetExposed(hub.Node{ID: 0x1A}, true); err != nil {
		t.Fatal(err)
	}
	if st, _ := b.Status(); len(st.Exposed) != 1 || st.Exposed[0] != "000000000000001A" {
		t.Fatalf("Exposed = %v", st.Exposed)
	}
	if ecosystemName(0x6006) != "Google Home" || ecosystemName(0x1234) != "Vendor 0x1234" {
		t.Fatal("ecosystem names")
	}
}
