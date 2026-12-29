// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/tls"
	"flag"
	"fmt"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	// Import all Kubernetes client auth plugins (e.g. Azure, GCP, OIDC, etc.)
	// to ensure that exec-entrypoint and run can make use of them.
	_ "k8s.io/client-go/plugin/pkg/client/auth"

	// Set runtime concurrency to match CPU limit imposed by Kubernetes
	_ "go.uber.org/automaxprocs"

	"go.uber.org/zap/zapcore"
	coordinationv1 "k8s.io/api/coordination/v1"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/certwatcher"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/metrics/filters"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	// Import all supported provider implementations.
	_ "github.com/ironcore-dev/network-operator/internal/provider/cisco/iosxr"
	_ "github.com/ironcore-dev/network-operator/internal/provider/cisco/nxos"
	_ "github.com/ironcore-dev/network-operator/internal/provider/nokia/srlinux"
	_ "github.com/ironcore-dev/network-operator/internal/provider/openconfig"

	nxv1alpha1 "github.com/ironcore-dev/network-operator/api/cisco/nx/v1alpha1"
	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	evpnv1alpha1 "github.com/ironcore-dev/network-operator/api/evpn/v1alpha1"
	overlayv1alpha1 "github.com/ironcore-dev/network-operator/api/overlay/v1alpha1"
	poolv1alpha1 "github.com/ironcore-dev/network-operator/api/pool/v1alpha1"
	nxcontroller "github.com/ironcore-dev/network-operator/internal/controller/cisco/nx"
	corecontroller "github.com/ironcore-dev/network-operator/internal/controller/core"
	evpncontroller "github.com/ironcore-dev/network-operator/internal/controller/evpn"
	overlaycontroller "github.com/ironcore-dev/network-operator/internal/controller/overlay"
	poolcontroller "github.com/ironcore-dev/network-operator/internal/controller/pool"
	"github.com/ironcore-dev/network-operator/internal/deviceutil"
	"github.com/ironcore-dev/network-operator/internal/provisioning"
	"github.com/ironcore-dev/network-operator/internal/resourcelock"
	tftpserver "github.com/ironcore-dev/network-operator/internal/tftp"
	webhooknxv1alpha1 "github.com/ironcore-dev/network-operator/internal/webhook/cisco/nx/v1alpha1"
	webhookv1alpha1 "github.com/ironcore-dev/network-operator/internal/webhook/core/v1alpha1"
	webhookoverlayv1alpha1 "github.com/ironcore-dev/network-operator/internal/webhook/overlay/v1alpha1"
	webhookpoolv1alpha1 "github.com/ironcore-dev/network-operator/internal/webhook/pool/v1alpha1"
	// +kubebuilder:scaffold:imports
)

var (
	scheme   = runtime.NewScheme()
	setupLog = ctrl.Log.WithName("setup")

	version   = "dev"
	gitCommit = "none"
	buildDate = "unknown"
)

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(v1alpha1.AddToScheme(scheme))
	utilruntime.Must(nxv1alpha1.AddToScheme(scheme))
	utilruntime.Must(poolv1alpha1.AddToScheme(scheme))
	utilruntime.Must(evpnv1alpha1.AddToScheme(scheme))
	utilruntime.Must(overlayv1alpha1.AddToScheme(scheme))
	// +kubebuilder:scaffold:scheme
}

func main() { //nolint:gocyclo
	if len(os.Args) > 1 && (os.Args[1] == "version" || os.Args[1] == "--version" || os.Args[1] == "-v") {
		log.SetFlags(0)
		log.Printf("Version:   %s", version)
		log.Printf("Git Commit: %s", gitCommit)
		log.Printf("Build Date: %s", buildDate)
		os.Exit(0)
	}

	var metricsAddr string
	var metricsCertPath, metricsCertName, metricsCertKey string
	var webhookCertPath, webhookCertName, webhookCertKey string
	var enableLeaderElection bool
	var probeAddr string
	var secureMetrics bool
	var enableHTTP2 bool
	var tlsOpts []func(*tls.Config)
	var watchNamespace string
	var watchFilterValue string
	var requeueInterval time.Duration
	var heartbeatInterval time.Duration
	var tftpPort int
	var tftpValidateSource bool
	var maxConcurrentReconciles int
	var leaderElectionNamespace string
	var lockerNamespace string
	var lockerDuration time.Duration
	var lockerRenewInterval time.Duration
	var provisioningHTTPPort int
	var provisioningHTTPValidateSourceIP bool
	var provisioningHTTPTrustedProxies []netip.Prefix
	flag.StringVar(&metricsAddr, "metrics-bind-address", "0", "The address the metrics endpoint binds to. Use :8443 for HTTPS or :8080 for HTTP, or leave as 0 to disable the metrics service.")
	flag.StringVar(&probeAddr, "health-probe-bind-address", ":8081", "The address the probe endpoint binds to.")
	flag.BoolVar(&enableLeaderElection, "leader-elect", false, "Enable leader election for controller manager. Enabling this will ensure there is only one active controller manager.")
	flag.StringVar(&leaderElectionNamespace, "leader-election-namespace", "", "The namespace to use for leader election. If not specified, uses the namespace the manager is deployed in.")
	flag.BoolVar(&secureMetrics, "metrics-secure", true, "If set, the metrics endpoint is served securely via HTTPS. Use --metrics-secure=false to use HTTP instead.")
	flag.StringVar(&webhookCertPath, "webhook-cert-path", "", "The directory that contains the webhook certificate.")
	flag.StringVar(&webhookCertName, "webhook-cert-name", "tls.crt", "The name of the webhook certificate file.")
	flag.StringVar(&webhookCertKey, "webhook-cert-key", "tls.key", "The name of the webhook key file.")
	flag.StringVar(&metricsCertPath, "metrics-cert-path", "", "The directory that contains the metrics server certificate.")
	flag.StringVar(&metricsCertName, "metrics-cert-name", "tls.crt", "The name of the metrics server certificate file.")
	flag.StringVar(&metricsCertKey, "metrics-cert-key", "tls.key", "The name of the metrics server key file.")
	flag.BoolVar(&enableHTTP2, "enable-http2", false, "If set, HTTP/2 will be enabled for the metrics and webhook servers")
	flag.StringVar(&watchNamespace, "namespace", "", "Namespace that the controller watches to reconcile api objects. If unspecified, the controller watches for api objects across all namespaces.")
	flag.StringVar(&watchFilterValue, "watch-filter", "", fmt.Sprintf("Label value that the controller watches to reconcile api objects. Label key is always %q. If unspecified, the controller watches for all api objects.", v1alpha1.WatchLabel))
	flag.DurationVar(&requeueInterval, "requeue-interval", time.Hour, "The interval after which Kubernetes resources should be reconciled again regardless of whether they have changed.")
	flag.DurationVar(&heartbeatInterval, "heartbeat-interval", 30*time.Second, "The interval after which the controller retries a reachability check on each device.")
	flag.IntVar(&tftpPort, "tftp-port", 1069, "The port on which the inline TFTP server listens. Set to 0 to disable the TFTP server.")
	flag.BoolVar(&tftpValidateSource, "tftp-validate-source", false, "If set, the TFTP server validates the source IP and requested serial-based filename against the same Device.")
	flag.IntVar(&maxConcurrentReconciles, "max-concurrent-reconciles", 1, "The maximum number of concurrent reconciles per controller. Defaults to 1.")
	flag.StringVar(&lockerNamespace, "locker-namespace", "", "The namespace to use for resource locker coordination. If not specified, uses the namespace the manager is deployed in, or 'default' if undetectable.")
	flag.DurationVar(&lockerDuration, "locker-duration", 5*time.Second, "The duration of the resource locker lease.")
	flag.DurationVar(&lockerRenewInterval, "locker-renew-interval", time.Second, "The interval at which the resource locker lease is renewed.")
	flag.IntVar(&provisioningHTTPPort, "provisioning-http-port", 8080, "The port on which the provisioning HTTP server listens.")
	flag.BoolVar(&provisioningHTTPValidateSourceIP, "provisioning-http-validate-source-ip", true, "If set, the provisioning HTTP server will validate the source IP of incoming requests against Device.spec.endpoint.address. Enabled by default; set to false to disable. When the server runs behind an ingress, load balancer or other proxy, --provisioning-http-trusted-proxies must also be set, otherwise all provisioning requests are rejected.")
	flag.Func("provisioning-http-trusted-proxies", "Comma-separated proxy CIDRs trusted to supply X-Forwarded-For and X-Real-IP headers. Defaults to trusting no proxies. Can be repeated.", func(value string) error {
		for cidr := range strings.SplitSeq(value, ",") {
			prefix, err := netip.ParsePrefix(strings.TrimSpace(cidr))
			if err != nil {
				return fmt.Errorf("invalid trusted proxy CIDR %q: %w", cidr, err)
			}
			provisioningHTTPTrustedProxies = append(provisioningHTTPTrustedProxies, prefix.Masked())
		}
		return nil
	})
	opts := zap.Options{
		Development: true,
		TimeEncoder: zapcore.ISO8601TimeEncoder,
	}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()

	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))

	// if the enable-http2 flag is false (the default), http/2 should be disabled
	// due to its vulnerabilities. More specifically, disabling http/2 will
	// prevent from being vulnerable to the HTTP/2 Stream Cancellation and
	// Rapid Reset CVEs. For more information see:
	// - https://github.com/advisories/GHSA-qppj-fm5r-hxr3
	// - https://github.com/advisories/GHSA-4374-p667-p6c8
	disableHTTP2 := func(c *tls.Config) {
		setupLog.Info("disabling http/2")
		c.NextProtos = []string{"http/1.1"}
	}

	if !enableHTTP2 {
		tlsOpts = append(tlsOpts, disableHTTP2)
	}

	// Create watchers for metrics and webhooks certificates
	var metricsCertWatcher, webhookCertWatcher *certwatcher.CertWatcher

	// Initial webhook TLS options
	webhookTLSOpts := tlsOpts

	if webhookCertPath != "" {
		setupLog.Info("Initializing webhook certificate watcher using provided certificates", "webhook-cert-path", webhookCertPath, "webhook-cert-name", webhookCertName, "webhook-cert-key", webhookCertKey)

		var err error
		webhookCertWatcher, err = certwatcher.New(
			filepath.Join(webhookCertPath, webhookCertName),
			filepath.Join(webhookCertPath, webhookCertKey),
		)
		if err != nil {
			setupLog.Error(err, "Failed to initialize webhook certificate watcher")
			os.Exit(1)
		}

		webhookTLSOpts = append(webhookTLSOpts, func(config *tls.Config) {
			config.GetCertificate = webhookCertWatcher.GetCertificate
		})
	}

	webhookServer := webhook.NewServer(webhook.Options{
		TLSOpts: webhookTLSOpts,
	})

	// Metrics endpoint is enabled in 'config/default/kustomization.yaml'. The Metrics options configure the server.
	// More info:
	// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.20.2/pkg/metrics/server
	// - https://book.kubebuilder.io/reference/metrics.html
	metricsServerOptions := metricsserver.Options{
		BindAddress:   metricsAddr,
		SecureServing: secureMetrics,
		TLSOpts:       tlsOpts,
	}

	if secureMetrics {
		// FilterProvider is used to protect the metrics endpoint with authn/authz.
		// These configurations ensure that only authorized users and service accounts
		// can access the metrics endpoint. The RBAC are configured in 'config/rbac/kustomization.yaml'. More info:
		// https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.20.2/pkg/metrics/filters#WithAuthenticationAndAuthorization
		metricsServerOptions.FilterProvider = filters.WithAuthenticationAndAuthorization
	}

	// If the certificate is not specified, controller-runtime will automatically
	// generate self-signed certificates for the metrics server. While convenient for development and testing,
	// this setup is not recommended for production.
	//
	// TODO(user): If you enable certManager, uncomment the following lines:
	// - [METRICS-WITH-CERTS] at config/default/kustomization.yaml to generate and use certificates
	// managed by cert-manager for the metrics server.
	// - [PROMETHEUS-WITH-CERTS] at config/prometheus/kustomization.yaml for TLS certification.
	if metricsCertPath != "" {
		setupLog.Info("Initializing metrics certificate watcher using provided certificates", "metrics-cert-path", metricsCertPath, "metrics-cert-name", metricsCertName, "metrics-cert-key", metricsCertKey)

		var err error
		metricsCertWatcher, err = certwatcher.New(
			filepath.Join(metricsCertPath, metricsCertName),
			filepath.Join(metricsCertPath, metricsCertKey),
		)
		if err != nil {
			setupLog.Error(err, "to initialize metrics certificate watcher", "error", err)
			os.Exit(1)
		}

		metricsServerOptions.TLSOpts = append(metricsServerOptions.TLSOpts, func(config *tls.Config) {
			config.GetCertificate = metricsCertWatcher.GetCertificate
		})
	}

	var watchNamespaces map[string]cache.Config
	if watchNamespace != "" {
		watchNamespaces = map[string]cache.Config{
			watchNamespace: {},
		}
	}

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Cache:                   cache.Options{ReaderFailOnMissingInformer: true, DefaultNamespaces: watchNamespaces},
		Controller:              config.Controller{MaxConcurrentReconciles: maxConcurrentReconciles},
		Scheme:                  scheme,
		Metrics:                 metricsServerOptions,
		WebhookServer:           webhookServer,
		HealthProbeBindAddress:  probeAddr,
		LeaderElection:          enableLeaderElection,
		LeaderElectionID:        "e799737f.wireapi.dev",
		LeaderElectionNamespace: leaderElectionNamespace,
		// LeaderElectionReleaseOnCancel defines if the leader should step down voluntarily
		// when the Manager ends. This requires the binary to immediately end when the
		// Manager is stopped, otherwise, this setting is unsafe. Setting this significantly
		// speeds up voluntary leader transitions as the new leader don't have to wait
		// LeaseDuration time first.
		LeaderElectionReleaseOnCancel: true,
	})
	if err != nil {
		setupLog.Error(err, "unable to start manager")
		os.Exit(1)
	}

	ctx := ctrl.SetupSignalHandler()

	if lockerNamespace == "" {
		if ns, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/namespace"); err == nil {
			lockerNamespace = strings.TrimSpace(string(ns))
			setupLog.Info("Detected namespace from service account", "namespace", lockerNamespace)
		} else {
			lockerNamespace = "default"
			setupLog.Info("Using default namespace for resource locker", "namespace", lockerNamespace)
		}
	}

	locker, err := resourcelock.NewResourceLocker(mgr.GetClient(), mgr.GetAPIReader(), lockerNamespace, lockerDuration, lockerRenewInterval)
	if err != nil {
		setupLog.Error(err, "unable to create resource locker")
		os.Exit(1)
	}

	// Set up cache informer for Lease resources used by ResourceLocker.
	// This ensures the cache has an informer for coordination.k8s.io/v1 Lease resources
	// before any controller tries to use the ResourceLocker, which is required when
	// ReaderFailOnMissingInformer is set to true.
	if _, err := mgr.GetCache().GetInformer(ctx, &coordinationv1.Lease{}); err != nil {
		setupLog.Error(err, "unable to get informer for Lease resources")
		os.Exit(1)
	}
	setupLog.Info("Lease cache informer initialized", "namespace", lockerNamespace)

	if err := mgr.GetFieldIndexer().IndexField(ctx, &v1alpha1.Device{}, deviceutil.DeviceEndpointIPField, func(o client.Object) []string {
		return []string{o.(*v1alpha1.Device).EndpointIP()}
	}); err != nil {
		setupLog.Error(err, "unable to index Device by endpoint IP")
		os.Exit(1)
	}
	setupLog.Info("Indexed Device by endpoint IP", "field", deviceutil.DeviceEndpointIPField)

	// Add the ResourceLocker to the manager so it will be properly cleaned up on shutdown.
	if err := mgr.Add(locker); err != nil {
		setupLog.Error(err, "unable to add resource locker to manager")
		os.Exit(1)
	}

	if err := (&corecontroller.DeviceReconciler{
		Client:            mgr.GetClient(),
		Scheme:            mgr.GetScheme(),
		Recorder:          mgr.GetEventRecorder("device-controller"),
		WatchFilterValue:  watchFilterValue,
		HeartbeatInterval: heartbeatInterval,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "Device")
		os.Exit(1)
	}

	if err := (&corecontroller.InterfaceReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("interface-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
		RequeueInterval:  requeueInterval,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "Interface")
		os.Exit(1)
	}

	if err := (&corecontroller.BannerReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("banner-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "Banner")
		os.Exit(1)
	}

	if err := (&corecontroller.UserReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("user-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "User")
		os.Exit(1)
	}

	if err := (&corecontroller.DNSReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("dns-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "DNS")
		os.Exit(1)
	}

	if err := (&corecontroller.NTPReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("ntp-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "NTP")
		os.Exit(1)
	}

	if err := (&corecontroller.AccessControlListReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("acl-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "AccessControlList")
		os.Exit(1)
	}

	if err := (&corecontroller.CertificateReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("certificate-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "Certificate")
		os.Exit(1)
	}

	if err := (&corecontroller.SNMPReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("snmp-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "SNMP")
		os.Exit(1)
	}

	if err := (&corecontroller.SyslogReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("syslog-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "Syslog")
		os.Exit(1)
	}

	if err := (&corecontroller.ManagementAccessReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("managementaccess-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "ManagementAccess")
		os.Exit(1)
	}

	if err := (&corecontroller.ISISReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("isis-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "ISIS")
		os.Exit(1)
	}

	if err := (&corecontroller.PIMReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("pim-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "PIM")
		os.Exit(1)
	}

	if err := (&corecontroller.BGPReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("bgp-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
		RequeueInterval:  requeueInterval,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "BGP")
		os.Exit(1)
	}

	if err := (&corecontroller.BGPPeerReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("bgppeer-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
		RequeueInterval:  requeueInterval,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "BGPPeer")
		os.Exit(1)
	}

	if err := (&corecontroller.LLDPReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("lldp-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
		RequeueInterval:  requeueInterval,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "LLDP")
		os.Exit(1)
	}

	if err := (&corecontroller.OSPFReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("ospf-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
		RequeueInterval:  requeueInterval,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "OSPF")
		os.Exit(1)
	}

	if err := (&corecontroller.VLANReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("vlan-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
		RequeueInterval:  requeueInterval,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "VLAN")
		os.Exit(1)
	}

	if err := (&corecontroller.VRFReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("vrf-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "VRF")
		os.Exit(1)
	}

	if err := (&nxcontroller.VPCDomainReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("cisco-nx-vpcdomain-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
		RequeueInterval:  requeueInterval,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "VPCDomain")
		os.Exit(1)
	}

	if err := (&corecontroller.NetworkVirtualizationEdgeReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("nve-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
		RequeueInterval:  requeueInterval,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "NetworkVirtualizationEdge")
		os.Exit(1)
	}

	if err := (&nxcontroller.SystemReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("cisco-nx-system-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "System")
		os.Exit(1)
	}

	if err := (&corecontroller.EVPNInstanceReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("evpn-instance-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "EVPNInstance")
		os.Exit(1)
	}

	if err := (&corecontroller.AAAReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("aaa-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "AAA")
		os.Exit(1)
	}

	if err := (&corecontroller.PrefixSetReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("prefixset-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "PrefixSet")
		os.Exit(1)
	}

	if err := (&corecontroller.CommunitySetReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("communityset-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "CommunitySet")
		os.Exit(1)
	}

	if err := (&corecontroller.RoutingPolicyReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("routingpolicy-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "RoutingPolicy")
		os.Exit(1)
	}

	if err := (&nxcontroller.BorderGatewayReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("cisco-nx-border-gateway-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "BorderGateway")
		os.Exit(1)
	}

	if err := (&corecontroller.DHCPRelayReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("dhcprelay-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
		RequeueInterval:  requeueInterval,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "DHCPRelay")
		os.Exit(1)
	}

	if err := (&corecontroller.MacSecReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("macsec-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
		RequeueInterval:  requeueInterval,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "MacSec")
		os.Exit(1)
	}

	if err := (&corecontroller.ConfigBackupReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("configbackup-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "ConfigBackup")
		os.Exit(1)
	}

	if err := (&corecontroller.EthernetSegmentReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("ethernetsegment-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
		RequeueInterval:  requeueInterval,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "EthernetSegment")
		os.Exit(1)
	}

	if err := (&poolcontroller.IndexPoolReconciler{
		Client: mgr.GetClient(),
		Scheme: mgr.GetScheme(),
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "IndexPool")
		os.Exit(1)
	}

	if err := (&poolcontroller.IPAddressPoolReconciler{
		Client: mgr.GetClient(),
		Scheme: mgr.GetScheme(),
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "IPAddressPool")
		os.Exit(1)
	}

	if err := (&poolcontroller.IPPrefixPoolReconciler{
		Client: mgr.GetClient(),
		Scheme: mgr.GetScheme(),
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "IPPrefixPool")
		os.Exit(1)
	}

	if err := (&poolcontroller.ClaimReconciler{
		Client: mgr.GetClient(),
		Scheme: mgr.GetScheme(),
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "Claim")
		os.Exit(1)
	}

	if err := (&poolcontroller.IndexReconciler{
		Client: mgr.GetClient(),
		Scheme: mgr.GetScheme(),
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "pool-index")
		os.Exit(1)
	}

	if err := (&poolcontroller.IPAddressReconciler{
		Client: mgr.GetClient(),
		Scheme: mgr.GetScheme(),
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "pool-ipaddress")
		os.Exit(1)
	}

	if err := (&poolcontroller.IPPrefixReconciler{
		Client: mgr.GetClient(),
		Scheme: mgr.GetScheme(),
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "pool-ipprefix")
		os.Exit(1)
	}

	if err := (&corecontroller.StaticRouteReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("staticroute-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
		RequeueInterval:  requeueInterval,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "StaticRoute")
		os.Exit(1)
	}

	if os.Getenv("ENABLE_WEBHOOKS") != "false" {
		if err := webhookv1alpha1.SetupVRFWebhookWithManager(mgr); err != nil {
			setupLog.Error(err, "unable to create webhook", "webhook", "VRF")
			os.Exit(1)
		}

		if err := webhookv1alpha1.SetupInterfaceWebhookWithManager(mgr); err != nil {
			setupLog.Error(err, "unable to create webhook", "webhook", "Interface")
			os.Exit(1)
		}

		if err := webhookv1alpha1.SetupPrefixSetWebhookWithManager(mgr); err != nil {
			setupLog.Error(err, "unable to create webhook", "webhook", "PrefixSet")
			os.Exit(1)
		}

		if err := webhookv1alpha1.SetupBGPWebhookWithManager(mgr); err != nil {
			setupLog.Error(err, "unable to create webhook", "webhook", "BGP")
			os.Exit(1)
		}

		if err := webhookv1alpha1.SetupBGPPeerWebhookWithManager(mgr); err != nil {
			setupLog.Error(err, "unable to create webhook", "webhook", "BGPPeer")
			os.Exit(1)
		}

		if err := webhookv1alpha1.SetupNetworkVirtualizationEdgeWebhookWithManager(mgr); err != nil {
			setupLog.Error(err, "unable to create webhook", "webhook", "NetworkVirtualizationEdge")
			os.Exit(1)
		}

		if err := webhookv1alpha1.SetupRoutingPolicyWebhookWithManager(mgr); err != nil {
			setupLog.Error(err, "Failed to create webhook", "webhook", "RoutingPolicy")
			os.Exit(1)
		}

		if err := webhookv1alpha1.SetupAccessControlListWebhookWithManager(mgr); err != nil {
			setupLog.Error(err, "Failed to create webhook", "webhook", "AccessControlList")
			os.Exit(1)
		}

		if err := webhookv1alpha1.SetupDHCPRelayWebhookWithManager(mgr); err != nil {
			setupLog.Error(err, "Failed to create webhook", "webhook", "DHCPRelay")
			os.Exit(1)
		}
		if err := webhookv1alpha1.SetupMacSecWebhookWithManager(mgr); err != nil {
			setupLog.Error(err, "Failed to create webhook", "webhook", "MacSec")
			os.Exit(1)
		}
		if err := webhooknxv1alpha1.SetupNetworkVirtualizationEdgeConfigWebhookWithManager(mgr); err != nil {
			setupLog.Error(err, "unable to create webhook", "webhook", "NetworkVirtualizationEdgeConfig")
			os.Exit(1)
		}

		if err := webhookpoolv1alpha1.SetupIndexPoolWebhookWithManager(mgr); err != nil {
			setupLog.Error(err, "Failed to create webhook", "webhook", "IndexPool")
			os.Exit(1)
		}

		if err := webhookpoolv1alpha1.SetupIPAddressPoolWebhookWithManager(mgr); err != nil {
			setupLog.Error(err, "Failed to create webhook", "webhook", "IPAddressPool")
			os.Exit(1)
		}

		if err := webhookpoolv1alpha1.SetupIPPrefixPoolWebhookWithManager(mgr); err != nil {
			setupLog.Error(err, "Failed to create webhook", "webhook", "IPPrefixPool")
			os.Exit(1)
		}

		if err := webhookoverlayv1alpha1.SetupRoutingDomainWebhookWithManager(mgr); err != nil {
			setupLog.Error(err, "Failed to create webhook", "webhook", "RoutingDomain")
			os.Exit(1)
		}

		if err := webhookoverlayv1alpha1.SetupNetworkWebhookWithManager(mgr); err != nil {
			setupLog.Error(err, "Failed to create webhook", "webhook", "Network")
			os.Exit(1)
		}
	}

	// Start provisioning HTTP server if the provisioning provider
	// is implemented and the port is set to a non-zero value.
	// The server is added to the manager so it starts after the cache is synced
	// and shuts down gracefully when the manager stops.
	if provisioningHTTPPort != 0 {
		provisioningServer := &provisioning.HTTPServer{
			Client:           mgr.GetClient(),
			Logger:           ctrl.Log.WithName("provisioning"),
			Recorder:         mgr.GetEventRecorder("provisioning"),
			ValidateSourceIP: provisioningHTTPValidateSourceIP,
			TrustedProxies:   provisioningHTTPTrustedProxies,
			Port:             provisioningHTTPPort,
		}
		setupLog.Info("Adding provisioning HTTP server to manager", "port", provisioningHTTPPort, "validateSourceIP", provisioningHTTPValidateSourceIP)
		if err := mgr.Add(provisioningServer); err != nil {
			setupLog.Error(err, "unable to add provisioning server to manager")
			os.Exit(1)
		}
	}

	// Start inline TFTP server when the configured port is non-zero.
	if tftpPort != 0 {
		srv := &tftpserver.Server{
			Client:         mgr.GetClient(),
			Logger:         ctrl.Log.WithName("provisioning"),
			ValidateSource: tftpValidateSource,
			Port:           tftpPort,
		}
		setupLog.Info("Adding inline TFTP server to manager", "port", tftpPort, "validateSource", tftpValidateSource)
		if err := mgr.Add(srv); err != nil {
			setupLog.Error(err, "unable to add TFTP server to manager")
			os.Exit(1)
		}
	}

	if err := (&evpncontroller.FabricReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("fabric-controller"),
		WatchFilterValue: watchFilterValue,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "Fabric")
		os.Exit(1)
	}

	if err := (&evpncontroller.NetworkReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("evpn-network-controller"),
		WatchFilterValue: watchFilterValue,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "EVPNNetwork")
		os.Exit(1)
	}

	if err := (&evpncontroller.NetworkAttachmentReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("evpn-networkattachment-controller"),
		WatchFilterValue: watchFilterValue,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "EVPNNetworkAttachment")
		os.Exit(1)
	}

	if err := (&evpncontroller.RoutingDomainReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("evpn-routingdomain-controller"),
		WatchFilterValue: watchFilterValue,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "EVPNRoutingDomain")
		os.Exit(1)
	}

	if err := (&evpncontroller.InterconnectReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("evpn-interconnect-controller"),
		WatchFilterValue: watchFilterValue,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "EVPNInterconnect")
		os.Exit(1)
	}

	if err := (&corecontroller.ProbeReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("probe-controller"),
		WatchFilterValue: watchFilterValue,
		Locker:           locker,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "Probe")
		os.Exit(1)
	}

	if err := (&corecontroller.ConsoleConnectionReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("consoleconnection-controller"),
		WatchFilterValue: watchFilterValue,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "ConsoleConnection")
		os.Exit(1)
	}

	if err := (&overlaycontroller.NetworkReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("network-controller"),
		WatchFilterValue: watchFilterValue,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "Network")
		os.Exit(1)
	}

	if err := (&overlaycontroller.NetworkAttachmentReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("networkattachment-controller"),
		WatchFilterValue: watchFilterValue,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "NetworkAttachment")
		os.Exit(1)
	}

	if err := (&overlaycontroller.ExternalPeeringReconciler{
		Client:           mgr.GetClient(),
		Scheme:           mgr.GetScheme(),
		Recorder:         mgr.GetEventRecorder("externalpeering-controller"),
		WatchFilterValue: watchFilterValue,
	}).SetupWithManager(ctx, mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "ExternalPeering")
		os.Exit(1)
	}

	// +kubebuilder:scaffold:builder

	if metricsCertWatcher != nil {
		setupLog.Info("Adding metrics certificate watcher to manager")
		if err := mgr.Add(metricsCertWatcher); err != nil {
			setupLog.Error(err, "unable to add metrics certificate watcher to manager")
			os.Exit(1)
		}
	}

	if webhookCertWatcher != nil {
		setupLog.Info("Adding webhook certificate watcher to manager")
		if err := mgr.Add(webhookCertWatcher); err != nil {
			setupLog.Error(err, "unable to add webhook certificate watcher to manager")
			os.Exit(1)
		}
	}

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		setupLog.Error(err, "unable to set up health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		setupLog.Error(err, "unable to set up ready check")
		os.Exit(1)
	}

	setupLog.Info("starting manager")
	if err := mgr.Start(ctx); err != nil {
		setupLog.Error(err, "problem running manager")
		os.Exit(1)
	}
	setupLog.Info("received SIGTERM or SIGINT. See you later 🐊.")
}
