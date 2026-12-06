// SPDX-FileCopyrightText: Contributors to the IronCore project
// SPDX-License-Identifier: Apache-2.0

package nxos

func init() {
	Register("grpc", &GRPC{Cert: NewOption("trustpoint"), CertClientRoot: "client_trustpoint", Port: 9339, UseVrf: DefaultVRFName})
	Register("gnmi", &GNMI{KeepAliveTimeout: 1200, MaxCalls: 4})
}
