// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package nxos

import "github.com/ironcore-dev/network-operator/internal/transport/gnmiext"

var (
	_ gnmiext.DataElement = (*Feature)(nil)
	_ gnmiext.Defaultable = (*Feature)(nil)
)

// FeatureDHCP is the NX-OS feature name for DHCP.
const FeatureDHCP = "dhcp"

// FeatureEVPN is the NX-OS feature name for EVPN ("nv overlay evpn").
const FeatureEVPN = "evpn"

// FeatureHMM is the NX-OS feature name for Host Mobility Manager ("feature fabric forwarding").
const FeatureHMM = "hmm"

// FeatureNVO is the NX-OS feature name for NV Overlay ("feature nv overlay").
const FeatureNVO = "nvo"

// Feature represents a dynamic feature configuration on a NX-OS device.
type Feature struct {
	Name    string  `json:"-"`
	AdminSt AdminSt `json:"adminSt"`
}

func (f *Feature) XPath() string {
	return "System/fm-items/" + f.Name + "-items"
}

func (f *Feature) Default() {
	f.AdminSt = AdminStDisabled
}
