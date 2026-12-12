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

package compile

import (
	"fmt"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"

	"matrspace.com/matrspace/internal/rbac/names"
)

var (
	clusterRoleType        = metav1.TypeMeta{APIVersion: rbacv1.SchemeGroupVersion.String(), Kind: "ClusterRole"}
	clusterRoleBindingType = metav1.TypeMeta{APIVersion: rbacv1.SchemeGroupVersion.String(), Kind: "ClusterRoleBinding"}
	roleType               = metav1.TypeMeta{APIVersion: rbacv1.SchemeGroupVersion.String(), Kind: "Role"}
	roleBindingType        = metav1.TypeMeta{APIVersion: rbacv1.SchemeGroupVersion.String(), Kind: "RoleBinding"}
	namespaceType          = metav1.TypeMeta{APIVersion: corev1.SchemeGroupVersion.String(), Kind: "Namespace"}
)

// hubLabels 是 hub 编译产物的标签：hub 编译控制器按它列出并回收不再需要的对象（tenancy 规格 §7.2），
// 准入策略按它只让 matr-rbac-compiler 写这些对象（决定 K-35、K-47 的 C3）。
func hubLabels() map[string]string { return map[string]string{names.LabelCompiled: names.CompiledHub} }

func newClusterRole(name string, rules []rbacv1.PolicyRule, labels map[string]string) *rbacv1.ClusterRole {
	return &rbacv1.ClusterRole{
		TypeMeta:   clusterRoleType,
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels},
		Rules:      cloneRules(rules),
	}
}

func newRole(namespace, name string, rules []rbacv1.PolicyRule, labels map[string]string) *rbacv1.Role {
	return &rbacv1.Role{
		TypeMeta:   roleType,
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, Labels: labels},
		Rules:      cloneRules(rules),
	}
}

func newClusterRoleBinding(name, clusterRole string, subjects []rbacv1.Subject, labels map[string]string) *rbacv1.ClusterRoleBinding {
	return &rbacv1.ClusterRoleBinding{
		TypeMeta:   clusterRoleBindingType,
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: clusterRole},
		Subjects:   sortedSubjects(subjects),
	}
}

// newRoleBinding 建 RoleBinding；refKind 是 ClusterRole 或 Role。
func newRoleBinding(namespace, name, refKind, ref string, subjects []rbacv1.Subject, labels map[string]string) *rbacv1.RoleBinding {
	return &rbacv1.RoleBinding{
		TypeMeta:   roleBindingType,
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, Labels: labels},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: refKind, Name: ref},
		Subjects:   sortedSubjects(subjects),
	}
}

// groupSubjects 把组名换成绑定的主体（编译产物只绑定平台组，RFC 0001 §10.3、总体设计 4.3 约束 1）。
func groupSubjects(groups ...string) []rbacv1.Subject {
	out := make([]rbacv1.Subject, len(groups))
	for i, g := range groups {
		out[i] = rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.GroupKind, Name: g}
	}
	return out
}

func sortedSubjects(subjects []rbacv1.Subject) []rbacv1.Subject {
	out := slices.Clone(subjects)
	slices.SortFunc(out, compareSubjects)
	return slices.Compact(out)
}

func cloneRules(rules []rbacv1.PolicyRule) []rbacv1.PolicyRule {
	if rules == nil {
		return nil
	}
	out := make([]rbacv1.PolicyRule, len(rules))
	for i := range rules {
		rules[i].DeepCopyInto(&out[i])
	}
	return out
}

// 输出排序：先命名空间后名字。
func byNamespacedName[T metav1.Object](a, b T) int {
	if c := strings.Compare(a.GetNamespace(), b.GetNamespace()); c != 0 {
		return c
	}
	return strings.Compare(a.GetName(), b.GetName())
}

// Unstructured 把编译产物转成 unstructured 对象（生成内容与 server-side apply 用），去掉零值的
// metadata.creationTimestamp：typed 对象转换时会带上 creationTimestamp: null，进生成内容就成了无意义的字段。
func Unstructured(objs ...runtime.Object) ([]*unstructured.Unstructured, error) {
	out := make([]*unstructured.Unstructured, 0, len(objs))
	for _, o := range objs {
		m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(o)
		if err != nil {
			return nil, fmt.Errorf("convert %T: %w", o, err)
		}
		u := &unstructured.Unstructured{Object: m}
		if u.GetAPIVersion() == "" || u.GetKind() == "" {
			return nil, fmt.Errorf("convert %T %q: apiVersion and kind must be set", o, u.GetName())
		}
		if md, ok := m["metadata"].(map[string]any); ok {
			if ts, ok := md["creationTimestamp"]; ok && ts == nil {
				delete(md, "creationTimestamp")
			}
		}
		// Namespace 的 spec、status 为零值时转换会留下空对象，去掉，生成内容里只有编译器写的字段。
		for _, f := range []string{"spec", "status"} {
			if v, ok := m[f].(map[string]any); ok && len(v) == 0 {
				delete(m, f)
			}
		}
		out = append(out, u)
	}
	return out, nil
}
