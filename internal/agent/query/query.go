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

// Package query 是 agent 的查询下推：基于常驻 informer 缓存完成分页、排序、过滤，并以断言里的
// 身份向本集群 apiserver 做访问检查（硬约束 4）。agent 端点上的路径是 /query/v1/...
// （RFC 0002 §9.5、§10.3）。
//
// 设计依据：总体设计 3.4 第 3 步、4.1“查询下推”与硬约束第 4 条；RFC 0001 §5.4（/query 的访问检查）、
// §11.2；RFC 0002 §10（查询下推：§10.1 常驻缓存的资源清单、§10.2 清单外的类型、§10.3 查询协议、
// §10.5 访问检查、§10.6 审计）。
//
// 单集群模式下这部分在网关进程里运行（RFC 0002 §13.1），所以网关也引用本包的接口。
package query

import (
	"context"
	"net/http"

	"k8s.io/apiserver/pkg/authorization/authorizer"
)

// Name 是本模块的名字。
const Name = "query"

// AccessChecker 是 /query 的访问检查（硬约束 4）。
//
// 规则（RFC 0001 §5.4）：以断言里的用户、组与附加信息，针对数据所在的同一个集群，按（动词、
// API 组、资源、子资源、命名空间、名字）逐项向本集群 apiserver 检查；带选择器的请求把选择器一并
// 带上。只凭资源名或选择器获得权限的用户得到“回落”，改走 /clusters。同一用户的同一读请求走
// /query 与走 /clusters，允许或拒绝的结果必须一致。
//
// 签名对照 k8s.io/apiserver 的 authorizer.Authorizer，两侧用同一个版本的 RequestInfo 与属性
// （RFC 0001 §4.3）。
type AccessChecker interface {
	// Check 返回一项检查的裁决与原因。attrs.GetUser() 必须来自已验证的断言。
	Check(ctx context.Context, attrs authorizer.Attributes) (decision authorizer.Decision, reason string, err error)
}

// Cache 是常驻缓存的资源清单（RFC 0002 §10.1）。清单即 agent 读权限的范围，Secret 不进缓存。
type Cache interface {
	// Synced 报告清单内的全部类型是否已完成首次同步。
	Synced() bool
}

// Module 是查询模块：维护常驻缓存，并提供 /query/v1/... 的处理器。
type Module interface {
	// Name 返回模块名。
	Name() string
	// Start 维护缓存，直到 ctx 取消。
	Start(ctx context.Context) error
	// Handler 返回 agent 端点上 /query/v1/... 的处理器。
	Handler() http.Handler
}

// Noop 是空实现：没有缓存，处理器一律返回 501。
type Noop struct{}

var _ Module = Noop{}

// Name 实现 Module。
func (Noop) Name() string { return Name }

// Start 实现 Module。
//
// TODO(RFC 0002 §10.1)：为清单内的 23 种资源常驻 informer 缓存并做投影，按 RFC 定稿文本实现。
func (Noop) Start(ctx context.Context) error {
	<-ctx.Done()
	return nil
}

// Handler 实现 Module。
//
// TODO(RFC 0002 §10.3、§10.5、§10.6)：查询协议、访问检查（AccessChecker）与每次查询的审计，按 RFC
// 定稿文本实现。
func (Noop) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "not implemented: query pushdown (RFC 0002 §10)", http.StatusNotImplemented)
	})
}
