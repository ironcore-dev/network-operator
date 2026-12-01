// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	evpnv1alpha1 "github.com/ironcore-dev/network-operator/api/evpn/v1alpha1"
	overlayv1alpha1 "github.com/ironcore-dev/network-operator/api/overlay/v1alpha1"
)

func newNetwork(name, vniLabel string) *overlayv1alpha1.Network {
	net := &overlayv1alpha1.Network{}
	net.Name = name
	net.Namespace = metav1.NamespaceDefault
	if vniLabel != "" {
		net.Labels = map[string]string{evpnv1alpha1.DangerouslySetVNILabel: vniLabel}
	}
	return net
}

var _ = Describe("Network Webhook", func() {
	var validator NetworkCustomValidator
	var created []client.Object

	BeforeEach(func() {
		validator = NetworkCustomValidator{Client: k8sClient}
		created = nil
	})

	AfterEach(func() {
		for _, obj := range created {
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, obj))).To(Succeed())
		}
	})

	Context("ValidateCreate", func() {
		It("admits a Network without the pinned-VNI label", func() {
			net := newNetwork("net-no-label", "")
			Expect(validator.ValidateCreate(ctx, net)).Error().NotTo(HaveOccurred())
		})

		It("admits a valid pinned VNI", func() {
			net := newNetwork("net-valid", "5000")
			Expect(validator.ValidateCreate(ctx, net)).Error().NotTo(HaveOccurred())
		})

		It("rejects a non-numeric VNI", func() {
			net := newNetwork("net-nan", "abc")
			Expect(validator.ValidateCreate(ctx, net)).Error().To(HaveOccurred())
		})

		It("rejects an out-of-range VNI", func() {
			net := newNetwork("net-range", "99999999")
			Expect(validator.ValidateCreate(ctx, net)).Error().To(HaveOccurred())
		})

		It("rejects a VNI pinned by another Network", func() {
			other := newNetwork("net-other", "6000")
			Expect(k8sClient.Create(ctx, other)).To(Succeed())
			created = append(created, other)

			net := newNetwork("net-dup", "6000")
			Expect(validator.ValidateCreate(ctx, net)).Error().To(HaveOccurred())
			Expect(k8sClient.Create(ctx, net)).To(MatchError(ContainSubstring("already pinned by Network")))
		})

		It("rejects a VNI pinned by a RoutingDomain", func() {
			rd := newRoutingDomain("rd-cross", "6100")
			Expect(k8sClient.Create(ctx, rd)).To(Succeed())
			created = append(created, rd)

			net := newNetwork("net-cross", "6100")
			Expect(validator.ValidateCreate(ctx, net)).Error().To(HaveOccurred())
		})

		It("rejects a VNI inside a fabric's VNI pool range", func() {
			pool := newIndexPool("net-idxpool-in", "30000..40000")
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			created = append(created, pool)
			fabric := newFabric("net-fabric-in", pool.Name)
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
			created = append(created, fabric)

			net := newNetwork("net-in-pool", "35000")
			Expect(validator.ValidateCreate(ctx, net)).Error().To(HaveOccurred())
		})

		It("admits a VNI outside every fabric's VNI pool range", func() {
			pool := newIndexPool("net-idxpool-out", "30000..40000")
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			created = append(created, pool)
			fabric := newFabric("net-fabric-out", pool.Name)
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
			created = append(created, fabric)

			net := newNetwork("net-out-pool", "45000")
			Expect(validator.ValidateCreate(ctx, net)).Error().NotTo(HaveOccurred())
		})
	})

	Context("ValidateUpdate", func() {
		It("rejects changing the pinned VNI label", func() {
			oldNet := newNetwork("net-upd", "5000")
			newNet := newNetwork("net-upd", "5001")
			Expect(validator.ValidateUpdate(ctx, oldNet, newNet)).Error().To(HaveOccurred())
		})

		It("rejects removing the pinned VNI label", func() {
			oldNet := newNetwork("net-rm", "5000")
			newNet := newNetwork("net-rm", "")
			Expect(validator.ValidateUpdate(ctx, oldNet, newNet)).Error().To(HaveOccurred())
		})

		It("rejects adding the pinned VNI label", func() {
			oldNet := newNetwork("net-add", "")
			newNet := newNetwork("net-add", "5000")
			Expect(validator.ValidateUpdate(ctx, oldNet, newNet)).Error().To(HaveOccurred())
		})

		It("admits an update that keeps the label unchanged", func() {
			oldNet := newNetwork("net-same", "5000")
			newNet := newNetwork("net-same", "5000")
			Expect(validator.ValidateUpdate(ctx, oldNet, newNet)).Error().NotTo(HaveOccurred())
		})
	})

	Context("ValidateDelete", func() {
		It("always admits deletion", func() {
			net := newNetwork("net-del", "5000")
			Expect(validator.ValidateDelete(ctx, net)).Error().NotTo(HaveOccurred())
		})
	})
})
