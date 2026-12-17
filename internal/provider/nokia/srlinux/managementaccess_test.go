// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package srlinux

import (
	"context"
	"slices"
	"testing"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
)

// TestDeleteManagementAccessKeepsMgmtServer covers deleting a rejected spec, which the gNMI
// txtar tests cannot express: the built-in mgmt gRPC server must never be removed.
func TestDeleteManagementAccessKeepsMgmtServer(t *testing.T) {
	tests := []struct {
		serverName string
		want       []string
	}{
		{serverName: "", want: []string{"system/ssh-server[name=mgmt]/timeout", "system/grpc-server[name=gnmi]"}},
		{serverName: "custom", want: []string{"system/ssh-server[name=mgmt]/timeout", "system/grpc-server[name=custom]"}},
		{serverName: ManagementServerName, want: []string{"system/ssh-server[name=mgmt]/timeout"}},
	}
	for _, tt := range tests {
		t.Run(tt.serverName, func(t *testing.T) {
			var got []string
			p := &Provider{client: &gnmiext.ClientMock{
				DeleteFunc: func(_ context.Context, elems ...gnmiext.DataElement) error {
					for _, e := range elems {
						got = append(got, e.XPath())
					}
					return nil
				},
			}}
			ma := &v1alpha1.ManagementAccess{}
			ma.Spec.GRPC.ServerName = tt.serverName

			if err := p.DeleteManagementAccess(t.Context(), &provider.DeleteManagementAccessRequest{ManagementAccess: ma}); err != nil {
				t.Fatalf("DeleteManagementAccess() error = %v", err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("deleted %v, want %v", got, tt.want)
			}
		})
	}
}
