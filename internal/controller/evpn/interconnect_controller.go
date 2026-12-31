// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package evpn

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	kerrors "k8s.io/apimachinery/pkg/util/errors"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	nxv1alpha1 "github.com/ironcore-dev/network-operator/api/cisco/nx/v1alpha1"
	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	evpnv1alpha1 "github.com/ironcore-dev/network-operator/api/evpn/v1alpha1"
	poolv1alpha1 "github.com/ironcore-dev/network-operator/api/pool/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/conditions"
	"github.com/ironcore-dev/network-operator/internal/provider"
)

const (
	interconnectMinMembers = 2
	interconnectMaxMembers = 6
	siteClaimSuffix        = "-site-id"
	vipClaimSuffix         = "-anycast-vip"
	maxMultisiteID         = int64(281474976710655)
	loopbackMultisiteVIP   = 9
	dciOSPFInstance        = "DCI"
	dciOSPFArea            = "0.0.0.0"
	dciPrefixSetName       = "dci-lo"
	dciRoutingPolicyName   = "dci-lo-direct"
	defaultOverlayBGPTTL   = int32(5)
	bgwDelayRestoreTime    = 300 * time.Second
)

// InterconnectReconciler reconciles an Interconnect object.
type InterconnectReconciler struct {
	client.Client
	Scheme *runtime.Scheme

	// WatchFilterValue is the label value used to filter events prior to reconciliation.
	// Filtered managers are unsupported for Interconnect in v1.
	WatchFilterValue string

	// Recorder is used to record events for the controller.
	Recorder events.EventRecorder
}

// +kubebuilder:rbac:groups=evpn.wireapi.dev,resources=interconnects,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=evpn.wireapi.dev,resources=interconnects/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=evpn.wireapi.dev,resources=interconnects/finalizers,verbs=update
// +kubebuilder:rbac:groups=evpn.wireapi.dev,resources=fabrics,verbs=get;list;watch
// +kubebuilder:rbac:groups=wireapi.dev,resources=devices,verbs=get;list;watch
// +kubebuilder:rbac:groups=wireapi.dev,resources=interfaces,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=wireapi.dev,resources=bgp,verbs=get;list;watch
// +kubebuilder:rbac:groups=wireapi.dev,resources=bgppeers,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=wireapi.dev,resources=prefixsets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=wireapi.dev,resources=routingpolicies,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=wireapi.dev,resources=ospf,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=pool.wireapi.dev,resources=claims,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=nx.cisco.wireapi.dev,resources=vpcdomains,verbs=get;list;watch
// +kubebuilder:rbac:groups=nx.cisco.wireapi.dev,resources=bgppeerconfigs,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=nx.cisco.wireapi.dev,resources=bordergateways,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

type interconnectState struct {
	fabric         *evpnv1alpha1.Fabric
	site           *poolv1alpha1.Claim
	devices        map[string]*v1alpha1.Device
	dciInterfaces  map[string][]*v1alpha1.Interface
	fabInterfaces  map[string][]*v1alpha1.Interface
	lo0            map[string]*v1alpha1.Interface
	bgps           map[string]*v1alpha1.BGP
	siteID         int64
	anycastVIP     v1alpha1.IPPrefix
	loopbacks      map[string]*v1alpha1.Interface
	ospfs          map[string]*v1alpha1.OSPF
	overlayPeers   map[string][]*v1alpha1.BGPPeer
	stalePeers     sets.Set[string]
	borderGateways map[string]*nxv1alpha1.BorderGateway
	overlayPending bool
	vniWarnings    []string
	conditionsSet  sets.Set[string]
}

func newInterconnectState() *interconnectState {
	return &interconnectState{
		devices:        make(map[string]*v1alpha1.Device),
		dciInterfaces:  make(map[string][]*v1alpha1.Interface),
		fabInterfaces:  make(map[string][]*v1alpha1.Interface),
		lo0:            make(map[string]*v1alpha1.Interface),
		bgps:           make(map[string]*v1alpha1.BGP),
		loopbacks:      make(map[string]*v1alpha1.Interface),
		ospfs:          make(map[string]*v1alpha1.OSPF),
		overlayPeers:   make(map[string][]*v1alpha1.BGPPeer),
		stalePeers:     sets.New[string](),
		borderGateways: make(map[string]*nxv1alpha1.BorderGateway),
		conditionsSet:  sets.New[string](),
	}
}

func (s *interconnectState) setCondition(ic *evpnv1alpha1.Interconnect, cond metav1.Condition) {
	conditions.Set(ic, cond)
	s.conditionsSet.Insert(cond.Type)
}

func (s *interconnectState) setBothConditions(ic *evpnv1alpha1.Interconnect, reason, message string) {
	s.setCondition(ic, metav1.Condition{
		Type:    evpnv1alpha1.UnderlayConvergedCondition,
		Status:  metav1.ConditionFalse,
		Reason:  reason,
		Message: message,
	})
	s.setCondition(ic, metav1.Condition{
		Type:    evpnv1alpha1.OverlayConvergedCondition,
		Status:  metav1.ConditionFalse,
		Reason:  reason,
		Message: message,
	})
}

// Reconcile reconciles an Interconnect resource.
func (r *InterconnectReconciler) Reconcile(ctx context.Context, req ctrl.Request) (_ ctrl.Result, reterr error) {
	log := ctrl.LoggerFrom(ctx)
	log.V(3).Info("Reconciling Interconnect")

	ic := &evpnv1alpha1.Interconnect{}
	if err := r.Get(ctx, req.NamespacedName, ic); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	if !ic.DeletionTimestamp.IsZero() {
		if controllerutil.ContainsFinalizer(ic, evpnv1alpha1.FinalizerName) {
			done, err := r.finalize(ctx, ic)
			if err != nil {
				log.Error(err, "Failed to finalize Interconnect")
				return ctrl.Result{}, err
			}
			if !done {
				return ctrl.Result{}, nil
			}
			controllerutil.RemoveFinalizer(ic, evpnv1alpha1.FinalizerName)
			if err := r.Update(ctx, ic); err != nil {
				log.Error(err, "Failed to remove finalizer from Interconnect")
				return ctrl.Result{}, err
			}
		}
		return ctrl.Result{}, nil
	}

	if !controllerutil.ContainsFinalizer(ic, evpnv1alpha1.FinalizerName) {
		controllerutil.AddFinalizer(ic, evpnv1alpha1.FinalizerName)
		if err := r.Update(ctx, ic); err != nil {
			log.Error(err, "Failed to add finalizer to Interconnect")
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, nil
	}

	if conditions.InitializeConditions(ic, v1alpha1.ReadyCondition, evpnv1alpha1.UnderlayConvergedCondition, evpnv1alpha1.OverlayConvergedCondition) {
		if err := r.Status().Update(ctx, ic); err != nil {
			log.Error(err, "Failed to initialize Interconnect conditions")
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, nil
	}

	orig := ic.DeepCopy()
	defer func() {
		if reterr != nil && !errors.Is(reterr, reconcile.TerminalError(nil)) {
			return
		}
		if !equality.Semantic.DeepEqual(orig.Status, ic.Status) {
			if err := r.Status().Patch(ctx, ic, client.MergeFrom(orig)); err != nil {
				log.Error(err, "Failed to update Interconnect status")
				reterr = kerrors.NewAggregate([]error{reterr, err})
			}
		}
	}()

	if err := r.reconcile(ctx, ic); err != nil {
		log.Error(err, "Failed to reconcile Interconnect")
		return ctrl.Result{}, err
	}

	return ctrl.Result{}, nil
}

func (r *InterconnectReconciler) reconcile(ctx context.Context, ic *evpnv1alpha1.Interconnect) (reterr error) {
	state := newInterconnectState()
	phase1Done := false
	defer func() {
		// Transient Kubernetes client errors preserve last observed conditions.
		if reterr != nil && !errors.Is(reterr, reconcile.TerminalError(nil)) {
			return
		}
		if phase1Done {
			r.computeConditions(ic, state)
		}
		conditions.RecomputeReady(ic)
	}()

	ready, err := r.reconcileMembers(ctx, ic, state)
	if err != nil || !ready {
		return err
	}
	phase1Done = true

	if err := r.reconcileSiteID(ic, state); err != nil {
		return err
	}

	if err := r.reconcileLoopbacks(ctx, ic, state); err != nil {
		return err
	}

	if err := r.reconcileUnderlay(ctx, ic, state); err != nil {
		return err
	}

	if err := r.reconcileOverlay(ctx, ic, state); err != nil {
		return err
	}

	if err := r.reconcileBorderGateway(ctx, ic, state); err != nil {
		return err
	}

	if _, err := r.pruneOwnedResources(ctx, ic, state.devices, state.stalePeers, state.fabric.Spec.Overlay.RouteTargetAllocation.Strategy == evpnv1alpha1.RouteTargetAllocationStrategyASNDerived); err != nil {
		return err
	}

	return nil
}

func (r *InterconnectReconciler) reconcileSiteID(ic *evpnv1alpha1.Interconnect, state *interconnectState) error {
	alloc := conditions.Get(state.site, poolv1alpha1.AllocatedCondition)
	if alloc == nil || alloc.Status != metav1.ConditionTrue || state.site.Status.Value == "" {
		ic.Status.SiteID = nil
		state.setCondition(ic, metav1.Condition{
			Type:    evpnv1alpha1.OverlayConvergedCondition,
			Status:  metav1.ConditionFalse,
			Reason:  v1alpha1.WaitingForDependenciesReason,
			Message: fmt.Sprintf("Waiting for site ID Claim %q to be allocated", state.site.Name),
		})
		return nil
	}

	id, err := strconv.ParseInt(state.site.Status.Value, 10, 64)
	if err != nil || id < 1 || id > maxMultisiteID {
		msg := fmt.Sprintf("Site ID Claim %q allocated invalid value %q (must be 1..%d)", state.site.Name, state.site.Status.Value, maxMultisiteID)
		state.setCondition(ic, metav1.Condition{
			Type:    evpnv1alpha1.OverlayConvergedCondition,
			Status:  metav1.ConditionFalse,
			Reason:  v1alpha1.ErrorReason,
			Message: msg,
		})
		return reconcile.TerminalError(errors.New(msg))
	}

	state.siteID = id
	ic.Status.SiteID = new(id)
	return nil
}

func (r *InterconnectReconciler) reconcileLoopbacks(ctx context.Context, ic *evpnv1alpha1.Interconnect, state *interconnectState) error {
	wantVIPPoolRef := v1alpha1.TypedLocalObjectReference{
		APIVersion: poolv1alpha1.GroupVersion.String(),
		Kind:       "IPAddressPool",
		Name:       ic.Spec.AnycastAddressPoolRef.Name,
	}
	vipClaimName := ic.Name + vipClaimSuffix
	vipClaim := &poolv1alpha1.Claim{}
	err := r.Get(ctx, client.ObjectKey{Namespace: ic.Namespace, Name: vipClaimName}, vipClaim)
	if apierrors.IsNotFound(err) {
		vipClaim = &poolv1alpha1.Claim{
			Name:      vipClaimName,
			Namespace: ic.Namespace,
			Labels:    map[string]string{evpnv1alpha1.InterconnectLabel: ic.Name},
			Spec: poolv1alpha1.ClaimSpec{
				PoolRef: wantVIPPoolRef,
			},
		}
		if err := r.Create(ctx, vipClaim); err != nil {
			if !apierrors.IsAlreadyExists(err) {
				return fmt.Errorf("create anycast VIP claim %q: %w", vipClaimName, err)
			}
			if err := r.Get(ctx, client.ObjectKey{Namespace: ic.Namespace, Name: vipClaimName}, vipClaim); err != nil {
				return fmt.Errorf("get existing anycast VIP claim %q: %w", vipClaimName, err)
			}
		}
	} else if err != nil {
		return fmt.Errorf("get anycast VIP claim %q: %w", vipClaimName, err)
	}

	if vipClaim.Spec.PoolRef != wantVIPPoolRef {
		state.setCondition(ic, metav1.Condition{
			Type:    evpnv1alpha1.UnderlayConvergedCondition,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.ResourceConflictReason,
			Message: fmt.Sprintf("Anycast VIP Claim %q references pool %q, want %q", vipClaim.Name, vipClaim.Spec.PoolRef.Name, wantVIPPoolRef.Name),
		})
		return nil
	}
	if holder := vipClaim.Labels[evpnv1alpha1.InterconnectLabel]; holder != "" && holder != ic.Name {
		state.setCondition(ic, metav1.Condition{
			Type:    evpnv1alpha1.UnderlayConvergedCondition,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.ResourceConflictReason,
			Message: fmt.Sprintf("Anycast VIP Claim %q is held by Interconnect %q", vipClaim.Name, holder),
		})
		return nil
	} else if holder == "" && vipClaim.DeletionTimestamp.IsZero() {
		orig := vipClaim.DeepCopy()
		if vipClaim.Labels == nil {
			vipClaim.Labels = make(map[string]string)
		}
		vipClaim.Labels[evpnv1alpha1.InterconnectLabel] = ic.Name
		if err := r.Patch(ctx, vipClaim, client.MergeFromWithOptions(orig, client.MergeFromWithOptimisticLock{})); err != nil {
			return fmt.Errorf("label pre-provisioned anycast VIP claim %q: %w", vipClaim.Name, err)
		}
	}

	alloc := conditions.Get(vipClaim, poolv1alpha1.AllocatedCondition)
	if alloc == nil || alloc.Status != metav1.ConditionTrue || vipClaim.Status.Value == "" || !vipClaim.DeletionTimestamp.IsZero() {
		state.setCondition(ic, metav1.Condition{
			Type:    evpnv1alpha1.UnderlayConvergedCondition,
			Status:  metav1.ConditionFalse,
			Reason:  v1alpha1.WaitingForDependenciesReason,
			Message: fmt.Sprintf("Waiting for anycast VIP Claim %q to be allocated", vipClaim.Name),
		})
		return nil
	}

	prefix, err := netip.ParsePrefix(vipClaim.Status.Value + "/32")
	if err != nil || !prefix.Addr().Is4() {
		msg := fmt.Sprintf("Anycast VIP Claim %q allocated invalid IPv4 address %q", vipClaim.Name, vipClaim.Status.Value)
		state.setCondition(ic, metav1.Condition{
			Type:    evpnv1alpha1.UnderlayConvergedCondition,
			Status:  metav1.ConditionFalse,
			Reason:  v1alpha1.ErrorReason,
			Message: msg,
		})
		return reconcile.TerminalError(errors.New(msg))
	}
	state.anycastVIP = v1alpha1.IPPrefix{Prefix: prefix}

	for _, devName := range slices.Sorted(maps.Keys(state.devices)) {
		dev := state.devices[devName]
		prov, err := provider.LoadProvider[provider.InterfaceProvider](dev.Spec.Provider)
		if err != nil {
			return fmt.Errorf("load interface provider %q for device %q: %w", dev.Spec.Provider, dev.Name, err)
		}
		lo9DevName, err := prov.LoopbackInterfaceName(loopbackMultisiteVIP)
		if err != nil {
			return fmt.Errorf("resolve Loopback%d name for device %q: %w", loopbackMultisiteVIP, dev.Name, err)
		}

		lo9Name := "interconnect-" + hash(ic, dev) + "-lo9"
		lo9 := &v1alpha1.Interface{Name: lo9Name, Namespace: ic.Namespace}
		if _, err := controllerutil.CreateOrPatch(ctx, r.Client, lo9, func() error {
			if lo9.Labels == nil {
				lo9.Labels = make(map[string]string)
			}
			lo9.Labels[evpnv1alpha1.InterconnectLabel] = ic.Name
			lo9.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: dev.Name}
			lo9.Spec.Name = lo9DevName
			lo9.Spec.Type = v1alpha1.InterfaceTypeLoopback
			lo9.Spec.AdminState = v1alpha1.AdminStateUp
			lo9.Spec.Description = "Multisite border gateway anycast VIP"
			lo9.Spec.IPv4 = &v1alpha1.InterfaceIPv4{Addresses: []v1alpha1.IPPrefix{state.anycastVIP}}
			return controllerutil.SetControllerReference(ic, lo9, r.Scheme)
		}); err != nil {
			return fmt.Errorf("reconcile Loopback9 %q for device %q: %w", lo9Name, dev.Name, err)
		}
		state.loopbacks[devName] = lo9
	}
	return nil
}

func (r *InterconnectReconciler) reconcileUnderlay(ctx context.Context, ic *evpnv1alpha1.Interconnect, state *interconnectState) error {
	// Index DCI interfaces by name for atomic port addressing.
	dciByName := make(map[string]*v1alpha1.Interface, len(ic.Spec.InterfaceRefs))
	for _, list := range state.dciInterfaces {
		for _, intf := range list {
			dciByName[intf.Name] = intf
		}
	}

	// Patch DCI port IPv4 address, optional MTU, and interconnect label atomically.
	for i := range ic.Spec.InterfaceRefs {
		ref := &ic.Spec.InterfaceRefs[i]
		intf := dciByName[ref.Name]
		if intf == nil {
			continue
		}
		orig := intf.DeepCopy()
		changed := false
		if intf.Labels[evpnv1alpha1.InterconnectLabel] != ic.Name {
			if intf.Labels == nil {
				intf.Labels = make(map[string]string)
			}
			intf.Labels[evpnv1alpha1.InterconnectLabel] = ic.Name
			changed = true
		}
		wantAddrs := []v1alpha1.IPPrefix{ref.Address}
		if intf.Spec.IPv4 == nil || !slices.Equal(intf.Spec.IPv4.Addresses, wantAddrs) {
			if intf.Spec.IPv4 == nil {
				intf.Spec.IPv4 = &v1alpha1.InterfaceIPv4{}
			}
			intf.Spec.IPv4.Addresses = wantAddrs
			changed = true
		}
		if ref.MTU != nil && intf.Spec.MTU != *ref.MTU {
			intf.Spec.MTU = *ref.MTU
			changed = true
		}
		if changed {
			if err := r.Patch(ctx, intf, client.MergeFromWithOptions(orig, client.MergeFromWithOptimisticLock{})); err != nil {
				return fmt.Errorf("patch DCI interface %q: %w", intf.Name, err)
			}
		}
	}

	for _, devName := range slices.Sorted(maps.Keys(state.devices)) {
		dev := state.devices[devName]
		lo0 := state.lo0[devName]
		lo9 := state.loopbacks[devName]
		if lo0 == nil || !lo0.HasIPv4() || lo9 == nil || !lo9.HasIPv4() {
			continue
		}
		lo1Name := fmt.Sprintf("%s-%s-lo%d", state.fabric.Name, devName, LoopbackVTEP)
		lo1 := &v1alpha1.Interface{}
		if err := r.Get(ctx, client.ObjectKey{Namespace: ic.Namespace, Name: lo1Name}, lo1); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return fmt.Errorf("get Fabric lo1 %q: %w", lo1Name, err)
		}
		if !lo1.HasIPv4() {
			continue
		}

		prefix := "interconnect-" + hash(ic, dev)
		psName := prefix + "-lo"
		rpName := prefix + "-direct"
		ospfName := prefix + "-ospf"

		ps := &v1alpha1.PrefixSet{Name: psName, Namespace: ic.Namespace}
		if _, err := controllerutil.CreateOrPatch(ctx, r.Client, ps, func() error {
			if ps.Labels == nil {
				ps.Labels = make(map[string]string)
			}
			ps.Labels[evpnv1alpha1.InterconnectLabel] = ic.Name
			ps.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: dev.Name}
			ps.Spec.Name = dciPrefixSetName
			ps.Spec.Entries = []v1alpha1.PrefixEntry{
				{Sequence: 10, Prefix: lo0.Spec.IPv4.Addresses[0]},
				{Sequence: 20, Prefix: lo1.Spec.IPv4.Addresses[0]},
				{Sequence: 30, Prefix: lo9.Spec.IPv4.Addresses[0]},
			}
			return controllerutil.SetControllerReference(ic, ps, r.Scheme)
		}); err != nil {
			return fmt.Errorf("reconcile PrefixSet %q: %w", psName, err)
		}

		rp := &v1alpha1.RoutingPolicy{Name: rpName, Namespace: ic.Namespace}
		if _, err := controllerutil.CreateOrPatch(ctx, r.Client, rp, func() error {
			if rp.Labels == nil {
				rp.Labels = make(map[string]string)
			}
			rp.Labels[evpnv1alpha1.InterconnectLabel] = ic.Name
			rp.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: dev.Name}
			rp.Spec.Name = dciRoutingPolicyName
			rp.Spec.Statements = []v1alpha1.PolicyStatement{{
				Sequence: 10,
				Conditions: &v1alpha1.PolicyConditions{
					MatchPrefixSet: &v1alpha1.PrefixSetMatchCondition{
						PrefixSetRef: v1alpha1.LocalObjectReference{Name: psName},
					},
				},
				Actions: v1alpha1.PolicyActions{RouteDisposition: v1alpha1.AcceptRoute},
			}}
			return controllerutil.SetControllerReference(ic, rp, r.Scheme)
		}); err != nil {
			return fmt.Errorf("reconcile RoutingPolicy %q: %w", rpName, err)
		}

		dciLinks := slices.Clone(state.dciInterfaces[devName])
		slices.SortFunc(dciLinks, func(a, b *v1alpha1.Interface) int { return cmp.Compare(a.Name, b.Name) })
		ospfIntfs := make([]v1alpha1.OSPFInterface, len(dciLinks))
		for i, link := range dciLinks {
			ospfIntfs[i] = v1alpha1.OSPFInterface{
				Name: link.Name,
				Area: dciOSPFArea,
			}
		}

		ospf := &v1alpha1.OSPF{Name: ospfName, Namespace: ic.Namespace}
		if _, err := controllerutil.CreateOrPatch(ctx, r.Client, ospf, func() error {
			if ospf.Labels == nil {
				ospf.Labels = make(map[string]string)
			}
			ospf.Labels[evpnv1alpha1.InterconnectLabel] = ic.Name
			ospf.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: dev.Name}
			ospf.Spec.AdminState = v1alpha1.AdminStateUp
			ospf.Spec.Instance = dciOSPFInstance
			ospf.Spec.RouterID = lo0.Spec.IPv4.Addresses[0].Addr().String()
			ospf.Spec.LogAdjacencyChanges = new(true)
			ospf.Spec.InterfaceRefs = ospfIntfs
			ospf.Spec.RedistributeDirectRoutes = &v1alpha1.OSPFRedistributeDirectRoutes{
				RoutingPolicyRef: v1alpha1.LocalObjectReference{Name: rpName},
			}
			return controllerutil.SetControllerReference(ic, ospf, r.Scheme)
		}); err != nil {
			return fmt.Errorf("reconcile OSPF %q: %w", ospfName, err)
		}
		state.ospfs[devName] = ospf
	}
	return nil
}

type resolvedRemote struct {
	interconnect *evpnv1alpha1.Interconnect
	fabric       *evpnv1alpha1.Fabric
	devices      map[string]*v1alpha1.Device
	lo0Addr      map[string]string
}

func (r *InterconnectReconciler) reconcileOverlay(ctx context.Context, ic *evpnv1alpha1.Interconnect, state *interconnectState) error {
	sel, err := metav1.LabelSelectorAsSelector(&ic.Spec.DCI.Overlay.InterconnectSelector)
	if err != nil {
		msg := fmt.Sprintf("Invalid spec.dci.overlay.interconnectSelector: %v", err)
		state.setCondition(ic, metav1.Condition{Type: evpnv1alpha1.OverlayConvergedCondition, Status: metav1.ConditionFalse, Reason: v1alpha1.ErrorReason, Message: msg})
		return reconcile.TerminalError(errors.New(msg))
	}

	remoteList := &evpnv1alpha1.InterconnectList{}
	if err := r.List(ctx, remoteList, client.InNamespace(ic.Namespace), client.MatchingLabelsSelector{Selector: sel}); err != nil {
		return fmt.Errorf("list remote interconnects: %w", err)
	}
	var remotes []*evpnv1alpha1.Interconnect
	for i := range remoteList.Items {
		rem := &remoteList.Items[i]
		if rem.Name == ic.Name || !rem.DeletionTimestamp.IsZero() {
			continue
		}
		remotes = append(remotes, rem)
	}
	slices.SortFunc(remotes, func(a, b *evpnv1alpha1.Interconnect) int { return cmp.Compare(a.Name, b.Name) })

	existingList := &v1alpha1.BGPPeerList{}
	if err := r.List(ctx, existingList, client.InNamespace(ic.Namespace), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic.Name}); err != nil {
		return fmt.Errorf("list owned BGPPeers: %w", err)
	}
	existingByName := make(map[string]*v1alpha1.BGPPeer)
	existingByRemote := make(map[string][]*v1alpha1.BGPPeer)
	for i := range existingList.Items {
		p := &existingList.Items[i]
		if !metav1.IsControlledBy(p, ic) {
			continue
		}
		existingByName[p.Name] = p
		if remName := p.Labels[evpnv1alpha1.InterconnectPeerLabel]; remName != "" {
			existingByRemote[remName] = append(existingByRemote[remName], p)
		}
	}

	fabricList := &evpnv1alpha1.FabricList{}
	if err := r.List(ctx, fabricList, client.InNamespace(ic.Namespace)); err != nil {
		return fmt.Errorf("list fabrics for remote resolution: %w", err)
	}
	activeFabrics := make([]evpnv1alpha1.Fabric, 0, len(fabricList.Items))
	for i := range fabricList.Items {
		if fabricList.Items[i].DeletionTimestamp.IsZero() {
			activeFabrics = append(activeFabrics, fabricList.Items[i])
		}
	}

	localASN, err := v1alpha1.ParseASNumber(state.fabric.Spec.Overlay.IBGP.ASNumber)
	if err != nil {
		msg := fmt.Sprintf("Fabric %q has an invalid iBGP AS number: %v", state.fabric.Name, err)
		state.setCondition(ic, metav1.Condition{Type: evpnv1alpha1.OverlayConvergedCondition, Status: metav1.ConditionFalse, Reason: v1alpha1.ErrorReason, Message: msg})
		return reconcile.TerminalError(errors.New(msg))
	}

	carryOver := sets.New[string]()
	var resolved []*resolvedRemote
	var issues []string
	var issueReason string

	for _, rem := range remotes {
		rr, skip, reason, msg, err := r.resolveRemoteInterconnect(ctx, ic, state, rem, activeFabrics, localASN)
		if err != nil {
			return err
		}
		if skip {
			continue
		}
		if rr == nil {
			state.overlayPending = true
			for _, p := range existingByRemote[rem.Name] {
				carryOver.Insert(p.Name)
				if p.DeletionTimestamp.IsZero() {
					state.overlayPeers[p.Spec.DeviceRef.Name] = append(state.overlayPeers[p.Spec.DeviceRef.Name], p)
				}
			}
			issues = append(issues, msg)
			if issueReason == "" {
				issueReason = reason
			}
			continue
		}
		resolved = append(resolved, rr)
	}

	peerConfigRef, err := r.ensureASNDerivedPeerConfig(ctx, ic, state)
	if err != nil {
		return err
	}

	desired := sets.New[string]()
	if err := r.reconcileOverlayPeers(ctx, ic, state, resolved, existingByName, peerConfigRef, desired); err != nil {
		return err
	}

	for name := range existingByName {
		if !desired.Has(name) && !carryOver.Has(name) {
			state.stalePeers.Insert(name)
		}
	}

	if len(issues) > 0 && !state.conditionsSet.Has(evpnv1alpha1.OverlayConvergedCondition) {
		state.setCondition(ic, metav1.Condition{
			Type:    evpnv1alpha1.OverlayConvergedCondition,
			Status:  metav1.ConditionFalse,
			Reason:  cmp.Or(issueReason, v1alpha1.WaitingForDependenciesReason),
			Message: strings.Join(issues, "; "),
		})
	}
	return nil
}

func (r *InterconnectReconciler) ensureASNDerivedPeerConfig(
	ctx context.Context, ic *evpnv1alpha1.Interconnect, state *interconnectState,
) (*v1alpha1.TypedLocalObjectReference, error) {
	if state.fabric.Spec.Overlay.RouteTargetAllocation.Strategy != evpnv1alpha1.RouteTargetAllocationStrategyASNDerived {
		return nil, nil //nolint:nilnil // FixedGlobalAdministrator needs no BGPPeerConfig.
	}
	cfgName := "interconnect-" + hash(ic) + "-peer"
	cfg := &nxv1alpha1.BGPPeerConfig{Name: cfgName, Namespace: ic.Namespace}
	if _, err := controllerutil.CreateOrPatch(ctx, r.Client, cfg, func() error {
		if cfg.Labels == nil {
			cfg.Labels = make(map[string]string)
		}
		cfg.Labels[evpnv1alpha1.InterconnectLabel] = ic.Name
		cfg.Spec.AddressFamilies = &nxv1alpha1.BGPPeerConfigAddressFamilies{
			L2vpnEvpn: &nxv1alpha1.BGPPeerConfigL2vpnEvpn{
				RewriteRouteTargetASN: new(true),
			},
		}
		return controllerutil.SetControllerReference(ic, cfg, r.Scheme)
	}); err != nil {
		return nil, fmt.Errorf("reconcile BGPPeerConfig %q: %w", cfgName, err)
	}
	return &v1alpha1.TypedLocalObjectReference{
		APIVersion: nxv1alpha1.GroupVersion.String(),
		Kind:       "BGPPeerConfig",
		Name:       cfgName,
	}, nil
}

func (r *InterconnectReconciler) resolveRemoteInterconnect(
	ctx context.Context, ic *evpnv1alpha1.Interconnect, state *interconnectState,
	rem *evpnv1alpha1.Interconnect, activeFabrics []evpnv1alpha1.Fabric, localASN uint32,
) (*resolvedRemote, bool, string, string, error) {
	remDevices := make(map[string]*v1alpha1.Device)
	for i := range rem.Spec.InterfaceRefs {
		intf := &v1alpha1.Interface{}
		if err := r.Get(ctx, client.ObjectKey{Namespace: rem.Namespace, Name: rem.Spec.InterfaceRefs[i].Name}, intf); err != nil {
			if apierrors.IsNotFound(err) {
				return nil, false, v1alpha1.WaitingForDependenciesReason, fmt.Sprintf("remote %q: DCI Interface %q not found", rem.Name, rem.Spec.InterfaceRefs[i].Name), nil
			}
			return nil, false, "", "", fmt.Errorf("get remote DCI interface %q: %w", rem.Spec.InterfaceRefs[i].Name, err)
		}
		devName := intf.Spec.DeviceRef.Name
		if _, ok := remDevices[devName]; ok {
			continue
		}
		dev := &v1alpha1.Device{}
		if err := r.Get(ctx, client.ObjectKey{Namespace: rem.Namespace, Name: devName}, dev); err != nil {
			if apierrors.IsNotFound(err) {
				return nil, false, v1alpha1.WaitingForDependenciesReason, fmt.Sprintf("remote %q: Device %q not found", rem.Name, devName), nil
			}
			return nil, false, "", "", fmt.Errorf("get remote device %q: %w", devName, err)
		}
		remDevices[devName] = dev
	}

	selected, err := selectFabrics(remDevices, activeFabrics)
	if err != nil {
		return nil, false, evpnv1alpha1.FabricResolutionFailedReason, fmt.Sprintf("remote %q: %v", rem.Name, err), nil
	}
	unique := uniqueFabrics(selected)
	if len(unique) != 1 || unique[0].Spec.Overlay.IBGP == nil {
		return nil, false, evpnv1alpha1.FabricResolutionFailedReason, fmt.Sprintf("remote %q: Fabric unresolved or missing iBGP", rem.Name), nil
	}
	remFabric := unique[0]

	if remFabric.Name == state.fabric.Name {
		return nil, true, "", "", nil
	}

	siteClaim := &poolv1alpha1.Claim{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: rem.Namespace, Name: remFabric.Name + siteClaimSuffix}, siteClaim); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, false, v1alpha1.WaitingForDependenciesReason, fmt.Sprintf("remote %q: site reservation not yet acquired", rem.Name), nil
		}
		return nil, false, "", "", fmt.Errorf("get remote site claim for %q: %w", rem.Name, err)
	}
	if siteClaim.Labels[evpnv1alpha1.InterconnectLabel] != rem.Name || !siteClaim.DeletionTimestamp.IsZero() {
		return nil, false, v1alpha1.WaitingForDependenciesReason, fmt.Sprintf("remote %q: does not hold site reservation for Fabric %q", rem.Name, remFabric.Name), nil
	}

	if rem.Spec.SiteIDPoolRef.Name != ic.Spec.SiteIDPoolRef.Name {
		return nil, false, evpnv1alpha1.ResourceConflictReason, fmt.Sprintf("remote %q uses siteIDPoolRef %q, want %q", rem.Name, rem.Spec.SiteIDPoolRef.Name, ic.Spec.SiteIDPoolRef.Name), nil
	}

	localRT := state.fabric.Spec.Overlay.RouteTargetAllocation
	remRT := remFabric.Spec.Overlay.RouteTargetAllocation
	if localRT.Strategy != remRT.Strategy {
		return nil, false, evpnv1alpha1.UnsupportedRouteTargetAllocationStrategyReason, fmt.Sprintf("remote %q (Fabric %q) uses route target strategy %q, want %q", rem.Name, remFabric.Name, remRT.Strategy, localRT.Strategy), nil
	}
	if localRT.Strategy == evpnv1alpha1.RouteTargetAllocationStrategyFixedGlobalAdministrator {
		if localRT.FixedGlobalAdministrator == nil || remRT.FixedGlobalAdministrator == nil || *localRT.FixedGlobalAdministrator != *remRT.FixedGlobalAdministrator {
			return nil, false, evpnv1alpha1.UnsupportedRouteTargetAllocationStrategyReason, fmt.Sprintf("remote %q (Fabric %q) uses a different fixedGlobalAdministrator", rem.Name, remFabric.Name), nil
		}
	}

	remASN, err := v1alpha1.ParseASNumber(remFabric.Spec.Overlay.IBGP.ASNumber)
	if err != nil || remASN == localASN {
		return nil, false, evpnv1alpha1.ResourceConflictReason, fmt.Sprintf("remote %q (Fabric %q) has invalid or clashing AS number %q", rem.Name, remFabric.Name, remFabric.Spec.Overlay.IBGP.ASNumber.String()), nil //nolint:nilerr // Misconfigured remote is excluded per-remote.
	}

	if remFabric.Spec.VNIPool != state.fabric.Spec.VNIPool {
		note := fmt.Sprintf("remote %q (Fabric %q) uses VNI pool %q, local Fabric uses %q", rem.Name, remFabric.Name, remFabric.Spec.VNIPool.Name, state.fabric.Spec.VNIPool.Name)
		state.vniWarnings = append(state.vniWarnings, note)
		r.recordVNIMismatch(ic, note)
	}

	lo0Addr := make(map[string]string, len(remDevices))
	for _, devName := range slices.Sorted(maps.Keys(remDevices)) {
		lo0Name := fmt.Sprintf("%s-%s-lo%d", remFabric.Name, devName, LoopbackRouterID)
		lo0 := &v1alpha1.Interface{}
		if err := r.Get(ctx, client.ObjectKey{Namespace: rem.Namespace, Name: lo0Name}, lo0); err != nil {
			if apierrors.IsNotFound(err) {
				return nil, false, v1alpha1.WaitingForDependenciesReason, fmt.Sprintf("remote %q: Loopback0 %q not found", rem.Name, lo0Name), nil
			}
			return nil, false, "", "", fmt.Errorf("get remote lo0 %q: %w", lo0Name, err)
		}
		if !lo0.HasIPv4() {
			return nil, false, v1alpha1.WaitingForDependenciesReason, fmt.Sprintf("remote %q: Loopback0 %q has no IPv4 address", rem.Name, lo0Name), nil
		}
		lo0Addr[devName] = lo0.Spec.IPv4.Addresses[0].Addr().String()
	}

	return &resolvedRemote{
		interconnect: rem,
		fabric:       remFabric,
		devices:      remDevices,
		lo0Addr:      lo0Addr,
	}, false, "", "", nil
}

// recordVNIMismatch emits a Warning Event on every reconcile; the event recorder folds
// repeats into one Event series, so no deduplication is needed here.
func (r *InterconnectReconciler) recordVNIMismatch(ic *evpnv1alpha1.Interconnect, note string) {
	if r.Recorder != nil {
		r.Recorder.Eventf(ic, nil, "Warning", evpnv1alpha1.FabricConflictReason, "Reconcile", "%s", note)
	}
}

func (r *InterconnectReconciler) reconcileOverlayPeers(
	ctx context.Context, ic *evpnv1alpha1.Interconnect, state *interconnectState,
	resolved []*resolvedRemote, existingByName map[string]*v1alpha1.BGPPeer,
	peerConfigRef *v1alpha1.TypedLocalObjectReference, desired sets.Set[string],
) error {
	ttl := defaultOverlayBGPTTL
	if ic.Spec.DCI.Overlay.BGP != nil && ic.Spec.DCI.Overlay.BGP.TTL != nil {
		ttl = *ic.Spec.DCI.Overlay.BGP.TTL
	}

	for _, localDevName := range slices.Sorted(maps.Keys(state.devices)) {
		localDev := state.devices[localDevName]
		localLo0 := state.lo0[localDevName]
		localBGP := state.bgps[localDevName]

		for _, rr := range resolved {
			for _, remDevName := range slices.Sorted(maps.Keys(rr.devices)) {
				remDev := rr.devices[remDevName]
				peerName := "interconnect-" + hash(ic, localDev, remDev) + "-peer"
				desired.Insert(peerName)

				wantAddr := rr.lo0Addr[remDevName]
				if cur, exists := existingByName[peerName]; exists {
					if !cur.DeletionTimestamp.IsZero() {
						state.overlayPending = true
						continue
					}
					if cur.Spec.Address != wantAddr || cur.Spec.BgpRef.Name != localBGP.Name {
						if err := client.IgnoreNotFound(r.Delete(ctx, cur)); err != nil {
							return fmt.Errorf("delete BGPPeer %q on immutable mismatch: %w", peerName, err)
						}
						state.overlayPending = true
						continue
					}
				}

				peer := &v1alpha1.BGPPeer{Name: peerName, Namespace: ic.Namespace}
				if _, err := controllerutil.CreateOrPatch(ctx, r.Client, peer, func() error {
					if peer.Labels == nil {
						peer.Labels = make(map[string]string)
					}
					peer.Labels[evpnv1alpha1.InterconnectLabel] = ic.Name
					peer.Labels[evpnv1alpha1.InterconnectPeerLabel] = rr.interconnect.Name
					peer.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: localDev.Name}
					peer.Spec.BgpRef = v1alpha1.LocalObjectReference{Name: localBGP.Name}
					peer.Spec.AdminState = v1alpha1.AdminStateUp
					peer.Spec.Address = wantAddr
					peer.Spec.ASNumber = rr.fabric.Spec.Overlay.IBGP.ASNumber
					peer.Spec.Description = fmt.Sprintf("DCI EVPN to %s (%s)", remDev.Name, rr.fabric.Name)
					peer.Spec.LocalAddress = &v1alpha1.BGPPeerLocalAddress{
						InterfaceRef: v1alpha1.LocalObjectReference{Name: localLo0.Name},
					}
					peer.Spec.TTL = new(ttl)
					peer.Spec.AddressFamilies = &v1alpha1.BGPPeerAddressFamilies{
						L2vpnEvpn: &v1alpha1.BGPPeerAddressFamily{
							Enabled:       true,
							SendCommunity: v1alpha1.BGPCommunityTypeBoth,
						},
					}
					peer.Spec.ProviderConfigRef = peerConfigRef
					return controllerutil.SetControllerReference(ic, peer, r.Scheme)
				}); err != nil {
					return fmt.Errorf("reconcile BGPPeer %q: %w", peerName, err)
				}
				state.overlayPeers[localDevName] = append(state.overlayPeers[localDevName], peer)
			}
		}
	}
	return nil
}

func (r *InterconnectReconciler) reconcileBorderGateway(ctx context.Context, ic *evpnv1alpha1.Interconnect, state *interconnectState) error {
	var skipped []string
	for _, devName := range slices.Sorted(maps.Keys(state.devices)) {
		dev := state.devices[devName]
		lo9 := state.loopbacks[devName]
		fabUplinks := state.fabInterfaces[devName]
		if state.siteID == 0 || lo9 == nil || len(fabUplinks) == 0 {
			state.overlayPending = true
			skipped = append(skipped, devName)
			continue
		}

		icRefs := make([]nxv1alpha1.InterconnectInterfaceReference, 0, len(fabUplinks)+len(state.dciInterfaces[devName]))
		for _, u := range fabUplinks {
			icRefs = append(icRefs, nxv1alpha1.InterconnectInterfaceReference{
				Name:     u.Name,
				Tracking: nxv1alpha1.InterconnectTrackingTypeFabric,
			})
		}
		for _, d := range state.dciInterfaces[devName] {
			icRefs = append(icRefs, nxv1alpha1.InterconnectInterfaceReference{
				Name:     d.Name,
				Tracking: nxv1alpha1.InterconnectTrackingTypeDCI,
			})
		}
		slices.SortFunc(icRefs, func(a, b nxv1alpha1.InterconnectInterfaceReference) int {
			return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Tracking, b.Tracking))
		})

		var peerRefs []nxv1alpha1.BGPPeerReference
		if peers := state.overlayPeers[devName]; len(peers) > 0 {
			peerRefs = make([]nxv1alpha1.BGPPeerReference, len(peers))
			for i, p := range peers {
				peerRefs[i] = nxv1alpha1.BGPPeerReference{
					Name:     p.Name,
					PeerType: nxv1alpha1.BGPPeerTypeFabricExternal,
				}
			}
			slices.SortFunc(peerRefs, func(a, b nxv1alpha1.BGPPeerReference) int { return cmp.Compare(a.Name, b.Name) })
		}

		bgwName := "interconnect-" + hash(ic, dev) + "-bgw"
		bgw := &nxv1alpha1.BorderGateway{Name: bgwName, Namespace: ic.Namespace}
		if _, err := controllerutil.CreateOrPatch(ctx, r.Client, bgw, func() error {
			if bgw.Labels == nil {
				bgw.Labels = make(map[string]string)
			}
			bgw.Labels[evpnv1alpha1.InterconnectLabel] = ic.Name
			bgw.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: dev.Name}
			bgw.Spec.AdminState = v1alpha1.AdminStateUp
			bgw.Spec.MultisiteID = state.siteID
			bgw.Spec.SourceInterfaceRef = v1alpha1.LocalObjectReference{Name: lo9.Name}
			bgw.Spec.DelayRestoreTime = metav1.Duration{Duration: bgwDelayRestoreTime}
			bgw.Spec.InterconnectInterfaceRefs = icRefs
			bgw.Spec.BGPPeerRefs = peerRefs
			bgw.Spec.StormControl = []nxv1alpha1.StormControl{
				{Traffic: nxv1alpha1.TrafficTypeBroadcast, Level: "60"},
				{Traffic: nxv1alpha1.TrafficTypeMulticast, Level: "70"},
				{Traffic: nxv1alpha1.TrafficTypeUnicast, Level: "95"},
			}
			return controllerutil.SetControllerReference(ic, bgw, r.Scheme)
		}); err != nil {
			return fmt.Errorf("reconcile BorderGateway %q: %w", bgwName, err)
		}
		state.borderGateways[devName] = bgw
	}

	if len(skipped) > 0 && !state.conditionsSet.Has(evpnv1alpha1.OverlayConvergedCondition) {
		state.setCondition(ic, metav1.Condition{
			Type:    evpnv1alpha1.OverlayConvergedCondition,
			Status:  metav1.ConditionFalse,
			Reason:  v1alpha1.WaitingForDependenciesReason,
			Message: "Waiting for BorderGateway prerequisites (site ID, Loopback9, or fabric uplinks) on Devices: " + strings.Join(skipped, ", "),
		})
	}
	return nil
}

func (r *InterconnectReconciler) computeConditions(ic *evpnv1alpha1.Interconnect, state *interconnectState) {
	if !state.conditionsSet.Has(evpnv1alpha1.UnderlayConvergedCondition) {
		conditions.Set(ic, computeUnderlayCondition(state))
	}
	if !state.conditionsSet.Has(evpnv1alpha1.OverlayConvergedCondition) {
		conditions.Set(ic, computeOverlayCondition(state))
	}
}

func computeUnderlayCondition(state *interconnectState) metav1.Condition {
	var pending []string
	for _, devName := range slices.Sorted(maps.Keys(state.devices)) {
		ospf := state.ospfs[devName]
		if ospf == nil || !ospf.DeletionTimestamp.IsZero() {
			pending = append(pending, devName+": OSPF DCI not materialized")
			continue
		}
		if !conditions.IsConfigured(ospf) {
			pending = append(pending, fmt.Sprintf("%s: OSPF %q not configured", devName, ospf.Name))
			continue
		}
		if ospf.Status.ObservedGeneration != ospf.Generation {
			pending = append(pending, fmt.Sprintf("%s: OSPF %q status stale", devName, ospf.Name))
			continue
		}
		fullByIntf := sets.New[string]()
		for _, nbr := range ospf.Status.Neighbors {
			if nbr.AdjacencyState == v1alpha1.OSPFNeighborStateFull {
				fullByIntf.Insert(nbr.InterfaceRef.Name)
			}
		}
		for _, link := range state.dciInterfaces[devName] {
			if !fullByIntf.Has(link.Name) {
				pending = append(pending, fmt.Sprintf("%s: DCI link %q has no Full OSPF neighbor", devName, link.Name))
			}
		}
	}
	if len(pending) > 0 {
		return metav1.Condition{
			Type:    evpnv1alpha1.UnderlayConvergedCondition,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.NotConvergedReason,
			Message: strings.Join(pending, "; "),
		}
	}
	return metav1.Condition{
		Type:    evpnv1alpha1.UnderlayConvergedCondition,
		Status:  metav1.ConditionTrue,
		Reason:  evpnv1alpha1.ConvergedReason,
		Message: "All DCI OSPF adjacencies are Full",
	}
}

func computeOverlayCondition(state *interconnectState) metav1.Condition {
	vniSuffix := ""
	if len(state.vniWarnings) > 0 {
		vniSuffix = " (warning: " + strings.Join(state.vniWarnings, "; ") + ")"
	}
	if state.overlayPending {
		return metav1.Condition{
			Type:    evpnv1alpha1.OverlayConvergedCondition,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.NotConvergedReason,
			Message: "Overlay reconciliation is pending" + vniSuffix,
		}
	}

	totalPeers := 0
	var pending []string
	for _, devName := range slices.Sorted(maps.Keys(state.devices)) {
		bgw := state.borderGateways[devName]
		if bgw == nil || !bgw.DeletionTimestamp.IsZero() || !conditions.IsConfigured(bgw) || !conditions.IsReady(bgw) {
			pending = append(pending, devName+": BorderGateway not ready")
		}
		for _, peer := range state.overlayPeers[devName] {
			totalPeers++
			if !peer.DeletionTimestamp.IsZero() || !conditions.IsConfigured(peer) || peer.Status.ObservedGeneration != peer.Generation || peer.Status.SessionState != v1alpha1.BGPPeerSessionStateEstablished {
				pending = append(pending, fmt.Sprintf("%s: BGPPeer %q not Established", devName, peer.Name))
			}
		}
	}
	if totalPeers == 0 {
		return metav1.Condition{
			Type:    evpnv1alpha1.OverlayConvergedCondition,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.NoResourcesReason,
			Message: "No inter-AZ EVPN peers configured" + vniSuffix,
		}
	}
	if len(pending) > 0 {
		return metav1.Condition{
			Type:    evpnv1alpha1.OverlayConvergedCondition,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.NotConvergedReason,
			Message: strings.Join(pending, "; ") + vniSuffix,
		}
	}
	return metav1.Condition{
		Type:    evpnv1alpha1.OverlayConvergedCondition,
		Status:  metav1.ConditionTrue,
		Reason:  evpnv1alpha1.ConvergedReason,
		Message: "All inter-AZ EVPN peers are Established and BorderGateways are Ready" + vniSuffix,
	}
}

// reconcileMembers validates all DCI interfaces, member devices, Fabric prerequisites,
// and acquires the per-Fabric site lock (<fabric>-site-id). Steps 1-3 are read-only.
func (r *InterconnectReconciler) reconcileMembers(ctx context.Context, ic *evpnv1alpha1.Interconnect, state *interconnectState) (bool, error) {
	devices, dciByDevice, dciList, ready, err := r.resolveInterconnectMembers(ctx, ic, state)
	if err != nil || !ready {
		return false, err
	}

	fabric, uplinkSel, ready, err := r.resolveInterconnectFabric(ctx, ic, state, devices, dciList)
	if err != nil || !ready {
		return false, err
	}

	lo0ByDevice, fabUplinks, bgpsByDevice, ready, err := r.discoverMemberDependencies(ctx, ic, state, fabric, uplinkSel, devices)
	if err != nil || !ready {
		return false, err
	}

	siteClaim, ready, err := r.acquireSiteLock(ctx, ic, state, fabric)
	if err != nil || !ready {
		return false, err
	}

	state.fabric = fabric
	state.site = siteClaim
	state.devices = devices
	state.dciInterfaces = dciByDevice
	state.fabInterfaces = fabUplinks
	state.lo0 = lo0ByDevice
	state.bgps = bgpsByDevice
	return true, nil
}

func (r *InterconnectReconciler) resolveInterconnectMembers(
	ctx context.Context, ic *evpnv1alpha1.Interconnect, state *interconnectState,
) (map[string]*v1alpha1.Device, map[string][]*v1alpha1.Interface, []*v1alpha1.Interface, bool, error) {
	devices := make(map[string]*v1alpha1.Device)
	dciByDevice := make(map[string][]*v1alpha1.Interface)
	dciList := make([]*v1alpha1.Interface, 0, len(ic.Spec.InterfaceRefs))

	for i := range ic.Spec.InterfaceRefs {
		ref := &ic.Spec.InterfaceRefs[i]
		intf := &v1alpha1.Interface{}
		if err := r.Get(ctx, client.ObjectKey{Namespace: ic.Namespace, Name: ref.Name}, intf); err != nil {
			if apierrors.IsNotFound(err) {
				state.setBothConditions(ic, v1alpha1.WaitingForDependenciesReason, fmt.Sprintf("DCI Interface %q not found", ref.Name))
				return nil, nil, nil, false, nil
			}
			return nil, nil, nil, false, fmt.Errorf("get DCI interface %q: %w", ref.Name, err)
		}

		if !intf.DeletionTimestamp.IsZero() {
			state.setBothConditions(ic, v1alpha1.WaitingForDependenciesReason, fmt.Sprintf("DCI Interface %q is being deleted; remove it from interfaceRefs or wait", intf.Name))
			return nil, nil, nil, false, nil
		}

		if intf.Spec.Type != v1alpha1.InterfaceTypePhysical || intf.Spec.Switchport != nil {
			msg := fmt.Sprintf("DCI Interface %q must be a non-switchport Physical interface", intf.Name)
			state.setBothConditions(ic, evpnv1alpha1.InvalidInterfaceReason, msg)
			return nil, nil, nil, false, reconcile.TerminalError(errors.New(msg))
		}

		if intf.Spec.VrfRef != nil {
			msg := fmt.Sprintf("DCI Interface %q must be in the default VRF, got VRF %q", intf.Name, intf.Spec.VrfRef.Name)
			state.setBothConditions(ic, evpnv1alpha1.InvalidInterfaceReason, msg)
			return nil, nil, nil, false, reconcile.TerminalError(errors.New(msg))
		}

		if intf.Spec.IPv4 != nil && intf.Spec.IPv4.Unnumbered != nil {
			state.setBothConditions(ic, evpnv1alpha1.ResourceConflictReason, fmt.Sprintf("DCI Interface %q has unnumbered IPv4 configuration", intf.Name))
			return nil, nil, nil, false, nil
		}

		holder, hasLabel := intf.Labels[evpnv1alpha1.InterconnectLabel]
		if hasLabel && holder != ic.Name {
			state.setBothConditions(ic, evpnv1alpha1.ResourceConflictReason, fmt.Sprintf("DCI Interface %q is addressed by Interconnect %q", intf.Name, holder))
			return nil, nil, nil, false, nil
		}
		if !hasLabel && intf.Spec.IPv4 != nil && len(intf.Spec.IPv4.Addresses) > 0 {
			if len(intf.Spec.IPv4.Addresses) != 1 || intf.Spec.IPv4.Addresses[0] != ref.Address {
				state.setBothConditions(ic, evpnv1alpha1.ResourceConflictReason, fmt.Sprintf("DCI Interface %q already has conflicting IPv4 address %v", intf.Name, intf.Spec.IPv4.Addresses))
				return nil, nil, nil, false, nil
			}
		}

		devName := intf.Spec.DeviceRef.Name
		if _, seen := devices[devName]; !seen {
			dev := &v1alpha1.Device{}
			if err := r.Get(ctx, client.ObjectKey{Namespace: ic.Namespace, Name: devName}, dev); err != nil {
				if apierrors.IsNotFound(err) {
					state.setBothConditions(ic, v1alpha1.WaitingForDependenciesReason, fmt.Sprintf("Member Device %q not found", devName))
					return nil, nil, nil, false, nil
				}
				return nil, nil, nil, false, fmt.Errorf("get member device %q: %w", devName, err)
			}
			if !dev.DeletionTimestamp.IsZero() {
				state.setBothConditions(ic, v1alpha1.WaitingForDependenciesReason, fmt.Sprintf("Member Device %q is terminating; remove it from interfaceRefs or wait", dev.Name))
				return nil, nil, nil, false, nil
			}
			devices[devName] = dev
		}
		dciByDevice[devName] = append(dciByDevice[devName], intf)
		dciList = append(dciList, intf)
	}

	if len(devices) < interconnectMinMembers || len(devices) > interconnectMaxMembers {
		msg := fmt.Sprintf("Interconnect requires %d..%d member Devices, got %d", interconnectMinMembers, interconnectMaxMembers, len(devices))
		state.setBothConditions(ic, evpnv1alpha1.InvalidInterfaceReason, msg)
		return nil, nil, nil, false, reconcile.TerminalError(errors.New(msg))
	}
	return devices, dciByDevice, dciList, true, nil
}

func (r *InterconnectReconciler) resolveInterconnectFabric(
	ctx context.Context, ic *evpnv1alpha1.Interconnect, state *interconnectState,
	devices map[string]*v1alpha1.Device, dciList []*v1alpha1.Interface,
) (*evpnv1alpha1.Fabric, labels.Selector, bool, error) {
	fabricList := &evpnv1alpha1.FabricList{}
	if err := r.List(ctx, fabricList, client.InNamespace(ic.Namespace)); err != nil {
		return nil, nil, false, fmt.Errorf("list fabrics: %w", err)
	}
	activeFabrics := make([]evpnv1alpha1.Fabric, 0, len(fabricList.Items))
	for i := range fabricList.Items {
		if fabricList.Items[i].DeletionTimestamp.IsZero() {
			activeFabrics = append(activeFabrics, fabricList.Items[i])
		}
	}
	selected, err := selectFabrics(devices, activeFabrics)
	if err != nil {
		state.setBothConditions(ic, evpnv1alpha1.FabricResolutionFailedReason, err.Error())
		return nil, nil, false, nil
	}
	unique := uniqueFabrics(selected)
	if len(unique) > 1 {
		msg := fmt.Sprintf("Member Devices span multiple Fabrics (%q, %q)", unique[0].Name, unique[1].Name)
		state.setBothConditions(ic, evpnv1alpha1.FabricResolutionFailedReason, msg)
		return nil, nil, false, reconcile.TerminalError(errors.New(msg))
	}
	fabric := unique[0]

	if fabric.Spec.Overlay.IBGP == nil {
		msg := fmt.Sprintf("Fabric %q has no iBGP configuration", fabric.Name)
		state.setBothConditions(ic, evpnv1alpha1.UnsupportedASNumberReason, msg)
		return nil, nil, false, reconcile.TerminalError(errors.New(msg))
	}
	if fabric.Spec.Underlay.Protocol != evpnv1alpha1.UnderlayProtocolOSPF {
		msg := fmt.Sprintf("Fabric %q uses underlay protocol %q; only OSPF is supported in v1", fabric.Name, fabric.Spec.Underlay.Protocol)
		state.setBothConditions(ic, v1alpha1.NotImplementedReason, msg)
		return nil, nil, false, reconcile.TerminalError(errors.New(msg))
	}
	if fabric.Spec.VTEP.AnycastVTEP {
		msg := fmt.Sprintf("Fabric %q uses anycastVTEP and cannot host Border Gateways", fabric.Name)
		state.setBothConditions(ic, v1alpha1.NotImplementedReason, msg)
		return nil, nil, false, reconcile.TerminalError(errors.New(msg))
	}
	if fabric.Spec.Underlay.LoopbackSelector == nil {
		state.setBothConditions(ic, v1alpha1.WaitingForDependenciesReason, fmt.Sprintf("Fabric %q does not configure spec.underlay.loopbackSelector", fabric.Name))
		return nil, nil, false, nil
	}
	loSel, err := metav1.LabelSelectorAsSelector(fabric.Spec.Underlay.LoopbackSelector)
	if err != nil {
		msg := fmt.Sprintf("Fabric %q has an invalid spec.underlay.loopbackSelector: %v", fabric.Name, err)
		state.setBothConditions(ic, v1alpha1.ErrorReason, msg)
		return nil, nil, false, reconcile.TerminalError(errors.New(msg))
	}
	if !loSel.Matches(labels.Set{evpnv1alpha1.InterconnectLabel: ic.Name}) {
		state.setBothConditions(ic, v1alpha1.WaitingForDependenciesReason, fmt.Sprintf("Fabric %q spec.underlay.loopbackSelector does not match Loopback9 label %s=%s", fabric.Name, evpnv1alpha1.InterconnectLabel, ic.Name))
		return nil, nil, false, nil
	}

	uplinkSel, err := metav1.LabelSelectorAsSelector(&fabric.Spec.Underlay.InterfaceSelector)
	if err != nil {
		msg := fmt.Sprintf("Fabric %q has an invalid spec.underlay.interfaceSelector: %v", fabric.Name, err)
		state.setBothConditions(ic, v1alpha1.ErrorReason, msg)
		return nil, nil, false, reconcile.TerminalError(errors.New(msg))
	}
	for _, intf := range dciList {
		if uplinkSel.Matches(labels.Set(intf.Labels)) {
			state.setBothConditions(ic, evpnv1alpha1.ResourceConflictReason, fmt.Sprintf("DCI Interface %q matches Fabric %q underlay interfaceSelector", intf.Name, fabric.Name))
			return nil, nil, false, nil
		}
	}
	return fabric, uplinkSel, true, nil
}

func (r *InterconnectReconciler) discoverMemberDependencies(
	ctx context.Context, ic *evpnv1alpha1.Interconnect, state *interconnectState,
	fabric *evpnv1alpha1.Fabric, uplinkSel labels.Selector, devices map[string]*v1alpha1.Device,
) (map[string]*v1alpha1.Interface, map[string][]*v1alpha1.Interface, map[string]*v1alpha1.BGP, bool, error) {
	vtepSel, err := metav1.LabelSelectorAsSelector(&fabric.Spec.VTEP.DeviceSelector)
	if err != nil {
		msg := fmt.Sprintf("Fabric %q has an invalid spec.vtep.deviceSelector: %v", fabric.Name, err)
		state.setBothConditions(ic, v1alpha1.ErrorReason, msg)
		return nil, nil, nil, false, reconcile.TerminalError(errors.New(msg))
	}

	for _, devName := range slices.Sorted(maps.Keys(devices)) {
		dev := devices[devName]
		if dev.Spec.Provider != nxv1alpha1.GroupVersion.Group {
			msg := fmt.Sprintf("Member Device %q uses provider %q; only Cisco NX-OS (%q) is supported in v1", dev.Name, dev.Spec.Provider, nxv1alpha1.GroupVersion.Group)
			state.setBothConditions(ic, v1alpha1.NotImplementedReason, msg)
			return nil, nil, nil, false, reconcile.TerminalError(errors.New(msg))
		}
		if !vtepSel.Matches(labels.Set(dev.Labels)) {
			msg := fmt.Sprintf("Member Device %q is not matched by Fabric %q vtep.deviceSelector", dev.Name, fabric.Name)
			state.setBothConditions(ic, evpnv1alpha1.ResourceConflictReason, msg)
			return nil, nil, nil, false, reconcile.TerminalError(errors.New(msg))
		}

		vpcs := &nxv1alpha1.VPCDomainList{}
		if err := r.List(ctx, vpcs, client.InNamespace(ic.Namespace), client.MatchingFields{v1alpha1.DeviceRefIndexKey: dev.Name}); err != nil {
			return nil, nil, nil, false, fmt.Errorf("list VPCDomains for device %q: %w", dev.Name, err)
		}
		if len(vpcs.Items) > 0 {
			msg := fmt.Sprintf("Member Device %q has VPCDomain %q; vPC members are not supported", dev.Name, vpcs.Items[0].Name)
			state.setBothConditions(ic, evpnv1alpha1.ResourceConflictReason, msg)
			return nil, nil, nil, false, reconcile.TerminalError(errors.New(msg))
		}
	}

	if ic.Spec.AnycastAddressPoolRef == nil || ic.Spec.AnycastAddressPoolRef.Name == "" {
		msg := "spec.anycastAddressPoolRef is required for Cisco NX-OS members"
		state.setBothConditions(ic, v1alpha1.WaitingForDependenciesReason, msg)
		return nil, nil, nil, false, reconcile.TerminalError(errors.New(msg))
	}

	lo0ByDevice := make(map[string]*v1alpha1.Interface, len(devices))
	fabUplinks := make(map[string][]*v1alpha1.Interface, len(devices))
	bgpsByDevice := make(map[string]*v1alpha1.BGP, len(devices))

	for _, devName := range slices.Sorted(maps.Keys(devices)) {
		lo0Name := fmt.Sprintf("%s-%s-lo%d", fabric.Name, devName, LoopbackRouterID)
		lo0 := &v1alpha1.Interface{}
		if err := r.Get(ctx, client.ObjectKey{Namespace: ic.Namespace, Name: lo0Name}, lo0); err != nil {
			if apierrors.IsNotFound(err) {
				state.setBothConditions(ic, v1alpha1.WaitingForDependenciesReason, fmt.Sprintf("Fabric Loopback0 %q not found", lo0Name))
				return nil, nil, nil, false, nil
			}
			return nil, nil, nil, false, fmt.Errorf("get Fabric lo0 %q: %w", lo0Name, err)
		}
		if !lo0.HasIPv4() {
			state.setBothConditions(ic, v1alpha1.WaitingForDependenciesReason, fmt.Sprintf("Fabric Loopback0 %q has no IPv4 address", lo0Name))
			return nil, nil, nil, false, nil
		}
		lo0ByDevice[devName] = lo0

		devIntfs := &v1alpha1.InterfaceList{}
		if err := r.List(ctx, devIntfs, client.InNamespace(ic.Namespace), client.MatchingFields{v1alpha1.DeviceRefIndexKey: devName}); err != nil {
			return nil, nil, nil, false, fmt.Errorf("list interfaces for device %q: %w", devName, err)
		}
		var uplinks []*v1alpha1.Interface
		for i := range devIntfs.Items {
			intf := &devIntfs.Items[i]
			if intf.Spec.Type == v1alpha1.InterfaceTypePhysical && intf.DeletionTimestamp.IsZero() && uplinkSel.Matches(labels.Set(intf.Labels)) {
				uplinks = append(uplinks, intf)
			}
		}
		slices.SortFunc(uplinks, func(a, b *v1alpha1.Interface) int { return cmp.Compare(a.Name, b.Name) })
		fabUplinks[devName] = uplinks

		bgps := &v1alpha1.BGPList{}
		if err := r.List(ctx, bgps, client.InNamespace(ic.Namespace), client.MatchingFields{v1alpha1.DeviceRefIndexKey: devName}); err != nil {
			return nil, nil, nil, false, fmt.Errorf("list BGPs for device %q: %w", devName, err)
		}
		var matchedBGPs []*v1alpha1.BGP
		for i := range bgps.Items {
			b := &bgps.Items[i]
			if b.Spec.VrfRef == nil && b.Labels[evpnv1alpha1.FabricLabel] == fabric.Name {
				matchedBGPs = append(matchedBGPs, b)
			}
		}
		if len(matchedBGPs) == 0 {
			state.setBothConditions(ic, v1alpha1.WaitingForDependenciesReason, fmt.Sprintf("Default-VRF BGP for Fabric %q on Device %q not found", fabric.Name, devName))
			return nil, nil, nil, false, nil
		}
		if len(matchedBGPs) > 1 {
			state.setBothConditions(ic, evpnv1alpha1.ResourceConflictReason, fmt.Sprintf("Multiple default-VRF BGPs for Fabric %q found on Device %q", fabric.Name, devName))
			return nil, nil, nil, false, nil
		}
		bgpsByDevice[devName] = matchedBGPs[0]
	}
	return lo0ByDevice, fabUplinks, bgpsByDevice, true, nil
}

func (r *InterconnectReconciler) acquireSiteLock(
	ctx context.Context, ic *evpnv1alpha1.Interconnect, state *interconnectState, fabric *evpnv1alpha1.Fabric,
) (*poolv1alpha1.Claim, bool, error) {
	ownClaims := &poolv1alpha1.ClaimList{}
	if err := r.List(ctx, ownClaims, client.InNamespace(ic.Namespace), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic.Name}); err != nil {
		return nil, false, fmt.Errorf("list own claims: %w", err)
	}
	for i := range ownClaims.Items {
		boundFabric := ownClaims.Items[i].Labels[evpnv1alpha1.FabricLabel]
		if boundFabric != "" && boundFabric != fabric.Name {
			state.setBothConditions(ic, evpnv1alpha1.FabricResolutionFailedReason, fmt.Sprintf("Interconnect is bound to Fabric %q, but members now resolve to Fabric %q", boundFabric, fabric.Name))
			return nil, false, nil
		}
	}

	siteClaimName := fabric.Name + siteClaimSuffix
	siteClaim := &poolv1alpha1.Claim{}
	err := r.Get(ctx, client.ObjectKey{Namespace: ic.Namespace, Name: siteClaimName}, siteClaim)
	if apierrors.IsNotFound(err) {
		siteClaim = &poolv1alpha1.Claim{
			Name:      siteClaimName,
			Namespace: ic.Namespace,
			Labels: map[string]string{
				evpnv1alpha1.InterconnectLabel: ic.Name,
				evpnv1alpha1.FabricLabel:       fabric.Name,
			},
			Spec: poolv1alpha1.ClaimSpec{
				PoolRef: v1alpha1.TypedLocalObjectReference{
					APIVersion: poolv1alpha1.GroupVersion.String(),
					Kind:       "IndexPool",
					Name:       ic.Spec.SiteIDPoolRef.Name,
				},
			},
		}
		if err := r.Create(ctx, siteClaim); err != nil {
			if !apierrors.IsAlreadyExists(err) {
				return nil, false, fmt.Errorf("create site claim %q: %w", siteClaimName, err)
			}
			if err := r.Get(ctx, client.ObjectKey{Namespace: ic.Namespace, Name: siteClaimName}, siteClaim); err != nil {
				return nil, false, fmt.Errorf("get existing site claim %q: %w", siteClaimName, err)
			}
		}
	} else if err != nil {
		return nil, false, fmt.Errorf("get site claim %q: %w", siteClaimName, err)
	}

	if holder := siteClaim.Labels[evpnv1alpha1.InterconnectLabel]; holder != "" && holder != ic.Name {
		state.setBothConditions(ic, evpnv1alpha1.ResourceConflictReason, fmt.Sprintf("Fabric %q site reservation %q is held by Interconnect %q", fabric.Name, siteClaim.Name, holder))
		return nil, false, nil
	}
	wantPoolRef := v1alpha1.TypedLocalObjectReference{
		APIVersion: poolv1alpha1.GroupVersion.String(),
		Kind:       "IndexPool",
		Name:       ic.Spec.SiteIDPoolRef.Name,
	}
	if siteClaim.Spec.PoolRef != wantPoolRef {
		state.setBothConditions(ic, evpnv1alpha1.ResourceConflictReason, fmt.Sprintf("Site reservation Claim %q references pool %q, want %q", siteClaim.Name, siteClaim.Spec.PoolRef.Name, wantPoolRef.Name))
		return nil, false, nil
	}
	if !siteClaim.DeletionTimestamp.IsZero() {
		state.setBothConditions(ic, v1alpha1.WaitingForDependenciesReason, fmt.Sprintf("Waiting for site reservation %q to finish terminating", siteClaim.Name))
		return nil, false, nil
	}
	// Adopt a pre-provisioned Claim without labels and repair a missing Fabric binding.
	// The optimistic lock makes adoption atomic against a competing Interconnect.
	if siteClaim.Labels[evpnv1alpha1.InterconnectLabel] != ic.Name || siteClaim.Labels[evpnv1alpha1.FabricLabel] != fabric.Name {
		orig := siteClaim.DeepCopy()
		if siteClaim.Labels == nil {
			siteClaim.Labels = make(map[string]string)
		}
		siteClaim.Labels[evpnv1alpha1.InterconnectLabel] = ic.Name
		siteClaim.Labels[evpnv1alpha1.FabricLabel] = fabric.Name
		if err := r.Patch(ctx, siteClaim, client.MergeFromWithOptions(orig, client.MergeFromWithOptimisticLock{})); err != nil {
			return nil, false, fmt.Errorf("label site claim %q: %w", siteClaim.Name, err)
		}
	}
	return siteClaim, true, nil
}

// currentDeviceBrick reports whether a per-device brick belongs to an active member as it
// exists now. Brick names hash the Device UID, so a brick left over from a deleted and
// recreated Device with the same name no longer matches and is pruned.
func currentDeviceBrick(ic *evpnv1alpha1.Interconnect, activeDevices map[string]*v1alpha1.Device, devName, brickName string) bool {
	dev, ok := activeDevices[devName]
	return ok && strings.HasPrefix(brickName, "interconnect-"+hash(ic, dev)+"-")
}

type interconnectKeepRefs struct {
	interfaces  sets.Set[string]
	peers       sets.Set[string]
	policies    sets.Set[string]
	prefixSets  sets.Set[string]
	peerConfigs sets.Set[string]
}

// pruneOwnedResources deletes owned bricks for devices not in activeDevices (or all
// owned bricks when activeDevices is nil) in dependency tiers and releases unreferenced
// DCI ports, returning whether any owned Tier 1/2 bricks or unreleased DCI ports remain.
func (r *InterconnectReconciler) pruneOwnedResources(ctx context.Context, ic *evpnv1alpha1.Interconnect, activeDevices map[string]*v1alpha1.Device, stalePeers sets.Set[string], keepPeerConfig bool) (bool, error) {
	keep := &interconnectKeepRefs{
		interfaces:  sets.New[string](),
		peers:       sets.New[string](),
		policies:    sets.New[string](),
		prefixSets:  sets.New[string](),
		peerConfigs: sets.New[string](),
	}
	rem1, err := r.pruneTier1(ctx, ic, activeDevices, stalePeers, keep)
	if err != nil {
		return false, err
	}
	rem2, err := r.pruneTier2(ctx, ic, activeDevices, keepPeerConfig, keep)
	if err != nil {
		return false, err
	}
	return rem1 || rem2, nil
}

func (r *InterconnectReconciler) pruneTier1(
	ctx context.Context, ic *evpnv1alpha1.Interconnect, activeDevices map[string]*v1alpha1.Device, stalePeers sets.Set[string], keep *interconnectKeepRefs,
) (bool, error) {
	matchLabel := client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic.Name}
	inNS := client.InNamespace(ic.Namespace)
	remaining := false

	bgws := &nxv1alpha1.BorderGatewayList{}
	if err := r.List(ctx, bgws, inNS, matchLabel); err != nil {
		return false, fmt.Errorf("list owned BorderGateways: %w", err)
	}
	for i := range bgws.Items {
		bgw := &bgws.Items[i]
		if !metav1.IsControlledBy(bgw, ic) {
			continue
		}
		keep.interfaces.Insert(bgw.Spec.SourceInterfaceRef.Name)
		for _, ref := range bgw.Spec.InterconnectInterfaceRefs {
			keep.interfaces.Insert(ref.Name)
		}
		for _, ref := range bgw.Spec.BGPPeerRefs {
			keep.peers.Insert(ref.Name)
		}
		if currentDeviceBrick(ic, activeDevices, bgw.Spec.DeviceRef.Name, bgw.Name) {
			continue
		}
		remaining = true
		if bgw.DeletionTimestamp.IsZero() {
			if err := client.IgnoreNotFound(r.Delete(ctx, bgw)); err != nil {
				return false, fmt.Errorf("delete stale BorderGateway %q: %w", bgw.Name, err)
			}
		}
	}

	ospfs := &v1alpha1.OSPFList{}
	if err := r.List(ctx, ospfs, inNS, matchLabel); err != nil {
		return false, fmt.Errorf("list owned OSPFs: %w", err)
	}
	for i := range ospfs.Items {
		ospf := &ospfs.Items[i]
		if !metav1.IsControlledBy(ospf, ic) {
			continue
		}
		for _, ref := range ospf.Spec.InterfaceRefs {
			keep.interfaces.Insert(ref.Name)
		}
		if ospf.Spec.RedistributeDirectRoutes != nil {
			keep.policies.Insert(ospf.Spec.RedistributeDirectRoutes.RoutingPolicyRef.Name)
		}
		if currentDeviceBrick(ic, activeDevices, ospf.Spec.DeviceRef.Name, ospf.Name) {
			continue
		}
		remaining = true
		if ospf.DeletionTimestamp.IsZero() {
			if err := client.IgnoreNotFound(r.Delete(ctx, ospf)); err != nil {
				return false, fmt.Errorf("delete stale OSPF %q: %w", ospf.Name, err)
			}
		}
	}

	peers := &v1alpha1.BGPPeerList{}
	if err := r.List(ctx, peers, inNS, matchLabel); err != nil {
		return false, fmt.Errorf("list owned BGPPeers: %w", err)
	}
	for i := range peers.Items {
		peer := &peers.Items[i]
		if !metav1.IsControlledBy(peer, ic) {
			continue
		}
		if peer.Spec.ProviderConfigRef != nil && peer.Spec.ProviderConfigRef.Kind == "BGPPeerConfig" {
			keep.peerConfigs.Insert(peer.Spec.ProviderConfigRef.Name)
		}
		if _, active := activeDevices[peer.Spec.DeviceRef.Name]; active && !stalePeers.Has(peer.Name) {
			continue
		}
		remaining = true
		if !keep.peers.Has(peer.Name) && peer.DeletionTimestamp.IsZero() {
			if err := client.IgnoreNotFound(r.Delete(ctx, peer)); err != nil {
				return false, fmt.Errorf("delete stale BGPPeer %q: %w", peer.Name, err)
			}
		}
	}
	return remaining, nil
}

func (r *InterconnectReconciler) pruneTier2(
	ctx context.Context, ic *evpnv1alpha1.Interconnect, activeDevices map[string]*v1alpha1.Device, keepPeerConfig bool, keep *interconnectKeepRefs,
) (bool, error) {
	matchLabel := client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic.Name}
	inNS := client.InNamespace(ic.Namespace)
	remaining := false

	rps := &v1alpha1.RoutingPolicyList{}
	if err := r.List(ctx, rps, inNS, matchLabel); err != nil {
		return false, fmt.Errorf("list owned RoutingPolicies: %w", err)
	}
	for i := range rps.Items {
		rp := &rps.Items[i]
		if !metav1.IsControlledBy(rp, ic) {
			continue
		}
		for _, st := range rp.Spec.Statements {
			if st.Conditions != nil && st.Conditions.MatchPrefixSet != nil {
				keep.prefixSets.Insert(st.Conditions.MatchPrefixSet.PrefixSetRef.Name)
			}
		}
		if currentDeviceBrick(ic, activeDevices, rp.Spec.DeviceRef.Name, rp.Name) {
			continue
		}
		remaining = true
		if !keep.policies.Has(rp.Name) && rp.DeletionTimestamp.IsZero() {
			if err := client.IgnoreNotFound(r.Delete(ctx, rp)); err != nil {
				return false, fmt.Errorf("delete stale RoutingPolicy %q: %w", rp.Name, err)
			}
		}
	}

	pss := &v1alpha1.PrefixSetList{}
	if err := r.List(ctx, pss, inNS, matchLabel); err != nil {
		return false, fmt.Errorf("list owned PrefixSets: %w", err)
	}
	for i := range pss.Items {
		ps := &pss.Items[i]
		if !metav1.IsControlledBy(ps, ic) {
			continue
		}
		if currentDeviceBrick(ic, activeDevices, ps.Spec.DeviceRef.Name, ps.Name) {
			continue
		}
		remaining = true
		if !keep.prefixSets.Has(ps.Name) && ps.DeletionTimestamp.IsZero() {
			if err := client.IgnoreNotFound(r.Delete(ctx, ps)); err != nil {
				return false, fmt.Errorf("delete stale PrefixSet %q: %w", ps.Name, err)
			}
		}
	}

	peerCfgs := &nxv1alpha1.BGPPeerConfigList{}
	if err := r.List(ctx, peerCfgs, inNS, matchLabel); err != nil {
		return false, fmt.Errorf("list owned BGPPeerConfigs: %w", err)
	}
	for i := range peerCfgs.Items {
		cfg := &peerCfgs.Items[i]
		if !metav1.IsControlledBy(cfg, ic) {
			continue
		}
		if keepPeerConfig {
			continue
		}
		remaining = true
		if !keep.peerConfigs.Has(cfg.Name) && cfg.DeletionTimestamp.IsZero() {
			if err := client.IgnoreNotFound(r.Delete(ctx, cfg)); err != nil {
				return false, fmt.Errorf("delete stale BGPPeerConfig %q: %w", cfg.Name, err)
			}
		}
	}

	remIntfs, err := r.pruneInterfaces(ctx, ic, activeDevices, keep)
	if err != nil {
		return false, err
	}
	return remaining || remIntfs, nil
}

func (r *InterconnectReconciler) pruneInterfaces(
	ctx context.Context, ic *evpnv1alpha1.Interconnect, activeDevices map[string]*v1alpha1.Device, keep *interconnectKeepRefs,
) (bool, error) {
	matchLabel := client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic.Name}
	inNS := client.InNamespace(ic.Namespace)
	remaining := false

	listedPorts := sets.New[string]()
	if activeDevices != nil {
		for i := range ic.Spec.InterfaceRefs {
			listedPorts.Insert(ic.Spec.InterfaceRefs[i].Name)
		}
	}
	intfs := &v1alpha1.InterfaceList{}
	if err := r.List(ctx, intfs, inNS, matchLabel); err != nil {
		return false, fmt.Errorf("list labeled interfaces: %w", err)
	}
	for i := range intfs.Items {
		intf := &intfs.Items[i]
		if metav1.IsControlledBy(intf, ic) {
			if currentDeviceBrick(ic, activeDevices, intf.Spec.DeviceRef.Name, intf.Name) {
				continue
			}
			remaining = true
			if !keep.interfaces.Has(intf.Name) && intf.DeletionTimestamp.IsZero() {
				if err := client.IgnoreNotFound(r.Delete(ctx, intf)); err != nil {
					return false, fmt.Errorf("delete stale interface %q: %w", intf.Name, err)
				}
			}
			continue
		}

		// User-owned DCI port: release once unlisted and no longer referenced by Tier 1 bricks.
		if intf.Spec.Type != v1alpha1.InterfaceTypePhysical || listedPorts.Has(intf.Name) {
			continue
		}
		if keep.interfaces.Has(intf.Name) {
			remaining = true
			continue
		}
		orig := intf.DeepCopy()
		delete(intf.Labels, evpnv1alpha1.InterconnectLabel)
		intf.Spec.IPv4 = nil
		if err := r.Patch(ctx, intf, client.MergeFromWithOptions(orig, client.MergeFromWithOptimisticLock{})); err != nil {
			return false, fmt.Errorf("release DCI interface %q: %w", intf.Name, err)
		}
	}
	return remaining, nil
}

// finalize releases owned bricks in tiers and finally deletes the label-held Claims
// (VIP first, site lock last) only once no owned Tier 1/2 bricks remain.
func (r *InterconnectReconciler) finalize(ctx context.Context, ic *evpnv1alpha1.Interconnect) (bool, error) {
	remaining, err := r.pruneOwnedResources(ctx, ic, nil, nil, false)
	if err != nil {
		return false, err
	}
	if remaining {
		return false, nil
	}

	claims := &poolv1alpha1.ClaimList{}
	if err := r.List(ctx, claims, client.InNamespace(ic.Namespace), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic.Name}); err != nil {
		return false, fmt.Errorf("list interconnect claims: %w", err)
	}

	var siteClaims []*poolv1alpha1.Claim
	for i := range claims.Items {
		c := &claims.Items[i]
		if c.Labels[evpnv1alpha1.FabricLabel] != "" {
			siteClaims = append(siteClaims, c)
			continue
		}
		if c.DeletionTimestamp.IsZero() {
			if err := client.IgnoreNotFound(r.Delete(ctx, c)); err != nil {
				return false, fmt.Errorf("delete claim %q: %w", c.Name, err)
			}
		}
	}
	for _, c := range siteClaims {
		if c.DeletionTimestamp.IsZero() {
			if err := client.IgnoreNotFound(r.Delete(ctx, c)); err != nil {
				return false, fmt.Errorf("delete site claim %q: %w", c.Name, err)
			}
		}
	}
	return true, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *InterconnectReconciler) SetupWithManager(ctx context.Context, mgr ctrl.Manager) error {
	labelSelector := metav1.LabelSelector{}
	if r.WatchFilterValue != "" {
		labelSelector.MatchLabels = map[string]string{v1alpha1.WatchLabel: r.WatchFilterValue}
	}
	filter, err := predicate.LabelSelectorPredicate(labelSelector)
	if err != nil {
		return fmt.Errorf("create label selector predicate: %w", err)
	}

	deletionStarted := func(oldObj, newObj client.Object) bool {
		return oldObj.GetDeletionTimestamp().IsZero() && !newObj.GetDeletionTimestamp().IsZero()
	}

	return ctrl.NewControllerManagedBy(mgr).
		For(&evpnv1alpha1.Interconnect{}).
		Owns(&v1alpha1.Interface{}).
		Owns(&v1alpha1.PrefixSet{}).
		Owns(&v1alpha1.RoutingPolicy{}).
		Owns(&v1alpha1.OSPF{}).
		Owns(&v1alpha1.BGPPeer{}).
		Owns(&nxv1alpha1.BGPPeerConfig{}).
		Owns(&nxv1alpha1.BorderGateway{}).
		Named("evpn-interconnect").
		// Claims carrying the interconnect label, plus pre-provisioned Claims with the
		// predictable site-ID or VIP name that carry no label yet. Updates match on the
		// old or the new object, so removing the label also wakes the Interconnects.
		Watches(
			&poolv1alpha1.Claim{},
			handler.EnqueueRequestsFromMapFunc(r.allInterconnectsInNamespace),
			builder.WithPredicates(predicate.Funcs{
				CreateFunc: func(e event.CreateEvent) bool { return interconnectClaim(e.Object) },
				DeleteFunc: func(e event.DeleteEvent) bool { return interconnectClaim(e.Object) },
				UpdateFunc: func(e event.UpdateEvent) bool {
					return interconnectClaim(e.ObjectOld) || interconnectClaim(e.ObjectNew)
				},
				GenericFunc: func(e event.GenericEvent) bool { return false },
			}),
		).
		// Other Interconnects: spec or label changes, deletion start.
		Watches(
			&evpnv1alpha1.Interconnect{},
			handler.EnqueueRequestsFromMapFunc(r.allInterconnectsInNamespace),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					return e.ObjectOld.GetGeneration() != e.ObjectNew.GetGeneration() ||
						!maps.Equal(e.ObjectOld.GetLabels(), e.ObjectNew.GetLabels()) ||
						deletionStarted(e.ObjectOld, e.ObjectNew)
				},
				GenericFunc: func(e event.GenericEvent) bool { return false },
			}),
		).
		// Interfaces (DCI links, spine uplinks, local/remote lo0).
		Watches(
			&v1alpha1.Interface{},
			handler.EnqueueRequestsFromMapFunc(r.allInterconnectsInNamespace),
			builder.WithPredicates(predicate.Or(predicate.GenerationChangedPredicate{}, predicate.LabelChangedPredicate{})),
		).
		// Devices: spec or label changes, or deletion start.
		Watches(
			&v1alpha1.Device{},
			handler.EnqueueRequestsFromMapFunc(r.allInterconnectsInNamespace),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					return e.ObjectOld.GetGeneration() != e.ObjectNew.GetGeneration() ||
						!maps.Equal(e.ObjectOld.GetLabels(), e.ObjectNew.GetLabels()) ||
						deletionStarted(e.ObjectOld, e.ObjectNew)
				},
				GenericFunc: func(e event.GenericEvent) bool { return false },
			}),
		).
		// Fabrics: spec changes or deletion start.
		Watches(
			&evpnv1alpha1.Fabric{},
			handler.EnqueueRequestsFromMapFunc(r.allInterconnectsInNamespace),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					return e.ObjectOld.GetGeneration() != e.ObjectNew.GetGeneration() ||
						deletionStarted(e.ObjectOld, e.ObjectNew)
				},
				GenericFunc: func(e event.GenericEvent) bool { return false },
			}),
		).
		// Default-VRF BGPs: create, delete, generation or label changes.
		Watches(
			&v1alpha1.BGP{},
			handler.EnqueueRequestsFromMapFunc(r.allInterconnectsInNamespace),
			builder.WithPredicates(
				predicate.NewPredicateFuncs(func(obj client.Object) bool {
					bgp, ok := obj.(*v1alpha1.BGP)
					return ok && bgp.Spec.VrfRef == nil
				}),
				predicate.Or(predicate.GenerationChangedPredicate{}, predicate.LabelChangedPredicate{}),
			),
		).
		// VPCDomains: create/delete.
		Watches(
			&nxv1alpha1.VPCDomain{},
			handler.EnqueueRequestsFromMapFunc(r.allInterconnectsInNamespace),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc:  func(e event.UpdateEvent) bool { return false },
				GenericFunc: func(e event.GenericEvent) bool { return false },
			}),
		).
		WithEventFilter(filter).
		Complete(r)
}

func interconnectClaim(obj client.Object) bool {
	name := obj.GetName()
	return obj.GetLabels()[evpnv1alpha1.InterconnectLabel] != "" ||
		strings.HasSuffix(name, siteClaimSuffix) || strings.HasSuffix(name, vipClaimSuffix)
}

func (r *InterconnectReconciler) allInterconnectsInNamespace(ctx context.Context, obj client.Object) []reconcile.Request {
	list := &evpnv1alpha1.InterconnectList{}
	if err := r.List(ctx, list, client.InNamespace(obj.GetNamespace())); err != nil {
		ctrl.LoggerFrom(ctx).Error(err, "Failed to list Interconnects")
		return nil
	}
	requests := make([]reconcile.Request, 0, len(list.Items))
	for i := range list.Items {
		requests = append(requests, reconcile.Request{
			NamespacedName: client.ObjectKeyFromObject(&list.Items[i]),
		})
	}
	return requests
}
