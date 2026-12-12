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
	"math/rand/v2"
	"runtime"
	"slices"
	"sync"
	"testing"

	"matrspace.com/matrspace/internal/assertion"
	"matrspace.com/matrspace/internal/gateway/identity"
	"matrspace.com/matrspace/internal/requestid"
)

// revocationState 是撤销状态的假事实来源：会话撤销表、禁用的用户、删除的 PAT、按用户的当前组哈希。
// 触发方法照 CloseWhere 的调用约定先改状态、再调登记表的关闭方法；revalidate 读同一份状态——与组装代码
// 里 Options.Revalidate 和各触发器的关系相同。
type revocationState struct {
	mu       sync.Mutex
	sessions map[string]bool   // 已撤销的会话
	users    map[string]bool   // 已禁用的用户
	pats     map[string]bool   // 已删除的 PAT
	groups   map[string]string // 用户 → 当前组哈希；没有的表示组没变过
}

func newRevocationState() *revocationState {
	return &revocationState{sessions: map[string]bool{}, users: map[string]bool{}, pats: map[string]bool{}, groups: map[string]string{}}
}

func (s *revocationState) revalidate(_ context.Context, e *Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case e.SessionID != "" && s.sessions[e.SessionID]:
		return ErrSessionRevoked
	case e.Credential == assertion.CredentialPAT && s.pats[e.CredentialID]:
		return fmt.Errorf("personal access token %s deleted: %w", e.CredentialID, ErrSessionRevoked)
	case s.users[e.User]:
		return ErrUserDisabled
	}
	if h, ok := s.groups[e.User]; ok && h != e.GroupsHash {
		return ErrGroupsChanged
	}
	return nil
}

func (s *revocationState) logout(r *Registry, sid string) int {
	s.mu.Lock()
	s.sessions[sid] = true
	s.mu.Unlock()
	return r.CloseSession(sid)
}

func (s *revocationState) deletePAT(r *Registry, id string) int {
	s.mu.Lock()
	s.pats[id] = true
	s.mu.Unlock()
	return r.CloseCredential(assertion.CredentialPAT, id)
}

func (s *revocationState) disable(r *Registry, user string) int {
	s.mu.Lock()
	s.users[user] = true
	s.mu.Unlock()
	return r.CloseUser(user)
}

func (s *revocationState) setGroups(r *Registry, user string, groups []string) int {
	h := GroupsHash(groups)
	s.mu.Lock()
	s.groups[user] = h
	s.mu.Unlock()
	return r.CloseGroupsChanged(user, h)
}

func patEntry(cluster assertion.ClusterID, id, pat string) Entry {
	e := execEntry(cluster, id)
	e.SessionID, e.Credential, e.CredentialID = "", assertion.CredentialPAT, pat
	return e
}

// assertEmpty 断言表、每集群计数与在用数都归零：被拒的登记项没有留下来占名额。
func assertEmpty(t *testing.T, r *Registry) {
	t.Helper()
	r.mu.Lock()
	n, pc := len(r.entries), len(r.perCluster)
	r.mu.Unlock()
	if n != 0 || pc != 0 {
		t.Fatalf("表里还有 %d 条、每集群计数 %d 项", n, pc)
	}
	if got := gaugeValue(r, KindExec); got != 0 {
		t.Fatalf("在用数 = %v", got)
	}
}

// 撤销先于 Admit 落地（请求已过认证，还没登记）：触发方的 CloseWhere 扫表时什么也关不到，随后的 Admit
// 必须在 Revalidate 里看到撤销并拒绝，否则这条连接会活到最长寿命（评审发现的 TOCTOU）。
func TestRevocationBeforeAdmit(t *testing.T) {
	cases := []struct {
		name    string
		revoke  func(s *revocationState, r *Registry) int
		victim  Entry // 撤销之后才 Admit，应被拒
		other   Entry // 不受这次撤销影响，应照常登记
		want    error
		wantTag string
	}{
		{
			name:   "登出",
			revoke: func(s *revocationState, r *Registry) int { return s.logout(r, "s1") },
			victim: execEntry("c1", "v"), other: func() Entry {
				e := execEntry("c1", "o")
				e.SessionID, e.CredentialID = "s2", "s2"
				return e
			}(),
			want: ErrSessionRevoked, wantTag: "session_revoked",
		},
		{
			name:   "删除 PAT",
			revoke: func(s *revocationState, r *Registry) int { return s.deletePAT(r, "pat-1") },
			victim: patEntry("c1", "v", "pat-1"), other: patEntry("c1", "o", "pat-2"),
			want: ErrSessionRevoked, wantTag: "session_revoked",
		},
		{
			name:   "禁用用户",
			revoke: func(s *revocationState, r *Registry) int { return s.disable(r, "matr:user:alice") },
			victim: execEntry("c1", "v"), other: func() Entry {
				e := execEntry("c1", "o")
				e.User, e.UserUID = "matr:user:bob", "u2"
				return e
			}(),
			want: ErrUserDisabled, wantTag: "user_disabled",
		},
		{
			name: "组变化",
			revoke: func(s *revocationState, r *Registry) int {
				return s.setGroups(r, "matr:user:alice", []string{"matr:authenticated", "matr:global:viewer"})
			},
			// victim 带着认证时（变化之前）的组哈希；other 是按新组认证的请求。
			victim: execEntry("c1", "v"), other: func() Entry {
				e := execEntry("c1", "o")
				e.GroupsHash = GroupsHash([]string{"matr:global:viewer", "matr:authenticated"})
				return e
			}(),
			want: ErrGroupsChanged, wantTag: "groups_changed",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := newRevocationState()
			sink, log := newLogSink()
			r, _ := testRegistry(t, Options{Revalidate: state.revalidate, Log: log})
			if n := tc.revoke(state, r); n != 0 {
				t.Fatalf("撤销时表是空的，却关了 %d 条", n)
			}
			ctx, release, err := r.Admit(requestid.With(context.Background(), "req-v"), tc.victim)
			if !errors.Is(err, tc.want) || ctx != nil || release != nil {
				t.Fatalf("撤销之后的 Admit 应以 %v 拒绝：err=%v ctx=%v", tc.want, err, ctx)
			}
			if got := rejectedValue(r, tc.wantTag); got != 1 {
				t.Fatalf("rejected{%s} = %v", tc.wantTag, got)
			}
			if starts := sink.find("longconn start"); len(starts) != 0 {
				t.Fatalf("被拒的连接不应写开始日志：%v", starts)
			}
			assertEmpty(t, r)

			octx, orel, err := r.Admit(context.Background(), tc.other)
			if err != nil {
				t.Fatalf("不受影响的连接应照常登记：%v", err)
			}
			defer orel()
			if octx.Err() != nil {
				t.Fatal("不受影响的连接不应结束")
			}
		})
	}
}

// 撤销落在 Admit 进表之后、Revalidate 读状态之后（Revalidate 看到的还是旧状态）：触发方的 CloseWhere
// 扫表时这条连接已经在表里，被取消；Admit 发现登记上下文已结束，同样以撤销的原因拒绝。CloseAll 与
// parent 结束同理。
func TestRevocationDuringAdmit(t *testing.T) {
	cases := []struct {
		name    string
		fire    func(r *Registry, cancelParent context.CancelFunc) int
		want    error
		wantTag string
	}{
		{"登出", func(r *Registry, _ context.CancelFunc) int { return r.CloseSession("s1") }, ErrSessionRevoked, "session_revoked"},
		{"禁用用户", func(r *Registry, _ context.CancelFunc) int { return r.CloseUser("matr:user:alice") }, ErrUserDisabled, "user_disabled"},
		{"组变化", func(r *Registry, _ context.CancelFunc) int {
			return r.CloseGroupsChanged("matr:user:alice", GroupsHash([]string{"matr:authenticated", "x"}))
		}, ErrGroupsChanged, "groups_changed"},
		{"退出", func(r *Registry, _ context.CancelFunc) int { return r.CloseAll(ErrShutdown) }, ErrShutdown, rejectShutdown},
		// 客户端在登记期间离开：不是撤销，没有 CloseWhere 参与，按 parent 的原因拒绝。
		{"parent 结束", func(_ *Registry, cancel context.CancelFunc) int { cancel(); return -1 }, context.Canceled, reasonCanceled},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			entered, proceed := make(chan struct{}), make(chan struct{})
			var r *Registry
			r, _ = testRegistry(t, Options{Revalidate: func(context.Context, *Entry) error {
				// 进表之后才调 Revalidate：此刻 Snapshot 与 CloseWhere 都看得到它。
				if snap := r.Snapshot(); len(snap) != 1 || snap[0].ID != "v" {
					t.Errorf("Revalidate 时登记项应已在表里：%+v", snap)
				}
				close(entered)
				<-proceed
				return nil // 读到的还是撤销之前的状态
			}})
			parent, cancel := context.WithCancel(context.Background())
			defer cancel()
			type result struct {
				ctx     context.Context
				release func()
				err     error
			}
			done := make(chan result, 1)
			go func() {
				ctx, rel, err := r.Admit(parent, execEntry("c1", "v"))
				done <- result{ctx, rel, err}
			}()
			waitDone(t, entered, "Revalidate 被调用")
			if n := tc.fire(r, cancel); n != 1 && n != -1 {
				t.Fatalf("登记中的连接应被关到：%d", n)
			}
			close(proceed)
			res := <-done
			if !errors.Is(res.err, tc.want) || res.ctx != nil || res.release != nil {
				t.Fatalf("Admit 应以 %v 拒绝：%v", tc.want, res.err)
			}
			if got := rejectedValue(r, tc.wantTag); got != 1 {
				t.Fatalf("rejected{%s} = %v", tc.wantTag, got)
			}
			assertEmpty(t, r)
		})
	}
}

// Revalidate 的结果：撤销原因（含包了一层的）原样返回、按原因计数；读不到状态等其他错误同样拒绝（失败
// 即关闭），计为 error。Revalidate 拿到的是 parent 与登记项的副本（Started 已填）。
func TestRevalidateResult(t *testing.T) {
	unavailable := fmt.Errorf("%w: revocation cache stale", identity.ErrUnavailable)
	cases := []struct {
		name    string
		ret     error
		wantTag string
	}{
		{"会话撤销", ErrSessionRevoked, "session_revoked"},
		{"包了一层的用户禁用", fmt.Errorf("user alice: %w", ErrUserDisabled), "user_disabled"},
		{"状态不可用", unavailable, rejectError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var seen *Entry
			var seenReq string
			r, _ := testRegistry(t, Options{Revalidate: func(ctx context.Context, e *Entry) error {
				seen, seenReq = e, requestid.From(ctx)
				e.User = "改了也没用"
				return tc.ret
			}})
			_, _, err := r.Admit(requestid.With(context.Background(), "req-1"), execEntry("c1", "v"))
			if !errors.Is(err, tc.ret) {
				t.Fatalf("Admit 应原样返回 Revalidate 的错误：%v", err)
			}
			if seen == nil || seen.ID != "v" || seen.Started.IsZero() || seen.RequestID != "req-1" || seenReq != "req-1" {
				t.Fatalf("Revalidate 的入参：%+v，请求 ID %q", seen, seenReq)
			}
			if got := rejectedValue(r, tc.wantTag); got != 1 {
				t.Fatalf("rejected{%s} = %v", tc.wantTag, got)
			}
			assertEmpty(t, r)
		})
	}

	// 通过时照常登记，上下文是活的，Revalidate 改副本不影响登记表。
	r, _ := testRegistry(t, Options{Revalidate: func(_ context.Context, e *Entry) error {
		e.User = "改了也没用"
		return nil
	}})
	ctx, release, err := r.Admit(context.Background(), execEntry("c1", "v"))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if ctx.Err() != nil || r.Snapshot()[0].User != "matr:user:alice" {
		t.Fatalf("通过时：ctx.Err=%v 快照=%+v", ctx.Err(), r.Snapshot())
	}
}

// Revalidate panic：panic 照常往上走（net/http 按请求恢复），但登记项先被注销，不留下永远占名额的项。
func TestRevalidatePanic(t *testing.T) {
	r, _ := testRegistry(t, Options{MaxPerCluster: 1, Revalidate: func(context.Context, *Entry) error {
		panic("boom")
	}})
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("Revalidate 的 panic 应传出 Admit")
			}
		}()
		_, _, _ = r.Admit(context.Background(), execEntry("c1", "v"))
	}()
	assertEmpty(t, r)
}

// 撤销与 Admit 真并发（go test -race）：一批请求各自 Admit 同一会话的连接，触发方在随机时刻登出。不论
// 每条 Admit 落在撤销之前还是之后，结果只能是两种之一：Admit 被拒，或拿到的上下文以 ErrSessionRevoked
// 结束。没有 Revalidate 时，落在撤销之后的 Admit 会拿到一个活的上下文（本用例会失败）。
func TestRevocationRace(t *testing.T) {
	const rounds, workers = 50, 24
	for round := range rounds {
		state := newRevocationState()
		r, _ := testRegistry(t, Options{Revalidate: func(ctx context.Context, e *Entry) error {
			runtime.Gosched() // 拉宽进表与核对之间的窗口
			return state.revalidate(ctx, e)
		}})
		type admitted struct {
			ctx     context.Context
			release func()
		}
		var (
			mu       sync.Mutex
			live     []admitted
			rejected int
			wg       sync.WaitGroup
		)
		start := make(chan struct{})
		for i := range workers {
			wg.Go(func() {
				<-start
				for range rand.IntN(3) {
					runtime.Gosched()
				}
				ctx, rel, err := r.Admit(context.Background(), execEntry("c1", fmt.Sprintf("%d-%d", round, i)))
				mu.Lock()
				defer mu.Unlock()
				switch {
				case errors.Is(err, ErrSessionRevoked):
					rejected++
				case err != nil:
					t.Errorf("意外的错误：%v", err)
				default:
					live = append(live, admitted{ctx, rel})
				}
			})
		}
		wg.Go(func() {
			<-start
			for range rand.IntN(workers) {
				runtime.Gosched()
			}
			state.logout(r, "s1")
		})
		close(start)
		wg.Wait()
		if len(live)+rejected != workers {
			t.Fatalf("第 %d 轮：登记 %d + 拒绝 %d ≠ %d", round, len(live), rejected, workers)
		}
		for _, a := range live {
			if a.ctx.Err() == nil || !errors.Is(context.Cause(a.ctx), ErrSessionRevoked) {
				t.Fatalf("第 %d 轮：撤销之后仍有活着的连接（原因 %v）", round, context.Cause(a.ctx))
			}
			a.release()
		}
		assertEmpty(t, r)
	}
}

// 按撤销键关闭的便捷方法：各自只关匹配的那一类，原因固定；空键什么也不关并记错误日志——特别是空的会话
// ID 不会关掉全部个人访问令牌的连接（它们的 SessionID 为空）。
func TestCloseHelpers(t *testing.T) {
	alice := GroupsHash([]string{"matr:authenticated"})
	bob := func() Entry {
		e := execEntry("c1", "bob")
		e.User, e.UserUID, e.SessionID, e.CredentialID = "matr:user:bob", "u2", "s3", "s3"
		e.GroupsHash = GroupsHash([]string{"matr:authenticated", "g"})
		return e
	}()
	s2 := execEntry("c1", "s2")
	s2.SessionID, s2.CredentialID = "s2", "s2"
	entries := []Entry{execEntry("c1", "s1"), s2, patEntry("c2", "pat", "pat-1"), bob}

	cases := []struct {
		name   string
		close  func(r *Registry) int
		closed []string
		cause  error
		empty  bool // 空键：应记一条错误日志
	}{
		{"会话", func(r *Registry) int { return r.CloseSession("s1") }, []string{"s1"}, ErrSessionRevoked, false},
		{"PAT", func(r *Registry) int { return r.CloseCredential(assertion.CredentialPAT, "pat-1") }, []string{"pat"}, ErrSessionRevoked, false},
		{"按凭据关会话", func(r *Registry) int { return r.CloseCredential(assertion.CredentialSession, "s2") }, []string{"s2"}, ErrSessionRevoked, false},
		{"类别不符不关", func(r *Registry) int { return r.CloseCredential(assertion.CredentialPAT, "s2") }, nil, nil, false},
		{"用户", func(r *Registry) int { return r.CloseUser("matr:user:alice") }, []string{"s1", "s2", "pat"}, ErrUserDisabled, false},
		{"组没变", func(r *Registry) int { return r.CloseGroupsChanged("matr:user:alice", alice) }, nil, nil, false},
		{"组变了", func(r *Registry) int { return r.CloseGroupsChanged("matr:user:bob", alice) }, []string{"bob"}, ErrGroupsChanged, false},
		{"空会话 ID", func(r *Registry) int { return r.CloseSession("") }, nil, nil, true},
		{"空凭据标识", func(r *Registry) int { return r.CloseCredential(assertion.CredentialPAT, "") }, nil, nil, true},
		{"空凭据类别", func(r *Registry) int { return r.CloseCredential("", "pat-1") }, nil, nil, true},
		{"空用户", func(r *Registry) int { return r.CloseUser("") }, nil, nil, true},
		{"组：空用户", func(r *Registry) int { return r.CloseGroupsChanged("", alice) }, nil, nil, true},
		{"组：空哈希", func(r *Registry) int { return r.CloseGroupsChanged("matr:user:alice", "") }, nil, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sink, log := newLogSink()
			r, _ := testRegistry(t, Options{Log: log})
			ctxs := map[string]context.Context{}
			for _, e := range entries {
				ctx, rel, err := r.Admit(context.Background(), e)
				if err != nil {
					t.Fatal(err)
				}
				defer rel()
				ctxs[e.ID] = ctx
			}
			if n := tc.close(r); n != len(tc.closed) {
				t.Fatalf("关了 %d 条，期望 %d（%v）", n, len(tc.closed), tc.closed)
			}
			for id, ctx := range ctxs {
				if slices.Contains(tc.closed, id) {
					waitDone(t, ctx.Done(), id+" 关闭")
					if !errors.Is(context.Cause(ctx), tc.cause) {
						t.Fatalf("%s 的取消原因 = %v，期望 %v", id, context.Cause(ctx), tc.cause)
					}
				} else if ctx.Err() != nil {
					t.Fatalf("%s 不应关闭：%v", id, context.Cause(ctx))
				}
			}
			if got := len(sink.find("longconn revocation ignored")); (got == 1) != tc.empty || got > 1 {
				t.Fatalf("空键的错误日志 %d 条（空键：%v）", got, tc.empty)
			}
		})
	}
}
