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

package inventory_test

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"matrspace.com/matrspace/internal/hostagent/inventory"
	"matrspace.com/matrspace/internal/hostagent/state/atomicfile"
)

var (
	digA = "sha256:" + strings.Repeat("a", 64)
	digB = "sha256:" + strings.Repeat("b", 64)
)

func item(kind inventory.Kind, path string, cat inventory.Category) inventory.Item {
	return inventory.Item{Kind: kind, Path: path, Category: cat, Op: inventory.OpRef("StageArtifacts", 3)}
}

func TestItemValidate(t *testing.T) {
	valid := []inventory.Item{
		{Kind: inventory.KindFile, Path: "/usr/local/bin/kubelet", Category: inventory.Runtime, Digest: digA, Op: "StageArtifacts#3"},
		item(inventory.KindDir, "/var/lib/cilium", inventory.CNI),
		item(inventory.KindSystemdUnit, "kubelet.service", inventory.Runtime),
		item(inventory.KindSystemdUnit, `dev-disk-by\x2dlabel.swap`, inventory.PreflightFix),
		item(inventory.KindSysctl, "/etc/sysctl.d/90-matrspace.conf", inventory.PreflightFix),
		item(inventory.KindModulesLoad, "/etc/modules-load.d/90-matrspace.conf", inventory.PreflightFix),
		item(inventory.KindPackage, "iproute-tc", inventory.OSPackage),
		item(inventory.KindNetIface, "cilium_*", inventory.CNI),
		item(inventory.KindNetIface, "lxc*", inventory.CNI),
		item(inventory.KindNetRule, "iptables:filter:CILIUM_*", inventory.CNI),
		item(inventory.KindMount, "/run/cilium/cgroupv2", inventory.CNI),
		item(inventory.KindHostsBlock, "/etc/hosts", inventory.PreflightFix),
		item(inventory.KindNMConfig, "/etc/NetworkManager/conf.d/90-matrspace.conf", inventory.PreflightFix),
		item(inventory.KindFirewallRule, "firewalld:service:matrspace", inventory.PreflightFix),
		item(inventory.KindImage, "registry.k8s.io/pause:3.10.1", inventory.StagedArtifact),
		{Kind: inventory.KindImage, Path: "registry.k8s.io/etcd@" + digA, Category: inventory.StagedArtifact, Digest: digA, Op: "StageArtifacts#3"},
		{Kind: inventory.KindFile, Path: "/usr/local/bin/matr-hostagent", Category: inventory.Agent, Op: inventory.OpRef("Install", 0)},
		item(inventory.KindDir, "/var/lib/matr-hostagent", inventory.Agent),
		item(inventory.KindDir, "/var/lib/matr-hostagent/artifacts/sha256-"+strings.Repeat("a", 64), inventory.StagedArtifact),
		item(inventory.KindFile, "/etc/kubernetes/manifests/kube-vip.yaml", inventory.NodeConfig),
	}
	for _, it := range valid {
		if err := it.Validate(); err != nil {
			t.Errorf("%s %q 应当有效：%v", it.Kind, it.Path, err)
		}
	}

	for _, tc := range []struct {
		name string
		it   inventory.Item
	}{
		{"未知种类", item("Script", "/tmp/x/y", inventory.CNI)},
		{"未知类别", item(inventory.KindFile, "/opt/x/y", "Misc")},
		{"来源没有序号", inventory.Item{Kind: inventory.KindFile, Path: "/opt/x/y", Category: inventory.CNI, Op: "Bootstrap"}},
		{"来源没有类型", inventory.Item{Kind: inventory.KindFile, Path: "/opt/x/y", Category: inventory.CNI, Op: "#1"}},
		{"目录带 digest", inventory.Item{Kind: inventory.KindDir, Path: "/opt/x/y", Category: inventory.CNI, Digest: digA, Op: "A#1"}},
		{"digest 不是 sha256", inventory.Item{Kind: inventory.KindFile, Path: "/opt/x/y", Category: inventory.CNI, Digest: "md5:00", Op: "A#1"}},
		{"包不是宿主包类", item(inventory.KindPackage, "iproute", inventory.Runtime)},
		{"宿主包类不是包", item(inventory.KindFile, "/opt/x/y", inventory.OSPackage)},
		{"镜像不是制品类", item(inventory.KindImage, "registry.k8s.io/pause:3.10.1", inventory.Runtime)},
		{"agent 类的 sysctl", item(inventory.KindSysctl, "/etc/sysctl.d/90-matrspace.conf", inventory.Agent)},
		{"相对路径", item(inventory.KindFile, "var/lib/x", inventory.CNI)},
		{"不规范的路径", item(inventory.KindDir, "/var/lib/cilium/", inventory.CNI)},
		{"带 .. 的路径", item(inventory.KindFile, "/var/lib/../etc/passwd", inventory.CNI)},
		{"根目录", item(inventory.KindDir, "/", inventory.CNI)},
		{"/etc", item(inventory.KindDir, "/etc", inventory.NodeConfig)},
		{"/var/lib", item(inventory.KindDir, "/var/lib", inventory.KubeletData)},
		{"/usr/local/bin", item(inventory.KindDir, "/usr/local/bin", inventory.Runtime)},
		{"/etc/cni/net.d", item(inventory.KindDir, "/etc/cni/net.d", inventory.CNI)},
		{"/etc/kubernetes", item(inventory.KindDir, "/etc/kubernetes", inventory.KubeadmGenerated)},
		{"GPU 的 containerd 片段目录（XK27）", item(inventory.KindDir, "/etc/containerd/conf.d", inventory.Runtime)},
		{"顶层路径", item(inventory.KindDir, "/data", inventory.KubeletData)},
		{"路径里有换行", item(inventory.KindFile, "/opt/x/a\nb", inventory.CNI)},
		{"sysctl 片段不在 sysctl.d", item(inventory.KindSysctl, "/etc/sysctl.conf", inventory.PreflightFix)},
		{"sysctl 片段没有 .conf", item(inventory.KindSysctl, "/etc/sysctl.d/90-matrspace", inventory.PreflightFix)},
		{"sysctl 片段只有 .conf", item(inventory.KindSysctl, "/etc/sysctl.d/.conf", inventory.PreflightFix)},
		{"hosts 段不在 /etc/hosts", item(inventory.KindHostsBlock, "/etc/hosts.allow", inventory.PreflightFix)},
		{"agent 状态文件登记为节点配置", item(inventory.KindFile, "/var/lib/matr-hostagent/state.json", inventory.NodeConfig)},
		{"agent 身份目录登记为制品", item(inventory.KindDir, "/var/lib/matr-hostagent/id", inventory.StagedArtifact)},
		{"agent 配置登记为修复", item(inventory.KindFile, "/etc/matr-hostagent/config.json", inventory.PreflightFix)},
		{"单元名没有类型后缀", item(inventory.KindSystemdUnit, "kubelet", inventory.Runtime)},
		{"单元名是路径", item(inventory.KindSystemdUnit, "/etc/systemd/system/kubelet.service", inventory.Runtime)},
		{"包名大写", item(inventory.KindPackage, "IPRoute", inventory.OSPackage)},
		{"接口模式 *", item(inventory.KindNetIface, "*", inventory.CNI)},
		{"接口模式 l*", item(inventory.KindNetIface, "l*", inventory.CNI)},
		{"接口名过长", item(inventory.KindNetIface, "cilium_vxlan_abcdef", inventory.CNI)},
		{"规则模式 *", item(inventory.KindNetRule, "*", inventory.CNI)},
		{"规则模式 ab*", item(inventory.KindNetRule, "ab*", inventory.CNI)},
		{"规则名带空格", item(inventory.KindFirewallRule, "ufw allow 6443", inventory.PreflightFix)},
		{"镜像没有标签", item(inventory.KindImage, "registry.k8s.io/pause", inventory.StagedArtifact)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.it.Validate(); !errors.Is(err, inventory.ErrInvalidItem) {
				t.Fatalf("应当无效：%v", err)
			}
		})
	}
}

func TestRetention(t *testing.T) {
	want := map[inventory.Category]inventory.Retention{
		inventory.KubeadmGenerated: inventory.RemovedByReentry,
		inventory.EtcdData:         inventory.RemovedByReentry,
		inventory.KubeletData:      inventory.RemovedByReentry,
		inventory.CNI:              inventory.RemovedByReentry,
		inventory.NodeConfig:       inventory.RemovedByReentry,
		inventory.StagedArtifact:   inventory.RemovedByReclaim,
		inventory.Runtime:          inventory.KeptByReset,
		inventory.PreflightFix:     inventory.KeptByReset,
		inventory.OSPackage:        inventory.KeptByReset,
		inventory.Agent:            inventory.KeptByReset,
	}
	if len(want) != len(inventory.Categories) {
		t.Fatalf("表里有 %d 个类别，包里有 %d 个", len(want), len(inventory.Categories))
	}
	for c, r := range want {
		if got := c.Retention(); got != r {
			t.Errorf("%s 的去留 %d，应为 %d", c, got, r)
		}
	}
}

func newStore(t *testing.T) *inventory.Store {
	t.Helper()
	s := inventory.NewStore(filepath.Join(t.TempDir(), inventory.FileName))
	if err := s.Create(); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRegister(t *testing.T) {
	s := newStore(t)
	if err := s.Create(); !errors.Is(err, inventory.ErrExists) {
		t.Fatalf("已存在时 Create 应报 ErrExists：%v", err)
	}
	unit := item(inventory.KindSystemdUnit, "containerd.service", inventory.Runtime)
	bin := inventory.Item{Kind: inventory.KindFile, Path: "/usr/local/bin/containerd", Category: inventory.Runtime, Digest: digA, Op: "StageArtifacts#3"}
	pkg := item(inventory.KindPackage, "iptables", inventory.OSPackage)
	if err := s.Register(unit, bin, pkg); err != nil {
		t.Fatal(err)
	}
	m, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if want := []inventory.Item{bin, pkg, unit}; !reflect.DeepEqual(m.Items, want) {
		t.Fatalf("清单应按（种类, 路径）排序：%+v", m.Items)
	}

	// 重跑（修复或暂存的幂等）：同一项只更新 digest 与来源，仍是一项。
	bin2 := bin
	bin2.Digest, bin2.Op = digB, "StageArtifacts#7"
	if err := s.Register(bin2); err != nil {
		t.Fatal(err)
	}
	if err := s.Register(bin2); err != nil {
		t.Fatal(err)
	}
	m, _ = s.Load()
	if got, _ := m.Lookup(inventory.KindFile, bin.Path); got != bin2 || len(m.Items) != 3 {
		t.Fatalf("重登记之后 %+v，共 %d 项", got, len(m.Items))
	}

	// 换类别要先注销；一批里有一项失败，整批都不登记。
	before, _ := os.ReadFile(s.Path())
	other := item(inventory.KindFile, "/etc/containerd/config.toml", inventory.Runtime)
	conflict := bin
	conflict.Category = inventory.StagedArtifact
	if err := s.Register(other, conflict); !errors.Is(err, inventory.ErrCategoryConflict) {
		t.Fatalf("应报 ErrCategoryConflict：%v", err)
	}
	if err := s.Register(other, item(inventory.KindDir, "/", inventory.CNI)); !errors.Is(err, inventory.ErrInvalidItem) {
		t.Fatalf("应报 ErrInvalidItem：%v", err)
	}
	if after, _ := os.ReadFile(s.Path()); !bytes.Equal(before, after) {
		t.Fatal("失败的登记改了清单")
	}

	if err := s.Unregister(bin.Key(), inventory.Key{Kind: inventory.KindFile, Path: "/not/registered"}); err != nil {
		t.Fatal(err)
	}
	m, _ = s.Load()
	if _, ok := m.Lookup(inventory.KindFile, bin.Path); ok || len(m.Items) != 2 {
		t.Fatalf("注销之后仍有 %+v", m.Items)
	}
	if got := m.Select(inventory.OSPackage); len(got) != 1 || got[0] != pkg {
		t.Fatalf("Select(OSPackage) = %+v", got)
	}
	if got := m.Select(); len(got) != 2 {
		t.Fatalf("Select() = %+v", got)
	}
	if st, err := os.Stat(s.Path()); err != nil || st.Mode().Perm() != inventory.FileMode {
		t.Fatalf("清单权限 %v, %v", st, err)
	}
}

// TestNesting：目录会连同内容一起删，所以目录里的项不能比目录留得更久。
func TestNesting(t *testing.T) {
	s := newStore(t)
	if err := s.Register(item(inventory.KindDir, "/var/lib/cilium", inventory.CNI)); err != nil {
		t.Fatal(err)
	}
	if err := s.Register(item(inventory.KindFile, "/var/lib/cilium/x.conf", inventory.PreflightFix)); !errors.Is(err, inventory.ErrNestingConflict) {
		t.Fatalf("重入时要删的目录里不能有要保留的项：%v", err)
	}
	if err := s.Register(item(inventory.KindFile, "/var/lib/cilium/y", inventory.CNI)); err != nil {
		t.Fatalf("同类别的项可以在里面：%v", err)
	}
	// 后登记的目录把已登记的、留得更久的项包进去，同样拒绝。
	if err := s.Register(item(inventory.KindFile, "/opt/matrspace/fix.conf", inventory.PreflightFix)); err != nil {
		t.Fatal(err)
	}
	if err := s.Register(item(inventory.KindDir, "/opt/matrspace", inventory.NodeConfig)); !errors.Is(err, inventory.ErrNestingConflict) {
		t.Fatalf("目录不能包住留得更久的项：%v", err)
	}
	// agent 的数据目录（都保留）里可以有已落盘的制品（回收时删）。
	if err := s.Register(
		item(inventory.KindDir, "/var/lib/matr-hostagent", inventory.Agent),
		item(inventory.KindDir, "/var/lib/matr-hostagent/artifacts/abc", inventory.StagedArtifact),
	); err != nil {
		t.Fatal(err)
	}
	// 前缀相同而不在目录之下的路径不算嵌套。
	if err := s.Register(item(inventory.KindFile, "/var/lib/ciliumx/keep", inventory.PreflightFix)); err != nil {
		t.Fatalf("/var/lib/ciliumx 不在 /var/lib/cilium 之下：%v", err)
	}
}

func TestManagedPath(t *testing.T) {
	m := &inventory.Manifest{Version: inventory.CurrentVersion, Items: []inventory.Item{
		item(inventory.KindFile, "/etc/kubernetes/manifests/kube-vip.yaml", inventory.NodeConfig),
		item(inventory.KindDir, "/var/lib/cilium", inventory.CNI),
		item(inventory.KindDir, "/var/lib/matr-hostagent", inventory.Agent),
		item(inventory.KindDir, "/var/lib/matr-hostagent/artifacts/abc", inventory.StagedArtifact),
		item(inventory.KindNetIface, "cilium_*", inventory.CNI),
	}}
	enc, err := inventory.Encode(sorted(t, m))
	if err != nil {
		t.Fatal(err)
	}
	m, err = inventory.Decode(enc)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path, want string
	}{
		{"/etc/kubernetes/manifests/kube-vip.yaml", "/etc/kubernetes/manifests/kube-vip.yaml"},
		{"/etc/kubernetes/manifests/etcd.yaml", ""},
		{"/var/lib/cilium", "/var/lib/cilium"},
		{"/var/lib/cilium/bpf/x", "/var/lib/cilium"},
		{"/var/lib/ciliumx", ""},
		{"/var/lib/matr-hostagent/artifacts/abc/bin/kubelet", "/var/lib/matr-hostagent/artifacts/abc"},
		{"/var/lib/matr-hostagent/state.json", "/var/lib/matr-hostagent"},
		{"cilium_host", ""},
		{"/var/lib/cilium/../x", ""},
	} {
		got, ok := m.ManagedPath(tc.path)
		if (tc.want == "") == ok || got.Path != tc.want {
			t.Errorf("ManagedPath(%q) = %q, %v，应为 %q", tc.path, got.Path, ok, tc.want)
		}
	}
}

func sorted(t *testing.T, m *inventory.Manifest) *inventory.Manifest {
	t.Helper()
	s := inventory.NewStore(filepath.Join(t.TempDir(), inventory.FileName))
	if err := s.Create(); err != nil {
		t.Fatal(err)
	}
	if err := s.Register(m.Items...); err != nil {
		t.Fatal(err)
	}
	out, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestFailsClosed：清单缺失或损坏时登记与读取都失败，不从空清单重新开始；被改过的清单不能让清理
// 去删系统目录。
func TestFailsClosed(t *testing.T) {
	missing := inventory.NewStore(filepath.Join(t.TempDir(), inventory.FileName))
	if _, err := missing.Load(); !errors.Is(err, inventory.ErrNotFound) || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("缺失时 Load 应报 ErrNotFound：%v", err)
	}
	if err := missing.Register(item(inventory.KindPackage, "chrony", inventory.OSPackage)); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("缺失时 Register 应报 ErrNotFound：%v", err)
	}
	if _, err := os.Stat(missing.Path()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("Register 不应创建清单")
	}

	for _, tc := range []struct {
		name string
		data string
		mode fs.FileMode
	}{
		{"语法错误", `{"version":1,"items":[`, 0o600},
		{"未知字段", `{"version":1,"items":[],"x":1}`, 0o600},
		{"版本不符", `{"version":2,"items":[]}`, 0o600},
		{"尾随内容", `{"version":1,"items":[]} {}`, 0o600},
		{"登记了根目录", `{"version":1,"items":[{"kind":"Dir","path":"/","category":"CNI","op":"Reset#1"}]}`, 0o600},
		{"登记了 agent 的身份目录", `{"version":1,"items":[{"kind":"Dir","path":"/var/lib/matr-hostagent/id","category":"NodeConfig","op":"Reset#1"}]}`, 0o600},
		{"未排序", `{"version":1,"items":[{"kind":"Package","path":"b","category":"OSPackage","op":"R#1"},{"kind":"Package","path":"a","category":"OSPackage","op":"R#1"}]}`, 0o600},
		{"重复", `{"version":1,"items":[{"kind":"Package","path":"a","category":"OSPackage","op":"R#1"},{"kind":"Package","path":"a","category":"OSPackage","op":"R#2"}]}`, 0o600},
		{"嵌套去留冲突", `{"version":1,"items":[{"kind":"Dir","path":"/opt/m","category":"CNI","op":"R#1"},{"kind":"File","path":"/opt/m/f","category":"PreflightFix","op":"R#1"}]}`, 0o600},
		{"其他用户可写", `{"version":1,"items":[]}`, 0o606},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := inventory.NewStore(filepath.Join(t.TempDir(), inventory.FileName))
			if err := os.WriteFile(s.Path(), []byte(tc.data), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(s.Path(), tc.mode); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Load(); !errors.Is(err, inventory.ErrCorrupt) {
				t.Fatalf("Load 应报 ErrCorrupt：%v", err)
			}
			if err := s.Register(item(inventory.KindPackage, "chrony", inventory.OSPackage)); !errors.Is(err, inventory.ErrCorrupt) {
				t.Fatalf("Register 应报 ErrCorrupt：%v", err)
			}
			if after, _ := os.ReadFile(s.Path()); string(after) != tc.data {
				t.Fatal("损坏的清单被改写了")
			}
			if err := s.Create(); !errors.Is(err, inventory.ErrExists) {
				t.Fatalf("损坏的清单也不能被 Create 覆盖：%v", err)
			}
		})
	}
}

// TestRegisterCrashPoints：登记写到任何一步崩溃，之后读到的是登记前或登记后的清单之一。
func TestRegisterCrashPoints(t *testing.T) {
	for _, step := range atomicfile.Steps {
		t.Run(string(step), func(t *testing.T) {
			s := newStore(t)
			first := item(inventory.KindPackage, "chrony", inventory.OSPackage)
			if err := s.Register(first); err != nil {
				t.Fatal(err)
			}
			restore := atomicfile.SetHookForTesting(func(p string, got atomicfile.Step) error {
				if p == s.Path() && got == step {
					return errors.New("crash")
				}
				return nil
			})
			err := s.Register(item(inventory.KindPackage, "iptables", inventory.OSPackage))
			restore()
			if err == nil {
				t.Fatal("注入的崩溃没有生效")
			}
			m, err := s.Load()
			if err != nil {
				t.Fatalf("崩溃之后清单应可读：%v", err)
			}
			want := 1
			if step == atomicfile.StepSyncDir {
				want = 2
			}
			if len(m.Items) != want {
				t.Fatalf("%d 项，应为 %d", len(m.Items), want)
			}
		})
	}
}

// FuzzDecode：任意输入不 panic；解得出的清单满足全部规则，编码再解码不变，且没有一项是系统目录。
func FuzzDecode(f *testing.F) {
	f.Add([]byte(`{"version":1,"items":[]}`))
	f.Add([]byte(`{"version":1,"items":[{"kind":"Dir","path":"/var/lib/cilium","category":"CNI","op":"Bootstrap#2"},{"kind":"NetIface","path":"cilium_*","category":"CNI","op":"Bootstrap#2"}]}`))
	f.Add([]byte(`{"version":1,"items":[{"kind":"Dir","path":"/","category":"CNI","op":"Reset#1"}]}`))
	f.Add([]byte(`{"version":1,"items":[{"kind":"File","path":"/etc/../x","category":"CNI","op":"A#1"}]}`))
	f.Add([]byte(`null`))
	f.Fuzz(func(t *testing.T, data []byte) {
		m, err := inventory.Decode(data)
		if err != nil {
			if !errors.Is(err, inventory.ErrCorrupt) {
				t.Fatalf("解码失败应报 ErrCorrupt：%v", err)
			}
			return
		}
		for _, it := range m.Items {
			if it.Kind.IsPath() && (it.Path == "/" || strings.Count(it.Path, "/") < 2 || filepath.Clean(it.Path) != it.Path) {
				t.Fatalf("解出了不该登记的路径：%+v", it)
			}
		}
		enc, err := inventory.Encode(m)
		if err != nil {
			t.Fatal(err)
		}
		again, err := inventory.Decode(enc)
		if err != nil || !reflect.DeepEqual(m, again) {
			t.Fatalf("编码再解码不一致：%v", err)
		}
	})
}
