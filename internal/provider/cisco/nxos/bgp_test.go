// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package nxos

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	corev1alpha1 "github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
)

func init() {
	bgp := &BGP{AdminSt: AdminStEnabled, Asn: "65000"}
	Register("bgp", bgp)

	Register("bgp_dom", &BGPDom{Name: DefaultVRFName, RtrID: "1.1.1.1", RtrIDAuto: AdminStDisabled})

	Register("bgp_dom_vrf", &BGPDom{Name: "CC-MGMT", RtrID: "1.1.1.1", RtrIDAuto: AdminStDisabled})

	Register("bgp_dom_af", &BGPDomAfItem{
		VRFName:         DefaultVRFName,
		Type:            AddressFamilyIPv4Unicast,
		ExportGwIP:      AdminStDisabled,
		AdvertL2vpnEvpn: AdminStDisabled,
	})

	Register("bgp_dom_af_advpip", &BGPDomAfItem{
		VRFName:      DefaultVRFName,
		Type:         AddressFamilyL2EVPN,
		AdvPip:       AdminStEnabled,
		RetainRttAll: AdminStEnabled,
	})

	Register("bgp_dom_af_exp", &BGPDomAfItem{
		VRFName:         DefaultVRFName,
		Type:            AddressFamilyIPv4Unicast,
		ExportGwIP:      AdminStEnabled,
		AdvertL2vpnEvpn: AdminStDisabled,
	})

	Register("bgp_dom_af_advl2vpnevpn", &BGPDomAfItem{
		VRFName:         DefaultVRFName,
		Type:            AddressFamilyIPv4Unicast,
		ExportGwIP:      AdminStDisabled,
		AdvertL2vpnEvpn: AdminStEnabled,
	})

	Register("bgp_dom_af_rdst", NewInterLeakPDirect(DefaultVRFName, AddressFamilyIPv4Unicast, "ROUTE_MAP"))
	Register("bgp_dom_af_rdst_static", NewInterLeakPStatic(DefaultVRFName, AddressFamilyIPv4Unicast, "ROUTE_MAP_STATIC"))
	Register("bgp_dom_af_rdst_hmm", NewInterLeakPHMM(DefaultVRFName, AddressFamilyIPv4Unicast, "ROUTE_MAP_HMM"))

	aggAddrItem := &BGPDomAfItem{VRFName: DefaultVRFName, Type: AddressFamilyIPv4Unicast, ExportGwIP: AdminStDisabled, AdvertL2vpnEvpn: AdminStDisabled}
	aggAddrItem.AggAddrItems.AggAddrList.Set(&BGPAggAddr{Addr: "10.0.0.0/8", SummaryOnly: AdminStEnabled, AsSet: AdminStDisabled, AttrMap: NewOption("AGGREGATE_MAP")})
	Register("bgp_dom_af_aggaddr", aggAddrItem)

	// Plain aggregate: no attribute-map; attrMap marshals to DME_UNSET_PROPERTY_MARKER for idempotency.
	aggAddrPlain := &BGPDomAfItem{VRFName: DefaultVRFName, Type: AddressFamilyIPv4Unicast, ExportGwIP: AdminStDisabled, AdvertL2vpnEvpn: AdminStDisabled}
	aggAddrPlain.AggAddrItems.AggAddrList.Set(&BGPAggAddr{Addr: "20.0.0.0/8", SummaryOnly: AdminStDisabled, AsSet: AdminStDisabled})
	Register("bgp_dom_af_aggaddr_plain", aggAddrPlain)

	bgpPeer := &BGPPeerAddr{
		VRFName: DefaultVRFName,
		AdminSt: AdminStEnabled,
		Asn:     "65000",
		AsnType: PeerAsnTypeNone,
		Name:    "EVPN peering with spine",
		Addr:    "1.1.1.1",
		SrcIf:   "lo0",
		BfdType: BfdTypeNone,
	}
	bgpPeer.AfItems.PeerAfList.Set(&BGPPeerAfItem{
		Ctrl:       PeerAfControlRouteReflectorClient,
		SendComExt: AdminStEnabled,
		SendComStd: AdminStEnabled,
		Type:       AddressFamilyL2EVPN,
	})
	Register("bgp_peer", bgpPeer)

	// Unnumbered peer with a dynamic AS number ("remote-as external"). The device
	// reports asn as an empty string in that case, so it is omitted from the payload.
	bgpPeerIf := &BGPPeerIf{
		VRFName: DefaultVRFName,
		AdminSt: AdminStEnabled,
		AsnType: PeerAsnTypeExternal,
		Name:    "Unnumbered peering with spine",
		ID:      "eth1/1",
		BfdType: BfdTypeNone,
	}
	bgpPeerIf.AfItems.PeerAfList.Set(&BGPPeerAfItem{
		SendComExt: AdminStDisabled,
		SendComStd: AdminStDisabled,
		Type:       AddressFamilyIPv4Unicast,
	})
	Register("bgp_peer_if", bgpPeerIf)

	// Unnumbered peer with an explicit AS number ("remote-as 65020").
	bgpPeerIfAsn := &BGPPeerIf{
		VRFName: DefaultVRFName,
		AdminSt: AdminStEnabled,
		Asn:     "65020",
		AsnType: PeerAsnTypeNone,
		ID:      "eth1/2",
		BfdType: BfdTypeNone,
	}
	Register("bgp_peer_if_asn", bgpPeerIfAsn)

	bgwPeer := &MultisitePeer{Addr: "1.1.1.1", PeerType: BorderGatewayPeerTypeFabricExternal}
	Register("bgw_peer", bgwPeer)

	bgpPeerRp := &BGPPeerAddr{
		VRFName: "CC-MGMT",
		AdminSt: AdminStEnabled,
		Asn:     "65000",
		AsnType: PeerAsnTypeNone,
		Addr:    "10.0.0.1",
		BfdType: BfdTypeNone,
	}
	bgpPeerRpAf := &BGPPeerAfItem{
		SendComExt: AdminStDisabled,
		SendComStd: AdminStDisabled,
		Type:       AddressFamilyIPv4Unicast,
	}
	bgpPeerRpAf.RtCtrlPItems.RtCtrlPList.Set(&BGPPeerAfRtCtrlP{Direction: RtCtrlDirectionIn, RtMap: "ROUTE_MAP_IN"})
	bgpPeerRpAf.RtCtrlPItems.RtCtrlPList.Set(&BGPPeerAfRtCtrlP{Direction: RtCtrlDirectionOut, RtMap: "ROUTE_MAP_OUT"})
	bgpPeerRp.AfItems.PeerAfList.Set(bgpPeerRpAf)
	Register("bgp_dom_rp", bgpPeerRp)

	bgpPeerLocalAs := &BGPPeerAddr{
		VRFName: DefaultVRFName,
		AdminSt: AdminStEnabled,
		Asn:     "65001",
		AsnType: PeerAsnTypeNone,
		Addr:    "10.0.0.2",
		BfdType: BfdTypeNone,
	}
	bgpPeerLocalAs.LocalAsnItems.AsnPropagate = AsnPropagateNone
	bgpPeerLocalAs.LocalAsnItems.LocalAsn = "65002"
	Register("bgp_peer_local_as", bgpPeerLocalAs)

	Register("bgp_peer_ebgp_multihop", &BGPPeerAddr{
		VRFName: DefaultVRFName,
		Addr:    "1.1.1.1",
		AdminSt: AdminStEnabled,
		Asn:     "65000",
		AsnType: PeerAsnTypeNone,
		TTL:     NewOption[int32](2),
		BfdType: BfdTypeNone,
	})

	// Prefix (dynamic range) peer: the key is the canonical masked prefix.
	bgpPeerPrefix := &BGPPeerAddr{
		VRFName: "TENANT",
		AdminSt: AdminStEnabled,
		Asn:     "65000",
		AsnType: PeerAsnTypeNone,
		Addr:    "10.20.0.0/24",
		SrcIf:   "lo1",
		BfdType: BfdTypeNone,
	}
	bgpPeerPrefixAf := &BGPPeerAfItem{
		SendComExt: AdminStDisabled,
		SendComStd: AdminStDisabled,
		Type:       AddressFamilyIPv4Unicast,
	}
	bgpPeerPrefixAf.RtCtrlPItems.RtCtrlPList.Set(&BGPPeerAfRtCtrlP{Direction: RtCtrlDirectionIn, RtMap: "ROUTE_MAP_IN"})
	bgpPeerPrefixAf.RtCtrlPItems.RtCtrlPList.Set(&BGPPeerAfRtCtrlP{Direction: RtCtrlDirectionOut, RtMap: "ROUTE_MAP_OUT"})
	bgpPeerPrefix.AfItems.PeerAfList.Set(bgpPeerPrefixAf)
	Register("bgp_peer_prefix", bgpPeerPrefix)
}

func TestPeerAfControl(t *testing.T) {
	tests := []struct {
		control string
		want    PeerAfControl
		round   string
	}{
		{control: "rr-client", want: PeerAfControlRouteReflectorClient, round: "rr-client"},
		{control: "nh-self", want: PeerAfControlNextHopSelf, round: "nh-self"},
		{control: "dis-peer-as-check", want: PeerAfControlDisablePeerASCheck, round: "dis-peer-as-check"},
		{control: "allow-self-as", want: PeerAfControlAllowSelfAS, round: "allow-self-as"},
		{control: "default-originate", want: PeerAfControlDefaultOriginate, round: "default-originate"},
		{control: "advertisement-interval", want: PeerAfControlAdvertisementInterval, round: "advertisement-interval"},
		{control: "suppress-inactive", want: PeerAfControlSuppressInactive, round: "suppress-inactive"},
		{control: "nh-self-all", want: PeerAfControlNextHopSelfAll, round: "nh-self-all"},
		{control: "rr-client,nh-self", want: PeerAfControlRouteReflectorClient | PeerAfControlNextHopSelf, round: "nh-self,rr-client"},
		{control: "nh-self,rr-client", want: PeerAfControlRouteReflectorClient | PeerAfControlNextHopSelf, round: "nh-self,rr-client"},
		{control: "", want: 0, round: ""},
	}
	for _, test := range tests {
		var got PeerAfControl
		if err := got.UnmarshalText([]byte(test.control)); err != nil {
			t.Errorf("UnmarshalText(%q) returned %v", test.control, err)
			continue
		}
		if got != test.want {
			t.Errorf("UnmarshalText(%q) = %d, want %d", test.control, got, test.want)
		}
		if s := got.String(); s != test.round {
			t.Errorf("UnmarshalText(%q).String() = %q, want %q", test.control, s, test.round)
		}
	}
	var control PeerAfControl
	if err := control.UnmarshalText([]byte("rr-client,bogus")); err == nil {
		t.Error("UnmarshalText did not reject an unknown control")
	}
}

func TestGetPeerStatusPrefix(t *testing.T) {
	const wantPath = "System/bgp-items/inst-items/dom-items/Dom-list[name=TENANT]/peer-items/Peer-list[addr=10.20.0.0/24]/ent-items"
	tests := []struct {
		name string
		ents []*BGPPeerOperItems
		want corev1alpha1.BGPPeerSessionState
	}{
		{name: "no entries", want: corev1alpha1.BGPPeerSessionStateIdle},
		{
			name: "established preferred over idle",
			ents: []*BGPPeerOperItems{
				{Addr: "10.20.0.11", OperSt: BGPPeerOperStIdle},
				{Addr: "10.20.0.12", OperSt: BGPPeerOperStEstablished},
			},
			want: corev1alpha1.BGPPeerSessionStateEstablished,
		},
	}
	for _, test := range tests {
		var paths []string
		client := &gnmiext.ClientMock{
			GetStateFunc: func(_ context.Context, elements ...gnmiext.DataElement) error {
				for _, el := range elements {
					paths = append(paths, el.XPath())
					if items, ok := el.(*BGPPeerPrefixOperItems); ok && test.ents != nil {
						items.PeerEntryList = test.ents
						return nil
					}
				}
				return gnmiext.ErrNil
			},
		}
		p := &Provider{client: client}
		prefix := corev1alpha1.MustParsePrefix("10.20.0.5/24")
		req := &provider.BGPPeerStatusRequest{
			BGPPeer: &corev1alpha1.BGPPeer{Spec: corev1alpha1.BGPPeerSpec{Prefix: &prefix}},
			VRF:     &corev1alpha1.VRF{Spec: corev1alpha1.VRFSpec{Name: "TENANT"}},
		}
		got, err := p.GetPeerStatus(t.Context(), req)
		if err != nil {
			t.Fatalf("%s: GetPeerStatus() error = %v", test.name, err)
		}
		if !slices.Equal(paths, []string{wantPath}) {
			t.Errorf("%s: GetPeerStatus() paths = %v, want [%s]", test.name, paths, wantPath)
		}
		if got.SessionState != test.want {
			t.Errorf("%s: GetPeerStatus() session state = %q, want %q", test.name, got.SessionState, test.want)
		}
	}
}

// TestBGPPeerAfItemIPv4Idempotent compares the desired ipv4-ucast item with the item
// NX-OS 10.6(3) returns for it, as the gnmiext client does before deciding to send a Set.
func TestBGPPeerAfItemIPv4Idempotent(t *testing.T) {
	req := &provider.EnsureBGPPeerRequest{
		BGPPeer: &corev1alpha1.BGPPeer{Spec: corev1alpha1.BGPPeerSpec{AddressFamilies: &corev1alpha1.BGPPeerAddressFamilies{
			Ipv4Unicast: &corev1alpha1.BGPPeerAddressFamily{Enabled: true},
		}}},
	}
	want, _ := bgpPeerAfItems(req, false).Get(AddressFamilyIPv4Unicast)
	// Captured from a device: unknown properties are dropped on unmarshal, rewriteRtAsn is not.
	device := `{"advGwIp":"disabled","nhThirdparty":"enabled","rewriteRtAsn":"disabled","rewriteRtAsnPoi":"none","sendComExt":"disabled","sendComStd":"disabled","type":"ipv4-ucast"}`
	got := new(BGPPeerAfItem)
	if err := json.Unmarshal([]byte(device), got); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	if !reflect.DeepEqual(want, got) {
		t.Errorf("desired ipv4-ucast item %+v differs from device item %+v, every reconcile would send a Set", want, got)
	}
}

// TestBGPInterLeakPIdempotent compares a desired redistribution entry with the entry
// NX-OS returns for it, as the gnmiext client does before deciding to send a Set.
func TestBGPInterLeakPIdempotent(t *testing.T) {
	want := NewInterLeakPHMM("ADMIN", AddressFamilyIPv4Unicast, "RM_HMM")
	// NX-OS returns additional properties, which are dropped on unmarshal.
	device := `{"asn":"none","inst":"none","proto":"hmm","rtMap":"RM_HMM","scope":"inter","srv6PrefixType":"unspecified"}`
	// The gnmiext client deep-copies the desired entry before fetching it.
	got := *want
	if err := json.Unmarshal([]byte(device), &got); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	if !reflect.DeepEqual(want, &got) {
		t.Errorf("desired entry %+v differs from device entry %+v, every reconcile would send a Set", want, &got)
	}

	// NX-OS DME omits rtMap when queried at an individual InterLeakP-list item XPath.
	// UnmarshalJSON must clear the pre-populated RtMap so in-place rtMap updates are not skipped.
	gotKeyOnly := *want
	if err := json.Unmarshal([]byte(`{"asn":"none","inst":"none","proto":"hmm"}`), &gotKeyOnly); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	if reflect.DeepEqual(want, &gotKeyOnly) {
		t.Errorf("key-only device GET matched desired entry %+v; in-place rtMap update would be skipped", want)
	}
}
