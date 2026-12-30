// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// namespace where the project is deployed in
const namespace = "network-operator-system"

// serviceAccountName created for the project
const serviceAccountName = "network-operator-controller-manager"

// metricsServiceName is the name of the metrics service of the project
const metricsServiceName = "network-operator-controller-manager-metrics-service"

// metricsRoleBindingName is the name of the RBAC that will be created to allow get the metrics data
const metricsRoleBindingName = "network-operator-metrics-binding"

var _ = Describe("Manager", Ordered, func() {
	var controllerPodName string

	// Before running the tests, set up the environment by creating the namespace,
	// enforce the restricted security policy to the namespace, installing CRDs,
	// and deploying the controller.
	BeforeAll(func(ctx SpecContext) {
		By("creating manager namespace")
		cmd := exec.CommandContext(ctx, "kubectl", "create", "ns", namespace, "--dry-run=client", "-o", "yaml")
		out, err := Run(cmd)
		Expect(err).NotTo(HaveOccurred())
		cmd = exec.CommandContext(ctx, "kubectl", "apply", "-f", "-")
		cmd.Stdin = strings.NewReader(out)
		_, err = Run(cmd)
		Expect(err).NotTo(HaveOccurred(), "Failed to create namespace")

		By("labeling the namespace to enforce the restricted security policy")
		cmd = exec.CommandContext(ctx, "kubectl", "label", "--overwrite", "ns", namespace, "pod-security.kubernetes.io/enforce=restricted")
		_, err = Run(cmd)
		Expect(err).NotTo(HaveOccurred(), "Failed to label namespace with restricted policy")

		By("installing CRDs")
		cmd = exec.CommandContext(ctx, "make", "install")
		_, err = Run(cmd)
		Expect(err).NotTo(HaveOccurred(), "Failed to install CRDs")

		By("deploying the controller-manager")
		// Retry deploy because cert-manager webhook may not be ready immediately
		// after its deployment is Available (TLS certificate propagation delay).
		Eventually(func() error {
			cmd = exec.CommandContext(ctx, "make", "deploy")
			_, err = Run(cmd)
			return err
		}).WithTimeout(2*time.Minute).WithPolling(10*time.Second).Should(Succeed(), "Failed to deploy the controller-manager")
	})

	// After all tests have been executed, clean up by undeploying the controller, uninstalling CRDs,
	// and deleting the namespace.
	AfterAll(func(ctx SpecContext) {
		By("cleaning up the ClusterRoleBinding of the service account to allow access to metrics")
		cmd := exec.CommandContext(ctx, "kubectl", "delete", "clusterrolebinding", metricsRoleBindingName, "--ignore-not-found")
		_, err := Run(cmd)
		Expect(err).NotTo(HaveOccurred(), "Failed to delete ClusterRoleBinding")

		By("cleaning up the curl pod for metrics")
		cmd = exec.CommandContext(ctx, "kubectl", "delete", "pod", "curl-metrics", "-n", namespace, "--ignore-not-found")
		_, err = Run(cmd)
		Expect(err).NotTo(HaveOccurred(), "Failed to delete curl-metrics pod")

		By("undeploying the controller-manager")
		cmd = exec.CommandContext(ctx, "make", "undeploy")
		_, err = Run(cmd)
		Expect(err).NotTo(HaveOccurred(), "Failed to undeploy the controller-manager")

		By("uninstalling CRDs")
		cmd = exec.CommandContext(ctx, "make", "uninstall", "ignore-not-found=true")
		_, err = Run(cmd)
		Expect(err).NotTo(HaveOccurred(), "Failed to uninstall CRDs")

		By("removing manager namespace")
		cmd = exec.CommandContext(ctx, "kubectl", "delete", "ns", namespace, "--ignore-not-found")
		_, err = Run(cmd)
		Expect(err).NotTo(HaveOccurred(), "Failed to delete namespace")
	})

	// After each test, check for failures and collect logs, events,
	// and pod descriptions for debugging.
	AfterEach(func(ctx SpecContext) {
		if specReport := CurrentSpecReport(); specReport.Failed() {
			By("Fetching controller manager pod logs")
			cmd := exec.CommandContext(ctx, "kubectl", "logs", controllerPodName, "-n", namespace)
			controllerLogs, err := Run(cmd)
			if err == nil {
				_, _ = fmt.Fprintf(GinkgoWriter, "Controller logs:\n %s", controllerLogs)
			} else {
				_, _ = fmt.Fprintf(GinkgoWriter, "Failed to get Controller logs: %s", err)
			}

			By("Fetching Kubernetes events")
			cmd = exec.CommandContext(ctx, "kubectl", "get", "events", "-n", namespace, "--sort-by=.lastTimestamp")
			eventsOutput, err := Run(cmd)
			if err == nil {
				_, _ = fmt.Fprintf(GinkgoWriter, "Kubernetes events:\n%s", eventsOutput)
			} else {
				_, _ = fmt.Fprintf(GinkgoWriter, "Failed to get Kubernetes events: %s", err)
			}

			By("Fetching curl-metrics logs")
			cmd = exec.CommandContext(ctx, "kubectl", "logs", "curl-metrics", "-n", namespace)
			metricsOutput, err := Run(cmd)
			if err == nil {
				_, _ = fmt.Fprintf(GinkgoWriter, "Metrics logs:\n %s", metricsOutput)
			} else {
				_, _ = fmt.Fprintf(GinkgoWriter, "Failed to get curl-metrics logs: %s", err)
			}

			By("Fetching controller manager pod description")
			cmd = exec.CommandContext(ctx, "kubectl", "describe", "pod", controllerPodName, "-n", namespace)
			podDescription, err := Run(cmd)
			if err == nil {
				fmt.Println("Pod description:\n", podDescription)
			} else {
				fmt.Println("Failed to describe controller pod")
			}
		}
	})

	SetDefaultEventuallyTimeout(2 * time.Minute)
	SetDefaultEventuallyPollingInterval(time.Second)

	Context("Manager", func() {
		It("should run successfully", func(ctx SpecContext) {
			By("validating that the controller-manager pod is running as expected")
			verifyControllerUp := func(g Gomega) {
				// Get the name of the controller-manager pod
				cmd := exec.CommandContext(
					ctx, "kubectl", "get",
					"pods", "-l", "control-plane=controller-manager",
					"-o", "go-template={{ range .items }}"+
						"{{ if not .metadata.deletionTimestamp }}"+
						"{{ .metadata.name }}"+
						"{{ \"\\n\" }}{{ end }}{{ end }}",
					"-n", namespace,
				)

				podOutput, err := Run(cmd)
				g.Expect(err).NotTo(HaveOccurred(), "Failed to retrieve controller-manager pod information")
				podNames := GetNonEmptyLines(podOutput)
				g.Expect(podNames).To(HaveLen(1), "expected 1 controller pod running")
				controllerPodName = podNames[0]
				g.Expect(controllerPodName).To(ContainSubstring("controller-manager"))

				// Validate the pod's status
				cmd = exec.CommandContext(ctx, "kubectl", "get", "pods", controllerPodName, "-o", "jsonpath={.status.phase}", "-n", namespace)
				output, err := Run(cmd)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(output).To(Equal("Running"), "Incorrect controller-manager pod status")
			}
			Eventually(verifyControllerUp).Should(Succeed())
		})

		It("should ensure the metrics endpoint is serving metrics", func(ctx SpecContext) {
			By("creating a ClusterRoleBinding for the service account to allow access to metrics")
			// #nosec G204
			cmd := exec.CommandContext(ctx, "kubectl", "create", "clusterrolebinding", metricsRoleBindingName, "--clusterrole=network-operator-metrics-reader", fmt.Sprintf("--serviceaccount=%s:%s", namespace, serviceAccountName))
			_, err := Run(cmd)
			Expect(err).NotTo(HaveOccurred(), "Failed to create ClusterRoleBinding")

			By("validating that the metrics service is available")
			cmd = exec.CommandContext(ctx, "kubectl", "get", "service", metricsServiceName, "-n", namespace)
			_, err = Run(cmd)
			Expect(err).NotTo(HaveOccurred(), "Metrics service should exist")

			By("validating that the ServiceMonitor for Prometheus is applied in the namespace")
			cmd = exec.CommandContext(ctx, "kubectl", "get", "ServiceMonitor", "-n", namespace)
			_, err = Run(cmd)
			Expect(err).NotTo(HaveOccurred(), "ServiceMonitor should exist")

			By("getting the service account token")
			token, err := serviceAccountToken(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(token).NotTo(BeEmpty())

			By("waiting for the metrics endpoint to be ready")
			verifyMetricsEndpointReady := func(g Gomega) {
				kcmd := exec.CommandContext(ctx, "kubectl", "get", "endpoints", metricsServiceName, "-n", namespace)
				output, kErr := Run(kcmd)
				g.Expect(kErr).NotTo(HaveOccurred())
				g.Expect(output).To(ContainSubstring("8443"), "Metrics endpoint is not ready")
			}
			Eventually(verifyMetricsEndpointReady).Should(Succeed())

			By("verifying that the controller manager is serving the metrics server")
			verifyMetricsServerStarted := func(g Gomega) {
				kcmd := exec.CommandContext(ctx, "kubectl", "logs", controllerPodName, "-n", namespace)
				output, kErr := Run(kcmd)
				g.Expect(kErr).NotTo(HaveOccurred())
				g.Expect(output).To(ContainSubstring("controller-runtime.metrics\tServing metrics server"), "Metrics server not yet started")
			}
			Eventually(verifyMetricsServerStarted).Should(Succeed())

			By("creating the curl-metrics pod to access the metrics endpoint")
			// #nosec G204
			cmd = exec.CommandContext(ctx, "kubectl", "run", "curl-metrics", "--restart=Never",
				"--namespace", namespace,
				"--image=curlimages/curl:latest",
				"--overrides",
				fmt.Sprintf(`{
					"spec": {
						"containers": [{
							"name": "curl",
							"image": "curlimages/curl:latest",
							"command": ["/bin/sh", "-c"],
							"args": ["curl -v -k -H 'Authorization: Bearer %s' https://%s.%s.svc.cluster.local:8443/metrics"],
							"securityContext": {
								"allowPrivilegeEscalation": false,
								"capabilities": {
									"drop": ["ALL"]
								},
								"runAsNonRoot": true,
								"runAsUser": 1000,
								"seccompProfile": {
									"type": "RuntimeDefault"
								}
							}
						}],
						"serviceAccount": "%s"
					}
				}`, token, metricsServiceName, namespace, serviceAccountName))
			_, err = Run(cmd)
			Expect(err).NotTo(HaveOccurred(), "Failed to create curl-metrics pod")

			By("waiting for the curl-metrics pod to complete.")
			verifyCurlUp := func(g Gomega) {
				cmd := exec.CommandContext(ctx, "kubectl", "get", "pods", "curl-metrics", "-o", "jsonpath={.status.phase}", "-n", namespace)
				output, err := Run(cmd)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(output).To(Equal("Succeeded"), "curl pod in wrong status")
			}
			Eventually(verifyCurlUp, 5*time.Minute).Should(Succeed())

			By("getting the metrics by checking curl-metrics logs")
			metricsOutput := getMetricsOutput(ctx)
			Expect(metricsOutput).To(ContainSubstring("controller_runtime_webhook_panics_total"))
		})

		It("should provisioned cert-manager", func(ctx SpecContext) {
			By("validating that cert-manager has the certificate Secret")
			verifyCertManager := func(g Gomega) {
				cmd := exec.CommandContext(ctx, "kubectl", "get", "secrets", "webhook-server-cert", "-n", namespace)
				_, err := Run(cmd)
				g.Expect(err).NotTo(HaveOccurred())
			}
			Eventually(verifyCertManager).Should(Succeed())
		})

		It("should have CA injection for validating webhooks", func(ctx SpecContext) {
			By("checking CA injection for validating webhooks")
			verifyCAInjection := func(g Gomega) {
				cmd := exec.CommandContext(ctx, "kubectl", "get",
					"validatingwebhookconfigurations.admissionregistration.k8s.io",
					"network-operator-validating-webhook-configuration",
					"-o", "go-template={{ range .webhooks }}{{ .clientConfig.caBundle }}{{ end }}")
				vwhOutput, err := Run(cmd)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(len(vwhOutput)).To(BeNumerically(">", 10))
			}
			Eventually(verifyCAInjection).Should(Succeed())
		})

		// +kubebuilder:scaffold:e2e-webhooks-checks

		It("should hold Interconnect site-ID Claim across foreground deletion until brick finalizers clear", func(ctx SpecContext) {
			const gcNS = "e2e-interconnect-gc"

			By("creating a dedicated namespace for the Interconnect GC test")
			cmd := exec.CommandContext(ctx, "kubectl", "create", "ns", gcNS, "--dry-run=client", "-o", "yaml")
			nsYAML, err := Run(cmd)
			Expect(err).NotTo(HaveOccurred())
			cmd = exec.CommandContext(ctx, "kubectl", "apply", "-f", "-")
			cmd.Stdin = strings.NewReader(nsYAML)
			_, err = Run(cmd)
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func(ctx SpecContext) {
				delCmd := exec.CommandContext(ctx, "kubectl", "delete", "ns", gcNS, "--ignore-not-found", "--wait=false")
				_, delErr := Run(delCmd)
				Expect(delErr).NotTo(HaveOccurred())
			})

			By("applying paused NX-OS Devices, Pools, Fabric, Interfaces, and Interconnect gc-ic-1")
			const siteManifest = `
apiVersion: pool.wireapi.dev/v1alpha1
kind: IPAddressPool
metadata:
  name: gc-lo-pool
spec:
  prefixes:
    - 10.10.0.0/24
---
apiVersion: pool.wireapi.dev/v1alpha1
kind: IPAddressPool
metadata:
  name: gc-vip-pool
spec:
  prefixes:
    - 10.9.0.0/24
---
apiVersion: pool.wireapi.dev/v1alpha1
kind: IndexPool
metadata:
  name: gc-vni-pool
spec:
  ranges:
    - 10000..10100
---
apiVersion: pool.wireapi.dev/v1alpha1
kind: IndexPool
metadata:
  name: gc-site-pool
spec:
  ranges:
    - 1..100
---
apiVersion: wireapi.dev/v1alpha1
kind: Device
metadata:
  name: gc-bgw1
  labels:
    site: gc-az1
    role: bgw
spec:
  paused: true
  provider: nx.cisco.wireapi.dev
  endpoint:
    address: 192.0.2.10:9339
---
apiVersion: wireapi.dev/v1alpha1
kind: Device
metadata:
  name: gc-bgw2
  labels:
    site: gc-az1
    role: bgw
spec:
  paused: true
  provider: nx.cisco.wireapi.dev
  endpoint:
    address: 192.0.2.11:9339
---
apiVersion: wireapi.dev/v1alpha1
kind: Interface
metadata:
  name: gc-bgw1-fab
  labels:
    role: gc-uplink
spec:
  deviceRef: { name: gc-bgw1 }
  name: Ethernet1/1
  type: Physical
  adminState: Up
---
apiVersion: wireapi.dev/v1alpha1
kind: Interface
metadata:
  name: gc-bgw2-fab
  labels:
    role: gc-uplink
spec:
  deviceRef: { name: gc-bgw2 }
  name: Ethernet1/1
  type: Physical
  adminState: Up
---
apiVersion: wireapi.dev/v1alpha1
kind: Interface
metadata:
  name: gc-bgw1-dci1
spec:
  deviceRef: { name: gc-bgw1 }
  name: Ethernet1/2
  type: Physical
  adminState: Up
---
apiVersion: wireapi.dev/v1alpha1
kind: Interface
metadata:
  name: gc-bgw2-dci1
spec:
  deviceRef: { name: gc-bgw2 }
  name: Ethernet1/2
  type: Physical
  adminState: Up
---
apiVersion: wireapi.dev/v1alpha1
kind: Interface
metadata:
  name: gc-bgw1-dci2
spec:
  deviceRef: { name: gc-bgw1 }
  name: Ethernet1/3
  type: Physical
  adminState: Up
---
apiVersion: wireapi.dev/v1alpha1
kind: Interface
metadata:
  name: gc-bgw2-dci2
spec:
  deviceRef: { name: gc-bgw2 }
  name: Ethernet1/3
  type: Physical
  adminState: Up
---
apiVersion: evpn.wireapi.dev/v1alpha1
kind: Fabric
metadata:
  name: gc-fabric
spec:
  deviceSelector:
    matchLabels: { site: gc-az1 }
  loopbacks:
    ipAddressPoolRef: { name: gc-lo-pool }
  underlay:
    protocol: OSPF
    interfaceSelector:
      matchLabels: { role: gc-uplink }
    loopbackSelector:
      matchExpressions:
        - key: evpn.wireapi.dev/interconnect
          operator: Exists
    addressing:
      unnumbered: true
  overlay:
    protocol: IBGP
    ibgp:
      asNumber: 65001
      routeReflectors:
        - name: rr
          deviceSelector:
            matchLabels: { role: spine }
          clientDeviceSelector:
            matchLabels: { role: bgw }
    routeTargetAllocation:
      strategy: FixedGlobalAdministrator
      fixedGlobalAdministrator: 65000
  bum:
    type: Multicast
    defaultMulticastGroup: 224.0.0.0/4
    pim:
      anycastRendezvousPoints:
        - name: rp
          multicastGroups: [224.0.0.0/4]
          deviceSelector:
            matchLabels: { role: spine }
          clientDeviceSelector:
            matchLabels: { role: bgw }
  vtep:
    deviceSelector:
      matchLabels: { site: gc-az1 }
  vniPool:
    apiVersion: pool.wireapi.dev/v1alpha1
    kind: IndexPool
    name: gc-vni-pool
---
apiVersion: evpn.wireapi.dev/v1alpha1
kind: Interconnect
metadata:
  name: gc-ic-1
spec:
  interfaceRefs:
    - name: gc-bgw1-dci1
      address: 192.0.2.0/31
    - name: gc-bgw2-dci1
      address: 192.0.2.2/31
  dci:
    underlay: { protocol: OSPF }
    overlay:
      protocol: BGP
      interconnectSelector:
        matchLabels: { evpn.wireapi.dev/interconnect-group: gc-test }
  siteIDPoolRef: { name: gc-site-pool }
  anycastAddressPoolRef: { name: gc-vip-pool }
`
			cmd = exec.CommandContext(ctx, "kubectl", "apply", "-n", gcNS, "-f", "-")
			cmd.Stdin = strings.NewReader(siteManifest)
			_, err = Run(cmd)
			Expect(err).NotTo(HaveOccurred(), "Failed to apply Interconnect GC manifests")

			By("waiting for site-ID Claim, VIP Claim, and BorderGateways to be created")
			var heldBGW string
			Eventually(func(g Gomega) {
				out, kErr := Run(exec.CommandContext(ctx, "kubectl", "get", "claim", "gc-fabric-site-id", "-n", gcNS, "-o", "jsonpath={.status.value}"))
				g.Expect(kErr).NotTo(HaveOccurred())
				g.Expect(out).NotTo(BeEmpty())

				out, kErr = Run(exec.CommandContext(ctx, "kubectl", "get", "bordergateways.nx.cisco.wireapi.dev", "-n", gcNS, "-l", "evpn.wireapi.dev/interconnect=gc-ic-1", "-o", "jsonpath={.items[*].metadata.name}"))
				g.Expect(kErr).NotTo(HaveOccurred())
				names := strings.Fields(out)
				g.Expect(names).To(HaveLen(2))
				heldBGW = names[0]
			}).Should(Succeed())

			By("adding a holding finalizer to one BorderGateway to simulate active device cleanup")
			// #nosec G204
			_, err = Run(exec.CommandContext(ctx, "kubectl", "patch", "bordergateways.nx.cisco.wireapi.dev", heldBGW, "-n", gcNS,
				"--type=merge", "-p", `{"metadata":{"finalizers":["test.wireapi.dev/hold-gc"]}}`))
			Expect(err).NotTo(HaveOccurred())

			By("deleting gc-ic-1 with foreground cascading deletion")
			_, err = Run(exec.CommandContext(ctx, "kubectl", "delete", "interconnect", "gc-ic-1", "-n", gcNS, "--cascade=foreground", "--wait=false"))
			Expect(err).NotTo(HaveOccurred())

			By("verifying real Kubernetes GC does not delete the label-held site-ID or VIP Claims while the BorderGateway finalizer is held")
			Consistently(func(g Gomega) {
				holder, kErr := Run(exec.CommandContext(ctx, "kubectl", "get", "claim", "gc-fabric-site-id", "-n", gcNS,
					"-o", `jsonpath={.metadata.labels.evpn\.wireapi\.dev/interconnect}|{.metadata.deletionTimestamp}`))
				g.Expect(kErr).NotTo(HaveOccurred())
				g.Expect(holder).To(Equal("gc-ic-1|"))

				vipDel, kErr := Run(exec.CommandContext(ctx, "kubectl", "get", "claim", "gc-ic-1-anycast-vip", "-n", gcNS,
					"-o", "jsonpath={.metadata.deletionTimestamp}"))
				g.Expect(kErr).NotTo(HaveOccurred())
				g.Expect(vipDel).To(BeEmpty())
			}, 5*time.Second, time.Second).Should(Succeed())

			By("creating a competing Interconnect gc-ic-2 for the same Fabric and verifying it is blocked by ResourceConflict")
			const competingManifest = `
apiVersion: evpn.wireapi.dev/v1alpha1
kind: Interconnect
metadata:
  name: gc-ic-2
spec:
  interfaceRefs:
    - name: gc-bgw1-dci2
      address: 192.0.2.4/31
    - name: gc-bgw2-dci2
      address: 192.0.2.6/31
  dci:
    underlay: { protocol: OSPF }
    overlay:
      protocol: BGP
      interconnectSelector:
        matchLabels: { evpn.wireapi.dev/interconnect-group: gc-test }
  siteIDPoolRef: { name: gc-site-pool }
  anycastAddressPoolRef: { name: gc-vip-pool }
`
			cmd = exec.CommandContext(ctx, "kubectl", "apply", "-n", gcNS, "-f", "-")
			cmd.Stdin = strings.NewReader(competingManifest)
			_, err = Run(cmd)
			Expect(err).NotTo(HaveOccurred())

			Eventually(func(g Gomega) {
				reason, kErr := Run(exec.CommandContext(ctx, "kubectl", "get", "interconnect", "gc-ic-2", "-n", gcNS,
					"-o", `jsonpath={.status.conditions[?(@.type=="UnderlayConverged")].reason}`))
				g.Expect(kErr).NotTo(HaveOccurred())
				g.Expect(reason).To(Equal("ResourceConflict"))
			}).Should(Succeed())

			bgws2, err := Run(exec.CommandContext(ctx, "kubectl", "get", "bordergateways.nx.cisco.wireapi.dev", "-n", gcNS, "-l", "evpn.wireapi.dev/interconnect=gc-ic-2", "-o", "jsonpath={.items[*].metadata.name}"))
			Expect(err).NotTo(HaveOccurred())
			Expect(strings.TrimSpace(bgws2)).To(BeEmpty())

			By("deleting gc-ic-2 and releasing the held BorderGateway finalizer")
			_, err = Run(exec.CommandContext(ctx, "kubectl", "delete", "interconnect", "gc-ic-2", "-n", gcNS, "--ignore-not-found"))
			Expect(err).NotTo(HaveOccurred())
			// #nosec G204
			_, err = Run(exec.CommandContext(ctx, "kubectl", "patch", "bordergateways.nx.cisco.wireapi.dev", heldBGW, "-n", gcNS,
				"--type=merge", "-p", `{"metadata":{"finalizers":[]}}`))
			Expect(err).NotTo(HaveOccurred())

			By("verifying gc-ic-1 and both label-held Claims finish deleting cleanly")
			Eventually(func(g Gomega) {
				_, icErr := Run(exec.CommandContext(ctx, "kubectl", "get", "interconnect", "gc-ic-1", "-n", gcNS))
				g.Expect(icErr).To(HaveOccurred())
				_, siteErr := Run(exec.CommandContext(ctx, "kubectl", "get", "claim", "gc-fabric-site-id", "-n", gcNS))
				g.Expect(siteErr).To(HaveOccurred())
				_, vipErr := Run(exec.CommandContext(ctx, "kubectl", "get", "claim", "gc-ic-1-anycast-vip", "-n", gcNS))
				g.Expect(vipErr).To(HaveOccurred())
			}).Should(Succeed())
		})

		// TODO: Customize the e2e test suite with scenarios specific to your project.
		// Consider applying sample/CR(s) and check their status and/or verifying
		// the reconciliation by using the metrics, i.e.:
		// metricsOutput := getMetricsOutput()
		// Expect(metricsOutput).To(ContainSubstring(
		//    fmt.Sprintf(`controller_runtime_reconcile_total{controller="%s",result="success"} 1`,
		//    strings.ToLower(<Kind>),
		// ))
	})
})

// serviceAccountToken returns a token for the specified service account in the given namespace.
// It uses the Kubernetes TokenRequest API to generate a token by directly sending a request
// and parsing the resulting token from the API response.
func serviceAccountToken(ctx context.Context) (string, error) {
	// #nosec G101
	const tokenRequestRawString = `{
		"apiVersion": "authentication.k8s.io/v1",
		"kind": "TokenRequest"
	}`

	// Temporary file to store the token request
	secretName := serviceAccountName + "-token-request"
	tokenRequestFile := filepath.Join(os.TempDir(), secretName)
	if err := os.WriteFile(tokenRequestFile, []byte(tokenRequestRawString), os.FileMode(0o644)); err != nil {
		return "", err
	}

	var out string
	verifyTokenCreation := func(g Gomega) {
		// Execute kubectl command to create the token
		// #nosec G204
		cmd := exec.CommandContext(ctx, "kubectl", "create", "--raw", fmt.Sprintf("/api/v1/namespaces/%s/serviceaccounts/%s/token", namespace, serviceAccountName), "-f", tokenRequestFile)
		output, err := cmd.CombinedOutput()
		g.Expect(err).NotTo(HaveOccurred())

		// Parse the JSON output to extract the token
		var token tokenRequest
		err = json.Unmarshal(output, &token)
		g.Expect(err).NotTo(HaveOccurred())

		out = token.Status.Token
	}
	Eventually(verifyTokenCreation).Should(Succeed())

	return out, nil
}

// getMetricsOutput retrieves and returns the logs from the curl pod used to access the metrics endpoint.
func getMetricsOutput(ctx context.Context) string {
	By("getting the curl-metrics logs")
	cmd := exec.CommandContext(ctx, "kubectl", "logs", "curl-metrics", "-n", namespace)
	metricsOutput, err := Run(cmd)
	Expect(err).NotTo(HaveOccurred(), "Failed to retrieve logs from curl pod")
	Expect(metricsOutput).To(ContainSubstring("< HTTP/1.1 200 OK"))
	return metricsOutput
}

// tokenRequest is a simplified representation of the Kubernetes TokenRequest API response,
// containing only the token field that we need to extract.
type tokenRequest struct {
	Status struct {
		Token string `json:"token"`
	} `json:"status"`
}
