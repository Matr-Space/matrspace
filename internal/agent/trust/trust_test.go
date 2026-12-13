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

package trust_test

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"matrspace.com/matrspace/internal/agent/trust"
	releasetrust "matrspace.com/matrspace/internal/supplychain/trust"
)

func pubPEM(t testing.TB, pub crypto.PublicKey) string {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func p256(t testing.TB) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func signer(t testing.TB, id string, names ...string) trust.Signer {
	t.Helper()
	s, err := trust.NewSigner(id, []byte(pubPEM(t, &p256(t).PublicKey)), names...)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func fingerprint(t testing.TB, pub crypto.PublicKey) string {
	t.Helper()
	fp, err := releasetrust.Fingerprint(pub)
	if err != nil {
		t.Fatal(err)
	}
	return fp
}

func validFile(t testing.TB) *trust.File {
	t.Helper()
	return &trust.File{
		Version:          trust.FileVersion,
		RootFingerprints: []string{"sha256:" + strings.Repeat("ab", 32)},
		Signers:          []trust.Signer{signer(t, "matrspace-release-2026")},
	}
}

func literal(s string) func(*testing.T) []byte { return func(*testing.T) []byte { return []byte(s) } }

func encode(t testing.TB, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// 每条规则一个失败的例子（实现规格 components §7.1、§13.1 “trust”）。
func TestParseRejects(t *testing.T) {
	p384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	edPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	other := p256(t)
	privDER, err := x509.MarshalPKCS8PrivateKey(other)
	if err != nil {
		t.Fatal(err)
	}

	// mutate 改一份合规的文件；raw 非空时直接解析它。
	cases := []struct {
		name   string
		mutate func(f *trust.File)
		raw    func(t *testing.T) []byte
		match  string
	}{
		{name: "not json", raw: literal("signers: []"), match: "decode trust.json"},
		{name: "unknown field", raw: literal(`{"version":1,"signers":[],"allowAll":true}`), match: `unknown field "allowAll"`},
		{name: "unknown signer field", raw: func(t *testing.T) []byte {
			var m map[string]any
			if err := json.Unmarshal(encode(t, validFile(t)), &m); err != nil {
				t.Fatal(err)
			}
			m["signers"].([]any)[0].(map[string]any)["notAfter"] = "2030-01-01T00:00:00Z"
			return encode(t, m)
		}, match: `unknown field "signers[0].notAfter"`},
		// 字段名区分大小写、重复字段拒绝：标准库的解码对这两种都“宽容”，读的人看到的与 agent 用的就可能不同。
		{name: "field name case", raw: func(t *testing.T) []byte {
			return []byte(strings.Replace(string(encode(t, validFile(t))), `"names"`, `"Names"`, 1))
		}, match: `unknown field "signers[0].Names"`},
		{name: "duplicate field", raw: func(t *testing.T) []byte {
			b := string(encode(t, validFile(t)))
			return []byte(strings.Replace(b, `"names":["*"]`, `"names":["gpu"],"names":["*"]`, 1))
		}, match: `duplicate field "signers[0].names"`},
		{name: "trailing object", raw: func(t *testing.T) []byte { return append(encode(t, validFile(t)), []byte(" {}")...) }, match: "after top-level value"},
		{name: "trailing garbage", raw: func(t *testing.T) []byte { return append(encode(t, validFile(t)), 'x') }, match: "after top-level value"},
		{name: "null", raw: literal("null"), match: "version 0"},
		{name: "version 2", mutate: func(f *trust.File) { f.Version = 2 }, match: "version 2 is not supported"},
		{name: "no signers", mutate: func(f *trust.File) { f.Signers = nil }, match: "no signers"},
		{name: "nine signers", mutate: func(f *trust.File) {
			f.Signers = nil
			for i := range 9 {
				f.Signers = append(f.Signers, signer(t, fmt.Sprintf("k%d", i)))
			}
		}, match: "9 signers, at most 8"},
		{name: "duplicate id", mutate: func(f *trust.File) { f.Signers = append(f.Signers, signer(t, f.Signers[0].ID)) }, match: "listed twice"},
		{name: "same key twice", mutate: func(f *trust.File) {
			s := f.Signers[0]
			s.ID = "copy"
			f.Signers = append(f.Signers, s)
		}, match: "are the same key"},
		{name: "uppercase id", mutate: func(f *trust.File) { f.Signers[0].ID = "Release" }, match: "lowercase DNS label"},
		{name: "empty id", mutate: func(f *trust.File) { f.Signers[0].ID = "" }, match: "lowercase DNS label"},
		{name: "certificate kind", mutate: func(f *trust.File) { f.Signers[0].Kind = "certificate" }, match: `kind "certificate" is not supported`},
		{name: "empty kind", mutate: func(f *trust.File) { f.Signers[0].Kind = "" }, match: `kind "" is not supported`},
		{name: "P-384 key", mutate: func(f *trust.File) {
			f.Signers[0].PEM, f.Signers[0].Fingerprint = pubPEM(t, &p384.PublicKey), fingerprint(t, &p384.PublicKey)
		}, match: "ECDSA P-384"},
		{name: "RSA key", mutate: func(f *trust.File) {
			f.Signers[0].PEM, f.Signers[0].Fingerprint = pubPEM(t, &rsaKey.PublicKey), fingerprint(t, &rsaKey.PublicKey)
		}, match: "must be ECDSA P-256, got rsa.PublicKey"},
		{name: "Ed25519 key", mutate: func(f *trust.File) {
			f.Signers[0].PEM, f.Signers[0].Fingerprint = pubPEM(t, edPub), fingerprint(t, edPub)
		}, match: "must be ECDSA P-256, got ed25519.PublicKey"},
		{name: "private key instead of public", mutate: func(f *trust.File) {
			f.Signers[0].PEM = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privDER}))
		}, match: "not a PUBLIC KEY block"},
		{name: "two PEM blocks", mutate: func(f *trust.File) { f.Signers[0].PEM += pubPEM(t, &other.PublicKey) }, match: "more than one block"},
		{name: "PEM headers", mutate: func(f *trust.File) {
			blk, _ := pem.Decode([]byte(f.Signers[0].PEM))
			blk.Headers = map[string]string{"Proc-Type": "4,ENCRYPTED"}
			f.Signers[0].PEM = string(pem.EncodeToMemory(blk))
		}, match: "has headers"},
		{name: "not PEM", mutate: func(f *trust.File) { f.Signers[0].PEM = "ssh-ed25519 AAAA" }, match: "not a PUBLIC KEY block"},
		{name: "garbage DER", mutate: func(f *trust.File) {
			f.Signers[0].PEM = string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte("nope")}))
		}, match: "parse public key"},
		{name: "fingerprint of another key", mutate: func(f *trust.File) { f.Signers[0].Fingerprint = fingerprint(t, &other.PublicKey) }, match: "does not match its key"},
		{name: "fingerprint uppercase", mutate: func(f *trust.File) {
			f.Signers[0].Fingerprint = "sha256:" + strings.ToUpper(strings.TrimPrefix(f.Signers[0].Fingerprint, "sha256:"))
		}, match: "is not sha256:<64 hex>"},
		{name: "fingerprint missing", mutate: func(f *trust.File) { f.Signers[0].Fingerprint = "" }, match: "is not sha256:<64 hex>"},
		{name: "no names", mutate: func(f *trust.File) { f.Signers[0].Names = nil }, match: "names is empty"},
		{name: "bracket glob", mutate: func(f *trust.File) { f.Signers[0].Names = []string{"[a-z]*"} }, match: "may contain only"},
		{name: "escape glob", mutate: func(f *trust.File) { f.Signers[0].Names = []string{`gp\u`} }, match: "may contain only"},
		{name: "uppercase name", mutate: func(f *trust.File) { f.Signers[0].Names = []string{"GPU"} }, match: "may contain only"},
		{name: "empty name", mutate: func(f *trust.File) { f.Signers[0].Names = []string{""} }, match: "may contain only"},
		{name: "duplicate name", mutate: func(f *trust.File) { f.Signers[0].Names = []string{"gpu", "gpu"} }, match: "listed twice"},
		{name: "seventeen names", mutate: func(f *trust.File) {
			f.Signers[0].Names = nil
			for i := range 17 {
				f.Signers[0].Names = append(f.Signers[0].Names, fmt.Sprintf("n%d", i))
			}
		}, match: "17 names, at most 16"},
		{name: "root fingerprint format", mutate: func(f *trust.File) { f.RootFingerprints = []string{"abc"} }, match: "rootFingerprints[0]"},
		{name: "root fingerprint twice", mutate: func(f *trust.File) {
			f.RootFingerprints = append(f.RootFingerprints, f.RootFingerprints[0])
		}, match: "listed twice"},
		{name: "nine root fingerprints", mutate: func(f *trust.File) {
			f.RootFingerprints = nil
			for i := range 9 {
				f.RootFingerprints = append(f.RootFingerprints, fmt.Sprintf("sha256:%064x", i))
			}
		}, match: "9 root fingerprints"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var raw []byte
			if c.raw != nil {
				raw = c.raw(t)
			} else {
				f := validFile(t)
				c.mutate(f)
				raw = encode(t, f)
			}
			f, err := trust.Parse(raw)
			if err == nil {
				t.Fatalf("Parse accepted %s", raw)
			}
			if f != nil {
				t.Fatalf("Parse returned a file together with %v", err)
			}
			if !errors.Is(err, trust.ErrInvalid) {
				t.Fatalf("error %v does not wrap ErrInvalid", err)
			}
			if !strings.Contains(err.Error(), c.match) {
				t.Fatalf("error %q, want it to contain %q", err, c.match)
			}
		})
	}
}

func TestParseAccepts(t *testing.T) {
	f := validFile(t)
	f.Signers = append(f.Signers, signer(t, "acme-gpu", "gpu", "e2e-*"))
	b, err := f.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	got, err := trust.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, f) {
		t.Fatalf("round trip changed the file:\n got %+v\nwant %+v", got, f)
	}
	// 空白、rootFingerprints 缺省都可以。
	f.RootFingerprints = nil
	b = append([]byte("\n  "), append(encode(t, f), '\n', '\n')...)
	if _, err := trust.Parse(b); err != nil {
		t.Fatalf("whitespace around the object: %v", err)
	}
	// PEM 块之外的文字不影响（与内置根公钥的解析相同）。
	f.Signers[0].PEM = "# release key\n" + f.Signers[0].PEM + "\n"
	if _, err := trust.Parse(encode(t, f)); err != nil {
		t.Fatalf("comment around the PEM block: %v", err)
	}
}

func TestMaterial(t *testing.T) {
	all := signer(t, "matrspace-release-2026")
	gpu := signer(t, "acme-gpu", "gpu", "gpu-?")
	e2e := signer(t, "dev", "e2e-*")
	f := &trust.File{Version: 1, Signers: []trust.Signer{all, gpu, e2e}}

	cases := []struct {
		bundle string
		want   []string // 签名者标识；nil 表示 ErrNoSigner
	}{
		{"observability", []string{"matrspace-release-2026"}},
		{"gpu", []string{"matrspace-release-2026", "acme-gpu"}},
		{"gpu-a", []string{"matrspace-release-2026", "acme-gpu"}},
		{"gpu-ab", []string{"matrspace-release-2026"}},
		{"e2e-probe", []string{"matrspace-release-2026", "dev"}},
		{"e2e", []string{"matrspace-release-2026"}},
	}
	for _, c := range cases {
		m, err := f.Material(c.bundle)
		if err != nil {
			t.Fatalf("%s: %v", c.bundle, err)
		}
		var ids []string
		for _, k := range m.Keys {
			ids = append(ids, k.ID)
			if k.PublicKey == nil || !k.NotBefore.IsZero() || !k.NotAfter.IsZero() {
				t.Fatalf("%s: key %s should be an unbounded public key: %+v", c.bundle, k.ID, k)
			}
		}
		if !slices.Equal(ids, c.want) {
			t.Fatalf("%s: signers %v, want %v", c.bundle, ids, c.want)
		}
		if len(m.CertificateAuthorities) != 0 || len(m.Identities) != 0 {
			t.Fatalf("%s: material has certificate authorities", c.bundle)
		}
	}

	only := &trust.File{Version: 1, Signers: []trust.Signer{gpu, e2e}}
	if _, err := only.Material("observability"); !errors.Is(err, trust.ErrNoSigner) {
		t.Fatalf("no signer covers observability: %v", err)
	}
	for _, bad := range []string{"", "GPU", "gpu/x", "-gpu", strings.Repeat("a", 64)} {
		if _, err := f.Material(bad); err == nil || errors.Is(err, trust.ErrNoSigner) {
			t.Fatalf("bundle name %q: %v", bad, err)
		}
	}
	// 文件不合规则时不给出任何材料，哪怕覆盖 bundle 的那个签名者本身没问题。
	broken := &trust.File{Version: 1, Signers: []trust.Signer{all, gpu}}
	broken.Signers[1].Fingerprint = all.Fingerprint
	if _, err := broken.Material("observability"); !errors.Is(err, trust.ErrInvalid) {
		t.Fatalf("invalid file: %v", err)
	}
}

// agent chart 的 trust-secret.yaml 由 values 的 trust.signers（{id, pem, fingerprint}）渲染 trust.json：
// 模板要为每个签名者补上 kind 与 names（包说明）。这里是 toJson 按键名排序渲染出的样子，模板照它写；
// 只照抄 values、漏了两项的文件不接受。
func TestParseChartTemplateShape(t *testing.T) {
	k := p256(t)
	pemText, fp := pubPEM(t, &k.PublicKey), fingerprint(t, &k.PublicKey)
	render := func(extra string) []byte {
		return fmt.Appendf(nil, `{"rootFingerprints":[],"signers":[{"fingerprint":%q,"id":"matrspace-release-2026",%s"pem":%q}],"version":1}`,
			fp, extra, pemText)
	}
	f, err := trust.Parse(render(`"kind":"publicKey","names":["*"],`))
	if err != nil {
		t.Fatalf("template shape: %v", err)
	}
	if m, err := f.Material("e2e-probe"); err != nil || len(m.Keys) != 1 {
		t.Fatalf("Material = %+v, %v", m, err)
	}
	for extra, match := range map[string]string{
		``:                    `kind "" is not supported`,
		`"kind":"publicKey",`: "names is empty",
		`"names":["*"],`:      `kind "" is not supported`,
	} {
		if _, err := trust.Parse(render(extra)); !errors.Is(err, trust.ErrInvalid) || !strings.Contains(err.Error(), match) {
			t.Errorf("values copied without kind/names (%s): %v, want ErrInvalid containing %q", extra, err, match)
		}
	}
}

func TestFingerprintsAndNewSigner(t *testing.T) {
	a, b := signer(t, "a"), signer(t, "b")
	f := &trust.File{Version: 1, Signers: []trust.Signer{a, b}}
	got := f.Fingerprints()
	want := []string{a.Fingerprint, b.Fingerprint}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("Fingerprints = %v, want %v", got, want)
	}
	if !slices.Equal(a.Names, []string{"*"}) || a.Kind != trust.KindPublicKey {
		t.Fatalf("NewSigner defaults: %+v", a)
	}
	k := p256(t)
	if _, err := trust.NewSigner("Bad ID", []byte(pubPEM(t, &k.PublicKey))); err == nil {
		t.Fatal("NewSigner accepted an invalid id")
	}
	if _, err := trust.NewSigner("k", []byte(pubPEM(t, &k.PublicKey)), "[x]"); err == nil {
		t.Fatal("NewSigner accepted an invalid name")
	}
	if _, err := trust.NewSigner("k", []byte("not pem")); err == nil {
		t.Fatal("NewSigner accepted a non-PEM key")
	}
	if _, err := (&trust.File{Version: 1}).Marshal(); !errors.Is(err, trust.ErrInvalid) {
		t.Fatalf("Marshal of an invalid file: %v", err)
	}
}

func secret(data map[string][]byte) *corev1.Secret {
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "matr-system", Name: trust.SecretName}, Data: data}
}

func TestLoad(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	f := validFile(t)
	good, err := f.Marshal()
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name    string
		objs    []client.Object
		getErr  error
		wantErr error // getErr 与 wantErr 都为 nil 表示成功
	}{
		{name: "valid", objs: []client.Object{secret(map[string][]byte{trust.SecretKey: good})}},
		{name: "absent", wantErr: trust.ErrNotConfigured},
		{name: "other namespace only", objs: []client.Object{func() client.Object {
			s := secret(map[string][]byte{trust.SecretKey: good})
			s.Namespace = "default"
			return s
		}()}, wantErr: trust.ErrNotConfigured},
		{name: "key missing", objs: []client.Object{secret(map[string][]byte{})}, wantErr: trust.ErrInvalid},
		{name: "extra key", objs: []client.Object{secret(map[string][]byte{trust.SecretKey: good, "trust.yaml": nil})}, wantErr: trust.ErrInvalid},
		{name: "invalid content", objs: []client.Object{secret(map[string][]byte{trust.SecretKey: []byte(`{"version":1}`)})}, wantErr: trust.ErrInvalid},
		// 读不到时原样返回（既不是 ErrNotConfigured 也不是 ErrInvalid），由调用方重试。
		{name: "apiserver unavailable", getErr: apierrors.NewServiceUnavailable("etcd")},
		{name: "forbidden", getErr: apierrors.NewForbidden(corev1.Resource("secrets"), trust.SecretName, errors.New("rbac"))},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := fake.NewClientBuilder().WithScheme(scheme).WithObjects(c.objs...)
			if c.getErr != nil {
				b = b.WithInterceptorFuncs(interceptor.Funcs{Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
					return c.getErr
				}})
			}
			got, err := trust.Load(ctx, b.Build(), "matr-system")
			switch {
			case c.getErr != nil:
				if err == nil || errors.Is(err, trust.ErrNotConfigured) || errors.Is(err, trust.ErrInvalid) {
					t.Fatalf("API error must be passed through for a retry, got %v", err)
				}
				if !errors.Is(err, c.getErr) {
					t.Fatalf("error %v does not wrap %v", err, c.getErr)
				}
			case c.wantErr == nil:
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, f) {
					t.Fatalf("Load = %+v, want %+v", got, f)
				}
			default:
				if !errors.Is(err, c.wantErr) {
					t.Fatalf("Load error %v, want %v", err, c.wantErr)
				}
			}
		})
	}
}

// trust.json 来自 Secret，管理员手写或工具生成都可能出错；解析不能崩溃，接受的内容必须处处合规则，
// 编码再解析得到同一个文件。
func FuzzParse(f *testing.F) {
	k := p256(f)
	s, err := trust.NewSigner("matrspace-release-2026", []byte(pubPEM(f, &k.PublicKey)), "*", "gpu-?")
	if err != nil {
		f.Fatal(err)
	}
	good := &trust.File{Version: 1, RootFingerprints: []string{s.Fingerprint}, Signers: []trust.Signer{s}}
	b, err := good.Marshal()
	if err != nil {
		f.Fatal(err)
	}
	f.Add(b)
	f.Add(encode(f, good))
	f.Add([]byte(`{"version":1,"signers":[{"id":"a","kind":"publicKey","pem":"","fingerprint":"","names":["*"]}]}`))
	f.Add([]byte(`{"version":1,"signers":null}`))
	f.Add([]byte(`{"version":1e400}`))
	f.Add([]byte(`[]`))
	f.Fuzz(func(t *testing.T, b []byte) {
		got, err := trust.Parse(b)
		if err != nil {
			if !errors.Is(err, trust.ErrInvalid) {
				t.Fatalf("Parse error %v does not wrap ErrInvalid", err)
			}
			return
		}
		if err := got.Validate(); err != nil {
			t.Fatalf("Parse accepted a file that Validate rejects: %v", err)
		}
		for _, s := range got.Signers {
			key, err := releasetrust.ParsePublicKeyPEM(s.ID, []byte(s.PEM))
			if err != nil {
				t.Fatalf("accepted signer %s with an unusable key: %v", s.ID, err)
			}
			if key.Fingerprint != s.Fingerprint {
				t.Fatalf("accepted signer %s whose fingerprint does not match", s.ID)
			}
		}
		out, err := got.Marshal()
		if err != nil {
			t.Fatalf("Marshal of an accepted file: %v", err)
		}
		again, err := trust.Parse(out)
		if err != nil {
			t.Fatalf("re-parse: %v", err)
		}
		if !reflect.DeepEqual(again, got) {
			t.Fatalf("round trip changed the file")
		}
		for _, bundle := range []string{"gpu", "observability", "e2e-probe"} {
			if _, err := got.Material(bundle); err != nil && !errors.Is(err, trust.ErrNoSigner) {
				t.Fatalf("Material(%s) of an accepted file: %v", bundle, err)
			}
		}
	})
}
