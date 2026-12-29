// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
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

// OSPFReconciler reconciles a OSPF object
type OSPFReconciler struct {
	client.Client
	Scheme *runtime.Scheme

	// WatchFilterValue is the label value used to filter events prior to reconciliation.
	WatchFilterValue string

	// Recorder is used to record events for the controller.
	// More info: https://book.kubebuilder.io/reference/raising-events
	Recorder events.EventRecorder

	// Locker is used to synchronize operations on resources targeting the same device.
	Locker *resourcelock.ResourceLocker

	// RequeueInterval is the duration after which the controller should requeue the reconciliation,
	// regardless of changes.
	RequeueInterval time.Duration
}

// +kubebuilder:rbac:groups=wireapi.dev,resources=ospf,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=wireapi.dev,resources=ospf/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=wireapi.dev,resources=ospf/finalizers,verbs=update
// +kubebuilder:rbac:groups=wireapi.dev,resources=routingpolicies,verbs=get;list;watch
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.20.2/pkg/reconcile
//
// For more details about the method shape, read up here:
// - https://ahmet.im/blog/controller-pitfalls/#reconcile-method-shape
func (r *OSPFReconciler) Reconcile(ctx context.Context, req ctrl.Request) (_ ctrl.Result, reterr error) {
	log := ctrl.LoggerFrom(ctx)
	log.V(3).Info("Reconciling resource")

	obj := new(v1alpha1.OSPF)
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

	prov, err := provider.LoadProvider[provider.OSPFProvider](device.Spec.Provider)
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

	s := &ospfScope{
		Device:     device,
		OSPF:       obj,
		Connection: conn,
		Provider:   prov,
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

	if conditions.InitializeConditions(obj, v1alpha1.ReadyCondition, v1alpha1.ConfiguredCondition, v1alpha1.OperationalCondition) {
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

	return ctrl.Result{RequeueAfter: Jitter(r.RequeueInterval)}, nil
}

const ospfRedistributeDirectPolicyRefKey = ".spec.redistributeDirectRoutes.routingPolicyRef.name"

// SetupWithManager sets up the controller with the Manager.
func (r *OSPFReconciler) SetupWithManager(ctx context.Context, mgr ctrl.Manager) error {
	if r.RequeueInterval == 0 {
		return errors.New("requeue interval must not be 0")
	}

	labelSelector := metav1.LabelSelector{}
	if r.WatchFilterValue != "" {
		labelSelector.MatchLabels = map[string]string{v1alpha1.WatchLabel: r.WatchFilterValue}
	}

	filter, err := predicate.LabelSelectorPredicate(labelSelector)
	if err != nil {
		return fmt.Errorf("failed to create label selector predicate: %w", err)
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &v1alpha1.OSPF{}, v1alpha1.DeviceRefIndexKey, func(obj client.Object) []string {
		o := obj.(*v1alpha1.OSPF)
		return []string{o.Spec.DeviceRef.Name}
	}); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &v1alpha1.OSPF{}, ospfRedistributeDirectPolicyRefKey, func(obj client.Object) []string {
		o := obj.(*v1alpha1.OSPF)
		if o.Spec.RedistributeDirectRoutes == nil || o.Spec.RedistributeDirectRoutes.RoutingPolicyRef.Name == "" {
			return nil
		}
		return []string{o.Spec.RedistributeDirectRoutes.RoutingPolicyRef.Name}
	}); err != nil {
		return err
	}

	bldr := ctrl.NewControllerManagedBy(mgr).
		For(&v1alpha1.OSPF{}).
		Named("ospf").
		WithEventFilter(filter)

	for _, gvk := range v1alpha1.OSPFDependencies {
		obj := &unstructured.Unstructured{}
		obj.SetGroupVersionKind(gvk)

		bldr = bldr.Watches(
			obj,
			handler.EnqueueRequestsFromMapFunc(r.ospfForProviderConfig),
			builder.WithPredicates(predicate.ResourceVersionChangedPredicate{}),
		)
	}

	return bldr.
		// Watches enqueues OSPFs for updates in referenced Device resources.
		// Triggers on create, delete, and update events when the device's effective pause state changes.
		Watches(
			&v1alpha1.Device{},
			handler.EnqueueRequestsFromMapFunc(r.deviceToOSPFs),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					return paused.DevicePausedChanged(e.ObjectOld, e.ObjectNew)
				},
				GenericFunc: func(e event.GenericEvent) bool {
					return false
				},
			}),
		).
		// Watches enqueues OSPFs for updates in referenced Interface resources.
		// Updates trigger when IPv4 availability or the Configured condition changes.
		Watches(
			&v1alpha1.Interface{},
			handler.EnqueueRequestsFromMapFunc(r.interfaceToOSPF),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					oldInterface := e.ObjectOld.(*v1alpha1.Interface)
					newInterface := e.ObjectNew.(*v1alpha1.Interface)
					return oldInterface.HasIPv4() != newInterface.HasIPv4() ||
						conditions.IsConfigured(oldInterface) != conditions.IsConfigured(newInterface)
				},
				GenericFunc: func(e event.GenericEvent) bool {
					return false
				},
			}),
		).
		// Watches enqueues OSPFs when a referenced RoutingPolicy is created or deleted.
		Watches(
			&v1alpha1.RoutingPolicy{},
			handler.EnqueueRequestsFromMapFunc(r.routingPolicyToOSPF),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					return false
				},
				GenericFunc: func(e event.GenericEvent) bool {
					return false
				},
			}),
		).
		Complete(r)
}

// scope holds the different objects that are read and used during the reconcile.
type ospfScope struct {
	Device         *v1alpha1.Device
	OSPF           *v1alpha1.OSPF
	Connection     *deviceutil.Connection
	ProviderConfig *provider.ProviderConfig
	Provider       provider.OSPFProvider
}

func (r *OSPFReconciler) reconcile(ctx context.Context, s *ospfScope) (reterr error) {
	if s.OSPF.Labels == nil {
		s.OSPF.Labels = make(map[string]string)
	}

	s.OSPF.Labels[v1alpha1.DeviceLabel] = s.Device.Name

	// Ensure the OSPF is owned by the Device.
	if !controllerutil.HasControllerReference(s.OSPF) {
		if err := controllerutil.SetOwnerReference(s.Device, s.OSPF, r.Scheme, controllerutil.WithBlockOwnerDeletion(true)); err != nil {
			return err
		}
	}

	defer conditions.RecomputeReady(s.OSPF)

	var interfaces []provider.OSPFInterface
	for _, ref := range s.OSPF.Spec.InterfaceRefs {
		intf := new(v1alpha1.Interface)
		if err := r.Get(ctx, client.ObjectKey{Name: ref.Name, Namespace: s.OSPF.Namespace}, intf); err != nil {
			if apierrors.IsNotFound(err) {
				conditions.Set(s.OSPF, metav1.Condition{
					Type:    v1alpha1.ConfiguredCondition,
					Status:  metav1.ConditionFalse,
					Reason:  v1alpha1.InterfaceNotFoundReason,
					Message: fmt.Sprintf("interface %q not found", ref.Name),
				})
				return reconcile.TerminalError(fmt.Errorf("interface %q not found", ref.Name))
			}
			return err
		}

		if intf.Spec.DeviceRef.Name != s.Device.Name {
			conditions.Set(s.OSPF, metav1.Condition{
				Type:    v1alpha1.ConfiguredCondition,
				Status:  metav1.ConditionFalse,
				Reason:  v1alpha1.CrossDeviceReferenceReason,
				Message: fmt.Sprintf("interface %q belongs to device %q, not %q", ref.Name, intf.Spec.DeviceRef.Name, s.Device.Name),
			})
			return reconcile.TerminalError(fmt.Errorf("interface %q belongs to a different device", ref.Name))
		}

		if !intf.HasIPv4() {
			conditions.Set(s.OSPF, metav1.Condition{
				Type:    v1alpha1.ConfiguredCondition,
				Status:  metav1.ConditionFalse,
				Reason:  v1alpha1.IPAddressingNotFoundReason,
				Message: fmt.Sprintf("interface %q has no IPv4 configuration", ref.Name),
			})
			return reconcile.TerminalError(fmt.Errorf("interface %q has no IPv4 configuration", ref.Name))
		}

		if !conditions.IsConfigured(intf) {
			conditions.Set(s.OSPF, metav1.Condition{
				Type:    v1alpha1.ReadyCondition,
				Status:  metav1.ConditionFalse,
				Reason:  v1alpha1.WaitingForDependenciesReason,
				Message: "Waiting for referenced interfaces to be configured",
			})
			return nil
		}

		interfaces = append(interfaces, provider.OSPFInterface{
			Interface: intf,
			Area:      ref.Area,
			Passive:   ref.Passive,
		})
	}

	var redistributeDirectPolicy *v1alpha1.RoutingPolicy
	if s.OSPF.Spec.RedistributeDirectRoutes != nil {
		ref := s.OSPF.Spec.RedistributeDirectRoutes.RoutingPolicyRef
		rp := new(v1alpha1.RoutingPolicy)
		if err := r.Get(ctx, client.ObjectKey{Name: ref.Name, Namespace: s.OSPF.Namespace}, rp); err != nil {
			if apierrors.IsNotFound(err) {
				conditions.Set(s.OSPF, metav1.Condition{
					Type:    v1alpha1.ConfiguredCondition,
					Status:  metav1.ConditionFalse,
					Reason:  v1alpha1.RoutingPolicyNotFoundReason,
					Message: fmt.Sprintf("routing policy %q not found", ref.Name),
				})
				return reconcile.TerminalError(fmt.Errorf("routing policy %q not found", ref.Name))
			}
			return fmt.Errorf("failed to get routing policy %q: %w", ref.Name, err)
		}
		if rp.Spec.DeviceRef.Name != s.Device.Name {
			conditions.Set(s.OSPF, metav1.Condition{
				Type:    v1alpha1.ConfiguredCondition,
				Status:  metav1.ConditionFalse,
				Reason:  v1alpha1.CrossDeviceReferenceReason,
				Message: fmt.Sprintf("routing policy %q belongs to device %q, not %q", ref.Name, rp.Spec.DeviceRef.Name, s.Device.Name),
			})
			return reconcile.TerminalError(fmt.Errorf("routing policy %q belongs to a different device", ref.Name))
		}
		redistributeDirectPolicy = rp
	}

	if err := s.Provider.Connect(ctx, s.Connection); err != nil {
		return fmt.Errorf("failed to connect to provider: %w", err)
	}
	defer func() {
		if err := s.Provider.Disconnect(ctx, s.Connection); err != nil {
			reterr = kerrors.NewAggregate([]error{reterr, err})
		}
	}()

	// Ensure the OSPF is realized on the provider.
	err := s.Provider.EnsureOSPF(ctx, &provider.EnsureOSPFRequest{
		OSPF:                     s.OSPF,
		Interfaces:               interfaces,
		ProviderConfig:           s.ProviderConfig,
		RedistributeDirectRoutes: redistributeDirectPolicy,
	})

	cond := conditions.FromError(err)
	conditions.Set(s.OSPF, cond)

	if err != nil {
		return err
	}

	status, err := s.Provider.GetOSPFStatus(ctx, &provider.OSPFStatusRequest{
		OSPF:           s.OSPF,
		Interfaces:     interfaces,
		ProviderConfig: s.ProviderConfig,
	})
	if err != nil {
		return fmt.Errorf("failed to get ospf status: %w", err)
	}

	cond = metav1.Condition{
		Type:    v1alpha1.OperationalCondition,
		Status:  metav1.ConditionTrue,
		Reason:  v1alpha1.OperationalReason,
		Message: "OSPF is operational",
	}
	if !status.OperStatus {
		cond.Status = metav1.ConditionFalse
		cond.Reason = v1alpha1.DegradedReason
		cond.Message = "OSPF is not operational"
	}
	conditions.Set(s.OSPF, cond)

	s.OSPF.Status.Neighbors = make([]v1alpha1.OSPFNeighbor, 0, len(status.Neighbors))
	for _, nbr := range status.Neighbors {
		n := v1alpha1.OSPFNeighbor{
			RouterID:       nbr.RouterID,
			Address:        nbr.Address,
			InterfaceRef:   v1alpha1.LocalObjectReference{Name: nbr.Interface.Name},
			AdjacencyState: nbr.AdjacencyState,
		}
		if nbr.Priority > 0 {
			n.Priority = &nbr.Priority
		}
		if !nbr.LastEstablishedTime.IsZero() {
			n.LastEstablishedTime = new(metav1.NewTime(nbr.LastEstablishedTime))
		}
		s.OSPF.Status.Neighbors = append(s.OSPF.Status.Neighbors, n)
	}

	slices.SortFunc(s.OSPF.Status.Neighbors, func(i, j v1alpha1.OSPFNeighbor) int {
		return cmp.Or(
			cmp.Compare(i.RouterID, j.RouterID),
			cmp.Compare(i.InterfaceRef.Name, j.InterfaceRef.Name),
			cmp.Compare(i.Address, j.Address),
		)
	})

	states := make(map[v1alpha1.OSPFNeighborState]int)
	for _, nbr := range s.OSPF.Status.Neighbors {
		states[nbr.AdjacencyState]++
	}

	var summaries []string
	for _, state := range []v1alpha1.OSPFNeighborState{
		v1alpha1.OSPFNeighborStateFull,
		v1alpha1.OSPFNeighborStateLoading,
		v1alpha1.OSPFNeighborStateExchange,
		v1alpha1.OSPFNeighborStateExStart,
		v1alpha1.OSPFNeighborStateTwoWay,
		v1alpha1.OSPFNeighborStateInit,
		v1alpha1.OSPFNeighborStateAttempt,
		v1alpha1.OSPFNeighborStateDown,
		v1alpha1.OSPFNeighborStateUnknown,
	} {
		if count := states[state]; count > 0 {
			summaries = append(summaries, fmt.Sprintf("%d %s", count, state))
		}
	}

	s.OSPF.Status.AdjacencySummary = strings.Join(summaries, ", ")
	s.OSPF.Status.ObservedGeneration = s.OSPF.Generation

	return nil
}

func (r *OSPFReconciler) finalize(ctx context.Context, s *ospfScope) (reterr error) {
	if err := s.Provider.Connect(ctx, s.Connection); err != nil {
		return fmt.Errorf("failed to connect to provider: %w", err)
	}
	defer func() {
		if err := s.Provider.Disconnect(ctx, s.Connection); err != nil {
			reterr = kerrors.NewAggregate([]error{reterr, err})
		}
	}()

	return s.Provider.DeleteOSPF(ctx, &provider.DeleteOSPFRequest{
		OSPF: s.OSPF,
	})
}

// deviceToOSPFs is a [handler.MapFunc] to be used to enqueue requests for reconciliation
// for OSPFs when their referenced Device's effective pause state changes.
func (r *OSPFReconciler) deviceToOSPFs(ctx context.Context, obj client.Object) []ctrl.Request {
	device, ok := obj.(*v1alpha1.Device)
	if !ok {
		panic(fmt.Sprintf("Expected a Device but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx, "Device", klog.KObj(device))

	list := new(v1alpha1.OSPFList)
	if err := r.List(
		ctx, list,
		client.InNamespace(device.Namespace),
		client.MatchingFields{v1alpha1.DeviceRefIndexKey: device.Name},
	); err != nil {
		log.Error(err, "Failed to list OSPFs")
		return nil
	}

	requests := make([]ctrl.Request, 0, len(list.Items))
	for _, i := range list.Items {
		log.V(2).Info("Enqueuing OSPF for reconciliation", "OSPF", klog.KObj(&i))
		requests = append(requests, ctrl.Request{
			Name:      i.Name,
			Namespace: i.Namespace,
		})
	}

	return requests
}

// interfaceToOSPF is a [handler.MapFunc] to be used to enqueue requests for reconciliation
// for OSPFs when one of their referenced Interface's changes.
func (r *OSPFReconciler) interfaceToOSPF(ctx context.Context, obj client.Object) []ctrl.Request {
	iface, ok := obj.(*v1alpha1.Interface)
	if !ok {
		panic(fmt.Sprintf("Expected a Interface but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx, "Interface", klog.KObj(iface))

	list := new(v1alpha1.OSPFList)
	if err := r.List(
		ctx, list,
		client.InNamespace(iface.Namespace),
	); err != nil {
		log.Error(err, "Failed to list OSPFs")
		return nil
	}

	requests := make([]reconcile.Request, 0, len(list.Items))
	for _, i := range list.Items {
		if slices.ContainsFunc(i.Spec.InterfaceRefs, func(ref v1alpha1.OSPFInterface) bool {
			return ref.Name == iface.Name
		}) {
			log.V(2).Info("Enqueuing OSPF for reconciliation", "OSPF", klog.KObj(&i))
			requests = append(requests, reconcile.Request{
				Name:      i.Name,
				Namespace: i.Namespace,
			})
		}
	}

	return requests
}

// routingPolicyToOSPF is a [handler.MapFunc] to enqueue OSPFs when a referenced RoutingPolicy is created or deleted.
func (r *OSPFReconciler) routingPolicyToOSPF(ctx context.Context, obj client.Object) []reconcile.Request {
	rp, ok := obj.(*v1alpha1.RoutingPolicy)
	if !ok {
		panic(fmt.Sprintf("Expected a RoutingPolicy but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx, "RoutingPolicy", klog.KObj(rp))

	list := new(v1alpha1.OSPFList)
	if err := r.List(ctx, list, client.InNamespace(rp.Namespace), client.MatchingFields{ospfRedistributeDirectPolicyRefKey: rp.Name}); err != nil {
		log.Error(err, "Failed to list OSPFs")
		return nil
	}

	requests := make([]reconcile.Request, 0, len(list.Items))
	for i := range list.Items {
		ospf := &list.Items[i]
		log.V(2).Info("Enqueuing OSPF for reconciliation", "OSPF", klog.KObj(ospf))
		requests = append(requests, reconcile.Request{
			Name:      ospf.Name,
			Namespace: ospf.Namespace,
		})
	}

	return requests
}

// ospfForProviderConfig is a [handler.MapFunc] to be used to enqueue requests for reconciliation
// for a OSPF to update when one of its referenced provider configurations gets updated.
func (r *OSPFReconciler) ospfForProviderConfig(ctx context.Context, obj client.Object) []reconcile.Request {
	log := ctrl.LoggerFrom(ctx, "Object", klog.KObj(obj))

	list := &v1alpha1.OSPFList{}
	if err := r.List(ctx, list, client.InNamespace(obj.GetNamespace())); err != nil {
		log.Error(err, "Failed to list OSPFs")
		return nil
	}

	gkv := obj.GetObjectKind().GroupVersionKind()

	var requests []reconcile.Request
	for _, m := range list.Items {
		if m.Spec.ProviderConfigRef != nil &&
			m.Spec.ProviderConfigRef.Name == obj.GetName() &&
			m.Spec.ProviderConfigRef.Kind == gkv.Kind &&
			m.Spec.ProviderConfigRef.APIVersion == gkv.GroupVersion().Identifier() {
			log.V(2).Info("Enqueuing OSPF for reconciliation", "OSPF", klog.KObj(&m))
			requests = append(requests, reconcile.Request{
				Name:      m.Name,
				Namespace: m.Namespace,
			})
		}
	}

	return requests
}
