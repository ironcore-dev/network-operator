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
	GroupVersion = schema.GroupVersion{Group: "networking.metal.ironcore.dev", Version: "v1alpha1"}

	// SchemeBuilder is used to add go types to the GroupVersionKind scheme.
	SchemeBuilder = runtime.NewSchemeBuilder(func(s *runtime.Scheme) error {
		metav1.AddToGroupVersion(s, GroupVersion)
		return nil
	})

	// AddToScheme adds the types in this group-version to the given scheme.
	AddToScheme = SchemeBuilder.AddToScheme
)

// WatchLabel is a label that can be applied to any Network API object.
//
// Controllers which allow for selective reconciliation may check this label and proceed
// with reconciliation of the object only if this label and a configured value is present.
const WatchLabel = "networking.metal.ironcore.dev/watch-filter"

// PausedAnnotation is an annotation that can be applied to any Network API object
// to prevent a controller from processing it. Controllers working with Network API objects
// must check the existence of this annotation on the reconciled object.
const PausedAnnotation = "networking.metal.ironcore.dev/paused"

// FinalizerName is the identifier used by the controllers to perform cleanup before a resource is deleted.
// It is added when the resource is created and ensures that the controller can handle teardown logic
// (e.g., deleting external dependencies) before Kubernetes finalizes the deletion.
const FinalizerName = "networking.metal.ironcore.dev/finalizer"

// DeviceLabel is a label applied to any Network API object to indicate the device
// it is associated with. This label is used by controllers to filter and manage resources
// based on the device they are intended for.
const DeviceLabel = "networking.metal.ironcore.dev/device-name"

// DeviceRefIndexKey is the field index key for Spec.DeviceRef.Name, registered by
// each resource controller so it can list its resources by device name.
const DeviceRefIndexKey = ".spec.deviceRef.name"

// ControllerOwnerUIDKey is the field index key for the controller owner UID,
// registered by controllers that need to list resources by their controlling owner.
const ControllerOwnerUIDKey = ".metadata.controller.uid"

// OwnerUIDKey is the field index key for every owner reference UID (not only the
// controller owner), registered by controllers that need to list resources by any
// of their owners — e.g. shared CRs co-owned via non-controller owner references.
const OwnerUIDKey = ".metadata.ownerReferences.uid"

// DeviceSerialLabel is a label applied to any Network API object to indicate the serial number
// of the device it is associated with. This label is used by the http provisioning server
// to find the device when a provisioning request is received.
const DeviceSerialLabel = "networking.metal.ironcore.dev/device-serial"

// DeviceKind represents the Kind of Device.
const DeviceKind = "Device"

// AggregateLabel is a label applied to member interfaces to indicate
// the name of the aggregate interface they belong to.
const AggregateLabel = "networking.metal.ironcore.dev/aggregate-name"

// MacSecLabel is a label applied to the interface to indicate
// the name of the MacSec policy associated with the interface.
const MacSecLabel = "networking.metal.ironcore.dev/macsec-name"

// RoutedVLANLabel is a label applied to VLANs to indicate
// the name of the RoutedVLAN interface that provides Layer 3 routing for the VLAN.
const RoutedVLANLabel = "networking.metal.ironcore.dev/routed-vlan-name"

// L2VNILabel is a label applied to VLANs to indicate
// the name of the EVPNInstance that maps the VLAN to a L2VNI in the VXLAN fabric.
const L2VNILabel = "networking.metal.ironcore.dev/evi-name"

// VRFLabel is a label applied to interfaces to indicate
// the name of the VRF they belong to.
const VRFLabel = "networking.metal.ironcore.dev/vrf-name"

// DeviceMaintenanceAnnotation is an annotation that can be applied to Device objects
// to trigger certain disruptive operations, such as reboots or firmware upgrades.
const DeviceMaintenanceAnnotation = "networking.metal.ironcore.dev/maintenance"

// DeviceMaintenanceFirmwareTargetAnnotation specifies the target firmware image for a firmware upgrade.
// It also includes the MD5 checksum of the firmware image if available.
// The value format is {"url": "<url>", "md5": "<md5>"}
const DeviceMaintenanceFirmwareTargetAnnotation = "networking.metal.ironcore.dev/maintenance-target-firmware"

// PhysicalInterfaceNeighborLabel identifies the peer Interface resource on the other end of a physical link.
// The value must be the name of another Interface resource in the same namespace.
// This label is only valid for interfaces of type Physical.
// For peers that are not managed as Interface resources, use PhysicalInterfaceNeighborRawAnnotation instead.
const PhysicalInterfaceNeighborLabel = "networking.metal.ironcore.dev/interface-neighbor"

// PhysicalInterfaceNeighborRawAnnotation stores raw neighbor identification for interfaces
// connected to unmanaged devices (devices without an Interface resource).
// The value format is "(chassisID|sysName)::portID" where:
//   - chassisID: The LLDP Chassis ID (e.g. MAC address)
//   - sysName: The LLDP System Name (optional TLV)
//   - portID: The LLDP port identifier (interface name, alias, or MAC address)
//
// Example: "00:1a:2b:3c:4d:5e::Ethernet1/1" or "spine-switch-01::Ethernet48"
// This annotation is only valid for interfaces of type Physical.
const PhysicalInterfaceNeighborRawAnnotation = "networking.metal.ironcore.dev/interface-neighbor-raw"

// Device maintenance actions that can be requested via the DeviceMaintenanceAnnotation.
const (
	// DeviceMaintenanceReboot requests a device reboot.
	DeviceMaintenanceReboot = "reboot"
	// DeviceMaintenanceFactoryReset requests a factory reset of the device. A factory reset
	// will erase all configuration and return the device to its original state.
	DeviceMaintenanceFactoryReset = "factory-reset"
	// DeviceMaintenanceReprovision triggers a zero touch provisioning process on the device
	// without a full factory reset. The provider initiates the provisioning workflow e.g.,
	// by rebooting into a provisioning image or triggering a provisioning mode.
	DeviceMaintenanceReprovision = "reprovision"
	// DeviceMaintenanceResetPhase resets the device's phase to Pending without performing any
	// device-side operations. This is useful for recovering from terminal states (e.g., Failed)
	// after manual intervention.
	DeviceMaintenanceResetPhase = "reset-phase"
	// DeviceMaintenanceSkipProvisioning is for devices provisioned externally without the operator.
	// Transitions the device from Pending (or Provisioning) directly to Running, but only if
	// spec.provisioning is defined.
	// The annotation is always consumed once the device reaches Running.
	DeviceMaintenanceSkipProvisioning = "skip-provisioning"
	// DeviceMaintenanceFirmwareUpgrade triggers a firmware upgrade on the device. The provider initiates
	// the upgrade workflow, which will apply the new firmware and reboot the device as necessary.
	// The target firmware image is specified by the DeviceMaintenanceFirmwareTargetAnnotation.
	DeviceMaintenanceFirmwareUpgrade = "firmware-upgrade"
)

// Condition types that are used across different objects.
const (
	// ReadyCondition is the top-level status condition that reports if an object is ready.
	// This condition indicates whether the resource is ready to be used and will
	// be calculated by the controller based on child conditions, if present.
	ReadyCondition = "Ready"

	// PausedCondition indicates whether reconciliation is paused for an object.
	// This condition is set to True when the parent Device has spec.paused=true
	// or the object has the networking.metal.ironcore.dev/paused annotation.
	PausedCondition = "Paused"

	// ConfiguredCondition indicates whether the resource has been successfully configured.
	// This condition indicates whether the desired configuration has been applied to the device
	// (i.e., all necessary API calls succeeded).
	ConfiguredCondition = "Configured"

	// OperationalCondition indicates whether the resource is operational.
	// This condition indicates whether the resource is in a state that allows it to function as
	// intended (e.g., a interface is up). It corresponds to the "oper-status" commonly found
	// in the OpenConfig models (or "operSt" on Cisco).
	OperationalCondition = "Operational"

	// ReachableCondition indicates whether the controller can reach the device.
	// This condition is set to True when the controller successfully connects to
	// the device, and False when the connection attempt fails.
	ReachableCondition = "Reachable"

	// RemoteEndpointReadyCondition indicates whether the remote object storage
	// endpoint is reachable and the configured bucket exists.
	RemoteEndpointReadyCondition = "RemoteEndpointReady"
)

// Reasons that are used across different objects.
const (
	// ReadyReason indicates that the resource is ready for use.
	ReadyReason = "Ready"

	// NotReadyReason indicates that the resource is not ready for use.
	NotReadyReason = "NotReady"

	// PausedReason indicates that reconciliation is paused.
	PausedReason = "Paused"

	// NotPausedReason indicates that reconciliation is not paused.
	NotPausedReason = "NotPaused"

	// ReachableReason indicates that the controller can reach the device.
	ReachableReason = "Reachable"

	// UnreachableReason indicates that the controller cannot reach the device.
	UnreachableReason = "Unreachable"

	// ResourceExhaustedReason indicates that the device's worker threads
	// are exhausted and it cannot accept new connections.
	ResourceExhaustedReason = "ResourceExhausted"

	// ReconcilePendingReason indicates that the controller is waiting for resources to be reconciled.
	ReconcilePendingReason = "ReconcilePending"

	// NotImplementedReason indicates that the provider does not implement the required functionality
	// to support the resource.
	NotImplementedReason = "NotImplemented"

	// ProvisioningReason indicates that the resource is being provisioned.
	ProvisioningReason = "Provisioning"

	// ConfiguredReason indicates that the resource has been successfully configured.
	ConfiguredReason = "Configured"

	// OperationalReason indicates that the resource is operational.
	OperationalReason = "Operational"

	// DegradedReason indicates that the resource is in a degraded state.
	DegradedReason = "Degraded"

	// ErrorReason indicates that an error occurred while reconciling the resource.
	ErrorReason = "Error"

	// ProviderNotFoundReason indicates that the provider specified in the resource's device.spec.provider field was not found.
	ProviderNotFoundReason = "ProviderNotFound"

	// WaitingForDependenciesReason indicates that the resource is waiting for its dependencies to be ready.
	WaitingForDependenciesReason = "WaitingForDependencies"

	// IncompatibleProviderConfigRef indicates that the referenced provider configuration is not compatible with the target platform.
	IncompatibleProviderConfigRef = "IncompatibleProviderConfigRef"

	// DuplicateResourceOnDevice indicates that a resource of the same type as the one being created already exists on the target device.
	DuplicateResourceOnDevice = "DuplicateResourceOnDevice"
)

// Reasons that are specific to [ConfigBackup] objects.
const (
	// BackupSuccessfulReason indicates that the latest backup operation completed successfully.
	BackupSuccessfulReason = "BackupSuccessful"

	// ScheduleInvalidReason indicates that the configured cron schedule is invalid.
	ScheduleInvalidReason = "ScheduleInvalid"

	// StorageThresholdExceededReason indicates that a configured storage safety threshold was exceeded.
	StorageThresholdExceededReason = "StorageThresholdExceeded"
)

// Reasons that are specific to [Probe] objects.
const (
	// ProbeSuccessfulReason indicates that the probe assertion passed.
	ProbeSuccessfulReason = "ProbeSuccessful"

	// ProbeFailedReason indicates that the probe assertion did not pass.
	ProbeFailedReason = "ProbeFailed"

	// ProbeErrorReason indicates that the probe could not be executed.
	ProbeErrorReason = "ProbeError"
)

// Reasons that are specific to [Interface] objects.
const (
	// InterfaceNotFoundReason indicates that a referenced interface was not found.
	InterfaceNotFoundReason = "InterfaceNotFound"

	// InvalidInterfaceTypeReason indicates that a referenced interface is not of the expected type.
	InvalidInterfaceTypeReason = "InvalidInterfaceType"

	// CrossDeviceReferenceReason indicates that a referenced interface belongs to a different device.
	CrossDeviceReferenceReason = "CrossDeviceReference"

	// InterfaceNotSwitchportReason indicates that a referenced interface does not have switchport configuration.
	InterfaceNotSwitchportReason = "InterfaceNotSwitchport"

	// MemberInterfaceAlreadyInUseReason indicates that a member interface is already part of another aggregate.
	MemberInterfaceAlreadyInUseReason = "MemberInterfaceAlreadyInUse"

	// VLANNotFoundReason indicates that a referenced VLAN was not found.
	VLANNotFoundReason = "VLANNotFound"

	// VLANAlreadyInUseReason indicates that a VLAN is already in use by another routed VLAN interface.
	VLANAlreadyInUseReason = "VLANAlreadyInUse"

	// VRFNotFoundReason indicates that a referenced VRF was not found.
	VRFNotFoundReason = "VRFNotFound"

	// VRFNotConfiguredReason indicates that a referenced VRF is not configured.
	VRFNotConfiguredReason = "VRFNotConfigured"

	// VRFAlreadyInUseReason indicates that a referenced VRF is already in use by another interface or static route.
	VRFAlreadyInUseReason = "VRFAlreadyInUse"

	// InterfaceNotConfiguredReason indicates that a referenced interface is not configured.
	InterfaceNotConfiguredReason = "InterfaceNotConfigured"

	// ParentInterfaceNotFoundReason indicates that a referenced parent interface for a subinterface was not found.
	ParentInterfaceNotFoundReason = "ParentInterfaceNotFound"

	// ParentInterfaceNotConfiguredReason indicates that the parent interface of a subinterface is not configured.
	ParentInterfaceNotConfiguredReason = "ParentInterfaceNotConfigured"

	// InvalidParentInterfaceTypeReason indicates that a referenced parent interface type is not supported.
	InvalidParentInterfaceTypeReason = "InvalidParentInterfaceType"
)

// Reasons that are specific to [Device] objects.
const (
	// MaintenanceFailedReason indicates that a requested maintenance operation (e.g., reboot or factory reset) failed.
	MaintenanceFailedReason = "MaintenanceFailed"
	// MaintenanceInProgressReason indicates that a long-running maintenance
	// operation (e.g., firmware upgrade) is still in progress and will be retried.
	MaintenanceInProgressReason = "MaintenanceInProgress"
)

// Reasons that are specific to [RoutingPolicy] objects.
const (
	// PrefixSetNotFoundReason indicates that a referenced PrefixSet was not found.
	PrefixSetNotFoundReason = "PrefixSetNotFound"
	// CommunitySetNotFoundReason indicates that a referenced CommunitySet was not found.
	CommunitySetNotFoundReason = "CommunitySetNotFound"
	// InvalidCommunitySetTypeReason indicates that a referenced CommunitySet is of the wrong type (standard vs extended).
	InvalidCommunitySetTypeReason = "InvalidCommunitySetType"
	// SecretNotFoundReason indicates that a referenced Secret was not found.
	SecretNotFoundReason = "SecretNotFound"
	// RemoteEndpointUnreachableReason indicates that the remote object storage endpoint is not reachable.
	RemoteEndpointUnreachableReason = "RemoteEndpointUnreachable"
	// EncryptionFailedReason indicates that encryption of the backup data failed.
	EncryptionFailedReason = "EncryptionFailed"
)

// Reasons that are specific to [BGPPeer] objects.
const (
	// BGPNotFoundReason indicates that no BGP resource was found for the device
	// referenced by the BGPPeer. A BGPPeer cannot function without a BGP process
	// running on the same device.
	BGPNotFoundReason = "BGPNotFound"

	// RoutingPolicyNotFoundReason indicates that a referenced RoutingPolicy was not found.
	RoutingPolicyNotFoundReason = "RoutingPolicyNotFound"
)

// Reasons that are specific to [BorderGateway] objects.
const (
	// BGPPeerNotFoundReason indicates that a referenced BGPPeer was not found.
	BGPPeerNotFoundReason = "BGPPeerNotFound"
)

// Reasons that are specific to [NetworkVirtualizationEdge] objects.
const (
	// NVEAlreadyExistsReason indicates that another NetworkVirtualizationEdge already exists on the same device.
	NVEAlreadyExistsReason = "NetworkVirtualizationEdgeAlreadyExists"
)

// Reasons that are specific to [DHCPRelay] objects.
const (
	// IPAddressingNotFoundReason indicates that a referenced interface has no IPv4 addresses configured.
	IPAddressingNotFoundReason = "IPAddressingNotFound"
)
