// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/util/intstr"
)

// ParseASNumber parses and validates an autonomous system number (ASN) in plain
// or dotted (high.low) notation as defined in [RFC 5396].
//
// [RFC 5396]: https://datatracker.ietf.org/doc/html/rfc5396
func ParseASNumber(asn intstr.IntOrString) (uint32, error) {
	if asn.Type == intstr.Int {
		if asn.IntVal < 1 {
			return 0, fmt.Errorf("AS number %d must be >=1 (for larger values use string format to support full range 1-4294967295)", asn.IntVal)
		}
		return uint32(asn.IntVal), nil // #nosec G115 -- checked >= 1 above; IntVal is int32.
	}

	asnStr := asn.StrVal

	if !strings.Contains(asnStr, ".") {
		asnValue, err := strconv.ParseInt(asnStr, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid AS number format %q: %w", asnStr, err)
		}
		if asnValue < 1 || asnValue > math.MaxUint32 {
			return 0, fmt.Errorf("AS number %d is out of valid range (1-4294967295)", asnValue)
		}
		return uint32(asnValue), nil
	}

	parts := strings.Split(asnStr, ".")
	if len(parts) != 2 {
		return 0, fmt.Errorf("invalid AS number dotted notation %q: must be in format high.low", asnStr)
	}

	high, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid AS number dotted notation %q: high part is not a valid number: %w", asnStr, err)
	}
	if high < 0 || high > math.MaxUint16 {
		return 0, fmt.Errorf("invalid AS number dotted notation %q: high part %d is out of valid range (0-65535)", asnStr, high)
	}

	low, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid AS number dotted notation %q: low part is not a valid number: %w", asnStr, err)
	}
	if low < 0 || low > math.MaxUint16 {
		return 0, fmt.Errorf("invalid AS number dotted notation %q: low part %d is out of valid range (0-65535)", asnStr, low)
	}

	if high == 0 && low == 0 {
		return 0, fmt.Errorf("invalid AS number dotted notation %q: AS number 0.0 is reserved", asnStr)
	}

	return uint32(high)<<16 | uint32(low), nil
}
