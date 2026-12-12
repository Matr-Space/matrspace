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
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/util/validation"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
	"matrspace.com/matrspace/internal/rbac/names"
)

// Snapshot 是一次编译的全部输入：hub 上这些类型的全部对象（tenancy 规格 §6）。
//
// 用户与平台用户组不在其中：编译只看绑定指向哪个（作用域, 角色），绑定的主体是谁由网关的组展开处理，成员
// 集群与 hub 上的编译产物都不因用户增减而变（RFC 0001 §10.2）。
type Snapshot struct {
	Templates          []iamv1alpha1.RoleTemplate
	GlobalRoles        []iamv1alpha1.GlobalRole
	MemberClusterRoles []iamv1alpha1.MemberClusterRole
	WorkspaceRoles     []iamv1alpha1.WorkspaceRole
	ProjectRoles       []iamv1alpha1.ProjectRole

	GlobalRoleBindings        []iamv1alpha1.GlobalRoleBinding
	MemberClusterRoleBindings []iamv1alpha1.MemberClusterRoleBinding
	WorkspaceRoleBindings     []iamv1alpha1.WorkspaceRoleBinding
	ProjectRoleBindings       []iamv1alpha1.ProjectRoleBinding

	Workspaces      []tenantv1alpha1.Workspace
	Projects        []tenantv1alpha1.Project
	NamespaceClaims []tenantv1alpha1.NamespaceClaim
	Clusters        []clusterv1alpha1.Cluster
}

// Profile 是成员一侧按哪套规则编译（RFC 0002 §7.2、§13.3）。
type Profile string

const (
	// ProfileFull 是完整档的纳管与自建集群：下发 system.admin。
	ProfileFull Profile = "Full"
	// ProfileHub 是 Hub 类型的集群：按受限档的规则编译，不下发 system.admin，tenant.cluster 只有只读、不含
	// 敏感资源的集群级角色，环境命名空间里另有成员角色 impersonator 的 RoleBinding（RFC 0002 §13.3 候选一）。
	ProfileHub Profile = "Hub"
	// ProfileRestricted 是受限档：v0.3.0 不提供（决定 K-77），Cluster 拒绝编译它。
	ProfileRestricted Profile = "Restricted"
)

// ProfileOf 返回集群的编译档位：Hub 类型为 ProfileHub；其余按 spec.agent.privilegeProfile，不设时为完整档
// （CRD 的默认值）。
func ProfileOf(c *clusterv1alpha1.Cluster) Profile {
	if c.Spec.Type == clusterv1alpha1.ClusterTypeHub {
		return ProfileHub
	}
	if c.Spec.Agent != nil && c.Spec.Agent.PrivilegeProfile == clusterv1alpha1.PrivilegeProfileRestricted {
		return ProfileRestricted
	}
	return ProfileFull
}

// Impersonators 是每个通道的 impersonator ServiceAccount：组清单分片的 ClusterRoleBinding 绑定到它们
// （决定 K-25：分片按通道，CRB 与分片同名，主体是该通道的 impersonator）。
type Impersonators map[names.Channel][]rbacv1.Subject

// Channels 返回有 impersonator 的通道，按名字排序。
func (im Impersonators) Channels() []names.Channel {
	var out []names.Channel
	for ch, subjects := range im {
		if len(subjects) > 0 {
			out = append(out, ch)
		}
	}
	slices.Sort(out)
	return out
}

// DefaultHubImpersonators 返回 hub 角色的默认 impersonator：只有 console 通道的
// matr-platform/matr-hub-impersonator-console。MCP 一侧由部署参数追加（--hub-impersonators mcp=…）。
func DefaultHubImpersonators() Impersonators {
	return Impersonators{names.ChannelConsole: {serviceAccount(names.PlatformNamespace,
		names.ImpersonatorServiceAccount(names.SideHub, names.ChannelConsole))}}
}

// DefaultMemberImpersonators 返回成员角色的默认 impersonator：matr-system/matr-impersonator-console。
func DefaultMemberImpersonators() Impersonators {
	return Impersonators{names.ChannelConsole: {serviceAccount(names.SystemNamespace,
		names.ImpersonatorServiceAccount(names.SideMember, names.ChannelConsole))}}
}

// ParseImpersonators 解析部署参数 --hub-impersonators、--member-impersonators 的取值：每项
// <通道>=<命名空间>/<ServiceAccount 名>，通道是 console 或 mcp（决定 K-25）。重复的项只算一次。
func ParseImpersonators(values []string) (Impersonators, error) {
	out := Impersonators{}
	for _, v := range values {
		ch, ref, ok := strings.Cut(v, "=")
		if !ok {
			return nil, fmt.Errorf("impersonator %q: want <channel>=<namespace>/<name>", v)
		}
		c := names.Channel(ch)
		if c != names.ChannelConsole && c != names.ChannelMCP {
			return nil, fmt.Errorf("impersonator %q: unknown channel %q (want %s or %s)", v, ch, names.ChannelConsole, names.ChannelMCP)
		}
		ns, name, ok := strings.Cut(ref, "/")
		if !ok {
			return nil, fmt.Errorf("impersonator %q: want <channel>=<namespace>/<name>", v)
		}
		if errs := validation.IsDNS1123Label(ns); len(errs) > 0 {
			return nil, fmt.Errorf("impersonator %q: namespace: %s", v, strings.Join(errs, "; "))
		}
		if errs := validation.IsDNS1123Subdomain(name); len(errs) > 0 {
			return nil, fmt.Errorf("impersonator %q: name: %s", v, strings.Join(errs, "; "))
		}
		s := serviceAccount(ns, name)
		if !slices.Contains(out[c], s) {
			out[c] = append(out[c], s)
		}
	}
	for ch := range out {
		slices.SortFunc(out[ch], compareSubjects)
	}
	return out, nil
}

// Options 是编译的参数（tenancy 规格 §10、§14 的部署参数）。
type Options struct {
	// HubImpersonators 是 hub 角色 impersonator，hub 组清单分片绑定到它们。为空时 Hub 只算分片的内容，不出
	// 分片对象。
	HubImpersonators Impersonators
	// MaxShardNames 是单个分片的组名数上限（--group-shard-max-names，初值 1,000，RFC 0001 §10.3）。
	MaxShardNames int
	// MaxShardBytes 是单个分片 ClusterRole 的体积上限（初值 256 KiB，RFC 0001 §10.3）。
	MaxShardBytes int
	// GroupListBudget 是每个集群每个通道组清单的总名字数预算（--group-list-budget，初值 5,000）。
	GroupListBudget int32
	// RoleBindingBudget 是每个集群的 RoleBinding 预算（初值 20,000，RFC 0001 §10.3）。
	RoleBindingBudget int32
}

// 预算与分片的初值（RFC 0001 §10.3；tenancy 规格 §10、§14）。
const (
	DefaultMaxShardNames     = 1000
	DefaultMaxShardBytes     = 256 << 10
	DefaultGroupListBudget   = 5000
	DefaultRoleBindingBudget = 20000

	// minShardBytes 是 MaxShardBytes 的下限：至少要放得下一个最长的组名与对象本身。
	minShardBytes = 4 << 10
)

// DefaultOptions 返回初值。
func DefaultOptions() Options {
	return Options{
		HubImpersonators:  DefaultHubImpersonators(),
		MaxShardNames:     DefaultMaxShardNames,
		MaxShardBytes:     DefaultMaxShardBytes,
		GroupListBudget:   DefaultGroupListBudget,
		RoleBindingBudget: DefaultRoleBindingBudget,
	}
}

func (o Options) validate() error {
	var errs []error
	if o.MaxShardNames < 1 {
		errs = append(errs, fmt.Errorf("MaxShardNames must be positive, got %d", o.MaxShardNames))
	}
	if o.MaxShardBytes < minShardBytes {
		errs = append(errs, fmt.Errorf("MaxShardBytes must be at least %d, got %d", minShardBytes, o.MaxShardBytes))
	}
	if o.GroupListBudget < 1 || o.RoleBindingBudget < 1 {
		errs = append(errs, fmt.Errorf("budgets must be positive, got groups %d, role bindings %d", o.GroupListBudget, o.RoleBindingBudget))
	}
	for ch, subjects := range o.HubImpersonators {
		if ch != names.ChannelConsole && ch != names.ChannelMCP {
			errs = append(errs, fmt.Errorf("unknown impersonator channel %q", ch))
		}
		for _, s := range subjects {
			if s.Kind != rbacv1.ServiceAccountKind || s.Name == "" || s.Namespace == "" {
				errs = append(errs, fmt.Errorf("impersonator %+v of channel %s is not a ServiceAccount", s, ch))
			}
		}
	}
	return errors.Join(errs...)
}

func serviceAccount(ns, name string) rbacv1.Subject {
	return rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: ns, Name: name}
}

// compareSubjects 按（种类, 命名空间, 名字, API 组）逐个字段比较：拼成一个串再比会让含分隔符的不同主体
// 比较相等，排序就不再确定。
func compareSubjects(a, b rbacv1.Subject) int {
	return cmp.Or(strings.Compare(a.Kind, b.Kind), strings.Compare(a.Namespace, b.Namespace),
		strings.Compare(a.Name, b.Name), strings.Compare(a.APIGroup, b.APIGroup))
}
