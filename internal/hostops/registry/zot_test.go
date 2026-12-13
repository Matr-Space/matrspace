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

package registry

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite the golden files under testdata/")

// checkGolden 把 got 与 testdata/<name> 逐字节比较；带 -update 时重写金样。
func checkGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	p := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(p, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("output differs from golden file %s (go test -run %s -update rewrites it):\n%s", p, t.Name(), got)
	}
}

// TestRenderZotConfigGolden：默认配置与金样逐字节相同（supplychain §17.1）。
func TestRenderZotConfigGolden(t *testing.T) {
	got, err := RenderZotConfig(ZotConfig{})
	if err != nil {
		t.Fatal(err)
	}
	checkGolden(t, "config.json", got)
}

// zotKeys 是 zot v2.1.24 认得的配置键（pkg/api/config/config.go 的字段名，viper 读取时不区分大小写）。* 是
// map 的任意键，[] 是数组元素。zot 经 viper 读配置，拼错的键被悄悄忽略：保留策略里把 deleteUntagged 拼错，
// zot 就按缺省“删除未打标签的清单”处理，多架构索引的子清单与签名会被回收。所以逐个键对照源码。
var zotKeys = map[string]bool{
	"distspecversion":                              true,
	"storage.rootdirectory":                        true,
	"storage.dedupe":                               true,
	"storage.gc":                                   true,
	"storage.gcdelay":                              true,
	"storage.gcinterval":                           true,
	"storage.retention.dryrun":                     true,
	"storage.retention.delay":                      true,
	"storage.retention.policies[].repositories[]":  true,
	"storage.retention.policies[].deletereferrers": true,
	"storage.retention.policies[].deleteuntagged":  true,
	"http.address":                                 true,
	"http.port":                                    true,
	"http.realm":                                   true,
	"http.tls.cert":                                true,
	"http.tls.key":                                 true,
	"http.auth.htpasswd.path":                      true,
	"http.accesscontrol.repositories.*.policies[].users[]":   true,
	"http.accesscontrol.repositories.*.policies[].actions[]": true,
	"http.accesscontrol.repositories.*.defaultpolicy[]":      true,
	"http.accesscontrol.adminpolicy.users[]":                 true,
	"http.accesscontrol.adminpolicy.actions[]":               true,
	"http.compat[]": true,
	"log.level":     true,
}

// leafKeys 列出 JSON 里每个叶子（含空数组、空对象）的键路径，按 zotKeys 的写法。
func leafKeys(prefix string, v any, out map[string]bool) {
	switch x := v.(type) {
	case map[string]any:
		if len(x) == 0 {
			out[prefix] = true
		}
		for k, val := range x {
			key := strings.ToLower(k)
			if strings.HasSuffix(prefix, "accesscontrol.repositories") {
				key = "*"
			}
			p := key
			if prefix != "" {
				p = prefix + "." + key
			}
			leafKeys(p, val, out)
		}
	case []any:
		if len(x) == 0 {
			out[prefix+"[]"] = true
		}
		for _, val := range x {
			leafKeys(prefix+"[]", val, out)
		}
	default:
		out[prefix] = true
	}
}

// TestRenderZotConfigKeys：输出里的每个键都是 zot 认得的；把空的 policies 数组当成叶子时也在表里。
func TestRenderZotConfigKeys(t *testing.T) {
	raw, err := RenderZotConfig(ZotConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	leafKeys("", v, keys)
	known := map[string]bool{"http.accesscontrol.repositories.*.policies[]": true} // "**" 的空策略
	for k := range zotKeys {
		known[k] = true
	}
	var unknown []string
	for k := range keys {
		if !known[k] {
			unknown = append(unknown, k)
		}
	}
	sort.Strings(unknown)
	if len(unknown) > 0 {
		t.Errorf("keys zot v2.1.24 does not know (silently ignored): %v", unknown)
	}
}

// renderedConfig 是测试读回的配置。
type renderedConfig struct {
	Storage struct {
		RootDirectory string
		Dedupe, GC    bool
		GCDelay       string
		GCInterval    string
		Retention     struct {
			DryRun   bool
			Delay    string
			Policies []map[string]any
		}
	}
	HTTP struct {
		Address, Port, Realm string
		TLS                  map[string]string
		Auth                 map[string]any
		AccessControl        struct {
			Repositories map[string]struct {
				Policies []struct {
					Users, Actions []string
				}
				DefaultPolicy []string
			}
			AdminPolicy struct{ Users, Actions []string }
		}
		Compat []string
	}
	Log struct{ Level string }
}

func decodeConfig(t *testing.T, raw []byte) renderedConfig {
	t.Helper()
	var c renderedConfig
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

// TestRenderZotConfigPolicy 不只靠金样，逐项核对 supplychain §12.2 的安全要求：金样被 -update 改坏时这里还挡得住。
func TestRenderZotConfigPolicy(t *testing.T) {
	raw, err := RenderZotConfig(ZotConfig{Prefix: "mirror/matrspace", Port: 5443, ConfigDir: "/srv/reg/etc", DataDir: "/srv/reg/data",
		GCDelay: time.Minute, GCInterval: time.Minute, RetentionDelay: 90 * time.Second, LogLevel: "debug"})
	if err != nil {
		t.Fatal(err)
	}
	c := decodeConfig(t, raw)

	if c.Storage.RootDirectory != "/srv/reg/data" || !c.Storage.GC || !c.Storage.Dedupe {
		t.Errorf("storage = %+v", c.Storage)
	}
	for _, d := range []string{c.Storage.GCDelay, c.Storage.GCInterval, c.Storage.Retention.Delay} {
		if _, err := time.ParseDuration(d); err != nil {
			t.Errorf("duration %q does not parse: %v", d, err)
		}
	}
	if c.Storage.GCDelay != "1m" || c.Storage.Retention.Delay != "90s" {
		t.Errorf("durations = %s, %s", c.Storage.GCDelay, c.Storage.Retention.Delay)
	}
	if c.Storage.Retention.DryRun {
		t.Error("retention dryRun must be false (the policy is meant to be in effect)")
	}
	var covered []string
	for _, p := range c.Storage.Retention.Policies {
		if p["deleteUntagged"] != false || p["deleteReferrers"] != false {
			t.Errorf("retention policy %v deletes untagged manifests or referrers", p)
		}
		if _, ok := p["keepTags"]; ok {
			t.Errorf("retention policy %v has keepTags: tags would become subject to deletion", p)
		}
		for _, r := range p["repositories"].([]any) {
			covered = append(covered, r.(string))
		}
	}
	if !slices.Equal(covered, []string{"mirror/matrspace/**", "**"}) {
		t.Errorf("retention covers %v", covered)
	}

	h := c.HTTP
	if h.Address != "0.0.0.0" || h.Port != "5443" || h.Realm != "matrspace" {
		t.Errorf("http = %s:%s realm %s", h.Address, h.Port, h.Realm)
	}
	if h.TLS["cert"] != "/srv/reg/etc/tls.crt" || h.TLS["key"] != "/srv/reg/etc/tls.key" {
		t.Errorf("tls = %v", h.TLS)
	}
	if len(h.Auth) != 1 || h.Auth["htpasswd"].(map[string]any)["path"] != "/srv/reg/etc/htpasswd" {
		t.Errorf("auth = %v (only htpasswd; no bearer, which bypasses accessControl)", h.Auth)
	}
	ac := h.AccessControl
	if len(ac.AdminPolicy.Users) != 0 || len(ac.AdminPolicy.Actions) != 0 {
		t.Errorf("admin policy = %+v, want none", ac.AdminPolicy)
	}
	if len(ac.Repositories) != 2 {
		t.Errorf("repositories = %v", ac.Repositories)
	}
	rest := ac.Repositories["**"]
	if len(rest.Policies) != 0 || len(rest.DefaultPolicy) != 0 {
		t.Errorf(`"**" grants %+v`, rest)
	}
	plat := ac.Repositories["mirror/matrspace/**"]
	if len(plat.DefaultPolicy) != 0 {
		t.Errorf("platform default policy = %v, want none", plat.DefaultPolicy)
	}
	grants := map[string][]string{}
	for _, p := range plat.Policies {
		for _, u := range p.Users {
			grants[u] = append(grants[u], p.Actions...)
		}
		if slices.Contains(p.Actions, "delete") {
			t.Errorf("policy %+v allows delete on platform content", p)
		}
	}
	if !slices.Equal(grants[ImportUser], []string{"read", "create", "update"}) || !slices.Equal(grants[ReaderUser], []string{"read"}) || len(grants) != 2 {
		t.Errorf("grants = %v", grants)
	}
	// 上游镜像的 docker schema 2 manifest 原样推进来要这一项（决定 K-100、K-108）；缺了 zot 回 415，mirror push 失败。
	// test/integration/supplychain 的 TestZotDockerSchema2Compat 在真实的 zot 上核对有它能推、没它被拒。
	if !slices.Equal(h.Compat, []string{"docker2s2"}) {
		t.Errorf("http.compat = %q, want [docker2s2] (docker schema 2 manifests of upstream images are stored as-is)", h.Compat)
	}
	if c.Log.Level != "debug" {
		t.Errorf("log level = %q", c.Log.Level)
	}
}

// TestRenderZotConfigInvalid：不合法的输入在渲染时就报错。
func TestRenderZotConfigInvalid(t *testing.T) {
	cases := []struct {
		name string
		c    ZotConfig
		want string
	}{
		{"hostname listen", ZotConfig{ListenAddress: "localhost"}, "not an IP address"},
		{"zoned listen", ZotConfig{ListenAddress: "fe80::1%eth0"}, "not an IP address"},
		{"port", ZotConfig{Port: 70000}, "port 70000"},
		{"relative data dir", ZotConfig{DataDir: "var/lib/x"}, "data directory"},
		{"unclean config dir", ZotConfig{ConfigDir: "/etc/../etc/x"}, "config directory"},
		{"root data dir", ZotConfig{DataDir: "/"}, "data directory"},
		{"config dir inside the data dir", ZotConfig{ConfigDir: "/srv/reg/etc", DataDir: "/srv/reg"}, "must not be the same or nested"},
		{"data dir inside the config dir", ZotConfig{ConfigDir: "/srv/reg", DataDir: "/srv/reg/data"}, "must not be the same or nested"},
		{"same config and data dir", ZotConfig{ConfigDir: "/srv/reg", DataDir: "/srv/reg"}, "must not be the same or nested"},
		{"uppercase prefix", ZotConfig{Prefix: "MatrSpace"}, "prefix"},
		{"empty prefix component", ZotConfig{Prefix: "a//b"}, "prefix"},
		{"glob in prefix", ZotConfig{Prefix: "a/*"}, "prefix"},
		{"negative gc delay", ZotConfig{GCDelay: -time.Second}, "gc delay"},
		{"log level", ZotConfig{LogLevel: "trace"}, "log level"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := RenderZotConfig(tc.c)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

// TestPathsOverlap：按路径段比较，同名前缀不算包含；根目录包含一切。
func TestPathsOverlap(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"/srv/reg", "/srv/reg", true},
		{"/srv/reg/etc", "/srv/reg", true},
		{"/srv/reg", "/srv/reg/etc", true},
		{"/srv/reg2", "/srv/reg", false},
		{"/srv/reg", "/srv/reg2", false},
		{"/srv/a", "/srv/b", false},
		{"/", "/etc", true},
		{"/etc/matrspace/registry", "/var/lib/matrspace/registry", false},
	} {
		if got := pathsOverlap(tc.a, tc.b); got != tc.want {
			t.Errorf("pathsOverlap(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
	// 不重叠的自定义目录照常渲染。
	if _, err := RenderZotConfig(ZotConfig{ConfigDir: "/srv/reg", DataDir: "/srv/reg2"}); err != nil {
		t.Errorf("sibling directories rejected: %v", err)
	}
}

func TestFormatDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		time.Hour: "1h", 24 * time.Hour: "24h", time.Minute: "1m", 90 * time.Minute: "90m", 90 * time.Second: "90s",
		1500 * time.Millisecond: "1.5s",
	} {
		if got := formatDuration(d); got != want {
			t.Errorf("formatDuration(%s) = %q, want %q", d, got, want)
		}
		if back, err := time.ParseDuration(formatDuration(d)); err != nil || back != d {
			t.Errorf("formatDuration(%s) does not round-trip: %v %v", d, back, err)
		}
	}
}
