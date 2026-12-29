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
// +kubebuilder:rbac:groups=pool.wireapi.dev,resources=claims,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=nx.cisco.wireapi.dev,resources=vpcdomains,verbs=get;list;watch
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

type interconnectState struct {
	fabric        *evpnv1alpha1.Fabric
	site          *poolv1alpha1.Claim
	devices       map[string]*v1alpha1.Device
	dciInterfaces map[string][]*v1alpha1.Interface
	fabInterfaces map[string][]*v1alpha1.Interface
	lo0           map[string]*v1alpha1.Interface
	bgps          map[string]*v1alpha1.BGP
	siteID        int64
	anycastVIP    v1alpha1.IPPrefix
	loopbacks     map[string]*v1alpha1.Interface
	conditionsSet sets.Set[string]
}

func newInterconnectState() *interconnectState {
	return &interconnectState{
		devices:       make(map[string]*v1alpha1.Device),
		dciInterfaces: make(map[string][]*v1alpha1.Interface),
		fabInterfaces: make(map[string][]*v1alpha1.Interface),
		lo0:           make(map[string]*v1alpha1.Interface),
		bgps:          make(map[string]*v1alpha1.BGP),
		loopbacks:     make(map[string]*v1alpha1.Interface),
		conditionsSet: sets.New[string](),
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
	defer func() {
		// Transient Kubernetes client errors preserve last observed conditions.
		if reterr != nil && !errors.Is(reterr, reconcile.TerminalError(nil)) {
			return
		}
		conditions.RecomputeReady(ic)
	}()

	ready, err := r.reconcileMembers(ctx, ic, state)
	if err != nil || !ready {
		return err
	}

	if err := r.deleteStaleResources(ctx, ic, state.devices); err != nil {
		return err
	}

	if err := r.reconcileSiteID(ic, state); err != nil {
		return err
	}

	if err := r.reconcileLoopbacks(ctx, ic, state); err != nil {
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

func (r *InterconnectReconciler) deleteStaleResources(ctx context.Context, ic *evpnv1alpha1.Interconnect, activeDevices map[string]*v1alpha1.Device) error {
	_, err := r.pruneOwnedResources(ctx, ic, activeDevices)
	return err
}

// pruneOwnedResources deletes owned bricks for devices not in activeDevices (or all
// owned bricks when activeDevices is nil) in dependency tiers, returning whether any
// owned Tier 1/2 bricks still exist.
func (r *InterconnectReconciler) pruneOwnedResources(ctx context.Context, ic *evpnv1alpha1.Interconnect, activeDevices map[string]*v1alpha1.Device) (bool, error) {
	intfs := &v1alpha1.InterfaceList{}
	if err := r.List(ctx, intfs, client.InNamespace(ic.Namespace), client.MatchingLabels{evpnv1alpha1.InterconnectLabel: ic.Name}); err != nil {
		return false, fmt.Errorf("list owned interfaces: %w", err)
	}
	remaining := false
	for i := range intfs.Items {
		intf := &intfs.Items[i]
		if !metav1.IsControlledBy(intf, ic) {
			continue
		}
		if _, active := activeDevices[intf.Spec.DeviceRef.Name]; active {
			continue
		}
		remaining = true
		if intf.DeletionTimestamp.IsZero() {
			if err := client.IgnoreNotFound(r.Delete(ctx, intf)); err != nil {
				return false, fmt.Errorf("delete stale interface %q: %w", intf.Name, err)
			}
		}
	}
	return remaining, nil
}

// finalize releases owned bricks in tiers and finally deletes the label-held Claims
// (VIP first, site lock last) only once no owned Tier 1/2 bricks remain.
func (r *InterconnectReconciler) finalize(ctx context.Context, ic *evpnv1alpha1.Interconnect) (bool, error) {
	remaining, err := r.pruneOwnedResources(ctx, ic, nil)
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
