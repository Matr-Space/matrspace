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

package preflight

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// hubSideIDs 是 RFC 0004 §6.2 里要看别的主机才能判定、在 hub 侧由 provider 判定的项（决定 L-14；
// lifecycle §8.4.4）。I-01 与 N-05 两边都有：主机本地判非空、格式与一致，hub 侧判唯一。
var hubSideIDs = []string{"N-08", "N-10", "I-02", "I-03", "I-04", "I-05", "T-02"}

// rfcHostLocalIDs 从 RFC 0004 §6.2 的判定表里读出全部编号，去掉 hub 侧的。
func rfcHostLocalIDs(t *testing.T) []string {
	t.Helper()
	f, err := os.Open("../../../docs/rfcs/0004-host-provider-cluster-lifecycle.md")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	row := regexp.MustCompile(`^\| ([KOSCNITDR]-[0-9]{2}) \|`)
	var ids []string
	in := false
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 1<<22)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "### 6.2 "):
			in = true
		case strings.HasPrefix(line, "### 6.3 "):
			in = false
		case in:
			if m := row.FindStringSubmatch(line); m != nil && !slices.Contains(hubSideIDs, m[1]) {
				ids = append(ids, m[1])
			}
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if len(ids) < 30 {
		t.Fatalf("只从 RFC 读到 %d 个编号：%v", len(ids), ids)
	}
	return ids
}

func TestCatalogueMatchesRFC(t *testing.T) {
	var got []string
	for _, c := range Catalog() {
		got = append(got, c.ID())
	}
	want := rfcHostLocalIDs(t)
	if !slices.Equal(got, want) {
		t.Fatalf("目录的编号与顺序应等于 RFC 0004 §6.2 的主机本地项：\n得到 %v\n期望 %v", got, want)
	}
}

func TestCatalogueProfiles(t *testing.T) {
	ids := func(p Profile) []string {
		var out []string
		for _, c := range Catalog() {
			if slices.Contains(c.Profiles(), p) {
				out = append(out, c.ID())
			}
		}
		return out
	}
	install, upgrade, cp, hub, gpu := ids(ProfileInstall), ids(ProfileUpgrade), ids(ProfileControlPlane), ids(ProfileHub), ids(ProfileGPU)
	if !slices.Equal(cp, hub) {
		t.Fatalf("Hub 档位应等同 ControlPlane：%v / %v", cp, hub)
	}
	if len(gpu) != 0 {
		t.Fatalf("GPU 档位的检查由 gpucheck 提供，目录里不应有：%v", gpu)
	}
	for _, id := range []string{"D-05", "N-09"} {
		if slices.Contains(install, id) || !slices.Contains(cp, id) {
			t.Errorf("%s 只属于控制面档位", id)
		}
	}
	for _, id := range []string{"S-03", "S-04", "N-06", "N-07"} {
		if slices.Contains(upgrade, id) || !slices.Contains(install, id) {
			t.Errorf("%s 不进 Upgrade（对着已在运行的节点会把平台自己的东西当成残留）", id)
		}
	}
	for _, id := range install {
		if !slices.Contains(cp, id) {
			t.Errorf("控制面档位应包含 Install 的全部检查，缺 %s", id)
		}
	}
	// Profiles 返回副本：改它不影响目录。
	c := Catalog()[0]
	c.Profiles()[0] = "X"
	if c.Profiles()[0] == "X" {
		t.Fatal("Profiles 应返回副本")
	}
}

func TestParseProfile(t *testing.T) {
	for _, p := range Profiles() {
		if got, err := ParseProfile(string(p)); err != nil || got != p {
			t.Errorf("%s：%v", p, err)
		}
	}
	for _, bad := range []string{"", "install", "Worker"} {
		if _, err := ParseProfile(bad); err == nil {
			t.Errorf("%q 应当报错", bad)
		}
	}
}

// 一台合格的主机：每项都是 Pass 或 Skipped，且 Skipped 只出现在缺输入的几项上。
func TestHealthyHostPasses(t *testing.T) {
	for _, p := range []Profile{ProfileInstall, ProfileControlPlane} {
		t.Run(string(p), func(t *testing.T) {
			f := newFixture()
			res, err := Run(context.Background(), f.env, p)
			if err != nil {
				t.Fatal(err)
			}
			allowedSkips := map[string]bool{"K-03": true, "K-06": true, "O-02": true, "C-02": true, "S-02": true, "N-07": true,
				"N-09": true, "T-01": true}
			for _, r := range res {
				if r.Status == StatusPass || (r.Status == StatusSkipped && allowedSkips[r.ID]) {
					continue
				}
				t.Errorf("%s：%s %s", r.ID, r.Status, r.Reason)
			}
			if Blocked(res) || len(Fixes(res)) != 0 {
				t.Fatal("合格的主机不应阻断或有修复项")
			}
		})
	}
}

func TestRunNonLinuxSkipsEverything(t *testing.T) {
	res, err := Run(context.Background(), &Env{GOOS: "darwin", Arch: "arm64"}, ProfileInstall)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) == 0 {
		t.Fatal("应有结果")
	}
	for _, r := range res {
		if r.Status != StatusSkipped || code(r) != "unsupported-os" {
			t.Fatalf("%+v", r)
		}
	}
	if Blocked(res) {
		t.Fatal("不支持的系统不应阻断")
	}
}

type stubCheck struct {
	id       string
	profiles []Profile
	fn       func(*Env) Result
}

func (s stubCheck) ID() string                           { return s.id }
func (s stubCheck) Profiles() []Profile                  { return s.profiles }
func (s stubCheck) Run(_ context.Context, e *Env) Result { return s.fn(e) }
func linuxEnv() *Env                                     { return &Env{GOOS: "linux", FS: healthyFS(), Exec: healthyRunner()} }
func passCheck(id string, profiles ...Profile) stubCheck {
	return stubCheck{id, profiles, func(*Env) Result { return Result{Status: StatusPass} }}
}

func TestRunChecksContract(t *testing.T) {
	ctx := context.Background()
	// 另加档位：GPU 检查与基本档位的检查一起跑，基本档位给检查看。
	var seen Profile
	checks := []Check{
		passCheck("K-01", ProfileInstall),
		stubCheck{"G-01", []Profile{ProfileGPU}, func(e *Env) Result { seen = e.Profile; return Result{Status: StatusWarn, Reason: "x: y"} }},
		passCheck("D-05", ProfileControlPlane),
	}
	res, err := RunChecks(ctx, linuxEnv(), checks, ProfileInstall, ProfileGPU)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 || res[0].ID != "K-01" || res[1].ID != "G-01" || seen != ProfileInstall {
		t.Fatalf("%+v（档位 %s）", res, seen)
	}
	// 只跑 GPU 档位。
	if res, _ := RunChecks(ctx, linuxEnv(), checks, ProfileGPU); len(res) != 1 || res[0].ID != "G-01" {
		t.Fatalf("%+v", res)
	}

	// 不合法的输入。
	if _, err := RunChecks(ctx, nil, checks, ProfileInstall); err == nil {
		t.Error("nil Env 应当报错")
	}
	if _, err := RunChecks(ctx, linuxEnv(), checks, "Worker"); err == nil {
		t.Error("未知档位应当报错")
	}
	if _, err := RunChecks(ctx, linuxEnv(), checks, ProfileInstall, "gpu"); err == nil {
		t.Error("未知的另加档位应当报错")
	}
	// 基本档位决定阈值：控制面一类的档位另加在 Install 上会按工作节点的阈值跑控制面的检查，Upgrade 加它们
	// 会带进只对新装主机的检查，都拒绝。
	for _, base := range []Profile{ProfileInstall, ProfileUpgrade} {
		for _, extra := range []Profile{ProfileInstall, ProfileUpgrade, ProfileControlPlane, ProfileHub} {
			if _, err := RunChecks(ctx, linuxEnv(), checks, base, extra); err == nil {
				t.Errorf("%s 加 %s 应当报错", base, extra)
			}
		}
	}
	if _, err := RunChecks(ctx, linuxEnv(), []Check{passCheck("K-01", ProfileInstall), passCheck("K-01", ProfileInstall)}, ProfileInstall); err == nil {
		t.Error("重复编号应当报错")
	}
	if _, err := RunChecks(ctx, linuxEnv(), []Check{nil}, ProfileInstall); err == nil {
		t.Error("nil 检查应当报错")
	}
}

func TestRunChecksNormalizes(t *testing.T) {
	long := strings.Repeat("é", 300)
	checks := []Check{
		stubCheck{"A-01", []Profile{ProfileInstall}, func(*Env) Result { return Result{ID: "other", Status: StatusFixable, Reason: "c: " + long} }},
		stubCheck{"A-02", []Profile{ProfileInstall}, func(*Env) Result { return Result{Status: "Fail"} }},
		stubCheck{"A-03", []Profile{ProfileInstall}, func(*Env) Result { panic("boom") }},
		stubCheck{"A-04", []Profile{ProfileInstall}, func(*Env) Result {
			return Result{Status: StatusPass, Fix: "A-04", Reason: "c: line1\nline2\x00\xff"}
		}},
	}
	res, err := RunChecks(context.Background(), linuxEnv(), checks, ProfileInstall)
	if err != nil {
		t.Fatal(err)
	}
	if r := res[0]; r.ID != "A-01" || r.Fix != "A-01" || len(r.Reason) > MaxReasonBytes || !utf8.ValidString(r.Reason) || !strings.HasSuffix(r.Reason, "…") {
		t.Errorf("编号、修复编号或截断不对：%q（%d 字节）", r.Reason, len(r.Reason))
	}
	if r := res[1]; r.Status != StatusError || code(r) != "internal" {
		t.Errorf("未知处置应记为 Error：%+v", r)
	}
	if r := res[2]; r.Status != StatusError || !strings.Contains(r.Reason, "panicked") {
		t.Errorf("panic 应记为 Error：%+v", r)
	}
	if r := res[3]; r.Fix != "" || r.Reason != "c: line1 line2?" {
		t.Errorf("非 Fixable 不带修复编号，原因去掉控制字符：%+v", r)
	}
	if !Blocked(res) {
		t.Error("有 Error 时应阻断")
	}
}

// 细节里带着主机上别人起的名字：控制序列去掉、无效 UTF-8 换掉、超长截断，换行保留；Print 缩进续行。
func TestDetailsAreSanitized(t *testing.T) {
	evil := "evil\x1b]0;owned\x07\x1b[2J.service\r\nnext\u009b31m.service\xff"
	checks := []Check{stubCheck{"S-06", []Profile{ProfileInstall}, func(*Env) Result {
		return Result{Status: StatusWarn, Reason: "persistence-diff: x", Details: map[string]string{
			"units": evil, "big": strings.Repeat("m ", 5000), "k\x1bey": "v",
		}}
	}}}
	res, err := RunChecks(context.Background(), linuxEnv(), checks, ProfileInstall)
	if err != nil {
		t.Fatal(err)
	}
	d := res[0].Details
	if got, want := d["units"], "evil]0;owned[2J.service\nnext31m.service?"; got != want {
		t.Errorf("units = %q，要 %q", got, want)
	}
	if len(d["big"]) > MaxDetailBytes || !strings.HasSuffix(d["big"], "…") {
		t.Errorf("超长的细节没截断：%d 字节", len(d["big"]))
	}
	if _, ok := d["key"]; !ok {
		t.Errorf("键里的控制字符没去掉：%v", slices.Collect(maps.Keys(d)))
	}
	var buf bytes.Buffer
	if err := Print(&buf, res); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if strings.ContainsAny(out, "\x1b\r\x07") || strings.Contains(out, "\u009b") {
		t.Fatalf("输出里还有控制字符：%q", out)
	}
	if !strings.Contains(out, "    units: evil]0;owned[2J.service\n      next31m.service?\n") {
		t.Fatalf("续行没有缩进：%q", out)
	}
}

func TestRunChecksCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ran := 0
	checks := []Check{
		stubCheck{"A-01", []Profile{ProfileInstall}, func(*Env) Result { ran++; cancel(); return Result{Status: StatusPass} }},
		stubCheck{"A-02", []Profile{ProfileInstall}, func(*Env) Result { ran++; return Result{Status: StatusPass} }},
	}
	res, err := RunChecks(ctx, linuxEnv(), checks, ProfileInstall)
	if err != nil {
		t.Fatal(err)
	}
	if ran != 1 || len(res) != 2 || res[1].Status != StatusError || code(res[1]) != "not-run" {
		t.Fatalf("取消后剩下的检查应记为 Error 而不运行：%+v", res)
	}
}

func TestMemoizeIsPerRun(t *testing.T) {
	f := newFixture()
	if _, err := Run(context.Background(), f.env, ProfileInstall); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, c := range f.run.calls {
		if c == "ip -j -4 addr show" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("一次运行里节点地址只该取一次，取了 %d 次", n)
	}
	if f.env.memo != nil {
		t.Fatal("调用方的 Env 不应被改动")
	}
}

func TestPrint(t *testing.T) {
	res := []Result{
		{ID: "K-05", Status: StatusFixable, Reason: "sysctl-not-set: x", Fix: "K-05"},
		{ID: "S-06", Status: StatusWarn, Reason: "persistence-diff: y", Details: map[string]string{"units": "a b", "modules": "m"}},
	}
	var buf bytes.Buffer
	if err := Print(&buf, res); err != nil {
		t.Fatal(err)
	}
	want := "[Fixable] K-05 sysctl-not-set: x (fix: K-05)\n[Warn] S-06 persistence-diff: y\n    modules: m\n    units: a b\n"
	if buf.String() != want {
		t.Fatalf("得到\n%s期望\n%s", buf.String(), want)
	}
	buf.Reset()
	if err := PrintJSON(&buf, nil); err != nil || strings.TrimSpace(buf.String()) != "[]" {
		t.Fatalf("空结果应输出 []：%q", buf.String())
	}
	buf.Reset()
	if err := PrintJSON(&buf, res); err != nil {
		t.Fatal(err)
	}
	var back []Result
	if err := json.Unmarshal(buf.Bytes(), &back); err != nil || back[0].Fix != "K-05" || back[1].Details["units"] != "a b" {
		t.Fatalf("JSON 往返不对：%v %+v", err, back)
	}
}

func TestTruncateUTF8(t *testing.T) {
	for _, s := range []string{"", "abc", strings.Repeat("a", 256), strings.Repeat("a", 257), strings.Repeat("中", 100)} {
		got := truncateUTF8(s, 256)
		if len(got) > 256 || !utf8.ValidString(got) {
			t.Errorf("%d 字节的输入截成 %d 字节", len(s), len(got))
		}
		if len(s) <= 256 && got != s {
			t.Errorf("不超长的不应改动")
		}
	}
}

// 1 个 CPU 的主机：以 ControlPlane 为基本档位时 R-01 拒绝；Install 加 ControlPlane 不能绕过它。
func TestControlPlaneThresholdsNeedTheBaseProfile(t *testing.T) {
	ctx := context.Background()
	f := newFixture()
	f.fs["sys/devices/system/cpu/online"] = file("0\n")
	c, _ := Lookup("R-01")
	res, err := RunChecks(ctx, f.env, []Check{c}, ProfileControlPlane)
	if err != nil || len(res) != 1 || res[0].Status != StatusReject {
		t.Fatalf("ControlPlane：%+v %v", res, err)
	}
	if _, err := RunChecks(ctx, f.env, []Check{c}, ProfileInstall, ProfileControlPlane); err == nil {
		t.Fatal("Install 加 ControlPlane 应当报错，而不是按工作节点的阈值放行")
	}
}

func TestLookHostPath(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	mk := func(p string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), mode); err != nil {
			t.Fatal(err)
		}
	}
	mk(filepath.Join(a, "tool"), 0o644) // a 里的不可执行，取 b 里的
	mk(filepath.Join(b, "tool"), 0o755)
	mk(filepath.Join(b, "real"), 0o755)
	if err := os.Symlink(filepath.Join(b, "real"), filepath.Join(a, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(a, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	search := "relative:" + a + ":" + b
	for _, tc := range []struct {
		name, want string
		ok         bool
	}{
		{"tool", filepath.Join(b, "tool"), true},
		{"linked", filepath.Join(a, "linked"), true},
		{"dir", "", false},
		{"missing", "", false},
		{"/usr/bin/env", "/usr/bin/env", true},
		{"sub/tool", "", false},
		{"", "", false},
	} {
		got, err := lookHostPath(tc.name, search)
		if (err == nil) != tc.ok || got != tc.want {
			t.Errorf("lookHostPath(%q) = %q, %v", tc.name, got, err)
		}
		if tc.name == "missing" && !errors.Is(err, exec.ErrNotFound) {
			t.Errorf("找不到时应是 exec.ErrNotFound：%v", err)
		}
	}
}

// OSRunner 按 HostPath 找命令，与 agent 进程自己的 PATH 无关。
func TestOSRunnerIgnoresProcessPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("没有 /bin/sh")
	}
	t.Setenv("PATH", t.TempDir())
	out, err := OSRunner{}.Run(context.Background(), "sh", "-c", "echo $PATH")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(out)) != HostPath {
		t.Fatalf("子进程的 PATH %q", out)
	}
	if _, err := (OSRunner{}).Run(context.Background(), "matr-no-such-command"); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("不存在的命令：%v", err)
	}
}
