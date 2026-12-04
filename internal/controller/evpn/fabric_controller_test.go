// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package evpn

import (
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	corev1alpha1 "github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	evpnv1alpha1 "github.com/ironcore-dev/network-operator/api/evpn/v1alpha1"
	poolv1alpha1 "github.com/ironcore-dev/network-operator/api/pool/v1alpha1"
)

// defaultMulticastGroup is the BUM L2 mcast-group shared by the fabric test fixtures.
var defaultMulticastGroup = corev1alpha1.MustParsePrefix("224.0.0.0/4")

// Minimal 2-spine / 2-leaf EVPN/VXLAN topology used by the tests below.
// All four devices share the "topology.kubernetes.io/zone: test-zone" label;
// the "role" label drives per-role loopback allocation.
//
//	(RR, RP)          (RR, RP)
//	spine-1           spine-2
//	|   \_____________/   |
//	|   /             \   |
//	leaf-1            leaf-2
//	(VTEP)            (VTEP)
//
// Loopback allocation:
//
//	lo0  (Router-ID)    — all 4 devices
//	lo1  (primary VTEP) — leaf-1, leaf-2
//	lo2  (anycast VTEP) — leaf-1, leaf-2 (only when spec.vtep.anycastVTEP is true)
//	lo100 (anycast RP)  — 1 Claim shared across spine-1, spine-2
var _ = Describe("Fabric Controller", func() {
	Context("When reconciling with unnumbered underlay addressing", func() {
		var (
			loopbackPool *poolv1alpha1.IPAddressPool
			indexPool    *poolv1alpha1.IndexPool
			spine1       *corev1alpha1.Device
			spine2       *corev1alpha1.Device
			leaf1        *corev1alpha1.Device
			leaf2        *corev1alpha1.Device
			spineIntf    *corev1alpha1.Interface
			leafIntf     *corev1alpha1.Interface
		)

		BeforeEach(func() {
			By("Creating an IPAddressPool for loopback allocation")
			loopbackPool = &poolv1alpha1.IPAddressPool{
				GenerateName: "loopback-pool-",
				Namespace:    metav1.NamespaceDefault,
				Spec: poolv1alpha1.IPAddressPoolSpec{
					Prefixes: []corev1alpha1.IPPrefix{corev1alpha1.MustParsePrefix("10.0.0.0/24")},
				},
			}
			Expect(k8sClient.Create(ctx, loopbackPool)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, loopbackPool))).To(Succeed())
			})

			By("Creating an IndexPool for vniPool allocation")
			indexPool = &poolv1alpha1.IndexPool{
				GenerateName: "index-pool-",
				Namespace:    metav1.NamespaceDefault,
				Spec: poolv1alpha1.IndexPoolSpec{
					Ranges: []corev1alpha1.IndexRange{
						{
							Start: 64512,
							End:   65534,
						},
					},
				},
			}
			Expect(k8sClient.Create(ctx, indexPool)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, indexPool))).To(Succeed())
			})

			By("Creating spine-1 (route reflector, rendezvous point)")
			spine1 = &corev1alpha1.Device{
				GenerateName: "spine1-",
				Namespace:    metav1.NamespaceDefault,
				Labels:       map[string]string{"topology.kubernetes.io/zone": "test-zone", "role": "spine"},
				Spec:         corev1alpha1.DeviceSpec{Provider: "test-provider", Endpoint: corev1alpha1.Endpoint{Address: "192.168.0.1:9339"}},
			}
			Expect(k8sClient.Create(ctx, spine1)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, spine1))).To(Succeed())
			})

			By("Creating spine-2 (route reflector, rendezvous point)")
			spine2 = &corev1alpha1.Device{
				GenerateName: "spine2-",
				Namespace:    metav1.NamespaceDefault,
				Labels:       map[string]string{"topology.kubernetes.io/zone": "test-zone", "role": "spine"},
				Spec:         corev1alpha1.DeviceSpec{Provider: "test-provider", Endpoint: corev1alpha1.Endpoint{Address: "192.168.0.2:9339"}},
			}
			Expect(k8sClient.Create(ctx, spine2)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, spine2))).To(Succeed())
			})

			By("Creating leaf-1 (VTEP)")
			leaf1 = &corev1alpha1.Device{
				GenerateName: "leaf1-",
				Namespace:    metav1.NamespaceDefault,
				Labels:       map[string]string{"topology.kubernetes.io/zone": "test-zone", "role": "leaf", evpnv1alpha1.VTEPGroupLabel: "mlag-pair-1"},
				Spec:         corev1alpha1.DeviceSpec{Provider: "test-provider", Endpoint: corev1alpha1.Endpoint{Address: "192.168.1.1:9339"}},
			}
			Expect(k8sClient.Create(ctx, leaf1)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, leaf1))).To(Succeed())
			})

			By("Creating leaf-2 (VTEP)")
			leaf2 = &corev1alpha1.Device{
				GenerateName: "leaf2-",
				Namespace:    metav1.NamespaceDefault,
				Labels:       map[string]string{"topology.kubernetes.io/zone": "test-zone", "role": "leaf", evpnv1alpha1.VTEPGroupLabel: "mlag-pair-1"},
				Spec:         corev1alpha1.DeviceSpec{Provider: "test-provider", Endpoint: corev1alpha1.Endpoint{Address: "192.168.1.2:9339"}},
			}
			Expect(k8sClient.Create(ctx, leaf2)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, leaf2))).To(Succeed())
			})

			By("Creating a fabric-facing Interface on spine-1")
			spineIntf = &corev1alpha1.Interface{
				GenerateName: spine1.Name + "-eth0-",
				Namespace:    metav1.NamespaceDefault,
				Labels:       map[string]string{"role": "fabric"},
				Spec: corev1alpha1.InterfaceSpec{
					DeviceRef:  corev1alpha1.LocalObjectReference{Name: spine1.Name},
					Name:       "eth0",
					Type:       corev1alpha1.InterfaceTypePhysical,
					AdminState: corev1alpha1.AdminStateUp,
				},
			}
			Expect(k8sClient.Create(ctx, spineIntf)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, spineIntf))).To(Succeed())
			})

			By("Creating a fabric-facing Interface on leaf-1")
			leafIntf = &corev1alpha1.Interface{
				GenerateName: leaf1.Name + "-eth0-",
				Namespace:    metav1.NamespaceDefault,
				Labels:       map[string]string{"role": "fabric"},
				Spec: corev1alpha1.InterfaceSpec{
					DeviceRef:  corev1alpha1.LocalObjectReference{Name: leaf1.Name},
					Name:       "eth0",
					Type:       corev1alpha1.InterfaceTypePhysical,
					AdminState: corev1alpha1.AdminStateUp,
				},
			}
			Expect(k8sClient.Create(ctx, leafIntf)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, leafIntf))).To(Succeed())
			})
		})

		It("Should wait for complete Anycast-RP membership when a new RP joins", func() {
			By("Limiting the loopback pool to the first RP's lo0 and shared lo100 addresses")
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(loopbackPool), loopbackPool)).To(Succeed())
				loopbackPool.Spec.Prefixes = []corev1alpha1.IPPrefix{corev1alpha1.MustParsePrefix("10.0.0.0/31")}
				g.Expect(k8sClient.Update(ctx, loopbackPool)).To(Succeed())
			}).Should(Succeed())

			By("Selecting only spine-1 as a fabric device and RP")
			spine1.Labels["rp-group"] = "spine-rp"
			Expect(k8sClient.Update(ctx, spine1)).To(Succeed())
			rpSelector := metav1.LabelSelector{MatchLabels: map[string]string{"rp-group": "spine-rp"}}
			clientSelector := metav1.LabelSelector{MatchLabels: map[string]string{"rp-group": "spine-rp", "role": "leaf"}}
			fabric := &evpnv1alpha1.Fabric{
				GenerateName: "pim-fabric-",
				Namespace:    metav1.NamespaceDefault,
				Spec: evpnv1alpha1.FabricSpec{
					DeviceSelector: rpSelector,
					Loopbacks:      evpnv1alpha1.FabricLoopbacksSpec{IPAddressPoolRef: corev1alpha1.LocalObjectReference{Name: loopbackPool.Name}},
					Underlay: evpnv1alpha1.FabricUnderlaySpec{
						Protocol:          evpnv1alpha1.UnderlayProtocolOSPF,
						InterfaceSelector: rpSelector,
						Addressing:        evpnv1alpha1.FabricUnderlayAddressingSpec{Unnumbered: true},
					},
					Overlay: evpnv1alpha1.FabricOverlaySpec{
						Protocol: evpnv1alpha1.OverlayProtocolIBGP,
						IBGP: &evpnv1alpha1.FabricIBGPSpec{
							ASNumber: intstr.FromInt(65000),
							RouteReflectors: []evpnv1alpha1.RouteReflectorGroup{{
								Name:                 "spines",
								DeviceSelector:       rpSelector,
								ClientDeviceSelector: clientSelector,
							}},
						},
						RouteTargetAllocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
							Strategy: evpnv1alpha1.RouteTargetAllocationStrategyASNDerived,
						},
					},
					BUM: evpnv1alpha1.FabricBUMSpec{
						Type:                  evpnv1alpha1.BUMTypeMulticast,
						DefaultMulticastGroup: &defaultMulticastGroup,
						PIM: &evpnv1alpha1.FabricPIMSpec{
							AnycastRendezvousPoints: []evpnv1alpha1.AnycastRendezvousPoint{{
								Name:                 "spine-rp",
								MulticastGroups:      []corev1alpha1.IPPrefix{defaultMulticastGroup},
								DeviceSelector:       rpSelector,
								ClientDeviceSelector: clientSelector,
							}},
						},
					},
					VTEP:    evpnv1alpha1.FabricVTEPSpec{DeviceSelector: clientSelector},
					VNIPool: corev1alpha1.TypedLocalObjectReference{APIVersion: poolv1alpha1.GroupVersion.String(), Kind: "IndexPool", Name: indexPool.Name},
				},
			}
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, fabric))).To(Succeed())
				Expect(k8sClient.DeleteAllOf(ctx, &poolv1alpha1.Claim{}, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
				Eventually(func(g Gomega) {
					claims := &poolv1alpha1.ClaimList{}
					g.Expect(k8sClient.List(ctx, claims, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
					g.Expect(claims.Items).To(BeEmpty())
				}).Should(Succeed())
			})

			By("Verifying a single RP includes its own lo0 address in AnycastAddresses")
			spine1Lo0 := &corev1alpha1.Interface{}
			initialPIM := &corev1alpha1.PIM{}
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + spine1.Name + "-lo0", Namespace: fabric.Namespace}, spine1Lo0)).To(Succeed())
				g.Expect(spine1Lo0.Spec.IPv4).NotTo(BeNil())
				g.Expect(spine1Lo0.Spec.IPv4.Addresses).To(HaveLen(1))
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + spine1.Name + "-multicast", Namespace: fabric.Namespace}, initialPIM)).To(Succeed())
				g.Expect(initialPIM.Spec.RendezvousPoints).To(HaveLen(1))
				g.Expect(initialPIM.Spec.RendezvousPoints[0].AnycastAddresses).To(Equal([]string{spine1Lo0.Spec.IPv4.Addresses[0].Addr().String()}))
			}).Should(Succeed())

			By("Adding spine-2 as an RP while the loopback pool is exhausted")
			spine2.Labels["rp-group"] = "spine-rp"
			Expect(k8sClient.Update(ctx, spine2)).To(Succeed())
			Eventually(func(g Gomega) {
				claim := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + spine2.Name + "-lo0", Namespace: fabric.Namespace}, claim)).To(Succeed())
				g.Expect(claim.Status.Value).To(BeEmpty())
			}).Should(Succeed())

			By("Verifying no PIM is created for the new RP and existing membership is preserved")
			Consistently(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + spine2.Name + "-multicast", Namespace: fabric.Namespace}, &corev1alpha1.PIM{}))).To(BeTrue())
				pim := &corev1alpha1.PIM{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(initialPIM), pim)).To(Succeed())
				g.Expect(pim.ResourceVersion).To(Equal(initialPIM.ResourceVersion))
			}, "1s").Should(Succeed())

			By("Expanding the loopback pool so spine-2 can receive its lo0 address")
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(loopbackPool), loopbackPool)).To(Succeed())
				loopbackPool.Spec.Prefixes = []corev1alpha1.IPPrefix{corev1alpha1.MustParsePrefix("10.0.0.0/30")}
				g.Expect(k8sClient.Update(ctx, loopbackPool)).To(Succeed())
			}).Should(Succeed())
			spine2Lo0 := &corev1alpha1.Interface{}
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + spine2.Name + "-lo0", Namespace: fabric.Namespace}, spine2Lo0)).To(Succeed())
				g.Expect(spine2Lo0.Spec.IPv4).NotTo(BeNil())
				g.Expect(spine2Lo0.Spec.IPv4.Addresses).To(HaveLen(1))
			}).Should(Succeed())

			By("Verifying both RPs receive the complete membership without manual reconciliation")
			memberAddrs := []string{spine1Lo0.Spec.IPv4.Addresses[0].Addr().String(), spine2Lo0.Spec.IPv4.Addresses[0].Addr().String()}
			for _, spine := range []*corev1alpha1.Device{spine1, spine2} {
				Eventually(func(g Gomega) {
					pim := &corev1alpha1.PIM{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + spine.Name + "-multicast", Namespace: fabric.Namespace}, pim)).To(Succeed())
					g.Expect(pim.Spec.RendezvousPoints).To(HaveLen(1))
					g.Expect(pim.Spec.RendezvousPoints[0].AnycastAddresses).To(ConsistOf(memberAddrs))
				}).Should(Succeed())
			}
		})

		It("Should create lo0 Claims for all fabric devices, lo1/lo2 Claims for VTEP devices, and one lo100 Claim per RP group", func() {
			By("Creating the Fabric resource with unnumbered addressing")
			fabric := &evpnv1alpha1.Fabric{
				GenerateName: "fabric-",
				Namespace:    metav1.NamespaceDefault,
				Spec: evpnv1alpha1.FabricSpec{
					DeviceSelector: metav1.LabelSelector{
						MatchLabels: map[string]string{"topology.kubernetes.io/zone": "test-zone"},
					},
					Loopbacks: evpnv1alpha1.FabricLoopbacksSpec{
						IPAddressPoolRef: corev1alpha1.LocalObjectReference{Name: loopbackPool.Name},
					},
					Underlay: evpnv1alpha1.FabricUnderlaySpec{
						Protocol:          evpnv1alpha1.UnderlayProtocolOSPF,
						InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "fabric"}},
						Addressing:        evpnv1alpha1.FabricUnderlayAddressingSpec{Unnumbered: true},
					},
					Overlay: evpnv1alpha1.FabricOverlaySpec{
						Protocol: evpnv1alpha1.OverlayProtocolIBGP,
						IBGP: &evpnv1alpha1.FabricIBGPSpec{
							ASNumber:     intstr.FromInt(65000),
							MaximumPaths: ptr.To[int8](4),
							RouteReflectors: []evpnv1alpha1.RouteReflectorGroup{
								{
									Name:                 "spines",
									DeviceSelector:       metav1.LabelSelector{MatchLabels: map[string]string{"role": "spine"}},
									ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
								},
							},
						},
						RouteTargetAllocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
							Strategy: evpnv1alpha1.RouteTargetAllocationStrategyASNDerived,
						},
					},
					BUM: evpnv1alpha1.FabricBUMSpec{
						Type:                  evpnv1alpha1.BUMTypeMulticast,
						DefaultMulticastGroup: &defaultMulticastGroup,
						PIM: &evpnv1alpha1.FabricPIMSpec{
							AnycastRendezvousPoints: []evpnv1alpha1.AnycastRendezvousPoint{
								{
									Name:                 "spine-rp",
									MulticastGroups:      []corev1alpha1.IPPrefix{corev1alpha1.MustParsePrefix("224.0.0.0/4")},
									DeviceSelector:       metav1.LabelSelector{MatchLabels: map[string]string{"role": "spine"}},
									ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
								},
							},
						},
					},
					VTEP: evpnv1alpha1.FabricVTEPSpec{
						DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
						AnycastVTEP:    true,
					},
					VNIPool: corev1alpha1.TypedLocalObjectReference{
						APIVersion: poolv1alpha1.GroupVersion.String(),
						Kind:       "IndexPool",
						Name:       indexPool.Name,
					},
				},
			}
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, fabric))).To(Succeed())
				Expect(k8sClient.DeleteAllOf(ctx, &poolv1alpha1.Claim{}, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
				Eventually(func(g Gomega) {
					list := &poolv1alpha1.ClaimList{}
					g.Expect(k8sClient.List(ctx, list, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
					g.Expect(list.Items).To(BeEmpty())
				}).Should(Succeed())
			})

			By("Verifying the controller adds a finalizer")
			Eventually(func(g Gomega) {
				f := &evpnv1alpha1.Fabric{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(fabric), f)).To(Succeed())
				g.Expect(controllerutil.ContainsFinalizer(f, evpnv1alpha1.FinalizerName)).To(BeTrue())
			}).Should(Succeed())

			By("Verifying lo0 Claims are created for all 4 fabric devices")
			for _, d := range []*corev1alpha1.Device{spine1, spine2, leaf1, leaf2} {
				Eventually(func(g Gomega) {
					claim := &poolv1alpha1.Claim{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + d.Name + "-lo0", Namespace: metav1.NamespaceDefault}, claim)).To(Succeed())
					g.Expect(claim.Spec.PoolRef.Name).To(Equal(loopbackPool.Name))
					g.Expect(claim.Spec.PoolRef.Kind).To(Equal("IPAddressPool"))
					g.Expect(claim.OwnerReferences).To(ContainElement(
						SatisfyAll(
							HaveField("Kind", "Fabric"),
							HaveField("Name", fabric.Name),
							HaveField("Controller", HaveValue(BeTrue())),
						),
					))
				}).Should(Succeed())
			}

			By("Verifying lo0 addresses are allocated in device name order")
			Eventually(func(g Gomega) {
				for i, d := range []*corev1alpha1.Device{leaf1, leaf2, spine1, spine2} {
					claim := &poolv1alpha1.Claim{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + d.Name + "-lo0", Namespace: metav1.NamespaceDefault}, claim)).To(Succeed())
					g.Expect(claim.Status.Value).To(Equal(fmt.Sprintf("10.0.0.%d", i)))
				}
			}).Should(Succeed())

			By("Verifying lo1 Claims are created per VTEP device and one lo2 Claim per vtep-group")
			for _, d := range []*corev1alpha1.Device{leaf1, leaf2} {
				Eventually(func(g Gomega) {
					claim := &poolv1alpha1.Claim{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + d.Name + "-lo1", Namespace: metav1.NamespaceDefault}, claim)).To(Succeed())
				}).Should(Succeed())
			}
			Eventually(func(g Gomega) {
				claim := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-mlag-pair-1-lo2", Namespace: metav1.NamespaceDefault}, claim)).To(Succeed())
			}).Should(Succeed())

			By("Verifying a single lo100 Claim is created for the spine-rp RP group")
			Eventually(func(g Gomega) {
				claim := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-spine-rp-lo100", Namespace: metav1.NamespaceDefault}, claim)).To(Succeed())
			}).Should(Succeed())

			By("Verifying lo0 Interfaces are created for all 4 fabric devices once Claims are allocated")
			for _, d := range []*corev1alpha1.Device{spine1, spine2, leaf1, leaf2} {
				Eventually(func(g Gomega) {
					intf := &corev1alpha1.Interface{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + d.Name + "-lo0", Namespace: metav1.NamespaceDefault}, intf)).To(Succeed())
					g.Expect(intf.Spec.Type).To(Equal(corev1alpha1.InterfaceTypeLoopback))
					g.Expect(intf.Spec.DeviceRef.Name).To(Equal(d.Name))
					g.Expect(intf.Spec.Name).To(Equal("Loopback0"))
					g.Expect(intf.Spec.AdminState).To(Equal(corev1alpha1.AdminStateUp))
					g.Expect(intf.Spec.Description).To(Equal("Router-ID, BGP Source"))
					g.Expect(intf.Spec.IPv4).NotTo(BeNil())
					g.Expect(intf.Spec.IPv4.Addresses).To(HaveLen(1))
				}).Should(Succeed())
			}

			By("Verifying lo1 and lo2 Interfaces are created for leaf (VTEP) devices")
			for _, d := range []*corev1alpha1.Device{leaf1, leaf2} {
				for loIdx, id := range []string{"lo1", "lo2"} {
					descriptions := []string{"Primary VTEP", "VTEP Anycast"}
					Eventually(func(g Gomega) {
						intf := &corev1alpha1.Interface{}
						g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + d.Name + "-" + id, Namespace: metav1.NamespaceDefault}, intf)).To(Succeed())
						g.Expect(intf.Spec.Type).To(Equal(corev1alpha1.InterfaceTypeLoopback))
						g.Expect(intf.Spec.DeviceRef.Name).To(Equal(d.Name))
						g.Expect(intf.Spec.Name).To(Equal("Loopback" + id[2:]))
						g.Expect(intf.Spec.AdminState).To(Equal(corev1alpha1.AdminStateUp))
						g.Expect(intf.Spec.Description).To(Equal(descriptions[loIdx]))
						g.Expect(intf.Spec.IPv4).NotTo(BeNil())
						g.Expect(intf.Spec.IPv4.Addresses).To(HaveLen(1))
					}).Should(Succeed())
				}
			}

			By("Verifying the lo100 Interface is created on each spine (shared RP address)")
			for _, d := range []*corev1alpha1.Device{spine1, spine2} {
				Eventually(func(g Gomega) {
					intf := &corev1alpha1.Interface{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + d.Name + "-lo100", Namespace: metav1.NamespaceDefault}, intf)).To(Succeed())
					g.Expect(intf.Spec.Type).To(Equal(corev1alpha1.InterfaceTypeLoopback))
					g.Expect(intf.Spec.DeviceRef.Name).To(Equal(d.Name))
					g.Expect(intf.Spec.Name).To(Equal("Loopback100"))
					g.Expect(intf.Spec.AdminState).To(Equal(corev1alpha1.AdminStateUp))
					g.Expect(intf.Spec.Description).To(Equal("Rendezvous Point"))
					g.Expect(intf.Spec.IPv4).NotTo(BeNil())
					g.Expect(intf.Spec.IPv4.Addresses).To(HaveLen(1))
				}).Should(Succeed())
			}

			By("Verifying underlay interfaces are patched with MTU 9216 and unnumbered IPv4 pointing to lo0")
			for _, intf := range []*corev1alpha1.Interface{spineIntf, leafIntf} {
				Eventually(func(g Gomega) {
					i := &corev1alpha1.Interface{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(intf), i)).To(Succeed())
					g.Expect(i.Spec.MTU).To(Equal(int32(9216)))
					g.Expect(i.Spec.IPv4).NotTo(BeNil())
					g.Expect(i.Spec.IPv4.Unnumbered).NotTo(BeNil())
					g.Expect(i.Spec.IPv4.Unnumbered.InterfaceRef.Name).To(Equal(fabric.Name + "-" + i.Spec.DeviceRef.Name + "-lo0"))
				}).Should(Succeed())
			}

			By("Verifying an OSPF resource is created per fabric device with the expected interface roles")
			deviceUplinks := map[string]*corev1alpha1.Interface{
				spine1.Name: spineIntf,
				leaf1.Name:  leafIntf,
			}
			for _, d := range []*corev1alpha1.Device{spine1, spine2, leaf1, leaf2} {
				Eventually(func(g Gomega) {
					ospf := &corev1alpha1.OSPF{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + d.Name + "-underlay", Namespace: metav1.NamespaceDefault}, ospf)).To(Succeed())
					g.Expect(ospf.Spec.DeviceRef.Name).To(Equal(d.Name))
					g.Expect(ospf.Spec.Instance).To(Equal("UNDERLAY"))
					g.Expect(ospf.Spec.AdminState).To(Equal(corev1alpha1.AdminStateUp))
					g.Expect(ospf.Spec.LogAdjacencyChanges).To(HaveValue(BeTrue()))

					// RouterID should match the lo0 address of this device.
					lo0 := &corev1alpha1.Interface{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + d.Name + "-lo0", Namespace: metav1.NamespaceDefault}, lo0)).To(Succeed())
					g.Expect(lo0.Spec.IPv4).NotTo(BeNil())
					g.Expect(lo0.Spec.IPv4.Addresses).To(HaveLen(1))
					g.Expect(ospf.Spec.RouterID).To(Equal(lo0.Spec.IPv4.Addresses[0].Addr().String()))

					// lo0 must be present, area 0.0.0.0, passive=true.
					g.Expect(ospf.Spec.InterfaceRefs).To(ContainElement(SatisfyAll(
						HaveField("LocalObjectReference.Name", fabric.Name+"-"+d.Name+"-lo0"),
						HaveField("Area", "0.0.0.0"),
						HaveField("Passive", HaveValue(BeTrue())),
					)))

					// Each device in deviceUplinks has its uplink as an active member.
					if up, ok := deviceUplinks[d.Name]; ok {
						g.Expect(ospf.Spec.InterfaceRefs).To(ContainElement(SatisfyAll(
							HaveField("LocalObjectReference.Name", up.Name),
							HaveField("Area", "0.0.0.0"),
							HaveField("Passive", BeNil()),
						)))
					}

					g.Expect(ospf.OwnerReferences).To(ContainElement(SatisfyAll(
						HaveField("Kind", "Fabric"),
						HaveField("Name", fabric.Name),
						HaveField("Controller", BeNil()),
					)))
				}).Should(Succeed())
			}

			By("Verifying a BGP resource is created per fabric device with iBGP overlay settings")
			for _, d := range []*corev1alpha1.Device{spine1, spine2, leaf1, leaf2} {
				Eventually(func(g Gomega) {
					bgp := &corev1alpha1.BGP{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + d.Name + "-overlay", Namespace: metav1.NamespaceDefault}, bgp)).To(Succeed())
					g.Expect(bgp.Spec.DeviceRef.Name).To(Equal(d.Name))
					g.Expect(bgp.Spec.ASNumber).To(Equal(intstr.FromInt(65000)))
					g.Expect(bgp.Spec.AdminState).To(Equal(corev1alpha1.AdminStateUp))

					// RouterID should match the lo0 address of this device.
					lo0 := &corev1alpha1.Interface{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + d.Name + "-lo0", Namespace: metav1.NamespaceDefault}, lo0)).To(Succeed())
					g.Expect(lo0.Spec.IPv4).NotTo(BeNil())
					g.Expect(bgp.Spec.RouterID).To(Equal(lo0.Spec.IPv4.Addresses[0].Addr().String()))

					// iBGP fabric: retain route-target all is not configured.
					g.Expect(bgp.Spec.AddressFamilies).NotTo(BeNil())
					g.Expect(bgp.Spec.AddressFamilies.L2vpnEvpn).NotTo(BeNil())
					g.Expect(bgp.Spec.AddressFamilies.L2vpnEvpn.Enabled).To(BeTrue())
					g.Expect(bgp.Spec.AddressFamilies.L2vpnEvpn.RouteTargetPolicy).To(BeNil())

					// iBGP EVPN multipath must reflect the fabric maximumPaths.
					g.Expect(bgp.Spec.AddressFamilies.L2vpnEvpn.Multipath).NotTo(BeNil())
					g.Expect(bgp.Spec.AddressFamilies.L2vpnEvpn.Multipath.Enabled).To(BeTrue())
					g.Expect(bgp.Spec.AddressFamilies.L2vpnEvpn.Multipath.Ibgp).NotTo(BeNil())
					g.Expect(bgp.Spec.AddressFamilies.L2vpnEvpn.Multipath.Ibgp.MaximumPaths).To(Equal(int8(4)))

					g.Expect(bgp.OwnerReferences).To(ContainElement(SatisfyAll(
						HaveField("Kind", "Fabric"),
						HaveField("Name", fabric.Name),
						HaveField("Controller", BeNil()),
					)))
				}).Should(Succeed())
			}

			By("Verifying BGPPeer resources for spine→leaf (RR client) and leaf→spine relationships")
			for _, spine := range []*corev1alpha1.Device{spine1, spine2} {
				for _, leaf := range []*corev1alpha1.Device{leaf1, leaf2} {
					// Spine → Leaf peer (routeReflectorClient: true)
					Eventually(func(g Gomega) {
						peer := &corev1alpha1.BGPPeer{}
						g.Expect(k8sClient.Get(ctx, client.ObjectKey{
							Name:      fabric.Name + "-" + spine.Name + "-" + leaf.Name,
							Namespace: metav1.NamespaceDefault,
						}, peer)).To(Succeed())
						g.Expect(peer.Spec.DeviceRef.Name).To(Equal(spine.Name))
						g.Expect(peer.Spec.BgpRef.Name).To(Equal(fabric.Name + "-" + spine.Name + "-overlay"))
						g.Expect(peer.Spec.ASNumber).To(Equal(intstr.FromInt(65000)))
						g.Expect(peer.Spec.LocalAddress).NotTo(BeNil())
						g.Expect(peer.Spec.LocalAddress.InterfaceRef.Name).To(Equal(fabric.Name + "-" + spine.Name + "-lo0"))

						// Peer address should match the leaf's lo0 address.
						leafLo0 := &corev1alpha1.Interface{}
						g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + leaf.Name + "-lo0", Namespace: metav1.NamespaceDefault}, leafLo0)).To(Succeed())
						g.Expect(peer.Spec.Address).To(Equal(leafLo0.Spec.IPv4.Addresses[0].Addr().String()))

						g.Expect(peer.Spec.AddressFamilies).NotTo(BeNil())
						g.Expect(peer.Spec.AddressFamilies.L2vpnEvpn).NotTo(BeNil())
						g.Expect(peer.Spec.AddressFamilies.L2vpnEvpn.Enabled).To(BeTrue())
						g.Expect(peer.Spec.AddressFamilies.L2vpnEvpn.SendCommunity).To(Equal(corev1alpha1.BGPCommunityTypeBoth))
						g.Expect(peer.Spec.AddressFamilies.L2vpnEvpn.RouteReflectorClient).To(BeTrue())
					}).Should(Succeed())

					// Leaf → Spine peer (routeReflectorClient: false)
					Eventually(func(g Gomega) {
						peer := &corev1alpha1.BGPPeer{}
						g.Expect(k8sClient.Get(ctx, client.ObjectKey{
							Name:      fabric.Name + "-" + leaf.Name + "-" + spine.Name,
							Namespace: metav1.NamespaceDefault,
						}, peer)).To(Succeed())
						g.Expect(peer.Spec.DeviceRef.Name).To(Equal(leaf.Name))
						g.Expect(peer.Spec.BgpRef.Name).To(Equal(fabric.Name + "-" + leaf.Name + "-overlay"))

						g.Expect(peer.Spec.AddressFamilies).NotTo(BeNil())
						g.Expect(peer.Spec.AddressFamilies.L2vpnEvpn).NotTo(BeNil())
						g.Expect(peer.Spec.AddressFamilies.L2vpnEvpn.RouteReflectorClient).To(BeFalse())
					}).Should(Succeed())
				}
			}

			By("Verifying PIM resources are created for RP devices (spines) with anycast addresses")
			for _, spine := range []*corev1alpha1.Device{spine1, spine2} {
				Eventually(func(g Gomega) {
					pim := &corev1alpha1.PIM{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + spine.Name + "-multicast", Namespace: metav1.NamespaceDefault}, pim)).To(Succeed())
					g.Expect(pim.Spec.DeviceRef.Name).To(Equal(spine.Name))
					g.Expect(pim.Spec.AdminState).To(Equal(corev1alpha1.AdminStateUp))

					// RP must have a rendezvous point entry with the complete member set.
					g.Expect(pim.Spec.RendezvousPoints).To(HaveLen(1))
					rp := pim.Spec.RendezvousPoints[0]

					// Anycast IP is the lo100 address.
					lo100 := &corev1alpha1.Interface{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + spine.Name + "-lo100", Namespace: metav1.NamespaceDefault}, lo100)).To(Succeed())
					g.Expect(lo100.Spec.IPv4).NotTo(BeNil())
					g.Expect(rp.Address).To(Equal(lo100.Spec.IPv4.Addresses[0].Addr().String()))

					g.Expect(rp.MulticastGroups).To(HaveLen(1))
					g.Expect(rp.MulticastGroups[0].String()).To(Equal("224.0.0.0/4"))

					memberAddrs := make([]string, 0, 2)
					for _, member := range []*corev1alpha1.Device{spine1, spine2} {
						lo0 := &corev1alpha1.Interface{}
						g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + member.Name + "-lo0", Namespace: metav1.NamespaceDefault}, lo0)).To(Succeed())
						g.Expect(lo0.Spec.IPv4).NotTo(BeNil())
						g.Expect(lo0.Spec.IPv4.Addresses).To(HaveLen(1))
						memberAddrs = append(memberAddrs, lo0.Spec.IPv4.Addresses[0].Addr().String())
					}
					g.Expect(rp.AnycastAddresses).To(ConsistOf(memberAddrs))

					// Interface refs should include lo0, lo100, and the uplink.
					g.Expect(pim.Spec.InterfaceRefs).To(ContainElement(HaveField("Name", fabric.Name+"-"+spine.Name+"-lo0")))
					g.Expect(pim.Spec.InterfaceRefs).To(ContainElement(HaveField("Name", fabric.Name+"-"+spine.Name+"-lo100")))

					g.Expect(pim.OwnerReferences).To(ContainElement(SatisfyAll(
						HaveField("Kind", "Fabric"),
						HaveField("Name", fabric.Name),
						HaveField("Controller", BeNil()),
					)))
				}).Should(Succeed())
			}

			By("Verifying PIM resources are created for client devices (leaves) without anycast addresses")
			for _, leaf := range []*corev1alpha1.Device{leaf1, leaf2} {
				Eventually(func(g Gomega) {
					pim := &corev1alpha1.PIM{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + leaf.Name + "-multicast", Namespace: metav1.NamespaceDefault}, pim)).To(Succeed())
					g.Expect(pim.Spec.DeviceRef.Name).To(Equal(leaf.Name))

					g.Expect(pim.Spec.RendezvousPoints).To(HaveLen(1))
					rp := pim.Spec.RendezvousPoints[0]

					// Same anycast IP as spines.
					g.Expect(rp.Address).NotTo(BeEmpty())
					g.Expect(rp.MulticastGroups).To(HaveLen(1))

					// Clients have no anycast addresses.
					g.Expect(rp.AnycastAddresses).To(BeEmpty())

					// Interface refs should include lo0, lo1 (VTEP).
					g.Expect(pim.Spec.InterfaceRefs).To(ContainElement(HaveField("Name", fabric.Name+"-"+leaf.Name+"-lo0")))
					g.Expect(pim.Spec.InterfaceRefs).To(ContainElement(HaveField("Name", fabric.Name+"-"+leaf.Name+"-lo1")))
				}).Should(Succeed())
			}

			By("Verifying NVE resources are created for VTEP devices (leaves)")
			for _, leaf := range []*corev1alpha1.Device{leaf1, leaf2} {
				Eventually(func(g Gomega) {
					nve := &corev1alpha1.NetworkVirtualizationEdge{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + leaf.Name + "-nve", Namespace: metav1.NamespaceDefault}, nve)).To(Succeed())
					g.Expect(nve.Spec.DeviceRef.Name).To(Equal(leaf.Name))
					g.Expect(nve.Spec.AdminState).To(Equal(corev1alpha1.AdminStateUp))
					g.Expect(nve.Spec.HostReachability).To(Equal(corev1alpha1.HostReachabilityTypeBGP))
					g.Expect(nve.Spec.SuppressARP).To(BeTrue())
					g.Expect(nve.Spec.SourceInterfaceRef.Name).To(Equal(fabric.Name + "-" + leaf.Name + "-lo1"))
					g.Expect(nve.Spec.AnycastSourceInterfaceRef).NotTo(BeNil())
					g.Expect(nve.Spec.AnycastSourceInterfaceRef.Name).To(Equal(fabric.Name + "-" + leaf.Name + "-lo2"))

					// L2 BUM mcast-group is taken from spec.bum.defaultMulticastGroup.
					g.Expect(nve.Spec.MulticastGroups).NotTo(BeNil())
					g.Expect(nve.Spec.MulticastGroups.L2).NotTo(BeNil())
					g.Expect(nve.Spec.MulticastGroups.L2.String()).To(Equal("224.0.0.0/4"))
					g.Expect(nve.Spec.MulticastGroups.L3).To(BeNil())

					g.Expect(nve.OwnerReferences).To(ContainElement(SatisfyAll(
						HaveField("Kind", "Fabric"),
						HaveField("Name", fabric.Name),
						HaveField("Controller", BeNil()),
					)))
				}).Should(Succeed())
			}

			By("Verifying convergence conditions report correct state")
			Eventually(func(g Gomega) {
				f := &evpnv1alpha1.Fabric{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(fabric), f)).To(Succeed())

				// Underlay: OSPF resources exist but no device controller sets Operational in envtest.
				g.Expect(f.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", evpnv1alpha1.UnderlayConvergedCondition),
					HaveField("Status", metav1.ConditionFalse),
					HaveField("Reason", evpnv1alpha1.NotConvergedReason),
				)))

				// Overlay: BGPPeer resources exist but no device controller sets Operational in envtest.
				g.Expect(f.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", evpnv1alpha1.OverlayConvergedCondition),
					HaveField("Status", metav1.ConditionFalse),
					HaveField("Reason", evpnv1alpha1.NotConvergedReason),
				)))

				// Ready is False because convergence conditions are not met.
				g.Expect(f.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", corev1alpha1.ReadyCondition),
					HaveField("Status", metav1.ConditionFalse),
				)))
			}).Should(Succeed())
		})

		It("Should gate the lo2 anycast VTEP loopback on spec.vtep.anycastVTEP and clean it up on a transition to false", func() {
			By("Creating the Fabric with anycastVTEP disabled")
			fabric := &evpnv1alpha1.Fabric{
				Name:      "anycast-fabric",
				Namespace: metav1.NamespaceDefault,
				Spec: evpnv1alpha1.FabricSpec{
					DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"topology.kubernetes.io/zone": "test-zone"}},
					Loopbacks:      evpnv1alpha1.FabricLoopbacksSpec{IPAddressPoolRef: corev1alpha1.LocalObjectReference{Name: loopbackPool.Name}},
					Underlay: evpnv1alpha1.FabricUnderlaySpec{
						Protocol:          evpnv1alpha1.UnderlayProtocolOSPF,
						InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "fabric"}},
						Addressing:        evpnv1alpha1.FabricUnderlayAddressingSpec{Unnumbered: true},
					},
					Overlay: evpnv1alpha1.FabricOverlaySpec{
						Protocol: evpnv1alpha1.OverlayProtocolIBGP,
						IBGP: &evpnv1alpha1.FabricIBGPSpec{
							ASNumber: intstr.FromInt(65000),
							RouteReflectors: []evpnv1alpha1.RouteReflectorGroup{{
								Name:                 "spines",
								DeviceSelector:       metav1.LabelSelector{MatchLabels: map[string]string{"role": "spine"}},
								ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
							}},
						},
						RouteTargetAllocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
							Strategy: evpnv1alpha1.RouteTargetAllocationStrategyASNDerived,
						},
					},
					BUM: evpnv1alpha1.FabricBUMSpec{
						Type:                  evpnv1alpha1.BUMTypeMulticast,
						DefaultMulticastGroup: &defaultMulticastGroup,
						PIM: &evpnv1alpha1.FabricPIMSpec{
							AnycastRendezvousPoints: []evpnv1alpha1.AnycastRendezvousPoint{{
								Name:                 "spine-rp",
								MulticastGroups:      []corev1alpha1.IPPrefix{corev1alpha1.MustParsePrefix("224.0.0.0/4")},
								DeviceSelector:       metav1.LabelSelector{MatchLabels: map[string]string{"role": "spine"}},
								ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
							}},
						},
					},
					VTEP: evpnv1alpha1.FabricVTEPSpec{
						DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
						AnycastVTEP:    false,
					},
					VNIPool: corev1alpha1.TypedLocalObjectReference{APIVersion: poolv1alpha1.GroupVersion.String(), Kind: "IndexPool", Name: indexPool.Name},
				},
			}
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, fabric))).To(Succeed())
				Expect(k8sClient.DeleteAllOf(ctx, &poolv1alpha1.Claim{}, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
				Eventually(func(g Gomega) {
					list := &poolv1alpha1.ClaimList{}
					g.Expect(k8sClient.List(ctx, list, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
					g.Expect(list.Items).To(BeEmpty())
				}).Should(Succeed())
			})

			By("Verifying lo1 is created but lo2 is not")
			for _, d := range []*corev1alpha1.Device{leaf1, leaf2} {
				Eventually(func(g Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + d.Name + "-lo1", Namespace: metav1.NamespaceDefault}, &poolv1alpha1.Claim{})).To(Succeed())
				}).Should(Succeed())
				Consistently(func(g Gomega) {
					g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + d.Name + "-lo2", Namespace: metav1.NamespaceDefault}, &poolv1alpha1.Claim{}))).To(BeTrue())
					g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + d.Name + "-lo2", Namespace: metav1.NamespaceDefault}, &corev1alpha1.Interface{}))).To(BeTrue())
				}, "1s").Should(Succeed())
			}

			By("Verifying the NVE has no anycast source interface reference")
			for _, d := range []*corev1alpha1.Device{leaf1, leaf2} {
				Eventually(func(g Gomega) {
					nve := &corev1alpha1.NetworkVirtualizationEdge{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + d.Name + "-nve", Namespace: metav1.NamespaceDefault}, nve)).To(Succeed())
					g.Expect(nve.Spec.AnycastSourceInterfaceRef).To(BeNil())
				}).Should(Succeed())
			}

			By("Enabling anycastVTEP and verifying lo2 Claim, Interface, and NVE reference appear")
			Eventually(func(g Gomega) {
				f := &evpnv1alpha1.Fabric{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(fabric), f)).To(Succeed())
				f.Spec.VTEP.AnycastVTEP = true
				g.Expect(k8sClient.Update(ctx, f)).To(Succeed())
			}).Should(Succeed())

			// One group Claim for the shared mlag-pair-1 group (both leaf1 and leaf2).
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-mlag-pair-1-lo2", Namespace: metav1.NamespaceDefault}, &poolv1alpha1.Claim{})).To(Succeed())
			}).Should(Succeed())
			// Per-device Interfaces and NVE references are still per-device.
			for _, d := range []*corev1alpha1.Device{leaf1, leaf2} {
				Eventually(func(g Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + d.Name + "-lo2", Namespace: metav1.NamespaceDefault}, &corev1alpha1.Interface{})).To(Succeed())
					nve := &corev1alpha1.NetworkVirtualizationEdge{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + d.Name + "-nve", Namespace: metav1.NamespaceDefault}, nve)).To(Succeed())
					g.Expect(nve.Spec.AnycastSourceInterfaceRef).NotTo(BeNil())
					g.Expect(nve.Spec.AnycastSourceInterfaceRef.Name).To(Equal(fabric.Name + "-" + d.Name + "-lo2"))
				}).Should(Succeed())
			}

			By("Disabling anycastVTEP again and verifying lo2 Claim and Interface are cleaned up")
			Eventually(func(g Gomega) {
				f := &evpnv1alpha1.Fabric{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(fabric), f)).To(Succeed())
				f.Spec.VTEP.AnycastVTEP = false
				g.Expect(k8sClient.Update(ctx, f)).To(Succeed())
			}).Should(Succeed())

			for _, d := range []*corev1alpha1.Device{leaf1, leaf2} {
				Eventually(func(g Gomega) {
					g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + d.Name + "-lo2", Namespace: metav1.NamespaceDefault}, &poolv1alpha1.Claim{}))).To(BeTrue())
					g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + d.Name + "-lo2", Namespace: metav1.NamespaceDefault}, &corev1alpha1.Interface{}))).To(BeTrue())
					nve := &corev1alpha1.NetworkVirtualizationEdge{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + d.Name + "-nve", Namespace: metav1.NamespaceDefault}, nve)).To(Succeed())
					g.Expect(nve.Spec.AnycastSourceInterfaceRef).To(BeNil())
				}).Should(Succeed())
			}
		})

		It("Should create exactly one lo2 Claim for two devices sharing the same vtep-group value, and assign the same address to both Interfaces", func() {
			// leaf1 and leaf2 both carry VTEPGroupLabel="mlag-pair-1" (set in BeforeEach).
			By("Creating the Fabric with anycastVTEP enabled")
			fabric := &evpnv1alpha1.Fabric{
				GenerateName: "fabric-grp-",
				Namespace:    metav1.NamespaceDefault,
				Spec: evpnv1alpha1.FabricSpec{
					DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"topology.kubernetes.io/zone": "test-zone"}},
					Loopbacks:      evpnv1alpha1.FabricLoopbacksSpec{IPAddressPoolRef: corev1alpha1.LocalObjectReference{Name: loopbackPool.Name}},
					Underlay: evpnv1alpha1.FabricUnderlaySpec{
						Protocol:          evpnv1alpha1.UnderlayProtocolOSPF,
						InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "fabric"}},
						Addressing:        evpnv1alpha1.FabricUnderlayAddressingSpec{Unnumbered: true},
					},
					Overlay: evpnv1alpha1.FabricOverlaySpec{
						Protocol: evpnv1alpha1.OverlayProtocolIBGP,
						IBGP: &evpnv1alpha1.FabricIBGPSpec{
							ASNumber: intstr.FromInt(65001),
							RouteReflectors: []evpnv1alpha1.RouteReflectorGroup{{
								Name:                 "spines",
								DeviceSelector:       metav1.LabelSelector{MatchLabels: map[string]string{"role": "spine"}},
								ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
							}},
						},
						RouteTargetAllocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
							Strategy: evpnv1alpha1.RouteTargetAllocationStrategyASNDerived,
						},
					},
					BUM: evpnv1alpha1.FabricBUMSpec{
						Type:                  evpnv1alpha1.BUMTypeMulticast,
						DefaultMulticastGroup: &defaultMulticastGroup,
						PIM: &evpnv1alpha1.FabricPIMSpec{
							AnycastRendezvousPoints: []evpnv1alpha1.AnycastRendezvousPoint{{
								Name:                 "spine-rp",
								MulticastGroups:      []corev1alpha1.IPPrefix{corev1alpha1.MustParsePrefix("224.0.0.0/4")},
								DeviceSelector:       metav1.LabelSelector{MatchLabels: map[string]string{"role": "spine"}},
								ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
							}},
						},
					},
					VTEP: evpnv1alpha1.FabricVTEPSpec{
						DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
						AnycastVTEP:    true,
					},
					VNIPool: corev1alpha1.TypedLocalObjectReference{APIVersion: poolv1alpha1.GroupVersion.String(), Kind: "IndexPool", Name: indexPool.Name},
				},
			}
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, fabric))).To(Succeed())
				Expect(k8sClient.DeleteAllOf(ctx, &poolv1alpha1.Claim{}, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
				Eventually(func(g Gomega) {
					list := &poolv1alpha1.ClaimList{}
					g.Expect(k8sClient.List(ctx, list, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
					g.Expect(list.Items).To(BeEmpty())
				}).Should(Succeed())
			})

			By("Verifying exactly one lo2 Claim exists for the group")
			groupClaimName := fabric.Name + "-mlag-pair-1-lo2"
			Eventually(func(g Gomega) {
				claim := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: groupClaimName, Namespace: metav1.NamespaceDefault}, claim)).To(Succeed())
			}).Should(Succeed())
			Consistently(func(g Gomega) {
				claimList := &poolv1alpha1.ClaimList{}
				g.Expect(k8sClient.List(ctx, claimList, client.InNamespace(metav1.NamespaceDefault),
					client.MatchingLabels{evpnv1alpha1.FabricLabel: fabric.Name})).To(Succeed())
				lo2Claims := make([]poolv1alpha1.Claim, 0)
				for _, c := range claimList.Items {
					if len(c.Name) >= 3 && c.Name[len(c.Name)-3:] == "lo2" {
						lo2Claims = append(lo2Claims, c)
					}
				}
				g.Expect(lo2Claims).To(HaveLen(1), "expected exactly one lo2 Claim for the fabric")
			}, "2s").Should(Succeed())

			By("Verifying both devices' lo2 Interfaces are created and reference the same address")
			Eventually(func(g Gomega) {
				intf1 := &corev1alpha1.Interface{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + leaf1.Name + "-lo2", Namespace: metav1.NamespaceDefault}, intf1)).To(Succeed())
				g.Expect(intf1.Spec.IPv4).NotTo(BeNil())
				g.Expect(intf1.Spec.IPv4.Addresses).To(HaveLen(1))

				intf2 := &corev1alpha1.Interface{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + leaf2.Name + "-lo2", Namespace: metav1.NamespaceDefault}, intf2)).To(Succeed())
				g.Expect(intf2.Spec.IPv4).NotTo(BeNil())
				g.Expect(intf2.Spec.IPv4.Addresses).To(HaveLen(1))

				g.Expect(intf1.Spec.IPv4.Addresses[0]).To(Equal(intf2.Spec.IPv4.Addresses[0]),
					"both devices in the same vtep-group must share the same anycast lo2 address")
			}).Should(Succeed())
		})

		It("Should create two distinct lo2 Claims for two devices in different vtep-group values", func() {
			By("Patching leaf2 to use a different vtep-group value than leaf1")
			Eventually(func(g Gomega) {
				d := &corev1alpha1.Device{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(leaf2), d)).To(Succeed())
				d.Labels[evpnv1alpha1.VTEPGroupLabel] = "mlag-pair-2"
				g.Expect(k8sClient.Update(ctx, d)).To(Succeed())
			}).Should(Succeed())
			DeferCleanup(func() {
				// Restore leaf2 to mlag-pair-1 for other tests.
				Eventually(func(g Gomega) {
					d := &corev1alpha1.Device{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(leaf2), d)).To(Succeed())
					d.Labels[evpnv1alpha1.VTEPGroupLabel] = "mlag-pair-1"
					g.Expect(k8sClient.Update(ctx, d)).To(Succeed())
				}).Should(Succeed())
			})

			By("Creating the Fabric with anycastVTEP enabled")
			fabric := &evpnv1alpha1.Fabric{
				GenerateName: "fabric-2grp-",
				Namespace:    metav1.NamespaceDefault,
				Spec: evpnv1alpha1.FabricSpec{
					DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"topology.kubernetes.io/zone": "test-zone"}},
					Loopbacks:      evpnv1alpha1.FabricLoopbacksSpec{IPAddressPoolRef: corev1alpha1.LocalObjectReference{Name: loopbackPool.Name}},
					Underlay: evpnv1alpha1.FabricUnderlaySpec{
						Protocol:          evpnv1alpha1.UnderlayProtocolOSPF,
						InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "fabric"}},
						Addressing:        evpnv1alpha1.FabricUnderlayAddressingSpec{Unnumbered: true},
					},
					Overlay: evpnv1alpha1.FabricOverlaySpec{
						Protocol: evpnv1alpha1.OverlayProtocolIBGP,
						IBGP: &evpnv1alpha1.FabricIBGPSpec{
							ASNumber: intstr.FromInt(65002),
							RouteReflectors: []evpnv1alpha1.RouteReflectorGroup{{
								Name:                 "spines",
								DeviceSelector:       metav1.LabelSelector{MatchLabels: map[string]string{"role": "spine"}},
								ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
							}},
						},
						RouteTargetAllocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
							Strategy: evpnv1alpha1.RouteTargetAllocationStrategyASNDerived,
						},
					},
					BUM: evpnv1alpha1.FabricBUMSpec{
						Type:                  evpnv1alpha1.BUMTypeMulticast,
						DefaultMulticastGroup: &defaultMulticastGroup,
						PIM: &evpnv1alpha1.FabricPIMSpec{
							AnycastRendezvousPoints: []evpnv1alpha1.AnycastRendezvousPoint{{
								Name:                 "spine-rp",
								MulticastGroups:      []corev1alpha1.IPPrefix{corev1alpha1.MustParsePrefix("224.0.0.0/4")},
								DeviceSelector:       metav1.LabelSelector{MatchLabels: map[string]string{"role": "spine"}},
								ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
							}},
						},
					},
					VTEP: evpnv1alpha1.FabricVTEPSpec{
						DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
						AnycastVTEP:    true,
					},
					VNIPool: corev1alpha1.TypedLocalObjectReference{APIVersion: poolv1alpha1.GroupVersion.String(), Kind: "IndexPool", Name: indexPool.Name},
				},
			}
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, fabric))).To(Succeed())
				Expect(k8sClient.DeleteAllOf(ctx, &poolv1alpha1.Claim{}, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
				Eventually(func(g Gomega) {
					list := &poolv1alpha1.ClaimList{}
					g.Expect(k8sClient.List(ctx, list, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
					g.Expect(list.Items).To(BeEmpty())
				}).Should(Succeed())
			})

			By("Verifying two distinct lo2 Claims are created — one per group")
			group1ClaimName := fabric.Name + "-mlag-pair-1-lo2"
			group2ClaimName := fabric.Name + "-mlag-pair-2-lo2"
			Eventually(func(g Gomega) {
				claim1 := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: group1ClaimName, Namespace: metav1.NamespaceDefault}, claim1)).To(Succeed())
				claim2 := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: group2ClaimName, Namespace: metav1.NamespaceDefault}, claim2)).To(Succeed())
			}).Should(Succeed())

			By("Verifying the two lo2 Claims resolve to distinct addresses")
			Eventually(func(g Gomega) {
				claim1 := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: group1ClaimName, Namespace: metav1.NamespaceDefault}, claim1)).To(Succeed())
				g.Expect(claim1.Status.Value).NotTo(BeEmpty())

				claim2 := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: group2ClaimName, Namespace: metav1.NamespaceDefault}, claim2)).To(Succeed())
				g.Expect(claim2.Status.Value).NotTo(BeEmpty())

				g.Expect(claim1.Status.Value).NotTo(Equal(claim2.Status.Value),
					"each vtep-group must receive a distinct anycast IP")
			}).Should(Succeed())
		})

		It("Should set Fabric Ready=False with reason MissingVTEPGroupLabel when a selected VTEP device lacks the vtep-group label", func() {
			By("Removing the vtep-group label from leaf1")
			Eventually(func(g Gomega) {
				d := &corev1alpha1.Device{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(leaf1), d)).To(Succeed())
				delete(d.Labels, evpnv1alpha1.VTEPGroupLabel)
				g.Expect(k8sClient.Update(ctx, d)).To(Succeed())
			}).Should(Succeed())
			DeferCleanup(func() {
				// Restore label so other tests are not affected.
				Eventually(func(g Gomega) {
					d := &corev1alpha1.Device{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(leaf1), d)).To(Succeed())
					if d.Labels == nil {
						d.Labels = make(map[string]string)
					}
					d.Labels[evpnv1alpha1.VTEPGroupLabel] = "mlag-pair-1"
					g.Expect(k8sClient.Update(ctx, d)).To(Succeed())
				}).Should(Succeed())
			})

			By("Creating the Fabric with anycastVTEP enabled")
			fabric := &evpnv1alpha1.Fabric{
				GenerateName: "fabric-nolabel-",
				Namespace:    metav1.NamespaceDefault,
				Spec: evpnv1alpha1.FabricSpec{
					DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"topology.kubernetes.io/zone": "test-zone"}},
					Loopbacks:      evpnv1alpha1.FabricLoopbacksSpec{IPAddressPoolRef: corev1alpha1.LocalObjectReference{Name: loopbackPool.Name}},
					Underlay: evpnv1alpha1.FabricUnderlaySpec{
						Protocol:          evpnv1alpha1.UnderlayProtocolOSPF,
						InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "fabric"}},
						Addressing:        evpnv1alpha1.FabricUnderlayAddressingSpec{Unnumbered: true},
					},
					Overlay: evpnv1alpha1.FabricOverlaySpec{
						Protocol: evpnv1alpha1.OverlayProtocolIBGP,
						IBGP: &evpnv1alpha1.FabricIBGPSpec{
							ASNumber: intstr.FromInt(65003),
							RouteReflectors: []evpnv1alpha1.RouteReflectorGroup{{
								Name:                 "spines",
								DeviceSelector:       metav1.LabelSelector{MatchLabels: map[string]string{"role": "spine"}},
								ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
							}},
						},
						RouteTargetAllocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
							Strategy: evpnv1alpha1.RouteTargetAllocationStrategyASNDerived,
						},
					},
					BUM: evpnv1alpha1.FabricBUMSpec{
						Type:                  evpnv1alpha1.BUMTypeMulticast,
						DefaultMulticastGroup: &defaultMulticastGroup,
						PIM: &evpnv1alpha1.FabricPIMSpec{
							AnycastRendezvousPoints: []evpnv1alpha1.AnycastRendezvousPoint{{
								Name:                 "spine-rp",
								MulticastGroups:      []corev1alpha1.IPPrefix{corev1alpha1.MustParsePrefix("224.0.0.0/4")},
								DeviceSelector:       metav1.LabelSelector{MatchLabels: map[string]string{"role": "spine"}},
								ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
							}},
						},
					},
					VTEP: evpnv1alpha1.FabricVTEPSpec{
						DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
						AnycastVTEP:    true,
					},
					VNIPool: corev1alpha1.TypedLocalObjectReference{APIVersion: poolv1alpha1.GroupVersion.String(), Kind: "IndexPool", Name: indexPool.Name},
				},
			}
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, fabric))).To(Succeed())
				Expect(k8sClient.DeleteAllOf(ctx, &poolv1alpha1.Claim{}, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
				Eventually(func(g Gomega) {
					list := &poolv1alpha1.ClaimList{}
					g.Expect(k8sClient.List(ctx, list, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
					g.Expect(list.Items).To(BeEmpty())
				}).Should(Succeed())
			})

			By("Verifying Fabric has Ready=False")
			// RecomputeReady sets Ready=False with reason "NotReady" (from corev1alpha1.NotReadyReason)
			// when any sub-condition is False. The MissingVTEPGroupLabelReason appears in the
			// recorded Event, not in the Ready condition itself.
			Eventually(func(g Gomega) {
				f := &evpnv1alpha1.Fabric{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(fabric), f)).To(Succeed())
				readyCond := meta.FindStatusCondition(f.Status.Conditions, corev1alpha1.ReadyCondition)
				g.Expect(readyCond).NotTo(BeNil(), "Ready condition must be set")
				g.Expect(readyCond.Status).NotTo(Equal(metav1.ConditionTrue))
			}).Should(Succeed())

			By("Verifying no lo2 Claim or Interface is created for either leaf device")
			Consistently(func(g Gomega) {
				claimList := &poolv1alpha1.ClaimList{}
				g.Expect(k8sClient.List(ctx, claimList, client.InNamespace(metav1.NamespaceDefault),
					client.MatchingLabels{evpnv1alpha1.FabricLabel: fabric.Name})).To(Succeed())
				for _, c := range claimList.Items {
					g.Expect(c.Name).NotTo(ContainSubstring("lo2"),
						"no lo2 Claim should be created when a device is missing the vtep-group label")
				}
				for _, d := range []*corev1alpha1.Device{leaf1, leaf2} {
					g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{
						Name:      fabric.Name + "-" + d.Name + "-lo2",
						Namespace: metav1.NamespaceDefault,
					}, &corev1alpha1.Interface{}))).To(BeTrue())
				}
			}, "2s").Should(Succeed())
		})
	})

	Context("When reconciling with numbered underlay addressing", func() {
		var (
			loopbackPool *poolv1alpha1.IPAddressPool
			prefixPool   *poolv1alpha1.IPPrefixPool
			indexPool    *poolv1alpha1.IndexPool
			spine1       *corev1alpha1.Device
			leaf1        *corev1alpha1.Device
			spineIntf    *corev1alpha1.Interface
			leafIntf     *corev1alpha1.Interface
		)

		BeforeEach(func() {
			By("Creating an IPAddressPool for loopback allocation")
			loopbackPool = &poolv1alpha1.IPAddressPool{
				GenerateName: "loopback-pool-",
				Namespace:    metav1.NamespaceDefault,
				Spec: poolv1alpha1.IPAddressPoolSpec{
					Prefixes: []corev1alpha1.IPPrefix{corev1alpha1.MustParsePrefix("10.0.0.0/24")},
				},
			}
			Expect(k8sClient.Create(ctx, loopbackPool)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, loopbackPool))).To(Succeed())
			})

			By("Creating an IPPrefixPool for P2P link allocation")
			prefixPool = &poolv1alpha1.IPPrefixPool{
				GenerateName: "p2p-pool-",
				Namespace:    metav1.NamespaceDefault,
				Spec: poolv1alpha1.IPPrefixPoolSpec{
					Prefixes:               []corev1alpha1.IPPrefix{corev1alpha1.MustParsePrefix("10.1.0.0/16")},
					AllocationPrefixLength: 31,
				},
			}
			Expect(k8sClient.Create(ctx, prefixPool)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, prefixPool))).To(Succeed())
			})

			By("Creating an IndexPool for VNI allocation")
			indexPool = &poolv1alpha1.IndexPool{
				GenerateName: "index-pool-",
				Namespace:    metav1.NamespaceDefault,
				Spec: poolv1alpha1.IndexPoolSpec{
					Ranges: []corev1alpha1.IndexRange{{Start: 64512, End: 65534}},
				},
			}
			Expect(k8sClient.Create(ctx, indexPool)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, indexPool))).To(Succeed())
			})

			By("Creating spine-1")
			spine1 = &corev1alpha1.Device{
				GenerateName: "spine1-",
				Namespace:    metav1.NamespaceDefault,
				Labels:       map[string]string{"topology.kubernetes.io/zone": "test-zone", "role": "spine"},
				Spec:         corev1alpha1.DeviceSpec{Provider: "test-provider", Endpoint: corev1alpha1.Endpoint{Address: "192.168.0.1:9339"}},
			}
			Expect(k8sClient.Create(ctx, spine1)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, spine1))).To(Succeed())
			})

			By("Creating leaf-1")
			leaf1 = &corev1alpha1.Device{
				GenerateName: "leaf1-",
				Namespace:    metav1.NamespaceDefault,
				Labels:       map[string]string{"topology.kubernetes.io/zone": "test-zone", "role": "leaf"},
				Spec:         corev1alpha1.DeviceSpec{Provider: "test-provider", Endpoint: corev1alpha1.Endpoint{Address: "192.168.1.1:9339"}},
			}
			Expect(k8sClient.Create(ctx, leaf1)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, leaf1))).To(Succeed())
			})

			By("Creating a fabric-facing Interface on spine-1 with neighbor label pointing to leaf-1's interface")
			// Create both interfaces first, then set the neighbor labels so each points to the other.
			spineIntf = &corev1alpha1.Interface{
				GenerateName: spine1.Name + "-eth0-",
				Namespace:    metav1.NamespaceDefault,
				Labels:       map[string]string{"role": "fabric"},
				Spec: corev1alpha1.InterfaceSpec{
					DeviceRef:  corev1alpha1.LocalObjectReference{Name: spine1.Name},
					Name:       "eth0",
					Type:       corev1alpha1.InterfaceTypePhysical,
					AdminState: corev1alpha1.AdminStateUp,
				},
			}
			Expect(k8sClient.Create(ctx, spineIntf)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, spineIntf))).To(Succeed())
			})

			leafIntf = &corev1alpha1.Interface{
				GenerateName: leaf1.Name + "-eth0-",
				Namespace:    metav1.NamespaceDefault,
				Labels:       map[string]string{"role": "fabric"},
				Spec: corev1alpha1.InterfaceSpec{
					DeviceRef:  corev1alpha1.LocalObjectReference{Name: leaf1.Name},
					Name:       "eth0",
					Type:       corev1alpha1.InterfaceTypePhysical,
					AdminState: corev1alpha1.AdminStateUp,
				},
			}
			Expect(k8sClient.Create(ctx, leafIntf)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, leafIntf))).To(Succeed())
			})

			By("Setting neighbor labels to pair the interfaces as a link")
			spineOrig := spineIntf.DeepCopy()
			spineIntf.Labels[corev1alpha1.PhysicalInterfaceNeighborLabel] = leafIntf.Name
			Expect(k8sClient.Patch(ctx, spineIntf, client.MergeFrom(spineOrig))).To(Succeed())

			leafOrig := leafIntf.DeepCopy()
			leafIntf.Labels[corev1alpha1.PhysicalInterfaceNeighborLabel] = spineIntf.Name
			Expect(k8sClient.Patch(ctx, leafIntf, client.MergeFrom(leafOrig))).To(Succeed())
		})

		It("Should allocate one /31 prefix Claim per link and assign host addresses to both ends", func() {
			By("Creating the Fabric resource with numbered addressing")
			fabric := &evpnv1alpha1.Fabric{
				GenerateName: "fabric-",
				Namespace:    metav1.NamespaceDefault,
				Spec: evpnv1alpha1.FabricSpec{
					DeviceSelector: metav1.LabelSelector{
						MatchLabels: map[string]string{"topology.kubernetes.io/zone": "test-zone"},
					},
					Loopbacks: evpnv1alpha1.FabricLoopbacksSpec{
						IPAddressPoolRef: corev1alpha1.LocalObjectReference{Name: loopbackPool.Name},
					},
					Underlay: evpnv1alpha1.FabricUnderlaySpec{
						Protocol:          evpnv1alpha1.UnderlayProtocolOSPF,
						InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "fabric"}},
						Addressing: evpnv1alpha1.FabricUnderlayAddressingSpec{
							IPPrefixPoolRef: &corev1alpha1.LocalObjectReference{Name: prefixPool.Name},
						},
					},
					Overlay: evpnv1alpha1.FabricOverlaySpec{
						Protocol: evpnv1alpha1.OverlayProtocolIBGP,
						IBGP: &evpnv1alpha1.FabricIBGPSpec{
							ASNumber: intstr.FromInt(65000),
							RouteReflectors: []evpnv1alpha1.RouteReflectorGroup{
								{
									Name:                 "spines",
									DeviceSelector:       metav1.LabelSelector{MatchLabels: map[string]string{"role": "spine"}},
									ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
								},
							},
						},
						RouteTargetAllocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
							Strategy: evpnv1alpha1.RouteTargetAllocationStrategyASNDerived,
						},
					},
					BUM: evpnv1alpha1.FabricBUMSpec{
						Type:                  evpnv1alpha1.BUMTypeMulticast,
						DefaultMulticastGroup: &defaultMulticastGroup,
						PIM: &evpnv1alpha1.FabricPIMSpec{
							AnycastRendezvousPoints: []evpnv1alpha1.AnycastRendezvousPoint{
								{
									Name:                 "spine-rp",
									MulticastGroups:      []corev1alpha1.IPPrefix{corev1alpha1.MustParsePrefix("224.0.0.0/4")},
									DeviceSelector:       metav1.LabelSelector{MatchLabels: map[string]string{"role": "spine"}},
									ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
								},
							},
						},
					},
					VTEP: evpnv1alpha1.FabricVTEPSpec{
						DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
					},
					VNIPool: corev1alpha1.TypedLocalObjectReference{
						APIVersion: poolv1alpha1.GroupVersion.String(),
						Kind:       "IndexPool",
						Name:       indexPool.Name,
					},
				},
			}
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, fabric))).To(Succeed())
				Expect(k8sClient.DeleteAllOf(ctx, &poolv1alpha1.Claim{}, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
				Eventually(func(g Gomega) {
					list := &poolv1alpha1.ClaimList{}
					g.Expect(k8sClient.List(ctx, list, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
					g.Expect(list.Items).To(BeEmpty())
				}).Should(Succeed())
			})

			// Stable claim name: alphabetically sorted interface names.
			claimName := fabric.Name + "-" + min(spineIntf.Name, leafIntf.Name) + "-" + max(spineIntf.Name, leafIntf.Name) + "-p2p"

			By("Verifying a single p2p Claim is created for the link")
			Eventually(func(g Gomega) {
				claim := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: claimName, Namespace: metav1.NamespaceDefault}, claim)).To(Succeed())
				g.Expect(claim.Spec.PoolRef.Kind).To(Equal("IPPrefixPool"))
				g.Expect(claim.Spec.PoolRef.Name).To(Equal(prefixPool.Name))
			}).Should(Succeed())

			By("Verifying the spine-side interface is patched with MTU 9216 and a /31 address")
			Eventually(func(g Gomega) {
				i := &corev1alpha1.Interface{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(spineIntf), i)).To(Succeed())
				g.Expect(i.Spec.MTU).To(Equal(int32(9216)))
				g.Expect(i.Spec.IPv4).NotTo(BeNil())
				g.Expect(i.Spec.IPv4.Addresses).To(HaveLen(1))
				g.Expect(i.Spec.IPv4.Addresses[0].Bits()).To(Equal(31))
			}).Should(Succeed())

			By("Verifying the leaf-side interface is patched with MTU 9216 and the peer /31 address")
			Eventually(func(g Gomega) {
				i := &corev1alpha1.Interface{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(leafIntf), i)).To(Succeed())
				g.Expect(i.Spec.MTU).To(Equal(int32(9216)))
				g.Expect(i.Spec.IPv4).NotTo(BeNil())
				g.Expect(i.Spec.IPv4.Addresses).To(HaveLen(1))
				g.Expect(i.Spec.IPv4.Addresses[0].Bits()).To(Equal(31))
			}).Should(Succeed())

			By("Verifying the two addresses are adjacent and from the same /31")
			Eventually(func(g Gomega) {
				si := &corev1alpha1.Interface{}
				li := &corev1alpha1.Interface{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(spineIntf), si)).To(Succeed())
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(leafIntf), li)).To(Succeed())
				g.Expect(si.Spec.IPv4.Addresses).To(HaveLen(1))
				g.Expect(li.Spec.IPv4.Addresses).To(HaveLen(1))
				spineAddr := si.Spec.IPv4.Addresses[0].Addr()
				leafAddr := li.Spec.IPv4.Addresses[0].Addr()
				// The two addresses must differ and share the same masked prefix.
				g.Expect(spineAddr).NotTo(Equal(leafAddr))
				g.Expect(si.Spec.IPv4.Addresses[0].Masked()).To(Equal(li.Spec.IPv4.Addresses[0].Masked()))
			}).Should(Succeed())
		})
	})

	Context("When reconciling with the ISIS underlay protocol", func() {
		var (
			loopbackPool *poolv1alpha1.IPAddressPool
			indexPool    *poolv1alpha1.IndexPool
			spine1       *corev1alpha1.Device
			leaf1        *corev1alpha1.Device
			spineIntf    *corev1alpha1.Interface
			leafIntf     *corev1alpha1.Interface
		)

		BeforeEach(func() {
			By("Creating an IPAddressPool for loopback allocation")
			loopbackPool = &poolv1alpha1.IPAddressPool{
				GenerateName: "loopback-pool-",
				Namespace:    metav1.NamespaceDefault,
				Spec: poolv1alpha1.IPAddressPoolSpec{
					Prefixes: []corev1alpha1.IPPrefix{corev1alpha1.MustParsePrefix("10.0.0.0/24")},
				},
			}
			Expect(k8sClient.Create(ctx, loopbackPool)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, loopbackPool))).To(Succeed())
			})

			By("Creating an IndexPool for VNI allocation")
			indexPool = &poolv1alpha1.IndexPool{
				GenerateName: "index-pool-",
				Namespace:    metav1.NamespaceDefault,
				Spec: poolv1alpha1.IndexPoolSpec{
					Ranges: []corev1alpha1.IndexRange{{Start: 64512, End: 65534}},
				},
			}
			Expect(k8sClient.Create(ctx, indexPool)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, indexPool))).To(Succeed())
			})

			By("Creating spine-1")
			spine1 = &corev1alpha1.Device{
				GenerateName: "spine1-",
				Namespace:    metav1.NamespaceDefault,
				Labels:       map[string]string{"topology.kubernetes.io/zone": "test-zone", "role": "spine"},
				Spec:         corev1alpha1.DeviceSpec{Provider: "test-provider", Endpoint: corev1alpha1.Endpoint{Address: "192.168.0.1:9339"}},
			}
			Expect(k8sClient.Create(ctx, spine1)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, spine1))).To(Succeed())
			})

			By("Creating leaf-1")
			leaf1 = &corev1alpha1.Device{
				GenerateName: "leaf1-",
				Namespace:    metav1.NamespaceDefault,
				Labels:       map[string]string{"topology.kubernetes.io/zone": "test-zone", "role": "leaf"},
				Spec:         corev1alpha1.DeviceSpec{Provider: "test-provider", Endpoint: corev1alpha1.Endpoint{Address: "192.168.1.1:9339"}},
			}
			Expect(k8sClient.Create(ctx, leaf1)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, leaf1))).To(Succeed())
			})

			By("Creating a fabric-facing Interface on spine-1")
			spineIntf = &corev1alpha1.Interface{
				GenerateName: spine1.Name + "-eth0-",
				Namespace:    metav1.NamespaceDefault,
				Labels:       map[string]string{"role": "fabric"},
				Spec: corev1alpha1.InterfaceSpec{
					DeviceRef:  corev1alpha1.LocalObjectReference{Name: spine1.Name},
					Name:       "eth0",
					Type:       corev1alpha1.InterfaceTypePhysical,
					AdminState: corev1alpha1.AdminStateUp,
				},
			}
			Expect(k8sClient.Create(ctx, spineIntf)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, spineIntf))).To(Succeed())
			})

			By("Creating a fabric-facing Interface on leaf-1")
			leafIntf = &corev1alpha1.Interface{
				GenerateName: leaf1.Name + "-eth0-",
				Namespace:    metav1.NamespaceDefault,
				Labels:       map[string]string{"role": "fabric"},
				Spec: corev1alpha1.InterfaceSpec{
					DeviceRef:  corev1alpha1.LocalObjectReference{Name: leaf1.Name},
					Name:       "eth0",
					Type:       corev1alpha1.InterfaceTypePhysical,
					AdminState: corev1alpha1.AdminStateUp,
				},
			}
			Expect(k8sClient.Create(ctx, leafIntf)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, leafIntf))).To(Succeed())
			})
		})

		It("Should create an ISIS resource per device with Cisco EVPN-VXLAN defaults", func() {
			By("Creating the Fabric resource with ISIS underlay")
			fabric := &evpnv1alpha1.Fabric{
				GenerateName: "fabric-",
				Namespace:    metav1.NamespaceDefault,
				Spec: evpnv1alpha1.FabricSpec{
					DeviceSelector: metav1.LabelSelector{
						MatchLabels: map[string]string{"topology.kubernetes.io/zone": "test-zone"},
					},
					Loopbacks: evpnv1alpha1.FabricLoopbacksSpec{
						IPAddressPoolRef: corev1alpha1.LocalObjectReference{Name: loopbackPool.Name},
					},
					Underlay: evpnv1alpha1.FabricUnderlaySpec{
						Protocol:          evpnv1alpha1.UnderlayProtocolISIS,
						InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "fabric"}},
						Addressing:        evpnv1alpha1.FabricUnderlayAddressingSpec{Unnumbered: true},
					},
					Overlay: evpnv1alpha1.FabricOverlaySpec{
						Protocol: evpnv1alpha1.OverlayProtocolIBGP,
						IBGP: &evpnv1alpha1.FabricIBGPSpec{
							ASNumber: intstr.FromInt(65000),
							RouteReflectors: []evpnv1alpha1.RouteReflectorGroup{
								{
									Name:                 "spines",
									DeviceSelector:       metav1.LabelSelector{MatchLabels: map[string]string{"role": "spine"}},
									ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
								},
							},
						},
						RouteTargetAllocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
							Strategy: evpnv1alpha1.RouteTargetAllocationStrategyASNDerived,
						},
					},
					BUM: evpnv1alpha1.FabricBUMSpec{
						Type:                  evpnv1alpha1.BUMTypeMulticast,
						DefaultMulticastGroup: &defaultMulticastGroup,
						PIM: &evpnv1alpha1.FabricPIMSpec{
							AnycastRendezvousPoints: []evpnv1alpha1.AnycastRendezvousPoint{
								{
									Name:                 "spine-rp",
									MulticastGroups:      []corev1alpha1.IPPrefix{corev1alpha1.MustParsePrefix("224.0.0.0/4")},
									DeviceSelector:       metav1.LabelSelector{MatchLabels: map[string]string{"role": "spine"}},
									ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
								},
							},
						},
					},
					VTEP: evpnv1alpha1.FabricVTEPSpec{
						DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
					},
					VNIPool: corev1alpha1.TypedLocalObjectReference{
						APIVersion: poolv1alpha1.GroupVersion.String(),
						Kind:       "IndexPool",
						Name:       indexPool.Name,
					},
				},
			}
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, fabric))).To(Succeed())
				Expect(k8sClient.DeleteAllOf(ctx, &poolv1alpha1.Claim{}, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
				Eventually(func(g Gomega) {
					list := &poolv1alpha1.ClaimList{}
					g.Expect(k8sClient.List(ctx, list, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
					g.Expect(list.Items).To(BeEmpty())
				}).Should(Succeed())
			})

			deviceUplinks := map[string]*corev1alpha1.Interface{
				spine1.Name: spineIntf,
				leaf1.Name:  leafIntf,
			}

			By("Verifying an ISIS resource is created per fabric device with Cisco EVPN-VXLAN defaults")
			for _, d := range []*corev1alpha1.Device{spine1, leaf1} {
				Eventually(func(g Gomega) {
					isis := &corev1alpha1.ISIS{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + d.Name + "-underlay", Namespace: metav1.NamespaceDefault}, isis)).To(Succeed())
					g.Expect(isis.Spec.DeviceRef.Name).To(Equal(d.Name))
					g.Expect(isis.Spec.Instance).To(Equal("UNDERLAY"))
					g.Expect(isis.Spec.AdminState).To(Equal(corev1alpha1.AdminStateUp))
					g.Expect(isis.Spec.Type).To(Equal(corev1alpha1.ISISLevel2))
					g.Expect(isis.Spec.OverloadBit).To(Equal(corev1alpha1.OverloadBitOnStartup))
					g.Expect(isis.Spec.AddressFamilies).To(ConsistOf(corev1alpha1.AddressFamilyIPv4Unicast))

					// NET must be derivable from the lo0 address using the documented padding scheme.
					lo0 := &corev1alpha1.Interface{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + d.Name + "-lo0", Namespace: metav1.NamespaceDefault}, lo0)).To(Succeed())
					g.Expect(lo0.Spec.IPv4).NotTo(BeNil())
					g.Expect(lo0.Spec.IPv4.Addresses).To(HaveLen(1))
					expectedNET, err := isisNETFromIPv4(lo0.Spec.IPv4.Addresses[0].Addr().String())
					g.Expect(err).NotTo(HaveOccurred())
					g.Expect(isis.Spec.NetworkEntityTitle).To(Equal(expectedNET))

					// lo0 and the device's uplink must be present in InterfaceRefs.
					g.Expect(isis.Spec.InterfaceRefs).To(ContainElement(corev1alpha1.LocalObjectReference{Name: fabric.Name + "-" + d.Name + "-lo0"}))
					g.Expect(isis.Spec.InterfaceRefs).To(ContainElement(corev1alpha1.LocalObjectReference{Name: deviceUplinks[d.Name].Name}))

					g.Expect(isis.OwnerReferences).To(ContainElement(SatisfyAll(
						HaveField("Kind", "Fabric"),
						HaveField("Name", fabric.Name),
						HaveField("Controller", BeNil()),
					)))
				}).Should(Succeed())
			}
		})
	})

	Context("When reconciling an iBGP overlay with an rr-plane label", func() {
		const planeLabel = "evpn.networking.metal.ironcore.dev/rr-plane"

		var (
			loopbackPool *poolv1alpha1.IPAddressPool
			indexPool    *poolv1alpha1.IndexPool
			addrSeq      int
		)

		mkDevice := func(labels map[string]string) *corev1alpha1.Device {
			addrSeq++
			d := &corev1alpha1.Device{
				GenerateName: "plane-dev-",
				Namespace:    metav1.NamespaceDefault,
				Labels:       labels,
				Spec: corev1alpha1.DeviceSpec{
					Provider: "test-provider",
					Endpoint: corev1alpha1.Endpoint{Address: fmt.Sprintf("192.168.9.%d:9339", addrSeq)},
				},
			}
			Expect(k8sClient.Create(ctx, d)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, d))).To(Succeed())
			})
			return d
		}

		mkFabric := func() *evpnv1alpha1.Fabric {
			fabric := &evpnv1alpha1.Fabric{
				GenerateName: "plane-",
				Namespace:    metav1.NamespaceDefault,
				Spec: evpnv1alpha1.FabricSpec{
					DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"plane-fabric": "yes", "role": "spine"}},
					Loopbacks:      evpnv1alpha1.FabricLoopbacksSpec{IPAddressPoolRef: corev1alpha1.LocalObjectReference{Name: loopbackPool.Name}},
					Underlay: evpnv1alpha1.FabricUnderlaySpec{
						Protocol:          evpnv1alpha1.UnderlayProtocolOSPF,
						InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "fabric"}},
						Addressing:        evpnv1alpha1.FabricUnderlayAddressingSpec{Unnumbered: true},
					},
					Overlay: evpnv1alpha1.FabricOverlaySpec{
						Protocol: evpnv1alpha1.OverlayProtocolIBGP,
						IBGP: &evpnv1alpha1.FabricIBGPSpec{
							ASNumber:     intstr.FromInt(65000),
							RRPlaneLabel: planeLabel,
							RouteReflectors: []evpnv1alpha1.RouteReflectorGroup{
								{
									Name:                 "ga",
									DeviceSelector:       metav1.LabelSelector{MatchLabels: map[string]string{"plane-fabric": "yes", "group": "ga", "role": "spine"}},
									ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"plane-fabric": "yes", "group": "ga", "role": "leaf"}},
								},
								{
									Name:                 "gb",
									DeviceSelector:       metav1.LabelSelector{MatchLabels: map[string]string{"plane-fabric": "yes", "group": "gb", "role": "spine"}},
									ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"plane-fabric": "yes", "group": "gb", "role": "leaf"}},
								},
							},
						},
						RouteTargetAllocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
							Strategy: evpnv1alpha1.RouteTargetAllocationStrategyASNDerived,
						},
					},
					BUM: evpnv1alpha1.FabricBUMSpec{
						Type:                  evpnv1alpha1.BUMTypeMulticast,
						DefaultMulticastGroup: &defaultMulticastGroup,
						PIM: &evpnv1alpha1.FabricPIMSpec{
							AnycastRendezvousPoints: []evpnv1alpha1.AnycastRendezvousPoint{{
								Name:                 "spine-rp",
								MulticastGroups:      []corev1alpha1.IPPrefix{defaultMulticastGroup},
								DeviceSelector:       metav1.LabelSelector{MatchLabels: map[string]string{"plane-fabric": "yes", "role": "spine"}},
								ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"plane-fabric": "yes", "role": "leaf"}},
							}},
						},
					},
					VTEP:    evpnv1alpha1.FabricVTEPSpec{DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"plane-fabric": "yes", "role": "leaf"}}},
					VNIPool: corev1alpha1.TypedLocalObjectReference{APIVersion: poolv1alpha1.GroupVersion.String(), Kind: "IndexPool", Name: indexPool.Name},
				},
			}
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, fabric))).To(Succeed())
				Expect(k8sClient.DeleteAllOf(ctx, &poolv1alpha1.Claim{}, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
				Eventually(func(g Gomega) {
					list := &poolv1alpha1.ClaimList{}
					g.Expect(k8sClient.List(ctx, list, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
					g.Expect(list.Items).To(BeEmpty())
				}).Should(Succeed())
			})
			return fabric
		}

		BeforeEach(func() {
			addrSeq = 0
			loopbackPool = &poolv1alpha1.IPAddressPool{
				GenerateName: "plane-loopback-pool-",
				Namespace:    metav1.NamespaceDefault,
				Spec:         poolv1alpha1.IPAddressPoolSpec{Prefixes: []corev1alpha1.IPPrefix{corev1alpha1.MustParsePrefix("10.9.0.0/24")}},
			}
			Expect(k8sClient.Create(ctx, loopbackPool)).To(Succeed())
			DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, loopbackPool))).To(Succeed()) })

			indexPool = &poolv1alpha1.IndexPool{
				GenerateName: "plane-index-pool-",
				Namespace:    metav1.NamespaceDefault,
				Spec:         poolv1alpha1.IndexPoolSpec{Ranges: []corev1alpha1.IndexRange{{Start: 64512, End: 65534}}},
			}
			Expect(k8sClient.Create(ctx, indexPool)).To(Succeed())
			DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, indexPool))).To(Succeed()) })
		})

		It("Should fully mesh route reflectors that share an rr-plane label", func() {
			By("Creating two RR groups of two spines each, labelled by plane")
			spineA1 := mkDevice(map[string]string{"plane-fabric": "yes", "group": "ga", "role": "spine", planeLabel: "a"})
			spineA2 := mkDevice(map[string]string{"plane-fabric": "yes", "group": "gb", "role": "spine", planeLabel: "a"})
			spineB1 := mkDevice(map[string]string{"plane-fabric": "yes", "group": "ga", "role": "spine", planeLabel: "b"})
			spineB2 := mkDevice(map[string]string{"plane-fabric": "yes", "group": "gb", "role": "spine", planeLabel: "b"})
			_ = mkDevice(map[string]string{"plane-fabric": "yes", "group": "ga", "role": "leaf"})
			_ = mkDevice(map[string]string{"plane-fabric": "yes", "group": "gb", "role": "leaf"})

			fabric := mkFabric()

			expectPeer := func(local, remote *corev1alpha1.Device) {
				Eventually(func(g Gomega) {
					peer := &corev1alpha1.BGPPeer{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + local.Name + "-" + remote.Name, Namespace: metav1.NamespaceDefault}, peer)).To(Succeed())
					g.Expect(peer.Spec.DeviceRef.Name).To(Equal(local.Name))
					g.Expect(peer.Spec.AddressFamilies).NotTo(BeNil())
					g.Expect(peer.Spec.AddressFamilies.L2vpnEvpn).NotTo(BeNil())
					g.Expect(peer.Spec.AddressFamilies.L2vpnEvpn.RouteReflectorClient).To(BeFalse())
				}).Should(Succeed())
			}
			expectNoPeer := func(local, remote *corev1alpha1.Device) {
				Consistently(func(g Gomega) {
					peer := &corev1alpha1.BGPPeer{}
					err := k8sClient.Get(ctx, client.ObjectKey{Name: fabric.Name + "-" + local.Name + "-" + remote.Name, Namespace: metav1.NamespaceDefault}, peer)
					g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
				}, "1s").Should(Succeed())
			}

			By("Verifying plane-a RRs are meshed in both directions with rrClient=false")
			expectPeer(spineA1, spineA2)
			expectPeer(spineA2, spineA1)

			By("Verifying plane-b RRs are meshed in both directions with rrClient=false")
			expectPeer(spineB1, spineB2)
			expectPeer(spineB2, spineB1)

			By("Verifying no cross-plane RR peers exist")
			expectNoPeer(spineA1, spineB1)
			expectNoPeer(spineA1, spineB2)
			expectNoPeer(spineA2, spineB1)
			expectNoPeer(spineB1, spineA1)
		})

		It("Should set Ready=False with MissingRRPlaneLabel when a route reflector lacks the plane label", func() {
			By("Creating RR spines where one lacks the plane label")
			_ = mkDevice(map[string]string{"plane-fabric": "yes", "group": "ga", "role": "spine", planeLabel: "a"})
			missing := mkDevice(map[string]string{"plane-fabric": "yes", "group": "gb", "role": "spine"})
			_ = mkDevice(map[string]string{"plane-fabric": "yes", "group": "ga", "role": "leaf"})
			_ = mkDevice(map[string]string{"plane-fabric": "yes", "group": "gb", "role": "leaf"})

			fabric := mkFabric()

			By("Verifying the Fabric reports Ready=False")
			// RecomputeReady sets Ready=False when a phase returns a terminal error.
			// The MissingRRPlaneLabelReason and offending device name are carried in the
			// recorded Event, not in the Ready condition message.
			Eventually(func(g Gomega) {
				f := &evpnv1alpha1.Fabric{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(fabric), f)).To(Succeed())
				cond := meta.FindStatusCondition(f.Status.Conditions, corev1alpha1.ReadyCondition)
				g.Expect(cond).NotTo(BeNil())
				g.Expect(cond.Status).NotTo(Equal(metav1.ConditionTrue))
			}).Should(Succeed())

			By("Verifying no plane peer is created for the unlabelled route reflector")
			Consistently(func(g Gomega) {
				list := &corev1alpha1.BGPPeerList{}
				g.Expect(k8sClient.List(ctx, list, client.InNamespace(metav1.NamespaceDefault),
					client.MatchingLabels{evpnv1alpha1.FabricLabel: fabric.Name})).To(Succeed())
				for _, p := range list.Items {
					g.Expect(p.Spec.DeviceRef.Name).NotTo(Equal(missing.Name),
						"no peer should originate from the unlabelled route reflector")
				}
			}, "1s").Should(Succeed())
		})
	})
})
