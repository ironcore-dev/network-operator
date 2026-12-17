// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package evpn

import (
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

	// effectiveStrategy returns override when set and the Fabric's strategy otherwise.
	effectiveStrategy := func(fabric *evpnv1alpha1.Fabric, override evpnv1alpha1.RouteTargetAllocationStrategy) evpnv1alpha1.RouteTargetAllocationStrategy {
		if override != "" {
			return override
		}
		return fabric.Spec.Overlay.RouteTargetAllocation.Strategy
	}

	t.Run("encodes route targets", func(t *testing.T) {
		tests := []struct {
			name       string
			asn        intstr.IntOrString
			allocation evpnv1alpha1.FabricRouteTargetAllocationSpec
			strategy   evpnv1alpha1.RouteTargetAllocationStrategy
			routed     bool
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
			{
				name: "raw VNI allocation for a routed route target", asn: intstr.FromInt(65536), value: "501", routed: true, wantVNI: 501, wantRT: "1:501",
				allocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
					Strategy:                 evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministratorRawVNI,
					FixedGlobalAdministrator: new(int32(1)),
				},
			},
			{
				name: "raw VNI allocation for a non-routed route target", asn: intstr.FromInt(65536), value: "501", wantVNI: 501, wantRT: "1:268435957",
				allocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
					Strategy:                 evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministratorRawVNI,
					FixedGlobalAdministrator: new(int32(1)),
				},
			},
			{
				name: "raw VNI allocation with highest VNI", asn: intstr.FromInt(65536), value: "16777214", routed: true, wantVNI: 16777214, wantRT: "1:16777214",
				allocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
					Strategy:                 evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministratorRawVNI,
					FixedGlobalAdministrator: new(int32(1)),
				},
			},
			{
				name: "raw VNI override on a fixed allocation", asn: intstr.FromInt(65536), value: "501", routed: true, wantVNI: 501, wantRT: "1:501",
				strategy: evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministratorRawVNI,
				allocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
					Strategy:                 evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministrator,
					FixedGlobalAdministrator: new(int32(1)),
				},
			},
			{
				name: "ASN-derived override on a raw VNI allocation", asn: intstr.FromInt(65000), value: "501", routed: true, wantVNI: 501, wantRT: "65000:268435957",
				strategy: evpnv1alpha1.RouteTargetAllocationStrategyASNDerived,
				allocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
					Strategy:                 evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministratorRawVNI,
					FixedGlobalAdministrator: new(int32(1)),
				},
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fabric, claim := buildFabricAndClaim(t, tt.asn, tt.value, tt.allocation)
				vni, rt, err := computeVNIRouteTargetFromClaim(claim, fabric, effectiveStrategy(fabric, tt.strategy), tt.routed, claim)
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if vni != tt.wantVNI {
					t.Fatalf("vni = %d, want %d", vni, tt.wantVNI)
				}
				if rt != tt.wantRT {
					t.Fatalf("rt = %q, want %q", rt, tt.wantRT)
				}
			})
		}
	})

	t.Run("classifies invalid inputs", func(t *testing.T) {
		tests := []struct {
			name       string
			asn        intstr.IntOrString
			allocation evpnv1alpha1.FabricRouteTargetAllocationSpec
			strategy   evpnv1alpha1.RouteTargetAllocationStrategy
			routed     bool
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
			{
				name: "fixed allocation without Global Administrator", asn: intstr.FromInt(65000), vni: "1", reason: evpnv1alpha1.UnsupportedRouteTargetAllocationStrategyReason,
				allocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{Strategy: evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministrator},
			},
			{
				name: "raw VNI override without Global Administrator", asn: intstr.FromInt(65000), vni: "1", routed: true, reason: evpnv1alpha1.UnsupportedRouteTargetAllocationStrategyReason,
				strategy: evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministratorRawVNI,
			},
			{
				name: "unknown strategy", asn: intstr.FromInt(65000), vni: "1", reason: evpnv1alpha1.UnsupportedRouteTargetAllocationStrategyReason,
				strategy: evpnv1alpha1.RouteTargetAllocationStrategy("Unknown"),
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fabric, claim := buildFabricAndClaim(t, tt.asn, tt.vni, tt.allocation)
				_, rt, err := computeVNIRouteTargetFromClaim(claim, fabric, effectiveStrategy(fabric, tt.strategy), tt.routed, claim)
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if rt != "" {
					t.Fatalf("rt = %q, want empty", rt)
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
			routed     bool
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
			{
				name: "raw VNI allocation for a routed route target", asn: intstr.FromInt(65536), vni: "501", routed: true, wantVNI: 501, wantRT: "1:501",
				allocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
					Strategy:                 evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministratorRawVNI,
					FixedGlobalAdministrator: new(int32(1)),
				},
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fabric, claim := buildFabricAndClaim(t, tt.asn, "", tt.allocation)
				vni, rt, err := computeVNIRouteTargetFromLabel(claim, fabric, fabric.Spec.Overlay.RouteTargetAllocation.Strategy, tt.routed, tt.vni)
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if vni != tt.wantVNI {
					t.Fatalf("vni = %d, want %d", vni, tt.wantVNI)
				}
				if rt != tt.wantRT {
					t.Fatalf("rt = %q, want %q", rt, tt.wantRT)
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
				_, rt, err := computeVNIRouteTargetFromLabel(claim, fabric, fabric.Spec.Overlay.RouteTargetAllocation.Strategy, false, tt.vni)
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if rt != "" {
					t.Fatalf("rt = %q, want empty", rt)
				}
				condition := conditions.Get(claim, v1alpha1.ReadyCondition)
				if condition == nil || condition.Reason != tt.reason {
					t.Fatalf("Ready condition = %+v, want reason %q", condition, tt.reason)
				}
			})
		}
	})
}
