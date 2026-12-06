// SPDX-FileCopyrightText: Contributors to the IronCore project
// SPDX-License-Identifier: Apache-2.0

package srlinux

// AdminSt is the SR Linux admin-state leaf type. The device default is Enable,
// so it is always written explicitly to keep the Get-and-Check diff stable.
type AdminSt string

const (
	AdminStEnable  AdminSt = "enable"
	AdminStDisable AdminSt = "disable"
)
