// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package nxos

import (
	"encoding/json"
	"strconv"

	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
)

var (
	_ gnmiext.DataElement = (*NVE)(nil)
	_ gnmiext.DataElement = (*NVEInfraVLANs)(nil)
	_ gnmiext.DataElement = (*NVEInfraVLAN)(nil)
	_ gnmiext.DataElement = (*FabricFwd)(nil)
)

// NVE represents the Network Virtualization Edge interface (nve1).
// Note: NXOS only supports a single NVE interface with epId=1.
type NVE struct {
	AdminSt          AdminSt        `json:"adminSt"`
	AdvertiseVmac    bool           `json:"advertiseVmac"`
	SourceInterface  string         `json:"sourceInterface,omitempty"`
	AnycastInterface Option[string] `json:"anycastIntf"`
	HoldDownTime     uint16         `json:"holdDownTime"`
	HostReach        HostReachType  `json:"hostReach"`
	McastGroupL2     Option[string] `json:"mcastGroupL2"`
	McastGroupL3     Option[string] `json:"mcastGroupL3"`
	SuppressARP      bool           `json:"suppressARP"`
}

var _ json.Marshaler = (*NVE)(nil)

// MarshalJSON implements [json.Marshaler].
func (n *NVE) MarshalJSON() ([]byte, error) {
	if n == nil {
		return []byte("null"), nil
	}
	type Alias NVE
	a := Alias(*n)
	return json.Marshal(struct {
		EpID int32 `json:"epId"`
		Alias
	}{
		Alias: a,
		EpID:  1,
	})
}

type HostReachType string

const (
	HostReachFloodAndLearn HostReachType = "Flood_and_learn"
	HostReachBGP           HostReachType = "bgp"
	HostReachController    HostReachType = "controller"
	HostReachOpenFlow      HostReachType = "openflow"
	HostReachOpenFlowIR    HostReachType = "openflowIR"
)

func (*NVE) IsListItem() {}

func (n *NVE) XPath() string {
	return "System/eps-items/epId-items/Ep-list[epId=1]"
}

type SuppressARP string

const (
	suppressARPOff      SuppressARP = "off"
	suppressARPEnabled  SuppressARP = "enabled"
	suppressARPDisabled SuppressARP = "disabled"
)

// MultisiteIngRepl represents the per-VNI multisite ingress-replication state
// on NX-OS (nvo_MultisiteIngReplStateT).
type MultisiteIngRepl string

const (
	MultisiteIngReplDisable         MultisiteIngRepl = "disable"
	MultisiteIngReplEnable          MultisiteIngRepl = "enable"
	MultisiteIngReplEnableOptimized MultisiteIngRepl = "enableOptimized"
)

// IngReplProto represents the per-VNI ingress-replication protocol
// on NX-OS (nvo_IngReplProtoT).
type IngReplProto string

const IngReplProtoBGP IngReplProto = "bgp"

type VNIIngRepl struct {
	Proto IngReplProto `json:"proto"`
}

type VNI struct {
	AssociateVrfFlag bool             `json:"associateVrfFlag"`
	McastGroup       Option[string]   `json:"mcastGroup"`
	MultisiteIngRepl MultisiteIngRepl `json:"multisiteIngRepl"`
	Vni              int32            `json:"vni"`
	SuppressARP      SuppressARP      `json:"suppressARP"`
	IngReplItems     *VNIIngRepl      `json:"IngRepl-items,omitempty"`
}

func (*VNI) IsListItem() {}

func (v *VNI) XPath() string {
	return "System/eps-items/epId-items/Ep-list[epId=1]/nws-items/vni-items/Nw-list[vni=" + strconv.FormatInt(int64(v.Vni), 10) + "]"
}

type VNIOperItems struct {
	Vni   int32  `json:"vni"`
	State OperSt `json:"state"`
}

func (v *VNIOperItems) XPath() string {
	return "System/eps-items/epId-items/Ep-list[epId=1]/nws-items/opervni-items/OperNw-list[vni=" + strconv.FormatInt(int64(v.Vni), 10) + "]"
}

type VNIState string

const (
	VNIStateUp   VNIState = "Up"
	VNIStateDown VNIState = "Down"
)

type NVEInfraVLANs struct {
	InfraVLANList gnmiext.List[uint32, *NVEInfraVLAN] `json:"InfraVlan-list,omitzero"`
}

func (*NVEInfraVLANs) XPath() string {
	return "System/pltfm-items/nve-items/NVE-list[id=1]/infravlan-items"
}

type NVEInfraVLAN struct {
	ID uint32 `json:"id"`
}

func (v *NVEInfraVLAN) Key() uint32 { return v.ID }

func (v *NVEInfraVLAN) XPath() string {
	return "System/pltfm-items/nve-items/NVE-list[id=1]/infravlan-items/InfraVlan-list[id=" + strconv.FormatUint(uint64(v.ID), 10) + "]"
}

func (*NVEInfraVLAN) IsListItem() {}

// NVEOper represents the operational state of the NVE interface.
// Note: NXOS also returns the Operational status of the associated interfaces,
// but those are not included here.
type NVEOper struct {
	OperSt OperSt `json:"operState"`
}

func (n *NVEOper) XPath() string {
	return "System/eps-items/epId-items/Ep-list[epId=1]"
}

func (*NVEOper) IsListItem() {}

// FabricFwd represents the fabric forwarding settings required for NVE operation.
// Should use only PATCH operations: `FabricFwdIf` also modifies this model.
type FabricFwd struct {
	// AdminSt defines the administrative state of fabric forwarding
	AdminSt AdminSt `json:"adminSt"`
	// Address defines the anycast gateway MAC address
	Address string `json:"amac"`
}

func (*FabricFwd) XPath() string {
	return "System/hmm-items/fwdinst-items"
}

func (*FabricFwd) IsListItem() {}
