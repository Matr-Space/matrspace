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
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"matrspace.com/matrspace/internal/assertion/jws"
	"matrspace.com/matrspace/internal/rbac/names"
)

// KeysNamespace 是签名密钥所在的命名空间（RFC 0001 §7.2；名字取自 internal/rbac/names）。
const KeysNamespace = names.KeysNamespace

// 密钥 Secret 的名字、键、标签与注解。每种用途一个 Secret（RFC 0001 §7.2）：key 是密钥材料（对称用途
// 是 32 字节随机数，非对称用途是 P-256 私钥的 PKCS#8 DER），kid 是密钥标识。
const (
	sessionKeySecret   = "matr-key-session"
	assertionKeySecret = "matr-key-assertion"
	oidcKeySecret      = "matr-key-oidc"
	authStateKeySecret = "matr-key-authstate"
	authCodeKeySecret  = "matr-key-authcode"

	keyDataKey = "key"
	kidDataKey = "kid"
	// keyUseLabel 标出密钥的用途。
	keyUseLabel = "matrspace.com/key-use"
	// keyGeneratedAnnotation 是这把密钥生成的时间（RFC 3339）：非对称用途公钥集的版本取它（决定 K-2），
	// 替换旧格式的密钥时随之更新（Secret 的创建时间不变）。
	keyGeneratedAnnotation = "matrspace.com/key-generated"

	symmetricKeySize = 32
)

// Keyring 是网关用到的五种密钥（RFC 0001 §7.1）：session（认证加密会话 cookie）、assertion（ES256，签
// 集群断言，决定 K-2）、oidc（ES256，签访问令牌，MCP 规格 §7）、authstate（认证加密刷新令牌）、
// authcode（授权码的 HMAC 全局密钥）。
//
// v0.3.0 网关只跑一个副本，每种用途首次启动时生成并存进 matr-keys，之后只读，不轮换（决定 R-4）；
// 环里只有一把密钥。
//
// TODO(RFC 0001 §7.2、§7.4)：多副本共享、密钥管理器选主、待用期与轮换（跟进项第 2 条，决定 K-68 推到
// v0.6）；其余用途（direct、ext、handle、reauth）随各自的功能补上。
type Keyring struct {
	Session   SymmetricRing
	Assertion SigningRing
	OIDC      SigningRing
	AuthState SymmetricRing
	AuthCode  SymmetricRing
}

// KeyIDs 返回各用途在用密钥的标识，供启动日志使用（标识不是密钥材料，可以打印）。
func (k *Keyring) KeyIDs() map[string]string {
	out := map[string]string{}
	for use, r := range map[KeyUse]SymmetricRing{KeyUseSession: k.Session, KeyUseAuthState: k.AuthState, KeyUseAuthCode: k.AuthCode} {
		if r != nil {
			if _, kid, err := r.Active(); err == nil {
				out[string(use)] = kid
			}
		}
	}
	for use, r := range map[KeyUse]SigningRing{KeyUseAssertion: k.Assertion, KeyUseOIDC: k.OIDC} {
		if r != nil {
			if _, kid, err := r.Active(); err == nil {
				out[string(use)] = kid
			}
		}
	}
	return out
}

// LoadOrCreateKeyring 读取 matr-keys 里的五把密钥，没有就生成并创建；并发创建时以先写入者为准。
// 非对称用途的 Secret 里若不是 P-256 的 PKCS#8 私钥（例如 v0.3.0-alpha.1 的 Ed25519 断言密钥），换成
// 新生成的 P-256 密钥（决定 K-2）：签名密钥丢了重新生成即可（RFC 0001 §7.3），旧密钥签的断言 30 秒后
// 本来就过期。
func LoadOrCreateKeyring(ctx context.Context, c client.Client, log logr.Logger) (*Keyring, error) {
	k := &Keyring{}
	for _, s := range []struct {
		name string
		use  KeyUse
		ring *SymmetricRing
	}{
		{sessionKeySecret, KeyUseSession, &k.Session},
		{authStateKeySecret, KeyUseAuthState, &k.AuthState},
		{authCodeKeySecret, KeyUseAuthCode, &k.AuthCode},
	} {
		r, err := loadSymmetric(ctx, c, s.name, s.use)
		if err != nil {
			return nil, err
		}
		*s.ring = r
	}
	for _, s := range []struct {
		name string
		use  KeyUse
		ring *SigningRing
	}{
		{assertionKeySecret, KeyUseAssertion, &k.Assertion},
		{oidcKeySecret, KeyUseOIDC, &k.OIDC},
	} {
		r, err := loadSigning(ctx, c, s.name, s.use, log)
		if err != nil {
			return nil, err
		}
		*s.ring = r
	}
	return k, nil
}

func loadSymmetric(ctx context.Context, c client.Client, name string, use KeyUse) (*StaticSymmetricRing, error) {
	s, err := getOrCreate(ctx, c, name, use, func() (map[string][]byte, error) { return newSymmetricKey(use) })
	if err != nil {
		return nil, err
	}
	key, kid := s.Data[keyDataKey], string(s.Data[kidDataKey])
	if len(key) != symmetricKeySize || kid == "" {
		return nil, fmt.Errorf("key secret %s/%s is malformed", KeysNamespace, name)
	}
	return &StaticSymmetricRing{KeyID: kid, Key: key}, nil
}

func loadSigning(ctx context.Context, c client.Client, name string, use KeyUse, log logr.Logger) (*StaticSigningRing, error) {
	// 替换时与别的写入者冲突（单副本下只在重启交叠时发生）就重读再判断，至多几次。
	for range 3 {
		s, err := getOrCreate(ctx, c, name, use, func() (map[string][]byte, error) { return newSigningKey(use) })
		if err != nil {
			return nil, err
		}
		r, perr := parseSigningKey(s, use)
		if perr == nil {
			return r, nil
		}
		log.Info("replacing a signing key that is not an ECDSA P-256 key", "secret", KeysNamespace+"/"+name, "use", use, "reason", perr.Error())
		data, err := newSigningKey(use)
		if err != nil {
			return nil, err
		}
		s.Data = data
		setGenerated(s, time.Now())
		if err := c.Update(ctx, s); err != nil {
			if apierrors.IsConflict(err) {
				continue
			}
			return nil, fmt.Errorf("replace key secret %s/%s: %w", KeysNamespace, name, err)
		}
	}
	return nil, fmt.Errorf("key secret %s/%s keeps changing", KeysNamespace, name)
}

// getOrCreate 读一把密钥的 Secret，不存在就用 generate 生成后创建；创建撞上别的写入者时以先写入者为准。
func getOrCreate(ctx context.Context, c client.Client, name string, use KeyUse, generate func() (map[string][]byte, error)) (*corev1.Secret, error) {
	key := client.ObjectKey{Namespace: KeysNamespace, Name: name}
	var s corev1.Secret
	err := c.Get(ctx, key, &s)
	if err == nil {
		return &s, nil
	}
	if !apierrors.IsNotFound(err) {
		return nil, fmt.Errorf("get key secret %s/%s: %w", KeysNamespace, name, err)
	}
	data, err := generate()
	if err != nil {
		return nil, err
	}
	s = corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: KeysNamespace,
			Name:      name,
			Labels:    map[string]string{keyUseLabel: string(use)},
		},
		Type: corev1.SecretTypeOpaque,
		Data: data,
	}
	setGenerated(&s, time.Now())
	if err := c.Create(ctx, &s); err != nil {
		if !apierrors.IsAlreadyExists(err) {
			return nil, fmt.Errorf("create key secret %s/%s: %w", KeysNamespace, name, err)
		}
		if err := c.Get(ctx, key, &s); err != nil {
			return nil, err
		}
	}
	return &s, nil
}

func setGenerated(s *corev1.Secret, t time.Time) {
	if s.Annotations == nil {
		s.Annotations = map[string]string{}
	}
	s.Annotations[keyGeneratedAnnotation] = t.UTC().Format(time.RFC3339Nano)
}

// generatedAt 是密钥生成的时间：注解里的，没有注解（v0.3.0-alpha.1 创建的 Secret）时取 Secret 的创建时间。
func generatedAt(s *corev1.Secret) time.Time {
	if t, err := time.Parse(time.RFC3339Nano, s.Annotations[keyGeneratedAnnotation]); err == nil {
		return t
	}
	return s.CreationTimestamp.Time
}

// newSymmetricKey 生成 32 字节随机密钥；kid 是 <用途>-<密钥 SHA-256 的前 12 个十六进制字符>。
func newSymmetricKey(use KeyUse) (map[string][]byte, error) {
	key := make([]byte, symmetricKeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(key)
	kid := string(use) + "-" + hex.EncodeToString(sum[:6])
	return map[string][]byte{keyDataKey: key, kidDataKey: []byte(kid)}, nil
}

// newSigningKey 生成 P-256 私钥，存成 PKCS#8 DER；kid 是 <用途>-<SPKI 的 SHA-256 的前 12 个十六进制
// 字符>（决定 K-2；MCP 规格 §7）。
func newSigningKey(use KeyUse) (map[string][]byte, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, err
	}
	kid, err := jws.KeyID(string(use), priv.Public())
	if err != nil {
		return nil, err
	}
	return map[string][]byte{keyDataKey: der, kidDataKey: []byte(kid)}, nil
}

// parseSigningKey 解析非对称用途的 Secret：key 必须是 P-256 的 PKCS#8 私钥，kid 必须由它的公钥推出。
func parseSigningKey(s *corev1.Secret, use KeyUse) (*StaticSigningRing, error) {
	k, err := x509.ParsePKCS8PrivateKey(s.Data[keyDataKey])
	if err != nil {
		return nil, fmt.Errorf("not a PKCS#8 private key: %w", err)
	}
	priv, ok := k.(*ecdsa.PrivateKey)
	if !ok || priv.Curve != elliptic.P256() {
		return nil, fmt.Errorf("%T is not an ECDSA P-256 key", k)
	}
	kid, err := jws.KeyID(string(use), priv.Public())
	if err != nil {
		return nil, err
	}
	if string(s.Data[kidDataKey]) != kid {
		return nil, fmt.Errorf("key id %q does not match the key (want %q)", s.Data[kidDataKey], kid)
	}
	return &StaticSigningRing{KeyID: kid, Signer: priv, Generated: generatedAt(s)}, nil
}

// StaticSigningRing 是只有一把在用密钥的 SigningRing（决定 R-4）。
type StaticSigningRing struct {
	KeyID  string
	Signer crypto.Signer
	// Generated 是这把密钥生成的时间，即公钥集的版本。
	Generated time.Time
}

var _ SigningRing = (*StaticSigningRing)(nil)

// Active 实现 SigningRing。
func (r *StaticSigningRing) Active() (crypto.Signer, string, error) {
	if r == nil || r.Signer == nil || r.KeyID == "" {
		return nil, "", errors.New("signing ring is empty")
	}
	return r.Signer, r.KeyID, nil
}

// Lookup 实现 SigningRing。
func (r *StaticSigningRing) Lookup(kid string) (crypto.PublicKey, bool) {
	if r == nil || r.Signer == nil || kid != r.KeyID {
		return nil, false
	}
	return r.Signer.Public(), true
}

// PublicKeys 实现 SigningRing。
func (r *StaticSigningRing) PublicKeys() map[string]crypto.PublicKey {
	if r == nil || r.Signer == nil {
		return map[string]crypto.PublicKey{}
	}
	return map[string]crypto.PublicKey{r.KeyID: r.Signer.Public()}
}

// Version 实现 SigningRing。
func (r *StaticSigningRing) Version() int64 {
	if r == nil {
		return 0
	}
	return r.Generated.UnixMilli()
}

// StaticSymmetricRing 是只有一把在用密钥的 SymmetricRing（决定 R-4）。
type StaticSymmetricRing struct {
	KeyID string
	Key   []byte
}

var _ SymmetricRing = (*StaticSymmetricRing)(nil)

// Active 实现 SymmetricRing。返回副本：调用方改不到环里的密钥。
func (r *StaticSymmetricRing) Active() ([]byte, string, error) {
	if r == nil || len(r.Key) == 0 || r.KeyID == "" {
		return nil, "", errors.New("symmetric ring is empty")
	}
	return slices.Clone(r.Key), r.KeyID, nil
}

// Lookup 实现 SymmetricRing。
func (r *StaticSymmetricRing) Lookup(kid string) ([]byte, bool) {
	if r == nil || len(r.Key) == 0 || kid != r.KeyID {
		return nil, false
	}
	return slices.Clone(r.Key), true
}

// AssertionJWKS 返回 agent 的断言公钥集（/agent/v1/jwks 的响应体，决定 K-2）。
func (k *Keyring) AssertionJWKS() (jws.JWKS, error) {
	if k.Assertion == nil {
		return jws.JWKS{}, errors.New("no assertion signing ring")
	}
	return jws.NewJWKS(k.Assertion.Version(), k.Assertion.PublicKeys())
}
