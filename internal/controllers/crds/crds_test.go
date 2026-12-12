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

package crds

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	extensionv1alpha1 "matrspace.com/matrspace/api/extension/v1alpha1"
	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	opsv1alpha1 "matrspace.com/matrspace/api/ops/v1alpha1"
	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
	"matrspace.com/matrspace/internal/envtestutil"
	"matrspace.com/matrspace/internal/rbac/builtin"
)

func TestRunnableWaitsForCancel(t *testing.T) {
	r := &Runnable{}
	if !r.NeedLeaderElection() {
		t.Fatal("CRD 的安装与迁移只应在选主的持有者上运行")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Start(ctx) }()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Start 返回错误：%v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ctx 取消后 Start 没有返回")
	}
}

// TestKernelCRDsMatchAPITypes 核对 config/crd/bases 与六个内核 API 组注册的类型一一对应：新增类型漏了
// make generate、或删了类型留下旧 CRD，都在这里失败。只读文件，不需要 envtest 资产。
func TestKernelCRDsMatchAPITypes(t *testing.T) {
	opts := envtest.CRDInstallOptions{Paths: []string{envtestutil.KernelCRDDir(t)}, ErrorIfPathMissing: true}
	if err := envtest.ReadCRDFiles(&opts); err != nil {
		t.Fatalf("读取内核 CRD 失败：%v", err)
	}
	crds := map[schema.GroupKind]bool{}
	for _, crd := range opts.CRDs {
		gk := schema.GroupKind{Group: crd.Spec.Group, Kind: crd.Spec.Names.Kind}
		if crds[gk] {
			t.Errorf("%s 有两份 CRD", gk)
		}
		crds[gk] = true
		var storage int
		for _, v := range crd.Spec.Versions {
			if v.Name != "v1alpha1" || !v.Served {
				t.Errorf("%s 的版本 %s 应为 v1alpha1 且 served", gk, v.Name)
			}
			if v.Storage {
				storage++
			}
		}
		if storage != 1 {
			t.Errorf("%s 有 %d 个存储版本，应为 1", gk, storage)
		}
	}

	s := runtime.NewScheme()
	adds := []func(*runtime.Scheme) error{
		clusterv1alpha1.AddToScheme, deliveryv1alpha1.AddToScheme, extensionv1alpha1.AddToScheme,
		iamv1alpha1.AddToScheme, opsv1alpha1.AddToScheme, tenantv1alpha1.AddToScheme,
	}
	for _, add := range adds {
		if err := add(s); err != nil {
			t.Fatalf("AddToScheme 失败：%v", err)
		}
	}
	types := map[schema.GroupKind]bool{}
	for gvk, typ := range s.AllKnownTypes() {
		// AddToGroupVersion 另注册的公共类型（ListOptions 等）不属于 API module；列表类型没有自己的 CRD。
		if !strings.HasPrefix(typ.PkgPath(), "matrspace.com/matrspace/api/") || strings.HasSuffix(gvk.Kind, "List") {
			continue
		}
		types[gvk.GroupKind()] = true
	}

	var missing, orphan []string
	for gk := range types {
		if !crds[gk] {
			missing = append(missing, gk.String())
		}
	}
	for gk := range crds {
		if !types[gk] {
			orphan = append(orphan, gk.String())
		}
	}
	sort.Strings(missing)
	sort.Strings(orphan)
	if len(missing) > 0 {
		t.Errorf("这些类型没有 CRD（先运行 make generate）：%v", missing)
	}
	if len(orphan) > 0 {
		t.Errorf("这些 CRD 没有对应的类型：%v", orphan)
	}
	// 授权服务器的三种状态资源是这一版新加的，单独确认一次。
	for _, k := range []string{"OAuthGrant", "OAuthAuthorizationCode", "OAuthPKCEChallenge"} {
		if !crds[schema.GroupKind{Group: iamv1alpha1.GroupVersion.Group, Kind: k}] {
			t.Errorf("缺少 %s 的 CRD", k)
		}
	}
}

// validationCase 是一条 CRD 校验用例：先创建 obj；mutate、patch 或 run 非空时创建必须成功，再改它并更新
// （patch 用于 typed 对象表达不了的改动，例如整个删掉 spec；run 用于多步的操作，例如经 status 子资源连续
// 更新、再建一个对象，返回最后一步的错误）。wantErr 为空表示最后一步成功，否则最后一步必须是 Invalid 错误
// 且错误信息含 wantErr。check 在成功时检查读回的对象。
type validationCase struct {
	name string
	// before 在创建 obj 之前运行，用来清掉前面的用例留下的同名对象。
	before  func(ctx context.Context, c client.Client) error
	obj     client.Object
	mutate  func(client.Object)
	patch   client.Patch
	run     func(ctx context.Context, c client.Client, obj client.Object) error
	wantErr string
	check   func(t *testing.T, got client.Object)
}

// TestKernelCRDValidation 在 envtest（真实的 kube-apiserver）上安装内核 CRD，逐条验证 iam 与 tenant 组
// CRD 里的 CEL 规则与 schema 限制：名字规则、不可变字段、列表上限、通配与危险动词的拒绝。CEL 写错（字段
// 名是 CEL 保留字、对可选字段的转换规则不生效、开销估算超预算）只有真的装进 apiserver 才看得出来。
//
// envtest 资产只从本地取（envtestutil）：找不到时跳过，设了 MATR_REQUIRE_ENVTEST=1 时失败。
func TestKernelCRDValidation(t *testing.T) {
	if testing.Short() {
		t.Skip("-short：跳过 envtest 测试")
	}
	assets := envtestutil.Assets(t)
	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{envtestutil.KernelCRDDir(t)},
		ErrorIfCRDPathMissing: true,
		BinaryAssetsDirectory: assets,
	}
	cfg, err := env.Start()
	if err != nil {
		t.Fatalf("启动 envtest 失败（CEL 规则不合法或开销超预算时 CRD 装不上）：%v", err)
	}
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Logf("停止 envtest 失败：%v", err)
		}
	})

	s := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{clientgoscheme.AddToScheme, iamv1alpha1.AddToScheme, tenantv1alpha1.AddToScheme} {
		if err := add(s); err != nil {
			t.Fatalf("AddToScheme 失败：%v", err)
		}
	}
	c, err := client.New(cfg, client.Options{Scheme: s})
	if err != nil {
		t.Fatalf("创建 client 失败：%v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	for _, ns := range []string{iamv1alpha1.IdentityNamespace, testWorkspaceNS, testClusterNS, testProjectNS, sampleWorkspaceNS} {
		if err := c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}); err != nil {
			t.Fatalf("创建命名空间 %s 失败：%v", ns, err)
		}
	}

	groups := []struct {
		name  string
		cases []validationCase
	}{
		{"roles", roleCases()},
		{"roletemplates", roleTemplateCases()},
		{"bindings", bindingCases()},
		{"users-groups", userGroupCases()},
		{"accesstokens", accessTokenCases()},
		{"oauthclients", oauthClientCases()},
		{"mcpaccesspolicies", mcpPolicyCases()},
		{"identity-state", identityStateCases()},
		{"workspaces", workspaceCases()},
		{"projects", projectCases()},
		{"namespaceclaims", namespaceClaimCases()},
		{"samples", sampleCases(t)},
		{"builtin", builtinCases(t)},
	}
	for _, g := range groups {
		t.Run(g.name, func(t *testing.T) {
			for _, tc := range g.cases {
				t.Run(tc.name, func(t *testing.T) { runValidationCase(ctx, t, c, tc) })
			}
		})
	}
}

func runValidationCase(ctx context.Context, t *testing.T, c client.Client, tc validationCase) {
	t.Helper()
	if tc.before != nil {
		if err := tc.before(ctx, c); err != nil {
			t.Fatalf("准备失败：%v", err)
		}
	}
	obj := tc.obj.DeepCopyObject().(client.Object)
	err := c.Create(ctx, obj)
	switch {
	case tc.mutate != nil:
		if err != nil {
			t.Fatalf("创建失败：%v", err)
		}
		tc.mutate(obj)
		err = c.Update(ctx, obj)
	case tc.patch != nil:
		if err != nil {
			t.Fatalf("创建失败：%v", err)
		}
		err = c.Patch(ctx, obj, tc.patch)
	case tc.run != nil:
		if err != nil {
			t.Fatalf("创建失败：%v", err)
		}
		err = tc.run(ctx, c, obj)
	}
	if tc.wantErr == "" {
		if err != nil {
			t.Fatalf("期望成功，得到：%v", err)
		}
		if tc.check != nil {
			got := tc.obj.DeepCopyObject().(client.Object)
			if err := c.Get(ctx, client.ObjectKeyFromObject(obj), got); err != nil {
				t.Fatalf("读回失败：%v", err)
			}
			tc.check(t, got)
		}
		return
	}
	if err == nil {
		t.Fatalf("期望被拒绝（%q），实际成功", tc.wantErr)
	}
	if !apierrors.IsInvalid(err) || !strings.Contains(err.Error(), tc.wantErr) {
		t.Fatalf("期望 Invalid 且含 %q，得到：%v", tc.wantErr, err)
	}
	t.Logf("按预期被拒绝：%v", err)
}

const (
	// sampleWorkspaceNS 是 config/samples 里 Project 样例所在的命名空间。
	sampleWorkspaceNS = "matr-ws-workspace-sample"
	testWorkspaceNS   = "matr-ws-shop"
	testClusterNS     = "matr-cluster-c1"
	testProjectNS     = "matr-proj-0d6c5f5e-1d0b-4f39-9f58-1d1e0c3b8a11"
)

var (
	future      = metav1.NewTime(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	futureMicro = metav1.NewMicroTime(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	user        = iamv1alpha1.Subject{Kind: iamv1alpha1.SubjectUser, Name: "alice"}
)

func roleCases() []validationCase {
	return []validationCase{
		{
			name: "GlobalRole 带模板与集群管理员绑定",
			obj: &iamv1alpha1.GlobalRole{
				ObjectMeta: metav1.ObjectMeta{Name: "cluster-operator"},
				Spec: iamv1alpha1.GlobalRoleSpec{
					RoleSpec:         iamv1alpha1.RoleSpec{DisplayName: "运维", Templates: []string{"ext.viewer", "workloads-read"}},
					BindClusterAdmin: true,
				},
			},
		},
		{name: "GlobalRole 名字带点", obj: &iamv1alpha1.GlobalRole{ObjectMeta: metav1.ObjectMeta{Name: "a.b"}}, wantErr: "role name must be a DNS label"},
		{name: "GlobalRole 名字超过 63 个字符", obj: &iamv1alpha1.GlobalRole{ObjectMeta: metav1.ObjectMeta{Name: strings.Repeat("a", 64)}}, wantErr: "role name must be a DNS label"},
		{name: "MemberClusterRole 名字带点", obj: &iamv1alpha1.MemberClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "a.b"}}, wantErr: "role name must be a DNS label"},
		{name: "WorkspaceRole 名字带点", obj: &iamv1alpha1.WorkspaceRole{ObjectMeta: metav1.ObjectMeta{Name: "a.b"}}, wantErr: "role name must be a DNS label"},
		{name: "ProjectRole 名字带点", obj: &iamv1alpha1.ProjectRole{ObjectMeta: metav1.ObjectMeta{Name: "a.b"}}, wantErr: "role name must be a DNS label"},
		{
			name: "WorkspaceRole 的 globalRoleSubjects",
			obj: &iamv1alpha1.WorkspaceRole{
				ObjectMeta: metav1.ObjectMeta{Name: "member"},
				Spec:       iamv1alpha1.WorkspaceRoleSpec{GlobalRoleSubjects: []string{"platform-admin"}},
			},
		},
		{
			name: "WorkspaceRole 的 globalRoleSubjects 超过 8 个",
			obj: &iamv1alpha1.WorkspaceRole{
				ObjectMeta: metav1.ObjectMeta{Name: "too-many-subjects"},
				Spec:       iamv1alpha1.WorkspaceRoleSpec{GlobalRoleSubjects: names("r", 9)},
			},
			wantErr: "must have at most 8 items",
		},
		{
			name: "ProjectRole 的模板重复",
			obj: &iamv1alpha1.ProjectRole{
				ObjectMeta: metav1.ObjectMeta{Name: "developer"},
				Spec:       iamv1alpha1.ProjectRoleSpec{RoleSpec: iamv1alpha1.RoleSpec{Templates: []string{"a", "a"}}},
			},
			wantErr: "Duplicate value",
		},
	}
}

func roleTemplate(name string, mutate func(*iamv1alpha1.RoleTemplateSpec)) *iamv1alpha1.RoleTemplate {
	rt := &iamv1alpha1.RoleTemplate{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec:       iamv1alpha1.RoleTemplateSpec{Levels: []iamv1alpha1.RoleLevel{iamv1alpha1.RoleLevelWorkspace, iamv1alpha1.RoleLevelProject}},
	}
	if mutate != nil {
		mutate(&rt.Spec)
	}
	return rt
}

func memberRule(verbs ...string) iamv1alpha1.PolicyRule {
	return iamv1alpha1.PolicyRule{APIGroups: []string{"apps"}, Resources: []string{"deployments"}, Verbs: verbs}
}

func roleTemplateCases() []validationCase {
	withMember := func(r iamv1alpha1.PolicyRule) func(*iamv1alpha1.RoleTemplateSpec) {
		return func(s *iamv1alpha1.RoleTemplateSpec) { s.MemberRules = []iamv1alpha1.PolicyRule{r} }
	}
	withHub := func(r iamv1alpha1.PolicyRule) func(*iamv1alpha1.RoleTemplateSpec) {
		return func(s *iamv1alpha1.RoleTemplateSpec) { s.HubRules = []iamv1alpha1.PolicyRule{r} }
	}
	const memberErr = "memberRules must not use"
	const hubErr = "hubRules may only grant"
	cases := []validationCase{
		{
			// 扩展带的模板名是 <扩展名>.<名>（RFC 0003 §10.1），所以模板名不限为 DNS 标签。
			name: "合法模板，名字带扩展前缀",
			obj: roleTemplate("ext.workloads", func(s *iamv1alpha1.RoleTemplateSpec) {
				s.HubRules = []iamv1alpha1.PolicyRule{{APIGroups: []string{"tenant.matrspace.com", "observability.matrspace.com"}, Resources: []string{"*"}, Verbs: []string{"*"}}}
				s.MemberRules = []iamv1alpha1.PolicyRule{
					memberRule("get", "list", "watch", "create", "update", "patch", "delete"),
					{APIGroups: []string{""}, Resources: []string{"pods/exec"}, Verbs: []string{"get", "create"}},
					{APIGroups: []string{""}, Resources: []string{"configmaps"}, ResourceNames: []string{"settings"}, Verbs: []string{"get"}},
				}
				s.AggregateTo = []iamv1alpha1.RoleTemplateTarget{{Kind: iamv1alpha1.RoleKindWorkspace, Name: "member"}, {Kind: iamv1alpha1.RoleKindProject, Name: "developer"}}
			}),
		},
		{name: "levels 为空", obj: roleTemplate("no-levels", func(s *iamv1alpha1.RoleTemplateSpec) { s.Levels = nil }), wantErr: "spec.levels"},
		{name: "levels 重复", obj: roleTemplate("dup-levels", func(s *iamv1alpha1.RoleTemplateSpec) {
			s.Levels = []iamv1alpha1.RoleLevel{iamv1alpha1.RoleLevelGlobal, iamv1alpha1.RoleLevelGlobal}
		}), wantErr: "Duplicate value"},
		{name: "levels 取值不在枚举内", obj: roleTemplate("bad-level", func(s *iamv1alpha1.RoleTemplateSpec) {
			s.Levels = []iamv1alpha1.RoleLevel{"Namespace"}
		}), wantErr: "Unsupported value"},
		{name: "aggregateTo 的级别不在 levels 里", obj: roleTemplate("agg-mismatch", func(s *iamv1alpha1.RoleTemplateSpec) {
			s.AggregateTo = []iamv1alpha1.RoleTemplateTarget{{Kind: iamv1alpha1.RoleKindGlobal, Name: "platform-viewer"}}
		}), wantErr: "every aggregateTo target"},
		{name: "aggregateTo 的角色名不是 DNS 标签", obj: roleTemplate("agg-bad-name", func(s *iamv1alpha1.RoleTemplateSpec) {
			s.AggregateTo = []iamv1alpha1.RoleTemplateTarget{{Kind: iamv1alpha1.RoleKindProject, Name: "a.b"}}
		}), wantErr: "spec.aggregateTo[0].name"},
		{name: "规则同时有资源与非资源路径", obj: roleTemplate("mixed-rule", withHub(iamv1alpha1.PolicyRule{
			APIGroups: []string{"iam.matrspace.com"}, Resources: []string{"users"}, NonResourceURLs: []string{"/healthz"}, Verbs: []string{"get"},
		})), wantErr: "a rule either lists apiGroups and resources"},
		{name: "资源规则缺 apiGroups", obj: roleTemplate("no-groups", withMember(iamv1alpha1.PolicyRule{
			Resources: []string{"pods"}, Verbs: []string{"get"},
		})), wantErr: "a rule either lists apiGroups and resources"},
		{name: "成员规则用非资源路径", obj: roleTemplate("member-nonresource", withMember(iamv1alpha1.PolicyRule{
			NonResourceURLs: []string{"/metrics"}, Verbs: []string{"get"},
		})), wantErr: memberErr},
		{name: "成员规则 API 组通配", obj: roleTemplate("member-group-wildcard", withMember(iamv1alpha1.PolicyRule{
			APIGroups: []string{"*"}, Resources: []string{"pods"}, Verbs: []string{"get"},
		})), wantErr: memberErr},
		{name: "成员规则资源通配", obj: roleTemplate("member-resource-wildcard", withMember(iamv1alpha1.PolicyRule{
			APIGroups: []string{""}, Resources: []string{"*"}, Verbs: []string{"get"},
		})), wantErr: memberErr},
		{name: "成员规则子资源通配", obj: roleTemplate("member-subresource-wildcard", withMember(iamv1alpha1.PolicyRule{
			APIGroups: []string{""}, Resources: []string{"*/exec"}, Verbs: []string{"create"},
		})), wantErr: memberErr},
		{name: "hub 规则落在非平台 API 组", obj: roleTemplate("hub-apps", withHub(memberRule("get"))), wantErr: hubErr},
		{name: "hub 规则 API 组通配", obj: roleTemplate("hub-wildcard", withHub(iamv1alpha1.PolicyRule{
			APIGroups: []string{"*"}, Resources: []string{"*"}, Verbs: []string{"get"},
		})), wantErr: hubErr},
		{name: "hub 规则用 impersonate", obj: roleTemplate("hub-impersonate", withHub(iamv1alpha1.PolicyRule{
			APIGroups: []string{"iam.matrspace.com"}, Resources: []string{"users"}, Verbs: []string{"impersonate"},
		})), wantErr: hubErr},
		{name: "hub 规则用非资源路径", obj: roleTemplate("hub-nonresource", withHub(iamv1alpha1.PolicyRule{
			NonResourceURLs: []string{"/version"}, Verbs: []string{"get"},
		})), wantErr: hubErr},
		{name: "规则的动词为空", obj: roleTemplate("no-verbs", withMember(iamv1alpha1.PolicyRule{
			APIGroups: []string{""}, Resources: []string{"pods"},
		})), wantErr: "spec.memberRules[0].verbs"},
	}
	// 成员规则里禁止的动词（RFC 0001 §10.3）。
	for _, v := range []string{"*", "escalate", "bind", "impersonate", "impersonate:user-info", "impersonate-on:user-info:get"} {
		cases = append(cases, validationCase{
			name:    "成员规则用动词 " + v,
			obj:     roleTemplate("member-verb-"+strings.NewReplacer("*", "star", ":", "-").Replace(v), withMember(memberRule("get", v))),
			wantErr: memberErr,
		})
	}
	return cases
}

func bindingCases() []validationCase {
	grb := func(name, role string, subjects ...iamv1alpha1.Subject) *iamv1alpha1.GlobalRoleBinding {
		return &iamv1alpha1.GlobalRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec:       iamv1alpha1.RoleBindingSpec{RoleRef: iamv1alpha1.RoleRef{Name: role}, Subjects: subjects},
		}
	}
	noSpec := &unstructured.Unstructured{}
	noSpec.SetAPIVersion(iamv1alpha1.GroupVersion.String())
	noSpec.SetKind("GlobalRoleBinding")
	noSpec.SetName("no-spec")
	return []validationCase{
		{name: "GlobalRoleBinding 合法", obj: grb("alice-viewer", "platform-viewer", user, iamv1alpha1.Subject{Kind: iamv1alpha1.SubjectGroup, Name: "ops"})},
		{name: "GlobalRoleBinding 没有 spec", obj: noSpec, wantErr: "spec: Required value"},
		{name: "roleRef 不可改", obj: grb("change-role", "platform-viewer", user), mutate: func(o client.Object) {
			o.(*iamv1alpha1.GlobalRoleBinding).Spec.RoleRef.Name = "platform-admin"
		}, wantErr: "roleRef is immutable"},
		{name: "spec 不能整个删掉", obj: grb("drop-spec", "platform-viewer", user), patch: dropSpec(), wantErr: "spec: Required value"},
		{name: "主体可改", obj: grb("change-subjects", "platform-viewer", user), mutate: func(o client.Object) {
			o.(*iamv1alpha1.GlobalRoleBinding).Spec.Subjects = []iamv1alpha1.Subject{{Kind: iamv1alpha1.SubjectUser, Name: "bob"}}
		}},
		{name: "主体为空", obj: grb("no-subjects", "platform-viewer"), wantErr: "spec.subjects"},
		{name: "主体重复", obj: grb("dup-subjects", "platform-viewer", user, user), wantErr: "Duplicate value"},
		{name: "主体超过 256 个", obj: grb("many-subjects", "platform-viewer", subjects(257)...), wantErr: "must have at most 256 items"},
		{name: "主体类型不在枚举内", obj: grb("bad-kind", "platform-viewer", iamv1alpha1.Subject{Kind: "PlatformServiceAccount", Name: "bot"}), wantErr: "Unsupported value"},
		{name: "roleRef 不是 DNS 标签", obj: grb("bad-role", "a.b", user), wantErr: "spec.roleRef.name"},
		{name: "MemberClusterRoleBinding 合法", obj: mcrb("ops-admin")},
		// status.clusterUID 写入后不可改（RFC 0001 §10.2“名字不复用”）：经 status 子资源也不能把旧绑定指到
		// 同名重建的集群。
		{name: "clusterUID 第一次写入、再写同一个值", obj: mcrb("uid-set"), run: func(ctx context.Context, c client.Client, o client.Object) error {
			if err := setClusterUID(ctx, c, o, clusterUIDA); err != nil {
				return fmt.Errorf("第一次写入：%w", err)
			}
			b := o.(*iamv1alpha1.MemberClusterRoleBinding)
			b.Status.ObservedGeneration = b.Generation
			return c.Status().Update(ctx, b)
		}},
		{name: "clusterUID 不能改成别的", obj: mcrb("uid-change"), run: func(ctx context.Context, c client.Client, o client.Object) error {
			if err := setClusterUID(ctx, c, o, clusterUIDA); err != nil {
				return fmt.Errorf("第一次写入：%w", err)
			}
			return setClusterUID(ctx, c, o, clusterUIDB)
		}, wantErr: "status.clusterUID is immutable once set"},
		{name: "clusterUID 不能清空", obj: mcrb("uid-clear"), run: func(ctx context.Context, c client.Client, o client.Object) error {
			if err := setClusterUID(ctx, c, o, clusterUIDA); err != nil {
				return fmt.Errorf("第一次写入：%w", err)
			}
			return setClusterUID(ctx, c, o, "")
		}, wantErr: "status.clusterUID is immutable once set"},
		// 规则写在对象的根上：写在 status 上的话，status 整个删掉时不求值，删掉之后就能写别的 UID。
		{name: "status 不能整个删掉", obj: mcrb("uid-drop-status"), run: func(ctx context.Context, c client.Client, o client.Object) error {
			if err := setClusterUID(ctx, c, o, clusterUIDA); err != nil {
				return fmt.Errorf("第一次写入：%w", err)
			}
			return c.Status().Patch(ctx, o, client.RawPatch(types.MergePatchType, []byte(`{"status":null}`)))
		}, wantErr: "status.clusterUID is immutable once set"},
		{name: "WorkspaceRoleBinding 的 roleRef 不可改", obj: &iamv1alpha1.WorkspaceRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "alice-member", Namespace: testWorkspaceNS},
			Spec:       iamv1alpha1.RoleBindingSpec{RoleRef: iamv1alpha1.RoleRef{Name: "member"}, Subjects: []iamv1alpha1.Subject{user}},
		}, mutate: func(o client.Object) {
			o.(*iamv1alpha1.WorkspaceRoleBinding).Spec.RoleRef.Name = "admin"
		}, wantErr: "roleRef is immutable"},
		{name: "ProjectRoleBinding 合法", obj: &iamv1alpha1.ProjectRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "alice-dev", Namespace: testProjectNS},
			Spec:       iamv1alpha1.RoleBindingSpec{RoleRef: iamv1alpha1.RoleRef{Name: "developer"}, Subjects: []iamv1alpha1.Subject{user}},
		}},
	}
}

// clusterUIDA、clusterUIDB 是同名集群先后两次创建得到的 metadata.uid。
const (
	clusterUIDA = "3f2a9c1e-0b1d-4c5e-8f70-a1b2c3d4e5f6"
	clusterUIDB = "9e8d7c6b-5a49-4382-9170-f1e2d3c4b5a6"
)

func mcrb(name string) *iamv1alpha1.MemberClusterRoleBinding {
	return &iamv1alpha1.MemberClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testClusterNS},
		Spec:       iamv1alpha1.RoleBindingSpec{RoleRef: iamv1alpha1.RoleRef{Name: "cluster-admin"}, Subjects: []iamv1alpha1.Subject{user}},
	}
}

// setClusterUID 经 status 子资源把 status.clusterUID 写成 uid（空串即去掉这个字段）。
func setClusterUID(ctx context.Context, c client.Client, o client.Object, uid string) error {
	b := o.(*iamv1alpha1.MemberClusterRoleBinding)
	b.Status.ClusterUID = uid
	return c.Status().Update(ctx, b)
}

func userGroupCases() []validationCase {
	return []validationCase{
		{
			name: "User 的最近交互登录时间",
			obj:  &iamv1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "carol"}, Spec: iamv1alpha1.UserSpec{LastInteractiveLoginTime: &future}},
			check: func(t *testing.T, got client.Object) {
				if ts := got.(*iamv1alpha1.User).Spec.LastInteractiveLoginTime; ts == nil || !ts.Equal(&future) {
					t.Fatalf("lastInteractiveLoginTime 读回为 %v", ts)
				}
			},
		},
		{
			name: "Group 的成员与上游组",
			obj: &iamv1alpha1.Group{ObjectMeta: metav1.ObjectMeta{Name: "ops"}, Spec: iamv1alpha1.GroupSpec{
				Members:        []string{"alice", "bob"},
				ExternalGroups: []iamv1alpha1.ExternalGroup{{IdentityProvider: "corp-ldap", Name: "cn=ops,ou=groups,dc=example,dc=com"}},
			}},
		},
		{name: "Group 成员重复", obj: &iamv1alpha1.Group{ObjectMeta: metav1.ObjectMeta{Name: "dup"}, Spec: iamv1alpha1.GroupSpec{Members: []string{"alice", "alice"}}}, wantErr: "Duplicate value"},
		{name: "Group 上游组重复", obj: &iamv1alpha1.Group{ObjectMeta: metav1.ObjectMeta{Name: "dup-ext"}, Spec: iamv1alpha1.GroupSpec{ExternalGroups: []iamv1alpha1.ExternalGroup{
			{IdentityProvider: "corp-ldap", Name: "ops"}, {IdentityProvider: "corp-ldap", Name: "ops"},
		}}}, wantErr: "Duplicate value"},
	}
}

func accessToken(name string, mutate func(*iamv1alpha1.AccessTokenSpec)) *iamv1alpha1.AccessToken {
	at := &iamv1alpha1.AccessToken{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: iamv1alpha1.IdentityNamespace},
		Spec: iamv1alpha1.AccessTokenSpec{
			Owner:            iamv1alpha1.AccessTokenOwner{Kind: iamv1alpha1.AccessTokenOwnerUser, Name: "alice", UID: "5b0c1d52-7f61-4c3e-a2b1-3f1f8e9c0d11"},
			SecretHash:       "sha256:" + strings.Repeat("ab", 32),
			Scope:            iamv1alpha1.AccessTokenScope{Operation: iamv1alpha1.AccessTokenRead, Workspaces: []string{"shop"}, Clusters: []string{"host"}},
			ExpiresAt:        future,
			HubEpochSequence: 3,
		},
	}
	if mutate != nil {
		mutate(&at.Spec)
	}
	return at
}

func accessTokenCases() []validationCase {
	return []validationCase{
		{name: "合法", obj: accessToken("pat-valid", nil)},
		{name: "签发时没有 HubEpoch", obj: accessToken("pat-epoch0", func(s *iamv1alpha1.AccessTokenSpec) { s.HubEpochSequence = 0 })},
		{name: "spec 不可改", obj: accessToken("pat-immutable", nil), mutate: func(o client.Object) {
			o.(*iamv1alpha1.AccessToken).Spec.Scope.Operation = iamv1alpha1.AccessTokenAdmin
		}, wantErr: "spec is immutable"},
		{name: "spec 不能整个删掉", obj: accessToken("pat-drop-spec", nil), patch: dropSpec(), wantErr: "spec: Required value"},
		{name: "说明也不可改", obj: accessToken("pat-desc", nil), mutate: func(o client.Object) {
			o.(*iamv1alpha1.AccessToken).Spec.Description = "changed"
		}, wantErr: "spec is immutable"},
		{name: "密文哈希格式不对", obj: accessToken("pat-bad-hash", func(s *iamv1alpha1.AccessTokenSpec) { s.SecretHash = "plain-secret" }), wantErr: "spec.secretHash"},
		{name: "操作范围没有“全部”", obj: accessToken("pat-all", func(s *iamv1alpha1.AccessTokenSpec) { s.Scope.Operation = "all" }), wantErr: "Unsupported value"},
		{name: "操作范围必填", obj: accessToken("pat-no-op", func(s *iamv1alpha1.AccessTokenSpec) { s.Scope.Operation = "" }), wantErr: "spec.scope.operation"},
		{name: "企业空间超过 16 个", obj: accessToken("pat-many-ws", func(s *iamv1alpha1.AccessTokenSpec) { s.Scope.Workspaces = names("ws", 17) }), wantErr: "must have at most 16 items"},
		{name: "集群名不是 DNS 标签", obj: accessToken("pat-bad-cluster", func(s *iamv1alpha1.AccessTokenSpec) { s.Scope.Clusters = []string{"Host"} }), wantErr: "spec.scope.clusters[0]"},
		{name: "所有者类型只能是 User", obj: accessToken("pat-psa", func(s *iamv1alpha1.AccessTokenSpec) { s.Owner.Kind = "PlatformServiceAccount" }), wantErr: "Unsupported value"},
		{name: "纪元序号不能为负", obj: accessToken("pat-neg-epoch", func(s *iamv1alpha1.AccessTokenSpec) { s.HubEpochSequence = -1 }), wantErr: "spec.hubEpochSequence"},
	}
}

func oauthClient(name string, mutate func(*iamv1alpha1.OAuthClientSpec)) *iamv1alpha1.OAuthClient {
	oc := &iamv1alpha1.OAuthClient{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: iamv1alpha1.OAuthClientSpec{
			DisplayName:      "Claude Code",
			Public:           true,
			RedirectURIs:     []string{"http://localhost/callback", "http://127.0.0.1/callback"},
			GrantTypes:       []iamv1alpha1.OAuthGrantType{iamv1alpha1.GrantTypeAuthorizationCode, iamv1alpha1.GrantTypeRefreshToken},
			AllowedScopes:    []iamv1alpha1.OAuthScope{iamv1alpha1.ScopeMCPRead},
			AllowedResources: []iamv1alpha1.OAuthResource{iamv1alpha1.ResourceMCP},
		},
	}
	if mutate != nil {
		mutate(&oc.Spec)
	}
	return oc
}

func oauthClientCases() []validationCase {
	return []validationCase{
		{name: "预置的公开客户端", obj: oauthClient("claude-code", nil), check: func(t *testing.T, got client.Object) {
			if u := got.(*iamv1alpha1.OAuthClient).Spec.Usage; u != iamv1alpha1.UsageInteractive {
				t.Fatalf("usage 默认值为 %q，期望 Interactive", u)
			}
		}},
		{name: "回环地址带端口与 IPv6、https", obj: oauthClient("loopback", func(s *iamv1alpha1.OAuthClientSpec) {
			s.RedirectURIs = []string{"http://localhost:8976/oauth/callback", "http://[::1]/cb", "https://app.example.com/cb"}
		})},
		{name: "非回环的 http 地址", obj: oauthClient("plain-http", func(s *iamv1alpha1.OAuthClientSpec) {
			s.RedirectURIs = []string{"http://app.example.com/cb"}
		}), wantErr: "redirect URIs must use https"},
		{name: "形似回环的主机名", obj: oauthClient("fake-loopback", func(s *iamv1alpha1.OAuthClientSpec) {
			s.RedirectURIs = []string{"http://localhost.example.com/cb"}
		}), wantErr: "redirect URIs must use https"},
		{name: "没有重定向地址", obj: oauthClient("no-redirect", func(s *iamv1alpha1.OAuthClientSpec) { s.RedirectURIs = nil }), wantErr: "spec.redirectURIs"},
		{name: "客户端凭据与 mcp:write 不能并存", obj: oauthClient("cc-write", func(s *iamv1alpha1.OAuthClientSpec) {
			s.Public = false
			s.GrantTypes = []iamv1alpha1.OAuthGrantType{iamv1alpha1.GrantTypeClientCredentials}
			s.AllowedScopes = []iamv1alpha1.OAuthScope{iamv1alpha1.ScopeMCPRead, iamv1alpha1.ScopeMCPWrite}
		}), wantErr: "must not have mcp:write"},
		{name: "公开客户端不能用客户端凭据", obj: oauthClient("public-cc", func(s *iamv1alpha1.OAuthClientSpec) {
			s.GrantTypes = []iamv1alpha1.OAuthGrantType{iamv1alpha1.GrantTypeClientCredentials}
		}), wantErr: "public clients cannot use client_credentials"},
		{name: "机密客户端的客户端凭据只读", obj: oauthClient("cc-read", func(s *iamv1alpha1.OAuthClientSpec) {
			s.Public = false
			s.GrantTypes = []iamv1alpha1.OAuthGrantType{iamv1alpha1.GrantTypeClientCredentials, iamv1alpha1.GrantTypeTokenExchange}
			s.AllowedScopes = []iamv1alpha1.OAuthScope{iamv1alpha1.ScopeMCPRead, iamv1alpha1.ScopeRead}
			s.AllowedResources = []iamv1alpha1.OAuthResource{iamv1alpha1.ResourceMCP, iamv1alpha1.ResourcePlatformAPI}
			s.Usage = iamv1alpha1.UsageController
		})},
		{name: "范围不在枚举内", obj: oauthClient("bad-scope", func(s *iamv1alpha1.OAuthClientSpec) {
			s.AllowedScopes = []iamv1alpha1.OAuthScope{"mcp:all"}
		}), wantErr: "Unsupported value"},
	}
}

func mcpPolicy(name string, mutate func(*iamv1alpha1.MCPAccessPolicySpec)) *iamv1alpha1.MCPAccessPolicy {
	p := &iamv1alpha1.MCPAccessPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: iamv1alpha1.MCPAccessPolicySpec{
			Targets: iamv1alpha1.MCPPolicyTargets{Hub: true, Clusters: &metav1.LabelSelector{}},
			Read: iamv1alpha1.MCPReadRules{Allow: []iamv1alpha1.MCPResourceRule{
				{APIGroup: "", Resources: []string{"pods", "pods/log", "configmaps"}},
				{APIGroup: "apps", Resources: []string{"deployments"}},
			}},
		},
	}
	if mutate != nil {
		mutate(&p.Spec)
	}
	return p
}

func mcpPolicyCases() []validationCase {
	return []validationCase{
		{name: "内核默认策略", obj: mcpPolicy(iamv1alpha1.MCPAccessPolicyDefault, func(s *iamv1alpha1.MCPAccessPolicySpec) {
			s.Read.Allow = kernelDefaultMCPRead()
			s.Write = iamv1alpha1.MCPWriteRules{Enabled: false}
		})},
		{name: "写方向", obj: mcpPolicy("write", func(s *iamv1alpha1.MCPAccessPolicySpec) {
			s.Write = iamv1alpha1.MCPWriteRules{Enabled: true, Allow: []iamv1alpha1.MCPWriteRule{{
				MCPResourceRule: iamv1alpha1.MCPResourceRule{APIGroup: "apps", Resources: []string{"deployments/scale"}},
				Verbs:           []iamv1alpha1.MCPWriteVerb{"patch", "update"},
			}}}
		})},
		{name: "API 组通配", obj: mcpPolicy("group-wildcard", func(s *iamv1alpha1.MCPAccessPolicySpec) {
			s.Read.Allow = []iamv1alpha1.MCPResourceRule{{APIGroup: "*", Resources: []string{"pods"}}}
		}), wantErr: "apiGroup must not be a wildcard"},
		{name: "资源通配", obj: mcpPolicy("resource-wildcard", func(s *iamv1alpha1.MCPAccessPolicySpec) {
			s.Read.Allow = []iamv1alpha1.MCPResourceRule{{APIGroup: "", Resources: []string{"*"}}}
		}), wantErr: "resources must not contain wildcards"},
		{name: "子资源通配", obj: mcpPolicy("subresource-wildcard", func(s *iamv1alpha1.MCPAccessPolicySpec) {
			s.Read.Allow = []iamv1alpha1.MCPResourceRule{{APIGroup: "", Resources: []string{"pods/*"}}}
		}), wantErr: "resources must not contain wildcards"},
		{name: "写动词不在枚举内", obj: mcpPolicy("bad-verb", func(s *iamv1alpha1.MCPAccessPolicySpec) {
			s.Write.Allow = []iamv1alpha1.MCPWriteRule{{
				MCPResourceRule: iamv1alpha1.MCPResourceRule{APIGroup: "", Resources: []string{"pods"}},
				Verbs:           []iamv1alpha1.MCPWriteVerb{"escalate"},
			}}
		}), wantErr: "Unsupported value"},
		{name: "优先级不能为负", obj: mcpPolicy("neg-priority", func(s *iamv1alpha1.MCPAccessPolicySpec) { s.Priority = -1 }), wantErr: "spec.priority"},
	}
}

// kernelDefaultMCPRead 是 MCP 规格 15.3 内核默认策略 default 的读清单，确认它放得进本 CRD 的各项上限。
func kernelDefaultMCPRead() []iamv1alpha1.MCPResourceRule {
	rule := func(group string, resources ...string) iamv1alpha1.MCPResourceRule {
		return iamv1alpha1.MCPResourceRule{APIGroup: group, Resources: resources}
	}
	return []iamv1alpha1.MCPResourceRule{
		rule("", "pods", "pods/log", "services", "endpoints", "configmaps", "events", "namespaces", "nodes",
			"persistentvolumeclaims", "persistentvolumes", "resourcequotas", "limitranges", "replicationcontrollers", "serviceaccounts"),
		rule("apps", "deployments", "statefulsets", "daemonsets", "replicasets", "controllerrevisions"),
		rule("batch", "jobs", "cronjobs"),
		rule("autoscaling", "horizontalpodautoscalers"),
		rule("networking.k8s.io", "ingresses", "ingressclasses", "networkpolicies"),
		rule("gateway.networking.k8s.io", "gatewayclasses", "gateways", "httproutes", "grpcroutes", "referencegrants"),
		rule("discovery.k8s.io", "endpointslices"),
		rule("storage.k8s.io", "storageclasses", "csidrivers", "csinodes", "volumeattachments"),
		rule("policy", "poddisruptionbudgets"),
		rule("events.k8s.io", "events"),
		rule("apiextensions.k8s.io", "customresourcedefinitions"),
		rule("metrics.k8s.io", "pods", "nodes"),
		rule("rbac.authorization.k8s.io", "roles", "rolebindings", "clusterroles", "clusterrolebindings"),
		rule("iam.matrspace.com", "users", "groups", "identityproviders", "oauthclients", "accesstokens",
			"platformserviceaccounts", "roletemplates", "globalroles", "globalrolebindings", "memberclusterroles",
			"memberclusterrolebindings", "workspaceroles", "workspacerolebindings", "projectroles",
			"projectrolebindings", "mcpaccesspolicies"),
		rule("tenant.matrspace.com", "workspaces", "projects", "workspacequotas", "namespaceclaims"),
		rule("cluster.matrspace.com", "clusters", "enrollments", "clusterreports", "clustersets", "clustertemplates"),
		rule("extension.matrspace.com", "trustroots", "catalogs", "extensions", "extensionversions", "installations",
			"toolsets", "uiplugins", "apiroutes", "dashboards", "formhints", "columnsets"),
		rule("delivery.matrspace.com", "bundles", "bundledeployments"),
		rule("ops.matrspace.com", "approvalrequests", "supportbundles", "collectiontasks", "upgradeplans",
			"nodemaintenances", "etcdbackuppolicies", "etcdrestores", "hubepochs", "recoveries"),
	}
}

func identityStateCases() []validationCase {
	ns := iamv1alpha1.IdentityNamespace
	revocation := func(name string, typ iamv1alpha1.RevocationType, notBefore *metav1.Time) *iamv1alpha1.Revocation {
		return &iamv1alpha1.Revocation{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
			Spec:       iamv1alpha1.RevocationSpec{Type: typ, Subject: "jti-1", NotBefore: notBefore, ExpiresAt: future, Reason: iamv1alpha1.RevocationReasonLogout},
		}
	}
	// userRevocation 是用户 uid 在 notBefore 时刻的 User 撤销，名字由 UserRevocationName 算出。
	t1 := metav1.NewTime(time.Date(2029, 6, 1, 8, 0, 0, 0, time.UTC))
	t2 := metav1.NewTime(t1.Add(90 * time.Minute))
	userRevocation := func(uid string, notBefore metav1.Time) *iamv1alpha1.Revocation {
		return &iamv1alpha1.Revocation{
			ObjectMeta: metav1.ObjectMeta{Name: iamv1alpha1.UserRevocationName(uid, notBefore.Time), Namespace: ns},
			Spec: iamv1alpha1.RevocationSpec{
				Type: iamv1alpha1.RevocationUser, Subject: uid, NotBefore: &notBefore, ExpiresAt: future,
				Reason: iamv1alpha1.RevocationReasonAdminRevoke,
			},
		}
	}
	withName := func(r *iamv1alpha1.Revocation, name string) *iamv1alpha1.Revocation {
		r.Name = name
		return r
	}
	grant := func(name string) *iamv1alpha1.OAuthGrant {
		return &iamv1alpha1.OAuthGrant{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
			Spec: iamv1alpha1.OAuthGrantSpec{
				ClientID: "claude-code", Subject: "matr:user:alice", UserUID: "5b0c1d52-7f61-4c3e-a2b1-3f1f8e9c0d11",
				Generation: 2, RotatedAt: futureMicro, IdleExpiresAt: future, AbsoluteExpiresAt: future,
				Consent: iamv1alpha1.OAuthConsent{Scopes: []string{"mcp:read"}, Resources: []string{"https://hub.example.com/mcp"}, GrantedAt: future},
			},
		}
	}
	code := func(name string, used bool) *iamv1alpha1.OAuthAuthorizationCode {
		return &iamv1alpha1.OAuthAuthorizationCode{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
			Spec: iamv1alpha1.OAuthAuthorizationCodeSpec{
				ClientID: "claude-code", Subject: "matr:user:alice", RequestID: "f-1", ExpiresAt: future, Used: used, Request: `{"id":"f-1"}`,
			},
		}
	}
	pkce := func(challenge string) *iamv1alpha1.OAuthPKCEChallenge {
		return &iamv1alpha1.OAuthPKCEChallenge{
			ObjectMeta: metav1.ObjectMeta{Name: iamv1alpha1.OAuthPKCEChallengeName("claude-code", challenge), Namespace: ns},
			Spec:       iamv1alpha1.OAuthPKCEChallengeSpec{ClientID: "claude-code", ExpiresAt: future},
		}
	}
	return []validationCase{
		{name: "Revocation 合法", obj: revocation(iamv1alpha1.RevocationName(iamv1alpha1.RevocationToken, "jti-1"), iamv1alpha1.RevocationToken, nil)},
		{name: "User 撤销", obj: userRevocation("uid-alice", t1)},
		{name: "User 撤销没有 notBefore", obj: func() client.Object {
			r := userRevocation("uid-no-not-before", t1)
			r.Spec.NotBefore = nil
			return r
		}(), wantErr: "notBefore is required for type User"},
		// 名字不带时刻的话，同一用户的第二次撤销得到 AlreadyExists，notBefore 停在第一次（决定 K-104）。
		{name: "User 撤销的名字不带时刻", obj: withName(userRevocation("uid-bare", t1), iamv1alpha1.RevocationName(iamv1alpha1.RevocationUser, "uid-bare")), wantErr: "the name of a User revocation must be user-"},
		{name: "User 撤销的名字里哈希不是 40 位十六进制", obj: withName(userRevocation("uid-short", t1), fmt.Sprintf("user-abc-%d", t1.Unix())), wantErr: "the name of a User revocation must be user-"},
		{name: "User 撤销的名字与 notBefore 不符", obj: withName(userRevocation("uid-mismatch", t2), iamv1alpha1.UserRevocationName("uid-mismatch", t1.Time)), wantErr: "the name of a User revocation must be user-"},
		{name: "同一用户较晚的撤销另建一条", obj: userRevocation("uid-bob", t1), run: func(ctx context.Context, c client.Client, _ client.Object) error {
			// 同一时刻重复撤销：同名，AlreadyExists，写入方视为成功。
			if err := c.Create(ctx, userRevocation("uid-bob", t1)); !apierrors.IsAlreadyExists(err) {
				return fmt.Errorf("同一时刻重复撤销：期望 AlreadyExists，得到 %w", err)
			}
			// 较晚的撤销是新对象：两条都在，uid-bob 名下最晚的 notBefore 是 t2（读者取最大值，计划 P1.7）。
			later := userRevocation("uid-bob", t2)
			if err := c.Create(ctx, later); err != nil {
				return err
			}
			var list iamv1alpha1.RevocationList
			if err := c.List(ctx, &list, client.InNamespace(ns)); err != nil {
				return err
			}
			var latest time.Time
			for _, r := range list.Items {
				if r.Spec.Type == iamv1alpha1.RevocationUser && r.Spec.Subject == "uid-bob" && r.Spec.NotBefore.After(latest) {
					latest = r.Spec.NotBefore.Time
				}
			}
			if !latest.Equal(t2.Time) {
				return fmt.Errorf("uid-bob 的最晚 notBefore 是 %v，期望 %v", latest, t2.Time)
			}
			return nil
		}},
		{name: "非 User 撤销不能带 notBefore", obj: revocation("token-with-not-before", iamv1alpha1.RevocationToken, &future), wantErr: "notBefore is only allowed for type User"},
		{name: "Revocation 的 spec 不可改", obj: revocation("immutable", iamv1alpha1.RevocationSession, nil), mutate: func(o client.Object) {
			o.(*iamv1alpha1.Revocation).Spec.ExpiresAt = metav1.NewTime(future.Add(time.Hour))
		}, wantErr: "spec is immutable"},
		{name: "Revocation 的 spec 不能整个删掉", obj: revocation("drop-spec", iamv1alpha1.RevocationSession, nil), patch: dropSpec(), wantErr: "spec: Required value"},
		{name: "心跳只改注解", obj: revocation(iamv1alpha1.RevocationHeartbeatName, iamv1alpha1.RevocationToken, nil), mutate: func(o client.Object) {
			o.SetAnnotations(map[string]string{"matrspace.com/beat": "1"})
		}},
		{name: "Revocation 类型不在枚举内", obj: revocation("bad-type", "Client", nil), wantErr: "Unsupported value"},
		{name: "OAuthGrant 轮换", obj: grant("f-rotate"), mutate: func(o client.Object) {
			g := o.(*iamv1alpha1.OAuthGrant)
			g.Spec.Generation++
			g.Spec.RotatedAt = metav1.NewMicroTime(futureMicro.Add(time.Minute))
			g.Spec.IdleExpiresAt = metav1.NewTime(future.Add(time.Hour))
		}},
		{name: "OAuthGrant 的绝对到期时间不能顺延", obj: grant("f-extend"), mutate: func(o client.Object) {
			g := o.(*iamv1alpha1.OAuthGrant)
			g.Spec.Generation++
			g.Spec.AbsoluteExpiresAt = metav1.NewTime(future.Add(24 * time.Hour))
		}, wantErr: "absoluteExpiresAt is immutable"},
		{name: "OAuthGrant 的绝对到期时间不能提前", obj: grant("f-shorten"), mutate: func(o client.Object) {
			o.(*iamv1alpha1.OAuthGrant).Spec.AbsoluteExpiresAt = metav1.NewTime(future.Add(-time.Hour))
		}, wantErr: "absoluteExpiresAt is immutable"},
		{name: "OAuthGrant 的代数不能回退", obj: grant("f-rollback"), mutate: func(o client.Object) {
			o.(*iamv1alpha1.OAuthGrant).Spec.Generation = 1
		}, wantErr: "generation must not decrease"},
		{name: "OAuthGrant 不能换客户端", obj: grant("f-client"), mutate: func(o client.Object) {
			o.(*iamv1alpha1.OAuthGrant).Spec.ClientID = "codex-cli"
		}, wantErr: "clientID, subject and userUID are immutable"},
		{name: "OAuthGrant 的 spec 不能整个删掉", obj: grant("f-drop-spec"), patch: dropSpec(), wantErr: "spec: Required value"},
		{name: "OAuthGrant 的代数从 1 开始", obj: func() client.Object { g := grant("f-zero"); g.Spec.Generation = 0; return g }(), wantErr: "spec.generation"},
		{name: "授权码兑换", obj: code("c-redeem", false), mutate: func(o client.Object) {
			c := o.(*iamv1alpha1.OAuthAuthorizationCode)
			c.Spec.Used, c.Spec.UsedAt = true, &future
		}},
		{name: "已用的授权码不能改回未用", obj: code("c-unuse", true), mutate: func(o client.Object) {
			o.(*iamv1alpha1.OAuthAuthorizationCode).Spec.Used = false
		}, wantErr: "cannot be marked unused"},
		{name: "授权码的请求不可改", obj: code("c-request", false), mutate: func(o client.Object) {
			o.(*iamv1alpha1.OAuthAuthorizationCode).Spec.Request = `{"id":"f-2"}`
		}, wantErr: "only used and usedAt may change"},
		{name: "授权码的兑换时间写入后不可改", obj: func() client.Object { c := code("c-usedat", true); c.Spec.UsedAt = &future; return c }(), mutate: func(o client.Object) {
			o.(*iamv1alpha1.OAuthAuthorizationCode).Spec.UsedAt = nil
		}, wantErr: "usedAt is immutable once set"},
		{name: "授权码的 spec 不能整个删掉", obj: code("c-drop-spec", true), patch: dropSpec(), wantErr: "spec: Required value"},
		{name: "授权码的请求超过 16 KiB", obj: func() client.Object { c := code("c-big", false); c.Spec.Request = strings.Repeat("x", 16385); return c }(), wantErr: "spec.request"},
		{name: "PKCE 重用记录不可改", obj: pkce("challenge-1"), mutate: func(o client.Object) {
			o.(*iamv1alpha1.OAuthPKCEChallenge).Spec.ClientID = "codex-cli"
		}, wantErr: "spec is immutable"},
		{name: "PKCE 重用记录的 spec 不能整个删掉", obj: pkce("challenge-2"), patch: dropSpec(), wantErr: "spec: Required value"},
	}
}

func workspaceCases() []validationCase {
	ws := func(name string, clusters ...string) *tenantv1alpha1.Workspace {
		return &tenantv1alpha1.Workspace{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: tenantv1alpha1.WorkspaceSpec{Clusters: clusters}}
	}
	return []validationCase{
		{name: "授权集群", obj: ws("shop", "host", "member-1")},
		{name: "名字带点", obj: ws("a.b"), wantErr: "workspace name must be a DNS label"},
		{name: "名字超过 40 个字符", obj: ws(strings.Repeat("w", 41)), wantErr: "workspace name must be at most 40 characters"},
		{name: "集群重复", obj: ws("dup-clusters", "host", "host"), wantErr: "Duplicate value"},
		{name: "集群名不是 DNS 标签", obj: ws("bad-cluster", "Member_1"), wantErr: "spec.clusters[0]"},
		{name: "集群名超过 50 个字符", obj: ws("long-cluster", strings.Repeat("c", 51)), wantErr: "spec.clusters[0]"},
	}
}

func projectCases() []validationCase {
	project := func(name string, envs ...tenantv1alpha1.ProjectEnvironment) *tenantv1alpha1.Project {
		return &tenantv1alpha1.Project{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testWorkspaceNS},
			Spec:       tenantv1alpha1.ProjectSpec{Environments: envs},
		}
	}
	dev := tenantv1alpha1.ProjectEnvironment{Name: "dev", Cluster: "host"}
	prod := tenantv1alpha1.ProjectEnvironment{Name: "prod", Cluster: "member-1", Namespace: "shop-prod"}
	setEnvs := func(envs ...tenantv1alpha1.ProjectEnvironment) func(client.Object) {
		return func(o client.Object) { o.(*tenantv1alpha1.Project).Spec.Environments = envs }
	}
	moved := func(e tenantv1alpha1.ProjectEnvironment, cluster, ns string) tenantv1alpha1.ProjectEnvironment {
		e.Cluster, e.Namespace = cluster, ns
		return e
	}
	return []validationCase{
		{name: "删除策略默认 Retain", obj: project("storefront", dev, prod), check: func(t *testing.T, got client.Object) {
			if p := got.(*tenantv1alpha1.Project).Spec.EnvironmentDeletionPolicy; p != tenantv1alpha1.EnvironmentDeletionRetain {
				t.Fatalf("environmentDeletionPolicy 默认值为 %q，期望 Retain", p)
			}
		}},
		{name: "删除策略不在枚举内", obj: func() client.Object {
			p := project("bad-policy", dev)
			p.Spec.EnvironmentDeletionPolicy = "Orphan"
			return p
		}(), wantErr: "Unsupported value"},
		{name: "名字带点", obj: project("a.b"), wantErr: "project name must be a DNS label"},
		{name: "环境换集群", obj: project("move-cluster", dev, prod), mutate: setEnvs(dev, moved(prod, "member-2", "shop-prod")), wantErr: "cluster and namespace of an environment are immutable"},
		{name: "环境换命名空间", obj: project("move-ns", dev, prod), mutate: setEnvs(dev, moved(prod, "member-1", "shop-prod-2")), wantErr: "cluster and namespace of an environment are immutable"},
		{name: "默认命名空间改成显式的", obj: project("explicit-ns", dev), mutate: setEnvs(moved(dev, "host", "shop-explicit-dev")), wantErr: "cluster and namespace of an environment are immutable"},
		{name: "显式命名空间改回默认", obj: project("default-ns", prod), mutate: setEnvs(moved(prod, "member-1", "")), wantErr: "cluster and namespace of an environment are immutable"},
		{name: "移除环境", obj: project("remove-env", dev, prod), mutate: setEnvs(dev)},
		// listType=map 按环境名对应新旧元素，顺序变了不算改动。
		{name: "调换环境顺序", obj: project("reorder-env", dev, prod), mutate: setEnvs(prod, dev)},
		{name: "加环境、改别的字段", obj: project("add-env", dev), mutate: func(o client.Object) {
			p := o.(*tenantv1alpha1.Project)
			p.Spec.Environments = append(p.Spec.Environments, prod)
			p.Spec.DisplayName = "店面"
			p.Spec.EnvironmentDeletionPolicy = tenantv1alpha1.EnvironmentDeletionDelete
		}},
	}
}

func namespaceClaimCases() []validationCase {
	const clusterID = "6f1c2a8e-3b4d-4e5f-8a9b-0c1d2e3f4a5b"
	claim := func(name, ns string) *tenantv1alpha1.NamespaceClaim {
		return &tenantv1alpha1.NamespaceClaim{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec: tenantv1alpha1.NamespaceClaimSpec{
				Cluster:   tenantv1alpha1.ClaimCluster{Name: "member-1", ClusterID: clusterID, UID: "8d7f2c1a-1111-4222-8333-944455556666"},
				Namespace: ns,
				Project:   tenantv1alpha1.ClaimProject{Workspace: "shop", Name: "storefront", UID: "0d6c5f5e-1d0b-4f39-9f58-1d1e0c3b8a11"},
			},
		}
	}
	return []validationCase{
		{name: "合法", obj: claim(tenantv1alpha1.NamespaceClaimName(clusterID, "shop-prod"), "shop-prod")},
		{name: "对象名与 spec 不符", obj: claim(clusterID+".other", "shop-dev"), wantErr: "name must be <spec.cluster.clusterID>.<spec.namespace>"},
		{name: "spec 不可改", obj: claim(tenantv1alpha1.NamespaceClaimName(clusterID, "shop-test"), "shop-test"), mutate: func(o client.Object) {
			o.(*tenantv1alpha1.NamespaceClaim).Spec.Project.Name = "other"
		}, wantErr: "spec is immutable"},
		{name: "spec 不能整个删掉", obj: claim(tenantv1alpha1.NamespaceClaimName(clusterID, "shop-stage"), "shop-stage"), patch: dropSpec(), wantErr: "spec: Required value"},
		// 对象名仍是合法的 DNS 子域名，只有命名空间这一段不是 DNS 标签。
		{name: "命名空间不是 DNS 标签", obj: claim(clusterID+".shop.prod", "shop.prod"), wantErr: "spec.namespace"},
	}
}

// sampleCases 确认 config/samples 里 iam 与 tenant 两组的样例能被 CRD 接受，样例不随字段变化而失效。
func sampleCases(t *testing.T) []validationCase {
	var cases []validationCase
	for _, name := range []string{
		"iam_v1alpha1_user.yaml", "iam_v1alpha1_globalrole.yaml",
		"tenant_v1alpha1_workspace.yaml", "tenant_v1alpha1_project.yaml",
	} {
		data, err := os.ReadFile(filepath.Join(envtestutil.RootDir(t), "config", "samples", name))
		if err != nil {
			t.Fatal(err)
		}
		obj := &unstructured.Unstructured{}
		if err := utilyaml.Unmarshal(data, &obj.Object); err != nil {
			t.Fatalf("%s：%v", name, err)
		}
		cases = append(cases, validationCase{name: name, obj: obj})
	}
	return cases
}

// builtinCases 确认内置角色目录（internal/rbac/builtin 的 catalog.yaml，计划 P0.6）的每个对象都被 iam 组的
// CRD（计划 P0.5b）接受，读回的 spec 与目录一致：目录按自己的结构体解码，不依赖 API 的 Go 类型，字段名或
// 上限与 CRD 不一致时，这里会被拒绝，或字段在读回时被裁掉。前面的用例可能建过同名的角色（如 WorkspaceRole
// member），所以每个用例先删掉同名对象。
func builtinCases(t *testing.T) []validationCase {
	catalog, err := builtin.Load()
	if err != nil {
		t.Fatalf("读取内置角色目录失败：%v", err)
	}
	objs, err := catalog.Objects()
	if err != nil {
		t.Fatalf("内置角色目录转成对象失败：%v", err)
	}
	var cases []validationCase
	for _, obj := range objs {
		want := obj.Object["spec"]
		cases = append(cases, validationCase{
			name: obj.GetKind() + "/" + obj.GetName(),
			before: func(ctx context.Context, c client.Client) error {
				old := &unstructured.Unstructured{}
				old.SetGroupVersionKind(obj.GroupVersionKind())
				old.SetName(obj.GetName())
				return client.IgnoreNotFound(c.Delete(ctx, old))
			},
			obj: obj,
			check: func(t *testing.T, got client.Object) {
				u, ok := got.(*unstructured.Unstructured)
				if !ok {
					t.Fatalf("读回的是 %T，不是 unstructured", got)
				}
				if !equality.Semantic.DeepEqual(u.Object["spec"], want) {
					t.Errorf("读回的 spec 与目录不一致（字段被裁掉或被改写）：\n读回 %v\n目录 %v", u.Object["spec"], want)
				}
			},
		})
	}
	if len(cases) == 0 {
		t.Fatal("内置角色目录是空的")
	}
	return cases
}

// names 返回 prefix-0 … prefix-(n-1)。
func names(prefix string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s-%d", prefix, i)
	}
	return out
}

// dropSpec 把整个 spec 删掉。不可变规则写在 spec 或它的字段上，spec 本身必须是必填的，否则“先删后写”就能
// 绕过不可变规则（RFC 0002 附录 A 第 19 条，P0.5a 的 C3 同理）。
func dropSpec() client.Patch {
	return client.RawPatch(types.MergePatchType, []byte(`{"spec":null}`))
}

// subjects 返回 n 个不同的用户主体。
func subjects(n int) []iamv1alpha1.Subject {
	out := make([]iamv1alpha1.Subject, n)
	for i, name := range names("u", n) {
		out[i] = iamv1alpha1.Subject{Kind: iamv1alpha1.SubjectUser, Name: name}
	}
	return out
}
