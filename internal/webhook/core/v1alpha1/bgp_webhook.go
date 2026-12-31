// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"context"

	"k8s.io/apimachinery/pkg/util/intstr"
	ctrl "sigs.k8s.io/controller-runtime"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
)

// log is for logging in this package.
var bgplog = logf.Log.WithName("bgp-resource")

// SetupBGPWebhookWithManager registers the webhook for BGP in the manager.
func SetupBGPWebhookWithManager(mgr ctrl.Manager) error {
	return ctrl.NewWebhookManagedBy(mgr, &v1alpha1.BGP{}).
		WithValidator(&BGPCustomValidator{}).
		Complete()
}

// +kubebuilder:webhook:path=/validate-wireapi-dev-v1alpha1-bgp,mutating=false,failurePolicy=Fail,sideEffects=None,groups=wireapi.dev,resources=bgp,verbs=create;update,versions=v1alpha1,name=bgp-v1alpha1.kb.io,admissionReviewVersions=v1

// BGPCustomValidator struct is responsible for validating the BGP resource
// when it is created, updated, or deleted.
type BGPCustomValidator struct{}

var _ admission.Validator[*v1alpha1.BGP] = &BGPCustomValidator{}

// ValidateCreate implements admission.Validator so a webhook will be registered for the type BGP.
func (v *BGPCustomValidator) ValidateCreate(_ context.Context, bgp *v1alpha1.BGP) (admission.Warnings, error) {
	bgplog.Info("Validation for BGP upon creation", "name", bgp.GetName())

	return nil, validateASNumber(bgp.Spec.ASNumber)
}

// ValidateUpdate implements admission.Validator so a webhook will be registered for the type BGP.
func (v *BGPCustomValidator) ValidateUpdate(_ context.Context, _, bgp *v1alpha1.BGP) (admission.Warnings, error) {
	bgplog.Info("Validation for BGP upon update", "name", bgp.GetName())

	return nil, validateASNumber(bgp.Spec.ASNumber)
}

// ValidateDelete implements admission.Validator so a webhook will be registered for the type BGP.
func (v *BGPCustomValidator) ValidateDelete(_ context.Context, _ *v1alpha1.BGP) (admission.Warnings, error) {
	return nil, nil
}

// validateASNumber performs validation on the autonomous system number (ASN).
// It ensures the ASN is within valid ranges for both plain and dotted notation as per [RFC 5396].
// [RFC 5396](https://datatracker.ietf.org/doc/html/rfc5396)
func validateASNumber(asn intstr.IntOrString) error {
	_, err := v1alpha1.ParseASNumber(asn)
	return err
}
