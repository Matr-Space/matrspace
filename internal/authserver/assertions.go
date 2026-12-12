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

package authserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/assertion/jws"
	"matrspace.com/matrspace/internal/authz/expand"
	"matrspace.com/matrspace/internal/gateway/identity"
	"matrspace.com/matrspace/internal/requestid"
)

// ClusterAssertions 实现 AssertionIssuer：由已认证的主体与它按目标裁剪的组（硬约束 2）、解析出的集群
// ID（硬约束 3）构造声明，交给 assertion.Issuer 签名。网关的其他代码不直接调用后者。
type ClusterAssertions struct {
	// Issuer 是平台签发方：hub 的对外入口地址。
	Issuer string
	// Signer 是断言签名器（assertion 用途的密钥，jws.Issuer）。
	Signer assertion.Issuer
	// MaxBytes 是签出的断言（Matr-Assertion 头的值）的字节上限，即 --assertion-max-bytes；为 0 时取
	// assertion.DefaultMaxBytes。
	MaxBytes int
}

var _ AssertionIssuer = (*ClusterAssertions)(nil)

// IssueClusterAssertion 为一个下游请求签一枚断言；jti 取 <入口请求 ID>.<序号>，同时用作 Audit-ID。
// 签名之前按 agent 的规则（jws.CheckClaimValues）自检一遍：agent 必然拒绝的断言不签。
func (a *ClusterAssertions) IssueClusterAssertion(ctx context.Context, subject *identity.Identity, groups expand.TargetGroups,
	audience assertion.ClusterID, binding assertion.RequestBinding, o IssueOptions) (assertion.Signed, error) {
	if subject == nil {
		return assertion.Signed{}, errors.New("no authenticated subject")
	}
	if !groups.Of(subject) {
		return assertion.Signed{}, errors.New("groups were not computed for this subject")
	}
	if audience == "" {
		return assertion.Signed{}, errors.New("no resolved cluster")
	}
	// 组按目标裁剪时，目标必须正是这个集群的成员路径：为 hub 命名空间或别的集群裁剪的组不签给它
	// （硬约束 3，租户规格 §11.4）。
	if !groups.ForCluster(audience) {
		return assertion.Signed{}, fmt.Errorf("groups were trimmed for %+v, not for cluster %q", groups.Target(), audience)
	}
	scope, err := scopeOf(subject)
	if err != nil {
		return assertion.Signed{}, err
	}
	if (subject.Channel() == assertion.ChannelMCP) != (o.MCP != nil) {
		return assertion.Signed{}, fmt.Errorf("mcp claims are required exactly on the mcp channel (channel %q)", subject.Channel())
	}
	cmax, err := maxConnectionAgeSeconds(o.MaxConnectionAge)
	if err != nil {
		return assertion.Signed{}, err
	}
	rid, jti, err := downstreamIDs(ctx, o)
	if err != nil {
		return assertion.Signed{}, err
	}
	var mcp *assertion.MCPClaims
	if o.MCP != nil {
		if err := checkMCPClient(subject, o.MCP.Client); err != nil {
			return assertion.Signed{}, err
		}
		m := *o.MCP
		mcp = &m
	}
	claims := assertion.Claims{
		Issuer:           a.Issuer,
		Audience:         assertion.Audience(audience),
		Subject:          subject.Name(),
		UID:              subject.UID(),
		Groups:           groups.Groups(),
		Channel:          subject.Channel(),
		Credential:       subject.Credential(),
		Scope:            scope,
		ID:               jti,
		RequestID:        rid,
		RequestHash:      binding.Hash(),
		MaxConnectionAge: cmax,
		MCP:              mcp,
	}
	if err := jws.CheckClaimValues(&claims); err != nil {
		return assertion.Signed{}, err
	}
	signed, err := a.Signer.Issue(ctx, claims)
	if err != nil {
		return assertion.Signed{}, err
	}
	limit := a.MaxBytes
	if limit <= 0 {
		limit = assertion.DefaultMaxBytes
	}
	if len(signed.Token) > limit {
		return assertion.Signed{}, &AssertionTooLargeError{Groups: len(claims.Groups), Bytes: len(signed.Token), Limit: limit}
	}
	return signed, nil
}

// checkMCPClient 核对 mcp 声明的客户端与已认证主体的附加信息 ExtraMCPClient（认证器取自令牌的
// client_id，MCP 规格 11.3）一致：hub 路径读后者、成员路径读断言，两边报的 mcp-client 必须相同（MCP
// 规格 13.7）；身份字段只来自已认证的上下文（硬约束 2），传输层传错了就不签。主体没有这项附加信息时
// 不核对。
func checkMCPClient(subject *identity.Identity, client string) error {
	v, ok := subject.Extra()[assertion.ExtraMCPClient]
	if !ok {
		return nil
	}
	if len(v) != 1 || v[0] != client {
		return fmt.Errorf("mcp client %q does not match the authenticated client %q", client, v)
	}
	return nil
}

// scopeOf 取主体附加信息里的 scope（个人访问令牌、平台服务账号与 mcp 通道的令牌由认证器写入）。至多
// 一个取值。
func scopeOf(subject *identity.Identity) (string, error) {
	v := subject.Extra()[assertion.ExtraScope]
	switch len(v) {
	case 0:
		return "", nil
	case 1:
		return v[0], nil
	default:
		return "", fmt.Errorf("subject has %d scope values", len(v))
	}
}

// maxConnectionAgeSeconds 把长连接的最长寿命换成 cmax 的秒数（向上取整）；超过上限即报错，签发方
// 不签 agent 必然拒绝的值（长连接规格 W6）。
func maxConnectionAgeSeconds(d time.Duration) (int64, error) {
	if d < 0 || d > assertion.MaxConnectionAgeLimit {
		return 0, fmt.Errorf("max connection age %s out of range (0, %s]", d, assertion.MaxConnectionAgeLimit)
	}
	return int64((d + time.Second - 1) / time.Second), nil
}

// downstreamIDs 取入口请求 ID 与下游请求 ID：调用方给了就用（下游 ID 必须是 <入口 ID>.<序号>），
// 没给就从 ctx 取下一个序号。
func downstreamIDs(ctx context.Context, o IssueOptions) (rid, jti string, err error) {
	switch {
	case o.RequestID == "" && o.DownstreamID == "":
		rid, jti = requestid.Next(ctx)
		return rid, jti, nil
	case o.RequestID == "" || o.DownstreamID == "":
		return "", "", errors.New("request ID and downstream ID must be given together")
	case !strings.HasPrefix(o.DownstreamID, o.RequestID+".") || len(o.DownstreamID) == len(o.RequestID)+1:
		return "", "", fmt.Errorf("downstream ID %q is not <request ID>.<n> of %q", o.DownstreamID, o.RequestID)
	}
	return o.RequestID, o.DownstreamID, nil
}
