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
	"k8s.io/apimachinery/pkg/types"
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

// bgpVrfRefIndexKey is the field index key for BGP.Spec.VrfRef.Name.
const bgpVrfRefIndexKey = ".spec.vrfRef.name"

// bgpRedistributeRoutePolicyIndexKey is the field index key for all
// RoutingPolicy names referenced for redistribution by BGP address families.
const bgpRedistributeRoutePolicyIndexKey = ".spec.addressFamilies.redistributeRoutePolicyRefs"

// BGPReconciler reconciles a BGP object
type BGPReconciler struct {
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

// +kubebuilder:rbac:groups=wireapi.dev,resources=bgp,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=wireapi.dev,resources=bgp/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=wireapi.dev,resources=bgp/finalizers,verbs=update
// +kubebuilder:rbac:groups=wireapi.dev,resources=vrfs,verbs=get;list;watch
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
func (r *BGPReconciler) Reconcile(ctx context.Context, req ctrl.Request) (_ ctrl.Result, reterr error) {
	log := ctrl.LoggerFrom(ctx)
	log.V(3).Info("Reconciling resource")

	obj := new(v1alpha1.BGP)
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

	prov, err := provider.LoadProvider[provider.BGPProvider](device.Spec.Provider)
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

	s := &bgpScope{
		Device:     device,
		BGP:        obj,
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
			// Pass obj.DeepCopy() to avoid Patch() modifying obj and interfering with status update below.
			// Ensure the patch is applied only to the latest resource version of the object by using optimistic locking.
			if err := r.Patch(ctx, obj.DeepCopy(), client.MergeFromWithOptions(orig, client.MergeFromWithOptimisticLock{})); err != nil {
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

// SetupWithManager sets up the controller with the Manager.
func (r *BGPReconciler) SetupWithManager(ctx context.Context, mgr ctrl.Manager) error {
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

	if err := mgr.GetFieldIndexer().IndexField(ctx, &v1alpha1.BGP{}, v1alpha1.DeviceRefIndexKey, func(obj client.Object) []string {
		o := obj.(*v1alpha1.BGP)
		return []string{o.Spec.DeviceRef.Name}
	}); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &v1alpha1.BGP{}, bgpVrfRefIndexKey, func(obj client.Object) []string {
		o := obj.(*v1alpha1.BGP)
		if o.Spec.VrfRef == nil {
			return nil
		}
		return []string{o.Spec.VrfRef.Name}
	}); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &v1alpha1.BGP{}, bgpRedistributeRoutePolicyIndexKey, func(obj client.Object) []string {
		o := obj.(*v1alpha1.BGP)
		if o.Spec.AddressFamilies == nil {
			return nil
		}
		var names []string
		for _, af := range []*v1alpha1.BGPUnicastAddressFamily{
			o.Spec.AddressFamilies.Ipv4Unicast,
			o.Spec.AddressFamilies.Ipv6Unicast,
		} {
			if af == nil {
				continue
			}
			if af.RedistributeDirectRoutes != nil {
				names = append(names, af.RedistributeDirectRoutes.RoutingPolicyRef.Name)
			}
			if af.RedistributeStaticRoutes != nil {
				names = append(names, af.RedistributeStaticRoutes.RoutingPolicyRef.Name)
			}
			if af.RedistributeHostRoutes != nil {
				names = append(names, af.RedistributeHostRoutes.RoutingPolicyRef.Name)
			}

			for _, aggAddr := range af.AggregateAddresses {
				if aggAddr.AttributeMap != nil {
					names = append(names, aggAddr.AttributeMap.RoutingPolicyRef.Name)
				}
			}
		}
		return names
	}); err != nil {
		return err
	}

	bldr := ctrl.NewControllerManagedBy(mgr).
		For(&v1alpha1.BGP{}).
		Named("bgp").
		WithEventFilter(filter)

	for _, gvk := range v1alpha1.BGPDependencies {
		obj := &unstructured.Unstructured{}
		obj.SetGroupVersionKind(gvk)

		bldr = bldr.Watches(
			obj,
			handler.EnqueueRequestsFromMapFunc(r.bgpForProviderConfig),
			builder.WithPredicates(predicate.ResourceVersionChangedPredicate{}),
		)
	}

	return bldr.
		// Watches enqueues BGPs for updates in referenced Device resources.
		// Triggers on create, delete, and update events when the device's effective pause state changes.
		Watches(
			&v1alpha1.Device{},
			handler.EnqueueRequestsFromMapFunc(r.deviceToBGPs),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					return paused.DevicePausedChanged(e.ObjectOld, e.ObjectNew)
				},
				GenericFunc: func(e event.GenericEvent) bool {
					return false
				},
			}),
		).
		// Watches enqueues BGPs for updates in referenced VRF resources.
		// Triggers on create, delete, and update events when the VRF's ready state changes.
		Watches(
			&v1alpha1.VRF{},
			handler.EnqueueRequestsFromMapFunc(r.vrfToBGPs),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					oldVRF := e.ObjectOld.(*v1alpha1.VRF)
					newVRF := e.ObjectNew.(*v1alpha1.VRF)
					return conditions.IsReady(oldVRF) != conditions.IsReady(newVRF)
				},
				GenericFunc: func(e event.GenericEvent) bool {
					return false
				},
			}),
		).
		// Watches enqueues BGPs when a referenced RoutingPolicy is created or deleted.
		// Only triggers on create and delete events since RoutingPolicy names are immutable.
		Watches(
			&v1alpha1.RoutingPolicy{},
			handler.EnqueueRequestsFromMapFunc(r.routingPolicyToBGPs),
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
type bgpScope struct {
	Device         *v1alpha1.Device
	BGP            *v1alpha1.BGP
	Connection     *deviceutil.Connection
	ProviderConfig *provider.ProviderConfig
	Provider       provider.BGPProvider
}

func (r *BGPReconciler) reconcile(ctx context.Context, s *bgpScope) (reterr error) {
	if s.BGP.Labels == nil {
		s.BGP.Labels = make(map[string]string)
	}

	s.BGP.Labels[v1alpha1.DeviceLabel] = s.Device.Name

	// Ensure the BGP is owned by the Device.
	if !controllerutil.HasControllerReference(s.BGP) {
		if err := controllerutil.SetOwnerReference(s.Device, s.BGP, r.Scheme, controllerutil.WithBlockOwnerDeletion(true)); err != nil {
			return err
		}
	}

	defer conditions.RecomputeReady(s.BGP)

	var vrf *v1alpha1.VRF
	var err error
	if s.BGP.Spec.VrfRef != nil {
		vrf, err = r.reconcileVRF(ctx, s.BGP, s.Device)
		if err != nil {
			return err
		}
	}

	var redistDirectPolicies, redistStaticPolicies, redistHostPolicies map[v1alpha1.BGPAddressFamilyType]*v1alpha1.RoutingPolicy
	var aggregateAttributeMaps map[v1alpha1.BGPAddressFamilyType]map[string]*v1alpha1.RoutingPolicy
	if s.BGP.Spec.AddressFamilies != nil {
		redistDirectPolicies, err = r.reconcileRedistributePolicies(ctx, s.BGP, s.Device,
			func(af *v1alpha1.BGPUnicastAddressFamily) *v1alpha1.LocalObjectReference {
				if af.RedistributeDirectRoutes == nil {
					return nil
				}
				return &af.RedistributeDirectRoutes.RoutingPolicyRef
			})
		if err != nil {
			return err
		}
		redistStaticPolicies, err = r.reconcileRedistributePolicies(ctx, s.BGP, s.Device,
			func(af *v1alpha1.BGPUnicastAddressFamily) *v1alpha1.LocalObjectReference {
				if af.RedistributeStaticRoutes == nil {
					return nil
				}
				return &af.RedistributeStaticRoutes.RoutingPolicyRef
			})
		if err != nil {
			return err
		}
		redistHostPolicies, err = r.reconcileRedistributePolicies(ctx, s.BGP, s.Device,
			func(af *v1alpha1.BGPUnicastAddressFamily) *v1alpha1.LocalObjectReference {
				if af.RedistributeHostRoutes == nil {
					return nil
				}
				return &af.RedistributeHostRoutes.RoutingPolicyRef
			})
		if err != nil {
			return err
		}

		aggregateAttributeMaps, err = r.resolveAggregateAddressPolicies(ctx, s.BGP, s.Device)
		if err != nil {
			return err
		}
	}

	if err := s.Provider.Connect(ctx, s.Connection); err != nil {
		return fmt.Errorf("failed to connect to provider: %w", err)
	}
	defer func() {
		if err := s.Provider.Disconnect(ctx, s.Connection); err != nil {
			reterr = kerrors.NewAggregate([]error{reterr, err})
		}
	}()

	// Ensure the BGP is realized on the provider.
	err = s.Provider.EnsureBGP(ctx, &provider.EnsureBGPRequest{
		BGP:                             s.BGP,
		ProviderConfig:                  s.ProviderConfig,
		VRF:                             vrf,
		RedistributeDirectRoutePolicies: redistDirectPolicies,
		RedistributeStaticRoutePolicies: redistStaticPolicies,
		RedistributeHostRoutePolicies:   redistHostPolicies,
		AggregateAttributeMaps:          aggregateAttributeMaps,
	})
	cond := conditions.FromError(err)

	conditions.Set(s.BGP, cond)

	return err
}

func (r *BGPReconciler) finalize(ctx context.Context, s *bgpScope) (reterr error) {
	var vrf *v1alpha1.VRF
	if s.BGP.Spec.VrfRef != nil {
		vrf = new(v1alpha1.VRF)
		if err := r.Get(ctx, types.NamespacedName{
			Name:      s.BGP.Spec.VrfRef.Name,
			Namespace: s.BGP.Namespace,
		}, vrf); err != nil {
			// If the VRF is not found, we can assume it was deleted and with it the BGP reference, so we can proceed with deletion without error.
			return client.IgnoreNotFound(err)
		}
		if vrf.Spec.DeviceRef.Name != s.Device.Name {
			// If the VRF belongs to a different device, the BGP was never successfully reconciled
			// (reconcileVRF would have returned a terminal error), so there is nothing to clean up
			// on the provider. Allow the finalizer to be removed.
			return nil
		}
	}

	if err := s.Provider.Connect(ctx, s.Connection); err != nil {
		return fmt.Errorf("failed to connect to provider: %w", err)
	}
	defer func() {
		if err := s.Provider.Disconnect(ctx, s.Connection); err != nil {
			reterr = kerrors.NewAggregate([]error{reterr, err})
		}
	}()

	return s.Provider.DeleteBGP(ctx, &provider.DeleteBGPRequest{
		BGP: s.BGP,
		VRF: vrf,
	})
}

// reconcileVRF resolves the VRF referenced by the BGP's VrfRef field.
// Returns nil when no VrfRef is set, meaning the default VRF should be used.
// Sets ReadyCondition and returns a terminal error when the VRF is not found or belongs to a different device.
func (r *BGPReconciler) reconcileVRF(ctx context.Context, bgp *v1alpha1.BGP, device *v1alpha1.Device) (*v1alpha1.VRF, error) {
	vrf := new(v1alpha1.VRF)
	if err := r.Get(ctx, types.NamespacedName{
		Name:      bgp.Spec.VrfRef.Name,
		Namespace: bgp.Namespace,
	}, vrf); err != nil {
		if apierrors.IsNotFound(err) {
			conditions.Set(bgp, metav1.Condition{
				Type:    v1alpha1.ConfiguredCondition,
				Status:  metav1.ConditionFalse,
				Reason:  v1alpha1.VRFNotFoundReason,
				Message: fmt.Sprintf("VRF %s not found", bgp.Spec.VrfRef.Name),
			})
			return nil, reconcile.TerminalError(fmt.Errorf("vrf %s not found", bgp.Spec.VrfRef.Name))
		}
		return nil, fmt.Errorf("failed to get VRF %s: %w", bgp.Spec.VrfRef.Name, err)
	}
	if vrf.Spec.DeviceRef.Name != device.Name {
		conditions.Set(bgp, metav1.Condition{
			Type:    v1alpha1.ConfiguredCondition,
			Status:  metav1.ConditionFalse,
			Reason:  v1alpha1.CrossDeviceReferenceReason,
			Message: fmt.Sprintf("VRF %s belongs to device %s, not %s", bgp.Spec.VrfRef.Name, vrf.Spec.DeviceRef.Name, device.Name),
		})
		return nil, reconcile.TerminalError(fmt.Errorf("vrf %s belongs to different device", bgp.Spec.VrfRef.Name))
	}

	if !conditions.IsConfigured(vrf) {
		// VRF uses ReadyCondition as its top-level configured state (no separate ConfiguredCondition).
		conditions.Set(bgp, metav1.Condition{
			Type:    v1alpha1.ConfiguredCondition,
			Status:  metav1.ConditionFalse,
			Reason:  v1alpha1.WaitingForDependenciesReason,
			Message: fmt.Sprintf("Waiting for VRF %s to become ready", bgp.Spec.VrfRef.Name),
		})
		return nil, reconcile.TerminalError(fmt.Errorf("vrf %s is not yet ready", bgp.Spec.VrfRef.Name))
	}

	return vrf, nil
}

// resolveAggregateAddressPolicies resolves the attribute-map RoutingPolicy referenced
// by each aggregate address of the BGP instance's unicast address families. The result
// is keyed by address family and then by aggregate prefix; aggregates without an
// attribute-map are omitted. Sets ConfiguredCondition and returns a terminal error when
// a referenced policy is not found or belongs to a different device.
func (r *BGPReconciler) resolveAggregateAddressPolicies(ctx context.Context, bgp *v1alpha1.BGP, device *v1alpha1.Device) (map[v1alpha1.BGPAddressFamilyType]map[string]*v1alpha1.RoutingPolicy, error) {
	afs := map[v1alpha1.BGPAddressFamilyType]*v1alpha1.BGPUnicastAddressFamily{
		v1alpha1.BGPAddressFamilyIpv4Unicast: bgp.Spec.AddressFamilies.Ipv4Unicast,
		v1alpha1.BGPAddressFamilyIpv6Unicast: bgp.Spec.AddressFamilies.Ipv6Unicast,
	}

	result := make(map[v1alpha1.BGPAddressFamilyType]map[string]*v1alpha1.RoutingPolicy, 2)

	for afType, af := range afs {
		if af == nil {
			continue
		}
		rps := map[string]*v1alpha1.RoutingPolicy{}
		for _, aggAddr := range af.AggregateAddresses {
			if aggAddr.AttributeMap == nil {
				continue
			}
			rp := new(v1alpha1.RoutingPolicy)
			if err := r.Get(ctx, types.NamespacedName{Name: aggAddr.AttributeMap.RoutingPolicyRef.Name, Namespace: bgp.Namespace}, rp); err != nil {
				if apierrors.IsNotFound(err) {
					conditions.Set(bgp, metav1.Condition{
						Type:    v1alpha1.ConfiguredCondition,
						Status:  metav1.ConditionFalse,
						Reason:  v1alpha1.WaitingForDependenciesReason,
						Message: fmt.Sprintf("RoutingPolicy %s not found", aggAddr.AttributeMap.RoutingPolicyRef.Name),
					})
					return nil, reconcile.TerminalError(fmt.Errorf("routing policy %s not found", aggAddr.AttributeMap.RoutingPolicyRef.Name))
				}
				return nil, fmt.Errorf("failed to get routing policy %s: %w", aggAddr.AttributeMap.RoutingPolicyRef.Name, err)
			}
			if rp.Spec.DeviceRef.Name != device.Name {
				conditions.Set(bgp, metav1.Condition{
					Type:    v1alpha1.ConfiguredCondition,
					Status:  metav1.ConditionFalse,
					Reason:  v1alpha1.CrossDeviceReferenceReason,
					Message: fmt.Sprintf("RoutingPolicy %s belongs to device %s, not %s", aggAddr.AttributeMap.RoutingPolicyRef.Name, rp.Spec.DeviceRef.Name, device.Name),
				})
				return nil, reconcile.TerminalError(fmt.Errorf("routing policy %s belongs to different device", aggAddr.AttributeMap.RoutingPolicyRef.Name))
			}

			rps[aggAddr.Prefix.String()] = rp
		}

		result[afType] = rps
	}

	return result, nil
}

// reconcileRedistributePolicies resolves the RoutingPolicyRef returned by ref
// for each unicast address family of the BGP instance. ref returns nil when the
// family has no redistribution of the relevant kind configured.
// Returns a map from BGPAddressFamilyType to the resolved RoutingPolicy.
// Sets ReadyCondition and returns a terminal error when a referenced policy
// is not found or belongs to a different device.
func (r *BGPReconciler) reconcileRedistributePolicies(ctx context.Context, bgp *v1alpha1.BGP, device *v1alpha1.Device, ref func(*v1alpha1.BGPUnicastAddressFamily) *v1alpha1.LocalObjectReference) (map[v1alpha1.BGPAddressFamilyType]*v1alpha1.RoutingPolicy, error) {
	afs := map[v1alpha1.BGPAddressFamilyType]*v1alpha1.BGPUnicastAddressFamily{
		v1alpha1.BGPAddressFamilyIpv4Unicast: bgp.Spec.AddressFamilies.Ipv4Unicast,
		v1alpha1.BGPAddressFamilyIpv6Unicast: bgp.Spec.AddressFamilies.Ipv6Unicast,
	}

	policies := make(map[v1alpha1.BGPAddressFamilyType]*v1alpha1.RoutingPolicy, 2)
	for afType, af := range afs {
		if af == nil {
			continue
		}
		policyRef := ref(af)
		if policyRef == nil {
			continue
		}
		rp := new(v1alpha1.RoutingPolicy)
		if err := r.Get(ctx, types.NamespacedName{Name: policyRef.Name, Namespace: bgp.Namespace}, rp); err != nil {
			if apierrors.IsNotFound(err) {
				conditions.Set(bgp, metav1.Condition{
					Type:    v1alpha1.ConfiguredCondition,
					Status:  metav1.ConditionFalse,
					Reason:  v1alpha1.WaitingForDependenciesReason,
					Message: fmt.Sprintf("RoutingPolicy %s not found", policyRef.Name),
				})
				return nil, reconcile.TerminalError(fmt.Errorf("routing policy %s not found", policyRef.Name))
			}
			return nil, fmt.Errorf("failed to get routing policy %s: %w", policyRef.Name, err)
		}

		if rp.Spec.DeviceRef.Name != device.Name {
			conditions.Set(bgp, metav1.Condition{
				Type:    v1alpha1.ConfiguredCondition,
				Status:  metav1.ConditionFalse,
				Reason:  v1alpha1.CrossDeviceReferenceReason,
				Message: fmt.Sprintf("RoutingPolicy %s belongs to device %s, not %s", policyRef.Name, rp.Spec.DeviceRef.Name, device.Name),
			})
			return nil, reconcile.TerminalError(fmt.Errorf("routing policy %s belongs to different device", policyRef.Name))
		}
		policies[afType] = rp
	}

	return policies, nil
}

// deviceToBGPs is a [handler.MapFunc] to be used to enqueue requests for reconciliation
// for BGPs when their referenced Device's effective pause state changes.
func (r *BGPReconciler) deviceToBGPs(ctx context.Context, obj client.Object) []ctrl.Request {
	device, ok := obj.(*v1alpha1.Device)
	if !ok {
		panic(fmt.Sprintf("Expected a Device but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx, "Device", klog.KObj(device))

	list := new(v1alpha1.BGPList)
	if err := r.List(
		ctx, list,
		client.InNamespace(device.Namespace),
		client.MatchingFields{v1alpha1.DeviceRefIndexKey: device.Name},
	); err != nil {
		log.Error(err, "Failed to list BGPs")
		return nil
	}

	requests := make([]ctrl.Request, 0, len(list.Items))
	for _, i := range list.Items {
		log.V(2).Info("Enqueuing BGP for reconciliation", "BGP", klog.KObj(&i))
		requests = append(requests, ctrl.Request{
			Name:      i.Name,
			Namespace: i.Namespace,
		})
	}

	return requests
}

// bgpForProviderConfig is a [handler.MapFunc] to be used to enqueue requests for reconciliation
// for a BGP to update when one of its referenced provider configurations gets updated.
func (r *BGPReconciler) bgpForProviderConfig(ctx context.Context, obj client.Object) []reconcile.Request {
	log := ctrl.LoggerFrom(ctx, "Object", klog.KObj(obj))

	list := &v1alpha1.BGPList{}
	if err := r.List(ctx, list, client.InNamespace(obj.GetNamespace())); err != nil {
		log.Error(err, "Failed to list BGPs")
		return nil
	}

	gkv := obj.GetObjectKind().GroupVersionKind()

	var requests []reconcile.Request
	for _, m := range list.Items {
		if m.Spec.ProviderConfigRef != nil &&
			m.Spec.ProviderConfigRef.Name == obj.GetName() &&
			m.Spec.ProviderConfigRef.Kind == gkv.Kind &&
			m.Spec.ProviderConfigRef.APIVersion == gkv.GroupVersion().Identifier() {
			log.V(2).Info("Enqueuing BGP for reconciliation", "BGP", klog.KObj(&m))
			requests = append(requests, reconcile.Request{
				Name:      m.Name,
				Namespace: m.Namespace,
			})
		}
	}

	return requests
}

// vrfToBGPs is a [handler.MapFunc] to be used to enqueue requests for reconciliation
// for BGPs when their referenced VRF is created or deleted.
func (r *BGPReconciler) vrfToBGPs(ctx context.Context, obj client.Object) []ctrl.Request {
	vrf, ok := obj.(*v1alpha1.VRF)
	if !ok {
		panic(fmt.Sprintf("Expected a VRF but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx, "VRF", klog.KObj(vrf))

	list := new(v1alpha1.BGPList)
	if err := r.List(
		ctx, list,
		client.InNamespace(vrf.Namespace),
		client.MatchingFields{bgpVrfRefIndexKey: vrf.Name},
	); err != nil {
		log.Error(err, "Failed to list BGPs")
		return nil
	}

	requests := make([]ctrl.Request, 0, len(list.Items))
	for _, b := range list.Items {
		log.V(2).Info("Enqueuing BGP for reconciliation", "BGP", klog.KObj(&b))
		requests = append(requests, ctrl.Request{
			Name:      b.Name,
			Namespace: b.Namespace,
		})
	}
	return requests
}

// routingPolicyToBGPs is a [handler.MapFunc] to be used to enqueue requests for reconciliation
// for BGPs when a RoutingPolicy referenced by one of their address families is created or deleted.
func (r *BGPReconciler) routingPolicyToBGPs(ctx context.Context, obj client.Object) []ctrl.Request {
	rp, ok := obj.(*v1alpha1.RoutingPolicy)
	if !ok {
		panic(fmt.Sprintf("Expected a RoutingPolicy but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx, "RoutingPolicy", klog.KObj(rp))

	list := new(v1alpha1.BGPList)
	if err := r.List(
		ctx, list,
		client.InNamespace(rp.Namespace),
		client.MatchingFields{bgpRedistributeRoutePolicyIndexKey: rp.Name},
	); err != nil {
		log.Error(err, "Failed to list BGPs")
		return nil
	}

	requests := make([]ctrl.Request, 0, len(list.Items))
	for _, b := range list.Items {
		log.V(2).Info("Enqueuing BGP for reconciliation", "BGP", klog.KObj(&b))
		requests = append(requests, ctrl.Request{
			Name:      b.Name,
			Namespace: b.Namespace,
		})
	}
	return requests
}
