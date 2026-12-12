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

package v1alpha1

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"sigs.k8s.io/yaml"

	opsv1alpha1 "matrspace.com/matrspace/api/ops/v1alpha1"
)

// TestEpochRefMatchesKernel 确认本组的 EpochRef 与内核 ops 组的 EpochRef 在线上是同一个形状：provider
// 把 HubEpoch/current 抄进 HostTask 与 HostAction，主机 agent 拿它与 /host/v1/info 的纪元比较。
func TestEpochRefMatchesKernel(t *testing.T) {
	ours, err := json.Marshal(EpochRef{Sequence: 1794470400, ID: "b81f0a2c93c2"})
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := json.Marshal(opsv1alpha1.EpochRef{Sequence: 1794470400, ID: "b81f0a2c93c2"})
	if err != nil {
		t.Fatal(err)
	}
	if string(ours) != string(theirs) {
		t.Fatalf("线上形状不同：%s 与 %s", ours, theirs)
	}
	a, b := reflect.TypeFor[EpochRef](), reflect.TypeFor[opsv1alpha1.EpochRef]()
	if a.NumField() != b.NumField() {
		t.Fatalf("字段数不同：%d 与 %d", a.NumField(), b.NumField())
	}
	for i := range a.NumField() {
		if a.Field(i).Tag.Get("json") != b.Field(i).Tag.Get("json") || a.Field(i).Type != b.Field(i).Type {
			t.Errorf("第 %d 个字段不同：%v 与 %v", i, a.Field(i), b.Field(i))
		}
	}
}

// TestWireShape 钉住几处线上形状：可选的结构体字段不发空对象（omitzero），HostPool 不带 spec 时由
// apiserver 按 {} 补全默认值，Retire 这个没有参数的成员仍以 {} 出现，CEL 的 has() 才看得到它。
func TestWireShape(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want string
	}{
		{"空的 Host 不带 status", Host{}, `{"metadata":{},"spec":{"hostname":"","pool":"","bootstrap":{"method":""}}}`},
		{"空的 HostPool 不带 spec 与 status", HostPool{}, `{"metadata":{}}`},
		{"Retire", HostOperation{Type: OperationRetire, Retire: &RetireOp{}}, `{"type":"Retire","retire":{}}`},
		{"没有资格的 roles 不出现", HostSpec{Hostname: "h", Pool: "p", Bootstrap: HostBootstrap{Method: BootstrapScript}},
			`{"hostname":"h","pool":"p","bootstrap":{"method":"Script"}}`},
		{"Initialization 未知时不出现", HostMachineStatus{}, `{}`},
	}
	for _, tc := range cases {
		b, err := json.Marshal(tc.in)
		if err != nil {
			t.Fatal(err)
		}
		if string(b) != tc.want {
			t.Errorf("%s：得到 %s，期望 %s", tc.name, b, tc.want)
		}
	}
}

// TestGeneratedCRDs 读 make generate 生成的 CRD，核对生命周期规格 §6 定下的名字：短名、范围、打印列、
// Cluster API 的契约标签，以及 status 子资源。不需要 envtest，任何环境都跑。
func TestGeneratedCRDs(t *testing.T) {
	type crd struct {
		Metadata struct {
			Labels map[string]string `json:"labels"`
		} `json:"metadata"`
		Spec struct {
			Names struct {
				Kind       string   `json:"kind"`
				ShortNames []string `json:"shortNames"`
			} `json:"names"`
			Scope    string `json:"scope"`
			Versions []struct {
				Name    string `json:"name"`
				Columns []struct {
					Name string `json:"name"`
				} `json:"additionalPrinterColumns"`
				Subresources map[string]any `json:"subresources"`
			} `json:"versions"`
		} `json:"spec"`
	}
	want := map[string]struct {
		short   string
		scope   string
		columns []string
		status  bool
	}{
		"hosts":                {"hst", "Cluster", []string{"Hostname", "Pool", "Phase", "CP", "Agent", "Age"}, true},
		"hostpools":            {"hpl", "Cluster", []string{"Approval", "Reuse", "Reclaim", "Hosts", "Available", "Age"}, true},
		"hostactions":          {"hac", "Cluster", []string{"Host", "Action", "Phase", "Reason", "Age"}, true},
		"hostclusters":         {"hcl", "Namespaced", []string{"Endpoint", "Mode", "Provisioned", "CNI", "Age"}, true},
		"hostmachines":         {"hm", "Namespaced", []string{"Host", "Pool", "Provisioned", "Ready", "Age"}, true},
		"hostmachinetemplates": {"hmt", "Namespaced", []string{"Pool", "Age"}, false},
		"hosttasks":            {"htask", "Namespaced", []string{"Seq", "Type", "Phase", "Completed", "Age"}, true},
	}
	dir := filepath.Join("..", "..", "config", "crd", "bases")
	files, err := filepath.Glob(filepath.Join(dir, "infrastructure.cluster.x-k8s.io_*.yaml"))
	if err != nil || len(files) != 10 {
		t.Fatalf("%s 下应有 10 份 CRD（7 份安装、3 份脚手架），得到 %d：%v", dir, len(files), err)
	}
	seen := 0
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var c crd
		if err := yaml.Unmarshal(data, &c); err != nil {
			t.Fatalf("%s：%v", f, err)
		}
		if c.Metadata.Labels["cluster.x-k8s.io/v1beta2"] != "v1alpha1" {
			t.Errorf("%s 没有 Cluster API 的契约标签", f)
		}
		plural := filepath.Base(f)
		plural = plural[len("infrastructure.cluster.x-k8s.io_") : len(plural)-len(".yaml")]
		w, installed := want[plural]
		if !installed {
			continue
		}
		seen++
		if len(c.Spec.Versions) != 1 || c.Spec.Versions[0].Name != "v1alpha1" {
			t.Fatalf("%s：版本应只有 v1alpha1", plural)
		}
		v := c.Spec.Versions[0]
		if !slices.Equal(c.Spec.Names.ShortNames, []string{w.short}) || c.Spec.Scope != w.scope {
			t.Errorf("%s：短名 %v、范围 %s，期望 %s、%s", plural, c.Spec.Names.ShortNames, c.Spec.Scope, w.short, w.scope)
		}
		var cols []string
		for _, col := range v.Columns {
			cols = append(cols, col.Name)
		}
		if !slices.Equal(cols, w.columns) {
			t.Errorf("%s：打印列 %v，期望 %v", plural, cols, w.columns)
		}
		if _, ok := v.Subresources["status"]; ok != w.status {
			t.Errorf("%s：status 子资源 = %v，期望 %v", plural, ok, w.status)
		}
	}
	if seen != len(want) {
		t.Fatalf("只找到 %d 份安装的 CRD，期望 %d", seen, len(want))
	}
}
