// SPDX-FileCopyrightText: Contributors to the IronCore project
// SPDX-License-Identifier: Apache-2.0

package nxos

func init() {
	Register("feat", &Feature{Name: "ntpd", AdminSt: AdminStEnabled})
}
