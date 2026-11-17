// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/apistatus"
	"github.com/ironcore-dev/network-operator/internal/deviceutil"
)

// Provider is the common interface used to establish and tear down connections to the provider.
type Provider interface {
	Connect(context.Context, *deviceutil.Connection) error
	Disconnect(context.Context, *deviceutil.Connection) error
}

type DeviceProvider interface {
	Provider

	// ListPorts retrieves the list of available ports on the device.
	// This can be used to validate port references in other resources.
	ListPorts(context.Context) ([]DevicePort, error)
	// GetDeviceInfo retrieves basic information about the device,
	// such as manufacturer, model, serial number, and firmware version.
	GetDeviceInfo(context.Context) (*DeviceInfo, error)
	// GetLastRebootTime retrieves the timestamp of the last device reboot.
	GetLastRebootTime(context.Context) (time.Time, error)
}

// MaintenanceProvider is the interface for disruptive device lifecycle operations.
type MaintenanceProvider interface {
	Provider

	// Reboot initiates a reboot of the device.
	Reboot(context.Context, *deviceutil.Connection) error
	// FactoryReset performs a factory reset of the device.
	FactoryReset(context.Context, *deviceutil.Connection) error
	// UpgradeFirmware initiates a firmware upgrade on the device.
	// The provider is responsible for applying the new firmware and rebooting the device as necessary.
	UpgradeFirmware(context.Context, *deviceutil.Connection, TargetFirmware) error
}

// ProvisioningProvider is the interface for the realization of the provisioning-related operations over different providers.
type ProvisioningProvider interface {
	Provider

	// Reprovision prepares the device for reprovisioning by resetting it and reenabling provisioning mechanisms.
	Reprovision(context.Context, *deviceutil.Connection) error
	// HashProvisioningPassword takes a plaintext password and returns the hashed password along with the hash type.
	// This is necessary to securely provision user accounts on devices using a potentially insecure channel.
	HashProvisioningPassword(password string) (hash string, algorithm string, err error)
	// VerifyProvisioned checks if the provisioning process has been completed successfully on the device.
	VerifyProvisioned(context.Context, *deviceutil.Connection, *v1alpha1.Device) bool
}

type DevicePort struct {
	// ID is the unique identifier of the port on the device.
	ID string
	// Type is the type of the port, e.g. "10g".
	Type string
	// SupportedSpeedsGbps is the list of supported speeds for the port in Gbps.
	SupportedSpeedsGbps []int32
	// Trasceiver is the type of transceiver present on the port, e.g. "SFP" or "QSFP", if any.
	Transceiver string
}

// TargetFirmware represents the firmware image to be applied to the device, including its URL and optional checksum.
type TargetFirmware struct {
	// URL is the URL of the firmware image to be applied to the device.
	URL string `json:"url"`
	// MD5 is the MD5 checksum of the firmware image, if available.
	MD5 string `json:"md5,omitempty"`
}

// ErrMaintenanceInProgress is returned by MaintenanceProvider when it fails to fully complete
// a maintenance operation. The controller treats this as a signal to
// requeue and re-invoke rather than a hard failure.
var ErrMaintenanceInProgress = errors.New("provider: maintenance in progress")

type DeviceInfo struct {
	// Hostname is the hostname of the device.
	Hostname string
	// Manufacturer is the manufacturer of the device, e.g. "Cisco".
	Manufacturer string
	// Model is the model of the device, e.g. "N9K-C9332D-GX2B".
	Model string
	// SerialNumber is the serial number of the device.
	SerialNumber string
	// FirmwareVersion is the firmware version running on the device, e.g. "10.4(3)".
	FirmwareVersion string
}

// ConfigBackupProvider performs on-device configuration backup operations.
type ConfigBackupProvider interface {
	Provider

	// RunningConfig returns the current running configuration of the device
	// in its provider-specific encoding.
	RunningConfig(context.Context) ([]byte, error)
	// CreateConfigBackup writes a new configuration backup to the device.
	CreateConfigBackup(context.Context, *ConfigBackupRequest) (*ConfigBackupFile, error)
	// ListConfigBackups lists the backups currently discovered for the ConfigBackup policy.
	ListConfigBackups(context.Context, *ConfigBackupRequest) (*ConfigBackupInventory, error)
	// DeleteConfigBackups removes the provided backups from the device.
	DeleteConfigBackups(context.Context, ...*ConfigBackupFile) error
}

type ConfigBackupRequest struct {
	ConfigBackup   *v1alpha1.ConfigBackup
	ProviderConfig *ProviderConfig
}

type ConfigBackupInventory struct {
	// Backups contains only the backups managed by this ConfigBackup policy.
	Backups []*ConfigBackupFile
	// TotalBytes/UsedBytes/FreeBytes describe the underlying storage usage on the device
	// and may include unrelated files outside Backups. A value of `nil` indicates that the
	// provider does not support reporting storage usage.
	TotalBytes *int64
	UsedBytes  *int64
	FreeBytes  *int64
}

// TotalBackupSizeBytes returns the total size of all backups in the inventory, in bytes.
// If a backup's size is unknown (nil), it is ignored in the total.
// If all backups have unknown sizes, ok will be false.
func (i *ConfigBackupInventory) TotalBackupSizeBytes() (total int64, ok bool) {
	for _, backup := range i.Backups {
		if backup.SizeBytes != nil {
			total += *backup.SizeBytes
			ok = true
		}
	}
	return
}

// FreePercent returns the free storage as a percentage (0-100), or nil
// if the inventory lacks the data to compute it.
func (i *ConfigBackupInventory) FreePercent() *int32 {
	if i.FreeBytes == nil || i.TotalBytes == nil || *i.TotalBytes <= 0 {
		return nil
	}
	v := int32(*i.FreeBytes * 100 / *i.TotalBytes) // #nosec G115
	return &v
}

// ThresholdBreached reports whether the inventory's free storage violates
// the given threshold. Returns false if threshold is nil or the inventory
// lacks the data to evaluate.
func (i *ConfigBackupInventory) ThresholdBreached(threshold *v1alpha1.ConfigBackupStorageThreshold) bool {
	if threshold == nil || i.FreeBytes == nil {
		return false
	}
	if threshold.MinFreeBytes != nil && *i.FreeBytes < *threshold.MinFreeBytes {
		return true
	}
	if threshold.MinFreePercent != nil {
		if free := i.FreePercent(); free != nil && *free < *threshold.MinFreePercent {
			return true
		}
	}
	return false
}

type ConfigBackupFile struct {
	Path      string
	SizeBytes *int64
	CreatedAt time.Time
}

// InterfaceProvider is the interface for the realization of the Interface objects over different providers.
type InterfaceProvider interface {
	Provider

	// EnsureInterface call is responsible for Interface realization on the provider.
	EnsureInterface(context.Context, *EnsureInterfaceRequest) error
	// DeleteInterface call is responsible for Interface deletion on the provider.
	DeleteInterface(context.Context, *DeleteInterfaceRequest) error
	// GetInterfaceStatus call is responsible for retrieving the current status of the Interface from the provider.
	GetInterfaceStatus(context.Context, *InterfaceRequest) (InterfaceStatus, error)
	// InterfaceNameEqual reports whether two interface names refer to the same interface on the provider.
	InterfaceNameEqual(context.Context, string, string) (bool, error)
	// LoopbackInterfaceName returns the vendor-specific interface name for a loopback with the given numeric ID.
	LoopbackInterfaceName(id int) (string, error)
}

type EnsureInterfaceRequest struct {
	Interface      *v1alpha1.Interface
	ProviderConfig *ProviderConfig
	IPv4           IPv4
	IPv6           IPv6

	// Members is the list of member interfaces for aggregated interfaces.
	// This field is only applicable if the interface type is Aggregate.
	Members []*v1alpha1.Interface
	// MultiChassisID is the multi-chassis identifier for multi-chassis link aggregation.
	MultiChassisID *int16
	// AggregateParent is the parent Aggregate interface when this interface is
	// a member of an aggregated interface.
	// This field is only applicable if the interface type is Physical.
	AggregateParent *v1alpha1.Interface
	// VLAN is the referenced VLAN for routed VLAN interfaces (SVI).
	// This field is only applicable if the interface type is RoutedVLAN.
	VLAN *v1alpha1.VLAN
	// VRF is the VRF to which the interface belongs.
	// If unset, the interface is part of the default VRF.
	// Only applicable for layer3 interfaces.
	VRF *v1alpha1.VRF
}

type InterfaceRequest struct {
	Interface      *v1alpha1.Interface
	ProviderConfig *ProviderConfig
}

type DeleteInterfaceRequest struct {
	Interface *v1alpha1.Interface
}

type IPv4 interface {
	isIPv4()
}

type IPv4AddressList []netip.Prefix

func (a IPv4AddressList) isIPv4() {}

type IPv4Unnumbered struct {
	SourceInterface string
}

func (IPv4Unnumbered) isIPv4() {}

type IPv6 interface {
	isIPv6()
}

type IPv6AddressList []netip.Prefix

func (IPv6AddressList) isIPv6() {}

// IPv6LinkLocalOnly configures the interface to use only its automatically
// generated IPv6 link-local address, without a global address.
type IPv6LinkLocalOnly struct{}

func (IPv6LinkLocalOnly) isIPv6() {}

type InterfaceStatus struct {
	// OperStatus indicates whether the interface is operationally up (true) or down (false).
	OperStatus bool
	// OperMessage provides additional information about the operational status of the interface.
	// Leave empty if the provider does not return any additional information.
	OperMessage string
	// LLDPAdjacencies provides information about the directly connected neighbors on this interface, if available.
	LLDPAdjacencies []LLDPAdjacency
}

// LLDPAdjacency represents information about a directly connected neighbor on an interface, as discovered through LLDP.
type LLDPAdjacency struct {
	SysName         string
	SysDescription  string
	ChassisID       string
	ChassisIDType   uint8
	PortID          string
	PortIDType      uint8
	PortDescription string
	TTL             time.Duration
}

// BannerProvider is the interface for the realization of the Banner objects over different providers.
type BannerProvider interface {
	Provider

	// EnsureBanner call is responsible for Banner realization on the provider.
	EnsureBanner(context.Context, *EnsureBannerRequest) error
	// DeleteBanner call is responsible for Banner deletion on the provider.
	DeleteBanner(context.Context, *DeleteBannerRequest) error
}

type EnsureBannerRequest struct {
	Message        string
	Type           v1alpha1.BannerType
	ProviderConfig *ProviderConfig
}

type DeleteBannerRequest struct {
	Type v1alpha1.BannerType
}

// UserProvider is the interface for the realization of the User objects over different providers.
type UserProvider interface {
	Provider

	// EnsureUser call is responsible for User realization on the provider.
	EnsureUser(context.Context, *EnsureUserRequest) error
	// DeleteUser call is responsible for User deletion on the provider.
	DeleteUser(context.Context, *DeleteUserRequest) error
}

type EnsureUserRequest struct {
	Username       string
	Password       string `json:"-"`
	SSHKey         string
	Roles          []string
	ProviderConfig *ProviderConfig
}

type DeleteUserRequest struct {
	Username string
}

// DNSProvider is the interface for the realization of the DNS objects over different providers.
type DNSProvider interface {
	Provider

	// EnsureDNS call is responsible for DNS realization on the provider.
	EnsureDNS(context.Context, *EnsureDNSRequest) error
	// DeleteDNS call is responsible for DNS deletion on the provider.
	DeleteDNS(context.Context) error
}

type EnsureDNSRequest struct {
	DNS            *v1alpha1.DNS
	ProviderConfig *ProviderConfig
}

// NTPProvider is the interface for the realization of the NTP objects over different providers.
type NTPProvider interface {
	Provider

	// EnsureNTP call is responsible for NTP realization on the provider.
	EnsureNTP(context.Context, *EnsureNTPRequest) error
	// DeleteNTP call is responsible for NTP deletion on the provider.
	DeleteNTP(context.Context) error
}

type EnsureNTPRequest struct {
	NTP            *v1alpha1.NTP
	ProviderConfig *ProviderConfig
}

// ACLProvider is the interface for the realization of the AccessControlList objects over different providers.
type ACLProvider interface {
	Provider

	// EnsureACL call is responsible for AccessControlList realization on the provider.
	EnsureACL(context.Context, *ACLRequest) error
	// DeleteACL call is responsible for AccessControlList deletion on the provider.
	DeleteACL(context.Context, *DeleteACLRequest) error
}

type ACLRequest struct {
	ACL            *v1alpha1.AccessControlList
	ProviderConfig *ProviderConfig
}

type DeleteACLRequest struct {
	ACL *v1alpha1.AccessControlList
}

// CertificateProvider is the interface for the realization of the Certificate objects over different providers.
type CertificateProvider interface {
	Provider

	// EnsureCertificate call is responsible for Certificate realization on the provider.
	EnsureCertificate(context.Context, *EnsureCertificateRequest) error
	// DeleteCertificate call is responsible for Certificate deletion on the provider.
	DeleteCertificate(context.Context, *DeleteCertificateRequest) error
}

type EnsureCertificateRequest struct {
	ID             string
	Certificate    *tls.Certificate
	ProviderConfig *ProviderConfig
}

type DeleteCertificateRequest struct {
	ID string
}

// SNMPProvider is the interface for the realization of the SNMP objects over different providers.
type SNMPProvider interface {
	Provider

	// EnsureSNMP call is responsible for SNMP realization on the provider.
	EnsureSNMP(context.Context, *EnsureSNMPRequest) error
	// DeleteSNMP call is responsible for SNMP deletion on the provider.
	DeleteSNMP(context.Context) error
}

type EnsureSNMPRequest struct {
	SNMP           *v1alpha1.SNMP
	ProviderConfig *ProviderConfig
}

// SyslogProvider is the interface for the realization of the Syslog objects over different providers.
type SyslogProvider interface {
	Provider

	// EnsureSyslog call is responsible for Syslog realization on the provider.
	EnsureSyslog(context.Context, *EnsureSyslogRequest) error
	// DeleteSyslog call is responsible for Syslog deletion on the provider.
	DeleteSyslog(context.Context) error
}

type EnsureSyslogRequest struct {
	Syslog         *v1alpha1.Syslog
	ProviderConfig *ProviderConfig
}

// ManagementAccessProvider is the interface for the realization of the ManagementAccess objects over different providers.
type ManagementAccessProvider interface {
	Provider

	// EnsureManagementAccess call is responsible for ManagementAccess realization on the provider.
	EnsureManagementAccess(context.Context, *EnsureManagementAccessRequest) error
	// DeleteManagementAccess call is responsible for ManagementAccess deletion on the provider.
	DeleteManagementAccess(context.Context, *DeleteManagementAccessRequest) error
}

type EnsureManagementAccessRequest struct {
	ManagementAccess *v1alpha1.ManagementAccess
	ProviderConfig   *ProviderConfig
}

type DeleteManagementAccessRequest struct {
	ManagementAccess *v1alpha1.ManagementAccess
}

// ISISProvider is the interface for the realization of the ISIS objects over different providers.
type ISISProvider interface {
	Provider

	// EnsureISIS call is responsible for ISIS realization on the provider.
	EnsureISIS(context.Context, *EnsureISISRequest) error
	// DeleteISIS call is responsible for ISIS deletion on the provider.
	DeleteISIS(context.Context, *DeleteISISRequest) error
}

type EnsureISISRequest struct {
	ISIS           *v1alpha1.ISIS
	Interfaces     []*v1alpha1.Interface
	ProviderConfig *ProviderConfig
}

type DeleteISISRequest struct {
	ISIS *v1alpha1.ISIS
}

// VRFProvider is the interface for the realization of the VRF objects over different providers.
type VRFProvider interface {
	Provider

	// EnsureVRF call is responsible for VRF realization on the provider.
	EnsureVRF(context.Context, *VRFRequest) error
	// DeleteVRF call is responsible for VRF deletion on the provider.
	DeleteVRF(context.Context, *DeleteVRFRequest) error
}

// VRFRequest is the request for handling a VRF on the provider.
type VRFRequest struct {
	VRF            *v1alpha1.VRF
	ProviderConfig *ProviderConfig
}

type DeleteVRFRequest struct {
	VRF *v1alpha1.VRF
}

// PIMProvider is the interface for the realization of the PIM objects over different providers.
type PIMProvider interface {
	Provider

	// EnsurePIM call is responsible for PIM realization on the provider.
	EnsurePIM(context.Context, *EnsurePIMRequest) error
	// DeletePIM call is responsible for PIM deletion on the provider.
	DeletePIM(context.Context) error
}

type EnsurePIMRequest struct {
	PIM            *v1alpha1.PIM
	Interfaces     []PIMInterface
	ProviderConfig *ProviderConfig
}

type PIMInterface struct {
	Interface *v1alpha1.Interface
	Mode      v1alpha1.PIMInterfaceMode
}

// BGPProvider is the interface for the realization of the BGP objects over different providers.
type BGPProvider interface {
	Provider

	// EnsureBGP call is responsible for BGP realization on the provider.
	EnsureBGP(context.Context, *EnsureBGPRequest) error
	// DeleteBGP call is responsible for BGP deletion on the provider.
	DeleteBGP(context.Context, *DeleteBGPRequest) error
}

type EnsureBGPRequest struct {
	BGP            *v1alpha1.BGP
	ProviderConfig *ProviderConfig
	// VRF is the resolved VRF referenced by BGP.Spec.VrfRef.
	// When nil, the provider shall use the default VRF.
	VRF *v1alpha1.VRF
	// RedistributeDirectRoutePolicies maps each address family to the resolved
	// RoutingPolicy to apply when redistributing directly connected routes.
	// Absent key means no redistribution is configured for that family.
	RedistributeDirectRoutePolicies map[v1alpha1.BGPAddressFamilyType]*v1alpha1.RoutingPolicy
	// RedistributeStaticRoutePolicies maps each address family to the resolved
	// RoutingPolicy to apply when redistributing static routes.
	// Absent key means no redistribution is configured for that family.
	RedistributeStaticRoutePolicies map[v1alpha1.BGPAddressFamilyType]*v1alpha1.RoutingPolicy

	// AggregateAttributeMaps holds the attribute-map RoutingPolicy for each aggregate
	// address, keyed by address family and then by aggregate prefix. An absent prefix
	// key means the aggregate has no attribute-map configured.
	AggregateAttributeMaps map[v1alpha1.BGPAddressFamilyType]map[string]*v1alpha1.RoutingPolicy
}

type DeleteBGPRequest struct {
	BGP *v1alpha1.BGP
	// VRF is the resolved VRF referenced by BGP.Spec.VrfRef.
	// When nil, the provider shall use the default VRF.
	VRF *v1alpha1.VRF
}

// BGPPeerProvider is the interface for the realization of the BGPPeer objects over different providers.
type BGPPeerProvider interface {
	Provider

	// EnsureBGPPeer call is responsible for BGPPeer realization on the provider.
	EnsureBGPPeer(context.Context, *EnsureBGPPeerRequest) error
	// DeleteBGPPeer call is responsible for BGPPeer deletion on the provider.
	DeleteBGPPeer(context.Context, *DeleteBGPPeerRequest) error
	// GetPeerStatus call is responsible for retrieving the current status of the BGPPeer from the provider.
	GetPeerStatus(context.Context, *BGPPeerStatusRequest) (BGPPeerStatus, error)
}

type EnsureBGPPeerRequest struct {
	BGPPeer         *v1alpha1.BGPPeer
	ProviderConfig  *ProviderConfig
	SourceInterface string
	// PeerInterface is the device-level name of the interface an unnumbered
	// (interface-based) peer is reachable over. Empty for peers with an address.
	PeerInterface string
	// BGP is the resolved BGP instance referenced by BGPPeer.Spec.BgpRef.
	BGP *v1alpha1.BGP
	// VRF is the resolved VRF referenced by BGP.Spec.VrfRef.
	// When nil, the provider shall use the default VRF.
	VRF *v1alpha1.VRF
	// InboundRoutingPolicies maps each address family to the device-level name of the inbound routing policy to apply.
	// Absent key means no policy is configured.
	InboundRoutingPolicies map[v1alpha1.BGPAddressFamilyType]string
	// OutboundRoutingPolicies maps each address family to the device-level name of the outbound routing policy to apply.
	// Absent key means no policy is configured.
	OutboundRoutingPolicies map[v1alpha1.BGPAddressFamilyType]string
}

type DeleteBGPPeerRequest struct {
	BGPPeer *v1alpha1.BGPPeer
	// PeerInterface is the device-level name of the interface an unnumbered
	// (interface-based) peer is reachable over. Empty for peers with an address.
	PeerInterface string
	// BGP is the resolved BGP instance referenced by BGPPeer.Spec.BgpRef.
	BGP *v1alpha1.BGP
	// VRF is the resolved VRF referenced by BGP.Spec.VrfRef.
	// When nil, the provider shall use the default VRF.
	VRF *v1alpha1.VRF
}

type BGPPeerStatusRequest struct {
	BGPPeer        *v1alpha1.BGPPeer
	ProviderConfig *ProviderConfig
	// PeerInterface is the device-level name of the interface an unnumbered
	// (interface-based) peer is reachable over. Empty for peers with an address.
	PeerInterface string
	// VRF is the resolved VRF referenced by the BGP instance of this peer.
	// When nil, the provider shall use the default VRF.
	VRF *v1alpha1.VRF
}

type BGPPeerStatus struct {
	SessionState        v1alpha1.BGPPeerSessionState
	LastEstablishedTime time.Time
	AddressFamilies     map[v1alpha1.BGPAddressFamilyType]*PrefixStats
}

type PrefixStats struct {
	Accepted   uint32
	Advertised uint32
}

// OSPFProvider is the interface for the realization of the OSPF objects over different providers.
type OSPFProvider interface {
	Provider

	// EnsureOSPF call is responsible for OSPF realization on the provider.
	EnsureOSPF(context.Context, *EnsureOSPFRequest) error
	// DeleteOSPF call is responsible for OSPF deletion on the provider.
	DeleteOSPF(context.Context, *DeleteOSPFRequest) error
	// GetOSPFStatus call is responsible for retrieving the current status of the OSPF from the provider.
	GetOSPFStatus(context.Context, *OSPFStatusRequest) (OSPFStatus, error)
}

type EnsureOSPFRequest struct {
	OSPF           *v1alpha1.OSPF
	ProviderConfig *ProviderConfig
	Interfaces     []OSPFInterface
}

type OSPFInterface struct {
	Interface *v1alpha1.Interface
	Area      string
	Passive   *bool
}

type DeleteOSPFRequest struct {
	OSPF *v1alpha1.OSPF
}

type OSPFStatusRequest struct {
	OSPF           *v1alpha1.OSPF
	ProviderConfig *ProviderConfig
	Interfaces     []OSPFInterface
}

type OSPFStatus struct {
	// OperStatus indicates whether the ospf instance is operationally up (true) or down (false).
	OperStatus bool
	// Neighbors is a list of OSPF neighbors and their adjacency states.
	Neighbors []OSPFNeighbor
}

type OSPFNeighbor struct {
	RouterID            string
	Address             string
	Interface           *v1alpha1.Interface
	Priority            uint8
	LastEstablishedTime time.Time
	AdjacencyState      v1alpha1.OSPFNeighborState
}

// VLANProvider is the interface for the realization of the VLAN objects over different providers.
type VLANProvider interface {
	Provider

	// EnsureVLAN call is responsible for VLAN realization on the provider.
	EnsureVLAN(context.Context, *VLANRequest) error
	// DeleteVLAN call is responsible for VLAN deletion on the provider.
	DeleteVLAN(context.Context, *DeleteVLANRequest) error
	// GetVLANStatus call is responsible for retrieving the current status of the VLAN from the provider.
	GetVLANStatus(context.Context, *VLANRequest) (VLANStatus, error)
}

type VLANStatus struct {
	// OperStatus indicates whether the interface is operationally up (true) or down (false).
	OperStatus bool
}

type VLANRequest struct {
	VLAN           *v1alpha1.VLAN
	ProviderConfig *ProviderConfig
}

type DeleteVLANRequest struct {
	VLAN *v1alpha1.VLAN
}

// EVPNInstanceProvider is the interface for the realization of the EVPNInstance objects over different providers.
type EVPNInstanceProvider interface {
	Provider

	// EnsureEVPNInstance call is responsible for EVPNInstance realization on the provider.
	EnsureEVPNInstance(context.Context, *EVPNInstanceRequest) error
	// DeleteEVPNInstance call is responsible for EVPNInstance deletion on the provider.
	DeleteEVPNInstance(context.Context, *DeleteEVPNInstanceRequest) error
}

type EVPNInstanceRequest struct {
	EVPNInstance   *v1alpha1.EVPNInstance
	ProviderConfig *ProviderConfig
	VLAN           *v1alpha1.VLAN
	VRF            *v1alpha1.VRF
}

type DeleteEVPNInstanceRequest struct {
	EVPNInstance *v1alpha1.EVPNInstance
	VRF          *v1alpha1.VRF
}

// PrefixSetProvider is the interface for the realization of the PrefixSet objects over different providers.
type PrefixSetProvider interface {
	Provider

	// EnsurePrefixSet call is responsible for PrefixSet realization on the provider.
	EnsurePrefixSet(context.Context, *PrefixSetRequest) error
	// DeletePrefixSet call is responsible for PrefixSet deletion on the provider.
	DeletePrefixSet(context.Context, *DeletePrefixSetRequest) error
}

type PrefixSetRequest struct {
	PrefixSet      *v1alpha1.PrefixSet
	ProviderConfig *ProviderConfig
}

type DeletePrefixSetRequest struct {
	PrefixSet *v1alpha1.PrefixSet
}

// CommunitySetProvider is the interface for the realization of CommunitySet objects over different providers.
type CommunitySetProvider interface {
	Provider

	EnsureCommunitySet(context.Context, *CommunitySetRequest) error
	DeleteCommunitySet(context.Context, *CommunitySetDeleteRequest) error
}

type CommunitySetRequest struct {
	CommunitySet   *v1alpha1.CommunitySet
	ProviderConfig *ProviderConfig
}

type CommunitySetDeleteRequest struct {
	CommunitySet *v1alpha1.CommunitySet
}

// RoutingPolicyProvider is the interface for the realization of the RoutingPolicy objects over different providers.
type RoutingPolicyProvider interface {
	Provider

	// EnsureRoutingPolicy call is responsible for RoutingPolicy realization on the provider.
	EnsureRoutingPolicy(context.Context, *EnsureRoutingPolicyRequest) error
	// DeleteRoutingPolicy call is responsible for RoutingPolicy deletion on the provider.
	DeleteRoutingPolicy(context.Context, *DeleteRoutingPolicyRequest) error
}

type EnsureRoutingPolicyRequest struct {
	Name           string
	Statements     []PolicyStatement
	ProviderConfig *ProviderConfig
}

type PolicyStatement struct {
	Sequence   int32
	Conditions []PolicyCondition
	Actions    PolicyActions
}

// PolicyActions are the actions of a statement with all references resolved.
type PolicyActions struct {
	RouteDisposition v1alpha1.RouteDisposition
	BgpActions       *BgpActions
}

// BgpActions are the BGP-specific actions of a statement. Unset actions are nil.
type BgpActions struct {
	SetCommunity    *SetCommunityAction
	SetExtCommunity *SetCommunityAction
	SetASPath       *v1alpha1.SetASPathAction
	SetNextHop      *v1alpha1.SetNextHopAction
}

// SetCommunityAction sets either the members of CommunitySet or the deprecated inline Communities.
type SetCommunityAction struct {
	CommunitySet *v1alpha1.CommunitySet
	Communities  []string
	Operation    v1alpha1.CommunityOperation
}

// Values returns the community values for providers that configure them as literal values: the members of the
// CommunitySet ordered by sequence, or the inline communities when no CommunitySet is referenced. A member holding
// a regular expression is an invalid argument, as only literal values can be set on a route; field names the
// referencing API field for the error.
func (a *SetCommunityAction) Values(field string) ([]string, error) {
	cs := a.CommunitySet
	if cs == nil {
		return a.Communities, nil
	}
	members := slices.SortedFunc(slices.Values(cs.Spec.Members), func(a, b v1alpha1.CommunityMember) int {
		return cmp.Compare(a.Sequence, b.Sequence)
	})
	values := make([]string, 0, len(members))
	for _, m := range members {
		// '.' is not treated as a metacharacter: literal extended communities may contain IPv4 addresses.
		if strings.ContainsAny(m.Regex, `^$*+?()[]{}|\_ `) {
			return nil, apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
				Field:       field,
				Description: fmt.Sprintf("member %q of CommunitySet %q is a regular expression; only literal community values can be set", m.Regex, cs.Name),
			})
		}
		values = append(values, m.Regex)
	}
	return values, nil
}

type PolicyCondition interface{ isPolicyCondition() }

type MatchPrefixSetCondition struct {
	PrefixSet *v1alpha1.PrefixSet
}

func (MatchPrefixSetCondition) isPolicyCondition() {}

type MatchCommunitySetCondition struct {
	CommunitySet *v1alpha1.CommunitySet
	// MatchAll is true when matchSetOptions is All (criteria "exact"); false for Any.
	MatchAll bool
}

func (MatchCommunitySetCondition) isPolicyCondition() {}

type DeleteRoutingPolicyRequest struct {
	Name string
}

// MacSecProvider is the interface for the realization of the MacSec objects over different providers.
type MacSecProvider interface {
	Provider

	// EnsureMacSec call is responsible for MacSec realization on the provider.
	EnsureMacSec(context.Context, *EnsureMacSecRequest) error
	// DeleteMacSec call is responsible for MacSec deletion on the provider.
	DeleteMacSec(context.Context, *DeleteMacSecRequest) error
	// GetMacSecStatus call is responsible for retrieving the current status of the MacSec from the provider.
	GetMacSecStatus(context.Context, *EnsureMacSecRequest) (MacSecStatus, error)
}

type EnsureMacSecRequest struct {
	MacSec  *v1alpha1.MacSec
	Secrets []corev1.Secret
	// SourceInterface is the interface on which MacSec is configured.
	SourceInterface *v1alpha1.Interface
}

type DeleteMacSecRequest struct {
	MacSec *v1alpha1.MacSec
	// SourceInterface is the interface on which MacSec is configured.
	SourceInterface *v1alpha1.Interface
}

type MacSecStatus struct {
	// OverallStatus indicates whether all keys are valid
	OperStatus bool
	// KeyValidities provides the validity status for each individual key configured on the device.
	KeyValidities []KeyValidity
}

type KeyValidity struct {
	KeyName string
	Valid   bool
}

type NVEProvider interface {
	Provider

	// EnsureVRF call is responsible for VRF realization on the provider.
	EnsureNVE(context.Context, *NVERequest) error
	// DeleteVRF call is responsible for VRF deletion on the provider.
	DeleteNVE(context.Context) error
	// GetInterfaceStatus call is responsible for retrieving the current status of the Interface from the provider.
	GetNVEStatus(context.Context, *NVERequest) (NVEStatus, error)
}

// AAAProvider is the interface for the realization of the AAA objects over different providers.
type AAAProvider interface {
	Provider

	// EnsureAAA call is responsible for AAA realization on the provider.
	EnsureAAA(context.Context, *EnsureAAARequest) error
	// DeleteAAA call is responsible for AAA deletion on the provider.
	DeleteAAA(context.Context, *DeleteAAARequest) error
}

type EnsureAAARequest struct {
	AAA            *v1alpha1.AAA
	ProviderConfig *ProviderConfig
	// TACACSServerKeys contains the plain text keys for each TACACS+ server,
	// keyed by server address.
	TACACSServerKeys map[string]string
	// RADIUSServerKeys contains the plain text shared secrets for each RADIUS server,
	// keyed by server address.
	RADIUSServerKeys map[string]string
}

type DeleteAAARequest struct {
	AAA *v1alpha1.AAA
}

type NVERequest struct {
	NVE                    *v1alpha1.NetworkVirtualizationEdge
	SourceInterface        *v1alpha1.Interface
	AnycastSourceInterface *v1alpha1.Interface
	ProviderConfig         *ProviderConfig
}

type NVEStatus struct {
	// OperStatus indicates whether the NVE is operationally up (true) or down (false).
	OperStatus bool
	// OperStatusSourceInterface indicates if the primary source interface is operationally up (true) or down (false).
	OperStatusSourceInterface bool
	// OperStatusAnycastSourceInterface indicates if the primary and anycast interfaces are operationally up (true) or down (false).
	OperStatusAnycastSourceInterface bool
	// SourceInterfaceName is the name of the interface configured as source interface in the remote device.
	SourceInterfaceName string
	// AnycastSourceInterfaceName is the name of the interface configured as anycast source interface in the remote device.
	AnycastSourceInterfaceName string
	// HostReachabilityType is the type of host reachability configured on the remote device.
	HostReachabilityType string
}

// LLDPProvider is an interface to configure LLDP on a device.
type LLDPProvider interface {
	Provider

	// EnsureLLDP realizes LLDP configuration.
	EnsureLLDP(context.Context, *LLDPRequest) error
	// DeleteLLDP deletes the LLDP configuration.
	DeleteLLDP(context.Context) error
	// GetLLDPStatus call retrieves the current status of the LLDP configuration.
	GetLLDPStatus(context.Context, *LLDPRequest) (LLDPStatus, error)
}

type LLDPRequest struct {
	LLDP           *v1alpha1.LLDP
	ProviderConfig *ProviderConfig
	// Interfaces are the Interface resources referenced by LLDP.Spec.InterfaceRefs.
	Interfaces []*v1alpha1.Interface
}

// LLDPStatus represents the operational status of LLDP on the device.
// It does not include neighbor information; this is handled in a different resource.
type LLDPStatus struct {
	// OperStatus indicates whether LLDP is operationally up (true) or down (false).
	OperStatus bool
}

type DHCPRelayProvider interface {
	Provider

	// EnsureDHCPRelay realizes DHCP Relay configuration.
	EnsureDHCPRelay(context.Context, *DHCPRelayRequest) error
	// DeleteDHCPRelay deletes the DHCP Relay configuration.
	DeleteDHCPRelay(context.Context, *DeleteDHCPRelayRequest) error
}

type DHCPRelayRequest struct {
	DHCPRelay      *v1alpha1.DHCPRelay
	ProviderConfig *ProviderConfig
	Interface      *v1alpha1.Interface
	VRF            *v1alpha1.VRF
	Interfaces     []v1alpha1.Interface // deprecated
}

type DeleteDHCPRelayRequest struct {
	DHCPRelay *v1alpha1.DHCPRelay
	Interface *v1alpha1.Interface
}

type EthernetSegmentProvider interface {
	Provider

	// EnsureEthernetSegment is responsible for EthernetSegment realization on the provider.
	EnsureEthernetSegment(context.Context, *EnsureEthernetSegmentRequest) error
	// DeleteEthernetSegment is responsible for EthernetSegment deletion on the provider.
	DeleteEthernetSegment(context.Context, *DeleteEthernetSegmentRequest) error
	// GetEthernetSegmentStatus reads back the realized ESI from the device.
	GetEthernetSegmentStatus(context.Context, *EthernetSegmentStatusRequest) (EthernetSegmentStatus, error)
}

type EnsureEthernetSegmentRequest struct {
	EthernetSegment *v1alpha1.EthernetSegment
	Interface       *v1alpha1.Interface
	ProviderConfig  *ProviderConfig
}

type DeleteEthernetSegmentRequest struct {
	EthernetSegment *v1alpha1.EthernetSegment
	Interface       *v1alpha1.Interface
}

type EthernetSegmentStatusRequest struct {
	EthernetSegment *v1alpha1.EthernetSegment
	Interface       *v1alpha1.Interface
	ProviderConfig  *ProviderConfig
}

type EthernetSegmentStatus struct {
	// ESI is the realized 10-byte ESI in colon-separated hex, read from device operational state.
	// For auto-derived ESI types this is the value generated by the device.
	ESI string
	// OperStatus indicates whether the Ethernet Segment is operationally up (true) or down (false).
	OperStatus bool
}

// ProbeProvider executes probe assertions against a device.
type ProbeProvider interface {
	Provider

	// Ping sends ICMP echo requests from the device to a target address and returns the statistics.
	Ping(context.Context, *PingRequest) (*PingStats, error)
	// GetMACTable retrieves MAC table entries from the device, optionally filtered by VLAN and VRF.
	GetMACTable(context.Context, *MACTableRequest) ([]MACTableEntry, error)
	// GetRouteTable retrieves routing table entries for a VRF from the device.
	GetRouteTable(context.Context, *RouteTableRequest) ([]RouteEntry, error)
	// GetVTEPPeers retrieves the NVE/VXLAN peer list from the device.
	GetVTEPPeers(context.Context, *VTEPPeersRequest) ([]VTEPPeer, error)
}

// PingRequest contains the inputs for executing a ping probe.
type PingRequest struct {
	// Address is the target IP to ping.
	Address string
	// SourceInterface is the resolved source interface name on the device. May be empty.
	SourceInterface string
	// VRF is the resolved VRF name on the device. May be empty for the default VRF.
	VRF string
	// Count is the number of ICMP echo requests to send.
	Count int32
	// PacketSize is the ICMP payload size in bytes. Zero means use device default.
	PacketSize int32
	// Timeout is the maximum time to wait for a reply per echo request. Zero means use device default.
	Timeout time.Duration

	ProviderConfig *ProviderConfig
}

// PingStats contains the statistics returned by a Ping probe execution.
type PingStats struct {
	Sent     int32
	Received int32
	MinTime  time.Duration
	AvgTime  time.Duration
	MaxTime  time.Duration
}

// MACTableRequest contains the inputs for retrieving MAC table entries.
type MACTableRequest struct {
	// VLAN constrains the lookup to a specific VLAN ID. Zero means no VLAN filter-w>=
	VLAN int16

	ProviderConfig *ProviderConfig
}

// MACTableEntry represents a single entry in the device's MAC address table.
type MACTableEntry struct {
	// MACAddress is the MAC address (e.g., "00:1a:2b:3c:4d:5e").
	MACAddress string
}

// RouteTableRequest contains the inputs for retrieving routing table entries.
type RouteTableRequest struct {
	// VRF is the resolved VRF name on the device. May be empty for the default VRF.
	VRF string

	ProviderConfig *ProviderConfig
}

// RouteEntry represents a single entry in the device's routing table.
type RouteEntry struct {
	// Prefix is the IP prefix (e.g., "10.100.0.0/16").
	Prefix string
}

// VTEPPeersRequest contains the inputs for retrieving VTEP peer information.
type VTEPPeersRequest struct {
	ProviderConfig *ProviderConfig
}

// VTEPPeer represents a single NVE/VXLAN peer entry from the device.
type VTEPPeer struct {
	// PeerIP is the remote VTEP IP address.
	PeerIP string
	// OperStatus indicates whether the peer is operationally up (true) or down (false).
	OperStatus bool
}

// StaticRouteProvider is the interface for the realization of the StaticRoute objects over different providers.
type StaticRouteProvider interface {
	Provider

	// EnsureStaticRoute call is responsible for StaticRoute realization on the provider.
	EnsureStaticRoute(context.Context, *EnsureStaticRouteRequest) error
	// DeleteStaticRoute call is responsible for StaticRoute deletion on the provider.
	DeleteStaticRoute(context.Context, *DeleteStaticRouteRequest) error
}

type EnsureStaticRouteRequest struct {
	StaticRoute    *v1alpha1.StaticRoute
	ProviderConfig *ProviderConfig
	VRF            *v1alpha1.VRF
	InterfaceMap   map[string]*v1alpha1.Interface
}

type DeleteStaticRouteRequest struct {
	StaticRoute *v1alpha1.StaticRoute
	VRF         *v1alpha1.VRF
}

var mu sync.RWMutex

// ProviderFunc returns a new [Provider] instance.
type ProviderFunc func() Provider //nolint:revive // stutter is intentional; ProviderFunc is the established name used across all controllers

// providers holds all registered providers.
// It should be accessed in a thread-safe manner and kept private to this package.
var providers = make(map[string]ProviderFunc)

// Register registers a new provider with the given name.
// If a provider with the same name already exists, it panics.
func Register(name string, provider ProviderFunc) {
	mu.Lock()
	defer mu.Unlock()
	if providers == nil {
		panic("Register provider is nil")
	}
	if _, ok := providers[name]; ok {
		panic("Register called twice for provider " + name)
	}
	providers[name] = provider
}

// Get returns the provider with the given name.
// If the provider does not exist, it returns an error.
func Get(name string) (ProviderFunc, error) {
	mu.RLock()
	defer mu.RUnlock()
	provider, ok := providers[name]
	if !ok {
		return nil, fmt.Errorf("unknown provider %q", name)
	}
	return provider, nil
}

// Providers returns a slice of all registered provider names.
func Providers() []string {
	mu.RLock()
	defer mu.RUnlock()
	return slices.Sorted(maps.Keys(providers))
}

// GetProviderConfig retrieves the provider-specific configuration resource for a given reference.
func GetProviderConfig(ctx context.Context, r client.Reader, namespace string, ref *v1alpha1.TypedLocalObjectReference) (*ProviderConfig, error) {
	obj := &unstructured.Unstructured{}
	obj.SetAPIVersion(ref.APIVersion)
	obj.SetKind(ref.Kind)
	obj.SetName(ref.Name)
	obj.SetNamespace(namespace)
	if err := r.Get(ctx, client.ObjectKeyFromObject(obj), obj); err != nil {
		return nil, fmt.Errorf("failed to get provider config %s/%s (%s): %w", namespace, ref.Name, obj.GetObjectKind().GroupVersionKind().String(), err)
	}
	return &ProviderConfig{obj}, nil
}

// ProviderConfig is a wrapper around an [unstructured.Unstructured] object that represents a provider-specific configuration.
type ProviderConfig struct { //nolint:revive // stutter is intentional; ProviderConfig is the established name used across all controllers and API types
	obj *unstructured.Unstructured
}

// NewProviderConfig wraps a typed object as a ProviderConfig.
func NewProviderConfig(obj any) (*ProviderConfig, error) {
	raw, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
	if err != nil {
		return nil, err
	}
	return &ProviderConfig{obj: &unstructured.Unstructured{Object: raw}}, nil
}

// Into converts the underlying unstructured object into the specified type.
func (p ProviderConfig) Into(v any) error {
	return runtime.DefaultUnstructuredConverter.FromUnstructured(p.obj.Object, v)
}

type NotFoundError struct {
	ProviderName string
}

func (e NotFoundError) Error() string {
	return fmt.Sprintf("provider %q is not registered", e.ProviderName)
}

func (e NotFoundError) Is(target error) bool {
	_, ok := target.(NotFoundError)
	return ok
}

type NotImplementedError[T any] struct {
	ProviderName string
}

func (e NotImplementedError[T]) Error() string {
	return fmt.Sprintf("provider %q does not implement %s", e.ProviderName, reflect.TypeFor[T]())
}

// LoadProvider returns a provider instance cast to the requested interface type T.
// Returns NotFoundError if the provider is not registered, NotImplementedError if it does not implement T.
func LoadProvider[T Provider](providerName string) (zero T, _ error) {
	prov, err := Get(providerName)
	if err != nil {
		return zero, NotFoundError{ProviderName: providerName}
	}
	provider, ok := prov().(T)
	if !ok {
		return zero, NotImplementedError[T]{ProviderName: providerName}
	}
	return provider, nil
}
