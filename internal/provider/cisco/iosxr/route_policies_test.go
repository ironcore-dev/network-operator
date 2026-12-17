// SPDX-FileCopyrightText: 2026 SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package iosxr

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/apistatus"
	"github.com/ironcore-dev/network-operator/internal/provider"
)

func init() {
	pl, err := NewPolicyString("TEST-POLICY", []provider.PolicyStatement{
		{
			Sequence: 10,
			Conditions: []provider.PolicyCondition{
				provider.MatchPrefixSetCondition{
					PrefixSet: &v1alpha1.PrefixSet{
						Spec: v1alpha1.PrefixSetSpec{
							Entries: []v1alpha1.PrefixEntry{
								{
									Prefix: v1alpha1.IPPrefix{
										Prefix: netip.MustParsePrefix("10.0.0.0/8"),
									},
								},
							},
						},
					},
				},
			},
			Actions: provider.PolicyActions{
				RouteDisposition: v1alpha1.AcceptRoute,
				BgpActions: &provider.BgpActions{
					SetCommunity: &provider.SetCommunityAction{
						Communities: []string{"65000:100"},
					},
				},
			},
		},
	})
	if err != nil {
		panic(err)
	}

	rpl := RoutePolicy{
		Name: "TEST-POLICY",
		Body: pl.String(),
	}
	Register("routepolicy", &rpl)
}

// readGoldenFile reads a golden file from testdata/route_policies
func readGoldenFile(t *testing.T, filename string) string {
	t.Helper()

	path := filepath.Join("testdata", "route_policies", filename)
	content, err := os.ReadFile(path)
	require.NoError(t, err, "failed to read golden file %s", filename)

	return string(content)
}

func TestRoutePolicyString(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		policyName string
		statements []provider.PolicyStatement
		goldenFile string
		wantErr    bool
	}{
		{
			name:       "simple policy with prefix match and community",
			policyName: "TEST-POLICY",
			statements: []provider.PolicyStatement{
				{
					Sequence: 10,
					Conditions: []provider.PolicyCondition{
						provider.MatchPrefixSetCondition{
							PrefixSet: &v1alpha1.PrefixSet{
								Spec: v1alpha1.PrefixSetSpec{
									Entries: []v1alpha1.PrefixEntry{
										{
											Prefix: v1alpha1.IPPrefix{
												Prefix: netip.MustParsePrefix("10.0.0.0/8"),
											},
										},
									},
								},
							},
						},
					},
					Actions: provider.PolicyActions{
						RouteDisposition: v1alpha1.AcceptRoute,
						BgpActions: &provider.BgpActions{
							SetCommunity: &provider.SetCommunityAction{
								Communities: []string{"65000:100"},
							},
						},
					},
				},
			},
			goldenFile: "simple_policy.txt",
			wantErr:    false,
		},
		{
			name:       "multiple statements with different actions",
			policyName: "MULTI-STATEMENT-POLICY",
			statements: []provider.PolicyStatement{
				{
					Sequence: 10,
					Conditions: []provider.PolicyCondition{
						provider.MatchPrefixSetCondition{
							PrefixSet: &v1alpha1.PrefixSet{
								Spec: v1alpha1.PrefixSetSpec{
									Entries: []v1alpha1.PrefixEntry{
										{
											Prefix: v1alpha1.IPPrefix{
												Prefix: netip.MustParsePrefix("192.168.0.0/16"),
											},
										},
									},
								},
							},
						},
					},
					Actions: provider.PolicyActions{
						RouteDisposition: v1alpha1.RejectRoute,
					},
				},
				{
					Sequence: 20,
					Conditions: []provider.PolicyCondition{
						provider.MatchPrefixSetCondition{
							PrefixSet: &v1alpha1.PrefixSet{
								Spec: v1alpha1.PrefixSetSpec{
									Entries: []v1alpha1.PrefixEntry{
										{
											Prefix: v1alpha1.IPPrefix{
												Prefix: netip.MustParsePrefix("10.0.0.0/8"),
											},
										},
									},
								},
							},
						},
					},
					Actions: provider.PolicyActions{
						RouteDisposition: v1alpha1.AcceptRoute,
					},
				},
			},
			goldenFile: "multi_statement_policy.txt",
			wantErr:    false,
		},
		{
			name:       "policy with multiple BGP actions",
			policyName: "BGP-MULTI-ACTION",
			statements: []provider.PolicyStatement{
				{
					Sequence: 10,
					Conditions: []provider.PolicyCondition{
						provider.MatchPrefixSetCondition{
							PrefixSet: &v1alpha1.PrefixSet{
								Spec: v1alpha1.PrefixSetSpec{
									Entries: []v1alpha1.PrefixEntry{
										{
											Prefix: v1alpha1.IPPrefix{
												Prefix: netip.MustParsePrefix("10.0.0.0/8"),
											},
										},
									},
								},
							},
						},
					},
					Actions: provider.PolicyActions{
						RouteDisposition: v1alpha1.AcceptRoute,
						BgpActions: &provider.BgpActions{
							SetCommunity: &provider.SetCommunityAction{
								Communities: []string{"65000:100", "65000:200"},
							},
							SetExtCommunity: &provider.SetCommunityAction{
								Communities: []string{"65000:100"},
							},
						},
					},
				},
			},
			goldenFile: "bgp_multi_action_policy.txt",
			wantErr:    false,
		},
		{
			name:       "policy with all BGP actions combined",
			policyName: "BGP-ALL-ACTIONS",
			statements: []provider.PolicyStatement{
				{
					Sequence: 10,
					Conditions: []provider.PolicyCondition{
						provider.MatchPrefixSetCondition{
							PrefixSet: &v1alpha1.PrefixSet{
								Spec: v1alpha1.PrefixSetSpec{
									Entries: []v1alpha1.PrefixEntry{
										{
											Prefix: v1alpha1.IPPrefix{
												Prefix: netip.MustParsePrefix("172.16.0.0/12"),
											},
										},
									},
								},
							},
						},
					},
					Actions: provider.PolicyActions{
						RouteDisposition: v1alpha1.AcceptRoute,
						BgpActions: &provider.BgpActions{
							SetCommunity: &provider.SetCommunityAction{
								Communities: []string{"65000:100", "65000:200", "65000:300"},
							},
							SetExtCommunity: &provider.SetCommunityAction{
								Communities: []string{"rt:65000:100", "rt:65000:200"},
							},
							SetASPath: &v1alpha1.SetASPathAction{
								Prepend: &v1alpha1.SetASPathPrepend{
									ASNumber: new(intstr.FromInt32(65200)),
								},
							},
						},
					},
				},
			},
			goldenFile: "bgp_all_actions_policy.txt",
			wantErr:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			policy, err := NewPolicyString(tt.policyName, tt.statements)

			if tt.wantErr {
				require.Error(t, err)
				return
			}

			require.NoError(t, err, "NewPolicy failed")

			expected := readGoldenFile(t, tt.goldenFile)
			got := policy.String()

			assert.Equal(t, expected, got, "policy configuration mismatch")
		})
	}
}

// TestNewActionsCommunitySetRef covers set-community actions referencing a CommunitySet. A unit test is used
// because IOS XR has no gNMI txtar coverage and the rejection of regular-expression members is an error path.
func TestNewActionsCommunitySetRef(t *testing.T) {
	communitySet := func(typ v1alpha1.CommunitySetType, members ...v1alpha1.CommunityMember) *v1alpha1.CommunitySet {
		return &v1alpha1.CommunitySet{
			Name: "tag",
			Spec: v1alpha1.CommunitySetSpec{Name: "TAG", Type: typ, Members: members},
		}
	}

	tests := []struct {
		name    string
		actions provider.BgpActions
		want    string
		wantErr bool
	}{
		{
			name: "standard members ordered by sequence",
			actions: provider.BgpActions{
				SetCommunity: &provider.SetCommunityAction{CommunitySet: communitySet(v1alpha1.CommunitySetTypeStandard,
					v1alpha1.CommunityMember{Sequence: 20, Regex: "65001:200"},
					v1alpha1.CommunityMember{Sequence: 10, Regex: "65001:100"})},
			},
			want: "set community (65001:100, 65001:200)\n",
		},
		{
			name: "extended members",
			actions: provider.BgpActions{
				SetExtCommunity: &provider.SetCommunityAction{CommunitySet: communitySet(v1alpha1.CommunitySetTypeExtended,
					v1alpha1.CommunityMember{Sequence: 10, Regex: "65001:300"})},
			},
			want: "set extcommunity rt (65001:300)\n",
		},
		{
			name: "regular expression member is rejected",
			actions: provider.BgpActions{
				SetCommunity: &provider.SetCommunityAction{CommunitySet: communitySet(v1alpha1.CommunitySetTypeStandard,
					v1alpha1.CommunityMember{Sequence: 10, Regex: "65001:[0-9]+"})},
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := NewActions(provider.PolicyActions{BgpActions: &tt.actions})
			if tt.wantErr {
				se, ok := apistatus.FromError(err)
				require.True(t, ok, "got %v, want an apistatus error", err)
				assert.Equal(t, apistatus.CodeInvalidArgument, se.Code)
				return
			}

			require.NoError(t, err)
			require.Len(t, got.Actions, 1)
			assert.Equal(t, tt.want, got.Actions[0].String())
		})
	}
}
