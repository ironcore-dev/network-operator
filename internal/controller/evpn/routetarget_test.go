// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package evpn

import (
	"maps"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	evpnv1alpha1 "github.com/ironcore-dev/network-operator/api/evpn/v1alpha1"
	poolv1alpha1 "github.com/ironcore-dev/network-operator/api/pool/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/conditions"
)

func TestComputeVNIRouteTarget(t *testing.T) {
	buildFabricAndClaim := func(t *testing.T, asn intstr.IntOrString, value string, allocation evpnv1alpha1.FabricRouteTargetAllocationSpec) (*evpnv1alpha1.Fabric, *poolv1alpha1.Claim) {
		t.Helper()
		fabric := &evpnv1alpha1.Fabric{}
		claim := &poolv1alpha1.Claim{}

		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(map[string]any{
			"spec": map[string]any{
				"overlay": map[string]any{
					"ibgp": map[string]any{
						"asNumber": asn.String(),
					},
				},
			},
		}, fabric); err != nil {
			t.Fatalf("convert Fabric fixture: %v", err)
		}
		if allocation.Strategy == "" {
			allocation.Strategy = evpnv1alpha1.RouteTargetAllocationStrategyASNDerived
		}
		fabric.Spec.Overlay.RouteTargetAllocation = allocation

		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(map[string]any{
			"status": map[string]any{
				"value": value,
			},
		}, claim); err != nil {
			t.Fatalf("convert Claim fixture: %v", err)
		}

		return fabric, claim
	}

	t.Run("encodes RFC 8365 route targets", func(t *testing.T) {
		tests := []struct {
			name       string
			asn        intstr.IntOrString
			allocation evpnv1alpha1.FabricRouteTargetAllocationSpec
			value      string
			wantVNI    uint64
			wantRT     string
		}{
			{name: "integer ASN and lowest VNI", asn: intstr.FromInt(1), value: "1", wantVNI: uint64(1), wantRT: "1:268435457"},
			{name: "string ASN and highest VNI", asn: intstr.FromString("65535"), value: "16777214", wantVNI: uint64(16777214), wantRT: "65535:285212670"},
			{
				name: "explicit ASN-derived allocation", asn: intstr.FromInt(65000), value: "10000", wantVNI: 10000, wantRT: "65000:268445456",
				allocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{Strategy: evpnv1alpha1.RouteTargetAllocationStrategyASNDerived},
			},
			{
				name: "fixed allocation with four-byte ASN", asn: intstr.FromInt(65536), value: "10000", wantVNI: 10000, wantRT: "500:268445456",
				allocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
					Strategy:                 evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministrator,
					FixedGlobalAdministrator: new(int32(500)),
				},
			},
			{
				name: "fixed allocation with dotted ASN", asn: intstr.FromString("1.1"), value: "10000", wantVNI: 10000, wantRT: "500:268445456",
				allocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
					Strategy:                 evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministrator,
					FixedGlobalAdministrator: new(int32(500)),
				},
			},
			{
				name: "fixed allocation with highest Global Administrator and VNI", asn: intstr.FromInt(65536), value: "16777214", wantVNI: 16777214, wantRT: "65535:285212670",
				allocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
					Strategy:                 evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministrator,
					FixedGlobalAdministrator: new(int32(65535)),
				},
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fabric, claim := buildFabricAndClaim(t, tt.asn, tt.value, tt.allocation)
				vni, rts, err := computeVNIRouteTargetFromClaim(claim, v1alpha1.ReadyCondition, map[string]*evpnv1alpha1.Fabric{"leaf": fabric}, claim)
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if vni != tt.wantVNI {
					t.Fatalf("vni = %d, want %d", vni, tt.wantVNI)
				}
				if rt := rts["leaf"]; len(rts) != 1 || rt != tt.wantRT {
					t.Fatalf("route targets = %v, want leaf: %q", rts, tt.wantRT)
				}
			})
		}
	})

	t.Run("classifies invalid inputs", func(t *testing.T) {
		tests := []struct {
			name       string
			asn        intstr.IntOrString
			allocation evpnv1alpha1.FabricRouteTargetAllocationSpec
			vni        string
			reason     string
		}{
			{name: "zero ASN", asn: intstr.FromInt(0), vni: "1", reason: evpnv1alpha1.UnsupportedASNumberReason},
			{name: "four-byte ASN", asn: intstr.FromInt(65536), vni: "1", reason: evpnv1alpha1.UnsupportedASNumberReason},
			{name: "dotted ASN", asn: intstr.FromString("1.1"), vni: "1", reason: evpnv1alpha1.UnsupportedASNumberReason},
			{name: "zero VNI", asn: intstr.FromInt(65000), vni: "0", reason: evpnv1alpha1.InvalidVNIReason},
			{name: "reserved VNI", asn: intstr.FromInt(65000), vni: "16777215", reason: evpnv1alpha1.InvalidVNIReason},
			{name: "VNI overflow", asn: intstr.FromInt(65000), vni: "16777216", reason: evpnv1alpha1.InvalidVNIReason},
			{name: "malformed VNI", asn: intstr.FromInt(65000), vni: "invalid", reason: evpnv1alpha1.InvalidVNIReason},
			{
				name: "fixed allocation with reserved VNI", asn: intstr.FromInt(65536), vni: "16777215", reason: evpnv1alpha1.InvalidVNIReason,
				allocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
					Strategy:                 evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministrator,
					FixedGlobalAdministrator: new(int32(500)),
				},
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fabric, claim := buildFabricAndClaim(t, tt.asn, tt.vni, tt.allocation)
				_, rts, err := computeVNIRouteTargetFromClaim(claim, v1alpha1.ReadyCondition, map[string]*evpnv1alpha1.Fabric{"leaf": fabric}, claim)
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if rts != nil {
					t.Fatalf("route targets = %v, want nil", rts)
				}
				condition := conditions.Get(claim, v1alpha1.ReadyCondition)
				if condition == nil || condition.Reason != tt.reason {
					t.Fatalf("Ready condition = %+v, want reason %q", condition, tt.reason)
				}
			})
		}
	})

	t.Run("derives route targets from a pinned VNI label", func(t *testing.T) {
		tests := []struct {
			name       string
			asn        intstr.IntOrString
			allocation evpnv1alpha1.FabricRouteTargetAllocationSpec
			vni        string
			wantVNI    uint64
			wantRT     string
		}{
			{name: "integer ASN and lowest VNI", asn: intstr.FromInt(1), vni: "1", wantVNI: 1, wantRT: "1:268435457"},
			{name: "string ASN and highest VNI", asn: intstr.FromString("65535"), vni: "16777214", wantVNI: 16777214, wantRT: "65535:285212670"},
			{
				name: "fixed allocation with four-byte ASN", asn: intstr.FromInt(65536), vni: "10000", wantVNI: 10000, wantRT: "500:268445456",
				allocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
					Strategy:                 evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministrator,
					FixedGlobalAdministrator: new(int32(500)),
				},
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fabric, claim := buildFabricAndClaim(t, tt.asn, "", tt.allocation)
				vni, rts, err := computeVNIRouteTargetFromLabel(claim, v1alpha1.ReadyCondition, map[string]*evpnv1alpha1.Fabric{"leaf": fabric}, tt.vni)
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if vni != tt.wantVNI {
					t.Fatalf("vni = %d, want %d", vni, tt.wantVNI)
				}
				if rt := rts["leaf"]; len(rts) != 1 || rt != tt.wantRT {
					t.Fatalf("route targets = %v, want leaf: %q", rts, tt.wantRT)
				}
			})
		}
	})

	t.Run("classifies invalid pinned VNI labels", func(t *testing.T) {
		tests := []struct {
			name       string
			asn        intstr.IntOrString
			allocation evpnv1alpha1.FabricRouteTargetAllocationSpec
			vni        string
			reason     string
		}{
			{name: "zero ASN", asn: intstr.FromInt(0), vni: "1", reason: evpnv1alpha1.UnsupportedASNumberReason},
			{name: "four-byte ASN", asn: intstr.FromInt(65536), vni: "1", reason: evpnv1alpha1.UnsupportedASNumberReason},
			{name: "dotted ASN", asn: intstr.FromString("1.1"), vni: "1", reason: evpnv1alpha1.UnsupportedASNumberReason},
			{name: "zero VNI", asn: intstr.FromInt(65000), vni: "0", reason: evpnv1alpha1.InvalidVNIReason},
			{name: "reserved VNI", asn: intstr.FromInt(65000), vni: "16777215", reason: evpnv1alpha1.InvalidVNIReason},
			{name: "VNI overflow", asn: intstr.FromInt(65000), vni: "16777216", reason: evpnv1alpha1.InvalidVNIReason},
			{name: "malformed VNI", asn: intstr.FromInt(65000), vni: "invalid", reason: evpnv1alpha1.InvalidVNIReason},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fabric, claim := buildFabricAndClaim(t, tt.asn, "", tt.allocation)
				_, rts, err := computeVNIRouteTargetFromLabel(claim, v1alpha1.ReadyCondition, map[string]*evpnv1alpha1.Fabric{"leaf": fabric}, tt.vni)
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if rts != nil {
					t.Fatalf("route targets = %v, want nil", rts)
				}
				condition := conditions.Get(claim, v1alpha1.ReadyCondition)
				if condition == nil || condition.Reason != tt.reason {
					t.Fatalf("Ready condition = %+v, want reason %q", condition, tt.reason)
				}
			})
		}
	})

	t.Run("derives route targets per Device Fabric", func(t *testing.T) {
		fabric1, claim := buildFabricAndClaim(t, intstr.FromInt(65001), "10000", evpnv1alpha1.FabricRouteTargetAllocationSpec{})
		fabric2, _ := buildFabricAndClaim(t, intstr.FromInt(65002), "", evpnv1alpha1.FabricRouteTargetAllocationSpec{})
		fabric1.Name, fabric2.Name = "fabric1", "fabric2"
		vni, rts, err := computeVNIRouteTargetFromClaim(claim, v1alpha1.ReadyCondition, map[string]*evpnv1alpha1.Fabric{"leaf1": fabric1, "leaf2": fabric2}, claim)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if vni != 10000 {
			t.Fatalf("vni = %d, want 10000", vni)
		}
		want := map[string]string{"leaf1": "65001:268445456", "leaf2": "65002:268445456"}
		if !maps.Equal(rts, want) {
			t.Fatalf("route targets = %v, want %v", rts, want)
		}
	})

	t.Run("rejects route targets when one Fabric is unsupported", func(t *testing.T) {
		fabric1, claim := buildFabricAndClaim(t, intstr.FromInt(65001), "10000", evpnv1alpha1.FabricRouteTargetAllocationSpec{})
		fabric2, _ := buildFabricAndClaim(t, intstr.FromInt(65536), "", evpnv1alpha1.FabricRouteTargetAllocationSpec{})
		fabric1.Name, fabric2.Name = "fabric1", "fabric2"
		_, rts, err := computeVNIRouteTargetFromClaim(claim, v1alpha1.ReadyCondition, map[string]*evpnv1alpha1.Fabric{"leaf1": fabric1, "leaf2": fabric2}, claim)
		if err == nil {
			t.Fatalf("expected error, got nil")
		}
		if rts != nil {
			t.Fatalf("route targets = %v, want nil", rts)
		}
		condition := conditions.Get(claim, v1alpha1.ReadyCondition)
		if condition == nil || condition.Reason != evpnv1alpha1.UnsupportedASNumberReason {
			t.Fatalf("Ready condition = %+v, want reason %q", condition, evpnv1alpha1.UnsupportedASNumberReason)
		}
	})
}
