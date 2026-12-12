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
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/authentication/user"
	toolscache "k8s.io/client-go/tools/cache"
	fcache "k8s.io/client-go/tools/cache/testing"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/authserver/revocation/heartbeat"
	"matrspace.com/matrspace/internal/cachefresh"
	"matrspace.com/matrspace/internal/gateway/identity"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *clock { return &clock{t: time.Unix(1_797_000_000, 0)} }

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }

func (c *clock) Advance(d time.Duration) { c.mu.Lock(); defer c.mu.Unlock(); c.t = c.t.Add(d) }

const ns = iamv1alpha1.IdentityNamespace

func rvk(name string, typ iamv1alpha1.RevocationType, subject string) *iamv1alpha1.Revocation {
	return &iamv1alpha1.Revocation{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, ResourceVersion: "1"},
		Spec: iamv1alpha1.RevocationSpec{
			Type: typ, Subject: subject, ExpiresAt: metav1.NewTime(time.Unix(1_797_003_600, 0)),
		},
	}
}

func userRvk(uid string, notBefore time.Time) *iamv1alpha1.Revocation {
	r := rvk(iamv1alpha1.UserRevocationName(uid, notBefore), iamv1alpha1.RevocationUser, uid)
	r.Spec.NotBefore = &metav1.Time{Time: notBefore}
	return r
}

func heartbeatObj(beat time.Time) *iamv1alpha1.Revocation {
	r := rvk(heartbeat.Name, iamv1alpha1.RevocationToken, heartbeat.Name)
	r.Annotations = map[string]string{heartbeat.AnnotationBeat: strconv.FormatInt(beat.Unix(), 10)}
	return r
}

// newFreshIndex 返回一个已同步、刚见过心跳的索引，以及直接驱动它的事件处理器。
func newFreshIndex(t *testing.T, c *clock) (*Index, toolscache.ResourceEventHandlerDetailedFuncs) {
	t.Helper()
	ix := NewIndex(IndexOptions{Now: c.Now, Registerer: prometheus.NewRegistry()})
	h := ix.Handler().(toolscache.ResourceEventHandlerDetailedFuncs)
	h.AddFunc(heartbeatObj(c.Now()), true)
	ix.Freshness().MarkSynced()
	if err := ix.Freshness().Check(); err != nil {
		t.Fatalf("新建的索引应新鲜：%v", err)
	}
	return ix, h
}

// IsRevoked 的判定表（MCP 规格 10.2；决定 K-104）：会话、族、令牌按（类型, 主体）命中；User 条目按
// “签发早于该用户各条目 notBefore 的最大值”命中；类型不同的同名主体互不影响。
func TestIsRevokedTable(t *testing.T) {
	c := newClock()
	ix, h := newFreshIndex(t, c)
	t0 := time.Unix(1_797_000_000, 0)
	for _, obj := range []*iamv1alpha1.Revocation{
		rvk(iamv1alpha1.RevocationName(iamv1alpha1.RevocationSession, "sid-1"), iamv1alpha1.RevocationSession, "sid-1"),
		rvk(iamv1alpha1.RevocationName(iamv1alpha1.RevocationGrant, "gid-1"), iamv1alpha1.RevocationGrant, "gid-1"),
		rvk(iamv1alpha1.RevocationName(iamv1alpha1.RevocationToken, "jti-1"), iamv1alpha1.RevocationToken, "jti-1"),
		userRvk("uid-a", t0),
		userRvk("uid-a", t0.Add(-time.Hour)), // 同一用户较早的一条：以最晚的为准
		userRvk("uid-b", t0.Add(-time.Hour)),
	} {
		h.AddFunc(obj, true)
	}
	cases := []struct {
		name string
		c    Claims
		want bool
	}{
		{"空的凭据", Claims{}, false},
		{"会话命中", Claims{SessionID: "sid-1"}, true},
		{"别的会话", Claims{SessionID: "sid-2"}, false},
		{"族命中", Claims{GrantID: "gid-1"}, true},
		{"令牌命中", Claims{TokenID: "jti-1"}, true},
		{"类型不同不串：jti 等于会话 ID", Claims{TokenID: "sid-1"}, false},
		{"类型不同不串：会话 ID 等于 jti", Claims{SessionID: "jti-1"}, false},
		{"签发早于 notBefore", Claims{UserUID: "uid-a", IssuedAt: t0.Add(-time.Second)}, true},
		{"签发等于 notBefore 不撤", Claims{UserUID: "uid-a", IssuedAt: t0}, false},
		{"签发晚于 notBefore", Claims{UserUID: "uid-a", IssuedAt: t0.Add(time.Second)}, false},
		{"同一用户取最晚的 notBefore", Claims{UserUID: "uid-a", IssuedAt: t0.Add(-30 * time.Minute)}, true},
		{"别的用户的 notBefore 不同", Claims{UserUID: "uid-b", IssuedAt: t0.Add(-30 * time.Minute)}, false},
		{"签发时刻未知而有 User 条目：撤销", Claims{UserUID: "uid-b"}, true},
		{"没有 User 条目的用户", Claims{UserUID: "uid-c"}, false},
		{"任一命中即撤销", Claims{UserUID: "uid-c", IssuedAt: t0, SessionID: "sid-x", TokenID: "jti-1"}, true},
	}
	for _, tc := range cases {
		got, err := ix.IsRevoked(tc.c)
		if err != nil {
			t.Fatalf("%s：IsRevoked 返回错误 %v", tc.name, err)
		}
		if got != tc.want {
			t.Errorf("%s：IsRevoked(%+v) = %v，期望 %v", tc.name, tc.c, got, tc.want)
		}
		wantErr := error(nil)
		if tc.want {
			wantErr = ErrRevoked
		}
		if err := ix.Check(tc.c); !errors.Is(err, wantErr) || (wantErr == nil && err != nil) {
			t.Errorf("%s：Check = %v，期望 %v", tc.name, err, wantErr)
		}
	}
	if n := ix.Len(); n != 6 {
		t.Fatalf("Len() = %d，期望 6（不含心跳对象）", n)
	}
	if nb, ok := ix.UserNotBefore("uid-a"); !ok || !nb.Equal(t0) {
		t.Fatalf("UserNotBefore(uid-a) = %v, %v", nb, ok)
	}
	if _, ok := ix.UserNotBefore("uid-c"); ok {
		t.Fatal("没有 User 条目的用户 UserNotBefore 的 ok 应为假")
	}
}

// 删除撤掉索引项（含 DeletedFinalStateUnknown）；同一用户删掉较晚的一条后回落到较早的；别的命名空间里的
// 对象、心跳对象、不认识的对象都不进索引；没有 notBefore 的 User 条目按“全撤”处理。
func TestIndexUpdatesAndFilters(t *testing.T) {
	c := newClock()
	ix, h := newFreshIndex(t, c)
	t0 := c.Now()
	late, early := userRvk("uid-a", t0), userRvk("uid-a", t0.Add(-time.Hour))
	sess := rvk(iamv1alpha1.RevocationName(iamv1alpha1.RevocationSession, "sid-1"), iamv1alpha1.RevocationSession, "sid-1")
	other := rvk("session-other-ns", iamv1alpha1.RevocationSession, "sid-other")
	other.Namespace = "default"
	h.AddFunc(late, true)
	h.AddFunc(early, true)
	h.AddFunc(sess, true)
	h.AddFunc(other, true)
	h.AddFunc(&iamv1alpha1.User{}, true)
	h.AddFunc(rvk(heartbeat.Name, iamv1alpha1.RevocationToken, "jti-hb"), false)

	if revoked, _ := ix.IsRevoked(Claims{SessionID: "sid-other"}); revoked {
		t.Fatal("别的命名空间里的条目不应生效")
	}
	if revoked, _ := ix.IsRevoked(Claims{TokenID: "jti-hb"}); revoked {
		t.Fatal("心跳对象不应当作撤销")
	}
	if revoked, _ := ix.IsRevoked(Claims{TokenID: heartbeat.Name}); revoked {
		t.Fatal("心跳对象不应当作撤销")
	}
	if n := ix.Len(); n != 3 {
		t.Fatalf("Len() = %d，期望 3", n)
	}

	h.DeleteFunc(toolscache.DeletedFinalStateUnknown{Key: ns + "/" + late.Name, Obj: late})
	if revoked, _ := ix.IsRevoked(Claims{UserUID: "uid-a", IssuedAt: t0.Add(-time.Minute)}); revoked {
		t.Fatal("删掉较晚的 User 条目后应回落到较早的 notBefore")
	}
	if revoked, _ := ix.IsRevoked(Claims{UserUID: "uid-a", IssuedAt: t0.Add(-2 * time.Hour)}); !revoked {
		t.Fatal("较早的 User 条目仍应生效")
	}
	h.DeleteFunc(sess)
	h.DeleteFunc(early)
	if revoked, _ := ix.IsRevoked(Claims{SessionID: "sid-1", UserUID: "uid-a"}); revoked {
		t.Fatal("删除后不应再撤销")
	}
	if n := ix.Len(); n != 0 {
		t.Fatalf("全部删除后 Len() = %d", n)
	}

	broken := rvk("user-broken", iamv1alpha1.RevocationUser, "uid-z")
	h.AddFunc(broken, false)
	if revoked, _ := ix.IsRevoked(Claims{UserUID: "uid-z", IssuedAt: t0.Add(24 * time.Hour)}); !revoked {
		t.Fatal("没有 notBefore 的 User 条目应按全撤处理")
	}
	// Update 按新对象重建索引项（spec 不可变，这里只验证不会留下旧项）。
	moved := broken.DeepCopy()
	moved.Spec.Subject = "uid-y"
	h.UpdateFunc(broken, moved)
	if revoked, _ := ix.IsRevoked(Claims{UserUID: "uid-z", IssuedAt: t0}); revoked {
		t.Fatal("Update 之后旧的索引项应撤掉")
	}
}

// OnRevoke 只在首次同步之后的新条目上调用，带上条目内容与用户标签。
func TestOnRevokeHooks(t *testing.T) {
	c := newClock()
	ix, h := newFreshIndex(t, c)
	var got []Entry
	ix.OnRevoke(func(e Entry) { got = append(got, e) })
	ix.OnRevoke(nil)
	h.AddFunc(rvk("session-a", iamv1alpha1.RevocationSession, "sid-a"), true)
	if len(got) != 0 {
		t.Fatalf("首次同步时已有的条目不应触发回调：%+v", got)
	}
	s := rvk("session-b", iamv1alpha1.RevocationSession, "sid-b")
	s.Labels = map[string]string{iamv1alpha1.LabelOAuthUser: iamv1alpha1.OAuthLabelValue("uid-1")}
	h.AddFunc(s, false)
	u := userRvk("uid-1", c.Now())
	h.AddFunc(u, false)
	h.AddFunc(heartbeatObj(c.Now()), false)
	if len(got) != 2 {
		t.Fatalf("回调 %d 次，期望 2：%+v", len(got), got)
	}
	if got[0].Type != iamv1alpha1.RevocationSession || got[0].Subject != "sid-b" || got[0].UserHash != iamv1alpha1.OAuthLabelValue("uid-1") {
		t.Errorf("第一次回调 = %+v", got[0])
	}
	if got[1].Type != iamv1alpha1.RevocationUser || got[1].Subject != "uid-1" || !got[1].NotBefore.Equal(c.Now()) {
		t.Errorf("第二次回调 = %+v", got[1])
	}
}

// 心跳的语义（MCP 规格 10.3）：首次同步时列出的心跳对象按注解时刻算；之后只有注解变了才算一次心跳，
// 按看到它的本地时刻算；resync 送来的相同对象、只改了标签的对象都不算。超过 60 秒没有心跳即落后。
func TestHeartbeatSemantics(t *testing.T) {
	c := newClock()
	reg := prometheus.NewRegistry()
	ix := NewIndex(IndexOptions{Now: c.Now, Registerer: reg})
	h := ix.Handler().(toolscache.ResourceEventHandlerDetailedFuncs)
	stale := func() float64 { return staleMetric(t, reg) }

	if _, err := ix.IsRevoked(Claims{SessionID: "x"}); !errors.Is(err, identity.ErrUnavailable) || reasonOf(err) != cachefresh.ReasonNotSynced {
		t.Fatalf("未同步时应 503（NotSynced），得到 %v", err)
	}
	ix.Freshness().MarkSynced()
	if _, err := ix.IsRevoked(Claims{}); reasonOf(err) != cachefresh.ReasonNoHeartbeat {
		t.Fatalf("没见过心跳时应 503（NoHeartbeat），得到 %v", err)
	}

	// 网关重启时 controller-manager 已停了 50 秒：首次同步列出的心跳按注解算，10 秒多一点后就落后。
	old := heartbeatObj(c.Now().Add(-50 * time.Second))
	h.AddFunc(old, true)
	if _, err := ix.IsRevoked(Claims{}); err != nil {
		t.Fatalf("注解在 60 秒内时应新鲜：%v", err)
	}
	c.Advance(11 * time.Second)
	if _, err := ix.IsRevoked(Claims{}); reasonOf(err) != cachefresh.ReasonHeartbeatTooOld {
		t.Fatalf("首次同步列出的旧心跳不应当作刚收到的：%v", err)
	}
	if stale() != 1 {
		t.Fatal("落后时指标应为 1")
	}

	// resync：新旧相同，不算心跳。只改标签也不算。
	h.UpdateFunc(old, old)
	relabeled := old.DeepCopy()
	relabeled.Labels = map[string]string{"x": "y"}
	relabeled.ResourceVersion = "2"
	h.UpdateFunc(old, relabeled)
	if _, err := ix.IsRevoked(Claims{}); err == nil {
		t.Fatal("没有新的心跳时不应恢复")
	}

	// controller-manager 写了一次心跳：注解变了，按看到的本地时刻算（注解里的时钟不必与本地一致）。
	skewed := relabeled.DeepCopy()
	skewed.Annotations[heartbeat.AnnotationBeat] = strconv.FormatInt(c.Now().Add(-10*time.Minute).Unix(), 10)
	skewed.ResourceVersion = "3"
	h.UpdateFunc(relabeled, skewed)
	if _, err := ix.IsRevoked(Claims{}); err != nil {
		t.Fatalf("新的心跳之后应新鲜：%v", err)
	}
	if stale() != 0 {
		t.Fatal("新鲜时指标应为 0")
	}
	c.Advance(heartbeat.MaxAge)
	if _, err := ix.IsRevoked(Claims{}); err != nil {
		t.Fatalf("正好 60 秒仍新鲜：%v", err)
	}
	c.Advance(time.Second)
	if _, err := ix.IsRevoked(Claims{}); reasonOf(err) != cachefresh.ReasonHeartbeatTooOld {
		t.Fatalf("超过 60 秒应落后：%v", err)
	}

	// 心跳对象被删后重建（首次同步之后的新建）：按看到的时刻算。
	h.DeleteFunc(skewed)
	h.AddFunc(heartbeatObj(c.Now().Add(-time.Hour)), false)
	if _, err := ix.IsRevoked(Claims{}); err != nil {
		t.Fatalf("重建的心跳对象应算一次心跳：%v", err)
	}
}

// 检查点 1 的 P1.7 一项：心跳过期 → 503。撤销列表落后时，依赖它的认证经 identity.WithAuthentication 得到
// 503 与 Retry-After: 5，不放行；已撤销的凭据照常 401（撤销了就是撤销了，不因落后变成 503）。
func TestStaleHeartbeatIs503(t *testing.T) {
	c := newClock()
	ix, h := newFreshIndex(t, c)
	h.AddFunc(rvk("session-revoked", iamv1alpha1.RevocationSession, "sid-revoked"), false)

	auth := identity.AuthenticatorFunc(func(r *http.Request) (*identity.Result, bool, error) {
		sid := r.Header.Get("X-Test-Session")
		if err := ix.Check(Claims{SessionID: sid, UserUID: "uid-1", IssuedAt: c.Now().Add(-time.Minute)}); err != nil {
			if errors.Is(err, ErrRevoked) {
				return nil, false, nil
			}
			return nil, false, err
		}
		return &identity.Result{
			User:       &user.DefaultInfo{Name: "matr:user:alice", UID: "uid-1"},
			Credential: assertion.CredentialOIDC, SessionID: sid, CredentialID: sid,
		}, true, nil
	})
	handler := identity.WithAuthentication(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}), auth, assertion.ChannelMCP)
	call := func(sid string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		req.Header.Set("X-Test-Session", sid)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	if rec := call("sid-ok"); rec.Code != http.StatusNoContent {
		t.Fatalf("心跳新鲜时应放行，得到 %d", rec.Code)
	}
	c.Advance(heartbeat.MaxAge + time.Second)
	rec := call("sid-ok")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "5" {
		t.Fatalf("心跳过期时应 503 + Retry-After: 5，得到 %d %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	if rec := call("sid-revoked"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("已撤销的会话在落后时仍应 401，得到 %d", rec.Code)
	}
	if got := strconv.Itoa(int(cachefresh.RetryAfter / time.Second)); got != rec.Header().Get("Retry-After") {
		t.Fatalf("cachefresh.RetryAfter（%s 秒）与认证过滤器写的 Retry-After 不一致", got)
	}
}

// Attach 在真实的 SharedIndexInformer 上登记：首次同步以处理器收齐初始列表为准；之后的增删经 watch 到达。
func TestAttachToInformer(t *testing.T) {
	c := newClock()
	src := fcache.NewFakeControllerSource()
	src.Add(heartbeatObj(c.Now()))
	src.Add(rvk("session-a", iamv1alpha1.RevocationSession, "sid-a"))
	inf := toolscache.NewSharedIndexInformer(src, &iamv1alpha1.Revocation{}, 0, toolscache.Indexers{})
	ix := NewIndex(IndexOptions{Now: c.Now, Registerer: prometheus.NewRegistry()})
	if err := ix.Attach(inf); err != nil {
		t.Fatal(err)
	}
	var hooked sync.WaitGroup
	hooked.Add(1)
	ix.OnRevoke(func(e Entry) {
		if e.Subject == "sid-b" {
			hooked.Done()
		}
	})
	stop := make(chan struct{})
	defer close(stop)
	go inf.Run(stop)
	if !toolscache.WaitForCacheSync(stop, inf.HasSynced) {
		t.Fatal("informer 没有同步")
	}
	waitFor(t, func() bool { return ix.Freshness().Synced() })
	if revoked, err := ix.IsRevoked(Claims{SessionID: "sid-a"}); err != nil || !revoked {
		t.Fatalf("初始列表里的条目：%v, %v", revoked, err)
	}
	src.Add(rvk("session-b", iamv1alpha1.RevocationSession, "sid-b"))
	hooked.Wait()
	if revoked, err := ix.IsRevoked(Claims{SessionID: "sid-b"}); err != nil || !revoked {
		t.Fatalf("watch 到达的条目：%v, %v", revoked, err)
	}
	src.Delete(rvk("session-a", iamv1alpha1.RevocationSession, "sid-a"))
	waitFor(t, func() bool { r, _ := ix.IsRevoked(Claims{SessionID: "sid-a"}); return !r })
}

func reasonOf(err error) cachefresh.Reason {
	var se *cachefresh.StaleError
	if errors.As(err, &se) {
		return se.Reason
	}
	return ""
}

// staleMetric 读注册处里的 matr_identity_cache_stale{kind="revocation"}。
func staleMetric(t *testing.T, reg *prometheus.Registry) float64 {
	t.Helper()
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, mf := range mfs {
		if mf.GetName() != cachefresh.MetricStale {
			continue
		}
		for _, m := range mf.GetMetric() {
			for _, l := range m.GetLabel() {
				if l.GetName() == "kind" && l.GetValue() == string(cachefresh.KindRevocation) {
					return m.GetGauge().GetValue()
				}
			}
		}
	}
	t.Fatalf("没有 %s{kind=revocation}", cachefresh.MetricStale)
	return 0
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("等待超时")
		}
		time.Sleep(time.Millisecond)
	}
}
