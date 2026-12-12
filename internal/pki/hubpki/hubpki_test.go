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

package hubpki

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"matrspace.com/matrspace/internal/envtestutil"
	"matrspace.com/matrspace/internal/pki"
)

var pkiNamespaces = []string{pki.NamespacePKI, pki.NamespacePKIServer, pki.NamespacePKIExt,
	pki.NamespaceRegistration, pki.NamespaceGatewayCerts}

// chart 建的命名空间与代码里的名字一致（pki publish 依赖 chart 先建好它们）。
func TestChartCreatesPKINamespaces(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(envtestutil.RootDir(t), "charts", "matrspace", "templates", "namespaces.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, ns := range pkiNamespaces {
		if !strings.Contains(string(data), `"`+ns+`"`) {
			t.Errorf("charts/matrspace/templates/namespaces.yaml does not create %s", ns)
		}
	}
}

func startEnv(t *testing.T) client.Client {
	t.Helper()
	if testing.Short() {
		t.Skip("-short：跳过 envtest 测试")
	}
	env := &envtest.Environment{BinaryAssetsDirectory: envtestutil.Assets(t)}
	cfg, err := env.Start()
	if err != nil {
		t.Fatalf("启动 envtest 失败：%v", err)
	}
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Logf("停止 envtest 失败：%v", err)
		}
	})
	c, err := client.New(cfg, client.Options{Scheme: scheme.Scheme})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func createNamespaces(t *testing.T, c client.Client, names ...string) {
	t.Helper()
	for _, n := range names {
		if err := c.Create(context.Background(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: n}}); err != nil {
			t.Fatal(err)
		}
	}
}

func initDir(t *testing.T, now time.Time) (string, *pki.Material) {
	t.Helper()
	dir := t.TempDir()
	names, err := pki.ParseNames("hub.example.test", "10.0.0.5")
	if err != nil {
		t.Fatal(err)
	}
	reg, err := pki.ParseNames("registry.example.test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pki.Init(dir, pki.InitOptions{Ingress: names, Registry: reg}, now); err != nil {
		t.Fatal(err)
	}
	m, err := pki.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return dir, m
}

// resourceVersions 记下全部发布对象的版本，用来确认失败的发布什么都没写。
func resourceVersions(t *testing.T, c client.Client) map[string]string {
	t.Helper()
	ctx := context.Background()
	out := map[string]string{}
	for _, ns := range pkiNamespaces {
		var secrets corev1.SecretList
		if err := c.List(ctx, &secrets, client.InNamespace(ns)); err != nil {
			t.Fatal(err)
		}
		for _, s := range secrets.Items {
			out["secret/"+ns+"/"+s.Name] = s.ResourceVersion
		}
		var cms corev1.ConfigMapList
		if err := c.List(ctx, &cms, client.InNamespace(ns)); err != nil {
			t.Fatal(err)
		}
		for _, cm := range cms.Items {
			if cm.Name != "kube-root-ca.crt" {
				out["configmap/"+ns+"/"+cm.Name] = cm.ResourceVersion
			}
		}
	}
	return out
}

func TestPublishOnEnvtest(t *testing.T) {
	c := startEnv(t)
	ctx := context.Background()
	now := time.Now()
	dir, m := initDir(t, now)

	// 命名空间还没建：在写入之前报错，一个对象都不写。
	createNamespaces(t, c, pki.NamespacePKI)
	if _, err := Publish(ctx, c, m); err == nil || !strings.Contains(err.Error(), pki.NamespacePKIServer) {
		t.Fatalf("missing namespaces must be reported, got %v", err)
	}
	if rv := resourceVersions(t, c); len(rv) != 0 {
		t.Fatalf("nothing may be written before the namespaces exist, found %v", rv)
	}
	createNamespaces(t, c, pki.NamespacePKIServer, pki.NamespacePKIExt, pki.NamespaceRegistration, pki.NamespaceGatewayCerts)

	results, err := Publish(ctx, c, m)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 8 {
		t.Fatalf("results %v", results)
	}
	for _, r := range results {
		if r.Action != Created {
			t.Errorf("%s", r)
		}
	}

	rootKey, err := os.ReadFile(filepath.Join(dir, pki.RootKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	rootKeyPEM := normalizedKeyPEM(t, rootKey)
	for _, k := range pki.Kinds {
		ns, name := pki.CASecret(k)
		var s corev1.Secret
		if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &s); err != nil {
			t.Fatalf("%s: %v", k, err)
		}
		if s.Type != corev1.SecretTypeTLS || len(s.Data) != 3 {
			t.Errorf("%s/%s: type %q, keys %d", ns, name, s.Type, len(s.Data))
		}
		ca, err := pki.CAFromSecretData(k, s.Data)
		if err != nil {
			t.Fatalf("%s/%s cannot be read back as the %s CA: %v", ns, name, k, err)
		}
		if !ca.Cert.Equal(m.Intermediates[k].Cert) || !ca.Chain[0].Equal(m.Root.Cert) {
			t.Errorf("%s/%s holds the wrong certificates", ns, name)
		}
		if s.Labels["app.kubernetes.io/managed-by"] != "matrctl" || s.Labels["app.kubernetes.io/part-of"] != "matrspace" {
			t.Errorf("%s/%s labels %v", ns, name, s.Labels)
		}
		for key, v := range s.Data {
			if bytes.Contains(v, rootKey) || bytes.Equal(normalizedKeyPEM(t, v), rootKeyPEM) {
				t.Errorf("%s/%s key %s carries the root private key", ns, name, key)
			}
		}
	}
	for name, leaf := range map[string]*pki.Leaf{pki.SecretIngressTLS: m.Ingress, pki.SecretRegistryTLS: m.Registry} {
		var s corev1.Secret
		if err := c.Get(ctx, client.ObjectKey{Namespace: pki.NamespacePKIServer, Name: name}, &s); err != nil {
			t.Fatal(err)
		}
		certs, err := pki.ParseCertsPEM(s.Data[pki.KeyTLSCert])
		if err != nil || s.Type != corev1.SecretTypeTLS || len(certs) != 2 || !certs[0].Equal(leaf.Cert) ||
			!certs[1].Equal(m.Intermediates[pki.KindServer].Cert) {
			t.Errorf("%s: tls.crt must be the leaf followed by the server intermediate", name)
		}
		if !bytes.Equal(s.Data[pki.KeyCACert], pki.EncodeCertsPEM(m.Root.Cert)) {
			t.Errorf("%s: ca.crt is not the root", name)
		}
	}
	root, err := RootCA(ctx, c)
	if err != nil || !root.Equal(m.Root.Cert) {
		t.Fatalf("RootCA: %v", err)
	}
	// 注册控制器读不了 matr-ca-server（带私钥），信任包的 serverIntermediates 从根的 ConfigMap 取。
	var rootCM corev1.ConfigMap
	if err := c.Get(ctx, client.ObjectKey{Namespace: pki.NamespacePKI, Name: pki.ConfigMapRootCA}, &rootCM); err != nil {
		t.Fatal(err)
	}
	serverInts, err := pki.ParseCertsPEM([]byte(rootCM.Data[pki.KeyServerIntermediates]))
	if err != nil || len(serverInts) != 1 || !serverInts[0].Equal(m.Intermediates[pki.KindServer].Cert) {
		t.Fatalf("ConfigMap %s must carry the server intermediate CA: %v", pki.KeyServerIntermediates, err)
	}
	if keys := slices.Sorted(maps.Keys(rootCM.Data)); !slices.Equal(keys, []string{pki.KeyCACert, pki.KeyServerIntermediates}) {
		t.Errorf("ConfigMap keys %v", keys)
	}
	bundle := pki.NewTrustBundle([]*x509.Certificate{root}, serverInts, []*x509.Certificate{m.Intermediates[pki.KindGateway].Cert}, nil)
	bundle.Version = pki.NextTrustBundleVersion(0, now)
	if err := bundle.Validate(); err != nil {
		t.Fatalf("the trust bundle built from the ConfigMap is invalid: %v", err)
	}

	// 再发一次：全部不变。
	results, err = Publish(ctx, c, m)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if r.Action != Unchanged {
			t.Errorf("second publish: %s", r)
		}
	}
	// 只有 ca.crt 的 ConfigMap（本项早先的写法）：publish 补上 server-intermediates.pem，别的不动。
	delete(rootCM.Data, pki.KeyServerIntermediates)
	if err := c.Update(ctx, &rootCM); err != nil {
		t.Fatal(err)
	}
	results, err = Publish(ctx, c, m)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if want := map[bool]Action{true: Updated, false: Unchanged}[r.Name == pki.ConfigMapRootCA]; r.Action != want {
			t.Errorf("publish over a ConfigMap without %s: %s", pki.KeyServerIntermediates, r)
		}
	}

	// 续签入口证书：只更新 matr-ingress-tls。
	res, err := pki.IssueIngress(dir, pki.Names{}, pki.Names{}, now)
	if err != nil {
		t.Fatal(err)
	}
	r, err := PublishIngress(ctx, c, res.Material.Ingress, res.Material.Root.Cert)
	if err != nil || r.Action != Updated {
		t.Fatalf("PublishIngress: %s %v", r, err)
	}
	var ing corev1.Secret
	if err := c.Get(ctx, client.ObjectKey{Namespace: pki.NamespacePKIServer, Name: pki.SecretIngressTLS}, &ing); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(ing.Data[pki.KeyTLSCert], res.Material.Ingress.CertPEM()) {
		t.Fatal("the renewed certificate was not written")
	}
	reg, err := pki.IssueRegistry(dir, pki.Names{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := PublishRegistry(ctx, c, reg.Material.Registry, reg.Material.Root.Cert); err != nil || r.Action != Updated {
		t.Fatalf("PublishRegistry: %s %v", r, err)
	}

	// 另一套 PKI：中间 CA 冲突，什么都不写。
	_, other := initDir(t, now)
	before := resourceVersions(t, c)
	if _, err := Publish(ctx, c, other); !errors.Is(err, ErrConflict) {
		t.Fatalf("publishing a different PKI must conflict, got %v", err)
	}
	if after := resourceVersions(t, c); !maps.Equal(before, after) {
		t.Fatalf("a conflicting publish changed objects: %v → %v", before, after)
	}
	// 另一套 PKI 的入口证书链不到 hub 里的根：单独续签也拒绝（在客户端先核对）。
	if _, err := PublishIngress(ctx, c, other.Ingress, m.Root.Cert); err == nil {
		t.Fatal("an ingress certificate from another PKI must be refused")
	}
	// 续签命令的 --dir 指错、在那里新生成了一套：叶子链得到它自己的根，但不是 hub 的根，拒绝且不写。
	if _, err := PublishIngress(ctx, c, other.Ingress, other.Root.Cert); !errors.Is(err, ErrConflict) ||
		!strings.Contains(err.Error(), "hub's root") {
		t.Fatalf("an ingress certificate chaining to another root must conflict, got %v", err)
	}
	if _, err := PublishRegistry(ctx, c, other.Registry, other.Root.Cert); !errors.Is(err, ErrConflict) {
		t.Fatalf("a registry certificate chaining to another root must conflict, got %v", err)
	}
	// 同一个根、另一个服务端中间 CA（hub 里没有的）签的叶子：也拒绝。
	strayServer, err := pki.IssueIntermediate(m.Root, pki.KindServer, now)
	if err != nil {
		t.Fatal(err)
	}
	strayLeaf, err := pki.IssueLeaf(strayServer, pki.IngressTemplate(pki.NamesOf(m.Ingress.Cert), pki.Names{}), now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := PublishIngress(ctx, c, strayLeaf, m.Root.Cert); !errors.Is(err, ErrConflict) ||
		!strings.Contains(err.Error(), "server intermediate") {
		t.Fatalf("an ingress certificate from a server intermediate the hub does not hold must conflict, got %v", err)
	}
	if after := resourceVersions(t, c); !maps.Equal(before, after) {
		t.Fatalf("a refused renewal changed objects: %v → %v", before, after)
	}

	// 根用同一把私钥重签（决定 K-70）：根的 ConfigMap 与各 Secret 的 ca.crt 更新，中间 CA 不动。
	resigned, err := pki.ResignRoot(m.Root.Cert, m.Root.Key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, pki.RootCertFile), pki.EncodeCertsPEM(resigned), 0o644); err != nil {
		t.Fatal(err)
	}
	m2, err := pki.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	results, err = Publish(ctx, c, m2)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if r.Action != Updated {
			t.Errorf("after re-signing the root every object carries the new ca.crt: %s", r)
		}
	}
	if got, _ := RootCA(ctx, c); !got.Equal(resigned) {
		t.Fatal("ConfigMap still holds the old root certificate")
	}
}

// 已有对象的类型不对（Secret 的 type 不可变）时报冲突，不删不改；还没 publish 时不能单独续签。
func TestPublishRefusesForeignObjects(t *testing.T) {
	c := startEnv(t)
	ctx := context.Background()
	createNamespaces(t, c, pkiNamespaces...)
	_, m := initDir(t, time.Now())

	// hub 里还没有根与服务端中间 CA：单独续签无从核对，报“先 publish”，什么都不写。
	if _, err := PublishIngress(ctx, c, m.Ingress, m.Root.Cert); !errors.Is(err, ErrNotPublished) {
		t.Fatalf("renewing before pki publish must be refused, got %v", err)
	}
	rootOnly := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: pki.NamespacePKI, Name: pki.ConfigMapRootCA},
		Data: map[string]string{pki.KeyCACert: string(pki.EncodeCertsPEM(m.Root.Cert))}}
	if err := c.Create(ctx, rootOnly); err != nil {
		t.Fatal(err)
	}
	if _, err := PublishRegistry(ctx, c, m.Registry, m.Root.Cert); !errors.Is(err, ErrNotPublished) ||
		!strings.Contains(err.Error(), "matr-ca-server") {
		t.Fatalf("renewing without matr-ca-server in the hub must be refused, got %v", err)
	}
	if rv := resourceVersions(t, c); len(rv) != 1 {
		t.Fatalf("a refused renewal must not write: %v", rv)
	}
	if err := c.Delete(ctx, rootOnly); err != nil {
		t.Fatal(err)
	}
	ns, name := pki.CASecret(pki.KindAgent)
	opaque := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name}, Type: corev1.SecretTypeOpaque,
		Data: map[string][]byte{"x": []byte("y")}}
	if err := c.Create(ctx, opaque); err != nil {
		t.Fatal(err)
	}
	if _, err := Publish(ctx, c, m); !errors.Is(err, ErrConflict) {
		t.Fatalf("an Opaque Secret in the way must conflict, got %v", err)
	}
	if rv := resourceVersions(t, c); len(rv) != 1 {
		t.Fatalf("nothing else may be written: %v", rv)
	}
	if err := c.Delete(ctx, opaque); err != nil {
		t.Fatal(err)
	}
	other, err := pki.NewRoot(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: pki.NamespacePKI, Name: pki.ConfigMapRootCA},
		Data: map[string]string{pki.KeyCACert: string(pki.EncodeCertsPEM(other.Cert))}}
	if err := c.Create(ctx, cm); err != nil {
		t.Fatal(err)
	}
	if _, err := Publish(ctx, c, m); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "different root") {
		t.Fatalf("a different root in the hub must conflict, got %v", err)
	}

	missing := *m
	missing.Intermediates = map[pki.Kind]*pki.CA{pki.KindServer: m.Intermediates[pki.KindServer]}
	if _, err := Publish(ctx, c, &missing); err == nil || !strings.Contains(err.Error(), "pki init") {
		t.Fatalf("a directory without all five intermediates must be refused, got %v", err)
	}
}

// normalizedKeyPEM 把 PEM 私钥统一成 PKCS#8 PEM，便于比较同一把私钥的不同编码；不是私钥时返回 nil。
func normalizedKeyPEM(t *testing.T, data []byte) []byte {
	t.Helper()
	k, err := pki.ParseKeyPEM(data)
	if err != nil {
		return nil
	}
	out, err := pki.EncodeKeyPEM(k)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
