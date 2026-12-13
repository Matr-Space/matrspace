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

package helmx_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"helm.sh/helm/v4/pkg/chart/common"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	rcommon "helm.sh/helm/v4/pkg/release/common"
	release "helm.sh/helm/v4/pkg/release/v1"
	"helm.sh/helm/v4/pkg/storage"
	"helm.sh/helm/v4/pkg/storage/driver"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"matrspace.com/matrspace/internal/delivery/helmx"
	"matrspace.com/matrspace/internal/envtestutil"
)

func crdYAML(plural string, versions ...string) string {
	var b strings.Builder
	b.WriteString("apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata:\n  name: " + plural + ".helmx.matrspace.com\n")
	b.WriteString("spec:\n  group: helmx.matrspace.com\n  scope: Namespaced\n")
	b.WriteString("  names: {kind: K" + plural + ", plural: " + plural + "}\n  versions:\n")
	for i, v := range versions {
		storage := "false"
		if i == len(versions)-1 {
			storage = "true"
		}
		b.WriteString("  - name: " + v + "\n    served: true\n    storage: " + storage + "\n")
		b.WriteString("    schema: {openAPIV3Schema: {type: object, x-kubernetes-preserve-unknown-fields: true}}\n")
	}
	return b.String()
}

func toU(t *testing.T, y string) *unstructured.Unstructured {
	t.Helper()
	var m map[string]any
	if err := utilyaml.Unmarshal([]byte(y), &m); err != nil {
		t.Fatal(err)
	}
	return &unstructured.Unstructured{Object: m}
}

func getCRD(ctx context.Context, t *testing.T, c client.Client, name string) *unstructured.Unstructured {
	t.Helper()
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(helmx.CRDGVK)
	if err := c.Get(ctx, types.NamespacedName{Name: name}, u); err != nil {
		t.Fatalf("get CRD %s: %v", name, err)
	}
	return u
}

func versionsOf(u *unstructured.Unstructured) []string {
	vs, _, _ := unstructured.NestedSlice(u.Object, "spec", "versions")
	var out []string
	for _, v := range vs {
		out = append(out, v.(map[string]any)["name"].(string))
	}
	return out
}

// TestHelmxEnvtest 核对 bootstrap（matrctl hub extension install）直接用到的几个函数：ApplyCRDs 的标签、注解、
// 字段管理者与“全有或全无”的检查，EnsureNamespace 与 MarkUninstalled 对别人的对象不动，以及不带归属标签的
// 安装（决定 XK11）。
func TestHelmxEnvtest(t *testing.T) {
	envtestutil.Assets(t)
	env := &envtest.Environment{}
	cfg, err := env.Start()
	if err != nil {
		t.Fatalf("start envtest: %v", err)
	}
	t.Cleanup(func() { _ = env.Stop() })
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	c, err := client.New(cfg, client.Options{Scheme: scheme.Scheme})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("ApplyCRDs", func(t *testing.T) {
		if err := helmx.ApplyCRDs(ctx, c, "obs", []*unstructured.Unstructured{toU(t, crdYAML("alphas", "v1")), toU(t, crdYAML("betas", "v1alpha1"))}); err != nil {
			t.Fatal(err)
		}
		a := getCRD(ctx, t, c, "alphas.helmx.matrspace.com")
		if a.GetLabels()[helmx.LabelExtensionName] != "obs" || a.GetAnnotations()[helmx.AnnotationInstallationUID] != "stage1:obs" {
			t.Fatalf("CRD metadata = %v %v", a.GetLabels(), a.GetAnnotations())
		}
		found := false
		for _, m := range a.GetManagedFields() {
			found = found || (m.Manager == helmx.FieldManagerExtension && m.Operation == metav1.ManagedFieldsOperationApply)
		}
		if !found {
			t.Fatalf("CRD is not managed by %s", helmx.FieldManagerExtension)
		}

		// 第二个 CRD 去掉了存储中的 v1alpha1：两个都不写，第一个的新版本 v2 不出现。
		err := helmx.ApplyCRDs(ctx, c, "obs", []*unstructured.Unstructured{toU(t, crdYAML("alphas", "v1", "v2")), toU(t, crdYAML("betas", "v1"))})
		if helmx.ReasonOf(err) != helmx.ReasonCRDStoredVersionRemoved || !strings.Contains(err.Error(), "v1alpha1") {
			t.Fatalf("stored version removal = %v", err)
		}
		if vs := versionsOf(getCRD(ctx, t, c, "alphas.helmx.matrspace.com")); len(vs) != 1 {
			t.Fatalf("first CRD was written despite the failed check: %v", vs)
		}
		// 新增版本、保留存储中的版本：允许。
		if err := helmx.ApplyCRDs(ctx, c, "obs", []*unstructured.Unstructured{toU(t, crdYAML("betas", "v1alpha1", "v1"))}); err != nil {
			t.Fatalf("adding a version: %v", err)
		}

		// 别的扩展的 CRD 不改写。
		if err := helmx.ApplyCRDs(ctx, c, "gpu", []*unstructured.Unstructured{toU(t, crdYAML("alphas", "v1"))}); helmx.ReasonOf(err) != helmx.ReasonCRDConflict {
			t.Fatalf("CRD of another extension = %v", err)
		}
		// 管理员手装、没有 installation-uid 的 CRD 被接管。
		gammas := toU(t, crdYAML("gammas", "v1"))
		if err := c.Create(ctx, gammas); err != nil {
			t.Fatal(err)
		}
		if err := helmx.ApplyCRDs(ctx, c, "gpu", []*unstructured.Unstructured{toU(t, crdYAML("gammas", "v1"))}); err != nil {
			t.Fatalf("adopting an unannotated CRD: %v", err)
		}
		if g := getCRD(ctx, t, c, "gammas.helmx.matrspace.com"); g.GetAnnotations()[helmx.AnnotationInstallationUID] != "stage1:gpu" {
			t.Fatalf("adopted CRD annotations = %v", g.GetAnnotations())
		}
		// 内核 API 组的 CRD（controller-manager 装的，没有 installation-uid）不被接管；还不存在的内核组 CRD 也不建。
		kernel := toU(t, strings.ReplaceAll(crdYAML("widgets", "v1alpha1"), "helmx.matrspace.com", "delivery.matrspace.com"))
		if err := c.Create(ctx, kernel); err != nil {
			t.Fatal(err)
		}
		replacement := toU(t, strings.ReplaceAll(crdYAML("widgets", "v1alpha1", "v1"), "helmx.matrspace.com", "delivery.matrspace.com"))
		if err := helmx.ApplyCRDs(ctx, c, "gpu", []*unstructured.Unstructured{replacement}); helmx.ReasonOf(err) != helmx.ReasonCRDConflict {
			t.Fatalf("kernel CRD replacement = %v", err)
		}
		if k := getCRD(ctx, t, c, "widgets.delivery.matrspace.com"); len(versionsOf(k)) != 1 || k.GetAnnotations()[helmx.AnnotationInstallationUID] != "" {
			t.Fatalf("kernel CRD changed: versions %v annotations %v", versionsOf(k), k.GetAnnotations())
		}
		future := toU(t, strings.ReplaceAll(crdYAML("gadgets", "v1alpha1"), "helmx.matrspace.com", "iam.matrspace.com"))
		if err := helmx.ApplyCRDs(ctx, c, "gpu", []*unstructured.Unstructured{toU(t, crdYAML("deltas", "v1")), future}); helmx.ReasonOf(err) != helmx.ReasonCRDConflict {
			t.Fatalf("new CRD in a kernel group = %v", err)
		}
		for _, name := range []string{"gadgets.iam.matrspace.com", "deltas.helmx.matrspace.com"} {
			u := &unstructured.Unstructured{}
			u.SetGroupVersionKind(helmx.CRDGVK)
			if err := c.Get(ctx, types.NamespacedName{Name: name}, u); !apierrors.IsNotFound(err) {
				t.Fatalf("%s was created although the batch was refused: %v", name, err)
			}
		}

		bad := toU(t, "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n")
		if err := helmx.ApplyCRDs(ctx, c, "gpu", []*unstructured.Unstructured{bad}); helmx.ReasonOf(err) != helmx.ReasonChartInvalid {
			t.Fatalf("non-CRD input = %v", err)
		}
	})

	t.Run("namespaces", func(t *testing.T) {
		r := helmx.Release{Extension: "obs", Name: "obs", Namespace: "matr-ext-obs"}
		if err := helmx.EnsureNamespace(ctx, c, r, nil); err != nil {
			t.Fatal(err)
		}
		var ns corev1.Namespace
		if err := c.Get(ctx, types.NamespacedName{Name: r.Namespace}, &ns); err != nil {
			t.Fatal(err)
		}
		if ns.Labels["pod-security.kubernetes.io/enforce"] != helmx.DefaultPodSecurity || ns.Labels[helmx.LabelExtensionName] != "obs" {
			t.Fatalf("namespace labels = %v", ns.Labels)
		}
		// 管理员在命名空间里放的同名 Secret（没有扩展标签）不被删除。
		admin := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: r.Namespace, Name: helmx.RegistryPullSecretName}}
		if err := c.Create(ctx, admin); err != nil {
			t.Fatal(err)
		}
		if err := helmx.MarkUninstalled(ctx, c, r); err != nil {
			t.Fatal(err)
		}
		if err := c.Get(ctx, client.ObjectKeyFromObject(admin), admin); err != nil {
			t.Fatalf("an unlabelled secret was deleted: %v", err)
		}
		if err := c.Get(ctx, types.NamespacedName{Name: r.Namespace}, &ns); err != nil || ns.Labels[helmx.LabelExtensionState] != helmx.StateUninstalled {
			t.Fatalf("namespace after MarkUninstalled = %v, %v", ns.Labels, err)
		}
		// 不属于本扩展的命名空间不打标签。
		foreign := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "matr-ext-foreign"}}
		if err := c.Create(ctx, foreign); err != nil {
			t.Fatal(err)
		}
		if err := helmx.MarkUninstalled(ctx, c, helmx.Release{Extension: "foreign", Name: "foreign", Namespace: "matr-ext-foreign"}); err != nil {
			t.Fatal(err)
		}
		if err := c.Get(ctx, client.ObjectKeyFromObject(foreign), foreign); err != nil || len(foreign.Labels) > 1 {
			t.Fatalf("foreign namespace labels = %v, %v", foreign.Labels, err)
		}
		if err := helmx.MarkUninstalled(ctx, c, helmx.Release{Extension: "gone", Name: "gone", Namespace: "matr-ext-gone"}); err != nil {
			t.Fatalf("missing namespace: %v", err)
		}
		if err := helmx.EnsureNamespace(ctx, c, helmx.Release{Extension: "obs", Name: "obs", Namespace: "kube-system"}, nil); err == nil {
			t.Fatal("EnsureNamespace wrote kube-system")
		}
	})

	t.Run("bootstrap install without owner label", func(t *testing.T) {
		r := helmx.Release{Extension: "boot", Name: "boot", Namespace: "matr-ext-boot", PodSecurity: helmx.PodSecurityRestricted}
		o := helmx.Options{
			Config:            func(context.Context) (*rest.Config, error) { return cfg, nil },
			RollbackOnFailure: true,
			Timeout:           time.Minute,
		}
		if err := helmx.EnsureNamespace(ctx, c, r, nil); err != nil {
			t.Fatal(err)
		}
		ch := &chart.Chart{
			Metadata: &chart.Metadata{APIVersion: chart.APIVersionV2, Name: "boot", Version: "1.0.0"},
			Values:   map[string]any{"greeting": "hi"},
			Templates: []*common.File{{Name: "templates/cm.yaml", Data: []byte(
				"apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: boot\ndata:\n  greeting: {{ .Values.greeting | quote }}\n  registry: {{ .Values.matrspace.imageRegistry | quote }}\n")}},
		}
		vals, err := helmx.WithPlatformValues(map[string]any{"greeting": "hello"}, helmx.PlatformValues("boot", helmx.ClusterFacts{Type: helmx.ClusterTypeHub}, "", false, helmx.PodSecurityRestricted))
		if err != nil {
			t.Fatal(err)
		}
		if act, _, err := helmx.Plan(ctx, r, o); err != nil || act != helmx.ActionInstall {
			t.Fatalf("plan = %s, %v", act, err)
		}
		res, err := helmx.InstallOrUpgrade(ctx, r, ch, vals, o)
		if err != nil || res.Action != helmx.ActionInstall || res.Revision != 1 {
			t.Fatalf("install = %+v, %v", res, err)
		}
		var cm corev1.ConfigMap
		if err := c.Get(ctx, types.NamespacedName{Namespace: r.Namespace, Name: "boot"}, &cm); err != nil {
			t.Fatal(err)
		}
		if cm.Data["greeting"] != "hello" || cm.Labels[helmx.LabelExtensionName] != "boot" {
			t.Fatalf("configmap = %v %v", cm.Data, cm.Labels)
		}
		if _, ok := cm.Labels[helmx.LabelOwner]; ok {
			t.Fatalf("bootstrap object carries %s (XK11): %v", helmx.LabelOwner, cm.Labels)
		}
		// 重跑是幂等的升级（install.sh 靠重跑升级 bootstrap 行）。
		res, err = helmx.InstallOrUpgrade(ctx, r, ch, vals, o)
		if err != nil || res.Action != helmx.ActionUpgrade || res.Revision != 2 {
			t.Fatalf("rerun = %+v, %v", res, err)
		}
		last, err := helmx.Latest(ctx, r, o)
		if err != nil || last == nil || last.Labels[helmx.LabelExtensionName] != "boot" || last.Labels[helmx.LabelBundleDeployment] != "" {
			t.Fatalf("release labels = %+v, %v", last, err)
		}
		if err := helmx.Uninstall(ctx, r, o); err != nil {
			t.Fatal(err)
		}
		if err := c.Get(ctx, types.NamespacedName{Namespace: r.Namespace, Name: "boot"}, &cm); !apierrors.IsNotFound(err) {
			t.Fatalf("configmap after uninstall: %v", err)
		}
		if last, err := helmx.Latest(ctx, r, o); err != nil || last != nil {
			t.Fatalf("release after uninstall = %+v, %v", last, err)
		}
		if err := helmx.Uninstall(ctx, r, o); err != nil {
			t.Fatalf("uninstalling a missing release: %v", err)
		}
		if _, err := helmx.Reapply(ctx, r, res.Record, o); helmx.ReasonOf(err) != helmx.ReasonHelmFailed {
			t.Fatalf("reapply without a release = %v", err)
		}
		if _, err := helmx.Reapply(ctx, r, "", o); err == nil {
			t.Fatal("reapply without the digest of the deployed record ran")
		}
	})

	t.Run("records, ownership and reapply with a subchart", func(t *testing.T) {
		r := helmx.Release{Extension: "sub", Name: "sub-cluster", Namespace: "matr-ext-sub"}
		o := helmx.Options{
			Config:  func(context.Context) (*rest.Config, error) { return cfg, nil },
			OwnerBD: "component.sub",
			Timeout: time.Minute,
		}
		if err := helmx.EnsureNamespace(ctx, c, r, nil); err != nil {
			t.Fatal(err)
		}
		child := &chart.Chart{
			Metadata:  &chart.Metadata{APIVersion: chart.APIVersionV2, Name: "child", Version: "1.0.0"},
			Templates: []*common.File{{Name: "templates/cm.yaml", Data: []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: child\n")}},
		}
		parent := &chart.Chart{
			Metadata:  &chart.Metadata{APIVersion: chart.APIVersionV2, Name: "sub", Version: "1.0.0"},
			Templates: []*common.File{{Name: "templates/cm.yaml", Data: []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: parent\n")}},
		}
		parent.AddDependency(child)
		vals, err := helmx.WithPlatformValues(nil, helmx.PlatformValues("sub", helmx.ClusterFacts{Type: helmx.ClusterTypeManaged}, "", false, ""))
		if err != nil {
			t.Fatal(err)
		}
		installed, err := helmx.InstallOrUpgrade(ctx, r, parent, vals, o)
		if err != nil {
			t.Fatal(err)
		}
		trusted, err := helmx.RecordDigests(ctx, r, o)
		if err != nil || len(trusted) != 1 {
			t.Fatalf("record digests = %v, %v", trusted, err)
		}
		// Result.Record 取自 Helm 交回的记录（内存里的对象，带着子 chart），与存进 Secret 再读出来的那条摘要相同
		// （复核修正 S13：调用方据此确认部署着的正是自己写下的那一版）。
		if recs, err := helmx.ReadRecords(ctx, r, o); err != nil || installed.Record == "" || recs.Latest == nil ||
			recs.Latest.Digest != installed.Record || recs.Latest.Version != 1 || !recs.Latest.Deployed() || !slices.Equal(recs.Digests, trusted) {
			t.Fatalf("records after install = %+v, %v (result record %q)", recs, err, installed.Record)
		}
		o.TrustedRecords = trusted
		exists := func(name string) bool {
			t.Helper()
			err := c.Get(ctx, types.NamespacedName{Namespace: r.Namespace, Name: name}, &corev1.ConfigMap{})
			if err != nil && !apierrors.IsNotFound(err) {
				t.Fatal(err)
			}
			return err == nil
		}
		if !exists("parent") || !exists("child") {
			t.Fatal("install did not create the parent and subchart objects")
		}
		// Helm 存记录时不存子 chart：这正是 Reapply 不按记录里的 chart 重新渲染的原因。
		if l, err := helmx.Latest(ctx, r, o); err != nil || len(l.Chart.Dependencies()) != 0 {
			t.Logf("note: the stored chart now keeps %d dependencies (%v); Reapply does not depend on it", len(l.Chart.Dependencies()), err)
		}

		// 漂移纠正：按记录里的 chart 重新渲染会丢掉 child；Reapply 用记录里的清单，两个都补回来。
		for _, n := range []string{"parent", "child"} {
			if err := c.Delete(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: r.Namespace, Name: n}}); err != nil {
				t.Fatal(err)
			}
		}
		res, err := helmx.Reapply(ctx, r, installed.Record, o)
		if err != nil || res.Action != helmx.ActionReapply || res.Revision != 2 || res.Record != installed.Record {
			t.Fatalf("reapply = %+v, %v (want the content of %s)", res, err, installed.Record)
		}
		if !exists("parent") || !exists("child") {
			t.Fatal("reapply did not re-create the parent and subchart objects")
		}
		after, err := helmx.RecordDigests(ctx, r, o)
		if err != nil || !slices.Equal(after, trusted) {
			t.Fatalf("a re-applied revision has new content: %v, %v (want %v)", after, err, trusted)
		}

		// 归属：别的 BundleDeployment 名不能升级、纠正或卸载它。
		other := o
		other.OwnerBD = "component.other"
		if _, _, err := helmx.Plan(ctx, r, other); helmx.ReasonOf(err) != helmx.ReasonReleaseNotOwned {
			t.Fatalf("plan for another owner = %v", err)
		}
		if err := helmx.Uninstall(ctx, r, other); helmx.ReasonOf(err) != helmx.ReasonReleaseNotOwned {
			t.Fatalf("uninstall for another owner = %v", err)
		}

		// 输入变了的升级：Result.Record 是新的内容，读回的最新一条就是它。
		cs := kubernetes.NewForConfigOrDie(cfg)
		st := storage.Init(driver.NewSecrets(cs.CoreV1().Secrets(r.Namespace)))
		vals2, err := helmx.WithPlatformValues(map[string]any{"edition": "2"}, helmx.PlatformValues("sub", helmx.ClusterFacts{Type: helmx.ClusterTypeManaged}, "", false, ""))
		if err != nil {
			t.Fatal(err)
		}
		upgraded, err := helmx.InstallOrUpgrade(ctx, r, parent, vals2, o)
		if err != nil || upgraded.Revision != 3 || upgraded.Record == "" || upgraded.Record == installed.Record {
			t.Fatalf("upgrade = %+v, %v", upgraded, err)
		}
		recs, err := helmx.ReadRecords(ctx, r, o)
		if err != nil || recs.Latest == nil || recs.Latest.Digest != upgraded.Record || recs.Latest.Version != 3 || len(recs.Digests) != 2 {
			t.Fatalf("records after upgrade = %+v, %v", recs, err)
		}
		o.TrustedRecords = recs.Digests
		// 有人把第 1 版（更早的内容）复制成 deployed 的第 4 版（复核 S13）：每条记录都还是调用方写过的内容，
		// Plan 照常（升级回当前输入正是恢复的办法），Reapply 却不能把它当作部署着的那一版再应用。
		old1, err := st.Get(r.Name, 1)
		if err != nil {
			t.Fatal(err)
		}
		copied := old1.(*release.Release)
		copied.Version = 4
		copied.Info = &release.Info{Status: rcommon.StatusDeployed}
		if err := st.Create(copied); err != nil {
			t.Fatal(err)
		}
		if act, _, err := helmx.Plan(ctx, r, o); err != nil || act != helmx.ActionUpgrade {
			t.Fatalf("plan over a copied older record = %s, %v (the upgrade back to the current inputs must stay possible)", act, err)
		}
		if res, err := helmx.Reapply(ctx, r, upgraded.Record, o); helmx.ReasonOf(err) != helmx.ReasonReleaseRecordChanged || res.Action != "" ||
			!strings.Contains(err.Error(), "revision 4") {
			t.Fatalf("reapply over a copied older record = %+v, %v", res, err)
		}
		if l, err := helmx.Latest(ctx, r, o); err != nil || l.Version != 4 {
			t.Fatalf("reapply over a copied older record wrote a record: %+v, %v", l, err)
		}
		if _, err := st.Delete(r.Name, 4); err != nil {
			t.Fatal(err)
		}

		// 复核 S13 的复核：Helm 的回滚按 Secret 名读目标，名字与记录里的版本号之间没有约束。把部署着的第 3 版
		// 复制到 .v3-copy（解出来仍是第 3 版），再把 .v3 改写成第 2 版（更早的内容），有一轮再删掉 .v2、让版本号
		// 不重复：按标签列出来的最新一条仍是平台最后部署的那一版，每条都是平台写过的内容。Plan、InstallOrUpgrade、
		// Reapply、Uninstall 都要在动手之前停下；没有 TrustedRecords 时 Reapply 也要停下（它交给 Helm 之前按
		// Helm 读的方式再读一次回滚目标与当前一版）。
		drv := driver.NewSecrets(cs.CoreV1().Secrets(r.Namespace))
		key := func(v int) string { return fmt.Sprintf("sh.helm.release.v1.%s.v%d", r.Name, v) }
		byKey := func(v int) *release.Release {
			t.Helper()
			got, err := st.Get(r.Name, v)
			if err != nil {
				t.Fatal(err)
			}
			return got.(*release.Release)
		}
		rev2, rev3 := byKey(2), byKey(3)
		for _, dropOlder := range []bool{false, true} {
			if err := drv.Create(key(3)+"-copy", rev3); err != nil {
				t.Fatal(err)
			}
			if err := drv.Update(key(3), rev2); err != nil {
				t.Fatal(err)
			}
			if dropOlder {
				if _, err := drv.Delete(key(2)); err != nil {
					t.Fatal(err)
				}
			}
			if l, err := helmx.Latest(ctx, r, o); err != nil || l.Version != 3 {
				t.Fatalf("dropOlder=%v: latest listed record = %+v, %v", dropOlder, l, err)
			} else if d, err := helmx.RecordDigest(l); err != nil || d != upgraded.Record {
				t.Fatalf("dropOlder=%v: the latest listed record is not the deployed content (%s, %v): the scenario does not reproduce the review", dropOlder, d, err)
			}
			if _, _, err := helmx.Plan(ctx, r, o); helmx.ReasonOf(err) != helmx.ReasonReleaseRecordChanged {
				t.Fatalf("dropOlder=%v: plan with a renamed record = %v", dropOlder, err)
			}
			if res, err := helmx.InstallOrUpgrade(ctx, r, parent, vals2, o); helmx.ReasonOf(err) != helmx.ReasonReleaseRecordChanged || res.Action != "" {
				t.Fatalf("dropOlder=%v: upgrade with a renamed record = %+v, %v", dropOlder, res, err)
			}
			if res, err := helmx.Reapply(ctx, r, upgraded.Record, o); helmx.ReasonOf(err) != helmx.ReasonReleaseRecordChanged || res.Action != "" {
				t.Fatalf("dropOlder=%v: reapply with a renamed record = %+v, %v", dropOlder, res, err)
			}
			untrusted := o
			untrusted.TrustedRecords = nil
			if res, err := helmx.Reapply(ctx, r, upgraded.Record, untrusted); helmx.ReasonOf(err) != helmx.ReasonReleaseRecordChanged || res.Action != "" ||
				!strings.Contains(err.Error(), "would roll back to") {
				t.Fatalf("dropOlder=%v: reapply without trusted records over a renamed record = %+v, %v", dropOlder, res, err)
			}
			if err := helmx.Uninstall(ctx, r, o); helmx.ReasonOf(err) != helmx.ReasonReleaseRecordChanged {
				t.Fatalf("dropOlder=%v: uninstall with a renamed record = %v", dropOlder, err)
			}
			if _, err := cs.CoreV1().Secrets(r.Namespace).Get(ctx, key(4), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
				t.Fatalf("dropOlder=%v: a renamed record let Helm write revision 4: %v", dropOlder, err)
			}
			if !exists("parent") || !exists("child") {
				t.Fatalf("dropOlder=%v: a renamed record let Helm delete objects", dropOlder)
			}
			// 清理之后一切照常。
			if _, err := drv.Delete(key(3) + "-copy"); err != nil {
				t.Fatal(err)
			}
			if err := drv.Update(key(3), rev3); err != nil {
				t.Fatal(err)
			}
			if dropOlder {
				if err := drv.Create(key(2), rev2); err != nil {
					t.Fatal(err)
				}
			}
			if act, _, err := helmx.Plan(ctx, r, o); err != nil || act != helmx.ActionUpgrade {
				t.Fatalf("dropOlder=%v: plan after the records were restored = %s, %v", dropOlder, act, err)
			}
		}

		// 有人改写了一条记录：Plan、InstallOrUpgrade、Reapply、Uninstall 都在动手之前停下。
		last, err := st.Last(r.Name)
		if err != nil {
			t.Fatal(err)
		}
		lr := last.(*release.Release)
		orig := lr.Manifest
		lr.Manifest += "---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: smuggled\n  namespace: matr-ext-sub\n"
		if err := st.Update(lr); err != nil {
			t.Fatal(err)
		}
		if _, _, err := helmx.Plan(ctx, r, o); helmx.ReasonOf(err) != helmx.ReasonReleaseRecordChanged {
			t.Fatalf("plan with an edited record = %v", err)
		}
		if res, err := helmx.InstallOrUpgrade(ctx, r, parent, vals, o); helmx.ReasonOf(err) != helmx.ReasonReleaseRecordChanged || res.Action != "" {
			t.Fatalf("upgrade with an edited record = %+v, %v", res, err)
		}
		if res, err := helmx.Reapply(ctx, r, upgraded.Record, o); helmx.ReasonOf(err) != helmx.ReasonReleaseRecordChanged || res.Action != "" {
			t.Fatalf("reapply with an edited record = %+v, %v", res, err)
		}
		if err := helmx.Uninstall(ctx, r, o); helmx.ReasonOf(err) != helmx.ReasonReleaseRecordChanged {
			t.Fatalf("uninstall with an edited record = %v", err)
		}
		if exists("smuggled") || !exists("parent") {
			t.Fatal("an edited record let Helm act")
		}
		lr.Manifest = orig
		if err := st.Update(lr); err != nil {
			t.Fatal(err)
		}
		if err := helmx.Uninstall(ctx, r, o); err != nil {
			t.Fatalf("uninstall after the record was restored: %v", err)
		}
		if exists("parent") || exists("child") {
			t.Fatal("uninstall left objects behind")
		}
	})

	// 复核 S13 的复核：checkRecords 只在动作开始之前核对一次。升级失败（或被取消）时 Helm 在等待之后才列历史、
	// 按 Secret 名读回滚目标，再按它建对象。测试在 Helm 正要应用会失败的对象的那一刻（传输层里，确定地）塞进
	// 一条版本号更大、状态 superseded 的记录，清单里带一个 smuggled 对象：Helm 的失败回滚会选它作目标。核对
	// 记录时（TrustedRecords 非空）recordGuard 挡住这次读，动作报 ReleaseRecordChanged，smuggled 不出现，
	// Result.Written 只有 Helm 自己写下的；不核对时（bootstrap 的路径）回滚照样按它建对象，说明这正是要挡的。
	t.Run("records written during an action", func(t *testing.T) {
		cs := kubernetes.NewForConfigOrDie(cfg)
		good := &chart.Chart{
			Metadata:  &chart.Metadata{APIVersion: chart.APIVersionV2, Name: "race", Version: "1.0.0"},
			Templates: []*common.File{{Name: "templates/cm.yaml", Data: []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: race\n")}},
		}
		bad := &chart.Chart{
			Metadata: &chart.Metadata{APIVersion: chart.APIVersionV2, Name: "race", Version: "1.0.1"},
			Templates: []*common.File{
				{Name: "templates/cm.yaml", Data: []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: race\n")},
				// 数据键不合法，apiserver 拒绝：升级在应用这一步失败，随后回滚。
				{Name: "templates/bad.yaml", Data: []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: race-bad\ndata:\n  bad/key: x\n")},
			},
		}
		vals, err := helmx.WithPlatformValues(nil, helmx.PlatformValues("race", helmx.ClusterFacts{Type: helmx.ClusterTypeManaged}, "", false, ""))
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			ext   string
			check bool
		}{{"race", true}, {"race-unchecked", false}} {
			r := helmx.Release{Extension: tc.ext, Name: tc.ext + "-cluster", Namespace: "matr-ext-" + tc.ext}
			drv := driver.NewSecrets(cs.CoreV1().Secrets(r.Namespace))
			var (
				mu    sync.Mutex
				plant func()
			)
			// Helm 以 server-side apply（PATCH）应用 race-bad 的那一刻执行 plant（只一次）：这时第 2 版（pending-upgrade）
			// 已经写下（之前对 race-bad 的 GET 是写记录之前的冲突检查，不算）。
			hooked := rest.CopyConfig(cfg)
			hooked.Wrap(func(rt http.RoundTripper) http.RoundTripper {
				return roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					if req.Method == http.MethodPatch && strings.HasSuffix(req.URL.Path, "/configmaps/race-bad") {
						mu.Lock()
						f := plant
						plant = nil
						mu.Unlock()
						if f != nil {
							f()
						}
					}
					return rt.RoundTrip(req)
				})
			})
			o := helmx.Options{
				Config:            func(context.Context) (*rest.Config, error) { return hooked, nil },
				OwnerBD:           "component." + tc.ext,
				RollbackOnFailure: true,
				Timeout:           time.Minute,
			}
			if err := helmx.EnsureNamespace(ctx, c, r, nil); err != nil {
				t.Fatal(err)
			}
			installed, err := helmx.InstallOrUpgrade(ctx, r, good, vals, o)
			if err != nil {
				t.Fatalf("%s: install = %v", tc.ext, err)
			}
			if tc.check {
				o.TrustedRecords = []string{installed.Record}
			}
			st := storage.Init(drv)
			rev1, err := st.Get(r.Name, 1)
			if err != nil {
				t.Fatal(err)
			}
			evil := *rev1.(*release.Release)
			evil.Version = 7
			evil.Info = &release.Info{Status: rcommon.StatusSuperseded}
			evil.Manifest += "---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: smuggled\n  namespace: " + r.Namespace + "\n"
			planted := false
			mu.Lock()
			plant = func() {
				if err := drv.Create(fmt.Sprintf("sh.helm.release.v1.%s.v7", r.Name), &evil); err != nil {
					t.Errorf("%s: plant revision 7: %v", tc.ext, err)
				}
				planted = true
			}
			mu.Unlock()
			res, err := helmx.InstallOrUpgrade(ctx, r, bad, vals, o)
			if !planted {
				t.Fatalf("%s: the upgrade never applied race-bad (%+v, %v): the test hook did not run", tc.ext, res, err)
			}
			smuggled := c.Get(ctx, types.NamespacedName{Namespace: r.Namespace, Name: "smuggled"}, &corev1.ConfigMap{})
			if !tc.check {
				// 不核对：Helm 的失败回滚以第 7 版为目标，按它建了 smuggled。
				if smuggled != nil || helmx.ReasonOf(err) != helmx.ReasonRolledBack {
					t.Fatalf("%s: without trusted records the rollback was expected to act on the planted record (smuggled: %v; upgrade: %v); "+
						"if Helm no longer does, revisit recordGuard", tc.ext, smuggled, err)
				}
				continue
			}
			if helmx.ReasonOf(err) != helmx.ReasonReleaseRecordChanged || res.Action != helmx.ActionUpgrade {
				t.Fatalf("%s: upgrade with a record planted mid-action = %+v, %v", tc.ext, res, err)
			}
			if !apierrors.IsNotFound(smuggled) {
				t.Fatalf("%s: Helm's rollback acted on the planted record: smuggled %v", tc.ext, smuggled)
			}
			evilDigest, derr := helmx.RecordDigest(&evil)
			if derr != nil {
				t.Fatal(derr)
			}
			// Helm 写下的是失败的第 2 版，以及失败时按原样写回（改状态）的第 1 版。
			rev2, gerr := st.Get(r.Name, 2)
			if gerr != nil {
				t.Fatal(gerr)
			}
			failed, derr := helmx.RecordDigest(rev2.(*release.Release))
			if derr != nil {
				t.Fatal(derr)
			}
			want := []string{failed, installed.Record}
			slices.Sort(want)
			if !slices.Equal(res.Written, want) || slices.Contains(res.Written, evilDigest) {
				t.Fatalf("%s: written = %v, want what Helm wrote %v (never the planted %s)", tc.ext, res.Written, want, evilDigest)
			}
			// 下一次动作：被塞进的记录不在 TrustedRecords ∪ Written 里，动手之前就停下。
			o.TrustedRecords = append(append([]string{}, o.TrustedRecords...), res.Written...)
			if _, _, err := helmx.Plan(ctx, r, o); helmx.ReasonOf(err) != helmx.ReasonReleaseRecordChanged || !strings.Contains(err.Error(), "7") {
				t.Fatalf("%s: plan after the planted record = %v", tc.ext, err)
			}
		}
	})
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
