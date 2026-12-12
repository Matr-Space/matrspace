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

package state

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"k8s.io/apimachinery/pkg/types"
)

// 下面的方法是状态文件上的状态迁移，各自核对 RFC 0004 §5.5 的规则；在 Store.Update 的回调里调用，
// 返回错误时 Update 不写盘。错误与任务循环上报的拒绝原因一一对应（实现规格 lifecycle §6.6）：
// ErrTaskUIDChanged → TaskUIDChanged，ErrEpochChanged → EpochChanged，ErrNotReleased → NotReleased，
// ErrSequenceRegressed → SequenceRegressed，ErrStale → Stale，ErrStateLost → StateLost。
var (
	// ErrEpochRegressed 表示见到的纪元比记录的旧，或序号相同而 id 不同：hub 被回滚或出现了第二个
	// 恢复出的 hub。不接受，记审计并告警。
	ErrEpochRegressed = errors.New("hub epoch went backwards")
	// ErrEpochChanged 表示操作的纪元不是基线的纪元。
	ErrEpochChanged = errors.New("hub epoch changed")
	// ErrNotReleased 表示本主机还没有在当前纪元下被放行。
	ErrNotReleased = errors.New("host not released for the current hub epoch")
	// ErrTaskUIDChanged 表示任务对象的 UID 与基线不同（被删后重建）；新的 UID 只在放行时随基线接受。
	ErrTaskUIDChanged = errors.New("task object UID changed")
	// ErrSequenceRegressed 表示序号不大于已完成的序号。
	ErrSequenceRegressed = errors.New("task sequence not after the last completed one")
	// ErrBusy 表示已有一个进行中的操作。
	ErrBusy = errors.New("another operation is in progress")
	// ErrNoOperation 表示没有进行中的操作，或序号与进行中的不符。
	ErrNoOperation = errors.New("no such operation in progress")
	// ErrBound 表示主机已有绑定：Bootstrap 的前提是没有绑定。
	ErrBound = errors.New("host is already bound to a machine")
	// ErrBindingConflict 表示已有一个指向别的 Machine 的待定绑定。
	ErrBindingConflict = errors.New("a bootstrap for another machine is pending")
	// ErrStale 表示前置条件与本地绑定不符。
	ErrStale = errors.New("preconditions do not match the local binding")
	// ErrIdentityChanged 表示要写入的主机身份与已记录的不同。
	ErrIdentityChanged = errors.New("host identity already recorded")
	// ErrRetired 表示身份已退役。
	ErrRetired = errors.New("host identity retired")
	// ErrNotStaged 表示要启用的版本没有落盘记录。
	ErrNotStaged = errors.New("release is not staged")
	// ErrStagingFull 表示落盘记录已满，而除当前版本与这一次的目标外没有可去掉的。
	ErrStagingFull = errors.New("no staged release can be evicted")
)

// SetIdentity 记录入网签发的主机 ID 与 Host 对象名。已记录时只接受相同的值：同一份状态文件不会
// 换成另一台主机（重新入网是新的主机 ID，决定 L-12）。
func (s *State) SetIdentity(hostID, hostName string) error {
	if s.HostID != "" {
		if s.HostID == hostID && s.HostName == hostName {
			return nil
		}
		return fmt.Errorf("%w: %s (%s)", ErrIdentityChanged, s.HostID, s.HostName)
	}
	s.HostID, s.HostName = hostID, hostName
	return nil
}

// ObserveEpoch 记下见到的 hub 纪元（经 /host/v1/info 或任务对象）。与记录相同时不变；更新的纪元
// 记下来并把 Released 置为 false：放行之前，基线作废，除 Preflight 外的操作都不执行（RFC 0004 §5.5
// “恢复纪元”）。更旧的纪元返回 ErrEpochRegressed。有进行中的操作时返回 ErrBusy：那个操作是在旧
// 基线下接纳的，等它结束再记新纪元，下一次接纳时会再见到。
func (s *State) ObserveEpoch(e EpochRef) (changed bool, err error) {
	if err := e.validate(); err != nil {
		return false, fmt.Errorf("%w: epoch: %w", ErrInvalid, err)
	}
	switch {
	case s.Epoch == nil:
	case *s.Epoch == e:
		return false, nil
	case e.Sequence <= s.Epoch.Sequence:
		return false, fmt.Errorf("%w: have %d/%s, saw %d/%s", ErrEpochRegressed, s.Epoch.Sequence, s.Epoch.ID, e.Sequence, e.ID)
	}
	if s.InProgress != nil {
		return false, ErrBusy
	}
	s.Epoch = &e
	s.Released = false
	return true, nil
}

// Release 在本主机于纪元 e 下被放行后，以（taskUID, e, 0）为基线（RFC 0004 §5.5“放行后的基线”）。
// 第一次读到任务对象时也用它建立基线（入网获批后的第一次）。
//
//   - e 比记录的纪元旧：ErrEpochRegressed。
//   - 已在 e 下放行：taskUID 相同时不变；不同时返回 ErrTaskUIDChanged（任务对象被删后重建，只能经
//     新纪元的放行或重新入网接受新的 UID）。
//   - 其余（第一次、新纪元、已见到但未放行的纪元）：重置基线，新的 UID 随之接受。
func (s *State) Release(e EpochRef, taskUID types.UID) error {
	if err := e.validate(); err != nil {
		return fmt.Errorf("%w: epoch: %w", ErrInvalid, err)
	}
	if !uidRE.MatchString(string(taskUID)) {
		return fmt.Errorf("%w: taskUID %q", ErrInvalid, taskUID)
	}
	if s.Retired {
		return ErrRetired
	}
	if s.HostID == "" {
		return fmt.Errorf("%w: no host identity yet", ErrInvalid)
	}
	if s.Epoch != nil {
		if e.Sequence < s.Epoch.Sequence || (e.Sequence == s.Epoch.Sequence && e.ID != s.Epoch.ID) {
			return fmt.Errorf("%w: have %d/%s, release names %d/%s", ErrEpochRegressed, s.Epoch.Sequence, s.Epoch.ID, e.Sequence, e.ID)
		}
		if *s.Epoch == e && s.Released {
			if s.TaskUID == taskUID {
				return nil
			}
			return fmt.Errorf("%w: baseline %s, task %s", ErrTaskUIDChanged, s.TaskUID, taskUID)
		}
	}
	if s.InProgress != nil {
		return ErrBusy
	}
	s.Epoch = &e
	s.TaskUID = taskUID
	s.Completed = 0
	s.Released = true
	return nil
}

// CheckBaseline 核对一个操作的（任务对象 UID, 纪元, 序号）能否在当前基线下执行：UID、纪元都相同，
// 本主机已放行，序号大于已完成的序号（RFC 0004 §5.5“操作的标识与只执行一次”）。
//
// 它只核对、不迁移。操作的纪元与基线不同、而 /host/v1/info 表明本主机已在操作的纪元下被放行时，
// 任务循环先调用 Release(操作的纪元, 任务对象 UID) 重置基线，再调用本方法：恢复之后任务对象往往
// 是重建的（UID 也变了），新的 UID 只在放行时随基线接受；先核对 UID 会把这种情况误判为
// TaskUIDChanged。
func (s *State) CheckBaseline(taskUID types.UID, e EpochRef, sequence int64) error {
	switch {
	case s.Retired:
		return ErrRetired
	case s.TaskUID == "" || s.Epoch == nil:
		return ErrNotReleased
	case taskUID != s.TaskUID:
		return fmt.Errorf("%w: baseline %s, task %s", ErrTaskUIDChanged, s.TaskUID, taskUID)
	case e != *s.Epoch:
		return fmt.Errorf("%w: baseline %d/%s, task %d/%s", ErrEpochChanged, s.Epoch.Sequence, s.Epoch.ID, e.Sequence, e.ID)
	case !s.Released:
		return ErrNotReleased
	case sequence <= s.Completed:
		return fmt.Errorf("%w: %d <= %d", ErrSequenceRegressed, sequence, s.Completed)
	}
	return nil
}

// Begin 写下“进行中”记录。只在基线核对通过、没有别的进行中操作时成功。StartTime 为零时取 now。
func (s *State) Begin(ip InProgress, now time.Time) error {
	if s.InProgress != nil {
		return fmt.Errorf("%w: %s #%d", ErrBusy, s.InProgress.Type, s.InProgress.Sequence)
	}
	if err := s.CheckBaseline(ip.TaskUID, ip.Epoch, ip.Sequence); err != nil {
		return err
	}
	if ip.StartTime.IsZero() {
		ip.StartTime = now.UTC()
	}
	ip.Preconditions = clonePtr(ip.Preconditions)
	if err := ip.validate(); err != nil {
		return fmt.Errorf("%w: inProgress: %w", ErrInvalid, err)
	}
	s.InProgress = &ip
	return nil
}

// Complete 把操作（taskUID, e, sequence）记为已完成（成功、失败、中断都算：只执行一次）。
//
//   - 有进行中的操作时，三者必须都与它相同（ErrNoOperation），完成后清掉它。
//   - 没有时用于消耗一个在本地被拒绝的序号（例如前置条件不符），先按 CheckBaseline 核对：操作必须
//     属于当前基线（同一任务对象 UID、同一纪元、已放行），序号大于已完成的序号。RFC 0004 §5.5 只在
//     同一 UID 与纪元下消耗或上报序号。因 TaskUIDChanged、EpochChanged、NotReleased 被拒绝的操作
//     不属于基线，不能消耗：否则一个本该忽略的对象（例如被删后重建、序号为 1000 的任务对象）会把
//     Completed 推到 1000，真正基线下序号不大于 1000 的操作此后都被当作 SequenceRegressed 拒绝。
func (s *State) Complete(taskUID types.UID, e EpochRef, sequence int64) error {
	if ip := s.InProgress; ip != nil {
		if ip.TaskUID != taskUID || ip.Epoch != e || ip.Sequence != sequence {
			return fmt.Errorf("%w: in progress is %s %d/%s #%d, completing %s %d/%s #%d", ErrNoOperation,
				ip.TaskUID, ip.Epoch.Sequence, ip.Epoch.ID, ip.Sequence, taskUID, e.Sequence, e.ID, sequence)
		}
		// Validate 保证进行中的操作属于已放行的基线、序号大于已完成的；这里再核对一次，不靠调用方。
		if !s.Released {
			return ErrNotReleased
		}
		if sequence <= s.Completed {
			return fmt.Errorf("%w: %d <= %d", ErrSequenceRegressed, sequence, s.Completed)
		}
	} else if err := s.CheckBaseline(taskUID, e, sequence); err != nil {
		return err
	}
	s.Completed = sequence
	s.InProgress = nil
	return nil
}

// CheckPreconditions 核对与集群绑定的操作的前置条件：与当前绑定相同即通过；acceptPending 为 true
// （Reset）时与待定绑定相同也通过。否则返回 ErrStale（RFC 0004 §5.5“前置条件”，§17.5 的主机一侧防线）。
func (s *State) CheckPreconditions(p Binding, acceptPending bool) error {
	if s.Binding != nil && *s.Binding == p {
		return nil
	}
	if acceptPending && s.PendingBinding != nil && *s.PendingBinding == p {
		return nil
	}
	return fmt.Errorf("%w: preconditions %s/%s/%s", ErrStale, p.ClusterID, p.MachineUID, p.NodeName)
}

// BeginBinding 在 Bootstrap 开始时写下待定绑定。前提是没有绑定（ErrBound）；已有指向另一台
// Machine 的待定绑定时返回 ErrBindingConflict（先 Reset 它），指向同一台时不变（重试）。
func (s *State) BeginBinding(b Binding) error {
	if err := b.validate(); err != nil {
		return fmt.Errorf("%w: binding: %w", ErrInvalid, err)
	}
	if s.Binding != nil {
		return fmt.Errorf("%w: %s/%s", ErrBound, s.Binding.ClusterID, s.Binding.MachineUID)
	}
	if s.PendingBinding != nil && *s.PendingBinding != b {
		return fmt.Errorf("%w: %s/%s", ErrBindingConflict, s.PendingBinding.ClusterID, s.PendingBinding.MachineUID)
	}
	s.PendingBinding = &b
	return nil
}

// ConfirmBinding 在 Bootstrap 成功后把待定绑定转为绑定。只有 Bootstrap 成功才建立绑定。
func (s *State) ConfirmBinding() error {
	if s.Binding != nil {
		return ErrBound
	}
	if s.PendingBinding == nil {
		return fmt.Errorf("%w: no pending binding", ErrNoOperation)
	}
	s.Binding, s.PendingBinding = s.PendingBinding, nil
	return nil
}

// ClearBinding 在 Reset 成功后解除绑定与待定绑定，并去掉 kube-vip 的记录（清理已删掉 VIP 地址）。
// 只有 Reset 成功才解除绑定。
func (s *State) ClearBinding() {
	s.Binding, s.PendingBinding, s.KubeVIP = nil, nil, nil
}

// SetKubeVIP 记下本机将运行的 kube-vip 配置；只在有绑定或待定绑定时可设。传 nil 去掉记录
// （ApplyNodeConfig 撤下 kube-vip 之后）。
func (s *State) SetKubeVIP(k *KubeVIPConfig) error {
	if k == nil {
		s.KubeVIP = nil
		return nil
	}
	if s.Binding == nil && s.PendingBinding == nil {
		return fmt.Errorf("%w: kube-vip without a binding", ErrInvalid)
	}
	if err := k.validate(); err != nil {
		return fmt.Errorf("%w: kubeVIP: %w", ErrInvalid, err)
	}
	s.KubeVIP = clonePtr(k)
	return nil
}

// RecordStaged 记下按一份清单落盘的制品（RFC 0004 §7.3 第 4 步、实现规格 lifecycle §9.7.3 第 7 步：
// 保留当前版本与目标版本）。同一份清单再落盘时替换原记录并移到最新。超过 MaxStagedReleases 时，
// 去掉最旧的、既不是当前版本（StagedArtifacts.Current）也不是这一次落盘的记录，返回被去掉的记录，
// 调用方删除它们的落盘目录。
//
// 当前版本从不在这里去掉：节点运行的、Bootstrap 按 Kubernetes 版本取宿主二进制的（决定 H-6）都是
// 它。例如记录为 [当前 C, 放弃的目标 T1] 时落盘 T2，去掉的是 T1 而不是 C。没有可去掉的记录时
// （上限小于 2 才会出现）返回 ErrStagingFull，不去掉任何东西。
func (s *State) RecordStaged(r StagedRelease) (evicted []StagedRelease, err error) {
	r.Artifacts = append([]StagedArtifact(nil), r.Artifacts...)
	next := &StagedArtifacts{}
	if s.Staged != nil {
		next.Current = s.Staged.Current
		for _, old := range s.Staged.Releases {
			if old.ManifestDigest != r.ManifestDigest {
				next.Releases = append(next.Releases, old)
			}
		}
	}
	next.Releases = append(next.Releases, r)
	for len(next.Releases) > MaxStagedReleases {
		i := slices.IndexFunc(next.Releases, func(x StagedRelease) bool {
			return x.ManifestDigest != next.Current && x.ManifestDigest != r.ManifestDigest
		})
		if i < 0 {
			return nil, fmt.Errorf("%w: current %s, target %s", ErrStagingFull, next.Current, r.ManifestDigest)
		}
		evicted = append(evicted, next.Releases[i])
		next.Releases = slices.Delete(next.Releases, i, i+1)
	}
	if err := next.validate(); err != nil {
		return nil, fmt.Errorf("%w: staged: %w", ErrInvalid, err)
	}
	s.Staged = next
	return evicted, nil
}

// ActivateStaged 记下主机正在用的已落盘版本（StagedArtifacts.Current）：runtime.Install 把这一份的
// 宿主二进制装到主机上、或 Bootstrap 改用它之后调用。manifestDigest 必须是已记录的一份
// （ErrNotStaged）。之前的当前版本不在这里删：它要等下一次 RecordStaged 按“保留当前与目标”去掉，
// 即 RFC 0004 §7.3 第 4 步的“升级成功后删除”。
func (s *State) ActivateStaged(manifestDigest string) error {
	if s.Staged == nil || !slices.ContainsFunc(s.Staged.Releases, func(x StagedRelease) bool { return x.ManifestDigest == manifestDigest }) {
		return fmt.Errorf("%w: %s", ErrNotStaged, manifestDigest)
	}
	next := *s.Staged
	next.Current = manifestDigest
	s.Staged = &next
	return nil
}

// MarkRetired 记下身份已退役。之后 CheckBaseline 一律拒绝。
func (s *State) MarkRetired() { s.Retired = true }
