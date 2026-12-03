// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package nxos

import (
	nxv1alpha1 "github.com/ironcore-dev/network-operator/api/cisco/nx/v1alpha1"
	corev1alpha1 "github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
)

var (
	_ gnmiext.DataElement = (*SyslogOrigin)(nil)
	_ gnmiext.DataElement = (*SyslogSrcIf)(nil)
	_ gnmiext.DataElement = (*SyslogHistory)(nil)
	_ gnmiext.DataElement = (*SyslogRemoteItems)(nil)
	_ gnmiext.DataElement = (*SyslogFacilityItems)(nil)
	_ gnmiext.DataElement = (*SyslogTimestamp)(nil)
)

type SyslogOrigin struct {
	Idtype  string `json:"idtype"`
	Idvalue string `json:"idvalue,omitempty"`
}

func (*SyslogOrigin) XPath() string {
	return "System/syslog-items/originid-items"
}

type SyslogSrcIf struct {
	AdminSt AdminSt `json:"adminState"`
	IfName  string  `json:"ifName"`
}

func (*SyslogSrcIf) XPath() string {
	return "System/syslog-items/source-items"
}

type SyslogHistory struct {
	Level SeverityLevel `json:"level"`
	Size  uint32        `json:"size"`
}

func (*SyslogHistory) XPath() string {
	return "System/syslog-items/logginghistory-items"
}

type SyslogRemoteItems struct {
	RemoteDestList gnmiext.List[string, *SyslogRemote] `json:"RemoteDest-list,omitzero"`
}

func (*SyslogRemoteItems) XPath() string {
	return "System/syslog-items/rdst-items"
}

type SyslogRemote struct {
	ForwardingFacility string        `json:"forwardingFacility"`
	Host               string        `json:"host"`
	Port               int32         `json:"port"`
	Severity           SeverityLevel `json:"severity"`
	Transport          Transport     `json:"transport"`
	VrfName            string        `json:"vrfName"`
}

func (r *SyslogRemote) Key() string { return r.Host }

type SyslogFacilityItems struct {
	FacilityList gnmiext.List[string, *SyslogFacility] `json:"Facility-list,omitzero"`
}

func (*SyslogFacilityItems) XPath() string {
	return "System/logging-items/loglevel-items/facility-items"
}

type SyslogFacility struct {
	FacilityName  string        `json:"facilityName"`
	SeverityLevel SeverityLevel `json:"severityLevel"`
}

type TimestampFormat string

const (
	TimestampFormatMicroseconds TimestampFormat = "microseconds"
	TimestampFormatMilliseconds TimestampFormat = "milliseconds"
	TimestampFormatSeconds      TimestampFormat = "seconds"
)

func (s *SyslogFacility) Key() string { return s.FacilityName }

func (*SyslogFacility) IsListItem() {}

func (s *SyslogFacility) XPath() string {
	return "System/logging-items/loglevel-items/facility-items[facilityName=" + s.FacilityName + "]"
}

type SyslogTimestamp struct {
	Format TimestampFormat `json:"format"`
}

func (*SyslogTimestamp) XPath() string {
	return "System/syslog-items/timestamp-items"
}

type Transport string

const (
	TransportUDP Transport = "udp"
	TransportTCP Transport = "tcp"
)

type SeverityLevel string

const (
	Emergency     SeverityLevel = "emergencies"
	Alert         SeverityLevel = "alerts"
	Critical      SeverityLevel = "critical"
	Error         SeverityLevel = "errors"
	Warning       SeverityLevel = "warnings"
	Notice        SeverityLevel = "notifications"
	Informational SeverityLevel = "information"
	Debug         SeverityLevel = "debugging"
)

func SeverityLevelFrom(v corev1alpha1.Severity) SeverityLevel {
	switch v {
	case corev1alpha1.SeverityEmergency:
		return Emergency
	case corev1alpha1.SeverityAlert:
		return Alert
	case corev1alpha1.SeverityCritical:
		return Critical
	case corev1alpha1.SeverityError:
		return Error
	case corev1alpha1.SeverityWarning:
		return Warning
	case corev1alpha1.SeverityNotice:
		return Notice
	case corev1alpha1.SeverityInfo:
		return Informational
	case corev1alpha1.SeverityDebug:
		return Debug
	default:
		return Informational
	}
}

func timestampFormatFrom(v nxv1alpha1.SyslogTimestampFormat) TimestampFormat {
	switch v {
	case nxv1alpha1.SyslogTimestampFormatMicroseconds:
		return TimestampFormatMicroseconds
	case nxv1alpha1.SyslogTimestampFormatMilliseconds:
		return TimestampFormatMilliseconds
	case nxv1alpha1.SyslogTimestampFormatSeconds:
		return TimestampFormatSeconds
	default:
		return TimestampFormatSeconds
	}
}
