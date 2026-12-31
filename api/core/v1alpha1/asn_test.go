// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"testing"

	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestParseASNumber(t *testing.T) {
	tests := []struct {
		name    string
		in      intstr.IntOrString
		want    uint32
		wantErr bool
	}{
		{name: "int 2-byte", in: intstr.FromInt(65001), want: 65001},
		{name: "int 4-byte", in: intstr.FromInt(420000), want: 420000},
		{name: "string 4-byte", in: intstr.FromString("4200000001"), want: 4200000001},
		{name: "int zero", in: intstr.FromInt(0), wantErr: true},
		{name: "int negative", in: intstr.FromInt(-1), wantErr: true},
		{name: "string plain 2-byte", in: intstr.FromString("65001"), want: 65001},
		{name: "string plain max uint32", in: intstr.FromString("4294967295"), want: 4294967295},
		{name: "string plain zero", in: intstr.FromString("0"), wantErr: true},
		{name: "string plain overflow", in: intstr.FromString("4294967296"), wantErr: true},
		{name: "string plain non-numeric", in: intstr.FromString("abc"), wantErr: true},
		{name: "dotted 0.1", in: intstr.FromString("0.1"), want: 1},
		{name: "dotted 1.0", in: intstr.FromString("1.0"), want: 65536},
		{name: "dotted 1.100", in: intstr.FromString("1.100"), want: 65636},
		{name: "dotted max", in: intstr.FromString("65535.65535"), want: 4294967295},
		{name: "dotted 0.0 reserved", in: intstr.FromString("0.0"), wantErr: true},
		{name: "dotted high overflow", in: intstr.FromString("65536.1"), wantErr: true},
		{name: "dotted low overflow", in: intstr.FromString("1.65536"), wantErr: true},
		{name: "dotted extra parts", in: intstr.FromString("1.2.3"), wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseASNumber(tt.in)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ParseASNumber(%v) = %d, want error", tt.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseASNumber(%v) unexpected error: %v", tt.in, err)
			}
			if got != tt.want {
				t.Fatalf("ParseASNumber(%v) = %d, want %d", tt.in, got, tt.want)
			}
		})
	}
}
