// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package srlinux

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/apistatus"
	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
)

var _ provider.RoutingPolicyProvider = (*Provider)(nil)

func (p *Provider) EnsureRoutingPolicy(ctx context.Context, req *provider.EnsureRoutingPolicyRequest) error {
	pol := &RoutingPolicy{Name: req.Name}

	// SR Linux evaluates statements in the order they are configured, so send them sorted by sequence.
	stmts := slices.SortedFunc(slices.Values(req.Statements), func(a, b provider.PolicyStatement) int {
		return cmp.Compare(a.Sequence, b.Sequence)
	})
	pol.Statement = make([]*RoutingPolicyStatement, 0, len(stmts))
	for _, stmt := range stmts {
		result, err := toSRLPolicyResult(stmt.Actions.RouteDisposition)
		if err != nil {
			return err
		}
		s := &RoutingPolicyStatement{
			Name: strconv.Itoa(int(stmt.Sequence)),
			Action: RoutingPolicyAction{
				PolicyResult: result,
			},
		}

		for _, cond := range stmt.Conditions {
			switch c := cond.(type) {
			case provider.MatchPrefixSetCondition:
				s.ensureMatch().Prefix = &RoutingPolicyPrefixMatch{
					PrefixSet:       c.PrefixSet.Spec.Name,
					MatchSetOptions: MatchSetOptionsAny,
				}
			case provider.MatchCommunitySetCondition:
				opts := MatchSetOptionsAny
				if c.MatchAll {
					opts = MatchSetOptionsAll
				}
				// A statement can match both a standard and an extended community set.
				match := s.ensureMatch()
				if match.BGP == nil {
					match.BGP = &RoutingPolicyBGPMatch{}
				}
				if c.CommunitySet.Spec.Type == v1alpha1.CommunitySetTypeExtended {
					match.BGP.ExtendedCommunity = &RoutingPolicyExtCommunityMatch{
						ExtendedCommunitySet: c.CommunitySet.Spec.Name,
						MatchSetOptions:      opts,
					}
				} else {
					match.BGP.StandardCommunity = &RoutingPolicyStdCommunityMatch{
						StandardCommunitySet: c.CommunitySet.Spec.Name,
						MatchSetOptions:      opts,
					}
				}
			}
		}

		if stmt.Actions.BgpActions != nil {
			bgp, err := toBGPActions(stmt.Actions.BgpActions)
			if err != nil {
				return err
			}
			s.Action.BGP = bgp
		}

		pol.Statement = append(pol.Statement, s)
	}

	return p.client.Update(ctx, pol)
}

// toBGPActions maps the supported BGP actions of a statement to the SR Linux native bgp action container.
func toBGPActions(a *provider.BgpActions) (*RoutingPolicyActionBGP, error) {
	bgp := &RoutingPolicyActionBGP{}

	if a.SetCommunity != nil {
		action, err := toCommunityAction(a.SetCommunity, "setCommunity")
		if err != nil {
			return nil, err
		}
		bgp.StandardCommunity = action
	}
	if a.SetExtCommunity != nil {
		action, err := toCommunityAction(a.SetExtCommunity, "setExtCommunity")
		if err != nil {
			return nil, err
		}
		bgp.ExtendedCommunity = action
	}
	if a.SetNextHop != nil {
		bgp.NextHop = &RoutingPolicyNextHopAction{Set: a.SetNextHop.Address.String()}
	}
	if a.SetASPath != nil {
		asPath, err := toASPathAction(a.SetASPath)
		if err != nil {
			return nil, err
		}
		bgp.ASPath = asPath
	}
	return bgp, nil
}

// toCommunityAction maps a set-community action to the SR Linux typed standard-community or extended-community
// action, which references a community set by name. SR Linux has no inline community values, so the deprecated
// inline communities are unsupported; the referenced CommunitySet must hold literal values only.
func toCommunityAction(a *provider.SetCommunityAction, name string) (*RoutingPolicyCommunityAction, error) {
	field := "spec.statements[].actions.bgpActions." + name
	if a.CommunitySet == nil {
		return nil, apistatus.NewUnsupportedFieldError(apistatus.FieldViolation{
			Field:       field + ".communities",
			Description: "inline communities are not supported by the Nokia SR Linux provider; reference a CommunitySet with communitySetRef instead",
		})
	}
	// Only validates that the members are literal values: SR Linux references the set by name.
	if _, err := a.Values(field + ".communitySetRef"); err != nil {
		return nil, err
	}
	operation := SRLCommunityOperationReplace
	if a.Operation == v1alpha1.CommunityOperationAdd {
		operation = SRLCommunityOperationAdd
	}
	return &RoutingPolicyCommunityAction{
		Operation:      operation,
		ReferencedSets: []string{a.CommunitySet.Spec.Name},
	}, nil
}

// toASPathAction maps the API AS-path action to the SR Linux native as-path container.
// SR Linux supports prepend (as-number + repeat-n) and setting the whole path (as-path replace).
func toASPathAction(a *v1alpha1.SetASPathAction) (*RoutingPolicyASPathAction, error) {
	if a.Prepend != nil && a.ASNumber != nil {
		return nil, apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
			Field:       "spec.statements[].actions.bgpActions.setASPath",
			Description: "prepend and asNumber cannot be combined on Nokia SR Linux, which skips the prepend when the whole AS path is set",
		})
	}
	out := &RoutingPolicyASPathAction{}
	if a.Prepend != nil {
		if a.Prepend.UseLastAS != nil {
			return nil, apistatus.NewUnsupportedFieldError(apistatus.FieldViolation{
				Field:       "spec.statements[].actions.bgpActions.setASPath.prepend.useLastAS",
				Description: "useLastAS is not supported by the Nokia SR Linux routing-policy model",
			})
		}
		p := &RoutingPolicyASPathPrepend{RepeatN: 1}
		if a.Prepend.ASNumber != nil {
			asn, err := asnToUint32(*a.Prepend.ASNumber, "spec.statements[].actions.bgpActions.setASPath.prepend.asNumber")
			if err != nil {
				return nil, err
			}
			p.ASNumber = asn
		}
		out.Prepend = p
	}
	if a.Replace != nil {
		// The API replaces matching AS numbers (a given one, or all private ones) inside the path. The SR Linux
		// as-path replace action instead clears the whole path, so mapping one onto the other would change routing
		// silently. Setting the whole path is available as setASPath.asNumber.
		return nil, apistatus.NewUnsupportedFieldError(apistatus.FieldViolation{
			Field:       "spec.statements[].actions.bgpActions.setASPath.replace",
			Description: "replacing AS numbers within the AS path is not supported by the Nokia SR Linux routing-policy model; use setASPath.asNumber to set the whole AS path",
		})
	}
	if a.ASNumber != nil {
		asn, err := asnToUint32(*a.ASNumber, "spec.statements[].actions.bgpActions.setASPath.asNumber")
		if err != nil {
			return nil, err
		}
		out.Replace = []uint32{asn}
	}
	return out, nil
}

// asnToUint32 converts an AS number in plain (1-4294967295) or dotted (high.low, RFC 5396) notation to
// the uint32 that SR Linux uses on the wire. The device returns AS numbers as JSON numbers, so they must
// not be modelled as strings.
func asnToUint32(asn intstr.IntOrString, field string) (uint32, error) {
	invalid := func() error {
		return apistatus.NewInvalidArgumentError(apistatus.FieldViolation{
			Field:       field,
			Description: fmt.Sprintf("invalid AS number %q", asn.String()),
		})
	}
	if asn.Type == intstr.Int {
		if asn.IntVal < 1 {
			return 0, invalid()
		}
		return uint32(asn.IntVal), nil
	}
	high, low, dotted := strings.Cut(asn.StrVal, ".")
	if !dotted {
		v, err := strconv.ParseUint(asn.StrVal, 10, 32)
		if err != nil || v == 0 {
			return 0, invalid()
		}
		return uint32(v), nil
	}
	h, err := strconv.ParseUint(high, 10, 16)
	if err != nil {
		return 0, invalid()
	}
	l, err := strconv.ParseUint(low, 10, 16)
	if err != nil || h|l == 0 {
		return 0, invalid()
	}
	return uint32(h)<<16 | uint32(l), nil
}

func (p *Provider) DeleteRoutingPolicy(ctx context.Context, req *provider.DeleteRoutingPolicyRequest) error {
	return p.client.Delete(ctx, &RoutingPolicy{Name: req.Name})
}

// toSRLPolicyResult maps the API route disposition to the SR Linux policy-result. An unknown
// disposition is an error rather than a silent reject, as in the NX-OS provider.
func toSRLPolicyResult(rd v1alpha1.RouteDisposition) (SRLPolicyResult, error) {
	switch rd {
	case v1alpha1.AcceptRoute:
		return SRLPolicyResultAccept, nil
	case v1alpha1.RejectRoute:
		return SRLPolicyResultReject, nil
	default:
		return "", fmt.Errorf("routing policy: unsupported action %q", rd)
	}
}

// SRLPolicyResult represents the SR Linux native routing policy result values.
type SRLPolicyResult string

const (
	SRLPolicyResultAccept SRLPolicyResult = "accept"
	SRLPolicyResultReject SRLPolicyResult = "reject"
)

// MatchSetOptions represents the match-set-options for prefix and community matching.
type MatchSetOptions string

const (
	MatchSetOptionsAny MatchSetOptions = "any"
	MatchSetOptionsAll MatchSetOptions = "all"
)

// SRLCommunityOperation represents the SR Linux bgp-set-community-operation-type values.
type SRLCommunityOperation string

const (
	SRLCommunityOperationAdd     SRLCommunityOperation = "add"
	SRLCommunityOperationReplace SRLCommunityOperation = "replace"
)

var _ gnmiext.DataElement = (*RoutingPolicy)(nil)

// RoutingPolicy targets a single policy entry in the SR Linux native routing-policy container.
type RoutingPolicy struct {
	// Name is the policy key. It is part of the XPath and not of the payload: SR Linux omits the key leaf
	// of a keyed get, so a `json:"name"` tag would be zeroed on read-back and break comparison and deletion.
	Name string `json:"-"`
	// Statement is a slice, not a [gnmiext.List]: the YANG list is `ordered-by user` and SR Linux evaluates
	// statements in configuration order, so the order is part of the configuration and of the comparison.
	Statement []*RoutingPolicyStatement `json:"statement"`
}

func (rp *RoutingPolicy) XPath() string {
	return fmt.Sprintf("routing-policy/policy[name=%s]", rp.Name)
}

// RoutingPolicyStatement represents a single statement in a routing policy.
type RoutingPolicyStatement struct {
	Name   string              `json:"name"`
	Match  *RoutingPolicyMatch `json:"match,omitempty"`
	Action RoutingPolicyAction `json:"action"`
}

func (s *RoutingPolicyStatement) ensureMatch() *RoutingPolicyMatch {
	if s.Match == nil {
		s.Match = &RoutingPolicyMatch{}
	}
	return s.Match
}

// RoutingPolicyMatch holds the match conditions for a statement.
type RoutingPolicyMatch struct {
	Prefix *RoutingPolicyPrefixMatch `json:"prefix,omitempty"`
	BGP    *RoutingPolicyBGPMatch    `json:"bgp,omitempty"`
}

// RoutingPolicyPrefixMatch holds the prefix-set match condition.
type RoutingPolicyPrefixMatch struct {
	PrefixSet       string          `json:"prefix-set"`
	MatchSetOptions MatchSetOptions `json:"match-set-options"`
}

// RoutingPolicyBGPMatch holds BGP-specific match conditions. Standard and extended
// community matches use their dedicated containers, each referencing a named
// standard-community-set or extended-community-set respectively.
type RoutingPolicyBGPMatch struct {
	StandardCommunity *RoutingPolicyStdCommunityMatch `json:"standard-community,omitempty"`
	ExtendedCommunity *RoutingPolicyExtCommunityMatch `json:"extended-community,omitempty"`
}

// RoutingPolicyStdCommunityMatch maps to match/bgp/standard-community. The
// standard-community-set is a reference to a named standard-community-set.
type RoutingPolicyStdCommunityMatch struct {
	StandardCommunitySet string          `json:"standard-community-set"`
	MatchSetOptions      MatchSetOptions `json:"match-set-options"`
}

// RoutingPolicyExtCommunityMatch maps to match/bgp/extended-community. The
// extended-community-set is a reference to a named extended-community-set.
type RoutingPolicyExtCommunityMatch struct {
	ExtendedCommunitySet string          `json:"extended-community-set"`
	MatchSetOptions      MatchSetOptions `json:"match-set-options"`
}

// RoutingPolicyAction holds the action for a statement.
type RoutingPolicyAction struct {
	PolicyResult SRLPolicyResult         `json:"policy-result"`
	BGP          *RoutingPolicyActionBGP `json:"bgp,omitempty"`
}

// RoutingPolicyActionBGP holds BGP-specific actions for a statement.
type RoutingPolicyActionBGP struct {
	ASPath            *RoutingPolicyASPathAction    `json:"as-path,omitempty"`
	StandardCommunity *RoutingPolicyCommunityAction `json:"standard-community,omitempty"`
	ExtendedCommunity *RoutingPolicyCommunityAction `json:"extended-community,omitempty"`
	NextHop           *RoutingPolicyNextHopAction   `json:"next-hop,omitempty"`
}

// RoutingPolicyCommunityAction maps to action/bgp/standard-community and action/bgp/extended-community,
// which modify the communities of a route with those of the referenced standard-community-set or
// extended-community-set.
type RoutingPolicyCommunityAction struct {
	Operation      SRLCommunityOperation `json:"operation"`
	ReferencedSets []string              `json:"referenced-sets"`
}

// RoutingPolicyASPathAction maps to action/bgp/as-path. prepend and replace are
// mutually exclusive; replace takes precedence on the device when both are set.
type RoutingPolicyASPathAction struct {
	Prepend *RoutingPolicyASPathPrepend `json:"prepend,omitempty"`
	Replace []uint32                    `json:"replace,omitempty"`
}

// RoutingPolicyASPathPrepend maps to action/bgp/as-path/prepend.
type RoutingPolicyASPathPrepend struct {
	ASNumber uint32 `json:"as-number"`
	RepeatN  int32  `json:"repeat-n"`
}

// RoutingPolicyNextHopAction maps to action/bgp/next-hop. Set carries an IP address
// or the literal "self".
type RoutingPolicyNextHopAction struct {
	Set string `json:"set"`
}
