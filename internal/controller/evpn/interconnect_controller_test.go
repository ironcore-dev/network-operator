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

func createInterconnectTestSite(ns, prefix string, asn int, memberCount int, mutateFabric ...func(*evpnv1alpha1.FabricSpec)) *interconnectTestSite {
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
			site := createInterconnectTestSite(metav1.NamespaceDefault, "ic-cel", 65001, 2)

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
			site := createInterconnectTestSite(metav1.NamespaceDefault, "ic-lock", 65001, 2)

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
			site := createInterconnectTestSite(metav1.NamespaceDefault, "ic-prereq", 65001, 2)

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
			site := createInterconnectTestSite(metav1.NamespaceDefault, "ic-dcivrf", 65001, 2)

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
			site := createInterconnectTestSite(metav1.NamespaceDefault, "ic-bgplbl", 65001, 2)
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
				ObjectMeta: metav1.ObjectMeta{
					Name:      "extra-bgp-" + site.fabric.Name[len(site.fabric.Name)-5:],
					Namespace: metav1.NamespaceDefault,
				},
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
			site := createInterconnectTestSite(metav1.NamespaceDefault, "ic-sitepool", 65001, 2)
			icName := "ic-sitepool-" + site.fabric.Name[len(site.fabric.Name)-5:]

			preClaim := &poolv1alpha1.Claim{
				ObjectMeta: metav1.ObjectMeta{
					Name:      site.fabric.Name + "-site-id",
					Namespace: metav1.NamespaceDefault,
					Labels: map[string]string{
						evpnv1alpha1.InterconnectLabel: icName,
						evpnv1alpha1.FabricLabel:       site.fabric.Name,
					},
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
			site := createInterconnectTestSite(metav1.NamespaceDefault, "ic-adoptsite", 65001, 2)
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
})
