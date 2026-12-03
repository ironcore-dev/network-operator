// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package nxos

func init() {
	mtu := SystemJumboMTU(9214)
	Register("system", &mtu)

	sidod := DHCPRelayServerIDOverrideDisable(1)
	Register("dhcprelayserveridoverride", &sidod)

	infoOpt := DHCPRelayInformationOption(true)
	Register("dhcprelayinformationoption", &infoOpt)

	infoOptVpn := DHCPRelayInformationOptionVpn(true)
	Register("dhcprelayinformationoptionvpn", &infoOptVpn)

	v4 := DHCPv4Relay(true)
	Register("dhcpv4relay", &v4)

	v6 := DHCPv6Relay(false)
	Register("dhcpv6relay", &v6)
}
