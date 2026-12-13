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

package helmx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	chart "helm.sh/helm/v4/pkg/chart/v2"
	chartutil "helm.sh/helm/v4/pkg/chart/v2/util"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	extensionv1alpha1 "matrspace.com/matrspace/api/extension/v1alpha1"
	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	opsv1alpha1 "matrspace.com/matrspace/api/ops/v1alpha1"
	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
	"matrspace.com/matrspace/internal/delivery/componentname"
)

// CRDGVK 是唯一接受的 CRD 种类：apiextensions.k8s.io/v1 CustomResourceDefinition。
var CRDGVK = schema.GroupVersionKind{Group: "apiextensions.k8s.io", Version: "v1", Kind: "CustomResourceDefinition"}

// 等 CRD Established 的节奏（实现规格 X3 §7.3 第 8 步：1 秒轮询，60 秒为限）。变量而不是常量，测试可以缩短。
var (
	crdEstablishInterval = time.Second
	crdEstablishTimeout  = 60 * time.Second
)

// kernelAPIGroups 是内核自己的 API 组。它们的 CRD 由 matr-controller-manager 安装，不带 installation-uid
// 注解；ApplyCRDs 会接管没有这个注解的已有 CRD（例如管理员先装的 GPU Operator CRD），所以必须先把内核的
// 组排除：hub 上的 chart 不验签，一个 crds/ 里放了内核 CRD 名的组件 chart 否则就能悄悄换掉内核的 schema。
// 组名取自各 API 包，与内核注册的组同源（internal/scheme）。
var kernelAPIGroups = map[string]bool{
	clusterv1alpha1.GroupVersion.Group:   true,
	deliveryv1alpha1.GroupVersion.Group:  true,
	extensionv1alpha1.GroupVersion.Group: true,
	iamv1alpha1.GroupVersion.Group:       true,
	opsv1alpha1.GroupVersion.Group:       true,
	tenantv1alpha1.GroupVersion.Group:    true,
}

// maxCRDBytes 是 crds/ 里单个文件的上限。chart 层已经限制在 10 MiB 以内（实现规格 X3 §7.3 第 3 步），这里
// 只防止一个文件的 YAML 解码吃掉过多内存。
const maxCRDBytes = 4 << 20

// CRDsFromChart 读出 chart（含子 chart）crds/ 目录里的 CRD，按文件读入顺序返回。它不看 values：要 Helm
// 实际会带上的那些，先处理依赖（EnabledCRDs）。每个文档必须是
// apiextensions.k8s.io/v1 的 CustomResourceDefinition，名字不得重复；否则返回 ReasonChartInvalid。
func CRDsFromChart(ch *chart.Chart) ([]*unstructured.Unstructured, error) {
	var out []*unstructured.Unstructured
	seen := map[string]bool{}
	for _, crd := range ch.CRDObjects() {
		if crd.File == nil || len(crd.File.Data) == 0 {
			continue
		}
		if len(crd.File.Data) > maxCRDBytes {
			return nil, newError(ReasonChartInvalid, "%s is larger than %d bytes", crd.Filename, maxCRDBytes)
		}
		dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(crd.File.Data), 4096)
		for {
			var obj map[string]any
			if err := dec.Decode(&obj); err != nil {
				if errors.Is(err, io.EOF) {
					break
				}
				return nil, newError(ReasonChartInvalid, "%s: %v", crd.Filename, err)
			}
			if len(obj) == 0 {
				continue
			}
			u := &unstructured.Unstructured{Object: obj}
			if u.GroupVersionKind() != CRDGVK {
				return nil, newError(ReasonChartInvalid, "%s: %s %q is not an apiextensions.k8s.io/v1 CustomResourceDefinition",
					crd.Filename, u.GetObjectKind().GroupVersionKind(), u.GetName())
			}
			if u.GetName() == "" {
				return nil, newError(ReasonChartInvalid, "%s: CustomResourceDefinition without a name", crd.Filename)
			}
			if seen[u.GetName()] {
				return nil, newError(ReasonChartInvalid, "%s: CustomResourceDefinition %q appears twice", crd.Filename, u.GetName())
			}
			seen[u.GetName()] = true
			out = append(out, u)
		}
	}
	return out, nil
}

// EnabledCRDs 返回 Helm 安装或升级这份 chart 时实际带上的 CRD：先按 vals 处理依赖
// （chartutil.ProcessDependencies，Helm 的 install 与 upgrade 在读 crds/ 之前做的同一步），按子 chart 的
// condition 与 tags 去掉关掉的子 chart，再读余下各 chart 的 crds/（CRDsFromChart）。直接对没处理过的 chart
// 调 CRDsFromChart 会把关掉的子 chart 的 CRD 也算进来，ApplyCRDs 再强制接管集群里管理员自己装的同名
// CRD（例如关掉 gpu 里的 NFD、自己装了 NFD 的集群）。
//
// ProcessDependencies 就地改 chart（去掉子 chart、改别名、并入 import-values），所以 ch 必须是单独载入的
// 一份，不能是交给 InstallOrUpgrade 的那一份：Helm 要对原样的 chart 自己再处理一次。vals 不被修改。
func EnabledCRDs(ch *chart.Chart, vals map[string]any) ([]*unstructured.Unstructured, error) {
	if ch == nil || ch.Metadata == nil {
		return nil, newError(ReasonChartInvalid, "no chart")
	}
	if err := chartutil.ProcessDependencies(ch, vals); err != nil {
		return nil, newError(ReasonChartInvalid, "process dependencies of chart %s: %v", ch.Name(), err)
	}
	return CRDsFromChart(ch)
}

// ApplyCRDs 以 server-side apply（字段管理者 matr-extension，强制）应用组件的 CRD，并等它们 Established
// （RFC 0003 §12.3 第 2 条；总体设计 4.7“CRD 先于 chart”；实现规格 X3 §7.3 第 8 步）。
//
// 每个 CRD 加标签 extension.matrspace.com/name=<ext> 与注解 installation-uid=stage1:<ext>。写之前对全部
// CRD 先做两项检查，任何一项不过就一个都不写：
//   - 集群里已有的同名 CRD，status.storedVersions 里的每个版本都必须还在新 spec.versions 里，否则
//     ReasonCRDStoredVersionRemoved（RFC 0002 §6.7：去掉仍存着数据的版本会让这些对象读不出来）；
//   - 已有 CRD 的 installation-uid 注解属于别的扩展时 ReasonCRDConflict：两个组件不能互相改写对方的 CRD；
//   - CRD 的组是内核的 API 组（kernelAPIGroups）时 ReasonCRDConflict，不论集群里有没有这个 CRD：组件 chart
//     既不能改写内核的 CRD，也不能抢先建一个内核将来要装的 CRD。
//
// 没有 installation-uid 注解、组又不是内核组的已有 CRD 被接管（管理员先手装的同一份 CRD，例如 GPU Operator）。
//
// CRD 不随组件卸载删除（总体设计 4.7 第 1 条），本包也没有删除 CRD 的函数。c 是 matr-installer（agent、
// hub 上的进程内 agent）或 hub 管理员（bootstrap）的客户端；只用 unstructured 读写，不要求 scheme。
func ApplyCRDs(ctx context.Context, c client.Client, ext string, crds []*unstructured.Unstructured) error {
	if err := componentname.ValidateName(ext); err != nil {
		return err
	}
	uid := componentname.InstallationUID(ext)
	desired := make([]*unstructured.Unstructured, 0, len(crds))
	for _, in := range crds {
		if in.GroupVersionKind() != CRDGVK {
			return newError(ReasonChartInvalid, "%s %q is not an apiextensions.k8s.io/v1 CustomResourceDefinition", in.GroupVersionKind(), in.GetName())
		}
		if group, _, _ := unstructured.NestedString(in.Object, "spec", "group"); kernelAPIGroups[group] {
			return newError(ReasonCRDConflict, "CustomResourceDefinition %s is in the platform API group %s; component charts cannot ship or replace platform CRDs", in.GetName(), group)
		}
		u := in.DeepCopy()
		// 只保留声明式的部分：status、resourceVersion 等由 apiserver 维护，SSA 的请求体里不能带。
		unstructured.RemoveNestedField(u.Object, "status")
		for _, f := range []string{"resourceVersion", "uid", "creationTimestamp", "generation", "managedFields"} {
			unstructured.RemoveNestedField(u.Object, "metadata", f)
		}
		labels := u.GetLabels()
		if labels == nil {
			labels = map[string]string{}
		}
		labels[LabelExtensionName] = ext
		u.SetLabels(labels)
		ann := u.GetAnnotations()
		if ann == nil {
			ann = map[string]string{}
		}
		ann[AnnotationInstallationUID] = uid
		u.SetAnnotations(ann)

		existing := &unstructured.Unstructured{}
		existing.SetGroupVersionKind(CRDGVK)
		err := c.Get(ctx, types.NamespacedName{Name: u.GetName()}, existing)
		switch {
		case apierrors.IsNotFound(err):
		case err != nil:
			return fmt.Errorf("read CustomResourceDefinition %s: %w", u.GetName(), err)
		default:
			if owner := existing.GetAnnotations()[AnnotationInstallationUID]; owner != "" && owner != uid {
				return newError(ReasonCRDConflict, "CustomResourceDefinition %s belongs to %q, not %q", u.GetName(), owner, uid)
			}
			stored, _, _ := unstructured.NestedStringSlice(existing.Object, "status", "storedVersions")
			served := crdVersionNames(u)
			var removed []string
			for _, v := range stored {
				if !slices.Contains(served, v) {
					removed = append(removed, v)
				}
			}
			if len(removed) > 0 {
				return newError(ReasonCRDStoredVersionRemoved, "CustomResourceDefinition %s would drop stored version(s) %s (new versions: %s); migrate the stored objects and status.storedVersions first",
					u.GetName(), strings.Join(removed, ", "), strings.Join(served, ", "))
			}
		}
		desired = append(desired, u)
	}
	for _, u := range desired {
		if err := c.Apply(ctx, client.ApplyConfigurationFromUnstructured(u), client.FieldOwner(FieldManagerExtension), client.ForceOwnership); err != nil {
			return fmt.Errorf("apply CustomResourceDefinition %s: %w", u.GetName(), err)
		}
	}
	for _, u := range desired {
		if err := waitEstablished(ctx, c, u.GetName()); err != nil {
			return err
		}
	}
	return nil
}

func crdVersionNames(u *unstructured.Unstructured) []string {
	vs, _, _ := unstructured.NestedSlice(u.Object, "spec", "versions")
	var names []string
	for _, v := range vs {
		if m, ok := v.(map[string]any); ok {
			if n, _ := m["name"].(string); n != "" {
				names = append(names, n)
			}
		}
	}
	return names
}

func waitEstablished(ctx context.Context, c client.Client, name string) error {
	var last string
	err := wait.PollUntilContextTimeout(ctx, crdEstablishInterval, crdEstablishTimeout, true, func(ctx context.Context) (bool, error) {
		u := &unstructured.Unstructured{}
		u.SetGroupVersionKind(CRDGVK)
		if err := c.Get(ctx, types.NamespacedName{Name: name}, u); err != nil {
			// 读失败（例如连接抖动）不中止等待：记下原因，到时限时写进 CRDNotEstablished 的消息。
			last = err.Error()
			return false, nil //nolint:nilerr // 轮询里的读错误按“还没就绪”处理，见上
		}
		conds, _, _ := unstructured.NestedSlice(u.Object, "status", "conditions")
		for _, cond := range conds {
			m, _ := cond.(map[string]any)
			if m["type"] == "Established" {
				if m["status"] == "True" {
					return true, nil
				}
				last, _ = m["message"].(string)
			}
		}
		return false, nil
	})
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return newError(ReasonCRDNotEstablished, "CustomResourceDefinition %s not established within %s: %s", name, crdEstablishTimeout, last)
	}
	return nil
}
