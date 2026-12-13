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

package authserver

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/authserver/loginlimit"
	"matrspace.com/matrspace/internal/scheme"
)

func newTestLocal(t *testing.T) *Local {
	t.Helper()
	return newTestLocalWith(t, nil, nil)
}

// newTestLocalWith 用给定的 Limiter（为空时新建一个：进程共用的 loginlimit.Default() 会让各用例的失败计数
// 互相影响）与缓存包装（计数、阻塞口令的读取）构造 Local。
func newTestLocalWith(t *testing.T, lim *loginlimit.Limiter, wrap func(client.Reader) client.Reader) *Local {
	t.Helper()
	const name, password = "alice", "correct-horse-battery"
	hash, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	s, err := scheme.New()
	if err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(
		&iamv1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: name, UID: "u-alice"}},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Namespace: iamv1alpha1.IdentityNamespace, Name: iamv1alpha1.LocalPasswordSecretName(name),
				Labels: map[string]string{iamv1alpha1.LabelLocalUser: name}},
			Data: map[string][]byte{iamv1alpha1.LocalPasswordKey: []byte(hash)},
		},
	).Build()
	codec, err := NewSessionCodec("session-test", bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	var reader client.Reader = c
	if wrap != nil {
		reader = wrap(c)
	}
	if lim == nil {
		lim = loginlimit.New(loginlimit.Options{})
	}
	return &Local{Directory: &Directory{Reader: reader}, Codec: codec, Log: logr.Discard(), Limiter: lim}
}

func login(t *testing.T, l *Local) []*http.Cookie {
	t.Helper()
	form := url.Values{"username": {"alice"}, "password": {"correct-horse-battery"}, "then": {"/console/"}}
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	l.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("登录 = %d：%s", rec.Code, rec.Body.String())
	}
	return rec.Result().Cookies()
}

// 会话验证器把会话 ID 同时作为凭据标识交给 Identity；登出在写撤销表之后同步通知 OnRevoke 的回调，
// 参数是会话 ID 与平台主体名（长连接规格 W6）。
func TestSessionIDAndOnRevoke(t *testing.T) {
	l := newTestLocal(t)
	type call struct {
		session, user string
		revoked       bool
	}
	var calls []call
	l.OnRevoke(func(sessionID, userName string) {
		// 回调运行时撤销已经生效：之后才来的同一会话的请求已经认证不过。
		_, revoked := l.revoked.Load(sessionID)
		calls = append(calls, call{sessionID, userName, revoked})
	})
	l.OnRevoke(nil) // 空回调忽略

	cookies := login(t, l)
	authReq := func() *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/apis/", nil)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		return r
	}
	res, ok, err := l.Authenticator().Authenticate(authReq())
	if err != nil || !ok {
		t.Fatalf("登录后应认得会话：%v %v", ok, err)
	}
	if res.SessionID == "" || res.CredentialID != res.SessionID || res.User.GetName() != "matr:user:alice" {
		t.Fatalf("会话 ID 与凭据标识不对：%+v", res)
	}

	var csrf string
	for _, c := range cookies {
		if c.Name == CSRFCookieName {
			csrf = c.Value
		}
	}
	req := authReq()
	req.Method = http.MethodPost
	req.URL.Path = "/logout"
	req.Header.Set(CSRFHeaderName, csrf)
	rec := httptest.NewRecorder()
	l.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("登出 = %d：%s", rec.Code, rec.Body.String())
	}
	if len(calls) != 1 || calls[0] != (call{res.SessionID, "matr:user:alice", true}) {
		t.Fatalf("回调 = %+v，期望一次（%s, matr:user:alice）", calls, res.SessionID)
	}
	if _, ok, _ := l.Authenticator().Authenticate(authReq()); ok {
		t.Fatal("登出之后会话应失效")
	}

	// 没有会话的登出不触发回调。
	anon := httptest.NewRequest(http.MethodPost, "/logout", nil)
	anon.AddCookie(&http.Cookie{Name: CSRFCookieName, Value: "x"})
	anon.Header.Set(CSRFHeaderName, "x")
	l.Handler().ServeHTTP(httptest.NewRecorder(), anon)
	if len(calls) != 1 {
		t.Fatalf("没有会话的登出不应触发回调：%+v", calls)
	}
}
