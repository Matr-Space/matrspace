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

package pki

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// snapshot 读出目录里的全部文件。
func snapshot(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = data
	}
	return out
}

func testInitOptions(t *testing.T) InitOptions {
	return InitOptions{
		Ingress:    mustNames(t, "hub.example.test", "10.0.0.5", "localhost", "127.0.0.1"),
		AuthOrigin: mustNames(t, "auth.example.test"),
		Registry:   mustNames(t, "registry.example.test", "10.0.0.5"),
	}
}

func TestInitLayout(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pki")
	res, err := Init(dir, testInitOptions(t), testNow)
	if err != nil {
		t.Fatal(err)
	}
	if res.Root != Created || res.Ingress != Created || res.Registry != Created {
		t.Fatalf("result %+v", res)
	}
	for _, k := range Kinds {
		if res.Intermediates[k] != Created {
			t.Errorf("%s intermediate: %s", k, res.Intermediates[k])
		}
	}
	if !res.Changed() {
		t.Error("a fresh init changes the CA set")
	}
	want := []string{RootCertFile, RootKeyFile, IngressCertFile, IngressKeyFile, RegistryCertFile, RegistryKeyFile}
	for _, k := range Kinds {
		want = append(want, IntermediateCertFile(k), IntermediateKeyFile(k))
	}
	got := slices.Sorted(maps.Keys(snapshot(t, dir)))
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("files %v, want %v", got, want)
	}
	if st, _ := os.Stat(dir); st.Mode().Perm() != 0o700 {
		t.Errorf("directory mode %v", st.Mode().Perm())
	}
	for _, f := range want {
		st, err := os.Stat(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(f, ".key") && st.Mode().Perm() != 0o600 {
			t.Errorf("%s mode %v, want 0600", f, st.Mode().Perm())
		}
		if strings.HasSuffix(f, ".crt") && st.Mode().Perm()&0o022 != 0 {
			t.Errorf("%s mode %v is group/other writable", f, st.Mode().Perm())
		}
	}
	// 只信任 ca.crt 的客户端（curl --cacert、浏览器）能连上入口的每个名字，包括认证源的主机名。
	for _, name := range []string{"hub.example.test", "auth.example.test", "10.0.0.5", "localhost", "127.0.0.1"} {
		if err := handshake(t, dir, IngressCertFile, IngressKeyFile, name, testNow); err != nil {
			t.Errorf("ingress handshake as %s: %v", name, err)
		}
	}
	if err := handshake(t, dir, IngressCertFile, IngressKeyFile, "other.example.test", testNow); err == nil {
		t.Error("a name outside the SANs must not verify")
	}
	for _, name := range []string{"registry.example.test", "10.0.0.5"} {
		if err := handshake(t, dir, RegistryCertFile, RegistryKeyFile, name, testNow); err != nil {
			t.Errorf("registry handshake as %s: %v", name, err)
		}
	}
	m, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Root.Key == nil || len(m.Intermediates) != len(Kinds) || m.Ingress == nil || m.Registry == nil {
		t.Fatalf("Load: %+v", m)
	}
}

// 同样的参数再跑一次，目录逐字节不变；过一段时间（还没到续签点）也不变。
func TestInitIdempotent(t *testing.T) {
	dir := t.TempDir()
	o := testInitOptions(t)
	if _, err := Init(dir, o, testNow); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, dir)
	for _, at := range []time.Time{testNow, testNow.Add(time.Hour), testNow.Add(200 * 24 * time.Hour)} {
		res, err := Init(dir, o, at)
		if err != nil {
			t.Fatal(err)
		}
		if res.Changed() || res.Root != Unchanged || res.Ingress != Unchanged || res.Registry != Unchanged {
			t.Fatalf("at %s: %+v", at, res)
		}
		if !maps.EqualFunc(before, snapshot(t, dir), bytes.Equal) {
			t.Fatalf("at %s: directory changed", at)
		}
	}
	// 不给主体备用名时沿用已有证书，同样不变。
	res, err := Init(dir, InitOptions{}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if res.Ingress != Unchanged || res.Registry != Unchanged || !maps.EqualFunc(before, snapshot(t, dir), bytes.Equal) {
		t.Fatalf("init without names: %+v", res)
	}
}

func TestInitRenewsServerCertificates(t *testing.T) {
	dir := t.TempDir()
	o := testInitOptions(t)
	if _, err := Init(dir, o, testNow); err != nil {
		t.Fatal(err)
	}
	cas := func() map[string][]byte {
		s := snapshot(t, dir)
		for _, f := range []string{IngressCertFile, IngressKeyFile, RegistryCertFile, RegistryKeyFile} {
			delete(s, f)
		}
		return s
	}
	before := cas()

	// 主体备用名变了：入口证书重签，仓库证书不动，CA 不动。
	o2 := o
	o2.AuthOrigin = mustNames(t, "login.example.test")
	res, err := Init(dir, o2, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if res.Ingress != Reissued || res.Registry != Unchanged || res.Changed() {
		t.Fatalf("SAN change: %+v", res)
	}
	if err := handshake(t, dir, IngressCertFile, IngressKeyFile, "login.example.test", testNow); err != nil {
		t.Fatal(err)
	}
	if err := handshake(t, dir, IngressCertFile, IngressKeyFile, "auth.example.test", testNow); err == nil {
		t.Fatal("the old auth host should be gone")
	}

	// 剩余有效期不足三分之一（1 年的证书过了约 244 天）：两张都续签。
	later := testNow.Add(250 * 24 * time.Hour)
	res, err = Init(dir, InitOptions{}, later)
	if err != nil {
		t.Fatal(err)
	}
	if res.Ingress != Reissued || res.Registry != Reissued {
		t.Fatalf("renewal point: %+v", res)
	}
	if !maps.EqualFunc(before, cas(), bytes.Equal) {
		t.Fatal("renewing server certificates must not touch the CAs")
	}
	m, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !NamesOf(m.Ingress.Cert).Equal(mustNames(t, "hub.example.test", "10.0.0.5", "localhost", "127.0.0.1", "login.example.test")) {
		t.Fatalf("renewal without names must keep the SANs, got %s", NamesOf(m.Ingress.Cert))
	}
	if !m.Ingress.Cert.NotAfter.After(testNow.Add(IngressValidity)) {
		t.Fatal("renewed certificate should be valid past the old one")
	}
}

// v0.3.0-alpha.1 装过的主机：install.sh 重跑 pki ingress-cert（IssueIngress）时，根用同一把私钥重签为路径长度 1，
// 入口证书改由服务端中间 CA 签发，curl --cacert ca.crt 照样验得过；之后的 pki init 补齐其余中间 CA。
func TestUpgradeAlphaDirectory(t *testing.T) {
	dir := t.TempDir()
	writeAlphaDir(t, dir, testNow.Add(-30*24*time.Hour), []string{"localhost", "hub.example.test"}, []net.IP{net.ParseIP("10.0.0.5")})
	oldRoot, err := ParseCertsPEM(snapshot(t, dir)[RootCertFile])
	if err != nil {
		t.Fatal(err)
	}
	oldKey := snapshot(t, dir)[RootKeyFile]
	if _, err := Load(dir); err == nil {
		t.Fatal("Load must refuse a path-length-0 root")
	}

	res, err := IssueIngress(dir, Names{}, Names{}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if res.Root != Resigned || res.Intermediates[KindServer] != Created || res.Ingress != Reissued {
		t.Fatalf("result %+v", res)
	}
	m, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if SPKIFingerprint(m.Root.Cert) != SPKIFingerprint(oldRoot[0]) || m.Root.Cert.MaxPathLen != 1 {
		t.Fatal("root must be re-signed with the same key and path length 1")
	}
	if !bytes.Equal(snapshot(t, dir)[RootKeyFile], oldKey) {
		t.Fatal("ca.key must not be rewritten")
	}
	if !NamesOf(m.Ingress.Cert).Equal(mustNames(t, "localhost", "hub.example.test", "10.0.0.5")) {
		t.Fatalf("SANs of the alpha certificate must carry over, got %s", NamesOf(m.Ingress.Cert))
	}
	for _, name := range []string{"localhost", "hub.example.test", "10.0.0.5"} {
		if err := handshake(t, dir, IngressCertFile, IngressKeyFile, name, testNow); err != nil {
			t.Errorf("handshake as %s: %v", name, err)
		}
	}

	res, err = Init(dir, InitOptions{}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if res.Root != Unchanged || res.Intermediates[KindServer] != Unchanged || res.Ingress != Unchanged || res.Registry != Skipped {
		t.Fatalf("init after upgrade: %+v", res)
	}
	for _, k := range []Kind{KindAgent, KindHost, KindGateway, KindExt} {
		if res.Intermediates[k] != Created {
			t.Errorf("%s: %s", k, res.Intermediates[k])
		}
	}
}

// pki init 在 alpha.1 的目录上同样升级：根直接签的入口证书不算“当前的”，按原来的名字重签。
func TestInitOnAlphaDirectory(t *testing.T) {
	dir := t.TempDir()
	writeAlphaDir(t, dir, testNow, []string{"hub.example.test"}, nil)
	res, err := Init(dir, InitOptions{}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if res.Root != Resigned || res.Ingress != Reissued {
		t.Fatalf("result %+v", res)
	}
	if err := handshake(t, dir, IngressCertFile, IngressKeyFile, "hub.example.test", testNow); err != nil {
		t.Fatal(err)
	}
}

func TestIssueIngressAlwaysReissues(t *testing.T) {
	dir := t.TempDir()
	if _, err := IssueIngress(dir, Names{}, Names{}, testNow); err == nil {
		t.Fatal("no names and no existing certificate should fail")
	}
	if _, err := IssueIngress(dir, mustNames(t, "hub.example.test"), mustNames(t, "auth.example.test"), testNow); err != nil {
		t.Fatal(err)
	}
	first := snapshot(t, dir)
	res, err := IssueIngress(dir, Names{}, Names{}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	second := snapshot(t, dir)
	if res.Ingress != Reissued || bytes.Equal(first[IngressCertFile], second[IngressCertFile]) {
		t.Fatal("the renewal command always issues a new certificate")
	}
	if !bytes.Equal(first[RootCertFile], second[RootCertFile]) || !bytes.Equal(first[IntermediateCertFile(KindServer)], second[IntermediateCertFile(KindServer)]) {
		t.Fatal("renewal must keep the root and the server intermediate")
	}
	if _, ok := second[IntermediateCertFile(KindAgent)]; ok {
		t.Fatal("ingress-cert only needs the server intermediate")
	}
	if err := handshake(t, dir, IngressCertFile, IngressKeyFile, "auth.example.test", testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := IssueRegistry(dir, mustNames(t, "registry.example.test"), testNow); err != nil {
		t.Fatal(err)
	}
	if err := handshake(t, dir, RegistryCertFile, RegistryKeyFile, "registry.example.test", testNow); err != nil {
		t.Fatal(err)
	}
}

// 用 Helm 装的 hub：根由用户离线保管，目录里只有根证书。
func TestImportOfflineRoot(t *testing.T) {
	userRoot, err := NewRoot(testNow)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := EncodeCertsPEM(userRoot.Cert)
	keyPEM, err := EncodeKeyPEM(userRoot.Key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	res, err := Import(dir, certPEM, keyPEM, InitOptions{Ingress: mustNames(t, "hub.example.test")}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if res.Root != Created || res.Ingress != Created || res.Registry != Skipped {
		t.Fatalf("result %+v", res)
	}
	if _, err := os.Stat(filepath.Join(dir, RootKeyFile)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("import must not write the root key into the directory")
	}
	if err := handshake(t, dir, IngressCertFile, IngressKeyFile, "hub.example.test", testNow); err != nil {
		t.Fatal(err)
	}

	// 目录里没有根私钥：init 与续签照常（不需要根私钥），缺了中间 CA 才要回到 import。
	before := snapshot(t, dir)
	res, err = Init(dir, InitOptions{}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed() || res.Material.Root.Key != nil || !maps.EqualFunc(before, snapshot(t, dir), bytes.Equal) {
		t.Fatalf("init on an imported directory: %+v", res)
	}
	if _, err := IssueIngress(dir, Names{}, Names{}, testNow); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{IntermediateCertFile(KindHost), IntermediateKeyFile(KindHost)} {
		if err := os.Remove(filepath.Join(dir, f)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Init(dir, InitOptions{}, testNow); err == nil || !strings.Contains(err.Error(), "pki import") {
		t.Fatalf("init without the root key must point at pki import, got %v", err)
	}
	res, err = Import(dir, certPEM, keyPEM, InitOptions{}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if res.Root != Unchanged || res.Intermediates[KindHost] != Created || res.Intermediates[KindAgent] != Unchanged {
		t.Fatalf("re-import: %+v", res)
	}

	// 拒绝：别的根、路径长度 0 的根、不成对的私钥、非 CA。
	otherRoot, _ := NewRoot(testNow)
	otherKey, _ := EncodeKeyPEM(otherRoot.Key)
	if _, err := Import(dir, EncodeCertsPEM(otherRoot.Cert), otherKey, InitOptions{}, testNow); err == nil {
		t.Error("a directory holding another root must refuse the import")
	}
	if _, err := Import(t.TempDir(), certPEM, otherKey, InitOptions{}, testNow); err == nil {
		t.Error("a key that does not match the root must be refused")
	}
	alphaDir := t.TempDir()
	writeAlphaDir(t, alphaDir, testNow, []string{"x.example.test"}, nil)
	s := snapshot(t, alphaDir)
	if _, err := Import(t.TempDir(), s[RootCertFile], s[RootKeyFile], InitOptions{}, testNow); err == nil ||
		!strings.Contains(err.Error(), "path length") {
		t.Errorf("a path-length-0 root must be refused, got %v", err)
	}
	if _, err := Import(t.TempDir(), s[IngressCertFile], s[IngressKeyFile], InitOptions{}, testNow); err == nil {
		t.Error("a leaf certificate is not a root")
	}

	// 同一公钥的另一张根证书（比如用户自己重签过）替换目录里的。
	resigned, err := ResignRoot(userRoot.Cert, userRoot.Key)
	if err != nil {
		t.Fatal(err)
	}
	res, err = Import(dir, EncodeCertsPEM(resigned), keyPEM, InitOptions{}, testNow)
	if err != nil || res.Root != Updated {
		t.Fatalf("re-import of a re-signed root: %+v %v", res, err)
	}
}

func TestDirectoryConsistencyErrors(t *testing.T) {
	t.Run("key without certificate", func(t *testing.T) {
		dir := t.TempDir()
		k, _ := newKey()
		if err := writeKey(filepath.Join(dir, RootKeyFile), k); err != nil {
			t.Fatal(err)
		}
		if _, err := Init(dir, InitOptions{}, testNow); err == nil {
			t.Fatal("must not generate a root next to an orphan key")
		}
	})
	t.Run("intermediates without a root", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := Init(dir, InitOptions{}, testNow); err != nil {
			t.Fatal(err)
		}
		for _, f := range []string{RootCertFile, RootKeyFile} {
			if err := os.Remove(filepath.Join(dir, f)); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := Init(dir, InitOptions{}, testNow); err == nil {
			t.Fatal("must not generate a new root next to existing intermediates")
		}
		if _, err := os.Stat(filepath.Join(dir, RootCertFile)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal("no root may be written")
		}
	})
	t.Run("root key does not match", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := Init(dir, InitOptions{}, testNow); err != nil {
			t.Fatal(err)
		}
		k, _ := newKey()
		if err := writeKey(filepath.Join(dir, RootKeyFile), k); err != nil {
			t.Fatal(err)
		}
		if _, err := Init(dir, InitOptions{}, testNow); err == nil {
			t.Fatal("mismatched root key must fail")
		}
	})
	t.Run("intermediate from another root is never re-signed", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := Init(dir, InitOptions{}, testNow); err != nil {
			t.Fatal(err)
		}
		other := t.TempDir()
		if _, err := Init(other, InitOptions{}, testNow); err != nil {
			t.Fatal(err)
		}
		for _, f := range []string{RootCertFile, RootKeyFile} {
			data, _ := os.ReadFile(filepath.Join(other, f))
			if err := os.WriteFile(filepath.Join(dir, f), data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		before := snapshot(t, dir)
		if _, err := Init(dir, InitOptions{}, testNow); err == nil {
			t.Fatal("intermediates signed by another root must be reported")
		}
		if !maps.EqualFunc(before, snapshot(t, dir), bytes.Equal) {
			t.Fatal("a failed init must not change the directory")
		}
	})
	t.Run("half an intermediate", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := Init(dir, InitOptions{}, testNow); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(dir, IntermediateKeyFile(KindGateway))); err != nil {
			t.Fatal(err)
		}
		if _, err := Init(dir, InitOptions{}, testNow); err == nil {
			t.Fatal("a certificate without its key must be reported, not re-issued")
		}
	})
	t.Run("Load rejects a server certificate from elsewhere", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := Init(dir, InitOptions{Ingress: mustNames(t, "hub.example.test")}, testNow); err != nil {
			t.Fatal(err)
		}
		alpha := t.TempDir()
		writeAlphaDir(t, alpha, testNow, []string{"hub.example.test"}, nil)
		for _, f := range []string{IngressCertFile, IngressKeyFile} {
			data, _ := os.ReadFile(filepath.Join(alpha, f))
			if err := os.WriteFile(filepath.Join(dir, f), data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := Load(dir); err == nil {
			t.Fatal("Load must refuse an ingress certificate not issued by the server intermediate")
		}
	})
}

func TestWriteArchive(t *testing.T) {
	dir, archive := t.TempDir(), filepath.Join(t.TempDir(), "archive")
	if _, err := Init(dir, InitOptions{Ingress: mustNames(t, "hub.example.test")}, testNow); err != nil {
		t.Fatal(err)
	}
	p, err := WriteArchive(dir, archive, testNow)
	if err != nil || p == "" {
		t.Fatalf("first archive: %q %v", p, err)
	}
	if filepath.Base(p) != "pki-archive-20261211T083000Z.tar" {
		t.Errorf("archive name %s", filepath.Base(p))
	}
	for path, want := range map[string]os.FileMode{p: 0o600, archive: 0o700} {
		if st, err := os.Stat(path); err != nil || st.Mode().Perm() != want {
			t.Errorf("%s mode %v, want %v", path, st.Mode().Perm(), want)
		}
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var names []string
	tr := tar.NewReader(f)
	files := snapshot(t, dir)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(tr)
		if !bytes.Equal(data, files[hdr.Name]) {
			t.Errorf("member %s differs from the directory", hdr.Name)
		}
		names = append(names, hdr.Name)
	}
	want := []string{RootCertFile, RootKeyFile}
	for _, k := range Kinds {
		want = append(want, IntermediateCertFile(k), IntermediateKeyFile(k))
	}
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Fatalf("archive members %v, want %v (server certificates are not archived)", names, want)
	}

	if p2, err := WriteArchive(dir, archive, testNow.Add(time.Hour)); err != nil || p2 != "" {
		t.Fatalf("identical content must not be archived again: %q %v", p2, err)
	}
	for _, f := range []string{IntermediateCertFile(KindExt), IntermediateKeyFile(KindExt)} {
		if err := os.Remove(filepath.Join(dir, f)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Init(dir, InitOptions{}, testNow); err != nil {
		t.Fatal(err)
	}
	p3, err := WriteArchive(dir, archive, testNow)
	if err != nil || p3 == "" || p3 == p {
		t.Fatalf("changed content in the same second must get a new archive: %q %v", p3, err)
	}
	if _, err := WriteArchive(t.TempDir(), archive, testNow); err == nil {
		t.Fatal("an empty directory has nothing to archive")
	}
}

// pki import 的归档：根私钥只从内存写进归档，目录里仍然没有它；私钥必须与目录里的根成对。
func TestWriteArchiveWithRootKey(t *testing.T) {
	userRoot, err := NewRoot(testNow)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM, err := EncodeKeyPEM(userRoot.Key)
	if err != nil {
		t.Fatal(err)
	}
	dir, archive := t.TempDir(), filepath.Join(t.TempDir(), "archive")
	if _, err := Import(dir, EncodeCertsPEM(userRoot.Cert), keyPEM, InitOptions{}, testNow); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, dir)

	other, _ := NewRoot(testNow)
	otherKey, _ := EncodeKeyPEM(other.Key)
	if _, err := WriteArchiveWithRootKey(dir, archive, otherKey, testNow); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("a key that is not the root's must be refused, got %v", err)
	}
	if _, err := WriteArchiveWithRootKey(dir, archive, []byte("not a key"), testNow); err == nil {
		t.Fatal("an unparsable key must be refused")
	}
	if entries, _ := os.ReadDir(archive); len(entries) != 0 {
		t.Fatalf("a refused archive must not leave files: %v", entries)
	}

	p, err := WriteArchiveWithRootKey(dir, archive, keyPEM, testNow)
	if err != nil || p == "" {
		t.Fatalf("archive: %q %v", p, err)
	}
	got, err := readArchive(p)
	if err != nil {
		t.Fatal(err)
	}
	want := maps.Clone(before)
	want[RootKeyFile] = keyPEM
	if !maps.EqualFunc(got, want, bytes.Equal) {
		t.Fatalf("archive members %v, want the directory plus %s", slices.Sorted(maps.Keys(got)), RootKeyFile)
	}
	if !maps.EqualFunc(before, snapshot(t, dir), bytes.Equal) {
		t.Fatal("archiving must not write the root key (or anything else) into the directory")
	}
	if p2, err := WriteArchiveWithRootKey(dir, archive, keyPEM, testNow.Add(time.Hour)); err != nil || p2 != "" {
		t.Fatalf("identical content must not be archived again: %q %v", p2, err)
	}
	// 不带根私钥的归档内容不同，另写一份。
	if p3, err := WriteArchive(dir, archive, testNow); err != nil || p3 == "" {
		t.Fatalf("an archive without the root key is different content: %q %v", p3, err)
	}
}
