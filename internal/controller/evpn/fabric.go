// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package evpn

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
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

// selectFabrics selects the unique Fabric for each of the given Devices, keyed by Device name.
func selectFabrics(devices map[string]*v1alpha1.Device, fabrics []evpnv1alpha1.Fabric) (map[string]*evpnv1alpha1.Fabric, error) {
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
	result := make(map[string]*evpnv1alpha1.Fabric, len(devices))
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
			result[name] = matched
		default:
			errs = append(errs, fmt.Errorf("device %q matches %d fabrics %q, want exactly one", device.Name, len(matches), matches))
		}
	}
	if len(errs) > 0 {
		return nil, kerrors.NewAggregate(errs)
	}
	return result, nil
}

// uniqueFabrics returns the distinct Fabrics of the given Device to Fabric mapping, sorted by name.
func uniqueFabrics(fabrics map[string]*evpnv1alpha1.Fabric) []*evpnv1alpha1.Fabric {
	byName := make(map[string]*evpnv1alpha1.Fabric, len(fabrics))
	for _, fabric := range fabrics {
		byName[fabric.Name] = fabric
	}
	result := make([]*evpnv1alpha1.Fabric, 0, len(byName))
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		result = append(result, byName[name])
	}
	return result
}

func resolveFabrics(ctx context.Context, c client.Reader, owner conditions.Setter, conditionType, namespace string, devices map[string]*v1alpha1.Device,
) (map[string]*evpnv1alpha1.Fabric, error) {
	fabrics := &evpnv1alpha1.FabricList{}
	if err := c.List(ctx, fabrics, client.InNamespace(namespace)); err != nil {
		return nil, fmt.Errorf("list fabrics: %w", err)
	}
	result, err := selectFabrics(devices, fabrics.Items)
	if err != nil {
		conditions.Set(owner, metav1.Condition{
			Type:    conditionType,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.FabricResolutionFailedReason,
			Message: err.Error(),
		})
		return nil, reconcile.TerminalError(err)
	}
	for _, fabric := range uniqueFabrics(result) {
		if fabric.Spec.Overlay.IBGP == nil {
			conditions.Set(owner, metav1.Condition{
				Type:    conditionType,
				Status:  metav1.ConditionFalse,
				Reason:  evpnv1alpha1.UnsupportedASNumberReason,
				Message: fmt.Sprintf("Fabric %q has no iBGP configuration", fabric.Name),
			})
			return nil, reconcile.TerminalError(fmt.Errorf("fabric %q has no iBGP configuration", fabric.Name))
		}
	}
	return result, nil
}

// collectFabrics returns the existing Fabrics referenced by refs, deduplicated and sorted by name.
func collectFabrics(ctx context.Context, c client.Reader, namespace string, refs []v1alpha1.TypedLocalObjectReference) ([]*evpnv1alpha1.Fabric, error) {
	names := make(map[string]struct{}, len(refs))
	for i := range refs {
		names[refs[i].Name] = struct{}{}
	}
	fabrics := make([]*evpnv1alpha1.Fabric, 0, len(names))
	for _, name := range slices.Sorted(maps.Keys(names)) {
		fabric := &evpnv1alpha1.Fabric{}
		if err := c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, fabric); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return nil, fmt.Errorf("get fabric %q: %w", name, err)
		}
		fabrics = append(fabrics, fabric)
	}
	return fabrics, nil
}

// checkVNIPool reports a FabricConflict unless all Fabrics, and the Claim if it references a pool, use the same VNI pool.
func checkVNIPool(owner conditions.Setter, conditionType string, fabrics []*evpnv1alpha1.Fabric, claim *poolv1alpha1.Claim) error {
	var want *v1alpha1.TypedLocalObjectReference
	if claim != nil && claim.Spec.PoolRef.Name != "" {
		want = &claim.Spec.PoolRef
	}
	disagree := false
	pools := make([]string, len(fabrics))
	for i, fabric := range fabrics {
		disagree = disagree || fabric.Spec.VNIPool != fabrics[0].Spec.VNIPool
		pools[i] = fmt.Sprintf("%q (%q)", fabric.Name, fabric.Spec.VNIPool.Name)
	}
	var msg string
	switch {
	case disagree:
		msg = "Fabrics reference different VNI pools: " + strings.Join(pools, ", ")
		if want != nil {
			msg += fmt.Sprintf(", want %q", want.Name)
		}
	case want != nil && len(fabrics) > 0 && fabrics[0].Spec.VNIPool != *want:
		msg = fmt.Sprintf("Fabrics reference VNI pool %q, want %q of Claim %q", fabrics[0].Spec.VNIPool.Name, want.Name, claim.Name)
	default:
		return nil
	}
	conditions.Set(owner, metav1.Condition{
		Type:    conditionType,
		Status:  metav1.ConditionFalse,
		Reason:  evpnv1alpha1.FabricConflictReason,
		Message: msg,
	})
	return reconcile.TerminalError(errors.New(msg))
}

// resolveVNIClaim creates or updates a Claim owned by all given Fabrics and returns it after allocation.
func resolveVNIClaim(ctx context.Context, c client.Client, owner conditions.Setter, conditionType string, fabrics []*evpnv1alpha1.Fabric, claim *poolv1alpha1.Claim, labels map[string]string) (*poolv1alpha1.Claim, error) {
	var conflict error
	_, err := controllerutil.CreateOrPatch(ctx, c, claim, func() error {
		conflict = checkVNIPool(owner, conditionType, fabrics, claim)
		if conflict != nil {
			return conflict
		}
		if claim.Labels == nil {
			claim.Labels = make(map[string]string)
		}
		maps.Copy(claim.Labels, labels)
		delete(claim.Labels, evpnv1alpha1.FabricLabel)
		if claim.Spec.PoolRef.Name == "" {
			claim.Spec.PoolRef = fabrics[0].Spec.VNIPool
		}
		claim.OwnerReferences = slices.DeleteFunc(claim.OwnerReferences, func(ref metav1.OwnerReference) bool {
			return ref.APIVersion == evpnv1alpha1.GroupVersion.String() && ref.Kind == "Fabric"
		})
		if rd, ok := owner.(*overlayv1alpha1.RoutingDomain); ok {
			if err := controllerutil.SetOwnerReference(rd, claim, c.Scheme()); err != nil {
				return err
			}
		}
		for _, fabric := range fabrics {
			if err := controllerutil.SetOwnerReference(fabric, claim, c.Scheme()); err != nil {
				return err
			}
		}
		return nil
	})
	if conflict != nil {
		return nil, conflict
	}
	if err != nil {
		return nil, fmt.Errorf("reconcile VNI claim %q: %w", claim.Name, err)
	}
	allocated := conditions.Get(claim, poolv1alpha1.AllocatedCondition)
	if allocated == nil || allocated.Status != metav1.ConditionTrue || claim.Status.Value == "" || !claim.DeletionTimestamp.IsZero() {
		conditions.Set(owner, metav1.Condition{
			Type:    conditionType,
			Status:  metav1.ConditionFalse,
			Reason:  v1alpha1.WaitingForDependenciesReason,
			Message: fmt.Sprintf("Waiting for VNI claim %q to be allocated", claim.Name),
		})
		return nil, nil //nolint:nilnil // The Claim watch retriggers reconciliation after allocation or deletion.
	}
	return claim, nil
}
