// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package srlinux

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/apistatus"
	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
)

var _ provider.SyslogProvider = (*Provider)(nil)

func (p *Provider) EnsureSyslog(ctx context.Context, req *provider.EnsureSyslogRequest) error {
	spec := req.Syslog.Spec
	if err := validateSyslogSpec(spec); err != nil {
		return err
	}

	current := new(Logging)
	if err := p.client.GetConfig(ctx, current); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return fmt.Errorf("failed to get logging config: %w", err)
	}

	sb := new(gnmiext.SetBuilder)
	keep := make(map[string]bool, len(spec.Servers))
	for _, s := range spec.Servers {
		rs := &SyslogRemoteServer{
			Host:            s.Address,
			RemotePort:      uint32(s.Port), //nolint:gosec
			NetworkInstance: s.VrfName,
		}
		for _, f := range spec.Facilities {
			rs.Facility.Set(&SyslogFacility{
				Name:     f.Name,
				Priority: &SyslogPriority{MatchAbove: lessVerbose(s.Severity, f.Severity)},
			})
		}
		sb.Update(rs)
		keep[s.Address] = true
	}
	for _, rs := range current.RemoteServer {
		if !keep[rs.Host] {
			sb.Delete(&SyslogRemoteServer{Host: rs.Host})
		}
	}

	return p.client.Do(ctx, sb)
}

func (p *Provider) DeleteSyslog(ctx context.Context) error {
	return p.client.Delete(ctx, &SyslogRemoteServerList{})
}

func validateSyslogSpec(spec v1alpha1.SyslogSpec) error {
	var violations []apistatus.FieldViolation
	seen := make(map[string]bool, len(spec.Facilities))
	for i, f := range spec.Facilities {
		if !slices.Contains(syslogFacilities, f.Name) {
			violations = append(violations, apistatus.FieldViolation{
				Field:       fmt.Sprintf("spec.facilities[%d].name", i),
				Description: fmt.Sprintf("unsupported facility %q, must be one of %v", f.Name, syslogFacilities),
			})
		}
		if seen[f.Name] {
			violations = append(violations, apistatus.FieldViolation{
				Field:       fmt.Sprintf("spec.facilities[%d].name", i),
				Description: fmt.Sprintf("duplicate facility %q", f.Name),
			})
		}
		seen[f.Name] = true
	}
	if len(violations) > 0 {
		return apistatus.NewInvalidArgumentError(violations...)
	}
	return nil
}

// syslogFacilities are the facility names of the SR Linux facility-name-type.
var syslogFacilities = []string{
	"all", "audit", "auth", "authpriv", "console", "cron", "daemon", "ftp", "kern", "lpr", "mail", "news",
	"ntp", "syslog", "user", "uucp", "local0", "local1", "local2", "local3", "local4", "local5", "local6", "local7",
}

// SyslogPriorityLevel is the SR Linux priority-type, a syslog severity.
type SyslogPriorityLevel string

const (
	SyslogPriorityEmergency     SyslogPriorityLevel = "emergency"
	SyslogPriorityAlert         SyslogPriorityLevel = "alert"
	SyslogPriorityCritical      SyslogPriorityLevel = "critical"
	SyslogPriorityError         SyslogPriorityLevel = "error"
	SyslogPriorityWarning       SyslogPriorityLevel = "warning"
	SyslogPriorityNotice        SyslogPriorityLevel = "notice"
	SyslogPriorityInformational SyslogPriorityLevel = "informational"
	SyslogPriorityDebug         SyslogPriorityLevel = "debug"
)

// syslogSeverities lists the API severities from most to least severe, with their
// SR Linux priority. The order is used to pick the less verbose of two severities.
var syslogSeverities = []struct {
	api v1alpha1.Severity
	srl SyslogPriorityLevel
}{
	{v1alpha1.SeverityEmergency, SyslogPriorityEmergency},
	{v1alpha1.SeverityAlert, SyslogPriorityAlert},
	{v1alpha1.SeverityCritical, SyslogPriorityCritical},
	{v1alpha1.SeverityError, SyslogPriorityError},
	{v1alpha1.SeverityWarning, SyslogPriorityWarning},
	{v1alpha1.SeverityNotice, SyslogPriorityNotice},
	{v1alpha1.SeverityInfo, SyslogPriorityInformational},
	{v1alpha1.SeverityDebug, SyslogPriorityDebug},
}

// lessVerbose returns the SR Linux priority of the more severe (less verbose) of a and b.
func lessVerbose(a, b v1alpha1.Severity) SyslogPriorityLevel {
	for _, s := range syslogSeverities {
		if s.api == a || s.api == b {
			return s.srl
		}
	}
	return SyslogPriorityInformational
}

// Compile-time assertions.
var (
	_ gnmiext.DataElement = (*Logging)(nil)
	_ gnmiext.DataElement = (*SyslogRemoteServer)(nil)
	_ gnmiext.DataElement = (*SyslogRemoteServerList)(nil)
)

// Logging is a read-only view of the Nokia SRL system logging container, used to find
// the remote servers currently configured on the device.
type Logging struct {
	RemoteServer []struct {
		Host string `json:"host"`
	} `json:"remote-server,omitempty"`
}

func (*Logging) XPath() string {
	return "system/logging"
}

// SyslogRemoteServer is a single remote-server list entry, keyed by host.
type SyslogRemoteServer struct {
	// Host is the list key and is used only for XPath construction.
	Host            string                                `json:"-"`
	RemotePort      uint32                                `json:"remote-port"`
	NetworkInstance string                                `json:"network-instance"`
	Facility        gnmiext.List[string, *SyslogFacility] `json:"facility"`
}

func (rs *SyslogRemoteServer) XPath() string {
	return fmt.Sprintf("system/logging/remote-server[host=%s]", rs.Host)
}

// SyslogFacility selects the messages of one facility by priority.
type SyslogFacility struct {
	Name     string          `json:"facility-name"`
	Priority *SyslogPriority `json:"priority"`
}

func (f *SyslogFacility) Key() string { return f.Name }

// SyslogPriority matches messages at or above the given priority.
type SyslogPriority struct {
	MatchAbove SyslogPriorityLevel `json:"match-above"`
}

// SyslogRemoteServerList targets the entire remote-server list for deletion.
type SyslogRemoteServerList struct{}

func (*SyslogRemoteServerList) XPath() string {
	return "system/logging/remote-server"
}
