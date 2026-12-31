// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package nxos

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/netip"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-logr/logr"
	systempb "github.com/openconfig/gnoi/system"
	"google.golang.org/grpc"
	corev1 "k8s.io/api/core/v1"

	nxv1alpha1 "github.com/ironcore-dev/network-operator/api/cisco/nx/v1alpha1"
	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/apistatus"
	"github.com/ironcore-dev/network-operator/internal/deviceutil"
	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/provider/cisco/encryption"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
	"github.com/ironcore-dev/network-operator/internal/transport/grpcext"
	"github.com/ironcore-dev/network-operator/internal/transport/nxapi"
)

var (
	_ provider.Provider                 = (*Provider)(nil)
	_ provider.DeviceProvider           = (*Provider)(nil)
	_ provider.MaintenanceProvider      = (*Provider)(nil)
	_ provider.ProvisioningProvider     = (*Provider)(nil)
	_ provider.ACLProvider              = (*Provider)(nil)
	_ provider.BannerProvider           = (*Provider)(nil)
	_ provider.BGPProvider              = (*Provider)(nil)
	_ provider.BGPPeerProvider          = (*Provider)(nil)
	_ provider.CertificateProvider      = (*Provider)(nil)
	_ provider.DNSProvider              = (*Provider)(nil)
	_ provider.EVPNInstanceProvider     = (*Provider)(nil)
	_ provider.InterfaceProvider        = (*Provider)(nil)
	_ provider.ISISProvider             = (*Provider)(nil)
	_ provider.MacSecProvider           = (*Provider)(nil)
	_ provider.ManagementAccessProvider = (*Provider)(nil)
	_ provider.NTPProvider              = (*Provider)(nil)
	_ provider.OSPFProvider             = (*Provider)(nil)
	_ provider.PIMProvider              = (*Provider)(nil)
	_ provider.SNMPProvider             = (*Provider)(nil)
	_ provider.PrefixSetProvider        = (*Provider)(nil)
	_ provider.RoutingPolicyProvider    = (*Provider)(nil)
	_ provider.SyslogProvider           = (*Provider)(nil)
	_ provider.UserProvider             = (*Provider)(nil)
	_ provider.VLANProvider             = (*Provider)(nil)
	_ provider.VRFProvider              = (*Provider)(nil)
	_ provider.NVEProvider              = (*Provider)(nil)
	_ provider.LLDPProvider             = (*Provider)(nil)
	_ provider.DHCPRelayProvider        = (*Provider)(nil)
	_ provider.EthernetSegmentProvider  = (*Provider)(nil)
	_ provider.AAAProvider              = (*Provider)(nil)
	_ provider.ConfigBackupProvider     = (*Provider)(nil)
	_ provider.ProbeProvider            = (*Provider)(nil)
	_ provider.StaticRouteProvider      = (*Provider)(nil)
)

// maxSetOperations is the maximum number of operations per gNMI Set RPC.
const maxSetOperations = 20

type Provider struct {
	conn   *grpc.ClientConn
	client gnmiext.Client
	nxapi  nxapi.Client
}

// timeout is the default timeout for all HTTP/gRPC requests made by the provider.
const timeout = 30 * time.Second

const featureBFD = "bfd"

func NewProvider() provider.Provider {
	return &Provider{}
}

func (p *Provider) Connect(ctx context.Context, conn *deviceutil.Connection) (err error) {
	p.conn, err = grpcext.NewClient(conn, grpcext.WithDefaultTimeout(timeout))
	if err != nil {
		return fmt.Errorf("failed to create grpc connection: %w", err)
	}
	opts := []gnmiext.Option{gnmiext.WithTarget(conn.DeviceName)}
	if logger, err := logr.FromContext(ctx); err == nil && !logger.IsZero() {
		opts = append(opts, gnmiext.WithLogger(logger))
	}
	p.client, err = gnmiext.New(ctx, p.conn, opts...)
	if err != nil {
		return fmt.Errorf("failed to create gnmi client: %w", err)
	}
	p.nxapi, err = nxapi.NewClient(conn, nxapi.WithTimeout(timeout), nxapi.WithTarget(conn.DeviceName))
	if err != nil {
		return fmt.Errorf("failed to create nxapi client: %w", err)
	}
	return nil
}

func (p *Provider) Disconnect(_ context.Context, _ *deviceutil.Connection) error {
	return p.conn.Close()
}

// Do applies the SetBuilder to the device. Feature activations are always
// separated into their own Set RPC executed before the remaining operations.
// The gNMI specification mandates that operations within a single Set RPC
// are processed in the order Delete, Replace, then Update. When a feature
// enable (Update) is mixed with dependent config that uses Delete or Replace,
// the dependent operation is processed first — before the feature is active —
// causing the device to reject with "First enable feature ... Commit Failed".
func (p *Provider) Do(ctx context.Context, b *gnmiext.SetBuilder) error {
	features, rest := b.Split(func(el gnmiext.DataElement) bool {
		_, ok := el.(*Feature)
		return ok
	})
	if err := p.client.Do(ctx, features); err != nil {
		return err
	}
	return p.client.Do(ctx, rest)
}

func (p *Provider) HashProvisioningPassword(password string) (hashed, encryptType string, err error) {
	s := [10]byte{}
	for {
		// Read cryptographically secure random bytes into the slice.
		if _, err := rand.Read(s[:]); err != nil {
			return "", "", err
		}
		// Check if the slice contains a zero byte.
		if !bytes.Contains(s[:], []byte{0}) {
			// If no zero is found, we're done. Break the loop.
			break
		}
		// If a zero was found, the loop will repeat, overwriting the slice.
	}
	e := Scrypt{Salt: s}
	hashed, pwdEncryptType, err := e.Encode(password)
	if err != nil {
		return "", "", err
	}
	return hashed, string(pwdEncryptType), nil
}

func (p *Provider) VerifyProvisioned(ctx context.Context, conn *deviceutil.Connection, device *v1alpha1.Device) bool {
	if err := p.Connect(ctx, conn); err != nil {
		return false
	}
	p.Disconnect(ctx, conn) //nolint:errcheck
	return true
}

func (p *Provider) Reboot(ctx context.Context, conn *deviceutil.Connection) error {
	return Reboot(ctx, p.conn)
}

func (p *Provider) FactoryReset(ctx context.Context, conn *deviceutil.Connection) error {
	return FactoryReset(ctx, p.conn)
}

func (p *Provider) Reprovision(ctx context.Context, conn *deviceutil.Connection) error {
	_, err := p.nxapi.Do(ctx, nxapi.NewRequest(
		"boot poap enable",
		"copy running-config startup-config",
	).WithRollback(nxapi.Stop))
	if err != nil {
		return fmt.Errorf("failed to prepare device for reprovisioning: %w", err)
	}

	// Reboot is issued as a separate request because it actually restarts
	// the device. The connection will drop before a response is received,
	// so transport errors are expected and tolerated.
	_, err = p.nxapi.Do(ctx, nxapi.NewRequest("reload"))
	if err != nil && !nxapi.IsTransportError(err) {
		return fmt.Errorf("failed to reboot device: %w", err)
	}

	return nil
}

func (p *Provider) ListPorts(ctx context.Context) ([]provider.DevicePort, error) {
	ports := new(Ports)
	if err := p.client.GetState(ctx, ports); err != nil {
		return nil, err
	}

	//nolint:errcheck
	slices.SortFunc(ports.PhysIfList, func(i, j *Port) int {
		a, _ := strconv.Atoi(strings.SplitN(i.ID, "/", 2)[1])
		b, _ := strconv.Atoi(strings.SplitN(j.ID, "/", 2)[1])
		return cmp.Compare(a, b)
	})

	dp := make([]provider.DevicePort, len(ports.PhysIfList))
	for i, p := range ports.PhysIfList {
		var speeds []int32
		for s := range strings.SplitSeq(p.PhysItems.PortcapItems.Speed, ",") {
			if n, err := strconv.ParseInt(s, 10, 32); err == nil {
				if gbps := int32(n) / 1000; gbps > 0 && !slices.Contains(speeds, gbps) {
					speeds = append(speeds, gbps)
				}
			}
		}
		dp[i] = provider.DevicePort{
			ID:                  p.ID,
			Type:                p.PhysItems.PortcapItems.Type.String(),
			SupportedSpeedsGbps: speeds,
			Transceiver:         p.PhysItems.FcotItems.Description,
		}
	}

	return dp, nil
}

func (p *Provider) GetDeviceInfo(ctx context.Context) (*provider.DeviceInfo, error) {
	h := new(Hostname)
	m := new(Model)
	s := new(SerialNumber)
	fw := new(FirmwareVersion)

	// Hostname is a config item, not state
	if err := p.client.GetConfig(ctx, h); err != nil {
		return nil, err
	}
	if err := p.client.GetState(ctx, m, s, fw); err != nil {
		return nil, err
	}

	return &provider.DeviceInfo{
		Manufacturer:    Manufacturer,
		Hostname:        string(*h),
		Model:           string(*m),
		SerialNumber:    string(*s),
		FirmwareVersion: string(*fw),
	}, nil
}

func (p *Provider) GetLastRebootTime(ctx context.Context) (time.Time, error) {
	bt := new(BootTime)
	if err := p.client.GetState(ctx, bt); err != nil {
		return time.Time{}, err
	}
	return bt.Time, nil
}

func (p *Provider) RunningConfig(ctx context.Context) ([]byte, error) {
	res, err := p.nxapi.Do(ctx, nxapi.NewRequest("show running-config").WithMethod(nxapi.MethodCLIASCII))
	if err != nil {
		return nil, err
	}
	if len(res) == 0 {
		return nil, errors.New("empty response")
	}
	var body string
	if err := json.Unmarshal(res[0], &body); err != nil {
		return nil, fmt.Errorf("failed to decode running config: %w", err)
	}
	return []byte(body), nil
}

func (p *Provider) CreateConfigBackup(ctx context.Context, req *provider.ConfigBackupRequest) (*provider.ConfigBackupFile, error) {
	if req.ConfigBackup.Spec.Type == v1alpha1.ConfigBackupTypeStartup {
		_, err := p.nxapi.Do(ctx, nxapi.NewRequest("copy running-config startup-config").WithRollback(nxapi.Stop))
		return nil, err
	}
	if err := p.Mkdir(ctx, req.ConfigBackup.Spec.Path); err != nil {
		return nil, fmt.Errorf("failed to ensure backup directory: %w", err)
	}
	filename := fmt.Sprintf("configbackup-%s-%s-%s", req.ConfigBackup.Namespace, req.ConfigBackup.Name, time.Now().Format("20060102T150405Z"))
	filename = path.Join(req.ConfigBackup.Spec.Path, filename)
	cmd := "copy running-config " + filename
	if _, err := p.nxapi.Do(ctx, nxapi.NewRequest(cmd).WithRollback(nxapi.Stop)); err != nil {
		return nil, err
	}
	dir, err := p.ListDirectory(ctx, req.ConfigBackup.Spec.Path)
	if err != nil {
		return nil, err
	}
	var file *provider.ConfigBackupFile
	for _, f := range dir.TABLEDir.ROWDir {
		if f.Fname == path.Base(filename) {
			file = &provider.ConfigBackupFile{
				Path:      filename,
				SizeBytes: &f.Fsize,
				CreatedAt: f.Timestring.Time,
			}
		}
	}
	return file, nil
}

func (p *Provider) ListConfigBackups(ctx context.Context, req *provider.ConfigBackupRequest) (*provider.ConfigBackupInventory, error) {
	// Ensure the directory exists; NX-OS returns an error for dir listings on non-existent paths.
	if err := p.Mkdir(ctx, req.ConfigBackup.Spec.Path); err != nil {
		return nil, err
	}
	dir, err := p.ListDirectory(ctx, req.ConfigBackup.Spec.Path)
	if err != nil {
		return nil, err
	}
	files := make([]*provider.ConfigBackupFile, 0, len(dir.TABLEDir.ROWDir))
	for _, f := range dir.TABLEDir.ROWDir {
		if strings.HasPrefix(f.Fname, fmt.Sprintf("configbackup-%s-%s-", req.ConfigBackup.Namespace, req.ConfigBackup.Name)) {
			files = append(files, &provider.ConfigBackupFile{
				Path:      path.Join(req.ConfigBackup.Spec.Path, f.Fname),
				SizeBytes: &f.Fsize,
				CreatedAt: f.Timestring.Time,
			})
		}
	}
	return &provider.ConfigBackupInventory{
		Backups:    files,
		TotalBytes: &dir.Bytestotal,
		UsedBytes:  &dir.Bytesused,
		FreeBytes:  &dir.Bytesfree,
	}, nil
}

func (p *Provider) DeleteConfigBackups(ctx context.Context, files ...*provider.ConfigBackupFile) error {
	if len(files) == 0 {
		return nil
	}
	cmds := make([]string, len(files))
	for i, file := range files {
		cmds[i] = fmt.Sprintf("delete %s no-prompt", file.Path)
	}
	_, err := p.nxapi.Do(ctx, nxapi.NewRequest(cmds...).WithRollback(nxapi.Stop))
	return err
}

// ListDirectory lists the contents of a directory on the device.
func (p *Provider) ListDirectory(ctx context.Context, path string) (*Directory, error) {
	res, err := p.nxapi.Do(ctx, nxapi.NewRequest("dir "+path))
	if err != nil {
		return nil, err
	}
	if len(res) == 0 {
		return nil, errors.New("empty response")
	}
	var dir Directory
	if err := json.Unmarshal(res[0], &dir); err != nil {
		return nil, err
	}
	return &dir, nil
}

// Mkdir ensures the target directory exists on the device, creating
// intermediate directories as needed. Directories in NX-OS dir output
// are identified by a trailing "/" in the filename.
func (p *Provider) Mkdir(ctx context.Context, target string) error {
	i := strings.Index(target, ":///")
	if i < 0 {
		return nil
	}
	sub := strings.Trim(target[i+4:], "/")
	if sub == "" {
		return nil
	}
	current := target[:i+4]
	for seg := range strings.SplitSeq(sub, "/") {
		dir, err := p.ListDirectory(ctx, current)
		if err != nil {
			return fmt.Errorf("failed to list directory %s: %w", current, err)
		}
		exists := false
		for _, f := range dir.TABLEDir.ROWDir {
			if f.Fname == seg {
				return apistatus.NewFailedPreconditionError(fmt.Sprintf("path %q exists as a file, not a directory", current+seg))
			}
			if f.Fname == seg+"/" {
				exists = true
				break
			}
		}
		current += seg + "/"
		if !exists {
			if _, err := p.nxapi.Do(ctx, nxapi.NewRequest("mkdir "+current).WithRollback(nxapi.Stop)); err != nil {
				return fmt.Errorf("failed to create directory %s: %w", current, err)
			}
		}
	}
	return nil
}

// Directory represents the JSON output of the NX-OS "dir" command.
// NX-OS returns ROW_dir as an array for multiple files, a single object for one file,
// or omits TABLE_dir entirely for an empty directory.
type Directory struct {
	TABLEDir struct {
		ROWDir []DirEntry
	}
	Bytesfree  int64 `json:"bytesfree"`
	Bytestotal int64 `json:"bytestotal"`
	Bytesused  int64 `json:"bytesused"`
}

// DirEntry is a single file or directory entry in a NX-OS directory listing.
type DirEntry struct {
	Fname      string  `json:"fname"`
	Fsize      int64   `json:"fsize"`
	Timestring dirTime `json:"timestring"`
}

func (d *Directory) UnmarshalJSON(b []byte) error {
	var raw struct {
		TABLEDir *struct {
			ROWDir json.RawMessage `json:"ROW_dir"`
		} `json:"TABLE_dir"`
		Bytesfree  int64 `json:"bytesfree"`
		Bytestotal int64 `json:"bytestotal"`
		Bytesused  int64 `json:"bytesused"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	d.Bytesfree = raw.Bytesfree
	d.Bytestotal = raw.Bytestotal
	d.Bytesused = raw.Bytesused

	if raw.TABLEDir == nil || len(raw.TABLEDir.ROWDir) == 0 {
		return nil
	}
	// Try array first, then single object.
	if raw.TABLEDir.ROWDir[0] == '[' {
		return json.Unmarshal(raw.TABLEDir.ROWDir, &d.TABLEDir.ROWDir)
	}
	var single DirEntry
	if err := json.Unmarshal(raw.TABLEDir.ROWDir, &single); err != nil {
		return err
	}
	d.TABLEDir.ROWDir = []DirEntry{single}
	return nil
}

var _ encoding.TextUnmarshaler = (*dirTime)(nil)

// dirTime handles the non-standard timestamp format returned by NX-OS dir output.
type dirTime struct {
	time.Time
}

func (t *dirTime) UnmarshalText(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	parsed, err := time.Parse("Jan 02 15:04:05 2006", string(b))
	if err != nil {
		return err
	}
	t.Time = parsed
	return nil
}

func (p *Provider) EnsureACL(ctx context.Context, req *provider.ACLRequest) error {
	a := new(ACL)
	a.Name = req.ACL.Spec.Name
	for i, entry := range req.ACL.Spec.Entries {
		action, err := ActionFrom(entry.Action)
		if err != nil {
			return err
		}
		if i > 0 && entry.SourceAddress.Addr().Is6() != a.Is6 {
			return errors.New("acl: rule contains both ipv4 and ipv6 rules")
		}
		a.Is6 = entry.SourceAddress.Addr().Is6()
		if entry.SourceAddress.Addr().Is4() != entry.DestinationAddress.Addr().Is4() {
			return errors.New("acl: rule contains mismatched ip versions in source and destination addresses")
		}
		a.SeqItems.ACEList.Set(&ACLEntry{
			SeqNum:          entry.Sequence,
			Action:          action,
			Protocol:        ProtocolFrom(entry.Protocol),
			SrcPrefix:       entry.SourceAddress.Addr().String(),
			SrcPrefixLength: entry.SourceAddress.Bits(),
			DstPrefix:       entry.DestinationAddress.Addr().String(),
			DstPrefixLength: entry.DestinationAddress.Bits(),
		})
	}

	return p.client.Update(ctx, a)
}

func (p *Provider) DeleteACL(ctx context.Context, req *provider.DeleteACLRequest) error {
	a := new(ACL)
	a.Name = req.ACL.Spec.Name
	// Check if the ACL is IPv4 by trying to fetch its config. If it does not exist, assume it's IPv6.
	// As the names are unique across both types, this will ensure we delete the correct one.
	if err := p.client.GetConfig(ctx, a); errors.Is(err, gnmiext.ErrNil) {
		a.Is6 = true
	}
	return p.client.Delete(ctx, a)
}

func (p *Provider) EnsureBanner(ctx context.Context, req *provider.EnsureBannerRequest) (reterr error) {
	// See: https://www.cisco.com/c/en/us/td/docs/dcn/nx-os/nexus9000/104x/configuration/fundamentals/cisco-nexus-9000-series-nx-os-fundamentals-configuration-guide-release-104x/m-basic-device-management.html#task_1174841
	lines := strings.Split(req.Message, "\n")
	if len(lines) > 40 {
		return apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
			Field:       "spec.message",
			Description: fmt.Sprintf("banner exceeds the 40-line limit on NX-OS (%d lines)", len(lines)),
		})
	}
	for i, line := range lines {
		if n := utf8.RuneCountInString(line); n > 255 {
			return apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
				Field:       "spec.message",
				Description: fmt.Sprintf("line %d exceeds the 255-character limit on NX-OS (%d characters)", i+1, n),
			})
		}
	}

	t, err := BannerTypeFrom(req.Type)
	if err != nil {
		return err
	}

	b := new(Banner)
	b.Delimiter = "^"
	b.Message = req.Message
	b.Type = t

	return p.client.Patch(ctx, b)
}

func (p *Provider) DeleteBanner(ctx context.Context, req *provider.DeleteBannerRequest) error {
	t, err := BannerTypeFrom(req.Type)
	if err != nil {
		return err
	}

	b := new(Banner)
	b.Type = t
	return p.client.Delete(ctx, b)
}

func (p *Provider) EnsureBGP(ctx context.Context, req *provider.EnsureBGPRequest) (reterr error) { //nolint:gocyclo
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	f := new(Feature)
	f.Name = "bgp"
	f.AdminSt = AdminStEnabled
	sb.Update(f)

	f2 := new(Feature)
	f2.Name = "evpn"
	f2.AdminSt = AdminStEnabled
	sb.Update(f2)

	// If a BGP instance already exists, ensure it has the same ASN and Router-ID as the requested one.
	// This prevents accidentally overwriting an existing BGP configuration, either by another BGP CR
	// or manually configured outside of the operator's control.
	// If it doesn't exist (ErrNil), we'll create it with the correct ASN and Router-ID below.
	b := new(BGP)
	err := p.client.GetConfig(ctx, b)
	if err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}
	if err == nil && b.Asn != req.BGP.Spec.ASNumber.String() {
		return fmt.Errorf("BGP instance on device already uses ASN %s, cannot configure with ASN %s", b.Asn, req.BGP.Spec.ASNumber.String())
	}

	dom := new(BGPDom)
	dom.Name = DefaultVRFName
	if req.VRF != nil {
		dom.Name = req.VRF.Spec.Name
	}

	err = p.client.GetConfig(ctx, dom)
	if err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}
	if err == nil && dom.RtrID != "" && dom.RtrID != req.BGP.Spec.RouterID {
		return fmt.Errorf("BGP domain %q on device already uses router ID %s, cannot configure with router ID %s", dom.Name, dom.RtrID, req.BGP.Spec.RouterID)
	}

	var asf AsFormat
	if err := p.client.GetConfig(ctx, &asf); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}

	asn := req.BGP.Spec.ASNumber.String()
	switch {
	case asf == "" && strings.Contains(b.Asn, "."):
		asf = AsFormatAsDot
		sb.Update(&asf)
	case asf != "" && !strings.Contains(b.Asn, "."):
		sb.Delete(&asf)
	}

	b = new(BGP)
	b.AdminSt = AdminStEnabled
	if req.BGP.Spec.AdminState == v1alpha1.AdminStateDown {
		b.AdminSt = AdminStDisabled
	}
	b.Asn = asn
	sb.Patch(b)

	var cfg nxv1alpha1.BGPConfig
	if req.ProviderConfig != nil {
		if err := req.ProviderConfig.Into(&cfg); err != nil {
			return err
		}
	}

	if dom.Name == DefaultVRFName && (cfg.Spec.AddressFamilies.Ipv4UnicastAdvertiseL2vpnEvpn() || cfg.Spec.AddressFamilies.Ipv6UnicastAdvertiseL2vpnEvpn()) {
		return apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
			Field:       "providerConfig.addressFamilies.advertiseL2vpnEvpn",
			Description: "'advertise l2vpn evpn' cannot be configured under the default VRF",
		})
	}

	dom.RtrID = req.BGP.Spec.RouterID
	dom.RtrIDAuto = AdminStDisabled
	sb.Patch(dom)

	// Write an ownership marker peer template into the default VRF domain.
	// Each managed BGP domain gets its own marker keyed by VRF name, allowing
	// the operator to track all managed domains and decide on cleanup during deletion.
	marker := &BGPPeerGroup{VRFName: DefaultVRFName, Name: ownershipMarkerName(dom.Name)}
	sb.Patch(marker)

	var safis gnmiext.List[AddressFamily, *BGPDomAfItem]
	if req.BGP.Spec.AddressFamilies != nil {
		if af := req.BGP.Spec.AddressFamilies.Ipv4Unicast; af != nil && af.Enabled {
			item := new(BGPDomAfItem)
			item.VRFName = dom.Name
			item.Type = AddressFamilyIPv4Unicast
			if err := item.SetMultipath(af.Multipath); err != nil {
				return err
			}
			if rp := req.RedistributeDirectRoutePolicies[v1alpha1.BGPAddressFamilyIpv4Unicast]; rp != nil {
				item.InterLeakPItems.InterLeakPList.Set(NewInterLeakPDirect(rp.Spec.Name))
			}
			if rp := req.RedistributeStaticRoutePolicies[v1alpha1.BGPAddressFamilyIpv4Unicast]; rp != nil {
				item.InterLeakPItems.InterLeakPList.Set(NewInterLeakPStatic(rp.Spec.Name))
			}

			aggAddrs := req.AggregateAttributeMaps[v1alpha1.BGPAddressFamilyIpv4Unicast]
			for _, aggAddr := range af.AggregateAddresses {
				var attrMap string
				if aggAddrs != nil {
					if a, exist := aggAddrs[aggAddr.Prefix.String()]; exist {
						attrMap = a.Spec.Name
					}
				}

				item.AggAddrItems.AggAddrList.Set(&BGPAggAddr{
					Addr:        aggAddr.Prefix.String(),
					AttrMap:     NewOption(attrMap),
					SummaryOnly: adminSt(aggAddr.SummaryOnly),
					AsSet:       AdminStDisabled,
				})
			}

			item.ExportGwIP = AdminStDisabled
			if cfg.Spec.AddressFamilies.Ipv4UnicastExportGatewayIP() {
				item.ExportGwIP = AdminStEnabled
			}
			item.AdvertL2vpnEvpn = AdminStDisabled
			if cfg.Spec.AddressFamilies.Ipv4UnicastAdvertiseL2vpnEvpn() {
				item.AdvertL2vpnEvpn = AdminStEnabled
			}
			safis.Set(item)
		}

		if af := req.BGP.Spec.AddressFamilies.Ipv6Unicast; af != nil && af.Enabled {
			item := new(BGPDomAfItem)
			item.VRFName = dom.Name
			item.Type = AddressFamilyIPv6Unicast
			if err := item.SetMultipath(af.Multipath); err != nil {
				return err
			}
			if rp := req.RedistributeDirectRoutePolicies[v1alpha1.BGPAddressFamilyIpv6Unicast]; rp != nil {
				item.InterLeakPItems.InterLeakPList.Set(NewInterLeakPDirect(rp.Spec.Name))
			}
			if rp := req.RedistributeStaticRoutePolicies[v1alpha1.BGPAddressFamilyIpv6Unicast]; rp != nil {
				item.InterLeakPItems.InterLeakPList.Set(NewInterLeakPStatic(rp.Spec.Name))
			}
			aggAddrs := req.AggregateAttributeMaps[v1alpha1.BGPAddressFamilyIpv6Unicast]
			for _, aggAddr := range af.AggregateAddresses {
				var attrMap string
				if aggAddrs != nil {
					if a, exist := aggAddrs[aggAddr.Prefix.String()]; exist {
						attrMap = a.Spec.Name
					}
				}

				item.AggAddrItems.AggAddrList.Set(&BGPAggAddr{
					Addr:        aggAddr.Prefix.String(),
					AttrMap:     NewOption(attrMap),
					SummaryOnly: adminSt(aggAddr.SummaryOnly),
					AsSet:       AdminStDisabled,
				})
			}
			item.ExportGwIP = AdminStDisabled
			if cfg.Spec.AddressFamilies.Ipv6UnicastExportGatewayIP() {
				item.ExportGwIP = AdminStEnabled
			}
			item.AdvertL2vpnEvpn = AdminStDisabled
			if cfg.Spec.AddressFamilies.Ipv6UnicastAdvertiseL2vpnEvpn() {
				item.AdvertL2vpnEvpn = AdminStEnabled
			}
			safis.Set(item)
		}

		if af := req.BGP.Spec.AddressFamilies.L2vpnEvpn; af != nil && af.Enabled {
			if dom.Name != DefaultVRFName {
				return apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
					Field:       "spec.addressFamilies.l2vpnEvpn",
					Description: "L2VPN EVPN address family is not supported under a non-default VRF",
				})
			}
			item := new(BGPDomAfItem)
			item.VRFName = dom.Name
			item.Type = AddressFamilyL2EVPN
			if err := item.SetMultipath(af.Multipath); err != nil {
				return err
			}
			item.RetainRttAll = AdminStDisabled
			if af.RouteTargetPolicy != nil && af.RouteTargetPolicy.RetainAll {
				item.RetainRttAll = AdminStEnabled
			}
			item.AdvPip = AdminStDisabled
			if cfg.Spec.AddressFamilies != nil && cfg.Spec.AddressFamilies.L2vpnEvpn != nil && cfg.Spec.AddressFamilies.L2vpnEvpn.AdvertisePIP {
				item.AdvPip = AdminStEnabled
			}
			safis.Set(item)
		}
	}

	// Patch desired entries and delete stale ones because parent patches only merge lists.
	current := &BGPDomAfItems{Name: dom.Name}
	if err := p.client.GetConfig(ctx, current); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}
	for _, item := range safis {
		sb.Patch(item)
	}
	for _, item := range current.DomAfList {
		if _, ok := safis.Get(item.Key()); !ok {
			// Restore the parent key required to build the delete XPath.
			item.VRFName = dom.Name
			sb.Delete(item)
		}
	}

	return p.Do(ctx, sb)
}

func (p *Provider) DeleteBGP(ctx context.Context, req *provider.DeleteBGPRequest) error {
	// Delete the VRF-scoped BGP domain and, if it was the last operator-managed
	// one, the global BGP instance as well.
	vrfName := DefaultVRFName
	if req.VRF != nil {
		vrfName = req.VRF.Spec.Name
	}
	return p.deleteBGP(ctx, vrfName)
}

// deleteBGP removes the ownership marker for a BGP domain and cleans up the
// domain for a VRF. If no remaining ownership markers or non-empty domains
// exist, the global BGP instance (System/bgp-items/inst-items) is deleted.
// The function is a no-op when the BGP feature is disabled.
func (p *Provider) deleteBGP(ctx context.Context, vrfName string) error {
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	f := &Feature{Name: "bgp"}
	if err := p.client.GetConfig(ctx, f); err != nil {
		if errors.Is(err, gnmiext.ErrNil) {
			return nil // ErrNil: path does not exist: feature is not enabled.
		}
		return err
	}
	if f.AdminSt != AdminStEnabled {
		return nil
	}

	// Remove this domain's ownership marker from the default VRF.
	marker := &BGPPeerGroup{VRFName: DefaultVRFName, Name: ownershipMarkerName(vrfName)}
	sb.Delete(marker)

	if vrfName != DefaultVRFName {
		sb.Delete(&BGPDom{Name: vrfName})
	} else {
		// The default VRF domain is always implicitly present when BGP is enabled,
		// so replace it with only the remaining ownership markers, stripping all
		// other config atomically.
		dom := &BGPDom{Name: DefaultVRFName}
		if err := p.client.GetConfig(ctx, dom); err != nil && !errors.Is(err, gnmiext.ErrNil) {
			return err
		}
		empty := &BGPDom{Name: DefaultVRFName}
		for _, pg := range dom.PeerContItems.PeerContList {
			if isOwnershipMarker(pg.Name) && pg.Name != marker.Name {
				empty.PeerContItems.PeerContList.Set(&BGPPeerGroup{VRFName: DefaultVRFName, Name: pg.Name})
			}
		}
		if len(empty.PeerContItems.PeerContList) > 0 {
			sb.Update(empty)
		} else {
			sb.Delete(&BGPDom{Name: DefaultVRFName})
		}
	}

	// Fire the marker/domain removal before counting remaining markers below.
	if err := p.Do(ctx, sb); err != nil {
		return err
	}

	// Retain the global BGP instance only if other ownership markers remain.
	items := new(BGPDomItems)
	if err := p.client.GetConfig(ctx, items); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}
	for _, d := range items.DomList {
		for _, pg := range d.PeerContItems.PeerContList {
			if isOwnershipMarker(pg.Name) {
				return nil
			}
		}
	}

	// No operator-managed domains remain — delete the BGP instance.
	return p.client.Delete(ctx, new(BGP))
}

func (p *Provider) EnsureBGPPeer(ctx context.Context, req *provider.EnsureBGPPeerRequest) error {
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	// Ensure that the BGP domain exists before configuring a peer under it.
	bgp := new(BGPDom)
	bgp.Name = DefaultVRFName
	if req.VRF != nil {
		bgp.Name = req.VRF.Spec.Name
	}
	if err := p.client.GetConfig(ctx, bgp); err != nil {
		if !errors.Is(err, gnmiext.ErrNil) {
			return err
		}
		return apistatus.NewFailedPreconditionError(fmt.Sprintf("bgp peer: BGP instance %q must be configured on the device before peers can be realized", bgp.Name))
	}

	adminSt := AdminStEnabled
	if req.BGPPeer.Spec.AdminState == v1alpha1.AdminStateDown {
		adminSt = AdminStDisabled
	}

	var cfg nxv1alpha1.BGPPeerConfig
	if req.ProviderConfig != nil {
		if err := req.ProviderConfig.Into(&cfg); err != nil {
			return err
		}
	}

	if cfg.Spec.AddressFamilies.L2vpnEvpnRewriteRouteTargetASN() &&
		!req.BGPPeer.Spec.IsExternalASNumber() &&
		req.BGPPeer.Spec.ASNumber.String() == req.BGP.Spec.ASNumber.String() {
		return apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
			Field:       "spec.providerConfigRef -> addressFamilies.l2vpnEvpn.rewriteRouteTargetASN",
			Description: "rewriteRouteTargetASN is only valid for eBGP peers; the peer ASN matches the local BGP instance ASN",
		})
	}

	// A peer with a dynamic AS number carries no AS number of its own.
	asn, asnType := req.BGPPeer.Spec.ASNumber.String(), PeerAsnTypeNone
	if req.BGPPeer.Spec.IsExternalASNumber() {
		asn, asnType = "", PeerAsnTypeExternal
	}

	localAsn, err := bgpPeerLocalAsn(req)
	if err != nil {
		return err
	}

	base := BGPPeer{
		VRFName:       bgp.Name,
		AdminSt:       adminSt,
		Asn:           asn,
		AsnType:       asnType,
		Name:          req.BGPPeer.Spec.Description,
		LocalAsnItems: localAsn,
		BfdType:       BfdTypeNone,
	}
	base.AfItems.PeerAfList = bgpPeerAfItems(req, cfg.Spec.AddressFamilies.L2vpnEvpnRewriteRouteTargetASN())

	if req.BGPPeer.Spec.BFD != nil && req.BGPPeer.Spec.BFD.Enabled {
		// As PeerControl and BfdMultihop are only set when BFD is configured in the spec, this will not
		// work with a gnmiext.Client.Patch call if somebody outside of the network operator configures BFD.
		// "mhbfdintvl-items" would appear in the unmarshaled response and thus we would detect a config
		// drift and reconcile over and over again.

		bfd, err := NewBGPNeighborBfd(req.BGPPeer.Spec.BFD)
		if err != nil {
			return err
		}

		base.PeerControl = NewOption(PeerControlType)

		// Force the BGP BFD session type to multihop.
		//
		// NX-OS supports two BFD session types for a BGP neighbor: single-hop and
		// multihop (enum bgp_BfdSessionType). With no keyword, NX-OS defaults to
		// single-hop when the peer is directly connected and multihop otherwise.
		//
		// We pin multihop for consistency: the session type then does not depend on
		// whether the peer happens to be directly connected, so a peer that is later
		// reached over a routed path keeps working.
		// Single-hop and multihop BFD use different UDP ports (3784 vs 4784), so BOTH
		// ends must agree — if the remote end is single-hop, the session will not form
		// and BGP silently loses fast failure detection. Ensure the peer is also multihop.

		base.BfdType = BfdTypeMultiHop
		base.BfdMultihop = bfd

		f := new(Feature)
		f.Name = featureBFD
		f.AdminSt = AdminStEnabled
		sb.Update(f)
	}

	// Unnumbered peers are identified by the interface they are reachable over instead
	// of by an address, and are configured under a separate list on the device.
	if req.PeerInterface != "" {
		id, err := ShortName(req.PeerInterface)
		if err != nil {
			return fmt.Errorf("bgp peer: invalid peer interface name %q: %w", req.PeerInterface, err)
		}
		sb.Update(&BGPPeerIf{BGPPeer: base, ID: id})
		return p.client.Do(ctx, sb)
	}

	pe := &BGPPeerAddr{BGPPeer: base, Addr: peerAddr(&req.BGPPeer.Spec)}

	// eBGP multihop only applies to peers reached at an address; an unnumbered peer is
	// directly connected by construction.
	if req.BGPPeer.Spec.TTL != nil {
		pe.TTL = NewOption(*req.BGPPeer.Spec.TTL)
	}

	if req.SourceInterface != "" {
		srcIf, err := ShortName(req.SourceInterface)
		if err != nil {
			return fmt.Errorf("bgp peer: invalid source interface name %q: %w", req.SourceInterface, err)
		}
		pe.SrcIf = srcIf
	}

	// Preserve peerType managed by BorderGateway for default-VRF peers.
	if bgp.Name == DefaultVRFName {
		mp := &MultisitePeer{Addr: pe.Addr}
		if err := p.client.GetConfig(ctx, mp); err != nil && !errors.Is(err, gnmiext.ErrNil) {
			return err
		}
		pe.PeerType = mp.PeerType
	}

	sb.Update(pe)
	return p.client.Do(ctx, sb)
}

// bgpPeerLocalAsn builds the local AS configuration shared by both peer kinds.
func bgpPeerLocalAsn(req *provider.EnsureBGPPeerRequest) (items BGPPeerLocalAsn, err error) {
	if req.BGPPeer.Spec.LocalAS == nil {
		return items, nil
	}

	if req.BGPPeer.Spec.LocalAS.ASNumber.String() == req.BGP.Spec.ASNumber.String() {
		return items, apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
			Field:       "spec.localAS",
			Description: "local-as cannot be configured on iBGP peers",
		})
	}

	items.LocalAsn = req.BGPPeer.Spec.LocalAS.ASNumber.String()

	prependLocalAS := req.BGPPeer.Spec.LocalAS.PrependLocalAS == nil || *req.BGPPeer.Spec.LocalAS.PrependLocalAS
	prependGlobalAS := req.BGPPeer.Spec.LocalAS.PrependGlobalAS == nil || *req.BGPPeer.Spec.LocalAS.PrependGlobalAS

	switch {
	case !prependLocalAS && prependGlobalAS:
		items.AsnPropagate = AsnPropagateNoPrep
	case !prependLocalAS && !prependGlobalAS:
		items.AsnPropagate = AsnPropagateReplaceAs
	case prependLocalAS && !prependGlobalAS:
		return items, apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
			Field:       "spec.localAS.prependGlobalAS",
			Description: "prependGlobalAS=false (replace-as mode) requires prependLocalAS=false (no-prepend on inbound)",
		})
	default:
		items.AsnPropagate = AsnPropagateNone
	}

	return items, nil
}

// bgpPeerAfItems builds the per-address-family configuration shared by both peer kinds.
func bgpPeerAfItems(req *provider.EnsureBGPPeerRequest, rewriteRouteTargetASN bool) gnmiext.List[AddressFamily, *BGPPeerAfItem] {
	var list gnmiext.List[AddressFamily, *BGPPeerAfItem]
	if req.BGPPeer.Spec.AddressFamilies == nil {
		return list
	}

	for t, af := range map[AddressFamily]*v1alpha1.BGPPeerAddressFamily{
		AddressFamilyIPv4Unicast: req.BGPPeer.Spec.AddressFamilies.Ipv4Unicast,
		AddressFamilyIPv6Unicast: req.BGPPeer.Spec.AddressFamilies.Ipv6Unicast,
		AddressFamilyL2EVPN:      req.BGPPeer.Spec.AddressFamilies.L2vpnEvpn,
	} {
		if af == nil || !af.Enabled {
			continue
		}
		item := new(BGPPeerAfItem)
		item.Type = t
		item.SendComStd = AdminStDisabled
		if af.SendCommunity == v1alpha1.BGPCommunityTypeStandard || af.SendCommunity == v1alpha1.BGPCommunityTypeBoth {
			item.SendComStd = AdminStEnabled
		}
		item.SendComExt = AdminStDisabled
		if af.SendCommunity == v1alpha1.BGPCommunityTypeExtended || af.SendCommunity == v1alpha1.BGPCommunityTypeBoth {
			item.SendComExt = AdminStEnabled
		}

		afType := t.ToAddressFamilyType()
		var ctrl PeerAfControl
		if af.RouteReflectorClient {
			ctrl |= PeerAfControlRouteReflectorClient
		}
		if af.NextHopSelf {
			ctrl |= PeerAfControlNextHopSelf
		}
		item.Ctrl = ctrl

		if policy, ok := req.InboundRoutingPolicies[afType]; ok {
			item.RtCtrlPItems.RtCtrlPList.Set(&BGPPeerAfRtCtrlP{Direction: RtCtrlDirectionIn, RtMap: policy})
		}
		if policy, ok := req.OutboundRoutingPolicies[afType]; ok {
			item.RtCtrlPItems.RtCtrlPList.Set(&BGPPeerAfRtCtrlP{Direction: RtCtrlDirectionOut, RtMap: policy})
		}
		item.RewriteRtAsn = AdminStDisabled
		if t == AddressFamilyL2EVPN && rewriteRouteTargetASN {
			item.RewriteRtAsn = AdminStEnabled
		}
		list.Set(item)
	}

	return list
}

func (p *Provider) DeleteBGPPeer(ctx context.Context, req *provider.DeleteBGPPeerRequest) error {
	vrfName := DefaultVRFName
	if req.VRF != nil {
		vrfName = req.VRF.Spec.Name
	}

	if req.PeerInterface != "" {
		id, err := ShortName(req.PeerInterface)
		if err != nil {
			return fmt.Errorf("bgp peer: invalid peer interface name %q: %w", req.PeerInterface, err)
		}
		return p.client.Delete(ctx, &BGPPeerIf{VRFName: vrfName, ID: id})
	}

	b := new(BGPPeerAddr)
	b.VRFName = vrfName
	b.Addr = peerAddr(&req.BGPPeer.Spec)
	return p.client.Delete(ctx, b)
}

func (p *Provider) GetPeerStatus(ctx context.Context, req *provider.BGPPeerStatusRequest) (provider.BGPPeerStatus, error) {
	ps := new(BGPPeerOperItems)
	ps.VRFName = DefaultVRFName
	if req.VRF != nil {
		ps.VRFName = req.VRF.Spec.Name
	}

	// An unnumbered peer has no address of its own: its entry is keyed by the link-local
	// address learned at runtime, so the whole entry container is retrieved instead.
	if req.PeerInterface != "" {
		id, err := ShortName(req.PeerInterface)
		if err != nil {
			return provider.BGPPeerStatus{}, fmt.Errorf("bgp peer status: invalid peer interface name %q: %w", req.PeerInterface, err)
		}
		ents := &BGPPeerIfOperItems{VRFName: ps.VRFName, ID: id}
		if err := p.client.GetState(ctx, ents); err != nil && !errors.Is(err, gnmiext.ErrNil) {
			return provider.BGPPeerStatus{}, err
		}
		if ps = selectPeerEntry(ents.PeerEntryList); ps == nil {
			return provider.BGPPeerStatus{SessionState: v1alpha1.BGPPeerSessionStateIdle}, nil
		}
	} else {
		addr := peerAddr(&req.BGPPeer.Spec)
		// A prefix peer has no single session: its entries are keyed by the address of each
		// peer that connected from within the range. Only one session is reported on, and its
		// prefix counts are not aggregated with those of the other sessions in the range.
		if pfx := req.BGPPeer.Spec.Prefix; pfx != nil && pfx.IsValid() && !pfx.IsSingleIP() {
			ents := &BGPPeerPrefixOperItems{VRFName: ps.VRFName, Prefix: addr}
			if err := p.client.GetState(ctx, ents); err != nil && !errors.Is(err, gnmiext.ErrNil) {
				return provider.BGPPeerStatus{}, err
			}
			if ps = selectPeerEntry(ents.PeerEntryList); ps == nil {
				return provider.BGPPeerStatus{SessionState: v1alpha1.BGPPeerSessionStateIdle}, nil
			}
		} else {
			ps.Addr = addr
			if err := p.client.GetState(ctx, ps); err != nil && !errors.Is(err, gnmiext.ErrNil) {
				return provider.BGPPeerStatus{}, err
			}
		}
	}

	res := provider.BGPPeerStatus{
		SessionState:        ps.OperSt.ToSessionState(),
		LastEstablishedTime: ps.LastFlapTime,
		AddressFamilies:     make(map[v1alpha1.BGPAddressFamilyType]*provider.PrefixStats),
	}

	for _, af := range ps.AfItems.PeerAfList {
		sent, err := strconv.ParseUint(af.PfxSent, 10, 32)
		if err != nil {
			return provider.BGPPeerStatus{}, fmt.Errorf("bgp peer status: failed to parse sent prefixes %q: %w", af.PfxSent, err)
		}
		res.AddressFamilies[af.Type.ToAddressFamilyType()] = &provider.PrefixStats{
			Accepted:   af.AcceptedPaths,
			Advertised: uint32(sent),
		}
	}

	return res, nil
}

func (p *Provider) EnsureCertificate(ctx context.Context, req *provider.EnsureCertificateRequest) error {
	version := NXVersion(p.client.Capabilities())

	logger := logr.FromContextOrDiscard(ctx).WithValues("nx-version", version)

	if serial, err := p.installedCertSerial(ctx, req.ID); err == nil {
		want := strings.ToUpper(req.Certificate.Leaf.SerialNumber.Text(16))
		if strings.TrimLeft(serial, "0") == strings.TrimLeft(want, "0") {
			logger.V(1).Info("Certificate already installed with matching serial", "serial", serial)
			return nil
		}
	}

	if version >= VersionNX10_7_1 {
		tp := new(Trustpoint)
		tp.Name = req.ID
		if err := p.client.Patch(ctx, tp); err != nil {
			return err
		}

		key, ok := req.Certificate.PrivateKey.(*rsa.PrivateKey)
		if !ok {
			return apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
				Field:       "spec.certificate.privateKey",
				Description: fmt.Sprintf("unsupported private key type: expected *rsa.PrivateKey, got %T", req.Certificate.PrivateKey),
			})
		}

		cert := &Certificate{Key: key, Cert: req.Certificate.Leaf}
		for _, der := range req.Certificate.Certificate[1:] {
			ca, err := x509.ParseCertificate(der)
			if err != nil {
				return fmt.Errorf("failed to parse CA certificate: %w", err)
			}
			cert.CACerts = append(cert.CACerts, ca)
		}

		err := cert.Load(ctx, p.conn, req.ID)
		if err != nil {
			return fmt.Errorf("failed to upload certificate via gNOI: %w", err)
		}

		logger.V(2).Info("Certificate upload completed")
		return nil
	}

	var pass [16]byte
	_, _ = rand.Read(pass[:])
	passphrase := hex.EncodeToString(pass[:])

	pfx, err := EncodeCertificatePKCS12(req.Certificate, passphrase)
	if err != nil {
		return err
	}

	// Delete any existing trustpoint and RSA key before importing.
	// gNMI delete is idempotent, so this is safe even on a fresh device.
	if err := p.DeleteCertificate(ctx, &provider.DeleteCertificateRequest{ID: req.ID}); err != nil {
		return err
	}

	b64 := base64.StdEncoding.EncodeToString(pfx)
	file := "/bootflash/" + req.ID + ".pfx"
	b64File := file + ".b64"

	cmds := []string{
		"feature bash-shell",
		"crypto ca trustpoint " + req.ID,
	}
	const chunkSize = 512
	for i := 0; i < len(b64); i += chunkSize {
		end := min(i+chunkSize, len(b64))
		op := " >> "
		if i == 0 {
			op = " > "
		}
		cmds = append(cmds, "run bash echo -n '"+b64[i:end]+"'"+op+b64File)
	}
	cmds = append(
		cmds,
		"run bash base64 -d "+b64File+" > "+file,
		"run bash rm "+b64File,
		"crypto ca import "+req.ID+" pkcs12 bootflash:///"+req.ID+".pfx "+passphrase,
		"run bash rm "+file,
	)

	_, err = p.nxapi.Do(ctx, nxapi.NewRequest(cmds...).WithRollback(nxapi.Stop))
	if err != nil {
		return fmt.Errorf("failed to upload certificate via NX-API: %w", err)
	}

	logger.V(2).Info("Certificate upload completed")
	return nil
}

// installedCertSerial queries the device for the certificate installed under the
// given trustpoint and returns its serial number as an uppercase hex string.
// If the trustpoint does not exist or has no certificate, an error is returned.
func (p *Provider) installedCertSerial(ctx context.Context, trustpoint string) (string, error) {
	res, err := p.nxapi.Do(ctx, nxapi.NewRequest("show crypto ca certificates "+trustpoint))
	if err != nil {
		return "", err
	}
	if len(res) == 0 {
		return "", errors.New("empty response")
	}
	var body struct {
		Certificate struct {
			Cert string `json:"certificate"`
		} `json:"Certificate"`
	}
	if err := json.Unmarshal(res[0], &body); err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(body.Certificate.Cert, "\n") {
		if after, ok := strings.CutPrefix(line, "serial="); ok {
			return strings.ToUpper(strings.TrimSpace(after)), nil
		}
	}
	return "", errors.New("serial not found in certificate output")
}

func (p *Provider) DeleteCertificate(ctx context.Context, req *provider.DeleteCertificateRequest) error {
	tp := new(Trustpoint)
	tp.Name = req.ID

	kp := new(KeyPair)
	kp.Name = req.ID

	return p.client.Delete(ctx, tp, kp)
}

func (p *Provider) EnsureDNS(ctx context.Context, req *provider.EnsureDNSRequest) error {
	d := new(DNS)
	d.AdminSt = AdminStEnabled
	if req.DNS.Spec.AdminState == v1alpha1.AdminStateDown {
		d.AdminSt = AdminStDisabled
	}

	pf := new(DNSProf)
	pf.Name = DefaultVRFName
	pf.DomItems.Name = req.DNS.Spec.Domain
	for _, s := range req.DNS.Spec.Servers {
		prov := new(DNSProv)
		prov.Addr = s.Address
		prov.SrcIf = req.DNS.Spec.SourceInterfaceName
		if s.VrfName == "" {
			pf.ProvItems.ProviderList.Set(prov)
			continue
		}
		vrf, ok := pf.VrfItems.VrfList.Get(s.VrfName)
		if !ok {
			vrf = new(DNSVrf)
			vrf.Name = s.VrfName
		}
		vrf.ProvItems.ProviderList.Set(prov)
		pf.VrfItems.VrfList.Set(vrf)
	}
	d.ProfItems.ProfList.Set(pf)

	return p.client.Update(ctx, d)
}

func (p *Provider) DeleteDNS(ctx context.Context) error {
	d := new(DNS)
	return p.client.Delete(ctx, d)
}

func (p *Provider) EnsureEVPNInstance(ctx context.Context, req *provider.EVPNInstanceRequest) (err error) {
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	var cfg nxv1alpha1.EVPNInstanceConfig
	if req.ProviderConfig != nil {
		if err := req.ProviderConfig.Into(&cfg); err != nil {
			return err
		}
	}

	f := new(Feature)
	f.Name = "nvo"
	f.AdminSt = AdminStEnabled
	sb.Update(f)

	f2 := new(Feature)
	f2.Name = "vnsegment"
	f2.AdminSt = AdminStEnabled
	sb.Update(f2)

	if req.EVPNInstance.Spec.Type == v1alpha1.EVPNInstanceTypeBridged {
		v := new(VLAN)
		v.FabEncap = "vlan-" + strconv.FormatInt(int64(req.VLAN.Spec.ID), 10)
		if err := p.client.GetConfig(ctx, v); err != nil {
			return apistatus.NewFailedPreconditionError(
				fmt.Sprintf("evpn instance: VLAN %d must exist on the device before an EVPN instance can be realized: %v", req.VLAN.Spec.ID, err),
			)
		}

		vxlan := new(VXLAN)
		vxlan.AccEncap = "vxlan-" + strconv.FormatInt(int64(req.EVPNInstance.Spec.VNI), 10)
		vxlan.FabEncap = v.FabEncap
		sb.Update(vxlan)
	}

	vni := new(VNI)
	vni.Vni = req.EVPNInstance.Spec.VNI
	if req.EVPNInstance.Spec.MulticastGroupAddress != "" {
		vni.McastGroup = NewOption(req.EVPNInstance.Spec.MulticastGroupAddress)
	}
	switch {
	case req.EVPNInstance.Spec.SuppressARP == nil:
		vni.SuppressARP = suppressARPOff
	case *req.EVPNInstance.Spec.SuppressARP:
		vni.SuppressARP = suppressARPEnabled
	default:
		vni.SuppressARP = suppressARPDisabled
	}
	switch cfg.Spec.MultisiteIngressReplication {
	case nxv1alpha1.MultisiteIngReplEnabled:
		vni.MultisiteIngRepl = MultisiteIngReplEnable
	case nxv1alpha1.MultisiteIngReplEnabledOptimized:
		vni.MultisiteIngRepl = MultisiteIngReplEnableOptimized
	default:
		vni.MultisiteIngRepl = MultisiteIngReplDisable
	}
	sb.Update(vni)

	switch req.EVPNInstance.Spec.Type {
	case v1alpha1.EVPNInstanceTypeBridged:
		evi := new(BDEVI)
		evi.Encap = "vxlan-" + strconv.FormatInt(int64(req.EVPNInstance.Spec.VNI), 10)
		if req.EVPNInstance.Spec.RouteDistinguisher != "" {
			rd, err := RouteDistinguisher(req.EVPNInstance.Spec.RouteDistinguisher)
			if err != nil {
				return fmt.Errorf("evpn instance: invalid route distinguisher: %w", err)
			}
			evi.Rd = NewOption(rd)
		}
		imports := &RttEntry{Type: RttEntryTypeImport}
		exports := &RttEntry{Type: RttEntryTypeExport}
		targets := req.EVPNInstance.Spec.RouteTargets
		if len(targets) == 0 {
			// If no route targets are specified, use 'route-target:unknown:0:0' for both import and export.
			// This is equivalent to 'route-target both auto' on the command line.
			targets = append(targets, v1alpha1.EVPNRouteTarget{Action: v1alpha1.RouteTargetActionBoth})
		}
		for _, rt := range targets {
			s, err := RouteTarget(rt.Value)
			if err != nil {
				return fmt.Errorf("evpn instance: invalid import route target: %w", err)
			}
			r := &Rtt{Rtt: s}
			switch rt.Action {
			case v1alpha1.RouteTargetActionImport:
				imports.EntItems.RttEntryList.Set(r)
			case v1alpha1.RouteTargetActionExport:
				exports.EntItems.RttEntryList.Set(r)
			case v1alpha1.RouteTargetActionBoth:
				imports.EntItems.RttEntryList.Set(r)
				exports.EntItems.RttEntryList.Set(r)
			}
		}
		if imports.EntItems.RttEntryList.Len() > 0 {
			evi.RttpItems.RttPList.Set(imports)
		}
		if exports.EntItems.RttEntryList.Len() > 0 {
			evi.RttpItems.RttPList.Set(exports)
		}
		sb.Update(evi)

	case v1alpha1.EVPNInstanceTypeRouted:
		vni.AssociateVrfFlag = true
	}

	// Patch L3VNI/Encap on the VRF separately. This merges into the existing
	// VRF tree without replacing fields managed by EnsureVRF.
	if req.EVPNInstance.Spec.Type == v1alpha1.EVPNInstanceTypeRouted && req.VRF != nil {
		vrf := new(VRFEncap)
		vrf.Name = req.VRF.Spec.Name
		vrf.L3Vni = true
		vrf.Encap = NewOption("vxlan-" + strconv.FormatInt(int64(req.EVPNInstance.Spec.VNI), 10))
		sb.Patch(vrf)
	}

	return p.Do(ctx, sb)
}

func (p *Provider) DeleteEVPNInstance(ctx context.Context, req *provider.DeleteEVPNInstanceRequest) error {
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	// Clear L3VNI/Encap on the VRF if this is a Routed EVI and the VRF still exists.
	// If no VRF is passed in the request, assume it has already been deleted and skip this step.
	if req.EVPNInstance.Spec.Type == v1alpha1.EVPNInstanceTypeRouted && req.VRF != nil {
		vrf := new(VRFEncap)
		vrf.Name = req.VRF.Spec.Name
		vrf.L3Vni = false
		sb.Patch(vrf)
	}

	evi := new(BDEVI)
	evi.Encap = "vxlan-" + strconv.FormatInt(int64(req.EVPNInstance.Spec.VNI), 10)
	sb.Delete(evi)

	vni := new(VNI)
	vni.Vni = req.EVPNInstance.Spec.VNI
	sb.Delete(vni)

	if req.EVPNInstance.Spec.Type == v1alpha1.EVPNInstanceTypeBridged {
		bd := new(BDItems)
		if err := p.client.GetConfig(ctx, bd); err != nil && !errors.Is(err, gnmiext.ErrNil) {
			return err
		}

		if v := bd.GetByVXLAN(evi.Encap); v != nil {
			sb.Delete(v)
		}
	}

	return p.Do(ctx, sb)
}

// isPointToPoint reports whether the given IPv4 configuration represents a
// point-to-point link. It returns true if the interface is unnumbered or if it
// has a single address whose prefix indicates a point-to-point link.
func isPointToPoint(ipv4 *v1alpha1.InterfaceIPv4) bool {
	if ipv4 == nil {
		return false
	}
	if ipv4.Unnumbered != nil {
		return true
	}
	if len(ipv4.Addresses) == 1 {
		return ipv4.Addresses[0].IsPointToPoint()
	}
	return false
}

func (p *Provider) EnsureInterface(ctx context.Context, req *provider.EnsureInterfaceRequest) error { //nolint:gocyclo
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	name, err := ShortName(req.Interface.Spec.Name)
	if err != nil {
		return err
	}

	var cfg nxv1alpha1.InterfaceConfig
	if req.ProviderConfig != nil {
		if err := req.ProviderConfig.Into(&cfg); err != nil {
			return err
		}
	}

	vrf := DefaultVRFName
	if req.VRF != nil {
		vrf = req.VRF.Spec.Name
	}

	var addr *AddrItem
	var addrs gnmiext.List[string, *IntfAddr]
	if req.IPv4 != nil {
		addr = new(AddrItem)
		addr.ID = name
		addr.Vrf = vrf

		switch v := req.IPv4.(type) {
		case provider.IPv4AddressList:
			for i, p := range v {
				nth := IntfAddrTypePrimary
				if i > 0 {
					nth = IntfAddrTypeSecondary
				}
				ip := &IntfAddr{
					ID:   name,
					Vrf:  vrf,
					Addr: p.String(),
					Type: nth,
				}
				addrs.Set(ip)
			}

		case provider.IPv4Unnumbered:
			addr.Unnumbered, err = ShortName(v.SourceInterface)
			if err != nil {
				return fmt.Errorf("invalid unnumbered source interface name %q: %w", v.SourceInterface, err)
			}
		}
	}
	var ipv6Addr *AddrItem
	var ipv6Addrs gnmiext.List[string, *IntfAddr]
	if req.IPv6 != nil {
		ipv6Addr = new(AddrItem)
		ipv6Addr.ID = name
		ipv6Addr.Vrf = vrf
		ipv6Addr.Is6 = true
		// Always sent so that turning link-local-only off is reconciled, and so
		// the payload matches what the device reports back.
		ipv6Addr.UseLinkLocalAddr = AdminStDisabled

		switch v := req.IPv6.(type) {
		case provider.IPv6AddressList:
			// Unlike IPv4, IPv6 has no primary/secondary distinction: an
			// interface simply carries multiple equal addresses.
			for _, p := range v {
				ipv6Addrs.Set(&IntfAddr{
					ID:   name,
					Vrf:  vrf,
					Is6:  true,
					Addr: p.String(),
					Type: IntfAddrTypePrimary,
				})
			}

		case provider.IPv6LinkLocalOnly:
			ipv6Addr.UseLinkLocalAddr = AdminStEnabled
		}
	}

	current := new(AddrList)
	if err := p.client.GetConfig(ctx, current); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}
	for _, a := range current.GetAddrItemsByInterface(name) {
		if addr == nil || a.Vrf != vrf {
			sb.Delete(a)
		}
	}
	currentIPv6 := &AddrList{Is6: true}
	if err := p.client.GetConfig(ctx, currentIPv6); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}
	for _, a := range currentIPv6.GetAddrItemsByInterface(name) {
		if ipv6Addr == nil || a.Vrf != vrf {
			sb.Delete(a)
		}
	}

	// Whether a physical or aggregate interface ends up Layer3, in which case
	// NX-OS rejects any spanning tree configuration on it.
	var routed bool

	// The physical interface, which is patched once more at the end.
	var physIf *PhysIf

	switch req.Interface.Spec.Type {
	case v1alpha1.InterfaceTypePhysical:
		layer, err := p.systemDefaultLayer(ctx)
		if err != nil {
			return err
		}

		p := new(PhysIf)
		p.ID = name
		p.Reset(layer)
		if req.Interface.Spec.Description != "" {
			p.Descr = NewOption(req.Interface.Spec.Description)
		}
		if req.Interface.Spec.AdminState == v1alpha1.AdminStateUp {
			p.AdminSt = AdminStUp
		}
		p.UserCfgdFlags = UserFlagAdminState | UserFlagAdminLayer
		// TODO: If the interface is a member of a port-channel, do the following:
		// 1) If the mtu has been explicitly configured on the port-channel and matches the mtu on the physical interface, adopt the "admin_mtu" flag.
		// 2) If the mtu on the port-channel differs from the mtu on the physical interface, return an error.
		// 3) If the mtu has not been explicitly configured on the port-channel, do not adopt the "admin_mtu" flag.
		if req.Interface.Spec.MTU != 0 {
			p.MTU = req.Interface.Spec.MTU
			p.UserCfgdFlags |= UserFlagAdminMTU
		}

		if req.Interface.Spec.Ethernet != nil && req.Interface.Spec.Ethernet.FECMode != "" {
			switch req.Interface.Spec.Ethernet.FECMode {
			case v1alpha1.FECModeFC:
				p.FecMode = FecModeCL74
			case v1alpha1.FECModeRS528:
				p.FecMode = FecModeCL91
			case v1alpha1.FECModeDisabled:
				p.FecMode = FecModeOff
			default:
				return fmt.Errorf("unsupported FEC mode: %s", req.Interface.Spec.Ethernet.FECMode)
			}
		}

		// NX-OS copies the switchport configuration of a port-channel to its
		// members, so a member takes it from its parent instead of its own spec.
		switchport := req.Interface.Spec.Switchport
		if req.AggregateParent != nil {
			switchport = req.AggregateParent.Spec.Switchport
		}

		// If this Physical interface is a member of an L3 Aggregate (port-channel),
		// it must be Layer3 on NX-OS even though it has no IP address of its own.
		if req.IPv4 != nil || req.IPv6 != nil || (req.AggregateParent != nil && (req.AggregateParent.Spec.IPv4 != nil || req.AggregateParent.Spec.IPv6 != nil)) {
			p.Layer = Layer3
			p.RtvrfMbrItems = NewVrfMember(name, vrf)
			p.AccessVlan = string(AdjOperStUnknown)
			p.NativeVlan = string(AdjOperStUnknown)
		}

		if isPointToPoint(req.Interface.Spec.IPv4) || (req.AggregateParent != nil && isPointToPoint(req.AggregateParent.Spec.IPv4)) {
			p.Medium = MediumPointToPoint
		}

		// A switchport is Layer2 whatever the system default layer.
		var trunkVlans *TrunkVlans
		if switchport != nil {
			p.Layer = Layer2
			p.RtvrfMbrItems = nil
			p.AccessVlan = DefaultVLAN
			p.NativeVlan = DefaultVLAN
			switch switchport.Mode {
			case v1alpha1.SwitchportModeAccess:
				p.Mode = SwitchportModeAccess
				p.AccessVlan = fmt.Sprintf("vlan-%d", switchport.AccessVlan)
			case v1alpha1.SwitchportModeTrunk:
				p.Mode = SwitchportModeTrunk
				if switchport.NativeVlan != 0 {
					p.NativeVlan = fmt.Sprintf("vlan-%d", switchport.NativeVlan)
				}
				if switchport.AllowedVlansMode != v1alpha1.AllowedVlansModeUnmanaged {
					vlans := DefaultVLANRange
					if len(switchport.AllowedVlans) > 0 {
						vlans = Range(switchport.AllowedVlans)
					}
					trunkVlans = &TrunkVlans{IfName: name, Vlans: vlans}
				}
			default:
				return fmt.Errorf("invalid switchport mode: %s", switchport.Mode)
			}
		}
		routed = p.Layer == Layer3

		if cfg.Spec.BufferBoost != nil && !cfg.Spec.BufferBoost.Enabled {
			p.PhysExtdItems.BufferBoost = AdminStDisable
		}

		if cfg.Spec.EVPNMultihoming != nil && cfg.Spec.EVPNMultihoming.CoreTracking {
			p.ESICoreTrackingItems = &ESICoreTracking{CoreTracking: AdminStEnabled}
		}

		if err := p.Validate(); err != nil {
			return err
		}

		sb.Patch(p)
		if trunkVlans != nil {
			sb.Patch(trunkVlans)
		}
		physIf = p

	case v1alpha1.InterfaceTypeLoopback:
		lb := new(Loopback)
		lb.ID = name
		if req.Interface.Spec.Description != "" {
			lb.Descr = NewOption(req.Interface.Spec.Description)
		}
		lb.AdminSt = AdminStDown
		if req.Interface.Spec.AdminState == v1alpha1.AdminStateUp {
			lb.AdminSt = AdminStUp
		}
		lb.RtvrfMbrItems = NewVrfMember(name, vrf)
		sb.Patch(lb)

	case v1alpha1.InterfaceTypeAggregate:
		layer, err := p.systemDefaultLayer(ctx)
		if err != nil {
			return err
		}

		f := new(Feature)
		f.Name = "lacp"
		f.AdminSt = AdminStEnabled
		sb.Update(f)

		pcNum, err := strconv.Atoi(name[2:])
		if err != nil {
			return fmt.Errorf("iface: invalid port-channel number in name %q: %w", name, err)
		}
		if pcNum < 1 || pcNum > 4096 {
			return errors.New("iface: port-channel number must be between 1 and 4096")
		}

		pc := new(PortChannel)
		pc.ID = name
		if req.Interface.Spec.Description != "" {
			pc.Descr = NewOption(req.Interface.Spec.Description)
		}
		pc.AdminSt = AdminStDown
		if req.Interface.Spec.AdminState == v1alpha1.AdminStateUp {
			pc.AdminSt = AdminStUp
		}
		pc.Layer = Layer2
		pc.Mode = SwitchportModeAccess
		pc.Medium = MediumBroadcast
		pc.AccessVlan = DefaultVLAN
		pc.NativeVlan = DefaultVLAN
		pc.UserCfgdFlags = UserFlagAdminState | UserFlagAdminLayer
		pc.AggrExtdItems.BufferBoost = AdminStEnable

		pc.MTU = DefaultMTU
		if req.Interface.Spec.MTU != 0 {
			pc.MTU = req.Interface.Spec.MTU
			pc.UserCfgdFlags |= UserFlagAdminMTU
		}

		// Like a physical interface, a port-channel with neither IP nor switchport
		// configuration keeps the system default layer. Its members do the same.
		if req.IPv4 != nil || req.IPv6 != nil || (layer == Layer3 && req.Interface.Spec.Switchport == nil) {
			pc.Layer = Layer3
			pc.RtvrfMbrItems = NewVrfMember(name, vrf)
			pc.AccessVlan = "unknown"
			pc.NativeVlan = "unknown"
		}
		routed = pc.Layer == Layer3

		if isPointToPoint(req.Interface.Spec.IPv4) {
			pc.Medium = MediumPointToPoint
		}

		pc.PcMode = PortChannelModeActive
		switch m := req.Interface.Spec.Aggregation.ControlProtocol.Mode; m {
		case v1alpha1.LACPModeActive:
			pc.PcMode = PortChannelModeActive
		case v1alpha1.LACPModePassive:
			pc.PcMode = PortChannelModePassive
		case v1alpha1.LACPModeStatic:
			pc.PcMode = PortChannelModeOn
			if cfg.Spec.LACP != nil {
				return apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
					Field:       "providerConfig.lacp",
					Description: "spec.lacp is not compatible with aggregation mode Static",
				})
			}
		default:
			return fmt.Errorf("iface: unknown LACP mode: %s", m)
		}

		var trunkVlans *TrunkVlans
		if req.Interface.Spec.Switchport != nil {
			switch req.Interface.Spec.Switchport.Mode {
			case v1alpha1.SwitchportModeAccess:
				pc.Mode = SwitchportModeAccess
				pc.AccessVlan = fmt.Sprintf("vlan-%d", req.Interface.Spec.Switchport.AccessVlan)
			case v1alpha1.SwitchportModeTrunk:
				pc.Mode = SwitchportModeTrunk
				if req.Interface.Spec.Switchport.NativeVlan != 0 {
					pc.NativeVlan = fmt.Sprintf("vlan-%d", req.Interface.Spec.Switchport.NativeVlan)
				}
				if req.Interface.Spec.Switchport.AllowedVlansMode != v1alpha1.AllowedVlansModeUnmanaged {
					vlans := DefaultVLANRange
					if len(req.Interface.Spec.Switchport.AllowedVlans) > 0 {
						vlans = Range(req.Interface.Spec.Switchport.AllowedVlans)
					}
					trunkVlans = &TrunkVlans{IfName: name, Vlans: vlans}
				}
			default:
				return fmt.Errorf("invalid switchport mode: %s", req.Interface.Spec.Switchport.Mode)
			}
		}

		if cfg.Spec.BufferBoost != nil && !cfg.Spec.BufferBoost.Enabled {
			pc.AggrExtdItems.BufferBoost = AdminStDisable
		}

		pc.VPCConvergence = AdminStDisable
		pc.SuspIndividual = AdminStEnable
		if cfg.Spec.LACP != nil {
			if cfg.Spec.LACP.VPCConvergence != nil && *cfg.Spec.LACP.VPCConvergence {
				pc.VPCConvergence = AdminStEnable
			}
			if cfg.Spec.LACP.SuspendIndividual != nil && !*cfg.Spec.LACP.SuspendIndividual {
				pc.SuspIndividual = AdminStDisable
			}
		}

		sb.Patch(pc)
		if trunkVlans != nil {
			sb.Patch(trunkVlans)
		}

		// Commit the port-channel and its trunk VLANs before binding members.
		// NX-OS validates the member bind against the DME, which rejects a
		// member whose allowed-VLAN list does not yet match the port-channel's.
		// The trunk VLANs and the member bind are subpaths of the port-channel
		// but not the same path, and the gNMI spec (§3.4) only guarantees
		// in-order application for repeats of the same path, leaving ordering
		// across distinct subpaths within one Set RPC unspecified: the DME may
		// not yet contain the trunk VLANs when the member is validated. A
		// transaction's scope is a single SetRequest (§3.4.3), so recreate sb to
		// send the member binds as a separate, subsequent transaction.
		if err := p.client.Do(ctx, sb); err != nil {
			return err
		}

		// Reset the shared builder so the member binds commit via the final
		// Do as a separate, subsequent transaction (see comment above).
		sb = new(gnmiext.SetBuilder).Limit(maxSetOperations)

		var members gnmiext.List[string, *PortChannelMember]
		for _, member := range req.Members {
			n, err := ShortNamePhysicalInterface(member.Spec.Name)
			if err != nil {
				return err
			}
			m := NewPortChannelMember(n)
			m.PortChannelID = name
			members.Set(m)
		}

		// Patch desired entries and delete stale ones because parent patches only merge lists.
		current := &PortChannelMemberItems{ID: name}
		if err := p.client.GetConfig(ctx, current); err != nil && !errors.Is(err, gnmiext.ErrNil) {
			return err
		}
		for _, m := range members {
			sb.Patch(m)
		}
		for _, m := range current.RsMbrIfsList {
			if _, ok := members.Get(m.Key()); !ok {
				// Restore the parent key required to build the delete XPath.
				m.PortChannelID = name
				sb.Delete(m)
			}
		}

		v := new(VPCIfItems)
		if err := p.client.GetConfig(ctx, v); err != nil && !errors.Is(err, gnmiext.ErrNil) {
			return err
		}

		// Delete the existing VPC interface entry if the MultiChassisID has changed or got removed.
		if vpc := v.GetListItemByInterface(name); vpc != nil {
			if req.MultiChassisID == nil || int(*req.MultiChassisID) != vpc.ID {
				sb.Delete(vpc)
			}
		}

		if req.MultiChassisID != nil {
			v := new(VPCIf)
			v.ID = int(*req.MultiChassisID)
			v.SetPortChannel(name)
			sb.Patch(v)
		}

	case v1alpha1.InterfaceTypeRoutedVLAN:
		f := new(Feature)
		f.Name = "ifvlan"
		f.AdminSt = AdminStEnabled
		sb.Update(f)

		svi := new(SwitchVirtualInterface)
		svi.ID = name
		svi.Descr = req.Interface.Spec.Description
		svi.AdminSt = AdminStDown
		if req.Interface.Spec.AdminState == v1alpha1.AdminStateUp {
			svi.AdminSt = AdminStUp
		}
		svi.Medium = SVIMediumBroadcast
		svi.MTU = DefaultMTU
		if req.Interface.Spec.MTU != 0 {
			svi.MTU = req.Interface.Spec.MTU
		}
		svi.VlanID = req.VLAN.Spec.ID
		svi.RtvrfMbrItems = NewVrfMember(name, vrf)
		sb.Patch(svi)

		fwif := new(FabricFwdIf)
		fwif.ID = name

		switch {
		case req.Interface.Spec.IPv4 != nil && req.Interface.Spec.IPv4.AnycastGateway:
			var mac FabricFwdAnycastMAC
			if err := p.client.GetConfig(ctx, &mac); err != nil {
				if errors.Is(err, gnmiext.ErrNil) {
					return errors.New("anycast gateway: no anycast MAC address configured on device")
				}
				return err
			}

			fwif.AdminSt = AdminStEnabled
			fwif.Mode = FwdModeAnycastGateway
			sb.Patch(fwif)
		default:
			sb.Delete(fwif)
		}
	case v1alpha1.InterfaceTypeSubinterface:
		s := new(EncapRoutedInterface)
		s.ID = name

		if req.Interface.Spec.Description != "" {
			s.Descr = NewOption(req.Interface.Spec.Description)
		}

		s.AdminSt = AdminStDown
		if req.Interface.Spec.AdminState == v1alpha1.AdminStateUp {
			s.AdminSt = AdminStUp
		}

		s.MTUInherit = true
		s.MTU = DefaultMTU
		if req.Interface.Spec.MTU != 0 {
			s.MTU = req.Interface.Spec.MTU
			s.MTUInherit = false
		}

		var encap string
		switch req.Interface.Spec.Encapsulation.Type {
		case v1alpha1.EncapsulationTypeDot1Q:
			encap = "vlan-" + strconv.FormatInt(int64(req.Interface.Spec.Encapsulation.Tag), 10)
		default:
			return fmt.Errorf("unsupported encapsulation type: %s", req.Interface.Spec.Encapsulation.Type)
		}
		s.Encap = encap

		if req.IPv4 != nil || req.IPv6 != nil {
			s.RtvrfMbrItems = NewVrfMember(name, vrf)
		}

		s.Medium = MediumBroadcast
		if isPointToPoint(req.Interface.Spec.IPv4) {
			s.Medium = MediumPointToPoint
		}

		sb.Patch(s)

	default:
		return apistatus.NewUnsupportedFieldError(apistatus.FieldViolation{
			Field:       "spec.type",
			Description: fmt.Sprintf("unsupported interface type: %s", req.Interface.Spec.Type),
		})
	}

	if (req.Interface.Spec.Type == v1alpha1.InterfaceTypePhysical || req.Interface.Spec.Type == v1alpha1.InterfaceTypeAggregate) && !routed {
		stp := new(SpanningTree)
		stp.Default()
		stp.IfName = name
		if cfg.Spec.SpanningTree != nil {
			switch cfg.Spec.SpanningTree.PortType {
			case nxv1alpha1.SpanningTreePortTypeNormal:
				stp.Mode = SpanningTreeModeDefault
			case nxv1alpha1.SpanningTreePortTypeEdge:
				stp.Mode = SpanningTreeModeEdge
			case nxv1alpha1.SpanningTreePortTypeNetwork:
				stp.Mode = SpanningTreeModeNetwork
			case nxv1alpha1.SpanningTreePortTypeTrunk:
				stp.Mode = SpanningTreeModeTrunk
			}
			if cfg.Spec.SpanningTree.BPDUFilter != nil {
				stp.BPDUfilter = BPDUStateDisable
				if *cfg.Spec.SpanningTree.BPDUFilter {
					stp.BPDUfilter = BPDUStateEnable
				}
			}
			if cfg.Spec.SpanningTree.BPDUGuard != nil {
				stp.BPDUGuard = BPDUStateDisable
				if *cfg.Spec.SpanningTree.BPDUGuard {
					stp.BPDUGuard = BPDUStateEnable
				}
			}
		}
		sb.Patch(stp)
	}

	// Add the address items last, as they depend on the interface being created first.
	if addr != nil {
		sb.Patch(addr)
		for _, a := range addrs {
			sb.Patch(a)
		}
		// Patch desired entries and delete stale ones because parent patches only merge lists.
		currentAddrs := &IntfAddrItems{ID: name, Vrf: vrf}
		if err := p.client.GetConfig(ctx, currentAddrs); err != nil && !errors.Is(err, gnmiext.ErrNil) {
			return err
		}
		for _, a := range currentAddrs.AddrList {
			if _, ok := addrs.Get(a.Key()); !ok {
				// Restore parent keys required to build the delete XPath.
				a.ID = name
				a.Vrf = vrf
				sb.Delete(a)
			}
		}
	}
	if ipv6Addr != nil {
		sb.Patch(ipv6Addr)
		for _, a := range ipv6Addrs {
			sb.Patch(a)
		}
		// Patch desired entries and delete stale ones because parent patches only merge lists.
		currentIPv6Addrs := &IntfAddrItems{ID: name, Vrf: vrf, Is6: true}
		if err := p.client.GetConfig(ctx, currentIPv6Addrs); err != nil && !errors.Is(err, gnmiext.ErrNil) {
			return err
		}
		for _, a := range currentIPv6Addrs.AddrList {
			if _, ok := ipv6Addrs.Get(a.Key()); !ok {
				// Restore parent keys required to build the delete XPath.
				a.ID = name
				a.Vrf = vrf
				a.Is6 = true
				sb.Delete(a)
			}
		}
	}

	// Neighbor Discovery is owned wherever the interface carries IPv6
	// configuration: settings the provider config leaves out, and every setting
	// where there is no provider config at all, are reset to the platform
	// default. DeleteInterface removes the object.
	if ipv6Addr != nil {
		nd := &NDIf{
			ID:         name,
			Vrf:        vrf,
			Ctrl:       NDCtrlDefault,
			RaIntvl:    NDRAIntervalDefault,
			RaIntvlMin: NDRAIntervalMinDefault,
		}
		if cfg.Spec.IPv6 != nil {
			if cfg.Spec.IPv6.SuppressRouterAdvertisement {
				nd.Ctrl |= NDCtrlSuppressRA
			}
			if d := cfg.Spec.IPv6.RouterAdvertisementInterval; d != nil {
				if d.Duration%time.Second != 0 || d.Duration < 4*time.Second || d.Duration > 30*time.Minute {
					return apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
						Field:       "spec.ipv6.routerAdvertisementInterval",
						Description: fmt.Sprintf("router advertisement interval %s must be between 4s and 30m in whole seconds", d.Duration),
					})
				}
				nd.SetRAInterval(int64(d.Duration / time.Second))
			}
		}
		sb.Patch(nd)
	}

	switch {
	case req.Interface.Spec.BFD != nil && req.Interface.Spec.BFD.Enabled:
		f := new(Feature)
		f.Name = featureBFD
		f.AdminSt = AdminStEnabled
		sb.Update(f)

		// Disable ICMP redirect messages on BFD-enabled interfaces.
		// See: https://www.cisco.com/c/en/us/td/docs/dcn/nx-os/nexus9000/106x/configuration/interfaces/cisco-nexus-9000-series-nx-os-interfaces-configuration-guide-release-106x/b-cisco-nexus-9000-nx-os-interfaces-configuration-guide-93x_chapter_01111.html
		icmp := new(ICMPIf)
		icmp.ID = name
		icmp.Ctrl = "port-unreachable"
		sb.Patch(icmp)

		bfd := new(BFD)
		bfd.ID = name
		bfd.AdminSt = AdminStEnabled
		bfd.IfkaItems.MinTxIntvlMs = 50
		if req.Interface.Spec.BFD.DesiredMinimumTxInterval != nil {
			bfd.IfkaItems.MinTxIntvlMs = req.Interface.Spec.BFD.DesiredMinimumTxInterval.Milliseconds()
		}
		bfd.IfkaItems.MinRxIntvlMs = 50
		if req.Interface.Spec.BFD.RequiredMinimumReceive != nil {
			bfd.IfkaItems.MinRxIntvlMs = req.Interface.Spec.BFD.RequiredMinimumReceive.Milliseconds()
		}
		bfd.IfkaItems.DetectMult = 3
		if req.Interface.Spec.BFD.DetectionMultiplier != nil {
			bfd.IfkaItems.DetectMult = *req.Interface.Spec.BFD.DetectionMultiplier
		}
		if err := bfd.Validate(); err != nil {
			return err
		}
		sb.Patch(bfd)

	case req.Interface.Spec.BFD != nil && !req.Interface.Spec.BFD.Enabled:
		f := new(Feature)
		f.Name = featureBFD
		f.AdminSt = AdminStEnabled
		sb.Update(f)

		bfd := new(BFD)
		bfd.ID = name
		bfd.AdminSt = AdminStDisabled
		sb.Patch(bfd)

	default:
		// BFD not specified — clean up any leftover BFD config on the interface.
		// The delete is a no-op if the BFD feature is not activated on the device.
		bfd := new(BFD)
		bfd.ID = name
		sb.Delete(bfd)
	}

	// Reset ICMP redirect defaults when BFD is not enabled (either explicitly disabled or not specified).
	if req.Interface.Spec.BFD == nil || !req.Interface.Spec.BFD.Enabled {
		icmp := new(ICMPIf)
		icmp.ID = name
		switch req.Interface.Spec.Type {
		case v1alpha1.InterfaceTypePhysical, v1alpha1.InterfaceTypeAggregate, v1alpha1.InterfaceTypeSubinterface:
			sb.Delete(icmp)
		case v1alpha1.InterfaceTypeLoopback:
			icmp.Ctrl = "port-unreachable,redirect"
			sb.Patch(icmp)
		case v1alpha1.InterfaceTypeRoutedVLAN:
			icmp.Ctrl = "port-unreachable"
			sb.Patch(icmp)
		}
	}

	// Interface-level EVPN multihoming core-tracking requires nv overlay evpn,
	// feature nv overlay, and global evpn multihoming to be committed before the
	// interface update.
	if physIf != nil && physIf.ESICoreTrackingItems != nil {
		mh := new(gnmiext.SetBuilder).Limit(maxSetOperations)

		f1 := new(Feature)
		f1.Name = FeatureEVPN
		f1.AdminSt = AdminStEnabled
		mh.Update(f1)

		f2 := new(Feature)
		f2.Name = FeatureNVO
		f2.AdminSt = AdminStEnabled
		mh.Update(f2)

		m := new(MultihomingState)
		m.State = AdminStEnabled
		mh.Patch(m)

		if err := p.Do(ctx, mh); err != nil {
			return err
		}
	}

	if err := p.Do(ctx, sb); err != nil {
		return err
	}

	// NX-OS resets the MTU of a physical interface whose layer it changes, even
	// when the same request sets the MTU. Patching the interface again restores
	// it, and writes nothing when there was no such reset.
	if physIf != nil {
		return p.client.Do(ctx, new(gnmiext.SetBuilder).Patch(physIf))
	}
	return nil
}

// systemDefaultLayer returns the layer of an unconfigured physical interface on
// the device. A device that does not report it is treated as Layer2, the DME's
// own default.
func (p *Provider) systemDefaultLayer(ctx context.Context) (Layer, error) {
	layer := new(SystemDefaultLayer)
	if err := p.client.GetConfig(ctx, layer); err != nil {
		if errors.Is(err, gnmiext.ErrNil) {
			return Layer2, nil
		}
		return "", err
	}
	return Layer(*layer), nil
}

func (p *Provider) DeleteInterface(ctx context.Context, req *provider.DeleteInterfaceRequest) error {
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	name, err := ShortName(req.Interface.Spec.Name)
	if err != nil {
		return err
	}

	addrs := new(AddrList)
	if err := p.client.GetConfig(ctx, addrs); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}
	for _, addr := range addrs.GetAddrItemsByInterface(name) {
		sb.Delete(addr)
	}

	ipv6Addrs := &AddrList{Is6: true}
	if err := p.client.GetConfig(ctx, ipv6Addrs); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}
	for _, addr := range ipv6Addrs.GetAddrItemsByInterface(name) {
		sb.Delete(addr)
	}

	nds := new(NDList)
	if err := p.client.GetConfig(ctx, nds); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}
	if nd := nds.GetNDIfByInterface(name); nd != nil {
		sb.Delete(nd)
	}

	bfd := new(BFD)
	bfd.ID = name
	sb.Delete(bfd)
	if req.Interface.Spec.Type == v1alpha1.InterfaceTypePhysical || req.Interface.Spec.Type == v1alpha1.InterfaceTypeAggregate {
		stp := &SpanningTree{IfName: name}
		if err = p.client.GetConfig(ctx, stp); err == nil {
			sb.Delete(stp)
		}
	}

	switch req.Interface.Spec.Type {
	case v1alpha1.InterfaceTypePhysical:
		layer, err := p.systemDefaultLayer(ctx)
		if err != nil {
			return err
		}

		// NX-OS cannot delete a physical interface, so reset it to an unconfigured
		// one. That is not the DME default a Delete would write, but depends on
		// the system default layer.
		i := new(PhysIf)
		i.ID = name
		i.Reset(layer)
		sb.Update(i)
		sb.Patch(&TrunkVlans{IfName: name, Vlans: DefaultVLANRange})

		icmp := new(ICMPIf)
		icmp.ID = name
		sb.Delete(icmp)

	case v1alpha1.InterfaceTypeLoopback:
		lb := new(Loopback)
		lb.ID = name
		sb.Delete(lb)

	case v1alpha1.InterfaceTypeAggregate:
		pc := new(PortChannel)
		pc.ID = name
		sb.Delete(pc)

		v := new(VPCIfItems)
		if err := p.client.GetConfig(ctx, v); err != nil && !errors.Is(err, gnmiext.ErrNil) {
			return err
		}

		// Make sure to delete any associated VPC interface.
		if vpc := v.GetListItemByInterface(name); vpc != nil {
			sb.Delete(vpc)
		}

	case v1alpha1.InterfaceTypeRoutedVLAN:
		icmp := new(ICMPIf)
		icmp.ID = name
		sb.Delete(icmp)

		svi := new(SwitchVirtualInterface)
		svi.ID = name
		sb.Delete(svi)
	case v1alpha1.InterfaceTypeSubinterface:
		s := new(EncapRoutedInterface)
		s.ID = name
		sb.Delete(s)
	default:
		return apistatus.NewUnsupportedFieldError(apistatus.FieldViolation{
			Field:       "spec.type",
			Description: fmt.Sprintf("unsupported interface type: %s", req.Interface.Spec.Type),
		})
	}

	return p.Do(ctx, sb)
}

func (p *Provider) GetInterfaceStatus(ctx context.Context, req *provider.InterfaceRequest) (provider.InterfaceStatus, error) {
	name, err := ShortName(req.Interface.Spec.Name)
	if err != nil {
		return provider.InterfaceStatus{}, err
	}

	var (
		operSt          OperSt
		operMsg         string
		lldpAdjacencies []provider.LLDPAdjacency
	)
	switch req.Interface.Spec.Type {
	case v1alpha1.InterfaceTypePhysical:
		phys := new(PhysIfOperItems)
		phys.ID = name
		lldpAdj := new(LLDPAdjacencyItems)
		lldpAdj.ID = name
		if err := p.client.GetState(ctx, phys, lldpAdj); err != nil && !errors.Is(err, gnmiext.ErrNil) {
			return provider.InterfaceStatus{}, err
		}
		operSt = phys.OperSt
		operMsg = phys.OperStQual

		lldpAdjacencies = make([]provider.LLDPAdjacency, 0, len(lldpAdj.AdjItems.AdjEpList))
		for _, adj := range lldpAdj.AdjItems.AdjEpList {
			neighbor := provider.LLDPAdjacency{
				ChassisID:       adj.ChassisIDV,
				ChassisIDType:   adj.ChassisIDT,
				PortID:          adj.PortIDV,
				PortIDType:      adj.PortIDT,
				PortDescription: adj.PortDesc,
				SysName:         adj.SysName,
				SysDescription:  adj.SysDesc,
				TTL:             time.Duration(adj.TTL) * time.Second,
			}
			lldpAdjacencies = append(lldpAdjacencies, neighbor)
		}

	case v1alpha1.InterfaceTypeLoopback:
		lb := new(LoopbackOperItems)
		lb.ID = name
		if err := p.client.GetState(ctx, lb); err != nil && !errors.Is(err, gnmiext.ErrNil) {
			return provider.InterfaceStatus{}, err
		}
		operSt = lb.OperSt
		operMsg = lb.OperStQual

	case v1alpha1.InterfaceTypeAggregate:
		pc := new(PortChannelOperItems)
		pc.ID = name
		if err := p.client.GetState(ctx, pc); err != nil && !errors.Is(err, gnmiext.ErrNil) {
			return provider.InterfaceStatus{}, err
		}
		operSt = pc.OperSt
		operMsg = pc.OperStQual

	case v1alpha1.InterfaceTypeRoutedVLAN:
		svi := new(SwitchVirtualInterfaceOperItems)
		svi.ID = name
		if err := p.client.GetState(ctx, svi); err != nil && !errors.Is(err, gnmiext.ErrNil) {
			return provider.InterfaceStatus{}, err
		}
		operSt = svi.OperSt
		operMsg = svi.OperStQual

	case v1alpha1.InterfaceTypeSubinterface:
		s := new(EncapRoutedInterfaceOperItems)
		s.ID = name
		if err := p.client.GetState(ctx, s); err != nil && !errors.Is(err, gnmiext.ErrNil) {
			return provider.InterfaceStatus{}, err
		}
		operSt = s.OperSt
		operMsg = s.OperStQual

	default:
		return provider.InterfaceStatus{}, apistatus.NewUnsupportedFieldError(apistatus.FieldViolation{
			Field:       "spec.type",
			Description: fmt.Sprintf("unsupported interface type: %s", req.Interface.Spec.Type),
		})
	}

	// When an interface is operationally up, the operational message will be "none".
	// In this case, we return an empty string for the operational message to avoid confusion.
	const operMsgNone = "none"
	if operSt == OperStUp && operMsg == operMsgNone {
		operMsg = ""
	}

	status := provider.InterfaceStatus{
		OperStatus:      operSt == OperStUp,
		OperMessage:     operMsg,
		LLDPAdjacencies: lldpAdjacencies,
	}

	return status, nil
}

func (p *Provider) InterfaceNameEqual(_ context.Context, a, b string) (bool, error) {
	shortA, err := ShortName(a)
	if err != nil {
		return false, fmt.Errorf("invalid interface name: %w", err)
	}
	shortB, err := ShortName(b)
	if err != nil {
		return false, fmt.Errorf("invalid interface name: %w", err)
	}
	return shortA == shortB, nil
}

func (p *Provider) LoopbackInterfaceName(id int) (string, error) {
	return fmt.Sprintf("Loopback%d", id), nil
}

var ErrInterfaceNotFound = errors.New("one or more interfaces do not exist")

func (p *Provider) EnsureInterfacesExist(ctx context.Context, interfaces []*v1alpha1.Interface) (names []string, err error) {
	names = make([]string, 0, len(interfaces))
	for _, iface := range interfaces {
		name, err := ShortName(iface.Spec.Name)
		if err != nil {
			return nil, err
		}
		names = append(names, name)
	}

	exists, err := Exists(ctx, p.client, names...)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrInterfaceNotFound
	}
	return names, nil
}

func (p *Provider) EnsureISIS(ctx context.Context, req *provider.EnsureISISRequest) error {
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	f := new(Feature)
	f.Name = "isis"
	f.AdminSt = AdminStEnabled
	sb.Update(f)

	if slices.ContainsFunc(req.Interfaces, func(intf *v1alpha1.Interface) bool {
		return intf.Spec.BFD != nil && intf.Spec.BFD.Enabled
	}) {
		f := new(Feature)
		f.Name = featureBFD
		f.AdminSt = AdminStEnabled
		sb.Update(f)
	}

	i := new(ISIS)
	i.AdminSt = AdminStEnabled
	if req.ISIS.Spec.AdminState == v1alpha1.AdminStateDown {
		i.AdminSt = AdminStDisabled
	}
	i.Name = req.ISIS.Spec.Instance

	dom := new(ISISDom)
	dom.Name = DefaultVRFName
	dom.Net = req.ISIS.Spec.NetworkEntityTitle
	dom.IsType = ISISLevelFrom(req.ISIS.Spec.Type)
	dom.PassiveDflt = dom.IsType
	i.DomItems.DomList.Set(dom)

	switch req.ISIS.Spec.OverloadBit {
	case v1alpha1.OverloadBitNever:
	case v1alpha1.OverloadBitAlways:
	case v1alpha1.OverloadBitOnStartup:
		dom.OverloadItems.AdminSt = "bootup"
		dom.OverloadItems.BgpAsNumStr = string(AdjChangeLogLevelNone)
		dom.OverloadItems.StartupTime = 61 // seconds
		dom.OverloadItems.Suppress = ""
	}

	var ipv4, ipv6 bool
	for _, af := range req.ISIS.Spec.AddressFamilies {
		item := new(ISISDomAf)
		switch af {
		case v1alpha1.AddressFamilyIPv4Unicast:
			item.Type = ISISAfIPv4Unicast
			ipv4 = true
		case v1alpha1.AddressFamilyIPv6Unicast:
			item.Type = ISISAfIPv6Unicast
			ipv6 = true
		}
		dom.AfItems.DomAfList.Set(item)
	}

	if len(req.Interfaces) > 0 {
		interfaceNames, err := p.EnsureInterfacesExist(ctx, req.Interfaces)
		if err != nil {
			return err
		}

		// prevent bounds check in for the range loop below
		// [Bounds Check Elimination]: https://go101.org/optimizations/5-bce.html
		_ = req.Interfaces[len(interfaceNames)-1]

		for i, iface := range req.Interfaces {
			intf := new(ISISInterface)
			intf.ID = interfaceNames[i]
			intf.NetworkTypeP2P = AdminStOff
			if iface.Spec.Type == v1alpha1.InterfaceTypePhysical {
				intf.NetworkTypeP2P = AdminStOn
			}
			if ipv4 {
				intf.V4Enable = true
				intf.V4Bfd = "inheritVrf"
				if iface.Spec.BFD != nil && iface.Spec.BFD.Enabled {
					intf.V4Bfd = string(PassiveControlEnabled)
				}
			}
			if ipv6 {
				intf.V6Enable = true
				intf.V6Bfd = "inheritVrf"
				if iface.Spec.BFD != nil && iface.Spec.BFD.Enabled {
					intf.V6Bfd = string(PassiveControlEnabled)
				}
			}
			dom.IfItems.IfList.Set(intf)
		}
	}
	sb.Update(i)

	return p.Do(ctx, sb)
}

func (p *Provider) DeleteISIS(ctx context.Context, req *provider.DeleteISISRequest) error {
	i := new(ISIS)
	i.Name = req.ISIS.Spec.Instance
	return p.client.Delete(ctx, i)
}

func (p *Provider) EnsureManagementAccess(ctx context.Context, req *provider.EnsureManagementAccessRequest) error {
	if req.ManagementAccess.Spec.GRPC.ServerName != "" {
		return apistatus.NewUnsupportedFieldError(apistatus.FieldViolation{
			Field:       "spec.grpc.serverName",
			Description: "serverName is not configurable on Cisco NX-OS devices",
		})
	}
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	gf := new(Feature)
	gf.Name = "grpc"
	gf.AdminSt = AdminStEnabled
	if !req.ManagementAccess.Spec.GRPC.Enabled {
		return errors.New("management access: gRPC must be enabled")
	}
	sb.Update(gf)

	sf := new(Feature)
	sf.Name = "ssh"
	sf.AdminSt = AdminStDisabled
	if req.ManagementAccess.Spec.SSH.Enabled {
		sf.AdminSt = AdminStEnabled
	}
	sb.Update(sf)

	g := new(GRPC)
	g.Port = req.ManagementAccess.Spec.GRPC.Port
	g.UseVrf = DefaultVRFName
	if g.UseVrf != "" {
		g.UseVrf = req.ManagementAccess.Spec.GRPC.VrfName
	}
	if req.ManagementAccess.Spec.GRPC.CertificateID != "" {
		g.Cert = NewOption(req.ManagementAccess.Spec.GRPC.CertificateID)
	}
	if err := g.Validate(); err != nil {
		return err
	}
	sb.Patch(g)

	gn := new(GNMI)
	gn.MaxCalls = req.ManagementAccess.Spec.GRPC.GNMI.MaxConcurrentCall
	gn.KeepAliveTimeout = int(req.ManagementAccess.Spec.GRPC.GNMI.KeepAliveTimeout.Seconds())
	if err := gn.Validate(); err != nil {
		return err
	}
	sb.Patch(gn)

	vty := new(VTY)
	vty.SsLmtItems.SesLmt = req.ManagementAccess.Spec.SSH.SessionLimit
	vty.ExecTmeoutItems.Timeout = int(req.ManagementAccess.Spec.SSH.Timeout.Minutes())
	if err := vty.Validate(); err != nil {
		return err
	}
	sb.Patch(vty)

	var cfg nxv1alpha1.ManagementAccessConfig
	if req.ProviderConfig != nil {
		if err := req.ProviderConfig.Into(&cfg); err != nil {
			return err
		}
	}

	con := new(Console)
	con.Timeout = int(cfg.Spec.Console.Timeout.Minutes())
	if err := con.Validate(); err != nil {
		return err
	}
	sb.Patch(con)

	acl := new(VTYAccessClass)
	acl.Name = cfg.Spec.SSH.AccessControlListName

	if acl.Name == "" {
		sb.Delete(acl)
	} else {
		sb.Patch(acl)
	}

	return p.Do(ctx, sb)
}

func (p *Provider) DeleteManagementAccess(ctx context.Context, _ *provider.DeleteManagementAccessRequest) error {
	return p.client.Delete(
		ctx,
		new(GRPC),
		new(GNMI),
		new(VTY),
		new(Console),
		new(VTYAccessClass),
	)
}

type NTPConfig struct {
	Log struct {
		Enable bool `json:"enable"`
	} `json:"log"`
}

func (p *Provider) EnsureNTP(ctx context.Context, req *provider.EnsureNTPRequest) error {
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	f := new(Feature)
	f.Name = "ntpd"
	f.AdminSt = AdminStEnabled
	sb.Update(f)

	var cfg NTPConfig
	if req.ProviderConfig != nil {
		if err := req.ProviderConfig.Into(&cfg); err != nil {
			return err
		}
	}

	n := new(NTP)
	n.AdminSt = AdminStEnabled
	if req.NTP.Spec.AdminState == v1alpha1.AdminStateDown {
		n.AdminSt = AdminStDisabled
	}
	n.Logging = AdminStDisabled
	if cfg.Log.Enable {
		n.Logging = AdminStEnabled
	}
	for _, s := range req.NTP.Spec.Servers {
		prov := new(NTPProvider)
		prov.KeyID = 0
		prov.MaxPoll = 6
		prov.MinPoll = 4
		prov.Name = s.Address
		prov.Preferred = s.Prefer
		prov.ProvT = ProvTypeServer
		prov.Vrf = DefaultVRFName
		if s.VrfName != "" {
			prov.Vrf = s.VrfName
		}
		n.ProvItems.NtpProviderList.Set(prov)
	}
	n.SrcIfItems.SrcIf = req.NTP.Spec.SourceInterfaceName
	sb.Update(n)

	return p.Do(ctx, sb)
}

func (p *Provider) DeleteNTP(ctx context.Context) error {
	n := new(NTP)

	f := new(Feature)
	f.Name = "ntpd"

	return p.client.Delete(ctx, n, f)
}

type OSPFConfig struct {
	// PropagateDefaultRoute is equivalent to the CLI command `default-information originate`
	PropagateDefaultRoute *bool
	// RedistributionConfigs is a list of redistribution configurations for the OSPF process.
	RedistributionConfigs []RedistributionConfig
	// Distance is the administrative distance value (1-255) for OSPF routes. Cisco's default is 110.
	Distance int16
	// ReferenceBandwidthMbps is the reference bandwidth in Mbps used for OSPF calculations. By default Cisco NX-OS
	// assigns a cost that is the configured reference bandwidth divided by the interface bandwidth. The
	// the reference bandwidth in these devices is 40 Gbps. Must be between 1 and 999999 Mbps.
	ReferenceBandwidthMbps int32
	// MaxLSA is the maximum number of non self-generated LSAs (min 1)
	MaxLSA int32
}

// RedistributionConfig represents a redistribution configuration of a route map through a specific protocol.
type RedistributionConfig struct {
	// Protocol to redistribute, e.g., `direct`
	Protocol RtLeakProto
	// Route map to apply, e.g., `REDIST-ALL`
	RouteMapName string
}

func (p *Provider) EnsureOSPF(ctx context.Context, req *provider.EnsureOSPFRequest) error {
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	var cfg OSPFConfig
	if req.ProviderConfig != nil {
		if err := req.ProviderConfig.Into(&cfg); err != nil {
			return err
		}
	}

	f := new(Feature)
	f.Name = "ospf"
	f.AdminSt = AdminStEnabled
	sb.Update(f)

	o := new(OSPF)
	o.AdminSt = AdminStEnabled
	if req.OSPF.Spec.AdminState == v1alpha1.AdminStateDown {
		o.AdminSt = AdminStDisabled
	}
	o.Name = req.OSPF.Spec.Instance
	sb.Update(o)

	dom := new(OSPFDom)
	dom.Name = DefaultVRFName
	dom.AdjChangeLogLevel = AdjChangeLogLevelNone
	if req.OSPF.Spec.LogAdjacencyChanges != nil && *req.OSPF.Spec.LogAdjacencyChanges {
		dom.AdjChangeLogLevel = AdjChangeLogLevelBrief
	}
	dom.AdminSt = AdminStEnabled
	if req.OSPF.Spec.AdminState == v1alpha1.AdminStateDown {
		dom.AdminSt = AdminStDisabled
	}
	dom.BwRef = DefaultBwRef // default 40 Gbps
	dom.BwRefUnit = BwRefUnitMbps
	if cfg.ReferenceBandwidthMbps != 0 {
		if cfg.ReferenceBandwidthMbps < 1 || cfg.ReferenceBandwidthMbps > 999999 {
			return apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
				Field:       "providerConfig.referenceBandwidthMbps",
				Description: fmt.Sprintf("reference bandwidth %d Mbps is out of range, must be between 1 and 999999 Mbps", cfg.ReferenceBandwidthMbps),
			})
		}
		dom.BwRef = cfg.ReferenceBandwidthMbps
	}
	dom.Dist = DefaultDist
	if cfg.Distance != 0 {
		if cfg.Distance < 1 || cfg.Distance > 255 {
			return apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
				Field:       "providerConfig.distance",
				Description: fmt.Sprintf("distance %d is out of range, must be between 1 and 255", cfg.Distance),
			})
		}
		dom.Dist = cfg.Distance
	}
	dom.RtrID = req.OSPF.Spec.RouterID
	dom.Ctrl = "default-passive"
	if req.RedistributeDirectRoutes != nil {
		dom.InterleakItems.InterLeakPList.Set(NewInterLeakPDirect(req.RedistributeDirectRoutes.Spec.Name))
	}
	o.DomItems.DomList.Set(dom)

	interfaces := make([]*v1alpha1.Interface, 0, len(req.Interfaces))
	for _, iface := range req.Interfaces {
		interfaces = append(interfaces, iface.Interface)
	}

	interfaceNames, err := p.EnsureInterfacesExist(ctx, interfaces)
	if err != nil {
		return err
	}

	// prevent bounds check in for the range loop below
	// [Bounds Check Elimination]: https://go101.org/optimizations/5-bce.html
	_ = req.Interfaces[len(interfaceNames)-1]

	for i, iface := range req.Interfaces {
		intf := new(OSPFInterface)
		intf.ID = interfaceNames[i]
		intf.AdminSt = AdminStEnabled
		intf.AdvertiseSecondaries = true
		intf.Area = iface.Area
		intf.NwT = NtwTypeUnspecified
		if iface.Interface.Spec.Type == v1alpha1.InterfaceTypePhysical {
			intf.NwT = NtwTypePointToPoint
		}
		intf.PassiveCtrl = PassiveControlUnspecified
		if iface.Passive == nil || !*iface.Passive {
			intf.PassiveCtrl = PassiveControlDisabled
		}
		intf.BFDCtrl = OspfBfdCtrlUnspecified
		if iface.Interface.Spec.BFD != nil {
			// BFD feature must be active before OSPF interfaces can reference
			// BFD-specific fields. Activate it via a separate Set RPC to ensure
			// the feature is present before the OSPF interface is configured.
			fb := new(Feature)
			fb.Name = featureBFD
			fb.AdminSt = AdminStEnabled
			if err := p.client.Update(ctx, fb); err != nil {
				return err
			}

			intf.BFDCtrl = OspfBfdCtrlDisabled
			if iface.Interface.Spec.BFD.Enabled {
				intf.BFDCtrl = OspfBfdCtrlEnabled
			}
		}
		dom.IfItems.IfList.Set(intf)
	}

	for _, rc := range cfg.RedistributionConfigs {
		if rc.RouteMapName == "" {
			return errors.New("ospf: redistribution route map name cannot be empty")
		}
		rd := new(InterLeakP)
		rd.Proto = rc.Protocol
		rd.Asn = interLeakNone
		rd.Inst = interLeakNone
		rd.RtMap = rc.RouteMapName
		dom.InterleakItems.InterLeakPList.Set(rd)
	}

	if cfg.PropagateDefaultRoute != nil {
		dom.DefrtleakItems.Always = "no"
		if *cfg.PropagateDefaultRoute {
			dom.DefrtleakItems.Always = "yes"
		}
	}

	if cfg.MaxLSA != 0 {
		dom.MaxlsapItems.Action = MaxLSAActionReject
		dom.MaxlsapItems.MaxLsa = cfg.MaxLSA
	}

	return p.Do(ctx, sb)
}

func (p *Provider) DeleteOSPF(ctx context.Context, req *provider.DeleteOSPFRequest) error {
	o := new(OSPF)
	o.Name = req.OSPF.Spec.Instance
	return p.client.Delete(ctx, o)
}

func (p *Provider) GetOSPFStatus(ctx context.Context, req *provider.OSPFStatusRequest) (provider.OSPFStatus, error) {
	name := make(map[string]*v1alpha1.Interface)
	for _, iface := range req.Interfaces {
		n, err := ShortName(iface.Interface.Spec.Name)
		if err != nil {
			return provider.OSPFStatus{}, err
		}
		name[n] = iface.Interface
	}

	st := new(OSPFOperItems)
	st.Name = req.OSPF.Spec.Instance

	if err := p.client.GetState(ctx, st); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return provider.OSPFStatus{}, err
	}

	neighbors := make([]provider.OSPFNeighbor, 0)
	for _, intf := range st.IfItems.IfList {
		i, ok := name[intf.ID]
		if !ok {
			continue
		}
		for _, adj := range intf.AdjItems.AdjList {
			neighbors = append(neighbors, provider.OSPFNeighbor{
				RouterID:            adj.ID,
				Address:             adj.PeerIP,
				Interface:           i,
				Priority:            adj.Prio,
				LastEstablishedTime: adj.AdjStatsItems.LastStChgTS,
				AdjacencyState:      adj.OperSt.ToNeighborState(),
			})
		}
	}

	return provider.OSPFStatus{
		OperStatus: st.OperSt == OperStUp,
		Neighbors:  neighbors,
	}, nil
}

func (p *Provider) EnsurePIM(ctx context.Context, req *provider.EnsurePIMRequest) error {
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	f := new(Feature)
	f.Name = "pim"
	f.AdminSt = AdminStEnabled
	sb.Update(f)

	var cfg nxv1alpha1.PIMConfig
	if req.ProviderConfig != nil {
		if err := req.ProviderConfig.Into(&cfg); err != nil {
			return err
		}
	}

	pim := new(PIM)
	pim.AdminSt = AdminStEnabled
	pim.InstItems.AdminSt = AdminStEnabled
	if req.PIM.Spec.AdminState == v1alpha1.AdminStateDown {
		pim.AdminSt = AdminStDisabled
		pim.InstItems.AdminSt = AdminStDisabled
	}
	sb.Patch(pim)

	dom := new(PIMDom)
	dom.Name = DefaultVRFName
	dom.AdminSt = AdminStEnabled
	if req.PIM.Spec.AdminState == v1alpha1.AdminStateDown {
		dom.AdminSt = AdminStDisabled
	}
	dom.LogNbhChng = false
	if cfg.Spec.LogNeighborChanges != nil {
		dom.LogNbhChng = *cfg.Spec.LogNeighborChanges
	}
	sb.Patch(dom)

	rpItems := new(StaticRPItems)
	apItems := new(AnycastPeerItems)

	for _, rendezvousPoint := range req.PIM.Spec.RendezvousPoints {
		rp := new(StaticRP)
		rp.Addr = rendezvousPoint.Address + "/32"
		for _, group := range rendezvousPoint.MulticastGroups {
			if !group.IsValid() || !group.Addr().Is4() {
				return fmt.Errorf("pim: group list %q is not a valid IPv4 address prefix", group)
			}
			grp := new(StaticRPGrp)
			grp.GrpListName = group.String()
			rp.RpgrplistItems.RPGrpListList.Set(grp)
		}
		rpItems.StaticRPList.Set(rp)

		for _, addr := range rendezvousPoint.AnycastAddresses {
			peer := new(AnycastPeerAddr)
			peer.Addr = rendezvousPoint.Address + "/32"
			peer.RpSetAddr = addr + "/32"
			apItems.AcastRPPeerList.Set(peer)
		}
	}

	interfaces := make([]*v1alpha1.Interface, 0, len(req.Interfaces))
	for _, iface := range req.Interfaces {
		interfaces = append(interfaces, iface.Interface)
	}

	interfaceNames, err := p.EnsureInterfacesExist(ctx, interfaces)
	if err != nil {
		return err
	}

	// prevent bounds check in for the range loop below
	// [Bounds Check Elimination]: https://go101.org/optimizations/5-bce.html
	_ = req.Interfaces[len(interfaceNames)-1]

	ifItems := new(PIMIfItems)
	for i, name := range interfaceNames {
		intf := new(PIMIf)
		intf.ID = name
		switch req.Interfaces[i].Mode {
		case v1alpha1.PIMModeDense:
			return apistatus.NewUnsupportedFieldError(apistatus.FieldViolation{
				Field:       "spec.interfaces[*].mode",
				Description: "PIM dense mode is not supported on Cisco NX-OS devices",
			})
		case v1alpha1.PIMModeSparse:
			intf.PimSparseMode = true
		}
		ifItems.IfList.Set(intf)
	}

	if len(rpItems.StaticRPList) > 0 {
		// Diff group-to-RP bindings individually; replacing entire StaticRP entries fails on NX-OS
		// with "child (Rn) cannot be added to deleteseted object Rn=rpgrplist-[...], Commit Failed".
		current := new(StaticRPItems)
		if err := p.client.GetConfig(ctx, current); err != nil && !errors.Is(err, gnmiext.ErrNil) {
			return err
		}
		for _, rp := range rpItems.StaticRPList {
			got, ok := current.StaticRPList.Get(rp.Key())
			if !ok {
				// StaticRP does not exist yet — add the entire entry.
				sb.Update(rp)
				continue
			}
			for _, grp := range rp.RpgrplistItems.RPGrpListList {
				if gotGrp, ok := got.RpgrplistItems.RPGrpListList.Get(grp.Key()); !ok || !reflect.DeepEqual(gotGrp, grp) {
					g := *grp
					g.RpAddr = rp.Addr
					sb.Update(&g)
				}
			}
			for _, grp := range got.RpgrplistItems.RPGrpListList {
				if _, ok := rp.RpgrplistItems.RPGrpListList.Get(grp.Key()); !ok {
					g := *grp
					g.RpAddr = rp.Addr
					sb.Delete(&g)
				}
			}
		}
		for _, rp := range current.StaticRPList {
			if _, ok := rpItems.StaticRPList.Get(rp.Key()); !ok {
				sb.Delete(rp)
			}
		}
	} else {
		sb.Delete(rpItems)
	}

	if len(apItems.AcastRPPeerList) > 0 {
		sb.Update(apItems)
	} else {
		sb.Delete(apItems)
	}

	if len(ifItems.IfList) > 0 {
		sb.Update(ifItems)
	} else {
		sb.Delete(ifItems)
	}

	return p.Do(ctx, sb)
}

func (p *Provider) DeletePIM(ctx context.Context) error {
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	pim := new(PIM)
	pim.AdminSt = AdminStDisabled
	pim.InstItems.AdminSt = AdminStDisabled
	sb.Patch(pim)

	dom := new(PIMDom)
	dom.Name = DefaultVRFName
	dom.AdminSt = AdminStDisabled
	sb.Patch(dom)

	sb.Delete(new(StaticRPItems), new(AnycastPeerItems), new(PIMIfItems))
	return p.Do(ctx, sb)
}

func (p *Provider) EnsurePrefixSet(ctx context.Context, req *provider.PrefixSetRequest) error {
	s := new(PrefixList)
	s.Name = req.PrefixSet.Spec.Name
	s.Is6 = req.PrefixSet.Is6()
	for _, entry := range req.PrefixSet.Spec.Entries {
		e := new(PrefixEntry)
		e.Action = ActionPermit
		e.Criteria = CriteriaExact
		e.Order = entry.Sequence
		e.Pfx = entry.Prefix.String()
		bits := int16(entry.Prefix.Bits()) // #nosec G115
		if entry.MaskLengthRange != nil && (entry.MaskLengthRange.Min != bits || entry.MaskLengthRange.Max != bits) {
			e.Criteria = CriteriaInexact
			e.ToPfxLen = entry.MaskLengthRange.Max
			if entry.MaskLengthRange.Min != bits {
				e.FromPfxLen = entry.MaskLengthRange.Min
			}
		}
		s.EntItems.EntryList.Set(e)
	}
	return p.client.Update(ctx, s)
}

func (p *Provider) DeletePrefixSet(ctx context.Context, req *provider.DeletePrefixSetRequest) error {
	s := new(PrefixList)
	s.Name = req.PrefixSet.Spec.Name
	s.Is6 = req.PrefixSet.Is6()
	return p.client.Delete(ctx, s)
}

// EnsureRoutingPolicy installs the route-map definition and its statement actions.
func (p *Provider) EnsureRoutingPolicy(ctx context.Context, req *provider.EnsureRoutingPolicyRequest) error {
	rm := new(RouteMap)
	rm.Name = req.Name
	for _, stmt := range req.Statements {
		e := new(RouteMapEntry)
		e.Order = stmt.Sequence

		for _, cond := range stmt.Conditions {
			switch v := cond.(type) {
			case provider.MatchPrefixSetCondition:
				e.SetPrefixSet(v.PrefixSet.Spec.Name, v.PrefixSet.Is6())
			case provider.MatchCommunitySetCondition:
				e.SetCommunitySet(v.CommunitySet.Spec.Name, v.CommunitySet.Spec.Type, v.MatchAll)
			default:
				return fmt.Errorf("routing policy: unsupported condition type %T", cond)
			}
		}

		switch stmt.Actions.RouteDisposition {
		case v1alpha1.AcceptRoute:
			e.Action = ActionPermit
		case v1alpha1.RejectRoute:
			e.Action = ActionDeny
		default:
			return fmt.Errorf("routing policy: unsupported action %q", stmt.Actions.RouteDisposition)
		}

		if stmt.Actions.BgpActions != nil {
			if stmt.Actions.BgpActions.SetNextHop != nil {
				nextHop := stmt.Actions.BgpActions.SetNextHop
				e.NhItems.SetNhList.Set(&RouteMapNextHop{Addr: nextHop.Address.String()})
			}
			if stmt.Actions.BgpActions.SetCommunity != nil {
				if err := e.SetCommunities(stmt.Actions.BgpActions.SetCommunity.Communities, stmt.Actions.BgpActions.SetCommunity.Operation); err != nil {
					return err
				}
			}
			if stmt.Actions.BgpActions.SetExtCommunity != nil {
				if err := e.SetExtCommunities(stmt.Actions.BgpActions.SetExtCommunity.Communities, stmt.Actions.BgpActions.SetExtCommunity.Operation); err != nil {
					return err
				}
			}
			if stmt.Actions.BgpActions.SetASPath != nil {
				asp := stmt.Actions.BgpActions.SetASPath
				if asp.Prepend != nil {
					if asp.Prepend.ASNumber != nil {
						e.SetASPathPrependItems.AS = asp.Prepend.ASNumber.String()
					}
					if asp.Prepend.UseLastAS != nil {
						e.SetASPathLastASItems.LastAS = *asp.Prepend.UseLastAS
					}
				}
				if asp.Replace != nil {
					if asp.Replace.PrivateAS {
						e.SetASPathReplaceItems.MatchPrivateAS = true
						e.SetASPathReplaceItems.ReplaceAsn = asp.Replace.Replacement.String()
						e.SetASPathReplaceItems.ReplaceType = "asn"
					} else if asp.Replace.ASNumber != nil {
						e.SetASPathReplaceItems.MatchAsnList = asp.Replace.ASNumber.String()
						e.SetASPathReplaceItems.MatchPrivateAS = false
						e.SetASPathReplaceItems.ReplaceAsn = asp.Replace.Replacement.String()
						e.SetASPathReplaceItems.ReplaceType = "asn"
					}
				}
				if asp.ASNumber != nil {
					e.SetASPathItems.AsnList = asp.ASNumber.String()
				}
			}
		}

		rm.EntItems.EntryList.Set(e)
	}
	return p.client.Update(ctx, rm)
}

func (p *Provider) DeleteRoutingPolicy(ctx context.Context, req *provider.DeleteRoutingPolicyRequest) error {
	rm := new(RouteMap)
	rm.Name = req.Name
	return p.client.Delete(ctx, rm)
}

func (p *Provider) EnsureUser(ctx context.Context, req *provider.EnsureUserRequest) error {
	u := new(User)
	u.AllowExpired = "no"
	u.Expiration = "never"
	u.Name = req.Username
	u.SshauthItems.Data = req.SSHKey

	var roles gnmiext.List[string, *UserRole]
	for _, role := range req.Roles {
		roles.Set(&UserRole{Username: req.Username, Name: role})
	}

	// If the user already exists and the password matches, retain the existing
	// password hash to avoid unnecessary updates.
	var enc Encoder = Plain{}
	user := new(User)
	user.Name = req.Username
	if err := p.client.GetConfig(ctx, user); err == nil {
		switch {
		case strings.HasPrefix(user.Pwd, "$5$"):
			if parts := strings.SplitN(user.Pwd, "$", 4); len(parts) >= 3 {
				// Algorithm expects the base64-encoded salt
				enc = Encrypt{Salt: []byte(parts[2])}
			}
		case strings.HasPrefix(user.Pwd, "$nx-pbkdf2$"):
			if salt, err := ParsePasswordSalt(user.Pwd); err == nil {
				enc = PBKDF2{Salt: salt}
			}
		case strings.HasPrefix(user.Pwd, "$nx-scrypt$"):
			if salt, err := ParsePasswordSalt(user.Pwd); err == nil {
				enc = Scrypt{Salt: salt}
			}
		}
	}

	if req.Password != "" {
		if err := u.SetPassword(req.Password, enc); err != nil {
			return fmt.Errorf("user: failed to encode password for user %q: %w", req.Username, err)
		}
	}

	sb := new(gnmiext.SetBuilder)
	sb.Patch(u)

	current := &UserRoleItems{Username: req.Username}
	if err := p.client.GetConfig(ctx, current); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}
	for _, r := range roles {
		sb.Patch(r)
	}
	for _, r := range current.UserRoleList {
		if _, ok := roles.Get(r.Key()); !ok {
			r.Username = req.Username
			sb.Delete(r)
		}
	}

	return p.client.Do(ctx, sb)
}

func (p *Provider) DeleteUser(ctx context.Context, req *provider.DeleteUserRequest) error {
	u := new(User)
	u.Name = req.Username
	return p.client.Delete(ctx, u)
}

// EnsureSNMP ensures that the SNMP configuration on the device matches the desired state specified in the SNMP custom resource.
//
// It configures various SNMP components with the following default values:
//
// Communities:
//   - Default group: "network-operator" (used when Community.Group is empty)
//   - Access level: unspecified (CommAcess = unspecified)
//
// Hosts:
//   - Default port: 162 (standard SNMP trap port)
//   - Default security level: noauth (for v1/v2c), auth (for v3)
//   - Default notification type: traps (when Host.Type is not specified)
//   - Default version: v1 (when Host.Version is not specified)
//
// Traps:
//   - Individual traps are enabled by setting Trapstatus = "enable"
//
// System Information:
//   - Empty strings are converted to "DME_UNSET_PROPERTY_MARKER" for deletion
func (p *Provider) EnsureSNMP(ctx context.Context, req *provider.EnsureSNMPRequest) error {
	sysInfo := new(SNMPSysInfo)
	sysInfo.SysContact = NewOption(req.SNMP.Spec.Contact)
	sysInfo.SysLocation = NewOption(req.SNMP.Spec.Location)

	globals := new(SNMPGlobals)
	enforcePriv := AdminStNo
	if req.SNMP.Spec.EnforceEncryption {
		enforcePriv = AdminStYes
	}
	globals.EnforcePriv = NewOption(enforcePriv)
	globals.InformsSrcIf.Ifname = NewOption(req.SNMP.Spec.SourceInterfaceName)
	globals.TrapsSrcIf.Ifname = NewOption(req.SNMP.Spec.SourceInterfaceName)

	communities := new(SNMPCommunityItems)
	for _, c := range req.SNMP.Spec.Communities {
		comm := new(SNMPCommunity)
		comm.Name = c.Name
		const defaultGroup = "network-operator"
		comm.GrpName = defaultGroup
		if c.Group != "" {
			comm.GrpName = c.Group
		}
		comm.CommAccess = "unspecified"
		comm.ACLItems.UseACLName = c.ACLName
		communities.CommSecPList.Set(comm)
	}

	hosts := new(SNMPHostItems)
	for _, h := range req.SNMP.Spec.Hosts {
		const port = 162
		host := new(SNMPHost)
		host.HostName = h.Address
		host.UDPPortID = port
		host.CommName = NewOption(h.Community)
		host.SecLevel = SecLevelNoAuth
		host.NotifType = strings.ToLower(h.Type)
		host.Version = h.Version
		if h.VrfName != "" {
			vrf := new(SNMPHostVrf)
			vrf.Vrfname = h.VrfName
			host.UsevrfItems.UseVrfList.Set(vrf)
		}
		if h.Version == "v3" {
			host.SecLevel = SecLevelAuth
		}
		hosts.HostList.Set(host)
	}

	// TODO: Once configured SNMP traps cannot be removed, so we do not
	//       attempt to disable individual traps that are not listed in
	//       the spec. Instead, we could consider adding a field to the
	//       SNMP spec.
	traps := new(SNMPTrapsItems)
	if err := p.client.GetConfig(ctx, traps); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}

	for _, t := range req.SNMP.Spec.Traps {
		parts := strings.Fields(t)
		rv := reflect.ValueOf(traps).Elem()
		for len(parts) > 0 {
			name := strings.ToUpper(parts[0][:1]) + parts[0][1:]
			name = strings.TrimSuffix(name, "-items") + "Items"
			name = strings.ReplaceAll(name, "-", "")
			rv = rv.FieldByName(name)
			if !rv.IsValid() {
				return fmt.Errorf("snmp: trap %q not found", t)
			}
			parts = parts[1:]
			rv = rv.Elem()
		}
		rv.Set(reflect.ValueOf(&SNMPTraps{Trapstatus: AdminStEnable}))
	}

	return p.client.Update(ctx, sysInfo, globals, communities, hosts, traps)
}

func (p *Provider) DeleteSNMP(ctx context.Context) error {
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	traps := new(SNMPTrapsItems)
	sb.Update(traps)

	sb.Delete(
		new(SNMPGlobals),
		new(SNMPSysInfo),
		new(SNMPCommunityItems),
		new(SNMPHostItems),
	)
	return p.Do(ctx, sb)
}

type SyslogConfig struct {
	OriginID            string
	SourceInterfaceName string
	HistorySize         uint32
	HistoryLevel        v1alpha1.Severity
}

func (p *Provider) EnsureSyslog(ctx context.Context, req *provider.EnsureSyslogRequest) error {
	var cfg SyslogConfig
	cfg.OriginID = req.Syslog.Name
	cfg.SourceInterfaceName = "mgmt0"
	cfg.HistorySize = 500
	if req.ProviderConfig != nil {
		if err := req.ProviderConfig.Into(&cfg); err != nil {
			return err
		}
	}

	origin := new(SyslogOrigin)
	addr, err := netip.ParseAddr(cfg.OriginID)
	switch {
	case strings.EqualFold(cfg.OriginID, "hostname"):
		origin.Idtype = "hostname"
	case err == nil && addr.IsValid():
		origin.Idtype = "ip"
		origin.Idvalue = addr.String()
	default:
		origin.Idtype = "string"
		origin.Idvalue = cfg.OriginID
	}

	srcIf := new(SyslogSrcIf)
	srcIf.AdminSt = AdminStEnabled
	srcIf.IfName = cfg.SourceInterfaceName

	hist := new(SyslogHistory)
	hist.Size = cfg.HistorySize
	hist.Level = SeverityLevelFrom(cfg.HistoryLevel)

	re := new(SyslogRemoteItems)
	for _, s := range req.Syslog.Spec.Servers {
		r := new(SyslogRemote)
		r.ForwardingFacility = "local7"
		r.Host = s.Address
		r.Port = s.Port
		r.Severity = SeverityLevelFrom(s.Severity)
		r.Transport = TransportUDP
		r.VrfName = s.VrfName
		re.RemoteDestList.Set(r)
	}

	fac := new(SyslogFacilityItems)
	if err := p.client.GetConfig(ctx, fac); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}

OUTER:
	for _, facility := range req.Syslog.Spec.Facilities {
		for _, f := range fac.FacilityList {
			if f.FacilityName == facility.Name {
				f.SeverityLevel = SeverityLevelFrom(facility.Severity)
				continue OUTER
			}
		}
		f := new(SyslogFacility)
		f.FacilityName = facility.Name
		f.SeverityLevel = SeverityLevelFrom(facility.Severity)
		fac.FacilityList.Set(f)
	}

	return p.client.Update(ctx, origin, srcIf, hist, re, fac)
}

func (p *Provider) DeleteSyslog(ctx context.Context) error {
	return p.client.Delete(
		ctx,
		new(SyslogOrigin),
		new(SyslogSrcIf),
		new(SyslogHistory),
		new(SyslogRemoteItems),
		new(SyslogFacilityItems),
	)
}

// ValidateReservedVLANs rejects VLANs reserved for internal use by NX-OS.
func (p *Provider) ValidateReservedVLANs(ctx context.Context, vlans []int16) error {
	reservation := new(VLANReservation)
	if err := p.client.GetConfig(ctx, reservation); err != nil {
		if !errors.Is(err, gnmiext.ErrNil) {
			return err
		}
		reservation.Default()
	}

	start := int16(*reservation)
	// NX-OS reserves a block of 128 VLANs, including the starting VLAN.
	end := start + 127
	for _, vlan := range vlans {
		// VLANs 4093-4095 are always reserved for internal use.
		// https://www.cisco.com/c/en/us/td/docs/dcn/nx-os/nexus9000/106x/configuration/layer-2-switching/cisco-nexus-9000-series-nx-os-layer-2-switching-configuration-guide-106x/m-configuring-vlans.html#Cisco_Concept.dita_959060E7B6704F6B82CB6552F74458CA
		if vlan >= start && vlan <= end || vlan >= 4093 {
			return apistatus.NewFailedPreconditionError(fmt.Sprintf("VLAN %d is reserved for internal device use", vlan))
		}
	}
	return nil
}

func (p *Provider) EnsureVLAN(ctx context.Context, req *provider.VLANRequest) error {
	if err := p.ValidateReservedVLANs(ctx, []int16{req.VLAN.Spec.ID}); err != nil {
		return err
	}

	v := new(VLAN)
	v.FabEncap = fmt.Sprintf("vlan-%d", req.VLAN.Spec.ID)
	v.AdminSt = BdStateActive
	v.BdState = BdStateActive
	if req.VLAN.Spec.AdminState == v1alpha1.AdminStateDown {
		v.BdState = BdStateInactive
	}
	if req.VLAN.Spec.Name != "" {
		v.Name = NewOption(req.VLAN.Spec.Name)
	}

	return p.client.Patch(ctx, v)
}

func (p *Provider) DeleteVLAN(ctx context.Context, req *provider.DeleteVLANRequest) error {
	v := new(VLAN)
	v.FabEncap = fmt.Sprintf("vlan-%d", req.VLAN.Spec.ID)
	return p.client.Delete(ctx, v)
}

func (p *Provider) GetVLANStatus(ctx context.Context, req *provider.VLANRequest) (provider.VLANStatus, error) {
	v := new(VLANOperItems)
	v.FabEncap = fmt.Sprintf("vlan-%d", req.VLAN.Spec.ID)
	if err := p.client.GetState(ctx, v); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return provider.VLANStatus{}, err
	}

	return provider.VLANStatus{
		OperStatus: v.OperSt == OperStUp,
	}, nil
}

func (p *Provider) EnsureVRF(ctx context.Context, req *provider.VRFRequest) error { //nolint:gocyclo
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	v := new(VRF)
	v.Name = req.VRF.Spec.Name
	if req.VRF.Spec.Description != "" {
		v.Descr = NewOption(req.VRF.Spec.Description)
	}

	dom := new(VRFDom)
	dom.Name = req.VRF.Spec.Name
	domItems := &VRFDomItems{Name: req.VRF.Spec.Name}
	domItems.DomList.Set(dom)

	// RouteDistinguisher is already validated by VRFCustomValidator
	if req.VRF.Spec.RouteDistinguisher != "" {
		f := new(Feature)
		f.Name = "bgp"
		if err := p.client.GetConfig(ctx, f); err != nil && !errors.Is(err, gnmiext.ErrNil) {
			return err
		}
		if f.AdminSt != AdminStEnabled {
			return apistatus.NewFailedPreconditionError("bgp feature must be enabled to configure route distinguisher")
		}

		rd, err := RouteDistinguisher(req.VRF.Spec.RouteDistinguisher)
		if err != nil {
			return fmt.Errorf("vrf: invalid route distinguisher: %w", err)
		}
		dom.Rd = NewOption(rd)
	}

	// configure route targets
	importEntryIPv4 := &RttEntry{Type: RttEntryTypeImport}
	exportEntryIPv4 := &RttEntry{Type: RttEntryTypeExport}
	importEntryIPv6 := &RttEntry{Type: RttEntryTypeImport}
	exportEntryIPv6 := &RttEntry{Type: RttEntryTypeExport}

	importEntryIPv4EVPN := &RttEntry{Type: RttEntryTypeImport}
	exportEntryIPv4EVPN := &RttEntry{Type: RttEntryTypeExport}
	importEntryIPv6EVPN := &RttEntry{Type: RttEntryTypeImport}
	exportEntryIPv6EVPN := &RttEntry{Type: RttEntryTypeExport}

	// RouteTargets are already validated by VRFCustomValidator
	for _, rt := range req.VRF.Spec.RouteTargets {
		rttValue, err := RouteTarget(rt.Value)
		if err != nil {
			return fmt.Errorf("invalid route target: %w", err)
		}

		rtt := Rtt{Rtt: rttValue}
		for _, af := range rt.AddressFamilies {
			switch af {
			case v1alpha1.IPv4:
				if rt.Action == v1alpha1.RouteTargetActionImport || rt.Action == v1alpha1.RouteTargetActionBoth {
					importEntryIPv4.EntItems.RttEntryList.Set(&rtt)
				}
				if rt.Action == v1alpha1.RouteTargetActionExport || rt.Action == v1alpha1.RouteTargetActionBoth {
					exportEntryIPv4.EntItems.RttEntryList.Set(&rtt)
				}
			case v1alpha1.IPv6:
				if rt.Action == v1alpha1.RouteTargetActionImport || rt.Action == v1alpha1.RouteTargetActionBoth {
					importEntryIPv6.EntItems.RttEntryList.Set(&rtt)
				}
				if rt.Action == v1alpha1.RouteTargetActionExport || rt.Action == v1alpha1.RouteTargetActionBoth {
					exportEntryIPv6.EntItems.RttEntryList.Set(&rtt)
				}
			case v1alpha1.IPv4EVPN:
				if rt.Action == v1alpha1.RouteTargetActionImport || rt.Action == v1alpha1.RouteTargetActionBoth {
					importEntryIPv4EVPN.EntItems.RttEntryList.Set(&rtt)
				}
				if rt.Action == v1alpha1.RouteTargetActionExport || rt.Action == v1alpha1.RouteTargetActionBoth {
					exportEntryIPv4EVPN.EntItems.RttEntryList.Set(&rtt)
				}
			case v1alpha1.IPv6EVPN:
				if rt.Action == v1alpha1.RouteTargetActionImport || rt.Action == v1alpha1.RouteTargetActionBoth {
					importEntryIPv6EVPN.EntItems.RttEntryList.Set(&rtt)
				}
				if rt.Action == v1alpha1.RouteTargetActionExport || rt.Action == v1alpha1.RouteTargetActionBoth {
					exportEntryIPv6EVPN.EntItems.RttEntryList.Set(&rtt)
				}
			default:
				return fmt.Errorf("unsupported address family for route target: %v", af)
			}
		}
	}

	if len(req.VRF.Spec.RouteTargets) > 0 {
		afIPv4 := &VRFDomAf{Type: AddressFamilyIPv4Unicast}
		afIPv6 := &VRFDomAf{Type: AddressFamilyIPv6Unicast}

		addAF := func(af *VRFDomAf, afType AddressFamily, importE, exportE *RttEntry) {
			if importE.EntItems.RttEntryList.Len() == 0 && exportE.EntItems.RttEntryList.Len() == 0 {
				return
			}
			ctrl := &VRFDomAfCtrl{Type: afType}
			if importE.EntItems.RttEntryList.Len() > 0 {
				ctrl.RttpItems.RttPList.Set(importE)
			}
			if exportE.EntItems.RttEntryList.Len() > 0 {
				ctrl.RttpItems.RttPList.Set(exportE)
			}
			af.CtrlItems.AfCtrlList.Set(ctrl)
		}

		addAF(afIPv4, AddressFamilyIPv4Unicast, importEntryIPv4, exportEntryIPv4)
		addAF(afIPv4, AddressFamilyL2EVPN, importEntryIPv4EVPN, exportEntryIPv4EVPN)

		addAF(afIPv6, AddressFamilyIPv6Unicast, importEntryIPv6, exportEntryIPv6)
		addAF(afIPv6, AddressFamilyL2EVPN, importEntryIPv6EVPN, exportEntryIPv6EVPN)

		dom.AfItems.DomAfList.Set(afIPv4)
		dom.AfItems.DomAfList.Set(afIPv6)
	}

	// Patch the VRF fields (name, description), merges into existing tree
	// to preserve L3Vni/Encap set by EnsureEVPNInstance.
	sb.Patch(v)

	// Replace the VRF domain items (RD, route targets), fully owned by this controller.
	sb.Update(domItems)

	return p.Do(ctx, sb)
}

func (p *Provider) DeleteVRF(ctx context.Context, req *provider.DeleteVRFRequest) error {
	v := new(VRF)
	v.Name = req.VRF.Spec.Name
	if err := p.client.Delete(ctx, v); err != nil {
		return err
	}
	// NX-OS does not automatically remove the BGP domain when a VRF is deleted.
	// Delete the domain and clean up the global BGP instance if nothing remains.
	return p.deleteBGP(ctx, req.VRF.Spec.Name)
}

func (p *Provider) EnsureSystemSettings(ctx context.Context, s *nxv1alpha1.System) error {
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	long := new(VLANSystem)
	long.LongName = s.Spec.VlanLongName

	res := new(VLANReservation)
	*res = VLANReservation(s.Spec.ReservedVlan)

	sys := new(SystemJumboMTU)
	*sys = SystemJumboMTU(s.Spec.JumboMTU)
	ts := &SyslogTimestamp{Format: TimestampFormatSeconds}
	if s.Spec.Syslog != nil {
		ts.Format = timestampFormatFrom(s.Spec.Syslog.TimestampFormat)
	}
	sb.Patch(long, res, sys, ts)

	// The evpn-items path only exists while the EVPN feature is enabled. Writing it on a
	// device without EVPN is rejected, so require the feature when the user configures l2rib.
	if s.Spec.L2RIB != nil {
		evpn := &Feature{Name: FeatureEVPN}
		if err := p.client.GetConfig(ctx, evpn); err != nil && !errors.Is(err, gnmiext.ErrNil) {
			return err
		}
		if evpn.AdminSt != AdminStEnabled {
			return apistatus.NewFailedPreconditionError("evpn feature must be enabled to configure l2rib dup-host-ip-addr-detection")
		}

		hmm := new(HMMFwdEvpn)
		hmm.AdminSt = AdminStEnabled
		hmm.DdHmmoves = cmp.Or(uint16(s.Spec.L2RIB.Moves), hmmFwdEvpnDefaultMoves)                             //nolint:gosec // validated: max 1000 fits uint16
		hmm.DdHnsecs = cmp.Or(uint16(s.Spec.L2RIB.DurationSeconds), hmmFwdEvpnDefaultDuration)                 //nolint:gosec // validated: max 36000 fits uint16
		hmm.Dhrtimeout = cmp.Or(uint16(s.Spec.L2RIB.RecoveryTimeoutSeconds), hmmFwdEvpnDefaultRecoveryTimeout) //nolint:gosec // validated: max 36000 fits uint16
		hmm.Dhrcount = cmp.Or(uint16(s.Spec.L2RIB.RecoveryCount), hmmFwdEvpnDefaultRecoveryCount)              //nolint:gosec // validated: max 3000 fits uint16
		sb.Patch(hmm)
	}

	// The relay leaves live under the dhcp feature tree, which only exists while the
	// feature is enabled. Read the current feature state to decide how to realize them.
	dhcp := &Feature{Name: FeatureDHCP}
	if err := p.client.GetConfig(ctx, dhcp); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}

	sidod := new(DHCPRelayServerIDOverrideDisable)
	// Honor the deprecated top-level field during the expand phase of its migration
	// into DHCP.RelayServerIDOverrideDisable: enabled if either is set.
	overrideRequested := s.Spec.RelayServerIDOverrideDisable || s.Spec.DHCP.RelayServerIDOverrideDisable //nolint:staticcheck // SA1019: deprecated field read intentionally during migration
	if overrideRequested {
		*sidod = 1
	}

	// A relay flag that is not set in the spec is applied as its NX-OS default.
	d := s.Spec.DHCP
	v4, v6, opt, vpn := new(DHCPv4Relay), new(DHCPv6Relay), new(DHCPRelayInformationOption), new(DHCPRelayInformationOptionVPN)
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
	if d.RelayInformationOptionVPN != nil {
		*vpn = DHCPRelayInformationOptionVPN(*d.RelayInformationOptionVPN)
	}
	flagSet := d.RelayIPv4Enabled != nil || d.RelayIPv6Enabled != nil || d.RelayInformationOption != nil || d.RelayInformationOptionVPN != nil

	// Enable the dhcp feature when DHCP is explicitly configured: the server-id override or any relay
	// flag set, even to false, so the flag is applied now rather than on a later resync. A System CR
	// without any of them must not enable the feature.
	if (overrideRequested || flagSet) && dhcp.AdminSt != AdminStEnabled {
		dhcp.AdminSt = AdminStEnabled
		sb.Patch(dhcp)
	}
	// Only write the leaves when the feature is (or is being) enabled. When the feature is off
	// the paths are absent and writing them would be rejected by the device.
	if dhcp.AdminSt == AdminStEnabled {
		sb.Patch(sidod)
		sb.Patch(v4, v6, opt, vpn)
	}

	return p.Do(ctx, sb)
}

func (p *Provider) ResetSystemSettings(ctx context.Context) error {
	elems := []gnmiext.DataElement{
		new(VLANSystem),
		new(VLANReservation),
		new(SystemJumboMTU),
		new(DHCPRelayServerIDOverrideDisable),
		new(SyslogTimestamp),
	}
	// evpn-items only exists while the EVPN feature is enabled; only reset it when present.
	evpn := &Feature{Name: FeatureEVPN}
	if err := p.client.GetConfig(ctx, evpn); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}
	if evpn.AdminSt == AdminStEnabled {
		elems = append(elems, new(HMMFwdEvpn))
	}
	// The relay flag leaves only exist while the dhcp feature is enabled.
	dhcp := &Feature{Name: FeatureDHCP}
	if err := p.client.GetConfig(ctx, dhcp); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}
	if dhcp.AdminSt == AdminStEnabled {
		elems = append(elems, new(DHCPv4Relay), new(DHCPv6Relay), new(DHCPRelayInformationOption), new(DHCPRelayInformationOptionVPN))
	}
	return p.client.Delete(ctx, elems...)
}

// VPCDomainStatus represents the operational status of a vPC configuration on the device.
type VPCDomainStatus struct {
	// KeepAliveStatus indicates whether the keepalive link is operationally up (true) or down (false).
	KeepAliveStatus bool
	// KeepAliveStatusMsg provides additional human-readable information returned by the device
	KeepAliveStatusMsg []string
	// PeerStatus indicates whether the vPC peer is operationally up (true) or down (false).
	PeerStatus bool
	// PeerStatusMsg provides additional human-readable information about the vPC peer status.
	PeerStatusMsg []string
	// PeerUptime indicates the uptime of the vPC peer link in human-readable format provided by Cisco.
	PeerUptime time.Duration
	// Role represents the role of the vPC peer.
	Role nxv1alpha1.VPCDomainRole
}

// EnsureVPCDomain applies the vPC configuration on the device. It also ensures that the vPC feature
// is enabled on the device.
// `vrf` is a resource referencing the VRF to use in the keep-alive link configuration, can be nil.
// `pc` is a resource referencing a port-channel interface to use as vPC peer-link, must not be nil.
func (p *Provider) EnsureVPCDomain(ctx context.Context, vpcdomain *nxv1alpha1.VPCDomain, vrf *v1alpha1.VRF, pc *v1alpha1.Interface) (reterr error) {
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	f := new(Feature)
	f.Name = "vpc"
	f.AdminSt = AdminStEnabled
	sb.Update(f)

	v := new(VPCDomain)
	v.ID = vpcdomain.Spec.DomainID
	v.RolePrio = vpcdomain.Spec.RolePriority
	v.SysPrio = vpcdomain.Spec.SystemPriority
	v.DelayRestoreSVI = vpcdomain.Spec.DelayRestoreSVI
	v.DelayRestoreVPC = vpcdomain.Spec.DelayRestoreVPC

	v.AdminSt = AdminStEnabled
	if vpcdomain.Spec.AdminState == v1alpha1.AdminStateDown {
		v.AdminSt = AdminStDisabled
	}

	v.FastConvergence = AdminStDisabled
	if vpcdomain.Spec.FastConvergence.Enabled {
		v.FastConvergence = AdminStEnabled
	}

	v.PeerSwitch = AdminStDisabled
	if vpcdomain.Spec.Peer.Switch.Enabled {
		v.PeerSwitch = AdminStEnabled
	}

	v.PeerGateway = AdminStDisabled
	if vpcdomain.Spec.Peer.Gateway.Enabled {
		v.PeerGateway = AdminStEnabled
	}

	v.L3PeerRouter = AdminStDisabled
	if vpcdomain.Spec.Peer.L3Router.Enabled {
		v.L3PeerRouter = AdminStEnabled
	}

	v.AutoRecovery = AdminStDisabled
	v.AutoRecoveryReloadDelay = 240
	if vpcdomain.Spec.Peer.AutoRecovery != nil && vpcdomain.Spec.Peer.AutoRecovery.Enabled {
		v.AutoRecovery = AdminStEnabled
		v.AutoRecoveryReloadDelay = vpcdomain.Spec.Peer.AutoRecovery.ReloadDelay
	}

	v.KeepAliveItems.DestIP = Prefix(netip.PrefixFrom(netip.MustParseAddr(vpcdomain.Spec.Peer.KeepAlive.Destination), 32))
	v.KeepAliveItems.SrcIP = Prefix(netip.PrefixFrom(netip.MustParseAddr(vpcdomain.Spec.Peer.KeepAlive.Source), 32))
	v.KeepAliveItems.VRF = vpcdomain.Spec.Peer.KeepAlive.VrfName
	if vrf != nil {
		v.KeepAliveItems.VRF = vrf.Spec.Name
	}

	pcName, err := ShortNamePortChannel(pc.Spec.Name)
	if err != nil {
		return fmt.Errorf("vpc: failed to get short name for the port-channel interface %q: %w", pc.Spec.Name, err)
	}

	v.KeepAliveItems.PeerLinkItems.ID = pcName
	v.KeepAliveItems.PeerLinkItems.AdminSt = AdminStEnabled
	if vpcdomain.Spec.Peer.AdminState == v1alpha1.AdminStateDown {
		v.KeepAliveItems.PeerLinkItems.AdminSt = AdminStDisabled
	}
	sb.Patch(v)

	return p.Do(ctx, sb)
}

func (p *Provider) DeleteVPCDomain(ctx context.Context) error {
	v := new(VPCDomain)
	return p.client.Delete(ctx, v)
}

// GetStatusVPCDomain retrieves the current status of the vPC configuration on the device.
func (p *Provider) GetStatusVPCDomain(ctx context.Context) (VPCDomainStatus, error) {
	vdOper := new(VPCDomainOper)
	if err := p.client.GetState(ctx, vdOper); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return VPCDomainStatus{}, err
	}

	vpcSt := VPCDomainStatus{}

	// Cisco returns a string composed of values coming from a bitmask, see:
	// https://pubhub.devnetcloud.com/media/dme-docs-10-4-3/docs/System/vpc%3AKeepalive/
	// Healthy links have these values "operational,peer-was-alive"
	vpcSt.KeepAliveStatus = false
	vpcSt.KeepAliveStatusMsg = strings.Split(vdOper.KeepAliveItems.OperSt, ",")
	if peerIsAlive(vdOper.KeepAliveItems.OperSt) {
		vpcSt.KeepAliveStatus = true
	}
	if vdOper.KeepAliveItems.PeerUpTime != "Peer is not alive" {
		if uptime, err := parsePeerUptime(vdOper.KeepAliveItems.PeerUpTime); err == nil {
			vpcSt.PeerUptime = *uptime
		}
	}

	vpcSt.PeerStatus = false
	vpcSt.PeerStatusMsg = strings.Split(vdOper.PeerStQual, ",")
	if vdOper.PeerStQual == "success" {
		vpcSt.PeerStatus = true
	}
	switch vdOper.Role {
	case vpcRoleElectionNotDone:
		vpcSt.Role = nxv1alpha1.VPCDomainRoleUnknown
	case vpcRolePrimary:
		vpcSt.Role = nxv1alpha1.VPCDomainRolePrimary
	case vpcRoleSecondary:
		vpcSt.Role = nxv1alpha1.VPCDomainRoleSecondary
	case vpcRolePrimaryOperationalSecondary:
		vpcSt.Role = nxv1alpha1.VPCDomainRolePrimaryOperationalSecondary
	case vpcRoleSecondaryOperationalPrimary:
		vpcSt.Role = nxv1alpha1.VPCDomainRoleSecondaryOperationalPrimary
	default:
		vpcSt.Role = nxv1alpha1.VPCDomainRoleUnknown
	}
	return vpcSt, nil
}

type BorderGatewaySettingsRequest struct {
	BorderGateway   *nxv1alpha1.BorderGateway
	SourceInterface *v1alpha1.Interface
	Interconnects   []BorderGatewayInterconnect
	Peers           []BorderGatewayPeer
}

type BorderGatewayInterconnect struct {
	Interface *v1alpha1.Interface
	Tracking  nxv1alpha1.InterconnectTrackingType
}

type BorderGatewayPeer struct {
	BGPPeer  *v1alpha1.BGPPeer
	BGP      *v1alpha1.BGP
	PeerType nxv1alpha1.BGPPeerType
}

func (p *Provider) EnsureBorderGatewaySettings(ctx context.Context, req *BorderGatewaySettingsRequest) error {
	if err := p.client.GetConfig(ctx, new(NVE)); err != nil {
		if !errors.Is(err, gnmiext.ErrNil) {
			return err
		}
		return apistatus.NewFailedPreconditionError("border gateway: NVE interface nve1 must be configured on the device before border gateway settings can be realized")
	}

	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	f := new(Feature)
	f.Name = "bgp"
	f.AdminSt = AdminStEnabled
	sb.Update(f)

	f2 := new(Feature)
	f2.Name = "ifvlan"
	f2.AdminSt = AdminStEnabled
	sb.Update(f2)

	f3 := new(Feature)
	f3.Name = "vnsegment"
	f3.AdminSt = AdminStEnabled
	sb.Update(f3)

	f4 := new(Feature)
	f4.Name = "evpn"
	f4.AdminSt = AdminStEnabled
	sb.Update(f4)

	f5 := new(Feature)
	f5.Name = "nvo"
	f5.AdminSt = AdminStEnabled
	sb.Update(f5)

	bg := new(MultisiteItems)
	bg.AdminSt = AdminStEnabled
	if req.BorderGateway.Spec.AdminState == v1alpha1.AdminStateDown {
		bg.AdminSt = AdminStDisabled
	}
	bg.SiteID = strconv.FormatInt(req.BorderGateway.Spec.MultisiteID, 10)
	bg.DelayRestoreSeconds = int64(math.Round(req.BorderGateway.Spec.DelayRestoreTime.Seconds()))
	if bg.DelayRestoreSeconds < 30 || bg.DelayRestoreSeconds > 1000 {
		return apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
			Field:       "spec.delayRestoreTime",
			Description: fmt.Sprintf("delay restore time %d seconds is out of range, must be between 30 and 1000 seconds", bg.DelayRestoreSeconds),
		})
	}
	sb.Update(bg)

	sourceInterface, err := ShortName(req.SourceInterface.Spec.Name)
	if err != nil {
		return err
	}
	bgi := MultisiteBorderGatewayInterface(sourceInterface)
	sb.Update(&bgi)

	sc, err := buildStormControlItems(req.BorderGateway.Spec.StormControl)
	if err != nil {
		return err
	}

	currentSC := new(StormControlItems)
	if err := p.client.GetConfig(ctx, currentSC); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}
	if sc.EvpnStormControlList.Len() == 0 {
		if currentSC.EvpnStormControlList.Len() != 0 {
			sb.Delete(sc)
		}
	} else {
		for _, cur := range currentSC.EvpnStormControlList {
			if _, ok := sc.EvpnStormControlList[cur.Name]; !ok {
				sb.Delete(&StormControlItem{Name: cur.Name})
			}
		}
		sb.Patch(sc)
	}

	trackingItems := new(MultisiteIfTrackingItems)
	if err := p.client.GetConfig(ctx, trackingItems); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}
	peerItems := new(MultisitePeerItems)
	if err := p.client.GetConfig(ctx, peerItems); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}

	interconnects := make(map[string]BorderGatewayInterconnect, len(req.Interconnects))
	for _, ic := range req.Interconnects {
		name, err := ShortName(ic.Interface.Spec.Name)
		if err != nil {
			return err
		}
		interconnects[name] = ic
	}

	for _, intf := range trackingItems.PhysIfList {
		ic, ok := interconnects[intf.ID]
		if !ok {
			if intf.MultisiteIfTracking != nil {
				sb.Delete(&MultisiteIfTracking{IfName: intf.ID})
			}
			continue
		}

		if intf.MultisiteIfTracking == nil {
			intf.MultisiteIfTracking = new(MultisiteIfTracking)
		}
		intf.MultisiteIfTracking.IfName = intf.ID
		intf.MultisiteIfTracking.Tracking = MultisiteIfTrackingModeFrom(ic.Tracking)
		sb.Update(intf.MultisiteIfTracking)
	}

	addrs, err := borderGatewayPeerAddrs(req.Peers)
	if err != nil {
		return err
	}
	matched := make([]bool, len(addrs))

	for _, peer := range peerItems.PeerList {
		idx := slices.Index(addrs, peer.Addr)
		if idx == -1 {
			if peer.PeerType != "" {
				sb.Delete(&MultisitePeer{Addr: peer.Addr})
			}
			continue
		}

		matched[idx] = true
		sb.Update(&MultisitePeer{Addr: peer.Addr, PeerType: BorderGatewayPeerTypeFrom(req.Peers[idx].PeerType)})
	}
	for i, ok := range matched {
		if !ok {
			return apistatus.NewFailedPreconditionError(fmt.Sprintf("border gateway: BGP peer %q must be configured on the device before border gateway peer-type can be realized", cmp.Or(addrs[i], req.Peers[i].BGPPeer.Name)))
		}
	}

	return p.Do(ctx, sb)
}

func borderGatewayPeerAddrs(peers []BorderGatewayPeer) ([]string, error) {
	addrs := make([]string, len(peers))
	for i := range peers {
		addr := peerAddr(&peers[i].BGPPeer.Spec)
		if addr == "" {
			return nil, apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
				Field:       "spec.bgpPeerRefs",
				Description: fmt.Sprintf("BGP peer %q is unnumbered and cannot be used with BorderGateway", peers[i].BGPPeer.Name),
			})
		}
		if peers[i].BGP != nil && peers[i].BGP.Spec.VrfRef != nil {
			return nil, apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
				Field:       "spec.bgpPeerRefs",
				Description: fmt.Sprintf("BGP peer %q is in non-default VRF %q and cannot be used with BorderGateway", peers[i].BGPPeer.Name, peers[i].BGP.Spec.VrfRef.Name),
			})
		}
		addrs[i] = addr
	}
	return addrs, nil
}

func buildStormControlItems(entries []nxv1alpha1.StormControl) (*StormControlItems, error) {
	sc := new(StormControlItems)
	for _, cfg := range entries {
		ctrl := new(StormControlItem)
		f, err := strconv.ParseFloat(cfg.Level, 64)
		if err != nil {
			return nil, apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
				Field:       "spec.stormControl[*].level",
				Description: fmt.Sprintf("storm control level %q is not a valid floating-point percentage", cfg.Level),
			})
		}
		level := strconv.FormatFloat(f, 'f', -1, 64)
		if !strings.Contains(level, ".") {
			level += ".0"
		}
		ctrl.Floatlevel = level
		switch cfg.Traffic {
		case nxv1alpha1.TrafficTypeBroadcast:
			ctrl.Name = StormControlTypeBroadcast
		case nxv1alpha1.TrafficTypeMulticast:
			ctrl.Name = StormControlTypeMulticast
		case nxv1alpha1.TrafficTypeUnicast:
			ctrl.Name = StormControlTypeUnicast
		default:
			return nil, apistatus.NewUnsupportedFieldError(apistatus.FieldViolation{
				Field:       "spec.stormControl[*].traffic",
				Description: fmt.Sprintf("storm control traffic type %q is not supported on this platform", cfg.Traffic),
			})
		}
		sc.EvpnStormControlList.Set(ctrl)
	}
	return sc, nil
}

func (p *Provider) ResetBorderGatewaySettings(ctx context.Context) error {
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)
	sb.Delete(new(MultisiteItems), new(MultisiteBorderGatewayInterface), new(StormControlItems))

	trackingItems := new(MultisiteIfTrackingItems)
	if err := p.client.GetConfig(ctx, trackingItems); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}
	peerItems := new(MultisitePeerItems)
	if err := p.client.GetConfig(ctx, peerItems); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}
	for _, intf := range trackingItems.PhysIfList {
		if intf.MultisiteIfTracking != nil {
			sb.Delete(&MultisiteIfTracking{IfName: intf.ID})
		}
	}
	for _, peer := range peerItems.PeerList {
		if peer.PeerType != "" {
			sb.Delete(&MultisitePeer{Addr: peer.Addr})
		}
	}

	return p.Do(ctx, sb)
}

// EnsureNVE ensures that the NVE configuration on the device matches the desired state specified in the NVE custom resource.
// If no provider config is provided then the provider will use default settings.
func (p *Provider) EnsureNVE(ctx context.Context, req *provider.NVERequest) error {
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	f1 := new(Feature)
	f1.Name = "evpn"
	f1.AdminSt = AdminStEnabled
	sb.Update(f1)

	f2 := new(Feature)
	f2.Name = "nvo"
	f2.AdminSt = AdminStEnabled
	sb.Update(f2)

	if req.NVE.Spec.AnycastGateway != nil {
		f3 := new(Feature)
		f3.Name = "hmm"
		f3.AdminSt = AdminStEnabled
		sb.Update(f3)
	}

	if req.AnycastSourceInterface != nil && req.AnycastSourceInterface.Spec.Name == req.SourceInterface.Spec.Name {
		return errors.New("nve: anycast source interface cannot be the same as source interface")
	}

	sourceInterface, err := ShortName(req.SourceInterface.Spec.Name)
	if err != nil {
		return fmt.Errorf("nve: invalid source interface name %q: %w", req.SourceInterface.Spec.Name, err)
	}

	n := new(NVE)
	n.AdminSt = AdminStDisabled
	if req.NVE.Spec.AdminState == v1alpha1.AdminStateUp {
		n.AdminSt = AdminStEnabled
	}
	n.SourceInterface = sourceInterface

	if req.AnycastSourceInterface != nil {
		anycastInterface, err := ShortName(req.AnycastSourceInterface.Spec.Name)
		if err != nil {
			return fmt.Errorf("nve: invalid anycast source interface name %q: %w", req.AnycastSourceInterface.Spec.Name, err)
		}
		n.AnycastInterface = NewOption(anycastInterface)
	}
	if req.NVE.Spec.MulticastGroups != nil && req.NVE.Spec.MulticastGroups.L2 != nil {
		n.McastGroupL2 = NewOption(req.NVE.Spec.MulticastGroups.L2.Addr().String())
	}
	if req.NVE.Spec.MulticastGroups != nil && req.NVE.Spec.MulticastGroups.L3 != nil {
		n.McastGroupL3 = NewOption(req.NVE.Spec.MulticastGroups.L3.Addr().String())
	}

	n.SuppressARP = req.NVE.Spec.SuppressARP

	switch req.NVE.Spec.HostReachability {
	case v1alpha1.HostReachabilityTypeBGP:
		n.HostReach = HostReachBGP
	case v1alpha1.HostReachabilityTypeFloodAndLearn:
		n.HostReach = HostReachFloodAndLearn
	default:
		return fmt.Errorf("invalid evpn host reachability type %q", req.NVE.Spec.HostReachability)
	}

	// defaults in this provider
	n.AdvertiseVmac = false
	n.HoldDownTime = 180

	vc := new(nxv1alpha1.NetworkVirtualizationEdgeConfig)
	if req.ProviderConfig != nil {
		if err := req.ProviderConfig.Into(vc); err != nil {
			return fmt.Errorf("failed to decode provider config: %w", err)
		}
		n.HoldDownTime = uint16(vc.Spec.HoldDownTime) // #nosec G115 -- kubebuilder validation
		n.AdvertiseVmac = vc.Spec.AdvertiseVirtualMAC
	}

	sb.Patch(n)

	iv := new(NVEInfraVLANs)
	for _, ivList := range vc.Spec.InfraVLANs {
		if ivList.ID != 0 {
			iv.InfraVLANList.Set(&NVEInfraVLAN{ID: uint32(ivList.ID)}) // #nosec G115 -- kubebuilder validation
			continue
		}
		for i := ivList.RangeMin; i <= ivList.RangeMax; i++ {
			iv.InfraVLANList.Set(&NVEInfraVLAN{ID: uint32(i)}) // #nosec G115 -- kubebuilder validation
		}
	}

	infraVLANs := make([]int16, 0, iv.InfraVLANList.Len())
	for _, vlan := range iv.InfraVLANList {
		infraVLANs = append(infraVLANs, int16(vlan.ID)) // #nosec G115 -- kubebuilder validation
	}
	if len(infraVLANs) > 0 {
		if err := p.ValidateReservedVLANs(ctx, infraVLANs); err != nil {
			return err
		}
	}

	// Patch desired entries and delete stale ones because parent patches only merge lists.
	current := new(NVEInfraVLANs)
	if err := p.client.GetConfig(ctx, current); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}
	for _, vlan := range iv.InfraVLANList {
		sb.Patch(vlan)
	}
	for _, vlan := range current.InfraVLANList {
		if _, ok := iv.InfraVLANList.Get(vlan.Key()); !ok {
			sb.Delete(vlan)
		}
	}

	ag := new(FabricFwd)
	ag.AdminSt = AdminStDisabled
	if req.NVE.Spec.AnycastGateway != nil {
		ag.AdminSt = AdminStEnabled
		ag.Address = strings.ToUpper(req.NVE.Spec.AnycastGateway.VirtualMAC)
	}
	sb.Patch(ag)

	return p.Do(ctx, sb)
}

func (p *Provider) DeleteNVE(ctx context.Context) error {
	v := new(NVE)
	iv := new(NVEInfraVLANs)
	av := new(FabricFwd)
	return p.client.Delete(ctx, v, iv, av)
}

// GetNVEStatus retrieves the operational status of the NVE configuration on the device.
func (p *Provider) GetNVEStatus(ctx context.Context, req *provider.NVERequest) (provider.NVEStatus, error) {
	s := provider.NVEStatus{}

	op := new(NVEOper)
	if err := p.client.GetState(ctx, op); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return provider.NVEStatus{}, err
	}
	s.OperStatus = op.OperSt == OperStUp

	n := new(NVE)
	if err := p.client.GetConfig(ctx, n); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return provider.NVEStatus{}, err
	}
	s.SourceInterfaceName = n.SourceInterface
	if n.AnycastInterface.Value != nil {
		s.AnycastSourceInterfaceName = *n.AnycastInterface.Value
	}
	switch n.HostReach {
	case HostReachBGP:
		s.HostReachabilityType = "BGP"
	case HostReachFloodAndLearn:
		s.HostReachabilityType = "FloodAndLearn"
	case HostReachController:
		s.HostReachabilityType = "Controller"
	case HostReachOpenFlow:
		s.HostReachabilityType = "OpenFlow"
	case HostReachOpenFlowIR:
		s.HostReachabilityType = "OpenFlowIR"
	default:
		// unknown type, return as empty
	}
	return s, nil
}

func (p *Provider) EnsureLLDP(ctx context.Context, req *provider.LLDPRequest) error {
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	f := new(Feature)
	f.Name = "lldp"
	f.AdminSt = AdminStEnabled
	if req.LLDP.Spec.AdminState == v1alpha1.AdminStateDown {
		f.AdminSt = AdminStDisabled
	}
	sb.Update(f)

	// if LLDP is disabled, skip the rest of the configuration since device will reject further LLDP-related configuration
	if f.AdminSt == AdminStDisabled {
		return p.Do(ctx, sb)
	}

	// return error if interfaces are referenced but not provided in the request
	if len(req.Interfaces) != len(req.LLDP.Spec.InterfaceRefs) {
		return errors.New("lldp: number of interfaces in the request does not match the number of interface references in LLDP .spec")
	}

	l := new(LLDP)
	l.Default()

	if req.ProviderConfig != nil {
		var cfg nxv1alpha1.LLDPConfig
		if err := req.ProviderConfig.Into(&cfg); err != nil {
			return fmt.Errorf("failed to decode provider config: %w", err)
		}
		if cfg.Spec.InitDelay != 0 {
			l.InitDelay = uint16(cfg.Spec.InitDelay) //nolint:gosec
		}
		if cfg.Spec.HoldTime != 0 {
			l.HoldTime = uint16(cfg.Spec.HoldTime) //nolint:gosec
		}
	}
	sb.Patch(l)

	interfaceMap := make(map[string]*v1alpha1.Interface, len(req.Interfaces))
	for _, intf := range req.Interfaces {
		interfaceMap[intf.Name] = intf
	}

	var hasPortChannel bool
	var desired gnmiext.List[string, *LLDPIfItem]
	for _, ifRef := range req.LLDP.Spec.InterfaceRefs {
		intf, ok := interfaceMap[ifRef.Name]
		if !ok {
			available := slices.Sorted(maps.Keys(interfaceMap))
			return fmt.Errorf("lldp: interface %q not found in request (available interfaces: %v)", ifRef.Name, available)
		}

		item := new(LLDPIfItem)
		name, err := ShortName(intf.Spec.Name)
		if err != nil {
			return fmt.Errorf("lldp: failed to get short name for interface %q: %w", intf.Spec.Name, err)
		}
		item.InterfaceName = name

		if !hasPortChannel && intf.Spec.Type == v1alpha1.InterfaceTypeAggregate {
			hasPortChannel = true
		}

		item.AdminRxSt = AdminStEnabled
		item.AdminTxSt = AdminStEnabled

		// Set admin state based on the interface-level admin state from LLDP spec
		if ifRef.AdminState == v1alpha1.AdminStateDown {
			item.AdminRxSt = AdminStDisabled
			item.AdminTxSt = AdminStDisabled
		}

		desired.Set(item)
	}

	if hasPortChannel {
		l.PCEnable = AdminStEnabled
		// Disable the dcbxp optional TLV when port-channels are referenced.
		// The device rejects LLDP on port-channel interfaces with:
		//   "Please disable dcbx using 'no lldp tlv-select dcbxp' before
		//    using LLDP on Port-channels."
		l.OptTlvSel &^= LLDPOptTLVDcbxp
	}

	// Patch desired entries and delete stale ones because parent patches only merge lists.
	current := new(LLDPIfItems)
	if err := p.client.GetConfig(ctx, current); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}

	for _, item := range desired {
		sb.Patch(item)
	}
	// Only delete stale entries whose config differs from the platform default.
	// The device populates lldpIf items for every interface with default values,
	// so we need to compare with the default values to avoid needlessly resetting
	// all interfaces to default values on every reconcile.
	for _, item := range current.IfList {
		if _, ok := desired.Get(item.Key()); !ok {
			def := &LLDPIfItem{InterfaceName: item.Key()}
			def.Default()
			if *item != *def {
				sb.Delete(item)
			}
		}
	}

	return p.Do(ctx, sb)
}

func (p *Provider) DeleteLLDP(ctx context.Context) error {
	if err := p.client.Delete(ctx, new(LLDP)); err != nil {
		return err
	}
	f := new(Feature)
	f.Name = "lldp"
	f.AdminSt = AdminStDisabled
	return p.client.Update(ctx, f)
}

func (p *Provider) GetLLDPStatus(ctx context.Context, req *provider.LLDPRequest) (provider.LLDPStatus, error) {
	s := provider.LLDPStatus{}

	op := new(LLDPOper)
	if err := p.client.GetState(ctx, op); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return provider.LLDPStatus{}, err
	}
	s.OperStatus = op.OperSt == OperSt(AdminStEnabled)

	return s, nil
}

// EnsureDHCPRelay configures DHCP relay for the specified interfaces.
func (p *Provider) EnsureDHCPRelay(ctx context.Context, req *provider.DHCPRelayRequest) error {
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	f := new(Feature)
	f.Name = FeatureDHCP
	f.AdminSt = AdminStEnabled
	sb.Update(f)

	// Decode the optional NX-OS provider config carrying per-interface relay settings.
	var cfg nxv1alpha1.DHCPRelayConfig
	if req.ProviderConfig != nil {
		if err := req.ProviderConfig.Into(&cfg); err != nil {
			return fmt.Errorf("dhcp relay: failed to decode provider config: %w", err)
		}
	}
	var sourceInterface string
	if cfg.Spec.SourceInterfaceName != "" {
		s, err := ShortName(cfg.Spec.SourceInterfaceName)
		if err != nil {
			return fmt.Errorf("dhcp relay: failed to get short name for source interface %q: %w", cfg.Spec.SourceInterfaceName, err)
		}
		sourceInterface = s
	}

	// relayFor generates per-interface relay config
	relayFor := func(intfName string) (*DHCPRelay, error) {
		name, err := ShortName(intfName)
		if err != nil {
			return nil, fmt.Errorf("dhcp relay: failed to get short name for interface %q: %w", intfName, err)
		}
		relay := &DHCPRelay{ID: name}
		for _, addr := range req.DHCPRelay.Spec.Servers {
			a, err := netip.ParseAddr(addr)
			if err != nil {
				return nil, fmt.Errorf("dhcp relay: invalid server address %q: %w", addr, err)
			}
			srv := &DHCPRelayServer{Address: a, Vrf: "!unspecified"}
			if req.VRF != nil {
				srv.Vrf = req.VRF.Spec.Name
			}
			relay.AddrItems.AddrList.Set(srv)
		}
		relay.InformationTrustedEnabled = cfg.Spec.InformationTrusted
		relay.SrcIfItems.SourceInterface = sourceInterface
		return relay, nil
	}

	// deprecated path
	if req.Interface == nil {
		dhcp := new(DHCPRelayConfig)
		for _, intf := range req.Interfaces {
			relay, err := relayFor(intf.Spec.Name)
			if err != nil {
				return err
			}
			dhcp.RelayIfList.Set(relay)
		}
		sb.Update(dhcp)
		return p.Do(ctx, sb)
	}

	relay, err := relayFor(req.Interface.Spec.Name)
	if err != nil {
		return err
	}
	sb.Update(relay)
	return p.Do(ctx, sb)
}

// DeleteDHCPRelay removes DHCP relay configuration from the device.
func (p *Provider) DeleteDHCPRelay(ctx context.Context, req *provider.DeleteDHCPRelayRequest) error {
	// deprecated path
	if len(req.DHCPRelay.Spec.InterfaceRefs) > 0 { //nolint:staticcheck
		return p.client.Delete(ctx, new(DHCPRelayConfig))
	}

	// normal path
	ifName, err := ShortName(req.Interface.Spec.Name)
	if err != nil {
		return fmt.Errorf("dhcp relay: failed to get short name for interface %q: %w", req.Interface.Spec.Name, err)
	}
	relay := &DHCPRelay{ID: ifName}
	return p.client.Delete(ctx, relay)
}

func (p *Provider) EnsureEthernetSegment(ctx context.Context, req *provider.EnsureEthernetSegmentRequest) error {
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	if req.EthernetSegment.Spec.RedundancyMode == v1alpha1.RedundancyModeSingleActive {
		return apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
			Field:       "spec.redundancyMode",
			Description: "NX-OS only supports AllActive redundancy mode for Ethernet Segments",
		})
	}

	switch req.EthernetSegment.Spec.ESIType {
	case v1alpha1.ESITypeArbitrary, v1alpha1.ESITypeMAC:
		// supported
	default:
		return apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
			Field:       "spec.esiType",
			Description: fmt.Sprintf("NX-OS only supports Arbitrary (Type 0) and MAC (Type 3) ESI types, got %q", req.EthernetSegment.Spec.ESIType),
		})
	}

	if df := req.EthernetSegment.Spec.DesignatedForwarder; df != nil {
		switch df.ElectionMode {
		case v1alpha1.DFElectionModeDefault:
			// supported
		default:
			return apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
				Field:       "spec.designatedForwarder.electionMode",
				Description: fmt.Sprintf("NX-OS only supports Default (modulo) DF election mode, got %q", df.ElectionMode),
			})
		}
	}

	vpc := &Feature{Name: "vpc"}
	if err := p.client.GetConfig(ctx, vpc); err == nil && vpc.AdminSt == AdminStEnabled {
		return apistatus.NewFailedPreconditionError("ethernet segment: EVPN multihoming cannot be used together with vPC on the same device")
	}

	name, err := ShortName(req.Interface.Spec.Name)
	if err != nil {
		return err
	}

	f := new(Feature)
	f.Name = "evpn"
	f.AdminSt = AdminStEnabled
	sb.Update(f)

	mh := new(MultihomingItems)
	mh.AdminSt = AdminStEnabled
	mh.EadEviRoute = true
	mh.DfElectionMode = DfElectModeModulo
	mh.DfElectionTime = "3.0"
	if df := req.EthernetSegment.Spec.DesignatedForwarder; df != nil && df.ElectionWaitTime != nil {
		mh.DfElectionTime = fmt.Sprintf("%g", df.ElectionWaitTime.Seconds())
	}
	var cfg nxv1alpha1.EthernetSegmentConfig
	if req.ProviderConfig != nil {
		if err := req.ProviderConfig.Into(&cfg); err != nil {
			return err
		}
	}
	if ip := cfg.Spec.FRRAnycastSourceIP; ip != "" {
		addr, err := netip.ParseAddr(ip)
		if err != nil {
			return apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
				Field:       "spec.frrAnycastSourceIP",
				Description: fmt.Sprintf("invalid IP address %q", ip),
			})
		}
		mh.FrrAnycastSrcIP = NewOption(addr.String())
	}
	sb.Patch(mh)

	mm := new(EvpnMulticastItems)
	mm.State = AdminStEnabled
	sb.Patch(mm)

	es := new(EthernetSegmentItems)
	es.ID = name
	es.Type = EthernetSegmentTypeNative

	hex := strings.ReplaceAll(req.EthernetSegment.Spec.ESI, ":", "")
	switch req.EthernetSegment.Spec.ESIType {
	case v1alpha1.ESITypeArbitrary:
		es.ESI = NewOption(hex[0:4] + "." + hex[4:8] + "." + hex[8:12] + "." + hex[12:16] + "." + hex[16:20])
	case v1alpha1.ESITypeMAC:
		if req.EthernetSegment.Spec.ESI != "" {
			mac := hex[2:14]
			es.SysMac = NewOption(mac[0:2] + ":" + mac[2:4] + ":" + mac[4:6] + ":" + mac[6:8] + ":" + mac[8:10] + ":" + mac[10:12])
			d, err := strconv.ParseUint(hex[14:20], 16, 24)
			if err != nil {
				return fmt.Errorf("failed to parse ESI local discriminator: %w", err)
			}
			es.LocalIdentifier = uint32(d)
		} else {
			es.SysMacInherit = true
			es.LocalIdentifierInherit = true
		}
	case v1alpha1.ESITypeLACP, v1alpha1.ESITypeMST, v1alpha1.ESITypeRouterID, v1alpha1.ESITypeAS:
		return fmt.Errorf("ESI type %s is not supported by this provider", req.EthernetSegment.Spec.ESIType)
	}
	sb.Patch(es)

	return p.Do(ctx, sb)
}

func (p *Provider) DeleteEthernetSegment(ctx context.Context, req *provider.DeleteEthernetSegmentRequest) error {
	name, err := ShortName(req.Interface.Spec.Name)
	if err != nil {
		return err
	}

	es := &EthernetSegmentItems{ID: name}
	return p.client.Delete(ctx, es)
}

func (p *Provider) GetEthernetSegmentStatus(ctx context.Context, req *provider.EthernetSegmentStatusRequest) (provider.EthernetSegmentStatus, error) {
	name, err := ShortName(req.Interface.Spec.Name)
	if err != nil {
		return provider.EthernetSegmentStatus{}, err
	}

	res, err := p.nxapi.Do(ctx, nxapi.NewRequest("show nve ethernet-segment summary"))
	if err != nil {
		return provider.EthernetSegmentStatus{}, err
	}
	if len(res) == 0 {
		return provider.EthernetSegmentStatus{}, nil
	}

	var resp EthernetSegmentResponse
	if err := json.Unmarshal(res[0], &resp); err != nil {
		return provider.EthernetSegmentStatus{}, err
	}

	var row *EthernetSegmentRow
	for i := range resp.Table.Row {
		short, err := ShortName(resp.Table.Row[i].Interface)
		if err != nil {
			continue
		}
		if short == name {
			row = &resp.Table.Row[i]
			break
		}
	}
	if row == nil || row.ESI == "" {
		return provider.EthernetSegmentStatus{}, nil
	}

	// Convert dotted-quad ESI (e.g. "0300.0034.5634.5600.0001") to colon-hex.
	hex := strings.ReplaceAll(row.ESI, ".", "")
	if len(hex) != 20 {
		return provider.EthernetSegmentStatus{}, fmt.Errorf("invalid ESI format: %q", row.ESI)
	}

	parts := make([]string, 10)
	for i := range 10 {
		parts[i] = hex[i*2 : i*2+2]
	}

	return provider.EthernetSegmentStatus{
		ESI:        strings.Join(parts, ":"),
		OperStatus: strings.EqualFold(row.ESState, string(OperStUp)),
	}, nil
}

func (p *Provider) EnsureAAA(ctx context.Context, req *provider.EnsureAAARequest) error { //nolint:gocyclo
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	var cfg nxv1alpha1.AAAConfig
	if req.ProviderConfig != nil {
		if err := req.ProviderConfig.Into(&cfg); err != nil {
			return err
		}
	}

	desiredTACACS := map[string]struct{}{}
	desiredRADIUS := map[string]struct{}{}

	for _, group := range req.AAA.Spec.ServerGroups {
		switch group.Type {
		case v1alpha1.AAAServerGroupTypeTACACS:
			sb.Update(&Feature{Name: "tacacsplus", AdminSt: AdminStEnabled})
			for _, server := range group.Servers {
				desiredTACACS[server.Address] = struct{}{}
				srv := &TacacsPlusProvider{
					Name:    server.Address,
					Port:    server.TACACS.Port,
					KeyEnc:  "inherit-from-global",
					Timeout: 0,
				}
				if cfg.Spec.KeyEncryption != "" {
					srv.KeyEnc = MapKeyEncryption(cfg.Spec.KeyEncryption)
				}
				if key, ok := req.TACACSServerKeys[server.Address]; ok {
					srv.Key = NewOption(key)
				}
				if server.Timeout != nil {
					srv.Timeout = int32(server.Timeout.Seconds())
				}
				sb.Update(srv)
			}
			grp := &TacacsPlusProviderGroup{
				Name: group.Name,
				Vrf:  DefaultVRFName,
			}
			if group.VrfName != "" {
				grp.Vrf = group.VrfName
			}
			if group.SourceInterfaceName != "" {
				grp.SrcIf = NewOption(group.SourceInterfaceName)
			}
			for _, server := range group.Servers {
				grp.ProviderRefItems.ProviderRefList.Set(&TacacsPlusProviderRef{Name: server.Address})
			}

			sb.Update(grp)

		case v1alpha1.AAAServerGroupTypeRADIUS:
			for _, server := range group.Servers {
				desiredRADIUS[server.Address] = struct{}{}
				srv := &RadiusProvider{
					Name:     server.Address,
					AuthPort: server.RADIUS.AuthenticationPort,
					AcctPort: server.RADIUS.AccountingPort,
					KeyEnc:   "inherit-from-global",
					Timeout:  5,
				}
				if cfg.Spec.RADIUSKeyEncryption != "" {
					srv.KeyEnc = MapRADIUSKeyEncryption(cfg.Spec.RADIUSKeyEncryption)
				}
				if key, ok := req.RADIUSServerKeys[server.Address]; ok {
					srv.Key = NewOption(key)
				}
				if server.Timeout != nil {
					srv.Timeout = int32(server.Timeout.Seconds())
				}
				sb.Update(srv)
			}
			grp := &RadiusProviderGroup{
				Name: group.Name,
				Vrf:  DefaultVRFName,
			}
			if group.VrfName != "" {
				grp.Vrf = group.VrfName
			}
			if group.SourceInterfaceName != "" {
				grp.SrcIf = NewOption(group.SourceInterfaceName)
			}
			for _, server := range group.Servers {
				grp.ProviderRefItems.ProviderRefList.Set(&RadiusProviderRef{Name: server.Address})
			}
			sb.Update(grp)
		}
	}

	auth := &AAADefaultAuth{Realm: AAARealmLocal, Local: AAAValueYes, Fallback: AAAValueYes}
	if req.AAA.Spec.Authentication != nil && len(req.AAA.Spec.Authentication.Methods) > 0 {
		methods := req.AAA.Spec.Authentication.Methods
		auth = &AAADefaultAuth{
			ErrEn:    cfg.Spec.LoginErrorEnable,
			Fallback: MapFallbackFromMethodList(methods),
			Local:    MapLocalFromMethodList(methods),
			Realm:    MapRealmFromMethodType(methods[0].Type),
		}
		if methods[0].Type == v1alpha1.AAAMethodTypeGroup {
			auth.Realm = MapRealmFromGroup(methods[0].GroupName, req.AAA.Spec.ServerGroups)
			auth.ProviderGroup = methods[0].GroupName
		}
	}
	sb.Update(auth)

	console := &AAAConsoleAuth{Realm: AAARealmLocal, Local: AAAValueYes, Fallback: AAAValueYes}
	if cfg.Spec.ConsoleAuthentication != nil && len(cfg.Spec.ConsoleAuthentication.Methods) > 0 {
		methods := cfg.Spec.ConsoleAuthentication.Methods
		console = &AAAConsoleAuth{
			ErrEn:    cfg.Spec.LoginErrorEnable,
			Fallback: MapFallbackFromMethodList(methods),
			Local:    MapLocalFromMethodList(methods),
			Realm:    MapRealmFromMethodType(methods[0].Type),
		}
		if methods[0].Type == v1alpha1.AAAMethodTypeGroup {
			console.Realm = MapRealmFromGroup(methods[0].GroupName, req.AAA.Spec.ServerGroups)
			console.ProviderGroup = methods[0].GroupName
		}
	}
	sb.Update(console)

	author := &AAADefaultAuthor{CmdType: "config", LocalRbac: true}
	if req.AAA.Spec.Authorization != nil && len(req.AAA.Spec.Authorization.Methods) > 0 {
		methods := req.AAA.Spec.Authorization.Methods
		author = &AAADefaultAuthor{
			CmdType:   "config",
			LocalRbac: MapLocalFromMethodList(methods) == AAAValueYes,
		}
		if methods[0].Type == v1alpha1.AAAMethodTypeGroup {
			author.ProviderGroup = methods[0].GroupName
		}
	}
	sb.Update(author)

	acc := &AAADefaultAcc{Realm: AAARealmLocal, LocalRbac: true}
	if req.AAA.Spec.Accounting != nil && len(req.AAA.Spec.Accounting.Methods) > 0 {
		methods := req.AAA.Spec.Accounting.Methods
		acc = &AAADefaultAcc{
			LocalRbac: MapLocalFromMethodList(methods) == AAAValueYes,
			Realm:     MapRealmFromMethodType(methods[0].Type),
		}
		if methods[0].Type == v1alpha1.AAAMethodTypeGroup {
			acc.Realm = MapRealmFromGroup(methods[0].GroupName, req.AAA.Spec.ServerGroups)
			acc.ProviderGroup = methods[0].GroupName
		}
	}
	sb.Update(acc)

	// Fetch current server lists before applying desired state to compute stale entries.
	currentTACACS := new(TacacsPlusProviderItems)
	if err := p.client.GetConfig(ctx, currentTACACS); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}
	currentRADIUS := new(RadiusProviderItems)
	if err := p.client.GetConfig(ctx, currentRADIUS); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}

	// Apply the desired config first so that group ProviderRef-lists no longer
	// reference servers we are about to remove.
	if err := p.Do(ctx, sb); err != nil {
		return err
	}

	// Remove server host entries no longer in the spec. The updates above already
	// dropped stale entries from the group ProviderRef-lists, so the deletes below
	// are safe (NX-OS rejects deleting a server that is still group-referenced).
	sb = new(gnmiext.SetBuilder).Limit(maxSetOperations)
	for i := range currentTACACS.ProviderList {
		if _, ok := desiredTACACS[currentTACACS.ProviderList[i].Name]; !ok {
			sb.Delete(&TacacsPlusProvider{Name: currentTACACS.ProviderList[i].Name})
		}
	}
	for i := range currentRADIUS.ProviderList {
		if _, ok := desiredRADIUS[currentRADIUS.ProviderList[i].Name]; !ok {
			sb.Delete(&RadiusProvider{Name: currentRADIUS.ProviderList[i].Name})
		}
	}
	return p.Do(ctx, sb)
}

func (p *Provider) DeleteAAA(ctx context.Context, req *provider.DeleteAAARequest) error {
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	// Reset auth realms to local before deleting groups. NX-OS may leave auth
	// in a broken state if the referenced provider group is removed while still active.
	sb.Update(
		&AAADefaultAcc{Realm: AAARealmLocal, LocalRbac: true},
		&AAADefaultAuthor{CmdType: "config", LocalRbac: true},
		&AAADefaultAuth{Realm: AAARealmLocal, Local: AAAValueYes, Fallback: AAAValueYes},
		&AAAConsoleAuth{Realm: AAARealmLocal, Local: AAAValueYes, Fallback: AAAValueYes},
		// Trying to delete the RadiusProviderGroup-list fails with 'default group radius delete not allowed',
		// hence we replace with the default value.
		&RadiusProviderGroupItems{
			GroupList: []RadiusProviderGroup{{
				Name: "radius",
				Vrf:  DefaultVRFName,
			}},
		},
	)

	// Delete all TACACS+ and RADIUS server groups and servers.
	// Groups must precede servers in the delete to avoid reference violations.
	sb.Delete(
		new(TacacsPlusProviderGroupItems),
		new(TacacsPlusProviderItems),
		new(RadiusProviderItems),
	)

	// Disable the TACACS feature. Per the gNMI specification, a single Set
	// request processes operations in order: deletes, then replaces, then
	// updates. Since the feature deactivation is an update, it will be applied
	// after the deletions above within the same request.
	sb.Update(&Feature{Name: "tacacsplus", AdminSt: AdminStDisabled})

	return p.Do(ctx, sb)
}

// InterfaceIPAddr retrieves an IP address of the requested family associated with the specified interface and VRF.
// If the interface is not found or does not have an IP address of that family assigned, an error is returned.
func (p *Provider) InterfaceIPAddr(ctx context.Context, name, vrf string, isIPv6 bool) (string, error) {
	short, err := ShortName(name)
	if err != nil {
		return "", err
	}
	if vrf == "" {
		vrf = DefaultVRFName
	}
	addr := &AddrItem{ID: short, Vrf: vrf, Is6: isIPv6}
	if err := p.client.GetConfig(ctx, addr); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return "", fmt.Errorf("failed to get IP address for interface %q in VRF %q: %w", name, vrf, err)
	}
	if !isIPv6 && addr.Unnumbered != "" {
		return p.InterfaceIPAddr(ctx, addr.Unnumbered, vrf, false)
	}
	items := &IntfAddrItems{ID: short, Vrf: vrf, Is6: isIPv6}
	if err := p.client.GetConfig(ctx, items); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return "", fmt.Errorf("failed to get IP address for interface %q in VRF %q: %w", name, vrf, err)
	}
	for _, a := range items.AddrList {
		if a.Type == IntfAddrTypePrimary {
			ip, _, _ := strings.Cut(a.Addr, "/")
			return ip, nil
		}
	}
	family := "IPv4"
	if isIPv6 {
		family = "IPv6"
	}
	return "", apistatus.NewFailedPreconditionError(fmt.Sprintf("interface %q in VRF %q has no %s address configured", name, vrf, family))
}

func (p *Provider) Ping(ctx context.Context, req *provider.PingRequest) (*provider.PingStats, error) {
	r := &systempb.PingRequest{
		Destination: req.Address,
	}
	if req.SourceInterface != "" {
		destination, err := netip.ParseAddr(req.Address)
		if err != nil {
			return nil, fmt.Errorf("invalid ping destination %q: %w", req.Address, err)
		}
		addr, err := p.InterfaceIPAddr(ctx, req.SourceInterface, req.VRF, destination.Is6())
		if err != nil {
			return nil, err
		}
		r.Source = addr
	}
	if req.VRF != "" {
		r.NetworkInstance = req.VRF
	}
	if req.Count > 0 {
		r.Count = req.Count
	}
	if req.PacketSize > 0 {
		r.Size = req.PacketSize
	}
	if req.Timeout > 0 {
		r.Wait = req.Timeout.Nanoseconds()
	}
	stream, err := systempb.NewSystemClient(p.conn).Ping(ctx, r, grpc.WaitForReady(true))
	if err != nil {
		return nil, err
	}
	// The gNOI Ping RPC is server-streaming. Each message is either a per-packet
	// response or a final summary, so we read until the stream is closed and return
	// use the last message for the statistics. As per the gNOI spec, the response
	// must contain at least one message and provide summary statistics.
	// See: https://github.com/openconfig/gnoi/blob/main/system/system.proto#L37-L41
	var res *systempb.PingResponse
	for {
		resp, err := stream.Recv()
		// gRPC returns io.EOF when the server closes the stream successfully.
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		res = resp
	}
	if res == nil {
		return nil, fmt.Errorf("ping to %s returned no response", req.Address)
	}
	return &provider.PingStats{
		Sent:     res.GetSent(),
		Received: res.GetReceived(),
		MinTime:  time.Duration(res.GetMinTime()),
		AvgTime:  time.Duration(res.GetAvgTime()),
		MaxTime:  time.Duration(res.GetMaxTime()),
	}, nil
}

func (p *Provider) GetMACTable(ctx context.Context, req *provider.MACTableRequest) ([]provider.MACTableEntry, error) {
	cmd := "show mac address-table"
	if req.VLAN > 0 {
		cmd = fmt.Sprintf("show mac address-table vlan %d", req.VLAN)
	}
	res, err := p.nxapi.Do(ctx, nxapi.NewRequest(cmd))
	if err != nil {
		return nil, err
	}
	if len(res) == 0 {
		return nil, nil
	}
	var raw struct {
		Table struct {
			Row macTableRows `json:"ROW_mac_address"`
		} `json:"TABLE_mac_address"`
	}
	if err := json.Unmarshal(res[0], &raw); err != nil {
		return nil, err
	}
	entries := make([]provider.MACTableEntry, len(raw.Table.Row))
	for i, row := range raw.Table.Row {
		entries[i] = provider.MACTableEntry{
			MACAddress: NormalizeMACAddress(row.MACAddr),
		}
	}
	return entries, nil
}

func (p *Provider) GetRouteTable(ctx context.Context, req *provider.RouteTableRequest) ([]provider.RouteEntry, error) {
	cmd := "show ip route"
	if req.VRF != "" {
		cmd = "show ip route vrf " + req.VRF
	}
	res, err := p.nxapi.Do(ctx, nxapi.NewRequest(cmd))
	if err != nil {
		return nil, err
	}
	if len(res) == 0 {
		return nil, nil
	}
	var raw struct {
		Table struct {
			Row routeVRFRow `json:"ROW_vrf"`
		} `json:"TABLE_vrf"`
	}
	if err := json.Unmarshal(res[0], &raw); err != nil {
		return nil, err
	}
	var entries []provider.RouteEntry
	for _, prefix := range raw.Table.Row.AddrFamily.Row.Prefixes.Row {
		entries = append(entries, provider.RouteEntry{
			Prefix: prefix.Prefix,
		})
	}
	return entries, nil
}

func (p *Provider) GetVTEPPeers(ctx context.Context, _ *provider.VTEPPeersRequest) ([]provider.VTEPPeer, error) {
	res, err := p.nxapi.Do(ctx, nxapi.NewRequest("show nve peers"))
	if err != nil {
		return nil, err
	}
	if len(res) == 0 {
		return nil, nil
	}
	var raw struct {
		Table struct {
			Row nvePeerRows `json:"ROW_nve_peers"`
		} `json:"TABLE_nve_peers"`
	}
	if err := json.Unmarshal(res[0], &raw); err != nil {
		return nil, err
	}
	peers := make([]provider.VTEPPeer, 0, len(raw.Table.Row))
	for _, row := range raw.Table.Row {
		peers = append(peers, provider.VTEPPeer{
			PeerIP:     row.PeerIP,
			OperStatus: row.PeerState == "Up",
		})
	}
	return peers, nil
}

type macTableRow struct {
	MACAddr string `json:"disp_mac_addr"`
}

type macTableRows []macTableRow

func (r *macTableRows) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '{' {
		var single macTableRow
		if err := json.Unmarshal(data, &single); err != nil {
			return err
		}
		*r = []macTableRow{single}
		return nil
	}
	return json.Unmarshal(data, (*[]macTableRow)(r))
}

type routeVRFRow struct {
	AddrFamily struct {
		Row routeAddrFamilyRow `json:"ROW_addrf"`
	} `json:"TABLE_addrf"`
}

type routeAddrFamilyRow struct {
	Prefixes struct {
		Row routePrefixRows `json:"ROW_prefix"`
	} `json:"TABLE_prefix"`
}

type routePrefixRow struct {
	Prefix string `json:"ipprefix"`
}

type routePrefixRows []routePrefixRow

func (r *routePrefixRows) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '{' {
		var single routePrefixRow
		if err := json.Unmarshal(data, &single); err != nil {
			return err
		}
		*r = []routePrefixRow{single}
		return nil
	}
	return json.Unmarshal(data, (*[]routePrefixRow)(r))
}

type nvePeerRow struct {
	PeerIP    string `json:"peer-ip"`
	PeerState string `json:"peer-state"`
}

type nvePeerRows []nvePeerRow

func (r *nvePeerRows) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '{' {
		var single nvePeerRow
		if err := json.Unmarshal(data, &single); err != nil {
			return err
		}
		*r = []nvePeerRow{single}
		return nil
	}
	return json.Unmarshal(data, (*[]nvePeerRow)(r))
}

// NormalizeMACAddress converts a MAC address from NX-OS dotted format
// (e.g., "0000.0000.0001") to colon-separated format (e.g., "00:00:00:00:00:01").
func NormalizeMACAddress(mac string) string {
	h := strings.ReplaceAll(mac, ".", "")
	h = strings.ReplaceAll(h, ":", "")
	h = strings.ReplaceAll(h, "-", "")
	if len(h) != 12 {
		return mac
	}
	return fmt.Sprintf("%s:%s:%s:%s:%s:%s", h[0:2], h[2:4], h[4:6], h[6:8], h[8:10], h[10:12])
}

func (p *Provider) EnsureStaticRoute(ctx context.Context, req *provider.EnsureStaticRouteRequest) error {
	vrfName := DefaultVRFName
	if req.VRF != nil {
		vrfName = req.VRF.Spec.Name
	}

	route := &StaticRoute{
		VRF:    vrfName,
		Prefix: req.StaticRoute.Spec.Prefix.String(),
	}
	for _, nextHop := range req.StaticRoute.Spec.NextHops {
		var intf string
		if nextHop.InterfaceRef != nil {
			intf = req.InterfaceMap[nextHop.InterfaceRef.Name].Spec.Name
		}
		route.NhItems.NexthopList.Set(NewStaticRouteNexthop(nextHop.Address, vrfName, intf, nextHop.Metric))
	}

	return p.client.Update(ctx, route)
}

func (p *Provider) DeleteStaticRoute(ctx context.Context, req *provider.DeleteStaticRouteRequest) error {
	vrfName := DefaultVRFName
	if req.VRF != nil {
		vrfName = req.VRF.Spec.Name
	}

	route := &StaticRoute{
		VRF:    vrfName,
		Prefix: req.StaticRoute.Spec.Prefix.String(),
	}
	return p.client.Delete(ctx, route)
}

// EnsureMacSec realizes the MacSec policy and keychain on the device. The
// macsec feature is enabled first (in its own Set RPC via p.Do) before the
// dependent policy and keychain configuration is pushed.
func (p *Provider) EnsureMacSec(ctx context.Context, req *provider.EnsureMacSecRequest) error {
	sb := new(gnmiext.SetBuilder).Limit(maxSetOperations)

	f := new(Feature)
	f.Name = "macsec"
	f.AdminSt = AdminStEnabled
	sb.Update(f)

	cipherSuite, err := ExtractCipherSuite(req.MacSec.Spec.Policy.CipherSuite)
	if err != nil {
		return err
	}

	confOffset, err := ExtractConfOffset(uint16(req.MacSec.Spec.Policy.ConfidentialityOffset))
	if err != nil {
		return err
	}

	policy := &MacSecPolicy{
		PolicyName:        req.MacSec.Spec.Name,
		CipherSuite:       cipherSuite,
		ConfOffset:        confOffset,
		KeyServerPriority: req.MacSec.Spec.Policy.KeyServerPriority,
		ReplayWindow:      req.MacSec.Spec.Policy.RelayProtection,
	}
	sb.Patch(policy)

	chain := &KeyChain{Name: req.MacSec.Spec.Name}

	secrets := make(map[string]*corev1.Secret, len(req.Secrets))
	for i := range req.Secrets {
		secrets[req.Secrets[i].Name] = &req.Secrets[i]
	}

	for i := range req.MacSec.Spec.PreSharedKeys {
		psk := &req.MacSec.Spec.PreSharedKeys[i]
		secret, ok := secrets[psk.SecretRef.Name]
		if !ok {
			return fmt.Errorf("pre-shared key secret %q not found", psk.SecretRef.Name)
		}

		lifetime := NewLifetime(psk.StartTime.Time, psk.EndTime.Time)
		cryptoAlg, err := ExtractCryptographicAlgo(psk.Algorithm)
		if err != nil {
			return apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
				Field:       "spec.preSharedKeys[].algorithm",
				Description: fmt.Sprintf("unsupported cryptographic algorithm: %s", psk.Algorithm),
			})
		}

		keyHexString, err := encryption.EncryptType7(string(secret.Data[preSharedKeyDataKey]), 0)
		if err != nil {
			return apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
				Field:       "spec.preSharedKeys[].keyRef",
				Description: fmt.Sprintf("failed to encode key material for %q: %v", psk.ConnectivityKeyName, err),
			})
		}

		key := MacSecKey{
			ID:           psk.ConnectivityKeyName,
			OctetString:  keyHexString,
			EncryptType:  EncryptTypeType7,
			CryptoAlg:    cryptoAlg,
			SendLifetime: lifetime,
		}
		chain.Keys.KeyList.Set(&key)
	}
	sb.Update(chain)

	name, err := ShortName(req.SourceInterface.Spec.Name)
	if err != nil {
		return err
	}

	intf := MacSecInterface{
		ID:           name,
		KeychainName: req.MacSec.Spec.Name,
		PolicyName:   req.MacSec.Spec.Name,
	}
	sb.Patch(&intf)

	return p.Do(ctx, sb)
}

// DeleteMacSec removes the MacSec policy and keychain from the device, along
// with the interface binding that references them.
func (p *Provider) DeleteMacSec(ctx context.Context, req *provider.DeleteMacSecRequest) error {
	elems := []gnmiext.DataElement{}
	if req.SourceInterface != nil {
		name, err := ShortName(req.SourceInterface.Spec.Name)
		if err != nil {
			return err
		}
		elems = append(elems, &MacSecInterface{ID: name})
	}
	elems = append(elems,
		&MacSecPolicy{PolicyName: req.MacSec.Spec.Name},
		&KeyChain{Name: req.MacSec.Spec.Name},
	)
	return p.client.Delete(ctx, elems...)
}

// GetMacSecStatus is not yet implemented; the controller does not consume it.
func (p *Provider) GetMacSecStatus(ctx context.Context, req *provider.EnsureMacSecRequest) (provider.MacSecStatus, error) {
	// TODO(sven-rosenzweig): Implement MacSec status retrieval
	return provider.MacSecStatus{}, nil
}

func init() {
	provider.Register("nx.cisco.wireapi.dev", NewProvider)
}
