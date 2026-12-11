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
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"

	"matrspace.com/matrspace/internal/rbac/ceiling"
)

// 仓库根目录与内核 chart，相对本包目录。
var (
	repoRoot    = filepath.Join("..", "..", "..")
	kernelChart = filepath.Join(repoRoot, "charts", "matrspace")
)

func boilerplate(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot, "hack", "boilerplate.go.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func renderOrFail(t *testing.T) map[string][]byte {
	t.Helper()
	files, err := render(boilerplate(t))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestRenderIsDeterministic(t *testing.T) {
	a, b := renderOrFail(t), renderOrFail(t)
	if !reflect.DeepEqual(a, b) {
		t.Fatal("two renders differ")
	}
	if len(a) != 3 {
		t.Errorf("rendered %d files, want 3", len(a))
	}
}

// TestCommittedFilesAreUpToDate 与 make verify-generate 同义：仓库里的生成文件与当前的表一致。
func TestCommittedFilesAreUpToDate(t *testing.T) {
	for rel, want := range renderOrFail(t) {
		got, err := os.ReadFile(filepath.Join(kernelChart, filepath.FromSlash(rel)))
		if err != nil {
			t.Errorf("%s: %v (run make generate)", rel, err)
			continue
		}
		if !bytes.Equal(got, want) {
			t.Errorf("charts/matrspace/%s is stale: run make generate", rel)
		}
	}
}

// TestRulesFilesRoundTrip 把生成的两份规则文件读回来，与 Go 里的表逐条相同。
func TestRulesFilesRoundTrip(t *testing.T) {
	files := renderOrFail(t)
	for rel, want := range map[string][]rbacv1.PolicyRule{
		hubConsoleCeiling:  ceiling.HubConsoleCeilingRules(),
		tenantCeilingRules: ceiling.TenantCeilingRules(),
	} {
		var got []rbacv1.PolicyRule
		if err := yaml.UnmarshalStrict(files[rel], &got); err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s does not round-trip:\n got %v\nwant %v", rel, got, want)
		}
		if !strings.HasPrefix(string(files[rel]), "# 由 make generate") {
			t.Errorf("%s lacks the generated-file comment", rel)
		}
	}
}

// TestHelperRoundTrip 把助手的规则体按 Helm 的写法代入动词后解析，与 ceiling.NonSensitiveRead 相同：助手
// 正是 Go 里的那份表。
func TestHelperRoundTrip(t *testing.T) {
	text := string(renderOrFail(t)[helperFile])
	const begin, end = `{{- define "matrspace.nonSensitiveRead" -}}` + "\n", "{{- end -}}\n"
	i, j := strings.Index(text, begin), strings.LastIndex(text, end)
	if i < 0 || j < i {
		t.Fatalf("helper definition not found in:\n%s", text)
	}
	body := strings.ReplaceAll(text[i+len(begin):j], "{{ toJson .verbs }}", `["get","list"]`)
	if strings.Contains(body, "{{") {
		t.Fatalf("unexpected template action in helper body:\n%s", body)
	}
	var got []rbacv1.PolicyRule
	if err := yaml.UnmarshalStrict([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if want := ceiling.NonSensitiveRead("get", "list"); !reflect.DeepEqual(got, want) {
		t.Errorf("helper rules:\n got %v\nwant %v", got, want)
	}
	if !strings.HasPrefix(text, "{{- /*\nCopyright ") {
		t.Errorf("helper does not start with the Helm license header:\n%s", text[:min(len(text), 80)])
	}
}

// TestHandWrittenHelperRemoved 确认非敏感只读清单在 chart 里只剩生成的那一份。
func TestHandWrittenHelperRemoved(t *testing.T) {
	matches, err := filepath.Glob(filepath.Join(kernelChart, "templates", "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range matches {
		if fi, err := os.Stat(m); err != nil || fi.IsDir() {
			continue
		}
		b, err := os.ReadFile(m)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), `define "matrspace.nonSensitiveRead"`) {
			t.Errorf("%s defines matrspace.nonSensitiveRead by hand", m)
		}
	}
}

func TestHelmHeader(t *testing.T) {
	got, err := helmHeader([]byte("/*\nline 1\n\nline 2\n*/\n"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "{{- /*\nline 1\n\nline 2\n*/ -}}\n"; string(got) != want {
		t.Errorf("helmHeader = %q, want %q", got, want)
	}
	if _, err := helmHeader([]byte("// not a block comment\n")); err == nil {
		t.Error("helmHeader accepted a line comment")
	}
}

// TestRun 在临时目录里运行两次：结果相同，templates/generated/ 里多余的旧文件被删掉，其他文件不动。
func TestRun(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, "templates", "generated", "_old.tpl")
	other := filepath.Join(dir, "files", "controller-manager-rules.yaml")
	for _, p := range []string{stale, other} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"--chart-dir", dir, "--boilerplate", filepath.Join(repoRoot, "hack", "boilerplate.go.txt")}
	var stderr bytes.Buffer
	if code := run(args, io.Discard, &stderr); code != 0 {
		t.Fatalf("run = %d: %s", code, stderr.String())
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("stale generated file was not removed: %v", err)
	}
	if b, err := os.ReadFile(other); err != nil || string(b) != "x" {
		t.Errorf("unrelated file changed: %q, %v", b, err)
	}
	first := map[string][]byte{}
	for rel := range renderOrFail(t) {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		first[rel] = b
	}
	if code := run(args, io.Discard, &stderr); code != 0 {
		t.Fatalf("second run = %d: %s", code, stderr.String())
	}
	for rel, b := range first {
		again, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil || !bytes.Equal(again, b) {
			t.Errorf("%s changed on the second run", rel)
		}
	}

	for _, bad := range [][]string{{"--no-such-flag"}, {"extra-arg"}} {
		if code := run(bad, io.Discard, io.Discard); code != 2 {
			t.Errorf("run(%q) = %d, want 2", bad, code)
		}
	}
	if code := run([]string{"--chart-dir", dir, "--boilerplate", filepath.Join(dir, "missing")}, io.Discard, io.Discard); code != 1 {
		t.Errorf("run with a missing boilerplate = %d, want 1", code)
	}
}
