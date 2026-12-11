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
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// 各命令文件经 register 登记后，根命令下的顶层命令与拆文件之前完全相同。
func TestRegisteredTopLevelCommands(t *testing.T) {
	var got []string
	for _, c := range newRootCommand(io.Discard, io.Discard).Commands() {
		got = append(got, c.Name())
	}
	want := []string{
		"backup", "cluster", "credential", "etcd", "ext", "host", "hub", "login", "mirror",
		"pki", "recovery", "restore", "support-bundle", "user", "version",
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("顶层命令 = %v，期望 %v", got, want)
	}
}

// 每次 run 都新建命令树：上一次的 --help 与参数值不会带到下一次。
func TestEachRunBuildsAFreshTree(t *testing.T) {
	a := newRootCommand(io.Discard, io.Discard)
	b := newRootCommand(io.Discard, io.Discard)
	for i, c := range a.Commands() {
		if c == b.Commands()[i] {
			t.Fatalf("两次构造共用了子命令 %q", c.Name())
		}
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"version", "--help"}, &stdout, &stderr); code != exitOK {
		t.Fatalf("version --help 的退出码是 %d，stderr：%s", code, stderr.String())
	}
	stdout.Reset()
	if code := run([]string{"version"}, &stdout, &stderr); code != exitOK {
		t.Fatalf("version 的退出码是 %d，stderr：%s", code, stderr.String())
	}
	if out := stdout.String(); !strings.HasPrefix(out, binaryName+" ") {
		t.Fatalf("上一次的 --help 串到了这一次：%q", out)
	}
}

func TestDuplicateRegistrationPanics(t *testing.T) {
	saved := registered
	t.Cleanup(func() { registered = saved })
	registered = append(slices.Clone(saved), func() *cobra.Command { return &cobra.Command{Use: "version"} })

	defer func() {
		if recover() == nil {
			t.Fatal("同名命令登记两次应 panic")
		}
	}()
	newRootCommand(io.Discard, io.Discard)
}
