/*
Copyright 2026 The MatrSpace Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package registration

import (
	"context"
	"crypto/ecdsa"
	"crypto/x509"
	"errors"
	"slices"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"matrspace.com/matrspace/internal/pki"
	"matrspace.com/matrspace/internal/scheme"
)

func newRotator(t *testing.T, objs ...client.Object) (*GatewayCertRotator, client.Client, *time.Time, *events.FakeRecorder) {
	t.Helper()
	s, err := scheme.New()
	if err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).Build()
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	rec := events.NewFakeRecorder(10)
	g := &GatewayCertRotator{Client: c, APIReader: c, Recorder: rec, Now: func() time.Time { return now }}
	return g, c, &now, rec
}

func tunnelSecret(t *testing.T, c client.Client) *corev1.Secret {
	t.Helper()
	var s corev1.Secret
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: pki.NamespaceGatewayCerts, Name: pki.SecretGatewayTunnelTLS}, &s); err != nil {
		t.Fatal(err)
	}
	return &s
}

func tunnelLeaf(t *testing.T, s *corev1.Secret) *x509.Certificate {
	t.Helper()
	certs, err := pki.ParseCertsPEM(s.Data[pki.KeyTLSCert])
	if err != nil {
		t.Fatal(err)
	}
	return certs[0]
}

// verifyTunnelCert 核对隧道客户端证书：链经网关中间 CA 到根，URI matr:gateway，客户端与服务端认证（K-75），有效 30 天。
func verifyTunnelCert(t *testing.T, s *corev1.Secret, p *testPKI, now time.Time) *x509.Certificate {
	t.Helper()
	if s.Type != corev1.SecretTypeTLS {
		t.Fatalf("type %s", s.Type)
	}
	certs, err := pki.ParseCertsPEM(s.Data[pki.KeyTLSCert])
	if err != nil || len(certs) != 2 || !certs[1].Equal(p.gateway.Cert) {
		t.Fatalf("tls.crt must be the leaf and the gateway intermediate: %d certs, %v", len(certs), err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(p.root.Cert)
	if _, _, err := pki.VerifyMachineChain(certs, []*x509.Certificate{p.gateway.Cert}, roots, now, pki.KindGateway); err != nil {
		t.Fatalf("VerifyMachineChain: %v", err)
	}
	leaf := certs[0]
	if !slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageServerAuth) {
		t.Fatal("tunnel certificate lacks server authentication (peer mutual TLS, K-75)")
	}
	if !leaf.NotAfter.Equal(now.Add(pki.GatewayTunnelValidity)) {
		t.Fatalf("NotAfter %s, want now + 30d", leaf.NotAfter)
	}
	if roots, _ := pki.ParseCertsPEM(s.Data[pki.KeyCACert]); len(roots) != 1 || !roots[0].Equal(p.root.Cert) {
		t.Fatal("ca.crt is not the platform root")
	}
	assess := assessTunnelCert(s, p.gateway, now)
	if !assess.usable {
		t.Fatalf("the issued certificate is not usable: %s", assess.problem)
	}
	return leaf
}

func TestGatewayCertIssueAndRenew(t *testing.T) {
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	p := newTestPKI(t, now)
	g, c, clock, rec := newRotator(t, caSecret(t, p.gateway))
	ctx := context.Background()

	next, err := g.Rotate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	first := verifyTunnelCert(t, tunnelSecret(t, c), p, now)
	if half := first.NotBefore.Add(first.NotAfter.Sub(first.NotBefore) / 2).Sub(now); next != half {
		t.Fatalf("next check in %s, want the half-life point in %s", next, half)
	}

	// 未过半：不换，下次检查在过半点。
	*clock = now.Add(10 * 24 * time.Hour)
	next, err = g.Rotate(ctx)
	if err != nil || !tunnelLeaf(t, tunnelSecret(t, c)).Equal(first) {
		t.Fatalf("renewed before half of the lifetime: %v", err)
	}
	if next <= 0 || next > 6*24*time.Hour {
		t.Fatalf("next check in %s", next)
	}

	// 过半：换一张新私钥的证书。
	*clock = now.Add(16 * 24 * time.Hour)
	if _, err := g.Rotate(ctx); err != nil {
		t.Fatal(err)
	}
	s := tunnelSecret(t, c)
	second := verifyTunnelCert(t, s, p, *clock)
	if second.Equal(first) || second.PublicKey.(*ecdsa.PublicKey).Equal(first.PublicKey) {
		t.Fatal("renewal did not issue a new certificate with a new key")
	}
	select {
	case ev := <-rec.Events:
		t.Fatalf("unexpected event %q", ev)
	default:
	}
}

func TestGatewayCertReplacesForeignCertificate(t *testing.T) {
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	p := newTestPKI(t, now)
	other := newTestPKI(t, now)
	foreign, err := pki.IssueLeaf(other.gateway, pki.GatewayTunnelTemplate(), now)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := pki.LeafSecretData(foreign, other.root.Cert)
	existing := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: pki.NamespaceGatewayCerts, Name: pki.SecretGatewayTunnelTLS},
		Type:       corev1.SecretTypeTLS, Data: data,
	}
	g, c, _, _ := newRotator(t, caSecret(t, p.gateway), existing)
	if _, err := g.Rotate(context.Background()); err != nil {
		t.Fatal(err)
	}
	verifyTunnelCert(t, tunnelSecret(t, c), p, now)

	// 私钥与证书对不上也换。
	s := tunnelSecret(t, c)
	key, _ := pki.EncodeKeyPEM(newKey(t))
	s.Data[pki.KeyTLSKey] = key
	if err := c.Update(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if st := assessTunnelCert(s, p.gateway, now); st.usable {
		t.Fatal("a mismatched key pair is usable")
	}
	if _, err := g.Rotate(context.Background()); err != nil {
		t.Fatal(err)
	}
	verifyTunnelCert(t, tunnelSecret(t, c), p, now)
}

func TestGatewayCertFailures(t *testing.T) {
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	p := newTestPKI(t, now)

	g, _, _, _ := newRotator(t)
	if _, err := g.Rotate(context.Background()); !errors.Is(err, errCANotPublished) {
		t.Fatalf("without the gateway CA: %v, want errCANotPublished", err)
	}

	wrongType := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: pki.NamespaceGatewayCerts, Name: pki.SecretGatewayTunnelTLS},
		Type:       corev1.SecretTypeOpaque,
	}
	g, _, _, _ = newRotator(t, caSecret(t, p.gateway), wrongType)
	if _, err := g.Rotate(context.Background()); err == nil {
		t.Fatal("rotated over a secret of the wrong type")
	}

	// 剩不足三分之一而换不成（网关中间 CA 被删）：Warning 事件。
	good, err := pki.IssueLeaf(p.gateway, pki.GatewayTunnelTemplate(), now)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := pki.LeafSecretData(good, p.root.Cert)
	existing := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: pki.NamespaceGatewayCerts, Name: pki.SecretGatewayTunnelTLS},
		Type:       corev1.SecretTypeTLS, Data: data,
	}
	gwCA := caSecret(t, p.gateway)
	g, c, clock, rec := newRotator(t, gwCA, existing)
	// 换不成：网关中间 CA 的 Secret 被改坏。过半但未到告警线时不告警，过了告警线告警。
	broken := gwCA.DeepCopy()
	broken.Data[pki.KeyTLSKey] = []byte("broken")
	if err := c.Update(context.Background(), broken); err != nil {
		t.Fatal(err)
	}
	*clock = now.Add(16 * 24 * time.Hour)
	if _, err := g.Rotate(context.Background()); err == nil {
		t.Fatal("rotation with a broken CA succeeded")
	}
	select {
	case ev := <-rec.Events:
		t.Fatalf("warned before the warning line: %s", ev)
	default:
	}
	*clock = now.Add(21 * 24 * time.Hour)
	if _, err := g.Rotate(context.Background()); err == nil {
		t.Fatal("rotation with a broken CA succeeded")
	}
	expectEvent(t, rec, EventTunnelCertNotRenewed)
}
