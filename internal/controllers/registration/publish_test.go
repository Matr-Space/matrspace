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
	"errors"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"matrspace.com/matrspace/internal/pki"
	"matrspace.com/matrspace/internal/scheme"
)

func newPublisher(t *testing.T, objs ...client.Object) (*PKIPublisher, client.Client, *time.Time) {
	t.Helper()
	s, err := scheme.New()
	if err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).Build()
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	p := &PKIPublisher{Client: c, APIReader: c, Namespace: testPlatformNS, Now: func() time.Time { return now }}
	return p, c, &now
}

func readPublic(t *testing.T, c client.Client) (*corev1.ConfigMap, *pki.TrustBundle) {
	t.Helper()
	var cm corev1.ConfigMap
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: testPlatformNS, Name: pki.ConfigMapPKIPublic}, &cm); err != nil {
		t.Fatal(err)
	}
	b, err := pki.ParseTrustBundle([]byte(cm.Data[pki.KeyTrustBundle]))
	if err != nil {
		t.Fatal(err)
	}
	return &cm, b
}

func TestPublishContent(t *testing.T) {
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	p := newTestPKI(t, now)
	pub, c, _ := newPublisher(t, p.rootConfigMap(), caSecret(t, p.agent), caSecret(t, p.gateway), caSecret(t, p.host))
	version, changed, err := pub.Publish(context.Background())
	if err != nil || !changed {
		t.Fatalf("Publish = %d, %v, %v", version, changed, err)
	}
	cm, b := readPublic(t, c)
	if b.Version != now.UnixMilli() || version != b.Version {
		t.Fatalf("version %d (returned %d), want the publication time in ms %d", b.Version, version, now.UnixMilli())
	}
	certs, err := b.Certs()
	if err != nil {
		t.Fatal(err)
	}
	if len(certs.PlatformRoots) != 1 || !certs.PlatformRoots[0].Equal(p.root.Cert) ||
		len(certs.IngressAnchors) != 1 || !certs.IngressAnchors[0].Equal(p.root.Cert) ||
		len(certs.ServerIntermediates) != 1 || !certs.ServerIntermediates[0].Equal(p.server.Cert) ||
		len(certs.GatewayIntermediates) != 1 || !certs.GatewayIntermediates[0].Equal(p.gateway.Cert) {
		t.Fatalf("trust bundle content is wrong: %+v", b)
	}
	if fp := pki.SPKIFingerprint(p.root.Cert); func() error { _, err := b.IngressAnchorByFingerprint(fp); return err }() != nil {
		t.Fatal("the ingress anchor cannot be found by the root fingerprint")
	}
	for key, want := range map[string]string{
		pki.KeyAgentIntermediates: string(pki.EncodeCertsPEM(p.agent.Cert)),
		pki.KeyHostIntermediates:  string(pki.EncodeCertsPEM(p.host.Cert)),
		pki.KeyRootPEM:            string(pki.EncodeCertsPEM(p.root.Cert)),
	} {
		if cm.Data[key] != want {
			t.Errorf("%s does not hold the expected certificate", key)
		}
	}
	// 公开材料里不能有私钥。
	for k, v := range cm.Data {
		if contains(v, "PRIVATE KEY") {
			t.Fatalf("%s holds a private key", k)
		}
	}
	if cm.Labels["app.kubernetes.io/part-of"] != "matrspace" {
		t.Fatalf("labels = %v", cm.Labels)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// 版本单调：内容不变不升；内容变了升到 max(旧 + 1, 毫秒时间戳)，时钟回拨、ConfigMap 被删或被改成低版本也不倒退。
func TestPublishVersionMonotonic(t *testing.T) {
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	p := newTestPKI(t, now)
	gw := caSecret(t, p.gateway)
	pub, c, clock := newPublisher(t, p.rootConfigMap(), caSecret(t, p.agent), gw)
	ctx := context.Background()
	v1, _, err := pub.Publish(ctx)
	if err != nil {
		t.Fatal(err)
	}

	*clock = clock.Add(time.Hour)
	if v, changed, err := pub.Publish(ctx); err != nil || changed || v != v1 {
		t.Fatalf("unchanged content: Publish = %d, %v, %v; want %d unchanged", v, changed, err, v1)
	}

	// 新的网关中间 CA（v0.6 的换发会这样）：内容变了，版本升。
	newGW, err := pki.IssueIntermediate(p.root, pki.KindGateway, now)
	if err != nil {
		t.Fatal(err)
	}
	gw.Data = caSecret(t, newGW).Data
	if err := c.Update(ctx, gw); err != nil {
		t.Fatal(err)
	}
	v2, changed, err := pub.Publish(ctx)
	if err != nil || !changed || v2 <= v1 || v2 != clock.UnixMilli() {
		t.Fatalf("changed content: Publish = %d, %v, %v; want %d", v2, changed, err, clock.UnixMilli())
	}

	// 主机中间 CA 出现：内容变了；时钟回拨一天，版本仍取旧 + 1。
	if err := c.Create(ctx, caSecret(t, p.host)); err != nil {
		t.Fatal(err)
	}
	*clock = clock.Add(-24 * time.Hour)
	v3, changed, err := pub.Publish(ctx)
	if err != nil || !changed || v3 != v2+1 {
		t.Fatalf("clock moved back: Publish = %d, %v, %v; want %d", v3, changed, err, v2+1)
	}

	// ConfigMap 被删：重新发布的版本仍高于发布过的。
	cm, _ := readPublic(t, c)
	if err := c.Delete(ctx, cm); err != nil {
		t.Fatal(err)
	}
	v4, changed, err := pub.Publish(ctx)
	if err != nil || !changed || v4 <= v3 {
		t.Fatalf("after deletion: Publish = %d, %v, %v; want > %d", v4, changed, err, v3)
	}

	// 有人把信任包改坏：重新发布，版本仍然更高。
	cm, _ = readPublic(t, c)
	cm.Data[pki.KeyTrustBundle] = `{"version":1}`
	if err := c.Update(ctx, cm); err != nil {
		t.Fatal(err)
	}
	v5, changed, err := pub.Publish(ctx)
	if err != nil || !changed || v5 <= v4 {
		t.Fatalf("after corruption: Publish = %d, %v, %v; want > %d", v5, changed, err, v4)
	}

	// 新进程（没有内存里的版本）见到被改低的版本号与相同的内容：不升，也不把版本写低。
	fresh := &PKIPublisher{Client: c, APIReader: c, Namespace: testPlatformNS, Now: func() time.Time { return *clock }}
	if v, changed, err := fresh.Publish(ctx); err != nil || changed || v != v5 {
		t.Fatalf("fresh publisher: Publish = %d, %v, %v; want %d unchanged", v, changed, err, v5)
	}
}

func TestPublishRequiresPKI(t *testing.T) {
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	p := newTestPKI(t, now)
	for name, objs := range map[string][]client.Object{
		"nothing":         nil,
		"no root":         {caSecret(t, p.agent), caSecret(t, p.gateway)},
		"no agent CA":     {p.rootConfigMap(), caSecret(t, p.gateway)},
		"no gateway CA":   {p.rootConfigMap(), caSecret(t, p.agent)},
		"empty server CA": {func() client.Object { cm := p.rootConfigMap(); delete(cm.Data, pki.KeyServerIntermediates); return cm }(), caSecret(t, p.agent), caSecret(t, p.gateway)},
	} {
		pub, _, _ := newPublisher(t, objs...)
		_, _, err := pub.Publish(context.Background())
		if err == nil {
			t.Errorf("%s: Publish succeeded", name)
		}
		if name != "empty server CA" && !errors.Is(err, errPKINotPublished) {
			t.Errorf("%s: error %v is not errPKINotPublished", name, err)
		}
	}
	// 另一个根签的中间 CA 不被发布。
	other := newTestPKI(t, now)
	pub, _, _ := newPublisher(t, p.rootConfigMap(), caSecret(t, other.agent), caSecret(t, p.gateway))
	if _, _, err := pub.Publish(context.Background()); err == nil {
		t.Error("published an agent intermediate CA signed by another root")
	}
}
