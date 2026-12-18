// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"context"
	"fmt"

	"sigs.k8s.io/controller-runtime/pkg/client"

	evpnv1alpha1 "github.com/ironcore-dev/network-operator/api/evpn/v1alpha1"
)

// validateRouteTargetStrategy ensures a DangerouslySetRouteTargetStrategyLabel value names a supported
// strategy and, for the fixed Global Administrator strategies, that the namespace Fabric provides
// fixedGlobalAdministrator. ASNDerived needs no lookup: the AS number is validated by the controller.
func validateRouteTargetStrategy(ctx context.Context, c client.Reader, ns, value string) error {
	switch evpnv1alpha1.RouteTargetAllocationStrategy(value) {
	case evpnv1alpha1.RouteTargetAllocationStrategyASNDerived:
		return nil
	case evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministrator, evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministratorRawVNI:
		fabrics := &evpnv1alpha1.FabricList{}
		if err := c.List(ctx, fabrics, client.InNamespace(ns)); err != nil {
			return fmt.Errorf("list Fabrics: %w", err)
		}
		if len(fabrics.Items) == 0 {
			return nil
		}
		// Only the first Fabric is checked, the same assumption as validatePinnedVNINotInPoolRange. The
		// controller selects the Fabric by Devices and rejects a missing fixedGlobalAdministrator itself.
		fabric := &fabrics.Items[0]
		if fabric.Spec.Overlay.RouteTargetAllocation.FixedGlobalAdministrator == nil {
			return fmt.Errorf("label %q sets route target allocation strategy %q, but Fabric %q has no fixedGlobalAdministrator", evpnv1alpha1.DangerouslySetRouteTargetStrategyLabel, value, fabric.Name)
		}
		return nil
	default:
		return fmt.Errorf("label %q has unsupported route target allocation strategy %q, want one of %s, %s or %s",
			evpnv1alpha1.DangerouslySetRouteTargetStrategyLabel, value,
			evpnv1alpha1.RouteTargetAllocationStrategyASNDerived,
			evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministrator,
			evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministratorRawVNI)
	}
}
