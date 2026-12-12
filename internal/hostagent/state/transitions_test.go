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

package state_test

import (
	"errors"
	"slices"
	"testing"

	"k8s.io/apimachinery/pkg/types"

	"matrspace.com/matrspace/internal/hostagent/state"
)

const (
	uid1 types.UID = "1d4f0c1e-1111-4222-8333-944455556666"
	uid2 types.UID = "9e8d7c6b-5555-4444-8333-222211110000"
)

// enrolled 返回刚入网、还没读到任务对象的状态。
func enrolled() *state.State {
	s := &state.State{Version: state.CurrentVersion}
	if err := s.SetIdentity("3f0c2b9e-7a51-4c1e-9d0a-1b2c3d4e5f60", "rack1-host07"); err != nil {
		panic(err)
	}
	return s
}

func mustValid(t *testing.T, s *state.State) {
	t.Helper()
	if err := s.Validate(); err != nil {
		t.Fatalf("迁移之后违反不变量：%v", err)
	}
}

func TestSetIdentity(t *testing.T) {
	s := enrolled()
	if err := s.SetIdentity(s.HostID, s.HostName); err != nil {
		t.Fatalf("同样的身份应当幂等：%v", err)
	}
	if err := s.SetIdentity("other", s.HostName); !errors.Is(err, state.ErrIdentityChanged) {
		t.Fatalf("换主机 ID 应被拒绝：%v", err)
	}
	if err := s.SetIdentity(s.HostID, "other"); !errors.Is(err, state.ErrIdentityChanged) {
		t.Fatalf("换 Host 名应被拒绝：%v", err)
	}
}

// TestEpochAndRelease 覆盖 RFC 0004 §5.5“恢复纪元”与“放行后的基线”。
func TestEpochAndRelease(t *testing.T) {
	s := enrolled()
	if err := s.CheckBaseline(uid1, epoch1, 1); !errors.Is(err, state.ErrNotReleased) {
		t.Fatalf("没有基线时应报 NotReleased：%v", err)
	}
	// 入网获批后第一次读到任务对象：以（UID, 当前纪元, 0）为基线。
	if err := s.Release(epoch1, uid1); err != nil {
		t.Fatal(err)
	}
	mustValid(t, s)
	if s.TaskUID != uid1 || *s.Epoch != epoch1 || !s.Released || s.Completed != 0 {
		t.Fatalf("基线不对：%+v", s)
	}
	if err := s.Release(epoch1, uid1); err != nil {
		t.Fatalf("同一基线重复放行应当幂等：%v", err)
	}
	if err := s.Complete(uid1, epoch1, 5); err != nil {
		t.Fatal(err)
	}

	// 任务对象被删后重建：UID 不同，同一纪元下不接受。
	if err := s.Release(epoch1, uid2); !errors.Is(err, state.ErrTaskUIDChanged) {
		t.Fatalf("同一纪元下换 UID 应被拒绝：%v", err)
	}
	if err := s.CheckBaseline(uid2, epoch1, 6); !errors.Is(err, state.ErrTaskUIDChanged) {
		t.Fatalf("应报 TaskUIDChanged：%v", err)
	}
	if err := s.CheckBaseline(uid1, epoch2, 6); !errors.Is(err, state.ErrEpochChanged) {
		t.Fatalf("应报 EpochChanged：%v", err)
	}
	if err := s.CheckBaseline(uid1, epoch1, 5); !errors.Is(err, state.ErrSequenceRegressed) {
		t.Fatalf("应报 SequenceRegressed：%v", err)
	}
	if err := s.CheckBaseline(uid1, epoch1, 6); err != nil {
		t.Fatal(err)
	}

	// 见到更新的纪元：放行之前一律不执行（基线作废）。
	changed, err := s.ObserveEpoch(epoch2)
	if err != nil || !changed {
		t.Fatalf("ObserveEpoch = %v, %v", changed, err)
	}
	mustValid(t, s)
	if err := s.CheckBaseline(uid1, epoch2, 6); !errors.Is(err, state.ErrEpochChanged) && !errors.Is(err, state.ErrNotReleased) {
		t.Fatalf("新纪元放行之前不应执行：%v", err)
	}
	if err := s.CheckBaseline(uid1, epoch2, 6); !errors.Is(err, state.ErrNotReleased) {
		t.Fatalf("应报 NotReleased：%v", err)
	}
	if changed, err := s.ObserveEpoch(epoch2); err != nil || changed {
		t.Fatalf("同一纪元再见到时不变：%v, %v", changed, err)
	}
	// 回滚：更旧的纪元，或同序号不同 id。
	if _, err := s.ObserveEpoch(epoch1); !errors.Is(err, state.ErrEpochRegressed) {
		t.Fatalf("旧纪元应被拒绝：%v", err)
	}
	if _, err := s.ObserveEpoch(state.EpochRef{Sequence: epoch2.Sequence, ID: "000000000000"}); !errors.Is(err, state.ErrEpochRegressed) {
		t.Fatalf("同序号不同 id 应被拒绝：%v", err)
	}
	if err := s.Release(epoch1, uid1); !errors.Is(err, state.ErrEpochRegressed) {
		t.Fatalf("在旧纪元下放行应被拒绝：%v", err)
	}

	// 放行：重置为（新 UID, 新纪元, 0），恢复后序号回到快照时的值也能执行。
	if err := s.Release(epoch2, uid2); err != nil {
		t.Fatal(err)
	}
	mustValid(t, s)
	if s.TaskUID != uid2 || *s.Epoch != epoch2 || s.Completed != 0 || !s.Released {
		t.Fatalf("放行后的基线不对：%+v", s)
	}
	if err := s.CheckBaseline(uid2, epoch2, 3); err != nil {
		t.Fatalf("放行后序号从 0 起算：%v", err)
	}
}

func TestObserveEpochFirstTime(t *testing.T) {
	// 入网时 hub 已在恢复之后、本主机未放行（L-27：存在 Recovery 对象时 released 为 false）。
	s := enrolled()
	if changed, err := s.ObserveEpoch(epoch2); err != nil || !changed {
		t.Fatalf("ObserveEpoch = %v, %v", changed, err)
	}
	mustValid(t, s)
	if err := s.CheckBaseline(uid1, epoch2, 1); !errors.Is(err, state.ErrNotReleased) {
		t.Fatalf("没放行时不执行：%v", err)
	}
	if err := s.Release(epoch2, uid1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ObserveEpoch(state.EpochRef{Sequence: 0, ID: "0123456789ab"}); !errors.Is(err, state.ErrInvalid) {
		t.Fatalf("无效的纪元应被拒绝：%v", err)
	}
}

func TestBeginComplete(t *testing.T) {
	s := enrolled()
	if err := s.Release(epoch1, uid1); err != nil {
		t.Fatal(err)
	}
	op := state.InProgress{TaskUID: uid1, Epoch: epoch1, Sequence: 1, Type: "StageArtifacts"}
	if err := s.Begin(op, t0); err != nil {
		t.Fatal(err)
	}
	mustValid(t, s)
	if !s.InProgress.StartTime.Equal(t0) {
		t.Fatalf("开始时间 %v，应为 %v", s.InProgress.StartTime, t0)
	}
	// 同一时刻至多一个操作。
	if err := s.Begin(state.InProgress{TaskUID: uid1, Epoch: epoch1, Sequence: 2, Type: "Preflight"}, t0); !errors.Is(err, state.ErrBusy) {
		t.Fatalf("应报 Busy：%v", err)
	}
	// 进行中时不接受新纪元的记录，也不重置基线。
	if _, err := s.ObserveEpoch(epoch2); !errors.Is(err, state.ErrBusy) {
		t.Fatalf("进行中时 ObserveEpoch 应报 Busy：%v", err)
	}
	if err := s.Release(epoch2, uid2); !errors.Is(err, state.ErrBusy) {
		t.Fatalf("进行中时 Release 应报 Busy：%v", err)
	}
	if err := s.Complete(uid1, epoch1, 2); !errors.Is(err, state.ErrNoOperation) {
		t.Fatalf("完成的序号与进行中的不符应被拒绝：%v", err)
	}
	// 序号相同而任务对象 UID 或纪元不同，也不是进行中的那一个。
	if err := s.Complete(uid2, epoch1, 1); !errors.Is(err, state.ErrNoOperation) {
		t.Fatalf("UID 与进行中的不符应被拒绝：%v", err)
	}
	if err := s.Complete(uid1, epoch2, 1); !errors.Is(err, state.ErrNoOperation) {
		t.Fatalf("纪元与进行中的不符应被拒绝：%v", err)
	}
	if s.InProgress == nil || s.Completed != 0 {
		t.Fatalf("被拒绝的 Complete 改了状态：%+v", s)
	}
	if err := s.Complete(uid1, epoch1, 1); err != nil {
		t.Fatal(err)
	}
	if s.InProgress != nil || s.Completed != 1 {
		t.Fatalf("完成之后：%+v", s)
	}
	// 同一序号重放：只执行一次。
	if err := s.Begin(op, t0); !errors.Is(err, state.ErrSequenceRegressed) {
		t.Fatalf("重放同一序号应被拒绝：%v", err)
	}
	// 被拒绝的操作不开始也能消耗序号。
	if err := s.Complete(uid1, epoch1, 3); err != nil {
		t.Fatal(err)
	}
	if err := s.Complete(uid1, epoch1, 3); !errors.Is(err, state.ErrSequenceRegressed) {
		t.Fatalf("重复消耗同一序号应被拒绝：%v", err)
	}
	// 无效的记录不写入。
	if err := s.Begin(state.InProgress{TaskUID: uid1, Epoch: epoch1, Sequence: 4, Type: "not a type"}, t0); !errors.Is(err, state.ErrInvalid) {
		t.Fatalf("无效的类型应被拒绝：%v", err)
	}
	if s.InProgress != nil {
		t.Fatal("失败的 Begin 不应留下进行中的记录")
	}
	// 退役之后什么都不执行。
	s.MarkRetired()
	if err := s.CheckBaseline(uid1, epoch1, 10); !errors.Is(err, state.ErrRetired) {
		t.Fatalf("退役后应拒绝：%v", err)
	}
	if err := s.Release(epoch2, uid2); !errors.Is(err, state.ErrRetired) {
		t.Fatalf("退役后不再放行：%v", err)
	}
}

// TestCompleteOutsideBaseline：没有进行中的操作时，Complete 只消耗当前基线下的序号。因任务对象
// UID、纪元不符或未放行而被拒绝的操作不属于基线：消耗它的序号会把 Completed 推高，之后真正基线下
// 的操作都被当作 SequenceRegressed 拒绝（RFC 0004 §5.5 只在同一 UID 与纪元下消耗或上报序号）。
func TestCompleteOutsideBaseline(t *testing.T) {
	s := enrolled()
	if err := s.Complete(uid1, epoch1, 1); !errors.Is(err, state.ErrNotReleased) {
		t.Fatalf("没有基线时不能消耗序号：%v", err)
	}
	if err := s.Release(epoch1, uid1); err != nil {
		t.Fatal(err)
	}
	if err := s.Complete(uid1, epoch1, 5); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		uid  types.UID
		e    state.EpochRef
		want error
	}{
		{"重建的任务对象（另一个 UID）", uid2, epoch1, state.ErrTaskUIDChanged},
		{"另一个纪元", uid1, epoch2, state.ErrEpochChanged},
	} {
		if err := s.Complete(tc.uid, tc.e, 1000); !errors.Is(err, tc.want) {
			t.Fatalf("%s：应报 %v，得到 %v", tc.name, tc.want, err)
		}
		if s.Completed != 5 {
			t.Fatalf("%s：被拒绝的 Complete 把已完成序号改成了 %d", tc.name, s.Completed)
		}
	}
	mustValid(t, s)
	// 真正基线下的下一个操作照常执行。
	if err := s.CheckBaseline(uid1, epoch1, 6); err != nil {
		t.Fatalf("基线下的序号 6 应能执行：%v", err)
	}

	// 见到新纪元而未放行：新纪元的操作也不能消耗序号，旧纪元的同样不能。
	if _, err := s.ObserveEpoch(epoch2); err != nil {
		t.Fatal(err)
	}
	if err := s.Complete(uid1, epoch2, 1000); !errors.Is(err, state.ErrNotReleased) {
		t.Fatalf("未放行时应报 NotReleased：%v", err)
	}
	if err := s.Complete(uid1, epoch1, 1000); !errors.Is(err, state.ErrEpochChanged) {
		t.Fatalf("旧纪元的操作应报 EpochChanged：%v", err)
	}
	if s.Completed != 5 {
		t.Fatalf("被拒绝的 Complete 把已完成序号改成了 %d", s.Completed)
	}
	// 放行之后从 0 起算，新基线下的序号 1 照常消耗。
	if err := s.Release(epoch2, uid2); err != nil {
		t.Fatal(err)
	}
	if err := s.Complete(uid2, epoch2, 1); err != nil {
		t.Fatal(err)
	}
	mustValid(t, s)
	s.MarkRetired()
	if err := s.Complete(uid2, epoch2, 2); !errors.Is(err, state.ErrRetired) {
		t.Fatalf("退役之后不再消耗序号：%v", err)
	}
}

// TestBindingStateMachine 覆盖 RFC 0004 §5.5“绑定的状态机”与实现规格 lifecycle §9.7.4、§9.7.6。
func TestBindingStateMachine(t *testing.T) {
	s := enrolled()
	if err := s.CheckPreconditions(bindA, true); !errors.Is(err, state.ErrStale) {
		t.Fatalf("没有绑定时前置条件不符：%v", err)
	}
	// Bootstrap 开始：先记待定绑定。
	if err := s.BeginBinding(bindA); err != nil {
		t.Fatal(err)
	}
	mustValid(t, s)
	if err := s.BeginBinding(bindA); err != nil {
		t.Fatalf("同一台 Machine 重试应当幂等：%v", err)
	}
	if err := s.BeginBinding(bindB); !errors.Is(err, state.ErrBindingConflict) {
		t.Fatalf("另一台 Machine 的引导应被拒绝：%v", err)
	}
	// 引导失败：只有 Reset 接受待定绑定作前置条件。
	if err := s.CheckPreconditions(bindA, false); !errors.Is(err, state.ErrStale) {
		t.Fatalf("非 Reset 的操作不接受待定绑定：%v", err)
	}
	if err := s.CheckPreconditions(bindA, true); err != nil {
		t.Fatalf("Reset 应接受待定绑定：%v", err)
	}
	if err := s.SetKubeVIP(&state.KubeVIPConfig{Address: "192.0.2.100", Port: 6443, Interface: "ens3", Image: "ghcr.io/kube-vip/kube-vip:v1.3.2"}); err != nil {
		t.Fatal(err)
	}
	// Bootstrap 成功：建立绑定。
	if err := s.ConfirmBinding(); err != nil {
		t.Fatal(err)
	}
	mustValid(t, s)
	if s.Binding == nil || *s.Binding != bindA || s.PendingBinding != nil {
		t.Fatalf("绑定不对：%+v", s)
	}
	if err := s.BeginBinding(bindB); !errors.Is(err, state.ErrBound) {
		t.Fatalf("已有绑定时不能再引导：%v", err)
	}
	if err := s.ConfirmBinding(); !errors.Is(err, state.ErrBound) {
		t.Fatalf("已有绑定时不能再确认：%v", err)
	}
	if err := s.CheckPreconditions(bindA, false); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckPreconditions(bindB, true); !errors.Is(err, state.ErrStale) {
		t.Fatalf("别的 Machine 应报 Stale：%v", err)
	}
	// Reset 成功：解除绑定与 kube-vip 记录。
	s.ClearBinding()
	mustValid(t, s)
	if s.Binding != nil || s.PendingBinding != nil || s.KubeVIP != nil {
		t.Fatalf("解除之后：%+v", s)
	}
	if err := s.ConfirmBinding(); !errors.Is(err, state.ErrNoOperation) {
		t.Fatalf("没有待定绑定时不能确认：%v", err)
	}
	if err := s.SetKubeVIP(&state.KubeVIPConfig{Address: "192.0.2.100", Port: 6443, Interface: "ens3", Image: "x:1"}); !errors.Is(err, state.ErrInvalid) {
		t.Fatalf("没有绑定时不能记 kube-vip：%v", err)
	}
	if err := s.BeginBinding(state.Binding{ClusterID: "Bad"}); !errors.Is(err, state.ErrInvalid) {
		t.Fatalf("无效的绑定应被拒绝：%v", err)
	}
}

// rel 返回按清单 d 落盘的一份记录。
func rel(d, v string) state.StagedRelease {
	return state.StagedRelease{ManifestDigest: d, Version: v, StagedAt: t0,
		Artifacts: []state.StagedArtifact{{Name: "host-binaries-amd64", Kind: state.ArtifactHostBinaries, Digest: d}}}
}

// stagedDigests 按记录顺序返回已落盘版本的清单 digest。
func stagedDigests(s *state.State) []string {
	var out []string
	for _, r := range s.Staged.Releases {
		out = append(out, r.ManifestDigest)
	}
	return out
}

func TestRecordStaged(t *testing.T) {
	s := enrolled()
	if err := s.ActivateStaged(digestA); !errors.Is(err, state.ErrNotStaged) {
		t.Fatalf("没有落盘的版本不能启用：%v", err)
	}
	if ev, err := s.RecordStaged(rel(digestA, "v0.3.0-beta.1")); err != nil || len(ev) != 0 {
		t.Fatalf("RecordStaged = %v, %v", ev, err)
	}
	if ev, err := s.RecordStaged(rel(digestB, "v0.3.0-beta.2")); err != nil || len(ev) != 0 {
		t.Fatalf("RecordStaged = %v, %v", ev, err)
	}
	// 同一清单再落盘：替换并移到最新，不去掉别的。
	if ev, err := s.RecordStaged(rel(digestA, "v0.3.0-beta.1")); err != nil || len(ev) != 0 {
		t.Fatalf("RecordStaged = %v, %v", ev, err)
	}
	// 还没有启用过任何一份：第三个版本去掉最旧的（B）。
	ev, err := s.RecordStaged(rel(digestC, "v0.3.0"))
	if err != nil || len(ev) != 1 || ev[0].ManifestDigest != digestB {
		t.Fatalf("应去掉最旧的 B：%v, %v", ev, err)
	}
	if got := stagedDigests(s); !slices.Equal(got, []string{digestA, digestC}) {
		t.Fatalf("保留的版本 %v", got)
	}
	mustValid(t, s)
	before := s.Clone()
	if _, err := s.RecordStaged(rel("sha256:bad", "v1")); !errors.Is(err, state.ErrInvalid) {
		t.Fatalf("无效的记录应被拒绝：%v", err)
	}
	if len(s.Staged.Releases) != len(before.Staged.Releases) || s.Staged.Releases[1].ManifestDigest != digestC {
		t.Fatal("失败的 RecordStaged 改了记录")
	}
}

// TestRecordStagedKeepsCurrent：连续落盘两个目标版本（第一个被放弃），主机正在用的版本始终保留
// （RFC 0004 §7.3 第 4 步“保留当前版本与目标版本”）。
func TestRecordStagedKeepsCurrent(t *testing.T) {
	s := enrolled()
	// 当前版本 A：落盘并启用。
	if _, err := s.RecordStaged(rel(digestA, "v0.3.0")); err != nil {
		t.Fatal(err)
	}
	if err := s.ActivateStaged(digestA); err != nil {
		t.Fatal(err)
	}
	// 目标 B 落盘之后被放弃，再落盘目标 C：去掉的是 B，不是正在用的 A。
	if ev, err := s.RecordStaged(rel(digestB, "v0.3.1")); err != nil || len(ev) != 0 {
		t.Fatalf("RecordStaged = %v, %v", ev, err)
	}
	ev, err := s.RecordStaged(rel(digestC, "v0.3.2"))
	if err != nil || len(ev) != 1 || ev[0].ManifestDigest != digestB {
		t.Fatalf("应去掉放弃的目标 B：%v, %v", ev, err)
	}
	if got := stagedDigests(s); !slices.Equal(got, []string{digestA, digestC}) || s.Staged.Current != digestA {
		t.Fatalf("保留的版本 %v，当前 %s", got, s.Staged.Current)
	}
	mustValid(t, s)
	// 再落盘一次当前版本（重跑）：替换记录，仍是当前版本，不去掉 C。
	if ev, err := s.RecordStaged(rel(digestA, "v0.3.0")); err != nil || len(ev) != 0 {
		t.Fatalf("RecordStaged = %v, %v", ev, err)
	}
	if got := stagedDigests(s); !slices.Equal(got, []string{digestC, digestA}) || s.Staged.Current != digestA {
		t.Fatalf("保留的版本 %v，当前 %s", got, s.Staged.Current)
	}
	// 升级成功：C 成为当前版本；下一次落盘时去掉的是不再使用的 A。
	if err := s.ActivateStaged(digestC); err != nil {
		t.Fatal(err)
	}
	ev, err = s.RecordStaged(rel(digestB, "v0.3.3"))
	if err != nil || len(ev) != 1 || ev[0].ManifestDigest != digestA {
		t.Fatalf("应去掉升级之前的版本 A：%v, %v", ev, err)
	}
	if got := stagedDigests(s); !slices.Equal(got, []string{digestC, digestB}) || s.Staged.Current != digestC {
		t.Fatalf("保留的版本 %v，当前 %s", got, s.Staged.Current)
	}
	mustValid(t, s)
	if err := s.ActivateStaged(digestA); !errors.Is(err, state.ErrNotStaged) {
		t.Fatalf("已去掉的版本不能启用：%v", err)
	}
}

func TestSystemBaseline(t *testing.T) {
	b, err := state.NewSystemBaseline(
		[]string{"sshd.service", "chronyd.service", "sshd.service"},
		[]string{"overlay", "br_netfilter"}, t0)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(b.Units, []string{"chronyd.service", "sshd.service"}) || !slices.Equal(b.Modules, []string{"br_netfilter", "overlay"}) {
		t.Fatalf("基线应排序、去重：%+v", b)
	}
	// 摘要只取决于清单的内容，与输入顺序无关。
	b2, err := state.NewSystemBaseline([]string{"sshd.service", "chronyd.service"}, []string{"br_netfilter", "overlay"}, t0)
	if err != nil {
		t.Fatal(err)
	}
	if b.Digest != b2.Digest {
		t.Fatal("同样的清单摘要不同")
	}
	units, mods := b.Added(
		[]string{"sshd.service", "chronyd.service", "evil-miner.service", "kubelet.service"},
		[]string{"overlay", "rootkit", "br_netfilter"})
	if !slices.Equal(units, []string{"evil-miner.service", "kubelet.service"}) || !slices.Equal(mods, []string{"rootkit"}) {
		t.Fatalf("新增的单元 %v、模块 %v", units, mods)
	}
	for _, bad := range [][2][]string{
		{{"no-suffix"}, nil},
		{{"a b.service"}, nil},
		{nil, {"bad/module"}},
	} {
		if _, err := state.NewSystemBaseline(bad[0], bad[1], t0); !errors.Is(err, state.ErrInvalid) {
			t.Fatalf("%v 应被拒绝：%v", bad, err)
		}
	}
	if empty := state.BaselineDigest(nil, nil); empty != state.BaselineDigest([]string{}, []string{}) {
		t.Fatal("nil 与空清单的摘要应相同")
	}
}
