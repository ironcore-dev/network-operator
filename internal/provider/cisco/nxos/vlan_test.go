// SPDX-FileCopyrightText: Contributors to the IronCore project
// SPDX-License-Identifier: Apache-2.0

package nxos

func init() {
	Register("vlan", &VLAN{AdminSt: BdStateActive, BdState: BdStateActive, FabEncap: "vlan-10", Name: NewOption("Test")})
	Register("vlan_reservation", new(VLANReservation(3850)))
	Register("vlan_system", &VLANSystem{LongName: true})
}
