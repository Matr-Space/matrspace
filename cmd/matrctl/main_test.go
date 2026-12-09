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
	"encoding/json"
	"strings"
	"testing"

	matrversion "matrspace.com/matrspace/internal/version"
)

func TestVersion(t *testing.T) {
	for _, args := range [][]string{{"version"}, {"--version"}} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != exitOK {
			t.Fatalf("%v 的退出码是 %d，stderr：%s", args, code, stderr.String())
		}
		if out := stdout.String(); !strings.HasPrefix(out, binaryName+" ") {
			t.Fatalf("%v 的输出应以二进制名开头，得到 %q", args, out)
		}
	}
}

func TestVersionJSON(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"version", "-o", "json"}, &stdout, &stderr); code != exitOK {
		t.Fatalf("退出码是 %d，stderr：%s", code, stderr.String())
	}
	var info matrversion.Info
	if err := json.Unmarshal(stdout.Bytes(), &info); err != nil || info.GitVersion == "" {
		t.Fatalf("JSON 输出不对：%q（%v）", stdout.String(), err)
	}
}

func TestPlaceholders(t *testing.T) {
	for _, args := range [][]string{
		{"hub", "install"},
		{"hub", "prepare", "--with-lifecycle"},
		{"hub", "join-command"},
		{"hub", "join", "material"},
		{"hub", "leave"},
		{"hub", "remove-node", "hub-2"},
		{"hub", "upgrade"},
		{"hub", "certs", "renew"},
		{"backup"},
		{"restore"},
		{"pki", "rotate", "agent"},
		{"pki", "import"},
		{"pki", "root", "rotate", "--stage", "prepare"},
		{"recovery", "fence"},
		{"recovery", "replay", "--audit", "audit.log"},
		{"recovery", "lifecycle-report", "prod-1"},
		{"login", "--fresh"},
		{"credential"},
		{"cluster", "join"},
		{"cluster", "recover"},
		{"cluster", "recover", "--reset-identity"},
		{"host", "ssh-credential", "node-1"},
		{"host", "enroll-command", "--pool", "pool-a", "--hostname", "node-1"},
		{"etcd", "unwrap", "--restore", "restore-1"},
		{"ext", "init", "demo"},
		{"ext", "dev"},
		{"ext", "build"},
		{"ext", "permissions", "1.0.0"},
		{"ext", "publish"},
		{"ext", "verify"},
		{"ext", "mirror", "--to", "registry.example.test"},
		{"ext", "trust", "import", "trustroot.yaml"},
		{"ext", "purge", "demo"},
		{"support-bundle"},
		{"mirror", "--to", "registry.example.test"},
	} {
		var stdout, stderr bytes.Buffer
		code := run(args, &stdout, &stderr)
		if code != exitNotImplemented {
			t.Errorf("%v 的退出码应为 %d，得到 %d", args, exitNotImplemented, code)
		}
		if msg := stderr.String(); !strings.Contains(msg, "尚未实现") || !strings.Contains(msg, "设计依据") {
			t.Errorf("%v 应打印“尚未实现”并指向设计章节，得到 %q", args, msg)
		}
	}
}

func TestUnknownCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"no-such-command"}, &stdout, &stderr); code != exitError {
		t.Fatalf("未知命令的退出码应为 %d，得到 %d", exitError, code)
	}
}

// 命令组不带子命令时打印帮助，以 0 退出。
func TestGroupsPrintHelp(t *testing.T) {
	for _, args := range [][]string{
		{"hub"},
		{"cluster"},
		{"host"},
		{"pki"},
		{"pki", "root"},
		{"recovery"},
		{"etcd"},
		{"ext"},
		{"ext", "trust"},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != exitOK {
			t.Errorf("%v 的退出码应为 0，得到 %d（stderr：%s）", args, code, stderr.String())
		}
		if !strings.Contains(stdout.String(), "Available Commands") {
			t.Errorf("%v 应打印子命令列表，得到 %q", args, stdout.String())
		}
	}
}
