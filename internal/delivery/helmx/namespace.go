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
	"context"
	"encoding/base64"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"matrspace.com/matrspace/internal/delivery/componentname"
)

// Pod 安全准入的标签（Kubernetes 的 pod-security.kubernetes.io）。enforce 与 warn 取同一级别。
const (
	labelPSAEnforce = "pod-security.kubernetes.io/enforce"
	labelPSAWarn    = "pod-security.kubernetes.io/warn"
)

// EnsureNamespace 建好 release 命名空间（实现规格 X3 §7.3 第 7 步，决定 X3-D6、XK9、XK10）：
//   - 以 server-side apply（字段管理者 matr-extension，强制）写 Namespace 的标签
//     extension.matrspace.com/name=<扩展名>、pod-security.kubernetes.io/enforce 与 warn=<r.PodSecurity>，
//     并去掉卸载时留下的 extension.matrspace.com/state；
//   - pullSecret（.dockerconfigjson 的内容）非空时，同样以 server-side apply 写 kubernetes.io/dockerconfigjson
//     类型的 Secret matr-registry-pull，chart 的 Pod 经 matrspace.imagePullSecrets 引用它；为空时删掉本函数
//     以前建的那一份（凭据被撤掉后不留旧凭据）。
//
// 命名空间由平台建而不由 chart 建：Helm 的 CreateNamespace 不带标签，chart 里的 Namespace 对象由
// PostRenderer 拒绝。r.PodSecurity 为空时取 DefaultPodSecurity。
func EnsureNamespace(ctx context.Context, c client.Client, r Release, pullSecret []byte) error {
	if err := r.validate(); err != nil {
		return err
	}
	psa := r.PodSecurity
	if psa == "" {
		psa = DefaultPodSecurity
	}
	ns := &unstructured.Unstructured{}
	ns.SetAPIVersion("v1")
	ns.SetKind("Namespace")
	ns.SetName(r.Namespace)
	ns.SetLabels(map[string]string{
		LabelExtensionName: r.Extension,
		labelPSAEnforce:    psa,
		labelPSAWarn:       psa,
	})
	if err := c.Apply(ctx, client.ApplyConfigurationFromUnstructured(ns), client.FieldOwner(FieldManagerExtension), client.ForceOwnership); err != nil {
		return newError(ReasonNamespaceFailed, "apply namespace %s: %v", r.Namespace, err)
	}
	// 卸载时的 state 标签用合并补丁写（见 MarkUninstalled），不属于上面的 apply，所以这里显式去掉。
	if _, ok := ns.GetLabels()[LabelExtensionState]; ok {
		patch := []byte(fmt.Sprintf(`{"metadata":{"labels":{%q:null}}}`, LabelExtensionState))
		if err := c.Patch(ctx, ns, client.RawPatch(types.MergePatchType, patch), client.FieldOwner(FieldManagerExtension)); err != nil {
			return newError(ReasonNamespaceFailed, "clear %s on namespace %s: %v", LabelExtensionState, r.Namespace, err)
		}
	}

	if len(pullSecret) == 0 {
		return deletePullSecret(ctx, c, r)
	}
	s := &unstructured.Unstructured{}
	s.SetAPIVersion("v1")
	s.SetKind("Secret")
	s.SetNamespace(r.Namespace)
	s.SetName(RegistryPullSecretName)
	s.SetLabels(map[string]string{LabelExtensionName: r.Extension})
	s.Object["type"] = string(corev1.SecretTypeDockerConfigJson)
	s.Object["data"] = map[string]any{corev1.DockerConfigJsonKey: base64.StdEncoding.EncodeToString(pullSecret)}
	if err := c.Apply(ctx, client.ApplyConfigurationFromUnstructured(s), client.FieldOwner(FieldManagerExtension), client.ForceOwnership); err != nil {
		return newError(ReasonNamespaceFailed, "apply secret %s/%s: %v", r.Namespace, RegistryPullSecretName, err)
	}
	return nil
}

// MarkUninstalled 在组件卸载后标记它的命名空间：加 extension.matrspace.com/state=uninstalled，删掉
// matr-registry-pull。命名空间本身与其中余下的对象保留（总体设计 4.7 第 1 条；实现规格 X3 §7.6）。
// 命名空间不存在时什么也不做。
func MarkUninstalled(ctx context.Context, c client.Client, r Release) error {
	if err := r.validate(); err != nil {
		return err
	}
	ns := &corev1.Namespace{}
	if err := c.Get(ctx, types.NamespacedName{Name: r.Namespace}, ns); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("read namespace %s: %w", r.Namespace, err)
	}
	if ns.Labels[LabelExtensionName] != r.Extension {
		// 不是这个扩展的命名空间（例如被别人占用的同名命名空间）：不动它。
		return nil
	}
	patch := []byte(fmt.Sprintf(`{"metadata":{"labels":{%q:%q}}}`, LabelExtensionState, StateUninstalled))
	if err := c.Patch(ctx, ns, client.RawPatch(types.MergePatchType, patch), client.FieldOwner(FieldManagerExtension)); err != nil {
		return fmt.Errorf("label namespace %s %s=%s: %w", r.Namespace, LabelExtensionState, StateUninstalled, err)
	}
	return deletePullSecret(ctx, c, r)
}

// deletePullSecret 删掉本包建的 matr-registry-pull（只删带本扩展标签的那一份）。
func deletePullSecret(ctx context.Context, c client.Client, r Release) error {
	s := &corev1.Secret{}
	err := c.Get(ctx, types.NamespacedName{Namespace: r.Namespace, Name: RegistryPullSecretName}, s)
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return newError(ReasonNamespaceFailed, "read secret %s/%s: %v", r.Namespace, RegistryPullSecretName, err)
	}
	if s.Labels[LabelExtensionName] != r.Extension {
		return nil
	}
	if err := c.Delete(ctx, s, client.Preconditions{UID: &s.UID}); err != nil && !apierrors.IsNotFound(err) {
		return newError(ReasonNamespaceFailed, "delete secret %s/%s: %v", r.Namespace, RegistryPullSecretName, err)
	}
	return nil
}

// validate 检查 Release 的扩展名，并确认命名空间在 matr-ext- 之下：本包只写扩展命名空间。
func (r Release) validate() error {
	if err := componentname.ValidateName(r.Extension); err != nil {
		return err
	}
	if r.Name == "" {
		return fmt.Errorf("helmx: release name is empty")
	}
	if len(r.Namespace) <= len(componentname.NamespacePrefix) || r.Namespace[:len(componentname.NamespacePrefix)] != componentname.NamespacePrefix {
		return fmt.Errorf("helmx: release namespace %q is not an extension namespace (%s<name>)", r.Namespace, componentname.NamespacePrefix)
	}
	if r.PodSecurity != "" && !ValidPodSecurity(r.PodSecurity) {
		return fmt.Errorf("helmx: pod security level %q is not restricted, baseline or privileged", r.PodSecurity)
	}
	return nil
}
