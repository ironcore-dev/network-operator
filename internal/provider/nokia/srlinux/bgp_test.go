// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package srlinux

import (
	"context"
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
// current state: populate fills the *bgpContainer passed to GetConfig so the
// stale-deletion loop in EnsureBGP sees entries the desired spec no longer wants.
func captureBGPWithCurrent(t *testing.T, populate func(*bgpContainer), fn func(p *Provider) error) []gnmiext.DataElement {
	t.Helper()
	var captured []gnmiext.DataElement
	mock := &gnmiext.ClientMock{
		GetConfigFunc: func(_ context.Context, els ...gnmiext.DataElement) error {
			if c, ok := els[0].(*bgpContainer); ok {
				populate(c)
			}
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
		},
	})
	c := findContainer(t, captureBGP(t, func(p *Provider) error { return p.EnsureBGP(t.Context(), req) }))
	v4, ok := c.AfiSafi.Get(afiSafiIPv4Unicast)
	if !ok || v4.AdminState != AdminStDisable {
		t.Fatalf("disabled ipv4-unicast must still be written with admin-state disable, got %+v", v4)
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
	policyRef := v1alpha1.LocalObjectReference{Name: "rp"}
	tests := map[string]v1alpha1.BGPSpec{
		"l2vpnEvpn": {
			ASNumber: intstr.FromInt32(65000), RouterID: "10.0.0.1",
			AddressFamilies: &v1alpha1.BGPAddressFamilies{L2vpnEvpn: &v1alpha1.BGPL2vpnEvpn{}},
		},
		"redistributeDirect": {
			ASNumber: intstr.FromInt32(65000), RouterID: "10.0.0.1",
			AddressFamilies: &v1alpha1.BGPAddressFamilies{Ipv4Unicast: &v1alpha1.BGPUnicastAddressFamily{
				RedistributeDirectRoutes: &v1alpha1.BGPRedistributeDirectRoutes{RoutingPolicyRef: policyRef},
			}},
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

	c := findContainer(t, els)
	if c.RibManagement == nil {
		t.Fatal("expected RibManagement to be set")
	}
	entry, ok := c.RibManagement.Table.Get(afiSafiIPv4Unicast)
	if !ok {
		t.Fatalf("expected rib-management/table entry for %s, got %+v", afiSafiIPv4Unicast, c.RibManagement)
	}
	if entry.RouteTableImport != "redistribute-static-ipv4" {
		t.Fatalf("expected route-table-import %q, got %q", "redistribute-static-ipv4", entry.RouteTableImport)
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
	els := captureBGPWithCurrent(t, func(c *bgpContainer) {
		c.AfiSafi.Set(&afiSafi{AfiSafiName: afiSafiIPv4Unicast, AdminState: AdminStEnable})
		c.AfiSafi.Set(&afiSafi{AfiSafiName: afiSafiIPv6Unicast, AdminState: AdminStEnable})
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
	els := captureBGPWithCurrent(t, func(c *bgpContainer) {
		c.AfiSafi.Set(&afiSafi{AfiSafiName: afiSafiIPv4Unicast, AdminState: AdminStEnable, Multipath: &multipath{}})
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

func TestEnsureBGPRemovesStaleRibManagement(t *testing.T) {
	req := bgpReq(v1alpha1.BGPSpec{
		ASNumber: intstr.FromInt32(65000),
		RouterID: "10.0.0.1",
		AddressFamilies: &v1alpha1.BGPAddressFamilies{
			Ipv4Unicast: unicastAF(true, nil),
		},
	})
	els := captureBGPWithCurrent(t, func(c *bgpContainer) {
		c.AfiSafi.Set(&afiSafi{AfiSafiName: afiSafiIPv4Unicast, AdminState: AdminStEnable})
		c.RibManagement = &bgpRibManagement{}
		c.RibManagement.Table.Set(&bgpRibTable{AddressFamily: afiSafiIPv4Unicast, RouteTableImport: "old-policy"})
	}, func(p *Provider) error { return p.EnsureBGP(t.Context(), req) })

	var tbl *bgpRibTable
	for _, el := range els {
		if t2, ok := el.(*bgpRibTable); ok {
			tbl = t2
		}
	}
	if tbl == nil {
		t.Fatal("expected stale rib-management table entry to be deleted")
	}
	if tbl.AddressFamily != afiSafiIPv4Unicast || tbl.NetworkInstance != defaultNetworkInstance {
		t.Fatalf("unexpected rib-management delete target: %+v", tbl)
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
