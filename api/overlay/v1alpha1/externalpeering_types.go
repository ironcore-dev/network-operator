// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"

	corev1alpha1 "github.com/ironcore-dev/network-operator/api/core/v1alpha1"
)

// ExternalPeeringSpec defines the desired state of ExternalPeering
type ExternalPeeringSpec struct {
	// deviceSelector identifies which devices are members of this external peering.
	// All devices whose labels match this selector will be enrolled.
	// +required
	DeviceSelector metav1.LabelSelector `json:"deviceSelector"`

	// routingDomainRef references the [RoutingDomain] used by this external peering.
	// ExternalPeerings on the same device and VRF share a BGP instance and must agree on localASNumber.
	// Immutable.
	// +required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="routingDomainRef is immutable"
	RoutingDomainRef corev1alpha1.LocalObjectReference `json:"routingDomainRef"`

	// peering is the specification of the bgp session attributes.
	// +required
	Peering Peering `json:"peering"`
}

type Peering struct {
	// sourceAddress specifies the source address configuration for the BGP session.
	// +required
	SourceAddress SourceAddress `json:"sourceAddress"`

	// localASNumber is the autonomous system number (ASN) for the BGP router created for this external peering.
	// Supports both plain format (1-4294967295) and dotted notation (0-65535.0-65535) as per RFC 5396.
	// Immutable.
	// +required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="localASNumber is immutable"
	LocalASNumber intstr.IntOrString `json:"localASNumber"`

	// remoteASNumber is the autonomous system number (ASN) of the external BGP peer.
	// Supports both plain format (1-4294967295) and dotted notation (0-65535.0-65535) as per RFC 5396.
	// Immutable.
	// +required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="remoteASNumber is immutable"
	RemoteASNumber intstr.IntOrString `json:"remoteASNumber"`

	// listenRange is the IP address (range) of the external BGP peer.
	// If a single IP address is specified, it should be in given with a /32 CIDR notation.
	// Immutable.
	// +required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="listenRange is immutable"
	// +kubebuilder:validation:XValidation:rule="self.endsWith('/32')",message="listenRange must be a /32; dynamic listen ranges are not yet supported"
	ListenRange corev1alpha1.IPPrefix `json:"listenRange"`

	// AddressFamilies configures address family specific settings for this BGP peer.
	// Presence of an address-family field enables its SAFI; use an empty object ({}) to enable it with default settings.
	// +optional
	AddressFamilies *BGPPeerAddressFamilies `json:"addressFamilies,omitempty"`

	// LocalAS configures the local AS number and how it factors into BGP announcements for this peer.
	// +optional
	LocalAS *corev1alpha1.LocalAS `json:"localAS,omitempty"`

	// TTL sets the time-to-live for eBGP sessions that span multiple hops.
	// When set, allows establishing eBGP sessions with non-directly-connected peers
	// by setting the IP TTL of outgoing BGP packets to this value.
	// When unset, eBGP multihop is disabled (equivalent to TTL=1 — directly connected peers only).
	// +optional
	// +kubebuilder:validation:Minimum=2
	// +kubebuilder:validation:Maximum=255
	TTL *int32 `json:"ttl,omitempty"`

	// BFD defines the Bidirectional Forwarding Detection configuration for the interface.
	// BFD is only applicable for Layer 3 interfaces.
	// +optional
	BFD *corev1alpha1.BFD `json:"bfd,omitempty"`
}

// BGPPeerAddressFamilies defines the address family specific configuration for a BGP peer.
// Presence of an address-family field enables its SAFI.
// Use an empty object ({}) to enable it with default settings.
type BGPPeerAddressFamilies struct {
	// Ipv4Unicast enables IPv4 unicast and configures its settings for this peer.
	// +optional
	Ipv4Unicast *BGPPeerAddressFamily `json:"ipv4Unicast,omitempty"`

	// Ipv6Unicast enables IPv6 unicast and configures its settings for this peer.
	// +optional
	Ipv6Unicast *BGPPeerAddressFamily `json:"ipv6Unicast,omitempty"`

	// L2vpnEvpn enables L2VPN EVPN and configures its settings for this peer.
	// +optional
	L2vpnEvpn *BGPPeerAddressFamily `json:"l2vpnEvpn,omitempty"`
}

// BGPPeerAddressFamily defines common configuration for an enabled BGP peer address family.
type BGPPeerAddressFamily struct {
	// InboundRoutingPolicy defines a RoutingPolicy applied to routes received from this peer
	// for this address family.
	// +optional
	InboundRoutingPolicy *RoutingPolicy `json:"inboundRoutingPolicy,omitempty"`

	// OutboundRoutingPolicy defines a RoutingPolicy applied to routes advertised to this peer
	// for this address family.
	// +optional
	OutboundRoutingPolicy *RoutingPolicy `json:"outboundRoutingPolicy,omitempty"`
}

type RoutingPolicy struct {
	// Template defines the template for the RoutingPolicy.
	// +required
	Template RoutingPolicyTemplate `json:"template"`
}

type RoutingPolicyTemplate struct {
	// Spec defines the desired state of the RoutingPolicy.
	// +required
	Spec RoutingPolicySpec `json:"spec"`
}

// RoutingPolicySpec defines the desired state of RoutingPolicy
type RoutingPolicySpec struct {
	// A list of policy statements to apply.
	// +required
	// +listType=map
	// +listMapKey=sequence
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=100
	Statements []PolicyStatement `json:"statements"`
}

type PolicyStatement struct {
	// The sequence number of the policy statement.
	// +required
	// +kubebuilder:validation:Minimum=1
	Sequence int32 `json:"sequence"`

	// Conditions define the match criteria for this statement.
	// If no conditions are specified, the statement matches all routes.
	// +optional
	Conditions *PolicyConditions `json:"conditions,omitempty"`

	// Actions define what to do when conditions match.
	// +required
	Actions PolicyActions `json:"actions"`
}

// PolicyConditions defines the match criteria for a policy statement.
type PolicyConditions struct {
	// MatchPrefixSet matches routes against a PrefixSet resource.
	// +optional
	MatchPrefixSet *PrefixSetMatchCondition `json:"matchPrefixSet,omitempty"`

	// MatchCommunitySet matches routes against a CommunitySet resource.
	// +optional
	MatchCommunitySet *CommunitySetMatchCondition `json:"matchCommunitySet,omitempty"`

	// MatchExtendedCommunitySet matches routes against a CommunitySet resource of type Extended.
	// +optional
	MatchExtendedCommunitySet *CommunitySetMatchCondition `json:"matchExtendedCommunitySet,omitempty"`
}

// PrefixSetMatchCondition defines the condition for matching against a PrefixSet.
type PrefixSetMatchCondition struct {
	// PrefixSet defines the template for the PrefixSet.
	// +required
	PrefixSet PrefixSet `json:"prefixSet"`
}

// CommunitySetMatchCondition defines the condition for matching against a CommunitySet.
type CommunitySetMatchCondition struct {
	// CommunitySet defines the template for the CommunitySet.
	// +required
	CommunitySet CommunitySet `json:"communitySet"`

	// MatchSetOption defines if the route must match 'Any' or 'All' of the community members in the set.
	// +optional
	// +kubebuilder:default=Any
	MatchSetOption corev1alpha1.MatchSetOption `json:"matchSetOption,omitempty"`
}

type PrefixSet struct {
	// Template defines the template for the PrefixSet.
	// +required
	Template PrefixSetTemplate `json:"template"`
}

type PrefixSetTemplate struct {
	// Spec defines the desired state of the PrefixSet.
	// +required
	Spec PrefixSetSpec `json:"spec"`
}

// PrefixSetSpec defines the desired state of PrefixSet
type PrefixSetSpec struct {
	// A list of entries to apply.
	// The address families (IPv4, IPv6) of all prefixes in the list must match.
	// +required
	// +listType=map
	// +listMapKey=sequence
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=100
	Entries []corev1alpha1.PrefixEntry `json:"entries"`
}

type CommunitySet struct {
	// Template defines the template for the CommunitySet.
	// +required
	Template CommunitySetTemplate `json:"template"`
}

type CommunitySetTemplate struct {
	// Spec defines the desired state of the CommunitySet.
	// +required
	Spec CommunitySetSpec `json:"spec"`
}

// CommunitySetSpec defines the desired state of CommunitySet.
type CommunitySetSpec struct {
	// Type is the type of the CommunitySet. It can be either "Standard" (a
	// standard BGP community-list) or "Extended" (an extended community-list).
	// Immutable.
	// +required
	// +kubebuilder:default=Standard
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="Type is immutable"
	Type corev1alpha1.CommunitySetType `json:"type"`

	// Members is the ordered list of community-list entries.
	// +required
	// +listType=map
	// +listMapKey=sequence
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=100
	Members []corev1alpha1.CommunityMember `json:"members"`
}

// PolicyActions defines the actions to take when a policy statement matches.
// +kubebuilder:validation:XValidation:rule="self.routeDisposition == 'AcceptRoute' || !has(self.bgpActions)",message="bgpActions cannot be specified when routeDisposition is RejectRoute"
type PolicyActions struct {
	// RouteDisposition specifies whether to accept or reject the route.
	// +required
	RouteDisposition corev1alpha1.RouteDisposition `json:"routeDisposition"`

	// BgpActions specifies BGP-specific actions to apply when the route is accepted.
	// Only applicable when RouteDisposition is AcceptRoute.
	// +optional
	BgpActions *BgpActions `json:"bgpActions,omitempty"`
}

// BgpActions defines BGP-specific actions for a policy statement.
// +kubebuilder:validation:XValidation:rule="has(self.setCommunity) || has(self.setExtCommunity) || has(self.setASPath) || has(self.setNextHop)",message="at least one BGP action must be specified"
type BgpActions struct {
	// SetCommunity configures BGP standard community attributes.
	// +optional
	SetCommunity *SetCommunityAction `json:"setCommunity,omitempty"`

	// SetExtCommunity configures BGP extended community attributes.
	// +optional
	SetExtCommunity *SetExtCommunityAction `json:"setExtCommunity,omitempty"`

	// SetASPath configures modifications to the BGP AS path attribute.
	// +optional
	SetASPath *corev1alpha1.SetASPathAction `json:"setASPath,omitempty"`

	// SetNextHop configures the BGP next-hop for advertised routes.
	// +optional
	SetNextHop *corev1alpha1.SetNextHopAction `json:"setNextHop,omitempty"`
}

// SetCommunityAction defines the action to set BGP standard communities.
type SetCommunityAction struct {
	// Communities is the list of BGP standard communities to set.
	// The communities must be in the format defined by [RFC 1997].
	// [RFC 1997]: https://datatracker.ietf.org/doc/html/rfc1997
	// +required
	// +kubebuilder:validation:MinItems=1
	Communities []string `json:"communities"`

	// Operation controls whether attributes are added (Add) to the communities or
	// if the communities attributes are replaced (Replace).
	// +optional
	// +kubebuilder:default=Replace
	Operation corev1alpha1.CommunityOperation `json:"operation,omitempty"`
}

// SetExtCommunityAction defines the action to set BGP extended communities.
type SetExtCommunityAction struct {
	// Communities is the list of BGP extended communities to set.
	// The communities must be in the format defined by [RFC 4360].
	// [RFC 4360]: https://datatracker.ietf.org/doc/html/rfc4360
	// +required
	// +kubebuilder:validation:MinItems=1
	Communities []string `json:"communities"`

	// Operation controls whether the communities are added to the route's existing
	// communities (Add) or replace them (Replace).
	// +optional
	// +kubebuilder:default=Replace
	Operation corev1alpha1.CommunityOperation `json:"operation,omitempty"`
}

// SourceAddressType defines the type of source address used for the BGP session.
// It can only be "Loopback".
// +kubebuilder:validation:Enum=Loopback
type SourceAddressType string

const (
	SourceAddressTypeLoopback SourceAddressType = "Loopback"
)

type SourceAddress struct {
	// type is the type of source address used for the BGP session.
	// +required
	Type SourceAddressType `json:"type"`

	// Name is the name of the interface.
	// ExternalPeerings selecting the same device and interface name share a loopback and address Claim.
	// They must reference the same RoutingDomain and IPAddressPool. Shared resources are retained
	// until the last consumer releases them, including when a device no longer matches its selector.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=255
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="Name is immutable"
	Name string `json:"name"`

	// ipAddressPoolRef references the [IPAddressPool] used for allocating interfaces addresses on the device(s).
	// Immutable.
	// +required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="ipAddressPoolRef is immutable"
	IPAddressPoolRef corev1alpha1.LocalObjectReference `json:"ipAddressPoolRef"`
}

// ExternalPeeringStatus defines the observed state of ExternalPeering.
type ExternalPeeringStatus struct {
	// For Kubernetes API conventions, see:
	// https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md#typical-status-properties

	// conditions represent the current state of the ExternalPeering resource.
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
// +kubebuilder:resource:path=externalpeerings
// +kubebuilder:resource:singular=externalpeering
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// ExternalPeering is the Schema for the externalpeerings API
type ExternalPeering struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Specification of the desired state of the resource.
	// More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status
	// +required
	Spec ExternalPeeringSpec `json:"spec"`

	// Status of the resource. This is set and updated automatically.
	// Read-only.
	// More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status
	// +optional
	Status ExternalPeeringStatus `json:"status,omitzero"`
}

// GetConditions implements conditions.Getter.
func (p *ExternalPeering) GetConditions() []metav1.Condition {
	return p.Status.Conditions
}

// SetConditions implements conditions.Setter.
func (p *ExternalPeering) SetConditions(conds []metav1.Condition) {
	p.Status.Conditions = conds
}

// +kubebuilder:object:root=true

// ExternalPeeringList contains a list of ExternalPeering
type ExternalPeeringList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []ExternalPeering `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &ExternalPeering{}, &ExternalPeeringList{})
		return nil
	})
}
