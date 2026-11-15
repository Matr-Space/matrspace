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

// Package probe 实现两步探测（RFC 0001 §9.3）与运行期拒绝的分类，也提供直接以 impersonator 身份
// 发请求的小工具（不经网关与 agent），供功能用例与规模测量使用。
package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	authnv1 "k8s.io/api/authentication/v1"
	authzv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"spike.local/impersonation/pkg/common"
	"spike.local/impersonation/pkg/headers"
	"spike.local/impersonation/pkg/tokens"
)

// Imp 是一次 impersonation 的内容。
type Imp struct {
	User   string
	UID    string
	Groups []string
	Extra  map[string][]string
}

// Result 是一次请求的结果。
type Result struct {
	Code     int             `json:"code"`
	Reason   string          `json:"reason,omitempty"`
	Message  string          `json:"message,omitempty"`
	Details  json.RawMessage `json:"details,omitempty"`
	Body     []byte          `json:"-"`
	AuditID  string          `json:"auditID,omitempty"`
	Duration time.Duration   `json:"-"`
}

// Do 以 token 发请求；imp 为空时不带 impersonation。
func Do(ctx context.Context, up *common.Upstream, token string, imp *Imp, method, path string, body []byte, auditID string) (*Result, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, up.URL.String()+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
		if method == http.MethodPatch {
			req.Header.Set("Content-Type", "application/merge-patch+json")
		}
	}
	if auditID != "" {
		req.Header.Set("Audit-ID", auditID)
	}
	if imp != nil {
		req.Header.Set("Impersonate-User", imp.User)
		if imp.UID != "" {
			req.Header.Set("Impersonate-Uid", imp.UID)
		}
		for _, g := range imp.Groups {
			req.Header.Add("Impersonate-Group", g)
		}
		for k, vs := range imp.Extra {
			for _, v := range vs {
				req.Header.Add("Impersonate-Extra-"+headers.EscapeExtraKey(k), v)
			}
		}
	}
	start := time.Now()
	resp, err := up.H2.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	r := &Result{Code: resp.StatusCode, Body: b, AuditID: resp.Header.Get("Audit-Id"), Duration: time.Since(start)}
	if resp.StatusCode >= 400 {
		var st metav1.Status
		if json.Unmarshal(b, &st) == nil {
			r.Reason, r.Message = string(st.Reason), st.Message
			if st.Details != nil {
				r.Details, _ = json.Marshal(st.Details)
			}
		} else {
			r.Message = strings.TrimSpace(string(b))
		}
	}
	return r, nil
}

// Classify 按被拒请求返回的 status 分类（RFC 0001 §9.3 运行期的拒绝）。
func Classify(r *Result) string {
	if r.Code != http.StatusForbidden {
		return "not-forbidden"
	}
	var d struct {
		Group string `json:"group"`
		Kind  string `json:"kind"`
		Name  string `json:"name"`
	}
	_ = json.Unmarshal(r.Details, &d)
	switch {
	case strings.Contains(r.Message, "cannot impersonate:user-info") && d.Group == "authentication.k8s.io":
		// 受限模式在“可模拟谁”一步拒绝：指向具体的组、附加信息键值、用户或 UID。
		return "value-not-allowed:" + d.Kind + "/" + d.Name
	case strings.Contains(r.Message, "cannot impersonate-on:user-info:"):
		// 受限模式在“模拟时可做什么”一步拒绝：上限不含这个动作。
		return "action-not-allowed:" + d.Kind
	case strings.Contains(r.Message, "cannot impersonate resource"):
		// 旧过滤器（特性门控关闭）或受限模式不适用时的旧动词检查。
		return "legacy-impersonate-denied:" + d.Group + "/" + d.Kind
	case strings.Contains(r.Message, "impersonating the system:masters group is not allowed"),
		strings.Contains(r.Message, "is not allowed"):
		return "constrained-sanity:" + r.Message
	default:
		return "forbidden-other"
	}
}

// Main 是 probe 子命令。
func Main(ctx context.Context, fs *flag.FlagSet, args []string) error {
	kc := fs.String("kubeconfig", "", "matr-agent 身份的 kubeconfig（为 impersonator 取令牌）")
	ns := fs.String("namespace", "matr-system", "")
	consoleSA := fs.String("console", "matr-impersonator-console", "")
	mcpSA := fs.String("mcp", "matr-impersonator-mcp", "")
	group := fs.String("probe-group", "matr:authenticated", "探测身份的组（须在组清单里）")
	path := fs.String("path", "member", "")
	_ = fs.Parse(args)
	rc, err := common.LoadConfig(*kc)
	if err != nil {
		return err
	}
	up, err := common.NewUpstream(rc)
	if err != nil {
		return err
	}
	ts := &tokens.Source{Client: common.Clientset(rc), Namespace: *ns}
	ctok, err := ts.Token(ctx, *consoleSA)
	if err != nil {
		return err
	}
	mtok, err := ts.Token(ctx, *mcpSA)
	if err != nil {
		return err
	}
	out := map[string]any{}

	// 第 1 步：console 身份问自己是否有两类受限动词。RBAC 只把它们当作字符串求值，与特性门控无关。
	cs := kubernetes.NewForConfigOrDie(common.WithToken(rc, ctok))
	ask := func(verb, group, res string) (bool, string, error) {
		r, err := cs.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authzv1.SelfSubjectAccessReview{
			Spec: authzv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &authzv1.ResourceAttributes{Verb: verb, Group: group, Resource: res}},
		}, metav1.CreateOptions{})
		if err != nil {
			return false, "", err
		}
		return r.Status.Allowed, r.Status.Reason, nil
	}
	a1, _, err := ask("impersonate:user-info", "authentication.k8s.io", "users")
	if err != nil {
		return err
	}
	a2, _, err := ask("impersonate-on:user-info:create", "authentication.k8s.io", "selfsubjectreviews")
	if err != nil {
		return err
	}
	legacy, _, _ := ask("impersonate", "", "users")
	step1 := a1 && a2
	out["step1"] = map[string]any{"impersonate:user-info users": a1, "impersonate-on:user-info:create selfsubjectreviews": a2, "legacy impersonate users": legacy, "allowed": step1}

	// 第 2 步：以 console 身份模拟固定的探测身份，调用 SelfSubjectReview，核对用户名、组、附加信息原样到达。
	probeImp := &Imp{User: "matr:user:probe", UID: "probe-uid", Groups: []string{*group},
		Extra: map[string][]string{headers.KeyChannel: {"console"}, headers.KeyCredential: {"session"}, headers.KeyPath: {*path}}}
	ssr, _ := json.Marshal(&authnv1.SelfSubjectReview{TypeMeta: metav1.TypeMeta{APIVersion: "authentication.k8s.io/v1", Kind: "SelfSubjectReview"}})
	r2, err := Do(ctx, up, ctok, probeImp, http.MethodPost, "/apis/authentication.k8s.io/v1/selfsubjectreviews", ssr, "")
	if err != nil {
		return err
	}
	step2 := map[string]any{"code": r2.Code, "class": Classify(r2), "message": r2.Message}
	echoOK := false
	if r2.Code == 201 {
		var got authnv1.SelfSubjectReview
		_ = json.Unmarshal(r2.Body, &got)
		ui := got.Status.UserInfo
		step2["userInfo"] = ui
		echoOK = ui.Username == probeImp.User && ui.UID == probeImp.UID && contains(ui.Groups, *group) &&
			len(ui.Extra[headers.KeyChannel]) == 1 && ui.Extra[headers.KeyChannel][0] == "console"
	}
	step2["echoMatches"] = echoOK
	out["step2"] = step2
	switch {
	case !step1:
		out["verdict"] = "规则没有下发或被改动：报配置错误，不作为进入回退档的依据"
	case echoOK:
		out["verdict"] = "受限 impersonation 可用，走主路径"
	default:
		out["verdict"] = "受限 impersonation 不可用：可以进入回退档（须平台管理员确认）"
	}

	// 运行期的拒绝：几类典型的被拒请求，看 status 能否区分。
	cases := []struct {
		name string
		tok  string
		imp  *Imp
		path string
	}{
		{"组不在清单里", ctok, &Imp{User: "matr:user:a", Groups: []string{"matr:group:not-listed"}, Extra: probeImp.Extra}, "/api/v1/namespaces/default/configmaps"},
		{"console 身份写 channel=mcp", ctok, &Imp{User: "matr:user:a", Groups: []string{*group}, Extra: map[string][]string{headers.KeyChannel: {"mcp"}, headers.KeyCredential: {"session"}, headers.KeyPath: {*path}}}, "/api/v1/namespaces/default/configmaps"},
		{"mcp 身份读 secrets（上限之外）", mtok, &Imp{User: "matr:user:a", Groups: []string{*group}, Extra: map[string][]string{headers.KeyChannel: {"mcp"}, headers.KeyCredential: {"oidc"}, headers.KeyScope: {"read"}, headers.KeyPath: {*path}}}, "/api/v1/namespaces/default/secrets"},
		{"模拟 system:masters 组", ctok, &Imp{User: "matr:user:a", Groups: []string{"system:masters"}, Extra: probeImp.Extra}, "/api/v1/namespaces/default/configmaps"},
		{"合法请求（对照）", ctok, &Imp{User: "matr:user:a", Groups: []string{*group}, Extra: probeImp.Extra}, "/api/v1/namespaces/default/configmaps"},
	}
	var runtime []map[string]any
	for _, c := range cases {
		r, err := Do(ctx, up, c.tok, c.imp, http.MethodGet, c.path, nil, "")
		if err != nil {
			return err
		}
		runtime = append(runtime, map[string]any{"case": c.name, "code": r.Code, "class": Classify(r), "details": r.Details, "message": r.Message})
	}
	out["runtime"] = runtime
	b, _ := json.MarshalIndent(out, "", "  ")
	fmt.Println(string(b))
	return nil
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

// ImpMain 是 imp 子命令：以某个 impersonator 的令牌直接向 apiserver 发一次带 impersonation 头的请求
// （不经网关与 agent），用来测 RBAC 钉值、残余风险与拒绝的 status。输出一行 JSON。
func ImpMain(ctx context.Context, fs *flag.FlagSet, args []string) error {
	kc := fs.String("kubeconfig", "", "能为 impersonator 取令牌的身份的 kubeconfig")
	ns := fs.String("namespace", "matr-system", "impersonator 所在命名空间")
	sa := fs.String("sa", "matr-impersonator-console", "impersonator")
	user := fs.String("user", "matr:user:alice", "")
	uid := fs.String("uid", "", "")
	groups := fs.String("groups", "matr:authenticated", "逗号分隔")
	extra := fs.String("extra", "", "键=值，逗号分隔；同一个键可出现多次")
	method := fs.String("method", http.MethodGet, "")
	path := fs.String("path", "/api/v1/namespaces/shop-storefront/configmaps", "")
	body := fs.String("body", "", "")
	name := fs.String("name", "", "用例名")
	_ = fs.Parse(args)
	rc, err := common.LoadConfig(*kc)
	if err != nil {
		return err
	}
	up, err := common.NewUpstream(rc)
	if err != nil {
		return err
	}
	ts := &tokens.Source{Client: common.Clientset(rc), Namespace: *ns}
	tok, err := ts.Token(ctx, *sa)
	if err != nil {
		return err
	}
	imp := &Imp{User: *user, UID: *uid, Extra: map[string][]string{}}
	for _, g := range strings.Split(*groups, ",") {
		if g != "" {
			imp.Groups = append(imp.Groups, g)
		}
	}
	for _, p := range strings.Split(*extra, ",") {
		if k, v, ok := strings.Cut(p, "="); ok {
			imp.Extra[k] = append(imp.Extra[k], v)
		}
	}
	var b []byte
	if *body != "" {
		b = []byte(*body)
	}
	r, err := Do(ctx, up, tok, imp, *method, *path, b, "")
	if err != nil {
		return err
	}
	out := map[string]any{"case": *name, "sa": *sa, "code": r.Code, "class": Classify(r), "message": r.Message}
	if len(r.Details) > 0 {
		out["details"] = r.Details
	}
	j, _ := json.Marshal(out)
	fmt.Println(string(j))
	return nil
}
