// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package srlinux

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
)

var _ provider.LLDPProvider = (*Provider)(nil)

func (p *Provider) EnsureLLDP(ctx context.Context, req *provider.LLDPRequest) error {
	spec := req.LLDP.Spec

	interfaces := make(map[string]*v1alpha1.Interface, len(req.Interfaces))
	for _, intf := range req.Interfaces {
		interfaces[intf.Name] = intf
	}

	l := &LLDP{AdminState: toAdminState(spec.AdminState)}
	for _, ref := range spec.InterfaceRefs {
		intf, ok := interfaces[ref.Name]
		if !ok {
			available := slices.Sorted(maps.Keys(interfaces))
			return fmt.Errorf("lldp: interface %q not found in request (available interfaces: %v)", ref.Name, available)
		}
		l.Interface.Set(&LLDPInterface{
			Name:       intf.Spec.Name,
			AdminState: toAdminState(ref.AdminState),
		})
	}

	return p.client.Update(ctx, l)
}

// DeleteLLDP resets LLDP to the SR Linux defaults (enabled, no per-interface overrides).
// The system lldp container cannot be removed on SR Linux.
func (p *Provider) DeleteLLDP(ctx context.Context) error {
	return p.client.Delete(ctx, &LLDP{})
}

// GetLLDPStatus reports LLDP as operational when it is enabled system-wide. The native
// model has no global LLDP oper-state leaf, so the configured admin-state is used. When
// no LLDP config is present, SR Linux defaults to enabled.
func (p *Provider) GetLLDPStatus(ctx context.Context, _ *provider.LLDPRequest) (provider.LLDPStatus, error) {
	l := new(LLDP)
	if err := p.client.GetConfig(ctx, l); err != nil {
		if errors.Is(err, gnmiext.ErrNil) {
			// No LLDP config present: SR Linux defaults to enabled.
			return provider.LLDPStatus{OperStatus: true}, nil
		}
		return provider.LLDPStatus{}, fmt.Errorf("failed to get lldp config: %w", err)
	}
	return provider.LLDPStatus{OperStatus: l.AdminState == AdminStEnable}, nil
}

// Compile-time assertions.
var (
	_ gnmiext.DataElement = (*LLDP)(nil)
	_ gnmiext.Defaultable = (*LLDP)(nil)
)

// LLDP represents the Nokia SRL system lldp container.
type LLDP struct {
	AdminState AdminSt                              `json:"admin-state"`
	Interface  gnmiext.List[string, *LLDPInterface] `json:"interface,omitempty"`
}

func (*LLDP) XPath() string {
	return "system/lldp"
}

// Default resets LLDP to the SR Linux default: enabled with no per-interface overrides.
func (l *LLDP) Default() {
	l.AdminState = AdminStEnable
	l.Interface = nil
}

// LLDPInterface is the per-interface LLDP configuration, keyed by interface name.
type LLDPInterface struct {
	Name       string  `json:"name"`
	AdminState AdminSt `json:"admin-state"`
}

func (i *LLDPInterface) Key() string { return i.Name }
