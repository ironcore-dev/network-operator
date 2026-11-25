// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package overlay

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	corev1alpha1 "github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	overlayv1alpha1 "github.com/ironcore-dev/network-operator/api/overlay/v1alpha1"
	poolv1alpha1 "github.com/ironcore-dev/network-operator/api/pool/v1alpha1"
)

var _ = Describe("ExternalPeering Controller", func() {
	Context("When reconciling a resource", func() {
		var (
			loopbackPool *poolv1alpha1.IPAddressPool
			device       *corev1alpha1.Device
			rd           *overlayv1alpha1.RoutingDomain
			vrf          *corev1alpha1.VRF
			defaultBGP   *corev1alpha1.BGP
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

			By("Creating a Device matching the peering selector")
			device = &corev1alpha1.Device{
				GenerateName: "leaf-",
				Namespace:    metav1.NamespaceDefault,
				Labels:       map[string]string{"role": "border-leaf"},
				Spec:         corev1alpha1.DeviceSpec{Provider: "test-provider", Endpoint: corev1alpha1.Endpoint{Address: "192.168.1.1:9339"}},
			}
			Expect(k8sClient.Create(ctx, device)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, device))).To(Succeed())
			})

			By("Creating a RoutingDomain")
			rd = &overlayv1alpha1.RoutingDomain{
				GenerateName: "rd-",
				Namespace:    metav1.NamespaceDefault,
				Spec:         overlayv1alpha1.RoutingDomainSpec{Name: "CUSTOMER-A"},
			}
			Expect(k8sClient.Create(ctx, rd)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, rd))).To(Succeed())
			})

			By("Creating a VRF on the Device controlled by the RoutingDomain")
			// Stands in for the VRF created by the evpn RoutingDomain reconciler, which is not registered in this suite.
			vrf = &corev1alpha1.VRF{
				GenerateName: "vrf-",
				Namespace:    metav1.NamespaceDefault,
				Spec: corev1alpha1.VRFSpec{
					DeviceRef: corev1alpha1.LocalObjectReference{Name: device.Name},
					Name:      "CUSTOMER-A",
				},
			}
			Expect(controllerutil.SetControllerReference(rd, vrf, k8sManager.GetScheme())).To(Succeed())
			Expect(k8sClient.Create(ctx, vrf)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, vrf))).To(Succeed())
			})

			By("Creating a BGP instance in the default VRF of the Device")
			defaultBGP = &corev1alpha1.BGP{
				GenerateName: "bgp-default-",
				Namespace:    metav1.NamespaceDefault,
				Spec: corev1alpha1.BGPSpec{
					DeviceRef:  corev1alpha1.LocalObjectReference{Name: device.Name},
					ASNumber:   intstr.FromInt(65000),
					AdminState: corev1alpha1.AdminStateUp,
					RouterID:   "10.0.0.1",
				},
			}
			Expect(k8sClient.Create(ctx, defaultBGP)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, defaultBGP))).To(Succeed())
			})
		})

		It("Should create the loopback Claim, Interface, BGP instance, and BGPPeer for the selected Device", func() {
			By("Creating the ExternalPeering")
			peering := &overlayv1alpha1.ExternalPeering{
				GenerateName: "ext-peer-",
				Namespace:    metav1.NamespaceDefault,
				Spec: overlayv1alpha1.ExternalPeeringSpec{
					DeviceSelector:   metav1.LabelSelector{MatchLabels: map[string]string{"role": "border-leaf"}},
					RoutingDomainRef: corev1alpha1.LocalObjectReference{Name: rd.Name},
					Peering: overlayv1alpha1.Peering{
						SourceAddress: overlayv1alpha1.SourceAddress{
							Type:             overlayv1alpha1.SourceAddressTypeLoopback,
							Name:             "Loopback10",
							IPAddressPoolRef: corev1alpha1.LocalObjectReference{Name: loopbackPool.Name},
						},
						LocalASNumber:  intstr.FromInt(65100),
						RemoteASNumber: intstr.FromInt(65200),
						ListenRange:    corev1alpha1.MustParsePrefix("10.69.69.69/32"),
					},
				},
			}
			Expect(k8sClient.Create(ctx, peering)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, peering))).To(Succeed())
				Eventually(func(g Gomega) {
					err := k8sClient.Get(ctx, client.ObjectKeyFromObject(peering), &overlayv1alpha1.ExternalPeering{})
					g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
				}).Should(Succeed())
			})

			claimKey := client.ObjectKey{Name: "external-peering-" + hash(string(device.UID), "Loopback10") + "-lo", Namespace: metav1.NamespaceDefault}
			intfKey := client.ObjectKey{Name: "external-peering-" + hash(string(device.UID), "Loopback10") + "-lo", Namespace: metav1.NamespaceDefault}
			bgpKey := client.ObjectKey{Name: "external-peering-" + hash(string(device.UID), string(vrf.UID)) + "-bgp", Namespace: metav1.NamespaceDefault}
			peerKey := client.ObjectKey{Name: "external-peering-" + hash(string(peering.UID), string(device.UID)) + "-peer", Namespace: metav1.NamespaceDefault}

			By("Verifying the controller adds a finalizer")
			Eventually(func(g Gomega) {
				resource := &overlayv1alpha1.ExternalPeering{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(peering), resource)).To(Succeed())
				g.Expect(controllerutil.ContainsFinalizer(resource, overlayv1alpha1.FinalizerName)).To(BeTrue())
			}).Should(Succeed())

			By("Verifying the loopback Claim references the IPAddressPool and is allocated")
			claim := &poolv1alpha1.Claim{}
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, claimKey, claim)).To(Succeed())
				g.Expect(claim.Spec.PoolRef.Kind).To(Equal("IPAddressPool"))
				g.Expect(claim.Spec.PoolRef.Name).To(Equal(loopbackPool.Name))
				g.Expect(claim.Status.Value).NotTo(BeEmpty())
				g.Expect(claim.OwnerReferences).To(ContainElement(SatisfyAll(
					HaveField("Kind", "ExternalPeering"),
					HaveField("Name", peering.Name),
					HaveField("Controller", BeNil()),
				)))
			}).Should(Succeed())

			By("Verifying the loopback Interface uses the allocated address in the RoutingDomain VRF")
			Eventually(func(g Gomega) {
				intf := &corev1alpha1.Interface{}
				g.Expect(k8sClient.Get(ctx, intfKey, intf)).To(Succeed())
				g.Expect(intf.Spec.DeviceRef.Name).To(Equal(device.Name))
				g.Expect(intf.Spec.VrfRef).To(Equal(&corev1alpha1.LocalObjectReference{Name: vrf.Name}))
				g.Expect(intf.Spec.Name).To(Equal("Loopback10"))
				g.Expect(intf.Spec.Type).To(Equal(corev1alpha1.InterfaceTypeLoopback))
				g.Expect(intf.Spec.AdminState).To(Equal(corev1alpha1.AdminStateUp))
				g.Expect(intf.Spec.Description).To(Equal("External Peering Source"))
				g.Expect(intf.Spec.IPv4).NotTo(BeNil())
				g.Expect(intf.Spec.IPv4.Addresses).To(Equal([]corev1alpha1.IPPrefix{corev1alpha1.MustParsePrefix(claim.Status.Value + "/32")}))
				g.Expect(intf.OwnerReferences).To(ContainElement(SatisfyAll(
					HaveField("Kind", "ExternalPeering"),
					HaveField("Name", peering.Name),
					HaveField("Controller", BeNil()),
				)))
			}).Should(Succeed())

			By("Verifying the BGP instance is created in the RoutingDomain VRF")
			Eventually(func(g Gomega) {
				bgp := &corev1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, bgpKey, bgp)).To(Succeed())
				g.Expect(bgp.Spec.DeviceRef.Name).To(Equal(device.Name))
				g.Expect(bgp.Spec.VrfRef).To(Equal(&corev1alpha1.LocalObjectReference{Name: vrf.Name}))
				g.Expect(bgp.Spec.ASNumber).To(Equal(intstr.FromInt(65100)))
				g.Expect(bgp.Spec.RouterID).To(Equal(defaultBGP.Spec.RouterID))
				g.Expect(bgp.Spec.AdminState).To(Equal(corev1alpha1.AdminStateUp))
				g.Expect(bgp.OwnerReferences).To(ContainElement(SatisfyAll(
					HaveField("Kind", "ExternalPeering"),
					HaveField("Name", peering.Name),
					HaveField("Controller", BeNil()),
				)))
			}).Should(Succeed())

			By("Verifying the BGPPeer is controlled by the ExternalPeering")
			Eventually(func(g Gomega) {
				peer := &corev1alpha1.BGPPeer{}
				g.Expect(k8sClient.Get(ctx, peerKey, peer)).To(Succeed())
				g.Expect(peer.Spec.DeviceRef.Name).To(Equal(device.Name))
				g.Expect(peer.Spec.BgpRef.Name).To(Equal(bgpKey.Name))
				g.Expect(peer.Spec.Address).To(Equal("10.69.69.69"))
				g.Expect(peer.Spec.ASNumber).To(Equal(intstr.FromInt(65200)))
				g.Expect(peer.Spec.AdminState).To(Equal(corev1alpha1.AdminStateUp))
				g.Expect(peer.Spec.LocalAddress).NotTo(BeNil())
				g.Expect(peer.Spec.LocalAddress.InterfaceRef.Name).To(Equal(intfKey.Name))
				g.Expect(peer.Labels).To(HaveKeyWithValue(overlayv1alpha1.ExternalPeeringLabel, peering.Name))
				g.Expect(peer.OwnerReferences).To(ContainElement(SatisfyAll(
					HaveField("Kind", "ExternalPeering"),
					HaveField("Name", peering.Name),
					HaveField("Controller", HaveValue(BeTrue())),
				)))
			}).Should(Succeed())

			By("Deleting the ExternalPeering")
			Expect(k8sClient.Delete(ctx, peering)).To(Succeed())

			By("Verifying the BGPPeer, BGP instance, loopback Interface, and Claim are removed")
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(peering), &overlayv1alpha1.ExternalPeering{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, peerKey, &corev1alpha1.BGPPeer{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, bgpKey, &corev1alpha1.BGP{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, intfKey, &corev1alpha1.Interface{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, claimKey, &poolv1alpha1.Claim{}))).To(BeTrue())
			}).Should(Succeed())
		})

		It("Should share the Claim, Interface, and BGP instance until the last ExternalPeering is deleted", func() {
			spec := overlayv1alpha1.ExternalPeeringSpec{
				DeviceSelector:   metav1.LabelSelector{MatchLabels: map[string]string{"role": "border-leaf"}},
				RoutingDomainRef: corev1alpha1.LocalObjectReference{Name: rd.Name},
				Peering: overlayv1alpha1.Peering{
					SourceAddress: overlayv1alpha1.SourceAddress{
						Type:             overlayv1alpha1.SourceAddressTypeLoopback,
						Name:             "lo10",
						IPAddressPoolRef: corev1alpha1.LocalObjectReference{Name: loopbackPool.Name},
					},
					LocalASNumber:  intstr.FromInt(65100),
					RemoteASNumber: intstr.FromInt(65200),
					ListenRange:    corev1alpha1.MustParsePrefix("10.69.69.69/32"),
				},
			}

			By("Creating two ExternalPeerings with the same source address and local ASN")
			first := &overlayv1alpha1.ExternalPeering{
				GenerateName: "ext-peer-",
				Namespace:    metav1.NamespaceDefault,
				Spec:         *spec.DeepCopy(),
			}
			Expect(k8sClient.Create(ctx, first)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, first))).To(Succeed())
				Eventually(func(g Gomega) {
					err := k8sClient.Get(ctx, client.ObjectKeyFromObject(first), &overlayv1alpha1.ExternalPeering{})
					g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
				}).Should(Succeed())
			})

			second := &overlayv1alpha1.ExternalPeering{
				GenerateName: "ext-peer-",
				Namespace:    metav1.NamespaceDefault,
				Spec:         *spec.DeepCopy(),
			}
			second.Spec.Peering.RemoteASNumber = intstr.FromInt(65300)
			second.Spec.Peering.ListenRange = corev1alpha1.MustParsePrefix("10.69.69.70/32")
			Expect(k8sClient.Create(ctx, second)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, second))).To(Succeed())
				Eventually(func(g Gomega) {
					err := k8sClient.Get(ctx, client.ObjectKeyFromObject(second), &overlayv1alpha1.ExternalPeering{})
					g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
				}).Should(Succeed())
			})

			claimKey := client.ObjectKey{Name: "external-peering-" + hash(string(device.UID), "lo10") + "-lo", Namespace: metav1.NamespaceDefault}
			intfKey := client.ObjectKey{Name: "external-peering-" + hash(string(device.UID), "lo10") + "-lo", Namespace: metav1.NamespaceDefault}
			bgpKey := client.ObjectKey{Name: "external-peering-" + hash(string(device.UID), string(vrf.UID)) + "-bgp", Namespace: metav1.NamespaceDefault}

			By("Verifying both ExternalPeerings own the shared resources")
			Eventually(func(g Gomega) {
				claim := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, claimKey, claim)).To(Succeed())
				g.Expect(claim.OwnerReferences).To(ContainElements(HaveField("UID", first.UID), HaveField("UID", second.UID)))
				intf := &corev1alpha1.Interface{}
				g.Expect(k8sClient.Get(ctx, intfKey, intf)).To(Succeed())
				g.Expect(intf.OwnerReferences).To(ContainElements(HaveField("UID", first.UID), HaveField("UID", second.UID)))
				bgp := &corev1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, bgpKey, bgp)).To(Succeed())
				g.Expect(bgp.OwnerReferences).To(ContainElements(HaveField("UID", first.UID), HaveField("UID", second.UID)))
			}).Should(Succeed())

			By("Verifying each ExternalPeering has its own BGPPeer on the shared BGP instance and loopback")
			for _, peering := range []*overlayv1alpha1.ExternalPeering{first, second} {
				Eventually(func(g Gomega) {
					peer := &corev1alpha1.BGPPeer{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: "external-peering-" + hash(string(peering.UID), string(device.UID)) + "-peer", Namespace: metav1.NamespaceDefault}, peer)).To(Succeed())
					g.Expect(peer.Spec.BgpRef.Name).To(Equal(bgpKey.Name))
					g.Expect(peer.Spec.LocalAddress.InterfaceRef.Name).To(Equal(intfKey.Name))
					g.Expect(peer.Spec.Address).To(Equal(peering.Spec.Peering.ListenRange.Addr().String()))
					g.Expect(peer.Spec.ASNumber).To(Equal(peering.Spec.Peering.RemoteASNumber))
				}).Should(Succeed())
			}

			By("Deleting the first ExternalPeering")
			Expect(k8sClient.Delete(ctx, first)).To(Succeed())

			By("Verifying the shared resources are retained and only owned by the second ExternalPeering")
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(first), &overlayv1alpha1.ExternalPeering{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Name: "external-peering-" + hash(string(first.UID), string(device.UID)) + "-peer", Namespace: metav1.NamespaceDefault}, &corev1alpha1.BGPPeer{}))).To(BeTrue())
				claim := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, claimKey, claim)).To(Succeed())
				g.Expect(claim.DeletionTimestamp.IsZero()).To(BeTrue())
				g.Expect(claim.OwnerReferences).NotTo(ContainElement(HaveField("UID", first.UID)))
				g.Expect(claim.OwnerReferences).To(ContainElement(HaveField("UID", second.UID)))
				intf := &corev1alpha1.Interface{}
				g.Expect(k8sClient.Get(ctx, intfKey, intf)).To(Succeed())
				g.Expect(intf.DeletionTimestamp.IsZero()).To(BeTrue())
				g.Expect(intf.OwnerReferences).NotTo(ContainElement(HaveField("UID", first.UID)))
				g.Expect(intf.OwnerReferences).To(ContainElement(HaveField("UID", second.UID)))
				bgp := &corev1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, bgpKey, bgp)).To(Succeed())
				g.Expect(bgp.DeletionTimestamp.IsZero()).To(BeTrue())
				g.Expect(bgp.OwnerReferences).NotTo(ContainElement(HaveField("UID", first.UID)))
				g.Expect(bgp.OwnerReferences).To(ContainElement(HaveField("UID", second.UID)))
			}).Should(Succeed())

			By("Deleting the second ExternalPeering")
			Expect(k8sClient.Delete(ctx, second)).To(Succeed())

			By("Verifying the shared resources are removed with the last ExternalPeering")
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(second), &overlayv1alpha1.ExternalPeering{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, bgpKey, &corev1alpha1.BGP{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, intfKey, &corev1alpha1.Interface{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, claimKey, &poolv1alpha1.Claim{}))).To(BeTrue())
			}).Should(Succeed())
		})

		It("Should not share the BGP instance with an ExternalPeering requesting a different local ASN", func() {
			spec := overlayv1alpha1.ExternalPeeringSpec{
				DeviceSelector:   metav1.LabelSelector{MatchLabels: map[string]string{"role": "border-leaf"}},
				RoutingDomainRef: corev1alpha1.LocalObjectReference{Name: rd.Name},
				Peering: overlayv1alpha1.Peering{
					SourceAddress: overlayv1alpha1.SourceAddress{
						Type:             overlayv1alpha1.SourceAddressTypeLoopback,
						Name:             "lo10",
						IPAddressPoolRef: corev1alpha1.LocalObjectReference{Name: loopbackPool.Name},
					},
					LocalASNumber:  intstr.FromInt(65100),
					RemoteASNumber: intstr.FromInt(65200),
					ListenRange:    corev1alpha1.MustParsePrefix("10.69.69.69/32"),
				},
			}

			By("Creating an ExternalPeering and waiting for its BGP instance")
			first := &overlayv1alpha1.ExternalPeering{
				GenerateName: "ext-peer-",
				Namespace:    metav1.NamespaceDefault,
				Spec:         *spec.DeepCopy(),
			}
			Expect(k8sClient.Create(ctx, first)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, first))).To(Succeed())
				Eventually(func(g Gomega) {
					err := k8sClient.Get(ctx, client.ObjectKeyFromObject(first), &overlayv1alpha1.ExternalPeering{})
					g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
				}).Should(Succeed())
			})

			bgpKey := client.ObjectKey{Name: "external-peering-" + hash(string(device.UID), string(vrf.UID)) + "-bgp", Namespace: metav1.NamespaceDefault}
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, bgpKey, &corev1alpha1.BGP{})).To(Succeed())
			}).Should(Succeed())

			By("Creating a second Device with its own VRF and default BGP instance")
			edge := &corev1alpha1.Device{
				GenerateName: "edge-",
				Namespace:    metav1.NamespaceDefault,
				Labels:       map[string]string{"role": "edge"},
				Spec:         corev1alpha1.DeviceSpec{Provider: "test-provider", Endpoint: corev1alpha1.Endpoint{Address: "192.168.1.2:9339"}},
			}
			Expect(k8sClient.Create(ctx, edge)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, edge))).To(Succeed())
			})
			// Stands in for the VRF created by the evpn RoutingDomain reconciler, which is not registered in this suite.
			edgeVRF := &corev1alpha1.VRF{
				GenerateName: "vrf-",
				Namespace:    metav1.NamespaceDefault,
				Spec: corev1alpha1.VRFSpec{
					DeviceRef: corev1alpha1.LocalObjectReference{Name: edge.Name},
					Name:      "CUSTOMER-A",
				},
			}
			Expect(controllerutil.SetControllerReference(rd, edgeVRF, k8sManager.GetScheme())).To(Succeed())
			Expect(k8sClient.Create(ctx, edgeVRF)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, edgeVRF))).To(Succeed())
			})
			edgeBGP := &corev1alpha1.BGP{
				GenerateName: "bgp-default-",
				Namespace:    metav1.NamespaceDefault,
				Spec: corev1alpha1.BGPSpec{
					DeviceRef:  corev1alpha1.LocalObjectReference{Name: edge.Name},
					ASNumber:   intstr.FromInt(65000),
					AdminState: corev1alpha1.AdminStateUp,
					RouterID:   "10.0.0.2",
				},
			}
			Expect(k8sClient.Create(ctx, edgeBGP)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, edgeBGP))).To(Succeed())
			})

			By("Creating a second ExternalPeering selecting both Devices with a different local ASN")
			second := &overlayv1alpha1.ExternalPeering{
				GenerateName: "ext-peer-",
				Namespace:    metav1.NamespaceDefault,
				Spec:         *spec.DeepCopy(),
			}
			second.Spec.DeviceSelector = metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{
				Key:      "role",
				Operator: metav1.LabelSelectorOpIn,
				Values:   []string{"border-leaf", "edge"},
			}}}
			second.Spec.Peering.LocalASNumber = intstr.FromInt(65400)
			second.Spec.Peering.ListenRange = corev1alpha1.MustParsePrefix("10.69.69.70/32")
			Expect(k8sClient.Create(ctx, second)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, second))).To(Succeed())
				Eventually(func(g Gomega) {
					err := k8sClient.Get(ctx, client.ObjectKeyFromObject(second), &overlayv1alpha1.ExternalPeering{})
					g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
				}).Should(Succeed())
			})

			By("Verifying the conflict on the first Device does not block the second Device")
			Eventually(func(g Gomega) {
				peer := &corev1alpha1.BGPPeer{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: "external-peering-" + hash(string(second.UID), string(edge.UID)) + "-peer", Namespace: metav1.NamespaceDefault}, peer)).To(Succeed())
				g.Expect(peer.Spec.BgpRef.Name).To(Equal("external-peering-" + hash(string(edge.UID), string(edgeVRF.UID)) + "-bgp"))
			}).Should(Succeed())

			By("Verifying the second ExternalPeering is not Ready")
			Eventually(func(g Gomega) {
				resource := &overlayv1alpha1.ExternalPeering{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(second), resource)).To(Succeed())
				cond := meta.FindStatusCondition(resource.Status.Conditions, corev1alpha1.ReadyCondition)
				g.Expect(cond).NotTo(BeNil())
				g.Expect(cond.Status).NotTo(Equal(metav1.ConditionTrue))
			}).Should(Succeed())

			By("Verifying the BGP instance keeps the first local ASN and no BGPPeer is created for the second ExternalPeering")
			Consistently(func(g Gomega) {
				bgp := &corev1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, bgpKey, bgp)).To(Succeed())
				g.Expect(bgp.Spec.ASNumber).To(Equal(intstr.FromInt(65100)))
				g.Expect(bgp.OwnerReferences).NotTo(ContainElement(HaveField("UID", second.UID)))
				err := k8sClient.Get(ctx, client.ObjectKey{Name: "external-peering-" + hash(string(second.UID), string(device.UID)) + "-peer", Namespace: metav1.NamespaceDefault}, &corev1alpha1.BGPPeer{})
				g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
			}, "2s").Should(Succeed())
		})

		It("Should release the resources of a Device that is no longer selected", func() {
			By("Creating the ExternalPeering")
			peering := &overlayv1alpha1.ExternalPeering{
				GenerateName: "ext-peer-",
				Namespace:    metav1.NamespaceDefault,
				Spec: overlayv1alpha1.ExternalPeeringSpec{
					DeviceSelector:   metav1.LabelSelector{MatchLabels: map[string]string{"role": "border-leaf"}},
					RoutingDomainRef: corev1alpha1.LocalObjectReference{Name: rd.Name},
					Peering: overlayv1alpha1.Peering{
						SourceAddress: overlayv1alpha1.SourceAddress{
							Type:             overlayv1alpha1.SourceAddressTypeLoopback,
							Name:             "lo10",
							IPAddressPoolRef: corev1alpha1.LocalObjectReference{Name: loopbackPool.Name},
						},
						LocalASNumber:  intstr.FromInt(65100),
						RemoteASNumber: intstr.FromInt(65200),
						ListenRange:    corev1alpha1.MustParsePrefix("10.69.69.69/32"),
					},
				},
			}
			Expect(k8sClient.Create(ctx, peering)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, peering))).To(Succeed())
				Eventually(func(g Gomega) {
					err := k8sClient.Get(ctx, client.ObjectKeyFromObject(peering), &overlayv1alpha1.ExternalPeering{})
					g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
				}).Should(Succeed())
			})

			loopbackKey := client.ObjectKey{Name: "external-peering-" + hash(string(device.UID), "lo10") + "-lo", Namespace: metav1.NamespaceDefault}
			bgpKey := client.ObjectKey{Name: "external-peering-" + hash(string(device.UID), string(vrf.UID)) + "-bgp", Namespace: metav1.NamespaceDefault}
			peerKey := client.ObjectKey{Name: "external-peering-" + hash(string(peering.UID), string(device.UID)) + "-peer", Namespace: metav1.NamespaceDefault}

			By("Waiting for the BGPPeer to be created")
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, peerKey, &corev1alpha1.BGPPeer{})).To(Succeed())
			}).Should(Succeed())

			By("Removing the Device from the peering selector")
			Eventually(func(g Gomega) {
				d := &corev1alpha1.Device{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(device), d)).To(Succeed())
				d.Labels["role"] = "leaf"
				g.Expect(k8sClient.Update(ctx, d)).To(Succeed())
			}).Should(Succeed())

			By("Verifying the BGPPeer, BGP instance, loopback Interface, and Claim are removed")
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, peerKey, &corev1alpha1.BGPPeer{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, bgpKey, &corev1alpha1.BGP{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, loopbackKey, &corev1alpha1.Interface{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, loopbackKey, &poolv1alpha1.Claim{}))).To(BeTrue())
			}).Should(Succeed())
		})

		It("Should release the resources when the RoutingDomain is deleted", func() {
			By("Creating the ExternalPeering")
			peering := &overlayv1alpha1.ExternalPeering{
				GenerateName: "ext-peer-",
				Namespace:    metav1.NamespaceDefault,
				Spec: overlayv1alpha1.ExternalPeeringSpec{
					DeviceSelector:   metav1.LabelSelector{MatchLabels: map[string]string{"role": "border-leaf"}},
					RoutingDomainRef: corev1alpha1.LocalObjectReference{Name: rd.Name},
					Peering: overlayv1alpha1.Peering{
						SourceAddress: overlayv1alpha1.SourceAddress{
							Type:             overlayv1alpha1.SourceAddressTypeLoopback,
							Name:             "lo10",
							IPAddressPoolRef: corev1alpha1.LocalObjectReference{Name: loopbackPool.Name},
						},
						LocalASNumber:  intstr.FromInt(65100),
						RemoteASNumber: intstr.FromInt(65200),
						ListenRange:    corev1alpha1.MustParsePrefix("10.69.69.69/32"),
					},
				},
			}
			Expect(k8sClient.Create(ctx, peering)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, peering))).To(Succeed())
				Eventually(func(g Gomega) {
					err := k8sClient.Get(ctx, client.ObjectKeyFromObject(peering), &overlayv1alpha1.ExternalPeering{})
					g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
				}).Should(Succeed())
			})

			loopbackKey := client.ObjectKey{Name: "external-peering-" + hash(string(device.UID), "lo10") + "-lo", Namespace: metav1.NamespaceDefault}
			bgpKey := client.ObjectKey{Name: "external-peering-" + hash(string(device.UID), string(vrf.UID)) + "-bgp", Namespace: metav1.NamespaceDefault}
			peerKey := client.ObjectKey{Name: "external-peering-" + hash(string(peering.UID), string(device.UID)) + "-peer", Namespace: metav1.NamespaceDefault}

			By("Waiting for the BGPPeer to be created")
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, peerKey, &corev1alpha1.BGPPeer{})).To(Succeed())
			}).Should(Succeed())

			By("Deleting the RoutingDomain")
			Expect(k8sClient.Delete(ctx, rd)).To(Succeed())

			By("Verifying the BGPPeer, BGP instance, loopback Interface, and Claim are removed")
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, peerKey, &corev1alpha1.BGPPeer{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, bgpKey, &corev1alpha1.BGP{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, loopbackKey, &corev1alpha1.Interface{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, loopbackKey, &poolv1alpha1.Claim{}))).To(BeTrue())
			}).Should(Succeed())

			By("Verifying the ExternalPeering waits for the RoutingDomain")
			Eventually(func(g Gomega) {
				resource := &overlayv1alpha1.ExternalPeering{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(peering), resource)).To(Succeed())
				cond := meta.FindStatusCondition(resource.Status.Conditions, corev1alpha1.ReadyCondition)
				g.Expect(cond).NotTo(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionFalse))
				g.Expect(cond.Reason).To(Equal(corev1alpha1.WaitingForDependenciesReason))
			}).Should(Succeed())
		})

		It("Should wait for the default BGP instance of the Device before creating the BGPPeer", func() {
			By("Deleting the default BGP instance of the Device")
			Expect(k8sClient.Delete(ctx, defaultBGP)).To(Succeed())
			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, client.ObjectKeyFromObject(defaultBGP), &corev1alpha1.BGP{})
				g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
			}).Should(Succeed())

			By("Creating the ExternalPeering")
			peering := &overlayv1alpha1.ExternalPeering{
				GenerateName: "ext-peer-",
				Namespace:    metav1.NamespaceDefault,
				Spec: overlayv1alpha1.ExternalPeeringSpec{
					DeviceSelector:   metav1.LabelSelector{MatchLabels: map[string]string{"role": "border-leaf"}},
					RoutingDomainRef: corev1alpha1.LocalObjectReference{Name: rd.Name},
					Peering: overlayv1alpha1.Peering{
						SourceAddress: overlayv1alpha1.SourceAddress{
							Type:             overlayv1alpha1.SourceAddressTypeLoopback,
							Name:             "lo10",
							IPAddressPoolRef: corev1alpha1.LocalObjectReference{Name: loopbackPool.Name},
						},
						LocalASNumber:  intstr.FromInt(65100),
						RemoteASNumber: intstr.FromInt(65200),
						ListenRange:    corev1alpha1.MustParsePrefix("10.69.69.69/32"),
					},
				},
			}
			Expect(k8sClient.Create(ctx, peering)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, peering))).To(Succeed())
				Eventually(func(g Gomega) {
					err := k8sClient.Get(ctx, client.ObjectKeyFromObject(peering), &overlayv1alpha1.ExternalPeering{})
					g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
				}).Should(Succeed())
			})

			peerKey := client.ObjectKey{Name: "external-peering-" + hash(string(peering.UID), string(device.UID)) + "-peer", Namespace: metav1.NamespaceDefault}

			By("Verifying the ExternalPeering waits for the default BGP instance")
			Eventually(func(g Gomega) {
				resource := &overlayv1alpha1.ExternalPeering{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(peering), resource)).To(Succeed())
				cond := meta.FindStatusCondition(resource.Status.Conditions, corev1alpha1.ReadyCondition)
				g.Expect(cond).NotTo(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionFalse))
				g.Expect(cond.Reason).To(Equal(corev1alpha1.WaitingForDependenciesReason))
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, peerKey, &corev1alpha1.BGPPeer{}))).To(BeTrue())
			}).Should(Succeed())

			By("Creating the default BGP instance of the Device")
			bgp := &corev1alpha1.BGP{
				GenerateName: "bgp-default-",
				Namespace:    metav1.NamespaceDefault,
				Spec: corev1alpha1.BGPSpec{
					DeviceRef:  corev1alpha1.LocalObjectReference{Name: device.Name},
					ASNumber:   intstr.FromInt(65000),
					AdminState: corev1alpha1.AdminStateUp,
					RouterID:   "10.0.0.2",
				},
			}
			Expect(k8sClient.Create(ctx, bgp)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, bgp))).To(Succeed())
			})

			By("Verifying the BGPPeer is created and the ExternalPeering becomes Ready")
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, peerKey, &corev1alpha1.BGPPeer{})).To(Succeed())
				resource := &overlayv1alpha1.ExternalPeering{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(peering), resource)).To(Succeed())
				cond := meta.FindStatusCondition(resource.Status.Conditions, corev1alpha1.ReadyCondition)
				g.Expect(cond).NotTo(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionTrue))
			}).Should(Succeed())
		})
	})
})
