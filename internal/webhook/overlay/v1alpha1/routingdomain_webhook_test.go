// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	corev1alpha1 "github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	evpnv1alpha1 "github.com/ironcore-dev/network-operator/api/evpn/v1alpha1"
	overlayv1alpha1 "github.com/ironcore-dev/network-operator/api/overlay/v1alpha1"
	poolv1alpha1 "github.com/ironcore-dev/network-operator/api/pool/v1alpha1"
)

const testNamespace = "default"

// controllerSetOwner marks evi as controller-owned by owner using the suite scheme.
func controllerSetOwner(owner, evi client.Object) error {
	return controllerutil.SetControllerReference(owner, evi, scheme.Scheme)
}

func newRoutingDomain(name, vniLabel string) *overlayv1alpha1.RoutingDomain {
	rd := &overlayv1alpha1.RoutingDomain{Spec: overlayv1alpha1.RoutingDomainSpec{Name: name}}
	rd.Name = name
	rd.Namespace = testNamespace
	if vniLabel != "" {
		rd.Labels = map[string]string{overlayv1alpha1.DangerouslySetVNILabel: vniLabel}
	}
	return rd
}

// newEVPNInstance builds a minimal Bridged EVPNInstance that passes the CRD's CEL validation.
func newEVPNInstance(name string, vni int32) *corev1alpha1.EVPNInstance {
	evi := &corev1alpha1.EVPNInstance{
		Spec: corev1alpha1.EVPNInstanceSpec{
			DeviceRef:    corev1alpha1.LocalObjectReference{Name: "dev"},
			VNI:          vni,
			Type:         corev1alpha1.EVPNInstanceTypeBridged,
			VLANRef:      &corev1alpha1.LocalObjectReference{Name: "vlan"},
			RouteTargets: []corev1alpha1.EVPNRouteTarget{{Value: "1:1", Action: corev1alpha1.RouteTargetActionBoth}},
		},
	}
	evi.Name = name
	evi.Namespace = testNamespace
	return evi
}

// newIndexPool builds an IndexPool with the given inclusive ranges, e.g. newIndexPool("vni", "10000..20000").
func newIndexPool(name string, ranges ...string) *poolv1alpha1.IndexPool {
	pool := &poolv1alpha1.IndexPool{Spec: poolv1alpha1.IndexPoolSpec{}}
	pool.Name = name
	pool.Namespace = testNamespace
	for _, r := range ranges {
		pool.Spec.Ranges = append(pool.Spec.Ranges, corev1alpha1.MustParseIndexRange(r))
	}
	return pool
}

// newFabric builds a minimal Fabric that passes the CRD's CEL validation and uses poolName as its VNI pool.
func newFabric(name, poolName string) *evpnv1alpha1.Fabric {
	selector := metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}}
	mcast := corev1alpha1.MustParsePrefix("224.0.0.0/4")
	fabric := &evpnv1alpha1.Fabric{
		Spec: evpnv1alpha1.FabricSpec{
			DeviceSelector: selector,
			Loopbacks:      evpnv1alpha1.FabricLoopbacksSpec{IPAddressPoolRef: corev1alpha1.LocalObjectReference{Name: "loopbacks"}},
			Underlay: evpnv1alpha1.FabricUnderlaySpec{
				Protocol:          evpnv1alpha1.UnderlayProtocolOSPF,
				InterfaceSelector: selector,
				Addressing:        evpnv1alpha1.FabricUnderlayAddressingSpec{Unnumbered: true},
			},
			Overlay: evpnv1alpha1.FabricOverlaySpec{
				Protocol: evpnv1alpha1.OverlayProtocolIBGP,
				IBGP: &evpnv1alpha1.FabricIBGPSpec{
					ASNumber: intstr.FromInt(65000),
					RouteReflectors: []evpnv1alpha1.RouteReflectorGroup{{
						Name:                 "spines",
						DeviceSelector:       selector,
						ClientDeviceSelector: selector,
					}},
				},
				RouteTargetAllocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
					Strategy: evpnv1alpha1.RouteTargetAllocationStrategyASNDerived,
				},
			},
			BUM: evpnv1alpha1.FabricBUMSpec{
				Type:                  evpnv1alpha1.BUMTypeMulticast,
				DefaultMulticastGroup: &mcast,
				PIM: &evpnv1alpha1.FabricPIMSpec{
					AnycastRendezvousPoints: []evpnv1alpha1.AnycastRendezvousPoint{{
						Name:                 "spine-rp",
						MulticastGroups:      []corev1alpha1.IPPrefix{mcast},
						DeviceSelector:       selector,
						ClientDeviceSelector: selector,
					}},
				},
			},
			VTEP:    evpnv1alpha1.FabricVTEPSpec{DeviceSelector: selector},
			VNIPool: corev1alpha1.TypedLocalObjectReference{APIVersion: poolv1alpha1.GroupVersion.String(), Kind: "IndexPool", Name: poolName},
		},
	}
	fabric.Name = name
	fabric.Namespace = testNamespace
	return fabric
}

var _ = Describe("RoutingDomain Webhook", func() {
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

	track := func(obj client.Object) {
		created = append(created, obj)
	}

	Context("ValidateCreate", func() {
		It("admits a RoutingDomain without the pinned-VNI label", func() {
			rd := newRoutingDomain("rd-no-label", "")
			Expect(validator.ValidateCreate(ctx, rd)).Error().NotTo(HaveOccurred())
		})

		It("admits a valid pinned VNI", func() {
			rd := newRoutingDomain("rd-valid", "5000")
			Expect(validator.ValidateCreate(ctx, rd)).Error().NotTo(HaveOccurred())
		})

		It("rejects a non-numeric VNI", func() {
			rd := newRoutingDomain("rd-nan", "abc")
			Expect(validator.ValidateCreate(ctx, rd)).Error().To(HaveOccurred())
		})

		It("rejects an out-of-range VNI", func() {
			rd := newRoutingDomain("rd-range", "99999999")
			Expect(validator.ValidateCreate(ctx, rd)).Error().To(HaveOccurred())
		})

		It("rejects a VNI pinned by another RoutingDomain", func() {
			other := newRoutingDomain("rd-other", "6000")
			Expect(k8sClient.Create(ctx, other)).To(Succeed())
			track(other)

			rd := newRoutingDomain("rd-dup", "6000")
			Expect(validator.ValidateCreate(ctx, rd)).Error().To(HaveOccurred())
		})
	})

	Context("ValidateCreate against fabric VNI pools", func() {
		It("rejects a VNI inside a fabric's VNI pool range", func() {
			pool := newIndexPool("idxpool-in", "10000..20000")
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			track(pool)
			fabric := newFabric("fabric-in", pool.Name)
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
			track(fabric)

			rd := newRoutingDomain("rd-in-pool", "15000")
			Expect(validator.ValidateCreate(ctx, rd)).Error().To(HaveOccurred())
		})

		It("admits a VNI outside every fabric's VNI pool range", func() {
			pool := newIndexPool("idxpool-out", "10000..20000")
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			track(pool)
			fabric := newFabric("fabric-out", pool.Name)
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
			track(fabric)

			rd := newRoutingDomain("rd-out-pool", "25000")
			Expect(validator.ValidateCreate(ctx, rd)).Error().NotTo(HaveOccurred())
		})

		It("admits a VNI when the fabric's VNI pool does not exist", func() {
			fabric := newFabric("fabric-dangling", "missing-pool")
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
			track(fabric)

			rd := newRoutingDomain("rd-dangling", "15000")
			Expect(validator.ValidateCreate(ctx, rd)).Error().NotTo(HaveOccurred())
		})
	})

	Context("ValidateUpdate", func() {
		It("rejects changing the pinned VNI label", func() {
			oldRD := newRoutingDomain("rd-upd", "5000")
			newRD := newRoutingDomain("rd-upd", "5001")
			Expect(validator.ValidateUpdate(ctx, oldRD, newRD)).Error().To(HaveOccurred())
		})

		It("rejects removing the pinned VNI label", func() {
			oldRD := newRoutingDomain("rd-rm", "5000")
			newRD := newRoutingDomain("rd-rm", "")
			Expect(validator.ValidateUpdate(ctx, oldRD, newRD)).Error().To(HaveOccurred())
		})

		It("rejects adding the pinned VNI label", func() {
			oldRD := newRoutingDomain("rd-add", "")
			newRD := newRoutingDomain("rd-add", "5000")
			Expect(validator.ValidateUpdate(ctx, oldRD, newRD)).Error().To(HaveOccurred())
		})

		It("admits an update that keeps the label unchanged", func() {
			oldRD := newRoutingDomain("rd-same", "5000")
			newRD := newRoutingDomain("rd-same", "5000")
			Expect(validator.ValidateUpdate(ctx, oldRD, newRD)).Error().NotTo(HaveOccurred())
		})

		It("rejects a VNI used by an EVPNInstance owned by a different RoutingDomain", func() {
			owner := newRoutingDomain("rd-owner", "")
			Expect(k8sClient.Create(ctx, owner)).To(Succeed())
			track(owner)

			evi := newEVPNInstance("evi-foreign", 7000)
			Expect(controllerSetOwner(owner, evi)).To(Succeed())
			Expect(k8sClient.Create(ctx, evi)).To(Succeed())
			track(evi)

			oldRD := newRoutingDomain("rd-collide", "7000")
			newRD := newRoutingDomain("rd-collide", "7000")
			Expect(validator.ValidateUpdate(ctx, oldRD, newRD)).Error().To(HaveOccurred())
		})

		It("admits a VNI used by an EVPNInstance owned by this RoutingDomain", func() {
			rd := newRoutingDomain("rd-self", "8000")
			Expect(k8sClient.Create(ctx, rd)).To(Succeed())
			track(rd)

			evi := newEVPNInstance("evi-self", 8000)
			Expect(controllerSetOwner(rd, evi)).To(Succeed())
			Expect(k8sClient.Create(ctx, evi)).To(Succeed())
			track(evi)

			Expect(validator.ValidateUpdate(ctx, rd, rd)).Error().NotTo(HaveOccurred())
		})
	})

	Context("ValidateDelete", func() {
		It("always admits deletion", func() {
			rd := newRoutingDomain("rd-del", "5000")
			Expect(validator.ValidateDelete(ctx, rd)).Error().NotTo(HaveOccurred())
		})
	})
})
