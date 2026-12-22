// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package nxos

import (
	"net/netip"

	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
)

var (
	_ gnmiext.DataElement = (*DHCPRelayConfig)(nil)
	_ gnmiext.DataElement = (*DHCPRelay)(nil)
)

// DHCPRelayConfig represents the complete DHCP relay configuration tree.
type DHCPRelayConfig struct {
	RelayIfList gnmiext.List[string, *DHCPRelay] `json:"RelayIf-list,omitzero"`
}

func (*DHCPRelayConfig) XPath() string {
	return "System/dhcp-items/inst-items/relayif-items"
}

// DHCPRelay represents the DHCP Relay configuration for a single interface.
type DHCPRelay struct {
	ID        string `json:"-"`
	AddrItems struct {
		AddrList gnmiext.List[netip.Addr, *DHCPRelayServer] `json:"RelayAddr-list,omitzero"`
	} `json:"addr-items"`
	// InformationTrustedEnabled toggles "ip dhcp relay information trusted" on the interface.
	InformationTrustedEnabled bool `json:"InformationTrustedEnabled,omitempty"`
	// SrcIfItems carries the per-interface relay source interface
	// ("ip dhcp relay source-interface").
	SrcIfItems struct {
		SourceInterface string `json:"sourceInterface,omitempty"`
	} `json:"srcif-items,omitzero"`
}

func (d *DHCPRelay) Key() string {
	return d.ID
}

func (*DHCPRelay) IsListItem() {}

func (d *DHCPRelay) XPath() string {
	return "System/dhcp-items/inst-items/relayif-items/RelayIf-list[id=" + d.ID + "]"
}

type DHCPRelayServer struct {
	Address netip.Addr `json:"address"`
	Vrf     string     `json:"vrf,omitempty"`
}

func (d *DHCPRelayServer) Key() netip.Addr {
	return d.Address
}
