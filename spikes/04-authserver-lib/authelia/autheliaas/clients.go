package autheliaas

import (
	"time"

	"authelia.com/provider/jose"
	"authelia.com/provider/oauth2"

	"spike.local/authserverlib/internal/spec"
)

// Client 是预注册的客户端（生产实现读 OAuthClient CRD）。它在 DefaultClient 之上补：
// ES256 签名（访问令牌与 ID token）、令牌交换允许的令牌类型、按授权类型的有效期。
type Client struct {
	*oauth2.DefaultClient
	SubjectTypes, ActorTypes, RequestTypes []string
	Lifespans                              oauth2.ClientLifespanConfig
	cimd                                   bool
}

func (c *Client) GetClientSecretPlainText() ([]byte, bool, error) {
	if c.ClientSecret == nil {
		return nil, false, nil
	}
	return nil, true, nil
}
func (c *Client) GetJSONWebKeys() *jose.JSONWebKeySet           { return nil }
func (c *Client) GetJSONWebKeysURI() string                     { return "" }
func (c *Client) GetAccessTokenSignedResponseKeyID() string     { return "" }
func (c *Client) GetAccessTokenSignedResponseAlg() string       { return "ES256" }
func (c *Client) GetAccessTokenEncryptedResponseKeyID() string  { return "" }
func (c *Client) GetAccessTokenEncryptedResponseAlg() string    { return "" }
func (c *Client) GetAccessTokenEncryptedResponseEnc() string    { return "" }
func (c *Client) GetEnableJWTProfileOAuthAccessTokens() bool    { return true }
func (c *Client) GetIDTokenSignedResponseKeyID() string         { return "" }
func (c *Client) GetIDTokenSignedResponseAlg() string           { return "ES256" }
func (c *Client) GetIDTokenEncryptedResponseKeyID() string      { return "" }
func (c *Client) GetIDTokenEncryptedResponseAlg() string        { return "" }
func (c *Client) GetIDTokenEncryptedResponseEnc() string        { return "" }
func (c *Client) GetSupportedSubjectTokenTypes() []string       { return c.SubjectTypes }
func (c *Client) GetSupportedActorTokenTypes() []string         { return c.ActorTypes }
func (c *Client) GetSupportedRequestTokenTypes() []string       { return c.RequestTypes }
func (c *Client) GetSupportedSubjectTokenIssuers() []string     { return nil }
func (c *Client) GetSupportedActorTokenIssuers() []string       { return nil }
func (c *Client) GetAllowActorTokenWithoutMayAct() bool         { return true }
func (c *Client) IsClientIDMetadataDocumentClient() bool        { return c.cimd }
func (c *Client) GetTokenExchangePermitted(oauth2.Client, oauth2.RFC8693TokenType) bool {
	return true
}

// GetEffectiveLifespan 按授权类型给有效期（助手委托令牌 5 分钟）。
func (c *Client) GetEffectiveLifespan(gt oauth2.GrantType, tt oauth2.TokenType, fallback time.Duration) time.Duration {
	if gt == oauth2.GrantTypeTokenExchange && tt == oauth2.AccessToken && c.Lifespans.TokenExchangeGrantAccessTokenLifespan != nil {
		return *c.Lifespans.TokenExchangeGrantAccessTokenLifespan
	}
	return fallback
}

func dur(d time.Duration) *time.Duration { return &d }

// NewClients 返回三个预注册客户端。assistant 的密钥以 bcrypt 散列保存。
func NewClients() map[string]oauth2.Client {
	secret, err := oauth2.NewBCryptClientSecretPlain(spec.AssistantSecret, 4)
	if err != nil {
		panic(err)
	}
	return map[string]oauth2.Client{
		spec.ClientMatrctl: &Client{DefaultClient: &oauth2.DefaultClient{ID: spec.ClientMatrctl, Public: true,
			RedirectURIs: []string{spec.RedirectURI}, GrantTypes: []string{"authorization_code", "refresh_token", spec.GrantTypeTokenExchange},
			ResponseTypes: []string{"code"}, Scopes: []string{"openid", "offline_access"}, Audience: []string{spec.APIAudience}},
			SubjectTypes: []string{spec.TokenTypeAccess}, RequestTypes: []string{spec.TokenTypeDirect}},
		spec.ClientMCP: &Client{DefaultClient: &oauth2.DefaultClient{ID: spec.ClientMCP, Public: true,
			RedirectURIs: []string{spec.RedirectURI}, GrantTypes: []string{"authorization_code", "refresh_token"},
			ResponseTypes: []string{"code"}, Scopes: []string{"mcp:read", "mcp:write", "offline_access"}, Resource: []string{spec.MCPResource}}},
		spec.ClientAssistant: &Client{DefaultClient: &oauth2.DefaultClient{ID: spec.ClientAssistant, ClientSecret: secret,
			GrantTypes: []string{spec.GrantTypeTokenExchange}, Scopes: []string{"mcp:read"},
			Resource: []string{spec.MCPResource}, Audience: []string{spec.MCPResource, "matr:cluster:c-7a1f0e2d"}},
			SubjectTypes: []string{spec.TokenTypeExt, spec.TokenTypeAccess}, ActorTypes: []string{spec.TokenTypeWorkload},
			RequestTypes: []string{spec.TokenTypeAccess, spec.TokenTypeDirect},
			Lifespans:    oauth2.ClientLifespanConfig{TokenExchangeGrantAccessTokenLifespan: dur(spec.DelegatedLifespan)}},
	}
}

// CIMDClient 是 CIMD 探测用的客户端：它的 client_id 是一个 https URL。
func CIMDClient(id string) *Client {
	return &Client{DefaultClient: &oauth2.DefaultClient{ID: id, Public: true, RedirectURIs: []string{spec.RedirectURI},
		GrantTypes: []string{"authorization_code", "refresh_token"}, ResponseTypes: []string{"code"},
		Scopes: []string{"mcp:read", "offline_access"}, Resource: []string{spec.MCPResource}}, cimd: true}
}
