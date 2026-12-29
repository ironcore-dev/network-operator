// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package nx

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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

	nxv1alpha1 "github.com/ironcore-dev/network-operator/api/cisco/nx/v1alpha1"
	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/apistatus"
	"github.com/ironcore-dev/network-operator/internal/conditions"
	corecontroller "github.com/ironcore-dev/network-operator/internal/controller/core"
	"github.com/ironcore-dev/network-operator/internal/deviceutil"
	"github.com/ironcore-dev/network-operator/internal/paused"
	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/provider/cisco/nxos"
	"github.com/ironcore-dev/network-operator/internal/resourcelock"
)

// BorderGatewayReconciler reconciles a BorderGateway object
type BorderGatewayReconciler struct {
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

// +kubebuilder:rbac:groups=nx.cisco.wireapi.dev,resources=bordergateways,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=nx.cisco.wireapi.dev,resources=bordergateways/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=nx.cisco.wireapi.dev,resources=bordergateways/finalizers,verbs=update
// +kubebuilder:rbac:groups=wireapi.dev,resources=bgp,verbs=get;list;watch
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.20.2/pkg/reconcile
//
// For more details about the method shape, read up here:
// - https://ahmet.im/blog/controller-pitfalls/#reconcile-method-shape
func (r *BorderGatewayReconciler) Reconcile(ctx context.Context, req ctrl.Request) (_ ctrl.Result, reterr error) {
	log := ctrl.LoggerFrom(ctx)
	log.V(3).Info("Reconciling resource")

	obj := new(nxv1alpha1.BorderGateway)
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

	prov, err := provider.LoadProvider[Provider](device.Spec.Provider)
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
			return ctrl.Result{RequeueAfter: corecontroller.Jitter(time.Second), Priority: new(corecontroller.LockWaitPriorityDefault)}, nil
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

	s := &borderGatewayScope{
		Device:        device,
		BorderGateway: obj,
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

var (
	borderGatewaySourceInterfaceRefKey       = ".spec.sourceInterfaceRef.name"
	borderGatewayInterconnectInterfaceRefKey = ".spec.interconnectInterfaceRefs.name"
	borderGatewayBGPPeerRefKey               = ".spec.bgpPeerRefs.name"
)

// SetupWithManager sets up the controller with the Manager.
func (r *BorderGatewayReconciler) SetupWithManager(ctx context.Context, mgr ctrl.Manager) error {
	labelSelector := metav1.LabelSelector{}
	if r.WatchFilterValue != "" {
		labelSelector.MatchLabels = map[string]string{v1alpha1.WatchLabel: r.WatchFilterValue}
	}

	filter, err := predicate.LabelSelectorPredicate(labelSelector)
	if err != nil {
		return fmt.Errorf("failed to create label selector predicate: %w", err)
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &nxv1alpha1.BorderGateway{}, v1alpha1.DeviceRefIndexKey, func(obj client.Object) []string {
		bg := obj.(*nxv1alpha1.BorderGateway)
		return []string{bg.Spec.DeviceRef.Name}
	}); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &nxv1alpha1.BorderGateway{}, borderGatewaySourceInterfaceRefKey, func(obj client.Object) []string {
		bg := obj.(*nxv1alpha1.BorderGateway)
		return []string{bg.Spec.SourceInterfaceRef.Name}
	}); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &nxv1alpha1.BorderGateway{}, borderGatewayInterconnectInterfaceRefKey, func(obj client.Object) []string {
		bg := obj.(*nxv1alpha1.BorderGateway)
		refs := make([]string, 0, len(bg.Spec.InterconnectInterfaceRefs))
		for _, ref := range bg.Spec.InterconnectInterfaceRefs {
			refs = append(refs, ref.Name)
		}
		return refs
	}); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &nxv1alpha1.BorderGateway{}, borderGatewayBGPPeerRefKey, func(obj client.Object) []string {
		bg := obj.(*nxv1alpha1.BorderGateway)
		refs := make([]string, 0, len(bg.Spec.BGPPeerRefs))
		for _, ref := range bg.Spec.BGPPeerRefs {
			refs = append(refs, ref.Name)
		}
		return refs
	}); err != nil {
		return err
	}

	return ctrl.NewControllerManagedBy(mgr).
		For(&nxv1alpha1.BorderGateway{}).
		Named("bordergateway").
		WithEventFilter(filter).
		// Watches enqueues BorderGateways for updates in referenced source Interface resources.
		// Triggers on create, delete, and Configured condition transitions, so the multisite
		// source interface is applied as soon as the loopback exists on the device.
		Watches(
			&v1alpha1.Interface{},
			handler.EnqueueRequestsFromMapFunc(r.sourceInterfaceToBorderGateway),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					oldIntf, okOld := e.ObjectOld.(*v1alpha1.Interface)
					newIntf, okNew := e.ObjectNew.(*v1alpha1.Interface)
					return okOld && okNew && conditions.IsConfigured(oldIntf) != conditions.IsConfigured(newIntf)
				},
				GenericFunc: func(e event.GenericEvent) bool {
					return false
				},
			}),
		).
		// Watches enqueues BorderGateways for updates in referenced interconnect Interface resources.
		// Only triggers on create and delete events since interface names are immutable.
		Watches(
			&v1alpha1.Interface{},
			handler.EnqueueRequestsFromMapFunc(r.interconnectInterfaceToBorderGateway),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					return false
				},
				GenericFunc: func(e event.GenericEvent) bool {
					return false
				},
			}),
		).
		// Watches enqueues BorderGateways for updates in referenced BGPPeer resources.
		// Triggers on create, delete, and Configured condition transitions so peer-type
		// realization retries once a peer is configured on the device.
		Watches(
			&v1alpha1.BGPPeer{},
			handler.EnqueueRequestsFromMapFunc(r.bgpPeerToBorderGateway),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					oldPeer, okOld := e.ObjectOld.(*v1alpha1.BGPPeer)
					newPeer, okNew := e.ObjectNew.(*v1alpha1.BGPPeer)
					return okOld && okNew && conditions.IsConfigured(oldPeer) != conditions.IsConfigured(newPeer)
				},
				GenericFunc: func(e event.GenericEvent) bool {
					return false
				},
			}),
		).
		// Watches enqueues BorderGateways when a BGP on the same device is created,
		// deleted, or changes its VrfRef.
		Watches(
			&v1alpha1.BGP{},
			handler.EnqueueRequestsFromMapFunc(r.bgpToBorderGateways),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					oldBGP, okOld := e.ObjectOld.(*v1alpha1.BGP)
					newBGP, okNew := e.ObjectNew.(*v1alpha1.BGP)
					return okOld && okNew && !equality.Semantic.DeepEqual(oldBGP.Spec.VrfRef, newBGP.Spec.VrfRef)
				},
				GenericFunc: func(e event.GenericEvent) bool {
					return false
				},
			}),
		).
		// Watches enqueues BorderGateways when a NetworkVirtualizationEdge on the same device
		// is created, deleted, or changes its Configured condition.
		Watches(
			&v1alpha1.NetworkVirtualizationEdge{},
			handler.EnqueueRequestsFromMapFunc(r.nveToBorderGateways),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					oldNVE, okOld := e.ObjectOld.(*v1alpha1.NetworkVirtualizationEdge)
					newNVE, okNew := e.ObjectNew.(*v1alpha1.NetworkVirtualizationEdge)
					return okOld && okNew && conditions.IsConfigured(oldNVE) != conditions.IsConfigured(newNVE)
				},
				GenericFunc: func(e event.GenericEvent) bool {
					return false
				},
			}),
		).
		// Watches enqueues BorderGateways for updates in referenced Device resources.
		// Triggers on create, delete, and update events when the device's effective pause state changes.
		Watches(
			&v1alpha1.Device{},
			handler.EnqueueRequestsFromMapFunc(r.deviceToBorderGateways),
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
type borderGatewayScope struct {
	Device        *v1alpha1.Device
	BorderGateway *nxv1alpha1.BorderGateway
	Connection    *deviceutil.Connection
	Provider      Provider
}

func (r *BorderGatewayReconciler) reconcile(ctx context.Context, s *borderGatewayScope) (reterr error) {
	if s.BorderGateway.Labels == nil {
		s.BorderGateway.Labels = make(map[string]string)
	}

	s.BorderGateway.Labels[v1alpha1.DeviceLabel] = s.Device.Name

	// Ensure the BorderGateway is owned by the Device.
	if !controllerutil.HasControllerReference(s.BorderGateway) {
		if err := controllerutil.SetOwnerReference(s.Device, s.BorderGateway, r.Scheme, controllerutil.WithBlockOwnerDeletion(true)); err != nil {
			return err
		}
	}

	defer conditions.RecomputeReady(s.BorderGateway)

	sourceInterface, err := r.reconcileSourceInterface(ctx, s)
	if err != nil {
		return err
	}

	interconnectInterfaces, err := r.reconcileInterconnectInterfaces(ctx, s)
	if err != nil {
		return err
	}

	bgpPeers, err := r.reconcileBGPPeers(ctx, s)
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

	// Ensure the BorderGateway is realized on the provider.
	err = s.Provider.EnsureBorderGatewaySettings(ctx, &nxos.BorderGatewaySettingsRequest{
		BorderGateway:   s.BorderGateway,
		SourceInterface: sourceInterface,
		Interconnects:   interconnectInterfaces,
		Peers:           bgpPeers,
	})

	cond := conditions.FromError(err)

	conditions.Set(s.BorderGateway, cond)

	return err
}

// reconcileSourceInterface ensures that the referenced source interface exists, belongs to the same device,
// and is of type Loopback.
func (r *BorderGatewayReconciler) reconcileSourceInterface(ctx context.Context, s *borderGatewayScope) (*v1alpha1.Interface, error) {
	key := client.ObjectKey{
		Name:      s.BorderGateway.Spec.SourceInterfaceRef.Name,
		Namespace: s.BorderGateway.Namespace,
	}

	intf := new(v1alpha1.Interface)
	if err := r.Get(ctx, key, intf); err != nil {
		if apierrors.IsNotFound(err) {
			conditions.Set(s.BorderGateway, metav1.Condition{
				Type:    v1alpha1.ConfiguredCondition,
				Status:  metav1.ConditionFalse,
				Reason:  v1alpha1.InterfaceNotFoundReason,
				Message: fmt.Sprintf("source interface %q not found", key),
			})
			return nil, reconcile.TerminalError(fmt.Errorf("source interface %q not found", key))
		}
		return nil, fmt.Errorf("failed to get source interface %q: %w", key, err)
	}

	if intf.Spec.DeviceRef.Name != s.Device.Name {
		conditions.Set(s.BorderGateway, metav1.Condition{
			Type:    v1alpha1.ConfiguredCondition,
			Status:  metav1.ConditionFalse,
			Reason:  v1alpha1.CrossDeviceReferenceReason,
			Message: fmt.Sprintf("source interface %q does not belong to device %q", intf.Name, s.Device.Name),
		})
		return nil, reconcile.TerminalError(fmt.Errorf("source interface %q does not belong to device %q", intf.Name, s.Device.Name))
	}

	if intf.Spec.Type != v1alpha1.InterfaceTypeLoopback {
		conditions.Set(s.BorderGateway, metav1.Condition{
			Type:    v1alpha1.ConfiguredCondition,
			Status:  metav1.ConditionFalse,
			Reason:  v1alpha1.InvalidInterfaceTypeReason,
			Message: fmt.Sprintf("source interface %q is not of type Loopback, got %q", intf.Name, intf.Spec.Type),
		})
		return nil, reconcile.TerminalError(fmt.Errorf("source interface %q is not of type Loopback, got %q", intf.Name, intf.Spec.Type))
	}

	return intf, nil
}

// reconcileInterconnectInterfaces ensures that all interconnect interfaces exist and belong to the same device.
func (r *BorderGatewayReconciler) reconcileInterconnectInterfaces(ctx context.Context, s *borderGatewayScope) ([]nxos.BorderGatewayInterconnect, error) {
	interconnects := make([]nxos.BorderGatewayInterconnect, 0, len(s.BorderGateway.Spec.InterconnectInterfaceRefs))
	for _, ref := range s.BorderGateway.Spec.InterconnectInterfaceRefs {
		intf := new(v1alpha1.Interface)
		if err := r.Get(ctx, client.ObjectKey{Name: ref.Name, Namespace: s.BorderGateway.Namespace}, intf); err != nil {
			if apierrors.IsNotFound(err) {
				conditions.Set(s.BorderGateway, metav1.Condition{
					Type:    v1alpha1.ConfiguredCondition,
					Status:  metav1.ConditionFalse,
					Reason:  v1alpha1.InterfaceNotFoundReason,
					Message: fmt.Sprintf("interconnect interface %q not found", ref.Name),
				})
				return nil, reconcile.TerminalError(fmt.Errorf("interconnect interface %q not found", ref.Name))
			}
			return nil, fmt.Errorf("failed to get interconnect interface %q: %w", ref.Name, err)
		}

		if intf.Spec.DeviceRef.Name != s.Device.Name {
			conditions.Set(s.BorderGateway, metav1.Condition{
				Type:    v1alpha1.ConfiguredCondition,
				Status:  metav1.ConditionFalse,
				Reason:  v1alpha1.CrossDeviceReferenceReason,
				Message: fmt.Sprintf("interconnect interface %q does not belong to device %q", intf.Name, s.Device.Name),
			})
			return nil, reconcile.TerminalError(fmt.Errorf("interconnect interface %q does not belong to device %q", intf.Name, s.Device.Name))
		}

		if intf.Spec.Type != v1alpha1.InterfaceTypePhysical {
			conditions.Set(s.BorderGateway, metav1.Condition{
				Type:    v1alpha1.ConfiguredCondition,
				Status:  metav1.ConditionFalse,
				Reason:  v1alpha1.InvalidInterfaceTypeReason,
				Message: fmt.Sprintf("interconnect interface %q is not of type Physical, got %q", intf.Name, intf.Spec.Type),
			})
			return nil, reconcile.TerminalError(fmt.Errorf("interconnect interface %q is not of type Physical, got %q", intf.Name, intf.Spec.Type))
		}

		interconnects = append(interconnects, nxos.BorderGatewayInterconnect{
			Interface: intf,
			Tracking:  ref.Tracking,
		})
	}

	return interconnects, nil
}

// reconcileBGPPeers ensures that all BGP peers exist and belong to the same device.
func (r *BorderGatewayReconciler) reconcileBGPPeers(ctx context.Context, s *borderGatewayScope) ([]nxos.BorderGatewayPeer, error) {
	peers := make([]nxos.BorderGatewayPeer, 0, len(s.BorderGateway.Spec.BGPPeerRefs))
	for _, ref := range s.BorderGateway.Spec.BGPPeerRefs {
		peer := new(v1alpha1.BGPPeer)
		if err := r.Get(ctx, client.ObjectKey{Name: ref.Name, Namespace: s.BorderGateway.Namespace}, peer); err != nil {
			if apierrors.IsNotFound(err) {
				conditions.Set(s.BorderGateway, metav1.Condition{
					Type:    v1alpha1.ConfiguredCondition,
					Status:  metav1.ConditionFalse,
					Reason:  v1alpha1.BGPPeerNotFoundReason,
					Message: fmt.Sprintf("BGP peer %q not found", ref.Name),
				})
				return nil, reconcile.TerminalError(fmt.Errorf("BGP peer %q not found", ref.Name))
			}
			return nil, fmt.Errorf("failed to get BGP peer %q: %w", ref.Name, err)
		}

		if peer.Spec.DeviceRef.Name != s.Device.Name {
			conditions.Set(s.BorderGateway, metav1.Condition{
				Type:    v1alpha1.ConfiguredCondition,
				Status:  metav1.ConditionFalse,
				Reason:  v1alpha1.CrossDeviceReferenceReason,
				Message: fmt.Sprintf("BGP peer %q does not belong to device %q", peer.Name, s.Device.Name),
			})
			return nil, reconcile.TerminalError(fmt.Errorf("BGP peer %q does not belong to device %q", peer.Name, s.Device.Name))
		}

		bgp := new(v1alpha1.BGP)
		if err := r.Get(ctx, client.ObjectKey{Name: peer.Spec.BgpRef.Name, Namespace: s.BorderGateway.Namespace}, bgp); err != nil {
			if apierrors.IsNotFound(err) {
				conditions.Set(s.BorderGateway, metav1.Condition{
					Type:    v1alpha1.ConfiguredCondition,
					Status:  metav1.ConditionFalse,
					Reason:  v1alpha1.BGPNotFoundReason,
					Message: fmt.Sprintf("BGP %q referenced by peer %q not found", peer.Spec.BgpRef.Name, peer.Name),
				})
				return nil, reconcile.TerminalError(fmt.Errorf("BGP %q referenced by peer %q not found", peer.Spec.BgpRef.Name, peer.Name))
			}
			return nil, fmt.Errorf("failed to get BGP %q for peer %q: %w", peer.Spec.BgpRef.Name, peer.Name, err)
		}

		if bgp.Spec.DeviceRef.Name != s.Device.Name {
			conditions.Set(s.BorderGateway, metav1.Condition{
				Type:    v1alpha1.ConfiguredCondition,
				Status:  metav1.ConditionFalse,
				Reason:  v1alpha1.CrossDeviceReferenceReason,
				Message: fmt.Sprintf("BGP %q referenced by peer %q does not belong to device %q", bgp.Name, peer.Name, s.Device.Name),
			})
			return nil, reconcile.TerminalError(fmt.Errorf("BGP %q referenced by peer %q does not belong to device %q", bgp.Name, peer.Name, s.Device.Name))
		}

		peers = append(peers, nxos.BorderGatewayPeer{
			BGPPeer:  peer,
			BGP:      bgp,
			PeerType: ref.PeerType,
		})
	}

	return peers, nil
}

func (r *BorderGatewayReconciler) finalize(ctx context.Context, s *borderGatewayScope) (reterr error) {
	if err := s.Provider.Connect(ctx, s.Connection); err != nil {
		return fmt.Errorf("failed to connect to provider: %w", err)
	}
	defer func() {
		if err := s.Provider.Disconnect(ctx, s.Connection); err != nil {
			reterr = kerrors.NewAggregate([]error{reterr, err})
		}
	}()

	return s.Provider.ResetBorderGatewaySettings(ctx)
}

// sourceInterfaceToBorderGateway is a [handler.MapFunc] to be used to enqueue requests for reconciliation
// for a BorderGateway to update when its referenced source Interface changes.
func (r *BorderGatewayReconciler) sourceInterfaceToBorderGateway(ctx context.Context, obj client.Object) []ctrl.Request {
	intf, ok := obj.(*v1alpha1.Interface)
	if !ok {
		panic(fmt.Sprintf("Expected an Interface but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx, "Source Interface", klog.KObj(intf))

	bgws := new(nxv1alpha1.BorderGatewayList)
	if err := r.List(ctx, bgws, client.InNamespace(intf.Namespace), client.MatchingFields{borderGatewaySourceInterfaceRefKey: intf.Name}); err != nil {
		log.Error(err, "Failed to list BorderGateways")
		return nil
	}

	requests := []ctrl.Request{}
	for i := range bgws.Items {
		bg := &bgws.Items[i]
		if bg.Spec.SourceInterfaceRef.Name == intf.Name {
			log.V(2).Info("Enqueuing BorderGateway for reconciliation", "BorderGateway", klog.KObj(bg))
			requests = append(requests, ctrl.Request{
				Name:      bg.Name,
				Namespace: bg.Namespace,
			})
		}
	}

	return requests
}

// interconnectInterfaceToBorderGateway is a [handler.MapFunc] to be used to enqueue requests for reconciliation
// for a BorderGateway to update when one of its referenced interconnect interfaces changes.
func (r *BorderGatewayReconciler) interconnectInterfaceToBorderGateway(ctx context.Context, obj client.Object) []ctrl.Request {
	intf, ok := obj.(*v1alpha1.Interface)
	if !ok {
		panic(fmt.Sprintf("Expected an Interface but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx, "Interconnect Interface", klog.KObj(intf))

	bgws := new(nxv1alpha1.BorderGatewayList)
	if err := r.List(ctx, bgws, client.InNamespace(intf.Namespace), client.MatchingFields{borderGatewayInterconnectInterfaceRefKey: intf.Name}); err != nil {
		log.Error(err, "Failed to list BorderGateways")
		return nil
	}

	requests := []ctrl.Request{}
	for i := range bgws.Items {
		bg := &bgws.Items[i]
		if slices.ContainsFunc(bg.Spec.InterconnectInterfaceRefs, func(ref nxv1alpha1.InterconnectInterfaceReference) bool {
			return ref.Name == intf.Name
		}) {
			log.V(2).Info("Enqueuing BorderGateway for reconciliation", "BorderGateway", klog.KObj(bg))
			requests = append(requests, ctrl.Request{
				Name:      bg.Name,
				Namespace: bg.Namespace,
			})
		}
	}

	return requests
}

// bgpPeerToBorderGateway is a [handler.MapFunc] to be used to enqueue requests for reconciliation
// for a BorderGateway to update when one of its referenced BGP peers changes.
func (r *BorderGatewayReconciler) bgpPeerToBorderGateway(ctx context.Context, obj client.Object) []ctrl.Request {
	peer, ok := obj.(*v1alpha1.BGPPeer)
	if !ok {
		panic(fmt.Sprintf("Expected a BGPPeer but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx, "BGP Peer", klog.KObj(peer))

	bgws := new(nxv1alpha1.BorderGatewayList)
	if err := r.List(ctx, bgws, client.InNamespace(peer.Namespace), client.MatchingFields{borderGatewayBGPPeerRefKey: peer.Name}); err != nil {
		log.Error(err, "Failed to list BorderGateways")
		return nil
	}

	requests := []ctrl.Request{}
	for _, bg := range bgws.Items {
		if slices.ContainsFunc(bg.Spec.BGPPeerRefs, func(ref nxv1alpha1.BGPPeerReference) bool {
			return ref.Name == peer.Name
		}) {
			log.V(2).Info("Enqueuing BorderGateway for reconciliation", "BorderGateway", klog.KObj(&bg))
			requests = append(requests, ctrl.Request{
				Name:      bg.Name,
				Namespace: bg.Namespace,
			})
		}
	}

	return requests
}

// bgpToBorderGateways is a [handler.MapFunc] to enqueue BorderGateways on the same device
// when a BGP is created, deleted, or changes its VrfRef.
func (r *BorderGatewayReconciler) bgpToBorderGateways(ctx context.Context, obj client.Object) []ctrl.Request {
	bgp, ok := obj.(*v1alpha1.BGP)
	if !ok {
		panic(fmt.Sprintf("Expected a BGP but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx, "BGP", klog.KObj(bgp))

	list := new(nxv1alpha1.BorderGatewayList)
	if err := r.List(
		ctx, list,
		client.InNamespace(bgp.Namespace),
		client.MatchingFields{v1alpha1.DeviceRefIndexKey: bgp.Spec.DeviceRef.Name},
	); err != nil {
		log.Error(err, "Failed to list BorderGateways")
		return nil
	}

	requests := make([]ctrl.Request, 0, len(list.Items))
	for i := range list.Items {
		bg := &list.Items[i]
		log.V(2).Info("Enqueuing BorderGateway for reconciliation", "BorderGateway", klog.KObj(bg))
		requests = append(requests, ctrl.Request{
			Name:      bg.Name,
			Namespace: bg.Namespace,
		})
	}

	return requests
}

// nveToBorderGateways is a [handler.MapFunc] to be used to enqueue requests for reconciliation
// for BorderGateways on the same device when a NetworkVirtualizationEdge changes.
func (r *BorderGatewayReconciler) nveToBorderGateways(ctx context.Context, obj client.Object) []ctrl.Request {
	nve, ok := obj.(*v1alpha1.NetworkVirtualizationEdge)
	if !ok {
		panic(fmt.Sprintf("Expected a NetworkVirtualizationEdge but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx, "NetworkVirtualizationEdge", klog.KObj(nve))

	list := new(nxv1alpha1.BorderGatewayList)
	if err := r.List(
		ctx, list,
		client.InNamespace(nve.Namespace),
		client.MatchingFields{v1alpha1.DeviceRefIndexKey: nve.Spec.DeviceRef.Name},
	); err != nil {
		log.Error(err, "Failed to list BorderGateways")
		return nil
	}

	requests := make([]ctrl.Request, 0, len(list.Items))
	for i := range list.Items {
		bg := &list.Items[i]
		log.V(2).Info("Enqueuing BorderGateway for reconciliation", "BorderGateway", klog.KObj(bg))
		requests = append(requests, ctrl.Request{
			Name:      bg.Name,
			Namespace: bg.Namespace,
		})
	}

	return requests
}

// deviceToBorderGateways is a [handler.MapFunc] to be used to enqueue requests for reconciliation
// for BorderGateways when their referenced Device's effective pause state changes.
func (r *BorderGatewayReconciler) deviceToBorderGateways(ctx context.Context, obj client.Object) []ctrl.Request {
	device, ok := obj.(*v1alpha1.Device)
	if !ok {
		panic(fmt.Sprintf("Expected a Device but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx, "Device", klog.KObj(device))

	list := new(nxv1alpha1.BorderGatewayList)
	if err := r.List(
		ctx, list,
		client.InNamespace(device.Namespace),
		client.MatchingFields{v1alpha1.DeviceRefIndexKey: device.Name},
	); err != nil {
		log.Error(err, "Failed to list BorderGateways")
		return nil
	}

	requests := make([]ctrl.Request, 0, len(list.Items))
	for _, i := range list.Items {
		log.V(2).Info("Enqueuing BorderGateway for reconciliation", "BorderGateway", klog.KObj(&i))
		requests = append(requests, ctrl.Request{
			Name:      i.Name,
			Namespace: i.Namespace,
		})
	}

	return requests
}
