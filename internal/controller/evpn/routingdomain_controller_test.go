// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package evpn

import (
	"fmt"
	"strconv"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	nxv1alpha1 "github.com/ironcore-dev/network-operator/api/cisco/nx/v1alpha1"
	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	evpnv1alpha1 "github.com/ironcore-dev/network-operator/api/evpn/v1alpha1"
	overlayv1alpha1 "github.com/ironcore-dev/network-operator/api/overlay/v1alpha1"
	poolv1alpha1 "github.com/ironcore-dev/network-operator/api/pool/v1alpha1"
)

var _ = Describe("RoutingDomain Controller", func() {
	Context("When reconciling a resource", func() {
		var (
			key, deviceKey, fabricKey, poolKey                                 client.ObjectKey
			networkKeys, attachmentKeys, interfaceKeys, deviceKeys, fabricKeys []client.ObjectKey
			defaultBGPKeys                                                     []client.ObjectKey
		)

		addAttachment := func(deviceKey client.ObjectKey, vlan int32) {
			net := &overlayv1alpha1.Network{
				GenerateName: "routing-network-", Namespace: key.Namespace,
				Spec: overlayv1alpha1.NetworkSpec{RoutingDomainRef: &v1alpha1.LocalObjectReference{Name: key.Name}},
			}
			Expect(k8sClient.Create(ctx, net)).To(Succeed())
			networkKeys = append(networkKeys, client.ObjectKeyFromObject(net))
			intf := &v1alpha1.Interface{
				GenerateName: "routing-interface-", Namespace: key.Namespace,
				Labels: map[string]string{"routing-network": net.Name},
				Spec: v1alpha1.InterfaceSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: deviceKey.Name},
					Name:      fmt.Sprintf("Ethernet1/%d", vlan), Type: v1alpha1.InterfaceTypePhysical,
					AdminState: v1alpha1.AdminStateUp,
					Switchport: &v1alpha1.Switchport{Mode: v1alpha1.SwitchportModeTrunk, AllowedVlansMode: v1alpha1.AllowedVlansModeExact},
				},
			}
			Expect(k8sClient.Create(ctx, intf)).To(Succeed())
			interfaceKeys = append(interfaceKeys, client.ObjectKeyFromObject(intf))
			na := &overlayv1alpha1.NetworkAttachment{
				GenerateName: "routing-attachment-", Namespace: key.Namespace,
				Spec: overlayv1alpha1.NetworkAttachmentSpec{
					NetworkRef:        v1alpha1.LocalObjectReference{Name: net.Name},
					InterfaceSelector: metav1.LabelSelector{MatchLabels: intf.Labels},
					Encapsulation:     overlayv1alpha1.Encapsulation{Type: overlayv1alpha1.EncapsulationTypeVLAN, ID: vlan},
				},
			}
			Expect(k8sClient.Create(ctx, na)).To(Succeed())
			attachmentKeys = append(attachmentKeys, client.ObjectKeyFromObject(na))
		}

		// addDefaultBGP creates the default-VRF BGP instance of a Device, as the Fabric controller does once lo0 is allocated.
		addDefaultBGP := func(deviceKey client.ObjectKey, routerID string, asNumber int) {
			bgp := &v1alpha1.BGP{
				GenerateName: fmt.Sprintf("%s-%s-overlay-", fabricKey.Name, deviceKey.Name), Namespace: key.Namespace,
				Labels: map[string]string{evpnv1alpha1.FabricLabel: fabricKey.Name},
				Spec: v1alpha1.BGPSpec{
					DeviceRef:  v1alpha1.LocalObjectReference{Name: deviceKey.Name},
					AdminState: v1alpha1.AdminStateUp,
					ASNumber:   intstr.FromInt(asNumber),
					RouterID:   routerID,
				},
			}
			Expect(k8sClient.Create(ctx, bgp)).To(Succeed())
			defaultBGPKeys = append(defaultBGPKeys, client.ObjectKeyFromObject(bgp))
		}

		waitReady := func() (*overlayv1alpha1.RoutingDomain, *poolv1alpha1.Claim) {
			rd := &overlayv1alpha1.RoutingDomain{}
			claim := &poolv1alpha1.Claim{}
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionTrue),
					HaveField("Reason", v1alpha1.ReadyReason), HaveField("ObservedGeneration", rd.Generation),
				)))
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: "vni-" + hash(rd)}, claim)).To(Succeed())
				g.Expect(claim.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", poolv1alpha1.AllocatedCondition), HaveField("Status", metav1.ConditionTrue),
				)))
				g.Expect(claim.Status.Value).NotTo(BeEmpty())
				g.Expect(claim.Status.AllocationRef).NotTo(BeNil())
			}).Should(Succeed())
			return rd, claim
		}

		addFabric := func(selector metav1.LabelSelector) *evpnv1alpha1.Fabric {
			original := &evpnv1alpha1.Fabric{}
			Expect(k8sClient.Get(ctx, fabricKey, original)).To(Succeed())
			fabric := &evpnv1alpha1.Fabric{
				GenerateName: "other-routing-fabric-", Namespace: key.Namespace,
				Spec: original.Spec,
			}
			fabric.Spec.DeviceSelector = selector
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
			fabricKeys = append(fabricKeys, client.ObjectKeyFromObject(fabric))
			return fabric
		}

		// recreateFabric replaces the default Fabric under the same name, since routeTargetAllocation is immutable.
		recreateFabric := func(allocation evpnv1alpha1.FabricRouteTargetAllocationSpec) {
			original := &evpnv1alpha1.Fabric{}
			Expect(k8sClient.Get(ctx, fabricKey, original)).To(Succeed())
			Expect(k8sClient.Delete(ctx, original)).To(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, fabricKey, &evpnv1alpha1.Fabric{}))).To(BeTrue())
			}).Should(Succeed())
			fabric := &evpnv1alpha1.Fabric{Name: fabricKey.Name, Namespace: fabricKey.Namespace, Spec: original.Spec}
			fabric.Spec.Overlay.RouteTargetAllocation = allocation
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
		}

		recreateRoutingDomain := func(labels map[string]string) {
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &overlayv1alpha1.RoutingDomain{Name: key.Name, Namespace: key.Namespace}))).To(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &overlayv1alpha1.RoutingDomain{}))).To(BeTrue())
			}).Should(Succeed())
			rd := &overlayv1alpha1.RoutingDomain{
				GenerateName: "test-routing-domain-", Namespace: key.Namespace, Labels: labels,
				Spec: overlayv1alpha1.RoutingDomainSpec{Name: "TEST"},
			}
			Expect(k8sClient.Create(ctx, rd)).To(Succeed())
			key = client.ObjectKeyFromObject(rd)
		}

		expectVRFRouteTarget := func(want string) {
			Eventually(func(g Gomega) {
				rd := &overlayv1alpha1.RoutingDomain{}
				g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionTrue), HaveField("Reason", v1alpha1.ReadyReason),
				)))
				vrfs := &v1alpha1.VRFList{}
				g.Expect(k8sClient.List(ctx, vrfs, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: key.Name})).To(Succeed())
				g.Expect(vrfs.Items).To(HaveLen(1))
				g.Expect(vrfs.Items[0].Spec.RouteTargets).To(Equal([]v1alpha1.RouteTarget{{Value: want, AddressFamilies: []v1alpha1.RouteTargetAF{v1alpha1.IPv4, v1alpha1.IPv4EVPN}, Action: v1alpha1.RouteTargetActionBoth}}))
			}).Should(Succeed())
		}

		BeforeEach(func() {
			networkKeys, attachmentKeys, interfaceKeys, defaultBGPKeys = nil, nil, nil, nil
			deviceKeys = make([]client.ObjectKey, 0, 2)
			fabricKeys = make([]client.ObjectKey, 0, 2)
			rd := &overlayv1alpha1.RoutingDomain{
				GenerateName: "test-routing-domain-", Namespace: metav1.NamespaceDefault,
				Spec: overlayv1alpha1.RoutingDomainSpec{Name: "TEST"},
			}
			Expect(k8sClient.Create(ctx, rd)).To(Succeed())
			key = client.ObjectKeyFromObject(rd)
			pool := &poolv1alpha1.IndexPool{
				GenerateName: "routing-vni-pool-", Namespace: key.Namespace,
				Spec: poolv1alpha1.IndexPoolSpec{Ranges: []v1alpha1.IndexRange{v1alpha1.MustParseIndexRange("20000..20010")}},
			}
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			poolKey = client.ObjectKeyFromObject(pool)
			device := &v1alpha1.Device{
				GenerateName: "routing-device-", Namespace: key.Namespace,
				Labels: map[string]string{"routing-fabric": key.Name},
				Spec:   v1alpha1.DeviceSpec{Provider: "test-provider", Endpoint: v1alpha1.Endpoint{Address: "192.0.2.1:9339"}},
			}
			Expect(k8sClient.Create(ctx, device)).To(Succeed())
			deviceKey = client.ObjectKeyFromObject(device)
			deviceKeys = append(deviceKeys, deviceKey)
			fabric := &evpnv1alpha1.Fabric{
				GenerateName: "routing-fabric-", Namespace: key.Namespace,
				Spec: evpnv1alpha1.FabricSpec{
					DeviceSelector: metav1.LabelSelector{MatchLabels: device.Labels},
					Loopbacks:      evpnv1alpha1.FabricLoopbacksSpec{IPAddressPoolRef: v1alpha1.LocalObjectReference{Name: "unused-loopback-pool"}},
					Underlay: evpnv1alpha1.FabricUnderlaySpec{
						Protocol:          evpnv1alpha1.UnderlayProtocolOSPF,
						InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"never": "match"}},
						Addressing:        evpnv1alpha1.FabricUnderlayAddressingSpec{Unnumbered: true},
					},
					Overlay: evpnv1alpha1.FabricOverlaySpec{
						Protocol: evpnv1alpha1.OverlayProtocolIBGP,
						IBGP: &evpnv1alpha1.FabricIBGPSpec{
							ASNumber: intstr.FromInt(65000),
							RouteReflectors: []evpnv1alpha1.RouteReflectorGroup{{
								Name: "unused", DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"never": "match"}},
								ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"never": "match"}},
							}},
						},
						RouteTargetAllocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
							Strategy: evpnv1alpha1.RouteTargetAllocationStrategyASNDerived,
						},
					},
					BUM: evpnv1alpha1.FabricBUMSpec{
						Type:                  evpnv1alpha1.BUMTypeMulticast,
						DefaultMulticastGroup: new(v1alpha1.MustParsePrefix("224.0.0.0/4")),
						PIM: &evpnv1alpha1.FabricPIMSpec{AnycastRendezvousPoints: []evpnv1alpha1.AnycastRendezvousPoint{{
							Name: "unused", MulticastGroups: []v1alpha1.IPPrefix{v1alpha1.MustParsePrefix("224.0.0.0/4")},
							DeviceSelector:       metav1.LabelSelector{MatchLabels: map[string]string{"never": "match"}},
							ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"never": "match"}},
						}}},
					},
					VTEP:    evpnv1alpha1.FabricVTEPSpec{DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"never": "match"}}},
					VNIPool: v1alpha1.TypedLocalObjectReference{APIVersion: poolv1alpha1.GroupVersion.String(), Kind: "IndexPool", Name: pool.Name},
				},
			}
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
			fabricKey = client.ObjectKeyFromObject(fabric)
			fabricKeys = append(fabricKeys, fabricKey)
			addDefaultBGP(deviceKey, "192.0.2.10", 65000)
		})

		AfterEach(func() {
			for _, attachmentKey := range attachmentKeys {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &overlayv1alpha1.NetworkAttachment{Name: attachmentKey.Name, Namespace: attachmentKey.Namespace}))).To(Succeed())
				Eventually(func(g Gomega) {
					g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, attachmentKey, &overlayv1alpha1.NetworkAttachment{}))).To(BeTrue())
				}).Should(Succeed())
				// Envtest does not run Kubernetes garbage collection.
				options := []client.DeleteAllOfOption{client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.NetworkAttachmentLabel: attachmentKey.Name}}
				Expect(k8sClient.DeleteAllOf(ctx, &v1alpha1.EVPNInstance{}, options...)).To(Succeed())
				Expect(k8sClient.DeleteAllOf(ctx, &v1alpha1.Interface{}, options...)).To(Succeed())
				Expect(k8sClient.DeleteAllOf(ctx, &v1alpha1.VLAN{}, options...)).To(Succeed())
			}
			for _, networkKey := range networkKeys {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &overlayv1alpha1.Network{Name: networkKey.Name, Namespace: networkKey.Namespace}))).To(Succeed())
				Eventually(func(g Gomega) {
					g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, networkKey, &overlayv1alpha1.Network{}))).To(BeTrue())
				}).Should(Succeed())
			}
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &overlayv1alpha1.RoutingDomain{Name: key.Name, Namespace: key.Namespace}))).To(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &overlayv1alpha1.RoutingDomain{}))).To(BeTrue())
			}).Should(Succeed())
			Expect(k8sClient.DeleteAllOf(ctx, &v1alpha1.EVPNInstance{}, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: key.Name})).To(Succeed())
			Expect(k8sClient.DeleteAllOf(ctx, &v1alpha1.VRF{}, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: key.Name})).To(Succeed())
			Expect(k8sClient.DeleteAllOf(ctx, &v1alpha1.BGP{}, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: key.Name})).To(Succeed())
			Expect(k8sClient.DeleteAllOf(ctx, &v1alpha1.RoutingPolicy{}, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: key.Name})).To(Succeed())
			Expect(k8sClient.DeleteAllOf(ctx, &nxv1alpha1.BGPConfig{}, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: key.Name})).To(Succeed())
			for _, interfaceKey := range interfaceKeys {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &v1alpha1.Interface{Name: interfaceKey.Name, Namespace: interfaceKey.Namespace}))).To(Succeed())
			}
			for _, bgpKey := range defaultBGPKeys {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &v1alpha1.BGP{Name: bgpKey.Name, Namespace: bgpKey.Namespace}))).To(Succeed())
			}
			for _, fabricKey := range fabricKeys {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &evpnv1alpha1.Fabric{Name: fabricKey.Name, Namespace: fabricKey.Namespace}))).To(Succeed())
				Eventually(func(g Gomega) {
					g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, fabricKey, &evpnv1alpha1.Fabric{}))).To(BeTrue())
				}).Should(Succeed())
				Expect(k8sClient.DeleteAllOf(ctx, &poolv1alpha1.Claim{}, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.FabricLabel: fabricKey.Name})).To(Succeed())
				Eventually(func(g Gomega) {
					claims := &poolv1alpha1.ClaimList{}
					g.Expect(k8sClient.List(ctx, claims, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.FabricLabel: fabricKey.Name})).To(Succeed())
					g.Expect(claims.Items).To(BeEmpty())
				}).Should(Succeed())
			}
			Eventually(func(g Gomega) {
				indices := &poolv1alpha1.IndexList{}
				g.Expect(k8sClient.List(ctx, indices, client.InNamespace(key.Namespace))).To(Succeed())
				g.Expect(indices.Items).NotTo(ContainElement(HaveField("Spec.PoolRef.Name", poolKey.Name)))
			}).Should(Succeed())
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &poolv1alpha1.IndexPool{Name: poolKey.Name, Namespace: poolKey.Namespace}))).To(Succeed())
			for _, deviceKey := range deviceKeys {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &v1alpha1.Device{Name: deviceKey.Name, Namespace: deviceKey.Namespace}))).To(Succeed())
			}
		})

		It("shares one VNI and one routing context per Device across Networks", func() {
			By("Reporting an unused RoutingDomain without allocating a Claim")
			Eventually(func(g Gomega) {
				rd := &overlayv1alpha1.RoutingDomain{}
				g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
				g.Expect(controllerutil.ContainsFinalizer(rd, evpnv1alpha1.FinalizerName)).To(BeTrue())
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionFalse), HaveField("Reason", evpnv1alpha1.NoResourcesReason),
				)))
				claims := &poolv1alpha1.ClaimList{}
				g.Expect(k8sClient.List(ctx, claims, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: key.Name})).To(Succeed())
				g.Expect(claims.Items).To(BeEmpty())
			}).Should(Succeed())

			By("Attaching two Networks to the same Device and a third to another Device")
			addAttachment(deviceKey, 100)
			addAttachment(deviceKey, 101)
			device := &v1alpha1.Device{}
			Expect(k8sClient.Get(ctx, deviceKey, device)).To(Succeed())
			other := &v1alpha1.Device{
				GenerateName: "shared-routing-device-", Namespace: key.Namespace, Labels: device.Labels,
				Spec: device.Spec,
			}
			Expect(k8sClient.Create(ctx, other)).To(Succeed())
			deviceKeys = append(deviceKeys, client.ObjectKeyFromObject(other))
			addDefaultBGP(client.ObjectKeyFromObject(other), "192.0.2.11", 65000)
			addAttachment(client.ObjectKeyFromObject(other), 102)
			rd, claim := waitReady()
			fabric := &evpnv1alpha1.Fabric{}
			Expect(k8sClient.Get(ctx, fabricKey, fabric)).To(Succeed())
			vni, err := strconv.ParseInt(claim.Status.Value, 10, 32)
			Expect(err).NotTo(HaveOccurred())
			routeTarget := fmt.Sprintf("65000:%d", int64(1<<28)|vni)

			By("Checking allocation identity, pool and both owners")
			claims := &poolv1alpha1.ClaimList{}
			Expect(k8sClient.List(ctx, claims, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: rd.Name})).To(Succeed())
			Expect(claims.Items).To(HaveLen(1))
			Expect(claim.Name).To(Equal("vni-" + hash(rd)))
			Expect(claim.Spec.PoolRef).To(Equal(fabric.Spec.VNIPool))
			Expect(claim.OwnerReferences).To(ContainElement(SatisfyAll(HaveField("Kind", "RoutingDomain"), HaveField("UID", rd.UID))))
			Expect(metav1.IsControlledBy(claim, fabric)).To(BeTrue())

			By("Creating only one shared VRF and routed EVPNInstance per Device")
			vrfs := &v1alpha1.VRFList{}
			evis := &v1alpha1.EVPNInstanceList{}
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.List(ctx, vrfs, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: rd.Name})).To(Succeed())
				g.Expect(k8sClient.List(ctx, evis, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: rd.Name})).To(Succeed())
				g.Expect(vrfs.Items).To(HaveLen(2))
				g.Expect(evis.Items).To(HaveLen(2))
				for i := range vrfs.Items {
					vrf := &vrfs.Items[i]
					g.Expect(vrf.Spec.Name).To(Equal(rd.Spec.Name))
					g.Expect(vrf.Spec.RouteDistinguisher).To(Equal("Auto"))
					g.Expect(vrf.Spec.RouteTargets).To(Equal([]v1alpha1.RouteTarget{{Value: routeTarget, AddressFamilies: []v1alpha1.RouteTargetAF{v1alpha1.IPv4, v1alpha1.IPv4EVPN}, Action: v1alpha1.RouteTargetActionBoth}}))
					g.Expect(metav1.IsControlledBy(vrf, rd)).To(BeTrue())
					g.Expect(vrf.Spec.DeviceRef.Name).To(BeElementOf(device.Name, other.Name))
					g.Expect(vrf.Labels).To(HaveKeyWithValue(evpnv1alpha1.FabricLabel, fabric.Name))
				}
				for i := range evis.Items {
					evi := &evis.Items[i]
					g.Expect(evi.Spec.Type).To(Equal(v1alpha1.EVPNInstanceTypeRouted))
					g.Expect(evi.Spec.VNI).To(Equal(int32(vni)))
					g.Expect(metav1.IsControlledBy(evi, rd)).To(BeTrue())
					g.Expect(evi.Spec.VRFRef).NotTo(BeNil())
					g.Expect(vrfs.Items).To(ContainElement(SatisfyAll(HaveField("Name", evi.Spec.VRFRef.Name), HaveField("Spec.DeviceRef.Name", evi.Spec.DeviceRef.Name))))
				}
			}).Should(Succeed())

			By("Creating one VRF-scoped BGP instance redistributing connected routes per Device")
			bgps := &v1alpha1.BGPList{}
			rps := &v1alpha1.RoutingPolicyList{}
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.List(ctx, bgps, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: rd.Name})).To(Succeed())
				g.Expect(k8sClient.List(ctx, rps, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: rd.Name})).To(Succeed())
				g.Expect(bgps.Items).To(HaveLen(2))
				g.Expect(rps.Items).To(HaveLen(2))
			}).Should(Succeed())
			routerIDs := map[string]string{device.Name: "192.0.2.10", other.Name: "192.0.2.11"}
			devices := map[string]*v1alpha1.Device{
				device.Name: device,
				other.Name:  other,
			}
			for i := range bgps.Items {
				bgp := &bgps.Items[i]
				prefix := "routing-" + hash(rd, devices[bgp.Spec.DeviceRef.Name])
				Expect(bgp.Name).To(Equal(prefix + "-bgp"))
				Expect(metav1.IsControlledBy(bgp, rd)).To(BeTrue())
				Expect(bgp.Spec.VrfRef).To(Equal(&v1alpha1.LocalObjectReference{Name: prefix + "-vrf"}))
				Expect(bgp.Spec.ProviderConfigRef).To(BeNil())
				Expect(bgp.Spec.ASNumber).To(Equal(intstr.FromInt(65000)))
				Expect(bgp.Spec.RouterID).To(Equal(routerIDs[bgp.Spec.DeviceRef.Name]))
				Expect(bgp.Spec.AddressFamilies).To(Equal(&v1alpha1.BGPAddressFamilies{Ipv4Unicast: &v1alpha1.BGPUnicastAddressFamily{
					Enabled:                  true,
					RedistributeDirectRoutes: &v1alpha1.BGPRedistributeDirectRoutes{RoutingPolicyRef: v1alpha1.LocalObjectReference{Name: prefix + "-direct"}},
				}}))
			}
			for i := range rps.Items {
				rp := &rps.Items[i]
				Expect(metav1.IsControlledBy(rp, rd)).To(BeTrue())
				Expect(rp.Spec.Name).To(Equal(rp.Name))
				Expect(rp.Spec.Statements).To(Equal([]v1alpha1.PolicyStatement{{Sequence: 10, Actions: v1alpha1.PolicyActions{RouteDisposition: v1alpha1.AcceptRoute}}}))
			}

			By("Leaving Claim and routing resources untouched on repeated reconciliation")
			r := &RoutingDomainReconciler{Client: k8sManager.GetClient(), Scheme: k8sClient.Scheme()}
			resources := make([]client.Object, 0, 1+len(vrfs.Items)+len(evis.Items)+len(bgps.Items)+len(rps.Items))
			resources = append(resources, claim)
			for i := range vrfs.Items {
				resources = append(resources, &vrfs.Items[i])
			}
			for i := range evis.Items {
				resources = append(resources, &evis.Items[i])
			}
			for i := range bgps.Items {
				resources = append(resources, &bgps.Items[i])
			}
			for i := range rps.Items {
				resources = append(resources, &rps.Items[i])
			}
			versions := make([]string, len(resources))
			for i, resource := range resources {
				Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(resource), resource)).To(Succeed())
				versions[i] = resource.GetResourceVersion()
			}
			current, err := r.reconcileVNIClaim(ctx, rd, fabric)
			Expect(err).NotTo(HaveOccurred())
			Expect(current).NotTo(BeNil())
			waiting, conflicts, err := r.reconcileRoutingContext(ctx, rd, devices, fabric, uint64(vni), routeTarget)
			Expect(err).NotTo(HaveOccurred())
			Expect(waiting).To(BeEmpty())
			Expect(conflicts).To(BeEmpty())
			for i, resource := range resources {
				Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(resource), resource)).To(Succeed())
				Expect(resource.GetResourceVersion()).To(Equal(versions[i]))
			}
		})

		It("pins the VNI from the dangerously-set-vni label without allocating a Claim", func() {
			By("Creating a RoutingDomain with the VNI label set at creation time and attaching a Device")
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &overlayv1alpha1.RoutingDomain{Name: key.Name, Namespace: key.Namespace}))).To(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &overlayv1alpha1.RoutingDomain{}))).To(BeTrue())
			}).Should(Succeed())
			pinned := &overlayv1alpha1.RoutingDomain{
				GenerateName: "test-routing-domain-",
				Namespace:    key.Namespace,
				Labels:       map[string]string{evpnv1alpha1.DangerouslySetVNILabel: "12345"},
				Spec:         overlayv1alpha1.RoutingDomainSpec{Name: "TEST"},
			}
			Expect(k8sClient.Create(ctx, pinned)).To(Succeed())
			key = client.ObjectKeyFromObject(pinned)
			addAttachment(deviceKey, 100)

			By("Realizing the RoutingDomain with the pinned VNI and no Claim")
			rd := &overlayv1alpha1.RoutingDomain{}
			routeTarget := fmt.Sprintf("65000:%d", int64(1<<28)|12345)
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionTrue), HaveField("Reason", v1alpha1.ReadyReason),
				)))
				evis := &v1alpha1.EVPNInstanceList{}
				g.Expect(k8sClient.List(ctx, evis, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: rd.Name})).To(Succeed())
				g.Expect(evis.Items).To(HaveLen(1))
				g.Expect(evis.Items[0].Spec.VNI).To(Equal(int32(12345)))
				vrfs := &v1alpha1.VRFList{}
				g.Expect(k8sClient.List(ctx, vrfs, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: rd.Name})).To(Succeed())
				g.Expect(vrfs.Items).To(HaveLen(1))
				g.Expect(vrfs.Items[0].Spec.RouteTargets).To(Equal([]v1alpha1.RouteTarget{{Value: routeTarget, AddressFamilies: []v1alpha1.RouteTargetAF{v1alpha1.IPv4, v1alpha1.IPv4EVPN}, Action: v1alpha1.RouteTargetActionBoth}}))
			}).Should(Succeed())

			By("Not allocating any Claim for the pinned RoutingDomain")
			claims := &poolv1alpha1.ClaimList{}
			Expect(k8sClient.List(ctx, claims, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: rd.Name})).To(Succeed())
			Expect(claims.Items).To(BeEmpty())
		})

		It("cleans up unused routing resources and releases the VNI on deletion", func() {
			addAttachment(deviceKey, 100)
			rd, claim := waitReady()
			allocationKey := client.ObjectKey{Namespace: key.Namespace, Name: claim.Status.AllocationRef.Name}
			device := &v1alpha1.Device{}
			Expect(k8sClient.Get(ctx, deviceKey, device)).To(Succeed())
			prefix := "routing-" + hash(rd, device)
			bgpKey := client.ObjectKey{Namespace: key.Namespace, Name: prefix + "-bgp"}
			By("Holding the BGP instance with a finalizer, as the BGP controller does")
			Eventually(func(g Gomega) {
				bgp := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, bgpKey, bgp)).To(Succeed())
				controllerutil.AddFinalizer(bgp, "test.wireapi.dev/hold")
				g.Expect(k8sClient.Update(ctx, bgp)).To(Succeed())
			}).Should(Succeed())
			By("Removing the last selected Device through the attachment selector watch")
			Eventually(func(g Gomega) {
				na := &overlayv1alpha1.NetworkAttachment{}
				g.Expect(k8sClient.Get(ctx, attachmentKeys[0], na)).To(Succeed())
				na.Spec.InterfaceSelector = metav1.LabelSelector{MatchLabels: map[string]string{"never": "match"}}
				g.Expect(k8sClient.Update(ctx, na)).To(Succeed())
			}).Should(Succeed())
			By("Keeping the VRF and RoutingPolicy while the BGP instance is terminating")
			Eventually(func(g Gomega) {
				bgp := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, bgpKey, bgp)).To(Succeed())
				g.Expect(bgp.DeletionTimestamp.IsZero()).To(BeFalse())
			}).Should(Succeed())
			Consistently(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: prefix + "-vrf"}, &v1alpha1.VRF{})).To(Succeed())
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: prefix + "-direct"}, &v1alpha1.RoutingPolicy{})).To(Succeed())
			}, "2s").Should(Succeed())
			Eventually(func(g Gomega) {
				bgp := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, bgpKey, bgp)).To(Succeed())
				controllerutil.RemoveFinalizer(bgp, "test.wireapi.dev/hold")
				g.Expect(k8sClient.Update(ctx, bgp)).To(Succeed())
			}).Should(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionFalse), HaveField("Reason", evpnv1alpha1.NoResourcesReason))))
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, bgpKey, &v1alpha1.BGP{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: prefix + "-direct"}, &v1alpha1.RoutingPolicy{}))).To(BeTrue())
				vrfs := &v1alpha1.VRFList{}
				evis := &v1alpha1.EVPNInstanceList{}
				g.Expect(k8sClient.List(ctx, vrfs, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: key.Name})).To(Succeed())
				g.Expect(k8sClient.List(ctx, evis, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: key.Name})).To(Succeed())
				g.Expect(vrfs.Items).To(BeEmpty())
				g.Expect(evis.Items).To(BeEmpty())
			}).Should(Succeed())
			By("Retaining the allocation for the lifetime of the RoutingDomain")
			current := &poolv1alpha1.Claim{}
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(claim), current)).To(Succeed())
			Expect(current.UID).To(Equal(claim.UID))
			Expect(current.Status.Value).To(Equal(claim.Status.Value))
			By("Finalizing the Claim and recycling its Index when the RoutingDomain is deleted")
			Expect(k8sClient.Delete(ctx, rd)).To(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &overlayv1alpha1.RoutingDomain{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(claim), &poolv1alpha1.Claim{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, allocationKey, &poolv1alpha1.Index{}))).To(BeTrue())
			}).Should(Succeed())
		})

		It("links an NX-OS BGP instance to a BGPConfig advertising EVPN routes", func() {
			device := &v1alpha1.Device{}
			Expect(k8sClient.Get(ctx, deviceKey, device)).To(Succeed())
			nx := &v1alpha1.Device{
				GenerateName: "nx-routing-device-", Namespace: key.Namespace, Labels: device.Labels,
				Spec: v1alpha1.DeviceSpec{Provider: nxv1alpha1.GroupVersion.Group, Endpoint: device.Spec.Endpoint},
			}
			Expect(k8sClient.Create(ctx, nx)).To(Succeed())
			nxKey := client.ObjectKeyFromObject(nx)
			deviceKeys = append(deviceKeys, nxKey)
			addDefaultBGP(nxKey, "192.0.2.12", 65000)
			addAttachment(nxKey, 100)
			rd, _ := waitReady()
			name := "routing-" + hash(rd, nx) + "-bgp"
			Eventually(func(g Gomega) {
				cfg := &nxv1alpha1.BGPConfig{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: name}, cfg)).To(Succeed())
				g.Expect(metav1.IsControlledBy(cfg, rd)).To(BeTrue())
				g.Expect(cfg.Spec.AddressFamilies.Ipv4UnicastAdvertiseL2vpnEvpn()).To(BeTrue())
				bgp := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: name}, bgp)).To(Succeed())
				g.Expect(bgp.Spec.ProviderConfigRef).To(Equal(&v1alpha1.TypedLocalObjectReference{
					APIVersion: nxv1alpha1.GroupVersion.String(), Kind: "BGPConfig", Name: name,
				}))
			}).Should(Succeed())
		})

		It("waits for the default BGP instance and follows its router ID", func() {
			device := &v1alpha1.Device{}
			Expect(k8sClient.Get(ctx, deviceKey, device)).To(Succeed())
			pending := &v1alpha1.Device{
				GenerateName: "pending-routing-device-", Namespace: key.Namespace, Labels: device.Labels,
				Spec: device.Spec,
			}
			Expect(k8sClient.Create(ctx, pending)).To(Succeed())
			pendingKey := client.ObjectKeyFromObject(pending)
			deviceKeys = append(deviceKeys, pendingKey)
			addAttachment(pendingKey, 100)
			rd := &overlayv1alpha1.RoutingDomain{}
			prefix := ""
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionFalse),
					HaveField("Reason", v1alpha1.WaitingForDependenciesReason), HaveField("Message", ContainSubstring(pending.Name)),
				)))
				prefix = "routing-" + hash(rd, pending)
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: prefix + "-vrf"}, &v1alpha1.VRF{})).To(Succeed())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: prefix + "-bgp"}, &v1alpha1.BGP{}))).To(BeTrue())
			}).Should(Succeed())
			By("Creating the VRF BGP instance through the default BGP instance watch")
			addDefaultBGP(pendingKey, "192.0.2.13", 65001)
			waitReady()
			bgpKey := client.ObjectKey{Namespace: key.Namespace, Name: prefix + "-bgp"}
			bgp := &v1alpha1.BGP{}
			Expect(k8sClient.Get(ctx, bgpKey, bgp)).To(Succeed())
			Expect(bgp.Spec.RouterID).To(Equal("192.0.2.13"))
			Expect(bgp.Spec.ASNumber).To(Equal(intstr.FromInt(65001)))
			By("Updating the VRF BGP router ID when the default BGP router ID changes")
			Eventually(func(g Gomega) {
				def := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, defaultBGPKeys[len(defaultBGPKeys)-1], def)).To(Succeed())
				def.Spec.RouterID = "192.0.2.14"
				g.Expect(k8sClient.Update(ctx, def)).To(Succeed())
			}).Should(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, bgpKey, bgp)).To(Succeed())
				g.Expect(bgp.Spec.RouterID).To(Equal("192.0.2.14"))
			}).Should(Succeed())
		})

		It("keeps a Device with multiple default BGP instances pending and realizes the others", func() {
			device := &v1alpha1.Device{}
			Expect(k8sClient.Get(ctx, deviceKey, device)).To(Succeed())
			conflicting := &v1alpha1.Device{
				GenerateName: "conflicting-routing-device-", Namespace: key.Namespace, Labels: device.Labels,
				Spec: device.Spec,
			}
			Expect(k8sClient.Create(ctx, conflicting)).To(Succeed())
			conflictingKey := client.ObjectKeyFromObject(conflicting)
			deviceKeys = append(deviceKeys, conflictingKey)
			addDefaultBGP(conflictingKey, "192.0.2.15", 65000)
			addDefaultBGP(conflictingKey, "192.0.2.16", 65000)
			addAttachment(deviceKey, 100)
			addAttachment(conflictingKey, 101)
			rd := &overlayv1alpha1.RoutingDomain{}
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionFalse),
					HaveField("Reason", v1alpha1.ErrorReason), HaveField("Message", ContainSubstring(conflicting.Name)),
				)))
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: "routing-" + hash(rd, device) + "-bgp"}, &v1alpha1.BGP{})).To(Succeed())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: "routing-" + hash(rd, conflicting) + "-bgp"}, &v1alpha1.BGP{}))).To(BeTrue())
			}).Should(Succeed())
		})

		It("deletes the VRF BGP instance before the VRF on deletion", func() {
			addAttachment(deviceKey, 100)
			rd, _ := waitReady()
			device := &v1alpha1.Device{}
			Expect(k8sClient.Get(ctx, deviceKey, device)).To(Succeed())
			prefix := "routing-" + hash(rd, device)
			bgpKey := client.ObjectKey{Namespace: key.Namespace, Name: prefix + "-bgp"}
			vrfKey := client.ObjectKey{Namespace: key.Namespace, Name: prefix + "-vrf"}
			By("Holding the BGP instance with a finalizer, as the BGP controller does")
			Eventually(func(g Gomega) {
				bgp := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, bgpKey, bgp)).To(Succeed())
				controllerutil.AddFinalizer(bgp, "test.wireapi.dev/hold")
				g.Expect(k8sClient.Update(ctx, bgp)).To(Succeed())
			}).Should(Succeed())
			By("Deleting the RoutingDomain")
			Expect(k8sClient.Delete(ctx, rd)).To(Succeed())
			By("Deleting the BGP instance and keeping the VRF and the RoutingDomain while it is terminating")
			Eventually(func(g Gomega) {
				bgp := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, bgpKey, bgp)).To(Succeed())
				g.Expect(bgp.DeletionTimestamp.IsZero()).To(BeFalse())
			}).Should(Succeed())
			Consistently(func(g Gomega) {
				vrf := &v1alpha1.VRF{}
				g.Expect(k8sClient.Get(ctx, vrfKey, vrf)).To(Succeed())
				g.Expect(vrf.DeletionTimestamp.IsZero()).To(BeTrue())
				g.Expect(k8sClient.Get(ctx, key, &overlayv1alpha1.RoutingDomain{})).To(Succeed())
			}, "2s").Should(Succeed())
			By("Deleting the VRF and the RoutingDomain once the BGP instance is gone")
			Eventually(func(g Gomega) {
				bgp := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, bgpKey, bgp)).To(Succeed())
				controllerutil.RemoveFinalizer(bgp, "test.wireapi.dev/hold")
				g.Expect(k8sClient.Update(ctx, bgp)).To(Succeed())
			}).Should(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, bgpKey, &v1alpha1.BGP{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, vrfKey, &v1alpha1.VRF{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &overlayv1alpha1.RoutingDomain{}))).To(BeTrue())
			}).Should(Succeed())
		})

		It("releases the VNI only after the VRF is gone on deletion", func() {
			addAttachment(deviceKey, 100)
			rd, claim := waitReady()
			device := &v1alpha1.Device{}
			Expect(k8sClient.Get(ctx, deviceKey, device)).To(Succeed())
			vrfKey := client.ObjectKey{Namespace: key.Namespace, Name: "routing-" + hash(rd, device) + "-vrf"}
			By("Holding the VRF with a finalizer, as the VRF controller does")
			Eventually(func(g Gomega) {
				vrf := &v1alpha1.VRF{}
				g.Expect(k8sClient.Get(ctx, vrfKey, vrf)).To(Succeed())
				controllerutil.AddFinalizer(vrf, "test.wireapi.dev/hold")
				g.Expect(k8sClient.Update(ctx, vrf)).To(Succeed())
			}).Should(Succeed())
			By("Deleting the RoutingDomain")
			Expect(k8sClient.Delete(ctx, rd)).To(Succeed())
			By("Keeping the Claim and the RoutingDomain while the VRF is terminating")
			Eventually(func(g Gomega) {
				vrf := &v1alpha1.VRF{}
				g.Expect(k8sClient.Get(ctx, vrfKey, vrf)).To(Succeed())
				g.Expect(vrf.DeletionTimestamp.IsZero()).To(BeFalse())
			}).Should(Succeed())
			Consistently(func(g Gomega) {
				current := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(claim), current)).To(Succeed())
				g.Expect(current.DeletionTimestamp.IsZero()).To(BeTrue())
				g.Expect(k8sClient.Get(ctx, key, &overlayv1alpha1.RoutingDomain{})).To(Succeed())
			}, "2s").Should(Succeed())
			By("Releasing the Claim and the RoutingDomain once the VRF is gone")
			Eventually(func(g Gomega) {
				vrf := &v1alpha1.VRF{}
				g.Expect(k8sClient.Get(ctx, vrfKey, vrf)).To(Succeed())
				controllerutil.RemoveFinalizer(vrf, "test.wireapi.dev/hold")
				g.Expect(k8sClient.Update(ctx, vrf)).To(Succeed())
			}).Should(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, vrfKey, &v1alpha1.VRF{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(claim), &poolv1alpha1.Claim{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &overlayv1alpha1.RoutingDomain{}))).To(BeTrue())
			}).Should(Succeed())
		})

		It("propagates Fabric iBGP multipath to the VRF BGP instance", func() {
			addAttachment(deviceKey, 100)
			rd, _ := waitReady()
			device := &v1alpha1.Device{}
			Expect(k8sClient.Get(ctx, deviceKey, device)).To(Succeed())
			bgpKey := client.ObjectKey{Namespace: key.Namespace, Name: "routing-" + hash(rd, device) + "-bgp"}
			setMaximumPaths := func(mp *int8) {
				Eventually(func(g Gomega) {
					fabric := &evpnv1alpha1.Fabric{}
					g.Expect(k8sClient.Get(ctx, fabricKey, fabric)).To(Succeed())
					fabric.Spec.Overlay.IBGP.MaximumPaths = mp
					g.Expect(k8sClient.Update(ctx, fabric)).To(Succeed())
				}).Should(Succeed())
			}
			By("Enabling iBGP multipath through the Fabric watch")
			setMaximumPaths(new(int8(4)))
			Eventually(func(g Gomega) {
				bgp := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, bgpKey, bgp)).To(Succeed())
				g.Expect(bgp.Spec.AddressFamilies.Ipv4Unicast.Multipath).To(Equal(&v1alpha1.BGPMultipath{
					Enabled: true, Ibgp: &v1alpha1.BGPMultipathIbgp{MaximumPaths: 4},
				}))
			}).Should(Succeed())
			By("Removing iBGP multipath when the Fabric no longer sets it")
			setMaximumPaths(nil)
			Eventually(func(g Gomega) {
				bgp := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, bgpKey, bgp)).To(Succeed())
				g.Expect(bgp.Spec.AddressFamilies.Ipv4Unicast.Multipath).To(BeNil())
			}).Should(Succeed())
		})

		It("rejects ambiguous Fabric selection and recovers after deletion", func() {
			fabric := &evpnv1alpha1.Fabric{}
			Expect(k8sClient.Get(ctx, fabricKey, fabric)).To(Succeed())
			other := addFabric(fabric.Spec.DeviceSelector)
			addAttachment(deviceKey, 100)
			Eventually(func(g Gomega) {
				rd := &overlayv1alpha1.RoutingDomain{}
				g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionFalse), HaveField("Reason", evpnv1alpha1.FabricResolutionFailedReason))))
				claims := &poolv1alpha1.ClaimList{}
				g.Expect(k8sClient.List(ctx, claims, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: key.Name})).To(Succeed())
				g.Expect(claims.Items).To(BeEmpty())
			}).Should(Succeed())
			By("Recovering through the Fabric deletion watch")
			Expect(k8sClient.Delete(ctx, other)).To(Succeed())
			waitReady()
		})

		It("preserves its VNI when selected Devices move to another Fabric", func() {
			addAttachment(deviceKey, 100)
			_, claim := waitReady()
			other := addFabric(metav1.LabelSelector{MatchLabels: map[string]string{"other-routing-fabric": key.Name}})
			By("Moving the Device without rebinding the existing Claim")
			Eventually(func(g Gomega) {
				device := &v1alpha1.Device{}
				g.Expect(k8sClient.Get(ctx, deviceKey, device)).To(Succeed())
				device.Labels = other.Spec.DeviceSelector.MatchLabels
				g.Expect(k8sClient.Update(ctx, device)).To(Succeed())
			}).Should(Succeed())
			Eventually(func(g Gomega) {
				rd := &overlayv1alpha1.RoutingDomain{}
				g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionFalse), HaveField("Reason", evpnv1alpha1.StretchedNetworkNotSupportedReason))))
				current := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(claim), current)).To(Succeed())
				g.Expect(current.UID).To(Equal(claim.UID))
				g.Expect(current.Spec).To(Equal(claim.Spec))
				g.Expect(current.OwnerReferences).To(Equal(claim.OwnerReferences))
				g.Expect(current.Status.Value).To(Equal(claim.Status.Value))
			}).Should(Succeed())
		})

		It("rejects unsupported Fabric AS numbers", func() {
			Eventually(func(g Gomega) {
				fabric := &evpnv1alpha1.Fabric{}
				g.Expect(k8sClient.Get(ctx, fabricKey, fabric)).To(Succeed())
				fabric.Spec.Overlay.IBGP.ASNumber = intstr.FromString("65536")
				g.Expect(k8sClient.Update(ctx, fabric)).To(Succeed())
			}).Should(Succeed())
			addAttachment(deviceKey, 100)
			Eventually(func(g Gomega) {
				rd := &overlayv1alpha1.RoutingDomain{}
				g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionFalse), HaveField("Reason", evpnv1alpha1.UnsupportedASNumberReason))))
			}).Should(Succeed())
		})

		It("rejects allocations outside the supported VNI range", func() {
			Eventually(func(g Gomega) {
				pool := &poolv1alpha1.IndexPool{}
				g.Expect(k8sClient.Get(ctx, poolKey, pool)).To(Succeed())
				pool.Spec.Ranges = []v1alpha1.IndexRange{{Start: 16777215, End: 16777215}}
				g.Expect(k8sClient.Update(ctx, pool)).To(Succeed())
			}).Should(Succeed())
			addAttachment(deviceKey, 100)
			Eventually(func(g Gomega) {
				rd := &overlayv1alpha1.RoutingDomain{}
				g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionFalse), HaveField("Reason", evpnv1alpha1.InvalidVNIReason))))
				evis := &v1alpha1.EVPNInstanceList{}
				g.Expect(k8sClient.List(ctx, evis, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: key.Name})).To(Succeed())
				g.Expect(evis.Items).To(BeEmpty())
			}).Should(Succeed())
		})

		It("requires fixedGlobalAdministrator for the FixedGlobalAdministratorRawVNI strategy", func() {
			original := &evpnv1alpha1.Fabric{}
			Expect(k8sClient.Get(ctx, fabricKey, original)).To(Succeed())
			fabric := &evpnv1alpha1.Fabric{GenerateName: "raw-vni-fabric-", Namespace: key.Namespace, Spec: original.Spec}
			fabric.Spec.Overlay.RouteTargetAllocation = evpnv1alpha1.FabricRouteTargetAllocationSpec{
				Strategy: evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministratorRawVNI,
			}
			Expect(k8sClient.Create(ctx, fabric)).To(MatchError(ContainSubstring("fixedGlobalAdministrator must be set when strategy is FixedGlobalAdministrator or FixedGlobalAdministratorRawVNI")))
		})

		It("derives a raw-VNI VRF route target from the Fabric strategy", func() {
			recreateFabric(evpnv1alpha1.FabricRouteTargetAllocationSpec{
				Strategy:                 evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministratorRawVNI,
				FixedGlobalAdministrator: new(int32(1)),
			})
			recreateRoutingDomain(map[string]string{evpnv1alpha1.DangerouslySetVNILabel: "501"})
			addAttachment(deviceKey, 100)
			expectVRFRouteTarget("1:501")
		})

		It("overrides the Fabric strategy with the route target strategy label and follows label changes", func() {
			recreateFabric(evpnv1alpha1.FabricRouteTargetAllocationSpec{
				Strategy:                 evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministrator,
				FixedGlobalAdministrator: new(int32(1)),
			})
			recreateRoutingDomain(map[string]string{
				evpnv1alpha1.DangerouslySetVNILabel:                 "501",
				evpnv1alpha1.DangerouslySetRouteTargetStrategyLabel: string(evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministratorRawVNI),
			})
			addAttachment(deviceKey, 100)
			expectVRFRouteTarget("1:501")

			setStrategyLabel := func(value string) {
				Eventually(func(g Gomega) {
					rd := &overlayv1alpha1.RoutingDomain{}
					g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
					rd.Labels[evpnv1alpha1.DangerouslySetRouteTargetStrategyLabel] = value
					g.Expect(k8sClient.Update(ctx, rd)).To(Succeed())
				}).Should(Succeed())
			}

			By("Rewriting the VRF route target when only the label changes")
			setStrategyLabel(string(evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministrator))
			// 268435957 = 1<<28 | 501.
			expectVRFRouteTarget("1:268435957")

			By("Rejecting an unsupported label value without touching the VRF")
			setStrategyLabel("Unsupported")
			Eventually(func(g Gomega) {
				rd := &overlayv1alpha1.RoutingDomain{}
				g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionFalse),
					HaveField("Reason", evpnv1alpha1.UnsupportedRouteTargetAllocationStrategyReason),
					HaveField("Message", ContainSubstring(evpnv1alpha1.DangerouslySetRouteTargetStrategyLabel)),
				)))
			}).Should(Succeed())
			vrfs := &v1alpha1.VRFList{}
			Expect(k8sClient.List(ctx, vrfs, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: key.Name})).To(Succeed())
			Expect(vrfs.Items).To(HaveLen(1))
			Expect(vrfs.Items[0].Spec.RouteTargets).To(ConsistOf(HaveField("Value", "1:268435957")))
		})
	})
})
