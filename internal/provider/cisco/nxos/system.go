// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package nxos

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"google.golang.org/grpc"

	factoryresetpb "github.com/openconfig/gnoi/factory_reset"
	systempb "github.com/openconfig/gnoi/system"

	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"

	nxv1alpha1 "github.com/ironcore-dev/network-operator/api/cisco/nx/v1alpha1"
)

const Manufacturer = "Cisco"

var (
	_ gnmiext.DataElement = (*SystemJumboMTU)(nil)
	_ gnmiext.Defaultable = (*SystemJumboMTU)(nil)
	_ gnmiext.DataElement = (*SystemDefaultLayer)(nil)
	_ gnmiext.DataElement = (*Model)(nil)
	_ gnmiext.DataElement = (*SerialNumber)(nil)
	_ gnmiext.DataElement = (*FirmwareVersion)(nil)
	_ gnmiext.DataElement = (*DHCPRelayServerIDOverrideDisable)(nil)
	_ gnmiext.DataElement = (*DHCPRelayInformationOption)(nil)
	_ gnmiext.Defaultable = (*DHCPRelayInformationOption)(nil)
	_ gnmiext.DataElement = (*DHCPRelayInformationOptionVpn)(nil)
	_ gnmiext.Defaultable = (*DHCPRelayInformationOptionVpn)(nil)
	_ gnmiext.DataElement = (*DHCPv4Relay)(nil)
	_ gnmiext.Defaultable = (*DHCPv4Relay)(nil)
	_ gnmiext.DataElement = (*DHCPv6Relay)(nil)
	_ gnmiext.Defaultable = (*DHCPv6Relay)(nil)
)

// SystemJumboMTU represents the jumbo MTU size configured on the system.
type SystemJumboMTU int16

func (s *SystemJumboMTU) XPath() string {
	return "System/ethpm-items/inst-items/systemJumboMtu"
}

func (s *SystemJumboMTU) Default() {
	*s = 9216
}

// SystemDefaultLayer is the layer of an unconfigured physical interface, as
// set by "system default switchport".
type SystemDefaultLayer Layer

func (*SystemDefaultLayer) XPath() string {
	return "System/ethpm-items/inst-items/systemDefaultLayer"
}

// DHCPRelayServerIDOverrideDisable toggles the global
// "ip dhcp relay information option server-id-override-disable" command.
// Modeled as the YANG uint32 0..1 toggle; 0 is the platform default.
type DHCPRelayServerIDOverrideDisable uint32

func (*DHCPRelayServerIDOverrideDisable) XPath() string {
	return "System/dhcp-items/inst-items/relayInformationOptionServerIdOverrideDisableEnabled"
}

// DHCPRelayInformationOption toggles the global "ip dhcp relay information option" command.
type DHCPRelayInformationOption bool

func (*DHCPRelayInformationOption) XPath() string {
	return "System/dhcp-items/inst-items/RelayInformationOptionEnabled"
}

func (v *DHCPRelayInformationOption) Default() { *v = false }

// DHCPRelayInformationOptionVpn toggles the global "ip dhcp relay information option vpn" command.
type DHCPRelayInformationOptionVpn bool

func (*DHCPRelayInformationOptionVpn) XPath() string {
	return "System/dhcp-items/inst-items/RelayInformationOptionVpnEnabled"
}

func (v *DHCPRelayInformationOptionVpn) Default() { *v = false }

// DHCPv4Relay toggles the global IPv4 DHCP relay ("ip dhcp relay").
type DHCPv4Relay bool

func (*DHCPv4Relay) XPath() string {
	return "System/dhcp-items/inst-items/v4RelayEnabled"
}

func (v *DHCPv4Relay) Default() { *v = true }

// DHCPv6Relay toggles the global IPv6 DHCP relay ("ipv6 dhcp relay"), which is on by default.
type DHCPv6Relay bool

func (*DHCPv6Relay) XPath() string {
	return "System/dhcp-items/inst-items/v6RelayEnabled"
}

func (v *DHCPv6Relay) Default() { *v = true }

// dhcpRelayFlags returns the leaves of the global relay flags: the value from d when set,
// the NX-OS default otherwise.
func dhcpRelayFlags(d nxv1alpha1.DHCP) []gnmiext.DataElement {
	v4, v6, opt, vpn := new(DHCPv4Relay), new(DHCPv6Relay), new(DHCPRelayInformationOption), new(DHCPRelayInformationOptionVpn)
	v4.Default()
	v6.Default()
	opt.Default()
	vpn.Default()
	if d.RelayIPv4Enabled != nil {
		*v4 = DHCPv4Relay(*d.RelayIPv4Enabled)
	}
	if d.RelayIPv6Enabled != nil {
		*v6 = DHCPv6Relay(*d.RelayIPv6Enabled)
	}
	if d.RelayInformationOption != nil {
		*opt = DHCPRelayInformationOption(*d.RelayInformationOption)
	}
	if d.RelayInformationOptionVpn != nil {
		*vpn = DHCPRelayInformationOptionVpn(*d.RelayInformationOptionVpn)
	}
	return []gnmiext.DataElement{v4, v6, opt, vpn}
}

// Hostname is the configured hostname of the device.
type Hostname string

func (*Hostname) XPath() string {
	return "System/name"
}

// Model is the chassis model of the device, e.g. "N9K-C9336C-FX2".
type Model string

func (*Model) XPath() string {
	return "System/ch-items/model"
}

// SerialNumber is the serial number of the device, e.g. "9VT9OHZBC3H".
// This value should typically match the serial number under "System/serial".
type SerialNumber string

func (*SerialNumber) XPath() string {
	return "System/ch-items/ser"
}

// FirmwareVersion is the firmware version of the device, e.g. "10.4(3)".
type FirmwareVersion string

func (*FirmwareVersion) XPath() string {
	return "System/showversion-items/nxosVersion"
}

// BootImage is the boot image filename of the device, e.g. "bootflash://nxos.10.4.3.bin".
type BootImage string

func (*BootImage) XPath() string {
	return "System/showversion-items/nxosImageFile"
}

type BootTime UnixTime

func (*BootTime) XPath() string {
	return "System/procsys-items/bootTime"
}

func (t *BootTime) UnmarshalJSON(b []byte) error {
	return (*UnixTime)(t).UnmarshalJSON(b)
}

// UnixTime is a wrapper around time.Time that marshals/unmarshals to/from a Unix timestamp in seconds.
type UnixTime struct {
	time.Time `json:"-"`
}

// UnmarshalJSON implements json.Unmarshaler.
func (t *UnixTime) UnmarshalJSON(b []byte) error {
	var unix int64
	if err := json.Unmarshal(b, &unix); err != nil {
		var str string
		if err := json.Unmarshal(b, &str); err != nil {
			return fmt.Errorf("failed to unmarshal UnixTime: %w", err)
		}
		unix, err = strconv.ParseInt(str, 10, 64)
		if err != nil {
			return fmt.Errorf("failed to parse UnixTime string: %w", err)
		}
	}
	t.Time = time.Unix(unix, 0)
	return nil
}

func Reboot(ctx context.Context, conn *grpc.ClientConn) error {
	req := &systempb.RebootRequest{
		Method:  systempb.RebootMethod_COLD,
		Delay:   5000000000, // 5 seconds in nanoseconds
		Message: "",         // Unsupported on NX-OS, must be empty
		Force:   true,
	}
	c := systempb.NewSystemClient(conn)
	_, err := c.Reboot(ctx, req, grpc.WaitForReady(true))
	return err
}

func FactoryReset(ctx context.Context, conn *grpc.ClientConn) error {
	req := &factoryresetpb.StartRequest{
		FactoryOs:   false, // NX-OS does not support factory OS reset, it always ensures the running OS is preserved
		ZeroFill:    true,
		RetainCerts: false,
	}
	c := factoryresetpb.NewFactoryResetClient(conn)
	res, err := c.Start(ctx, req, grpc.WaitForReady(true))
	if err != nil {
		return err
	}
	if resetErr := res.GetResetError(); resetErr != nil {
		return fmt.Errorf("factory reset failed: %s", resetErr.String())
	}
	return nil
}
