// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package srlinux

import (
	"context"

	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
)

var _ provider.NTPProvider = (*Provider)(nil)

func (p *Provider) EnsureNTP(ctx context.Context, req *provider.EnsureNTPRequest) error {
	spec := req.NTP.Spec

	// Nokia SR Linux configures the NTP source as an IP address, while the API provides
	// a source interface name. Resolve it to the interface's first IPv4 address.
	sourceAddress, err := p.interfaceIPAddr(ctx, spec.SourceInterfaceName)
	if err != nil {
		return err
	}

	n := &NTP{AdminState: toAdminState(spec.AdminState)}
	for _, s := range spec.Servers {
		// SR Linux requires a network instance for NTP; use mgmt when no VRF is set.
		ni := s.VrfName
		if ni == "" {
			ni = DefaultNTPNetworkInstance
		}
		n.Server.Set(&NTPServer{
			Address:         s.Address,
			Prefer:          s.Prefer,
			NetworkInstance: ni,
			SourceAddress:   sourceAddress,
		})
	}

	return p.client.Update(ctx, n)
}

func (p *Provider) DeleteNTP(ctx context.Context) error {
	return p.client.Delete(ctx, &NTP{})
}

// Compile-time assertion.
var _ gnmiext.DataElement = (*NTP)(nil)

// NTP represents the Nokia SRL system ntp container.
type NTP struct {
	AdminState AdminSt                          `json:"admin-state"`
	Server     gnmiext.List[string, *NTPServer] `json:"server"`
}

func (*NTP) XPath() string {
	return "system/ntp"
}

// NTPServer is a single NTP server entry, keyed by address. The network instance and
// source address are set per server, so servers in different VRFs are supported.
type NTPServer struct {
	Address string `json:"address"`
	// Prefer is always written, as SR Linux returns it even when false.
	Prefer          bool   `json:"prefer"`
	NetworkInstance string `json:"network-instance"`
	SourceAddress   string `json:"source-address"`
}

// DefaultNTPNetworkInstance is the network instance used for NTP servers without a VRF.
const DefaultNTPNetworkInstance = "mgmt"

func (s *NTPServer) Key() string { return s.Address }
