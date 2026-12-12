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

package apply

import (
	"slices"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

// MinHard 返回两份 ResourceQuota 上限的逐键最小值：缺的键按 +∞，所以只在一边有的键取那一边的值（多集群
// 规格 MC-11：“hard 每个键取 min(旧, 新)，缺键按 +∞；旧有新无的键保留”）。结果不比任何一边宽。
func MinHard(a, b corev1.ResourceList) corev1.ResourceList {
	out := corev1.ResourceList{}
	for k, v := range a {
		out[k] = v.DeepCopy()
	}
	for k, v := range b {
		if cur, ok := out[k]; !ok || v.Cmp(cur) < 0 {
			out[k] = v.DeepCopy()
		}
	}
	return out
}

// resourceListEqual 按数值比较两份资源清单（1Gi 与 1024Mi 相等）。
func resourceListEqual(a, b corev1.ResourceList) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		w, ok := b[k]
		if !ok || v.Cmp(w) != 0 {
			return false
		}
	}
	return true
}

// IntersectLimits 返回两份 LimitRange 的交集：同一 type 的项里 max 与 maxLimitRequestRatio 逐键取小、min 逐键
// 取大（缺的键不设限）；只在一边有的 type 原样保留（限制越多越窄）；default 与 defaultRequest 取 b 的值（b 没有
// 时取 a 的），再夹进交集后的 [min, max]。交集为空（某个键 min > max），或夹完之后仍不满足 kube-apiserver 的
// LimitRange 校验时返回 false：这时没有一份同时不宽于两边、又能写进去的 LimitRange，调用方不做第一步，直接在
// 第二步写新版。
func IntersectLimits(a, b []corev1.LimitRangeItem) ([]corev1.LimitRangeItem, bool) {
	byType := map[corev1.LimitType]*corev1.LimitRangeItem{}
	var order []corev1.LimitType
	for _, src := range [2][]corev1.LimitRangeItem{a, b} {
		for _, it := range src {
			cur, ok := byType[it.Type]
			if !ok {
				c := *it.DeepCopy()
				byType[it.Type] = &c
				order = append(order, it.Type)
				continue
			}
			cur.Max = minList(cur.Max, it.Max)
			cur.MaxLimitRequestRatio = minList(cur.MaxLimitRequestRatio, it.MaxLimitRequestRatio)
			cur.Min = maxList(cur.Min, it.Min)
			cur.Default = overlay(cur.Default, it.Default)
			cur.DefaultRequest = overlay(cur.DefaultRequest, it.DefaultRequest)
		}
	}
	out := make([]corev1.LimitRangeItem, 0, len(order))
	for _, t := range order {
		it := byType[t]
		clamp(it)
		if !validLimit(*it) {
			return nil, false
		}
		out = append(out, *it)
	}
	return out, true
}

func minList(a, b corev1.ResourceList) corev1.ResourceList {
	if a == nil && b == nil {
		return nil
	}
	return MinHard(a, b)
}

func maxList(a, b corev1.ResourceList) corev1.ResourceList {
	if a == nil && b == nil {
		return nil
	}
	out := corev1.ResourceList{}
	for k, v := range a {
		out[k] = v.DeepCopy()
	}
	for k, v := range b {
		if cur, ok := out[k]; !ok || v.Cmp(cur) > 0 {
			out[k] = v.DeepCopy()
		}
	}
	return out
}

// overlay 返回 a 被 b 逐键覆盖后的结果。
func overlay(a, b corev1.ResourceList) corev1.ResourceList {
	if a == nil && b == nil {
		return nil
	}
	out := corev1.ResourceList{}
	for k, v := range a {
		out[k] = v.DeepCopy()
	}
	for k, v := range b {
		out[k] = v.DeepCopy()
	}
	return out
}

// clamp 把 default 与 defaultRequest 夹进 [min, max]，并让 defaultRequest ≤ default。
func clamp(it *corev1.LimitRangeItem) {
	fit := func(l corev1.ResourceList) {
		for k, v := range l {
			if lo, ok := it.Min[k]; ok && v.Cmp(lo) < 0 {
				l[k] = lo.DeepCopy()
			}
			if hi, ok := it.Max[k]; ok && v.Cmp(hi) > 0 {
				l[k] = hi.DeepCopy()
			}
		}
	}
	fit(it.Default)
	fit(it.DefaultRequest)
	for k, req := range it.DefaultRequest {
		if lim, ok := it.Default[k]; ok && req.Cmp(lim) > 0 {
			it.DefaultRequest[k] = lim.DeepCopy()
		}
	}
}

// validLimit 按 kube-apiserver 的 LimitRange 校验检查一项（pkg/apis/core/validation.ValidateLimitRange 里与
// 取值大小有关的部分）：min ≤ defaultRequest ≤ default ≤ max；maxLimitRequestRatio ≥ 1，且同一资源有 min 与
// max 时不超过 max/min。
func validLimit(it corev1.LimitRangeItem) bool {
	le := func(a, b resource.Quantity) bool { return a.Cmp(b) <= 0 }
	keys := map[corev1.ResourceName]bool{}
	for _, l := range []corev1.ResourceList{it.Min, it.Max, it.Default, it.DefaultRequest} {
		for k := range l {
			keys[k] = true
		}
	}
	for k := range keys {
		lo, hasLo := it.Min[k]
		hi, hasHi := it.Max[k]
		def, hasDef := it.Default[k]
		req, hasReq := it.DefaultRequest[k]
		pairs := []struct {
			ok   bool
			a, b resource.Quantity
		}{
			{hasLo && hasHi, lo, hi}, {hasLo && hasDef, lo, def}, {hasLo && hasReq, lo, req},
			{hasDef && hasHi, def, hi}, {hasReq && hasHi, req, hi}, {hasReq && hasDef, req, def},
		}
		for _, p := range pairs {
			if p.ok && !le(p.a, p.b) {
				return false
			}
		}
	}
	one := resource.MustParse("1")
	for k, r := range it.MaxLimitRequestRatio {
		if r.Cmp(one) < 0 {
			return false
		}
		lo, hasLo := it.Min[k]
		hi, hasHi := it.Max[k]
		if hasLo && hasHi && lo.Sign() > 0 && r.AsApproximateFloat64() > hi.AsApproximateFloat64()/lo.AsApproximateFloat64() {
			return false
		}
	}
	return true
}

// limitsEqual 按数值比较两份 LimitRange 的项（同一 type 的项按值比较，顺序不计）。
func limitsEqual(a, b []corev1.LimitRangeItem) bool {
	if len(a) != len(b) {
		return false
	}
	for _, x := range a {
		i := slices.IndexFunc(b, func(y corev1.LimitRangeItem) bool { return y.Type == x.Type })
		if i < 0 {
			return false
		}
		y := b[i]
		for _, p := range [][2]corev1.ResourceList{{x.Max, y.Max}, {x.Min, y.Min}, {x.Default, y.Default},
			{x.DefaultRequest, y.DefaultRequest}, {x.MaxLimitRequestRatio, y.MaxLimitRequestRatio}} {
			if !resourceListEqual(p[0], p[1]) {
				return false
			}
		}
	}
	return true
}

// Pod 安全标准的级别，越往后越严（Kubernetes Pod Security Standards）。
var psaLevels = map[string]int{"privileged": 0, "baseline": 1, "restricted": 2}

// labelPSAEnforce 是命名空间上强制执行的 Pod 安全级别。
const labelPSAEnforce = "pod-security.kubernetes.io/enforce"

// stricterPSA 报告 next 的强制级别是否严于 prev。没有标签按 privileged（Pod 安全准入的默认值）；认不出的值
// 不算更严。
func stricterPSA(prev, next map[string]string) bool {
	level := func(l map[string]string) (int, bool) {
		v, ok := l[labelPSAEnforce]
		if !ok {
			return 0, true
		}
		n, ok := psaLevels[v]
		return n, ok
	}
	p, okP := level(prev)
	n, okN := level(next)
	return okP && okN && n > p
}
