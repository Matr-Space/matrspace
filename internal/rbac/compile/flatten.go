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

package compile

import (
	"fmt"
	"slices"
	"strings"

	rbacv1 "k8s.io/api/rbac/v1"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

// RoleKey 标识一个角色：种类与名字。
type RoleKey struct {
	Kind iamv1alpha1.RoleKind
	Name string
}

func (k RoleKey) String() string { return string(k.Kind) + "/" + k.Name }

// Level 返回角色种类在对象名与组名里的级别写法。
func (k RoleKey) Level() names.Level { return levelName(k.Kind.Level()) }

// kindOrder 是四种角色在输出里的顺序：平台、集群、企业空间、项目。
var kindOrder = []iamv1alpha1.RoleKind{
	iamv1alpha1.RoleKindGlobal, iamv1alpha1.RoleKindMemberCluster, iamv1alpha1.RoleKindWorkspace, iamv1alpha1.RoleKindProject,
}

func compareKeys(a, b RoleKey) int {
	if c := slices.Index(kindOrder, a.Kind) - slices.Index(kindOrder, b.Kind); c != 0 {
		return c
	}
	return strings.Compare(a.Name, b.Name)
}

// levelName 把 API 的级别（Global 等）换成名字里的写法（global 等）；未知的级别返回空串。
func levelName(l iamv1alpha1.RoleLevel) names.Level {
	switch l {
	case iamv1alpha1.RoleLevelGlobal:
		return names.LevelGlobal
	case iamv1alpha1.RoleLevelCluster:
		return names.LevelCluster
	case iamv1alpha1.RoleLevelWorkspace:
		return names.LevelWorkspace
	case iamv1alpha1.RoleLevelProject:
		return names.LevelProject
	}
	return ""
}

// Role 是展平需要的角色字段，四种角色共用。BindClusterAdmin 只有平台级与集群级角色有，GlobalRoleSubjects
// 只有企业空间级角色有。
type Role struct {
	Key                RoleKey
	Templates          []string
	BindClusterAdmin   bool
	GlobalRoleSubjects []string
}

// Flat 是展平后的角色。规则都是规范形式（Canonical）。
type Flat struct {
	Role
	// EffectiveTemplates 是实际参与编译的模板名，已排序。
	EffectiveTemplates []string
	// Hub 是 hub 规则里作用域对象以外的部分，编进作用域命名空间里的 RoleBinding（平台级为 ClusterRoleBinding）。
	Hub []rbacv1.PolicyRule
	// ScopeObject 是 hub 规则里落在作用域对象本身上的部分（集群级的 clusters、企业空间级的 workspaces、
	// 项目级的 projects），编译时按对象名限定（bindScopeObject）。平台级恒为空。
	ScopeObject []rbacv1.PolicyRule
	// Member 是成员集群规则。
	Member []rbacv1.PolicyRule
}

// Problem 是展平时发现的一个问题，Reason 取 iamv1alpha1.RoleReason* 之一。
type Problem struct {
	Reason  string
	Message string
}

// templateIndex 是按名字与 aggregateTo 目标索引的模板，附带每个模板的校验结果。
type templateIndex struct {
	byName      map[string]*iamv1alpha1.RoleTemplate
	aggregateTo map[RoleKey][]string
	problems    map[string][]string
}

func indexTemplates(templates []iamv1alpha1.RoleTemplate) *templateIndex {
	ix := &templateIndex{
		byName:      map[string]*iamv1alpha1.RoleTemplate{},
		aggregateTo: map[RoleKey][]string{},
		problems:    map[string][]string{},
	}
	for i := range templates {
		t := &templates[i]
		if t.DeletionTimestamp != nil {
			continue // 正在删除的模板按不存在处理：角色随之收窄
		}
		ix.byName[t.Name] = t
		ix.problems[t.Name] = templateProblems(t)
		for _, target := range t.Spec.AggregateTo {
			k := RoleKey{Kind: target.Kind, Name: target.Name}
			ix.aggregateTo[k] = append(ix.aggregateTo[k], t.Name)
		}
	}
	return ix
}

// Flatten 展平一个角色（tenancy 规格 §6.1）：
//
//  1. 模板 = r.Templates ∪ {aggregateTo 指向 r 的模板}；不存在的报 TemplateNotFound。
//  2. 级别不含角色级别的模板不参与，报 TemplateLevelMismatch。
//  3. 规则不合法（CRD 校验在 Go 里再查一遍，含“超出编译身份能授出的范围”）的模板整个不参与，报 InvalidRules。
//  4. 其余模板的 hub 规则与成员规则各自取并集、规范化；hub 规则里落在作用域对象上的部分另放进 ScopeObject。
//
// 有问题时其余模板照常编译：RBAC 只增不减，少一个模板只是少权限。
func Flatten(r Role, templates []iamv1alpha1.RoleTemplate) (Flat, []Problem) {
	return indexTemplates(templates).flatten(r)
}

func (ix *templateIndex) flatten(r Role) (Flat, []Problem) {
	f := Flat{Role: r}
	level := r.Key.Kind.Level()
	if levelName(level) == "" {
		return f, []Problem{{Reason: iamv1alpha1.RoleReasonInvalidRules, Message: fmt.Sprintf("unknown role kind %q", r.Key.Kind)}}
	}

	wanted := slices.Concat(r.Templates, ix.aggregateTo[r.Key])
	slices.Sort(wanted)
	wanted = slices.Compact(wanted)

	var problems []Problem
	var hub, member []atom
	for _, name := range wanted {
		t, ok := ix.byName[name]
		switch {
		case !ok:
			problems = append(problems, Problem{iamv1alpha1.RoleReasonTemplateNotFound,
				fmt.Sprintf("RoleTemplate %q not found", name)})
			continue
		case !slices.Contains(t.Spec.Levels, level):
			problems = append(problems, Problem{iamv1alpha1.RoleReasonTemplateLevelMismatch,
				fmt.Sprintf("RoleTemplate %q is not allowed at level %s", name, level)})
			continue
		case len(ix.problems[name]) > 0:
			problems = append(problems, Problem{iamv1alpha1.RoleReasonInvalidRules,
				fmt.Sprintf("RoleTemplate %q is invalid: %s", name, strings.Join(ix.problems[name], "; "))})
			continue
		}
		f.EffectiveTemplates = append(f.EffectiveTemplates, name)
		hub = append(hub, atomize(toRBAC(t.Spec.HubRules))...)
		member = append(member, atomize(toRBAC(t.Spec.MemberRules))...)
	}

	rest, scope := splitScopeObject(r.Key.Level(), hub)
	f.Hub, f.ScopeObject, f.Member = canonical(rest), canonical(scope), canonical(member)
	f.Templates = slices.Clone(r.Templates)
	f.GlobalRoleSubjects = slices.Clone(r.GlobalRoleSubjects)
	return f, problems
}

// reasonOrder 是角色有多个问题时 Ready 条件取哪个原因：先报会让模板整个失效的。
var reasonOrder = []string{
	iamv1alpha1.RoleReasonInvalidRules,
	iamv1alpha1.RoleReasonTemplateNotFound,
	iamv1alpha1.RoleReasonTemplateLevelMismatch,
}

// summarize 把问题合成角色 Ready 条件的原因与消息。没有问题时原因是 Compiled。
func summarize(problems []Problem) (reason, message string) {
	if len(problems) == 0 {
		return iamv1alpha1.RoleReasonCompiled, ""
	}
	reason = problems[0].Reason
	for _, p := range problems[1:] {
		if slices.Index(reasonOrder, p.Reason) < slices.Index(reasonOrder, reason) {
			reason = p.Reason
		}
	}
	msgs := make([]string, len(problems))
	for i, p := range problems {
		msgs[i] = p.Message
	}
	return reason, strings.Join(msgs, "; ")
}
