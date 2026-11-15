package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"spike.local/authserverlib/internal/creds"
	"spike.local/authserverlib/internal/kstore"
	"spike.local/authserverlib/internal/spec"
)

// Target 是被测的一组副本。
type Target struct {
	Lib   string
	Env   *Env
	C     *Cluster
	Store *kstore.Store // 测试进程自己的直读客户端，只用来检查对象
	HTTP  *Client
}

// MCPOpts 是外部 MCP 客户端的一次登录。
func MCPOpts(user string) AuthOpts {
	return AuthOpts{ClientID: spec.ClientMCP, User: user, Scopes: []string{"mcp:read", "offline_access"}, Resource: []string{spec.MCPResource}}
}

// MatrctlOpts 是 matrctl 的一次登录。
func MatrctlOpts(user string) AuthOpts {
	return AuthOpts{ClientID: spec.ClientMatrctl, User: user, Scopes: []string{"openid", "offline_access"}}
}

// ---- 验证方矩阵（RFC 0001 §6.1） ----

type verifier struct {
	name string
	f    func(tok string) error
}

func verifiers(tg *Target) []verifier {
	ks := tg.C.Keys
	// 按 §6.1 的顺序：typ，iss、aud 与密钥用途（oidc 环），最后是必带声明。
	access := func(aud string) func(string) error {
		return func(tok string) error {
			_, err := creds.Verify(tok, ks.OIDC.JWKS(), creds.Expect{Typ: creds.TypAccess, Iss: spec.Issuer, Aud: aud, Access: true})
			return err
		}
	}
	agent := func(c string) func(string) error {
		return func(tok string) error {
			_, err := creds.Verify(tok, ks.Assertion.JWKS(), creds.Expect{Typ: creds.TypAssertion, Iss: spec.Issuer, Aud: spec.ClusterAud + c})
			return err
		}
	}
	// 成员 apiserver 的结构化认证不看 typ，只按签发方取公钥、核受众与声明规则（RFC 0001 §6.7）。
	apiserver := func(c string) func(string) error {
		return func(tok string) error {
			v, err := creds.Verify(tok, ks.Direct.JWKS(), creds.Expect{Iss: spec.DirectIssuer, Aud: spec.ClusterAud + c})
			if err != nil {
				return err
			}
			nbf, _ := v.Claims["nbf"].(float64)
			exp, _ := v.Claims["exp"].(float64)
			if v.Str("matr_typ") != "direct" || nbf == 0 || exp-nbf > 900 {
				return fmt.Errorf("claim rules failed")
			}
			if !strings.HasPrefix(v.Str("matr_username"), "matr:") {
				return fmt.Errorf("username prefix")
			}
			return nil
		}
	}
	ext := func(tok string) error {
		_, err := creds.Verify(tok, ks.Ext.JWKS(), creds.Expect{Typ: creds.TypExt, Iss: spec.ExtIssuer, Aud: "matr:ext:" + spec.AssistantExt})
		return err
	}
	c1, c2 := "c-7a1f0e2d", "c-3b9c41aa"
	return []verifier{
		{"/mcp", access(spec.MCPResource)}, {"/apis", access(spec.APIAudience)},
		{"agent(" + c1 + ")", agent(c1)}, {"agent(" + c2 + ")", agent(c2)},
		{"apiserver(" + c1 + ")", apiserver(c1)}, {"apiserver(" + c2 + ")", apiserver(c2)},
		{"ext-backend", ext},
	}
}

// Credentials 签出四类凭据（会话、MCP 令牌、集群断言、直连令牌）与另两种相关令牌，逐个过验证方矩阵。
func Credentials(t *testing.T, tg *Target) map[string]string {
	r := NewRec(t, tg.Lib, "credentials")
	c := tg.HTTP
	b0, b1 := tg.C.Replicas[0].Base, tg.C.Replicas[len(tg.C.Replicas)-1].Base
	ks := tg.C.Keys
	alice := spec.Users["alice"]
	toks := map[string]string{}

	// MCP 访问令牌：外部客户端经授权码 + PKCE + resource。授权端点与兑换在不同副本上。
	mcp, a, err := c.Login(b0, b1, MCPOpts("alice"))
	if r.Check("MCP 令牌：授权码 + PKCE + resource 签发", err == nil, "%v", err) {
		toks["mcp"] = mcp.AccessToken
		if mcp.IDToken != "" {
			toks["id_token(mcp-client)"] = mcp.IDToken
			describe(r, "MCP 客户端拿到的 ID token（scope 不含 openid）", mcp.IDToken)
		}
		r.Val("MCP 客户端的令牌响应是否带 ID token（scope 不含 openid）", mcp.IDToken != "")
		v := describe(r, "MCP 令牌", mcp.AccessToken)
		r.Val("MCP 授权响应参数", keysOf(a.Redirect.Query()))
		r.Check("MCP 令牌：响应带刷新令牌", mcp.RefreshToken != "", "len=%d", len(mcp.RefreshToken))
		if v != nil {
			err := creds.AccessClaims(v.Claims)
			r.Check("MCP 令牌：带 §6.1 的必带声明（cred 为 oidc 时含 auth_time）", err == nil, "cred=%v %v", v.Claims["cred"], err)
			// §6.3：经刷新换来的令牌沿用原来的 auth_time。等过 1 秒，免得 iat 与 auth_time 碰巧相同。
			time.Sleep(1100 * time.Millisecond)
			if rt, err := c.Refresh(b0, spec.ClientMCP, mcp.RefreshToken); err == nil && rt.Err() == nil {
				if nv, err := creds.Parse(rt.AccessToken); err == nil {
					at0, _ := v.Claims["auth_time"].(float64)
					at1, _ := nv.Claims["auth_time"].(float64)
					iat1, _ := nv.Claims["iat"].(float64)
					r.Check("MCP 令牌：刷新后 auth_time 沿用原值（RFC 0001 §6.3）", at0 > 0 && at1 == at0 && iat1 > at0,
						"auth_time 刷新前=%.0f 刷新后=%.0f 新令牌 iat=%.0f", at0, at1, iat1)
				}
			} else {
				r.Check("MCP 令牌：刷新后 auth_time 沿用原值（RFC 0001 §6.3）", false, "refresh: %v %v", err, rt)
			}
		}
	}
	// matrctl 的 oidc 访问令牌（受众为平台 API）。
	ctl, _, err := c.Login(b0, b1, MatrctlOpts("alice"))
	if r.Check("matrctl：oidc 访问令牌签发", err == nil, "%v", err) {
		toks["api"] = ctl.AccessToken
		if v := describe(r, "matrctl 访问令牌", ctl.AccessToken); v != nil {
			err := creds.AccessClaims(v.Claims)
			r.Check("matrctl 令牌：带 §6.1 的必带声明（cred 为 oidc 时含 auth_time）", err == nil, "cred=%v %v", v.Claims["cred"], err)
		}
	}
	// 直连令牌：exec 插件以 oidc 访问令牌按集群换取。
	if ctl != nil {
		for cid, on := range spec.Clusters {
			tr, err := c.Token(b1, url.Values{"grant_type": {spec.GrantTypeTokenExchange}, "client_id": {spec.ClientMatrctl},
				"subject_token": {ctl.AccessToken}, "subject_token_type": {spec.TokenTypeAccess},
				"requested_token_type": {spec.TokenTypeDirect}, "audience": {spec.ClusterAud + cid}}, nil, nil)
			if err != nil {
				r.Check("直连令牌 "+cid, false, "%v", err)
				continue
			}
			if on {
				if r.Check("直连令牌：按集群受众签发 "+cid, tr.Err() == nil, "status=%d issued_token_type=%s %s", tr.Status, tr.IssuedTokenType, tr.ErrorDescription) {
					toks["direct("+cid+")"] = tr.AccessToken
					describe(r, "直连令牌", tr.AccessToken)
				}
			} else {
				r.Check("直连令牌：未开直连的集群拒绝 "+cid, tr.Status >= 400, "status=%d error=%s", tr.Status, tr.Error)
			}
		}
	}
	// 助手委托令牌：按 RFC 0001 §6.5 第 3 步的请求（扩展身份凭据 + 客户端认证，resource 为 MCP 端点），不带 actor_token；
	// 扩展身份凭据按 RFC 0003 §8.3 的声明，不带 scope。两个库下都由网关自己的令牌交换（selfx）承载，见 Build。
	// 库原生的路径（要 actor_token 与 scope 声明）在 Probes 里探测。
	ext, _ := creds.MintExtCredential(ks, spec.AssistantExt, alice, "sid-"+creds.RandomHex(4))
	toks["ext"] = ext
	dl, err := c.Token(b0, DelegatedFormRFC(ext), []string{spec.ClientAssistant, spec.AssistantSecret}, nil)
	if err == nil && r.Check("助手委托令牌：令牌交换签发", dl.Err() == nil, "status=%d %s %s", dl.Status, dl.Error, dl.ErrorDescription) {
		toks["delegated"] = dl.AccessToken
		v := describe(r, "委托令牌", dl.AccessToken)
		if v != nil {
			act, _ := v.Claims["act"].(map[string]any)
			r.Check("委托令牌：带 act 声明且为助手客户端", act != nil && (act["client_id"] == spec.ClientAssistant || act["sub"] == spec.ClientAssistant), "act=%v", v.Claims["act"])
			iat, _ := v.Claims["iat"].(float64)
			exp, _ := v.Claims["exp"].(float64)
			r.Check("委托令牌：有效期 5 分钟（RFC 0001 §6.5 第 5 步）", exp-iat >= 299 && exp-iat <= 300, "exp-iat=%.0f", exp-iat)
			r.Val("委托令牌的有效期（秒；扩展身份凭据本身 60 秒）", exp-iat)
			err := creds.AccessClaims(v.Claims)
			r.Check("委托令牌：带 §6.1 的必带声明（含 act、sid）", err == nil, "%v", err)
		}
		r.Check("委托令牌：不发刷新令牌", dl.RefreshToken == "", "refresh_token len=%d", len(dl.RefreshToken))
	}
	// 集群断言：网关自己签，按集群 ID 受众。
	for cid := range spec.Clusters {
		as, err := creds.MintAssertion(ks, alice, cid, "console", "session", creds.RandomHex(8)+".1")
		r.Check("集群断言：按集群受众签发 "+cid, err == nil, "%v", err)
		toks["assertion("+cid+")"] = as
	}
	// 浏览器会话：加密的不透明 cookie。
	sess, err := creds.SealSession(ks, alice)
	if r.Check("浏览器会话：签发", err == nil, "%v", err) {
		s, err := creds.OpenSession(ks, sess)
		r.Check("浏览器会话：网关能打开，不含组", err == nil && s.UID == alice.UID, "%v", err)
		bad := sess[:len(sess)-2] + "AA"
		_, err = creds.OpenSession(ks, bad)
		r.Check("浏览器会话：篡改后打不开", err != nil, "%v", err)
		toks["session"] = sess
	}

	// 验证方矩阵：每种令牌只被它的那一个验证方接受。
	want := map[string][]string{
		"mcp": {"/mcp"}, "api": {"/apis"}, "delegated": {"/mcp"}, "ext": {"ext-backend"}, "session": {},
		"id_token(mcp-client)": {},
		"direct(c-7a1f0e2d)":   {"apiserver(c-7a1f0e2d)"},
		"assertion(c-7a1f0e2d)": {"agent(c-7a1f0e2d)"}, "assertion(c-3b9c41aa)": {"agent(c-3b9c41aa)"},
	}
	names := make([]string, 0, len(toks))
	for n := range toks {
		names = append(names, n)
	}
	sort.Strings(names)
	matrix := map[string][]string{}
	for _, n := range names {
		acc := []string{}
		reasons := []string{}
		for _, v := range verifiers(tg) {
			if err := v.f(toks[n]); err == nil {
				acc = append(acc, v.name)
			} else if slices.Contains(want[n], v.name) {
				reasons = append(reasons, v.name+": "+err.Error())
			}
		}
		matrix[n] = acc
		r.Check("验证方矩阵："+n, slices.Equal(acc, want[n]), "接受=%v 期望=%v %s", acc, want[n], strings.Join(reasons, "; "))
	}
	r.Val("验证方矩阵", matrix)
	// 放宽 typ 之后再看一遍访问令牌与 ID token：区分它们只剩受众（与声明）时，是否仍只被各自的验证方接受。
	// 两种放宽：只核对签名、iss、aud；另核对 §6.1 的必带声明。
	relaxed, relaxedClaims := map[string][]string{}, map[string][]string{}
	whyNot := map[string]string{}
	for _, n := range []string{"mcp", "api", "delegated", "id_token(mcp-client)"} {
		tok := toks[n]
		if tok == "" {
			continue
		}
		acc, accC := []string{}, []string{}
		for _, aud := range []string{spec.MCPResource, spec.APIAudience} {
			if _, err := creds.Verify(tok, ks.OIDC.JWKS(), creds.Expect{Iss: spec.Issuer, Aud: aud}); err == nil {
				acc = append(acc, aud)
				if _, err := creds.Verify(tok, ks.OIDC.JWKS(), creds.Expect{Iss: spec.Issuer, Aud: aud, Access: true}); err == nil {
					accC = append(accC, aud)
				} else {
					whyNot[n+" @ "+aud] = err.Error()
				}
			}
		}
		relaxed[n], relaxedClaims[n] = acc, accC
	}
	r.Val("不核对 typ、只核对签名与 iss、aud 时 oidc 密钥签的令牌被哪个受众接受", relaxed)
	r.Val("不核对 typ、另核对 §6.1 必带声明时被哪个受众接受", relaxedClaims)
	r.Val("后一种放宽下被拒的原因", whyNot)
	return toks
}

// DelegatedFormRFC 是 RFC 0001 §6.5 第 3 步原文的交换请求：不带 actor_token（工作负载令牌经内部监听端口另行出示）。
func DelegatedFormRFC(ext string) url.Values {
	return url.Values{
		"grant_type": {spec.GrantTypeTokenExchange}, "subject_token": {ext}, "subject_token_type": {spec.TokenTypeExt},
		"resource": {spec.MCPResource}, "scope": {"mcp:read"}, "requested_token_type": {spec.TokenTypeAccess},
	}
}

// DelegatedForm 是库原生承载时的交换请求：在第 3 步之上把工作负载令牌也作为 actor_token 提交（authelia 只从它得出 act）。
func DelegatedForm(ext, workload string) url.Values {
	f := DelegatedFormRFC(ext)
	f.Set("actor_token", workload)
	f.Set("actor_token_type", spec.TokenTypeWorkload)
	return f
}

func keysOf(q url.Values) []string {
	out := []string{}
	for k := range q {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func describe(r *Rec, name, tok string) *creds.Verified {
	v, err := creds.Parse(tok)
	if err != nil {
		r.Val(name+"：解析", err.Error())
		return nil
	}
	claims := []string{}
	for k := range v.Claims {
		claims = append(claims, k)
	}
	sort.Strings(claims)
	r.Val(name+"：头与声明", map[string]any{"typ": v.Typ, "kid": v.KeyID, "iss": v.Claims["iss"], "aud": v.Claims["aud"], "claims": claims})
	return v
}

// ---- 原生能力探测：绕过网关自己的令牌交换（X-Spike-Native），看库本身怎样处理 ----

// Probes 探测令牌交换与规范支持。
func Probes(t *testing.T, tg *Target, toks map[string]string) {
	r := NewRec(t, tg.Lib, "probes")
	c := tg.HTTP
	b := tg.C.Replicas[0].Base
	ks := tg.C.Keys
	alice := spec.Users["alice"]
	native := map[string]string{"X-Spike-Native": "1"}
	basic := []string{spec.ClientAssistant, spec.AssistantSecret}
	show := func(tr *TokenResp, err error) string {
		if err != nil {
			return err.Error()
		}
		s := fmt.Sprintf("status=%d error=%s desc=%.400s", tr.Status, tr.Error, tr.ErrorDescription)
		if tr.AccessToken != "" {
			if v, err := creds.Parse(tr.AccessToken); err == nil {
				iat, _ := v.Claims["iat"].(float64)
				exp, _ := v.Claims["exp"].(float64)
				s += fmt.Sprintf(" typ=%s kid=%s iss=%v aud=%v act=%v exp-iat=%.0f", v.Typ, v.KeyID, v.Claims["iss"], v.Claims["aud"], v.Claims["act"], exp-iat)
			} else {
				s += " (非 JWT)"
			}
		}
		return s
	}

	// 库原生的委托令牌：扩展身份凭据另带 scope 声明（authelia 的上限），工作负载令牌作为 actor_token。
	ext, _ := creds.MintExtCredentialScoped(ks, spec.AssistantExt, alice, "sid-probe", "mcp:read")
	wl, _ := creds.MintWorkload(ks, "system:serviceaccount:matr-ext-assistant:assistant")
	// P1：自定义主体令牌类型 + 自定义 actor 类型 + resource。
	tr, err := c.Token(b, DelegatedForm(ext, wl), basic, native)
	r.Check("库原生：委托令牌（自定义 subject_token_type、actor_token、resource）", err == nil && tr.Status == 200, "%s", show(tr, err))
	if err == nil && tr.AccessToken != "" {
		describe(r, "库原生的委托令牌", tr.AccessToken)
		v, verr := creds.Verify(tr.AccessToken, ks.OIDC.JWKS(), creds.Expect{Typ: creds.TypAccess, Iss: spec.Issuer, Aud: spec.MCPResource, Access: true})
		r.Check("库原生的委托令牌：过 /mcp 的验证方（typ、iss、aud、必带声明）", verr == nil, "%v", verr)
		if v != nil {
			iat, _ := v.Claims["iat"].(float64)
			exp, _ := v.Claims["exp"].(float64)
			r.Check("库原生的委托令牌：有效期 5 分钟（RFC 0001 §6.5 第 5 步）", exp-iat >= 299 && exp-iat <= 300, "exp-iat=%.0f（扩展身份凭据 60 秒）", exp-iat)
		}
	}
	// P1b：按 §6.5 第 3 步原文，不带 actor_token（扩展身份凭据仍带 scope）。
	ext1b, _ := creds.MintExtCredentialScoped(ks, spec.AssistantExt, alice, "sid-probe1b", "mcp:read")
	tr, err = c.Token(b, DelegatedFormRFC(ext1b), basic, native)
	hasAct := false
	if err == nil && tr.AccessToken != "" {
		if v, perr := creds.Parse(tr.AccessToken); perr == nil {
			_, hasAct = v.Claims["act"]
		}
	}
	r.Check("库原生：委托令牌不带 actor_token 时仍带 act", err == nil && tr.Status == 200 && hasAct, "%s", show(tr, err))
	// P1c：扩展身份凭据按 RFC 0003 §8.3 不带 scope 声明（带 actor_token）。
	ext1c, _ := creds.MintExtCredential(ks, spec.AssistantExt, alice, "sid-probe1c")
	tr, err = c.Token(b, DelegatedForm(ext1c, wl), basic, native)
	r.Check("库原生：扩展身份凭据不带 scope 声明时能换出 mcp:read", err == nil && tr.Status == 200, "%s", show(tr, err))
	// P2：通用 jwt 类型的主体令牌，不带 actor；受众用 audience 参数。
	f := url.Values{"grant_type": {spec.GrantTypeTokenExchange}, "subject_token": {ext}, "subject_token_type": {spec.TokenTypeJWT},
		"resource": {spec.MCPResource}, "audience": {spec.MCPResource}, "scope": {"mcp:read"}, "requested_token_type": {spec.TokenTypeAccess}}
	tr, err = c.Token(b, f, basic, native)
	r.Check("库原生：委托令牌（通用 jwt 类型的 subject_token，不带 actor）", err == nil && tr.Status == 200, "%s", show(tr, err))
	// P3：直连令牌，公开客户端 matrctl，自定义 requested_token_type。
	if api := toks["api"]; api != "" {
		f := url.Values{"grant_type": {spec.GrantTypeTokenExchange}, "client_id": {spec.ClientMatrctl}, "subject_token": {api},
			"subject_token_type": {spec.TokenTypeAccess}, "requested_token_type": {spec.TokenTypeDirect}, "audience": {spec.ClusterAud + "c-7a1f0e2d"}}
		tr, err = c.Token(b, f, nil, native)
		r.Check("库原生：直连令牌（公开客户端 matrctl、自定义 requested_token_type、audience）", err == nil && tr.Status == 200, "%s", show(tr, err))
		// P4：同样的请求由机密客户端发起，看库能否签出自定义类型的令牌。
		tr, err = c.Token(b, f, []string{spec.ClientMatrctl, ""}, native)
		r.Check("库原生：直连令牌（matrctl 以 Basic 头带 client_id、空密钥）", err == nil && tr.Status == 200, "%s", show(tr, err))
		// 主体令牌换成扩展身份凭据（自定义类型），由机密客户端 assistant 申请自定义的 requested_token_type。
		ext2, _ := creds.MintExtCredentialScoped(ks, spec.AssistantExt, alice, "sid-probe2", "mcp:read")
		f2 := url.Values{"grant_type": {spec.GrantTypeTokenExchange}, "subject_token": {ext2}, "subject_token_type": {spec.TokenTypeExt},
			"requested_token_type": {spec.TokenTypeDirect}, "audience": {spec.ClusterAud + "c-7a1f0e2d"}}
		tr, err = c.Token(b, f2, basic, native)
		if err == nil && tr.AccessToken != "" {
			describe(r, "库签出的自定义类型令牌", tr.AccessToken)
		}
		r.Check("库原生：自定义 requested_token_type 由机密客户端发起", err == nil && tr.Status == 200, "%s", show(tr, err))
	}

	// RFC 8707：未登记的 resource 应被拒绝。
	o := MCPOpts("alice")
	o.Resource = []string{"https://evil.spike.test/mcp"}
	a, err := c.Authorize(b, o)
	got := ""
	if a != nil && a.Redirect != nil {
		got = a.Redirect.Query().Get("error")
	}
	r.Check("RFC 8707：授权端点拒绝未登记的 resource", err != nil, "err=%v redirect_error=%s", err, got)
	// RFC 8707：令牌端点的 resource 与授权时不同。
	a, err = c.Authorize(b, MCPOpts("alice"))
	if err == nil {
		tr, err := c.Redeem(b, spec.ClientMCP, a, []string{"https://other.spike.test/mcp"})
		r.Check("RFC 8707：令牌端点拒绝与授权时不同的 resource", err == nil && tr.Status >= 400, "%s", show(tr, err))
		if tr != nil && tr.Status == 200 {
			describe(r, "令牌端点换了 resource 之后签出的令牌", tr.AccessToken)
		}
	}
	// RFC 9207：授权响应带 iss。
	a, err = c.Authorize(b, MCPOpts("alice"))
	if err == nil {
		r.Check("RFC 9207：授权响应带 iss 且等于签发方", a.Redirect.Query().Get("iss") == spec.Issuer, "iss=%q params=%v", a.Redirect.Query().Get("iss"), keysOf(a.Redirect.Query()))
	}
	// PKCE：公开客户端不带 code_challenge 应被拒绝。
	o = MCPOpts("alice")
	o.Extra = url.Values{"code_challenge": {""}, "code_challenge_method": {""}}
	a, err = c.Authorize(b, o)
	if err == nil {
		tr, _ := c.Token(b, url.Values{"grant_type": {"authorization_code"}, "code": {a.Code}, "redirect_uri": {spec.RedirectURI}, "client_id": {spec.ClientMCP}}, nil, nil)
		r.Check("PKCE：公开客户端不带 code_challenge 被拒绝", tr != nil && tr.Status >= 400, "授权端点放行，令牌端点 status=%d", tr.Status)
	} else {
		r.Check("PKCE：公开客户端不带 code_challenge 被拒绝", true, "授权端点拒绝：%v", err)
	}
	// CIMD：client_id 是一个 https URL。
	o = MCPOpts("alice")
	o.ClientID = "https://client.spike.test/cimd.json"
	a, err = c.Authorize(b, o)
	r.Check("CIMD：以 URL 形式的 client_id 完成授权", err == nil, "err=%v", err)
	// 发现文档。
	for _, p := range []string{"/.well-known/openid-configuration", "/.well-known/oauth-authorization-server"} {
		m, st, err := c.GetJSON(b + p)
		if err != nil || st != 200 {
			r.Val("发现文档 "+p, fmt.Sprintf("status=%d err=%v", st, err))
			continue
		}
		pick := map[string]any{}
		for _, k := range []string{"issuer", "authorization_response_iss_parameter_supported", "client_id_metadata_document_supported",
			"device_authorization_endpoint", "dpop_signing_alg_values_supported", "grant_types_supported", "registration_endpoint", "jwks_uri", "token_endpoint", "authorization_endpoint"} {
			if v, ok := m[k]; ok {
				pick[k] = v
			}
		}
		r.Val("发现文档 "+p, pick)
	}
}

// ---- 密钥：①–④（RFC 0001 §16 验证 4 本文追加） ----

// Keys 核对多密钥并存、按 kid 选钥、待用密钥只发布、签名经外部接口。密钥环在启动副本前已放进三把 oidc 密钥。
func Keys(t *testing.T, tg *Target, toks map[string]string) {
	r := NewRec(t, tg.Lib, "keys")
	c := tg.HTTP
	ring := tg.C.Keys.OIDC
	want := []string{}
	states := map[string]string{}
	for _, k := range ring.Keys() {
		want = append(want, k.ID)
		states[k.ID] = string(k.State)
	}
	sort.Strings(want)
	r.Val("oidc 密钥环", states)
	m, _, err := c.GetJSON(tg.C.Replicas[0].Base + "/oauth/jwks")
	got := []string{}
	if err == nil {
		b, _ := json.Marshal(m)
		set := jose.JSONWebKeySet{}
		_ = json.Unmarshal(b, &set)
		for _, k := range set.Keys {
			got = append(got, k.KeyID)
		}
	}
	sort.Strings(got)
	r.Check("① 多把密钥并存，/oauth/jwks 发布了环里全部密钥", slices.Equal(got, want), "发布=%v 环=%v", got, want)
	active := ring.Active().ID
	for _, n := range []string{"mcp", "api", "delegated"} {
		if tok := toks[n]; tok != "" {
			v, _ := creds.Parse(tok)
			r.Check("③ 只用在用密钥签名："+n, v != nil && v.KeyID == active, "kid=%s active=%s", v.KeyID, active)
		}
	}
	total := int64(0)
	for _, rp := range tg.C.Replicas {
		d, _, err := c.GetJSON(rp.Base + "/spike/debug")
		if err == nil {
			if calls, ok := d["oidc_sign_calls"].(map[string]any); ok {
				for kid, n := range calls {
					f, _ := n.(float64)
					total += int64(f)
					if kid != active && f > 0 {
						r.Check("③ 待用与已退役密钥不签名", false, "%s 签了 %v 次", kid, f)
					}
				}
			}
		}
	}
	r.Check("④ 库经外部提供的 crypto.Signer 签名（私钥不交给库）", total > 0, "各副本 oidc 在用密钥的签名次数合计=%d", total)
}

// ---- 一次性：授权码并发兑换 ----

// CodeRace 对同一个授权码并发兑换 conc 次，重复 rounds 轮；mode 为 same（全打到一个副本）或 cross（轮流打到各副本）。
func CodeRace(t *testing.T, tg *Target, mode string, rounds, conc int) {
	r := NewRec(t, tg.Lib, "code-race-"+mode)
	c := tg.HTTP
	bases := tg.C.Bases()
	dist := map[string]int{}
	exact := 0
	revoked := 0
	for i := 0; i < rounds; i++ {
		a, err := c.Authorize(bases[0], MCPOpts(fmt.Sprintf("load-cr%s%d", mode, i)))
		if err != nil {
			t.Fatalf("authorize: %v", err)
		}
		type out struct {
			status int
			err    string
			rt     string
		}
		res := make([]out, conc)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for j := 0; j < conc; j++ {
			base := bases[0]
			if mode == "cross" {
				base = bases[j%len(bases)]
			}
			wg.Add(1)
			go func(j int, base string) {
				defer wg.Done()
				<-start
				tr, err := c.Redeem(base, spec.ClientMCP, a, []string{spec.MCPResource})
				if err != nil {
					res[j] = out{status: -1, err: err.Error()}
					return
				}
				res[j] = out{status: tr.Status, err: tr.Error, rt: tr.RefreshToken}
			}(j, base)
		}
		close(start)
		wg.Wait()
		ok, winnerRT := 0, ""
		for _, o := range res {
			dist[fmt.Sprintf("%d %s", o.status, o.err)]++
			if o.status == 200 {
				ok++
				winnerRT = o.rt
			}
		}
		if ok == 1 {
			exact++
		} else {
			t.Errorf("round %d: %d successes", i, ok)
		}
		if winnerRT != "" {
			tr, err := c.Refresh(bases[0], spec.ClientMCP, winnerRT)
			if err == nil && tr.Status != 200 {
				revoked++
			}
		}
	}
	r.Check(fmt.Sprintf("一次性：%d 个副本、并发 %d 次兑换同一个授权码，恰好 1 次成功（%s，%d 轮）", len(bases), conc, mode, rounds), exact == rounds, "恰好 1 次成功的轮数=%d/%d", exact, rounds)
	r.Val("各响应的分布（状态码 错误）", dist)
	r.Val("重复兑换之后胜出者的授权被撤销的轮数", fmt.Sprintf("%d/%d", revoked, rounds))
}

// ---- 轮换：刷新令牌并发刷新、宽限期、重放 ----

// RefreshRace 核对 RFC 0001 §8.2 的第 3 条与判定表。
func RefreshRace(t *testing.T, tg *Target, rounds, conc int) {
	r := NewRec(t, tg.Lib, "refresh-race")
	c := tg.HTTP
	bases := tg.C.Bases()
	exact, intact := 0, 0
	dist := map[string]int{}
	for i := 0; i < rounds; i++ {
		tr, _, err := c.Login(bases[0], bases[1%len(bases)], MCPOpts(fmt.Sprintf("load-rr%d", i)))
		if err != nil {
			t.Fatalf("login: %v", err)
		}
		rt0 := tr.RefreshToken
		res := make([]*TokenResp, conc)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for j := 0; j < conc; j++ {
			wg.Add(1)
			go func(j int) {
				defer wg.Done()
				<-start
				res[j], _ = c.Refresh(bases[j%len(bases)], spec.ClientMCP, rt0)
			}(j)
		}
		close(start)
		wg.Wait()
		ok, rt1 := 0, ""
		for _, x := range res {
			if x == nil {
				dist["transport error"]++
				continue
			}
			dist[fmt.Sprintf("%d %s", x.Status, x.Error)]++
			if x.Status == 200 {
				ok++
				rt1 = x.RefreshToken
			}
		}
		if ok == 1 {
			exact++
		} else {
			t.Errorf("round %d: %d successes", i, ok)
		}
		// 败者的请求不应撤销整族：胜者拿到的新一代仍可用。
		if rt1 != "" {
			if x, err := c.Refresh(bases[2%len(bases)], spec.ClientMCP, rt1); err == nil && x.Status == 200 {
				intact++
			}
		}
	}
	r.Check(fmt.Sprintf("轮换：并发 %d 次刷新同一个刷新令牌，恰好 1 次成功（%d 轮）", conc, rounds), exact == rounds, "恰好 1 次成功的轮数=%d/%d", exact, rounds)
	r.Val("并发刷新各响应的分布（状态码 错误）", dist)
	loserClear := true
	for k := range dist {
		if !strings.HasPrefix(k, "200") && !strings.HasPrefix(k, "400 invalid_grant") && !strings.HasPrefix(k, "400 invalid_request") {
			loserClear = false
		}
	}
	r.Check("轮换：败者得到明确的错误（400，invalid_grant 或 invalid_request）", loserClear, "%v", dist)
	r.Check("轮换：败者不触发整族撤销（胜者的新一代仍可用）", intact == rounds, "%d/%d", intact, rounds)

	// 判定表逐行核对。
	tr, _, err := c.Login(bases[0], bases[0], MCPOpts("load-rrtable"))
	if err != nil {
		t.Fatal(err)
	}
	rt0 := tr.RefreshToken
	x1, _ := c.Refresh(bases[0], spec.ClientMCP, rt0)
	if x1 == nil || x1.Status != 200 {
		t.Fatalf("refresh: %+v", x1)
	}
	rt1 := x1.RefreshToken
	// 上一代、10 秒内：只拒绝，不撤销。
	g, _ := c.Refresh(bases[1%len(bases)], spec.ClientMCP, rt0)
	r.Check("判定表：上一代且距轮换不到 10 秒，只拒绝", g.Status >= 400, "status=%d %s", g.Status, g.Error)
	x2, _ := c.Refresh(bases[2%len(bases)], spec.ClientMCP, rt1)
	r.Check("判定表：上述重试之后整族仍有效", x2 != nil && x2.Status == 200, "status=%d %s", x2.Status, x2.Error)
	rt2 := x2.RefreshToken
	// 族 ID 存在但哪一代都不匹配：只拒绝，不删族。
	forged := forgeSibling(rt2)
	if forged != "" {
		f, _ := c.Refresh(bases[0], spec.ClientMCP, forged)
		r.Check("判定表：族存在而哪一代都不匹配，只拒绝", f.Status >= 400, "status=%d %s", f.Status, f.Error)
	}
	x3, _ := c.Refresh(bases[0], spec.ClientMCP, rt2)
	r.Check("判定表：伪造令牌之后整族仍有效", x3 != nil && x3.Status == 200, "status=%d %s", x3.Status, x3.Error)
	rt3 := x3.RefreshToken
	// 授权记录只存最近 3 代（RFC 0001 §8.2）：此时是 [rt3, rt2, rt1]，rt0 已不在记录里。
	o0, _ := c.Refresh(bases[1%len(bases)], spec.ClientMCP, rt0)
	x4a, _ := c.Refresh(bases[0], spec.ClientMCP, rt3)
	r.Check("判定表：落后超过 3 代的令牌按“哪一代都不匹配”处理，只拒绝", o0.Status >= 400 && x4a != nil && x4a.Status == 200, "rt0 status=%d；之后最新一代 status=%d", o0.Status, x4a.Status)
	rt4 := x4a.RefreshToken
	// 更早的某一代（rt2：记录里是 [rt4, rt3, rt2]）：判为重放，删除整族。
	p, _ := c.Refresh(bases[1%len(bases)], spec.ClientMCP, rt2)
	r.Check("判定表：更早的一代（记录里的第 3 代）判为重放，被拒绝", p.Status >= 400, "status=%d %s", p.Status, p.Error)
	x4, _ := c.Refresh(bases[2%len(bases)], spec.ClientMCP, rt4)
	r.Check("判定表：重放之后整族作废（最新一代也不能用）", x4 != nil && x4.Status >= 400, "status=%d %s", x4.Status, x4.Error)

	// 上一代、超过 10 秒：判为重放。
	tr, _, err = c.Login(bases[0], bases[0], MCPOpts("load-rrgrace"))
	if err != nil {
		t.Fatal(err)
	}
	y1, _ := c.Refresh(bases[0], spec.ClientMCP, tr.RefreshToken)
	time.Sleep(spec.RefreshGrace + 2*time.Second)
	y2, _ := c.Refresh(bases[1%len(bases)], spec.ClientMCP, tr.RefreshToken)
	y3, _ := c.Refresh(bases[2%len(bases)], spec.ClientMCP, y1.RefreshToken)
	r.Check("判定表：上一代且超过 10 秒，判为重放并作废整族", y2.Status >= 400 && y3.Status >= 400, "上一代 status=%d，最新一代 status=%d", y2.Status, y3.Status)
}

// forgeSibling 把刷新令牌的随机串部分换掉，保留族 ID（两个原型的令牌格式都是 <族 ID>.<随机串>）。
func forgeSibling(rt string) string {
	i := strings.LastIndexByte(rt, '.')
	if i <= 0 {
		return ""
	}
	return rt[:i+1] + creds.RandomHex(24)
}

// ---- 对照实验：读走落后的缓存 ----

// LaggedControl 在“读走落后 lag 的 watch 缓存”的副本上重复跨副本的兑换与刷新，说明读取路径为什么必须直读。
func LaggedControl(t *testing.T, tg *Target, lag time.Duration) {
	r := NewRec(t, tg.Lib, "lagged-control")
	c := tg.HTTP
	bases := tg.C.Bases()
	fails := 0
	n := 10
	for i := 0; i < n; i++ {
		a, err := c.Authorize(bases[0], MCPOpts(fmt.Sprintf("load-lag%d", i)))
		if err != nil {
			t.Fatal(err)
		}
		tr, _ := c.Redeem(bases[1], spec.ClientMCP, a, []string{spec.MCPResource})
		if tr.Status != 200 {
			fails++
		}
	}
	r.Check(fmt.Sprintf("对照：读缓存落后 %s 时，刚签发的授权码在另一副本上立即兑换", lag), true, "失败 %d/%d（直读时应为 0）", fails, n)
	r.Val("对照：跨副本立即兑换失败数", fails)
	// 刷新：授权码签发后等缓存追上再兑换；然后在 r0 上轮换，立即在 r1 上用新的一代。
	a, err := c.Authorize(bases[0], MCPOpts("load-lagrt"))
	if err != nil {
		r.Check("对照：授权", false, "%v", err)
		return
	}
	time.Sleep(lag + time.Second)
	tr, err := c.Redeem(bases[0], spec.ClientMCP, a, []string{spec.MCPResource})
	if err != nil || tr.Status != 200 {
		r.Check("对照：等缓存追上之后兑换", false, "%v %+v", err, tr)
		return
	}
	time.Sleep(lag + time.Second)
	x1, _ := c.Refresh(bases[0], spec.ClientMCP, tr.RefreshToken)
	x2, _ := c.Refresh(bases[1], spec.ClientMCP, x1.RefreshToken)
	r.Check("对照：r0 轮换后立即在 r1 上用新的一代", true, "r0 status=%d；r1 status=%d %s（直读时应为 200）", x1.Status, x2.Status, x2.Error)
	r.Val("对照：轮换后跨副本立即刷新的状态码", x2.Status)
	// 再用上一代在 r1 上试：r1 的缓存把它当成当前一代，比较并交换会因 resourceVersion 过期而失败。
	time.Sleep(lag + time.Second)
	x3, _ := c.Refresh(bases[0], spec.ClientMCP, x1.RefreshToken)
	if x3 != nil && x3.Status == 200 {
		x4, _ := c.Refresh(bases[1], spec.ClientMCP, x1.RefreshToken)
		x5, _ := c.Refresh(bases[0], spec.ClientMCP, x3.RefreshToken)
		r.Val("对照：r0 再轮换后立即在 r1 上用上一代，再在 r0 上用最新一代", fmt.Sprintf("r1(上一代) status=%d %s；r0(最新) status=%d %s", x4.Status, x4.Error, x5.Status, x5.Error))
	}
}

// DirectControl 是同样的步骤在直读的副本上的结果（与 LaggedControl 对照）。
func DirectControl(t *testing.T, tg *Target) {
	r := NewRec(t, tg.Lib, "direct-read")
	c := tg.HTTP
	bases := tg.C.Bases()
	fails := 0
	n := 10
	for i := 0; i < n; i++ {
		a, err := c.Authorize(bases[0], MCPOpts(fmt.Sprintf("load-dr%d", i)))
		if err != nil {
			t.Fatal(err)
		}
		tr, _ := c.Redeem(bases[1], spec.ClientMCP, a, []string{spec.MCPResource})
		if tr.Status != 200 {
			fails++
		}
	}
	r.Check("直读：刚签发的授权码在另一副本上立即兑换", fails == 0, "失败 %d/%d", fails, n)
	tr, _, err := c.Login(bases[0], bases[0], MCPOpts("load-drrt"))
	if err != nil {
		t.Fatal(err)
	}
	x1, _ := c.Refresh(bases[0], spec.ClientMCP, tr.RefreshToken)
	x2, _ := c.Refresh(bases[1], spec.ClientMCP, x1.RefreshToken)
	r.Check("直读：r0 轮换后立即在 r1 上用新的一代", x2.Status == 200, "r1 status=%d %s", x2.Status, x2.Error)
	// 授权进行到一半换副本（authorize、登录、回调各在一个副本上）。
	o := MCPOpts("load-drhop")
	o.Hop = bases[1:]
	a, err := c.Authorize(bases[0], o)
	r.Check("进行中的授权请求不依赖副本（各跳落在不同副本）", err == nil, "hops=%v err=%v", func() []string {
		if a == nil {
			return nil
		}
		return a.Hops
	}(), err)
}

// ---- 上限与 TTL ----

// Limits 核对每（用户, 客户端）的软上限、全局对象数上限与到期回收。
func Limits(t *testing.T, tg *Target) {
	r := NewRec(t, tg.Lib, "limits")
	c := tg.HTTP
	b := tg.C.Replicas[0].Base
	ctx := context.Background()
	st := tg.Store
	// 每（用户, 客户端）至多 5 条。
	for i := 0; i < 7; i++ {
		if _, _, err := c.Login(b, b, MCPOpts("load-cap")); err != nil {
			t.Fatal(err)
		}
	}
	list := &kstore.OAuthGrantList{}
	_ = st.Client().List(ctx, list, clientInNS(), labelsFor("load-cap"))
	r.Check("软上限：同一（用户, 客户端）登录 7 次后授权记录至多 5 条", len(list.Items) <= spec.MaxGrantsPerUserClient, "条数=%d", len(list.Items))

	// 全局上限：把 ResourceQuota 调到当前用量，新的授权应失败，不淘汰别人的记录。
	before := countGrants(ctx, st)
	q := map[string]string{}
	for k, v := range DefaultQuota {
		q[k] = v
	}
	q["count/oauthgrants.iam.matrspace.com"] = fmt.Sprint(before)
	if err := SetQuota(ctx, tg.Env.K, q); err != nil {
		t.Fatal(err)
	}
	tr, _, err := c.Login(b, b, MCPOpts("load-quota"))
	status, e := 0, ""
	if tr != nil {
		status, e = tr.Status, tr.Error
	}
	after := countGrants(ctx, st)
	r.Check("全局上限：授权记录到上限时新的授权被拒绝", err != nil, "status=%d error=%s err=%v", status, e, err)
	r.Check("全局上限：不淘汰别人的记录", after == before, "之前=%d 之后=%d", before, after)
	// 授权码到上限：授权端点失败。
	q["count/oauthgrants.iam.matrspace.com"] = DefaultQuota["count/oauthgrants.iam.matrspace.com"]
	codes := &kstore.OAuthAuthorizationCodeList{}
	_ = st.Client().List(ctx, codes, clientInNS())
	q["count/oauthauthorizationcodes.iam.matrspace.com"] = fmt.Sprint(len(codes.Items))
	if err := SetQuota(ctx, tg.Env.K, q); err != nil {
		t.Fatal(err)
	}
	a, err := c.Authorize(b, MCPOpts("load-quota2"))
	detail := fmt.Sprintf("err=%v", err)
	if a != nil {
		detail += fmt.Sprintf(" status=%d body=%.200s", a.Status, a.Body)
	}
	r.Check("全局上限：授权码到上限时授权端点失败", err != nil, "%s", detail)
	if err := SetQuota(ctx, tg.Env.K, DefaultQuota); err != nil {
		t.Fatal(err)
	}
	// 到期回收。
	now := time.Now()
	n0 := countGrants(ctx, st)
	_, _, _, _ = st.GC(ctx, now) // 先清掉已有的过期对象
	expired := st.NewGrant("expired-"+creds.RandomHex(4), kstore.GrantSpec{ClientID: spec.ClientMCP, Subject: "matr:user:load-gc", RequestID: "x",
		Generations: []kstore.Generation{{Hash: "h"}}, IdleExpiresAt: metav1Time(now.Add(-time.Minute)), AbsoluteExpiresAt: metav1Time(now.Add(time.Hour)), Request: "{}"})
	if err := st.CreateGrant(ctx, expired); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateCode(ctx, kstore.Hash("gc-"+creds.RandomHex(4)), kstore.CodeSpec{ClientID: spec.ClientMCP, RequestID: "x", ExpiresAt: metav1Time(now.Add(-time.Second)), Request: "{}"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.Revoke(ctx, "Token", "gc-"+creds.RandomHex(4), now.Add(-time.Second), "test"); err != nil {
		t.Fatal(err)
	}
	cs, gs, rs, err := st.GC(ctx, time.Now())
	r.Check("TTL：到期的授权码、授权记录、撤销条目被回收", err == nil && cs >= 1 && gs >= 1 && rs >= 1, "codes=%d grants=%d revocations=%d err=%v", cs, gs, rs, err)
	n1 := countGrants(ctx, st)
	r.Check("TTL：未到期的授权记录保留", n1 >= n0-gs, "回收前=%d 回收后=%d", n0, n1)
}

// ---- 负载 ----

// LoadOpts 是负载参数（RFC 0001 §8.2 第 4 条：每秒 20 次登录加每秒 50 次刷新，持续 10 分钟）。
type LoadOpts struct {
	Duration      time.Duration
	LoginsPerSec  int
	RefreshPerSec int
	Warm          int
}

// Load 跑负载并核对 P99 与 etcd 增长。
func Load(t *testing.T, tg *Target, o LoadOpts) {
	name := "load"
	if EtcdFsync() {
		name = "load-fsync" // etcd 不带 --unsafe-no-fsync，结果另存
	}
	r := NewRec(t, tg.Lib, name)
	c := tg.HTTP
	ctx := context.Background()
	st := tg.Store
	r.Val("参数", map[string]any{"duration": o.Duration.String(), "logins_per_sec": o.LoginsPerSec, "refresh_per_sec": o.RefreshPerSec, "replicas": len(tg.C.Replicas), "warm": o.Warm,
		"etcd_unsafe_no_fsync": !EtcdFsync()})

	var mu sync.Mutex
	pool := []string{}
	put := func(rt string) { mu.Lock(); pool = append(pool, rt); mu.Unlock() }
	take := func() string {
		mu.Lock()
		defer mu.Unlock()
		if len(pool) == 0 {
			return ""
		}
		i := len(pool) / 2
		rt := pool[i]
		pool[i] = pool[len(pool)-1]
		pool = pool[:len(pool)-1]
		return rt
	}
	var seq int64
	var seqMu sync.Mutex
	nextUser := func() string {
		seqMu.Lock()
		defer seqMu.Unlock()
		seq++
		return fmt.Sprintf("load-u%d", seq)
	}
	// 预热：先攒一池刷新令牌。
	var wg sync.WaitGroup
	sem := make(chan struct{}, 32)
	for i := 0; i < o.Warm; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			if tr, _, err := c.Login(tg.C.Pick(), tg.C.Pick(), MCPOpts(nextUser())); err == nil {
				put(tr.RefreshToken)
			}
		}()
	}
	wg.Wait()
	_, _, _, _ = st.GC(ctx, time.Now())
	db0, use0, rev0, err := tg.Env.EtcdSize(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	g0 := countGrants(ctx, st)
	r.Val("开始时（压缩后）", map[string]any{"db_size": db0, "db_in_use": use0, "revision": rev0, "grants": g0})

	lat := map[string]*Hist{"authorize": {}, "token:code": {}, "token:refresh": {}, "token:all": {}}
	var errMu sync.Mutex
	errs := map[string]int{}
	addErr := func(k string) { errMu.Lock(); errs[k]++; errMu.Unlock() }
	stop := make(chan struct{})
	gcStop := make(chan struct{})
	var gcWG sync.WaitGroup
	gcWG.Add(1)
	go func() { // 回收控制器的替身：每 10 秒回收一次到期对象。
		defer gcWG.Done()
		tk := time.NewTicker(10 * time.Second)
		defer tk.Stop()
		for {
			select {
			case <-gcStop:
				return
			case <-tk.C:
				_, _, _, _ = st.GC(ctx, time.Now())
			}
		}
	}()
	var inflight sync.WaitGroup
	login := func() {
		defer inflight.Done()
		t0 := time.Now()
		a, err := c.Authorize(tg.C.Pick(), MCPOpts(nextUser()))
		lat["authorize"].Add(time.Since(t0))
		if err != nil {
			addErr("authorize: " + trim(err.Error()))
			return
		}
		t1 := time.Now()
		tr, err := c.Redeem(tg.C.Pick(), spec.ClientMCP, a, []string{spec.MCPResource})
		d := time.Since(t1)
		lat["token:code"].Add(d)
		lat["token:all"].Add(d)
		if err != nil || tr.Status != 200 {
			addErr(fmt.Sprintf("token:code %v", errOf(tr, err)))
			return
		}
		put(tr.RefreshToken)
	}
	refresh := func() {
		defer inflight.Done()
		rt := take()
		if rt == "" {
			addErr("refresh: pool empty")
			return
		}
		t0 := time.Now()
		tr, err := c.Refresh(tg.C.Pick(), spec.ClientMCP, rt)
		d := time.Since(t0)
		lat["token:refresh"].Add(d)
		lat["token:all"].Add(d)
		if err != nil || tr.Status != 200 {
			addErr(fmt.Sprintf("token:refresh %v", errOf(tr, err)))
			return
		}
		put(tr.RefreshToken)
	}
	ticker := func(rate int, f func()) {
		iv := time.Second / time.Duration(rate)
		tk := time.NewTicker(iv)
		defer tk.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tk.C:
				inflight.Add(1)
				go f()
			}
		}
	}
	start := time.Now()
	go ticker(o.LoginsPerSec, login)
	go ticker(o.RefreshPerSec, refresh)
	// 每分钟记一次进度。
	prog := []map[string]any{}
	for time.Since(start) < o.Duration {
		time.Sleep(min(time.Minute, o.Duration-time.Since(start)))
		prog = append(prog, map[string]any{"t": time.Since(start).Round(time.Second).String(), "token_p99_ms": lat["token:all"].Pct(99),
			"grants": fastCount(ctx, st, &kstore.OAuthGrantList{}), "codes": fastCount(ctx, st, &kstore.OAuthAuthorizationCodeList{})})
		t.Logf("progress %v", prog[len(prog)-1])
	}
	close(stop)
	inflight.Wait()
	elapsed := time.Since(start)
	close(gcStop)
	gcWG.Wait()
	r.Val("进度", prog)
	summary := map[string]any{}
	for k, h := range lat {
		summary[k] = h.Summary()
	}
	r.Val("延迟（毫秒）", summary)
	r.Val("错误", errs)
	p99 := lat["token:all"].Pct(99)
	r.Check("负载：令牌端点 P99 不超过 300 毫秒", p99 <= 300, "P99=%.1fms（兑换 %.1fms，刷新 %.1fms），请求数=%d，时长=%s", p99, lat["token:code"].Pct(99), lat["token:refresh"].Pct(99), lat["token:all"].N(), elapsed.Round(time.Second))
	totalErr := 0
	for _, n := range errs {
		totalErr += n
	}
	r.Check("负载：没有失败的请求", totalErr == 0, "失败=%d %v", totalErr, errs)
	if m, err := tg.Env.EtcdDiskMetrics(ctx); err == nil {
		r.Val("etcd 磁盘指标（全程累计）", m)
	} else {
		r.Val("etcd 磁盘指标（全程累计）", err.Error())
	}

	// etcd：回收到期对象、压缩之后的增长。
	_, _, _, _ = st.GC(ctx, time.Now())
	db1, use1, rev1, err := tg.Env.EtcdSize(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	g1, c1, v1 := countGrants(ctx, st), countCodes(ctx, st), countRevs(ctx, st)
	gb, gn, _ := tg.Env.EtcdPrefixBytes(ctx, "/registry/iam.matrspace.com/oauthgrants/")
	cb, cn, _ := tg.Env.EtcdPrefixBytes(ctx, "/registry/iam.matrspace.com/oauthauthorizationcodes/")
	rb, rn, _ := tg.Env.EtcdPrefixBytes(ctx, "/registry/iam.matrspace.com/revocations/")
	avg := func(b, n int64) int64 {
		if n == 0 {
			return 0
		}
		return b / n
	}
	r.Val("结束时（回收与压缩后）", map[string]any{"db_size": db1, "db_in_use": use1, "revision": rev1, "grants": g1, "codes": c1, "revocations": v1})
	r.Val("对象的平均字节数（etcd 键加值）", map[string]any{"grant": avg(gb, gn), "code": avg(cb, cn), "revocation": avg(rb, rn)})
	// 一条授权记录的大小拆分：spec.request（库的请求序列化）、managedFields、其余。
	gl := &kstore.OAuthGrantList{}
	if err := st.Client().List(ctx, gl, clientInNS(), client.Limit(1)); err == nil && len(gl.Items) == 1 {
		g := gl.Items[0]
		whole, _ := json.Marshal(g)
		mf, _ := json.Marshal(g.ManagedFields)
		r.Val("一条授权记录的 JSON 字节数拆分", map[string]any{"whole": len(whole), "spec.request": len(g.Spec.Request), "managedFields": len(mf), "rest": len(whole) - len(g.Spec.Request) - len(mf)})
	}
	// 整理碎片（defrag）之后的大小：bbolt 页面填满之后的实际数据量，供与 §8.1 的估算对照。
	if dsz, err := tg.Env.EtcdDefragSize(ctx); err == nil {
		r.Val("整理碎片之后的 etcd 数据库大小（字节）", map[string]any{"after_defrag": dsz, "start_in_use": use0})
	}
	growth := use1 - use0
	budget := int64(23 << 20) // §8.1：授权记录 20 MiB + 撤销条目 3 MiB（授权码可忽略）
	r.Check("负载：压缩后 etcd 在用大小的增长在 §8.1 的预算内（23 MiB）", growth <= budget, "增长=%.1f MiB（%d → %d 字节），本轮新增授权记录=%d", float64(growth)/(1<<20), use0, use1, g1-g0)
	per := avg(gb, gn)
	r.Check("负载：按实测对象大小外推，2 万条授权记录不超过 20 MiB", per*20000 <= 20<<20, "每条 %d 字节 × 20000 = %.1f MiB", per, float64(per*20000)/(1<<20))
	// 写入量。
	writes := map[string]float64{}
	for _, rp := range tg.C.Replicas {
		d, _, err := c.GetJSON(rp.Base + "/spike/debug")
		if err == nil {
			if s, ok := d["store"].(map[string]any); ok {
				for k, v := range s {
					f, _ := v.(float64)
					writes[k] += f
				}
			}
		}
	}
	r.Val("各副本存储操作合计（含预热与回收以外的全部请求）", writes)
}

func errOf(tr *TokenResp, err error) string {
	if err != nil {
		return trim(err.Error())
	}
	return fmt.Sprintf("%d %s %s", tr.Status, tr.Error, trim(tr.ErrorDescription))
}

func trim(s string) string {
	if len(s) > 120 {
		return s[:120]
	}
	return s
}

// Hist 收集延迟。
type Hist struct {
	mu sync.Mutex
	v  []float64
}

// Add 记一次。
func (h *Hist) Add(d time.Duration) {
	h.mu.Lock()
	h.v = append(h.v, float64(d.Microseconds())/1000)
	h.mu.Unlock()
}

// N 是次数。
func (h *Hist) N() int { h.mu.Lock(); defer h.mu.Unlock(); return len(h.v) }

// Pct 返回百分位（毫秒）。
func (h *Hist) Pct(p float64) float64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.v) == 0 {
		return 0
	}
	s := append([]float64(nil), h.v...)
	sort.Float64s(s)
	i := int(float64(len(s))*p/100+0.5) - 1
	if i < 0 {
		i = 0
	}
	if i >= len(s) {
		i = len(s) - 1
	}
	return s[i]
}

// Summary 返回 n、P50、P95、P99、最大值。
func (h *Hist) Summary() map[string]any {
	return map[string]any{"n": h.N(), "p50": h.Pct(50), "p95": h.Pct(95), "p99": h.Pct(99), "max": h.Pct(100)}
}
