// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package srlinux

import (
	"cmp"
	"context"
	"encoding"
	"errors"
	"fmt"

	"github.com/ironcore-dev/network-operator/internal/apistatus"
	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
)

var _ provider.VLANProvider = (*Provider)(nil)

// NetworkInstanceType is the type of a Nokia SRL network instance.
type NetworkInstanceType string

const (
	NetworkInstanceTypeDefault NetworkInstanceType = "srl_nokia-network-instance:default"
	NetworkInstanceTypeMACVRF  NetworkInstanceType = "srl_nokia-network-instance:mac-vrf"
)

// maxVLANID is the highest VLAN ID on SR Linux (the subinterface vlan-id range is 1..4094).
const maxVLANID = 4094

// vlanNetworkInstanceName returns the name of the mac-vrf network instance that
// realizes the VLAN with the given ID.
func vlanNetworkInstanceName(id int16) string {
	return fmt.Sprintf("vlan-%d", id)
}

// EnsureVLAN merges the mac-vrf network instance of the VLAN. Interfaces and other
// children added to the instance by other resources are left untouched.
func (p *Provider) EnsureVLAN(ctx context.Context, req *provider.VLANRequest) error {
	spec := req.VLAN.Spec
	if spec.ID > maxVLANID {
		return apistatus.NewFailedPreconditionError(fmt.Sprintf("VLAN %d is not supported on this platform, the maximum is %d", spec.ID, maxVLANID))
	}

	name := vlanNetworkInstanceName(spec.ID)
	cur, found, err := p.networkInstance(ctx, name)
	if err != nil {
		return err
	}
	// The device converts an existing network instance to the requested type, so an
	// instance of another type with the same name must not be taken over.
	if found && cur.Type != NetworkInstanceTypeMACVRF {
		return apistatus.NewFailedPreconditionError(fmt.Sprintf("network-instance %q already exists with type %q", name, cmp.Or(cur.Type, NetworkInstanceTypeDefault)))
	}

	sb := new(gnmiext.SetBuilder)
	sb.Patch(&MACVRF{Name: name, Type: NetworkInstanceTypeMACVRF, AdminState: toAdminState(spec.AdminState)})
	// The VLAN has no name on the device, so the name is kept as the description.
	switch {
	case spec.Name != "":
		sb.Patch(&MACVRFDescription{Name: name, Description: spec.Name})
	case found && cur.Description != "":
		sb.Delete(&MACVRFDescription{Name: name})
	}
	return p.client.Do(ctx, sb)
}

// DeleteVLAN deletes the mac-vrf network instance of the VLAN. A network instance of
// another type with the same name was not created for the VLAN and is kept.
func (p *Provider) DeleteVLAN(ctx context.Context, req *provider.DeleteVLANRequest) error {
	name := vlanNetworkInstanceName(req.VLAN.Spec.ID)
	cur, found, err := p.networkInstance(ctx, name)
	if err != nil || !found || cur.Type != NetworkInstanceTypeMACVRF {
		return err
	}
	return p.client.Delete(ctx, &MACVRF{Name: name})
}

// GetVLANStatus reports the VLAN as operational when its mac-vrf network instance is up.
// The type is read from the configuration, as the state tree has only config false leaves.
func (p *Provider) GetVLANStatus(ctx context.Context, req *provider.VLANRequest) (provider.VLANStatus, error) {
	name := vlanNetworkInstanceName(req.VLAN.Spec.ID)
	cur, found, err := p.networkInstance(ctx, name)
	if err != nil || !found || cur.Type != NetworkInstanceTypeMACVRF {
		return provider.VLANStatus{}, err
	}
	state := &networkInstanceOperState{Name: name}
	if err := p.client.GetState(ctx, state); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return provider.VLANStatus{}, err
	}
	return provider.VLANStatus{OperStatus: state.OperState == operStateUp}, nil
}

// networkInstance returns the configured type and description of the named network
// instance, and whether it exists.
func (p *Provider) networkInstance(ctx context.Context, name string) (*networkInstanceConfig, bool, error) {
	ni := &networkInstanceConfig{Name: name}
	if err := p.client.GetConfig(ctx, ni); err != nil {
		if errors.Is(err, gnmiext.ErrNil) {
			return ni, false, nil
		}
		return nil, false, err
	}
	return ni, true, nil
}

// Compile-time assertions.
var (
	_ gnmiext.DataElement = (*MACVRF)(nil)
	_ gnmiext.DataElement = (*MACVRFDescription)(nil)
	_ gnmiext.DataElement = (*networkInstanceConfig)(nil)
	_ gnmiext.DataElement = (*networkInstanceOperState)(nil)

	_ encoding.TextMarshaler   = MACVRFDescription{}
	_ encoding.TextUnmarshaler = (*MACVRFDescription)(nil)
	_ encoding.TextUnmarshaler = (*networkInstanceOperState)(nil)
)

// MACVRF is the managed part of a Nokia SRL mac-vrf network instance. The description
// is a separate element, because an omitted description would never equal a configured
// one and would cause a Set on every reconcile.
type MACVRF struct {
	Name       string              `json:"-"`
	Type       NetworkInstanceType `json:"type"`
	AdminState AdminSt             `json:"admin-state"`
}

func (m *MACVRF) XPath() string {
	return fmt.Sprintf("network-instance[name=%s]", m.Name)
}

// MACVRFDescription targets the description leaf of a mac-vrf network instance.
type MACVRFDescription struct {
	Name        string `json:"-"`
	Description string `json:"-"`
}

func (d *MACVRFDescription) XPath() string {
	return fmt.Sprintf("network-instance[name=%s]/description", d.Name)
}

func (d MACVRFDescription) MarshalText() ([]byte, error) {
	return []byte(d.Description), nil
}

func (d *MACVRFDescription) UnmarshalText(b []byte) error {
	d.Description = string(b)
	return nil
}

// networkInstanceConfig reads the type and description of any network instance. The
// type is empty when the instance uses the default type.
type networkInstanceConfig struct {
	Name        string              `json:"-"`
	Type        NetworkInstanceType `json:"type,omitempty"`
	Description string              `json:"description,omitempty"`
}

func (n *networkInstanceConfig) XPath() string {
	return fmt.Sprintf("network-instance[name=%s]", n.Name)
}

// networkInstanceOperState reads the oper-state leaf of a network instance.
type networkInstanceOperState struct {
	Name      string `json:"-"`
	OperState string `json:"-"`
}

func (s *networkInstanceOperState) XPath() string {
	return fmt.Sprintf("network-instance[name=%s]/oper-state", s.Name)
}

func (s *networkInstanceOperState) UnmarshalText(b []byte) error {
	s.OperState = string(b)
	return nil
}
