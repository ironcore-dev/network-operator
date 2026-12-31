// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package nxos

import (
	"encoding/json"
	"testing"
)

func TestOptionJSON(t *testing.T) {
	t.Run("string unmarshal", func(t *testing.T) {
		tests := []struct {
			name string
			in   string
			want string
			set  bool
		}{
			{name: "null", in: `null`, set: false},
			{name: "empty string", in: `""`, set: false},
			{name: "unset marker", in: `"DME_UNSET_PROPERTY_MARKER"`, set: false},
			{name: "configured", in: `"lo9"`, want: "lo9", set: true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got := NewOption("previous")
				if err := json.Unmarshal([]byte(tt.in), &got); err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if !tt.set {
					if got.Value != nil {
						t.Fatalf("got %q, want nil", *got.Value)
					}
					return
				}
				if got.Value == nil || *got.Value != tt.want {
					t.Fatalf("got %v, want %q", got.Value, tt.want)
				}
			})
		}
	})

	t.Run("int unmarshal", func(t *testing.T) {
		tests := []struct {
			name string
			in   string
			want int
			set  bool
		}{
			{name: "null", in: `null`, set: false},
			{name: "zero", in: `0`, set: false},
			{name: "unset marker", in: `"DME_UNSET_PROPERTY_MARKER"`, set: false},
			{name: "non-zero", in: `42`, want: 42, set: true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got := NewOption(7)
				if err := json.Unmarshal([]byte(tt.in), &got); err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if !tt.set {
					if got.Value != nil {
						t.Fatalf("got %d, want nil", *got.Value)
					}
					return
				}
				if got.Value == nil || *got.Value != tt.want {
					t.Fatalf("got %v, want %d", got.Value, tt.want)
				}
			})
		}
	})

	t.Run("marshal", func(t *testing.T) {
		unset, err := json.Marshal(Option[string]{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if string(unset) != `"DME_UNSET_PROPERTY_MARKER"` {
			t.Fatalf("unset = %s, want %q", unset, "DME_UNSET_PROPERTY_MARKER")
		}
		set, err := json.Marshal(NewOption("lo9"))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if string(set) != `"lo9"` {
			t.Fatalf("set = %s, want %q", set, "lo9")
		}
	})
}
