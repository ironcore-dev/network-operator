// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package srlinux

import (
	"context"
	"testing"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/apistatus"
	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
)

// vlanClient returns a client whose network instance has the given type (empty for the
// default type) and fails on any write.
func vlanClient(t *testing.T, typ NetworkInstanceType) *gnmiext.ClientMock {
	t.Helper()
	return &gnmiext.ClientMock{
		GetConfigFunc: func(_ context.Context, els ...gnmiext.DataElement) error {
			for _, el := range els {
				if ni, ok := el.(*networkInstanceConfig); ok {
					ni.Type = typ
				}
			}
			return nil
		},
		DoFunc: func(context.Context, *gnmiext.SetBuilder) error {
			t.Error("unexpected Set")
			return nil
		},
		DeleteFunc: func(context.Context, ...gnmiext.DataElement) error {
			t.Error("unexpected Delete")
			return nil
		},
	}
}

// The txtar harness requires every resource to become ready, so the rejected cases
// are covered here.
func TestEnsureVLANRejected(t *testing.T) {
	tests := []struct {
		name string
		id   int16
		typ  NetworkInstanceType
	}{
		{name: "VLAN ID out of range", id: 4095, typ: NetworkInstanceTypeMACVRF},
		{name: "network instance of another type", id: 10, typ: "srl_nokia-network-instance:ip-vrf"},
		{name: "network instance of the default type", id: 10},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &Provider{client: vlanClient(t, tt.typ)}
			vlan := &v1alpha1.VLAN{Spec: v1alpha1.VLANSpec{ID: tt.id}}
			err := p.EnsureVLAN(t.Context(), &provider.VLANRequest{VLAN: vlan})
			se, ok := apistatus.FromError(err)
			if !ok || se.Code != apistatus.CodeFailedPrecondition {
				t.Errorf("got error %v, want code %v", err, apistatus.CodeFailedPrecondition)
			}
		})
	}
}

func TestDeleteVLANKeepsOtherNetworkInstance(t *testing.T) {
	tests := []struct {
		name string
		typ  NetworkInstanceType
	}{
		{name: "ip-vrf", typ: "srl_nokia-network-instance:ip-vrf"},
		{name: "default type"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &Provider{client: vlanClient(t, tt.typ)}
			vlan := &v1alpha1.VLAN{Spec: v1alpha1.VLANSpec{ID: 10}}
			if err := p.DeleteVLAN(t.Context(), &provider.DeleteVLANRequest{VLAN: vlan}); err != nil {
				t.Errorf("got error %v, want nil", err)
			}
		})
	}
}

func TestGetVLANStatus(t *testing.T) {
	tests := []struct {
		name   string
		typ    NetworkInstanceType
		absent bool
		want   bool
	}{
		{name: "mac-vrf up", typ: NetworkInstanceTypeMACVRF, want: true},
		{name: "network instance of another type up", typ: "srl_nokia-network-instance:ip-vrf"},
		{name: "network instance absent", absent: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock := vlanClient(t, tt.typ)
			if tt.absent {
				mock.GetConfigFunc = func(context.Context, ...gnmiext.DataElement) error { return gnmiext.ErrNil }
			}
			mock.GetStateFunc = func(_ context.Context, els ...gnmiext.DataElement) error {
				for _, el := range els {
					if s, ok := el.(*networkInstanceOperState); ok {
						s.OperState = operStateUp
					}
				}
				return nil
			}
			p := &Provider{client: mock}
			vlan := &v1alpha1.VLAN{Spec: v1alpha1.VLANSpec{ID: 10}}
			got, err := p.GetVLANStatus(t.Context(), &provider.VLANRequest{VLAN: vlan})
			if err != nil {
				t.Fatalf("got error %v, want nil", err)
			}
			if got.OperStatus != tt.want {
				t.Errorf("got OperStatus %v, want %v", got.OperStatus, tt.want)
			}
		})
	}
}
