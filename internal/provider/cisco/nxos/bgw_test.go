// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package nxos

import (
	"encoding/json"
	"reflect"
	"testing"

	nxv1alpha1 "github.com/ironcore-dev/network-operator/api/cisco/nx/v1alpha1"
)

func init() {
	Register("bgw", &MultisiteItems{SiteID: "1", AdminSt: AdminStEnabled, DelayRestoreSeconds: 180})

	sc := new(StormControlItems)
	sc.EvpnStormControlList.Set(&StormControlItem{Floatlevel: "0.1", Name: StormControlTypeBroadcast})
	Register("storm_ctrl", sc)
}

func TestStormControlLevelMatchesDevice(t *testing.T) {
	// Captured from NX-OS 10.6(4) (bgw-2a): the device reports the shortest decimal form
	// with ".0" for whole numbers, whether the level was set over gNMI or the CLI. It also
	// reports an Update with "60.000000" as "60.0", so the old fixed six-decimal format
	// differed from the device on every reconcile.
	for _, tc := range []struct{ level, device string }{
		{"60", "60.0"},
		{"70", "70.0"},
		{"95", "95.0"},
		{"12.5", "12.5"},
		{"0.1", "0.1"},
	} {
		t.Run(tc.level, func(t *testing.T) {
			want, err := buildStormControlItems([]nxv1alpha1.StormControl{{Traffic: nxv1alpha1.TrafficTypeBroadcast, Level: tc.level}})
			if err != nil {
				t.Fatal(err)
			}
			got := new(StormControlItems)
			if err := json.Unmarshal([]byte(`{"EvpnStormControl-list":[{"floatlevel":"`+tc.device+`","name":"bcast"}]}`), got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(want, got) {
				t.Errorf("desired storm control %+v differs from device %+v, every reconcile would send a Set", want.EvpnStormControlList, got.EvpnStormControlList)
			}
		})
	}
}
