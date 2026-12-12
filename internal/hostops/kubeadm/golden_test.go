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
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the completed.yaml goldens under testdata/")

// TestGoldens：每组金样的三种 CABPK 输出（首台控制面 init、控制面 join、工作节点 join）都被接受，判出的模式与
// 端点正确，补全后的 kubeadm 配置与 completed.yaml 逐字节相同（lc §13.1 “completion output golden”）。
//
// testdata/provisional 是暂定的（见其中的 PROVISIONAL）；X1-14 把 K2 采集的输出放进 testdata/cabpk-v1.15
// （同样的布局：<种类>/bootstrap-data.yaml、case.yaml、completed.yaml），这里会自动覆盖到它。
func TestGoldens(t *testing.T) {
	for _, set := range goldenSets(t) {
		if set.provisional {
			t.Logf("%s：暂定金样，按 CABPK v1.15.0 模板手写，等 X1-14 的 K2 采集替换", set.dir)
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

// TestAllowlistsBackedByGoldens：允许清单里的每个名字都要在某组金样里出现（lc §15 R3：“allowlists change only
// with a golden”）。现在的清单都为空；X1-14 采集 K2 后若要加入 KCP 实际写的参数，先加金样。
func TestAllowlistsBackedByGoldens(t *testing.T) {
	var all []byte
	for _, set := range goldenSets(t) {
		for _, name := range goldenCaseNames {
			data, _ := loadGolden(t, set.dir, name)
			all = append(all, data...)
		}
	}
	check := func(what string, names []string) {
		for _, n := range names {
			if !bytes.Contains(all, []byte("name: "+n)) && !bytes.Contains(all, []byte("- "+n)) {
				t.Errorf("%s 允许 %q，但没有任何金样里出现它", what, n)
			}
		}
	}
	for component, names := range allowedExtraArgs {
		check(component+".extraArgs", names)
	}
	check("kubeletExtraArgs", allowedKubeletExtraArgs)
	check("InitConfiguration.skipPhases", allowedInitSkipPhases)
	check("JoinConfiguration.skipPhases", allowedJoinSkipPhases)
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
