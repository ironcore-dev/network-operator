// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package evpn

import (
	"context"
	"errors"
	"testing"

	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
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
		fabric, err := selectFabric(devices, fabrics)
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(fabric).To(BeIdenticalTo(&fabrics[0]))
	})
	t.Run("rejects empty device sets", func(t *testing.T) {
		g := NewWithT(t)
		_, fabrics := newFixtures()
		fabric, err := selectFabric(nil, fabrics)
		g.Expect(err).To(MatchError(ContainSubstring("no devices")))
		g.Expect(fabric).To(BeNil())
	})
	t.Run("reports unmatched Devices", func(t *testing.T) {
		g := NewWithT(t)
		devices, _ := newFixtures()
		fabric, err := selectFabric(devices, nil)
		g.Expect(err).To(MatchError(ContainSubstring(`device "leaf1" does not match any fabric`)))
		g.Expect(err).To(MatchError(ContainSubstring(`device "leaf2" does not match any fabric`)))
		g.Expect(fabric).To(BeNil())
	})
	t.Run("reports overlapping Fabric selectors", func(t *testing.T) {
		g := NewWithT(t)
		devices, fabrics := newFixtures()
		fabrics[1].Spec.DeviceSelector = fabrics[0].Spec.DeviceSelector
		fabric, err := selectFabric(devices, fabrics)
		g.Expect(err).To(MatchError(ContainSubstring("matches 2 fabrics")))
		g.Expect(err).To(MatchError(ContainSubstring("want exactly one")))
		g.Expect(fabric).To(BeNil())
	})
	t.Run("rejects Devices in different Fabrics", func(t *testing.T) {
		g := NewWithT(t)
		devices, fabrics := newFixtures()
		devices["leaf2"].Labels["fabric"] = "fabric2"
		fabric, err := selectFabric(devices, fabrics)
		g.Expect(err).To(MatchError(ContainSubstring(`device "leaf2" resolves to fabric "fabric2", want "fabric1"`)))
		g.Expect(fabric).To(BeNil())
	})
	t.Run("reports invalid selectors with the Fabric name", func(t *testing.T) {
		g := NewWithT(t)
		devices, fabrics := newFixtures()
		fabrics[1].Spec.DeviceSelector.MatchExpressions = []metav1.LabelSelectorRequirement{{Key: "fabric", Operator: "invalid"}}
		fabric, err := selectFabric(devices, fabrics)
		g.Expect(err).To(MatchError(ContainSubstring(`parse device selector for fabric: "fabric2"`)))
		g.Expect(fabric).To(BeNil())
	})
}

func TestResolveFabric(t *testing.T) {
	tests := []struct {
		name      string
		namespace string
		ibgp      *evpnv1alpha1.FabricIBGPSpec
		reason    string
	}{
		{name: "common Fabric", namespace: metav1.NamespaceDefault, ibgp: &evpnv1alpha1.FabricIBGPSpec{}},
		{name: "missing iBGP", namespace: metav1.NamespaceDefault, reason: evpnv1alpha1.UnsupportedASNumberReason},
		{name: "different namespace", namespace: "other", ibgp: &evpnv1alpha1.FabricIBGPSpec{}, reason: evpnv1alpha1.FabricResolutionFailedReason},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)
			fabric := &evpnv1alpha1.Fabric{
				Name: "fabric", Namespace: tt.namespace,
				Spec: evpnv1alpha1.FabricSpec{
					DeviceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"fabric": "fabric"}},
					Overlay:        evpnv1alpha1.FabricOverlaySpec{IBGP: tt.ibgp},
				},
			}
			c := newFabricTestClient(t, fabric)
			devices := map[string]*v1alpha1.Device{"leaf": {Name: "leaf", Labels: map[string]string{"fabric": "fabric"}}}
			for _, owner := range []interface {
				metav1.Object
				conditions.Setter
			}{
				&overlayv1alpha1.RoutingDomain{Name: "rd", Namespace: metav1.NamespaceDefault},
				&overlayv1alpha1.NetworkAttachment{Name: "attachment", Namespace: metav1.NamespaceDefault},
			} {
				current, err := resolveFabric(t.Context(), c, owner, v1alpha1.ReadyCondition, owner.GetNamespace(), devices)
				if tt.reason == "" {
					g.Expect(err).NotTo(HaveOccurred())
					g.Expect(current.Name).To(Equal(fabric.Name))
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

func TestResolveVNIClaim(t *testing.T) {
	tests := []struct {
		name    string
		missing bool
		mutate  func(*poolv1alpha1.Claim)
		reason  string
	}{
		{name: "allocated"},
		{name: "missing", missing: true, reason: v1alpha1.WaitingForDependenciesReason},
		{name: "unallocated", mutate: func(claim *poolv1alpha1.Claim) { claim.Status.Conditions = nil }, reason: v1alpha1.WaitingForDependenciesReason},
		{name: "unowned", mutate: func(claim *poolv1alpha1.Claim) { claim.OwnerReferences = nil }, reason: evpnv1alpha1.StretchedNetworkNotSupportedReason},
		{name: "other Fabric", mutate: func(claim *poolv1alpha1.Claim) { claim.OwnerReferences[0].UID = "other-fabric" }, reason: evpnv1alpha1.StretchedNetworkNotSupportedReason},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)
			c := newFabricTestClient(t)
			fabric := &evpnv1alpha1.Fabric{Name: "fabric", Namespace: metav1.NamespaceDefault, UID: "fabric"}
			network := &overlayv1alpha1.Network{Name: "network", Namespace: fabric.Namespace, UID: "network"}
			na := &overlayv1alpha1.NetworkAttachment{Name: "attachment", Namespace: fabric.Namespace}
			claim := &poolv1alpha1.Claim{Name: "vni-" + hash(network), Namespace: fabric.Namespace}
			claim.Status.Value = "10000"
			claim.Status.Conditions = []metav1.Condition{{Type: poolv1alpha1.AllocatedCondition, Status: metav1.ConditionTrue}}
			g.Expect(controllerutil.SetControllerReference(fabric, claim, c.Scheme())).To(Succeed())
			if tt.mutate != nil {
				tt.mutate(claim)
			}
			if !tt.missing {
				g.Expect(c.Create(t.Context(), claim)).To(Succeed())
			}
			original := claim.DeepCopy()
			r := &NetworkAttachmentReconciler{Client: c, Scheme: c.Scheme()}
			current, err := r.resolveVNIClaim(t.Context(), na, network, fabric)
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

func TestReconcileVNIClaim(t *testing.T) {
	g := NewWithT(t)
	c := newFabricTestClient(t)
	r := &RoutingDomainReconciler{Client: c, Scheme: c.Scheme()}
	rd := &overlayv1alpha1.RoutingDomain{Name: "rd", Namespace: metav1.NamespaceDefault, UID: "rd"}
	fabric := &evpnv1alpha1.Fabric{
		Name: "fabric", Namespace: rd.Namespace, UID: "fabric",
		Spec: evpnv1alpha1.FabricSpec{VNIPool: v1alpha1.TypedLocalObjectReference{APIVersion: poolv1alpha1.GroupVersion.String(), Kind: "IndexPool", Name: "pool"}},
	}
	current, err := r.reconcileVNIClaim(t.Context(), rd, fabric)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(current).To(BeNil())
	g.Expect(conditions.Get(rd, evpnv1alpha1.TransitAllocatedCondition)).To(HaveField("Reason", v1alpha1.WaitingForDependenciesReason))
	claim := &poolv1alpha1.Claim{}
	key := client.ObjectKey{Namespace: rd.Namespace, Name: "vni-" + hash(rd)}
	g.Expect(c.Get(t.Context(), key, claim)).To(Succeed())
	g.Expect(claim.Spec.PoolRef).To(Equal(fabric.Spec.VNIPool))
	g.Expect(claim.Labels).To(HaveKeyWithValue(evpnv1alpha1.RoutingDomainLabel, rd.Name))
	g.Expect(claim.Labels).To(HaveKeyWithValue(evpnv1alpha1.FabricLabel, fabric.Name))
	g.Expect(metav1.IsControlledBy(claim, fabric)).To(BeTrue())
	g.Expect(claim.OwnerReferences).To(ContainElement(HaveField("UID", rd.UID)))
	claim.Status.Value = "10000"
	claim.Status.Conditions = []metav1.Condition{{Type: poolv1alpha1.AllocatedCondition, Status: metav1.ConditionTrue}}
	g.Expect(c.Status().Update(t.Context(), claim)).To(Succeed())
	for range 2 {
		current, err = r.reconcileVNIClaim(t.Context(), rd, fabric)
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(current).To(Equal(claim))
	}
	other := fabric.DeepCopy()
	other.Name, other.UID = "other-fabric", "other-fabric"
	current, err = r.reconcileVNIClaim(t.Context(), rd, other)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(current).To(BeNil())
	g.Expect(conditions.Get(rd, evpnv1alpha1.TransitAllocatedCondition)).To(HaveField("Reason", evpnv1alpha1.StretchedNetworkNotSupportedReason))
	stored := &poolv1alpha1.Claim{}
	g.Expect(c.Get(t.Context(), key, stored)).To(Succeed())
	g.Expect(stored).To(Equal(claim))
	invalidFabric := fabric.DeepCopy()
	invalidFabric.Namespace = "other"
	current, err = resolveVNIClaim(t.Context(), c, rd, v1alpha1.ReadyCondition, invalidFabric, &poolv1alpha1.Claim{Name: key.Name, Namespace: key.Namespace}, map[string]string{
		evpnv1alpha1.RoutingDomainLabel: rd.Name,
	})
	g.Expect(err).To(MatchError(ContainSubstring("cross-namespace")))
	g.Expect(current).To(BeNil())
	g.Expect(c.Get(t.Context(), key, stored)).To(Succeed())
	g.Expect(stored).To(Equal(claim))
	network := &overlayv1alpha1.Network{Name: "network", Namespace: fabric.Namespace, UID: "network"}
	networkClaim := &poolv1alpha1.Claim{Name: "vni-" + hash(network), Namespace: network.Namespace}
	current, err = resolveVNIClaim(t.Context(), c, network, v1alpha1.ReadyCondition, fabric, networkClaim, map[string]string{
		evpnv1alpha1.NetworkLabel: network.Name,
	})
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(current).To(BeNil())
	g.Expect(c.Get(t.Context(), client.ObjectKeyFromObject(networkClaim), stored)).To(Succeed())
	g.Expect(stored.Labels).To(HaveKeyWithValue(evpnv1alpha1.NetworkLabel, network.Name))
	g.Expect(stored.Spec.PoolRef).To(Equal(fabric.Spec.VNIPool))
	g.Expect(stored.OwnerReferences).To(HaveLen(1))
	g.Expect(metav1.IsControlledBy(stored, fabric)).To(BeTrue())
}

func TestReconcileKeepsStatusOnTransientTransitError(t *testing.T) {
	g := NewWithT(t)
	rd := &overlayv1alpha1.RoutingDomain{Name: "rd", Namespace: metav1.NamespaceDefault, UID: "rd"}
	objects := []client.Object{
		&v1alpha1.Device{Name: "leaf", Namespace: rd.Namespace},
		&v1alpha1.Interface{Name: "eth1", Namespace: rd.Namespace, Labels: map[string]string{"attach": "rd"}, Spec: v1alpha1.InterfaceSpec{DeviceRef: v1alpha1.LocalObjectReference{Name: "leaf"}}},
		&overlayv1alpha1.Network{Name: "net", Namespace: rd.Namespace, Spec: overlayv1alpha1.NetworkSpec{RoutingDomainRef: &v1alpha1.LocalObjectReference{Name: rd.Name}}},
		&overlayv1alpha1.NetworkAttachment{Name: "na", Namespace: rd.Namespace, Spec: overlayv1alpha1.NetworkAttachmentSpec{
			NetworkRef:        v1alpha1.LocalObjectReference{Name: "net"},
			InterfaceSelector: metav1.LabelSelector{MatchLabels: map[string]string{"attach": "rd"}},
		}},
	}
	scheme := newFabricTestClient(t).Scheme()
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).
		WithIndex(&overlayv1alpha1.Network{}, networkRoutingDomainRefIndexKey, func(obj client.Object) []string {
			return []string{obj.(*overlayv1alpha1.Network).Spec.RoutingDomainRef.Name}
		}).
		WithIndex(&overlayv1alpha1.NetworkAttachment{}, networkAttachmentNetworkRefKey, func(obj client.Object) []string {
			return []string{obj.(*overlayv1alpha1.NetworkAttachment).Spec.NetworkRef.Name}
		}).
		WithInterceptorFuncs(interceptor.Funcs{List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			if _, ok := list.(*evpnv1alpha1.FabricList); ok {
				return apierrors.NewServiceUnavailable("unavailable")
			}
			return c.List(ctx, list, opts...)
		}}).Build()
	r := &RoutingDomainReconciler{Client: c, Scheme: scheme}

	rd.Status.Transit = &overlayv1alpha1.RoutingDomainTransit{Encapsulations: []overlayv1alpha1.TransitEncapsulation{{Type: overlayv1alpha1.TransitEncapsulationTypeVXLAN, ID: 50000}}}
	rd.Status.DeviceCount = 1
	conditions.Set(rd, metav1.Condition{Type: evpnv1alpha1.TransitAllocatedCondition, Status: metav1.ConditionTrue, Reason: poolv1alpha1.AllocatedReason})
	conditions.Set(rd, metav1.Condition{Type: evpnv1alpha1.RealizedCondition, Status: metav1.ConditionTrue, Reason: evpnv1alpha1.RealizedReason})
	want := rd.Status.DeepCopy()
	want.NetworkCount = 1

	err := r.reconcile(t.Context(), rd)
	g.Expect(apierrors.IsServiceUnavailable(err)).To(BeTrue())
	g.Expect(rd.Status).To(Equal(*want))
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
