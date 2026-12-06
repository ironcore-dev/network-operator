// SPDX-FileCopyrightText: Contributors to the IronCore project
// SPDX-License-Identifier: Apache-2.0

package nxos

func init() {
	Register("l2rib", &HMMFwdEvpn{
		AdminSt:    AdminStEnabled,
		DdHmmoves:  10,
		DdHnsecs:   300,
		Dhrtimeout: 60,
		Dhrcount:   3,
	})
}
