// SPDX-FileCopyrightText: Contributors to the IronCore project
// SPDX-License-Identifier: Apache-2.0

package nxos

func init() {
	mtu := SystemJumboMTU(9214)
	Register("system", &mtu)

	sidod := DHCPRelayServerIDOverrideDisable(1)
	Register("dhcprelayserveridoverride", &sidod)
}
