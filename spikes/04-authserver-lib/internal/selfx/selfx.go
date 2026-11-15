// Package selfx 是网关自己实现的令牌交换（RFC 0001 §6.5、§6.7 写明的退路）：所选库承载不了时，
// 由网关在库之前截下这一类请求。它只是“验证一枚自己签发的凭据，再签发另一枚”，不用库的会话存储。
//
// 两种交换：
//   - 直连令牌：subject_token 是 matrctl 的 oidc 访问令牌，requested_token_type 是自定义类型，audience 是集群 ID。
//   - 助手委托令牌：subject_token 是扩展身份凭据（自定义类型），resource 是 MCP 端点，签出带 act 的访问令牌。
package selfx

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"spike.local/authserverlib/internal/creds"
	"spike.local/authserverlib/internal/keys"
	"spike.local/authserverlib/internal/spec"
)

// Config 配置截下哪些请求。
type Config struct {
	Keys *keys.Set
	// AccessTyp 是本库签出的访问令牌实际带的 typ（authelia 为 at+jwt，zitadel 为 JWT），用于核对 subject_token。
	AccessTyp string
	// Direct 为真时截下直连令牌的交换。
	Direct bool
	// Delegated 为真时截下以扩展身份凭据为主体令牌的交换。
	Delegated bool
	// Revoked 核对授权记录是否已撤销（gid），可为空。
	Revoked func(gid string) bool
}

// Wrap 返回截下令牌交换的处理器，其余请求交给 next。
func Wrap(cfg Config, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/oauth/token" {
			next.ServeHTTP(w, r)
			return
		}
		if err := r.ParseForm(); err != nil {
			writeErr(w, 400, "invalid_request", err.Error())
			return
		}
		// X-Spike-Native 让探测请求绕过本层，直接看库自己的行为。
		if r.PostForm.Get("grant_type") != spec.GrantTypeTokenExchange || r.Header.Get("X-Spike-Native") != "" {
			next.ServeHTTP(w, r)
			return
		}
		switch {
		case cfg.Direct && r.PostForm.Get("requested_token_type") == spec.TokenTypeDirect:
			cfg.direct(w, r)
		case cfg.Delegated && r.PostForm.Get("subject_token_type") == spec.TokenTypeExt:
			cfg.delegated(w, r)
		default:
			next.ServeHTTP(w, r)
		}
	})
}

func writeErr(w http.ResponseWriter, code int, e, desc string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": e, "error_description": desc})
}

func writeOK(w http.ResponseWriter, v map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}

// direct 按 RFC 0001 §6.7 换直连令牌。
func (c Config) direct(w http.ResponseWriter, r *http.Request) {
	f := r.PostForm
	if f.Get("client_id") != spec.ClientMatrctl {
		writeErr(w, 400, "invalid_client", "only matrctl may exchange for a direct token")
		return
	}
	if f.Get("subject_token_type") != spec.TokenTypeAccess {
		writeErr(w, 400, "invalid_request", "subject_token_type must be access_token")
		return
	}
	v, err := creds.Verify(f.Get("subject_token"), c.Keys.OIDC.JWKS(), creds.Expect{Typ: c.AccessTyp, Iss: spec.Issuer, Aud: spec.APIAudience})
	if err != nil {
		writeErr(w, 400, "invalid_grant", "subject_token: "+err.Error())
		return
	}
	// 主体令牌只能是 matrctl 经交互登录得到的 oidc 访问令牌（个人访问令牌、MCP 令牌、委托令牌都不能换）。
	if v.Str("client_id") != spec.ClientMatrctl || v.Str("cred") != "oidc" {
		writeErr(w, 400, "invalid_grant", fmt.Sprintf("subject_token from client %q cred %q cannot be exchanged", v.Str("client_id"), v.Str("cred")))
		return
	}
	if c.Revoked != nil && c.Revoked(v.Str("gid")) {
		writeErr(w, 400, "invalid_grant", "grant revoked")
		return
	}
	aud := f.Get("audience")
	clusterID, ok := strings.CutPrefix(aud, spec.ClusterAud)
	if !ok || !spec.Clusters[clusterID] {
		writeErr(w, 400, "invalid_target", "audience is not a cluster with direct mode enabled")
		return
	}
	u, ok := spec.UserByUID(v.Str("uid"))
	if !ok {
		writeErr(w, 400, "invalid_grant", "unknown user")
		return
	}
	tok, exp, err := creds.MintDirect(c.Keys, u, clusterID, "oidc")
	if err != nil {
		writeErr(w, 500, "server_error", err.Error())
		return
	}
	writeOK(w, map[string]any{
		"access_token": tok, "issued_token_type": spec.TokenTypeDirect, "token_type": "N_A",
		"expires_in": int(time.Until(exp).Seconds()),
	})
}

// delegated 按 RFC 0001 §6.5 第 3–5 步换助手委托令牌。
func (c Config) delegated(w http.ResponseWriter, r *http.Request) {
	f := r.PostForm
	id, secret, ok := r.BasicAuth()
	if !ok || id != spec.ClientAssistant || subtle.ConstantTimeCompare([]byte(secret), []byte(spec.AssistantSecret)) != 1 {
		writeErr(w, 401, "invalid_client", "client authentication failed")
		return
	}
	v, err := creds.Verify(f.Get("subject_token"), c.Keys.Ext.JWKS(), creds.Expect{Typ: creds.TypExt, Iss: spec.ExtIssuer, Aud: "matr:ext:" + spec.AssistantExt})
	if err != nil {
		writeErr(w, 400, "invalid_grant", "subject_token: "+err.Error())
		return
	}
	if v.Str("ocred") != "session" {
		writeErr(w, 400, "invalid_grant", "subject_token must come from a browser session")
		return
	}
	if f.Get("resource") != spec.MCPResource {
		writeErr(w, 400, "invalid_target", "resource must be the MCP endpoint")
		return
	}
	scopes := strings.Fields(f.Get("scope"))
	for _, s := range scopes {
		if !slices.Contains([]string{"mcp:read"}, s) {
			writeErr(w, 400, "invalid_scope", s)
			return
		}
	}
	now := time.Now()
	exp := now.Add(spec.DelegatedLifespan)
	tok, err := creds.Sign(c.Keys.OIDC, creds.TypAccess, map[string]any{
		"iss": spec.Issuer, "aud": spec.MCPResource, "sub": v.Str("sub"), "uid": v.Str("uid"),
		"client_id": spec.ClientAssistant, "scope": strings.Join(scopes, " "), "cred": "delegated",
		"gid": "delegated-" + v.Str("sid"), "sid": v.Str("sid"),
		"act": map[string]any{"client_id": spec.ClientAssistant},
		"iat": now.Unix(), "exp": exp.Unix(), "jti": creds.RandomHex(16),
	})
	if err != nil {
		writeErr(w, 500, "server_error", err.Error())
		return
	}
	writeOK(w, map[string]any{
		"access_token": tok, "issued_token_type": spec.TokenTypeAccess, "token_type": "Bearer",
		"expires_in": int(time.Until(exp).Seconds()), "scope": strings.Join(scopes, " "),
	})
}

// DirectJWKS 是 /oauth/direct/jwks 与发现文档（RFC 0001 §6.7：独立签发方，公钥集里只有 direct 密钥）。
func DirectJWKS(ks *keys.Set) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/direct/jwks", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "max-age=60")
		_ = json.NewEncoder(w).Encode(ks.Direct.JWKS())
	})
	mux.HandleFunc("/oauth/direct/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": spec.DirectIssuer, "jwks_uri": spec.DirectIssuer + "/jwks",
			"id_token_signing_alg_values_supported": []string{"ES256"},
			"response_types_supported":              []string{"id_token"}, "subject_types_supported": []string{"public"},
		})
	})
	mux.HandleFunc("/oauth/ext/jwks", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ks.Ext.JWKS())
	})
	return mux
}
