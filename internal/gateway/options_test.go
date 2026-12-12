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

package gateway

import (
	"flag"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/gateway/console"
)

// 拆成 options_*.go 之后，业务端口的参数名与默认值与 v0.3.0-alpha.1 相同（chart 与 hack 脚本按名字传参）。
// 新的一组参数在这里加一行。
func TestOptionsFlagsUnchanged(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	o := DefaultOptions()
	o.BindFlags(fs)

	got := map[string]string{}
	fs.VisitAll(func(f *flag.Flag) { got[f.Name] = f.DefValue })
	want := map[string]string{
		"bind-address":             ":8443",
		"tls-cert-file":            "",
		"tls-private-key-file":     "",
		"insecure-serve-plaintext": "false",
		"external-url":             "",
		"auth-url":                 "",
		"dev-allowed-origins":      "",
		"console-assets-dir":       console.DefaultAssetsDir,
		"shutdown-timeout":         (30 * time.Second).String(),
		"assertion-max-bytes":      "65536",
	}
	if !maps.Equal(got, want) {
		t.Fatalf("参数与默认值 = %v，期望 %v", got, want)
	}

	// 参数经提升的字段写进各组。
	if err := fs.Parse([]string{
		"--bind-address=:9443", "--tls-cert-file=c.pem", "--tls-private-key-file=k.pem",
		"--external-url=https://hub.example.internal", "--dev-allowed-origins=https://a.example, https://b.example",
		"--console-assets-dir=", "--shutdown-timeout=5s", "--assertion-max-bytes=131072",
	}); err != nil {
		t.Fatal(err)
	}
	if o.BindAddress != ":9443" || o.TLSCertFile != "c.pem" || o.TLSKeyFile != "k.pem" || o.InsecureServePlaintext ||
		o.ExternalURL != "https://hub.example.internal" || o.ConsoleAssetsDir != "" || o.ShutdownTimeout != 5*time.Second ||
		!slices.Equal(o.DevAllowedOrigins, []string{"https://a.example", "https://b.example"}) || o.AssertionMaxBytes != 131072 {
		t.Fatalf("参数没有写进 Options：%+v", o)
	}
	if err := o.Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
}

// Validate 按组的顺序报第一个错误：监听地址、TLS、Origin，与拆分之前的检查顺序相同。
func TestOptionsValidateOrder(t *testing.T) {
	o := DefaultOptions()
	o.ExternalURL = "http://not-https.example"
	if err := o.Validate(); err == nil || !strings.Contains(err.Error(), "--tls-cert-file") {
		t.Fatalf("没有证书时应先报 TLS 的错误，得到 %v", err)
	}
	o.InsecureServePlaintext = true
	if err := o.Validate(); err == nil || !strings.Contains(err.Error(), "--external-url") {
		t.Fatalf("TLS 通过后应报 --external-url 的错误，得到 %v", err)
	}
	o.BindAddress = ""
	if err := o.Validate(); err == nil || !strings.Contains(err.Error(), "--bind-address") {
		t.Fatalf("监听地址为空时应最先报它，得到 %v", err)
	}
}

// --assertion-max-bytes 的默认值是 64 KiB（决定 K-4），小到签不出普通断言的值拒绝。
func TestAssertionMaxBytes(t *testing.T) {
	o := DefaultOptions()
	o.InsecureServePlaintext = true
	if o.AssertionMaxBytes != 65536 {
		t.Fatalf("默认值 = %d，期望 65536", o.AssertionMaxBytes)
	}
	o.AssertionMaxBytes = 1024
	if err := o.Validate(); err == nil || !strings.Contains(err.Error(), "--assertion-max-bytes") {
		t.Fatalf("过小的上限应报错，得到 %v", err)
	}
}
