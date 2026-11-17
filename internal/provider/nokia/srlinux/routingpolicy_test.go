// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package srlinux

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/apistatus"
	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
)

func TestASNToUint32(t *testing.T) {
	tests := []struct {
		name    string
		asn     intstr.IntOrString
		want    uint32
		wantErr bool
	}{
		{name: "int", asn: intstr.FromInt32(65000), want: 65000},
		{name: "plain string max", asn: intstr.FromString("4294967295"), want: 4294967295},
		{name: "dotted", asn: intstr.FromString("1.10"), want: 65546},
		{name: "dotted max", asn: intstr.FromString("65535.65535"), want: 4294967295},
		{name: "int zero", asn: intstr.FromInt32(0), wantErr: true},
		{name: "dotted zero", asn: intstr.FromString("0.0"), wantErr: true},
		{name: "above uint32", asn: intstr.FromString("4294967296"), wantErr: true},
		{name: "dotted high part out of range", asn: intstr.FromString("65536.0"), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := asnToUint32(tt.asn, "spec.test")
			if tt.wantErr {
				assertStatusCode(t, err, apistatus.CodeInvalidArgument, "spec.test")
				return
			}
			if err != nil {
				t.Fatalf("asnToUint32(%q) error = %v", tt.asn.String(), err)
			}
			if got != tt.want {
				t.Errorf("asnToUint32(%q) = %d, want %d", tt.asn.String(), got, tt.want)
			}
		})
	}
}

func TestToASPathAction(t *testing.T) {
	asn := func(s string) *intstr.IntOrString {
		v := intstr.Parse(s)
		return &v
	}
	useLastAS := int32(1)

	tests := []struct {
		name      string
		action    *v1alpha1.SetASPathAction
		wantCode  apistatus.Code
		wantField string
	}{
		{
			name:      "prepend useLastAS is unsupported",
			action:    &v1alpha1.SetASPathAction{Prepend: &v1alpha1.SetASPathPrepend{UseLastAS: &useLastAS}},
			wantCode:  apistatus.CodeUnsupportedField,
			wantField: "spec.statements[].actions.bgpActions.setASPath.prepend.useLastAS",
		},
		{
			name:      "replace privateAS is unsupported",
			action:    &v1alpha1.SetASPathAction{Replace: &v1alpha1.SetASPathReplace{PrivateAS: true, Replacement: intstr.FromInt32(65100)}},
			wantCode:  apistatus.CodeUnsupportedField,
			wantField: "spec.statements[].actions.bgpActions.setASPath.replace",
		},
		{
			name:      "invalid prepend asNumber",
			action:    &v1alpha1.SetASPathAction{Prepend: &v1alpha1.SetASPathPrepend{ASNumber: asn("70000.1")}},
			wantCode:  apistatus.CodeInvalidArgument,
			wantField: "spec.statements[].actions.bgpActions.setASPath.prepend.asNumber",
		},
		{
			// SR Linux can only set the whole path; mapping this would drop the other AS numbers silently.
			name:      "replace of a given AS number is unsupported",
			action:    &v1alpha1.SetASPathAction{Replace: &v1alpha1.SetASPathReplace{ASNumber: asn("65001"), Replacement: intstr.FromString("65100")}},
			wantCode:  apistatus.CodeUnsupportedField,
			wantField: "spec.statements[].actions.bgpActions.setASPath.replace",
		},
		{
			// SR Linux skips the prepend when the whole path is set, so it would be dropped silently.
			name:      "prepend combined with asNumber is invalid",
			action:    &v1alpha1.SetASPathAction{Prepend: &v1alpha1.SetASPathPrepend{ASNumber: asn("65001")}, ASNumber: asn("65100")},
			wantCode:  apistatus.CodeInvalidArgument,
			wantField: "spec.statements[].actions.bgpActions.setASPath",
		},
		{
			name: "replace combined with prepend is unsupported",
			action: &v1alpha1.SetASPathAction{
				Prepend: &v1alpha1.SetASPathPrepend{ASNumber: asn("65001")},
				Replace: &v1alpha1.SetASPathReplace{PrivateAS: true, Replacement: intstr.FromInt32(65100)},
			},
			wantCode:  apistatus.CodeUnsupportedField,
			wantField: "spec.statements[].actions.bgpActions.setASPath.replace",
		},
		{
			name:      "invalid asNumber",
			action:    &v1alpha1.SetASPathAction{ASNumber: asn("4294967296")},
			wantCode:  apistatus.CodeInvalidArgument,
			wantField: "spec.statements[].actions.bgpActions.setASPath.asNumber",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := toASPathAction(tt.action)
			assertStatusCode(t, err, tt.wantCode, tt.wantField)
		})
	}
}

func TestEnsureRoutingPolicyUnknownDisposition(t *testing.T) {
	// The mock has no functions set, so any device call panics: an unknown disposition must fail before.
	p := &Provider{client: &gnmiext.ClientMock{}}

	err := p.EnsureRoutingPolicy(t.Context(), &provider.EnsureRoutingPolicyRequest{
		Name: "p",
		Statements: []provider.PolicyStatement{{
			Sequence: 10,
			Actions:  provider.PolicyActions{RouteDisposition: "Bogus"},
		}},
	})
	if err == nil || !strings.Contains(err.Error(), `unsupported action "Bogus"`) {
		t.Errorf("EnsureRoutingPolicy() error = %v, want unsupported action", err)
	}
}

func TestEnsureRoutingPolicyInvalidSpec(t *testing.T) {
	// The mock has no functions set, so any device call panics: an invalid spec must fail before.
	p := &Provider{client: &gnmiext.ClientMock{}}
	bad := intstr.FromString("70000.1")

	err := p.EnsureRoutingPolicy(t.Context(), &provider.EnsureRoutingPolicyRequest{
		Name: "p",
		Statements: []provider.PolicyStatement{{
			Sequence: 10,
			Actions: provider.PolicyActions{
				RouteDisposition: v1alpha1.AcceptRoute,
				BgpActions:       &provider.BgpActions{SetASPath: &v1alpha1.SetASPathAction{ASNumber: &bad}},
			},
		}},
	})
	assertStatusCode(t, err, apistatus.CodeInvalidArgument, "spec.statements[].actions.bgpActions.setASPath.asNumber")
}

// TestEnsureRoutingPolicyCommunityActions covers the error paths of set-community actions, which the gNMI
// txtar tests cannot express: inline communities are unsupported and referenced sets must be literal.
func TestEnsureRoutingPolicyCommunityActions(t *testing.T) {
	communitySet := func(regex string) *v1alpha1.CommunitySet {
		return &v1alpha1.CommunitySet{
			Name: "tag",
			Spec: v1alpha1.CommunitySetSpec{
				Name:    "TAG",
				Type:    v1alpha1.CommunitySetTypeStandard,
				Members: []v1alpha1.CommunityMember{{Sequence: 10, Regex: regex}},
			},
		}
	}

	tests := []struct {
		name      string
		stmt      provider.PolicyStatement
		wantCode  apistatus.Code
		wantField string
	}{
		{
			name: "inline communities are unsupported",
			stmt: provider.PolicyStatement{
				Actions: provider.PolicyActions{BgpActions: &provider.BgpActions{
					SetCommunity: &provider.SetCommunityAction{Communities: []string{"65000:100"}},
				}},
			},
			wantCode:  apistatus.CodeUnsupportedField,
			wantField: "spec.statements[].actions.bgpActions.setCommunity.communities",
		},
		{
			name: "inline extended communities are unsupported",
			stmt: provider.PolicyStatement{
				Actions: provider.PolicyActions{BgpActions: &provider.BgpActions{
					SetExtCommunity: &provider.SetCommunityAction{Communities: []string{"target:65000:100"}},
				}},
			},
			wantCode:  apistatus.CodeUnsupportedField,
			wantField: "spec.statements[].actions.bgpActions.setExtCommunity.communities",
		},
		{
			name: "referenced set with a regular expression member is invalid",
			stmt: provider.PolicyStatement{
				Actions: provider.PolicyActions{BgpActions: &provider.BgpActions{
					SetCommunity: &provider.SetCommunityAction{CommunitySet: communitySet("65000:[0-9]+")},
				}},
			},
			wantCode:  apistatus.CodeInvalidArgument,
			wantField: "spec.statements[].actions.bgpActions.setCommunity.communitySetRef",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The mock has no functions set, so any device call panics: the invalid spec must fail before.
			p := &Provider{client: &gnmiext.ClientMock{}}
			tt.stmt.Sequence = 10
			tt.stmt.Actions.RouteDisposition = v1alpha1.AcceptRoute

			err := p.EnsureRoutingPolicy(t.Context(), &provider.EnsureRoutingPolicyRequest{
				Name:       "p",
				Statements: []provider.PolicyStatement{tt.stmt},
			})
			assertStatusCode(t, err, tt.wantCode, tt.wantField)
		})
	}
}

func assertStatusCode(t *testing.T, err error, code apistatus.Code, field string) {
	t.Helper()
	se, ok := apistatus.FromError(err)
	if !ok {
		t.Fatalf("error = %v, want a StatusError with code %s", err, code)
	}
	if se.Code != code {
		t.Errorf("code = %s, want %s", se.Code, code)
	}
	if len(se.FieldViolations) != 1 || se.FieldViolations[0].Field != field {
		t.Errorf("field violations = %+v, want one for %s", se.FieldViolations, field)
	}
}
