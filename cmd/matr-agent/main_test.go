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
	"strings"
	"testing"
)

func TestVersionFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"--version"}, &stdout, &stderr); code != 0 {
		t.Fatalf("--version 的退出码是 %d，stderr：%s", code, stderr.String())
	}
	if out := stdout.String(); !strings.HasPrefix(out, binaryName+" ") {
		t.Fatalf("版本输出应以二进制名开头，得到 %q", out)
	}
}

func TestInvalidPrivilegeProfile(t *testing.T) {
	var stdout, stderr bytes.Buffer
	args := []string{"--health-probe-bind-address=0", "--metrics-bind-address=0", "--privilege-profile=Admin"}
	if code := run(context.Background(), args, &stdout, &stderr); code == 0 {
		t.Fatal("未知的权限档位应返回非 0 退出码")
	}
}

func TestUnknownFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"--no-such-flag"}, &stdout, &stderr); code == 0 {
		t.Fatal("未知参数应返回非 0 退出码")
	}
}
