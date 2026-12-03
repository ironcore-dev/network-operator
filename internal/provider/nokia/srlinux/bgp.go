// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package srlinux

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/apistatus"
	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
)

var _ provider.BGPProvider = (*Provider)(nil)

// defaultNetworkInstance is the SR Linux network-instance name for the default VRF.
const defaultNetworkInstance = "default"

// AfiSafiName is the module-qualified YANG identity for an SR Linux address family.
// The device accepts the bare form on write but echoes the qualified form on read,
// so the qualified constants must be used as List keys to keep the Get-and-Check
// diff stable.
type afiSafiName string

const (
	afiSafiIPv4Unicast afiSafiName = "srl_nokia-common:ipv4-unicast"
	afiSafiIPv6Unicast afiSafiName = "srl_nokia-common:ipv6-unicast"
)

func (p *Provider) EnsureBGP(ctx context.Context, req *provider.EnsureBGPRequest) error {
	if err := validateBGPUnsupported(req); err != nil {
		return err
	}

	spec := req.BGP.Spec
	asn, err := asnToUint32(spec.ASNumber)
	if err != nil {
		return err
	}

	// req.VRF is rejected by validateBGPUnsupported, so the instance is always the
	// default network-instance here.
	ni := defaultNetworkInstance

	desired := &bgpContainer{
		NetworkInstance:  ni,
		AdminState:       toAdminState(spec.AdminState),
		AutonomousSystem: asn,
		RouterID:         spec.RouterID,
	}
	if af := spec.AddressFamilies; af != nil {
		if af.Ipv4Unicast != nil {
			desired.AfiSafi.Set(newAfiSafi(afiSafiIPv4Unicast, af.Ipv4Unicast))
		}
		if af.Ipv6Unicast != nil {
			desired.AfiSafi.Set(newAfiSafi(afiSafiIPv6Unicast, af.Ipv6Unicast))
		}
	}

	// SR Linux supports only static-route redistribution via
	// rib-management/table[address-family]/route-table-import. Direct redistribution
	// requires a separate route-table-import slot which does not exist; aggregate
	// addresses require RoutingPolicy support. Both are rejected by
	// validateBGPUnsupported above, so the maps are always empty here.
	if len(req.RedistributeDirectRoutePolicies) > 0 || len(req.AggregateAttributeMaps) > 0 {
		return apistatus.NewUnsupportedFieldError(apistatus.FieldViolation{
			Field:       "spec.addressFamilies",
			Description: "srlinux provider does not support direct-route redistribution or aggregate addresses",
		})
	}
	if len(req.RedistributeStaticRoutePolicies) > 0 {
		desired.RibManagement = &bgpRibManagement{}
		for afType, policy := range req.RedistributeStaticRoutePolicies {
			afName, err := toAFName(afType)
			if err != nil {
				return err
			}
			desired.RibManagement.Table.Set(&bgpRibTable{AddressFamily: afName, RouteTableImport: policy.Spec.Name})
		}
	}

	// Read the current state to find address families (or multipath / rib-management
	// entries) the user no longer wants. A merge cannot remove them, so they are deleted
	// explicitly; gNMI applies deletes before the merge within one SetRequest.
	current := &bgpContainer{NetworkInstance: ni}
	if err := p.client.GetConfig(ctx, current); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return err
	}

	sb := new(gnmiext.SetBuilder)
	for key, cur := range current.AfiSafi {
		switch des, ok := desired.AfiSafi.Get(key); {
		case !ok:
			sb.Delete(&afiSafi{NetworkInstance: ni, AfiSafiName: key})
		case cur.Multipath != nil && des.Multipath == nil:
			sb.Delete(&afiSafiMultipath{NetworkInstance: ni, AfiSafiName: key})
		}
	}
	if current.RibManagement != nil {
		for key := range current.RibManagement.Table {
			if desired.RibManagement == nil {
				sb.Delete(&bgpRibTable{NetworkInstance: ni, AddressFamily: key})
			} else if _, ok := desired.RibManagement.Table.Get(key); !ok {
				sb.Delete(&bgpRibTable{NetworkInstance: ni, AddressFamily: key})
			}
		}
	}

	// Merge the whole bgp subtree in one operation. SR Linux rejects a bgp instance
	// with no address family enabled ("One of the address families must be enabled"),
	// so the afi-safi list must be written in the same transaction that creates the
	// instance — not in a later Set. A merge leaves peer groups/neighbors under the
	// same container (owned by BGPPeer resources) untouched.
	sb.Patch(desired)
	return p.client.Do(ctx, sb)
}

func (p *Provider) DeleteBGP(ctx context.Context, req *provider.DeleteBGPRequest) error {
	// BGP in a non-default VRF is never realized by this provider (rejected in
	// EnsureBGP), so there is nothing to remove for it.
	if req.VRF != nil {
		return nil
	}
	return p.client.Delete(ctx, &bgpContainer{NetworkInstance: defaultNetworkInstance})
}

// validateBGPUnsupported rejects spec fields the native SR Linux provider cannot
// yet realize, collecting every violation so the user sees them all at once. An
// unsupported-field error makes the controller back off until the spec changes.
func validateBGPUnsupported(req *provider.EnsureBGPRequest) error {
	var violations []apistatus.FieldViolation

	if req.VRF != nil {
		violations = append(violations, apistatus.FieldViolation{
			Field:       "spec.vrfRef",
			Description: "srlinux provider does not yet support BGP in a non-default VRF (requires network-instance/VRF support)",
		})
	}

	if af := req.BGP.Spec.AddressFamilies; af != nil {
		if af.L2vpnEvpn != nil {
			violations = append(violations, apistatus.FieldViolation{
				Field:       "spec.addressFamilies.l2vpnEvpn",
				Description: "srlinux provider does not yet support the L2VPN EVPN address family",
			})
		}
		// Ordered so the reported violations are deterministic.
		for _, u := range []struct {
			name string
			af   *v1alpha1.BGPUnicastAddressFamily
		}{
			{"ipv4Unicast", af.Ipv4Unicast},
			{"ipv6Unicast", af.Ipv6Unicast},
		} {
			if u.af == nil {
				continue
			}
			if u.af.RedistributeDirectRoutes != nil {
				violations = append(violations, apistatus.FieldViolation{
					Field:       fmt.Sprintf("spec.addressFamilies.%s.redistributeDirectRoutes", u.name),
					Description: "srlinux provider does not yet support direct-route redistribution (requires RoutingPolicy support and conflicts with route-table-import)",
				})
			}
			if len(u.af.AggregateAddresses) > 0 {
				violations = append(violations, apistatus.FieldViolation{
					Field:       fmt.Sprintf("spec.addressFamilies.%s.aggregateAddresses", u.name),
					Description: "srlinux provider does not yet support BGP aggregate addresses (requires RoutingPolicy support)",
				})
			}
		}
	}

	if len(violations) > 0 {
		return apistatus.NewUnsupportedFieldError(violations...)
	}
	return nil
}

// newAfiSafi builds a global afi-safi list entry. The admin-state leaf defaults to
// "disable" on the device, so it is always written explicitly to keep the diff stable.
func newAfiSafi(name afiSafiName, u *v1alpha1.BGPUnicastAddressFamily) *afiSafi {
	a := &afiSafi{AfiSafiName: name, AdminState: AdminStDisable}
	if u.Enabled {
		a.AdminState = AdminStEnable
	}
	a.Multipath = newMultipath(u.Multipath)
	return a
}

// newMultipath maps the API multipath spec to the SR Linux afi-safi multipath
// container, or nil when nothing is configured. Only fields the user set are
// emitted; unset ones are left to the device default (SR Linux echoes every value
// it is given, so writing only the configured fields stays idempotent).
func newMultipath(mp *v1alpha1.BGPMultipath) *multipath {
	if mp == nil {
		return nil
	}
	out := &multipath{}
	set := false
	if mp.Ebgp != nil {
		allow := mp.Ebgp.AllowMultipleAs
		out.AllowMultipleAS = &allow
		if mp.Ebgp.MaximumPaths > 0 {
			out.Ebgp = &multipathPaths{MaximumPaths: uint32(mp.Ebgp.MaximumPaths)}
		}
		set = true
	}
	if mp.Ibgp != nil && mp.Ibgp.MaximumPaths > 0 {
		out.Ibgp = &multipathPaths{MaximumPaths: uint32(mp.Ibgp.MaximumPaths)}
		set = true
	}
	if !set {
		return nil
	}
	return out
}

// asnToUint32 converts an IntOrString ASN (plain or dotted notation) to a uint32
// per RFC 5396. SR Linux models autonomous-system as a numeric leaf.
func asnToUint32(asn intstr.IntOrString) (uint32, error) {
	if asn.Type == intstr.Int {
		return uint32(asn.IntVal), nil //nolint:gosec
	}
	s := asn.StrVal
	if !strings.Contains(s, ".") {
		v, err := strconv.ParseUint(s, 10, 32)
		if err != nil {
			return 0, fmt.Errorf("invalid AS number %q: %w", s, err)
		}
		return uint32(v), nil
	}
	high, low, _ := strings.Cut(s, ".")
	h, err := strconv.ParseUint(high, 10, 16)
	if err != nil {
		return 0, fmt.Errorf("invalid AS number %q: %w", s, err)
	}
	l, err := strconv.ParseUint(low, 10, 16)
	if err != nil {
		return 0, fmt.Errorf("invalid AS number %q: %w", s, err)
	}
	return uint32(h*65536) + uint32(l), nil
}

// Compile-time assertions.
var (
	_ gnmiext.DataElement = (*bgpContainer)(nil)
	_ gnmiext.DataElement = (*afiSafi)(nil)
	_ gnmiext.DataElement = (*afiSafiMultipath)(nil)
	_ gnmiext.DataElement = (*bgpRibTable)(nil)
)

// bgpContainer maps the native SR Linux bgp container, including its global leaves
// and the afi-safi list nested inline. It is merged (gNMI update), never replaced,
// so sibling peer groups/neighbors are preserved. admin-state defaults to "enable"
// on the device and is always written explicitly to keep the Get-and-Check diff
// stable. The afi-safi list is written together with the global leaves because SR
// Linux rejects a bgp instance that has no address family enabled.
type bgpContainer struct {
	NetworkInstance  string                              `json:"-"`
	AdminState       AdminSt                             `json:"admin-state"`
	AutonomousSystem uint32                              `json:"autonomous-system"`
	RouterID         string                              `json:"router-id"`
	AfiSafi          gnmiext.List[afiSafiName, *afiSafi] `json:"afi-safi,omitempty"`
	RibManagement    *bgpRibManagement                   `json:"rib-management,omitempty"`
}

func (b *bgpContainer) XPath() string {
	return fmt.Sprintf("network-instance[name=%s]/protocols/bgp", b.NetworkInstance)
}

// afiSafi is a single global afi-safi list entry. Unlike interface subinterfaces,
// SR Linux includes the afi-safi-name key in the list body on read, so it carries
// a normal json tag (no key-injection needed) and populates the List key directly.
// NetworkInstance is only used to build the XPath for standalone deletion.
type afiSafi struct {
	NetworkInstance string      `json:"-"`
	AfiSafiName     afiSafiName `json:"afi-safi-name"`
	AdminState      AdminSt     `json:"admin-state"`
	Multipath       *multipath  `json:"multipath,omitempty"`
}

func (a *afiSafi) Key() afiSafiName { return a.AfiSafiName }

func (a *afiSafi) XPath() string {
	return fmt.Sprintf("network-instance[name=%s]/protocols/bgp/afi-safi[afi-safi-name=%s]", a.NetworkInstance, a.AfiSafiName)
}

// afiSafiMultipath addresses the multipath container of an afi-safi entry, used to
// delete a multipath block the user has removed (a merge cannot remove it).
type afiSafiMultipath struct {
	NetworkInstance string      `json:"-"`
	AfiSafiName     afiSafiName `json:"-"`
}

func (m *afiSafiMultipath) XPath() string {
	return fmt.Sprintf("network-instance[name=%s]/protocols/bgp/afi-safi[afi-safi-name=%s]/multipath", m.NetworkInstance, m.AfiSafiName)
}

// multipath maps the afi-safi multipath container. allow-multiple-as is a pointer
// so it is emitted only when the user configured eBGP multipath; the eBGP/iBGP
// maximum-paths live in their own sub-containers.
type multipath struct {
	AllowMultipleAS *bool           `json:"allow-multiple-as,omitempty"`
	Ebgp            *multipathPaths `json:"ebgp,omitempty"`
	Ibgp            *multipathPaths `json:"ibgp,omitempty"`
}

// multipathPaths holds the maximum-paths leaf of a multipath ebgp/ibgp container.
type multipathPaths struct {
	MaximumPaths uint32 `json:"maximum-paths"`
}

// bgpRibManagement maps the rib-management container within bgpContainer.
// It holds per-AF redistribution policy references.
type bgpRibManagement struct {
	Table gnmiext.List[afiSafiName, *bgpRibTable] `json:"table,omitempty"`
}

// bgpRibTable is a single rib-management/table list entry, keyed by address-family.
// route-table-import is a single routing-policy name that controls which routes from
// the IP routing table are redistributed into BGP for this address family.
// Also used as a standalone delete target for stale entries.
type bgpRibTable struct {
	NetworkInstance  string      `json:"-"`
	AddressFamily    afiSafiName `json:"address-family"`
	RouteTableImport string      `json:"route-table-import,omitempty"`
}

func (t *bgpRibTable) Key() afiSafiName { return t.AddressFamily }

func (t *bgpRibTable) XPath() string {
	return fmt.Sprintf("network-instance[name=%s]/protocols/bgp/rib-management/table[address-family=%s]", t.NetworkInstance, t.AddressFamily)
}

// toAFName converts a BGPAddressFamilyType to the module-qualified SR Linux
// address-family identity used as the rib-management/table list key.
func toAFName(af v1alpha1.BGPAddressFamilyType) (afiSafiName, error) {
	switch af {
	case v1alpha1.BGPAddressFamilyIpv4Unicast:
		return afiSafiIPv4Unicast, nil
	case v1alpha1.BGPAddressFamilyIpv6Unicast:
		return afiSafiIPv6Unicast, nil
	default:
		return "", apistatus.NewUnsupportedFieldError(apistatus.FieldViolation{
			Field:       "spec.addressFamilies",
			Description: fmt.Sprintf("unsupported address family %q for static-route redistribution", af),
		})
	}
}
