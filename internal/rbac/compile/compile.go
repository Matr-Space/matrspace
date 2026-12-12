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
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

// Compiled 是一份 Snapshot 展平、分类之前的公共部分：模板与角色只展平一次，在用的（作用域, 角色）只算
// 一次，之后 Hub 与每个集群的 Cluster 都从这里渲染。Compiled 只读，可以并发调用它的方法。
type Compiled struct {
	opts      Options
	templates *templateIndex
	// templateNames 是全部（未在删除的）模板名，已排序。
	templateNames []string
	roles         map[RoleKey]*compiledRole
	// workspaceGlobalSubjects 是带 globalRoleSubjects 的企业空间角色，已排序。
	workspaceGlobalSubjects []string

	clusters map[string]*clusterv1alpha1.Cluster
	// workspaces 是名字合法的企业空间，在删除的也在：它的项目在删除期间仍要渲染显式删除的命名空间
	// （tenancy 规格 §7.3、§7.4 第 7 步）。授权与在用只看 workspaceLive 的。
	workspaces map[string]*tenantv1alpha1.Workspace
	projects   map[types.UID]*project           // 所属企业空间存在的（项目与企业空间都可能在删除，见 live）
	byHubNS    map[string]*project              // matr-proj-<UID> → 项目
	byWS       map[string][]*project            // 企业空间 → 项目，按名字排序
	claims     []*tenantv1alpha1.NamespaceClaim // 没有在删除的，按名字排序

	// 在用的（作用域, 角色）。
	globalInUse    map[string]bool
	clusterInUse   map[string]map[string]bool    // 集群名 → 角色
	workspaceInUse map[string]map[string]bool    // 企业空间 → 角色
	projectInUse   map[types.UID]map[string]bool // 项目 UID → 角色
}

type compiledRole struct {
	flat     Flat
	problems []Problem
	// classes 是在两个能编译的档位上的分类，编译时算好：Covers 不便宜，每个环境命名空间都要查一遍角色的去向。
	classes map[Profile]Classification
}

type project struct {
	obj       *tenantv1alpha1.Project
	workspace string
	ws        *tenantv1alpha1.Workspace
}

// live 报告项目可以授权：项目与所属企业空间都没有在删除。不 live 的项目不授予任何权限，它的环境按已移除
// 渲染（删除策略为 Delete 时显式删除命名空间，Retain 时由租户同步器停用）。
func (p *project) live() bool { return p.obj.DeletionTimestamp == nil && p.ws.DeletionTimestamp == nil }

// workspaceLive 报告企业空间 ws 存在且没有在删除：在删除的企业空间不授予任何权限（绑定不算在用、不授权集群）。
func (c *Compiled) workspaceLive(ws string) bool {
	w := c.workspaces[ws]
	return w != nil && w.DeletionTimestamp == nil
}

// Compile 校验参数与输入，展平全部角色，算出在用的（作用域, 角色）。只在参数不合法或输入里有重名对象时
// 返回错误；单个模板、角色、绑定的问题不阻断编译，报在 Roles 与 Templates 里，不合法的绑定按不存在处理。
func Compile(s *Snapshot, o Options) (*Compiled, error) {
	if err := o.validate(); err != nil {
		return nil, fmt.Errorf("invalid options: %w", err)
	}
	if err := s.checkDuplicates(); err != nil {
		return nil, err
	}
	c := &Compiled{
		opts:           o,
		templates:      indexTemplates(s.Templates),
		roles:          map[RoleKey]*compiledRole{},
		clusters:       map[string]*clusterv1alpha1.Cluster{},
		workspaces:     map[string]*tenantv1alpha1.Workspace{},
		projects:       map[types.UID]*project{},
		byHubNS:        map[string]*project{},
		byWS:           map[string][]*project{},
		globalInUse:    map[string]bool{},
		clusterInUse:   map[string]map[string]bool{},
		workspaceInUse: map[string]map[string]bool{},
		projectInUse:   map[types.UID]map[string]bool{},
	}
	c.templateNames = slices.Sorted(maps.Keys(c.templates.byName))
	c.addRoles(s)
	c.addScopes(s)
	c.addBindings(s)
	return c, nil
}

func (c *Compiled) addRole(meta *metav1.ObjectMeta, r Role) {
	// 名字不合法（CRD 校验之外写入的）或正在删除的角色按不存在处理：它的名字要进对象名与组名。
	if meta.DeletionTimestamp != nil || names.ValidateRoleName(meta.Name) != nil {
		return
	}
	f, problems := c.templates.flatten(r)
	c.roles[r.Key] = &compiledRole{flat: f, problems: problems, classes: map[Profile]Classification{
		ProfileFull: Classify(f, ProfileFull),
		ProfileHub:  Classify(f, ProfileHub),
	}}
}

func (c *Compiled) addRoles(s *Snapshot) {
	for i := range s.GlobalRoles {
		o := &s.GlobalRoles[i]
		c.addRole(&o.ObjectMeta, Role{Key: RoleKey{iamv1alpha1.RoleKindGlobal, o.Name},
			Templates: o.Spec.Templates, BindClusterAdmin: o.Spec.BindClusterAdmin})
	}
	for i := range s.MemberClusterRoles {
		o := &s.MemberClusterRoles[i]
		c.addRole(&o.ObjectMeta, Role{Key: RoleKey{iamv1alpha1.RoleKindMemberCluster, o.Name},
			Templates: o.Spec.Templates, BindClusterAdmin: o.Spec.BindClusterAdmin})
	}
	for i := range s.WorkspaceRoles {
		o := &s.WorkspaceRoles[i]
		var subjects []string
		for _, g := range o.Spec.GlobalRoleSubjects {
			if names.ValidateRoleName(g) == nil {
				subjects = append(subjects, g)
			}
		}
		slices.Sort(subjects)
		c.addRole(&o.ObjectMeta, Role{Key: RoleKey{iamv1alpha1.RoleKindWorkspace, o.Name},
			Templates: o.Spec.Templates, GlobalRoleSubjects: slices.Compact(subjects)})
	}
	for i := range s.ProjectRoles {
		o := &s.ProjectRoles[i]
		c.addRole(&o.ObjectMeta, Role{Key: RoleKey{iamv1alpha1.RoleKindProject, o.Name}, Templates: o.Spec.Templates})
	}
	for k, r := range c.roles {
		if k.Kind == iamv1alpha1.RoleKindWorkspace && len(r.flat.GlobalRoleSubjects) > 0 {
			c.workspaceGlobalSubjects = append(c.workspaceGlobalSubjects, k.Name)
		}
	}
	slices.Sort(c.workspaceGlobalSubjects)
}

func (c *Compiled) addScopes(s *Snapshot) {
	for i := range s.Clusters {
		cl := &s.Clusters[i]
		if names.ValidateClusterName(cl.Name) == nil {
			c.clusters[cl.Name] = cl
		}
	}
	for i := range s.Workspaces {
		ws := &s.Workspaces[i]
		if names.ValidateWorkspaceName(ws.Name) == nil {
			c.workspaces[ws.Name] = ws
		}
	}
	for i := range s.Projects {
		p := &s.Projects[i]
		ws, ok := strings.CutPrefix(p.Namespace, tenantv1alpha1.WorkspaceNamespacePrefix)
		if !ok || c.workspaces[ws] == nil || p.UID == "" || names.ValidateProjectName(p.Name) != nil {
			continue
		}
		pr := &project{obj: p, workspace: ws, ws: c.workspaces[ws]}
		c.projects[p.UID] = pr
		c.byHubNS[names.ProjectHubNamespace(string(p.UID))] = pr
		c.byWS[ws] = append(c.byWS[ws], pr)
	}
	for _, ps := range c.byWS {
		slices.SortFunc(ps, func(a, b *project) int { return strings.Compare(a.obj.Name, b.obj.Name) })
	}
	for i := range s.NamespaceClaims {
		if cl := &s.NamespaceClaims[i]; cl.DeletionTimestamp == nil {
			c.claims = append(c.claims, cl)
		}
	}
	slices.SortFunc(c.claims, func(a, b *tenantv1alpha1.NamespaceClaim) int { return strings.Compare(a.Name, b.Name) })
}

// bound 报告绑定能算作在用：没有在删除，至少一个主体，指向的同级角色存在。
func (c *Compiled) bound(meta *metav1.ObjectMeta, spec *iamv1alpha1.RoleBindingSpec, kind iamv1alpha1.RoleKind) bool {
	return meta.DeletionTimestamp == nil && len(spec.Subjects) > 0 && c.roles[RoleKey{kind, spec.RoleRef.Name}] != nil
}

func add[K comparable](m map[K]map[string]bool, k K, role string) {
	if m[k] == nil {
		m[k] = map[string]bool{}
	}
	m[k][role] = true
}

func (c *Compiled) addBindings(s *Snapshot) {
	for i := range s.GlobalRoleBindings {
		b := &s.GlobalRoleBindings[i]
		if c.bound(&b.ObjectMeta, &b.Spec, iamv1alpha1.RoleKindGlobal) {
			c.globalInUse[b.Spec.RoleRef.Name] = true
		}
	}
	for i := range s.MemberClusterRoleBindings {
		b := &s.MemberClusterRoleBindings[i]
		name, ok := strings.CutPrefix(b.Namespace, clusterv1alpha1.NamespacePrefix)
		cl := c.clusters[name]
		// 只采信 status.clusterUID 等于当前 Cluster UID 的绑定：同名重建的集群不继承旧集群上的绑定
		// （RFC 0001 §10.2）；还没写 clusterUID 的绑定也不采信，失败即关。
		if ok && cl != nil && cl.DeletionTimestamp == nil && cl.UID != "" && b.Status.ClusterUID == string(cl.UID) &&
			c.bound(&b.ObjectMeta, &b.Spec, iamv1alpha1.RoleKindMemberCluster) {
			add(c.clusterInUse, name, b.Spec.RoleRef.Name)
		}
	}
	for i := range s.WorkspaceRoleBindings {
		b := &s.WorkspaceRoleBindings[i]
		ws, ok := strings.CutPrefix(b.Namespace, tenantv1alpha1.WorkspaceNamespacePrefix)
		if ok && c.workspaceLive(ws) && c.bound(&b.ObjectMeta, &b.Spec, iamv1alpha1.RoleKindWorkspace) {
			add(c.workspaceInUse, ws, b.Spec.RoleRef.Name)
		}
	}
	for i := range s.ProjectRoleBindings {
		b := &s.ProjectRoleBindings[i]
		if p := c.byHubNS[b.Namespace]; p != nil && p.live() && c.bound(&b.ObjectMeta, &b.Spec, iamv1alpha1.RoleKindProject) {
			add(c.projectInUse, p.obj.UID, b.Spec.RoleRef.Name)
		}
	}
}

// workspaceRoles 返回企业空间 ws 在成员一侧在用的企业空间角色：有 WorkspaceRoleBinding 的，加 globalRoleSubjects
// 里有在用的全局角色的（tenancy 规格 §6.3）。值表示该角色是否经 WorkspaceRoleBinding 在用。在删除的企业空间
// 没有在用的角色。
func (c *Compiled) workspaceRoles(ws string) map[string]bool {
	out := map[string]bool{}
	if !c.workspaceLive(ws) {
		return out
	}
	for r := range c.workspaceInUse[ws] {
		out[r] = true
	}
	for _, r := range c.workspaceGlobalSubjects {
		if _, ok := out[r]; ok {
			continue
		}
		if slices.ContainsFunc(c.roles[RoleKey{iamv1alpha1.RoleKindWorkspace, r}].flat.GlobalRoleSubjects,
			func(g string) bool { return c.globalInUse[g] }) {
			out[r] = false
		}
	}
	return out
}

// globalSubjects 返回企业空间角色 r 在环境命名空间里的 RoleBinding 要加的全局角色组：globalRoleSubjects 里
// 在用的全局角色（tenancy 规格 §5“globalRoleSubjects”）。
func (c *Compiled) globalSubjects(r string) []string {
	var out []string
	for _, g := range c.roles[RoleKey{iamv1alpha1.RoleKindWorkspace, r}].flat.GlobalRoleSubjects {
		if c.globalInUse[g] {
			out = append(out, names.GlobalGroup(g))
		}
	}
	return out
}

// RoleReport 是一个角色的编译结果，供 hub 编译控制器写角色的 status。
type RoleReport struct {
	Key RoleKey
	// Reason 是 Ready 条件的原因（iamv1alpha1.RoleReason*）；不是 Compiled 时 Ready 为 False，Message 列出问题。
	Reason             string
	Message            string
	EffectiveTemplates []string
	HubRuleCount       int32
	MemberRuleCount    int32
}

// Ready 报告角色没有问题。
func (r RoleReport) Ready() bool { return r.Reason == iamv1alpha1.RoleReasonCompiled }

// Roles 返回全部角色的编译结果，按级别、名字排序。
func (c *Compiled) Roles() []RoleReport {
	keys := slices.SortedFunc(maps.Keys(c.roles), compareKeys)
	out := make([]RoleReport, 0, len(keys))
	for _, k := range keys {
		r := c.roles[k]
		reason, msg := summarize(r.problems)
		out = append(out, RoleReport{
			Key:                k,
			Reason:             reason,
			Message:            msg,
			EffectiveTemplates: slices.Clone(r.flat.EffectiveTemplates),
			HubRuleCount:       int32(len(r.flat.Hub) + len(r.flat.ScopeObject)),
			MemberRuleCount:    int32(len(r.flat.Member)),
		})
	}
	return out
}

// Flat 返回角色展平后的结果（规则是副本）。
func (c *Compiled) Flat(k RoleKey) (Flat, bool) {
	r := c.roles[k]
	if r == nil {
		return Flat{}, false
	}
	f := r.flat
	f.Templates, f.GlobalRoleSubjects = slices.Clone(f.Templates), slices.Clone(f.GlobalRoleSubjects)
	f.EffectiveTemplates = slices.Clone(f.EffectiveTemplates)
	f.Hub, f.ScopeObject, f.Member = cloneRules(f.Hub), cloneRules(f.ScopeObject), cloneRules(f.Member)
	return f, true
}

// TemplateReport 是一个 RoleTemplate 的校验结果，供 hub 编译控制器写模板的 Ready 条件。
type TemplateReport struct {
	Name string
	// Reason 是 iamv1alpha1.RoleTemplateReasonValid 或 RoleTemplateReasonInvalid。
	Reason  string
	Message string
}

// Templates 返回全部模板的校验结果，按名字排序。
func (c *Compiled) Templates() []TemplateReport {
	out := make([]TemplateReport, 0, len(c.templateNames))
	for _, n := range c.templateNames {
		r := TemplateReport{Name: n, Reason: iamv1alpha1.RoleTemplateReasonValid}
		if p := c.templates.problems[n]; len(p) > 0 {
			r.Reason, r.Message = iamv1alpha1.RoleTemplateReasonInvalid, strings.Join(p, "; ")
		}
		out = append(out, r)
	}
	return out
}

// checkDuplicates 拒绝有重名对象的输入：从同一个缓存列出的对象不会重名，重名说明调用方拼错了输入，
// 编出的结果会取决于先后顺序。
func (s *Snapshot) checkDuplicates() error {
	var errs []error
	check := func(kind string, n int, key func(int) string) {
		seen := make(map[string]bool, n)
		for i := range n {
			k := key(i)
			if k == "" {
				continue // 没有 UID 的项目编译时跳过，不算重名
			}
			if seen[k] {
				errs = append(errs, fmt.Errorf("duplicate %s %q in snapshot", kind, k))
			}
			seen[k] = true
		}
	}
	nsName := func(m *metav1.ObjectMeta) string { return m.Namespace + "/" + m.Name }
	check("RoleTemplate", len(s.Templates), func(i int) string { return s.Templates[i].Name })
	check("GlobalRole", len(s.GlobalRoles), func(i int) string { return s.GlobalRoles[i].Name })
	check("MemberClusterRole", len(s.MemberClusterRoles), func(i int) string { return s.MemberClusterRoles[i].Name })
	check("WorkspaceRole", len(s.WorkspaceRoles), func(i int) string { return s.WorkspaceRoles[i].Name })
	check("ProjectRole", len(s.ProjectRoles), func(i int) string { return s.ProjectRoles[i].Name })
	check("GlobalRoleBinding", len(s.GlobalRoleBindings), func(i int) string { return s.GlobalRoleBindings[i].Name })
	check("MemberClusterRoleBinding", len(s.MemberClusterRoleBindings), func(i int) string {
		return nsName(&s.MemberClusterRoleBindings[i].ObjectMeta)
	})
	check("WorkspaceRoleBinding", len(s.WorkspaceRoleBindings), func(i int) string {
		return nsName(&s.WorkspaceRoleBindings[i].ObjectMeta)
	})
	check("ProjectRoleBinding", len(s.ProjectRoleBindings), func(i int) string {
		return nsName(&s.ProjectRoleBindings[i].ObjectMeta)
	})
	check("Workspace", len(s.Workspaces), func(i int) string { return s.Workspaces[i].Name })
	check("Project", len(s.Projects), func(i int) string { return nsName(&s.Projects[i].ObjectMeta) })
	check("Project UID", len(s.Projects), func(i int) string { return string(s.Projects[i].UID) })
	check("NamespaceClaim", len(s.NamespaceClaims), func(i int) string { return s.NamespaceClaims[i].Name })
	check("Cluster", len(s.Clusters), func(i int) string { return s.Clusters[i].Name })
	return errors.Join(errs...)
}
