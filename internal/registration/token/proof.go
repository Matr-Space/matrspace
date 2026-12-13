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

package token

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
)

// 续期的持有证明（RFC 0002 §4.4 第 2、4 步；多集群规格 MC-05“Renewal”）。agent 用当前证书的私钥签，注册控制器用
// 身份 Secret 里记的公钥验；网关只转交，伪造不了，所以失守的网关续不出任何集群的证书（RFC 0002 §5.7）。它与令牌
// 一样是 agent 与注册控制器之间的线格式，放在这里供两侧共用。
//
// 消息是 "matr-renew\n" + hex(sha256(CSR 的 DER)) + "\n" + Enrollment 名；签名是对消息 SHA-256 摘要的 ASN.1
// ECDSA 签名，标准 base64（带填充）写进 Enrollment 的 spec.proof。消息带着 CSR 摘要与 Enrollment 名：证明换不到
// 别的 CSR 上，也挪不到别的 Enrollment 上。

// proofContext 是消息的第一行，把这种签名与平台里别的 ECDSA 签名（入网轮询签名等）区分开。
const proofContext = "matr-renew"

// MaxProofLength 是 spec.proof 的长度上限（与 Enrollment CRD 的校验一致）。
const MaxProofLength = 1024

// ProofMessage 返回持有证明签名的消息。
func ProofMessage(csrDER []byte, enrollment string) []byte {
	sum := sha256.Sum256(csrDER)
	return []byte(proofContext + "\n" + hex.EncodeToString(sum[:]) + "\n" + enrollment)
}

// SignProof 用 key（agent 当前证书的私钥，ECDSA P-256）为 CSR 与 Enrollment 名签持有证明，返回 spec.proof 的值。
func SignProof(key crypto.Signer, csrDER []byte, enrollment string) (string, error) {
	pub, ok := key.Public().(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return "", errors.New("proof key must be ECDSA P-256")
	}
	digest := sha256.Sum256(ProofMessage(csrDER, enrollment))
	sig, err := key.Sign(rand.Reader, digest[:], crypto.SHA256)
	if err != nil {
		return "", fmt.Errorf("sign renewal proof: %w", err)
	}
	return base64.StdEncoding.EncodeToString(sig), nil
}

// ErrProofInvalid 是证明验不过的错误。
var ErrProofInvalid = errors.New("renewal proof does not verify")

// VerifyProof 用公钥 pub 验证 spec.proof 的值 proof。只接受 P-256 公钥、规范的标准 base64 与 ASN.1 签名。
func VerifyProof(pub *ecdsa.PublicKey, csrDER []byte, enrollment, proof string) error {
	if pub == nil || pub.Curve != elliptic.P256() {
		return errors.New("proof public key must be ECDSA P-256")
	}
	if len(proof) == 0 || len(proof) > MaxProofLength {
		return fmt.Errorf("%w: proof must be 1-%d characters", ErrProofInvalid, MaxProofLength)
	}
	sig, err := base64.StdEncoding.Strict().DecodeString(proof)
	if err != nil {
		return fmt.Errorf("%w: proof is not canonical base64", ErrProofInvalid)
	}
	digest := sha256.Sum256(ProofMessage(csrDER, enrollment))
	if !ecdsa.VerifyASN1(pub, digest[:], sig) {
		return ErrProofInvalid
	}
	return nil
}
