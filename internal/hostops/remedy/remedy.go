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

package remedy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"matrspace.com/matrspace/internal/hostops"
	"matrspace.com/matrspace/internal/hostops/preflight"
)

// 修复编号。
const (
	FixK04 = "K-04"
	FixK05 = "K-05"
	FixC01 = "C-01"
	FixC02 = "C-02"
	FixC03 = "C-03"
	FixC04 = "C-04"
	FixS01 = "S-01"
	FixN04 = "N-04"
	FixN05 = "N-05"
	FixI01 = "I-01"
	FixT01 = "T-01"
	// FixC02Permissive 把 SELinux 改为 permissive（决定 L-17 预先定下的退路，只在显式授权时执行）。
	FixC02Permissive = "C-02:permissive"
	// FixC03Disable 停用 firewalld 或 ufw（决定 L-17 预先定下的退路，只在显式授权时执行）。
	FixC03Disable = "C-03:disable"
)

// order 是修复的执行顺序，与请求里的顺序无关：先装包（S-01 的宿主二进制、C-02 的 container-selinux），
// 再加载模块（K-05 的网桥 sysctl 要 br_netfilter），再改系统配置；先停防火墙再放行端口（两者都授权时
// 放行就不必做了）；T-01 最后，它要的 chrony 可能刚由前面装上。
var order = []string{FixS01, FixC02, FixK04, FixK05, FixC01, FixC02Permissive, FixC03Disable, FixC03, FixC04, FixN04, FixN05, FixI01, FixT01}

// FixIDs 返回全部修复编号，按执行顺序。Host.spec.preflight.allowedFixes 的取值范围（X1-1 的 CEL 枚举）
// 与它一致。
func FixIDs() []string { return slices.Clone(order) }

// Item 是登记进安装清单的一项，字段与 internal/hostagent/inventory.Item 一致（调用方转换）。
type Item struct {
	Kind     string `json:"kind"`
	Path     string `json:"path"`
	Category string `json:"category"`
	Digest   string `json:"digest,omitempty"`
	Op       string `json:"op"`
}

// 安装清单的种类与类别（internal/hostagent/inventory 的取值）。
const (
	KindFile         = "File"
	KindSystemdUnit  = "SystemdUnit"
	KindSysctl       = "Sysctl"
	KindModulesLoad  = "ModulesLoad"
	KindPackage      = "Package"
	KindHostsBlock   = "HostsBlock"
	KindNMConfig     = "NMConfig"
	KindFirewallRule = "FirewallRule"

	CategoryPreflightFix = "PreflightFix"
	CategoryOSPackage    = "OSPackage"
)

// Registrar 把改动登记进安装清单（internal/hostagent/inventory.Store.Register 的形状）。同一（种类, 路径）
// 再登记只更新 digest 与来源操作。
type Registrar interface {
	Register(items ...Item) error
}

// PackageSource 是本机的离线软件源：调用方用 supplychain/stage.ExtractOSRepo 解出，RepoConfig 生成源配置。
// 源配置按 supplychain §9.4 的形状核对（checkRepoConfig）：只能指向 RepoDir、只能信 VendorKeyring。
type PackageSource struct {
	// Name 是制品名，如 osrepo/rocky9.6，进消息。
	Name string
	// Format 是 rpm 或 deb。
	Format string
	// RepoDir 是解出的软件源目录：OSRepoRoot 下的一级子目录，如 /var/lib/matrspace/osrepo/rocky9.6。
	RepoDir string
	// VendorKeyring 是校验包签名的厂商公钥或密钥环的绝对路径：已校验的版本清单里本机 osrepo 的 vendorKeyring
	// （preflight.OSRepo；O-04 核对过它在主机上）。不能在 OSRepoRoot 之下：制品不能自带信任它自己的钥匙。
	VendorKeyring string
	// Config 是源配置：rpm 是 dnf 的 .repo 内容（[matrspace-osrepo]，baseurl=file://<RepoDir>，gpgcheck=1，
	// gpgkey=file://<VendorKeyring>）；deb 是一行或几行
	// “deb [signed-by=<VendorKeyring> check-valid-until=no] file:<RepoDir> <suite> <组件>”。
	Config []byte
}

// Env 是一次修复的输入。
type Env struct {
	// Check 是预检的输入：读主机（FS、Root）、运行命令（Exec）、CNI 的要求、主机名与 hosts 条目都从这里取，
	// 修复前后的复查也用它。Root 是写文件的根（生产是 /，测试是临时目录）。
	Check *preflight.Env
	// Profile 是复查用的档位（C-03 的端口随控制面档位不同）；为空时取 Install。
	Profile preflight.Profile
	// Registrar 是安装清单。
	Registrar Registrar
	// Op 是来源操作，形如 Remediate#12（inventory.OpRef）。
	Op string
	// Packages 是离线软件源；要装包而它为空时该修复失败。
	Packages *PackageSource
	// TimeServers 是 T-01 用的站点时间源（HostCluster.spec.time.servers，至多 4 个，IP 或 DNS 名字）。
	TimeServers []string
	// TempDir 是放临时源配置的目录；为空时取 os.TempDir()。
	TempDir string
}

// Status 是一个修复的结果。
type Status string

// 修复结果的取值。
const (
	// Applied：改了，复查通过。
	Applied Status = "Applied"
	// Unchanged：复查本来就不是 Fixable（已经满足，或不适用），没动。
	Unchanged Status = "Unchanged"
	// Failed：没能修好（命令失败、复查仍不通过，或该项是 Reject 不能靠修复解决）。
	Failed Status = "Failed"
)

// Outcome 是一个修复的结果。
type Outcome struct {
	Fix     string   `json:"fix"`
	Status  Status   `json:"status"`
	Message string   `json:"message,omitempty"`
	Changes []string `json:"changes,omitempty"`
}

var opRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,63}#[0-9]{1,19}$`)

// Apply 按固定顺序执行 fixes 里的修复（重复的只做一次）。输入不合法（未知的修复编号、没有安装清单、来源
// 操作不合格式、不是 Linux）时不执行任何修复，返回错误；单个修复失败记在它的 Outcome 里，不影响别的修复。
func Apply(ctx context.Context, e *Env, fixes []string) ([]Outcome, error) {
	if e == nil || e.Check == nil {
		return nil, errors.New("remedy: no environment")
	}
	if e.Registrar == nil {
		return nil, errors.New("remedy: no install manifest registrar")
	}
	if !opRE.MatchString(e.Op) {
		return nil, fmt.Errorf("remedy: op %q is not <type>#<sequence>", e.Op)
	}
	want := map[string]bool{}
	for _, f := range fixes {
		if !slices.Contains(order, f) {
			return nil, fmt.Errorf("remedy: unknown fix %q (want one of %v)", f, order)
		}
		want[f] = true
	}
	if g := e.Check.WithDefaults(e.profile()).GOOS; g != "linux" {
		return nil, fmt.Errorf("remedy: remediation runs on Linux hosts only (this is %s)", g)
	}
	var out []Outcome
	for _, id := range order {
		if !want[id] {
			continue
		}
		if err := ctx.Err(); err != nil {
			out = append(out, Outcome{Fix: id, Status: Failed, Message: "not run: " + err.Error()})
			continue
		}
		out = append(out, e.applyOne(ctx, id))
	}
	return out, nil
}

func (e *Env) profile() preflight.Profile {
	if e.Profile == "" {
		return preflight.ProfileInstall
	}
	return e.Profile
}

// fresh 返回一份带新缓存的预检输入：修复前后各取一次，复查看到的是改动之后的主机。
func (e *Env) fresh() *preflight.Env { return e.Check.WithDefaults(e.profile()) }

// fixer 是一个修复的实现：apply 做改动并返回改动的描述；verify 为空时用对应的预检项复查。
type fixer struct {
	check  string
	apply  func(ctx context.Context, e *Env, pe *preflight.Env) ([]string, error)
	verify func(ctx context.Context, e *Env, pe *preflight.Env) error
	// optIn 的修复不按预检项判断要不要做：由 needed 判断。
	needed func(ctx context.Context, e *Env, pe *preflight.Env) (bool, error)
}

func fixers() map[string]fixer {
	return map[string]fixer{
		FixS01:           {check: "S-01", apply: fixBinaries},
		FixC02:           {check: "C-02", apply: fixContainerSELinux},
		FixK04:           {check: "K-04", apply: fixModules},
		FixK05:           {check: "K-05", apply: fixSysctls},
		FixC01:           {check: "C-01", apply: fixSwap},
		FixC02Permissive: {apply: fixSELinuxPermissive, needed: needSELinuxPermissive, verify: verifySELinuxPermissive},
		FixC03Disable:    {apply: fixFirewallDisable, needed: needFirewallDisable, verify: verifyFirewallDisabled},
		FixC03:           {check: "C-03", apply: fixFirewall},
		FixC04:           {check: "C-04", apply: fixNetworkManager},
		FixN04:           {check: "N-04", apply: fixHosts, verify: verifyHosts},
		FixN05:           {check: "N-05", apply: fixHostname},
		FixI01:           {check: "I-01", apply: fixMachineID},
		// T-01 的偏差由 agent 经 /host/v1/time 重新测，复查不了：只核对配置写对了、chrony 在跑。
		FixT01: {check: "T-01", apply: fixTimeSync, verify: verifyTimeSync},
	}
}

func (e *Env) applyOne(ctx context.Context, id string) Outcome {
	f := fixers()[id]
	o := Outcome{Fix: id}
	pe := e.fresh()
	if f.needed != nil {
		need, err := f.needed(ctx, e, pe)
		if err != nil {
			return fail(o, err)
		}
		if !need {
			o.Status, o.Message = Unchanged, "nothing to do"
			return o
		}
	} else {
		r, err := e.runCheck(ctx, f.check)
		if err != nil {
			return fail(o, err)
		}
		switch r.Status {
		case preflight.StatusFixable:
		case preflight.StatusReject, preflight.StatusError:
			o.Status, o.Message = Failed, fmt.Sprintf("%s is %s, not fixable: %s", f.check, r.Status, r.Reason)
			return o
		default:
			o.Status, o.Message = Unchanged, fmt.Sprintf("%s is %s", f.check, r.Status)
			return o
		}
	}
	changes, err := f.apply(ctx, e, pe)
	o.Changes = changes
	if err != nil {
		return fail(o, err)
	}
	if f.verify != nil {
		if err := f.verify(ctx, e, e.fresh()); err != nil {
			return fail(o, fmt.Errorf("after the fix: %w", err))
		}
	} else {
		r, err := e.runCheck(ctx, f.check)
		if err != nil {
			return fail(o, err)
		}
		if r.Status == preflight.StatusFixable || r.Status.Blocking() {
			o.Status, o.Message = Failed, fmt.Sprintf("after the fix %s is still %s: %s", f.check, r.Status, r.Reason)
			return o
		}
	}
	o.Status = Applied
	return o
}

func fail(o Outcome, err error) Outcome {
	o.Status, o.Message = Failed, err.Error()
	return o
}

// runCheck 用一份新的预检输入运行一项检查。
func (e *Env) runCheck(ctx context.Context, id string) (preflight.Result, error) {
	c, ok := preflight.Lookup(id)
	if !ok {
		return preflight.Result{}, fmt.Errorf("no preflight check %s", id)
	}
	res, err := preflight.RunChecks(ctx, e.Check, []preflight.Check{c}, e.profile())
	if err != nil {
		return preflight.Result{}, err
	}
	if len(res) != 1 {
		return preflight.Result{}, fmt.Errorf("preflight check %s does not run under profile %s", id, e.profile())
	}
	return res[0], nil
}

// register 登记一项改动（先登记、后落盘）。
func (e *Env) register(kind, path, category, digest string) error {
	if err := e.Registrar.Register(Item{Kind: kind, Path: path, Category: category, Digest: digest, Op: e.Op}); err != nil {
		return fmt.Errorf("register %s %s in the install manifest: %w", kind, path, err)
	}
	return nil
}

// run 运行一条命令，失败时把输出的第一行带进错误。
func run(ctx context.Context, pe *preflight.Env, name string, args ...string) (string, error) {
	out, err := pe.Exec.Run(ctx, name, args...)
	s := strings.TrimSpace(string(out))
	if err != nil {
		line, _, _ := strings.Cut(s, "\n")
		return s, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, line)
	}
	return s, nil
}

// osRelease 返回发行版。
func osRelease(pe *preflight.Env) (hostops.OSRelease, error) {
	if pe.OS != nil {
		return *pe.OS, nil
	}
	return hostops.ReadOSRelease(pe.FS)
}

func digestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// readHostFile 读主机上的文件（经 FS，与预检看到的一致）；不存在时返回 nil。
func readHostFile(pe *preflight.Env, p string) ([]byte, error) {
	data, err := hostops.ReadFileLimit(pe.FS, strings.TrimPrefix(p, "/"), 4<<20)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return data, err
}
