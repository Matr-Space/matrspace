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

package sign

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"regexp"

	"github.com/secure-systems-lab/go-securesystemslib/encrypted"
	protocommon "github.com/sigstore/protobuf-specs/gen/pb-go/common/v1"
	sigstoresign "github.com/sigstore/sigstore-go/pkg/sign"

	"matrspace.com/matrspace/internal/supplychain/trust"
)

// PEM 块类型。加密私钥沿用 cosign 的格式（scrypt 派生密钥 + NaCl secretbox，go-securesystemslib 的
// encrypted 包），所以同一个钥匙文件在 Go 签名器不可用时可以直接交给 cosign（决定 SC-1、SC-2 的退路）。
const (
	PEMTypeEncryptedSigstore = "ENCRYPTED SIGSTORE PRIVATE KEY"
	// PEMTypeEncryptedCosign 是 cosign 旧版本写的类型，读的时候同样接受。
	PEMTypeEncryptedCosign = "ENCRYPTED COSIGN PRIVATE KEY"
	// PEMTypePKCS8 是不加密的 PKCS#8 私钥，只用于开发与测试的临时钥匙。
	PEMTypePKCS8     = "PRIVATE KEY"
	PEMTypePublicKey = "PUBLIC KEY"
)

var keyIDRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// Keypair 是一把 ECDSA P-256 签名私钥，实现 sigstore-go 的 sign.Keypair。钥匙提示是 SPKI 的 SHA-256
// （base64），与验证 10 原型相同；验签一方不按提示选钥匙。
type Keypair struct {
	priv *ecdsa.PrivateKey
	hint []byte
}

var _ sigstoresign.Keypair = (*Keypair)(nil)

// NewKeypair 包装一把 ECDSA P-256 私钥。
func NewKeypair(priv crypto.Signer) (*Keypair, error) {
	ec, ok := priv.(*ecdsa.PrivateKey)
	if !ok || ec.Curve != elliptic.P256() {
		return nil, fmt.Errorf("sign: signing keys must be ECDSA P-256, got %T", priv)
	}
	der, err := x509.MarshalPKIXPublicKey(&ec.PublicKey)
	if err != nil {
		return nil, err
	}
	h := sha256.Sum256(der)
	return &Keypair{priv: ec, hint: []byte(base64.StdEncoding.EncodeToString(h[:]))}, nil
}

// LoadKey 读取钥匙文件：cosign 格式的加密私钥（ENCRYPTED SIGSTORE PRIVATE KEY），或不加密的 PKCS#8
// （只用于开发；正式钥匙一律加密保存，实现规格 supplychain §3.2）。
func LoadKey(path string, passphrase []byte) (*Keypair, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("sign: read key: %w", err)
	}
	return ParseKey(b, passphrase)
}

// ParseKey 解析 LoadKey 接受的两种 PEM。
func ParseKey(pemBytes, passphrase []byte) (*Keypair, error) {
	blk, rest := pem.Decode(pemBytes)
	if blk == nil {
		return nil, errors.New("sign: no PEM block in key")
	}
	if extra, _ := pem.Decode(rest); extra != nil {
		return nil, errors.New("sign: more than one PEM block in key")
	}
	switch blk.Type {
	case PEMTypeEncryptedSigstore, PEMTypeEncryptedCosign:
		der, err := encrypted.Decrypt(blk.Bytes, passphrase)
		if err != nil {
			return nil, fmt.Errorf("sign: decrypt key (wrong passphrase?): %w", err)
		}
		return parsePKCS8(der)
	case PEMTypePKCS8:
		return parsePKCS8(blk.Bytes)
	}
	return nil, fmt.Errorf("sign: unsupported PEM block %q (want %q or %q)", blk.Type, PEMTypeEncryptedSigstore, PEMTypePKCS8)
}

func parsePKCS8(der []byte) (*Keypair, error) {
	k, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, fmt.Errorf("sign: parse PKCS#8 key: %w", err)
	}
	s, ok := k.(crypto.Signer)
	if !ok {
		return nil, fmt.Errorf("sign: %T is not a signing key", k)
	}
	return NewKeypair(s)
}

// GenerateKey 生成一把 ECDSA P-256 钥匙：私钥是 cosign 格式的加密 PEM，公钥是 PEM（PUBLIC KEY），
// fingerprint 是 sha256:<SPKI 的 SHA-256>。id 是钥匙标识（如 matrspace-release-2026），只做格式校验，
// 由调用方用作文件名。passphrase 为空时同样加密（与 cosign 的空口令一致），只适合开发用的临时钥匙。
func GenerateKey(id string, passphrase []byte) (privPEM, pubPEM []byte, fingerprint string, err error) {
	if !keyIDRE.MatchString(id) {
		return nil, nil, "", fmt.Errorf("sign: invalid key id %q (lowercase letters, digits and '-')", id)
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, "", err
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, nil, "", err
	}
	enc, err := encrypted.Encrypt(der, passphrase)
	if err != nil {
		return nil, nil, "", fmt.Errorf("sign: encrypt key: %w", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return nil, nil, "", err
	}
	fingerprint, err = trust.Fingerprint(&priv.PublicKey)
	if err != nil {
		return nil, nil, "", err
	}
	return pem.EncodeToMemory(&pem.Block{Type: PEMTypeEncryptedSigstore, Bytes: enc}),
		pem.EncodeToMemory(&pem.Block{Type: PEMTypePublicKey, Bytes: pubDER}),
		fingerprint, nil
}

// Public 返回公钥。
func (k *Keypair) Public() crypto.PublicKey { return &k.priv.PublicKey }

// Fingerprint 返回公钥的指纹 sha256:<hex>。
func (k *Keypair) Fingerprint() (string, error) { return trust.Fingerprint(&k.priv.PublicKey) }

// PublicKeyPEM 返回公钥的 PEM。
func (k *Keypair) PublicKeyPEM() ([]byte, error) {
	der, err := x509.MarshalPKIXPublicKey(&k.priv.PublicKey)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: PEMTypePublicKey, Bytes: der}), nil
}

// GetHashAlgorithm 实现 sigstore-go 的 sign.Keypair。
func (k *Keypair) GetHashAlgorithm() protocommon.HashAlgorithm {
	return protocommon.HashAlgorithm_SHA2_256
}

// GetSigningAlgorithm 实现 sigstore-go 的 sign.Keypair。
func (k *Keypair) GetSigningAlgorithm() protocommon.PublicKeyDetails {
	return protocommon.PublicKeyDetails_PKIX_ECDSA_P256_SHA_256
}

// GetHint 实现 sigstore-go 的 sign.Keypair。
func (k *Keypair) GetHint() []byte { return k.hint }

// GetKeyAlgorithm 实现 sigstore-go 的 sign.Keypair。
func (k *Keypair) GetKeyAlgorithm() string { return "ECDSA" }

// GetPublicKey 实现 sigstore-go 的 sign.Keypair。
func (k *Keypair) GetPublicKey() crypto.PublicKey { return &k.priv.PublicKey }

// GetPublicKeyPem 实现 sigstore-go 的 sign.Keypair。
func (k *Keypair) GetPublicKeyPem() (string, error) {
	b, err := k.PublicKeyPEM()
	return string(b), err
}

// SignData 对 data 的 SHA-256 做 ECDSA 签名（ASN.1 DER），返回签名与摘要；实现 sigstore-go 的 sign.Keypair。
// 签名格式与 openssl dgst -sha256 -sign 相同，所以文件签名的 .sig 可以直接用 openssl 校验。
func (k *Keypair) SignData(_ context.Context, data []byte) ([]byte, []byte, error) {
	h := sha256.Sum256(data)
	sig, err := ecdsa.SignASN1(rand.Reader, k.priv, h[:])
	return sig, h[:], err
}
