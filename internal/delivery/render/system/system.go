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

// Package system 渲染系统类 BundleDeployment 的内容（RFC 0002 §6.3；多集群规格 MC-09；v0.3.0 集成计划 §3.4、
// 决定 K-24、K-26、K-27）。内容控制器（P2.7）对每个集群调用 Render，用 internal/delivery/content 写出。
//
// 按档位（tenant.Profile）下发：
//
//	BundleDeployment       Full（纳管、自建）                          Hub
//	system.registration    空内容，只带终结器（注销指令的载体）            同左
//	system.impersonation   两个通道的 identity、ceiling 与组清单分片       只有组清单分片，另有每个环境命名空间里的
//	                       及其 ClusterRoleBinding（K-24）                RoleBinding matr:impersonator:console:environment
//	system.admin           超出租户上限的角色与 cluster-admin 绑定（K-26）  不下发
//	system.guards          护栏（K-27，见 guards.go）                     不下发：hub 的护栏随 hub chart 静态安装
//	system.about           About API 的 CRD                              不下发（见下）
//
// Hub 上 identity 与 ceiling 的 ClusterRole 随 hub chart 安装，mcp 的 ceiling 由 MCPAccessPolicy 控制器以 SSA
// 写（K-24、MCP 规格 15.1）。Hub 上的进程内应用器只有窄角色 matr:applier-system:hub（RBAC 对象与组的模拟，
// K-31），装不了 CRD，所以 system.about 也不下发到 Hub：hub 上的 About API CRD 要随 hub chart 安装（跟进项）。
//
// 下发的每个对象都带归属标签 delivery.matrspace.com/owner=<BundleDeployment 名>（成员集群上的护栏据此保护
// 平台管理的 RBAC 对象，RFC 0001 §10.5 第 6 条）与 app.kubernetes.io/managed-by=matrspace。
//
// Render 是纯函数：同样的输入得到同样的输出，不访问 API。
package system

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	"matrspace.com/matrspace/internal/delivery/render/tenant"
	"matrspace.com/matrspace/internal/rbac/names"
)

// ErrInvalidInput 表示 Render 的输入不合格：档位与集群类型不符，或租户渲染结果、MCP 上限、保留命名空间名单
// 的形状不对。错误里带具体原因。
var ErrInvalidInput = errors.New("invalid input for the system renderer")

// Input 是一次渲染的输入。集成计划 §3.4 写的是 Render(c, p, t, mcp)；改成结构体，是因为完整档的护栏另要
// 管理员追加的保留命名空间（ReservedNamespaces），以后的输入也加在这里。
type Input struct {
	// Cluster 是要渲染的集群。
	Cluster *clusterv1alpha1.Cluster
	// Profile 是它的档位，必须等于 tenant.ProfileOf(Cluster)。
	Profile tenant.Profile
	// Tenant 是租户渲染器的结果，这里用到 AdminObjects、ImpersonationGroups 与 HubEnvironmentNamespaces；Hub 档
	// 另从 Workspaces 里取每个环境命名空间的归属（names.AnnotationOwnerClaim），所以那里必须有它们。
	Tenant tenant.Output
	// MCPCeiling 是本集群 mcp 通道的上限：mcpceiling.Compile(生效策略, 成员集群) 的结果（K-24、K-37）。为空
	// 时 matr:impersonator:mcp:ceiling 没有规则，mcp 通道在本集群一律 403。Hub 档必须为空：hub 上的这个
	// ClusterRole 由 MCPAccessPolicy 控制器直接写。
	MCPCeiling []rbacv1.PolicyRule
	// ReservedNamespaces 是平台管理员在 hub 上追加的保留命名空间（matr-platform/matr-reserved-namespaces），
	// 编进完整档的护栏；内置的 default、kube-*、matr-* 总在其中。Hub 档不用它：hub 的护栏随 hub chart 安装，
	// 直接读那个 ConfigMap（K-27）。
	ReservedNamespaces ReservedNamespaces
}

// ReservedNamespaces 是追加的保留命名空间：完整的名字与前缀。
type ReservedNamespaces struct {
	Names    []string
	Prefixes []string
}

// Render 渲染集群 in.Cluster 的系统类内容，返回 BundleDeployment 名到对象的映射；档位用不到的
// BundleDeployment 不在映射里（见包文档的表）。对象按名字有确定的顺序，但调用方不应依赖它：写出时会规范化。
func Render(in Input) (map[string][]*unstructured.Unstructured, error) {
	if err := validateInput(in); err != nil {
		return nil, err
	}
	out := map[string][]*unstructured.Unstructured{
		deliveryv1alpha1.SystemRegistration: {},
	}
	out[deliveryv1alpha1.SystemImpersonation] = renderImpersonation(in)
	if in.Profile == tenant.ProfileFull {
		admin := make([]*unstructured.Unstructured, 0, len(in.Tenant.AdminObjects))
		for _, o := range in.Tenant.AdminObjects {
			admin = append(admin, o.DeepCopy())
		}
		out[deliveryv1alpha1.SystemAdmin] = admin
		out[deliveryv1alpha1.SystemGuards] = renderGuards(in.ReservedNamespaces)
		out[deliveryv1alpha1.SystemAbout] = []*unstructured.Unstructured{aboutCRD()}
	}
	for bd, objs := range out {
		for _, o := range objs {
			stamp(o, bd)
		}
	}
	return out, nil
}

// priorities 是系统类 BundleDeployment 在同一集群内的应用顺序（spec.priority，大的先应用，RFC 0002 §6.8）：
// 注销载体与护栏先于其他内容，护栏在 impersonation 规则生效之前就位；About API 与 system.admin 不依赖别的。
// 系统类整体先于租户类，由类别保证，与这里的数值无关。
var priorities = map[string]int32{
	deliveryv1alpha1.SystemRegistration:  500,
	deliveryv1alpha1.SystemGuards:        400,
	deliveryv1alpha1.SystemAbout:         300,
	deliveryv1alpha1.SystemImpersonation: 200,
	deliveryv1alpha1.SystemAdmin:         100,
}

// Priority 返回系统类 BundleDeployment bd 的 spec.priority；不是本包渲染的名字返回 0。
func Priority(bd string) int32 { return priorities[bd] }

// Names 返回本包可能渲染的全部 BundleDeployment 名，已排序。内容控制器据此删除档位不再需要的
// BundleDeployment（例如集群的档位变了）。
func Names() []string { return slices.Sorted(maps.Keys(priorities)) }

func validateInput(in Input) error {
	if in.Cluster == nil || in.Cluster.Name == "" {
		return fmt.Errorf("%w: no cluster", ErrInvalidInput)
	}
	p, err := tenant.ProfileOf(in.Cluster)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	if p != in.Profile {
		return fmt.Errorf("%w: cluster %s has profile %s, not %s", ErrInvalidInput, in.Cluster.Name, p, in.Profile)
	}
	if in.Profile == tenant.ProfileHub {
		if len(in.Tenant.AdminObjects) > 0 {
			return fmt.Errorf("%w: system.admin is never delivered to a Hub cluster (RFC 0002 §13.3)", ErrInvalidInput)
		}
		if len(in.MCPCeiling) > 0 {
			return fmt.Errorf("%w: the Hub cluster's mcp ceiling is written by the MCPAccessPolicy controller (K-24)", ErrInvalidInput)
		}
	} else if len(in.Tenant.HubEnvironmentNamespaces) > 0 {
		return fmt.Errorf("%w: environment bindings for the impersonator are only for Hub clusters", ErrInvalidInput)
	}
	if err := tenant.ValidateAdminObjects(in.Cluster.Name, in.Tenant.AdminObjects); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	if err := tenant.ValidateImpersonationGroups(in.Tenant.ImpersonationGroups); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	if err := tenant.ValidateHubEnvironmentNamespaces(in.Tenant.HubEnvironmentNamespaces); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	owners := environmentOwners(in.Tenant)
	for _, ns := range in.Tenant.HubEnvironmentNamespaces {
		if owners[ns] == "" {
			return fmt.Errorf("%w: hub environment namespace %q is not a namespace with an owner in any workspace shard", ErrInvalidInput, ns)
		}
	}
	if err := validateMCPCeiling(in.MCPCeiling); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	return validateReserved(in.ReservedNamespaces)
}

// environmentOwners 返回租户结果里各企业空间分片的命名空间到其归属标签（NamespaceClaim 的 UID）的映射。
// Hub 档的环境绑定按它带上 names.AnnotationOwnerClaim。
func environmentOwners(t tenant.Output) map[string]string {
	out := map[string]string{}
	for _, s := range t.Workspaces {
		for _, u := range s.Objects {
			if u == nil || u.GetNamespace() != "" || u.GroupVersionKind().String() != "/v1, Kind=Namespace" {
				continue
			}
			out[u.GetName()] = u.GetLabels()[names.LabelNamespaceOwner]
		}
	}
	return out
}

// validateReserved 检查追加的保留命名空间：名字是 DNS 标签，前缀只有小写字母、数字与连字符。两者都要原样
// 写进护栏的 CEL 字面量，所以字符集必须封闭。
func validateReserved(r ReservedNamespaces) error {
	for _, n := range r.Names {
		if errs := validation.IsDNS1123Label(n); len(errs) > 0 {
			return fmt.Errorf("%w: reserved namespace %q: %v", ErrInvalidInput, n, errs)
		}
	}
	for _, p := range r.Prefixes {
		if p == "" || len(p) > validation.DNS1123LabelMaxLength {
			return fmt.Errorf("%w: reserved namespace prefix %q", ErrInvalidInput, p)
		}
		for _, c := range p {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return fmt.Errorf("%w: reserved namespace prefix %q", ErrInvalidInput, p)
			}
		}
	}
	return nil
}

// LabelManagedBy 与 ManagedBy 标出平台下发的对象（与 hub 上控制器建的对象相同）。
const (
	LabelManagedBy = "app.kubernetes.io/managed-by"
	ManagedBy      = "matrspace"
)

// stamp 给对象打上归属标签与 managed-by。
func stamp(o *unstructured.Unstructured, bd string) {
	labels := o.GetLabels()
	if labels == nil {
		labels = map[string]string{}
	}
	labels[deliveryv1alpha1.LabelOwner] = bd
	labels[LabelManagedBy] = ManagedBy
	o.SetLabels(labels)
}

// toUnstructured 把 typed 对象转成带 apiVersion 与 kind 的 unstructured，去掉转换带出的空 status 与
// creationTimestamp: null（规范化时也会去掉，这里去掉是为了让黄金文件与调试输出干净）。
func toUnstructured(o runtime.Object, apiVersion, kind string) *unstructured.Unstructured {
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(o)
	if err != nil {
		// 只用于本包自己构造的 typed 对象，转换失败是本包的缺陷。
		panic(fmt.Sprintf("system: convert %s: %v", kind, err))
	}
	u := &unstructured.Unstructured{Object: m}
	u.SetAPIVersion(apiVersion)
	u.SetKind(kind)
	delete(u.Object, "status")
	unstructured.RemoveNestedField(u.Object, "metadata", "creationTimestamp")
	return u
}
