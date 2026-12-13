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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"matrspace.com/matrspace/internal/hostops"
)

// 档位集合。基本档位里只有 Upgrade 是对着已在运行的节点跑的，所以“旧集群残留”一类的检查不进 Upgrade。
var (
	baseProfiles  = []Profile{ProfileInstall, ProfileUpgrade, ProfileControlPlane, ProfileHub}
	freshProfiles = []Profile{ProfileInstall, ProfileControlPlane, ProfileHub}
	cpProfiles    = []Profile{ProfileControlPlane, ProfileHub}
	// addOnProfiles 是可以另加在基本档位上的档位：只增加检查，不改阈值。
	addOnProfiles = []Profile{ProfileGPU}
)

// check 是目录里一项检查的实现。
type check struct {
	id       string
	profiles []Profile
	run      func(ctx context.Context, e *Env) Result
}

func (c check) ID() string                             { return c.id }
func (c check) Profiles() []Profile                    { return slices.Clone(c.profiles) }
func (c check) Run(ctx context.Context, e *Env) Result { return c.run(ctx, e) }

// Catalog 返回主机本地的全部检查，按 RFC 0004 §6.2 判定表的顺序，编号稳定。每次调用返回新的切片。
func Catalog() []Check {
	return []Check{
		check{"K-01", baseProfiles, checkCgroup},
		check{"K-02", baseProfiles, checkKernelVersion},
		check{"K-03", baseProfiles, checkMicroarch},
		check{"K-04", baseProfiles, checkKernelConfig},
		check{"K-05", baseProfiles, checkSysctls},
		check{"K-06", baseProfiles, checkKernelBoundPackages},
		check{"O-01", baseProfiles, checkSupportMatrix},
		check{"O-02", baseProfiles, checkELMinor},
		check{"O-03", baseProfiles, checkOSRepo},
		check{"O-04", baseProfiles, checkPackageSignatures},
		check{"O-05", baseProfiles, checkSystemd},
		check{"S-01", baseProfiles, checkHostBinaries},
		check{"S-02", baseProfiles, checkKubeletExecutes},
		check{"S-03", freshProfiles, checkOldCluster},
		check{"S-04", freshProfiles, checkOtherRuntimes},
		check{"S-05", baseProfiles, checkManifestDrift},
		check{"S-06", baseProfiles, checkPersistence},
		check{"C-01", baseProfiles, checkSwap},
		check{"C-02", baseProfiles, checkSELinux},
		check{"C-03", baseProfiles, checkFirewall},
		check{"C-04", baseProfiles, checkNetworkManager},
		check{"C-05", baseProfiles, checkProxy},
		check{"N-01", baseProfiles, checkDefaultRoute},
		check{"N-02", baseProfiles, checkNodeIP},
		check{"N-03", baseProfiles, checkHubReachable},
		check{"N-04", baseProfiles, checkNameResolution},
		check{"N-05", baseProfiles, checkHostname},
		check{"N-06", freshProfiles, checkPorts},
		check{"N-07", freshProfiles, checkPeers},
		check{"N-09", cpProfiles, checkVIP},
		check{"N-11", baseProfiles, checkRegistryReachable},
		check{"I-01", baseProfiles, checkMachineID},
		check{"T-01", baseProfiles, checkClockSkew},
		check{"T-03", baseProfiles, checkTimeSync},
		check{"D-01", baseProfiles, checkDiskSpace},
		check{"D-02", baseProfiles, checkMountOptions},
		check{"D-03", baseProfiles, checkOverlay},
		check{"D-04", baseProfiles, checkDataPaths},
		check{"D-05", cpProfiles, checkEtcdFsync},
		check{"R-01", baseProfiles, checkResources},
	}
}

// Lookup 按编号返回目录里的一项检查（修复之后复查用）。
func Lookup(id string) (Check, bool) {
	for _, c := range Catalog() {
		if c.ID() == id {
			return c, true
		}
	}
	return nil, false
}

// Run 以基本档位 p（另加档位 extra）运行 Catalog 里属于这些档位的检查。extra 只能是附加档位 GPU，见 RunChecks。
func Run(ctx context.Context, e *Env, p Profile, extra ...Profile) ([]Result, error) {
	return RunChecks(ctx, e, Catalog(), p, extra...)
}

// RunChecks 以基本档位 p（另加档位 extra）运行 checks 里属于这些档位的检查，按 checks 的顺序。主机 agent 在
// GPU 档位下把 gpucheck 的检查接在 Catalog 后面传进来（计划 XK26）。
//
// 基本档位决定阈值（controlPlane 只看它），所以另加的档位只能是只增加检查、不改阈值的附加档位（GPU）：
// Install 加 ControlPlane 会让 D-05、N-09 这些控制面才有的检查按工作节点的阈值跑（R-01 不查 CPU、D-01 不算
// etcd 目录、N-06 与 C-03 不看控制面端口），悄悄放宽控制面的要求；Upgrade 加 ControlPlane 又会把只对新装的
// 主机跑的检查带进升级。要控制面的阈值，就以 ControlPlane 或 Hub 为基本档位。
//
// 每项检查都有结果：ctx 取消之后剩下的检查记为 Error（没跑完的预检不能算通过）；检查 panic（主机上的
// 文件写得出人意料）记为 Error，不拖垮 agent。不是 Linux 时每项都是 Skipped。
func RunChecks(ctx context.Context, e *Env, checks []Check, p Profile, extra ...Profile) ([]Result, error) {
	if e == nil {
		return nil, errors.New("preflight: nil environment")
	}
	if !p.Valid() {
		return nil, fmt.Errorf("preflight: unknown profile %q", p)
	}
	want := map[Profile]bool{p: true}
	for _, q := range extra {
		if !q.Valid() {
			return nil, fmt.Errorf("preflight: unknown profile %q", q)
		}
		if !slices.Contains(addOnProfiles, q) {
			return nil, fmt.Errorf("preflight: %s is a base profile, not an add-on (add-ons: %v); run it as the base profile", q, addOnProfiles)
		}
		want[q] = true
	}
	seen := map[string]bool{}
	for _, c := range checks {
		if c == nil || c.ID() == "" || seen[c.ID()] {
			return nil, fmt.Errorf("preflight: missing or duplicate check id %q", idOf(c))
		}
		seen[c.ID()] = true
	}

	env := e.WithDefaults(p)
	var results []Result
	for _, c := range checks {
		if !slices.ContainsFunc(c.Profiles(), func(q Profile) bool { return want[q] }) {
			continue
		}
		var r Result
		switch {
		case env.GOOS != "linux":
			r = skipped(c.ID(), "unsupported-os", "host preflight runs on Linux hosts only (this is %s/%s)", env.GOOS, env.Arch)
		case ctx.Err() != nil:
			r = result(c.ID(), StatusError, "not-run", "preflight interrupted: %v", context.Cause(ctx))
		default:
			r = runOne(ctx, env, c)
		}
		results = append(results, normalize(r, c.ID()))
	}
	return results, nil
}

func idOf(c Check) string {
	if c == nil {
		return ""
	}
	return c.ID()
}

func runOne(ctx context.Context, e *Env, c Check) (r Result) {
	defer func() {
		if v := recover(); v != nil {
			r = result(c.ID(), StatusError, "internal", "check panicked: %v", v)
		}
	}()
	return c.Run(ctx, e)
}

// MaxDetailBytes 是 Result.Details 每个值的上限。
const MaxDetailBytes = 4 << 10

// normalize 保证结果符合契约：编号是检查的编号，处置合法，原因没有控制字符且不超长，Fixable 带修复编号。
// 细节同样清理：它们带着主机上别人起的名字（S-06 的单元与静态 Pod 文件名、模块名，S-05 的路径），会原样
// 打到运行 matr-hostagent preflight 的管理员终端上，名字里的 ESC 序列不能当控制码执行。
func normalize(r Result, id string) Result {
	r.ID = id
	switch r.Status {
	case StatusPass, StatusWarn, StatusReject, StatusFixable, StatusSkipped, StatusError:
	default:
		r = result(id, StatusError, "internal", "check returned unknown status %q", r.Status)
	}
	r.Reason = truncateUTF8(sanitize(r.Reason), MaxReasonBytes)
	if len(r.Details) > 0 {
		clean := make(map[string]string, len(r.Details))
		for k, v := range r.Details {
			clean[truncateUTF8(sanitize(k), 64)] = truncateUTF8(sanitizeDetail(v), MaxDetailBytes)
		}
		r.Details = clean
	}
	if r.Status == StatusFixable {
		if r.Fix == "" {
			r.Fix = id
		}
	} else {
		r.Fix = ""
	}
	return r
}

// Blocked 报告结果里是否有阻断项（Reject 或 Error）。
func Blocked(results []Result) bool {
	return slices.ContainsFunc(results, func(r Result) bool { return r.Status.Blocking() })
}

// Fixes 返回结果里可修复项的修复编号，按出现顺序。
func Fixes(results []Result) []string {
	var out []string
	for _, r := range results {
		if r.Status == StatusFixable && r.Fix != "" {
			out = append(out, r.Fix)
		}
	}
	return out
}

// Print 以人读的格式输出结果：每项一行 “[处置] 编号 原因”，细节缩进列在下面。
func Print(w io.Writer, results []Result) error {
	for _, r := range results {
		line := fmt.Sprintf("[%s] %s", r.Status, r.ID)
		if r.Reason != "" {
			line += " " + r.Reason
		}
		if r.Status == StatusFixable {
			line += " (fix: " + r.Fix + ")"
		}
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
		for _, k := range slices.Sorted(maps.Keys(r.Details)) {
			v := strings.ReplaceAll(r.Details[k], "\n", "\n      ")
			if _, err := fmt.Fprintf(w, "    %s: %s\n", k, v); err != nil {
				return err
			}
		}
	}
	return nil
}

// PrintJSON 以 JSON 数组输出结果（matr-hostagent preflight -o json、matrctl gpu preflight -o json）。
func PrintJSON(w io.Writer, results []Result) error {
	if results == nil {
		results = []Result{}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(results)
}

// result 组装一个结果，原因写成 “<代码>: <说明>”。
func result(id string, st Status, code, format string, args ...any) Result {
	r := Result{ID: id, Status: st, Reason: code + ": " + fmt.Sprintf(format, args...)}
	if st == StatusFixable {
		r.Fix = id
	}
	return r
}

func pass(id, code, format string, args ...any) Result {
	return result(id, StatusPass, code, format, args...)
}

func warn(id, code, format string, args ...any) Result {
	return result(id, StatusWarn, code, format, args...)
}

func reject(id, code, format string, args ...any) Result {
	return result(id, StatusReject, code, format, args...)
}

func fixable(id, code, format string, args ...any) Result {
	return result(id, StatusFixable, code, format, args...)
}

func skipped(id, code, format string, args ...any) Result {
	return result(id, StatusSkipped, code, format, args...)
}

func failed(id string, err error) Result {
	return result(id, StatusError, "error", "%v", err)
}

// withDetails 给结果加一项细节。
func (r Result) withDetails(kv ...string) Result {
	if r.Details == nil {
		r.Details = map[string]string{}
	}
	for i := 0; i+1 < len(kv); i += 2 {
		r.Details[kv[i]] = kv[i+1]
	}
	return r
}

func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0):
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "?"))
}

// sanitizeDetail 与 sanitize 相同，但保留换行（细节可以是多行的列表）：去掉其余控制字符（含 ESC、CR 与
// C1 控制字符），制表符换成空格，无效的 UTF-8 换成 “?”。
func sanitizeDetail(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			return r
		case r == '\t':
			return ' '
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0):
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "?"))
}

// truncateUTF8 把 s 截到至多 max 字节，不切断多字节字符；截断时以 “…” 结尾。
func truncateUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	const ell = "…"
	cut := max - len(ell)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + ell
}

// list 把名字列成 “a, b, c”，超过 n 个时写 “… (+k more)”。
func list(items []string, n int) string {
	if len(items) <= n {
		return strings.Join(items, ", ")
	}
	return strings.Join(items[:n], ", ") + fmt.Sprintf(", … (+%d more)", len(items)-n)
}

// WithDefaults 返回填好默认值、以 p 为基本档位的副本，带一份新的缓存：每次运行有自己的缓存，不在两次运行
// 之间串。直接调用 AnalyzeKernel、InspectFirewall 一类的函数（修复用它们）之前先取这个副本。
func (e *Env) WithDefaults(p Profile) *Env {
	env := *e
	if env.Root == "" {
		env.Root = "/"
	}
	if env.FS == nil {
		env.FS = os.DirFS(env.Root)
	}
	if env.GOOS == "" {
		env.GOOS = runtime.GOOS
	}
	if env.Arch == "" {
		env.Arch = runtime.GOARCH
	}
	if env.Exec == nil {
		env.Exec = OSRunner{}
	}
	if env.Sys == nil {
		env.Sys = OSSystem{}
	}
	if env.Net == nil {
		env.Net = OSNetwork{}
	}
	if env.Now == nil {
		env.Now = time.Now
	}
	env.Profile = p
	env.memo = map[string]any{}
	return &env
}

// controlPlane 报告这次运行是否按控制面的阈值（ControlPlane 与 Hub）。
func (e *Env) controlPlane() bool {
	return e.Profile == ProfileControlPlane || e.Profile == ProfileHub
}

// hostPath 把主机上的绝对路径换成 Root 下的真实路径。
func (e *Env) hostPath(p string) string {
	root := e.Root
	if root == "" {
		root = "/"
	}
	return filepath.Join(root, filepath.FromSlash(p))
}

// memoize 在一次运行里缓存 fn 的结果：几项检查共用的读取（发行版、挂载、内核模块）只做一次。直接调用
// Check.Run 而没有经过 Run 时不缓存。
func memoize[T any](e *Env, key string, fn func() (T, error)) (T, error) {
	type entry struct {
		v   T
		err error
	}
	if e.memo != nil {
		if v, ok := e.memo[key].(entry); ok {
			return v.v, v.err
		}
	}
	v, err := fn()
	if e.memo != nil {
		e.memo[key] = entry{v, err}
	}
	return v, err
}

// osRelease 返回发行版：Env.OS，或读 FS 里的 os-release。
func (e *Env) osRelease() (hostops.OSRelease, error) {
	if e.OS != nil {
		return *e.OS, nil
	}
	return memoize(e, "os-release", func() (hostops.OSRelease, error) { return hostops.ReadOSRelease(e.fsys()) })
}

// kernelRelease 返回 uname -r 的值（/proc/sys/kernel/osrelease）。
func (e *Env) kernelRelease() (string, error) {
	return memoize(e, "kernel-release", func() (string, error) {
		data, err := hostops.ReadFileLimit(e.fsys(), "proc/sys/kernel/osrelease", 256)
		if err != nil {
			return "", fmt.Errorf("read kernel release: %w", err)
		}
		rel := strings.TrimSpace(string(data))
		if rel == "" || strings.ContainsAny(rel, "/ \t") {
			return "", fmt.Errorf("unexpected kernel release %q", rel)
		}
		return rel, nil
	})
}

// mounts 返回 /proc/self/mountinfo。
func (e *Env) mounts() ([]hostops.Mount, error) {
	return memoize(e, "mountinfo", func() ([]hostops.Mount, error) { return hostops.ReadMountInfo(e.fsys()) })
}

func (e *Env) fsys() fs.FS {
	if e.FS != nil {
		return e.FS
	}
	return os.DirFS(e.hostPath("/"))
}

func (e *Env) runner() Runner {
	if e.Exec != nil {
		return e.Exec
	}
	return OSRunner{}
}

func (e *Env) system() System {
	if e.Sys != nil {
		return e.Sys
	}
	return OSSystem{}
}

func (e *Env) network() Network {
	if e.Net != nil {
		return e.Net
	}
	return OSNetwork{}
}
