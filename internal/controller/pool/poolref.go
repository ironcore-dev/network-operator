// SPDX-FileCopyrightText: Contributors to the IronCore project
// SPDX-License-Identifier: Apache-2.0

package pool

// poolRefIndexKey is the field index key shared by all allocation controllers
// (Index, IPAddress, IPPrefix) to look up objects by their referenced pool name.
const poolRefIndexKey = ".spec.poolRef.name"
