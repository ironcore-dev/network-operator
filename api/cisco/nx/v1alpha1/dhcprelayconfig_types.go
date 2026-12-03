// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	v1alpha1 "github.com/ironcore-dev/network-operator/api/core/v1alpha1"
)

// +kubebuilder:rbac:groups=nx.cisco.networking.metal.ironcore.dev,resources=dhcprelayconfigs,verbs=get;list;watch

// DHCPRelayConfigSpec defines the Cisco NX-OS specific DHCP relay configuration
// for the interface referenced by the owning DHCPRelay.
type DHCPRelayConfigSpec struct {
	// InformationTrusted enables "ip dhcp relay information trusted" on the relay interface,
	// instructing the relay to accept incoming DHCP packets that already contain relay-agent
	// information (Option 82).
	// Disabled by default.
	// +optional
	// +kubebuilder:default=false
	InformationTrusted bool `json:"informationTrusted,omitempty"`

	// SourceInterfaceName is the interface used as the DHCP relay source
	// ("ip dhcp relay source-interface"), typically a loopback (e.g. "Loopback10").
	// The provider normalizes it to the device short name.
	// +optional
	// +kubebuilder:validation:MaxLength=100
	SourceInterfaceName string `json:"sourceInterfaceName,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:path=dhcprelayconfigs
// +kubebuilder:resource:singular=dhcprelayconfig
// +kubebuilder:resource:shortName=dhcprelaycfg;nxdhcprelay

// DHCPRelayConfig is the Schema for the DHCPRelayConfig API
type DHCPRelayConfig struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty,omitzero"`

	// spec defines the desired state of the DHCP relay provider configuration
	// +required
	Spec DHCPRelayConfigSpec `json:"spec"`
}

// +kubebuilder:object:root=true

// DHCPRelayConfigList contains a list of DHCPRelayConfigs
type DHCPRelayConfigList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []DHCPRelayConfig `json:"items"`
}

// init registers the DHCPRelayConfig type with the scheme and sets
// itself as a dependency for the DHCPRelay core type.
func init() {
	v1alpha1.RegisterDHCPRelayDependency(GroupVersion.WithKind("DHCPRelayConfig"))
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(GroupVersion, &DHCPRelayConfig{}, &DHCPRelayConfigList{})
		return nil
	})
}
