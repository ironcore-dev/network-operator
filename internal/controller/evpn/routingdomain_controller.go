// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package evpn

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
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

// RoutingDomainReconciler reconciles a RoutingDomain object
type RoutingDomainReconciler struct {
	client.Client
	Scheme *runtime.Scheme

	// WatchFilterValue is the label value used to filter events prior to reconciliation.
	WatchFilterValue string

	// Recorder is used to record events for the controller.
	// More info: https://book.kubebuilder.io/reference/raising-events
	Recorder events.EventRecorder
}

// +kubebuilder:rbac:groups=overlay.wireapi.dev,resources=routingdomains,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=overlay.wireapi.dev,resources=routingdomains/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=overlay.wireapi.dev,resources=routingdomains/finalizers,verbs=update
// +kubebuilder:rbac:groups=overlay.wireapi.dev,resources=networks,verbs=get;list;watch
// +kubebuilder:rbac:groups=overlay.wireapi.dev,resources=networkattachments,verbs=get;list;watch
// +kubebuilder:rbac:groups=pool.wireapi.dev,resources=claims,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=evpn.wireapi.dev,resources=fabrics,verbs=get;list;watch
// +kubebuilder:rbac:groups=evpn.wireapi.dev,resources=interconnects,verbs=get;list;watch
// +kubebuilder:rbac:groups=wireapi.dev,resources=interfaces,verbs=get;list;watch
// +kubebuilder:rbac:groups=wireapi.dev,resources=bgp,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=wireapi.dev,resources=routingpolicies,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=nx.cisco.wireapi.dev,resources=bgpconfigs,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.24.1/pkg/reconcile
func (r *RoutingDomainReconciler) Reconcile(ctx context.Context, req ctrl.Request) (_ ctrl.Result, reterr error) {
	log := ctrl.LoggerFrom(ctx)
	log.Info("Reconciling resource")

	rd := &overlayv1alpha1.RoutingDomain{}
	if err := r.Get(ctx, req.NamespacedName, rd); err != nil {
		if apierrors.IsNotFound(err) {
			log.Info("Resource not found. Ignoring since object must be deleted")
			return ctrl.Result{}, nil
		}
		// Error reading the object - requeue the request.
		log.Error(err, "Failed to get resource")
		return ctrl.Result{}, err
	}

	if !rd.DeletionTimestamp.IsZero() {
		log.Info("Resource is being deleted, skipping reconciliation")
		if controllerutil.ContainsFinalizer(rd, evpnv1alpha1.FinalizerName) {
			done, err := r.finalize(ctx, rd)
			if err != nil {
				log.Error(err, "Failed to finalize resource")
				return ctrl.Result{}, err
			}
			if !done {
				// Deletion events of the owned resources re-enqueue the RoutingDomain until they are gone.
				return ctrl.Result{}, nil
			}
			controllerutil.RemoveFinalizer(rd, evpnv1alpha1.FinalizerName)
			if err := r.Update(ctx, rd); err != nil {
				log.Error(err, "Failed to remove finalizer from resource")
				return ctrl.Result{}, err
			}
		}
		return ctrl.Result{}, nil
	}

	// More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/finalizers
	if !controllerutil.ContainsFinalizer(rd, evpnv1alpha1.FinalizerName) {
		controllerutil.AddFinalizer(rd, evpnv1alpha1.FinalizerName)
		if err := r.Update(ctx, rd); err != nil {
			log.Error(err, "Failed to add finalizer to resource")
			return ctrl.Result{}, err
		}
		log.Info("Added finalizer to resource")
		return ctrl.Result{}, nil
	}

	orig := rd.DeepCopy()
	if conditions.InitializeConditions(rd, v1alpha1.ReadyCondition, evpnv1alpha1.EncapsulationAllocatedCondition, evpnv1alpha1.RealizedCondition) {
		log.V(1).Info("Initializing status conditions")
		return ctrl.Result{}, r.Status().Update(ctx, rd)
	}

	defer func() {
		if !equality.Semantic.DeepEqual(orig.Status, rd.Status) {
			// Pass obj.DeepCopy() to avoid Patch() modifying obj and interfering with metadata update below
			if err := r.Status().Patch(ctx, rd.DeepCopy(), client.MergeFrom(orig)); err != nil {
				log.Error(err, "Failed to update status")
				reterr = kerrors.NewAggregate([]error{reterr, err})
			}
		}
		if !equality.Semantic.DeepEqual(orig.ObjectMeta, rd.ObjectMeta) {
			if err := r.Patch(ctx, rd, client.MergeFrom(orig)); err != nil {
				log.Error(err, "Failed to update resource metadata")
				reterr = kerrors.NewAggregate([]error{reterr, err})
			}
		}
	}()

	if err := r.reconcile(ctx, rd); err != nil {
		log.Error(err, "Failed to reconcile resource")
		return ctrl.Result{}, err
	}

	return ctrl.Result{}, nil
}

func (r *RoutingDomainReconciler) reconcile(ctx context.Context, rd *overlayv1alpha1.RoutingDomain) error {
	defer conditions.RecomputeReady(rd)

	networkCount, devices, err := r.resolveDevicesAndNetworks(ctx, rd)
	if err != nil {
		return fmt.Errorf("resolve devices and networks for routing domain %q: %w", rd.Name, err)
	}
	rd.Status.NetworkCount = int32(networkCount) // #nosec G115 -- the number of Networks is bounded by the API server.

	if len(devices) == 0 {
		msg := "RoutingDomain is not in use by any Network or no Devices are selected"
		conditions.Set(rd, metav1.Condition{
			Type:    evpnv1alpha1.EncapsulationAllocatedCondition,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.NoResourcesReason,
			Message: msg,
		})
		conditions.Set(rd, metav1.Condition{
			Type:    evpnv1alpha1.RealizedCondition,
			Status:  metav1.ConditionFalse,
			Reason:  evpnv1alpha1.NoResourcesReason,
			Message: msg,
		})
		rd.Status.Encapsulations = nil
		rd.Status.DeviceCount = &overlayv1alpha1.DeviceCounts{}
		return r.deleteStaleResources(ctx, rd, nil)
	}

	vni, routeTargets, fabrics, err := r.reconcileEncapsulation(ctx, rd, devices)
	if err != nil && !errors.Is(err, reconcile.TerminalError(nil)) {
		// Transient errors keep the last observed status.
		return err
	}
	if fabrics == nil {
		// Without an encapsulation the routing context is left untouched, so Realized
		// reports the routing context that is still present on the Devices.
		rd.Status.Encapsulations = nil
		realized, countErr := r.countRealized(ctx, rd, devices)
		if countErr != nil {
			return errors.Join(err, countErr)
		}
		reportRealized(rd, realized, len(devices), "Waiting for encapsulation allocation", nil, nil)
		return err
	}

	realized, pendingDeps, conflicts, err := r.reconcileRoutingContext(ctx, rd, devices, fabrics, vni, routeTargets)
	if err != nil {
		return fmt.Errorf("reconcile routing context for routing domain %q: %w", rd.Name, err)
	}

	if err := r.deleteStaleResources(ctx, rd, devices); err != nil {
		return fmt.Errorf("delete stale resources for routing domain %q: %w", rd.Name, err)
	}

	reportRealized(rd, realized, len(devices), fmt.Sprintf("Waiting for VRF, EVPNInstance and BGP to be realized on %d Devices", len(devices)), pendingDeps, conflicts)
	return nil
}

// reconcileEncapsulation claims the VNI of the RoutingDomain and reports it as the VXLAN encapsulation.
// When the RoutingDomain spans multiple Fabrics, active Interconnect Border Gateway member Devices
// are added to devices and fabrics so the VRF, L3VNI, and VRF BGP are realized port-free on BGWs.
// It returns a nil map if the encapsulation is not allocated yet; the EncapsulationAllocated condition reports why.
func (r *RoutingDomainReconciler) reconcileEncapsulation(ctx context.Context, rd *overlayv1alpha1.RoutingDomain, devices map[string]*v1alpha1.Device) (uint64, map[string]string, map[string]*evpnv1alpha1.Fabric, error) {
	fabrics, err := resolveFabrics(ctx, r.Client, rd, evpnv1alpha1.EncapsulationAllocatedCondition, rd.GetNamespace(), devices)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("resolve fabrics for routing domain %q: %w", rd.Name, err)
	}

	attachedFabrics := uniqueFabrics(fabrics)
	if len(attachedFabrics) > 1 {
		if err := r.extendDevicesWithInterconnectBGWs(ctx, rd.Namespace, attachedFabrics, devices, fabrics); err != nil {
			return 0, nil, nil, fmt.Errorf("resolve BGW devices for routing domain %q: %w", rd.Name, err)
		}
	}

	// A VNI pinned via the DangerouslySetVNILabel bypasses pool allocation and is used directly;
	// otherwise the VNI is allocated from the Fabrics' pool via a Claim. The route target is
	// auto-derived from the VNI in both cases. The webhook enforces label immutability
	// and rejects pinned-VNI conflicts visible at validation time.
	var vni uint64
	var routeTargets map[string]string
	var message string
	if vniLabel, ok := rd.Labels[evpnv1alpha1.DangerouslySetVNILabel]; ok {
		vni, routeTargets, err = computeVNIRouteTargetFromLabel(rd, evpnv1alpha1.EncapsulationAllocatedCondition, fabrics, vniLabel)
		if err != nil {
			return 0, nil, nil, fmt.Errorf("compute VNI route target: %w", err)
		}
		message = fmt.Sprintf("Using VNI %d pinned via label %q", vni, evpnv1alpha1.DangerouslySetVNILabel)
	} else {
		vniClaim, err := r.reconcileVNIClaim(ctx, rd, attachedFabrics)
		if err != nil {
			return 0, nil, nil, fmt.Errorf("reconcile VNI claim for routing domain %q: %w", rd.Name, err)
		}
		if vniClaim == nil { // waiting for allocation
			return 0, nil, nil, nil
		}
		vni, routeTargets, err = computeVNIRouteTargetFromClaim(rd, evpnv1alpha1.EncapsulationAllocatedCondition, fabrics, vniClaim)
		if err != nil {
			return 0, nil, nil, fmt.Errorf("compute VNI route target: %w", err)
		}
		message = fmt.Sprintf("Allocated VNI %d from Claim %q", vni, vniClaim.Name)
	}

	rd.Status.Encapsulations = []overlayv1alpha1.RoutingDomainEncapsulation{{
		Type: overlayv1alpha1.RoutingDomainEncapsulationTypeVXLAN,
		ID:   int32(vni), // #nosec G115 -- VNI validation bounds the value to int32.
	}}
	conditions.Set(rd, metav1.Condition{
		Type:    evpnv1alpha1.EncapsulationAllocatedCondition,
		Status:  metav1.ConditionTrue,
		Reason:  poolv1alpha1.AllocatedReason,
		Message: message,
	})
	return vni, routeTargets, fabrics, nil
}

// extendDevicesWithInterconnectBGWs adds all active Border Gateway member Devices of each involved
// Fabric's bound Interconnect into devices and maps each added Device to its Fabric in fabrics.
func (r *RoutingDomainReconciler) extendDevicesWithInterconnectBGWs(
	ctx context.Context,
	namespace string,
	attachedFabrics []*evpnv1alpha1.Fabric,
	devices map[string]*v1alpha1.Device,
	fabrics map[string]*evpnv1alpha1.Fabric,
) error {
	icByFabric, _, err := resolveInterconnectsForFabrics(ctx, r.Client, namespace, attachedFabrics, false)
	if err != nil {
		return err
	}
	for _, fabric := range attachedFabrics {
		ic := icByFabric[fabric.Name]
		if ic == nil {
			continue
		}
		bgwDevices, err := collectInterconnectDevices(ctx, r.Client, namespace, map[string]*evpnv1alpha1.Interconnect{fabric.Name: ic})
		if err != nil {
			return err
		}
		for devName, dev := range bgwDevices {
			if _, exists := devices[devName]; !exists {
				devices[devName] = dev
				fabrics[devName] = fabric
			}
		}
	}
	return nil
}

// reportRealized reports on how many of the desired Devices the RoutingDomain is realized.
// The waiting message explains why the RoutingDomain is not realized on any Device.
// Devices without exactly one default BGP instance lack the VRF BGP instance and are not counted as realized:
// pendingDeps lists those waiting for a default BGP instance, conflicts those with multiple.
func reportRealized(rd *overlayv1alpha1.RoutingDomain, realized, desired int, waitingMessage string, pendingDeps, conflicts []string) {
	rd.Status.DeviceCount = &overlayv1alpha1.DeviceCounts{
		Realized: int32(realized), // #nosec G115 -- the number of Devices is bounded by the API server.
		Total:    int32(desired),  // #nosec G115 -- the number of Devices is bounded by the API server.
	}
	var details []string
	if len(conflicts) > 0 {
		details = append(details, "multiple default BGP instances on Devices: "+strings.Join(conflicts, ", "))
	}
	if len(pendingDeps) > 0 {
		details = append(details, "waiting for default BGP instance on Devices: "+strings.Join(pendingDeps, ", "))
	}
	var suffix string
	if len(details) > 0 {
		suffix = " (" + strings.Join(details, "; ") + ")"
	}
	if realized == 0 {
		conditions.Set(rd, metav1.Condition{
			Type:    evpnv1alpha1.RealizedCondition,
			Status:  metav1.ConditionFalse,
			Reason:  v1alpha1.WaitingForDependenciesReason,
			Message: waitingMessage + suffix,
		})
		return
	}
	conditions.Set(rd, metav1.Condition{
		Type:    evpnv1alpha1.RealizedCondition,
		Status:  metav1.ConditionTrue,
		Reason:  evpnv1alpha1.RealizedReason,
		Message: fmt.Sprintf("Realized on %d of %d Devices", realized, desired) + suffix,
	})
}

// resolveDevicesAndNetworks returns the number of Networks that reference the given RoutingDomain
// and the deduplicated set of Devices selected by their NetworkAttachments.
func (r *RoutingDomainReconciler) resolveDevicesAndNetworks(ctx context.Context, rd *overlayv1alpha1.RoutingDomain) (networkCount int, devices map[string]*v1alpha1.Device, err error) {
	log := ctrl.LoggerFrom(ctx)
	networks := &overlayv1alpha1.NetworkList{}
	if err := r.List(
		ctx,
		networks,
		client.InNamespace(rd.Namespace),
		client.MatchingFields{networkRoutingDomainRefIndexKey: rd.Name},
	); err != nil {
		return 0, nil, fmt.Errorf("list Networks for routing domain %q: %w", rd.Name, err)
	}
	devices = map[string]*v1alpha1.Device{}
	for n := range networks.Items {
		net := &networks.Items[n]
		attachments := &overlayv1alpha1.NetworkAttachmentList{}
		if err := r.List(
			ctx,
			attachments,
			client.InNamespace(net.Namespace),
			client.MatchingFields{networkAttachmentNetworkRefKey: net.Name},
		); err != nil {
			return 0, nil, fmt.Errorf("list NetworkAttachments for network %q: %w", net.Name, err)
		}

		for a := range attachments.Items {
			na := &attachments.Items[a]
			if !na.DeletionTimestamp.IsZero() {
				continue
			}
			intfs := &v1alpha1.InterfaceList{}
			selector, err := metav1.LabelSelectorAsSelector(&na.Spec.InterfaceSelector)
			if err != nil {
				return 0, nil, reconcile.TerminalError(fmt.Errorf("parse InterfaceSelector for NetworkAttachment %q: %w", na.Name, err))
			}
			if err := r.List(
				ctx,
				intfs,
				client.InNamespace(na.Namespace),
				client.MatchingLabelsSelector{Selector: selector},
			); err != nil {
				return 0, nil, fmt.Errorf("list Interfaces for NetworkAttachment %q: %w", na.Name, err)
			}
			if len(intfs.Items) == 0 {
				log.Info("No Interfaces found for NetworkAttachment", "NetworkAttachment", na.Name, "InterfaceSelector", na.Spec.InterfaceSelector)
				continue
			}

			for i := range intfs.Items {
				name := intfs.Items[i].Spec.DeviceRef.Name
				if _, ok := devices[name]; ok {
					continue
				}
				device := &v1alpha1.Device{}
				if err := r.Get(ctx, client.ObjectKey{Name: name, Namespace: na.Namespace}, device); err != nil {
					return 0, nil, fmt.Errorf("get Device %q for NetworkAttachment %q: %w", name, na.Name, err)
				}
				devices[name] = device
			}
		}
	}
	return len(networks.Items), devices, nil
}

func (r *RoutingDomainReconciler) reconcileVNIClaim(ctx context.Context, rd *overlayv1alpha1.RoutingDomain, fabrics []*evpnv1alpha1.Fabric) (*poolv1alpha1.Claim, error) {
	claim := &poolv1alpha1.Claim{
		Name:      "vni-" + hash(rd),
		Namespace: rd.Namespace,
	}

	return resolveVNIClaim(ctx, r.Client, rd, evpnv1alpha1.EncapsulationAllocatedCondition, fabrics, claim, map[string]string{
		evpnv1alpha1.RoutingDomainLabel: rd.Name,
	})
}

// reconcileRoutingContext realizes the per-Device VRF, routed EVPNInstance and VRF-scoped BGP instance. The BGP
// instance redistributes the VRF's connected routes and, on Cisco NX-OS, advertises them as EVPN Type-5 routes.
// It returns the number of Devices on which the VRF, EVPNInstance and BGP instance are configured,
// the sorted names of Devices whose BGP instance waits for the default BGP instance providing the AS number
// and router ID, and of Devices whose BGP instance is not reconciled because they have multiple default BGP instances.
func (r *RoutingDomainReconciler) reconcileRoutingContext(ctx context.Context, rd *overlayv1alpha1.RoutingDomain, devices map[string]*v1alpha1.Device, fabrics map[string]*evpnv1alpha1.Fabric, vni uint64, routeTargets map[string]string) (realized int, pendingDeps, conflicts []string, err error) {
	for _, device := range devices {
		fabric := fabrics[device.Name]
		prefix := "routing-" + hash(rd, device)
		vrf := &v1alpha1.VRF{Name: prefix + "-vrf", Namespace: rd.Namespace}
		if _, err := controllerutil.CreateOrPatch(ctx, r.Client, vrf, func() error {
			if vrf.Labels == nil {
				vrf.Labels = make(map[string]string)
			}
			vrf.Labels[evpnv1alpha1.RoutingDomainLabel] = rd.Name
			vrf.Labels[evpnv1alpha1.FabricLabel] = fabric.Name

			vrf.Spec.Name = rd.Spec.Name
			vrf.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: device.Name}
			vrf.Spec.RouteDistinguisher = v1alpha1.RouteDistinguisherAuto
			vrf.Spec.RouteTargets = []v1alpha1.RouteTarget{
				{
					Value: routeTargets[device.Name],
					// TODO: Currently we only support IPv4 and IPv4 EVPN address families.
					AddressFamilies: []v1alpha1.RouteTargetAF{v1alpha1.IPv4, v1alpha1.IPv4EVPN},
					Action:          v1alpha1.RouteTargetActionBoth,
				},
			}
			return controllerutil.SetControllerReference(rd, vrf, r.Scheme)
		}); err != nil {
			return 0, nil, nil, fmt.Errorf("reconcile VRF %q for routing domain %q: %w", vrf.Name, rd.Name, err)
		}

		evi := &v1alpha1.EVPNInstance{Name: prefix + "-evi", Namespace: rd.Namespace}
		if _, err := controllerutil.CreateOrPatch(ctx, r.Client, evi, func() error {
			if evi.Labels == nil {
				evi.Labels = make(map[string]string)
			}
			evi.Labels[evpnv1alpha1.RoutingDomainLabel] = rd.Name
			evi.Labels[evpnv1alpha1.FabricLabel] = fabric.Name

			evi.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: device.Name}
			evi.Spec.Type = v1alpha1.EVPNInstanceTypeRouted
			evi.Spec.VNI = int32(vni) // #nosec G115 -- VNI validation bounds the value to int32.
			evi.Spec.VRFRef = &v1alpha1.LocalObjectReference{Name: vrf.Name}
			return controllerutil.SetControllerReference(rd, evi, r.Scheme)
		}); err != nil {
			return 0, nil, nil, fmt.Errorf("reconcile EVPN instance %q for routing domain %q: %w", evi.Name, rd.Name, err)
		}

		// The VRF BGP instance shares the AS number and router ID of the BGP instance in the default VRF.
		defaultBGPs, err := r.listDefaultBGPs(ctx, device)
		if err != nil {
			return 0, nil, nil, err
		}
		switch len(defaultBGPs) {
		case 0:
			pendingDeps = append(pendingDeps, device.Name)
			continue
		case 1:
		default:
			conflicts = append(conflicts, device.Name)
			continue
		}
		defaultBGP := defaultBGPs[0]

		rp := &v1alpha1.RoutingPolicy{Name: prefix + "-direct", Namespace: rd.Namespace}
		if _, err := controllerutil.CreateOrPatch(ctx, r.Client, rp, func() error {
			if rp.Labels == nil {
				rp.Labels = make(map[string]string)
			}
			rp.Labels[evpnv1alpha1.RoutingDomainLabel] = rd.Name
			rp.Labels[evpnv1alpha1.FabricLabel] = fabric.Name

			rp.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: device.Name}
			rp.Spec.Name = rp.Name
			rp.Spec.Statements = []v1alpha1.PolicyStatement{{
				Sequence: 10,
				Actions:  v1alpha1.PolicyActions{RouteDisposition: v1alpha1.AcceptRoute},
			}}
			return controllerutil.SetControllerReference(rd, rp, r.Scheme)
		}); err != nil {
			return 0, nil, nil, fmt.Errorf("reconcile RoutingPolicy %q for routing domain %q: %w", rp.Name, rd.Name, err)
		}

		var providerConfigRef *v1alpha1.TypedLocalObjectReference
		if device.Spec.Provider == nxv1alpha1.GroupVersion.Group {
			cfg := &nxv1alpha1.BGPConfig{Name: prefix + "-bgp", Namespace: rd.Namespace}
			if _, err := controllerutil.CreateOrPatch(ctx, r.Client, cfg, func() error {
				if cfg.Labels == nil {
					cfg.Labels = make(map[string]string)
				}
				cfg.Labels[evpnv1alpha1.RoutingDomainLabel] = rd.Name
				cfg.Labels[evpnv1alpha1.FabricLabel] = fabric.Name

				cfg.Spec.AddressFamilies = &nxv1alpha1.BGPConfigAddressFamilies{
					Ipv4Unicast: &nxv1alpha1.BGPConfigUnicastAddressFamily{AdvertiseL2vpnEvpn: new(true)},
				}
				return controllerutil.SetControllerReference(rd, cfg, r.Scheme)
			}); err != nil {
				return 0, nil, nil, fmt.Errorf("reconcile BGPConfig %q for routing domain %q: %w", cfg.Name, rd.Name, err)
			}
			providerConfigRef = &v1alpha1.TypedLocalObjectReference{
				APIVersion: nxv1alpha1.GroupVersion.String(),
				Kind:       "BGPConfig",
				Name:       cfg.Name,
			}
		}

		bgp := &v1alpha1.BGP{Name: prefix + "-bgp", Namespace: rd.Namespace}
		if _, err := controllerutil.CreateOrPatch(ctx, r.Client, bgp, func() error {
			if bgp.Labels == nil {
				bgp.Labels = make(map[string]string)
			}
			bgp.Labels[evpnv1alpha1.RoutingDomainLabel] = rd.Name
			bgp.Labels[evpnv1alpha1.FabricLabel] = fabric.Name

			bgp.Spec.DeviceRef = v1alpha1.LocalObjectReference{Name: device.Name}
			bgp.Spec.VrfRef = &v1alpha1.LocalObjectReference{Name: vrf.Name}
			bgp.Spec.ProviderConfigRef = providerConfigRef
			bgp.Spec.AdminState = v1alpha1.AdminStateUp
			bgp.Spec.ASNumber = defaultBGP.Spec.ASNumber
			bgp.Spec.RouterID = defaultBGP.Spec.RouterID
			ipv4 := &v1alpha1.BGPUnicastAddressFamily{
				Enabled: true,
				RedistributeDirectRoutes: &v1alpha1.BGPRedistributeDirectRoutes{
					RoutingPolicyRef: v1alpha1.LocalObjectReference{Name: rp.Name},
				},
			}
			if mp := fabric.Spec.Overlay.IBGP.MaximumPaths; mp != nil {
				ipv4.Multipath = &v1alpha1.BGPMultipath{
					Enabled: true,
					Ibgp:    &v1alpha1.BGPMultipathIbgp{MaximumPaths: *mp},
				}
			}
			bgp.Spec.AddressFamilies = &v1alpha1.BGPAddressFamilies{Ipv4Unicast: ipv4}
			return controllerutil.SetControllerReference(rd, bgp, r.Scheme)
		}); err != nil {
			return 0, nil, nil, fmt.Errorf("reconcile BGP %q for routing domain %q: %w", bgp.Name, rd.Name, err)
		}
		if conditions.IsConfigured(vrf) && conditions.IsConfigured(evi) && conditions.IsConfigured(bgp) {
			realized++
		}
	}
	slices.Sort(pendingDeps)
	slices.Sort(conflicts)
	return realized, pendingDeps, conflicts, nil
}

// countRealized returns the number of the given Devices on which the existing VRF, routed EVPNInstance and VRF BGP instance of the RoutingDomain are configured.
func (r *RoutingDomainReconciler) countRealized(ctx context.Context, rd *overlayv1alpha1.RoutingDomain, devices map[string]*v1alpha1.Device) (int, error) {
	vrfs := &v1alpha1.VRFList{}
	if err := r.List(ctx, vrfs, client.InNamespace(rd.Namespace), client.MatchingFields{controllerOwnerUIDKey: string(rd.UID)}); err != nil {
		return 0, fmt.Errorf("list VRFs controlled by RoutingDomain %q: %w", rd.Name, err)
	}
	evis := &v1alpha1.EVPNInstanceList{}
	if err := r.List(ctx, evis, client.InNamespace(rd.Namespace), client.MatchingFields{controllerOwnerUIDKey: string(rd.UID)}); err != nil {
		return 0, fmt.Errorf("list EVPN instances controlled by RoutingDomain %q: %w", rd.Name, err)
	}
	bgps := &v1alpha1.BGPList{}
	if err := r.List(ctx, bgps, client.InNamespace(rd.Namespace), client.MatchingFields{controllerOwnerUIDKey: string(rd.UID)}); err != nil {
		return 0, fmt.Errorf("list BGP instances controlled by RoutingDomain %q: %w", rd.Name, err)
	}
	vrfConfigured := sets.New[string]()
	for i := range vrfs.Items {
		if conditions.IsConfigured(&vrfs.Items[i]) {
			vrfConfigured.Insert(vrfs.Items[i].Spec.DeviceRef.Name)
		}
	}
	bgpConfigured := sets.New[string]()
	for i := range bgps.Items {
		if conditions.IsConfigured(&bgps.Items[i]) {
			bgpConfigured.Insert(bgps.Items[i].Spec.DeviceRef.Name)
		}
	}
	realized := 0
	for i := range evis.Items {
		name := evis.Items[i].Spec.DeviceRef.Name
		if _, ok := devices[name]; ok && vrfConfigured.Has(name) && bgpConfigured.Has(name) && conditions.IsConfigured(&evis.Items[i]) {
			realized++
		}
	}
	return realized, nil
}

// listDefaultBGPs returns the BGP instances in the default VRF of the given Device.
func (r *RoutingDomainReconciler) listDefaultBGPs(ctx context.Context, device *v1alpha1.Device) ([]*v1alpha1.BGP, error) {
	list := &v1alpha1.BGPList{}
	if err := r.List(ctx, list, client.InNamespace(device.Namespace), client.MatchingFields{v1alpha1.DeviceRefIndexKey: device.Name}); err != nil {
		return nil, fmt.Errorf("list BGP instances on Device %q: %w", device.Name, err)
	}
	var bgps []*v1alpha1.BGP
	for i := range list.Items {
		if list.Items[i].Spec.VrfRef == nil {
			bgps = append(bgps, &list.Items[i])
		}
	}
	return bgps, nil
}

// deleteStaleResources deletes the routing resources controlled by the RoutingDomain that belong to no selected Device.
// BGP instances and EVPNInstances are deleted first; the VRFs, RoutingPolicies and BGPConfigs they reference are kept
// until they are gone, since BGP finalization resolves the VRF name from the VRF resource to remove the device config.
func (r *RoutingDomainReconciler) deleteStaleResources(ctx context.Context, rd *overlayv1alpha1.RoutingDomain, devices map[string]*v1alpha1.Device) error {
	keep := sets.New[string]()
	for _, device := range devices {
		prefix := "routing-" + hash(rd, device)
		keep.Insert(prefix+"-vrf", prefix+"-evi", prefix+"-direct", prefix+"-bgp")
	}

	inUse := sets.New[string]()
	if err := r.deleteStale(ctx, rd, &v1alpha1.BGPList{}, keep, func(obj client.Object) {
		bgp := obj.(*v1alpha1.BGP)
		if bgp.Spec.VrfRef != nil {
			inUse.Insert(bgp.Spec.VrfRef.Name)
		}
		if bgp.Spec.ProviderConfigRef != nil {
			inUse.Insert(bgp.Spec.ProviderConfigRef.Name)
		}
		if af := bgp.Spec.AddressFamilies; af != nil && af.Ipv4Unicast != nil && af.Ipv4Unicast.RedistributeDirectRoutes != nil {
			inUse.Insert(af.Ipv4Unicast.RedistributeDirectRoutes.RoutingPolicyRef.Name)
		}
	}); err != nil {
		return err
	}
	if err := r.deleteStale(ctx, rd, &v1alpha1.EVPNInstanceList{}, keep, func(obj client.Object) {
		if evi := obj.(*v1alpha1.EVPNInstance); evi.Spec.VRFRef != nil {
			inUse.Insert(evi.Spec.VRFRef.Name)
		}
	}); err != nil {
		return err
	}

	keep = keep.Union(inUse)
	for _, list := range []client.ObjectList{&v1alpha1.VRFList{}, &v1alpha1.RoutingPolicyList{}, &nxv1alpha1.BGPConfigList{}} {
		if err := r.deleteStale(ctx, rd, list, keep, nil); err != nil {
			return err
		}
	}
	return nil
}

// deleteStale deletes the objects of the given list kind controlled by the RoutingDomain whose name is not in keep.
// The optional keepRefs func is called for every stale object, including those already being deleted. The purpose is to track references to other objects that should not be deleted until the stale object is gone.
func (r *RoutingDomainReconciler) deleteStale(ctx context.Context, rd *overlayv1alpha1.RoutingDomain, list client.ObjectList, keep sets.Set[string], keepRefs func(client.Object)) error {
	if err := r.List(ctx, list, client.InNamespace(rd.Namespace), client.MatchingFields{controllerOwnerUIDKey: string(rd.UID)}); err != nil {
		return fmt.Errorf("list %T controlled by RoutingDomain %q: %w", list, rd.Name, err)
	}
	items, err := apimeta.ExtractList(list)
	if err != nil {
		return fmt.Errorf("extract %T: %w", list, err)
	}
	for _, item := range items {
		obj := item.(client.Object)
		if !metav1.IsControlledBy(obj, rd) || keep.Has(obj.GetName()) {
			continue
		}
		if keepRefs != nil {
			keepRefs(obj)
		}
		if obj.GetDeletionTimestamp().IsZero() {
			uid := obj.GetUID()
			rv := obj.GetResourceVersion()
			preconditions := client.Preconditions{UID: &uid, ResourceVersion: &rv}
			if err := client.IgnoreNotFound(r.Delete(ctx, obj, preconditions)); err != nil {
				return fmt.Errorf("delete %T %q: %w", obj, obj.GetName(), err)
			}
		}
	}
	return nil
}

// finalize deletes the routing resources in dependency order and reports whether the finalizer can be removed.
// Garbage collection would delete them all at once, so a BGP instance could lose its VRF before
// BGP finalization resolved the VRF name to remove the device config.
func (r *RoutingDomainReconciler) finalize(ctx context.Context, rd *overlayv1alpha1.RoutingDomain) (bool, error) {
	if err := r.deleteStaleResources(ctx, rd, nil); err != nil {
		return false, err
	}
	// The VRFs are only deleted once the BGP instances and EVPNInstances referencing them are gone. The VNI is only
	// released once the VRFs are gone, as a recycled VNI derives the same route target the VRFs still hold on the Device.
	for _, list := range []client.ObjectList{&v1alpha1.BGPList{}, &v1alpha1.EVPNInstanceList{}, &v1alpha1.VRFList{}} {
		if err := r.List(ctx, list, client.InNamespace(rd.Namespace), client.MatchingFields{controllerOwnerUIDKey: string(rd.UID)}); err != nil {
			return false, fmt.Errorf("list %T controlled by RoutingDomain %q: %w", list, rd.Name, err)
		}
		if apimeta.LenList(list) > 0 {
			return false, nil
		}
	}
	claim := &poolv1alpha1.Claim{Name: "vni-" + hash(rd), Namespace: rd.Namespace}
	// Claim finalization releases the allocation asynchronously after deletion is requested.
	if err := client.IgnoreNotFound(r.Delete(ctx, claim)); err != nil {
		return false, fmt.Errorf("delete VNI claim %q: %w", claim.Name, err)
	}
	return true, nil
}

// networkRoutingDomainRefIndexKey is the index key used to index Network resources by their RoutingDomainRef name.
const networkRoutingDomainRefIndexKey = ".spec.routingDomainRef.name"

// SetupWithManager sets up the controller with the Manager.
func (r *RoutingDomainReconciler) SetupWithManager(ctx context.Context, mgr ctrl.Manager) error {
	labelSelector := metav1.LabelSelector{}
	if r.WatchFilterValue != "" {
		labelSelector.MatchLabels = map[string]string{v1alpha1.WatchLabel: r.WatchFilterValue}
	}

	filter, err := predicate.LabelSelectorPredicate(labelSelector)
	if err != nil {
		return fmt.Errorf("create label selector predicate: %w", err)
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &overlayv1alpha1.Network{}, networkRoutingDomainRefIndexKey, func(obj client.Object) []string {
		o := obj.(*overlayv1alpha1.Network)
		if o.Spec.RoutingDomainRef == nil {
			return nil
		}
		return []string{o.Spec.RoutingDomainRef.Name}
	}); err != nil {
		return err
	}

	for _, obj := range []client.Object{&poolv1alpha1.Claim{}, &v1alpha1.VRF{}, &v1alpha1.BGP{}, &v1alpha1.RoutingPolicy{}, &nxv1alpha1.BGPConfig{}} {
		if err := mgr.GetFieldIndexer().IndexField(ctx, obj, controllerOwnerUIDKey, func(obj client.Object) []string {
			owner := metav1.GetControllerOf(obj)
			if owner == nil {
				return nil
			}
			return []string{string(owner.UID)}
		}); err != nil {
			return err
		}
	}

	deletionStarted := func(oldObj, newObj client.Object) bool {
		return oldObj.GetDeletionTimestamp().IsZero() && !newObj.GetDeletionTimestamp().IsZero()
	}

	return ctrl.NewControllerManagedBy(mgr).
		For(&overlayv1alpha1.RoutingDomain{}).
		Named("evpn-routingdomain").
		WithEventFilter(filter).
		Owns(&v1alpha1.EVPNInstance{}).
		Owns(&v1alpha1.VRF{}).
		Owns(&v1alpha1.BGP{}).
		Owns(&v1alpha1.RoutingPolicy{}).
		Owns(&nxv1alpha1.BGPConfig{}).
		// Watches enqueues RoutingDomains when NetworkAttachments resolve their forwarding context, change InterfaceSelector or start deletion.
		Watches(
			&overlayv1alpha1.NetworkAttachment{},
			handler.EnqueueRequestsFromMapFunc(r.networkAttachmentToRoutingDomain),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					oldNA := e.ObjectOld.(*overlayv1alpha1.NetworkAttachment)
					newNA := e.ObjectNew.(*overlayv1alpha1.NetworkAttachment)
					return !equality.Semantic.DeepEqual(oldNA.Status.ForwardingContextRefs, newNA.Status.ForwardingContextRefs) ||
						!equality.Semantic.DeepEqual(oldNA.DeletionTimestamp, newNA.DeletionTimestamp) ||
						!equality.Semantic.DeepEqual(oldNA.Spec.InterfaceSelector, newNA.Spec.InterfaceSelector) ||
						!equality.Semantic.DeepEqual(oldNA.Status.Interfaces, newNA.Status.Interfaces)
				},
				GenericFunc: func(event.GenericEvent) bool {
					return false
				},
			}),
		).
		// Watches enqueues RoutingDomains when the Networks referencing them change their RoutingDomainRef or start deletion.
		Watches(
			&overlayv1alpha1.Network{},
			handler.EnqueueRequestsFromMapFunc(r.networkToRoutingDomain),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					oldNet := e.ObjectOld.(*overlayv1alpha1.Network)
					newNet := e.ObjectNew.(*overlayv1alpha1.Network)
					return !equality.Semantic.DeepEqual(oldNet.Spec.RoutingDomainRef, newNet.Spec.RoutingDomainRef) ||
						!equality.Semantic.DeepEqual(oldNet.DeletionTimestamp, newNet.DeletionTimestamp)
				},
				GenericFunc: func(event.GenericEvent) bool {
					return false
				},
			}),
		).
		// Claims are mapped to their RoutingDomain via labels, and site Claims wake stretched RoutingDomains.
		Watches(
			&poolv1alpha1.Claim{},
			handler.EnqueueRequestsFromMapFunc(r.claimToRoutingDomain),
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
		// Watches enqueues RoutingDomains when Interconnect membership or deletion state changes.
		Watches(
			&evpnv1alpha1.Interconnect{},
			handler.EnqueueRequestsFromMapFunc(r.allRoutingDomainsInNamespace),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					oldIC := e.ObjectOld.(*evpnv1alpha1.Interconnect)
					newIC := e.ObjectNew.(*evpnv1alpha1.Interconnect)
					return !equality.Semantic.DeepEqual(oldIC.Spec.InterfaceRefs, newIC.Spec.InterfaceRefs) ||
						deletionStarted(oldIC, newIC)
				},
				GenericFunc: func(event.GenericEvent) bool { return false },
			}),
		).
		// Watches enqueues RoutingDomains when a DCI Physical Interface appears, disappears, or changes Interconnect ownership.
		Watches(
			&v1alpha1.Interface{},
			handler.EnqueueRequestsFromMapFunc(r.interconnectInterfaceToRoutingDomain),
			builder.WithPredicates(predicate.Funcs{
				CreateFunc: func(e event.CreateEvent) bool {
					return e.Object.(*v1alpha1.Interface).Spec.Type == v1alpha1.InterfaceTypePhysical
				},
				DeleteFunc: func(e event.DeleteEvent) bool {
					return e.Object.(*v1alpha1.Interface).Spec.Type == v1alpha1.InterfaceTypePhysical
				},
				UpdateFunc: func(e event.UpdateEvent) bool {
					oldIntf := e.ObjectOld.(*v1alpha1.Interface)
					newIntf := e.ObjectNew.(*v1alpha1.Interface)
					return oldIntf.Labels[evpnv1alpha1.InterconnectLabel] != newIntf.Labels[evpnv1alpha1.InterconnectLabel]
				},
				GenericFunc: func(event.GenericEvent) bool { return false },
			}),
		).
		// Watches enqueues RoutingDomains when the Fabric's DeviceSelector or iBGP configuration changes.
		Watches(
			&evpnv1alpha1.Fabric{},
			handler.EnqueueRequestsFromMapFunc(r.fabricToRoutingDomain),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					oldFabric := e.ObjectOld.(*evpnv1alpha1.Fabric)
					newFabric := e.ObjectNew.(*evpnv1alpha1.Fabric)
					return !equality.Semantic.DeepEqual(oldFabric.Spec.DeviceSelector, newFabric.Spec.DeviceSelector) ||
						!equality.Semantic.DeepEqual(oldFabric.Spec.Overlay.IBGP, newFabric.Spec.Overlay.IBGP)
				},
				GenericFunc: func(event.GenericEvent) bool { return false },
			}),
		).
		// Watches enqueues RoutingDomains when the default BGP instance of a Device, providing the VRF BGP router ID,
		// is created, deleted, or its spec changes.
		Watches(
			&v1alpha1.BGP{},
			handler.EnqueueRequestsFromMapFunc(r.defaultBGPToRoutingDomain),
			builder.WithPredicates(
				predicate.GenerationChangedPredicate{},
				predicate.NewPredicateFuncs(func(obj client.Object) bool { return obj.(*v1alpha1.BGP).Spec.VrfRef == nil }),
			),
		).
		// Watches enqueues RoutingDomains when a Device's labels, provider, or deletion state change.
		Watches(
			&v1alpha1.Device{},
			handler.EnqueueRequestsFromMapFunc(r.deviceToRoutingDomain),
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					oldDev := e.ObjectOld.(*v1alpha1.Device)
					newDev := e.ObjectNew.(*v1alpha1.Device)
					return !equality.Semantic.DeepEqual(oldDev.Labels, newDev.Labels) ||
						oldDev.Spec.Provider != newDev.Spec.Provider ||
						deletionStarted(oldDev, newDev)
				},
				GenericFunc: func(event.GenericEvent) bool { return false },
			}),
		).
		Complete(r)
}

// deviceToRoutingDomain enqueues RoutingDomains whose NetworkAttachments select Interfaces on the changed Device,
// or all RoutingDomains in the namespace when the Device is an Interconnect BGW member.
func (r *RoutingDomainReconciler) deviceToRoutingDomain(ctx context.Context, obj client.Object) []ctrl.Request {
	device, ok := obj.(*v1alpha1.Device)
	if !ok {
		panic(fmt.Sprintf("Expected a Device but got a %T", obj))
	}
	log := ctrl.LoggerFrom(ctx, "Device", klog.KObj(device))
	interfaces := &v1alpha1.InterfaceList{}
	if err := r.List(ctx, interfaces, client.InNamespace(device.Namespace), client.MatchingFields{v1alpha1.DeviceRefIndexKey: device.Name}); err != nil {
		log.Error(err, "Failed to list Interfaces")
		return nil
	}
	if r.isInterconnectMember(ctx, device.Namespace, interfaces.Items) {
		return r.allRoutingDomainsInNamespace(ctx, device)
	}
	attachments := &overlayv1alpha1.NetworkAttachmentList{}
	if err := r.List(ctx, attachments, client.InNamespace(device.Namespace)); err != nil {
		log.Error(err, "Failed to list NetworkAttachments")
		return nil
	}
	seen := sets.New[ctrl.Request]()
	var requests []ctrl.Request
	for i := range attachments.Items {
		na := &attachments.Items[i]
		selector, err := metav1.LabelSelectorAsSelector(&na.Spec.InterfaceSelector)
		if err != nil {
			log.Error(err, "Failed to parse NetworkAttachment interfaceSelector", "NetworkAttachment", klog.KObj(na))
			continue
		}
		for j := range interfaces.Items {
			if !selector.Matches(labels.Set(interfaces.Items[j].Labels)) {
				continue
			}
			for _, request := range r.networkAttachmentToRoutingDomain(ctx, na) {
				if !seen.Has(request) {
					seen.Insert(request)
					requests = append(requests, request)
				}
			}
			break
		}
	}
	return requests
}

func (r *RoutingDomainReconciler) isInterconnectMember(ctx context.Context, namespace string, interfaces []v1alpha1.Interface) bool {
	if len(interfaces) == 0 {
		return false
	}
	interconnects := &evpnv1alpha1.InterconnectList{}
	if err := r.List(ctx, interconnects, client.InNamespace(namespace)); err != nil {
		ctrl.LoggerFrom(ctx).Error(err, "Failed to list Interconnects")
		return false
	}
	if len(interconnects.Items) == 0 {
		return false
	}
	intfNames := sets.New[string]()
	for i := range interfaces {
		intfNames.Insert(interfaces[i].Name)
	}
	for i := range interconnects.Items {
		for j := range interconnects.Items[i].Spec.InterfaceRefs {
			if intfNames.Has(interconnects.Items[i].Spec.InterfaceRefs[j].Name) {
				return true
			}
		}
	}
	return false
}

// defaultBGPToRoutingDomain enqueues RoutingDomains using the Device of the changed default BGP instance.
func (r *RoutingDomainReconciler) defaultBGPToRoutingDomain(ctx context.Context, obj client.Object) []ctrl.Request {
	bgp, ok := obj.(*v1alpha1.BGP)
	if !ok {
		panic(fmt.Sprintf("Expected a BGP but got a %T", obj))
	}
	device := &v1alpha1.Device{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: bgp.Namespace, Name: bgp.Spec.DeviceRef.Name}, device); err != nil {
		if !apierrors.IsNotFound(err) {
			ctrl.LoggerFrom(ctx, "BGP", klog.KObj(bgp)).Error(err, "Failed to get Device for BGP")
			return nil
		}
		interconnects := &evpnv1alpha1.InterconnectList{}
		if listErr := r.List(ctx, interconnects, client.InNamespace(bgp.Namespace)); listErr == nil && len(interconnects.Items) > 0 {
			return r.allRoutingDomainsInNamespace(ctx, bgp)
		}
		return nil
	}
	return r.deviceToRoutingDomain(ctx, device)
}

// fabricToRoutingDomain enqueues RoutingDomains using selected Devices or Claims bound to the changed Fabric.
func (r *RoutingDomainReconciler) fabricToRoutingDomain(ctx context.Context, obj client.Object) []ctrl.Request {
	fabric, ok := obj.(*evpnv1alpha1.Fabric)
	if !ok {
		panic(fmt.Sprintf("Expected a Fabric but got a %T", obj))
	}
	log := ctrl.LoggerFrom(ctx, "Fabric", klog.KObj(fabric))
	seen := sets.New[ctrl.Request]()
	var requests []ctrl.Request
	selector, err := metav1.LabelSelectorAsSelector(&fabric.Spec.DeviceSelector)
	if err != nil {
		log.Error(err, "Failed to parse Fabric deviceSelector")
		return requests
	}
	devices := &v1alpha1.DeviceList{}
	if err := r.List(ctx, devices, client.InNamespace(fabric.Namespace), client.MatchingLabelsSelector{Selector: selector}); err != nil {
		log.Error(err, "Failed to list Devices")
		return requests
	}
	for i := range devices.Items {
		for _, request := range r.deviceToRoutingDomain(ctx, &devices.Items[i]) {
			if !seen.Has(request) {
				seen.Insert(request)
				requests = append(requests, request)
			}
		}
	}
	return requests
}

// networkAttachmentToRoutingDomain is a [handler.MapFunc] that enqueues
// the RoutingDomain referenced by Networks referenced by the changed NetworkAttachment.
func (r *RoutingDomainReconciler) networkAttachmentToRoutingDomain(ctx context.Context, obj client.Object) []ctrl.Request {
	na, ok := obj.(*overlayv1alpha1.NetworkAttachment)
	if !ok {
		panic(fmt.Sprintf("Expected a NetworkAttachment but got a %T", obj))
	}

	log := ctrl.LoggerFrom(ctx, "Network", klog.KObj(na))
	network := &overlayv1alpha1.Network{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: na.Namespace, Name: na.Spec.NetworkRef.Name}, network); err != nil {
		log.Error(err, "Failed to get Network for NetworkAttachment")
		return nil
	}
	if network.Spec.RoutingDomainRef == nil {
		return nil
	}
	log.V(2).Info("Enqueuing RoutingDomain for reconciliation", "name", network.Spec.RoutingDomainRef.Name, "namespace", na.Namespace)
	return []ctrl.Request{{Namespace: na.Namespace, Name: network.Spec.RoutingDomainRef.Name}}
}

func (r *RoutingDomainReconciler) networkToRoutingDomain(ctx context.Context, obj client.Object) []ctrl.Request {
	network, ok := obj.(*overlayv1alpha1.Network)
	if !ok {
		panic(fmt.Sprintf("Expected a Network but got a %T", obj))
	}

	if network.Spec.RoutingDomainRef == nil {
		return nil
	}

	log := ctrl.LoggerFrom(ctx, "Network", klog.KObj(network))
	log.V(2).Info("Enqueuing RoutingDomain for reconciliation", "name", network.Spec.RoutingDomainRef.Name, "namespace", network.Namespace)
	return []ctrl.Request{{Namespace: network.Namespace, Name: network.Spec.RoutingDomainRef.Name}}
}

// claimToRoutingDomain is a [handler.MapFunc] that enqueues the RoutingDomain associated with a VNI Claim,
// or all RoutingDomains in the namespace when an Interconnect site reservation Claim changes.
func (r *RoutingDomainReconciler) claimToRoutingDomain(ctx context.Context, obj client.Object) []ctrl.Request {
	claim, ok := obj.(*poolv1alpha1.Claim)
	if !ok {
		panic(fmt.Sprintf("Expected a Claim but got a %T", obj))
	}

	if name := claim.Labels[evpnv1alpha1.RoutingDomainLabel]; name != "" {
		log := ctrl.LoggerFrom(ctx, "Claim", klog.KObj(claim))
		log.V(2).Info("Enqueuing RoutingDomain for reconciliation", "name", name, "namespace", claim.Namespace)
		return []ctrl.Request{{Namespace: claim.Namespace, Name: name}}
	}
	if claim.Labels[evpnv1alpha1.InterconnectLabel] != "" || strings.HasSuffix(claim.Name, siteClaimSuffix) {
		return r.allRoutingDomainsInNamespace(ctx, claim)
	}
	return nil
}

func (r *RoutingDomainReconciler) interconnectInterfaceToRoutingDomain(ctx context.Context, obj client.Object) []ctrl.Request {
	intf, ok := obj.(*v1alpha1.Interface)
	if !ok {
		panic(fmt.Sprintf("Expected an Interface but got a %T", obj))
	}
	if intf.Labels[evpnv1alpha1.InterconnectLabel] != "" {
		return r.allRoutingDomainsInNamespace(ctx, intf)
	}
	interconnects := &evpnv1alpha1.InterconnectList{}
	if err := r.List(ctx, interconnects, client.InNamespace(intf.Namespace)); err != nil {
		ctrl.LoggerFrom(ctx).Error(err, "Failed to list Interconnects")
		return nil
	}
	for i := range interconnects.Items {
		for j := range interconnects.Items[i].Spec.InterfaceRefs {
			if interconnects.Items[i].Spec.InterfaceRefs[j].Name == intf.Name {
				return r.allRoutingDomainsInNamespace(ctx, intf)
			}
		}
	}
	return nil
}

func (r *RoutingDomainReconciler) allRoutingDomainsInNamespace(ctx context.Context, obj client.Object) []ctrl.Request {
	list := &overlayv1alpha1.RoutingDomainList{}
	if err := r.List(ctx, list, client.InNamespace(obj.GetNamespace())); err != nil {
		ctrl.LoggerFrom(ctx).Error(err, "Failed to list RoutingDomains")
		return nil
	}
	requests := make([]ctrl.Request, 0, len(list.Items))
	for i := range list.Items {
		requests = append(requests, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(&list.Items[i])})
	}
	return requests
}
