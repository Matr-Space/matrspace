//go:build !matrtesttime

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

package timescale

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 用真实的构建核对 hack/verify-binaries.sh：导入本包的探针程序（testdata/probe）以生产构建通过检查，
// 以测试时间构建（含去掉符号表、经 GOFLAGS 带标签）被拒绝；没有 -trimpath 的构建同样被拒绝。
// 同时核对两种构建里 Enabled、Factor 与 Scale 的实际取值，以及脚本认的符号名与本包的变量名一致。
func TestVerifyBinariesScript(t *testing.T) {
	if testing.Short() {
		t.Skip("要构建五个探针程序，-short 时跳过")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("找不到 go 命令")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("找不到 bash")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(root, "hack", "verify-binaries.sh")
	outDir := t.TempDir()
	// 探针按默认系数运行，不受外面的环境变量影响。
	env := envWithout(os.Environ(), TestFactorEnv)

	const (
		prodOutput     = "false 1 720h0m0s"
		testTimeOutput = "true 4320 10m0s"
		tagProblem     = "带构建标签 matrtesttime"
		symbolProblem  = "含有符号 timescale.testScale"
	)
	tests := []struct {
		name string
		bin  string
		// env 追加到构建命令的环境变量。
		env   []string
		flags []string
		// output 是探针的输出。
		output string
		// problems 是脚本应报告的问题；为空时脚本应通过。absent 是不应出现的问题。
		problems []string
		absent   []string
	}{
		{
			name:   "生产构建通过",
			bin:    "prod",
			flags:  []string{"-trimpath"},
			output: prodOutput,
		},
		{
			name:     "测试时间构建",
			bin:      "testtime",
			flags:    []string{"-trimpath", "-tags", "matrtesttime"},
			output:   testTimeOutput,
			problems: []string{tagProblem, symbolProblem},
		},
		{
			name:     "去掉符号表、多个标签的测试时间构建只能靠构建信息认出",
			bin:      "testtime-stripped",
			flags:    []string{"-trimpath", "-tags", "e2e,matrtesttime", "-ldflags=-s -w"},
			output:   testTimeOutput,
			problems: []string{tagProblem},
			absent:   []string{symbolProblem},
		},
		{
			name:     "经 GOFLAGS 带标签",
			bin:      "testtime-goflags",
			env:      []string{"GOFLAGS=" + os.Getenv("GOFLAGS") + " -tags=matrtesttime"},
			flags:    []string{"-trimpath", "-ldflags=-s -w"},
			output:   testTimeOutput,
			problems: []string{tagProblem},
		},
		{
			name:     "没有 -trimpath",
			bin:      "no-trimpath",
			output:   prodOutput,
			problems: []string{"没有用 -trimpath 构建", "含有本机的项目路径"},
			absent:   []string{tagProblem, symbolProblem},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			bin := filepath.Join(outDir, tc.bin)
			args := append([]string{"build"}, tc.flags...)
			args = append(args, "-o", bin, "./testdata/probe")
			build := exec.Command(goBin, args...)
			build.Env = append(append([]string(nil), env...), tc.env...)
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("go %s：%v\n%s", strings.Join(args, " "), err, out)
			}

			probe := exec.Command(bin)
			probe.Env = env
			out, err := probe.Output()
			if err != nil {
				t.Fatalf("运行探针：%v", err)
			}
			if got := strings.TrimSpace(string(out)); got != tc.output {
				t.Errorf("探针输出 %q，期望 %q", got, tc.output)
			}

			verify := exec.Command(bash, script, outDir, tc.bin)
			verify.Env = append(append([]string(nil), env...), "GO="+goBin, "ROOT_DIR="+root)
			report, err := verify.CombinedOutput()
			if len(tc.problems) == 0 {
				if err != nil {
					t.Fatalf("脚本应通过：%v\n%s", err, report)
				}
				return
			}
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
				t.Fatalf("脚本应以状态 1 失败，得到 %v\n%s", err, report)
			}
			for _, p := range tc.problems {
				if !strings.Contains(string(report), p) {
					t.Errorf("脚本输出里没有 %q：\n%s", p, report)
				}
			}
			for _, p := range tc.absent {
				if strings.Contains(string(report), p) {
					t.Errorf("脚本输出里不应有 %q：\n%s", p, report)
				}
			}
		})
	}
}

func envWithout(env []string, key string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if !strings.HasPrefix(kv, key+"=") {
			out = append(out, kv)
		}
	}
	return out
}
