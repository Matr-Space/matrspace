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
	"cmp"
	"errors"
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

// ObjectRef 标识本集群上的一个对象。Version 只记录写入时用的 API 版本，不参与比较：同一个对象换版本读写
// 还是同一个。UID 只在本地清单里有，记的是应用之后集群返回的 UID。
type ObjectRef struct {
	Group     string    `json:"group,omitempty"`
	Version   string    `json:"version"`
	Kind      string    `json:"kind"`
	Namespace string    `json:"namespace,omitempty"`
	Name      string    `json:"name"`
	UID       types.UID `json:"uid,omitempty"`
}

// objKey 是比较用的键：组、种类、命名空间、名字。
type objKey struct{ group, kind, namespace, name string }

func (r ObjectRef) key() objKey { return objKey{r.Group, r.Kind, r.Namespace, r.Name} }

// isNamespace 报告键是不是一个 Namespace。
func (k objKey) isNamespace() bool { return k.group == "" && k.kind == kindNamespace }

// scope 返回对象所属的命名空间：Namespace 本身是它的名字，带命名空间的对象是所在命名空间，集群级对象是空串。
func (k objKey) scope() string {
	if k.isNamespace() {
		return k.name
	}
	return k.namespace
}

// GVK 返回写入时用的组、版本、种类。
func (r ObjectRef) GVK() schema.GroupVersionKind {
	return schema.GroupVersionKind{Group: r.Group, Version: r.Version, Kind: r.Kind}
}

// String 返回 BundleDeployment status.failures[].object 的写法：<组>/<种类> [<命名空间>/]<名字>，核心组写 core。
func (r ObjectRef) String() string {
	g := r.Group
	if g == "" {
		g = "core"
	}
	if r.Namespace == "" {
		return g + "/" + r.Kind + " " + r.Name
	}
	return g + "/" + r.Kind + " " + r.Namespace + "/" + r.Name
}

// RefOf 返回 u 的 ObjectRef（含 UID）。
func RefOf(u *unstructured.Unstructured) ObjectRef {
	gvk := u.GroupVersionKind()
	return ObjectRef{Group: gvk.Group, Version: gvk.Version, Kind: gvk.Kind, Namespace: u.GetNamespace(), Name: u.GetName(), UID: u.GetUID()}
}

func keyOf(u *unstructured.Unstructured) objKey { return RefOf(u).key() }

// compareRefs 按（种类的应用顺序, 命名空间, 名字）排序，结果与输入顺序无关。
func compareRefs(a, b ObjectRef) int {
	return cmp.Or(
		cmp.Compare(categoryOf(a.Group, a.Kind), categoryOf(b.Group, b.Kind)),
		cmp.Compare(a.Group, b.Group),
		cmp.Compare(a.Kind, b.Kind),
		cmp.Compare(a.Namespace, b.Namespace),
		cmp.Compare(a.Name, b.Name),
	)
}

// category 是种类的应用顺序（RFC 0002 §6.5、§6.8）：CRD 最先；之后 ClusterRole → Namespace → 命名空间里的
// 约束 → 其余对象 → 准入策略 → RoleBinding → ClusterRoleBinding。每一步里新增与修改按这个顺序，删除按
// 相反的顺序；命名空间的停用与删除排在第一步最后（见 Plan）。
type category int

const (
	catCRD category = iota
	catClusterRole
	catNamespace
	catRole
	catResourceQuota
	catLimitRange
	catNetworkPolicy
	catOther
	catVAP
	catVAPBinding
	catRoleBinding
	catClusterRoleBinding
)

const (
	groupRBAC       = "rbac.authorization.k8s.io"
	groupNetworking = "networking.k8s.io"
	groupAdmission  = "admissionregistration.k8s.io"
	groupAPIExt     = "apiextensions.k8s.io"

	kindNamespace          = "Namespace"
	kindClusterRole        = "ClusterRole"
	kindRole               = "Role"
	kindRoleBinding        = "RoleBinding"
	kindClusterRoleBinding = "ClusterRoleBinding"
	kindResourceQuota      = "ResourceQuota"
	kindLimitRange         = "LimitRange"
	kindNetworkPolicy      = "NetworkPolicy"
	kindConfigMap          = "ConfigMap"
	kindVAP                = "ValidatingAdmissionPolicy"
	kindVAPBinding         = "ValidatingAdmissionPolicyBinding"
	kindCRD                = "CustomResourceDefinition"
)

var categories = map[schema.GroupKind]category{
	{Group: groupAPIExt, Kind: kindCRD}:               catCRD,
	{Group: groupRBAC, Kind: kindClusterRole}:         catClusterRole,
	{Kind: kindNamespace}:                             catNamespace,
	{Group: groupRBAC, Kind: kindRole}:                catRole,
	{Kind: kindResourceQuota}:                         catResourceQuota,
	{Kind: kindLimitRange}:                            catLimitRange,
	{Group: groupNetworking, Kind: kindNetworkPolicy}: catNetworkPolicy,
	{Group: groupAdmission, Kind: kindVAP}:            catVAP,
	{Group: groupAdmission, Kind: kindVAPBinding}:     catVAPBinding,
	{Group: groupRBAC, Kind: kindRoleBinding}:         catRoleBinding,
	{Group: groupRBAC, Kind: kindClusterRoleBinding}:  catClusterRoleBinding,
}

func categoryOf(group, kind string) category {
	if c, ok := categories[schema.GroupKind{Group: group, Kind: kind}]; ok {
		return c
	}
	return catOther
}

// isGrant 报告 c 是不是授予权限的种类：收窄是删除或求交集。
func (c category) isGrant() bool {
	return c == catClusterRole || c == catRole || c == catRoleBinding || c == catClusterRoleBinding
}

// kindSpec 是内容里允许的一个种类。
type kindSpec struct {
	gvk        schema.GroupVersionKind
	namespaced bool
}

// 内容里允许的种类（多集群规格 MC-11 的白名单）。系统类另允许 RoleBinding（Hub 类型集群的 system.impersonation
// 在每个环境命名空间里有 matr:impersonator:console:environment，决定 K-24）与 ConfigMap（system.guards 的保留
// 命名空间参数，决定 K-27）。租户类按 BundleDeployment 名再收窄（RFC 0002 §6.5 的切分表）：tenant.roles 只有
// 编译出的角色，tenant.cluster 只有集群级绑定，企业空间分片只有环境命名空间与其中的绑定、配额、LimitRange、
// NetworkPolicy。这样一个租户 BundleDeployment 不能带着别处的种类绕过命名空间规则表（tenantsync）。
var (
	specNamespace          = kindSpec{gvk: schema.GroupVersionKind{Version: "v1", Kind: kindNamespace}}
	specClusterRole        = kindSpec{gvk: schema.GroupVersionKind{Group: groupRBAC, Version: "v1", Kind: kindClusterRole}}
	specClusterRoleBinding = kindSpec{gvk: schema.GroupVersionKind{Group: groupRBAC, Version: "v1", Kind: kindClusterRoleBinding}}
	specRoleBinding        = kindSpec{gvk: schema.GroupVersionKind{Group: groupRBAC, Version: "v1", Kind: kindRoleBinding}, namespaced: true}
	specResourceQuota      = kindSpec{gvk: schema.GroupVersionKind{Version: "v1", Kind: kindResourceQuota}, namespaced: true}
	specLimitRange         = kindSpec{gvk: schema.GroupVersionKind{Version: "v1", Kind: kindLimitRange}, namespaced: true}
	specNetworkPolicy      = kindSpec{gvk: schema.GroupVersionKind{Group: groupNetworking, Version: "v1", Kind: kindNetworkPolicy}, namespaced: true}
	specConfigMap          = kindSpec{gvk: schema.GroupVersionKind{Version: "v1", Kind: kindConfigMap}, namespaced: true}
	specVAP                = kindSpec{gvk: schema.GroupVersionKind{Group: groupAdmission, Version: "v1", Kind: kindVAP}}
	specVAPBinding         = kindSpec{gvk: schema.GroupVersionKind{Group: groupAdmission, Version: "v1", Kind: kindVAPBinding}}
	specCRD                = kindSpec{gvk: schema.GroupVersionKind{Group: groupAPIExt, Version: "v1", Kind: kindCRD}}

	systemKinds = []kindSpec{specClusterRole, specClusterRoleBinding, specRoleBinding, specVAP, specVAPBinding, specCRD, specConfigMap}
	shardKinds  = []kindSpec{specNamespace, specRoleBinding, specResourceQuota, specLimitRange, specNetworkPolicy}
)

// kindsFor 返回 BundleDeployment bdName（类别 class）的内容里允许的种类；名字不是该类别认得的写法时返回错误。
func kindsFor(class deliveryv1alpha1.BundleClass, bdName string) ([]kindSpec, error) {
	if class == deliveryv1alpha1.BundleClassSystem {
		return systemKinds, nil
	}
	switch {
	case bdName == deliveryv1alpha1.TenantRoles:
		return []kindSpec{specClusterRole}, nil
	case bdName == deliveryv1alpha1.TenantCluster:
		return []kindSpec{specClusterRoleBinding}, nil
	case workspaceShard(bdName):
		return shardKinds, nil
	}
	return nil, invalidf("tenant bundle deployment %q is none of %s, %s, %s<workspace>.<bucket>", bdName,
		deliveryv1alpha1.TenantRoles, deliveryv1alpha1.TenantCluster, deliveryv1alpha1.TenantWorkspacePrefix)
}

// lookupKind 返回 kinds 里 gvk 对应的种类；不允许时返回 false。
func lookupKind(kinds []kindSpec, gvk schema.GroupVersionKind) (kindSpec, bool) {
	for _, s := range kinds {
		if s.gvk == gvk {
			return s, true
		}
	}
	return kindSpec{}, false
}

// tenantRolePrefix 是租户类内容里 ClusterRole 名的前缀（多集群规格 MC-11 的白名单：租户角色只能是编译出的
// matr:role:<级别>:<角色>）。
var tenantRolePrefix = names.Prefix + "role:"

// ErrInvalidContent 表示内容不符合本类别的契约：种类不在白名单里、范围与种类不符、归属标签不一致等。
// 这类错误重试没有用，调用方应置 BundleDeployment 失败并上报。
var ErrInvalidContent = errors.New("invalid bundle content")

func invalidf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidContent, fmt.Sprintf(format, args...))
}

// Source 是一个应用来源：归属标签的值、字段管理者与类别。
type Source struct {
	// Owner 是 delivery.matrspace.com/owner 的值。
	Owner string
	// Class 决定用哪个身份写、是否强制接管冲突字段。
	Class deliveryv1alpha1.BundleClass
}

// FieldManager 返回该来源的字段管理者 matr-agent/<来源>（K-22）。
func (s Source) FieldManager() string { return names.AgentFieldManager(s.Owner) }

// workspaceSource 报告 BundleDeployment 名是不是企业空间分片 tenant.ws.<企业空间名>.<桶号>。
func workspaceShard(bdName string) bool {
	return strings.HasPrefix(bdName, deliveryv1alpha1.TenantWorkspacePrefix)
}

// workspaceName 返回分片名 tenant.ws.<企业空间名>.<桶号> 里的企业空间名；不是分片名时返回空串。
func workspaceName(bdName string) string {
	rest, ok := strings.CutPrefix(bdName, deliveryv1alpha1.TenantWorkspacePrefix)
	if !ok {
		return ""
	}
	i := strings.LastIndexByte(rest, '.')
	if i <= 0 {
		return ""
	}
	return rest[:i]
}

// ValidateContent 核对 BundleDeployment bdName（类别 class）的内容，返回整理后的对象与来源的归属标签值。
//
// 规则（多集群规格 MC-11 的白名单与 RFC 0002 §6.5）：
//   - 类别只能是 System 或 Tenant，名字前缀与类别一致；租户类的名字只能是 tenant.roles、tenant.cluster 或
//     tenant.ws.<企业空间>.<桶号>；
//   - 每个对象的 apiVersion、kind 在该 BundleDeployment 的白名单里（kindsFor），带命名空间与否与种类一致，有名字、
//     没有 generateName，同一对象不出现两次；
//   - 租户类的 ClusterRole 名以 matr:role: 开头，租户类的绑定只引用这样的 ClusterRole（编译出的角色，RFC 0001 §10.3）；
//   - 企业空间分片里每个带命名空间的对象，所在命名空间都要作为 Namespace 列在同一分片里：命名空间规则表只看
//     内容里列出的 Namespace，不列 Namespace、只往别人的命名空间里放绑定的内容会绕过它。渲染器把一个环境
//     命名空间与其中的对象放进同一个桶（RFC 0002 §6.5 的“桶”）；
//   - 归属标签：企业空间分片的每个对象都要带 tenant.ws.<企业空间 UID>，且全部相同（BundleDeployment 名里只有
//     企业空间名，UID 只能从内容里来）；其余来源的对象可以不带，带了就必须等于 BundleDeployment 名；
//   - 租户类的 Namespace 必须带 matrspace.com/owner（NamespaceClaim 的 UID），否则按不了 §6.5 的命名空间规则。
//
// 整理：去掉 status 与服务端写的元数据（resourceVersion、uid、managedFields、ownerReferences、finalizers 等），
// 盖上归属标签；Namespace 只留 metadata 的名字与平台前缀（matrspace.com/、*.matrspace.com/、
// pod-security.kubernetes.io/）的标签与注解——RFC 0002 §6.5“只管平台的键”，不让内容带进别的键。
//
// 企业空间分片没有对象时返回的归属标签值为空串，调用方按本地清单里的记录取来源。
func ValidateContent(class deliveryv1alpha1.BundleClass, bdName string, objs []*unstructured.Unstructured) ([]*unstructured.Unstructured, string, error) {
	switch class {
	case deliveryv1alpha1.BundleClassSystem, deliveryv1alpha1.BundleClassTenant:
	default:
		return nil, "", invalidf("class %q is not applied by this applier", class)
	}
	if !strings.HasPrefix(bdName, strings.ToLower(string(class))+".") {
		return nil, "", invalidf("bundle deployment %q does not match class %s", bdName, class)
	}
	wsShard := workspaceShard(bdName)
	if wsShard && (class != deliveryv1alpha1.BundleClassTenant || workspaceName(bdName) == "") {
		return nil, "", invalidf("malformed workspace shard name %q", bdName)
	}
	kinds, err := kindsFor(class, bdName)
	if err != nil {
		return nil, "", err
	}
	owner := ""
	if !wsShard {
		owner = bdName
	}
	seen := make(map[objKey]bool, len(objs))
	out := make([]*unstructured.Unstructured, 0, len(objs))
	for i, in := range objs {
		if in == nil {
			return nil, "", invalidf("object %d is null", i)
		}
		gvk := in.GroupVersionKind()
		spec, ok := lookupKind(kinds, gvk)
		if !ok {
			return nil, "", invalidf("object %d: %s is not allowed in %s content", i, gvk, bdName)
		}
		name := in.GetName()
		if name == "" || in.GetGenerateName() != "" {
			return nil, "", invalidf("object %d (%s): a name is required and generateName is not allowed", i, gvk.Kind)
		}
		if spec.namespaced != (in.GetNamespace() != "") {
			return nil, "", invalidf("%s %q: namespace %q does not match the kind's scope", gvk.Kind, name, in.GetNamespace())
		}
		if spec.namespaced {
			if errs := validation.IsDNS1123Label(in.GetNamespace()); len(errs) > 0 {
				return nil, "", invalidf("%s %q: namespace %q: %s", gvk.Kind, name, in.GetNamespace(), strings.Join(errs, "; "))
			}
		}
		if class == deliveryv1alpha1.BundleClassTenant && spec == specClusterRole && !strings.HasPrefix(name, tenantRolePrefix) {
			return nil, "", invalidf("tenant ClusterRole %q must be named %s<level>:<role>", name, tenantRolePrefix)
		}
		if class == deliveryv1alpha1.BundleClassTenant && (spec == specRoleBinding || spec == specClusterRoleBinding) && !tenantRoleRef(in) {
			return nil, "", invalidf("%s: a tenant binding must refer to a ClusterRole named %s<level>:<role>", RefOf(in), tenantRolePrefix)
		}
		k := keyOf(in)
		if seen[k] {
			return nil, "", invalidf("%s appears twice", RefOf(in))
		}
		seen[k] = true

		label := in.GetLabels()[deliveryv1alpha1.LabelOwner]
		switch {
		case wsShard:
			if !strings.HasPrefix(label, deliveryv1alpha1.TenantWorkspacePrefix) || len(label) == len(deliveryv1alpha1.TenantWorkspacePrefix) {
				return nil, "", invalidf("%s: workspace shard objects must carry %s=%s<workspace UID>", RefOf(in), deliveryv1alpha1.LabelOwner, deliveryv1alpha1.TenantWorkspacePrefix)
			}
			if errs := validation.IsValidLabelValue(label); len(errs) > 0 {
				return nil, "", invalidf("%s: owner label %q: %s", RefOf(in), label, strings.Join(errs, "; "))
			}
			if owner == "" {
				owner = label
			} else if label != owner {
				return nil, "", invalidf("%s: owner label %q differs from %q carried by the other objects of the shard", RefOf(in), label, owner)
			}
		case label != "" && label != bdName:
			return nil, "", invalidf("%s: owner label %q differs from the bundle deployment %q", RefOf(in), label, bdName)
		}
		if spec == specNamespace && in.GetLabels()[names.LabelNamespaceOwner] == "" {
			return nil, "", invalidf("Namespace %q carries no %s label", name, names.LabelNamespaceOwner)
		}
		out = append(out, sanitize(in, spec == specNamespace))
	}
	if wsShard {
		declared := map[string]bool{}
		for _, u := range out {
			if keyOf(u).isNamespace() {
				declared[u.GetName()] = true
			}
		}
		for _, u := range out {
			if ns := u.GetNamespace(); ns != "" && !declared[ns] {
				return nil, "", invalidf("%s: namespace %q is not declared as a Namespace in this shard", RefOf(u), ns)
			}
		}
	}
	for _, u := range out {
		setOwnerLabel(u, owner)
	}
	return out, owner, nil
}

// tenantRoleRef 报告绑定 u 的 roleRef 是 ClusterRole matr:role:*。
func tenantRoleRef(u *unstructured.Unstructured) bool {
	group, _, _ := unstructured.NestedString(u.Object, "roleRef", "apiGroup")
	kind, _, _ := unstructured.NestedString(u.Object, "roleRef", "kind")
	name, _, _ := unstructured.NestedString(u.Object, "roleRef", "name")
	return group == groupRBAC && kind == kindClusterRole && strings.HasPrefix(name, tenantRolePrefix)
}

// sanitize 返回 in 的副本：去掉 status 与服务端写的元数据；namespace 为真时按 Namespace 的规则只留平台的键。
func sanitize(in *unstructured.Unstructured, namespace bool) *unstructured.Unstructured {
	u := in.DeepCopy()
	delete(u.Object, "status")
	meta, _ := u.Object["metadata"].(map[string]any)
	for _, f := range []string{"resourceVersion", "uid", "creationTimestamp", "generation", "managedFields",
		"selfLink", "deletionTimestamp", "deletionGracePeriodSeconds", "ownerReferences", "finalizers"} {
		delete(meta, f)
	}
	if namespace {
		delete(u.Object, "spec")
		for _, f := range []string{"labels", "annotations"} {
			m, _ := meta[f].(map[string]any)
			for k := range m {
				if !platformKey(k) {
					delete(m, k)
				}
			}
		}
	}
	return u
}

// platformKey 报告标签或注解的键是不是平台管的键（RFC 0002 §6.5“只管 matrspace.com/ 与
// pod-security.kubernetes.io/ 前缀”）：matrspace.com 及其子域下的键，加上 Pod 安全标签。
func platformKey(k string) bool {
	prefix, _, ok := strings.Cut(k, "/")
	if !ok {
		return false
	}
	return prefix == "matrspace.com" || strings.HasSuffix(prefix, ".matrspace.com") || prefix == "pod-security.kubernetes.io"
}

func setOwnerLabel(u *unstructured.Unstructured, owner string) {
	if owner == "" {
		return
	}
	l := u.GetLabels()
	if l == nil {
		l = map[string]string{}
	}
	l[deliveryv1alpha1.LabelOwner] = owner
	u.SetLabels(l)
}
