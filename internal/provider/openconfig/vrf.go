// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package openconfig

import (
	"context"
	"errors"
	"fmt"

	"github.com/ironcore-dev/network-operator/internal/apistatus"
	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
)

var _ provider.VRFProvider = (*Provider)(nil)

func (p *Provider) EnsureVRF(ctx context.Context, req *provider.VRFRequest) error {
	spec := req.VRF.Spec

	if spec.RouteDistinguisher != "" {
		return apistatus.NewUnsupportedFieldError(apistatus.FieldViolation{
			Field:       "spec.routeDistinguisher",
			Description: "openconfig provider does not support route-distinguisher on SRLinux",
		})
	}
	if len(spec.RouteTargets) > 0 { //nolint:staticcheck // handling deprecated field for backward compatibility
		return apistatus.NewUnsupportedFieldError(apistatus.FieldViolation{
			Field:       "spec.routeTargets",
			Description: "openconfig provider does not support route-targets on SRLinux",
		})
	}
	if spec.VNI > 0 { //nolint:staticcheck
		return apistatus.NewUnsupportedFieldError(apistatus.FieldViolation{
			Field:       "spec.vni",
			Description: "openconfig provider does not support VNI on SRLinux",
		})
	}

	niType := NetworkInstanceTypeL3VRF
	if spec.Name == DefaultNetworkInstance {
		niType = NetworkInstanceTypeDefaultInstance
	}

	ni := &NetworkInstance{
		Name: spec.Name,
		Config: &NetworkInstanceConfig{
			Name:        spec.Name,
			Type:        niType,
			Description: spec.Description,
		},
	}

	if err := p.client.Update(ctx, ni); err != nil {
		return err
	}

	if req.ImportPolicy != nil || req.ExportPolicy != nil {
		ap := &NetworkInstanceApplyPolicy{
			NetworkInstance: spec.Name,
			Config:          &NetworkInstanceApplyPolicyConfig{},
		}
		if req.ImportPolicy != nil {
			ap.Config.ImportPolicy = []string{req.ImportPolicy.Spec.Name}
		}
		if req.ExportPolicy != nil {
			ap.Config.ExportPolicy = []string{req.ExportPolicy.Spec.Name}
		}
		return p.client.Update(ctx, ap)
	}

	// No import/export policy: clear any apply-policy left from a previous spec.
	// The network-instance replace above does not touch apply-policy (it is
	// skipped by the get-and-check when the NI config is unchanged), so a stale
	// reference would keep the removed policy-definition pinned and block its
	// deletion. Clear it only when a reference actually exists, to stay
	// idempotent for VRFs that never had a policy.
	existing := &NetworkInstanceApplyPolicy{NetworkInstance: spec.Name}
	if err := p.client.GetConfig(ctx, existing); err != nil {
		if errors.Is(err, gnmiext.ErrNil) {
			return nil
		}
		return err
	}
	if existing.Config == nil || (len(existing.Config.ImportPolicy) == 0 && len(existing.Config.ExportPolicy) == 0) {
		return nil
	}
	return p.client.Delete(ctx, &NetworkInstanceApplyPolicy{NetworkInstance: spec.Name})
}

func (p *Provider) DeleteVRF(ctx context.Context, req *provider.DeleteVRFRequest) error {
	ni := &NetworkInstance{Name: req.VRF.Spec.Name}
	return p.client.Delete(ctx, ni)
}

// Compile-time assertion.
var _ gnmiext.DataElement = (*NetworkInstanceApplyPolicy)(nil)

// NetworkInstanceApplyPolicy targets inter-instance-policies/apply-policy for a network-instance.
type NetworkInstanceApplyPolicy struct {
	NetworkInstance string                            `json:"-"`
	Config          *NetworkInstanceApplyPolicyConfig `json:"config,omitempty"`
}

func (a *NetworkInstanceApplyPolicy) XPath() string {
	return fmt.Sprintf("openconfig-network-instance:network-instances/network-instance[name=%s]/inter-instance-policies/apply-policy", a.NetworkInstance)
}

// NetworkInstanceApplyPolicyConfig holds the import/export policy names.
type NetworkInstanceApplyPolicyConfig struct {
	ImportPolicy []string `json:"import-policy,omitempty"`
	ExportPolicy []string `json:"export-policy,omitempty"`
}

// NetworkInstanceType represents the OpenConfig network-instance type identity.
type NetworkInstanceType string

const (
	NetworkInstanceTypeL3VRF           NetworkInstanceType = "openconfig-network-instance-types:L3VRF"
	NetworkInstanceTypeDefaultInstance NetworkInstanceType = "openconfig-network-instance-types:DEFAULT_INSTANCE"
)

// Compile-time assertion.
var _ gnmiext.DataElement = (*NetworkInstance)(nil)

// NetworkInstance represents an OC network-instance list entry.
type NetworkInstance struct {
	Name   string                 `json:"-"`
	Config *NetworkInstanceConfig `json:"config,omitempty"`
}

func (ni *NetworkInstance) XPath() string {
	return fmt.Sprintf("openconfig-network-instance:network-instances/network-instance[name=%s]", ni.Name)
}

// NetworkInstanceConfig holds config for a network-instance.
type NetworkInstanceConfig struct {
	Name        string              `json:"name"`
	Type        NetworkInstanceType `json:"type"`
	Description string              `json:"description,omitempty"`
}
