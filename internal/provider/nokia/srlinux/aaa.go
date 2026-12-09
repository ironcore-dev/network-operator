// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package srlinux

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"time"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/apistatus"
	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
)

var _ provider.AAAProvider = (*Provider)(nil)

const (
	// DefaultAAANetworkInstance is the network instance used to reach the servers of a
	// group without a VRF.
	DefaultAAANetworkInstance = "mgmt"

	// aaaLocalGroup is the server group for the local user database. SR Linux reserves
	// the name. The group is part of the factory configuration and is never modified.
	aaaLocalGroup = "local"

	maxAAAServers       = 5
	maxAAAServerTimeout = 3600 // seconds
)

// EnsureAAA makes the remote server groups and the method lists match the spec. Local
// users, roles and the local server group are left untouched.
func (p *Provider) EnsureAAA(ctx context.Context, req *provider.EnsureAAARequest) error {
	spec := req.AAA.Spec
	if err := validateAAASpec(spec); err != nil {
		return err
	}

	current := new(AAA)
	if err := p.client.GetConfig(ctx, current); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return fmt.Errorf("failed to get aaa config: %w", err)
	}

	sb := new(gnmiext.SetBuilder)
	groups := make(map[string]AAAServerGroupType, len(spec.ServerGroups))
	servers := make(map[string]*AAAServer)
	var tacacsGroup string
	for _, g := range spec.ServerGroups {
		groups[g.Name] = toAAAServerGroupType(g.Type)
		// The group is merged to keep its other settings. Resetting priv-lvl-authorization
		// would grant every TACACS+ user full admin access.
		sb.Patch(&AAAServerGroup{Name: g.Name, Type: groups[g.Name]})

		if g.Type == v1alpha1.AAAServerGroupTypeTACACS {
			tacacsGroup = g.Name
		}

		var sourceAddress string
		if g.SourceInterfaceName != "" {
			addr, err := p.interfaceIPAddr(ctx, g.SourceInterfaceName)
			if err != nil {
				return err
			}
			sourceAddress = addr
		}
		for _, s := range g.Servers {
			srv := toAAAServer(req, g, s, sourceAddress)
			// The server is merged to keep its other settings. Removing the tls-profile would
			// send RADIUS messages unencrypted.
			sb.Patch(srv)
			servers[srv.XPath()] = srv
		}
	}

	// SR Linux allows one server group per type, so a renamed group must be deleted in
	// the same transaction.
	for _, g := range current.ServerGroup {
		if g.Name == aaaLocalGroup {
			continue
		}
		if groups[g.Name] != g.Type {
			sb.Delete(&AAAServerGroup{Name: g.Name})
			// Without the authorization settings of the old group, a rename would grant every
			// TACACS+ user full admin access.
			if g.Type == AAAServerGroupTypeTACACS && g.TACACS != nil && tacacsGroup != "" {
				g.TACACS.Group = tacacsGroup
				sb.Patch(g.TACACS)
			}
			continue
		}
		for _, s := range g.Server {
			srv := &AAAServer{Group: g.Name, Address: s.Address}
			want, ok := servers[srv.XPath()]
			if !ok {
				sb.Delete(srv)
				continue
			}
			// A merge does not remove settings that are no longer in the spec.
			if s.Timeout != 0 && want.Timeout == 0 {
				sb.Delete(&AAAServerLeaf{Server: srv, Name: "timeout"})
			}
			if s.TACACS.SourceAddress != "" && want.TACACS != nil && want.TACACS.SourceAddress == "" {
				sb.Delete(&AAAServerLeaf{Server: srv, Name: "tacacs/source-address"})
			}
			if s.RADIUS.SourceAddress != "" && want.RADIUS != nil && want.RADIUS.SourceAddress == "" {
				sb.Delete(&AAAServerLeaf{Server: srv, Name: "radius/source-address"})
			}
		}
	}

	authn := AAAAuthenticationMethods{aaaLocalGroup}
	if spec.Authentication != nil {
		authn = toAAAMethods(spec.Authentication.Methods)
	}
	sb.Update(&authn)

	if spec.Accounting != nil {
		acct := AAAAccountingMethods(toAAAMethods(spec.Accounting.Methods))
		sb.Update(&acct)
		// Accounting methods only select the destination, the event selects what is recorded.
		sb.Update(&AAAAccountingCommandEvent{Record: AAAAccountingRecordStartStop})
	} else if len(current.Accounting.Method) > 0 || len(current.Accounting.Event) > 0 {
		// SR Linux has no other accounting event than command.
		sb.Delete(new(AAAAccountingMethods), new(AAAAccountingCommandEvent))
	}

	return p.client.Do(ctx, sb)
}

// DeleteAAA restores local authentication and deletes the accounting configuration and
// all remote server groups.
func (p *Provider) DeleteAAA(ctx context.Context, _ *provider.DeleteAAARequest) error {
	current := new(AAA)
	if err := p.client.GetConfig(ctx, current); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return fmt.Errorf("failed to get aaa config: %w", err)
	}

	sb := new(gnmiext.SetBuilder)
	sb.Update(&AAAAuthenticationMethods{aaaLocalGroup})
	sb.Delete(new(AAAAccountingMethods), new(AAAAccountingCommandEvent))
	for _, g := range current.ServerGroup {
		if g.Name != aaaLocalGroup {
			sb.Delete(&AAAServerGroup{Name: g.Name})
		}
	}
	return p.client.Do(ctx, sb)
}

func validateAAASpec(spec v1alpha1.AAASpec) error {
	var unsupported, invalid []apistatus.FieldViolation
	if spec.Authorization != nil {
		unsupported = append(unsupported, apistatus.FieldViolation{
			Field:       "spec.authorization",
			Description: "SR Linux has no authorization method list",
		})
	}
	if spec.Authentication != nil {
		u, i := validateAAAMethods("spec.authentication.methods", spec.Authentication.Methods, spec.ServerGroups)
		unsupported, invalid = append(unsupported, u...), append(invalid, i...)
	}
	if spec.Accounting != nil {
		u, i := validateAAAMethods("spec.accounting.methods", spec.Accounting.Methods, spec.ServerGroups)
		unsupported, invalid = append(unsupported, u...), append(invalid, i...)
	}
	if len(unsupported) > 0 {
		return apistatus.NewUnsupportedFieldError(unsupported...)
	}

	seen := make(map[v1alpha1.AAAServerGroupType]bool, len(spec.ServerGroups))
	for i, g := range spec.ServerGroups {
		field := fmt.Sprintf("spec.serverGroups[%d]", i)
		if g.Name == aaaLocalGroup {
			invalid = append(invalid, apistatus.FieldViolation{
				Field:       field + ".name",
				Description: fmt.Sprintf("server group name %q is reserved on SR Linux", g.Name),
			})
		}
		if seen[g.Type] {
			invalid = append(invalid, apistatus.FieldViolation{
				Field:       field + ".type",
				Description: fmt.Sprintf("SR Linux supports only one %s server group", g.Type),
			})
		}
		seen[g.Type] = true
		if len(g.Servers) > maxAAAServers {
			invalid = append(invalid, apistatus.FieldViolation{
				Field:       field + ".servers",
				Description: fmt.Sprintf("at most %d servers per group are supported on SR Linux", maxAAAServers),
			})
		}
		for j, s := range g.Servers {
			if ip, err := netip.ParseAddr(s.Address); err == nil && ip.Is6() && g.SourceInterfaceName != "" {
				invalid = append(invalid, apistatus.FieldViolation{
					Field:       field + ".sourceInterfaceName",
					Description: "only an IPv4 source address can be derived from the interface, but server " + s.Address + " is IPv6",
				})
			}
			if s.Timeout == nil {
				continue
			}
			// The device takes whole seconds; a fraction would be truncated.
			if d := s.Timeout.Duration; d < time.Second || d > maxAAAServerTimeout*time.Second || d%time.Second != 0 {
				invalid = append(invalid, apistatus.FieldViolation{
					Field:       fmt.Sprintf("%s.servers[%d].timeout", field, j),
					Description: fmt.Sprintf("timeout %s must be whole seconds between 1s and %ds", d, maxAAAServerTimeout),
				})
			}
		}
	}
	if len(invalid) > 0 {
		return apistatus.NewInvalidArgumentError(invalid...)
	}
	return nil
}

func validateAAAMethods(field string, methods []v1alpha1.AAAMethod, groups []v1alpha1.AAAServerGroup) (unsupported, invalid []apistatus.FieldViolation) {
	names := toAAAMethods(methods)
	for i, m := range methods {
		if m.Type == v1alpha1.AAAMethodTypeNone {
			unsupported = append(unsupported, apistatus.FieldViolation{
				Field:       fmt.Sprintf("%s[%d].type", field, i),
				Description: fmt.Sprintf("method %q is not supported on SR Linux", m.Type),
			})
		}
		// The group must be in the spec, as all other remote groups are deleted.
		if m.Type == v1alpha1.AAAMethodTypeGroup && !slices.ContainsFunc(groups, func(g v1alpha1.AAAServerGroup) bool { return g.Name == m.GroupName }) {
			invalid = append(invalid, apistatus.FieldViolation{
				Field:       fmt.Sprintf("%s[%d].groupName", field, i),
				Description: fmt.Sprintf("server group %q is not in spec.serverGroups", m.GroupName),
			})
		}
		// The device drops duplicates, which would cause a diff on every reconcile.
		if slices.Contains(names[:i], names[i]) {
			invalid = append(invalid, apistatus.FieldViolation{
				Field:       fmt.Sprintf("%s[%d]", field, i),
				Description: fmt.Sprintf("duplicate method %q", names[i]),
			})
		}
	}
	return unsupported, invalid
}

// toAAAMethods returns the names of the server groups that realize the methods.
func toAAAMethods(methods []v1alpha1.AAAMethod) []string {
	names := make([]string, 0, len(methods))
	for _, m := range methods {
		if m.Type == v1alpha1.AAAMethodTypeGroup {
			names = append(names, m.GroupName)
			continue
		}
		names = append(names, aaaLocalGroup)
	}
	return names
}

func toAAAServer(req *provider.EnsureAAARequest, g v1alpha1.AAAServerGroup, s v1alpha1.AAAServer, sourceAddress string) *AAAServer {
	srv := &AAAServer{
		Group:           g.Name,
		Address:         s.Address,
		NetworkInstance: cmp.Or(g.VrfName, DefaultAAANetworkInstance),
	}
	if s.Timeout != nil {
		srv.Timeout = int32(s.Timeout.Seconds())
	}
	switch g.Type {
	case v1alpha1.AAAServerGroupTypeTACACS:
		srv.TACACS = &AAAServerTACACS{
			Port:          s.TACACS.Port,
			SecretKey:     AAASecretKey(req.TACACSServerKeys[s.Address]),
			SourceAddress: sourceAddress,
		}
	case v1alpha1.AAAServerGroupTypeRADIUS:
		srv.RADIUS = &AAAServerRADIUS{
			AuthPort:      s.RADIUS.AuthenticationPort,
			AcctPort:      s.RADIUS.AccountingPort,
			SecretKey:     AAASecretKey(req.RADIUSServerKeys[s.Address]),
			SourceAddress: sourceAddress,
		}
	}
	return srv
}

// AAAServerGroupType is the protocol of a Nokia SRL AAA server group.
type AAAServerGroupType string

const (
	AAAServerGroupTypeTACACS AAAServerGroupType = "srl_nokia-aaa-types:tacacs"
	AAAServerGroupTypeRADIUS AAAServerGroupType = "srl_nokia-aaa-types:radius"
)

func toAAAServerGroupType(t v1alpha1.AAAServerGroupType) AAAServerGroupType {
	if t == v1alpha1.AAAServerGroupTypeRADIUS {
		return AAAServerGroupTypeRADIUS
	}
	return AAAServerGroupTypeTACACS
}

// AAAAccountingRecordStartStop records the start and the end of an activity.
const AAAAccountingRecordStartStop = "srl_nokia-aaa-types:start-stop"

// Compile-time assertions.
var (
	_ gnmiext.DataElement = (*AAA)(nil)
	_ gnmiext.DataElement = (*AAAServerGroup)(nil)
	_ gnmiext.DataElement = (*AAAServerGroupTACACS)(nil)
	_ gnmiext.DataElement = (*AAAServer)(nil)
	_ gnmiext.DataElement = (*AAAServerLeaf)(nil)
	_ gnmiext.DataElement = (*AAAAuthenticationMethods)(nil)
	_ gnmiext.DataElement = (*AAAAccountingMethods)(nil)
	_ gnmiext.DataElement = (*AAAAccountingCommandEvent)(nil)
)

// AAA is a read-only view of the Nokia SRL aaa container, used to find configuration
// that is no longer in the spec.
type AAA struct {
	ServerGroup []struct {
		Name   string                `json:"name"`
		Type   AAAServerGroupType    `json:"type"`
		TACACS *AAAServerGroupTACACS `json:"tacacs"`
		Server []struct {
			Address string          `json:"address"`
			Timeout int32           `json:"timeout"`
			TACACS  AAAServerTACACS `json:"tacacs"`
			RADIUS  AAAServerRADIUS `json:"radius"`
		} `json:"server"`
	} `json:"server-group"`
	Accounting struct {
		Method []string `json:"accounting-method"`
		Event  []struct {
			Type string `json:"event-type"`
		} `json:"event"`
	} `json:"accounting"`
}

func (*AAA) XPath() string {
	return "system/aaa"
}

// AAAServerGroup is the managed part of a server-group list entry, keyed by name.
type AAAServerGroup struct {
	// Name is the list key and is used only for XPath construction.
	Name string             `json:"-"`
	Type AAAServerGroupType `json:"type"`
}

func (g *AAAServerGroup) XPath() string {
	return fmt.Sprintf("system/aaa/server-group[name=%s]", g.Name)
}

// AAAServerGroupTACACS holds the authorization settings of a TACACS+ server group. They
// are not part of the API and are only copied when a group is renamed.
type AAAServerGroupTACACS struct {
	// Group is used only for XPath construction.
	Group                string          `json:"-"`
	PrivLvlAuthorization bool            `json:"priv-lvl-authorization"`
	ServiceRequest       map[string]bool `json:"service-request,omitempty"`
}

func (t *AAAServerGroupTACACS) XPath() string {
	return fmt.Sprintf("system/aaa/server-group[name=%s]/tacacs", t.Group)
}

// AAAServer is the managed part of a server of a server group.
type AAAServer struct {
	// Group and Address are used only for XPath construction.
	Group           string `json:"-"`
	Address         string `json:"-"`
	NetworkInstance string `json:"network-instance"`
	// Timeout is in seconds. If omitted, the timeout of the server group applies.
	Timeout int32            `json:"timeout,omitempty"`
	TACACS  *AAAServerTACACS `json:"tacacs,omitempty"`
	RADIUS  *AAAServerRADIUS `json:"radius,omitempty"`
}

func (s *AAAServer) XPath() string {
	return fmt.Sprintf("system/aaa/server-group[name=%s]/server[address=%s]", s.Group, s.Address)
}

// AAAServerLeaf targets one leaf of a server for deletion.
type AAAServerLeaf struct {
	Server *AAAServer
	Name   string
}

func (l *AAAServerLeaf) XPath() string {
	return l.Server.XPath() + "/" + l.Name
}

// AAASecretKey is the shared secret of a server. The device returns it encrypted with a
// random salt, so it cannot be compared and a stored key counts as equal.
type AAASecretKey string

// UnmarshalJSON ignores the stored key, which keeps the desired one. If the device has no
// key, gnmiext clears the field, so a missing key is written.
func (*AAASecretKey) UnmarshalJSON([]byte) error {
	return nil
}

// AAAServerTACACS holds the TACACS+ settings of a server.
type AAAServerTACACS struct {
	Port          int32        `json:"port"`
	SecretKey     AAASecretKey `json:"secret-key" sensitive:"true"`
	SourceAddress string       `json:"source-address,omitempty"`
}

// AAAServerRADIUS holds the RADIUS settings of a server.
type AAAServerRADIUS struct {
	AuthPort      int32        `json:"auth-port"`
	AcctPort      int32        `json:"acct-port"`
	SecretKey     AAASecretKey `json:"secret-key" sensitive:"true"`
	SourceAddress string       `json:"source-address,omitempty"`
}

// AAAAuthenticationMethods is the ordered list of server groups used to authenticate users.
type AAAAuthenticationMethods []string

func (*AAAAuthenticationMethods) XPath() string {
	return "system/aaa/authentication/authentication-method"
}

// AAAAccountingMethods is the ordered list of server groups used for accounting.
type AAAAccountingMethods []string

func (*AAAAccountingMethods) XPath() string {
	return "system/aaa/accounting/accounting-method"
}

// AAAAccountingCommandEvent selects the accounting records sent for interactive commands.
type AAAAccountingCommandEvent struct {
	Record string `json:"record"`
}

func (*AAAAccountingCommandEvent) XPath() string {
	return "system/aaa/accounting/event[event-type=command]"
}
