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
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/cybergarage/go-matter/matter/datamodel/command"
	"github.com/cybergarage/go-matter/matter/device"
	"github.com/cybergarage/go-matter/matter/protocol/im"
	"github.com/cybergarage/homewire/internal/hub"
)

// ErrNotReady is returned by Show for a node whose composition the hub
// has not read yet: it has not reported since the hub started.
var ErrNotReady = errors.New("the hub has not read the device yet")

// ErrUnknownNode is returned for a node the bridge does not know.
var ErrUnknownNode = errors.New("no such node")

// Clusters of the node's endpoints (Matter Core 9.5, 11.1).
const (
	descriptorCluster       = 0x001D
	basicInformationCluster = 0x0028
	deviceTypeListAttribute = 0x0000
	serverListAttribute     = 0x0001
	partsListAttribute      = 0x0003

	featureMapAttribute              = 0xFFFC
	attributeListAttribute           = 0xFFFB
	acceptedCommandsAttribute        = 0xFFF9
	firstGlobalAttribute             = 0xF000
	rootEndpoint              uint16 = 0
)

// localClusters are the clusters the bridge does not show: each fabric
// keeps its own state in them (its groups, its scenes, its bindings),
// which the device keeps for the hub's fabric only, so that relaying an
// ecosystem's commands to the device would mix the two fabrics up.
var localClusters = map[uint32]bool{
	0x0004: true, // Groups
	0x0062: true, // Scenes Management
	0x001E: true, // Binding
}

// realEndpoint is an endpoint of a node as the hub read it.
type realEndpoint struct {
	id          uint16
	deviceTypes []device.DeviceType
	parts       []uint16
	clusters    []device.ClusterDescription
}

// shownNode is a node the bridge shows: its Bridged Node, and the bridge's
// endpoints and clusters by the node's endpoints.
type shownNode struct {
	bridged   *device.BridgedNode
	endpoints map[uint16]*device.Endpoint
}

// attributes indexes the attributes of a node by path.
type attributes map[hub.AttributePath]any

func attributesOf(n hub.Node) attributes {
	attrs := attributes{}
	for _, a := range n.Attributes {
		if a.Status == nil {
			attrs[a.AttributePath] = a.Value
		}
	}
	return attrs
}

func (a attributes) get(endpoint uint16, cluster, attribute uint32) (any, bool) {
	v, ok := a[hub.AttributePath{Endpoint: endpoint, Cluster: cluster, Attribute: attribute}]
	return v, ok
}

func (a attributes) unsigned(endpoint uint16, cluster, attribute uint32) (uint64, bool) {
	v, ok := a.get(endpoint, cluster, attribute)
	if !ok {
		return 0, false
	}
	return unsignedOf(v)
}

func (a attributes) unsignedList(endpoint uint16, cluster, attribute uint32) ([]uint64, bool) {
	v, ok := a.get(endpoint, cluster, attribute)
	if !ok {
		return nil, false
	}
	items, ok := v.([]any)
	if !ok {
		return nil, false
	}
	list := make([]uint64, 0, len(items))
	for _, item := range items {
		n, ok := unsignedOf(item)
		if !ok {
			return nil, false
		}
		list = append(list, n)
	}
	return list, true
}

func (a attributes) text(endpoint uint16, cluster, attribute uint32) string {
	v, _ := a.get(endpoint, cluster, attribute)
	s, _ := v.(string)
	return s
}

// unsignedOf reads an unsigned integer of a hub value: a number, or its
// decimal digits for one beyond 2^53.
func unsignedOf(v any) (uint64, bool) {
	switch n := v.(type) {
	case uint64:
		return n, true
	case int64:
		return uint64(n), 0 <= n
	case float64:
		return uint64(n), 0 <= n && n == float64(uint64(n))
	case string:
		u, err := strconv.ParseUint(n, 10, 64)
		return u, err == nil
	}
	return 0, false
}

// shapeOf reads the composition of a node from its attributes: its
// endpoints other than 0, each with its device types, its parts and its
// server clusters.
func shapeOf(attrs attributes) (map[uint16]*realEndpoint, error) {
	parts, ok := attrs.unsignedList(rootEndpoint, descriptorCluster, partsListAttribute)
	if !ok {
		return nil, ErrNotReady
	}
	endpoints := map[uint16]*realEndpoint{}
	for _, p := range parts {
		id := uint16(p) //nolint:gosec // an endpoint number
		ep := &realEndpoint{id: id}
		if types, ok := attrs.get(id, descriptorCluster, deviceTypeListAttribute); ok {
			list, _ := types.([]any)
			for _, t := range list {
				m, _ := t.(map[string]any)
				dt, okType := unsignedOf(m["0"])
				rev, okRev := unsignedOf(m["1"])
				if okType && okRev {
					ep.deviceTypes = append(ep.deviceTypes, device.DeviceType{ID: uint32(dt), Revision: uint16(rev)}) //nolint:gosec // their types
				}
			}
		}
		if list, ok := attrs.unsignedList(id, descriptorCluster, partsListAttribute); ok {
			for _, p := range list {
				ep.parts = append(ep.parts, uint16(p)) //nolint:gosec // an endpoint number
			}
		}
		servers, ok := attrs.unsignedList(id, descriptorCluster, serverListAttribute)
		if !ok {
			return nil, ErrNotReady
		}
		for _, c := range servers {
			cluster := uint32(c) //nolint:gosec // a cluster ID
			if cluster == descriptorCluster || localClusters[cluster] {
				continue
			}
			fm, _ := attrs.unsigned(id, cluster, featureMapAttribute)
			cd := device.ClusterDescription{ID: im.ClusterID(cluster), FeatureMap: uint32(fm)} //nolint:gosec // a bitmap32
			if list, ok := attrs.unsignedList(id, cluster, attributeListAttribute); ok {
				for _, a := range list {
					cd.Attributes = append(cd.Attributes, im.AttributeID(a))
				}
			}
			if list, ok := attrs.unsignedList(id, cluster, acceptedCommandsAttribute); ok {
				for _, a := range list {
					cd.AcceptedCommands = append(cd.AcceptedCommands, im.CommandID(a))
				}
			}
			ep.clusters = append(ep.clusters, cd)
		}
		endpoints[id] = ep
	}
	return endpoints, nil
}

// parentsOf returns the parent of each endpoint which has one: the
// endpoint, other than 0, with the fewest parts among those which list it,
// whether they list their children or every descendant (9.2.1).
func parentsOf(endpoints map[uint16]*realEndpoint) map[uint16]uint16 {
	parents := map[uint16]uint16{}
	for id := range endpoints {
		best, found := uint16(0), false
		for pid, p := range endpoints {
			if pid == id || !slices.Contains(p.parts, id) {
				continue
			}
			if !found || len(p.parts) < len(endpoints[best].parts) {
				best, found = pid, true
			}
		}
		if found {
			parents[id] = best
		}
	}
	return parents
}

// infoOf returns the Bridged Device Basic Information of a node from its
// Basic Information (11.1.6).
func infoOf(attrs attributes) device.BridgedDeviceInfo {
	text := func(a uint32) string { return attrs.text(rootEndpoint, basicInformationCluster, a) }
	number := func(a uint32) uint64 { n, _ := attrs.unsigned(rootEndpoint, basicInformationCluster, a); return n }
	return device.BridgedDeviceInfo{
		UniqueID:              text(0x0012),
		NodeLabel:             text(0x0005),
		VendorName:            text(0x0001),
		VendorID:              uint16(number(0x0002)), //nolint:gosec // a vendor ID
		ProductName:           text(0x0003),
		ProductID:             uint16(number(0x0004)), //nolint:gosec // a product ID
		HardwareVersion:       uint16(number(0x0007)), //nolint:gosec // an int16u
		HardwareVersionString: text(0x0008),
		SoftwareVersion:       uint32(number(0x0009)), //nolint:gosec // an int32u
		SoftwareVersionString: text(0x000A),
		ManufacturingDate:     text(0x000B),
		PartNumber:            text(0x000C),
		ProductURL:            text(0x000D),
		ProductLabel:          text(0x000E),
		SerialNumber:          text(0x000F),
	}
}

// fieldValue converts a value of the hub, as hub.Attribute holds it, to
// the value of a field of the data model: a structure's members by name
// instead of by context tag, an octet string's bytes instead of their
// hexadecimal.
func fieldValue(f command.Field, v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	switch f.Kind {
	case command.KindStruct:
		m, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s: a structure is expected", f.Name)
		}
		fields := device.Fields{}
		for _, member := range f.Members {
			mv, ok := m[strconv.Itoa(int(member.ID))]
			if !ok {
				continue
			}
			cv, err := fieldValue(member, mv)
			if err != nil {
				return nil, err
			}
			fields[member.Name] = cv
		}
		return fields, nil
	case command.KindList:
		items, ok := v.([]any)
		if !ok {
			return nil, fmt.Errorf("%s: a list is expected", f.Name)
		}
		list := make([]any, 0, len(items))
		for _, item := range items {
			cv, err := fieldValue(*f.Elem, item)
			if err != nil {
				return nil, err
			}
			list = append(list, cv)
		}
		return list, nil
	case command.KindOctets:
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("%s: octets are expected", f.Name)
		}
		return hex.DecodeString(s)
	}
	return v, nil
}

// setAttribute sets an attribute of a bridged endpoint to the value the
// hub has of the node's.
func (b *Bridge) setAttribute(ep *device.Endpoint, path hub.AttributePath, v any) error {
	if path.Attribute >= firstGlobalAttribute || path.Cluster == descriptorCluster {
		return nil
	}
	c, ok := ep.ClusterByID(im.ClusterID(path.Cluster))
	if !ok {
		return nil
	}
	f, err := command.AttributeField(b.catalog, im.ClusterID(path.Cluster), im.AttributeID(path.Attribute))
	if err != nil {
		return nil //nolint:nilerr // a vendor's attribute, which the bridge does not show
	}
	// The entries of a fabric-scoped list are the hub's fabric's, not
	// those of the ecosystems on the bridge.
	if f.FabricScoped || (f.Elem != nil && f.Elem.FabricScoped) {
		return nil
	}
	value, err := fieldValue(f, v)
	if err != nil {
		return err
	}
	return c.SetByID(im.AttributeID(path.Attribute), value)
}
