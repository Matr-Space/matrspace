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

package revocation

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/authserver"
)

func newScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := runtime.NewScheme()
	if err := iamv1alpha1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	return s
}

// quotaError 是 kube-apiserver 的 ResourceQuota 准入在对象数配额满时返回的错误（消息格式照实际）。
func quotaError(name string) error {
	return apierrors.NewForbidden(schema.GroupResource{Group: "iam.matrspace.com", Resource: "revocations"}, name,
		errors.New("exceeded quota: matr-identity-objects, requested: count/revocations.iam.matrspace.com=1, used: count/revocations.iam.matrspace.com=10000, limited: count/revocations.iam.matrspace.com=10000"))
}

func listRevocations(t *testing.T, c client.Client) map[string]iamv1alpha1.Revocation {
	t.Helper()
	var list iamv1alpha1.RevocationList
	if err := c.List(t.Context(), &list, client.InNamespace(ns)); err != nil {
		t.Fatal(err)
	}
	out := map[string]iamv1alpha1.Revocation{}
	for _, r := range list.Items {
		out[r.Name] = r
	}
	return out
}

// 对象名、标签与取整（MCP 规格 6.3、10.1；决定 K-104）：单点条目以主体的哈希为名，带了用户 UID 才打用户
// 标签；User 条目以 UID 的哈希加 notBefore 的秒数为名，notBefore 向上取整到整秒；重复撤销按成功处理。
func TestRevokeWritesNamedObjects(t *testing.T) {
	c := newClock()
	cl := fake.NewClientBuilder().WithScheme(newScheme(t)).Build()
	w := &Writer{Client: cl, Now: c.Now, Registerer: prometheus.NewRegistry()}
	ctx := t.Context()
	exp := c.Now().Add(time.Hour)
	nb := c.Now().Add(1500 * time.Millisecond)

	if err := w.Revoke(ctx, authserver.RevokeSession, "sid-1", time.Time{}, exp, iamv1alpha1.RevocationReasonLogout); err != nil {
		t.Fatalf("Revoke(Session) = %v", err)
	}
	if err := w.Revoke(ctx, authserver.RevokeSession, "sid-1", time.Time{}, exp, iamv1alpha1.RevocationReasonLogout); err != nil {
		t.Fatalf("重复撤销应按成功处理，得到 %v", err)
	}
	if err := w.RevokeRequest(ctx, Request{Type: iamv1alpha1.RevocationGrant, Subject: "gid-1", UserUID: "uid-1",
		ExpiresAt: exp, Reason: iamv1alpha1.RevocationReasonClientRevoked}); err != nil {
		t.Fatalf("RevokeRequest(Grant) = %v", err)
	}
	if err := w.Revoke(ctx, authserver.RevokeUser, "uid-1", nb, exp, iamv1alpha1.RevocationReasonPasswordChanged); err != nil {
		t.Fatalf("Revoke(User) = %v", err)
	}

	got := listRevocations(t, cl)
	sess, ok := got[iamv1alpha1.RevocationName(iamv1alpha1.RevocationSession, "sid-1")]
	if !ok || sess.Spec.Subject != "sid-1" || sess.Spec.Reason != iamv1alpha1.RevocationReasonLogout || len(sess.Labels) != 0 {
		t.Fatalf("Session 条目 = %+v（%v）", sess, ok)
	}
	grant := got[iamv1alpha1.RevocationName(iamv1alpha1.RevocationGrant, "gid-1")]
	if grant.Labels[iamv1alpha1.LabelOAuthUser] != iamv1alpha1.OAuthLabelValue("uid-1") {
		t.Fatalf("带 UID 的单点条目应打用户标签：%v", grant.Labels)
	}
	wantNB := time.Unix(c.Now().Unix()+2, 0)
	user, ok := got[iamv1alpha1.UserRevocationName("uid-1", wantNB)]
	if !ok || !user.Spec.NotBefore.Time.Equal(wantNB) || user.Labels[iamv1alpha1.LabelOAuthUser] != iamv1alpha1.OAuthLabelValue("uid-1") {
		t.Fatalf("User 条目的 notBefore 应向上取整到 %v：%v", wantNB, got)
	}
	if len(got) != 3 {
		t.Fatalf("应有 3 条，得到 %d", len(got))
	}

	// 已经自然到期的凭据不写。
	if err := w.Revoke(ctx, authserver.RevokeToken, "jti-old", time.Time{}, c.Now(), ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := listRevocations(t, cl)[iamv1alpha1.RevocationName(iamv1alpha1.RevocationToken, "jti-old")]; ok {
		t.Fatal("已到期的凭据不应写撤销条目")
	}
}

// 输入校验挡住 CRD 也会拒绝的请求，错误信息说清是哪一项。
func TestRevokeValidation(t *testing.T) {
	c := newClock()
	w := &Writer{Client: fake.NewClientBuilder().WithScheme(newScheme(t)).Build(), Now: c.Now, Registerer: prometheus.NewRegistry()}
	exp := c.Now().Add(time.Hour)
	for _, tc := range []struct {
		req  Request
		want string
	}{
		{Request{Type: "Bogus", Subject: "x", ExpiresAt: exp}, "unknown type"},
		{Request{Type: iamv1alpha1.RevocationSession, ExpiresAt: exp}, "subject is required"},
		{Request{Type: iamv1alpha1.RevocationSession, Subject: strings.Repeat("s", 254), ExpiresAt: exp}, "at most 253"},
		{Request{Type: iamv1alpha1.RevocationSession, Subject: "x", ExpiresAt: exp, Reason: strings.Repeat("r", 65)}, "at most 64"},
		{Request{Type: iamv1alpha1.RevocationSession, Subject: "x"}, "expiresAt is required"},
		{Request{Type: iamv1alpha1.RevocationSession, Subject: "x", ExpiresAt: exp, NotBefore: exp}, "only allowed for type User"},
		{Request{Type: iamv1alpha1.RevocationUser, Subject: "uid", ExpiresAt: exp}, "notBefore is required"},
		{Request{Type: iamv1alpha1.RevocationUser, Subject: "uid", UserUID: "other", NotBefore: c.Now(), ExpiresAt: exp}, "is the user UID"},
	} {
		err := w.RevokeRequest(t.Context(), tc.req)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("RevokeRequest(%+v) = %v，期望含 %q", tc.req, err, tc.want)
		}
	}
}

// 条目数达到软线时，带了用户 UID 的单点撤销改写该用户的 User 条目，并合并该用户的单点条目：一次性标记、
// 别的用户的条目、User 条目都留着。没有 UID 的照常写单点条目。
func TestSoftLimitEscalatesAndCompacts(t *testing.T) {
	c := newClock()
	cl := fake.NewClientBuilder().WithScheme(newScheme(t)).Build()
	reg := prometheus.NewRegistry()
	count := 0
	w := &Writer{Client: cl, Now: c.Now, Registerer: reg, SoftLimit: 5, Count: func() int { return count }}
	ctx := t.Context()
	exp := c.Now().Add(time.Hour)

	for _, req := range []Request{
		{Type: iamv1alpha1.RevocationSession, Subject: "sid-1", UserUID: "uid-1", ExpiresAt: exp},
		{Type: iamv1alpha1.RevocationGrant, Subject: "gid-1", UserUID: "uid-1", ExpiresAt: exp},
		{Type: iamv1alpha1.RevocationToken, Subject: "jti-1", UserUID: "uid-1", ExpiresAt: exp},
		{Type: iamv1alpha1.RevocationSession, Subject: "sid-2", UserUID: "uid-2", ExpiresAt: exp},
	} {
		if err := w.RevokeRequest(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.MarkUsed(ctx, "reauth-jti", exp); err != nil {
		t.Fatal(err)
	}
	// MarkUsed 不打用户标签；这里手工给一次性标记打上，验证合并时也不删它。
	marker := listRevocations(t, cl)[iamv1alpha1.RevocationName(iamv1alpha1.RevocationToken, "reauth-jti")]
	marker.Labels = map[string]string{iamv1alpha1.LabelOAuthUser: iamv1alpha1.OAuthLabelValue("uid-1")}
	if err := cl.Update(ctx, &marker); err != nil {
		t.Fatal(err)
	}

	count = 5
	if err := w.RevokeRequest(ctx, Request{Type: iamv1alpha1.RevocationSession, Subject: "sid-3", UserUID: "uid-1",
		ExpiresAt: exp, Reason: iamv1alpha1.RevocationReasonLogout}); err != nil {
		t.Fatalf("软线上的撤销应升级成功：%v", err)
	}
	got := listRevocations(t, cl)
	user, ok := got[iamv1alpha1.UserRevocationName("uid-1", c.Now())]
	if !ok || user.Spec.Reason != iamv1alpha1.RevocationReasonLogout || !user.Spec.ExpiresAt.Time.Equal(c.Now().Add(DefaultUserTTL)) {
		t.Fatalf("应写 uid-1 的 User 条目（notBefore 现在、到期 30 天）：%v", got)
	}
	for _, gone := range []string{
		iamv1alpha1.RevocationName(iamv1alpha1.RevocationSession, "sid-1"),
		iamv1alpha1.RevocationName(iamv1alpha1.RevocationGrant, "gid-1"),
		iamv1alpha1.RevocationName(iamv1alpha1.RevocationToken, "jti-1"),
		iamv1alpha1.RevocationName(iamv1alpha1.RevocationSession, "sid-3"),
	} {
		if _, ok := got[gone]; ok {
			t.Errorf("%s 应被合并掉（或根本不写）", gone)
		}
	}
	for _, kept := range []string{
		iamv1alpha1.RevocationName(iamv1alpha1.RevocationSession, "sid-2"),
		iamv1alpha1.RevocationName(iamv1alpha1.RevocationToken, "reauth-jti"),
	} {
		if _, ok := got[kept]; !ok {
			t.Errorf("%s 不应被合并", kept)
		}
	}
	if v := testutil.ToFloat64(writerMetricsFor(reg).escalations); v != 1 {
		t.Errorf("升级计数 = %v", v)
	}
	if v := testutil.ToFloat64(writerMetricsFor(reg).compacted); v != 3 {
		t.Errorf("合并计数 = %v，期望 3", v)
	}

	// 没有 UID 的单点撤销照常写。
	if err := w.RevokeRequest(ctx, Request{Type: iamv1alpha1.RevocationSession, Subject: "sid-4", ExpiresAt: exp}); err != nil {
		t.Fatal(err)
	}
	if _, ok := listRevocations(t, cl)[iamv1alpha1.RevocationName(iamv1alpha1.RevocationSession, "sid-4")]; !ok {
		t.Fatal("没有 UID 时应写单点条目")
	}
}

// 撞上配额：能升级的升级；User 条目也写不进、或没有 UID 时记“列表已满”，令牌签发被拒，之后任何一次写入
// 成功即恢复。
func TestQuotaExceeded(t *testing.T) {
	c := newClock()
	reg := prometheus.NewRegistry()
	base := fake.NewClientBuilder().WithScheme(newScheme(t)).Build()
	fullFor := map[iamv1alpha1.RevocationType]bool{}
	cl := interceptor.NewClient(base, interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if fullFor[obj.(*iamv1alpha1.Revocation).Spec.Type] {
				return quotaError(obj.GetName())
			}
			return c.Create(ctx, obj, opts...)
		},
	})
	w := &Writer{Client: cl, Now: c.Now, Registerer: reg}
	ctx := t.Context()
	exp := c.Now().Add(time.Hour)

	// 单点条目写不进、User 条目写得进：升级。
	fullFor[iamv1alpha1.RevocationSession] = true
	if err := w.RevokeRequest(ctx, Request{Type: iamv1alpha1.RevocationSession, Subject: "sid-1", UserUID: "uid-1", ExpiresAt: exp}); err != nil {
		t.Fatalf("撞上配额应升级为 User 条目：%v", err)
	}
	if _, ok := listRevocations(t, base)[iamv1alpha1.UserRevocationName("uid-1", c.Now())]; !ok {
		t.Fatal("应写出 User 条目")
	}
	if w.Full() || w.IssuanceAllowed() != nil {
		t.Fatal("升级成功时列表不算满")
	}

	// 没有 UID：无法升级。
	err := w.RevokeRequest(ctx, Request{Type: iamv1alpha1.RevocationSession, Subject: "sid-2", ExpiresAt: exp})
	if !errors.Is(err, ErrListFull) || !w.Full() {
		t.Fatalf("没有 UID 时应返回 ErrListFull，得到 %v", err)
	}
	if err := w.IssuanceAllowed(); !errors.Is(err, ErrListFull) {
		t.Fatalf("列表满时应拒绝签发：%v", err)
	}
	if v := testutil.ToFloat64(writerMetricsFor(reg).full); v != 1 {
		t.Fatalf("%s = %v", metricListFull, v)
	}

	// User 条目也写不进。
	fullFor[iamv1alpha1.RevocationUser] = true
	c.Advance(time.Second)
	if err := w.RevokeRequest(ctx, Request{Type: iamv1alpha1.RevocationSession, Subject: "sid-3", UserUID: "uid-3", ExpiresAt: exp}); !errors.Is(err, ErrListFull) {
		t.Fatalf("User 条目也写不进时应返回 ErrListFull，得到 %v", err)
	}
	if err := w.Revoke(ctx, authserver.RevokeUser, "uid-4", c.Now(), exp, ""); !errors.Is(err, ErrListFull) {
		t.Fatalf("User 撤销撞上配额应返回 ErrListFull，得到 %v", err)
	}

	// 配额腾出来之后任何一次写入成功即恢复。
	delete(fullFor, iamv1alpha1.RevocationSession)
	delete(fullFor, iamv1alpha1.RevocationUser)
	if err := w.RevokeRequest(ctx, Request{Type: iamv1alpha1.RevocationGrant, Subject: "gid-9", ExpiresAt: exp}); err != nil {
		t.Fatal(err)
	}
	if w.Full() || w.IssuanceAllowed() != nil || testutil.ToFloat64(writerMetricsFor(reg).full) != 0 {
		t.Fatal("写入成功后应恢复")
	}

	// 别的错误照常返回，不当作列表满。
	failing := interceptor.NewClient(base, interceptor.Funcs{
		Create: func(context.Context, client.WithWatch, client.Object, ...client.CreateOption) error {
			return apierrors.NewForbidden(schema.GroupResource{Resource: "revocations"}, "x", errors.New("status unknown for quota: matr-identity-objects"))
		},
	})
	w2 := &Writer{Client: failing, Now: c.Now, Registerer: prometheus.NewRegistry()}
	err = w2.RevokeRequest(ctx, Request{Type: iamv1alpha1.RevocationSession, Subject: "sid-x", UserUID: "uid-x", ExpiresAt: exp})
	if err == nil || errors.Is(err, ErrListFull) || !apierrors.IsForbidden(err) || w2.Full() {
		t.Fatalf("配额状态未知不是列表满：%v", err)
	}
}

// 一次性标记（RFC 0001 §6.10、§8.3）：第一次创建成功，第二次 ErrAlreadyUsed；配额满时 ErrListFull，不升级；
// 已过期的凭据 ErrExpired，不写标记。
func TestMarkUsed(t *testing.T) {
	c := newClock()
	base := fake.NewClientBuilder().WithScheme(newScheme(t)).Build()
	full := false
	cl := interceptor.NewClient(base, interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if full {
				return quotaError(obj.GetName())
			}
			return c.Create(ctx, obj, opts...)
		},
	})
	w := &Writer{Client: cl, Now: c.Now, Registerer: prometheus.NewRegistry()}
	ctx := t.Context()
	exp := c.Now().Add(time.Minute)
	if err := w.MarkUsed(ctx, "jti-1", exp); err != nil {
		t.Fatalf("第一次使用：%v", err)
	}
	if err := w.MarkUsed(ctx, "jti-1", exp); !errors.Is(err, ErrAlreadyUsed) {
		t.Fatalf("第二次使用应 ErrAlreadyUsed，得到 %v", err)
	}
	m := listRevocations(t, base)[iamv1alpha1.RevocationName(iamv1alpha1.RevocationToken, "jti-1")]
	if m.Spec.Type != iamv1alpha1.RevocationToken || m.Spec.Reason != iamv1alpha1.RevocationReasonOneTimeUsed {
		t.Fatalf("标记 = %+v", m.Spec)
	}
	if err := w.MarkUsed(ctx, "jti-2", c.Now()); !errors.Is(err, ErrExpired) {
		t.Fatalf("已过期的凭据不应放行：%v", err)
	}
	if err := w.MarkUsed(ctx, "", exp); err == nil {
		t.Fatal("空标识应报错")
	}
	full = true
	if err := w.MarkUsed(ctx, "jti-3", exp); !errors.Is(err, ErrListFull) || !w.Full() {
		t.Fatalf("配额满时应 ErrListFull，得到 %v", err)
	}
	if n := len(listRevocations(t, base)); n != 1 {
		t.Fatalf("一次性标记不升级为 User 条目，应只有 1 条，得到 %d", n)
	}
}

func TestCeilSecond(t *testing.T) {
	base := time.Unix(1_797_000_000, 0)
	for _, tc := range []struct{ in, want time.Time }{
		{base, base},
		{base.Add(time.Nanosecond), base.Add(time.Second)},
		{base.Add(999 * time.Millisecond), base.Add(time.Second)},
	} {
		if got := ceilSecond(tc.in); !got.Equal(tc.want) {
			t.Errorf("ceilSecond(%v) = %v，期望 %v", tc.in, got, tc.want)
		}
	}
}
