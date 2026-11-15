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
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"
)

func TestGenerateReusesCAAndCoversSANs(t *testing.T) {
	dir := t.TempDir()
	var stdout, stderr bytes.Buffer
	args := []string{"--out", dir, "--ip", "172.18.0.2", "--dns", "matr-apiserver.matr-platform.svc"}
	if code := run(args, &stdout, &stderr); code != 0 {
		t.Fatalf("退出码 %d：%s", code, stderr.String())
	}
	ca1, err := os.ReadFile(filepath.Join(dir, "ca.crt"))
	if err != nil {
		t.Fatal(err)
	}
	if code := run(args, &stdout, &stderr); code != 0 {
		t.Fatalf("第二次运行退出码 %d：%s", code, stderr.String())
	}
	ca2, err := os.ReadFile(filepath.Join(dir, "ca.crt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(ca1, ca2) {
		t.Fatal("已有 CA 时应当复用，不应重新生成")
	}

	pair, err := tls.LoadX509KeyPair(filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key"))
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca2) {
		t.Fatal("读不出 CA")
	}
	for _, name := range []string{"127.0.0.1", "localhost", "172.18.0.2", "matr-apiserver.matr-platform.svc"} {
		if _, err := leaf.Verify(x509.VerifyOptions{DNSName: name, Roots: pool}); err != nil {
			t.Errorf("%s 不在证书的 SAN 里或链不对：%v", name, err)
		}
	}
	info, err := os.Stat(filepath.Join(dir, "tls.key"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("私钥的权限应为 0600，得到 %v", info.Mode().Perm())
	}
}

func TestInvalidIP(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--out", t.TempDir(), "--ip", "not-an-ip"}, &stdout, &stderr); code != 2 {
		t.Fatalf("非法 IP 应以 2 退出，得到 %d", code)
	}
}
