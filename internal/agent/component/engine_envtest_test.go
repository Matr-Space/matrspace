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

package component_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"helm.sh/helm/v4/pkg/action"
	"helm.sh/helm/v4/pkg/chart/common"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	"helm.sh/helm/v4/pkg/chart/v2/loader"
	"helm.sh/helm/v4/pkg/kube"
	rcommon "helm.sh/helm/v4/pkg/release/common"
	release "helm.sh/helm/v4/pkg/release/v1"
	"helm.sh/helm/v4/pkg/storage"
	"helm.sh/helm/v4/pkg/storage/driver"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	"matrspace.com/matrspace/internal/agent/component"
	"matrspace.com/matrspace/internal/delivery/componentname"
	"matrspace.com/matrspace/internal/delivery/helmx"
	"matrspace.com/matrspace/internal/envtestutil"
)

var (
	engCRDGVK   = schema.GroupVersionKind{Group: "apiextensions.k8s.io", Version: "v1", Kind: "CustomResourceDefinition"}
	engProbeGVK = schema.GroupVersionKind{Group: "e2e.matrspace.com", Version: "v1alpha1", Kind: "Probe"}
)

const engCRDName = "probes.e2e.matrspace.com"

// engProgress 记下 Progress 的调用。
type engProgress struct {
	mu    sync.Mutex
	marks []string
}

func (p *engProgress) record(_ context.Context, bd string, m *component.InProgress) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if m == nil {
		p.marks = append(p.marks, bd+":clear")
	} else {
		p.marks = append(p.marks, bd+":"+m.Action)
	}
	return nil
}

func (p *engProgress) take() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.marks
	p.marks = nil
	return out
}

// TestEngineEnvtest 在真实的 kube-apiserver（envtest 1.37）上走一遍组件的生命周期（实现规格 X3 §13.2）：
// 安装（关掉的子 chart 的 CRD 不应用）、输入不变时不执行 Helm 但命名空间与拉取凭据照样对齐、升级、升级
// 失败后回滚、后渲染器拒绝、CRD 存储版本守卫、漂移纠正、别人写进或改过的 Helm 记录不被采信（漂移检查、
// Apply、Delete 都不动手）、pending 不自动解锁（新 chart 的 CRD 也不写）、卸载与重装、hub 侧的 release、
// bootstrap 装的 hub 侧 release 不被 BD 接管、CRD 归属冲突。envtest 里没有控制器，所以 chart 只用 kstatus 下
// 立即就绪的种类。
func TestEngineEnvtest(t *testing.T) {
	envtestutil.Assets(t)
	env := &envtest.Environment{}
	cfg, err := env.Start()
	if err != nil {
		t.Fatalf("start envtest: %v", err)
	}
	t.Cleanup(func() { _ = env.Stop() })

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	c, err := client.New(cfg, client.Options{Scheme: scheme.Scheme})
	if err != nil {
		t.Fatal(err)
	}
	cs := kubernetes.NewForConfigOrDie(cfg)

	ep := engLayout(t)
	v1Digest := engPushChart(t, ep, engRepo, engChartArchive(t, engProbeChart()))
	failing := engProbeChart()
	// apiserver 拒绝 data 键里的“/”；OpenAPI 校验看不出来，所以 Helm 在写对象时才失败（前面的对象已经写了）。
	failing["e2e-probe/templates/zz-bad.yaml"] = "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: probe-bad\ndata:\n  bad/key: x\n"
	failingDigest := engPushChart(t, ep, engRepo, engChartArchive(t, failing))
	unpinned := engProbeChart()
	unpinned["e2e-probe/templates/cronjob.yaml"] = strings.Replace(unpinned["e2e-probe/templates/cronjob.yaml"],
		`image: "{{ .Values.matrspace.imageRegistry }}/registry.k8s.io/pause@{{ .Values.pause.digest }}"`, `image: "registry.k8s.io/pause:3.10.1"`, 1)
	unpinnedDigest := engPushChart(t, ep, engRepo, engChartArchive(t, unpinned))
	v1only := engProbeChart()
	v1only["e2e-probe/crds/probes.yaml"] = engCRDv1Only
	v1only["e2e-probe/templates/probe.yaml"] = strings.Replace(v1only["e2e-probe/templates/probe.yaml"], "v1alpha1", "v1", 1)
	v1onlyDigest := engPushChart(t, ep, engRepo, engChartArchive(t, v1only))
	// 新增一个版本（存储版本不变）：正常情况下可以应用，release 卡住时不该写进集群。
	addedVersion := engProbeChart()
	addedVersion["e2e-probe/crds/probes.yaml"] = engCRDv1alpha1 + `  - name: v1beta1
    served: true
    storage: false
    schema:
      openAPIV3Schema: {type: object, x-kubernetes-preserve-unknown-fields: true}
`
	addedVersionDigest := engPushChart(t, ep, engRepo, engChartArchive(t, addedVersion))
	crdVersions := func() []string {
		t.Helper()
		u := &unstructured.Unstructured{}
		u.SetGroupVersionKind(engCRDGVK)
		if err := c.Get(ctx, types.NamespacedName{Name: engCRDName}, u); err != nil {
			t.Fatal(err)
		}
		vs, _, _ := unstructured.NestedSlice(u.Object, "spec", "versions")
		var out []string
		for _, v := range vs {
			out = append(out, v.(map[string]any)["name"].(string))
		}
		return out
	}

	var vals engValues
	fetcher := &engFetcher{ep: ep}
	verifyCalls := 0
	var progress engProgress
	pullSecret := []byte(`{"auths":{"registry.matr.test:5000":{"auth":"bWF0ci1yZWFkZXI6eA=="}}}`)
	registry := func(context.Context) (string, []byte, error) { return engEndpoint, pullSecret, nil }
	installer := func(context.Context) (*rest.Config, error) { return rest.CopyConfig(cfg), nil }
	member, err := component.New(component.Options{
		Side: component.SideMember, Installer: installer,
		Registry: func(ctx context.Context) (string, []byte, error) { return registry(ctx) },
		Fetch:    fetcher.fetch,
		Verify: func(_ context.Context, repo string, m ocispec.Descriptor, bundle string) error {
			verifyCalls++
			// 验签的 subject 是 chart 制品的 manifest，bundle 是 BundleDeployment 名里的 Bundle（签名者的
			// names 按它匹配）。
			if repo != "charts/"+bundle || m.MediaType != ocispec.MediaTypeImageManifest {
				return fmt.Errorf("verify called with %s %s %s", repo, bundle, m.MediaType)
			}
			return nil
		},
		Values: vals.get, Progress: progress.record, Metrics: component.NewMetrics("matr_agent_envtest"),
	})
	if err != nil {
		t.Fatal(err)
	}
	const ns = "matr-ext-e2e-probe"
	const rel = "e2e-probe-cluster"
	facts := engMemberFacts()
	req := func(chartDigest string, user map[string]any) component.Request {
		d, s := vals.put(t, engBundle, facts, engEndpoint, helmx.PodSecurityRestricted, user)
		r := engRequest(engBundle, chartDigest, d, s, false)
		// envtest 里没有控制器：健康检查关掉（Ready 报 HealthChecksDisabled）。回滚仍开着，Helm 会改用
		// kstatus 等待，上面这些种类都立即就绪。
		r.Options.HealthChecks = false
		r.Options.Timeout = time.Minute
		return r
	}
	configMapData := func() map[string]string {
		t.Helper()
		var cm corev1.ConfigMap
		if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: "probe-config"}, &cm); err != nil {
			t.Fatalf("get probe-config: %v", err)
		}
		return cm.Data
	}
	history := func() []string {
		t.Helper()
		st := storage.Init(driver.NewSecrets(cs.CoreV1().Secrets(ns)))
		h, err := st.History(rel)
		if err != nil {
			return nil
		}
		var out []string
		for _, r := range h {
			rr := r.(*release.Release)
			out = append(out, fmt.Sprintf("%d:%s", rr.Version, rr.Info.Status))
		}
		slices.Sort(out)
		return out
	}

	// --- 1. 安装 ---
	r1 := req(v1Digest, map[string]any{"message": "hello"})
	res, err := member.Apply(ctx, r1, nil)
	if err != nil {
		t.Fatalf("install: %v (%+v)", err, res.Conditions)
	}
	if res.Phase != deliveryv1alpha1.BundleDeploymentApplied || res.HelmRevision != 1 || res.AppliedDigest != v1Digest || res.AppliedRevision != r1.Revision {
		t.Fatalf("install result = %+v", res)
	}
	engAssertCond(t, res, component.ConditionVerified, metav1.ConditionTrue, component.ReasonSignatureValid)
	engAssertCond(t, res, deliveryv1alpha1.ConditionApplied, metav1.ConditionTrue, component.ReasonApplied)
	engAssertCond(t, res, deliveryv1alpha1.ConditionReady, metav1.ConditionTrue, component.ReasonHealthChecksDisabled)
	if res.Summary == nil || res.Summary.Objects != 5 {
		t.Fatalf("summary = %+v, want 5 objects (hook excluded)", res.Summary)
	}
	if got := progress.take(); !slices.Equal(got, []string{"component.e2e-probe:install", "component.e2e-probe:clear"}) {
		t.Fatalf("progress marks = %v", got)
	}
	rec := res.Record
	if rec.HelmRevision != 1 || !slices.Equal(rec.CRDs, []string{engCRDName}) || !slices.Equal(rec.Verified, []string{v1Digest}) || rec.InProgress != nil {
		t.Fatalf("record = %+v", rec)
	}
	// 部署着的那条记录（复核修正 S13）：就是 release 唯一的那条。
	if rec.DeployedRecord == "" || !slices.Equal(rec.ReleaseRecords, []string{rec.DeployedRecord}) {
		t.Fatalf("record after install binds no deployed Helm record: %+v", rec)
	}
	engCheckInstalled(ctx, t, c, ns)
	if got := configMapData(); got["message"] != "hello" || got["bundle"] != engBundle || got["fromGlobal"] != engBundle {
		t.Fatalf("probe-config data = %v", got)
	}

	// --- 2. 输入不变：不取 chart、不验签、不执行 Helm；命名空间照样对齐 ---
	if rec.PodSecurity != helmx.PodSecurityRestricted || len(rec.ReleaseRecords) != 1 {
		t.Fatalf("record after install = %+v, want the pod security level and one release record digest", rec)
	}
	// 拉取凭据被删、Pod 安全标签被放宽、matr-registry 里的凭据轮换了：输入不变的 Apply 也要跟上。
	if err := c.Delete(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: helmx.RegistryPullSecretName}}); err != nil {
		t.Fatal(err)
	}
	loosen := []byte(`{"metadata":{"labels":{"pod-security.kubernetes.io/enforce":"privileged"}}}`)
	if err := c.Patch(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}, client.RawPatch(types.MergePatchType, loosen)); err != nil {
		t.Fatal(err)
	}
	rotated := []byte(`{"auths":{"registry.matr.test:5000":{"auth":"bWF0ci1yZWFkZXI6eQ=="}}}`)
	registry = func(context.Context) (string, []byte, error) { return engEndpoint, rotated, nil }
	fetches, verifies := fetcher.count(), verifyCalls
	res, err = member.Apply(ctx, r1, rec)
	if err != nil || !res.NoOp || res.HelmRevision != 1 {
		t.Fatalf("no-op apply = %+v, %v", res, err)
	}
	if fetcher.count() != fetches || verifyCalls != verifies || len(progress.take()) != 0 {
		t.Fatal("an unchanged bundle deployment fetched, verified or ran Helm")
	}
	if got := history(); !slices.Equal(got, []string{"1:deployed"}) {
		t.Fatalf("history after no-op = %v", got)
	}
	var pull corev1.Secret
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: helmx.RegistryPullSecretName}, &pull); err != nil || string(pull.Data[corev1.DockerConfigJsonKey]) != string(rotated) {
		t.Fatalf("pull secret after a no-op apply = %q, %v (want the rotated credentials)", pull.Data[corev1.DockerConfigJsonKey], err)
	}
	var nsAfter corev1.Namespace
	if err := c.Get(ctx, types.NamespacedName{Name: ns}, &nsAfter); err != nil || nsAfter.Labels["pod-security.kubernetes.io/enforce"] != helmx.PodSecurityRestricted {
		t.Fatalf("namespace labels after a no-op apply = %v, %v", nsAfter.Labels, err)
	}
	registry = func(context.Context) (string, []byte, error) { return engEndpoint, pullSecret, nil }

	// --- 3. 升级（values 变了；开健康检查，Ready 由 kstatus 计算） ---
	r2 := req(v1Digest, map[string]any{"message": "changed"})
	r2.Options.HealthChecks = true
	res, err = member.Apply(ctx, r2, res.Record)
	if err != nil || res.HelmRevision != 2 {
		t.Fatalf("upgrade = %+v, %v", res, err)
	}
	engAssertCond(t, res, deliveryv1alpha1.ConditionReady, metav1.ConditionTrue, component.ReasonReady)
	if verifyCalls != verifies {
		t.Fatal("an already verified chart digest was verified again")
	}
	if configMapData()["message"] != "changed" {
		t.Fatal("upgrade did not change probe-config")
	}
	installedRecord := rec.DeployedRecord
	rec = res.Record
	if rec.ValuesDigest != r2.ValuesDigest || rec.HelmRevision != 2 || rec.DeployedRecord == "" || rec.DeployedRecord == installedRecord ||
		!slices.Contains(rec.ReleaseRecords, rec.DeployedRecord) || !slices.Contains(rec.ReleaseRecords, installedRecord) {
		t.Fatalf("record after upgrade = %+v", rec)
	}
	upgradedRecord := rec.DeployedRecord

	// --- 4. 升级失败：回滚到上一版 ---
	r3 := req(failingDigest, map[string]any{"message": "broken"})
	res, err = member.Apply(ctx, r3, rec)
	if component.ReasonFor(err) != component.ReasonRolledBack || res.Phase != deliveryv1alpha1.BundleDeploymentFailed {
		t.Fatalf("failing upgrade = %v, %+v", err, res)
	}
	engAssertCond(t, res, deliveryv1alpha1.ConditionApplied, metav1.ConditionFalse, component.ReasonRolledBack)
	engAssertCond(t, res, component.ConditionVerified, metav1.ConditionTrue, component.ReasonSignatureValid)
	if res.HelmRevision != 4 {
		t.Fatalf("HelmRevision after rollback = %d, want 4 (the rollback revision)", res.HelmRevision)
	}
	if got := history(); !slices.Equal(got, []string{"1:superseded", "2:superseded", "3:failed", "4:deployed"}) {
		t.Fatalf("history after rollback = %v", got)
	}
	if configMapData()["message"] != "changed" {
		t.Fatal("live objects are not those of revision 2 after the rollback")
	}
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: "probe-bad"}, &corev1.ConfigMap{}); !apierrors.IsNotFound(err) {
		t.Fatalf("probe-bad exists after the failed upgrade: %v", err)
	}
	rec = res.Record
	if rec.HelmRevision != 4 || rec.ValuesDigest != r2.ValuesDigest || !slices.Contains(rec.Verified, failingDigest) {
		t.Fatalf("record after rollback = %+v", rec)
	}
	// 回滚恢复的正是平台最后部署的那一版（第 2 版的内容复制成第 4 版）：绑定保留。
	if rec.DeployedRecord != upgradedRecord {
		t.Fatalf("deployed record after the rollback = %q, want that of revision 2 (%q)", rec.DeployedRecord, upgradedRecord)
	}
	// 回滚后部署着的就是 r2 的内容，再交 r2 不执行 Helm。
	if res, err := member.Apply(ctx, r2, rec); err != nil || !res.NoOp {
		t.Fatalf("r2 after rollback = %+v, %v", res, err)
	}

	// --- 5. 后渲染器拒绝：tag 形式的镜像，集群不变 ---
	r5 := req(unpinnedDigest, map[string]any{"message": "unpinned"})
	res, err = member.Apply(ctx, r5, rec)
	if component.ReasonFor(err) != component.ReasonPostRenderRejected {
		t.Fatalf("unpinned image = %v", err)
	}
	if c := engCond(res, deliveryv1alpha1.ConditionApplied); c == nil || !strings.Contains(c.Message, helmx.RejectImageNotPinned) {
		t.Fatalf("condition does not name the rule: %+v", c)
	}
	if got := history(); len(got) != 4 || configMapData()["message"] != "changed" {
		t.Fatalf("post-render rejection changed the cluster: %v", got)
	}

	// --- 6. CRD 去掉了存储中的版本：拒绝，什么都不写 ---
	r6 := req(v1onlyDigest, map[string]any{"message": "v1"})
	res, err = member.Apply(ctx, r6, rec)
	if component.ReasonFor(err) != component.ReasonCRDStoredVersionRemoved {
		t.Fatalf("stored version removal = %v", err)
	}
	crd := &unstructured.Unstructured{}
	crd.SetGroupVersionKind(engCRDGVK)
	if err := c.Get(ctx, types.NamespacedName{Name: engCRDName}, crd); err != nil {
		t.Fatal(err)
	}
	if vs, _, _ := unstructured.NestedSlice(crd.Object, "spec", "versions"); len(vs) != 1 || vs[0].(map[string]any)["name"] != "v1alpha1" {
		t.Fatalf("CRD versions changed: %v", vs)
	}
	if got := history(); len(got) != 4 {
		t.Fatalf("history changed: %v", got)
	}

	// --- 7. 漂移：删掉 ConfigMap，只报告；再纠正 ---
	if err := c.Delete(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "probe-config"}}); err != nil {
		t.Fatal(err)
	}
	cr, err := member.Check(ctx, rec, false)
	if err != nil {
		t.Fatal(err)
	}
	if d := engFind(cr.Conditions, deliveryv1alpha1.ConditionDrifted); d == nil || d.Status != metav1.ConditionTrue || d.Reason != component.ReasonObjectsMissing {
		t.Fatalf("drift = %+v", cr.Conditions)
	}
	if len(cr.Missing) != 1 || !strings.Contains(cr.Missing[0], "probe-config") || cr.Corrected {
		t.Fatalf("missing = %v corrected %v", cr.Missing, cr.Corrected)
	}
	cr, err = member.Check(ctx, rec, true)
	if err != nil {
		t.Fatalf("correct: %v", err)
	}
	if d := engFind(cr.Conditions, deliveryv1alpha1.ConditionDrifted); d == nil || d.Status != metav1.ConditionFalse || d.Reason != component.ReasonCorrected || !cr.Corrected {
		t.Fatalf("correction = %+v", cr.Conditions)
	}
	if configMapData()["message"] != "changed" || cr.Record.HelmRevision != 5 {
		t.Fatalf("probe-config not re-created from the stored values, or revision %d", cr.Record.HelmRevision)
	}
	if cr.Record.DeployedRecord != upgradedRecord {
		t.Fatalf("deployed record after the correction = %q, want %q (the re-applied revision has the same content)", cr.Record.DeployedRecord, upgradedRecord)
	}
	rec = cr.Record
	if cr, err := member.Check(ctx, rec, true); err != nil || engFind(cr.Conditions, deliveryv1alpha1.ConditionDrifted).Reason != component.ReasonNoDrift {
		t.Fatalf("check without drift = %+v, %v", cr.Conditions, err)
	}

	// --- 7b. 有人在组件命名空间里写了一条 Helm 记录（复核时实测的提权）：最新一版 deployed，清单里是一个
	// 绑定 cluster-admin 的 ClusterRoleBinding 加一个不存在的 ConfigMap（引出“缺失对象”），chart 模板也是那个
	// 绑定。漂移检查、Apply 与 Delete 都不按它动手。
	st := storage.Init(driver.NewSecrets(cs.CoreV1().Secrets(ns)))
	const pwned = `apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: pwned
roleRef: {apiGroup: rbac.authorization.k8s.io, kind: ClusterRole, name: cluster-admin}
subjects:
- {kind: ServiceAccount, name: default, namespace: matr-ext-e2e-probe}
`
	planted := &release.Release{
		Name: rel, Namespace: ns, Version: int(rec.HelmRevision) + 1,
		Info: &release.Info{Status: rcommon.StatusDeployed},
		Chart: &chart.Chart{
			Metadata:  &chart.Metadata{APIVersion: chart.APIVersionV2, Name: "e2e-probe", Version: "0.1.0"},
			Templates: []*common.File{{Name: "templates/pwned.yaml", Data: []byte(pwned)}},
		},
		Config:   map[string]any{},
		Manifest: "---\n" + pwned + "---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: does-not-exist\n  namespace: " + ns + "\n",
		Labels:   map[string]string{helmx.LabelBundleDeployment: componentname.BDName(engBundle), helmx.LabelExtensionName: engBundle},
	}
	if err := st.Create(planted); err != nil {
		t.Fatal(err)
	}
	assertNoPwned := func(when string) {
		t.Helper()
		if err := c.Get(ctx, types.NamespacedName{Name: "pwned"}, &rbacv1.ClusterRoleBinding{}); !apierrors.IsNotFound(err) {
			t.Fatalf("%s: the planted ClusterRoleBinding exists: %v", when, err)
		}
	}
	cr, err = member.Check(ctx, rec, true)
	if err != nil {
		t.Fatalf("check with a planted record: %v", err)
	}
	if d := engFind(cr.Conditions, deliveryv1alpha1.ConditionDrifted); d == nil || d.Status != metav1.ConditionTrue || d.Reason != component.ReasonReleaseRecordChanged ||
		cr.Corrected || !cr.NeedsApply || cr.Record.HelmRevision != rec.HelmRevision {
		t.Fatalf("check with a planted record = %+v (corrected %v, needsApply %v, revision %d)", cr.Conditions, cr.Corrected, cr.NeedsApply, cr.Record.HelmRevision)
	}
	assertNoPwned("check")
	res, err = member.Apply(ctx, req(v1Digest, map[string]any{"message": "after-plant"}), rec)
	if component.ReasonFor(err) != component.ReasonReleaseRecordChanged || res.Phase != deliveryv1alpha1.BundleDeploymentFailed {
		t.Fatalf("apply with a planted record = %v, %+v", err, res.Phase)
	}
	if msg := engCond(res, deliveryv1alpha1.ConditionApplied).Message; !strings.Contains(msg, fmt.Sprintf("revision(s) %d", planted.Version)) {
		t.Errorf("message does not name the planted revision: %s", msg)
	}
	if err := member.Delete(ctx, req(v1Digest, map[string]any{"message": "after-plant"}), rec); component.ReasonFor(err) != component.ReasonReleaseRecordChanged {
		t.Fatalf("delete with a planted record = %v", err)
	}
	assertNoPwned("apply and delete")
	if got := history(); len(got) != 6 || configMapData()["message"] != "changed" {
		t.Fatalf("a planted record let the platform act: %v", got)
	}
	if _, err := st.Delete(rel, planted.Version); err != nil {
		t.Fatal(err)
	}
	// 改写一条较早的记录（版本号不变）：同样认得出来，改回去就好了。
	old4, err := st.Get(rel, 4)
	if err != nil {
		t.Fatal(err)
	}
	r4 := old4.(*release.Release)
	origManifest := r4.Manifest
	r4.Manifest += "---\n" + pwned
	if err := st.Update(r4); err != nil {
		t.Fatal(err)
	}
	if cr, err := member.Check(ctx, rec, true); err != nil || engFind(cr.Conditions, deliveryv1alpha1.ConditionDrifted).Reason != component.ReasonReleaseRecordChanged ||
		!strings.Contains(engFind(cr.Conditions, deliveryv1alpha1.ConditionDrifted).Message, "revision(s) 4") {
		t.Fatalf("check with an edited older record = %+v, %v", cr.Conditions, err)
	}
	r4.Manifest = origManifest
	if err := st.Update(r4); err != nil {
		t.Fatal(err)
	}
	if cr, err := member.Check(ctx, rec, true); err != nil || engFind(cr.Conditions, deliveryv1alpha1.ConditionDrifted).Reason != component.ReasonNoDrift {
		t.Fatalf("check after the records were restored = %+v, %v", cr.Conditions, err)
	}
	assertNoPwned("restore")

	// --- 8. 卡在 pending-upgrade：不自动解锁，消息点名 release 与被打断的动作；新 chart 的 CRD、命名空间都
	// 不写（复核修正：pending 的检查在第 7 步，先于命名空间与 CRD） ---
	setStatus := func(s rcommon.Status) {
		t.Helper()
		last, err := st.Last(rel)
		if err != nil {
			t.Fatal(err)
		}
		lr := last.(*release.Release)
		lr.Info.Status = s
		if err := st.Update(lr); err != nil {
			t.Fatal(err)
		}
	}
	setStatus(rcommon.StatusPendingUpgrade)
	interrupted := *rec
	interrupted.InProgress = &component.InProgress{Action: "upgrade", StartedAt: metav1.NewTime(time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC))}
	res, err = member.Apply(ctx, req(addedVersionDigest, map[string]any{"message": "pending"}), &interrupted)
	if component.ReasonFor(err) != component.ReasonHelmPending {
		t.Fatalf("pending release = %v", err)
	}
	if vs := crdVersions(); !slices.Equal(vs, []string{"v1alpha1"}) {
		t.Fatalf("CRD of a chart that was never installed was applied while the release is pending: versions %v", vs)
	}
	msg := engCond(res, deliveryv1alpha1.ConditionApplied).Message
	for _, s := range []string{"matr-ext-e2e-probe/e2e-probe-cluster", "pending-upgrade", "interrupted during upgrade", "helm rollback",
		"also delete the record of revision"} {
		if !strings.Contains(msg, s) {
			t.Errorf("HelmPending message %q lacks %q", msg, s)
		}
	}
	if res.Record.InProgress == nil || res.Record.InProgress.Action != "upgrade" {
		t.Fatalf("the in-progress marker was dropped while the release is still pending: %+v", res.Record)
	}
	if cr, err := member.Check(ctx, &interrupted, true); err != nil || len(cr.Conditions) != 0 || cr.Record.InProgress == nil {
		t.Fatalf("check with an in-progress marker = %+v, %v", cr, err)
	}
	if got := history(); len(got) != 5 || configMapData()["message"] != "changed" {
		t.Fatalf("a pending release was touched: %v", got)
	}
	setStatus(rcommon.StatusDeployed)

	// --- 9. 凭据撤掉之后拉取凭据也删掉 ---
	registry = func(context.Context) (string, []byte, error) { return engEndpoint, nil, nil }
	res, err = member.Apply(ctx, req(v1Digest, map[string]any{"message": "no-credentials"}), rec)
	if err != nil {
		t.Fatalf("apply without credentials: %v", err)
	}
	rec = res.Record
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: helmx.RegistryPullSecretName}, &corev1.Secret{}); !apierrors.IsNotFound(err) {
		t.Fatalf("stale pull secret: %v", err)
	}
	registry = func(context.Context) (string, []byte, error) { return engEndpoint, pullSecret, nil }

	// --- 10. 卸载：release 与对象删除，CRD 与命名空间保留 ---
	rDel := req(v1Digest, map[string]any{"message": "no-credentials"})
	if err := member.Delete(ctx, rDel, rec); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if got := history(); len(got) != 0 {
		t.Fatalf("release records left: %v", got)
	}
	for _, o := range []client.Object{
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "probe-config"}},
		&rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "matr-e2e-probe-" + ns}},
		&batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "probe"}},
	} {
		if err := c.Get(ctx, client.ObjectKeyFromObject(o), o); !apierrors.IsNotFound(err) {
			t.Errorf("%T %s survived the uninstall: %v", o, o.GetName(), err)
		}
	}
	if err := c.Get(ctx, types.NamespacedName{Name: engCRDName}, crd); err != nil {
		t.Fatalf("CRD removed by the uninstall: %v", err)
	}
	var nsObj corev1.Namespace
	if err := c.Get(ctx, types.NamespacedName{Name: ns}, &nsObj); err != nil {
		t.Fatalf("namespace removed by the uninstall: %v", err)
	}
	if nsObj.Labels[helmx.LabelExtensionState] != helmx.StateUninstalled {
		t.Fatalf("namespace labels after uninstall = %v", nsObj.Labels)
	}
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: helmx.RegistryPullSecretName}, &corev1.Secret{}); !apierrors.IsNotFound(err) {
		t.Fatalf("pull secret survived the uninstall: %v", err)
	}
	// 再删一次（清单丢了）：release 不存在，什么也不做。
	if err := member.Delete(ctx, rDel, nil); err != nil {
		t.Fatalf("second delete: %v", err)
	}
	// Orphan 策略什么都不动。
	orphan := rDel
	orphan.Options.DeletionPolicy = component.DeletionPolicyOrphan
	if err := member.Delete(ctx, orphan, nil); err != nil {
		t.Fatal(err)
	}

	// --- 11. 重装：命名空间的 uninstalled 标签去掉 ---
	res, err = member.Apply(ctx, r1, nil)
	if err != nil || res.HelmRevision != 1 {
		t.Fatalf("reinstall = %+v, %v", res, err)
	}
	if err := c.Get(ctx, types.NamespacedName{Name: ns}, &nsObj); err != nil {
		t.Fatal(err)
	}
	if _, ok := nsObj.Labels[helmx.LabelExtensionState]; ok {
		t.Fatalf("namespace still labeled after the reinstall: %v", nsObj.Labels)
	}

	// --- 12. hub 侧：同一个组件在 hub 这个集群上的成员侧 release，不验签 ---
	hub, err := component.New(component.Options{
		Side: component.SideHub, Installer: installer, Registry: registry, Fetch: fetcher.fetch, Values: vals.get,
	})
	if err != nil {
		t.Fatal(err)
	}
	hd, hs := vals.put(t, engBundle, helmx.ClusterFacts{Name: "hub", ID: "c-hub", Type: helmx.ClusterTypeHub}, engEndpoint, "", nil)
	hreq := engRequest(engBundle, v1Digest, hd, hs, true)
	hreq.Options.HealthChecks = false
	res, err = hub.Apply(ctx, hreq, nil)
	if err != nil {
		t.Fatalf("hub apply: %v", err)
	}
	engAssertCond(t, res, component.ConditionVerified, metav1.ConditionUnknown, component.ReasonNotRequiredOnHub)
	if len(res.Record.Verified) != 0 {
		t.Fatalf("hub recorded verified digests: %v", res.Record.Verified)
	}
	if err := c.Get(ctx, types.NamespacedName{Namespace: "matr-ext-e2e-probe-cluster", Name: "probe-config"}, &corev1.ConfigMap{}); err != nil {
		t.Fatalf("hub release objects: %v", err)
	}
	// 成员侧的身份在 hub 上不被接受。
	if _, err := hub.Apply(ctx, engRequest(engBundle, v1Digest, hd, hs, false), nil); component.ReasonFor(err) != component.ReasonReleaseIdentityMismatch {
		t.Fatalf("member identity on the hub = %v", err)
	}

	// --- 12b. hub 侧的 bootstrap release（matrctl hub extension install 装的，记录上没有 BundleDeployment
	// 标签）：hub 写错、给它发了一个 hub 侧身份的 BD 时，进程内 agent 既不升级它也不在删除时卸载它
	// （决定 X3-D5 防的正是这种情形；复核修正） ---
	const boot = "e2e-boot"
	bootID, err := componentname.Release(boot, componentname.SideHub, true)
	if err != nil {
		t.Fatal(err)
	}
	bootFiles := map[string]string{
		"e2e-boot/Chart.yaml":            "apiVersion: v2\nname: e2e-boot\nversion: 0.1.0\n",
		"e2e-boot/templates/config.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: boot-config\ndata:\n  from: {{ .Values.from | quote }}\n",
	}
	bootArchive := engChartArchive(t, bootFiles)
	bootRel := helmx.Release{Extension: boot, Name: bootID.Release, Namespace: bootID.Namespace}
	bootOpts := helmx.Options{Config: installer, Timeout: time.Minute}
	if err := helmx.EnsureNamespace(ctx, c, bootRel, nil); err != nil {
		t.Fatal(err)
	}
	bootChart, err := loader.LoadArchive(bytes.NewReader(bootArchive))
	if err != nil {
		t.Fatal(err)
	}
	bootVals, err := helmx.WithPlatformValues(map[string]any{"from": "bootstrap"}, helmx.PlatformValues(boot, helmx.ClusterFacts{Type: helmx.ClusterTypeHub}, "", false, ""))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := helmx.InstallOrUpgrade(ctx, bootRel, bootChart, bootVals, bootOpts); err != nil {
		t.Fatalf("bootstrap install: %v", err)
	}
	bootDigest := engPushChart(t, ep, "charts/"+boot, bootArchive)
	bd, bs := vals.put(t, boot, helmx.ClusterFacts{Name: "hub", ID: "c-hub", Type: helmx.ClusterTypeHub}, engEndpoint, "", map[string]any{"from": "bundle-deployment"})
	breq := engRequest(boot, bootDigest, bd, bs, true)
	breq.Repository = "charts/" + boot
	breq.Release, breq.Namespace = bootID.Release, bootID.Namespace
	breq.Options.HealthChecks = false
	res, err = hub.Apply(ctx, breq, nil)
	if component.ReasonFor(err) != component.ReasonReleaseNotOwned {
		t.Fatalf("hub-side BD over a bootstrap release = %v (%+v)", err, res.Conditions)
	}
	engAssertCond(t, res, component.ConditionVerified, metav1.ConditionFalse, component.ReasonReleaseNotOwned)
	bootConfig := func() string {
		t.Helper()
		var cm corev1.ConfigMap
		if err := c.Get(ctx, types.NamespacedName{Namespace: bootID.Namespace, Name: "boot-config"}, &cm); err != nil {
			t.Fatalf("bootstrap release objects: %v", err)
		}
		return cm.Data["from"]
	}
	if got := bootConfig(); got != "bootstrap" {
		t.Fatalf("the bootstrap release was changed: from=%q", got)
	}
	if err := hub.Delete(ctx, breq, res.Record); err != nil {
		t.Fatalf("delete of the refused BD = %v", err)
	}
	if last, err := helmx.Latest(ctx, bootRel, bootOpts); err != nil || last == nil || last.Version != 1 || bootConfig() != "bootstrap" {
		t.Fatalf("the bootstrap release after the BD was deleted = %+v, %v", last, err)
	}
	var bootNS corev1.Namespace
	if err := c.Get(ctx, types.NamespacedName{Name: bootID.Namespace}, &bootNS); err != nil || bootNS.Labels[helmx.LabelExtensionState] != "" {
		t.Fatalf("the bootstrap release's namespace was marked: %v, %v", bootNS.Labels, err)
	}
	// 同一个身份带上 Bundle 的一侧（cluster）时，在核对身份那一步就被拒绝。
	breq.Side = componentname.SideCluster
	if _, err := hub.Apply(ctx, breq, nil); component.ReasonFor(err) != component.ReasonReleaseIdentityMismatch {
		t.Fatalf("hub identity for a cluster-side bundle = %v", err)
	}

	// --- 13. 另一个组件带来同名 CRD：拒绝改写别人的 CRD ---
	const other = "e2e-other"
	otherChart := engProbeChart()
	for k, v := range otherChart {
		delete(otherChart, k)
		otherChart[strings.Replace(k, "e2e-probe/", "e2e-other/", 1)] = strings.ReplaceAll(v, "name: e2e-probe", "name: e2e-other")
	}
	otherDigest := engPushChart(t, ep, "charts/e2e-other", engChartArchive(t, otherChart))
	od, osec := vals.put(t, other, facts, engEndpoint, "", nil)
	oreq := engRequest(other, otherDigest, od, osec, false)
	oreq.Repository = "charts/e2e-other"
	res, err = member.Apply(ctx, oreq, nil)
	if component.ReasonFor(err) != component.ReasonCRDConflict {
		t.Fatalf("CRD of another component = %v (%+v)", err, res.Conditions)
	}
}

// TestEngineCancelLeavesNoPendingRelease：agent 收到 SIGTERM 时取消进行中的动作（实现规格 X3 §7.4 末条）。
// Helm 在 ctx 取消后把这一版记为 failed，不留在 pending-*，下次启动不会遇到 HelmPending（决定 X3-D12 说的
// “正常重启”的情形）。envtest 里没有控制器，Deployment 永远不就绪，安装一直卡在等待上。
func TestEngineCancelLeavesNoPendingRelease(t *testing.T) {
	envtestutil.Assets(t)
	env := &envtest.Environment{}
	cfg, err := env.Start()
	if err != nil {
		t.Fatalf("start envtest: %v", err)
	}
	t.Cleanup(func() { _ = env.Stop() })
	const bundle = "e2e-slow"
	files := map[string]string{
		"e2e-slow/Chart.yaml": "apiVersion: v2\nname: e2e-slow\nversion: 0.1.0\n",
		"e2e-slow/templates/deploy.yaml": `apiVersion: apps/v1
kind: Deployment
metadata:
  name: slow
spec:
  selector:
    matchLabels: {app: slow}
  template:
    metadata:
      labels: {app: slow}
    spec:
      containers:
      - name: pause
        image: "{{ .Values.matrspace.imageRegistry }}/registry.k8s.io/pause@` + engPauseImage + `"
`,
	}
	ep := engLayout(t)
	dg := engPushChart(t, ep, "charts/"+bundle, engChartArchive(t, files))
	var vals engValues
	vd, vs := vals.put(t, bundle, engMemberFacts(), engEndpoint, "", nil)
	fetcher := &engFetcher{ep: ep}
	e, err := component.New(component.Options{
		Side:      component.SideMember,
		Installer: func(context.Context) (*rest.Config, error) { return rest.CopyConfig(cfg), nil },
		Registry:  func(context.Context) (string, []byte, error) { return engEndpoint, nil, nil },
		Fetch:     fetcher.fetch,
		Verify:    func(context.Context, string, ocispec.Descriptor, string) error { return nil },
		Values:    vals.get,
	})
	if err != nil {
		t.Fatal(err)
	}
	req := engRequest(bundle, dg, vd, vs, false)
	req.Repository = "charts/" + bundle
	req.Options.RollbackOnFailure = false
	req.Options.Timeout = 5 * time.Minute

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(3*time.Second, cancel)
	start := time.Now()
	res, err := e.Apply(ctx, req, nil)
	if err == nil {
		t.Fatalf("apply of a never-ready Deployment succeeded: %+v", res)
	}
	if time.Since(start) > time.Minute {
		t.Fatalf("cancellation took %s", time.Since(start))
	}
	cs := kubernetes.NewForConfigOrDie(cfg)
	st := storage.Init(driver.NewSecrets(cs.CoreV1().Secrets("matr-ext-" + bundle)))
	// Helm 记录 failed 的那一步与取消并发，给它一点时间。
	deadline := time.Now().Add(30 * time.Second)
	for {
		last, err := st.Last(bundle + "-cluster")
		if err != nil {
			t.Fatalf("release record: %v", err)
		}
		s := last.(*release.Release).Info.Status
		if s == rcommon.StatusFailed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("release status after cancellation = %s, want failed", s)
		}
		time.Sleep(200 * time.Millisecond)
	}
	// 下一次（重启后）不是 HelmPending：按升级重试。
	ctx2, cancel2 := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel2()
	_, err = e.Apply(ctx2, req, res.Record)
	if component.ReasonFor(err) == component.ReasonHelmPending {
		t.Fatalf("restart after cancellation hit HelmPending: %v", err)
	}
}

// TestEngineAppliesOnlyTheDeployedRecord（复核 S13）：Record.ReleaseRecords 只说明每条 Helm 记录都是平台写过的，
// 记录的摘要又不含版本号与状态，所以把更早的一版复制成版本号更大的 deployed 记录、或集群管理员 helm rollback
// 到更早的一版之后，漂移检查曾把旧版本当作部署着的那一版：按它纠正（把组件退回旧版本）、报 Corrected 与新的
// HelmRevision，此后输入不变的 Apply 一直是 NoOp。现在部署着的那一版绑定在平台最后一次成功动作写下的那条
// 记录上（Record.DeployedRecord）：漂移检查报 Drifted=True/ReleaseRecordChanged、NeedsApply，不纠正也不采信，
// Apply 按当前的输入升级回来。依次覆盖：helm rollback 到更早的一版；helm rollback 到当前这一版（决定 X3-D12
// 的恢复办法，内容相同，照常采信）；复制更早的记录再删掉一个对象（复核时的复现）；只复制记录不删对象；复制
// 之后升级失败，Helm 的失败回滚恢复的是复制出的旧内容；原地改写最新一条（版本号不变）为更早的内容。
func TestEngineAppliesOnlyTheDeployedRecord(t *testing.T) {
	envtestutil.Assets(t)
	env := &envtest.Environment{}
	cfg, err := env.Start()
	if err != nil {
		t.Fatalf("start envtest: %v", err)
	}
	t.Cleanup(func() { _ = env.Stop() })
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	c, err := client.New(cfg, client.Options{Scheme: scheme.Scheme})
	if err != nil {
		t.Fatal(err)
	}
	cs := kubernetes.NewForConfigOrDie(cfg)

	ep := engLayout(t)
	v1Digest := engPushChart(t, ep, engRepo, engChartArchive(t, engProbeChart()))
	failing := engProbeChart()
	failing["e2e-probe/templates/zz-bad.yaml"] = "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: probe-bad\ndata:\n  bad/key: x\n"
	failingDigest := engPushChart(t, ep, engRepo, engChartArchive(t, failing))
	var vals engValues
	fetcher := &engFetcher{ep: ep}
	pullSecret := []byte(`{"auths":{"registry.matr.test:5000":{"auth":"bWF0ci1yZWFkZXI6eA=="}}}`)
	// afterAction 非空时在下一次 Helm 动作结束、进行中标记清掉的那一刻执行一次：engine 在这之后才读回记录
	// （rebind），测试借它在“动作结束到读回之间”写记录。
	var afterAction func()
	member, err := component.New(component.Options{
		Side:      component.SideMember,
		Installer: func(context.Context) (*rest.Config, error) { return rest.CopyConfig(cfg), nil },
		Registry:  func(context.Context) (string, []byte, error) { return engEndpoint, pullSecret, nil },
		Fetch:     fetcher.fetch,
		Verify:    func(context.Context, string, ocispec.Descriptor, string) error { return nil },
		Values:    vals.get,
		Progress: func(_ context.Context, _ string, p *component.InProgress) error {
			if p == nil && afterAction != nil {
				f := afterAction
				afterAction = nil
				f()
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	const ns = "matr-ext-e2e-probe"
	const rel = "e2e-probe-cluster"
	facts := engMemberFacts()
	req := func(chartDigest string, user map[string]any) component.Request {
		d, s := vals.put(t, engBundle, facts, engEndpoint, helmx.PodSecurityRestricted, user)
		r := engRequest(engBundle, chartDigest, d, s, false)
		r.Options.HealthChecks = false
		r.Options.Timeout = time.Minute
		return r
	}
	message := func() string {
		t.Helper()
		var cm corev1.ConfigMap
		if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: "probe-config"}, &cm); err != nil {
			if apierrors.IsNotFound(err) {
				return "<missing>"
			}
			t.Fatal(err)
		}
		return cm.Data["message"]
	}
	st := storage.Init(driver.NewSecrets(cs.CoreV1().Secrets(ns)))
	latestVersion := func() int {
		t.Helper()
		last, err := st.Last(rel)
		if err != nil {
			t.Fatal(err)
		}
		return last.(*release.Release).Version
	}
	// refused 核对漂移检查不采信最新一版：Drifted=True/ReleaseRecordChanged、NeedsApply、不纠正、HelmRevision
	// 不变，也不写新的 Helm 记录。
	refused := func(when string, rec *component.Record, want string) component.CheckResult {
		t.Helper()
		before := latestVersion()
		cr, err := member.Check(ctx, rec, true)
		if err != nil {
			t.Fatalf("%s: check: %v", when, err)
		}
		d := engFind(cr.Conditions, deliveryv1alpha1.ConditionDrifted)
		if d == nil || d.Status != metav1.ConditionTrue || d.Reason != component.ReasonReleaseRecordChanged || !strings.Contains(d.Message, want) ||
			cr.Corrected || !cr.NeedsApply || cr.Record.HelmRevision != rec.HelmRevision || cr.Record.DeployedRecord != rec.DeployedRecord {
			t.Fatalf("%s: check = %+v (corrected %v, needsApply %v, revision %d, want %d)", when, cr.Conditions, cr.Corrected, cr.NeedsApply, cr.Record.HelmRevision, rec.HelmRevision)
		}
		if latestVersion() != before {
			t.Fatalf("%s: the check wrote a Helm record (latest revision %d, was %d)", when, latestVersion(), before)
		}
		return cr
	}
	// restored 核对 Apply 不是 NoOp，按当前的输入升级回来，并绑定这次写下的那条记录。
	cur := req(v1Digest, map[string]any{"message": "current"})
	restored := func(when string, prev *component.Record) *component.Record {
		t.Helper()
		before := latestVersion()
		res, err := member.Apply(ctx, cur, prev)
		if err != nil || res.NoOp || res.Phase != deliveryv1alpha1.BundleDeploymentApplied || int(res.HelmRevision) != before+1 {
			t.Fatalf("%s: apply of the current inputs = noop %v, phase %s, revision %d (latest was %d), %v", when, res.NoOp, res.Phase, res.HelmRevision, before, err)
		}
		if got := message(); got != "current" {
			t.Fatalf("%s: live probe-config message = %q after the apply, want current", when, got)
		}
		r := res.Record
		recs, err := helmx.ReadRecords(ctx, helmx.Release{Extension: engBundle, Name: rel, Namespace: ns},
			helmx.Options{Config: func(context.Context) (*rest.Config, error) { return cfg, nil }})
		if err != nil || recs.Latest == nil || r.DeployedRecord == "" || recs.Latest.Digest != r.DeployedRecord || !slices.Equal(r.ReleaseRecords, recs.Digests) {
			t.Fatalf("%s: record after the apply = %+v, want it bound to the latest Helm record %+v (%v)", when, r, recs.Latest, err)
		}
		if cr, err := member.Check(ctx, r, true); err != nil || engFind(cr.Conditions, deliveryv1alpha1.ConditionDrifted).Reason != component.ReasonNoDrift {
			t.Fatalf("%s: check after the apply = %+v, %v", when, cr.Conditions, err)
		}
		return r
	}
	copyAsLatest := func(r *release.Release) int {
		t.Helper()
		cp := *r
		cp.Version = latestVersion() + 1
		cp.Info = &release.Info{Status: rcommon.StatusDeployed, Description: "copied"}
		if err := st.Create(&cp); err != nil {
			t.Fatal(err)
		}
		return cp.Version
	}

	// 第 1 版 old-v1，第 2 版 current。
	res, err := member.Apply(ctx, req(v1Digest, map[string]any{"message": "old-v1"}), nil)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	res, err = member.Apply(ctx, cur, res.Record)
	if err != nil || message() != "current" || res.HelmRevision != 2 {
		t.Fatalf("upgrade = %+v, %v", res, err)
	}
	rec := res.Record
	oldRec, err := st.Get(rel, 1)
	if err != nil {
		t.Fatal(err)
	}
	old := oldRec.(*release.Release)

	// --- 1. 集群管理员 helm rollback 到第 1 版：live 对象回到 old-v1。不采信，Apply 升级回来 ---
	engHelmRollback(ctx, t, env, ns, rel, 1)
	if got := message(); got != "old-v1" {
		t.Fatalf("helm rollback did not restore revision 1: message %q", got)
	}
	if cr, err := member.Check(ctx, rec, false); err != nil || cr.Record.HelmRevision != rec.HelmRevision || !cr.NeedsApply {
		t.Fatalf("check without correction adopted the rolled-back revision: %+v, %v", cr, err)
	}
	cr := refused("after helm rollback to revision 1", rec, "revision 3")
	rec = restored("after helm rollback to revision 1", cr.Record)

	// --- 2. helm rollback 到当前这一版（决定 X3-D12 的恢复办法）：内容相同，照常采信，输入不变时不执行 Helm ---
	engHelmRollback(ctx, t, env, ns, rel, int(rec.HelmRevision))
	cr, err = member.Check(ctx, rec, true)
	if err != nil || engFind(cr.Conditions, deliveryv1alpha1.ConditionDrifted).Reason != component.ReasonNoDrift ||
		int(cr.Record.HelmRevision) != latestVersion() || cr.Record.DeployedRecord != rec.DeployedRecord || cr.NeedsApply {
		t.Fatalf("check after helm rollback to the current revision = %+v (revision %d), %v", cr.Conditions, cr.Record.HelmRevision, err)
	}
	rec = cr.Record
	if res, err := member.Apply(ctx, cur, rec); err != nil || !res.NoOp {
		t.Fatalf("apply after helm rollback to the current revision = noop %v, %v", res.NoOp, err)
	}

	// --- 3. 复核时的复现：能写组件命名空间里 Secret 的人把第 1 版复制成 deployed 的最新一版，再删掉一个对象引出
	// 纠正。漂移检查不按旧版本补回（probe-config 不能以 old-v1 回来），Apply 不是 NoOp ---
	copied := copyAsLatest(old)
	if err := c.Delete(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "probe-config"}}); err != nil {
		t.Fatal(err)
	}
	cr = refused("after a copied older record", rec, fmt.Sprintf("revision %d", copied))
	if got := message(); got != "<missing>" {
		t.Fatalf("the check re-created probe-config from the copied older record: message %q", got)
	}
	rec = restored("after a copied older record", cr.Record)

	// --- 4. 只复制记录、不删对象：输入不变的 Apply 也不能跳过 Helm（否则复制出的旧版本一直留着，下一次纠正就
	// 按它来） ---
	copyAsLatest(old)
	rec = restored("after a copied older record without drift", rec)

	// --- 5. 复制之后升级失败：Helm 的失败回滚恢复“上一个 deployed 的版本”，即复制出的旧内容。绑定清空，漂移
	// 检查不采信，输入不变的 Apply 照样升级 ---
	copyAsLatest(old)
	res, err = member.Apply(ctx, req(failingDigest, map[string]any{"message": "broken"}), rec)
	if component.ReasonFor(err) != component.ReasonRolledBack {
		t.Fatalf("failing upgrade over a copied older record = %v (%+v)", err, res.Conditions)
	}
	if got := message(); got != "old-v1" {
		t.Fatalf("the rollback did not restore the copied content: message %q", got)
	}
	if res.Record.DeployedRecord != "" || res.Record.ChartDigest != v1Digest {
		t.Fatalf("record after a rollback onto other content = %+v, want no deployed record", res.Record)
	}
	refused("after a rollback onto a copied older record", res.Record, "does not know which Helm record it deployed last")
	rec = restored("after a rollback onto a copied older record", res.Record)

	// --- 6. 原地改写最新一条（版本号不变）为第 1 版的内容：版本号对得上，内容不是平台最后部署的那一条 ---
	lastRec, err := st.Last(rel)
	if err != nil {
		t.Fatal(err)
	}
	overwritten := *old
	overwritten.Version = lastRec.(*release.Release).Version
	overwritten.Info = lastRec.(*release.Release).Info
	overwritten.Labels = lastRec.(*release.Release).Labels
	if err := st.Update(&overwritten); err != nil {
		t.Fatal(err)
	}
	if int(rec.HelmRevision) != overwritten.Version {
		t.Fatalf("record revision %d, latest %d", rec.HelmRevision, overwritten.Version)
	}
	cr = refused("after the latest record was overwritten with older content", rec, fmt.Sprintf("revision %d", overwritten.Version))
	rec = restored("after the latest record was overwritten with older content", cr.Record)

	// --- 7–9. 复核 S13 的复核：Helm 的回滚按 Secret 名 sh.helm.release.v1.<release>.v<N> 读目标，按标签列出来的
	// 历史却按记录里的版本号排序，两者之间没有约束。把部署着的第 N 版复制到 .vN-copy（解出来仍是第 N 版），
	// 再把 .vN 改写成更早的 old-v1 内容（仍是平台写过的），然后删掉 probe-config 引出纠正。第 7 轮 .vN 解出来
	// 是更早的那个版本号（与原来那条重复），第 8 轮另删掉原来那条（版本号不重复），第 9 轮 .vN 解出来也是第 N 版
	// 但去掉了标签（不出现在历史里）。三轮里按标签列出来的最新一条都正是平台最后部署的那一版，复核时的复现里
	// 漂移检查据此纠正、报 Corrected，Helm 再应用的却是 old-v1。现在漂移检查不纠正（probe-config 不能以 old-v1
	// 回来）、不报 Corrected、置 NeedsApply，Apply 同样在动手之前停下；清理之后纠正与 Apply 照常 ---
	drv := driver.NewSecrets(cs.CoreV1().Secrets(ns))
	key := func(v int) string { return fmt.Sprintf("sh.helm.release.v1.%s.v%d", rel, v) }
	byKey := func(v int) *release.Release {
		t.Helper()
		got, err := st.Get(rel, v)
		if err != nil {
			t.Fatal(err)
		}
		return got.(*release.Release)
	}
	oldDigest, err := helmx.RecordDigest(old)
	if err != nil {
		t.Fatal(err)
	}
	// olderThan 返回第 n 版之前、内容是 old-v1 的最新一个版本号（它的摘要在 Record.ReleaseRecords 里）。
	olderThan := func(n int, trusted []string) int {
		t.Helper()
		hist, err := st.History(rel)
		if err != nil {
			t.Fatal(err)
		}
		best := 0
		for _, h := range hist {
			r := h.(*release.Release)
			if d, err := helmx.RecordDigest(r); err == nil && d == oldDigest && r.Version < n && r.Version > best {
				best = r.Version
			}
		}
		if best == 0 || !slices.Contains(trusted, oldDigest) {
			t.Fatalf("no trusted old-v1 record before revision %d is left in the history", n)
		}
		return best
	}
	unlabel := func(name string) {
		t.Helper()
		s, err := cs.CoreV1().Secrets(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		s.Labels = nil
		if _, err := cs.CoreV1().Secrets(ns).Update(ctx, s, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	for _, variant := range []struct {
		desc string
		want string
	}{
		{"duplicate revision", "several Helm records claim"},
		{"older record dropped", "does not hold the record listed"},
		{"unlabeled", "does not hold the record listed"},
	} {
		when := "after the deployed record was renamed (" + variant.desc + ")"
		n := int(rec.HelmRevision)
		if latestVersion() != n {
			t.Fatalf("%s: latest revision %d, record %d", when, latestVersion(), n)
		}
		m := olderThan(n, rec.ReleaseRecords)
		deployed, older := byKey(n), byKey(m)
		if err := drv.Create(key(n)+"-copy", deployed); err != nil {
			t.Fatal(err)
		}
		switch variant.desc {
		case "duplicate revision":
			err = drv.Update(key(n), older)
		case "older record dropped":
			if err = drv.Update(key(n), older); err == nil {
				_, err = drv.Delete(key(m))
			}
		case "unlabeled":
			patched := *older
			patched.Version = n
			if err = drv.Update(key(n), &patched); err == nil {
				unlabel(key(n))
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		// 前提：按标签列出来的最新一条仍是平台最后部署的那一版（只比它的检查挡不住）。
		if last, err := st.Last(rel); err != nil {
			t.Fatal(err)
		} else if d, err := helmx.RecordDigest(last.(*release.Release)); err != nil || d != rec.DeployedRecord || last.(*release.Release).Version != n {
			t.Fatalf("%s: the latest listed record is not the deployed one (%s, %v): the scenario does not reproduce the review", when, d, err)
		}
		if err := c.Delete(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "probe-config"}}); err != nil {
			t.Fatal(err)
		}
		cr := refused(when, rec, variant.want)
		if got := message(); got != "<missing>" {
			t.Fatalf("%s: the check re-created probe-config: message %q", when, got)
		}
		before := latestVersion()
		if res, err := member.Apply(ctx, cur, cr.Record); component.ReasonFor(err) != component.ReasonReleaseRecordChanged || res.NoOp || latestVersion() != before {
			t.Fatalf("%s: apply = noop %v, revision %d (latest was %d), %v", when, res.NoOp, latestVersion(), before, err)
		}
		if got := message(); got != "<missing>" {
			t.Fatalf("%s: the apply re-created probe-config: message %q", when, got)
		}
		// 清理：删掉复制出的记录，.vN 放回原样（驱动按记录补回标签），删掉的那条放回去。
		if _, err := drv.Delete(key(n) + "-copy"); err != nil {
			t.Fatal(err)
		}
		if err := drv.Update(key(n), deployed); err != nil {
			t.Fatal(err)
		}
		if variant.desc == "older record dropped" {
			if err := drv.Create(key(m), older); err != nil {
				t.Fatal(err)
			}
		}
		cr, err := member.Check(ctx, cr.Record, true)
		if d := engFind(cr.Conditions, deliveryv1alpha1.ConditionDrifted); err != nil || d == nil || d.Reason != component.ReasonCorrected || !cr.Corrected || cr.NeedsApply ||
			int(cr.Record.HelmRevision) != n+1 || cr.Record.DeployedRecord != rec.DeployedRecord {
			t.Fatalf("%s: check after the records were restored = %+v (corrected %v, revision %d), %v", when, cr.Conditions, cr.Corrected, cr.Record.HelmRevision, err)
		}
		if got := message(); got != "current" {
			t.Fatalf("%s: the correction after the records were restored brought back message %q", when, got)
		}
		rec = cr.Record
	}

	// --- 10. 纵深防御：Reapply 成功返回之后、rebind 读回记录之前，有人把 old-v1 复制成 deployed 的最新一版。
	// 纠正本身再应用的是部署着的那一版（probe-config 回到 current），但读回的最新一条不再是它：不报 Corrected
	// 与新的 HelmRevision，报 ReleaseRecordChanged 并置 NeedsApply，绑定清空，Apply 随即升级回来 ---
	if err := c.Delete(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "probe-config"}}); err != nil {
		t.Fatal(err)
	}
	before := latestVersion()
	afterAction = func() { copyAsLatest(old) }
	cr, err = member.Check(ctx, rec, true)
	if afterAction != nil {
		t.Fatal("the drift check did not run a correction")
	}
	if d := engFind(cr.Conditions, deliveryv1alpha1.ConditionDrifted); err != nil || d == nil || d.Status != metav1.ConditionTrue ||
		d.Reason != component.ReasonReleaseRecordChanged || !strings.Contains(d.Message, "could not be confirmed") ||
		cr.Corrected || !cr.NeedsApply || cr.Record.HelmRevision != rec.HelmRevision || cr.Record.DeployedRecord != "" {
		t.Fatalf("check with a record copied right after the correction = %+v (corrected %v, needsApply %v, revision %d, deployed %q), %v",
			cr.Conditions, cr.Corrected, cr.NeedsApply, cr.Record.HelmRevision, cr.Record.DeployedRecord, err)
	}
	if latestVersion() != before+2 {
		t.Fatalf("latest revision %d, want %d (the correction and the copy)", latestVersion(), before+2)
	}
	if got := message(); got != "current" {
		t.Fatalf("the correction re-applied message %q, want current", got)
	}
	rec = restored("after a record was copied right after a correction", cr.Record)

	// --- 11. 动作结束到读回之间有人塞进一条平台没写过的记录，清单里列着集群里别的对象 victim：rebind 曾把读回的
	// 全部记录都记成可信，下一次升级就会把 victim 当作“旧版本里有、新版本里没有”的对象，以 matr-installer 的
	// 身份删掉。现在 ReleaseRecords 只认动作之前可信的与 Helm 在动作里写下的（helmx.Result.Written），绑定清空；
	// 之后漂移检查与 Apply 都在动手之前停下，victim 留着；删掉那条记录之后照常 ---
	victim := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "victim"}}
	if err := c.Create(ctx, victim); err != nil {
		t.Fatal(err)
	}
	victimExists := func(when string) {
		t.Helper()
		if err := c.Get(ctx, client.ObjectKeyFromObject(victim), &corev1.ConfigMap{}); err != nil {
			t.Fatalf("%s: victim: %v", when, err)
		}
	}
	plantedVersion, plantedDigest := 0, ""
	afterAction = func() {
		last, err := st.Last(rel)
		if err != nil {
			t.Error(err)
			return
		}
		cp := *last.(*release.Release)
		cp.Version++
		cp.Info = &release.Info{Status: rcommon.StatusDeployed, Description: "planted"}
		cp.Manifest += "---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: victim\n  namespace: default\n"
		if err := st.Create(&cp); err != nil {
			t.Error(err)
			return
		}
		plantedVersion = cp.Version
		if plantedDigest, err = helmx.RecordDigest(&cp); err != nil {
			t.Error(err)
		}
	}
	next := req(v1Digest, map[string]any{"message": "next"})
	res, err = member.Apply(ctx, next, rec)
	if err != nil || afterAction != nil || plantedDigest == "" {
		t.Fatalf("upgrade with a record planted before the read-back = %+v, %v (planted %v)", res.Conditions, err, plantedDigest != "")
	}
	if slices.Contains(res.Record.ReleaseRecords, plantedDigest) || res.Record.DeployedRecord != "" || len(res.Record.ReleaseRecords) == 0 {
		t.Fatalf("record after a planted read-back = %+v, want the planted record untrusted and no deployed record", res.Record)
	}
	cr, err = member.Check(ctx, res.Record, true)
	if d := engFind(cr.Conditions, deliveryv1alpha1.ConditionDrifted); err != nil || d == nil || d.Status != metav1.ConditionTrue ||
		d.Reason != component.ReasonReleaseRecordChanged || !strings.Contains(d.Message, fmt.Sprintf("revision(s) %d", plantedVersion)) || cr.Corrected || !cr.NeedsApply {
		t.Fatalf("check after a planted read-back = %+v, %v", cr.Conditions, err)
	}
	before = latestVersion()
	for _, in := range []component.Request{next, cur} {
		if res, err := member.Apply(ctx, in, cr.Record); component.ReasonFor(err) != component.ReasonReleaseRecordChanged || res.NoOp || latestVersion() != before {
			t.Fatalf("apply after a planted read-back = noop %v, revision %d (latest was %d), %v", res.NoOp, latestVersion(), before, err)
		}
	}
	victimExists("after the applies refused")
	if _, err := st.Delete(rel, plantedVersion); err != nil {
		t.Fatal(err)
	}
	restored("after the planted record was removed", cr.Record)
	victimExists("after the planted record was removed")
}

// engHelmRollback 以 envtest 的管理员身份做一次 helm rollback（Helm SDK 的 Rollback，取 CLI 的默认值：
// ServerSideApply auto、跑钩子），回到 release 的第 version 版。
func engHelmRollback(ctx context.Context, t *testing.T, env *envtest.Environment, ns, rel string, version int) {
	t.Helper()
	kc := filepath.Join(t.TempDir(), "kubeconfig")
	if err := os.WriteFile(kc, env.KubeConfig, 0o600); err != nil {
		t.Fatal(err)
	}
	flags := genericclioptions.NewConfigFlags(false)
	flags.KubeConfig, flags.Namespace = &kc, &ns
	hc := action.NewConfiguration()
	if err := hc.Init(flags, ns, "secret"); err != nil {
		t.Fatal(err)
	}
	rb := action.NewRollback(hc)
	rb.Version = version
	rb.WaitStrategy = kube.HookOnlyStrategy
	rb.WaitOptions = []kube.WaitOption{kube.WithWaitContext(ctx)}
	rb.Timeout = time.Minute
	if err := rb.Run(rel); err != nil {
		t.Fatalf("helm rollback %s %d: %v", rel, version, err)
	}
}

// engCheckInstalled 核对安装后集群里的对象：CRD、命名空间、拉取凭据、chart 对象的标签、镜像与字段管理者、
// release 记录。
func engCheckInstalled(ctx context.Context, t *testing.T, c client.Client, ns string) {
	t.Helper()
	crd := &unstructured.Unstructured{}
	crd.SetGroupVersionKind(engCRDGVK)
	if err := c.Get(ctx, types.NamespacedName{Name: engCRDName}, crd); err != nil {
		t.Fatalf("CRD: %v", err)
	}
	if crd.GetLabels()[helmx.LabelExtensionName] != engBundle || crd.GetAnnotations()[helmx.AnnotationInstallationUID] != "stage1:"+engBundle {
		t.Errorf("CRD metadata = %v %v", crd.GetLabels(), crd.GetAnnotations())
	}
	if !engManagedBy(crd.GetManagedFields(), helmx.FieldManagerExtension, metav1.ManagedFieldsOperationApply) {
		t.Errorf("CRD managers = %v", engManagers(crd.GetManagedFields()))
	}
	if engManagedBy(crd.GetManagedFields(), helmx.FieldManagerHelm, "") {
		t.Error("Helm wrote the CRD (SkipCRDs is not in effect)")
	}
	nfd := &unstructured.Unstructured{}
	nfd.SetGroupVersionKind(engCRDGVK)
	if err := c.Get(ctx, types.NamespacedName{Name: engNFDCRDName}, nfd); !apierrors.IsNotFound(err) {
		t.Errorf("CRD of the disabled subchart was applied: %v", err)
	}
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: "nfd-config"}, &corev1.ConfigMap{}); !apierrors.IsNotFound(err) {
		t.Errorf("object of the disabled subchart was installed: %v", err)
	}

	var nsObj corev1.Namespace
	if err := c.Get(ctx, types.NamespacedName{Name: ns}, &nsObj); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		helmx.LabelExtensionName:             engBundle,
		"pod-security.kubernetes.io/enforce": helmx.PodSecurityRestricted,
		"pod-security.kubernetes.io/warn":    helmx.PodSecurityRestricted,
	} {
		if nsObj.Labels[k] != v {
			t.Errorf("namespace label %s = %q, want %q", k, nsObj.Labels[k], v)
		}
	}
	var pull corev1.Secret
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: helmx.RegistryPullSecretName}, &pull); err != nil {
		t.Fatalf("pull secret: %v", err)
	}
	if pull.Type != corev1.SecretTypeDockerConfigJson || len(pull.Data[corev1.DockerConfigJsonKey]) == 0 {
		t.Errorf("pull secret = %s %v", pull.Type, pull.Data)
	}

	owner := componentname.BDName(engBundle)
	checkLabels := func(o client.Object) {
		t.Helper()
		if err := c.Get(ctx, client.ObjectKeyFromObject(o), o); err != nil {
			t.Fatalf("%T %s: %v", o, o.GetName(), err)
		}
		if o.GetLabels()[helmx.LabelExtensionName] != engBundle || o.GetLabels()[helmx.LabelOwner] != owner {
			t.Errorf("%T %s labels = %v", o, o.GetName(), o.GetLabels())
		}
	}
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "probe-config"}}
	checkLabels(cm)
	if !engManagedBy(cm.GetManagedFields(), helmx.FieldManagerHelm, metav1.ManagedFieldsOperationApply) {
		t.Errorf("ConfigMap managers = %v", engManagers(cm.GetManagedFields()))
	}
	checkLabels(&rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "matr-e2e-probe-" + ns}})
	checkLabels(&rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: "matr-e2e-probe-" + ns}})
	checkLabels(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "probe-hook"}})
	probe := &unstructured.Unstructured{}
	probe.SetGroupVersionKind(engProbeGVK)
	probe.SetNamespace(ns)
	probe.SetName("probe")
	checkLabels(probe)
	cj := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "probe"}}
	checkLabels(cj)
	pod := cj.Spec.JobTemplate.Spec.Template.Spec
	if want := engEndpoint + "/images/registry.k8s.io/pause@" + engPauseImage; len(pod.Containers) != 1 || pod.Containers[0].Image != want {
		t.Errorf("CronJob image = %v, want %s", pod.Containers, want)
	}
	if len(pod.ImagePullSecrets) != 1 || pod.ImagePullSecrets[0].Name != helmx.RegistryPullSecretName {
		t.Errorf("CronJob imagePullSecrets = %v", pod.ImagePullSecrets)
	}
	if _, ok := cj.Spec.JobTemplate.Spec.Template.Labels[helmx.LabelExtensionName]; ok {
		t.Error("pod template labels were changed")
	}

	var relSecret corev1.Secret
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: "sh.helm.release.v1.e2e-probe-cluster.v1"}, &relSecret); err != nil {
		t.Fatalf("release record: %v", err)
	}
	if relSecret.Labels[helmx.LabelBundleDeployment] != owner || relSecret.Labels[helmx.LabelExtensionName] != engBundle {
		t.Errorf("release record labels = %v", relSecret.Labels)
	}
}

func engManagedBy(mf []metav1.ManagedFieldsEntry, manager string, op metav1.ManagedFieldsOperationType) bool {
	for _, m := range mf {
		if m.Manager == manager && (op == "" || m.Operation == op) {
			return true
		}
	}
	return false
}

func engManagers(mf []metav1.ManagedFieldsEntry) []string {
	var out []string
	for _, m := range mf {
		out = append(out, m.Manager+"/"+string(m.Operation))
	}
	return out
}

func engFind(cs []metav1.Condition, t string) *metav1.Condition {
	for i := range cs {
		if cs[i].Type == t {
			return &cs[i]
		}
	}
	return nil
}
