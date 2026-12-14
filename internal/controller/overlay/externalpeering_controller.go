// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package overlay

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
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

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	overlayv1alpha1 "github.com/ironcore-dev/network-operator/api/overlay/v1alpha1"
	poolv1alpha1 "github.com/ironcore-dev/network-operator/api/pool/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/conditions"
)

const (
	externalPeeringKind        = "ExternalPeering"
	externalPeeringOwnerUIDKey = ".metadata.externalPeeringOwner.uid"
)

// ExternalPeeringReconciler reconciles a ExternalPeering object
type ExternalPeeringReconciler struct {
	client.Client
	Scheme *runtime.Scheme

	// WatchFilterValue is the label value used to filter events prior to reconciliation.
	WatchFilterValue string

	// Recorder is used to record events for the controller.
	// More info: https://book.kubebuilder.io/reference/raising-events
	Recorder events.EventRecorder
}

// +kubebuilder:rbac:groups=overlay.wireapi.dev,resources=externalpeerings,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=overlay.wireapi.dev,resources=externalpeerings/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=overlay.wireapi.dev,resources=externalpeerings/finalizers,verbs=update
// +kubebuilder:rbac:groups=overlay.wireapi.dev,resources=routingdomains,verbs=get;list;watch
// +kubebuilder:rbac:groups=wireapi.dev,resources=devices,verbs=get;list;watch
// +kubebuilder:rbac:groups=wireapi.dev,resources=interfaces,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=wireapi.dev,resources=bgp,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=wireapi.dev,resources=bgppeers,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=wireapi.dev,resources=vrfs,verbs=get;list;watch
// +kubebuilder:rbac:groups=wireapi.dev,resources=prefixsets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=wireapi.dev,resources=communitysets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=wireapi.dev,resources=routingpolicies,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=pool.wireapi.dev,resources=claims,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.24.1/pkg/reconcile
func (r *ExternalPeeringReconciler) Reconcile(ctx context.Context, req ctrl.Request) (_ ctrl.Result, reterr error) {
	log := ctrl.LoggerFrom(ctx)
	log.Info("Reconciling resource")

	p := new(overlayv1alpha1.ExternalPeering)
	if err := r.Get(ctx, req.NamespacedName, p); err != nil {
		if apierrors.IsNotFound(err) {
			log.Info("Resource not found. Ignoring since object must be deleted")
			return ctrl.Result{}, nil
		}
		log.Error(err, "Failed to get resource")
		return ctrl.Result{}, err
	}

	if !p.DeletionTimestamp.IsZero() {
		if controllerutil.ContainsFinalizer(p, overlayv1alpha1.FinalizerName) {
			done, err := r.release(ctx, p, keep{})
			if err != nil {
				log.Error(err, "Failed to finalize resource")
				return ctrl.Result{}, err
			}
			if !done {
				return ctrl.Result{RequeueAfter: time.Second}, nil
			}
			controllerutil.RemoveFinalizer(p, overlayv1alpha1.FinalizerName)
			if err := r.Update(ctx, p); err != nil {
				log.Error(err, "Failed to remove finalizer from resource")
				return ctrl.Result{}, err
			}
		}
		log.Info("Resource is being deleted, skipping reconciliation")
		return ctrl.Result{}, nil
	}

	// More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/finalizers
	if !controllerutil.ContainsFinalizer(p, overlayv1alpha1.FinalizerName) {
		controllerutil.AddFinalizer(p, overlayv1alpha1.FinalizerName)
		if err := r.Update(ctx, p); err != nil {
			log.Error(err, "Failed to add finalizer to resource")
			return ctrl.Result{}, err
		}
		log.Info("Added finalizer to resource")
		return ctrl.Result{}, nil
	}

	orig := p.DeepCopy()
	if conditions.InitializeConditions(p, v1alpha1.ReadyCondition) {
		log.V(1).Info("Initializing status conditions")
		return ctrl.Result{}, r.Status().Update(ctx, p)
	}

	defer func() {
		if !equality.Semantic.DeepEqual(orig.ObjectMeta, p.ObjectMeta) {
			// Pass obj.DeepCopy() to avoid Patch() modifying obj and interfering with status update below
			if err := r.Patch(ctx, p.DeepCopy(), client.MergeFrom(orig)); err != nil {
				log.Error(err, "Failed to update resource metadata")
				reterr = kerrors.NewAggregate([]error{reterr, err})
			}
		}
		if !equality.Semantic.DeepEqual(orig.Status, p.Status) {
			if err := r.Status().Patch(ctx, p, client.MergeFrom(orig)); err != nil {
				log.Error(err, "Failed to update status")
				reterr = kerrors.NewAggregate([]error{reterr, err})
			}
		}
	}()

	if err := r.reconcile(ctx, p); err != nil {
		log.Error(err, "Failed to reconcile resource")
		return ctrl.Result{}, err
	}

	return ctrl.Result{}, nil
}

// controllerOwnerUIDs indexes resources by their controller owner's UID.
func controllerOwnerUIDs(obj client.Object) []string {
	owner := metav1.GetControllerOf(obj)
	if owner == nil {
		return nil
	}
	return []string{string(owner.UID)}
}

// externalPeeringOwnerUIDs indexes resources by all ExternalPeering owners,
// including non-controller owners of shared resources.
func externalPeeringOwnerUIDs(obj client.Object) []string {
	var owners []string
	for _, ref := range obj.GetOwnerReferences() {
		if ref.APIVersion == overlayv1alpha1.GroupVersion.String() && ref.Kind == externalPeeringKind {
			owners = append(owners, string(ref.UID))
		}
	}
	return owners
}

// SetupWithManager sets up the controller with the Manager.
func (r *ExternalPeeringReconciler) SetupWithManager(ctx context.Context, mgr ctrl.Manager) error {
	labelSelector := metav1.LabelSelector{}
	if r.WatchFilterValue != "" {
		labelSelector.MatchLabels = map[string]string{v1alpha1.WatchLabel: r.WatchFilterValue}
	}

	filter, err := predicate.LabelSelectorPredicate(labelSelector)
	if err != nil {
		return fmt.Errorf("failed to create label selector predicate: %w", err)
	}

	for _, obj := range []client.Object{&v1alpha1.BGP{}, &v1alpha1.CommunitySet{}, &poolv1alpha1.Claim{}, &v1alpha1.Interface{}, &v1alpha1.PrefixSet{}, &v1alpha1.RoutingPolicy{}} {
		if err := mgr.GetFieldIndexer().IndexField(ctx, obj, externalPeeringOwnerUIDKey, externalPeeringOwnerUIDs); err != nil {
			return err
		}
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &v1alpha1.BGPPeer{}, v1alpha1.ControllerOwnerUIDKey, controllerOwnerUIDs); err != nil {
		return err
	}

	// changed passes creations, deletions, and updates of the spec or owner references.
	changed := predicate.Or(
		predicate.GenerationChangedPredicate{},
		predicate.Funcs{
			UpdateFunc: func(e event.UpdateEvent) bool {
				return !equality.Semantic.DeepEqual(e.ObjectOld.GetOwnerReferences(), e.ObjectNew.GetOwnerReferences())
			},
		},
	)

	return ctrl.NewControllerManagedBy(mgr).
		For(&overlayv1alpha1.ExternalPeering{}).
		// Watches enqueues ExternalPeerings when their Claim is created, deleted, or its allocation status
		// or owner references change.
		Watches(
			&poolv1alpha1.Claim{},
			handler.EnqueueRequestsFromMapFunc(r.claimToExternalPeerings),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					oldClaim := e.ObjectOld.(*poolv1alpha1.Claim)
					newClaim := e.ObjectNew.(*poolv1alpha1.Claim)
					return !equality.Semantic.DeepEqual(oldClaim.Status, newClaim.Status) ||
						!equality.Semantic.DeepEqual(oldClaim.OwnerReferences, newClaim.OwnerReferences)
				},
				GenericFunc: func(event.GenericEvent) bool { return false },
			}),
		).
		// Watches enqueues ExternalPeerings when their Interface is created, deleted, or its spec or
		// owner references change.
		Watches(
			&v1alpha1.Interface{},
			handler.EnqueueRequestsFromMapFunc(r.interfaceToExternalPeerings),
			builder.WithPredicates(changed),
		).
		// Watches enqueues ExternalPeerings when their BGP instance, or the default BGP instance
		// of a selected Device, is created, deleted, or its spec or owner references change.
		Watches(
			&v1alpha1.BGP{},
			handler.EnqueueRequestsFromMapFunc(r.bgpToExternalPeerings),
			builder.WithPredicates(changed),
		).
		Owns(&v1alpha1.BGPPeer{}).
		// RoutingPolicy/PrefixSet/CommunitySet carry non-controlling owner references
		// (they may be shared across ExternalPeerings), so Owns() would not re-enqueue.
		// Watch them explicitly and enqueue every owning ExternalPeering on change.
		Watches(
			&v1alpha1.RoutingPolicy{},
			handler.EnqueueRequestForOwner(mgr.GetScheme(), mgr.GetRESTMapper(), &overlayv1alpha1.ExternalPeering{}),
			builder.WithPredicates(changed),
		).
		Watches(
			&v1alpha1.PrefixSet{},
			handler.EnqueueRequestForOwner(mgr.GetScheme(), mgr.GetRESTMapper(), &overlayv1alpha1.ExternalPeering{}),
			builder.WithPredicates(changed),
		).
		Watches(
			&v1alpha1.CommunitySet{},
			handler.EnqueueRequestForOwner(mgr.GetScheme(), mgr.GetRESTMapper(), &overlayv1alpha1.ExternalPeering{}),
			builder.WithPredicates(changed),
		).
		Watches(
			&v1alpha1.Device{},
			handler.EnqueueRequestsFromMapFunc(r.devicesToExternalPeerings),
			builder.WithPredicates(predicate.LabelChangedPredicate{}),
		).
		// Watches enqueues ExternalPeerings when their referenced RoutingDomain is created or deleted.
		Watches(
			&overlayv1alpha1.RoutingDomain{},
			handler.EnqueueRequestsFromMapFunc(r.routingDomainToExternalPeerings),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc:  func(event.UpdateEvent) bool { return false },
				GenericFunc: func(event.GenericEvent) bool { return false },
			}),
		).
		// Watches enqueues ExternalPeerings when a VRF owned by their referenced RoutingDomain is created or deleted.
		Watches(
			&v1alpha1.VRF{},
			handler.EnqueueRequestsFromMapFunc(r.vrfToExternalPeerings),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc:  func(event.UpdateEvent) bool { return false },
				GenericFunc: func(event.GenericEvent) bool { return false },
			}),
		).
		Named("overlay-externalpeering").
		WithEventFilter(filter).
		Complete(r)
}

func (r *ExternalPeeringReconciler) reconcile(ctx context.Context, peering *overlayv1alpha1.ExternalPeering) error {
	rd := new(overlayv1alpha1.RoutingDomain)
	if err := r.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: peering.Spec.RoutingDomainRef.Name}, rd); err != nil {
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("get routing domain %q: %w", peering.Spec.RoutingDomainRef.Name, err)
		}
		// The VRFs of the RoutingDomain are gone, so release all resources.
		// The RoutingDomain watch re-enqueues this ExternalPeering once it is created.
		conditions.Set(peering, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  v1alpha1.WaitingForDependenciesReason,
			Message: fmt.Sprintf("RoutingDomain %q not found", peering.Spec.RoutingDomainRef.Name),
		})
		// Deletion and owner reference events of the released resources re-enqueue
		// this ExternalPeering until the release is complete.
		_, err := r.release(ctx, peering, keep{})
		return err
	}

	selector, err := metav1.LabelSelectorAsSelector(&peering.Spec.DeviceSelector)
	if err != nil {
		conditions.Set(peering, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  v1alpha1.ErrorReason,
			Message: fmt.Sprintf("Invalid deviceSelector: %v", err),
		})
		return nil
	}
	devices := &v1alpha1.DeviceList{}
	if err := r.List(ctx, devices, client.InNamespace(peering.Namespace), client.MatchingLabelsSelector{Selector: selector}); err != nil {
		return fmt.Errorf("listing devices: %w", err)
	}

	pending := false
	var errs []error
	// Resources of selected Devices are kept, even if their reconciliation failed, to not tear
	// down their sessions. Policy resources of a Device are only released once its BGPPeer
	// is configured with the policies materialised this pass; until then the Device stays pending.
	k := keep{devices: sets.New[string](), claims: sets.New[string](), policies: sets.New[string](), pending: sets.New[string]()}
	for i := range devices.Items {
		device := &devices.Items[i]
		claimName := "external-peering-" + hash(string(device.UID), peering.Spec.Peering.SourceAddress.Name) + "-lo"
		k.devices.Insert(device.Name)
		k.claims.Insert(claimName)
		k.pending.Insert(device.Name)

		// TODO: Consider caching VRFs per device to avoid repeated API calls.
		vrfs := &v1alpha1.VRFList{}
		if err := r.List(ctx, vrfs, client.InNamespace(rd.Namespace), client.MatchingFields{v1alpha1.DeviceRefIndexKey: device.Name, v1alpha1.ControllerOwnerUIDKey: string(rd.UID)}); err != nil {
			errs = append(errs, fmt.Errorf("list VRFs controlled by RoutingDomain %q on device %q: %w", rd.Name, device.Name, err))
			continue
		}
		if len(vrfs.Items) == 0 {
			// The VRF watch re-enqueues this ExternalPeering once the VRF is created.
			conditions.Set(peering, metav1.Condition{
				Type:    v1alpha1.ReadyCondition,
				Status:  metav1.ConditionFalse,
				Reason:  v1alpha1.WaitingForDependenciesReason,
				Message: fmt.Sprintf("No VRF of RoutingDomain %q found on device %q", rd.Name, device.Name),
			})
			pending = true
			continue
		}
		if len(vrfs.Items) > 1 {
			// The VRF watch re-enqueues this ExternalPeering once a VRF is deleted.
			conditions.Set(peering, metav1.Condition{
				Type:    v1alpha1.ReadyCondition,
				Status:  metav1.ConditionFalse,
				Reason:  v1alpha1.ErrorReason,
				Message: fmt.Sprintf("Multiple VRFs of RoutingDomain %q found on device %q", rd.Name, device.Name),
			})
			pending = true
			continue
		}
		vrf := &vrfs.Items[0]

		claim, err := r.reconcileLoopbackClaim(ctx, peering, claimName)
		if err != nil {
			errs = append(errs, fmt.Errorf("device %q: %w", device.Name, err))
			continue
		}
		intf, err := r.reconcileLoopbackInterface(ctx, peering, device, vrf, peering.Spec.Peering.SourceAddress.Name, claim)
		if err != nil {
			errs = append(errs, fmt.Errorf("device %q: %w", device.Name, err))
			continue
		}
		if intf == nil {
			// Interface not yet ready, skip to the next device.
			pending = true
			continue
		}

		bgp, err := r.reconcileBGP(ctx, peering, device, vrf)
		if err != nil {
			errs = append(errs, fmt.Errorf("device %q: %w", device.Name, err))
			continue
		}
		if bgp == nil {
			pending = true
			continue
		}

		bgpPeerAddressFamilies, err := r.reconcileBGPPeerAddressFamilies(ctx, peering, device, k.policies)
		if err != nil {
			errs = append(errs, fmt.Errorf("device %q: %w", device.Name, err))
			continue
		}
		peer, err := r.reconcileBGPPeer(ctx, peering, device, bgp, bgpPeerAddressFamilies, intf)
		if err != nil {
			errs = append(errs, fmt.Errorf("device %q: %w", device.Name, err))
			continue
		}
		// The BGPPeer controller configures the device only once the referenced RoutingPolicies
		// are ready; until then the device keeps using, and this peering keeps, the previous ones.
		if conditions.IsConfigured(peer) {
			k.pending.Delete(device.Name)
		} else {
			conditions.Set(peering, metav1.Condition{
				Type:    v1alpha1.ReadyCondition,
				Status:  metav1.ConditionFalse,
				Reason:  v1alpha1.WaitingForDependenciesReason,
				Message: fmt.Sprintf("Waiting for BGPPeer %q to be configured on device %q", peer.Name, device.Name),
			})
			pending = true
		}
	}

	// Release everything not in k, e.g. resources of deselected Devices and policies renamed by
	// a template change. Deletion and owner reference events of the released resources
	// re-enqueue this ExternalPeering until the release is complete.
	if _, err := r.release(ctx, peering, k); err != nil {
		errs = append(errs, err)
	}
	if len(errs) > 0 {
		return kerrors.NewAggregate(errs)
	}
	if !pending {
		conditions.Set(peering, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionTrue,
			Reason:  v1alpha1.ReadyReason,
			Message: "External peering realized",
		})
	}
	return nil
}

// reconcileLoopbackClaim ensures a Claim with the given name exists and matches the desired spec.
// Returns the Claim object so callers can pass it directly to reconcileLoopbackInterface.
func (r *ExternalPeeringReconciler) reconcileLoopbackClaim(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, claimName string) (*poolv1alpha1.Claim, error) {
	claim := &poolv1alpha1.Claim{
		Name:      claimName,
		Namespace: peering.Namespace,
	}
	res, err := controllerutil.CreateOrUpdate(ctx, r.Client, claim, func() error {
		if !claim.DeletionTimestamp.IsZero() {
			return fmt.Errorf("claim %q is being deleted", claim.Name)
		}
		// Compare the IPAddressPool references in the owning ExternalPeering specs.
		// Report a conflict if any owner requests a different pool.
		for _, ref := range claim.OwnerReferences {
			if ref.APIVersion != overlayv1alpha1.GroupVersion.String() || ref.Kind != externalPeeringKind || ref.UID == peering.UID {
				continue
			}
			owner := &overlayv1alpha1.ExternalPeering{}
			if err := r.Get(ctx, client.ObjectKey{Namespace: claim.Namespace, Name: ref.Name}, owner); err != nil {
				if apierrors.IsNotFound(err) {
					continue
				}
				return fmt.Errorf("get ExternalPeering owner %q: %w", ref.Name, err)
			}
			if owner.UID != ref.UID {
				continue
			}
			if owner.Spec.Peering.SourceAddress.IPAddressPoolRef != peering.Spec.Peering.SourceAddress.IPAddressPoolRef {
				return fmt.Errorf("ExternalPeering %q requires pool %q for claim %q, incompatible with requested pool %q", owner.Name, owner.Spec.Peering.SourceAddress.IPAddressPoolRef.Name, claim.Name, peering.Spec.Peering.SourceAddress.IPAddressPoolRef.Name)
			}
		}
		claim.Spec = poolv1alpha1.ClaimSpec{
			PoolRef: v1alpha1.TypedLocalObjectReference{
				APIVersion: poolv1alpha1.GroupVersion.String(),
				Kind:       "IPAddressPool",
				Name:       peering.Spec.Peering.SourceAddress.IPAddressPoolRef.Name,
			},
		}
		return controllerutil.SetOwnerReference(peering, claim, r.Scheme)
	})
	if err != nil {
		return nil, fmt.Errorf("reconciling claim %s: %w", claimName, err)
	}
	if res == controllerutil.OperationResultCreated {
		r.Recorder.Eventf(peering, nil, "Normal", "ClaimCreated", "Reconcile", "Created loopback address claim %s", claimName)
	}
	return claim, nil
}

// reconcileLoopbackInterface creates or updates the Interface for a given device loopback
// once its Claim is allocated. Returns nil if the claim is not yet allocated; the Claim watch
// re-enqueues the owning ExternalPeerings when the pool controller updates the claim status.
func (r *ExternalPeeringReconciler) reconcileLoopbackInterface(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, device *v1alpha1.Device, vrf *v1alpha1.VRF, handle string, claim *poolv1alpha1.Claim) (*v1alpha1.Interface, error) {
	cond := conditions.Get(claim, poolv1alpha1.AllocatedCondition)
	if cond == nil || cond.Status != metav1.ConditionTrue || claim.Status.Value == "" {
		conditions.Set(peering, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  v1alpha1.WaitingForDependenciesReason,
			Message: fmt.Sprintf("Waiting for loopback address claim %q to be allocated", claim.Name),
		})
		return nil, nil //nolint:nilnil // claim not yet allocated; Claim watch will re-enqueue
	}

	prefix, err := v1alpha1.ParsePrefix(claim.Status.Value + "/32")
	if err != nil {
		conditions.Set(peering, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  v1alpha1.ErrorReason,
			Message: fmt.Sprintf("Invalid address %q allocated by claim %q: %v", claim.Status.Value, claim.Name, err),
		})
		return nil, nil //nolint:nilnil // the condition reports the invalid allocation
	}

	intf := &v1alpha1.Interface{
		Name:      claim.Name,
		Namespace: peering.Namespace,
	}
	res, err := controllerutil.CreateOrUpdate(ctx, r.Client, intf, func() error {
		if !intf.DeletionTimestamp.IsZero() {
			return fmt.Errorf("interface %q is being deleted", intf.Name)
		}
		// Compare the RoutingDomain and source-interface name, type, and IPAddressPool
		// in the owning ExternalPeering specs. Report a conflict if they do not match.
		for _, ref := range intf.OwnerReferences {
			if ref.APIVersion != overlayv1alpha1.GroupVersion.String() || ref.Kind != externalPeeringKind || ref.UID == peering.UID {
				continue
			}
			owner := &overlayv1alpha1.ExternalPeering{}
			if err := r.Get(ctx, client.ObjectKey{Namespace: intf.Namespace, Name: ref.Name}, owner); err != nil {
				if apierrors.IsNotFound(err) {
					continue
				}
				return fmt.Errorf("get ExternalPeering owner %q: %w", ref.Name, err)
			}
			if owner.UID != ref.UID {
				continue
			}
			if owner.Spec.RoutingDomainRef != peering.Spec.RoutingDomainRef {
				return fmt.Errorf("ExternalPeering %q requires RoutingDomain %q for interface %q, incompatible with requested RoutingDomain %q", owner.Name, owner.Spec.RoutingDomainRef.Name, intf.Name, peering.Spec.RoutingDomainRef.Name)
			}
			if owner.Spec.Peering.SourceAddress != peering.Spec.Peering.SourceAddress {
				return fmt.Errorf("ExternalPeering %q requires sourceAddress %+v for interface %q, incompatible with requested sourceAddress %+v", owner.Name, owner.Spec.Peering.SourceAddress, intf.Name, peering.Spec.Peering.SourceAddress)
			}
		}
		intf.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: device.Name}
		intf.Spec.VrfRef = &v1alpha1.LocalObjectReference{Name: vrf.Name}
		intf.Spec.Name = handle
		intf.Spec.Type = v1alpha1.InterfaceTypeLoopback
		intf.Spec.AdminState = v1alpha1.AdminStateUp
		intf.Spec.Description = "External Peering Source"
		if intf.Spec.IPv4 == nil {
			intf.Spec.IPv4 = &v1alpha1.InterfaceIPv4{}
		}
		if len(intf.Spec.IPv4.Addresses) == 0 || intf.Spec.IPv4.Addresses[0] != prefix {
			intf.Spec.IPv4.Addresses = []v1alpha1.IPPrefix{prefix}
		}
		return controllerutil.SetOwnerReference(peering, intf, r.Scheme)
	})
	if err != nil {
		return nil, fmt.Errorf("reconciling interface %s: %w", intf.Name, err)
	}
	if res == controllerutil.OperationResultCreated {
		r.Recorder.Eventf(peering, nil, "Normal", "InterfaceCreated", "Reconcile", "Created loopback interface %s", intf.Name)
	}
	return intf, nil
}

// reconcileBGP creates or updates the BGP instance for the external peering on the given device.
func (r *ExternalPeeringReconciler) reconcileBGP(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, device *v1alpha1.Device, vrf *v1alpha1.VRF) (*v1alpha1.BGP, error) {
	bgps := &v1alpha1.BGPList{}
	if err := r.List(ctx, bgps, client.InNamespace(peering.Namespace), client.MatchingFields{v1alpha1.DeviceRefIndexKey: device.Name}); err != nil {
		return nil, fmt.Errorf("list BGP instances on device %q: %w", device.Name, err)
	}

	// Find the bgp instance in the default vrf (vrfRef == nil).
	var defaultBGPInstance *v1alpha1.BGP
	for i := range bgps.Items {
		if bgps.Items[i].Spec.VrfRef == nil {
			if defaultBGPInstance != nil {
				return nil, fmt.Errorf("multiple default BGP routers found on device %q", device.Name)
			}
			defaultBGPInstance = &bgps.Items[i]
		}
	}
	if defaultBGPInstance == nil {
		conditions.Set(peering, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  v1alpha1.WaitingForDependenciesReason,
			Message: fmt.Sprintf("No BGP instance in the default VRF found on device %q", device.Name),
		})
		return nil, nil //nolint:nilnil // the condition reports the missing default BGP instance
	}

	bgp := &v1alpha1.BGP{
		Name:      "external-peering-" + hash(string(device.UID), string(vrf.UID)) + "-bgp",
		Namespace: peering.Namespace,
	}

	res, err := controllerutil.CreateOrUpdate(ctx, r.Client, bgp, func() error {
		if !bgp.DeletionTimestamp.IsZero() {
			return fmt.Errorf("BGP instance %q is being deleted", bgp.Name)
		}
		// Compare the RoutingDomain and local ASN in the owning ExternalPeering specs.
		// Report a conflict if they do not match; source interfaces and remote ASNs may differ.
		for _, ref := range bgp.OwnerReferences {
			if ref.APIVersion != overlayv1alpha1.GroupVersion.String() || ref.Kind != externalPeeringKind || ref.UID == peering.UID {
				continue
			}
			owner := &overlayv1alpha1.ExternalPeering{}
			if err := r.Get(ctx, client.ObjectKey{Namespace: bgp.Namespace, Name: ref.Name}, owner); err != nil {
				if apierrors.IsNotFound(err) {
					continue
				}
				return fmt.Errorf("get ExternalPeering owner %q: %w", ref.Name, err)
			}
			if owner.UID != ref.UID {
				continue
			}
			if owner.Spec.RoutingDomainRef != peering.Spec.RoutingDomainRef {
				return fmt.Errorf("ExternalPeering %q requires RoutingDomain %q for BGP instance %q, incompatible with requested RoutingDomain %q", owner.Name, owner.Spec.RoutingDomainRef.Name, bgp.Name, peering.Spec.RoutingDomainRef.Name)
			}
			if owner.Spec.Peering.LocalASNumber != peering.Spec.Peering.LocalASNumber {
				return fmt.Errorf("ExternalPeering %q requires local ASN %s for BGP instance %q, incompatible with requested local ASN %s", owner.Name, owner.Spec.Peering.LocalASNumber.String(), bgp.Name, peering.Spec.Peering.LocalASNumber.String())
			}
		}
		bgp.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: device.Name}
		bgp.Spec.VrfRef = &v1alpha1.LocalObjectReference{Name: vrf.Name}
		bgp.Spec.AdminState = v1alpha1.AdminStateUp
		bgp.Spec.ASNumber = peering.Spec.Peering.LocalASNumber
		bgp.Spec.RouterID = defaultBGPInstance.Spec.RouterID
		return controllerutil.SetOwnerReference(peering, bgp, r.Scheme)
	})
	if err != nil {
		return nil, fmt.Errorf("reconciling BGP instance %s: %w", bgp.Name, err)
	}
	if res == controllerutil.OperationResultCreated {
		r.Recorder.Eventf(peering, nil, "Normal", "BGPCreated", "Reconcile", "Created BGP instance %s", bgp.Name)
	}
	return bgp, nil
}

// contentHash returns a deterministic hex-encoded sha256 over the device UID and
// the JSON encoding of spec. Two identical template specs on the same device hash
// to the same value, which is used to deduplicate the device-scoped resources they
// materialise into. Callers slice the result to fit each resource's name limit.
func contentHash(uid types.UID, spec any) (string, error) {
	b, err := json.Marshal(spec)
	if err != nil {
		return "", fmt.Errorf("marshalling spec for hashing: %w", err)
	}
	sum := sha256.Sum256([]byte(string(uid) + "/" + string(b)))
	return hex.EncodeToString(sum[:]), nil
}

// keep describes the resources release must retain. The zero value releases everything.
type keep struct {
	// devices are the selected Devices whose BGPPeers, BGP instances, and Interfaces are kept.
	devices sets.Set[string]
	// claims are the names of the kept loopback address Claims.
	claims sets.Set[string]
	// policies are the names of the PrefixSets, CommunitySets, and RoutingPolicies materialised this pass.
	policies sets.Set[string]
	// pending are the selected Devices whose BGPPeer was not updated this pass; their
	// policy resources may still be referenced and are kept.
	pending sets.Set[string]
}

// reconcilePrefixSet materialises an inline PrefixSet template into a device-scoped
// PrefixSet named by a content hash, deduplicating identical templates on the device.
// It returns the device-level name to reference from a RoutingPolicy. The name is recorded
// in policies so the CR is not released; a name already recorded is not reconciled again.
func (r *ExternalPeeringReconciler) reconcilePrefixSet(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, device *v1alpha1.Device, tmpl overlayv1alpha1.PrefixSetSpec, policies sets.Set[string]) (string, error) {
	h, err := contentHash(device.UID, tmpl)
	if err != nil {
		return "", err
	}
	name := "externalpeering-prefixset-" + h[:26]
	if policies.Has(name) {
		return name, nil
	}
	ps := &v1alpha1.PrefixSet{
		Name:      name,
		Namespace: peering.Namespace,
	}
	res, err := controllerutil.CreateOrUpdate(ctx, r.Client, ps, func() error {
		if !ps.DeletionTimestamp.IsZero() {
			return fmt.Errorf("prefix set %q is being deleted", ps.Name)
		}
		if ps.Labels == nil {
			ps.Labels = make(map[string]string)
		}
		ps.Labels[overlayv1alpha1.ExternalPeeringLabel] = overlayv1alpha1.ExternalPeeringSharedLabelValue
		ps.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: device.Name}
		ps.Spec.Name = "ep-ps-" + h[:26]
		ps.Spec.Entries = tmpl.Entries
		return controllerutil.SetOwnerReference(peering, ps, r.Scheme, controllerutil.WithBlockOwnerDeletion(true))
	})
	if err != nil {
		return "", fmt.Errorf("reconciling prefix set %s: %w", name, err)
	}
	if res == controllerutil.OperationResultCreated {
		r.Recorder.Eventf(peering, nil, "Normal", "PrefixSetCreated", "Reconcile", "Created prefix set %s", name)
	}
	policies.Insert(name)
	return name, nil
}

// reconcileCommunitySet materialises an inline CommunitySet template into a device-scoped
// CommunitySet of the given type, which follows from the match condition using it. It is named
// by a content hash, deduplicating identical templates of the same type on the device.
// It returns the device-level name to reference from a RoutingPolicy. The name is recorded
// in policies so the CR is not released; a name already recorded is not reconciled again.
func (r *ExternalPeeringReconciler) reconcileCommunitySet(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, device *v1alpha1.Device, csType v1alpha1.CommunitySetType, tmpl overlayv1alpha1.CommunitySetSpec, policies sets.Set[string]) (string, error) {
	// The type is part of the hash: a standard and an extended set with the same members are distinct.
	h, err := contentHash(device.UID, struct {
		Type v1alpha1.CommunitySetType
		Spec overlayv1alpha1.CommunitySetSpec
	}{csType, tmpl})
	if err != nil {
		return "", err
	}
	name := "externalpeering-communityset-" + h[:26]
	if policies.Has(name) {
		return name, nil
	}
	cs := &v1alpha1.CommunitySet{
		Name:      name,
		Namespace: peering.Namespace,
	}
	res, err := controllerutil.CreateOrUpdate(ctx, r.Client, cs, func() error {
		if !cs.DeletionTimestamp.IsZero() {
			return fmt.Errorf("community set %q is being deleted", cs.Name)
		}
		if cs.Labels == nil {
			cs.Labels = make(map[string]string)
		}
		cs.Labels[overlayv1alpha1.ExternalPeeringLabel] = overlayv1alpha1.ExternalPeeringSharedLabelValue
		cs.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: device.Name}
		cs.Spec.Name = "ep-cs-" + h[:26]
		cs.Spec.Type = csType
		cs.Spec.Members = tmpl.Members
		return controllerutil.SetOwnerReference(peering, cs, r.Scheme, controllerutil.WithBlockOwnerDeletion(true))
	})
	if err != nil {
		return "", fmt.Errorf("reconciling community set %s: %w", name, err)
	}
	if res == controllerutil.OperationResultCreated {
		r.Recorder.Eventf(peering, nil, "Normal", "CommunitySetCreated", "Reconcile", "Created community set %s", name)
	}
	policies.Insert(name)
	return name, nil
}

// reconcileRoutingPolicy materialises an inline RoutingPolicy template into a device-scoped
// RoutingPolicy named by a content hash. Each statement's nested PrefixSet/CommunitySet
// templates are materialised first (see reconcilePrefixSet/reconcileCommunitySet) and the
// inline match conditions are rewritten into references to those device-scoped resources.
// It returns the device-level name to reference from a BGPPeer address family. The
// RoutingPolicy name and every nested PrefixSet/CommunitySet name are recorded in policies
// so those CRs are not released; a name already recorded is not reconciled again.
func (r *ExternalPeeringReconciler) reconcileRoutingPolicy(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, device *v1alpha1.Device, tmpl overlayv1alpha1.RoutingPolicyTemplate, policies sets.Set[string]) (string, error) {
	h, err := contentHash(device.UID, tmpl.Spec)
	if err != nil {
		return "", err
	}
	name := "externalpeering-routingpolicy-" + h[:32]
	if policies.Has(name) {
		return name, nil
	}
	statements := make([]v1alpha1.PolicyStatement, 0, len(tmpl.Spec.Statements))
	for i := range tmpl.Spec.Statements {
		src := &tmpl.Spec.Statements[i]
		stmt := v1alpha1.PolicyStatement{Sequence: src.Sequence}

		// Actions are structurally identical twin types between the overlay and core
		// APIs; copy them wholesale via a JSON round-trip so nested optional fields are
		// carried without hand-maintaining a field-by-field copy as the types evolve.
		if err := convert(src.Actions, &stmt.Actions); err != nil {
			return "", fmt.Errorf("converting policy actions: %w", err)
		}

		if src.Conditions != nil {
			conds := &v1alpha1.PolicyConditions{}
			if c := src.Conditions.MatchPrefixSet; c != nil {
				set, err := r.reconcilePrefixSet(ctx, peering, device, c.PrefixSet.Template.Spec, policies)
				if err != nil {
					return "", err
				}
				conds.MatchPrefixSet = &v1alpha1.PrefixSetMatchCondition{PrefixSetRef: v1alpha1.LocalObjectReference{Name: set}}
			}
			if c := src.Conditions.MatchCommunitySet; c != nil {
				set, err := r.reconcileCommunitySet(ctx, peering, device, v1alpha1.CommunitySetTypeStandard, c.CommunitySet.Template.Spec, policies)
				if err != nil {
					return "", err
				}
				conds.MatchCommunitySet = &v1alpha1.CommunitySetMatchCondition{
					CommunitySetRef: v1alpha1.LocalObjectReference{Name: set},
					MatchSetOption:  c.MatchSetOption,
				}
			}
			if c := src.Conditions.MatchExtendedCommunitySet; c != nil {
				set, err := r.reconcileCommunitySet(ctx, peering, device, v1alpha1.CommunitySetTypeExtended, c.CommunitySet.Template.Spec, policies)
				if err != nil {
					return "", err
				}
				conds.MatchExtendedCommunitySet = &v1alpha1.CommunitySetMatchCondition{
					CommunitySetRef: v1alpha1.LocalObjectReference{Name: set},
					MatchSetOption:  c.MatchSetOption,
				}
			}
			stmt.Conditions = conds
		}
		statements = append(statements, stmt)
	}

	rp := &v1alpha1.RoutingPolicy{
		Name:      name,
		Namespace: peering.Namespace,
	}
	res, err := controllerutil.CreateOrUpdate(ctx, r.Client, rp, func() error {
		if !rp.DeletionTimestamp.IsZero() {
			return fmt.Errorf("routing policy %q is being deleted", rp.Name)
		}
		if rp.Labels == nil {
			rp.Labels = make(map[string]string)
		}
		rp.Labels[overlayv1alpha1.ExternalPeeringLabel] = overlayv1alpha1.ExternalPeeringSharedLabelValue
		rp.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: device.Name}
		rp.Spec.Name = "ep-rp-" + h[:32]
		rp.Spec.Statements = statements
		return controllerutil.SetOwnerReference(peering, rp, r.Scheme, controllerutil.WithBlockOwnerDeletion(true))
	})
	if err != nil {
		return "", fmt.Errorf("reconciling routing policy %s: %w", name, err)
	}
	if res == controllerutil.OperationResultCreated {
		r.Recorder.Eventf(peering, nil, "Normal", "RoutingPolicyCreated", "Reconcile", "Created routing policy %s", name)
	}
	policies.Insert(name)
	return name, nil
}

// convert copies src into dst by JSON round-trip. It is used to translate between the
// overlay and core APIs' structurally identical twin types (e.g. PolicyActions).
func convert(src, dst any) error {
	b, err := json.Marshal(src)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}

// reconcileBGPPeerAddressFamilies creates or updates the BGP peer address families for the external peering on the given device.
// For each address family configured on the peering it materialises the inbound/outbound RoutingPolicy templates
// (including their nested PrefixSet/CommunitySet templates, deduplicated per device) and returns a core
// BGPPeerAddressFamilies referencing them, or nil when the peering specifies no address families.
func (r *ExternalPeeringReconciler) reconcileBGPPeerAddressFamilies(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, device *v1alpha1.Device, policies sets.Set[string]) (*v1alpha1.BGPPeerAddressFamilies, error) {
	src := peering.Spec.Peering.AddressFamilies
	if src == nil {
		return nil, nil //nolint:nilnil // no address families configured
	}

	family := func(af *overlayv1alpha1.BGPPeerAddressFamily) (*v1alpha1.BGPPeerAddressFamily, error) {
		if af == nil {
			return nil, nil //nolint:nilnil // slot not configured
		}
		out := &v1alpha1.BGPPeerAddressFamily{Enabled: true}
		if af.InboundRoutingPolicy != nil {
			name, err := r.reconcileRoutingPolicy(ctx, peering, device, af.InboundRoutingPolicy.Template, policies)
			if err != nil {
				return nil, err
			}
			out.InboundRoutingPolicyRef = &v1alpha1.LocalObjectReference{Name: name}
		}
		if af.OutboundRoutingPolicy != nil {
			name, err := r.reconcileRoutingPolicy(ctx, peering, device, af.OutboundRoutingPolicy.Template, policies)
			if err != nil {
				return nil, err
			}
			out.OutboundRoutingPolicyRef = &v1alpha1.LocalObjectReference{Name: name}
		}
		return out, nil
	}

	out := &v1alpha1.BGPPeerAddressFamilies{}
	var err error
	if out.Ipv4Unicast, err = family(src.Ipv4Unicast); err != nil {
		return nil, err
	}
	if out.Ipv6Unicast, err = family(src.Ipv6Unicast); err != nil {
		return nil, err
	}
	if out.L2vpnEvpn, err = family(src.L2vpnEvpn); err != nil {
		return nil, err
	}
	return out, nil
}

// reconcileBGPPeer creates or updates the BGP peer for the external peering on the given device.
func (r *ExternalPeeringReconciler) reconcileBGPPeer(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, device *v1alpha1.Device, bgp *v1alpha1.BGP, addressFamilies *v1alpha1.BGPPeerAddressFamilies, intf *v1alpha1.Interface) (*v1alpha1.BGPPeer, error) {
	peer := &v1alpha1.BGPPeer{
		Name:      "external-peering-" + hash(string(peering.UID), string(device.UID)) + "-peer",
		Namespace: peering.Namespace,
	}

	res, err := controllerutil.CreateOrPatch(ctx, r.Client, peer, func() error {
		if peer.Labels == nil {
			peer.Labels = make(map[string]string)
		}
		peer.Labels[overlayv1alpha1.ExternalPeeringLabel] = peering.Name
		peer.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: device.Name}
		peer.Spec.BgpRef = v1alpha1.LocalObjectReference{Name: bgp.Name}
		peer.Spec.AdminState = v1alpha1.AdminStateUp
		// TODO: Support dynamic listen ranges once BGPPeer can express them; the API currently only accepts a /32.
		peer.Spec.Address = peering.Spec.Peering.ListenRange.Addr().String()
		peer.Spec.AddressFamilies = addressFamilies
		peer.Spec.ASNumber = peering.Spec.Peering.RemoteASNumber
		peer.Spec.Description = "External Peering"
		peer.Spec.LocalAddress = &v1alpha1.BGPPeerLocalAddress{InterfaceRef: v1alpha1.LocalObjectReference{Name: intf.Name}}
		peer.Spec.LocalAS = peering.Spec.Peering.LocalAS
		peer.Spec.TTL = peering.Spec.Peering.TTL
		peer.Spec.BFD = peering.Spec.Peering.BFD
		return controllerutil.SetControllerReference(peering, peer, r.Scheme)
	})
	if err != nil {
		return nil, fmt.Errorf("reconciling BGP peer %s: %w", peer.Name, err)
	}
	if res == controllerutil.OperationResultCreated {
		r.Recorder.Eventf(peering, nil, "Normal", "BGPPeerCreated", "Reconcile", "Created BGP peer %s", peer.Name)
	}
	return peer, nil
}

// hash returns a deterministic 128-bit hash of the given parts, used to derive names that are
// valid Kubernetes object names and fit the 63 character limit of LocalObjectReferences.
func hash(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "/")))
	return hex.EncodeToString(sum[:16])
}

// release releases the resources of this ExternalPeering in dependency order: BGPPeers,
// RoutingPolicies, PrefixSets and CommunitySets, BGP instances, loopback Interfaces, then
// address Claims. It waits for each stage to finish. Resources described by k are kept;
// the zero keep releases all resources, as done on deletion.
func (r *ExternalPeeringReconciler) release(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, k keep) (bool, error) {
	peers := &v1alpha1.BGPPeerList{}
	if err := r.List(ctx, peers, client.InNamespace(peering.Namespace), client.MatchingFields{v1alpha1.ControllerOwnerUIDKey: string(peering.UID)}); err != nil {
		return false, fmt.Errorf("list BGPPeers for ExternalPeering %q: %w", peering.Name, err)
	}

	done := true
	for i := range peers.Items {
		peer := &peers.Items[i]
		if k.devices.Has(peer.Spec.DeviceRef.Name) {
			continue
		}
		done = false
		if !peer.DeletionTimestamp.IsZero() {
			continue
		}
		preconditions := client.Preconditions{UID: &peer.UID, ResourceVersion: &peer.ResourceVersion}
		if err := client.IgnoreNotFound(r.Delete(ctx, peer, preconditions)); err != nil {
			return false, fmt.Errorf("delete BGPPeer %q: %w", peer.Name, err)
		}
	}
	if !done {
		return false, nil
	}
	if done, err := r.releasePolicies(ctx, peering, k); err != nil || !done {
		return done, err
	}
	if done, err := r.releaseBGP(ctx, peering, k.devices); err != nil || !done {
		return done, err
	}
	if done, err := r.releaseInterfaces(ctx, peering, k.devices); err != nil || !done {
		return done, err
	}
	return r.releaseClaims(ctx, peering, k.claims)
}

// releasePolicies releases RoutingPolicies, then the PrefixSets and CommunitySets they
// reference. A policy resource is kept if it was materialised this pass or its Device is pending.
func (r *ExternalPeeringReconciler) releasePolicies(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, k keep) (bool, error) {
	release := func(obj client.Object, device string) (bool, error) {
		if k.policies.Has(obj.GetName()) || k.pending.Has(device) {
			return true, nil
		}
		released, err := r.releaseSharedResource(ctx, peering, obj)
		if err != nil {
			return false, fmt.Errorf("release %T %q: %w", obj, obj.GetName(), err)
		}
		return released, nil
	}
	owned := client.MatchingFields{externalPeeringOwnerUIDKey: string(peering.UID)}

	policies := &v1alpha1.RoutingPolicyList{}
	if err := r.List(ctx, policies, client.InNamespace(peering.Namespace), owned); err != nil {
		return false, fmt.Errorf("list RoutingPolicies for ExternalPeering %q: %w", peering.Name, err)
	}
	done := true
	for i := range policies.Items {
		released, err := release(&policies.Items[i], policies.Items[i].Spec.DeviceRef.Name)
		if err != nil {
			return false, err
		}
		done = done && released
	}
	if !done {
		return false, nil
	}

	prefixSets := &v1alpha1.PrefixSetList{}
	if err := r.List(ctx, prefixSets, client.InNamespace(peering.Namespace), owned); err != nil {
		return false, fmt.Errorf("list PrefixSets for ExternalPeering %q: %w", peering.Name, err)
	}
	for i := range prefixSets.Items {
		released, err := release(&prefixSets.Items[i], prefixSets.Items[i].Spec.DeviceRef.Name)
		if err != nil {
			return false, err
		}
		done = done && released
	}

	communitySets := &v1alpha1.CommunitySetList{}
	if err := r.List(ctx, communitySets, client.InNamespace(peering.Namespace), owned); err != nil {
		return false, fmt.Errorf("list CommunitySets for ExternalPeering %q: %w", peering.Name, err)
	}
	for i := range communitySets.Items {
		released, err := release(&communitySets.Items[i], communitySets.Items[i].Spec.DeviceRef.Name)
		if err != nil {
			return false, err
		}
		done = done && released
	}
	return done, nil
}

// releaseBGP releases BGP instances found through the ExternalPeering owner index,
// except those on the Devices named in devices.
func (r *ExternalPeeringReconciler) releaseBGP(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, devices sets.Set[string]) (bool, error) {
	bgps := &v1alpha1.BGPList{}
	if err := r.List(ctx, bgps, client.InNamespace(peering.Namespace), client.MatchingFields{externalPeeringOwnerUIDKey: string(peering.UID)}); err != nil {
		return false, fmt.Errorf("list BGP instances for ExternalPeering %q: %w", peering.Name, err)
	}

	done := true
	for i := range bgps.Items {
		if devices.Has(bgps.Items[i].Spec.DeviceRef.Name) {
			continue
		}
		released, err := r.releaseSharedResource(ctx, peering, &bgps.Items[i])
		if err != nil {
			return false, fmt.Errorf("release BGP instance %q: %w", bgps.Items[i].Name, err)
		}
		done = done && released
	}
	return done, nil
}

// releaseInterfaces releases loopback Interfaces, except those on the Devices named in devices.
// It waits for loopback cleanup before their address Claims can be released.
func (r *ExternalPeeringReconciler) releaseInterfaces(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, devices sets.Set[string]) (bool, error) {
	interfaces := &v1alpha1.InterfaceList{}
	if err := r.List(ctx, interfaces, client.InNamespace(peering.Namespace), client.MatchingFields{externalPeeringOwnerUIDKey: string(peering.UID)}); err != nil {
		return false, fmt.Errorf("list Interfaces for ExternalPeering %q: %w", peering.Name, err)
	}

	done := true
	for i := range interfaces.Items {
		if devices.Has(interfaces.Items[i].Spec.DeviceRef.Name) {
			continue
		}
		released, err := r.releaseSharedResource(ctx, peering, &interfaces.Items[i])
		if err != nil {
			return false, fmt.Errorf("release Interface %q: %w", interfaces.Items[i].Name, err)
		}
		done = done && released
	}
	return done, nil
}

// releaseClaims releases address Claims after the consuming loopbacks have been released,
// except the Claims named in claims.
func (r *ExternalPeeringReconciler) releaseClaims(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, claims sets.Set[string]) (bool, error) {
	list := &poolv1alpha1.ClaimList{}
	if err := r.List(ctx, list, client.InNamespace(peering.Namespace), client.MatchingFields{externalPeeringOwnerUIDKey: string(peering.UID)}); err != nil {
		return false, fmt.Errorf("list Claims for ExternalPeering %q: %w", peering.Name, err)
	}

	done := true
	for i := range list.Items {
		if claims.Has(list.Items[i].Name) {
			continue
		}
		released, err := r.releaseSharedResource(ctx, peering, &list.Items[i])
		if err != nil {
			return false, fmt.Errorf("release Claim %q: %w", list.Items[i].Name, err)
		}
		done = done && released
	}
	return done, nil
}

// releaseSharedResource removes this ExternalPeering's owner reference when another
// consumer remains, otherwise it deletes the resource despite its Device/Pool owners.
// The caller must select resources using the ExternalPeering owner index.
func (r *ExternalPeeringReconciler) releaseSharedResource(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, obj client.Object) (released bool, err error) {
	if !obj.GetDeletionTimestamp().IsZero() {
		return false, nil
	}

	otherConsumer, unresolvedOwner := false, false
	for _, ref := range obj.GetOwnerReferences() {
		if ref.APIVersion != overlayv1alpha1.GroupVersion.String() || ref.Kind != externalPeeringKind || ref.UID == peering.UID {
			continue
		}
		owner := &overlayv1alpha1.ExternalPeering{}
		if err := r.Get(ctx, client.ObjectKey{Namespace: obj.GetNamespace(), Name: ref.Name}, owner); err != nil {
			if apierrors.IsNotFound(err) {
				unresolvedOwner = true
				continue
			}
			return false, fmt.Errorf("get ExternalPeering owner %q: %w", ref.Name, err)
		}
		if owner.UID != ref.UID {
			unresolvedOwner = true
			continue
		}
		// Deleting consumers still need the resource until they release their reference.
		otherConsumer = true
	}
	if otherConsumer {
		before := obj.DeepCopyObject().(client.Object)
		obj.SetOwnerReferences(slices.DeleteFunc(obj.GetOwnerReferences(), func(ref metav1.OwnerReference) bool {
			return ref.APIVersion == overlayv1alpha1.GroupVersion.String() && ref.Kind == externalPeeringKind && ref.UID == peering.UID
		}))
		if err := r.Patch(ctx, obj, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})); err != nil {
			return false, err
		}
		return true, nil
	}
	if unresolvedOwner {
		// A cached owner lookup may lag behind registration. Wait for the cache
		// to resolve the owner or for garbage collection to remove a stale reference.
		return false, nil
	}
	uid, version := obj.GetUID(), obj.GetResourceVersion()
	preconditions := client.Preconditions{UID: &uid, ResourceVersion: &version}
	if err := client.IgnoreNotFound(r.Delete(ctx, obj, preconditions)); err != nil {
		return false, err
	}
	return false, nil
}

// claimToExternalPeerings is a [handler.MapFunc] that enqueues all ExternalPeerings
// owning the changed Claim, including non-controller owners.
func (r *ExternalPeeringReconciler) claimToExternalPeerings(ctx context.Context, obj client.Object) []ctrl.Request {
	claim, ok := obj.(*poolv1alpha1.Claim)
	if !ok {
		panic(fmt.Sprintf("Expected a Claim but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx, "Claim", klog.KObj(claim))
	var requests []ctrl.Request
	for _, owner := range claim.OwnerReferences {
		if owner.APIVersion != overlayv1alpha1.GroupVersion.String() || owner.Kind != externalPeeringKind {
			continue
		}
		log.V(2).Info("Enqueuing ExternalPeering for reconciliation", "name", owner.Name, "namespace", claim.Namespace)
		requests = append(requests, ctrl.Request{Namespace: claim.Namespace, Name: owner.Name})
	}
	return requests
}

// interfaceToExternalPeerings is a [handler.MapFunc] that enqueues all ExternalPeerings
// owning the changed Interface, including non-controller owners.
func (r *ExternalPeeringReconciler) interfaceToExternalPeerings(ctx context.Context, obj client.Object) []ctrl.Request {
	intf, ok := obj.(*v1alpha1.Interface)
	if !ok {
		panic(fmt.Sprintf("Expected an Interface but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx, "Interface", klog.KObj(intf))
	var requests []ctrl.Request
	for _, owner := range intf.OwnerReferences {
		if owner.APIVersion != overlayv1alpha1.GroupVersion.String() || owner.Kind != externalPeeringKind {
			continue
		}
		log.V(2).Info("Enqueuing ExternalPeering for reconciliation", "name", owner.Name, "namespace", intf.Namespace)
		requests = append(requests, ctrl.Request{Namespace: intf.Namespace, Name: owner.Name})
	}
	return requests
}

// bgpToExternalPeerings is a [handler.MapFunc] that enqueues all ExternalPeerings
// owning the changed BGP instance, including non-controller owners. For a BGP instance
// in the default VRF, it enqueues the ExternalPeerings selecting its Device instead,
// as they copy its router ID.
func (r *ExternalPeeringReconciler) bgpToExternalPeerings(ctx context.Context, obj client.Object) []ctrl.Request {
	bgp, ok := obj.(*v1alpha1.BGP)
	if !ok {
		panic(fmt.Sprintf("Expected a BGP but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx, "BGP", klog.KObj(bgp))

	if bgp.Spec.VrfRef == nil {
		device := &v1alpha1.Device{}
		if err := r.Get(ctx, client.ObjectKey{Namespace: bgp.Namespace, Name: bgp.Spec.DeviceRef.Name}, device); err != nil {
			if !apierrors.IsNotFound(err) {
				log.Error(err, "Failed to get Device")
			}
			return nil
		}
		return r.devicesToExternalPeerings(ctx, device)
	}

	var requests []ctrl.Request
	for _, owner := range bgp.OwnerReferences {
		if owner.APIVersion != overlayv1alpha1.GroupVersion.String() || owner.Kind != externalPeeringKind {
			continue
		}
		log.V(2).Info("Enqueuing ExternalPeering for reconciliation", "name", owner.Name, "namespace", bgp.Namespace)
		requests = append(requests, ctrl.Request{Namespace: bgp.Namespace, Name: owner.Name})
	}
	return requests
}

// devicesToExternalPeerings is a [handler.MapFunc] that enqueues all
// ExternalPeerings whose spec.deviceSelector matches the changed Device.
func (r *ExternalPeeringReconciler) devicesToExternalPeerings(ctx context.Context, obj client.Object) []ctrl.Request {
	device, ok := obj.(*v1alpha1.Device)
	if !ok {
		panic(fmt.Sprintf("Expected a Device but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx, "Device", klog.KObj(device))

	list := &overlayv1alpha1.ExternalPeeringList{}
	if err := r.List(ctx, list, client.InNamespace(device.Namespace)); err != nil {
		log.Error(err, "Failed to list ExternalPeerings")
		return nil
	}

	var requests []ctrl.Request
	for i := range list.Items {
		peering := &list.Items[i]
		selector, err := metav1.LabelSelectorAsSelector(&peering.Spec.DeviceSelector)
		if err != nil {
			log.Error(err, "Failed to parse deviceSelector", "ExternalPeering", klog.KObj(peering))
			continue
		}
		if selector.Matches(labels.Set(device.Labels)) {
			log.V(2).Info("Enqueuing ExternalPeering for reconciliation", "ExternalPeering", klog.KObj(peering))
			requests = append(requests, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(peering)})
		}
	}
	return requests
}

// routingDomainToExternalPeerings is a [handler.MapFunc] that enqueues ExternalPeerings
// referencing the changed RoutingDomain.
func (r *ExternalPeeringReconciler) routingDomainToExternalPeerings(ctx context.Context, obj client.Object) []ctrl.Request {
	rd, ok := obj.(*overlayv1alpha1.RoutingDomain)
	if !ok {
		panic(fmt.Sprintf("Expected a RoutingDomain but got a %T", obj))
	}
	return r.routingDomainNameToExternalPeerings(
		ctrl.LoggerInto(ctx, ctrl.LoggerFrom(ctx, "RoutingDomain", klog.KObj(rd))),
		rd.Namespace,
		rd.Name,
	)
}

// vrfToExternalPeerings is a [handler.MapFunc] that enqueues ExternalPeerings
// referencing the RoutingDomain that owns the changed VRF.
func (r *ExternalPeeringReconciler) vrfToExternalPeerings(ctx context.Context, obj client.Object) []ctrl.Request {
	vrf, ok := obj.(*v1alpha1.VRF)
	if !ok {
		panic(fmt.Sprintf("Expected a VRF but got a %T", obj))
	}
	owner := metav1.GetControllerOf(vrf)
	if owner == nil || owner.APIVersion != overlayv1alpha1.GroupVersion.String() || owner.Kind != "RoutingDomain" {
		return nil
	}
	return r.routingDomainNameToExternalPeerings(
		ctrl.LoggerInto(ctx, ctrl.LoggerFrom(ctx, "VRF", klog.KObj(vrf))),
		vrf.Namespace,
		owner.Name,
	)
}

func (r *ExternalPeeringReconciler) routingDomainNameToExternalPeerings(ctx context.Context, namespace, name string) []ctrl.Request {
	log := ctrl.LoggerFrom(ctx)
	list := &overlayv1alpha1.ExternalPeeringList{}
	if err := r.List(ctx, list, client.InNamespace(namespace)); err != nil {
		log.Error(err, "Failed to list ExternalPeerings")
		return nil
	}

	requests := make([]ctrl.Request, 0, len(list.Items))
	for i := range list.Items {
		peering := &list.Items[i]
		if peering.Spec.RoutingDomainRef.Name != name {
			continue
		}
		log.V(2).Info("Enqueuing ExternalPeering for reconciliation", "ExternalPeering", klog.KObj(peering))
		requests = append(requests, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(peering)})
	}
	return requests
}
