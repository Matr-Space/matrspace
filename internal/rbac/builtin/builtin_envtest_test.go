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

package builtin

import (
	"context"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"matrspace.com/matrspace/internal/envtestutil"
	"matrspace.com/matrspace/internal/rbac/ceiling"
	"matrspace.com/matrspace/internal/rbac/names"
)

// TestTenantApplierCanApplyBuiltinRoles 在真实的 kube-apiserver 上验证“内置成员集群规则 ⊆ 租户上限”的
// 实际后果：一个只持有 ceiling.TenantCeilingRules 的身份（扮演 matr-applier-tenant），按 RBAC 防提权规则
// 能创建全部内置角色展平后的 ClusterRole，能为平台级、集群级角色建 ClusterRoleBinding，能在环境命名空间里
// 为企业空间级、项目级角色建 RoleBinding，能显式删除命名空间（K28）；超出上限的角色与绑定被拒绝。
//
// envtest 只有 apiserver，没有 kube-controller-manager 的聚合控制器，所以直接绑定上限的内置部分，不经
// 聚合 ClusterRole matr:agent:tenant-ceiling。
func TestTenantApplierCanApplyBuiltinRoles(t *testing.T) {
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
	ctx := t.Context()
	admin := kubernetes.NewForConfigOrDie(cfg)

	const applier = "applier-tenant"
	mustCreate(t, func() error {
		_, err := admin.RbacV1().ClusterRoles().Create(ctx, &rbacv1.ClusterRole{
			ObjectMeta: metav1.ObjectMeta{Name: names.RoleTenantCeilingBuiltin, Labels: map[string]string{names.LabelTenantCeiling: "true"}},
			Rules:      ceiling.TenantCeilingRules(),
		}, metav1.CreateOptions{})
		return err
	})
	mustCreate(t, func() error {
		_, err := admin.RbacV1().ClusterRoleBindings().Create(ctx, &rbacv1.ClusterRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "matr:applier-tenant"},
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: names.RoleTenantCeilingBuiltin},
			Subjects:   []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: applier}},
		}, metav1.CreateOptions{})
		return err
	})
	user, err := env.AddUser(envtest.User{Name: applier}, nil)
	if err != nil {
		t.Fatal(err)
	}
	as := kubernetes.NewForConfigOrDie(user.Config())

	// 授权器经 informer 看到新绑定要一点时间：第一个请求重试到不再 Forbidden。
	const envNS = "env-shop-web"
	err = wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 30*time.Second, true, func(ctx context.Context) (bool, error) {
		_, err := as.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{Name: envNS, Labels: map[string]string{names.LabelNamespaceOwner: "claim-uid"}},
		}, metav1.CreateOptions{})
		if apierrors.IsForbidden(err) {
			return false, nil
		}
		return err == nil, err
	})
	if err != nil {
		t.Fatalf("applier cannot create the environment namespace: %v", err)
	}

	c := load(t)
	for _, r := range c.Roles {
		level := r.Kind.Level().Name()
		role := names.MemberRole(level, r.Name)
		mustCreate(t, func() error {
			_, err := as.RbacV1().ClusterRoles().Create(ctx, &rbacv1.ClusterRole{
				ObjectMeta: metav1.ObjectMeta{Name: role},
				Rules:      c.MemberRules(r),
			}, metav1.CreateOptions{})
			return err
		})
		ref := rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: role}
		binding := names.MemberBinding(level, r.Name)
		switch level {
		case names.LevelGlobal, names.LevelCluster:
			group := names.GlobalGroup(r.Name)
			if level == names.LevelCluster {
				group = names.ClusterGroup("prod", r.Name)
			}
			mustCreate(t, func() error {
				_, err := as.RbacV1().ClusterRoleBindings().Create(ctx, &rbacv1.ClusterRoleBinding{
					ObjectMeta: metav1.ObjectMeta{Name: binding},
					RoleRef:    ref,
					Subjects:   []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: rbacv1.GroupKind, Name: group}},
				}, metav1.CreateOptions{})
				return err
			})
		default:
			group := names.WorkspaceGroup("shop", r.Name)
			if level == names.LevelProject {
				group = names.ProjectGroup("shop", "web", r.Name)
			}
			mustCreate(t, func() error {
				_, err := as.RbacV1().RoleBindings(envNS).Create(ctx, &rbacv1.RoleBinding{
					ObjectMeta: metav1.ObjectMeta{Name: binding},
					RoleRef:    ref,
					Subjects:   []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: rbacv1.GroupKind, Name: group}},
				}, metav1.CreateOptions{})
				return err
			})
		}
	}

	// 超出上限的被 apiserver 的防提权检查拒绝：证明上面的成功不是因为检查没有生效。
	_, err = as.RbacV1().ClusterRoles().Create(ctx, &rbacv1.ClusterRole{
		ObjectMeta: metav1.ObjectMeta{Name: names.MemberRole(names.LevelGlobal, "too-wide")},
		Rules:      []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"nodes"}, Verbs: []string{"delete"}}},
	}, metav1.CreateOptions{})
	if !apierrors.IsForbidden(err) {
		t.Errorf("creating a role beyond the ceiling: err = %v, want Forbidden", err)
	}
	_, err = as.RbacV1().ClusterRoleBindings().Create(ctx, &rbacv1.ClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: names.MemberAdminBinding(names.LevelGlobal, "platform-admin")},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: names.ClusterAdmin},
		Subjects:   []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: rbacv1.GroupKind, Name: names.GlobalGroup("platform-admin")}},
	}, metav1.CreateOptions{})
	if !apierrors.IsForbidden(err) {
		t.Errorf("binding cluster-admin as the tenant applier: err = %v, want Forbidden", err)
	}

	// K28：显式删除环境命名空间。
	if err := as.CoreV1().Namespaces().Delete(ctx, envNS, metav1.DeleteOptions{}); err != nil {
		t.Errorf("applier cannot delete the environment namespace: %v", err)
	}
}

func mustCreate(t *testing.T, create func() error) {
	t.Helper()
	if err := create(); err != nil {
		t.Fatal(err)
	}
}
