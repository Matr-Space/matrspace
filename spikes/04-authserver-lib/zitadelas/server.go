package zitadelas

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/url"

	"github.com/zitadel/oidc/v3/pkg/op"
	"golang.org/x/text/language"

	"spike.local/authserverlib/internal/harness"
	"spike.local/authserverlib/internal/selfx"
	"spike.local/authserverlib/internal/spec"
)

// AccessTyp 是 zitadel/oidc 签出的访问令牌的 typ（op.SignerFromKey 固定写 JWT）。
const AccessTyp = "JWT"

// Build 组装一个副本：库的 Provider 加原型自己的几层。
func Build(cfg harness.ReplicaConfig) (http.Handler, error) {
	st := &Storage{K: cfg.Store, Keys: cfg.Keys}
	conf := &op.Config{
		CryptoKey:             sha256.Sum256(cfg.Keys.AuthReq), // 各副本相同
		CodeMethodS256:        true,
		GrantTypeRefreshToken: true,
		SupportedUILocales:    []language.Tag{language.English},
		SupportedScopes:       []string{"openid", "offline_access", "mcp:read", "mcp:write"},
	}
	p, err := op.NewProvider(conf, st, op.StaticIssuer(spec.Issuer),
		op.WithCustomAuthEndpoint(op.NewEndpoint("/oauth/authorize")),
		op.WithCustomTokenEndpoint(op.NewEndpoint("/oauth/token")),
		op.WithCustomKeysEndpoint(op.NewEndpoint("/oauth/jwks")),
	)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	// 登录界面的替身：X-Spike-User 头即已认证的用户。
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
		id, err := st.CompleteLogin(r.URL.Query().Get("authRequestID"), r.Header.Get("X-Spike-User"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		// op.AuthCallbackURL 给的是签发方上的绝对地址；原型的副本不在那个地址上，改用相对路径。
		http.Redirect(w, r, "/oauth/authorize/callback?id="+url.QueryEscape(id), http.StatusFound)
	})
	direct := selfx.DirectJWKS(cfg.Keys)
	mux.Handle("/oauth/direct/", direct)
	mux.Handle("/oauth/ext/", direct)
	// 直连令牌与委托令牌：库签不出（自定义 requested_token_type、自定义 subject_token_type 都被拒绝），由网关截下。
	mux.Handle("/", resourceMW(selfx.Wrap(selfx.Config{Keys: cfg.Keys, AccessTyp: AccessTyp, Direct: true, Delegated: true,
		Revoked: func(gid string) bool { ok, _ := st.K.IsRevoked(context.Background(), "Grant", gid); return ok }}, p)))
	return mux, nil
}

// resourceMW 把 RFC 8707 的 resource 参数取出来放进 ctx（库不解析它）。
func resourceMW(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/authorize":
			_ = r.ParseForm()
			r = r.WithContext(context.WithValue(r.Context(), ctxAuthResource, r.Form["resource"]))
		case "/oauth/token":
			_ = r.ParseForm()
			r = r.WithContext(context.WithValue(r.Context(), ctxTokenResource, r.PostForm["resource"]))
		}
		next.ServeHTTP(w, r)
	})
}
