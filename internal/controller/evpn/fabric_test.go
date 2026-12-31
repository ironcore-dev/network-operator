// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package evpn

import (
	"errors"
	"fmt"
	"testing"

	. "github.com/onsi/gomega"
	gomegatypes "github.com/onsi/gomega/types"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	evpnv1alpha1 "github.com/ironcore-dev/network-operator/api/evpn/v1alpha1"
	overlayv1alpha1 "github.com/ironcore-dev/network-operator/api/overlay/v1alpha1"
	poolv1alpha1 "github.com/ironcore-dev/network-operator/api/pool/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/conditions"
)

func TestFabricSelection(t *testing.T) {
	newFixtures := func() (map[string]*v1alpha1.Device, []evpnv1alpha1.Fabric) {
		devices := map[string]*v1alpha1.Device{
			"leaf1": {Name: "leaf1", Labels: map[string]string{"fabric": "fabric1"}},
			"leaf2": {Name: "leaf2", Labels: map[string]string{"fabric": "fabric1"}},
		}
		fabrics := []evpnv1alpha1.Fabric{
			{Name: "fabric1", Spec: evpnv1alpha1.FabricSpec{DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"fabric": "fabric1"}}}},
			{Name: "fabric2", Spec: evpnv1alpha1.FabricSpec{DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"fabric": "fabric2"}}}},
		}
		return devices, fabrics
	}

	t.Run("selects the common Fabric without requiring iBGP configuration", func(t *testing.T) {
		g := NewWithT(t)
		devices, fabrics := newFixtures()
		result, err := selectFabrics(devices, fabrics)
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(result).To(HaveLen(2))
		g.Expect(result["leaf1"]).To(BeIdenticalTo(&fabrics[0]))
		g.Expect(result["leaf2"]).To(BeIdenticalTo(&fabrics[0]))
	})
	t.Run("rejects empty device sets", func(t *testing.T) {
		g := NewWithT(t)
		_, fabrics := newFixtures()
		result, err := selectFabrics(nil, fabrics)
		g.Expect(err).To(MatchError(ContainSubstring("no devices")))
		g.Expect(result).To(BeNil())
	})
	t.Run("reports unmatched Devices", func(t *testing.T) {
		g := NewWithT(t)
		devices, _ := newFixtures()
		result, err := selectFabrics(devices, nil)
		g.Expect(err).To(MatchError(ContainSubstring(`device "leaf1" does not match any fabric`)))
		g.Expect(err).To(MatchError(ContainSubstring(`device "leaf2" does not match any fabric`)))
		g.Expect(result).To(BeNil())
	})
	t.Run("reports overlapping Fabric selectors", func(t *testing.T) {
		g := NewWithT(t)
		devices, fabrics := newFixtures()
		fabrics[1].Spec.DeviceSelector = fabrics[0].Spec.DeviceSelector
		result, err := selectFabrics(devices, fabrics)
		g.Expect(err).To(MatchError(ContainSubstring("matches 2 fabrics")))
		g.Expect(err).To(MatchError(ContainSubstring("want exactly one")))
		g.Expect(result).To(BeNil())
	})
	t.Run("selects one Fabric per Device", func(t *testing.T) {
		g := NewWithT(t)
		devices, fabrics := newFixtures()
		devices["leaf2"].Labels["fabric"] = "fabric2"
		result, err := selectFabrics(devices, fabrics)
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(result["leaf1"]).To(BeIdenticalTo(&fabrics[0]))
		g.Expect(result["leaf2"]).To(BeIdenticalTo(&fabrics[1]))
	})
	t.Run("reports invalid selectors with the Fabric name", func(t *testing.T) {
		g := NewWithT(t)
		devices, fabrics := newFixtures()
		fabrics[1].Spec.DeviceSelector.MatchExpressions = []metav1.LabelSelectorRequirement{{Key: "fabric", Operator: "invalid"}}
		result, err := selectFabrics(devices, fabrics)
		g.Expect(err).To(MatchError(ContainSubstring(`parse device selector for fabric: "fabric2"`)))
		g.Expect(result).To(BeNil())
	})
}

func TestResolveFabric(t *testing.T) {
	tests := []struct {
		name      string
		namespace string
		ibgps     []*evpnv1alpha1.FabricIBGPSpec
		reason    string
	}{
		{name: "common Fabric", namespace: metav1.NamespaceDefault, ibgps: []*evpnv1alpha1.FabricIBGPSpec{{}}},
		{name: "one Fabric per Device", namespace: metav1.NamespaceDefault, ibgps: []*evpnv1alpha1.FabricIBGPSpec{{}, {}}},
		{name: "missing iBGP", namespace: metav1.NamespaceDefault, ibgps: []*evpnv1alpha1.FabricIBGPSpec{nil}, reason: evpnv1alpha1.UnsupportedASNumberReason},
		{name: "missing iBGP in second Fabric", namespace: metav1.NamespaceDefault, ibgps: []*evpnv1alpha1.FabricIBGPSpec{{}, nil}, reason: evpnv1alpha1.UnsupportedASNumberReason},
		{name: "different namespace", namespace: "other", ibgps: []*evpnv1alpha1.FabricIBGPSpec{{}}, reason: evpnv1alpha1.FabricResolutionFailedReason},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)
			objects := make([]client.Object, len(tt.ibgps))
			devices := make(map[string]*v1alpha1.Device, len(tt.ibgps))
			for i, ibgp := range tt.ibgps {
				name := fmt.Sprintf("fabric%d", i+1)
				objects[i] = &evpnv1alpha1.Fabric{
					Name: name, Namespace: tt.namespace,
					Spec: evpnv1alpha1.FabricSpec{
						DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"fabric": name}},
						Overlay:        evpnv1alpha1.FabricOverlaySpec{IBGP: ibgp},
					},
				}
				leaf := fmt.Sprintf("leaf%d", i+1)
				devices[leaf] = &v1alpha1.Device{Name: leaf, Labels: map[string]string{"fabric": name}}
			}
			c := newFabricTestClient(t, objects...)
			for _, owner := range []interface {
				metav1.Object
				conditions.Setter
			}{
				&overlayv1alpha1.RoutingDomain{Name: "rd", Namespace: metav1.NamespaceDefault},
				&overlayv1alpha1.NetworkAttachment{Name: "attachment", Namespace: metav1.NamespaceDefault},
			} {
				current, err := resolveFabrics(t.Context(), c, owner, v1alpha1.ReadyCondition, owner.GetNamespace(), devices)
				if tt.reason == "" {
					g.Expect(err).NotTo(HaveOccurred())
					g.Expect(current).To(HaveLen(len(devices)))
					for i := range objects {
						g.Expect(current[fmt.Sprintf("leaf%d", i+1)].Name).To(Equal(objects[i].GetName()))
					}
				} else {
					g.Expect(errors.Is(err, reconcile.TerminalError(nil))).To(BeTrue())
					g.Expect(current).To(BeNil())
					condition := conditions.Get(owner, v1alpha1.ReadyCondition)
					g.Expect(condition).NotTo(BeNil())
					g.Expect(condition.Status).To(Equal(metav1.ConditionFalse))
					g.Expect(condition.Reason).To(Equal(tt.reason))
				}
			}
		})
	}
}

func TestUniqueFabrics(t *testing.T) {
	g := NewWithT(t)
	fabric1 := &evpnv1alpha1.Fabric{Name: "fabric1"}
	fabric2 := &evpnv1alpha1.Fabric{Name: "fabric2"}
	got := uniqueFabrics(map[string]*evpnv1alpha1.Fabric{"leaf1": fabric2, "leaf2": fabric1, "leaf3": fabric2})
	g.Expect(got).To(HaveExactElements(BeIdenticalTo(fabric1), BeIdenticalTo(fabric2)))
}

func TestCheckVNIPool(t *testing.T) {
	pool := v1alpha1.TypedLocalObjectReference{APIVersion: poolv1alpha1.GroupVersion.String(), Kind: "IndexPool", Name: "pool"}
	otherPool := pool
	otherPool.Name = "other-pool"
	fabric := func(name string, pool v1alpha1.TypedLocalObjectReference) *evpnv1alpha1.Fabric {
		return &evpnv1alpha1.Fabric{Name: name, Spec: evpnv1alpha1.FabricSpec{VNIPool: pool}}
	}
	tests := []struct {
		name    string
		fabrics []*evpnv1alpha1.Fabric
		claim   *poolv1alpha1.Claim
		message string
	}{
		{name: "same pool without claim", fabrics: []*evpnv1alpha1.Fabric{fabric("a", pool), fabric("b", pool)}},
		{name: "different pools", fabrics: []*evpnv1alpha1.Fabric{fabric("a", pool), fabric("b", otherPool)}, message: `Fabrics reference different VNI pools: "a" ("pool"), "b" ("other-pool")`},
		{name: "same pool differs from claim", fabrics: []*evpnv1alpha1.Fabric{fabric("a", pool), fabric("b", pool)}, claim: &poolv1alpha1.Claim{Name: "vni-x", Spec: poolv1alpha1.ClaimSpec{PoolRef: otherPool}}, message: `Fabrics reference VNI pool "pool", want "other-pool" of Claim "vni-x"`},
		{name: "claim without pool", fabrics: []*evpnv1alpha1.Fabric{fabric("a", pool)}, claim: &poolv1alpha1.Claim{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)
			owner := &overlayv1alpha1.RoutingDomain{}
			err := checkVNIPool(owner, v1alpha1.ReadyCondition, tt.fabrics, tt.claim)
			if tt.message == "" {
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(conditions.Get(owner, v1alpha1.ReadyCondition)).To(BeNil())
				return
			}
			g.Expect(errors.Is(err, reconcile.TerminalError(nil))).To(BeTrue())
			g.Expect(conditions.Get(owner, v1alpha1.ReadyCondition)).To(SatisfyAll(
				HaveField("Status", metav1.ConditionFalse), HaveField("Reason", evpnv1alpha1.FabricConflictReason), HaveField("Message", tt.message),
			))
		})
	}
}

func TestNetworkAttachmentResolveVNIClaim(t *testing.T) {
	tests := []struct {
		name      string
		missing   bool
		otherPool bool
		mutate    func(*poolv1alpha1.Claim)
		reason    string
	}{
		{name: "allocated"},
		{name: "missing", missing: true, reason: v1alpha1.WaitingForDependenciesReason},
		{name: "missing with Fabrics on different pools", missing: true, otherPool: true, reason: evpnv1alpha1.FabricConflictReason},
		{name: "unallocated", mutate: func(claim *poolv1alpha1.Claim) { claim.Status.Conditions = nil }, reason: v1alpha1.WaitingForDependenciesReason},
		{name: "other pool", mutate: func(claim *poolv1alpha1.Claim) { claim.Spec.PoolRef.Name = "other-pool" }, reason: evpnv1alpha1.FabricConflictReason},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)
			c := newFabricTestClient(t)
			pool := v1alpha1.TypedLocalObjectReference{APIVersion: poolv1alpha1.GroupVersion.String(), Kind: "IndexPool", Name: "pool"}
			fabric := &evpnv1alpha1.Fabric{Name: "fabric", Namespace: metav1.NamespaceDefault, UID: "fabric", Spec: evpnv1alpha1.FabricSpec{VNIPool: pool}}
			network := &overlayv1alpha1.Network{Name: "network", Namespace: fabric.Namespace, UID: "network"}
			na := &overlayv1alpha1.NetworkAttachment{Name: "attachment", Namespace: fabric.Namespace}
			claim := &poolv1alpha1.Claim{Name: "vni-" + hash(network), Namespace: fabric.Namespace, Spec: poolv1alpha1.ClaimSpec{PoolRef: pool}}
			claim.Status.Value = "10000"
			claim.Status.Conditions = []metav1.Condition{{Type: poolv1alpha1.AllocatedCondition, Status: metav1.ConditionTrue}}
			g.Expect(controllerutil.SetOwnerReference(fabric, claim, c.Scheme())).To(Succeed())
			if tt.mutate != nil {
				tt.mutate(claim)
			}
			if !tt.missing {
				g.Expect(c.Create(t.Context(), claim)).To(Succeed())
			}
			original := claim.DeepCopy()
			fabrics := []*evpnv1alpha1.Fabric{fabric}
			if tt.otherPool {
				other := &evpnv1alpha1.Fabric{Name: "other", Namespace: fabric.Namespace, UID: "other", Spec: evpnv1alpha1.FabricSpec{VNIPool: pool}}
				other.Spec.VNIPool.Name = "other-pool"
				fabrics = append(fabrics, other)
			}
			r := &NetworkAttachmentReconciler{Client: c, Scheme: c.Scheme()}
			current, err := r.resolveVNIClaim(t.Context(), na, network, fabrics)
			if tt.reason == "" {
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(current).To(Equal(original))
			} else {
				g.Expect(errors.Is(err, reconcile.TerminalError(nil))).To(BeTrue())
				g.Expect(current).To(BeNil())
				g.Expect(conditions.Get(na, v1alpha1.ReadyCondition)).To(HaveField("Reason", tt.reason))
			}
			stored := &poolv1alpha1.Claim{}
			err = c.Get(t.Context(), client.ObjectKeyFromObject(claim), stored)
			if tt.missing {
				g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
			} else {
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(stored).To(Equal(original))
			}
		})
	}
}

func TestResolveVNIClaim(t *testing.T) {
	pool := v1alpha1.TypedLocalObjectReference{APIVersion: poolv1alpha1.GroupVersion.String(), Kind: "IndexPool", Name: "pool"}
	newFabric := func(name string) *evpnv1alpha1.Fabric {
		return &evpnv1alpha1.Fabric{Name: name, Namespace: metav1.NamespaceDefault, UID: types.UID(name), Spec: evpnv1alpha1.FabricSpec{VNIPool: pool}}
	}
	plainOwner := func(uid types.UID) gomegatypes.GomegaMatcher {
		return SatisfyAll(HaveField("UID", uid), HaveField("Controller", Or(BeNil(), HaveValue(BeFalse()))))
	}
	fabricA, fabricB := newFabric("fabric-a"), newFabric("fabric-b")

	t.Run("owned by all Fabrics", func(t *testing.T) {
		g := NewWithT(t)
		c := newFabricTestClient(t)
		rd := &overlayv1alpha1.RoutingDomain{Name: "rd", Namespace: metav1.NamespaceDefault, UID: "rd"}
		key := client.ObjectKey{Namespace: rd.Namespace, Name: "vni-" + hash(rd)}
		labels := map[string]string{evpnv1alpha1.RoutingDomainLabel: rd.Name}
		_, err := resolveVNIClaim(t.Context(), c, rd, v1alpha1.ReadyCondition, []*evpnv1alpha1.Fabric{fabricA, fabricB}, &poolv1alpha1.Claim{Name: key.Name, Namespace: key.Namespace}, labels)
		g.Expect(err).NotTo(HaveOccurred())
		stored := &poolv1alpha1.Claim{}
		g.Expect(c.Get(t.Context(), key, stored)).To(Succeed())
		g.Expect(stored.Labels).NotTo(HaveKey(evpnv1alpha1.FabricLabel))
		g.Expect(stored.Spec.PoolRef).To(Equal(pool))
		g.Expect(stored.OwnerReferences).To(HaveExactElements(plainOwner(rd.UID), plainOwner(fabricA.UID), plainOwner(fabricB.UID)))

		_, err = resolveVNIClaim(t.Context(), c, rd, v1alpha1.ReadyCondition, []*evpnv1alpha1.Fabric{fabricB}, &poolv1alpha1.Claim{Name: key.Name, Namespace: key.Namespace}, labels)
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(c.Get(t.Context(), key, stored)).To(Succeed())
		g.Expect(stored.OwnerReferences).To(HaveExactElements(plainOwner(rd.UID), plainOwner(fabricB.UID)))
	})

	t.Run("migrates controller ownerRef", func(t *testing.T) {
		g := NewWithT(t)
		c := newFabricTestClient(t)
		network := &overlayv1alpha1.Network{Name: "network", Namespace: metav1.NamespaceDefault, UID: "network"}
		claim := &poolv1alpha1.Claim{
			Name: "vni-" + hash(network), Namespace: network.Namespace,
			Labels: map[string]string{evpnv1alpha1.NetworkLabel: network.Name, evpnv1alpha1.FabricLabel: fabricA.Name},
			Spec:   poolv1alpha1.ClaimSpec{PoolRef: pool},
		}
		claim.Status.Value = "10000"
		claim.Status.Conditions = []metav1.Condition{{Type: poolv1alpha1.AllocatedCondition, Status: metav1.ConditionTrue}}
		g.Expect(controllerutil.SetControllerReference(fabricA, claim, c.Scheme())).To(Succeed())
		g.Expect(c.Create(t.Context(), claim)).To(Succeed())
		current, err := resolveVNIClaim(t.Context(), c, network, v1alpha1.ReadyCondition, []*evpnv1alpha1.Fabric{fabricA}, &poolv1alpha1.Claim{Name: claim.Name, Namespace: claim.Namespace}, map[string]string{
			evpnv1alpha1.NetworkLabel: network.Name,
		})
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(current).NotTo(BeNil())
		stored := &poolv1alpha1.Claim{}
		g.Expect(c.Get(t.Context(), client.ObjectKeyFromObject(claim), stored)).To(Succeed())
		g.Expect(stored.OwnerReferences).To(HaveExactElements(plainOwner(fabricA.UID)))
		g.Expect(stored.Labels).NotTo(HaveKey(evpnv1alpha1.FabricLabel))
		g.Expect(stored.Status.Value).To(Equal("10000"))
	})

	t.Run("Fabric with other pool", func(t *testing.T) {
		g := NewWithT(t)
		c := newFabricTestClient(t)
		network := &overlayv1alpha1.Network{Name: "network", Namespace: metav1.NamespaceDefault, UID: "network"}
		claim := &poolv1alpha1.Claim{
			Name: "vni-" + hash(network), Namespace: network.Namespace,
			Labels: map[string]string{evpnv1alpha1.NetworkLabel: network.Name},
			Spec:   poolv1alpha1.ClaimSpec{PoolRef: pool},
		}
		g.Expect(controllerutil.SetOwnerReference(fabricA, claim, c.Scheme())).To(Succeed())
		g.Expect(c.Create(t.Context(), claim)).To(Succeed())
		before := &poolv1alpha1.Claim{}
		g.Expect(c.Get(t.Context(), client.ObjectKeyFromObject(claim), before)).To(Succeed())
		other := newFabric("other")
		other.Spec.VNIPool.Name = "other-pool"
		current, err := resolveVNIClaim(t.Context(), c, network, v1alpha1.ReadyCondition, []*evpnv1alpha1.Fabric{other}, &poolv1alpha1.Claim{Name: claim.Name, Namespace: claim.Namespace}, map[string]string{
			evpnv1alpha1.NetworkLabel: network.Name,
		})
		g.Expect(errors.Is(err, reconcile.TerminalError(nil))).To(BeTrue())
		g.Expect(current).To(BeNil())
		g.Expect(conditions.Get(network, v1alpha1.ReadyCondition)).To(HaveField("Reason", evpnv1alpha1.FabricConflictReason))
		stored := &poolv1alpha1.Claim{}
		g.Expect(c.Get(t.Context(), client.ObjectKeyFromObject(claim), stored)).To(Succeed())
		g.Expect(stored).To(Equal(before))
	})

	t.Run("Fabrics with different pools and no Claim", func(t *testing.T) {
		g := NewWithT(t)
		c := newFabricTestClient(t)
		network := &overlayv1alpha1.Network{Name: "network", Namespace: metav1.NamespaceDefault, UID: "network"}
		key := client.ObjectKey{Namespace: network.Namespace, Name: "vni-" + hash(network)}
		other := newFabric("other")
		other.Spec.VNIPool.Name = "other-pool"
		current, err := resolveVNIClaim(t.Context(), c, network, v1alpha1.ReadyCondition, []*evpnv1alpha1.Fabric{fabricA, other}, &poolv1alpha1.Claim{Name: key.Name, Namespace: key.Namespace}, map[string]string{
			evpnv1alpha1.NetworkLabel: network.Name,
		})
		g.Expect(errors.Is(err, reconcile.TerminalError(nil))).To(BeTrue())
		g.Expect(current).To(BeNil())
		g.Expect(conditions.Get(network, v1alpha1.ReadyCondition)).To(HaveField("Reason", evpnv1alpha1.FabricConflictReason))
		g.Expect(apierrors.IsNotFound(c.Get(t.Context(), key, &poolv1alpha1.Claim{}))).To(BeTrue())
	})
}

func TestCollectFabrics(t *testing.T) {
	g := NewWithT(t)
	a := &evpnv1alpha1.Fabric{Name: "a", Namespace: metav1.NamespaceDefault}
	b := &evpnv1alpha1.Fabric{Name: "b", Namespace: metav1.NamespaceDefault}
	c := newFabricTestClient(t, b, a)
	ref := func(name string) v1alpha1.TypedLocalObjectReference {
		return v1alpha1.TypedLocalObjectReference{APIVersion: evpnv1alpha1.GroupVersion.String(), Kind: "Fabric", Name: name}
	}
	got, err := collectFabrics(t.Context(), c, metav1.NamespaceDefault, []v1alpha1.TypedLocalObjectReference{ref("a"), ref("b"), ref("a"), ref("missing")})
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(got).To(HaveExactElements(HaveField("Name", "a"), HaveField("Name", "b")))
}

func TestReconcileVNIClaim(t *testing.T) {
	g := NewWithT(t)
	c := newFabricTestClient(t)
	r := &RoutingDomainReconciler{Client: c, Scheme: c.Scheme()}
	rd := &overlayv1alpha1.RoutingDomain{Name: "rd", Namespace: metav1.NamespaceDefault, UID: "rd"}
	fabric := &evpnv1alpha1.Fabric{
		Name: "fabric", Namespace: rd.Namespace, UID: "fabric",
		Spec: evpnv1alpha1.FabricSpec{VNIPool: v1alpha1.TypedLocalObjectReference{APIVersion: poolv1alpha1.GroupVersion.String(), Kind: "IndexPool", Name: "pool"}},
	}
	current, err := r.reconcileVNIClaim(t.Context(), rd, []*evpnv1alpha1.Fabric{fabric})
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(current).To(BeNil())
	g.Expect(conditions.Get(rd, evpnv1alpha1.EncapsulationAllocatedCondition)).To(HaveField("Reason", v1alpha1.WaitingForDependenciesReason))
	claim := &poolv1alpha1.Claim{}
	key := client.ObjectKey{Namespace: rd.Namespace, Name: "vni-" + hash(rd)}
	g.Expect(c.Get(t.Context(), key, claim)).To(Succeed())
	g.Expect(claim.Spec.PoolRef).To(Equal(fabric.Spec.VNIPool))
	g.Expect(claim.Labels).To(HaveKeyWithValue(evpnv1alpha1.RoutingDomainLabel, rd.Name))
	g.Expect(claim.Labels).NotTo(HaveKey(evpnv1alpha1.FabricLabel))
	g.Expect(metav1.GetControllerOf(claim)).To(BeNil())
	g.Expect(claim.OwnerReferences).To(ConsistOf(HaveField("UID", rd.UID), HaveField("UID", fabric.UID)))
	claim.Status.Value = "10000"
	claim.Status.Conditions = []metav1.Condition{{Type: poolv1alpha1.AllocatedCondition, Status: metav1.ConditionTrue}}
	g.Expect(c.Status().Update(t.Context(), claim)).To(Succeed())
	for range 2 {
		current, err = r.reconcileVNIClaim(t.Context(), rd, []*evpnv1alpha1.Fabric{fabric})
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(current).To(Equal(claim))
	}
	other := fabric.DeepCopy()
	other.Name, other.UID = "other-fabric", "other-fabric"
	current, err = r.reconcileVNIClaim(t.Context(), rd, []*evpnv1alpha1.Fabric{other})
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(current).NotTo(BeNil())
	g.Expect(current.Status.Value).To(Equal("10000"))
	g.Expect(current.OwnerReferences).To(ConsistOf(HaveField("UID", rd.UID), HaveField("UID", other.UID)))
	claim = current
	stored := &poolv1alpha1.Claim{}
	g.Expect(c.Get(t.Context(), key, stored)).To(Succeed())
	g.Expect(stored).To(Equal(claim))
	invalidFabric := fabric.DeepCopy()
	invalidFabric.Namespace = "other"
	current, err = resolveVNIClaim(t.Context(), c, rd, v1alpha1.ReadyCondition, []*evpnv1alpha1.Fabric{invalidFabric}, &poolv1alpha1.Claim{Name: key.Name, Namespace: key.Namespace}, map[string]string{
		evpnv1alpha1.RoutingDomainLabel: rd.Name,
	})
	g.Expect(err).To(MatchError(ContainSubstring("cross-namespace")))
	g.Expect(current).To(BeNil())
	g.Expect(c.Get(t.Context(), key, stored)).To(Succeed())
	g.Expect(stored).To(Equal(claim))
	network := &overlayv1alpha1.Network{Name: "network", Namespace: fabric.Namespace, UID: "network"}
	networkClaim := &poolv1alpha1.Claim{Name: "vni-" + hash(network), Namespace: network.Namespace}
	current, err = resolveVNIClaim(t.Context(), c, network, v1alpha1.ReadyCondition, []*evpnv1alpha1.Fabric{fabric}, networkClaim, map[string]string{
		evpnv1alpha1.NetworkLabel: network.Name,
	})
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(current).To(BeNil())
	g.Expect(c.Get(t.Context(), client.ObjectKeyFromObject(networkClaim), stored)).To(Succeed())
	g.Expect(stored.Labels).To(HaveKeyWithValue(evpnv1alpha1.NetworkLabel, network.Name))
	g.Expect(stored.Spec.PoolRef).To(Equal(fabric.Spec.VNIPool))
	g.Expect(stored.OwnerReferences).To(HaveExactElements(SatisfyAll(HaveField("UID", fabric.UID), HaveField("Controller", BeNil()))))
}

func TestCheckAnycastGatewayMAC(t *testing.T) {
	fabricWithMAC := func(name, mac string) *evpnv1alpha1.Fabric {
		f := &evpnv1alpha1.Fabric{Name: name}
		if mac != "" {
			f.Spec.VTEP.AnycastGateway = &evpnv1alpha1.FabricAnycastGatewaySpec{VirtualMAC: mac}
		}
		return f
	}

	tests := []struct {
		name    string
		fabrics []*evpnv1alpha1.Fabric
		wantErr string
	}{
		{
			name:    "both unset",
			fabrics: []*evpnv1alpha1.Fabric{fabricWithMAC("az1", ""), fabricWithMAC("az2", "")},
		},
		{
			name:    "equal case-insensitively",
			fabrics: []*evpnv1alpha1.Fabric{fabricWithMAC("az1", "f0:0c:c1:5c:00:00"), fabricWithMAC("az2", "F0:0C:C1:5C:00:00")},
		},
		{
			name:    "different MACs",
			fabrics: []*evpnv1alpha1.Fabric{fabricWithMAC("az1", "f0:0c:c1:5c:00:00"), fabricWithMAC("az2", "f0:0c:c1:5c:00:01")},
			wantErr: `"az1" ("f0:0c:c1:5c:00:00"), "az2" ("f0:0c:c1:5c:00:01")`,
		},
		{
			name:    "set vs unset",
			fabrics: []*evpnv1alpha1.Fabric{fabricWithMAC("az1", "f0:0c:c1:5c:00:00"), fabricWithMAC("az2", "")},
			wantErr: `"az1" ("f0:0c:c1:5c:00:00"), "az2" (unset)`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			net := &overlayv1alpha1.Network{Name: "net"}
			err := checkAnycastGatewayMAC(net, v1alpha1.ReadyCondition, tc.fabrics)
			if tc.wantErr == "" {
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(conditions.Get(net, v1alpha1.ReadyCondition)).To(BeNil())
				return
			}
			g.Expect(err).To(HaveOccurred())
			g.Expect(errors.Is(err, reconcile.TerminalError(nil))).To(BeTrue())
			g.Expect(err.Error()).To(ContainSubstring(tc.wantErr))
			g.Expect(conditions.Get(net, v1alpha1.ReadyCondition)).To(SatisfyAll(
				HaveField("Status", metav1.ConditionFalse),
				HaveField("Reason", evpnv1alpha1.FabricConflictReason),
			))
		})
	}
}

func newFabricTestClient(t *testing.T, objects ...client.Object) client.Client {
	t.Helper()
	g := NewWithT(t)
	scheme := runtime.NewScheme()
	g.Expect(v1alpha1.AddToScheme(scheme)).To(Succeed())
	g.Expect(evpnv1alpha1.AddToScheme(scheme)).To(Succeed())
	g.Expect(overlayv1alpha1.AddToScheme(scheme)).To(Succeed())
	g.Expect(poolv1alpha1.AddToScheme(scheme)).To(Succeed())
	return fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&poolv1alpha1.Claim{}).WithObjects(objects...).Build()
}
