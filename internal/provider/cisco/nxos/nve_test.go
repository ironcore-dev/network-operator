// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package nxos

import (
	"context"
	"testing"

	nxv1alpha1 "github.com/ironcore-dev/network-operator/api/cisco/nx/v1alpha1"
	corev1alpha1 "github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/apistatus"
	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
)

func init() {
	nve := &NVE{
		AdminSt:          AdminStEnabled,
		HostReach:        HostReachBGP,
		AdvertiseVmac:    true,
		SourceInterface:  "lo0",
		AnycastInterface: NewOption("lo1"),
		SuppressARP:      true,
		McastGroupL2:     NewOption("237.0.0.1"),
		McastGroupL3:     NewOption(""),
		HoldDownTime:     300,
	}
	Register("nve", nve)

	vni := &VNI{
		Vni:              100010,
		McastGroup:       NewOption("239.1.1.100"),
		SuppressARP:      suppressARPOff,
		MultisiteIngRepl: MultisiteIngReplDisable,
	}
	Register("vni", vni)

	vniMultisite := &VNI{
		Vni:              100010,
		MultisiteIngRepl: MultisiteIngReplEnable,
	}
	Register("vni_multisite_ingress_replication", vniMultisite)

	vniMultisiteOptimized := &VNI{
		Vni:              100010,
		MultisiteIngRepl: MultisiteIngReplEnableOptimized,
	}
	Register("vni_multisite_ingress_replication_optimized", vniMultisiteOptimized)

	vniIngRepl := &VNI{
		Vni:              100010,
		MultisiteIngRepl: MultisiteIngReplDisable,
		IngReplItems:     &VNIIngRepl{Proto: IngReplProtoBGP},
	}
	Register("vni_ingress_replication_bgp", vniIngRepl)

	infraVLANs := &NVEInfraVLANs{}
	infraVLANs.InfraVLANList.Set(&NVEInfraVLAN{ID: 4052})
	infraVLANs.InfraVLANList.Set(&NVEInfraVLAN{ID: 4092})
	Register("infra_vlans", infraVLANs)

	ffw := &FabricFwd{
		AdminSt: "enabled",
		Address: "00:00:11:11:22:22",
	}
	Register("fabric_forward", ffw)
}

// TestEnsureEVPNInstanceIngressReplication verifies that ingress replication is
// rejected together with a multicast group address and configured otherwise.
func TestEnsureEVPNInstanceIngressReplication(t *testing.T) {
	cfg, err := provider.NewProviderConfig(&nxv1alpha1.EVPNInstanceConfig{
		Spec: nxv1alpha1.EVPNInstanceConfigSpec{IngressReplication: nxv1alpha1.IngressReplicationBGP},
	})
	if err != nil {
		t.Fatalf("NewProviderConfig() error = %v", err)
	}

	tests := []struct {
		name       string
		mcastGroup string
		wantErr    bool
	}{
		{name: "with multicast group", mcastGroup: "239.1.1.100", wantErr: true},
		{name: "without multicast group"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var vni *VNI
			var called bool
			client := &gnmiext.ClientMock{
				GetConfigFunc: func(_ context.Context, _ ...gnmiext.DataElement) error { return gnmiext.ErrNil },
				DoFunc: func(_ context.Context, builder *gnmiext.SetBuilder) error {
					called = true
					builder.Split(func(el gnmiext.DataElement) bool {
						if v, ok := el.(*VNI); ok {
							vni = v
						}
						return false
					})
					return nil
				},
			}
			p := &Provider{client: client}
			req := &provider.EVPNInstanceRequest{
				EVPNInstance: &corev1alpha1.EVPNInstance{
					Spec: corev1alpha1.EVPNInstanceSpec{
						VNI:                   100010,
						Type:                  corev1alpha1.EVPNInstanceTypeRouted,
						MulticastGroupAddress: tt.mcastGroup,
					},
				},
				ProviderConfig: cfg,
			}

			err := p.EnsureEVPNInstance(t.Context(), req)
			if tt.wantErr {
				se, ok := apistatus.FromError(err)
				if !ok || se.Code != apistatus.CodeFailedPrecondition {
					t.Errorf("EnsureEVPNInstance() error = %v, want FailedPrecondition StatusError", err)
				}
				if called {
					t.Error("EnsureEVPNInstance() sent a gNMI Set, want none")
				}
				return
			}
			if err != nil {
				t.Fatalf("EnsureEVPNInstance() error = %v", err)
			}
			if vni == nil || vni.IngReplItems == nil || vni.IngReplItems.Proto != IngReplProtoBGP {
				t.Errorf("EnsureEVPNInstance() VNI = %+v, want IngRepl-items proto %q", vni, IngReplProtoBGP)
			}
		})
	}
}
