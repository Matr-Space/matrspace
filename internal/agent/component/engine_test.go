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
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	"oras.land/oras-go/v2/content"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	"matrspace.com/matrspace/internal/agent/component"
	"matrspace.com/matrspace/internal/delivery/componentname"
	"matrspace.com/matrspace/internal/delivery/helmx"
	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/sigverify"
)

// 测试夹具。名字都带 eng 前缀：本包的其他测试文件（registry、fetch、verify）由另一个工作项编写，同一个
// component_test 包里的标识符不能重名。

const (
	engEndpoint   = "registry.matr.test:5000/matrspace"
	engPauseImage = "sha256:3d3800b6a1d3b2e2d1c0f9e8d7c6b5a4f3e2d1c0b9a8f7e6d5c4b3a2f1e0d9c8"
	engRepo       = "charts/e2e-probe"
	engBundle     = "e2e-probe"
)

// 取 chart 与仓库配置失败时的两个原因。本包导出它们的是工作项 X3-W2 的 fetch.go 与 registry.go（engine
// 用同值的未导出名字，见 status.go），这里按条件原因的字面值核对。
const (
	engReasonChartFetchFailed      = "ChartFetchFailed"
	engReasonRegistryNotConfigured = "RegistryNotConfigured"
)

var engEpoch = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

const engCRDv1alpha1 = `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: probes.e2e.matrspace.com
spec:
  group: e2e.matrspace.com
  names: {kind: Probe, listKind: ProbeList, plural: probes, singular: probe}
  scope: Namespaced
  versions:
  - name: v1alpha1
    served: true
    storage: true
    schema:
      openAPIV3Schema: {type: object, x-kubernetes-preserve-unknown-fields: true}
`

// engCRDv1Only 去掉了 v1alpha1：集群里已存了 v1alpha1 的对象时必须拒绝（RFC 0002 §6.7）。
const engCRDv1Only = `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: probes.e2e.matrspace.com
spec:
  group: e2e.matrspace.com
  names: {kind: Probe, listKind: ProbeList, plural: probes, singular: probe}
  scope: Namespaced
  versions:
  - name: v1
    served: true
    storage: true
    schema:
      openAPIV3Schema: {type: object, x-kubernetes-preserve-unknown-fields: true}
`

// engNFDCRDName 是测试 chart 里一个默认关掉的子 chart（nfd，condition nfd.enabled）带的 CRD：它不该被应用
// （复核修正：Helm 处理依赖之后才读 crds/）。
const engNFDCRDName = "nodefeatures.nfd.e2e.matrspace.com"

// engProbeChart 是测试用的组件 chart：ConfigMap、ClusterRole 与 ClusterRoleBinding、crds/ 下的 CRD 与一个
// CR、一个镜像按平台规则引用的 CronJob（挂起，不跑）、一个 post-install/post-upgrade 钩子，以及一个按
// condition 关掉的子 chart（带 CRD 与一个 ConfigMap）。envtest 没有控制器，这些对象在 kstatus 下都立即是
// Current。
func engProbeChart() map[string]string {
	return map[string]string{
		"e2e-probe/Chart.yaml": "apiVersion: v2\nname: e2e-probe\nversion: 0.1.0\ntype: application\n" +
			"dependencies:\n- name: nfd\n  version: 0.1.0\n  condition: nfd.enabled\n",
		"e2e-probe/values.yaml":           "message: hello\npause:\n  digest: " + engPauseImage + "\nnfd:\n  enabled: false\n",
		"e2e-probe/crds/probes.yaml":      engCRDv1alpha1,
		"e2e-probe/charts/nfd/Chart.yaml": "apiVersion: v2\nname: nfd\nversion: 0.1.0\n",
		"e2e-probe/charts/nfd/crds/nodefeatures.yaml": strings.NewReplacer("probes.e2e", "nodefeatures.nfd.e2e", "group: e2e.matrspace.com", "group: nfd.e2e.matrspace.com",
			"{kind: Probe, listKind: ProbeList, plural: probes, singular: probe}", "{kind: NodeFeature, plural: nodefeatures}").Replace(engCRDv1alpha1),
		"e2e-probe/charts/nfd/templates/cm.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: nfd-config\n",
		"e2e-probe/templates/configmap.yaml": `apiVersion: v1
kind: ConfigMap
metadata:
  name: probe-config
data:
  message: {{ .Values.message | quote }}
  bundle: {{ .Values.matrspace.bundle | quote }}
  fromGlobal: {{ .Values.global.matrspace.bundle | quote }}
`,
		"e2e-probe/templates/rbac.yaml": `apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: matr-e2e-probe-{{ .Release.Namespace }}
rules:
- apiGroups: [""]
  resources: ["configmaps"]
  verbs: ["get"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: matr-e2e-probe-{{ .Release.Namespace }}
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: matr-e2e-probe-{{ .Release.Namespace }}
subjects:
- kind: ServiceAccount
  name: default
  namespace: {{ .Release.Namespace }}
`,
		"e2e-probe/templates/probe.yaml": `apiVersion: e2e.matrspace.com/v1alpha1
kind: Probe
metadata:
  name: probe
spec:
  message: {{ .Values.message | quote }}
`,
		"e2e-probe/templates/cronjob.yaml": `apiVersion: batch/v1
kind: CronJob
metadata:
  name: probe
spec:
  schedule: "@yearly"
  suspend: true
  jobTemplate:
    spec:
      template:
        spec:
          restartPolicy: Never
          imagePullSecrets:
            {{- toYaml .Values.matrspace.imagePullSecrets | nindent 12 }}
          containers:
          - name: pause
            image: "{{ .Values.matrspace.imageRegistry }}/registry.k8s.io/pause@{{ .Values.pause.digest }}"
`,
		"e2e-probe/templates/hook.yaml": `apiVersion: v1
kind: ConfigMap
metadata:
  name: probe-hook
  annotations:
    helm.sh/hook: post-install,post-upgrade
    helm.sh/hook-delete-policy: before-hook-creation
data:
  revision: "{{ .Release.Revision }}"
`,
	}
}

// engChartArchive 把 chart 文件打成确定的 .tgz。
func engChartArchive(t testing.TB, files map[string]string) []byte {
	t.Helper()
	var fs []oci.File
	for _, name := range slices.Sorted(maps.Keys(files)) {
		fs = append(fs, oci.File{Name: name, Data: []byte(files[name])})
	}
	b, err := oci.TarGz(fs, engEpoch)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// engPushChart 以 Helm 的 OCI 形态（config + 一个 chart 层）推送 chart，返回制品 manifest 的 digest。
func engPushChart(t testing.TB, ep oci.Endpoint, repo string, archive []byte) string {
	t.Helper()
	ctx := context.Background()
	target, err := ep.Repo(repo)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := oci.PushBlob(ctx, target, oci.MediaTypeHelmConfig, []byte(`{"apiVersion":"v2","name":"e2e-probe","version":"0.1.0"}`))
	if err != nil {
		t.Fatal(err)
	}
	layer, err := oci.PushBlob(ctx, target, oci.MediaTypeHelmChart, archive)
	if err != nil {
		t.Fatal(err)
	}
	desc, err := oci.PushManifest(ctx, target, ocispec.Manifest{Config: cfg, Layers: []ocispec.Descriptor{layer}})
	if err != nil {
		t.Fatal(err)
	}
	return desc.Digest.String()
}

// engFetcher 从 OCI layout 里按 digest 取 chart，并记下调用次数。实际的取回（媒体类型、大小的核对）由
// fetch.go 实现；这里只是测试用的最小形态。
type engFetcher struct {
	ep    oci.Endpoint
	mu    sync.Mutex
	calls int
}

func (f *engFetcher) fetch(ctx context.Context, repo, dg string) (ocispec.Descriptor, []byte, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	target, err := f.ep.Repo(repo)
	if err != nil {
		return ocispec.Descriptor{}, nil, err
	}
	desc, err := target.Resolve(ctx, dg)
	if err != nil {
		return ocispec.Descriptor{}, nil, err
	}
	var m ocispec.Manifest
	if _, err := oci.FetchJSON(ctx, target, desc, &m); err != nil {
		return ocispec.Descriptor{}, nil, err
	}
	for _, l := range m.Layers {
		if l.MediaType == oci.MediaTypeHelmChart {
			b, err := content.FetchAll(ctx, target, l)
			return desc, b, err
		}
	}
	return ocispec.Descriptor{}, nil, errors.New("no chart layer")
}

func (f *engFetcher) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// engValues 是 hub 上的 values Secret：名字 → 内容。
type engValues struct {
	mu sync.Mutex
	m  map[string][]byte
}

func (v *engValues) get(_ context.Context, name string) ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	b, ok := v.m[name]
	if !ok {
		return nil, fmt.Errorf("secret %s not found", name)
	}
	return b, nil
}

// put 渲染一份 values（用户 values 加平台块），存起来，返回摘要与 Secret 名。
func (v *engValues) put(t testing.TB, bundle string, facts helmx.ClusterFacts, endpoint, psa string, user map[string]any) (string, string) {
	t.Helper()
	vals, err := helmx.WithPlatformValues(user, helmx.PlatformValues(bundle, facts, endpoint, true, psa))
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(vals)
	if err != nil {
		t.Fatal(err)
	}
	return v.putRaw(t, bundle, b)
}

func (v *engValues) putRaw(t testing.TB, bundle string, b []byte) (string, string) {
	t.Helper()
	sum := sha256.Sum256(b)
	dg := "sha256:" + hex.EncodeToString(sum[:])
	name, err := componentname.ValuesSecretName(bundle, dg)
	if err != nil {
		t.Fatal(err)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.m == nil {
		v.m = map[string][]byte{}
	}
	v.m[name] = b
	return dg, name
}

func engMemberFacts() helmx.ClusterFacts {
	return helmx.ClusterFacts{Name: "member-1", ID: "c-0123456789ab", Type: helmx.ClusterTypeManaged}
}

func engRequest(bundle, chartDigest, valuesDigest, valuesSecret string, onHub bool) component.Request {
	id, err := componentname.Release(bundle, componentname.SideCluster, onHub)
	if err != nil {
		panic(err)
	}
	o := component.DefaultApplyOptions()
	o.ForceConflicts = true
	return component.Request{
		Name: componentname.BDName(bundle), Generation: 1, Revision: "3f9a1c07be",
		Repository: engRepo, ChartDigest: chartDigest,
		Release: id.Release, Namespace: id.Namespace,
		ValuesDigest: valuesDigest, ValuesSecret: valuesSecret, Options: o,
	}
}

func engCond(res component.Result, t string) *metav1.Condition {
	return meta.FindStatusCondition(res.Conditions, t)
}

func engAssertCond(t *testing.T, res component.Result, typ string, st metav1.ConditionStatus, reason string) {
	t.Helper()
	c := engCond(res, typ)
	if c == nil {
		t.Fatalf("no %s condition in %+v", typ, res.Conditions)
	}
	if c.Status != st || c.Reason != reason {
		t.Fatalf("%s = %s/%s (%s), want %s/%s", typ, c.Status, c.Reason, c.Message, st, reason)
	}
}

// TestApplyFailsBeforeTouchingTheCluster 覆盖 Apply 在联系集群之前的各步（实现规格 X3 §7.3 第 1–6 步）：
// matr-installer 的配置指向一个不可达的地址。Apply 第一次联系集群是读 release 的 Helm 记录（第 7 步，在写
// 命名空间与 CRD 之前），任何一步漏过检查都会在那里报 HelmFailed，而不是期望的原因。
func TestApplyFailsBeforeTouchingTheCluster(t *testing.T) {
	ep := engLayout(t)
	good := engChartArchive(t, engProbeChart())
	goodDigest := engPushChart(t, ep, engRepo, good)
	v1chart := engProbeChart()
	v1chart["e2e-probe/Chart.yaml"] = "apiVersion: v1\nname: e2e-probe\nversion: 0.1.0\n"
	v1Digest := engPushChart(t, ep, engRepo, engChartArchive(t, v1chart))
	notTar := engPushChart(t, ep, engRepo, []byte("not a tarball"))

	var vals engValues
	okDigest, okSecret := vals.put(t, engBundle, engMemberFacts(), engEndpoint, "", map[string]any{"message": "hi"})
	otherBundleDigest, otherBundleSecret := vals.put(t, "other", engMemberFacts(), engEndpoint, "", nil)
	_ = otherBundleSecret
	wrongRegDigest, wrongRegSecret := vals.put(t, engBundle, engMemberFacts(), "evil.example/p", "", nil)
	arrayDigest, arraySecret := vals.putRaw(t, engBundle, []byte(`[1,2]`))
	// 篡改：global.matrspace 与 matrspace 不同。
	tampered := helmx.PlatformValues(engBundle, engMemberFacts(), engEndpoint, true, "")
	tampered["global"].(map[string]any)["matrspace"].(map[string]any)["imageRegistry"] = "evil.example/images"
	tb, _ := json.Marshal(tampered)
	tamperedDigest, tamperedSecret := vals.putRaw(t, engBundle, tb)

	unreachable := func(context.Context) (*rest.Config, error) { return &rest.Config{Host: "https://127.0.0.1:1"}, nil }
	type deps struct {
		installer func(context.Context) (*rest.Config, error)
		registry  func(context.Context) (string, []byte, error)
		fetch     func(context.Context, string, string) (ocispec.Descriptor, []byte, error)
		verify    func(context.Context, string, ocispec.Descriptor, string) error
	}
	f := &engFetcher{ep: ep}
	base := func() deps {
		return deps{
			installer: unreachable,
			registry:  func(context.Context) (string, []byte, error) { return engEndpoint, nil, nil },
			fetch:     f.fetch,
			verify:    func(context.Context, string, ocispec.Descriptor, string) error { return nil },
		}
	}
	for _, tc := range []struct {
		desc   string
		req    func() component.Request
		deps   func(d *deps)
		prev   *component.Record
		phase  deliveryv1alpha1.BundleDeploymentPhase
		typ    string
		reason string
	}{
		{"bad BD name", func() component.Request {
			r := engRequest(engBundle, goodDigest, okDigest, okSecret, false)
			r.Name = "component.Bad"
			return r
		}, nil, nil, deliveryv1alpha1.BundleDeploymentFailed, component.ConditionVerified, component.ReasonReleaseIdentityMismatch},
		{"namespace kube-system", func() component.Request {
			r := engRequest(engBundle, goodDigest, okDigest, okSecret, false)
			r.Namespace = "kube-system"
			return r
		}, nil, nil, deliveryv1alpha1.BundleDeploymentFailed, component.ConditionVerified, component.ReasonReleaseIdentityMismatch},
		{"hub namespace form on a member", func() component.Request {
			return engRequest(engBundle, goodDigest, okDigest, okSecret, true)
		}, nil, nil, deliveryv1alpha1.BundleDeploymentFailed, component.ConditionVerified, component.ReasonReleaseIdentityMismatch},
		{"chart digest not sha256", func() component.Request {
			return engRequest(engBundle, "sha256:abc", okDigest, okSecret, false)
		}, nil, nil, deliveryv1alpha1.BundleDeploymentFailed, component.ConditionVerified, helmx.ReasonChartInvalid},
		{"repository escapes the prefix", func() component.Request {
			r := engRequest(engBundle, goodDigest, okDigest, okSecret, false)
			r.Repository = "../other/charts"
			return r
		}, nil, nil, deliveryv1alpha1.BundleDeploymentFailed, component.ConditionVerified, helmx.ReasonChartInvalid},
		{"values secret of another bundle", func() component.Request {
			return engRequest(engBundle, goodDigest, otherBundleDigest, otherBundleSecret, false)
		}, nil, nil, deliveryv1alpha1.BundleDeploymentFailed, deliveryv1alpha1.ConditionApplied, component.ReasonValuesInvalid},
		{"timeout above 30m", func() component.Request {
			r := engRequest(engBundle, goodDigest, okDigest, okSecret, false)
			r.Options.Timeout = time.Hour
			return r
		}, nil, nil, deliveryv1alpha1.BundleDeploymentFailed, deliveryv1alpha1.ConditionApplied, component.ReasonValuesInvalid},
		{"installer unavailable", func() component.Request {
			return engRequest(engBundle, goodDigest, okDigest, okSecret, false)
		}, func(d *deps) {
			d.installer = func(context.Context) (*rest.Config, error) { return nil, errors.New("serviceaccounts/token forbidden") }
		}, nil, deliveryv1alpha1.BundleDeploymentHeld, deliveryv1alpha1.ConditionHeld, component.ReasonInstallerUnavailable},
		{"registry not configured", func() component.Request {
			return engRequest(engBundle, goodDigest, okDigest, okSecret, false)
		}, func(d *deps) {
			d.registry = func(context.Context) (string, []byte, error) {
				return "", nil, errors.New("secret matr-registry not found")
			}
		}, nil, deliveryv1alpha1.BundleDeploymentFailed, deliveryv1alpha1.ConditionApplied, engReasonRegistryNotConfigured},
		{"empty registry endpoint", func() component.Request {
			return engRequest(engBundle, goodDigest, okDigest, okSecret, false)
		}, func(d *deps) {
			d.registry = func(context.Context) (string, []byte, error) { return "", nil, nil }
		}, nil, deliveryv1alpha1.BundleDeploymentFailed, deliveryv1alpha1.ConditionApplied, engReasonRegistryNotConfigured},
		{"fetch fails", func() component.Request {
			return engRequest(engBundle, goodDigest, okDigest, okSecret, false)
		}, func(d *deps) {
			d.fetch = func(context.Context, string, string) (ocispec.Descriptor, []byte, error) {
				return ocispec.Descriptor{}, nil, errors.New("connection refused")
			}
		}, nil, deliveryv1alpha1.BundleDeploymentFailed, deliveryv1alpha1.ConditionApplied, engReasonChartFetchFailed},
		{"fetch reports a typed reason", func() component.Request {
			return engRequest(engBundle, goodDigest, okDigest, okSecret, false)
		}, func(d *deps) {
			d.fetch = func(context.Context, string, string) (ocispec.Descriptor, []byte, error) {
				return ocispec.Descriptor{}, nil, component.Fail(helmx.ReasonChartInvalid, errors.New("two chart layers"))
			}
		}, nil, deliveryv1alpha1.BundleDeploymentFailed, component.ConditionVerified, helmx.ReasonChartInvalid},
		{"registry returns another digest", func() component.Request {
			return engRequest(engBundle, goodDigest, okDigest, okSecret, false)
		}, func(d *deps) {
			d.fetch = func(ctx context.Context, repo, _ string) (ocispec.Descriptor, []byte, error) {
				return f.fetch(ctx, repo, v1Digest)
			}
		}, nil, deliveryv1alpha1.BundleDeploymentFailed, component.ConditionVerified, helmx.ReasonChartInvalid},
		{"signature unavailable", func() component.Request {
			return engRequest(engBundle, goodDigest, okDigest, okSecret, false)
		}, func(d *deps) {
			d.verify = func(context.Context, string, ocispec.Descriptor, string) error {
				return fmt.Errorf("verify: %w", sigverify.ErrSignatureUnavailable)
			}
		}, nil, deliveryv1alpha1.BundleDeploymentFailed, component.ConditionVerified, component.ReasonSignatureUnavailable},
		{"signature invalid", func() component.Request {
			return engRequest(engBundle, goodDigest, okDigest, okSecret, false)
		}, func(d *deps) {
			d.verify = func(context.Context, string, ocispec.Descriptor, string) error { return sigverify.ErrSignatureInvalid }
		}, nil, deliveryv1alpha1.BundleDeploymentFailed, component.ConditionVerified, component.ReasonSignatureInvalid},
		{"signature lookup transport error", func() component.Request {
			return engRequest(engBundle, goodDigest, okDigest, okSecret, false)
		}, func(d *deps) {
			d.verify = func(context.Context, string, ocispec.Descriptor, string) error { return errors.New("i/o timeout") }
		}, nil, deliveryv1alpha1.BundleDeploymentFailed, deliveryv1alpha1.ConditionApplied, engReasonChartFetchFailed},
		{"not a chart archive", func() component.Request {
			return engRequest(engBundle, notTar, okDigest, okSecret, false)
		}, nil, nil, deliveryv1alpha1.BundleDeploymentFailed, component.ConditionVerified, helmx.ReasonChartInvalid},
		{"chart apiVersion v1", func() component.Request {
			return engRequest(engBundle, v1Digest, okDigest, okSecret, false)
		}, nil, nil, deliveryv1alpha1.BundleDeploymentFailed, component.ConditionVerified, helmx.ReasonChartInvalid},
		{"values secret missing", func() component.Request {
			d := "sha256:" + strings.Repeat("a", 64)
			name, _ := componentname.ValuesSecretName(engBundle, d)
			return engRequest(engBundle, goodDigest, d, name, false)
		}, nil, nil, deliveryv1alpha1.BundleDeploymentFailed, deliveryv1alpha1.ConditionApplied, component.ReasonValuesUnavailable},
		{"values digest mismatch", func() component.Request {
			// 名字按另一个摘要算，内容是 okSecret 的：先把内容放到这个名字下。
			d := "sha256:" + strings.Repeat("b", 64)
			name, _ := componentname.ValuesSecretName(engBundle, d)
			b, _ := vals.get(context.Background(), okSecret)
			vals.mu.Lock()
			vals.m[name] = b
			vals.mu.Unlock()
			return engRequest(engBundle, goodDigest, d, name, false)
		}, nil, nil, deliveryv1alpha1.BundleDeploymentFailed, deliveryv1alpha1.ConditionApplied, component.ReasonValuesDigestMismatch},
		{"values not an object", func() component.Request {
			return engRequest(engBundle, goodDigest, arrayDigest, arraySecret, false)
		}, nil, nil, deliveryv1alpha1.BundleDeploymentFailed, deliveryv1alpha1.ConditionApplied, component.ReasonValuesInvalid},
		{"values for another registry", func() component.Request {
			return engRequest(engBundle, goodDigest, wrongRegDigest, wrongRegSecret, false)
		}, nil, nil, deliveryv1alpha1.BundleDeploymentFailed, deliveryv1alpha1.ConditionApplied, component.ReasonValuesInvalid},
		{"global.matrspace tampered", func() component.Request {
			return engRequest(engBundle, goodDigest, tamperedDigest, tamperedSecret, false)
		}, nil, nil, deliveryv1alpha1.BundleDeploymentFailed, deliveryv1alpha1.ConditionApplied, component.ReasonValuesInvalid},
		{"everything checks out until the cluster is contacted", func() component.Request {
			return engRequest(engBundle, goodDigest, okDigest, okSecret, false)
		}, nil, nil, deliveryv1alpha1.BundleDeploymentFailed, deliveryv1alpha1.ConditionApplied, component.ReasonHelmFailed},
		{"side of the bundle does not match the identity", func() component.Request {
			r := engRequest(engBundle, goodDigest, okDigest, okSecret, false)
			r.Side = componentname.SideHub
			return r
		}, nil, nil, deliveryv1alpha1.BundleDeploymentFailed, component.ConditionVerified, component.ReasonReleaseIdentityMismatch},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			d := base()
			if tc.deps != nil {
				tc.deps(&d)
			}
			e, err := component.New(component.Options{
				Side: component.SideMember, Installer: d.installer, Registry: d.registry, Fetch: d.fetch, Verify: d.verify,
				Values: vals.get, Metrics: component.NewMetrics("matr_agent_test"),
			})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			res, err := e.Apply(ctx, tc.req(), tc.prev)
			if err == nil {
				t.Fatalf("Apply succeeded: %+v", res)
			}
			if res.Phase != tc.phase || res.Reason != tc.reason {
				t.Fatalf("phase/reason = %s/%s, want %s/%s (%v)", res.Phase, res.Reason, tc.phase, tc.reason, err)
			}
			if component.ReasonFor(err) != tc.reason {
				t.Fatalf("ReasonFor(err) = %q, want %q", component.ReasonFor(err), tc.reason)
			}
			want := metav1.ConditionFalse
			if tc.typ == deliveryv1alpha1.ConditionHeld {
				want = metav1.ConditionTrue
			}
			engAssertCond(t, res, tc.typ, want, tc.reason)
			if res.Record == nil {
				t.Fatal("Result.Record is nil")
			}
			for _, c := range res.Conditions {
				if len(c.Message) > 1024 {
					t.Errorf("condition %s message is %d bytes", c.Type, len(c.Message))
				}
			}
		})
	}
}

// TestVerifiedDigestsAreNotVerifiedAgain：本集群验过的 chart digest 不重新验签（RFC 0003 §4.5）；验过之后
// 的失败仍报 Verified=True。
func TestVerifiedDigestsAreNotVerifiedAgain(t *testing.T) {
	ep := engLayout(t)
	dg := engPushChart(t, ep, engRepo, engChartArchive(t, engProbeChart()))
	var vals engValues
	vd, vs := vals.put(t, engBundle, engMemberFacts(), engEndpoint, "", nil)
	calls := 0
	f := &engFetcher{ep: ep}
	e, err := component.New(component.Options{
		Side:      component.SideMember,
		Installer: func(context.Context) (*rest.Config, error) { return &rest.Config{Host: "https://127.0.0.1:1"}, nil },
		Registry:  func(context.Context) (string, []byte, error) { return engEndpoint, nil, nil },
		Fetch:     f.fetch,
		Verify: func(context.Context, string, ocispec.Descriptor, string) error {
			calls++
			return nil
		},
		Values: vals.get,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, _ := e.Apply(ctx, engRequest(engBundle, dg, vd, vs, false), nil)
	if calls != 1 {
		t.Fatalf("verify calls = %d", calls)
	}
	engAssertCond(t, res, component.ConditionVerified, metav1.ConditionTrue, component.ReasonSignatureValid)
	if len(res.Record.Verified) != 1 || res.Record.Verified[0] != dg {
		t.Fatalf("record verified = %v", res.Record.Verified)
	}
	res, _ = e.Apply(ctx, engRequest(engBundle, dg, vd, vs, false), res.Record)
	if calls != 1 {
		t.Fatalf("verified digest checked again (%d calls)", calls)
	}
	engAssertCond(t, res, component.ConditionVerified, metav1.ConditionTrue, component.ReasonSignatureValid)
}

// TestDeleteWithoutAnInstalledIdentity：身份不合规的 BundleDeployment 从没被 Apply 接受过（Apply 在写集群之前
// 就拒绝，记录里没有 release），删除时什么也不做、返回 nil，终结器才能移除（复核修正；kind C4 的 BD 带
// helm.namespace: kube-system）。Orphan 策略不看身份。记录里有 release 时按记录卸载，记录被改坏时报错。
func TestDeleteWithoutAnInstalledIdentity(t *testing.T) {
	var installerCalls int
	e, err := component.New(component.Options{
		Side: component.SideMember,
		Installer: func(context.Context) (*rest.Config, error) {
			installerCalls++
			return nil, errors.New("installer token unavailable")
		},
		Registry: func(context.Context) (string, []byte, error) { return engEndpoint, nil, nil },
		Fetch: func(context.Context, string, string) (ocispec.Descriptor, []byte, error) {
			return ocispec.Descriptor{}, nil, errors.New("not used")
		},
		Verify: func(context.Context, string, ocispec.Descriptor, string) error { return nil },
		Values: func(context.Context, string) ([]byte, error) { return nil, errors.New("not used") },
	})
	if err != nil {
		t.Fatal(err)
	}
	dg := "sha256:" + strings.Repeat("c", 64)
	vs, _ := componentname.ValuesSecretName(engBundle, dg)
	kubeSystem := engRequest(engBundle, dg, dg, vs, false)
	kubeSystem.Namespace = "kube-system"
	badName := kubeSystem
	badName.Name = "component.Bad"
	orphan := kubeSystem
	orphan.Options.DeletionPolicy = component.DeletionPolicyOrphan
	orphan.Name = "not-a-component"
	wrongSide := engRequest(engBundle, dg, dg, vs, false)
	wrongSide.Side = componentname.SideHub
	ctx := context.Background()
	for _, tc := range []struct {
		desc string
		req  component.Request
		rec  *component.Record
	}{
		{"kube-system namespace, empty record", kubeSystem, &component.Record{}},
		{"kube-system namespace, no record", kubeSystem, nil},
		{"record of a failed apply that never got past identity", kubeSystem, &component.Record{Bundle: ""}},
		{"name is not a component name", badName, nil},
		{"orphan policy ignores everything else", orphan, &component.Record{Release: "x", Namespace: "kube-system"}},
		{"identity of the other side", wrongSide, nil},
	} {
		installerCalls = 0
		if err := e.Delete(ctx, tc.req, tc.rec); err != nil {
			t.Errorf("%s: Delete = %v, want nil", tc.desc, err)
		}
		if installerCalls != 0 {
			t.Errorf("%s: Delete asked for the installer identity (Helm would have run)", tc.desc)
		}
	}
	// 记录里的身份被改坏：不按它卸载，报错（Apply 只写核对过的身份，这只能是清单损坏）。
	corrupt := &component.Record{Bundle: engBundle, Release: "e2e-probe-cluster", Namespace: "kube-system"}
	if err := e.Delete(ctx, engRequest(engBundle, dg, dg, vs, false), corrupt); component.ReasonFor(err) != component.ReasonReleaseIdentityMismatch || installerCalls != 0 {
		t.Fatalf("corrupt record: %v (installer calls %d)", err, installerCalls)
	}
	// 身份合规：要去卸载（取 matr-installer 的令牌）。
	if err := e.Delete(ctx, engRequest(engBundle, dg, dg, vs, false), nil); component.ReasonFor(err) != component.ReasonInstallerUnavailable || installerCalls != 1 {
		t.Fatalf("valid identity: %v (installer calls %d)", err, installerCalls)
	}
}

func TestNewChecksSides(t *testing.T) {
	ok := component.Options{
		Installer: func(context.Context) (*rest.Config, error) { return nil, nil },
		Registry:  func(context.Context) (string, []byte, error) { return "", nil, nil },
		Fetch: func(context.Context, string, string) (ocispec.Descriptor, []byte, error) {
			return ocispec.Descriptor{}, nil, nil
		},
		Values: func(context.Context, string) ([]byte, error) { return nil, nil },
	}
	verify := func(context.Context, string, ocispec.Descriptor, string) error { return nil }
	member := ok
	if _, err := component.New(member); err == nil {
		t.Error("a member engine without a verifier was accepted (RFC 0002 §7.3)")
	}
	member.Verify = verify
	if _, err := component.New(member); err != nil {
		t.Errorf("member engine: %v", err)
	}
	hub := ok
	hub.Side = component.SideHub
	if _, err := component.New(hub); err != nil {
		t.Errorf("hub engine: %v", err)
	}
	hub.Verify = verify
	if _, err := component.New(hub); err == nil {
		t.Error("a hub engine with a verifier was accepted (RFC 0003 §5.12)")
	}
	for _, drop := range []func(*component.Options){
		func(o *component.Options) { o.Installer = nil },
		func(o *component.Options) { o.Registry = nil },
		func(o *component.Options) { o.Fetch = nil },
		func(o *component.Options) { o.Values = nil },
	} {
		o := member
		drop(&o)
		if _, err := component.New(o); err == nil {
			t.Error("missing dependency accepted")
		}
	}
}

func engLayout(t testing.TB) oci.Endpoint {
	t.Helper()
	ep, err := oci.NewLayout(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	return ep
}
