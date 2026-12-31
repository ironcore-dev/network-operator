// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"net/netip"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/conditions"
	"github.com/ironcore-dev/network-operator/internal/provider"
)

var _ = Describe("OSPF Controller", func() {
	Context("When reconciling a resource", func() {
		var (
			name string
			key  client.ObjectKey
		)

		BeforeEach(func() {
			By("Creating the custom resource for the Kind Device")
			device := &v1alpha1.Device{
				GenerateName: "test-ospf-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.DeviceSpec{
					Endpoint: v1alpha1.Endpoint{
						Address: "192.168.10.2:9339",
					},
					Provider: "test-provider",
				},
			}
			Expect(k8sClient.Create(ctx, device)).To(Succeed())
			name = device.Name
			key = client.ObjectKey{Name: name, Namespace: metav1.NamespaceDefault}

			By("Creating the custom resource for the Kind OSPF")
			resource := &v1alpha1.OSPF{
				Name:      name,
				Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.OSPFSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: name},
					Instance:  "UNDERLAY",
					RouterID:  "10.0.0.10",
				},
			}
			Expect(k8sClient.Create(ctx, resource)).To(Succeed())
		})

		AfterEach(func() {
			By("Cleaning up the OSPF resource")
			ospf := &v1alpha1.OSPF{}
			ospf.Name = name
			ospf.Namespace = metav1.NamespaceDefault
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ospf))).To(Succeed())

			By("Verifying the resource is removed from the provider")
			Eventually(func(g Gomega) {
				g.Expect(testDevices.StateFor(name).OSPF.Has("UNDERLAY")).ToNot(BeTrue(), "Provider should not have OSPF instance configured")
			}).Should(Succeed())

			By("Waiting for the OSPF to be fully deleted")
			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, key, &v1alpha1.OSPF{})
				g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
			}).Should(Succeed())

			By("Cleanup the Device resource")
			device := &v1alpha1.Device{}
			device.Name = name
			device.Namespace = metav1.NamespaceDefault
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, device))).To(Succeed())
		})

		It("Should successfully reconcile the resource", func() {
			By("Adding a finalizer to the resource")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.OSPF{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				g.Expect(controllerutil.ContainsFinalizer(resource, v1alpha1.FinalizerName)).To(BeTrue())
			}).Should(Succeed())

			By("Adding the device label to the resource")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.OSPF{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				g.Expect(resource.Labels).To(HaveKeyWithValue(v1alpha1.DeviceLabel, name))
			}).Should(Succeed())

			By("Adding the device as a owner reference")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.OSPF{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				g.Expect(resource.OwnerReferences).To(HaveLen(1))
				g.Expect(resource.OwnerReferences[0].Kind).To(Equal("Device"))
				g.Expect(resource.OwnerReferences[0].Name).To(Equal(name))
			}).Should(Succeed())

			By("Updating the resource status")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.OSPF{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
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

			By("Ensuring the resource is created in the provider")
			Eventually(func(g Gomega) {
				g.Expect(testDevices.StateFor(name).OSPF.Has("UNDERLAY")).To(BeTrue(), "Provider should have OSPF instance configured")
			}).Should(Succeed())
		})

		It("Should persist parallel neighbors sharing a router ID in deterministic order", func() {
			state := testDevices.StateFor(name)
			state.Lock()
			state.OSPFNeighbors = []provider.OSPFNeighbor{
				{RouterID: "10.0.0.20", Address: "192.0.2.3", Interface: &v1alpha1.Interface{Name: "eth1-2"}, AdjacencyState: v1alpha1.OSPFNeighborStateFull},
				{RouterID: "10.0.0.10", Address: "192.0.2.5", Interface: &v1alpha1.Interface{Name: "eth1-2"}, AdjacencyState: v1alpha1.OSPFNeighborStateFull},
				{RouterID: "10.0.0.20", Address: "192.0.2.1", Interface: &v1alpha1.Interface{Name: "eth1-1"}, AdjacencyState: v1alpha1.OSPFNeighborStateFull},
			}
			state.Unlock()

			// Trigger reconciliation by updating spec.
			Eventually(func(g Gomega) {
				resource := &v1alpha1.OSPF{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				resource.Spec.LogAdjacencyChanges = new(true)
				g.Expect(k8sClient.Update(ctx, resource)).To(Succeed())
			}).Should(Succeed())

			Eventually(func(g Gomega) {
				resource := &v1alpha1.OSPF{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				g.Expect(resource.Status.Neighbors).To(HaveExactElements(
					SatisfyAll(HaveField("RouterID", "10.0.0.10"), HaveField("InterfaceRef.Name", "eth1-2"), HaveField("Address", "192.0.2.5")),
					SatisfyAll(HaveField("RouterID", "10.0.0.20"), HaveField("InterfaceRef.Name", "eth1-1"), HaveField("Address", "192.0.2.1")),
					SatisfyAll(HaveField("RouterID", "10.0.0.20"), HaveField("InterfaceRef.Name", "eth1-2"), HaveField("Address", "192.0.2.3")),
				))
				g.Expect(resource.Status.AdjacencySummary).To(Equal("3 Full"))
			}).Should(Succeed())
		})

		It("Should finalize OSPF when its provider config was deleted first", func() {
			config := &corev1.ConfigMap{
				Name:      name,
				Namespace: metav1.NamespaceDefault,
			}
			Expect(k8sClient.Create(ctx, config)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, config))).To(Succeed())
			})

			Eventually(func(g Gomega) {
				ospf := new(v1alpha1.OSPF)
				g.Expect(k8sClient.Get(ctx, key, ospf)).To(Succeed())
				g.Expect(controllerutil.ContainsFinalizer(ospf, v1alpha1.FinalizerName)).To(BeTrue())
				ospf.Spec.ProviderConfigRef = &v1alpha1.TypedLocalObjectReference{
					APIVersion: "v1",
					Kind:       "ConfigMap",
					Name:       config.Name,
				}
				g.Expect(k8sClient.Update(ctx, ospf)).To(Succeed())
			}).Should(Succeed())

			By("Deleting the provider config before OSPF")
			Expect(k8sClient.Delete(ctx, config)).To(Succeed())
			Eventually(func() bool {
				err := k8sClient.Get(ctx, client.ObjectKeyFromObject(config), new(corev1.ConfigMap))
				return apierrors.IsNotFound(err)
			}).Should(BeTrue())

			By("Deleting OSPF")
			Expect(k8sClient.Delete(ctx, &v1alpha1.OSPF{Name: name, Namespace: metav1.NamespaceDefault})).To(Succeed())
			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, key, new(v1alpha1.OSPF))
				g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
				g.Expect(testDevices.StateFor(name).OSPF.Has("UNDERLAY")).To(BeFalse())
			}).Should(Succeed())
		})
	})

	Context("When a referenced interface has no IPv4 configuration", func() {
		var (
			name string
			key  client.ObjectKey
		)

		BeforeEach(func() {
			device := &v1alpha1.Device{
				GenerateName: "test-ospf-l2-intf-", Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.DeviceSpec{Provider: "test-provider", Endpoint: v1alpha1.Endpoint{Address: "192.168.10.4:9339"}},
			}
			Expect(k8sClient.Create(ctx, device)).To(Succeed())
			name = device.Name
			key = client.ObjectKey{Name: name, Namespace: metav1.NamespaceDefault}

			intf := &v1alpha1.Interface{
				Name: name, Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.InterfaceSpec{
					DeviceRef:  v1alpha1.LocalObjectReference{Name: name},
					Name:       "eth1",
					AdminState: v1alpha1.AdminStateUp,
					Type:       v1alpha1.InterfaceTypePhysical,
				},
			}
			Expect(k8sClient.Create(ctx, intf)).To(Succeed())
			Eventually(func(g Gomega) {
				current := &v1alpha1.Interface{}
				g.Expect(k8sClient.Get(ctx, key, current)).To(Succeed())
				g.Expect(conditions.IsConfigured(current)).To(BeTrue())
			}).Should(Succeed())

			ospf := &v1alpha1.OSPF{
				Name: name, Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.OSPFSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: name},
					Instance:  "UNDERLAY",
					RouterID:  "10.0.0.10",
					InterfaceRefs: []v1alpha1.OSPFInterface{{
						Name: name,
						Area: "0.0.0.0",
					}},
				},
			}
			Expect(k8sClient.Create(ctx, ospf)).To(Succeed())
		})

		AfterEach(func() {
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &v1alpha1.OSPF{Name: name, Namespace: metav1.NamespaceDefault}))).To(Succeed())
			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, key, &v1alpha1.OSPF{})
				g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
			}).Should(Succeed())
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &v1alpha1.Interface{Name: name, Namespace: metav1.NamespaceDefault}))).To(Succeed())
			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, key, &v1alpha1.Interface{})
				g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
			}).Should(Succeed())
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &v1alpha1.Device{Name: name, Namespace: metav1.NamespaceDefault}))).To(Succeed())
		})

		It("Should recover after IPv4 configuration is added", func() {
			Eventually(func(g Gomega) {
				resource := &v1alpha1.OSPF{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				configured := meta.FindStatusCondition(resource.Status.Conditions, v1alpha1.ConfiguredCondition)
				g.Expect(configured).NotTo(BeNil())
				g.Expect(configured.Status).To(Equal(metav1.ConditionFalse))
				g.Expect(configured.Reason).To(Equal(v1alpha1.IPAddressingNotFoundReason))
			}).Should(Succeed())

			Eventually(func(g Gomega) {
				intf := &v1alpha1.Interface{}
				g.Expect(k8sClient.Get(ctx, key, intf)).To(Succeed())
				intf.Spec.IPv4 = &v1alpha1.InterfaceIPv4{
					Addresses: []v1alpha1.IPPrefix{{Prefix: netip.MustParsePrefix("10.0.0.1/31")}},
				}
				g.Expect(k8sClient.Update(ctx, intf)).To(Succeed())
			}).Should(Succeed())

			Eventually(func(g Gomega) {
				resource := &v1alpha1.OSPF{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				configured := meta.FindStatusCondition(resource.Status.Conditions, v1alpha1.ConfiguredCondition)
				g.Expect(configured).NotTo(BeNil())
				g.Expect(configured.Status).To(Equal(metav1.ConditionTrue))
			}).Should(Succeed())
		})
	})

	Context("When an interfaceRef does not exist", func() {
		var (
			name string
			key  client.ObjectKey
		)

		BeforeEach(func() {
			By("Creating the Device resource")
			device := &v1alpha1.Device{
				GenerateName: "test-ospf-missing-intf-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.DeviceSpec{
					Endpoint: v1alpha1.Endpoint{
						Address: "192.168.10.3:9339",
					},
					Provider: "test-provider",
				},
			}
			Expect(k8sClient.Create(ctx, device)).To(Succeed())
			name = device.Name
			key = client.ObjectKey{Name: name, Namespace: metav1.NamespaceDefault}
		})

		AfterEach(func() {
			By("Cleaning up the OSPF resource")
			ospf := &v1alpha1.OSPF{}
			ospf.Name = name
			ospf.Namespace = metav1.NamespaceDefault
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ospf))).To(Succeed())

			By("Waiting for the OSPF to be fully deleted")
			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, key, &v1alpha1.OSPF{})
				g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
			}).Should(Succeed())

			By("Cleanup the Device resource")
			device := &v1alpha1.Device{}
			device.Name = name
			device.Namespace = metav1.NamespaceDefault
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, device))).To(Succeed())
		})

		It("Should set ConfiguredCondition to false when interfaceRef does not exist", func() {
			By("Creating an OSPF resource with a non-existent interfaceRef")
			ospf := &v1alpha1.OSPF{
				Name:      name,
				Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.OSPFSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: name},
					Instance:  "UNDERLAY",
					RouterID:  "10.0.0.10",
					InterfaceRefs: []v1alpha1.OSPFInterface{
						{
							Name: "non-existing-interface",
							Area: "0.0.0.0",
						},
					},
				},
			}
			Expect(k8sClient.Create(ctx, ospf)).To(Succeed())

			By("Verifying the controller sets ConfiguredCondition to false with InterfaceNotFound reason")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.OSPF{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())

				ready := meta.FindStatusCondition(resource.Status.Conditions, v1alpha1.ReadyCondition)
				g.Expect(ready).NotTo(BeNil())
				g.Expect(ready.Status).To(Equal(metav1.ConditionFalse))

				configured := meta.FindStatusCondition(resource.Status.Conditions, v1alpha1.ConfiguredCondition)
				g.Expect(configured).NotTo(BeNil())
				g.Expect(configured.Status).To(Equal(metav1.ConditionFalse))
				g.Expect(configured.Reason).To(Equal(v1alpha1.InterfaceNotFoundReason))

				operational := meta.FindStatusCondition(resource.Status.Conditions, v1alpha1.OperationalCondition)
				g.Expect(operational).NotTo(BeNil())
				g.Expect(operational.Status).To(Equal(metav1.ConditionUnknown))
			}).Should(Succeed())
		})
	})

	Context("When redistributeDirectRoutes is configured", func() {
		var (
			name  string
			key   client.ObjectKey
			other *v1alpha1.Device
		)

		BeforeEach(func() {
			device := &v1alpha1.Device{
				GenerateName: "test-ospf-redist-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.DeviceSpec{
					Endpoint: v1alpha1.Endpoint{Address: "192.168.10.2:9339"},
					Provider: "test-provider",
				},
			}
			Expect(k8sClient.Create(ctx, device)).To(Succeed())
			name = device.Name
			key = client.ObjectKey{Name: name, Namespace: metav1.NamespaceDefault}

			other = &v1alpha1.Device{
				GenerateName: "test-ospf-other-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.DeviceSpec{
					Endpoint: v1alpha1.Endpoint{Address: "192.168.10.3:9339"},
					Provider: "test-provider",
				},
			}
			Expect(k8sClient.Create(ctx, other)).To(Succeed())
		})

		AfterEach(func() {
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &v1alpha1.OSPF{Name: name, Namespace: metav1.NamespaceDefault}))).To(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &v1alpha1.OSPF{}))).To(BeTrue())
			}).Should(Succeed())
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &v1alpha1.RoutingPolicy{Name: name + "-rp", Namespace: metav1.NamespaceDefault}))).To(Succeed())
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &v1alpha1.RoutingPolicy{Name: name + "-other-rp", Namespace: metav1.NamespaceDefault}))).To(Succeed())
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &v1alpha1.Device{Name: name, Namespace: metav1.NamespaceDefault}))).To(Succeed())
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, other))).To(Succeed())
		})

		It("Should report missing or cross-device RoutingPolicy and recover via watch", func() {
			rpName := name + "-rp"
			otherRPName := name + "-other-rp"

			Expect(k8sClient.Create(ctx, &v1alpha1.RoutingPolicy{
				Name: otherRPName, Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.RoutingPolicySpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: other.Name},
					Name:      "other-direct",
					Statements: []v1alpha1.PolicyStatement{{
						Sequence: 10,
						Actions:  v1alpha1.PolicyActions{RouteDisposition: v1alpha1.AcceptRoute},
					}},
				},
			})).To(Succeed())

			// Create OSPF referencing a missing RoutingPolicy.
			Expect(k8sClient.Create(ctx, &v1alpha1.OSPF{
				Name: name, Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.OSPFSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: name},
					Instance:  "DCI",
					RouterID:  "10.1.0.1",
					RedistributeDirectRoutes: &v1alpha1.OSPFRedistributeDirectRoutes{
						RoutingPolicyRef: v1alpha1.LocalObjectReference{Name: rpName},
					},
				},
			})).To(Succeed())

			Eventually(func(g Gomega) {
				resource := &v1alpha1.OSPF{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				configured := meta.FindStatusCondition(resource.Status.Conditions, v1alpha1.ConfiguredCondition)
				g.Expect(configured).NotTo(BeNil())
				g.Expect(configured.Status).To(Equal(metav1.ConditionFalse))
				g.Expect(configured.Reason).To(Equal(v1alpha1.RoutingPolicyNotFoundReason))
			}).Should(Succeed())

			// Create the RoutingPolicy on the right device; watch wakes OSPF.
			Expect(k8sClient.Create(ctx, &v1alpha1.RoutingPolicy{
				Name: rpName, Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.RoutingPolicySpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: name},
					Name:      "dci-lo-direct",
					Statements: []v1alpha1.PolicyStatement{{
						Sequence: 10,
						Actions:  v1alpha1.PolicyActions{RouteDisposition: v1alpha1.AcceptRoute},
					}},
				},
			})).To(Succeed())

			Eventually(func(g Gomega) {
				resource := &v1alpha1.OSPF{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				g.Expect(conditions.IsConfigured(resource)).To(BeTrue())
			}).Should(Succeed())

			// Point to a cross-device RoutingPolicy -> CrossDeviceReferenceReason.
			Eventually(func(g Gomega) {
				resource := &v1alpha1.OSPF{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				resource.Spec.RedistributeDirectRoutes.RoutingPolicyRef.Name = otherRPName
				g.Expect(k8sClient.Update(ctx, resource)).To(Succeed())
			}).Should(Succeed())

			Eventually(func(g Gomega) {
				resource := &v1alpha1.OSPF{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				configured := meta.FindStatusCondition(resource.Status.Conditions, v1alpha1.ConfiguredCondition)
				g.Expect(configured).NotTo(BeNil())
				g.Expect(configured.Status).To(Equal(metav1.ConditionFalse))
				g.Expect(configured.Reason).To(Equal(v1alpha1.CrossDeviceReferenceReason))
			}).Should(Succeed())
		})
	})
})
