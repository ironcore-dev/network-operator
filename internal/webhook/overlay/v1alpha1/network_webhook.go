// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"context"
	"fmt"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	evpnv1alpha1 "github.com/ironcore-dev/network-operator/api/evpn/v1alpha1"
	overlayv1alpha1 "github.com/ironcore-dev/network-operator/api/overlay/v1alpha1"
)

// log is for logging in this package.
var networklog = logf.Log.WithName("network-resource")

// SetupNetworkWebhookWithManager registers the webhook for Network in the manager.
func SetupNetworkWebhookWithManager(mgr ctrl.Manager) error {
	return ctrl.NewWebhookManagedBy(mgr, &overlayv1alpha1.Network{}).
		WithValidator(&NetworkCustomValidator{Client: mgr.GetAPIReader()}).
		Complete()
}

// +kubebuilder:webhook:path=/validate-overlay-wireapi-dev-v1alpha1-network,mutating=false,failurePolicy=fail,sideEffects=None,groups=overlay.wireapi.dev,resources=networks,verbs=create;update,versions=v1alpha1,name=network-v1alpha1.kb.io,admissionReviewVersions=v1
// +kubebuilder:rbac:groups=overlay.wireapi.dev,resources=networks,verbs=get;list;watch
// +kubebuilder:rbac:groups=overlay.wireapi.dev,resources=routingdomains,verbs=get;list;watch
// +kubebuilder:rbac:groups=evpn.wireapi.dev,resources=fabrics,verbs=get;list;watch
// +kubebuilder:rbac:groups=pool.wireapi.dev,resources=indexpools,verbs=get;list;watch

// NetworkCustomValidator validates the Network resource, enforcing that a VNI
// pinned via the DangerouslySetVNILabel is well-formed and immutable, and rejecting
// pinned-VNI conflicts visible at validation time. Duplicate detection is best-effort.
type NetworkCustomValidator struct {
	Client client.Reader
}

var _ admission.Validator[*overlayv1alpha1.Network] = &NetworkCustomValidator{}

// ValidateCreate implements admission.Validator so a webhook will be registered for the type Network.
func (v *NetworkCustomValidator) ValidateCreate(ctx context.Context, net *overlayv1alpha1.Network) (admission.Warnings, error) {
	networklog.Info("Validation for Network upon creation", "name", net.GetName())
	value, ok := net.Labels[evpnv1alpha1.DangerouslySetVNILabel]
	if !ok {
		return nil, nil
	}
	return nil, validatePinnedVNI(ctx, v.Client, net, value)
}

// ValidateUpdate implements admission.Validator so a webhook will be registered for the type Network.
func (v *NetworkCustomValidator) ValidateUpdate(ctx context.Context, oldNet, newNet *overlayv1alpha1.Network) (admission.Warnings, error) {
	networklog.Info("Validation for Network upon update", "name", newNet.GetName())
	// Skip validation once deletion has started: finalizer add/remove is an update, and a VNI that
	// later became invalid (e.g. added to a Fabric VNI pool) would otherwise block finalizer removal
	// and deadlock deletion.
	if !newNet.DeletionTimestamp.IsZero() {
		return nil, nil
	}
	oldValue, hadLabel := oldNet.Labels[evpnv1alpha1.DangerouslySetVNILabel]
	newValue, hasLabel := newNet.Labels[evpnv1alpha1.DangerouslySetVNILabel]

	switch {
	case hadLabel && !hasLabel:
		return nil, fmt.Errorf("label %q is immutable and must not be removed", evpnv1alpha1.DangerouslySetVNILabel)
	case hadLabel && hasLabel && oldValue != newValue:
		return nil, fmt.Errorf("label %q is immutable and must not be changed", evpnv1alpha1.DangerouslySetVNILabel)
	case !hadLabel && hasLabel:
		return nil, fmt.Errorf("label %q must not be added to an existing Network; recreate the Network to pin a VNI", evpnv1alpha1.DangerouslySetVNILabel)
	case !hasLabel:
		return nil, nil
	}
	return nil, validatePinnedVNI(ctx, v.Client, newNet, newValue)
}

// ValidateDelete implements admission.Validator so a webhook will be registered for the type Network.
func (v *NetworkCustomValidator) ValidateDelete(_ context.Context, _ *overlayv1alpha1.Network) (admission.Warnings, error) {
	return nil, nil
}
