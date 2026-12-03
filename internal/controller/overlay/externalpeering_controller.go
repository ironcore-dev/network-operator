// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package overlay

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	kerrors "k8s.io/apimachinery/pkg/util/errors"
	"k8s.io/client-go/tools/events"
	"k8s.io/client-go/util/retry"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	overlayv1alpha1 "github.com/ironcore-dev/network-operator/api/overlay/v1alpha1"
	poolv1alpha1 "github.com/ironcore-dev/network-operator/api/pool/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/conditions"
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

// +kubebuilder:rbac:groups=overlay.networking.metal.ironcore.dev,resources=externalpeerings,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=overlay.networking.metal.ironcore.dev,resources=externalpeerings/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=overlay.networking.metal.ironcore.dev,resources=externalpeerings/finalizers,verbs=update
// +kubebuilder:rbac:groups=overlay.networking.metal.ironcore.dev,resources=routingdomains,verbs=get;list;watch
// +kubebuilder:rbac:groups=networking.metal.ironcore.dev,resources=devices,verbs=get;list;watch
// +kubebuilder:rbac:groups=networking.metal.ironcore.dev,resources=interfaces,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=networking.metal.ironcore.dev,resources=bgp,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=networking.metal.ironcore.dev,resources=bgppeers,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=networking.metal.ironcore.dev,resources=vrfs,verbs=get;list;watch
// +kubebuilder:rbac:groups=networking.metal.ironcore.dev,resources=prefixsets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=networking.metal.ironcore.dev,resources=communitysets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=networking.metal.ironcore.dev,resources=routingpolicies,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=pool.networking.metal.ironcore.dev,resources=claims,verbs=get;list;watch;create;update;patch;delete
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
			if err := r.finalize(ctx, p); err != nil {
				log.Error(err, "Failed to finalize resource")
				return ctrl.Result{}, err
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

	res, err := r.reconcile(ctx, p)
	if err != nil {
		log.Error(err, "Failed to reconcile resource")
		return ctrl.Result{}, err
	}

	return res, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *ExternalPeeringReconciler) SetupWithManager(mgr ctrl.Manager) error {
	// Index the shared policy CRs by every owner reference UID (not just the controller
	// owner) so prunePolicyResources can list the ones a given ExternalPeering owns.
	ownerUIDs := func(obj client.Object) []string {
		owners := obj.GetOwnerReferences()
		uids := make([]string, 0, len(owners))
		for _, o := range owners {
			uids = append(uids, string(o.UID))
		}
		return uids
	}
	for _, obj := range []client.Object{&v1alpha1.PrefixSet{}, &v1alpha1.CommunitySet{}, &v1alpha1.RoutingPolicy{}} {
		if err := mgr.GetFieldIndexer().IndexField(context.Background(), obj, v1alpha1.OwnerUIDKey, ownerUIDs); err != nil {
			return fmt.Errorf("indexing %T by owner UID: %w", obj, err)
		}
	}

	labelSelector := metav1.LabelSelector{}
	if r.WatchFilterValue != "" {
		labelSelector.MatchLabels = map[string]string{v1alpha1.WatchLabel: r.WatchFilterValue}
	}

	filter, err := predicate.LabelSelectorPredicate(labelSelector)
	if err != nil {
		return fmt.Errorf("failed to create label selector predicate: %w", err)
	}

	return ctrl.NewControllerManagedBy(mgr).
		For(&overlayv1alpha1.ExternalPeering{}).
		Owns(&poolv1alpha1.Claim{}, builder.WithPredicates(predicate.Funcs{
			UpdateFunc: func(e event.UpdateEvent) bool {
				oldClaim := e.ObjectOld.(*poolv1alpha1.Claim)
				newClaim := e.ObjectNew.(*poolv1alpha1.Claim)
				return !equality.Semantic.DeepEqual(oldClaim.Status, newClaim.Status)
			},
			GenericFunc: func(event.GenericEvent) bool { return false },
		})).
		Owns(&v1alpha1.Interface{}).
		Owns(&v1alpha1.BGP{}).
		Owns(&v1alpha1.BGPPeer{}).
		// RoutingPolicy/PrefixSet/CommunitySet carry non-controlling owner references
		// (they may be shared across ExternalPeerings), so Owns() would not re-enqueue.
		// Watch them explicitly and enqueue every owning ExternalPeering on change.
		Watches(
			&v1alpha1.RoutingPolicy{},
			handler.EnqueueRequestForOwner(mgr.GetScheme(), mgr.GetRESTMapper(), &overlayv1alpha1.ExternalPeering{}),
			builder.WithPredicates(predicate.ResourceVersionChangedPredicate{}),
		).
		Watches(
			&v1alpha1.PrefixSet{},
			handler.EnqueueRequestForOwner(mgr.GetScheme(), mgr.GetRESTMapper(), &overlayv1alpha1.ExternalPeering{}),
			builder.WithPredicates(predicate.ResourceVersionChangedPredicate{}),
		).
		Watches(
			&v1alpha1.CommunitySet{},
			handler.EnqueueRequestForOwner(mgr.GetScheme(), mgr.GetRESTMapper(), &overlayv1alpha1.ExternalPeering{}),
			builder.WithPredicates(predicate.ResourceVersionChangedPredicate{}),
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

func (r *ExternalPeeringReconciler) reconcile(ctx context.Context, peering *overlayv1alpha1.ExternalPeering) (ctrl.Result, error) {
	defer conditions.RecomputeReady(peering)

	rd := new(overlayv1alpha1.RoutingDomain)
	if err := r.Get(ctx, client.ObjectKey{Namespace: peering.Namespace, Name: peering.Spec.RoutingDomainRef.Name}, rd); err != nil {
		return ctrl.Result{}, fmt.Errorf("get routing domain %q: %w", peering.Spec.RoutingDomainRef.Name, err)
	}

	selector, err := metav1.LabelSelectorAsSelector(&peering.Spec.DeviceSelector)
	if err != nil {
		return ctrl.Result{}, reconcile.TerminalError(fmt.Errorf("invalid deviceSelector: %w", err))
	}
	devices := &v1alpha1.DeviceList{}
	if err := r.List(ctx, devices, client.InNamespace(peering.Namespace), client.MatchingLabelsSelector{Selector: selector}); err != nil {
		return ctrl.Result{}, fmt.Errorf("listing devices: %w", err)
	}

	// Range by index only — list.Items are value types; using the second loop
	// variable would copy the entire struct on each iteration.
	retain := newPolicyRetention()
	for i := range devices.Items {
		claimName := fmt.Sprintf("%s-%s-%s", peering.Name, devices.Items[i].Name, peering.Spec.Peering.SourceAddress.Name)
		claim, err := r.reconcileLoopbackClaim(ctx, peering, claimName)
		if err != nil {
			return ctrl.Result{}, err
		}
		intf, err := r.reconcileLoopbackInterface(ctx, peering, &devices.Items[i], peering.Spec.Peering.SourceAddress.Name, claim)
		if err != nil {
			return ctrl.Result{}, err
		}
		if intf == nil {
			// Loopback claim not yet allocated; this device still matches the selector, so
			// record it as skipped to protect its existing policy CRs from pruning below.
			// The Owns() watch on Claim re-enqueues once the pool controller allocates it.
			retain.skippedDevices[devices.Items[i].Name] = struct{}{}
			continue
		}

		// TODO: Consider caching VRFs per device to avoid repeated API calls.
		vrfs := &v1alpha1.VRFList{}
		if err := r.List(ctx, vrfs, client.InNamespace(rd.Namespace), client.MatchingFields{v1alpha1.DeviceRefIndexKey: devices.Items[i].Name, v1alpha1.ControllerOwnerUIDKey: string(rd.UID)}); err != nil {
			return ctrl.Result{}, reconcile.TerminalError(fmt.Errorf("list VRFs controlled by RoutingDomain %q on device %q: %w", rd.Name, devices.Items[i].Name, err))
		}
		if len(vrfs.Items) == 0 {
			return ctrl.Result{}, reconcile.TerminalError(fmt.Errorf("no VRFs found for RoutingDomain %q on device %q", rd.Name, devices.Items[i].Name))
		}
		if len(vrfs.Items) > 1 {
			return ctrl.Result{}, reconcile.TerminalError(fmt.Errorf("multiple VRFs found for RoutingDomain %q on device %q", rd.Name, devices.Items[i].Name))
		}
		vrf := &vrfs.Items[0]

		bgp, err := r.reconcileBGP(ctx, peering, &devices.Items[i], vrf)
		if err != nil {
			return ctrl.Result{}, err
		}

		bgpPeerAddressFamilies, err := r.reconcileBGPPeerAddressFamilies(ctx, peering, &devices.Items[i], retain)
		if err != nil {
			return ctrl.Result{}, err
		}

		if err := r.reconcileBGPPeering(ctx, peering, &devices.Items[i], bgp, bgpPeerAddressFamilies, intf); err != nil {
			return ctrl.Result{}, err
		}
	}

	// Delete the device-scoped PrefixSet/CommunitySet/RoutingPolicy CRs this peering owns
	// but no longer references (e.g. after a template change renamed them by hash, or a
	// device left the selector), protecting CRs of devices skipped this pass.
	if err := r.prunePolicyResources(ctx, peering, retain); err != nil {
		return ctrl.Result{}, err
	}

	return ctrl.Result{}, nil
}

// reconcileLoopbackClaim ensures a Claim with the given name exists and matches the desired spec.
// Returns the Claim object so callers can pass it directly to reconcileLoopbackInterface.
func (r *ExternalPeeringReconciler) reconcileLoopbackClaim(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, claimName string) (*poolv1alpha1.Claim, error) {
	claim := &poolv1alpha1.Claim{
		Name:      claimName,
		Namespace: peering.Namespace,
	}
	res, err := controllerutil.CreateOrPatch(ctx, r.Client, claim, func() error {
		if claim.Labels == nil {
			claim.Labels = make(map[string]string)
		}
		claim.Labels[overlayv1alpha1.ExternalPeeringLabel] = peering.Name
		claim.Spec = poolv1alpha1.ClaimSpec{
			PoolRef: v1alpha1.TypedLocalObjectReference{
				APIVersion: poolv1alpha1.GroupVersion.String(),
				Kind:       "IPAddressPool",
				Name:       peering.Spec.Peering.SourceAddress.IPAddressPoolRef.Name,
			},
		}
		return controllerutil.SetControllerReference(peering, claim, r.Scheme)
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
// once its Claim is allocated. Returns nil if the claim is not yet allocated; the Owns() watch
// on Claim will re-enqueue this Fabric when the pool controller updates the claim status.
func (r *ExternalPeeringReconciler) reconcileLoopbackInterface(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, device *v1alpha1.Device, handle string, claim *poolv1alpha1.Claim) (*v1alpha1.Interface, error) {
	cond := conditions.Get(claim, poolv1alpha1.AllocatedCondition)
	if cond == nil || cond.Status != metav1.ConditionTrue || claim.Status.Value == "" {
		return nil, nil //nolint:nilnil // claim not yet allocated; Owns() watch will re-enqueue
	}

	prefix, err := v1alpha1.ParsePrefix(claim.Status.Value + "/32")
	if err != nil {
		return nil, reconcile.TerminalError(fmt.Errorf("parsing allocated address %q: %w", claim.Status.Value, err))
	}

	name := fmt.Sprintf("%s-%s-%s", peering.Name, device.Name, handle)
	intf := &v1alpha1.Interface{
		Name:      name,
		Namespace: peering.Namespace,
	}
	res, err := controllerutil.CreateOrPatch(ctx, r.Client, intf, func() error {
		if intf.Labels == nil {
			intf.Labels = make(map[string]string)
		}
		intf.Labels[overlayv1alpha1.ExternalPeeringLabel] = peering.Name
		intf.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: device.Name}
		intf.Spec.Name = handle
		intf.Spec.Type = v1alpha1.InterfaceTypeLoopback
		intf.Spec.AdminState = v1alpha1.AdminStateUp
		intf.Spec.Description = "External Peering: " + peering.Name
		if intf.Spec.IPv4 == nil {
			intf.Spec.IPv4 = &v1alpha1.InterfaceIPv4{}
		}
		if len(intf.Spec.IPv4.Addresses) == 0 || intf.Spec.IPv4.Addresses[0] != prefix {
			intf.Spec.IPv4.Addresses = []v1alpha1.IPPrefix{prefix}
		}
		return controllerutil.SetControllerReference(peering, intf, r.Scheme)
	})
	if err != nil {
		return nil, fmt.Errorf("reconciling interface %s: %w", name, err)
	}
	if res == controllerutil.OperationResultCreated {
		r.Recorder.Eventf(peering, nil, "Normal", "InterfaceCreated", "Reconcile", "Created loopback interface %s", name)
	}
	return intf, nil
}

// reconcileBGP creates or updates the BGP instance for the external peering on the given device.
func (r *ExternalPeeringReconciler) reconcileBGP(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, device *v1alpha1.Device, vrf *v1alpha1.VRF) (*v1alpha1.BGP, error) {
	bgps := &v1alpha1.BGPList{}
	if err := r.List(ctx, bgps, client.InNamespace(peering.Namespace), client.MatchingFields{v1alpha1.DeviceRefIndexKey: device.Name}); err != nil {
		return nil, reconcile.TerminalError(fmt.Errorf("list BGP instances on device %q: %w", device.Name, err))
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
		return nil, reconcile.TerminalError(fmt.Errorf("no default BGP router in default vrf found on device %q", device.Name))
	}

	name := fmt.Sprintf("%s-%s", peering.Name, device.Name)
	bgp := &v1alpha1.BGP{
		Name:      name,
		Namespace: peering.Namespace,
	}

	res, err := controllerutil.CreateOrPatch(ctx, r.Client, bgp, func() error {
		if bgp.Labels == nil {
			bgp.Labels = make(map[string]string)
		}
		bgp.Labels[overlayv1alpha1.ExternalPeeringLabel] = peering.Name
		bgp.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: device.Name}
		bgp.Spec.VrfRef = &v1alpha1.LocalObjectReference{Name: vrf.Name}
		bgp.Spec.AdminState = v1alpha1.AdminStateUp
		bgp.Spec.ASNumber = peering.Spec.Peering.LocalASNumber
		bgp.Spec.RouterID = defaultBGPInstance.Spec.RouterID
		return controllerutil.SetControllerReference(peering, bgp, r.Scheme)
	})
	if err != nil {
		return nil, fmt.Errorf("reconciling BGP instance %s: %w", name, err)
	}
	if res == controllerutil.OperationResultCreated {
		r.Recorder.Eventf(peering, nil, "Normal", "BGPCreated", "Reconcile", "Created BGP instance %s", name)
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

// createOrPatchWithRetry wraps controllerutil.CreateOrPatch, retrying when it fails with
// an AlreadyExists error. The reconciler uses the manager's cached client, so when the same
// device-scoped resource is materialised twice within one reconcile pass (e.g. a shared set,
// or identical inbound/outbound routing policies), the second call's read-before-write can
// miss the first call's just-created object and attempt a create that the API server rejects.
// Retrying lets the informer cache catch up so the next attempt patches instead of creating.
func createOrPatchWithRetry(ctx context.Context, c client.Client, obj client.Object, mutate controllerutil.MutateFn) (controllerutil.OperationResult, error) {
	var res controllerutil.OperationResult
	err := retry.OnError(retry.DefaultBackoff, apierrors.IsAlreadyExists, func() error {
		var err error
		res, err = controllerutil.CreateOrPatch(ctx, c, obj, mutate)
		return err
	})
	return res, err
}

// policyRetention records what prunePolicyResources must keep: the device-scoped
// PrefixSet/CommunitySet/RoutingPolicy metadata names a reconcile pass materialised, and the
// names of devices skipped this pass (still selector-matched but not yet ready). A CR is
// pruned only when it is neither in the materialised names nor owned by a skipped device.
type policyRetention struct {
	prefixSets      map[string]struct{}
	communitySets   map[string]struct{}
	routingPolicies map[string]struct{}
	skippedDevices  map[string]struct{}
}

func newPolicyRetention() *policyRetention {
	return &policyRetention{
		prefixSets:      map[string]struct{}{},
		communitySets:   map[string]struct{}{},
		routingPolicies: map[string]struct{}{},
		skippedDevices:  map[string]struct{}{},
	}
}

// keep reports whether a materialised CR of the given name and device must be retained: either
// it was materialised this pass, or it belongs to a device skipped this pass. A CR whose device
// is neither used nor skipped — e.g. a device that left the selector, or a template renamed by
// hash — is not kept and gets pruned. names is the per-kind materialised-name set.
func (p *policyRetention) keep(name, deviceName string, names map[string]struct{}) bool {
	if _, ok := names[name]; ok {
		return true
	}
	_, skipped := p.skippedDevices[deviceName]
	return skipped
}

// reconcilePrefixSet materialises an inline PrefixSet template into a device-scoped
// PrefixSet named by a content hash, deduplicating identical templates on the device.
// It returns the device-level name to reference from a RoutingPolicy. When used is
// non-nil the materialised name is recorded there so the pruner keeps the CR alive.
func (r *ExternalPeeringReconciler) reconcilePrefixSet(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, device *v1alpha1.Device, tmpl overlayv1alpha1.PrefixSetSpec, retain *policyRetention) (string, error) {
	h, err := contentHash(device.UID, tmpl)
	if err != nil {
		return "", err
	}
	name := "externalpeering-prefixset-" + h[:26]
	ps := &v1alpha1.PrefixSet{
		Name:      name,
		Namespace: peering.Namespace,
	}
	res, err := createOrPatchWithRetry(ctx, r.Client, ps, func() error {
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
	if retain != nil {
		retain.prefixSets[name] = struct{}{}
	}
	return name, nil
}

// reconcileCommunitySet materialises an inline CommunitySet template into a device-scoped
// CommunitySet named by a content hash, deduplicating identical templates on the device.
// It returns the device-level name to reference from a RoutingPolicy. When used is
// non-nil the materialised name is recorded there so the pruner keeps the CR alive.
func (r *ExternalPeeringReconciler) reconcileCommunitySet(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, device *v1alpha1.Device, tmpl overlayv1alpha1.CommunitySetSpec, retain *policyRetention) (string, error) {
	h, err := contentHash(device.UID, tmpl)
	if err != nil {
		return "", err
	}
	name := "externalpeering-communityset-" + h[:26]
	cs := &v1alpha1.CommunitySet{
		Name:      name,
		Namespace: peering.Namespace,
	}
	res, err := createOrPatchWithRetry(ctx, r.Client, cs, func() error {
		if cs.Labels == nil {
			cs.Labels = make(map[string]string)
		}
		cs.Labels[overlayv1alpha1.ExternalPeeringLabel] = overlayv1alpha1.ExternalPeeringSharedLabelValue
		cs.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: device.Name}
		cs.Spec.Name = "ep-cs-" + h[:26]
		cs.Spec.Type = tmpl.Type
		cs.Spec.Members = tmpl.Members
		return controllerutil.SetOwnerReference(peering, cs, r.Scheme, controllerutil.WithBlockOwnerDeletion(true))
	})
	if err != nil {
		return "", fmt.Errorf("reconciling community set %s: %w", name, err)
	}
	if res == controllerutil.OperationResultCreated {
		r.Recorder.Eventf(peering, nil, "Normal", "CommunitySetCreated", "Reconcile", "Created community set %s", name)
	}
	if retain != nil {
		retain.communitySets[name] = struct{}{}
	}
	return name, nil
}

// reconcileRoutingPolicy materialises an inline RoutingPolicy template into a device-scoped
// RoutingPolicy named by a content hash. Each statement's nested PrefixSet/CommunitySet
// templates are materialised first (see reconcilePrefixSet/reconcileCommunitySet) and the
// inline match conditions are rewritten into references to those device-scoped resources.
// It returns the device-level name to reference from a BGPPeer address family. When used
// is non-nil the RoutingPolicy name and every nested PrefixSet/CommunitySet name are
// recorded there so the pruner keeps those CRs alive.
func (r *ExternalPeeringReconciler) reconcileRoutingPolicy(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, device *v1alpha1.Device, tmpl overlayv1alpha1.RoutingPolicyTemplate, retain *policyRetention) (string, error) {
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
				name, err := r.reconcilePrefixSet(ctx, peering, device, c.PrefixSet.Template.Spec, retain)
				if err != nil {
					return "", err
				}
				conds.MatchPrefixSet = &v1alpha1.PrefixSetMatchCondition{PrefixSetRef: v1alpha1.LocalObjectReference{Name: name}}
			}
			if c := src.Conditions.MatchCommunitySet; c != nil {
				name, err := r.reconcileCommunitySet(ctx, peering, device, c.CommunitySet.Template.Spec, retain)
				if err != nil {
					return "", err
				}
				conds.MatchCommunitySet = &v1alpha1.CommunitySetMatchCondition{
					CommunitySetRef: v1alpha1.LocalObjectReference{Name: name},
					MatchSetOption:  c.MatchSetOption,
				}
			}
			if c := src.Conditions.MatchExtendedCommunitySet; c != nil {
				name, err := r.reconcileCommunitySet(ctx, peering, device, c.CommunitySet.Template.Spec, retain)
				if err != nil {
					return "", err
				}
				conds.MatchExtendedCommunitySet = &v1alpha1.CommunitySetMatchCondition{
					CommunitySetRef: v1alpha1.LocalObjectReference{Name: name},
					MatchSetOption:  c.MatchSetOption,
				}
			}
			stmt.Conditions = conds
		}
		statements = append(statements, stmt)
	}

	h, err := contentHash(device.UID, tmpl.Spec)
	if err != nil {
		return "", err
	}
	name := "externalpeering-routingpolicy-" + h[:32]
	rp := &v1alpha1.RoutingPolicy{
		Name:      name,
		Namespace: peering.Namespace,
	}
	res, err := createOrPatchWithRetry(ctx, r.Client, rp, func() error {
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
	if retain != nil {
		retain.routingPolicies[name] = struct{}{}
	}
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
func (r *ExternalPeeringReconciler) reconcileBGPPeerAddressFamilies(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, device *v1alpha1.Device, retain *policyRetention) (*v1alpha1.BGPPeerAddressFamilies, error) {
	src := peering.Spec.Peering.AddressFamilies
	if src == nil {
		return nil, nil //nolint:nilnil // no address families configured
	}

	family := func(af *overlayv1alpha1.BGPPeerAddressFamily) (*v1alpha1.BGPPeerAddressFamily, error) {
		if af == nil {
			return nil, nil //nolint:nilnil // slot not configured
		}
		out := &v1alpha1.BGPPeerAddressFamily{Enabled: af.Enabled}
		if af.InboundRoutingPolicy != nil {
			name, err := r.reconcileRoutingPolicy(ctx, peering, device, af.InboundRoutingPolicy.Template, retain)
			if err != nil {
				return nil, err
			}
			out.InboundRoutingPolicyRef = &v1alpha1.LocalObjectReference{Name: name}
		}
		if af.OutboundRoutingPolicy != nil {
			// When the outbound template is identical to the inbound one, reuse the
			// already-materialised RoutingPolicy instead of reconciling it a second time:
			// same content hashes to the same name, so the two refs share one CR.
			if out.InboundRoutingPolicyRef != nil && equality.Semantic.DeepEqual(af.InboundRoutingPolicy, af.OutboundRoutingPolicy) {
				out.OutboundRoutingPolicyRef = &v1alpha1.LocalObjectReference{Name: out.InboundRoutingPolicyRef.Name}
			} else {
				name, err := r.reconcileRoutingPolicy(ctx, peering, device, af.OutboundRoutingPolicy.Template, retain)
				if err != nil {
					return nil, err
				}
				out.OutboundRoutingPolicyRef = &v1alpha1.LocalObjectReference{Name: name}
			}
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

// prunePolicyResources deletes the device-scoped PrefixSet/CommunitySet/RoutingPolicy CRs
// this peering owns but no longer references (names absent from retain, e.g. after a template
// change renamed them by hash or a device left the selector). A CR owned by a device skipped
// this pass is retained — the device still matches the selector and its CRs are recreated once
// it is ready, so deleting them would churn device config. A CR shared with another peering is
// not deleted; only this peering's owner reference is removed, and the CR is deleted once no
// owner (other than the device) remains. Called with an empty retention on deletion (finalize)
// to relinquish every owned CR.
func (r *ExternalPeeringReconciler) prunePolicyResources(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, retain *policyRetention) error {
	prefixSets := &v1alpha1.PrefixSetList{}
	if err := r.List(ctx, prefixSets, client.InNamespace(peering.Namespace), client.MatchingFields{v1alpha1.OwnerUIDKey: string(peering.UID)}); err != nil {
		return fmt.Errorf("listing owned prefix sets: %w", err)
	}
	for i := range prefixSets.Items {
		ps := &prefixSets.Items[i]
		if retain.keep(ps.Name, ps.Spec.DeviceRef.Name, retain.prefixSets) {
			continue
		}
		if err := r.pruneOwnedResource(ctx, peering, ps); err != nil {
			return err
		}
	}

	communitySets := &v1alpha1.CommunitySetList{}
	if err := r.List(ctx, communitySets, client.InNamespace(peering.Namespace), client.MatchingFields{v1alpha1.OwnerUIDKey: string(peering.UID)}); err != nil {
		return fmt.Errorf("listing owned community sets: %w", err)
	}
	for i := range communitySets.Items {
		cs := &communitySets.Items[i]
		if retain.keep(cs.Name, cs.Spec.DeviceRef.Name, retain.communitySets) {
			continue
		}
		if err := r.pruneOwnedResource(ctx, peering, cs); err != nil {
			return err
		}
	}

	routingPolicies := &v1alpha1.RoutingPolicyList{}
	if err := r.List(ctx, routingPolicies, client.InNamespace(peering.Namespace), client.MatchingFields{v1alpha1.OwnerUIDKey: string(peering.UID)}); err != nil {
		return fmt.Errorf("listing owned routing policies: %w", err)
	}
	for i := range routingPolicies.Items {
		rp := &routingPolicies.Items[i]
		if retain.keep(rp.Name, rp.Spec.DeviceRef.Name, retain.routingPolicies) {
			continue
		}
		if err := r.pruneOwnedResource(ctx, peering, rp); err != nil {
			return err
		}
	}
	return nil
}

// pruneOwnedResource reconciles one owned CR: if it is protected it is kept; otherwise this
// peering's owner reference is removed, and the CR is deleted when no owner other than the
// device remains, or patched to drop our reference when other ExternalPeerings still own it.
// Both the delete and the relinquish re-fetch and retry on conflict so a concurrent owner-
// reference change (another peering adopting or relinquishing the shared CR) is neither lost
// nor left for a "next reconcile" that finalize never gets.
func (r *ExternalPeeringReconciler) pruneOwnedResource(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, obj client.Object) error {
	log := ctrl.LoggerFrom(ctx)
	key := client.ObjectKeyFromObject(obj)

	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		if err := r.Get(ctx, key, obj); err != nil {
			return client.IgnoreNotFound(err) // already gone; nothing to prune
		}

		owners := obj.GetOwnerReferences()
		remaining := make([]metav1.OwnerReference, 0, len(owners))
		for _, o := range owners {
			if o.UID != peering.UID {
				remaining = append(remaining, o)
			}
		}
		if len(remaining) == len(owners) {
			return nil // peering is not (or no longer) an owner; nothing to do
		}

		// The core PrefixSet/CommunitySet/RoutingPolicy controllers add a non-controller
		// Device owner reference asynchronously. A CR with no remaining owner, or only the
		// device, is no longer wanted by any ExternalPeering, so delete it; otherwise other
		// ExternalPeerings still own it and we only drop our own reference.
		if len(remaining) == 0 || (len(remaining) == 1 && isDeviceOwner(remaining[0])) {
			uid := obj.GetUID()
			rv := obj.GetResourceVersion()
			if err := r.Delete(ctx, obj, client.Preconditions{UID: &uid, ResourceVersion: &rv}); err != nil {
				return client.IgnoreNotFound(err) // conflict bubbles up to RetryOnConflict
			}
			log.Info("Deleted orphaned resource", "name", obj.GetName())
			return nil
		}

		obj.SetOwnerReferences(remaining)
		if err := r.Update(ctx, obj); err != nil {
			return err // conflict bubbles up to RetryOnConflict; re-fetch and recompute
		}
		return nil
	})
}

// isDeviceOwner reports whether the owner reference is the core Device that the
// PrefixSet/CommunitySet/RoutingPolicy controllers attach, matched on full GVK so a
// same-named owner from another API group is not mistaken for it.
func isDeviceOwner(o metav1.OwnerReference) bool {
	return o.Kind == v1alpha1.DeviceKind && o.APIVersion == v1alpha1.GroupVersion.String()
}

// reconcileBGPPeering creates or updates the BGP peer for the external peering on the given device.
func (r *ExternalPeeringReconciler) reconcileBGPPeering(ctx context.Context, peering *overlayv1alpha1.ExternalPeering, device *v1alpha1.Device, bgp *v1alpha1.BGP, addressFamilies *v1alpha1.BGPPeerAddressFamilies, intf *v1alpha1.Interface) error {
	name := fmt.Sprintf("%s-%s", peering.Name, device.Name)
	peer := &v1alpha1.BGPPeer{
		Name:      name,
		Namespace: peering.Namespace,
	}

	if peering.Spec.Peering.ListenRange.Bits() != 32 {
		return reconcile.TerminalError(fmt.Errorf("listenRange %s is not a /32; dynamic listen ranges are not yet supported", peering.Spec.Peering.ListenRange))
	}

	res, err := controllerutil.CreateOrPatch(ctx, r.Client, peer, func() error {
		if peer.Labels == nil {
			peer.Labels = make(map[string]string)
		}
		peer.Labels[overlayv1alpha1.ExternalPeeringLabel] = peering.Name
		peer.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: device.Name}
		peer.Spec.BgpRef = v1alpha1.LocalObjectReference{Name: bgp.Name}
		peer.Spec.AdminState = v1alpha1.AdminStateUp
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
		return fmt.Errorf("reconciling BGP peer %s: %w", name, err)
	}
	if res == controllerutil.OperationResultCreated {
		r.Recorder.Eventf(peering, nil, "Normal", "BGPPeerCreated", "Reconcile", "Created BGP peer %s", name)
	}
	return nil
}

// finalize relinquishes this peering's ownership of the device-scoped
// PrefixSet/CommunitySet/RoutingPolicy CRs it materialised, deleting the ones left with no
// other owner. Kubernetes garbage collection cannot do this for CRs shared across peerings
// or created with BlockOwnerDeletion, so the sweep runs explicitly on deletion.
func (r *ExternalPeeringReconciler) finalize(ctx context.Context, peering *overlayv1alpha1.ExternalPeering) error {
	return r.prunePolicyResources(ctx, peering, newPolicyRetention())
}

// devicesToExternalPeerings is a [handler.MapFunc] that enqueues all
// ExternalPeerings whose spec.deviceSelector matches the changed Device.
func (r *ExternalPeeringReconciler) devicesToExternalPeerings(ctx context.Context, obj client.Object) []ctrl.Request {
	device, ok := obj.(*v1alpha1.Device)
	if !ok {
		panic(fmt.Sprintf("Expected a Device but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx)

	list := &overlayv1alpha1.ExternalPeeringList{}
	if err := r.List(ctx, list, client.InNamespace(device.Namespace)); err != nil {
		log.Error(err, "Failed to list ExternalPeerings")
		return nil
	}

	var requests []ctrl.Request
	for _, ep := range list.Items {
		selector, err := metav1.LabelSelectorAsSelector(&ep.Spec.DeviceSelector)
		if err != nil {
			log.Error(err, "Failed to parse deviceSelector", "externalPeering", ep.Name)
			continue
		}
		if selector.Matches(labels.Set(device.Labels)) {
			requests = append(requests, ctrl.Request{
				NamespacedName: client.ObjectKeyFromObject(&ep),
			})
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
