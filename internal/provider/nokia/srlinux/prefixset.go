// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package srlinux

import (
	"context"
	"fmt"

	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
)

var _ provider.PrefixSetProvider = (*Provider)(nil)

func (p *Provider) EnsurePrefixSet(ctx context.Context, req *provider.PrefixSetRequest) error {
	spec := req.PrefixSet.Spec

	ps := &PrefixSet{Name: spec.Name}
	for _, entry := range spec.Entries {
		mlr := MaskLengthRangeExact
		if entry.MaskLengthRange != nil {
			mlr = entry.MaskLengthRange.String()
		}
		ps.Prefix.Set(&PrefixSetPrefix{
			IPPrefix:        entry.Prefix.String(),
			MaskLengthRange: mlr,
		})
	}

	return p.client.Update(ctx, ps)
}

func (p *Provider) DeletePrefixSet(ctx context.Context, req *provider.DeletePrefixSetRequest) error {
	return p.client.Delete(ctx, &PrefixSet{Name: req.PrefixSet.Spec.Name})
}

// MaskLengthRangeExact matches only the exact prefix length of the entry.
const MaskLengthRangeExact = "exact"

// Compile-time assertion.
var _ gnmiext.DataElement = (*PrefixSet)(nil)

// PrefixSet represents a single Nokia SRL routing-policy prefix-set list entry, keyed by name.
type PrefixSet struct {
	// Name is the list key and is used only for XPath construction. SR Linux omits
	// the key leaf from keyed reads, so it must not be part of the payload.
	Name   string                                 `json:"-"`
	Prefix gnmiext.List[string, *PrefixSetPrefix] `json:"prefix"`
}

func (ps *PrefixSet) XPath() string {
	return fmt.Sprintf("routing-policy/prefix-set[name=%s]", ps.Name)
}

// PrefixSetPrefix is a single prefix entry, keyed by ip-prefix and mask-length-range.
type PrefixSetPrefix struct {
	IPPrefix        string `json:"ip-prefix"`
	MaskLengthRange string `json:"mask-length-range"`
}

func (p *PrefixSetPrefix) Key() string { return p.IPPrefix + "/" + p.MaskLengthRange }
