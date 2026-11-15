// Package zitadelas 是 zitadel/oidc（v3）的原型：op.Storage 接到 CRD 落点（RFC 0001 §8.2 候选 B），
// 签名经网关的密钥环（crypto.Signer），直连令牌与（库做不到时的）委托令牌走 selfx。
//
// 与库的契合点与缺口都在这里，报告里逐条引用：
//   - 进行中的授权请求（/authorize 到登录回调之间）由库要求存储；原型把它自包含加密后放在 URL 里，不落 etcd。
//   - 库不解析 RFC 8707 的 resource 参数；由 resourceMW 在库之前取出，存进授权请求，受众由存储给出。
//   - 一次性：兑换时库先 AuthRequestByCode 读，再 CreateAccessAndRefreshTokens 写；在后者里以 resourceVersion
//     为前置条件把授权码标为已用，失败即拒绝并撤销由它签发的授权。
//   - 轮换：TokenRequestByRefreshToken 按判定表分类，CreateAccessAndRefreshTokens 里比较并交换。
package zitadelas

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"spike.local/authserverlib/internal/creds"
	"spike.local/authserverlib/internal/keys"
	"spike.local/authserverlib/internal/kstore"
	"spike.local/authserverlib/internal/spec"
)

// ---- 客户端 ----

type client struct {
	id        string
	public    bool
	redirects []string
	grants    []oidc.GrantType
	scopes    []string
	resources []string
}

func (c *client) GetID() string                     { return c.id }
func (c *client) RedirectURIs() []string            { return c.redirects }
func (c *client) PostLogoutRedirectURIs() []string  { return nil }
func (c *client) ApplicationType() op.ApplicationType {
	if c.public {
		return op.ApplicationTypeNative
	}
	return op.ApplicationTypeWeb
}
func (c *client) AuthMethod() oidc.AuthMethod {
	if c.public {
		return oidc.AuthMethodNone
	}
	return oidc.AuthMethodBasic
}
func (c *client) ResponseTypes() []oidc.ResponseType { return []oidc.ResponseType{oidc.ResponseTypeCode} }
func (c *client) GrantTypes() []oidc.GrantType       { return c.grants }
func (c *client) LoginURL(id string) string          { return "/login?authRequestID=" + id }
func (c *client) AccessTokenType() op.AccessTokenType { return op.AccessTokenTypeJWT }
func (c *client) IDTokenLifetime() time.Duration     { return spec.AccessLifespan }
func (c *client) DevMode() bool                      { return false }
func (c *client) RestrictAdditionalIdTokenScopes() func([]string) []string {
	return func(s []string) []string { return s }
}
func (c *client) RestrictAdditionalAccessTokenScopes() func([]string) []string {
	return func(s []string) []string { return s }
}
func (c *client) IsScopeAllowed(s string) bool         { return slices.Contains(c.scopes, s) }
func (c *client) IDTokenUserinfoClaimsAssertion() bool { return false }
func (c *client) ClockSkew() time.Duration             { return 0 }

// Clients 是预注册的三个客户端（生产实现读 OAuthClient CRD）。
var Clients = map[string]*client{
	spec.ClientMatrctl: {id: spec.ClientMatrctl, public: true, redirects: []string{spec.RedirectURI},
		grants: []oidc.GrantType{oidc.GrantTypeCode, oidc.GrantTypeRefreshToken, oidc.GrantTypeTokenExchange}, scopes: []string{"openid", "offline_access"}},
	spec.ClientMCP: {id: spec.ClientMCP, public: true, redirects: []string{spec.RedirectURI},
		grants: []oidc.GrantType{oidc.GrantTypeCode, oidc.GrantTypeRefreshToken}, scopes: []string{"mcp:read", "mcp:write", "offline_access"}, resources: []string{spec.MCPResource}},
	spec.ClientAssistant: {id: spec.ClientAssistant, public: false, redirects: nil,
		grants: []oidc.GrantType{oidc.GrantTypeTokenExchange}, scopes: []string{"mcp:read"}, resources: []string{spec.MCPResource}},
}

// ---- 授权请求 ----

type authRequest struct {
	ClientID     string            `json:"cid"`
	RedirectURI  string            `json:"ru"`
	Scopes       []string          `json:"sc"`
	State        string            `json:"st"`
	Nonce        string            `json:"n"`
	ResponseType oidc.ResponseType `json:"rt"`
	ResponseMode oidc.ResponseMode `json:"rm,omitempty"`
	Challenge    string            `json:"cc"`
	Method       string            `json:"ccm"`
	Resource     []string          `json:"res,omitempty"`
	User         string            `json:"u,omitempty"`
	AuthTime     int64             `json:"at,omitempty"`
	IsDone       bool              `json:"d,omitempty"`
	Created      int64             `json:"c"`

	id     string
	code   *kstore.OAuthAuthorizationCode
	family string
}

func (a *authRequest) GetID() string    { return a.id }
func (a *authRequest) GetACR() string   { return "" }
func (a *authRequest) GetAMR() []string { return []string{"pwd"} }
func (a *authRequest) GetAudience() []string {
	if len(a.Resource) > 0 {
		return a.Resource // RFC 8707：受众是 resource
	}
	return []string{spec.APIAudience}
}
func (a *authRequest) GetAuthTime() time.Time { return time.Unix(a.AuthTime, 0) }
func (a *authRequest) GetClientID() string    { return a.ClientID }
func (a *authRequest) GetCodeChallenge() *oidc.CodeChallenge {
	if a.Challenge == "" {
		return nil
	}
	return &oidc.CodeChallenge{Challenge: a.Challenge, Method: oidc.CodeChallengeMethod(a.Method)}
}
func (a *authRequest) GetNonce() string                   { return a.Nonce }
func (a *authRequest) GetRedirectURI() string             { return a.RedirectURI }
func (a *authRequest) GetResponseType() oidc.ResponseType { return a.ResponseType }
func (a *authRequest) GetResponseMode() oidc.ResponseMode { return a.ResponseMode }
func (a *authRequest) GetScopes() []string                { return a.Scopes }
func (a *authRequest) GetState() string                   { return a.State }
func (a *authRequest) GetSubject() string                 { return spec.Subject(a.User) }
func (a *authRequest) Done() bool                         { return a.IsDone }

// refreshRequest 是刷新令牌对应的授权记录。
type refreshRequest struct {
	grant  *kstore.OAuthGrant
	ar     authRequest
	scopes []string
}

func (r *refreshRequest) GetAMR() []string          { return []string{"pwd"} }
func (r *refreshRequest) GetAudience() []string     { return r.ar.GetAudience() }
func (r *refreshRequest) GetAuthTime() time.Time    { return r.ar.GetAuthTime() }
func (r *refreshRequest) GetClientID() string       { return r.grant.Spec.ClientID }
func (r *refreshRequest) GetScopes() []string       { return r.scopes }
func (r *refreshRequest) GetSubject() string        { return r.grant.Spec.Subject }
func (r *refreshRequest) SetCurrentScopes(s []string) { r.scopes = s }

// ---- 存储 ----

// Storage 实现 op.Storage、op.TokenExchangeStorage、op.TokenExchangeTokensVerifierStorage、
// op.CanGetPrivateClaimsFromRequest。
type Storage struct {
	K    *kstore.Store
	Keys *keys.Set
}

type ctxKey int

const (
	ctxAuthResource ctxKey = iota
	ctxTokenResource
)

func (s *Storage) seal(a *authRequest) (string, error) { return creds.Seal(s.Keys.AuthReq, "authreq", a) }

func (s *Storage) open(id string) (*authRequest, error) {
	a := &authRequest{}
	if err := creds.Open(s.Keys.AuthReq, "authreq", id, a); err != nil {
		return nil, fmt.Errorf("auth request: %w", err)
	}
	if time.Since(time.Unix(a.Created, 0)) > 10*time.Minute {
		return nil, errors.New("auth request expired")
	}
	a.id = id
	return a, nil
}

// CreateAuthRequest 不写存储：进行中的授权请求自包含加密，ID 就是密文。
func (s *Storage) CreateAuthRequest(ctx context.Context, r *oidc.AuthRequest, _ string) (op.AuthRequest, error) {
	res, _ := ctx.Value(ctxAuthResource).([]string)
	c := Clients[r.ClientID]
	for _, x := range res {
		if c == nil || !slices.Contains(c.resources, x) {
			return nil, oidc.ErrInvalidTarget().WithDescription("resource not registered for client")
		}
	}
	a := &authRequest{ClientID: r.ClientID, RedirectURI: r.RedirectURI, Scopes: r.Scopes, State: r.State, Nonce: r.Nonce,
		ResponseType: r.ResponseType, ResponseMode: r.ResponseMode, Challenge: r.CodeChallenge, Method: string(r.CodeChallengeMethod),
		Resource: res, Created: time.Now().Unix()}
	id, err := s.seal(a)
	if err != nil {
		return nil, err
	}
	a.id = id
	return a, nil
}

// AuthRequestByID 解密 ID。
func (s *Storage) AuthRequestByID(_ context.Context, id string) (op.AuthRequest, error) { return s.open(id) }

// CompleteLogin 是登录界面的替身：把已认证的用户写进授权请求，返回新的 ID。
func (s *Storage) CompleteLogin(id, user string) (string, error) {
	a, err := s.open(id)
	if err != nil {
		return "", err
	}
	if _, ok := spec.LookupUser(user); !ok {
		return "", errors.New("unknown user")
	}
	a.User, a.AuthTime, a.IsDone = user, time.Now().Unix(), true
	return s.seal(a)
}

// SaveAuthCode 创建授权码对象（第 1 次写）。对象名是码的哈希；族 ID 在这里预先分配。
func (s *Storage) SaveAuthCode(ctx context.Context, id, code string) error {
	a, err := s.open(id)
	if err != nil {
		return err
	}
	if !a.IsDone {
		return errors.New("login not done")
	}
	data, _ := json.Marshal(a)
	return s.K.CreateCode(ctx, kstore.Hash(code), kstore.CodeSpec{
		ClientID: a.ClientID, Subject: a.GetSubject(), RequestID: kstore.RandomID(16),
		ExpiresAt: metav1.NewTime(time.Now().Add(spec.CodeLifespan)), Request: string(data),
	}, nil)
}

// AuthRequestByCode 直读授权码对象。已用过的码：拒绝，并撤销由它签发的授权（RFC 6749 §4.1.2）。
func (s *Storage) AuthRequestByCode(ctx context.Context, code string) (op.AuthRequest, error) {
	obj, err := s.K.GetCode(ctx, kstore.Hash(code))
	if err != nil {
		return nil, err
	}
	if obj.Spec.Used {
		_ = s.K.RevokeGrant(ctx, obj.Spec.RequestID, "authorization code reused")
		return nil, errors.New("authorization code already used")
	}
	if time.Now().After(obj.Spec.ExpiresAt.Time) {
		return nil, errors.New("authorization code expired")
	}
	a := &authRequest{}
	if err := json.Unmarshal([]byte(obj.Spec.Request), a); err != nil {
		return nil, err
	}
	// RFC 8707：令牌端点带的 resource 必须是授权时的子集（库不核对，这里补）。
	if res, _ := ctx.Value(ctxTokenResource).([]string); len(res) > 0 {
		for _, x := range res {
			if !slices.Contains(a.Resource, x) {
				return nil, oidc.ErrInvalidTarget().WithDescription("resource differs from the authorization request")
			}
		}
	}
	a.code = obj
	a.family = obj.Spec.RequestID
	a.id = "code:" + obj.Name
	return a, nil
}

// DeleteAuthRequest 不做事：授权码已在兑换时标为已用，到期由回收删除。
func (s *Storage) DeleteAuthRequest(context.Context, string) error { return nil }

func newAccessID() string { return kstore.RandomID(16) }

// claimCode 以 resourceVersion 为前置条件把授权码标为已用（第 2 次写）。失败即有别的请求先兑换了它。
func (s *Storage) claimCode(ctx context.Context, a *authRequest) error {
	if a.code == nil {
		return oidc.ErrServerError().WithDescription("code object missing")
	}
	if err := s.K.MarkCodeUsed(ctx, a.code); err != nil {
		if errors.Is(err, kstore.ErrConflict) || errors.Is(err, kstore.ErrNotFound) {
			_ = s.K.RevokeGrant(ctx, a.family, "authorization code redeemed concurrently")
			return oidc.ErrInvalidGrant().WithDescription("authorization code already used")
		}
		return err
	}
	return nil
}

// CreateAccessToken 用于不发刷新令牌的情形（授权码不带 offline_access、令牌交换）。
func (s *Storage) CreateAccessToken(ctx context.Context, req op.TokenRequest) (string, time.Time, error) {
	switch r := req.(type) {
	case *authRequest:
		if err := s.claimCode(ctx, r); err != nil {
			return "", time.Time{}, err
		}
		return newAccessID(), time.Now().Add(spec.AccessLifespan), nil
	case op.TokenExchangeRequest:
		return newAccessID(), time.Now().Add(spec.DelegatedLifespan), nil
	}
	return "", time.Time{}, fmt.Errorf("unsupported token request %T", req)
}

// CreateAccessAndRefreshTokens 兑换授权码（标为已用，再建授权记录）或轮换刷新令牌（比较并交换）。
func (s *Storage) CreateAccessAndRefreshTokens(ctx context.Context, req op.TokenRequest, current string) (string, string, time.Time, error) {
	now := time.Now()
	secret := kstore.RandomID(24)
	switch r := req.(type) {
	case *authRequest:
		if err := s.claimCode(ctx, r); err != nil {
			return "", "", time.Time{}, err
		}
		data, _ := json.Marshal(r)
		g := s.K.NewGrant(r.family, kstore.GrantSpec{
			ClientID: r.ClientID, Subject: r.GetSubject(), RequestID: r.family, CodeHash: strings.TrimPrefix(r.code.Name, "c-"),
			Generations: []kstore.Generation{{Hash: kstore.Hash(secret), RotatedAt: metav1.NewTime(now)}}, Generation: 1,
			IdleExpiresAt: metav1.NewTime(now.Add(spec.RefreshIdle)), AbsoluteExpiresAt: metav1.NewTime(now.Add(spec.RefreshAbsolute)),
			Consent: kstore.Consent{Scopes: r.Scopes, Resources: r.Resource, GrantedAt: metav1.NewTime(now)}, Request: string(data),
		})
		if _, err := s.K.CreateGrantChecked(ctx, g); err != nil {
			if errors.Is(err, kstore.ErrQuota) {
				return "", "", time.Time{}, oidc.ErrServerError().WithDescription("grant quota exceeded")
			}
			return "", "", time.Time{}, err
		}
		_, _ = s.K.EnforcePerUserClient(ctx, g.Spec.Subject, g.Spec.ClientID, spec.MaxGrantsPerUserClient)
		return newAccessID(), r.family + "." + secret, now.Add(spec.AccessLifespan), nil
	case *refreshRequest:
		kstore.Rotate(r.grant, kstore.Hash(secret), now, spec.RefreshIdle)
		if err := s.K.UpdateGrant(ctx, r.grant); err != nil {
			if errors.Is(err, kstore.ErrConflict) || errors.Is(err, kstore.ErrNotFound) {
				return "", "", time.Time{}, oidc.ErrInvalidGrant().WithDescription("refresh token was rotated concurrently")
			}
			return "", "", time.Time{}, err
		}
		return newAccessID(), r.ar.family + "." + secret, now.Add(spec.AccessLifespan), nil
	}
	return "", "", time.Time{}, fmt.Errorf("unsupported token request %T", req)
}

func splitRefresh(rt string) (string, string, bool) {
	i := strings.LastIndexByte(rt, '.')
	if i <= 0 {
		return "", "", false
	}
	return rt[:i], rt[i+1:], true
}

// TokenRequestByRefreshToken 直读授权记录并按 RFC 0001 §8.2 的判定表分类。
func (s *Storage) TokenRequestByRefreshToken(ctx context.Context, rt string) (op.RefreshTokenRequest, error) {
	family, secret, ok := splitRefresh(rt)
	if !ok {
		return nil, op.ErrInvalidRefreshToken
	}
	g, err := s.K.GetGrant(ctx, family)
	if err != nil {
		return nil, op.ErrInvalidRefreshToken
	}
	now := time.Now()
	if now.After(g.Spec.IdleExpiresAt.Time) || now.After(g.Spec.AbsoluteExpiresAt.Time) {
		return nil, errors.New("refresh token expired")
	}
	if revoked, _ := s.K.IsRevoked(ctx, "Grant", family); revoked {
		return nil, errors.New("grant revoked")
	}
	switch s.K.Classify(g, kstore.Hash(secret), now) {
	case kstore.RefreshCurrent:
	case kstore.RefreshReplayed:
		_ = s.K.RevokeGrant(ctx, family, "refresh token replayed")
		return nil, errors.New("refresh token replayed; family revoked")
	case kstore.RefreshGrace:
		return nil, errors.New("refresh token already rotated (retry within grace period)")
	default:
		return nil, op.ErrInvalidRefreshToken
	}
	rr := &refreshRequest{grant: g}
	if err := json.Unmarshal([]byte(g.Spec.Request), &rr.ar); err != nil {
		return nil, err
	}
	rr.ar.family = family
	rr.scopes = rr.ar.Scopes
	return rr, nil
}

func (s *Storage) TerminateSession(context.Context, string, string) error { return nil }

func (s *Storage) RevokeToken(ctx context.Context, tok, _ string, _ string) *oidc.Error {
	if family, _, ok := splitRefresh(tok); ok {
		_ = s.K.RevokeGrant(ctx, family, "revoked")
	}
	return nil
}

func (s *Storage) GetRefreshTokenInfo(_ context.Context, _ string, tok string) (string, string, error) {
	family, _, ok := splitRefresh(tok)
	if !ok {
		return "", "", op.ErrInvalidRefreshToken
	}
	return "", family, nil
}

// ---- 签名密钥：经网关的密钥环 ----

type signingKey struct{ k *keys.Key }

func (k signingKey) SignatureAlgorithm() jose.SignatureAlgorithm { return jose.ES256 }
func (k signingKey) Key() any                                    { return creds.OpaqueSigner{K: k.k} } // 库只拿到 OpaqueSigner
func (k signingKey) ID() string                                  { return k.k.ID }

type publicKey struct{ k *keys.Key }

func (k publicKey) ID() string                         { return k.k.ID }
func (k publicKey) Algorithm() jose.SignatureAlgorithm { return jose.ES256 }
func (k publicKey) Use() string                        { return "sig" }
func (k publicKey) Key() any                           { return k.k.Public }

// SigningKey 返回在用的密钥：签哪一把由调用方决定（③）。
func (s *Storage) SigningKey(context.Context) (op.SigningKey, error) {
	k := s.Keys.OIDC.Active()
	if k == nil {
		return nil, errors.New("no active key")
	}
	return signingKey{k}, nil
}

func (s *Storage) SignatureAlgorithms(context.Context) ([]jose.SignatureAlgorithm, error) {
	return []jose.SignatureAlgorithm{jose.ES256}, nil
}

// KeySet 发布环里全部密钥（待用、在用、已退役，①）。
func (s *Storage) KeySet(context.Context) ([]op.Key, error) {
	out := []op.Key{}
	for _, k := range s.Keys.OIDC.Keys() {
		out = append(out, publicKey{k})
	}
	return out, nil
}

// ---- OPStorage ----

func (s *Storage) GetClientByClientID(_ context.Context, id string) (op.Client, error) {
	c, ok := Clients[id]
	if !ok {
		return nil, fmt.Errorf("client %q not found", id)
	}
	return c, nil
}

// AuthorizeClientIDSecret：机密客户端核对密钥；公开客户端没有密钥（令牌交换时库也调用它）。
func (s *Storage) AuthorizeClientIDSecret(_ context.Context, id, secret string) error {
	c, ok := Clients[id]
	if !ok {
		return errors.New("unknown client")
	}
	if c.public {
		if secret != "" {
			return errors.New("public client has no secret")
		}
		return nil
	}
	if id == spec.ClientAssistant && secret == spec.AssistantSecret {
		return nil
	}
	return errors.New("bad secret")
}

func (s *Storage) SetUserinfoFromScopes(context.Context, *oidc.UserInfo, string, string, []string) error {
	return nil
}
func (s *Storage) SetUserinfoFromToken(context.Context, *oidc.UserInfo, string, string, string) error {
	return nil
}
func (s *Storage) SetIntrospectionFromToken(context.Context, *oidc.IntrospectionResponse, string, string, string) error {
	return nil
}
func (s *Storage) GetPrivateClaimsFromScopes(context.Context, string, string, []string) (map[string]any, error) {
	return nil, nil
}
func (s *Storage) GetKeyByIDAndClientID(context.Context, string, string) (*jose.JSONWebKey, error) {
	return nil, errors.New("not supported")
}
func (s *Storage) ValidateJWTProfileScopes(_ context.Context, _ string, sc []string) ([]string, error) {
	return sc, nil
}
func (s *Storage) Health(context.Context) error { return nil }

// GetPrivateClaimsFromRequest 给访问令牌加 RFC 0001 §6.1 的必带声明。
func (s *Storage) GetPrivateClaimsFromRequest(_ context.Context, req op.TokenRequest, scopes []string) (map[string]any, error) {
	var user, family string
	var authTime int64
	switch r := req.(type) {
	case *authRequest:
		user, family, authTime = r.User, r.family, r.AuthTime
	case *refreshRequest:
		user, family, authTime = r.ar.User, r.ar.family, r.ar.AuthTime
		scopes = r.scopes
	default:
		return nil, nil
	}
	u, _ := spec.LookupUser(user)
	// auth_time：cred 为 oidc 时必带（§6.1），刷新时沿用授权记录里的原值（§6.3）。
	return map[string]any{"uid": u.UID, "cred": "oidc", "gid": family, "scope": strings.Join(scopes, " "), "auth_time": authTime}, nil
}

// ---- 令牌交换（库原生的路径；探测与委托令牌用） ----

// ValidateTokenExchangeRequest 核对委托令牌的五项（RFC 0001 §6.5 第 4 步）。
func (s *Storage) ValidateTokenExchangeRequest(_ context.Context, r op.TokenExchangeRequest) error {
	if r.GetClientID() != spec.ClientAssistant {
		return oidc.ErrInvalidRequest().WithDescription("client not allowed to exchange")
	}
	cl := r.GetExchangeSubjectTokenClaims()
	if aud, _ := cl["aud"].(string); aud != "matr:ext:"+spec.AssistantExt {
		return oidc.ErrInvalidRequest().WithDescription("subject_token audience is not this client's extension")
	}
	if cl["ocred"] != "session" {
		return oidc.ErrInvalidRequest().WithDescription("subject_token must come from a browser session")
	}
	for _, sc := range r.GetScopes() {
		if sc != "mcp:read" {
			return oidc.ErrInvalidScope()
		}
	}
	if r.GetRequestedTokenType() == "" {
		r.SetRequestedTokenType(oidc.AccessTokenType)
	}
	return nil
}

func (s *Storage) CreateTokenExchangeRequest(context.Context, op.TokenExchangeRequest) error { return nil }

// GetPrivateClaimsFromTokenExchangeRequest 加 act（助手的客户端标识）等声明。
func (s *Storage) GetPrivateClaimsFromTokenExchangeRequest(_ context.Context, r op.TokenExchangeRequest) (map[string]any, error) {
	cl := r.GetExchangeSubjectTokenClaims()
	return map[string]any{
		"act": map[string]any{"client_id": r.GetClientID()}, "uid": cl["uid"], "cred": "delegated", "sid": cl["sid"],
		"scope": strings.Join(r.GetScopes(), " "),
	}, nil
}

func (s *Storage) SetUserinfoFromTokenExchangeRequest(context.Context, *oidc.UserInfo, op.TokenExchangeRequest) error {
	return nil
}

// VerifyExchangeSubjectToken 验证库不认识的主体令牌：扩展身份凭据（只能以通用 jwt 类型送来）。
func (s *Storage) VerifyExchangeSubjectToken(_ context.Context, tok string, tt oidc.TokenType) (string, string, map[string]any, error) {
	v, err := creds.Verify(tok, s.Keys.Ext.JWKS(), creds.Expect{Typ: creds.TypExt, Iss: spec.ExtIssuer})
	if err != nil {
		return "", "", nil, err
	}
	return v.Str("jti"), v.Str("sub"), v.Claims, nil
}

func (s *Storage) VerifyExchangeActorToken(context.Context, string, oidc.TokenType) (string, string, map[string]any, error) {
	return "", "", nil, errors.New("actor tokens not supported")
}

var (
	_ op.Storage                            = (*Storage)(nil)
	_ op.TokenExchangeStorage               = (*Storage)(nil)
	_ op.TokenExchangeTokensVerifierStorage = (*Storage)(nil)
	_ op.CanGetPrivateClaimsFromRequest     = (*Storage)(nil)
)
