// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package nxos

import (
	"testing"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/apistatus"
	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
)

func init() {
	Register("aaa_tacacs_server", &TacacsPlusProvider{
		Name:    "10.1.1.1",
		Port:    49,
		KeyEnc:  "7",
		Timeout: 5,
	})

	tacacsGroup := &TacacsPlusProviderGroup{
		Name:  "TACACS-SERVERS",
		Vrf:   "management",
		SrcIf: NewOption("mgmt0"),
	}
	tacacsGroup.ProviderRefItems.ProviderRefList.Set(&TacacsPlusProviderRef{Name: "10.1.1.1"})
	Register("aaa_tacacs_group", tacacsGroup)

	Register("aaa_defaultauth", &AAADefaultAuth{
		Realm:              AAARealmTacacs,
		ProviderGroup:      "TACACS-SERVERS",
		Fallback:           AAAValueYes,
		Local:              AAAValueYes,
		ErrEn:              true,
		FlexibleLoginOrder: AAAValueNo,
	})

	Register("aaa_defaultauth_flexible", &AAADefaultAuth{
		Realm:              AAARealmLocal,
		ProviderGroup:      "TACACS-SERVERS",
		Fallback:           AAAValueYes,
		Local:              AAAValueYes,
		FlexibleLoginOrder: AAAValueYes,
	})

	Register("aaa_consoleauth", &AAAConsoleAuth{
		Realm:         AAARealmTacacs,
		ProviderGroup: "TACACS-SERVERS",
		Fallback:      AAAValueYes,
		Local:         AAAValueYes,
	})

	Register("aaa_author", &AAADefaultAuthor{
		CmdType:       "config",
		ProviderGroup: "TACACS-SERVERS",
	})

	Register("aaa_acct", &AAADefaultAcc{
		Realm:         AAARealmTacacs,
		ProviderGroup: "TACACS-SERVERS",
	})
}

func TestEnsureAAARejectsLocalFirstWithoutFlexibleLoginOrder(t *testing.T) {
	group := v1alpha1.AAAMethod{Type: v1alpha1.AAAMethodTypeGroup, GroupName: "GR_TACACS"}
	tests := []struct {
		name    string
		methods []v1alpha1.AAAMethod
	}{
		{"local group", []v1alpha1.AAAMethod{{Type: v1alpha1.AAAMethodTypeLocal}, group}},
		{"local none group", []v1alpha1.AAAMethod{{Type: v1alpha1.AAAMethodTypeLocal}, {Type: v1alpha1.AAAMethodTypeNone}, group}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			aaa := new(v1alpha1.AAA)
			aaa.Spec.Authentication = &v1alpha1.AAAAuthentication{Methods: tt.methods}

			// Validation must fail before any gNMI calls.
			p := &Provider{client: &gnmiext.ClientMock{}}
			err := p.EnsureAAA(t.Context(), &provider.EnsureAAARequest{AAA: aaa})
			se, ok := apistatus.FromError(err)
			if !ok || se.Code != apistatus.CodeInvalidArgument || len(se.FieldViolations) != 1 ||
				se.FieldViolations[0].Field != "spec.authentication.methods" {
				t.Fatalf("EnsureAAA() error = %v, want InvalidArgument for spec.authentication.methods", err)
			}
		})
	}
}
