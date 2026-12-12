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
	"bytes"
	"encoding/json"
	"flag"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

var update = flag.Bool("update", false, "rewrite the completed.yaml goldens under testdata/")

// TestGoldens：每组金样的三种 CABPK 输出（首台控制面 init、控制面 join、工作节点 join）都被接受，判出的模式与
// 端点正确，补全后的 kubeadm 配置与 completed.yaml 逐字节相同（lc §13.1 “completion output golden”）。
//
// testdata/provisional 是暂定的（见其中的 PROVISIONAL），一直留着；X1-14 把 K2 采集的输出放进旁边的
// testdata/cabpk-v1.15（同样的布局：<种类>/bootstrap-data.yaml、case.yaml、completed.yaml），这里会自动覆盖到它。
func TestGoldens(t *testing.T) {
	for _, set := range goldenSets(t) {
		if set.provisional {
			t.Logf("%s：暂定金样，按 CABPK v1.15.0 模板手写（拒绝用例与 Run 测试的底稿，不作允许清单的证据）", set.dir)
		}
		for _, name := range goldenCaseNames {
			t.Run(filepath.Base(set.dir)+"/"+name, func(t *testing.T) {
				data, c := loadGolden(t, set.dir, name)
				plan, err := ParseCloudConfig(data, c.Format, c.options())
				if err != nil {
					t.Fatalf("金样被拒：%v", err)
				}
				if plan.Mode != c.WantMode || plan.Endpoint != c.WantEndpoint {
					t.Fatalf("模式 %s、端点 %s，期望 %s、%s", plan.Mode, plan.Endpoint, c.WantMode, c.WantEndpoint)
				}
				if plan.NodeName != c.NodeName || plan.KubernetesVersion != c.KubernetesVersion || plan.Verbosity != -1 {
					t.Fatalf("plan %+v", plan)
				}
				if err := plan.Validate(); err != nil {
					t.Fatalf("Plan 没有通过 Run 的核对：%v", err)
				}

				wantPaths := []string{PlaceholderPath, plan.ConfigPath}
				if plan.Mode.ControlPlane() {
					for _, pf := range pkiFiles {
						wantPaths = append(wantPaths, pf.path)
					}
				}
				slices.Sort(wantPaths)
				if got := planPaths(plan); !slices.Equal(got, wantPaths) {
					t.Fatalf("文件 %v，期望 %v", got, wantPaths)
				}
				for _, f := range plan.Files {
					want := fs.FileMode(0o640)
					if strings.HasSuffix(f.Path, ".key") {
						want = 0o600
					}
					if f.Mode != want {
						t.Errorf("%s 的权限 %#o，期望 %#o", f.Path, f.Mode, want)
					}
				}

				cfg, _ := plan.File(plan.ConfigPath)
				goldenPath := filepath.Join(set.dir, name, "completed.yaml")
				if *update {
					if err := os.WriteFile(goldenPath, cfg.Content, 0o644); err != nil {
						t.Fatal(err)
					}
				}
				want, err := os.ReadFile(goldenPath)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(cfg.Content, want) {
					t.Fatalf("补全结果与 %s 不同（go test -run TestGoldens -update 重写后看差异）：\n%s", goldenPath, cfg.Content)
				}

				// 补全是确定的，也是幂等的：把补全结果放回引导数据再解析一次，得到同样的字节。
				again, err := ParseCloudConfig(data, c.Format, c.options())
				if err != nil {
					t.Fatal(err)
				}
				if a, _ := again.File(plan.ConfigPath); !bytes.Equal(a.Content, cfg.Content) {
					t.Fatal("同样的输入两次补全结果不同")
				}
				redo, err := completeAgain(plan.Mode, cfg.Content, c.options())
				if err != nil {
					t.Fatalf("补全结果再补全一次被拒：%v", err)
				}
				if !bytes.Equal(redo, cfg.Content) {
					t.Fatalf("补全不是幂等的：\n%s", redo)
				}
			})
		}
	}
}

// completeAgain 对一份已经补全的配置再做一次补全。
func completeAgain(mode Mode, cfg []byte, o AdapterOptions) ([]byte, error) {
	cmdMode := mode
	if mode != ModeInit {
		cmdMode = ModeJoinWorker
	}
	out, _, _, err := completeConfig(cmdMode, cfg, o)
	return out, err
}

// TestAllowlistsBackedByGoldens：允许清单里的每个名字都要在某组采集的金样里、在同一个位置出现（lc §15 R3：
// “allowlists change only with a golden”）。暂定金样（带 PROVISIONAL）是手写的，不算证据；名字按位置从 kubeadm
// 配置里解析（kubeadmNames），别的组件或字段里出现同名的不算。InitConfiguration.skipPhases 里的 addon/kube-proxy
// 是 lc L-25 要求的（completeInit 要求它在），不是凭证据放进来的，不查。现在还没有采集的金样，所以清单只能为空；
// X1-14 采集 K2 之后若要加入 KCP 实际写的名字，先有金样。
func TestAllowlistsBackedByGoldens(t *testing.T) {
	evidence := map[string][]string{}
	captured := 0
	for _, set := range goldenSets(t) {
		if set.provisional {
			continue
		}
		captured++
		for _, name := range goldenCaseNames {
			data, _ := loadGolden(t, set.dir, name)
			for where, names := range kubeadmNames(t, data) {
				evidence[where] = append(evidence[where], names...)
			}
		}
	}
	if captured == 0 {
		t.Log("还没有采集的金样（X1-14 的 K2）：允许清单只能为空")
	}
	check := func(where string, names []string) {
		for _, n := range names {
			if !slices.Contains(evidence[where], n) {
				t.Errorf("%s 允许 %q，但没有任何采集的金样在这个位置写它", where, n)
			}
		}
	}
	for component, names := range allowedExtraArgs {
		check(component+".extraArgs", names)
	}
	check("featureGates", allowedFeatureGates)
	check("kubeletExtraArgs", allowedKubeletExtraArgs)
	check("InitConfiguration.skipPhases", slices.DeleteFunc(slices.Clone(allowedInitSkipPhases), func(p string) bool { return p == KubeProxyPhase }))
	check("JoinConfiguration.skipPhases", allowedJoinSkipPhases)
}

// TestKubeadmNames：按位置收集名字的解析本身是对的（在暂定金样上改出已知的名字），免得采集的金样进来时它
// 悄悄什么也找不到，或者把别处的同名当成证据。
func TestKubeadmNames(t *testing.T) {
	data, _ := provisionalCase(t, "init-cp")
	data = replaceOnce(t, data, "      apiServer: {}\n", "      apiServer:\n        extraArgs:\n        - name: audit-log-path\n          value: /x\n")
	data = replaceOnce(t, data, "      clusterName: x1\n", "      clusterName: x1\n      featureGates:\n        SomeGate: true\n")
	data = replaceOnce(t, data, "          imageTag: 3.6.17-0\n", "          imageTag: 3.6.17-0\n          extraArgs:\n          - name: quota-backend-bytes\n            value: \"1\"\n")
	data = replaceOnce(t, data, "        imagePullPolicy: Never\n", "        imagePullPolicy: Never\n        kubeletExtraArgs:\n        - name: cgroup-driver\n          value: systemd\n")
	got := kubeadmNames(t, data)
	want := map[string][]string{
		"apiServer.extraArgs":          {"audit-log-path"},
		"etcd.extraArgs":               {"quota-backend-bytes"},
		"featureGates":                 {"SomeGate"},
		"kubeletExtraArgs":             {"cgroup-driver"},
		"InitConfiguration.skipPhases": {KubeProxyPhase},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("得到 %v\n期望 %v", got, want)
	}

	join, _ := provisionalCase(t, "join-worker")
	if got := kubeadmNames(t, join); len(got) != 0 {
		t.Fatalf("工作节点的暂定金样不写任何名字，得到 %v", got)
	}
}

// kubeadmNames 从一份引导数据的 kubeadm 配置里按位置收集名字：各组件 extraArgs 的参数名
// （<组件>.extraArgs，etcd 取 etcd.local）、ClusterConfiguration.featureGates 的门控名、
// nodeRegistration.kubeletExtraArgs 的参数名、Init/JoinConfiguration.skipPhases 的阶段。没有名字的位置不出现。
func kubeadmNames(t *testing.T, data []byte) map[string][]string {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var top map[string]json.RawMessage
	must(yaml.Unmarshal(data, &top))
	files, err := parseWriteFiles(top["write_files"])
	must(err)
	out := map[string][]string{}
	add := func(where string, names []string) {
		if len(names) > 0 {
			out[where] = append(out[where], names...)
		}
	}
	argNames := func(m obj, key string) []string {
		args, err := argsAt(m, key, key)
		must(err)
		var names []string
		for _, a := range args {
			names = append(names, a.name)
		}
		return names
	}
	sub := func(m obj, key string) obj {
		o, _, err := objAt(m, key, key)
		must(err)
		return o
	}
	for _, f := range files {
		if f.path != InitConfigPath && f.path != JoinConfigPath {
			continue
		}
		docs, err := parseDocs(f.content)
		must(err)
		for _, d := range docs {
			switch kind := d["kind"]; kind {
			case "ClusterConfiguration":
				for _, c := range []string{"apiServer", "controllerManager", "scheduler"} {
					add(c+".extraArgs", argNames(sub(d, c), "extraArgs"))
				}
				add("etcd.extraArgs", argNames(sub(sub(d, "etcd"), "local"), "extraArgs"))
				add("featureGates", slices.Sorted(maps.Keys(sub(d, "featureGates"))))
			case "InitConfiguration", "JoinConfiguration":
				add("kubeletExtraArgs", argNames(sub(d, "nodeRegistration"), "kubeletExtraArgs"))
				phases, err := stringsAt(d, "skipPhases", "skipPhases")
				must(err)
				add(kind.(string)+".skipPhases", phases)
			}
		}
	}
	return out
}

// TestNoPrivateKeysInTestdata：仓库里的金样只放占位，不放私钥（采集的金样也要先换成占位再提交）。
func TestNoPrivateKeysInTestdata(t *testing.T) {
	err := filepath.WalkDir("testdata", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if bytes.Contains(b, []byte("PRIVATE KEY-----")) {
			t.Errorf("%s 含私钥；换成 @@PEM <文件>@@ 占位", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
