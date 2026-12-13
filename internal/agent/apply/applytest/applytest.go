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

// Package applytest 给应用器与租户同步的 envtest 提供共用的环境：一个 kube-apiserver，两个应用身份按成员集群
// 完整档的权限绑好（matr-applier-system → cluster-admin；matr-applier-tenant → 租户上限的内置部分，
// internal/rbac/ceiling.TenantCeilingRules），RBAC 的防提权检查因此是真的。只供测试使用。
//
// envtest 只有 apiserver：没有 kube-controller-manager（命名空间删除后停在 Terminating，要测试自己 finalize），
// 也没有聚合控制器，所以直接绑定上限的内置部分，不经聚合 ClusterRole matr:agent:tenant-ceiling。
package applytest

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"matrspace.com/matrspace/internal/envtestutil"
	"matrspace.com/matrspace/internal/rbac/ceiling"
	"matrspace.com/matrspace/internal/rbac/names"
)

// Env 是共用的 envtest 环境。
type Env struct {
	// Config 是管理员的连接配置。
	Config *rest.Config
	// Admin 是管理员客户端；Kube 是同一身份的 clientset。
	Admin client.Client
	Kube  kubernetes.Interface
	// System、Tenant 是 matr-applier-system、matr-applier-tenant 身份的客户端。
	System, Tenant client.Client
}

var shared struct {
	once sync.Once
	env  *envtest.Environment
	out  *Env
	err  error
}

// Setup 返回共用环境，第一次调用时启动。-short 或没有 envtest 资产时跳过（MATR_REQUIRE_ENVTEST=1 时改为失败）。
// 包的 TestMain 在 m.Run 之后调用 Stop。
func Setup(t *testing.T) *Env {
	t.Helper()
	if testing.Short() {
		t.Skip("-short：跳过 envtest")
	}
	assets := envtestutil.Assets(t)
	shared.once.Do(func() {
		shared.env = &envtest.Environment{BinaryAssetsDirectory: assets}
		cfg, err := shared.env.Start()
		if err != nil {
			shared.err = fmt.Errorf("start envtest: %w", err)
			shared.env = nil
			return
		}
		shared.out, shared.err = setup(shared.env, cfg)
	})
	if shared.err != nil {
		t.Fatal(shared.err)
	}
	return shared.out
}

// Stop 停掉共用环境（没启动过时什么也不做）。
func Stop() {
	if shared.env != nil {
		_ = shared.env.Stop()
	}
}

// User 返回以客户端证书认证为 name（属于 groups）的客户端：测试里代替成员集群上的普通用户（例如有命名空间里
// rolebindings 增删改权限的项目管理员），不经 impersonation。
func (e *Env) User(t *testing.T, name string, groups ...string) client.Client {
	t.Helper()
	u, err := shared.env.AddUser(envtest.User{Name: name, Groups: groups}, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.New(u.Config(), client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// ServiceAccountUser 返回 ServiceAccount 的用户名 system:serviceaccount:<命名空间>:<名字>。
func ServiceAccountUser(ns, name string) string { return "system:serviceaccount:" + ns + ":" + name }

func setup(env *envtest.Environment, cfg *rest.Config) (*Env, error) {
	ctx := context.Background()
	admin, err := client.New(cfg, client.Options{})
	if err != nil {
		return nil, err
	}
	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	objs := []client.Object{
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: names.SystemNamespace}},
		&rbacv1.ClusterRole{
			ObjectMeta: metav1.ObjectMeta{Name: names.RoleTenantCeilingBuiltin, Labels: map[string]string{names.LabelTenantCeiling: "true"}},
			Rules:      ceiling.TenantCeilingRules(),
		},
		&rbacv1.ClusterRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "matr:applier-tenant"},
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: names.RoleTenantCeilingBuiltin},
			Subjects:   []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Namespace: names.SystemNamespace, Name: names.ServiceAccountApplierTenant}},
		},
		&rbacv1.ClusterRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "matr:applier-system"},
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: names.ClusterAdmin},
			Subjects:   []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Namespace: names.SystemNamespace, Name: names.ServiceAccountApplierSystem}},
		},
	}
	for _, o := range objs {
		if err := admin.Create(ctx, o); err != nil && !apierrors.IsAlreadyExists(err) {
			return nil, err
		}
	}
	saGroups := []string{"system:serviceaccounts", "system:serviceaccounts:" + names.SystemNamespace, "system:authenticated"}
	clientFor := func(sa string) (client.Client, error) {
		u, err := env.AddUser(envtest.User{Name: ServiceAccountUser(names.SystemNamespace, sa), Groups: saGroups}, nil)
		if err != nil {
			return nil, err
		}
		return client.New(u.Config(), client.Options{})
	}
	system, err := clientFor(names.ServiceAccountApplierSystem)
	if err != nil {
		return nil, err
	}
	tenant, err := clientFor(names.ServiceAccountApplierTenant)
	if err != nil {
		return nil, err
	}
	// 授权器经 informer 看到新绑定要一点时间：等到租户身份能列命名空间。
	err = wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 30*time.Second, true, func(ctx context.Context) (bool, error) {
		var l corev1.NamespaceList
		err := tenant.List(ctx, &l)
		if apierrors.IsForbidden(err) {
			return false, nil
		}
		return err == nil, err
	})
	if err != nil {
		return nil, fmt.Errorf("tenant applier never became authorized: %w", err)
	}
	return &Env{Config: cfg, Admin: admin, Kube: kube, System: system, Tenant: tenant}, nil
}
