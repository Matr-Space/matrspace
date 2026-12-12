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
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"

	"matrspace.com/matrspace/internal/rbac/names"
)

// Action 是计划里的一个动作。
type Action string

const (
	// ActionApply 以 server-side apply 写 Op.Object。
	ActionApply Action = "Apply"
	// ActionDelete 删除对象（只删带本来源标记的）。
	ActionDelete Action = "Delete"
	// ActionDisable 停用命名空间：写 Op.Object（只剩 matrspace.com/state: disabled 与本来源拥有的 Pod 安全标签），
	// 由 server-side apply 的字段归属去掉归属标签与本来源写过的其余平台键（RFC 0002 §6.5）。命名空间里有对象
	// 没有删成时不做（见 Applier.run）。
	ActionDisable Action = "Disable"
	// ActionDeleteNamespace 删除内容里带 matrspace.com/deletion: Requested 的命名空间（K-28）。
	ActionDeleteNamespace Action = "DeleteNamespace"
)

// Op 是计划里的一步操作。
type Op struct {
	Action Action
	Ref    ObjectRef
	// Object 是 Apply 与 Disable 要写的配置。
	Object *unstructured.Unstructured
	// Live 是计划时看到的集群现状（Delete、Disable、DeleteNamespace，以及修改已有对象的 Apply）。
	Live *unstructured.Unstructured
}

// Steps 是一次应用的两步。
type Steps struct {
	// Narrow 是第一步：删除与收窄。
	Narrow []Op
	// Widen 是第二步：新增与放宽。第一步有失败时不做。
	Widen []Op
	// Release 是不删除、只从本地清单里去掉的对象：被停用或被删除的命名空间里，不属于绑定与配额的其余对象
	// （NetworkPolicy 等）留在原处，随命名空间一起脱离平台管理。所在命名空间这次停用或删除做成了才放手。
	Release []ObjectRef
}

// PlanInput 是计划的输入。三份对象都按（组, 种类, 命名空间, 名字）对应。
type PlanInput struct {
	// Live 是集群里的现状：本来源记在清单里、仍带本来源标记的对象，加上内容里点名、集群里已有的对象
	// （不论标记）。计划以现状为基准，所以第二步失败后重算只剩第二步，第一步做过的不会重做。
	Live []*unstructured.Unstructured
	// Previous 是上次交给应用器的内容（本地清单）。与 Desired 相同、且集群里的写法已包含 Desired 的对象不再写。
	Previous []*unstructured.Unstructured
	// Desired 是这次要达到的内容（已经 ValidateContent 整理、盖好归属标签，已合并同一来源的全部分片）。
	Desired []*unstructured.Unstructured
	// FieldManager 是本来源的字段管理者。停用命名空间时据现状的 managedFields 留下本来源拥有的 Pod 安全标签。
	FieldManager string
	// Orphaned 是删除整个分片时被挡下（别人认领了）的命名空间：命名空间本身不在现状与目标里、不动，其中
	// 本来源的对象按停用的规则处理——授权与配额删除，其余放手。
	Orphaned map[string]bool
}

// Plan 算出从现状到目标的两步（RFC 0002 §6.5、§6.8；多集群规格 MC-11 的表）。
//
// 一个对象只在现状里（目标里删掉了）：
//   - ClusterRole、Role、RoleBinding、ClusterRoleBinding 在第一步删除；
//   - Namespace 不删除，在第一步最后停用；它里面的 RoleBinding、ResourceQuota、LimitRange 在第一步删除（护栏 1
//     只允许租户应用身份在带归属标签的命名空间里写，所以要赶在去掉归属标签之前，其中有删除没做成时不停用），
//     其余对象只从清单里去掉；PlanInput.Orphaned 里的命名空间同样处理其中的对象，命名空间本身不动；
//   - ResourceQuota、LimitRange、NetworkPolicy、准入策略与其余种类在第二步删除（删限制是放宽）。
//
// 一个对象只在目标里（新增）：
//   - Namespace 在第二步创建；带删除注解的不创建；
//   - 授权类（角色与绑定）在第二步创建；
//   - 限制类（配额、LimitRange、NetworkPolicy、准入策略）与其余种类在第一步创建——所在命名空间要在第二步才
//     创建的除外，它们随命名空间放在第二步，排在命名空间之后、绑定之前。
//
// 两边都有：
//   - ClusterRole、Role：第一步写新旧规则的交集（IntersectRules），第二步写新规则；
//   - RoleBinding、ClusterRoleBinding：roleRef 变了的第一步删除、第二步重建（roleRef 不可改）；否则第一步写
//     新旧主体的交集，第二步写新主体；
//   - ResourceQuota：第一步写逐键最小值（MinHard），第二步写新值；scopes 或 scopeSelector 变了的无从求交，
//     只在第二步写新版；
//   - LimitRange：第一步写交集（IntersectLimits），求不出时只在第二步写新版；
//   - Namespace：带删除注解的第一步写上注解、在第一步最后删除，它里面的授权类对象在第一步删除、其余随命名空间
//     一起删除；Pod 安全强制级别变严的在第一步写，其余在第二步写；
//   - NetworkPolicy、准入策略与其余种类在第二步写（修改是收窄还是放宽无从判断，按放宽处理）。
//
// 新版不比旧版宽时整个对象在第一步一次写完。与现状相同、且上次交给应用器的内容也相同的对象不写。
//
// 每一步里删除先于写入，删除按种类顺序的反序，写入按正序（ClusterRole → Namespace → 配额等 → 其余 → 准入策略
// → RoleBinding → ClusterRoleBinding）；第二步写入先于删除，换名的 NetworkPolicy 不会出现两边都没有的间隙。
func Plan(in PlanInput) (Steps, error) {
	live, err := indexObjects(in.Live)
	if err != nil {
		return Steps{}, fmt.Errorf("live: %w", err)
	}
	prev, err := indexObjects(in.Previous)
	if err != nil {
		return Steps{}, fmt.Errorf("previous: %w", err)
	}
	want, err := indexObjects(in.Desired)
	if err != nil {
		return Steps{}, fmt.Errorf("desired: %w", err)
	}

	p := planner{
		live: live, prev: prev, want: want, manager: in.FieldManager, orphaned: in.Orphaned,
		deleting: map[string]bool{}, created: map[string]bool{}, disabled: map[string]bool{},
	}
	for k, d := range want {
		if k.group == "" && k.kind == kindNamespace {
			switch {
			case deletionRequested(d):
				p.deleting[k.name] = true
			case live[k] == nil:
				p.created[k.name] = true
			}
		}
	}
	for k := range live {
		if k.group == "" && k.kind == kindNamespace && want[k] == nil {
			p.disabled[k.name] = true
		}
	}
	// 要删除的命名空间里不再写任何对象：授权类在第一步删除，其余随命名空间一起删除。
	for k := range want {
		if k.namespace != "" && p.deleting[k.namespace] {
			delete(want, k)
		}
	}

	refs := make([]ObjectRef, 0, len(live)+len(want))
	seen := map[objKey]bool{}
	for _, m := range []map[objKey]*unstructured.Unstructured{live, want} {
		for k, u := range m {
			if !seen[k] {
				seen[k] = true
				refs = append(refs, RefOf(u))
			}
		}
	}
	slices.SortFunc(refs, compareRefs)
	for _, r := range refs {
		k := r.key()
		a, d := live[k], want[k]
		switch {
		case a == nil:
			p.added(r, d)
		case d == nil:
			p.removed(r, a)
		default:
			if err := p.changed(r, a, prev[k], d); err != nil {
				return Steps{}, fmt.Errorf("%s: %w", r, err)
			}
		}
	}

	var s Steps
	s.Narrow = append(s.Narrow, reversed(p.narrowDelete)...)
	s.Narrow = append(s.Narrow, p.narrowApply...)
	s.Narrow = append(s.Narrow, p.disable...)
	s.Narrow = append(s.Narrow, p.deleteNS...)
	s.Widen = append(s.Widen, p.widenApply...)
	s.Widen = append(s.Widen, reversed(p.widenDelete)...)
	s.Release = p.release
	return s, nil
}

type planner struct {
	live, prev, want map[objKey]*unstructured.Unstructured
	manager          string
	// deleting：目标里带删除注解的命名空间；created：这次新建的命名空间；disabled：目标里删掉的命名空间；
	// orphaned：见 PlanInput.Orphaned。
	deleting, created, disabled, orphaned map[string]bool

	narrowDelete, narrowApply, disable, deleteNS []Op
	widenApply, widenDelete                      []Op
	release                                      []ObjectRef
}

func (p *planner) added(r ObjectRef, d *unstructured.Unstructured) {
	c := categoryOf(r.Group, r.Kind)
	switch {
	case c == catNamespace:
		if !p.deleting[r.Name] {
			p.widenApply = append(p.widenApply, Op{Action: ActionApply, Ref: r, Object: d})
		}
	case c.isGrant(), r.Namespace != "" && p.created[r.Namespace]:
		p.widenApply = append(p.widenApply, Op{Action: ActionApply, Ref: r, Object: d})
	default:
		p.narrowApply = append(p.narrowApply, Op{Action: ActionApply, Ref: r, Object: d})
	}
}

func (p *planner) removed(r ObjectRef, a *unstructured.Unstructured) {
	c := categoryOf(r.Group, r.Kind)
	del := Op{Action: ActionDelete, Ref: r, Live: a}
	released := p.disabled[r.Namespace] || p.orphaned[r.Namespace]
	switch {
	case c == catNamespace:
		p.disable = append(p.disable, Op{Action: ActionDisable, Ref: r, Object: disableConfig(a, p.manager), Live: a})
	case r.Namespace != "" && (released || p.deleting[r.Namespace]):
		if c.isGrant() || released && (c == catResourceQuota || c == catLimitRange) {
			p.narrowDelete = append(p.narrowDelete, del)
		} else {
			p.release = append(p.release, r)
		}
	case c.isGrant():
		p.narrowDelete = append(p.narrowDelete, del)
	default:
		p.widenDelete = append(p.widenDelete, del)
	}
}

func (p *planner) changed(r ObjectRef, a, prev, d *unstructured.Unstructured) error {
	stale := needsWrite(d, a, prev)
	apply := func(obj *unstructured.Unstructured) Op { return Op{Action: ActionApply, Ref: r, Object: obj, Live: a} }
	// narrowOrWiden 是有收窄形式的种类的公共规则：within 表示新版不比旧版宽，narrowed 是第一步要写的交集，
	// shrink 表示交集比现状窄。
	narrowOrWiden := func(within, shrink bool, narrowed func() (*unstructured.Unstructured, error)) error {
		if within {
			if shrink || stale {
				p.narrowApply = append(p.narrowApply, apply(d))
			}
			return nil
		}
		if shrink {
			n, err := narrowed()
			if err != nil {
				return err
			}
			p.narrowApply = append(p.narrowApply, apply(n))
		}
		p.widenApply = append(p.widenApply, apply(d))
		return nil
	}

	switch categoryOf(r.Group, r.Kind) {
	case catNamespace:
		if deletionRequested(d) {
			if stale || !deletionRequested(a) {
				p.narrowApply = append(p.narrowApply, apply(d))
			}
			p.deleteNS = append(p.deleteNS, Op{Action: ActionDeleteNamespace, Ref: r, Live: a})
			return nil
		}
		if stale {
			if stricterPSA(a.GetLabels(), d.GetLabels()) {
				p.narrowApply = append(p.narrowApply, apply(d))
			} else {
				p.widenApply = append(p.widenApply, apply(d))
			}
		}
		return nil

	case catClusterRole, catRole:
		var old, next struct {
			Rules []rbacv1.PolicyRule `json:"rules"`
		}
		if err := fromUnstructured(a, &old); err != nil {
			return err
		}
		if err := fromUnstructured(d, &next); err != nil {
			return err
		}
		inter := IntersectRules(old.Rules, next.Rules)
		return narrowOrWiden(rulesCover(inter, next.Rules), !rulesCover(inter, old.Rules), func() (*unstructured.Unstructured, error) {
			return withField(d, inter, "rules")
		})

	case catRoleBinding, catClusterRoleBinding:
		var old, next struct {
			RoleRef  rbacv1.RoleRef   `json:"roleRef"`
			Subjects []rbacv1.Subject `json:"subjects"`
		}
		if err := fromUnstructured(a, &old); err != nil {
			return err
		}
		if err := fromUnstructured(d, &next); err != nil {
			return err
		}
		if old.RoleRef != next.RoleRef {
			p.narrowDelete = append(p.narrowDelete, Op{Action: ActionDelete, Ref: r, Live: a})
			p.widenApply = append(p.widenApply, apply(d))
			return nil
		}
		inter := IntersectSubjects(old.Subjects, next.Subjects)
		return narrowOrWiden(subjectsSubset(next.Subjects, old.Subjects), !subjectsSubset(old.Subjects, inter), func() (*unstructured.Unstructured, error) {
			return withField(d, inter, "subjects")
		})

	case catResourceQuota:
		var old, next corev1.ResourceQuota
		if err := fromUnstructured(a, &old); err != nil {
			return err
		}
		if err := fromUnstructured(d, &next); err != nil {
			return err
		}
		if !reflect.DeepEqual(old.Spec.Scopes, next.Spec.Scopes) || !reflect.DeepEqual(old.Spec.ScopeSelector, next.Spec.ScopeSelector) {
			if stale {
				p.widenApply = append(p.widenApply, apply(d))
			}
			return nil
		}
		hard := MinHard(old.Spec.Hard, next.Spec.Hard)
		return narrowOrWiden(resourceListEqual(hard, next.Spec.Hard), !resourceListEqual(hard, old.Spec.Hard), func() (*unstructured.Unstructured, error) {
			return withField(d, hard, "spec", "hard")
		})

	case catLimitRange:
		var old, next corev1.LimitRange
		if err := fromUnstructured(a, &old); err != nil {
			return err
		}
		if err := fromUnstructured(d, &next); err != nil {
			return err
		}
		limits, ok := IntersectLimits(old.Spec.Limits, next.Spec.Limits)
		if !ok {
			if stale {
				p.widenApply = append(p.widenApply, apply(d))
			}
			return nil
		}
		return narrowOrWiden(limitsEqual(limits, next.Spec.Limits), !limitsEqual(limits, old.Spec.Limits), func() (*unstructured.Unstructured, error) {
			return withField(d, limits, "spec", "limits")
		})
	}

	if stale {
		p.widenApply = append(p.widenApply, apply(d))
	}
	return nil
}

// disableConfig 返回停用命名空间时要写的配置：只留 matrspace.com/state: disabled 与本来源（字段管理者 manager）
// 在现状里拥有的 Pod 安全标签。server-side apply 只去掉本来源单独拥有、配置里没有的字段：归属标签
// matrspace.com/owner、本来源标记、企业空间与项目标签、项目 UID 注解在只由本来源写过时随之去掉；Pod 安全标签
// 留着，停用的命名空间不会因此放宽。哪些 Pod 安全标签归本来源，看现状的 managedFields，不看清单里的内容：内容
// 在应用之前就先写成了新一版，上一次没做完时它不是集群里的样子。
//
// 别的管理者也拥有的键不会被去掉：接管来的 alpha.1 环境命名空间上，alpha.1 的项目控制器同样拥有
// matrspace.com/project-environment 与项目 UID 注解，停用之后它们还在。所以“释放后的命名空间只能走导入”
// （RFC 0002 §6.5）不靠这里去掉标记，靠命名空间规则表：带 matrspace.com/state: disabled 的命名空间一律不再
// 应用、不再接管（tenantsync.Decide）。
func disableConfig(live *unstructured.Unstructured, manager string) *unstructured.Unstructured {
	labels := map[string]any{names.LabelNamespaceState: names.NamespaceStateDisabled}
	owned := ownedMetadataKeys(live.GetManagedFields(), manager, "labels")
	for k, v := range live.GetLabels() {
		if psaKey(k) && owned[k] {
			labels[k] = v
		}
	}
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       kindNamespace,
		"metadata":   map[string]any{"name": live.GetName(), "labels": labels},
	}}
}

func psaKey(k string) bool {
	const p = "pod-security.kubernetes.io/"
	return len(k) > len(p) && k[:len(p)] == p
}

// deletionRequested 报告命名空间带 matrspace.com/deletion: Requested。
func deletionRequested(u *unstructured.Unstructured) bool {
	return u.GetAnnotations()[names.AnnotationNamespaceDeletion] == names.NamespaceDeletionRequested
}

// needsWrite 报告目标对象 d 要不要写：上次交给应用器的内容不同，或集群里的写法不包含 d 的全部字段（被人改过，
// 或上次没写成）。集群里多出来的字段（服务端默认值、别人的标签）不算不同。
func needsWrite(d, live, prev *unstructured.Unstructured) bool {
	if prev == nil || !sameContent(prev, d) {
		return true
	}
	return !subsetOf(comparable(d), live.Object)
}

// comparable 返回 d 里参与比较的部分：去掉 metadata 里名字、命名空间、标签、注解之外的字段。标签与注解是
// 别的管理者也会加键的映射，内容里没有键的不参与比较。
func comparable(d *unstructured.Unstructured) map[string]any {
	out := maps.Clone(d.Object)
	if meta, ok := d.Object["metadata"].(map[string]any); ok {
		m := map[string]any{}
		for _, f := range []string{"name", "namespace", "labels", "annotations"} {
			v, ok := meta[f]
			if !ok || (f == "labels" || f == "annotations") && isEmpty(v) {
				continue
			}
			m[f] = v
		}
		out["metadata"] = m
	}
	return out
}

// subsetOf 报告 want 的每个字段都在 have 里且取值相同。列表按位置比较、长度要相同（RBAC 的规则、主体等都是
// 原子列表）；数字按值比较。want 里的空值（null、空对象、空列表）要求 have 也是空值或缺省：空对象往往就是
// 意思本身（NetworkPolicy 的 podSelector: {} 选中全部 Pod，被人改成带 matchLabels 就窄了），不能当作“任何
// 取值都包含它”。
func subsetOf(want, have any) bool {
	switch w := want.(type) {
	case map[string]any:
		h, _ := have.(map[string]any)
		if len(w) == 0 {
			return isEmpty(have)
		}
		for k, wv := range w {
			hv, ok := h[k]
			if !ok {
				if isEmpty(wv) {
					continue
				}
				return false
			}
			if !subsetOf(wv, hv) {
				return false
			}
		}
		return true
	case []any:
		h, _ := have.([]any)
		if len(w) != len(h) {
			return false
		}
		for i := range w {
			if !subsetOf(w[i], h[i]) {
				return false
			}
		}
		return true
	case nil:
		return isEmpty(have)
	}
	if wf, ok := number(want); ok {
		hf, ok := number(have)
		return ok && wf == hf
	}
	return want == have
}

func isEmpty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case map[string]any:
		return len(x) == 0
	case []any:
		return len(x) == 0
	}
	return false
}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case int64:
		return float64(x), true
	case int:
		return float64(x), true
	case int32:
		return float64(x), true
	case float64:
		return x, true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}

// sameContent 报告两份内容对象序列化后相同（键排序，数字按值）。
func sameContent(a, b *unstructured.Unstructured) bool {
	x, err1 := json.Marshal(a.Object)
	y, err2 := json.Marshal(b.Object)
	return err1 == nil && err2 == nil && string(x) == string(y)
}

func fromUnstructured(u *unstructured.Unstructured, out any) error {
	return runtime.DefaultUnstructuredConverter.FromUnstructured(u.Object, out)
}

// withField 返回 d 的副本，把 path 处的字段换成 v（经 JSON 转成 unstructured 的写法）。
func withField(d *unstructured.Unstructured, v any, path ...string) (*unstructured.Unstructured, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var val any
	if err := json.Unmarshal(b, &val); err != nil {
		return nil, err
	}
	out := d.DeepCopy()
	if err := unstructured.SetNestedField(out.Object, runtime.DeepCopyJSONValue(normalizeJSON(val)), path...); err != nil {
		return nil, err
	}
	return out, nil
}

// normalizeJSON 把 encoding/json 解出的 float64 整数换成 int64，与 unstructured 的写法一致（DeepCopyJSONValue
// 只认 int64 与 float64）。
func normalizeJSON(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			x[k] = normalizeJSON(e)
		}
	case []any:
		for i, e := range x {
			x[i] = normalizeJSON(e)
		}
	case float64:
		if x == float64(int64(x)) {
			return int64(x)
		}
	}
	return v
}

func indexObjects(objs []*unstructured.Unstructured) (map[objKey]*unstructured.Unstructured, error) {
	m := make(map[objKey]*unstructured.Unstructured, len(objs))
	for _, u := range objs {
		k := keyOf(u)
		if _, dup := m[k]; dup {
			return nil, fmt.Errorf("%s appears twice", RefOf(u))
		}
		m[k] = u
	}
	return m, nil
}

func reversed(ops []Op) []Op {
	out := slices.Clone(ops)
	slices.Reverse(out)
	return out
}
