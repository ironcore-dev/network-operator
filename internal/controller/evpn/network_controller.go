// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package evpn

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	kerrors "k8s.io/apimachinery/pkg/util/errors"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/tools/events"
	"k8s.io/klog/v2"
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
	overlayv1alpha1 "github.com/ironcore-dev/network-operator/api/overlay/v1alpha1"
	poolv1alpha1 "github.com/ironcore-dev/network-operator/api/pool/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/conditions"
)

// NetworkReconciler reconciles a Network object.
type NetworkReconciler struct {
	client.Client
	Scheme *runtime.Scheme

	// WatchFilterValue is the label value used to filter events prior to reconciliation.
	WatchFilterValue string

	// Recorder is used to record events for the controller.
	// More info: https://book.kubebuilder.io/reference/raising-events
	Recorder events.EventRecorder
}

// +kubebuilder:rbac:groups=overlay.wireapi.dev,resources=networks,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=overlay.wireapi.dev,resources=networks/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=overlay.wireapi.dev,resources=networks/finalizers,verbs=update
// +kubebuilder:rbac:groups=overlay.wireapi.dev,resources=networkattachments,verbs=get;list;watch
// +kubebuilder:rbac:groups=evpn.wireapi.dev,resources=fabrics,verbs=get;list;watch
// +kubebuilder:rbac:groups=evpn.wireapi.dev,resources=interconnects,verbs=get;list;watch
// +kubebuilder:rbac:groups=pool.wireapi.dev,resources=claims,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=wireapi.dev,resources=devices,verbs=get;list;watch
// +kubebuilder:rbac:groups=wireapi.dev,resources=interfaces,verbs=get;list;watch
// +kubebuilder:rbac:groups=wireapi.dev,resources=vlans,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=wireapi.dev,resources=evpninstances,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=nx.cisco.wireapi.dev,resources=evpninstanceconfigs,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.24.1/pkg/reconcile
func (r *NetworkReconciler) Reconcile(ctx context.Context, req ctrl.Request) (_ ctrl.Result, reterr error) {
	log := ctrl.LoggerFrom(ctx)
	log.Info("Reconciling resource")

	net := new(overlayv1alpha1.Network)
	if err := r.Get(ctx, req.NamespacedName, net); err != nil {
		if apierrors.IsNotFound(err) {
			log.Info("Resource not found. Ignoring since object must be deleted")
			return ctrl.Result{}, nil
		}
		log.Error(err, "Failed to get resource")
		return ctrl.Result{}, err
	}

	if !net.DeletionTimestamp.IsZero() {
		if controllerutil.ContainsFinalizer(net, evpnv1alpha1.FinalizerName) {
			complete, err := r.finalize(ctx, net)
			if err != nil {
				log.Error(err, "Failed to finalize resource")
				return ctrl.Result{}, err
			}
			if !complete {
				return ctrl.Result{}, nil
			}
			controllerutil.RemoveFinalizer(net, evpnv1alpha1.FinalizerName)
			if err := r.Update(ctx, net); err != nil {
				log.Error(err, "Failed to remove finalizer from resource")
				return ctrl.Result{}, err
			}
		}
		log.Info("Resource is being deleted, skipping reconciliation")
		return ctrl.Result{}, nil
	}

	// More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/finalizers
	if !controllerutil.ContainsFinalizer(net, evpnv1alpha1.FinalizerName) {
		controllerutil.AddFinalizer(net, evpnv1alpha1.FinalizerName)
		if err := r.Update(ctx, net); err != nil {
			return ctrl.Result{}, fmt.Errorf("add Network finalizer: %w", err)
		}
		log.Info("Added finalizer to resource")
		return ctrl.Result{}, nil
	}

	orig := net.DeepCopy()
	if conditions.InitializeConditions(net, v1alpha1.ReadyCondition) {
		log.V(1).Info("Initializing status conditions")
		return ctrl.Result{}, r.Status().Update(ctx, net)
	}

	defer func() {
		if !equality.Semantic.DeepEqual(orig.Status, net.Status) {
			// Pass obj.DeepCopy() to avoid Patch() modifying obj and interfering with metadata update below
			if err := r.Status().Patch(ctx, net.DeepCopy(), client.MergeFrom(orig)); err != nil {
				log.Error(err, "Failed to update status")
				reterr = kerrors.NewAggregate([]error{reterr, err})
			}
		}
		if !equality.Semantic.DeepEqual(orig.ObjectMeta, net.ObjectMeta) {
			if err := r.Patch(ctx, net, client.MergeFrom(orig)); err != nil {
				log.Error(err, "Failed to update resource metadata")
				reterr = kerrors.NewAggregate([]error{reterr, err})
			}
		}
	}()

	if err := r.reconcile(ctx, net); err != nil {
		log.Error(err, "Failed to reconcile resource")
		return ctrl.Result{}, err
	}

	return ctrl.Result{}, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *NetworkReconciler) SetupWithManager(ctx context.Context, mgr ctrl.Manager) error {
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
		For(&overlayv1alpha1.Network{}).
		Named("evpn-network").
		WithEventFilter(filter).
		Owns(&v1alpha1.VLAN{}).
		Owns(&v1alpha1.EVPNInstance{}).
		Owns(&nxv1alpha1.EVPNInstanceConfig{}).
		// Watches enqueues Networks when attachments resolve their forwarding context or start deletion.
		Watches(
			&overlayv1alpha1.NetworkAttachment{},
			handler.EnqueueRequestsFromMapFunc(r.networkAttachmentToNetworks),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					oldNA := e.ObjectOld.(*overlayv1alpha1.NetworkAttachment)
					newNA := e.ObjectNew.(*overlayv1alpha1.NetworkAttachment)
					return !equality.Semantic.DeepEqual(oldNA.Status.ForwardingContextRefs, newNA.Status.ForwardingContextRefs) ||
						!equality.Semantic.DeepEqual(oldNA.DeletionTimestamp, newNA.DeletionTimestamp) ||
						!equality.Semantic.DeepEqual(oldNA.Status.Interfaces, newNA.Status.Interfaces)
				},
				GenericFunc: func(event.GenericEvent) bool {
					return false
				},
			}),
		).
		// Claims are mapped to their Network via labels, and site Claims wake stretched Networks.
		Watches(
			&poolv1alpha1.Claim{},
			handler.EnqueueRequestsFromMapFunc(r.claimToNetworks),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					oldClaim := e.ObjectOld.(*poolv1alpha1.Claim)
					newClaim := e.ObjectNew.(*poolv1alpha1.Claim)
					return !equality.Semantic.DeepEqual(oldClaim.Status, newClaim.Status) ||
						!equality.Semantic.DeepEqual(oldClaim.DeletionTimestamp, newClaim.DeletionTimestamp) ||
						oldClaim.Labels[evpnv1alpha1.InterconnectLabel] != newClaim.Labels[evpnv1alpha1.InterconnectLabel]
				},
				GenericFunc: func(event.GenericEvent) bool {
					return false
				},
			}),
		).
		// Watches enqueues Networks as their EVPNInstances finish cleanup or conflicting EVIs are deleted.
		Watches(
			&v1alpha1.EVPNInstance{},
			handler.EnqueueRequestsFromMapFunc(r.evpnInstanceToNetworks),
			builder.WithPredicates(predicate.Funcs{
				CreateFunc: func(event.CreateEvent) bool { return false },
				UpdateFunc: func(e event.UpdateEvent) bool {
					return !equality.Semantic.DeepEqual(e.ObjectOld.GetDeletionTimestamp(), e.ObjectNew.GetDeletionTimestamp())
				},
				GenericFunc: func(event.GenericEvent) bool { return false },
			}),
		).
		// Watches enqueues Networks when a VLAN is deleted so Networks blocked on ResourceConflict recover.
		Watches(
			&v1alpha1.VLAN{},
			handler.EnqueueRequestsFromMapFunc(r.allNetworksInNamespace),
			builder.WithPredicates(predicate.Funcs{
				CreateFunc:  func(event.CreateEvent) bool { return false },
				UpdateFunc:  func(event.UpdateEvent) bool { return false },
				GenericFunc: func(event.GenericEvent) bool { return false },
			}),
		).
		// Watches enqueues Networks when Interconnect membership, readiness, or deletion state changes.
		Watches(
			&evpnv1alpha1.Interconnect{},
			handler.EnqueueRequestsFromMapFunc(r.allNetworksInNamespace),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					oldIC := e.ObjectOld.(*evpnv1alpha1.Interconnect)
					newIC := e.ObjectNew.(*evpnv1alpha1.Interconnect)
					return oldIC.Generation != newIC.Generation ||
						conditions.IsReady(oldIC) != conditions.IsReady(newIC) ||
						deletionStarted(oldIC, newIC)
				},
				GenericFunc: func(event.GenericEvent) bool { return false },
			}),
		).
		// Watches enqueues Networks when Fabric iBGP settings change or Fabrics appear/disappear.
		Watches(
			&evpnv1alpha1.Fabric{},
			handler.EnqueueRequestsFromMapFunc(r.allNetworksInNamespace),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					oldFabric := e.ObjectOld.(*evpnv1alpha1.Fabric)
					newFabric := e.ObjectNew.(*evpnv1alpha1.Fabric)
					return !equality.Semantic.DeepEqual(oldFabric.Spec.Overlay.IBGP, newFabric.Spec.Overlay.IBGP) ||
						deletionStarted(oldFabric, newFabric)
				},
				GenericFunc: func(event.GenericEvent) bool { return false },
			}),
		).
		// Watches enqueues Networks when a BGW Device starts terminating or changes provider.
		Watches(
			&v1alpha1.Device{},
			handler.EnqueueRequestsFromMapFunc(r.allNetworksInNamespace),
			builder.WithPredicates(predicate.Funcs{
				CreateFunc: func(event.CreateEvent) bool { return false },
				UpdateFunc: func(e event.UpdateEvent) bool {
					oldDev := e.ObjectOld.(*v1alpha1.Device)
					newDev := e.ObjectNew.(*v1alpha1.Device)
					return oldDev.Spec.Provider != newDev.Spec.Provider || deletionStarted(oldDev, newDev)
				},
				GenericFunc: func(event.GenericEvent) bool { return false },
			}),
		).
		Complete(r)
}

func (r *NetworkReconciler) reconcile(ctx context.Context, net *overlayv1alpha1.Network) error {
	// Network realization currently supports only EVPN; revisit dispatch when another forwarding mechanism is added.
	attachments := &overlayv1alpha1.NetworkAttachmentList{}
	if err := r.List(ctx, attachments, client.InNamespace(net.Namespace), client.MatchingFields{networkAttachmentNetworkRefKey: net.Name}); err != nil {
		return fmt.Errorf("list network attachments for network %q: %w", net.Name, err)
	}

	var activeAttachments []*overlayv1alpha1.NetworkAttachment
	var attachedRefs []v1alpha1.TypedLocalObjectReference
	for i := range attachments.Items {
		if attachments.Items[i].DeletionTimestamp.IsZero() {
			activeAttachments = append(activeAttachments, &attachments.Items[i])
			attachedRefs = append(attachedRefs, attachments.Items[i].Status.ForwardingContextRefs...)
		}
	}

	// A VNI pinned via the DangerouslySetVNILabel bypasses pool allocation and is used directly;
	// otherwise the VNI is allocated from the Fabrics' pool via a Claim. The route target is
	// auto-derived from the VNI in both cases. The webhook enforces label immutability
	// and rejects pinned-VNI conflicts visible at validation time.
	_, hasVNILabel := net.Labels[evpnv1alpha1.DangerouslySetVNILabel]

	claim := &poolv1alpha1.Claim{
		Name:      "vni-" + hash(net),
		Namespace: net.Namespace,
	}

	refs := slices.Clone(attachedRefs)
	if !hasVNILabel {
		err := r.Get(ctx, client.ObjectKeyFromObject(claim), claim)
		if err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("get VNI claim %q: %w", claim.Name, err)
		}
		if err == nil && len(refs) == 0 {
			for _, owner := range claim.OwnerReferences {
				if owner.APIVersion == evpnv1alpha1.GroupVersion.String() && owner.Kind == "Fabric" {
					refs = append(refs, v1alpha1.TypedLocalObjectReference{APIVersion: owner.APIVersion, Kind: owner.Kind, Name: owner.Name})
				}
			}
			if len(refs) == 0 {
				conditions.Set(net, metav1.Condition{
					Type:    v1alpha1.ReadyCondition,
					Status:  metav1.ConditionFalse,
					Reason:  evpnv1alpha1.FabricResolutionFailedReason,
					Message: fmt.Sprintf("VNI claim %q has no Fabric owner", claim.Name),
				})
				return nil
			}
		}
	}

	if len(refs) == 0 {
		if _, err := r.pruneBGWResources(ctx, net, nil); err != nil {
			return err
		}
		conditions.Set(net, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  v1alpha1.WaitingForDependenciesReason,
			Message: "Waiting for NetworkAttachments to resolve a forwarding context",
		})
		return nil
	}

	fabrics, err := collectFabrics(ctx, r.Client, net.Namespace, refs)
	if err != nil {
		return err
	}
	if len(fabrics) == 0 {
		conditions.Set(net, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.FabricResolutionFailedReason,
			Message: "Referenced Fabrics not found",
		})
		return nil
	}

	var allocatedClaim *poolv1alpha1.Claim
	if !hasVNILabel {
		allocatedClaim, err = resolveVNIClaim(ctx, r.Client, net, v1alpha1.ReadyCondition, fabrics, claim, map[string]string{
			evpnv1alpha1.NetworkLabel: net.Name,
		})
		if err != nil {
			return err
		}
		if allocatedClaim == nil {
			return nil
		}
	}

	var attachedFabrics []*evpnv1alpha1.Fabric
	if len(attachedRefs) > 0 {
		attachedFabrics, err = collectFabrics(ctx, r.Client, net.Namespace, attachedRefs)
		if err != nil {
			return err
		}
	}

	// Pure L2 Networks spanning multiple Fabrics are automatically extended onto participating BGWs.
	if net.Spec.RoutingDomainRef != nil || len(attachedFabrics) <= 1 {
		if _, err := r.pruneBGWResources(ctx, net, nil); err != nil {
			return err
		}
	} else {
		done, err := r.reconcileBGWExtension(ctx, net, activeAttachments, attachedFabrics, allocatedClaim)
		if err != nil || !done {
			return err
		}
	}

	conditions.Set(net, metav1.Condition{
		Type:    v1alpha1.ReadyCondition,
		Status:  metav1.ConditionTrue,
		Reason:  v1alpha1.ReadyReason,
		Message: "Network is ready",
	})

	return nil
}

// reconcileBGWExtension extends a stretched pure-L2 Network onto every BGW member of each involved
// Fabric's Interconnect. It returns (true, nil) when BGW realization succeeded (or no active
// Interconnect applies to the involved Fabrics), and (false, err) when waiting or failed after
// setting the Ready condition.
func (r *NetworkReconciler) reconcileBGWExtension(
	ctx context.Context,
	net *overlayv1alpha1.Network,
	activeAttachments []*overlayv1alpha1.NetworkAttachment,
	attachedFabrics []*evpnv1alpha1.Fabric,
	vniClaim *poolv1alpha1.Claim,
) (bool, error) {
	icByFabric, hasAnyInterconnect, err := r.resolveInterconnectsForFabrics(ctx, net.Namespace, attachedFabrics)
	if err != nil {
		return false, err
	}
	if !hasAnyInterconnect {
		if _, err := r.pruneBGWResources(ctx, net, nil); err != nil {
			return false, err
		}
		return true, nil
	}

	var waiting []string
	for _, fabric := range attachedFabrics {
		ic := icByFabric[fabric.Name]
		switch {
		case ic == nil:
			waiting = append(waiting, fmt.Sprintf("Fabric %q has no active Interconnect", fabric.Name))
		case !conditions.IsReady(ic):
			waiting = append(waiting, fmt.Sprintf("Interconnect %q for Fabric %q is not Ready", ic.Name, fabric.Name))
		}
	}
	if len(waiting) > 0 {
		// Prune bricks belonging to terminating/absent Interconnects while preserving bricks on active
		// Interconnects that are transiently unready.
		activeDevices, err := r.collectInterconnectDevices(ctx, net.Namespace, icByFabric)
		if err != nil {
			return false, err
		}
		if _, err := r.pruneBGWResources(ctx, net, activeDevices); err != nil {
			return false, err
		}
		conditions.Set(net, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  v1alpha1.WaitingForDependenciesReason,
			Message: "Waiting for Interconnects: " + strings.Join(waiting, "; "),
		})
		return false, nil
	}

	vlanID, ok, err := resolveStretchedVLAN(net, activeAttachments)
	if err != nil || !ok {
		return false, err
	}

	bgwDevices, bgwFabrics, ok, err := r.resolveBGWMembers(ctx, net, attachedFabrics, icByFabric)
	if err != nil || !ok {
		return false, err
	}

	var vni uint64
	var routeTargets map[string]string
	if vniLabel, hasVNILabel := net.Labels[evpnv1alpha1.DangerouslySetVNILabel]; hasVNILabel {
		vni, routeTargets, err = computeVNIRouteTargetFromLabel(net, v1alpha1.ReadyCondition, bgwFabrics, vniLabel)
	} else {
		vni, routeTargets, err = computeVNIRouteTargetFromClaim(net, v1alpha1.ReadyCondition, bgwFabrics, vniClaim)
	}
	if err != nil {
		return false, fmt.Errorf("compute BGW VNI route target: %w", err)
	}

	if err := r.validateBGWEncapsulationConflicts(ctx, net, bgwDevices, vlanID, vni); err != nil {
		return false, err
	}

	for _, devName := range slices.Sorted(maps.Keys(bgwDevices)) {
		dev := bgwDevices[devName]
		fabric := bgwFabrics[devName]
		prefix := "network-" + hash(net, dev)

		vlan := &v1alpha1.VLAN{Name: prefix + "-vlan", Namespace: net.Namespace}
		if _, err := controllerutil.CreateOrPatch(ctx, r.Client, vlan, func() error {
			if vlan.Labels == nil {
				vlan.Labels = make(map[string]string)
			}
			vlan.Labels[evpnv1alpha1.NetworkLabel] = net.Name
			vlan.Labels[evpnv1alpha1.FabricLabel] = fabric.Name
			vlan.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: dev.Name}
			vlan.Spec.ID = int16(vlanID) // #nosec G115 -- NetworkAttachment limits VLAN IDs to 1..4094.
			vlan.Spec.AdminState = v1alpha1.AdminStateUp
			return controllerutil.SetControllerReference(net, vlan, r.Scheme)
		}); err != nil {
			return false, fmt.Errorf("reconcile BGW VLAN %q on device %q: %w", vlan.Name, dev.Name, err)
		}

		var providerConfigRef *v1alpha1.TypedLocalObjectReference
		if dev.Spec.Provider == nxv1alpha1.GroupVersion.Group {
			cfg := &nxv1alpha1.EVPNInstanceConfig{Name: prefix + "-evi", Namespace: net.Namespace}
			if _, err := controllerutil.CreateOrPatch(ctx, r.Client, cfg, func() error {
				if cfg.Labels == nil {
					cfg.Labels = make(map[string]string)
				}
				cfg.Labels[evpnv1alpha1.NetworkLabel] = net.Name
				cfg.Labels[evpnv1alpha1.FabricLabel] = fabric.Name
				cfg.Spec.MultisiteIngressReplication = nxv1alpha1.MultisiteIngReplEnabled
				return controllerutil.SetControllerReference(net, cfg, r.Scheme)
			}); err != nil {
				return false, fmt.Errorf("reconcile BGW EVPNInstanceConfig %q on device %q: %w", cfg.Name, dev.Name, err)
			}
			providerConfigRef = &v1alpha1.TypedLocalObjectReference{
				APIVersion: nxv1alpha1.GroupVersion.String(),
				Kind:       "EVPNInstanceConfig",
				Name:       cfg.Name,
			}
		}

		evi := &v1alpha1.EVPNInstance{Name: prefix + "-evi", Namespace: net.Namespace}
		if _, err := controllerutil.CreateOrPatch(ctx, r.Client, evi, func() error {
			if evi.Labels == nil {
				evi.Labels = make(map[string]string)
			}
			evi.Labels[evpnv1alpha1.NetworkLabel] = net.Name
			evi.Labels[evpnv1alpha1.FabricLabel] = fabric.Name
			evi.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: dev.Name}
			evi.Spec.ProviderConfigRef = providerConfigRef
			evi.Spec.VNI = int32(vni) // #nosec G115 -- VNI validation bounds the value to int32.
			evi.Spec.Type = v1alpha1.EVPNInstanceTypeBridged
			evi.Spec.RouteDistinguisher = v1alpha1.RouteDistinguisherAuto
			evi.Spec.RouteTargets = []v1alpha1.EVPNRouteTarget{{Value: routeTargets[devName], Action: v1alpha1.RouteTargetActionBoth}}
			evi.Spec.VLANRef = &v1alpha1.LocalObjectReference{Name: vlan.Name}
			evi.Spec.SuppressARP = nil
			return controllerutil.SetControllerReference(net, evi, r.Scheme)
		}); err != nil {
			return false, fmt.Errorf("reconcile BGW EVPNInstance %q on device %q: %w", evi.Name, dev.Name, err)
		}
	}

	if _, err := r.pruneBGWResources(ctx, net, bgwDevices); err != nil {
		return false, err
	}

	return true, nil
}

// resolveInterconnectsForFabrics maps each involved Fabric to its active (non-terminating) Interconnect
// using the authoritative <fabric>-site-id Claim, and also detects active Interconnects whose members
// target an involved Fabric before acquiring their site Claim.
func (r *NetworkReconciler) resolveInterconnectsForFabrics(
	ctx context.Context,
	namespace string,
	attachedFabrics []*evpnv1alpha1.Fabric,
) (map[string]*evpnv1alpha1.Interconnect, bool, error) {
	interconnects := &evpnv1alpha1.InterconnectList{}
	if err := r.List(ctx, interconnects, client.InNamespace(namespace)); err != nil {
		return nil, false, fmt.Errorf("list interconnects: %w", err)
	}

	activeICs := make(map[string]*evpnv1alpha1.Interconnect, len(interconnects.Items))
	for i := range interconnects.Items {
		ic := &interconnects.Items[i]
		if ic.DeletionTimestamp.IsZero() {
			activeICs[ic.Name] = ic
		}
	}
	if len(activeICs) == 0 {
		return nil, false, nil
	}

	icByFabric := make(map[string]*evpnv1alpha1.Interconnect, len(attachedFabrics))
	boundICs := sets.New[string]()
	attachedNames := sets.New[string]()
	for _, fabric := range attachedFabrics {
		attachedNames.Insert(fabric.Name)
		siteClaim := &poolv1alpha1.Claim{}
		if err := r.Get(ctx, client.ObjectKey{Namespace: namespace, Name: fabric.Name + siteClaimSuffix}, siteClaim); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return nil, false, fmt.Errorf("get site claim for fabric %q: %w", fabric.Name, err)
		}
		if !siteClaim.DeletionTimestamp.IsZero() {
			continue
		}
		holder := siteClaim.Labels[evpnv1alpha1.InterconnectLabel]
		if ic, ok := activeICs[holder]; ok {
			icByFabric[fabric.Name] = ic
			boundICs.Insert(ic.Name)
		}
	}

	hasAny := len(icByFabric) > 0
	if len(boundICs) < len(activeICs) && len(icByFabric) < len(attachedFabrics) {
		fabricList := &evpnv1alpha1.FabricList{}
		if err := r.List(ctx, fabricList, client.InNamespace(namespace)); err != nil {
			return nil, false, fmt.Errorf("list fabrics: %w", err)
		}
		allActiveFabrics := make([]evpnv1alpha1.Fabric, 0, len(fabricList.Items))
		for i := range fabricList.Items {
			if fabricList.Items[i].DeletionTimestamp.IsZero() {
				allActiveFabrics = append(allActiveFabrics, fabricList.Items[i])
			}
		}
		for _, icName := range slices.Sorted(maps.Keys(activeICs)) {
			if boundICs.Has(icName) {
				continue
			}
			ic := activeICs[icName]
			devs, err := r.collectInterconnectDevices(ctx, namespace, map[string]*evpnv1alpha1.Interconnect{icName: ic})
			if err != nil {
				return nil, false, err
			}
			if len(devs) == 0 {
				continue
			}
			selected, err := selectFabrics(devs, allActiveFabrics)
			if err != nil {
				continue
			}
			unique := uniqueFabrics(selected)
			if len(unique) == 1 && attachedNames.Has(unique[0].Name) {
				hasAny = true
				if _, exists := icByFabric[unique[0].Name]; !exists {
					icByFabric[unique[0].Name] = ic
				}
			}
		}
	}

	return icByFabric, hasAny, nil
}

// collectInterconnectDevices best-effort resolves all existing member Devices referenced by the given Interconnects.
func (r *NetworkReconciler) collectInterconnectDevices(
	ctx context.Context,
	namespace string,
	icByFabric map[string]*evpnv1alpha1.Interconnect,
) (map[string]*v1alpha1.Device, error) {
	devices := make(map[string]*v1alpha1.Device)
	for _, fabricName := range slices.Sorted(maps.Keys(icByFabric)) {
		ic := icByFabric[fabricName]
		if ic == nil {
			continue
		}
		for i := range ic.Spec.InterfaceRefs {
			intf := &v1alpha1.Interface{}
			if err := r.Get(ctx, client.ObjectKey{Namespace: namespace, Name: ic.Spec.InterfaceRefs[i].Name}, intf); err != nil {
				if apierrors.IsNotFound(err) {
					continue
				}
				return nil, fmt.Errorf("get DCI interface %q for interconnect %q: %w", ic.Spec.InterfaceRefs[i].Name, ic.Name, err)
			}
			devName := intf.Spec.DeviceRef.Name
			if _, seen := devices[devName]; seen {
				continue
			}
			dev := &v1alpha1.Device{}
			if err := r.Get(ctx, client.ObjectKey{Namespace: namespace, Name: devName}, dev); err != nil {
				if apierrors.IsNotFound(err) {
					continue
				}
				return nil, fmt.Errorf("get device %q for interconnect %q: %w", devName, ic.Name, err)
			}
			if dev.DeletionTimestamp.IsZero() {
				devices[devName] = dev
			}
		}
	}
	return devices, nil
}

func resolveStretchedVLAN(net *overlayv1alpha1.Network, activeAttachments []*overlayv1alpha1.NetworkAttachment) (int32, bool, error) {
	vlanIDs := sets.New[int32]()
	for _, na := range activeAttachments {
		if na.Spec.Encapsulation.Type != overlayv1alpha1.EncapsulationTypeVLAN {
			msg := fmt.Sprintf("NetworkAttachment %q uses unsupported encapsulation type %q", na.Name, na.Spec.Encapsulation.Type)
			conditions.Set(net, metav1.Condition{
				Type:    v1alpha1.ReadyCondition,
				Status:  metav1.ConditionFalse,
				Reason:  v1alpha1.NotImplementedReason,
				Message: msg,
			})
			return 0, false, reconcile.TerminalError(errors.New(msg))
		}
		vlanIDs.Insert(na.Spec.Encapsulation.ID)
	}
	if vlanIDs.Len() == 0 {
		conditions.Set(net, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  v1alpha1.WaitingForDependenciesReason,
			Message: "Waiting for NetworkAttachments to declare VLAN encapsulation",
		})
		return 0, false, nil
	}
	sorted := slices.Sorted(maps.Keys(vlanIDs))
	if len(sorted) > 1 {
		parts := make([]string, len(sorted))
		for i, id := range sorted {
			parts[i] = strconv.FormatInt(int64(id), 10)
		}
		msg := fmt.Sprintf("NetworkAttachments for stretched Network %q specify conflicting VLAN IDs (%s); all attachments must use the same VLAN ID", net.Name, strings.Join(parts, ", "))
		conditions.Set(net, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.EncapsulationConflictReason,
			Message: msg,
		})
		return 0, false, reconcile.TerminalError(errors.New(msg))
	}
	return sorted[0], true, nil
}

func (r *NetworkReconciler) resolveBGWMembers(
	ctx context.Context,
	net *overlayv1alpha1.Network,
	attachedFabrics []*evpnv1alpha1.Fabric,
	icByFabric map[string]*evpnv1alpha1.Interconnect,
) (map[string]*v1alpha1.Device, map[string]*evpnv1alpha1.Fabric, bool, error) {
	bgwDevices := make(map[string]*v1alpha1.Device)
	bgwFabrics := make(map[string]*evpnv1alpha1.Fabric)
	for _, fabric := range attachedFabrics {
		if fabric.Spec.Overlay.IBGP == nil {
			msg := fmt.Sprintf("Fabric %q has no iBGP configuration", fabric.Name)
			conditions.Set(net, metav1.Condition{
				Type:    v1alpha1.ReadyCondition,
				Status:  metav1.ConditionFalse,
				Reason:  evpnv1alpha1.UnsupportedASNumberReason,
				Message: msg,
			})
			return nil, nil, false, reconcile.TerminalError(errors.New(msg))
		}
		ic := icByFabric[fabric.Name]
		for i := range ic.Spec.InterfaceRefs {
			refName := ic.Spec.InterfaceRefs[i].Name
			intf := &v1alpha1.Interface{}
			if err := r.Get(ctx, client.ObjectKey{Namespace: net.Namespace, Name: refName}, intf); err != nil {
				if apierrors.IsNotFound(err) {
					conditions.Set(net, metav1.Condition{
						Type:    v1alpha1.ReadyCondition,
						Status:  metav1.ConditionFalse,
						Reason:  v1alpha1.WaitingForDependenciesReason,
						Message: fmt.Sprintf("DCI Interface %q for Interconnect %q not found", refName, ic.Name),
					})
					return nil, nil, false, nil
				}
				return nil, nil, false, fmt.Errorf("get DCI interface %q for interconnect %q: %w", refName, ic.Name, err)
			}
			devName := intf.Spec.DeviceRef.Name
			if _, seen := bgwDevices[devName]; seen {
				continue
			}
			dev := &v1alpha1.Device{}
			if err := r.Get(ctx, client.ObjectKey{Namespace: net.Namespace, Name: devName}, dev); err != nil {
				if apierrors.IsNotFound(err) {
					conditions.Set(net, metav1.Condition{
						Type:    v1alpha1.ReadyCondition,
						Status:  metav1.ConditionFalse,
						Reason:  v1alpha1.WaitingForDependenciesReason,
						Message: fmt.Sprintf("BGW Device %q for Interconnect %q not found", devName, ic.Name),
					})
					return nil, nil, false, nil
				}
				return nil, nil, false, fmt.Errorf("get BGW device %q for interconnect %q: %w", devName, ic.Name, err)
			}
			if !dev.DeletionTimestamp.IsZero() {
				conditions.Set(net, metav1.Condition{
					Type:    v1alpha1.ReadyCondition,
					Status:  metav1.ConditionFalse,
					Reason:  v1alpha1.WaitingForDependenciesReason,
					Message: fmt.Sprintf("BGW Device %q for Interconnect %q is terminating", dev.Name, ic.Name),
				})
				return nil, nil, false, nil
			}
			bgwDevices[devName] = dev
			bgwFabrics[devName] = fabric
		}
	}
	return bgwDevices, bgwFabrics, true, nil
}

func (r *NetworkReconciler) validateBGWEncapsulationConflicts(
	ctx context.Context,
	net *overlayv1alpha1.Network,
	bgwDevices map[string]*v1alpha1.Device,
	vlanID int32,
	vni uint64,
) error {
	var errs []error
	for _, devName := range slices.Sorted(maps.Keys(bgwDevices)) {
		vlans := &v1alpha1.VLANList{}
		if err := r.List(ctx, vlans, client.InNamespace(net.Namespace), client.MatchingFields{v1alpha1.DeviceRefIndexKey: devName}); err != nil {
			return fmt.Errorf("list VLANs on BGW device %q: %w", devName, err)
		}
		targetVLANs := sets.New[string]()
		for i := range vlans.Items {
			vlan := &vlans.Items[i]
			if int32(vlan.Spec.ID) != vlanID {
				continue
			}
			targetVLANs.Insert(vlan.Name)
			if !metav1.IsControlledBy(vlan, net) {
				errs = append(errs, fmt.Errorf("VLAN %q already provides VLAN %d on BGW device %q", vlan.Name, vlanID, devName))
			}
		}

		evis := &v1alpha1.EVPNInstanceList{}
		if err := r.List(ctx, evis, client.InNamespace(net.Namespace), client.MatchingFields{v1alpha1.DeviceRefIndexKey: devName}); err != nil {
			return fmt.Errorf("list EVPN instances on BGW device %q: %w", devName, err)
		}
		for i := range evis.Items {
			evi := &evis.Items[i]
			if metav1.IsControlledBy(evi, net) {
				continue
			}
			if evi.Spec.VNI == int32(vni) { // #nosec G115 -- VNI validation bounds the value to int32.
				errs = append(errs, fmt.Errorf("EVPN instance %q already provides VNI %d on BGW device %q", evi.Name, vni, devName))
				continue
			}
			if evi.Spec.VLANRef != nil && targetVLANs.Has(evi.Spec.VLANRef.Name) {
				errs = append(errs, fmt.Errorf("EVPN instance %q already references VLAN %q on BGW device %q", evi.Name, evi.Spec.VLANRef.Name, devName))
			}
		}
	}
	if len(errs) > 0 {
		err := kerrors.NewAggregate(errs)
		conditions.Set(net, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.ResourceConflictReason,
			Message: err.Error(),
		})
		return reconcile.TerminalError(err)
	}
	return nil
}

// pruneBGWResources deletes Network-owned BGW bricks for devices not in desiredDevices (or all
// Network-owned BGW bricks when desiredDevices is nil) in dependency order: EVPNInstances first,
// keeping referenced VLANs and EVPNInstanceConfigs until every referencing EVPNInstance is gone.
func (r *NetworkReconciler) pruneBGWResources(ctx context.Context, net *overlayv1alpha1.Network, desiredDevices map[string]*v1alpha1.Device) (bool, error) {
	inNS := client.InNamespace(net.Namespace)
	matchLabel := client.MatchingLabels{evpnv1alpha1.NetworkLabel: net.Name}

	keepVLANs := sets.New[string]()
	keepConfigs := sets.New[string]()
	desiredConfigs := sets.New[string]()
	for _, dev := range desiredDevices {
		if dev.Spec.Provider == nxv1alpha1.GroupVersion.Group {
			desiredConfigs.Insert("network-" + hash(net, dev) + "-evi")
		}
	}

	remaining := false

	evis := &v1alpha1.EVPNInstanceList{}
	if err := r.List(ctx, evis, inNS, matchLabel); err != nil {
		return false, fmt.Errorf("list BGW EVPNInstances for network %q: %w", net.Name, err)
	}
	for i := range evis.Items {
		evi := &evis.Items[i]
		if !metav1.IsControlledBy(evi, net) {
			continue
		}
		if evi.Spec.VLANRef != nil {
			keepVLANs.Insert(evi.Spec.VLANRef.Name)
		}
		if evi.Spec.ProviderConfigRef != nil && evi.Spec.ProviderConfigRef.Kind == "EVPNInstanceConfig" {
			keepConfigs.Insert(evi.Spec.ProviderConfigRef.Name)
		}
		if dev, ok := desiredDevices[evi.Spec.DeviceRef.Name]; ok && evi.Name == "network-"+hash(net, dev)+"-evi" {
			continue
		}
		remaining = true
		if evi.DeletionTimestamp.IsZero() {
			if err := client.IgnoreNotFound(r.Delete(ctx, evi)); err != nil {
				return false, fmt.Errorf("delete stale BGW EVPNInstance %q: %w", evi.Name, err)
			}
		}
	}

	vlans := &v1alpha1.VLANList{}
	if err := r.List(ctx, vlans, inNS, matchLabel); err != nil {
		return false, fmt.Errorf("list BGW VLANs for network %q: %w", net.Name, err)
	}
	for i := range vlans.Items {
		vlan := &vlans.Items[i]
		if !metav1.IsControlledBy(vlan, net) {
			continue
		}
		if dev, ok := desiredDevices[vlan.Spec.DeviceRef.Name]; ok && vlan.Name == "network-"+hash(net, dev)+"-vlan" {
			continue
		}
		remaining = true
		if keepVLANs.Has(vlan.Name) {
			continue
		}
		if vlan.DeletionTimestamp.IsZero() {
			if err := client.IgnoreNotFound(r.Delete(ctx, vlan)); err != nil {
				return false, fmt.Errorf("delete stale BGW VLAN %q: %w", vlan.Name, err)
			}
		}
	}

	cfgs := &nxv1alpha1.EVPNInstanceConfigList{}
	if err := r.List(ctx, cfgs, inNS, matchLabel); err != nil {
		return false, fmt.Errorf("list BGW EVPNInstanceConfigs for network %q: %w", net.Name, err)
	}
	for i := range cfgs.Items {
		cfg := &cfgs.Items[i]
		if !metav1.IsControlledBy(cfg, net) {
			continue
		}
		if desiredConfigs.Has(cfg.Name) {
			continue
		}
		remaining = true
		if keepConfigs.Has(cfg.Name) {
			continue
		}
		if cfg.DeletionTimestamp.IsZero() {
			if err := client.IgnoreNotFound(r.Delete(ctx, cfg)); err != nil {
				return false, fmt.Errorf("delete stale BGW EVPNInstanceConfig %q: %w", cfg.Name, err)
			}
		}
	}

	return remaining, nil
}

func (r *NetworkReconciler) finalize(ctx context.Context, net *overlayv1alpha1.Network) (complete bool, err error) {
	log := ctrl.LoggerFrom(ctx)
	remaining, err := r.pruneBGWResources(ctx, net, nil)
	if err != nil {
		return false, err
	}
	attachments := &overlayv1alpha1.NetworkAttachmentList{}
	if err := r.List(ctx, attachments, client.InNamespace(net.Namespace), client.MatchingFields{networkAttachmentNetworkRefKey: net.Name}); err != nil {
		return false, fmt.Errorf("list network attachments for network %q: %w", net.Name, err)
	}
	for i := range attachments.Items {
		if len(attachments.Items[i].Status.Interfaces) > 0 {
			log.Info("Waiting for NetworkAttachment Interface membership cleanup", "attachment", attachments.Items[i].Name)
			return false, nil
		}
	}
	evis := &v1alpha1.EVPNInstanceList{}
	if err := r.List(ctx, evis, client.InNamespace(net.Namespace), client.MatchingLabels{evpnv1alpha1.NetworkLabel: net.Name}); err != nil {
		return false, fmt.Errorf("list EVPN instances for network %q: %w", net.Name, err)
	}
	if len(evis.Items) > 0 {
		log.Info("Waiting for Network EVPNInstances to be deleted", "count", len(evis.Items))
		return false, nil
	}
	if remaining {
		log.Info("Waiting for BGW VLANs and EVPNInstanceConfigs to be deleted")
		return false, nil
	}
	claim := &poolv1alpha1.Claim{Name: "vni-" + hash(net), Namespace: net.Namespace}
	// Claim finalization releases the allocation asynchronously after deletion is requested.
	if err := client.IgnoreNotFound(r.Delete(ctx, claim)); err != nil {
		return false, fmt.Errorf("delete VNI claim %q: %w", claim.Name, err)
	}
	return true, nil
}

// evpnInstanceToNetworks enqueues the Network associated with an EVPNInstance, and on deletion
// enqueues all Networks in the namespace so Networks blocked on ResourceConflict can recover.
func (r *NetworkReconciler) evpnInstanceToNetworks(ctx context.Context, obj client.Object) []ctrl.Request {
	evi, ok := obj.(*v1alpha1.EVPNInstance)
	if !ok {
		panic(fmt.Sprintf("Expected an EVPNInstance but got a %T", obj))
	}
	if err := r.Get(ctx, client.ObjectKeyFromObject(evi), &v1alpha1.EVPNInstance{}); apierrors.IsNotFound(err) {
		return r.allNetworksInNamespace(ctx, evi)
	}
	name := evi.Labels[evpnv1alpha1.NetworkLabel]
	if name == "" {
		return nil
	}
	ctrl.LoggerFrom(ctx, "EVPNInstance", klog.KObj(evi)).V(2).Info("Enqueuing Network for reconciliation", "name", name, "namespace", evi.Namespace)
	return []ctrl.Request{{Namespace: evi.Namespace, Name: name}}
}

// networkAttachmentToNetworks is a [handler.MapFunc] that enqueues
// the Network referenced by the changed NetworkAttachment.
func (r *NetworkReconciler) networkAttachmentToNetworks(ctx context.Context, obj client.Object) []ctrl.Request {
	na, ok := obj.(*overlayv1alpha1.NetworkAttachment)
	if !ok {
		panic(fmt.Sprintf("Expected a NetworkAttachment but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx, "NetworkAttachment", klog.KObj(na))
	log.V(2).Info("Enqueuing Network for reconciliation", "name", na.Spec.NetworkRef.Name, "namespace", na.Namespace)
	return []ctrl.Request{{Namespace: na.Namespace, Name: na.Spec.NetworkRef.Name}}
}

// claimToNetworks is a [handler.MapFunc] that enqueues the Network associated with a VNI Claim,
// or all Networks in the namespace when an Interconnect site reservation Claim changes.
func (r *NetworkReconciler) claimToNetworks(ctx context.Context, obj client.Object) []ctrl.Request {
	claim, ok := obj.(*poolv1alpha1.Claim)
	if !ok {
		panic(fmt.Sprintf("Expected a Claim but got a %T", obj))
	}

	if name := claim.Labels[evpnv1alpha1.NetworkLabel]; name != "" {
		log := ctrl.LoggerFrom(ctx, "Claim", klog.KObj(claim))
		log.V(2).Info("Enqueuing Network for reconciliation", "name", name, "namespace", claim.Namespace)
		return []ctrl.Request{{Namespace: claim.Namespace, Name: name}}
	}
	if claim.Labels[evpnv1alpha1.InterconnectLabel] != "" || strings.HasSuffix(claim.Name, siteClaimSuffix) {
		return r.allNetworksInNamespace(ctx, claim)
	}
	return nil
}

func (r *NetworkReconciler) allNetworksInNamespace(ctx context.Context, obj client.Object) []ctrl.Request {
	list := &overlayv1alpha1.NetworkList{}
	if err := r.List(ctx, list, client.InNamespace(obj.GetNamespace())); err != nil {
		ctrl.LoggerFrom(ctx).Error(err, "Failed to list Networks")
		return nil
	}
	requests := make([]ctrl.Request, 0, len(list.Items))
	for i := range list.Items {
		requests = append(requests, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(&list.Items[i])})
	}
	return requests
}
