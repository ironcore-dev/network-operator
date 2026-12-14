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
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	corev1alpha1 "github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	overlayv1alpha1 "github.com/ironcore-dev/network-operator/api/overlay/v1alpha1"
	poolv1alpha1 "github.com/ironcore-dev/network-operator/api/pool/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/conditions"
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

		It("Should release policy resources renamed by a template change and on deletion", func() {
			policy := func(prefix string) *overlayv1alpha1.BGPPeerAddressFamilies {
				return &overlayv1alpha1.BGPPeerAddressFamilies{Ipv4Unicast: &overlayv1alpha1.BGPPeerAddressFamily{
					InboundRoutingPolicy: &overlayv1alpha1.RoutingPolicy{Template: overlayv1alpha1.RoutingPolicyTemplate{Spec: overlayv1alpha1.RoutingPolicySpec{
						Statements: []overlayv1alpha1.PolicyStatement{{
							Sequence: 1,
							Conditions: &overlayv1alpha1.PolicyConditions{MatchPrefixSet: &overlayv1alpha1.PrefixSetMatchCondition{
								PrefixSet: overlayv1alpha1.PrefixSet{Template: overlayv1alpha1.PrefixSetTemplate{Spec: overlayv1alpha1.PrefixSetSpec{
									Entries: []corev1alpha1.PrefixEntry{{Sequence: 1, Prefix: corev1alpha1.MustParsePrefix(prefix)}},
								}}},
							}},
							Actions: overlayv1alpha1.PolicyActions{RouteDisposition: corev1alpha1.AcceptRoute},
						}},
					}}},
				}}
			}

			By("Creating the ExternalPeering with an inbound RoutingPolicy")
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
						LocalASNumber:   intstr.FromInt(65100),
						RemoteASNumber:  intstr.FromInt(65200),
						ListenRange:     corev1alpha1.MustParsePrefix("10.69.69.69/32"),
						AddressFamilies: policy("10.1.0.0/24"),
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

			// peerRoutingPolicy returns the inbound RoutingPolicy the BGPPeer references.
			peerRoutingPolicy := func(g Gomega) client.ObjectKey {
				peer := &corev1alpha1.BGPPeer{}
				g.Expect(k8sClient.Get(ctx, peerKey, peer)).To(Succeed())
				g.Expect(peer.Spec.AddressFamilies).NotTo(BeNil())
				g.Expect(peer.Spec.AddressFamilies.Ipv4Unicast).NotTo(BeNil())
				g.Expect(peer.Spec.AddressFamilies.Ipv4Unicast.InboundRoutingPolicyRef).NotTo(BeNil())
				return client.ObjectKey{Name: peer.Spec.AddressFamilies.Ipv4Unicast.InboundRoutingPolicyRef.Name, Namespace: metav1.NamespaceDefault}
			}
			// prefixSetOf returns the PrefixSet the RoutingPolicy references.
			prefixSetOf := func(g Gomega, key client.ObjectKey) client.ObjectKey {
				rp := &corev1alpha1.RoutingPolicy{}
				g.Expect(k8sClient.Get(ctx, key, rp)).To(Succeed())
				return client.ObjectKey{Name: rp.Spec.Statements[0].Conditions.MatchPrefixSet.PrefixSetRef.Name, Namespace: metav1.NamespaceDefault}
			}

			By("Waiting for the BGPPeer to reference the materialised RoutingPolicy")
			var oldRP, oldPS client.ObjectKey
			Eventually(func(g Gomega) {
				oldRP = peerRoutingPolicy(g)
				oldPS = prefixSetOf(g, oldRP)
			}).Should(Succeed())

			By("Marking the initial BGPPeer configured")
			Eventually(func(g Gomega) {
				peer := &corev1alpha1.BGPPeer{}
				g.Expect(k8sClient.Get(ctx, peerKey, peer)).To(Succeed())
				conditions.Set(peer, metav1.Condition{Type: corev1alpha1.ConfiguredCondition, Status: metav1.ConditionTrue, Reason: corev1alpha1.ConfiguredReason})
				g.Expect(k8sClient.Status().Update(ctx, peer)).To(Succeed())
			}).Should(Succeed())
			Eventually(func(g Gomega) {
				resource := &overlayv1alpha1.ExternalPeering{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(peering), resource)).To(Succeed())
				g.Expect(conditions.IsReady(resource)).To(BeTrue())
			}).Should(Succeed())

			By("Changing the RoutingPolicy template")
			Eventually(func(g Gomega) {
				current := &overlayv1alpha1.ExternalPeering{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(peering), current)).To(Succeed())
				current.Spec.Peering.AddressFamilies = policy("10.2.0.0/24")
				g.Expect(k8sClient.Update(ctx, current)).To(Succeed())
			}).Should(Succeed())

			By("Verifying the BGPPeer references the renamed RoutingPolicy")
			var newRP, newPS client.ObjectKey
			Eventually(func(g Gomega) {
				newRP = peerRoutingPolicy(g)
				g.Expect(newRP).NotTo(Equal(oldRP))
				newPS = prefixSetOf(g, newRP)
			}).Should(Succeed())

			By("Verifying the ExternalPeering is pending until the updated BGPPeer is configured")
			Eventually(func(g Gomega) {
				resource := &overlayv1alpha1.ExternalPeering{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(peering), resource)).To(Succeed())
				cond := conditions.Get(resource, corev1alpha1.ReadyCondition)
				g.Expect(cond).NotTo(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionFalse))
				g.Expect(cond.Reason).To(Equal(corev1alpha1.WaitingForDependenciesReason))
				g.Expect(cond.ObservedGeneration).To(Equal(resource.Generation))
			}).Should(Succeed())

			By("Simulating a failure to configure the updated BGPPeer")
			Eventually(func(g Gomega) {
				peer := &corev1alpha1.BGPPeer{}
				g.Expect(k8sClient.Get(ctx, peerKey, peer)).To(Succeed())
				conditions.Set(peer, metav1.Condition{Type: corev1alpha1.ConfiguredCondition, Status: metav1.ConditionFalse, Reason: corev1alpha1.ErrorReason})
				g.Expect(k8sClient.Status().Update(ctx, peer)).To(Succeed())
			}).Should(Succeed())

			By("Verifying the peering stays pending and keeps the old policy resources")
			Consistently(func(g Gomega) {
				resource := &overlayv1alpha1.ExternalPeering{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(peering), resource)).To(Succeed())
				g.Expect(conditions.Get(resource, corev1alpha1.ReadyCondition).Status).To(Equal(metav1.ConditionFalse))
				g.Expect(k8sClient.Get(ctx, oldRP, &corev1alpha1.RoutingPolicy{})).To(Succeed())
				g.Expect(k8sClient.Get(ctx, oldPS, &corev1alpha1.PrefixSet{})).To(Succeed())
			}, "1s").Should(Succeed())

			By("Marking the BGPPeer configured, as the core BGPPeer controller does")
			Eventually(func(g Gomega) {
				peer := &corev1alpha1.BGPPeer{}
				g.Expect(k8sClient.Get(ctx, peerKey, peer)).To(Succeed())
				conditions.Set(peer, metav1.Condition{Type: corev1alpha1.ConfiguredCondition, Status: metav1.ConditionTrue, Reason: corev1alpha1.ConfiguredReason})
				g.Expect(k8sClient.Status().Update(ctx, peer)).To(Succeed())
			}).Should(Succeed())

			By("Verifying the old RoutingPolicy and PrefixSet are released")
			Eventually(func(g Gomega) {
				resource := &overlayv1alpha1.ExternalPeering{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(peering), resource)).To(Succeed())
				g.Expect(conditions.IsReady(resource)).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, oldRP, &corev1alpha1.RoutingPolicy{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, oldPS, &corev1alpha1.PrefixSet{}))).To(BeTrue())
				g.Expect(k8sClient.Get(ctx, newRP, &corev1alpha1.RoutingPolicy{})).To(Succeed())
			}).Should(Succeed())

			By("Deleting the ExternalPeering")
			Expect(k8sClient.Delete(ctx, peering)).To(Succeed())

			By("Verifying the policy resources are released")
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(peering), &overlayv1alpha1.ExternalPeering{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, newRP, &corev1alpha1.RoutingPolicy{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, newPS, &corev1alpha1.PrefixSet{}))).To(BeTrue())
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

			By("Marking the created BGPPeer configured")
			Eventually(func(g Gomega) {
				peer := &corev1alpha1.BGPPeer{}
				g.Expect(k8sClient.Get(ctx, peerKey, peer)).To(Succeed())
				conditions.Set(peer, metav1.Condition{Type: corev1alpha1.ConfiguredCondition, Status: metav1.ConditionTrue, Reason: corev1alpha1.ConfiguredReason})
				g.Expect(k8sClient.Status().Update(ctx, peer)).To(Succeed())
			}).Should(Succeed())

			By("Verifying the ExternalPeering becomes Ready")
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

	Context("Materialising routing policy resources", func() {
		var (
			reconciler *ExternalPeeringReconciler
			device     *corev1alpha1.Device
			rd         *overlayv1alpha1.RoutingDomain
			peering    *overlayv1alpha1.ExternalPeering
		)

		newPeering := func() *overlayv1alpha1.ExternalPeering {
			p := &overlayv1alpha1.ExternalPeering{
				GenerateName: "ext-peer-",
				Namespace:    metav1.NamespaceDefault,
				Spec: overlayv1alpha1.ExternalPeeringSpec{
					DeviceSelector:   metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
					RoutingDomainRef: corev1alpha1.LocalObjectReference{Name: rd.Name},
					Peering: overlayv1alpha1.Peering{
						SourceAddress: overlayv1alpha1.SourceAddress{
							Type:             overlayv1alpha1.SourceAddressTypeLoopback,
							Name:             "lo10",
							IPAddressPoolRef: corev1alpha1.LocalObjectReference{Name: "pool"},
						},
						LocalASNumber:  intstr.FromInt(65100),
						RemoteASNumber: intstr.FromInt(65200),
						ListenRange:    corev1alpha1.MustParsePrefix("10.69.69.69/32"),
					},
				},
			}
			Expect(k8sClient.Create(ctx, p)).To(Succeed())
			return p
		}

		// setAddressFamilies updates the peering's address families, retrying on the
		// optimistic-lock conflicts the background controller can cause, and leaves the
		// shared peering var pointing at the server's latest version.
		setAddressFamilies := func(afs *overlayv1alpha1.BGPPeerAddressFamilies) {
			Eventually(func(g Gomega) {
				current := &overlayv1alpha1.ExternalPeering{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(peering), current)).To(Succeed())
				current.Spec.Peering.AddressFamilies = afs
				g.Expect(k8sClient.Update(ctx, current)).To(Succeed())
				*peering = *current
			}).Should(Succeed())
		}

		BeforeEach(func() {
			reconciler = &ExternalPeeringReconciler{
				Client:   k8sManager.GetClient(),
				Scheme:   k8sManager.GetScheme(),
				Recorder: events.NewFakeRecorder(100),
			}

			device = &corev1alpha1.Device{
				GenerateName: "leaf-",
				Namespace:    metav1.NamespaceDefault,
				Labels:       map[string]string{"role": "leaf"},
				Spec:         corev1alpha1.DeviceSpec{Provider: "test-provider", Endpoint: corev1alpha1.Endpoint{Address: "192.168.1.1:9339"}},
			}
			Expect(k8sClient.Create(ctx, device)).To(Succeed())

			// The background controller also reconciles these peerings. The RoutingDomain exists but
			// has no VRF on the device, so the device stays pending (it is marked pending before the
			// VRF lookup) and the controller leaves the policy resources created by the tests alone.
			rd = &overlayv1alpha1.RoutingDomain{
				GenerateName: "rd-",
				Namespace:    metav1.NamespaceDefault,
				Spec:         overlayv1alpha1.RoutingDomainSpec{Name: "CUSTOMER-A"},
			}
			Expect(k8sClient.Create(ctx, rd)).To(Succeed())

			peering = newPeering()

			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, device))).To(Succeed())
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, rd))).To(Succeed())
				Expect(k8sClient.DeleteAllOf(ctx, &corev1alpha1.PrefixSet{}, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
				Expect(k8sClient.DeleteAllOf(ctx, &corev1alpha1.CommunitySet{}, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
				Expect(k8sClient.DeleteAllOf(ctx, &corev1alpha1.RoutingPolicy{}, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
				Expect(k8sClient.DeleteAllOf(ctx, &overlayv1alpha1.ExternalPeering{}, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
			})
		})

		It("creates a PrefixSet with a hashed name and dedups identical templates", func() {
			tmpl := overlayv1alpha1.PrefixSetSpec{Entries: []corev1alpha1.PrefixEntry{{Sequence: 1, Prefix: corev1alpha1.MustParsePrefix("10.0.0.0/24")}}}
			policies := sets.New[string]()
			n1, err := reconciler.reconcilePrefixSet(ctx, peering, device, tmpl, policies)
			Expect(err).NotTo(HaveOccurred())
			Expect(n1).To(HavePrefix("externalpeering-prefixset-"))
			Expect(policies.UnsortedList()).To(ConsistOf(n1))
			n2, err := reconciler.reconcilePrefixSet(ctx, peering, device, tmpl, policies)
			Expect(err).NotTo(HaveOccurred())
			Expect(n2).To(Equal(n1)) // dedup: same content -> same name
			ps := &corev1alpha1.PrefixSet{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: n1}, ps)).To(Succeed())
			Expect(ps.Spec.Name).To(HavePrefix("ep-ps-")) // device-level name differs from the metadata name
			Expect(ps.Spec.DeviceRef.Name).To(Equal(device.Name))
			Expect(ps.Spec.Entries).To(Equal(tmpl.Entries))
			Expect(ps.Labels).To(HaveKeyWithValue(overlayv1alpha1.ExternalPeeringLabel, overlayv1alpha1.ExternalPeeringSharedLabelValue))
			Expect(ps.OwnerReferences).To(HaveLen(1))
			Expect(ps.OwnerReferences[0].Controller).To(Or(BeNil(), HaveValue(BeFalse())))
		})

		It("creates a CommunitySet with a hashed name, the given type, and the members", func() {
			tmpl := overlayv1alpha1.CommunitySetSpec{
				Members: []corev1alpha1.CommunityMember{{Sequence: 1, Regex: "65000:100"}},
			}
			policies := sets.New[string]()
			name, err := reconciler.reconcileCommunitySet(ctx, peering, device, corev1alpha1.CommunitySetTypeStandard, tmpl, policies)
			Expect(err).NotTo(HaveOccurred())
			Expect(name).To(HavePrefix("externalpeering-communityset-"))
			Expect(name).To(HaveLen(55))
			cs := &corev1alpha1.CommunitySet{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: name}, cs)).To(Succeed())
			Expect(cs.Spec.Name).To(HavePrefix("ep-cs-")) // device-level name differs from the metadata name
			Expect(cs.Spec.DeviceRef.Name).To(Equal(device.Name))
			Expect(cs.Spec.Type).To(Equal(corev1alpha1.CommunitySetTypeStandard))
			Expect(cs.Spec.Members).To(Equal(tmpl.Members))
			Expect(cs.Labels).To(HaveKeyWithValue(overlayv1alpha1.ExternalPeeringLabel, overlayv1alpha1.ExternalPeeringSharedLabelValue))

			By("materialising the same members as an extended set -> a distinct CR")
			extName, err := reconciler.reconcileCommunitySet(ctx, peering, device, corev1alpha1.CommunitySetTypeExtended, tmpl, policies)
			Expect(err).NotTo(HaveOccurred())
			Expect(extName).NotTo(Equal(name))
			ext := &corev1alpha1.CommunitySet{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: extName}, ext)).To(Succeed())
			Expect(ext.Spec.Type).To(Equal(corev1alpha1.CommunitySetTypeExtended))
		})

		It("shares one CR across two ExternalPeerings and merges owner refs", func() {
			tmpl := overlayv1alpha1.PrefixSetSpec{Entries: []corev1alpha1.PrefixEntry{{Sequence: 1, Prefix: corev1alpha1.MustParsePrefix("10.0.0.0/24")}}}
			peeringB := newPeering()
			nA, err := reconciler.reconcilePrefixSet(ctx, peering, device, tmpl, sets.New[string]())
			Expect(err).NotTo(HaveOccurred())
			// The cache may not yet hold A's create, so retry B until it updates the CR.
			Eventually(func(g Gomega) {
				nB, err := reconciler.reconcilePrefixSet(ctx, peeringB, device, tmpl, sets.New[string]())
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(nB).To(Equal(nA))
			}).Should(Succeed()) // same device + same template -> same CR
			ps := &corev1alpha1.PrefixSet{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: nA}, ps)).To(Succeed())
			Expect(ps.OwnerReferences).To(HaveLen(2)) // both peerings own it; refs merged, not replaced
		})

		It("creates a RoutingPolicy, materialises its sets, and rewrites refs", func() {
			prefixSpec := overlayv1alpha1.PrefixSetSpec{Entries: []corev1alpha1.PrefixEntry{{Sequence: 1, Prefix: corev1alpha1.MustParsePrefix("10.0.0.0/24")}}}
			communitySpec := overlayv1alpha1.CommunitySetSpec{Members: []corev1alpha1.CommunityMember{{Sequence: 1, Regex: "65000:100"}}}
			tmpl := overlayv1alpha1.RoutingPolicyTemplate{Spec: overlayv1alpha1.RoutingPolicySpec{
				Statements: []overlayv1alpha1.PolicyStatement{{
					Sequence: 1,
					Conditions: &overlayv1alpha1.PolicyConditions{
						MatchPrefixSet: &overlayv1alpha1.PrefixSetMatchCondition{
							PrefixSet: overlayv1alpha1.PrefixSet{Template: overlayv1alpha1.PrefixSetTemplate{Spec: prefixSpec}},
						},
						MatchCommunitySet: &overlayv1alpha1.CommunitySetMatchCondition{
							CommunitySet:   overlayv1alpha1.CommunitySet{Template: overlayv1alpha1.CommunitySetTemplate{Spec: communitySpec}},
							MatchSetOption: corev1alpha1.MatchSetOptionAll,
						},
					},
					Actions: overlayv1alpha1.PolicyActions{
						RouteDisposition: corev1alpha1.AcceptRoute,
						BgpActions:       &overlayv1alpha1.BgpActions{SetCommunity: &overlayv1alpha1.SetCommunityAction{Communities: []string{"65000:1"}, Operation: corev1alpha1.CommunityOperationAdd}},
					},
				}},
			}}
			name, err := reconciler.reconcileRoutingPolicy(ctx, peering, device, tmpl, sets.New[string]())
			Expect(err).NotTo(HaveOccurred())
			Expect(name).To(HavePrefix("externalpeering-routingpolicy-"))
			Expect(name).To(HaveLen(62))
			rp := &corev1alpha1.RoutingPolicy{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: name}, rp)).To(Succeed())
			Expect(rp.Spec.Name).To(HavePrefix("ep-rp-")) // device-level name differs from the metadata name
			Expect(rp.Spec.DeviceRef.Name).To(Equal(device.Name))
			Expect(rp.Labels).To(HaveKeyWithValue(overlayv1alpha1.ExternalPeeringLabel, overlayv1alpha1.ExternalPeeringSharedLabelValue))
			Expect(rp.Spec.Statements).To(HaveLen(1))
			stmt := rp.Spec.Statements[0]
			Expect(stmt.Sequence).To(Equal(int32(1)))

			By("rewriting the prefix set condition to a ref to a materialised PrefixSet")
			prefixRef := stmt.Conditions.MatchPrefixSet.PrefixSetRef.Name
			Expect(prefixRef).To(HavePrefix("externalpeering-prefixset-"))
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: prefixRef}, &corev1alpha1.PrefixSet{})).To(Succeed())

			By("rewriting the community set condition, preserving MatchSetOption")
			commRef := stmt.Conditions.MatchCommunitySet.CommunitySetRef.Name
			Expect(commRef).To(HavePrefix("externalpeering-communityset-"))
			Expect(stmt.Conditions.MatchCommunitySet.MatchSetOption).To(Equal(corev1alpha1.MatchSetOptionAll))
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: commRef}, &corev1alpha1.CommunitySet{})).To(Succeed())

			By("copying the BGP actions across the twin types")
			Expect(stmt.Actions.RouteDisposition).To(Equal(corev1alpha1.AcceptRoute))
			Expect(stmt.Actions.BgpActions).NotTo(BeNil())
			Expect(stmt.Actions.BgpActions.SetCommunity).NotTo(BeNil())
			Expect(stmt.Actions.BgpActions.SetCommunity.Communities).To(Equal([]string{"65000:1"}))
			Expect(stmt.Actions.BgpActions.SetCommunity.Operation).To(Equal(corev1alpha1.CommunityOperationAdd))
		})

		It("returns nil address families when none are specified", func() {
			afs, err := reconciler.reconcileBGPPeerAddressFamilies(ctx, peering, device, sets.New[string]())
			Expect(err).NotTo(HaveOccurred())
			Expect(afs).To(BeNil())
		})

		It("emits a core entry for a present slot and populates refs", func() {
			rpTmpl := &overlayv1alpha1.RoutingPolicy{Template: overlayv1alpha1.RoutingPolicyTemplate{Spec: overlayv1alpha1.RoutingPolicySpec{
				Statements: []overlayv1alpha1.PolicyStatement{{
					Sequence: 1,
					Actions:  overlayv1alpha1.PolicyActions{RouteDisposition: corev1alpha1.AcceptRoute},
				}},
			}}}
			setAddressFamilies(&overlayv1alpha1.BGPPeerAddressFamilies{
				Ipv4Unicast: &overlayv1alpha1.BGPPeerAddressFamily{InboundRoutingPolicy: rpTmpl},
			})

			afs, err := reconciler.reconcileBGPPeerAddressFamilies(ctx, peering, device, sets.New[string]())
			Expect(err).NotTo(HaveOccurred())
			Expect(afs).NotTo(BeNil())
			Expect(afs.Ipv4Unicast).NotTo(BeNil())
			Expect(afs.Ipv4Unicast.Enabled).To(BeTrue())
			Expect(afs.Ipv4Unicast.InboundRoutingPolicyRef).NotTo(BeNil())
			Expect(afs.Ipv4Unicast.InboundRoutingPolicyRef.Name).To(HavePrefix("externalpeering-routingpolicy-"))
			Expect(afs.Ipv4Unicast.OutboundRoutingPolicyRef).To(BeNil())
		})

		It("emits a core entry for a present slot with no policies", func() {
			setAddressFamilies(&overlayv1alpha1.BGPPeerAddressFamilies{
				Ipv4Unicast: &overlayv1alpha1.BGPPeerAddressFamily{},
			})

			afs, err := reconciler.reconcileBGPPeerAddressFamilies(ctx, peering, device, sets.New[string]())
			Expect(err).NotTo(HaveOccurred())
			Expect(afs).NotTo(BeNil())
			Expect(afs.Ipv4Unicast).NotTo(BeNil()) // present slot -> entry emitted even without policies
			Expect(afs.Ipv4Unicast.Enabled).To(BeTrue())
			Expect(afs.Ipv4Unicast.InboundRoutingPolicyRef).To(BeNil())
			Expect(afs.Ipv4Unicast.OutboundRoutingPolicyRef).To(BeNil())
		})

		It("shares one RoutingPolicy when inbound and outbound templates are identical", func() {
			rpTmpl := &overlayv1alpha1.RoutingPolicy{Template: overlayv1alpha1.RoutingPolicyTemplate{Spec: overlayv1alpha1.RoutingPolicySpec{
				Statements: []overlayv1alpha1.PolicyStatement{{
					Sequence: 1,
					Actions:  overlayv1alpha1.PolicyActions{RouteDisposition: corev1alpha1.AcceptRoute},
				}},
			}}}
			setAddressFamilies(&overlayv1alpha1.BGPPeerAddressFamilies{
				Ipv4Unicast: &overlayv1alpha1.BGPPeerAddressFamily{InboundRoutingPolicy: rpTmpl, OutboundRoutingPolicy: rpTmpl},
			})

			afs, err := reconciler.reconcileBGPPeerAddressFamilies(ctx, peering, device, sets.New[string]())
			Expect(err).NotTo(HaveOccurred())
			Expect(afs.Ipv4Unicast.InboundRoutingPolicyRef).NotTo(BeNil())
			Expect(afs.Ipv4Unicast.OutboundRoutingPolicyRef).NotTo(BeNil())
			// identical templates -> same content hash -> one shared RoutingPolicy CR
			Expect(afs.Ipv4Unicast.OutboundRoutingPolicyRef.Name).To(Equal(afs.Ipv4Unicast.InboundRoutingPolicyRef.Name))
		})

		It("deletes a stale PrefixSet the peering no longer references", func() {
			tmpl := overlayv1alpha1.PrefixSetSpec{Entries: []corev1alpha1.PrefixEntry{{Sequence: 1, Prefix: corev1alpha1.MustParsePrefix("10.0.0.0/24")}}}
			stale, err := reconciler.reconcilePrefixSet(ctx, peering, device, tmpl, sets.New[string]())
			Expect(err).NotTo(HaveOccurred())
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: stale}, &corev1alpha1.PrefixSet{})).To(Succeed())

			By("releasing with nothing kept -> the orphaned CR is deleted")
			// releasePolicies lists through the cache's owner-UID index, which lags the
			// create above, so retry until the release observes and deletes the CR.
			Eventually(func(g Gomega) {
				_, err := reconciler.releasePolicies(ctx, peering, keep{})
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: stale}, &corev1alpha1.PrefixSet{}))).To(BeTrue())
			}).Should(Succeed())
		})

		It("keeps a still-referenced CR and releases only the stale one", func() {
			keepTmpl := overlayv1alpha1.PrefixSetSpec{Entries: []corev1alpha1.PrefixEntry{{Sequence: 1, Prefix: corev1alpha1.MustParsePrefix("10.0.0.0/24")}}}
			staleTmpl := overlayv1alpha1.PrefixSetSpec{Entries: []corev1alpha1.PrefixEntry{{Sequence: 1, Prefix: corev1alpha1.MustParsePrefix("10.1.0.0/24")}}}
			kept, err := reconciler.reconcilePrefixSet(ctx, peering, device, keepTmpl, sets.New[string]())
			Expect(err).NotTo(HaveOccurred())
			stale, err := reconciler.reconcilePrefixSet(ctx, peering, device, staleTmpl, sets.New[string]())
			Expect(err).NotTo(HaveOccurred())

			Eventually(func(g Gomega) {
				_, err := reconciler.releasePolicies(ctx, peering, keep{policies: sets.New(kept)})
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: kept}, &corev1alpha1.PrefixSet{})).To(Succeed())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: stale}, &corev1alpha1.PrefixSet{}))).To(BeTrue())
			}).Should(Succeed())
		})

		It("only relinquishes ownership of a CR still owned by another peering", func() {
			tmpl := overlayv1alpha1.PrefixSetSpec{Entries: []corev1alpha1.PrefixEntry{{Sequence: 1, Prefix: corev1alpha1.MustParsePrefix("10.0.0.0/24")}}}
			peeringB := newPeering()
			shared, err := reconciler.reconcilePrefixSet(ctx, peering, device, tmpl, sets.New[string]())
			Expect(err).NotTo(HaveOccurred())
			Eventually(func(g Gomega) {
				_, err := reconciler.reconcilePrefixSet(ctx, peeringB, device, tmpl, sets.New[string]())
				g.Expect(err).NotTo(HaveOccurred())
			}).Should(Succeed())

			By("peering A releasing the shared CR -> CR survives with only A's owner ref removed")
			Eventually(func(g Gomega) {
				_, err := reconciler.releasePolicies(ctx, peering, keep{})
				g.Expect(err).NotTo(HaveOccurred())
				ps := &corev1alpha1.PrefixSet{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: shared}, ps)).To(Succeed())
				g.Expect(ps.OwnerReferences).To(HaveLen(1))
				g.Expect(ps.OwnerReferences[0].UID).To(Equal(peeringB.UID))
			}).Should(Succeed())
		})

		It("deletes a CR whose only remaining owner is the device", func() {
			tmpl := overlayv1alpha1.PrefixSetSpec{Entries: []corev1alpha1.PrefixEntry{{Sequence: 1, Prefix: corev1alpha1.MustParsePrefix("10.0.0.0/24")}}}
			name, err := reconciler.reconcilePrefixSet(ctx, peering, device, tmpl, sets.New[string]())
			Expect(err).NotTo(HaveOccurred())

			By("adding a device owner reference, as the core PrefixSet controller does asynchronously")
			ps := &corev1alpha1.PrefixSet{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: name}, ps)).To(Succeed())
			Expect(controllerutil.SetOwnerReference(device, ps, k8sManager.GetScheme())).To(Succeed())
			Expect(k8sClient.Update(ctx, ps)).To(Succeed())

			By("peering releasing it -> only the device would remain, so the CR is deleted")
			Eventually(func(g Gomega) {
				_, err := reconciler.releasePolicies(ctx, peering, keep{})
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: name}, &corev1alpha1.PrefixSet{}))).To(BeTrue())
			}).Should(Succeed())
		})

		It("retains a CR of a pending device", func() {
			tmpl := overlayv1alpha1.PrefixSetSpec{Entries: []corev1alpha1.PrefixEntry{{Sequence: 1, Prefix: corev1alpha1.MustParsePrefix("10.0.0.0/24")}}}
			name, err := reconciler.reconcilePrefixSet(ctx, peering, device, tmpl, sets.New[string]())
			Expect(err).NotTo(HaveOccurred())

			By("releasing with no policies kept but the device pending -> the CR is retained")
			Consistently(func(g Gomega) {
				_, err := reconciler.releasePolicies(ctx, peering, keep{pending: sets.New(device.Name)})
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: name}, &corev1alpha1.PrefixSet{})).To(Succeed())
			}, "2s", "250ms").Should(Succeed())
		})
	})
})
