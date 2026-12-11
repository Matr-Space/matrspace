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

// Package oauth 是内嵌授权服务器的 OAuth 2.1 / OIDC 端点（RFC 0001 §6.4、§8.2；决定 C-1）。
//
// 本文件只有 /oauth/jwks（v0.3.0 计划 P0.4，MCP 规格 §7）；授权、令牌、撤销与发现文档随 P2.9 的
// authelia.com/provider/oauth2 组装补上，挂载在 cmd/matr-apiserver/wire_oauth.go。
package oauth

import (
	"encoding/json"
	"net/http"

	"matrspace.com/matrspace/internal/assertion/jws"
	"matrspace.com/matrspace/internal/authserver"
)

// JWKSCacheControl 是 /oauth/jwks 的缓存头（MCP 规格 §7）：客户端与依赖方最多缓存 5 分钟。轮换时新密钥
// 先在待用期里发布（RFC 0001 §7.4），所以缓存不会让验签失败。
const JWKSCacheControl = "max-age=300"

// KeySet 是 /oauth/jwks 的响应体：{"keys":[{"kty":"EC","crv":"P-256","alg":"ES256","use":"sig","kid",
// "x","y"}…]}（RFC 7517 §5）。
type KeySet struct {
	Keys []jws.JWK `json:"keys"`
}

// NewKeySet 按 kid 排序列出环里的全部公钥。
func NewKeySet(ring authserver.SigningRing) (KeySet, error) {
	set, err := jws.NewJWKS(0, ring.PublicKeys())
	if err != nil {
		return KeySet{}, err
	}
	return KeySet{Keys: set.Keys}, nil
}

// JWKS 返回 /oauth/jwks 的处理器：发布 oidc 用途环里的全部公钥（访问令牌的验签公钥，RFC 0001 §6.1、
// §7.3）。只发布 oidc 一种用途：断言、直连、扩展各有各的公钥集（RFC 0001 §7.1 “密钥按用途分开”），
// 调用方传进来的必须是 oidc 的环。
func JWKS(ring authserver.SigningRing) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		set, err := NewKeySet(ring)
		if err != nil {
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "signing keys unavailable", http.StatusServiceUnavailable)
			return
		}
		body, err := json.Marshal(set)
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		h := w.Header()
		h.Set("Content-Type", "application/json")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", JWKSCacheControl)
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(append(body, '\n'))
		}
	})
}
