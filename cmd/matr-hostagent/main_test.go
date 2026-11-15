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
	"runtime"
	"strings"
	"testing"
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
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"preflight"}, &stdout, &stderr)
	out := stdout.String()
	if !strings.Contains(out, "system-info") {
		t.Fatalf("preflight 的输出缺少 system-info：%q（stderr：%s）", out, stderr.String())
	}
	if runtime.GOOS != "linux" {
		if code != 0 || !strings.Contains(out, "Unsupported") {
			t.Fatalf("非 Linux 上应给出不支持的提示并以 0 退出，得到 %d：%q", code, out)
		}
	}
}

func TestUnknownSubcommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"no-such-command"}, &stdout, &stderr); code != 2 {
		t.Fatalf("未知子命令应以 2 退出，得到 %d", code)
	}
}
