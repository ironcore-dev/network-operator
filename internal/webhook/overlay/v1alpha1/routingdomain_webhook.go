// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"context"
	"errors"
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
		WithValidator(&RoutingDomainCustomValidator{Client: mgr.GetAPIReader()}).
		Complete()
}

// +kubebuilder:webhook:path=/validate-overlay-wireapi-dev-v1alpha1-routingdomain,mutating=false,failurePolicy=fail,sideEffects=None,groups=overlay.wireapi.dev,resources=routingdomains,verbs=create;update;delete,versions=v1alpha1,name=routingdomain-v1alpha1.kb.io,admissionReviewVersions=v1
// +kubebuilder:rbac:groups=overlay.wireapi.dev,resources=routingdomains,verbs=get;list;watch
// +kubebuilder:rbac:groups=overlay.wireapi.dev,resources=networks,verbs=get;list;watch
// +kubebuilder:rbac:groups=overlay.wireapi.dev,resources=externalpeerings,verbs=get;list;watch
// +kubebuilder:rbac:groups=evpn.wireapi.dev,resources=fabrics,verbs=get;list;watch
// +kubebuilder:rbac:groups=pool.wireapi.dev,resources=indexpools,verbs=get;list;watch

// RoutingDomainCustomValidator validates the RoutingDomain resource, enforcing that a VNI
// pinned via the DangerouslySetVNILabel is well-formed and immutable, and rejecting
// pinned-VNI conflicts visible at validation time. Duplicate detection is best-effort.
// DangerouslySetRouteTargetStrategyLabel values that name an unsupported strategy or a fixed
// Global Administrator strategy the namespace Fabric cannot satisfy are rejected; unlike the
// VNI label, the strategy label may be added, changed and removed.
// It also rejects deletion while a Network or ExternalPeering still references the RoutingDomain.
type RoutingDomainCustomValidator struct {
	Client client.Reader
}

var _ admission.Validator[*overlayv1alpha1.RoutingDomain] = &RoutingDomainCustomValidator{}

// ValidateCreate implements admission.Validator so a webhook will be registered for the type RoutingDomain.
func (v *RoutingDomainCustomValidator) ValidateCreate(ctx context.Context, rd *overlayv1alpha1.RoutingDomain) (admission.Warnings, error) {
	routingdomainlog.Info("Validation for RoutingDomain upon creation", "name", rd.GetName())
	var vniErr, strategyErr error
	if value, ok := rd.Labels[evpnv1alpha1.DangerouslySetVNILabel]; ok {
		vniErr = validatePinnedVNI(ctx, v.Client, rd, value)
	}
	if value, ok := rd.Labels[evpnv1alpha1.DangerouslySetRouteTargetStrategyLabel]; ok {
		strategyErr = validateRouteTargetStrategy(ctx, v.Client, rd.GetNamespace(), value)
	}
	return nil, errors.Join(vniErr, strategyErr)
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

	var vniErr, strategyErr error
	switch {
	case hadLabel && !hasLabel:
		vniErr = fmt.Errorf("label %q is immutable and must not be removed", evpnv1alpha1.DangerouslySetVNILabel)
	case hadLabel && hasLabel && oldValue != newValue:
		vniErr = fmt.Errorf("label %q is immutable and must not be changed", evpnv1alpha1.DangerouslySetVNILabel)
	case !hadLabel && hasLabel:
		vniErr = fmt.Errorf("label %q must not be added to an existing RoutingDomain; recreate the RoutingDomain to pin a VNI", evpnv1alpha1.DangerouslySetVNILabel)
	case hasLabel:
		vniErr = validatePinnedVNI(ctx, v.Client, newRD, newValue)
	}
	if value, ok := newRD.Labels[evpnv1alpha1.DangerouslySetRouteTargetStrategyLabel]; ok {
		strategyErr = validateRouteTargetStrategy(ctx, v.Client, newRD.GetNamespace(), value)
	}
	return nil, errors.Join(vniErr, strategyErr)
}

// ValidateDelete implements admission.Validator so a webhook will be registered for the type RoutingDomain.
func (v *RoutingDomainCustomValidator) ValidateDelete(ctx context.Context, rd *overlayv1alpha1.RoutingDomain) (admission.Warnings, error) {
	routingdomainlog.Info("Validation for RoutingDomain upon deletion", "name", rd.GetName())
	// The API reader does not support field selectors on custom resources, so filter client-side.
	networks := &overlayv1alpha1.NetworkList{}
	if err := v.Client.List(ctx, networks, client.InNamespace(rd.Namespace)); err != nil {
		return nil, fmt.Errorf("list Networks: %w", err)
	}
	for i := range networks.Items {
		if ref := networks.Items[i].Spec.RoutingDomainRef; ref != nil && ref.Name == rd.Name {
			return nil, fmt.Errorf("RoutingDomain %q is still referenced by Network %q", rd.Name, networks.Items[i].Name)
		}
	}
	peerings := &overlayv1alpha1.ExternalPeeringList{}
	if err := v.Client.List(ctx, peerings, client.InNamespace(rd.Namespace)); err != nil {
		return nil, fmt.Errorf("list ExternalPeerings: %w", err)
	}
	for i := range peerings.Items {
		if peerings.Items[i].Spec.RoutingDomainRef.Name == rd.Name {
			return nil, fmt.Errorf("RoutingDomain %q is still referenced by ExternalPeering %q", rd.Name, peerings.Items[i].Name)
		}
	}
	return nil, nil
}
