// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
)

// SyslogTimestampFormat controls the timestamp granularity in syslog messages.
// +kubebuilder:validation:Enum=Microseconds;Milliseconds;Seconds
type SyslogTimestampFormat string

const (
	SyslogTimestampFormatMicroseconds SyslogTimestampFormat = "Microseconds"
	SyslogTimestampFormatMilliseconds SyslogTimestampFormat = "Milliseconds"
	SyslogTimestampFormatSeconds      SyslogTimestampFormat = "Seconds"
)

// SystemSpec defines the desired state of System
type SystemSpec struct {
	// DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.
	// Immutable.
	// +required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="DeviceRef is immutable"
	DeviceRef v1alpha1.LocalObjectReference `json:"deviceRef"`

	// JumboMtu defines the system-wide jumbo MTU setting.
	// Valid values are from 1501 to 9216.
	// +optional
	// +kubebuilder:validation:Minimum=1501
	// +kubebuilder:validation:Maximum=9216
	// +kubebuilder:validation:ExclusiveMaximum=false
	// +kubebuilder:default=9216
	JumboMTU int16 `json:"jumboMtu"`

	// ReservedVlan specifies the VLAN ID to be reserved for system use.
	// Valid values are from 1 to 4032.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=4032
	// +kubebuilder:validation:ExclusiveMaximum=false
	// +kubebuilder:default=3968
	ReservedVlan int16 `json:"reservedVlan"`

	// VlanLongName enables or disables 128-character VLAN names
	// Disabled by default.
	// +optional
	// +kubebuilder:default=false
	VlanLongName bool `json:"vlanLongName"`

	// RelayServerIDOverrideDisable enables the global command
	// "ip dhcp relay information option server-id-override-disable".
	//
	// Deprecated: use dhcp.relayServerIdOverrideDisable instead. This field is kept
	// only for migration and will be removed in a future release. While both are set,
	// the setting is enabled if either is true.
	// +optional
	// +kubebuilder:default=false
	RelayServerIDOverrideDisable bool `json:"relayServerIdOverrideDisable"`

	// DHCP groups DHCP-related system settings.
	// +optional
	// +kubebuilder:default={relayServerIdOverrideDisable:false}
	DHCP DHCP `json:"dhcp,omitzero"`

	// L2RIB groups L2RIB (Layer-2 Routing Information Base) system settings.
	// Configures duplicate host IP address detection
	// (CLI: "l2rib dup-host-ip-addr-detection").
	// This path only exists when the EVPN feature is enabled on the device;
	// setting it on a device without EVPN is rejected.
	// +optional
	L2RIB *L2RIB `json:"l2rib,omitempty"`

	// Syslog groups syslog-related system settings.
	// +optional
	Syslog *Syslog `json:"syslog,omitempty"`
}

// DHCP groups DHCP-related system settings. They only exist while the dhcp feature is
// enabled; the operator enables it when any setting here is active or explicitly set.
// The relay flags below are only managed when set: an unset flag is left untouched on
// the device, and deleting the System resets only the flags it set to the NX-OS default.
type DHCP struct {
	// RelayServerIDOverrideDisable enables the global command
	// "ip dhcp relay information option server-id-override-disable".
	// It prevents the DHCP relay agent from overriding the Server-ID (Option 54) in
	// relayed requests, which otherwise causes DHCP servers to drop the request.
	// Disabled by default. Enabling it activates the dhcp feature automatically.
	// +optional
	// +kubebuilder:default=false
	RelayServerIDOverrideDisable bool `json:"relayServerIdOverrideDisable"`

	// RelayInformationOption controls the global command
	// "ip dhcp relay information option", which inserts DHCP option 82
	// (relay agent information) into relayed requests. NX-OS default: disabled.
	// If unset, the device setting is not managed.
	// +optional
	RelayInformationOption *bool `json:"relayInformationOption,omitempty"`

	// RelayInformationOptionVpn controls the global command
	// "ip dhcp relay information option vpn", which includes the VRF name in
	// DHCP option 82. NX-OS default: disabled.
	// If unset, the device setting is not managed.
	// +optional
	RelayInformationOptionVpn *bool `json:"relayInformationOptionVpn,omitempty"`

	// RelayIPv4Enabled controls the global IPv4 DHCP relay ("ip dhcp relay").
	// NX-OS default: enabled; false issues "no ip dhcp relay".
	// If unset, the device setting is not managed.
	// +optional
	RelayIPv4Enabled *bool `json:"relayIPv4Enabled,omitempty"`

	// RelayIPv6Enabled controls the global IPv6 DHCP relay ("ipv6 dhcp relay").
	// NX-OS default: enabled; false issues "no ipv6 dhcp relay".
	// If unset, the device setting is not managed.
	// +optional
	RelayIPv6Enabled *bool `json:"relayIPv6Enabled,omitempty"`
}

// L2RIB groups L2RIB duplicate host IP address detection settings,
// realized as "l2rib dup-host-ip-addr-detection" on the device.
type L2RIB struct {
	// Moves is the number of host IP moves allowed within DurationSeconds before
	// the host IP address is flagged as a duplicate (CLI: num-moves).
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=1000
	// +kubebuilder:default=5
	Moves int32 `json:"moves"`

	// DurationSeconds is the detection window in seconds during which moves are
	// counted (CLI: num-moves-interval).
	// +optional
	// +kubebuilder:validation:Minimum=2
	// +kubebuilder:validation:Maximum=36000
	// +kubebuilder:default=180
	DurationSeconds int32 `json:"durationSeconds"`

	// RecoveryTimeoutSeconds is the time in seconds after which a duplicate-marked
	// host IP address is re-evaluated (CLI: retry-timeout). Minimum is 30.
	// +optional
	// +kubebuilder:validation:Minimum=30
	// +kubebuilder:validation:Maximum=36000
	// +kubebuilder:default=30
	RecoveryTimeoutSeconds int32 `json:"recoveryTimeoutSeconds"`

	// RecoveryCount is the number of recovery attempts before the duplicate
	// detection is considered permanent (CLI: retry-count).
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=3000
	// +kubebuilder:default=5
	RecoveryCount int32 `json:"recoveryCount"`
}

// Syslog groups syslog-related system settings.
type Syslog struct {
	// TimestampFormat sets the granularity of timestamps in syslog messages.
	// +required
	// +kubebuilder:default=Seconds
	TimestampFormat SyslogTimestampFormat `json:"timestampFormat"`
}

// SystemStatus defines the observed state of System.
type SystemStatus struct {
	// The conditions are a list of status objects that describe the state of the Banner.
	// +listType=map
	// +listMapKey=type
	// +patchStrategy=merge
	// +patchMergeKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=systems
// +kubebuilder:resource:singular=system
// +kubebuilder:resource:shortName=nxsystem
// +kubebuilder:printcolumn:name="Device",type=string,JSONPath=`.spec.deviceRef.name`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Configured",type=string,JSONPath=`.status.conditions[?(@.type=="Configured")].status`,priority=1
// +kubebuilder:printcolumn:name="Paused",type=string,JSONPath=`.status.conditions[?(@.type=="Paused")].status`,priority=1
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"

// System is the Schema for the systems API
type System struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Specification of the desired state of the resource.
	// More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status
	// +required
	Spec SystemSpec `json:"spec,omitempty"`

	// Status of the resource. This is set and updated automatically.
	// Read-only.
	// More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status
	// +optional
	Status SystemStatus `json:"status,omitempty,omitzero"`
}

// GetConditions implements conditions.Getter.
func (s *System) GetConditions() []metav1.Condition {
	return s.Status.Conditions
}

// SetConditions implements conditions.Setter.
func (s *System) SetConditions(conditions []metav1.Condition) {
	s.Status.Conditions = conditions
}

// +kubebuilder:object:root=true

// SystemList contains a list of System
type SystemList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []System `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(GroupVersion, &System{}, &SystemList{})
		return nil
	})
}
