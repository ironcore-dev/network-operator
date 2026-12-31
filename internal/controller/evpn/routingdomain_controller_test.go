// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package evpn

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	nxv1alpha1 "github.com/ironcore-dev/network-operator/api/cisco/nx/v1alpha1"
	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	evpnv1alpha1 "github.com/ironcore-dev/network-operator/api/evpn/v1alpha1"
	overlayv1alpha1 "github.com/ironcore-dev/network-operator/api/overlay/v1alpha1"
	poolv1alpha1 "github.com/ironcore-dev/network-operator/api/pool/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/conditions"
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

		waitEncapsulation := func() (*overlayv1alpha1.RoutingDomain, *poolv1alpha1.Claim) {
			rd := &overlayv1alpha1.RoutingDomain{}
			claim := &poolv1alpha1.Claim{}
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", evpnv1alpha1.EncapsulationAllocatedCondition), HaveField("Status", metav1.ConditionTrue),
					HaveField("Reason", poolv1alpha1.AllocatedReason), HaveField("ObservedGeneration", rd.Generation),
				)))
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: "vni-" + hash(rd)}, claim)).To(Succeed())
				g.Expect(claim.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", poolv1alpha1.AllocatedCondition), HaveField("Status", metav1.ConditionTrue),
				)))
				g.Expect(claim.Status.Value).NotTo(BeEmpty())
				g.Expect(claim.Status.AllocationRef).NotTo(BeNil())
				vni, err := strconv.ParseInt(claim.Status.Value, 10, 32)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(rd.Status.Encapsulations).To(Equal([]overlayv1alpha1.RoutingDomainEncapsulation{{
					Type: overlayv1alpha1.RoutingDomainEncapsulationTypeVXLAN, ID: int32(vni),
				}}))
			}).Should(Succeed())
			return rd, claim
		}

		// markReady emulates the core controllers by reporting the configuration of the VRFs, EVPNInstances and
		// VRF BGP instances on the given Devices. Devices without exactly one default BGP instance have no VRF BGP instance.
		markReady := func(status metav1.ConditionStatus, deviceNames ...string) {
			Eventually(func(g Gomega) {
				vrfs := &v1alpha1.VRFList{}
				evis := &v1alpha1.EVPNInstanceList{}
				bgps := &v1alpha1.BGPList{}
				g.Expect(k8sClient.List(ctx, vrfs, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: key.Name})).To(Succeed())
				g.Expect(k8sClient.List(ctx, evis, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: key.Name})).To(Succeed())
				g.Expect(k8sClient.List(ctx, bgps, client.InNamespace(key.Namespace))).To(Succeed())
				defaultBGPs := map[string]int{}
				var vrfBGPs []*v1alpha1.BGP
				for i := range bgps.Items {
					bgp := &bgps.Items[i]
					switch {
					case bgp.Spec.VrfRef == nil:
						defaultBGPs[bgp.Spec.DeviceRef.Name]++
					case bgp.Labels[evpnv1alpha1.RoutingDomainLabel] == key.Name && slices.Contains(deviceNames, bgp.Spec.DeviceRef.Name):
						vrfBGPs = append(vrfBGPs, bgp)
					}
				}
				wantBGPs := 0
				for _, name := range deviceNames {
					if defaultBGPs[name] == 1 {
						wantBGPs++
					}
				}
				g.Expect(vrfBGPs).To(HaveLen(wantBGPs))
				var objs []interface {
					client.Object
					conditions.Setter
				}
				for i := range vrfs.Items {
					if slices.Contains(deviceNames, vrfs.Items[i].Spec.DeviceRef.Name) {
						objs = append(objs, &vrfs.Items[i])
					}
				}
				for i := range evis.Items {
					if slices.Contains(deviceNames, evis.Items[i].Spec.DeviceRef.Name) {
						objs = append(objs, &evis.Items[i])
					}
				}
				g.Expect(objs).To(HaveLen(2 * len(deviceNames)))
				for _, obj := range objs {
					conditions.Set(obj, metav1.Condition{Type: v1alpha1.ConfiguredCondition, Status: status, Reason: v1alpha1.ConfiguredReason})
					g.Expect(k8sClient.Status().Update(ctx, obj)).To(Succeed())
				}
				for _, bgp := range vrfBGPs {
					conditions.Set(bgp, metav1.Condition{Type: v1alpha1.ConfiguredCondition, Status: status, Reason: v1alpha1.ConfiguredReason})
					g.Expect(k8sClient.Status().Update(ctx, bgp)).To(Succeed())
				}
			}).Should(Succeed())
		}

		// markBGPConfigured emulates the BGP controller by reporting the configuration of the VRF BGP instance on the given Device.
		markBGPConfigured := func(status metav1.ConditionStatus, deviceName string) {
			Eventually(func(g Gomega) {
				bgps := &v1alpha1.BGPList{}
				g.Expect(k8sClient.List(ctx, bgps, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: key.Name})).To(Succeed())
				found := 0
				for i := range bgps.Items {
					bgp := &bgps.Items[i]
					if bgp.Spec.DeviceRef.Name != deviceName {
						continue
					}
					found++
					conditions.Set(bgp, metav1.Condition{Type: v1alpha1.ConfiguredCondition, Status: status, Reason: v1alpha1.ConfiguredReason})
					g.Expect(k8sClient.Status().Update(ctx, bgp)).To(Succeed())
				}
				g.Expect(found).To(Equal(1))
			}).Should(Succeed())
		}

		waitReady := func(deviceNames ...string) (*overlayv1alpha1.RoutingDomain, *poolv1alpha1.Claim) {
			rd, claim := waitEncapsulation()
			markReady(metav1.ConditionTrue, deviceNames...)
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionTrue),
					HaveField("Reason", v1alpha1.ReadyReason), HaveField("ObservedGeneration", rd.Generation),
				)))
				g.Expect(rd.Status.DeviceCount).To(Equal(&overlayv1alpha1.DeviceCounts{Realized: int32(len(deviceNames)), Total: int32(len(deviceNames))}))
			}).Should(Succeed())
			return rd, claim
		}

		addFabric := func(selector metav1.LabelSelector, mutate ...func(*evpnv1alpha1.FabricSpec)) *evpnv1alpha1.Fabric {
			original := &evpnv1alpha1.Fabric{}
			Expect(k8sClient.Get(ctx, fabricKey, original)).To(Succeed())
			fabric := &evpnv1alpha1.Fabric{
				GenerateName: "other-routing-fabric-", Namespace: key.Namespace,
				Spec: original.Spec,
			}
			fabric.Spec.DeviceSelector = selector
			for _, f := range mutate {
				f(&fabric.Spec)
			}
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
			fabricKeys = append(fabricKeys, client.ObjectKeyFromObject(fabric))
			return fabric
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
				// Envtest has no garbage collector; delete the Fabric-owned loopback Claims.
				Expect(k8sClient.DeleteAllOf(ctx, &poolv1alpha1.Claim{}, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.FabricLabel: fabricKey.Name})).To(Succeed())
				Eventually(func(g Gomega) {
					claims := &poolv1alpha1.ClaimList{}
					g.Expect(k8sClient.List(ctx, claims, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.FabricLabel: fabricKey.Name})).To(Succeed())
					g.Expect(claims.Items).To(BeEmpty())
				}).Should(Succeed())
			}
			// The Network and RoutingDomain finalizers deleted their Claims; Claim finalization recycles the Index allocations.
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
				g.Expect(rd.Status.Conditions).To(ContainElements(
					SatisfyAll(HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionFalse)),
					SatisfyAll(HaveField("Type", evpnv1alpha1.EncapsulationAllocatedCondition), HaveField("Status", metav1.ConditionFalse), HaveField("Reason", evpnv1alpha1.NoResourcesReason)),
					SatisfyAll(HaveField("Type", evpnv1alpha1.RealizedCondition), HaveField("Status", metav1.ConditionFalse), HaveField("Reason", evpnv1alpha1.NoResourcesReason)),
				))
				g.Expect(rd.Status.Encapsulations).To(BeNil())
				g.Expect(rd.Status.NetworkCount).To(BeZero())
				g.Expect(rd.Status.DeviceCount).To(Equal(&overlayv1alpha1.DeviceCounts{}))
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

			By("Waiting for the VRFs and EVPNInstances to become ready after the encapsulation is allocated")
			rd, _ := waitEncapsulation()
			Expect(rd.Status.NetworkCount).To(Equal(int32(3)))
			Expect(rd.Status.DeviceCount).To(Equal(&overlayv1alpha1.DeviceCounts{Realized: 0, Total: 2}))
			Expect(rd.Status.Conditions).To(ContainElements(
				SatisfyAll(HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionFalse)),
				SatisfyAll(HaveField("Type", evpnv1alpha1.RealizedCondition), HaveField("Status", metav1.ConditionFalse), HaveField("Reason", v1alpha1.WaitingForDependenciesReason)),
			))

			By("Reporting partial realization once one Device is ready")
			markReady(metav1.ConditionTrue, device.Name)
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
				g.Expect(rd.Status.DeviceCount).To(Equal(&overlayv1alpha1.DeviceCounts{Realized: 1, Total: 2}))
				g.Expect(rd.Status.Conditions).To(ContainElements(
					SatisfyAll(HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionTrue)),
					SatisfyAll(HaveField("Type", evpnv1alpha1.RealizedCondition), HaveField("Status", metav1.ConditionTrue), HaveField("Message", "Realized on 1 of 2 Devices")),
				))
			}).Should(Succeed())
			rd, claim := waitReady(device.Name, other.Name)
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
			Expect(claim.OwnerReferences).To(ContainElement(SatisfyAll(HaveField("UID", fabric.UID), HaveField("Controller", BeNil()))))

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
			current, err := r.reconcileVNIClaim(ctx, rd, []*evpnv1alpha1.Fabric{fabric})
			Expect(err).NotTo(HaveOccurred())
			Expect(current).NotTo(BeNil())
			fabrics := map[string]*evpnv1alpha1.Fabric{device.Name: fabric, other.Name: fabric}
			routeTargets := map[string]string{device.Name: routeTarget, other.Name: routeTarget}
			realized, waiting, conflicts, err := r.reconcileRoutingContext(ctx, rd, devices, fabrics, uint64(vni), routeTargets)
			Expect(err).NotTo(HaveOccurred())
			Expect(realized).To(Equal(2))
			Expect(waiting).To(BeEmpty())
			Expect(conflicts).To(BeEmpty())
			for i, resource := range resources {
				Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(resource), resource)).To(Succeed())
				Expect(resource.GetResourceVersion()).To(Equal(versions[i]))
			}

			By("Decrementing the Device count once a Device is no longer ready")
			markReady(metav1.ConditionFalse, other.Name)
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
				g.Expect(rd.Status.DeviceCount).To(Equal(&overlayv1alpha1.DeviceCounts{Realized: 1, Total: 2}))
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", evpnv1alpha1.RealizedCondition), HaveField("Status", metav1.ConditionTrue), HaveField("Message", "Realized on 1 of 2 Devices"),
				)))
			}).Should(Succeed())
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
					HaveField("Type", evpnv1alpha1.EncapsulationAllocatedCondition), HaveField("Status", metav1.ConditionTrue),
					HaveField("Message", fmt.Sprintf("Using VNI 12345 pinned via label %q", evpnv1alpha1.DangerouslySetVNILabel)),
				)))
				g.Expect(rd.Status.Encapsulations).To(Equal([]overlayv1alpha1.RoutingDomainEncapsulation{{
					Type: overlayv1alpha1.RoutingDomainEncapsulationTypeVXLAN, ID: 12345,
				}}))
				evis := &v1alpha1.EVPNInstanceList{}
				g.Expect(k8sClient.List(ctx, evis, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: rd.Name})).To(Succeed())
				g.Expect(evis.Items).To(HaveLen(1))
				g.Expect(evis.Items[0].Spec.VNI).To(Equal(int32(12345)))
				vrfs := &v1alpha1.VRFList{}
				g.Expect(k8sClient.List(ctx, vrfs, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: rd.Name})).To(Succeed())
				g.Expect(vrfs.Items).To(HaveLen(1))
				g.Expect(vrfs.Items[0].Spec.RouteTargets).To(Equal([]v1alpha1.RouteTarget{{Value: routeTarget, AddressFamilies: []v1alpha1.RouteTargetAF{v1alpha1.IPv4, v1alpha1.IPv4EVPN}, Action: v1alpha1.RouteTargetActionBoth}}))
			}).Should(Succeed())
			markReady(metav1.ConditionTrue, deviceKey.Name)
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionTrue), HaveField("Reason", v1alpha1.ReadyReason),
				)))
				g.Expect(rd.Status.DeviceCount).To(Equal(&overlayv1alpha1.DeviceCounts{Realized: 1, Total: 1}))
			}).Should(Succeed())

			By("Not allocating any Claim for the pinned RoutingDomain")
			claims := &poolv1alpha1.ClaimList{}
			Expect(k8sClient.List(ctx, claims, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: rd.Name})).To(Succeed())
			Expect(claims.Items).To(BeEmpty())
		})

		It("cleans up unused routing resources and releases the VNI on deletion", func() {
			addAttachment(deviceKey, 100)
			rd, claim := waitReady(deviceKey.Name)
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
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(HaveField("Type", evpnv1alpha1.RealizedCondition), HaveField("Status", metav1.ConditionFalse), HaveField("Reason", evpnv1alpha1.NoResourcesReason))))
				g.Expect(rd.Status.Encapsulations).To(BeNil())
				g.Expect(rd.Status.NetworkCount).To(Equal(int32(1)))
				g.Expect(rd.Status.DeviceCount).To(Equal(&overlayv1alpha1.DeviceCounts{}))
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
			rd, _ := waitReady(nxKey.Name)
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
					HaveField("Type", evpnv1alpha1.RealizedCondition), HaveField("Status", metav1.ConditionFalse),
					HaveField("Reason", v1alpha1.WaitingForDependenciesReason), HaveField("Message", ContainSubstring(pending.Name)),
				)))
				prefix = "routing-" + hash(rd, pending)
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: prefix + "-vrf"}, &v1alpha1.VRF{})).To(Succeed())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: prefix + "-bgp"}, &v1alpha1.BGP{}))).To(BeTrue())
			}).Should(Succeed())
			By("Creating the VRF BGP instance through the default BGP instance watch")
			addDefaultBGP(pendingKey, "192.0.2.13", 65001)
			waitReady(pendingKey.Name)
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
					HaveField("Type", evpnv1alpha1.RealizedCondition), HaveField("Status", metav1.ConditionFalse),
					HaveField("Reason", v1alpha1.WaitingForDependenciesReason), HaveField("Message", ContainSubstring(conflicting.Name)),
				)))
				g.Expect(rd.Status.DeviceCount).To(Equal(&overlayv1alpha1.DeviceCounts{Realized: 0, Total: 2}))
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: "routing-" + hash(rd, device) + "-bgp"}, &v1alpha1.BGP{})).To(Succeed())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: "routing-" + hash(rd, conflicting) + "-bgp"}, &v1alpha1.BGP{}))).To(BeTrue())
			}).Should(Succeed())
			By("Counting only the Devices with a single default BGP instance as realized")
			markReady(metav1.ConditionTrue, device.Name, conflicting.Name)
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
				g.Expect(rd.Status.DeviceCount).To(Equal(&overlayv1alpha1.DeviceCounts{Realized: 1, Total: 2}))
				g.Expect(rd.Status.Conditions).To(ContainElements(
					SatisfyAll(HaveField("Type", evpnv1alpha1.RealizedCondition), HaveField("Status", metav1.ConditionTrue), HaveField("Message", ContainSubstring("multiple default BGP instances on Devices: "+conflicting.Name))),
					SatisfyAll(HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionTrue)),
				))
			}).Should(Succeed())
		})

		It("deletes the VRF BGP instance before the VRF on deletion", func() {
			addAttachment(deviceKey, 100)
			rd, _ := waitReady(deviceKey.Name)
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
			rd, claim := waitReady(deviceKey.Name)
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

		It("counts a Device as realized only once its VRF BGP instance is configured", func() {
			addAttachment(deviceKey, 100)
			waitReady(deviceKey.Name)
			By("Reporting the Device as not realized while its VRF BGP instance is not configured")
			markBGPConfigured(metav1.ConditionFalse, deviceKey.Name)
			Eventually(func(g Gomega) {
				rd := &overlayv1alpha1.RoutingDomain{}
				g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
				g.Expect(rd.Status.DeviceCount).To(Equal(&overlayv1alpha1.DeviceCounts{Realized: 0, Total: 1}))
				g.Expect(rd.Status.Conditions).To(ContainElements(
					SatisfyAll(HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionFalse)),
					SatisfyAll(HaveField("Type", evpnv1alpha1.RealizedCondition), HaveField("Status", metav1.ConditionFalse), HaveField("Reason", v1alpha1.WaitingForDependenciesReason)),
				))
			}).Should(Succeed())
			By("Realizing the Device once its VRF BGP instance is configured")
			markBGPConfigured(metav1.ConditionTrue, deviceKey.Name)
			Eventually(func(g Gomega) {
				rd := &overlayv1alpha1.RoutingDomain{}
				g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
				g.Expect(rd.Status.DeviceCount).To(Equal(&overlayv1alpha1.DeviceCounts{Realized: 1, Total: 1}))
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionTrue))))
			}).Should(Succeed())
		})

		It("propagates Fabric iBGP multipath to the VRF BGP instance", func() {
			addAttachment(deviceKey, 100)
			rd, _ := waitReady(deviceKey.Name)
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
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(HaveField("Type", evpnv1alpha1.EncapsulationAllocatedCondition), HaveField("Status", metav1.ConditionFalse), HaveField("Reason", evpnv1alpha1.FabricResolutionFailedReason))))
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(HaveField("Type", evpnv1alpha1.RealizedCondition), HaveField("Status", metav1.ConditionFalse), HaveField("Message", "Waiting for encapsulation allocation"))))
				g.Expect(rd.Status.Encapsulations).To(BeNil())
				claims := &poolv1alpha1.ClaimList{}
				g.Expect(k8sClient.List(ctx, claims, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: key.Name})).To(Succeed())
				g.Expect(claims.Items).To(BeEmpty())
			}).Should(Succeed())
			By("Recovering through the Fabric deletion watch")
			Expect(k8sClient.Delete(ctx, other)).To(Succeed())
			waitReady(deviceKey.Name)
		})

		It("preserves its VNI when selected Devices move to another Fabric", func() {
			addAttachment(deviceKey, 100)
			_, claim := waitReady(deviceKey.Name)
			other := addFabric(metav1.LabelSelector{MatchLabels: map[string]string{"other-routing-fabric": key.Name}})
			By("Moving the Device and handing the existing Claim over to the other Fabric")
			Eventually(func(g Gomega) {
				device := &v1alpha1.Device{}
				g.Expect(k8sClient.Get(ctx, deviceKey, device)).To(Succeed())
				device.Labels = other.Spec.DeviceSelector.MatchLabels
				g.Expect(k8sClient.Update(ctx, device)).To(Succeed())
			}).Should(Succeed())
			rd := &overlayv1alpha1.RoutingDomain{}
			Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
				g.Expect(rd.Status.Conditions).To(ContainElements(
					SatisfyAll(HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionTrue), HaveField("Reason", v1alpha1.ReadyReason)),
					SatisfyAll(HaveField("Type", evpnv1alpha1.EncapsulationAllocatedCondition), HaveField("Status", metav1.ConditionTrue)),
					SatisfyAll(HaveField("Type", evpnv1alpha1.RealizedCondition), HaveField("Status", metav1.ConditionTrue)),
				))
				current := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(claim), current)).To(Succeed())
				g.Expect(current.UID).To(Equal(claim.UID))
				g.Expect(current.Spec).To(Equal(claim.Spec))
				g.Expect(current.Status.Value).To(Equal(claim.Status.Value))
				g.Expect(current.OwnerReferences).To(ContainElement(SatisfyAll(HaveField("Kind", "RoutingDomain"), HaveField("UID", rd.UID))))
				var fabricRefs []metav1.OwnerReference
				g.Expect(current.OwnerReferences).To(ContainElement(HaveField("Kind", "Fabric"), &fabricRefs))
				g.Expect(fabricRefs).To(HaveExactElements(SatisfyAll(HaveField("UID", other.UID), HaveField("Controller", BeNil()))))
			}).Should(Succeed())
		})

		// addDevice creates a Device with the given labels.
		addDevice := func(labels map[string]string) client.ObjectKey {
			device := &v1alpha1.Device{
				GenerateName: "routing-device-", Namespace: key.Namespace, Labels: labels,
				Spec: v1alpha1.DeviceSpec{Provider: "test-provider", Endpoint: v1alpha1.Endpoint{Address: "192.0.2.2:9339"}},
			}
			Expect(k8sClient.Create(ctx, device)).To(Succeed())
			deviceKeys = append(deviceKeys, client.ObjectKeyFromObject(device))
			return client.ObjectKeyFromObject(device)
		}

		It("reconciles Networks spanning two Fabrics", func() {
			fabric := &evpnv1alpha1.Fabric{}
			Expect(k8sClient.Get(ctx, fabricKey, fabric)).To(Succeed())
			other := addFabric(metav1.LabelSelector{MatchLabels: map[string]string{"other-routing-fabric": key.Name}}, func(spec *evpnv1alpha1.FabricSpec) {
				spec.Overlay.IBGP.ASNumber = intstr.FromInt(65001)
			})
			otherDeviceKey := addDevice(other.Spec.DeviceSelector.MatchLabels)
			addDefaultBGP(otherDeviceKey, "192.0.2.11", 65001)
			addAttachment(deviceKey, 100)
			addAttachment(otherDeviceKey, 101)
			rd, claim := waitReady(deviceKey.Name, otherDeviceKey.Name)
			vni, err := strconv.ParseInt(claim.Status.Value, 10, 32)
			Expect(err).NotTo(HaveOccurred())

			By("Owning the Claim by the RoutingDomain and both Fabrics")
			Expect(claim.OwnerReferences).To(ContainElement(SatisfyAll(HaveField("Kind", "RoutingDomain"), HaveField("UID", rd.UID))))
			fabrics := []*evpnv1alpha1.Fabric{fabric, other}
			slices.SortFunc(fabrics, func(a, b *evpnv1alpha1.Fabric) int { return cmp.Compare(a.Name, b.Name) })
			var fabricRefs []metav1.OwnerReference
			Expect(claim.OwnerReferences).To(ContainElement(HaveField("Kind", "Fabric"), &fabricRefs))
			Expect(fabricRefs).To(HaveExactElements(
				SatisfyAll(HaveField("UID", fabrics[0].UID), HaveField("Controller", BeNil())),
				SatisfyAll(HaveField("UID", fabrics[1].UID), HaveField("Controller", BeNil())),
			))

			By("Labeling each Device's VRF with its own Fabric and deriving route targets from its ASN")
			wantFabric := map[string]string{deviceKey.Name: fabric.Name, otherDeviceKey.Name: other.Name}
			wantRouteTarget := map[string]string{
				deviceKey.Name:      fmt.Sprintf("65000:%d", int64(1<<28)|vni),
				otherDeviceKey.Name: fmt.Sprintf("65001:%d", int64(1<<28)|vni),
			}
			vrfs := &v1alpha1.VRFList{}
			Expect(k8sClient.List(ctx, vrfs, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: rd.Name})).To(Succeed())
			Expect(vrfs.Items).To(HaveLen(2))
			for i := range vrfs.Items {
				vrf := &vrfs.Items[i]
				Expect(vrf.Labels).To(HaveKeyWithValue(evpnv1alpha1.FabricLabel, wantFabric[vrf.Spec.DeviceRef.Name]))
				Expect(vrf.Spec.RouteTargets).To(HaveExactElements(HaveField("Value", wantRouteTarget[vrf.Spec.DeviceRef.Name])))
			}
		})

		It("reports a FabricConflict for Fabrics with different VNI pools", func() {
			By("Attaching a Device that does not yet resolve to a Fabric")
			labels := map[string]string{"other-routing-fabric": key.Name}
			otherDeviceKey := addDevice(labels)
			addAttachment(otherDeviceKey, 101)
			addAttachment(deviceKey, 100)
			Eventually(func(g Gomega) {
				rd := &overlayv1alpha1.RoutingDomain{}
				g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(HaveField("Type", evpnv1alpha1.EncapsulationAllocatedCondition), HaveField("Status", metav1.ConditionFalse), HaveField("Reason", evpnv1alpha1.FabricResolutionFailedReason))))
			}).Should(Succeed())

			By("Adding a Fabric with another VNI pool for that Device")
			addFabric(metav1.LabelSelector{MatchLabels: labels}, func(spec *evpnv1alpha1.FabricSpec) {
				spec.VNIPool.Name = "other-vni-pool"
			})
			Eventually(func(g Gomega) {
				rd := &overlayv1alpha1.RoutingDomain{}
				g.Expect(k8sClient.Get(ctx, key, rd)).To(Succeed())
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(HaveField("Type", evpnv1alpha1.EncapsulationAllocatedCondition), HaveField("Status", metav1.ConditionFalse), HaveField("Reason", evpnv1alpha1.FabricConflictReason))))
			}).Should(Succeed())
			Consistently(func(g Gomega) {
				claims := &poolv1alpha1.ClaimList{}
				g.Expect(k8sClient.List(ctx, claims, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: key.Name})).To(Succeed())
				g.Expect(claims.Items).To(BeEmpty())
				vrfs := &v1alpha1.VRFList{}
				g.Expect(k8sClient.List(ctx, vrfs, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: key.Name})).To(Succeed())
				g.Expect(vrfs.Items).To(BeEmpty())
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
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(HaveField("Type", evpnv1alpha1.EncapsulationAllocatedCondition), HaveField("Status", metav1.ConditionFalse), HaveField("Reason", evpnv1alpha1.UnsupportedASNumberReason))))
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(HaveField("Type", evpnv1alpha1.RealizedCondition), HaveField("Status", metav1.ConditionFalse), HaveField("Message", "Waiting for encapsulation allocation"))))
				g.Expect(rd.Status.Encapsulations).To(BeNil())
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
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(HaveField("Type", evpnv1alpha1.EncapsulationAllocatedCondition), HaveField("Status", metav1.ConditionFalse), HaveField("Reason", evpnv1alpha1.InvalidVNIReason))))
				g.Expect(rd.Status.Conditions).To(ContainElement(SatisfyAll(HaveField("Type", evpnv1alpha1.RealizedCondition), HaveField("Status", metav1.ConditionFalse), HaveField("Message", "Waiting for encapsulation allocation"))))
				g.Expect(rd.Status.Encapsulations).To(BeNil())
				evis := &v1alpha1.EVPNInstanceList{}
				g.Expect(k8sClient.List(ctx, evis, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: key.Name})).To(Succeed())
				g.Expect(evis.Items).To(BeEmpty())
			}).Should(Succeed())
		})
	})

	Context("When the encapsulation cannot be resolved due to a transient error", func() {
		It("keeps the last observed encapsulation and realization", func() {
			rd := &overlayv1alpha1.RoutingDomain{Name: "rd", Namespace: metav1.NamespaceDefault, UID: "rd"}
			objects := []client.Object{
				&v1alpha1.Device{Name: "leaf", Namespace: rd.Namespace},
				&v1alpha1.Interface{Name: "eth1", Namespace: rd.Namespace, Labels: map[string]string{"attach": "rd"}, Spec: v1alpha1.InterfaceSpec{DeviceRef: v1alpha1.LocalObjectReference{Name: "leaf"}}},
				&overlayv1alpha1.Network{Name: "net", Namespace: rd.Namespace, Spec: overlayv1alpha1.NetworkSpec{RoutingDomainRef: &v1alpha1.LocalObjectReference{Name: rd.Name}}},
				&overlayv1alpha1.NetworkAttachment{Name: "na", Namespace: rd.Namespace, Spec: overlayv1alpha1.NetworkAttachmentSpec{
					NetworkRef:        v1alpha1.LocalObjectReference{Name: "net"},
					InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"attach": "rd"}},
				}},
			}
			// Envtest cannot inject transient API errors, so a fake client fails listing Fabrics.
			c := fake.NewClientBuilder().WithScheme(k8sClient.Scheme()).WithObjects(objects...).
				WithIndex(&overlayv1alpha1.Network{}, networkRoutingDomainRefIndexKey, func(obj client.Object) []string {
					return []string{obj.(*overlayv1alpha1.Network).Spec.RoutingDomainRef.Name}
				}).
				WithIndex(&overlayv1alpha1.NetworkAttachment{}, networkAttachmentNetworkRefKey, func(obj client.Object) []string {
					return []string{obj.(*overlayv1alpha1.NetworkAttachment).Spec.NetworkRef.Name}
				}).
				WithInterceptorFuncs(interceptor.Funcs{List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
					if _, ok := list.(*evpnv1alpha1.FabricList); ok {
						return apierrors.NewServiceUnavailable("unavailable")
					}
					return c.List(ctx, list, opts...)
				}}).Build()
			r := &RoutingDomainReconciler{Client: c, Scheme: c.Scheme()}

			rd.Status.Encapsulations = []overlayv1alpha1.RoutingDomainEncapsulation{{Type: overlayv1alpha1.RoutingDomainEncapsulationTypeVXLAN, ID: 50000}}
			rd.Status.DeviceCount = &overlayv1alpha1.DeviceCounts{Realized: 1, Total: 1}
			conditions.Set(rd, metav1.Condition{Type: evpnv1alpha1.EncapsulationAllocatedCondition, Status: metav1.ConditionTrue, Reason: poolv1alpha1.AllocatedReason})
			conditions.Set(rd, metav1.Condition{Type: evpnv1alpha1.RealizedCondition, Status: metav1.ConditionTrue, Reason: evpnv1alpha1.RealizedReason})
			conditions.RecomputeReady(rd)
			want := rd.Status.DeepCopy()
			want.NetworkCount = 1

			err := r.reconcile(ctx, rd)
			Expect(apierrors.IsServiceUnavailable(err)).To(BeTrue())
			Expect(rd.Status).To(Equal(*want))
		})
	})

	Context("When stretching a RoutingDomain across interconnected Fabrics", func() {
		type l3Site struct {
			fabric *evpnv1alpha1.Fabric
			ic     *evpnv1alpha1.Interconnect
			leaf   *v1alpha1.Device
			hostIf *v1alpha1.Interface
			bgws   []*v1alpha1.Device
			dcis   []*v1alpha1.Interface
		}

		// setupTwoSite creates two NX-OS Fabrics with shared VNI/site pools, 1 leaf + 2 BGWs per site,
		// and optionally an Interconnect per site. Interconnects are left non-Ready (only holding their
		// <fabric>-site-id Claim) to verify active-Interconnect gating.
		setupTwoSite := func(createIC1, createIC2 bool) (string, *l3Site, *l3Site) {
			nsObj := &corev1.Namespace{GenerateName: "l3-stretch-"}
			Expect(k8sClient.Create(ctx, nsObj)).To(Succeed())
			ns := nsObj.Name

			vniPool := &poolv1alpha1.IndexPool{
				GenerateName: "vni-pool-",
				Namespace:    ns,
				Spec:         poolv1alpha1.IndexPoolSpec{Ranges: []v1alpha1.IndexRange{v1alpha1.MustParseIndexRange("30000..30100")}},
			}
			Expect(k8sClient.Create(ctx, vniPool)).To(Succeed())

			sitePool := &poolv1alpha1.IndexPool{
				GenerateName: "site-pool-",
				Namespace:    ns,
				Spec:         poolv1alpha1.IndexPoolSpec{Ranges: []v1alpha1.IndexRange{{Start: 1, End: 100}}},
			}
			Expect(k8sClient.Create(ctx, sitePool)).To(Succeed())

			createSite := func(zone string, asn int, loSubnet, vipSubnet, dciBase string, loOctet int, withIC bool) *l3Site {
				s := &l3Site{}
				loPool := &poolv1alpha1.IPAddressPool{
					GenerateName: zone + "-lo-",
					Namespace:    ns,
					Spec:         poolv1alpha1.IPAddressPoolSpec{Prefixes: []v1alpha1.IPPrefix{v1alpha1.MustParsePrefix(loSubnet)}},
				}
				Expect(k8sClient.Create(ctx, loPool)).To(Succeed())

				vipPool := &poolv1alpha1.IPAddressPool{
					GenerateName: zone + "-vip-",
					Namespace:    ns,
					Spec:         poolv1alpha1.IPAddressPoolSpec{Prefixes: []v1alpha1.IPPrefix{v1alpha1.MustParsePrefix(vipSubnet)}},
				}
				Expect(k8sClient.Create(ctx, vipPool)).To(Succeed())

				fabric := &evpnv1alpha1.Fabric{
					Name:      "fabric-" + zone,
					Namespace: ns,
					Spec: evpnv1alpha1.FabricSpec{
						DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"site": zone}},
						Loopbacks:      evpnv1alpha1.FabricLoopbacksSpec{IPAddressPoolRef: v1alpha1.LocalObjectReference{Name: loPool.Name}},
						Underlay: evpnv1alpha1.FabricUnderlaySpec{
							Protocol:          evpnv1alpha1.UnderlayProtocolOSPF,
							InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"site": zone, "role": "uplink"}},
							LoopbackSelector: &metav1.LabelSelector{
								MatchExpressions: []metav1.LabelSelectorRequirement{{
									Key:      evpnv1alpha1.InterconnectLabel,
									Operator: metav1.LabelSelectorOpExists,
								}},
							},
							Addressing: evpnv1alpha1.FabricUnderlayAddressingSpec{Unnumbered: true},
						},
						Overlay: evpnv1alpha1.FabricOverlaySpec{
							Protocol: evpnv1alpha1.OverlayProtocolIBGP,
							IBGP: &evpnv1alpha1.FabricIBGPSpec{
								ASNumber: intstr.FromInt(asn),
								RouteReflectors: []evpnv1alpha1.RouteReflectorGroup{{
									Name:                 "rr",
									DeviceSelector:       metav1.LabelSelector{MatchLabels: map[string]string{"never": "match"}},
									ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"never": "match"}},
								}},
							},
							RouteTargetAllocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
								Strategy: evpnv1alpha1.RouteTargetAllocationStrategyASNDerived,
							},
						},
						BUM: evpnv1alpha1.FabricBUMSpec{
							Type:                  evpnv1alpha1.BUMTypeMulticast,
							DefaultMulticastGroup: new(v1alpha1.MustParsePrefix("239.1.1.1/32")),
							PIM: &evpnv1alpha1.FabricPIMSpec{
								AnycastRendezvousPoints: []evpnv1alpha1.AnycastRendezvousPoint{{
									Name:                 "rp",
									MulticastGroups:      []v1alpha1.IPPrefix{v1alpha1.MustParsePrefix("239.0.0.0/8")},
									DeviceSelector:       metav1.LabelSelector{MatchLabels: map[string]string{"never": "match"}},
									ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"never": "match"}},
								}},
							},
						},
						VTEP: evpnv1alpha1.FabricVTEPSpec{
							DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"site": zone}},
						},
						VNIPool: v1alpha1.TypedLocalObjectReference{
							APIVersion: poolv1alpha1.GroupVersion.String(),
							Kind:       "IndexPool",
							Name:       vniPool.Name,
						},
					},
				}
				Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
				s.fabric = fabric

				leaf := &v1alpha1.Device{
					Name:      zone + "-leaf",
					Namespace: ns,
					Labels:    map[string]string{"site": zone},
					Spec: v1alpha1.DeviceSpec{
						Provider: nxv1alpha1.GroupVersion.Group,
						Endpoint: v1alpha1.Endpoint{Address: fmt.Sprintf("192.0.2.%d:9339", 100+loOctet)},
					},
				}
				Expect(k8sClient.Create(ctx, leaf)).To(Succeed())
				s.leaf = leaf

				hostIf := &v1alpha1.Interface{
					Name:      zone + "-leaf-host",
					Namespace: ns,
					Labels:    map[string]string{"site": zone, "tenant": "l3"},
					Spec: v1alpha1.InterfaceSpec{
						DeviceRef:  v1alpha1.LocalObjectReference{Name: leaf.Name},
						Name:       "Ethernet1/4",
						AdminState: v1alpha1.AdminStateUp,
						Type:       v1alpha1.InterfaceTypePhysical,
						Switchport: &v1alpha1.Switchport{Mode: v1alpha1.SwitchportModeTrunk},
					},
				}
				Expect(k8sClient.Create(ctx, hostIf)).To(Succeed())
				s.hostIf = hostIf

				icRefs := make([]evpnv1alpha1.InterconnectInterface, 0, 2)
				for idx, suffix := range []string{"a", "b"} {
					bgw := &v1alpha1.Device{
						Name:      fmt.Sprintf("%s-bgw-%s", zone, suffix),
						Namespace: ns,
						Labels:    map[string]string{"site": zone},
						Spec: v1alpha1.DeviceSpec{
							Provider: nxv1alpha1.GroupVersion.Group,
							Endpoint: v1alpha1.Endpoint{Address: fmt.Sprintf("192.0.2.%d:9339", 10+loOctet*10+idx)},
						},
					}
					Expect(k8sClient.Create(ctx, bgw)).To(Succeed())
					s.bgws = append(s.bgws, bgw)

					uplink := &v1alpha1.Interface{
						Name:      bgw.Name + "-uplink",
						Namespace: ns,
						Labels:    map[string]string{"site": zone, "role": "uplink"},
						Spec: v1alpha1.InterfaceSpec{
							DeviceRef:  v1alpha1.LocalObjectReference{Name: bgw.Name},
							Name:       "Ethernet1/1",
							AdminState: v1alpha1.AdminStateUp,
							Type:       v1alpha1.InterfaceTypePhysical,
						},
					}
					Expect(k8sClient.Create(ctx, uplink)).To(Succeed())

					dci := &v1alpha1.Interface{
						Name:      bgw.Name + "-dci",
						Namespace: ns,
						Spec: v1alpha1.InterfaceSpec{
							DeviceRef:  v1alpha1.LocalObjectReference{Name: bgw.Name},
							Name:       "Ethernet1/2",
							AdminState: v1alpha1.AdminStateUp,
							Type:       v1alpha1.InterfaceTypePhysical,
						},
					}
					Expect(k8sClient.Create(ctx, dci)).To(Succeed())
					s.dcis = append(s.dcis, dci)

					icRefs = append(icRefs, evpnv1alpha1.InterconnectInterface{
						Name:    dci.Name,
						Address: v1alpha1.MustParsePrefix(fmt.Sprintf("%s.%d/31", dciBase, idx*2)),
					})
				}

				// Wait for Fabric to materialize lo0 and default-VRF BGP on leaf and BGWs.
				for _, dev := range append([]*v1alpha1.Device{leaf}, s.bgws...) {
					Eventually(func(g Gomega) {
						bgps := &v1alpha1.BGPList{}
						g.Expect(k8sClient.List(ctx, bgps, client.InNamespace(ns))).To(Succeed())
						found := false
						for i := range bgps.Items {
							if bgps.Items[i].Spec.DeviceRef.Name == dev.Name && bgps.Items[i].Spec.VrfRef == nil {
								found = true
								break
							}
						}
						g.Expect(found).To(BeTrue())
					}).Should(Succeed())
				}

				if withIC {
					ic := &evpnv1alpha1.Interconnect{
						Name:      "ic-" + zone,
						Namespace: ns,
						Labels:    map[string]string{evpnv1alpha1.InterconnectGroupLabel: "mesh"},
						Spec: evpnv1alpha1.InterconnectSpec{
							InterfaceRefs: icRefs,
							DCI: evpnv1alpha1.InterconnectDCISpec{
								Underlay: evpnv1alpha1.InterconnectUnderlaySpec{Protocol: evpnv1alpha1.InterconnectUnderlayProtocolOSPF},
								Overlay: evpnv1alpha1.InterconnectOverlaySpec{
									Protocol:             evpnv1alpha1.InterconnectOverlayProtocolBGP,
									InterconnectSelector: metav1.LabelSelector{MatchLabels: map[string]string{evpnv1alpha1.InterconnectGroupLabel: "mesh"}},
								},
							},
							SiteIDPoolRef:         v1alpha1.LocalObjectReference{Name: sitePool.Name},
							AnycastAddressPoolRef: &v1alpha1.LocalObjectReference{Name: vipPool.Name},
						},
					}
					Expect(k8sClient.Create(ctx, ic)).To(Succeed())
					s.ic = ic

					// Wait for Interconnect to acquire its authoritative <fabric>-site-id Claim (stays non-Ready).
					Eventually(func(g Gomega) {
						claim := &poolv1alpha1.Claim{}
						g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: fabric.Name + siteClaimSuffix}, claim)).To(Succeed())
						g.Expect(claim.Labels).To(HaveKeyWithValue(evpnv1alpha1.InterconnectLabel, ic.Name))
					}).Should(Succeed())
				}

				return s
			}

			s1 := createSite("az1", 65001, "10.11.0.0/24", "10.11.9.0/24", "192.0.2", 1, createIC1)
			s2 := createSite("az2", 65002, "10.12.0.0/24", "10.12.9.0/24", "198.51.100", 2, createIC2)
			return ns, s1, s2
		}

		It("realizes a stretched RoutingDomain port-free on active BGWs, handles member join/leave, and prunes on shrink", func() {
			ns, s1, s2 := setupTwoSite(true, true)

			// Interconnects are active (holding their site Claim) but not Ready.
			ic1 := &evpnv1alpha1.Interconnect{}
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(s1.ic), ic1)).To(Succeed())
			Expect(conditions.IsReady(ic1)).To(BeFalse())

			By("Creating a stretched RoutingDomain attached only to leaf ports in az1 and az2")
			rd := &overlayv1alpha1.RoutingDomain{
				Name:      "rd-stretched",
				Namespace: ns,
				Spec:      overlayv1alpha1.RoutingDomainSpec{Name: "TENANT-L3"},
			}
			Expect(k8sClient.Create(ctx, rd)).To(Succeed())
			net := &overlayv1alpha1.Network{
				Name:      "net-stretched",
				Namespace: ns,
				Spec:      overlayv1alpha1.NetworkSpec{RoutingDomainRef: &v1alpha1.LocalObjectReference{Name: rd.Name}},
			}
			Expect(k8sClient.Create(ctx, net)).To(Succeed())
			na1 := &overlayv1alpha1.NetworkAttachment{
				Name:      "na-az1",
				Namespace: ns,
				Spec: overlayv1alpha1.NetworkAttachmentSpec{
					NetworkRef:        v1alpha1.LocalObjectReference{Name: net.Name},
					InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"site": "az1", "tenant": "l3"}},
					Encapsulation:     overlayv1alpha1.Encapsulation{Type: overlayv1alpha1.EncapsulationTypeVLAN, ID: 210},
				},
			}
			na2 := &overlayv1alpha1.NetworkAttachment{
				Name:      "na-az2",
				Namespace: ns,
				Spec: overlayv1alpha1.NetworkAttachmentSpec{
					NetworkRef:        v1alpha1.LocalObjectReference{Name: net.Name},
					InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"site": "az2", "tenant": "l3"}},
					Encapsulation:     overlayv1alpha1.Encapsulation{Type: overlayv1alpha1.EncapsulationTypeVLAN, ID: 210},
				},
			}
			Expect(k8sClient.Create(ctx, na1)).To(Succeed())
			Expect(k8sClient.Create(ctx, na2)).To(Succeed())

			allSix := []*v1alpha1.Device{s1.leaf, s2.leaf, s1.bgws[0], s1.bgws[1], s2.bgws[0], s2.bgws[1]}

			By("Verifying VRF, routed EVPNInstance, RoutingPolicy, NX-OS BGPConfig, and VRF BGP on all 2 leaves and 4 BGWs with per-Fabric RTs")
			var vni int64
			Eventually(func(g Gomega) {
				cur := &overlayv1alpha1.RoutingDomain{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(rd), cur)).To(Succeed())
				g.Expect(cur.Status.Encapsulations).To(HaveLen(1))
				g.Expect(cur.Status.DeviceCount).NotTo(BeNil())
				g.Expect(cur.Status.DeviceCount.Total).To(Equal(int32(6)))
				vni = int64(cur.Status.Encapsulations[0].ID)

				wantRT := map[string]string{
					s1.leaf.Name:    fmt.Sprintf("65001:%d", (int64(1)<<28)|vni),
					s1.bgws[0].Name: fmt.Sprintf("65001:%d", (int64(1)<<28)|vni),
					s1.bgws[1].Name: fmt.Sprintf("65001:%d", (int64(1)<<28)|vni),
					s2.leaf.Name:    fmt.Sprintf("65002:%d", (int64(1)<<28)|vni),
					s2.bgws[0].Name: fmt.Sprintf("65002:%d", (int64(1)<<28)|vni),
					s2.bgws[1].Name: fmt.Sprintf("65002:%d", (int64(1)<<28)|vni),
				}
				for _, dev := range allSix {
					prefix := "routing-" + hash(cur, dev)
					vrf := &v1alpha1.VRF{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: prefix + "-vrf"}, vrf)).To(Succeed())
					g.Expect(vrf.Spec.RouteTargets).To(HaveExactElements(HaveField("Value", wantRT[dev.Name])))

					evi := &v1alpha1.EVPNInstance{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: prefix + "-evi"}, evi)).To(Succeed())
					g.Expect(evi.Spec.Type).To(Equal(v1alpha1.EVPNInstanceTypeRouted))
					g.Expect(evi.Spec.VNI).To(Equal(int32(vni)))
					g.Expect(evi.Spec.VRFRef).To(Equal(&v1alpha1.LocalObjectReference{Name: vrf.Name}))

					cfg := &nxv1alpha1.BGPConfig{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: prefix + "-bgp"}, cfg)).To(Succeed())
					g.Expect(cfg.Spec.AddressFamilies.Ipv4Unicast.AdvertiseL2vpnEvpn).To(HaveValue(BeTrue()))

					bgp := &v1alpha1.BGP{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: prefix + "-bgp"}, bgp)).To(Succeed())
					g.Expect(bgp.Spec.VrfRef).To(Equal(&v1alpha1.LocalObjectReference{Name: vrf.Name}))
					g.Expect(bgp.Spec.ProviderConfigRef).To(Equal(&v1alpha1.TypedLocalObjectReference{
						APIVersion: nxv1alpha1.GroupVersion.String(),
						Kind:       "BGPConfig",
						Name:       cfg.Name,
					}))
				}
			}).Should(Succeed())

			By("Adding a third BGW member to ic-az1 and observing automatic realization")
			bgwC := &v1alpha1.Device{
				Name:      "az1-bgw-c",
				Namespace: ns,
				Labels:    map[string]string{"site": "az1"},
				Spec: v1alpha1.DeviceSpec{
					Provider: nxv1alpha1.GroupVersion.Group,
					Endpoint: v1alpha1.Endpoint{Address: "192.0.2.99:9339"},
				},
			}
			Expect(k8sClient.Create(ctx, bgwC)).To(Succeed())
			dciC := &v1alpha1.Interface{
				Name:      bgwC.Name + "-dci",
				Namespace: ns,
				Spec: v1alpha1.InterfaceSpec{
					DeviceRef:  v1alpha1.LocalObjectReference{Name: bgwC.Name},
					Name:       "Ethernet1/2",
					AdminState: v1alpha1.AdminStateUp,
					Type:       v1alpha1.InterfaceTypePhysical,
				},
			}
			Expect(k8sClient.Create(ctx, dciC)).To(Succeed())
			Eventually(func(g Gomega) {
				ic := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(s1.ic), ic)).To(Succeed())
				ic.Spec.InterfaceRefs = append(ic.Spec.InterfaceRefs, evpnv1alpha1.InterconnectInterface{
					Name:    dciC.Name,
					Address: v1alpha1.MustParsePrefix("192.0.2.4/31"),
				})
				g.Expect(k8sClient.Update(ctx, ic)).To(Succeed())
			}).Should(Succeed())

			Eventually(func(g Gomega) {
				cur := &overlayv1alpha1.RoutingDomain{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(rd), cur)).To(Succeed())
				g.Expect(cur.Status.DeviceCount.Total).To(Equal(int32(7)))
				prefix := "routing-" + hash(cur, bgwC)
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: prefix + "-vrf"}, &v1alpha1.VRF{})).To(Succeed())
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: prefix + "-evi"}, &v1alpha1.EVPNInstance{})).To(Succeed())
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: prefix + "-bgp"}, &v1alpha1.BGP{})).To(Succeed())
			}).Should(Succeed())

			By("Removing az1-bgw-c and verifying BGP is deleted before VRF")
			curRD := &overlayv1alpha1.RoutingDomain{}
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(rd), curRD)).To(Succeed())
			prefixC := "routing-" + hash(curRD, bgwC)
			const holdFinalizer = "test.wireapi.dev/hold"
			Eventually(func(g Gomega) {
				bgpC := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: prefixC + "-bgp"}, bgpC)).To(Succeed())
				controllerutil.AddFinalizer(bgpC, holdFinalizer)
				g.Expect(k8sClient.Update(ctx, bgpC)).To(Succeed())
			}).Should(Succeed())

			Eventually(func(g Gomega) {
				ic := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(s1.ic), ic)).To(Succeed())
				ic.Spec.InterfaceRefs = ic.Spec.InterfaceRefs[:2]
				g.Expect(k8sClient.Update(ctx, ic)).To(Succeed())
			}).Should(Succeed())

			Eventually(func(g Gomega) {
				bgpC := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: prefixC + "-bgp"}, bgpC)).To(Succeed())
				g.Expect(bgpC.DeletionTimestamp.IsZero()).To(BeFalse())
				vrfC := &v1alpha1.VRF{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: prefixC + "-vrf"}, vrfC)).To(Succeed())
				g.Expect(vrfC.DeletionTimestamp.IsZero()).To(BeTrue())
			}).Should(Succeed())

			Eventually(func(g Gomega) {
				bgpC := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: prefixC + "-bgp"}, bgpC)).To(Succeed())
				controllerutil.RemoveFinalizer(bgpC, holdFinalizer)
				g.Expect(k8sClient.Update(ctx, bgpC)).To(Succeed())
			}).Should(Succeed())

			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: prefixC + "-vrf"}, &v1alpha1.VRF{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: prefixC + "-evi"}, &v1alpha1.EVPNInstance{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: prefixC + "-bgp"}, &nxv1alpha1.BGPConfig{}))).To(BeTrue())
			}).Should(Succeed())

			By("Shrinking back to a single Fabric and observing all BGW bricks pruned")
			Expect(k8sClient.Delete(ctx, na2)).To(Succeed())
			Eventually(func(g Gomega) {
				cur := &overlayv1alpha1.RoutingDomain{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(rd), cur)).To(Succeed())
				g.Expect(cur.Status.DeviceCount.Total).To(Equal(int32(1)))

				vrfs := &v1alpha1.VRFList{}
				g.Expect(k8sClient.List(ctx, vrfs, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: rd.Name})).To(Succeed())
				g.Expect(vrfs.Items).To(HaveExactElements(HaveField("Spec.DeviceRef.Name", s1.leaf.Name)))
			}).Should(Succeed())
		})

		It("does not touch BGWs without Interconnects and realizes only Fabrics that have an active Interconnect", func() {
			ns, s1, s2 := setupTwoSite(true, false)

			By("Keeping a single-Fabric RoutingDomain off BGWs even when its Fabric has an active Interconnect")
			localRD := &overlayv1alpha1.RoutingDomain{
				Name:      "rd-local",
				Namespace: ns,
				Spec:      overlayv1alpha1.RoutingDomainSpec{Name: "LOCAL-L3"},
			}
			Expect(k8sClient.Create(ctx, localRD)).To(Succeed())
			localNet := &overlayv1alpha1.Network{
				Name:      "net-local",
				Namespace: ns,
				Spec:      overlayv1alpha1.NetworkSpec{RoutingDomainRef: &v1alpha1.LocalObjectReference{Name: localRD.Name}},
			}
			Expect(k8sClient.Create(ctx, localNet)).To(Succeed())
			Expect(k8sClient.Create(ctx, &overlayv1alpha1.NetworkAttachment{
				Name:      "na-local",
				Namespace: ns,
				Spec: overlayv1alpha1.NetworkAttachmentSpec{
					NetworkRef:        v1alpha1.LocalObjectReference{Name: localNet.Name},
					InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"site": "az1", "tenant": "l3"}},
					Encapsulation:     overlayv1alpha1.Encapsulation{Type: overlayv1alpha1.EncapsulationTypeVLAN, ID: 211},
				},
			})).To(Succeed())

			Eventually(func(g Gomega) {
				cur := &overlayv1alpha1.RoutingDomain{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(localRD), cur)).To(Succeed())
				g.Expect(cur.Status.DeviceCount).NotTo(BeNil())
				g.Expect(cur.Status.DeviceCount.Total).To(Equal(int32(1)))
			}).Should(Succeed())

			By("Realizing a multi-Fabric RoutingDomain on az1 BGWs without blocking when az2 has no Interconnect")
			partialRD := &overlayv1alpha1.RoutingDomain{
				Name:      "rd-partial",
				Namespace: ns,
				Spec:      overlayv1alpha1.RoutingDomainSpec{Name: "PARTIAL-L3"},
			}
			Expect(k8sClient.Create(ctx, partialRD)).To(Succeed())
			partialNet := &overlayv1alpha1.Network{
				Name:      "net-partial",
				Namespace: ns,
				Spec:      overlayv1alpha1.NetworkSpec{RoutingDomainRef: &v1alpha1.LocalObjectReference{Name: partialRD.Name}},
			}
			Expect(k8sClient.Create(ctx, partialNet)).To(Succeed())
			Expect(k8sClient.Create(ctx, &overlayv1alpha1.NetworkAttachment{
				Name:      "na-partial",
				Namespace: ns,
				Spec: overlayv1alpha1.NetworkAttachmentSpec{
					NetworkRef:        v1alpha1.LocalObjectReference{Name: partialNet.Name},
					InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"tenant": "l3"}},
					Encapsulation:     overlayv1alpha1.Encapsulation{Type: overlayv1alpha1.EncapsulationTypeVLAN, ID: 212},
				},
			})).To(Succeed())

			Eventually(func(g Gomega) {
				cur := &overlayv1alpha1.RoutingDomain{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(partialRD), cur)).To(Succeed())
				g.Expect(cur.Status.DeviceCount).NotTo(BeNil())
				// 2 leaves + 2 az1 BGWs; az2 has no Interconnect so az2 BGWs are skipped.
				g.Expect(cur.Status.DeviceCount.Total).To(Equal(int32(4)))

				vrfs := &v1alpha1.VRFList{}
				g.Expect(k8sClient.List(ctx, vrfs, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.RoutingDomainLabel: partialRD.Name})).To(Succeed())
				g.Expect(vrfs.Items).To(ConsistOf(
					HaveField("Spec.DeviceRef.Name", s1.leaf.Name),
					HaveField("Spec.DeviceRef.Name", s2.leaf.Name),
					HaveField("Spec.DeviceRef.Name", s1.bgws[0].Name),
					HaveField("Spec.DeviceRef.Name", s1.bgws[1].Name),
				))
			}).Should(Succeed())
		})
	})
})
