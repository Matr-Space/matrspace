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

package kubeadm

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"sigs.k8s.io/yaml"
)

// testPEMs 是金样里 @@PEM <文件>@@ 占位换成的内容：每个测试进程生成一次的 ECDSA 测试 CA 与密钥。
var testPEMs = sync.OnceValue(func() map[string]string {
	out := map[string]string{}
	for _, name := range []string{"ca", "etcd/ca", "front-proxy-ca"} {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			panic(err)
		}
		tmpl := &x509.Certificate{
			SerialNumber:          big.NewInt(1),
			Subject:               pkix.Name{CommonName: "test-" + name},
			NotBefore:             time.Now().Add(-time.Hour),
			NotAfter:              time.Now().Add(time.Hour),
			IsCA:                  true,
			BasicConstraintsValid: true,
			KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
		if err != nil {
			panic(err)
		}
		kder, err := x509.MarshalECPrivateKey(key)
		if err != nil {
			panic(err)
		}
		out[name+".crt"] = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
		out[name+".key"] = string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder}))
	}
	sa, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	pub, err := x509.MarshalPKIXPublicKey(&sa.PublicKey)
	if err != nil {
		panic(err)
	}
	priv, err := x509.MarshalPKCS8PrivateKey(sa)
	if err != nil {
		panic(err)
	}
	out["sa.pub"] = string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub}))
	out["sa.key"] = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: priv}))
	return out
})

var pemPlaceholder = regexp.MustCompile(`(?m)^( *)@@PEM ([a-z/.-]+)@@$`)

// leafPEM 返回一张不是 CA 的自签证书。
func leafPEM(t testing.TB) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "leaf"}, NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// fillPEMs 把占位行换成同样缩进的 PEM 行，得到 CABPK 在同样证书下会输出的字节。不认识的占位名即失败。
func fillPEMs(t testing.TB, data []byte) []byte {
	t.Helper()
	for _, m := range pemPlaceholder.FindAllStringSubmatch(string(data), -1) {
		if _, ok := testPEMs()[m[2]]; !ok {
			t.Fatal(errors.New("unknown PEM placeholder " + m[2]))
		}
	}
	return substitutePEMs(data)
}

// substitutePEMs 是 fillPEMs 的宽松版本（模糊测试用）：不认识的占位原样留下。
func substitutePEMs(data []byte) []byte {
	pems := testPEMs()
	out := pemPlaceholder.ReplaceAllStringFunc(string(data), func(line string) string {
		m := pemPlaceholder.FindStringSubmatch(line)
		p, ok := pems[m[2]]
		if !ok {
			return line
		}
		lines := strings.Split(strings.TrimSuffix(p, "\n"), "\n")
		return m[1] + strings.Join(lines, "\n"+m[1])
	})
	return []byte(out)
}

// goldenCase 是 case.yaml：补全的参数与期望的判定。
type goldenCase struct {
	Format            string            `json:"format"`
	ControlPlane      bool              `json:"controlPlane"`
	KubernetesVersion string            `json:"kubernetesVersion"`
	EtcdImageTag      string            `json:"etcdImageTag"`
	NodeName          string            `json:"nodeName"`
	HostID            string            `json:"hostID"`
	NodeIP            string            `json:"nodeIP"`
	NodeLabels        map[string]string `json:"nodeLabels,omitempty"`
	NodeTaints        []Taint           `json:"nodeTaints,omitempty"`
	WantMode          Mode              `json:"wantMode"`
	WantEndpoint      string            `json:"wantEndpoint"`
}

func (c goldenCase) options() AdapterOptions {
	return AdapterOptions{
		ControlPlane:      c.ControlPlane,
		KubernetesVersion: c.KubernetesVersion,
		EtcdImageTag:      c.EtcdImageTag,
		NodeName:          c.NodeName,
		HostID:            c.HostID,
		NodeIP:            c.NodeIP,
		NodeLabels:        c.NodeLabels,
		NodeTaints:        c.NodeTaints,
	}
}

// goldenCaseNames 是每组金样必须有的三种输出（lc §9.6 “three captured CABPK v1.15.0 outputs”）。
var goldenCaseNames = []string{"init-cp", "join-cp", "join-worker"}

// goldenSet 是 testdata 下的一组金样。
type goldenSet struct {
	dir         string
	provisional bool
}

// goldenSets 列出 testdata 下的金样组：provisional（本项目手写）与 X1-14 采集的 cabpk-v1.15。
func goldenSets(t testing.TB) []goldenSet {
	t.Helper()
	entries, err := os.ReadDir("testdata")
	if err != nil {
		t.Fatal(err)
	}
	var sets []goldenSet
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join("testdata", e.Name())
		if _, err := os.Stat(filepath.Join(dir, goldenCaseNames[0], "bootstrap-data.yaml")); err != nil {
			continue
		}
		_, err := os.Stat(filepath.Join(dir, "PROVISIONAL"))
		sets = append(sets, goldenSet{dir: dir, provisional: err == nil})
	}
	if len(sets) == 0 {
		t.Fatal("testdata 下没有任何一组引导数据金样")
	}
	return sets
}

// loadGolden 读一组金样里的一种输出：填好 PEM 的引导数据与 case.yaml。
func loadGolden(t testing.TB, dir, name string) ([]byte, goldenCase) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, name, "bootstrap-data.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cb, err := os.ReadFile(filepath.Join(dir, name, "case.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var c goldenCase
	if err := yaml.UnmarshalStrict(cb, &c); err != nil {
		t.Fatalf("%s/%s/case.yaml: %v", dir, name, err)
	}
	return fillPEMs(t, raw), c
}

// provisionalCase 读暂定金样里的一种输出，供拒绝用例在它上面改一处。
func provisionalCase(t testing.TB, name string) ([]byte, AdapterOptions) {
	t.Helper()
	data, c := loadGolden(t, filepath.Join("testdata", "provisional"), name)
	return data, c.options()
}

// replaceOnce 把 old 换成 new，old 必须恰好出现一次：改坏金样时测试应当报错，而不是悄悄不改。
func replaceOnce(t testing.TB, data []byte, old, new string) []byte {
	t.Helper()
	if n := strings.Count(string(data), old); n != 1 {
		t.Fatalf("%q 在引导数据里出现 %d 次，期望 1 次", old, n)
	}
	return []byte(strings.Replace(string(data), old, new, 1))
}

// wantReject 断言 err 是指定规则的拒绝，原因里含 substr。
func wantReject(t testing.TB, err error, rule Rule, substr string) {
	t.Helper()
	var re *RejectError
	if !errors.As(err, &re) {
		t.Fatalf("期望 %s 拒绝（含 %q），得到 %v", rule, substr, err)
	}
	if re.Rule != rule || !strings.Contains(re.Error(), substr) {
		t.Fatalf("期望 %s 拒绝（含 %q），得到 %v", rule, substr, err)
	}
}

func planPaths(p *Plan) []string {
	var out []string
	for _, f := range p.Files {
		out = append(out, f.Path)
	}
	slices.Sort(out)
	return out
}
