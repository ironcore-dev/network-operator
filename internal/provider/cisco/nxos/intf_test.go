// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package nxos

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	nxv1alpha1 "github.com/ironcore-dev/network-operator/api/cisco/nx/v1alpha1"
	corev1alpha1 "github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/apistatus"
	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
)

// TestDeleteAggregateInterfaceDeletesSpanningTree verifies that deletion cleans up spanning-tree settings outside the aggregate interface subtree.
func TestDeleteAggregateInterfaceDeletesSpanningTree(t *testing.T) {
	var paths []string
	client := &gnmiext.ClientMock{
		GetConfigFunc: func(_ context.Context, elements ...gnmiext.DataElement) error {
			if _, ok := elements[0].(*SpanningTree); ok {
				return nil
			}
			return gnmiext.ErrNil
		},
		DoFunc: func(_ context.Context, builder *gnmiext.SetBuilder) error {
			builder.Split(func(element gnmiext.DataElement) bool {
				paths = append(paths, element.XPath())
				return false
			})
			return nil
		},
	}
	p := &Provider{client: client}
	req := &provider.DeleteInterfaceRequest{Interface: &corev1alpha1.Interface{
		Spec: corev1alpha1.InterfaceSpec{Name: "Port-Channel1", Type: corev1alpha1.InterfaceTypeAggregate},
	}}

	want := (&SpanningTree{IfName: "po1"}).XPath()
	if err := p.DeleteInterface(t.Context(), req); err != nil {
		t.Fatalf("DeleteInterface() error = %v", err)
	}
	if !slices.Contains(paths, want) {
		t.Errorf("DeleteInterface() paths = %v, want %q", paths, want)
	}
}

// TestEnsureInterfaceStaticModeRejectsLACPConfig verifies that configuring spec.lacp
// on a Static port-channel returns an InvalidArgument error.
func TestEnsureInterfaceStaticModeRejectsLACPConfig(t *testing.T) {
	client := &gnmiext.ClientMock{
		GetConfigFunc: func(_ context.Context, _ ...gnmiext.DataElement) error { return gnmiext.ErrNil },
		DoFunc:        func(_ context.Context, _ *gnmiext.SetBuilder) error { return nil },
	}
	p := &Provider{client: client}

	vpcConvergence := true
	cfg, err := provider.NewProviderConfig(&nxv1alpha1.InterfaceConfig{
		Spec: nxv1alpha1.InterfaceConfigSpec{
			LACP: &nxv1alpha1.InterfaceConfigLACP{VPCConvergence: &vpcConvergence},
		},
	})
	if err != nil {
		t.Fatalf("NewProviderConfig() error = %v", err)
	}

	req := &provider.EnsureInterfaceRequest{
		Interface: &corev1alpha1.Interface{
			Spec: corev1alpha1.InterfaceSpec{
				Name: "Port-Channel30",
				Type: corev1alpha1.InterfaceTypeAggregate,
				Aggregation: &corev1alpha1.Aggregation{
					ControlProtocol: corev1alpha1.ControlProtocol{Mode: corev1alpha1.LACPModeStatic},
				},
			},
		},
		ProviderConfig: cfg,
	}

	err = p.EnsureInterface(t.Context(), req)
	if err == nil {
		t.Fatal("EnsureInterface() expected error, got nil")
	}
	se, ok := apistatus.FromError(err)
	if !ok || se.Code != apistatus.CodeInvalidArgument {
		t.Errorf("EnsureInterface() error = %v, want InvalidArgument StatusError", err)
	}
}

func TestTrunkVlansJSON(t *testing.T) {
	trunkVlans := &TrunkVlans{IfName: "eth1/10", Vlans: "10"}
	got, err := json.Marshal(trunkVlans)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	if string(got) != `"10"` {
		t.Fatalf("json.Marshal() = %s, want %s", got, `"10"`)
	}

	var decoded TrunkVlans
	if err := json.Unmarshal([]byte(`"20-30"`), &decoded); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	if decoded.Vlans != "20-30" {
		t.Fatalf("Unmarshaled Vlans = %q, want %q", decoded.Vlans, "20-30")
	}
}

func TestBFDValidateAcceptsNXOSDefaults(t *testing.T) {
	bfd := &BFD{}
	bfd.IfkaItems.DetectMult = 3
	bfd.IfkaItems.MinRxIntvlMs = 50
	bfd.IfkaItems.MinTxIntvlMs = 50

	if err := bfd.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestRange(t *testing.T) {
	tests := []struct {
		name string
		in   []corev1alpha1.IndexRange
		want string
	}{
		{
			name: "empty",
			in:   nil,
			want: "",
		},
		{
			name: "single vlan",
			in:   []corev1alpha1.IndexRange{corev1alpha1.MustParseIndexRange("10..10")},
			want: "10",
		},
		{
			name: "range",
			in:   []corev1alpha1.IndexRange{corev1alpha1.MustParseIndexRange("10..20")},
			want: "10-20",
		},
		{
			name: "sorted ranges",
			in: []corev1alpha1.IndexRange{
				corev1alpha1.MustParseIndexRange("30..40"),
				corev1alpha1.MustParseIndexRange("10..20"),
			},
			want: "10-20,30-40",
		},
		{
			name: "adjacent singletons",
			in: []corev1alpha1.IndexRange{
				{Start: 613, End: 613},
				{Start: 990, End: 990},
				{Start: 992, End: 992},
				{Start: 993, End: 993},
				{Start: 994, End: 994},
				{Start: 995, End: 995},
				{Start: 996, End: 996},
			},
			want: "613,990,992-996",
		},
		{
			name: "unsorted adjacent ranges and singletons",
			in: []corev1alpha1.IndexRange{
				{Start: 15, End: 20}, {Start: 10, End: 13}, {Start: 14, End: 14},
			},
			want: "10-20",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := Range(test.in); got != test.want {
				t.Errorf("Range() = %q, want %q", got, test.want)
			}
		})
	}
}

func init() {
	Register("loopback", &Loopback{
		ID:            "lo0",
		Descr:         NewOption("Test"),
		AdminSt:       AdminStUp,
		RtvrfMbrItems: NewVrfMember("lo0", ManagementVRFName),
	})

	Register("physif_rtd", &PhysIf{
		AdminSt:       AdminStUp,
		ID:            "eth1/1",
		Descr:         NewOption("Leaf1 to Spine1"),
		FecMode:       FecModeAuto,
		Layer:         Layer3,
		MTU:           9216,
		Medium:        MediumPointToPoint,
		Mode:          SwitchportModeAccess,
		AccessVlan:    DefaultVLAN,
		NativeVlan:    DefaultVLAN,
		UserCfgdFlags: UserFlagAdminState | UserFlagAdminLayer | UserFlagAdminMTU,
	})

	Register("physif_switchport", &PhysIf{
		AdminSt:       AdminStUp,
		ID:            "eth1/10",
		Descr:         NewOption("Leaf1 to Host1"),
		FecMode:       FecModeAuto,
		Layer:         Layer2,
		MTU:           DefaultMTU,
		Medium:        MediumBroadcast,
		Mode:          SwitchportModeTrunk,
		AccessVlan:    DefaultVLAN,
		NativeVlan:    DefaultVLAN,
		UserCfgdFlags: UserFlagAdminState,
	})

	Register("physif_trunk_vlans", &TrunkVlans{IfName: "eth1/10", Vlans: "10"})

	reset := &PhysIf{ID: "eth1/2"}
	reset.Reset(Layer3)
	Register("physif_reset_rtd", reset)

	Register("subinterface", &EncapRoutedInterface{
		ID:         "eth1/1.100",
		MTU:        1500,
		Medium:     MediumBroadcast,
		MTUInherit: false,
		Encap:      "100",
		AdminSt:    AdminStUp,
		Descr:      NewOption("L3 Subinterface on eth1/1"),
	})

	Register("intf_addr4", &IntfAddr{
		ID:   "lo0",
		Vrf:  DefaultVRFName,
		Is6:  false,
		Addr: "10.0.0.10/32",
		Pref: 0,
		Tag:  0,
		Type: "primary",
	})

	Register("intf_addr6", &AddrItem{ID: "lo0", Vrf: DefaultVRFName, Is6: true, UseLinkLocalAddr: AdminStDisabled})

	Register("intf_addr6_addr", &IntfAddr{
		ID:   "lo0",
		Vrf:  DefaultVRFName,
		Is6:  true,
		Addr: "2001:db8:1::1/64",
		Type: IntfAddrTypePrimary,
	})

	// "ipv6 address use-link-local-only", as required for unnumbered peering.
	Register("intf_lladdr6", &AddrItem{ID: "eth1/1", Vrf: DefaultVRFName, Is6: true, UseLinkLocalAddr: AdminStEnabled})

	// "ipv6 nd suppress-ra".
	Register("nd_if_suppress_ra", &NDIf{ID: "eth1/1", Vrf: DefaultVRFName, Ctrl: NDCtrlDefault | NDCtrlSuppressRA, RaIntvl: NDRAIntervalDefault, RaIntvlMin: NDRAIntervalMinDefault})

	// "ipv6 nd ra-interval 4", which NX-OS expands to "ipv6 nd ra-interval 4 min 4".
	ndRA := &NDIf{ID: "eth1/1", Vrf: DefaultVRFName, Ctrl: NDCtrlDefault}
	ndRA.SetRAInterval(4)
	Register("nd_if_ra_interval", ndRA)

	Register("pc", &PortChannel{
		AccessVlan:     DefaultVLAN,
		AdminSt:        AdminStUp,
		Descr:          NewOption("vPC Leaf1 to Host1"),
		ID:             "po10",
		VPCConvergence: AdminStDisable,
		Layer:          Layer2,
		MTU:            DefaultMTU,
		Medium:         MediumBroadcast,
		Mode:           SwitchportModeTrunk,
		PcMode:         PortChannelModeActive,
		NativeVlan:     DefaultVLAN,
		SuspIndividual: AdminStEnable,
		UserCfgdFlags:  UserFlagAdminState,
	})

	pcMember := NewPortChannelMember("eth1/10")
	pcMember.PortChannelID = "po10"
	Register("pc_member", pcMember)

	Register("pc_trunk_vlans", &TrunkVlans{IfName: "po10", Vlans: "10"})

	Register("pc_rtd", &PortChannel{
		AccessVlan:     "unknown",
		AdminSt:        AdminStUp,
		Descr:          NewOption("L3 Port-Channel to Spine1"),
		ID:             "po20",
		VPCConvergence: AdminStDisable,
		Layer:          Layer3,
		MTU:            9216,
		Medium:         MediumPointToPoint,
		Mode:           SwitchportModeAccess,
		NativeVlan:     "unknown",
		PcMode:         PortChannelModeActive,
		SuspIndividual: AdminStEnable,
		UserCfgdFlags:  UserFlagAdminState | UserFlagAdminLayer | UserFlagAdminMTU,
		RtvrfMbrItems:  NewVrfMember("po20", "default"),
		AggrExtdItems: struct {
			BufferBoost AdminSt4 `json:"bufferBoost,omitempty"`
		}{BufferBoost: AdminStEnable},
	})

	Register("pc_lacp", &PortChannel{
		AccessVlan:     DefaultVLAN,
		AdminSt:        AdminStUp,
		Descr:          NewOption("vPC Leaf1 to Host1 (LACP)"),
		ID:             "po1",
		VPCConvergence: AdminStEnable,
		Layer:          Layer2,
		MTU:            DefaultMTU,
		Medium:         MediumBroadcast,
		Mode:           SwitchportModeTrunk,
		PcMode:         PortChannelModeActive,
		NativeVlan:     DefaultVLAN,
		SuspIndividual: AdminStDisable,
		UserCfgdFlags:  UserFlagAdminState,
	})

	Register("pc_static", &PortChannel{
		AccessVlan:     DefaultVLAN,
		AdminSt:        AdminStUp,
		Descr:          NewOption("Static port-channel"),
		ID:             "po30",
		VPCConvergence: AdminStDisable,
		Layer:          Layer2,
		MTU:            DefaultMTU,
		Medium:         MediumBroadcast,
		Mode:           SwitchportModeAccess,
		PcMode:         PortChannelModeOn,
		NativeVlan:     DefaultVLAN,
		SuspIndividual: AdminStEnable,
		UserCfgdFlags:  UserFlagAdminState,
		AggrExtdItems: struct {
			BufferBoost AdminSt4 `json:"bufferBoost,omitempty"`
		}{BufferBoost: AdminStEnable},
	})

	svi := &SwitchVirtualInterface{
		AdminSt: AdminStUp,
		Descr:   "Foo",
		ID:      "vlan10",
		Medium:  SVIMediumBroadcast,
		MTU:     1500,
		VlanID:  10,
	}
	Register("svi", svi)

	fwif := &FabricFwdIf{
		AdminSt: AdminStEnabled,
		ID:      "vlan10",
		Mode:    FwdModeAnycastGateway,
	}
	Register("fwif", fwif)

	Register("physif_coretracking", &PhysIf{
		AccessVlan:           DefaultVLAN,
		AdminSt:              AdminStUp,
		Descr:                NewOption("Uplink to Spine1"),
		FecMode:              FecModeAuto,
		ID:                   "eth1/1",
		Layer:                Layer3,
		MTU:                  9216,
		Medium:               MediumPointToPoint,
		Mode:                 SwitchportModeAccess,
		NativeVlan:           DefaultVLAN,
		UserCfgdFlags:        UserFlagAdminState | UserFlagAdminLayer | UserFlagAdminMTU,
		ESICoreTrackingItems: &ESICoreTracking{CoreTracking: AdminStEnabled},
	})

	dci := &MultisiteIfTracking{IfName: "eth1/1", Tracking: MultisiteIfTrackingModeDCI}
	Register("bgw_tracking", dci)

	bfd := &BFD{AdminSt: AdminStEnabled, ID: "eth1/1"}
	bfd.IfkaItems.DetectMult = 15
	bfd.IfkaItems.MinRxIntvlMs = 100
	bfd.IfkaItems.MinTxIntvlMs = 150
	Register("bfd", bfd)

	icmp := &ICMPIf{ID: "eth1/1", Ctrl: "port-unreachable"}
	Register("rdr", icmp)
}

func TestNDIfSetRAInterval(t *testing.T) {
	// Expected minimums as reported by "show running-config" on NX-OS 10.3(9)
	// after "ipv6 nd ra-interval <seconds>".
	tests := []struct {
		seconds, wantMin int64
	}{
		{seconds: 4, wantMin: 4},
		{seconds: 8, wantMin: 8},
		{seconds: 9, wantMin: 3},
		{seconds: 20, wantMin: 6},
		{seconds: 600, wantMin: 200},
		{seconds: 1800, wantMin: 600},
	}
	for _, test := range tests {
		nd := new(NDIf)
		nd.SetRAInterval(test.seconds)
		if nd.RaIntvl != test.seconds || nd.RaIntvlMin != test.wantMin {
			t.Errorf("SetRAInterval(%d) = %d min %d, want %d min %d", test.seconds, nd.RaIntvl, nd.RaIntvlMin, test.seconds, test.wantMin)
		}
	}
}

func TestNDCtrlFlags(t *testing.T) {
	// Flag lists as reported by NX-OS 10.3(9), which sorts them.
	tests := []struct {
		ctrl  string
		want  NDCtrlFlags
		round string
	}{
		{ctrl: "redirects", want: NDCtrlRedirects, round: "redirects"},
		{ctrl: "redirects,suppress-ra", want: NDCtrlRedirects | NDCtrlSuppressRA, round: "redirects,suppress-ra"},
		{ctrl: "managed-cfg,other-cfg", want: NDCtrlManagedCfg | NDCtrlOtherCfg, round: "managed-cfg,other-cfg"},
		{ctrl: "suppress-ra,redirects", want: NDCtrlRedirects | NDCtrlSuppressRA, round: "redirects,suppress-ra"},
		{ctrl: "", want: 0, round: ""},
	}
	for _, test := range tests {
		var got NDCtrlFlags
		if err := got.UnmarshalText([]byte(test.ctrl)); err != nil {
			t.Errorf("UnmarshalText(%q) returned %v", test.ctrl, err)
			continue
		}
		if got != test.want {
			t.Errorf("UnmarshalText(%q) = %d, want %d", test.ctrl, got, test.want)
		}
		if s := got.String(); s != test.round {
			t.Errorf("UnmarshalText(%q).String() = %q, want %q", test.ctrl, s, test.round)
		}
	}
	var f NDCtrlFlags
	if err := f.UnmarshalText([]byte("redirects,bogus")); err == nil {
		t.Error("UnmarshalText did not reject an unknown flag")
	}
}

func collectPaths(b *gnmiext.SetBuilder) []string {
	var paths []string
	b.Split(func(el gnmiext.DataElement) bool {
		paths = append(paths, el.XPath())
		return false
	})
	return paths
}

func TestEnsureInterfaceCoreTracking(t *testing.T) {
	evpnPath := (&Feature{Name: FeatureEVPN}).XPath()
	nvoPath := (&Feature{Name: FeatureNVO}).XPath()
	mhPath := (&MultihomingState{}).XPath()
	physPath := (&PhysIf{ID: "eth1/34"}).XPath()

	physIntf := &corev1alpha1.Interface{
		Spec: corev1alpha1.InterfaceSpec{
			Name:       "eth1/34",
			Type:       corev1alpha1.InterfaceTypePhysical,
			AdminState: corev1alpha1.AdminStateUp,
		},
	}

	enabledCfg, err := provider.NewProviderConfig(&nxv1alpha1.InterfaceConfig{
		Spec: nxv1alpha1.InterfaceConfigSpec{
			EVPNMultihoming: &nxv1alpha1.EVPNMultihoming{CoreTracking: true},
		},
	})
	if err != nil {
		t.Fatalf("NewProviderConfig() error = %v", err)
	}
	enabledReq := &provider.EnsureInterfaceRequest{
		Interface:      physIntf,
		ProviderConfig: enabledCfg,
	}

	t.Run("activates EVPN, NVO, multihoming, then interface in order", func(t *testing.T) {
		var batches [][]gnmiext.DataElement
		client := &gnmiext.ClientMock{
			GetConfigFunc: func(_ context.Context, _ ...gnmiext.DataElement) error { return gnmiext.ErrNil },
			DoFunc: func(_ context.Context, b *gnmiext.SetBuilder) error {
				var els []gnmiext.DataElement
				b.Split(func(el gnmiext.DataElement) bool {
					els = append(els, el)
					return false
				})
				if len(els) > 0 {
					batches = append(batches, els)
				}
				return nil
			},
		}
		p := &Provider{client: client}

		if err := p.EnsureInterface(t.Context(), enabledReq); err != nil {
			t.Fatalf("EnsureInterface() error = %v", err)
		}
		if len(batches) < 3 {
			t.Fatalf("non-empty Do() calls = %d, want at least 3", len(batches))
		}

		// Batch 0: EVPN and NVO feature activations.
		gotFeatures := make([]string, len(batches[0]))
		for i, el := range batches[0] {
			gotFeatures[i] = el.XPath()
		}
		if !slices.Equal(gotFeatures, []string{evpnPath, nvoPath}) {
			t.Errorf("batch[0] paths = %v, want [%s %s]", gotFeatures, evpnPath, nvoPath)
		}

		// Batch 1: global multihoming state patch only (preserves sibling fields).
		if len(batches[1]) != 1 || batches[1][0].XPath() != mhPath {
			t.Fatalf("batch[1] = %v, want single %s", batches[1], mhPath)
		}
		mhJSON, err := json.Marshal(batches[1][0])
		if err != nil {
			t.Fatalf("json.Marshal(MultihomingState) error = %v", err)
		}
		if string(mhJSON) != `{"state":"enabled"}` {
			t.Errorf("MultihomingState JSON = %s, want %s", mhJSON, `{"state":"enabled"}`)
		}

		// Batch 2: physical interface with core-tracking enabled.
		var gotPhys *PhysIf
		for _, el := range batches[2] {
			if phys, ok := el.(*PhysIf); ok {
				gotPhys = phys
			}
		}
		if gotPhys == nil || gotPhys.XPath() != physPath {
			t.Fatalf("batch[2] missing PhysIf %s", physPath)
		}
		if gotPhys.ESICoreTrackingItems == nil || gotPhys.ESICoreTrackingItems.CoreTracking != AdminStEnabled {
			t.Errorf("ESICoreTrackingItems = %+v, want enabled", gotPhys.ESICoreTrackingItems)
		}
	})

	t.Run("absent evpnMultihoming or coreTracking false does not activate global features", func(t *testing.T) {
		disabledCfg, err := provider.NewProviderConfig(&nxv1alpha1.InterfaceConfig{
			Spec: nxv1alpha1.InterfaceConfigSpec{
				EVPNMultihoming: &nxv1alpha1.EVPNMultihoming{CoreTracking: false},
			},
		})
		if err != nil {
			t.Fatalf("NewProviderConfig() error = %v", err)
		}
		cases := []struct {
			name string
			cfg  *provider.ProviderConfig
		}{
			{name: "absent", cfg: nil},
			{name: "disabled", cfg: disabledCfg},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var paths []string
				client := &gnmiext.ClientMock{
					GetConfigFunc: func(_ context.Context, _ ...gnmiext.DataElement) error { return gnmiext.ErrNil },
					DoFunc: func(_ context.Context, b *gnmiext.SetBuilder) error {
						paths = append(paths, collectPaths(b)...)
						return nil
					},
				}
				p := &Provider{client: client}

				req := &provider.EnsureInterfaceRequest{
					Interface:      physIntf,
					ProviderConfig: tc.cfg,
				}
				if err := p.EnsureInterface(t.Context(), req); err != nil {
					t.Fatalf("EnsureInterface() error = %v", err)
				}
				for _, path := range []string{evpnPath, nvoPath, mhPath} {
					if slices.Contains(paths, path) {
						t.Errorf("EnsureInterface() unexpectedly wrote %s", path)
					}
				}
			})
		}
	})

	t.Run("feature activation failure stops multihoming and interface writes", func(t *testing.T) {
		wantErr := errors.New("feature activation failed")
		var paths []string
		client := &gnmiext.ClientMock{
			GetConfigFunc: func(_ context.Context, _ ...gnmiext.DataElement) error { return gnmiext.ErrNil },
			DoFunc: func(_ context.Context, b *gnmiext.SetBuilder) error {
				ps := collectPaths(b)
				paths = append(paths, ps...)
				if slices.Contains(ps, evpnPath) {
					return wantErr
				}
				return nil
			},
		}
		p := &Provider{client: client}

		err := p.EnsureInterface(t.Context(), enabledReq)
		if !errors.Is(err, wantErr) {
			t.Fatalf("EnsureInterface() error = %v, want %v", err, wantErr)
		}
		if slices.Contains(paths, mhPath) || slices.Contains(paths, physPath) {
			t.Errorf("EnsureInterface() wrote %v after feature failure", paths)
		}
	})

	t.Run("multihoming activation failure stops interface writes", func(t *testing.T) {
		wantErr := errors.New("multihoming activation failed")
		var paths []string
		client := &gnmiext.ClientMock{
			GetConfigFunc: func(_ context.Context, _ ...gnmiext.DataElement) error { return gnmiext.ErrNil },
			DoFunc: func(_ context.Context, b *gnmiext.SetBuilder) error {
				ps := collectPaths(b)
				paths = append(paths, ps...)
				if slices.Contains(ps, mhPath) {
					return wantErr
				}
				return nil
			},
		}
		p := &Provider{client: client}

		err := p.EnsureInterface(t.Context(), enabledReq)
		if !errors.Is(err, wantErr) {
			t.Fatalf("EnsureInterface() error = %v, want %v", err, wantErr)
		}
		if slices.Contains(paths, physPath) {
			t.Errorf("EnsureInterface() wrote %s after multihoming failure", physPath)
		}
	})

	t.Run("deleting interface does not disable global EVPN, NVO, or multihoming", func(t *testing.T) {
		var paths []string
		client := &gnmiext.ClientMock{
			GetConfigFunc: func(_ context.Context, _ ...gnmiext.DataElement) error { return gnmiext.ErrNil },
			DoFunc: func(_ context.Context, b *gnmiext.SetBuilder) error {
				paths = append(paths, collectPaths(b)...)
				return nil
			},
		}
		p := &Provider{client: client}

		if err := p.DeleteInterface(t.Context(), &provider.DeleteInterfaceRequest{Interface: physIntf}); err != nil {
			t.Fatalf("DeleteInterface() error = %v", err)
		}
		for _, path := range []string{evpnPath, nvoPath, mhPath} {
			if slices.Contains(paths, path) {
				t.Errorf("DeleteInterface() unexpectedly touched %s", path)
			}
		}
	})
}
