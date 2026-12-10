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
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// KeysNamespace 是签名密钥所在的命名空间（RFC 0001 §7.2）。
const KeysNamespace = "matr-keys"

// 密钥 Secret 的名字与键（v0.3.0-alpha.1）。
const (
	sessionKeySecret   = "matr-key-session"
	assertionKeySecret = "matr-key-assertion"
	keyDataKey         = "key"
	kidDataKey         = "kid"
)

// Keyring 是 v0.3.0-alpha.1 用到的两种密钥：session（对称，认证加密会话 cookie）与 assertion
// （Ed25519，签集群断言）。
//
// TODO(RFC 0001 §7.2、§7.4)：多副本共享、密钥管理器选主、待用期与轮换；其余用途（oidc、direct、ext、
// handle、reauth、authstate）随授权服务器实现补上。v0.3.0-alpha.1 网关只跑一个副本，首次启动时生成
// 并存进 matr-keys，之后只读，不轮换（决定 R-4）。
type Keyring struct {
	SessionKeyID   string
	SessionKey     []byte
	AssertionKeyID string
	AssertionKey   ed25519.PrivateKey
}

// LoadOrCreateKeyring 读取 matr-keys 里的两把密钥，没有就生成并创建。并发创建时以先写入者为准。
func LoadOrCreateKeyring(ctx context.Context, c client.Client) (*Keyring, error) {
	sk, skid, err := loadOrCreate(ctx, c, sessionKeySecret, KeyUseSession)
	if err != nil {
		return nil, err
	}
	ak, akid, err := loadOrCreate(ctx, c, assertionKeySecret, KeyUseAssertion)
	if err != nil {
		return nil, err
	}
	return &Keyring{
		SessionKeyID:   skid,
		SessionKey:     sk,
		AssertionKeyID: akid,
		AssertionKey:   ed25519.NewKeyFromSeed(ak),
	}, nil
}

func loadOrCreate(ctx context.Context, c client.Client, name string, use KeyUse) ([]byte, string, error) {
	var s corev1.Secret
	err := c.Get(ctx, client.ObjectKey{Namespace: KeysNamespace, Name: name}, &s)
	if apierrors.IsNotFound(err) {
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, "", err
		}
		sum := sha256.Sum256(key)
		kid := string(use) + "-" + hex.EncodeToString(sum[:6])
		s = corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: KeysNamespace,
				Name:      name,
				Labels:    map[string]string{"matrspace.com/key-use": string(use)},
			},
			Type: corev1.SecretTypeOpaque,
			Data: map[string][]byte{keyDataKey: key, kidDataKey: []byte(kid)},
		}
		if err := c.Create(ctx, &s); err != nil {
			if !apierrors.IsAlreadyExists(err) {
				return nil, "", fmt.Errorf("create key secret %s/%s: %w", KeysNamespace, name, err)
			}
			if err := c.Get(ctx, client.ObjectKey{Namespace: KeysNamespace, Name: name}, &s); err != nil {
				return nil, "", err
			}
		}
	} else if err != nil {
		return nil, "", fmt.Errorf("get key secret %s/%s: %w", KeysNamespace, name, err)
	}
	key, kid := s.Data[keyDataKey], string(s.Data[kidDataKey])
	if len(key) != 32 || kid == "" {
		return nil, "", fmt.Errorf("key secret %s/%s is malformed", KeysNamespace, name)
	}
	return key, kid, nil
}
