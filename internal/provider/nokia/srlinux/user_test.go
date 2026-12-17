// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package srlinux

import (
	"strings"
	"testing"

	"github.com/go-crypt/crypt/algorithm/shacrypt"
)

func TestHashPassword(t *testing.T) {
	const password = "Test1234!"

	// openssl passwd -6 -salt testsalt12345678 'Test1234!'
	const stored = "$6$testsalt12345678$2asFk95xjHGgLOba7BaqPvaDCA9ZmH/PCuZLdgy4rgGSIHUTWTB1LUGTjEi0w5lKgUPWMPBGDqOinn2y5i6dp0"

	h, err := shacrypt.New(shacrypt.WithVariant(shacrypt.VariantSHA512), shacrypt.WithIterations(10000))
	if err != nil {
		t.Fatalf("shacrypt.New: %v", err)
	}
	d, err := h.Hash(password)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	storedRounds := d.Encode()

	tests := []struct {
		name   string
		stored string
		keep   bool // the stored hash must be returned unchanged
	}{
		{name: "stored hash matches", stored: stored, keep: true},
		{name: "stored hash with rounds matches", stored: storedRounds, keep: true},
		{name: "no user", stored: ""},
		{name: "password changed", stored: "$6$testsalt12345678$bel.rx5MFso1elSqYGWxHmfeletgSlCMhjkmUY4hysk1ojguelPl2NgZZK.xVZNcPuURbwxptihfpEb0Q/KpO."},
		{name: "hash created by the device from cleartext", stored: "$y$j9T$abcdefghijklmnop$0123456789"},
		{name: "salt longer than 16 characters", stored: "$6$abcdefghijklmnopqrstuvwxyz$xxxx"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := hashPassword(password, tt.stored)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.keep {
				if got != tt.stored {
					t.Fatalf("expected the stored hash to be kept, got a new one")
				}
				return
			}
			if got == tt.stored || !strings.HasPrefix(got, "$6$") || strings.Contains(got, "rounds=") {
				t.Fatalf("expected a new SHA-512 crypt hash without rounds, got %q", got)
			}
			d, err := shacrypt.Decode(got)
			if err != nil {
				t.Fatalf("decode new hash: %v", err)
			}
			if !d.Match(password) {
				t.Fatal("new hash does not match the password")
			}
		})
	}
}
