// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
)

// NetworkSpec defines the desired state of Network
// +kubebuilder:validation:XValidation:rule="!has(self.ipv4) || !has(self.ipv4.dhcpRelay) || has(self.routingDomainRef)",message="ipv4.dhcpRelay requires routingDomainRef"
type NetworkSpec struct {
	// routingDomainRef is a reference to the [RoutingDomain] that this Network is associated with, turning the Network into a Layer 3 network.
	// +optional
	RoutingDomainRef *v1alpha1.LocalObjectReference `json:"routingDomainRef,omitempty"`

	// ipv4 defines the SVI's Anycast Gateway used in conjunction with the RoutingDomain
	// +optional
	IPv4 *IPv4 `json:"ipv4,omitempty"`
}

type IPv4 struct {
	// Address is the IP prefix for the SVI's Anycast Gateway
	// +required
	Address v1alpha1.IPPrefix `json:"address,omitempty"`

	// dhcpRelay configures DHCP relay on the SVI's Anycast Gateway towards the given servers.
	// Requires routingDomainRef to be set on the Network.
	// +optional
	DHCPRelay *DHCPRelay `json:"dhcpRelay,omitempty"`
}

// DHCPRelay defines the DHCP relay configuration of a Network's Anycast Gateway.
type DHCPRelay struct {
	// servers is a list of DHCP server IPv4 addresses to which DHCP messages are relayed.
	// +required
	// +listType=atomic
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:items:Format=ipv4
	Servers []string `json:"servers"`
}

// NetworkStatus defines the observed state of Network.
type NetworkStatus struct {
	// For Kubernetes API conventions, see:
	// https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md#typical-status-properties

	// conditions represent the current state of the Network resource.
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
// +kubebuilder:resource:path=networks
// +kubebuilder:resource:singular=network
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// Network is the Schema for the networks API
type Network struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Specification of the desired state of the resource.
	// More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status
	// +required
	Spec NetworkSpec `json:"spec"`

	// Status of the resource. This is set and updated automatically.
	// Read-only.
	// More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status
	// +optional
	Status NetworkStatus `json:"status,omitzero"`
}

// GetConditions implements conditions.Getter.
func (n *Network) GetConditions() []metav1.Condition {
	return n.Status.Conditions
}

// SetConditions implements conditions.Setter.
func (n *Network) SetConditions(conds []metav1.Condition) {
	n.Status.Conditions = conds
}

// +kubebuilder:object:root=true

// NetworkList contains a list of Network
type NetworkList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Network `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &Network{}, &NetworkList{})
		return nil
	})
}
