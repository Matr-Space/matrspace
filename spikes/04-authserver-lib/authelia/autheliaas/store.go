// Package autheliaas 是 authelia.com/provider/oauth2 的原型：存储接口接到 CRD 落点（RFC 0001 §8.2 候选 B），
// 签名经网关的密钥环，令牌交换用库的 RFC 8693 处理器，直连令牌走 selfx。
//
// 映射：
//   - 授权码、PKCE、OIDC 三种会话共用一个 OAuthAuthorizationCode 对象：授权端点里的三次写入先进工作单元，由授权端点
//     的处理函数一次写出（第 1 次写）。
//   - 兑换在库的事务里：InvalidateAuthorizeCodeSession 与 CreateRefreshTokenSession 只登记，Commit 时以比较并交换
//     把授权码标为已用（第 2 次写），再建授权记录（第 3 次写）；冲突报 ErrSerializationFailure。
//   - 刷新令牌：一族一个 OAuthGrant，族 ID 是授权请求 ID。轮换在 Commit 时比较并交换（每次刷新 1 次写）。
//   - 访问令牌：不落存储；“签名”是整个 JWT，需要时验签后从声明还原。
package autheliaas

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"authelia.com/provider/oauth2"
	"authelia.com/provider/oauth2/handler/openid"
	"authelia.com/provider/oauth2/handler/rfc8693"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"spike.local/authserverlib/internal/creds"
	"spike.local/authserverlib/internal/keys"
	"spike.local/authserverlib/internal/kstore"
	"spike.local/authserverlib/internal/spec"
)

// Store 把库的存储接口接到 CRD 落点上。
type Store struct {
	K        *kstore.Store
	Keys     *keys.Set
	Clients  map[string]oauth2.Client
	CodeSig  func(ctx context.Context, code string) string // 授权码 → 签名（OIDC 会话按完整的码存取）
	pkceMu   sync.Mutex
	pkceUsed map[string]time.Time
}

// NewStore 构造适配层。
func NewStore(k *kstore.Store, ks *keys.Set, clients map[string]oauth2.Client) *Store {
	return &Store{K: k, Keys: ks, Clients: clients, pkceUsed: map[string]time.Time{}}
}

// NewSession 是全部流程共用的会话类型（带 JWT 访问令牌、ID token 与令牌交换所需的方法）。
func NewSession() *rfc8693.DefaultSession { return rfc8693.NewDefaultSession() }

// ---- 请求的序列化 ----

type storedRequest struct {
	ID                string          `json:"id"`
	RequestedAt       time.Time       `json:"rat"`
	ClientID          string          `json:"cid"`
	RequestedScope    []string        `json:"rs,omitempty"`
	GrantedScope      []string        `json:"gs,omitempty"`
	RequestedAudience []string        `json:"ra,omitempty"`
	GrantedAudience   []string        `json:"ga,omitempty"`
	RequestedResource []string        `json:"rr,omitempty"`
	GrantedResource   []string        `json:"gr,omitempty"`
	Form              url.Values      `json:"f,omitempty"`
	Session           json.RawMessage `json:"s,omitempty"`
}

func encodeRequest(r oauth2.Requester, form url.Values) (string, error) {
	sr := storedRequest{
		ID: r.GetID(), RequestedAt: r.GetRequestedAt(), ClientID: r.GetClient().GetID(),
		RequestedScope: r.GetRequestedScopes(), GrantedScope: r.GetGrantedScopes(),
		RequestedAudience: r.GetRequestedAudience(), GrantedAudience: r.GetGrantedAudience(),
		RequestedResource: r.GetRequestedResource(), GrantedResource: r.GetGrantedResource(),
		Form: form,
	}
	if s := r.GetSession(); s != nil {
		b, err := json.Marshal(s)
		if err != nil {
			return "", err
		}
		sr.Session = b
	}
	b, err := json.Marshal(sr)
	return string(b), err
}

func (s *Store) client(id string) (oauth2.Client, bool) {
	c, ok := s.Clients[id]
	return c, ok
}

func (s *Store) decodeRequest(data string, session oauth2.Session) (*oauth2.Request, error) {
	sr := storedRequest{}
	if err := json.Unmarshal([]byte(data), &sr); err != nil {
		return nil, err
	}
	c, ok := s.client(sr.ClientID)
	if !ok {
		return nil, fmt.Errorf("client %s gone", sr.ClientID)
	}
	if session == nil {
		session = NewSession()
	}
	if len(sr.Session) > 0 {
		if err := json.Unmarshal(sr.Session, session); err != nil {
			return nil, err
		}
	}
	return &oauth2.Request{
		ID: sr.ID, RequestedAt: sr.RequestedAt, Client: c,
		RequestedScope: sr.RequestedScope, GrantedScope: sr.GrantedScope,
		RequestedAudience: sr.RequestedAudience, GrantedAudience: sr.GrantedAudience,
		RequestedResource: sr.RequestedResource, GrantedResource: sr.GrantedResource,
		Form: sr.Form, Session: session,
	}, nil
}

// ---- 授权端点的工作单元 ----

type uowKey struct{}

type authorizeUoW struct {
	sig     string
	req     oauth2.Requester
	form    url.Values
	subject string
}

// WithAuthorizeUoW 返回带工作单元的 ctx。
func WithAuthorizeUoW(ctx context.Context) context.Context {
	return context.WithValue(ctx, uowKey{}, &authorizeUoW{form: url.Values{}})
}

// FlushAuthorize 把授权端点里攒下的授权码一次写出（第 1 次写）。
func (s *Store) FlushAuthorize(ctx context.Context) error {
	u, _ := ctx.Value(uowKey{}).(*authorizeUoW)
	if u == nil || u.sig == "" {
		return nil
	}
	data, err := encodeRequest(u.req, u.form)
	if err != nil {
		return err
	}
	return s.K.CreateCode(ctx, kstore.Hash(u.sig), kstore.CodeSpec{
		ClientID: u.req.GetClient().GetID(), Subject: u.subject, RequestID: u.req.GetID(),
		ExpiresAt: metav1.NewTime(time.Now().Add(spec.CodeLifespan)), Request: data,
	}, nil)
}

// stash 登记一次授权端点的写入。三次调用是同一个请求的不同裁剪，表单取并集。
func (s *Store) stash(ctx context.Context, sig string, r oauth2.Requester) error {
	u, _ := ctx.Value(uowKey{}).(*authorizeUoW)
	if u == nil {
		return errors.New("authorize unit of work missing from context")
	}
	if u.sig != "" && u.sig != sig {
		return fmt.Errorf("two codes in one authorize request")
	}
	u.sig, u.req = sig, r
	for k, v := range r.GetRequestForm() {
		u.form[k] = v
	}
	if ss := r.GetSession(); ss != nil {
		u.subject = ss.GetSubject()
	}
	return nil
}

// ---- 事务 ----

type txKey struct{}

type tx struct {
	code     *kstore.OAuthAuthorizationCode // 待标为已用的授权码
	grant    *kstore.OAuthGrant             // 待轮换的授权记录（带读到时的 resourceVersion）
	grantNew *kstore.OAuthGrant             // 待创建的授权记录
}

// BeginTX 实现 storage.Transactional。
func (s *Store) BeginTX(ctx context.Context) (context.Context, error) {
	return context.WithValue(ctx, txKey{}, &tx{}), nil
}

func txFrom(ctx context.Context) *tx { t, _ := ctx.Value(txKey{}).(*tx); return t }

func serialization(err error) error {
	return fmt.Errorf("%w: %v", oauth2.ErrSerializationFailure, err)
}

// Commit 以比较并交换写出事务里的变更。
func (s *Store) Commit(ctx context.Context) error {
	t := txFrom(ctx)
	if t == nil {
		return nil
	}
	if t.code != nil {
		if err := s.K.MarkCodeUsed(ctx, t.code); err != nil {
			if errors.Is(err, kstore.ErrConflict) || errors.Is(err, kstore.ErrNotFound) {
				return serialization(err)
			}
			return err
		}
	}
	if t.grantNew != nil {
		if _, err := s.K.CreateGrantChecked(ctx, t.grantNew); err != nil {
			return err
		}
		_, _ = s.K.EnforcePerUserClient(ctx, t.grantNew.Spec.Subject, t.grantNew.Spec.ClientID, spec.MaxGrantsPerUserClient)
	}
	if t.grant != nil {
		if err := s.K.UpdateGrant(ctx, t.grant); err != nil {
			if errors.Is(err, kstore.ErrConflict) || errors.Is(err, kstore.ErrNotFound) {
				return serialization(err)
			}
			return err
		}
	}
	return nil
}

// Rollback 实现 storage.Transactional：未提交的变更只在内存里，丢弃即可。
func (s *Store) Rollback(ctx context.Context) error {
	if t := txFrom(ctx); t != nil {
		*t = tx{}
	}
	return nil
}

// ---- 客户端 ----

func (s *Store) GetClient(_ context.Context, id string) (oauth2.Client, error) {
	if c, ok := s.client(id); ok {
		return c, nil
	}
	return nil, oauth2.ErrNotFound
}

// CreateClient、UpdateClient、DeleteClient 是库的最小存储接口要求的（动态客户端注册用）；原型不做注册。
func (s *Store) CreateClient(context.Context, oauth2.Client) error { return oauth2.ErrNotFound }
func (s *Store) UpdateClient(context.Context, string, oauth2.Client) error {
	return oauth2.ErrNotFound
}
func (s *Store) DeleteClient(context.Context, string) error { return oauth2.ErrNotFound }

func (s *Store) ClientAssertionJWTValid(context.Context, string, string) error { return nil }
func (s *Store) SetClientAssertionJWT(context.Context, string, string, time.Time) error {
	return nil
}

// ---- 授权码 ----

func (s *Store) CreateAuthorizeCodeSession(ctx context.Context, sig string, r oauth2.Requester) error {
	return s.stash(ctx, sig, r)
}

func (s *Store) getCode(ctx context.Context, sig string, session oauth2.Session) (*kstore.OAuthAuthorizationCode, oauth2.Requester, error) {
	obj, err := s.K.GetCode(ctx, kstore.Hash(sig))
	if errors.Is(err, kstore.ErrNotFound) {
		return nil, nil, oauth2.ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	req, err := s.decodeRequest(obj.Spec.Request, session)
	if err != nil {
		return nil, nil, err
	}
	return obj, req, nil
}

func (s *Store) GetAuthorizeCodeSession(ctx context.Context, sig string, session oauth2.Session) (oauth2.Requester, error) {
	obj, req, err := s.getCode(ctx, sig, session)
	if err != nil {
		return nil, err
	}
	if obj.Spec.Used {
		// 已兑换：返回请求与 ErrInvalidatedAuthorizeCode，库据此撤销由它签发的授权（RFC 6749 §4.1.2）。
		return req, oauth2.ErrInvalidatedAuthorizeCode
	}
	if time.Now().After(obj.Spec.ExpiresAt.Time) {
		return nil, oauth2.ErrNotFound
	}
	return req, nil
}

func (s *Store) InvalidateAuthorizeCodeSession(ctx context.Context, sig string) error {
	obj, err := s.K.GetCode(ctx, kstore.Hash(sig))
	if errors.Is(err, kstore.ErrNotFound) {
		return oauth2.ErrNotFound
	}
	if err != nil {
		return err
	}
	if obj.Spec.Used {
		return oauth2.ErrInvalidatedAuthorizeCode
	}
	t := txFrom(ctx)
	if t == nil {
		return s.K.MarkCodeUsed(ctx, obj)
	}
	t.code = obj
	return nil
}

// ---- PKCE 与 OIDC：与授权码同一个对象 ----

func (s *Store) GetPKCERequestSession(ctx context.Context, sig string, session oauth2.Session) (oauth2.Requester, error) {
	_, req, err := s.getCode(ctx, sig, session)
	return req, err
}

func (s *Store) CreatePKCERequestSession(ctx context.Context, sig string, r oauth2.Requester) error {
	return s.stash(ctx, sig, r)
}

func (s *Store) DeletePKCERequestSession(context.Context, string) error { return nil }

// SetPKCEChallengeUsed 是库要求的“同一客户端不得重复使用 code_challenge”。库的注释要求原子地记录；
// 原型放在每个副本的内存里（跨副本不保证）。要跨副本保证，每次登录要多 1 次写。
func (s *Store) SetPKCEChallengeUsed(_ context.Context, clientID, challenge string, exp time.Time) error {
	s.pkceMu.Lock()
	defer s.pkceMu.Unlock()
	k := clientID + "\x00" + kstore.Hash(challenge)
	if t, ok := s.pkceUsed[k]; ok && time.Now().Before(t) {
		return oauth2.ErrPKCEChallengeReused
	}
	s.pkceUsed[k] = exp
	return nil
}

func (s *Store) CreateOpenIDConnectSession(ctx context.Context, code string, r oauth2.Requester) error {
	return s.stash(ctx, s.CodeSig(ctx, code), r)
}

// GetOpenIDConnectSession：授权码对象里只有授权时带 openid 的请求才算有 OIDC 会话。
func (s *Store) GetOpenIDConnectSession(ctx context.Context, code string, r oauth2.Requester) (oauth2.Requester, error) {
	_, req, err := s.getCode(ctx, s.CodeSig(ctx, code), r.GetSession())
	if err != nil {
		return nil, err
	}
	if !req.GetGrantedScopes().Has("openid") {
		return nil, openid.ErrNoSessionFound
	}
	return req, nil
}

func (s *Store) DeleteOpenIDConnectSession(context.Context, string) error { return nil }

func (s *Store) SetOpenIDConnectNonceUsed(context.Context, string, string, time.Time) error { return nil }

// ---- 访问令牌：无状态 ----

func (s *Store) CreateAccessTokenSession(context.Context, string, oauth2.Requester) error { return nil }
func (s *Store) DeleteAccessTokenSession(context.Context, string) error                  { return nil }

// GetAccessTokenSession 的 signature 是整个 JWT：验签、核对类型与撤销后从声明还原请求。
func (s *Store) GetAccessTokenSession(ctx context.Context, signature string, session oauth2.Session) (oauth2.Requester, error) {
	v, err := creds.Verify(signature, s.Keys.OIDC.JWKS(), creds.Expect{Typ: creds.TypAccess, Iss: spec.Issuer})
	if err != nil {
		return nil, oauth2.ErrNotFound
	}
	gid := v.Str("gid")
	if gid != "" {
		if revoked, _ := s.K.IsRevoked(ctx, "Grant", gid); revoked {
			return nil, oauth2.ErrInactiveToken
		}
	}
	c, ok := s.client(v.Str("client_id"))
	if !ok {
		return nil, oauth2.ErrNotFound
	}
	sess, _ := session.(*rfc8693.DefaultSession)
	if sess == nil {
		sess = NewSession()
	}
	sess.SetSubject(v.Str("sub"))
	for _, k := range []string{"uid", "cred", "gid", "sid", "auth_time"} {
		if val, ok := v.Claims[k]; ok {
			sess.Extra[k] = val
		}
	}
	if exp, ok := v.Claims["exp"].(float64); ok {
		sess.SetExpiresAt(oauth2.AccessToken, time.Unix(int64(exp), 0))
	}
	req := &oauth2.Request{ID: gid, RequestedAt: time.Now(), Client: c, Session: sess, Form: url.Values{}}
	if req.ID == "" {
		req.ID = v.Str("jti")
	}
	for _, x := range strings.Fields(v.Str("scope")) {
		req.RequestedScope = append(req.RequestedScope, x)
		req.GrantedScope = append(req.GrantedScope, x)
	}
	for _, a := range v.Aud() {
		req.GrantedAudience = append(req.GrantedAudience, a)
	}
	return req, nil
}

// ---- 刷新令牌：一族一个授权记录 ----

func splitSig(sig string) (family, hash string, ok bool) {
	i := strings.LastIndexByte(sig, '.')
	if i <= 0 {
		return "", "", false
	}
	return sig[:i], sig[i+1:], true
}

func (s *Store) CreateRefreshTokenSession(ctx context.Context, sig string, _ string, r oauth2.Requester) error {
	family, hash, ok := splitSig(sig)
	if !ok {
		return errors.New("bad refresh signature")
	}
	data, err := encodeRequest(r, r.GetRequestForm())
	if err != nil {
		return err
	}
	now := time.Now()
	t := txFrom(ctx)
	if t != nil && t.grant != nil && strings.TrimPrefix(t.grant.Name, "g-") == family {
		// 轮换：在 RotateRefreshToken 里读到的记录上推入新的一代，Commit 时比较并交换。
		kstore.Rotate(t.grant, hash, now, spec.RefreshIdle)
		t.grant.Spec.Request = data
		return nil
	}
	g := s.K.NewGrant(family, kstore.GrantSpec{
		ClientID: r.GetClient().GetID(), Subject: r.GetSession().GetSubject(), RequestID: r.GetID(),
		Generations:       []kstore.Generation{{Hash: hash, RotatedAt: metav1.NewTime(now)}},
		Generation:        1,
		IdleExpiresAt:     metav1.NewTime(now.Add(spec.RefreshIdle)),
		AbsoluteExpiresAt: metav1.NewTime(now.Add(spec.RefreshAbsolute)),
		Consent:           kstore.Consent{Scopes: r.GetGrantedScopes(), Resources: r.GetGrantedResource(), GrantedAt: metav1.NewTime(now)},
		Request:           data,
	})
	if t != nil && t.code != nil {
		g.Spec.CodeHash = strings.TrimPrefix(t.code.Name, "c-")
		g.Labels[kstore.LabelCodeHash] = g.Spec.CodeHash[:32]
	}
	if t == nil {
		_, err := s.K.CreateGrantChecked(ctx, g)
		return err
	}
	t.grantNew = g
	return nil
}

// GetRefreshTokenSession 直读授权记录并按 RFC 0001 §8.2 的判定表分类：
// 当前一代放行；更早的一代返回 ErrInactiveToken（库据此撤销整族）；上一代在宽限期内、哪一代都不匹配，都只拒绝。
func (s *Store) GetRefreshTokenSession(ctx context.Context, sig string, session oauth2.Session) (oauth2.Requester, error) {
	family, hash, ok := splitSig(sig)
	if !ok {
		return nil, oauth2.ErrNotFound
	}
	g, err := s.K.GetGrant(ctx, family)
	if errors.Is(err, kstore.ErrNotFound) {
		return nil, oauth2.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if now.After(g.Spec.IdleExpiresAt.Time) || now.After(g.Spec.AbsoluteExpiresAt.Time) {
		return nil, oauth2.ErrNotFound
	}
	if revoked, _ := s.K.IsRevoked(ctx, "Grant", family); revoked {
		return nil, oauth2.ErrNotFound
	}
	req, err := s.decodeRequest(g.Spec.Request, session)
	if err != nil {
		return nil, err
	}
	switch s.K.Classify(g, hash, now) {
	case kstore.RefreshCurrent:
		return req, nil
	case kstore.RefreshReplayed:
		return req, oauth2.ErrInactiveToken
	default:
		return nil, oauth2.ErrNotFound
	}
}

func (s *Store) UpdateRefreshTokenSession(context.Context, string, oauth2.Requester) error {
	return errors.New("refresh token rotation is always on in this prototype")
}

func (s *Store) DeleteRefreshTokenSession(context.Context, string) error { return nil }

// RotateRefreshToken 读授权记录（带 resourceVersion），登记到事务里，Commit 时比较并交换。
func (s *Store) RotateRefreshToken(ctx context.Context, _ string, sig string) error {
	family, hash, ok := splitSig(sig)
	if !ok {
		return oauth2.ErrNotFound
	}
	g, err := s.K.GetGrant(ctx, family)
	if errors.Is(err, kstore.ErrNotFound) {
		return oauth2.ErrNotFound
	}
	if err != nil {
		return err
	}
	switch s.K.Classify(g, hash, time.Now()) {
	case kstore.RefreshCurrent:
	case kstore.RefreshReplayed:
		return oauth2.ErrInactiveToken
	default:
		return oauth2.ErrNotFound
	}
	t := txFrom(ctx)
	if t == nil {
		return errors.New("rotation requires a transaction")
	}
	t.grant = g
	return nil
}

// RevokeRefreshToken 撤销整族：写 Grant 撤销条目并删除授权记录。
func (s *Store) RevokeRefreshToken(ctx context.Context, requestID string) error {
	return s.K.RevokeGrant(ctx, requestID, "refresh token replayed or code reused")
}

// RevokeAccessToken 对无状态的访问令牌只能写撤销条目（按授权标识 gid，即请求 ID）。
func (s *Store) RevokeAccessToken(ctx context.Context, requestID string) error {
	return s.K.Revoke(ctx, "Grant", requestID, time.Now().Add(15*time.Minute), "revoked")
}

// ---- RFC 8693 ----

func (s *Store) SetTokenExchangeCustomJWT(context.Context, string, string, time.Time) error { return nil }

// GetSubjectForTokenExchange 核对扩展身份凭据：受众是这个客户端绑定的扩展，来自浏览器会话（RFC 0001 §6.5 第 4 步）。
func (s *Store) GetSubjectForTokenExchange(_ context.Context, r oauth2.Requester, st map[string]any) (string, error) {
	if aud, _ := st["aud"].(string); aud != "matr:ext:"+spec.AssistantExt || r.GetClient().GetID() != spec.ClientAssistant {
		return "", oauth2.ErrInvalidRequest.WithHint("subject_token audience is not this client's extension")
	}
	if st["ocred"] != "session" {
		return "", oauth2.ErrInvalidRequest.WithHint("subject_token must come from a browser session")
	}
	sub, _ := st["sub"].(string)
	if sub == "" {
		return "", oauth2.ErrNotFound
	}
	return sub, nil
}
