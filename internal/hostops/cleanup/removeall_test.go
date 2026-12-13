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

package cleanup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// fakeMountAt 让 mountIdentityOf 把主机树里的目录 dirs 报告成别的挂载（删目录树读挂载表之后才出现的
// 挂载点）。开发机上造不出真的挂载，按 inode 认出这几个目录。
func fakeMountAt(t *testing.T, h *fakeHost, dirs ...string) {
	t.Helper()
	inodes := map[uint64]bool{}
	for _, d := range dirs {
		var st unix.Stat_t
		if err := unix.Lstat(filepath.Join(h.root, d), &st); err != nil {
			t.Fatal(err)
		}
		inodes[st.Ino] = true
	}
	orig := mountIdentityOf
	mountIdentityOf = func(fd int) (mountID, error) {
		id, err := orig(fd)
		var st unix.Stat_t
		if err == nil {
			err = unix.Fstat(fd, &st)
		}
		if err == nil && inodes[st.Ino] {
			id.dev++
			id.mnt++
		}
		return id, err
	}
	t.Cleanup(func() { mountIdentityOf = orig })
}

// TestRemoveAllSameFS：删整棵树，符号链接只删链接本身（指向树外的目录与文件不受影响）。
func TestRemoveAllSameFS(t *testing.T) {
	h := newFakeHost(t)
	h.write("/outside/dir/keep", "k\n")
	h.write("/outside/file", "f\n")
	h.write("/tree/a/b/c/file", "x\n")
	h.write("/tree/.hidden", "x\n")
	h.mkdir("/tree/empty")
	h.symlink("../../outside/dir", "/tree/a/link-dir")
	h.symlink("../outside/file", "/tree/link-file")
	h.symlink("missing", "/tree/dangling")

	root, err := dirMount(filepath.Join(h.root, "/tree"))
	if err != nil {
		t.Fatal(err)
	}
	if err := removeAllSameFS(filepath.Join(h.root, "/tree"), "/tree", root); err != nil {
		t.Fatal(err)
	}
	if h.exists("/tree") {
		t.Error("/tree survived")
	}
	if h.read("/outside/dir/keep") != "k\n" || h.read("/outside/file") != "f\n" {
		t.Error("removal followed a symbolic link")
	}
	// 不存在的树不算错。
	if err := removeAllSameFS(filepath.Join(h.root, "/tree"), "/tree", root); err != nil {
		t.Errorf("second removal: %v", err)
	}
}

// TestRemoveAllSameFSStopsAtOtherMount：读挂载表之后才出现的挂载点不进去、不删，报错；树里别的东西照样删。
func TestRemoveAllSameFSStopsAtOtherMount(t *testing.T) {
	h := newFakeHost(t)
	h.write("/var/lib/kubelet/pods/uid-2/volumes/kubernetes.io~csi/pvc-1/mount/tenant.db", "tenant data\n")
	h.write("/var/lib/kubelet/pods/uid-2/etc-hosts", "x\n")
	h.write("/var/lib/kubelet/config.yaml", "x\n")
	fakeMountAt(t, h, "/var/lib/kubelet/pods/uid-2/volumes/kubernetes.io~csi/pvc-1/mount")

	root, err := dirMount(filepath.Join(h.root, kubeletDir))
	if err != nil {
		t.Fatal(err)
	}
	err = removeAllSameFS(filepath.Join(h.root, kubeletDir), kubeletDir, root)
	if err == nil || !strings.Contains(err.Error(), "/var/lib/kubelet/pods/uid-2/volumes/kubernetes.io~csi/pvc-1/mount is on another mount") {
		t.Fatalf("err = %v", err)
	}
	if h.read("/var/lib/kubelet/pods/uid-2/volumes/kubernetes.io~csi/pvc-1/mount/tenant.db") != "tenant data\n" {
		t.Error("removal entered a mount that appeared after the mount table was read")
	}
	if h.exists("/var/lib/kubelet/config.yaml") || h.exists("/var/lib/kubelet/pods/uid-2/etc-hosts") {
		t.Error("the rest of the tree was kept")
	}
}

// TestRemoverStopsAtOtherMount：逐项往下删（keepRoot，或下面有保留的子树）时同样不进到别的挂载里，
// 别的挂载里的文件也不删。
func TestRemoverStopsAtOtherMount(t *testing.T) {
	h := newFakeHost(t)
	h.write("/data/vol1/pv-a/data.db", "x\n")
	h.write("/data/vol1/pv-b/new-mount/tenant.db", "tenant data\n")
	h.write("/data/vol1/late-mount/top.db", "tenant data\n")
	h.write("/data/vol1/kept/k", "k\n")
	fakeMountAt(t, h, "/data/vol1/pv-b/new-mount", "/data/vol1/late-mount")

	rm := remover{fs: newHostFS(h.root), skip: []string{"/data/vol1/kept"}}
	err := rm.removeAll("/data/vol1", true)
	for _, p := range []string{"/data/vol1/pv-b/new-mount", "/data/vol1/late-mount"} {
		if err == nil || !strings.Contains(err.Error(), p+" is on another mount") {
			t.Errorf("err = %v; want it to name %s", err, p)
		}
	}
	for _, p := range []string{"/data/vol1/pv-b/new-mount/tenant.db", "/data/vol1/late-mount/top.db", "/data/vol1/kept/k"} {
		if !h.exists(p) {
			t.Errorf("%s removed", p)
		}
	}
	if h.exists("/data/vol1/pv-a") || !h.exists("/data/vol1") {
		t.Error("keepRoot must empty the directory and keep it")
	}
}

// TestMountIdentity：同一个文件系统里的两个目录在同一个挂载里（Linux 上经 statx 读挂载 ID）。
func TestMountIdentity(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"a", "b"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	a, err := dirMount(filepath.Join(dir, "a"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := dirMount(filepath.Join(dir, "b"))
	if err != nil {
		t.Fatal(err)
	}
	if !a.same(b) {
		t.Errorf("%+v and %+v are not the same mount", a, b)
	}
	t.Logf("mount identity %+v", a)
	if _, err := dirMount(filepath.Join(dir, "missing")); err == nil {
		t.Error("dirMount of a missing directory succeeded")
	}
	if err := os.Symlink("a", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := dirMount(filepath.Join(dir, "link")); err == nil {
		t.Error("dirMount followed a symbolic link")
	}
}

func TestMountIDSame(t *testing.T) {
	for _, tc := range []struct {
		a, b mountID
		want bool
	}{
		{mountID{dev: 1}, mountID{dev: 1}, true},
		{mountID{dev: 1}, mountID{dev: 2}, false},
		// 同一文件系统的绑定挂载：设备号相同，挂载 ID 不同。
		{mountID{dev: 1, mnt: 30, hasMnt: true}, mountID{dev: 1, mnt: 31, hasMnt: true}, false},
		// btrfs 的子卷：设备号不同，挂载相同。
		{mountID{dev: 1, mnt: 30, hasMnt: true}, mountID{dev: 2, mnt: 30, hasMnt: true}, true},
		// 一边读不到挂载 ID 时只比设备号。
		{mountID{dev: 1, mnt: 30, hasMnt: true}, mountID{dev: 1}, true},
		{mountID{dev: 1, mnt: 30, hasMnt: true}, mountID{dev: 2}, false},
	} {
		if got := tc.a.same(tc.b); got != tc.want {
			t.Errorf("%+v.same(%+v) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}
