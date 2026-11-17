// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"errors"
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	kerrors "k8s.io/apimachinery/pkg/util/errors"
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

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/apistatus"
	"github.com/ironcore-dev/network-operator/internal/conditions"
	"github.com/ironcore-dev/network-operator/internal/deviceutil"
	"github.com/ironcore-dev/network-operator/internal/paused"
	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/resourcelock"
)

// RoutingPolicyReconciler reconciles a RoutingPolicy object
type RoutingPolicyReconciler struct {
	client.Client
	Scheme *runtime.Scheme

	// WatchFilterValue is the label value used to filter events prior to reconciliation.
	WatchFilterValue string

	// Recorder is used to record events for the controller.
	// More info: https://book.kubebuilder.io/reference/raising-events
	Recorder events.EventRecorder

	// Locker is used to synchronize operations on resources targeting the same device.
	Locker *resourcelock.ResourceLocker
}

// +kubebuilder:rbac:groups=wireapi.dev,resources=routingpolicies,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=wireapi.dev,resources=routingpolicies/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=wireapi.dev,resources=routingpolicies/finalizers,verbs=update
// +kubebuilder:rbac:groups=wireapi.dev,resources=communitysets,verbs=get;list;watch
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.20.2/pkg/reconcile
//
// For more details about the method shape, read up here:
// - https://ahmet.im/blog/controller-pitfalls/#reconcile-method-shape
func (r *RoutingPolicyReconciler) Reconcile(ctx context.Context, req ctrl.Request) (_ ctrl.Result, reterr error) {
	log := ctrl.LoggerFrom(ctx)
	log.V(3).Info("Reconciling resource")

	obj := new(v1alpha1.RoutingPolicy)
	if err := r.Get(ctx, req.NamespacedName, obj); err != nil {
		if apierrors.IsNotFound(err) {
			// If the custom resource is not found then it usually means that it was deleted or not created
			// In this way, we will stop the reconciliation
			log.V(3).Info("Resource not found. Ignoring since object must be deleted")
			return ctrl.Result{}, nil
		}
		// Error reading the object - requeue the request.
		log.Error(err, "Failed to get resource")
		return ctrl.Result{}, err
	}

	device, err := deviceutil.GetDeviceByName(ctx, r, obj.Namespace, obj.Spec.DeviceRef.Name)
	if err != nil {
		return ctrl.Result{}, err
	}

	prov, err := provider.LoadProvider[provider.RoutingPolicyProvider](device.Spec.Provider)
	if err != nil {
		reason := v1alpha1.NotImplementedReason
		if _, ok := errors.AsType[provider.NotFoundError](err); ok {
			reason = v1alpha1.ProviderNotFoundReason
		}
		if meta.SetStatusCondition(&obj.Status.Conditions, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  reason,
			Message: err.Error(),
		}) {
			return ctrl.Result{}, r.Status().Update(ctx, obj)
		}
		return ctrl.Result{}, nil
	}

	orig := obj.DeepCopy()
	if isPaused, err := paused.EnsureCondition(ctx, r.Client, device, obj); isPaused || err != nil {
		return ctrl.Result{}, err
	}

	release, err := r.Locker.AcquireLock(ctx, device.Name, obj)
	if err != nil {
		if errors.Is(err, resourcelock.ErrLockAlreadyHeld) {
			log.V(3).Info("Device is already locked, requeuing reconciliation")
			return ctrl.Result{RequeueAfter: Jitter(time.Second), Priority: new(LockWaitPriorityDefault)}, nil
		}
		log.Error(err, "Failed to acquire device lock")
		return ctrl.Result{}, err
	}
	defer func() {
		if err := release(ctx); err != nil {
			log.Error(err, "Failed to release device lock")
			reterr = kerrors.NewAggregate([]error{reterr, err})
		}
	}()

	conn, err := deviceutil.GetDeviceConnection(ctx, r, device)
	if err != nil {
		return ctrl.Result{}, err
	}

	s := &routingPolicyScope{
		Device:        device,
		RoutingPolicy: obj,
		Connection:    conn,
		Provider:      prov,
	}
	if !obj.DeletionTimestamp.IsZero() {
		if controllerutil.ContainsFinalizer(obj, v1alpha1.FinalizerName) {
			if err := r.finalize(ctx, s); err != nil {
				log.Error(err, "Failed to finalize resource")
				return ctrl.Result{}, err
			}
			controllerutil.RemoveFinalizer(obj, v1alpha1.FinalizerName)
			if err := r.Update(ctx, obj); err != nil {
				log.Error(err, "Failed to remove finalizer from resource")
				return ctrl.Result{}, err
			}
		}
		log.V(3).Info("Resource is being deleted, skipping reconciliation")
		return ctrl.Result{}, nil
	}

	if obj.Spec.ProviderConfigRef != nil {
		s.ProviderConfig, err = provider.GetProviderConfig(ctx, r, obj.Namespace, obj.Spec.ProviderConfigRef)
		if err != nil {
			return ctrl.Result{}, err
		}
	}

	// More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/finalizers
	if !controllerutil.ContainsFinalizer(obj, v1alpha1.FinalizerName) {
		controllerutil.AddFinalizer(obj, v1alpha1.FinalizerName)
		if err := r.Update(ctx, obj); err != nil {
			log.Error(err, "Failed to add finalizer to resource")
			return ctrl.Result{}, err
		}
		log.V(1).Info("Added finalizer to resource")
		return ctrl.Result{}, nil
	}

	if conditions.InitializeConditions(obj, v1alpha1.ReadyCondition) {
		log.V(1).Info("Initializing status conditions")
		return ctrl.Result{}, r.Status().Update(ctx, obj)
	}

	// Always attempt to update the metadata/status after reconciliation
	defer func() {
		if !equality.Semantic.DeepEqual(orig.ObjectMeta, obj.ObjectMeta) {
			// Pass obj.DeepCopy() to avoid Patch() modifying obj and interfering with status update below
			if err := r.Patch(ctx, obj.DeepCopy(), client.MergeFrom(orig)); err != nil {
				log.Error(err, "Failed to update resource metadata")
				reterr = kerrors.NewAggregate([]error{reterr, err})
			}
		}
		if !equality.Semantic.DeepEqual(orig.Status, obj.Status) {
			if err := r.Status().Patch(ctx, obj, client.MergeFrom(orig)); err != nil {
				log.Error(err, "Failed to update status")
				reterr = kerrors.NewAggregate([]error{reterr, err})
			}
		}
	}()

	if err := r.reconcile(ctx, s); err != nil {
		log.Error(err, "Failed to reconcile resource")
		return ctrl.Result{}, apistatus.WrapTerminalError(err)
	}

	return ctrl.Result{}, nil
}

var (
	routingPolicyPrefixSetRefKey = ".spec.statements[].conditions.matchPrefixSet.prefixSetRef.name"
	// routingPolicyCommunitySetRefKey indexes the names of all CommunitySets a RoutingPolicy references,
	// from its match conditions as well as its set-community actions.
	routingPolicyCommunitySetRefKey = ".spec.statements[].communitySetRef.name"
)

// SetupWithManager sets up the controller with the Manager.
func (r *RoutingPolicyReconciler) SetupWithManager(ctx context.Context, mgr ctrl.Manager) error {
	labelSelector := metav1.LabelSelector{}
	if r.WatchFilterValue != "" {
		labelSelector.MatchLabels = map[string]string{v1alpha1.WatchLabel: r.WatchFilterValue}
	}

	filter, err := predicate.LabelSelectorPredicate(labelSelector)
	if err != nil {
		return fmt.Errorf("failed to create label selector predicate: %w", err)
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &v1alpha1.RoutingPolicy{}, routingPolicyPrefixSetRefKey, func(obj client.Object) []string {
		rp := obj.(*v1alpha1.RoutingPolicy)
		var names []string
		for _, stmt := range rp.Spec.Statements {
			if stmt.Conditions != nil && stmt.Conditions.MatchPrefixSet != nil {
				names = append(names, stmt.Conditions.MatchPrefixSet.PrefixSetRef.Name)
			}
		}
		return names
	}); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &v1alpha1.RoutingPolicy{}, routingPolicyCommunitySetRefKey, func(obj client.Object) []string {
		rp := obj.(*v1alpha1.RoutingPolicy)
		var names []string
		for _, stmt := range rp.Spec.Statements {
			if c := stmt.Conditions; c != nil {
				if c.MatchCommunitySet != nil {
					names = append(names, c.MatchCommunitySet.CommunitySetRef.Name)
				}
				if c.MatchExtendedCommunitySet != nil {
					names = append(names, c.MatchExtendedCommunitySet.CommunitySetRef.Name)
				}
			}
			if a := stmt.Actions.BgpActions; a != nil {
				if a.SetCommunity != nil && a.SetCommunity.CommunitySetRef != nil {
					names = append(names, a.SetCommunity.CommunitySetRef.Name)
				}
				if a.SetExtCommunity != nil && a.SetExtCommunity.CommunitySetRef != nil {
					names = append(names, a.SetExtCommunity.CommunitySetRef.Name)
				}
			}
		}
		return names
	}); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &v1alpha1.RoutingPolicy{}, v1alpha1.DeviceRefIndexKey, func(obj client.Object) []string {
		o := obj.(*v1alpha1.RoutingPolicy)
		return []string{o.Spec.DeviceRef.Name}
	}); err != nil {
		return err
	}

	bldr := ctrl.NewControllerManagedBy(mgr).
		For(&v1alpha1.RoutingPolicy{}).
		Named("routingpolicy").
		WithEventFilter(filter)

	for _, gvk := range v1alpha1.RoutingPolicyDependencies {
		obj := &unstructured.Unstructured{}
		obj.SetGroupVersionKind(gvk)

		bldr = bldr.Watches(
			obj,
			handler.EnqueueRequestsFromMapFunc(r.routingPoliciesForProviderConfig),
			builder.WithPredicates(predicate.ResourceVersionChangedPredicate{}),
		)
	}

	return bldr.
		// Watches enqueues RoutingPolicies for updates in referenced PrefixSet resources.
		// Only triggers on create and delete events since PrefixSet names are immutable.
		Watches(
			&v1alpha1.PrefixSet{},
			handler.EnqueueRequestsFromMapFunc(r.prefixSetToRoutingPolicy),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					return false
				},
				GenericFunc: func(e event.GenericEvent) bool {
					return false
				},
			}),
		).
		// Watches enqueues RoutingPolicies for changes in referenced CommunitySet resources.
		// Triggers on create and delete events, and on spec updates since providers may realize
		// set-community actions from the CommunitySet's members.
		Watches(
			&v1alpha1.CommunitySet{},
			handler.EnqueueRequestsFromMapFunc(r.communitySetToRoutingPolicy),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					return e.ObjectOld.GetGeneration() != e.ObjectNew.GetGeneration()
				},
				GenericFunc: func(e event.GenericEvent) bool {
					return false
				},
			}),
		).
		// Watches enqueues RoutingPolicies for updates in referenced Device resources.
		// Triggers on create, delete, and update events when the device's effective pause state changes.
		Watches(
			&v1alpha1.Device{},
			handler.EnqueueRequestsFromMapFunc(r.deviceToRoutingPolicies),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					return paused.DevicePausedChanged(e.ObjectOld, e.ObjectNew)
				},
				GenericFunc: func(e event.GenericEvent) bool {
					return false
				},
			}),
		).
		Complete(r)
}

// scope holds the different objects that are read and used during the reconcile.
type routingPolicyScope struct {
	Device         *v1alpha1.Device
	RoutingPolicy  *v1alpha1.RoutingPolicy
	Connection     *deviceutil.Connection
	ProviderConfig *provider.ProviderConfig
	Provider       provider.RoutingPolicyProvider
}

func (r *RoutingPolicyReconciler) reconcile(ctx context.Context, s *routingPolicyScope) (reterr error) {
	if s.RoutingPolicy.Labels == nil {
		s.RoutingPolicy.Labels = make(map[string]string)
	}

	s.RoutingPolicy.Labels[v1alpha1.DeviceLabel] = s.Device.Name

	// Ensure the RoutingPolicy is owned by the Device.
	if !controllerutil.HasControllerReference(s.RoutingPolicy) {
		if err := controllerutil.SetOwnerReference(s.Device, s.RoutingPolicy, r.Scheme, controllerutil.WithBlockOwnerDeletion(true)); err != nil {
			return err
		}
	}

	if len(s.RoutingPolicy.Spec.Statements) == 1 {
		s.RoutingPolicy.Status.StatementsSummary = "1 statement"
	} else {
		s.RoutingPolicy.Status.StatementsSummary = fmt.Sprintf("%d statements", len(s.RoutingPolicy.Spec.Statements))
	}

	statements, err := r.reconcileStatements(ctx, s)
	if err != nil {
		return err
	}

	if err := s.Provider.Connect(ctx, s.Connection); err != nil {
		return fmt.Errorf("failed to connect to provider: %w", err)
	}
	defer func() {
		if err := s.Provider.Disconnect(ctx, s.Connection); err != nil {
			reterr = kerrors.NewAggregate([]error{reterr, err})
		}
	}()

	// Ensure the RoutingPolicy is realized on the provider.
	err = s.Provider.EnsureRoutingPolicy(ctx, &provider.EnsureRoutingPolicyRequest{
		Name:           s.RoutingPolicy.Spec.Name,
		Statements:     statements,
		ProviderConfig: s.ProviderConfig,
	})

	cond := conditions.FromError(err)
	// As this resource is configuration only, we use the Configured condition as top-level Ready condition.
	cond.Type = v1alpha1.ReadyCondition
	conditions.Set(s.RoutingPolicy, cond)

	return err
}

func (r *RoutingPolicyReconciler) reconcileStatements(ctx context.Context, s *routingPolicyScope) ([]provider.PolicyStatement, error) {
	statements := make([]provider.PolicyStatement, 0, len(s.RoutingPolicy.Spec.Statements))

	for _, stmt := range s.RoutingPolicy.Spec.Statements {
		var cond []provider.PolicyCondition
		if stmt.Conditions != nil && stmt.Conditions.MatchPrefixSet != nil {
			prefixSet, err := r.reconcilePrefixSet(ctx, s, stmt.Conditions.MatchPrefixSet)
			if err != nil {
				return nil, err
			}
			cond = append(cond, provider.MatchPrefixSetCondition{
				PrefixSet: prefixSet,
			})
		}
		if stmt.Conditions != nil && stmt.Conditions.MatchCommunitySet != nil {
			cs := stmt.Conditions.MatchCommunitySet
			communitySet, err := r.reconcileCommunitySet(ctx, s, cs.CommunitySetRef, v1alpha1.CommunitySetTypeStandard, "MatchCommunitySet condition")
			if err != nil {
				return nil, err
			}
			cond = append(cond, provider.MatchCommunitySetCondition{
				CommunitySet: communitySet,
				MatchAll:     cs.MatchSetOption == v1alpha1.MatchSetOptionAll,
			})
		}
		if stmt.Conditions != nil && stmt.Conditions.MatchExtendedCommunitySet != nil {
			cs := stmt.Conditions.MatchExtendedCommunitySet
			communitySet, err := r.reconcileCommunitySet(ctx, s, cs.CommunitySetRef, v1alpha1.CommunitySetTypeExtended, "MatchExtendedCommunitySet condition")
			if err != nil {
				return nil, err
			}
			cond = append(cond, provider.MatchCommunitySetCondition{
				CommunitySet: communitySet,
				MatchAll:     cs.MatchSetOption == v1alpha1.MatchSetOptionAll,
			})
		}

		actions, err := r.reconcileActions(ctx, s, &stmt.Actions)
		if err != nil {
			return nil, err
		}

		statements = append(statements, provider.PolicyStatement{
			Sequence:   stmt.Sequence,
			Conditions: cond,
			Actions:    actions,
		})
	}

	return statements, nil
}

// reconcileActions resolves the CommunitySets referenced by the actions of a statement.
func (r *RoutingPolicyReconciler) reconcileActions(ctx context.Context, s *routingPolicyScope, a *v1alpha1.PolicyActions) (provider.PolicyActions, error) {
	actions := provider.PolicyActions{RouteDisposition: a.RouteDisposition}
	if a.BgpActions == nil {
		return actions, nil
	}

	actions.BgpActions = &provider.BgpActions{
		SetASPath:  a.BgpActions.SetASPath,
		SetNextHop: a.BgpActions.SetNextHop,
	}
	if c := a.BgpActions.SetCommunity; c != nil {
		action := &provider.SetCommunityAction{Communities: c.Communities, Operation: c.Operation} //nolint:staticcheck // deprecated field, kept for backward compatibility
		if c.CommunitySetRef != nil {
			communitySet, err := r.reconcileCommunitySet(ctx, s, *c.CommunitySetRef, v1alpha1.CommunitySetTypeStandard, "SetCommunity action")
			if err != nil {
				return actions, err
			}
			action.CommunitySet = communitySet
		}
		actions.BgpActions.SetCommunity = action
	}
	if c := a.BgpActions.SetExtCommunity; c != nil {
		action := &provider.SetCommunityAction{Communities: c.Communities, Operation: c.Operation} //nolint:staticcheck // deprecated field, kept for backward compatibility
		if c.CommunitySetRef != nil {
			communitySet, err := r.reconcileCommunitySet(ctx, s, *c.CommunitySetRef, v1alpha1.CommunitySetTypeExtended, "SetExtCommunity action")
			if err != nil {
				return actions, err
			}
			action.CommunitySet = communitySet
		}
		actions.BgpActions.SetExtCommunity = action
	}
	return actions, nil
}

// reconcilePrefixSet ensures that the referenced PrefixSet exists and belongs to the same device as the RoutingPolicy.
func (r *RoutingPolicyReconciler) reconcilePrefixSet(ctx context.Context, s *routingPolicyScope, c *v1alpha1.PrefixSetMatchCondition) (*v1alpha1.PrefixSet, error) {
	key := client.ObjectKey{
		Name:      c.PrefixSetRef.Name,
		Namespace: s.RoutingPolicy.Namespace,
	}

	prefixSet := new(v1alpha1.PrefixSet)
	if err := r.Get(ctx, key, prefixSet); err != nil {
		if apierrors.IsNotFound(err) {
			conditions.Set(s.RoutingPolicy, metav1.Condition{
				Type:    v1alpha1.ReadyCondition,
				Status:  metav1.ConditionFalse,
				Reason:  v1alpha1.PrefixSetNotFoundReason,
				Message: fmt.Sprintf("referenced PrefixSet %q not found", key),
			})
			return nil, reconcile.TerminalError(fmt.Errorf("referenced PrefixSet %q not found", key))
		}
		return nil, fmt.Errorf("failed to get referenced PrefixSet %q: %w", key, err)
	}

	if prefixSet.Spec.DeviceRef.Name != s.Device.Name {
		conditions.Set(s.RoutingPolicy, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  v1alpha1.CrossDeviceReferenceReason,
			Message: fmt.Sprintf("referenced PrefixSet %q does not belong to device %q", prefixSet.Name, s.Device.Name),
		})
		return nil, reconcile.TerminalError(fmt.Errorf("referenced PrefixSet %q does not belong to device %q", prefixSet.Name, s.Device.Name))
	}

	return prefixSet, nil
}

// reconcileCommunitySet ensures that the referenced CommunitySet exists, belongs to the same device as the RoutingPolicy
// and is of the type required by its usage (e.g. "SetCommunity action").
func (r *RoutingPolicyReconciler) reconcileCommunitySet(ctx context.Context, s *routingPolicyScope, ref v1alpha1.LocalObjectReference, want v1alpha1.CommunitySetType, usage string) (*v1alpha1.CommunitySet, error) {
	key := client.ObjectKey{
		Name:      ref.Name,
		Namespace: s.RoutingPolicy.Namespace,
	}

	communitySet := new(v1alpha1.CommunitySet)
	if err := r.Get(ctx, key, communitySet); err != nil {
		if apierrors.IsNotFound(err) {
			conditions.Set(s.RoutingPolicy, metav1.Condition{
				Type:    v1alpha1.ReadyCondition,
				Status:  metav1.ConditionFalse,
				Reason:  v1alpha1.CommunitySetNotFoundReason,
				Message: fmt.Sprintf("referenced CommunitySet %q not found", key),
			})
			return nil, reconcile.TerminalError(fmt.Errorf("referenced CommunitySet %q not found", key))
		}
		return nil, fmt.Errorf("failed to get referenced CommunitySet %q: %w", key, err)
	}

	if communitySet.Spec.DeviceRef.Name != s.Device.Name {
		conditions.Set(s.RoutingPolicy, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  v1alpha1.CrossDeviceReferenceReason,
			Message: fmt.Sprintf("referenced CommunitySet %q does not belong to device %q", communitySet.Name, s.Device.Name),
		})
		return nil, reconcile.TerminalError(fmt.Errorf("referenced CommunitySet %q does not belong to device %q", communitySet.Name, s.Device.Name))
	}

	if communitySet.Spec.Type != want {
		msg := fmt.Sprintf("CommunitySet for %s must be of type %s, but %q is of type %q", usage, want, communitySet.Name, communitySet.Spec.Type)
		conditions.Set(s.RoutingPolicy, metav1.Condition{
			Type:    v1alpha1.ReadyCondition,
			Status:  metav1.ConditionFalse,
			Reason:  v1alpha1.InvalidCommunitySetTypeReason,
			Message: msg,
		})
		return nil, reconcile.TerminalError(errors.New(msg))
	}

	return communitySet, nil
}

func (r *RoutingPolicyReconciler) finalize(ctx context.Context, s *routingPolicyScope) (reterr error) {
	if err := s.Provider.Connect(ctx, s.Connection); err != nil {
		return fmt.Errorf("failed to connect to provider: %w", err)
	}
	defer func() {
		if err := s.Provider.Disconnect(ctx, s.Connection); err != nil {
			reterr = kerrors.NewAggregate([]error{reterr, err})
		}
	}()

	return s.Provider.DeleteRoutingPolicy(ctx, &provider.DeleteRoutingPolicyRequest{
		Name: s.RoutingPolicy.Spec.Name,
	})
}

// prefixSetToRoutingPolicy is a [handler.MapFunc] to be used to enqueue requests for reconciliation
// for RoutingPolicies when their referenced PrefixSet changes.
func (r *RoutingPolicyReconciler) prefixSetToRoutingPolicy(ctx context.Context, obj client.Object) []ctrl.Request {
	prefixSet, ok := obj.(*v1alpha1.PrefixSet)
	if !ok {
		panic(fmt.Sprintf("Expected a PrefixSet but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx, "PrefixSet", klog.KObj(prefixSet))

	routingPolicies := new(v1alpha1.RoutingPolicyList)
	if err := r.List(ctx, routingPolicies, client.InNamespace(prefixSet.Namespace), client.MatchingFields{routingPolicyPrefixSetRefKey: prefixSet.Name}); err != nil {
		log.Error(err, "Failed to list RoutingPolicies")
		return nil
	}

	requests := []ctrl.Request{}
	for _, rp := range routingPolicies.Items {
		for _, stmt := range rp.Spec.Statements {
			if stmt.Conditions != nil && stmt.Conditions.MatchPrefixSet != nil && stmt.Conditions.MatchPrefixSet.PrefixSetRef.Name == prefixSet.Name {
				log.V(2).Info("Enqueuing RoutingPolicy for reconciliation", "RoutingPolicy", klog.KObj(&rp))
				requests = append(requests, ctrl.Request{
					Name:      rp.Name,
					Namespace: rp.Namespace,
				})
				break
			}
		}
	}

	return requests
}

// communitySetToRoutingPolicy is a [handler.MapFunc] to be used to enqueue requests for reconciliation
// for RoutingPolicies when their referenced CommunitySet(s) change.
func (r *RoutingPolicyReconciler) communitySetToRoutingPolicy(ctx context.Context, obj client.Object) []ctrl.Request {
	communitySet, ok := obj.(*v1alpha1.CommunitySet)
	if !ok {
		panic(fmt.Sprintf("Expected a CommunitySet but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx, "CommunitySet", klog.KObj(communitySet))

	routingPolicies := new(v1alpha1.RoutingPolicyList)
	if err := r.List(ctx, routingPolicies, client.InNamespace(communitySet.Namespace), client.MatchingFields{routingPolicyCommunitySetRefKey: communitySet.Name}); err != nil {
		log.Error(err, "Failed to list RoutingPolicies")
		return nil
	}

	requests := make([]ctrl.Request, 0, len(routingPolicies.Items))
	for i := range routingPolicies.Items {
		rp := &routingPolicies.Items[i]
		log.V(2).Info("Enqueuing RoutingPolicy for reconciliation", "RoutingPolicy", klog.KObj(rp))
		requests = append(requests, ctrl.Request{
			Name:      rp.Name,
			Namespace: rp.Namespace,
		})
	}

	return requests
}

// deviceToRoutingPolicies is a [handler.MapFunc] to be used to enqueue requests for reconciliation
// for RoutingPolicies when their referenced Device's effective pause state changes.
func (r *RoutingPolicyReconciler) deviceToRoutingPolicies(ctx context.Context, obj client.Object) []ctrl.Request {
	device, ok := obj.(*v1alpha1.Device)
	if !ok {
		panic(fmt.Sprintf("Expected a Device but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx, "Device", klog.KObj(device))

	list := new(v1alpha1.RoutingPolicyList)
	if err := r.List(
		ctx, list,
		client.InNamespace(device.Namespace),
		client.MatchingFields{v1alpha1.DeviceRefIndexKey: device.Name},
	); err != nil {
		log.Error(err, "Failed to list RoutingPolicies")
		return nil
	}

	requests := make([]ctrl.Request, 0, len(list.Items))
	for _, i := range list.Items {
		log.V(2).Info("Enqueuing RoutingPolicy for reconciliation", "RoutingPolicy", klog.KObj(&i))
		requests = append(requests, ctrl.Request{
			Name:      i.Name,
			Namespace: i.Namespace,
		})
	}

	return requests
}

// routingPoliciesForProviderConfig is a [handler.MapFunc] to be used to enqueue requests for reconciliation
// for a RoutingPolicy to update when one of its referenced provider configurations gets updated.
func (r *RoutingPolicyReconciler) routingPoliciesForProviderConfig(ctx context.Context, obj client.Object) []reconcile.Request {
	log := ctrl.LoggerFrom(ctx, "Object", klog.KObj(obj))

	list := &v1alpha1.RoutingPolicyList{}
	if err := r.List(ctx, list, client.InNamespace(obj.GetNamespace())); err != nil {
		log.Error(err, "Failed to list RoutingPolicies")
		return nil
	}

	gkv := obj.GetObjectKind().GroupVersionKind()

	var requests []reconcile.Request
	for _, m := range list.Items {
		if m.Spec.ProviderConfigRef != nil &&
			m.Spec.ProviderConfigRef.Name == obj.GetName() &&
			m.Spec.ProviderConfigRef.Kind == gkv.Kind &&
			m.Spec.ProviderConfigRef.APIVersion == gkv.GroupVersion().Identifier() {
			log.V(2).Info("Enqueuing RoutingPolicy for reconciliation", "RoutingPolicy", klog.KObj(&m))
			requests = append(requests, reconcile.Request{
				Name:      m.Name,
				Namespace: m.Namespace,
			})
		}
	}

	return requests
}
