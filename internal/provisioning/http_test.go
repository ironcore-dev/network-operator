// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package provisioning

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/events"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
	"github.com/ironcore-dev/network-operator/internal/deviceutil"
	"github.com/ironcore-dev/network-operator/internal/provider"
)

var (
	testDevice = &v1alpha1.Device{
		Name:      "test-device",
		Namespace: "default",
		Labels: map[string]string{
			v1alpha1.DeviceSerialLabel: "ABC123",
		},
		Spec: v1alpha1.DeviceSpec{
			Provider: "test-provider",
			Endpoint: v1alpha1.Endpoint{
				Address: "192.168.1.100:22",
				SecretRef: &v1alpha1.SecretReference{
					Name: "test-device-connection",
				},
			},
			Provisioning: &v1alpha1.Provisioning{
				Image: v1alpha1.Image{
					URL: "http://example.com/image.bin",
				},
			},
		},
		Status: v1alpha1.DeviceStatus{
			SerialNumber: "ABC123",
			Provisioning: []v1alpha1.ProvisioningInfo{
				{
					Token:     "validtoken",
					StartTime: metav1.Now(),
				},
			},
		},
	}

	testSecret = &corev1.Secret{
		Type:      corev1.SecretTypeBasicAuth,
		Name:      "test-device-connection",
		Namespace: "default",
		Data: map[string][]byte{
			"username": []byte("admin"),
			"password": []byte("secret123"),
		},
	}
)

type MockProvider struct {
	mock.Mock
}

func (m *MockProvider) Connect(ctx context.Context, conn *deviceutil.Connection) error {
	return nil
}

func (m *MockProvider) Disconnect(ctx context.Context, conn *deviceutil.Connection) error {
	return nil
}

func (m *MockProvider) HashProvisioningPassword(password string) (string, string, error) {
	return "hashedpass", "sha256", nil
}

func (m *MockProvider) VerifyProvisioned(ctx context.Context, conn *deviceutil.Connection, device *v1alpha1.Device) bool {
	return true
}

func (m *MockProvider) Reprovision(ctx context.Context, conn *deviceutil.Connection) error {
	return nil
}

func TestGetClientIP(t *testing.T) {
	tests := []struct {
		name           string
		remoteAddr     string
		forwarded      []string
		realIP         string
		trustedProxies []string
		expectedIP     string
		expectedErr    string
	}{
		{
			name:       "ignore forwarded headers by default",
			remoteAddr: "192.168.1.50:12345",
			forwarded:  []string{"192.168.1.100"},
			realIP:     "192.168.1.100",
			expectedIP: "192.168.1.50",
		},
		{
			name:           "ignore headers from an untrusted peer",
			remoteAddr:     "192.168.1.50:12345",
			forwarded:      []string{"192.168.1.100"},
			realIP:         "192.168.1.100",
			trustedProxies: []string{"10.0.0.0/24"},
			expectedIP:     "192.168.1.50",
		},
		{
			name:           "extract IP through a trusted proxy",
			remoteAddr:     "10.0.0.2:12345",
			forwarded:      []string{" 192.168.1.100 "},
			realIP:         "192.168.1.200",
			trustedProxies: []string{"10.0.0.0/24"},
			expectedIP:     "192.168.1.100",
		},
		{
			name:           "skip trusted hops and ignore spoofed prefix",
			remoteAddr:     "10.0.0.2:12345",
			forwarded:      []string{"192.168.1.100", "192.168.1.50, 10.0.0.1"},
			trustedProxies: []string{"10.0.0.0/24"},
			expectedIP:     "192.168.1.50",
		},
		{
			name:           "trust all IPv4 and IPv6 proxies explicitly",
			remoteAddr:     "[2001:db8::2]:12345",
			forwarded:      []string{"192.168.1.100, 2001:db8::1"},
			trustedProxies: []string{"0.0.0.0/0", "::/0"},
			expectedIP:     "192.168.1.100",
		},
		{
			name:           "extract real IP from a trusted peer",
			remoteAddr:     "10.0.0.2:12345",
			realIP:         " 192.168.1.200 ",
			trustedProxies: []string{"10.0.0.0/24"},
			expectedIP:     "192.168.1.200",
		},
		{
			name:           "support IPv6 proxies and clients",
			remoteAddr:     "[2001:db8:1::2]:12345",
			forwarded:      []string{"2001:db8:2::1, 2001:db8:1::1"},
			trustedProxies: []string{"2001:db8:1::/64"},
			expectedIP:     "2001:db8:2::1",
		},
		{
			name:           "normalize IPv4 mapped IPv6 addresses",
			remoteAddr:     "[::ffff:10.0.0.2]:12345",
			forwarded:      []string{"::ffff:192.168.1.100, ::ffff:10.0.0.1"},
			trustedProxies: []string{"10.0.0.0/24"},
			expectedIP:     "192.168.1.100",
		},
		{
			name:           "reject malformed forwarded hop without real IP fallback",
			remoteAddr:     "10.0.0.2:12345",
			forwarded:      []string{"192.168.1.100, invalid"},
			realIP:         "192.168.1.100",
			trustedProxies: []string{"10.0.0.0/24"},
			expectedErr:    "Failed to parse forwarded address",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/test", http.NoBody)
			req.RemoteAddr = tt.remoteAddr
			for _, forwarded := range tt.forwarded {
				req.Header.Add("X-Forwarded-For", forwarded)
			}
			req.Header.Set("X-Real-IP", tt.realIP)
			server := &HTTPServer{}
			for _, cidr := range tt.trustedProxies {
				server.TrustedProxies = append(server.TrustedProxies, netip.MustParsePrefix(cidr))
			}

			ip, err := server.getClientIP(req)
			if tt.expectedErr != "" {
				require.ErrorContains(t, err, tt.expectedErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.expectedIP, ip)
		})
	}
}

func TestGetBearerToken(t *testing.T) {
	tests := []struct {
		name          string
		authorization string
		expectedToken string
		expectedErr   error
	}{
		{
			name:          "extract valid bearer token",
			authorization: "Bearer abc123token",
			expectedToken: "abc123token",
		},
		{
			name:          "missing authorization header",
			authorization: "",
			expectedErr:   errMissingAuthorizationHeader,
		},
		{
			name:          "invalid format without Bearer prefix",
			authorization: "abc123token",
			expectedErr:   errInvalidAuthorizationFormat,
		},
		{
			name:          "wrong auth type",
			authorization: "Basic abc123token",
			expectedErr:   errInvalidAuthorizationFormat,
		},
		{
			name:          "too many parts",
			authorization: "Bearer abc123 extra",
			expectedErr:   errInvalidAuthorizationFormat,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/test", http.NoBody)
			if tt.authorization != "" {
				req.Header.Set("Authorization", tt.authorization)
			}

			token, err := getBearerToken(req)
			if tt.expectedErr != nil {
				require.ErrorIs(t, err, tt.expectedErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.expectedToken, token)
		})
	}
}

func TestHandleStatusReport(t *testing.T) {
	tests := []struct {
		name           string
		method         string
		serial         string
		authorization  string
		body           any
		device         *v1alpha1.Device
		expectedStatus int
		expectedBody   string
		validateDevice func(*testing.T, *v1alpha1.Device)
	}{
		{
			name:           "reject non-PUT requests",
			method:         http.MethodGet,
			expectedStatus: http.StatusMethodNotAllowed,
			expectedBody:   "Method not allowed",
		},
		{
			name:           "reject requests without authorization header",
			method:         http.MethodPut,
			serial:         "ABC123",
			body:           StatusReport{Status: v1alpha1.ProvisioningScriptExecutionStarted},
			expectedStatus: http.StatusUnauthorized,
			expectedBody:   "Unauthorized",
		},
		{
			name:           "reject requests with invalid JSON body",
			method:         http.MethodPut,
			authorization:  "Bearer validtoken",
			serial:         "ABC123",
			body:           "invalid json",
			expectedStatus: http.StatusBadRequest,
			expectedBody:   "Invalid JSON body",
		},
		{
			name:           "device not found",
			method:         http.MethodPut,
			authorization:  "Bearer validtoken",
			serial:         "NONEXISTENT",
			body:           StatusReport{Status: v1alpha1.ProvisioningScriptExecutionStarted},
			expectedStatus: http.StatusInternalServerError,
			expectedBody:   "Failed to find device",
		},
		{
			name:          "no active provisioning found",
			method:        http.MethodPut,
			authorization: "Bearer validtoken",
			serial:        "ABC123",
			body:          StatusReport{Status: v1alpha1.ProvisioningScriptExecutionStarted},
			device: &v1alpha1.Device{
				Name:      "test-device",
				Namespace: "default",
				Labels:    map[string]string{v1alpha1.DeviceSerialLabel: "ABC123"},
				Status:    v1alpha1.DeviceStatus{SerialNumber: "ABC123"},
			},
			expectedStatus: http.StatusPreconditionFailed,
			expectedBody:   "no active provisioning found",
		},
		{
			name:          "reject invalid token",
			method:        http.MethodPut,
			authorization: "Bearer wrongtoken",
			serial:        "ABC123",
			body:          StatusReport{Status: v1alpha1.ProvisioningDownloadingImage},
			device: &v1alpha1.Device{
				Name:      "test-device",
				Namespace: "default",
				Labels:    map[string]string{v1alpha1.DeviceSerialLabel: "ABC123"},
				Status: v1alpha1.DeviceStatus{
					SerialNumber: "ABC123",
					Provisioning: []v1alpha1.ProvisioningInfo{{Token: "correcttoken", StartTime: metav1.Now()}},
				},
			},
			expectedStatus: http.StatusUnauthorized,
			expectedBody:   "unauthorized: invalid token",
		},
		{
			name:          "successfully update device status for successful provisioning",
			method:        http.MethodPut,
			authorization: "Bearer validtoken",
			serial:        "ABC123",
			body:          StatusReport{Status: v1alpha1.ProvisioningRebootingDevice, Detail: "Device is rebooting"},
			device: &v1alpha1.Device{
				Name:      "test-device",
				Namespace: "default",
				Labels:    map[string]string{v1alpha1.DeviceSerialLabel: "ABC123"},
				Status: v1alpha1.DeviceStatus{
					SerialNumber: "ABC123",
					Provisioning: []v1alpha1.ProvisioningInfo{{Token: "validtoken", StartTime: metav1.Now()}},
				},
			},
			expectedStatus: http.StatusCreated,
			expectedBody:   "OK",
			validateDevice: func(t *testing.T, device *v1alpha1.Device) {
				assert.Equal(t, v1alpha1.DevicePhaseProvisioned, device.Status.Phase)
				assert.True(t, device.Status.Provisioning[0].EndTime.IsZero())
			},
		},
		{
			name:          "successfully update device status for failed provisioning",
			method:        http.MethodPut,
			authorization: "Bearer validtoken",
			serial:        "ABC123",
			body:          StatusReport{Status: v1alpha1.ProvisioningScriptExecutionFailed, Detail: "Script execution failed"},
			device: &v1alpha1.Device{
				Name:      "test-device",
				Namespace: "default",
				Labels:    map[string]string{v1alpha1.DeviceSerialLabel: "ABC123"},
				Status: v1alpha1.DeviceStatus{
					SerialNumber: "ABC123",
					Provisioning: []v1alpha1.ProvisioningInfo{{Token: "validtoken", StartTime: metav1.Now()}},
				},
			},
			expectedStatus: http.StatusCreated,
			validateDevice: func(t *testing.T, device *v1alpha1.Device) {
				assert.Equal(t, v1alpha1.DevicePhaseFailed, device.Status.Phase)
				assert.False(t, device.Status.Provisioning[0].EndTime.IsZero())
				assert.Equal(t, "Script execution failed", device.Status.Provisioning[0].Error)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body io.Reader
			if tt.body != nil {
				switch v := tt.body.(type) {
				case string:
					body = bytes.NewBufferString(v)
				default:
					buf, err := json.Marshal(v)
					require.NoError(t, err)
					body = bytes.NewReader(buf)
				}
			}

			url := "/provisioning/status-report"
			if tt.serial != "" {
				url += "?serial=" + tt.serial
			}

			req := httptest.NewRequestWithContext(t.Context(), tt.method, url, body)
			if tt.authorization != "" {
				req.Header.Set("Authorization", tt.authorization)
			}

			clientBuilder := fake.NewClientBuilder().WithScheme(scheme.Scheme)
			if tt.device != nil {
				clientBuilder.WithObjects(tt.device).WithStatusSubresource(tt.device)
			}
			k8sClient := clientBuilder.Build()

			server := &HTTPServer{
				Client:   k8sClient,
				Logger:   klog.NewKlogr(),
				Recorder: events.NewFakeRecorder(10),
			}

			rr := httptest.NewRecorder()
			server.HandleStatusReport(rr, req)

			assert.Equal(t, tt.expectedStatus, rr.Code)
			if tt.expectedBody != "" {
				assert.Contains(t, rr.Body.String(), tt.expectedBody)
			}

			if tt.validateDevice != nil {
				var device v1alpha1.Device
				err := k8sClient.Get(t.Context(), types.NamespacedName{Name: tt.device.Name, Namespace: tt.device.Namespace}, &device)
				require.NoError(t, err)
				tt.validateDevice(t, &device)
			}
		})
	}
}

func TestHandleProvisioningRequest(t *testing.T) {
	tests := []struct {
		name             string
		serial           string
		remoteAddr       string
		forwardedFor     string
		trustedProxies   []netip.Prefix
		device           *v1alpha1.Device
		secret           *corev1.Secret
		validateSourceIP bool
		expectedStatus   int
		expectedBody     string
		validateResponse func(*testing.T, *Response)
	}{
		{
			name:           "reject requests without serial parameter",
			expectedStatus: http.StatusBadRequest,
			expectedBody:   "Serial parameter is required",
		},
		{
			name:           "device not found",
			serial:         "NONEXISTENT",
			expectedStatus: http.StatusInternalServerError,
			expectedBody:   "Failed to find device",
		},
		{
			name:       "reject request when source IP validation fails",
			serial:     "ABC123",
			remoteAddr: "192.168.1.100:12345",
			device: &v1alpha1.Device{
				Name:      "test-device",
				Namespace: "default",
				Labels:    map[string]string{v1alpha1.DeviceSerialLabel: "ABC123"},
				Spec: v1alpha1.DeviceSpec{
					Endpoint: v1alpha1.Endpoint{Address: "192.168.1.200:22"},
					Provider: "test-provider",
				},
				Status: v1alpha1.DeviceStatus{SerialNumber: "ABC123"},
			},
			validateSourceIP: true,
			expectedStatus:   http.StatusForbidden,
			expectedBody:     "Source IP does not match device IP",
		},
		{
			name:       "return error when no active provisioning and the device is active",
			serial:     "ABC123",
			remoteAddr: "192.168.1.100:12345",
			device: &v1alpha1.Device{
				Name:      "test-device",
				Namespace: "default",
				Labels:    map[string]string{v1alpha1.DeviceSerialLabel: "ABC123"},
				Spec: v1alpha1.DeviceSpec{
					Provider: "test-provider",
					Endpoint: v1alpha1.Endpoint{
						Address: "192.168.1.100:22",
						SecretRef: &v1alpha1.SecretReference{
							Name: "test-secret",
						},
					},
				},
				Status: v1alpha1.DeviceStatus{SerialNumber: "ABC123", Phase: v1alpha1.DevicePhaseRunning},
			},
			secret: &corev1.Secret{
				Type:      corev1.SecretTypeBasicAuth,
				Name:      "test-secret",
				Namespace: "default",
				Data: map[string][]byte{
					"username": []byte("admin"),
					"password": []byte("secret"),
				},
			},
			validateSourceIP: true,
			expectedStatus:   http.StatusPreconditionRequired,
			expectedBody:     "Failed to create provisioning entry",
		},
		{
			name:             "successfully return provisioning configuration",
			serial:           "ABC123",
			remoteAddr:       "10.0.0.2:12345",
			forwardedFor:     "192.168.1.100, 10.0.0.1",
			trustedProxies:   []netip.Prefix{netip.MustParsePrefix("10.0.0.0/24")},
			device:           testDevice.DeepCopy(),
			secret:           testSecret.DeepCopy(),
			validateSourceIP: true,
			expectedStatus:   http.StatusOK,
			validateResponse: func(t *testing.T, res *Response) {
				assert.Equal(t, "validtoken", res.ProvisioningToken)
				assert.Equal(t, "http://example.com/image.bin", res.Image.URL)
				assert.Equal(t, "test-device", res.Hostname)
				assert.Len(t, res.UserAccounts, 1)
				assert.Equal(t, "admin", res.UserAccounts[0].Username)
				assert.Equal(t, "hashedpass", res.UserAccounts[0].HashedPassword)
				assert.Equal(t, "sha256", res.UserAccounts[0].HashAlgorithm)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url := "/provisioning/config"
			if tt.serial != "" {
				url += "?serial=" + tt.serial
			}

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
			if tt.remoteAddr != "" {
				req.RemoteAddr = tt.remoteAddr
			}
			req.Header.Set("X-Forwarded-For", tt.forwardedFor)

			clientBuilder := fake.NewClientBuilder().WithScheme(scheme.Scheme)
			if tt.device != nil {
				clientBuilder.WithObjects(tt.device)
			}
			if tt.secret != nil {
				clientBuilder.WithObjects(tt.secret)
			}
			k8sClient := clientBuilder.Build()

			server := &HTTPServer{
				Client:           k8sClient,
				Logger:           klog.NewKlogr(),
				ValidateSourceIP: tt.validateSourceIP,
				TrustedProxies:   tt.trustedProxies,
			}

			rr := httptest.NewRecorder()
			server.HandleProvisioningRequest(rr, req)

			assert.Equal(t, tt.expectedStatus, rr.Code)
			if tt.expectedBody != "" {
				assert.Contains(t, rr.Body.String(), tt.expectedBody)
			}

			if tt.validateResponse != nil {
				assert.Equal(t, "application/json", rr.Header().Get("Content-Type"))
				var res Response
				err := json.Unmarshal(rr.Body.Bytes(), &res)
				require.NoError(t, err)
				tt.validateResponse(t, &res)
			}
		})
	}
}

func TestGetDeviceCertificate(t *testing.T) {
	tests := []struct {
		name             string
		method           string
		serial           string
		authorization    string
		device           *v1alpha1.Device
		certificates     []*v1alpha1.Certificate
		certSecrets      []*corev1.Secret
		expectedStatus   int
		expectedBody     string
		validateResponse func(*testing.T, *DeviceCertificateResponse)
	}{
		{
			name:           "reject non-GET requests",
			method:         http.MethodPost,
			serial:         "ABC123",
			authorization:  "Bearer validtoken",
			expectedStatus: http.StatusMethodNotAllowed,
			expectedBody:   "Method not allowed",
		},
		{
			name:           "reject requests without authorization header",
			method:         http.MethodGet,
			serial:         "ABC123",
			expectedStatus: http.StatusUnauthorized,
			expectedBody:   "Unauthorized",
		},
		{
			name:           "reject requests without serial parameter",
			method:         http.MethodGet,
			authorization:  "Bearer validtoken",
			expectedStatus: http.StatusBadRequest,
			expectedBody:   "Serial parameter is required",
		},
		{
			name:           "device not found",
			method:         http.MethodGet,
			serial:         "NONEXISTENT",
			authorization:  "Bearer validtoken",
			expectedStatus: http.StatusInternalServerError,
			expectedBody:   "Failed to find device",
		},
		{
			name:          "no active provisioning found",
			method:        http.MethodGet,
			serial:        "ABC123",
			authorization: "Bearer validtoken",
			device: &v1alpha1.Device{
				Name:      "test-device",
				Namespace: "default",
				Labels:    map[string]string{v1alpha1.DeviceSerialLabel: "ABC123"},
				Status:    v1alpha1.DeviceStatus{SerialNumber: "ABC123"},
			},
			expectedStatus: http.StatusPreconditionFailed,
			expectedBody:   "no active provisioning found",
		},
		{
			name:          "invalid token",
			method:        http.MethodGet,
			serial:        "ABC123",
			authorization: "Bearer wrongtoken",
			device: &v1alpha1.Device{
				Name:      "test-device",
				Namespace: "default",
				Labels:    map[string]string{v1alpha1.DeviceSerialLabel: "ABC123"},
				Status: v1alpha1.DeviceStatus{
					SerialNumber: "ABC123",
					Provisioning: []v1alpha1.ProvisioningInfo{{Token: "validtoken", StartTime: metav1.Now()}},
				},
			},
			expectedStatus: http.StatusUnauthorized,
			expectedBody:   "unauthorized: invalid token",
		},
		{
			name:          "no certificate found for device",
			method:        http.MethodGet,
			serial:        "ABC123",
			authorization: "Bearer validtoken",
			device: &v1alpha1.Device{
				Name:      "test-device",
				Namespace: "default",
				Labels:    map[string]string{v1alpha1.DeviceSerialLabel: "ABC123"},
				Status: v1alpha1.DeviceStatus{
					SerialNumber: "ABC123",
					Provisioning: []v1alpha1.ProvisioningInfo{{Token: "validtoken", StartTime: metav1.Now()}},
				},
			},
			expectedStatus: http.StatusNotFound,
			expectedBody:   "No certificate found for device",
		},
		{
			name:          "multiple certificates found for device",
			method:        http.MethodGet,
			serial:        "ABC123",
			authorization: "Bearer validtoken",
			device: &v1alpha1.Device{
				Name:      "test-device",
				Namespace: "default",
				Labels:    map[string]string{v1alpha1.DeviceSerialLabel: "ABC123"},
				Status: v1alpha1.DeviceStatus{
					SerialNumber: "ABC123",
					Provisioning: []v1alpha1.ProvisioningInfo{{Token: "validtoken", StartTime: metav1.Now()}},
				},
			},
			certificates: []*v1alpha1.Certificate{
				{
					Name:      "test-device-cert-1",
					Namespace: "default",
					Labels:    map[string]string{v1alpha1.DeviceLabel: "test-device"},
					Spec: v1alpha1.CertificateSpec{
						DeviceRef: v1alpha1.LocalObjectReference{Name: "test-device"},
						SecretRef: v1alpha1.SecretReference{Name: "test-device-cert-secret-1"},
					},
				},
				{
					Name:      "test-device-cert-2",
					Namespace: "default",
					Labels:    map[string]string{v1alpha1.DeviceLabel: "test-device"},
					Spec: v1alpha1.CertificateSpec{
						DeviceRef: v1alpha1.LocalObjectReference{Name: "test-device"},
						SecretRef: v1alpha1.SecretReference{Name: "test-device-cert-secret-2"},
					},
				},
			},
			expectedStatus: http.StatusInternalServerError,
			expectedBody:   "Multiple certificates found for device",
		},
		{
			name:          "certificate secret not found",
			method:        http.MethodGet,
			serial:        "ABC123",
			authorization: "Bearer validtoken",
			device: &v1alpha1.Device{
				Name:      "test-device",
				Namespace: "default",
				Labels:    map[string]string{v1alpha1.DeviceSerialLabel: "ABC123"},
				Status: v1alpha1.DeviceStatus{
					SerialNumber: "ABC123",
					Provisioning: []v1alpha1.ProvisioningInfo{{Token: "validtoken", StartTime: metav1.Now()}},
				},
			},
			certificates: []*v1alpha1.Certificate{
				{
					Name:      "test-device-cert",
					Namespace: "default",
					Labels:    map[string]string{v1alpha1.DeviceLabel: "test-device"},
					Spec: v1alpha1.CertificateSpec{
						DeviceRef: v1alpha1.LocalObjectReference{Name: "test-device"},
						SecretRef: v1alpha1.SecretReference{Name: "nonexistent-secret"},
					},
				},
			},
			expectedStatus: http.StatusInternalServerError,
			expectedBody:   "Failed to get certificate secret",
		},
		{
			name:          "incomplete certificate data - missing private key",
			method:        http.MethodGet,
			serial:        "ABC123",
			authorization: "Bearer validtoken",
			device: &v1alpha1.Device{
				Name:      "test-device",
				Namespace: "default",
				Labels:    map[string]string{v1alpha1.DeviceSerialLabel: "ABC123"},
				Status: v1alpha1.DeviceStatus{
					SerialNumber: "ABC123",
					Provisioning: []v1alpha1.ProvisioningInfo{{Token: "validtoken", StartTime: metav1.Now()}},
				},
			},
			certificates: []*v1alpha1.Certificate{
				{
					Name:      "test-device-cert",
					Namespace: "default",
					Labels:    map[string]string{v1alpha1.DeviceLabel: "test-device"},
					Spec: v1alpha1.CertificateSpec{
						DeviceRef: v1alpha1.LocalObjectReference{Name: "test-device"},
						SecretRef: v1alpha1.SecretReference{Name: "test-device-cert-secret"},
					},
				},
			},
			certSecrets: []*corev1.Secret{
				{
					Name:      "test-device-cert-secret",
					Namespace: "default",
					Type:      corev1.SecretTypeTLS,
					Data: map[string][]byte{
						"tls.crt": []byte("-----BEGIN CERTIFICATE-----\ntest-cert\n-----END CERTIFICATE-----"),
					},
				},
			},
			expectedStatus: http.StatusInternalServerError,
			expectedBody:   "Failed to get certificate secret",
		},
		{
			name:          "successfully return device certificate with all fields",
			method:        http.MethodGet,
			serial:        "ABC123",
			authorization: "Bearer validtoken",
			device: &v1alpha1.Device{
				Name:      "test-device",
				Namespace: "default",
				Labels:    map[string]string{v1alpha1.DeviceSerialLabel: "ABC123"},
				Status: v1alpha1.DeviceStatus{
					SerialNumber: "ABC123",
					Provisioning: []v1alpha1.ProvisioningInfo{{Token: "validtoken", StartTime: metav1.Now()}},
				},
			},
			certificates: []*v1alpha1.Certificate{
				{
					Name:      "test-device-cert",
					Namespace: "default",
					Labels:    map[string]string{v1alpha1.DeviceLabel: "test-device"},
					Spec: v1alpha1.CertificateSpec{
						DeviceRef: v1alpha1.LocalObjectReference{Name: "test-device"},
						SecretRef: v1alpha1.SecretReference{Name: "test-device-cert-secret"},
					},
				},
			},
			certSecrets: []*corev1.Secret{
				{
					Name:      "test-device-cert-secret",
					Namespace: "default",
					Type:      corev1.SecretTypeTLS,
					Data: map[string][]byte{
						"tls.crt": []byte("-----BEGIN CERTIFICATE-----\ntest-cert\n-----END CERTIFICATE-----"),
						"tls.key": []byte("-----BEGIN PRIVATE KEY-----\ntest-key\n-----END PRIVATE KEY-----"),
						"ca.crt":  []byte("-----BEGIN CERTIFICATE-----\ntest-ca\n-----END CERTIFICATE-----"),
					},
				},
			},
			expectedStatus: http.StatusOK,
			validateResponse: func(t *testing.T, response *DeviceCertificateResponse) {
				assert.Equal(t, "-----BEGIN CERTIFICATE-----\ntest-cert\n-----END CERTIFICATE-----", response.Certificate)
				assert.Equal(t, "-----BEGIN PRIVATE KEY-----\ntest-key\n-----END PRIVATE KEY-----", response.PrivateKey)
				assert.Equal(t, "-----BEGIN CERTIFICATE-----\ntest-ca\n-----END CERTIFICATE-----", response.CACertificate)
			},
		},
		{
			name:          "successfully return device certificate without CA certificate",
			method:        http.MethodGet,
			serial:        "ABC123",
			authorization: "Bearer validtoken",
			device: &v1alpha1.Device{
				Name:      "test-device",
				Namespace: "default",
				Labels:    map[string]string{v1alpha1.DeviceSerialLabel: "ABC123"},
				Status: v1alpha1.DeviceStatus{
					SerialNumber: "ABC123",
					Provisioning: []v1alpha1.ProvisioningInfo{{Token: "validtoken", StartTime: metav1.Now()}},
				},
			},
			certificates: []*v1alpha1.Certificate{
				{
					Name:      "test-device-cert",
					Namespace: "default",
					Labels:    map[string]string{v1alpha1.DeviceLabel: "test-device"},
					Spec: v1alpha1.CertificateSpec{
						DeviceRef: v1alpha1.LocalObjectReference{Name: "test-device"},
						SecretRef: v1alpha1.SecretReference{Name: "test-device-cert-secret"},
					},
				},
			},
			certSecrets: []*corev1.Secret{
				{
					Name:      "test-device-cert-secret",
					Namespace: "default",
					Type:      corev1.SecretTypeTLS,
					Data: map[string][]byte{
						"tls.crt": []byte("-----BEGIN CERTIFICATE-----\ntest-cert\n-----END CERTIFICATE-----"),
						"tls.key": []byte("-----BEGIN PRIVATE KEY-----\ntest-key\n-----END PRIVATE KEY-----"),
					},
				},
			},
			expectedStatus: http.StatusOK,
			validateResponse: func(t *testing.T, response *DeviceCertificateResponse) {
				assert.Equal(t, "-----BEGIN CERTIFICATE-----\ntest-cert\n-----END CERTIFICATE-----", response.Certificate)
				assert.Equal(t, "-----BEGIN PRIVATE KEY-----\ntest-key\n-----END PRIVATE KEY-----", response.PrivateKey)
				assert.Empty(t, response.CACertificate)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url := "/provisioning/device-certificate"
			if tt.serial != "" {
				url += "?serial=" + tt.serial
			}

			req := httptest.NewRequestWithContext(t.Context(), tt.method, url, http.NoBody)
			if tt.authorization != "" {
				req.Header.Set("Authorization", tt.authorization)
			}

			clientBuilder := fake.NewClientBuilder().
				WithScheme(scheme.Scheme).
				WithIndex(&v1alpha1.Certificate{}, v1alpha1.DeviceRefIndexKey, func(obj client.Object) []string {
					return []string{obj.(*v1alpha1.Certificate).Spec.DeviceRef.Name}
				})
			if tt.device != nil {
				clientBuilder.WithObjects(tt.device).WithStatusSubresource(tt.device)
			}
			for _, cert := range tt.certificates {
				clientBuilder.WithObjects(cert)
			}
			for _, secret := range tt.certSecrets {
				clientBuilder.WithObjects(secret)
			}
			k8sClient := clientBuilder.Build()

			server := &HTTPServer{
				Client: k8sClient,
				Logger: klog.NewKlogr(),
			}

			rr := httptest.NewRecorder()
			server.GetDeviceCertificate(rr, req)

			assert.Equal(t, tt.expectedStatus, rr.Code)
			if tt.expectedBody != "" {
				assert.Contains(t, rr.Body.String(), tt.expectedBody)
			}

			if tt.validateResponse != nil {
				assert.Equal(t, "application/json", rr.Header().Get("Content-Type"))
				var response DeviceCertificateResponse
				err := json.Unmarshal(rr.Body.Bytes(), &response)
				require.NoError(t, err)
				tt.validateResponse(t, &response)
			}
		})
	}
}

func TestGetMTLSClientCA(t *testing.T) {
	tests := []struct {
		name           string
		method         string
		serial         string
		authorization  string
		device         *v1alpha1.Device
		caSecret       *corev1.Secret
		expectedStatus int
		expectedBody   string
		validateCA     func(*testing.T, []byte)
	}{
		{
			name:           "reject non-GET requests",
			method:         http.MethodPost,
			serial:         "ABC123",
			authorization:  "Bearer validtoken",
			expectedStatus: http.StatusMethodNotAllowed,
			expectedBody:   "Method not allowed",
		},
		{
			name:           "reject requests without authorization header",
			method:         http.MethodGet,
			serial:         "ABC123",
			expectedStatus: http.StatusUnauthorized,
			expectedBody:   "Unauthorized",
		},
		{
			name:           "reject requests without serial parameter",
			method:         http.MethodGet,
			authorization:  "Bearer validtoken",
			expectedStatus: http.StatusBadRequest,
			expectedBody:   "Serial parameter is required",
		},
		{
			name:           "device not found",
			method:         http.MethodGet,
			serial:         "NONEXISTENT",
			authorization:  "Bearer validtoken",
			expectedStatus: http.StatusInternalServerError,
			expectedBody:   "Failed to find device",
		},
		{
			name:          "no active provisioning found",
			method:        http.MethodGet,
			serial:        "ABC123",
			authorization: "Bearer validtoken",
			device: &v1alpha1.Device{
				Name:      "test-device",
				Namespace: "default",
				Labels:    map[string]string{v1alpha1.DeviceSerialLabel: "ABC123"},
				Status:    v1alpha1.DeviceStatus{SerialNumber: "ABC123"},
			},
			expectedStatus: http.StatusPreconditionFailed,
			expectedBody:   "no active provisioning found",
		},
		{
			name:          "invalid token",
			method:        http.MethodGet,
			serial:        "ABC123",
			authorization: "Bearer wrongtoken",
			device: &v1alpha1.Device{
				Name:      "test-device",
				Namespace: "default",
				Labels:    map[string]string{v1alpha1.DeviceSerialLabel: "ABC123"},
				Status: v1alpha1.DeviceStatus{
					SerialNumber: "ABC123",
					Provisioning: []v1alpha1.ProvisioningInfo{{Token: "validtoken", StartTime: metav1.Now()}},
				},
			},
			expectedStatus: http.StatusUnauthorized,
			expectedBody:   "unauthorized: invalid token",
		},
		{
			name:          "device has no MTLS configuration",
			method:        http.MethodGet,
			serial:        "ABC123",
			authorization: "Bearer validtoken",
			device: &v1alpha1.Device{
				Name:      "test-device",
				Namespace: "default",
				Labels:    map[string]string{v1alpha1.DeviceSerialLabel: "ABC123"},
				Spec: v1alpha1.DeviceSpec{
					Provider: "test-provider",
					Endpoint: v1alpha1.Endpoint{
						Address: "192.168.1.100:22",
					},
				},
				Status: v1alpha1.DeviceStatus{
					SerialNumber: "ABC123",
					Provisioning: []v1alpha1.ProvisioningInfo{{Token: "validtoken", StartTime: metav1.Now()}},
				},
			},
			expectedStatus: http.StatusNotFound,
			expectedBody:   "Device has no TLS configuration",
		},
		{
			name:          "device has no MTLS configured but a CA for server validation",
			method:        http.MethodGet,
			serial:        "ABC123",
			authorization: "Bearer validtoken",
			device: &v1alpha1.Device{
				Name:      "test-device",
				Namespace: "default",
				Labels:    map[string]string{v1alpha1.DeviceSerialLabel: "ABC123"},
				Spec: v1alpha1.DeviceSpec{
					Provider: "test-provider",
					Endpoint: v1alpha1.Endpoint{
						Address: "192.168.1.100:22",
						TLS: &v1alpha1.TLS{
							CA: v1alpha1.SecretKeySelector{
								SecretReference: v1alpha1.SecretReference{
									Name: "operator-ca-secret",
								},
								Key: "ca.crt",
							},
						},
					},
				},
				Status: v1alpha1.DeviceStatus{
					SerialNumber: "ABC123",
					Provisioning: []v1alpha1.ProvisioningInfo{{Token: "validtoken", StartTime: metav1.Now()}},
				},
			},
			expectedStatus: http.StatusNotFound,
			expectedBody:   "Device has no MTLS certificate configured",
		},
		{
			name:          "CA secret not found",
			method:        http.MethodGet,
			serial:        "ABC123",
			authorization: "Bearer validtoken",
			device: &v1alpha1.Device{
				Name:      "test-device",
				Namespace: "default",
				Labels:    map[string]string{v1alpha1.DeviceSerialLabel: "ABC123"},
				Spec: v1alpha1.DeviceSpec{
					Provider: "test-provider",
					Endpoint: v1alpha1.Endpoint{
						Address: "192.168.1.100:22",
						TLS: &v1alpha1.TLS{
							Certificate: &v1alpha1.CertificateSource{
								SecretRef: v1alpha1.SecretReference{
									Name: "device-cert-secret",
								},
							},
						},
					},
				},
				Status: v1alpha1.DeviceStatus{
					SerialNumber: "ABC123",
					Provisioning: []v1alpha1.ProvisioningInfo{{Token: "validtoken", StartTime: metav1.Now()}},
				},
			},
			expectedStatus: http.StatusNotFound,
			expectedBody:   "Failed to get device certificate secret",
		},
		{
			name:          "successfully return MTLS client CA certificate",
			method:        http.MethodGet,
			serial:        "ABC123",
			authorization: "Bearer validtoken",
			device: &v1alpha1.Device{
				Name:      "test-device",
				Namespace: "default",
				Labels:    map[string]string{v1alpha1.DeviceSerialLabel: "ABC123"},
				Spec: v1alpha1.DeviceSpec{
					Provider: "test-provider",
					Endpoint: v1alpha1.Endpoint{
						Address: "192.168.1.100:22",
						TLS: &v1alpha1.TLS{
							Certificate: &v1alpha1.CertificateSource{
								SecretRef: v1alpha1.SecretReference{
									Name: "operator-ca-secret",
								},
							},
						},
					},
				},
				Status: v1alpha1.DeviceStatus{
					SerialNumber: "ABC123",
					Provisioning: []v1alpha1.ProvisioningInfo{{Token: "validtoken", StartTime: metav1.Now()}},
				},
			},
			caSecret: &corev1.Secret{
				Name:      "operator-ca-secret",
				Namespace: "default",
				Type:      corev1.SecretTypeTLS,
				Data: map[string][]byte{
					"tls.crt": []byte("placeholder"),
					"tls.key": []byte("placeholder"),
					"ca.crt":  []byte("-----BEGIN CERTIFICATE-----\noperator-ca-cert\n-----END CERTIFICATE-----"),
				},
			},
			expectedStatus: http.StatusOK,
			validateCA: func(t *testing.T, ca []byte) {
				assert.Equal(t, []byte("-----BEGIN CERTIFICATE-----\noperator-ca-cert\n-----END CERTIFICATE-----"), ca)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url := "/provisioning/mtls-client-ca"
			if tt.serial != "" {
				url += "?serial=" + tt.serial
			}

			req := httptest.NewRequestWithContext(t.Context(), tt.method, url, http.NoBody)
			if tt.authorization != "" {
				req.Header.Set("Authorization", tt.authorization)
			}

			clientBuilder := fake.NewClientBuilder().WithScheme(scheme.Scheme)
			if tt.device != nil {
				clientBuilder.WithObjects(tt.device).WithStatusSubresource(tt.device)
			}
			if tt.caSecret != nil {
				clientBuilder.WithObjects(tt.caSecret)
			}
			k8sClient := clientBuilder.Build()

			server := &HTTPServer{
				Client: k8sClient,
				Logger: klog.NewKlogr(),
			}

			rr := httptest.NewRecorder()
			server.GetMTLSClientCA(rr, req)

			assert.Equal(t, tt.expectedStatus, rr.Code)
			if tt.expectedBody != "" {
				assert.Contains(t, rr.Body.String(), tt.expectedBody)
			}

			if tt.validateCA != nil {
				assert.Equal(t, "application/x-pem-file", rr.Header().Get("Content-Type"))
				tt.validateCA(t, rr.Body.Bytes())
			}
		})
	}
}

func init() {
	utilruntime.Must(v1alpha1.AddToScheme(scheme.Scheme))
	provider.Register("test-provider", func() provider.Provider { return &MockProvider{} })
}

func TestGetDeviceCertificateRejectsCrossNamespaceSecret(t *testing.T) {
	device := testDevice.DeepCopy()
	certificate := &v1alpha1.Certificate{
		Name: "certificate", Namespace: device.Namespace, Spec: v1alpha1.CertificateSpec{
			DeviceRef: v1alpha1.LocalObjectReference{Name: device.Name},
			SecretRef: v1alpha1.SecretReference{Name: "victim-tls", Namespace: "tenant-b"},
		},
	}
	secret := &corev1.Secret{
		Name: "victim-tls", Namespace: "tenant-b", Type: corev1.SecretTypeTLS,
		Data: map[string][]byte{"tls.crt": []byte("victim-certificate"), "tls.key": []byte("victim-private-key")},
	}
	utilruntime.Must(v1alpha1.AddToScheme(scheme.Scheme))
	c := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(device, certificate, secret).
		WithIndex(&v1alpha1.Certificate{}, v1alpha1.DeviceRefIndexKey, func(obj client.Object) []string {
			return []string{obj.(*v1alpha1.Certificate).Spec.DeviceRef.Name}
		}).Build()
	server := &HTTPServer{Client: c, Logger: klog.Background()}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/provisioning/device-certificate?serial=ABC123", http.NoBody)
	req.Header.Set("Authorization", "Bearer validtoken")
	response := httptest.NewRecorder()
	server.GetDeviceCertificate(response, req)
	require.Equal(t, http.StatusInternalServerError, response.Code)
	assert.NotContains(t, response.Body.String(), "victim-private-key")
	assert.NotContains(t, response.Body.String(), "victim-certificate")
}
