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
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	rbacvalidation "k8s.io/component-helpers/auth/rbac/validation"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

const testOwner = "tenant.ws.ws-uid"

func toU(t testing.TB, o runtime.Object) *unstructured.Unstructured {
	t.Helper()
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(o)
	if err != nil {
		t.Fatal(err)
	}
	u := &unstructured.Unstructured{Object: m}
	unstructured.RemoveNestedField(u.Object, "metadata", "creationTimestamp")
	unstructured.RemoveNestedField(u.Object, "status")
	setOwnerLabel(u, testOwner)
	return u
}

func om(ns, name string) metav1.ObjectMeta { return metav1.ObjectMeta{Namespace: ns, Name: name} }

func crU(t testing.TB, name string, rules ...rbacv1.PolicyRule) *unstructured.Unstructured {
	return toU(t, &rbacv1.ClusterRole{TypeMeta: metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRole"}, ObjectMeta: om("", name), Rules: rules})
}

func groups(gs ...string) []rbacv1.Subject {
	out := []rbacv1.Subject{}
	for _, g := range gs {
		out = append(out, rbacv1.Subject{Kind: rbacv1.GroupKind, APIGroup: rbacv1.GroupName, Name: g})
	}
	return out
}

func rbU(t testing.TB, ns, name, role string, gs ...string) *unstructured.Unstructured {
	kind := "RoleBinding"
	if ns == "" {
		kind = "ClusterRoleBinding"
	}
	ref := rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: role}
	if ns == "" {
		return toU(t, &rbacv1.ClusterRoleBinding{TypeMeta: metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: kind}, ObjectMeta: om("", name), RoleRef: ref, Subjects: groups(gs...)})
	}
	return toU(t, &rbacv1.RoleBinding{TypeMeta: metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: kind}, ObjectMeta: om(ns, name), RoleRef: ref, Subjects: groups(gs...)})
}

func nsU(t testing.TB, name string, labels map[string]string, annotations map[string]string) *unstructured.Unstructured {
	l := map[string]string{names.LabelNamespaceOwner: "claim-" + name}
	for k, v := range labels {
		l[k] = v
	}
	n := &corev1.Namespace{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Namespace"}, ObjectMeta: metav1.ObjectMeta{Name: name, Labels: l, Annotations: annotations}}
	u := toU(t, n)
	unstructured.RemoveNestedField(u.Object, "spec")
	return u
}

func rqU(t testing.TB, ns, name string, hard corev1.ResourceList) *unstructured.Unstructured {
	return toU(t, &corev1.ResourceQuota{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "ResourceQuota"}, ObjectMeta: om(ns, name), Spec: corev1.ResourceQuotaSpec{Hard: hard}})
}

func npU(t testing.TB, ns, name string, ingress bool) *unstructured.Unstructured {
	p := &networkingv1.NetworkPolicy{TypeMeta: metav1.TypeMeta{APIVersion: "networking.k8s.io/v1", Kind: "NetworkPolicy"}, ObjectMeta: om(ns, name),
		Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}}}
	if ingress {
		p.Spec.Ingress = []networkingv1.NetworkPolicyIngressRule{{}}
	}
	return toU(t, p)
}

func lrU(t testing.TB, ns, name string, items ...corev1.LimitRangeItem) *unstructured.Unstructured {
	return toU(t, &corev1.LimitRange{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "LimitRange"}, ObjectMeta: om(ns, name), Spec: corev1.LimitRangeSpec{Limits: items}})
}

func genericU(apiVersion, kind, ns, name string, data map[string]any) *unstructured.Unstructured {
	u := obj(apiVersion, kind, ns, name, owned(testOwner), data)
	return u
}

func objs(us ...*unstructured.Unstructured) []*unstructured.Unstructured { return us }

// managed 给 u 加一条 managedFields：manager 以 op 拥有 labels 里的这些键（apiserver 的 FieldsV1 写法）。
func managed(u *unstructured.Unstructured, manager string, op metav1.ManagedFieldsOperationType, labels ...string) *unstructured.Unstructured {
	fields := `{"f:metadata":{"f:labels":{".":{}`
	for _, k := range labels {
		fields += fmt.Sprintf(`,"f:%s":{}`, k)
	}
	fields += `}}}`
	u.SetManagedFields(append(u.GetManagedFields(), metav1.ManagedFieldsEntry{Manager: manager, Operation: op, APIVersion: "v1",
		FieldsType: "FieldsV1", FieldsV1: &metav1.FieldsV1{Raw: []byte(fields)}}))
	return u
}

// opLine 把一个操作写成“动作 种类 [命名空间/]名字”，表驱动的期望好读。
func opLine(op Op) string {
	n := op.Ref.Name
	if op.Ref.Namespace != "" {
		n = op.Ref.Namespace + "/" + n
	}
	return string(op.Action) + " " + op.Ref.Kind + " " + n
}

func lines(ops []Op) []string {
	out := []string{}
	for _, op := range ops {
		out = append(out, opLine(op))
	}
	return out
}

func refLines(refs []ObjectRef) []string {
	out := []string{}
	for _, r := range refs {
		n := r.Name
		if r.Namespace != "" {
			n = r.Namespace + "/" + n
		}
		out = append(out, r.Kind+" "+n)
	}
	return out
}

var (
	podsGet     = rule(ss(""), ss("pods"), ss("get"))
	podsList    = rule(ss(""), ss("pods"), ss("list"))
	secretsGet  = rule(ss(""), ss("secrets"), ss("get"))
	servicesGet = rule(ss(""), ss("services"), ss("get"))
)

func TestPlanTable(t *testing.T) {
	ws := "shop-web-dev"
	manager := names.AgentFieldManager(testOwner)
	cases := []struct {
		name                 string
		live, prev, desired  []*unstructured.Unstructured
		orphaned             []string
		narrow, widen, relse []string
		check                func(t *testing.T, s Steps)
	}{
		{
			name:    "binding subjects narrowed then widened",
			live:    objs(rbU(t, ws, "matr:workspace:admin", "r", "a", "b")),
			desired: objs(rbU(t, ws, "matr:workspace:admin", "r", "b", "c")),
			narrow:  []string{"Apply RoleBinding shop-web-dev/matr:workspace:admin"},
			widen:   []string{"Apply RoleBinding shop-web-dev/matr:workspace:admin"},
			check: func(t *testing.T, s Steps) {
				var rb rbacv1.RoleBinding
				if err := fromUnstructured(s.Narrow[0].Object, &rb); err != nil {
					t.Fatal(err)
				}
				if len(rb.Subjects) != 1 || rb.Subjects[0].Name != "b" {
					t.Fatalf("step 1 subjects = %+v, want only b", rb.Subjects)
				}
			},
		},
		{
			name:    "subjects only removed: one write in step 1",
			live:    objs(rbU(t, ws, "x", "r", "a", "b")),
			desired: objs(rbU(t, ws, "x", "r", "a")),
			narrow:  []string{"Apply RoleBinding shop-web-dev/x"},
		},
		{
			name:    "subjects only added: one write in step 2",
			live:    objs(rbU(t, ws, "x", "r", "a")),
			desired: objs(rbU(t, ws, "x", "r", "a", "b")),
			widen:   []string{"Apply RoleBinding shop-web-dev/x"},
		},
		{
			name:    "roleRef changed: delete then recreate",
			live:    objs(rbU(t, "", "matr:global:viewer", "old", "g")),
			desired: objs(rbU(t, "", "matr:global:viewer", "new", "g")),
			narrow:  []string{"Delete ClusterRoleBinding matr:global:viewer"},
			widen:   []string{"Apply ClusterRoleBinding matr:global:viewer"},
		},
		{
			name:    "unchanged objects are not written",
			live:    objs(rbU(t, ws, "x", "r", "a"), crU(t, "matr:role:global:v", podsGet)),
			prev:    objs(rbU(t, ws, "x", "r", "a"), crU(t, "matr:role:global:v", podsGet)),
			desired: objs(rbU(t, ws, "x", "r", "a"), crU(t, "matr:role:global:v", podsGet)),
		},
		{
			name: "drifted binding is narrowed back in step 1",
			live: objs(rbU(t, ws, "x", "r", "a", "intruder")),
			prev: objs(rbU(t, ws, "x", "r", "a")), desired: objs(rbU(t, ws, "x", "r", "a")),
			narrow: []string{"Apply RoleBinding shop-web-dev/x"},
		},
		{
			name:    "role rules: intersection first",
			live:    objs(crU(t, "matr:role:project:dev", podsGet, secretsGet)),
			desired: objs(crU(t, "matr:role:project:dev", podsGet, servicesGet)),
			narrow:  []string{"Apply ClusterRole matr:role:project:dev"},
			widen:   []string{"Apply ClusterRole matr:role:project:dev"},
			check: func(t *testing.T, s Steps) {
				var cr rbacv1.ClusterRole
				if err := fromUnstructured(s.Narrow[0].Object, &cr); err != nil {
					t.Fatal(err)
				}
				if !RulesEqual(cr.Rules, []rbacv1.PolicyRule{podsGet}) {
					t.Fatalf("step 1 rules = %+v, want pods get only", cr.Rules)
				}
			},
		},
		{
			name:    "role rules only removed",
			live:    objs(crU(t, "matr:role:project:dev", podsGet, podsList)),
			desired: objs(crU(t, "matr:role:project:dev", podsGet)),
			narrow:  []string{"Apply ClusterRole matr:role:project:dev"},
		},
		{
			name:    "added and removed grants",
			live:    objs(crU(t, "old", podsGet), rbU(t, ws, "old", "old", "g")),
			desired: objs(crU(t, "new", podsGet), rbU(t, ws, "new", "new", "g")),
			narrow:  []string{"Delete RoleBinding shop-web-dev/old", "Delete ClusterRole old"},
			widen:   []string{"Apply ClusterRole new", "Apply RoleBinding shop-web-dev/new"},
		},
		{
			name:    "quota: per-key minimum first",
			live:    objs(rqU(t, ws, "q", rl("cpu", "4", "pods", "10"))),
			desired: objs(rqU(t, ws, "q", rl("cpu", "2", "memory", "8Gi"))),
			narrow:  []string{"Apply ResourceQuota shop-web-dev/q"},
			widen:   []string{"Apply ResourceQuota shop-web-dev/q"},
			check: func(t *testing.T, s Steps) {
				var q corev1.ResourceQuota
				if err := fromUnstructured(s.Narrow[0].Object, &q); err != nil {
					t.Fatal(err)
				}
				if !resourceListEqual(q.Spec.Hard, rl("cpu", "2", "pods", "10", "memory", "8Gi")) {
					t.Fatalf("step 1 hard = %v", q.Spec.Hard)
				}
			},
		},
		{
			name: "constraints: created early in existing namespaces, late in new ones, removed last",
			live: objs(nsU(t, "old-ns", nil, nil), rqU(t, "old-ns", "gone", rl("cpu", "1")), npU(t, "old-ns", "a", false)),
			prev: objs(nsU(t, "old-ns", nil, nil)),
			desired: objs(nsU(t, "old-ns", nil, nil), rqU(t, "old-ns", "fresh", rl("cpu", "1")), npU(t, "old-ns", "b", false),
				nsU(t, "new-ns", nil, nil), rqU(t, "new-ns", "q", rl("cpu", "1")), npU(t, "new-ns", "p", false), rbU(t, "new-ns", "rb", "r", "g")),
			narrow: []string{"Apply ResourceQuota old-ns/fresh", "Apply NetworkPolicy old-ns/b"},
			widen: []string{"Apply Namespace new-ns", "Apply ResourceQuota new-ns/q", "Apply NetworkPolicy new-ns/p", "Apply RoleBinding new-ns/rb",
				"Delete NetworkPolicy old-ns/a", "Delete ResourceQuota old-ns/gone"},
		},
		{
			name:    "network policy change is a widening",
			live:    objs(npU(t, ws, "p", false)),
			desired: objs(npU(t, ws, "p", true)),
			widen:   []string{"Apply NetworkPolicy shop-web-dev/p"},
		},
		{
			name: "removed namespace is disabled after its grants and quotas are gone",
			live: objs(nsU(t, "gone", nil, nil), rbU(t, "gone", "rb", "r", "g"), rqU(t, "gone", "q", rl("cpu", "1")),
				lrU(t, "gone", "l", corev1.LimitRangeItem{Type: corev1.LimitTypeContainer, Max: rl("cpu", "1")}), npU(t, "gone", "p", false)),
			narrow: []string{"Delete RoleBinding gone/rb", "Delete LimitRange gone/l", "Delete ResourceQuota gone/q", "Disable Namespace gone"},
			relse:  []string{"NetworkPolicy gone/p"},
			check: func(t *testing.T, s Steps) {
				d := s.Narrow[len(s.Narrow)-1].Object
				if d.GetLabels()[names.LabelNamespaceState] != names.NamespaceStateDisabled {
					t.Fatalf("disable config %v", d.Object)
				}
				if _, ok := d.GetLabels()[names.LabelNamespaceOwner]; ok {
					t.Fatal("disable config must drop the owner label")
				}
			},
		},
		{
			// 哪些 Pod 安全标签归本来源看现状的 managedFields，不看上次的内容（上次没做完时内容不是集群里的样子）。
			name: "disabled namespace keeps the PSA labels this source owns",
			live: objs(managed(managed(nsU(t, "gone", map[string]string{labelPSAEnforce: "restricted", "pod-security.kubernetes.io/warn": "restricted",
				"pod-security.kubernetes.io/audit": "restricted"}, nil),
				manager, metav1.ManagedFieldsOperationApply, names.LabelNamespaceOwner, labelPSAEnforce),
				"kubectl", metav1.ManagedFieldsOperationUpdate, "pod-security.kubernetes.io/warn")),
			prev:   objs(nsU(t, "gone", map[string]string{"pod-security.kubernetes.io/audit": "restricted"}, nil)),
			narrow: []string{"Disable Namespace gone"},
			check: func(t *testing.T, s Steps) {
				l := s.Narrow[0].Object.GetLabels()
				if l[labelPSAEnforce] != "restricted" {
					t.Fatalf("enforce label dropped: %v", l)
				}
				for _, k := range []string{"pod-security.kubernetes.io/warn", "pod-security.kubernetes.io/audit"} {
					if _, ok := l[k]; ok {
						t.Fatalf("label %s that this source does not own must not be claimed: %v", k, l)
					}
				}
			},
		},
		{
			name: "orphaned namespace: grants and quotas deleted, the rest released, the namespace itself untouched",
			live: objs(rbU(t, "held", "rb", "r", "g"), rqU(t, "held", "q", rl("cpu", "1")), npU(t, "held", "p", false),
				rbU(t, "other", "rb", "r", "g"), npU(t, "other", "p", false)),
			orphaned: []string{"held"},
			narrow:   []string{"Delete RoleBinding other/rb", "Delete RoleBinding held/rb", "Delete ResourceQuota held/q"},
			widen:    []string{"Delete NetworkPolicy other/p"},
			relse:    []string{"NetworkPolicy held/p"},
		},
		{
			// 内容里的空选择器就是“全部 Pod”：被人改成只选一部分是放宽，要写回。
			name: "network policy with an empty pod selector narrowed by someone is written back",
			live: objs(func() *unstructured.Unstructured {
				u := npU(t, ws, "p", false)
				_ = unstructured.SetNestedStringMap(u.Object, map[string]string{"app": "x"}, "spec", "podSelector", "matchLabels")
				return u
			}()),
			prev:    objs(npU(t, ws, "p", false)),
			desired: objs(npU(t, ws, "p", false)),
			widen:   []string{"Apply NetworkPolicy shop-web-dev/p"},
		},
		{
			name: "explicit namespace deletion",
			live: objs(nsU(t, "del", nil, nil), rbU(t, "del", "rb", "r", "g"), npU(t, "del", "p", false)),
			desired: objs(nsU(t, "del", nil, map[string]string{names.AnnotationNamespaceDeletion: names.NamespaceDeletionRequested}),
				rbU(t, "del", "rb", "r", "g"), npU(t, "del", "p", false)),
			narrow: []string{"Delete RoleBinding del/rb", "Apply Namespace del", "DeleteNamespace Namespace del"},
			relse:  []string{"NetworkPolicy del/p"},
		},
		{
			name: "deletion requested for a namespace that does not exist: nothing is created",
			desired: objs(nsU(t, "del", nil, map[string]string{names.AnnotationNamespaceDeletion: names.NamespaceDeletionRequested}),
				rbU(t, "del", "rb", "r", "g"), rqU(t, "del", "q", rl("cpu", "1"))),
		},
		{
			name:    "stricter pod security goes first",
			live:    objs(nsU(t, "n", map[string]string{labelPSAEnforce: "baseline"}, nil)),
			desired: objs(nsU(t, "n", map[string]string{labelPSAEnforce: "restricted"}, nil)),
			narrow:  []string{"Apply Namespace n"},
		},
		{
			name:    "looser pod security goes last",
			live:    objs(nsU(t, "n", map[string]string{labelPSAEnforce: "restricted"}, nil)),
			desired: objs(nsU(t, "n", map[string]string{labelPSAEnforce: "baseline"}, nil)),
			widen:   []string{"Apply Namespace n"},
		},
		{
			name:    "limit range without an intersection is only written in step 2",
			live:    objs(lrU(t, ws, "l", corev1.LimitRangeItem{Type: corev1.LimitTypeContainer, Max: rl("cpu", "1")})),
			desired: objs(lrU(t, ws, "l", corev1.LimitRangeItem{Type: corev1.LimitTypeContainer, Min: rl("cpu", "2")})),
			widen:   []string{"Apply LimitRange shop-web-dev/l"},
		},
		{
			name: "admission policies are constraints",
			live: objs(genericU("admissionregistration.k8s.io/v1", "ValidatingAdmissionPolicy", "", "changed", map[string]any{"spec": map[string]any{"failurePolicy": "Fail"}}),
				genericU("admissionregistration.k8s.io/v1", "ValidatingAdmissionPolicy", "", "gone", nil)),
			desired: objs(genericU("admissionregistration.k8s.io/v1", "ValidatingAdmissionPolicy", "", "changed", map[string]any{"spec": map[string]any{"failurePolicy": "Ignore"}}),
				genericU("admissionregistration.k8s.io/v1", "ValidatingAdmissionPolicy", "", "new", nil),
				genericU("admissionregistration.k8s.io/v1", "ValidatingAdmissionPolicyBinding", "", "new", nil),
				genericU("v1", "ConfigMap", "matr-system", "params", nil)),
			narrow: []string{"Apply ConfigMap matr-system/params", "Apply ValidatingAdmissionPolicy new", "Apply ValidatingAdmissionPolicyBinding new"},
			widen:  []string{"Apply ValidatingAdmissionPolicy changed", "Delete ValidatingAdmissionPolicy gone"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			orphaned := map[string]bool{}
			for _, ns := range c.orphaned {
				orphaned[ns] = true
			}
			s, err := Plan(PlanInput{Live: c.live, Previous: c.prev, Desired: c.desired, FieldManager: manager, Orphaned: orphaned})
			if err != nil {
				t.Fatal(err)
			}
			for _, x := range []struct {
				what      string
				got, want []string
			}{{"narrow", lines(s.Narrow), c.narrow}, {"widen", lines(s.Widen), c.widen}, {"release", refLines(s.Release), c.relse}} {
				if x.want == nil {
					x.want = []string{}
				}
				if !slices.Equal(x.got, x.want) {
					t.Errorf("%s:\n got  %q\n want %q", x.what, x.got, x.want)
				}
			}
			if c.check != nil && !t.Failed() {
				c.check(t, s)
			}
		})
	}
}

func TestPlanRejectsDuplicates(t *testing.T) {
	d := rbU(t, "a", "x", "r", "g")
	if _, err := Plan(PlanInput{Desired: objs(d, d.DeepCopy())}); err == nil {
		t.Fatal("duplicate objects must be rejected")
	}
}

// rbacModel 在内存里模拟 RBAC 授权：组 g 在命名空间 ns 里能不能对 resource 做 verb。
type rbacModel map[objKey]*unstructured.Unstructured

func (m rbacModel) apply(t *testing.T, ops []Op) {
	t.Helper()
	for _, op := range ops {
		switch op.Action {
		case ActionApply:
			m[op.Ref.key()] = op.Object
		case ActionDelete:
			delete(m, op.Ref.key())
		default:
			t.Fatalf("unexpected action %s", op.Action)
		}
	}
}

func (m rbacModel) allows(t *testing.T, group, ns, verb, resource string) bool {
	t.Helper()
	for k, u := range m {
		if k.kind != "RoleBinding" && k.kind != "ClusterRoleBinding" {
			continue
		}
		if k.kind == "RoleBinding" && k.namespace != ns {
			continue
		}
		var b struct {
			RoleRef  rbacv1.RoleRef   `json:"roleRef"`
			Subjects []rbacv1.Subject `json:"subjects"`
		}
		if err := fromUnstructured(u, &b); err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(b.Subjects, func(s rbacv1.Subject) bool { return s.Kind == rbacv1.GroupKind && s.Name == group }) {
			continue
		}
		role := m[objKey{group: groupRBAC, kind: "ClusterRole", name: b.RoleRef.Name}]
		if role == nil {
			continue
		}
		var cr struct {
			Rules []rbacv1.PolicyRule `json:"rules"`
		}
		if err := fromUnstructured(role, &cr); err != nil {
			t.Fatal(err)
		}
		if ok, _ := rbacvalidation.Covers(cr.Rules, []rbacv1.PolicyRule{rule(ss(""), ss(resource), ss(verb))}); ok {
			return true
		}
	}
	return false
}

// TestPlanNeverWider：随机的新旧两版 RBAC 内容上，第一步做完之后任何组的任何权限都同时被新旧两版允许，第二步
// 做完之后与新版完全相同。这是“先收窄后新增”的核心性质（RFC 0002 §6.8），envtest 另在真实 apiserver 上验证。
func TestPlanNeverWider(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 11))
	roles := []string{"r1", "r2", "r3"}
	grps := []string{"g1", "g2", "g3"}
	nss := []string{"n1", "n2"}
	verbs := []string{"get", "list", "delete"}
	resources := []string{"pods", "secrets", "services"}
	gen := func() []*unstructured.Unstructured {
		var out []*unstructured.Unstructured
		for _, r := range roles {
			if rng.IntN(4) == 0 {
				continue
			}
			var rules []rbacv1.PolicyRule
			for _, res := range resources {
				var vs []string
				for _, v := range verbs {
					if rng.IntN(2) == 0 {
						vs = append(vs, v)
					}
				}
				if len(vs) > 0 {
					rules = append(rules, rule(ss(""), ss(res), vs))
				}
			}
			out = append(out, crU(t, r, rules...))
		}
		pickGroups := func() []string {
			var gs []string
			for _, g := range grps {
				if rng.IntN(2) == 0 {
					gs = append(gs, g)
				}
			}
			return gs
		}
		for _, r := range roles {
			if rng.IntN(3) == 0 {
				out = append(out, rbU(t, "", "crb-"+r, roles[rng.IntN(len(roles))], pickGroups()...))
			}
			for _, ns := range nss {
				if rng.IntN(2) == 0 {
					out = append(out, rbU(t, ns, "rb-"+r, roles[rng.IntN(len(roles))], pickGroups()...))
				}
			}
		}
		return out
	}
	model := func(us []*unstructured.Unstructured) rbacModel {
		m := rbacModel{}
		for _, u := range us {
			m[keyOf(u)] = u
		}
		return m
	}
	for i := range 500 {
		old, next := gen(), gen()
		s, err := Plan(PlanInput{Live: old, Previous: old, Desired: next})
		if err != nil {
			t.Fatal(err)
		}
		state, oldM, newM := model(old), model(old), model(next)
		state.apply(t, s.Narrow)
		for _, g := range grps {
			for _, ns := range nss {
				for _, v := range verbs {
					for _, res := range resources {
						if state.allows(t, g, ns, v, res) && (!oldM.allows(t, g, ns, v, res) || !newM.allows(t, g, ns, v, res)) {
							t.Fatalf("case %d: after step 1 %s may %s %s in %s, which old=%v new=%v\nnarrow: %v",
								i, g, v, res, ns, oldM.allows(t, g, ns, v, res), newM.allows(t, g, ns, v, res), lines(s.Narrow))
						}
					}
				}
			}
		}
		state.apply(t, s.Widen)
		if len(state) != len(newM) {
			t.Fatalf("case %d: after step 2 %d objects, want %d", i, len(state), len(newM))
		}
		for k, u := range newM {
			if got := state[k]; got == nil || !sameContent(got, u) {
				t.Fatalf("case %d: %v after step 2 = %v, want %v", i, k, got, u)
			}
		}
	}
}

func TestSubsetOf(t *testing.T) {
	cases := []struct {
		want, have any
		ok         bool
	}{
		{map[string]any{"a": int64(1)}, map[string]any{"a": float64(1), "b": "x"}, true},
		{map[string]any{"a": []any{map[string]any{"x": "1"}}}, map[string]any{"a": []any{map[string]any{"x": "1", "d": "default"}}}, true},
		{map[string]any{"a": []any{"x"}}, map[string]any{"a": []any{"x", "y"}}, false},
		{map[string]any{"a": map[string]any{}}, map[string]any{}, true},
		{map[string]any{"a": nil}, map[string]any{}, true},
		{map[string]any{"a": "x"}, map[string]any{"a": "y"}, false},
		{map[string]any{"a": "x"}, map[string]any{}, false},
		// 空对象、空列表要求对方也为空：podSelector: {} 选中全部 Pod，带 matchLabels 的只选一部分。
		{map[string]any{"podSelector": map[string]any{}}, map[string]any{"podSelector": map[string]any{"matchLabels": map[string]any{"app": "x"}}}, false},
		{map[string]any{"podSelector": map[string]any{}}, map[string]any{"podSelector": map[string]any{}}, true},
		{map[string]any{"podSelector": map[string]any{}}, map[string]any{"podSelector": nil}, true},
		{map[string]any{"ingress": []any{map[string]any{}}}, map[string]any{"ingress": []any{map[string]any{"from": []any{"x"}}}}, false},
		{map[string]any{"a": []any{}}, map[string]any{"a": []any{"x"}}, false},
		{map[string]any{"a": nil}, map[string]any{"a": "x"}, false},
	}
	for i, c := range cases {
		if got := subsetOf(c.want, c.have); got != c.ok {
			t.Errorf("case %d: subsetOf(%v, %v) = %v", i, c.want, c.have, got)
		}
	}
}

func TestDeliveryLabelsOnPlanObjects(t *testing.T) {
	// 计划里第一步的交集对象从目标对象派生，标签（含归属标签）与目标相同。
	s, err := Plan(PlanInput{
		Live:    objs(rbU(t, "n", "x", "r", "a", "b")),
		Desired: objs(rbU(t, "n", "x", "r", "b", "c")),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Narrow[0].Object.GetLabels()[deliveryv1alpha1.LabelOwner]; got != testOwner {
		t.Fatalf("owner label = %q", got)
	}
	if !strings.HasPrefix(fmt.Sprint(s.Narrow[0].Object.Object["subjects"]), "[map[") {
		t.Fatalf("subjects not written as unstructured: %#v", s.Narrow[0].Object.Object["subjects"])
	}
}
