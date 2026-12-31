// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package evpn

import (
	"context"
	"errors"
	"fmt"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	nxv1alpha1 "github.com/ironcore-dev/network-operator/api/cisco/nx/v1alpha1"
	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	evpnv1alpha1 "github.com/ironcore-dev/network-operator/api/evpn/v1alpha1"
	poolv1alpha1 "github.com/ironcore-dev/network-operator/api/pool/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/conditions"
)

type interconnectTestSite struct {
	fabric   *evpnv1alpha1.Fabric
	sitePool *poolv1alpha1.IndexPool
	vipPool  *poolv1alpha1.IPAddressPool
	devices  []*v1alpha1.Device
	dciLinks []*v1alpha1.Interface
	uplinks  []*v1alpha1.Interface
	lo0s     []*v1alpha1.Interface
	bgps     []*v1alpha1.BGP
}

func createInterconnectTestSite(prefix string, asn int, memberCount int, mutateFabric ...func(*evpnv1alpha1.FabricSpec)) *interconnectTestSite {
	const ns = metav1.NamespaceDefault
	site := &interconnectTestSite{}
	zone := prefix + "-zone"
	uplinkRole := prefix + "-uplink"

	sitePool := &poolv1alpha1.IndexPool{
		GenerateName: prefix + "-site-pool-",
		Namespace:    ns,
		Spec: poolv1alpha1.IndexPoolSpec{
			Ranges: []v1alpha1.IndexRange{{Start: 1, End: 100}},
		},
	}
	Expect(k8sClient.Create(ctx, sitePool)).To(Succeed())
	site.sitePool = sitePool

	vipPool := &poolv1alpha1.IPAddressPool{
		GenerateName: prefix + "-vip-pool-",
		Namespace:    ns,
		Spec: poolv1alpha1.IPAddressPoolSpec{
			Prefixes: []v1alpha1.IPPrefix{v1alpha1.MustParsePrefix("10.9.0.0/24")},
		},
	}
	Expect(k8sClient.Create(ctx, vipPool)).To(Succeed())
	site.vipPool = vipPool

	loPool := &poolv1alpha1.IPAddressPool{
		GenerateName: prefix + "-lo-pool-",
		Namespace:    ns,
		Spec: poolv1alpha1.IPAddressPoolSpec{
			Prefixes: []v1alpha1.IPPrefix{v1alpha1.MustParsePrefix("10.10.0.0/24")},
		},
	}
	Expect(k8sClient.Create(ctx, loPool)).To(Succeed())

	vniPool := &poolv1alpha1.IndexPool{
		GenerateName: prefix + "-vni-pool-",
		Namespace:    ns,
		Spec: poolv1alpha1.IndexPoolSpec{
			Ranges: []v1alpha1.IndexRange{{Start: 10000, End: 10100}},
		},
	}
	Expect(k8sClient.Create(ctx, vniPool)).To(Succeed())

	defaultMC := v1alpha1.MustParsePrefix("224.0.0.0/4")
	fabric := &evpnv1alpha1.Fabric{
		GenerateName: prefix + "-fabric-",
		Namespace:    ns,
		Spec: evpnv1alpha1.FabricSpec{
			DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"site": zone}},
			Loopbacks:      evpnv1alpha1.FabricLoopbacksSpec{IPAddressPoolRef: v1alpha1.LocalObjectReference{Name: loPool.Name}},
			Underlay: evpnv1alpha1.FabricUnderlaySpec{
				Protocol:          evpnv1alpha1.UnderlayProtocolOSPF,
				InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": uplinkRole}},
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
						DeviceSelector:       metav1.LabelSelector{MatchLabels: map[string]string{"role": "spine"}},
						ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "bgw"}},
					}},
				},
				RouteTargetAllocation: evpnv1alpha1.FabricRouteTargetAllocationSpec{
					Strategy:                 evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministrator,
					FixedGlobalAdministrator: new(int32(65000)),
				},
			},
			BUM: evpnv1alpha1.FabricBUMSpec{
				Type:                  evpnv1alpha1.BUMTypeMulticast,
				DefaultMulticastGroup: &defaultMC,
				PIM: &evpnv1alpha1.FabricPIMSpec{
					AnycastRendezvousPoints: []evpnv1alpha1.AnycastRendezvousPoint{{
						Name:                 "rp",
						MulticastGroups:      []v1alpha1.IPPrefix{defaultMC},
						DeviceSelector:       metav1.LabelSelector{MatchLabels: map[string]string{"role": "spine"}},
						ClientDeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"role": "bgw"}},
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
	for _, fn := range mutateFabric {
		fn(&fabric.Spec)
	}
	Expect(k8sClient.Create(ctx, fabric)).To(Succeed())
	site.fabric = fabric

	for i := range memberCount {
		dev := &v1alpha1.Device{
			GenerateName: fmt.Sprintf("%s-bgw%d-", prefix, i+1),
			Namespace:    ns,
			Labels:       map[string]string{"site": zone, "role": "bgw"},
			Spec: v1alpha1.DeviceSpec{
				Provider: nxv1alpha1.GroupVersion.Group,
				Endpoint: v1alpha1.Endpoint{Address: fmt.Sprintf("192.0.2.%d:9339", 10+i)},
			},
		}
		Expect(k8sClient.Create(ctx, dev)).To(Succeed())
		site.devices = append(site.devices, dev)

		uplink := &v1alpha1.Interface{
			GenerateName: dev.Name + "-fab-",
			Namespace:    ns,
			Labels:       map[string]string{"role": uplinkRole},
			Spec: v1alpha1.InterfaceSpec{
				DeviceRef:  v1alpha1.LocalObjectReference{Name: dev.Name},
				Name:       "Ethernet1/1",
				Type:       v1alpha1.InterfaceTypePhysical,
				AdminState: v1alpha1.AdminStateUp,
			},
		}
		Expect(k8sClient.Create(ctx, uplink)).To(Succeed())
		site.uplinks = append(site.uplinks, uplink)

		dci := &v1alpha1.Interface{
			GenerateName: dev.Name + "-dci-",
			Namespace:    ns,
			Spec: v1alpha1.InterfaceSpec{
				DeviceRef:  v1alpha1.LocalObjectReference{Name: dev.Name},
				Name:       "Ethernet1/2",
				Type:       v1alpha1.InterfaceTypePhysical,
				AdminState: v1alpha1.AdminStateUp,
			},
		}
		Expect(k8sClient.Create(ctx, dci)).To(Succeed())
		site.dciLinks = append(site.dciLinks, dci)

		// Wait for Fabric controller to create lo0 and default-VRF BGP on each member.
		lo0Key := client.ObjectKey{Namespace: ns, Name: fmt.Sprintf("%s-%s-lo%d", fabric.Name, dev.Name, LoopbackRouterID)}
		lo0 := &v1alpha1.Interface{}
		Eventually(func(g Gomega) {
			g.Expect(k8sClient.Get(ctx, lo0Key, lo0)).To(Succeed())
			g.Expect(lo0.HasIPv4()).To(BeTrue())
		}).Should(Succeed())
		site.lo0s = append(site.lo0s, lo0)

		bgp := &v1alpha1.BGP{}
		Eventually(func(g Gomega) {
			list := &v1alpha1.BGPList{}
			g.Expect(k8sClient.List(ctx, list, client.InNamespace(ns), client.MatchingLabels{evpnv1alpha1.FabricLabel: fabric.Name})).To(Succeed())
			var found *v1alpha1.BGP
			for j := range list.Items {
				if list.Items[j].Spec.DeviceRef.Name == dev.Name && list.Items[j].Spec.VrfRef == nil {
					found = &list.Items[j]
					break
				}
			}
			g.Expect(found).NotTo(BeNil())
			bgp = found
		}).Should(Succeed())
		site.bgps = append(site.bgps, bgp)
	}

	DeferCleanup(func() {
		for _, obj := range []client.Object{fabric, sitePool, vipPool, loPool, vniPool} {
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, obj))).To(Succeed())
		}
		for _, d := range site.devices {
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, d))).To(Succeed())
		}
		for _, i := range site.dciLinks {
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, i))).To(Succeed())
		}
		for _, i := range site.uplinks {
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, i))).To(Succeed())
		}
		Expect(k8sClient.DeleteAllOf(ctx, &poolv1alpha1.Claim{}, client.InNamespace(ns))).To(Succeed())
	})

	return site
}

func makeInterconnect(name string, site *interconnectTestSite, group string) *evpnv1alpha1.Interconnect {
	refs := make([]evpnv1alpha1.InterconnectInterface, len(site.dciLinks))
	for i, dci := range site.dciLinks {
		refs[i] = evpnv1alpha1.InterconnectInterface{
			Name:    dci.Name,
			Address: v1alpha1.MustParsePrefix(fmt.Sprintf("192.0.2.%d/31", i*2)),
		}
	}
	return &evpnv1alpha1.Interconnect{
		Name:      name,
		Namespace: metav1.NamespaceDefault,
		Labels:    map[string]string{evpnv1alpha1.InterconnectGroupLabel: group},
		Spec: evpnv1alpha1.InterconnectSpec{
			InterfaceRefs: refs,
			DCI: evpnv1alpha1.InterconnectDCISpec{
				Underlay: evpnv1alpha1.InterconnectUnderlaySpec{Protocol: evpnv1alpha1.InterconnectUnderlayProtocolOSPF},
				Overlay: evpnv1alpha1.InterconnectOverlaySpec{
					Protocol: evpnv1alpha1.InterconnectOverlayProtocolBGP,
					InterconnectSelector: metav1.LabelSelector{
						MatchLabels: map[string]string{evpnv1alpha1.InterconnectGroupLabel: group},
					},
				},
			},
			SiteIDPoolRef:         v1alpha1.LocalObjectReference{Name: site.sitePool.Name},
			AnycastAddressPoolRef: &v1alpha1.LocalObjectReference{Name: site.vipPool.Name},
		},
	}
}

var _ = Describe("Interconnect Controller", func() {
	Context("Phase 1: Site reservation and member validation", func() {
		It("rejects invalid Interconnect manifests via CEL admission", func() {
			site := createInterconnectTestSite("ic-cel", 65001, 2)

			// Duplicate IPv4 host address with different prefix length.
			dup := makeInterconnect("ic-dup", site, "g1")
			dup.Spec.InterfaceRefs[0].Address = v1alpha1.MustParsePrefix("192.0.2.0/31")
			dup.Spec.InterfaceRefs[1].Address = v1alpha1.MustParsePrefix("192.0.2.0/30")
			Expect(k8sClient.Create(ctx, dup)).NotTo(Succeed())

			// IPv6 address rejected.
			v6 := makeInterconnect("ic-v6", site, "g1")
			v6.Spec.InterfaceRefs[0].Address = v1alpha1.MustParsePrefix("2001:db8::1/127")
			Expect(k8sClient.Create(ctx, v6)).NotTo(Succeed())

			// Name > 63 chars rejected.
			long := makeInterconnect(strings.Repeat("a", 64), site, "g1")
			Expect(k8sClient.Create(ctx, long)).NotTo(Succeed())
		})

		It("acquires the site lock without Interconnect ownerRef and rejects contenders", func() {
			site := createInterconnectTestSite("ic-lock", 65001, 2)

			ic1 := makeInterconnect("ic-holder-"+site.fabric.Name[len(site.fabric.Name)-5:], site, "g-lock")
			Expect(k8sClient.Create(ctx, ic1)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ic1))).To(Succeed())
				Eventually(func(g Gomega) {
					g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic1), &evpnv1alpha1.Interconnect{}))).To(BeTrue())
				}).Should(Succeed())
			})

			siteClaimKey := client.ObjectKey{Namespace: metav1.NamespaceDefault, Name: site.fabric.Name + "-site-id"}
			Eventually(func(g Gomega) {
				claim := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, siteClaimKey, claim)).To(Succeed())
				g.Expect(claim.Labels).To(HaveKeyWithValue(evpnv1alpha1.InterconnectLabel, ic1.Name))
				g.Expect(claim.Labels).To(HaveKeyWithValue(evpnv1alpha1.FabricLabel, site.fabric.Name))
				// No Interconnect owner reference on Claims.
				for _, ref := range claim.OwnerReferences {
					g.Expect(ref.Kind).NotTo(Equal("Interconnect"))
				}
			}).Should(Succeed())

			// A contender targeting the same Fabric gets ResourceConflictReason.
			ic2 := makeInterconnect("ic-contender-"+site.fabric.Name[len(site.fabric.Name)-5:], site, "g-lock")
			Expect(k8sClient.Create(ctx, ic2)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ic2))).To(Succeed())
				Eventually(func(g Gomega) {
					g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic2), &evpnv1alpha1.Interconnect{}))).To(BeTrue())
				}).Should(Succeed())
			})

			Eventually(func(g Gomega) {
				got := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic2), got)).To(Succeed())
				g.Expect(conditions.Get(got, evpnv1alpha1.UnderlayConvergedCondition)).To(SatisfyAll(
					HaveField("Status", metav1.ConditionFalse),
					HaveField("Reason", evpnv1alpha1.ResourceConflictReason),
					HaveField("Message", ContainSubstring(ic1.Name)),
				))
				g.Expect(conditions.Get(got, evpnv1alpha1.OverlayConvergedCondition)).To(SatisfyAll(
					HaveField("Status", metav1.ConditionFalse),
					HaveField("Reason", evpnv1alpha1.ResourceConflictReason),
				))
				g.Expect(conditions.IsReady(got)).To(BeFalse())
			}).Should(Succeed())

			// Delete ic1 -> site Claim is deleted -> ic2 acquires the lock!
			Expect(k8sClient.Delete(ctx, ic1)).To(Succeed())
			Eventually(func(g Gomega) {
				claim := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, siteClaimKey, claim)).To(Succeed())
				g.Expect(claim.Labels).To(HaveKeyWithValue(evpnv1alpha1.InterconnectLabel, ic2.Name))
			}).Should(Succeed())
		})

		It("reports terminating Device, VPCDomain, and Fabric prerequisite failures", func() {
			site := createInterconnectTestSite("ic-prereq", 65001, 2)

			// Add a VPCDomain on member 0 -> ResourceConflictReason.
			vpc := &nxv1alpha1.VPCDomain{
				GenerateName: "vpc-",
				Namespace:    metav1.NamespaceDefault,
				Spec: nxv1alpha1.VPCDomainSpec{
					DeviceRef:       v1alpha1.LocalObjectReference{Name: site.devices[0].Name},
					AdminState:      v1alpha1.AdminStateUp,
					DomainID:        1,
					RolePriority:    100,
					SystemPriority:  100,
					DelayRestoreSVI: 10,
					DelayRestoreVPC: 30,
					Peer: nxv1alpha1.Peer{
						AdminState:   v1alpha1.AdminStateUp,
						InterfaceRef: v1alpha1.LocalObjectReference{Name: site.uplinks[0].Name},
						KeepAlive: nxv1alpha1.KeepAlive{
							Source:      "10.0.0.1",
							Destination: "10.0.0.2",
							VrfName:     "management",
						},
					},
				},
			}
			Expect(k8sClient.Create(ctx, vpc)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, vpc))).To(Succeed())
			})

			ic := makeInterconnect("ic-prereq-"+site.fabric.Name[len(site.fabric.Name)-5:], site, "g-prereq")
			Expect(k8sClient.Create(ctx, ic)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ic))).To(Succeed())
				Eventually(func(g Gomega) {
					g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic), &evpnv1alpha1.Interconnect{}))).To(BeTrue())
				}).Should(Succeed())
			})

			Eventually(func(g Gomega) {
				got := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic), got)).To(Succeed())
				g.Expect(conditions.Get(got, evpnv1alpha1.UnderlayConvergedCondition)).To(SatisfyAll(
					HaveField("Status", metav1.ConditionFalse),
					HaveField("Reason", evpnv1alpha1.ResourceConflictReason),
					HaveField("Message", ContainSubstring("VPCDomain")),
				))
			}).Should(Succeed())

			// Removing VPCDomain wakes Interconnect via watch and acquires site lock.
			Expect(k8sClient.Delete(ctx, vpc)).To(Succeed())
			siteClaimKey := client.ObjectKey{Namespace: metav1.NamespaceDefault, Name: site.fabric.Name + "-site-id"}
			Eventually(func(g Gomega) {
				claim := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, siteClaimKey, claim)).To(Succeed())
				g.Expect(claim.Labels).To(HaveKeyWithValue(evpnv1alpha1.InterconnectLabel, ic.Name))
			}).Should(Succeed())

			// Hold a member Device in deletion -> WaitingForDependenciesReason.
			dev0Key := client.ObjectKeyFromObject(site.devices[0])
			dev0 := &v1alpha1.Device{}
			Expect(k8sClient.Get(ctx, dev0Key, dev0)).To(Succeed())
			dev0.Finalizers = append(dev0.Finalizers, "test.wireapi.dev/hold")
			Expect(k8sClient.Update(ctx, dev0)).To(Succeed())
			DeferCleanup(func() {
				cur := &v1alpha1.Device{}
				if err := k8sClient.Get(ctx, dev0Key, cur); err == nil {
					cur.Finalizers = nil
					Expect(client.IgnoreNotFound(k8sClient.Update(ctx, cur))).To(Succeed())
				}
			})
			Expect(k8sClient.Delete(ctx, dev0)).To(Succeed())

			Eventually(func(g Gomega) {
				got := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic), got)).To(Succeed())
				g.Expect(conditions.Get(got, evpnv1alpha1.UnderlayConvergedCondition)).To(SatisfyAll(
					HaveField("Status", metav1.ConditionFalse),
					HaveField("Reason", v1alpha1.WaitingForDependenciesReason),
					HaveField("Message", ContainSubstring("terminating")),
				))
			}).Should(Succeed())
		})

		It("rejects a DCI port in a non-default VRF and waits for a terminating DCI port", func() {
			site := createInterconnectTestSite("ic-dcivrf", 65001, 2)

			// DCI port 0 in a tenant VRF -> InvalidInterfaceReason.
			port0 := &v1alpha1.Interface{}
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(site.dciLinks[0]), port0)).To(Succeed())
			port0.Spec.VrfRef = &v1alpha1.LocalObjectReference{Name: "tenant-a"}
			Expect(k8sClient.Update(ctx, port0)).To(Succeed())

			ic := makeInterconnect("ic-dcivrf-"+site.fabric.Name[len(site.fabric.Name)-5:], site, "g-dcivrf")
			Expect(k8sClient.Create(ctx, ic)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ic))).To(Succeed())
			})

			Eventually(func(g Gomega) {
				got := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic), got)).To(Succeed())
				g.Expect(conditions.Get(got, evpnv1alpha1.UnderlayConvergedCondition)).To(SatisfyAll(
					HaveField("Reason", evpnv1alpha1.InvalidInterfaceReason),
					HaveField("Message", ContainSubstring("default VRF")),
				))
			}).Should(Succeed())

			// Moving the port back to the default VRF wakes the Interconnect via the Interface watch.
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(port0), port0)).To(Succeed())
			port0.Spec.VrfRef = nil
			Expect(k8sClient.Update(ctx, port0)).To(Succeed())
			Eventually(func(g Gomega) {
				claim := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: metav1.NamespaceDefault, Name: site.fabric.Name + "-site-id"}, claim)).To(Succeed())
			}).Should(Succeed())

			// Hold DCI port 1 in deletion -> WaitingForDependenciesReason.
			port1Key := client.ObjectKeyFromObject(site.dciLinks[1])
			port1 := &v1alpha1.Interface{}
			Expect(k8sClient.Get(ctx, port1Key, port1)).To(Succeed())
			port1.Finalizers = append(port1.Finalizers, "test.wireapi.dev/hold")
			Expect(k8sClient.Update(ctx, port1)).To(Succeed())
			DeferCleanup(func() {
				cur := &v1alpha1.Interface{}
				if err := k8sClient.Get(ctx, port1Key, cur); err == nil {
					cur.Finalizers = nil
					Expect(client.IgnoreNotFound(k8sClient.Update(ctx, cur))).To(Succeed())
				}
			})
			Expect(k8sClient.Delete(ctx, port1)).To(Succeed())

			Eventually(func(g Gomega) {
				got := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic), got)).To(Succeed())
				g.Expect(conditions.Get(got, evpnv1alpha1.UnderlayConvergedCondition)).To(SatisfyAll(
					HaveField("Reason", v1alpha1.WaitingForDependenciesReason),
					HaveField("Message", ContainSubstring("is being deleted")),
				))
			}).Should(Succeed())
		})

		It("preserves last observed conditions on transient Kubernetes client errors", func() {
			ic := &evpnv1alpha1.Interconnect{
				Name:       "ic-transient",
				Namespace:  metav1.NamespaceDefault,
				Finalizers: []string{evpnv1alpha1.FinalizerName},
				Spec: evpnv1alpha1.InterconnectSpec{
					InterfaceRefs: []evpnv1alpha1.InterconnectInterface{
						{Name: "dci-a", Address: v1alpha1.MustParsePrefix("192.0.2.0/31")},
						{Name: "dci-b", Address: v1alpha1.MustParsePrefix("192.0.2.2/31")},
					},
					DCI: evpnv1alpha1.InterconnectDCISpec{
						Underlay: evpnv1alpha1.InterconnectUnderlaySpec{Protocol: evpnv1alpha1.InterconnectUnderlayProtocolOSPF},
						Overlay:  evpnv1alpha1.InterconnectOverlaySpec{Protocol: evpnv1alpha1.InterconnectOverlayProtocolBGP},
					},
					SiteIDPoolRef: v1alpha1.LocalObjectReference{Name: "site-pool"},
				},
				Status: evpnv1alpha1.InterconnectStatus{
					Conditions: []metav1.Condition{
						{Type: v1alpha1.ReadyCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ReadyReason, Message: "Prior ready"},
						{Type: evpnv1alpha1.UnderlayConvergedCondition, Status: metav1.ConditionTrue, Reason: evpnv1alpha1.ConvergedReason, Message: "Prior underlay"},
						{Type: evpnv1alpha1.OverlayConvergedCondition, Status: metav1.ConditionTrue, Reason: evpnv1alpha1.ConvergedReason, Message: "Prior overlay"},
					},
				},
			}

			fakeClient := fake.NewClientBuilder().
				WithScheme(k8sManager.GetScheme()).
				WithStatusSubresource(&evpnv1alpha1.Interconnect{}).
				WithObjects(ic).
				WithInterceptorFuncs(interceptor.Funcs{
					Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
						if _, ok := obj.(*v1alpha1.Interface); ok {
							return errors.New("injected transient API error")
						}
						return c.Get(ctx, key, obj, opts...)
					},
				}).
				Build()

			rec := &InterconnectReconciler{Client: fakeClient, Scheme: k8sManager.GetScheme()}
			_, err := rec.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(ic)})
			Expect(err).To(MatchError(ContainSubstring("injected transient API error")))
			Expect(errors.Is(err, reconcile.TerminalError(nil))).To(BeFalse())

			got := &evpnv1alpha1.Interconnect{}
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(ic), got)).To(Succeed())
			Expect(conditions.IsReady(got)).To(BeTrue())
			Expect(conditions.Get(got, evpnv1alpha1.UnderlayConvergedCondition).Message).To(Equal("Prior underlay"))
		})

		It("re-enqueues when BGP FabricLabel is added and removed without spec changes", func() {
			site := createInterconnectTestSite("ic-bgplbl", 65001, 2)
			ic := makeInterconnect("ic-bgplbl-"+site.fabric.Name[len(site.fabric.Name)-5:], site, "g-bgplbl")
			Expect(k8sClient.Create(ctx, ic)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ic))).To(Succeed())
			})

			// Wait for site lock to be acquired.
			Eventually(func(g Gomega) {
				claim := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: metav1.NamespaceDefault, Name: site.fabric.Name + "-site-id"}, claim)).To(Succeed())
			}).Should(Succeed())

			// Create an extra default-VRF BGP without FabricLabel (unmanaged by Fabric).
			extraBGP := &v1alpha1.BGP{
				Name:      "extra-bgp-" + site.fabric.Name[len(site.fabric.Name)-5:],
				Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.BGPSpec{
					DeviceRef:  v1alpha1.LocalObjectReference{Name: site.devices[0].Name},
					AdminState: v1alpha1.AdminStateUp,
					ASNumber:   intstr.FromInt(65001),
					RouterID:   "10.255.0.1",
				},
			}
			Expect(k8sClient.Create(ctx, extraBGP)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, extraBGP))).To(Succeed())
			})

			// Add FabricLabel (metadata-only change) -> Interconnect wakes and reports ResourceConflict.
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(extraBGP), extraBGP)).To(Succeed())
			orig := extraBGP.DeepCopy()
			extraBGP.Labels = map[string]string{evpnv1alpha1.FabricLabel: site.fabric.Name}
			Expect(k8sClient.Patch(ctx, extraBGP, client.MergeFrom(orig))).To(Succeed())

			Eventually(func(g Gomega) {
				got := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic), got)).To(Succeed())
				cond := conditions.Get(got, evpnv1alpha1.UnderlayConvergedCondition)
				g.Expect(cond).NotTo(BeNil())
				g.Expect(cond.Reason).To(Equal(evpnv1alpha1.ResourceConflictReason))
				g.Expect(cond.Message).To(ContainSubstring("Multiple default-VRF BGPs"))
			}).Should(Succeed())

			// Remove FabricLabel (metadata-only change) -> Interconnect wakes and clears the conflict.
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(extraBGP), extraBGP)).To(Succeed())
			orig = extraBGP.DeepCopy()
			delete(extraBGP.Labels, evpnv1alpha1.FabricLabel)
			Expect(k8sClient.Patch(ctx, extraBGP, client.MergeFrom(orig))).To(Succeed())

			Eventually(func(g Gomega) {
				got := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic), got)).To(Succeed())
				cond := conditions.Get(got, evpnv1alpha1.UnderlayConvergedCondition)
				g.Expect(cond).NotTo(BeNil())
				g.Expect(cond.Reason).NotTo(Equal(evpnv1alpha1.ResourceConflictReason))
			}).Should(Succeed())
		})

		It("reports ResourceConflict when a pre-provisioned site Claim references a different pool", func() {
			site := createInterconnectTestSite("ic-sitepool", 65001, 2)
			icName := "ic-sitepool-" + site.fabric.Name[len(site.fabric.Name)-5:]

			preClaim := &poolv1alpha1.Claim{
				Name:      site.fabric.Name + "-site-id",
				Namespace: metav1.NamespaceDefault,
				Labels: map[string]string{
					evpnv1alpha1.InterconnectLabel: icName,
					evpnv1alpha1.FabricLabel:       site.fabric.Name,
				},
				Spec: poolv1alpha1.ClaimSpec{
					PoolRef: v1alpha1.TypedLocalObjectReference{
						APIVersion: poolv1alpha1.GroupVersion.String(),
						Kind:       "IndexPool",
						Name:       "wrong-site-pool",
					},
				},
			}
			Expect(k8sClient.Create(ctx, preClaim)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, preClaim))).To(Succeed())
			})

			ic := makeInterconnect(icName, site, "g-sitepool")
			Expect(k8sClient.Create(ctx, ic)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ic))).To(Succeed())
			})

			Eventually(func(g Gomega) {
				got := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic), got)).To(Succeed())
				cond := conditions.Get(got, evpnv1alpha1.UnderlayConvergedCondition)
				g.Expect(cond).NotTo(BeNil())
				g.Expect(cond.Reason).To(Equal(evpnv1alpha1.ResourceConflictReason))
				g.Expect(cond.Message).To(ContainSubstring("wrong-site-pool"))
			}).Should(Succeed())
		})

		It("adopts an unlabelled pre-provisioned site Claim and sets the Fabric label", func() {
			site := createInterconnectTestSite("ic-adoptsite", 65001, 2)
			siteClaimKey := client.ObjectKey{Namespace: metav1.NamespaceDefault, Name: site.fabric.Name + "-site-id"}

			preClaim := &poolv1alpha1.Claim{
				Name:      siteClaimKey.Name,
				Namespace: siteClaimKey.Namespace,
				Spec: poolv1alpha1.ClaimSpec{
					PoolRef: v1alpha1.TypedLocalObjectReference{
						APIVersion: poolv1alpha1.GroupVersion.String(),
						Kind:       "IndexPool",
						Name:       site.sitePool.Name,
					},
				},
			}
			Expect(k8sClient.Create(ctx, preClaim)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, preClaim))).To(Succeed())
			})

			ic := makeInterconnect("ic-adoptsite-"+site.fabric.Name[len(site.fabric.Name)-5:], site, "g-adoptsite")
			Expect(k8sClient.Create(ctx, ic)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ic))).To(Succeed())
			})

			Eventually(func(g Gomega) {
				got := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, siteClaimKey, got)).To(Succeed())
				g.Expect(got.UID).To(Equal(preClaim.UID))
				g.Expect(got.Labels).To(HaveKeyWithValue(evpnv1alpha1.InterconnectLabel, ic.Name))
				g.Expect(got.Labels).To(HaveKeyWithValue(evpnv1alpha1.FabricLabel, site.fabric.Name))

				cur := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic), cur)).To(Succeed())
				g.Expect(cur.Status.SiteID).NotTo(BeNil())
			}).Should(Succeed())
		})
	})

	Context("Phases 2 & 3: Site ID and shared anycast VIP allocation", func() {
		It("clears status.siteID while the site Claim is not allocated", func() {
			ic := &evpnv1alpha1.Interconnect{Status: evpnv1alpha1.InterconnectStatus{SiteID: new(int64(7))}}
			state := newInterconnectState()
			state.site = &poolv1alpha1.Claim{Name: "fabric-site-id"}
			rec := &InterconnectReconciler{}
			Expect(rec.reconcileSiteID(ic, state)).To(Succeed())
			Expect(ic.Status.SiteID).To(BeNil())
			Expect(conditions.Get(ic, evpnv1alpha1.OverlayConvergedCondition)).To(HaveField("Reason", v1alpha1.WaitingForDependenciesReason))
		})
		It("allocates a site ID and identical /32 Loopback9 on 4 members and holds Claims while bricks finalize", func() {
			site := createInterconnectTestSite("ic-vip4", 65001, 4)

			ic := makeInterconnect("ic-vip4-"+site.fabric.Name[len(site.fabric.Name)-5:], site, "g-vip4")
			Expect(k8sClient.Create(ctx, ic)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ic))).To(Succeed())
			})

			// Wait for status.siteId and 4 Loopback9 Interfaces sharing one /32.
			var sharedAddr v1alpha1.IPPrefix
			Eventually(func(g Gomega) {
				got := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic), got)).To(Succeed())
				g.Expect(got.Status.SiteID).NotTo(BeNil())
				g.Expect(*got.Status.SiteID).To(BeNumerically(">=", 1))

				intfs := &v1alpha1.InterfaceList{}
				g.Expect(k8sClient.List(ctx, intfs, client.InNamespace(metav1.NamespaceDefault), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic.Name})).To(Succeed())
				var lo9s []*v1alpha1.Interface
				for i := range intfs.Items {
					if metav1.IsControlledBy(&intfs.Items[i], got) {
						lo9s = append(lo9s, &intfs.Items[i])
					}
				}
				g.Expect(lo9s).To(HaveLen(4))
				for _, lo9 := range lo9s {
					g.Expect(lo9.Spec.Name).To(Equal("Loopback9"))
					g.Expect(lo9.Labels).NotTo(HaveKey(evpnv1alpha1.FabricLabel))
					g.Expect(lo9.Spec.IPv4).NotTo(BeNil())
					g.Expect(lo9.Spec.IPv4.Addresses).To(HaveLen(1))
					if !sharedAddr.IsValid() {
						sharedAddr = lo9.Spec.IPv4.Addresses[0]
					}
					g.Expect(lo9.Spec.IPv4.Addresses[0]).To(Equal(sharedAddr))
				}
			}).Should(Succeed())

			// Hold one lo9 with a test finalizer, delete Interconnect, and verify Claims remain.
			lo9Key := client.ObjectKey{Namespace: metav1.NamespaceDefault, Name: "interconnect-" + hash(ic, site.devices[0]) + "-lo9"}
			lo9 := &v1alpha1.Interface{}
			Expect(k8sClient.Get(ctx, lo9Key, lo9)).To(Succeed())
			lo9.Finalizers = append(lo9.Finalizers, "test.wireapi.dev/hold")
			Expect(k8sClient.Update(ctx, lo9)).To(Succeed())

			Expect(k8sClient.Delete(ctx, ic)).To(Succeed())

			vipClaimKey := client.ObjectKey{Namespace: metav1.NamespaceDefault, Name: ic.Name + "-anycast-vip"}
			siteClaimKey := client.ObjectKey{Namespace: metav1.NamespaceDefault, Name: site.fabric.Name + "-site-id"}
			Consistently(func(g Gomega) {
				vip := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, vipClaimKey, vip)).To(Succeed())
				g.Expect(vip.DeletionTimestamp.IsZero()).To(BeTrue())
				sc := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, siteClaimKey, sc)).To(Succeed())
				g.Expect(sc.DeletionTimestamp.IsZero()).To(BeTrue())
			}, "1s", "200ms").Should(Succeed())

			// Release test finalizer -> lo9, Claims, and Interconnect finish deleting.
			Expect(k8sClient.Get(ctx, lo9Key, lo9)).To(Succeed())
			lo9.Finalizers = nil
			Expect(k8sClient.Update(ctx, lo9)).To(Succeed())

			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic), &evpnv1alpha1.Interconnect{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, vipClaimKey, &poolv1alpha1.Claim{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, siteClaimKey, &poolv1alpha1.Claim{}))).To(BeTrue())
			}).Should(Succeed())
		})

		It("binds a pre-provisioned site ID and supports manual Retain rebinding", func() {
			site := createInterconnectTestSite("ic-retain", 65002, 2)

			// Create a Retain IndexPool for this test.
			retainPool := &poolv1alpha1.IndexPool{
				GenerateName: "ic-retain-pool-",
				Namespace:    metav1.NamespaceDefault,
				Spec: poolv1alpha1.IndexPoolSpec{
					ReclaimPolicy: poolv1alpha1.ReclaimPolicyRetain,
					Ranges:        []v1alpha1.IndexRange{{Start: 1, End: 100}},
				},
			}
			Expect(k8sClient.Create(ctx, retainPool)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, retainPool))).To(Succeed())
			})
			site.sitePool = retainPool

			// Pre-provision Index 42 for <fabric>-site-id.
			siteClaimName := site.fabric.Name + "-site-id"
			idx := &poolv1alpha1.Index{
				Name:      site.sitePool.Name + "-42",
				Namespace: metav1.NamespaceDefault,
				Annotations: map[string]string{
					poolv1alpha1.AllowBindingAnnotation: "true",
				},
				Spec: poolv1alpha1.IndexSpec{
					PoolRef: v1alpha1.TypedLocalObjectReference{
						APIVersion: poolv1alpha1.GroupVersion.String(),
						Kind:       "IndexPool",
						Name:       site.sitePool.Name,
					},
					Index:    42,
					ClaimRef: &poolv1alpha1.ClaimRef{Name: siteClaimName},
				},
			}
			Expect(k8sClient.Create(ctx, idx)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, idx))).To(Succeed())
			})

			icName := "ic-ret-" + site.fabric.Name[len(site.fabric.Name)-5:]
			ic := makeInterconnect(icName, site, "g-ret")
			Expect(k8sClient.Create(ctx, ic)).To(Succeed())

			Eventually(func(g Gomega) {
				got := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic), got)).To(Succeed())
				g.Expect(got.Status.SiteID).NotTo(BeNil())
				g.Expect(*got.Status.SiteID).To(Equal(int64(42)))
			}).Should(Succeed())

			// Delete Interconnect and wait for old Claim cleanup.
			Expect(k8sClient.Delete(ctx, ic)).To(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic), &evpnv1alpha1.Interconnect{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: metav1.NamespaceDefault, Name: siteClaimName}, &poolv1alpha1.Claim{}))).To(BeTrue())
			}).Should(Succeed())

			// Manual Retain rebinding: restore claimRef.name and allow-binding on the retained Index.
			Eventually(func(g Gomega) {
				cur := &poolv1alpha1.Index{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(idx), cur)).To(Succeed())
				if cur.Annotations == nil {
					cur.Annotations = make(map[string]string)
				}
				cur.Annotations[poolv1alpha1.AllowBindingAnnotation] = "true"
				cur.Spec.ClaimRef = &poolv1alpha1.ClaimRef{Name: siteClaimName}
				g.Expect(k8sClient.Update(ctx, cur)).To(Succeed())
			}).Should(Succeed())

			// Recreate Interconnect -> rebinds to site ID 42.
			ic2 := makeInterconnect(icName, site, "g-ret")
			Expect(k8sClient.Create(ctx, ic2)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ic2))).To(Succeed())
			})
			Eventually(func(g Gomega) {
				got := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic2), got)).To(Succeed())
				g.Expect(got.Status.SiteID).NotTo(BeNil())
				g.Expect(*got.Status.SiteID).To(Equal(int64(42)))
			}).Should(Succeed())
		})

		It("rejects a pre-provisioned VIP Claim from the wrong pool and recovers once it is deleted", func() {
			site := createInterconnectTestSite("ic-previp", 65003, 2)
			icName := "ic-previp-" + site.fabric.Name[len(site.fabric.Name)-5:]
			vipClaimKey := client.ObjectKey{Namespace: metav1.NamespaceDefault, Name: icName + "-anycast-vip"}

			// Pre-provision an unlabelled VIP Claim referencing the wrong pool -> ResourceConflict.
			badVIP := &poolv1alpha1.Claim{
				Name:      vipClaimKey.Name,
				Namespace: vipClaimKey.Namespace,
				Spec: poolv1alpha1.ClaimSpec{
					PoolRef: v1alpha1.TypedLocalObjectReference{
						APIVersion: poolv1alpha1.GroupVersion.String(),
						Kind:       "IPAddressPool",
						Name:       "wrong-vip-pool",
					},
				},
			}
			Expect(k8sClient.Create(ctx, badVIP)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, badVIP))).To(Succeed())
			})

			ic := makeInterconnect(icName, site, "g-previp")
			Expect(k8sClient.Create(ctx, ic)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ic))).To(Succeed())
			})

			Eventually(func(g Gomega) {
				got := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic), got)).To(Succeed())
				cond := conditions.Get(got, evpnv1alpha1.UnderlayConvergedCondition)
				g.Expect(cond).NotTo(BeNil())
				g.Expect(cond.Reason).To(Equal(evpnv1alpha1.ResourceConflictReason))
				g.Expect(cond.Message).To(ContainSubstring("wrong-vip-pool"))
			}).Should(Succeed())

			// Deleting the unlabelled Claim alone wakes the Interconnect (the Claim watch
			// matches the predictable name), which then creates its own Claim from the right pool.
			Expect(k8sClient.Delete(ctx, badVIP)).To(Succeed())
			Eventually(func(g Gomega) {
				got := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, vipClaimKey, got)).To(Succeed())
				g.Expect(got.Labels[evpnv1alpha1.InterconnectLabel]).To(Equal(ic.Name))
				g.Expect(got.Spec.PoolRef.Name).To(Equal(site.vipPool.Name))
			}).Should(Succeed())
		})

		It("adopts an unlabelled pre-provisioned VIP Claim and deletes it on finalize", func() {
			site := createInterconnectTestSite("ic-adoptvip", 65003, 2)
			icName := "ic-adoptvip-" + site.fabric.Name[len(site.fabric.Name)-5:]
			vipClaimKey := client.ObjectKey{Namespace: metav1.NamespaceDefault, Name: icName + "-anycast-vip"}

			goodVIP := &poolv1alpha1.Claim{
				Name:      vipClaimKey.Name,
				Namespace: vipClaimKey.Namespace,
				Spec: poolv1alpha1.ClaimSpec{
					PoolRef: v1alpha1.TypedLocalObjectReference{
						APIVersion: poolv1alpha1.GroupVersion.String(),
						Kind:       "IPAddressPool",
						Name:       site.vipPool.Name,
					},
				},
			}
			Expect(k8sClient.Create(ctx, goodVIP)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, goodVIP))).To(Succeed())
			})

			ic := makeInterconnect(icName, site, "g-adoptvip")
			Expect(k8sClient.Create(ctx, ic)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ic))).To(Succeed())
			})

			Eventually(func(g Gomega) {
				got := &poolv1alpha1.Claim{}
				g.Expect(k8sClient.Get(ctx, vipClaimKey, got)).To(Succeed())
				g.Expect(got.UID).To(Equal(goodVIP.UID))
				g.Expect(got.Labels[evpnv1alpha1.InterconnectLabel]).To(Equal(ic.Name))
			}).Should(Succeed())

			Expect(k8sClient.Delete(ctx, ic)).To(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic), &evpnv1alpha1.Interconnect{}))).To(BeTrue())
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, vipClaimKey, &poolv1alpha1.Claim{}))).To(BeTrue())
			}).Should(Succeed())
		})
	})

	Context("Phase 4: DCI port addressing and OSPF with loopback redistribution", func() {
		It("addresses DCI ports, creates PrefixSet/RoutingPolicy/OSPF DCI, reverts edits, and releases ports on removal and finalize", func() {
			site := createInterconnectTestSite("ic-dci", 65001, 2)

			// Add a second DCI port on member 0 with pre-existing MTU 1600 (unset in Interconnect)
			// and pre-existing equal IPv4 address (adopted).
			extraDCI := &v1alpha1.Interface{
				GenerateName: site.devices[0].Name + "-dci2-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.InterfaceSpec{
					DeviceRef:  v1alpha1.LocalObjectReference{Name: site.devices[0].Name},
					Name:       "Ethernet1/3",
					Type:       v1alpha1.InterfaceTypePhysical,
					AdminState: v1alpha1.AdminStateUp,
					MTU:        1600,
					IPv4: &v1alpha1.InterfaceIPv4{
						Addresses: []v1alpha1.IPPrefix{v1alpha1.MustParsePrefix("192.0.2.10/31")},
					},
				},
			}
			Expect(k8sClient.Create(ctx, extraDCI)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, extraDCI))).To(Succeed())
			})

			ic := makeInterconnect("ic-dci-"+site.fabric.Name[len(site.fabric.Name)-5:], site, "g-dci")
			ic.Spec.InterfaceRefs[0].MTU = new(int32(9216))
			ic.Spec.InterfaceRefs = append(ic.Spec.InterfaceRefs, evpnv1alpha1.InterconnectInterface{
				Name:    extraDCI.Name,
				Address: v1alpha1.MustParsePrefix("192.0.2.10/31"),
			})
			Expect(k8sClient.Create(ctx, ic)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ic))).To(Succeed())
			})

			dev0 := site.devices[0]
			prefix0 := "interconnect-" + hash(ic, dev0)

			// Verify DCI port addressing, PrefixSet, RoutingPolicy, and OSPF DCI.
			Eventually(func(g Gomega) {
				p0 := &v1alpha1.Interface{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(site.dciLinks[0]), p0)).To(Succeed())
				g.Expect(p0.Labels).To(HaveKeyWithValue(evpnv1alpha1.InterconnectLabel, ic.Name))
				g.Expect(p0.Labels).NotTo(HaveKey(evpnv1alpha1.FabricLabel))
				g.Expect(p0.Spec.MTU).To(Equal(int32(9216)))
				g.Expect(p0.Spec.IPv4).NotTo(BeNil())
				g.Expect(p0.Spec.IPv4.Addresses).To(ConsistOf(v1alpha1.MustParsePrefix("192.0.2.0/31")))

				pExtra := &v1alpha1.Interface{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(extraDCI), pExtra)).To(Succeed())
				g.Expect(pExtra.Labels).To(HaveKeyWithValue(evpnv1alpha1.InterconnectLabel, ic.Name))
				g.Expect(pExtra.Spec.MTU).To(Equal(int32(1600)))

				ps := &v1alpha1.PrefixSet{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: metav1.NamespaceDefault, Name: prefix0 + "-lo"}, ps)).To(Succeed())
				g.Expect(ps.Spec.Name).To(Equal("dci-lo"))
				lo1 := &v1alpha1.Interface{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: metav1.NamespaceDefault, Name: fmt.Sprintf("%s-%s-lo%d", site.fabric.Name, site.devices[0].Name, LoopbackVTEP)}, lo1)).To(Succeed())
				g.Expect(lo1.HasIPv4()).To(BeTrue())
				g.Expect(ps.Spec.Entries).To(HaveLen(3))
				g.Expect(ps.Spec.Entries[0].Prefix).To(Equal(site.lo0s[0].Spec.IPv4.Addresses[0]))
				g.Expect(ps.Spec.Entries[1].Prefix).To(Equal(lo1.Spec.IPv4.Addresses[0]))
				g.Expect(ps.Labels).NotTo(HaveKey(evpnv1alpha1.FabricLabel))

				rp := &v1alpha1.RoutingPolicy{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: metav1.NamespaceDefault, Name: prefix0 + "-direct"}, rp)).To(Succeed())
				g.Expect(rp.Spec.Name).To(Equal("dci-lo-direct"))
				g.Expect(rp.Labels).NotTo(HaveKey(evpnv1alpha1.FabricLabel))

				ospf := &v1alpha1.OSPF{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: metav1.NamespaceDefault, Name: prefix0 + "-ospf"}, ospf)).To(Succeed())
				g.Expect(ospf.Spec.Instance).To(Equal("DCI"))
				g.Expect(ospf.Labels).NotTo(HaveKey(evpnv1alpha1.FabricLabel))
				g.Expect(ospf.Spec.InterfaceRefs).To(HaveLen(2))
				g.Expect(ospf.Spec.RedistributeDirectRoutes).To(Equal(&v1alpha1.OSPFRedistributeDirectRoutes{
					RoutingPolicyRef: v1alpha1.LocalObjectReference{Name: prefix0 + "-direct"},
				}))
			}).Should(Succeed())

			// Manual address edit on a managed DCI port is reverted while label remains.
			p0 := &v1alpha1.Interface{}
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(site.dciLinks[0]), p0)).To(Succeed())
			p0.Spec.IPv4.Addresses = []v1alpha1.IPPrefix{v1alpha1.MustParsePrefix("192.0.2.98/31")}
			Expect(k8sClient.Update(ctx, p0)).To(Succeed())
			Eventually(func(g Gomega) {
				cur := &v1alpha1.Interface{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(site.dciLinks[0]), cur)).To(Succeed())
				g.Expect(cur.Spec.IPv4.Addresses).To(ConsistOf(v1alpha1.MustParsePrefix("192.0.2.0/31")))
			}).Should(Succeed())

			// Removing extraDCI drops it from OSPF and then releases its address and label while keeping MTU.
			Eventually(func(g Gomega) {
				cur := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic), cur)).To(Succeed())
				cur.Spec.InterfaceRefs = cur.Spec.InterfaceRefs[:2]
				g.Expect(k8sClient.Update(ctx, cur)).To(Succeed())
			}).Should(Succeed())

			Eventually(func(g Gomega) {
				ospf := &v1alpha1.OSPF{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: metav1.NamespaceDefault, Name: prefix0 + "-ospf"}, ospf)).To(Succeed())
				g.Expect(ospf.Spec.InterfaceRefs).To(HaveLen(1))

				pExtra := &v1alpha1.Interface{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(extraDCI), pExtra)).To(Succeed())
				g.Expect(pExtra.Labels).NotTo(HaveKey(evpnv1alpha1.InterconnectLabel))
				g.Expect(pExtra.Spec.IPv4).To(BeNil())
				g.Expect(pExtra.Spec.MTU).To(Equal(int32(1600)))
			}).Should(Succeed())

			// Finalize releases all remaining DCI ports while keeping the Interface objects and MTU.
			Expect(k8sClient.Delete(ctx, ic)).To(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic), &evpnv1alpha1.Interconnect{}))).To(BeTrue())
				for _, link := range site.dciLinks {
					cur := &v1alpha1.Interface{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(link), cur)).To(Succeed())
					g.Expect(cur.Labels).NotTo(HaveKey(evpnv1alpha1.InterconnectLabel))
					g.Expect(cur.Spec.IPv4).To(BeNil())
				}
			}).Should(Succeed())
		})

		It("prunes all owned bricks and releases the DCI port when a member device is removed", func() {
			site := createInterconnectTestSite("ic-prune3", 65004, 3)
			ic := makeInterconnect("ic-prune3-"+site.fabric.Name[len(site.fabric.Name)-5:], site, "g-prune3")
			Expect(k8sClient.Create(ctx, ic)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ic))).To(Succeed())
			})

			// Wait for all 3 members to get OSPF, RoutingPolicy, PrefixSet, Loopback9, and BorderGateway.
			matchIC := client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic.Name}
			Eventually(func(g Gomega) {
				ospfs := &v1alpha1.OSPFList{}
				g.Expect(k8sClient.List(ctx, ospfs, client.InNamespace(metav1.NamespaceDefault), matchIC)).To(Succeed())
				g.Expect(ospfs.Items).To(HaveLen(3))
				bgws := &nxv1alpha1.BorderGatewayList{}
				g.Expect(k8sClient.List(ctx, bgws, client.InNamespace(metav1.NamespaceDefault), matchIC)).To(Succeed())
				g.Expect(bgws.Items).To(HaveLen(3))
			}).Should(Succeed())

			// Remove member 2's DCI port from spec.interfaceRefs.
			removedPort := site.dciLinks[2]
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic), ic)).To(Succeed())
			ic.Spec.InterfaceRefs = ic.Spec.InterfaceRefs[:2]
			Expect(k8sClient.Update(ctx, ic)).To(Succeed())

			Eventually(func(g Gomega) {
				ospfs := &v1alpha1.OSPFList{}
				g.Expect(k8sClient.List(ctx, ospfs, client.InNamespace(metav1.NamespaceDefault), matchIC)).To(Succeed())
				g.Expect(ospfs.Items).To(HaveLen(2))
				rps := &v1alpha1.RoutingPolicyList{}
				g.Expect(k8sClient.List(ctx, rps, client.InNamespace(metav1.NamespaceDefault), matchIC)).To(Succeed())
				g.Expect(rps.Items).To(HaveLen(2))
				pss := &v1alpha1.PrefixSetList{}
				g.Expect(k8sClient.List(ctx, pss, client.InNamespace(metav1.NamespaceDefault), matchIC)).To(Succeed())
				g.Expect(pss.Items).To(HaveLen(2))
				bgws := &nxv1alpha1.BorderGatewayList{}
				g.Expect(k8sClient.List(ctx, bgws, client.InNamespace(metav1.NamespaceDefault), matchIC)).To(Succeed())
				g.Expect(bgws.Items).To(HaveLen(2))
				cur := &v1alpha1.Interface{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(removedPort), cur)).To(Succeed())
				g.Expect(cur.Labels).NotTo(HaveKey(evpnv1alpha1.InterconnectLabel))
				g.Expect(cur.Spec.IPv4).To(BeNil())
			}).Should(Succeed())
		})

		It("uses optimistic locking when claiming a DCI port so concurrent writers conflict", func() {
			port := &v1alpha1.Interface{
				Name:            "dci-race",
				Namespace:       metav1.NamespaceDefault,
				ResourceVersion: "1",
				Spec: v1alpha1.InterfaceSpec{
					DeviceRef:  v1alpha1.LocalObjectReference{Name: "dev-a"},
					Name:       "Ethernet1/1",
					Type:       v1alpha1.InterfaceTypePhysical,
					AdminState: v1alpha1.AdminStateUp,
				},
			}
			ic := &evpnv1alpha1.Interconnect{
				Name:      "ic-race",
				Namespace: metav1.NamespaceDefault,
				Spec: evpnv1alpha1.InterconnectSpec{
					InterfaceRefs: []evpnv1alpha1.InterconnectInterface{
						{Name: port.Name, Address: v1alpha1.MustParsePrefix("192.0.2.0/31")},
					},
				},
			}
			fakeClient := fake.NewClientBuilder().
				WithScheme(k8sManager.GetScheme()).
				WithObjects(port).
				Build()

			// Simulate a concurrent Interconnect updating the port before our patch lands.
			stalePort := port.DeepCopy()
			concurrent := port.DeepCopy()
			concurrent.Labels = map[string]string{evpnv1alpha1.InterconnectLabel: "other-ic"}
			Expect(fakeClient.Update(ctx, concurrent)).To(Succeed())

			rec := &InterconnectReconciler{Client: fakeClient, Scheme: k8sManager.GetScheme()}
			state := newInterconnectState()
			state.dciInterfaces["dev-a"] = []*v1alpha1.Interface{stalePort}
			err := rec.reconcileUnderlay(ctx, ic, state)
			Expect(apierrors.IsConflict(err)).To(BeTrue(), "expected 409 Conflict from optimistic lock, got: %v", err)
		})
	})

	Context("Phase 5: Inter-AZ EVPN peering", func() {
		It("reports an invalid interconnectSelector on OverlayConverged instead of a generic no-peers message", func() {
			site := createInterconnectTestSite("ic-badsel", 65001, 2)
			ic := makeInterconnect("ic-badsel-"+site.fabric.Name[len(site.fabric.Name)-5:], site, "g-badsel")
			ic.Spec.DCI.Overlay.InterconnectSelector = metav1.LabelSelector{
				MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "group", Operator: "Bogus"}},
			}
			Expect(k8sClient.Create(ctx, ic)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ic))).To(Succeed())
			})

			Eventually(func(g Gomega) {
				got := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic), got)).To(Succeed())
				g.Expect(conditions.Get(got, evpnv1alpha1.OverlayConvergedCondition)).To(SatisfyAll(
					HaveField("Reason", v1alpha1.ErrorReason),
					HaveField("Message", ContainSubstring("interconnectSelector")),
				))
			}).Should(Succeed())
		})

		It("provisions peers for FixedGlobalAdministrator and responds to label-only remote changes", func() {
			site1 := createInterconnectTestSite("ic-p5-a", 65001, 2)
			site2 := createInterconnectTestSite("ic-p5-b", 65002, 2)
			// Share the same siteIDPoolRef across both sites.
			site2.sitePool = site1.sitePool

			group := "mesh-" + site1.fabric.Name[len(site1.fabric.Name)-5:]
			ic1 := makeInterconnect("ic-az1-"+site1.fabric.Name[len(site1.fabric.Name)-5:], site1, group)
			ic2 := makeInterconnect("ic-az2-"+site2.fabric.Name[len(site2.fabric.Name)-5:], site2, group)
			Expect(k8sClient.Create(ctx, ic1)).To(Succeed())
			Expect(k8sClient.Create(ctx, ic2)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ic1))).To(Succeed())
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ic2))).To(Succeed())
			})

			// Expect 2x2 = 4 BGPPeers on ic1, no BGPPeerConfig, no FabricLabel.
			Eventually(func(g Gomega) {
				peers := &v1alpha1.BGPPeerList{}
				g.Expect(k8sClient.List(ctx, peers, client.InNamespace(metav1.NamespaceDefault), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic1.Name})).To(Succeed())
				g.Expect(peers.Items).To(HaveLen(4))
				for i := range peers.Items {
					p := &peers.Items[i]
					g.Expect(p.Labels).To(HaveKeyWithValue(evpnv1alpha1.InterconnectPeerLabel, ic2.Name))
					g.Expect(p.Labels).NotTo(HaveKey(evpnv1alpha1.FabricLabel))
					g.Expect(p.Spec.ProviderConfigRef).To(BeNil())
					g.Expect(p.Spec.TTL).To(HaveValue(Equal(int32(5))))
				}
			}).Should(Succeed())

			// Changing only ic2's interconnect-group label prunes ic1's peers via watch.
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic2), ic2)).To(Succeed())
			ic2.Labels[evpnv1alpha1.InterconnectGroupLabel] = "other-group"
			Expect(k8sClient.Update(ctx, ic2)).To(Succeed())

			Eventually(func(g Gomega) {
				peers := &v1alpha1.BGPPeerList{}
				g.Expect(k8sClient.List(ctx, peers, client.InNamespace(metav1.NamespaceDefault), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic1.Name})).To(Succeed())
				g.Expect(peers.Items).To(BeEmpty())
			}).Should(Succeed())
		})

		It("provisions shared BGPPeerConfig for ASNDerived and isolates misconfigured remotes", func() {
			asnDerived := func(spec *evpnv1alpha1.FabricSpec) {
				spec.Overlay.RouteTargetAllocation = evpnv1alpha1.FabricRouteTargetAllocationSpec{
					Strategy: evpnv1alpha1.RouteTargetAllocationStrategyASNDerived,
				}
			}
			site1 := createInterconnectTestSite("ic-asn-a", 65011, 2, asnDerived)
			site2 := createInterconnectTestSite("ic-asn-b", 65012, 2, asnDerived)
			siteBad := createInterconnectTestSite("ic-asn-c", 65011, 2, asnDerived) // clashing ASN with site1
			site2.sitePool = site1.sitePool
			siteBad.sitePool = site1.sitePool

			group := "asn-" + site1.fabric.Name[len(site1.fabric.Name)-5:]
			ic1 := makeInterconnect("ic-asn1-"+site1.fabric.Name[len(site1.fabric.Name)-5:], site1, group)
			ic2 := makeInterconnect("ic-asn2-"+site2.fabric.Name[len(site2.fabric.Name)-5:], site2, group)
			icBad := makeInterconnect("ic-asnb-"+siteBad.fabric.Name[len(siteBad.fabric.Name)-5:], siteBad, group)
			for _, obj := range []*evpnv1alpha1.Interconnect{ic1, ic2, icBad} {
				Expect(k8sClient.Create(ctx, obj)).To(Succeed())
				o := obj
				DeferCleanup(func() {
					Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, o))).To(Succeed())
				})
			}

			// Wait for ic1 to create shared BGPPeerConfig and 4 peers to ic2, while excluding icBad.
			Eventually(func(g Gomega) {
				cfgName := "interconnect-" + hash(ic1) + "-peer"
				cfg := &nxv1alpha1.BGPPeerConfig{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: metav1.NamespaceDefault, Name: cfgName}, cfg)).To(Succeed())
				g.Expect(cfg.Spec.AddressFamilies.L2vpnEvpnRewriteRouteTargetASN()).To(BeTrue())

				peers := &v1alpha1.BGPPeerList{}
				g.Expect(k8sClient.List(ctx, peers, client.InNamespace(metav1.NamespaceDefault), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic1.Name})).To(Succeed())
				g.Expect(peers.Items).To(HaveLen(4))
				for i := range peers.Items {
					g.Expect(peers.Items[i].Labels).To(HaveKeyWithValue(evpnv1alpha1.InterconnectPeerLabel, ic2.Name))
					g.Expect(peers.Items[i].Spec.ProviderConfigRef).NotTo(BeNil())
					g.Expect(peers.Items[i].Spec.ProviderConfigRef.Name).To(Equal(cfgName))
				}

				got := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic1), got)).To(Succeed())
				cond := conditions.Get(got, evpnv1alpha1.OverlayConvergedCondition)
				g.Expect(cond).NotTo(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionFalse))
				g.Expect(cond.Message).To(ContainSubstring(icBad.Name))

				bgws := &nxv1alpha1.BorderGatewayList{}
				g.Expect(k8sClient.List(ctx, bgws, client.InNamespace(metav1.NamespaceDefault), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic1.Name})).To(Succeed())
				g.Expect(bgws.Items).To(HaveLen(2))
				for i := range bgws.Items {
					g.Expect(bgws.Items[i].Spec.BGPPeerRefs).To(HaveLen(2))
				}
			}).Should(Succeed())

			// Temporarily break ic2 (missing DCI interface) -> existing peers are carried over
			// and BorderGateways must keep their BGPPeerRefs instead of stripping fabric-external.
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic2), ic2)).To(Succeed())
			ic2.Spec.InterfaceRefs = append(ic2.Spec.InterfaceRefs, evpnv1alpha1.InterconnectInterface{
				Name:    "nonexistent-dci-port",
				Address: v1alpha1.MustParsePrefix("192.0.2.200/31"),
			})
			Expect(k8sClient.Update(ctx, ic2)).To(Succeed())

			Eventually(func(g Gomega) {
				got := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic1), got)).To(Succeed())
				cond := conditions.Get(got, evpnv1alpha1.OverlayConvergedCondition)
				g.Expect(cond).NotTo(BeNil())
				g.Expect(cond.Message).To(ContainSubstring(ic2.Name))
			}).Should(Succeed())

			Consistently(func(g Gomega) {
				peers := &v1alpha1.BGPPeerList{}
				g.Expect(k8sClient.List(ctx, peers, client.InNamespace(metav1.NamespaceDefault), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic1.Name})).To(Succeed())
				g.Expect(peers.Items).To(HaveLen(4))
				bgws := &nxv1alpha1.BorderGatewayList{}
				g.Expect(k8sClient.List(ctx, bgws, client.InNamespace(metav1.NamespaceDefault), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic1.Name})).To(Succeed())
				g.Expect(bgws.Items).To(HaveLen(2))
				for i := range bgws.Items {
					g.Expect(bgws.Items[i].Spec.BGPPeerRefs).To(HaveLen(2))
				}
			}, "1s", "200ms").Should(Succeed())
		})

		It("deletes stale BGPPeerConfig when route-target strategy is not ASNDerived", func() {
			ic := &evpnv1alpha1.Interconnect{
				Name:      "ic-rt-switch",
				Namespace: metav1.NamespaceDefault,
				UID:       "uid-rt-switch",
			}
			cfg := &nxv1alpha1.BGPPeerConfig{
				Name:            "interconnect-" + hash(ic) + "-peer",
				Namespace:       metav1.NamespaceDefault,
				Labels:          map[string]string{evpnv1alpha1.InterconnectLabel: ic.Name},
				OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(ic, evpnv1alpha1.GroupVersion.WithKind("Interconnect"))},
			}

			fakeClient := fake.NewClientBuilder().
				WithScheme(k8sManager.GetScheme()).
				WithObjects(ic, cfg).
				Build()
			rec := &InterconnectReconciler{Client: fakeClient, Scheme: k8sManager.GetScheme()}
			active := map[string]*v1alpha1.Device{"dev-a": {ObjectMeta: metav1.ObjectMeta{Name: "dev-a"}}}

			// Kept while ASNDerived (keepPeerConfig=true).
			_, err := rec.pruneOwnedResources(ctx, ic, active, nil, true)
			Expect(err).NotTo(HaveOccurred())
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(cfg), &nxv1alpha1.BGPPeerConfig{})).To(Succeed())

			// Deleted once switched away from ASNDerived (keepPeerConfig=false) and unreferenced.
			_, err = rec.pruneOwnedResources(ctx, ic, active, nil, false)
			Expect(err).NotTo(HaveOccurred())
			Expect(apierrors.IsNotFound(fakeClient.Get(ctx, client.ObjectKeyFromObject(cfg), &nxv1alpha1.BGPPeerConfig{}))).To(BeTrue())
		})
	})

	Context("Phase 6: BorderGateway provisioning", func() {
		It("prunes the old bricks of a member Device that is deleted and recreated with the same name", func() {
			site := createInterconnectTestSite("ic-recreate", 65005, 2)
			ic := makeInterconnect("ic-recreate-"+site.fabric.Name[len(site.fabric.Name)-5:], site, "g-recreate")
			Expect(k8sClient.Create(ctx, ic)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ic))).To(Succeed())
			})

			matchIC := client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic.Name}
			bgwNames := func(g Gomega) []string {
				bgws := &nxv1alpha1.BorderGatewayList{}
				g.Expect(k8sClient.List(ctx, bgws, client.InNamespace(metav1.NamespaceDefault), matchIC)).To(Succeed())
				names := make([]string, 0, len(bgws.Items))
				for i := range bgws.Items {
					names = append(names, bgws.Items[i].Name)
				}
				return names
			}
			oldDev := site.devices[0]
			oldBGW := "interconnect-" + hash(ic, oldDev) + "-bgw"
			Eventually(func(g Gomega) {
				g.Expect(bgwNames(g)).To(ConsistOf(oldBGW, "interconnect-"+hash(ic, site.devices[1])+"-bgw"))
			}).Should(Succeed())

			// Delete and recreate the member Device under the same name: it gets a new UID.
			Expect(k8sClient.Delete(ctx, oldDev)).To(Succeed())
			Eventually(func() bool {
				return apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(oldDev), &v1alpha1.Device{}))
			}).Should(BeTrue())
			newDev := &v1alpha1.Device{
				Name:      oldDev.Name,
				Namespace: oldDev.Namespace,
				Labels:    oldDev.Labels,
				Spec:      oldDev.Spec,
			}
			Expect(k8sClient.Create(ctx, newDev)).To(Succeed())
			Expect(newDev.UID).NotTo(Equal(oldDev.UID))

			// The new Device gets new bricks and the old ones are pruned: still one BorderGateway
			// and one Loopback9 per member.
			Eventually(func(g Gomega) {
				g.Expect(bgwNames(g)).To(ConsistOf(
					"interconnect-"+hash(ic, newDev)+"-bgw",
					"interconnect-"+hash(ic, site.devices[1])+"-bgw",
				))
				intfs := &v1alpha1.InterfaceList{}
				g.Expect(k8sClient.List(ctx, intfs, client.InNamespace(metav1.NamespaceDefault), matchIC)).To(Succeed())
				var lo9s []string
				for i := range intfs.Items {
					if metav1.IsControlledBy(&intfs.Items[i], ic) {
						lo9s = append(lo9s, intfs.Items[i].Name)
					}
				}
				g.Expect(lo9s).To(ConsistOf(
					"interconnect-"+hash(ic, newDev)+"-lo9",
					"interconnect-"+hash(ic, site.devices[1])+"-lo9",
				))
			}).Should(Succeed())
		})

		It("provisions BorderGateways and recovers stale peer refs after fabric uplink loss and peer pruning", func() {
			site1 := createInterconnectTestSite("ic-p6-a", 65021, 2)
			site2 := createInterconnectTestSite("ic-p6-b", 65022, 2)
			site2.sitePool = site1.sitePool

			group := "p6-" + site1.fabric.Name[len(site1.fabric.Name)-5:]
			ic1 := makeInterconnect("ic-p6-1-"+site1.fabric.Name[len(site1.fabric.Name)-5:], site1, group)
			ic2 := makeInterconnect("ic-p6-2-"+site2.fabric.Name[len(site2.fabric.Name)-5:], site2, group)
			Expect(k8sClient.Create(ctx, ic1)).To(Succeed())
			Expect(k8sClient.Create(ctx, ic2)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ic1))).To(Succeed())
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ic2))).To(Succeed())
			})

			dev0 := site1.devices[0]
			bgw0Key := client.ObjectKey{Namespace: metav1.NamespaceDefault, Name: "interconnect-" + hash(ic1, dev0) + "-bgw"}

			Eventually(func(g Gomega) {
				bgw := &nxv1alpha1.BorderGateway{}
				g.Expect(k8sClient.Get(ctx, bgw0Key, bgw)).To(Succeed())
				g.Expect(bgw.Labels).To(HaveKeyWithValue(evpnv1alpha1.InterconnectLabel, ic1.Name))
				g.Expect(bgw.Labels).NotTo(HaveKey(evpnv1alpha1.FabricLabel))
				g.Expect(bgw.Spec.SourceInterfaceRef.Name).To(Equal("interconnect-" + hash(ic1, dev0) + "-lo9"))
				g.Expect(bgw.Spec.DelayRestoreTime.Seconds()).To(Equal(float64(300)))
				g.Expect(bgw.Spec.InterconnectInterfaceRefs).To(HaveLen(2))
				g.Expect(bgw.Spec.BGPPeerRefs).To(HaveLen(2))
				g.Expect(bgw.Spec.StormControl).To(HaveLen(3))
			}).Should(Succeed())

			// Remove the last fabric uplink label from dev0 -> BorderGateway update skipped, OverlayConverged=False.
			u0 := &v1alpha1.Interface{}
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(site1.uplinks[0]), u0)).To(Succeed())
			savedRole := u0.Labels["role"]
			delete(u0.Labels, "role")
			Expect(k8sClient.Update(ctx, u0)).To(Succeed())

			Eventually(func(g Gomega) {
				got := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic1), got)).To(Succeed())
				cond := conditions.Get(got, evpnv1alpha1.OverlayConvergedCondition)
				g.Expect(cond).NotTo(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionFalse))
				g.Expect(cond.Message).To(ContainSubstring(dev0.Name))
			}).Should(Succeed())

			// Unselect ic2 while dev0 is skipped -> dev1's peers are pruned after its BorderGateway
			// drops them, while dev0's peers remain alive so dev0's BorderGateway has no dangling refs.
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic2), ic2)).To(Succeed())
			ic2.Labels[evpnv1alpha1.InterconnectGroupLabel] = "detached"
			Expect(k8sClient.Update(ctx, ic2)).To(Succeed())

			Eventually(func(g Gomega) {
				peers := &v1alpha1.BGPPeerList{}
				g.Expect(k8sClient.List(ctx, peers, client.InNamespace(metav1.NamespaceDefault), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic1.Name})).To(Succeed())
				g.Expect(peers.Items).To(HaveLen(2))
				for i := range peers.Items {
					g.Expect(peers.Items[i].Spec.DeviceRef.Name).To(Equal(dev0.Name))
				}
			}).Should(Succeed())

			// Restore fabric uplink label on dev0 -> BorderGateway drops BGPPeerRefs and remaining peers are pruned.
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(site1.uplinks[0]), u0)).To(Succeed())
			u0.Labels = map[string]string{"role": savedRole}
			Expect(k8sClient.Update(ctx, u0)).To(Succeed())

			Eventually(func(g Gomega) {
				bgw := &nxv1alpha1.BorderGateway{}
				g.Expect(k8sClient.Get(ctx, bgw0Key, bgw)).To(Succeed())
				g.Expect(bgw.Spec.BGPPeerRefs).To(BeEmpty())
				peers := &v1alpha1.BGPPeerList{}
				g.Expect(k8sClient.List(ctx, peers, client.InNamespace(metav1.NamespaceDefault), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic1.Name})).To(Succeed())
				g.Expect(peers.Items).To(BeEmpty())
			}).Should(Succeed())
		})
	})

	Context("Phase 7: Convergence status and name identity", func() {
		It("converges only when OSPF neighbors, BGPPeers, and BorderGateways are current and operational", func() {
			site1 := createInterconnectTestSite("ic-p7-a", 65031, 2)
			site2 := createInterconnectTestSite("ic-p7-b", 65032, 2)
			site2.sitePool = site1.sitePool

			group := "p7-" + site1.fabric.Name[len(site1.fabric.Name)-5:]
			ic1 := makeInterconnect("ic-p7-1-"+site1.fabric.Name[len(site1.fabric.Name)-5:], site1, group)
			ic2 := makeInterconnect("ic-p7-2-"+site2.fabric.Name[len(site2.fabric.Name)-5:], site2, group)
			Expect(k8sClient.Create(ctx, ic1)).To(Succeed())
			Expect(k8sClient.Create(ctx, ic2)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ic1))).To(Succeed())
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ic2))).To(Succeed())
			})

			// Wait for all bricks of ic1 to be created.
			Eventually(func(g Gomega) {
				ospfs := &v1alpha1.OSPFList{}
				g.Expect(k8sClient.List(ctx, ospfs, client.InNamespace(metav1.NamespaceDefault), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic1.Name})).To(Succeed())
				g.Expect(ospfs.Items).To(HaveLen(2))
				peers := &v1alpha1.BGPPeerList{}
				g.Expect(k8sClient.List(ctx, peers, client.InNamespace(metav1.NamespaceDefault), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic1.Name})).To(Succeed())
				g.Expect(peers.Items).To(HaveLen(4))
				bgws := &nxv1alpha1.BorderGatewayList{}
				g.Expect(k8sClient.List(ctx, bgws, client.InNamespace(metav1.NamespaceDefault), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic1.Name})).To(Succeed())
				g.Expect(bgws.Items).To(HaveLen(2))
			}).Should(Succeed())

			// Mark OSPF Full with STALE ObservedGeneration -> must NOT converge.
			ospfs := &v1alpha1.OSPFList{}
			Expect(k8sClient.List(ctx, ospfs, client.InNamespace(metav1.NamespaceDefault), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic1.Name})).To(Succeed())
			for i := range ospfs.Items {
				o := &ospfs.Items[i]
				o.Status.ObservedGeneration = o.Generation - 1
				conditions.Set(o, metav1.Condition{Type: v1alpha1.ConfiguredCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ConfiguredReason})
				o.Status.Neighbors = []v1alpha1.OSPFNeighbor{{
					RouterID:       "192.0.2.254",
					Address:        "192.0.2.1",
					InterfaceRef:   v1alpha1.LocalObjectReference{Name: o.Spec.InterfaceRefs[0].Name},
					AdjacencyState: v1alpha1.OSPFNeighborStateFull,
				}}
				Expect(k8sClient.Status().Update(ctx, o)).To(Succeed())
			}
			Consistently(func(g Gomega) {
				got := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic1), got)).To(Succeed())
				g.Expect(conditions.Get(got, evpnv1alpha1.UnderlayConvergedCondition)).To(HaveField("Status", metav1.ConditionFalse))
			}, "1s", "200ms").Should(Succeed())

			// Update OSPF ObservedGeneration to current, BGPPeers to Established, BorderGateways to Ready.
			Expect(k8sClient.List(ctx, ospfs, client.InNamespace(metav1.NamespaceDefault), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic1.Name})).To(Succeed())
			for i := range ospfs.Items {
				o := &ospfs.Items[i]
				o.Status.ObservedGeneration = o.Generation
				Expect(k8sClient.Status().Update(ctx, o)).To(Succeed())
			}
			peers := &v1alpha1.BGPPeerList{}
			Expect(k8sClient.List(ctx, peers, client.InNamespace(metav1.NamespaceDefault), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic1.Name})).To(Succeed())
			for i := range peers.Items {
				p := &peers.Items[i]
				p.Status.ObservedGeneration = p.Generation
				p.Status.SessionState = v1alpha1.BGPPeerSessionStateEstablished
				conditions.Set(p, metav1.Condition{Type: v1alpha1.ConfiguredCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ConfiguredReason})
				Expect(k8sClient.Status().Update(ctx, p)).To(Succeed())
			}
			bgws := &nxv1alpha1.BorderGatewayList{}
			Expect(k8sClient.List(ctx, bgws, client.InNamespace(metav1.NamespaceDefault), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic1.Name})).To(Succeed())
			for i := range bgws.Items {
				b := &bgws.Items[i]
				conditions.Set(b, metav1.Condition{Type: v1alpha1.ConfiguredCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ConfiguredReason})
				conditions.Set(b, metav1.Condition{Type: v1alpha1.ReadyCondition, Status: metav1.ConditionTrue, Reason: v1alpha1.ReadyReason})
				Expect(k8sClient.Status().Update(ctx, b)).To(Succeed())
			}

			// Expect UnderlayConverged=True, OverlayConverged=True (with VNI pool warning note), Ready=True.
			Eventually(func(g Gomega) {
				got := &evpnv1alpha1.Interconnect{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ic1), got)).To(Succeed())
				g.Expect(conditions.Get(got, evpnv1alpha1.UnderlayConvergedCondition)).To(HaveField("Status", metav1.ConditionTrue))
				g.Expect(conditions.Get(got, evpnv1alpha1.OverlayConvergedCondition)).To(SatisfyAll(
					HaveField("Status", metav1.ConditionTrue),
					HaveField("Message", ContainSubstring("warning:")),
				))
				g.Expect(conditions.IsReady(got)).To(BeTrue())
			}).Should(Succeed())

			// Idempotency: a second reconcile with unchanged state must perform zero writes.
			wc := &writeCountingClient{Client: k8sManager.GetClient()}
			rec := &InterconnectReconciler{Client: wc, Scheme: k8sManager.GetScheme()}
			_, err := rec.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(ic1)})
			Expect(err).NotTo(HaveOccurred())
			Expect(wc.writes).To(BeEmpty(), "expected zero writes on idempotent reconcile, got: %v", wc.writes)
		})

		It("produces distinct, <= 52-char hashed brick names for ambiguous tuples", func() {
			ic := &evpnv1alpha1.Interconnect{UID: "uid-ic"}
			d1 := &v1alpha1.Device{UID: "uid-a-b"}
			d2 := &v1alpha1.Device{UID: "uid-c"}
			d3 := &v1alpha1.Device{UID: "uid-a"}
			d4 := &v1alpha1.Device{UID: "uid-b-c"}

			p1 := "interconnect-" + hash(ic, d1, d2) + "-peer"
			p2 := "interconnect-" + hash(ic, d3, d4) + "-peer"
			Expect(p1).NotTo(Equal(p2))
			Expect(len(p1)).To(BeNumerically("<=", 52))
			Expect(len("interconnect-" + hash(ic, d1) + "-direct")).To(BeNumerically("<=", 52))
		})
	})
})

type writeCountingClient struct {
	client.Client
	writes []string
}

func (c *writeCountingClient) Create(ctx context.Context, obj client.Object, opts ...client.CreateOption) error {
	c.writes = append(c.writes, fmt.Sprintf("Create %T/%s", obj, obj.GetName()))
	return c.Client.Create(ctx, obj, opts...)
}

func (c *writeCountingClient) Update(ctx context.Context, obj client.Object, opts ...client.UpdateOption) error {
	c.writes = append(c.writes, fmt.Sprintf("Update %T/%s", obj, obj.GetName()))
	return c.Client.Update(ctx, obj, opts...)
}

func (c *writeCountingClient) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
	c.writes = append(c.writes, fmt.Sprintf("Patch %T/%s", obj, obj.GetName()))
	return c.Client.Patch(ctx, obj, patch, opts...)
}

func (c *writeCountingClient) Delete(ctx context.Context, obj client.Object, opts ...client.DeleteOption) error {
	c.writes = append(c.writes, fmt.Sprintf("Delete %T/%s", obj, obj.GetName()))
	return c.Client.Delete(ctx, obj, opts...)
}

func (c *writeCountingClient) Status() client.SubResourceWriter {
	return &writeCountingStatusWriter{SubResourceWriter: c.Client.Status(), parent: c}
}

type writeCountingStatusWriter struct {
	client.SubResourceWriter
	parent *writeCountingClient
}

func (w *writeCountingStatusWriter) Update(ctx context.Context, obj client.Object, opts ...client.SubResourceUpdateOption) error {
	w.parent.writes = append(w.parent.writes, fmt.Sprintf("Status.Update %T/%s", obj, obj.GetName()))
	return w.SubResourceWriter.Update(ctx, obj, opts...)
}

func (w *writeCountingStatusWriter) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.SubResourcePatchOption) error {
	w.parent.writes = append(w.parent.writes, fmt.Sprintf("Status.Patch %T/%s", obj, obj.GetName()))
	return w.SubResourceWriter.Patch(ctx, obj, patch, opts...)
}
