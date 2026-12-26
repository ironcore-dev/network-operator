// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package srlinux

import (
	"context"
	"slices"
	"testing"

	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/apistatus"
	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
)

func bgpReq(spec v1alpha1.BGPSpec) *provider.EnsureBGPRequest {
	return &provider.EnsureBGPRequest{BGP: &v1alpha1.BGP{Spec: spec}}
}

// unicastAF builds a BGPUnicastAddressFamily with the given enabled state and
// optional multipath, setting the promoted field without an embedded literal.
func unicastAF(enabled bool, mp *v1alpha1.BGPMultipath) *v1alpha1.BGPUnicastAddressFamily {
	af := &v1alpha1.BGPUnicastAddressFamily{}
	af.Enabled = enabled
	af.Multipath = mp
	return af
}

// captureBGP runs fn against a provider whose client reports no existing config
// and records every queued Set element for inspection.
func captureBGP(t *testing.T, fn func(p *Provider) error) []gnmiext.DataElement {
	t.Helper()
	var captured []gnmiext.DataElement
	mock := &gnmiext.ClientMock{
		GetConfigFunc: func(context.Context, ...gnmiext.DataElement) error { return gnmiext.ErrNil },
		DoFunc: func(_ context.Context, b *gnmiext.SetBuilder) error {
			b.Split(func(el gnmiext.DataElement) bool {
				captured = append(captured, el)
				return true
			})
			return nil
		},
	}
	if err := fn(&Provider{client: mock}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return captured
}

// captureBGPWithCurrent is like captureBGP but lets the test seed the device's
// current state: populate is called with each element passed to GetConfig (a
// *bgpContainer and a *tableConnections) so the stale-deletion loops in EnsureBGP see
// entries the desired spec no longer wants.
func captureBGPWithCurrent(t *testing.T, populate func(gnmiext.DataElement), fn func(p *Provider) error) []gnmiext.DataElement {
	t.Helper()
	var captured []gnmiext.DataElement
	mock := &gnmiext.ClientMock{
		GetConfigFunc: func(_ context.Context, els ...gnmiext.DataElement) error {
			populate(els[0])
			return nil
		},
		DoFunc: func(_ context.Context, b *gnmiext.SetBuilder) error {
			b.Split(func(el gnmiext.DataElement) bool {
				captured = append(captured, el)
				return true
			})
			return nil
		},
	}
	if err := fn(&Provider{client: mock}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return captured
}

func findContainer(t *testing.T, els []gnmiext.DataElement) *bgpContainer {
	t.Helper()
	for _, el := range els {
		if c, ok := el.(*bgpContainer); ok {
			return c
		}
	}
	t.Fatal("no bgpContainer queued")
	return nil
}

// ensureBGPErr runs EnsureBGP against a no-op client and returns the error.
func ensureBGPErr(t *testing.T, req *provider.EnsureBGPRequest) error {
	t.Helper()
	mock := &gnmiext.ClientMock{
		GetConfigFunc: func(context.Context, ...gnmiext.DataElement) error { return gnmiext.ErrNil },
		DoFunc:        func(context.Context, *gnmiext.SetBuilder) error { return nil },
	}
	return (&Provider{client: mock}).EnsureBGP(t.Context(), req)
}

func TestEnsureBGPGlobalAndAddressFamilies(t *testing.T) {
	req := bgpReq(v1alpha1.BGPSpec{
		AdminState: v1alpha1.AdminStateUp,
		ASNumber:   intstr.FromInt32(65000),
		RouterID:   "10.0.0.1",
		AddressFamilies: &v1alpha1.BGPAddressFamilies{
			Ipv4Unicast: unicastAF(true, nil),
			Ipv6Unicast: unicastAF(true, nil),
		},
	})

	els := captureBGP(t, func(p *Provider) error { return p.EnsureBGP(t.Context(), req) })

	c := findContainer(t, els)
	if c.NetworkInstance != defaultNetworkInstance || c.AdminState != AdminStEnable || c.AutonomousSystem != 65000 || c.RouterID != "10.0.0.1" {
		t.Fatalf("unexpected bgpContainer: %+v", c)
	}

	v4, ok := c.AfiSafi.Get(afiSafiIPv4Unicast)
	if !ok || v4.AdminState != AdminStEnable {
		t.Fatalf("missing/invalid ipv4-unicast afi-safi: %+v", c.AfiSafi)
	}
	v6, ok := c.AfiSafi.Get(afiSafiIPv6Unicast)
	if !ok || v6.AdminState != AdminStEnable {
		t.Fatalf("missing/invalid ipv6-unicast afi-safi: %+v", c.AfiSafi)
	}
	if v4.Multipath != nil {
		t.Fatalf("expected no multipath, got %+v", v4.Multipath)
	}
}

func TestEnsureBGPAdminStateDownDisablesInstance(t *testing.T) {
	req := bgpReq(v1alpha1.BGPSpec{
		AdminState: v1alpha1.AdminStateDown,
		ASNumber:   intstr.FromInt32(65000),
		RouterID:   "10.0.0.1",
		AddressFamilies: &v1alpha1.BGPAddressFamilies{
			Ipv4Unicast: unicastAF(true, nil),
		},
	})
	c := findContainer(t, captureBGP(t, func(p *Provider) error { return p.EnsureBGP(t.Context(), req) }))
	if c.AdminState != AdminStDisable {
		t.Fatalf("adminState Down must map to %q, got %q", AdminStDisable, c.AdminState)
	}
}

func TestEnsureBGPDisabledAddressFamilyWritesDisable(t *testing.T) {
	req := bgpReq(v1alpha1.BGPSpec{
		ASNumber: intstr.FromInt32(65000),
		RouterID: "10.0.0.1",
		AddressFamilies: &v1alpha1.BGPAddressFamilies{
			Ipv4Unicast: unicastAF(false, nil),
			// SR Linux requires at least one enabled address family.
			Ipv6Unicast: unicastAF(true, nil),
		},
	})
	c := findContainer(t, captureBGP(t, func(p *Provider) error { return p.EnsureBGP(t.Context(), req) }))
	v4, ok := c.AfiSafi.Get(afiSafiIPv4Unicast)
	if !ok || v4.AdminState != AdminStDisable {
		t.Fatalf("disabled ipv4-unicast must still be written with admin-state disable, got %+v", v4)
	}
}

func TestEnsureBGPRequiresEnabledAddressFamily(t *testing.T) {
	for name, af := range map[string]*v1alpha1.BGPAddressFamilies{
		"nil":          nil,
		"none set":     {},
		"all disabled": {Ipv4Unicast: unicastAF(false, nil), Ipv6Unicast: unicastAF(false, nil)},
	} {
		t.Run(name, func(t *testing.T) {
			req := bgpReq(v1alpha1.BGPSpec{ASNumber: intstr.FromInt32(65000), RouterID: "10.0.0.1", AddressFamilies: af})
			se, ok := apistatus.FromError(ensureBGPErr(t, req))
			if !ok || se.Code != apistatus.CodeInvalidArgument {
				t.Fatalf("expected InvalidArgument error, got %v", se)
			}
		})
	}
}

func TestEnsureBGPMultipath(t *testing.T) {
	req := bgpReq(v1alpha1.BGPSpec{
		ASNumber: intstr.FromInt32(65000),
		RouterID: "10.0.0.1",
		AddressFamilies: &v1alpha1.BGPAddressFamilies{
			Ipv4Unicast: unicastAF(true, &v1alpha1.BGPMultipath{
				Ebgp: &v1alpha1.BGPMultipathEbgp{AllowMultipleAs: true, MaximumPaths: 8},
				Ibgp: &v1alpha1.BGPMultipathIbgp{MaximumPaths: 4},
			}),
		},
	})
	c := findContainer(t, captureBGP(t, func(p *Provider) error { return p.EnsureBGP(t.Context(), req) }))
	v4, _ := c.AfiSafi.Get(afiSafiIPv4Unicast)
	if v4.Multipath == nil {
		t.Fatal("expected multipath")
	}
	if v4.Multipath.AllowMultipleAS == nil || !*v4.Multipath.AllowMultipleAS {
		t.Fatalf("expected allow-multiple-as true, got %+v", v4.Multipath.AllowMultipleAS)
	}
	if v4.Multipath.Ebgp == nil || v4.Multipath.Ebgp.MaximumPaths != 8 {
		t.Fatalf("expected ebgp maximum-paths 8, got %+v", v4.Multipath.Ebgp)
	}
	if v4.Multipath.Ibgp == nil || v4.Multipath.Ibgp.MaximumPaths != 4 {
		t.Fatalf("expected ibgp maximum-paths 4, got %+v", v4.Multipath.Ibgp)
	}
}

func TestEnsureBGPRejectsUnsupportedFields(t *testing.T) {
	tests := map[string]v1alpha1.BGPSpec{
		"l2vpnEvpn": {
			ASNumber: intstr.FromInt32(65000), RouterID: "10.0.0.1",
			AddressFamilies: &v1alpha1.BGPAddressFamilies{L2vpnEvpn: &v1alpha1.BGPL2vpnEvpn{}},
		},
		"aggregateAddresses": {
			ASNumber: intstr.FromInt32(65000), RouterID: "10.0.0.1",
			AddressFamilies: &v1alpha1.BGPAddressFamilies{Ipv4Unicast: &v1alpha1.BGPUnicastAddressFamily{
				AggregateAddresses: []v1alpha1.BGPAggregateAddress{{Prefix: v1alpha1.MustParsePrefix("10.0.0.0/24")}},
			}},
		},
	}
	for name, spec := range tests {
		t.Run(name, func(t *testing.T) {
			err := ensureBGPErr(t, bgpReq(spec))
			se, ok := apistatus.FromError(err)
			if !ok || se.Code != apistatus.CodeUnsupportedField {
				t.Fatalf("expected UnsupportedField error, got %v", err)
			}
		})
	}
}

// findTableConnection returns the queued table-connection patch for the given source
// protocol, or nil if none was queued.
func findTableConnection(els []gnmiext.DataElement, source string) *tableConnection {
	for _, el := range els {
		if tc, ok := el.(*tableConnection); ok && tc.SourceProtocol == source && len(tc.ImportPolicy) > 0 {
			return tc
		}
	}
	return nil
}

func TestEnsureBGPRedistributeOrderIsDeterministic(t *testing.T) {
	policy := &v1alpha1.RoutingPolicy{}
	policy.Spec.Name = "redistribute"
	byAF := map[v1alpha1.BGPAddressFamilyType]*v1alpha1.RoutingPolicy{
		v1alpha1.BGPAddressFamilyIpv4Unicast: policy,
		v1alpha1.BGPAddressFamilyIpv6Unicast: policy,
	}
	req := bgpReq(v1alpha1.BGPSpec{
		ASNumber: intstr.FromInt32(65000),
		RouterID: "10.0.0.1",
		AddressFamilies: &v1alpha1.BGPAddressFamilies{
			Ipv4Unicast: unicastAF(true, nil),
			Ipv6Unicast: unicastAF(true, nil),
		},
	})
	req.RedistributeStaticRoutePolicies = byAF
	req.RedistributeDirectRoutePolicies = byAF

	want := []string{"static|ipv4", "static|ipv6", "local|ipv4", "local|ipv6"}
	// Map iteration order is random, so repeat to make an unordered implementation fail.
	for range 20 {
		var got []string
		for _, el := range captureBGP(t, func(p *Provider) error { return p.EnsureBGP(t.Context(), req) }) {
			if tc, ok := el.(*tableConnection); ok {
				got = append(got, tc.SourceProtocol+"|"+tc.AddressFamily)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("table-connections queued as %v, want %v", got, want)
		}
	}
}

func TestEnsureBGPRedistributeStatic(t *testing.T) {
	policy := &v1alpha1.RoutingPolicy{}
	policy.Spec.Name = "redistribute-static-ipv4"
	req := bgpReq(v1alpha1.BGPSpec{
		ASNumber: intstr.FromInt32(65000),
		RouterID: "10.0.0.1",
		AddressFamilies: &v1alpha1.BGPAddressFamilies{
			Ipv4Unicast: unicastAF(true, nil),
		},
	})
	req.RedistributeStaticRoutePolicies = map[v1alpha1.BGPAddressFamilyType]*v1alpha1.RoutingPolicy{
		v1alpha1.BGPAddressFamilyIpv4Unicast: policy,
	}

	els := captureBGP(t, func(p *Provider) error { return p.EnsureBGP(t.Context(), req) })

	tc := findTableConnection(els, sourceProtocolStatic)
	if tc == nil {
		t.Fatalf("expected a static table-connection to be queued, got %+v", els)
	}
	if tc.DestinationProtocol != destinationProtocolBGP || tc.AddressFamily != addressFamilyIPv4 || tc.NetworkInstance != defaultNetworkInstance {
		t.Fatalf("unexpected table-connection key: %+v", tc)
	}
	if len(tc.ImportPolicy) != 1 || tc.ImportPolicy[0] != "redistribute-static-ipv4" {
		t.Fatalf("expected import-policy [redistribute-static-ipv4], got %v", tc.ImportPolicy)
	}
}

func TestEnsureBGPRedistributeDirect(t *testing.T) {
	policy := &v1alpha1.RoutingPolicy{}
	policy.Spec.Name = "redistribute-direct-ipv4"
	req := bgpReq(v1alpha1.BGPSpec{
		ASNumber: intstr.FromInt32(65000),
		RouterID: "10.0.0.1",
		AddressFamilies: &v1alpha1.BGPAddressFamilies{
			Ipv4Unicast: unicastAF(true, nil),
		},
	})
	req.RedistributeDirectRoutePolicies = map[v1alpha1.BGPAddressFamilyType]*v1alpha1.RoutingPolicy{
		v1alpha1.BGPAddressFamilyIpv4Unicast: policy,
	}

	els := captureBGP(t, func(p *Provider) error { return p.EnsureBGP(t.Context(), req) })

	tc := findTableConnection(els, sourceProtocolLocal)
	if tc == nil {
		t.Fatalf("expected a local table-connection to be queued, got %+v", els)
	}
	if tc.DestinationProtocol != destinationProtocolBGP || tc.AddressFamily != addressFamilyIPv4 || tc.NetworkInstance != defaultNetworkInstance {
		t.Fatalf("unexpected table-connection key: %+v", tc)
	}
	if len(tc.ImportPolicy) != 1 || tc.ImportPolicy[0] != "redistribute-direct-ipv4" {
		t.Fatalf("expected import-policy [redistribute-direct-ipv4], got %v", tc.ImportPolicy)
	}
}

func TestEnsureBGPRejectsNonDefaultVRF(t *testing.T) {
	req := bgpReq(v1alpha1.BGPSpec{ASNumber: intstr.FromInt32(65000), RouterID: "10.0.0.1"})
	req.VRF = &v1alpha1.VRF{Spec: v1alpha1.VRFSpec{Name: "blue"}}
	err := ensureBGPErr(t, req)
	se, ok := apistatus.FromError(err)
	if !ok || se.Code != apistatus.CodeUnsupportedField {
		t.Fatalf("expected UnsupportedField error for non-default VRF, got %v", err)
	}
}

func TestEnsureBGPRemovesStaleAfiSafi(t *testing.T) {
	req := bgpReq(v1alpha1.BGPSpec{
		ASNumber: intstr.FromInt32(65000),
		RouterID: "10.0.0.1",
		AddressFamilies: &v1alpha1.BGPAddressFamilies{
			Ipv4Unicast: unicastAF(true, nil),
		},
	})
	els := captureBGPWithCurrent(t, func(el gnmiext.DataElement) {
		if c, ok := el.(*bgpContainer); ok {
			c.AfiSafi.Set(&afiSafi{AfiSafiName: afiSafiIPv4Unicast, AdminState: AdminStEnable})
			c.AfiSafi.Set(&afiSafi{AfiSafiName: afiSafiIPv6Unicast, AdminState: AdminStEnable})
		}
	}, func(p *Provider) error { return p.EnsureBGP(t.Context(), req) })

	var deletedV4, deletedV6 *afiSafi
	for _, el := range els {
		if a, ok := el.(*afiSafi); ok {
			switch a.AfiSafiName {
			case afiSafiIPv4Unicast:
				deletedV4 = a
			case afiSafiIPv6Unicast:
				deletedV6 = a
			}
		}
	}
	if deletedV6 == nil {
		t.Fatal("expected stale ipv6-unicast afi-safi to be deleted")
	}
	if deletedV6.NetworkInstance != defaultNetworkInstance {
		t.Fatalf("expected delete target network-instance %q, got %q", defaultNetworkInstance, deletedV6.NetworkInstance)
	}
	if deletedV4 != nil {
		t.Fatal("ipv4-unicast is still desired and must not be deleted")
	}
}

func TestEnsureBGPRemovesStaleMultipath(t *testing.T) {
	req := bgpReq(v1alpha1.BGPSpec{
		ASNumber: intstr.FromInt32(65000),
		RouterID: "10.0.0.1",
		AddressFamilies: &v1alpha1.BGPAddressFamilies{
			Ipv4Unicast: unicastAF(true, nil),
		},
	})
	els := captureBGPWithCurrent(t, func(el gnmiext.DataElement) {
		if c, ok := el.(*bgpContainer); ok {
			c.AfiSafi.Set(&afiSafi{AfiSafiName: afiSafiIPv4Unicast, AdminState: AdminStEnable, Multipath: &multipath{}})
		}
	}, func(p *Provider) error { return p.EnsureBGP(t.Context(), req) })

	var mp *afiSafiMultipath
	for _, el := range els {
		if m, ok := el.(*afiSafiMultipath); ok {
			mp = m
		}
		if a, ok := el.(*afiSafi); ok && a.AfiSafiName == afiSafiIPv4Unicast {
			t.Fatal("ipv4-unicast afi-safi must not be deleted, only its multipath")
		}
	}
	if mp == nil {
		t.Fatal("expected stale multipath to be deleted")
	}
	if mp.AfiSafiName != afiSafiIPv4Unicast || mp.NetworkInstance != defaultNetworkInstance {
		t.Fatalf("unexpected multipath delete target: %+v", mp)
	}
}

func TestEnsureBGPRemovesStaleTableConnection(t *testing.T) {
	req := bgpReq(v1alpha1.BGPSpec{
		ASNumber: intstr.FromInt32(65000),
		RouterID: "10.0.0.1",
		AddressFamilies: &v1alpha1.BGPAddressFamilies{
			Ipv4Unicast: unicastAF(true, nil),
		},
	})
	// Seed a static redistribution entry the desired spec no longer wants, plus a
	// static->isis entry this provider does not manage and must not touch. The device
	// echoes identity keys module-qualified, so use that form here.
	els := captureBGPWithCurrent(t, func(el gnmiext.DataElement) {
		switch e := el.(type) {
		case *bgpContainer:
			e.AfiSafi.Set(&afiSafi{AfiSafiName: afiSafiIPv4Unicast, AdminState: AdminStEnable})
		case *tableConnections:
			e.TableConnection = []tableConnectionEntry{
				{SourceProtocol: "srl_nokia-common:static", DestinationProtocol: "srl_nokia-common:bgp", AddressFamily: "ipv4"},
				{SourceProtocol: "srl_nokia-common:static", DestinationProtocol: "srl_nokia-common:isis", AddressFamily: "ipv4"},
			}
		}
	}, func(p *Provider) error { return p.EnsureBGP(t.Context(), req) })

	var deleted *tableConnection
	for _, el := range els {
		if tc, ok := el.(*tableConnection); ok && len(tc.ImportPolicy) == 0 {
			if deleted != nil {
				t.Fatalf("only the managed static->bgp entry must be deleted, got extra %+v", tc)
			}
			deleted = tc
		}
	}
	if deleted == nil {
		t.Fatal("expected stale static table-connection to be deleted")
	}
	if deleted.SourceProtocol != sourceProtocolStatic || deleted.DestinationProtocol != destinationProtocolBGP ||
		deleted.AddressFamily != addressFamilyIPv4 || deleted.NetworkInstance != defaultNetworkInstance {
		t.Fatalf("unexpected table-connection delete target: %+v", deleted)
	}
}

func TestAsnToUint32RejectsNegative(t *testing.T) {
	if got, err := asnToUint32(intstr.FromInt32(-1)); err == nil {
		t.Fatalf("expected error for negative AS number, got %d", got)
	}
}

func TestAsnToUint32(t *testing.T) {
	tests := map[string]struct {
		in   intstr.IntOrString
		want uint32
	}{
		"plain int":     {intstr.FromInt32(65000), 65000},
		"plain string":  {intstr.FromString("65001"), 65001},
		"dotted":        {intstr.FromString("1.1"), 65537},
		"dotted zero":   {intstr.FromString("0.100"), 100},
		"dotted maxlow": {intstr.FromString("1.0"), 65536},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := asnToUint32(tc.in)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("asnToUint32(%v) = %d, want %d", tc.in, got, tc.want)
			}
		})
	}
}
