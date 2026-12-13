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

package system

import (
	"fmt"
	"slices"
	"strings"

	admissionv1 "k8s.io/api/admissionregistration/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/delivery/render/tenant"
	"matrspace.com/matrspace/internal/rbac/ceiling"
	"matrspace.com/matrspace/internal/rbac/names"
)

// 护栏的名字（tenancy 规格 §13，决定 K-27 取它的名字与定义）。
const (
	// GuardTenantNamespaces 是护栏 1（tenancy 13.6；RFC 0002 §7.2）：租户应用身份写什么、写在哪里。
	GuardTenantNamespaces = "matr-guard-tenant-namespaces"
	// GuardTenantBindings 是护栏 2（tenancy 13.7；RFC 0002 §7.2、附录 B.7）：租户应用身份写出的 RoleBinding 与
	// ClusterRoleBinding 的形状。完整档也下发，见 renderGuards。
	GuardTenantBindings = "matr-guard-tenant-bindings"
	// GuardTenantRoles 是护栏 3（tenancy 13.9）：租户应用身份写出的 ClusterRole 的形状。
	GuardTenantRoles = "matr-guard-tenant-roles"
	// GuardManagedObjects 是 RFC 0001 §10.5 第 6 条（tenancy 13.11）：平台管理的 RBAC 对象与归属标签只有应用
	// 身份能改。
	GuardManagedObjects = "matr-guard-managed-objects"
	// GuardScopeReadDenyWrite 是只读范围拒写（RFC 0001 §6.3、§12.2；tenancy 13.8 按 K-19 取 MCP 规格 14.5
	// 第 1 条的写法，含 CONNECT）。
	GuardScopeReadDenyWrite = "matr-scope-read-deny-write"
)

// 护栏放行或约束的请求者（RFC 0002 §7.1、§6.3 system.guards 一行）。ServiceAccount 的用户名由 apiserver 拼成
// system:serviceaccount:<命名空间>:<名字>；受限 impersonation 不能模拟 ServiceAccount（RFC 0001 附录 A
// 第 12 条），经断言路径冒充不了它们。
var (
	userApplierSystem = serviceAccountUser(names.SystemNamespace, names.ServiceAccountApplierSystem)
	userApplierTenant = serviceAccountUser(names.SystemNamespace, names.ServiceAccountApplierTenant)
	// userInstaller 是组件类与扩展类内容的应用身份（RFC 0002 §7.1；X3 随 v0.3.0 引入）。
	userInstaller = serviceAccountUser(names.SystemNamespace, names.ServiceAccountInstaller)
	// 命名空间删除时 namespace-controller 删掉其中的对象（含平台的 RoleBinding），垃圾回收器按 ownerReference
	// 删对象；挡住它们，命名空间会卡在 Terminating。
	userNamespaceController = serviceAccountUser("kube-system", "namespace-controller")
	userGarbageCollector    = serviceAccountUser("kube-system", "generic-garbage-collector")
)

func serviceAccountUser(ns, name string) string { return "system:serviceaccount:" + ns + ":" + name }

// renderGuards 渲染 system.guards（完整档，K-27）：五条 ValidatingAdmissionPolicy 与各自的绑定。
//
// RFC 0002 §7.2 写明完整档经 system.guards 下发护栏 1、3、6 与回调身份取令牌的那一条，另有 RFC 0001 §10.5
// 第 6 条与只读范围拒写。v0.3.0 里护栏 6（system.cache）与回调身份都不存在，所以没有这两条；mcp 通道的其余
// 几条（serviceaccount 凭据拒写、按客户端收窄、仅经审批的删除）也不需要：v0.3.0 的 mcp 身份只能带 scope=read
// （system.impersonation 的 identity 钉死），只读范围拒写已经挡住 mcp 的全部写。护栏 5 只在受限档与 Hub 上
// 生效（RFC 0002 §7.2），不下发到完整档。
//
// 护栏 2 比 RFC 多下发到完整档（tenancy 13.7 只写了 Hub 与受限档）。RFC 不在完整档下发它的理由是“完整档的
// 平台级、集群级角色本来就要绑定写权限”；决定 K-47（tenancy C7）之后，这类带写或敏感资源的角色一律进
// system.admin、由 matr-applier-system 应用，tenant.cluster 在任何档位都只绑只读、不含敏感资源的角色，所以
// 护栏 2 对租户应用身份在完整档上同样成立。不下发它，租户应用身份（持有租户上限里集群范围的 secrets 等权限）
// 的一处缺陷就能建出把敏感资源授给任意组的 ClusterRoleBinding：RBAC 的防提权检查只看它自己有没有这些权限。
// 决定记录里 K-27 的护栏清单要随之补上这一条（跟进项）。
//
// 保留命名空间的追加名单直接编进护栏 1 的 CEL，而不按 K-27 放进参数 ConfigMap：kube-apiserver 先取参数、后
// 求 matchConditions（k8s.io/apiserver 的 validating 准入分发器），参数缺失或参数的 informer 一秒内没同步完，
// 绑定的错误会按 failurePolicy: Fail 拒绝匹配 matchConstraints 的全部请求，而护栏 1 匹配全部写请求，任何人
// 删掉那个 ConfigMap 就能让整个成员集群无法写入。完整档的护栏本来就由 hub 写，名单变了随内容重写护栏即可。
// 受限档（v0.6）随 chart 安装、hub 只能改参数，届时要另想办法（窄的 matchConstraints 加 parameterNotFoundAction:
// Allow 的单独一条）。
//
// 每条护栏 failurePolicy: Fail，校验都带 reason: Forbidden；表达式对缺字段一律先 has() 再取，CEL 求值出错
// 会按 Fail 拒绝匹配的请求，护栏 4 与只读范围拒写匹配的是成员集群上的全部 RBAC 写或全部写。
func renderGuards(r ReservedNamespaces) []*unstructured.Unstructured {
	var out []*unstructured.Unstructured
	for _, p := range []*admissionv1.ValidatingAdmissionPolicy{
		guardTenantNamespaces(r, false),
		guardTenantBindings(),
		guardTenantRoles(),
		guardManagedObjects(),
		guardScopeReadDenyWrite(),
	} {
		out = append(out,
			toUnstructured(p, admissionv1.SchemeGroupVersion.String(), "ValidatingAdmissionPolicy"),
			toUnstructured(binding(p.Name), admissionv1.SchemeGroupVersion.String(), "ValidatingAdmissionPolicyBinding"))
	}
	return out
}

// HubTenantNamespacesGuard 返回 hub 上的护栏 1（tenancy 13.6）及其绑定：与成员集群上的同名护栏相同，只多一条
// alpha.1 的接管条款（见 guardTenantNamespaces）。hub 的护栏不经 system.guards 下发，由 hub chart 的
// admission-tenancy.yaml 静态安装（K-27；hub 的应用器没有写准入策略的权限），这里给出它的定义，hub chart 照此
// 安装（跟进项：由生成或比对保证两者一致）。r 是要编进 CEL 的追加保留命名空间，校验同 Render。
//
// 接管条款只在 hub 上：tenancy §8.6 的 alpha.1 迁移只发生在 hub（alpha.1 的项目控制器只在 hub 上建环境命名
// 空间），成员集群上的租户应用身份没有理由给一个没有归属的命名空间加上归属，那里的护栏 1 照旧拒绝。
func HubTenantNamespacesGuard(r ReservedNamespaces) ([]*unstructured.Unstructured, error) {
	if err := validateReserved(r); err != nil {
		return nil, err
	}
	p := guardTenantNamespaces(r, true)
	return []*unstructured.Unstructured{
		toUnstructured(p, admissionv1.SchemeGroupVersion.String(), "ValidatingAdmissionPolicy"),
		toUnstructured(binding(p.Name), admissionv1.SchemeGroupVersion.String(), "ValidatingAdmissionPolicyBinding"),
	}, nil
}

func binding(policy string) *admissionv1.ValidatingAdmissionPolicyBinding {
	return &admissionv1.ValidatingAdmissionPolicyBinding{
		ObjectMeta: metav1.ObjectMeta{Name: policy},
		Spec: admissionv1.ValidatingAdmissionPolicyBindingSpec{
			PolicyName:        policy,
			ValidationActions: []admissionv1.ValidationAction{admissionv1.Deny},
		},
	}
}

func policy(name string, spec admissionv1.ValidatingAdmissionPolicySpec) *admissionv1.ValidatingAdmissionPolicy {
	fail := admissionv1.Fail
	spec.FailurePolicy = &fail
	return &admissionv1.ValidatingAdmissionPolicy{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: spec}
}

func forbidden(expression, message string) admissionv1.Validation {
	reason := metav1.StatusReasonForbidden
	return admissionv1.Validation{Expression: expression, Message: message, Reason: &reason}
}

func ops(o ...admissionv1.OperationType) []admissionv1.OperationType { return o }

func rules(groups, resources []string, operations []admissionv1.OperationType) admissionv1.NamedRuleWithOperations {
	return admissionv1.NamedRuleWithOperations{RuleWithOperations: admissionv1.RuleWithOperations{
		Operations: operations,
		Rule:       admissionv1.Rule{APIGroups: groups, APIVersions: []string{"*"}, Resources: resources},
	}}
}

// celString 把只含安全字符的串写成 CEL 字面量。调用方保证串里没有引号与反斜杠（名字都经过 DNS 标签或封闭
// 字符集的校验）。
func celString(s string) string {
	if strings.ContainsAny(s, `'"\`) {
		panic(fmt.Sprintf("system: %q cannot be a CEL literal", s))
	}
	return "'" + s + "'"
}

func celList(items []string) string {
	q := make([]string, len(items))
	for i, s := range items {
		q[i] = celString(s)
	}
	return "[" + strings.Join(q, ", ") + "]"
}

// labelValue 返回“对象 obj 的 metadata.labels[key]，没有时为空串”的 CEL 表达式；obj 可以为 null。
func labelValue(obj, key string) string {
	return fmt.Sprintf("(%[1]s != null && has(%[1]s.metadata.labels) && %[2]s in %[1]s.metadata.labels ? %[1]s.metadata.labels[%[2]s] : '')", obj, celString(key))
}

// hasLabelKey 返回“对象 obj 带标签 key（值不论）”的 CEL 表达式；obj 可以为 null。
func hasLabelKey(obj, key string) string {
	return fmt.Sprintf("(%[1]s != null && has(%[1]s.metadata.labels) && %[2]s in %[1]s.metadata.labels)", obj, celString(key))
}

// annotationValue 同 labelValue，取注解。
func annotationValue(obj, key string) string {
	return fmt.Sprintf("(%[1]s != null && has(%[1]s.metadata.annotations) && %[2]s in %[1]s.metadata.annotations ? %[1]s.metadata.annotations[%[2]s] : '')", obj, celString(key))
}

const (
	labelPSAEnforce           = "pod-security.kubernetes.io/enforce"
	psaPrefix                 = "pod-security.kubernetes.io/"
	annotationAllowPrivileged = "matrspace.com/allow-privileged"
	aggregateLabelPrefix      = "rbac.authorization.k8s.io/aggregate-to-"
	memberRolePrefix          = names.Prefix + "role:"
	rbacGroup                 = "rbac.authorization.k8s.io"
	usernameExpr              = "request.userInfo.username"

	// tenantSourcePrefix 是租户类内容的归属标签值的前缀：tenant.roles、tenant.cluster 与企业空间分片的
	// tenant.ws.<企业空间 UID>（names.TenantWorkspaceOwner）。
	tenantSourcePrefix = "tenant."

	guard1             = "(RFC 0002 §7.2 guard 1)"
	guard2             = "(RFC 0002 §7.2 guard 2)"
	guard3             = "(RFC 0002 §7.2 guard 3)"
	managedObjectsRule = "(RFC 0001 §10.5 #6)"
)

// userIs 返回“请求者是 user”的 CEL 表达式。AdmissionRequest 里 omitempty 的字段（userInfo.username、
// name、namespace、subResource）为空时在 CEL 里根本不存在，直接取会报 no such key，按 failurePolicy: Fail
// 拒绝请求，所以一律先 has()。
func userIs(user string) string {
	return "(has(" + usernameExpr + ") && " + usernameExpr + " == " + celString(user) + ")"
}

// guardTenantNamespaces 是护栏 1（tenancy 13.6；RFC 0002 §7.2；K-28 的显式删除）。只约束 matr-applier-tenant：
//
//   - 只能写 Namespace、RoleBinding、ClusterRole、ClusterRoleBinding、ResourceQuota、LimitRange、NetworkPolicy，
//     不碰子资源，也没有 CONNECT（它持有租户上限里的 pods/exec 与 serviceaccounts/token，只为能授出它们）；
//   - 命名空间级的写只落在带 matrspace.com/owner 的命名空间里；
//   - 命名空间以外的对象，写入前后都必须带租户类内容的来源标签 delivery.matrspace.com/owner=tenant.*：建的
//     对象要带上，改与删只限原来就带它的对象。只按种类限定不够：租户上限经 ClusterRoleBinding 授予
//     clusterroles、clusterrolebindings 的 delete，RBAC 对删除不做防提权检查，应用器的清单或回收出一处缺陷就能
//     删掉 system:*、cluster-admin、平台的 impersonator 规则与 chart 装的租户上限。matr-guard-managed-objects
//     放行租户应用身份，靠的就是这一条把它限在自己的对象上；
//   - 新建命名空间必须带归属标签；只能改自己拥有的（原来就带归属标签的）命名空间，归属值不能换成别的，可以
//     去掉（停用，RFC 0002 §6.5），不能给没有归属的命名空间加上；保留命名空间一律不能带归属标签；
//   - hub 写法（hub 为真，见 HubTenantNamespacesGuard）多一条 alpha.1 的接管（tenancy §8.6）：没有归属的命名空间
//     可以加上归属，只要原来的对象带 matrspace.com/project-environment=true、没有 matrspace.com/state（停用过的
//     不再接管，与 tenantsync.Decide 一致）、带非空的 matrspace.com/project-uid 注解且写入前后相同，写入后的
//     来源标签是企业空间分片的 tenant.ws.*。项目 UID 绑定了“这是同一个项目的环境”：内容给出的注解值来自
//     NamespaceClaim 所属的项目，alpha.1 的项目控制器写的是同一个值，写入时不能改成别的。这一条修改了
//     tenancy 13.6 的“不能给没有归属的命名空间加上归属”，要记进决定记录；
//   - pod-security.kubernetes.io/enforce 只能是 baseline 或 restricted，除非命名空间原来就带成员集群管理员加的
//     注解 matrspace.com/allow-privileged: "true"；它自己不能加、改、删这条注解；
//   - 删除命名空间只限自己拥有的、且原来就带 matrspace.com/deletion: Requested 的。
//
// 对应用器的要求（P1.5）：每个对象都带来源标签（MC-11），不接管、不回收没有 tenant.* 来源标签的对象（成员
// 集群管理员去掉了标签的对象，写入与回收都会被拒绝，按冲突上报）；停用命名空间时先删掉其中的平台对象，再去掉
// 归属标签；去掉归属标签的那次写入保留 Pod 安全标签。
func guardTenantNamespaces(r ReservedNamespaces, hub bool) *admissionv1.ValidatingAdmissionPolicy {
	reservedNames := append(tenant.ReservedNamespaceNames(), r.Names...)
	reservedPrefixes := append(tenant.ReservedNamespacePrefixes(), r.Prefixes...)
	slices.Sort(reservedNames)
	reservedNames = slices.Compact(reservedNames)
	slices.Sort(reservedPrefixes)
	reservedPrefixes = slices.Compact(reservedPrefixes)

	owner := celString(names.LabelNamespaceOwner)
	update := `!variables.isNamespace || request.operation != 'UPDATE' || ` +
		`(variables.oldOwner != '' && (variables.newOwner == '' || variables.newOwner == variables.oldOwner))`
	updateMessage := "matr-applier-tenant may only update namespaces it owns, and may not change their owner " + guard1
	var extra []admissionv1.Variable
	if hub {
		uid := tenantv1alpha1.AnnotationProjectUID
		extra = append(extra, admissionv1.Variable{Name: "alpha1Adoption", Expression: `variables.oldOwner == '' && variables.newOwner != '' && ` +
			labelValue("oldObject", tenantv1alpha1.LabelProjectEnvironment) + ` == 'true' && ` +
			`!` + hasLabelKey("oldObject", names.LabelNamespaceState) + ` && ` +
			annotationValue("oldObject", uid) + ` != '' && ` + annotationValue("oldObject", uid) + ` == ` + annotationValue("object", uid) + ` && ` +
			`variables.newSource.startsWith(` + celString(names.TenantWorkspaceOwner("")) + `)`})
		update += ` || variables.alpha1Adoption`
		updateMessage = "matr-applier-tenant may only update namespaces it owns, and may not change their owner; " +
			"on the hub it may also adopt an alpha.1 environment namespace of the same project (tenancy §8.6) " + guard1
	}
	return policy(GuardTenantNamespaces, admissionv1.ValidatingAdmissionPolicySpec{
		MatchConstraints: &admissionv1.MatchResources{ResourceRules: []admissionv1.NamedRuleWithOperations{
			rules([]string{"*"}, []string{"*/*"}, ops(admissionv1.Create, admissionv1.Update, admissionv1.Delete, admissionv1.Connect)),
		}},
		MatchConditions: []admissionv1.MatchCondition{
			{Name: "tenant-applier", Expression: userIs(userApplierTenant)},
		},
		Variables: append([]admissionv1.Variable{
			{Name: "isNamespace", Expression: "request.resource.group == '' && request.resource.resource == 'namespaces'"},
			{Name: "isSubresource", Expression: "has(request.subResource) && request.subResource != ''"},
			{Name: "newSource", Expression: labelValue("object", deliveryv1alpha1.LabelOwner)},
			{Name: "oldSource", Expression: labelValue("oldObject", deliveryv1alpha1.LabelOwner)},
			{Name: "oldOwner", Expression: labelValue("oldObject", names.LabelNamespaceOwner)},
			{Name: "newOwner", Expression: labelValue("object", names.LabelNamespaceOwner)},
			{Name: "enforce", Expression: labelValue("object", labelPSAEnforce)},
			{Name: "oldAllowPrivileged", Expression: annotationValue("oldObject", annotationAllowPrivileged)},
			{Name: "newAllowPrivileged", Expression: annotationValue("object", annotationAllowPrivileged)},
			{Name: "deletionRequested", Expression: annotationValue("oldObject", names.AnnotationNamespaceDeletion) + " == " + celString(names.NamespaceDeletionRequested)},
			// 名字取对象上的：用 generateName 建的命名空间在准入时还没有名字，request.name 为空。
			{Name: "nsName", Expression: "object != null && has(object.metadata.name) ? object.metadata.name : ''"},
			{Name: "reserved", Expression: fmt.Sprintf("variables.nsName in %s || %s.exists(p, variables.nsName.startsWith(p))", celList(reservedNames), celList(reservedPrefixes))},
		}, extra...),
		Validations: []admissionv1.Validation{
			forbidden(`!variables.isSubresource && (`+
				`(request.resource.group == '' && request.resource.resource in ['namespaces', 'resourcequotas', 'limitranges']) || `+
				`(request.resource.group == '`+rbacGroup+`' && request.resource.resource in ['rolebindings', 'clusterroles', 'clusterrolebindings']) || `+
				`(request.resource.group == 'networking.k8s.io' && request.resource.resource == 'networkpolicies'))`,
				"matr-applier-tenant may only write namespaces, role bindings, cluster roles, cluster role bindings, resource quotas, limit ranges and network policies "+guard1),
			// 子资源与 CONNECT 已由上一条拒绝；这里跳过它们，是因为 CONNECT 的 object 是 PodExecOptions 这类没有
			// metadata 的选项对象。
			forbidden(`variables.isNamespace || variables.isSubresource || (`+
				`(object == null || variables.newSource.startsWith(`+celString(tenantSourcePrefix)+`)) && `+
				`(oldObject == null || variables.oldSource.startsWith(`+celString(tenantSourcePrefix)+`)))`,
				"matr-applier-tenant may only write objects labeled "+deliveryv1alpha1.LabelOwner+"="+tenantSourcePrefix+"* "+guard1),
			forbidden(`!has(request.namespace) || request.namespace == '' || variables.isNamespace || `+
				`(namespaceObject != null && has(namespaceObject.metadata.labels) && `+owner+` in namespaceObject.metadata.labels && namespaceObject.metadata.labels[`+owner+`] != '')`,
				"matr-applier-tenant may only write in namespaces that carry "+names.LabelNamespaceOwner+" "+guard1),
			forbidden(`!variables.isNamespace || request.operation != 'CREATE' || variables.newOwner != ''`,
				"a namespace created by matr-applier-tenant must carry "+names.LabelNamespaceOwner+" "+guard1),
			forbidden(update, updateMessage),
			forbidden(`!variables.isNamespace || request.operation == 'DELETE' || variables.newOwner == '' || (variables.nsName != '' && !variables.reserved)`,
				"a reserved namespace never carries "+names.LabelNamespaceOwner+", and an owned namespace has a fixed name "+guard1),
			forbidden(`!variables.isNamespace || request.operation == 'DELETE' || variables.oldAllowPrivileged == 'true' || variables.enforce in ['baseline', 'restricted']`,
				labelPSAEnforce+" must be baseline or restricted unless the member cluster administrator annotated the namespace with "+annotationAllowPrivileged+`: "true" `+guard1),
			forbidden(`!variables.isNamespace || request.operation == 'DELETE' || variables.newAllowPrivileged == variables.oldAllowPrivileged`,
				"matr-applier-tenant may not change the annotation "+annotationAllowPrivileged+" "+guard1),
			forbidden(`!variables.isNamespace || request.operation != 'DELETE' || (variables.oldOwner != '' && variables.deletionRequested)`,
				"matr-applier-tenant may only delete namespaces it owns that are annotated "+names.AnnotationNamespaceDeletion+": "+names.NamespaceDeletionRequested+" "+guard1),
		},
	})
}

// guardTenantBindings 是护栏 2（tenancy 13.7 按 RFC 0002 附录 B.7 原样；为什么也下发到完整档见 renderGuards）：
// matr-applier-tenant 写出的 RoleBinding 与 ClusterRoleBinding 只能引用名字以 matr:role: 开头的 ClusterRole，
// 主体只能是 matr: 开头的组；ClusterRoleBinding 只能引用 matr:role:global:、matr:role:cluster: 开头的角色，
// 护栏 3 保证这两类角色只读、碰不到敏感资源，所以按名字前缀放行是安全的。
//
// 与附录 B.7 的差别只在空值处理：用户名与 subjects 都可能不存在（AdmissionRequest 的 omitempty 字段、没有
// 主体的绑定），直接取会求值出错、按 Fail 拒绝；没有主体的绑定不授出任何东西，放行（应用器“先收窄”时会把
// subjects 写成新旧交集，交集可能为空，MC-11）。
func guardTenantBindings() *admissionv1.ValidatingAdmissionPolicy {
	clusterLevel := fmt.Sprintf("object.roleRef.name.startsWith(%s) || object.roleRef.name.startsWith(%s)",
		celString(names.MemberRole(names.LevelGlobal, "")), celString(names.MemberRole(names.LevelCluster, "")))
	return policy(GuardTenantBindings, admissionv1.ValidatingAdmissionPolicySpec{
		MatchConstraints: &admissionv1.MatchResources{ResourceRules: []admissionv1.NamedRuleWithOperations{
			rules([]string{rbacGroup}, []string{"rolebindings", "clusterrolebindings"}, ops(admissionv1.Create, admissionv1.Update)),
		}},
		MatchConditions: []admissionv1.MatchCondition{
			{Name: "tenant-applier", Expression: userIs(userApplierTenant)},
		},
		Validations: []admissionv1.Validation{
			forbidden(`object.roleRef.kind == 'ClusterRole' && object.roleRef.name.startsWith(`+celString(memberRolePrefix)+`)`,
				"matr-applier-tenant may only bind ClusterRoles named "+memberRolePrefix+"* "+guard2),
			forbidden(`!has(object.subjects) || object.subjects.all(s, s.kind == 'Group' && s.name.startsWith(`+celString(names.Prefix)+`))`,
				"matr-applier-tenant may only bind groups named "+names.Prefix+"* "+guard2),
			forbidden(`request.resource.resource != 'clusterrolebindings' || `+clusterLevel,
				"a cluster role binding written by matr-applier-tenant may only refer to "+names.MemberRole(names.LevelGlobal, "")+"* or "+
					names.MemberRole(names.LevelCluster, "")+"* roles "+guard2),
		},
	})
}

// guardTenantRoles 是护栏 3（tenancy 13.9；RFC 0002 §7.2）：matr-applier-tenant 写出的 ClusterRole 名字以
// matr:role: 开头（tenant.roles 只有这些；RFC 写的是 matr:，这里按“取更窄的”收紧）；不带聚合规则，不带
// aggregate-to-* 标签与租户上限的聚合标签；规则里没有动词、组、资源与非资源 URL 的通配，没有 escalate、bind、
// impersonate 与 impersonate:、impersonate-on: 开头的动词；平台级、集群级角色（matr:role:global:*、
// matr:role:cluster:*）只有 get、list、watch，且碰不到敏感资源（tenancy C7）。
func guardTenantRoles() *admissionv1.ValidatingAdmissionPolicy {
	return policy(GuardTenantRoles, admissionv1.ValidatingAdmissionPolicySpec{
		MatchConstraints: &admissionv1.MatchResources{ResourceRules: []admissionv1.NamedRuleWithOperations{
			rules([]string{rbacGroup}, []string{"clusterroles"}, ops(admissionv1.Create, admissionv1.Update)),
		}},
		MatchConditions: []admissionv1.MatchCondition{
			{Name: "tenant-applier", Expression: userIs(userApplierTenant)},
		},
		Variables: []admissionv1.Variable{
			{Name: "name", Expression: "has(object.metadata.name) ? object.metadata.name : ''"},
			{Name: "clusterLevel", Expression: fmt.Sprintf("variables.name.startsWith(%s) || variables.name.startsWith(%s)",
				celString(names.MemberRole(names.LevelGlobal, "")), celString(names.MemberRole(names.LevelCluster, "")))},
		},
		Validations: []admissionv1.Validation{
			forbidden(`variables.name.startsWith(`+celString(memberRolePrefix)+`)`,
				"matr-applier-tenant may only write ClusterRoles named "+memberRolePrefix+"* "+guard3),
			forbidden(`!has(object.aggregationRule)`,
				"tenant roles are flattened and never carry an aggregationRule "+guard3),
			forbidden(`!has(object.metadata.labels) || !object.metadata.labels.exists(k, k.startsWith(`+celString(aggregateLabelPrefix)+`) || k == `+celString(names.LabelTenantCeiling)+`)`,
				"tenant roles may not carry aggregation labels "+guard3),
			forbidden(`!has(object.rules) || object.rules.all(r, `+
				`(!has(r.verbs) || r.verbs.all(v, v != '*' && !(v in ['escalate', 'bind', 'impersonate']) && !v.startsWith('impersonate:') && !v.startsWith('impersonate-on:'))) && `+
				`(!has(r.apiGroups) || !r.apiGroups.exists(g, g == '*')) && `+
				`(!has(r.resources) || !r.resources.exists(x, x.contains('*'))) && `+
				`(!has(r.nonResourceURLs) || !r.nonResourceURLs.exists(u, u.contains('*'))))`,
				"tenant roles may not use wildcards, escalate, bind or impersonation verbs "+guard3),
			forbidden(`!variables.clusterLevel || !has(object.rules) || object.rules.all(r, `+
				`(!has(r.verbs) || r.verbs.all(v, v in ['get', 'list', 'watch'])) && !(`+sensitiveRuleExpr("r")+`))`,
				"platform and cluster tenant roles are read-only and may not reach secrets, exec, attach, port-forward, service account tokens or node proxy "+guard3),
		},
	})
}

// sensitiveRuleExpr 返回“规则 r 碰得到 ceiling.Sensitive 里的某个资源”的 CEL 表达式，按 API 组分组写出。
// 通配已由前一条校验挡住，这里只比精确值。
func sensitiveRuleExpr(r string) string {
	byGroup := map[string][]string{}
	var groups []string
	for _, gr := range ceiling.Sensitive() {
		if _, ok := byGroup[gr.Group]; !ok {
			groups = append(groups, gr.Group)
		}
		byGroup[gr.Group] = append(byGroup[gr.Group], gr.Resource)
	}
	slices.Sort(groups)
	parts := make([]string, 0, len(groups))
	for _, g := range groups {
		parts = append(parts, fmt.Sprintf("(has(%[1]s.apiGroups) && %[1]s.apiGroups.exists(g, g == %[2]s) && has(%[1]s.resources) && %[1]s.resources.exists(x, x in %[3]s))",
			r, celString(g), celList(byGroup[g])))
	}
	return strings.Join(parts, " || ")
}

// guardManagedObjects 是 RFC 0001 §10.5 第 6 条（tenancy 13.11）：成员集群上除平台应用身份之外的任何人
// （含成员集群管理员，以及经断言路径被模拟的平台用户）
//
//   - 不能写带 delivery.matrspace.com/owner 的 RBAC 对象，也不能给 RBAC 对象加上这个标签；例外是
//     matr-installer，只限它自己的来源（component.*、extension.*）的对象（决定 H-4：它依据已验签元数据为扩展
//     建的 RBAC 对象），它不能碰 system.*、tenant.* 的对象；
//   - 不能建带 matrspace.com/owner 或 matrspace.com/state 的命名空间，也不能改这两个标签；
//   - 不能改带归属标签的命名空间上的 pod-security.kubernetes.io/* 标签；
//   - 不能建、改带租户上限聚合标签 agent.matrspace.com/tenant-ceiling 的 ClusterRole（RFC 0002 §7.2 护栏 3 的
//     最后一句：只有 matr-installer 能建；tenancy 13.9 的护栏 3 只匹配租户应用身份，这一句放在这里）。例外是
//     chart 装的 matr:agent:tenant-ceiling:builtin，按名字放行：成员集群管理员经 Helm 升级 agent chart 时要改它，
//     它本来就由成员集群管理员负责。
//
// 命名空间的规则同时匹配 namespaces/status 与 namespaces/finalize：这两个子资源的写入 apiserver 只回填 spec
// （或 status），metadata.labels 的改动照样生效，只匹配主资源就能经子资源改掉归属标签与 Pod 安全标签。子资源
// 请求的 object、oldObject 是完整的 Namespace，下面的校验原样适用。hub chart 里静态安装的同一条（tenancy 13.11，
// admission-tenancy.yaml）要做同样的修改（跟进项）。
//
// 放行 matr-applier-system、matr-applier-tenant，以及删除命名空间与按属主回收对象的两个控制器（否则带平台
// RoleBinding 的命名空间删不掉）。租户应用身份由护栏 1、2、3 限在 tenant.* 来源的对象上；系统应用身份写的
// 内容在 hub 上先查过（tenant.ValidateAdminObjects 不许聚合标签，impersonator 的规则由本包构造）。命名空间的
// 删除不在这里管（成员集群管理员的权限；租户应用身份的删除由护栏 1 管）。没有归属标签的命名空间不受约束：
// 扩展命名空间 matr-ext-* 的 Pod 安全标签由 matr-installer 写，属于扩展契约自己的护栏（RFC 0003 §7.3），随扩展
// 下发。
func guardManagedObjects() *admissionv1.ValidatingAdmissionPolicy {
	exempt := []string{userApplierSystem, userApplierTenant, userNamespaceController, userGarbageCollector}
	slices.Sort(exempt)
	psa := celString(psaPrefix)
	return policy(GuardManagedObjects, admissionv1.ValidatingAdmissionPolicySpec{
		MatchConstraints: &admissionv1.MatchResources{ResourceRules: []admissionv1.NamedRuleWithOperations{
			rules([]string{rbacGroup}, []string{"roles", "rolebindings", "clusterroles", "clusterrolebindings"},
				ops(admissionv1.Create, admissionv1.Update, admissionv1.Delete)),
			rules([]string{""}, []string{"namespaces", "namespaces/status", "namespaces/finalize"}, ops(admissionv1.Create, admissionv1.Update)),
		}},
		MatchConditions: []admissionv1.MatchCondition{
			{Name: "not-a-platform-writer", Expression: "!(has(" + usernameExpr + ") && " + usernameExpr + " in " + celList(exempt) + ")"},
		},
		Variables: []admissionv1.Variable{
			{Name: "isRBAC", Expression: "request.resource.group == '" + rbacGroup + "'"},
			{Name: "newSource", Expression: labelValue("object", deliveryv1alpha1.LabelOwner)},
			{Name: "oldSource", Expression: labelValue("oldObject", deliveryv1alpha1.LabelOwner)},
			{Name: "installerSource", Expression: fmt.Sprintf("%s && [variables.newSource, variables.oldSource].all(s, s == '' || s.startsWith('component.') || s.startsWith('extension.'))",
				userIs(userInstaller))},
			{Name: "oldOwner", Expression: labelValue("oldObject", names.LabelNamespaceOwner)},
			{Name: "newOwner", Expression: labelValue("object", names.LabelNamespaceOwner)},
			{Name: "oldState", Expression: labelValue("oldObject", names.LabelNamespaceState)},
			{Name: "newState", Expression: labelValue("object", names.LabelNamespaceState)},
		},
		Validations: []admissionv1.Validation{
			forbidden(`!variables.isRBAC || (variables.newSource == '' && variables.oldSource == '') || variables.installerSource`,
				"RBAC objects labeled "+deliveryv1alpha1.LabelOwner+" are managed by the platform and only its appliers may write them "+managedObjectsRule),
			forbidden(`variables.isRBAC || (variables.newOwner == variables.oldOwner && variables.newState == variables.oldState)`,
				"only the platform appliers may set or change the labels "+names.LabelNamespaceOwner+" and "+names.LabelNamespaceState+" "+managedObjectsRule),
			forbidden(`variables.isRBAC || request.operation != 'UPDATE' || variables.oldOwner == '' || (`+
				`(!has(object.metadata.labels) || object.metadata.labels.all(k, !k.startsWith(`+psa+`) || `+
				`(has(oldObject.metadata.labels) && k in oldObject.metadata.labels && oldObject.metadata.labels[k] == object.metadata.labels[k]))) && `+
				`(!has(oldObject.metadata.labels) || oldObject.metadata.labels.all(k, !k.startsWith(`+psa+`) || `+
				`(has(object.metadata.labels) && k in object.metadata.labels))))`,
				"only the platform appliers may change the Pod Security labels of a namespace that carries "+names.LabelNamespaceOwner+" "+managedObjectsRule),
			forbidden(`!variables.isRBAC || request.resource.resource != 'clusterroles' || request.operation == 'DELETE' || `+
				`!(`+hasLabelKey("object", names.LabelTenantCeiling)+` || `+hasLabelKey("oldObject", names.LabelTenantCeiling)+`) || `+
				userIs(userInstaller)+` || (has(object.metadata.name) && object.metadata.name == `+celString(names.RoleTenantCeilingBuiltin)+`)`,
				"only matr-installer may write ClusterRoles labeled "+names.LabelTenantCeiling+" "+guard3),
		},
	})
}

// selfReviews 是三个只返回调用者自己信息的接口（RFC 0001 §9.2），只读范围的凭据也能用。
var selfReviews = []schema.GroupResource{
	{Group: "authentication.k8s.io", Resource: "selfsubjectreviews"},
	{Group: "authorization.k8s.io", Resource: "selfsubjectaccessreviews"},
	{Group: "authorization.k8s.io", Resource: "selfsubjectrulesreviews"},
}

// guardScopeReadDenyWrite 是只读范围拒写（K-19 取 MCP 规格 14.5 第 1 条的写法）：附加信息 matrspace.com/scope
// 含 read 的请求不能写，也不能 CONNECT（exec、attach、port-forward 这类升级请求在准入里是 CONNECT）。三个自查类
// 接口除外。只看附加信息，不看用户名：附加信息由 identity 角色按通道钉死取值（system.impersonation）。
func guardScopeReadDenyWrite() *admissionv1.ValidatingAdmissionPolicy {
	var exclude []admissionv1.NamedRuleWithOperations
	for _, gr := range selfReviews {
		exclude = append(exclude, rules([]string{gr.Group}, []string{gr.Resource}, ops(admissionv1.OperationAll)))
	}
	scope := celString(assertion.ExtraScope)
	return policy(GuardScopeReadDenyWrite, admissionv1.ValidatingAdmissionPolicySpec{
		MatchConstraints: &admissionv1.MatchResources{
			ResourceRules: []admissionv1.NamedRuleWithOperations{
				rules([]string{"*"}, []string{"*/*"}, ops(admissionv1.Create, admissionv1.Update, admissionv1.Delete, admissionv1.Connect)),
			},
			ExcludeResourceRules: exclude,
		},
		MatchConditions: []admissionv1.MatchCondition{
			{Name: "scoped-credential", Expression: `has(request.userInfo.extra) && ` + scope + ` in request.userInfo.extra`},
		},
		Validations: []admissionv1.Validation{
			forbidden(`!(`+celString(assertion.ScopeRead)+` in request.userInfo.extra[`+scope+`])`,
				"a credential with scope read cannot write (RFC 0001 §6.3, §12.2)"),
		},
	})
}
