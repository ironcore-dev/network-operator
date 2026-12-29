// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package nx

import (
	"net/netip"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	nxv1alpha1 "github.com/ironcore-dev/network-operator/api/cisco/nx/v1alpha1"
	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/apistatus"
	"github.com/ironcore-dev/network-operator/internal/conditions"
)

var _ = Describe("BorderGateway Controller", func() {
	Context("When reconciling a resource", func() {
		var (
			name string
			key  client.ObjectKey
		)

		BeforeEach(func() {
			By("Creating the custom resource for the Kind Device")
			device := &v1alpha1.Device{
				GenerateName: "test-bgw-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.DeviceSpec{
					Provider: "test-provider",
					Endpoint: v1alpha1.Endpoint{
						Address: "192.168.10.2:9339",
					},
				},
			}
			Expect(k8sClient.Create(ctx, device)).To(Succeed())
			name = device.Name
			key = client.ObjectKey{Name: name, Namespace: metav1.NamespaceDefault}

			By("Creating the custom resource for the Kind Interface")
			intf := &v1alpha1.Interface{
				Name:      name,
				Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.InterfaceSpec{
					DeviceRef:   v1alpha1.LocalObjectReference{Name: name},
					Name:        "lo100",
					AdminState:  v1alpha1.AdminStateUp,
					Description: "Test",
					MTU:         1500,
					Type:        v1alpha1.InterfaceTypeLoopback,
					IPv4: &v1alpha1.InterfaceIPv4{
						Addresses: []v1alpha1.IPPrefix{{Prefix: netip.MustParsePrefix("10.0.0.1/32")}},
					},
				},
			}
			Expect(k8sClient.Create(ctx, intf)).To(Succeed())

			By("Creating the custom resource for the Kind BorderGateway")
			bgw := &nxv1alpha1.BorderGateway{
				Name:      name,
				Namespace: metav1.NamespaceDefault,
				Spec: nxv1alpha1.BorderGatewaySpec{
					DeviceRef:          v1alpha1.LocalObjectReference{Name: name},
					MultisiteID:        123,
					SourceInterfaceRef: v1alpha1.LocalObjectReference{Name: name},
				},
			}
			Expect(k8sClient.Create(ctx, bgw)).To(Succeed())
		})

		AfterEach(func() {
			testProvider.Lock()
			testProvider.EnsureBorderGatewayErr = nil
			testProvider.Unlock()

			By("Cleaning up the BorderGateway resource")
			bg := &nxv1alpha1.BorderGateway{}
			bg.Name = name
			bg.Namespace = metav1.NamespaceDefault
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, bg))).To(Succeed())

			By("Waiting for BorderGateway to be fully deleted")
			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, key, &nxv1alpha1.BorderGateway{})
				g.Expect(errors.IsNotFound(err)).To(BeTrue())
			}).Should(Succeed())

			By("Ensuring the resource is deleted from the provider")
			Eventually(func(g Gomega) {
				g.Expect(testProvider.BorderGateway).To(BeNil(), "Provider BorderGateway settings should be reset after deletion")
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
				resource := &nxv1alpha1.BorderGateway{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				g.Expect(controllerutil.ContainsFinalizer(resource, v1alpha1.FinalizerName)).To(BeTrue())
			}).Should(Succeed())

			By("Adding the device label to the resource")
			Eventually(func(g Gomega) {
				resource := &nxv1alpha1.BorderGateway{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				g.Expect(resource.Labels).To(HaveKeyWithValue(v1alpha1.DeviceLabel, name))
			}).Should(Succeed())

			By("Adding the device as a owner reference")
			Eventually(func(g Gomega) {
				resource := &nxv1alpha1.BorderGateway{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				g.Expect(resource.OwnerReferences).To(HaveLen(1))
				g.Expect(resource.OwnerReferences[0].Kind).To(Equal("Device"))
				g.Expect(resource.OwnerReferences[0].Name).To(Equal(name))
			}).Should(Succeed())

			By("Updating the resource status")
			Eventually(func(g Gomega) {
				resource := &nxv1alpha1.BorderGateway{}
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
				g.Expect(testProvider.BorderGateway).NotTo(BeNil(), "Provider BorderGateway settings should be configured")
			}).Should(Succeed())
		})

		It("Should watch interfaces by metadata name and retry on NVE, BGPPeer, and source Interface Configured transitions", func() {
			device := &v1alpha1.Device{
				GenerateName: "test-bgw-watch-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.DeviceSpec{
					Provider: "test-provider",
					Endpoint: v1alpha1.Endpoint{Address: "192.168.10.3:9339"},
				},
			}
			Expect(k8sClient.Create(ctx, device)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, device))).To(Succeed())
			})

			srcName := device.Name + "-lo9"
			icName := device.Name + "-dci"
			peerName := device.Name + "-peer"
			nveName := device.Name + "-nve"
			bgwKey := client.ObjectKey{Name: device.Name + "-bgw", Namespace: metav1.NamespaceDefault}

			// Create BorderGateway before its referenced interfaces and peer exist.
			bgw := &nxv1alpha1.BorderGateway{
				Name:      bgwKey.Name,
				Namespace: bgwKey.Namespace,
				Spec: nxv1alpha1.BorderGatewaySpec{
					DeviceRef:          v1alpha1.LocalObjectReference{Name: device.Name},
					MultisiteID:        42,
					SourceInterfaceRef: v1alpha1.LocalObjectReference{Name: srcName},
					InterconnectInterfaceRefs: []nxv1alpha1.InterconnectInterfaceReference{
						{Name: icName, Tracking: nxv1alpha1.InterconnectTrackingTypeDCI},
					},
					BGPPeerRefs: []nxv1alpha1.BGPPeerReference{
						{Name: peerName, PeerType: nxv1alpha1.BGPPeerTypeFabricExternal},
					},
				},
			}
			Expect(k8sClient.Create(ctx, bgw)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, bgw))).To(Succeed())
				Eventually(func(g Gomega) {
					g.Expect(errors.IsNotFound(k8sClient.Get(ctx, bgwKey, &nxv1alpha1.BorderGateway{}))).To(BeTrue())
				}).Should(Succeed())
			})

			Eventually(func(g Gomega) {
				got := &nxv1alpha1.BorderGateway{}
				g.Expect(k8sClient.Get(ctx, bgwKey, got)).To(Succeed())
				cond := conditions.Get(got, v1alpha1.ConfiguredCondition)
				g.Expect(cond).NotTo(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionFalse))
				g.Expect(cond.Reason).To(Equal(v1alpha1.InterfaceNotFoundReason))
			}).Should(Succeed())

			// Simulate missing NVE precondition once K8s objects are created.
			testProvider.Lock()
			testProvider.EnsureBorderGatewayErr = apistatus.NewFailedPreconditionError("nve1 missing")
			testProvider.Unlock()

			// Create source and interconnect interfaces whose metadata.name differs from spec.name.
			srcIntf := &v1alpha1.Interface{
				Name:      srcName,
				Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.InterfaceSpec{
					DeviceRef:  v1alpha1.LocalObjectReference{Name: device.Name},
					Name:       "Loopback9",
					AdminState: v1alpha1.AdminStateUp,
					Type:       v1alpha1.InterfaceTypeLoopback,
				},
			}
			icIntf := &v1alpha1.Interface{
				Name:      icName,
				Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.InterfaceSpec{
					DeviceRef:  v1alpha1.LocalObjectReference{Name: device.Name},
					Name:       "Ethernet1/2",
					AdminState: v1alpha1.AdminStateUp,
					Type:       v1alpha1.InterfaceTypePhysical,
				},
			}
			peer := &v1alpha1.BGPPeer{
				Name:      peerName,
				Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.BGPPeerSpec{
					DeviceRef:  v1alpha1.LocalObjectReference{Name: device.Name},
					BgpRef:     v1alpha1.LocalObjectReference{Name: device.Name + "-bgp"},
					AdminState: v1alpha1.AdminStateUp,
					Address:    "10.2.0.1",
					ASNumber:   intstr.FromInt(65002),
				},
			}
			nve := &v1alpha1.NetworkVirtualizationEdge{
				Name:      nveName,
				Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.NetworkVirtualizationEdgeSpec{
					DeviceRef:          v1alpha1.LocalObjectReference{Name: device.Name},
					AdminState:         v1alpha1.AdminStateUp,
					SourceInterfaceRef: v1alpha1.LocalObjectReference{Name: srcName},
					HostReachability:   v1alpha1.HostReachabilityTypeBGP,
				},
			}
			for _, obj := range []client.Object{srcIntf, icIntf, peer, nve} {
				Expect(k8sClient.Create(ctx, obj)).To(Succeed())
				DeferCleanup(func() {
					Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, obj))).To(Succeed())
				})
			}

			// Missing BGP referenced by BGPPeer must fail with BGPNotFound before calling provider.
			Eventually(func(g Gomega) {
				got := &nxv1alpha1.BorderGateway{}
				g.Expect(k8sClient.Get(ctx, bgwKey, got)).To(Succeed())
				cond := conditions.Get(got, v1alpha1.ConfiguredCondition)
				g.Expect(cond).NotTo(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionFalse))
				g.Expect(cond.Reason).To(Equal(v1alpha1.BGPNotFoundReason))
			}).Should(Succeed())

			// Creating the referenced BGP wakes BorderGateway via the BGP watch; provider returns FailedPrecondition.
			bgp := &v1alpha1.BGP{
				Name:      device.Name + "-bgp",
				Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.BGPSpec{
					DeviceRef:  v1alpha1.LocalObjectReference{Name: device.Name},
					AdminState: v1alpha1.AdminStateUp,
					ASNumber:   intstr.FromInt(65001),
					RouterID:   "10.1.0.1",
				},
			}
			Expect(k8sClient.Create(ctx, bgp)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, bgp))).To(Succeed())
			})

			Eventually(func(g Gomega) {
				got := &nxv1alpha1.BorderGateway{}
				g.Expect(k8sClient.Get(ctx, bgwKey, got)).To(Succeed())
				cond := conditions.Get(got, v1alpha1.ConfiguredCondition)
				g.Expect(cond).NotTo(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionFalse))
				g.Expect(cond.Reason).To(Equal(apistatus.CodeFailedPrecondition.String()))
			}).Should(Succeed())

			// Clear error and mark NVE Configured=True to verify NVE watch triggers convergence.
			testProvider.Lock()
			testProvider.EnsureBorderGatewayErr = nil
			testProvider.Unlock()

			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(nve), nve)).To(Succeed())
			conditions.Set(nve, metav1.Condition{Type: v1alpha1.ConfiguredCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ConfiguredReason})
			Expect(k8sClient.Status().Update(ctx, nve)).To(Succeed())

			Eventually(func(g Gomega) {
				got := &nxv1alpha1.BorderGateway{}
				g.Expect(k8sClient.Get(ctx, bgwKey, got)).To(Succeed())
				g.Expect(conditions.IsConfigured(got)).To(BeTrue())
				g.Expect(conditions.IsReady(got)).To(BeTrue())
			}).Should(Succeed())

			// Verify BGPPeer Configured transition also triggers BorderGateway reconciliation.
			testProvider.Lock()
			testProvider.EnsureBorderGatewayErr = apistatus.NewFailedPreconditionError("peer missing")
			testProvider.Unlock()

			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(peer), peer)).To(Succeed())
			conditions.Set(peer, metav1.Condition{Type: v1alpha1.ConfiguredCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ConfiguredReason})
			Expect(k8sClient.Status().Update(ctx, peer)).To(Succeed())

			Eventually(func(g Gomega) {
				got := &nxv1alpha1.BorderGateway{}
				g.Expect(k8sClient.Get(ctx, bgwKey, got)).To(Succeed())
				cond := conditions.Get(got, v1alpha1.ConfiguredCondition)
				g.Expect(cond).NotTo(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionFalse))
				g.Expect(cond.Reason).To(Equal(apistatus.CodeFailedPrecondition.String()))
			}).Should(Succeed())

			testProvider.Lock()
			testProvider.EnsureBorderGatewayErr = nil
			testProvider.Unlock()

			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(peer), peer)).To(Succeed())
			conditions.Set(peer, metav1.Condition{Type: v1alpha1.ConfiguredCondition, Status: metav1.ConditionFalse, Reason: apistatus.CodeFailedPrecondition.String()})
			Expect(k8sClient.Status().Update(ctx, peer)).To(Succeed())

			Eventually(func(g Gomega) {
				got := &nxv1alpha1.BorderGateway{}
				g.Expect(k8sClient.Get(ctx, bgwKey, got)).To(Succeed())
				g.Expect(conditions.IsConfigured(got)).To(BeTrue())
			}).Should(Succeed())

			// Verify a source Interface Configured transition also triggers reconciliation.
			testProvider.Lock()
			testProvider.EnsureBorderGatewayErr = apistatus.NewFailedPreconditionError("source interface missing")
			testProvider.Unlock()

			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(srcIntf), srcIntf)).To(Succeed())
			conditions.Set(srcIntf, metav1.Condition{Type: v1alpha1.ConfiguredCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ConfiguredReason})
			Expect(k8sClient.Status().Update(ctx, srcIntf)).To(Succeed())

			Eventually(func(g Gomega) {
				got := &nxv1alpha1.BorderGateway{}
				g.Expect(k8sClient.Get(ctx, bgwKey, got)).To(Succeed())
				cond := conditions.Get(got, v1alpha1.ConfiguredCondition)
				g.Expect(cond).NotTo(BeNil())
				g.Expect(cond.Reason).To(Equal(apistatus.CodeFailedPrecondition.String()))
			}).Should(Succeed())

			testProvider.Lock()
			testProvider.EnsureBorderGatewayErr = nil
			testProvider.Unlock()

			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(srcIntf), srcIntf)).To(Succeed())
			conditions.Set(srcIntf, metav1.Condition{Type: v1alpha1.ConfiguredCondition, Status: metav1.ConditionFalse, Reason: apistatus.CodeFailedPrecondition.String()})
			Expect(k8sClient.Status().Update(ctx, srcIntf)).To(Succeed())

			Eventually(func(g Gomega) {
				got := &nxv1alpha1.BorderGateway{}
				g.Expect(k8sClient.Get(ctx, bgwKey, got)).To(Succeed())
				g.Expect(conditions.IsConfigured(got)).To(BeTrue())
			}).Should(Succeed())
		})
	})
})
