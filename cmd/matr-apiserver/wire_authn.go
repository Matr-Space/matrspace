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

package main

import (
	"net/http"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/cache"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/authserver"
	"matrspace.com/matrspace/internal/gateway"
	"matrspace.com/matrspace/internal/gateway/filters"
	"matrspace.com/matrspace/internal/gateway/identity"
	matrversion "matrspace.com/matrspace/internal/version"
)

// authnWiring 是浏览器会话（决定 R-2 的子集）：本地口令登录、会话 cookie、登出与 /oauth/userinfo
// （Handlers.AuthServer），以及包住 /apis 与 /clusters 的认证链 h.authed（CSRF、会话认证、滑动续期）。
//
// v0.3.0 计划 P2.8 在这里接上：组展开索引与过滤器链第 3、4、10、11 步、PAT 认证（authn.Chain{PAT,
// Session}）、Handlers.PersonalTokens、Handlers.IngressCA、Handlers.FilterViews，以及长连接在组变化与
// PAT 删除时的收回。
func (h *hubDeps) authnWiring() wiring {
	return wiring{
		name: "authn",
		cache: []cacheSpec{
			{obj: &iamv1alpha1.User{}},
			{obj: &iamv1alpha1.GlobalRoleBinding{}},
			// 口令哈希只缓存 matr-identity 里的 Secret（网关只在这个命名空间有 Secret 的读权限）。
			{obj: &corev1.Secret{}, by: &cache.ByObject{
				Namespaces: map[string]cache.Config{iamv1alpha1.IdentityNamespace: {}},
			}},
		},
		mount: h.mountAuthn,
	}
}

func (h *hubDeps) mountAuthn(hs *gateway.Handlers) error {
	key, kid, err := h.keyring.Session.Active()
	if err != nil {
		return err
	}
	codec, err := authserver.NewSessionCodec(kid, key)
	if err != nil {
		return err
	}
	allowed := filters.OriginMatcher(h.gw.AllowedOrigins())
	h.local = &authserver.Local{
		Directory:     &authserver.Directory{Reader: h.cache},
		Codec:         codec,
		Version:       matrversion.Get().GitVersion,
		OriginAllowed: allowed,
		Log:           h.log.WithName("authserver"),
	}
	h.authed = func(next http.Handler) http.Handler {
		withRenewal := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h.local.RenewSession(w, r)
			next.ServeHTTP(w, r)
		})
		return filters.WithCSRF(
			identity.WithAuthentication(filters.TrackIdentity(withRenewal), h.local.Authenticator(), assertion.ChannelConsole),
			allowed)
	}
	hs.AuthServer = h.local.Handler()
	return nil
}
