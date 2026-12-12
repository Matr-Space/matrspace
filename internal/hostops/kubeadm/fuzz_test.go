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
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// FuzzParseCloudConfig：引导数据来自 hub，主机 agent 把它当不可信输入。对任意输入，解析不 panic；被拒时
// 返回 *RejectError；接受时 Plan 通过 Plan.Validate，并满足解析契约：路径都在 RFC 的路径表里且不在禁止前缀下、
// 权限不超过 0640、恰好一份 kubeadm 配置且补全了节点名与 imagePullPolicy、控制面有整套 CA 而工作节点没有。
func FuzzParseCloudConfig(f *testing.F) {
	// 种子是暂定金样的原样字节，证书位置还是占位：每次执行时才换成测试密钥（substitutePEMs），
	// 所以模糊测试写进 testdata/fuzz 的失败输入里不会有私钥。
	opts := map[string]AdapterOptions{}
	for _, name := range goldenCaseNames {
		raw, err := os.ReadFile(filepath.Join("testdata", "provisional", name, "bootstrap-data.yaml"))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(raw, name)
		_, opts[name] = provisionalCase(f, name)
	}
	f.Add([]byte("write_files: []\nruncmd: []\n"), "join-worker")
	f.Add([]byte("runcmd:\n  - &a [*a]\n"), "init-cp")
	f.Add([]byte("write_files:\n- path: /run/kubeadm/kubeadm.yaml\n  permissions: '0640'\n  encoding: gz+b64\n  content: H4sI\nruncmd: ['kubeadm init --config /run/kubeadm/kubeadm.yaml && echo success > /run/cluster-api/bootstrap-success.complete']\n"), "init-cp")

	f.Fuzz(func(t *testing.T, data []byte, caseName string) {
		if !slices.Contains(goldenCaseNames, caseName) {
			caseName = goldenCaseNames[len(caseName)%len(goldenCaseNames)]
		}
		o := opts[caseName]
		data = substitutePEMs(data)
		plan, err := ParseCloudConfig(data, FormatCloudConfig, o)
		if err != nil {
			var re *RejectError
			if !errors.As(err, &re) {
				t.Fatalf("拒绝时应返回 *RejectError，得到 %T：%v", err, err)
			}
			if plan != nil {
				t.Fatal("拒绝时不应返回 Plan")
			}
			return
		}
		if plan.Mode.ControlPlane() != o.ControlPlane {
			t.Fatalf("模式 %s 与参数的角色不符", plan.Mode)
		}
		// ParseCloudConfig 接受的 Plan，Run 的核对也接受。
		if err := plan.Validate(); err != nil {
			t.Fatalf("接受的 Plan 没有通过 Plan.Validate：%v", err)
		}
		configs := 0
		for _, f := range plan.Files {
			for _, prefix := range forbiddenPrefixes {
				if strings.HasPrefix(f.Path, prefix) {
					t.Fatalf("接受了禁止前缀下的路径 %s", f.Path)
				}
			}
			allowed := f.Path == InitConfigPath || f.Path == JoinConfigPath || f.Path == PlaceholderPath ||
				slices.ContainsFunc(pkiFiles, func(p pkiFile) bool { return p.path == f.Path })
			if !allowed {
				t.Fatalf("接受了路径表以外的 %s", f.Path)
			}
			if strings.HasPrefix(f.Path, PKIDir+"/") && !plan.Mode.ControlPlane() {
				t.Fatalf("工作节点接受了 %s", f.Path)
			}
			if f.Mode&^maxPermissions != 0 {
				t.Fatalf("%s 的权限 %#o 超过上限", f.Path, f.Mode)
			}
			if f.Path == InitConfigPath || f.Path == JoinConfigPath {
				configs++
				if f.Path != plan.ConfigPath {
					t.Fatal("配置文件与 runcmd 指的不一致")
				}
				if !bytes.Contains(f.Content, []byte("name: "+o.NodeName)) || !bytes.Contains(f.Content, []byte("imagePullPolicy: Never")) {
					t.Fatalf("配置没有补全：\n%s", f.Content)
				}
			}
		}
		if configs != 1 {
			t.Fatalf("有 %d 份 kubeadm 配置", configs)
		}
		if plan.Mode.ControlPlane() {
			for _, p := range pkiFiles {
				if _, ok := plan.File(p.path); !ok {
					t.Fatalf("控制面缺 %s", p.path)
				}
			}
		}
	})
}
