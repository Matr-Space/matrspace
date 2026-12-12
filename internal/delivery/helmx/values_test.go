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

package helmx

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

var testFacts = ClusterFacts{Name: "edge-1", ID: "c-6c1f4b2e9a7d", Type: ClusterTypeManaged}

// TestPlatformValuesBytes 钉住平台块的字节：hub 渲染、bootstrap 与 agent 的核对都依赖它逐字节相同（集成
// 计划 §12.2.1）。改这个期望值等于改 values 的契约，要同时改 chart。
func TestPlatformValuesBytes(t *testing.T) {
	got, err := json.Marshal(PlatformValues("gpu", testFacts, "hub.matr.test:5000/matrspace", true, PodSecurityPrivileged))
	if err != nil {
		t.Fatal(err)
	}
	const block = `{"bundle":"gpu","cluster":{"id":"c-6c1f4b2e9a7d","name":"edge-1","type":"Managed"},` +
		`"imagePullSecrets":[{"name":"matr-registry-pull"}],"imageRegistry":"hub.matr.test:5000/matrspace/images",` +
		`"namespace":{"podSecurity":"privileged"}}`
	want := `{"global":{"matrspace":` + block + `},"matrspace":` + block + `}`
	if string(got) != want {
		t.Fatalf("PlatformValues bytes:\n got %s\nwant %s", got, want)
	}
	// 同样的输入逐字节相同，与调用次数无关。
	again, _ := json.Marshal(PlatformValues("gpu", testFacts, "hub.matr.test:5000/matrspace", true, PodSecurityPrivileged))
	if string(again) != string(got) {
		t.Fatal("PlatformValues is not deterministic")
	}
}

func TestPlatformValuesDefaults(t *testing.T) {
	v := PlatformValues("e2e-probe", ClusterFacts{Type: ClusterTypeHub}, "", false, "")
	p, err := ParsePlatform(roundTrip(t, v))
	if err != nil {
		t.Fatal(err)
	}
	if p.PodSecurity != DefaultPodSecurity || p.ImageRegistry != "" || len(p.PullSecrets) != 0 || p.Bundle != "e2e-probe" || p.Cluster.Type != ClusterTypeHub {
		t.Fatalf("defaults: %+v", p)
	}
	// 两份块互不共享：改一份不影响另一份。
	v[ValuesKey].(map[string]any)[keyBundle] = "changed"
	if v[GlobalKey].(map[string]any)[ValuesKey].(map[string]any)[keyBundle] != "e2e-probe" {
		t.Fatal("matrspace and global.matrspace share a map")
	}
}

func TestImageRegistry(t *testing.T) {
	for in, want := range map[string]string{
		"hub.matr.test:5000/matrspace":  "hub.matr.test:5000/matrspace/images",
		"hub.matr.test:5000/matrspace/": "hub.matr.test:5000/matrspace/images",
		"":                              "",
	} {
		if got := ImageRegistry(in); got != want {
			t.Errorf("ImageRegistry(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckUserValues(t *testing.T) {
	for _, tc := range []struct {
		desc string
		vals map[string]any
		ok   bool
	}{
		{"empty", map[string]any{}, true},
		{"ordinary keys", map[string]any{"driver": map[string]any{"enabled": false}, "global": map[string]any{"imageTag": "x"}}, true},
		{"top-level matrspace", map[string]any{"matrspace": map[string]any{}}, false},
		{"global.matrspace", map[string]any{"global": map[string]any{"matrspace": "x"}}, false},
		{"global not an object", map[string]any{"global": "x"}, false},
	} {
		err := CheckUserValues(tc.vals)
		if (err == nil) != tc.ok {
			t.Errorf("%s: CheckUserValues = %v, want ok=%v", tc.desc, err, tc.ok)
		}
	}
	if err := CheckUserValues(map[string]any{"matrspace": 1}); !errors.Is(err, ErrReservedValues) {
		t.Errorf("error %v is not ErrReservedValues", err)
	}
}

func TestWithPlatformValues(t *testing.T) {
	user := map[string]any{"replicas": 2.0, "global": map[string]any{"imagePullPolicy": "IfNotPresent"}}
	platform := PlatformValues("observability", testFacts, "reg.example:443/p", true, PodSecurityRestricted)
	out, err := WithPlatformValues(user, platform)
	if err != nil {
		t.Fatal(err)
	}
	if out["replicas"] != 2.0 {
		t.Errorf("user key lost: %v", out)
	}
	g := out[GlobalKey].(map[string]any)
	if g["imagePullPolicy"] != "IfNotPresent" {
		t.Errorf("user global key lost: %v", g)
	}
	if !reflect.DeepEqual(g[ValuesKey], platform[ValuesKey]) || !reflect.DeepEqual(out[ValuesKey], platform[ValuesKey]) {
		t.Errorf("platform block not placed: %v", out)
	}
	// 用户的 map 没被改。
	if _, ok := user[ValuesKey]; ok {
		t.Error("WithPlatformValues modified the user values")
	}
	if _, ok := user[GlobalKey].(map[string]any)[ValuesKey]; ok {
		t.Error("WithPlatformValues modified the user's global map")
	}
	if _, err := WithPlatformValues(map[string]any{"matrspace": 1}, platform); !errors.Is(err, ErrReservedValues) {
		t.Errorf("reserved key accepted: %v", err)
	}
	if _, err := WithPlatformValues(user, map[string]any{}); err == nil {
		t.Error("platform without a block accepted")
	}
	if _, err := ParsePlatform(roundTrip(t, out)); err != nil {
		t.Errorf("merged values do not parse: %v", err)
	}
}

func TestParsePlatform(t *testing.T) {
	good := func() map[string]any {
		return roundTrip(t, PlatformValues("gpu", testFacts, "reg.example/p", true, PodSecurityBaseline))
	}
	for _, tc := range []struct {
		desc   string
		mutate func(v map[string]any)
	}{
		{"no block", func(v map[string]any) { delete(v, ValuesKey) }},
		{"block not an object", func(v map[string]any) { v[ValuesKey] = "x" }},
		{"global not an object", func(v map[string]any) { v[GlobalKey] = []any{} }},
		{"global copy differs", func(v map[string]any) {
			v[GlobalKey].(map[string]any)[ValuesKey].(map[string]any)[keyImageRegistry] = "evil.example/images"
		}},
		{"imageRegistry missing", func(v map[string]any) { delete(v[ValuesKey].(map[string]any), keyImageRegistry) }},
		{"imageRegistry not a string", func(v map[string]any) { v[ValuesKey].(map[string]any)[keyImageRegistry] = 1.0 }},
		{"bundle missing", func(v map[string]any) { delete(v[ValuesKey].(map[string]any), keyBundle) }},
		{"namespace missing", func(v map[string]any) { delete(v[ValuesKey].(map[string]any), keyNamespace) }},
		{"podSecurity invalid", func(v map[string]any) {
			v[ValuesKey].(map[string]any)[keyNamespace] = map[string]any{keyPodSecurity: "none"}
		}},
	} {
		v := good()
		// global 与 matrspace 同步修改的用例只改一处，其余用例两处一起改，免得落到“副本不同”的分支。
		if tc.desc != "global copy differs" && tc.desc != "global not an object" {
			delete(v, GlobalKey)
		}
		tc.mutate(v)
		if _, err := ParsePlatform(v); err == nil {
			t.Errorf("%s: ParsePlatform accepted %v", tc.desc, v)
		}
	}
	p, err := ParsePlatform(good())
	if err != nil {
		t.Fatal(err)
	}
	want := Platform{ImageRegistry: "reg.example/p/images", Bundle: "gpu", PodSecurity: PodSecurityBaseline,
		PullSecrets: []string{RegistryPullSecretName}, Cluster: testFacts}
	if !reflect.DeepEqual(p, want) {
		t.Fatalf("ParsePlatform = %+v, want %+v", p, want)
	}
}

// roundTrip 经 JSON 编解码一次，得到 agent 从 values Secret 里读出的形态。
func roundTrip(t *testing.T, v map[string]any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}
