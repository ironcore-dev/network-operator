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
var networkattachmentlog = logf.Log.WithName("networkattachment-resource")

// SetupNetworkAttachmentWebhookWithManager registers the webhook for NetworkAttachment in the manager.
func SetupNetworkAttachmentWebhookWithManager(mgr ctrl.Manager) error {
	return ctrl.NewWebhookManagedBy(mgr, &overlayv1alpha1.NetworkAttachment{}).
		WithValidator(&NetworkAttachmentCustomValidator{Client: mgr.GetClient()}).
		Complete()
}

// +kubebuilder:webhook:path=/validate-overlay-networking-metal-ironcore-dev-v1alpha1-networkattachment,mutating=false,failurePolicy=fail,sideEffects=None,groups=overlay.networking.metal.ironcore.dev,resources=networkattachments,verbs=create;update,versions=v1alpha1,name=networkattachment-v1alpha1.kb.io,admissionReviewVersions=v1
// +kubebuilder:rbac:groups=overlay.networking.metal.ironcore.dev,resources=networkattachments,verbs=get;list;watch
// +kubebuilder:rbac:groups=overlay.networking.metal.ironcore.dev,resources=routingdomains,verbs=get;list;watch
// +kubebuilder:rbac:groups=networking.metal.ironcore.dev,resources=evpninstances,verbs=get;list;watch
// +kubebuilder:rbac:groups=evpn.networking.metal.ironcore.dev,resources=fabrics,verbs=get;list;watch
// +kubebuilder:rbac:groups=pool.networking.metal.ironcore.dev,resources=indexpools,verbs=get;list;watch

// NetworkAttachmentCustomValidator validates the NetworkAttachment resource, enforcing that a VNI
// pinned via the DangerouslySetVNILabel is well-formed, unique, and immutable.
type NetworkAttachmentCustomValidator struct {
	Client client.Client
}

var _ admission.Validator[*overlayv1alpha1.NetworkAttachment] = &NetworkAttachmentCustomValidator{}

// ValidateCreate implements admission.Validator so a webhook will be registered for the type NetworkAttachment.
func (v *NetworkAttachmentCustomValidator) ValidateCreate(ctx context.Context, na *overlayv1alpha1.NetworkAttachment) (admission.Warnings, error) {
	networkattachmentlog.Info("Validation for NetworkAttachment upon creation", "name", na.GetName())
	value, ok := na.Labels[evpnv1alpha1.DangerouslySetVNILabel]
	if !ok {
		return nil, nil
	}
	return nil, validatePinnedVNI(ctx, v.Client, na, value)
}

// ValidateUpdate implements admission.Validator so a webhook will be registered for the type NetworkAttachment.
func (v *NetworkAttachmentCustomValidator) ValidateUpdate(ctx context.Context, oldNA, newNA *overlayv1alpha1.NetworkAttachment) (admission.Warnings, error) {
	networkattachmentlog.Info("Validation for NetworkAttachment upon update", "name", newNA.GetName())
	// Skip validation once deletion has started: finalizer add/remove is an update, and a VNI that
	// later became invalid (e.g. added to a Fabric VNI pool) would otherwise block finalizer removal
	// and deadlock deletion.
	if !newNA.DeletionTimestamp.IsZero() {
		return nil, nil
	}
	oldValue, hadLabel := oldNA.Labels[evpnv1alpha1.DangerouslySetVNILabel]
	newValue, hasLabel := newNA.Labels[evpnv1alpha1.DangerouslySetVNILabel]

	switch {
	case hadLabel && !hasLabel:
		return nil, fmt.Errorf("label %q is immutable and must not be removed", evpnv1alpha1.DangerouslySetVNILabel)
	case hadLabel && hasLabel && oldValue != newValue:
		return nil, fmt.Errorf("label %q is immutable and must not be changed", evpnv1alpha1.DangerouslySetVNILabel)
	case !hadLabel && hasLabel:
		return nil, fmt.Errorf("label %q must not be added to an existing NetworkAttachment; recreate the NetworkAttachment to pin a VNI", evpnv1alpha1.DangerouslySetVNILabel)
	case !hasLabel:
		return nil, nil
	}

	return nil, validatePinnedVNI(ctx, v.Client, newNA, newValue)
}

// ValidateDelete implements admission.Validator so a webhook will be registered for the type NetworkAttachment.
func (v *NetworkAttachmentCustomValidator) ValidateDelete(_ context.Context, _ *overlayv1alpha1.NetworkAttachment) (admission.Warnings, error) {
	return nil, nil
}
