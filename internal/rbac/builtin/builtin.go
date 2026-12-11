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

// Package builtin 读取编进二进制的内置角色目录 catalog.yaml：RoleTemplate 与四种角色（RFC 0001 §10.1；
// tenancy 规格 §5）。
//
// 目录里的对象就是要写到 hub 上的 iam.matrspace.com/v1alpha1 对象。这里用本包自己的结构体按字段名严格
// 解码（未知字段即报错），不依赖 api/iam 里的 Go 类型；字段名与 tenancy 规格 §3.1 的 API 一致，Objects 给出
// 可直接 server-side apply 的 unstructured 对象。解析之后按 CRD 的 CEL 规则在 Go 里再查一遍（同 RBAC 编译器
// 的纵深防御，tenancy 规格 §6.1 第 4 步），再查目录内的引用：角色引用的模板存在且级别相符。
package builtin

import (
	"bufio"
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"

	"matrspace.com/matrspace/internal/rbac/ceiling"
	"matrspace.com/matrspace/internal/rbac/names"
)

//go:embed catalog.yaml
var catalogYAML []byte

const (
	// APIVersion 是目录里全部对象的 apiVersion。
	APIVersion = "iam.matrspace.com/v1alpha1"
	// FieldManager 是 matr-controller-manager 以 server-side apply（force）写内置对象时的字段管理者
	// （tenancy 规格 §5）：管理员对内置对象的改动在下次启动时被覆盖。
	FieldManager = "matr-builtin"
)

// Kind 是目录里对象的种类。
type Kind string

// 目录里的五种对象。
const (
	KindRoleTemplate      Kind = "RoleTemplate"
	KindGlobalRole        Kind = "GlobalRole"
	KindMemberClusterRole Kind = "MemberClusterRole"
	KindWorkspaceRole     Kind = "WorkspaceRole"
	KindProjectRole       Kind = "ProjectRole"
)

// Level 是角色级别在 API 里的写法（RoleTemplate.spec.levels 的枚举）。
type Level string

// 四个级别。
const (
	LevelGlobal    Level = "Global"
	LevelCluster   Level = "Cluster"
	LevelWorkspace Level = "Workspace"
	LevelProject   Level = "Project"
)

// Valid 报告 l 是不是四个级别之一（区分大小写）。
func (l Level) Valid() bool {
	switch l {
	case LevelGlobal, LevelCluster, LevelWorkspace, LevelProject:
		return true
	}
	return false
}

// Name 返回级别在对象名与组名里的写法（names.Level）。
func (l Level) Name() names.Level { return names.Level(strings.ToLower(string(l))) }

// Level 返回角色种类的级别；RoleTemplate 与未知种类返回空串。
func (k Kind) Level() Level {
	switch k {
	case KindGlobalRole:
		return LevelGlobal
	case KindMemberClusterRole:
		return LevelCluster
	case KindWorkspaceRole:
		return LevelWorkspace
	case KindProjectRole:
		return LevelProject
	}
	return ""
}

// 与 CRD 校验相同的上限（tenancy 规格 §3.1）。长度按字符计，与 CRD 的 maxLength 相同。
const (
	maxRules              = 64
	maxTemplates          = 64
	maxGlobalRoleSubjects = 8
	maxDisplayName        = 128
	maxDescription        = 1024
)

// RoleTemplate 是一个内置模板。
type RoleTemplate struct {
	Name string
	Spec RoleTemplateSpec
}

// RoleTemplateSpec 与 API 的 RoleTemplateSpec 同名同义（内置模板不用 aggregateTo）。
type RoleTemplateSpec struct {
	DisplayName string  `json:"displayName,omitempty"`
	Description string  `json:"description,omitempty"`
	Levels      []Level `json:"levels"`
	// HubRules 是对 hub 平台资源的规则。
	HubRules []rbacv1.PolicyRule `json:"hubRules,omitempty"`
	// MemberRules 是对成员集群 Kubernetes 资源的规则。
	MemberRules []rbacv1.PolicyRule `json:"memberRules,omitempty"`
}

// Role 是一个内置角色（四种角色之一）。
type Role struct {
	Kind Kind
	Name string
	Spec RoleSpec
}

// RoleSpec 是四种角色共用的字段；BindClusterAdmin 只用于 GlobalRole 与 MemberClusterRole，
// GlobalRoleSubjects 只用于 WorkspaceRole。
type RoleSpec struct {
	DisplayName string   `json:"displayName,omitempty"`
	Description string   `json:"description,omitempty"`
	Templates   []string `json:"templates,omitempty"`
	// BindClusterAdmin：完整档成员集群上另把该角色的组绑定到 cluster-admin（system.admin）。
	BindClusterAdmin bool `json:"bindClusterAdmin,omitempty"`
	// GlobalRoleSubjects：这些全局角色的组另作为本角色在每个环境命名空间里的 RoleBinding 的主体。
	GlobalRoleSubjects []string `json:"globalRoleSubjects,omitempty"`
}

// Catalog 是解析好的目录，对象按文件里的顺序排列。
type Catalog struct {
	Templates []RoleTemplate
	Roles     []Role
}

// Load 解析编进二进制的目录。每次调用都重新解析，返回的对象归调用方所有。
func Load() (*Catalog, error) { return Parse(catalogYAML) }

// Parse 解析多文档 YAML 形式的目录并校验。
func Parse(data []byte) (*Catalog, error) {
	c := &Catalog{}
	r := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(data)))
	for i := 0; ; i++ {
		doc, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("document %d: %w", i, err)
		}
		if err := c.add(doc); err != nil {
			return nil, fmt.Errorf("document %d: %w", i, err)
		}
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	return c, nil
}

// document 是目录里一个对象的外层。metadata 只允许 name：标签由 Objects 统一加。
type document struct {
	APIVersion string `json:"apiVersion"`
	Kind       Kind   `json:"kind"`
	Metadata   struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Spec json.RawMessage `json:"spec"`
}

func (c *Catalog) add(doc []byte) error {
	j, err := yaml.YAMLToJSONStrict(doc) // 重复的键也算错
	if err != nil {
		return err
	}
	if t := bytes.TrimSpace(j); len(t) == 0 || string(t) == "null" {
		return nil // 只有注释的文档
	}
	var d document
	if err := strictUnmarshal(j, &d); err != nil {
		return err
	}
	if d.APIVersion != APIVersion {
		return fmt.Errorf("%s %q: apiVersion %q, want %q", d.Kind, d.Metadata.Name, d.APIVersion, APIVersion)
	}
	if len(d.Spec) == 0 {
		return fmt.Errorf("%s %q: missing spec", d.Kind, d.Metadata.Name)
	}
	switch d.Kind {
	case KindRoleTemplate:
		t := RoleTemplate{Name: d.Metadata.Name}
		if err := strictUnmarshal(d.Spec, &t.Spec); err != nil {
			return fmt.Errorf("%s %q: %w", d.Kind, t.Name, err)
		}
		c.Templates = append(c.Templates, t)
	case KindGlobalRole, KindMemberClusterRole, KindWorkspaceRole, KindProjectRole:
		r := Role{Kind: d.Kind, Name: d.Metadata.Name}
		if err := strictUnmarshal(d.Spec, &r.Spec); err != nil {
			return fmt.Errorf("%s %q: %w", d.Kind, r.Name, err)
		}
		c.Roles = append(c.Roles, r)
	default:
		return fmt.Errorf("unknown kind %q", d.Kind)
	}
	return nil
}

func strictUnmarshal(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("trailing data")
	}
	return nil
}

// Template 按名字找模板。
func (c *Catalog) Template(name string) (RoleTemplate, bool) {
	i := slices.IndexFunc(c.Templates, func(t RoleTemplate) bool { return t.Name == name })
	if i < 0 {
		return RoleTemplate{}, false
	}
	return c.Templates[i], true
}

// Role 按种类与名字找角色。
func (c *Catalog) Role(kind Kind, name string) (Role, bool) {
	i := slices.IndexFunc(c.Roles, func(r Role) bool { return r.Kind == kind && r.Name == name })
	if i < 0 {
		return Role{}, false
	}
	return c.Roles[i], true
}

// HubRules 返回角色引用的各模板的 hub 规则，按模板顺序拼接，不合并（合并与排序是编译器的事）。
func (c *Catalog) HubRules(r Role) []rbacv1.PolicyRule {
	return c.rules(r, func(t RoleTemplate) []rbacv1.PolicyRule { return t.Spec.HubRules })
}

// MemberRules 返回角色引用的各模板的成员集群规则，按模板顺序拼接，不合并。
func (c *Catalog) MemberRules(r Role) []rbacv1.PolicyRule {
	return c.rules(r, func(t RoleTemplate) []rbacv1.PolicyRule { return t.Spec.MemberRules })
}

func (c *Catalog) rules(r Role, part func(RoleTemplate) []rbacv1.PolicyRule) []rbacv1.PolicyRule {
	var out []rbacv1.PolicyRule
	for _, name := range r.Spec.Templates {
		if t, ok := c.Template(name); ok {
			for _, pr := range part(t) {
				out = append(out, *pr.DeepCopy())
			}
		}
	}
	return out
}

// Objects 返回目录里的全部对象，先模板后角色，带标签 iam.matrspace.com/builtin: "true"，供
// matr-controller-manager 以 server-side apply 写入 hub。
func (c *Catalog) Objects() ([]*unstructured.Unstructured, error) {
	var out []*unstructured.Unstructured
	add := func(kind Kind, name string, spec any) error {
		b, err := json.Marshal(spec)
		if err != nil {
			return err
		}
		var s map[string]any
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		u := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": APIVersion,
			"kind":       string(kind),
			"metadata": map[string]any{
				"name":   name,
				"labels": map[string]any{names.LabelBuiltin: "true"},
			},
			"spec": s,
		}}
		out = append(out, u)
		return nil
	}
	for _, t := range c.Templates {
		if err := add(KindRoleTemplate, t.Name, t.Spec); err != nil {
			return nil, err
		}
	}
	for _, r := range c.Roles {
		if err := add(r.Kind, r.Name, r.Spec); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// validate 按 CRD 的 CEL 规则（tenancy 规格 §3.1）与目录内的引用关系检查整个目录，返回全部问题。
func (c *Catalog) validate() error {
	var errs []error
	fail := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	seen := map[Kind]map[string]bool{}
	unique := func(kind Kind, name string) {
		if err := names.ValidateRoleName(name); err != nil {
			fail("%s: %w", kind, err)
		}
		if seen[kind] == nil {
			seen[kind] = map[string]bool{}
		}
		if seen[kind][name] {
			fail("%s %q: duplicate", kind, name)
		}
		seen[kind][name] = true
	}

	texts := func(where, displayName, description string) {
		if n := utf8.RuneCountInString(displayName); n > maxDisplayName {
			fail("%s: displayName has %d characters, more than %d", where, n, maxDisplayName)
		}
		if n := utf8.RuneCountInString(description); n > maxDescription {
			fail("%s: description has %d characters, more than %d", where, n, maxDescription)
		}
	}

	hubGroups := append(slices.Clone(ceiling.KernelPlatformGroups), ceiling.ObservabilityGroup)
	for _, t := range c.Templates {
		unique(KindRoleTemplate, t.Name)
		where := fmt.Sprintf("RoleTemplate %q", t.Name)
		texts(where, t.Spec.DisplayName, t.Spec.Description)
		if len(t.Spec.Levels) == 0 {
			fail("%s: levels must not be empty", where)
		}
		for i, l := range t.Spec.Levels {
			if !l.Valid() {
				fail("%s: unknown level %q", where, l)
			}
			if slices.Contains(t.Spec.Levels[:i], l) {
				fail("%s: duplicate level %q", where, l)
			}
		}
		if len(t.Spec.HubRules) == 0 && len(t.Spec.MemberRules) == 0 {
			fail("%s: has neither hubRules nor memberRules", where)
		}
		if len(t.Spec.HubRules) > maxRules || len(t.Spec.MemberRules) > maxRules {
			fail("%s: more than %d rules", where, maxRules)
		}
		for i, r := range t.Spec.HubRules {
			for _, msg := range checkRule(r, false) {
				fail("%s hubRules[%d]: %s", where, i, msg)
			}
			for _, g := range r.APIGroups {
				if !slices.Contains(hubGroups, g) {
					fail("%s hubRules[%d]: API group %q is not a platform group", where, i, g)
				}
			}
		}
		for i, r := range t.Spec.MemberRules {
			for _, msg := range checkRule(r, true) {
				fail("%s memberRules[%d]: %s", where, i, msg)
			}
		}
	}

	for _, r := range c.Roles {
		unique(r.Kind, r.Name)
		where := fmt.Sprintf("%s %q", r.Kind, r.Name)
		texts(where, r.Spec.DisplayName, r.Spec.Description)
		if len(r.Spec.Templates) == 0 {
			fail("%s: templates must not be empty", where)
		}
		if len(r.Spec.Templates) > maxTemplates {
			fail("%s: more than %d templates", where, maxTemplates)
		}
		for i, name := range r.Spec.Templates {
			if slices.Contains(r.Spec.Templates[:i], name) {
				fail("%s: duplicate template %q", where, name)
				continue
			}
			t, ok := c.Template(name)
			switch {
			case !ok:
				fail("%s: template %q not found", where, name)
			case !slices.Contains(t.Spec.Levels, r.Kind.Level()):
				fail("%s: template %q is not allowed at level %s", where, name, r.Kind.Level())
			}
		}
		if r.Spec.BindClusterAdmin && r.Kind != KindGlobalRole && r.Kind != KindMemberClusterRole {
			fail("%s: bindClusterAdmin is only for GlobalRole and MemberClusterRole", where)
		}
		if len(r.Spec.GlobalRoleSubjects) > 0 && r.Kind != KindWorkspaceRole {
			fail("%s: globalRoleSubjects is only for WorkspaceRole", where)
		}
		if len(r.Spec.GlobalRoleSubjects) > maxGlobalRoleSubjects {
			fail("%s: more than %d globalRoleSubjects", where, maxGlobalRoleSubjects)
		}
		for _, g := range r.Spec.GlobalRoleSubjects {
			if _, ok := c.Role(KindGlobalRole, g); !ok {
				fail("%s: globalRoleSubjects refers to unknown GlobalRole %q", where, g)
			}
		}
	}
	return errors.Join(errs...)
}

// checkRule 返回一条规则违反的约束。member 为 true 时按成员集群规则检查：不能有任何通配（RFC 0001 §10.3、
// RFC 0002 §7.2 护栏 3）；hub 规则只禁 impersonate 一类动词。两者都不能写非资源 URL。
func checkRule(r rbacv1.PolicyRule, member bool) []string {
	var out []string
	if len(r.NonResourceURLs) > 0 {
		out = append(out, "nonResourceURLs are not allowed")
	}
	if len(r.APIGroups) == 0 || len(r.Resources) == 0 || len(r.Verbs) == 0 {
		out = append(out, "apiGroups, resources and verbs must not be empty")
	}
	for _, v := range r.Verbs {
		if v == "impersonate" || strings.HasPrefix(v, "impersonate:") || strings.HasPrefix(v, "impersonate-on:") {
			out = append(out, fmt.Sprintf("verb %q is not allowed", v))
		}
		if member && (v == rbacv1.VerbAll || v == "escalate" || v == "bind") {
			out = append(out, fmt.Sprintf("verb %q is not allowed in memberRules", v))
		}
	}
	if member && (slices.Contains(r.APIGroups, rbacv1.APIGroupAll) || slices.ContainsFunc(r.Resources, func(s string) bool {
		return s == rbacv1.ResourceAll || strings.HasPrefix(s, "*/")
	})) {
		out = append(out, "wildcard API groups and resources are not allowed in memberRules")
	}
	return out
}
