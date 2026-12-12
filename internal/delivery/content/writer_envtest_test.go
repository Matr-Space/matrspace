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

package content

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	opsv1alpha1 "matrspace.com/matrspace/api/ops/v1alpha1"
	"matrspace.com/matrspace/internal/envtestutil"
	"matrspace.com/matrspace/internal/scheme"
)

// startEnv 起一个带内核 CRD 的 envtest，返回直连 apiserver 的 client（不带缓存）。
func startEnv(t *testing.T) client.Client {
	t.Helper()
	if testing.Short() {
		t.Skip("-short：跳过 envtest")
	}
	env := &envtest.Environment{
		BinaryAssetsDirectory: envtestutil.Assets(t),
		CRDDirectoryPaths:     []string{envtestutil.KernelCRDDir(t)},
		ErrorIfCRDPathMissing: true,
	}
	cfg, err := env.Start()
	if err != nil {
		t.Fatalf("start envtest: %v", err)
	}
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Logf("stop envtest: %v", err)
		}
	})
	s, err := scheme.New()
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.New(cfg, client.Options{Scheme: s})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func cm(name, ns string, data map[string]any) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{"name": name, "namespace": ns},
		"data":     data,
	}}
}

// contentCMs 列出命名空间里的片 ConfigMap，按名字排序。
func contentCMs(t *testing.T, c client.Client, ns string) []corev1.ConfigMap {
	t.Helper()
	var list corev1.ConfigMapList
	if err := c.List(t.Context(), &list, client.InNamespace(ns), client.HasLabels{deliveryv1alpha1.LabelBundleDeployment}); err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(list.Items, func(a, b corev1.ConfigMap) int {
		if a.Name < b.Name {
			return -1
		}
		if a.Name > b.Name {
			return 1
		}
		return 0
	})
	return list.Items
}

func cmNames(items []corev1.ConfigMap) []string {
	out := make([]string, len(items))
	for i := range items {
		out[i] = items[i].Name
	}
	return out
}

func partNames(src *deliveryv1alpha1.GeneratedSource) []string {
	var out []string
	for _, p := range src.Parts {
		out = append(out, p.ConfigMapName)
	}
	slices.Sort(out)
	return out
}

func getBD(t *testing.T, c client.Client, ns, name string) *deliveryv1alpha1.BundleDeployment {
	t.Helper()
	var bd deliveryv1alpha1.BundleDeployment
	if err := c.Get(t.Context(), types.NamespacedName{Namespace: ns, Name: name}, &bd); err != nil {
		t.Fatal(err)
	}
	return &bd
}

// reportApplied 扮演 agent：报告 bd 当前的内容已应用。
func reportApplied(t *testing.T, c client.Client, ns, name string) {
	t.Helper()
	bd := getBD(t, c, ns, name)
	bd.Status.AppliedDigest = bd.Spec.Source.Generated.Digest
	bd.Status.AppliedGeneration = bd.Generation
	bd.Status.AppliedEpoch = bd.Spec.Epoch.DeepCopy()
	if err := c.Status().Update(t.Context(), bd); err != nil {
		t.Fatal(err)
	}
}

// fetchFrom 按 Decode 的约定从 apiserver 取片，即 agent 经网关读到的内容。
func fetchFrom(ctx context.Context, c client.Client, ns string) func(string) ([]byte, error) {
	return func(name string) ([]byte, error) {
		var cm corev1.ConfigMap
		if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: name}, &cm); err != nil {
			return nil, err
		}
		return PartData(&cm)
	}
}

// metadataLists 是只许按元数据列 ConfigMap 的 Reader：回收的 LIST 若取了完整的 ConfigMap（每片至多 900 KiB），
// 每次 Sync 都要把命名空间里全部分片的内容读一遍。
type metadataLists struct{ client.Reader }

func (r metadataLists) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	if _, ok := list.(*metav1.PartialObjectMetadataList); !ok {
		return fmt.Errorf("the writer listed %T; only metadata lists are expected", list)
	}
	return r.Reader.List(ctx, list, opts...)
}

func TestWriterEnvtest(t *testing.T) {
	c := startEnv(t)
	ctx := t.Context()
	const ns = "matr-cluster-prod"
	if err := c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}); err != nil {
		t.Fatal(err)
	}
	w := &Writer{Client: c, Reader: metadataLists{c}}
	const name = "tenant.ws.shop.0"
	v := func(i int) []*unstructured.Unstructured {
		return []*unstructured.Unstructured{cm("a", "shop-web", map[string]any{"v": fmt.Sprint(i)})}
	}

	t.Run("no reader", func(t *testing.T) {
		// 不退回带缓存的 Client：那会在 controller-manager 里起集群范围的 ConfigMap informer（K-36）。
		noReader := &Writer{Client: c}
		if _, _, err := noReader.Sync(ctx, ns, name, deliveryv1alpha1.BundleClassTenant, 0, v(1)); !errors.Is(err, ErrNoReader) {
			t.Fatalf("err = %v, want ErrNoReader", err)
		}
	})
	t.Run("no hub epoch", func(t *testing.T) {
		if _, _, err := w.Sync(ctx, ns, name, deliveryv1alpha1.BundleClassTenant, 0, v(1)); !errors.Is(err, ErrNoHubEpoch) {
			t.Fatalf("err = %v, want ErrNoHubEpoch", err)
		}
	})
	epoch := &opsv1alpha1.HubEpoch{ObjectMeta: metav1.ObjectMeta{Name: opsv1alpha1.HubEpochName},
		Spec: opsv1alpha1.HubEpochSpec{EpochRef: opsv1alpha1.EpochRef{Sequence: 1, ID: "0123456789ab"}}}
	if err := c.Create(ctx, epoch); err != nil {
		t.Fatal(err)
	}

	var d1, d2, d3, d4 string
	t.Run("create", func(t *testing.T) {
		var changed bool
		var err error
		d1, changed, err = w.Sync(ctx, ns, name, deliveryv1alpha1.BundleClassTenant, 0, v(1))
		if err != nil || !changed {
			t.Fatalf("Sync = %v, %v", changed, err)
		}
		bd := getBD(t, c, ns, name)
		if !slices.Contains(bd.Finalizers, deliveryv1alpha1.AgentCleanupFinalizer) {
			t.Error("no agent-cleanup finalizer")
		}
		if bd.Spec.Epoch != epoch.Spec.EpochRef || bd.Spec.Class != deliveryv1alpha1.BundleClassTenant {
			t.Errorf("spec %+v", bd.Spec)
		}
		cms := contentCMs(t, c, ns)
		if len(cms) != 1 || cms[0].Name != bd.Spec.Source.Generated.Parts[0].ConfigMapName {
			t.Fatalf("ConfigMaps %v", cmNames(cms))
		}
		got := &cms[0]
		if got.Immutable == nil || !*got.Immutable || got.Labels[deliveryv1alpha1.LabelBundleDeployment] != name ||
			len(got.OwnerReferences) != 1 || got.OwnerReferences[0].UID != bd.UID {
			t.Errorf("ConfigMap %+v", got.ObjectMeta)
		}
		// agent 一侧能按 spec 取回并解出同样的内容。
		objs, err := Decode(*bd.Spec.Source.Generated, fetchFrom(ctx, c, ns))
		if err != nil {
			t.Fatal(err)
		}
		if len(objs) != 1 || objs[0].GetName() != "a" {
			t.Fatalf("decoded %v", objs)
		}
	})

	t.Run("unchanged", func(t *testing.T) {
		before := getBD(t, c, ns, name)
		d, changed, err := w.Sync(ctx, ns, name, deliveryv1alpha1.BundleClassTenant, 0, v(1))
		if err != nil || changed || d != d1 {
			t.Fatalf("Sync = %s, %v, %v", d, changed, err)
		}
		if after := getBD(t, c, ns, name); after.ResourceVersion != before.ResourceVersion {
			t.Fatal("an unchanged sync wrote the bundle deployment")
		}
	})

	t.Run("in-flight version superseded", func(t *testing.T) {
		// agent 还没应用 v1，就来了 v2：v1 的片随即回收。
		var err error
		d2, _, err = w.Sync(ctx, ns, name, deliveryv1alpha1.BundleClassTenant, 0, v(2))
		if err != nil {
			t.Fatal(err)
		}
		bd := getBD(t, c, ns, name)
		if got, want := cmNames(contentCMs(t, c, ns)), partNames(bd.Spec.Source.Generated); !slices.Equal(got, want) {
			t.Fatalf("ConfigMaps %v, want %v", got, want)
		}
		if _, ok := bd.Annotations[AnnotationPreviousParts]; ok {
			t.Fatal("no applied version, so nothing to keep")
		}
	})

	t.Run("applied version kept until the next is applied", func(t *testing.T) {
		reportApplied(t, c, ns, name) // agent 应用了 v2
		applied := partNames(getBD(t, c, ns, name).Spec.Source.Generated)
		var err error
		d3, _, err = w.Sync(ctx, ns, name, deliveryv1alpha1.BundleClassTenant, 0, v(3))
		if err != nil {
			t.Fatal(err)
		}
		bd := getBD(t, c, ns, name)
		prev := previous(bd)
		if prev == nil || prev.Digest != d2 {
			t.Fatalf("previous = %+v, want v2 %s", prev, d2)
		}
		want := append(partNames(bd.Spec.Source.Generated), applied...)
		slices.Sort(want)
		if got := cmNames(contentCMs(t, c, ns)); !slices.Equal(got, want) {
			t.Fatalf("ConfigMaps %v, want v3 and v2 %v", got, want)
		}

		// v3 还没应用又来了 v4：v3 回收，v2（已应用）仍保留。
		d4, _, err = w.Sync(ctx, ns, name, deliveryv1alpha1.BundleClassTenant, 0, v(4))
		if err != nil {
			t.Fatal(err)
		}
		bd = getBD(t, c, ns, name)
		if p := previous(bd); p == nil || p.Digest != d2 {
			t.Fatalf("previous = %+v, want v2", p)
		}
		want = append(partNames(bd.Spec.Source.Generated), applied...)
		slices.Sort(want)
		if got := cmNames(contentCMs(t, c, ns)); !slices.Equal(got, want) {
			t.Fatalf("ConfigMaps %v, want v4 and v2 %v", got, want)
		}

		// agent 应用了 v4：v2 回收，注解删除。
		reportApplied(t, c, ns, name)
		if _, _, err := w.Sync(ctx, ns, name, deliveryv1alpha1.BundleClassTenant, 0, v(4)); err != nil {
			t.Fatal(err)
		}
		bd = getBD(t, c, ns, name)
		if _, ok := bd.Annotations[AnnotationPreviousParts]; ok {
			t.Fatal("previous-parts annotation left after v4 was applied")
		}
		if got, want := cmNames(contentCMs(t, c, ns)), partNames(bd.Spec.Source.Generated); !slices.Equal(got, want) {
			t.Fatalf("ConfigMaps %v, want only v4 %v", got, want)
		}
		if d3 == d4 || d2 == d3 || d1 == d2 {
			t.Fatal("versions should have distinct digests")
		}
	})

	t.Run("revert to the applied version", func(t *testing.T) {
		// 已应用 v4，改成 v5 再改回 v4：v4 就是已应用的那一版，不必另记上一版。
		if _, _, err := w.Sync(ctx, ns, name, deliveryv1alpha1.BundleClassTenant, 0, v(5)); err != nil {
			t.Fatal(err)
		}
		if p := previous(getBD(t, c, ns, name)); p == nil || p.Digest != d4 {
			t.Fatalf("previous = %+v, want v4", p)
		}
		if _, _, err := w.Sync(ctx, ns, name, deliveryv1alpha1.BundleClassTenant, 0, v(4)); err != nil {
			t.Fatal(err)
		}
		bd := getBD(t, c, ns, name)
		if _, ok := bd.Annotations[AnnotationPreviousParts]; ok || bd.Spec.Source.Generated.Digest != d4 {
			t.Fatalf("annotations %v, digest %s", bd.Annotations, bd.Spec.Source.Generated.Digest)
		}
		if got, want := cmNames(contentCMs(t, c, ns)), partNames(bd.Spec.Source.Generated); !slices.Equal(got, want) {
			t.Fatalf("ConfigMaps %v, want %v", got, want)
		}
	})

	t.Run("epoch, priority and annotations", func(t *testing.T) {
		var e opsv1alpha1.HubEpoch
		if err := c.Get(ctx, types.NamespacedName{Name: opsv1alpha1.HubEpochName}, &e); err != nil {
			t.Fatal(err)
		}
		e.Spec.Sequence, e.Spec.ID = 2, "ba9876543210"
		if err := c.Update(ctx, &e); err != nil {
			t.Fatal(err)
		}
		_, changed, err := w.Sync(ctx, ns, name, deliveryv1alpha1.BundleClassTenant, 7, v(4), WithAnnotation("iam.matrspace.com/mcp-policy", "default@3"))
		if err != nil || !changed {
			t.Fatalf("Sync = %v, %v", changed, err)
		}
		bd := getBD(t, c, ns, name)
		if bd.Spec.Epoch != e.Spec.EpochRef || bd.Spec.Priority != 7 || bd.Annotations["iam.matrspace.com/mcp-policy"] != "default@3" {
			t.Fatalf("spec %+v annotations %v", bd.Spec, bd.Annotations)
		}
		if _, _, err := w.Sync(ctx, ns, name, deliveryv1alpha1.BundleClassTenant, 7, v(4), WithAnnotation("iam.matrspace.com/mcp-policy", "")); err != nil {
			t.Fatal(err)
		}
		if _, ok := getBD(t, c, ns, name).Annotations["iam.matrspace.com/mcp-policy"]; ok {
			t.Fatal("annotation not removed")
		}
		if _, _, err := w.Sync(ctx, ns, name, deliveryv1alpha1.BundleClassTenant, 7, v(4), WithAnnotation(AnnotationPreviousParts, "x")); err == nil {
			t.Fatal("the writer's own annotation must not be settable")
		}
	})

	t.Run("finalizer restored", func(t *testing.T) {
		bd := getBD(t, c, ns, name)
		bd.Finalizers = nil
		if err := c.Update(ctx, bd); err != nil {
			t.Fatal(err)
		}
		if _, _, err := w.Sync(ctx, ns, name, deliveryv1alpha1.BundleClassTenant, 7, v(4)); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(getBD(t, c, ns, name).Finalizers, deliveryv1alpha1.AgentCleanupFinalizer) {
			t.Fatal("finalizer not restored")
		}
	})

	t.Run("wrong class or name", func(t *testing.T) {
		if _, _, err := w.Sync(ctx, ns, name, deliveryv1alpha1.BundleClassSystem, 0, v(4)); err == nil {
			t.Fatal("a tenant.* name with class System must be rejected")
		}
		if _, _, err := w.Sync(ctx, ns, "component.x", deliveryv1alpha1.BundleClassComponent, 0, v(4)); err == nil {
			t.Fatal("component bundles carry no generated content")
		}
	})

	t.Run("shared part", func(t *testing.T) {
		// 两个内容为空的 BundleDeployment 共用同一片 ConfigMap（名字只由片摘要决定）。
		if _, _, err := w.Sync(ctx, ns, deliveryv1alpha1.SystemRegistration, deliveryv1alpha1.BundleClassSystem, 0, nil); err != nil {
			t.Fatal(err)
		}
		if _, _, err := w.Sync(ctx, ns, deliveryv1alpha1.TenantCluster, deliveryv1alpha1.BundleClassTenant, 0, nil); err != nil {
			t.Fatal(err)
		}
		reg := getBD(t, c, ns, deliveryv1alpha1.SystemRegistration)
		tc := getBD(t, c, ns, deliveryv1alpha1.TenantCluster)
		shared := reg.Spec.Source.Generated.Parts[0].ConfigMapName
		if tc.Spec.Source.Generated.Parts[0].ConfigMapName != shared {
			t.Fatal("empty contents should share a part")
		}
		var got corev1.ConfigMap
		if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: shared}, &got); err != nil {
			t.Fatal(err)
		}
		if !hasOwner(&got, reg.UID) || !hasOwner(&got, tc.UID) {
			t.Fatalf("owners %v", got.OwnerReferences)
		}
		// tenant.cluster 换了内容：共用的片只去掉它的属主，不删。
		if _, _, err := w.Sync(ctx, ns, deliveryv1alpha1.TenantCluster, deliveryv1alpha1.BundleClassTenant, 0, v(9)); err != nil {
			t.Fatal(err)
		}
		if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: shared}, &got); err != nil {
			t.Fatalf("shared part deleted: %v", err)
		}
		if !hasOwner(&got, reg.UID) || hasOwner(&got, tc.UID) {
			t.Fatalf("owners %v", got.OwnerReferences)
		}
	})

	t.Run("corrupt part replaced", func(t *testing.T) {
		enc, err := Encode(v(42))
		if err != nil {
			t.Fatal(err)
		}
		yes := true
		bad := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: enc.Parts[0].Name, Labels: map[string]string{deliveryv1alpha1.LabelBundleDeployment: "x"}},
			Immutable:  &yes,
			BinaryData: map[string][]byte{deliveryv1alpha1.ContentKey: []byte("not the content")},
		}
		if err := c.Create(ctx, bad); err != nil {
			t.Fatal(err)
		}
		if _, _, err := w.SyncEncoded(ctx, ns, "tenant.ws.other.0", deliveryv1alpha1.BundleClassTenant, 0, enc); err != nil {
			t.Fatal(err)
		}
		bd := getBD(t, c, ns, "tenant.ws.other.0")
		if _, err := Decode(*bd.Spec.Source.Generated, fetchFrom(ctx, c, ns)); err != nil {
			t.Fatalf("the corrupt part was not replaced: %v", err)
		}
	})

	t.Run("being deleted", func(t *testing.T) {
		bd := getBD(t, c, ns, name)
		if err := c.Delete(ctx, bd); err != nil {
			t.Fatal(err)
		}
		if _, _, err := w.Sync(ctx, ns, name, deliveryv1alpha1.BundleClassTenant, 7, v(4)); !errors.Is(err, ErrBeingDeleted) {
			t.Fatalf("err = %v, want ErrBeingDeleted", err)
		}
		// agent 清理完成、移除终结器之后对象消失；再 Sync 就是新建。
		bd = getBD(t, c, ns, name)
		bd.Finalizers = nil
		if err := c.Update(ctx, bd); err != nil {
			t.Fatal(err)
		}
		if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: name}, bd); !apierrors.IsNotFound(err) {
			t.Fatalf("bundle deployment still there: %v", err)
		}
		if _, changed, err := w.Sync(ctx, ns, name, deliveryv1alpha1.BundleClassTenant, 7, v(4)); err != nil || !changed {
			t.Fatalf("Sync = %v, %v", changed, err)
		}
	})
}
