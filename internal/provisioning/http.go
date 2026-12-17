// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package provisioning

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/events"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/clientutil"
	"github.com/ironcore-dev/network-operator/internal/conditions"
	"github.com/ironcore-dev/network-operator/internal/deviceutil"
	"github.com/ironcore-dev/network-operator/internal/provider"
)

var (
	errMissingAuthorizationHeader = errors.New("authorization header is missing")
	errInvalidAuthorizationFormat = errors.New("invalid authorization header format")
)

func (s *HTTPServer) getClientIP(r *http.Request) (string, error) {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return "", fmt.Errorf("Failed to parse remote address: %w", err)
	}
	ip := peer.Addr().Unmap()
	if !s.isTrustedProxy(ip) {
		return ip.String(), nil
	}

	if forwarded := r.Header.Values("X-Forwarded-For"); len(forwarded) > 0 {
		// Walk from the trusted peer toward the client; ignore any spoofed prefix.
		ips := strings.Split(strings.Join(forwarded, ","), ",")
		for _, hop := range slices.Backward(ips) {
			ip, err = netip.ParseAddr(strings.TrimSpace(hop))
			if err != nil {
				return "", fmt.Errorf("Failed to parse forwarded address: %w", err)
			}
			ip = ip.Unmap()
			if !s.isTrustedProxy(ip) {
				return ip.String(), nil
			}
		}
		return ip.String(), nil
	}
	if realIP := r.Header.Get("X-Real-IP"); realIP != "" {
		ip, err = netip.ParseAddr(strings.TrimSpace(realIP))
		if err != nil {
			return "", fmt.Errorf("Failed to parse real IP address: %w", err)
		}
	}
	return ip.Unmap().String(), nil
}

func (s *HTTPServer) isTrustedProxy(ip netip.Addr) bool {
	for _, prefix := range s.TrustedProxies {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

func getBearerToken(r *http.Request) (string, error) {
	authHeader := r.Header.Get("Authorization")
	if authHeader == "" {
		return "", errMissingAuthorizationHeader
	}

	parts := strings.Split(authHeader, " ")
	if len(parts) != 2 || !strings.EqualFold(parts[0], "bearer") {
		return "", errInvalidAuthorizationFormat
	}

	return parts[1], nil
}

func (s *HTTPServer) findDeviceAndValidateToken(ctx context.Context, serial, token string) (*v1alpha1.Device, *v1alpha1.ProvisioningInfo, int, error) {
	device, err := deviceutil.GetDeviceBySerial(ctx, s.Client, serial)
	if err != nil {
		s.Logger.Error(err, "Failed to get device by serial", "serial", serial, "error", err)
		return nil, nil, http.StatusInternalServerError, fmt.Errorf("Failed to find device by serial: %w", err)
	}

	act := device.GetActiveProvisioning()

	if act == nil {
		s.Logger.Error(nil, "No active provisioning found for device", "device", device.Name)
		return nil, nil, http.StatusPreconditionFailed, fmt.Errorf("no active provisioning found for device: %s", device.Name)
	}
	if act.Token != token {
		return nil, nil, http.StatusUnauthorized, errors.New("unauthorized: invalid token")
	}
	return device, act, http.StatusOK, nil
}

type HTTPServer struct {
	Client           client.Client
	Logger           klog.Logger
	Mux              *http.ServeMux
	Recorder         events.EventRecorder
	ValidateSourceIP bool
	TrustedProxies   []netip.Prefix
	Port             int
}

func (s *HTTPServer) Start(ctx context.Context) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/provisioning/status-report", s.HandleStatusReport)
	mux.HandleFunc("/provisioning/config", s.HandleProvisioningRequest)
	mux.HandleFunc("/provisioning/device-certificate", s.GetDeviceCertificate)
	mux.HandleFunc("/provisioning/mtls-client-ca", s.GetMTLSClientCA)

	httpServer := &http.Server{
		Addr:    fmt.Sprintf(":%d", s.Port),
		Handler: mux,
	}

	go func() { // #nosec G118 - ctx will be already cancelled in the routine; `Background is intentional for graceful shutdown
		<-ctx.Done()
		s.Logger.Info("Shutting down provisioning server")
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer shutdownCancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil { //nolint:contextcheck
			s.Logger.Error(err, "Error shutting down provisioning server")
		}
	}()

	s.Logger.Info("Starting provisioning server", "port", s.Port)

	err := httpServer.ListenAndServe()
	if err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

type StatusReport struct {
	Status v1alpha1.ProvisioningPhase `json:"status"`
	Detail string                     `json:"detail,omitempty"`
}

func (r *StatusReport) ToCondition() metav1.Condition {
	condition := metav1.ConditionFalse
	if r.Succeeded() {
		condition = metav1.ConditionTrue
	}
	return metav1.Condition{
		Type:    v1alpha1.ReadyCondition,
		Status:  condition,
		Reason:  string(r.Status),
		Message: r.Detail,
	}
}

func (r *StatusReport) Failed() bool {
	switch r.Status {
	case v1alpha1.ProvisioningScriptExecutionFailed,
		v1alpha1.ProvisioningUpgradeFailed,
		v1alpha1.ProvisioningImageDownloadFailed:
		return true
	default:
		return false
	}
}

func (r *StatusReport) Succeeded() bool {
	switch r.Status {
	case v1alpha1.ProvisioningExecutionFinishedWithoutReboot,
		v1alpha1.ProvisioningRebootingDevice:
		return true
	default:
		return false
	}
}

func (s *HTTPServer) HandleStatusReport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if r.Method != http.MethodPut {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	serial := r.URL.Query().Get("serial")
	if serial == "" {
		http.Error(w, "Serial parameter is required", http.StatusBadRequest)
		return
	}

	token, err := getBearerToken(r)
	if err != nil {
		http.Error(w, "Unauthorized: "+err.Error(), http.StatusUnauthorized)
		return
	}

	var report StatusReport
	if err := json.NewDecoder(r.Body).Decode(&report); err != nil {
		clientIP, ipErr := s.getClientIP(r)
		if ipErr != nil {
			clientIP = "unknown"
		}
		s.Logger.Error(err, "Invalid status report body", "IP", clientIP)
		http.Error(w, "Invalid JSON body", http.StatusBadRequest)
		return
	}
	defer r.Body.Close()

	device, act, statusCode, err := s.findDeviceAndValidateToken(ctx, serial, token)
	if err != nil {
		http.Error(w, err.Error(), statusCode)
		return
	}
	conditions.Set(device, report.ToCondition())

	if report.Succeeded() {
		device.Status.Phase = v1alpha1.DevicePhaseProvisioned
		if report.Status == v1alpha1.ProvisioningRebootingDevice {
			act.RebootTime = metav1.Now()
		}
	}

	if report.Failed() {
		device.Status.Phase = v1alpha1.DevicePhaseFailed
		act.EndTime = metav1.Now()
		act.Error = report.Detail
	}

	s.Recorder.Eventf(device, nil, "Normal", "Provisioning", "StatusReport", "%s: %s", report.Status, report.Detail)

	if err := s.Client.Status().Update(ctx, device); err != nil {
		s.Logger.Error(err, "Failed to update device status", "device", device.Name)
		http.Error(w, "Failed to persist device status", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusCreated)

	if _, err := w.Write([]byte("OK")); err != nil {
		s.Logger.Error(err, "Failed to write response")
	}
}

type Response struct {
	ProvisioningToken string         `json:"provisioningToken"`
	Image             v1alpha1.Image `json:"image"`
	UserAccounts      []UserAccount  `json:"userAccounts"`
	Hostname          string         `json:"hostname"`
}

type UserAccount struct {
	Username       string `json:"username"`
	HashedPassword string `json:"hashedPassword"`
	HashAlgorithm  string `json:"hashAlgorithm"`
}

func (s *HTTPServer) HandleProvisioningRequest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	serial := r.URL.Query().Get("serial")
	if serial == "" {
		http.Error(w, "Serial parameter is required", http.StatusBadRequest)
		return
	}

	s.Logger.Info("provisioning request received", "serial", serial)
	device, err := deviceutil.GetDeviceBySerial(ctx, s.Client, serial)
	if err != nil {
		s.Logger.Error(err, "Failed to find device by serial", "serial", serial, "error", err)
		http.Error(w, "Failed to find device by serial", http.StatusInternalServerError)
		return
	}

	if s.ValidateSourceIP {
		clientIP, err := s.getClientIP(r)
		if err != nil {
			s.Logger.Error(err, "Failed to get client IP for validation")
			http.Error(w, "Failed to determine client IP", http.StatusBadRequest)
			return
		}

		deviceIP, _, _ := strings.Cut(device.Spec.Endpoint.Address, ":")
		if deviceIP != clientIP {
			s.Logger.Error(nil, "Source IP validation failed", "clientIP", clientIP, "deviceIP", deviceIP)
			http.Error(w, "Source IP does not match device IP", http.StatusForbidden)
			return
		}
		s.Logger.Info("Source IP validation passed", "clientIP", clientIP, "device", device.Name)
	}

	act := device.GetActiveProvisioning()
	if act == nil {
		act, err = device.CreateProvisioningEntry()
		if err != nil {
			s.Logger.Error(err, "Failed to create provisioning entry", "device", device.Name)
			http.Error(w, "Failed to create provisioning entry", http.StatusPreconditionRequired)
			return
		}
		if err := s.Client.Status().Update(ctx, device); err != nil {
			s.Logger.Error(err, "Failed to update device status", "device", device.Name)
			http.Error(w, "Failed to update device status", http.StatusInternalServerError)
			return
		}
	}

	if device.Spec.Endpoint.SecretRef == nil {
		s.Logger.Error(nil, "Device has no endpoint secret reference", "device", device.Name)
		http.Error(w, "Device has no endpoint secret reference", http.StatusPreconditionRequired)
		return
	}

	c := clientutil.NewClient(s.Client, device.Namespace)
	user, pass, err := c.BasicAuth(ctx, device.Spec.Endpoint.SecretRef)
	if err != nil {
		s.Logger.Error(err, "Failed to get user accounts", "device", device.Name)
		http.Error(w, "Failed to get user accounts", http.StatusInternalServerError)
		return
	}

	prov, err := provider.LoadProvider[provider.ProvisioningProvider](device.Spec.Provider)
	if err != nil {
		s.Logger.Error(err, "Failed to get provider", "provider", device.Spec.Provider, "device", device.Name, "error", err)
		http.Error(w, "Failed to get provider", http.StatusPreconditionRequired)
		return
	}

	hashedPassword, hashAlgorithm, err := prov.HashProvisioningPassword(string(pass))
	if err != nil {
		s.Logger.Error(err, "Failed to hash provisioning password", "device", device.Name)
		http.Error(w, "Failed to hash provisioning password", http.StatusInternalServerError)
		return
	}

	ua := UserAccount{
		Username:       string(user),
		HashedPassword: hashedPassword,
		HashAlgorithm:  hashAlgorithm,
	}

	response := Response{
		ProvisioningToken: act.Token,
		Image:             device.Spec.Provisioning.Image,
		UserAccounts:      []UserAccount{ua},
		Hostname:          device.Name,
	}

	content, err := json.Marshal(response)
	if err != nil {
		s.Logger.Error(err, "Failed to marshal provisioning response", "device", device.Name)
		http.Error(w, "Failed to marshal provisioning response", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)

	if _, err := w.Write(content); err != nil {
		s.Logger.Error(err, "Failed to write response")
	}
}

func (s *HTTPServer) GetMTLSClientCA(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	token, err := getBearerToken(r)
	if err != nil {
		http.Error(w, "Unauthorized: "+err.Error(), http.StatusUnauthorized)
		return
	}

	serial := r.URL.Query().Get("serial")
	if serial == "" {
		http.Error(w, "Serial parameter is required", http.StatusBadRequest)
		return
	}

	device, _, statusCode, err := s.findDeviceAndValidateToken(ctx, serial, token)
	if err != nil {
		http.Error(w, err.Error(), statusCode)
		return
	}

	c := clientutil.NewClient(s.Client, device.Namespace)

	// The CA the operator uses to connect to the device, should be trusted by the device for MTLS
	if device.Spec.Endpoint.TLS == nil {
		http.Error(w, "Device has no TLS configuration", http.StatusNotFound)
		return
	}

	if device.Spec.Endpoint.TLS.Certificate == nil || device.Spec.Endpoint.TLS.Certificate.SecretRef.Name == "" {
		http.Error(w, "Device has no MTLS certificate configured", http.StatusNotFound)
		return
	}

	tlsSecret, err := c.TLSSecretPEM(ctx, &device.Spec.Endpoint.TLS.Certificate.SecretRef)
	if err != nil {
		s.Logger.Error(err, "Failed to get device certificate secret", "device", device.Name)
		http.Error(w, "Failed to get device certificate secret", http.StatusNotFound)
		return
	}

	if tlsSecret.CA == nil {
		s.Logger.Error(nil, "CA certificate not found in secret", "device", device.Name)
		http.Error(w, "CA certificate not found", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/x-pem-file")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(tlsSecret.CA); err != nil { // #nosec G705
		s.Logger.Error(err, "Failed to write response")
	}
}

type DeviceCertificateResponse struct {
	Certificate   string `json:"certificate"`
	PrivateKey    string `json:"privateKey"` // #nosec G117
	CACertificate string `json:"caCertificate"`
}

func (s *HTTPServer) GetDeviceCertificate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	token, err := getBearerToken(r)
	if err != nil {
		http.Error(w, "Unauthorized: "+err.Error(), http.StatusUnauthorized)
		return
	}

	serial := r.URL.Query().Get("serial")
	if serial == "" {
		http.Error(w, "Serial parameter is required", http.StatusBadRequest)
		return
	}

	device, _, statusCode, err := s.findDeviceAndValidateToken(ctx, serial, token)
	if err != nil {
		http.Error(w, err.Error(), statusCode)
		return
	}

	c := clientutil.NewClient(s.Client, device.Namespace)

	certList := v1alpha1.CertificateList{}
	if err = c.List(ctx, &certList, client.InNamespace(device.Namespace), client.MatchingFields{v1alpha1.DeviceRefIndexKey: device.Name}); err != nil {
		s.Logger.Error(err, "Failed to list certificates", "device", device.Name)
		http.Error(w, "Failed to list certificates", http.StatusInternalServerError)
		return
	}

	if len(certList.Items) == 0 {
		http.Error(w, "No certificate found for device", http.StatusNotFound)
		return
	}

	if len(certList.Items) > 1 {
		s.Logger.Error(nil, "Multiple certificates found for device", "device", device.Name)
		http.Error(w, "Multiple certificates found for device", http.StatusInternalServerError)
		return
	}

	tlsSecret, err := c.TLSSecretPEM(ctx, &certList.Items[0].Spec.SecretRef)
	if err != nil {
		s.Logger.Error(err, "Failed to get certificate secret", "device", device.Name)
		http.Error(w, "Failed to get certificate secret", http.StatusInternalServerError)
		return
	}

	response := DeviceCertificateResponse{
		Certificate:   string(tlsSecret.Certificate),
		PrivateKey:    string(tlsSecret.PrivateKey),
		CACertificate: string(tlsSecret.CA),
	}

	content, err := json.Marshal(response) // #nosec G117 - We don't have a way for the devices to authenticate themselves and this goes over k8s ingress
	if err != nil {
		s.Logger.Error(err, "Failed to marshal device certificate response", "device", device.Name)
		http.Error(w, "Failed to marshal device certificate response", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)

	if _, err := w.Write(content); err != nil {
		s.Logger.Error(err, "Failed to write response")
	}
}
