// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	corev1alpha1 "github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	evpnv1alpha1 "github.com/ironcore-dev/network-operator/api/evpn/v1alpha1"
	overlayv1alpha1 "github.com/ironcore-dev/network-operator/api/overlay/v1alpha1"
)

func newNetworkAttachment(name, vniLabel string) *overlayv1alpha1.NetworkAttachment {
	na := &overlayv1alpha1.NetworkAttachment{
		Spec: overlayv1alpha1.NetworkAttachmentSpec{
			NetworkRef:        corev1alpha1.LocalObjectReference{Name: "net"},
			InterfaceSelector: metav1.LabelSelector{},
			Encapsulation:     overlayv1alpha1.Encapsulation{Type: overlayv1alpha1.EncapsulationTypeVLAN, ID: 100},
		},
	}
	na.Name = name
	na.Namespace = metav1.NamespaceDefault
	if vniLabel != "" {
		na.Labels = map[string]string{evpnv1alpha1.DangerouslySetVNILabel: vniLabel}
	}
	return na
}

var _ = Describe("NetworkAttachment Webhook", func() {
	var validator NetworkAttachmentCustomValidator
	var created []client.Object

	BeforeEach(func() {
		validator = NetworkAttachmentCustomValidator{Client: k8sClient}
		created = nil
	})

	AfterEach(func() {
		for _, obj := range created {
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, obj))).To(Succeed())
		}
	})

	track := func(obj client.Object) {
		created = append(created, obj)
	}

	Context("ValidateCreate", func() {
		It("admits a NetworkAttachment without the pinned-VNI label", func() {
			na := newNetworkAttachment("na-no-label", "")
			Expect(validator.ValidateCreate(ctx, na)).Error().NotTo(HaveOccurred())
		})

		It("admits a valid pinned VNI", func() {
			na := newNetworkAttachment("na-valid", "5000")
			Expect(validator.ValidateCreate(ctx, na)).Error().NotTo(HaveOccurred())
		})

		It("rejects a non-numeric VNI", func() {
			na := newNetworkAttachment("na-nan", "abc")
			Expect(validator.ValidateCreate(ctx, na)).Error().To(HaveOccurred())
		})

		It("rejects an out-of-range VNI", func() {
			na := newNetworkAttachment("na-range", "99999999")
			Expect(validator.ValidateCreate(ctx, na)).Error().To(HaveOccurred())
		})

		It("rejects a VNI pinned by another NetworkAttachment", func() {
			other := newNetworkAttachment("na-other", "6000")
			Expect(k8sClient.Create(ctx, other)).To(Succeed())
			track(other)

			na := newNetworkAttachment("na-dup", "6000")
			Expect(validator.ValidateCreate(ctx, na)).Error().To(HaveOccurred())
		})

		It("rejects a VNI pinned by a RoutingDomain", func() {
			rd := newRoutingDomain("rd-cross", "6100")
			Expect(k8sClient.Create(ctx, rd)).To(Succeed())
			track(rd)

			na := newNetworkAttachment("na-cross", "6100")
			Expect(validator.ValidateCreate(ctx, na)).Error().To(HaveOccurred())
		})

		It("rejects a VNI inside a fabric's VNI pool range", func() {
			pool := newIndexPool("na-idxpool-in", "30000..40000")
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			track(pool)
			fabric := newFabric("na-fabric-in", pool.Name)
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
			track(fabric)

			na := newNetworkAttachment("na-in-pool", "35000")
			Expect(validator.ValidateCreate(ctx, na)).Error().To(HaveOccurred())
		})

		It("admits a VNI outside every fabric's VNI pool range", func() {
			pool := newIndexPool("na-idxpool-out", "30000..40000")
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			track(pool)
			fabric := newFabric("na-fabric-out", pool.Name)
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
			track(fabric)

			na := newNetworkAttachment("na-out-pool", "45000")
			Expect(validator.ValidateCreate(ctx, na)).Error().NotTo(HaveOccurred())
		})
	})

	Context("ValidateUpdate", func() {
		It("rejects changing the pinned VNI label", func() {
			oldNA := newNetworkAttachment("na-upd", "5000")
			newNA := newNetworkAttachment("na-upd", "5001")
			Expect(validator.ValidateUpdate(ctx, oldNA, newNA)).Error().To(HaveOccurred())
		})

		It("rejects removing the pinned VNI label", func() {
			oldNA := newNetworkAttachment("na-rm", "5000")
			newNA := newNetworkAttachment("na-rm", "")
			Expect(validator.ValidateUpdate(ctx, oldNA, newNA)).Error().To(HaveOccurred())
		})

		It("rejects adding the pinned VNI label", func() {
			oldNA := newNetworkAttachment("na-add", "")
			newNA := newNetworkAttachment("na-add", "5000")
			Expect(validator.ValidateUpdate(ctx, oldNA, newNA)).Error().To(HaveOccurred())
		})

		It("admits an update that keeps the label unchanged", func() {
			oldNA := newNetworkAttachment("na-same", "5000")
			newNA := newNetworkAttachment("na-same", "5000")
			Expect(validator.ValidateUpdate(ctx, oldNA, newNA)).Error().NotTo(HaveOccurred())
		})

		It("rejects a VNI used by an EVPNInstance owned by a different NetworkAttachment", func() {
			owner := newNetworkAttachment("na-owner", "")
			Expect(k8sClient.Create(ctx, owner)).To(Succeed())
			track(owner)

			evi := newEVPNInstance("evi-na-foreign", 7000)
			Expect(controllerutil.SetControllerReference(owner, evi, scheme.Scheme)).To(Succeed())
			Expect(k8sClient.Create(ctx, evi)).To(Succeed())
			track(evi)

			oldNA := newNetworkAttachment("na-collide", "7000")
			newNA := newNetworkAttachment("na-collide", "7000")
			Expect(validator.ValidateUpdate(ctx, oldNA, newNA)).Error().To(HaveOccurred())
		})

		It("admits a VNI used by an EVPNInstance owned by this NetworkAttachment", func() {
			na := newNetworkAttachment("na-self", "8000")
			Expect(k8sClient.Create(ctx, na)).To(Succeed())
			track(na)

			evi := newEVPNInstance("evi-na-self", 8000)
			Expect(controllerutil.SetControllerReference(na, evi, scheme.Scheme)).To(Succeed())
			Expect(k8sClient.Create(ctx, evi)).To(Succeed())
			track(evi)

			Expect(validator.ValidateUpdate(ctx, na, na)).Error().NotTo(HaveOccurred())
		})
	})

	Context("ValidateDelete", func() {
		It("always admits deletion", func() {
			na := newNetworkAttachment("na-del", "5000")
			Expect(validator.ValidateDelete(ctx, na)).Error().NotTo(HaveOccurred())
		})
	})
})

var _ = Describe("RoutingDomain Webhook cross-kind VNI uniqueness", func() {
	var validator RoutingDomainCustomValidator
	var created []client.Object

	BeforeEach(func() {
		validator = RoutingDomainCustomValidator{Client: k8sClient}
		created = nil
	})

	AfterEach(func() {
		for _, obj := range created {
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, obj))).To(Succeed())
		}
	})

	It("rejects a RoutingDomain pinning a VNI already pinned by a NetworkAttachment", func() {
		na := newNetworkAttachment("na-pin-first", "9000")
		Expect(k8sClient.Create(ctx, na)).To(Succeed())
		created = append(created, na)

		rd := newRoutingDomain("rd-second", "9000")
		Expect(validator.ValidateCreate(ctx, rd)).Error().To(HaveOccurred())
	})
})
