// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"sync"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// BGPSpec defines the desired state of BGP
// +kubebuilder:validation:XValidation:rule="(!has(self.vrfRef) && !has(oldSelf.vrfRef)) || (has(self.vrfRef) && has(oldSelf.vrfRef) && self.vrfRef == oldSelf.vrfRef)",message="VrfRef is immutable"
// +kubebuilder:validation:XValidation:rule="!has(self.addressFamilies) || !has(self.addressFamilies.l2vpnEvpn) || !has(self.addressFamilies.l2vpnEvpn.exportGatewayIP) || !self.addressFamilies.l2vpnEvpn.exportGatewayIP || has(self.vrfRef)",message="exportGatewayIP requires vrfRef when true"
// +kubebuilder:validation:XValidation:rule="!has(self.addressFamilies) || !has(self.addressFamilies.l2vpnEvpn) || !has(self.addressFamilies.l2vpnEvpn.exportGatewayIP) || !self.addressFamilies.l2vpnEvpn.exportGatewayIP || ((has(self.addressFamilies.ipv4Unicast) && has(self.addressFamilies.ipv4Unicast.enabled) && self.addressFamilies.ipv4Unicast.enabled) || (has(self.addressFamilies.ipv6Unicast) && has(self.addressFamilies.ipv6Unicast.enabled) && self.addressFamilies.ipv6Unicast.enabled))",message="exportGatewayIP requires an enabled unicast address family when true"
type BGPSpec struct {
	// DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.
	// Immutable.
	// +required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="DeviceRef is immutable"
	DeviceRef LocalObjectReference `json:"deviceRef"`

	// VrfRef is an optional reference to the VRF this BGP instance is scoped to.
	// When omitted, the BGP instance is configured in the default VRF.
	// Immutable.
	// +optional
	VrfRef *LocalObjectReference `json:"vrfRef,omitempty"`

	// ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this interface.
	// This reference is used to link the BGP to its provider-specific configuration.
	// +optional
	ProviderConfigRef *TypedLocalObjectReference `json:"providerConfigRef,omitempty"`

	// AdminState indicates whether this BGP router is administratively up or down.
	// +optional
	// +kubebuilder:default=Up
	AdminState AdminState `json:"adminState,omitempty"`

	// ASNumber is the autonomous system number (ASN) for the BGP router.
	// Supports both plain format (1-4294967295) and dotted notation (0-65535.0-65535) as per RFC 5396.
	// Immutable.
	// +required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="ASNumber is immutable"
	ASNumber intstr.IntOrString `json:"asNumber"`

	// RouterID is the BGP router identifier, used in BGP messages to identify the originating router.
	// Follows dotted quad notation (IPv4 format).
	// +required
	// +kubebuilder:validation:Format=ipv4
	RouterID string `json:"routerId"`

	// AddressFamilies configures supported BGP address families and their specific settings.
	// +optional
	AddressFamilies *BGPAddressFamilies `json:"addressFamilies,omitempty"`
}

// BGPMultipath defines the configuration for BGP multipath behavior.
type BGPMultipath struct {
	// Enabled determines whether BGP is allowed to use multiple paths for forwarding.
	// When false, BGP will only use a single best path regardless of multiple equal-cost paths.
	// +optional
	Enabled bool `json:"enabled,omitempty"`

	// Ebgp configures multipath behavior for external BGP (eBGP) paths.
	// +optional
	Ebgp *BGPMultipathEbgp `json:"ebgp,omitempty"`

	// Ibgp configures multipath behavior for internal BGP (iBGP) paths.
	// +optional
	Ibgp *BGPMultipathIbgp `json:"ibgp,omitempty"`
}

// BGPMultipathEbgp defines the configuration for eBGP multipath behavior.
type BGPMultipathEbgp struct {
	// AllowMultipleAs enables the use of multiple paths with different AS paths for eBGP.
	// When true, relaxes the requirement that multipath candidates must have identical AS paths.
	// This corresponds to the "RelaxAs" mode.
	// +optional
	AllowMultipleAs bool `json:"allowMultipleAs,omitempty"`

	// MaximumPaths sets the maximum number of eBGP paths that can be used for multipath load balancing.
	// Valid range is 1-64 when specified. When omitted, no explicit limit is configured.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=64
	MaximumPaths int8 `json:"maximumPaths,omitempty"`
}

// BGPMultipathIbgp defines the configuration for iBGP multipath behavior.
type BGPMultipathIbgp struct {
	// MaximumPaths sets the maximum number of iBGP paths that can be used for multipath load balancing.
	// Valid range is 1-64 when specified. When omitted, no explicit limit is configured.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=64
	MaximumPaths int8 `json:"maximumPaths,omitempty"`
}

// BGPAddressFamilies defines the configuration for supported BGP address families.
type BGPAddressFamilies struct {
	// Ipv4Unicast configures IPv4 unicast address family support.
	// Enables exchange of IPv4 unicast routes between BGP peers.
	// +optional
	Ipv4Unicast *BGPUnicastAddressFamily `json:"ipv4Unicast,omitempty"`

	// Ipv6Unicast configures IPv6 unicast address family support.
	// Enables exchange of IPv6 unicast routes between BGP peers.
	// +optional
	Ipv6Unicast *BGPUnicastAddressFamily `json:"ipv6Unicast,omitempty"`

	// L2vpnEvpn configures L2VPN EVPN address family support and Type-5 export settings.
	// Enables exchange of Ethernet VPN routes for overlay network services.
	// On VRF-scoped BGP instances, only the export settings take effect.
	// +optional
	L2vpnEvpn *BGPL2vpnEvpn `json:"l2vpnEvpn,omitempty"`
}

// BGPAddressFamily defines common configuration for a BGP address family.
type BGPAddressFamily struct {
	// Enabled determines whether this address family is activated for BGP sessions.
	// When false, the address family is not negotiated with peers.
	// +optional
	Enabled bool `json:"enabled,omitempty"`

	// Multipath configures address family specific multipath behavior.
	// When specified, overrides global multipath settings for this address family.
	// +optional
	Multipath *BGPMultipath `json:"multipath,omitempty"`
}

// BGPUnicastAddressFamily defines configuration for IPv4 and IPv6 unicast address families.
type BGPUnicastAddressFamily struct {
	BGPAddressFamily `json:",inline"`

	// RedistributeDirectRoutes controls redistribution of directly connected
	// routes into this BGP address family.
	// +optional
	RedistributeDirectRoutes *BGPRedistributeDirectRoutes `json:"redistributeDirectRoutes,omitempty"`

	// RedistributeStaticRoutes controls redistribution of static routes into
	// this BGP address family.
	// +optional
	RedistributeStaticRoutes *BGPRedistributeStaticRoutes `json:"redistributeStaticRoutes,omitempty"`
	// AggregateAddresses configures BGP aggregate-address entries for this address family.
	// Each entry summarizes a group of more-specific prefixes into a single advertisement.
	// +optional
	AggregateAddresses []BGPAggregateAddress `json:"aggregateAddresses,omitempty"`
}

// BGPRedistributeDirectRoutes configures redistribution of directly connected
// routes into a BGP address family.
type BGPRedistributeDirectRoutes struct {
	// RoutingPolicyRef references a RoutingPolicy to apply during redistribution.
	// +required
	RoutingPolicyRef LocalObjectReference `json:"routingPolicyRef"`
}

// BGPRedistributeStaticRoutes configures redistribution of static routes into
// a BGP address family.
type BGPRedistributeStaticRoutes struct {
	// RoutingPolicyRef references a RoutingPolicy to apply during redistribution.
	// +required
	RoutingPolicyRef LocalObjectReference `json:"routingPolicyRef"`
}

// BGPAggregateAddress configures a single BGP aggregate-address entry.
type BGPAggregateAddress struct {
	// Prefix is the aggregate prefix to advertise in CIDR notation.
	// +required
	Prefix IPPrefix `json:"prefix"`
	// SummaryOnly suppresses advertisement of more-specific prefixes covered by this aggregate.
	// +optional
	SummaryOnly bool `json:"summaryOnly,omitempty"`
	// AttributeMap holds an optional reference to a RoutingPolicy applied to the aggregate advertisement.
	// +optional
	AttributeMap *BGPAggregateAttributeMap `json:"attributeMap,omitempty"`
}

// BGPAggregateAttributeMap references a RoutingPolicy to apply to a BGP aggregate advertisement.
type BGPAggregateAttributeMap struct {
	// RoutingPolicyRef references the RoutingPolicy to apply.
	// +required
	RoutingPolicyRef LocalObjectReference `json:"routingPolicyRef"`
}

// BGPL2vpnEvpn defines L2VPN EVPN session and Type-5 export configuration.
type BGPL2vpnEvpn struct {
	BGPAddressFamily `json:",inline"`

	// ExportGatewayIP advertises a gateway IP overlay index (RFC 9136) in Type-5
	// routes originated from all enabled unicast address families of this VRF-scoped
	// BGP instance, independently of Enabled. It does not select the gateway address
	// or enable receiver-side resolution. Remote VTEPs need a matching RT-2 MAC/IP route.
	// When not set, provider-specific settings or platform defaults apply.
	// +optional
	ExportGatewayIP *bool `json:"exportGatewayIP,omitempty"`

	// RouteTargetPolicy configures route target filtering behavior for EVPN routes.
	// Controls which routes are retained based on route target matching.
	// +optional
	RouteTargetPolicy *BGPRouteTargetPolicy `json:"routeTargetPolicy,omitempty"`
}

// BGPRouteTargetPolicy defines the policy for route target filtering in EVPN.
type BGPRouteTargetPolicy struct {
	// RetainAll controls whether all route targets are retained regardless of import policy.
	// +optional
	RetainAll bool `json:"retainAll,omitempty"`
}

// BGPStatus defines the observed state of BGP.
type BGPStatus struct {
	// The conditions are a list of status objects that describe the state of the BGP.
	// +listType=map
	// +listMapKey=type
	// +patchStrategy=merge
	// +patchMergeKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=bgp
// +kubebuilder:printcolumn:name="AS Number",type=string,JSONPath=`.spec.asNumber`
// +kubebuilder:printcolumn:name="Router-ID",type=string,JSONPath=`.spec.routerId`
// +kubebuilder:printcolumn:name="Device",type=string,JSONPath=`.spec.deviceRef.name`
// +kubebuilder:printcolumn:name="Admin State",type=string,JSONPath=`.spec.adminState`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Configured",type=string,JSONPath=`.status.conditions[?(@.type=="Configured")].status`,priority=1
// +kubebuilder:printcolumn:name="Paused",type=string,JSONPath=`.status.conditions[?(@.type=="Paused")].status`,priority=1
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"

// BGP is the Schema for the bgp API
type BGP struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Specification of the desired state of the resource.
	// More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status
	// +required
	Spec BGPSpec `json:"spec"`

	// Status of the resource. This is set and updated automatically.
	// Read-only.
	// More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status
	// +optional
	Status BGPStatus `json:"status,omitempty,omitzero"`
}

// GetConditions implements conditions.Getter.
func (bgp *BGP) GetConditions() []metav1.Condition {
	return bgp.Status.Conditions
}

// SetConditions implements conditions.Setter.
func (bgp *BGP) SetConditions(conditions []metav1.Condition) {
	bgp.Status.Conditions = conditions
}

// +kubebuilder:object:root=true

// BGPList contains a list of BGP
type BGPList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []BGP `json:"items"`
}

var (
	BGPDependencies   []schema.GroupVersionKind
	bgpDependenciesMu sync.Mutex
)

func RegisterBGPDependency(gvk schema.GroupVersionKind) {
	bgpDependenciesMu.Lock()
	defer bgpDependenciesMu.Unlock()
	BGPDependencies = append(BGPDependencies, gvk)
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(GroupVersion, &BGP{}, &BGPList{})
		return nil
	})
}
