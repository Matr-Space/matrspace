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

package applytest

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	"matrspace.com/matrspace/internal/envtestutil"
	"matrspace.com/matrspace/internal/rbac/names"
)

// 护栏的名字，与 internal/delivery/render/system 的 Guard* 常量相同（agent 的包与它们的测试都不能引用 render，
// 决定 XK16）。
const (
	guardTenantNamespaces = "matr-guard-tenant-namespaces"
	guardTenantBindings   = "matr-guard-tenant-bindings"
	guardTenantRoles      = "matr-guard-tenant-roles"
	guardManagedObjects   = "matr-guard-managed-objects"
)

// goldenGuards 读 internal/delivery/render/system/testdata/<file> 里名为 section 的一节：系统渲染器的实际输出，
// 由那里的 TestRenderGolden 保证与渲染器一致。agent 的包不能引用渲染器（决定 XK16），所以经黄金文件取。
func goldenGuards(t *testing.T, file, section string) []*unstructured.Unstructured {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(envtestutil.RootDir(t), "internal", "delivery", "render", "system", "testdata", file))
	if err != nil {
		t.Fatal(err)
	}
	var body []byte
	in := false
	for line := range bytes.Lines(raw) {
		if h, ok := bytes.CutPrefix(line, []byte("# ---- ")); ok {
			name, _, _ := strings.Cut(strings.TrimSpace(string(h)), " (")
			in = name == section
			continue
		}
		if in {
			body = append(body, line...)
		}
	}
	var out []*unstructured.Unstructured
	for doc := range strings.SplitSeq(string(body), "---\n") {
		if strings.TrimSpace(doc) == "" {
			continue
		}
		var m map[string]any
		if err := yaml.Unmarshal([]byte(doc), &m); err != nil {
			t.Fatalf("%s, section %s: %v", file, section, err)
		}
		out = append(out, &unstructured.Unstructured{Object: m})
	}
	if len(out) == 0 {
		t.Fatalf("%s has no objects in section %s", file, section)
	}
	return out
}

// SystemGuards 返回完整档 system.guards 的内容（五条准入策略与各自的绑定），与内容控制器下发到成员集群的相同。
func SystemGuards(t *testing.T) []*unstructured.Unstructured {
	t.Helper()
	return goldenGuards(t, "full.golden.yaml", deliveryv1alpha1.SystemGuards)
}

// HubGuards 返回 hub chart 静态安装、由 render/system 定义的护栏 1（hub 写法，带 tenancy §8.6 alpha.1 的接管
// 条款；system.HubTenantNamespacesGuard，附在 Hub 档黄金文件的末尾一节）。
func HubGuards(t *testing.T) []*unstructured.Unstructured {
	t.Helper()
	return goldenGuards(t, "hub.golden.yaml", "hub chart: "+guardTenantNamespaces)
}

// guardProbe 是一个只会被某条护栏拒绝的试探写入（dry run）。
type guardProbe struct {
	policy string
	try    func(ctx context.Context, env *Env) error
}

var guardProbes = []guardProbe{
	{policy: guardTenantNamespaces, try: func(ctx context.Context, env *Env) error {
		// 租户应用身份在没有归属标签的命名空间里建配额（带 tenant.* 来源标签；配额只有护栏 1 管）。
		return env.Tenant.Create(ctx, &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Namespace: names.SystemNamespace, Name: "probe-guards",
			Labels: map[string]string{deliveryv1alpha1.LabelOwner: "tenant.ws.probe"}}}, client.DryRunAll)
	}},
	{policy: guardTenantBindings, try: func(ctx context.Context, env *Env) error {
		// 绑定不是 matr:role: 开头的角色、主体不是 matr: 开头的组：护栏 1、2 都拒绝，只用来等它们失效。
		return env.Tenant.Create(ctx, &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Namespace: names.SystemNamespace, Name: "probe-guards"},
			RoleRef:  rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: names.RoleTenantCeilingBuiltin},
			Subjects: []rbacv1.Subject{{Kind: rbacv1.GroupKind, APIGroup: rbacv1.GroupName, Name: "probe"}}}, client.DryRunAll)
	}},
	{policy: guardTenantRoles, try: func(ctx context.Context, env *Env) error {
		// 租户应用身份建名字不以 matr:role: 开头的 ClusterRole（带 tenant.roles 标签，护栏 1 放行）。
		return env.Tenant.Create(ctx, &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "probe-guards",
			Labels: map[string]string{deliveryv1alpha1.LabelOwner: deliveryv1alpha1.TenantRoles}}}, client.DryRunAll)
	}},
	{policy: guardManagedObjects, try: func(ctx context.Context, env *Env) error {
		// 管理员（不是平台身份）建带平台归属标签的 ClusterRole。
		return env.Admin.Create(ctx, &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "probe-guards-managed",
			Labels: map[string]string{deliveryv1alpha1.LabelOwner: deliveryv1alpha1.SystemAdmin}}}, client.DryRunAll)
	}},
}

func deniedByPolicy(err error, policy string) bool {
	return err != nil && strings.Contains(err.Error(), "ValidatingAdmissionPolicy '"+policy+"'")
}

// InstallGuards 以管理员身份装上准入策略 objs（ValidatingAdmissionPolicy 与绑定），等其中认得的护栏生效
// （策略经 informer 生效，要一点时间）；测试结束时删掉它们，并等到不再有护栏拒绝试探写入——同一个包的测试共用
// 一个 apiserver，策略留着会拒绝后面测试的写入。
func InstallGuards(t *testing.T, env *Env, objs []*unstructured.Unstructured) {
	t.Helper()
	var policies []string
	for _, o := range objs {
		if o.GetKind() == "ValidatingAdmissionPolicy" {
			policies = append(policies, o.GetName())
		}
	}
	t.Cleanup(func() {
		ctx := context.Background()
		for _, o := range objs {
			_ = client.IgnoreNotFound(env.Admin.Delete(ctx, o.DeepCopy()))
		}
		var last error
		err := wait.PollUntilContextTimeout(ctx, 200*time.Millisecond, 30*time.Second, true, func(ctx context.Context) (bool, error) {
			for _, p := range guardProbes {
				if err := p.try(ctx, env); err != nil && strings.Contains(err.Error(), "ValidatingAdmissionPolicy") {
					last = err
					return false, nil
				}
			}
			return true, nil
		})
		if err != nil {
			t.Errorf("the guards never went away: %v", errors.Join(err, last))
		}
	})
	for _, o := range objs {
		if err := env.Admin.Create(t.Context(), o.DeepCopy()); err != nil {
			t.Fatalf("install %s %s: %v", o.GetKind(), o.GetName(), err)
		}
	}
	for _, p := range guardProbes {
		if !slices.Contains(policies, p.policy) || p.policy == guardTenantBindings {
			continue // 护栏 2 的试探同时会被护栏 1 拒绝，看不出它自己生效没有
		}
		var last error
		err := wait.PollUntilContextTimeout(t.Context(), 200*time.Millisecond, 30*time.Second, true, func(ctx context.Context) (bool, error) {
			last = p.try(ctx, env)
			return deniedByPolicy(last, p.policy), nil
		})
		if err != nil {
			t.Fatalf("%s never took effect: %v", p.policy, errors.Join(err, last))
		}
	}
}
