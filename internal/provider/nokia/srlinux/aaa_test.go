// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package srlinux

import (
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/apistatus"
)

// The txtar harness requires every resource to become ready, so the rejected specs are
// covered here.
func TestValidateAAASpecRejected(t *testing.T) {
	const tacacs = v1alpha1.AAAServerGroupTypeTACACS
	none := []v1alpha1.AAAMethod{{Type: v1alpha1.AAAMethodTypeNone}}
	local := v1alpha1.AAAMethod{Type: v1alpha1.AAAMethodTypeLocal}
	fraction := []v1alpha1.AAAServer{{Timeout: &metav1.Duration{Duration: 1500 * time.Millisecond}}}

	tests := []struct {
		name string
		spec v1alpha1.AAASpec
		want apistatus.Code
	}{
		{
			name: "authorization",
			spec: v1alpha1.AAASpec{Authorization: &v1alpha1.AAAAuthorization{}},
			want: apistatus.CodeUnsupportedField,
		},
		{
			name: "authentication method none",
			spec: v1alpha1.AAASpec{Authentication: &v1alpha1.AAAAuthentication{Methods: none}},
			want: apistatus.CodeUnsupportedField,
		},
		{
			name: "accounting method none",
			spec: v1alpha1.AAASpec{Accounting: &v1alpha1.AAAAccounting{Methods: none}},
			want: apistatus.CodeUnsupportedField,
		},
		{
			name: "group not in spec",
			spec: v1alpha1.AAASpec{Authentication: &v1alpha1.AAAAuthentication{Methods: []v1alpha1.AAAMethod{{Type: v1alpha1.AAAMethodTypeGroup, GroupName: "a"}}}},
			want: apistatus.CodeInvalidArgument,
		},
		{
			name: "duplicate method",
			spec: v1alpha1.AAASpec{Authentication: &v1alpha1.AAAAuthentication{Methods: []v1alpha1.AAAMethod{local, local}}},
			want: apistatus.CodeInvalidArgument,
		},
		{
			name: "IPv6 server with source interface",
			spec: v1alpha1.AAASpec{ServerGroups: []v1alpha1.AAAServerGroup{{Name: "a", Type: tacacs, SourceInterfaceName: "mgmt0", Servers: []v1alpha1.AAAServer{{Address: "2001:db8::1"}}}}},
			want: apistatus.CodeInvalidArgument,
		},
		{
			name: "reserved group name",
			spec: v1alpha1.AAASpec{ServerGroups: []v1alpha1.AAAServerGroup{{Name: aaaLocalGroup, Type: tacacs}}},
			want: apistatus.CodeInvalidArgument,
		},
		{
			name: "two groups of one type",
			spec: v1alpha1.AAASpec{ServerGroups: []v1alpha1.AAAServerGroup{{Name: "a", Type: tacacs}, {Name: "b", Type: tacacs}}},
			want: apistatus.CodeInvalidArgument,
		},
		{
			name: "too many servers",
			spec: v1alpha1.AAASpec{ServerGroups: []v1alpha1.AAAServerGroup{{Name: "a", Type: tacacs, Servers: make([]v1alpha1.AAAServer, maxAAAServers+1)}}},
			want: apistatus.CodeInvalidArgument,
		},
		{
			name: "timeout with a fraction of a second",
			spec: v1alpha1.AAASpec{ServerGroups: []v1alpha1.AAAServerGroup{{Name: "a", Type: tacacs, Servers: fraction}}},
			want: apistatus.CodeInvalidArgument,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateAAASpec(tt.spec)
			se, ok := apistatus.FromError(err)
			if !ok || se.Code != tt.want {
				t.Errorf("got error %v, want code %v", err, tt.want)
			}
		})
	}
}
