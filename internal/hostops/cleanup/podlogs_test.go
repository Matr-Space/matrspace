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
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"matrspace.com/matrspace/internal/hostagent/inventory"
)

// kubelet 的 Pod 日志（RFC 0004 §11.2 “kubelet 的 Pod 目录”；检查点 1 的 S17）。原来 Reset 不删
// /var/log/pods 与 /var/log/containers 里 kubelet 的链接，残留扫描也不看，前一个租户写到标准输出的东西在
// 回收之后留在主机上，下一个认领这台主机的集群用挂 /var/log 的特权 Pod 就能读到。

// assertPodLogsRemoved：/var/log/pods 里空了（目录本身留下），kubelet 的链接删掉，/var/log/containers 里
// 别人的链接原样留下。
func assertPodLogsRemoved(t *testing.T, h *fakeHost) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(h.root, podLogDir))
	if err != nil {
		t.Errorf("%s: %v; the directory itself must stay", podLogDir, err)
	}
	for _, e := range entries {
		t.Errorf("%s/%s survived Reset", podLogDir, e.Name())
	}
	for l := range kubeletLogLinks {
		if h.exists(l) {
			t.Errorf("kubelet's log link %s survived Reset", l)
		}
	}
	for l, target := range foreignLogLinks {
		if got, err := os.Readlink(filepath.Join(h.root, l)); err != nil || got != target {
			t.Errorf("foreign link %s = %q, %v; want it kept pointing at %q", l, got, err, target)
		}
	}
}

// TestBuildPlanCoversPodLogs 由检查点 1 的验证用例移植：没有任何登记项的计划（两种语义）同样删 kubelet 的
// Pod 日志。这两处登记不进安装清单（/var/log 是系统目录，KubeletData 只能登记在 /var/lib/kubelet 下），
// 所以是计划里固定的名字；哪天安装清单接受了它们，要重新决定是改成按登记项删，还是留着固定的名字。
func TestBuildPlanCoversPodLogs(t *testing.T) {
	for _, sem := range []Semantics{Reentry, Reclaim} {
		p := mustPlan(t, Options{Semantics: sem, Manifest: &inventory.Manifest{Version: inventory.CurrentVersion, Items: []inventory.Item{}}})
		if p.PodLogDir != "/var/log/pods" || p.ContainerLogDir != "/var/log/containers" {
			t.Errorf("%s: PodLogDir %q, ContainerLogDir %q", sem, p.PodLogDir, p.ContainerLogDir)
		}
		b, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), `"podLogDir":"/var/log/pods"`) || !strings.Contains(string(b), `"containerLogDir":"/var/log/containers"`) {
			t.Errorf("%s: plan %s", sem, b)
		}
	}
	for _, path := range []string{"/var/log/pods", "/var/log/containers"} {
		for _, cat := range []inventory.Category{inventory.KubeletData, inventory.KubeadmGenerated, inventory.NodeConfig, inventory.CNI} {
			m := &inventory.Manifest{Version: inventory.CurrentVersion, Items: []inventory.Item{{Kind: inventory.KindDir, Path: path, Category: cat, Op: "Bootstrap#1"}}}
			if err := m.Validate(); err == nil {
				t.Errorf("the install manifest accepts %s as %s; revisit the fixed pod-log names in BuildPlan", path, cat)
			}
		}
	}
}

// TestRunPodLogsForeignMount：/var/log/pods 里出现别的挂载点时不卸载、不删进去；PodLogs 一步失败，残留
// 扫描报告这个挂载点，别的日志照样删掉。
func TestRunPodLogsForeignMount(t *testing.T) {
	h := ciliumNode(t)
	mp := "/var/log/pods/archive"
	h.mounts = append(h.mounts, Mount{Point: mp, FSType: "nfs4"})
	h.write(mp+"/keep.log", "not ours\n")
	rep, _ := runPlan(t, h, mustPlan(t, nodeOptions(t, Reentry)))
	if !errors.Is(rep.Err(), ErrStepFailed) || !errors.Is(rep.Err(), ErrResidue) {
		t.Fatalf("Err = %v", rep.Err())
	}
	if !h.exists(mp+"/keep.log") || !slices.Contains(h.mountPoints(), mp) {
		t.Error("cleanup entered or unmounted a foreign mount under /var/log/pods")
	}
	if h.exists("/var/log/pods/team-a_secret-app-7d9f_uid-b") {
		t.Error("the rest of /var/log/pods was kept")
	}
	if !slices.Contains(rep.Residue, Finding{Check: "pod-log", Name: mp}) {
		t.Errorf("residue = %v", rep.Residue)
	}
	for _, s := range rep.Steps {
		if s.Step == StepPodLogs && !strings.Contains(s.Error, mp+" is a mount point inside /var/log/pods") {
			t.Errorf("PodLogs error = %q", s.Error)
		}
	}
}

// TestRunPodLogDirIsSymlink：/var/log/pods 是指向别处的符号链接时不跟随（日志可能就在那里，但链接可能指向
// 任何地方），不删链接与它指向的东西；PodLogs 一步失败，残留扫描把它本身报为残留。kubelet 的链接照样删。
func TestRunPodLogDirIsSymlink(t *testing.T) {
	h := ciliumNode(t)
	if err := removeHostPath(h, podLogDir); err != nil {
		t.Fatal(err)
	}
	h.write("/srv/podlogs/team-a_secret-app-7d9f_uid-b/app/0.log", "password=hunter2\n")
	h.symlink("../../srv/podlogs", podLogDir)
	rep, _ := runPlan(t, h, mustPlan(t, nodeOptions(t, Reclaim)))
	if !errors.Is(rep.Err(), ErrStepFailed) || !errors.Is(rep.Err(), ErrResidue) {
		t.Fatalf("Err = %v", rep.Err())
	}
	if !h.exists("/srv/podlogs/team-a_secret-app-7d9f_uid-b/app/0.log") {
		t.Error("cleanup followed the symbolic link")
	}
	if fi, err := os.Lstat(filepath.Join(h.root, podLogDir)); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the symbolic link itself was changed: %v, %v", fi, err)
	}
	if !slices.Contains(rep.Residue, Finding{Check: "pod-log", Name: podLogDir}) {
		t.Errorf("residue = %v", rep.Residue)
	}
	for l := range kubeletLogLinks {
		if h.exists(l) {
			t.Errorf("%s survived", l)
		}
	}
	for _, s := range rep.Steps {
		if s.Step == StepPodLogs && !strings.Contains(s.Error, "/var/log/pods is not a directory (symbolic links are not followed)") {
			t.Errorf("PodLogs error = %q", s.Error)
		}
	}
}

// TestRunContainerLogDirIsSymlink：/var/log/containers 是指向别处的符号链接时不跟随，也就核对不了：PodLogs
// 一步失败，残留扫描报告核对不了；/var/log/pods 里的日志照样删掉，链接指向的地方原样留下。
func TestRunContainerLogDirIsSymlink(t *testing.T) {
	h := ciliumNode(t)
	if err := removeHostPath(h, containerLogDir); err != nil {
		t.Fatal(err)
	}
	h.write("/srv/links/site.log", "not ours\n")
	h.symlink("../../srv/links", containerLogDir)
	rep, _ := runPlan(t, h, mustPlan(t, nodeOptions(t, Reentry)))
	if !errors.Is(rep.Err(), ErrStepFailed) || !errors.Is(rep.Err(), ErrResidue) {
		t.Fatalf("Err = %v", rep.Err())
	}
	if !h.exists("/srv/links/site.log") {
		t.Error("cleanup followed the symbolic link")
	}
	if h.exists("/var/log/pods/team-a_secret-app-7d9f_uid-b") {
		t.Error("the pod logs were kept")
	}
	if !slices.ContainsFunc(rep.Residue, func(f Finding) bool {
		return f.Check == "probe" && strings.Contains(f.Name, "/var/log/containers is not a directory")
	}) {
		t.Errorf("residue = %v", rep.Residue)
	}
}

// TestRunPodLogsVarLogElsewhere：/var/log 是指向别的盘的符号链接时（有的主机这样搬日志），日志在解析后的
// 位置照样删掉；kubelet 的链接写的是 /var/log/pods/…，相对的链接按解析后的目录核对，两种都认。
func TestRunPodLogsVarLogElsewhere(t *testing.T) {
	h := ciliumNode(t)
	if err := os.Rename(filepath.Join(h.root, "var/log"), filepath.Join(h.root, "data/log")); err != nil {
		t.Fatal(err)
	}
	h.symlink("../data/log", "/var/log")
	rep, changes := runPlan(t, h, mustPlan(t, nodeOptions(t, Reclaim)))
	if err := rep.Err(); err != nil {
		t.Fatalf("Err = %v\nsteps: %+v", err, rep.Steps)
	}
	assertPodLogsRemoved(t, h)
	if got := h.read("/var/log/syslog"); got != "system log\n" {
		t.Errorf("/var/log/syslog = %q", got)
	}
	if !hasChange(changes, EventFileDelete, "", "/data/log/containers/relative_team-a_app-89ab.log") {
		t.Errorf("changes = %+v", changes)
	}
}

// TestRunPodLogsInsideKeptLocation：/var/log 是指向声明的本地卷里的符号链接（/var/log → /data/vol1/log）
// 时，解析后的两个日志目录都落在保留的位置里。保留的位置从不删，RFC 又要求删 Pod 日志：PodLogs 一步
// 一项都不删、报失败，残留扫描不能报干净。原来 remover 与 leftovers 对在保留子树里的树根默默返回，
// 重入时这一步报成功、扫描报干净，日志全留着（失败放行）；/var/log/containers 里 kubelet 的链接反倒被
// 逐个删掉，删进了本地卷。回收时 LocalVolumes 随后把整个本地卷清掉，日志不在了，但这一步照样报失败：
// 主机的布局要人看过。
func TestRunPodLogsInsideKeptLocation(t *testing.T) {
	const logDir = testLocalVol + "/log"
	for _, sem := range []Semantics{Reentry, Reclaim} {
		t.Run(string(sem), func(t *testing.T) {
			h := ciliumNode(t)
			if err := os.Rename(filepath.Join(h.root, "var/log"), filepath.Join(h.root, logDir)); err != nil {
				t.Fatal(err)
			}
			h.symlink("../data/vol1/log", "/var/log")
			rep, _ := runPlan(t, h, mustPlan(t, nodeOptions(t, sem)))
			if !errors.Is(rep.Err(), ErrStepFailed) {
				t.Fatalf("Err = %v; want a failed step", rep.Err())
			}
			var stepErr string
			for _, s := range rep.Steps {
				if s.Step == StepPodLogs {
					stepErr = s.Error
				}
			}
			for _, want := range []string{
				podLogDir + " resolves to " + logDir + "/pods inside a kept location; not removed",
				containerLogDir + " resolves to " + logDir + "/containers inside a kept location",
			} {
				if !strings.Contains(stepErr, want) {
					t.Errorf("PodLogs error = %q; want it to contain %q", stepErr, want)
				}
			}
			if sem == Reclaim {
				// 本地卷连同里面的日志由 LocalVolumes 清空；扫描时 /var/log 已是悬空的链接，没有日志可报。
				for _, p := range podLogFiles {
					if h.exists(p) {
						t.Errorf("%s survived the local volume wipe", p)
					}
				}
				if slices.ContainsFunc(rep.Residue, func(f Finding) bool { return f.Check == "pod-log" }) {
					t.Errorf("residue = %v; nothing is left after the wipe", rep.Residue)
				}
				return
			}
			if !errors.Is(rep.Err(), ErrResidue) {
				t.Fatalf("Err = %v; the scan reported the kept pod logs as clean", rep.Err())
			}
			// 重入：本地卷不动，日志与 kubelet 的链接都在保留的位置里，一样都不删。
			for _, p := range podLogFiles {
				if got := h.read(p); got != "password=hunter2\n" {
					t.Errorf("%s = %q; nothing inside a kept location may be removed", p, got)
				}
			}
			for l, target := range kubeletLogLinks {
				if got, err := os.Readlink(filepath.Join(h.root, l)); err != nil || got != target {
					t.Errorf("kubelet link %s = %q, %v; links inside a kept location must not be removed", l, got, err)
				}
			}
			if got := h.read(testLocalVol + "/pv-a/data.db"); got != "precious\n" {
				t.Errorf("local volume data = %q", got)
			}
			if !slices.Contains(rep.Residue, Finding{Check: "pod-log", Name: logDir + "/pods"}) {
				t.Errorf("residue = %v; want the kept pod log directory reported", rep.Residue)
			}
			if !slices.ContainsFunc(rep.Residue, func(f Finding) bool {
				return f.Check == "probe" && strings.Contains(f.Name, containerLogDir+" resolves to "+logDir+"/containers inside a kept location")
			}) {
				t.Errorf("residue = %v; want the kept container log directory reported as unverifiable", rep.Residue)
			}
		})
	}
}

// TestJudgePodLogs：/var/log/pods 里剩下的与 kubelet 剩下的链接都判为残留，两种语义都判。
func TestJudgePodLogs(t *testing.T) {
	s := &Snapshot{Paths: []PathResidue{
		{Check: "pod-log", Path: "/var/log/pods/team-a_secret-app-7d9f_uid-b"},
		{Check: "pod-log", Path: "/var/log/containers/secret-app-7d9f_team-a_app-0123abcd.log"},
	}}
	for _, sem := range []Semantics{Reentry, Reclaim} {
		got := Judge(mustPlan(t, nodeOptions(t, sem)), s)
		want := []Finding{
			{"pod-log", "/var/log/pods/team-a_secret-app-7d9f_uid-b"},
			{"pod-log", "/var/log/containers/secret-app-7d9f_team-a_app-0123abcd.log"},
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: Judge = %v, want %v", sem, got, want)
		}
	}
}
