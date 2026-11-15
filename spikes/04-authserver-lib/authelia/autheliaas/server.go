package autheliaas

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"time"

	"authelia.com/provider/oauth2"
	"authelia.com/provider/oauth2/compose"
	hoauth2 "authelia.com/provider/oauth2/handler/oauth2"
	"authelia.com/provider/oauth2/handler/rfc8693"
	"authelia.com/provider/oauth2/token/jwt"

	"spike.local/authserverlib/internal/harness"
	"spike.local/authserverlib/internal/keys"
	"spike.local/authserverlib/internal/selfx"
	"spike.local/authserverlib/internal/spec"
)

// AccessTyp 是 authelia 签出的访问令牌的 typ（RFC 9068）。
const AccessTyp = "at+jwt"

// keyfunc 按 kid 在一个环里取公钥。
func keyfunc(r *keys.Ring) jwt.Keyfunc {
	return func(t *jwt.Token) (any, error) {
		k := r.Lookup(t.KeyID)
		if k == nil {
			return nil, fmt.Errorf("kid %q not in ring %s", t.KeyID, r.Purpose)
		}
		return k.Public, nil
	}
}

// cimdResolver 是 CIMD 的替身：只认白名单主机上的一个文档，不联网（RFC 0001 §6.4：只从配置的主机白名单抓取）。
type cimdResolver struct{}

func (cimdResolver) ResolveClientIDMetadataDocumentClient(_ context.Context, id string) (oauth2.Client, error) {
	u, err := url.Parse(id)
	if err != nil || u.Scheme != "https" || u.Host != "client.spike.test" {
		return nil, oauth2.ErrNotFound
	}
	return CIMDClient(id), nil
}

// Provider 是组装好的库实例与适配层。
type Provider struct {
	OAuth2   oauth2.Provider
	Store    *Store
	Strategy *jwt.DefaultStrategy
	Config   *oauth2.Config
	Keys     *keys.Set
}

// New 组装库：RFC 9068 访问令牌、授权码 + PKCE、刷新令牌轮换、OIDC、RFC 8693（含自定义令牌类型）。
func New(ks *keys.Set, st *Store) *Provider {
	// GlobalSecret：库的 HMAC 策略用它签授权码（code = 随机串.HMAC），兑换时重算核对；DPoP 的 nonce 与设备授权的
	// 用户码也用它（按代码，本原型没有开）。各副本必须相同，轮换时旧值放进 RotatedGlobalSecrets（TestGlobalSecret）。
	// 刷新令牌的格式由 CoreStrategy 改写，不用它；访问令牌是 JWT，不用它。
	secret := sha256.Sum256(ks.AuthReq)
	conf := &oauth2.Config{
		Issuer:                        spec.Issuer,
		AccessTokenLifespan:           spec.AccessLifespan,
		RefreshTokenLifespan:          spec.RefreshIdle,
		RefreshTokenMaximumLifespan:   spec.RefreshAbsolute,
		AuthorizeCodeLifespan:         spec.CodeLifespan,
		IDTokenLifespan:               spec.AccessLifespan,
		GlobalSecret:                  secret[:],
		EnforcePKCE:                   true,
		SendDebugMessagesToClients:    os.Getenv("SPIKE_DEBUG") != "",
		EnforceJWTProfileAccessTokens: true,
		RefreshTokenScopes:            []string{"offline_access"},
		ResourceStrategy:              oauth2.ExactResourceStrategy,
		JWTScopeClaimKey:              jwt.JWTScopeFieldString,
		EndpointURLs: oauth2.EndpointURLs{
			Authorization: spec.Issuer + "/oauth/authorize", Token: spec.Issuer + "/oauth/token", JWKS: spec.Issuer + "/oauth/jwks",
		},
		ClientIDMetadataDocumentResolver: cimdResolver{},
		RFC8693TokenTypes: map[string]oauth2.RFC8693TokenType{
			spec.TokenTypeAccess: &rfc8693.DefaultTokenType{Name: spec.TokenTypeAccess},
			// 扩展身份凭据：自定义的主体令牌类型，typ 只认 matr-ext+jwt，公钥只取 ext 环（RFC 0001 §6.5）。
			spec.TokenTypeExt: &rfc8693.JWTType{Name: spec.TokenTypeExt, Validate: &rfc8693.JWTValidationConfig{
				Issuer: spec.ExtIssuer, ValidateFunc: keyfunc(ks.Ext), Types: []string{"matr-ext+jwt"},
				ExpectedAudience: []string{"matr:ext:" + spec.AssistantExt}, JWTLifetimeToleranceWindow: 5 * time.Minute}},
			// 工作负载令牌：作为 actor_token，让签出的令牌带 act。
			spec.TokenTypeWorkload: &rfc8693.JWTType{Name: spec.TokenTypeWorkload, Validate: &rfc8693.JWTValidationConfig{
				Issuer: spec.WorkloadIssuer, ValidateFunc: keyfunc(ks.Workload), Types: []string{"JWT"},
				ExpectedAudience: []string{spec.Issuer}, JWTLifetimeToleranceWindow: time.Hour}},
			// 直连令牌：库的自定义 JWT 签发（只用于探测库能否承载；正式路径走 selfx，见 Build）。
			spec.TokenTypeDirect: &rfc8693.JWTType{Name: spec.TokenTypeDirect, Issue: &rfc8693.JWTIssueConfig{
				Issuer: spec.DirectIssuer, Expiry: spec.DirectLifespan}},
		},
	}
	strategy := &jwt.DefaultStrategy{Config: conf, Issuer: RingIssuer{Ring: ks.OIDC}}
	hmacS := compose.NewOAuth2HMACStrategy(conf)
	core := CoreStrategy{JWTProfileCoreStrategy: compose.NewOAuth2JWTStrategy(strategy, hmacS, conf)}
	st.CodeSig = func(ctx context.Context, code string) string { return hmacS.AuthorizeCodeSignature(ctx, code) }
	p := compose.Compose(conf, st, &compose.CommonStrategy{
		CoreStrategy:               core,
		OpenIDConnectTokenStrategy: compose.NewOpenIDConnectStrategy(nil, strategy, conf),
		Strategy:                   strategy,
	},
		compose.OAuth2AuthorizeExplicitFactory,
		compose.OAuth2RefreshTokenGrantFactory,
		compose.RFC8693TokenExchangeGrantFactory,
		compose.RFC8693AccessTokenTypeFactory,
		compose.RFC8693RefreshTokenTypeFactory,
		compose.RFC8693IDTokenTypeFactory,
		compose.RFC8693CustomJWTTypeFactory,
		compose.RFC8693ActorTokenValidationFactory,
		compose.OpenIDConnectExplicitFactory,
		compose.OpenIDConnectRefreshFactory,
		compose.OAuth2TokenRevocationFactory,
		compose.OAuth2PKCEFactory,
	)
	return &Provider{OAuth2: p, Store: st, Strategy: strategy, Config: conf, Keys: ks}
}

var _ hoauth2.CoreStrategy = CoreStrategy{}

// Build 组装一个副本。
func Build(cfg harness.ReplicaConfig) (http.Handler, error) {
	st := NewStore(cfg.Store, cfg.Keys, NewClients())
	p := New(cfg.Keys, st)
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/authorize", p.authorize)
	mux.HandleFunc("/oauth/token", p.token)
	mux.HandleFunc("/oauth/jwks", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(cfg.Keys.OIDC.JWKS()) // 库不提供公钥集端点，由网关发布
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", p.metadata(false))
	mux.HandleFunc("/.well-known/openid-configuration", p.metadata(true))
	direct := selfx.DirectJWKS(cfg.Keys)
	mux.Handle("/oauth/direct/", direct)
	mux.Handle("/oauth/ext/", direct)
	// 直连令牌：matrctl 是公开客户端，库对公开客户端一律拒绝令牌交换，由网关截下。
	// 委托令牌：库能签，但做不到 RFC 0001 §6.5 第 3–5 步原文（要 actor_token、主体令牌要带 scope、有效期封顶在
	// 主体令牌的 60 秒），按 §6.5 的退路也由网关截下，与直连令牌同一套实现。库原生的路径在 Probes 里经 X-Spike-Native 探测。
	return selfx.Wrap(selfx.Config{Keys: cfg.Keys, AccessTyp: AccessTyp, Direct: true, Delegated: true}, mux), nil
}

// authorize 是授权端点。X-Spike-User 头即已认证的用户（登录界面不在本项范围）。
func (p *Provider) authorize(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ar, err := p.OAuth2.NewAuthorizeRequest(ctx, r)
	if err != nil {
		p.OAuth2.WriteAuthorizeError(ctx, w, ar, err)
		return
	}
	u, ok := spec.LookupUser(r.Header.Get("X-Spike-User"))
	if !ok {
		p.OAuth2.WriteAuthorizeError(ctx, w, ar, oauth2.ErrLoginRequired)
		return
	}
	// 同意：原型默认同意请求的全部权限范围与资源（同意页不在本项范围）。
	for _, s := range ar.GetRequestedScopes() {
		ar.GrantScope(s)
	}
	for _, res := range ar.GetRequestedResource() {
		ar.GrantResource(res)
	}
	if len(ar.GetRequestedResource()) == 0 && len(ar.GetRequestedAudience()) == 0 {
		ar.GrantAudience(spec.APIAudience)
	}
	sess := NewSession()
	now := time.Now()
	sess.SetSubject(spec.Subject(u.Name))
	sess.Claims.Subject = spec.Subject(u.Name)
	sess.Claims.AuthTime = jwt.NewNumericDate(now)
	sess.RequestedAt = now.UTC()
	// auth_time：RFC 0001 §6.1 要求 cred 为 oidc 的访问令牌带它。库把 Extra 原样写进 JWT 访问令牌，刷新时沿用存储里的会话。
	sess.Extra = map[string]any{"uid": u.UID, "cred": "oidc", "gid": ar.GetID(), "auth_time": now.Unix()}
	uctx := WithAuthorizeUoW(ctx)
	resp, err := p.OAuth2.NewAuthorizeResponse(uctx, ar, sess)
	if err != nil {
		p.OAuth2.WriteAuthorizeError(ctx, w, ar, err)
		return
	}
	if err := p.Store.FlushAuthorize(uctx); err != nil {
		p.OAuth2.WriteAuthorizeError(ctx, w, ar, oauth2.ErrServerError.WithWrap(err).WithHint(err.Error()))
		return
	}
	p.OAuth2.WriteAuthorizeResponse(ctx, w, ar, resp)
}

// token 是令牌端点。
func (p *Provider) token(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sess := NewSession()
	ar, err := p.OAuth2.NewAccessRequest(ctx, r, sess)
	if err != nil {
		p.OAuth2.WriteAccessError(ctx, w, ar, err)
		return
	}
	// 令牌交换：库已验过主体令牌，这里补 RFC 0001 §6.1 的必带声明。
	if ar.GetGrantTypes().ExactOne(spec.GrantTypeTokenExchange) {
		if s, ok := ar.GetSession().(*rfc8693.DefaultSession); ok {
			stc := s.GetSubjectToken()
			if s.Extra == nil {
				s.Extra = map[string]any{}
			}
			s.Extra["cred"] = "delegated"
			for _, k := range []string{"uid", "sid"} {
				if v, ok := stc[k]; ok {
					s.Extra[k] = v
				}
			}
			if sid, ok := stc["sid"].(string); ok {
				s.Extra["gid"] = "delegated-" + sid
			}
		}
	}
	for _, s := range ar.GetRequestedScopes() {
		if ar.GetGrantTypes().ExactOne(spec.GrantTypeTokenExchange) {
			ar.GrantScope(s)
		}
	}
	resp, err := p.OAuth2.NewAccessResponse(ctx, ar)
	if err != nil {
		p.OAuth2.WriteAccessError(ctx, w, ar, err)
		return
	}
	p.OAuth2.WriteAccessResponse(ctx, w, ar, resp)
}

func (p *Provider) metadata(oidc bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		md, err := p.OAuth2.(*oauth2.Fosite).NewOAuth2AuthorizationServerMetadata(ctx)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		p.OAuth2.(*oauth2.Fosite).WriteDiscoveryResponse(ctx, w, md)
	}
}
