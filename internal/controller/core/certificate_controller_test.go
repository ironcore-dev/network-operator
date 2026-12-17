// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/ironcore-dev/network-operator/api/core/v1alpha1"
)

var _ = Describe("Certificate Controller", func() {
	Context("When reconciling a resource", func() {
		var (
			name string
			key  client.ObjectKey
		)

		BeforeEach(func() {
			By("Creating the custom resource for the Kind Device")
			device := &v1alpha1.Device{
				GenerateName: "test-certificate-",
				Namespace:    metav1.NamespaceDefault,
				Spec: v1alpha1.DeviceSpec{
					Endpoint: v1alpha1.Endpoint{
						Address: "192.168.10.2:9339",
					},
					Provider: "test-provider",
				},
			}
			Expect(k8sClient.Create(ctx, device)).To(Succeed())
			name = device.Name
			key = client.ObjectKey{Name: name, Namespace: metav1.NamespaceDefault}

			cert, priv, err := CreateSelfSignedCertificate()
			Expect(err).NotTo(HaveOccurred())

			By("Creating the custom resource for the Kind Secret")
			secret := &corev1.Secret{
				Name:      name,
				Namespace: metav1.NamespaceDefault,
				Data: map[string][]byte{
					corev1.TLSCertKey:       cert,
					corev1.TLSPrivateKeyKey: priv,
				},
				Type: corev1.SecretTypeTLS,
			}
			Expect(k8sClient.Create(ctx, secret)).To(Succeed())

			By("Creating the custom resource for the Kind Certificate")
			certificate := &v1alpha1.Certificate{
				Name:      name,
				Namespace: metav1.NamespaceDefault,
				Spec: v1alpha1.CertificateSpec{
					DeviceRef: v1alpha1.LocalObjectReference{Name: name},
					ID:        "cert1",
					SecretRef: v1alpha1.SecretReference{Name: name},
				},
			}
			Expect(k8sClient.Create(ctx, certificate)).To(Succeed())
		})

		AfterEach(func() {
			By("Cleaning up the Certificate resource")
			certificate := &v1alpha1.Certificate{}
			certificate.Name = name
			certificate.Namespace = metav1.NamespaceDefault
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, certificate))).To(Succeed())

			By("Cleaning up the Secret resource")
			secret := &corev1.Secret{}
			secret.Name = name
			secret.Namespace = metav1.NamespaceDefault
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, secret))).To(Succeed())

			By("Verifying the resource is removed from the provider")
			Eventually(func(g Gomega) {
				g.Expect(testDevices.StateFor(name).Certs.Has("cert1")).To(BeFalse(), "Certificate should be deleted from the provider")
			}).Should(Succeed())

			By("Waiting for the Certificate to be fully deleted")
			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, key, &v1alpha1.Certificate{})
				g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
			}).Should(Succeed())

			By("Cleaning up the Device resource")
			device := &v1alpha1.Device{}
			device.Name = name
			device.Namespace = metav1.NamespaceDefault
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, device))).To(Succeed())
		})

		It("Should successfully reconcile the resource", func() {
			By("Adding a finalizer to the resource")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.Certificate{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				g.Expect(controllerutil.ContainsFinalizer(resource, v1alpha1.FinalizerName)).To(BeTrue())
			}).Should(Succeed())

			By("Adding the device label to the resource")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.Certificate{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				g.Expect(resource.Labels).To(HaveKeyWithValue(v1alpha1.DeviceLabel, name))
			}).Should(Succeed())

			By("Adding the device as a owner reference")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.Certificate{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				g.Expect(resource.OwnerReferences).To(HaveLen(1))
				g.Expect(resource.OwnerReferences[0].Kind).To(Equal("Device"))
				g.Expect(resource.OwnerReferences[0].Name).To(Equal(name))
			}).Should(Succeed())

			By("Updating the resource status")
			Eventually(func(g Gomega) {
				resource := &v1alpha1.Certificate{}
				g.Expect(k8sClient.Get(ctx, key, resource)).To(Succeed())
				g.Expect(resource.Status.Conditions).To(HaveLen(3))
				g.Expect(resource.Status.Conditions[0].Type).To(Equal(v1alpha1.ReadyCondition))
				g.Expect(resource.Status.Conditions[0].Status).To(Equal(metav1.ConditionTrue))
				g.Expect(resource.Status.Conditions[1].Type).To(Equal(v1alpha1.ConfiguredCondition))
				g.Expect(resource.Status.Conditions[1].Status).To(Equal(metav1.ConditionTrue))
				g.Expect(resource.Status.Conditions[2].Type).To(Equal(v1alpha1.PausedCondition))
				g.Expect(resource.Status.Conditions[2].Status).To(Equal(metav1.ConditionFalse))
			}).Should(Succeed())

			By("Ensuring the resource is created in the provider")
			Eventually(func(g Gomega) {
				g.Expect(testDevices.StateFor(name).Certs.Has("cert1")).To(BeTrue(), "Certificate should be present in the provider")
			}).Should(Succeed())
		})

		It("Should apply a changed certificate from the Secret", func() {
			By("Ensuring the initial certificate is applied")
			secret := &corev1.Secret{}
			Expect(k8sClient.Get(ctx, key, secret)).To(Succeed())
			block, _ := pem.Decode(secret.Data[corev1.TLSCertKey])
			Eventually(func(g Gomega) {
				g.Expect(testDevices.StateFor(name).CertLeaves).To(HaveKeyWithValue("cert1", block.Bytes))
			}).Should(Succeed())

			By("Replacing the certificate in the Secret")
			cert, priv, err := CreateSelfSignedCertificate()
			Expect(err).NotTo(HaveOccurred())
			secret.Data[corev1.TLSCertKey] = cert
			secret.Data[corev1.TLSPrivateKeyKey] = priv
			Expect(k8sClient.Update(ctx, secret)).To(Succeed())
			block, _ = pem.Decode(cert)
			Eventually(func(g Gomega) {
				g.Expect(testDevices.StateFor(name).CertLeaves).To(HaveKeyWithValue("cert1", block.Bytes))
			}).Should(Succeed())
		})
	})
})

// CreateSelfSignedCertificate creates a new self-signed certificate
// and returns the PEM encoded certificate and private key.
func CreateSelfSignedCertificate() (cert, priv []byte, err error) {
	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, nil, err
	}

	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			Organization:  []string{"SAP SE"},
			Country:       []string{"DE"},
			Province:      []string{"ST"},
			Locality:      []string{""},
			StreetAddress: []string{"Postplatz 1"},
			PostalCode:    []string{"01067"},
		},
		NotBefore:             time.Now(),
		NotAfter:              time.Now().Add(365 * 24 * time.Hour), // Valid for 1 year
		IsCA:                  true,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
	}

	certDER, err := x509.CreateCertificate(rand.Reader, &template, &template, &privKey.PublicKey, privKey)
	if err != nil {
		return nil, nil, err
	}

	var certBuf bytes.Buffer
	err = pem.Encode(&certBuf, &pem.Block{
		Type:  "CERTIFICATE",
		Bytes: certDER,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to encode certificate: %w", err)
	}

	var privBuf bytes.Buffer
	err = pem.Encode(&privBuf, &pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(privKey),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to encode private key: %w", err)
	}

	return certBuf.Bytes(), privBuf.Bytes(), nil
}
