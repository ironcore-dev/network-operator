// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package evpn

import (
	"fmt"
	"strconv"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	evpnv1alpha1 "github.com/ironcore-dev/network-operator/api/evpn/v1alpha1"
	poolv1alpha1 "github.com/ironcore-dev/network-operator/api/pool/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/conditions"
)

// maxVNI is the inclusive upper bound for a VXLAN Network Identifier usable for RFC 8365 auto-derivation.
const maxVNI = 16777214

func computeVNIRouteTargetFromClaim(owner conditions.Setter, conditionType string, fabrics map[string]*evpnv1alpha1.Fabric, claim *poolv1alpha1.Claim) (vni uint64, routeTargets map[string]string, err error) {
	vni, err = strconv.ParseUint(claim.Status.Value, 10, 24)
	if err != nil || vni == 0 || vni > maxVNI {
		conditions.Set(owner, metav1.Condition{
			Type:    conditionType,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.InvalidVNIReason,
			Message: fmt.Sprintf("Claim %q has invalid VNI %q", claim.Name, claim.Status.Value),
		})
		return 0, nil, reconcile.TerminalError(fmt.Errorf("claim %q has invalid VNI %q", claim.Name, claim.Status.Value))
	}
	routeTargets, err = computeVNIRouteTargets(owner, conditionType, fabrics, vni)
	return vni, routeTargets, err
}

func computeVNIRouteTargetFromLabel(owner conditions.Setter, conditionType string, fabrics map[string]*evpnv1alpha1.Fabric, label string) (vni uint64, routeTargets map[string]string, err error) {
	vni, err = strconv.ParseUint(label, 10, 24)
	if err != nil || vni == 0 || vni > maxVNI {
		conditions.Set(owner, metav1.Condition{
			Type:    conditionType,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.InvalidVNIReason,
			Message: fmt.Sprintf("Pinned VNI %q is invalid", label),
		})
		return 0, nil, reconcile.TerminalError(fmt.Errorf("parse pinned VNI %q: %w", label, err))
	}
	routeTargets, err = computeVNIRouteTargets(owner, conditionType, fabrics, vni)
	return vni, routeTargets, err
}

// computeVNIRouteTargets computes the route target once per distinct Fabric and returns it keyed by Device name.
func computeVNIRouteTargets(owner conditions.Setter, conditionType string, fabrics map[string]*evpnv1alpha1.Fabric, vni uint64) (map[string]string, error) {
	byFabric := make(map[string]string)
	for _, fabric := range uniqueFabrics(fabrics) {
		rt, err := computeVNIRouteTarget(owner, conditionType, fabric, vni)
		if err != nil {
			return nil, err
		}
		byFabric[fabric.Name] = rt
	}
	routeTargets := make(map[string]string, len(fabrics))
	for device, fabric := range fabrics {
		routeTargets[device] = byFabric[fabric.Name]
	}
	return routeTargets, nil
}

// computeVNIRouteTarget computes the auto-derived route target for a VNI using the Fabric's allocation strategy.
// ASNDerived uses the fabric ASN as the Global Administrator (RFC 8365).
// FixedGlobalAdministrator pins it so the same VNI derives identical route
// targets across fabrics. Both strategies use a 2-octet Global Administrator
// to leave room for the 24-bit VNI in the Local Administrator.
func computeVNIRouteTarget(owner conditions.Setter, conditionType string, fabric *evpnv1alpha1.Fabric, vni uint64) (rt string, err error) {
	var globalAdministrator uint64
	allocation := fabric.Spec.Overlay.RouteTargetAllocation
	switch allocation.Strategy {
	case evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministrator:
		// The fixed value replaces the ASN, so the fabric ASN may be 4-octet.
		globalAdministrator = uint64(*allocation.FixedGlobalAdministrator) // #nosec G115 -- the API bounds fixedGlobalAdministrator to 1..65535.
	case evpnv1alpha1.RouteTargetAllocationStrategyASNDerived:
		asNumber := fabric.Spec.Overlay.IBGP.ASNumber.String()
		// ASNDerived requires a 2-byte ASN; bit size 16 rejects larger and dotted ASNs.
		asn, err := strconv.ParseUint(asNumber, 10, 16)
		if err != nil || asn == 0 {
			conditions.Set(owner, metav1.Condition{
				Type:    conditionType,
				Status:  metav1.ConditionFalse,
				Reason:  evpnv1alpha1.UnsupportedASNumberReason,
				Message: fmt.Sprintf("Fabric %q has unsupported AS number %q, want 1..65535", fabric.Name, asNumber),
			})
			return "", reconcile.TerminalError(fmt.Errorf("fabric %q has unsupported AS number %q, want 1..65535", fabric.Name, asNumber))
		}
		globalAdministrator = asn
	default:
		conditions.Set(owner, metav1.Condition{
			Type:    conditionType,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.UnsupportedRouteTargetAllocationStrategyReason,
			Message: fmt.Sprintf("Fabric %q has unsupported route target allocation strategy %q", fabric.Name, allocation.Strategy),
		})
		return "", reconcile.TerminalError(fmt.Errorf("fabric %q has unsupported route target allocation strategy %q", fabric.Name, allocation.Strategy))
	}

	// RFC 8365 divides the 32-bit local administrator as follows:
	//
	//	bit 31       bits 30..28  bits 27..24  bits 23..0
	//	+------------+------------+------------+----------------+
	//	| A          | Type       | Domain ID  | Service ID     |
	//	| 1 bit      | 3 bits     | 4 bits     | 24 bits        |
	//	+------------+------------+------------+----------------+
	//
	// A=0 means auto-derived, Type=1 means VXLAN, Domain ID=0, and Service ID is the VNI.
	localAdministrator := uint32(1<<28) | uint32(vni) // #nosec G115 -- VNI is validated to 1..16777214 by the RoutingDomain webhook and Claim parsing, within uint32.

	// Represent the route target in global-administrator:local-administrator notation.
	rt = fmt.Sprintf("%d:%d", globalAdministrator, localAdministrator)

	return rt, nil
}
