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

package main

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"maps"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"matrspace.com/matrspace/internal/envtestutil"
	"matrspace.com/matrspace/internal/pki"
)

// runOK 执行 matrctl，要求以 0 退出，返回标准输出。
func runOK(t *testing.T, args ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := run(args, &stdout, &stderr); code != exitOK {
		t.Fatalf("%v 的退出码是 %d，stderr：%s", args, code, stderr.String())
	}
	return stdout.String()
}

// runOKStderr 同 runOK，另返回标准错误。
func runOKStderr(t *testing.T, args ...string) (string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := run(args, &stdout, &stderr); code != exitOK {
		t.Fatalf("%v 的退出码是 %d，stderr：%s", args, code, stderr.String())
	}
	return stdout.String(), stderr.String()
}

// readArchive 读出一个 PKI 归档的成员。
func readArchive(t *testing.T, path string) map[string][]byte {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	out := map[string][]byte{}
	tr := tar.NewReader(f)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		out[hdr.Name] = data
	}
}

// onlyArchive 返回 dir 里唯一的 PKI 归档。
func onlyArchive(t *testing.T, dir string) string {
	t.Helper()
	archives, _ := filepath.Glob(filepath.Join(dir, "pki-archive-*.tar"))
	if len(archives) != 1 {
		t.Fatalf("%s 里应恰有一个归档：%v", dir, archives)
	}
	return archives[0]
}

// runFail 执行 matrctl，要求以 exitError 退出，返回标准错误。
func runFail(t *testing.T, args ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := run(args, &stdout, &stderr); code != exitError {
		t.Fatalf("%v 的退出码应为 %d，得到 %d（stdout：%s）", args, exitError, code, stdout.String())
	}
	return stderr.String()
}

func readFile(t *testing.T, dir, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// verifyServerCert 像 kubectl create secret tls 那样读入证书与私钥，再像 curl --cacert ca.crt 那样验证每个名字：
// 只信任 ca.crt，中间 CA 取自证书文件里随附的那张。
func verifyServerCert(t *testing.T, dir, certFile, keyFile string, names ...string) {
	t.Helper()
	pair, err := tls.LoadX509KeyPair(filepath.Join(dir, certFile), filepath.Join(dir, keyFile))
	if err != nil {
		t.Fatalf("%s/%s 读不进来：%v", certFile, keyFile, err)
	}
	if len(pair.Certificate) != 2 {
		t.Fatalf("%s 应是叶子加服务端中间 CA，有 %d 张", certFile, len(pair.Certificate))
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	inter, err := x509.ParseCertificate(pair.Certificate[1])
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(readFile(t, dir, pki.RootCertFile)) {
		t.Fatal("ca.crt 里没有证书")
	}
	ints := x509.NewCertPool()
	ints.AddCert(inter)
	for _, n := range names {
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: ints, DNSName: n}); err != nil {
			t.Errorf("%s 对 %s 验不过：%v", certFile, n, err)
		}
	}
}

// writeAlphaPKI 照 v0.3.0-alpha.1 的 matrctl pki ingress-cert 写一个目录：路径长度 0 的根，根直接签的入口证书。
func writeAlphaPKI(t *testing.T, dir string, dns ...string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	gen := func() *ecdsa.PrivateKey {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	rootKey, leafKey := gen(), gen()
	rootTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "MatrSpace root CA", Organization: []string{"MatrSpace"}},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(10 * 365 * 24 * time.Hour),
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign, BasicConstraintsValid: true, IsCA: true, MaxPathLenZero: true,
	}
	rootDER, err := x509.CreateCertificate(rand.Reader, rootTmpl, rootTmpl, rootKey.Public(), rootKey)
	if err != nil {
		t.Fatal(err)
	}
	root, _ := x509.ParseCertificate(rootDER)
	leafDER, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "matr-apiserver"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(365 * 24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, DNSNames: dns,
	}, root, leafKey.Public(), rootKey)
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, typ string, der []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rk, _ := x509.MarshalECPrivateKey(rootKey)
	lk, _ := x509.MarshalECPrivateKey(leafKey)
	write(pki.RootCertFile, "CERTIFICATE", rootDER)
	write(pki.RootKeyFile, "EC PRIVATE KEY", rk)
	write(pki.IngressCertFile, "CERTIFICATE", leafDER)
	write(pki.IngressKeyFile, "EC PRIVATE KEY", lk)
}

// install.sh（v0.3.0-alpha.1）的原样调用：参数与产物的文件名不变，入口证书改由服务端中间 CA 签发，
// curl --cacert ca.crt 照样验得过；再跑一次根与中间 CA 不变、入口证书换新。
func TestPKIIngressCertInstallShInvocation(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pki")
	args := []string{"pki", "ingress-cert", "--out", dir,
		"--dns=localhost", "--dns=matr-apiserver.matr-platform.svc", "--ip=127.0.0.1", "--ip=10.0.0.5", "--dns=node-1", "--ip=10.0.0.5"}
	out := runOK(t, args...)
	for _, want := range []string{"根 CA：" + dir + "/ca.crt", "入口证书：" + dir + "/tls.crt", "SPKI 指纹：sha256:"} {
		if !strings.Contains(out, want) {
			t.Errorf("输出缺少 %q：%s", want, out)
		}
	}
	verifyServerCert(t, dir, pki.IngressCertFile, pki.IngressKeyFile, "localhost", "matr-apiserver.matr-platform.svc", "127.0.0.1", "10.0.0.5", "node-1")
	ca1, crt1 := readFile(t, dir, pki.RootCertFile), readFile(t, dir, pki.IngressCertFile)
	runOK(t, args...)
	if !bytes.Equal(ca1, readFile(t, dir, pki.RootCertFile)) {
		t.Error("重跑不应换根")
	}
	if bytes.Equal(crt1, readFile(t, dir, pki.IngressCertFile)) {
		t.Error("ingress-cert 是续签命令，入口证书应换新")
	}
	verifyServerCert(t, dir, pki.IngressCertFile, pki.IngressKeyFile, "node-1")

	// 认证源的主机名进入口证书；不给名字时沿用现有的。
	runOK(t, "pki", "ingress-cert", "--dir", dir, "--dns", "hub.example.test", "--auth-dns", "auth.example.test")
	verifyServerCert(t, dir, pki.IngressCertFile, pki.IngressKeyFile, "hub.example.test", "auth.example.test")
	runOK(t, "pki", "ingress-cert", "--dir", dir)
	verifyServerCert(t, dir, pki.IngressCertFile, pki.IngressKeyFile, "hub.example.test", "auth.example.test")

	if msg := runFail(t, "pki", "ingress-cert", "--dir", filepath.Join(t.TempDir(), "empty")); !strings.Contains(msg, "no DNS name or IP") {
		t.Errorf("空目录又不给名字应报错：%s", msg)
	}
	// install.sh 只按“全是数字和点”区分 IP，IPv6 地址落到 --dns 里：按 IP 收下；空值跳过。
	runOK(t, "pki", "ingress-cert", "--out", dir, "--dns=hub.example.test", "--dns=fd00::5", "--dns=", "--ip=[fd00::6]")
	m, err := pki.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := pki.NamesOf(m.Ingress.Cert); len(got.DNS) != 1 || len(got.IPs) != 2 {
		t.Errorf("主体备用名 %s", got)
	}
	if msg := runFail(t, "pki", "ingress-cert", "--out", dir, "--ip", "hub.example.test"); !strings.Contains(msg, "不是 IP 地址") {
		t.Errorf("--ip 给了主机名应报错：%s", msg)
	}
	if msg := runFail(t, "pki", "ingress-cert", "--out", dir, "--dir", dir+"x", "--dns", "a.test"); !strings.Contains(msg, "--dir 与 --out") {
		t.Errorf("--dir 与 --out 不一致应报错：%s", msg)
	}
}

// 在 alpha.1 装过的主机上重跑 install.sh：根用同一把私钥重签（指纹不变），提示重新导入。
func TestPKIIngressCertUpgradesAlphaDirectory(t *testing.T) {
	dir := t.TempDir()
	writeAlphaPKI(t, dir, "localhost", "hub.example.test")
	oldFP := strings.TrimSpace(runOK(t, "pki", "fingerprint", "--cert", filepath.Join(dir, pki.RootCertFile)))
	if fp := strings.TrimSpace(runOK(t, "pki", "fingerprint", "--dir", dir)); fp != oldFP {
		t.Fatalf("--dir 与 --cert 的指纹不同：%s、%s", fp, oldFP)
	}
	archive := filepath.Join(t.TempDir(), "archive")
	out := runOK(t, "pki", "ingress-cert", "--out", dir, "--dns=localhost", "--dns=hub.example.test", "--archive-dir", archive)
	if !strings.Contains(out, "已用同一私钥重签") || !strings.Contains(out, "重新导入") {
		t.Fatalf("应提示根已重签、要重新导入：%s", out)
	}
	if fp := strings.TrimSpace(runOK(t, "pki", "fingerprint", "--dir", dir)); fp != oldFP {
		t.Fatalf("重签之后指纹变了：%s → %s", oldFP, fp)
	}
	verifyServerCert(t, dir, pki.IngressCertFile, pki.IngressKeyFile, "localhost", "hub.example.test")

	// 重签的根与新建的服务端中间 CA 都进归档（RFC 0002 §4.7）；服务端证书不进。
	members := readArchive(t, onlyArchive(t, archive))
	for _, f := range []string{pki.RootCertFile, pki.RootKeyFile, pki.IntermediateCertFile(pki.KindServer), pki.IntermediateKeyFile(pki.KindServer)} {
		if !bytes.Equal(members[f], readFile(t, dir, f)) {
			t.Errorf("归档里的 %s 与目录里的不同", f)
		}
	}
	if len(members) != 4 {
		t.Errorf("归档应只有根与服务端中间 CA，有 %d 个成员", len(members))
	}
	// 再续签一次：根与中间 CA 没变，不另写归档。
	if out := runOK(t, "pki", "ingress-cert", "--out", dir, "--archive-dir", archive); !strings.Contains(out, "未另写") {
		t.Errorf("内容没变不应另写归档：%s", out)
	}
	onlyArchive(t, archive)

	// alpha.1 的 install.sh 不带 --archive-dir：照常升级，在标准错误上提醒没有归档。
	plain := t.TempDir()
	writeAlphaPKI(t, plain, "localhost")
	if _, stderr := runOKStderr(t, "pki", "ingress-cert", "--out", plain, "--dns=localhost"); !strings.Contains(stderr, "--archive-dir") {
		t.Errorf("改了根与中间 CA 却没写归档时应提醒：%s", stderr)
	}
	if _, stderr := runOKStderr(t, "pki", "ingress-cert", "--out", plain); stderr != "" {
		t.Errorf("根与中间 CA 没变时不提醒：%s", stderr)
	}
}

func TestPKIInitCommand(t *testing.T) {
	dir, archive := t.TempDir(), filepath.Join(t.TempDir(), "archive")
	args := []string{"pki", "init", "--dir", dir, "--archive-dir", archive,
		"--ingress-dns", "hub.example.test", "--ingress-ip", "10.0.0.5", "--auth-dns", "auth.example.test",
		"--registry-dns", "registry.example.test", "--registry-ip", "10.0.0.5"}
	out := runOK(t, args...)
	for _, k := range pki.Kinds {
		if !strings.Contains(out, string(k)+" 中间 CA："+dir+"/"+pki.IntermediateCertFile(k)+"（新建）") {
			t.Errorf("输出缺少 %s 中间 CA：%s", k, out)
		}
	}
	if !strings.Contains(out, "PKI 归档："+archive+"/pki-archive-") {
		t.Errorf("应写归档：%s", out)
	}
	verifyServerCert(t, dir, pki.IngressCertFile, pki.IngressKeyFile, "hub.example.test", "10.0.0.5", "auth.example.test")
	verifyServerCert(t, dir, pki.RegistryCertFile, pki.RegistryKeyFile, "registry.example.test", "10.0.0.5")

	before := map[string][]byte{}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		before[e.Name()] = readFile(t, dir, e.Name())
	}
	out = runOK(t, args...)
	if strings.Contains(out, "新建") || strings.Contains(out, "重签") || !strings.Contains(out, "未另写") {
		t.Fatalf("第二次应全部未变、不另写归档：%s", out)
	}
	for name, data := range before {
		if !bytes.Equal(data, readFile(t, dir, name)) {
			t.Errorf("%s 变了", name)
		}
	}
	if archives, _ := filepath.Glob(filepath.Join(archive, "pki-archive-*.tar")); len(archives) != 1 {
		t.Errorf("归档 %v", archives)
	}

	if fp := strings.TrimSpace(runOK(t, "pki", "fingerprint", "--dir", dir)); !strings.HasPrefix(fp, "sha256:") || len(fp) != 71 {
		t.Errorf("指纹 %q", fp)
	}
	if msg := runFail(t, "pki", "fingerprint", "--dir", dir, "--cert", filepath.Join(dir, "ca.crt")); !strings.Contains(msg, "只能给一个") {
		t.Errorf("两个来源应报错：%s", msg)
	}
	if msg := runFail(t, "pki", "init", "--dir", dir, "--ingress-dns", "https://hub.example.test"); !strings.Contains(msg, "不是 DNS 名") {
		t.Errorf("URL 当主机名应报错：%s", msg)
	}
}

func TestPKIRegistryCertCommand(t *testing.T) {
	dir := t.TempDir()
	// 供应链规格 §12.3 的调用形状。
	runOK(t, "pki", "registry-cert", "--out", dir, "--dns", "registry.example.test", "--ip", "10.0.0.6", "--dns", "localhost", "--ip", "127.0.0.1")
	verifyServerCert(t, dir, pki.RegistryCertFile, pki.RegistryKeyFile, "registry.example.test", "10.0.0.6", "localhost", "127.0.0.1")
	if _, err := os.Stat(filepath.Join(dir, pki.IngressCertFile)); err == nil {
		t.Error("registry-cert 不签入口证书")
	}
	archive := t.TempDir()
	runOK(t, "pki", "registry-cert", "--out", dir, "--archive-dir", archive)
	if members := readArchive(t, onlyArchive(t, archive)); !bytes.Equal(members[pki.IntermediateKeyFile(pki.KindServer)], readFile(t, dir, pki.IntermediateKeyFile(pki.KindServer))) {
		t.Error("registry-cert 的归档应含服务端中间 CA 的私钥")
	}
}

func TestPKIImportCommand(t *testing.T) {
	userDir := t.TempDir()
	root, err := pki.NewRoot(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	keyPEM, err := pki.EncodeKeyPEM(root.Key)
	if err != nil {
		t.Fatal(err)
	}
	certFile, keyFile := filepath.Join(userDir, "root.crt"), filepath.Join(userDir, "root.key")
	if err := os.WriteFile(certFile, pki.EncodeCertsPEM(root.Cert), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	dir, archive := filepath.Join(t.TempDir(), "matrspace-pki"), t.TempDir()
	// 根私钥只从内存写进归档，不经 $TMPDIR 落盘（进程被杀时不会在那里留下明文根私钥）：临时目录不可写也照常归档。
	tmp := t.TempDir()
	if err := os.Chmod(tmp, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", tmp)
	out := runOK(t, "pki", "import", "--root-cert", certFile, "--root-key", keyFile, "--dir", dir, "--archive-dir", archive,
		"--ingress-dns", "hub.example.test", "--auth-dns", "auth.example.test")
	if !strings.Contains(out, "离线保管") || !strings.Contains(out, "pki publish") {
		t.Errorf("输出应说明根私钥不在目录里、下一步 publish：%s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, pki.RootKeyFile)); err == nil {
		t.Fatal("import 不应把根私钥写进目录")
	}
	verifyServerCert(t, dir, pki.IngressCertFile, pki.IngressKeyFile, "hub.example.test", "auth.example.test")
	if fp := strings.TrimSpace(runOK(t, "pki", "fingerprint", "--dir", dir)); fp != pki.SPKIFingerprint(root.Cert) {
		t.Errorf("指纹 %s，应为用户根的 %s", fp, pki.SPKIFingerprint(root.Cert))
	}
	// 归档里有根私钥（RFC 0002 §4.7：归档含根与五个中间 CA）。
	archives, _ := filepath.Glob(filepath.Join(archive, "pki-archive-*.tar"))
	if len(archives) != 1 {
		t.Fatalf("归档 %v", archives)
	}
	if !bytes.Equal(readArchive(t, archives[0])[pki.RootKeyFile], keyPEM) {
		t.Error("import 的归档应含根私钥")
	}
	if entries, _ := os.ReadDir(tmp); len(entries) != 0 {
		t.Errorf("import 不应在临时目录里写文件：%v", entries)
	}
	if msg := runFail(t, "pki", "import", "--dir", dir); !strings.Contains(msg, "--root-cert") {
		t.Errorf("缺参数应报错：%s", msg)
	}
}

// pki publish、fingerprint --kubeconfig 与续签命令的 --kubeconfig，对 envtest 起的 apiserver 执行。
func TestPKIPublishCommandOnEnvtest(t *testing.T) {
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
	kubeconfig := writeKubeconfig(t, cfg)
	c, err := client.New(cfg, client.Options{Scheme: scheme.Scheme})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	dir := t.TempDir()
	runOK(t, "pki", "init", "--dir", dir, "--ingress-ip", "10.0.0.5", "--registry-ip", "10.0.0.5")
	if msg := runFail(t, "pki", "publish", "--dir", dir); !strings.Contains(msg, "--kubeconfig") {
		t.Errorf("publish 不给 --kubeconfig 应报错：%s", msg)
	}
	if msg := runFail(t, "pki", "publish", "--kubeconfig", kubeconfig, "--dir", dir); !strings.Contains(msg, "do not exist") {
		t.Errorf("命名空间不存在应报错：%s", msg)
	}
	for _, ns := range []string{pki.NamespacePKI, pki.NamespacePKIServer, pki.NamespacePKIExt, pki.NamespaceRegistration, pki.NamespaceGatewayCerts} {
		if err := c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}); err != nil {
			t.Fatal(err)
		}
	}
	out := runOK(t, "pki", "publish", "--kubeconfig", kubeconfig, "--dir", dir)
	want := []string{
		"Secret matr-pki-server/matr-ca-server：已创建", "Secret matr-pki/matr-ca-agent：已创建", "Secret matr-pki/matr-ca-host：已创建",
		"Secret matr-pki/matr-ca-gateway：已创建", "Secret matr-pki-ext/matr-ca-ext：已创建",
		"Secret matr-pki-server/matr-ingress-tls：已创建", "Secret matr-pki-server/matr-registry-tls：已创建",
		"ConfigMap matr-pki/matr-root-ca：已创建",
	}
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("输出缺少 %q：%s", w, out)
		}
	}
	for _, k := range pki.Kinds {
		ns, name := pki.CASecret(k)
		var s corev1.Secret
		if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &s); err != nil {
			t.Fatal(err)
		}
		if s.Type != corev1.SecretTypeTLS {
			t.Errorf("%s/%s 的类型 %q", ns, name, s.Type)
		}
	}
	if out := runOK(t, "pki", "publish", "--kubeconfig", kubeconfig, "--dir", dir); strings.Contains(out, "已创建") || strings.Contains(out, "已更新") {
		t.Errorf("第二次 publish 应全部未变：%s", out)
	}

	fpDir := runOK(t, "pki", "fingerprint", "--dir", dir)
	if fpHub := runOK(t, "pki", "fingerprint", "--kubeconfig", kubeconfig); fpHub != fpDir {
		t.Errorf("hub 里的指纹 %s 与目录里的 %s 不同", fpHub, fpDir)
	}

	out = runOK(t, "pki", "ingress-cert", "--out", dir, "--kubeconfig", kubeconfig)
	if !strings.Contains(out, "Secret matr-pki-server/matr-ingress-tls：已更新") {
		t.Errorf("续签应更新 hub 里的入口证书：%s", out)
	}
	var ing corev1.Secret
	if err := c.Get(ctx, client.ObjectKey{Namespace: pki.NamespacePKIServer, Name: pki.SecretIngressTLS}, &ing); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(ing.Data[pki.KeyTLSCert], readFile(t, dir, pki.IngressCertFile)) {
		t.Error("hub 里的入口证书与目录里的不同")
	}
	out = runOK(t, "pki", "registry-cert", "--out", dir, "--kubeconfig", kubeconfig)
	if !strings.Contains(out, "Secret matr-pki-server/matr-registry-tls：已更新") {
		t.Errorf("续签应更新 hub 里的仓库证书：%s", out)
	}

	// 另一套 PKI 发到同一个 hub：拒绝。
	other := t.TempDir()
	runOK(t, "pki", "init", "--dir", other)
	if msg := runFail(t, "pki", "publish", "--kubeconfig", kubeconfig, "--dir", other); !strings.Contains(msg, "conflicts") {
		t.Errorf("另一套 PKI 应冲突：%s", msg)
	}

	// 续签时 --dir 指错：hub 里的入口证书与仓库证书都不能被换掉。
	hubSecrets := func() map[string]string {
		out := map[string]string{}
		for _, name := range []string{pki.SecretIngressTLS, pki.SecretRegistryTLS} {
			var s corev1.Secret
			if err := c.Get(ctx, client.ObjectKey{Namespace: pki.NamespacePKIServer, Name: name}, &s); err != nil {
				t.Fatal(err)
			}
			out[name] = s.ResourceVersion
		}
		return out
	}
	before := hubSecrets()
	// 空目录（比如忘了 --dir，落到默认目录）：在生成新根之前就报错，目录里什么都不留。
	fresh := filepath.Join(t.TempDir(), "fresh")
	if msg := runFail(t, "pki", "ingress-cert", "--out", fresh, "--dns", "hub.example.test", "--kubeconfig", kubeconfig); !strings.Contains(msg, "pki publish 过的 PKI 目录") {
		t.Errorf("空目录带 --kubeconfig 应报错：%s", msg)
	}
	if msg := runFail(t, "pki", "registry-cert", "--out", fresh, "--dns", "registry.example.test", "--kubeconfig", kubeconfig); !strings.Contains(msg, "pki publish 过的 PKI 目录") {
		t.Errorf("空目录带 --kubeconfig 应报错：%s", msg)
	}
	if _, err := os.Stat(filepath.Join(fresh, pki.RootCertFile)); err == nil {
		t.Error("拒绝之前不应在目录里生成根")
	}
	// 另一套已有的 PKI：hub 侧核对根不同，拒绝。
	if msg := runFail(t, "pki", "ingress-cert", "--dir", other, "--dns", "hub.example.test", "--kubeconfig", kubeconfig); !strings.Contains(msg, "conflicts") || !strings.Contains(msg, "hub's root") {
		t.Errorf("另一套 PKI 的入口证书应冲突：%s", msg)
	}
	if msg := runFail(t, "pki", "registry-cert", "--dir", other, "--dns", "registry.example.test", "--kubeconfig", kubeconfig); !strings.Contains(msg, "conflicts") {
		t.Errorf("另一套 PKI 的仓库证书应冲突：%s", msg)
	}
	if after := hubSecrets(); !maps.Equal(before, after) {
		t.Errorf("被拒绝的续签改了 hub 里的服务端证书：%v → %v", before, after)
	}
}

// writeKubeconfig 把 envtest 的 rest.Config 写成 kubeconfig 文件。
func writeKubeconfig(t *testing.T, cfg *rest.Config) string {
	t.Helper()
	kc := clientcmdapi.NewConfig()
	kc.Clusters["envtest"] = &clientcmdapi.Cluster{Server: cfg.Host, CertificateAuthorityData: cfg.CAData}
	kc.AuthInfos["admin"] = &clientcmdapi.AuthInfo{ClientCertificateData: cfg.CertData, ClientKeyData: cfg.KeyData, Token: cfg.BearerToken}
	kc.Contexts["envtest"] = &clientcmdapi.Context{Cluster: "envtest", AuthInfo: "admin"}
	kc.CurrentContext = "envtest"
	path := filepath.Join(t.TempDir(), "kubeconfig")
	if err := clientcmd.WriteToFile(*kc, path); err != nil {
		t.Fatal(err)
	}
	return path
}
