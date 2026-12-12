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
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
)

// TestHelmValuesJSON 确认 HelmValues 按 RawExtension 编解码：整个对象原样进出，保留键的两个字段只为 schema
// 而在，既不被解码填上，也不影响编码。
func TestHelmValuesJSON(t *testing.T) {
	cases := []struct {
		name string
		in   string
	}{
		{"empty object", `{}`},
		{"nested", `{"replicas":2,"global":{"imageRegistry":"x"},"sub":{"matrspace":{"k":1}}}`},
		// 保留键能被解码进 Raw（拒绝它们是 CRD 的事）；字段 Matrspace、Global 仍为空。
		{"reserved keys", `{"matrspace":{"a":1},"global":{"matrspace":{"b":2}}}`},
		{"large number", `{"n":12345678901234567890}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var spec BundleHelm
			doc := `{"releaseName":"x-cluster","namespace":"matr-ext-x","values":` + tc.in + `}`
			if err := json.Unmarshal([]byte(doc), &spec); err != nil {
				t.Fatal(err)
			}
			if spec.Values == nil || string(spec.Values.Raw) != tc.in {
				t.Fatalf("Raw = %q，期望原样的 %q", raw(spec.Values), tc.in)
			}
			if spec.Values.Matrspace != nil || spec.Values.Global != nil {
				t.Fatalf("保留键的字段不应被解码填上：%+v", spec.Values)
			}
			out, err := json.Marshal(spec)
			if err != nil {
				t.Fatal(err)
			}
			if string(out) != doc {
				t.Fatalf("编码 = %s，期望 %s", out, doc)
			}

			cp := spec.DeepCopy()
			if !reflect.DeepEqual(cp, &spec) {
				t.Fatalf("DeepCopy 不等于原值")
			}
			cp.Values.Raw[0] = 'X'
			if spec.Values.Raw[0] != '{' {
				t.Fatal("DeepCopy 与原值共用了 Raw")
			}
		})
	}

	// 只设了保留键的字段、没有 Raw 时编码为 null：字段不参与编码，写入方不能经它们写出保留键。
	v := HelmValues{Matrspace: &runtime.RawExtension{Raw: []byte(`{"a":1}`)}}
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "null" {
		t.Fatalf("编码 = %s，期望 null", out)
	}
	// values 不写时整个键省略。
	out, err = json.Marshal(BundleHelm{ReleaseName: "x", Namespace: "matr-ext-x"})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out, []byte("values")) {
		t.Fatalf("没有 values 时不应编码出这个键：%s", out)
	}
}

func raw(v *HelmValues) string {
	if v == nil {
		return "<nil>"
	}
	return string(v.Raw)
}

// TestComponentBDPrefix 确认组件类 BundleDeployment 的名字前缀满足 CRD 规则“名字以类别的小写加点开头”。
// 其余名字常量（values Secret、命名空间、release 后缀、超时上限）与 CRD 规则里字面量的一致性由
// internal/controllers/crds 的 envtest 核对：那里的对象名一律由这些常量拼出。
func TestComponentBDPrefix(t *testing.T) {
	if want := strings.ToLower(string(BundleClassComponent)) + "."; ComponentBDPrefix != want {
		t.Errorf("ComponentBDPrefix = %q，期望 %q", ComponentBDPrefix, want)
	}
}
