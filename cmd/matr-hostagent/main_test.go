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

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"matrspace.com/matrspace/internal/hostops/preflight"
)

func TestVersion(t *testing.T) {
	for _, args := range [][]string{{"--version"}, {"version"}} {
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), args, &stdout, &stderr); code != 0 {
			t.Fatalf("%v 的退出码是 %d，stderr：%s", args, code, stderr.String())
		}
		if out := stdout.String(); !strings.HasPrefix(out, binaryName+" ") {
			t.Fatalf("%v 的输出应以二进制名开头，得到 %q", args, out)
		}
	}
}

func TestPreflight(t *testing.T) {
	orig := preflightEnv
	t.Cleanup(func() { preflightEnv = orig })

	// 不是 Linux：每项 Skipped，退出码 0。测试不在真实主机上跑预检（D-03 会在数据目录所在的文件系统上实测）。
	preflightEnv = func() *preflight.Env { return &preflight.Env{GOOS: "darwin"} }
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"preflight"}, &stdout, &stderr); code != 0 {
		t.Fatalf("非 Linux 上应以 0 退出，得到 %d（stderr：%s）", code, stderr.String())
	}
	if out := stdout.String(); !strings.Contains(out, "[Skipped] K-01 unsupported-os:") || strings.Contains(out, "D-05") {
		t.Fatalf("输出不对：%q", out)
	}

	// 控制面档位多出 D-05、N-09；JSON 输出是结果数组。
	stdout.Reset()
	if code := run(context.Background(), []string{"preflight", "--profile", "ControlPlane", "-o", "json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("退出码 %d（stderr：%s）", code, stderr.String())
	}
	var results []preflight.Result
	if err := json.Unmarshal(stdout.Bytes(), &results); err != nil {
		t.Fatalf("JSON 输出解析失败：%v：%s", err, stdout.String())
	}
	if !slices.ContainsFunc(results, func(r preflight.Result) bool { return r.ID == "D-05" }) {
		t.Fatalf("控制面档位应含 D-05：%+v", results)
	}

	// Linux 上读不到主机文件：检查没能完成，按失败关闭以 1 退出。
	preflightEnv = func() *preflight.Env {
		return &preflight.Env{GOOS: "linux", FS: fstest.MapFS{}, Exec: failRunner{}}
	}
	stdout.Reset()
	if code := run(context.Background(), []string{"preflight"}, &stdout, &stderr); code != 1 {
		t.Fatalf("有 Error 时应以 1 退出，得到 %d：%s", code, stdout.String())
	}

	for _, args := range [][]string{{"preflight", "--profile", "Worker"}, {"preflight", "-o", "yaml"}, {"preflight", "--bogus"}} {
		if code := run(context.Background(), args, &stdout, &stderr); code != 2 {
			t.Errorf("%v 应以 2 退出，得到 %d", args, code)
		}
	}
}

type failRunner struct{}

func (failRunner) Run(context.Context, string, ...string) ([]byte, error) {
	return nil, errors.New("no commands in tests")
}

func TestUnknownSubcommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"no-such-command"}, &stdout, &stderr); code != 2 {
		t.Fatalf("未知子命令应以 2 退出，得到 %d", code)
	}
}
