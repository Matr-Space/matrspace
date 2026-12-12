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

package longconn

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"k8s.io/apiserver/pkg/authentication/user"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/gateway/filters"
	"matrspace.com/matrspace/internal/gateway/identity"
	"matrspace.com/matrspace/internal/requestid"
	"matrspace.com/matrspace/internal/requestinfo"
)

func execEntry(cluster assertion.ClusterID, id string) Entry {
	return Entry{
		ID: id, Cluster: cluster, User: "matr:user:alice", UserUID: "u1",
		SessionID: "s1", Credential: assertion.CredentialSession, CredentialID: "s1",
		GroupsHash: GroupsHash([]string{"matr:authenticated"}), Kind: KindExec, MaxAge: time.Hour,
	}
}

func TestAdmitValidation(t *testing.T) {
	r, _ := testRegistry(t, Options{})
	ok := execEntry("c1", "j")
	cases := map[string]func(e *Entry){
		"种类为空":       func(e *Entry) { e.Kind = "" },
		"种类不认识":      func(e *Entry) { e.Kind = "shell" },
		"集群为空":       func(e *Entry) { e.Cluster = "" },
		"寿命为 0":      func(e *Entry) { e.MaxAge = 0 },
		"寿命为负":       func(e *Entry) { e.MaxAge = -time.Second },
		"寿命超过 24 小时": func(e *Entry) { e.MaxAge = assertion.MaxConnectionAgeLimit + time.Second },
		"空闲为负":       func(e *Entry) { e.IdleTimeout = -time.Second },
		// 撤销按这些字段匹配（决定 K-11）：缺了就有一类撤销关不掉这条连接，必须拒绝而不是登记。
		"主体名为空":         func(e *Entry) { e.User = "" },
		"主体 UID 为空":     func(e *Entry) { e.UserUID = "" },
		"凭据类别为空":        func(e *Entry) { e.Credential = "" },
		"凭据标识为空":        func(e *Entry) { e.CredentialID = "" },
		"组哈希为空":         func(e *Entry) { e.GroupsHash = "" },
		"会话凭据缺会话 ID":    func(e *Entry) { e.SessionID = "" },
		"会话凭据的会话 ID 不同": func(e *Entry) { e.SessionID = "s2" },
		"PAT 缺凭据标识": func(e *Entry) {
			e.Credential, e.CredentialID, e.SessionID = assertion.CredentialPAT, "", ""
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			e := ok
			mutate(&e)
			ctx, release, err := r.Admit(context.Background(), e)
			if err == nil || ctx != nil || release != nil {
				t.Fatalf("应拒绝：err=%v", err)
			}
			if !errors.Is(err, ErrInvalidEntry) {
				t.Fatalf("不合法的登记项应包着 ErrInvalidEntry：%v", err)
			}
			if errors.Is(err, ErrTooManyConnections) || errors.Is(err, ErrShutdown) {
				t.Fatalf("不合法的登记项不该报成上限或退出：%v", err)
			}
		})
	}
	accepted := map[string]func(e *Entry){
		"24 小时整": func(e *Entry) { e.MaxAge = assertion.MaxConnectionAgeLimit },
		// 个人访问令牌不属于会话：SessionID 为空，按 Credential + CredentialID 撤销。
		"PAT 不带会话": func(e *Entry) {
			e.Credential, e.CredentialID, e.SessionID = assertion.CredentialPAT, "pat-1", ""
		},
		// 交互式登录的令牌可以属于一个会话（登出时一起关），它的凭据标识不必是会话 ID。
		"OIDC 令牌属于会话": func(e *Entry) {
			e.Credential, e.CredentialID = assertion.CredentialOIDC, "tok-1"
		},
	}
	for name, mutate := range accepted {
		t.Run(name, func(t *testing.T) {
			e := ok
			mutate(&e)
			_, release, err := r.Admit(context.Background(), e)
			if err != nil {
				t.Fatalf("应接受：%v", err)
			}
			release()
		})
	}
	if n := len(r.Snapshot()); n != 0 {
		t.Fatalf("被拒的登记项不应留在表里：%d", n)
	}
	if got := rejectedValue(r, rejectLimit) + rejectedValue(r, rejectError); got != 0 {
		t.Fatalf("不合法的登记项不计入准入拒绝：%v", got)
	}
}

func TestAdmitPerClusterLimit(t *testing.T) {
	r, _ := testRegistry(t, Options{MaxPerCluster: 2})
	_, rel1, err := r.Admit(context.Background(), execEntry("c1", "a"))
	if err != nil {
		t.Fatal(err)
	}
	_, rel2, err := r.Admit(context.Background(), execEntry("c1", "b"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Admit(context.Background(), execEntry("c1", "c")); !errors.Is(err, ErrTooManyConnections) {
		t.Fatalf("第 3 条应得 ErrTooManyConnections：%v", err)
	}
	// 上限按集群计，伪集群也一样。
	_, rel3, err := r.Admit(context.Background(), execEntry("c2", "d"))
	if err != nil {
		t.Fatalf("另一个集群不受影响：%v", err)
	}
	w := execEntry(ClusterHub, "w")
	w.Kind = KindWatch
	_, rel4, err := r.Admit(context.Background(), w)
	if err != nil {
		t.Fatal(err)
	}
	if got := rejectedValue(r, rejectLimit); got != 1 {
		t.Fatalf("rejected{limit} = %v", got)
	}
	if got := gaugeValue(r, KindExec); got != 3 {
		t.Fatalf("exec 的在用数 = %v", got)
	}
	rel1()
	rel1() // 可以调多次
	_, rel5, err := r.Admit(context.Background(), execEntry("c1", "e"))
	if err != nil {
		t.Fatalf("释放一条之后应能再登记：%v", err)
	}
	for _, rel := range []func(){rel2, rel3, rel4, rel5} {
		rel()
	}
	if got := gaugeValue(r, KindExec) + gaugeValue(r, KindWatch); got != 0 {
		t.Fatalf("全部释放之后在用数 = %v", got)
	}
	if got := closedValue(r, KindExec, reasonCompleted); got != 4 {
		t.Fatalf("closed{exec,completed} = %v", got)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.entries) != 0 || len(r.perCluster) != 0 {
		t.Fatalf("内部表没清空：%d %v", len(r.entries), r.perCluster)
	}
}

// 零值的 Options 也守住 RFC 0002 §9.6 的每集群上限：0 取 DefaultMaxPerCluster，没有“不限”。
func TestAdmitDefaultLimit(t *testing.T) {
	r, _ := testRegistry(t, Options{})
	var rels []func()
	defer func() {
		for _, rel := range rels {
			rel()
		}
	}()
	for i := range DefaultMaxPerCluster {
		_, rel, err := r.Admit(context.Background(), execEntry("c1", fmt.Sprint(i)))
		if err != nil {
			t.Fatalf("上限之内第 %d 条被拒：%v", i, err)
		}
		rels = append(rels, rel)
	}
	if _, _, err := r.Admit(context.Background(), execEntry("c1", "over")); !errors.Is(err, ErrTooManyConnections) {
		t.Fatalf("第 %d 条应得 ErrTooManyConnections：%v", DefaultMaxPerCluster+1, err)
	}
	_, rel, err := r.Admit(context.Background(), execEntry("c2", "other"))
	if err != nil {
		t.Fatalf("另一个集群不受影响：%v", err)
	}
	rels = append(rels, rel)
}

// 负的上限与空的 Revalidate 是组装时的编程错误：NewRegistry panic，而不是退化成不设上限、不补撤销窗口。
func TestNewRegistryRejectsUnsafeOptions(t *testing.T) {
	pass := func(context.Context, *Entry) error { return nil }
	cases := map[string]Options{
		"上限为负":          {MaxPerCluster: -1, Revalidate: pass},
		"没有 Revalidate": {MaxPerCluster: 8},
	}
	for name, o := range cases {
		t.Run(name, func(t *testing.T) {
			o.Registerer = prometheus.NewPedanticRegistry()
			defer func() {
				if recover() == nil {
					t.Fatal("应 panic")
				}
			}()
			NewRegistry(o)
		})
	}
}

func TestMaxAge(t *testing.T) {
	r, _ := testRegistry(t, Options{})
	e := execEntry("c1", "j")
	e.MaxAge = 50 * time.Millisecond
	start := time.Now()
	ctx, release, err := r.Admit(context.Background(), e)
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, ctx.Done(), "最长寿命到期")
	if el := time.Since(start); el < 50*time.Millisecond {
		t.Fatalf("提前结束：%v", el)
	}
	if !errors.Is(context.Cause(ctx), ErrMaxConnectionAge) {
		t.Fatalf("取消原因 = %v", context.Cause(ctx))
	}
	release()
	if got := closedValue(r, KindExec, "max_age"); got != 1 {
		t.Fatalf("closed{exec,max_age} = %v", got)
	}
}

func TestCloseWhere(t *testing.T) {
	r, _ := testRegistry(t, Options{})
	type admitted struct {
		ctx     context.Context
		release func()
	}
	mk := func(id, session, credID string, cred assertion.CredentialKind) admitted {
		e := execEntry("c1", id)
		e.SessionID, e.CredentialID, e.Credential = session, credID, cred
		ctx, rel, err := r.Admit(context.Background(), e)
		if err != nil {
			t.Fatal(err)
		}
		return admitted{ctx, rel}
	}
	a := mk("a", "s1", "s1", assertion.CredentialSession)
	b := mk("b", "s1", "s1", assertion.CredentialSession)
	c := mk("c", "s2", "s2", assertion.CredentialSession)
	p := mk("p", "", "pat-1", assertion.CredentialPAT)
	defer func() {
		for _, x := range []admitted{a, b, c, p} {
			x.release()
		}
	}()

	n := r.CloseWhere(ErrSessionRevoked, func(e *Entry) bool {
		e.User = "改了也没用" // 拿到的是副本
		return e.SessionID == "s1"
	})
	if n != 2 {
		t.Fatalf("CloseWhere 关了 %d 条，期望 2", n)
	}
	for _, x := range []admitted{a, b} {
		waitDone(t, x.ctx.Done(), "会话 s1 的连接关闭")
		if !errors.Is(context.Cause(x.ctx), ErrSessionRevoked) {
			t.Fatalf("取消原因 = %v", context.Cause(x.ctx))
		}
	}
	if c.ctx.Err() != nil || p.ctx.Err() != nil {
		t.Fatal("不匹配的连接不应关闭")
	}
	for _, e := range r.Snapshot() {
		if e.User != "matr:user:alice" {
			t.Fatalf("match 改动了登记表：%q", e.User)
		}
	}
	// 原因先到先得：已关的不再计数，原因不变。
	if n := r.CloseWhere(ErrGroupsChanged, func(e *Entry) bool { return e.SessionID == "s1" }); n != 0 {
		t.Fatalf("已关闭的连接又计了 %d 条", n)
	}
	if !errors.Is(context.Cause(a.ctx), ErrSessionRevoked) {
		t.Fatalf("原因被改写：%v", context.Cause(a.ctx))
	}
	// 删除 PAT：按 CredentialID 关闭（决定 K-11）。
	if n := r.CloseWhere(ErrSessionRevoked, func(e *Entry) bool {
		return e.Credential == assertion.CredentialPAT && e.CredentialID == "pat-1"
	}); n != 1 {
		t.Fatalf("按 PAT 关了 %d 条", n)
	}
	waitDone(t, p.ctx.Done(), "PAT 的连接关闭")
	if c.ctx.Err() != nil {
		t.Fatal("别的会话不应受影响")
	}
}

func TestCloseAll(t *testing.T) {
	r, _ := testRegistry(t, Options{})
	ctx1, rel1, _ := r.Admit(context.Background(), execEntry("c1", "a"))
	ctx2, rel2, _ := r.Admit(context.Background(), execEntry("c2", "b"))
	defer rel1()
	defer rel2()
	if n := r.CloseAll(ErrShutdown); n != 2 {
		t.Fatalf("CloseAll 关了 %d 条", n)
	}
	for _, ctx := range []context.Context{ctx1, ctx2} {
		waitDone(t, ctx.Done(), "退出时关闭")
		if !errors.Is(context.Cause(ctx), ErrShutdown) {
			t.Fatalf("取消原因 = %v", context.Cause(ctx))
		}
	}
	if _, _, err := r.Admit(context.Background(), execEntry("c1", "late")); !errors.Is(err, ErrShutdown) {
		t.Fatalf("CloseAll 之后 Admit 应返回 ErrShutdown：%v", err)
	}
	if got := rejectedValue(r, rejectShutdown); got != 1 {
		t.Fatalf("rejected{shutdown} = %v", got)
	}
}

func TestSnapshotAndEntryFrom(t *testing.T) {
	clock := newFakeClock()
	r, _ := testRegistry(t, Options{Now: clock.Now})
	t0 := clock.Now()
	e := execEntry("c1", "b")
	e.Started = t0.Add(-time.Hour) // 调用方填的被覆盖
	ctxB, relB, _ := r.Admit(requestid.With(context.Background(), "req-1"), e)
	defer relB()
	clock.Add(time.Second)
	ctxA, relA, _ := r.Admit(context.Background(), execEntry("c1", "a"))
	defer relA()

	snap := r.Snapshot()
	if len(snap) != 2 || snap[0].ID != "b" || snap[1].ID != "a" {
		t.Fatalf("快照应按 Started 排序：%+v", snap)
	}
	if !snap[0].Started.Equal(t0) || !snap[1].Started.Equal(t0.Add(time.Second)) {
		t.Fatalf("Started 应取 Options.Now：%v %v", snap[0].Started, snap[1].Started)
	}
	if snap[0].RequestID != "req-1" {
		t.Fatalf("RequestID 应从上下文取：%q", snap[0].RequestID)
	}
	// 快照里的项不能用来取消。
	snap[0].Cancel(ErrSessionRevoked)
	if ctxB.Err() != nil {
		t.Fatal("快照项的 Cancel 不应生效")
	}
	snap[0].User = "x"
	if r.Snapshot()[0].User == "x" {
		t.Fatal("改快照影响了登记表")
	}

	got, ok := EntryFrom(ctxA)
	if !ok || got.ID != "a" || got.Cluster != "c1" || got.Kind != KindExec {
		t.Fatalf("EntryFrom = %+v %v", got, ok)
	}
	got.ID = "changed"
	if again, _ := EntryFrom(ctxA); again.ID != "a" {
		t.Fatal("改 EntryFrom 的结果影响了上下文里的项")
	}
	got.Cancel(ErrUserDisabled)
	waitDone(t, ctxA.Done(), "EntryFrom 的 Cancel 生效")
	if !errors.Is(context.Cause(ctxA), ErrUserDisabled) {
		t.Fatalf("取消原因 = %v", context.Cause(ctxA))
	}
	// 派生的上下文也取得到。
	derived, cancel := context.WithCancel(ctxB)
	defer cancel()
	if _, ok := EntryFrom(derived); !ok {
		t.Fatal("派生上下文取不到登记项")
	}
	if _, ok := EntryFrom(context.Background()); ok {
		t.Fatal("普通上下文不应有登记项")
	}
	var zero *Entry
	zero.Cancel(ErrShutdown) // 不 panic
}

// release 记结束原因：在任何取消之前结束为 completed，上层取消为 canceled；开始与结束各一行日志。
func TestReleaseLogsAndReasons(t *testing.T) {
	sink, log := newLogSink()
	r, _ := testRegistry(t, Options{Log: log})

	_, rel, _ := r.Admit(requestid.With(context.Background(), "req-a"), execEntry("c1", "jti-a"))
	rel()
	parent, cancel := context.WithCancel(context.Background())
	_, rel2, _ := r.Admit(parent, execEntry("c1", "jti-b"))
	cancel()
	rel2()

	starts := sink.find("longconn start")
	ends := sink.find("longconn end")
	if len(starts) != 2 || len(ends) != 2 {
		t.Fatalf("start %d 行，end %d 行", len(starts), len(ends))
	}
	s := starts[0]
	for k, v := range map[string]any{"requestID": "req-a", "jti": "jti-a", "user": "matr:user:alice",
		"cluster": "c1", "kind": "exec", "credential": "session", "maxAge": "1h0m0s", "idle": "0s"} {
		if s[k] != v {
			t.Errorf("start 行 %s = %v，期望 %v", k, s[k], v)
		}
	}
	if ends[0]["closeReason"] != reasonCompleted || ends[1]["closeReason"] != reasonCanceled {
		t.Fatalf("closeReason = %v, %v", ends[0]["closeReason"], ends[1]["closeReason"])
	}
	for _, k := range []string{"duration", "bytesIn", "bytesOut"} {
		if _, ok := ends[0][k]; !ok {
			t.Errorf("end 行缺 %s", k)
		}
	}
	if got := closedValue(r, KindExec, reasonCanceled); got != 1 {
		t.Fatalf("closed{exec,canceled} = %v", got)
	}
}

// 入口审计行（filters.WithAudit）经 Annotate 带上 longConn、cluster、jti 与 closeReason（长连接规格 W7）。
func TestAuditAnnotations(t *testing.T) {
	sink, log := newLogSink()
	r, _ := testRegistry(t, Options{})
	h := filters.WithAudit(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		ctx, release, err := r.Admit(req.Context(), execEntry("c1", "jti-1"))
		if err != nil {
			t.Error(err)
			return
		}
		defer release()
		EntryFromMust(t, ctx).Cancel(ErrIdleTimeout)
		w.WriteHeader(http.StatusOK)
	}), log)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/clusters/c/api/v1/namespaces/a/pods/p/exec", nil))
	lines := sink.find("audit")
	if len(lines) != 1 {
		t.Fatalf("审计行 %d 条", len(lines))
	}
	for k, v := range map[string]any{"longConn": "exec", "cluster": "c1", "jti": "jti-1", "closeReason": "idle"} {
		if lines[0][k] != v {
			t.Errorf("审计行 %s = %v，期望 %v", k, lines[0][k], v)
		}
	}
}

func EntryFromMust(t *testing.T, ctx context.Context) *Entry {
	t.Helper()
	e, ok := EntryFrom(ctx)
	if !ok {
		t.Fatal("上下文里没有登记项")
	}
	return e
}

// 并发登记、释放、关闭与快照（go test -race）。结束时表、计数与指标都归零。CloseWhere 落在某条 Admit
// 进表之后、返回之前时，那条 Admit 以 ErrGroupsChanged 拒绝（计入 rejected{groups_changed}）。
func TestRegistryConcurrent(t *testing.T) {
	r, _ := testRegistry(t, Options{MaxPerCluster: 8})
	const workers, rounds = 16, 200
	var wg sync.WaitGroup
	stop := make(chan struct{})
	var closer sync.WaitGroup
	closer.Add(1)
	go func() {
		defer closer.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			r.CloseWhere(ErrGroupsChanged, func(e *Entry) bool { return strings.HasSuffix(e.ID, "7") })
			_ = r.Snapshot()
		}
	}()
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cluster := assertion.ClusterID(fmt.Sprintf("c%d", w%3))
			for i := range rounds {
				ctx, rel, err := r.Admit(context.Background(), execEntry(cluster, fmt.Sprint(i)))
				if errors.Is(err, ErrTooManyConnections) || errors.Is(err, ErrGroupsChanged) {
					continue
				}
				if err != nil {
					t.Error(err)
					return
				}
				if i%5 == 0 {
					EntryFromMust(t, ctx).Cancel(ErrIdleTimeout)
				}
				rel()
			}
		}()
	}
	wg.Wait()
	close(stop)
	closer.Wait()
	if n := len(r.Snapshot()); n != 0 {
		t.Fatalf("还有 %d 条没释放", n)
	}
	r.mu.Lock()
	left := len(r.perCluster)
	r.mu.Unlock()
	if left != 0 {
		t.Fatalf("每集群计数没清零：%d", left)
	}
	if got := gaugeValue(r, KindExec); got != 0 {
		t.Fatalf("在用数 = %v", got)
	}
	total := rejectedValue(r, rejectLimit) + rejectedValue(r, "groups_changed")
	for _, reason := range []string{reasonCompleted, "idle", "groups_changed"} {
		total += closedValue(r, KindExec, reason)
	}
	if total != workers*rounds {
		t.Fatalf("结束 + 拒绝 = %v，期望 %d", total, workers*rounds)
	}
}

func TestGroupsHash(t *testing.T) {
	base := GroupsHash([]string{"matr:authenticated", "matr:global:viewer"})
	if len(base) != 16 || strings.Trim(base, "0123456789abcdef") != "" {
		t.Fatalf("应为 16 个十六进制字符：%q", base)
	}
	same := [][]string{
		{"matr:global:viewer", "matr:authenticated"},
		{"matr:authenticated", "matr:global:viewer", "matr:authenticated"},
	}
	for _, g := range same {
		if GroupsHash(g) != base {
			t.Errorf("顺序与重复不应影响哈希：%v", g)
		}
	}
	differ := [][]string{
		nil,
		{"matr:authenticated"},
		{"matr:authenticated", "matr:global:viewer", "matr:workspace:a:admin"},
		{"matr:authenticated", "matr:global:viewer "},
	}
	for _, g := range differ {
		if GroupsHash(g) == base {
			t.Errorf("不同的组集合得出同一哈希：%v", g)
		}
	}
	// 以分隔符连接会撞上的两组，长度前缀把它们分开。
	if GroupsHash([]string{"a\nb"}) == GroupsHash([]string{"a", "b"}) {
		t.Error("[a\\nb] 与 [a b] 不应同一哈希")
	}
	if GroupsHash(nil) != GroupsHash([]string{}) {
		t.Error("nil 与空切片应相同")
	}
	in := []string{"b", "a", "b"}
	GroupsHash(in)
	if in[0] != "b" || len(in) != 3 {
		t.Error("GroupsHash 不应改动入参")
	}
}

func TestLimitsAndKindOf(t *testing.T) {
	ws := http.Header{"Connection": {"Upgrade"}, "Upgrade": {"websocket"}}
	l := Limits{ExecMaxAge: 4 * time.Hour, StreamMaxAge: time.Hour, TerminalIdle: 15 * time.Minute}
	cases := []struct {
		method, target string
		h              http.Header
		kind           Kind
		ok             bool
		maxAge, idle   time.Duration
	}{
		{"GET", "/api/v1/namespaces/a/pods/p/exec?command=sh&tty=true", ws, KindExec, true, 4 * time.Hour, 15 * time.Minute},
		{"POST", "/api/v1/namespaces/a/pods/p/exec?command=sh", http.Header{"Connection": {"Upgrade"}, "Upgrade": {"SPDY/3.1"}}, KindExec, true, 4 * time.Hour, 0},
		{"GET", "/api/v1/namespaces/a/pods/p/attach?tty=1", ws, KindAttach, true, 4 * time.Hour, 15 * time.Minute},
		{"GET", "/api/v1/namespaces/a/pods/p/attach?tty=false", ws, KindAttach, true, 4 * time.Hour, 0},
		// 端口转发不按空闲断开（决定 K-84），带 tty 也一样。
		{"GET", "/api/v1/namespaces/a/pods/p/portforward?ports=80&tty=true", ws, KindPortForward, true, 4 * time.Hour, 0},
		{"GET", "/api/v1/namespaces/a/pods?watch=true", nil, KindWatch, true, time.Hour, 0},
		{"GET", "/apis/apps/v1/watch/namespaces/a/deployments", nil, KindWatch, true, time.Hour, 0},
		{"GET", "/api/v1/namespaces/a/pods/p/log?follow=true", nil, KindLog, true, time.Hour, 0},
		{"GET", "/api/v1/namespaces/a/pods/p/log", nil, "", false, 0, 0},
		{"GET", "/api/v1/namespaces/a/pods", nil, "", false, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.target, func(t *testing.T) {
			c, err := requestinfo.Classify(tc.method, tc.target, tc.h)
			if err != nil {
				t.Fatal(err)
			}
			k, ok := KindOf(c)
			if k != tc.kind || ok != tc.ok {
				t.Fatalf("KindOf = %q %v，期望 %q %v", k, ok, tc.kind, tc.ok)
			}
			maxAge, idle := l.For(c)
			if maxAge != tc.maxAge || idle != tc.idle {
				t.Fatalf("For = %v %v，期望 %v %v", maxAge, idle, tc.maxAge, tc.idle)
			}
		})
	}
	d := DefaultLimits()
	if d.ExecMaxAge != 4*time.Hour || d.StreamMaxAge != time.Hour || d.TerminalIdle != 15*time.Minute || DefaultMaxPerCluster != 128 {
		t.Fatalf("默认值与 RFC 0001 §6.9、RFC 0002 §9.6 不符：%+v", d)
	}
}

func TestForIdentity(t *testing.T) {
	var got Entry
	auth := identity.AuthenticatorFunc(func(*http.Request) (*identity.Result, bool, error) {
		return &identity.Result{
			User:         &user.DefaultInfo{Name: "matr:user:bob", UID: "uid-b", Groups: []string{"matr:authenticated", "g2"}},
			Credential:   assertion.CredentialPAT,
			CredentialID: "pat-9",
		}, true, nil
	})
	h := identity.WithAuthentication(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		id, _ := identity.From(r.Context())
		got = ForIdentity(id, id.Groups())
	}), auth, assertion.ChannelConsole)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	want := Entry{User: "matr:user:bob", UserUID: "uid-b", Credential: assertion.CredentialPAT, CredentialID: "pat-9",
		GroupsHash: GroupsHash([]string{"g2", "matr:authenticated"})}
	if got != want {
		t.Fatalf("ForIdentity = %+v，期望 %+v", got, want)
	}
}
