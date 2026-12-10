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

var _ = Describe("Banner Controller", func() {
	Context("When reconciling a resource", func() {
		var (
			name string
			key  client.ObjectKey
		)

		BeforeEach(func() {
			By("Creating the custom resource for the Kind Device")
			device := &v1alpha1.Device{
				GenerateName: "test-banner-",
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
		})

		AfterEach(func() {
			By("Cleaning up the Banner resource")
			banner := &v1alpha1.Banner{}
			banner.Name = name
			banner.Namespace = metav1.NamespaceDefault
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, banner))).To(Succeed())

			By("Verifying the resource is removed from the provider")
			Eventually(func(g Gomega) {
				g.Expect(testDevices.StateFor(name).PreLoginBanner).To(BeNil(), "Provider PreLogin Banner should be nil")
				g.Expect(testDevices.StateFor(name).PostLoginBanner).To(BeNil(), "Provider PostLogin Banner should be nil")
			}).Should(Succeed())

			By("Waiting for the Banner to be fully deleted")
			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, key, &v1alpha1.Banner{})
				g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
			}).Should(Succeed())

			By("Cleaning up the Device resource")
			device := &v1alpha1.Device{}
			device.Name = name
			device.Namespace = metav1.NamespaceDefault
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, device))).To(Succeed())
		})

		It("Should successfully reconcile a PreLogin Banner", func() {
			By("Creating a PreLogin Banner")
			banner := &v1alpha1.Banner{
				Name:      name,
				Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.BannerSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: name},
					Type:      v1alpha1.BannerTypePreLogin,
					Message: v1alpha1.TemplateSource{
						Inline: new("Test Banner"),
					},
				},
			}
			Expect(k8sClient.Create(ctx, banner)).To(Succeed())

			By("Adding a finalizer to the resource")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.Banner{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				g.Expect(controllerutil.ContainsFinalizer(resource, v1alpha1.FinalizerName)).To(BeTrue())
			}).Should(Succeed())

			By("Adding the device label to the resource")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.Banner{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				g.Expect(resource.Labels).To(HaveKeyWithValue(v1alpha1.DeviceLabel, name))
			}).Should(Succeed())

			By("Adding the device as a owner reference")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.Banner{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				g.Expect(resource.OwnerReferences).To(HaveLen(1))
				g.Expect(resource.OwnerReferences[0].Kind).To(Equal("Device"))
				g.Expect(resource.OwnerReferences[0].Name).To(Equal(name))
			}).Should(Succeed())

			By("Updating the resource status")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.Banner{}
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
				g.Expect(testDevices.StateFor(name).PreLoginBanner).ToNot(BeNil(), "Provider Banner should not be nil")
				g.Expect(testDevices.StateFor(name).PostLoginBanner).To(BeNil(), "Provider PostLogin Banner should be nil")
				if testDevices.StateFor(name).PreLoginBanner != nil {
					g.Expect(*testDevices.StateFor(name).PreLoginBanner).To(Equal("Test Banner"))
				}
			}).Should(Succeed())
		})

		It("Should successfully reconcile a PostLogin Banner", func() {
			By("Creating a PostLogin Banner")
			banner := &v1alpha1.Banner{
				Name:      name,
				Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.BannerSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: name},
					Type:      v1alpha1.BannerTypePostLogin,
					Message: v1alpha1.TemplateSource{
						Inline: new("Test Banner"),
					},
				},
			}
			Expect(k8sClient.Create(ctx, banner)).To(Succeed())

			By("Adding a finalizer to the resource")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.Banner{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				g.Expect(controllerutil.ContainsFinalizer(resource, v1alpha1.FinalizerName)).To(BeTrue())
			}).Should(Succeed())

			By("Adding the device label to the resource")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.Banner{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				g.Expect(resource.Labels).To(HaveKeyWithValue(v1alpha1.DeviceLabel, name))
			}).Should(Succeed())

			By("Adding the device as a owner reference")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.Banner{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				g.Expect(resource.OwnerReferences).To(HaveLen(1))
				g.Expect(resource.OwnerReferences[0].Kind).To(Equal("Device"))
				g.Expect(resource.OwnerReferences[0].Name).To(Equal(name))
			}).Should(Succeed())

			By("Updating the resource status")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.Banner{}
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
				g.Expect(testDevices.StateFor(name).PreLoginBanner).To(BeNil(), "Provider PreLogin Banner should be nil")
				g.Expect(testDevices.StateFor(name).PostLoginBanner).ToNot(BeNil(), "Provider PostLogin Banner should not be nil")
				if testDevices.StateFor(name).PostLoginBanner != nil {
					g.Expect(*testDevices.StateFor(name).PostLoginBanner).To(Equal("Test Banner"))
				}
			}).Should(Succeed())
		})

		It("Should apply a changed message from the referenced Secret", func() {
			By("Creating a PreLogin Banner from a Secret")
			secret := &corev1.Secret{
				Name:       name,
				Namespace:  metav1.NamespaceDefault,
				StringData: map[string]string{"banner": "Secret Banner"},
			}
			Expect(k8sClient.Create(ctx, secret)).To(Succeed())
			DeferCleanup(k8sClient.Delete, secret)
			banner := &v1alpha1.Banner{
				Name:      name,
				Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.BannerSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: name},
					Type:      v1alpha1.BannerTypePreLogin,
					Message: v1alpha1.TemplateSource{
						SecretRef: &v1alpha1.SecretKeySelector{Name: name, Key: "banner"},
					},
				},
			}
			Expect(k8sClient.Create(ctx, banner)).To(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(testDevices.StateFor(name).PreLoginBanner).To(HaveValue(Equal("Secret Banner")))
			}).Should(Succeed())

			By("Updating the message in the Secret")
			secret.StringData = map[string]string{"banner": "Updated Secret Banner"}
			Expect(k8sClient.Update(ctx, secret)).To(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(testDevices.StateFor(name).PreLoginBanner).To(HaveValue(Equal("Updated Secret Banner")))
			}).Should(Succeed())
		})

		It("Should apply a changed message from the referenced ConfigMap", func() {
			By("Creating a PreLogin Banner from a ConfigMap")
			cm := &corev1.ConfigMap{
				Name:      name,
				Namespace: metav1.NamespaceDefault,
				Data:      map[string]string{"banner": "ConfigMap Banner"},
			}
			Expect(k8sClient.Create(ctx, cm)).To(Succeed())
			DeferCleanup(k8sClient.Delete, cm)
			banner := &v1alpha1.Banner{
				Name:      name,
				Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.BannerSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: name},
					Type:      v1alpha1.BannerTypePreLogin,
					Message: v1alpha1.TemplateSource{
						ConfigMapRef: &v1alpha1.ConfigMapKeySelector{Name: name, Key: "banner"},
					},
				},
			}
			Expect(k8sClient.Create(ctx, banner)).To(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(testDevices.StateFor(name).PreLoginBanner).To(HaveValue(Equal("ConfigMap Banner")))
			}).Should(Succeed())

			By("Updating the message in the ConfigMap")
			cm.Data = map[string]string{"banner": "Updated ConfigMap Banner"}
			Expect(k8sClient.Update(ctx, cm)).To(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(testDevices.StateFor(name).PreLoginBanner).To(HaveValue(Equal("Updated ConfigMap Banner")))
			}).Should(Succeed())
		})
	})
})
