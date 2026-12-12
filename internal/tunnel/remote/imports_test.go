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

package remote

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const modulePath = "matrspace.com/matrspace"

// TestImportDirection：隧道的三个产品包（internal/tunnel、remote、inner）连同它们在本 module 里的全部传递依赖，
// 都不引用网关、agent、授权服务器与控制器（集成计划 §3.3：inner.NewAgentTransport 是具体类型，所以
// internal/tunnel 不引用 internal/gateway；决定 K-7 的依赖方向）。网关与 agent 都导入这些包，反向引用会把
// 一侧的代码带进另一侧。只看非测试文件。
func TestImportDirection(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("找不到 module 根目录：%v", err)
	}
	forbidden := []string{"/internal/gateway", "/internal/agent", "/internal/authserver", "/internal/controllers"}
	seen := map[string]bool{}
	var visit func(pkg string, via []string)
	visit = func(pkg string, via []string) {
		if seen[pkg] {
			return
		}
		seen[pkg] = true
		rel := strings.TrimPrefix(pkg, modulePath)
		for _, f := range forbidden {
			if rel == f || strings.HasPrefix(rel, f+"/") {
				t.Errorf("%s 引用了 %s", strings.Join(via, " → "), pkg)
				return
			}
		}
		dir := filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(rel, "/")))
		entries, err := os.ReadDir(dir)
		if err != nil {
			// api 子 module（matrspace.com/matrspace/api/...）不在根 module 的目录树里按包路径展开；它不引用 internal。
			if strings.HasPrefix(rel, "/api/") || rel == "/api" {
				return
			}
			t.Fatalf("读 %s：%v", dir, err)
		}
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, name), nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range f.Imports {
				p, err := strconv.Unquote(imp.Path.Value)
				if err != nil {
					t.Fatal(err)
				}
				if p == modulePath || strings.HasPrefix(p, modulePath+"/") {
					visit(p, append(append([]string{}, via...), pkg))
				}
			}
		}
	}
	for _, pkg := range []string{"/internal/tunnel", "/internal/tunnel/remote", "/internal/tunnel/inner"} {
		visit(modulePath+pkg, nil)
	}
	if !seen[modulePath+"/internal/pki"] || !seen[modulePath+"/internal/assertion"] {
		t.Fatalf("遍历没有走到预期的依赖：%v", seen)
	}
}
