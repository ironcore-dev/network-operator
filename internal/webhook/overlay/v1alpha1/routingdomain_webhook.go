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
var routingdomainlog = logf.Log.WithName("routingdomain-resource")

// SetupRoutingDomainWebhookWithManager registers the webhook for RoutingDomain in the manager.
func SetupRoutingDomainWebhookWithManager(mgr ctrl.Manager) error {
	return ctrl.NewWebhookManagedBy(mgr, &overlayv1alpha1.RoutingDomain{}).
		WithValidator(&RoutingDomainCustomValidator{Client: mgr.GetClient()}).
		Complete()
}

// +kubebuilder:webhook:path=/validate-overlay-networking-metal-ironcore-dev-v1alpha1-routingdomain,mutating=false,failurePolicy=fail,sideEffects=None,groups=overlay.networking.metal.ironcore.dev,resources=routingdomains,verbs=create;update,versions=v1alpha1,name=routingdomain-v1alpha1.kb.io,admissionReviewVersions=v1
// +kubebuilder:rbac:groups=overlay.networking.metal.ironcore.dev,resources=routingdomains,verbs=get;list;watch
// +kubebuilder:rbac:groups=overlay.networking.metal.ironcore.dev,resources=networkattachments,verbs=get;list;watch
// +kubebuilder:rbac:groups=networking.metal.ironcore.dev,resources=evpninstances,verbs=get;list;watch
// +kubebuilder:rbac:groups=evpn.networking.metal.ironcore.dev,resources=fabrics,verbs=get;list;watch
// +kubebuilder:rbac:groups=pool.networking.metal.ironcore.dev,resources=indexpools,verbs=get;list;watch

// RoutingDomainCustomValidator validates the RoutingDomain resource, enforcing that a VNI
// pinned via the DangerouslySetVNILabel is well-formed, unique, and immutable.
type RoutingDomainCustomValidator struct {
	Client client.Client
}

var _ admission.Validator[*overlayv1alpha1.RoutingDomain] = &RoutingDomainCustomValidator{}

// ValidateCreate implements admission.Validator so a webhook will be registered for the type RoutingDomain.
func (v *RoutingDomainCustomValidator) ValidateCreate(ctx context.Context, rd *overlayv1alpha1.RoutingDomain) (admission.Warnings, error) {
	routingdomainlog.Info("Validation for RoutingDomain upon creation", "name", rd.GetName())
	value, ok := rd.Labels[evpnv1alpha1.DangerouslySetVNILabel]
	if !ok {
		return nil, nil
	}
	return nil, validatePinnedVNI(ctx, v.Client, rd, value)
}

// ValidateUpdate implements admission.Validator so a webhook will be registered for the type RoutingDomain.
func (v *RoutingDomainCustomValidator) ValidateUpdate(ctx context.Context, oldRD, newRD *overlayv1alpha1.RoutingDomain) (admission.Warnings, error) {
	routingdomainlog.Info("Validation for RoutingDomain upon update", "name", newRD.GetName())
	// Skip validation once deletion has started: finalizer add/remove is an update, and a VNI that
	// later became invalid (e.g. added to a Fabric VNI pool) would otherwise block finalizer removal
	// and deadlock deletion.
	if !newRD.DeletionTimestamp.IsZero() {
		return nil, nil
	}
	oldValue, hadLabel := oldRD.Labels[evpnv1alpha1.DangerouslySetVNILabel]
	newValue, hasLabel := newRD.Labels[evpnv1alpha1.DangerouslySetVNILabel]

	switch {
	case hadLabel && !hasLabel:
		return nil, fmt.Errorf("label %q is immutable and must not be removed", evpnv1alpha1.DangerouslySetVNILabel)
	case hadLabel && hasLabel && oldValue != newValue:
		return nil, fmt.Errorf("label %q is immutable and must not be changed", evpnv1alpha1.DangerouslySetVNILabel)
	case !hadLabel && hasLabel:
		return nil, fmt.Errorf("label %q must not be added to an existing RoutingDomain; recreate the RoutingDomain to pin a VNI", evpnv1alpha1.DangerouslySetVNILabel)
	case !hasLabel:
		return nil, nil
	}
	return nil, validatePinnedVNI(ctx, v.Client, newRD, newValue)
}

// ValidateDelete implements admission.Validator so a webhook will be registered for the type RoutingDomain.
func (v *RoutingDomainCustomValidator) ValidateDelete(_ context.Context, _ *overlayv1alpha1.RoutingDomain) (admission.Warnings, error) {
	return nil, nil
}
