// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package nxos

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	nxv1alpha1 "github.com/ironcore-dev/network-operator/api/cisco/nx/v1alpha1"
	corev1alpha1 "github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
	"github.com/ironcore-dev/network-operator/test/gnmi/server"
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

	rdstItem := &BGPDomAfItem{VRFName: DefaultVRFName, Type: AddressFamilyIPv4Unicast, ExportGwIP: AdminStDisabled, AdvertL2vpnEvpn: AdminStDisabled}
	rdstItem.InterLeakPItems.InterLeakPList.Set(NewInterLeakPDirect("ROUTE_MAP"))
	Register("bgp_dom_af_rdst", rdstItem)

	// Direct and static redistribution coexist on a single address family as
	// distinct InterLeakP-list entries (keyed by proto).
	rdstStaticItem := &BGPDomAfItem{VRFName: DefaultVRFName, Type: AddressFamilyIPv4Unicast, ExportGwIP: AdminStDisabled, AdvertL2vpnEvpn: AdminStDisabled}
	rdstStaticItem.InterLeakPItems.InterLeakPList.Set(NewInterLeakPDirect("ROUTE_MAP_DIRECT"))
	rdstStaticItem.InterLeakPItems.InterLeakPList.Set(NewInterLeakPStatic("ROUTE_MAP_STATIC"))
	Register("bgp_dom_af_rdst_static", rdstStaticItem)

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

func TestMultisitePeerItemsDevicePeerType(t *testing.T) {
	// Captured from NX-OS 10.6(4) (bgw-2a, trimmed to the decoded fields): an iBGP peer to
	// the spine without a configured peer-type reports the default "fabric-internal".
	device := `{"Peer-list":[{"addr":"10.2.0.5","peerType":"fabric-internal"},{"addr":"10.1.0.3","peerType":"fabric-external"}]}`
	got := new(MultisitePeerItems)
	if err := json.Unmarshal([]byte(device), got); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	want := map[string]BorderGatewayPeerType{"10.2.0.5": "", "10.1.0.3": BorderGatewayPeerTypeFabricExternal}
	for _, p := range got.PeerList {
		if p.PeerType != want[p.Addr] {
			t.Errorf("peer %s: PeerType = %q, want %q", p.Addr, p.PeerType, want[p.Addr])
		}
	}
}

func TestBGPPeerMultisiteCoexistence(t *testing.T) {
	ctx := t.Context()
	fakeServer, err := server.NewTestServer(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fakeServer.Close)
	fakeServer.State().SetBuf([]byte("{}"))

	var setCount int
	conn, err := grpc.NewClient(fakeServer.GRPCAddr(),
		grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{InsecureSkipVerify: true})), // #nosec G402 -- in-process test server
		grpc.WithUnaryInterceptor(func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
			if _, ok := req.(*gpb.SetRequest); ok {
				setCount++
			}
			return invoker(ctx, method, req, reply, cc, opts...)
		}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	gnmi, err := gnmiext.New(ctx, conn)
	if err != nil {
		t.Fatal(err)
	}
	p := &Provider{client: gnmi}

	// Setup NVE + default BGP + tenant VRF BGP.
	if err := p.EnsureNVE(ctx, &provider.NVERequest{
		NVE: &corev1alpha1.NetworkVirtualizationEdge{Spec: corev1alpha1.NetworkVirtualizationEdgeSpec{
			AdminState: corev1alpha1.AdminStateUp, HostReachability: corev1alpha1.HostReachabilityTypeBGP,
		}},
		SourceInterface: &corev1alpha1.Interface{Spec: corev1alpha1.InterfaceSpec{Name: "Loopback1"}},
	}); err != nil {
		t.Fatal(err)
	}
	defaultBGP := &corev1alpha1.BGP{Spec: corev1alpha1.BGPSpec{
		AdminState: corev1alpha1.AdminStateUp, ASNumber: intstr.FromInt(65001), RouterID: "10.1.0.1",
	}}
	if err := p.EnsureBGP(ctx, &provider.EnsureBGPRequest{BGP: defaultBGP}); err != nil {
		t.Fatal(err)
	}
	tenantVRF := &corev1alpha1.VRF{Spec: corev1alpha1.VRFSpec{Name: "TENANT"}}
	tenantBGP := &corev1alpha1.BGP{Spec: corev1alpha1.BGPSpec{
		AdminState: corev1alpha1.AdminStateUp, ASNumber: intstr.FromInt(65001), RouterID: "10.1.0.1",
	}}
	if err := p.EnsureBGP(ctx, &provider.EnsureBGPRequest{BGP: tenantBGP, VRF: tenantVRF}); err != nil {
		t.Fatal(err)
	}

	// 1. Multisite default-VRF peer: EnsureBGPPeer -> EnsureBorderGatewaySettings -> EnsureBGPPeer update preserves peerType.
	msPeer := &corev1alpha1.BGPPeer{Spec: corev1alpha1.BGPPeerSpec{
		AdminState: corev1alpha1.AdminStateUp, Address: "10.2.0.1", ASNumber: intstr.FromInt(65002), Description: "initial",
	}}
	if err := p.EnsureBGPPeer(ctx, &provider.EnsureBGPPeerRequest{BGP: defaultBGP, BGPPeer: msPeer}); err != nil {
		t.Fatal(err)
	}
	bgwReq := &BorderGatewaySettingsRequest{
		BorderGateway: &nxv1alpha1.BorderGateway{Spec: nxv1alpha1.BorderGatewaySpec{
			AdminState: corev1alpha1.AdminStateUp, MultisiteID: 1, DelayRestoreTime: metav1.Duration{Duration: 300 * time.Second},
		}},
		SourceInterface: &corev1alpha1.Interface{Spec: corev1alpha1.InterfaceSpec{Name: "Loopback9"}},
		Peers:           []BorderGatewayPeer{{BGPPeer: msPeer, PeerType: nxv1alpha1.BGPPeerTypeFabricExternal}},
	}
	if err := p.EnsureBorderGatewaySettings(ctx, bgwReq); err != nil {
		t.Fatal(err)
	}

	// Update description on BGPPeer; peerType must remain fabric-external.
	msPeer.Spec.Description = "updated"
	if err := p.EnsureBGPPeer(ctx, &provider.EnsureBGPPeerRequest{BGP: defaultBGP, BGPPeer: msPeer}); err != nil {
		t.Fatal(err)
	}
	mp := &MultisitePeer{Addr: "10.2.0.1"}
	if err := gnmi.GetConfig(ctx, mp); err != nil {
		t.Fatalf("failed to read back peerType: %v", err)
	}
	if mp.PeerType != BorderGatewayPeerTypeFabricExternal {
		t.Fatalf("peerType = %q, want %q", mp.PeerType, BorderGatewayPeerTypeFabricExternal)
	}

	// Repeated reconciles of both BGPPeer and BorderGateway produce zero Sets.
	before := setCount
	if err := p.EnsureBGPPeer(ctx, &provider.EnsureBGPPeerRequest{BGP: defaultBGP, BGPPeer: msPeer}); err != nil {
		t.Fatal(err)
	}
	if err := p.EnsureBorderGatewaySettings(ctx, bgwReq); err != nil {
		t.Fatal(err)
	}
	if setCount != before {
		t.Fatalf("repeated multisite reconciles issued %d Set requests, want 0", setCount-before)
	}

	// 2. Plain default-VRF peer (no peerType) produces zero Sets on repeat.
	plainPeer := &corev1alpha1.BGPPeer{Spec: corev1alpha1.BGPPeerSpec{
		AdminState: corev1alpha1.AdminStateUp, Address: "10.1.0.2", ASNumber: intstr.FromInt(65001),
	}}
	if err := p.EnsureBGPPeer(ctx, &provider.EnsureBGPPeerRequest{BGP: defaultBGP, BGPPeer: plainPeer}); err != nil {
		t.Fatal(err)
	}
	before = setCount
	if err := p.EnsureBGPPeer(ctx, &provider.EnsureBGPPeerRequest{BGP: defaultBGP, BGPPeer: plainPeer}); err != nil {
		t.Fatal(err)
	}
	if setCount != before {
		t.Fatalf("repeated plain peer reconcile issued %d Set requests, want 0", setCount-before)
	}

	// 3. Tenant-VRF peer with the same IP as the default-VRF multisite peer must NOT inherit peerType.
	vrfPeer := &corev1alpha1.BGPPeer{Spec: corev1alpha1.BGPPeerSpec{
		AdminState: corev1alpha1.AdminStateUp, Address: "10.2.0.1", ASNumber: intstr.FromInt(65099),
	}}
	if err := p.EnsureBGPPeer(ctx, &provider.EnsureBGPPeerRequest{BGP: tenantBGP, VRF: tenantVRF, BGPPeer: vrfPeer}); err != nil {
		t.Fatal(err)
	}
	vrfPeerAddr := &BGPPeerAddr{Addr: "10.2.0.1"}
	vrfPeerAddr.VRFName = "TENANT"
	vrfPeerPath, err := gnmiext.StringToStructuredPath(vrfPeerAddr.XPath())
	if err != nil {
		t.Fatal(err)
	}
	var gotVRFPeer map[string]any
	if err := json.Unmarshal(fakeServer.State().Get(vrfPeerPath), &gotVRFPeer); err != nil {
		t.Fatal(err)
	}
	if gotVRFPeer["peerType"] != nil {
		t.Fatalf("tenant-VRF peer unexpectedly inherited peerType: %v", gotVRFPeer)
	}
	before = setCount
	if err := p.EnsureBGPPeer(ctx, &provider.EnsureBGPPeerRequest{BGP: tenantBGP, VRF: tenantVRF, BGPPeer: vrfPeer}); err != nil {
		t.Fatal(err)
	}
	if setCount != before {
		t.Fatalf("repeated tenant-VRF peer reconcile issued %d Set requests, want 0", setCount-before)
	}
}
