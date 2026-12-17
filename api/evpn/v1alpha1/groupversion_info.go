// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var (
	// GroupVersion is group version used to register these objects.
	GroupVersion = schema.GroupVersion{Group: "evpn.wireapi.dev", Version: "v1alpha1"}

	// SchemeBuilder is used to add go types to the GroupVersionKind scheme.
	SchemeBuilder = runtime.NewSchemeBuilder(func(s *runtime.Scheme) error {
		metav1.AddToGroupVersion(s, GroupVersion)
		return nil
	})

	// AddToScheme adds the types in this group-version to the given scheme.
	AddToScheme = SchemeBuilder.AddToScheme
)

const (
	// FinalizerName is the identifier used by evpn controllers to perform cleanup before a resource is deleted.
	FinalizerName = "evpn.wireapi.dev/finalizer"

	// FabricLabel is applied to all sub-resources created by a Fabric controller,
	// with the value set to the owning Fabric's name.
	FabricLabel = "evpn.wireapi.dev/fabric"

	// NetworkLabel identifies the Network associated with an EVPN resource.
	NetworkLabel = "evpn.wireapi.dev/network"

	// NetworkAttachmentLabel identifies the NetworkAttachment that realizes an EVPN resource.
	NetworkAttachmentLabel = "evpn.wireapi.dev/network-attachment"

	// RoutingDomainLabel identifies the RoutingDomain associated with an EVPN resource.
	RoutingDomainLabel = "evpn.wireapi.dev/routing-domain"

	// DangerouslySetVNILabel pins a resource's VNI to the label value verbatim instead of
	// allocating one from the fabric's VNI pool. It applies to RoutingDomains and
	// Networks, which share a single VNI namespace.
	//
	// Dangerous because it bypasses pool allocation: the operator cannot guarantee the chosen
	// VNI is free, so a bad value risks a collision. The caller must ensure uniqueness across
	// RoutingDomains and Networks in the namespace. The webhook uses uncached API reads to
	// reject conflicts visible at validation time, but concurrent creates can admit duplicates;
	// duplicate detection is best-effort, not an atomic uniqueness guarantee.
	//
	// The pinned VNI is immutable: once set it cannot be changed or removed, and the label cannot
	// be added to an existing resource — recreate the resource to pin or unpin a VNI. When the
	// label is absent, the VNI is allocated from the pool as usual.
	DangerouslySetVNILabel = "evpn.wireapi.dev/dangerously-set-vni"

	// DangerouslySetRouteTargetStrategyLabel overrides the Fabric's route target allocation strategy
	// for a RoutingDomain's VRF route target. The value must be one of ASNDerived,
	// FixedGlobalAdministrator or FixedGlobalAdministratorRawVNI. The Global Administrator inputs
	// (fixedGlobalAdministrator, iBGP AS number) still come from the Fabric. The label applies to
	// RoutingDomains only and is ignored on Networks. It is independent of DangerouslySetVNILabel.
	//
	// Dangerous because the label is mutable: adding, changing or removing it rewrites the VRF route
	// target in place, which withdraws and re-advertises the VRF's EVPN type-5 routes and disrupts
	// traffic until all peers converge on the new route target. Apply the override consistently on
	// every fabric that shares the VRF, otherwise the route targets diverge and no routes are exchanged.
	DangerouslySetRouteTargetStrategyLabel = "evpn.wireapi.dev/dangerously-set-route-target-strategy"
)

// Fabric condition types.
const (
	// UnderlayConvergedCondition reports whether all underlay IGP adjacencies are formed.
	UnderlayConvergedCondition = "UnderlayConverged"

	// OverlayConvergedCondition reports whether all overlay BGP sessions are established.
	OverlayConvergedCondition = "OverlayConverged"
)

// Fabric condition reasons.
const (
	// ConvergedReason indicates all child resources report Operational=True.
	ConvergedReason = "Converged"

	// NotConvergedReason indicates one or more child resources are not yet operational.
	NotConvergedReason = "NotConverged"

	// NoResourcesReason indicates no child resources exist yet for this condition.
	NoResourcesReason = "NoResources"

	// NoMatchingInterfacesReason indicates that an Interface selector matched no Interfaces.
	NoMatchingInterfacesReason = "NoMatchingInterfaces"

	// InvalidInterfaceReason indicates that a selected Interface cannot realize the attachment.
	InvalidInterfaceReason = "InvalidInterface"

	// DeviceResolutionFailedReason indicates that selected Interfaces reference unresolved Devices.
	DeviceResolutionFailedReason = "DeviceResolutionFailed"

	// FabricResolutionFailedReason indicates that selected Devices do not resolve to exactly one Fabric.
	FabricResolutionFailedReason = "FabricResolutionFailed"

	// EncapsulationConflictReason indicates that attachments request the same encapsulation on a Device.
	EncapsulationConflictReason = "EncapsulationConflict"

	// NetworkNotFoundReason indicates that the referenced Network does not exist.
	NetworkNotFoundReason = "NetworkNotFound"

	// RoutingDomainNotFoundReason indicates that the referenced RoutingDomain does not exist.
	RoutingDomainNotFoundReason = "RoutingDomainNotFound"

	// InvalidVNIReason indicates that an allocated VNI is invalid.
	InvalidVNIReason = "InvalidVNI"

	// UnsupportedASNumberReason indicates that the Fabric AS number cannot be used for route-target derivation.
	UnsupportedASNumberReason = "UnsupportedASNumber"

	// UnsupportedRouteTargetAllocationStrategyReason indicates that the route target allocation strategy of the Fabric
	// or of the DangerouslySetRouteTargetStrategyLabel is unsupported or cannot be realized with the Fabric.
	UnsupportedRouteTargetAllocationStrategyReason = "UnsupportedRouteTargetAllocationStrategy"

	// ResourceConflictReason indicates that an existing resource prevents attachment realization.
	ResourceConflictReason = "ResourceConflict"

	// StretchedNetworkNotSupportedReason indicates that a Network
	// resolves to multiple Fabrics or a Fabric other than the one owning its VNI Claim.
	StretchedNetworkNotSupportedReason = "StretchedNetworkNotSupported"
)

// VTEP label and reason constants.
const (
	// VTEPGroupLabel groups VTEP devices that share one anycast VTEP (lo2) address.
	// Devices with the same value (typically an MLAG/vPC pair) form one anycast group.
	VTEPGroupLabel = "evpn.wireapi.dev/vtep-group"

	// MissingVTEPGroupLabelReason indicates a selected VTEP device lacks the required
	// vtep-group label while anycastVTEP is enabled.
	MissingVTEPGroupLabelReason = "MissingVTEPGroupLabel"
)
