// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
)

var _ = Describe("VRF Controller", func() {
	Context("When reconciling a resource", func() {
		var (
			name   string
			key    client.ObjectKey
			device *v1alpha1.Device
			vrf    *v1alpha1.VRF
		)
		BeforeEach(func() {
			By("Creating the custom resource for the Kind Device")
			device = &v1alpha1.Device{
				GenerateName: "test-vrf-",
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

			By("Creating the custom resource for the Kind VRF")
			vrf = &v1alpha1.VRF{
				Name:      name,
				Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.VRFSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: name},
					Name:      "CC-ADMIN-TEST",
					//nolint:staticcheck // Verifies legacy VRF VNI compatibility.
					VNI:                100,
					RouteDistinguisher: "127.0.0.1:30004",
					RouteTargets: []v1alpha1.RouteTarget{
						{
							Value:           "1.2.3.4:100",
							AddressFamilies: []v1alpha1.RouteTargetAF{v1alpha1.IPv4, v1alpha1.IPv6, v1alpha1.IPv4EVPN, v1alpha1.IPv6EVPN},
							Action:          v1alpha1.RouteTargetActionImport,
						},
						{
							Value:           "231231:100",
							AddressFamilies: []v1alpha1.RouteTargetAF{v1alpha1.IPv4, v1alpha1.IPv6},
							Action:          v1alpha1.RouteTargetActionExport,
						},
						{
							Value:           "65000:100",
							AddressFamilies: []v1alpha1.RouteTargetAF{v1alpha1.IPv4, v1alpha1.IPv6},
							Action:          v1alpha1.RouteTargetActionBoth,
						},
					},
				},
			}
			Expect(k8sClient.Create(ctx, vrf)).To(Succeed())
		})

		AfterEach(func() {
			By("Cleaning up the VRF resource")
			v := &v1alpha1.VRF{}
			v.Name = name
			v.Namespace = metav1.NamespaceDefault
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, v))).To(Succeed())

			By("Verifying the resource is removed from the provider")
			Eventually(func(g Gomega) {
				g.Expect(testDevices.StateFor(name).VRF.Has("CC-ADMIN-TEST")).To(BeFalse(), "Provider should not have VRF configured anymore")
			}).Should(Succeed())

			By("Waiting for the VRF to be fully deleted")
			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, key, &v1alpha1.VRF{})
				g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
			}).Should(Succeed())

			By("Cleaning up the Device resource")
			device := &v1alpha1.Device{}
			device.Name = name
			device.Namespace = metav1.NamespaceDefault
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, device))).To(Succeed())
		})

		It("Should successfully reconcile the resource", func() {
			By("Adding a finalizer to the resource")
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, key, vrf)).To(Succeed())
				g.Expect(controllerutil.ContainsFinalizer(vrf, v1alpha1.FinalizerName)).To(BeTrue())
			}).Should(Succeed())

			By("Adding the device label to the resource")
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, key, vrf)).To(Succeed())
				g.Expect(vrf.Labels).To(HaveKeyWithValue(v1alpha1.DeviceLabel, name))
			}).Should(Succeed())

			By("Adding the device as a owner reference")
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, key, vrf)).To(Succeed())
				g.Expect(vrf.OwnerReferences).To(HaveLen(1))
				g.Expect(vrf.OwnerReferences[0].Kind).To(Equal("Device"))
				g.Expect(vrf.OwnerReferences[0].Name).To(Equal(name))
			}).Should(Succeed())

			By("Updating the resource status")
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, key, vrf)).To(Succeed())
				g.Expect(vrf.Status.Conditions).To(HaveLen(3))
				g.Expect(vrf.Status.Conditions[0].Type).To(Equal(v1alpha1.ReadyCondition))
				g.Expect(vrf.Status.Conditions[0].Status).To(Equal(metav1.ConditionTrue))
				g.Expect(vrf.Status.Conditions[1].Type).To(Equal(v1alpha1.ConfiguredCondition))
				g.Expect(vrf.Status.Conditions[1].Status).To(Equal(metav1.ConditionTrue))
				g.Expect(vrf.Status.Conditions[2].Type).To(Equal(v1alpha1.PausedCondition))
				g.Expect(vrf.Status.Conditions[2].Status).To(Equal(metav1.ConditionFalse))
			}).Should(Succeed())

			By("Ensuring the VRF is created in the provider")
			Eventually(func(g Gomega) {
				g.Expect(testDevices.StateFor(name).VRF).ToNot(BeNil(), "Provider VRF should not be nil")
				if testDevices.StateFor(name).VRF != nil {
					g.Expect(testDevices.StateFor(name).VRF.Has("CC-ADMIN-TEST")).To(BeTrue(), "Provider should have VRF configured")
				}
			}).Should(Succeed())
		})

		It("Should delete the auto-created RoutingPolicy when the inline policy is cleared", func() {
			polName := name + "-pol"
			polKey := client.ObjectKey{Name: polName, Namespace: metav1.NamespaceDefault}

			By("Creating a VRF with inline import/export policies")
			acceptStmt := []v1alpha1.PolicyStatement{
				{Sequence: 10, Actions: v1alpha1.PolicyActions{RouteDisposition: v1alpha1.AcceptRoute}},
			}
			polVRF := &v1alpha1.VRF{
				Name:      polName,
				Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.VRFSpec{
					DeviceRef:    v1alpha1.LocalObjectReference{Name: name},
					Name:         "CC-POL-TEST",
					ImportPolicy: &v1alpha1.VRFPolicySpec{Name: "IMPORT-POL", Statements: acceptStmt},
					ExportPolicy: &v1alpha1.VRFPolicySpec{Name: "EXPORT-POL", Statements: acceptStmt},
				},
			}
			Expect(k8sClient.Create(ctx, polVRF)).To(Succeed())

			impKey := client.ObjectKey{Name: polName + "-import", Namespace: metav1.NamespaceDefault}
			expKey := client.ObjectKey{Name: polName + "-export", Namespace: metav1.NamespaceDefault}

			By("Verifying the import/export RoutingPolicies are auto-created")
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, impKey, &v1alpha1.RoutingPolicy{})).To(Succeed())
				g.Expect(k8sClient.Get(ctx, expKey, &v1alpha1.RoutingPolicy{})).To(Succeed())
			}).Should(Succeed())

			By("Clearing the inline policies from the VRF spec")
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, polKey, polVRF)).To(Succeed())
				polVRF.Spec.ImportPolicy = nil
				polVRF.Spec.ExportPolicy = nil
				g.Expect(k8sClient.Update(ctx, polVRF)).To(Succeed())
			}).Should(Succeed())

			By("Verifying the auto-created RoutingPolicies are deleted")
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, impKey, &v1alpha1.RoutingPolicy{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, expKey, &v1alpha1.RoutingPolicy{}))).To(BeTrue())
			}).Should(Succeed())

			By("Cleaning up the policy VRF while the device still exists")
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, polVRF))).To(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, polKey, &v1alpha1.VRF{}))).To(BeTrue())
			}).Should(Succeed())
		})
	})
})
