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

package component

import (
	"context"
	"errors"
	"fmt"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"matrspace.com/matrspace/internal/agent/trust"
	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/sigverify"
)

// Verifier 核对 chart 制品的签名（RFC 0002 §7.3 本地验签）。成员集群上一律要求有效签名（决定 X3-D4）；
// hub 这个集群上不验签，引擎的 Verifier 为 nil（RFC 0003 §5.12 第 5 条）。
type Verifier interface {
	// Verify 核对端点 ep 的仓库 repo 里的 subject（chart manifest）是否带着受信签名者为 Bundle bundle 签的
	// 有效签名。失败时错误包着 sigverify.ErrSignatureUnavailable（找不到签名）或
	// sigverify.ErrSignatureInvalid（签名不对、本集群没有覆盖 bundle 的签名者、信任根没有配置或写错），
	// sigverify.Reason 给出条件原因；不带这两种的是传输错误（仓库或 apiserver 不可达），应当重试，
	// 不能当作签名无效。
	Verify(ctx context.Context, ep oci.Endpoint, repo string, subject ocispec.Descriptor, bundle string) error
}

// NewTrustVerifier 返回按本集群 matr-trust 验签的 Verifier。load 每次验签都调用一次（通常是
// trust.Load 加上 agent 的客户端），管理员用 matrctl 改了信任根，下一次验签就按新的来，不必重启 agent。
func NewTrustVerifier(load func(ctx context.Context) (*trust.File, error)) Verifier {
	return trustVerifier{load: load}
}

type trustVerifier struct {
	load func(ctx context.Context) (*trust.File, error)
}

// Verify 实现 Verifier。签名的发现与核对全部交给 sigverify（平台唯一的验签代码，RFC 0003 §4.4）：
// Referrers API 与回退标签两条路都读；只认 cosign/sign/v1 谓词的 DSSE 声明；只认公钥型签名。
//
// 时间策略取 NoObserverTimestamps（RFC 0003 §4.5“只核对密码学上有效，不读本地时钟”）：matr-trust 的
// 钥匙本来就不带有效期，这样取是为了将来带了也不让成员集群的时钟决定能不能装。
func (v trustVerifier) Verify(ctx context.Context, ep oci.Endpoint, repo string, subject ocispec.Descriptor, bundle string) error {
	f, err := v.load(ctx)
	switch {
	case errors.Is(err, trust.ErrNotConfigured), errors.Is(err, trust.ErrInvalid):
		// 信任根没有或写错时，本集群的每个 Component 都报 SignatureInvalid，消息里写明是信任根的问题
		// （实现规格 components §9.1），直到管理员改正。
		return fmt.Errorf("%w for %s: %w", sigverify.ErrSignatureInvalid, subject.Digest, err)
	case err != nil:
		return fmt.Errorf("component: load %s: %w", trust.SecretName, err)
	}
	m, err := f.Material(bundle)
	if err != nil {
		return fmt.Errorf("%w for %s: %w", sigverify.ErrSignatureInvalid, subject.Digest, err)
	}
	if _, err := sigverify.VerifySubject(ctx, ep, repo, subject, m, sigverify.Options{Time: sigverify.NoObserverTimestamps}); err != nil {
		return err
	}
	return nil
}
