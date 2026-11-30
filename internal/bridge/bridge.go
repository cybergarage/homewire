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

// Package bridge runs the Matter bridge of homewire: a Matter node of its
// own, on its own fabrics, which shows the devices of the hub's fabric to
// the ecosystems (Google Home, Alexa and others) as bridged devices
// (Matter Core 9.12). It is an Aggregator on endpoint 1, as Alexa expects,
// with a Bridged Node for each device shown under it.
package bridge

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/cybergarage/go-matter/matter/credentials/testcreds"
	"github.com/cybergarage/go-matter/matter/datamodel"
	"github.com/cybergarage/go-matter/matter/device"
	"github.com/cybergarage/go-matter/matter/encoding"
	"github.com/cybergarage/go-matter/matter/store"
	"github.com/cybergarage/go-matter/matter/types"
	"github.com/cybergarage/homewire/internal/hub"
)

const (
	// DirName is the directory of the bridge in the data directory: its
	// fabrics, its setup code and what its endpoints keep, apart from the
	// hub's own fabric.
	DirName = "bridge"
	// DefaultAddress is where the bridge listens: UDP 5540, the port of
	// Matter, which Alexa requires.
	DefaultAddress = ":5540"
	// ProductName is the name the bridge gives itself.
	ProductName = "homewire bridge"

	setupFileName = "setup.json"
	storeDirName  = "store"
	// aggregatorEndpoint is the endpoint of the Aggregator, 1 as Alexa
	// expects.
	aggregatorEndpoint = 1
)

// Config configures a Bridge.
type Config struct {
	// DataDir is homewire's data directory; the bridge keeps its state in
	// its DirName directory.
	DataDir string
	// Address is the UDP address the bridge listens on; empty means
	// DefaultAddress.
	Address string
	// Relayer carries the commands and the writes the ecosystems send to
	// the devices shown; nil answers them with FAILURE.
	Relayer Relayer
}

// Setup is the setup code of the bridge, which an ecosystem's app is given
// to add it: made at the first start, kept in the data directory, never
// logged.
type Setup struct {
	Passcode      uint32 `json:"passcode"`
	Discriminator uint16 `json:"discriminator"`
}

// PairingCodes are the codes an ecosystem's app takes to add the bridge.
type PairingCodes struct {
	// ManualCode is the 11-digit manual pairing code.
	ManualCode string
	// QRCode is the QR code payload, as "MT:…".
	QRCode string
}

// Bridge is the Matter bridge node.
type Bridge struct {
	mutex      sync.Mutex
	dev        *device.Device
	aggregator *device.Endpoint
	setup      Setup
	started    bool
	catalog    *datamodel.Catalog
	devices    *devices
	shown      map[uint64]*shownNode
	relayer    Relayer
	// failures counts the relays to each node which failed in a row.
	failures map[uint64]int
}

// New returns the bridge of cfg, with its setup code, made and kept the
// first time, and its Aggregator.
func New(cfg Config) (*Bridge, error) {
	dir := filepath.Join(cfg.DataDir, DirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	setup, err := loadOrCreateSetup(filepath.Join(dir, setupFileName))
	if err != nil {
		return nil, fmt.Errorf("bridge setup code: %w", err)
	}
	kv, err := store.NewFileKVStore(filepath.Join(dir, storeDirName))
	if err != nil {
		return nil, err
	}
	devs, err := loadDevices(filepath.Join(dir, devicesFileName))
	if err != nil {
		return nil, err
	}
	// The hub's catalog, decoded once for both.
	catalog, err := hub.Catalog()
	if err != nil {
		return nil, err
	}
	attestation, err := testcreds.AttestationProvider()
	if err != nil {
		return nil, err
	}
	addr := cfg.Address
	if addr == "" {
		addr = DefaultAddress
	}
	// The bridge is not a certified product: it names itself with the
	// test vendor and the SDK's test attestation, for which the
	// ecosystems ask the user to confirm adding an uncertified device.
	dev, err := device.New(
		device.WithDeviceStore(store.NewDeviceStore(kv)),
		device.WithPasscode(types.Passcode(setup.Passcode)),
		device.WithDiscriminator(setup.Discriminator),
		device.WithAddress(addr),
		device.WithVendorID(testcreds.VendorID),
		device.WithProductID(testcreds.ProductID),
		device.WithDeviceType(device.AggregatorDeviceType.ID),
		device.WithDeviceName(ProductName),
		device.WithAttestationProvider(attestation),
		device.WithCatalog(catalog),
	)
	if err != nil {
		return nil, err
	}
	aggregator, err := dev.AddAggregator(aggregatorEndpoint)
	if err != nil {
		return nil, err
	}
	return &Bridge{
		mutex:      sync.Mutex{},
		dev:        dev,
		aggregator: aggregator,
		setup:      setup,
		started:    false,
		catalog:    catalog,
		devices:    devs,
		shown:      map[uint64]*shownNode{},
		relayer:    cfg.Relayer,
		failures:   map[uint64]int{},
	}, nil
}

// Start starts the bridge: it listens, and advertises itself, as
// commissionable while it is on no fabric.
func (b *Bridge) Start() error {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	if b.started {
		return nil
	}
	if err := b.dev.Start(); err != nil {
		return err
	}
	b.started = true
	return nil
}

// Stop stops the bridge.
func (b *Bridge) Stop() error {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	if !b.started {
		return nil
	}
	b.started = false
	return b.dev.Stop()
}

// Device returns the bridge's Matter node.
func (b *Bridge) Device() *device.Device {
	return b.dev
}

// Aggregator returns the bridge's Aggregator endpoint, under which the
// devices shown are.
func (b *Bridge) Aggregator() *device.Endpoint {
	return b.aggregator
}

// Port returns the UDP port the bridge listens on, once started.
func (b *Bridge) Port() int {
	return int(b.dev.CommissionableService().Port)
}

// CommissioningWindowOpen reports whether an ecosystem can add the bridge
// now: while it is on no fabric, or after a window was opened for another.
func (b *Bridge) CommissioningWindowOpen() bool {
	return b.dev.IsCommissioningWindowOpen()
}

// PairingCodes returns the codes of the bridge's setup code, which add it
// to an ecosystem while its commissioning window is open.
func (b *Bridge) PairingCodes() (PairingCodes, error) {
	manual, err := encoding.NewManualPairingCode(b.setup.Discriminator, b.setup.Passcode)
	if err != nil {
		return PairingCodes{}, err
	}
	qr, err := encoding.NewQRPayload(testcreds.VendorID, testcreds.ProductID, encoding.DiscoveryCapabilityOnNetwork, b.setup.Discriminator, b.setup.Passcode)
	if err != nil {
		return PairingCodes{}, err
	}
	return PairingCodes{ManualCode: manual.String(), QRCode: qr.String()}, nil
}

// loadOrCreateSetup reads the setup code kept in path, or makes one and
// keeps it there, readable by its owner only.
func loadOrCreateSetup(path string) (Setup, error) {
	b, err := os.ReadFile(path)
	switch {
	case err == nil:
		var s Setup
		if err := json.Unmarshal(b, &s); err != nil {
			return Setup{}, fmt.Errorf("%s: %w", path, err)
		}
		if err := s.validate(); err != nil {
			return Setup{}, fmt.Errorf("%s: %w", path, err)
		}
		return s, nil
	case !errors.Is(err, os.ErrNotExist):
		return Setup{}, err
	}
	s, err := newSetup()
	if err != nil {
		return Setup{}, err
	}
	b, err = json.Marshal(s)
	if err != nil {
		return Setup{}, err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return Setup{}, err
	}
	if err := os.Rename(tmp, path); err != nil {
		return Setup{}, err
	}
	return s, nil
}

func (s Setup) validate() error {
	if err := encoding.ValidatePasscode(s.Passcode); err != nil {
		return err
	}
	if device.MaxDiscriminator < s.Discriminator {
		return fmt.Errorf("discriminator %d exceeds 12 bits", s.Discriminator)
	}
	return nil
}

// newSetup makes a random setup code (5.1.7.1: a passcode of 1 to
// 99999998, but not one of the reserved values).
func newSetup() (Setup, error) {
	var b [6]byte
	for {
		if _, err := rand.Read(b[:]); err != nil {
			return Setup{}, err
		}
		s := Setup{
			Passcode:      binary.BigEndian.Uint32(b[:4])%99999998 + 1,
			Discriminator: binary.BigEndian.Uint16(b[4:]) & device.MaxDiscriminator,
		}
		if s.validate() == nil {
			return s, nil
		}
	}
}

// WindowTimeout is how long the pairing window the user opens for
// another ecosystem stays open: the longest the spec allows for the
// device's own passcode (11.19.8.1: 15 minutes).
const WindowTimeout = 15 * time.Minute

// ErrWindowOpen is returned when the pairing window is open already.
var ErrWindowOpen = device.ErrCommissioningWindowOpen

// ErrNoFabric is returned for an ecosystem the bridge is not on.
var ErrNoFabric = device.ErrNoFabric

// Ecosystem is a fabric the bridge is on: an ecosystem which added it.
type Ecosystem struct {
	// Index is the fabric index on the bridge.
	Index uint8 `json:"index"`
	// VendorID is the vendor of the fabric, which names the ecosystem.
	VendorID uint16 `json:"vendorId"`
	// Name is the ecosystem's name, as far as the vendor tells it.
	Name string `json:"name"`
	// Label is the label the ecosystem gave its fabric, if any.
	Label string `json:"label,omitempty"`
}

// ecosystemNames are the vendors of the ecosystems' fabrics (the CSA's
// vendor IDs).
var ecosystemNames = map[uint16]string{
	0x6006: "Google Home",
	0x1217: "Amazon Alexa",
	0x1349: "Apple Home",
	0x110A: "SmartThings",
}

func ecosystemName(vendorID uint16) string {
	if name, ok := ecosystemNames[vendorID]; ok {
		return name
	}
	return fmt.Sprintf("Vendor 0x%04X", vendorID)
}

// Status is the state of the bridge which the API and the UI report.
type Status struct {
	// Port is the UDP port the bridge listens on.
	Port int `json:"port"`
	// CommissioningWindowOpen tells whether an ecosystem can add the
	// bridge now with the codes.
	CommissioningWindowOpen bool `json:"commissioningWindowOpen"`
	// ManualCode and QRCode add the bridge to an ecosystem while its
	// commissioning window is open.
	ManualCode string `json:"manualCode"`
	QRCode     string `json:"qrCode"`
	// Ecosystems are the ecosystems which added the bridge.
	Ecosystems []Ecosystem `json:"ecosystems"`
	// Exposed are the nodes the bridge is to show, in hexadecimal.
	Exposed []string `json:"exposed"`
}

// Status returns the state of the bridge.
func (b *Bridge) Status() (Status, error) {
	codes, err := b.PairingCodes()
	if err != nil {
		return Status{}, err
	}
	fabrics, err := b.dev.Fabrics()
	if err != nil {
		return Status{}, err
	}
	ecosystems := make([]Ecosystem, 0, len(fabrics))
	for _, f := range fabrics {
		ecosystems = append(ecosystems, Ecosystem{Index: f.Index, VendorID: f.VendorID, Name: ecosystemName(f.VendorID), Label: f.Label})
	}
	b.mutex.Lock()
	exposed := make([]string, 0, len(b.devices.Nodes))
	for key, rec := range b.devices.Nodes {
		if rec.Exposed {
			exposed = append(exposed, key)
		}
	}
	b.mutex.Unlock()
	slices.Sort(exposed)
	return Status{
		Port:                    b.Port(),
		CommissioningWindowOpen: b.CommissioningWindowOpen(),
		ManualCode:              codes.ManualCode,
		QRCode:                  codes.QRCode,
		Ecosystems:              ecosystems,
		Exposed:                 exposed,
	}, nil
}

// OpenPairingWindow opens the bridge's pairing window for WindowTimeout,
// for another ecosystem to add it with the bridge's codes, as each
// ecosystem's own app does for the devices it shares (multi-admin).
func (b *Bridge) OpenPairingWindow() error {
	return b.dev.OpenCommissioningWindow(WindowTimeout)
}

// ClosePairingWindow closes the bridge's pairing window; one which is not
// open is not an error.
func (b *Bridge) ClosePairingWindow() error {
	if !b.dev.IsCommissioningWindowOpen() {
		return nil
	}
	return b.dev.CloseCommissioningWindow()
}

// RemoveEcosystem removes the bridge from an ecosystem's fabric: the
// ecosystem loses the bridge and its devices. A bridge on no fabric any
// more waits to be added again.
func (b *Bridge) RemoveEcosystem(index uint8) error {
	return b.dev.RemoveFabric(index)
}
