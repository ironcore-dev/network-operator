// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package nxos

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"strings"
	"testing"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	corev1alpha1 "github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
	"github.com/ironcore-dev/network-operator/test/gnmi/server"
)

func init() {
	dom := &OSPFDom{
		Name:              DefaultVRFName,
		AdjChangeLogLevel: AdjChangeLogLevelBrief,
		AdminSt:           AdminStEnabled,
		BwRef:             40000,
		BwRefUnit:         BwRefUnitMbps,
		Dist:              110,
		RtrID:             "10.0.0.10",
	}
	for _, name := range []string{"eth1/1"} {
		intf := &OSPFInterface{
			ID:                   name,
			AdminSt:              AdminStEnabled,
			AdvertiseSecondaries: true,
			Area:                 "0.0.0.0",
			NwT:                  NtwTypeUnspecified,
			PassiveCtrl:          PassiveControlUnspecified,
			BFDCtrl:              OspfBfdCtrlUnspecified,
		}
		if strings.HasPrefix(name, "eth") {
			intf.NwT = NtwTypePointToPoint
		}
		dom.IfItems.IfList.Set(intf)
	}
	dom.MaxlsapItems.Action = MaxLSAActionReject
	dom.MaxlsapItems.MaxLsa = 12000
	dom.InterleakItems.InterLeakPList.Set(&InterLeakP{Proto: RtLeakProtoDirect, Asn: "none", Inst: "none", RtMap: "REDIST-ALL"})
	dom.DefrtleakItems.Always = "no"

	ospf := &OSPF{Name: "UNDERLAY", AdminSt: AdminStEnabled}
	ospf.DomItems.DomList.Set(dom)
	Register("ospf", ospf)
}

func TestEnsureOSPFRedistributeDirectRoutes(t *testing.T) {
	ctx := t.Context()
	fakeServer, err := server.NewTestServer(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fakeServer.Close)
	fakeServer.State().SetBuf([]byte("{}"))

	var setCount int
	conn, err := grpc.NewClient(fakeServer.GRPCAddr(),
		grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{InsecureSkipVerify: true})), // #nosec G402 -- in-process test server
		grpc.WithUnaryInterceptor(func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
			if _, ok := req.(*gpb.SetRequest); ok {
				setCount++
			}
			return invoker(ctx, method, req, reply, cc, opts...)
		}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	gnmi, err := gnmiext.New(ctx, conn)
	if err != nil {
		t.Fatal(err)
	}
	p := &Provider{client: gnmi}

	dciIntf := &corev1alpha1.Interface{Spec: corev1alpha1.InterfaceSpec{
		Name:       "Ethernet1/2",
		Type:       corev1alpha1.InterfaceTypePhysical,
		AdminState: corev1alpha1.AdminStateUp,
	}}
	if err := p.EnsureInterface(ctx, &provider.EnsureInterfaceRequest{Interface: dciIntf}); err != nil {
		t.Fatal(err)
	}

	ospf := &corev1alpha1.OSPF{Spec: corev1alpha1.OSPFSpec{
		AdminState: corev1alpha1.AdminStateUp,
		Instance:   "DCI",
		RouterID:   "10.1.0.1",
	}}
	rp := &corev1alpha1.RoutingPolicy{Spec: corev1alpha1.RoutingPolicySpec{Name: "dci-lo-direct"}}
	req := &provider.EnsureOSPFRequest{
		OSPF:                     ospf,
		Interfaces:               []provider.OSPFInterface{{Interface: dciIntf, Area: "0.0.0.0"}},
		RedistributeDirectRoutes: rp,
	}

	// Create with direct route redistribution.
	if err := p.EnsureOSPF(ctx, req); err != nil {
		t.Fatal(err)
	}
	instPath, err := gnmiext.StringToStructuredPath((&OSPF{Name: "DCI"}).XPath())
	if err != nil {
		t.Fatal(err)
	}
	got := new(OSPF)
	if err := json.Unmarshal(fakeServer.State().Get(instPath), got); err != nil {
		t.Fatal(err)
	}
	dom, ok := got.DomItems.DomList.Get(DefaultVRFName)
	if !ok {
		t.Fatal("default OSPF domain not found")
	}
	entry, ok := dom.InterleakItems.InterLeakPList.Get(InterLeakPKey{Proto: RtLeakProtoDirect, Asn: "none", Inst: "none"})
	if !ok || entry.RtMap != "dci-lo-direct" {
		t.Fatalf("interleak entry = %+v (ok=%v), want rtMap=dci-lo-direct", entry, ok)
	}

	// Idempotent on repeated reconcile.
	before := setCount
	if err := p.EnsureOSPF(ctx, req); err != nil {
		t.Fatal(err)
	}
	if setCount != before {
		t.Fatalf("repeated EnsureOSPF issued %d Set requests, want 0", setCount-before)
	}

	// Clearing RedistributeDirectRoutes removes the interleak entry.
	req.RedistributeDirectRoutes = nil
	if err := p.EnsureOSPF(ctx, req); err != nil {
		t.Fatal(err)
	}
	got = new(OSPF)
	if err := json.Unmarshal(fakeServer.State().Get(instPath), got); err != nil {
		t.Fatal(err)
	}
	dom, ok = got.DomItems.DomList.Get(DefaultVRFName)
	if !ok {
		t.Fatal("default OSPF domain not found after removal")
	}
	if dom.InterleakItems.InterLeakPList.Len() != 0 {
		t.Fatalf("expected empty interleak list after removal, got %+v", dom.InterleakItems.InterLeakPList)
	}
}
