// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	corev1alpha1 "github.com/ironcore-dev/network-operator/api/core/v1alpha1"
)

// InterconnectSpec defines the desired state of Interconnect.
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.anycastAddressPoolRef) || (has(self.anycastAddressPoolRef) && self.anycastAddressPoolRef == oldSelf.anycastAddressPoolRef)",message="anycastAddressPoolRef is immutable once set"
type InterconnectSpec struct {
	// interfaceRefs lists the Physical DCI Interfaces on member Border Gateway devices
	// together with their IPv4 addresses and optional MTUs. The Interconnect controller
	// atomically patches the IPv4 address, optional MTU, and the evpn.wireapi.dev/interconnect
	// label onto each referenced Interface, and removes the address and label when the
	// port leaves the Interconnect. Users must not manage ipv4, manage mtu when set here,
	// or remove/modify the controller-managed evpn.wireapi.dev/interconnect label while
	// the port is managed.
	// +required
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MinItems=2
	// +kubebuilder:validation:MaxItems=24
	// +kubebuilder:validation:XValidation:rule="self.all(i, self.exists_one(j, j.address.split('/')[0] == i.address.split('/')[0]))",message="interfaceRefs must not contain duplicate IPv4 host addresses"
	InterfaceRefs []InterconnectInterface `json:"interfaceRefs"`

	// dci configures the Data Center Interconnect underlay and overlay protocols.
	// +required
	DCI InterconnectDCISpec `json:"dci"`

	// siteIDPoolRef references the IndexPool from which this site's unique Multi-Site
	// identifier is allocated (one identifier per site). On Cisco NX-OS this is rendered
	// as `evpn multisite border-gateway <id>`. The Claim is named `<fabric>-site-id`
	// so operators may pre-provision a specific site ID.
	// Immutable.
	// +required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="siteIDPoolRef is immutable"
	SiteIDPoolRef corev1alpha1.LocalObjectReference `json:"siteIDPoolRef"`

	// anycastAddressPoolRef references the IPAddressPool from which the shared anycast
	// VTEP VIP (`Loopback9`) is allocated. Required for members whose provider uses a
	// shared anycast address (Cisco NX-OS Anycast Border Gateway). The Claim is named
	// `<interconnect>-anycast-vip` so operators may pre-provision a specific VIP.
	// Immutable once set.
	// +optional
	AnycastAddressPoolRef *corev1alpha1.LocalObjectReference `json:"anycastAddressPoolRef,omitempty"`
}

// InterconnectInterface references a user-owned Physical DCI Interface and defines
// the IPv4 address and optional MTU applied to it by the Interconnect controller.
type InterconnectInterface struct {
	corev1alpha1.LocalObjectReference `json:",inline"`

	// address is the IPv4 CIDR prefix (typically a /31 agreed with the ISN side)
	// patched onto the referenced DCI Interface.
	// +required
	// +kubebuilder:validation:Type=string
	// +kubebuilder:validation:MaxLength=18
	// +kubebuilder:validation:XValidation:rule="isCIDR(self) && cidr(self).ip().family() == 4",message="address must be an IPv4 CIDR prefix"
	Address corev1alpha1.IPPrefix `json:"address"`

	// mtu optionally overrides the MTU patched onto the referenced DCI Interface.
	// When unset, the Interface's existing MTU is left untouched.
	// +optional
	// +kubebuilder:validation:Minimum=576
	// +kubebuilder:validation:Maximum=9216
	MTU *int32 `json:"mtu,omitempty"`
}

// InterconnectDCISpec defines the DCI underlay and overlay protocol configuration.
type InterconnectDCISpec struct {
	// underlay configures the DCI underlay routing protocol.
	// +required
	Underlay InterconnectUnderlaySpec `json:"underlay"`

	// overlay configures the inter-AZ EVPN overlay peering.
	// +required
	Overlay InterconnectOverlaySpec `json:"overlay"`
}

// InterconnectUnderlayProtocol is the routing protocol used on DCI underlay links.
// +kubebuilder:validation:Enum=OSPF
type InterconnectUnderlayProtocol string

const (
	// InterconnectUnderlayProtocolOSPF uses OSPF (instance DCI) on DCI links.
	InterconnectUnderlayProtocolOSPF InterconnectUnderlayProtocol = "OSPF"
)

// InterconnectUnderlaySpec configures the DCI underlay protocol.
type InterconnectUnderlaySpec struct {
	// protocol is the routing protocol used on DCI links.
	// +required
	Protocol InterconnectUnderlayProtocol `json:"protocol"`
}

// InterconnectOverlayProtocol is the peering protocol used for inter-AZ EVPN overlay sessions.
// +kubebuilder:validation:Enum=BGP
type InterconnectOverlayProtocol string

const (
	// InterconnectOverlayProtocolBGP uses eBGP L2VPN EVPN for inter-AZ peering.
	InterconnectOverlayProtocolBGP InterconnectOverlayProtocol = "BGP"
)

// InterconnectOverlaySpec configures inter-AZ EVPN overlay peering.
type InterconnectOverlaySpec struct {
	// protocol is the peering protocol used for inter-AZ EVPN sessions.
	// +required
	Protocol InterconnectOverlayProtocol `json:"protocol"`

	// interconnectSelector selects remote Interconnect resources in the same namespace
	// to peer with. An empty selector matches all other Interconnects (self and same-Fabric
	// Interconnects are always excluded). Selectors must be configured reciprocally across
	// participating sites (for example via a shared evpn.wireapi.dev/interconnect-group label).
	// +required
	InterconnectSelector metav1.LabelSelector `json:"interconnectSelector"`

	// bgp holds optional BGP peering overrides.
	// +optional
	BGP *InterconnectOverlayBGP `json:"bgp,omitempty"`
}

// InterconnectOverlayBGP holds optional BGP settings for inter-AZ EVPN sessions.
type InterconnectOverlayBGP struct {
	// ttl sets the eBGP multihop TTL (time-to-live) for inter-AZ sessions.
	// Defaults to 5.
	// +optional
	// +kubebuilder:default=5
	// +kubebuilder:validation:Minimum=2
	// +kubebuilder:validation:Maximum=255
	TTL *int32 `json:"ttl,omitempty"`
}

// InterconnectStatus defines the observed state of Interconnect.
type InterconnectStatus struct {
	// siteID is the allocated Multi-Site identifier for this site.
	// +optional
	SiteID *int64 `json:"siteId,omitempty"`

	// conditions represent the current state of the Interconnect resource.
	// +listType=map
	// +listMapKey=type
	// +patchStrategy=merge
	// +patchMergeKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=evic
// +kubebuilder:validation:XValidation:rule="self.metadata.name.size() <= 63",message="Interconnect name must be at most 63 characters"
// +kubebuilder:printcolumn:name="Site-ID",type=integer,JSONPath=`.status.siteId`
// +kubebuilder:printcolumn:name="Underlay",type=string,JSONPath=`.spec.dci.underlay.protocol`
// +kubebuilder:printcolumn:name="Overlay",type=string,JSONPath=`.spec.dci.overlay.protocol`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="UnderlayConverged",type=string,JSONPath=`.status.conditions[?(@.type=="UnderlayConverged")].status`,priority=1
// +kubebuilder:printcolumn:name="OverlayConverged",type=string,JSONPath=`.status.conditions[?(@.type=="OverlayConverged")].status`,priority=1
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"

// Interconnect is the Schema for the interconnects API.
// It orchestrates Layer 1 EVPN Multi-Site Border Gateways for one Fabric.
type Interconnect struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitempty,omitzero"`

	// spec defines the desired state of Interconnect
	// +required
	Spec InterconnectSpec `json:"spec"`

	// status defines the observed state of Interconnect
	// +optional
	Status InterconnectStatus `json:"status,omitempty,omitzero"`
}

// GetConditions implements conditions.Getter.
func (in *Interconnect) GetConditions() []metav1.Condition {
	return in.Status.Conditions
}

// SetConditions implements conditions.Setter.
func (in *Interconnect) SetConditions(conditions []metav1.Condition) {
	in.Status.Conditions = conditions
}

// +kubebuilder:object:root=true

// InterconnectList contains a list of Interconnect.
type InterconnectList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Interconnect `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(GroupVersion, &Interconnect{}, &InterconnectList{})
		return nil
	})
}
