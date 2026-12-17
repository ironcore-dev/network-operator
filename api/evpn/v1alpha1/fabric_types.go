// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"

	corev1alpha1 "github.com/ironcore-dev/network-operator/api/core/v1alpha1"
)

// FabricSpec defines the desired state of Fabric.
type FabricSpec struct {
	// deviceSelector identifies which devices are members of this fabric.
	// All devices whose labels match this selector will be enrolled.
	// A device must not match the deviceSelector of more than one Fabric;
	// overlapping selectors lead to undefined behaviour as both controllers
	// will compete for ownership of the device's sub-resources.
	// +required
	DeviceSelector metav1.LabelSelector `json:"deviceSelector"`

	// loopbacks configures IP address allocation for loopback interfaces on
	// fabric devices.
	// +required
	Loopbacks FabricLoopbacksSpec `json:"loopbacks"`

	// underlay defines the underlay routing configuration for the fabric.
	// +required
	Underlay FabricUnderlaySpec `json:"underlay"`

	// overlay defines the overlay control-plane configuration for the fabric.
	// +required
	Overlay FabricOverlaySpec `json:"overlay"`

	// bum defines how BUM traffic is forwarded across the fabric.
	// +required
	BUM FabricBUMSpec `json:"bum"`

	// vtep identifies the VTEP devices and configures their anycast gateway.
	// +required
	VTEP FabricVTEPSpec `json:"vtep"`

	// vniPool references an IndexPool from which VNIs are allocated for Networks
	// realized by this Fabric.
	// +required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="vniPool is immutable"
	VNIPool corev1alpha1.TypedLocalObjectReference `json:"vniPool"`
}

// FabricLoopbacksSpec configures IP address allocation for loopback interfaces.
type FabricLoopbacksSpec struct {
	// ipAddressPoolRef references the IPAddressPool from which loopback addresses
	// are allocated for devices in the fabric.
	// +required
	IPAddressPoolRef corev1alpha1.LocalObjectReference `json:"ipAddressPoolRef"`
}

// FabricUnderlaySpec defines the underlay network configuration.
type FabricUnderlaySpec struct {
	// protocol is the routing protocol used to build IP reachability across the
	// fabric underlay.
	// +required
	Protocol UnderlayProtocol `json:"protocol"`

	// interfaceSelector identifies which interfaces participate in the underlay.
	// Interfaces on fabric devices matching these labels will be enrolled in the
	// underlay routing process.
	// +required
	InterfaceSelector metav1.LabelSelector `json:"interfaceSelector"`

	// addressing configures how IP addresses are assigned to underlay interfaces.
	// +required
	Addressing FabricUnderlayAddressingSpec `json:"addressing"`
}

// UnderlayProtocol is the routing protocol used for the underlay network.
// +kubebuilder:validation:Enum=OSPF;ISIS
type UnderlayProtocol string

const (
	// UnderlayProtocolOSPF uses OSPF for underlay routing.
	UnderlayProtocolOSPF UnderlayProtocol = "OSPF"
	// UnderlayProtocolISIS uses IS-IS for underlay routing.
	UnderlayProtocolISIS UnderlayProtocol = "ISIS"
)

// FabricUnderlayAddressingSpec configures how IP addresses are assigned to
// underlay point-to-point links.
// +kubebuilder:validation:XValidation:rule="has(self.ipPrefixPoolRef) != self.unnumbered",message="exactly one of ipPrefixPoolRef or unnumbered must be set"
type FabricUnderlayAddressingSpec struct {
	// ipPrefixPoolRef references the IPPrefixPool from which point-to-point
	// prefixes are allocated for underlay interfaces.
	// +optional
	IPPrefixPoolRef *corev1alpha1.LocalObjectReference `json:"ipPrefixPoolRef,omitempty"`

	// unnumbered controls whether underlay interfaces use unnumbered addressing
	// (borrowing from loopback0) instead of dedicated point-to-point addresses.
	// +optional
	// +kubebuilder:default=false
	Unnumbered bool `json:"unnumbered,omitempty"`
}

// OverlayProtocol is the control-plane protocol used for the overlay network.
// +kubebuilder:validation:Enum=IBGP
type OverlayProtocol string

const (
	// OverlayProtocolIBGP uses iBGP EVPN for the overlay control plane.
	OverlayProtocolIBGP OverlayProtocol = "IBGP"
)

// FabricOverlaySpec defines the overlay control-plane configuration.
// +kubebuilder:validation:XValidation:rule="self.protocol != 'IBGP' || has(self.ibgp)",message="ibgp must be set when protocol is IBGP"
// +kubebuilder:validation:XValidation:rule="self.routeTargetAllocation == oldSelf.routeTargetAllocation",message="routeTargetAllocation is immutable"
type FabricOverlaySpec struct {
	// protocol is the control-plane protocol used for the EVPN overlay.
	// +required
	Protocol OverlayProtocol `json:"protocol"`

	// ibgp configures the iBGP overlay when protocol is IBGP.
	// +optional
	IBGP *FabricIBGPSpec `json:"ibgp,omitempty"`

	// routeTargetAllocation controls how auto-derived route targets are built. It
	// selects the Global Administrator source: the fabric iBGP AS number for
	// ASNDerived, fixedGlobalAdministrator for FixedGlobalAdministrator and
	// FixedGlobalAdministratorRawVNI. FixedGlobalAdministratorRawVNI also uses the
	// raw VNI as the Local Administrator of RoutingDomain VRF route targets.
	// Defaults to the ASNDerived strategy (RFC 8365 auto-derivation from the fabric
	// iBGP AS number). It is immutable: changing it would re-derive every route
	// target on the fabric and break established EVPN adjacencies.
	// +required
	// +kubebuilder:default={strategy:ASNDerived}
	RouteTargetAllocation FabricRouteTargetAllocationSpec `json:"routeTargetAllocation"`
}

// RouteTargetAllocationStrategy selects how auto-derived route targets are built
// from a VNI. The Global Administrator sub-field is the fabric iBGP AS number for
// ASNDerived and fixedGlobalAdministrator for FixedGlobalAdministrator and
// FixedGlobalAdministratorRawVNI. The Local Administrator sub-field is
// auto-derived per RFC 8365 section 5.1.2.1 (A=0, Type=VXLAN, D-ID=0, Service
// ID=VNI), except for routed (RoutingDomain VRF) route targets under
// FixedGlobalAdministratorRawVNI, where it is the raw VNI.
//
// The Global Administrator is capped at 2 octets (1..65535) for every strategy:
// the RFC 8365 Local Administrator needs all 4 remaining octets to carry the
// 24-bit VNI in its Service ID field, leaving no room to widen the Global
// Administrator without losing the VNI.
//
// A RoutingDomain can override the strategy for its VRF route target with the
// evpn.wireapi.dev/dangerously-set-route-target-strategy label.
// +kubebuilder:validation:Enum=ASNDerived;FixedGlobalAdministrator;FixedGlobalAdministratorRawVNI
type RouteTargetAllocationStrategy string

const (
	// RouteTargetAllocationStrategyASNDerived uses the fabric iBGP AS number as the
	// Global Administrator; the ASN must be 2-octet (1..65535).
	RouteTargetAllocationStrategyASNDerived RouteTargetAllocationStrategy = "ASNDerived"
	// RouteTargetAllocationStrategyFixedGlobalAdministrator uses a fixed value as
	// the Global Administrator so route targets stay identical across fabrics. Use
	// it when a VNI/Network must span multiple fabrics (e.g. an EVPN Border Gateway
	// scenario). The fabric ASN never enters the route target, so it may be 4-octet;
	// a deliberate deviation from RFC 8365 ASN-based RT auto-derivation.
	RouteTargetAllocationStrategyFixedGlobalAdministrator RouteTargetAllocationStrategy = "FixedGlobalAdministrator"
	// RouteTargetAllocationStrategyFixedGlobalAdministratorRawVNI uses
	// fixedGlobalAdministrator as the Global Administrator like
	// FixedGlobalAdministrator, but routed (RoutingDomain VRF) route targets carry
	// the raw VNI as the Local Administrator, e.g. 1:501 for VNI 501. Network (L2)
	// route targets keep the RFC 8365 Local Administrator. The encodings cannot
	// collide: a raw VNI is below 2^24, an RFC 8365 Local Administrator at least
	// 2^28. Choose a Global Administrator that no other system combines with small
	// Local Administrator values.
	RouteTargetAllocationStrategyFixedGlobalAdministratorRawVNI RouteTargetAllocationStrategy = "FixedGlobalAdministratorRawVNI"
)

// FabricRouteTargetAllocationSpec controls route-target derivation per
// RFC 8365 section 5.1.2.1.
// +kubebuilder:validation:XValidation:rule="!(self.strategy in ['FixedGlobalAdministrator', 'FixedGlobalAdministratorRawVNI']) || has(self.fixedGlobalAdministrator)",message="fixedGlobalAdministrator must be set when strategy is FixedGlobalAdministrator or FixedGlobalAdministratorRawVNI"
// +kubebuilder:validation:XValidation:rule="self.strategy != 'ASNDerived' || !has(self.fixedGlobalAdministrator)",message="fixedGlobalAdministrator must not be set when strategy is ASNDerived"
type FabricRouteTargetAllocationSpec struct {
	// strategy selects how auto-derived route targets are built.
	// +required
	Strategy RouteTargetAllocationStrategy `json:"strategy"`

	// fixedGlobalAdministrator is the Global Administrator value used when strategy
	// is FixedGlobalAdministrator or FixedGlobalAdministratorRawVNI.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	FixedGlobalAdministrator *int32 `json:"fixedGlobalAdministrator,omitempty"`
}

// FabricIBGPSpec configures the iBGP overlay control plane.
// +kubebuilder:validation:XValidation:rule="size(self.routeReflectors) > 0",message="at least one route reflector group must be specified"
type FabricIBGPSpec struct {
	// asNumber is the BGP autonomous system number shared by all devices in the
	// iBGP fabric. Supports both plain format (1-4294967295) and dotted notation
	// (1-65535.0-65535) as per RFC 5396.
	// +required
	ASNumber intstr.IntOrString `json:"asNumber"`

	// routeReflectors lists the route reflector groups that provide iBGP scalability.
	// Each group designates a set of reflectors and their client devices.
	// +required
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MinItems=1
	RouteReflectors []RouteReflectorGroup `json:"routeReflectors"`

	// maximumPaths sets the maximum number of equal-cost iBGP paths used for
	// multipath load balancing on every device in the fabric. It applies to the
	// L2VPN EVPN address family of the overlay BGP instance and to the IPv4
	// unicast address family of the VRF-scoped BGP instances of RoutingDomains.
	// When omitted, the platform default (single best path) applies.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=64
	MaximumPaths *int8 `json:"maximumPaths,omitempty"`
}

// RouteReflectorGroup defines a set of BGP route reflectors and their clients.
type RouteReflectorGroup struct {
	// name is a unique identifier for this route reflector group within the fabric.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	Name string `json:"name"`

	// deviceSelector identifies which devices act as route reflectors in this group.
	// +required
	DeviceSelector metav1.LabelSelector `json:"deviceSelector"`

	// clientDeviceSelector identifies the devices that are route reflector clients
	// for this group.
	// +required
	ClientDeviceSelector metav1.LabelSelector `json:"clientDeviceSelector"`
}

// BUMType is the mechanism used to handle BUM (Broadcast, Unknown unicast,
// Multicast) traffic in the fabric.
// +kubebuilder:validation:Enum=Multicast
type BUMType string

const (
	// BUMTypeMulticast uses PIM sparse mode for BUM traffic forwarding.
	BUMTypeMulticast BUMType = "Multicast"
)

// FabricBUMSpec defines how BUM (Broadcast, Unknown unicast, Multicast) traffic
// is forwarded across the fabric.
// +kubebuilder:validation:XValidation:rule="self.type != 'Multicast' || has(self.pim)",message="pim must be set when type is Multicast"
// +kubebuilder:validation:XValidation:rule="self.type != 'Multicast' || has(self.defaultMulticastGroup)",message="defaultMulticastGroup is required when type is Multicast"
type FabricBUMSpec struct {
	// type selects the BUM forwarding mechanism.
	// +required
	Type BUMType `json:"type"`

	// pim configures PIM sparse mode when type is Multicast.
	// +optional
	PIM *FabricPIMSpec `json:"pim,omitempty"`

	// defaultMulticastGroup is the IPv4 multicast group programmed as the global
	// Layer 2 BUM mcast-group on every VTEP NVE. Required when type is Multicast.
	// Per-VNI mcast-group overrides are not supported.
	// +optional
	DefaultMulticastGroup *corev1alpha1.IPPrefix `json:"defaultMulticastGroup,omitempty"`
}

// FabricPIMSpec configures PIM sparse mode for BUM traffic.
type FabricPIMSpec struct {
	// anycastRendezvousPoints lists the anycast rendezvous point groups used for
	// PIM sparse mode. Anycast RPs share the same IP address across multiple
	// devices for redundancy.
	// +required
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MinItems=1
	AnycastRendezvousPoints []AnycastRendezvousPoint `json:"anycastRendezvousPoints"`
}

// AnycastRendezvousPoint defines an anycast PIM rendezvous point group.
type AnycastRendezvousPoint struct {
	// name is a unique identifier for this rendezvous point group within the fabric.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	Name string `json:"name"`

	// multicastGroups lists the multicast group address ranges served by this
	// rendezvous point. Each entry must be a valid IPv4 multicast CIDR prefix.
	// +required
	// +kubebuilder:validation:MinItems=1
	MulticastGroups []corev1alpha1.IPPrefix `json:"multicastGroups"`

	// deviceSelector identifies which devices are configured as rendezvous points
	// in this group.
	// +required
	DeviceSelector metav1.LabelSelector `json:"deviceSelector"`

	// clientDeviceSelector identifies the devices that register with the rendezvous
	// points in this group.
	// +required
	ClientDeviceSelector metav1.LabelSelector `json:"clientDeviceSelector"`
}

// FabricVTEPSpec identifies which devices act as VXLAN Tunnel Endpoints (VTEPs)
// and optionally configures their shared anycast gateway.
type FabricVTEPSpec struct {
	// deviceSelector identifies which devices are configured as VTEPs.
	// +required
	DeviceSelector metav1.LabelSelector `json:"deviceSelector"`

	// anycastVTEP enables allocation of an anycast VTEP loopback (lo2) on each
	// VTEP device. Disabling it removes the lo2 Claim and Interface the fabric
	// previously created; the underlying IP is released or retained per the
	// pool's reclaim policy.
	// +optional
	// +kubebuilder:default=false
	AnycastVTEP bool `json:"anycastVTEP,omitempty"`

	// anycastGateway configures the anycast gateway shared across all VTEP devices.
	// +optional
	AnycastGateway *FabricAnycastGatewaySpec `json:"anycastGateway,omitempty"`
}

// FabricAnycastGatewaySpec configures the anycast gateway on VTEP devices.
type FabricAnycastGatewaySpec struct {
	// virtualMAC is the shared MAC address used by all anycast gateway instances
	// across the fabric. Must be a valid IEEE 802 MAC address in colon-separated
	// hexadecimal notation (e.g. f0:0c:c1:5c:00:00).
	// +required
	// +kubebuilder:validation:Pattern=`^([0-9a-fA-F]{2}:){5}[0-9a-fA-F]{2}$`
	VirtualMAC string `json:"virtualMAC"`
}

// FabricStatus defines the observed state of Fabric.
type FabricStatus struct {
	// conditions represent the current state of the Fabric resource.
	// Each condition has a unique type and reflects the status of a specific aspect of the resource.
	// The status of each condition is one of True, False, or Unknown.
	// +listType=map
	// +listMapKey=type
	// +patchStrategy=merge
	// +patchMergeKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=fabrics
// +kubebuilder:resource:singular=fabric
// +kubebuilder:printcolumn:name="Underlay",type=string,JSONPath=`.spec.underlay.protocol`
// +kubebuilder:printcolumn:name="Overlay",type=string,JSONPath=`.spec.overlay.protocol`
// +kubebuilder:printcolumn:name="AS Number",type=string,JSONPath=`.spec.overlay.ibgp.asNumber`
// +kubebuilder:printcolumn:name="BUM",type=string,JSONPath=`.spec.bum.type`,priority=1
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"

// Fabric is the Schema for the fabrics API
type Fabric struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Specification of the desired state of the resource.
	// More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status
	// +required
	Spec FabricSpec `json:"spec"`

	// Status of the resource. This is set and updated automatically.
	// Read-only.
	// More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status
	// +optional
	Status FabricStatus `json:"status,omitzero"`
}

// GetConditions implements conditions.Getter.
func (f *Fabric) GetConditions() []metav1.Condition {
	return f.Status.Conditions
}

// SetConditions implements conditions.Setter.
func (f *Fabric) SetConditions(conditions []metav1.Condition) {
	f.Status.Conditions = conditions
}

// +kubebuilder:object:root=true

// FabricList contains a list of Fabric
type FabricList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Fabric `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(GroupVersion, &Fabric{}, &FabricList{})
		return nil
	})
}
