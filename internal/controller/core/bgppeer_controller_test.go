// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/conditions"
)

var _ = Describe("BGPPeer Controller", func() {
	Context("When reconciling a resource", func() {
		const host = "10.0.0.1"
		var device *v1alpha1.Device

		BeforeEach(func() {
			By("Creating a Device resource for testing")
			device = &v1alpha1.Device{
				GenerateName: "test-bgppeer-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.DeviceSpec{
					Endpoint: v1alpha1.Endpoint{
						Address: "192.168.10.2:9339",
					},
					Provider: "test-provider",
				},
			}
			Expect(k8sClient.Create(ctx, device)).To(Succeed())

			By("Waiting for the Device to be created")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.Device{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(device), resource)).To(Succeed())
			}).Should(Succeed())
		})

		AfterEach(func() {
			// Use the manager client for MatchingFields queries — the direct k8sClient
			// does not have the custom field indexes registered on the API server.
			By("Cleaning up BGPPeer resources for this device")
			peerList := &v1alpha1.BGPPeerList{}
			Expect(k8sManager.GetClient().List(ctx, peerList, client.InNamespace(metav1.NamespaceDefault), client.MatchingFields{v1alpha1.DeviceRefIndexKey: device.Name})).To(Succeed())
			for i := range peerList.Items {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &peerList.Items[i]))).To(Succeed())
			}
			By("Waiting for BGPPeer resources to be fully deleted")
			Eventually(func(g Gomega) {
				list := &v1alpha1.BGPPeerList{}
				g.Expect(k8sManager.GetClient().List(ctx, list, client.InNamespace(metav1.NamespaceDefault), client.MatchingFields{v1alpha1.DeviceRefIndexKey: device.Name})).To(Succeed())
				g.Expect(list.Items).To(BeEmpty())
			}).Should(Succeed())

			By("Cleaning up BGP resources for this device")
			bgpList := &v1alpha1.BGPList{}
			Expect(k8sManager.GetClient().List(ctx, bgpList, client.InNamespace(metav1.NamespaceDefault), client.MatchingFields{v1alpha1.DeviceRefIndexKey: device.Name})).To(Succeed())
			for i := range bgpList.Items {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &bgpList.Items[i]))).To(Succeed())
			}
			By("Waiting for BGP resources to be fully deleted")
			Eventually(func(g Gomega) {
				list := &v1alpha1.BGPList{}
				g.Expect(k8sManager.GetClient().List(ctx, list, client.InNamespace(metav1.NamespaceDefault), client.MatchingFields{v1alpha1.DeviceRefIndexKey: device.Name})).To(Succeed())
				g.Expect(list.Items).To(BeEmpty())
			}).Should(Succeed())

			By("Cleaning up RoutingPolicy resources for this device")
			policyList := &v1alpha1.RoutingPolicyList{}
			Expect(k8sManager.GetClient().List(ctx, policyList, client.InNamespace(metav1.NamespaceDefault), client.MatchingFields{v1alpha1.DeviceRefIndexKey: device.Name})).To(Succeed())
			for i := range policyList.Items {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &policyList.Items[i]))).To(Succeed())
			}
			By("Waiting for RoutingPolicy resources to be fully deleted")
			Eventually(func(g Gomega) {
				list := &v1alpha1.RoutingPolicyList{}
				g.Expect(k8sManager.GetClient().List(ctx, list, client.InNamespace(metav1.NamespaceDefault), client.MatchingFields{v1alpha1.DeviceRefIndexKey: device.Name})).To(Succeed())
				g.Expect(list.Items).To(BeEmpty())
			}).Should(Succeed())

			By("Cleaning up Interface resources for this device")
			intfList := &v1alpha1.InterfaceList{}
			Expect(k8sManager.GetClient().List(ctx, intfList, client.InNamespace(metav1.NamespaceDefault), client.MatchingFields{v1alpha1.DeviceRefIndexKey: device.Name})).To(Succeed())
			for i := range intfList.Items {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &intfList.Items[i]))).To(Succeed())
			}
			By("Waiting for Interface resources to be fully deleted")
			Eventually(func(g Gomega) {
				list := &v1alpha1.InterfaceList{}
				g.Expect(k8sManager.GetClient().List(ctx, list, client.InNamespace(metav1.NamespaceDefault), client.MatchingFields{v1alpha1.DeviceRefIndexKey: device.Name})).To(Succeed())
				g.Expect(list.Items).To(BeEmpty())
			}).Should(Succeed())

			By("Verifying BGP peer is removed from the provider")
			Eventually(func(g Gomega) {
				g.Expect(testDevices.StateFor(device.Name).BGPPeers.Len()).To(Equal(0), "Provider should not have any BGP peers configured")
			}).Should(Succeed())

			By("Deleting the Device resource")
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, device))).To(Succeed())
		})

		It("Should successfully reconcile a BGP peer", func() {
			By("Creating a BGP resource for the Device")
			bgp := &v1alpha1.BGP{
				GenerateName: "test-bgppeer-bgp-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					ASNumber:  intstr.FromInt(65000),
					RouterID:  "10.0.0.10",
				},
			}
			Expect(k8sClient.Create(ctx, bgp)).To(Succeed())

			By("Waiting for the BGP resource to be fully configured")
			Eventually(func(g Gomega) {
				b := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), b)).To(Succeed())
				g.Expect(conditions.IsConfigured(b)).To(BeTrue())
			}).Should(Succeed())

			By("Creating a BGPPeer resource")
			bgppeer := &v1alpha1.BGPPeer{
				GenerateName: "test-bgppeer-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPPeerSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					BgpRef:    v1alpha1.LocalObjectReference{Name: bgp.Name},
					Address:   host,
					ASNumber:  intstr.FromInt(65000),
				},
			}
			Expect(k8sClient.Create(ctx, bgppeer)).To(Succeed())

			By("Verifying the controller adds a finalizer")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGPPeer{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgppeer), resource)).To(Succeed())
				g.Expect(controllerutil.ContainsFinalizer(resource, v1alpha1.FinalizerName)).To(BeTrue())
			}).Should(Succeed())

			By("Verifying the controller adds the device label")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGPPeer{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgppeer), resource)).To(Succeed())
				g.Expect(resource.Labels).To(HaveKeyWithValue(v1alpha1.DeviceLabel, device.Name))
			}).Should(Succeed())

			By("Verifying the controller sets the device as owner reference")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGPPeer{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgppeer), resource)).To(Succeed())
				g.Expect(resource.OwnerReferences).To(HaveLen(1))
				g.Expect(resource.OwnerReferences[0].Kind).To(Equal("Device"))
				g.Expect(resource.OwnerReferences[0].Name).To(Equal(device.Name))
			}).Should(Succeed())

			By("Verifying the controller updates the status conditions")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGPPeer{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgppeer), resource)).To(Succeed())
				g.Expect(resource.Status.Conditions).To(HaveLen(4))
				g.Expect(resource.Status.Conditions[0].Type).To(Equal(v1alpha1.ReadyCondition))
				g.Expect(resource.Status.Conditions[0].Status).To(Equal(metav1.ConditionTrue))
				g.Expect(resource.Status.Conditions[1].Type).To(Equal(v1alpha1.ConfiguredCondition))
				g.Expect(resource.Status.Conditions[1].Status).To(Equal(metav1.ConditionTrue))
				g.Expect(resource.Status.Conditions[2].Type).To(Equal(v1alpha1.OperationalCondition))
				g.Expect(resource.Status.Conditions[2].Status).To(Equal(metav1.ConditionTrue))
				g.Expect(resource.Status.Conditions[3].Type).To(Equal(v1alpha1.PausedCondition))
				g.Expect(resource.Status.Conditions[3].Status).To(Equal(metav1.ConditionFalse))
			}).Should(Succeed())

			By("Verifying the BGP peer is configured in the provider")
			Eventually(func(g Gomega) {
				g.Expect(testDevices.StateFor(device.Name).BGPPeers.Has(host)).To(BeTrue(), "Provider should have BGP peer configured")
			}).Should(Succeed())
		})

		It("Should successfully reconcile a BGP peer with local address", func() {
			By("Creating a BGP resource for the Device")
			bgp := &v1alpha1.BGP{
				GenerateName: "test-bgppeer-bgp-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					ASNumber:  intstr.FromInt(65000),
					RouterID:  "10.0.0.10",
				},
			}
			Expect(k8sClient.Create(ctx, bgp)).To(Succeed())

			By("Waiting for the BGP resource to be fully configured")
			Eventually(func(g Gomega) {
				b := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), b)).To(Succeed())
				g.Expect(conditions.IsConfigured(b)).To(BeTrue())
			}).Should(Succeed())

			By("Creating a Loopback Interface resource on the same device")
			intf := &v1alpha1.Interface{
				GenerateName: "test-bgppeer-intf-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.InterfaceSpec{
					DeviceRef:  v1alpha1.LocalObjectReference{Name: device.Name},
					Name:       "Loopback0",
					AdminState: v1alpha1.AdminStateUp,
					Type:       v1alpha1.InterfaceTypeLoopback,
				},
			}
			Expect(k8sClient.Create(ctx, intf)).To(Succeed())

			By("Creating a BGPPeer resource with LocalAddress pointing to the Interface")
			bgppeer := &v1alpha1.BGPPeer{
				GenerateName: "test-bgppeer-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPPeerSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					BgpRef:    v1alpha1.LocalObjectReference{Name: bgp.Name},
					Address:   host,
					ASNumber:  intstr.FromInt(65000),
					LocalAddress: &v1alpha1.BGPPeerLocalAddress{
						InterfaceRef: v1alpha1.LocalObjectReference{Name: intf.Name},
					},
				},
			}
			Expect(k8sClient.Create(ctx, bgppeer)).To(Succeed())

			By("Verifying the controller updates the status conditions successfully")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGPPeer{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgppeer), resource)).To(Succeed())
				g.Expect(resource.Status.Conditions).To(HaveLen(4))
				g.Expect(resource.Status.Conditions[0].Type).To(Equal(v1alpha1.ReadyCondition))
				g.Expect(resource.Status.Conditions[0].Status).To(Equal(metav1.ConditionTrue))
				g.Expect(resource.Status.Conditions[1].Type).To(Equal(v1alpha1.ConfiguredCondition))
				g.Expect(resource.Status.Conditions[1].Status).To(Equal(metav1.ConditionTrue))
				g.Expect(resource.Status.Conditions[2].Type).To(Equal(v1alpha1.OperationalCondition))
				g.Expect(resource.Status.Conditions[2].Status).To(Equal(metav1.ConditionTrue))
				g.Expect(resource.Status.Conditions[3].Type).To(Equal(v1alpha1.PausedCondition))
				g.Expect(resource.Status.Conditions[3].Status).To(Equal(metav1.ConditionFalse))
			}).Should(Succeed())

			By("Verifying the BGP peer is configured in the provider")
			Eventually(func(g Gomega) {
				g.Expect(testDevices.StateFor(device.Name).BGPPeers.Has(host)).To(BeTrue(), "Provider should have BGP peer configured")
			}).Should(Succeed())
		})

		It("Should handle local address reference to non-existing Interface", func() {
			By("Creating a BGP resource for the Device")
			bgp := &v1alpha1.BGP{
				GenerateName: "test-bgppeer-bgp-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					ASNumber:  intstr.FromInt(65000),
					RouterID:  "10.0.0.10",
				},
			}
			Expect(k8sClient.Create(ctx, bgp)).To(Succeed())

			By("Waiting for the BGP resource to be fully configured")
			Eventually(func(g Gomega) {
				b := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), b)).To(Succeed())
				g.Expect(conditions.IsConfigured(b)).To(BeTrue())
			}).Should(Succeed())

			By("Creating a BGPPeer resource with LocalAddress pointing to a non-existent Interface")
			bgppeer := &v1alpha1.BGPPeer{
				GenerateName: "test-bgppeer-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPPeerSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					BgpRef:    v1alpha1.LocalObjectReference{Name: bgp.Name},
					Address:   host,
					ASNumber:  intstr.FromInt(65000),
					LocalAddress: &v1alpha1.BGPPeerLocalAddress{
						InterfaceRef: v1alpha1.LocalObjectReference{Name: "non-existing-interface"},
					},
				},
			}
			Expect(k8sClient.Create(ctx, bgppeer)).To(Succeed())

			By("Waiting for BGPPeer's condition to be fully consistent")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGPPeer{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgppeer), resource)).To(Succeed())
				g.Expect(resource.Status.Conditions).NotTo(BeEmpty())
				g.Expect(conditions.IsConfigured(resource)).To(BeFalse()) // checks ObservedGeneration too
			}).Should(Succeed())

			By("Verifying the controller sets Interface not found status")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGPPeer{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgppeer), resource)).To(Succeed())
				g.Expect(resource.Status.Conditions).To(HaveLen(4))
				g.Expect(resource.Status.Conditions[0].Type).To(Equal(v1alpha1.ReadyCondition))
				g.Expect(resource.Status.Conditions[0].Status).To(Equal(metav1.ConditionFalse))
				g.Expect(resource.Status.Conditions[1].Type).To(Equal(v1alpha1.ConfiguredCondition))
				g.Expect(resource.Status.Conditions[1].Status).To(Equal(metav1.ConditionFalse))
				g.Expect(resource.Status.Conditions[1].Reason).To(Equal(v1alpha1.InterfaceNotFoundReason))
				g.Expect(resource.Status.Conditions[2].Type).To(Equal(v1alpha1.OperationalCondition))
				g.Expect(resource.Status.Conditions[2].Status).To(Equal(metav1.ConditionUnknown))
				g.Expect(resource.Status.Conditions[3].Type).To(Equal(v1alpha1.PausedCondition))
				g.Expect(resource.Status.Conditions[3].Status).To(Equal(metav1.ConditionFalse))
			}).Should(Succeed())
		})

		It("Should handle peer interface reference to non-existing Interface", func() {
			By("Creating a BGP resource for the Device")
			bgp := &v1alpha1.BGP{
				GenerateName: "test-bgp-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					ASNumber:  intstr.FromInt(65000),
					RouterID:  "10.0.0.1",
				},
			}
			Expect(k8sClient.Create(ctx, bgp)).To(Succeed())

			Eventually(func(g Gomega) {
				b := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), b)).To(Succeed())
				g.Expect(conditions.IsConfigured(b)).To(BeTrue())
			}).Should(Succeed())

			By("Creating an unnumbered BGPPeer pointing to a non-existent Interface")
			bgppeer := &v1alpha1.BGPPeer{
				GenerateName: "test-bgppeer-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPPeerSpec{
					DeviceRef:    v1alpha1.LocalObjectReference{Name: device.Name},
					BgpRef:       v1alpha1.LocalObjectReference{Name: bgp.Name},
					InterfaceRef: &v1alpha1.LocalObjectReference{Name: "non-existing-interface"},
					ASNumber:     intstr.FromString(v1alpha1.BGPPeerASNumberExternal),
				},
			}
			Expect(k8sClient.Create(ctx, bgppeer)).To(Succeed())

			By("Verifying the controller sets Interface not found status")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGPPeer{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgppeer), resource)).To(Succeed())
				g.Expect(resource.Status.Conditions).To(HaveLen(4))
				g.Expect(conditions.IsConfigured(resource)).To(BeFalse())
				g.Expect(resource.Status.Conditions[1].Type).To(Equal(v1alpha1.ConfiguredCondition))
				g.Expect(resource.Status.Conditions[1].Reason).To(Equal(v1alpha1.InterfaceNotFoundReason))
				g.Expect(resource.Status.Conditions[1].Message).To(ContainSubstring("peer interface"))
			}).Should(Succeed())
		})

		It("Should remove an unnumbered BGP peer from the provider after its Interface was deleted", func() {
			By("Creating a BGP resource for the Device")
			bgp := &v1alpha1.BGP{
				GenerateName: "test-bgppeer-bgp-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					ASNumber:  intstr.FromInt(65000),
					RouterID:  "10.0.0.10",
				},
			}
			Expect(k8sClient.Create(ctx, bgp)).To(Succeed())

			Eventually(func(g Gomega) {
				b := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), b)).To(Succeed())
				g.Expect(conditions.IsConfigured(b)).To(BeTrue())
			}).Should(Succeed())

			By("Creating a link-local-only Interface resource")
			intf := &v1alpha1.Interface{
				GenerateName: "test-bgppeer-intf-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.InterfaceSpec{
					DeviceRef:  v1alpha1.LocalObjectReference{Name: device.Name},
					Name:       "Ethernet1/1",
					AdminState: v1alpha1.AdminStateUp,
					Type:       v1alpha1.InterfaceTypePhysical,
					IPv6:       &v1alpha1.InterfaceIPv6{UseLinkLocalOnly: true},
				},
			}
			Expect(k8sClient.Create(ctx, intf)).To(Succeed())

			By("Creating an unnumbered BGPPeer over the Interface")
			bgppeer := &v1alpha1.BGPPeer{
				GenerateName: "test-bgppeer-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPPeerSpec{
					DeviceRef:    v1alpha1.LocalObjectReference{Name: device.Name},
					BgpRef:       v1alpha1.LocalObjectReference{Name: bgp.Name},
					InterfaceRef: &v1alpha1.LocalObjectReference{Name: intf.Name},
					ASNumber:     intstr.FromString(v1alpha1.BGPPeerASNumberExternal),
				},
			}
			Expect(k8sClient.Create(ctx, bgppeer)).To(Succeed())

			By("Verifying the peer is configured and its interface is recorded")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGPPeer{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgppeer), resource)).To(Succeed())
				g.Expect(resource.Status.PeerInterface).To(Equal("Ethernet1/1"))
				g.Expect(testDevices.StateFor(device.Name).BGPPeers.Has("Ethernet1/1")).To(BeTrue())
			}).Should(Succeed())

			By("Deleting the Interface before the BGPPeer")
			Expect(k8sClient.Delete(ctx, intf)).To(Succeed())
			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, client.ObjectKeyFromObject(intf), &v1alpha1.Interface{})
				g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
			}).Should(Succeed())

			By("Deleting the BGPPeer")
			Expect(k8sClient.Delete(ctx, bgppeer)).To(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(testDevices.StateFor(device.Name).BGPPeers.Has("Ethernet1/1")).To(BeFalse(), "Provider should not have the unnumbered BGP peer configured")
			}).Should(Succeed())
		})

		It("Should reject changes to the peer identity", func() {
			By("Creating a BGPPeer resource")
			bgppeer := &v1alpha1.BGPPeer{
				GenerateName: "test-bgppeer-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPPeerSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					BgpRef:    v1alpha1.LocalObjectReference{Name: "bgp"},
					Address:   host,
					ASNumber:  intstr.FromInt(65000),
				},
			}
			Expect(k8sClient.Create(ctx, bgppeer)).To(Succeed())

			for _, tc := range []struct {
				mutate  func(*v1alpha1.BGPPeer)
				message string
			}{
				{
					mutate:  func(p *v1alpha1.BGPPeer) { p.Spec.Address = "10.0.0.2" },
					message: "Address is immutable",
				},
				{
					mutate: func(p *v1alpha1.BGPPeer) {
						p.Spec.Address = ""
						p.Spec.InterfaceRef = &v1alpha1.LocalObjectReference{Name: "eth1-1"}
					},
					message: "InterfaceRef is immutable",
				},
				{
					mutate:  func(p *v1alpha1.BGPPeer) { p.Spec.BgpRef.Name = "other-bgp" },
					message: "BgpRef is immutable",
				},
			} {
				By("Attempting an update that must be rejected with: " + tc.message)
				Eventually(func(g Gomega) {
					resource := &v1alpha1.BGPPeer{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgppeer), resource)).To(Succeed())
					tc.mutate(resource)
					err := k8sClient.Update(ctx, resource)
					g.Expect(err).To(HaveOccurred())
					g.Expect(err.Error()).To(ContainSubstring(tc.message))
				}).Should(Succeed())
			}
		})

		It("Should reject integer AS numbers above int32 and accept them as strings", func() {
			for _, tc := range []struct {
				path []string
			}{
				{path: []string{"spec", "asNumber"}},
				{path: []string{"spec", "localAS", "asNumber"}},
			} {
				By("Creating a BGPPeer with an integer above int32 at " + strings.Join(tc.path, ".") + " (must be rejected)")
				peer := &unstructured.Unstructured{}
				peer.SetGroupVersionKind(v1alpha1.GroupVersion.WithKind("BGPPeer"))
				peer.SetGenerateName("test-bgppeer-")
				peer.SetNamespace(metav1.NamespaceDefault)
				Expect(unstructured.SetNestedMap(peer.Object, map[string]any{
					"deviceRef": map[string]any{"name": device.Name},
					"bgpRef":    map[string]any{"name": "bgp"},
					"address":   host,
					"asNumber":  int64(65000),
				}, "spec")).To(Succeed())
				Expect(unstructured.SetNestedField(peer.Object, int64(4200000001), tc.path...)).To(Succeed())
				err := k8sClient.Create(ctx, peer)
				Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected Invalid error, got %v", err)
				Expect(err.Error()).To(ContainSubstring("integer asNumber must be in the range 1-2147483647"))
			}

			By("Creating a BGPPeer with the same AS numbers as strings")
			Expect(k8sClient.Create(ctx, &v1alpha1.BGPPeer{
				GenerateName: "test-bgppeer-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPPeerSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					BgpRef:    v1alpha1.LocalObjectReference{Name: "bgp"},
					Address:   host,
					ASNumber:  intstr.FromString("4200000001"),
					LocalAS:   &v1alpha1.LocalAS{ASNumber: intstr.FromString("4200000001")},
				},
			})).To(Succeed())
		})

		It("Should reject local address reference to Interface on different device", func() {
			By("Creating a BGP resource for the Device")
			bgp := &v1alpha1.BGP{
				GenerateName: "test-bgppeer-bgp-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					ASNumber:  intstr.FromInt(65000),
					RouterID:  "10.0.0.10",
				},
			}
			Expect(k8sClient.Create(ctx, bgp)).To(Succeed())

			By("Waiting for the BGP resource to be fully configured")
			Eventually(func(g Gomega) {
				b := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), b)).To(Succeed())
				g.Expect(conditions.IsConfigured(b)).To(BeTrue())
			}).Should(Succeed())

			By("Creating a Loopback Interface resource on a different device")
			intf := &v1alpha1.Interface{
				GenerateName: "test-bgppeer-intf-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.InterfaceSpec{
					DeviceRef:  v1alpha1.LocalObjectReference{Name: "different-device"},
					Name:       "Loopback0",
					AdminState: v1alpha1.AdminStateUp,
					Type:       v1alpha1.InterfaceTypeLoopback,
				},
			}
			Expect(k8sClient.Create(ctx, intf)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, intf))).To(Succeed())
			})

			By("Creating a BGPPeer resource with LocalAddress pointing to the cross-device Interface")
			bgppeer := &v1alpha1.BGPPeer{
				GenerateName: "test-bgppeer-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPPeerSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					BgpRef:    v1alpha1.LocalObjectReference{Name: bgp.Name},
					Address:   host,
					ASNumber:  intstr.FromInt(65000),
					LocalAddress: &v1alpha1.BGPPeerLocalAddress{
						InterfaceRef: v1alpha1.LocalObjectReference{Name: intf.Name},
					},
				},
			}
			Expect(k8sClient.Create(ctx, bgppeer)).To(Succeed())

			By("Verifying the BGP peer rejects the cross-device interface reference")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGPPeer{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgppeer), resource)).To(Succeed())
				g.Expect(resource.Status.Conditions).To(HaveLen(4))
				g.Expect(resource.Status.Conditions[0].Type).To(Equal(v1alpha1.ReadyCondition))
				g.Expect(resource.Status.Conditions[0].Status).To(Equal(metav1.ConditionFalse))
				g.Expect(resource.Status.Conditions[1].Type).To(Equal(v1alpha1.ConfiguredCondition))
				g.Expect(resource.Status.Conditions[1].Status).To(Equal(metav1.ConditionFalse))
				g.Expect(resource.Status.Conditions[1].Reason).To(Equal(v1alpha1.CrossDeviceReferenceReason))
				g.Expect(resource.Status.Conditions[2].Type).To(Equal(v1alpha1.OperationalCondition))
				g.Expect(resource.Status.Conditions[2].Status).To(Equal(metav1.ConditionUnknown))
				g.Expect(resource.Status.Conditions[3].Type).To(Equal(v1alpha1.PausedCondition))
				g.Expect(resource.Status.Conditions[3].Status).To(Equal(metav1.ConditionFalse))
			}).Should(Succeed())
		})

		It("Should set Configured=False with BGPNotFoundReason when bgpRef points to a non-existent BGP", func() {
			By("Creating a BGPPeer with a non-existent bgpRef")
			bgppeer := &v1alpha1.BGPPeer{
				GenerateName: "test-bgppeer-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPPeerSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					BgpRef:    v1alpha1.LocalObjectReference{Name: "does-not-exist"},
					Address:   host,
					ASNumber:  intstr.FromInt(65000),
				},
			}
			Expect(k8sClient.Create(ctx, bgppeer)).To(Succeed())

			By("Verifying the controller sets ConfiguredCondition to False with BGPNotFoundReason")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGPPeer{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgppeer), resource)).To(Succeed())
				g.Expect(resource.Status.Conditions).To(HaveLen(4))
				g.Expect(resource.Status.Conditions[0].Type).To(Equal(v1alpha1.ReadyCondition))
				g.Expect(resource.Status.Conditions[0].Status).To(Equal(metav1.ConditionFalse))
				g.Expect(resource.Status.Conditions[1].Type).To(Equal(v1alpha1.ConfiguredCondition))
				g.Expect(resource.Status.Conditions[1].Status).To(Equal(metav1.ConditionFalse))
				g.Expect(resource.Status.Conditions[1].Reason).To(Equal(v1alpha1.BGPNotFoundReason))
				g.Expect(resource.Status.Conditions[2].Type).To(Equal(v1alpha1.OperationalCondition))
				g.Expect(resource.Status.Conditions[2].Status).To(Equal(metav1.ConditionUnknown))
				g.Expect(resource.Status.Conditions[3].Type).To(Equal(v1alpha1.PausedCondition))
				g.Expect(resource.Status.Conditions[3].Status).To(Equal(metav1.ConditionFalse))
			}).Should(Succeed())

			By("Verifying the BGP peer is NOT configured in the provider")
			Consistently(func(g Gomega) {
				g.Expect(testDevices.StateFor(device.Name).BGPPeers.Has(host)).To(BeFalse(), "Provider should not have BGP peer configured")
			}).Should(Succeed())
		})

		It("Should set Configured=False with WaitingForDependenciesReason when BGP exists but is not configured", func() {
			By("Creating a paused BGP resource (will not be configured)")
			pausedBGP := &v1alpha1.BGP{
				GenerateName: "test-bgppeer-paused-bgp-",
				Namespace:    metav1.NamespaceDefault,
				Annotations: map[string]string{
					v1alpha1.PausedAnnotation: "true",
				},
				Spec: v1alpha1.BGPSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					ASNumber:  intstr.FromInt(65000),
					RouterID:  "10.0.0.11",
				},
			}
			Expect(k8sClient.Create(ctx, pausedBGP)).To(Succeed())

			By("Creating a BGPPeer referencing the paused BGP")
			bgppeer := &v1alpha1.BGPPeer{
				GenerateName: "test-bgppeer-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPPeerSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					BgpRef:    v1alpha1.LocalObjectReference{Name: pausedBGP.Name},
					Address:   "10.0.0.3",
					ASNumber:  intstr.FromInt(65002),
				},
			}
			Expect(k8sClient.Create(ctx, bgppeer)).To(Succeed())

			By("Verifying the controller sets ConfiguredCondition to False with WaitingForDependenciesReason")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGPPeer{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgppeer), resource)).To(Succeed())
				g.Expect(resource.Status.Conditions).To(HaveLen(4))
				g.Expect(resource.Status.Conditions[0].Type).To(Equal(v1alpha1.ReadyCondition))
				g.Expect(resource.Status.Conditions[0].Status).To(Equal(metav1.ConditionFalse))
				g.Expect(resource.Status.Conditions[1].Type).To(Equal(v1alpha1.ConfiguredCondition))
				g.Expect(resource.Status.Conditions[1].Status).To(Equal(metav1.ConditionFalse))
				g.Expect(resource.Status.Conditions[1].Reason).To(Equal(v1alpha1.WaitingForDependenciesReason))
				g.Expect(resource.Status.Conditions[2].Type).To(Equal(v1alpha1.OperationalCondition))
				g.Expect(resource.Status.Conditions[2].Status).To(Equal(metav1.ConditionUnknown))
				g.Expect(resource.Status.Conditions[3].Type).To(Equal(v1alpha1.PausedCondition))
				g.Expect(resource.Status.Conditions[3].Status).To(Equal(metav1.ConditionFalse))
			}).Should(Succeed())

			By("Verifying the BGP peer is NOT configured in the provider")
			Consistently(func(g Gomega) {
				g.Expect(testDevices.StateFor(device.Name).BGPPeers.Has("10.0.0.3")).To(BeFalse(), "Provider should not have BGP peer configured")
			}).Should(Succeed())
		})

		It("Should not reconcile iBGP peer if local-as is set", func() {
			By("Creating a BGP resource for the Device")
			bgp := &v1alpha1.BGP{
				GenerateName: "test-bgppeer-bgp-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					ASNumber:  intstr.FromInt(65000),
					RouterID:  "10.0.0.10",
				},
			}
			Expect(k8sClient.Create(ctx, bgp)).To(Succeed())

			By("Waiting for the BGP resource to be fully configured")
			Eventually(func(g Gomega) {
				b := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), b)).To(Succeed())
				g.Expect(conditions.IsConfigured(b)).To(BeTrue())
			}).Should(Succeed())

			By("Creating a BGPPeer resource")
			bgppeer := &v1alpha1.BGPPeer{
				GenerateName: "test-bgppeer-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPPeerSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					BgpRef:    v1alpha1.LocalObjectReference{Name: bgp.Name},
					Address:   host,
					ASNumber:  intstr.FromInt(65000),
					LocalAS: &v1alpha1.LocalAS{
						ASNumber: intstr.IntOrString{IntVal: 65000},
					},
				},
			}
			Expect(k8sClient.Create(ctx, bgppeer)).To(Succeed())

			By("Waiting for BGPPeer's condition to be fully consistent")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGPPeer{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgppeer), resource)).To(Succeed())
				g.Expect(resource.Status.Conditions).NotTo(BeEmpty())
				g.Expect(conditions.IsConfigured(resource)).To(BeFalse()) // checks ObservedGeneration too
			}).Should(Succeed())

			By("Verifying the controller sets Configured=False with appropriate reason")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGPPeer{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgppeer), resource)).To(Succeed())
				g.Expect(resource.Status.Conditions).To(HaveLen(4))
				g.Expect(resource.Status.Conditions[0].Type).To(Equal(v1alpha1.ReadyCondition))
				g.Expect(resource.Status.Conditions[0].Status).To(Equal(metav1.ConditionFalse))
				g.Expect(resource.Status.Conditions[1].Type).To(Equal(v1alpha1.ConfiguredCondition))
				g.Expect(resource.Status.Conditions[1].Status).To(Equal(metav1.ConditionFalse))
				g.Expect(resource.Status.Conditions[1].Reason).To(Equal(v1alpha1.ErrorReason))
				g.Expect(resource.Status.Conditions[2].Type).To(Equal(v1alpha1.OperationalCondition))
				g.Expect(resource.Status.Conditions[2].Status).To(Equal(metav1.ConditionUnknown))
			}).Should(Succeed())
		})
	})
})
