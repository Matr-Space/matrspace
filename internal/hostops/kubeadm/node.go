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

package kubeadm

import (
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"
)

// kubeletLabels 是 kubelet 可以用 --node-labels 自设的 kubernetes.io 与 k8s.io 命名空间里的标签
// （k8s.io/kubelet/pkg/apis 的 kubeletLabels；kubelet 自 1.16 起拒绝这两个命名空间里其余的标签，
// NodeRestriction 准入插件按同一份清单放行）。
var kubeletLabels = []string{
	"kubernetes.io/hostname",
	"topology.kubernetes.io/zone",
	"topology.kubernetes.io/region",
	"failure-domain.beta.kubernetes.io/zone",
	"failure-domain.beta.kubernetes.io/region",
	"beta.kubernetes.io/instance-type",
	"node.kubernetes.io/instance-type",
	"kubernetes.io/os",
	"kubernetes.io/arch",
	"beta.kubernetes.io/os",
	"beta.kubernetes.io/arch",
}

// kubeletLabelNamespaces 下（含子域）的标签 kubelet 都可以自设。
var kubeletLabelNamespaces = []string{"kubelet.kubernetes.io", "node.kubernetes.io"}

// isKubeletLabel 报告 kubelet 能不能在注册时自设这个标签：kubernetes.io 与 k8s.io 命名空间（含子域）里只有
// 上面的清单与两个命名空间可以；node-restriction.kubernetes.io 前缀留给管理员，kubelet 永远不能设
// （NodeRestriction）。其余命名空间都可以。
func isKubeletLabel(key string) bool {
	if slices.Contains(kubeletLabels, key) {
		return true
	}
	ns, _, ok := strings.Cut(key, "/")
	if !ok {
		return true // 没有前缀的标签不在保留命名空间里
	}
	for _, allowed := range kubeletLabelNamespaces {
		if ns == allowed || strings.HasSuffix(ns, "."+allowed) {
			return true
		}
	}
	reserved := func(suffix string) bool { return ns == suffix || strings.HasSuffix(ns, "."+suffix) }
	return !reserved("kubernetes.io") && !reserved("k8s.io")
}

// validateLabels 检查节点标签：键是合法的限定名、值是合法的标签值、kubelet 可以自设。Host 的 CEL 已经只放行
// kubelet 可自设的前缀（lc §6.1），这里再查一遍，因为写进 kubelet 参数的值不能信任 hub。
func validateLabels(labels map[string]string) error {
	for k, v := range labels {
		if errs := validation.IsQualifiedName(k); len(errs) > 0 {
			return reject(RuleOptions, "nodeLabels", "key %q: %s", k, strings.Join(errs, "; "))
		}
		if errs := validation.IsValidLabelValue(v); len(errs) > 0 {
			return reject(RuleOptions, "nodeLabels", "value of %q: %s", k, strings.Join(errs, "; "))
		}
		if !isKubeletLabel(k) {
			return reject(RuleOptions, "nodeLabels", "kubelet may not set label %q at registration", k)
		}
	}
	return nil
}

// validateTaints 检查污点的写法：键是限定名、值是标签值、效果是三种之一，同一个键加效果不重复。
func validateTaints(taints []Taint) error {
	seen := map[string]bool{}
	for _, t := range taints {
		if errs := validation.IsQualifiedName(t.Key); len(errs) > 0 {
			return reject(RuleOptions, "nodeTaints", "key %q: %s", t.Key, strings.Join(errs, "; "))
		}
		if errs := validation.IsValidLabelValue(t.Value); len(errs) > 0 {
			return reject(RuleOptions, "nodeTaints", "value of %q: %s", t.Key, strings.Join(errs, "; "))
		}
		switch t.Effect {
		case "NoSchedule", "PreferNoSchedule", "NoExecute":
		default:
			return reject(RuleOptions, "nodeTaints", "effect %q of %q is not NoSchedule, PreferNoSchedule or NoExecute", t.Effect, t.Key)
		}
		if seen[t.Key+":"+t.Effect] {
			return reject(RuleOptions, "nodeTaints", "taint %s:%s is listed twice", t.Key, t.Effect)
		}
		seen[t.Key+":"+t.Effect] = true
	}
	return nil
}

// nodeLabelsArg 返回 --node-labels 的值：按键排序的 k=v，逗号分隔；没有标签时为空。
func nodeLabelsArg(labels map[string]string) string {
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+labels[k])
	}
	return strings.Join(parts, ",")
}
