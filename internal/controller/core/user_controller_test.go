// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
)

var _ = Describe("User Controller", func() {
	Context("When reconciling a resource", func() {
		const username = "apiuser"
		var (
			name string
			key  client.ObjectKey
		)

		BeforeEach(func() {
			By("Creating the custom resource for the Kind Device")
			device := &v1alpha1.Device{
				GenerateName: "test-user-",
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

			By("Creating the custom resource for the Kind Secret")
			resource := &corev1.Secret{
				Name:      name,
				Namespace: metav1.NamespaceDefault,
				StringData: map[string]string{
					corev1.BasicAuthPasswordKey: "P@ssw0rd!",
				},
			}
			Expect(k8sClient.Create(ctx, resource)).To(Succeed())

			By("Creating the custom resource for the Kind User")
			user := &v1alpha1.User{
				Name:      name,
				Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.UserSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: name},
					Username:  username,
					Password: v1alpha1.PasswordSource{
						SecretKeyRef: v1alpha1.SecretKeySelector{
							SecretReference: v1alpha1.SecretReference{
								Name: name,
							},
							Key: "password",
						},
					},
					Roles: []v1alpha1.UserRole{{Name: "network-admin"}},
				},
			}
			Expect(k8sClient.Create(ctx, user)).To(Succeed())
		})

		AfterEach(func() {
			By("Cleaning up the User resource")
			user := &v1alpha1.User{}
			user.Name = name
			user.Namespace = metav1.NamespaceDefault
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, user))).To(Succeed())

			By("Verifying the resource is removed from the provider")
			Eventually(func(g Gomega) {
				g.Expect(testDevices.StateFor(name).User.Has(username)).To(BeFalse(), "User should not exist")
			}).Should(Succeed())

			By("Waiting for the User to be fully deleted")
			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, key, &v1alpha1.User{})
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
				resource := &v1alpha1.User{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				g.Expect(controllerutil.ContainsFinalizer(resource, v1alpha1.FinalizerName)).To(BeTrue())
			}).Should(Succeed())

			By("Adding the device label to the resource")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.User{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				g.Expect(resource.Labels).To(HaveKeyWithValue(v1alpha1.DeviceLabel, name))
			}).Should(Succeed())

			By("Adding the device as a owner reference")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.User{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				g.Expect(resource.OwnerReferences).To(HaveLen(1))
				g.Expect(resource.OwnerReferences[0].Kind).To(Equal("Device"))
				g.Expect(resource.OwnerReferences[0].Name).To(Equal(name))
			}).Should(Succeed())

			By("Updating the resource status")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.User{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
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
				g.Expect(testDevices.StateFor(name).User.Has(username)).To(BeTrue(), "User should exist")
			}).Should(Succeed())
		})

		It("Should apply a changed password from the Secret", func() {
			By("Ensuring the initial password is applied")
			Eventually(func(g Gomega) {
				g.Expect(testDevices.StateFor(name).UserPasswords).To(HaveKeyWithValue(username, "P@ssw0rd!"))
			}).Should(Succeed())

			By("Updating the password in the Secret")
			secret := &corev1.Secret{}
			Expect(k8sClient.Get(ctx, key, secret)).To(Succeed())
			secret.StringData = map[string]string{corev1.BasicAuthPasswordKey: "N3wP@ssw0rd!"}
			Expect(k8sClient.Update(ctx, secret)).To(Succeed())

			By("Ensuring the new password is applied")
			Eventually(func(g Gomega) {
				g.Expect(testDevices.StateFor(name).UserPasswords).To(HaveKeyWithValue(username, "N3wP@ssw0rd!"))
			}).Should(Succeed())
		})
	})
})
