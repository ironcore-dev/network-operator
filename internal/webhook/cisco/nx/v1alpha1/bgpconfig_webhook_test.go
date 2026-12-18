// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	nxv1alpha1 "github.com/ironcore-dev/network-operator/api/cisco/nx/v1alpha1"
)

// TODO(deprecated): Remove this test (and webhook file if unused) once
// BGPConfig.spec.addressFamilies.*.exportGatewayIP is removed.
//
//nolint:staticcheck // Verify warnings for deprecated provider fields.
var _ = Describe("BGPConfig deprecation warnings", func() {
	DescribeTable("admits create and update while warning about legacy settings", func(af *nxv1alpha1.BGPConfigAddressFamilies, count int) {
		obj := &nxv1alpha1.BGPConfig{Spec: nxv1alpha1.BGPConfigSpec{AddressFamilies: af}}
		validator := &BGPConfigCustomValidator{}
		warnings, err := validator.ValidateCreate(ctx, obj)
		Expect(err).NotTo(HaveOccurred())
		Expect(warnings).To(HaveLen(count))
		for _, warning := range warnings {
			Expect(warning).To(ContainSubstring("use BGP.spec.addressFamilies.l2vpnEvpn.exportGatewayIP instead"))
		}
		updatedWarnings, err := validator.ValidateUpdate(ctx, &nxv1alpha1.BGPConfig{}, obj)
		Expect(err).NotTo(HaveOccurred())
		Expect(updatedWarnings).To(Equal(warnings))
		warnings, err = validator.ValidateDelete(ctx, obj)
		Expect(err).NotTo(HaveOccurred())
		Expect(warnings).To(BeEmpty())
	},
		Entry("absent address families", nil, 0),
		Entry("unset legacy fields", &nxv1alpha1.BGPConfigAddressFamilies{Ipv4Unicast: &nxv1alpha1.BGPConfigUnicastAddressFamily{}}, 0),
		Entry("IPv4 true", &nxv1alpha1.BGPConfigAddressFamilies{Ipv4Unicast: &nxv1alpha1.BGPConfigUnicastAddressFamily{ExportGatewayIP: new(true)}}, 1),
		Entry("IPv6 false", &nxv1alpha1.BGPConfigAddressFamilies{Ipv6Unicast: &nxv1alpha1.BGPConfigUnicastAddressFamily{ExportGatewayIP: new(false)}}, 1),
		Entry("both families", &nxv1alpha1.BGPConfigAddressFamilies{
			Ipv4Unicast: &nxv1alpha1.BGPConfigUnicastAddressFamily{ExportGatewayIP: new(true)},
			Ipv6Unicast: &nxv1alpha1.BGPConfigUnicastAddressFamily{ExportGatewayIP: new(false)},
		}, 2),
	)
})
