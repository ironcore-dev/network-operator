// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	corev1alpha1 "github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	evpnv1alpha1 "github.com/ironcore-dev/network-operator/api/evpn/v1alpha1"
	overlayv1alpha1 "github.com/ironcore-dev/network-operator/api/overlay/v1alpha1"
	poolv1alpha1 "github.com/ironcore-dev/network-operator/api/pool/v1alpha1"
)

func newRoutingDomain(name, vniLabel string) *overlayv1alpha1.RoutingDomain {
	rd := &overlayv1alpha1.RoutingDomain{Spec: overlayv1alpha1.RoutingDomainSpec{Name: name}}
	rd.Name = name
	rd.Namespace = metav1.NamespaceDefault
	if vniLabel != "" {
		rd.Labels = map[string]string{evpnv1alpha1.DangerouslySetVNILabel: vniLabel}
	}
	return rd
}

// newIndexPool builds an IndexPool with the given inclusive ranges, e.g. newIndexPool("vni", "10000..20000").
func newIndexPool(name string, ranges ...string) *poolv1alpha1.IndexPool {
	pool := &poolv1alpha1.IndexPool{Spec: poolv1alpha1.IndexPoolSpec{}}
	pool.Name = name
	pool.Namespace = metav1.NamespaceDefault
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
	fabric.Namespace = metav1.NamespaceDefault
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
			created = append(created, other)

			rd := newRoutingDomain("rd-dup", "6000")
			Expect(validator.ValidateCreate(ctx, rd)).Error().To(HaveOccurred())
			Expect(k8sClient.Create(ctx, rd)).To(MatchError(ContainSubstring("already pinned by RoutingDomain")))
		})

		It("rejects a VNI pinned by a Network", func() {
			net := newNetwork("net-pin-first", "9000")
			Expect(k8sClient.Create(ctx, net)).To(Succeed())
			created = append(created, net)

			rd := newRoutingDomain("rd-second", "9000")
			Expect(validator.ValidateCreate(ctx, rd)).Error().To(HaveOccurred())
		})
	})

	Context("ValidateCreate against fabric VNI pools", func() {
		It("rejects a VNI inside a fabric's VNI pool range", func() {
			pool := newIndexPool("idxpool-in", "10000..20000")
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			created = append(created, pool)
			fabric := newFabric("fabric-in", pool.Name)
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
			created = append(created, fabric)

			rd := newRoutingDomain("rd-in-pool", "15000")
			Expect(validator.ValidateCreate(ctx, rd)).Error().To(HaveOccurred())
		})

		It("admits a VNI outside every fabric's VNI pool range", func() {
			pool := newIndexPool("idxpool-out", "10000..20000")
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			created = append(created, pool)
			fabric := newFabric("fabric-out", pool.Name)
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
			created = append(created, fabric)

			rd := newRoutingDomain("rd-out-pool", "25000")
			Expect(validator.ValidateCreate(ctx, rd)).Error().NotTo(HaveOccurred())
		})

		It("admits a VNI when the fabric's VNI pool does not exist", func() {
			fabric := newFabric("fabric-dangling", "missing-pool")
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
			created = append(created, fabric)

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
	})

	Context("ValidateDelete", func() {
		It("admits deletion when nothing references the RoutingDomain", func() {
			rd := newRoutingDomain("rd-del", "5000")
			Expect(validator.ValidateDelete(ctx, rd)).Error().NotTo(HaveOccurred())
		})

		It("rejects deletion while a Network references the RoutingDomain", func() {
			net := newNetwork("net-ref-rd", "")
			net.Spec.RoutingDomainRef = &corev1alpha1.LocalObjectReference{Name: "rd-del-net"}
			Expect(k8sClient.Create(ctx, net)).To(Succeed())
			created = append(created, net)

			_, err := validator.ValidateDelete(ctx, newRoutingDomain("rd-del-net", ""))
			Expect(err).To(MatchError(ContainSubstring(`still referenced by Network "net-ref-rd"`)))
			Expect(validator.ValidateDelete(ctx, newRoutingDomain("rd-other", ""))).Error().NotTo(HaveOccurred())
		})

		It("rejects deletion while an ExternalPeering references the RoutingDomain", func() {
			peering := &overlayv1alpha1.ExternalPeering{
				Spec: overlayv1alpha1.ExternalPeeringSpec{
					DeviceSelector:   metav1.LabelSelector{MatchLabels: map[string]string{"role": "border-leaf"}},
					RoutingDomainRef: corev1alpha1.LocalObjectReference{Name: "rd-del-peering"},
					Peering: overlayv1alpha1.Peering{
						SourceAddress: overlayv1alpha1.SourceAddress{
							Type:             overlayv1alpha1.SourceAddressTypeLoopback,
							Name:             "Loopback10",
							IPAddressPoolRef: corev1alpha1.LocalObjectReference{Name: "loopbacks"},
						},
						RemoteASNumber: intstr.FromInt(65200),
						ListenRange:    corev1alpha1.MustParsePrefix("10.69.69.69/32"),
					},
				},
			}
			peering.Name, peering.Namespace = "peering-ref-rd", metav1.NamespaceDefault
			Expect(k8sClient.Create(ctx, peering)).To(Succeed())
			created = append(created, peering)

			_, err := validator.ValidateDelete(ctx, newRoutingDomain("rd-del-peering", ""))
			Expect(err).To(MatchError(ContainSubstring(`still referenced by ExternalPeering "peering-ref-rd"`)))
		})
	})
})
