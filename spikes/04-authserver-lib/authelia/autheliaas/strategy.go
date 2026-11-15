package autheliaas

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"authelia.com/provider/jose"
	"authelia.com/provider/jose/cryptosigner"
	"authelia.com/provider/oauth2"
	hoauth2 "authelia.com/provider/oauth2/handler/oauth2"
	"authelia.com/provider/oauth2/token/jwt"

	"spike.local/authserverlib/internal/keys"
	"spike.local/authserverlib/internal/kstore"
)

// RingIssuer 是 jwt.Issuer：签名取环里在用的密钥，经 crypto.Signer（cryptosigner.Opaque），库拿不到私钥（④）；
// 验证按 kid 在环里找公钥（②）。待用密钥只发布、不签名，签哪一把由环决定（③）。
type RingIssuer struct{ Ring *keys.Ring }

// GetIssuerJWK 返回签名用的密钥。kid 为空时取在用的那一把。
func (i RingIssuer) GetIssuerJWK(_ context.Context, kid, alg, use string) (*jose.JSONWebKey, error) {
	var k *keys.Key
	if kid == "" {
		k = i.Ring.Active()
	} else {
		k = i.Ring.Lookup(kid)
	}
	if k == nil || (alg != "" && alg != "ES256") {
		return nil, fmt.Errorf("no issuer key for kid %q alg %q", kid, alg)
	}
	return &jose.JSONWebKey{Key: cryptosigner.Opaque(k.Signer), KeyID: k.ID, Algorithm: "ES256", Use: "sig"}, nil
}

// GetIssuerStrictJWK 返回验证用的公钥：按 kid 精确匹配。
func (i RingIssuer) GetIssuerStrictJWK(_ context.Context, kid, alg, use string) (*jose.JSONWebKey, error) {
	k := i.Ring.Lookup(kid)
	if k == nil {
		return nil, fmt.Errorf("kid %q not in key ring", kid)
	}
	return &jose.JSONWebKey{Key: k.Public, KeyID: k.ID, Algorithm: "ES256", Use: "sig"}, nil
}

func (i RingIssuer) GetIssuerSigningAlgValues(context.Context) []string    { return []string{"ES256"} }
func (i RingIssuer) GetIssuerDecryptionAlgValues(context.Context) []string { return nil }

// CoreStrategy 沿用库的 JWT 访问令牌（RFC 9068），只改两处：
//   - 刷新令牌的格式是 <族 ID>.<随机串>，签名是 <族 ID>.<随机串的 SHA-256>。族 ID 就是授权请求 ID，轮换中不变，
//     存储层据此一族一个对象（RFC 0001 §8.2 候选 B）。
//   - 访问令牌的“签名”取整个 JWT：访问令牌不落存储，需要时从 JWT 本身还原（GetAccessTokenSession）。
type CoreStrategy struct {
	*hoauth2.JWTProfileCoreStrategy
}

func sha(s string) string { sum := sha256.Sum256([]byte(s)); return hex.EncodeToString(sum[:]) }

func (s CoreStrategy) GenerateRefreshToken(_ context.Context, r oauth2.Requester) (string, string, error) {
	if r.GetID() == "" {
		return "", "", fmt.Errorf("request has no id")
	}
	secret := kstore.RandomID(24)
	return r.GetID() + "." + secret, r.GetID() + "." + sha(secret), nil
}

func (s CoreStrategy) RefreshTokenSignature(_ context.Context, tok string) string {
	i := strings.LastIndexByte(tok, '.')
	if i <= 0 {
		return ""
	}
	return tok[:i] + "." + sha(tok[i+1:])
}

func (s CoreStrategy) ValidateRefreshToken(_ context.Context, r oauth2.Requester, tok string) error {
	if exp := r.GetSession().GetExpiresAt(oauth2.RefreshToken); !exp.IsZero() && time.Now().After(exp) {
		return oauth2.ErrTokenExpired
	}
	return nil
}

func (s CoreStrategy) IsOpaqueRefreshToken(context.Context, string) bool { return true }

func (s CoreStrategy) AccessTokenSignature(_ context.Context, tok string) string { return tok }

var _ jwt.Issuer = RingIssuer{}
