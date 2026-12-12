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
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/hostagent/state"
	"matrspace.com/matrspace/internal/hostagent/state/atomicfile"
)

var (
	t0      = time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	epoch1  = state.EpochRef{Sequence: 1, ID: "0123456789ab"}
	epoch2  = state.EpochRef{Sequence: 1765526400, ID: "ba9876543210"}
	digestA = "sha256:" + strings.Repeat("a", 64)
	digestB = "sha256:" + strings.Repeat("b", 64)
	digestC = "sha256:" + strings.Repeat("c", 64)
	bindA   = state.Binding{ClusterID: "prod-1", MachineUID: "6f1c1a8e-0000-4000-8000-000000000001", NodeName: "node-a"}
	bindB   = state.Binding{ClusterID: "prod-1", MachineUID: "6f1c1a8e-0000-4000-8000-000000000002", NodeName: "node-a"}
)

// fullState 返回每个字段都有值、满足全部不变量的状态。
func fullState(t testing.TB) *state.State {
	t.Helper()
	bl, err := state.NewSystemBaseline(
		[]string{"sshd.service", "containerd.service", "systemd-journald.socket", "getty@tty1.service"},
		[]string{"overlay", "br_netfilter", "ip_tables"}, t0)
	if err != nil {
		t.Fatal(err)
	}
	return &state.State{
		Version:   state.CurrentVersion,
		HostID:    "3f0c2b9e-7a51-4c1e-9d0a-1b2c3d4e5f60",
		HostName:  "rack1-host07",
		TaskUID:   "1d4f0c1e-1111-4222-8333-944455556666",
		Epoch:     &epoch1,
		Released:  true,
		Completed: 7,
		InProgress: &state.InProgress{
			TaskUID: "1d4f0c1e-1111-4222-8333-944455556666", Epoch: epoch1, Sequence: 8,
			Type: "Reset", Semantics: "Reentry", ParamsSHA256: digestA,
			Preconditions: &bindA, StartTime: t0,
		},
		Binding:         &bindA,
		KubeVIP:         &state.KubeVIPConfig{Address: "192.0.2.100", Port: 6443, Interface: "ens3", Image: "ghcr.io/kube-vip/kube-vip:v1.3.2"},
		HighestVersion:  "v0.3.0-beta.1",
		PreviousVersion: "v0.3.0-alpha.1",
		Staged: &state.StagedArtifacts{Releases: []state.StagedRelease{{
			ManifestDigest: digestB, Version: "v0.3.0-beta.1", StagedAt: t0,
			Artifacts: []state.StagedArtifact{
				{Name: "host-binaries-amd64", Kind: state.ArtifactHostBinaries, Digest: digestA},
				{Name: "host-images-amd64", Kind: state.ArtifactHostImages, Digest: digestC},
			},
		}}, Current: digestB},
		Baseline: bl,
	}
}

func newStore(t *testing.T) *state.Store {
	t.Helper()
	return state.NewStore(filepath.Join(t.TempDir(), state.FileName))
}

func TestInitLoadRoundTrip(t *testing.T) {
	s := newStore(t)
	want := fullState(t)
	if err := s.Init(want); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("读回的状态不同：\n得到 %+v\n期望 %+v", got, want)
	}
	st, err := os.Stat(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != state.FileMode {
		t.Fatalf("状态文件权限 %v，应为 %v", st.Mode().Perm(), fs.FileMode(state.FileMode))
	}
	// 最小的状态（install 刚写完、还没入网）同样有效。
	if err := s.Init(&state.State{Version: state.CurrentVersion}); err != nil {
		t.Fatal(err)
	}
}

func TestValidate(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*state.State)
	}{
		{"版本", func(s *state.State) { s.Version = 2 }},
		{"只有主机 ID", func(s *state.State) { s.HostName = "" }},
		{"主机 ID 不是 DNS 标签", func(s *state.State) { s.HostID = "Host_1" }},
		{"Host 名不是 DNS 子域名", func(s *state.State) { s.HostName = "Rack1" }},
		{"纪元序号为 0", func(s *state.State) { s.Epoch = &state.EpochRef{Sequence: 0, ID: epoch1.ID} }},
		{"纪元 id 不是 12 位十六进制", func(s *state.State) { s.Epoch = &state.EpochRef{Sequence: 1, ID: "ABCDEF012345"} }},
		{"基线没有纪元", func(s *state.State) { s.Epoch = nil; s.InProgress = nil }},
		{"放行而没有基线", func(s *state.State) { s.TaskUID = ""; s.Completed = 0; s.InProgress = nil }},
		{"已完成序号为负", func(s *state.State) { s.Completed = -1 }},
		{"进行中的序号不大于已完成", func(s *state.State) { s.InProgress.Sequence = 7 }},
		{"进行中不属于基线", func(s *state.State) { s.InProgress.TaskUID = "other" }},
		{"进行中的纪元不是基线的", func(s *state.State) { s.InProgress.Epoch = epoch2 }},
		{"进行中而未放行", func(s *state.State) { s.Released = false }},
		{"进行中的类型", func(s *state.State) { s.InProgress.Type = "rm -rf" }},
		{"进行中的语义", func(s *state.State) { s.InProgress.Semantics = "reclaim!" }},
		{"进行中的参数摘要", func(s *state.State) { s.InProgress.ParamsSHA256 = "md5:00" }},
		{"进行中没有开始时间", func(s *state.State) { s.InProgress.StartTime = time.Time{} }},
		{"绑定与待定绑定同时存在", func(s *state.State) { s.PendingBinding = &bindB }},
		{"绑定的集群 ID", func(s *state.State) { s.Binding = &state.Binding{ClusterID: "Prod", MachineUID: "u", NodeName: "n"} }},
		{"绑定的 Machine UID 为空", func(s *state.State) { s.Binding = &state.Binding{ClusterID: "p", NodeName: "n"} }},
		{"绑定的节点名", func(s *state.State) { s.Binding = &state.Binding{ClusterID: "p", MachineUID: "u", NodeName: "Node_A"} }},
		{"没有绑定却有 kube-vip", func(s *state.State) { s.Binding = nil; s.InProgress.Preconditions = nil }},
		{"kube-vip 地址", func(s *state.State) { s.KubeVIP.Address = "0.0.0.0" }},
		{"kube-vip 端口", func(s *state.State) { s.KubeVIP.Port = 0 }},
		{"kube-vip 网卡名过长", func(s *state.State) { s.KubeVIP.Interface = "enp0s31f6abcdefgh" }},
		{"kube-vip 镜像没有标签", func(s *state.State) { s.KubeVIP.Image = "ghcr.io/kube-vip/kube-vip" }},
		{"最高版本不是语义化版本", func(s *state.State) { s.HighestVersion = "0.3.0" }},
		{"只有上一个版本", func(s *state.State) { s.HighestVersion = "" }},
		{"落盘版本超过两个", func(s *state.State) {
			r := s.Staged.Releases[0]
			r2, r3 := r, r
			r2.ManifestDigest, r3.ManifestDigest = digestA, digestC
			s.Staged.Releases = append(s.Staged.Releases, r2, r3)
		}},
		{"落盘版本重复", func(s *state.State) { s.Staged.Releases = append(s.Staged.Releases, s.Staged.Releases[0]) }},
		{"当前版本不在落盘记录里", func(s *state.State) { s.Staged.Current = digestA }},
		{"制品类型", func(s *state.State) { s.Staged.Releases[0].Artifacts[0].Kind = "installer" }},
		{"制品 digest 大写", func(s *state.State) { s.Staged.Releases[0].Artifacts[0].Digest = "sha256:" + strings.Repeat("A", 64) }},
		{"制品名重复", func(s *state.State) {
			s.Staged.Releases[0].Artifacts[1].Name = s.Staged.Releases[0].Artifacts[0].Name
		}},
		{"系统基线未排序", func(s *state.State) {
			s.Baseline.Units[0], s.Baseline.Units[1] = s.Baseline.Units[1], s.Baseline.Units[0]
		}},
		{"系统基线摘要不符", func(s *state.State) { s.Baseline.Modules = s.Baseline.Modules[1:] }},
		{"系统基线单元名", func(s *state.State) {
			s.Baseline.Units = []string{"evil"}
			s.Baseline.Digest = state.BaselineDigest(s.Baseline.Units, s.Baseline.Modules)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fullState(t)
			tc.mutate(s)
			if err := s.Validate(); !errors.Is(err, state.ErrInvalid) {
				t.Fatalf("应当违反不变量：%v", err)
			}
			if _, err := state.Encode(s); err == nil {
				t.Fatal("违反不变量的状态不应能编码")
			}
		})
	}
}

// TestLoadFailsClosed：缺失、语法错误、未知字段、尾随内容、版本不符、违反不变量、权限不对都按
// “状态丢失”处理；Update 不调用回调，也不覆盖原文件。
func TestLoadFailsClosed(t *testing.T) {
	good, err := state.Encode(fullState(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		data  []byte // nil 表示文件不存在
		mode  fs.FileMode
		check func(*testing.T, error)
	}{
		{name: "缺失", check: func(t *testing.T, err error) {
			if !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("缺失时应同时满足 fs.ErrNotExist：%v", err)
			}
		}},
		{name: "空文件", data: []byte{}},
		{name: "截断", data: good[:len(good)/2]},
		{name: "未知字段", data: bytes.Replace(good, []byte(`"version": 1,`), []byte(`"version": 1, "extra": true,`), 1)},
		{name: "尾随内容", data: append(append([]byte{}, good...), []byte(`{}`)...)},
		{name: "版本不符", data: bytes.Replace(good, []byte(`"version": 1,`), []byte(`"version": 2,`), 1)},
		{name: "违反不变量", data: bytes.Replace(good, []byte(`"completed": 7,`), []byte(`"completed": 9,`), 1)},
		{name: "其他用户可写", data: good, mode: 0o606},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStore(t)
			if tc.data != nil {
				if err := os.WriteFile(s.Path(), tc.data, 0o600); err != nil {
					t.Fatal(err)
				}
				if tc.mode != 0 {
					if err := os.Chmod(s.Path(), tc.mode); err != nil {
						t.Fatal(err)
					}
				}
			}
			_, err := s.Load()
			if !errors.Is(err, state.ErrStateLost) {
				t.Fatalf("Load 应报 ErrStateLost：%v", err)
			}
			if tc.check != nil {
				tc.check(t, err)
			}
			called := false
			if _, err := s.Update(func(*state.State) error { called = true; return nil }); !errors.Is(err, state.ErrStateLost) {
				t.Fatalf("Update 应报 ErrStateLost：%v", err)
			}
			if called {
				t.Fatal("状态丢失时不应调用回调")
			}
			after, err := os.ReadFile(s.Path())
			switch {
			case tc.data == nil:
				if !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("缺失的状态文件不应被 Update 创建：%v", err)
				}
			case err != nil || !bytes.Equal(after, tc.data):
				t.Fatalf("损坏的状态文件被改写了：%v", err)
			}
		})
	}
}

// TestUpdateCrashPoints：在状态文件写入的每一步模拟崩溃，之后读到的是修改前或修改后的状态之一，
// 从不是“丢失”。改名之前崩溃得到修改前的，改名之后得到修改后的。
func TestUpdateCrashPoints(t *testing.T) {
	for _, step := range atomicfile.Steps {
		t.Run(string(step), func(t *testing.T) {
			s := newStore(t)
			before := fullState(t)
			if err := s.Init(before); err != nil {
				t.Fatal(err)
			}
			restore := atomicfile.SetHookForTesting(func(p string, got atomicfile.Step) error {
				if p == s.Path() && got == step {
					return errors.New("crash")
				}
				return nil
			})
			_, err := s.Update(func(st *state.State) error { return st.Complete(st.TaskUID, *st.Epoch, 8) })
			restore()
			if err == nil {
				t.Fatal("注入的崩溃没有生效")
			}
			got, err := s.Load()
			if err != nil {
				t.Fatalf("崩溃之后状态应可读：%v", err)
			}
			want := before.Completed
			if step == atomicfile.StepSyncDir {
				want = 8
			}
			if got.Completed != want {
				t.Fatalf("已完成序号 %d，应为 %d", got.Completed, want)
			}
			if want == 8 && got.InProgress != nil {
				t.Fatal("完成之后不应再有进行中的操作")
			}
			// 重启之后照常写入。
			if _, err := s.Update(func(st *state.State) error { st.HighestVersion = "v0.3.0"; return nil }); err != nil {
				t.Fatalf("崩溃之后的写入失败：%v", err)
			}
		})
	}
}

func TestUpdateRejectsInvalidResult(t *testing.T) {
	s := newStore(t)
	if err := s.Init(fullState(t)); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(s.Path())
	if _, err := s.Update(func(st *state.State) error { st.Completed = 100; return nil }); !errors.Is(err, state.ErrInvalid) {
		t.Fatalf("违反不变量的修改应被拒绝：%v", err)
	}
	boom := errors.New("boom")
	if _, err := s.Update(func(*state.State) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("回调的错误应原样返回：%v", err)
	}
	after, _ := os.ReadFile(s.Path())
	if !bytes.Equal(before, after) {
		t.Fatal("失败的 Update 改写了文件")
	}
}

// TestConcurrentStores：常驻 agent 与本机管理员命令各持一个 Store 同时修改，修改不会互相覆盖。
func TestConcurrentStores(t *testing.T) {
	path := filepath.Join(t.TempDir(), state.FileName)
	st := fullState(t)
	st.InProgress = nil
	st.Completed = 0
	if err := state.NewStore(path).Init(st); err != nil {
		t.Fatal(err)
	}
	const writers, each = 3, 20
	var wg sync.WaitGroup
	for range writers {
		wg.Go(func() {
			s := state.NewStore(path)
			for range each {
				if _, err := s.Update(func(st *state.State) error { return st.Complete(st.TaskUID, *st.Epoch, st.Completed+1) }); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()
	got, err := state.NewStore(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if got.Completed != writers*each {
		t.Fatalf("已完成序号 %d，应为 %d", got.Completed, writers*each)
	}
}

func TestClone(t *testing.T) {
	a := fullState(t)
	b := a.Clone()
	if !reflect.DeepEqual(a, b) {
		t.Fatal("副本与原值不同")
	}
	b.Epoch.ID = "ffffffffffff"
	b.InProgress.Preconditions.NodeName = "x"
	b.Binding.NodeName = "y"
	b.KubeVIP.Port = 1
	b.Staged.Releases[0].Artifacts[0].Name = "z"
	b.Baseline.Units[0] = "w"
	if a.Epoch.ID == b.Epoch.ID || a.InProgress.Preconditions.NodeName == "x" || a.Binding.NodeName == "y" ||
		a.KubeVIP.Port == 1 || a.Staged.Releases[0].Artifacts[0].Name == "z" || a.Baseline.Units[0] == "w" {
		t.Fatal("改副本影响了原值")
	}
}

// FuzzDecode：任意输入都不 panic；能解出的状态满足不变量，编码后再解出得到同样的值。
func FuzzDecode(f *testing.F) {
	good, err := state.Encode(fullState(f))
	if err != nil {
		f.Fatal(err)
	}
	f.Add(good)
	f.Add([]byte(`{"version":1,"completed":0}`))
	f.Add([]byte(`{"version":1,"completed":0,"epoch":{"sequence":1,"id":"0123456789ab"}}`))
	f.Add([]byte(`{"version":1,"completed":-1}`))
	f.Add([]byte(`null`))
	f.Add([]byte(`{"version":1,"completed":0}{}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		st, err := state.Decode(data)
		if err != nil {
			if !errors.Is(err, state.ErrStateLost) {
				t.Fatalf("解码失败应报 ErrStateLost：%v", err)
			}
			return
		}
		if err := st.Validate(); err != nil {
			t.Fatalf("解出的状态违反不变量：%v", err)
		}
		enc, err := state.Encode(st)
		if err != nil {
			t.Fatal(err)
		}
		again, err := state.Decode(enc)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(st, again) {
			t.Fatalf("编码再解码不一致：%+v / %+v", st, again)
		}
	})
}
