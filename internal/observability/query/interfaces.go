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

package query

import (
	"context"
	"errors"
	"time"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/gateway/identity"
)

// Authorizer 判定调用者能不能读一个集群的指标。实现是 internal/observability/access（X2.5）：在 hub 上
// 对 matr-cluster-<集群名> 里的 observability.matrspace.com/metrics 做 get 的 SubjectAccessReview（经
// K-16 的 selfsar，组按目标裁剪），允许与拒绝都缓存 10 秒（RFC 0001 §11.3、§11.4 第 6 点）。
//
// 集群不存在时也必须照常判定（不能因为集群不存在就提前返回），处理器靠它不向无权的调用者透露集群
// 是否存在。返回错误时处理器按失败即关回 503（obs §4.6）。
type Authorizer interface {
	Allowed(ctx context.Context, id *identity.Identity, clusterName string) (bool, error)
}

// Cluster 是解析出的集群。它是本包自己的适配类型（计划 §12.1 XK14）：组装代码从网关过滤器链解析出的
// 集群（P2.8 的 clusterctx.Resolved）转换过来。
type Cluster struct {
	// Name 是集群名，只作展示与审计。
	Name string
	// ID 是不可变集群 ID（RFC 0002 §4.1），查询只按它过滤（决定 OB-9）。不能为空。
	ID assertion.ClusterID
}

// 集群解析的错误。ClusterResolver 的实现用它们（或包着它们的错误）报告集群的状态；别的错误按“集群
// 解析暂时不可用”处理（503）。
var (
	// ErrClusterNotFound：没有这个名字的平台 Cluster。
	ErrClusterNotFound = errors.New("cluster not found")
	// ErrClusterIDConflict：另一个 Cluster 声明了同一个集群 ID（Cluster 的 ClusterIDConflict 条件）。
	// 这时按 ID 过滤的序列可能来自任何一个，处理器回 409，不查询。
	ErrClusterIDConflict = errors.New("cluster ID conflict")
	// ErrClusterNotReady：集群还没有分配 ID，或正在删除。与 /clusters、/query 的闸门一致（计划 §3.3
	// 第 2 步），处理器回 503 带 Retry-After。
	ErrClusterNotReady = errors.New("cluster is not ready")
)

// ClusterResolver 把集群名解析成不可变 ID。实现是网关的集群缓存之上的适配器（X2.5）。处理器在一次
// 请求里调用它三次（访问检查前、访问检查后、后端返回后），所以它应当只读缓存、不访问 apiserver。
type ClusterResolver interface {
	Resolve(ctx context.Context, name string) (Cluster, error)
}

// CredentialScope 是个人访问令牌的范围限制（租户规格 §12.4）。限于 cluster:<另一个集群> 或
// workspace:<企业空间> 的令牌返回 false；会话、oidc 访问令牌与不受限的令牌返回 true。阶段一所有
// 范围（read、write、admin）都至少是 read，不另判操作范围（决定 OB-4）。
type CredentialScope interface {
	AllowsCluster(id *identity.Identity, clusterName string) bool
}

// Backend 是指标后端（internal/observability/backend.Client，X2.1）。expr 是已渲染的固定查询，clusterID
// 是已授权的集群 ID，后端客户端另以 extra_label=cluster_id=<ID> 再过滤一层。
//
// 结果用本包的 Result 表示；组装代码把后端客户端的结果类型逐字段转换过来（结构相同），本包因此
// 不依赖后端客户端的包。
//
// 错误的约定（处理器只按 errors.Is 区分三类，错误原文只进日志）：
//   - 超时：包着 context.DeadlineExceeded，回 504；
//   - 后端的响应解析不了或不合预期（JSON 不合法、status 不是 success、结果类型不支持、响应超长）：
//     包着 ErrBadResponse，回 502，不带 Retry-After——同样的查询重试多半还是同样的响应。适配器把
//     后端客户端的 backend.ErrBadResponse 与 backend.ErrResponseTooLarge 包成它；
//   - 其他（连不上、凭据不可用、后端回了错误状态）：按后端暂时不可用处理，回 503 带 Retry-After。
type Backend interface {
	QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration, clusterID string) (*Result, error)
	Query(ctx context.Context, expr string, at time.Time, clusterID string) (*Result, error)
}

// ErrBadResponse 表示后端的响应解析不了或不合预期，处理器回 502（RFC 0001 §5.5 第 3 点“解析失败返回
// 502”）。Backend 的实现用它（或包着它的错误）报告；处理器自己核对 Result 时发现的问题（类型与查询
// 类别不符、数值解析不了）也包着它。
var ErrBadResponse = errors.New("unexpected metrics backend response")

// 后端结果的类型（Prometheus 查询 API 的 resultType）。
const (
	ResultMatrix = "matrix"
	ResultVector = "vector"
	ResultScalar = "scalar"
)

// Result 是后端一次查询的结果，已按类型解码。
type Result struct {
	// Type 是 ResultMatrix、ResultVector 或 ResultScalar。scalar 表示为一条没有标签、只有一个点的
	// 序列。
	Type string
	// Series 是结果序列，顺序同后端。
	Series []Series
	// Warnings 是后端给的警告。
	Warnings []string
}

// Series 是一条序列。Metric 是后端返回的全部标签；处理器只挑目录列出的标签往外给。
type Series struct {
	Metric map[string]string
	Points []Point
}

// Point 是一个点。
type Point struct {
	// TimestampMillis 是 Unix 毫秒。
	TimestampMillis int64
	// Value 是后端给的数值文本（含 NaN、+Inf、-Inf）；处理器解析后重新格式化。
	Value string
}
