// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package srlinux

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/apistatus"
	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
)

var _ provider.CommunitySetProvider = (*Provider)(nil)

// extCommunityTypes are the prefixes SR Linux requires on extended-community-set members
// (srl_nokia-policy-types:bgp-ext-community-regexp-type2), each optionally preceded by "^".
var extCommunityTypes = []string{"target", "origin", "color", "ext", "link-bandwidth", "bgp-tunnel-encap:", "gbp-tag"}

func (p *Provider) EnsureCommunitySet(ctx context.Context, req *provider.CommunitySetRequest) error {
	spec := req.CommunitySet.Spec
	cl := &CommunityList{Type: spec.Type, Name: spec.Name}
	for _, m := range spec.Members {
		if spec.Type == v1alpha1.CommunitySetTypeExtended && !hasExtCommunityType(m.Regex) {
			return apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
				Field:       "spec.members[].regex",
				Description: fmt.Sprintf("extended community %q must start with its type on Nokia SR Linux, one of %s (e.g. \"target:65000:100\")", m.Regex, strings.Join(extCommunityTypes, ", ")),
			})
		}
		cl.Member = append(cl.Member, m.Regex)
	}
	// The member leaf-list is not ordered by user, so the sequence carries no meaning on the device;
	// a fixed order keeps the desired state comparable with what the device returns.
	slices.Sort(cl.Member)
	return p.client.Update(ctx, cl)
}

func (p *Provider) DeleteCommunitySet(ctx context.Context, req *provider.CommunitySetDeleteRequest) error {
	return p.client.Delete(ctx, &CommunityList{
		Type: req.CommunitySet.Spec.Type,
		Name: req.CommunitySet.Spec.Name,
	})
}

func hasExtCommunityType(member string) bool {
	member = strings.TrimPrefix(member, "^")
	return slices.ContainsFunc(extCommunityTypes, func(t string) bool { return strings.HasPrefix(member, t) })
}

var _ gnmiext.DataElement = (*CommunityList)(nil)

// CommunityList targets a standard-community-set or extended-community-set entry in the
// SR Linux native routing-policy container, selected by Type.
type CommunityList struct {
	Type v1alpha1.CommunitySetType `json:"-"`
	// Name is the set key. It is part of the XPath only, since SR Linux omits the key leaf of a keyed get.
	Name   string   `json:"-"`
	Member []string `json:"member"`
}

func (c *CommunityList) XPath() string {
	if c.Type == v1alpha1.CommunitySetTypeExtended {
		return fmt.Sprintf("routing-policy/extended-community-set[name=%s]", c.Name)
	}
	return fmt.Sprintf("routing-policy/standard-community-set[name=%s]", c.Name)
}
