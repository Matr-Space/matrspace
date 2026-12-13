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

package component

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr/funcr"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/oci/ocitest"
)

const testRegistryHost = "hub.matr.test:5000"

// testCAPEM 生成一张自签的 CA 证书（PEM）。
func testCAPEM(t testing.TB) []byte {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test registry CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func testDockerConfig(t testing.TB, host, user, pass string) []byte {
	t.Helper()
	b, err := DockerConfigJSON(host, user, pass)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func registrySecret(data map[string][]byte) *corev1.Secret {
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "matr-system", Name: RegistrySecretName}, Data: data}
}

func TestRegistryFromSecretAccepts(t *testing.T) {
	ca := testCAPEM(t)
	cases := []struct {
		name string
		data map[string][]byte
		want RegistryConfig
	}{
		{"endpoint only", map[string][]byte{"endpoint": []byte("hub.matr.test:5000/matrspace")},
			RegistryConfig{Endpoint: "hub.matr.test:5000/matrspace"}},
		{"no port, nested prefix", map[string][]byte{"endpoint": []byte("registry.example.com/team/matrspace")},
			RegistryConfig{Endpoint: "registry.example.com/team/matrspace"}},
		{"ip address", map[string][]byte{"endpoint": []byte("10.0.0.1:5000/matrspace")},
			RegistryConfig{Endpoint: "10.0.0.1:5000/matrspace"}},
		{"ca and credentials", map[string][]byte{
			"endpoint":          []byte("hub.matr.test:5000/matrspace"),
			"ca.crt":            ca,
			".dockerconfigjson": testDockerConfig(t, testRegistryHost, "matr-reader", "s3cr:et"),
		}, RegistryConfig{Endpoint: "hub.matr.test:5000/matrspace", CA: ca, DockerConfigJSON: testDockerConfig(t, testRegistryHost, "matr-reader", "s3cr:et")}},
		{"ca with text around it", map[string][]byte{
			"endpoint": []byte("hub.matr.test:5000/matrspace"),
			"ca.crt":   append(append([]byte("Certificate:\n    Data: ...\n"), ca...), ca...),
		}, RegistryConfig{Endpoint: "hub.matr.test:5000/matrspace", CA: append(append([]byte("Certificate:\n    Data: ...\n"), ca...), ca...)}},
		{"plain http", map[string][]byte{"endpoint": []byte("127.0.0.1:5000/matrspace"), "plainHTTP": []byte("true")},
			RegistryConfig{Endpoint: "127.0.0.1:5000/matrspace", PlainHTTP: true}},
		{"plain http false", map[string][]byte{"endpoint": []byte("hub.matr.test/matrspace"), "plainHTTP": []byte("false")},
			RegistryConfig{Endpoint: "hub.matr.test/matrspace"}},
		{"legacy docker key", map[string][]byte{
			"endpoint":          []byte("hub.matr.test:5000/matrspace"),
			".dockerconfigjson": []byte(`{"auths":{"https://hub.matr.test:5000/v1/":{"auth":"` + base64.StdEncoding.EncodeToString([]byte("u:p")) + `","email":"x@example.com"}}}`),
		}, RegistryConfig{Endpoint: "hub.matr.test:5000/matrspace", DockerConfigJSON: []byte(`{"auths":{"https://hub.matr.test:5000/v1/":{"auth":"` + base64.StdEncoding.EncodeToString([]byte("u:p")) + `","email":"x@example.com"}}}`)}},
		{"username and password without auth", map[string][]byte{
			"endpoint":          []byte("hub.matr.test:5000/matrspace"),
			".dockerconfigjson": []byte(`{"auths":{"hub.matr.test:5000":{"username":"u","password":"p"}},"credsStore":"desktop"}`),
		}, RegistryConfig{Endpoint: "hub.matr.test:5000/matrspace", DockerConfigJSON: []byte(`{"auths":{"hub.matr.test:5000":{"username":"u","password":"p"}},"credsStore":"desktop"}`)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := RegistryFromSecret(registrySecret(c.data))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
			// SecretData 是逆过程。
			d, err := got.SecretData()
			if err != nil {
				t.Fatal(err)
			}
			again, err := RegistryFromSecret(registrySecret(d))
			if err != nil || !reflect.DeepEqual(again, got) {
				t.Fatalf("round trip: %+v, %v", again, err)
			}
			if _, err := got.OCIEndpoint(); err != nil {
				t.Fatalf("OCIEndpoint: %v", err)
			}
		})
	}
}

// 每条规则一个失败的例子。
func TestRegistryFromSecretRejects(t *testing.T) {
	ca := testCAPEM(t)
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	ep := func(s string) map[string][]byte { return map[string][]byte{"endpoint": []byte(s)} }
	with := func(key string, v []byte) map[string][]byte {
		return map[string][]byte{"endpoint": []byte("hub.matr.test:5000/matrspace"), key: v}
	}
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	plainWith := func(key string, v []byte) map[string][]byte {
		return map[string][]byte{"endpoint": []byte("hub.matr.test/matrspace"), "plainHTTP": []byte("true"), key: v}
	}
	dockerKey := func(key string) map[string][]byte {
		return with(".dockerconfigjson", []byte(`{"auths":{"`+key+`":{"username":"u","password":"p"}}}`))
	}
	cases := []struct {
		name  string
		data  map[string][]byte
		match string
	}{
		{"no endpoint", map[string][]byte{}, "endpoint is empty"},
		{"empty endpoint", ep(""), "endpoint is empty"},
		{"no prefix", ep("hub.matr.test:5000"), "is not host[:port]/prefix"},
		{"trailing slash", ep("hub.matr.test:5000/matrspace/"), "is not host[:port]/prefix"},
		{"scheme", ep("https://hub.matr.test/matrspace"), "is not host[:port]/prefix"},
		{"uppercase", ep("Hub.matr.test/matrspace"), "is not host[:port]/prefix"},
		{"oci layout", ep("oci-layout:/var/lib/matr"), "is not host[:port]/prefix"},
		{"absolute path", ep("/etc/kubernetes"), "is not host[:port]/prefix"},
		{"tag", ep("hub.matr.test/matrspace:latest"), "is not host[:port]/prefix"},
		{"credentials in url", ep("user@hub.matr.test/matrspace"), "is not host[:port]/prefix"},
		{"ipv6", ep("[::1]:5000/matrspace"), "is not host[:port]/prefix"},
		{"too long", ep("hub.matr.test/" + strings.Repeat("a", 250)), "at most 255"},
		{"port zero", ep("hub.matr.test:0/matrspace"), "invalid port"},
		{"port too large", ep("hub.matr.test:65536/matrspace"), "invalid port"},
		{"port leading zero", ep("hub.matr.test:05000/matrspace"), "invalid port"},
		{"bad prefix", ep("hub.matr.test/matr..space"), "invalid prefix"},
		{"unexpected key", with("username", []byte("u")), `unexpected key "username"`},
		{"misnamed ca", with("ca.pem", ca), `unexpected key "ca.pem"`},
		{"plain http yes", with("plainHTTP", []byte("yes")), `must be "true" or "false"`},
		{"plain http TRUE", with("plainHTTP", []byte("TRUE")), `must be "true" or "false"`},
		{"plain http with ca", plainWith("ca.crt", ca), "ca.crt is set together with plainHTTP"},
		{"plain http with credentials", plainWith(".dockerconfigjson", testDockerConfig(t, "hub.matr.test", "u", "p")), ".dockerconfigjson is set together with plainHTTP"},
		{"ca not pem", with("ca.crt", []byte("not a certificate")), "contains no PEM certificate"},
		{"ca private key", with("ca.crt", append(bytes.Clone(ca), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})...)), `"PRIVATE KEY" PEM block`},
		{"ca garbage der", with("ca.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("x")})), "certificate 1"},
		{"docker not json", with(".dockerconfigjson", []byte("{")), ".dockerconfigjson"},
		{"docker no auths", with(".dockerconfigjson", []byte(`{}`)), "exactly one entry"},
		{"docker two hosts", with(".dockerconfigjson", []byte(`{"auths":{"hub.matr.test:5000":{"username":"u","password":"p"},"docker.io":{"username":"u","password":"p"}}}`)), "exactly one entry"},
		{"docker other host", with(".dockerconfigjson", testDockerConfig(t, "hub.matr.test", "u", "p")), `for "hub.matr.test", not for the registry hub.matr.test:5000`},
		// kubelet 比较 host 区分大小写：大写的键 agent 用得上，kubelet 却不把它用于镜像。
		{"docker uppercase host", dockerKey("HUB.matr.test:5000"), `for "HUB.matr.test:5000", not for the registry hub.matr.test:5000`},
		{"docker uppercase legacy key", dockerKey("https://HUB.matr.test:5000/v1/"), "not for the registry hub.matr.test:5000"},
		{"docker other port", dockerKey("hub.matr.test:5001"), "not for the registry"},
		// 带路径的键 kubelet 只用于该路径下的镜像。
		{"docker foreign path", dockerKey("hub.matr.test:5000/other"), "does not cover the registry prefix /matrspace"},
		{"docker path below the prefix", dockerKey("hub.matr.test:5000/matrspace/images"), "does not cover the registry prefix"},
		{"docker path not on a segment boundary", dockerKey("hub.matr.test:5000/matr"), "does not cover the registry prefix"},
		{"docker v2 without trailing slash", dockerKey("hub.matr.test:5000/v2"), "does not cover the registry prefix"},
		{"docker v2 with foreign path", dockerKey("https://hub.matr.test:5000/v2/other/"), "does not cover the registry prefix"},
		{"docker user info", dockerKey("u@hub.matr.test:5000"), "carries user info"},
		{"docker query", dockerKey("hub.matr.test:5000/?x=1"), "carries user info, a query or a fragment"},
		{"docker fragment", dockerKey("hub.matr.test:5000#x"), "carries user info, a query or a fragment"},
		{"docker other scheme", dockerKey("oci://hub.matr.test:5000"), "not for the registry"},
		{"docker identity token", with(".dockerconfigjson", []byte(`{"auths":{"hub.matr.test:5000":{"identitytoken":"t"}}}`)), "identitytoken and registrytoken are not supported"},
		{"docker registry token", with(".dockerconfigjson", []byte(`{"auths":{"hub.matr.test:5000":{"username":"u","password":"p","registrytoken":"t"}}}`)), "not supported"},
		{"docker auth not base64", with(".dockerconfigjson", []byte(`{"auths":{"hub.matr.test:5000":{"auth":"%%%"}}}`)), "auth is not base64"},
		{"docker auth without colon", with(".dockerconfigjson", []byte(`{"auths":{"hub.matr.test:5000":{"auth":"`+b64("user")+`"}}}`)), "auth is not base64(username:password)"},
		{"docker auth disagrees", with(".dockerconfigjson", []byte(`{"auths":{"hub.matr.test:5000":{"auth":"`+b64("u:p")+`","username":"other"}}}`)), "disagrees"},
		{"docker no password", with(".dockerconfigjson", []byte(`{"auths":{"hub.matr.test:5000":{"username":"u"}}}`)), "needs a username and a password"},
		{"docker empty auth pair", with(".dockerconfigjson", []byte(`{"auths":{"hub.matr.test:5000":{"auth":"`+b64(":")+`"}}}`)), "needs a username and a password"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := RegistryFromSecret(registrySecret(c.data))
			if !errors.Is(err, ErrRegistryInvalid) {
				t.Fatalf("error %v, want ErrRegistryInvalid", err)
			}
			if !strings.Contains(err.Error(), c.match) {
				t.Fatalf("error %q, want it to contain %q", err, c.match)
			}
		})
	}
}

// Secret 里的值不能让 agent 去读本地文件：形如 dir/sub 的 endpoint 即使在当前目录下恰好是一个离线包目录，
// 也按远端仓库处理（oci.ParseEndpoint 会把它当作包目录）。
func TestOCIEndpointNeverOpensLocalFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "pkg", "matrspace", "oci"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pkg", "matrspace", "oci", "oci-layout"), []byte(`{"imageLayoutVersion":"1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	if parsed, err := oci.ParseEndpoint("pkg/matrspace", oci.EndpointOptions{}); err != nil || !parsed.IsLayout() {
		t.Fatalf("precondition: ParseEndpoint should open the package directory, got %+v, %v", parsed, err)
	}
	ep, err := RegistryConfig{Endpoint: "pkg/matrspace"}.OCIEndpoint()
	if err != nil {
		t.Fatal(err)
	}
	if ep.IsLayout() || ep.Registry != "pkg" || ep.Prefix != "matrspace" {
		t.Fatalf("endpoint %+v, want the remote registry pkg with prefix matrspace", ep)
	}
	if _, err := (RegistryConfig{Endpoint: "oci-layout:" + dir}).OCIEndpoint(); !errors.Is(err, ErrRegistryInvalid) {
		t.Fatalf("oci-layout endpoint: %v", err)
	}
}

// 证书与凭据真的用上：TLS 加 basic 认证的仓库，只有 CA 与凭据都对才取得到 chart。
func TestOCIEndpointUsesCAAndCredentials(t *testing.T) {
	ctx := context.Background()
	reg := ocitest.NewRegistryWithOptions(t, ocitest.RegistryOptions{ReferrersAPI: true, TLS: true, Username: "matr-reader", Password: "pw"})
	pwFile := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(pwFile, []byte("pw"), 0o600); err != nil {
		t.Fatal(err)
	}
	pusher, err := oci.NewRegistry(reg.Host, "matrspace", oci.EndpointOptions{CAFile: reg.CAFile, Username: "matr-reader", PasswordFile: pwFile})
	if err != nil {
		t.Fatal(err)
	}
	desc, tgz := pushTestChart(t, pusher, testChartRepo, "0.1.0")
	ca, err := os.ReadFile(reg.CAFile)
	if err != nil {
		t.Fatal(err)
	}
	endpoint := reg.Host + "/matrspace"

	good := RegistryConfig{Endpoint: endpoint, CA: ca, DockerConfigJSON: testDockerConfig(t, reg.Host, "matr-reader", "pw")}
	ep, err := good.OCIEndpoint()
	if err != nil {
		t.Fatal(err)
	}
	if _, b, err := FetchChart(ctx, ep, refOf(desc)); err != nil || !bytes.Equal(b, tgz) {
		t.Fatalf("fetch with CA and credentials: %v", err)
	}
	if !slices.ContainsFunc(reg.UserAgents(), func(ua string) bool {
		return strings.HasPrefix(ua, "matr-agent/") && strings.HasSuffix(ua, " component")
	}) {
		t.Fatalf("no request carried the matr-agent component User-Agent: %v", reg.UserAgents())
	}

	for name, cfg := range map[string]RegistryConfig{
		"no CA":          {Endpoint: endpoint, DockerConfigJSON: good.DockerConfigJSON},
		"other CA":       {Endpoint: endpoint, CA: testCAPEM(t), DockerConfigJSON: good.DockerConfigJSON},
		"no credentials": {Endpoint: endpoint, CA: ca},
		"wrong password": {Endpoint: endpoint, CA: ca, DockerConfigJSON: testDockerConfig(t, reg.Host, "matr-reader", "nope")},
	} {
		ep, err := cfg.OCIEndpoint()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := ResolveChart(ctx, ep, refOf(desc)); !errors.Is(err, ErrChartFetch) || errors.Is(err, ErrChartInvalid) {
			t.Fatalf("%s: %v, want ErrChartFetch", name, err)
		}
	}
}

func TestLoadRegistry(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	data := map[string][]byte{"endpoint": []byte("hub.matr.test:5000/matrspace")}

	got, err := LoadRegistry(ctx, fake.NewClientBuilder().WithScheme(scheme).WithObjects(registrySecret(data)).Build(), "matr-system")
	if err != nil || got.Endpoint != "hub.matr.test:5000/matrspace" {
		t.Fatalf("LoadRegistry = %+v, %v", got, err)
	}
	if _, err := LoadRegistry(ctx, fake.NewClientBuilder().WithScheme(scheme).Build(), "matr-system"); !errors.Is(err, ErrRegistryNotConfigured) {
		t.Fatalf("absent: %v", err)
	}
	bad := registrySecret(map[string][]byte{"endpoint": []byte("nope")})
	if _, err := LoadRegistry(ctx, fake.NewClientBuilder().WithScheme(scheme).WithObjects(bad).Build(), "matr-system"); !errors.Is(err, ErrRegistryInvalid) {
		t.Fatalf("invalid: %v", err)
	}
	unavailable := apierrors.NewServiceUnavailable("etcd")
	c := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
		Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
			return unavailable
		},
	}).Build()
	_, err = LoadRegistry(ctx, c, "matr-system")
	if !errors.Is(err, unavailable) || errors.Is(err, ErrRegistryNotConfigured) || errors.Is(err, ErrRegistryInvalid) {
		t.Fatalf("API error must be passed through for a retry, got %v", err)
	}
}

func TestEndpointCache(t *testing.T) {
	var warnings []string
	c := &EndpointCache{Log: funcr.New(func(prefix, args string) { warnings = append(warnings, args) }, funcr.Options{})}
	a := RegistryConfig{Endpoint: "hub.matr.test:5000/matrspace"}
	e1, err := c.Endpoint(a)
	if err != nil {
		t.Fatal(err)
	}
	e2, err := c.Endpoint(RegistryConfig{Endpoint: "hub.matr.test:5000/matrspace"})
	if err != nil {
		t.Fatal(err)
	}
	if e1 != e2 {
		t.Fatal("same configuration should reuse the endpoint")
	}
	e3, err := c.Endpoint(RegistryConfig{Endpoint: "hub.matr.test:5000/matrspace", CA: testCAPEM(t)})
	if err != nil {
		t.Fatal(err)
	}
	if e3 == e1 {
		t.Fatal("changed configuration should build a new endpoint")
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	plain := RegistryConfig{Endpoint: "127.0.0.1:5000/matrspace", PlainHTTP: true}
	for range 2 {
		ep, err := c.Endpoint(plain)
		if err != nil || !ep.PlainHTTP {
			t.Fatalf("plain endpoint %+v, %v", ep, err)
		}
	}
	if len(warnings) != 2 || !strings.Contains(warnings[0], "plain HTTP") {
		t.Fatalf("want a warning on every use of a plain-HTTP registry, got %v", warnings)
	}
	if _, err := c.Endpoint(RegistryConfig{Endpoint: "bad"}); !errors.Is(err, ErrRegistryInvalid) {
		t.Fatalf("invalid configuration: %v", err)
	}
	// 失败不覆盖已缓存的端点。
	if again, err := c.Endpoint(plain); err != nil || again.Registry != "127.0.0.1:5000" {
		t.Fatalf("after a failure: %+v, %v", again, err)
	}
	var zero EndpointCache
	if _, err := zero.Endpoint(a); err != nil {
		t.Fatalf("zero EndpointCache: %v", err)
	}
}

func TestDockerConfigJSON(t *testing.T) {
	b := testDockerConfig(t, testRegistryHost, "matr-reader", "a:b")
	cred, err := parseDockerConfig(b, testRegistryHost, "matrspace")
	if err != nil {
		t.Fatal(err)
	}
	if cred.Username != "matr-reader" || cred.Password != "a:b" {
		t.Fatalf("credential %+v", cred)
	}
	for _, c := range [][2]string{{"", "p"}, {"u", ""}, {"u:x", "p"}} {
		if _, err := DockerConfigJSON(testRegistryHost, c[0], c[1]); err == nil {
			t.Errorf("DockerConfigJSON(%q, %q) accepted", c[0], c[1])
		}
	}
}

// .dockerconfigjson 的键按 kubelet 的读法核对：接受的键 kubelet 都会用于 host/prefix 下的镜像。
func TestCheckDockerConfigKey(t *testing.T) {
	cases := []struct {
		key, host, prefix string
		ok                bool
	}{
		{"hub.matr.test:5000", "hub.matr.test:5000", "matrspace", true},
		{"https://hub.matr.test:5000", "hub.matr.test:5000", "matrspace", true},
		{"http://hub.matr.test:5000/", "hub.matr.test:5000", "matrspace", true},
		{"https://hub.matr.test:5000/v1/", "hub.matr.test:5000", "matrspace", true},
		{"https://hub.matr.test:5000/v2/", "hub.matr.test:5000", "matrspace", true},
		// kubelet 去掉 /v2 后余下 /matrspace，正是前缀。
		{"https://hub.matr.test:5000/v2/matrspace", "hub.matr.test:5000", "matrspace", true},
		{"hub.matr.test:5000/matrspace", "hub.matr.test:5000", "matrspace", true},
		{"hub.matr.test:5000/matrspace/", "hub.matr.test:5000", "matrspace", true},
		{"registry.example.com/team", "registry.example.com", "team/matrspace", true},
		{"registry.example.com/team/matrspace", "registry.example.com", "team/matrspace", true},

		{"HUB.matr.test:5000", "hub.matr.test:5000", "matrspace", false},
		{"hub.matr.test", "hub.matr.test:5000", "matrspace", false},
		{"hub.matr.test:5000", "hub.matr.test", "matrspace", false},
		{"*.matr.test:5000", "hub.matr.test:5000", "matrspace", false},
		{"hub.matr.test:5000/matrspace2", "hub.matr.test:5000", "matrspace", false},
		{"hub.matr.test:5000/matrspace//", "hub.matr.test:5000", "matrspace", false},
		{"registry.example.com/team/matrspace/images", "registry.example.com", "team/matrspace", false},
		{"registry.example.com/other", "registry.example.com", "team/matrspace", false},
		{"https://hub.matr.test:5000/v3/", "hub.matr.test:5000", "matrspace", false},
		{"HTTPS://hub.matr.test:5000", "hub.matr.test:5000", "matrspace", false},
		{"", "hub.matr.test:5000", "matrspace", false},
		{"https://hub.matr.test:5000/%zz", "hub.matr.test:5000", "matrspace", false},
	}
	for _, c := range cases {
		err := checkDockerConfigKey(c.key, c.host, c.prefix)
		if (err == nil) != c.ok {
			t.Errorf("checkDockerConfigKey(%q, %q, %q) = %v, want ok=%v", c.key, c.host, c.prefix, err, c.ok)
		}
	}
}

// matr-registry 来自 Secret：解析不能崩溃；接受的配置一定能构造端点（且不是本地 layout），SecretData
// 写回去再读得到同一份配置。
func FuzzRegistryFromSecret(f *testing.F) {
	ca := testCAPEM(f)
	f.Add("hub.matr.test:5000/matrspace", ca, testDockerConfig(f, testRegistryHost, "u", "p"), "")
	f.Add("127.0.0.1:5000/m", []byte(nil), []byte(nil), "true")
	f.Add("hub.matr.test/m", []byte("x"), []byte(`{"auths":{"hub.matr.test":{"auth":"dTpw"}}}`), "false")
	f.Add("oci-layout:/x", []byte(nil), []byte(`{"auths":null}`), "")
	f.Add("127.0.0.1:5000/m", []byte(nil), testDockerConfig(f, "127.0.0.1:5000", "u", "p"), "true")
	f.Add("hub.matr.test:5000/m", []byte(nil), []byte(`{"auths":{"https://hub.matr.test:5000/v2/m/":{"username":"u","password":"p"}}}`), "")
	f.Fuzz(func(t *testing.T, endpoint string, caPEM, docker []byte, plain string) {
		data := map[string][]byte{"endpoint": []byte(endpoint)}
		if len(caPEM) > 0 {
			data["ca.crt"] = caPEM
		}
		if len(docker) > 0 {
			data[".dockerconfigjson"] = docker
		}
		if plain != "" {
			data["plainHTTP"] = []byte(plain)
		}
		r, err := RegistryFromSecret(registrySecret(data))
		if err != nil {
			if !errors.Is(err, ErrRegistryInvalid) {
				t.Fatalf("error %v does not wrap ErrRegistryInvalid", err)
			}
			return
		}
		if r.PlainHTTP && (len(r.CA) > 0 || len(r.DockerConfigJSON) > 0) {
			t.Fatalf("accepted plain HTTP together with a CA or credentials: %+v", r)
		}
		ep, err := r.OCIEndpoint()
		if err != nil {
			t.Fatalf("accepted configuration without an endpoint: %v", err)
		}
		if ep.IsLayout() || ep.Registry != r.Host() || ep.String() != r.Endpoint {
			t.Fatalf("endpoint %+v for %q", ep, r.Endpoint)
		}
		d, err := r.SecretData()
		if err != nil {
			t.Fatal(err)
		}
		again, err := RegistryFromSecret(registrySecret(d))
		if err != nil || !reflect.DeepEqual(again, r) {
			t.Fatalf("round trip: %+v, %v", again, err)
		}
	})
}
