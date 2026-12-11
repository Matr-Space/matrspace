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

package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/authserver"
	"matrspace.com/matrspace/internal/envtestutil"
	"matrspace.com/matrspace/internal/gateway"
	"matrspace.com/matrspace/internal/scheme"
)

// TestHubOnEnvtest 在 envtest 上走一遍拆分后的接线：newHubDeps 建缓存、init 同步并生成密钥、各块
// 挂上处理器，然后经完整的过滤器链与路由登录、取 userinfo、访问 /apis 与 /clusters/host，最后起进程内
// agent，确认 /clusters 经本地隧道到了 hub apiserver。与拆分之前的行为逐项相同。
//
// 起步时 matr-keys 里放一把 v0.3.0-alpha.1 格式的断言密钥（Ed25519 种子）：init 把它换成 P-256 密钥
// （决定 K-2），之后 ES256 的断言经本地隧道被进程内 agent 收下。
//
// envtest 资产只从本地取（envtestutil）：找不到时跳过，设了 MATR_REQUIRE_ENVTEST=1 时失败。
func TestHubOnEnvtest(t *testing.T) {
	if testing.Short() {
		t.Skip("-short：跳过 envtest 测试")
	}
	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{envtestutil.KernelCRDDir(t)},
		ErrorIfCRDPathMissing: true,
		BinaryAssetsDirectory: envtestutil.Assets(t),
	}
	cfg, err := env.Start()
	if err != nil {
		t.Fatalf("启动 envtest 失败：%v", err)
	}
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Logf("停止 envtest 失败：%v", err)
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	s, err := scheme.New()
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.New(cfg, client.Options{Scheme: s})
	if err != nil {
		t.Fatal(err)
	}
	const user, password = "alice", "correct-horse-battery"
	hash, err := authserver.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	for _, obj := range []client.Object{
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: iamv1alpha1.IdentityNamespace}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: authserver.KeysNamespace}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testSingleCluster.agentNamespace}},
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{
			Namespace: testSingleCluster.agentNamespace, Name: testSingleCluster.memberImpersonator}},
		&iamv1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: user}},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Namespace: authserver.KeysNamespace, Name: "matr-key-assertion",
				Labels: map[string]string{"matrspace.com/key-use": "assertion"}},
			Data: map[string][]byte{"key": bytes.Repeat([]byte{2}, 32), "kid": []byte("assertion-0123456789ab")},
		},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: iamv1alpha1.IdentityNamespace, Name: iamv1alpha1.LocalPasswordSecretName(user),
				Labels: map[string]string{iamv1alpha1.LabelLocalUser: user},
			},
			Data: map[string][]byte{iamv1alpha1.LocalPasswordKey: []byte(hash)},
		},
	} {
		if err := c.Create(ctx, obj); err != nil {
			t.Fatalf("创建 %T %s：%v", obj, obj.GetName(), err)
		}
	}

	h, err := newHubDeps(cfg, testGatewayOptions(), testSingleCluster, logr.Discard())
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = h.cache.Start(ctx) }()
	if err := h.init(ctx); err != nil {
		t.Fatalf("init：%v", err)
	}
	if err := h.ready(nil); err != nil {
		t.Fatalf("init 之后应就绪：%v", err)
	}
	var keySecret corev1.Secret
	if err := c.Get(ctx, client.ObjectKey{Namespace: authserver.KeysNamespace, Name: "matr-key-assertion"}, &keySecret); err != nil {
		t.Fatal(err)
	}
	if priv, err := x509.ParsePKCS8PrivateKey(keySecret.Data["key"]); err != nil {
		t.Fatalf("旧的 Ed25519 断言密钥应换成 PKCS#8 的 P-256 私钥：%v", err)
	} else if ec, ok := priv.(*ecdsa.PrivateKey); !ok || ec.Curve != elliptic.P256() {
		t.Fatalf("断言密钥是 %T，不是 P-256", priv)
	}
	if _, kid, _ := h.keyring.Assertion.Active(); kid != string(keySecret.Data["kid"]) || kid == "assertion-0123456789ab" {
		t.Fatalf("在用的断言密钥 %s 与 Secret 里的 %s 不一致", kid, keySecret.Data["kid"])
	}
	for _, name := range []string{"matr-key-session", "matr-key-oidc", "matr-key-authstate", "matr-key-authcode"} {
		if err := c.Get(ctx, client.ObjectKey{Namespace: authserver.KeysNamespace, Name: name}, &corev1.Secret{}); err != nil {
			t.Fatalf("init 应生成 %s：%v", name, err)
		}
	}
	hs, err := h.handlers(nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := h.chain(gateway.NewRouter(hs))

	var cookies []*http.Cookie
	do := func(method, path string, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		for _, ck := range cookies {
			req.AddCookie(ck)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// 登录：口令与用户都从缓存读（matr-identity 里的 Secret、User）。
	form := url.Values{"username": {user}, "password": {password}, "then": {"/console/"}}
	rec := do(http.MethodPost, "/login", form.Encode())
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("登录 = %d：%s", rec.Code, rec.Body.String())
	}
	cookies = rec.Result().Cookies()

	rec = do(http.MethodGet, "/oauth/userinfo", "")
	var info authserver.UserInfo
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil || info.Name != user {
		t.Fatalf("userinfo = %d：%s", rec.Code, rec.Body.String())
	}

	// /apis：会话认证通过，到了 hub 代理（非平台组 403 是它自己的判断）。
	if rec = do(http.MethodGet, "/apis/apps/v1/deployments", ""); rec.Code != http.StatusForbidden ||
		!strings.Contains(rec.Body.String(), "only platform API groups") {
		t.Fatalf("/apis/apps = %d：%s", rec.Code, rec.Body.String())
	}

	// /clusters/host：先是集群不存在，登记之后本地隧道还没就绪。
	if rec = do(http.MethodGet, "/clusters/host/api/v1/namespaces", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("没有 host 时 /clusters/host = %d：%s", rec.Code, rec.Body.String())
	}
	hub := &clusterv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: testSingleCluster.hubClusterName},
		Spec:       clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeHub, ClusterID: "8a7c7f0e-0d5c-4c55-9d1e-3b3f0c6a2b10"},
	}
	if err := c.Create(ctx, hub); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "缓存里出现 host", func() bool {
		return h.cache.Get(ctx, client.ObjectKeyFromObject(hub), &clusterv1alpha1.Cluster{}) == nil
	})
	if rec = do(http.MethodGet, "/clusters/host/api/v1/namespaces", ""); rec.Code != http.StatusServiceUnavailable ||
		!strings.Contains(rec.Body.String(), "not connected") {
		t.Fatalf("本地隧道就绪之前 /clusters/host = %d：%s", rec.Code, rec.Body.String())
	}

	// 起进程内 agent：请求经本地隧道、agent 验断言、以成员侧 impersonator 的令牌到 hub apiserver。
	// 这个 ServiceAccount 在 envtest 里没有任何 RBAC，所以 hub apiserver 拒绝模拟（403），而不是网关
	// 或 agent 自己拒绝（401、502、503）。
	for _, run := range h.runners() {
		go func() { _ = run(ctx) }()
	}
	waitFor(t, "/clusters/host 经本地隧道到达 hub apiserver", func() bool {
		rec = do(http.MethodGet, "/clusters/host/api/v1/namespaces", "")
		return rec.Code != http.StatusServiceUnavailable
	})
	var st metav1.Status
	if rec.Code != http.StatusForbidden || json.Unmarshal(rec.Body.Bytes(), &st) != nil || !strings.Contains(st.Message, "impersonate") {
		t.Fatalf("/clusters/host = %d：%s", rec.Code, rec.Body.String())
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("30 秒内没有等到：%s", what)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
