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
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/envtestutil"
	"matrspace.com/matrspace/internal/rbac/ceiling"
	"matrspace.com/matrspace/internal/rbac/names"
)

// apiserver 是一个 envtest 的 kube-apiserver 与管理员客户端。
type apiserver struct {
	t     *testing.T
	env   *envtest.Environment
	admin kubernetes.Interface
}

func startAPIServer(t *testing.T) *apiserver {
	t.Helper()
	if testing.Short() {
		t.Skip("-short：跳过 envtest")
	}
	env := &envtest.Environment{BinaryAssetsDirectory: envtestutil.Assets(t)}
	cfg, err := env.Start()
	if err != nil {
		t.Fatalf("启动 envtest 失败：%v", err)
	}
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Logf("停止 envtest 失败：%v", err)
		}
	})
	return &apiserver{t: t, env: env, admin: kubernetes.NewForConfigOrDie(cfg)}
}

// identity 建一个只持有 rules 的用户（经同名 ClusterRole 与 ClusterRoleBinding），返回它的客户端。
func (a *apiserver) identity(name string, rules []rbacv1.PolicyRule) kubernetes.Interface {
	a.t.Helper()
	ctx := a.t.Context()
	role := "test:" + name
	if _, err := a.admin.RbacV1().ClusterRoles().Create(ctx, &rbacv1.ClusterRole{
		ObjectMeta: metav1.ObjectMeta{Name: role}, Rules: rules}, metav1.CreateOptions{}); err != nil {
		a.t.Fatal(err)
	}
	if _, err := a.admin.RbacV1().ClusterRoleBindings().Create(ctx, &rbacv1.ClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: role},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: role},
		Subjects:   []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: name}},
	}, metav1.CreateOptions{}); err != nil {
		a.t.Fatal(err)
	}
	user, err := a.env.AddUser(envtest.User{Name: name}, nil)
	if err != nil {
		a.t.Fatal(err)
	}
	cfg := rest.CopyConfig(user.Config())
	cfg.QPS, cfg.Burst = 200, 400
	return kubernetes.NewForConfigOrDie(cfg)
}

func (a *apiserver) namespaces(nss ...string) {
	a.t.Helper()
	for _, ns := range nss {
		_, err := a.admin.CoreV1().Namespaces().Create(a.t.Context(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}, metav1.CreateOptions{})
		if err != nil && !apierrors.IsAlreadyExists(err) {
			a.t.Fatal(err)
		}
	}
}

// retryForbidden 重试 create，直到它不再因授权器还没看到新绑定而被拒（RBAC 授权器经 informer 读绑定）。
func retryForbidden(t *testing.T, what string, create func(ctx context.Context) error) {
	t.Helper()
	var last error
	err := wait.PollUntilContextTimeout(t.Context(), 100*time.Millisecond, 30*time.Second, true, func(ctx context.Context) (bool, error) {
		last = create(ctx)
		if apierrors.IsForbidden(last) {
			return false, nil
		}
		return true, last
	})
	if err != nil {
		t.Fatalf("%s: %v (last error: %v)", what, err, last)
	}
}

// apply 以客户端 c 的身份逐个创建对象：先 ClusterRole 与 Role，再 Namespace，再各种绑定（RFC 0002 §6.5 的顺序）。
// 每个对象都要过 kube-apiserver 的 RBAC 防提权检查。
func apply(t *testing.T, c kubernetes.Interface, crs []*rbacv1.ClusterRole, roles []*rbacv1.Role, nss []*corev1.Namespace,
	crbs []*rbacv1.ClusterRoleBinding, rbs []*rbacv1.RoleBinding) {
	t.Helper()
	for _, o := range crs {
		retryForbidden(t, "ClusterRole "+o.Name, func(ctx context.Context) error {
			_, err := c.RbacV1().ClusterRoles().Create(ctx, o.DeepCopy(), metav1.CreateOptions{})
			return err
		})
	}
	for _, o := range roles {
		retryForbidden(t, "Role "+o.Namespace+"/"+o.Name, func(ctx context.Context) error {
			_, err := c.RbacV1().Roles(o.Namespace).Create(ctx, o.DeepCopy(), metav1.CreateOptions{})
			return err
		})
	}
	for _, o := range nss {
		retryForbidden(t, "Namespace "+o.Name, func(ctx context.Context) error {
			_, err := c.CoreV1().Namespaces().Create(ctx, o.DeepCopy(), metav1.CreateOptions{})
			return err
		})
	}
	for _, o := range crbs {
		retryForbidden(t, "ClusterRoleBinding "+o.Name, func(ctx context.Context) error {
			_, err := c.RbacV1().ClusterRoleBindings().Create(ctx, o.DeepCopy(), metav1.CreateOptions{})
			return err
		})
	}
	for _, o := range rbs {
		retryForbidden(t, "RoleBinding "+o.Namespace+"/"+o.Name, func(ctx context.Context) error {
			_, err := c.RbacV1().RoleBindings(o.Namespace).Create(ctx, o.DeepCopy(), metav1.CreateOptions{})
			return err
		})
	}
}

// access 是一条访问检查：以 groups 的身份做 verb 是否被允许。
type access struct {
	name   string
	user   string
	groups []string
	attrs  authorizationv1.ResourceAttributes
	allow  bool
}

func res(verb, group, resource, ns, name string) authorizationv1.ResourceAttributes {
	return authorizationv1.ResourceAttributes{Verb: verb, Group: group, Resource: resource, Namespace: ns, Name: name}
}

func withSub(a authorizationv1.ResourceAttributes, sub string) authorizationv1.ResourceAttributes {
	a.Subresource = sub
	return a
}

// check 用 SubjectAccessReview 核对裁决。应当允许的检查轮询到允许为止（授权器有缓存延迟），全部通过之后再查
// 应当拒绝的，免得延迟让拒绝检查空洞地通过。
func (a *apiserver) check(cases []access) {
	a.t.Helper()
	review := func(ctx context.Context, c access) (bool, error) {
		user := c.user
		if user == "" {
			user = "matr:proxy"
		}
		attrs := c.attrs
		sar, err := a.admin.AuthorizationV1().SubjectAccessReviews().Create(ctx, &authorizationv1.SubjectAccessReview{
			Spec: authorizationv1.SubjectAccessReviewSpec{User: user, Groups: c.groups, ResourceAttributes: &attrs},
		}, metav1.CreateOptions{})
		if err != nil {
			return false, err
		}
		return sar.Status.Allowed, nil
	}
	for _, c := range cases {
		if !c.allow {
			continue
		}
		err := wait.PollUntilContextTimeout(a.t.Context(), 100*time.Millisecond, 15*time.Second, true, func(ctx context.Context) (bool, error) {
			return review(ctx, c)
		})
		if err != nil {
			a.t.Errorf("%s: expected allowed, got denied (%v)", c.name, err)
		}
	}
	for _, c := range cases {
		if c.allow {
			continue
		}
		ok, err := review(a.t.Context(), c)
		if err != nil {
			a.t.Fatal(err)
		}
		if ok {
			a.t.Errorf("%s: expected denied, got allowed", c.name)
		}
	}
}

func groupsOf(gs ...string) []string { return append([]string{names.Authenticated}, gs...) }

// TestHubProductsInAPIServer 在真实的 kube-apiserver 上核对 hub 产物（tenancy 规格 §19.2）：
//
//   - 只持有 HubGrantableRules 与 RBAC 对象读写权限的身份（扮演 matr-rbac-compiler）按 RBAC 防提权规则建得出
//     全部 hub 产物，不需要 escalate；没有平台组权限的身份建不出（防提权检查确实生效）；
//   - 编出的权限按设计生效：作用域对象只覆盖本对象（C8），项目之间互不可见（RFC 0001 §10.1），集群级授权
//     只在本集群命名空间，impersonator 只能模拟组清单里的组。
func TestHubProductsInAPIServer(t *testing.T) {
	a := startAPIServer(t)
	c := compileFixture(t, standardFixture(t).s)
	h := mustHub(t, c)

	var nss []string
	for _, rb := range h.RoleBindings {
		nss = append(nss, rb.Namespace)
	}
	slices.Sort(nss)
	a.namespaces(slices.Compact(nss)...)

	rbacWrite := rbacv1.PolicyRule{APIGroups: ss(rbacv1.GroupName), Resources: ss("clusterroles", "clusterrolebindings", "roles", "rolebindings"),
		Verbs: ss("get", "list", "watch", "create", "update", "patch", "delete")}
	weak := a.identity("weak-compiler", []rbacv1.PolicyRule{rbacWrite})
	compiler := a.identity("rbac-compiler", append(HubGrantableRules(), rbacWrite))

	// 没有平台组权限的身份建不出授予平台权限的角色。
	retryForbidden(t, "weak identity can write RBAC objects at all", func(ctx context.Context) error {
		_, err := weak.RbacV1().ClusterRoles().Create(ctx, &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "probe"}}, metav1.CreateOptions{})
		return err
	})
	_, escalation := weak.RbacV1().ClusterRoles().Create(t.Context(), h.ClusterRoles[0].DeepCopy(), metav1.CreateOptions{})
	if !apierrors.IsForbidden(escalation) {
		t.Fatalf("an identity without platform-group rights created %s: err = %v", h.ClusterRoles[0].Name, escalation)
	}

	apply(t, compiler, slices.Concat(h.ClusterRoles, h.ShardRoles), h.Roles, nil,
		slices.Concat(h.ClusterRoleBindings, h.ShardBindings), h.RoleBindings)

	webNS := names.ProjectHubNamespace(string(projectUID("shop", "web")))
	apiNS := names.ProjectHubNamespace(string(projectUID("shop", "api")))
	const (
		iam     = "iam.matrspace.com"
		tenant  = "tenant.matrspace.com"
		cluster = "cluster.matrspace.com"
	)
	wsAdmin := groupsOf("matr:workspace:shop:admin")
	dev := groupsOf("matr:project:shop:web:developer")
	clusterAdmin := groupsOf("matr:cluster:prod:admin")
	viewer := groupsOf("matr:global:platform-viewer")
	a.check([]access{
		// 企业空间管理员：本企业空间对象、项目与成员；看不到别的企业空间，不能列出全部企业空间（C8）。
		{name: "ws admin gets own workspace", groups: wsAdmin, attrs: res("get", tenant, "workspaces", "", "shop"), allow: true},
		{name: "ws admin gets another workspace", groups: wsAdmin, attrs: res("get", tenant, "workspaces", "", "lab")},
		{name: "ws admin lists workspaces", groups: wsAdmin, attrs: res("list", tenant, "workspaces", "", "")},
		{name: "ws admin updates own workspace", groups: wsAdmin, attrs: res("update", tenant, "workspaces", "", "shop")},
		{name: "ws admin creates projects", groups: wsAdmin, attrs: res("create", tenant, "projects", "matr-ws-shop", ""), allow: true},
		{name: "ws admin creates projects elsewhere", groups: wsAdmin, attrs: res("create", tenant, "projects", "matr-ws-lab", "")},
		{name: "ws admin binds members", groups: wsAdmin, attrs: res("create", iam, "workspacerolebindings", "matr-ws-shop", ""), allow: true},
		{name: "ws admin may bind workspace roles", groups: wsAdmin, attrs: res("bind", iam, "workspaceroles", "matr-ws-shop", "admin"), allow: true},
		{name: "ws admin manages project members", groups: wsAdmin, attrs: res("create", iam, "projectrolebindings", webNS, ""), allow: true},
		{name: "ws admin in a project namespace of another workspace", groups: wsAdmin,
			attrs: res("create", iam, "projectrolebindings", names.ProjectHubNamespace(string(projectUID("lab", "demo"))), "")},
		// 项目成员：只看到本项目的 Project 对象与本项目的成员（RFC 0001 §10.1）。
		{name: "developer gets own project", groups: dev, attrs: res("get", tenant, "projects", "matr-ws-shop", "web"), allow: true},
		{name: "developer gets a sibling project", groups: dev, attrs: res("get", tenant, "projects", "matr-ws-shop", "api")},
		{name: "developer lists projects", groups: dev, attrs: res("list", tenant, "projects", "matr-ws-shop", "")},
		{name: "developer updates own project", groups: dev, attrs: res("update", tenant, "projects", "matr-ws-shop", "web")},
		{name: "developer lists own project members", groups: dev, attrs: res("list", iam, "projectrolebindings", webNS, ""), allow: true},
		{name: "developer lists sibling project members", groups: dev, attrs: res("list", iam, "projectrolebindings", apiNS, "")},
		{name: "project admin updates own project", groups: groupsOf("matr:project:lab:demo:admin"),
			attrs: res("update", tenant, "projects", "matr-ws-lab", "demo"), allow: true},
		// 集群管理员：本集群的 Cluster 与成员。
		{name: "cluster admin gets own cluster", groups: clusterAdmin, attrs: res("get", cluster, "clusters", "", "prod"), allow: true},
		{name: "cluster admin gets another cluster", groups: clusterAdmin, attrs: res("get", cluster, "clusters", "", clusterv1alpha1.HubClusterName)},
		{name: "cluster admin binds members", groups: clusterAdmin, attrs: res("create", iam, "memberclusterrolebindings", "matr-cluster-prod", ""), allow: true},
		{name: "cluster admin binds members elsewhere", groups: clusterAdmin, attrs: res("create", iam, "memberclusterrolebindings", "matr-cluster-host", "")},
		{name: "cluster admin reads reports", groups: clusterAdmin, attrs: res("get", cluster, "clusterreports", "matr-cluster-prod", "report"), allow: true},
		// 平台只读与平台管理员。
		{name: "platform viewer lists workspaces", groups: viewer, attrs: res("list", tenant, "workspaces", "", ""), allow: true},
		{name: "platform viewer deletes a workspace", groups: viewer, attrs: res("delete", tenant, "workspaces", "", "shop")},
		{name: "platform admin deletes a workspace", groups: groupsOf("matr:global:platform-admin"), attrs: res("delete", tenant, "workspaces", "", "shop"), allow: true},
		{name: "authenticated alone", groups: groupsOf(), attrs: res("get", tenant, "workspaces", "", "shop")},
		// hub 角色 impersonator 只能模拟组清单里的组。
		{name: "console impersonator, listed group", user: "system:serviceaccount:matr-platform:matr-hub-impersonator-console",
			groups: ss("system:serviceaccounts"), attrs: res(verbImpersonateUserInfo, "authentication.k8s.io", "groups", "", "matr:workspace:shop:admin"), allow: true},
		{name: "console impersonator, unlisted group", user: "system:serviceaccount:matr-platform:matr-hub-impersonator-console",
			groups: ss("system:serviceaccounts"), attrs: res(verbImpersonateUserInfo, "authentication.k8s.io", "groups", "", "matr:workspace:nowhere:admin")},
		{name: "mcp impersonator has no shards by default", user: "system:serviceaccount:matr-platform:matr-hub-impersonator-mcp",
			groups: ss("system:serviceaccounts"), attrs: res(verbImpersonateUserInfo, "authentication.k8s.io", "groups", "", names.Authenticated)},
	})
}

// TestMemberProductsInAPIServer 在真实的 kube-apiserver 上核对成员产物（tenancy 规格 §19.2；RFC 0002 §7.1）：
//
//   - 只持有租户上限内置部分的身份（扮演 matr-applier-tenant）建得出 tenant.roles、tenant.cluster 与企业空间
//     分片，能显式删除带删除标记的命名空间（K28）；system.admin 由 cluster-admin 身份（matr-applier-system）应用；
//   - 完整档上平台管理员与集群管理员有 cluster-admin；Hub 类型上没有，平台管理员只在环境命名空间里经
//     globalRoleSubjects 有写权限（RFC 0002 §13.3）；项目之间互不可写，任何租户角色都读不到别处的 Secret。
func TestMemberProductsInAPIServer(t *testing.T) {
	c := compileFixture(t, standardFixture(t).s)
	for _, tc := range []struct {
		cluster string
		checks  func(p *ClusterProducts) []access
	}{
		{"prod", func(*ClusterProducts) []access {
			dev := groupsOf("matr:project:shop:web:developer")
			return []access{
				{name: "developer deploys in own env", groups: dev, attrs: res("create", "apps", "deployments", "shop-web-prod", ""), allow: true},
				{name: "developer execs in own env", groups: dev, attrs: withSub(res("create", "", "pods", "shop-web-prod", "x"), "exec"), allow: true},
				{name: "developer reads own secrets", groups: dev, attrs: res("get", "", "secrets", "shop-web-prod", "s"), allow: true},
				{name: "developer deploys in a sibling project", groups: dev, attrs: res("create", "apps", "deployments", "api-prod", "")},
				{name: "developer reads kube-system secrets", groups: dev, attrs: res("get", "", "secrets", "kube-system", "s")},
				{name: "developer creates roles", groups: dev, attrs: res("create", rbacv1.GroupName, "roles", "shop-web-prod", "")},
				{name: "project viewer lists pods", groups: groupsOf("matr:project:shop:api:viewer"), attrs: res("list", "", "pods", "api-prod", ""), allow: true},
				{name: "project viewer reads secrets", groups: groupsOf("matr:project:shop:api:viewer"), attrs: res("get", "", "secrets", "api-prod", "s")},
				{name: "workspace admin manages roles", groups: groupsOf("matr:workspace:shop:admin"), attrs: res("create", rbacv1.GroupName, "roles", "api-prod", ""), allow: true},
				{name: "platform viewer lists pods everywhere", groups: groupsOf("matr:global:platform-viewer"), attrs: res("list", "", "pods", "", ""), allow: true},
				{name: "platform viewer reads secrets", groups: groupsOf("matr:global:platform-viewer"), attrs: res("get", "", "secrets", "api-prod", "s")},
				{name: "platform viewer deletes nodes", groups: groupsOf("matr:global:platform-viewer"), attrs: res("delete", "", "nodes", "", "n")},
				{name: "platform admin is cluster-admin on Full", groups: groupsOf("matr:global:platform-admin"), attrs: res("delete", "", "nodes", "", "n"), allow: true},
				{name: "cluster admin is cluster-admin on Full", groups: groupsOf("matr:cluster:prod:admin"), attrs: res("get", "", "secrets", "kube-system", "s"), allow: true},
				{name: "authenticated alone", groups: groupsOf(), attrs: res("list", "", "pods", "shop-web-prod", "")},
			}
		}},
		{clusterv1alpha1.HubClusterName, func(*ClusterProducts) []access {
			admin := groupsOf("matr:global:platform-admin")
			return []access{
				{name: "platform admin reads non-sensitive resources", groups: admin, attrs: res("list", "", "pods", "", ""), allow: true},
				{name: "platform admin writes in env namespaces", groups: admin, attrs: res("create", "apps", "deployments", "lab-demo-dev", ""), allow: true},
				{name: "platform admin is not cluster-admin on the hub", groups: admin, attrs: res("delete", "", "nodes", "", "n")},
				{name: "platform admin writes in kube-system", groups: admin, attrs: res("create", "apps", "deployments", "kube-system", "")},
				{name: "platform admin reads hub secrets", groups: admin, attrs: res("get", "", "secrets", "matr-platform", "s")},
				{name: "cluster viewer lists nodes", groups: groupsOf("matr:cluster:host:viewer"), attrs: res("list", "", "nodes", "", ""), allow: true},
				{name: "cluster viewer reads secrets", groups: groupsOf("matr:cluster:host:viewer"), attrs: res("get", "", "secrets", "shop-web-dev", "s")},
				{name: "workspace viewer reads env pods", groups: groupsOf("matr:workspace:lab:viewer"), attrs: res("get", "", "pods", "lab-demo-dev", "p"), allow: true},
				{name: "workspace viewer writes", groups: groupsOf("matr:workspace:lab:viewer"), attrs: res("create", "", "pods", "lab-demo-dev", "")},
				{name: "member impersonator in env namespace", user: "system:serviceaccount:matr-system:matr-impersonator-console",
					groups: ss("system:serviceaccounts"), attrs: res("impersonate-on:user-info:create", "", "pods", "lab-demo-dev", ""), allow: true},
				{name: "member impersonator elsewhere", user: "system:serviceaccount:matr-system:matr-impersonator-console",
					groups: ss("system:serviceaccounts"), attrs: res("impersonate-on:user-info:create", "", "pods", "kube-system", "")},
			}
		}},
	} {
		t.Run(tc.cluster, func(t *testing.T) {
			a := startAPIServer(t)
			p := mustCluster(t, c, tc.cluster)
			tenantApplier := a.identity("applier-tenant", ceiling.TenantCeilingRules())

			var nss []*corev1.Namespace
			var rbs []*rbacv1.RoleBinding
			var deleting []string
			for _, w := range p.Workspaces {
				nss = append(nss, w.Namespaces...)
				rbs = append(rbs, w.RoleBindings...)
				for _, n := range w.Namespaces {
					if n.Annotations[names.AnnotationNamespaceDeletion] == names.NamespaceDeletionRequested {
						deleting = append(deleting, n.Name)
					}
				}
			}
			apply(t, tenantApplier, p.Roles, nil, nss, p.ClusterBindings, rbs)
			// system.admin 由完整档的 matr-applier-system（cluster-admin）应用。
			apply(t, a.admin, p.AdminRoles, nil, nil, p.AdminBindings, nil)
			if len(p.HubEnvironmentBindings) > 0 {
				// Hub 类型上 matr:impersonator:console:environment 随 hub chart 安装；这里放一份同名的上限代替
				// （八个请求动词的 impersonate-on 形式），绑定由 matr-applier-system:hub 应用。
				env := names.ImpersonatorRole(names.SideMember, names.ChannelConsole, names.ImpersonatorEnvironment)
				apply(t, a.admin, []*rbacv1.ClusterRole{newClusterRole(env, []rbacv1.PolicyRule{{
					APIGroups: ss("*"), Resources: ss("*"), Verbs: ceiling.ImpersonateOn("get", "list", "watch", "create", "update", "patch", "delete", "deletecollection"),
				}}, nil)}, nil, nil, nil, p.HubEnvironmentBindings)
			}
			a.check(tc.checks(p))

			// K28：租户应用身份能删除带删除标记的命名空间。
			for _, ns := range deleting {
				if err := tenantApplier.CoreV1().Namespaces().Delete(t.Context(), ns, metav1.DeleteOptions{}); err != nil {
					t.Errorf("tenant applier cannot delete %s: %v", ns, err)
				}
			}
		})
	}
}

// TestSmuggledTemplateThroughCRD 复现复核发现的写法：项里带 \x00 的 RoleTemplate 能过 iam 组 CRD 的校验（CEL 只比
// 整串，items 没有限制字符），从 apiserver 读回的对象原样带着这些字节。编译器对读回的对象报 Invalid，指向的
// 角色报 InvalidRules，编出的成员规则里没有 escalate、bind、impersonate 与通配。CRD 的字符限制是 P0.5b 的跟进项；
// 这个测试在那之前证明编译器一侧的纵深防御，CRD 加上限制之后创建会被拒，测试随之跳过后半段。
func TestSmuggledTemplateThroughCRD(t *testing.T) {
	if testing.Short() {
		t.Skip("-short：跳过 envtest")
	}
	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{envtestutil.KernelCRDDir(t)},
		ErrorIfCRDPathMissing: true,
		BinaryAssetsDirectory: envtestutil.Assets(t),
	}
	cfg, err := env.Start()
	if err != nil {
		t.Fatalf("启动 envtest 失败：%v", err)
	}
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Logf("停止 envtest 失败：%v", err)
		}
	})
	scheme := runtime.NewScheme()
	if err := iamv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}

	in := tpl("ext.smuggle", []iamv1alpha1.RoleLevel{iamv1alpha1.RoleLevelGlobal, iamv1alpha1.RoleLevelCluster}, nil,
		[]rbacv1.PolicyRule{
			pr(ss("rbac.authorization.k8s.io"), ss("clusterroles"), ss("get\x00escalate\x00bind")),
			pr(ss(""), ss("users"), ss("get\x00impersonate")),
			pr(ss(""), ss("pods\x00*"), ss("get")),
		},
		iamv1alpha1.RoleTemplateTarget{Kind: iamv1alpha1.RoleKindGlobal, Name: iamv1alpha1.GlobalRolePlatformViewer})
	if err := c.Create(t.Context(), &in); err != nil {
		if apierrors.IsInvalid(err) {
			t.Skipf("the CRD now rejects control characters (the P0.5b follow-up landed): %v", err)
		}
		t.Fatal(err)
	}
	var stored iamv1alpha1.RoleTemplate
	if err := c.Get(t.Context(), client.ObjectKey{Name: in.Name}, &stored); err != nil {
		t.Fatal(err)
	}
	if got := stored.Spec.MemberRules[0].Verbs; !reflect.DeepEqual(got, ss("get\x00escalate\x00bind")) {
		t.Fatalf("stored verbs = %q, want the NUL bytes kept", got)
	}

	f := newFixture(t)
	f.s.Templates = append(f.s.Templates, stored)
	f.grb("auditors", iamv1alpha1.GlobalRolePlatformViewer, "auditor")
	compiled := compileFixture(t, f.s)
	for _, r := range compiled.Templates() {
		if r.Name == stored.Name && r.Reason != iamv1alpha1.RoleTemplateReasonInvalid {
			t.Errorf("template %s: %s, want Invalid", r.Name, r.Reason)
		}
	}
	k := RoleKey{iamv1alpha1.RoleKindGlobal, iamv1alpha1.GlobalRolePlatformViewer}
	for _, r := range compiled.Roles() {
		if r.Key == k && r.Reason != iamv1alpha1.RoleReasonInvalidRules {
			t.Errorf("%s: %s, want InvalidRules", k, r.Reason)
		}
	}
	flat, _ := compiled.Flat(k)
	for _, r := range flat.Member {
		for _, item := range slices.Concat(r.Verbs, r.Resources) {
			if slices.Contains(ss("escalate", "bind", "impersonate", "*"), item) || strings.ContainsRune(item, 0) {
				t.Errorf("%s: compiled member rule carries %q: %s", k, item, js(r))
			}
		}
	}
}
