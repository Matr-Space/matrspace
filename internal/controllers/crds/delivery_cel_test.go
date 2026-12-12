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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/yaml"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	opsv1alpha1 "matrspace.com/matrspace/api/ops/v1alpha1"
	"matrspace.com/matrspace/internal/envtestutil"
)

// TestDeliveryCRDValidation 在 envtest（真实的 kube-apiserver）上检查组件类（组件包规格 §4，计划 X3-W1）
// 加进 delivery 组与 ClusterReport 的 schema 与 CEL 规则：
//   - Bundle：名字、类别、来源、release 身份、保留的 values 键（计划 XK36）、发布策略、目标、依赖、
//     应用选项与状态的限制（NewBundleProblem 整理过的问题不论 agent 写了什么都能写入）；server-side apply
//     在保留未知字段的 values 上按键归属；
//   - BundleDeployment：组件类的字段组合、由名字与摘要派生的名字、应用选项与状态；
//   - ClusterReport：agent 上报的仓库端点与签名者指纹（决定 X3-D10）；
//   - config/samples 里的 Bundle 样例。
//
// CEL 写错（未声明的字段、开销超预算、对可选字段的规则不生效）只有装进 apiserver 才看得出来，所以这里
// 不用 fake client。对象名一律由 api 包的常量拼出，常量与规则里的字面量不一致时用例失败。
func TestDeliveryCRDValidation(t *testing.T) {
	if testing.Short() {
		t.Skip("-short：跳过 envtest 校验测试")
	}
	assets := envtestutil.Assets(t)
	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{envtestutil.KernelCRDDir(t)},
		ErrorIfCRDPathMissing: true,
		BinaryAssetsDirectory: assets,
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

	s := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{
		corev1.AddToScheme, clusterv1alpha1.AddToScheme, deliveryv1alpha1.AddToScheme,
	} {
		if err := add(s); err != nil {
			t.Fatal(err)
		}
	}
	c, err := client.New(cfg, client.Options{Scheme: s})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)

	t.Run("Bundle", func(t *testing.T) { dcTestBundle(ctx, t, c) })
	t.Run("BundleStatus", func(t *testing.T) { dcTestBundleStatus(ctx, t, c) })
	t.Run("BundleServerSideApply", func(t *testing.T) { dcTestBundleApply(ctx, t, c) })
	t.Run("BundleDeployment", func(t *testing.T) { dcTestComponentBD(ctx, t, c) })
	t.Run("ClusterReport", func(t *testing.T) { dcTestClusterReport(ctx, t, c) })
	t.Run("sample", func(t *testing.T) { dcTestSample(ctx, t, c) })
}

func dcDigest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// dcValues 把 JSON 文本包成 HelmValues。
func dcValues(doc string) *deliveryv1alpha1.HelmValues {
	return &deliveryv1alpha1.HelmValues{RawExtension: runtime.RawExtension{Raw: []byte(doc)}}
}

// dcBundle 返回物化器会写出的那种成员集群侧内置 Bundle（组件包规格 §6.3），mut 再改它的 spec。
func dcBundle(name string, mut func(*deliveryv1alpha1.BundleSpec)) *deliveryv1alpha1.Bundle {
	obj := &deliveryv1alpha1.Bundle{
		ObjectMeta: metav1.ObjectMeta{
			Name:   name,
			Labels: map[string]string{deliveryv1alpha1.LabelBuiltin: "true"},
			Annotations: map[string]string{
				deliveryv1alpha1.AnnotationBundleSide:     string(deliveryv1alpha1.BundleSideCluster),
				deliveryv1alpha1.AnnotationPodSecurity:    string(deliveryv1alpha1.PodSecurityRestricted),
				deliveryv1alpha1.AnnotationReleaseVersion: "v0.3.0",
				deliveryv1alpha1.AnnotationManifestDigest: dcDigest("manifest"),
			},
		},
		Spec: deliveryv1alpha1.BundleSpec{
			Class: deliveryv1alpha1.BundleClassComponent,
			Source: deliveryv1alpha1.BundleSource{OCI: &deliveryv1alpha1.OCISource{
				Repository: "charts/" + name + deliveryv1alpha1.ClusterReleaseSuffix, Digest: dcDigest(name),
				ArtifactType: deliveryv1alpha1.ArtifactTypeHelmChart,
			}},
			Helm: deliveryv1alpha1.BundleHelm{
				ReleaseName: name + deliveryv1alpha1.ClusterReleaseSuffix,
				Namespace:   deliveryv1alpha1.ExtensionNamespacePrefix + name,
			},
			Targets: deliveryv1alpha1.BundleTargets{ClusterSelector: &metav1.LabelSelector{}, ExcludeClusters: []string{"edge-3"}},
			ApplyOptions: &deliveryv1alpha1.ApplyOptions{
				ForceConflicts: new(true), DriftCorrection: deliveryv1alpha1.DriftCorrectionEnabled,
				DeletionPolicy: deliveryv1alpha1.DeletionPolicyDelete, Timeout: &metav1.Duration{Duration: deliveryv1alpha1.DefaultComponentTimeout},
				HealthChecks: deliveryv1alpha1.HealthChecksDefault, RollbackOnFailure: new(true),
			},
			Rollout: &deliveryv1alpha1.RolloutSpec{Strategy: deliveryv1alpha1.RolloutAllAtOnce},
		},
	}
	if mut != nil {
		mut(&obj.Spec)
	}
	return obj
}

func dcTestBundle(ctx context.Context, t *testing.T, c client.Client) {
	hubSide := func(name string) *deliveryv1alpha1.Bundle {
		b := dcBundle(name, func(s *deliveryv1alpha1.BundleSpec) {
			s.Helm.ReleaseName = name
			s.Targets = deliveryv1alpha1.BundleTargets{Clusters: []string{"hub"}}
		})
		b.Annotations[deliveryv1alpha1.AnnotationBundleSide] = string(deliveryv1alpha1.BundleSideHub)
		return b
	}
	tooMany := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("c%d", i)
		}
		return out
	}
	name50 := strings.Repeat("a", 50)

	cases := []struct {
		name string
		obj  *deliveryv1alpha1.Bundle
		want string
	}{
		{"member side with values", dcBundle("metrics", func(s *deliveryv1alpha1.BundleSpec) {
			// 保留键只在顶层与 global 下：更深处叫 matrspace 的键是 chart 自己的事。
			s.Helm.Values = dcValues(`{"replicas":2,"global":{"imagePullPolicy":"IfNotPresent"},"vmagent":{"matrspace":{"x":1}}}`)
			s.Compatibility = &deliveryv1alpha1.Compatibility{AgentContract: 1, KubernetesVersions: ">=1.36.0-0 <1.38.0-0"}
			s.DependsOn = []string{"gpu"}
			s.Priority = 10
		}), ""},
		{"hub side", hubSide("observability-backend"), ""},
		{"hub side with a 50-character name", hubSide(name50), ""},
		{"minimal", dcBundle("e2e-probe", func(s *deliveryv1alpha1.BundleSpec) {
			s.ApplyOptions, s.Rollout, s.Targets = nil, nil, deliveryv1alpha1.BundleTargets{}
		}), ""},
		{"timeout at the limit", dcBundle("slow", func(s *deliveryv1alpha1.BundleSpec) {
			s.ApplyOptions.Timeout = &metav1.Duration{Duration: deliveryv1alpha1.MaxComponentTimeout}
		}), ""},

		// 名字（RFC 0002 §6.2、RFC 0003 §3.8）。
		{"name too long", hubSide(strings.Repeat("a", 51)), "Bundle names are DNS labels of at most 50 characters"},
		{"name ending in -cluster", dcBundle("gpu-cluster", nil), "do not end in -cluster"},
		{"name with a dot", dcBundle("component.gpu", nil), "Bundle names are DNS labels"},
		// 成员集群侧的 release 名 <名>-cluster 要放得进 Helm 的 53 个字符。
		{"member-side release name too long", dcBundle(name50, nil), "spec.helm.releaseName"},

		// 类别与来源（决定 X3-D3）。
		{"class Extension", dcBundle("ext", func(s *deliveryv1alpha1.BundleSpec) { s.Class = deliveryv1alpha1.BundleClassExtension }),
			"v0.3.0 serves Bundles of class Component only"},
		{"class System", dcBundle("sys", func(s *deliveryv1alpha1.BundleSpec) { s.Class = deliveryv1alpha1.BundleClassSystem }),
			"v0.3.0 serves Bundles of class Component only"},
		{"generated source", dcBundle("gen", func(s *deliveryv1alpha1.BundleSpec) {
			s.Source = deliveryv1alpha1.BundleSource{Generated: &deliveryv1alpha1.GeneratedSource{
				Digest: dcDigest("x"), Encoding: deliveryv1alpha1.EncodingGzipJSON,
				Parts: []deliveryv1alpha1.GeneratedPart{{ConfigMapName: "bdc-" + dcDigest("p")[7:27], Digest: dcDigest("p"), Size: 1}},
			}}
		}), "Component bundles use source.oci"},
		{"both sources", dcBundle("both", func(s *deliveryv1alpha1.BundleSpec) {
			s.Source.Generated = &deliveryv1alpha1.GeneratedSource{
				Digest: dcDigest("x"), Encoding: deliveryv1alpha1.EncodingGzipJSON,
				Parts: []deliveryv1alpha1.GeneratedPart{{ConfigMapName: "bdc-" + dcDigest("p")[7:27], Digest: dcDigest("p"), Size: 1}},
			}
		}), "source carries exactly one of generated and oci"},
		{"digest is a tag", dcBundle("tagged", func(s *deliveryv1alpha1.BundleSpec) { s.Source.OCI.Digest = "latest" }),
			"spec.source.oci.digest"},
		{"repository with upper case", dcBundle("upper", func(s *deliveryv1alpha1.BundleSpec) { s.Source.OCI.Repository = "Charts/X" }),
			"spec.source.oci.repository"},
		{"repository with a host", dcBundle("hosted", func(s *deliveryv1alpha1.BundleSpec) {
			s.Source.OCI.Repository = "registry.example.com:5000/charts/x"
		}), "spec.source.oci.repository"},
		{"manifests artifact", dcBundle("manifests", func(s *deliveryv1alpha1.BundleSpec) { s.Source.OCI.ArtifactType = "manifests" }),
			"spec.source.oci.artifactType"},

		// release 身份（RFC 0003 §12.3 第 1 条；决定 X3-D5）。
		{"foreign release name", dcBundle("rel", func(s *deliveryv1alpha1.BundleSpec) { s.Helm.ReleaseName = "prometheus" }),
			"spec.helm.releaseName must be <bundle name>-cluster"},
		{"namespace of another bundle", dcBundle("ns", func(s *deliveryv1alpha1.BundleSpec) { s.Helm.Namespace = "matr-ext-other" }),
			"spec.helm.namespace must be matr-ext-<bundle name>"},
		{"namespace kube-system", dcBundle("kube", func(s *deliveryv1alpha1.BundleSpec) { s.Helm.Namespace = "kube-system" }),
			"spec.helm.namespace"},

		// 平台保留的 values 键（计划 XK36）。
		{"values set matrspace", dcBundle("v1", func(s *deliveryv1alpha1.BundleSpec) {
			s.Helm.Values = dcValues(`{"matrspace":{"imageRegistry":"evil.example.com"}}`)
		}), "values must not set matrspace"},
		{"values set an empty matrspace", dcBundle("v2", func(s *deliveryv1alpha1.BundleSpec) { s.Helm.Values = dcValues(`{"matrspace":{}}`) }),
			"values must not set matrspace"},
		{"values set matrspace to a string", dcBundle("v3", func(s *deliveryv1alpha1.BundleSpec) { s.Helm.Values = dcValues(`{"matrspace":"x"}`) }),
			"spec.helm.values.matrspace"},
		{"values set global.matrspace", dcBundle("v4", func(s *deliveryv1alpha1.BundleSpec) {
			s.Helm.Values = dcValues(`{"global":{"a":1,"matrspace":{"imagePullSecrets":[]}}}`)
		}), "values must not set global.matrspace"},
		{"global is not an object", dcBundle("v5", func(s *deliveryv1alpha1.BundleSpec) { s.Helm.Values = dcValues(`{"global":"x"}`) }),
			"spec.helm.values.global"},
		{"values are a list", dcBundle("v6", func(s *deliveryv1alpha1.BundleSpec) { s.Helm.Values = dcValues(`[1,2]`) }),
			"spec.helm.values"},

		// 发布、目标、依赖、兼容性与应用选项。
		{"batched rollout", dcBundle("batched", func(s *deliveryv1alpha1.BundleSpec) { s.Rollout.Strategy = deliveryv1alpha1.RolloutBatched }),
			"Batched rollout arrives in v0.6"},
		{"unknown rollout", dcBundle("canary", func(s *deliveryv1alpha1.BundleSpec) { s.Rollout.Strategy = "Canary" }),
			"spec.rollout.strategy"},
		{"cluster name not a DNS label", dcBundle("t1", func(s *deliveryv1alpha1.BundleSpec) { s.Targets.Clusters = []string{"Prod"} }),
			"spec.targets.clusters[0]"},
		{"too many clusters", dcBundle("t2", func(s *deliveryv1alpha1.BundleSpec) { s.Targets.Clusters = tooMany(501) }),
			"spec.targets.clusters"},
		{"duplicate excluded cluster", dcBundle("t3", func(s *deliveryv1alpha1.BundleSpec) { s.Targets.ExcludeClusters = []string{"a", "a"} }),
			"Duplicate value"},
		{"depends on itself", dcBundle("self", func(s *deliveryv1alpha1.BundleSpec) { s.DependsOn = []string{"x", "self"} }),
			"a Bundle cannot depend on itself"},
		{"too many dependencies", dcBundle("deps", func(s *deliveryv1alpha1.BundleSpec) { s.DependsOn = tooMany(9) }),
			"spec.dependsOn"},
		{"kubernetesVersions with a stray character", dcBundle("k8s", func(s *deliveryv1alpha1.BundleSpec) {
			s.Compatibility = &deliveryv1alpha1.Compatibility{KubernetesVersions: ">=1.36; rm -rf"}
		}), "spec.compatibility.kubernetesVersions"},
		{"timeout over 30m", dcBundle("to1", func(s *deliveryv1alpha1.BundleSpec) {
			s.ApplyOptions.Timeout = &metav1.Duration{Duration: deliveryv1alpha1.MaxComponentTimeout + time.Second}
		}), "timeout must be greater than 0 and at most 30m"},
		{"zero timeout", dcBundle("to2", func(s *deliveryv1alpha1.BundleSpec) { s.ApplyOptions.Timeout = &metav1.Duration{} }),
			"timeout must be greater than 0 and at most 30m"},
		{"unknown health checks", dcBundle("hc", func(s *deliveryv1alpha1.BundleSpec) { s.ApplyOptions.HealthChecks = "Strict" }),
			"spec.applyOptions.healthChecks"},
	}
	for _, tc := range cases {
		mcExpect(t, tc.name, c.Create(ctx, tc.obj), tc.want)
	}

	// values 原样保存：未声明的键（含更深处的 matrspace）不被剪掉。
	var got deliveryv1alpha1.Bundle
	if err := c.Get(ctx, client.ObjectKey{Name: "metrics"}, &got); err != nil {
		t.Fatal(err)
	}
	dcSameJSON(t, "读回的 values", got.Spec.Helm.Values.Raw,
		`{"replicas":2,"global":{"imagePullPolicy":"IfNotPresent"},"vmagent":{"matrspace":{"x":1}}}`)
	if got.Spec.Targets.ClusterSelector == nil {
		t.Fatal("clusterSelector {} 读回后不应变成不写：{} 表示每个非 Hub 集群")
	}

	// 不在 schema 里的 source.inline 被剪掉，剩下的空 source 被拒绝（v0.3.0 没有内联来源，决定 X3-D3）。
	inline := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": deliveryv1alpha1.GroupVersion.String(), "kind": "Bundle",
		"metadata": map[string]any{"name": "inline"},
		"spec": map[string]any{
			"class":   "Component",
			"source":  map[string]any{"inline": map[string]any{"objects": []any{}}},
			"helm":    map[string]any{"releaseName": "inline-cluster", "namespace": "matr-ext-inline"},
			"targets": map[string]any{},
		},
	}}
	mcExpect(t, "inline source", c.Create(ctx, inline), "spec.source")

	// 类别不可变；spec 不能整个删掉（类别不可变的转换规则要两边都有 spec）。
	reclassed := got.DeepCopy()
	reclassed.Spec.Class = deliveryv1alpha1.BundleClassExtension
	mcExpect(t, "change class", c.Update(ctx, reclassed), "class is immutable")
	mcExpect(t, "delete the whole spec", c.Patch(ctx, got.DeepCopy(), mcMergePatch(`{"spec":null}`)), "spec: Required value")
	// 更新时同样拒绝保留键：物化器合并管理员覆盖时出错，也写不进去。
	mcExpect(t, "add matrspace on update", c.Patch(ctx, got.DeepCopy(), mcMergePatch(`{"spec":{"helm":{"values":{"matrspace":{"a":1}}}}}`)),
		"values must not set matrspace")
	mcExpect(t, "change values", c.Patch(ctx, got.DeepCopy(), mcMergePatch(`{"spec":{"helm":{"values":{"replicas":3}}}}`)), "")
	// metav1.Duration 在 schema 里只是字符串；解析不了的值由规则里的 duration() 拒绝。
	mcExpect(t, "timeout not a duration", c.Patch(ctx, got.DeepCopy(), mcMergePatch(`{"spec":{"applyOptions":{"timeout":"soon"}}}`)),
		"spec.applyOptions.timeout")
}

func dcTestBundleStatus(ctx context.Context, t *testing.T, c client.Client) {
	obj := dcBundle("status", nil)
	if err := c.Create(ctx, obj); err != nil {
		t.Fatal(err)
	}
	now := metav1.Now()
	obj.Status = deliveryv1alpha1.BundleStatus{
		ObservedGeneration: obj.Generation,
		Conditions: []metav1.Condition{
			{Type: deliveryv1alpha1.BundleConditionResolved, Status: metav1.ConditionTrue, Reason: deliveryv1alpha1.BundleReasonResolved, LastTransitionTime: now},
			{Type: deliveryv1alpha1.BundleConditionReady, Status: metav1.ConditionFalse, Reason: deliveryv1alpha1.BundleReasonClustersFailed, LastTransitionTime: now},
		},
		Rollout: &deliveryv1alpha1.BundleRollout{UpdateRevision: "0a1b2c3d4e", Phase: deliveryv1alpha1.RolloutProgressing},
		Summary: &deliveryv1alpha1.BundleSummary{Targeted: 3, Updated: 2, Ready: 1, Failed: 1, Skipped: 1},
		Problems: []deliveryv1alpha1.BundleProblem{
			{Cluster: "edge-1", State: deliveryv1alpha1.BundleProblemSkipped, Reason: deliveryv1alpha1.TargetReasonIncompatibleKubernetesVersion,
				Message: "1.35.4 does not satisfy >=1.36.0-0 <1.38.0-0"},
			{Cluster: "prod-2", State: deliveryv1alpha1.BundleProblemFailed, Reason: deliveryv1alpha1.ReasonSignatureInvalid},
		},
	}
	mcExpect(t, "write status", c.Status().Update(ctx, obj), "")
	var got deliveryv1alpha1.Bundle
	if err := c.Get(ctx, client.ObjectKeyFromObject(obj), &got); err != nil {
		t.Fatal(err)
	}
	if got.Status.Summary == nil || got.Status.Summary.Targeted != 3 || len(got.Status.Problems) != 2 {
		t.Fatalf("状态没有原样保存：%+v", got.Status)
	}

	cases := []struct {
		name string
		mut  func(*deliveryv1alpha1.BundleStatus)
		want string
	}{
		{"two problems for one cluster", func(st *deliveryv1alpha1.BundleStatus) {
			st.Problems = append(st.Problems, deliveryv1alpha1.BundleProblem{Cluster: "edge-1", State: deliveryv1alpha1.BundleProblemHeld, Reason: "X"})
		}, "Duplicate value"},
		{"more than 50 problems", func(st *deliveryv1alpha1.BundleStatus) {
			st.Problems = nil
			for i := range 51 {
				st.Problems = append(st.Problems, deliveryv1alpha1.BundleProblem{Cluster: fmt.Sprintf("c%d", i), State: deliveryv1alpha1.BundleProblemUnreachable, Reason: "Disconnected"})
			}
		}, "status.problems"},
		{"unknown problem state", func(st *deliveryv1alpha1.BundleStatus) { st.Problems[0].State = "Pending" }, "status.problems[0].state"},
		{"reason with a space", func(st *deliveryv1alpha1.BundleStatus) { st.Problems[0].Reason = "not camel" }, "status.problems[0].reason"},
		// metav1.Condition 允许 1024 个字符的原因：agent 的条件原因原样抄过来就会让整个状态写入被拒。
		{"agent reason of 1024 characters", func(st *deliveryv1alpha1.BundleStatus) {
			st.Problems[1].Reason = strings.Repeat("Reason", 170) + "Okay"
		}, "status.problems[1].reason"},
		{"long message", func(st *deliveryv1alpha1.BundleStatus) { st.Problems[0].Message = strings.Repeat("x", 257) }, "status.problems[0].message"},
		{"negative count", func(st *deliveryv1alpha1.BundleStatus) { st.Summary.Failed = -1 }, "status.summary.failed"},
		{"revision is not 10 hex digits", func(st *deliveryv1alpha1.BundleStatus) { st.Rollout.UpdateRevision = "0a1b2c3d4e5f" }, "status.rollout.updateRevision"},
		{"paused phase", func(st *deliveryv1alpha1.BundleStatus) { st.Rollout.Phase = "Paused" }, "status.rollout.phase"},
	}
	for _, tc := range cases {
		bad := got.DeepCopy()
		tc.mut(&bad.Status)
		mcExpect(t, tc.name, c.Status().Update(ctx, bad), tc.want)
	}

	// 经 NewBundleProblem 整理过的问题必能写进去，不论 agent 写了什么：超长或不合格式的原因换成 Unknown，
	// 超长的消息按字符截断（256 个汉字也收下，apiserver 的 maxLength 数的是字符）。
	sane := got.DeepCopy()
	sane.Status.Problems = []deliveryv1alpha1.BundleProblem{
		deliveryv1alpha1.NewBundleProblem("edge-1", deliveryv1alpha1.BundleProblemFailed,
			strings.Repeat("Reason", 170)+"Okay", strings.Repeat("中", 32768)),
		deliveryv1alpha1.NewBundleProblem("prod-2", deliveryv1alpha1.BundleProblemHeld, "Held: by agent", strings.Repeat("x", 300)),
		deliveryv1alpha1.NewBundleProblem("prod-3", deliveryv1alpha1.BundleProblemFailed,
			"A"+strings.Repeat("b", deliveryv1alpha1.BundleProblemReasonMaxLength-1), strings.Repeat("中", deliveryv1alpha1.BundleProblemMessageMaxLength)),
	}
	mcExpect(t, "problems built by NewBundleProblem", c.Status().Update(ctx, sane), "")
	if err := c.Get(ctx, client.ObjectKeyFromObject(obj), &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Status.Problems, sane.Status.Problems) {
		t.Fatalf("整理过的问题没有原样保存：%+v", got.Status.Problems)
	}
}

// dcTestBundleApply 按物化器与状态循环的用法做 server-side apply（组件包规格 §6.3、§6.6）：values 在保留
// 未知字段的子树里按键归属，物化器下一次不再写的键被删掉；Resolved 与 Ready 两个条件由两个字段管理者
// 分别写，互不覆盖。
func dcTestBundleApply(ctx context.Context, t *testing.T, c client.Client) {
	apply := func(obj *deliveryv1alpha1.Bundle, values string) error {
		obj = obj.DeepCopy()
		obj.TypeMeta = metav1.TypeMeta{APIVersion: deliveryv1alpha1.GroupVersion.String(), Kind: "Bundle"}
		obj.Spec.Helm.Values = dcValues(values)
		data, err := json.Marshal(obj)
		if err != nil {
			return err
		}
		return c.Patch(ctx, obj, client.RawPatch(types.ApplyPatchType, data),
			client.FieldOwner(deliveryv1alpha1.FieldManagerBuiltinBundles), client.ForceOwnership)
	}
	obj := dcBundle("applied", nil)
	mcExpect(t, "first apply", apply(obj, `{"a":1,"b":{"c":2},"global":{"g":true}}`), "")
	mcExpect(t, "second apply", apply(obj, `{"a":1,"global":{"h":"x"}}`), "")
	var got deliveryv1alpha1.Bundle
	if err := c.Get(ctx, client.ObjectKeyFromObject(obj), &got); err != nil {
		t.Fatal(err)
	}
	dcSameJSON(t, "第二次 apply 之后的 values", got.Spec.Helm.Values.Raw, `{"a":1,"global":{"h":"x"}}`)
	mcExpect(t, "apply matrspace", apply(obj, `{"matrspace":{"bundle":"applied"}}`), "values must not set matrspace")

	applyStatus := func(manager string, cond metav1.Condition) error {
		u := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": deliveryv1alpha1.GroupVersion.String(), "kind": "Bundle",
			"metadata": map[string]any{"name": obj.Name},
			"status": map[string]any{"conditions": []any{map[string]any{
				"type": cond.Type, "status": string(cond.Status), "reason": cond.Reason, "message": "",
				"lastTransitionTime": metav1.Now().UTC().Format(time.RFC3339),
			}}},
		}}
		data, err := json.Marshal(u.Object)
		if err != nil {
			return err
		}
		return c.Status().Patch(ctx, u, client.RawPatch(types.ApplyPatchType, data), client.FieldOwner(manager), client.ForceOwnership)
	}
	mcExpect(t, "materializer status", applyStatus(deliveryv1alpha1.FieldManagerBuiltinBundles,
		metav1.Condition{Type: deliveryv1alpha1.BundleConditionResolved, Status: metav1.ConditionTrue, Reason: deliveryv1alpha1.BundleReasonResolved}), "")
	mcExpect(t, "status loop", applyStatus("matr-content-controller",
		metav1.Condition{Type: deliveryv1alpha1.BundleConditionReady, Status: metav1.ConditionTrue, Reason: deliveryv1alpha1.BundleReasonAllClustersReady}), "")
	if err := c.Get(ctx, client.ObjectKeyFromObject(obj), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Status.Conditions) != 2 {
		t.Fatalf("两个字段管理者的条件应并存：%+v", got.Status.Conditions)
	}
}

func dcTestComponentBD(ctx context.Context, t *testing.T, c client.Client) {
	const ns = "matr-cluster-x3"
	if err := c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}); err != nil {
		t.Fatal(err)
	}
	epoch := opsv1alpha1.EpochRef{Sequence: 1, ID: "6c1f4b2e9a7d"}
	generated := &deliveryv1alpha1.GeneratedSource{
		Digest: dcDigest("all"), Encoding: deliveryv1alpha1.EncodingGzipJSON,
		Parts: []deliveryv1alpha1.GeneratedPart{{ConfigMapName: deliveryv1alpha1.ContentConfigMapPrefix + dcDigest("p0")[7:27], Digest: dcDigest("p0"), Size: 100}},
	}
	// bd 返回内容控制器会为成员集群写出的组件类 BundleDeployment（组件包规格 §6.5）。
	bd := func(b string, mut func(*deliveryv1alpha1.BundleDeploymentSpec)) *deliveryv1alpha1.BundleDeployment {
		vd := dcDigest("values-" + b)
		obj := &deliveryv1alpha1.BundleDeployment{
			ObjectMeta: metav1.ObjectMeta{
				Name: deliveryv1alpha1.ComponentBDPrefix + b, Namespace: ns,
				Labels:     map[string]string{deliveryv1alpha1.LabelBundle: b},
				Finalizers: []string{deliveryv1alpha1.AgentCleanupFinalizer},
			},
			Spec: deliveryv1alpha1.BundleDeploymentSpec{
				Class: deliveryv1alpha1.BundleClassComponent, Epoch: epoch,
				BundleRef: &deliveryv1alpha1.BundleRef{Name: b, UID: "5d1c6c1e-0f3b-4a3c-9d55-0a4c2f8b7e11", Revision: "0a1b2c3d4e"},
				Source: deliveryv1alpha1.BundleSource{OCI: &deliveryv1alpha1.OCISource{
					Repository: "charts/" + b, Digest: dcDigest("chart-" + b), ArtifactType: deliveryv1alpha1.ArtifactTypeHelmChart,
				}},
				Helm: &deliveryv1alpha1.BundleDeploymentHelm{
					ReleaseName: b + deliveryv1alpha1.ClusterReleaseSuffix, Namespace: deliveryv1alpha1.ExtensionNamespacePrefix + b,
					ValuesDigest: vd, ValuesSecretRef: deliveryv1alpha1.ValuesSecretPrefix + b + "-" + vd[7:19],
				},
				ApplyOptions:  &deliveryv1alpha1.ApplyOptions{ForceConflicts: new(true), Timeout: &metav1.Duration{Duration: 20 * time.Minute}},
				Priority:      10,
				Compatibility: &deliveryv1alpha1.Compatibility{AgentContract: 1, KubernetesVersions: ">=1.36.0-0 <1.38.0-0"},
			},
		}
		if mut != nil {
			mut(&obj.Spec)
		}
		return obj
	}

	cases := []struct {
		name string
		obj  *deliveryv1alpha1.BundleDeployment
		want string
	}{
		{"member", bd("observability", nil), ""},
		{"hub cluster, member side", bd("gpu", func(s *deliveryv1alpha1.BundleDeploymentSpec) {
			s.Helm.Namespace += deliveryv1alpha1.ClusterReleaseSuffix
			s.DependsOn = []string{deliveryv1alpha1.ComponentBDPrefix + "observability"}
		}), ""},
		// release 身份由 agent 核对（决定 X3-D5），CRD 不拦：kind 用例 C4 要能写出这样的对象，看 agent 拒绝它。
		{"foreign namespace is left to the agent", bd("probe", func(s *deliveryv1alpha1.BundleDeploymentSpec) { s.Helm.Namespace = "kube-system" }), ""},

		{"without helm", bd("nohelm", func(s *deliveryv1alpha1.BundleDeploymentSpec) { s.Helm = nil }),
			"Component bundle deployments carry source.oci, helm and bundleRef"},
		{"without bundleRef", bd("noref", func(s *deliveryv1alpha1.BundleDeploymentSpec) { s.BundleRef = nil }),
			"Component bundle deployments carry source.oci, helm and bundleRef"},
		{"generated instead of oci", bd("gen", func(s *deliveryv1alpha1.BundleDeploymentSpec) {
			s.Source = deliveryv1alpha1.BundleSource{Generated: generated}
		}), "Component bundle deployments carry source.oci, helm and bundleRef"},
		{"both sources", bd("both", func(s *deliveryv1alpha1.BundleDeploymentSpec) { s.Source.Generated = generated }),
			"source carries exactly one of generated and oci"},
		{"name and bundleRef differ", bd("named", func(s *deliveryv1alpha1.BundleDeploymentSpec) { s.BundleRef.Name = "other" }),
			"the name must be the lower-case class, a dot and spec.bundleRef.name"},
		{"values Secret of another digest", bd("vs", func(s *deliveryv1alpha1.BundleDeploymentSpec) {
			s.Helm.ValuesSecretRef = deliveryv1alpha1.ValuesSecretPrefix + "vs-" + dcDigest("other")[7:19]
		}), "spec.helm.valuesSecretRef must be bdv-<bundle name>-<first 12 hex digits of valuesDigest>"},
		{"values Secret without the prefix", bd("vp", func(s *deliveryv1alpha1.BundleDeploymentSpec) { s.Helm.ValuesSecretRef = "values" }),
			"spec.helm.valuesSecretRef"},
		{"bad revision", bd("rev", func(s *deliveryv1alpha1.BundleDeploymentSpec) { s.BundleRef.Revision = "HEAD" }),
			"spec.bundleRef.revision"},
		{"depends on itself", bd("selfdep", func(s *deliveryv1alpha1.BundleDeploymentSpec) {
			s.DependsOn = []string{deliveryv1alpha1.ComponentBDPrefix + "selfdep"}
		}), "a bundle deployment cannot depend on itself"},
		{"depends on a tenant shard", bd("tdep", func(s *deliveryv1alpha1.BundleDeploymentSpec) { s.DependsOn = []string{deliveryv1alpha1.TenantRoles} }),
			"spec.dependsOn[0]"},
		{"timeout over 30m", bd("slow", func(s *deliveryv1alpha1.BundleDeploymentSpec) {
			s.ApplyOptions.Timeout = &metav1.Duration{Duration: time.Hour}
		}), "timeout must be greater than 0 and at most 30m"},
		{"release name over 53 characters", bd("long", func(s *deliveryv1alpha1.BundleDeploymentSpec) {
			s.Helm.ReleaseName = strings.Repeat("r", 54)
		}), "spec.helm.releaseName"},

		// 系统类与租户类不带组件类的字段，也不带 OCI 来源。
		{"system with oci", &deliveryv1alpha1.BundleDeployment{
			ObjectMeta: metav1.ObjectMeta{Name: deliveryv1alpha1.SystemAdmin, Namespace: ns},
			Spec: deliveryv1alpha1.BundleDeploymentSpec{Class: deliveryv1alpha1.BundleClassSystem, Epoch: epoch,
				Source: deliveryv1alpha1.BundleSource{OCI: &deliveryv1alpha1.OCISource{Repository: "charts/x", Digest: dcDigest("x"), ArtifactType: deliveryv1alpha1.ArtifactTypeHelmChart}}},
		}, "only Component and Extension bundle deployments carry source.oci"},
		{"tenant with apply options", &deliveryv1alpha1.BundleDeployment{
			ObjectMeta: metav1.ObjectMeta{Name: deliveryv1alpha1.TenantRoles, Namespace: ns},
			Spec: deliveryv1alpha1.BundleDeploymentSpec{Class: deliveryv1alpha1.BundleClassTenant, Epoch: epoch,
				Source: deliveryv1alpha1.BundleSource{Generated: generated}, ApplyOptions: &deliveryv1alpha1.ApplyOptions{ForceConflicts: new(true)}},
		}, "helm, bundleRef, applyOptions and dependsOn are for Component and Extension"},
		{"tenant with a bundleRef", &deliveryv1alpha1.BundleDeployment{
			ObjectMeta: metav1.ObjectMeta{Name: deliveryv1alpha1.TenantCluster, Namespace: ns},
			Spec: deliveryv1alpha1.BundleDeploymentSpec{Class: deliveryv1alpha1.BundleClassTenant, Epoch: epoch,
				Source: deliveryv1alpha1.BundleSource{Generated: generated}, BundleRef: &deliveryv1alpha1.BundleRef{Name: "x", UID: "u", Revision: "0a1b2c3d4e"}},
		}, "helm, bundleRef, applyOptions and dependsOn are for Component and Extension"},
		{"tenant still valid", &deliveryv1alpha1.BundleDeployment{
			ObjectMeta: metav1.ObjectMeta{Name: deliveryv1alpha1.TenantWorkspaceName("shop", 0), Namespace: ns},
			Spec: deliveryv1alpha1.BundleDeploymentSpec{Class: deliveryv1alpha1.BundleClassTenant, Epoch: epoch,
				Source: deliveryv1alpha1.BundleSource{Generated: generated}},
		}, ""},
	}
	for _, tc := range cases {
		mcExpect(t, tc.name, c.Create(ctx, tc.obj), tc.want)
	}

	var obj deliveryv1alpha1.BundleDeployment
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: deliveryv1alpha1.ComponentBDPrefix + "observability"}, &obj); err != nil {
		t.Fatal(err)
	}
	now := metav1.Now()
	obj.Status = deliveryv1alpha1.BundleDeploymentStatus{
		ObservedGeneration: obj.Generation, AppliedGeneration: obj.Generation, AppliedEpoch: &obj.Spec.Epoch,
		AppliedRevision: obj.Spec.BundleRef.Revision, AppliedDigest: obj.Spec.Source.OCI.Digest, HelmRevision: 3,
		Phase: deliveryv1alpha1.BundleDeploymentApplied,
		Conditions: []metav1.Condition{
			{Type: deliveryv1alpha1.ConditionVerified, Status: metav1.ConditionTrue, Reason: deliveryv1alpha1.ReasonSignatureValid, LastTransitionTime: now},
			{Type: deliveryv1alpha1.ConditionApplied, Status: metav1.ConditionTrue, Reason: deliveryv1alpha1.ReasonApplied, LastTransitionTime: now},
			{Type: deliveryv1alpha1.ConditionReady, Status: metav1.ConditionTrue, Reason: deliveryv1alpha1.ReasonReady, LastTransitionTime: now},
		},
		Summary: &deliveryv1alpha1.ApplySummary{Objects: 12, Ready: 12}, LastAppliedTime: &now,
	}
	mcExpect(t, "write status", c.Status().Update(ctx, &obj), "")
	for name, mut := range map[string]func(*deliveryv1alpha1.BundleDeploymentStatus){
		"status.appliedRevision": func(st *deliveryv1alpha1.BundleDeploymentStatus) { st.AppliedRevision = "abc" },
		"status.helmRevision":    func(st *deliveryv1alpha1.BundleDeploymentStatus) { st.HelmRevision = -1 },
	} {
		bad := obj.DeepCopy()
		mut(&bad.Status)
		mcExpect(t, "bad "+name, c.Status().Update(ctx, bad), name)
	}

	// 组件类的 bundleRef 与 helm 都不能在更新时去掉。
	mcExpect(t, "drop bundleRef", c.Patch(ctx, obj.DeepCopy(), mcMergePatch(`{"spec":{"bundleRef":null}}`)),
		"Component bundle deployments carry source.oci, helm and bundleRef")
	mcExpect(t, "new revision", c.Patch(ctx, obj.DeepCopy(), mcMergePatch(`{"spec":{"bundleRef":{"revision":"ffffffffff"}}}`)), "")
}

func dcTestClusterReport(ctx context.Context, t *testing.T, c client.Client) {
	const ns = "matr-cluster-x3-report"
	if err := c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}); err != nil {
		t.Fatal(err)
	}
	obj := &clusterv1alpha1.ClusterReport{ObjectMeta: metav1.ObjectMeta{Name: clusterv1alpha1.ReportName, Namespace: ns}}
	if err := c.Create(ctx, obj); err != nil {
		t.Fatal(err)
	}
	signers := []string{dcDigest("release-2026"), dcDigest("release-2027")}
	obj.Status.Agent = &clusterv1alpha1.ReportAgent{
		Version: "v0.3.0", Contract: 1, RegistryEndpoint: "registry.example.internal:5000/matrspace", TrustSigners: signers,
	}
	mcExpect(t, "write agent facts", c.Status().Update(ctx, obj), "")
	var got clusterv1alpha1.ClusterReport
	if err := c.Get(ctx, client.ObjectKeyFromObject(obj), &got); err != nil {
		t.Fatal(err)
	}
	if got.Status.Agent.RegistryEndpoint != obj.Status.Agent.RegistryEndpoint || !reflect.DeepEqual(got.Status.Agent.TrustSigners, signers) {
		t.Fatalf("agent 上报没有原样保存：%+v", got.Status.Agent)
	}

	nine := make([]string, 9)
	for i := range nine {
		nine[i] = dcDigest(fmt.Sprint(i))
	}
	for _, tc := range []struct {
		name string
		mut  func(*clusterv1alpha1.ReportAgent)
		want string
	}{
		{"endpoint with a scheme", func(a *clusterv1alpha1.ReportAgent) { a.RegistryEndpoint = "https://registry.example.internal" },
			"registryEndpoint must not include a scheme"},
		{"endpoint too long", func(a *clusterv1alpha1.ReportAgent) { a.RegistryEndpoint = strings.Repeat("r", 513) }, "status.agent.registryEndpoint"},
		{"nine signers", func(a *clusterv1alpha1.ReportAgent) { a.TrustSigners = nine }, "status.agent.trustSigners"},
		{"signer not a sha256 fingerprint", func(a *clusterv1alpha1.ReportAgent) { a.TrustSigners = []string{"SHA256:ABC"} }, "status.agent.trustSigners[0]"},
		{"duplicate signer", func(a *clusterv1alpha1.ReportAgent) { a.TrustSigners = []string{signers[0], signers[0]} }, "Duplicate value"},
	} {
		bad := got.DeepCopy()
		tc.mut(bad.Status.Agent)
		mcExpect(t, tc.name, c.Status().Update(ctx, bad), tc.want)
	}
}

// dcTestSample 确认 config/samples 里的 Bundle 样例能被 CRD 接受，样例不随字段变化而失效。
func dcTestSample(ctx context.Context, t *testing.T, c client.Client) {
	const name = "delivery_v1alpha1_bundle.yaml"
	f, err := os.Open(filepath.Join(envtestutil.RootDir(t), "config", "samples", name))
	if err != nil {
		t.Fatal(err)
	}
	obj := &unstructured.Unstructured{}
	err = utilyaml.NewYAMLOrJSONDecoder(f, 4096).Decode(&obj.Object)
	_ = f.Close()
	if err != nil {
		t.Fatalf("%s：%v", name, err)
	}
	mcExpect(t, name, c.Create(ctx, obj), "")
}

// TestBundleProblemRulesMatchCRD 核对 api 包里 BundleProblem 的规则常量与生成的 CRD 一致：校验标记只能写
// 字面量，NewBundleProblem 按常量整理，二者一旦分开，整理过的问题也可能被拒。不需要 envtest。
func TestBundleProblemRulesMatchCRD(t *testing.T) {
	type node struct {
		Properties map[string]*node `json:"properties"`
		Items      *node            `json:"items"`
		Pattern    string           `json:"pattern"`
		MinLength  *int             `json:"minLength"`
		MaxLength  *int             `json:"maxLength"`
	}
	b, err := os.ReadFile(filepath.Join(envtestutil.KernelCRDDir(t), "delivery.matrspace.com_bundles.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var crd struct {
		Spec struct {
			Versions []struct {
				Schema struct {
					OpenAPIV3Schema *node `json:"openAPIV3Schema"`
				} `json:"schema"`
			} `json:"versions"`
		} `json:"spec"`
	}
	if err := yaml.Unmarshal(b, &crd); err != nil {
		t.Fatal(err)
	}
	if len(crd.Spec.Versions) != 1 {
		t.Fatalf("Bundle CRD 应只有一个版本，实有 %d 个", len(crd.Spec.Versions))
	}
	// 沿 status.problems[] 往下走，任何一层缺了都直接失败。
	n := crd.Spec.Versions[0].Schema.OpenAPIV3Schema
	for _, step := range []string{"status", "problems", "[]"} {
		if n == nil {
			break
		}
		if step == "[]" {
			n = n.Items
		} else {
			n = n.Properties[step]
		}
	}
	if n == nil || n.Properties["reason"] == nil || n.Properties["message"] == nil {
		t.Fatal("Bundle CRD 里找不到 status.problems[].reason 与 message")
	}
	reason, message := n.Properties["reason"], n.Properties["message"]
	show := func(v *int) string {
		if v == nil {
			return "未设"
		}
		return fmt.Sprint(*v)
	}
	if reason.Pattern != deliveryv1alpha1.BundleProblemReasonPattern {
		t.Errorf("reason 的格式：CRD 是 %q，api 包的常量是 %q", reason.Pattern, deliveryv1alpha1.BundleProblemReasonPattern)
	}
	if reason.MinLength == nil || *reason.MinLength != 1 {
		t.Errorf("reason 的 minLength 应为 1，CRD 是 %s", show(reason.MinLength))
	}
	if reason.MaxLength == nil || *reason.MaxLength != deliveryv1alpha1.BundleProblemReasonMaxLength {
		t.Errorf("reason 的 maxLength：CRD 是 %s，api 包的常量是 %d", show(reason.MaxLength), deliveryv1alpha1.BundleProblemReasonMaxLength)
	}
	if message.MaxLength == nil || *message.MaxLength != deliveryv1alpha1.BundleProblemMessageMaxLength {
		t.Errorf("message 的 maxLength：CRD 是 %s，api 包的常量是 %d", show(message.MaxLength), deliveryv1alpha1.BundleProblemMessageMaxLength)
	}
}

// dcSameJSON 按语义比较两段 JSON（键的顺序不算）。
func dcSameJSON(t *testing.T, what string, got []byte, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("%s：%v", what, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("%s = %s，期望 %s", what, got, want)
	}
}
