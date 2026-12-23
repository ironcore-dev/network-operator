// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package nxos

import (
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	nxv1alpha1 "github.com/ironcore-dev/network-operator/api/cisco/nx/v1alpha1"
	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/apistatus"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
)

var (
	_ gnmiext.DataElement = (*BGP)(nil)
	_ gnmiext.DataElement = (*BGPDom)(nil)
	_ gnmiext.DataElement = (*BGPDomItems)(nil)
	_ gnmiext.DataElement = (*BGPDomAfItems)(nil)
	_ gnmiext.DataElement = (*BGPDomAfItem)(nil)
	_ gnmiext.DataElement = (*BGPInterLeakPItems)(nil)
	_ gnmiext.DataElement = (*BGPInterLeakP)(nil)
	_ gnmiext.DataElement = (*BGPPeerGroup)(nil)
	_ gnmiext.DataElement = (*BGPPeerIf)(nil)
	_ gnmiext.DataElement = (*BGPPeerIfOperItems)(nil)
)

// ownershipMarkerPrefix is used to build per-VRF peer template names written
// into the default VRF domain. Each marker identifies an operator-managed BGP
// domain by its VRF name, and is used during deletion to decide whether the
// global BGP instance can be cleaned up.
const ownershipMarkerPrefix = "__operator-managed--"

func ownershipMarkerName(vrfName string) string {
	return ownershipMarkerPrefix + vrfName + "__"
}

func isOwnershipMarker(name string) bool {
	return strings.HasPrefix(name, ownershipMarkerPrefix)
}

type BGP struct {
	AdminSt AdminSt `json:"adminSt"`
	Asn     string  `json:"asn"`
}

func (*BGP) XPath() string {
	return "System/bgp-items/inst-items"
}

type BGPDom struct {
	Name          string  `json:"name"`
	RtrID         string  `json:"rtrId"`
	RtrIDAuto     AdminSt `json:"rtrIdAuto"`
	PeerContItems struct {
		PeerContList gnmiext.List[string, *BGPPeerGroup] `json:"PeerCont-list,omitzero"`
	} `json:"peercont-items,omitzero"`
}

func (*BGPDom) IsListItem() {}

func (d *BGPDom) Key() string { return d.Name }

func (d *BGPDom) XPath() string {
	return "System/bgp-items/inst-items/dom-items/Dom-list[name=" + d.Name + "]"
}

// BGPDomItems is the container for all BGP domains configured on the device.
type BGPDomItems struct {
	DomList gnmiext.List[string, *BGPDom] `json:"Dom-list,omitzero"`
}

func (*BGPDomItems) XPath() string {
	return "System/bgp-items/inst-items/dom-items"
}

// BGPPeerGroup is a template peer group under a BGP domain.
type BGPPeerGroup struct {
	VRFName string `json:"-"`
	Name    string `json:"name"`
}

func (*BGPPeerGroup) IsListItem() {}

func (g *BGPPeerGroup) Key() string { return g.Name }

func (g *BGPPeerGroup) XPath() string {
	return "System/bgp-items/inst-items/dom-items/Dom-list[name=" + g.VRFName + "]/peercont-items/PeerCont-list[name=" + g.Name + "]"
}

// BGPDomAfItems is the list container for all address families under a BGP domain.
type BGPDomAfItems struct {
	Name      string                                     `json:"-"` // VRF name, for XPath construction
	DomAfList gnmiext.List[AddressFamily, *BGPDomAfItem] `json:"DomAf-list,omitzero"`
}

func (a *BGPDomAfItems) XPath() string {
	return "System/bgp-items/inst-items/dom-items/Dom-list[name=" + a.Name + "]/af-items"
}

type BGPDomAfItem struct {
	VRFName string `json:"-"` // for XPath construction
	// Maximum number of equal-cost paths for iBGP
	MaxEcmp int8 `json:"maxEcmp,omitempty"`
	// Maximum number of equal-cost paths for eBGP
	MaxExtEcmp      int8          `json:"maxExtEcmp,omitempty"`
	ExportGwIP      AdminSt       `json:"exportGwIp"`
	AdvertL2vpnEvpn AdminSt       `json:"advertL2vpnEvpn"`
	Type            AddressFamily `json:"type"`

	// The fields below are only valid for the l2vpn-evpn address family.
	// For other address families, these fields will be omitted in the JSON
	// representation.
	AdvPip         AdminSt        `json:"advPip,omitempty"`
	RetainRttAll   AdminSt        `json:"retainRttAll,omitempty"`
	RetainRttRtMap Option[string] `json:"retainRttRtMap"`

	AggAddrItems struct {
		AggAddrList gnmiext.List[string, *BGPAggAddr] `json:"AggAddr-list,omitzero"`
	} `json:"aggaddr-items,omitzero"`
}

var (
	_ json.Marshaler   = BGPDomAfItem{}
	_ json.Unmarshaler = (*BGPDomAfItem)(nil)
)

func (af BGPDomAfItem) MarshalJSON() ([]byte, error) {
	// Create a new type to avoid infinite recursion
	type Copy BGPDomAfItem
	cpy := Copy(af)
	if af.Type != AddressFamilyL2EVPN {
		return json.Marshal(struct {
			MaxEcmp         int8          `json:"maxEcmp,omitempty"`
			MaxExtEcmp      int8          `json:"maxExtEcmp,omitempty"`
			ExportGwIP      AdminSt       `json:"exportGwIp"`
			AdvertL2vpnEvpn AdminSt       `json:"advertL2vpnEvpn"`
			Type            AddressFamily `json:"type"`
			AggAddrItems    struct {
				AggAddrList gnmiext.List[string, *BGPAggAddr] `json:"AggAddr-list,omitzero"`
			} `json:"aggaddr-items,omitzero"`
		}{
			MaxEcmp:         af.MaxEcmp,
			MaxExtEcmp:      af.MaxExtEcmp,
			ExportGwIP:      af.ExportGwIP,
			AdvertL2vpnEvpn: af.AdvertL2vpnEvpn,
			Type:            af.Type,
			AggAddrItems:    af.AggAddrItems,
		})
	}
	// ExportGwIP and AdvertL2vpnEvpn are not valid for l2vpn-evpn; set to disabled.
	cpy.ExportGwIP = AdminStDisabled
	cpy.AdvertL2vpnEvpn = AdminStDisabled
	return json.Marshal(cpy)
}

func (af *BGPDomAfItem) UnmarshalJSON(v []byte) error {
	// Create a new type to avoid infinite recursion
	type Copy BGPDomAfItem
	vrfName := af.VRFName
	var cpy Copy
	if err := json.Unmarshal(v, &cpy); err != nil {
		return err
	}
	*af = BGPDomAfItem(cpy)
	af.VRFName = vrfName
	if af.Type != AddressFamilyL2EVPN {
		af.AdvPip = ""
		af.RetainRttAll = ""
		af.RetainRttRtMap = Option[string]{}
	} else {
		af.ExportGwIP = ""
		af.AdvertL2vpnEvpn = ""
	}
	return nil
}

func (af *BGPDomAfItem) Key() AddressFamily { return af.Type }

func (*BGPDomAfItem) IsListItem() {}

func (af *BGPDomAfItem) XPath() string {
	return "System/bgp-items/inst-items/dom-items/Dom-list[name=" + af.VRFName + "]/af-items/DomAf-list[type=" + string(af.Type) + "]"
}

// NewInterLeakPDirect creates an InterLeakP entry for redistributing directly
// connected routes into a BGP address family.
func NewInterLeakPDirect(vrf string, af AddressFamily, rtMap string) *BGPInterLeakP {
	return &BGPInterLeakP{
		VRFName: vrf,
		AFType:  af,
		Asn:     interLeakNone,
		Inst:    interLeakNone,
		Proto:   RtLeakProtoDirect,
		RtMap:   rtMap,
	}
}

// NewInterLeakPStatic creates an InterLeakP entry for redistributing static
// routes into a BGP address family.
func NewInterLeakPStatic(vrf string, af AddressFamily, rtMap string) *BGPInterLeakP {
	return &BGPInterLeakP{
		VRFName: vrf,
		AFType:  af,
		Asn:     interLeakNone,
		Inst:    interLeakNone,
		Proto:   RtLeakProtoStatic,
		RtMap:   rtMap,
	}
}

// NewInterLeakPHMM creates an InterLeakP entry for redistributing Host Mobility
// Manager (HMM) host routes into a BGP address family.
func NewInterLeakPHMM(vrf string, af AddressFamily, rtMap string) *BGPInterLeakP {
	return &BGPInterLeakP{
		VRFName: vrf,
		AFType:  af,
		Asn:     interLeakNone,
		Inst:    interLeakNone,
		Proto:   RtLeakProtoHMM,
		RtMap:   rtMap,
	}
}

// BGPInterLeakP is a redistribution entry under a BGP domain address family.
type BGPInterLeakP struct {
	VRFName string        `json:"-"`
	AFType  AddressFamily `json:"-"`
	InterLeakP
}

func (*BGPInterLeakP) IsListItem() {}

func (l *BGPInterLeakP) XPath() string {
	return "System/bgp-items/inst-items/dom-items/Dom-list[name=" + l.VRFName + "]/af-items/DomAf-list[type=" + string(l.AFType) + "]/interleak-items/InterLeakP-list[proto=" + string(l.Proto) + "][inst=" + l.Inst + "][asn=" + l.Asn + "]"
}

// UnmarshalJSON resets InterLeakP before decoding so a device GET that omits
// rtMap (NX-OS DME returns only key leaves on individual InterLeakP-list item
// paths) does not inherit the desired RtMap from gnmiext's pre-populated copy.
func (l *BGPInterLeakP) UnmarshalJSON(data []byte) error {
	l.InterLeakP = InterLeakP{}
	return json.Unmarshal(data, &l.InterLeakP)
}

// bgpManagedRtLeakProtos are owned by the BGP API in enabled address families.
// Missing entries are removed even if configured manually; other protocols are preserved.
var bgpManagedRtLeakProtos = []RtLeakProto{RtLeakProtoDirect, RtLeakProtoStatic, RtLeakProtoHMM}

// BGPInterLeakPItems is the redistribution list container for a BGP address family.
type BGPInterLeakPItems struct {
	VRFName        string                                      `json:"-"`
	AFType         AddressFamily                               `json:"-"`
	InterLeakPList gnmiext.List[InterLeakPKey, *BGPInterLeakP] `json:"InterLeakP-list,omitzero"`
}

func (l *BGPInterLeakPItems) XPath() string {
	return "System/bgp-items/inst-items/dom-items/Dom-list[name=" + l.VRFName + "]/af-items/DomAf-list[type=" + string(l.AFType) + "]/interleak-items"
}

// BGPAggAddr is a BGP aggregate-address entry under a VRF address family. It is
// always nested in a BGPDomAfItem (never set on its own), so it carries no
// VRF/AF context — adding json:"-" fields here would break the idempotency
// DeepEqual, since the device GET cannot repopulate them.
// asSet and summaryOnly are AdminSt ("enabled"/"disabled") — the device always
// reports them, so they must be set explicitly (not omitted) to stay idempotent.
type BGPAggAddr struct {
	Addr        string         `json:"addr"`
	AsSet       AdminSt        `json:"asSet"`
	SummaryOnly AdminSt        `json:"summaryOnly"`
	AttrMap     Option[string] `json:"attrMap"`
}

func (a *BGPAggAddr) Key() string { return a.Addr }

func (af *BGPDomAfItem) SetMultipath(m *v1alpha1.BGPMultipath) error {
	// Default from YANG model
	af.MaxEcmp = 1
	af.MaxExtEcmp = 1
	if m == nil || !m.Enabled {
		return nil
	}
	if m.Ebgp != nil {
		af.MaxExtEcmp = m.Ebgp.MaximumPaths
		if m.Ebgp.AllowMultipleAs {
			return errors.New("allowing multiple AS numbers for eBGP multipath is not supported on Cisco NX-OS")
		}
	}
	if m.Ibgp != nil {
		af.MaxEcmp = m.Ibgp.MaximumPaths
	}
	return nil
}

// BGPPeer is the configuration shared by both kinds of BGP peer. It is embedded in
// [BGPPeerAddr] and [BGPPeerIf], which each add the field identifying the peer on the
// device and carry the XPath of the list they are configured under.
type BGPPeer struct {
	VRFName string  `json:"-"`
	AdminSt AdminSt `json:"adminSt"`
	// Asn is empty for peers with a dynamic AS number, which is indicated by AsnType.
	// The device reports it as an empty string in that case, so the zero value matches.
	Asn           string          `json:"asn,omitempty"`
	AsnType       PeerAsnType     `json:"asnType"`
	Name          string          `json:"name,omitempty"`
	LocalAsnItems BGPPeerLocalAsn `json:"localasn-items,omitzero"`
	AfItems       struct {
		PeerAfList gnmiext.List[AddressFamily, *BGPPeerAfItem] `json:"PeerAf-list,omitzero"`
	} `json:"af-items,omitzero"`

	// BFD enablement
	PeerControl Option[string] `json:"ctrl"`
	// Bfd Type: none (default), single-hop, multi-hop
	// Rely on default, if peer is directly connected then a single hop session is selected,
	// if the peer is not connected then a multi hop session type is selected
	BfdType     BfdType         `json:"bfdType"`
	BfdMultihop *BGPNeighborBfd `json:"mhbfdintvl-items,omitzero"`
}

type BGPNeighborBfd struct {
	DetectMult   uint32 `json:"multiplier"`
	MinRxIntvlMs uint32 `json:"minRxMs"`
	MinTxIntvlMs uint32 `json:"minTxMs"`
}

func NewBGPNeighborBfd(peer *v1alpha1.BFD) (*BGPNeighborBfd, error) {
	bfd := &BGPNeighborBfd{}
	if peer.DetectionMultiplier != nil {
		multiplier := *peer.DetectionMultiplier
		if multiplier < 0 {
			return nil, apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
				Field:       "spec.bfd.detectionMultiplier",
				Description: "BFD detection multiplier must be non-negative",
			})
		}
		bfd.DetectMult = uint32(multiplier)
	}
	if peer.RequiredMinimumReceive != nil {
		ms := peer.RequiredMinimumReceive.Milliseconds()
		if ms < 250 || ms > 999 {
			return nil, apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
				Field:       "spec.bfd.requiredMinimumReceive",
				Description: "BFD minimum receive interval must be between 250ms and 999ms",
			})
		}
		bfd.MinRxIntvlMs = uint32(ms)
	}
	if peer.DesiredMinimumTxInterval != nil {
		ms := peer.DesiredMinimumTxInterval.Milliseconds()
		if ms < 250 || ms > 999 {
			return nil, apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
				Field:       "spec.bfd.desiredMinimumTxInterval",
				Description: "BFD desired minimum transmit interval must be between 250ms and 999ms",
			})
		}
		bfd.MinTxIntvlMs = uint32(ms)
	}
	return bfd, nil
}

// BGPPeerAddr is a BGP peer reached at an address of its own, optionally sourced from a
// specific interface.
type BGPPeerAddr struct {
	BGPPeer

	Addr  string        `json:"addr"`
	SrcIf string        `json:"srcIf,omitempty"`
	TTL   Option[int32] `json:"ttl"`
}

func (*BGPPeerAddr) IsListItem() {}

func (p *BGPPeerAddr) XPath() string {
	return "System/bgp-items/inst-items/dom-items/Dom-list[name=" + p.VRFName + "]/peer-items/Peer-list[addr=" + p.Addr + "]"
}

// BGPPeerLocalAsn is the local AS number a peer sees instead of the AS number of the
// BGP instance, and how both AS numbers factor into the announcements towards the peer.
type BGPPeerLocalAsn struct {
	AsnPropagate AsnPropagate `json:"asnPropagate"`
	LocalAsn     string       `json:"localAsn"`
}

// BGPPeerIf is an unnumbered (interface-based) BGP peer. The session is established over
// the IPv6 link-local address the peer advertises on the interface, so the peer has no
// address of its own and, unlike [BGPPeerAddr], no source interface.
type BGPPeerIf struct {
	BGPPeer

	ID string `json:"id"`
}

func (*BGPPeerIf) IsListItem() {}

func (p *BGPPeerIf) XPath() string {
	return "System/bgp-items/inst-items/dom-items/Dom-list[name=" + p.VRFName + "]/peerif-items/PeerIf-list[id=" + p.ID + "]"
}

type AsnPropagate string

const (
	// AsnPropagateNone sends the local-as with no additional options.
	AsnPropagateNone AsnPropagate = "none"
	// AsnPropagateNoPrep does not prepend the local-as number to updates
	// received from the eBGP neighbor.
	AsnPropagateNoPrep AsnPropagate = "no-prepend"
	// AsnPropagateReplaceAs prepends only the local-as number to updates
	// sent to the eBGP neighbor.
	AsnPropagateReplaceAs AsnPropagate = "replace-as"
	// AsnPropagateDualAs allows the peer to connect using either the
	// local-as number or the real AS.
	AsnPropagateDualAs AsnPropagate = "dual-as"
)

type BGPPeerAfItem struct {
	Ctrl       PeerAfControl `json:"ctrl"`
	SendComExt AdminSt       `json:"sendComExt"`
	SendComStd AdminSt       `json:"sendComStd"`
	// RewriteRtAsn is "enabled" or "disabled" for the l2vpn-evpn type and always "disabled"
	// for ipv4-ucast and ipv6-ucast, where NX-OS reports it as well.
	RewriteRtAsn AdminSt       `json:"rewriteRtAsn,omitempty"`
	Type         AddressFamily `json:"type"`

	RtCtrlPItems struct {
		RtCtrlPList gnmiext.List[RtCtrlDirection, *BGPPeerAfRtCtrlP] `json:"RtCtrlP-list,omitzero"`
	} `json:"rtctrl-items,omitzero"`
}

func (af *BGPPeerAfItem) Key() AddressFamily { return af.Type }

type RtCtrlDirection string

const (
	RtCtrlDirectionIn  RtCtrlDirection = "in"
	RtCtrlDirectionOut RtCtrlDirection = "out"
)

type BGPPeerAfRtCtrlP struct {
	Direction RtCtrlDirection `json:"direction"`
	RtMap     string          `json:"rtMap"`
}

func (r *BGPPeerAfRtCtrlP) Key() RtCtrlDirection { return r.Direction }

type BGPPeerOperItems struct {
	VRFName      string        `json:"-"`
	Addr         string        `json:"addr"`
	OperSt       BGPPeerOperSt `json:"operSt"`
	LastFlapTime time.Time     `json:"lastFlapTs"`
	AfItems      struct {
		PeerAfList []*BGPPeerAfOperItems `json:"PeerAfEntry-list,omitempty"`
	} `json:"af-items,omitzero"`
}

func (*BGPPeerOperItems) IsListItem() {}

func (p *BGPPeerOperItems) XPath() string {
	return "System/bgp-items/inst-items/dom-items/Dom-list[name=" + p.VRFName + "]/peer-items/Peer-list[addr=" + p.Addr + "]/ent-items/PeerEntry-list[addr=" + p.Addr + "]"
}

// BGPPeerIfOperItems holds the peer entries of an unnumbered BGP peer. The entries are
// keyed by the link-local address of the peer, which is only learned at runtime, so the
// whole container is retrieved instead of a single entry.
type BGPPeerIfOperItems struct {
	VRFName       string              `json:"-"`
	ID            string              `json:"-"`
	PeerEntryList []*BGPPeerOperItems `json:"PeerEntry-list,omitempty"`
}

func (p *BGPPeerIfOperItems) XPath() string {
	return "System/bgp-items/inst-items/dom-items/Dom-list[name=" + p.VRFName + "]/peerif-items/PeerIf-list[id=" + p.ID + "]/ent-items"
}

// BGPPeerPrefixOperItems holds the peer entries of a prefix (dynamic range) BGP peer. The
// entries are keyed by the address of each peer that connected from within the range, so
// the whole container is retrieved instead of a single entry.
type BGPPeerPrefixOperItems struct {
	VRFName       string              `json:"-"`
	Prefix        string              `json:"-"`
	PeerEntryList []*BGPPeerOperItems `json:"PeerEntry-list,omitempty"`
}

func (p *BGPPeerPrefixOperItems) XPath() string {
	return "System/bgp-items/inst-items/dom-items/Dom-list[name=" + p.VRFName + "]/peer-items/Peer-list[addr=" + p.Prefix + "]/ent-items"
}

// selectPeerEntry picks the entry a BGPPeer reports on when NX-OS holds one entry per
// discovered neighbour (unnumbered and prefix peers): the established session, or any
// entry describing the state without one. It returns nil if there are no entries.
func selectPeerEntry(ents []*BGPPeerOperItems) *BGPPeerOperItems {
	if len(ents) == 0 {
		return nil
	}
	for _, ent := range ents {
		if ent.OperSt == BGPPeerOperStEstablished {
			return ent
		}
	}
	return ents[0]
}

type BGPPeerAfOperItems struct {
	AcceptedPaths uint32        `json:"acceptedPaths"`
	PfxSent       string        `json:"pfxSent"`
	Type          AddressFamily `json:"type"`
}

type BGPPeerOperSt string

const (
	BGPPeerOperStIdle        BGPPeerOperSt = "idle"
	BGPPeerOperStConnect     BGPPeerOperSt = "connect"
	BGPPeerOperStActive      BGPPeerOperSt = "active"
	BGPPeerOperStOpenSent    BGPPeerOperSt = "opensent"
	BGPPeerOperStOpenConfirm BGPPeerOperSt = "openconfirm"
	BGPPeerOperStEstablished BGPPeerOperSt = "established"
)

func (s BGPPeerOperSt) ToSessionState() v1alpha1.BGPPeerSessionState {
	switch s {
	case BGPPeerOperStIdle:
		return v1alpha1.BGPPeerSessionStateIdle
	case BGPPeerOperStConnect:
		return v1alpha1.BGPPeerSessionStateConnect
	case BGPPeerOperStActive:
		return v1alpha1.BGPPeerSessionStateActive
	case BGPPeerOperStOpenSent:
		return v1alpha1.BGPPeerSessionStateOpenSent
	case BGPPeerOperStOpenConfirm:
		return v1alpha1.BGPPeerSessionStateOpenConfirm
	case BGPPeerOperStEstablished:
		return v1alpha1.BGPPeerSessionStateEstablished
	default:
		return v1alpha1.BGPPeerSessionStateUnknown
	}
}

type MultisitePeerItems struct {
	PeerList []struct {
		Addr     string                `json:"addr"`
		PeerType BorderGatewayPeerType `json:"peerType"`
	} `json:"Peer-list"`
}

func (*MultisitePeerItems) XPath() string {
	return "System/bgp-items/inst-items/dom-items/Dom-list[name=default]/peer-items"
}

var (
	_ encoding.TextMarshaler   = MultisitePeer{}
	_ encoding.TextUnmarshaler = (*MultisitePeer)(nil)
)

type MultisitePeer struct {
	Addr     string                `json:"-"`
	PeerType BorderGatewayPeerType `json:"-"`
}

func (p *MultisitePeer) XPath() string {
	return "System/bgp-items/inst-items/dom-items/Dom-list[name=default]/peer-items/Peer-list[addr=" + p.Addr + "]/peerType"
}

func (p MultisitePeer) MarshalText() ([]byte, error) {
	return []byte(p.PeerType), nil
}

func (p *MultisitePeer) UnmarshalText(b []byte) error {
	p.PeerType = BorderGatewayPeerType(b)
	return nil
}

type AsFormat string

func (AsFormat) XPath() string {
	return "System/l3vm-items/asFormat"
}

const (
	AsFormatAsDot AsFormat = "asdot"
)

type PeerAsnType string

const (
	PeerAsnTypeNone     PeerAsnType = "none"
	PeerAsnTypeExternal PeerAsnType = "external"
	PeerAsnTypeInternal PeerAsnType = "internal"
)

// PeerAfControl represents the control options for a BGP peer address family.
// It supports a combination of the following flags:
// 4 - rr-client
// 8 - nh-self
// 16 - dis-peer-as-check
// 32 - allow-self-as
// 64 - default-originate
// 128 - advertisement-interval
// 256 - suppress-inactive
// 512 - nh-self-all
type PeerAfControl uint16

// Values match the NX-OS DME ctrl bit assignments.
const (
	PeerAfControlRouteReflectorClient PeerAfControl = 1 << (iota + 2)
	PeerAfControlNextHopSelf
	PeerAfControlDisablePeerASCheck
	PeerAfControlAllowSelfAS
	PeerAfControlDefaultOriginate
	PeerAfControlAdvertisementInterval
	PeerAfControlSuppressInactive
	PeerAfControlNextHopSelfAll
)

var (
	_ fmt.Stringer             = PeerAfControl(0)
	_ json.Marshaler           = PeerAfControl(0)
	_ json.Unmarshaler         = (*PeerAfControl)(nil)
	_ encoding.TextMarshaler   = PeerAfControl(0)
	_ encoding.TextUnmarshaler = (*PeerAfControl)(nil)
)

// MarshalJSON implements json.Marshaler.
func (c PeerAfControl) MarshalJSON() ([]byte, error) {
	if c == 0 {
		return []byte(`"DME_UNSET_PROPERTY_MARKER"`), nil
	}
	return json.Marshal(c.String())
}

// UnmarshalJSON implements json.Unmarshaler.
func (c *PeerAfControl) UnmarshalJSON(b []byte) error {
	var value string
	if err := json.Unmarshal(b, &value); err != nil {
		return err
	}
	// A real device would not return this marker, we only handle it for testing purposes.
	if value == "DME_UNSET_PROPERTY_MARKER" {
		*c = 0
		return nil
	}
	return c.UnmarshalText([]byte(value))
}

// UnmarshalText implements encoding.TextUnmarshaler.
func (c *PeerAfControl) UnmarshalText(b []byte) error {
	var controls PeerAfControl
	for control := range strings.SplitSeq(string(b), ",") {
		switch strings.TrimSpace(control) {
		case "rr-client":
			controls |= PeerAfControlRouteReflectorClient
		case "nh-self":
			controls |= PeerAfControlNextHopSelf
		case "dis-peer-as-check":
			controls |= PeerAfControlDisablePeerASCheck
		case "allow-self-as":
			controls |= PeerAfControlAllowSelfAS
		case "default-originate":
			controls |= PeerAfControlDefaultOriginate
		case "advertisement-interval":
			controls |= PeerAfControlAdvertisementInterval
		case "suppress-inactive":
			controls |= PeerAfControlSuppressInactive
		case "nh-self-all":
			controls |= PeerAfControlNextHopSelfAll
		case "":
			// ignore empty control
		default:
			return fmt.Errorf("bgp peer address family: unknown control %q", control)
		}
	}
	*c = controls
	return nil
}

// MarshalText implements encoding.TextMarshaler.
func (c PeerAfControl) MarshalText() ([]byte, error) {
	return []byte(c.String()), nil
}

// String implements fmt.Stringer.
func (c PeerAfControl) String() string {
	var controls []string
	if c&PeerAfControlRouteReflectorClient != 0 {
		controls = append(controls, "rr-client")
	}
	if c&PeerAfControlNextHopSelf != 0 {
		controls = append(controls, "nh-self")
	}
	if c&PeerAfControlDisablePeerASCheck != 0 {
		controls = append(controls, "dis-peer-as-check")
	}
	if c&PeerAfControlAllowSelfAS != 0 {
		controls = append(controls, "allow-self-as")
	}
	if c&PeerAfControlDefaultOriginate != 0 {
		controls = append(controls, "default-originate")
	}
	if c&PeerAfControlAdvertisementInterval != 0 {
		controls = append(controls, "advertisement-interval")
	}
	if c&PeerAfControlSuppressInactive != 0 {
		controls = append(controls, "suppress-inactive")
	}
	if c&PeerAfControlNextHopSelfAll != 0 {
		controls = append(controls, "nh-self-all")
	}
	slices.Sort(controls)
	return strings.Join(controls, ",")
}

const PeerControlType = "bfd"

type BfdType string

const (
	// BfdTypeNone relies on default BFD session type selection
	BfdTypeNone      BfdType = "none"
	BfdTypeSingleHop BfdType = "singlehop"
	BfdTypeMultiHop  BfdType = "multihop"
)

type BorderGatewayPeerType string

const (
	BorderGatewayPeerTypeFabricExternal   BorderGatewayPeerType = "fabric-external"
	BorderGatewayPeerTypeFabricBorderLeaf BorderGatewayPeerType = "fabric-border-leaf"
)

func BorderGatewayPeerTypeFrom(t nxv1alpha1.BGPPeerType) BorderGatewayPeerType {
	switch t {
	case nxv1alpha1.BGPPeerTypeFabricExternal:
		return BorderGatewayPeerTypeFabricExternal
	case nxv1alpha1.BGPPeerTypeFabricBorderLeaf:
		return BorderGatewayPeerTypeFabricBorderLeaf
	default:
		return BorderGatewayPeerTypeFabricExternal
	}
}

// peerAddr returns the key of an address-based peer in the device's peer list. NX-OS
// stores a dynamic peer as its canonical network prefix, or as a bare IP for a /32,
// so the prefix is normalized to avoid false drift.
func peerAddr(spec *v1alpha1.BGPPeerSpec) string {
	switch p := spec.Prefix; {
	case p == nil || !p.IsValid():
		return spec.Address
	case p.IsSingleIP():
		return p.Addr().String()
	default:
		return p.Masked().String()
	}
}
