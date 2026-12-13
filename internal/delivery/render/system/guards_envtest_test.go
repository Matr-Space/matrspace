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

package system

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"

	authenticationv1 "k8s.io/api/authentication/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/strategicpatch"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
	"matrspace.com/matrspace/internal/delivery/render/tenant"
	"matrspace.com/matrspace/internal/envtestutil"
	"matrspace.com/matrspace/internal/rbac/ceiling"
	"matrspace.com/matrspace/internal/rbac/names"
)

// guardEnv 是装好了完整档系统内容的 envtest：几个以客户端证书认证的请求者，名字与成员集群上的身份相同。
type guardEnv struct {
	t      *testing.T
	ctx    context.Context
	admin  *rest.Config // envtest 自带的 system:masters
	system *kubernetes.Clientset
	tenant *kubernetes.Clientset
	// member 是成员集群管理员（system:masters，不是平台身份）。
	member    *kubernetes.Clientset
	installer *kubernetes.Clientset
	nsCtrl    *kubernetes.Clientset
}

func startGuardEnv(t *testing.T) *guardEnv {
	t.Helper()
	if testing.Short() {
		t.Skip("-short：跳过 envtest")
	}
	env := &envtest.Environment{BinaryAssetsDirectory: envtestutil.Assets(t)}
	cfg, err := env.Start()
	if err != nil {
		t.Fatalf("start envtest: %v", err)
	}
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Logf("stop envtest: %v", err)
		}
	})
	g := &guardEnv{t: t, ctx: t.Context(), admin: cfg}
	user := func(name string, groups ...string) (*rest.Config, *kubernetes.Clientset) {
		u, err := env.AddUser(envtest.User{Name: name, Groups: groups}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return u.Config(), kubernetes.NewForConfigOrDie(u.Config())
	}
	systemCfg, systemCS := user(userApplierSystem, "system:masters") // 完整档：cluster-admin
	g.system = systemCS
	_, g.member = user("member-admin", "system:masters")
	_, g.installer = user(userInstaller, "system:masters")
	_, g.nsCtrl = user(userNamespaceController, "system:masters")
	_, g.tenant = user(userApplierTenant)

	// 租户应用身份持有租户上限；另给它 clusterroles、roles 的 escalate 与 bind，让 RBAC 的防提权检查不再替
	// 护栏 2、3 把关：下面的用例检查的是护栏本身。
	admin := kubernetes.NewForConfigOrDie(cfg)
	g.mustOK(createClusterRole(g.ctx, admin, names.RoleTenantCeilingBuiltin, ceiling.TenantCeilingRules()))
	g.mustOK(createClusterRole(g.ctx, admin, "test:escalate", []rbacv1.PolicyRule{
		{APIGroups: []string{rbacv1.GroupName}, Resources: []string{"clusterroles", "roles"}, Verbs: []string{"escalate", "bind"}},
	}))
	for _, role := range []string{names.RoleTenantCeilingBuiltin, "test:escalate"} {
		g.mustOK(createCRB(g.ctx, admin, role, role, rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: userApplierTenant}))
	}

	in := fixtureInput(t, tenant.ProfileFull)
	out, err := Render(in)
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.New(cfg, client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range out[deliveryv1alpha1.SystemGuards] {
		g.mustOK(c.Create(g.ctx, o.DeepCopy()))
	}
	// 其余系统内容以 matr-applier-system 的身份应用，与成员集群上一样（成员集群管理员写不了带归属标签的
	// RBAC 对象，这正是护栏 4 要保证的）。
	sys, err := client.New(systemCfg, client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	g.waitDenied("guards active", GuardManagedObjects, func() error {
		_, err := g.member.CoreV1().Namespaces().Create(g.ctx, ns("probe", map[string]string{names.LabelNamespaceOwner: "x"}), metav1.CreateOptions{})
		return err
	})
	for _, bd := range []string{deliveryv1alpha1.SystemImpersonation, deliveryv1alpha1.SystemAdmin, deliveryv1alpha1.SystemAbout} {
		for _, o := range out[bd] {
			if err := sys.Create(g.ctx, o.DeepCopy()); err != nil {
				t.Fatalf("%s: create %s %s: %v", bd, o.GetKind(), o.GetName(), err)
			}
		}
	}
	return g
}

func (g *guardEnv) mustOK(err error) {
	g.t.Helper()
	if err != nil {
		g.t.Fatal(err)
	}
}

func createClusterRole(ctx context.Context, cs *kubernetes.Clientset, name string, rules []rbacv1.PolicyRule) error {
	_, err := cs.RbacV1().ClusterRoles().Create(ctx, &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: name}, Rules: rules}, metav1.CreateOptions{})
	return err
}

func createCRB(ctx context.Context, cs *kubernetes.Clientset, name, role string, s rbacv1.Subject) error {
	_, err := cs.RbacV1().ClusterRoleBindings().Create(ctx, &rbacv1.ClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: role},
		Subjects:   []rbacv1.Subject{s},
	}, metav1.CreateOptions{})
	return err
}

func ns(name string, labels map[string]string) *corev1.Namespace {
	return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels}}
}

func owned(enforce string) map[string]string {
	l := map[string]string{names.LabelNamespaceOwner: "claim-1"}
	if enforce != "" {
		l["pod-security.kubernetes.io/enforce"] = enforce
	}
	return l
}

// deniedBy 报告 err 是不是名为 policy 的准入策略的拒绝。
func deniedBy(err error, policy string) bool {
	return apierrors.IsForbidden(err) && strings.Contains(err.Error(), "ValidatingAdmissionPolicy '"+policy+"'")
}

// waitDenied 重试 f，直到它被 policy 拒绝：准入策略经 informer 生效，要一点时间。
func (g *guardEnv) waitDenied(what, policy string, f func() error) {
	g.t.Helper()
	var last error
	err := wait.PollUntilContextTimeout(g.ctx, 100*time.Millisecond, 30*time.Second, true, func(context.Context) (bool, error) {
		last = f()
		return deniedBy(last, policy), nil
	})
	if err != nil {
		g.t.Fatalf("%s: never denied by %s, last error: %v", what, policy, last)
	}
}

// check 是一条用例：policy 为空表示应当放行。
func (g *guardEnv) check(name, policy string, err error) {
	g.t.Helper()
	switch {
	case policy == "" && err != nil:
		g.t.Errorf("%s: want allowed, got %v", name, err)
	case policy != "" && !deniedBy(err, policy):
		g.t.Errorf("%s: want denied by %s, got %v", name, policy, err)
	}
}

func TestGuardsEnvtest(t *testing.T) {
	g := startGuardEnv(t)
	ctx := g.ctx
	nss := func(cs *kubernetes.Clientset) func(*corev1.Namespace) error {
		return func(n *corev1.Namespace) error {
			_, err := cs.CoreV1().Namespaces().Create(ctx, n, metav1.CreateOptions{})
			return err
		}
	}
	// updateNS 以 PATCH 改命名空间：应用器用 server-side apply（准入里是 UPDATE），租户上限里也只有
	// namespaces 的 patch，没有 update。
	updateNS := func(cs *kubernetes.Clientset, name string, mut func(*corev1.Namespace)) error {
		n, err := cs.CoreV1().Namespaces().Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		before, err := json.Marshal(n)
		if err != nil {
			return err
		}
		mut(n)
		after, err := json.Marshal(n)
		if err != nil {
			return err
		}
		patch, err := strategicpatch.CreateTwoWayMergePatch(before, after, corev1.Namespace{})
		if err != nil {
			return err
		}
		_, err = cs.CoreV1().Namespaces().Patch(ctx, name, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
		return err
	}
	roleBinding := func(cs *kubernetes.Clientset, namespace, name string, labels map[string]string) error {
		_, err := cs.RbacV1().RoleBindings(namespace).Create(ctx, &rbacv1.RoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: labels},
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "matr:role:project:viewer"},
			Subjects:   []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: rbacv1.GroupKind, Name: names.ProjectGroup("shop", "web", "viewer")}},
		}, metav1.CreateOptions{})
		return err
	}
	// tenantRole 以租户应用身份建 ClusterRole，带 tenant.roles 的来源标签（应用器给每个对象都打上，MC-11）。
	tenantRole := func(name string, labels map[string]string, rules ...rbacv1.PolicyRule) error {
		l := map[string]string{deliveryv1alpha1.LabelOwner: deliveryv1alpha1.TenantRoles}
		maps.Copy(l, labels)
		_, err := g.tenant.RbacV1().ClusterRoles().Create(ctx, &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: l}, Rules: rules}, metav1.CreateOptions{})
		return err
	}
	// tenantCRB 以租户应用身份建 ClusterRoleBinding，带 tenant.cluster 的来源标签。
	tenantCRB := func(name, role string, subjects ...rbacv1.Subject) error {
		_, err := g.tenant.RbacV1().ClusterRoleBindings().Create(ctx, &rbacv1.ClusterRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{deliveryv1alpha1.LabelOwner: deliveryv1alpha1.TenantCluster}},
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: role},
			Subjects:   subjects,
		}, metav1.CreateOptions{})
		return err
	}
	quota := func(cs *kubernetes.Clientset, namespace, name string, labels map[string]string) error {
		_, err := cs.CoreV1().ResourceQuotas(namespace).Create(ctx, &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels}}, metav1.CreateOptions{})
		return err
	}
	groupSubject := func(name string) rbacv1.Subject {
		return rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.GroupKind, Name: name}
	}
	read := []string{"get", "list", "watch"}
	pr := func(group, resource string, verbs ...string) rbacv1.PolicyRule {
		return rbacv1.PolicyRule{APIGroups: []string{group}, Resources: []string{resource}, Verbs: verbs}
	}
	tenantOwner := map[string]string{deliveryv1alpha1.LabelOwner: "tenant.ws.5f0e4b8a"}

	// 授权器经 informer 看到租户应用身份的绑定要一点时间。
	var last error
	if err := wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 30*time.Second, true, func(context.Context) (bool, error) {
		last = nss(g.tenant)(ns("shop-web-prod", owned("baseline")))
		return last == nil, nil
	}); err != nil {
		t.Fatalf("the tenant applier cannot create an owned namespace: %v", last)
	}

	t.Run("guard 1: tenant namespaces", func(t *testing.T) {
		g.t = t
		g.check("create without owner", GuardTenantNamespaces, nss(g.tenant)(ns("a1", map[string]string{"pod-security.kubernetes.io/enforce": "baseline"})))
		g.check("create without enforce", GuardTenantNamespaces, nss(g.tenant)(ns("a2", owned(""))))
		g.check("create privileged", GuardTenantNamespaces, nss(g.tenant)(ns("a3", owned("privileged"))))
		g.check("create restricted", "", nss(g.tenant)(ns("a4", owned("restricted"))))
		g.check("built-in reserved name", GuardTenantNamespaces, nss(g.tenant)(ns("kube-shop", owned("baseline"))))
		g.check("matr- prefix", GuardTenantNamespaces, nss(g.tenant)(ns("matr-shop", owned("baseline"))))
		g.check("default", GuardTenantNamespaces, nss(g.tenant)(ns("default", owned("baseline"))))
		g.check("extra reserved name", GuardTenantNamespaces, nss(g.tenant)(ns("monitoring", owned("baseline"))))
		g.check("extra reserved prefix", GuardTenantNamespaces, nss(g.tenant)(ns("cilium-test", owned("baseline"))))

		g.check("change the owner", GuardTenantNamespaces, updateNS(g.tenant, "shop-web-prod", func(n *corev1.Namespace) { n.Labels[names.LabelNamespaceOwner] = "claim-2" }))
		g.check("set privileged", GuardTenantNamespaces, updateNS(g.tenant, "shop-web-prod", func(n *corev1.Namespace) { n.Labels["pod-security.kubernetes.io/enforce"] = "privileged" }))
		g.check("allow itself privileged", GuardTenantNamespaces, updateNS(g.tenant, "shop-web-prod", func(n *corev1.Namespace) {
			n.Annotations = map[string]string{annotationAllowPrivileged: "true"}
			n.Labels["pod-security.kubernetes.io/enforce"] = "privileged"
		}))
		// 成员集群管理员事先加了注解之后，应用器可以写更宽的级别。
		g.check("member admin allows privileged", "", updateNS(g.member, "a4", func(n *corev1.Namespace) {
			n.Annotations = map[string]string{annotationAllowPrivileged: "true"}
		}))
		g.check("privileged after the annotation", "", updateNS(g.tenant, "a4", func(n *corev1.Namespace) { n.Labels["pod-security.kubernetes.io/enforce"] = "privileged" }))
		g.check("remove the annotation", GuardTenantNamespaces, updateNS(g.tenant, "a4", func(n *corev1.Namespace) { delete(n.Annotations, annotationAllowPrivileged) }))

		g.mustOK(nss(g.member)(ns("unowned", nil)))
		g.check("adopt an unowned namespace", GuardTenantNamespaces, updateNS(g.tenant, "unowned", func(n *corev1.Namespace) {
			n.Labels = owned("baseline")
		}))
		g.check("touch an unowned namespace", GuardTenantNamespaces, updateNS(g.tenant, "unowned", func(n *corev1.Namespace) {
			n.Labels = map[string]string{"pod-security.kubernetes.io/enforce": "baseline", "x": "y"}
		}))
		// alpha.1 的接管只在 hub 上（HubTenantNamespacesGuard）：成员集群上带着 alpha.1 标记也不能加归属。
		g.mustOK(nss(g.member)(alpha1Namespace("alpha1-on-member", "p-1")))
		g.check("adopt an alpha.1 namespace on a member", GuardTenantNamespaces, updateNS(g.tenant, "alpha1-on-member", adopt("p-1", "tenant.ws.5f0e4b8a")))

		g.check("role binding in an owned namespace", "", roleBinding(g.tenant, "shop-web-prod", "matr:project:viewer", tenantOwner))
		g.check("role binding in an unowned namespace", GuardTenantNamespaces, roleBinding(g.tenant, "unowned", "matr:project:viewer", tenantOwner))
		g.check("role binding in default", GuardTenantNamespaces, roleBinding(g.tenant, "default", "matr:project:viewer", tenantOwner))
		_, err := g.tenant.CoreV1().Secrets("shop-web-prod").Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "s"}}, metav1.CreateOptions{})
		g.check("secret", GuardTenantNamespaces, err)
		// TokenRequest 也经过准入（RFC 0002 §7.1 写的“是否经过准入策略未核实”，这里实测）：租户上限里有
		// serviceaccounts/token 的 create，护栏 1 挡住它。
		admin := kubernetes.NewForConfigOrDie(g.admin)
		_, err = admin.CoreV1().ServiceAccounts("shop-web-prod").Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "app"}}, metav1.CreateOptions{})
		g.mustOK(err)
		_, err = g.tenant.CoreV1().ServiceAccounts("shop-web-prod").CreateToken(ctx, "app", &authenticationv1.TokenRequest{}, metav1.CreateOptions{})
		g.check("token request", GuardTenantNamespaces, err)
		g.check("resource quota", "", quota(g.tenant, "shop-web-prod", "q", tenantOwner))
		g.check("resource quota without the source label", GuardTenantNamespaces, quota(g.tenant, "shop-web-prod", "q2", nil))
		g.check("resource quota of another source", GuardTenantNamespaces, quota(g.tenant, "shop-web-prod", "q3", map[string]string{deliveryv1alpha1.LabelOwner: "system.admin"}))
		// 成员集群管理员在租户命名空间里自己建的对象：租户应用身份不能接管，也不能回收。
		g.mustOK(quota(g.member, "shop-web-prod", "local", nil))
		_, err = g.tenant.CoreV1().ResourceQuotas("shop-web-prod").Patch(ctx, "local", types.MergePatchType,
			[]byte(`{"metadata":{"labels":{"`+deliveryv1alpha1.LabelOwner+`":"tenant.ws.5f0e4b8a"}}}`), metav1.PatchOptions{})
		g.check("adopt the member admin's quota", GuardTenantNamespaces, err)
		g.check("delete the member admin's quota", GuardTenantNamespaces, g.tenant.CoreV1().ResourceQuotas("shop-web-prod").Delete(ctx, "local", metav1.DeleteOptions{}))
		g.check("delete its own quota", "", g.tenant.CoreV1().ResourceQuotas("shop-web-prod").Delete(ctx, "q", metav1.DeleteOptions{}))

		// exec 是 CONNECT：持有 pods/exec 的应用器也连不进去。
		_, err = admin.CoreV1().Pods("shop-web-prod").Create(ctx, &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "p"},
			Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Image: "registry.invalid/c"}}}}, metav1.CreateOptions{})
		g.mustOK(err)
		err = g.tenant.CoreV1().RESTClient().Post().Namespace("shop-web-prod").Resource("pods").Name("p").SubResource("exec").
			Param("command", "true").Param("stdout", "true").Do(ctx).Error()
		g.check("exec", GuardTenantNamespaces, err)

		g.check("delete without the request", GuardTenantNamespaces, g.tenant.CoreV1().Namespaces().Delete(ctx, "a4", metav1.DeleteOptions{}))
		g.check("request deletion", "", updateNS(g.tenant, "a4", func(n *corev1.Namespace) {
			n.Annotations[names.AnnotationNamespaceDeletion] = names.NamespaceDeletionRequested
		}))
		g.check("delete after the request", "", g.tenant.CoreV1().Namespaces().Delete(ctx, "a4", metav1.DeleteOptions{}))

		// 停用：去掉归属标签（保留 Pod 安全标签），之后不能再碰。
		g.check("disable", "", updateNS(g.tenant, "shop-web-prod", func(n *corev1.Namespace) {
			delete(n.Labels, names.LabelNamespaceOwner)
			n.Labels[names.LabelNamespaceState] = names.NamespaceStateDisabled
		}))
		g.check("touch after disabling", GuardTenantNamespaces, updateNS(g.tenant, "shop-web-prod", func(n *corev1.Namespace) { n.Labels["x"] = "y" }))
		g.check("write in a disabled namespace", GuardTenantNamespaces, roleBinding(g.tenant, "shop-web-prod", "matr:project:admin", tenantOwner))
	})

	t.Run("guard 3: tenant roles", func(t *testing.T) {
		g.t = t
		g.check("workspace role with exec", "", tenantRole("matr:role:workspace:admin", nil, pr("", "pods/exec", "get", "create"), pr("", "secrets", "get", "create")))
		g.check("global read", "", tenantRole("matr:role:global:viewer", nil, pr("", "pods", read...)))
		g.check("name outside matr:role:", GuardTenantRoles, tenantRole("matr:impersonator:console:ceiling-x", nil, pr("", "pods", "get")))
		g.check("plain name", GuardTenantRoles, tenantRole("viewer", nil, pr("", "pods", "get")))
		g.check("aggregate-to label", GuardTenantRoles, tenantRole("matr:role:project:a", map[string]string{"rbac.authorization.k8s.io/aggregate-to-admin": "true"}, pr("", "pods", "get")))
		g.check("tenant-ceiling label", GuardTenantRoles, tenantRole("matr:role:project:b", map[string]string{names.LabelTenantCeiling: "true"}, pr("", "pods", "get")))
		_, err := g.tenant.RbacV1().ClusterRoles().Create(ctx, &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "matr:role:project:c",
			Labels: map[string]string{deliveryv1alpha1.LabelOwner: deliveryv1alpha1.TenantRoles}},
			AggregationRule: &rbacv1.AggregationRule{ClusterRoleSelectors: []metav1.LabelSelector{{MatchLabels: map[string]string{"x": "y"}}}}}, metav1.CreateOptions{})
		g.check("aggregation rule", GuardTenantRoles, err)
		g.check("verb wildcard", GuardTenantRoles, tenantRole("matr:role:project:d", nil, pr("", "pods", "*")))
		g.check("resource wildcard", GuardTenantRoles, tenantRole("matr:role:project:e", nil, pr("", "*", "get")))
		g.check("subresource wildcard", GuardTenantRoles, tenantRole("matr:role:project:f", nil, pr("", "*/scale", "get")))
		g.check("group wildcard", GuardTenantRoles, tenantRole("matr:role:project:g", nil, pr("*", "pods", "get")))
		g.check("escalate", GuardTenantRoles, tenantRole("matr:role:project:h", nil, pr(rbacv1.GroupName, "roles", "escalate")))
		g.check("bind", GuardTenantRoles, tenantRole("matr:role:project:i", nil, pr(rbacv1.GroupName, "clusterroles", "bind")))
		g.check("global write", GuardTenantRoles, tenantRole("matr:role:global:editor", nil, pr("", "configmaps", "get", "update")))
		g.check("global secrets read", GuardTenantRoles, tenantRole("matr:role:global:secrets", nil, pr("", "secrets", "get")))
		g.check("cluster node proxy", GuardTenantRoles, tenantRole("matr:role:cluster:proxy", nil, pr("", "nodes/proxy", "get")))
		g.check("cluster exec", GuardTenantRoles, tenantRole("matr:role:cluster:exec", nil, pr("", "pods/exec", "get")))
		g.check("without the source label", GuardTenantNamespaces, func() error {
			_, err := g.tenant.RbacV1().ClusterRoles().Create(ctx, &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "matr:role:project:j"},
				Rules: []rbacv1.PolicyRule{pr("", "pods", "get")}}, metav1.CreateOptions{})
			return err
		}())
	})

	t.Run("guard 1: only objects of tenant sources", func(t *testing.T) {
		g.t = t
		// 租户上限经 ClusterRoleBinding 授予 clusterroles、clusterrolebindings 的 delete，RBAC 对删除不做防提权
		// 检查：只按种类限定时，这些删除都会成功。
		crs, crbs := g.tenant.RbacV1().ClusterRoles(), g.tenant.RbacV1().ClusterRoleBindings()
		g.check("delete a Kubernetes role", GuardTenantNamespaces, crs.Delete(ctx, "system:basic-user", metav1.DeleteOptions{}))
		g.check("delete cluster-admin", GuardTenantNamespaces, crs.Delete(ctx, names.ClusterAdmin, metav1.DeleteOptions{}))
		g.check("delete the tenant ceiling", GuardTenantNamespaces, crs.Delete(ctx, names.RoleTenantCeilingBuiltin, metav1.DeleteOptions{}))
		g.check("delete a delivered impersonation role", GuardTenantNamespaces, crs.Delete(ctx, "matr:impersonator:console:ceiling", metav1.DeleteOptions{}))
		g.check("delete a delivered impersonation binding", GuardTenantNamespaces, crbs.Delete(ctx, "matr:impersonator:console:identity", metav1.DeleteOptions{}))
		g.check("delete a Kubernetes binding", GuardTenantNamespaces, crbs.Delete(ctx, "system:basic-user", metav1.DeleteOptions{}))

		// 名字合乎护栏 3、但不是它写的角色：不能接管。
		admin := kubernetes.NewForConfigOrDie(g.admin)
		g.mustOK(createClusterRole(ctx, admin, "matr:role:project:local", []rbacv1.PolicyRule{pr("", "pods", "get")}))
		_, err := crs.Patch(ctx, "matr:role:project:local", types.MergePatchType,
			[]byte(`{"metadata":{"labels":{"`+deliveryv1alpha1.LabelOwner+`":"`+deliveryv1alpha1.TenantRoles+`"}}}`), metav1.PatchOptions{})
		g.check("adopt a role", GuardTenantNamespaces, err)
		g.check("delete its own role", "", crs.Delete(ctx, "matr:role:global:viewer", metav1.DeleteOptions{}))
	})

	t.Run("guard 2: tenant bindings", func(t *testing.T) {
		g.t = t
		g.check("global read binding", "", tenantCRB("matr:global:viewer", "matr:role:global:viewer", groupSubject(names.GlobalGroup("viewer"))))
		g.check("cluster read binding", "", tenantCRB("matr:cluster:viewer", "matr:role:cluster:viewer", groupSubject(names.ClusterGroup("prod", "viewer"))))
		g.check("binding without subjects", "", tenantCRB("matr:global:empty", "matr:role:global:empty"))
		g.check("cluster-admin", GuardTenantBindings, tenantCRB("matr:global:x", names.ClusterAdmin, groupSubject(names.GlobalGroup("x"))))
		g.check("a workspace role cluster-wide", GuardTenantBindings, tenantCRB("matr:workspace:admin", "matr:role:workspace:admin", groupSubject(names.WorkspaceGroup("shop", "admin"))))
		g.check("system:authenticated", GuardTenantBindings, tenantCRB("matr:global:y", "matr:role:global:viewer", groupSubject("system:authenticated")))
		g.check("a user", GuardTenantBindings, tenantCRB("matr:global:z", "matr:role:global:viewer",
			rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "matr:alice"}))

		g.mustOK(nss(g.tenant)(ns("shop-web-qa", owned("baseline"))))
		g.check("role binding", "", roleBinding(g.tenant, "shop-web-qa", "matr:project:viewer", tenantOwner))
		rb := func(name string, ref rbacv1.RoleRef, subjects ...rbacv1.Subject) error {
			_, err := g.tenant.RbacV1().RoleBindings("shop-web-qa").Create(ctx, &rbacv1.RoleBinding{
				ObjectMeta: metav1.ObjectMeta{Name: name, Labels: tenantOwner}, RoleRef: ref, Subjects: subjects,
			}, metav1.CreateOptions{})
			return err
		}
		g.check("role binding to a Kubernetes role", GuardTenantBindings,
			rb("matr:project:admin", rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "admin"}, groupSubject(names.ProjectGroup("shop", "web", "admin"))))
		g.check("role binding to a Role", GuardTenantBindings,
			rb("matr:project:local", rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: "matr:role:project:local"}, groupSubject(names.ProjectGroup("shop", "web", "local"))))
		g.check("role binding to a service account", GuardTenantBindings,
			rb("matr:project:sa", rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "matr:role:project:viewer"},
				rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "default", Namespace: "shop-web-qa"}))
	})

	t.Run("guard 4: managed objects", func(t *testing.T) {
		g.t = t
		g.mustOK(nss(g.system)(ns("shop-api-prod", owned("baseline"))))
		g.check("applier-system writes a platform binding", "", roleBinding(g.system, "shop-api-prod", "matr:project:viewer", tenantOwner))
		g.check("member admin creates a platform binding", GuardManagedObjects, roleBinding(g.member, "shop-api-prod", "matr:project:admin", tenantOwner))
		g.check("member admin creates its own binding", "", roleBinding(g.member, "shop-api-prod", "local", nil))
		rbs := g.member.RbacV1().RoleBindings("shop-api-prod")
		rb, err := rbs.Get(ctx, "matr:project:viewer", metav1.GetOptions{})
		g.mustOK(err)
		rb.Subjects = append(rb.Subjects, rbacv1.Subject{Kind: rbacv1.UserKind, Name: "mallory", APIGroup: rbacv1.GroupName})
		_, err = rbs.Update(ctx, rb, metav1.UpdateOptions{})
		g.check("member admin widens a platform binding", GuardManagedObjects, err)
		g.check("member admin deletes a platform binding", GuardManagedObjects, rbs.Delete(ctx, "matr:project:viewer", metav1.DeleteOptions{}))
		local, err := rbs.Get(ctx, "local", metav1.GetOptions{})
		g.mustOK(err)
		local.Labels = map[string]string{deliveryv1alpha1.LabelOwner: "system.admin"}
		_, err = rbs.Update(ctx, local, metav1.UpdateOptions{})
		g.check("member admin labels its binding as the platform's", GuardManagedObjects, err)
		g.check("member admin edits a delivered impersonation role", GuardManagedObjects,
			g.member.RbacV1().ClusterRoles().Delete(ctx, "matr:impersonator:console:ceiling", metav1.DeleteOptions{}))
		_, err = g.member.RbacV1().ClusterRoleBindings().Create(ctx, &rbacv1.ClusterRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "matr:admin:global:x", Labels: map[string]string{deliveryv1alpha1.LabelOwner: "system.admin"}},
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "cluster-admin"},
			Subjects:   []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: rbacv1.GroupKind, Name: "matr:global:x"}},
		}, metav1.CreateOptions{})
		g.check("member admin forges system.admin", GuardManagedObjects, err)

		g.check("installer writes its component's binding", "", roleBinding(g.installer, "shop-api-prod", "comp", map[string]string{deliveryv1alpha1.LabelOwner: "component.observability"}))
		g.check("installer writes a tenant binding", GuardManagedObjects, roleBinding(g.installer, "shop-api-prod", "matr:project:admin", tenantOwner))
		g.check("installer deletes a tenant binding", GuardManagedObjects,
			g.installer.RbacV1().RoleBindings("shop-api-prod").Delete(ctx, "matr:project:viewer", metav1.DeleteOptions{}))
		g.check("namespace controller deletes a platform binding", "",
			g.nsCtrl.RbacV1().RoleBindings("shop-api-prod").Delete(ctx, "matr:project:viewer", metav1.DeleteOptions{}))

		g.check("member admin creates an owned namespace", GuardManagedObjects, nss(g.member)(ns("fake", owned("baseline"))))
		g.check("member admin creates a disabled namespace", GuardManagedObjects, nss(g.member)(ns("fake2", map[string]string{names.LabelNamespaceState: "disabled"})))
		g.check("member admin creates a privileged namespace", "", nss(g.member)(ns("own-privileged", map[string]string{"pod-security.kubernetes.io/enforce": "privileged"})))
		g.check("member admin relabels its own namespace", "", updateNS(g.member, "own-privileged", func(n *corev1.Namespace) {
			n.Labels["pod-security.kubernetes.io/enforce"] = "baseline"
		}))
		g.check("member admin loosens an owned namespace", GuardManagedObjects, updateNS(g.member, "shop-api-prod", func(n *corev1.Namespace) {
			n.Labels["pod-security.kubernetes.io/enforce"] = "privileged"
		}))
		g.check("member admin drops a Pod Security label", GuardManagedObjects, updateNS(g.member, "shop-api-prod", func(n *corev1.Namespace) {
			delete(n.Labels, "pod-security.kubernetes.io/enforce")
		}))
		g.check("member admin adds a Pod Security label", GuardManagedObjects, updateNS(g.member, "shop-api-prod", func(n *corev1.Namespace) {
			n.Labels["pod-security.kubernetes.io/warn"] = "privileged"
		}))
		g.check("member admin steals an owned namespace", GuardManagedObjects, updateNS(g.member, "shop-api-prod", func(n *corev1.Namespace) {
			n.Labels[names.LabelNamespaceOwner] = "claim-9"
		}))
		// namespaces/status 与 namespaces/finalize 的写入里 metadata.labels 的改动照样生效。
		viaSubresource := func(sub string, mut func(*corev1.Namespace)) error {
			n, err := g.member.CoreV1().Namespaces().Get(ctx, "shop-api-prod", metav1.GetOptions{})
			if err != nil {
				return err
			}
			mut(n)
			if sub == "status" {
				_, err = g.member.CoreV1().Namespaces().UpdateStatus(ctx, n, metav1.UpdateOptions{})
			} else {
				_, err = g.member.CoreV1().Namespaces().Finalize(ctx, n, metav1.UpdateOptions{})
			}
			return err
		}
		g.check("member admin steals an owned namespace through status", GuardManagedObjects, viaSubresource("status", func(n *corev1.Namespace) {
			n.Labels[names.LabelNamespaceOwner] = "stolen"
		}))
		g.check("member admin loosens an owned namespace through status", GuardManagedObjects, viaSubresource("status", func(n *corev1.Namespace) {
			n.Labels["pod-security.kubernetes.io/enforce"] = "privileged"
		}))
		g.check("member admin steals an owned namespace through finalize", GuardManagedObjects, viaSubresource("finalize", func(n *corev1.Namespace) {
			n.Labels[names.LabelNamespaceOwner] = "stolen"
		}))
		g.check("member admin loosens an owned namespace through finalize", GuardManagedObjects, viaSubresource("finalize", func(n *corev1.Namespace) {
			n.Labels["pod-security.kubernetes.io/enforce"] = "privileged"
		}))
		g.check("member admin writes the status of an owned namespace", "", viaSubresource("status", func(n *corev1.Namespace) {
			n.Labels["team"] = "api"
		}))
		g.check("member admin allows privileged", "", updateNS(g.member, "shop-api-prod", func(n *corev1.Namespace) {
			n.Annotations = map[string]string{annotationAllowPrivileged: "true"}
			n.Labels["team"] = "web"
		}))
		g.check("member admin deletes an owned namespace", "", g.member.CoreV1().Namespaces().Delete(ctx, "shop-api-prod", metav1.DeleteOptions{}))

		// 租户上限的聚合标签：只有 matr-installer 能建、改带它的 ClusterRole（RFC 0002 §7.2 护栏 3）；chart 装的
		// builtin 按名字放行。
		ceilingLabel := map[string]string{names.LabelTenantCeiling: "true"}
		ext := func(cs *kubernetes.Clientset, name string) error {
			_, err := cs.RbacV1().ClusterRoles().Create(ctx, &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: ceilingLabel},
				Rules: []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"nodes"}, Verbs: []string{"update"}}}}, metav1.CreateOptions{})
			return err
		}
		g.check("member admin widens the tenant ceiling", GuardManagedObjects, ext(g.member, "matr:agent:tenant-ceiling:ext:x"))
		g.check("installer extends the tenant ceiling", "", ext(g.installer, "matr:agent:tenant-ceiling:ext:y"))
		relabel := func(cs *kubernetes.Clientset, name, patch string) error {
			_, err := cs.RbacV1().ClusterRoles().Patch(ctx, name, types.MergePatchType, []byte(patch), metav1.PatchOptions{})
			return err
		}
		g.check("member admin edits an extension's ceiling", GuardManagedObjects,
			relabel(g.member, "matr:agent:tenant-ceiling:ext:y", `{"rules":[{"apiGroups":[""],"resources":["nodes"],"verbs":["update","delete"]}]}`))
		g.check("member admin unlabels an extension's ceiling", GuardManagedObjects,
			relabel(g.member, "matr:agent:tenant-ceiling:ext:y", `{"metadata":{"labels":{"`+names.LabelTenantCeiling+`":null}}}`))
		g.check("member admin labels a role into the ceiling", GuardManagedObjects,
			relabel(g.member, "matr:role:project:local", `{"metadata":{"labels":{"`+names.LabelTenantCeiling+`":"true"}}}`))
		g.check("member admin upgrades the builtin ceiling", "",
			relabel(g.member, names.RoleTenantCeilingBuiltin, `{"metadata":{"labels":{"`+names.LabelTenantCeiling+`":"true","helm.sh/chart":"matr-agent"}}}`))
		g.check("member admin deletes an extension's ceiling", "",
			g.member.RbacV1().ClusterRoles().Delete(ctx, "matr:agent:tenant-ceiling:ext:y", metav1.DeleteOptions{}))
	})

	t.Run("read scope denies writes", func(t *testing.T) {
		g.t = t
		as := func(scope string) *kubernetes.Clientset {
			cfg := rest.CopyConfig(g.admin)
			//nolint:forbidigo // 测试要发带附加信息的请求：envtest 的客户端证书带不了附加信息，只能经 impersonation。
			cfg.Impersonate = rest.ImpersonationConfig{
				UserName: "matr:proxy",
				Groups:   []string{"system:masters", "system:authenticated"},
				Extra:    map[string][]string{"matrspace.com/scope": {scope}, "matrspace.com/channel": {"mcp"}},
			}
			return kubernetes.NewForConfigOrDie(cfg)
		}
		reader, writer := as("read"), as("write")
		cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "x"}}
		g.waitDenied("read scope create", GuardScopeReadDenyWrite, func() error {
			_, err := reader.CoreV1().ConfigMaps("default").Create(ctx, cm, metav1.CreateOptions{})
			return err
		})
		_, err := reader.CoreV1().ConfigMaps("default").List(ctx, metav1.ListOptions{})
		g.check("read scope list", "", err)
		_, err = reader.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authorizationv1.SelfSubjectAccessReview{
			Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &authorizationv1.ResourceAttributes{Verb: "get", Resource: "pods"}},
		}, metav1.CreateOptions{})
		g.check("read scope self review", "", err)
		err = reader.CoreV1().RESTClient().Post().Namespace("default").Resource("pods").Name("p").SubResource("exec").
			Param("command", "true").Param("stdout", "true").Do(ctx).Error()
		g.check("read scope exec", GuardScopeReadDenyWrite, err)
		_, err = writer.CoreV1().ConfigMaps("default").Create(ctx, cm, metav1.CreateOptions{})
		g.check("write scope create", "", err)
		g.check("read scope delete", GuardScopeReadDenyWrite, reader.CoreV1().ConfigMaps("default").Delete(ctx, "x", metav1.DeleteOptions{}))
	})

	t.Run("impersonation rules", func(t *testing.T) {
		g.t = t
		// 用 SubjectAccessReview 问成员集群的 RBAC：两个 impersonator 按下发的规则能模拟谁、模拟时能做什么
		// （RFC 0001 §9.2）。受限 impersonation 的两类动词就是普通的 RBAC 动词，访问检查与真实请求走同一个授权器。
		admin := kubernetes.NewForConfigOrDie(g.admin)
		allowed := func(ch names.Channel, verb, group, resource, sub, name string) bool {
			t.Helper()
			r, err := admin.AuthorizationV1().SubjectAccessReviews().Create(ctx, &authorizationv1.SubjectAccessReview{Spec: authorizationv1.SubjectAccessReviewSpec{
				User:   serviceAccountUser(names.SystemNamespace, names.ImpersonatorServiceAccount(names.SideMember, ch)),
				Groups: []string{"system:serviceaccounts", "system:serviceaccounts:" + names.SystemNamespace, "system:authenticated"},
				ResourceAttributes: &authorizationv1.ResourceAttributes{
					Namespace: "", Verb: verb, Group: group, Resource: resource, Subresource: sub, Name: name,
				},
			}}, metav1.CreateOptions{})
			g.mustOK(err)
			return r.Status.Allowed
		}
		who := func(ch names.Channel, resource, sub, name string) bool {
			return allowed(ch, "impersonate:user-info", "authentication.k8s.io", resource, sub, name)
		}
		on := func(ch names.Channel, verb, group, resource, sub string) bool {
			return allowed(ch, "impersonate-on:user-info:"+verb, group, resource, sub, "")
		}
		// 授权器经 informer 看到绑定要一点时间。
		if err := wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 30*time.Second, true, func(context.Context) (bool, error) {
			return who(names.ChannelConsole, "users", "", "matr:proxy"), nil
		}); err != nil {
			t.Fatal("the console impersonator cannot impersonate matr:proxy")
		}
		for _, tc := range []struct {
			name string
			got  bool
			want bool
		}{
			{"console: another user", who(names.ChannelConsole, "users", "", "alice"), false},
			{"console: a platform group", who(names.ChannelConsole, "groups", "", names.GlobalGroup("platform-admin")), true},
			{"console: a workspace group", who(names.ChannelConsole, "groups", "", names.WorkspaceGroup("shop", "admin")), true},
			{"console: system:masters", who(names.ChannelConsole, "groups", "", "system:masters"), false},
			{"console: an unknown platform group", who(names.ChannelConsole, "groups", "", names.GlobalGroup("ghost")), false},
			{"console: channel console", who(names.ChannelConsole, "userextras", "matrspace.com/channel", "console"), true},
			{"console: channel mcp", who(names.ChannelConsole, "userextras", "matrspace.com/channel", "mcp"), false},
			{"console: path hub", who(names.ChannelConsole, "userextras", "matrspace.com/path", "hub"), false},
			{"console: any user extra", who(names.ChannelConsole, "userextras", "matrspace.com/user", "alice"), true},
			{"console: legacy impersonate", allowed(names.ChannelConsole, "impersonate", "", "users", "", "matr:proxy"), false},
			{"console: get secrets", on(names.ChannelConsole, "get", "", "secrets", ""), true},
			{"console: exec", on(names.ChannelConsole, "create", "", "pods", "exec"), true},
			{"mcp: matr:proxy", who(names.ChannelMCP, "users", "", "matr:proxy"), true},
			{"mcp: a platform group", who(names.ChannelMCP, "groups", "", names.GlobalGroup("platform-viewer")), true},
			{"mcp: channel console", who(names.ChannelMCP, "userextras", "matrspace.com/channel", "console"), false},
			{"mcp: scope write", who(names.ChannelMCP, "userextras", "matrspace.com/scope", "write"), false},
			{"mcp: scope read", who(names.ChannelMCP, "userextras", "matrspace.com/scope", "read"), true},
			{"mcp: credential session", who(names.ChannelMCP, "userextras", "matrspace.com/credential", "session"), false},
			{"mcp: any client", who(names.ChannelMCP, "userextras", "matrspace.com/mcp-client", "claude"), true},
			{"mcp: list pods", on(names.ChannelMCP, "list", "", "pods", ""), true},
			{"mcp: get secrets", on(names.ChannelMCP, "get", "", "secrets", ""), false},
			{"mcp: exec", on(names.ChannelMCP, "create", "", "pods", "exec"), false},
			{"mcp: create configmaps", on(names.ChannelMCP, "create", "", "configmaps", ""), false},
			{"mcp: legacy impersonate", allowed(names.ChannelMCP, "impersonate", "", "users", "", "matr:proxy"), false},
		} {
			if tc.got != tc.want {
				t.Errorf("%s: allowed = %v, want %v", tc.name, tc.got, tc.want)
			}
		}
	})

	t.Run("about CRD", func(t *testing.T) {
		g.t = t
		c, err := client.New(g.admin, client.Options{})
		g.mustOK(err)
		err = wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 30*time.Second, true, func(ctx context.Context) (bool, error) {
			crd := &unstructured.Unstructured{}
			crd.SetAPIVersion("apiextensions.k8s.io/v1")
			crd.SetKind("CustomResourceDefinition")
			if err := c.Get(ctx, client.ObjectKey{Name: AboutCRDName}, crd); err != nil {
				return false, err
			}
			conds, _, _ := unstructured.NestedSlice(crd.Object, "status", "conditions")
			for _, cond := range conds {
				if m, ok := cond.(map[string]any); ok && m["type"] == "Established" && m["status"] == "True" {
					return true, nil
				}
			}
			return false, nil
		})
		if err != nil {
			t.Fatalf("the About API CRD is not established: %v", err)
		}
		// agent 入网后写的 ClusterProperty（RFC 0002 §4.1）。
		cp := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "about.k8s.io/v1beta1", "kind": "ClusterProperty",
			"metadata": map[string]any{"name": "cluster.clusterset.k8s.io"},
			"spec":     map[string]any{"value": "7d3f1c2e-6b4a-4e8f-9c1d-2a5b8e7f0c3d"},
		}}
		if err := c.Create(ctx, cp); err != nil {
			t.Fatalf("create ClusterProperty: %v", err)
		}
	})
}

// alpha1Namespace 是 alpha.1 的项目控制器在 hub 上建的环境命名空间：没有归属标签，带项目环境标记与项目 UID。
func alpha1Namespace(name, projectUID string) *corev1.Namespace {
	n := ns(name, map[string]string{tenantv1alpha1.LabelProjectEnvironment: "true", "pod-security.kubernetes.io/enforce": "baseline"})
	if projectUID != "" {
		n.Annotations = map[string]string{tenantv1alpha1.AnnotationProjectUID: projectUID}
	}
	return n
}

// adopt 是应用器接管时写的改动：加上归属标签、企业空间分片的来源标签与 Pod 安全标签，项目 UID 注解写成 projectUID。
func adopt(projectUID, source string) func(*corev1.Namespace) {
	return func(n *corev1.Namespace) {
		if n.Labels == nil {
			n.Labels = map[string]string{}
		}
		n.Labels[names.LabelNamespaceOwner] = "claim-alpha1"
		n.Labels[deliveryv1alpha1.LabelOwner] = source
		n.Labels["pod-security.kubernetes.io/enforce"] = "baseline"
		if n.Annotations == nil {
			n.Annotations = map[string]string{}
		}
		n.Annotations[tenantv1alpha1.AnnotationProjectUID] = projectUID
	}
}

// patchNS 以 strategic merge patch 改命名空间（租户上限只有 namespaces 的 patch；应用器用 server-side apply，
// 准入里同样是 UPDATE）。
func patchNS(ctx context.Context, cs *kubernetes.Clientset, name string, mut func(*corev1.Namespace)) error {
	n, err := cs.CoreV1().Namespaces().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	before, err := json.Marshal(n)
	if err != nil {
		return err
	}
	mut(n)
	after, err := json.Marshal(n)
	if err != nil {
		return err
	}
	patch, err := strategicpatch.CreateTwoWayMergePatch(before, after, corev1.Namespace{})
	if err != nil {
		return err
	}
	_, err = cs.CoreV1().Namespaces().Patch(ctx, name, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
	return err
}

// TestHubGuardTenantNamespacesEnvtest：hub 写法的护栏 1（S12）。alpha.1 的环境命名空间（带项目环境标记、没有
// 停用过、项目 UID 不变、来源是企业空间分片）可以被租户应用身份加上归属；其余没有归属的命名空间照旧不能。
func TestHubGuardTenantNamespacesEnvtest(t *testing.T) {
	if testing.Short() {
		t.Skip("-short：跳过 envtest")
	}
	env := &envtest.Environment{BinaryAssetsDirectory: envtestutil.Assets(t)}
	cfg, err := env.Start()
	if err != nil {
		t.Fatalf("start envtest: %v", err)
	}
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Logf("stop envtest: %v", err)
		}
	})
	g := &guardEnv{t: t, ctx: t.Context(), admin: cfg}
	admin := kubernetes.NewForConfigOrDie(cfg)
	u, err := env.AddUser(envtest.User{Name: userApplierTenant}, nil)
	if err != nil {
		t.Fatal(err)
	}
	g.tenant = kubernetes.NewForConfigOrDie(u.Config())
	g.mustOK(createClusterRole(g.ctx, admin, names.RoleTenantCeilingBuiltin, ceiling.TenantCeilingRules()))
	g.mustOK(createCRB(g.ctx, admin, names.RoleTenantCeilingBuiltin, names.RoleTenantCeilingBuiltin,
		rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: userApplierTenant}))
	objs, err := HubTenantNamespacesGuard(ReservedNamespaces{})
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.New(cfg, client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range objs {
		g.mustOK(c.Create(g.ctx, o.DeepCopy()))
	}
	create := func(n *corev1.Namespace) error {
		_, err := admin.CoreV1().Namespaces().Create(g.ctx, n, metav1.CreateOptions{})
		return err
	}
	g.waitDenied("hub guard 1 active", GuardTenantNamespaces, func() error {
		_, err := g.tenant.CoreV1().Namespaces().Create(g.ctx, ns("probe", map[string]string{"pod-security.kubernetes.io/enforce": "baseline"}),
			metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}})
		return err
	})

	const ws = "tenant.ws.5f0e4b8a"
	g.mustOK(create(alpha1Namespace("alpha1", "p-1")))
	g.check("adopt an alpha.1 environment namespace", "", patchNS(g.ctx, g.tenant, "alpha1", adopt("p-1", ws)))
	g.check("update the adopted namespace", "", patchNS(g.ctx, g.tenant, "alpha1", func(n *corev1.Namespace) { n.Labels["pod-security.kubernetes.io/enforce"] = "restricted" }))
	g.check("change the owner after adopting", GuardTenantNamespaces, patchNS(g.ctx, g.tenant, "alpha1", func(n *corev1.Namespace) { n.Labels[names.LabelNamespaceOwner] = "claim-2" }))

	plain := ns("plain", map[string]string{"pod-security.kubernetes.io/enforce": "baseline"})
	plain.Annotations = map[string]string{tenantv1alpha1.AnnotationProjectUID: "p-1"}
	g.mustOK(create(plain))
	g.check("without the project-environment label", GuardTenantNamespaces, patchNS(g.ctx, g.tenant, "plain", adopt("p-1", ws)))

	notTrue := alpha1Namespace("not-true", "p-1")
	notTrue.Labels[tenantv1alpha1.LabelProjectEnvironment] = "false"
	g.mustOK(create(notTrue))
	g.check("project-environment not true", GuardTenantNamespaces, patchNS(g.ctx, g.tenant, "not-true", adopt("p-1", ws)))

	released := alpha1Namespace("released", "p-1")
	released.Labels[names.LabelNamespaceState] = names.NamespaceStateDisabled
	g.mustOK(create(released))
	g.check("a released (disabled) namespace", GuardTenantNamespaces, patchNS(g.ctx, g.tenant, "released", adopt("p-1", ws)))

	g.mustOK(create(alpha1Namespace("no-uid", "")))
	g.check("without a project UID", GuardTenantNamespaces, patchNS(g.ctx, g.tenant, "no-uid", adopt("p-1", ws)))

	g.mustOK(create(alpha1Namespace("other-project", "p-1")))
	g.check("changing the project UID", GuardTenantNamespaces, patchNS(g.ctx, g.tenant, "other-project", adopt("p-2", ws)))
	g.check("as a source other than a workspace shard", GuardTenantNamespaces, patchNS(g.ctx, g.tenant, "other-project", adopt("p-1", "tenant.roles")))
	g.check("without the source label", GuardTenantNamespaces, patchNS(g.ctx, g.tenant, "other-project", func(n *corev1.Namespace) {
		adopt("p-1", ws)(n)
		delete(n.Labels, deliveryv1alpha1.LabelOwner)
	}))
	g.check("adopting into a privileged namespace", GuardTenantNamespaces, patchNS(g.ctx, g.tenant, "other-project", func(n *corev1.Namespace) {
		adopt("p-1", ws)(n)
		n.Labels["pod-security.kubernetes.io/enforce"] = "privileged"
	}))
	// 保留命名空间即使带着 alpha.1 标记也不能带归属标签。
	g.mustOK(create(alpha1Namespace("matr-alpha1", "p-1")))
	g.check("a reserved namespace", GuardTenantNamespaces, patchNS(g.ctx, g.tenant, "matr-alpha1", adopt("p-1", ws)))
}
