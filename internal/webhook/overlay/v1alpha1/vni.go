// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"context"
	"fmt"
	"strconv"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	corev1alpha1 "github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	evpnv1alpha1 "github.com/ironcore-dev/network-operator/api/evpn/v1alpha1"
	overlayv1alpha1 "github.com/ironcore-dev/network-operator/api/overlay/v1alpha1"
	poolv1alpha1 "github.com/ironcore-dev/network-operator/api/pool/v1alpha1"
)

// maxVNI is the inclusive upper bound for a VXLAN Network Identifier usable for RFC 8365 auto-derivation.
const maxVNI = 16777214

// validatePinnedVNI parses the DangerouslySetVNILabel value and ensures the VNI is well-formed,
// unique across the owner's namespace, and outside the fabric VNI pool range. owner is the
// resource being validated (a RoutingDomain or NetworkAttachment).
func validatePinnedVNI(ctx context.Context, c client.Client, owner client.Object, value string) error {
	vni, err := parsePinnedVNI(value)
	if err != nil {
		return err
	}
	if err := validatePinnedVNIUnique(ctx, c, owner, vni); err != nil {
		return err
	}
	return validatePinnedVNINotInPoolRange(ctx, c, owner.GetNamespace(), vni)
}

// parsePinnedVNI parses a DangerouslySetVNILabel value and ensures it is an integer in 1..maxVNI.
func parsePinnedVNI(value string) (uint64, error) {
	vni, err := strconv.ParseUint(value, 10, 24)
	if err != nil || vni == 0 || vni > maxVNI {
		return 0, fmt.Errorf("label %q has invalid VNI %q, want an integer in 1..%d", overlayv1alpha1.DangerouslySetVNILabel, value, maxVNI)
	}
	return vni, nil
}

// validatePinnedVNIUnique rejects a pinned VNI that is already claimed by another resource in the
// owner's namespace. RoutingDomains and NetworkAttachments share a single VNI namespace: both pin a
// VNI via the DangerouslySetVNILabel and realize it as an owned EVPNInstance. The uniqueness check
// therefore scans RoutingDomains, NetworkAttachments, and EVPNInstances. owner is the resource being
// validated; it is excluded from the scan by identity (same kind and name) so re-validating an
// existing resource does not flag itself.
func validatePinnedVNIUnique(ctx context.Context, c client.Client, owner client.Object, vni uint64) error {
	ns := client.InNamespace(owner.GetNamespace())

	_, ownerIsRD := owner.(*overlayv1alpha1.RoutingDomain)
	_, ownerIsNA := owner.(*overlayv1alpha1.NetworkAttachment)

	// Reject if another RoutingDomain pins the same VNI via the label.
	rdList := &overlayv1alpha1.RoutingDomainList{}
	if err := c.List(ctx, rdList, ns); err != nil {
		return fmt.Errorf("list RoutingDomains: %w", err)
	}
	for i := range rdList.Items {
		other := &rdList.Items[i]
		if ownerIsRD && other.Name == owner.GetName() {
			continue
		}
		if labelVNIEquals(other.Labels, vni) {
			return fmt.Errorf("VNI %d is already pinned by RoutingDomain %q", vni, other.Name)
		}
	}

	// Reject if another NetworkAttachment pins the same VNI via the label.
	naList := &overlayv1alpha1.NetworkAttachmentList{}
	if err := c.List(ctx, naList, ns); err != nil {
		return fmt.Errorf("list NetworkAttachments: %w", err)
	}
	for i := range naList.Items {
		other := &naList.Items[i]
		if ownerIsNA && other.Name == owner.GetName() {
			continue
		}
		if labelVNIEquals(other.Labels, vni) {
			return fmt.Errorf("VNI %d is already pinned by NetworkAttachment %q", vni, other.Name)
		}
	}

	// Reject if an EVPNInstance not owned by this resource already uses the VNI.
	eviList := &corev1alpha1.EVPNInstanceList{}
	if err := c.List(ctx, eviList, ns); err != nil {
		return fmt.Errorf("list EVPNInstances: %w", err)
	}
	for i := range eviList.Items {
		evi := &eviList.Items[i]
		if uint64(evi.Spec.VNI) != vni { // #nosec G115 -- VNI is validated to 1..16777214, within uint64 range.
			continue
		}
		if metav1.IsControlledBy(evi, owner) {
			continue
		}
		return fmt.Errorf("VNI %d is already in use by EVPNInstance %q", vni, evi.Name)
	}
	return nil
}

// validatePinnedVNINotInPoolRange rejects a pinned VNI that falls within the range of the first
// Fabric's VNI pool in the owner's namespace. Those ranges are reserved for VNIs the operator
// auto-allocates per Fabric; pinning a VNI inside one risks a later collision when the pool hands
// out the same value.
//
// Only the first Fabric's pool is checked: a multi-AZ fabric shares one global VNI pool (see
// EVPNInterconnect) so unique global VNIs are guaranteed, and every Fabric in the namespace
// references the same pool. Checking the first is therefore equivalent to checking all.
func validatePinnedVNINotInPoolRange(ctx context.Context, c client.Client, ns string, vni uint64) error {
	fabrics := &evpnv1alpha1.FabricList{}
	if err := c.List(ctx, fabrics, client.InNamespace(ns)); err != nil {
		return fmt.Errorf("list Fabrics: %w", err)
	}
	if len(fabrics.Items) == 0 {
		return nil
	}
	fabric := &fabrics.Items[0]
	ref := fabric.Spec.VNIPool
	if ref.Kind != "IndexPool" || ref.APIVersion != poolv1alpha1.GroupVersion.String() {
		return nil
	}
	pool := &poolv1alpha1.IndexPool{}
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: ref.Name}, pool); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("get IndexPool %q: %w", ref.Name, err)
	}
	for _, r := range pool.Spec.Ranges {
		if int64(vni) >= r.Start && int64(vni) <= r.End { // #nosec G115 -- VNI is validated to 1..16777214, within int64 range.
			return fmt.Errorf("VNI %d falls within the range %s of IndexPool %q used by Fabric %q; pin a VNI outside the fabric VNI pool", vni, r, pool.Name, fabric.Name)
		}
	}
	return nil
}

// labelVNIEquals reports whether labels pin the given VNI via the DangerouslySetVNILabel.
func labelVNIEquals(labels map[string]string, vni uint64) bool {
	value, ok := labels[overlayv1alpha1.DangerouslySetVNILabel]
	if !ok {
		return false
	}
	other, err := strconv.ParseUint(value, 10, 24)
	return err == nil && other == vni
}
