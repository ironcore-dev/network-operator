// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package overlay

import (
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	corev1alpha1 "github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	overlayv1alpha1 "github.com/ironcore-dev/network-operator/api/overlay/v1alpha1"
	poolv1alpha1 "github.com/ironcore-dev/network-operator/api/pool/v1alpha1"
)

var _ = Describe("ExternalPeering Controller", func() {
	Context("When reconciling the success case", func() {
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

			By("Creating a device matching the peering selector")
			device = &corev1alpha1.Device{
				GenerateName: "leaf-",
				Namespace:    metav1.NamespaceDefault,
				Labels:       map[string]string{"role": "leaf"},
				Spec:         corev1alpha1.DeviceSpec{Provider: "test-provider", Endpoint: corev1alpha1.Endpoint{Address: "192.168.1.1:9339"}},
			}
			Expect(k8sClient.Create(ctx, device)).To(Succeed())

			By("Creating a RoutingDomain")
			rd = &overlayv1alpha1.RoutingDomain{
				GenerateName: "rd-",
				Namespace:    metav1.NamespaceDefault,
				Spec:         overlayv1alpha1.RoutingDomainSpec{Name: "CUSTOMER-A"},
			}
			Expect(k8sClient.Create(ctx, rd)).To(Succeed())

			By("Creating a VRF on the device owned by the RoutingDomain")
			vrf = &corev1alpha1.VRF{
				GenerateName: "vrf-",
				Namespace:    metav1.NamespaceDefault,
				Spec: corev1alpha1.VRFSpec{
					DeviceRef: corev1alpha1.LocalObjectReference{Name: device.Name},
					Name:      "CUSTOMER-A",
				},
			}
			Expect(k8sClient.Create(ctx, vrf)).To(Succeed())
			Expect(controllerutil.SetControllerReference(rd, vrf, k8sManager.GetScheme())).To(Succeed())
			Expect(k8sClient.Update(ctx, vrf)).To(Succeed())

			By("Creating a default BGP instance on the device")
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
		})

		AfterEach(func() {
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, defaultBGP))).To(Succeed())
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, vrf))).To(Succeed())
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, rd))).To(Succeed())
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, device))).To(Succeed())
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, loopbackPool))).To(Succeed())
		})

		It("Should create Claim, Interface, BGP, and BGPPeer for the matching device", func() {
			By("Creating the ExternalPeering resource")
			peering := &overlayv1alpha1.ExternalPeering{
				GenerateName: "ext-peer-",
				Namespace:    metav1.NamespaceDefault,
				Spec: overlayv1alpha1.ExternalPeeringSpec{
					DeviceSelector:   metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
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
				Expect(k8sClient.DeleteAllOf(ctx, &poolv1alpha1.Claim{}, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
				Eventually(func(g Gomega) {
					list := &poolv1alpha1.ClaimList{}
					g.Expect(k8sClient.List(ctx, list, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
					g.Expect(list.Items).To(BeEmpty())
				}).Should(Succeed())
			})

			claimName := fmt.Sprintf("%s-%s-lo10", peering.Name, device.Name)

			By("Verifying the controller adds a finalizer")
			Eventually(func(g Gomega) {
				p := &overlayv1alpha1.ExternalPeering{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(peering), p)).To(Succeed())
				g.Expect(controllerutil.ContainsFinalizer(p, overlayv1alpha1.FinalizerName)).To(BeTrue())
			}).Should(Succeed())

			By("Verifying a loopback Claim is created for the device")
			Eventually(func(g Gomega) {
				claim := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: claimName, Namespace: metav1.NamespaceDefault}, claim)).To(Succeed())
				g.Expect(claim.Spec.PoolRef.Name).To(Equal(loopbackPool.Name))
				g.Expect(claim.Spec.PoolRef.Kind).To(Equal("IPAddressPool"))
				g.Expect(claim.Labels[overlayv1alpha1.ExternalPeeringLabel]).To(Equal(peering.Name))
				g.Expect(claim.OwnerReferences).To(ContainElement(SatisfyAll(
					HaveField("Kind", "ExternalPeering"),
					HaveField("Name", peering.Name),
					HaveField("Controller", HaveValue(BeTrue())),
				)))
			}).Should(Succeed())

			intfName := fmt.Sprintf("%s-%s-lo10", peering.Name, device.Name)

			By("Verifying a loopback Interface is created once the Claim is allocated")
			Eventually(func(g Gomega) {
				intf := &corev1alpha1.Interface{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: intfName, Namespace: metav1.NamespaceDefault}, intf)).To(Succeed())
				g.Expect(intf.Spec.Type).To(Equal(corev1alpha1.InterfaceTypeLoopback))
				g.Expect(intf.Spec.DeviceRef.Name).To(Equal(device.Name))
				g.Expect(intf.Spec.Name).To(Equal("lo10"))
				g.Expect(intf.Spec.AdminState).To(Equal(corev1alpha1.AdminStateUp))
				g.Expect(intf.Spec.Description).To(Equal("External Peering: " + peering.Name))
				g.Expect(intf.Spec.IPv4).NotTo(BeNil())
				g.Expect(intf.Spec.IPv4.Addresses).To(HaveLen(1))
				g.Expect(intf.Labels[overlayv1alpha1.ExternalPeeringLabel]).To(Equal(peering.Name))
			}).Should(Succeed())

			bgpName := fmt.Sprintf("%s-%s", peering.Name, device.Name)

			By("Verifying a BGP instance is created in the VRF")
			Eventually(func(g Gomega) {
				bgp := &corev1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: bgpName, Namespace: metav1.NamespaceDefault}, bgp)).To(Succeed())
				g.Expect(bgp.Spec.DeviceRef.Name).To(Equal(device.Name))
				g.Expect(bgp.Spec.VrfRef).NotTo(BeNil())
				g.Expect(bgp.Spec.VrfRef.Name).To(Equal(vrf.Name))
				g.Expect(bgp.Spec.ASNumber).To(Equal(intstr.FromInt(65100)))
				g.Expect(bgp.Spec.RouterID).To(Equal(defaultBGP.Spec.RouterID))
				g.Expect(bgp.Spec.AdminState).To(Equal(corev1alpha1.AdminStateUp))
				g.Expect(bgp.Labels[overlayv1alpha1.ExternalPeeringLabel]).To(Equal(peering.Name))
			}).Should(Succeed())

			By("Verifying a BGPPeer is created with the correct address and AS numbers")
			Eventually(func(g Gomega) {
				peer := &corev1alpha1.BGPPeer{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: bgpName, Namespace: metav1.NamespaceDefault}, peer)).To(Succeed())
				g.Expect(peer.Spec.DeviceRef.Name).To(Equal(device.Name))
				g.Expect(peer.Spec.BgpRef.Name).To(Equal(bgpName))
				g.Expect(peer.Spec.ASNumber).To(Equal(intstr.FromInt(65200)))
				g.Expect(peer.Spec.Address).To(Equal("10.69.69.69"))
				g.Expect(peer.Spec.AdminState).To(Equal(corev1alpha1.AdminStateUp))
				g.Expect(peer.Spec.LocalAddress).NotTo(BeNil())
				g.Expect(peer.Spec.LocalAddress.InterfaceRef.Name).To(Equal(intfName))
				g.Expect(peer.Labels[overlayv1alpha1.ExternalPeeringLabel]).To(Equal(peering.Name))
			}).Should(Succeed())
		})
	})

	Context("Materialising routing policy resources", func() {
		var (
			reconciler *ExternalPeeringReconciler
			device     *corev1alpha1.Device
			peering    *overlayv1alpha1.ExternalPeering
		)

		newPeering := func() *overlayv1alpha1.ExternalPeering {
			p := &overlayv1alpha1.ExternalPeering{
				GenerateName: "ext-peer-",
				Namespace:    metav1.NamespaceDefault,
				Spec: overlayv1alpha1.ExternalPeeringSpec{
					DeviceSelector:   metav1.LabelSelector{MatchLabels: map[string]string{"role": "leaf"}},
					RoutingDomainRef: corev1alpha1.LocalObjectReference{Name: "rd"},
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

			peering = newPeering()

			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, device))).To(Succeed())
				Expect(k8sClient.DeleteAllOf(ctx, &corev1alpha1.PrefixSet{}, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
				Expect(k8sClient.DeleteAllOf(ctx, &corev1alpha1.CommunitySet{}, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
				Expect(k8sClient.DeleteAllOf(ctx, &overlayv1alpha1.ExternalPeering{}, client.InNamespace(metav1.NamespaceDefault))).To(Succeed())
			})
		})

		It("creates a PrefixSet with a hashed name and dedups identical templates", func() {
			tmpl := overlayv1alpha1.PrefixSetSpec{Entries: []corev1alpha1.PrefixEntry{{Sequence: 1, Prefix: corev1alpha1.MustParsePrefix("10.0.0.0/24")}}}
			n1, err := reconciler.reconcilePrefixSet(ctx, peering, device, tmpl, nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(n1).To(HavePrefix("externalpeering-prefixset-"))
			n2, err := reconciler.reconcilePrefixSet(ctx, peering, device, tmpl, nil)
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

		It("creates a CommunitySet with a hashed name copying type and members", func() {
			tmpl := overlayv1alpha1.CommunitySetSpec{
				Type:    corev1alpha1.CommunitySetTypeStandard,
				Members: []corev1alpha1.CommunityMember{{Sequence: 1, Regex: "65000:100"}},
			}
			name, err := reconciler.reconcileCommunitySet(ctx, peering, device, tmpl, nil)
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
		})

		It("shares one CR across two ExternalPeerings and merges owner refs", func() {
			tmpl := overlayv1alpha1.PrefixSetSpec{Entries: []corev1alpha1.PrefixEntry{{Sequence: 1, Prefix: corev1alpha1.MustParsePrefix("10.0.0.0/24")}}}
			peeringB := newPeering()
			nA, err := reconciler.reconcilePrefixSet(ctx, peering, device, tmpl, nil)
			Expect(err).NotTo(HaveOccurred())
			nB, err := reconciler.reconcilePrefixSet(ctx, peeringB, device, tmpl, nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(nB).To(Equal(nA)) // same device + same template -> same CR
			ps := &corev1alpha1.PrefixSet{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: nA}, ps)).To(Succeed())
			Expect(ps.OwnerReferences).To(HaveLen(2)) // both peerings own it; refs merged, not replaced
		})

		It("creates a RoutingPolicy, materialises its sets, and rewrites refs", func() {
			prefixSpec := overlayv1alpha1.PrefixSetSpec{Entries: []corev1alpha1.PrefixEntry{{Sequence: 1, Prefix: corev1alpha1.MustParsePrefix("10.0.0.0/24")}}}
			communitySpec := overlayv1alpha1.CommunitySetSpec{Type: corev1alpha1.CommunitySetTypeStandard, Members: []corev1alpha1.CommunityMember{{Sequence: 1, Regex: "65000:100"}}}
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
			name, err := reconciler.reconcileRoutingPolicy(ctx, peering, device, tmpl, nil)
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
			afs, err := reconciler.reconcileBGPPeerAddressFamilies(ctx, peering, device, nil)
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
				Ipv4Unicast: &overlayv1alpha1.BGPPeerAddressFamily{Enabled: true, InboundRoutingPolicy: rpTmpl},
			})

			afs, err := reconciler.reconcileBGPPeerAddressFamilies(ctx, peering, device, nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(afs).NotTo(BeNil())
			Expect(afs.Ipv4Unicast).NotTo(BeNil())
			Expect(afs.Ipv4Unicast.Enabled).To(BeTrue())
			Expect(afs.Ipv4Unicast.InboundRoutingPolicyRef).NotTo(BeNil())
			Expect(afs.Ipv4Unicast.InboundRoutingPolicyRef.Name).To(HavePrefix("externalpeering-routingpolicy-"))
			Expect(afs.Ipv4Unicast.OutboundRoutingPolicyRef).To(BeNil())
		})

		It("emits a core entry for a present but disabled slot with no policies", func() {
			setAddressFamilies(&overlayv1alpha1.BGPPeerAddressFamilies{
				Ipv4Unicast: &overlayv1alpha1.BGPPeerAddressFamily{Enabled: false},
			})

			afs, err := reconciler.reconcileBGPPeerAddressFamilies(ctx, peering, device, nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(afs).NotTo(BeNil())
			Expect(afs.Ipv4Unicast).NotTo(BeNil()) // present slot -> entry emitted even when disabled
			Expect(afs.Ipv4Unicast.Enabled).To(BeFalse())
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
				Ipv4Unicast: &overlayv1alpha1.BGPPeerAddressFamily{Enabled: true, InboundRoutingPolicy: rpTmpl, OutboundRoutingPolicy: rpTmpl},
			})

			afs, err := reconciler.reconcileBGPPeerAddressFamilies(ctx, peering, device, nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(afs.Ipv4Unicast.InboundRoutingPolicyRef).NotTo(BeNil())
			Expect(afs.Ipv4Unicast.OutboundRoutingPolicyRef).NotTo(BeNil())
			// identical templates -> same content hash -> one shared RoutingPolicy CR
			Expect(afs.Ipv4Unicast.OutboundRoutingPolicyRef.Name).To(Equal(afs.Ipv4Unicast.InboundRoutingPolicyRef.Name))
		})

		It("deletes a stale PrefixSet the peering no longer references", func() {
			tmpl := overlayv1alpha1.PrefixSetSpec{Entries: []corev1alpha1.PrefixEntry{{Sequence: 1, Prefix: corev1alpha1.MustParsePrefix("10.0.0.0/24")}}}
			stale, err := reconciler.reconcilePrefixSet(ctx, peering, device, tmpl, nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: stale}, &corev1alpha1.PrefixSet{})).To(Succeed())

			By("pruning with an empty used set -> the orphaned CR is deleted")
			// prunePolicyResources lists through the cache's owner-UID index, which lags the
			// create above, so retry until the sweep observes and deletes the CR.
			Eventually(func(g Gomega) {
				g.Expect(reconciler.prunePolicyResources(ctx, peering, newPolicyRetention())).To(Succeed())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: stale}, &corev1alpha1.PrefixSet{}))).To(BeTrue())
			}).Should(Succeed())
		})

		It("keeps a still-referenced CR and prunes only the stale one", func() {
			keepTmpl := overlayv1alpha1.PrefixSetSpec{Entries: []corev1alpha1.PrefixEntry{{Sequence: 1, Prefix: corev1alpha1.MustParsePrefix("10.0.0.0/24")}}}
			staleTmpl := overlayv1alpha1.PrefixSetSpec{Entries: []corev1alpha1.PrefixEntry{{Sequence: 1, Prefix: corev1alpha1.MustParsePrefix("10.1.0.0/24")}}}
			keep, err := reconciler.reconcilePrefixSet(ctx, peering, device, keepTmpl, nil)
			Expect(err).NotTo(HaveOccurred())
			stale, err := reconciler.reconcilePrefixSet(ctx, peering, device, staleTmpl, nil)
			Expect(err).NotTo(HaveOccurred())

			retain := newPolicyRetention()
			retain.prefixSets[keep] = struct{}{}
			Eventually(func(g Gomega) {
				g.Expect(reconciler.prunePolicyResources(ctx, peering, retain)).To(Succeed())
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: keep}, &corev1alpha1.PrefixSet{})).To(Succeed())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: stale}, &corev1alpha1.PrefixSet{}))).To(BeTrue())
			}).Should(Succeed())
		})

		It("only relinquishes ownership of a CR still owned by another peering", func() {
			tmpl := overlayv1alpha1.PrefixSetSpec{Entries: []corev1alpha1.PrefixEntry{{Sequence: 1, Prefix: corev1alpha1.MustParsePrefix("10.0.0.0/24")}}}
			peeringB := newPeering()
			shared, err := reconciler.reconcilePrefixSet(ctx, peering, device, tmpl, nil)
			Expect(err).NotTo(HaveOccurred())
			_, err = reconciler.reconcilePrefixSet(ctx, peeringB, device, tmpl, nil)
			Expect(err).NotTo(HaveOccurred())

			By("peering A pruning the shared CR -> CR survives with only A's owner ref removed")
			Eventually(func(g Gomega) {
				g.Expect(reconciler.prunePolicyResources(ctx, peering, newPolicyRetention())).To(Succeed())
				ps := &corev1alpha1.PrefixSet{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: shared}, ps)).To(Succeed())
				g.Expect(ps.OwnerReferences).To(HaveLen(1))
				g.Expect(ps.OwnerReferences[0].UID).To(Equal(peeringB.UID))
			}).Should(Succeed())
		})

		It("deletes a CR whose only remaining owner is the device", func() {
			tmpl := overlayv1alpha1.PrefixSetSpec{Entries: []corev1alpha1.PrefixEntry{{Sequence: 1, Prefix: corev1alpha1.MustParsePrefix("10.0.0.0/24")}}}
			name, err := reconciler.reconcilePrefixSet(ctx, peering, device, tmpl, nil)
			Expect(err).NotTo(HaveOccurred())

			By("adding a device owner reference, as the core PrefixSet controller does asynchronously")
			ps := &corev1alpha1.PrefixSet{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: name}, ps)).To(Succeed())
			Expect(controllerutil.SetOwnerReference(device, ps, k8sManager.GetScheme())).To(Succeed())
			Expect(k8sClient.Update(ctx, ps)).To(Succeed())

			By("peering pruning it -> only the device would remain, so the CR is deleted")
			Eventually(func(g Gomega) {
				g.Expect(reconciler.prunePolicyResources(ctx, peering, newPolicyRetention())).To(Succeed())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: name}, &corev1alpha1.PrefixSet{}))).To(BeTrue())
			}).Should(Succeed())
		})

		It("retains a CR owned by a device skipped this pass", func() {
			tmpl := overlayv1alpha1.PrefixSetSpec{Entries: []corev1alpha1.PrefixEntry{{Sequence: 1, Prefix: corev1alpha1.MustParsePrefix("10.0.0.0/24")}}}
			name, err := reconciler.reconcilePrefixSet(ctx, peering, device, tmpl, nil)
			Expect(err).NotTo(HaveOccurred())

			By("pruning with an empty name set but the device marked skipped -> the CR is retained")
			retain := newPolicyRetention()
			retain.skippedDevices[device.Name] = struct{}{}
			Consistently(func(g Gomega) {
				g.Expect(reconciler.prunePolicyResources(ctx, peering, retain)).To(Succeed())
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: name}, &corev1alpha1.PrefixSet{})).To(Succeed())
			}, "2s", "250ms").Should(Succeed())
		})
	})
})
