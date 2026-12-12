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

package relay

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestNoInternalImports：本包由网关与 agent 共用（决定 XK16），不引用本仓库的任何包，所以既不会把网关或
// hub 侧可观测子包的代码经 agent 带进成员集群，也不会反过来。.golangci.yml 的 depguard 管的是同一件事；
// 这里只看本包的产品代码（不含 _test.go），直接引用为零，间接引用也就为零。
func TestNoInternalImports(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		checked++
		for _, imp := range f.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			if path == "matrspace.com/matrspace" || strings.HasPrefix(path, "matrspace.com/matrspace/") {
				t.Errorf("%s 引用了 %s", name, path)
			}
		}
	}
	if checked == 0 {
		t.Fatal("没有找到产品代码")
	}
}
