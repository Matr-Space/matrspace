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

package relay

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/prometheus/client_golang/prometheus"
	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"matrspace.com/matrspace/internal/envtestutil"
)

// TestRelayAgainstAPIServer 用真实 kube-apiserver 的 TokenRequest 与 TokenReview 核对认证器的每一条要求
// （规格 X2 §10.1 relay 一行、§10.2 E5 在中继一侧的部分）：apiserver 签发的各种令牌里，只有绑定 vmagent
// Pod、带本中继受众的那一种放行；Pod 删除后令牌失效。最后经真实监听把中继、HTTPForwarder 与上游串起来，
// 核对放行的写入到达上游且不带 Authorization，拒绝的写入一个也不到达。
func TestRelayAgainstAPIServer(t *testing.T) {
	if testing.Short() {
		t.Skip("-short：跳过 envtest")
	}
	env := &envtest.Environment{BinaryAssetsDirectory: envtestutil.Assets(t)}
	cfg, err := env.Start()
	if err != nil {
		t.Fatalf("启动 envtest 失败：%v", err)
	}
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Logf("停止 envtest 失败：%v", err)
		}
	})
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()

	const tenantNS = "tenant-a"
	for _, ns := range []string{MemberCollectorNamespace, tenantNS} {
		if _, err := cs.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	var collectorSA *corev1.ServiceAccount
	for _, sa := range []struct{ ns, name string }{
		{MemberCollectorNamespace, CollectorServiceAccountName},
		{MemberCollectorNamespace, "other"},
		{tenantNS, CollectorServiceAccountName}, // 租户能在自己的命名空间里建同名的 ServiceAccount
	} {
		created, err := cs.CoreV1().ServiceAccounts(sa.ns).Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: sa.name}}, metav1.CreateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if sa.ns == MemberCollectorNamespace && sa.name == CollectorServiceAccountName {
			collectorSA = created
		}
	}
	pod := func(ns, name, sa string) *corev1.Pod {
		t.Helper()
		p, err := cs.CoreV1().Pods(ns).Create(ctx, &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec: corev1.PodSpec{
				ServiceAccountName: sa,
				Containers:         []corev1.Container{{Name: "c", Image: "registry.invalid/vmagent"}},
			},
		}, metav1.CreateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	vmagent := pod(MemberCollectorNamespace, "vmagent", CollectorServiceAccountName)
	otherPod := pod(MemberCollectorNamespace, "other", "other")
	impostor := pod(tenantNS, "impostor", CollectorServiceAccountName)
	secret, err := cs.CoreV1().Secrets(MemberCollectorNamespace).Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "binding"}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}

	podRef := func(p *corev1.Pod) *authenticationv1.BoundObjectReference {
		return &authenticationv1.BoundObjectReference{Kind: "Pod", APIVersion: "v1", Name: p.Name, UID: p.UID}
	}
	token := func(ns, sa string, audiences []string, ref *authenticationv1.BoundObjectReference) string {
		t.Helper()
		exp := int64(3600)
		tr, err := cs.CoreV1().ServiceAccounts(ns).CreateToken(ctx, sa, &authenticationv1.TokenRequest{
			Spec: authenticationv1.TokenRequestSpec{Audiences: audiences, ExpirationSeconds: &exp, BoundObjectRef: ref},
		}, metav1.CreateOptions{})
		if err != nil {
			t.Fatalf("TokenRequest %s/%s：%v", ns, sa, err)
		}
		return tr.Status.Token
	}
	relayAud := []string{DefaultAudience}
	good := token(MemberCollectorNamespace, CollectorServiceAccountName, relayAud, podRef(vmagent))
	impostorToken := token(tenantNS, CollectorServiceAccountName, relayAud, podRef(impostor))

	cases := []struct {
		name   string
		token  string
		reason string // 空表示放行
	}{
		{"vmagent 的投射令牌", good, ""},
		{"受众里另有别的值", token(MemberCollectorNamespace, CollectorServiceAccountName, []string{"other", DefaultAudience}, podRef(vmagent)), ""},
		{"apiserver 受众的令牌（vmagent 的普通令牌）", token(MemberCollectorNamespace, CollectorServiceAccountName, nil, podRef(vmagent)), ReasonUnauthenticated},
		{"别的受众", token(MemberCollectorNamespace, CollectorServiceAccountName, []string{"other"}, podRef(vmagent)), ReasonUnauthenticated},
		{"不绑定对象", token(MemberCollectorNamespace, CollectorServiceAccountName, relayAud, nil), ReasonNotPodBound},
		{"绑定 Secret", token(MemberCollectorNamespace, CollectorServiceAccountName, relayAud, &authenticationv1.BoundObjectReference{
			Kind: "Secret", APIVersion: "v1", Name: secret.Name, UID: secret.UID,
		}), ReasonNotPodBound},
		{"同命名空间别的 ServiceAccount", token(MemberCollectorNamespace, "other", relayAud, podRef(otherPod)), ReasonServiceAccount},
		{"租户命名空间里同名的 ServiceAccount", impostorToken, ReasonServiceAccount},
		{"签名被改", tamperSignature(good), ReasonUnauthenticated},
		{"载荷被改", tamperPayload(good), ReasonUnauthenticated},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// 每个用例一个新的认证器：不让缓存掩盖 apiserver 的回答。
			err := NewTokenReviewAuthenticator(cs, DefaultMemberOptions()).Authenticate(ctx, tc.token)
			if tc.reason == "" {
				if err != nil {
					t.Fatalf("期望放行，得到 %v", err)
				}
				return
			}
			if !errors.Is(err, ErrUnauthenticated) || DenialReason(err) != tc.reason {
				t.Fatalf("期望拒绝（%s），得到 %v（原因 %q）", tc.reason, err, DenialReason(err))
			}
		})
	}

	// 分路读的是令牌载荷里的 kubernetes.io.serviceaccount.uid：核对 apiserver 签发的令牌里确实有它、等于
	// ServiceAccount 的 UID，也等于 TokenReview 给的用户 UID；同一 Pod 换出的新令牌因此走第二路，租户同名
	// ServiceAccount 的令牌不会。
	t.Run("轮换出的新令牌走第二路", func(t *testing.T) {
		a := newTokenReviewAuthenticator(cs.AuthenticationV1().TokenReviews(), DefaultMemberOptions(), time.Now, denyCacheSize)
		if c, ok := readClaims(good); !ok || c.serviceAccountUID != string(collectorSA.UID) || c.exp.IsZero() {
			t.Fatalf("载荷里的声明 = %+v %v，ServiceAccount 的 UID = %s", c, ok, collectorSA.UID)
		}
		if err := a.Authenticate(ctx, good); err != nil {
			t.Fatal(err)
		}
		if uid := a.serviceAccountUID.Load(); uid == nil || *uid != string(collectorSA.UID) {
			t.Fatalf("通过之后应记下 ServiceAccount 的 UID：%v", uid)
		}
		rotated := token(MemberCollectorNamespace, CollectorServiceAccountName, relayAud, podRef(vmagent))
		if l := a.classify(rotated, sha256.Sum256([]byte(rotated))); l != laneServiceAccount {
			t.Fatalf("同一 Pod 换出的新令牌走了第 %d 路", l)
		}
		if l := a.classify(impostorToken, sha256.Sum256([]byte(impostorToken))); l != laneNew {
			t.Fatalf("租户同名 ServiceAccount 的令牌走了第 %d 路", l)
		}
		if err := a.Authenticate(ctx, rotated); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("经中继写入", func(t *testing.T) {
		var mu sync.Mutex
		var received []http.Header
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			mu.Lock()
			received = append(received, r.Header.Clone())
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		}))
		t.Cleanup(upstream.Close)

		s := NewServer(DefaultMemberOptions(), NewTokenReviewAuthenticator(cs, DefaultMemberOptions()),
			HTTPForwarder{Client: upstream.Client(), URL: upstream.URL + "/agent/v1/metrics/write"},
			logr.Discard(), WithRegisterer(prometheus.NewRegistry()))
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		sctx, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- s.Serve(sctx, ln) }()
		t.Cleanup(func() {
			cancel()
			if err := <-done; err != nil {
				t.Errorf("Serve：%v", err)
			}
		})

		post := func(bearer string) int {
			t.Helper()
			req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+ln.Addr().String()+WritePath, strings.NewReader("snappy"))
			req.Header.Set("Content-Type", "application/x-protobuf")
			req.Header.Set("Content-Encoding", "snappy")
			if bearer != "" {
				req.Header.Set("Authorization", "Bearer "+bearer)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			return resp.StatusCode
		}
		for name, bearer := range map[string]string{"没有令牌": "", "租户的同名 ServiceAccount": impostorToken, "篡改的令牌": tamperSignature(good)} {
			if c := post(bearer); c != http.StatusUnauthorized {
				t.Errorf("%s：%d，期望 401", name, c)
			}
		}
		if c := post(good); c != http.StatusNoContent {
			t.Fatalf("vmagent：%d，期望 204", c)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(received) != 1 {
			t.Fatalf("上游收到 %d 个请求，期望 1（拒绝的一个都不该到达）", len(received))
		}
		if v := received[0].Values("Authorization"); len(v) != 0 {
			t.Fatalf("上游收到了 Authorization：%q", v)
		}
		if received[0].Get("Content-Encoding") != "snappy" {
			t.Fatalf("上游收到的头：%v", received[0])
		}
	})

	t.Run("Pod 删除后令牌失效", func(t *testing.T) {
		zero := int64(0)
		if err := cs.CoreV1().Pods(MemberCollectorNamespace).Delete(ctx, vmagent.Name, metav1.DeleteOptions{GracePeriodSeconds: &zero}); err != nil {
			t.Fatal(err)
		}
		// apiserver 校验绑定对象时读的是自己的缓存，删除要过一会儿才看得到。
		deadline := time.Now().Add(30 * time.Second)
		for {
			err := NewTokenReviewAuthenticator(cs, DefaultMemberOptions()).Authenticate(ctx, good)
			if errors.Is(err, ErrUnauthenticated) {
				if DenialReason(err) != ReasonUnauthenticated {
					t.Fatalf("原因 = %q", DenialReason(err))
				}
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("Pod 删除 30 秒后令牌仍有效：%v", err)
			}
			time.Sleep(200 * time.Millisecond)
		}
	})
}

// tamperSignature 改掉签名的第一个字符。
func tamperSignature(token string) string {
	i := strings.LastIndexByte(token, '.') + 1
	return token[:i] + flipBase64URL(token[i]) + token[i+1:]
}

// tamperPayload 改掉载荷的第一个字符。
func tamperPayload(token string) string {
	i := strings.IndexByte(token, '.') + 1
	return token[:i] + flipBase64URL(token[i]) + token[i+1:]
}

func flipBase64URL(c byte) string {
	if c == 'A' {
		return "B"
	}
	return "A"
}
