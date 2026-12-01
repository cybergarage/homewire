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
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"time"

	"github.com/cybergarage/go-matter/matter"
	"github.com/cybergarage/go-matter/matter/cluster/administratorcommissioning"
	"github.com/cybergarage/go-matter/matter/cluster/networkcommissioning"
	"github.com/cybergarage/go-matter/matter/cluster/operationalcredentials"
	"github.com/cybergarage/go-matter/matter/config"
	"github.com/cybergarage/go-matter/matter/credentials"
	"github.com/cybergarage/go-matter/matter/encoding"
	"github.com/cybergarage/go-matter/matter/encoding/tlv"
	caseprotocol "github.com/cybergarage/go-matter/matter/protocol/case"
	"github.com/cybergarage/go-matter/matter/protocol/im"
	"github.com/cybergarage/go-matter/matter/store"
)

// AppName names the hub's own store: by default the commissioner of the hub
// keeps its fabric and its commissioned nodes in ~/.homewire, apart from
// the ~/.go-matter of other go-matter applications. It is the name
// matter.WithCommissionerAppName would be given.
const AppName = "homewire"

// MatterController is the Controller backed by go-matter: a commissioner
// with a file store of its own.
type MatterController struct {
	dir  string
	opts []matter.CommissionerOption
	st   store.Store
	cmr  matter.Commissioner
	// paths are the attributes a session subscribes to; nil is every
	// attribute of the node.
	paths []im.AttributeRequestPath
}

// NewMatterController returns a controller which keeps its fabric and its
// commissioned nodes in dir. opts are added to the options of its
// commissioner, after the store.
func NewMatterController(dir string, opts ...matter.CommissionerOption) *MatterController {
	return &MatterController{dir: dir, opts: opts}
}

// Start opens the store and starts the commissioner, which takes the
// fabric of the store when there is one.
func (c *MatterController) Start() error {
	st, err := store.NewStore(c.dir)
	if err != nil {
		return err
	}
	c.st = st
	return c.startCommissioner()
}

func (c *MatterController) startCommissioner() error {
	opts := append([]matter.CommissionerOption{matter.WithCommissionerStore(c.st)}, c.opts...)
	cmr := matter.NewCommissioner(opts...)
	if err := cmr.Start(); err != nil {
		_ = cmr.Stop()
		return err
	}
	c.cmr = cmr
	return nil
}

// CreateFabric generates a fabric, saves it in the store, and starts the
// commissioner again so that it uses the new fabric.
func (c *MatterController) CreateFabric(vendorID uint16) (Fabric, error) {
	if c.st == nil {
		return Fabric{}, ErrNotStarted
	}
	id, err := credentials.GenerateControllerIdentity()
	if err != nil {
		return Fabric{}, err
	}
	rec := store.FabricRecord{
		FabricID:        id.FabricID,
		AdminNodeID:     id.NodeID,
		AdminVendorID:   vendorID,
		RootCertificate: id.RootCertificate,
		RootPrivateKey:  id.RootPrivateKey,
		NOC:             id.NOC,
		PrivateKey:      id.PrivateKey,
		IPK:             id.IPK,
		UpdatedAt:       time.Now().UTC(),
	}
	// store.CreateFabric does not replace a fabric another process has
	// saved in the meantime.
	if err := store.CreateFabric(c.st, rec); err != nil {
		return Fabric{}, err
	}
	// The commissioner reads the fabric when it starts.
	if c.cmr != nil {
		if err := c.cmr.Stop(); err != nil {
			return Fabric{}, err
		}
		c.cmr = nil
	}
	if err := c.startCommissioner(); err != nil {
		return Fabric{}, err
	}
	fabric, ok, err := c.Fabric()
	if err != nil {
		return Fabric{}, err
	}
	if !ok {
		return Fabric{}, errors.New("the new fabric cannot be read back")
	}
	return fabric, nil
}

// Stop stops the commissioner.
func (c *MatterController) Stop() error {
	if c.cmr == nil {
		return nil
	}
	return c.cmr.Stop()
}

// compressedFabricID computes the compressed fabric ID of a fabric record
// from the public key of its root certificate. 4.3.2.2. Compressed Fabric
// Identifier.
func compressedFabricID(rec store.FabricRecord) (uint64, error) {
	der := rec.RootCertificate
	if block, _ := pem.Decode(der); block != nil {
		der = block.Bytes
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return 0, fmt.Errorf("parse the root certificate: %w", err)
	}
	pub, ok := cert.PublicKey.(*ecdsa.PublicKey)
	if !ok {
		return 0, errors.New("the root certificate has no ECDSA public key")
	}
	key, err := pub.ECDH()
	if err != nil {
		return 0, fmt.Errorf("root public key: %w", err)
	}
	// The uncompressed point, as the specification hashes it.
	return caseprotocol.ComputeCompressedFabricID(key.Bytes(), rec.FabricID)
}

// Fabric returns the fabric in the store.
func (c *MatterController) Fabric() (Fabric, bool, error) {
	rec, ok, err := c.st.LoadFabric()
	if err != nil || !ok {
		return Fabric{}, false, err
	}
	compressed, err := compressedFabricID(rec)
	if err != nil {
		return Fabric{}, false, err
	}
	return Fabric{
		FabricID:           rec.FabricID,
		CompressedFabricID: compressed,
		AdminNodeID:        rec.AdminNodeID,
		AdminVendorID:      rec.AdminVendorID,
	}, true, nil
}

// Nodes returns the nodes commissioned into the fabric in the store.
func (c *MatterController) Nodes() ([]NodeRecord, error) {
	records, err := c.st.ListCommissionees()
	if err != nil {
		return nil, err
	}
	fabric, ok, err := c.Fabric()
	if err != nil {
		return nil, err
	}
	nodes := make([]NodeRecord, 0, len(records))
	seen := map[uint64]bool{}
	for _, r := range records {
		// A record of another fabric is not reachable with this one. With
		// no fabric at all, every record is reported, so that the caller
		// can tell an empty store from an incomplete one.
		if ok && (r.FabricID != fabric.FabricID || r.CompressedFabricID != fabric.CompressedFabricID) {
			continue
		}
		if seen[r.NodeID] {
			continue
		}
		seen[r.NodeID] = true
		nodes = append(nodes, NodeRecord{
			NodeID:         r.NodeID,
			VendorID:       r.VendorID,
			ProductID:      r.ProductID,
			CommissionedAt: r.CommissionedAt,
		})
	}
	return nodes, nil
}

// Commission commissions a device into the fabric. 5.5. Commissioning
// Flows.
func (c *MatterController) Commission(ctx context.Context, payload encoding.OnboardingPayload, wifi *WiFiCredentials, progress func(CommissioningStep)) (NodeRecord, error) {
	if c.cmr == nil {
		return NodeRecord{}, ErrNotStarted
	}
	var opts []matter.CommissionOption
	if progress != nil {
		opts = append(opts, matter.WithCommissioningProgress(func(p matter.CommissioningProgress) {
			progress(CommissioningStep{Stage: string(p.Stage), Attempt: p.Attempt, Detail: p.Detail})
		}))
	}
	if wifi != nil {
		opts = append(opts, matter.WithCommissionWiFiNetwork(config.NewWiFiNetworkConfig(
			config.WithSSID([]byte(wifi.SSID)),
			config.WithCredentials([]byte(wifi.Password)),
		)))
	}
	cme, err := c.cmr.Commission(ctx, payload, opts...)
	if err != nil {
		// The specific causes first: go-matter wraps them in ErrNotFound,
		// and a failure on a device which was found in ErrFailed.
		switch {
		case errors.Is(err, matter.ErrWiFiNetworkRequired):
			return NodeRecord{}, commissioningError(ErrWiFiRequired, err)
		case errors.Is(err, matter.ErrNotInCommissioningMode):
			return NodeRecord{}, commissioningError(ErrNotInCommissioningMode, err)
		case errors.Is(err, networkcommissioning.ErrConnectNetworkFailed):
			return NodeRecord{}, commissioningError(ErrWiFiJoinFailed, err)
		case errors.Is(err, matter.ErrFailed):
			return NodeRecord{}, err
		case errors.Is(err, matter.ErrBluetoothUnavailable):
			return NodeRecord{}, commissioningError(ErrBluetoothUnavailable, err)
		case errors.Is(err, matter.ErrNotFound):
			return NodeRecord{}, commissioningError(ErrDeviceNotFound, err)
		}
		return NodeRecord{}, err
	}
	id, ok := cme.NodeID()
	if !ok {
		return NodeRecord{}, errors.New("commissioning returned no node ID")
	}
	nodes, err := c.Nodes()
	if err != nil {
		return NodeRecord{}, fmt.Errorf("the device joined as %016X, but the store cannot be read: %w", uint64(id), err)
	}
	for _, n := range nodes {
		if n.NodeID == uint64(id) {
			return n, nil
		}
	}
	return NodeRecord{}, fmt.Errorf("the device joined as %016X, but the store holds no record of it", uint64(id))
}

// Connect establishes a CASE session with a commissioned node.
func (c *MatterController) Connect(ctx context.Context, nodeID uint64) (Session, error) {
	if c.cmr == nil {
		return nil, ErrNotStarted
	}
	node, err := c.cmr.Connect(ctx, matter.NodeID(nodeID))
	if err != nil {
		return nil, err
	}
	return &matterSession{node: node, paths: c.paths}, nil
}

// Forget deletes the store's record of a node of the fabric.
func (c *MatterController) Forget(nodeID uint64) error {
	fabric, ok, err := c.Fabric()
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("the store has no fabric")
	}
	return c.st.DeleteCommissionee(fabric.CompressedFabricID, nodeID)
}

type matterSession struct {
	node  matter.Node
	paths []im.AttributeRequestPath
}

func (s *matterSession) Close() error { return s.node.Close() }

// Invoke invokes a command. 8.8. Invoke Interaction.
func (s *matterSession) Invoke(ctx context.Context, endpoint uint16, cluster, command uint32, fields []byte) (InvokeStatus, error) {
	res, err := s.node.Invoke(ctx, im.EndpointID(endpoint), im.ClusterID(cluster), im.CommandID(command), fields)
	if err != nil {
		return InvokeStatus{}, err
	}
	return InvokeStatus{IMStatus: res.Status.IMStatus, ClusterStatus: res.Status.ClusterStatus}, nil
}

// timedInteraction is how long a timed invoke the hub relays stays valid
// on the node: the time of the invoke itself, as chip-tool's default.
const timedInteraction = 10 * time.Second

// InvokeCommand invokes a command, timed when asked, and returns the
// node's answer whole. 10.7.9. InvokeRequestMessage, 10.7.12.
// TimedRequestMessage.
func (s *matterSession) InvokeCommand(ctx context.Context, endpoint uint16, cluster, command uint32, fields []byte, timed bool) (InvokeResult, error) {
	var res *im.InvokeResponse
	var err error
	if timed {
		res, err = im.TimedInvoke(im.WithContext(ctx, s.node.Session()), im.EndpointID(endpoint), im.ClusterID(cluster), im.CommandID(command), fields, timedInteraction)
	} else {
		res, err = s.node.Invoke(ctx, im.EndpointID(endpoint), im.ClusterID(cluster), im.CommandID(command), fields)
	}
	if err != nil {
		return InvokeResult{}, err
	}
	return InvokeResult{
		Status:    InvokeStatus{IMStatus: res.Status.IMStatus, ClusterStatus: res.Status.ClusterStatus},
		CommandID: uint32(res.CommandID),
		Fields:    res.Fields,
	}, nil
}

// WriteAttribute writes an attribute. 10.7.4. WriteRequestMessage.
func (s *matterSession) WriteAttribute(ctx context.Context, path AttributePath, encode func(enc tlv.Encoder, tag tlv.Tag) error) (InvokeStatus, error) {
	res, err := s.node.WriteAttribute(ctx, im.EndpointID(path.Endpoint), im.ClusterID(path.Cluster), im.AttributeID(path.Attribute), func(enc tlv.Encoder) error {
		return encode(enc, tlv.NewContextTag(2))
	})
	if err != nil {
		return InvokeStatus{}, err
	}
	return InvokeStatus{IMStatus: res.Status.IMStatus, ClusterStatus: res.Status.ClusterStatus}, nil
}

// RemoveFabric reads the index of the session's fabric on the node and
// removes that fabric. 11.18.6.7. CurrentFabricIndex Attribute, 11.18.6.12.
// RemoveFabric Command.
func (s *matterSession) RemoveFabric(ctx context.Context) error {
	sess := im.WithContext(ctx, s.node.Session())
	index, err := operationalcredentials.CurrentFabricIndex(sess, rootEndpoint)
	if err != nil {
		return err
	}
	err = operationalcredentials.RemoveFabric(sess, rootEndpoint, index)
	if errors.Is(err, operationalcredentials.ErrInvalidFabricIndex) {
		return nil
	}
	return err
}

// OpenCommissioningWindow opens an enhanced commissioning window with a
// fresh passcode on the node. 11.19.8.1. OpenCommissioningWindow Command.
func (s *matterSession) OpenCommissioningWindow(ctx context.Context, vendorID, productID uint16, timeout time.Duration) (CommissioningWindow, error) {
	window, err := administratorcommissioning.NewWindow(vendorID, productID)
	if err != nil {
		return CommissioningWindow{}, err
	}
	err = administratorcommissioning.OpenCommissioningWindow(im.WithContext(ctx, s.node.Session()), rootEndpoint, window, timeout)
	if errors.Is(err, administratorcommissioning.ErrBusy) {
		return CommissioningWindow{}, fmt.Errorf("%w: %w", ErrShareBusy, err)
	}
	if err != nil {
		return CommissioningWindow{}, err
	}
	return CommissioningWindow{ManualCode: window.ManualPairingCode.String(), QRCode: window.QRCode.String()}, nil
}

// RevokeCommissioning closes the commissioning window of the node.
// 11.19.8.3. RevokeCommissioning Command.
func (s *matterSession) RevokeCommissioning(ctx context.Context) error {
	err := administratorcommissioning.RevokeCommissioning(im.WithContext(ctx, s.node.Session()), rootEndpoint)
	if errors.Is(err, administratorcommissioning.ErrWindowNotOpen) {
		return nil
	}
	return err
}

// rootEndpoint is the endpoint of the node-wide clusters. 9.2. Endpoint
// Composition.
const rootEndpoint im.EndpointID = 0

// SubscribeAll subscribes to every attribute of every endpoint with a
// wildcard path. 8.5. Subscribe Interaction.
func (s *matterSession) SubscribeAll(ctx context.Context, handler func(Report), onError func(error)) (Subscription, error) {
	subscriber, ok := s.node.(matter.AttributeSubscriber)
	if !ok {
		return nil, errors.New("the node does not support subscriptions")
	}
	paths := s.paths
	if paths == nil {
		// A path without endpoint, cluster and attribute is a wildcard for
		// all three. 10.6.2. AttributePathIB.
		paths = []im.AttributeRequestPath{{}}
	}
	// The events too, of every endpoint and cluster (an EventPathIB
	// without them is a wildcard, 10.6.8), for the bridge to relay.
	return subscriber.Subscribe(ctx,
		paths,
		func(r *im.Report) { handler(convertReport(r)) },
		im.WithEvents(im.EventRequestPath{Endpoint: nil, Cluster: nil, Event: nil, IsUrgent: false}),
		im.WithSubscribeErrorHandler(onError))
}

func convertReport(r *im.Report) Report {
	out := Report{Priming: r.Priming, Attributes: make([]AttributeReport, 0, len(r.Attributes))}
	for _, a := range r.Attributes {
		rep := AttributeReport{
			Path: AttributePath{
				Endpoint:  uint16(a.Path.Endpoint),
				Cluster:   uint32(a.Path.Cluster),
				Attribute: uint32(a.Path.Attribute),
			},
			DataVersion:    a.DataVersion,
			HasDataVersion: a.HasDataVersion,
		}
		if a.Status != nil {
			status := a.Status.IMStatus
			rep.Status = &status
		} else {
			rep.Value = jsonValue(a.Value)
		}
		out.Attributes = append(out.Attributes, rep)
	}
	for _, e := range r.Events {
		if e.Status != nil || e.Data == nil {
			continue
		}
		out.Events = append(out.Events, Event{
			Endpoint: uint16(e.Path.Endpoint),
			Cluster:  uint32(e.Path.Cluster),
			Event:    uint32(e.Path.Event),
			Number:   e.EventNumber,
			Priority: uint8(e.Priority),
			Data:     jsonValue(e.Data),
		})
	}
	return out
}
