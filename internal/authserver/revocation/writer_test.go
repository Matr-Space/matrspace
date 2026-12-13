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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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

// stampCreate 是假客户端的 Create 拦截：先按测试时钟填 creationTimestamp（向下截断到秒，与 apiserver
// 一样）。假客户端自己不填它，合并要按它判断被撤销的凭据是否签发于 User 条目的 notBefore 之前。
func stampCreate(c *clock) func(context.Context, client.WithWatch, client.Object, ...client.CreateOption) error {
	return func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
		obj.SetCreationTimestamp(metav1.NewTime(c.Now().Truncate(time.Second)))
		return cl.Create(ctx, obj, opts...)
	}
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
	// spec.expiresAt 是凭据的自然到期（CRD 字段的含义）；多留的 RetentionGrace 由回收控制器加。
	if !sess.Spec.ExpiresAt.Time.Equal(exp) {
		t.Fatalf("spec.expiresAt 应是凭据的自然到期 %v，得到 %v", exp, sess.Spec.ExpiresAt)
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

	// 刚过 exp、还在宽限内的凭据照写（别的副本、带宽限的验证方仍可能接受它），到期仍写 exp；连同宽限也
	// 过了的不写。
	if err := w.Revoke(ctx, authserver.RevokeToken, "jti-just-expired", time.Time{}, c.Now().Add(-30*time.Second), ""); err != nil {
		t.Fatal(err)
	}
	got = listRevocations(t, cl)
	if r, ok := got[iamv1alpha1.RevocationName(iamv1alpha1.RevocationToken, "jti-just-expired")]; !ok ||
		!r.Spec.ExpiresAt.Time.Equal(c.Now().Add(-30*time.Second)) {
		t.Fatalf("宽限内的凭据应写撤销条目，到期为 exp：%+v（%v）", r.Spec, ok)
	}
	if err := w.Revoke(ctx, authserver.RevokeToken, "jti-old", time.Time{}, c.Now().Add(-RetentionGrace), ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := listRevocations(t, cl)[iamv1alpha1.RevocationName(iamv1alpha1.RevocationToken, "jti-old")]; ok {
		t.Fatal("连同宽限也已到期的凭据不应写撤销条目")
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

// 条目数达到软线时，带了用户 UID 的单点撤销改写该用户的 User 条目，并合并该用户已被它覆盖的条目：单点
// 条目与更早、更短的 User 条目删掉；一次性标记、别的用户的条目、刚写不久的条目（creationTimestamp 离
// notBefore 不到 1 秒加时钟偏差）、比新 User 条目到期更晚的 User 条目都留着。没有 UID 的照常写单点条目。
func TestSoftLimitEscalatesAndCompacts(t *testing.T) {
	c := newClock()
	cl := interceptor.NewClient(fake.NewClientBuilder().WithScheme(newScheme(t)).Build(), interceptor.Funcs{Create: stampCreate(c)})
	reg := prometheus.NewRegistry()
	count := 0
	w := &Writer{Client: cl, Now: c.Now, Registerer: reg, SoftLimit: 5, Count: func() int { return count }}
	ctx := t.Context()
	exp := c.Now().Add(time.Hour)
	revoke := func(req Request) {
		t.Helper()
		if err := w.RevokeRequest(ctx, req); err != nil {
			t.Fatalf("RevokeRequest(%+v) = %v", req, err)
		}
	}

	revoke(Request{Type: iamv1alpha1.RevocationSession, Subject: "sid-1", UserUID: "uid-1", ExpiresAt: exp})
	revoke(Request{Type: iamv1alpha1.RevocationGrant, Subject: "gid-1", UserUID: "uid-1", ExpiresAt: exp})
	revoke(Request{Type: iamv1alpha1.RevocationToken, Subject: "jti-1", UserUID: "uid-1", ExpiresAt: exp})
	revoke(Request{Type: iamv1alpha1.RevocationSession, Subject: "sid-2", UserUID: "uid-2", ExpiresAt: exp})
	// 管理员早先的两次强制下线：一条到期比升级写的 User 条目早（被覆盖），一条更晚（不被覆盖）。
	oldShort := iamv1alpha1.UserRevocationName("uid-1", c.Now().Add(-time.Hour))
	oldLong := iamv1alpha1.UserRevocationName("uid-1", c.Now().Add(-2*time.Hour))
	revoke(Request{Type: iamv1alpha1.RevocationUser, Subject: "uid-1", NotBefore: c.Now().Add(-time.Hour), ExpiresAt: exp,
		Reason: iamv1alpha1.RevocationReasonAdminRevoke})
	revoke(Request{Type: iamv1alpha1.RevocationUser, Subject: "uid-1", NotBefore: c.Now().Add(-2 * time.Hour),
		ExpiresAt: c.Now().Add(60 * 24 * time.Hour), Reason: iamv1alpha1.RevocationReasonAdminRevoke})
	if err := w.MarkUsed(ctx, "reauth-jti", exp); err != nil {
		t.Fatal(err)
	}
	// MarkUsed 不打用户标签；这里手工给一次性标记打上，验证合并时也不删它。
	marker := listRevocations(t, cl)[iamv1alpha1.RevocationName(iamv1alpha1.RevocationToken, "reauth-jti")]
	marker.Labels = map[string]string{iamv1alpha1.LabelOAuthUser: iamv1alpha1.OAuthLabelValue("uid-1")}
	if err := cl.Update(ctx, &marker); err != nil {
		t.Fatal(err)
	}
	// 两分钟后又撤了一枚令牌，半分钟后升级：这条离 notBefore 不到 1 秒加时钟偏差，留着。
	c.Advance(2 * time.Minute)
	revoke(Request{Type: iamv1alpha1.RevocationToken, Subject: "jti-recent", UserUID: "uid-1", ExpiresAt: exp})
	c.Advance(30 * time.Second)

	count = 5
	revoke(Request{Type: iamv1alpha1.RevocationSession, Subject: "sid-3", UserUID: "uid-1", ExpiresAt: exp, Reason: iamv1alpha1.RevocationReasonLogout})
	got := listRevocations(t, cl)
	user, ok := got[iamv1alpha1.UserRevocationName("uid-1", c.Now())]
	if !ok || user.Spec.Reason != iamv1alpha1.RevocationReasonLogout ||
		!user.Spec.ExpiresAt.Time.Equal(c.Now().Add(DefaultUserTTL)) {
		t.Fatalf("应写 uid-1 的 User 条目（notBefore 现在、到期 30 天）：%v", got)
	}
	for _, gone := range []string{
		iamv1alpha1.RevocationName(iamv1alpha1.RevocationSession, "sid-1"),
		iamv1alpha1.RevocationName(iamv1alpha1.RevocationGrant, "gid-1"),
		iamv1alpha1.RevocationName(iamv1alpha1.RevocationToken, "jti-1"),
		iamv1alpha1.RevocationName(iamv1alpha1.RevocationSession, "sid-3"),
		oldShort,
	} {
		if _, ok := got[gone]; ok {
			t.Errorf("%s 应被合并掉（或根本不写）", gone)
		}
	}
	for _, kept := range []string{
		iamv1alpha1.RevocationName(iamv1alpha1.RevocationSession, "sid-2"),
		iamv1alpha1.RevocationName(iamv1alpha1.RevocationToken, "reauth-jti"),
		iamv1alpha1.RevocationName(iamv1alpha1.RevocationToken, "jti-recent"),
		oldLong,
	} {
		if _, ok := got[kept]; !ok {
			t.Errorf("%s 不应被合并", kept)
		}
	}
	if v := testutil.ToFloat64(writerMetricsFor(reg).escalations); v != 1 {
		t.Errorf("升级计数 = %v", v)
	}
	if v := testutil.ToFloat64(writerMetricsFor(reg).compacted); v != 4 {
		t.Errorf("合并计数 = %v，期望 4", v)
	}

	// 没有 UID 的单点撤销照常写。
	revoke(Request{Type: iamv1alpha1.RevocationSession, Subject: "sid-4", ExpiresAt: exp})
	if _, ok := listRevocations(t, cl)[iamv1alpha1.RevocationName(iamv1alpha1.RevocationSession, "sid-4")]; !ok {
		t.Fatal("没有 UID 时应写单点条目")
	}
}

// 升级撞上同名的 User 条目（同一秒里该用户已有一条，例如管理员刚强制下线、只留 12 小时）：它覆盖得了这次
// 撤销就沿用它，合并时只删它覆盖得了的条目；覆盖不了（到期更早）就顺延到下一秒另写一条，不能把已有的那条
// 当成功——它到期之后这次撤销的凭据就又有效了。
func TestEscalationOntoExistingUserEntry(t *testing.T) {
	c := newClock()
	cl := interceptor.NewClient(fake.NewClientBuilder().WithScheme(newScheme(t)).Build(), interceptor.Funcs{Create: stampCreate(c)})
	count := 0
	w := &Writer{Client: cl, Now: c.Now, Registerer: prometheus.NewRegistry(), SoftLimit: 5, Count: func() int { return count }}
	ctx := t.Context()
	day := 24 * time.Hour
	revoke := func(req Request) {
		t.Helper()
		if err := w.RevokeRequest(ctx, req); err != nil {
			t.Fatalf("RevokeRequest(%+v) = %v", req, err)
		}
	}

	// 十分钟前撤的一个会话（1 小时）与一个刷新令牌族（30 天）。
	revoke(Request{Type: iamv1alpha1.RevocationSession, Subject: "sid-old", UserUID: "uid-1", ExpiresAt: c.Now().Add(time.Hour)})
	revoke(Request{Type: iamv1alpha1.RevocationGrant, Subject: "gid-old", UserUID: "uid-1", ExpiresAt: c.Now().Add(30 * day)})
	c.Advance(10 * time.Minute)
	now := c.Now()
	sessOld := iamv1alpha1.RevocationName(iamv1alpha1.RevocationSession, "sid-old")
	grantOld := iamv1alpha1.RevocationName(iamv1alpha1.RevocationGrant, "gid-old")
	admin := iamv1alpha1.UserRevocationName("uid-1", now)
	next := iamv1alpha1.UserRevocationName("uid-1", now.Add(time.Second))
	revoke(Request{Type: iamv1alpha1.RevocationUser, Subject: "uid-1", NotBefore: now, ExpiresAt: now.Add(12 * time.Hour),
		Reason: iamv1alpha1.RevocationReasonAdminRevoke})

	// 同一秒里软线上的会话撤销（1 小时）：管理员那条覆盖得了，沿用；合并只删 1 小时的会话条目。
	count = 5
	revoke(Request{Type: iamv1alpha1.RevocationSession, Subject: "sid-new", UserUID: "uid-1", ExpiresAt: now.Add(time.Hour)})
	got := listRevocations(t, cl)
	if _, ok := got[next]; ok {
		t.Fatal("同名条目覆盖得了时不应另写一条")
	}
	if _, ok := got[sessOld]; ok {
		t.Error("1 小时的会话条目在 12 小时的 User 条目之内，应被合并")
	}
	if _, ok := got[grantOld]; !ok {
		t.Fatal("30 天的族条目比 12 小时的 User 条目活得久，不应被合并")
	}

	// 同一秒里软线上的族撤销（30 天）：管理员那条覆盖不了，顺延到下一秒另写；新条目覆盖了旧的族条目与
	// 管理员那条，都合并掉。
	revoke(Request{Type: iamv1alpha1.RevocationGrant, Subject: "gid-new", UserUID: "uid-1", ExpiresAt: now.Add(30 * day)})
	got = listRevocations(t, cl)
	u, ok := got[next]
	if !ok || !u.Spec.NotBefore.Time.Equal(now.Add(time.Second)) || u.Spec.ExpiresAt.Time.Before(now.Add(30*day)) {
		t.Fatalf("应顺延到下一秒写 User 条目、到期覆盖 30 天的族：%v", got)
	}
	for _, gone := range []string{grantOld, admin, iamv1alpha1.RevocationName(iamv1alpha1.RevocationGrant, "gid-new")} {
		if _, ok := got[gone]; ok {
			t.Errorf("%s 应被新的 User 条目覆盖并合并（或根本不写）", gone)
		}
	}
}

// 升级与合并之间别的请求刚写进的条目（撤的可能是 notBefore 之后签发的凭据）不删：删了等于取消撤销。
func TestCompactKeepsEntriesWrittenDuringEscalation(t *testing.T) {
	c := newClock()
	base := fake.NewClientBuilder().WithScheme(newScheme(t)).Build()
	stamp := stampCreate(c)
	cl := interceptor.NewClient(base, interceptor.Funcs{
		Create: func(ctx context.Context, cw client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if err := stamp(ctx, cw, obj, opts...); err != nil {
				return err
			}
			if r := obj.(*iamv1alpha1.Revocation); r.Spec.Type == iamv1alpha1.RevocationUser {
				// 另一个副本在 User 条目写下之后、合并列出之前撤了一个刚登录的会话。
				return stamp(ctx, cw, &iamv1alpha1.Revocation{
					ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: iamv1alpha1.RevocationName(iamv1alpha1.RevocationSession, "sid-concurrent"),
						Labels: map[string]string{iamv1alpha1.LabelOAuthUser: iamv1alpha1.OAuthLabelValue("uid-1")}},
					Spec: iamv1alpha1.RevocationSpec{Type: iamv1alpha1.RevocationSession, Subject: "sid-concurrent",
						ExpiresAt: metav1.NewTime(c.Now().Add(time.Hour))},
				})
			}
			return nil
		},
	})
	w := &Writer{Client: cl, Now: c.Now, Registerer: prometheus.NewRegistry(), SoftLimit: 1, Count: func() int { return 1 }}
	if err := w.RevokeRequest(t.Context(), Request{Type: iamv1alpha1.RevocationSession, Subject: "sid-1", UserUID: "uid-1",
		ExpiresAt: c.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	got := listRevocations(t, base)
	if _, ok := got[iamv1alpha1.UserRevocationName("uid-1", c.Now())]; !ok {
		t.Fatalf("应写 User 条目：%v", got)
	}
	if _, ok := got[iamv1alpha1.RevocationName(iamv1alpha1.RevocationSession, "sid-concurrent")]; !ok {
		t.Fatal("升级之后才写的条目不在 User 条目的覆盖之内，不应被合并")
	}
}

// coveredBy 的判断：被删的条目不比 User 条目晚到期；单点条目的 creationTimestamp 加 1 秒（截断）再加时钟偏差
// 不晚于 notBefore；更早的 User 条目比 notBefore。
func TestCoveredBy(t *testing.T) {
	nb := time.Unix(1_797_000_000, 0)
	u := &iamv1alpha1.Revocation{Spec: iamv1alpha1.RevocationSpec{Type: iamv1alpha1.RevocationUser, Subject: "uid-1",
		NotBefore: &metav1.Time{Time: nb}, ExpiresAt: metav1.NewTime(nb.Add(30 * 24 * time.Hour))}}
	single := func(typ iamv1alpha1.RevocationType, created time.Time, exp time.Duration) *iamv1alpha1.Revocation {
		r := &iamv1alpha1.Revocation{Spec: iamv1alpha1.RevocationSpec{Type: typ, Subject: "x", ExpiresAt: metav1.NewTime(nb.Add(exp))}}
		if !created.IsZero() {
			r.CreationTimestamp = metav1.NewTime(created)
		}
		return r
	}
	user := func(subject string, notBefore time.Time, exp time.Duration) *iamv1alpha1.Revocation {
		return &iamv1alpha1.Revocation{Spec: iamv1alpha1.RevocationSpec{Type: iamv1alpha1.RevocationUser, Subject: subject,
			NotBefore: &metav1.Time{Time: notBefore}, ExpiresAt: metav1.NewTime(nb.Add(exp))}}
	}
	skewed := time.Second + MaxClockSkew
	for _, tc := range []struct {
		name string
		r, u *iamv1alpha1.Revocation
		want bool
	}{
		{"早就写下的会话", single(iamv1alpha1.RevocationSession, nb.Add(-time.Hour), time.Hour), u, true},
		{"恰好 1 秒加时钟偏差之前", single(iamv1alpha1.RevocationToken, nb.Add(-skewed), time.Hour), u, true},
		{"时钟偏差之内", single(iamv1alpha1.RevocationToken, nb.Add(-skewed+time.Second), time.Hour), u, false},
		{"升级之后才写", single(iamv1alpha1.RevocationSession, nb, time.Hour), u, false},
		{"没有 creationTimestamp", single(iamv1alpha1.RevocationGrant, time.Time{}, time.Hour), u, false},
		{"到期与 User 条目相同", single(iamv1alpha1.RevocationGrant, nb.Add(-time.Hour), 30*24*time.Hour), u, true},
		{"比 User 条目晚到期", single(iamv1alpha1.RevocationGrant, nb.Add(-time.Hour), 30*24*time.Hour+time.Second), u, false},
		{"更早更短的 User 条目", user("uid-1", nb.Add(-time.Hour), 24*time.Hour), u, true},
		{"同一 notBefore 的 User 条目", user("uid-1", nb, 24*time.Hour), u, true},
		{"更晚的 User 条目", user("uid-1", nb.Add(time.Second), 24*time.Hour), u, false},
		{"更长的 User 条目", user("uid-1", nb.Add(-time.Hour), 31*24*time.Hour), u, false},
		{"别的用户的 User 条目", user("uid-2", nb.Add(-time.Hour), time.Hour), u, false},
		{"覆盖方没有 notBefore", single(iamv1alpha1.RevocationSession, nb.Add(-time.Hour), time.Hour),
			&iamv1alpha1.Revocation{Spec: iamv1alpha1.RevocationSpec{Type: iamv1alpha1.RevocationUser, ExpiresAt: u.Spec.ExpiresAt}}, false},
		{"覆盖方不是 User 条目", single(iamv1alpha1.RevocationSession, nb.Add(-time.Hour), time.Hour),
			single(iamv1alpha1.RevocationSession, nb.Add(-time.Hour), 30*24*time.Hour), false},
	} {
		if got := coveredBy(tc.r, tc.u); got != tc.want {
			t.Errorf("%s：coveredBy = %v，期望 %v", tc.name, got, tc.want)
		}
	}
}

// 撞上配额：能升级的升级；User 条目也写不进、或没有 UID 时记“列表已满”，令牌签发被拒，之后任何一次写入
// 成功即恢复（不等写入的恢复见 TestListFullSelfHeals）。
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

// “列表已满”自己恢复，不必等一次无关的撤销写成功（安静的系统里可能很久都没有）：有 Count 时条目数比写不进
// 时少了 1%（至少一条）即恢复，中间不需要任何写入；恢复后仍写不进就再置上，以那时的条目数为准。没有 Count
// 时按 fullRetry 退避。
func TestListFullSelfHeals(t *testing.T) {
	c := newClock()
	cl := interceptor.NewClient(fake.NewClientBuilder().WithScheme(newScheme(t)).Build(), interceptor.Funcs{
		Create: func(_ context.Context, _ client.WithWatch, obj client.Object, _ ...client.CreateOption) error {
			return quotaError(obj.GetName())
		},
	})
	reg := prometheus.NewRegistry()
	count := 1000
	w := &Writer{Client: cl, Now: c.Now, Registerer: reg, Count: func() int { return count }}
	ctx := t.Context()
	exp := c.Now().Add(time.Hour)
	fill := func(sid string) {
		t.Helper()
		if err := w.RevokeRequest(ctx, Request{Type: iamv1alpha1.RevocationSession, Subject: sid, ExpiresAt: exp}); !errors.Is(err, ErrListFull) {
			t.Fatalf("没有 UID、配额已满时应 ErrListFull，得到 %v", err)
		}
		if err := w.IssuanceAllowed(); !errors.Is(err, ErrListFull) {
			t.Fatalf("列表满时应拒绝签发：%v", err)
		}
	}
	allowed := func() bool { return w.IssuanceAllowed() == nil }

	fill("sid-1")
	for _, tc := range []struct {
		count int
		want  bool
	}{
		{1000, false}, // 没有变化
		{995, false},  // 回收了几条，还不到 1%
		{991, false},
		{990, true}, // 少了 1%：恢复，其间没有任何写入
	} {
		count = tc.count
		if got := allowed(); got != tc.want {
			t.Fatalf("条目数 %d：放行签发 = %v，期望 %v", tc.count, got, tc.want)
		}
	}
	if w.Full() || testutil.ToFloat64(writerMetricsFor(reg).full) != 0 {
		t.Fatal("恢复后不再算满，指标归零")
	}

	// 恢复后其实仍写不进：再置上，以这次的条目数为准。
	count = 995
	fill("sid-2")
	if count = 990; allowed() {
		t.Fatal("以第二次写不进时的 995 条为准，990 条还不到 1%")
	}
	if count = 985; !allowed() {
		t.Fatal("995 条少了 1%，应恢复")
	}

	// 条目数很少时回差至少一条。
	count = 3
	fill("sid-3")
	if count = 2; !allowed() {
		t.Fatal("少了一条即恢复")
	}

	// 没有 Count：最近一次写不进之后过了 fullRetry 才恢复。
	w2 := &Writer{Client: cl, Now: c.Now, Registerer: prometheus.NewRegistry()}
	if err := w2.RevokeRequest(ctx, Request{Type: iamv1alpha1.RevocationSession, Subject: "sid-x", ExpiresAt: exp}); !errors.Is(err, ErrListFull) {
		t.Fatal(err)
	}
	c.Advance(fullRetry - time.Second)
	if w2.IssuanceAllowed() == nil {
		t.Fatal("退避期内仍拒绝签发")
	}
	c.Advance(time.Second)
	if err := w2.IssuanceAllowed(); err != nil {
		t.Fatalf("退避期过后应放行，由下一次写入重新探测：%v", err)
	}

	// 有 Count，但写不进时它给的是 0（索引还没同步）：比不出“少了 1%”，同样按 fullRetry 退避，不会一直
	// 拒绝签发。
	zero := 0
	w3 := &Writer{Client: cl, Now: c.Now, Registerer: prometheus.NewRegistry(), Count: func() int { return zero }}
	if err := w3.RevokeRequest(ctx, Request{Type: iamv1alpha1.RevocationSession, Subject: "sid-y", ExpiresAt: exp}); !errors.Is(err, ErrListFull) {
		t.Fatal(err)
	}
	if w3.IssuanceAllowed() == nil {
		t.Fatal("刚写不进时应拒绝签发")
	}
	c.Advance(fullRetry)
	if err := w3.IssuanceAllowed(); err != nil {
		t.Fatalf("写不进时条目数为 0，退避期过后应放行：%v", err)
	}
}

// 直接写的 User 撤销（管理员强制下线、改密码）撞上同一秒里同一用户已有的 User 条目：已有的到期不早于这次
// 要求的就沿用（重试、重复的请求不多占配额）；更早到期就顺延到下一秒另写一条——不能当成功，否则已有那条
// 到期之后，这次要撤的凭据又有效了。
func TestUserRevocationOntoExistingEntry(t *testing.T) {
	c := newClock()
	cl := fake.NewClientBuilder().WithScheme(newScheme(t)).Build()
	w := &Writer{Client: cl, Now: c.Now, Registerer: prometheus.NewRegistry()}
	ctx := t.Context()
	now := c.Now()
	day := 24 * time.Hour
	this := iamv1alpha1.UserRevocationName("uid-1", now)
	next := iamv1alpha1.UserRevocationName("uid-1", now.Add(time.Second))
	revokeUser := func(exp time.Duration) {
		t.Helper()
		if err := w.Revoke(ctx, authserver.RevokeUser, "uid-1", now, now.Add(exp), iamv1alpha1.RevocationReasonAdminRevoke); err != nil {
			t.Fatal(err)
		}
	}

	revokeUser(12 * time.Hour)
	revokeUser(12 * time.Hour) // 重复的请求
	revokeUser(time.Hour)      // 已有的那条更晚到期，覆盖得了
	got := listRevocations(t, cl)
	if len(got) != 1 || !got[this].Spec.ExpiresAt.Time.Equal(now.Add(12*time.Hour)) {
		t.Fatalf("已有的条目覆盖得了时不应另写：%v", got)
	}

	revokeUser(30 * day) // 已有的那条只到 12 小时之后
	got = listRevocations(t, cl)
	u, ok := got[next]
	if !ok || !u.Spec.NotBefore.Time.Equal(now.Add(time.Second)) || !u.Spec.ExpiresAt.Time.Equal(now.Add(30*day)) {
		t.Fatalf("应顺延到下一秒写一条到期 30 天的 User 条目：%v", got)
	}
	if _, ok := got[this]; !ok {
		t.Fatal("已有的条目不该被动")
	}

	// 第三个名字还空着：写进去。之后再要更长的，试过的名字都被覆盖不了的条目占着，报错而不当成功。
	revokeUser(60 * day)
	if u, ok := listRevocations(t, cl)[iamv1alpha1.UserRevocationName("uid-1", now.Add(2*time.Second))]; !ok ||
		!u.Spec.ExpiresAt.Time.Equal(now.Add(60*day)) {
		t.Fatal("应顺延两秒写进第三个名字")
	}
	err := w.Revoke(ctx, authserver.RevokeUser, "uid-1", now, now.Add(90*day), "")
	if err == nil || errors.Is(err, ErrListFull) || !strings.Contains(err.Error(), "do not cover") {
		t.Fatalf("名字都被覆盖不了的条目占了时应报错：%v", err)
	}
	if w.Full() {
		t.Fatal("这不是列表满")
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
	if m.Spec.Type != iamv1alpha1.RevocationToken || m.Spec.Reason != iamv1alpha1.RevocationReasonOneTimeUsed ||
		!m.Spec.ExpiresAt.Time.Equal(exp) {
		t.Fatalf("标记 = %+v（到期应是凭据的自然到期）", m.Spec)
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
