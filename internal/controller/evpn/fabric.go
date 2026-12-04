// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package evpn

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	kerrors "k8s.io/apimachinery/pkg/util/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	evpnv1alpha1 "github.com/ironcore-dev/network-operator/api/evpn/v1alpha1"
	overlayv1alpha1 "github.com/ironcore-dev/network-operator/api/overlay/v1alpha1"
	poolv1alpha1 "github.com/ironcore-dev/network-operator/api/pool/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/conditions"
)

// selectFabric selects the unique common Fabric for the given Devices.
func selectFabric(devices map[string]*v1alpha1.Device, fabrics []evpnv1alpha1.Fabric) (*evpnv1alpha1.Fabric, error) {
	if len(devices) == 0 {
		return nil, errors.New("no devices selected for fabric resolution")
	}
	selectors := make([]labels.Selector, len(fabrics))
	for i := range fabrics {
		selector, err := metav1.LabelSelectorAsSelector(&fabrics[i].Spec.DeviceSelector)
		if err != nil {
			return nil, fmt.Errorf("parse device selector for fabric: %q: %w", fabrics[i].Name, err)
		}
		selectors[i] = selector
	}
	var fabric *evpnv1alpha1.Fabric
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(devices)) {
		device := devices[name]
		if device == nil {
			errs = append(errs, fmt.Errorf("device %q is nil", name))
			continue
		}
		var matched *evpnv1alpha1.Fabric
		var matches []string
		for i := range fabrics {
			if selectors[i].Matches(labels.Set(device.Labels)) {
				matched = &fabrics[i]
				matches = append(matches, fabrics[i].Name)
			}
		}
		switch len(matches) {
		case 0:
			errs = append(errs, fmt.Errorf("device %q does not match any fabric", device.Name))
		case 1:
			if fabric == nil {
				fabric = matched
				continue
			}
			if client.ObjectKeyFromObject(fabric) != client.ObjectKeyFromObject(matched) {
				errs = append(errs, fmt.Errorf("device %q resolves to fabric %q, want %q", device.Name, matched.Name, fabric.Name))
			}
		default:
			errs = append(errs, fmt.Errorf("device %q matches %d fabrics %q, want exactly one", device.Name, len(matches), matches))
		}
	}
	if len(errs) > 0 {
		return nil, kerrors.NewAggregate(errs)
	}
	return fabric, nil
}

func resolveFabric(ctx context.Context, c client.Reader, owner conditions.Setter, namespace string, devices map[string]*v1alpha1.Device,
) (*evpnv1alpha1.Fabric, error) {
	fabrics := &evpnv1alpha1.FabricList{}
	if err := c.List(ctx, fabrics, client.InNamespace(namespace)); err != nil {
		return nil, fmt.Errorf("list fabrics: %w", err)
	}
	fabric, err := selectFabric(devices, fabrics.Items)
	if err != nil {
		conditions.Set(owner, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.FabricResolutionFailedReason,
			Message: err.Error(),
		})
		return nil, reconcile.TerminalError(err)
	}
	if fabric.Spec.Overlay.IBGP == nil {
		conditions.Set(owner, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.UnsupportedASNumberReason,
			Message: fmt.Sprintf("Fabric %q has no iBGP configuration", fabric.Name),
		})
		return nil, reconcile.TerminalError(fmt.Errorf("fabric %q has no iBGP configuration", fabric.Name))
	}
	return fabric, nil
}

// resolveVNIClaim creates or updates a Fabric-bound Claim and returns it after allocation.
func resolveVNIClaim(ctx context.Context, c client.Client, owner conditions.Setter, fabric *evpnv1alpha1.Fabric, claim *poolv1alpha1.Claim, labels map[string]string) (*poolv1alpha1.Claim, error) {
	bindingConflict := false
	_, err := controllerutil.CreateOrPatch(ctx, c, claim, func() error {
		if controller := metav1.GetControllerOf(claim); controller != nil && (controller.APIVersion != evpnv1alpha1.GroupVersion.String() || controller.Kind != "Fabric" || controller.UID != fabric.UID) {
			bindingConflict = true
			return fmt.Errorf("VNI claim %q is already bound to fabric %q", claim.Name, controller.Name)
		}
		if claim.Labels == nil {
			claim.Labels = make(map[string]string)
		}
		maps.Copy(claim.Labels, labels)
		claim.Labels[evpnv1alpha1.FabricLabel] = fabric.Name
		claim.Spec.PoolRef = fabric.Spec.VNIPool
		if rd, ok := owner.(*overlayv1alpha1.RoutingDomain); ok {
			if err := controllerutil.SetOwnerReference(rd, claim, c.Scheme()); err != nil {
				return err
			}
		}
		return controllerutil.SetControllerReference(fabric, claim, c.Scheme())
	})
	if err != nil {
		if !bindingConflict {
			return nil, fmt.Errorf("reconcile VNI claim %q: %w", claim.Name, err)
		}
		conditions.Set(owner, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.StretchedNetworkNotSupportedReason,
			Message: err.Error(),
		})
		return nil, nil //nolint:nilnil // The condition reports the binding conflict.
	}
	allocated := conditions.Get(claim, poolv1alpha1.AllocatedCondition)
	if allocated == nil || allocated.Status != metav1.ConditionTrue || claim.Status.Value == "" || !claim.DeletionTimestamp.IsZero() {
		conditions.Set(owner, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  v1alpha1.WaitingForDependenciesReason,
			Message: fmt.Sprintf("Waiting for VNI claim %q to be allocated", claim.Name),
		})
		return nil, nil //nolint:nilnil // The Claim watch retriggers reconciliation after allocation or deletion.
	}
	return claim, nil
}
