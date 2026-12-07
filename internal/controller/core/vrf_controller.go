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

// VRFReconciler reconciles a VRF object
type VRFReconciler struct {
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

// +kubebuilder:rbac:groups=networking.metal.ironcore.dev,resources=vrfs,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=networking.metal.ironcore.dev,resources=vrfs/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=networking.metal.ironcore.dev,resources=vrfs/finalizers,verbs=update
// +kubebuilder:rbac:groups=networking.metal.ironcore.dev,resources=routingpolicies,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.22.1/pkg/reconcile
//
// For more details about the method shape, read up here:
// - https://ahmet.im/blog/controller-pitfalls/#reconcile-method-shape
//
// NOTE: TODO: VRF requires features `nv overlay` and `bgp` to be enabled on the device
func (r *VRFReconciler) Reconcile(ctx context.Context, req ctrl.Request) (_ ctrl.Result, reterr error) {
	log := ctrl.LoggerFrom(ctx)
	log.V(3).Info("Reconciling resource")

	obj := new(v1alpha1.VRF)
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

	prov, err := provider.LoadProvider[provider.VRFProvider](device.Spec.Provider)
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
			return ctrl.Result{RequeueAfter: Jitter(time.Second), Priority: new(LockWaitPriorityHigh)}, nil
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

	s := &vrfScope{
		Device:     device,
		VRF:        obj,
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

	if conditions.InitializeConditions(obj, v1alpha1.ReadyCondition, v1alpha1.ConfiguredCondition) {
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

// scope holds the different objects that are read and used during the reconcile.
type vrfScope struct {
	Device         *v1alpha1.Device
	VRF            *v1alpha1.VRF
	Connection     *deviceutil.Connection
	ProviderConfig *provider.ProviderConfig
	Provider       provider.VRFProvider
}

func (r *VRFReconciler) reconcile(ctx context.Context, s *vrfScope) (reterr error) {
	if s.VRF.Labels == nil {
		s.VRF.Labels = make(map[string]string)
	}
	s.VRF.Labels[v1alpha1.DeviceLabel] = s.Device.Name

	// Ensure the VRF is owned by the Device.
	if !controllerutil.HasControllerReference(s.VRF) {
		if err := controllerutil.SetOwnerReference(s.Device, s.VRF, r.Scheme, controllerutil.WithBlockOwnerDeletion(true)); err != nil {
			return err
		}
	}

	var importPolicy, exportPolicy *v1alpha1.RoutingPolicy

	if s.VRF.Spec.ImportPolicy != nil {
		rp, err := r.reconcileRoutingPolicy(ctx, s, "import", s.VRF.Spec.ImportPolicy)
		if err != nil {
			return err
		}
		importPolicy = rp
	} else if err := r.deleteRoutingPolicy(ctx, s, "import"); err != nil {
		return err
	}

	if s.VRF.Spec.ExportPolicy != nil {
		rp, err := r.reconcileRoutingPolicy(ctx, s, "export", s.VRF.Spec.ExportPolicy)
		if err != nil {
			return err
		}
		exportPolicy = rp
	} else if err := r.deleteRoutingPolicy(ctx, s, "export"); err != nil {
		return err
	}

	defer conditions.RecomputeReady(s.VRF)

	// Connect to remote device using the provider.
	if err := s.Provider.Connect(ctx, s.Connection); err != nil {
		return fmt.Errorf("failed to connect to provider: %w", err)
	}
	defer func() {
		if err := s.Provider.Disconnect(ctx, s.Connection); err != nil {
			reterr = kerrors.NewAggregate([]error{reterr, err})
		}
	}()

	// Realize the VRF on the remote device using the provider.
	err := s.Provider.EnsureVRF(ctx, &provider.VRFRequest{
		VRF:            s.VRF,
		ProviderConfig: s.ProviderConfig,
		ImportPolicy:   importPolicy,
		ExportPolicy:   exportPolicy,
	})

	conditions.Set(s.VRF, conditions.FromError(err))

	return err
}

// reconcileRoutingPolicy creates or updates the RoutingPolicy backing an inline
// VRF import/export policy. policy is non-nil; the caller handles removal of a
// cleared policy via deleteRoutingPolicy.
func (r *VRFReconciler) reconcileRoutingPolicy(ctx context.Context, s *vrfScope, suffix string, policy *v1alpha1.VRFPolicySpec) (*v1alpha1.RoutingPolicy, error) {
	rp := &v1alpha1.RoutingPolicy{
		Name:      s.VRF.Name + "-" + suffix,
		Namespace: s.VRF.Namespace,
	}

	if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, rp, func() error {
		rp.Spec = v1alpha1.RoutingPolicySpec{
			DeviceRef:         s.VRF.Spec.DeviceRef,
			ProviderConfigRef: s.VRF.Spec.ProviderConfigRef,
			Name:              policy.Name,
			Statements:        policy.Statements,
		}
		return controllerutil.SetControllerReference(s.VRF, rp, r.Scheme)
	}); err != nil {
		return nil, err
	}

	return rp, nil
}

// deleteRoutingPolicy removes the RoutingPolicy previously created for a VRF
// import/export policy that is no longer set. Owner-reference GC only runs when
// the VRF is deleted, so clearing the inline policy must delete the child
// explicitly, otherwise it (and its device route-policy) would linger.
func (r *VRFReconciler) deleteRoutingPolicy(ctx context.Context, s *vrfScope, suffix string) error {
	name := s.VRF.Name + "-" + suffix

	rp := &v1alpha1.RoutingPolicy{}
	if err := r.Get(ctx, client.ObjectKey{Name: name, Namespace: s.VRF.Namespace}, rp); err != nil {
		return client.IgnoreNotFound(err)
	}
	// Only delete the policy we own, never a user-managed resource that happens
	// to share the derived name.
	if !metav1.IsControlledBy(rp, s.VRF) {
		return nil
	}
	if err := r.Delete(ctx, rp); err != nil {
		return client.IgnoreNotFound(err)
	}
	r.Recorder.Eventf(s.VRF, nil, "Normal", "RoutingPolicyDeleted", "Reconcile", "Deleted routing policy %s", name)
	return nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *VRFReconciler) SetupWithManager(ctx context.Context, mgr ctrl.Manager) error {
	labelSelector := metav1.LabelSelector{}
	if r.WatchFilterValue != "" {
		labelSelector.MatchLabels = map[string]string{v1alpha1.WatchLabel: r.WatchFilterValue}
	}

	filter, err := predicate.LabelSelectorPredicate(labelSelector)
	if err != nil {
		return fmt.Errorf("failed to create label selector predicate: %w", err)
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &v1alpha1.VRF{}, v1alpha1.DeviceRefIndexKey, func(obj client.Object) []string {
		o := obj.(*v1alpha1.VRF)
		return []string{o.Spec.DeviceRef.Name}
	}); err != nil {
		return err
	}

	bldr := ctrl.NewControllerManagedBy(mgr).
		For(&v1alpha1.VRF{}).
		Owns(&v1alpha1.RoutingPolicy{}).
		Named("vrf").
		WithEventFilter(filter)

	for _, gvk := range v1alpha1.VRFDependencies {
		obj := &unstructured.Unstructured{}
		obj.SetGroupVersionKind(gvk)

		bldr = bldr.Watches(
			obj,
			handler.EnqueueRequestsFromMapFunc(r.vrfsForProviderConfig),
			builder.WithPredicates(predicate.ResourceVersionChangedPredicate{}),
		)
	}

	return bldr.
		// Watches enqueues VRFs for updates in referenced Device resources.
		// Triggers on create, delete, and update events when the device's effective pause state changes.
		Watches(
			&v1alpha1.Device{},
			handler.EnqueueRequestsFromMapFunc(r.deviceToVRFs),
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

func (r *VRFReconciler) finalize(ctx context.Context, s *vrfScope) (reterr error) {
	if err := s.Provider.Connect(ctx, s.Connection); err != nil {
		return fmt.Errorf("failed to connect to provider: %w", err)
	}
	defer func() {
		if err := s.Provider.Disconnect(ctx, s.Connection); err != nil {
			reterr = kerrors.NewAggregate([]error{reterr, err})
		}
	}()

	return s.Provider.DeleteVRF(ctx, &provider.DeleteVRFRequest{
		VRF: s.VRF,
	})
}

// deviceToVRFs is a [handler.MapFunc] to be used to enqueue requests for reconciliation
// for VRFs when their referenced Device's effective pause state changes.
func (r *VRFReconciler) deviceToVRFs(ctx context.Context, obj client.Object) []ctrl.Request {
	device, ok := obj.(*v1alpha1.Device)
	if !ok {
		panic(fmt.Sprintf("Expected a Device but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx, "Device", klog.KObj(device))

	list := new(v1alpha1.VRFList)
	if err := r.List(
		ctx, list,
		client.InNamespace(device.Namespace),
		client.MatchingFields{v1alpha1.DeviceRefIndexKey: device.Name},
	); err != nil {
		log.Error(err, "Failed to list VRFs")
		return nil
	}

	requests := make([]ctrl.Request, 0, len(list.Items))
	for _, i := range list.Items {
		log.V(2).Info("Enqueuing VRF for reconciliation", "VRF", klog.KObj(&i))
		requests = append(requests, ctrl.Request{
			Name:      i.Name,
			Namespace: i.Namespace,
		})
	}

	return requests
}

// vrfsForProviderConfig is a [handler.MapFunc] to be used to enqueue requests for reconciliation
// for a VRF to update when one of its referenced provider configurations gets updated.
func (r *VRFReconciler) vrfsForProviderConfig(ctx context.Context, obj client.Object) []reconcile.Request {
	log := ctrl.LoggerFrom(ctx, "Object", klog.KObj(obj))

	list := &v1alpha1.VRFList{}
	if err := r.List(ctx, list, client.InNamespace(obj.GetNamespace())); err != nil {
		log.Error(err, "Failed to list VRFs")
		return nil
	}

	gkv := obj.GetObjectKind().GroupVersionKind()

	var requests []reconcile.Request
	for _, m := range list.Items {
		if m.Spec.ProviderConfigRef != nil &&
			m.Spec.ProviderConfigRef.Name == obj.GetName() &&
			m.Spec.ProviderConfigRef.Kind == gkv.Kind &&
			m.Spec.ProviderConfigRef.APIVersion == gkv.GroupVersion().Identifier() {
			log.V(2).Info("Enqueuing VRF for reconciliation", "VRF", klog.KObj(&m))
			requests = append(requests, reconcile.Request{
				Name:      m.Name,
				Namespace: m.Namespace,
			})
		}
	}

	return requests
}
