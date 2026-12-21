// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package evpn

import (
	"fmt"
	"strconv"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	evpnv1alpha1 "github.com/ironcore-dev/network-operator/api/evpn/v1alpha1"
	poolv1alpha1 "github.com/ironcore-dev/network-operator/api/pool/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/conditions"
)

// maxVNI is the inclusive upper bound for a VXLAN Network Identifier usable for RFC 8365 auto-derivation.
const maxVNI = 16777214

func computeVNIRouteTargetFromClaim(owner conditions.Setter, fabric *evpnv1alpha1.Fabric, strategy evpnv1alpha1.RouteTargetAllocationStrategy, routed bool, claim *poolv1alpha1.Claim) (vni uint64, rt string, err error) {
	vni, err = strconv.ParseUint(claim.Status.Value, 10, 24)
	if err != nil || vni == 0 || vni > maxVNI {
		conditions.Set(owner, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.InvalidVNIReason,
			Message: fmt.Sprintf("Claim %q has invalid VNI %q", claim.Name, claim.Status.Value),
		})
		return 0, "", reconcile.TerminalError(fmt.Errorf("claim %q has invalid VNI %q", claim.Name, claim.Status.Value))
	}
	rt, err = computeVNIRouteTarget(owner, fabric, strategy, routed, vni)
	return vni, rt, err
}

func computeVNIRouteTargetFromLabel(owner conditions.Setter, fabric *evpnv1alpha1.Fabric, strategy evpnv1alpha1.RouteTargetAllocationStrategy, routed bool, label string) (vni uint64, rt string, err error) {
	vni, err = strconv.ParseUint(label, 10, 24)
	if err != nil || vni == 0 || vni > maxVNI {
		conditions.Set(owner, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.InvalidVNIReason,
			Message: fmt.Sprintf("Pinned VNI %q is invalid", label),
		})
		return 0, "", reconcile.TerminalError(fmt.Errorf("parse pinned VNI %q: %w", label, err))
	}
	rt, err = computeVNIRouteTarget(owner, fabric, strategy, routed, vni)
	return vni, rt, err
}

// computeVNIRouteTarget computes the auto-derived route target for a VNI using strategy, which is the
// Fabric's allocation strategy or a RoutingDomain override; the Global Administrator inputs always come
// from the Fabric. ASNDerived uses the fabric ASN as the Global Administrator (RFC 8365).
// FixedGlobalAdministrator and FixedGlobalAdministratorRawVNI pin it so the same VNI derives identical
// route targets across fabrics. Every strategy uses a 2-octet Global Administrator. routed marks a
// RoutingDomain VRF route target, whose Local Administrator is the raw VNI under
// FixedGlobalAdministratorRawVNI; all other route targets use the RFC 8365 Local Administrator.
func computeVNIRouteTarget(owner conditions.Setter, fabric *evpnv1alpha1.Fabric, strategy evpnv1alpha1.RouteTargetAllocationStrategy, routed bool, vni uint64) (rt string, err error) {
	var globalAdministrator uint64
	switch strategy {
	case evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministrator, evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministratorRawVNI:
		// CEL requires fixedGlobalAdministrator for the Fabric's own Fixed* strategy, but not for a RoutingDomain override.
		fixed := fabric.Spec.Overlay.RouteTargetAllocation.FixedGlobalAdministrator
		if fixed == nil {
			conditions.Set(owner, metav1.Condition{
				Type:    v1alpha1.ReadyCondition,
				Status:  metav1.ConditionFalse,
				Reason:  evpnv1alpha1.UnsupportedRouteTargetAllocationStrategyReason,
				Message: fmt.Sprintf("Fabric %q has no fixedGlobalAdministrator for route target allocation strategy %q", fabric.Name, strategy),
			})
			return "", reconcile.TerminalError(fmt.Errorf("fabric %q has no fixedGlobalAdministrator for route target allocation strategy %q", fabric.Name, strategy))
		}
		// The fixed value replaces the ASN, so the fabric ASN may be 4-octet.
		globalAdministrator = uint64(*fixed) // #nosec G115 -- the API bounds fixedGlobalAdministrator to 1..65535.
	case evpnv1alpha1.RouteTargetAllocationStrategyASNDerived:
		asNumber := fabric.Spec.Overlay.IBGP.ASNumber.String()
		// ASNDerived requires a 2-byte ASN; bit size 16 rejects larger and dotted ASNs.
		asn, err := strconv.ParseUint(asNumber, 10, 16)
		if err != nil || asn == 0 {
			conditions.Set(owner, metav1.Condition{
				Type:    v1alpha1.ReadyCondition,
				Status:  metav1.ConditionFalse,
				Reason:  evpnv1alpha1.UnsupportedASNumberReason,
				Message: fmt.Sprintf("Fabric %q has unsupported AS number %q, want 1..65535", fabric.Name, asNumber),
			})
			return "", reconcile.TerminalError(fmt.Errorf("fabric %q has unsupported AS number %q, want 1..65535", fabric.Name, asNumber))
		}
		globalAdministrator = asn
	default:
		conditions.Set(owner, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.UnsupportedRouteTargetAllocationStrategyReason,
			Message: fmt.Sprintf("Fabric %q has unsupported route target allocation strategy %q", fabric.Name, strategy),
		})
		return "", reconcile.TerminalError(fmt.Errorf("fabric %q has unsupported route target allocation strategy %q", fabric.Name, strategy))
	}

	var localAdministrator uint32
	if routed && strategy == evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministratorRawVNI {
		// The raw VNI stays below 2^24, so it cannot collide with an RFC 8365 value (at least 2^28).
		localAdministrator = uint32(vni) // #nosec G115 -- VNI is validated to 1..16777214 by the RoutingDomain webhook and Claim parsing, within uint32.
	} else {
		// RFC 8365 divides the 32-bit local administrator as follows:
		//
		//	bit 31       bits 30..28  bits 27..24  bits 23..0
		//	+------------+------------+------------+----------------+
		//	| A          | Type       | Domain ID  | Service ID     |
		//	| 1 bit      | 3 bits     | 4 bits     | 24 bits        |
		//	+------------+------------+------------+----------------+
		//
		// A=0 means auto-derived, Type=1 means VXLAN, Domain ID=0, and Service ID is the VNI.
		localAdministrator = uint32(1<<28) | uint32(vni) // #nosec G115 -- VNI is validated to 1..16777214 by the RoutingDomain webhook and Claim parsing, within uint32.
	}

	// Represent the route target in global-administrator:local-administrator notation.
	rt = fmt.Sprintf("%d:%d", globalAdministrator, localAdministrator)

	return rt, nil
}
