// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package evpn

import (
	"fmt"
	"slices"
	"strconv"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	nxv1alpha1 "github.com/ironcore-dev/network-operator/api/cisco/nx/v1alpha1"
	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	evpnv1alpha1 "github.com/ironcore-dev/network-operator/api/evpn/v1alpha1"
	overlayv1alpha1 "github.com/ironcore-dev/network-operator/api/overlay/v1alpha1"
	poolv1alpha1 "github.com/ironcore-dev/network-operator/api/pool/v1alpha1"
)

var _ = Describe("Network Controller", func() {
	Context("When reconciling a resource", func() {
		var (
			key          client.ObjectKey
			deviceKey    client.ObjectKey
			fabricKey    client.ObjectKey
			vniPoolKey   client.ObjectKey
			interfaceKey client.ObjectKey
		)
		BeforeEach(func() {
			net := &overlayv1alpha1.Network{
				GenerateName: "test-network-",
				Namespace:    metav1.NamespaceDefault,
			}
			Expect(k8sClient.Create(ctx, net)).To(Succeed())
			key = client.ObjectKeyFromObject(net)

			na := &overlayv1alpha1.NetworkAttachment{
				Name:      net.Name,
				Namespace: metav1.NamespaceDefault,
				Spec: overlayv1alpha1.NetworkAttachmentSpec{
					NetworkRef: v1alpha1.LocalObjectReference{Name: net.Name},
					InterfaceSelector: metav1.LabelSelector{
						MatchLabels: map[string]string{"pod": "ap101"},
					},
					Encapsulation: overlayv1alpha1.Encapsulation{
						Type: overlayv1alpha1.EncapsulationTypeVLAN,
						ID:   100,
					},
				},
			}
			Expect(k8sClient.Create(ctx, na)).To(Succeed())

			vniPool := &poolv1alpha1.IndexPool{
				GenerateName: "vni-pool-",
				Namespace:    metav1.NamespaceDefault,
				Spec: poolv1alpha1.IndexPoolSpec{
					Ranges: []v1alpha1.IndexRange{v1alpha1.MustParseIndexRange("10000..10010")},
				},
			}
			Expect(k8sClient.Create(ctx, vniPool)).To(Succeed())
			vniPoolKey = client.ObjectKeyFromObject(vniPool)

			device := &v1alpha1.Device{
				GenerateName: "test-device-",
				Namespace:    metav1.NamespaceDefault,
				Labels:       map[string]string{"fabric-one": "true"},
				Spec: v1alpha1.DeviceSpec{
					Provider: "test-provider",
					Endpoint: v1alpha1.Endpoint{Address: "192.0.2.1:9339"},
				},
			}
			Expect(k8sClient.Create(ctx, device)).To(Succeed())
			deviceKey = client.ObjectKeyFromObject(device)

			fabric := &evpnv1alpha1.Fabric{
				GenerateName: "fabric-one-",
				Namespace:    metav1.NamespaceDefault,
				Spec: evpnv1alpha1.FabricSpec{
					DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"fabric-one": "true"}},
					Loopbacks: evpnv1alpha1.FabricLoopbacksSpec{
						IPAddressPoolRef: v1alpha1.LocalObjectReference{Name: "unused-loopback-pool"},
					},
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
								Name:                 "unused",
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
						DefaultMulticastGroup: new(v1alpha1.MustParsePrefix("224.0.0.0/4")),
						PIM: &evpnv1alpha1.FabricPIMSpec{
							AnycastRendezvousPoints: []evpnv1alpha1.AnycastRendezvousPoint{{
								Name:                 "unused",
								MulticastGroups:      []v1alpha1.IPPrefix{v1alpha1.MustParsePrefix("224.0.0.0/4")},
								DeviceSelector:       metav1.LabelSelector{MatchLabels: map[string]string{"never": "match"}},
								ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"never": "match"}},
							}},
						},
					},
					VTEP: evpnv1alpha1.FabricVTEPSpec{
						DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"never": "match"}},
					},
					VNIPool: v1alpha1.TypedLocalObjectReference{
						APIVersion: poolv1alpha1.GroupVersion.String(),
						Kind:       "IndexPool",
						Name:       vniPool.Name,
					},
				},
			}
			Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
			fabricKey = client.ObjectKeyFromObject(fabric)
		})

		AfterEach(func() {
			// Finish Interface cleanup while the attachment's dependencies still exist.
			na := &overlayv1alpha1.NetworkAttachment{Name: key.Name, Namespace: key.Namespace}
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, na))).To(Succeed())
			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, key, &overlayv1alpha1.NetworkAttachment{})
				g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
			}).Should(Succeed())

			// Envtest does not garbage-collect attachment-owned resources.
			Expect(k8sClient.DeleteAllOf(ctx, &v1alpha1.EVPNInstance{}, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.NetworkAttachmentLabel: key.Name})).To(Succeed())
			Expect(k8sClient.DeleteAllOf(ctx, &v1alpha1.VLAN{}, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.NetworkAttachmentLabel: key.Name})).To(Succeed())

			net := &overlayv1alpha1.Network{Name: key.Name, Namespace: key.Namespace}
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, net))).To(Succeed())

			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &overlayv1alpha1.Network{}))).To(BeTrue())
			}).Should(Succeed())

			// Stop Fabric reconciliation before removing Claims so they cannot be recreated.
			fabric := &evpnv1alpha1.Fabric{Name: fabricKey.Name, Namespace: fabricKey.Namespace}
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, fabric))).To(Succeed())
			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, fabricKey, &evpnv1alpha1.Fabric{})
				g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
			}).Should(Succeed())

			// Envtest has no garbage collector; delete the Fabric-owned loopback Claims.
			Expect(k8sClient.DeleteAllOf(ctx, &poolv1alpha1.Claim{}, client.InNamespace(fabricKey.Namespace), client.MatchingLabels{evpnv1alpha1.FabricLabel: fabricKey.Name})).To(Succeed())
			Eventually(func(g Gomega) {
				claims := &poolv1alpha1.ClaimList{}
				g.Expect(k8sClient.List(ctx, claims, client.InNamespace(fabricKey.Namespace), client.MatchingLabels{evpnv1alpha1.FabricLabel: fabricKey.Name})).To(Succeed())
				g.Expect(claims.Items).To(BeEmpty())
			}).Should(Succeed())

			// The Network finalizer deleted its VNI Claim; Claim finalization recycles the Index allocation.
			Eventually(func(g Gomega) {
				indices := &poolv1alpha1.IndexList{}
				g.Expect(k8sClient.List(ctx, indices, client.InNamespace(vniPoolKey.Namespace))).To(Succeed())
				g.Expect(indices.Items).NotTo(ContainElement(HaveField("Spec.PoolRef.Name", vniPoolKey.Name)))
			}).Should(Succeed())
			vniPool := &poolv1alpha1.IndexPool{Name: vniPoolKey.Name, Namespace: vniPoolKey.Namespace}
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, vniPool))).To(Succeed())

			device := &v1alpha1.Device{Name: deviceKey.Name, Namespace: deviceKey.Namespace}
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, device))).To(Succeed())
		})

		BeforeEach(func() {
			intf := &v1alpha1.Interface{
				GenerateName: "network-interface-",
				Namespace:    key.Namespace,
				Labels:       map[string]string{},
				Spec: v1alpha1.InterfaceSpec{
					DeviceRef:  v1alpha1.LocalObjectReference{Name: deviceKey.Name},
					Name:       "Ethernet1/1",
					AdminState: v1alpha1.AdminStateUp,
					Type:       v1alpha1.InterfaceTypePhysical,
					Switchport: &v1alpha1.Switchport{Mode: v1alpha1.SwitchportModeTrunk},
				},
			}
			Expect(k8sClient.Create(ctx, intf)).To(Succeed())
			interfaceKey = client.ObjectKeyFromObject(intf)
		})
		AfterEach(func() {
			intf := &v1alpha1.Interface{Name: interfaceKey.Name, Namespace: interfaceKey.Namespace}
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, intf))).To(Succeed())
		})

		It("successfully allocates and retains a Network VNI", func() {
			By("Resolving the Fabric through the attachment and reporting Network Ready")
			intf := &v1alpha1.Interface{}
			Expect(k8sClient.Get(ctx, interfaceKey, intf)).To(Succeed())
			intf.Labels = map[string]string{"pod": "ap101"}
			Expect(k8sClient.Update(ctx, intf)).To(Succeed())
			net := &overlayv1alpha1.Network{}
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, key, net)).To(Succeed())
				g.Expect(controllerutil.ContainsFinalizer(net, evpnv1alpha1.FinalizerName)).To(BeTrue())
				g.Expect(net.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition),
					HaveField("Status", metav1.ConditionTrue),
					HaveField("Reason", v1alpha1.ReadyReason),
					HaveField("ObservedGeneration", net.Generation),
				)))
				na := &overlayv1alpha1.NetworkAttachment{}
				g.Expect(k8sClient.Get(ctx, key, na)).To(Succeed())
				g.Expect(na.Status.ForwardingContextRefs).To(Equal([]v1alpha1.TypedLocalObjectReference{{
					APIVersion: evpnv1alpha1.GroupVersion.String(), Kind: "Fabric", Name: fabricKey.Name,
				}}))
			}).Should(Succeed())

			By("Allocating one deterministic Claim from its VNI pool")
			claims := &poolv1alpha1.ClaimList{}
			Expect(k8sClient.List(ctx, claims, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.NetworkLabel: key.Name})).To(Succeed())
			Expect(claims.Items).To(HaveLen(1))
			claim := claims.Items[0]
			Expect(claim.Name).To(Equal("vni-" + hash(net)))
			fabric := &evpnv1alpha1.Fabric{}
			Expect(k8sClient.Get(ctx, fabricKey, fabric)).To(Succeed())
			var fabricRefs []metav1.OwnerReference
			Expect(claim.OwnerReferences).To(ContainElement(HaveField("Kind", "Fabric"), &fabricRefs))
			Expect(fabricRefs).To(HaveExactElements(SatisfyAll(HaveField("UID", fabric.UID), HaveField("Controller", BeNil()))))
			Expect(claim.Labels).NotTo(HaveKey(evpnv1alpha1.FabricLabel))
			Expect(claim.Spec.PoolRef).To(Equal(fabric.Spec.VNIPool))
			Expect(claim.Status.Value).To(Equal("10000"))
			Expect(claim.Status.Conditions).To(ContainElement(SatisfyAll(
				HaveField("Type", poolv1alpha1.AllocatedCondition), HaveField("Status", metav1.ConditionTrue),
			)))
			Expect(claim.Status.AllocationRef).NotTo(BeNil())
			index := &poolv1alpha1.Index{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: claim.Status.AllocationRef.Name}, index)).To(Succeed())
			Expect(index.Spec.PoolRef.Name).To(Equal(vniPoolKey.Name))

			By("Retaining the allocation after the last attachment disappears")
			na := &overlayv1alpha1.NetworkAttachment{Name: key.Name, Namespace: key.Namespace}
			Expect(k8sClient.Delete(ctx, na)).To(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &overlayv1alpha1.NetworkAttachment{}))).To(BeTrue())
				g.Expect(k8sClient.Get(ctx, key, net)).To(Succeed())
				g.Expect(net.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionTrue), HaveField("Reason", v1alpha1.ReadyReason),
				)))
				current := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(&claim), current)).To(Succeed())
				g.Expect(current.UID).To(Equal(claim.UID))
				g.Expect(current.Status.Value).To(Equal(claim.Status.Value))
				g.Expect(current.DeletionTimestamp.IsZero()).To(BeTrue())
			}).Should(Succeed())
		})

		It("waits for a forwarding context when a pinned Network has no attachments", func() {
			By("Pinning a VNI on the Network and removing its attachment")
			Eventually(func(g Gomega) {
				net := &overlayv1alpha1.Network{}
				g.Expect(k8sClient.Get(ctx, key, net)).To(Succeed())
				if net.Labels == nil {
					net.Labels = map[string]string{}
				}
				net.Labels[evpnv1alpha1.DangerouslySetVNILabel] = "54321"
				g.Expect(k8sClient.Update(ctx, net)).To(Succeed())
			}).Should(Succeed())

			na := &overlayv1alpha1.NetworkAttachment{Name: key.Name, Namespace: key.Namespace}
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, na))).To(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &overlayv1alpha1.NetworkAttachment{}))).To(BeTrue())
			}).Should(Succeed())

			By("Reporting WaitingForDependencies without creating any VNI Claim")
			Eventually(func(g Gomega) {
				net := &overlayv1alpha1.Network{}
				g.Expect(k8sClient.Get(ctx, key, net)).To(Succeed())
				g.Expect(net.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition),
					HaveField("Status", metav1.ConditionFalse),
					HaveField("Reason", v1alpha1.WaitingForDependenciesReason),
					HaveField("Message", "Waiting for NetworkAttachments to resolve a forwarding context"),
				)))
			}).Should(Succeed())

			Consistently(func(g Gomega) {
				claims := &poolv1alpha1.ClaimList{}
				g.Expect(k8sClient.List(ctx, claims, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.NetworkLabel: key.Name})).To(Succeed())
				g.Expect(claims.Items).To(BeEmpty())
			}).Should(Succeed())
		})

		It("waits for attachment resolution and recovers when an Interface matches", func() {
			By("Waiting without allocating while no Interface matches the attachment")
			Eventually(func(g Gomega) {
				net := &overlayv1alpha1.Network{}
				g.Expect(k8sClient.Get(ctx, key, net)).To(Succeed())
				g.Expect(net.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionFalse), HaveField("Reason", v1alpha1.WaitingForDependenciesReason),
				)))
				claims := &poolv1alpha1.ClaimList{}
				g.Expect(k8sClient.List(ctx, claims, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.NetworkLabel: key.Name})).To(Succeed())
				g.Expect(claims.Items).To(BeEmpty())
			}).Should(Succeed())
			By("Resolving through the attachment status watch after its selector matches")
			intf := &v1alpha1.Interface{}
			Expect(k8sClient.Get(ctx, interfaceKey, intf)).To(Succeed())
			intf.Labels = map[string]string{"pod": "ap101"}
			Expect(k8sClient.Update(ctx, intf)).To(Succeed())
			Eventually(func(g Gomega) {
				net := &overlayv1alpha1.Network{}
				g.Expect(k8sClient.Get(ctx, key, net)).To(Succeed())
				g.Expect(net.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionTrue), HaveField("Reason", v1alpha1.ReadyReason),
				)))
			}).Should(Succeed())
		})

		It("preserves the allocation when the attachment resolves to another Fabric", func() {
			intf := &v1alpha1.Interface{}
			Expect(k8sClient.Get(ctx, interfaceKey, intf)).To(Succeed())
			intf.Labels = map[string]string{"pod": "ap101"}
			Expect(k8sClient.Update(ctx, intf)).To(Succeed())
			Eventually(func(g Gomega) {
				net := &overlayv1alpha1.Network{}
				g.Expect(k8sClient.Get(ctx, key, net)).To(Succeed())
				g.Expect(net.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionTrue), HaveField("Reason", v1alpha1.ReadyReason),
				)))
			}).Should(Succeed())
			claims := &poolv1alpha1.ClaimList{}
			Expect(k8sClient.List(ctx, claims, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.NetworkLabel: key.Name})).To(Succeed())
			Expect(claims.Items).To(HaveLen(1))
			claim := claims.Items[0]

			By("Creating another Fabric and moving the selected Device into it")
			fabric := &evpnv1alpha1.Fabric{}
			Expect(k8sClient.Get(ctx, fabricKey, fabric)).To(Succeed())
			other := &evpnv1alpha1.Fabric{
				GenerateName: "other-fabric-", Namespace: key.Namespace, Spec: fabric.Spec,
			}
			other.Spec.DeviceSelector = metav1.LabelSelector{MatchLabels: map[string]string{"other-fabric": key.Name}}
			Expect(k8sClient.Create(ctx, other)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, other))).To(Succeed())
				Eventually(func(g Gomega) {
					g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(other), &evpnv1alpha1.Fabric{}))).To(BeTrue())
				}).Should(Succeed())
			})
			device := &v1alpha1.Device{}
			Expect(k8sClient.Get(ctx, deviceKey, device)).To(Succeed())
			device.Labels = map[string]string{"other-fabric": key.Name}
			Expect(k8sClient.Update(ctx, device)).To(Succeed())
			Eventually(func(g Gomega) {
				net := &overlayv1alpha1.Network{}
				g.Expect(k8sClient.Get(ctx, key, net)).To(Succeed())
				g.Expect(net.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionTrue), HaveField("Reason", v1alpha1.ReadyReason),
				)))
				current := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(&claim), current)).To(Succeed())
				g.Expect(current.UID).To(Equal(claim.UID))
				var fabricRefs []metav1.OwnerReference
				g.Expect(current.OwnerReferences).To(ContainElement(HaveField("Kind", "Fabric"), &fabricRefs))
				g.Expect(fabricRefs).To(HaveExactElements(SatisfyAll(HaveField("UID", other.UID), HaveField("Controller", BeNil()))))
				g.Expect(current.Spec.PoolRef).To(Equal(claim.Spec.PoolRef))
				g.Expect(current.Status.Value).To(Equal(claim.Status.Value))
			}).Should(Succeed())
		})

		It("prunes Claim Fabric owners when an attachment in another Fabric is removed", func() {
			intf := &v1alpha1.Interface{}
			Expect(k8sClient.Get(ctx, interfaceKey, intf)).To(Succeed())
			intf.Labels = map[string]string{"pod": "ap101"}
			Expect(k8sClient.Update(ctx, intf)).To(Succeed())

			By("Attaching a Device in a second Fabric with the same VNI pool")
			fabric := &evpnv1alpha1.Fabric{}
			Expect(k8sClient.Get(ctx, fabricKey, fabric)).To(Succeed())
			other := &evpnv1alpha1.Fabric{
				GenerateName: "second-fabric-", Namespace: key.Namespace, Spec: fabric.Spec,
			}
			other.Spec.DeviceSelector = metav1.LabelSelector{MatchLabels: map[string]string{"second-fabric": key.Name}}
			Expect(k8sClient.Create(ctx, other)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, other))).To(Succeed())
				Eventually(func(g Gomega) {
					g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(other), &evpnv1alpha1.Fabric{}))).To(BeTrue())
				}).Should(Succeed())
				Expect(k8sClient.DeleteAllOf(ctx, &poolv1alpha1.Claim{}, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.FabricLabel: other.Name})).To(Succeed())
				Eventually(func(g Gomega) {
					claims := &poolv1alpha1.ClaimList{}
					g.Expect(k8sClient.List(ctx, claims, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.FabricLabel: other.Name})).To(Succeed())
					g.Expect(claims.Items).To(BeEmpty())
				}).Should(Succeed())
			})
			otherDevice := &v1alpha1.Device{
				GenerateName: "second-fabric-device-", Namespace: key.Namespace,
				Labels: other.Spec.DeviceSelector.MatchLabels,
				Spec:   v1alpha1.DeviceSpec{Provider: "test-provider", Endpoint: v1alpha1.Endpoint{Address: "192.0.2.2:9339"}},
			}
			Expect(k8sClient.Create(ctx, otherDevice)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, otherDevice))).To(Succeed())
			})
			otherIntf := &v1alpha1.Interface{
				GenerateName: "second-fabric-interface-", Namespace: key.Namespace,
				Labels: map[string]string{"pod": "ap102"},
				Spec: v1alpha1.InterfaceSpec{
					DeviceRef:  v1alpha1.LocalObjectReference{Name: otherDevice.Name},
					Name:       "Ethernet1/1",
					AdminState: v1alpha1.AdminStateUp,
					Type:       v1alpha1.InterfaceTypePhysical,
					Switchport: &v1alpha1.Switchport{Mode: v1alpha1.SwitchportModeTrunk},
				},
			}
			Expect(k8sClient.Create(ctx, otherIntf)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, otherIntf))).To(Succeed())
			})
			otherNA := &overlayv1alpha1.NetworkAttachment{
				Name: key.Name + "-second", Namespace: key.Namespace,
				Spec: overlayv1alpha1.NetworkAttachmentSpec{
					NetworkRef:        v1alpha1.LocalObjectReference{Name: key.Name},
					InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"pod": "ap102"}},
					Encapsulation:     overlayv1alpha1.Encapsulation{Type: overlayv1alpha1.EncapsulationTypeVLAN, ID: 100},
				},
			}
			Expect(k8sClient.Create(ctx, otherNA)).To(Succeed())

			By("Owning the Claim by both Fabrics")
			claim := &poolv1alpha1.Claim{}
			Eventually(func(g Gomega) {
				net := &overlayv1alpha1.Network{}
				g.Expect(k8sClient.Get(ctx, key, net)).To(Succeed())
				g.Expect(net.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionTrue), HaveField("Reason", v1alpha1.ReadyReason),
				)))
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: "vni-" + hash(net)}, claim)).To(Succeed())
				var fabricRefs []metav1.OwnerReference
				g.Expect(claim.OwnerReferences).To(ContainElement(HaveField("Kind", "Fabric"), &fabricRefs))
				g.Expect(fabricRefs).To(ConsistOf(
					SatisfyAll(HaveField("UID", fabric.UID), HaveField("Controller", BeNil())),
					SatisfyAll(HaveField("UID", other.UID), HaveField("Controller", BeNil())),
				))
				g.Expect(claim.Status.Value).NotTo(BeEmpty())
			}).Should(Succeed())

			By("Pruning the second Fabric after its attachment is deleted")
			Expect(k8sClient.Delete(ctx, otherNA)).To(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(otherNA), &overlayv1alpha1.NetworkAttachment{}))).To(BeTrue())
			}).Should(Succeed())
			// Envtest does not garbage-collect attachment-owned resources.
			Expect(k8sClient.DeleteAllOf(ctx, &v1alpha1.EVPNInstance{}, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.NetworkAttachmentLabel: otherNA.Name})).To(Succeed())
			Expect(k8sClient.DeleteAllOf(ctx, &v1alpha1.VLAN{}, client.InNamespace(key.Namespace), client.MatchingLabels{evpnv1alpha1.NetworkAttachmentLabel: otherNA.Name})).To(Succeed())
			Eventually(func(g Gomega) {
				current := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(claim), current)).To(Succeed())
				g.Expect(current.UID).To(Equal(claim.UID))
				g.Expect(current.Status.Value).To(Equal(claim.Status.Value))
				var fabricRefs []metav1.OwnerReference
				g.Expect(current.OwnerReferences).To(ContainElement(HaveField("Kind", "Fabric"), &fabricRefs))
				g.Expect(fabricRefs).To(HaveExactElements(SatisfyAll(HaveField("UID", fabric.UID), HaveField("Controller", BeNil()))))
			}).Should(Succeed())
		})

		It("reports a FabricConflict when attachments use Fabrics with different VNI pools", func() {
			intf := &v1alpha1.Interface{}
			Expect(k8sClient.Get(ctx, interfaceKey, intf)).To(Succeed())
			intf.Labels = map[string]string{"pod": "ap101"}
			Expect(k8sClient.Update(ctx, intf)).To(Succeed())
			claim := &poolv1alpha1.Claim{}
			Eventually(func(g Gomega) {
				net := &overlayv1alpha1.Network{}
				g.Expect(k8sClient.Get(ctx, key, net)).To(Succeed())
				g.Expect(net.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionTrue), HaveField("Reason", v1alpha1.ReadyReason),
				)))
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: "vni-" + hash(net)}, claim)).To(Succeed())
			}).Should(Succeed())

			By("Attaching a Device in a second Fabric with another VNI pool")
			fabric := &evpnv1alpha1.Fabric{}
			Expect(k8sClient.Get(ctx, fabricKey, fabric)).To(Succeed())
			other := &evpnv1alpha1.Fabric{
				GenerateName: "other-pool-fabric-", Namespace: key.Namespace, Spec: fabric.Spec,
			}
			other.Spec.DeviceSelector = metav1.LabelSelector{MatchLabels: map[string]string{"other-pool-fabric": key.Name}}
			other.Spec.VNIPool.Name = "other-vni-pool"
			Expect(k8sClient.Create(ctx, other)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, other))).To(Succeed())
				Eventually(func(g Gomega) {
					g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(other), &evpnv1alpha1.Fabric{}))).To(BeTrue())
				}).Should(Succeed())
			})
			otherDevice := &v1alpha1.Device{
				GenerateName: "other-pool-device-", Namespace: key.Namespace,
				Labels: other.Spec.DeviceSelector.MatchLabels,
				Spec: v1alpha1.DeviceSpec{
					Provider: "test-provider",
					Endpoint: v1alpha1.Endpoint{Address: "192.0.2.2:9339"},
				},
			}
			Expect(k8sClient.Create(ctx, otherDevice)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, otherDevice))).To(Succeed())
			})
			otherIntf := &v1alpha1.Interface{
				GenerateName: "other-pool-interface-", Namespace: key.Namespace,
				Labels: map[string]string{"pod": "ap101"},
				Spec: v1alpha1.InterfaceSpec{
					DeviceRef:  v1alpha1.LocalObjectReference{Name: otherDevice.Name},
					Name:       "Ethernet1/1",
					AdminState: v1alpha1.AdminStateUp,
					Type:       v1alpha1.InterfaceTypePhysical,
					Switchport: &v1alpha1.Switchport{Mode: v1alpha1.SwitchportModeTrunk},
				},
			}
			Expect(k8sClient.Create(ctx, otherIntf)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, otherIntf))).To(Succeed())
			})

			Eventually(func(g Gomega) {
				net := &overlayv1alpha1.Network{}
				g.Expect(k8sClient.Get(ctx, key, net)).To(Succeed())
				g.Expect(net.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionFalse), HaveField("Reason", evpnv1alpha1.FabricConflictReason),
				)))
			}).Should(Succeed())
			Consistently(func(g Gomega) {
				current := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(claim), current)).To(Succeed())
				g.Expect(current.Spec).To(Equal(claim.Spec))
				g.Expect(current.OwnerReferences).To(Equal(claim.OwnerReferences))
			}).Should(Succeed())
		})
	})

	Context("When stretching an L2 Network across interconnected Fabrics", func() {
		type stretchSite struct {
			fabric *evpnv1alpha1.Fabric
			ic     *evpnv1alpha1.Interconnect
			leaf   *v1alpha1.Device
			hostIf *v1alpha1.Interface
			bgws   []*v1alpha1.Device
			dcis   []*v1alpha1.Interface
		}

		// setupStretchedTwoSite creates two NX-OS Fabrics (az1, az2) with shared VNI and site-ID pools,
		// 1 leaf + 2 BGWs per site, and two Interconnects. When convergeAll is true, both Interconnects
		// are driven to Ready=True.
		setupStretchedTwoSite := func(rtSpec evpnv1alpha1.FabricRouteTargetAllocationSpec, convergeAll bool) (string, *stretchSite, *stretchSite) {
			nsObj := &corev1.Namespace{GenerateName: "l2-stretch-"}
			Expect(k8sClient.Create(ctx, nsObj)).To(Succeed())
			ns := nsObj.Name

			vniPool := &poolv1alpha1.IndexPool{
				GenerateName: "vni-pool-",
				Namespace:    ns,
				Spec:         poolv1alpha1.IndexPoolSpec{Ranges: []v1alpha1.IndexRange{v1alpha1.MustParseIndexRange("20000..20100")}},
			}
			Expect(k8sClient.Create(ctx, vniPool)).To(Succeed())

			sitePool := &poolv1alpha1.IndexPool{
				GenerateName: "site-pool-",
				Namespace:    ns,
				Spec:         poolv1alpha1.IndexPoolSpec{Ranges: []v1alpha1.IndexRange{{Start: 1, End: 100}}},
			}
			Expect(k8sClient.Create(ctx, sitePool)).To(Succeed())

			createSite := func(zone string, asn int, loSubnet, vipSubnet, dciBase string, loOctet int) *stretchSite {
				s := &stretchSite{}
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
							RouteTargetAllocation: rtSpec,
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
					Labels:    map[string]string{"site": zone, "tenant": "l2"},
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
				for idx := range 2 {
					devName := fmt.Sprintf("%s-bgw-%d", zone, idx+1)
					bgw := &v1alpha1.Device{
						Name:      devName,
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
						Name:      devName + "-uplink",
						Namespace: ns,
						Labels:    map[string]string{"site": zone, "role": "uplink"},
						Spec: v1alpha1.InterfaceSpec{
							DeviceRef:  v1alpha1.LocalObjectReference{Name: devName},
							Name:       "Ethernet1/1",
							AdminState: v1alpha1.AdminStateUp,
							Type:       v1alpha1.InterfaceTypePhysical,
						},
					}
					Expect(k8sClient.Create(ctx, uplink)).To(Succeed())

					dci := &v1alpha1.Interface{
						Name:      devName + "-dci",
						Namespace: ns,
						Spec: v1alpha1.InterfaceSpec{
							DeviceRef:  v1alpha1.LocalObjectReference{Name: devName},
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

				ic := &evpnv1alpha1.Interconnect{
					Name:      "ic-" + zone,
					Namespace: ns,
					Labels:    map[string]string{evpnv1alpha1.InterconnectGroupLabel: "grp"},
					Spec: evpnv1alpha1.InterconnectSpec{
						InterfaceRefs: icRefs,
						DCI: evpnv1alpha1.InterconnectDCISpec{
							Underlay: evpnv1alpha1.InterconnectUnderlaySpec{Protocol: evpnv1alpha1.InterconnectUnderlayProtocolOSPF},
							Overlay: evpnv1alpha1.InterconnectOverlaySpec{
								Protocol:             evpnv1alpha1.InterconnectOverlayProtocolBGP,
								InterconnectSelector: metav1.LabelSelector{MatchLabels: map[string]string{evpnv1alpha1.InterconnectGroupLabel: "grp"}},
							},
						},
						SiteIDPoolRef:         v1alpha1.LocalObjectReference{Name: sitePool.Name},
						AnycastAddressPoolRef: &v1alpha1.LocalObjectReference{Name: vipPool.Name},
					},
				}
				Expect(k8sClient.Create(ctx, ic)).To(Succeed())
				s.ic = ic
				return s
			}

			s1 := createSite("az1", 65001, "10.1.0.0/24", "10.1.9.0/24", "192.0.2", 1)
			s2 := createSite("az2", 65002, "10.2.0.0/24", "10.2.9.0/24", "198.51.100", 2)

			convergeInterconnect := func(ic *evpnv1alpha1.Interconnect, expectedMembers, expectedPeers int) {
				Eventually(func(g Gomega) {
					ospfs := &v1alpha1.OSPFList{}
					g.Expect(k8sClient.List(ctx, ospfs, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic.Name})).To(Succeed())
					g.Expect(ospfs.Items).To(HaveLen(expectedMembers))
					for i := range ospfs.Items {
						o := &ospfs.Items[i]
						orig := o.DeepCopy()
						o.Status.ObservedGeneration = o.Generation
						o.Status.Neighbors = nil
						for _, ref := range o.Spec.InterfaceRefs {
							o.Status.Neighbors = append(o.Status.Neighbors, v1alpha1.OSPFNeighbor{
								RouterID:       "192.0.2.254",
								Address:        "192.0.2.1",
								InterfaceRef:   v1alpha1.LocalObjectReference{Name: ref.Name},
								AdjacencyState: v1alpha1.OSPFNeighborStateFull,
							})
						}
						o.Status.Conditions = []metav1.Condition{
							{Type: v1alpha1.ConfiguredCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ConfiguredReason, ObservedGeneration: o.Generation, LastTransitionTime: metav1.Now()},
							{Type: v1alpha1.ReadyCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ReadyReason, ObservedGeneration: o.Generation, LastTransitionTime: metav1.Now()},
						}
						g.Expect(k8sClient.Status().Patch(ctx, o, client.MergeFrom(orig))).To(Succeed())
					}

					peers := &v1alpha1.BGPPeerList{}
					g.Expect(k8sClient.List(ctx, peers, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic.Name})).To(Succeed())
					g.Expect(peers.Items).To(HaveLen(expectedPeers))
					for i := range peers.Items {
						p := &peers.Items[i]
						orig := p.DeepCopy()
						p.Status.ObservedGeneration = p.Generation
						p.Status.SessionState = v1alpha1.BGPPeerSessionStateEstablished
						p.Status.Conditions = []metav1.Condition{
							{Type: v1alpha1.ConfiguredCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ConfiguredReason, ObservedGeneration: p.Generation, LastTransitionTime: metav1.Now()},
							{Type: v1alpha1.ReadyCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ReadyReason, ObservedGeneration: p.Generation, LastTransitionTime: metav1.Now()},
						}
						g.Expect(k8sClient.Status().Patch(ctx, p, client.MergeFrom(orig))).To(Succeed())
					}

					bgws := &nxv1alpha1.BorderGatewayList{}
					g.Expect(k8sClient.List(ctx, bgws, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic.Name})).To(Succeed())
					g.Expect(bgws.Items).To(HaveLen(expectedMembers))
					for i := range bgws.Items {
						b := &bgws.Items[i]
						orig := b.DeepCopy()
						b.Status.Conditions = []metav1.Condition{
							{Type: v1alpha1.ConfiguredCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ConfiguredReason, ObservedGeneration: b.Generation, LastTransitionTime: metav1.Now()},
							{Type: v1alpha1.ReadyCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ReadyReason, ObservedGeneration: b.Generation, LastTransitionTime: metav1.Now()},
						}
						g.Expect(k8sClient.Status().Patch(ctx, b, client.MergeFrom(orig))).To(Succeed())
					}

					cur := &evpnv1alpha1.Interconnect{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic), cur)).To(Succeed())
					g.Expect(cur.Status.Conditions).To(ContainElement(SatisfyAll(
						HaveField("Type", v1alpha1.ReadyCondition),
						HaveField("Status", metav1.ConditionTrue),
					)))
				}).Should(Succeed())
			}

			if convergeAll {
				convergeInterconnect(s1.ic, 2, 4)
				convergeInterconnect(s2.ic, 2, 4)
			}

			return ns, s1, s2
		}

		It("extends an L2 Network with one attachment per AZ onto all BGWs, handles BGW join/leave, un-extension, and is idempotent", func() {
			ns, s1, s2 := setupStretchedTwoSite(evpnv1alpha1.FabricRouteTargetAllocationSpec{
				Strategy:                 evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministrator,
				FixedGlobalAdministrator: new(int32(65000)),
			}, true)

			net := &overlayv1alpha1.Network{Name: "l2-stretched", Namespace: ns}
			Expect(k8sClient.Create(ctx, net)).To(Succeed())

			na1 := &overlayv1alpha1.NetworkAttachment{
				Name:      "l2-stretched-az1",
				Namespace: ns,
				Spec: overlayv1alpha1.NetworkAttachmentSpec{
					NetworkRef:        v1alpha1.LocalObjectReference{Name: net.Name},
					InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"site": "az1", "tenant": "l2"}},
					Encapsulation:     overlayv1alpha1.Encapsulation{Type: overlayv1alpha1.EncapsulationTypeVLAN, ID: 200},
				},
			}
			na2 := &overlayv1alpha1.NetworkAttachment{
				Name:      "l2-stretched-az2",
				Namespace: ns,
				Spec: overlayv1alpha1.NetworkAttachmentSpec{
					NetworkRef:        v1alpha1.LocalObjectReference{Name: net.Name},
					InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"site": "az2", "tenant": "l2"}},
					Encapsulation:     overlayv1alpha1.Encapsulation{Type: overlayv1alpha1.EncapsulationTypeVLAN, ID: 200},
				},
			}
			Expect(k8sClient.Create(ctx, na1)).To(Succeed())
			Expect(k8sClient.Create(ctx, na2)).To(Succeed())

			allBGWNames := []string{s1.bgws[0].Name, s1.bgws[1].Name, s2.bgws[0].Name, s2.bgws[1].Name}
			wantFabric := map[string]string{
				s1.bgws[0].Name: s1.fabric.Name,
				s1.bgws[1].Name: s1.fabric.Name,
				s2.bgws[0].Name: s2.fabric.Name,
				s2.bgws[1].Name: s2.fabric.Name,
			}

			By("Creating VLAN, bridged EVPNInstance, and MS-IR EVPNInstanceConfig on all 4 BGWs without SVIs")
			var vni int64
			Eventually(func(g Gomega) {
				cur := &overlayv1alpha1.Network{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(net), cur)).To(Succeed())
				g.Expect(cur.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition),
					HaveField("Status", metav1.ConditionTrue),
					HaveField("Reason", v1alpha1.ReadyReason),
				)))

				claim := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: "vni-" + hash(cur)}, claim)).To(Succeed())
				var err error
				vni, err = strconv.ParseInt(claim.Status.Value, 10, 32)
				g.Expect(err).NotTo(HaveOccurred())

				vlans := &v1alpha1.VLANList{}
				g.Expect(k8sClient.List(ctx, vlans, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.NetworkLabel: net.Name})).To(Succeed())
				var bgwVLANDevs []string
				for i := range vlans.Items {
					if metav1.IsControlledBy(&vlans.Items[i], cur) {
						g.Expect(vlans.Items[i].Spec.ID).To(Equal(int16(200)))
						g.Expect(vlans.Items[i].Labels).To(HaveKeyWithValue(evpnv1alpha1.FabricLabel, wantFabric[vlans.Items[i].Spec.DeviceRef.Name]))
						bgwVLANDevs = append(bgwVLANDevs, vlans.Items[i].Spec.DeviceRef.Name)
					}
				}
				g.Expect(bgwVLANDevs).To(ConsistOf(allBGWNames))

				cfgs := &nxv1alpha1.EVPNInstanceConfigList{}
				g.Expect(k8sClient.List(ctx, cfgs, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.NetworkLabel: net.Name})).To(Succeed())
				g.Expect(cfgs.Items).To(HaveLen(4))
				for i := range cfgs.Items {
					g.Expect(metav1.IsControlledBy(&cfgs.Items[i], cur)).To(BeTrue())
					g.Expect(cfgs.Items[i].Spec.MultisiteIngressReplication).To(Equal(nxv1alpha1.MultisiteIngReplEnabled))
				}

				evis := &v1alpha1.EVPNInstanceList{}
				g.Expect(k8sClient.List(ctx, evis, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.NetworkLabel: net.Name})).To(Succeed())
				wantRT := fmt.Sprintf("65000:%d", (int64(1)<<28)|vni)
				var bgwEVIDevs []string
				for i := range evis.Items {
					e := &evis.Items[i]
					if metav1.IsControlledBy(e, cur) {
						g.Expect(e.Spec.Type).To(Equal(v1alpha1.EVPNInstanceTypeBridged))
						g.Expect(e.Spec.VNI).To(Equal(int32(vni)))
						g.Expect(e.Spec.RouteDistinguisher).To(Equal(v1alpha1.RouteDistinguisherAuto))
						g.Expect(e.Spec.RouteTargets).To(Equal([]v1alpha1.EVPNRouteTarget{{Value: wantRT, Action: v1alpha1.RouteTargetActionBoth}}))
						g.Expect(e.Spec.SuppressARP).To(BeNil())
						g.Expect(e.Spec.ProviderConfigRef).NotTo(BeNil())
						g.Expect(e.Spec.ProviderConfigRef.Kind).To(Equal("EVPNInstanceConfig"))
						bgwEVIDevs = append(bgwEVIDevs, e.Spec.DeviceRef.Name)
					} else {
						// Leaf EVIs owned by NetworkAttachments must not carry multisite ingress-replication config.
						g.Expect(e.Spec.ProviderConfigRef).To(BeNil())
					}
				}
				g.Expect(bgwEVIDevs).To(ConsistOf(allBGWNames))
			}).Should(Succeed())

			By("Creating no SVI interfaces on BGWs")
			intfs := &v1alpha1.InterfaceList{}
			Expect(k8sClient.List(ctx, intfs, client.InNamespace(ns))).To(Succeed())
			for i := range intfs.Items {
				Expect(intfs.Items[i].Spec.Type).NotTo(Equal(v1alpha1.InterfaceTypeRoutedVLAN))
			}

			By("Performing zero Kubernetes writes on a repeated reconcile of the converged Network")
			wc := &writeCountingClient{Client: k8sManager.GetClient()}
			rec := &NetworkReconciler{Client: wc, Scheme: k8sManager.GetScheme()}
			_, err := rec.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(net)})
			Expect(err).NotTo(HaveOccurred())
			Expect(wc.writes).To(BeEmpty(), "expected zero writes on idempotent reconcile, got: %v", wc.writes)

			By("Adding a 3rd BGW to az1's Interconnect and verifying automatic L2 extension")
			bgw3 := &v1alpha1.Device{
				Name:      "az1-bgw-3",
				Namespace: ns,
				Labels:    map[string]string{"site": "az1"},
				Spec: v1alpha1.DeviceSpec{
					Provider: nxv1alpha1.GroupVersion.Group,
					Endpoint: v1alpha1.Endpoint{Address: "192.0.2.29:9339"},
				},
			}
			Expect(k8sClient.Create(ctx, bgw3)).To(Succeed())
			Expect(k8sClient.Create(ctx, &v1alpha1.Interface{
				Name:      "az1-bgw-3-uplink",
				Namespace: ns,
				Labels:    map[string]string{"site": "az1", "role": "uplink"},
				Spec:      v1alpha1.InterfaceSpec{DeviceRef: v1alpha1.LocalObjectReference{Name: bgw3.Name}, Name: "Ethernet1/1", AdminState: v1alpha1.AdminStateUp, Type: v1alpha1.InterfaceTypePhysical},
			})).To(Succeed())
			dci3 := &v1alpha1.Interface{
				Name:      "az1-bgw-3-dci",
				Namespace: ns,
				Spec:      v1alpha1.InterfaceSpec{DeviceRef: v1alpha1.LocalObjectReference{Name: bgw3.Name}, Name: "Ethernet1/2", AdminState: v1alpha1.AdminStateUp, Type: v1alpha1.InterfaceTypePhysical},
			}
			Expect(k8sClient.Create(ctx, dci3)).To(Succeed())

			Eventually(func(g Gomega) {
				curIC := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(s1.ic), curIC)).To(Succeed())
				curIC.Spec.InterfaceRefs = append(curIC.Spec.InterfaceRefs, evpnv1alpha1.InterconnectInterface{
					Name:    dci3.Name,
					Address: v1alpha1.MustParsePrefix("192.0.2.4/31"),
				})
				g.Expect(k8sClient.Update(ctx, curIC)).To(Succeed())
			}).Should(Succeed())

			// Converge the newly created bricks for az1-bgw-3 and az2's peers to it.
			Eventually(func(g Gomega) {
				for _, ic := range []*evpnv1alpha1.Interconnect{s1.ic, s2.ic} {
					ospfs := &v1alpha1.OSPFList{}
					g.Expect(k8sClient.List(ctx, ospfs, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic.Name})).To(Succeed())
					for i := range ospfs.Items {
						o := &ospfs.Items[i]
						if o.Status.ObservedGeneration == o.Generation {
							continue
						}
						orig := o.DeepCopy()
						o.Status.ObservedGeneration = o.Generation
						o.Status.Neighbors = []v1alpha1.OSPFNeighbor{{RouterID: "192.0.2.254", Address: "192.0.2.5", InterfaceRef: v1alpha1.LocalObjectReference{Name: o.Spec.InterfaceRefs[0].Name}, AdjacencyState: v1alpha1.OSPFNeighborStateFull}}
						o.Status.Conditions = []metav1.Condition{
							{Type: v1alpha1.ConfiguredCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ConfiguredReason, ObservedGeneration: o.Generation, LastTransitionTime: metav1.Now()},
							{Type: v1alpha1.ReadyCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ReadyReason, ObservedGeneration: o.Generation, LastTransitionTime: metav1.Now()},
						}
						g.Expect(k8sClient.Status().Patch(ctx, o, client.MergeFrom(orig))).To(Succeed())
					}
					peers := &v1alpha1.BGPPeerList{}
					g.Expect(k8sClient.List(ctx, peers, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic.Name})).To(Succeed())
					for i := range peers.Items {
						p := &peers.Items[i]
						if p.Status.ObservedGeneration == p.Generation && p.Status.SessionState == v1alpha1.BGPPeerSessionStateEstablished {
							continue
						}
						orig := p.DeepCopy()
						p.Status.ObservedGeneration = p.Generation
						p.Status.SessionState = v1alpha1.BGPPeerSessionStateEstablished
						p.Status.Conditions = []metav1.Condition{
							{Type: v1alpha1.ConfiguredCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ConfiguredReason, ObservedGeneration: p.Generation, LastTransitionTime: metav1.Now()},
							{Type: v1alpha1.ReadyCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ReadyReason, ObservedGeneration: p.Generation, LastTransitionTime: metav1.Now()},
						}
						g.Expect(k8sClient.Status().Patch(ctx, p, client.MergeFrom(orig))).To(Succeed())
					}
					bgws := &nxv1alpha1.BorderGatewayList{}
					g.Expect(k8sClient.List(ctx, bgws, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic.Name})).To(Succeed())
					for i := range bgws.Items {
						b := &bgws.Items[i]
						orig := b.DeepCopy()
						b.Status.Conditions = []metav1.Condition{
							{Type: v1alpha1.ConfiguredCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ConfiguredReason, ObservedGeneration: b.Generation, LastTransitionTime: metav1.Now()},
							{Type: v1alpha1.ReadyCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ReadyReason, ObservedGeneration: b.Generation, LastTransitionTime: metav1.Now()},
						}
						g.Expect(k8sClient.Status().Patch(ctx, b, client.MergeFrom(orig))).To(Succeed())
					}
				}
				evis := &v1alpha1.EVPNInstanceList{}
				g.Expect(k8sClient.List(ctx, evis, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.NetworkLabel: net.Name})).To(Succeed())
				var bgwDevs []string
				for i := range evis.Items {
					if metav1.IsControlledBy(&evis.Items[i], net) {
						bgwDevs = append(bgwDevs, evis.Items[i].Spec.DeviceRef.Name)
					}
				}
				g.Expect(bgwDevs).To(ConsistOf(append(allBGWNames, bgw3.Name)))
			}).Should(Succeed())

			By("Removing the 3rd BGW from az1's Interconnect and verifying its L2 bricks are pruned")
			Eventually(func(g Gomega) {
				curIC := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(s1.ic), curIC)).To(Succeed())
				curIC.Spec.InterfaceRefs = curIC.Spec.InterfaceRefs[:2]
				g.Expect(k8sClient.Update(ctx, curIC)).To(Succeed())
			}).Should(Succeed())

			Eventually(func(g Gomega) {
				evis := &v1alpha1.EVPNInstanceList{}
				g.Expect(k8sClient.List(ctx, evis, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.NetworkLabel: net.Name})).To(Succeed())
				var bgwDevs []string
				for i := range evis.Items {
					if metav1.IsControlledBy(&evis.Items[i], net) {
						bgwDevs = append(bgwDevs, evis.Items[i].Spec.DeviceRef.Name)
					}
				}
				g.Expect(bgwDevs).To(ConsistOf(allBGWNames))
				cfgs := &nxv1alpha1.EVPNInstanceConfigList{}
				g.Expect(k8sClient.List(ctx, cfgs, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.NetworkLabel: net.Name})).To(Succeed())
				g.Expect(cfgs.Items).To(HaveLen(4))
			}).Should(Succeed())

			By("Un-extending when the second AZ attachment is deleted (2 Fabrics -> 1 Fabric)")
			Expect(k8sClient.Delete(ctx, na2)).To(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(na2), &overlayv1alpha1.NetworkAttachment{}))).To(BeTrue())
			}).Should(Succeed())
			Expect(k8sClient.DeleteAllOf(ctx, &v1alpha1.EVPNInstance{}, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.NetworkAttachmentLabel: na2.Name})).To(Succeed())
			Expect(k8sClient.DeleteAllOf(ctx, &v1alpha1.VLAN{}, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.NetworkAttachmentLabel: na2.Name})).To(Succeed())

			Eventually(func(g Gomega) {
				cur := &overlayv1alpha1.Network{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(net), cur)).To(Succeed())
				g.Expect(cur.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionTrue),
				)))

				evis := &v1alpha1.EVPNInstanceList{}
				g.Expect(k8sClient.List(ctx, evis, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.NetworkLabel: net.Name})).To(Succeed())
				for i := range evis.Items {
					g.Expect(metav1.IsControlledBy(&evis.Items[i], cur)).To(BeFalse())
				}
				vlans := &v1alpha1.VLANList{}
				g.Expect(k8sClient.List(ctx, vlans, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.NetworkLabel: net.Name})).To(Succeed())
				for i := range vlans.Items {
					g.Expect(metav1.IsControlledBy(&vlans.Items[i], cur)).To(BeFalse())
				}
				cfgs := &nxv1alpha1.EVPNInstanceConfigList{}
				g.Expect(k8sClient.List(ctx, cfgs, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.NetworkLabel: net.Name})).To(Succeed())
				g.Expect(cfgs.Items).To(BeEmpty())

				claim := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: "vni-" + hash(cur)}, claim)).To(Succeed())
				var fabricRefs []metav1.OwnerReference
				g.Expect(claim.OwnerReferences).To(ContainElement(HaveField("Kind", "Fabric"), &fabricRefs))
				g.Expect(fabricRefs).To(HaveExactElements(HaveField("UID", s1.fabric.UID)))
			}).Should(Succeed())
		})

		It("extends pure L2 and routed multi-AZ Networks with ASNDerived RTs, validates anycast gateway MACs, and keeps local-only Networks off BGWs", func() {
			ns, s1, s2 := setupStretchedTwoSite(evpnv1alpha1.FabricRouteTargetAllocationSpec{
				Strategy: evpnv1alpha1.RouteTargetAllocationStrategyASNDerived,
			}, true)

			By("Stretching one L2 Network via a single NetworkAttachment selecting both AZs")
			stretched := &overlayv1alpha1.Network{Name: "l2-single-na", Namespace: ns}
			Expect(k8sClient.Create(ctx, stretched)).To(Succeed())
			Expect(k8sClient.Create(ctx, &overlayv1alpha1.NetworkAttachment{
				Name:      "l2-single-na-att",
				Namespace: ns,
				Spec: overlayv1alpha1.NetworkAttachmentSpec{
					NetworkRef:        v1alpha1.LocalObjectReference{Name: stretched.Name},
					InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"tenant": "l2"}},
					Encapsulation:     overlayv1alpha1.Encapsulation{Type: overlayv1alpha1.EncapsulationTypeVLAN, ID: 210},
				},
			})).To(Succeed())

			Eventually(func(g Gomega) {
				cur := &overlayv1alpha1.Network{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(stretched), cur)).To(Succeed())
				g.Expect(cur.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionTrue),
				)))

				claim := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: "vni-" + hash(cur)}, claim)).To(Succeed())
				vni, err := strconv.ParseInt(claim.Status.Value, 10, 32)
				g.Expect(err).NotTo(HaveOccurred())

				wantRT := map[string]string{
					s1.bgws[0].Name: fmt.Sprintf("65001:%d", (int64(1)<<28)|vni),
					s1.bgws[1].Name: fmt.Sprintf("65001:%d", (int64(1)<<28)|vni),
					s2.bgws[0].Name: fmt.Sprintf("65002:%d", (int64(1)<<28)|vni),
					s2.bgws[1].Name: fmt.Sprintf("65002:%d", (int64(1)<<28)|vni),
				}
				evis := &v1alpha1.EVPNInstanceList{}
				g.Expect(k8sClient.List(ctx, evis, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.NetworkLabel: stretched.Name})).To(Succeed())
				count := 0
				for i := range evis.Items {
					e := &evis.Items[i]
					if metav1.IsControlledBy(e, cur) {
						count++
						g.Expect(e.Spec.RouteTargets).To(Equal([]v1alpha1.EVPNRouteTarget{{Value: wantRT[e.Spec.DeviceRef.Name], Action: v1alpha1.RouteTargetActionBoth}}))
						g.Expect(e.Spec.ProviderConfigRef).NotTo(BeNil())
					}
				}
				g.Expect(count).To(Equal(4))
			}).Should(Succeed())

			By("Keeping a local-only L2 Network off the BGWs")
			localNet := &overlayv1alpha1.Network{Name: "l2-local", Namespace: ns}
			Expect(k8sClient.Create(ctx, localNet)).To(Succeed())
			Expect(k8sClient.Create(ctx, &overlayv1alpha1.NetworkAttachment{
				Name:      "l2-local-att",
				Namespace: ns,
				Spec: overlayv1alpha1.NetworkAttachmentSpec{
					NetworkRef:        v1alpha1.LocalObjectReference{Name: localNet.Name},
					InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"site": "az1", "tenant": "l2"}},
					Encapsulation:     overlayv1alpha1.Encapsulation{Type: overlayv1alpha1.EncapsulationTypeVLAN, ID: 220},
				},
			})).To(Succeed())
			Eventually(func(g Gomega) {
				cur := &overlayv1alpha1.Network{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(localNet), cur)).To(Succeed())
				g.Expect(cur.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionTrue),
				)))
			}).Should(Succeed())
			cfgs := &nxv1alpha1.EVPNInstanceConfigList{}
			Expect(k8sClient.List(ctx, cfgs, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.NetworkLabel: localNet.Name})).To(Succeed())
			Expect(cfgs.Items).To(BeEmpty())

			By("Extending a routed (L3) Network's L2 segment onto all BGWs without creating SVIs on BGWs")
			rd := &overlayv1alpha1.RoutingDomain{
				Name:      "rd-demo",
				Namespace: ns,
				Spec:      overlayv1alpha1.RoutingDomainSpec{Name: "TENANT-RD"},
			}
			Expect(k8sClient.Create(ctx, rd)).To(Succeed())
			routedNet := &overlayv1alpha1.Network{
				Name:      "l3-stretched",
				Namespace: ns,
				Spec: overlayv1alpha1.NetworkSpec{
					RoutingDomainRef: &v1alpha1.LocalObjectReference{Name: rd.Name},
					IPv4:             &overlayv1alpha1.IPv4{Address: v1alpha1.MustParsePrefix("172.16.230.1/24")},
				},
			}
			Expect(k8sClient.Create(ctx, routedNet)).To(Succeed())
			Expect(k8sClient.Create(ctx, &overlayv1alpha1.NetworkAttachment{
				Name:      "l3-stretched-att",
				Namespace: ns,
				Spec: overlayv1alpha1.NetworkAttachmentSpec{
					NetworkRef:        v1alpha1.LocalObjectReference{Name: routedNet.Name},
					InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"tenant": "l2"}},
					Encapsulation:     overlayv1alpha1.Encapsulation{Type: overlayv1alpha1.EncapsulationTypeVLAN, ID: 230},
				},
			})).To(Succeed())
			Eventually(func(g Gomega) {
				cur := &overlayv1alpha1.Network{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(routedNet), cur)).To(Succeed())
				g.Expect(cur.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionTrue),
				)))

				g.Expect(k8sClient.List(ctx, cfgs, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.NetworkLabel: routedNet.Name})).To(Succeed())
				g.Expect(cfgs.Items).To(HaveLen(4))

				evis := &v1alpha1.EVPNInstanceList{}
				g.Expect(k8sClient.List(ctx, evis, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.NetworkLabel: routedNet.Name})).To(Succeed())
				bgwEVIs := 0
				for i := range evis.Items {
					if metav1.IsControlledBy(&evis.Items[i], cur) {
						bgwEVIs++
						g.Expect(evis.Items[i].Spec.Type).To(Equal(v1alpha1.EVPNInstanceTypeBridged))
						g.Expect(evis.Items[i].Spec.ProviderConfigRef).NotTo(BeNil())
					}
				}
				g.Expect(bgwEVIs).To(Equal(4))
			}).Should(Succeed())

			By("Ensuring no RoutedVLAN SVI is created on any BGW device")
			bgwNames := map[string]struct{}{}
			for _, bgw := range append(slices.Clone(s1.bgws), s2.bgws...) {
				bgwNames[bgw.Name] = struct{}{}
			}
			intfs := &v1alpha1.InterfaceList{}
			Expect(k8sClient.List(ctx, intfs, client.InNamespace(ns))).To(Succeed())
			for i := range intfs.Items {
				if _, isBGW := bgwNames[intfs.Items[i].Spec.DeviceRef.Name]; isBGW {
					Expect(intfs.Items[i].Spec.Type).NotTo(Equal(v1alpha1.InterfaceTypeRoutedVLAN))
				}
			}

			By("Rejecting a routed stretched Network when Fabrics have different anycast gateway virtual MACs and recovering once aligned")
			Eventually(func(g Gomega) {
				f1 := &evpnv1alpha1.Fabric{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(s1.fabric), f1)).To(Succeed())
				f1.Spec.VTEP.AnycastGateway = &evpnv1alpha1.FabricAnycastGatewaySpec{VirtualMAC: "f0:0c:c1:5c:00:00"}
				g.Expect(k8sClient.Update(ctx, f1)).To(Succeed())
				f2 := &evpnv1alpha1.Fabric{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(s2.fabric), f2)).To(Succeed())
				f2.Spec.VTEP.AnycastGateway = &evpnv1alpha1.FabricAnycastGatewaySpec{VirtualMAC: "f0:0c:c1:5c:00:01"}
				g.Expect(k8sClient.Update(ctx, f2)).To(Succeed())
			}).Should(Succeed())

			routedMismatch := &overlayv1alpha1.Network{
				Name:      "l3-mac-mismatch",
				Namespace: ns,
				Spec: overlayv1alpha1.NetworkSpec{
					RoutingDomainRef: &v1alpha1.LocalObjectReference{Name: rd.Name},
					IPv4:             &overlayv1alpha1.IPv4{Address: v1alpha1.MustParsePrefix("172.16.231.1/24")},
				},
			}
			Expect(k8sClient.Create(ctx, routedMismatch)).To(Succeed())
			Expect(k8sClient.Create(ctx, &overlayv1alpha1.NetworkAttachment{
				Name:      "l3-mac-mismatch-att",
				Namespace: ns,
				Spec: overlayv1alpha1.NetworkAttachmentSpec{
					NetworkRef:        v1alpha1.LocalObjectReference{Name: routedMismatch.Name},
					InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"tenant": "l2"}},
					Encapsulation:     overlayv1alpha1.Encapsulation{Type: overlayv1alpha1.EncapsulationTypeVLAN, ID: 231},
				},
			})).To(Succeed())

			Eventually(func(g Gomega) {
				cur := &overlayv1alpha1.Network{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(routedMismatch), cur)).To(Succeed())
				g.Expect(cur.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition),
					HaveField("Status", metav1.ConditionFalse),
					HaveField("Reason", evpnv1alpha1.FabricConflictReason),
					HaveField("Message", ContainSubstring("anycast gateway virtual MAC")),
				)))
			}).Should(Succeed())
			Expect(k8sClient.List(ctx, cfgs, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.NetworkLabel: routedMismatch.Name})).To(Succeed())
			Expect(cfgs.Items).To(BeEmpty())

			By("Keeping the pure L2 stretched Network unaffected by the gateway MAC mismatch")
			curL2 := &overlayv1alpha1.Network{}
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(stretched), curL2)).To(Succeed())
			Expect(curL2.Status.Conditions).To(ContainElement(SatisfyAll(
				HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionTrue),
			)))

			By("Aligning the Fabric gateway MAC (case-insensitively) and observing recovery")
			Eventually(func(g Gomega) {
				f2 := &evpnv1alpha1.Fabric{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(s2.fabric), f2)).To(Succeed())
				f2.Spec.VTEP.AnycastGateway = &evpnv1alpha1.FabricAnycastGatewaySpec{VirtualMAC: "F0:0C:C1:5C:00:00"}
				g.Expect(k8sClient.Update(ctx, f2)).To(Succeed())
			}).Should(Succeed())
			Eventually(func(g Gomega) {
				cur := &overlayv1alpha1.Network{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(routedMismatch), cur)).To(Succeed())
				g.Expect(cur.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionTrue),
				)))
				g.Expect(k8sClient.List(ctx, cfgs, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.NetworkLabel: routedMismatch.Name})).To(Succeed())
				g.Expect(cfgs.Items).To(HaveLen(4))
			}).Should(Succeed())
		})

		It("waits for Ready Interconnects, rejects VLAN mismatches and BGW VLAN collisions, and enforces deletion order", func() {
			ns, s1, s2 := setupStretchedTwoSite(evpnv1alpha1.FabricRouteTargetAllocationSpec{
				Strategy:                 evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministrator,
				FixedGlobalAdministrator: new(int32(65000)),
			}, false)

			By("Waiting with Ready=False while Interconnects are not yet Ready")
			netA := &overlayv1alpha1.Network{Name: "l2-a", Namespace: ns}
			Expect(k8sClient.Create(ctx, netA)).To(Succeed())
			naA1 := &overlayv1alpha1.NetworkAttachment{
				Name:      "l2-a-az1",
				Namespace: ns,
				Spec: overlayv1alpha1.NetworkAttachmentSpec{
					NetworkRef:        v1alpha1.LocalObjectReference{Name: netA.Name},
					InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"site": "az1", "tenant": "l2"}},
					Encapsulation:     overlayv1alpha1.Encapsulation{Type: overlayv1alpha1.EncapsulationTypeVLAN, ID: 300},
				},
			}
			naA2 := &overlayv1alpha1.NetworkAttachment{
				Name:      "l2-a-az2",
				Namespace: ns,
				Spec: overlayv1alpha1.NetworkAttachmentSpec{
					NetworkRef:        v1alpha1.LocalObjectReference{Name: netA.Name},
					InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"site": "az2", "tenant": "l2"}},
					Encapsulation:     overlayv1alpha1.Encapsulation{Type: overlayv1alpha1.EncapsulationTypeVLAN, ID: 300},
				},
			}
			Expect(k8sClient.Create(ctx, naA1)).To(Succeed())
			Expect(k8sClient.Create(ctx, naA2)).To(Succeed())

			Eventually(func(g Gomega) {
				cur := &overlayv1alpha1.Network{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(netA), cur)).To(Succeed())
				g.Expect(cur.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition),
					HaveField("Status", metav1.ConditionFalse),
					HaveField("Reason", v1alpha1.WaitingForDependenciesReason),
				)))
			}).Should(Succeed())
			cfgs := &nxv1alpha1.EVPNInstanceConfigList{}
			Expect(k8sClient.List(ctx, cfgs, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.NetworkLabel: netA.Name})).To(Succeed())
			Expect(cfgs.Items).To(BeEmpty())

			By("Realizing netA automatically once both Interconnects become Ready")
			Eventually(func(g Gomega) {
				for _, ic := range []*evpnv1alpha1.Interconnect{s1.ic, s2.ic} {
					ospfs := &v1alpha1.OSPFList{}
					g.Expect(k8sClient.List(ctx, ospfs, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic.Name})).To(Succeed())
					g.Expect(ospfs.Items).To(HaveLen(2))
					for i := range ospfs.Items {
						o := &ospfs.Items[i]
						orig := o.DeepCopy()
						o.Status.ObservedGeneration = o.Generation
						o.Status.Neighbors = []v1alpha1.OSPFNeighbor{{RouterID: "192.0.2.254", Address: "192.0.2.1", InterfaceRef: v1alpha1.LocalObjectReference{Name: o.Spec.InterfaceRefs[0].Name}, AdjacencyState: v1alpha1.OSPFNeighborStateFull}}
						o.Status.Conditions = []metav1.Condition{
							{Type: v1alpha1.ConfiguredCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ConfiguredReason, ObservedGeneration: o.Generation, LastTransitionTime: metav1.Now()},
							{Type: v1alpha1.ReadyCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ReadyReason, ObservedGeneration: o.Generation, LastTransitionTime: metav1.Now()},
						}
						g.Expect(k8sClient.Status().Patch(ctx, o, client.MergeFrom(orig))).To(Succeed())
					}
					peers := &v1alpha1.BGPPeerList{}
					g.Expect(k8sClient.List(ctx, peers, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic.Name})).To(Succeed())
					g.Expect(peers.Items).To(HaveLen(4))
					for i := range peers.Items {
						p := &peers.Items[i]
						orig := p.DeepCopy()
						p.Status.ObservedGeneration = p.Generation
						p.Status.SessionState = v1alpha1.BGPPeerSessionStateEstablished
						p.Status.Conditions = []metav1.Condition{
							{Type: v1alpha1.ConfiguredCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ConfiguredReason, ObservedGeneration: p.Generation, LastTransitionTime: metav1.Now()},
							{Type: v1alpha1.ReadyCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ReadyReason, ObservedGeneration: p.Generation, LastTransitionTime: metav1.Now()},
						}
						g.Expect(k8sClient.Status().Patch(ctx, p, client.MergeFrom(orig))).To(Succeed())
					}
					bgws := &nxv1alpha1.BorderGatewayList{}
					g.Expect(k8sClient.List(ctx, bgws, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic.Name})).To(Succeed())
					g.Expect(bgws.Items).To(HaveLen(2))
					for i := range bgws.Items {
						b := &bgws.Items[i]
						orig := b.DeepCopy()
						b.Status.Conditions = []metav1.Condition{
							{Type: v1alpha1.ConfiguredCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ConfiguredReason, ObservedGeneration: b.Generation, LastTransitionTime: metav1.Now()},
							{Type: v1alpha1.ReadyCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ReadyReason, ObservedGeneration: b.Generation, LastTransitionTime: metav1.Now()},
						}
						g.Expect(k8sClient.Status().Patch(ctx, b, client.MergeFrom(orig))).To(Succeed())
					}
				}
				cur := &overlayv1alpha1.Network{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(netA), cur)).To(Succeed())
				g.Expect(cur.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionTrue),
				)))
			}).Should(Succeed())

			By("Rejecting a stretched Network whose attachments specify different VLAN IDs")
			mismatch := &overlayv1alpha1.Network{Name: "l2-mismatch", Namespace: ns}
			Expect(k8sClient.Create(ctx, mismatch)).To(Succeed())
			Expect(k8sClient.Create(ctx, &overlayv1alpha1.NetworkAttachment{
				Name:      "l2-mismatch-az1",
				Namespace: ns,
				Spec: overlayv1alpha1.NetworkAttachmentSpec{
					NetworkRef:        v1alpha1.LocalObjectReference{Name: mismatch.Name},
					InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"site": "az1", "tenant": "l2"}},
					Encapsulation:     overlayv1alpha1.Encapsulation{Type: overlayv1alpha1.EncapsulationTypeVLAN, ID: 310},
				},
			})).To(Succeed())
			Expect(k8sClient.Create(ctx, &overlayv1alpha1.NetworkAttachment{
				Name:      "l2-mismatch-az2",
				Namespace: ns,
				Spec: overlayv1alpha1.NetworkAttachmentSpec{
					NetworkRef:        v1alpha1.LocalObjectReference{Name: mismatch.Name},
					InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"site": "az2", "tenant": "l2"}},
					Encapsulation:     overlayv1alpha1.Encapsulation{Type: overlayv1alpha1.EncapsulationTypeVLAN, ID: 311},
				},
			})).To(Succeed())
			Eventually(func(g Gomega) {
				cur := &overlayv1alpha1.Network{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(mismatch), cur)).To(Succeed())
				g.Expect(cur.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition),
					HaveField("Status", metav1.ConditionFalse),
					HaveField("Reason", evpnv1alpha1.EncapsulationConflictReason),
				)))
			}).Should(Succeed())
			Expect(k8sClient.List(ctx, cfgs, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.NetworkLabel: mismatch.Name})).To(Succeed())
			Expect(cfgs.Items).To(BeEmpty())

			By("Reporting ResourceConflict when a second stretched Network requests the same VLAN ID on BGWs")
			// Use separate leaves so the leaf attachments don't collide, isolating the BGW VLAN 300 collision.
			leaf1b := &v1alpha1.Device{
				Name:      "az1-leaf-b",
				Namespace: ns,
				Labels:    map[string]string{"site": "az1"},
				Spec:      v1alpha1.DeviceSpec{Provider: nxv1alpha1.GroupVersion.Group, Endpoint: v1alpha1.Endpoint{Address: "192.0.2.151:9339"}},
			}
			leaf2b := &v1alpha1.Device{
				Name:      "az2-leaf-b",
				Namespace: ns,
				Labels:    map[string]string{"site": "az2"},
				Spec:      v1alpha1.DeviceSpec{Provider: nxv1alpha1.GroupVersion.Group, Endpoint: v1alpha1.Endpoint{Address: "192.0.2.152:9339"}},
			}
			Expect(k8sClient.Create(ctx, leaf1b)).To(Succeed())
			Expect(k8sClient.Create(ctx, leaf2b)).To(Succeed())
			for _, dev := range []*v1alpha1.Device{leaf1b, leaf2b} {
				Expect(k8sClient.Create(ctx, &v1alpha1.Interface{
					Name:      dev.Name + "-host",
					Namespace: ns,
					Labels:    map[string]string{"tenant": "l2-b"},
					Spec:      v1alpha1.InterfaceSpec{DeviceRef: v1alpha1.LocalObjectReference{Name: dev.Name}, Name: "Ethernet1/4", AdminState: v1alpha1.AdminStateUp, Type: v1alpha1.InterfaceTypePhysical, Switchport: &v1alpha1.Switchport{Mode: v1alpha1.SwitchportModeTrunk}},
				})).To(Succeed())
			}
			netB := &overlayv1alpha1.Network{Name: "l2-b", Namespace: ns}
			Expect(k8sClient.Create(ctx, netB)).To(Succeed())
			Expect(k8sClient.Create(ctx, &overlayv1alpha1.NetworkAttachment{
				Name:      "l2-b-att",
				Namespace: ns,
				Spec: overlayv1alpha1.NetworkAttachmentSpec{
					NetworkRef:        v1alpha1.LocalObjectReference{Name: netB.Name},
					InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"tenant": "l2-b"}},
					Encapsulation:     overlayv1alpha1.Encapsulation{Type: overlayv1alpha1.EncapsulationTypeVLAN, ID: 300},
				},
			})).To(Succeed())
			Eventually(func(g Gomega) {
				cur := &overlayv1alpha1.Network{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(netB), cur)).To(Succeed())
				g.Expect(cur.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition),
					HaveField("Status", metav1.ConditionFalse),
					HaveField("Reason", evpnv1alpha1.ResourceConflictReason),
				)))
			}).Should(Succeed())

			By("Keeping referenced BGW VLAN, EVPNInstanceConfig, and VNI Claim alive while a BGW EVI finalizes, then unblocking netB")
			const holdFinalizer = "test.wireapi.dev/hold"
			evis := &v1alpha1.EVPNInstanceList{}
			Expect(k8sClient.List(ctx, evis, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.NetworkLabel: netA.Name})).To(Succeed())
			var heldEVI *v1alpha1.EVPNInstance
			for i := range evis.Items {
				if metav1.IsControlledBy(&evis.Items[i], netA) {
					heldEVI = evis.Items[i].DeepCopy()
					break
				}
			}
			Expect(heldEVI).NotTo(BeNil())
			heldVLANName := heldEVI.Spec.VLANRef.Name
			heldCfgName := heldEVI.Spec.ProviderConfigRef.Name
			origEVI := heldEVI.DeepCopy()
			controllerutil.AddFinalizer(heldEVI, holdFinalizer)
			Expect(k8sClient.Patch(ctx, heldEVI, client.MergeFrom(origEVI))).To(Succeed())

			// Delete netA's attachments and netA itself.
			Expect(k8sClient.Delete(ctx, naA1)).To(Succeed())
			Expect(k8sClient.Delete(ctx, naA2)).To(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(naA1), &overlayv1alpha1.NetworkAttachment{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(naA2), &overlayv1alpha1.NetworkAttachment{}))).To(BeTrue())
			}).Should(Succeed())
			Expect(k8sClient.DeleteAllOf(ctx, &v1alpha1.EVPNInstance{}, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.NetworkAttachmentLabel: naA1.Name})).To(Succeed())
			Expect(k8sClient.DeleteAllOf(ctx, &v1alpha1.EVPNInstance{}, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.NetworkAttachmentLabel: naA2.Name})).To(Succeed())
			Expect(k8sClient.Delete(ctx, netA)).To(Succeed())

			claimKey := client.ObjectKey{Namespace: ns, Name: "vni-" + hash(netA)}
			Eventually(func(g Gomega) {
				cur := &v1alpha1.EVPNInstance{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(heldEVI), cur)).To(Succeed())
				g.Expect(cur.DeletionTimestamp.IsZero()).To(BeFalse())
			}).Should(Succeed())

			Consistently(func(g Gomega) {
				vlan := &v1alpha1.VLAN{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: heldVLANName}, vlan)).To(Succeed())
				g.Expect(vlan.DeletionTimestamp.IsZero()).To(BeTrue())
				cfg := &nxv1alpha1.EVPNInstanceConfig{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: heldCfgName}, cfg)).To(Succeed())
				g.Expect(cfg.DeletionTimestamp.IsZero()).To(BeTrue())
				claim := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, claimKey, claim)).To(Succeed())
				g.Expect(claim.DeletionTimestamp.IsZero()).To(BeTrue())
			}).Should(Succeed())

			// Release the held EVI finalizer; netA finishes deleting and netB recovers automatically.
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(heldEVI), heldEVI)).To(Succeed())
			origEVI = heldEVI.DeepCopy()
			controllerutil.RemoveFinalizer(heldEVI, holdFinalizer)
			Expect(k8sClient.Patch(ctx, heldEVI, client.MergeFrom(origEVI))).To(Succeed())

			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(netA), &overlayv1alpha1.Network{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: heldVLANName}, &v1alpha1.VLAN{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: heldCfgName}, &nxv1alpha1.EVPNInstanceConfig{}))).To(BeTrue())
				curB := &overlayv1alpha1.Network{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(netB), curB)).To(Succeed())
				g.Expect(curB.Status.Conditions).To(ContainElement(SatisfyAll(
					HaveField("Type", v1alpha1.ReadyCondition), HaveField("Status", metav1.ConditionTrue),
				)))
			}).Should(Succeed())
		})
	})
})
