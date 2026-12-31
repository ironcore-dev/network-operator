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

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	kerrors "k8s.io/apimachinery/pkg/util/errors"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/tools/events"
	"k8s.io/client-go/util/workqueue"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	evpnv1alpha1 "github.com/ironcore-dev/network-operator/api/evpn/v1alpha1"
	poolv1alpha1 "github.com/ironcore-dev/network-operator/api/pool/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/conditions"
	"github.com/ironcore-dev/network-operator/internal/provider"
)

// FabricReconciler reconciles a Fabric object
type FabricReconciler struct {
	client.Client
	Scheme *runtime.Scheme

	// WatchFilterValue is the label value used to filter events prior to reconciliation.
	WatchFilterValue string

	// Recorder is used to record events for the controller.
	// More info: https://book.kubebuilder.io/reference/raising-events
	Recorder events.EventRecorder
}

// +kubebuilder:rbac:groups=evpn.wireapi.dev,resources=fabrics,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=evpn.wireapi.dev,resources=fabrics/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=evpn.wireapi.dev,resources=fabrics/finalizers,verbs=update
// +kubebuilder:rbac:groups=wireapi.dev,resources=devices,verbs=get;list;watch
// +kubebuilder:rbac:groups=wireapi.dev,resources=interfaces,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=wireapi.dev,resources=ospf,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=wireapi.dev,resources=isis,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=wireapi.dev,resources=bgp,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=wireapi.dev,resources=bgppeers,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=wireapi.dev,resources=pim,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=wireapi.dev,resources=networkvirtualizationedges,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=pool.wireapi.dev,resources=claims,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=pool.wireapi.dev,resources=ipaddresspools,verbs=get;list;watch
// +kubebuilder:rbac:groups=pool.wireapi.dev,resources=ipprefixpools,verbs=get;list;watch
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.20.2/pkg/reconcile
func (r *FabricReconciler) Reconcile(ctx context.Context, req ctrl.Request) (_ ctrl.Result, reterr error) {
	log := ctrl.LoggerFrom(ctx)
	log.Info("Reconciling resource")

	fabric := new(evpnv1alpha1.Fabric)
	if err := r.Get(ctx, req.NamespacedName, fabric); err != nil {
		if apierrors.IsNotFound(err) {
			log.Info("Resource not found. Ignoring since object must be deleted")
			return ctrl.Result{}, nil
		}
		log.Error(err, "Failed to get resource")
		return ctrl.Result{}, err
	}

	if !fabric.DeletionTimestamp.IsZero() {
		if controllerutil.ContainsFinalizer(fabric, evpnv1alpha1.FinalizerName) {
			if err := r.finalize(ctx, fabric); err != nil {
				log.Error(err, "Failed to finalize resource")
				return ctrl.Result{}, err
			}
			controllerutil.RemoveFinalizer(fabric, evpnv1alpha1.FinalizerName)
			if err := r.Update(ctx, fabric); err != nil {
				log.Error(err, "Failed to remove finalizer from resource")
				return ctrl.Result{}, err
			}
		}
		log.Info("Resource is being deleted, skipping reconciliation")
		return ctrl.Result{}, nil
	}

	// More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/finalizers
	if !controllerutil.ContainsFinalizer(fabric, evpnv1alpha1.FinalizerName) {
		controllerutil.AddFinalizer(fabric, evpnv1alpha1.FinalizerName)
		if err := r.Update(ctx, fabric); err != nil {
			log.Error(err, "Failed to add finalizer to resource")
			return ctrl.Result{}, err
		}
		log.Info("Added finalizer to resource")
		return ctrl.Result{}, nil
	}

	orig := fabric.DeepCopy()
	if conditions.InitializeConditions(fabric, v1alpha1.ReadyCondition, evpnv1alpha1.UnderlayConvergedCondition, evpnv1alpha1.OverlayConvergedCondition) {
		log.V(1).Info("Initializing status conditions")
		return ctrl.Result{}, r.Status().Update(ctx, fabric)
	}

	defer func() {
		if !equality.Semantic.DeepEqual(orig.ObjectMeta, fabric.ObjectMeta) {
			// Pass obj.DeepCopy() to avoid Patch() modifying obj and interfering with status update below
			if err := r.Patch(ctx, fabric.DeepCopy(), client.MergeFrom(orig)); err != nil {
				log.Error(err, "Failed to update resource metadata")
				reterr = kerrors.NewAggregate([]error{reterr, err})
			}
		}
		if !equality.Semantic.DeepEqual(orig.Status, fabric.Status) {
			if err := r.Status().Patch(ctx, fabric, client.MergeFrom(orig)); err != nil {
				log.Error(err, "Failed to update status")
				reterr = kerrors.NewAggregate([]error{reterr, err})
			}
		}
	}()

	res, err := r.reconcile(ctx, fabric)
	if err != nil {
		log.Error(err, "Failed to reconcile resource")
		return ctrl.Result{}, err
	}

	return res, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *FabricReconciler) SetupWithManager(mgr ctrl.Manager) error {
	labelSelector := metav1.LabelSelector{}
	if r.WatchFilterValue != "" {
		labelSelector.MatchLabels = map[string]string{v1alpha1.WatchLabel: r.WatchFilterValue}
	}

	filter, err := predicate.LabelSelectorPredicate(labelSelector)
	if err != nil {
		return fmt.Errorf("failed to create label selector predicate: %w", err)
	}

	return ctrl.NewControllerManagedBy(mgr).
		For(&evpnv1alpha1.Fabric{}).
		Owns(&poolv1alpha1.Claim{}).
		Owns(&v1alpha1.Interface{}, builder.MatchEveryOwner).
		Owns(&v1alpha1.OSPF{}, builder.MatchEveryOwner).
		Owns(&v1alpha1.ISIS{}, builder.MatchEveryOwner).
		Owns(&v1alpha1.BGP{}, builder.MatchEveryOwner).
		Owns(&v1alpha1.BGPPeer{}, builder.MatchEveryOwner).
		Owns(&v1alpha1.PIM{}, builder.MatchEveryOwner).
		Owns(&v1alpha1.NetworkVirtualizationEdge{}, builder.MatchEveryOwner).
		// Re-reconcile when a Device's labels change so that devices newly
		// matching a deviceSelector are enrolled into the fabric.
		Watches(
			&v1alpha1.Device{},
			handler.EnqueueRequestsFromMapFunc(r.devicesToFabrics),
			builder.WithPredicates(predicate.LabelChangedPredicate{}),
		).
		// Re-reconcile when an Interface's labels, IPv4 availability, or deletion state
		// changes so underlay uplinks and loopbackSelector matches are enrolled or dropped.
		// Both old and new objects are mapped on update so removing a label still wakes the Fabric.
		Watches(
			&v1alpha1.Interface{},
			handler.Funcs{
				CreateFunc: func(ctx context.Context, e event.CreateEvent, q workqueue.TypedRateLimitingInterface[reconcile.Request]) {
					for _, req := range r.interfacesToFabrics(ctx, e.Object) {
						q.Add(req)
					}
				},
				UpdateFunc: func(ctx context.Context, e event.UpdateEvent, q workqueue.TypedRateLimitingInterface[reconcile.Request]) {
					for _, req := range r.interfacesToFabrics(ctx, e.ObjectOld) {
						q.Add(req)
					}
					for _, req := range r.interfacesToFabrics(ctx, e.ObjectNew) {
						q.Add(req)
					}
				},
				DeleteFunc: func(ctx context.Context, e event.DeleteEvent, q workqueue.TypedRateLimitingInterface[reconcile.Request]) {
					for _, req := range r.interfacesToFabrics(ctx, e.Object) {
						q.Add(req)
					}
				},
			},
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					oldIntf, okOld := e.ObjectOld.(*v1alpha1.Interface)
					newIntf, okNew := e.ObjectNew.(*v1alpha1.Interface)
					if !okOld || !okNew {
						return false
					}
					return !maps.Equal(oldIntf.Labels, newIntf.Labels) ||
						oldIntf.HasIPv4() != newIntf.HasIPv4() ||
						(oldIntf.DeletionTimestamp.IsZero() && !newIntf.DeletionTimestamp.IsZero())
				},
				GenericFunc: func(e event.GenericEvent) bool {
					return false
				},
			}),
		).
		WithEventFilter(filter).
		Named("evpn-fabric").
		Complete(r)
}

// ReconcileFunc defines a function type for reconciliation phases.
// Each phase should return a non-zero Result or an error if it wants to stop the reconciliation loop.
type ReconcileFunc func(context.Context, *evpnv1alpha1.Fabric, *ReconcileState) (ctrl.Result, error)

// ReconcileState accumulates per-device interface references across reconciliation phases
// so that later phases (e.g. IGP provisioning) can consume them without redundant API calls.
type ReconcileState struct {
	loopbacks map[string][]*v1alpha1.Interface // device name → loopback Interfaces
	uplinks   map[string][]*v1alpha1.Interface // device name → underlay uplink Interfaces
}

func (r *FabricReconciler) reconcile(ctx context.Context, fabric *evpnv1alpha1.Fabric) (ctrl.Result, error) {
	defer func() {
		r.computeUnderlayConverged(ctx, fabric)
		r.computeOverlayConverged(ctx, fabric)
		conditions.RecomputeReady(fabric)
	}()

	state := &ReconcileState{
		loopbacks: make(map[string][]*v1alpha1.Interface),
		uplinks:   make(map[string][]*v1alpha1.Interface),
	}

	// The ordering of phases is critical. Each phase may depend on resources
	// provisioned by earlier phases:
	//
	//  1. reconcileSystemLoopbacks — provisions lo0 (Router-ID) Claims and Interfaces.
	//  2. reconcileVTEPLoopbacks   — provisions lo1/lo2 (VTEP) Claims and Interfaces.
	//  3. reconcileAnycastRPLoopbacks — provisions lo100 (PIM anycast RP) Claims and Interfaces.
	//  4. reconcileUnderlayLinks   — patches underlay p2p Interfaces with addressing;
	//                                 populates state.uplinks used by later phases.
	//  5. reconcileUnderlayIGP     — requires lo0 (router-ID) and uplinks from phases 1+4.
	//  6. reconcileOverlayBGP      — requires lo0 (router-ID, peer address) from phase 1.
	//  7. reconcileMulticastPIM    — requires lo0, lo1, lo100, and uplinks from phases 1–4.
	//
	// Phases that find their prerequisites missing (e.g. Claims not yet allocated)
	// skip the affected device and return without error. The Owns() watches on
	// Claim and Interface will re-enqueue the Fabric once the dependency appears.
	phases := []ReconcileFunc{
		r.reconcileSystemLoopbacks,
		r.reconcileVTEPLoopbacks,
		r.reconcileAnycastRPLoopbacks,
		r.reconcileUnderlayLinks,
		r.reconcileUnderlayIGP,
		r.reconcileOverlayBGP,
		r.reconcileMulticastPIM,
		r.reconcileVTEPNVE,
	}
	for _, phase := range phases {
		res, err := phase(ctx, fabric, state)
		if err != nil || !res.IsZero() {
			return res, err
		}
	}
	return ctrl.Result{}, nil
}

// computeUnderlayConverged checks that all OSPF neighbors are in Full state (or ISIS is Operational).
// For OSPF, convergence means every expected uplink interface has a neighbor in Full adjacency state.
func (r *FabricReconciler) computeUnderlayConverged(ctx context.Context, fabric *evpnv1alpha1.Fabric) {
	labelSelector := client.MatchingLabels{evpnv1alpha1.FabricLabel: fabric.Name}

	ospfList := &v1alpha1.OSPFList{}
	if err := r.List(ctx, ospfList, client.InNamespace(fabric.Namespace), labelSelector); err != nil {
		ctrl.LoggerFrom(ctx).Error(err, "Failed to list OSPF resources for convergence check")
		return
	}

	isisList := &v1alpha1.ISISList{}
	if err := r.List(ctx, isisList, client.InNamespace(fabric.Namespace), labelSelector); err != nil {
		ctrl.LoggerFrom(ctx).Error(err, "Failed to list ISIS resources for convergence check")
		return
	}

	totalInstances := len(ospfList.Items) + len(isisList.Items)
	if totalInstances == 0 {
		conditions.Set(fabric, metav1.Condition{
			Type:    evpnv1alpha1.UnderlayConvergedCondition,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.NoResourcesReason,
			Message: "No underlay IGP resources created yet",
		})
		return
	}

	// For OSPF: count expected non-passive interfaces (uplinks) and check each has a Full neighbor.
	var totalAdjacencies, fullAdjacencies int
	for i := range ospfList.Items {
		ospf := &ospfList.Items[i]
		// Count expected adjacencies: non-passive interface refs.
		for _, ref := range ospf.Spec.InterfaceRefs {
			if ref.Passive != nil && *ref.Passive {
				continue
			}
			totalAdjacencies++
		}
		// Count actual Full adjacencies from status.
		for _, neighbor := range ospf.Status.Neighbors {
			if neighbor.AdjacencyState == v1alpha1.OSPFNeighborStateFull {
				fullAdjacencies++
			}
		}
	}

	// For ISIS: no per-neighbor status yet; count instances and fall back to Operational condition.
	for i := range isisList.Items {
		isis := &isisList.Items[i]
		totalAdjacencies++
		if cond := conditions.Get(isis, v1alpha1.OperationalCondition); cond != nil && cond.Status == metav1.ConditionTrue {
			fullAdjacencies++
		}
	}

	switch {
	case totalAdjacencies == 0:
		conditions.Set(fabric, metav1.Condition{
			Type:    evpnv1alpha1.UnderlayConvergedCondition,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.NoResourcesReason,
			Message: "No underlay adjacencies created yet",
		})
	case fullAdjacencies == totalAdjacencies:
		conditions.Set(fabric, metav1.Condition{
			Type:    evpnv1alpha1.UnderlayConvergedCondition,
			Status:  metav1.ConditionTrue,
			Reason:  evpnv1alpha1.ConvergedReason,
			Message: fmt.Sprintf("All %d underlay adjacencies are Full", totalAdjacencies),
		})
	default:
		conditions.Set(fabric, metav1.Condition{
			Type:    evpnv1alpha1.UnderlayConvergedCondition,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.NotConvergedReason,
			Message: fmt.Sprintf("%d/%d underlay adjacencies are Full", fullAdjacencies, totalAdjacencies),
		})
	}
}

// computeOverlayConverged checks that all BGPPeer sessions are in Established state.
func (r *FabricReconciler) computeOverlayConverged(ctx context.Context, fabric *evpnv1alpha1.Fabric) {
	labelSelector := client.MatchingLabels{evpnv1alpha1.FabricLabel: fabric.Name}

	peerList := &v1alpha1.BGPPeerList{}
	if err := r.List(ctx, peerList, client.InNamespace(fabric.Namespace), labelSelector); err != nil {
		ctrl.LoggerFrom(ctx).Error(err, "Failed to list BGPPeer resources for convergence check")
		return
	}

	total := len(peerList.Items)
	var established int
	for i := range peerList.Items {
		if peerList.Items[i].Status.SessionState == v1alpha1.BGPPeerSessionStateEstablished {
			established++
		}
	}

	switch {
	case total == 0:
		conditions.Set(fabric, metav1.Condition{
			Type:    evpnv1alpha1.OverlayConvergedCondition,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.NoResourcesReason,
			Message: "No overlay BGP peers created yet",
		})
	case established == total:
		conditions.Set(fabric, metav1.Condition{
			Type:    evpnv1alpha1.OverlayConvergedCondition,
			Status:  metav1.ConditionTrue,
			Reason:  evpnv1alpha1.ConvergedReason,
			Message: fmt.Sprintf("All %d overlay BGP sessions are Established", total),
		})
	default:
		conditions.Set(fabric, metav1.Condition{
			Type:    evpnv1alpha1.OverlayConvergedCondition,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.NotConvergedReason,
			Message: fmt.Sprintf("%d/%d overlay BGP sessions are Established", established, total),
		})
	}
}

func (r *FabricReconciler) finalize(ctx context.Context, fabric *evpnv1alpha1.Fabric) error {
	_ = ctx
	_ = fabric
	return nil
}

const (
	LoopbackRouterID    = 0   // Router-ID and BGP source address, present on all fabric devices
	LoopbackVTEP        = 1   // Primary VTEP address, present on VTEP devices
	LoopbackVTEPAnycast = 2   // Anycast VTEP address, present on VTEP devices (deprecated in favour of ESI)
	LoopbackAnycastRP   = 100 // PIM anycast rendezvous point address, shared across RP devices
)

// reconcileSystemLoopbacks ensures lo0 (Router-ID / BGP source) exists on every fabric device.
func (r *FabricReconciler) reconcileSystemLoopbacks(ctx context.Context, fabric *evpnv1alpha1.Fabric, state *ReconcileState) (ctrl.Result, error) {
	selector, err := metav1.LabelSelectorAsSelector(&fabric.Spec.DeviceSelector)
	if err != nil {
		return ctrl.Result{}, reconcile.TerminalError(fmt.Errorf("invalid deviceSelector: %w", err))
	}
	devices := &v1alpha1.DeviceList{}
	if err := r.List(ctx, devices, client.InNamespace(fabric.Namespace), client.MatchingLabelsSelector{Selector: selector}); err != nil {
		return ctrl.Result{}, fmt.Errorf("listing all fabric devices for system loopbacks: %w", err)
	}
	slices.SortFunc(devices.Items, func(a, b v1alpha1.Device) int { return cmp.Compare(a.Name, b.Name) })
	// Range by index only — list.Items are value types; using the second loop
	// variable would copy the entire struct on each iteration.
	for i := range devices.Items {
		claimName := fmt.Sprintf("%s-%s-lo%d", fabric.Name, devices.Items[i].Name, LoopbackRouterID)
		claim, err := r.reconcileLoopbackClaim(ctx, fabric, claimName)
		if err != nil {
			return ctrl.Result{}, err
		}
		intf, err := r.reconcileLoopbackInterface(ctx, fabric, &devices.Items[i], LoopbackRouterID, claim)
		if err != nil {
			return ctrl.Result{}, err
		}
		if intf != nil {
			state.loopbacks[devices.Items[i].Name] = append(state.loopbacks[devices.Items[i].Name], intf)
		}
	}
	return ctrl.Result{}, nil
}

// reconcileVTEPLoopbacks ensures lo1 (primary VTEP) on every VTEP device and, when
// spec.vtep.anycastVTEP is enabled, one shared lo2 (anycast VTEP) Claim per vtep-group
// value with a per-device Interface referencing that shared Claim. The grouping mirrors
// reconcileAnycastRPLoopbacks: devices carrying the same VTEPGroupLabel value form one
// anycast group and share one IP address. When anycastVTEP is disabled, any previously
// created per-device lo2 Interfaces and Claims are removed by deleteVTEPAnycastLoopback.
func (r *FabricReconciler) reconcileVTEPLoopbacks(ctx context.Context, fabric *evpnv1alpha1.Fabric, state *ReconcileState) (ctrl.Result, error) {
	selector, err := metav1.LabelSelectorAsSelector(&fabric.Spec.VTEP.DeviceSelector)
	if err != nil {
		return ctrl.Result{}, reconcile.TerminalError(fmt.Errorf("invalid vtep deviceSelector: %w", err))
	}
	devices := &v1alpha1.DeviceList{}
	if err := r.List(ctx, devices, client.InNamespace(fabric.Namespace), client.MatchingLabelsSelector{Selector: selector}); err != nil {
		return ctrl.Result{}, fmt.Errorf("listing VTEP devices: %w", err)
	}
	slices.SortFunc(devices.Items, func(a, b v1alpha1.Device) int { return cmp.Compare(a.Name, b.Name) })

	// lo1 — primary VTEP: one Claim and Interface per device, always.
	for i := range devices.Items {
		claimName := fmt.Sprintf("%s-%s-lo%d", fabric.Name, devices.Items[i].Name, LoopbackVTEP)
		claim, err := r.reconcileLoopbackClaim(ctx, fabric, claimName)
		if err != nil {
			return ctrl.Result{}, err
		}
		intf, err := r.reconcileLoopbackInterface(ctx, fabric, &devices.Items[i], LoopbackVTEP, claim)
		if err != nil {
			return ctrl.Result{}, err
		}
		if intf != nil {
			state.loopbacks[devices.Items[i].Name] = append(state.loopbacks[devices.Items[i].Name], intf)
		}
	}

	if !fabric.Spec.VTEP.AnycastVTEP {
		// Disabled path: remove any lo2 Interface (and its Claim) that was previously
		// created per-device. Group-keyed Claims are never deleted (additive only).
		for i := range devices.Items {
			if err := r.deleteVTEPAnycastLoopback(ctx, fabric, devices.Items[i].Name); err != nil {
				return ctrl.Result{}, err
			}
		}
		return ctrl.Result{}, nil
	}

	// lo2 — anycast VTEP: group devices by VTEPGroupLabel value, failing hard if any
	// device is missing the label. Grouping completes before any Claim is allocated, so
	// a missing label aborts without side effects.
	groups := make(map[string][]*v1alpha1.Device)
	for i := range devices.Items {
		groupVal, ok := devices.Items[i].Labels[evpnv1alpha1.VTEPGroupLabel]
		if !ok {
			r.Recorder.Eventf(fabric, nil, "Warning", evpnv1alpha1.MissingVTEPGroupLabelReason, "Reconcile",
				"VTEP device %q is missing required label %s", devices.Items[i].Name, evpnv1alpha1.VTEPGroupLabel)
			return ctrl.Result{}, reconcile.TerminalError(fmt.Errorf("vtep device %q is missing required label %s",
				devices.Items[i].Name, evpnv1alpha1.VTEPGroupLabel))
		}
		groups[groupVal] = append(groups[groupVal], &devices.Items[i])
	}
	// Sort group keys for deterministic Claim allocation order.
	groupKeys := slices.Collect(maps.Keys(groups))
	slices.Sort(groupKeys)

	for _, groupVal := range groupKeys {
		claimName := fmt.Sprintf("%s-%s-lo%d", fabric.Name, groupVal, LoopbackVTEPAnycast)
		claim, err := r.reconcileLoopbackClaim(ctx, fabric, claimName)
		if err != nil {
			return ctrl.Result{}, err
		}
		for _, device := range groups[groupVal] {
			intf, err := r.reconcileLoopbackInterface(ctx, fabric, device, LoopbackVTEPAnycast, claim)
			if err != nil {
				return ctrl.Result{}, err
			}
			if intf != nil {
				state.loopbacks[device.Name] = append(state.loopbacks[device.Name], intf)
			}
		}
	}
	return ctrl.Result{}, nil
}

// deleteVTEPAnycastLoopback removes the lo2 Interface and Claim for a VTEP device.
func (r *FabricReconciler) deleteVTEPAnycastLoopback(ctx context.Context, fabric *evpnv1alpha1.Fabric, deviceName string) error {
	name := fmt.Sprintf("%s-%s-lo%d", fabric.Name, deviceName, LoopbackVTEPAnycast)
	intf := &v1alpha1.Interface{Name: name, Namespace: fabric.Namespace}
	if err := r.Delete(ctx, intf); err != nil {
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("deleting anycast VTEP interface %s: %w", name, err)
		}
	} else {
		r.Recorder.Eventf(fabric, nil, "Normal", "InterfaceDeleted", "Reconcile", "Deleted anycast VTEP interface %s", name)
	}
	claim := &poolv1alpha1.Claim{Name: name, Namespace: fabric.Namespace}
	if err := r.Delete(ctx, claim); err != nil {
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("deleting anycast VTEP claim %s: %w", name, err)
		}
	} else {
		r.Recorder.Eventf(fabric, nil, "Normal", "ClaimDeleted", "Reconcile", "Deleted anycast VTEP claim %s", name)
	}
	return nil
}

// reconcileAnycastRPLoopbacks ensures lo100 (PIM anycast RP) exists on RP devices.
// One claim is allocated per AnycastRendezvousPoint group; all RP devices in the group
// share that single address.
func (r *FabricReconciler) reconcileAnycastRPLoopbacks(ctx context.Context, fabric *evpnv1alpha1.Fabric, state *ReconcileState) (ctrl.Result, error) {
	if fabric.Spec.BUM.PIM == nil {
		return ctrl.Result{}, nil
	}
	for _, rp := range fabric.Spec.BUM.PIM.AnycastRendezvousPoints {
		claimName := fmt.Sprintf("%s-%s-lo%d", fabric.Name, rp.Name, LoopbackAnycastRP)
		claim, err := r.reconcileLoopbackClaim(ctx, fabric, claimName)
		if err != nil {
			return ctrl.Result{}, err
		}
		selector, err := metav1.LabelSelectorAsSelector(&rp.DeviceSelector)
		if err != nil {
			return ctrl.Result{}, reconcile.TerminalError(fmt.Errorf("invalid anycast rendezvous-point deviceSelector %q: %w", rp.Name, err))
		}
		devices := &v1alpha1.DeviceList{}
		if err := r.List(ctx, devices, client.InNamespace(fabric.Namespace), client.MatchingLabelsSelector{Selector: selector}); err != nil {
			return ctrl.Result{}, fmt.Errorf("listing RP devices for %q: %w", rp.Name, err)
		}
		for i := range devices.Items {
			intf, err := r.reconcileLoopbackInterface(ctx, fabric, &devices.Items[i], LoopbackAnycastRP, claim)
			if err != nil {
				return ctrl.Result{}, err
			}
			if intf != nil {
				state.loopbacks[devices.Items[i].Name] = append(state.loopbacks[devices.Items[i].Name], intf)
			}
		}
	}
	return ctrl.Result{}, nil
}

// reconcileLoopbackClaim ensures a Claim with the given name exists and matches the desired spec.
// Returns the Claim object so callers can pass it directly to reconcileLoopbackInterface.
func (r *FabricReconciler) reconcileLoopbackClaim(ctx context.Context, fabric *evpnv1alpha1.Fabric, claimName string) (*poolv1alpha1.Claim, error) {
	claim := &poolv1alpha1.Claim{
		Name:      claimName,
		Namespace: fabric.Namespace,
	}
	res, err := controllerutil.CreateOrPatch(ctx, r.Client, claim, func() error {
		if claim.Labels == nil {
			claim.Labels = make(map[string]string)
		}
		claim.Labels[evpnv1alpha1.FabricLabel] = fabric.Name
		claim.Spec = poolv1alpha1.ClaimSpec{
			PoolRef: v1alpha1.TypedLocalObjectReference{
				APIVersion: poolv1alpha1.GroupVersion.String(),
				Kind:       "IPAddressPool",
				Name:       fabric.Spec.Loopbacks.IPAddressPoolRef.Name,
			},
		}
		return controllerutil.SetControllerReference(fabric, claim, r.Scheme)
	})
	if err != nil {
		return nil, fmt.Errorf("reconciling claim %s: %w", claimName, err)
	}
	if res == controllerutil.OperationResultCreated {
		r.Recorder.Eventf(fabric, nil, "Normal", "ClaimCreated", "Reconcile", "Created loopback address claim %s", claimName)
	}
	return claim, nil
}

// reconcileLoopbackInterface creates or updates the Interface for a given device loopback
// once its Claim is allocated. Returns nil if the claim is not yet allocated; the Owns() watch
// on Claim will re-enqueue this Fabric when the pool controller updates the claim status.
func (r *FabricReconciler) reconcileLoopbackInterface(ctx context.Context, fabric *evpnv1alpha1.Fabric, device *v1alpha1.Device, loopbackID int, claim *poolv1alpha1.Claim) (*v1alpha1.Interface, error) {
	cond := conditions.Get(claim, poolv1alpha1.AllocatedCondition)
	if cond == nil || cond.Status != metav1.ConditionTrue || claim.Status.Value == "" {
		return nil, nil //nolint:nilnil // claim not yet allocated; Owns() watch will re-enqueue
	}

	prefix, err := v1alpha1.ParsePrefix(claim.Status.Value + "/32")
	if err != nil {
		return nil, reconcile.TerminalError(fmt.Errorf("parsing allocated address %q: %w", claim.Status.Value, err))
	}

	prov, err := provider.LoadProvider[provider.InterfaceProvider](device.Spec.Provider)
	if err != nil {
		reason := v1alpha1.NotImplementedReason
		if _, ok := errors.AsType[provider.NotFoundError](err); ok {
			reason = v1alpha1.ProviderNotFoundReason
		}
		if meta.SetStatusCondition(&device.Status.Conditions, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  reason,
			Message: err.Error(),
		}) {
			return nil, r.Status().Update(ctx, device)
		}
		return nil, nil //nolint:nilnil
	}

	handle, err := prov.LoopbackInterfaceName(loopbackID)
	if err != nil {
		return nil, reconcile.TerminalError(fmt.Errorf("resolving loopback interface name for id %d: %w", loopbackID, err))
	}

	name := fmt.Sprintf("%s-%s-lo%d", fabric.Name, device.Name, loopbackID)
	intf := &v1alpha1.Interface{
		Name:      name,
		Namespace: fabric.Namespace,
	}
	res, err := controllerutil.CreateOrPatch(ctx, r.Client, intf, func() error {
		if intf.Labels == nil {
			intf.Labels = make(map[string]string)
		}
		intf.Labels[evpnv1alpha1.FabricLabel] = fabric.Name
		intf.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: device.Name}
		intf.Spec.Name = handle
		intf.Spec.Type = v1alpha1.InterfaceTypeLoopback
		intf.Spec.AdminState = v1alpha1.AdminStateUp
		switch loopbackID {
		case LoopbackRouterID:
			intf.Spec.Description = "Router-ID, BGP Source"
		case LoopbackVTEP:
			intf.Spec.Description = "Primary VTEP"
		case LoopbackVTEPAnycast:
			intf.Spec.Description = "VTEP Anycast"
		case LoopbackAnycastRP:
			intf.Spec.Description = "Rendezvous Point"
		}
		if intf.Spec.IPv4 == nil {
			intf.Spec.IPv4 = &v1alpha1.InterfaceIPv4{}
		}
		if len(intf.Spec.IPv4.Addresses) == 0 || intf.Spec.IPv4.Addresses[0] != prefix {
			intf.Spec.IPv4.Addresses = []v1alpha1.IPPrefix{prefix}
		}
		return controllerutil.SetOwnerReference(fabric, intf, r.Scheme)
	})
	if err != nil {
		return nil, fmt.Errorf("reconciling interface %s: %w", name, err)
	}
	if res == controllerutil.OperationResultCreated {
		r.Recorder.Eventf(fabric, nil, "Normal", "InterfaceCreated", "Reconcile", "Created loopback interface %s", name)
	}
	return intf, nil
}

// reconcileUnderlayLinks patches pre-existing Interface resources matched by
// spec.underlay.interfaceSelector with MTU 9216 and IPv4 configuration.
// For unnumbered addressing, interfaces borrow the IPv4 address from their device's lo0.
// For numbered addressing, one /31 prefix Claim is allocated per link pair (identified by
// PhysicalInterfaceNeighborLabel); both ends derive their host address from that prefix.
func (r *FabricReconciler) reconcileUnderlayLinks(ctx context.Context, fabric *evpnv1alpha1.Fabric, state *ReconcileState) (ctrl.Result, error) {
	intfSelector, err := metav1.LabelSelectorAsSelector(&fabric.Spec.Underlay.InterfaceSelector)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("invalid underlay interfaceSelector: %w", err)
	}
	interfaces := &v1alpha1.InterfaceList{}
	if err := r.List(ctx, interfaces, client.InNamespace(fabric.Namespace), client.MatchingLabelsSelector{Selector: intfSelector}); err != nil {
		return ctrl.Result{}, fmt.Errorf("listing underlay interfaces: %w", err)
	}
	deviceSelector, err := metav1.LabelSelectorAsSelector(&fabric.Spec.DeviceSelector)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("invalid deviceSelector: %w", err)
	}
	devices := &v1alpha1.DeviceList{}
	if err := r.List(ctx, devices, client.InNamespace(fabric.Namespace), client.MatchingLabelsSelector{Selector: deviceSelector}); err != nil {
		return ctrl.Result{}, fmt.Errorf("listing devices: %w", err)
	}
	deviceSet := sets.New[string]()
	for i := range devices.Items {
		deviceSet.Insert(devices.Items[i].Name)
	}
	for i := range interfaces.Items {
		intf := &interfaces.Items[i]
		if intf.Spec.Type != v1alpha1.InterfaceTypePhysical {
			return ctrl.Result{}, fmt.Errorf("interface %s has type %s, expected %s", intf.Name, intf.Spec.Type, v1alpha1.InterfaceTypePhysical)
		}
		if !deviceSet.Has(intf.Spec.DeviceRef.Name) {
			return ctrl.Result{}, fmt.Errorf("interface %s references device %s which is not part of the fabric", intf.Name, intf.Spec.DeviceRef.Name)
		}
		state.uplinks[intf.Spec.DeviceRef.Name] = append(state.uplinks[intf.Spec.DeviceRef.Name], intf)
		var err error
		switch {
		case fabric.Spec.Underlay.Addressing.Unnumbered:
			err = r.reconcileUnderlayInterfaceUnnumbered(ctx, fabric, intf)
		case fabric.Spec.Underlay.Addressing.IPPrefixPoolRef != nil:
			err = r.reconcileUnderlayInterfaceNumbered(ctx, fabric, intf)
		}
		if err != nil {
			return ctrl.Result{}, err
		}
	}
	return ctrl.Result{}, nil
}

// reconcileUnderlayInterfaceUnnumbered patches the interface to borrow the IPv4 address
// from the device's lo0 interface created by reconcileSystemLoopbacks.
func (r *FabricReconciler) reconcileUnderlayInterfaceUnnumbered(ctx context.Context, fabric *evpnv1alpha1.Fabric, intf *v1alpha1.Interface) error {
	orig := intf.DeepCopy()
	intf.Spec.MTU = 9216
	intf.Spec.IPv4 = &v1alpha1.InterfaceIPv4{
		Unnumbered: &v1alpha1.InterfaceIPv4Unnumbered{
			InterfaceRef: v1alpha1.LocalObjectReference{
				Name: fmt.Sprintf("%s-%s-lo0", fabric.Name, intf.Spec.DeviceRef.Name),
			},
		},
	}
	if equality.Semantic.DeepEqual(orig.Spec, intf.Spec) {
		return nil
	}
	// TODO: switch to server-side apply with field ownership once applyconfiguration generation is available
	if err := r.Patch(ctx, intf, client.MergeFrom(orig)); err != nil {
		return fmt.Errorf("patching underlay interface %s: %w", intf.Name, err)
	}
	return nil
}

// reconcileUnderlayInterfaceNumbered allocates a /31 prefix per link pair via a Claim and
// assigns a host address to this interface. The peer is identified by PhysicalInterfaceNeighborLabel;
// if absent the interface is skipped (link not yet complete). The claim name is derived from
// the two interface names sorted alphabetically so both ends resolve to the same Claim.
// The lexicographically first interface receives addr 0 of the /31; the second receives addr 1.
func (r *FabricReconciler) reconcileUnderlayInterfaceNumbered(ctx context.Context, fabric *evpnv1alpha1.Fabric, intf *v1alpha1.Interface) error {
	peerName, ok := intf.Labels[v1alpha1.PhysicalInterfaceNeighborLabel]
	if !ok {
		ctrl.LoggerFrom(ctx).V(1).Info("Skipping interface without neighbor label", "interface", intf.Name)
		return nil
	}

	// Stable claim name: sort the two interface names so both ends agree.
	a, b := intf.Name, peerName
	claimName := fmt.Sprintf("%s-%s-%s-p2p", fabric.Name, min(a, b), max(a, b))

	claim, err := r.reconcileUnderlayPrefixClaim(ctx, fabric, claimName)
	if err != nil {
		return err
	}

	cond := conditions.Get(claim, poolv1alpha1.AllocatedCondition)
	if cond == nil || cond.Status != metav1.ConditionTrue || claim.Status.Value == "" {
		return nil
	}

	prefix, err := v1alpha1.ParsePrefix(claim.Status.Value)
	if err != nil {
		return reconcile.TerminalError(fmt.Errorf("parsing allocated prefix %q for claim %s: %w", claim.Status.Value, claimName, err))
	}

	// Assign addr 0 to the lex-first interface, addr 1 to the second.
	addr := prefix.Addr()
	if cmp.Compare(intf.Name, peerName) > 0 {
		addr = addr.Next()
	}

	orig := intf.DeepCopy()
	intf.Spec.MTU = 9216
	intf.Spec.IPv4 = &v1alpha1.InterfaceIPv4{
		Addresses: []v1alpha1.IPPrefix{{Prefix: netip.PrefixFrom(addr, prefix.Bits())}},
	}
	if equality.Semantic.DeepEqual(orig.Spec, intf.Spec) {
		return nil
	}
	// TODO: switch to server-side apply with field ownership once applyconfiguration generation is available
	if err := r.Patch(ctx, intf, client.MergeFrom(orig)); err != nil {
		return fmt.Errorf("patching underlay interface %s: %w", intf.Name, err)
	}
	return nil
}

// reconcileUnderlayPrefixClaim ensures a Claim against an IPPrefixPool exists for the given link.
func (r *FabricReconciler) reconcileUnderlayPrefixClaim(ctx context.Context, fabric *evpnv1alpha1.Fabric, claimName string) (*poolv1alpha1.Claim, error) {
	claim := &poolv1alpha1.Claim{
		Name:      claimName,
		Namespace: fabric.Namespace,
	}
	res, err := controllerutil.CreateOrPatch(ctx, r.Client, claim, func() error {
		if claim.Labels == nil {
			claim.Labels = make(map[string]string)
		}
		claim.Labels[evpnv1alpha1.FabricLabel] = fabric.Name
		claim.Spec = poolv1alpha1.ClaimSpec{
			PoolRef: v1alpha1.TypedLocalObjectReference{
				APIVersion: poolv1alpha1.GroupVersion.String(),
				Kind:       "IPPrefixPool",
				Name:       fabric.Spec.Underlay.Addressing.IPPrefixPoolRef.Name,
			},
		}
		return controllerutil.SetControllerReference(fabric, claim, r.Scheme)
	})
	if err != nil {
		return nil, fmt.Errorf("reconciling prefix claim %s: %w", claimName, err)
	}
	if res == controllerutil.OperationResultCreated {
		r.Recorder.Eventf(fabric, nil, "Normal", "ClaimCreated", "Reconcile", "Created underlay prefix claim %s", claimName)
	}
	return claim, nil
}

// reconcileUnderlayIGP materialises the underlay IGP (OSPF or ISIS) as one resource per
// fabric device. Loopbacks and uplinks are read from the reconcileState accumulated by
// earlier phases. Devices whose lo0 is not yet allocated are skipped; the Owns() watch on
// Interface re-enqueues the Fabric once lo0 appears.
func (r *FabricReconciler) reconcileUnderlayIGP(ctx context.Context, fabric *evpnv1alpha1.Fabric, state *ReconcileState) (ctrl.Result, error) {
	selector, err := metav1.LabelSelectorAsSelector(&fabric.Spec.DeviceSelector)
	if err != nil {
		return ctrl.Result{}, reconcile.TerminalError(fmt.Errorf("invalid deviceSelector: %w", err))
	}

	devices := &v1alpha1.DeviceList{}
	if err := r.List(ctx, devices, client.InNamespace(fabric.Namespace), client.MatchingLabelsSelector{Selector: selector}); err != nil {
		return ctrl.Result{}, fmt.Errorf("listing devices: %w", err)
	}

	extraLoopbacks := make(map[string][]*v1alpha1.Interface)
	if fabric.Spec.Underlay.LoopbackSelector != nil {
		loSelector, err := metav1.LabelSelectorAsSelector(fabric.Spec.Underlay.LoopbackSelector)
		if err != nil {
			return ctrl.Result{}, reconcile.TerminalError(fmt.Errorf("invalid loopbackSelector: %w", err))
		}
		matched := &v1alpha1.InterfaceList{}
		if err := r.List(ctx, matched, client.InNamespace(fabric.Namespace), client.MatchingLabelsSelector{Selector: loSelector}); err != nil {
			return ctrl.Result{}, fmt.Errorf("listing underlay loopbacks: %w", err)
		}
		for i := range matched.Items {
			intf := &matched.Items[i]
			if intf.Spec.Type != v1alpha1.InterfaceTypeLoopback || !intf.DeletionTimestamp.IsZero() || !intf.HasIPv4() {
				continue
			}
			extraLoopbacks[intf.Spec.DeviceRef.Name] = append(extraLoopbacks[intf.Spec.DeviceRef.Name], intf)
		}
	}

	for i := range devices.Items {
		device := &devices.Items[i]

		loopbacks := slices.Clone(state.loopbacks[device.Name])
		for _, extra := range extraLoopbacks[device.Name] {
			if !slices.ContainsFunc(loopbacks, func(lo *v1alpha1.Interface) bool { return lo.Name == extra.Name }) {
				loopbacks = append(loopbacks, extra)
			}
		}
		uplinks := slices.Clone(state.uplinks[device.Name])
		slices.SortFunc(loopbacks, func(a, b *v1alpha1.Interface) int { return cmp.Compare(a.Name, b.Name) })
		slices.SortFunc(uplinks, func(a, b *v1alpha1.Interface) int { return cmp.Compare(a.Name, b.Name) })

		lo0Name := fmt.Sprintf("%s-%s-lo%d", fabric.Name, device.Name, LoopbackRouterID)

		idx := slices.IndexFunc(loopbacks, func(intf *v1alpha1.Interface) bool { return intf.Name == lo0Name })
		if idx < 0 {
			ctrl.LoggerFrom(ctx).V(1).Info("Skipping IGP reconciliation: lo0 not yet allocated", "device", device.Name)
			continue
		}

		lo0 := loopbacks[idx]
		if lo0.Spec.IPv4 == nil || len(lo0.Spec.IPv4.Addresses) == 0 {
			return ctrl.Result{}, reconcile.TerminalError(fmt.Errorf("lo0 interface %s has no IPv4 address", lo0Name))
		}

		routerID := lo0.Spec.IPv4.Addresses[0].Addr().String()
		name := fmt.Sprintf("%s-%s-underlay", fabric.Name, device.Name)

		switch fabric.Spec.Underlay.Protocol {
		case evpnv1alpha1.UnderlayProtocolOSPF:
			if err := r.reconcileOSPF(ctx, device, fabric, name, routerID, loopbacks, uplinks); err != nil {
				return ctrl.Result{}, err
			}
		case evpnv1alpha1.UnderlayProtocolISIS:
			if err := r.reconcileISIS(ctx, device, fabric, name, routerID, loopbacks, uplinks); err != nil {
				return ctrl.Result{}, err
			}
		}
	}
	return ctrl.Result{}, nil
}

// reconcileOSPF creates or updates the underlay OSPF resource for a fabric device.
// All loopbacks are placed in area 0.0.0.0 as passive (advertised but no adjacencies);
// uplinks are placed in area 0.0.0.0 as active.
func (r *FabricReconciler) reconcileOSPF(ctx context.Context, device *v1alpha1.Device, fabric *evpnv1alpha1.Fabric, name, routerID string, loopbacks, uplinks []*v1alpha1.Interface) error {
	ospf := &v1alpha1.OSPF{
		Name:      name,
		Namespace: fabric.Namespace,
	}
	res, err := controllerutil.CreateOrPatch(ctx, r.Client, ospf, func() error {
		if ospf.Labels == nil {
			ospf.Labels = make(map[string]string)
		}
		ospf.Labels[evpnv1alpha1.FabricLabel] = fabric.Name
		ospf.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: device.Name}
		ospf.Spec.AdminState = v1alpha1.AdminStateUp
		ospf.Spec.Instance = "UNDERLAY"
		ospf.Spec.RouterID = routerID
		ospf.Spec.LogAdjacencyChanges = new(true)
		ospf.Spec.InterfaceRefs = make([]v1alpha1.OSPFInterface, 0, len(loopbacks)+len(uplinks))
		for _, lo := range loopbacks {
			ospf.Spec.InterfaceRefs = append(ospf.Spec.InterfaceRefs, v1alpha1.OSPFInterface{
				Name:    lo.Name,
				Area:    "0.0.0.0",
				Passive: new(true),
			})
		}
		for _, eth := range uplinks {
			ospf.Spec.InterfaceRefs = append(ospf.Spec.InterfaceRefs, v1alpha1.OSPFInterface{
				Name: eth.Name,
				Area: "0.0.0.0",
			})
		}
		return controllerutil.SetOwnerReference(fabric, ospf, r.Scheme)
	})
	if err != nil {
		return fmt.Errorf("reconciling OSPF %s: %w", name, err)
	}
	if res == controllerutil.OperationResultCreated {
		r.Recorder.Eventf(fabric, nil, "Normal", "OSPFCreated", "Reconcile", "Created underlay OSPF %s", name)
	}
	return nil
}

// reconcileISIS creates or updates the underlay ISIS resource for a fabric device.
// Cisco EVPN-VXLAN guidance: Level2, OverloadBit=OnStartup, AddressFamilies=[IPv4Unicast].
// The NET is derived from the device's lo0 IPv4 (see isisNETFromIPv4).
// ISIS has no per-interface passive flag in the API; loopbacks are simply added to
// InterfaceRefs and rely on the protocol's intrinsic behaviour (no neighbors form on
// loopbacks).
func (r *FabricReconciler) reconcileISIS(ctx context.Context, device *v1alpha1.Device, fabric *evpnv1alpha1.Fabric, name, routerID string, loopbacks, uplinks []*v1alpha1.Interface) error {
	net, err := isisNETFromIPv4(routerID)
	if err != nil {
		return err
	}

	isis := &v1alpha1.ISIS{
		Name:      name,
		Namespace: fabric.Namespace,
	}
	res, err := controllerutil.CreateOrPatch(ctx, r.Client, isis, func() error {
		if isis.Labels == nil {
			isis.Labels = make(map[string]string)
		}
		isis.Labels[evpnv1alpha1.FabricLabel] = fabric.Name
		isis.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: device.Name}
		isis.Spec.AdminState = v1alpha1.AdminStateUp
		isis.Spec.Instance = "UNDERLAY"
		isis.Spec.NetworkEntityTitle = net
		isis.Spec.Type = v1alpha1.ISISLevel2
		isis.Spec.OverloadBit = v1alpha1.OverloadBitOnStartup
		isis.Spec.AddressFamilies = []v1alpha1.AddressFamily{v1alpha1.AddressFamilyIPv4Unicast}
		refs := make([]v1alpha1.LocalObjectReference, 0, len(loopbacks)+len(uplinks))
		for _, lo := range loopbacks {
			refs = append(refs, v1alpha1.LocalObjectReference{Name: lo.Name})
		}
		for _, up := range uplinks {
			refs = append(refs, v1alpha1.LocalObjectReference{Name: up.Name})
		}
		isis.Spec.InterfaceRefs = refs
		return controllerutil.SetOwnerReference(fabric, isis, r.Scheme)
	})
	if err != nil {
		return fmt.Errorf("reconciling ISIS %s: %w", name, err)
	}
	if res == controllerutil.OperationResultCreated {
		r.Recorder.Eventf(fabric, nil, "Normal", "ISISCreated", "Reconcile", "Created underlay ISIS %s", name)
	}
	return nil
}

// isisNETFromIPv4 derives a Network Entity Title from an IPv4 address by zero-padding
// each octet to three digits and regrouping into 4-hex-digit system-ID chunks. For
// example "10.0.0.10" → "010.000.000.010" → "0100.0000.0010" → "49.0001.0100.0000.0010.00".
// Area 49.0001 (private) is conventional for EVPN fabrics.
func isisNETFromIPv4(addr string) (string, error) {
	ip, err := netip.ParseAddr(addr)
	if err != nil || !ip.Is4() {
		return "", fmt.Errorf("invalid IPv4 address %q", addr)
	}
	octets := ip.As4()
	padded := fmt.Sprintf("%03d%03d%03d%03d", octets[0], octets[1], octets[2], octets[3])
	systemID := fmt.Sprintf("%s.%s.%s", padded[0:4], padded[4:8], padded[8:12])
	return fmt.Sprintf("49.0001.%s.00", systemID), nil
}

// reconcileOverlayBGP materialises the iBGP overlay control plane. For each route reflector
// group it creates BGPPeer resources for each directional peering relationship. When
// deviceSelector and clientDeviceSelector resolve to the same set, a full mesh is created;
// otherwise RR-to-client peering is established.
func (r *FabricReconciler) reconcileOverlayBGP(ctx context.Context, fabric *evpnv1alpha1.Fabric, state *ReconcileState) (ctrl.Result, error) {
	if fabric.Spec.Overlay.Protocol != evpnv1alpha1.OverlayProtocolIBGP || fabric.Spec.Overlay.IBGP == nil {
		return ctrl.Result{}, nil
	}

	// Create a BGP instance on every fabric device.
	selector, err := metav1.LabelSelectorAsSelector(&fabric.Spec.DeviceSelector)
	if err != nil {
		return ctrl.Result{}, reconcile.TerminalError(fmt.Errorf("invalid deviceSelector: %w", err))
	}

	devices := &v1alpha1.DeviceList{}
	if err := r.List(ctx, devices, client.InNamespace(fabric.Namespace), client.MatchingLabelsSelector{Selector: selector}); err != nil {
		return ctrl.Result{}, fmt.Errorf("listing devices: %w", err)
	}

	for i := range devices.Items {
		device := &devices.Items[i]
		lo0Name := fmt.Sprintf("%s-%s-lo%d", fabric.Name, device.Name, LoopbackRouterID)

		loopbacks := state.loopbacks[device.Name]
		idx := slices.IndexFunc(loopbacks, func(intf *v1alpha1.Interface) bool { return intf.Name == lo0Name })
		if idx < 0 {
			ctrl.LoggerFrom(ctx).V(1).Info("Skipping BGP reconciliation: lo0 not yet allocated", "device", device.Name)
			continue
		}

		lo0 := loopbacks[idx]
		if lo0.Spec.IPv4 == nil || len(lo0.Spec.IPv4.Addresses) == 0 {
			return ctrl.Result{}, reconcile.TerminalError(fmt.Errorf("lo0 interface %s has no IPv4 address", lo0Name))
		}

		routerID := lo0.Spec.IPv4.Addresses[0].Addr().String()
		name := fmt.Sprintf("%s-%s-overlay", fabric.Name, device.Name)

		if err := r.reconcileBGP(ctx, device, fabric, name, routerID); err != nil {
			return ctrl.Result{}, err
		}
	}

	// Create BGPPeer resources per route reflector group.
	for _, group := range fabric.Spec.Overlay.IBGP.RouteReflectors {
		rrSelector, err := metav1.LabelSelectorAsSelector(&group.DeviceSelector)
		if err != nil {
			return ctrl.Result{}, reconcile.TerminalError(fmt.Errorf("invalid deviceSelector in RR group %q: %w", group.Name, err))
		}
		clientSelector, err := metav1.LabelSelectorAsSelector(&group.ClientDeviceSelector)
		if err != nil {
			return ctrl.Result{}, reconcile.TerminalError(fmt.Errorf("invalid clientDeviceSelector in RR group %q: %w", group.Name, err))
		}

		rrDevices := &v1alpha1.DeviceList{}
		if err := r.List(ctx, rrDevices, client.InNamespace(fabric.Namespace), client.MatchingLabelsSelector{Selector: rrSelector}); err != nil {
			return ctrl.Result{}, fmt.Errorf("listing RR devices for group %q: %w", group.Name, err)
		}
		clientDevices := &v1alpha1.DeviceList{}
		if err := r.List(ctx, clientDevices, client.InNamespace(fabric.Namespace), client.MatchingLabelsSelector{Selector: clientSelector}); err != nil {
			return ctrl.Result{}, fmt.Errorf("listing client devices for group %q: %w", group.Name, err)
		}

		// Determine peering mode: full mesh or RR-to-client.
		rrNames := sets.New[string]()
		for i := range rrDevices.Items {
			rrNames.Insert(rrDevices.Items[i].Name)
		}
		clientNames := sets.New[string]()
		for i := range clientDevices.Items {
			clientNames.Insert(clientDevices.Items[i].Name)
		}

		if rrNames.Equal(clientNames) {
			// Full mesh: every device peers with every other.
			for i := range rrDevices.Items {
				for j := range rrDevices.Items {
					if i == j {
						continue
					}
					if err := r.reconcileBGPPeer(ctx, &rrDevices.Items[i], &rrDevices.Items[j], fabric, state, false); err != nil {
						return ctrl.Result{}, err
					}
				}
			}
		} else {
			// RR-to-client: each RR peers with each client.
			for i := range rrDevices.Items {
				for j := range clientDevices.Items {
					if rrDevices.Items[i].Name == clientDevices.Items[j].Name {
						continue
					}
					if err := r.reconcileBGPPeer(ctx, &rrDevices.Items[i], &clientDevices.Items[j], fabric, state, true); err != nil {
						return ctrl.Result{}, err
					}
					if err := r.reconcileBGPPeer(ctx, &clientDevices.Items[j], &rrDevices.Items[i], fabric, state, false); err != nil {
						return ctrl.Result{}, err
					}
				}
			}
		}
	}
	return ctrl.Result{}, nil
}

// reconcileBGP creates or updates the overlay BGP instance for a fabric device.
func (r *FabricReconciler) reconcileBGP(ctx context.Context, device *v1alpha1.Device, fabric *evpnv1alpha1.Fabric, name, routerID string) error {
	bgp := &v1alpha1.BGP{
		Name:      name,
		Namespace: fabric.Namespace,
	}
	res, err := controllerutil.CreateOrPatch(ctx, r.Client, bgp, func() error {
		if bgp.Labels == nil {
			bgp.Labels = make(map[string]string)
		}
		bgp.Labels[evpnv1alpha1.FabricLabel] = fabric.Name
		bgp.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: device.Name}
		bgp.Spec.AdminState = v1alpha1.AdminStateUp
		bgp.Spec.ASNumber = fabric.Spec.Overlay.IBGP.ASNumber
		bgp.Spec.RouterID = routerID
		// "retain route-target all" is an eBGP-only construct; iBGP route
		// reflectors reflect all EVPN routes regardless of imported RTs.
		l2vpnEvpn := &v1alpha1.BGPL2vpnEvpn{
			Enabled: true,
		}
		if mp := fabric.Spec.Overlay.IBGP.MaximumPaths; mp != nil {
			l2vpnEvpn.Multipath = &v1alpha1.BGPMultipath{
				Enabled: true,
				Ibgp:    &v1alpha1.BGPMultipathIbgp{MaximumPaths: *mp},
			}
		}
		bgp.Spec.AddressFamilies = &v1alpha1.BGPAddressFamilies{
			L2vpnEvpn: l2vpnEvpn,
		}
		return controllerutil.SetOwnerReference(fabric, bgp, r.Scheme)
	})
	if err != nil {
		return fmt.Errorf("reconciling BGP %s: %w", name, err)
	}
	if res == controllerutil.OperationResultCreated {
		r.Recorder.Eventf(fabric, nil, "Normal", "BGPCreated", "Reconcile", "Created overlay BGP %s", name)
	}
	return nil
}

// reconcileBGPPeer creates or updates a directional BGP peer between two fabric devices.
// If rrClient is true, the remote device is marked as a route-reflector client of the local device.
func (r *FabricReconciler) reconcileBGPPeer(ctx context.Context, local, remote *v1alpha1.Device, fabric *evpnv1alpha1.Fabric, state *ReconcileState, rrClient bool) error {
	// Resolve remote lo0 address for the peer address.
	remoteLo0Name := fmt.Sprintf("%s-%s-lo%d", fabric.Name, remote.Name, LoopbackRouterID)
	remoteLoopbacks := state.loopbacks[remote.Name]

	idx := slices.IndexFunc(remoteLoopbacks, func(intf *v1alpha1.Interface) bool { return intf.Name == remoteLo0Name })
	if idx < 0 {
		ctrl.LoggerFrom(ctx).V(1).Info("Skipping BGPPeer: remote lo0 not yet allocated", "local", local.Name, "remote", remote.Name)
		return nil
	}

	remoteLo0 := remoteLoopbacks[idx]
	if remoteLo0.Spec.IPv4 == nil || len(remoteLo0.Spec.IPv4.Addresses) == 0 {
		return reconcile.TerminalError(fmt.Errorf("lo0 interface %s has no IPv4 address", remoteLo0Name))
	}

	peerAddr := remoteLo0.Spec.IPv4.Addresses[0].Addr().String()
	localLo0Name := fmt.Sprintf("%s-%s-lo%d", fabric.Name, local.Name, LoopbackRouterID)
	name := fmt.Sprintf("%s-%s-%s", fabric.Name, local.Name, remote.Name)

	peer := &v1alpha1.BGPPeer{
		Name:      name,
		Namespace: fabric.Namespace,
	}
	res, err := controllerutil.CreateOrPatch(ctx, r.Client, peer, func() error {
		if peer.Labels == nil {
			peer.Labels = make(map[string]string)
		}
		peer.Labels[evpnv1alpha1.FabricLabel] = fabric.Name
		peer.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: local.Name}
		peer.Spec.AdminState = v1alpha1.AdminStateUp
		peer.Spec.BgpRef = v1alpha1.LocalObjectReference{Name: fmt.Sprintf("%s-%s-overlay", fabric.Name, local.Name)}
		peer.Spec.Address = peerAddr
		peer.Spec.ASNumber = fabric.Spec.Overlay.IBGP.ASNumber
		peer.Spec.LocalAddress = &v1alpha1.BGPPeerLocalAddress{
			InterfaceRef: v1alpha1.LocalObjectReference{Name: localLo0Name},
		}
		peer.Spec.AddressFamilies = &v1alpha1.BGPPeerAddressFamilies{
			L2vpnEvpn: &v1alpha1.BGPPeerAddressFamily{
				Enabled:              true,
				SendCommunity:        v1alpha1.BGPCommunityTypeBoth,
				RouteReflectorClient: rrClient,
			},
		}
		return controllerutil.SetOwnerReference(fabric, peer, r.Scheme)
	})
	if err != nil {
		return fmt.Errorf("reconciling BGPPeer %s: %w", name, err)
	}
	if res == controllerutil.OperationResultCreated {
		r.Recorder.Eventf(fabric, nil, "Normal", "BGPPeerCreated", "Reconcile", "Created overlay BGPPeer %s", name)
	}
	return nil
}

// reconcileMulticastPIM creates one PIM resource per device participating in any anycast
// rendezvous point group. RP devices get all member lo0 IPs, including self; client devices
// get a static RP address only.
func (r *FabricReconciler) reconcileMulticastPIM(ctx context.Context, fabric *evpnv1alpha1.Fabric, state *ReconcileState) (ctrl.Result, error) {
	if fabric.Spec.BUM.PIM == nil {
		return ctrl.Result{}, nil
	}

	// Collect per-device PIM config across all RP groups.
	rendezvousPoints := make(map[string][]v1alpha1.RendezvousPoint)
	interfaceRefs := make(map[string][]v1alpha1.PIMInterface)

	for _, rpGroup := range fabric.Spec.BUM.PIM.AnycastRendezvousPoints {
		rpSelector, err := metav1.LabelSelectorAsSelector(&rpGroup.DeviceSelector)
		if err != nil {
			return ctrl.Result{}, reconcile.TerminalError(fmt.Errorf("invalid deviceSelector in RP group %q: %w", rpGroup.Name, err))
		}
		clientSelector, err := metav1.LabelSelectorAsSelector(&rpGroup.ClientDeviceSelector)
		if err != nil {
			return ctrl.Result{}, reconcile.TerminalError(fmt.Errorf("invalid clientDeviceSelector in RP group %q: %w", rpGroup.Name, err))
		}

		rpDevices := &v1alpha1.DeviceList{}
		if err := r.List(ctx, rpDevices, client.InNamespace(fabric.Namespace), client.MatchingLabelsSelector{Selector: rpSelector}); err != nil {
			return ctrl.Result{}, fmt.Errorf("listing RP devices for group %q: %w", rpGroup.Name, err)
		}
		clientDevices := &v1alpha1.DeviceList{}
		if err := r.List(ctx, clientDevices, client.InNamespace(fabric.Namespace), client.MatchingLabelsSelector{Selector: clientSelector}); err != nil {
			return ctrl.Result{}, fmt.Errorf("listing client devices for group %q: %w", rpGroup.Name, err)
		}

		// Resolve the anycast RP IP from the first RP device's lo100.
		if len(rpDevices.Items) == 0 {
			r.Recorder.Eventf(fabric, nil, "Warning", "NoRPDevices", "Reconcile", "No devices matched deviceSelector for RP group %q", rpGroup.Name)
			continue
		}

		lo100Name := fmt.Sprintf("%s-%s-lo%d", fabric.Name, rpDevices.Items[0].Name, LoopbackAnycastRP)
		loopbacks := state.loopbacks[rpDevices.Items[0].Name]

		lo100Idx := slices.IndexFunc(loopbacks, func(intf *v1alpha1.Interface) bool { return intf.Name == lo100Name })
		if lo100Idx < 0 {
			ctrl.LoggerFrom(ctx).V(1).Info("Skipping PIM reconciliation: lo100 not yet allocated", "group", rpGroup.Name)
			continue
		}

		lo100 := loopbacks[lo100Idx]
		if lo100.Spec.IPv4 == nil || len(lo100.Spec.IPv4.Addresses) == 0 {
			return ctrl.Result{}, reconcile.TerminalError(fmt.Errorf("lo100 interface %s has no IPv4 address", lo100Name))
		}

		anycastIP := lo100.Spec.IPv4.Addresses[0].Addr().String()

		// Collect lo0 IPs of all RP devices for anycastAddresses.
		rpLo0Addrs := make([]string, 0, len(rpDevices.Items))
		for i := range rpDevices.Items {
			lo0Name := fmt.Sprintf("%s-%s-lo%d", fabric.Name, rpDevices.Items[i].Name, LoopbackRouterID)
			loopbacks := state.loopbacks[rpDevices.Items[i].Name]

			lo0Idx := slices.IndexFunc(loopbacks, func(intf *v1alpha1.Interface) bool { return intf.Name == lo0Name })
			if lo0Idx < 0 {
				continue
			}

			lo0 := loopbacks[lo0Idx]
			if lo0.Spec.IPv4 == nil || len(lo0.Spec.IPv4.Addresses) == 0 {
				r.Recorder.Eventf(fabric, nil, "Warning", "MissingIPv4", "Reconcile", "lo0 interface %s has no IPv4 address", lo0Name)
				continue
			}

			rpLo0Addrs = append(rpLo0Addrs, lo0.Spec.IPv4.Addresses[0].Addr().String())
		}
		if len(rpLo0Addrs) != len(rpDevices.Items) {
			ctrl.LoggerFrom(ctx).V(1).Info("Skipping PIM reconciliation: RP lo0 addresses not yet allocated", "group", rpGroup.Name)
			continue
		}
		slices.Sort(rpLo0Addrs)

		// Configure RP devices.
		for i := range rpDevices.Items {
			device := &rpDevices.Items[i]

			lo0Name := fmt.Sprintf("%s-%s-lo%d", fabric.Name, device.Name, LoopbackRouterID)
			lo100Name := fmt.Sprintf("%s-%s-lo%d", fabric.Name, device.Name, LoopbackAnycastRP)

			rendezvousPoints[device.Name] = append(rendezvousPoints[device.Name], v1alpha1.RendezvousPoint{
				Address:          anycastIP,
				MulticastGroups:  rpGroup.MulticastGroups,
				AnycastAddresses: rpLo0Addrs,
			})

			// Interface refs for RP: lo0, lo100, uplinks.
			interfaceRefs[device.Name] = append(
				interfaceRefs[device.Name],
				v1alpha1.PIMInterface{Name: lo0Name, Mode: v1alpha1.PIMModeSparse},
				v1alpha1.PIMInterface{Name: lo100Name, Mode: v1alpha1.PIMModeSparse},
			)
			for _, up := range state.uplinks[device.Name] {
				interfaceRefs[device.Name] = append(interfaceRefs[device.Name], v1alpha1.PIMInterface{
					Name: up.Name,
					Mode: v1alpha1.PIMModeSparse,
				})
			}
		}

		// Configure client devices.
		for i := range clientDevices.Items {
			device := &clientDevices.Items[i]

			rendezvousPoints[device.Name] = append(rendezvousPoints[device.Name], v1alpha1.RendezvousPoint{
				Address:         anycastIP,
				MulticastGroups: rpGroup.MulticastGroups,
			})

			// Interface refs for client: lo0, lo1 (VTEP), uplinks.
			lo0Name := fmt.Sprintf("%s-%s-lo%d", fabric.Name, device.Name, LoopbackRouterID)
			lo1Name := fmt.Sprintf("%s-%s-lo%d", fabric.Name, device.Name, LoopbackVTEP)
			interfaceRefs[device.Name] = append(
				interfaceRefs[device.Name],
				v1alpha1.PIMInterface{Name: lo0Name, Mode: v1alpha1.PIMModeSparse},
				v1alpha1.PIMInterface{Name: lo1Name, Mode: v1alpha1.PIMModeSparse},
			)
			for _, up := range state.uplinks[device.Name] {
				interfaceRefs[device.Name] = append(interfaceRefs[device.Name], v1alpha1.PIMInterface{
					Name: up.Name,
					Mode: v1alpha1.PIMModeSparse,
				})
			}
		}
	}

	// Create or update one PIM resource per device.
	for deviceName := range rendezvousPoints {
		if err := r.reconcilePIM(ctx, deviceName, fabric, rendezvousPoints[deviceName], interfaceRefs[deviceName]); err != nil {
			return ctrl.Result{}, err
		}
	}

	return ctrl.Result{}, nil
}

// reconcilePIM creates or updates the PIM resource for a fabric device.
func (r *FabricReconciler) reconcilePIM(ctx context.Context, deviceName string, fabric *evpnv1alpha1.Fabric, rps []v1alpha1.RendezvousPoint, refs []v1alpha1.PIMInterface) error {
	name := fmt.Sprintf("%s-%s-multicast", fabric.Name, deviceName)

	// Deduplicate interface refs (a device in multiple RP groups gets duplicates) and sort.
	seen := sets.New[string]()
	intfRefs := make([]v1alpha1.PIMInterface, 0, len(refs))
	for _, ref := range refs {
		if !seen.Has(ref.Name) {
			seen.Insert(ref.Name)
			intfRefs = append(intfRefs, ref)
		}
	}
	slices.SortFunc(intfRefs, func(a, b v1alpha1.PIMInterface) int { return cmp.Compare(a.Name, b.Name) })

	pim := &v1alpha1.PIM{
		Name:      name,
		Namespace: fabric.Namespace,
	}
	res, err := controllerutil.CreateOrPatch(ctx, r.Client, pim, func() error {
		if pim.Labels == nil {
			pim.Labels = make(map[string]string)
		}
		pim.Labels[evpnv1alpha1.FabricLabel] = fabric.Name
		pim.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: deviceName}
		pim.Spec.AdminState = v1alpha1.AdminStateUp
		pim.Spec.RendezvousPoints = rps
		pim.Spec.InterfaceRefs = intfRefs
		return controllerutil.SetOwnerReference(fabric, pim, r.Scheme)
	})
	if err != nil {
		return fmt.Errorf("reconciling PIM %s: %w", name, err)
	}
	if res == controllerutil.OperationResultCreated {
		r.Recorder.Eventf(fabric, nil, "Normal", "PIMCreated", "Reconcile", "Created multicast PIM %s", name)
	}
	return nil
}

// reconcileVTEPNVE creates one NetworkVirtualizationEdge resource per VTEP device.
// The NVE references lo1 (primary VTEP) as source, and lo2 (anycast VTEP) as anycast
// source when spec.vtep.anycastVTEP is enabled. The lo2 Interface name is per-device
// (<fabric>-<device>-lo2) and resolves to the shared group IP allocated by the
// group-keyed Claim created by reconcileVTEPLoopbacks.
func (r *FabricReconciler) reconcileVTEPNVE(ctx context.Context, fabric *evpnv1alpha1.Fabric, state *ReconcileState) (ctrl.Result, error) {
	selector, err := metav1.LabelSelectorAsSelector(&fabric.Spec.VTEP.DeviceSelector)
	if err != nil {
		return ctrl.Result{}, reconcile.TerminalError(fmt.Errorf("invalid vtep deviceSelector: %w", err))
	}

	devices := &v1alpha1.DeviceList{}
	if err := r.List(ctx, devices, client.InNamespace(fabric.Namespace), client.MatchingLabelsSelector{Selector: selector}); err != nil {
		return ctrl.Result{}, fmt.Errorf("listing VTEP devices: %w", err)
	}

	// Global Layer 2 BUM mcast-group for VTEP NVEs; set only when BUM is Multicast
	// (API validation guarantees the field is present in that case).
	var l2Group *v1alpha1.IPPrefix
	if fabric.Spec.BUM.Type == evpnv1alpha1.BUMTypeMulticast {
		l2Group = fabric.Spec.BUM.DefaultMulticastGroup
	}

	for i := range devices.Items {
		device := &devices.Items[i]

		lo1Name := fmt.Sprintf("%s-%s-lo%d", fabric.Name, device.Name, LoopbackVTEP)
		lo2Name := fmt.Sprintf("%s-%s-lo%d", fabric.Name, device.Name, LoopbackVTEPAnycast)

		// Skip if lo1 is not yet allocated.
		loopbacks := state.loopbacks[device.Name]
		if !slices.ContainsFunc(loopbacks, func(intf *v1alpha1.Interface) bool { return intf.Name == lo1Name }) {
			ctrl.LoggerFrom(ctx).V(1).Info("Skipping NVE reconciliation: lo1 not yet allocated", "device", device.Name)
			continue
		}

		if err := r.reconcileNVE(ctx, device, fabric, lo1Name, lo2Name, l2Group); err != nil {
			return ctrl.Result{}, err
		}
	}
	return ctrl.Result{}, nil
}

// reconcileNVE creates or updates the NetworkVirtualizationEdge resource for a VTEP device.
func (r *FabricReconciler) reconcileNVE(ctx context.Context, device *v1alpha1.Device, fabric *evpnv1alpha1.Fabric, lo1Name, lo2Name string, l2Group *v1alpha1.IPPrefix) error {
	name := fmt.Sprintf("%s-%s-nve", fabric.Name, device.Name)

	nve := &v1alpha1.NetworkVirtualizationEdge{
		Name:      name,
		Namespace: fabric.Namespace,
	}
	res, err := controllerutil.CreateOrPatch(ctx, r.Client, nve, func() error {
		if nve.Labels == nil {
			nve.Labels = make(map[string]string)
		}
		nve.Labels[evpnv1alpha1.FabricLabel] = fabric.Name
		nve.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: device.Name}
		nve.Spec.AdminState = v1alpha1.AdminStateUp
		nve.Spec.HostReachability = v1alpha1.HostReachabilityTypeBGP
		nve.Spec.SuppressARP = false
		nve.Spec.SourceInterfaceRef = v1alpha1.LocalObjectReference{Name: lo1Name}
		if fabric.Spec.VTEP.AnycastVTEP {
			nve.Spec.AnycastSourceInterfaceRef = &v1alpha1.LocalObjectReference{Name: lo2Name}
		} else {
			nve.Spec.AnycastSourceInterfaceRef = nil
		}
		// Explicit nil self-corrects when BUM leaves Multicast.
		nve.Spec.MulticastGroups = nil
		if l2Group != nil {
			nve.Spec.MulticastGroups = &v1alpha1.MulticastGroups{L2: l2Group}
		}
		if fabric.Spec.VTEP.AnycastGateway != nil {
			nve.Spec.AnycastGateway = &v1alpha1.AnycastGateway{
				VirtualMAC: fabric.Spec.VTEP.AnycastGateway.VirtualMAC,
			}
		}
		return controllerutil.SetOwnerReference(fabric, nve, r.Scheme)
	})
	if err != nil {
		return fmt.Errorf("reconciling NVE %s: %w", name, err)
	}
	if res == controllerutil.OperationResultCreated {
		r.Recorder.Eventf(fabric, nil, "Normal", "NVECreated", "Reconcile", "Created NVE %s", name)
	}
	return nil
}

// devicesToFabrics is a [handler.MapFunc] that enqueues all Fabrics whose
// spec.deviceSelector matches the labels of the changed Device.
func (r *FabricReconciler) devicesToFabrics(ctx context.Context, obj client.Object) []ctrl.Request {
	device, ok := obj.(*v1alpha1.Device)
	if !ok {
		panic(fmt.Sprintf("Expected a Device but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx)

	fabricList := &evpnv1alpha1.FabricList{}
	if err := r.List(ctx, fabricList, client.InNamespace(device.Namespace)); err != nil {
		log.Error(err, "Failed to list Fabrics")
		return nil
	}

	var requests []ctrl.Request
	for _, fabric := range fabricList.Items {
		selector, err := metav1.LabelSelectorAsSelector(&fabric.Spec.DeviceSelector)
		if err != nil {
			log.Error(err, "Failed to parse deviceSelector", "fabric", fabric.Name)
			continue
		}
		if selector.Matches(labels.Set(device.Labels)) {
			log.V(2).Info("Enqueuing Fabric for reconciliation", "fabric", fabric.Name)
			requests = append(requests, ctrl.Request{
				NamespacedName: client.ObjectKeyFromObject(&fabric),
			})
		}
	}
	return requests
}

// interfacesToFabrics is a [handler.MapFunc] that enqueues all Fabrics whose
// spec.underlay.interfaceSelector matches the labels of the changed Interface.
func (r *FabricReconciler) interfacesToFabrics(ctx context.Context, obj client.Object) []ctrl.Request {
	intf, ok := obj.(*v1alpha1.Interface)
	if !ok {
		panic(fmt.Sprintf("Expected an Interface but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx)

	fabricList := &evpnv1alpha1.FabricList{}
	if err := r.List(ctx, fabricList, client.InNamespace(intf.Namespace)); err != nil {
		log.Error(err, "Failed to list Fabrics")
		return nil
	}

	var requests []ctrl.Request
	for i := range fabricList.Items {
		fabric := &fabricList.Items[i]
		matched := false
		if selector, err := metav1.LabelSelectorAsSelector(&fabric.Spec.Underlay.InterfaceSelector); err != nil {
			log.Error(err, "Failed to parse underlay interfaceSelector", "fabric", fabric.Name)
		} else if selector.Matches(labels.Set(intf.Labels)) {
			matched = true
		}
		if !matched && intf.Spec.Type == v1alpha1.InterfaceTypeLoopback && fabric.Spec.Underlay.LoopbackSelector != nil {
			if loSelector, err := metav1.LabelSelectorAsSelector(fabric.Spec.Underlay.LoopbackSelector); err != nil {
				log.Error(err, "Failed to parse underlay loopbackSelector", "fabric", fabric.Name)
			} else if loSelector.Matches(labels.Set(intf.Labels)) {
				matched = true
			}
		}
		if matched {
			log.V(2).Info("Enqueuing Fabric for reconciliation", "fabric", fabric.Name)
			requests = append(requests, ctrl.Request{
				NamespacedName: client.ObjectKeyFromObject(fabric),
			})
		}
	}
	return requests
}
