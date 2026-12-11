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

// Command gen-rbac 把 internal/rbac/ceiling 里的规则表写成内核 chart 用的副本（make generate 经 mk/rbac.mk
// 调用，make verify-generate 比对），让 chart 与 Go 代码用同一份表（v0.3.0 集成计划 K18、K28、K29）：
//
//	templates/generated/_ceiling.tpl        助手 matrspace.nonSensitiveRead（原先手写在 _helpers.tpl 里）
//	files/hub-console-ceiling-rules.yaml    hub console 上限里平台组的规则（不含身份状态）
//	files/tenant-ceiling-rules.yaml         租户上限 matr:agent:tenant-ceiling:builtin 的规则
//
// 两个 files/ 里的文件是规则列表，供模板用 .Files.Get 读进 ClusterRole 的 rules（同 controller-manager-rules.yaml）。
// 目前还没有模板读它们：hub console 上限仍是 impersonation.yaml 里的 resources: ["*"]，由 hub chart 的整合项
// 换成这份文件；租户上限随 hub 的应用器角色一起进 chart。
// 输出只取决于 Go 里的表，重复运行结果逐字节相同。
//
// 用法：go run ./hack/tools/gen-rbac --chart-dir charts/matrspace --boilerplate hack/boilerplate.go.txt
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"

	"matrspace.com/matrspace/internal/rbac/ceiling"
)

// 生成的文件，路径相对 chart 目录。
const (
	generatedDir       = "templates/generated"
	helperFile         = generatedDir + "/_ceiling.tpl"
	hubConsoleCeiling  = "files/hub-console-ceiling-rules.yaml"
	tenantCeilingRules = "files/tenant-ceiling-rules.yaml"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gen-rbac", flag.ContinueOnError)
	fs.SetOutput(stderr)
	chartDir := fs.String("chart-dir", filepath.Join("charts", "matrspace"), "内核 chart 的目录")
	boilerplate := fs.String("boilerplate", filepath.Join("hack", "boilerplate.go.txt"), "许可头样板（Go 注释形式）")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "gen-rbac: unexpected arguments %q\n", fs.Args())
		return 2
	}
	header, err := os.ReadFile(*boilerplate)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "gen-rbac:", err)
		return 1
	}
	files, err := render(header)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "gen-rbac:", err)
		return 1
	}
	if err := write(*chartDir, files, stdout); err != nil {
		_, _ = fmt.Fprintln(stderr, "gen-rbac:", err)
		return 1
	}
	return 0
}

// write 把 files 写到 chartDir 下，并删掉 templates/generated/ 里不再生成的文件（这个目录只放本工具的产物，
// 留下旧文件 verify-generate 也发现不了）。
func write(chartDir string, files map[string][]byte, stdout io.Writer) error {
	for _, rel := range sortedKeys(files) {
		p := filepath.Join(chartDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, files[rel], 0o644); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(stdout, "已生成 %s\n", filepath.ToSlash(filepath.Join(chartDir, rel)))
	}
	dir := filepath.Join(chartDir, filepath.FromSlash(generatedDir))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		rel := generatedDir + "/" + e.Name()
		if _, ok := files[rel]; ok {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(stdout, "已删除 %s\n", filepath.ToSlash(filepath.Join(chartDir, rel)))
	}
	return nil
}

func sortedKeys(m map[string][]byte) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// render 返回要生成的文件（路径相对 chart 目录）。boilerplate 是 Go 注释形式的许可头，套成 Helm 注释放在
// 模板文件开头（hack/verify-boilerplate.sh 检查 templates/ 下的每个文件）。
func render(boilerplate []byte) (map[string][]byte, error) {
	header, err := helmHeader(boilerplate)
	if err != nil {
		return nil, err
	}
	hub, err := rulesFile(ceiling.HubConsoleCeilingRules(),
		"ceiling.HubConsoleCeilingRules",
		"hub 上 console 通道 impersonator 的上限 matr:hub-impersonator:console:ceiling 里平台组的规则：逐个列出内核",
		"平台资源，不含身份状态（accesstokens、revocations 与三类 OAuth 授权状态；集成计划 K18），也不含子资源",
		"（决定 K-107）。")
	if err != nil {
		return nil, err
	}
	tenant, err := rulesFile(ceiling.TenantCeilingRules(),
		"ceiling.TenantCeilingRules",
		"租户上限的内置部分 matr:agent:tenant-ceiling:builtin（RFC 0002 附录 B.9，加多集群规格 C23 的只读清单与",
		"namespaces 的 delete，集成计划 K28）。")
	if err != nil {
		return nil, err
	}
	return map[string][]byte{
		helperFile:         append(header, helper()...),
		hubConsoleCeiling:  hub,
		tenantCeilingRules: tenant,
	}, nil
}

// helmHeader 把 /* … */ 形式的许可头改成 Helm 模板注释 {{- /* … */ -}}，不进渲染结果。
func helmHeader(boilerplate []byte) ([]byte, error) {
	text := strings.TrimSpace(string(boilerplate))
	inner, ok := strings.CutPrefix(text, "/*\n")
	if ok {
		inner, ok = strings.CutSuffix(inner, "\n*/")
	}
	if !ok {
		return nil, errors.New("boilerplate is not a /* ... */ comment")
	}
	return []byte("{{- /*\n" + inner + "\n*/ -}}\n"), nil
}

// helper 生成 matrspace.nonSensitiveRead：每个 API 组一条规则，动词取调用方 dict 里的 verbs。
func helper() []byte {
	var b bytes.Buffer
	b.WriteString(`{{- /*
由 make generate（hack/tools/gen-rbac）从 internal/rbac/ceiling.NonSensitiveRead 生成，不要手工修改。
*/ -}}
{{/*
非敏感资源的读规则（不含 secrets）：Hub 类型集群在成员路径上的全集群只读（RFC 0001 §9.5），impersonator 的上限与
平台角色的授权共用这一份列表。dict 的 verbs 是动词列表。
*/}}
{{- define "matrspace.nonSensitiveRead" -}}
`)
	for _, r := range ceiling.NonSensitiveRead() {
		fmt.Fprintf(&b, "- apiGroups: %s\n  resources: %s\n  verbs: {{ toJson .verbs }}\n", flowList(r.APIGroups), flowList(r.Resources))
	}
	b.WriteString("{{- end -}}\n")
	return b.Bytes()
}

// flowList 把字符串列表写成 YAML 流式列表 ["a", "b"]，元素一律加双引号（与原先手写的助手一致）。
func flowList(items []string) string {
	q := make([]string, len(items))
	for i, s := range items {
		q[i] = strconv.Quote(s)
	}
	return "[" + strings.Join(q, ", ") + "]"
}

// rulesFile 把规则写成 YAML 列表，前面是说明来源的注释。
func rulesFile(rules []rbacv1.PolicyRule, source string, about ...string) ([]byte, error) {
	body, err := yaml.Marshal(rules)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "# 由 make generate（hack/tools/gen-rbac）从 internal/rbac/%s 生成，不要手工修改。\n", source)
	for _, line := range about {
		b.WriteString("# " + line + "\n")
	}
	b.Write(body)
	return b.Bytes(), nil
}
