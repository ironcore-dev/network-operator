// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/conditions"
)

var _ = Describe("BGP Controller", func() {
	Context("When reconciling a resource", func() {
		var device *v1alpha1.Device

		BeforeEach(func() {
			By("Creating a Device resource for testing")
			device = &v1alpha1.Device{
				GenerateName: "test-bgp-",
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

			By("Cleaning up VRF resources for this device")
			vrfList := &v1alpha1.VRFList{}
			Expect(k8sManager.GetClient().List(ctx, vrfList, client.InNamespace(metav1.NamespaceDefault), client.MatchingFields{v1alpha1.DeviceRefIndexKey: device.Name})).To(Succeed())
			for i := range vrfList.Items {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &vrfList.Items[i]))).To(Succeed())
			}
			By("Waiting for VRF resources to be fully deleted")
			Eventually(func(g Gomega) {
				list := &v1alpha1.VRFList{}
				g.Expect(k8sManager.GetClient().List(ctx, list, client.InNamespace(metav1.NamespaceDefault), client.MatchingFields{v1alpha1.DeviceRefIndexKey: device.Name})).To(Succeed())
				g.Expect(list.Items).To(BeEmpty())
			}).Should(Succeed())

			By("Cleaning up RoutingPolicy resources for this device")
			rpList := &v1alpha1.RoutingPolicyList{}
			Expect(k8sManager.GetClient().List(ctx, rpList, client.InNamespace(metav1.NamespaceDefault), client.MatchingFields{v1alpha1.DeviceRefIndexKey: device.Name})).To(Succeed())
			for i := range rpList.Items {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &rpList.Items[i]))).To(Succeed())
			}
			By("Waiting for RoutingPolicy resources to be fully deleted")
			Eventually(func(g Gomega) {
				list := &v1alpha1.RoutingPolicyList{}
				g.Expect(k8sManager.GetClient().List(ctx, list, client.InNamespace(metav1.NamespaceDefault), client.MatchingFields{v1alpha1.DeviceRefIndexKey: device.Name})).To(Succeed())
				g.Expect(list.Items).To(BeEmpty())
			}).Should(Succeed())

			By("Verifying BGP is removed from the provider")
			Eventually(func(g Gomega) {
				g.Expect(testDevices.StateFor(device.Name).BGP).To(BeNil(), "Provider should not have BGP instance configured")
			}).Should(Succeed())

			By("Deleting the Device resource")
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, device))).To(Succeed())
		})

		It("Should successfully reconcile the resource", func() {
			By("Creating the custom resource for the Kind BGP")
			bgp := &v1alpha1.BGP{
				GenerateName: "test-bgp-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					ASNumber:  intstr.FromInt(65000),
					RouterID:  "10.0.0.10",
				},
			}
			Expect(k8sClient.Create(ctx, bgp)).To(Succeed())

			By("Adding a finalizer to the resource")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), resource)).To(Succeed())
				g.Expect(controllerutil.ContainsFinalizer(resource, v1alpha1.FinalizerName)).To(BeTrue())
			}).Should(Succeed())

			By("Adding the device label to the resource")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), resource)).To(Succeed())
				g.Expect(resource.Labels).To(HaveKeyWithValue(v1alpha1.DeviceLabel, device.Name))
			}).Should(Succeed())

			By("Adding the device as a owner reference")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), resource)).To(Succeed())
				g.Expect(resource.OwnerReferences).To(HaveLen(1))
				g.Expect(resource.OwnerReferences[0].Kind).To(Equal("Device"))
				g.Expect(resource.OwnerReferences[0].Name).To(Equal(device.Name))
			}).Should(Succeed())

			By("Updating the resource status")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), resource)).To(Succeed())
				g.Expect(resource.Status.Conditions).To(HaveLen(3))
				g.Expect(resource.Status.Conditions[0].Type).To(Equal(v1alpha1.ReadyCondition))
				g.Expect(resource.Status.Conditions[0].Status).To(Equal(metav1.ConditionTrue))
				g.Expect(resource.Status.Conditions[1].Type).To(Equal(v1alpha1.ConfiguredCondition))
				g.Expect(resource.Status.Conditions[1].Status).To(Equal(metav1.ConditionTrue))
				g.Expect(resource.Status.Conditions[2].Type).To(Equal(v1alpha1.PausedCondition))
				g.Expect(resource.Status.Conditions[2].Status).To(Equal(metav1.ConditionFalse))
			}).Should(Succeed())

			By("Ensuring the resource is created in the provider")
			Eventually(func(g Gomega) {
				g.Expect(testDevices.StateFor(device.Name).BGP).ToNot(BeNil(), "Provider should have BGP instance configured")
			}).Should(Succeed())
		})

		It("Should set ReadyCondition=False when vrfRef points to a non-existent VRF", func() {
			By("Creating a BGP with a vrfRef pointing to a non-existent VRF")
			bgp := &v1alpha1.BGP{
				GenerateName: "test-bgp-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					ASNumber:  intstr.FromInt(65000),
					RouterID:  "10.0.0.11",
					VrfRef:    &v1alpha1.LocalObjectReference{Name: "does-not-exist"},
				},
			}
			Expect(k8sClient.Create(ctx, bgp)).To(Succeed())

			By("Waiting for BGP's condition to be fully consistent")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), resource)).To(Succeed())
				g.Expect(conditions.IsConfigured(resource)).To(BeFalse()) // checks ObservedGeneration too
			}).Should(Succeed())

			By("Expecting ConfiguredCondition to be False with VRFNotFoundReason reason")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), resource)).To(Succeed())
				cond := conditions.Get(resource, v1alpha1.ConfiguredCondition)
				g.Expect(cond).ToNot(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionFalse))
				g.Expect(cond.Reason).To(Equal(v1alpha1.VRFNotFoundReason))
			}).Should(Succeed())
		})

		It("Should pass VRF to the provider when vrfRef is set", func() {
			By("Creating a VRF")
			vrf := &v1alpha1.VRF{
				GenerateName: "test-vrf-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.VRFSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					Name:      "CC-MGMT",
				},
			}
			Expect(k8sClient.Create(ctx, vrf)).To(Succeed())

			By("Creating a BGP with the vrfRef set")
			bgp := &v1alpha1.BGP{
				GenerateName: "test-bgp-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					ASNumber:  intstr.FromInt(65000),
					RouterID:  "10.0.0.12",
					VrfRef:    &v1alpha1.LocalObjectReference{Name: vrf.Name},
				},
			}
			Expect(k8sClient.Create(ctx, bgp)).To(Succeed())

			By("Ensuring the provider receives the VRF")
			Eventually(func(g Gomega) {
				g.Expect(testDevices.StateFor(device.Name).BGPVRF).ToNot(BeNil())
				g.Expect(testDevices.StateFor(device.Name).BGPVRF.Spec.Name).To(Equal("CC-MGMT"))
			}).Should(Succeed())

			By("Ensuring ReadyCondition is True")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), resource)).To(Succeed())
				cond := conditions.Get(resource, v1alpha1.ReadyCondition)
				g.Expect(cond).ToNot(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionTrue))
			}).Should(Succeed())
		})

		It("Should reconcile BGP when a referenced RoutingPolicy is created", func() {
			By("Creating a BGP with a redistributeDirectRoutes ref pointing to a non-existent RoutingPolicy")
			bgp := &v1alpha1.BGP{
				GenerateName: "test-bgp-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					ASNumber:  intstr.FromInt(65000),
					RouterID:  "10.0.0.20",
					AddressFamilies: &v1alpha1.BGPAddressFamilies{
						Ipv4Unicast: &v1alpha1.BGPUnicastAddressFamily{
							Enabled: true,
							RedistributeDirectRoutes: &v1alpha1.BGPRedistributeDirectRoutes{
								RoutingPolicyRef: v1alpha1.LocalObjectReference{Name: "test-policy"},
							},
						},
					},
				},
			}
			Expect(k8sClient.Create(ctx, bgp)).To(Succeed())

			By("Expecting ConfiguredCondition to be False with WaitingForDependencies reason")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), resource)).To(Succeed())
				cond := conditions.Get(resource, v1alpha1.ConfiguredCondition)
				g.Expect(cond).ToNot(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionFalse))
				g.Expect(cond.Reason).To(Equal(v1alpha1.WaitingForDependenciesReason))
			}).Should(Succeed())

			By("Creating the RoutingPolicy")
			rp := &v1alpha1.RoutingPolicy{
				Name:      "test-policy",
				Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.RoutingPolicySpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					Name:      "test-policy",
					Statements: []v1alpha1.PolicyStatement{
						{
							Sequence: 10,
							Actions: v1alpha1.PolicyActions{
								RouteDisposition: v1alpha1.AcceptRoute,
							},
						},
					},
				},
			}
			Expect(k8sClient.Create(ctx, rp)).To(Succeed())

			By("Expecting ReadyCondition to become True after the RoutingPolicy is created")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), resource)).To(Succeed())
				cond := conditions.Get(resource, v1alpha1.ReadyCondition)
				g.Expect(cond).ToNot(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionTrue))
			}).Should(Succeed())
		})

		It("Should reconcile BGP when a referenced redistribute static RoutingPolicy is created", func() {
			By("Creating a BGP with a redistributeStaticRoutes ref pointing to a non-existent RoutingPolicy")
			bgp := &v1alpha1.BGP{
				GenerateName: "test-bgp-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					ASNumber:  intstr.FromInt(65000),
					RouterID:  "10.0.0.21",
					AddressFamilies: &v1alpha1.BGPAddressFamilies{
						Ipv4Unicast: &v1alpha1.BGPUnicastAddressFamily{
							Enabled: true,
							RedistributeStaticRoutes: &v1alpha1.BGPRedistributeStaticRoutes{
								RoutingPolicyRef: v1alpha1.LocalObjectReference{Name: "test-static-policy"},
							},
						},
					},
				},
			}
			Expect(k8sClient.Create(ctx, bgp)).To(Succeed())

			By("Expecting ConfiguredCondition to be False with WaitingForDependencies reason")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), resource)).To(Succeed())
				cond := conditions.Get(resource, v1alpha1.ConfiguredCondition)
				g.Expect(cond).ToNot(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionFalse))
				g.Expect(cond.Reason).To(Equal(v1alpha1.WaitingForDependenciesReason))
			}).Should(Succeed())

			By("Creating the RoutingPolicy")
			rp := &v1alpha1.RoutingPolicy{
				Name:      "test-static-policy",
				Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.RoutingPolicySpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					Name:      "test-static-policy",
					Statements: []v1alpha1.PolicyStatement{
						{
							Sequence: 10,
							Actions: v1alpha1.PolicyActions{
								RouteDisposition: v1alpha1.AcceptRoute,
							},
						},
					},
				},
			}
			Expect(k8sClient.Create(ctx, rp)).To(Succeed())

			By("Expecting ReadyCondition to become True after the RoutingPolicy is created")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), resource)).To(Succeed())
				cond := conditions.Get(resource, v1alpha1.ReadyCondition)
				g.Expect(cond).ToNot(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionTrue))
			}).Should(Succeed())
		})

		It("Should reconcile BGP when a referenced redistribute host RoutingPolicy is created", func() {
			By("Creating a BGP with a redistributeHostRoutes ref pointing to a non-existent RoutingPolicy")
			bgp := &v1alpha1.BGP{
				GenerateName: "test-bgp-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					ASNumber:  intstr.FromInt(65000),
					RouterID:  "10.0.0.23",
					AddressFamilies: &v1alpha1.BGPAddressFamilies{
						Ipv4Unicast: &v1alpha1.BGPUnicastAddressFamily{
							Enabled: true,
							RedistributeHostRoutes: &v1alpha1.BGPRedistributeHostRoutes{
								RoutingPolicyRef: v1alpha1.LocalObjectReference{Name: "test-host-policy"},
							},
						},
					},
				},
			}
			Expect(k8sClient.Create(ctx, bgp)).To(Succeed())

			By("Expecting ConfiguredCondition to be False with WaitingForDependencies reason")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), resource)).To(Succeed())
				cond := conditions.Get(resource, v1alpha1.ConfiguredCondition)
				g.Expect(cond).ToNot(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionFalse))
				g.Expect(cond.Reason).To(Equal(v1alpha1.WaitingForDependenciesReason))
			}).Should(Succeed())

			By("Creating the RoutingPolicy")
			rp := &v1alpha1.RoutingPolicy{
				Name:      "test-host-policy",
				Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.RoutingPolicySpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					Name:      "test-host-policy",
					Statements: []v1alpha1.PolicyStatement{
						{
							Sequence: 10,
							Actions: v1alpha1.PolicyActions{
								RouteDisposition: v1alpha1.AcceptRoute,
							},
						},
					},
				},
			}
			Expect(k8sClient.Create(ctx, rp)).To(Succeed())

			By("Expecting ReadyCondition to become True after the RoutingPolicy is created")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), resource)).To(Succeed())
				cond := conditions.Get(resource, v1alpha1.ReadyCondition)
				g.Expect(cond).ToNot(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionTrue))
			}).Should(Succeed())
		})

		It("Should reconcile BGP when a referenced aggregate-address RoutingPolicy is created", func() {
			By("Creating a BGP with an aggregateAddresses attributeMap ref pointing to a non-existent RoutingPolicy")
			bgp := &v1alpha1.BGP{
				GenerateName: "test-bgp-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					ASNumber:  intstr.FromInt(65000),
					RouterID:  "10.0.0.22",
					AddressFamilies: &v1alpha1.BGPAddressFamilies{
						Ipv4Unicast: &v1alpha1.BGPUnicastAddressFamily{
							Enabled: true,
							AggregateAddresses: []v1alpha1.BGPAggregateAddress{
								{
									Prefix:      v1alpha1.MustParsePrefix("10.0.0.0/8"),
									SummaryOnly: true,
									AttributeMap: &v1alpha1.BGPAggregateAttributeMap{
										RoutingPolicyRef: v1alpha1.LocalObjectReference{Name: "test-aggaddr-policy"},
									},
								},
							},
						},
					},
				},
			}
			Expect(k8sClient.Create(ctx, bgp)).To(Succeed())

			By("Expecting ConfiguredCondition to be False with WaitingForDependencies reason")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), resource)).To(Succeed())
				cond := conditions.Get(resource, v1alpha1.ConfiguredCondition)
				g.Expect(cond).ToNot(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionFalse))
				g.Expect(cond.Reason).To(Equal(v1alpha1.WaitingForDependenciesReason))
			}).Should(Succeed())

			By("Creating the RoutingPolicy")
			rp := &v1alpha1.RoutingPolicy{
				Name:      "test-aggaddr-policy",
				Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.RoutingPolicySpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					Name:      "test-aggaddr-policy",
					Statements: []v1alpha1.PolicyStatement{
						{
							Sequence: 10,
							Actions: v1alpha1.PolicyActions{
								RouteDisposition: v1alpha1.AcceptRoute,
							},
						},
					},
				},
			}
			Expect(k8sClient.Create(ctx, rp)).To(Succeed())

			By("Expecting ReadyCondition to become True after the RoutingPolicy is created")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), resource)).To(Succeed())
				cond := conditions.Get(resource, v1alpha1.ReadyCondition)
				g.Expect(cond).ToNot(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionTrue))
			}).Should(Succeed())
		})

		It("Should reject VrfRef changes via the API server", func() {
			By("Creating the custom resource for the Kind BGP")
			bgp := &v1alpha1.BGP{
				GenerateName: "test-bgp-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.BGPSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
					ASNumber:  intstr.FromInt(65000),
					RouterID:  "10.0.0.10",
				},
			}
			Expect(k8sClient.Create(ctx, bgp)).To(Succeed())

			By("Waiting for the BGP to be reconciled so we know it exists")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), resource)).To(Succeed())
				g.Expect(controllerutil.ContainsFinalizer(resource, v1alpha1.FinalizerName)).To(BeTrue())
			}).Should(Succeed())

			By("Attempting to set VrfRef (must be rejected — immutable)")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.BGP{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(bgp), resource)).To(Succeed())
				resource.Spec.VrfRef = &v1alpha1.LocalObjectReference{Name: "some-vrf"}
				err := k8sClient.Update(ctx, resource)
				g.Expect(err).To(HaveOccurred())
				g.Expect(err.Error()).To(ContainSubstring("VrfRef is immutable"))
			}).Should(Succeed())
		})
	})
})
