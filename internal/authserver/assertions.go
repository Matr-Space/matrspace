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
	"strings"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/gateway/identity"
	"matrspace.com/matrspace/internal/requestid"
)

// ClusterAssertions 实现 AssertionIssuer：由已认证的主体（硬约束 2）与解析出的集群 ID（硬约束 3）
// 构造声明，交给 assertion.Issuer 签名。网关的其他代码不直接调用后者。
type ClusterAssertions struct {
	// Issuer 是平台签发方：hub 的对外入口地址。
	Issuer string
	// Signer 是断言签名器（assertion 用途的密钥）。
	Signer assertion.Issuer
}

var _ AssertionIssuer = (*ClusterAssertions)(nil)

// IssueClusterAssertion 为一个下游请求签一枚断言；jti 取 <入口请求 ID>.<序号>，同时用作 Audit-ID。
//
// TODO(RFC 0001 §6.6、§10.4)：组按目标集群裁剪与体积上限。v0.3.0-alpha.1 只有内置全局角色的组，
// 不需要裁剪。
func (a *ClusterAssertions) IssueClusterAssertion(ctx context.Context, subject *identity.Identity, audience assertion.ClusterID, binding assertion.RequestBinding) (assertion.Signed, error) {
	if subject == nil {
		return assertion.Signed{}, errors.New("no authenticated subject")
	}
	if audience == "" {
		return assertion.Signed{}, errors.New("no resolved cluster")
	}
	if !strings.HasPrefix(subject.Name(), assertion.Prefix) {
		return assertion.Signed{}, errors.New("subject is not a platform principal")
	}
	for _, g := range subject.Groups() {
		if !strings.HasPrefix(g, assertion.Prefix) {
			return assertion.Signed{}, errors.New("subject has a non-platform group")
		}
	}
	rid, jti := requestid.Next(ctx)
	return a.Signer.Issue(ctx, assertion.Claims{
		Issuer:      a.Issuer,
		Audience:    assertion.Audience(audience),
		Subject:     subject.Name(),
		UID:         subject.UID(),
		Groups:      subject.Groups(),
		Channel:     subject.Channel(),
		Credential:  subject.Credential(),
		ID:          jti,
		RequestID:   rid,
		RequestHash: binding.Hash(),
	})
}
