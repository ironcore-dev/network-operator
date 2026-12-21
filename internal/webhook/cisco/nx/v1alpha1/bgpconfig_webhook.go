// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"context"
	"fmt"

	ctrl "sigs.k8s.io/controller-runtime"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	nxv1alpha1 "github.com/ironcore-dev/network-operator/api/cisco/nx/v1alpha1"
)

// bgpconfiglog is for logging in this package.
var bgpconfiglog = logf.Log.WithName("bgpconfig-resource")

// SetupBGPConfigWebhookWithManager registers the webhook for BGPConfig in the manager.
func SetupBGPConfigWebhookWithManager(mgr ctrl.Manager) error {
	return ctrl.NewWebhookManagedBy(mgr, &nxv1alpha1.BGPConfig{}).
		WithValidator(&BGPConfigCustomValidator{}).
		Complete()
}

// +kubebuilder:webhook:path=/validate-nx-cisco-wireapi-dev-v1alpha1-bgpconfig,mutating=false,failurePolicy=Fail,sideEffects=None,groups=nx.cisco.wireapi.dev,resources=bgpconfigs,verbs=create;update,versions=v1alpha1,name=bgpconfig-cisco-nx-v1alpha1.kb.io,admissionReviewVersions=v1

// BGPConfigCustomValidator struct is responsible for validating the BGPConfig resource
// when it is created, updated, or deleted.
type BGPConfigCustomValidator struct{}

var _ admission.Validator[*nxv1alpha1.BGPConfig] = &BGPConfigCustomValidator{}

// ValidateCreate implements admission.Validator.
func (v *BGPConfigCustomValidator) ValidateCreate(_ context.Context, obj *nxv1alpha1.BGPConfig) (admission.Warnings, error) {
	bgpconfiglog.Info("Validation for BGPConfig upon creation", "name", obj.GetName())

	return bgpConfigDeprecationWarnings(obj), nil
}

// ValidateUpdate implements admission.Validator.
func (v *BGPConfigCustomValidator) ValidateUpdate(_ context.Context, _, newObj *nxv1alpha1.BGPConfig) (admission.Warnings, error) {
	bgpconfiglog.Info("Validation for BGPConfig upon update", "name", newObj.GetName())

	return bgpConfigDeprecationWarnings(newObj), nil
}

// ValidateDelete implements admission.Validator.
func (v *BGPConfigCustomValidator) ValidateDelete(_ context.Context, obj *nxv1alpha1.BGPConfig) (admission.Warnings, error) {
	bgpconfiglog.Info("Validation for BGPConfig upon deletion", "name", obj.GetName())

	return nil, nil
}

// TODO(deprecated): Remove bgpConfigDeprecationWarnings (and this webhook if no other
// BGPConfig validations exist) once BGPConfig.spec.addressFamilies.*.exportGatewayIP is removed.
func bgpConfigDeprecationWarnings(obj *nxv1alpha1.BGPConfig) admission.Warnings {
	if obj.Spec.AddressFamilies == nil {
		return nil
	}
	var warnings admission.Warnings
	for _, entry := range []struct {
		name string
		af   *nxv1alpha1.BGPConfigUnicastAddressFamily
	}{
		{"ipv4Unicast", obj.Spec.AddressFamilies.Ipv4Unicast},
		{"ipv6Unicast", obj.Spec.AddressFamilies.Ipv6Unicast},
	} {
		if entry.af != nil && entry.af.ExportGatewayIP != nil { //nolint:staticcheck // Warn about use of the deprecated field.
			warnings = append(warnings, fmt.Sprintf("spec.addressFamilies.%s.exportGatewayIP is deprecated; use BGP.spec.addressFamilies.l2vpnEvpn.exportGatewayIP instead", entry.name))
		}
	}
	return warnings
}
