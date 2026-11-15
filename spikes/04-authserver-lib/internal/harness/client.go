package harness

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"spike.local/authserverlib/internal/creds"
	"spike.local/authserverlib/internal/spec"
)

// Client 是原型的 OAuth 客户端。
type Client struct {
	HTTP *http.Client
}

// NewClient 新建客户端：连接复用，不跟随指向客户端重定向地址的跳转。
func NewClient() *Client {
	tr := &http.Transport{MaxIdleConns: 2000, MaxIdleConnsPerHost: 1000, IdleConnTimeout: 90 * time.Second}
	return &Client{HTTP: &http.Client{Transport: tr, Timeout: 30 * time.Second}}
}

// AuthResult 是授权端点的结果。
type AuthResult struct {
	Code, Verifier, State string
	Redirect              *url.URL // 最后一跳：客户端的重定向地址，带 code、state、iss 等参数
	Hops                  []string // 经过的路径
	Status                int      // 没有走到重定向地址时的最后状态码
	Body                  string
}

// AuthOpts 是授权请求的参数。
type AuthOpts struct {
	ClientID string
	User     string
	Scopes   []string
	Resource []string
	// Hop 非空时，授权端点之后的每一跳依次换到这些副本上（验证进行中的授权请求不依赖副本）。
	Hop []string
	// Extra 是额外的查询参数。
	Extra url.Values
}

// Authorize 走授权端点（以 X-Spike-User 头模拟已登录的用户），直到重定向回客户端。
func (c *Client) Authorize(base string, o AuthOpts) (*AuthResult, error) {
	verifier := creds.RandomHex(32)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	state := creds.RandomHex(8)
	q := url.Values{
		"response_type": {"code"}, "client_id": {o.ClientID}, "redirect_uri": {spec.RedirectURI},
		"scope": {strings.Join(o.Scopes, " ")}, "state": {state}, "nonce": {creds.RandomHex(8)},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"},
	}
	for _, r := range o.Resource {
		q.Add("resource", r)
	}
	for k, vs := range o.Extra {
		q[k] = vs
	}
	res := &AuthResult{Verifier: verifier, State: state}
	hop := 0
	hc := &http.Client{Transport: c.HTTP.Transport, Timeout: c.HTTP.Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			res.Hops = append(res.Hops, req.URL.Path)
			if strings.HasPrefix(req.URL.String(), spec.RedirectURI) {
				res.Redirect = req.URL
				return http.ErrUseLastResponse
			}
			if len(via) > 10 {
				return errors.New("too many redirects")
			}
			if hop < len(o.Hop) {
				u, _ := url.Parse(o.Hop[hop])
				req.URL.Scheme, req.URL.Host, req.Host = u.Scheme, u.Host, u.Host
				hop++
			}
			req.Header.Set("X-Spike-User", o.User)
			return nil
		}}
	req, _ := http.NewRequest(http.MethodGet, base+"/oauth/authorize?"+q.Encode(), nil)
	req.Header.Set("X-Spike-User", o.User)
	resp, err := hc.Do(req)
	if err != nil {
		return res, err
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	res.Status = resp.StatusCode
	if res.Redirect == nil {
		if loc := resp.Header.Get("Location"); loc != "" && strings.HasPrefix(loc, spec.RedirectURI) {
			res.Redirect, _ = url.Parse(loc)
		}
	}
	if res.Redirect == nil {
		res.Body = string(b)
		return res, fmt.Errorf("authorize: no redirect to client, status %d: %.300s", resp.StatusCode, b)
	}
	if e := res.Redirect.Query().Get("error"); e != "" {
		return res, fmt.Errorf("authorize: %s: %s", e, res.Redirect.Query().Get("error_description"))
	}
	res.Code = res.Redirect.Query().Get("code")
	if res.Code == "" {
		return res, fmt.Errorf("authorize: no code in %s", res.Redirect)
	}
	return res, nil
}

// TokenResp 是令牌端点的响应。
type TokenResp struct {
	Status           int    `json:"-"`
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	IDToken          string `json:"id_token"`
	TokenType        string `json:"token_type"`
	IssuedTokenType  string `json:"issued_token_type"`
	ExpiresIn        int64  `json:"expires_in"`
	Scope            any    `json:"scope"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
	Raw              string `json:"-"`
}

// Err 把失败的响应变成错误。
func (t *TokenResp) Err() error {
	if t.Status == 200 && t.Error == "" {
		return nil
	}
	return fmt.Errorf("token endpoint %d %s: %.300s", t.Status, t.Error, t.ErrorDescription)
}

// Token 向令牌端点发一个表单。basic 非空时用 client_secret_basic。
func (c *Client) Token(base string, form url.Values, basic []string, hdr map[string]string) (*TokenResp, error) {
	req, _ := http.NewRequest(http.MethodPost, base+"/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if len(basic) == 2 {
		req.SetBasicAuth(url.QueryEscape(basic[0]), url.QueryEscape(basic[1]))
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	tr := &TokenResp{Status: resp.StatusCode, Raw: string(b)}
	_ = json.Unmarshal(b, tr)
	return tr, nil
}

// Redeem 用授权码换令牌。
func (c *Client) Redeem(base, clientID string, a *AuthResult, resource []string) (*TokenResp, error) {
	f := url.Values{"grant_type": {"authorization_code"}, "code": {a.Code}, "redirect_uri": {spec.RedirectURI},
		"client_id": {clientID}, "code_verifier": {a.Verifier}}
	for _, r := range resource {
		f.Add("resource", r)
	}
	return c.Token(base, f, nil, nil)
}

// Refresh 用刷新令牌换新。
func (c *Client) Refresh(base, clientID, rt string) (*TokenResp, error) {
	return c.Token(base, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rt}, "client_id": {clientID}}, nil, nil)
}

// Login 是授权码加 PKCE 的完整一次登录：授权端点在 authBase，兑换在 tokenBase。
func (c *Client) Login(authBase, tokenBase string, o AuthOpts) (*TokenResp, *AuthResult, error) {
	a, err := c.Authorize(authBase, o)
	if err != nil {
		return nil, a, err
	}
	tr, err := c.Redeem(tokenBase, o.ClientID, a, o.Resource)
	if err != nil {
		return nil, a, err
	}
	return tr, a, tr.Err()
}

// GetJSON 取一个 JSON 文档。
func (c *Client) GetJSON(u string) (map[string]any, int, error) {
	resp, err := c.HTTP.Get(u)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	m := map[string]any{}
	_ = json.Unmarshal(b, &m)
	return m, resp.StatusCode, nil
}
