// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// RoutingDomainSpec defines the desired state of RoutingDomain
type RoutingDomainSpec struct {
	// name of the VRF created for the RoutingDomain.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=32
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="Name is immutable"
	Name string `json:"name"`

	// bgp configures the VRF-scoped BGP instances generated for this RoutingDomain.
	// +optional
	BGP *RoutingDomainBGPSpec `json:"bgp,omitempty"`
}

// RoutingDomainBGPSpec defines settings for the VRF-scoped BGP instances of a RoutingDomain.
type RoutingDomainBGPSpec struct {
	// addressFamilies configures address-family-specific settings for the VRF-scoped BGP instances.
	// +optional
	AddressFamilies *RoutingDomainBGPAddressFamilies `json:"addressFamilies,omitempty"`
}

// RoutingDomainBGPAddressFamilies configures address-family-specific BGP settings for a RoutingDomain.
type RoutingDomainBGPAddressFamilies struct {
	// ipv4Unicast configures IPv4 unicast settings for the VRF-scoped BGP instances.
	// +optional
	Ipv4Unicast *RoutingDomainBGPUnicastAddressFamily `json:"ipv4Unicast,omitempty"`
}

// RoutingDomainBGPUnicastAddressFamily defines unicast address family settings for a RoutingDomain's BGP instances.
type RoutingDomainBGPUnicastAddressFamily struct {
	// redistributeHostRoutes redistributes locally learned host routes (ARP/ND) into this
	// address family on the selected Devices. At most one entry's deviceSelector may match a given Device.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	RedistributeHostRoutes []RoutingDomainHostRouteRedistribution `json:"redistributeHostRoutes"`
}

// RoutingDomainHostRouteRedistribution associates a host-route redistribution policy with a set of Devices.
type RoutingDomainHostRouteRedistribution struct {
	// deviceSelector selects the Devices this entry applies to.
	// +required
	DeviceSelector metav1.LabelSelector `json:"deviceSelector"`

	// routingPolicy is the policy applied to the redistributed host routes.
	// +required
	RoutingPolicy RoutingPolicy `json:"routingPolicy"`
}

// RoutingDomainStatus defines the observed state of RoutingDomain.
type RoutingDomainStatus struct {
	// encapsulations lists the encapsulations allocated for the RoutingDomain in a stable order.
	// +optional
	// +listType=atomic
	Encapsulations []RoutingDomainEncapsulation `json:"encapsulations,omitempty"`

	// networkCount is the number of Networks referencing the RoutingDomain.
	// +optional
	NetworkCount int32 `json:"networkCount,omitempty"`

	// deviceCount reports the total number of Devices selected by the NetworkAttachments of Networks referencing the RoutingDomain, and how many of those Devices have the RoutingDomain realized.
	// +optional
	DeviceCount *DeviceCounts `json:"deviceCount,omitempty"`

	// conditions represent the current state of the RoutingDomain resource.
	// Each condition has a unique type and reflects the status of a specific aspect of the resource.
	// The status of each condition is one of True, False, or Unknown.
	// +listType=map
	// +listMapKey=type
	// +patchStrategy=merge
	// +patchMergeKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// DeviceCounts describes on how many Devices a RoutingDomain is realized.
type DeviceCounts struct {
	// realized is the number of Devices on which the VRF, the routed EVPNInstance and the VRF BGP instance of the RoutingDomain are configured.
	// +required
	Realized int32 `json:"realized"`

	// total is the number of Devices selected by the NetworkAttachments of all Networks referencing the RoutingDomain.
	// +required
	Total int32 `json:"total"`
}

// RoutingDomainEncapsulationType is the encapsulation method used by a RoutingDomain.
// +kubebuilder:validation:Enum=VXLAN
type RoutingDomainEncapsulationType string

const (
	// RoutingDomainEncapsulationTypeVXLAN uses VXLAN with an L3 VNI.
	RoutingDomainEncapsulationTypeVXLAN RoutingDomainEncapsulationType = "VXLAN"
)

// RoutingDomainEncapsulation describes a single encapsulation allocated for a RoutingDomain.
type RoutingDomainEncapsulation struct {
	// type is the encapsulation method.
	// +required
	Type RoutingDomainEncapsulationType `json:"type"`

	// id is the identifier for the encapsulation method. For VXLAN, this is the VNI.
	// +required
	// +kubebuilder:validation:Minimum=1
	ID int32 `json:"id"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Routing Domain",type=string,JSONPath=`.spec.name`
// +kubebuilder:printcolumn:name="Networks",type=integer,JSONPath=`.status.networkCount`
// +kubebuilder:printcolumn:name="Devices",type=integer,JSONPath=`.status.deviceCount.total`
// +kubebuilder:printcolumn:name="Realized",type=integer,JSONPath=`.status.deviceCount.realized`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"

// RoutingDomain is the Schema for the routingdomains API
type RoutingDomain struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of RoutingDomain
	// +required
	Spec RoutingDomainSpec `json:"spec"`

	// status defines the observed state of RoutingDomain
	// +optional
	Status RoutingDomainStatus `json:"status,omitzero"`
}

// GetConditions returns the list of conditions for the RoutingDomain.
func (rd *RoutingDomain) GetConditions() []metav1.Condition {
	return rd.Status.Conditions
}

// SetConditions sets the list of conditions for the RoutingDomain.
func (rd *RoutingDomain) SetConditions(conditions []metav1.Condition) {
	rd.Status.Conditions = conditions
}

// +kubebuilder:object:root=true

// RoutingDomainList contains a list of RoutingDomain
type RoutingDomainList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []RoutingDomain `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &RoutingDomain{}, &RoutingDomainList{})
		return nil
	})
}
