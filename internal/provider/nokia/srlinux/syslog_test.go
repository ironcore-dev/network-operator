// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package srlinux

import (
	"strings"
	"testing"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/apistatus"
)

func TestValidateSyslogSpec(t *testing.T) {
	facility := func(name string) v1alpha1.LogFacility {
		return v1alpha1.LogFacility{Name: name, Severity: v1alpha1.SeverityWarning}
	}
	tests := []struct {
		name       string
		facilities []v1alpha1.LogFacility
		wantErr    string // substring expected in the error, empty means no error
	}{
		{name: "valid distinct facilities", facilities: []v1alpha1.LogFacility{facility("kern"), facility("auth")}},
		{name: "duplicate facility name", facilities: []v1alpha1.LogFacility{facility("kern"), facility("kern")}, wantErr: `duplicate facility "kern"`},
		{name: "unsupported facility name", facilities: []v1alpha1.LogFacility{facility("bogus")}, wantErr: `unsupported facility "bogus"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateSyslogSpec(v1alpha1.SyslogSpec{Facilities: tt.facilities})
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}
				return
			}
			statusErr, ok := apistatus.FromError(err)
			if !ok {
				t.Fatalf("expected a *StatusError, got %T: %v", err, err)
			}
			if statusErr.Code != apistatus.CodeInvalidArgument {
				t.Fatalf("expected CodeInvalidArgument, got %v", statusErr.Code)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("expected error to contain %q, got %q", tt.wantErr, err.Error())
			}
		})
	}
}
