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
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"matrspace.com/matrspace/internal/hostops/kubeadm"
)

// Step 是 Reset 在 HostTask 状态与报告里的步骤，顺序即执行顺序（lifecycle §9.7.6）。
type Step string

// Step 的取值。
const (
	StepRemovePods        Step = "RemovePods"
	StepKubeadmReset      Step = "KubeadmReset"
	StepStopKubelet       Step = "StopKubelet"
	StepRemoveContainers  Step = "RemoveContainers"
	StepNetNamespaces     Step = "NetNamespaces"
	StepTCAndXDP          Step = "TCAndXDP"
	StepBPFFS             Step = "BPFFS"
	StepMounts            Step = "Mounts"
	StepPolicyRouting     Step = "PolicyRouting"
	StepLinks             Step = "Links"
	StepVIPAddresses      Step = "VIPAddresses"
	StepCNIFiles          Step = "CNIFiles"
	StepIPTables          Step = "IPTables"
	StepKubeadmFiles      Step = "KubeadmFiles"
	StepPodLogs           Step = "PodLogs"
	StepImages            Step = "Images"
	StepStagedArtifacts   Step = "StagedArtifacts"
	StepLocalVolumes      Step = "LocalVolumes"
	StepRestartContainerd Step = "RestartContainerd"
	StepResidue           Step = "Residue"
)

// 主机上的程序与端点。kubeadm 与 crictl 的位置、CRI 端点与 kubeadm.Run 用的相同（StageArtifacts 装在
// /usr/local/bin，lifecycle §9.7.3 第 4 步）；ip、tc、iptables、systemctl 在 hostPath 里找。
const (
	ctrBinary        = "/usr/local/bin/ctr"
	containerdBinary = "/usr/local/bin/containerd"
	kubeletUnit      = "kubelet.service"
	containerdUnit   = "containerd.service"
	k8sNamespace     = "k8s.io"
	// gcLease 是回收时为触发一次同步垃圾回收而建、随即带 --sync 删掉的租约（见 collectGarbage）。
	gcLease = "matrspace-reset-gc"
)

// 默认的时限。
const (
	// DefaultPodRemovalTimeout 是第一遍 crictl rmp 的时限（lifecycle §9.7.6：60 秒）。
	DefaultPodRemovalTimeout = 60 * time.Second
	// DefaultKubeadmResetTimeout 是 kubeadm reset 的时限：它要等 kubelet 停下、逐个卸载卷。
	DefaultKubeadmResetTimeout = 5 * time.Minute
	// DefaultCommandTimeout 是其余每条命令的时限。
	DefaultCommandTimeout = 30 * time.Second
	// DefaultGCTimeout 是回收时同步垃圾回收的时限：containerd 要在返回之前删掉全部镜像层的 blob 与解开的
	// 快照目录，镜像多、盘慢时远超一条普通命令的时限。
	DefaultGCTimeout = 5 * time.Minute
	// DefaultProbeRetryInterval 是残留扫描重试 CRI 查询的间隔：刚重启的 containerd 可能还没有接受 CRI
	// 请求，查不到不能当成“有残留”，也不能当成“没有”。
	DefaultProbeRetryInterval = 2 * time.Second
	// probeAttempts 是 CRI 查询最多试几次。
	probeAttempts = 3
	// maxUnmountAttempts 是一个挂载点最多卸几次（叠加的挂载要卸多次；lifecycle §9.7.6：≤ 5 次）。
	maxUnmountAttempts = 5
)

// 本地审计的事件（internal/hostagent/journal 的 file.delete 与 net.rule）。
const (
	EventFileDelete = "file.delete"
	EventNetRule    = "net.rule"
)

// Change 是清理对主机做的一项改动，交给调用方写进本地审计（RFC 0004 §5.8）。
type Change struct {
	// Event 是 EventFileDelete 或 EventNetRule。
	Event string `json:"event"`
	// Kind 是 net.rule 的种类：netns、tc-filter、xdp-program、mount、ip-rule、route-table、link、address、
	// iptables-chain。file.delete 为空。
	Kind string `json:"kind,omitempty"`
	// Name 是路径、名字或地址。
	Name string `json:"name"`
}

// Env 是 Run 对主机的全部依赖。
type Env struct {
	// Root 是主机根目录，生产为 /；测试里换成临时目录。只影响文件与挂载表，不影响 Exec 运行的命令。
	Root string
	// Exec 运行命令，必填。
	Exec Executor
	// Mounter 读挂载表、卸载；为空时用 OSMounter{Root}。
	Mounter Mounter
	// OnChange 收到每一项改动（可以为空）。
	OnChange func(Change)
	// Progress 报告步骤（可以为空）。
	Progress func(step Step, message string)
	// VerifyLocalVolumes 在回收清空本地卷之前按预检 D-04 再校验一次声明的本地卷（RFC 0004 §11.2
	// “路径校验”，lc §9.7.6：挂载点、独立的卷组或池的数据前缀下，不是系统目录），参数是 Plan.LocalVolumes。
	// 回收必填（主机 agent 的 Reset 操作接到预检的 D-04，X1-3b），重入不调用。为空或返回错误时 Run 返回
	// ErrInvalidPlan，什么都不做：本地卷的路径来自 hub（Host.spec.storage），本包的静态规则
	// （checkLocalVolume）只是第二道防线，判断不了一个目录是不是挂载点或卷组。
	VerifyLocalVolumes func(ctx context.Context, paths []string) error
	// PodRemovalTimeout、KubeadmResetTimeout、CommandTimeout、GCTimeout、ProbeRetryInterval 为零时取默认值。
	PodRemovalTimeout   time.Duration
	KubeadmResetTimeout time.Duration
	CommandTimeout      time.Duration
	GCTimeout           time.Duration
	ProbeRetryInterval  time.Duration
}

// StepResult 是一步的结果。
type StepResult struct {
	Step Step `json:"step"`
	// Error 为空表示这一步做完了；不为空时 Reset 失败（后面的步骤照样执行，最后的残留扫描照样做）。
	Error string `json:"error,omitempty"`
	// Notes 是不影响结果的说明（跳过的原因、尽力而为的一步的失败）。
	Notes []string `json:"notes,omitempty"`
}

// Report 是一次 Run 的结果。
type Report struct {
	Semantics Semantics    `json:"semantics"`
	Steps     []StepResult `json:"steps"`
	// Residue 是残留扫描（Residue）的发现；不为空时 Reset 失败（lifecycle §9.7.6）。
	Residue []Finding `json:"residue,omitempty"`
	// Interrupted 表示 ctx 在中途取消，后面的步骤与残留扫描没有做。
	Interrupted bool `json:"interrupted,omitempty"`

	errs []error
}

var (
	// ErrStepFailed 表示有步骤失败。
	ErrStepFailed = errors.New("cleanup step failed")
	// ErrResidue 表示清理之后仍有残留。
	ErrResidue = errors.New("cleanup left residue")
)

// Err 返回 Reset 的结果：nil 表示成功（每一步都做完、没有残留），调用方这时才解除绑定、注销
// Plan.Unregister 的登记项。
func (r *Report) Err() error {
	var errs []error
	if r.Interrupted {
		errs = append(errs, r.errs...)
	}
	for _, s := range r.Steps {
		if s.Error != "" {
			errs = append(errs, fmt.Errorf("%w: %s: %s", ErrStepFailed, s.Step, s.Error))
		}
	}
	if len(r.Residue) > 0 {
		names := make([]string, 0, len(r.Residue))
		for _, f := range r.Residue {
			names = append(names, f.String())
		}
		errs = append(errs, fmt.Errorf("%w: %s", ErrResidue, strings.Join(names, "; ")))
	}
	return errors.Join(errs...)
}

// maxSummary 是 Summary 的上限（HostTask 状态里的结果摘要，RFC 0004 §5.5：不超过 4 KiB）。
const maxSummary = 4096

// Summary 返回给 HostTask 状态的摘要：失败的步骤与残留，不超过 4 KiB。
func (r *Report) Summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Reset(%s): ", r.Semantics)
	if err := r.Err(); err == nil {
		b.WriteString("all steps done, no residue")
	} else {
		b.WriteString(err.Error())
	}
	s := b.String()
	if len(s) <= maxSummary {
		return s
	}
	cut := maxSummary - len("…")
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// Run 按 Plan 清理主机（lifecycle §9.7.6；RFC 0004 §11.2）。顺序：
//
//	crictl rmp（60 s，尽力而为）→ kubeadm reset -f --cleanup-tmp-dir（尽力而为）→ 停 kubelet →
//	再删一遍 Pod 与 k8s.io 名字空间里剩下的容器 → 网络命名空间 → tc 过滤器与 XDP 程序 → bpffs →
//	卸载挂载点 → 策略路由规则与路由表 → 接口 → VIP 地址 → CNI 的文件 → iptables 链 →
//	kubeadm 的目录树与登记的节点配置 → kubelet 的 Pod 日志 →（回收）k8s.io 名字空间里的全部镜像与租约、
//	同步垃圾回收、已落盘的制品、本地卷里的内容 → 重启 containerd → 残留扫描。
//
// 每一步都是幂等的（先列出再删存在的），失败的一步不阻止后面的步骤：清理要尽量把主机清干净，最后由
// 残留扫描判定。第一遍 crictl rmp 与 kubeadm reset 是尽力而为的：它们没做完的事后面的步骤会做，失败
// 只记说明。kubelet 停下之后再删一遍 Pod：补测 S1 的记录里，清理第 4 版在 Rocky 9 与 Debian 13 上
// 留下了已停止的 Pod 沙箱（rc 两台、dc 一台），因为第一遍删的时候 kubelet 还在重建静态 Pod。
//
// 回收时先经 Env.VerifyLocalVolumes 按 D-04 再校验本地卷，通不过就什么都不做。kubelet 或容器可能还在
// （StopKubelet、RemoveContainers 失败，或 kubelet 仍在运行）时，/var/lib/kubelet 里的删除、Pod 日志的
// 删除与本地卷的清空不做、记为失败：kubelet 会在读挂载表之后再挂上卷，删目录树就会删进去；容器还在时
// 日志还在写，租户可能正往本地卷里写。
//
// 返回的错误只表示输入不合规（什么都没做）；清理的结果在 Report 里（Report.Err）。
func Run(ctx context.Context, env Env, plan *Plan) (*Report, error) {
	r, err := newRunner(env, plan)
	if err != nil {
		return nil, err
	}
	if plan.Semantics == Reclaim {
		if err := r.env.VerifyLocalVolumes(ctx, slices.Clone(plan.LocalVolumes)); err != nil {
			return nil, fmt.Errorf("%w: local volumes failed the D-04 re-check: %w", ErrInvalidPlan, err)
		}
	}
	return r.run(ctx), nil
}

type runner struct {
	env  Env
	plan *Plan
	fs   hostFS
	// keep 是 Plan.Keep 的真实路径；treeSkip 另加 /etc/kubernetes/matrspace。
	keep     []string
	treeSkip []string
	report   *Report
	cur      *StepResult
	// workloadSteps 是失败了的 StopKubelet、RemoveContainers：之后 kubelet 与容器可能还在（见 workloadsGone）。
	workloadSteps []Step
}

func newRunner(env Env, plan *Plan) (*runner, error) {
	if plan == nil {
		return nil, fmt.Errorf("%w: nil plan", ErrInvalidPlan)
	}
	if err := plan.Validate(); err != nil {
		return nil, err
	}
	if env.Exec == nil {
		return nil, fmt.Errorf("%w: Env.Exec is required", ErrInvalidPlan)
	}
	if plan.Semantics == Reclaim && env.VerifyLocalVolumes == nil {
		return nil, fmt.Errorf("%w: Env.VerifyLocalVolumes is required for Reclaim (D-04 re-check)", ErrInvalidPlan)
	}
	if env.Root == "" || !filepath.IsAbs(env.Root) {
		return nil, fmt.Errorf("%w: root %q is not an absolute path", ErrInvalidPlan, env.Root)
	}
	if env.Mounter == nil {
		env.Mounter = OSMounter{Root: env.Root}
	}
	if env.PodRemovalTimeout <= 0 {
		env.PodRemovalTimeout = DefaultPodRemovalTimeout
	}
	if env.KubeadmResetTimeout <= 0 {
		env.KubeadmResetTimeout = DefaultKubeadmResetTimeout
	}
	if env.CommandTimeout <= 0 {
		env.CommandTimeout = DefaultCommandTimeout
	}
	if env.GCTimeout <= 0 {
		env.GCTimeout = DefaultGCTimeout
	}
	if env.ProbeRetryInterval <= 0 {
		env.ProbeRetryInterval = DefaultProbeRetryInterval
	}
	r := &runner{env: env, plan: plan, fs: newHostFS(env.Root), report: &Report{Semantics: plan.Semantics}}
	// 保留的位置换成真实路径之后才能与挂载表、删除的路径比对；解析不了就不清理。
	for _, k := range plan.Keep {
		rk, err := r.fs.real(k)
		if err != nil {
			return nil, fmt.Errorf("%w: keep %s: %w", ErrInvalidPlan, k, err)
		}
		r.keep = append(r.keep, rk)
	}
	pc, err := r.fs.real(platformConfigDir)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrInvalidPlan, platformConfigDir, err)
	}
	r.treeSkip = append(slices.Clone(r.keep), pc)
	return r, nil
}

func (r *runner) run(ctx context.Context) *Report {
	steps := []struct {
		step Step
		fn   func(context.Context) error
		when bool
	}{
		{StepRemovePods, r.removePods, true},
		{StepKubeadmReset, r.kubeadmReset, true},
		{StepStopKubelet, r.stopKubelet, true},
		{StepRemoveContainers, r.removeContainers, true},
		{StepNetNamespaces, r.netNamespaces, true},
		{StepTCAndXDP, r.tcAndXDP, true},
		{StepBPFFS, r.bpffs, true},
		{StepMounts, r.mounts, true},
		{StepPolicyRouting, r.policyRouting, true},
		{StepLinks, r.links, true},
		{StepVIPAddresses, r.vipAddresses, true},
		{StepCNIFiles, r.cniFiles, true},
		{StepIPTables, r.iptables, true},
		{StepKubeadmFiles, r.kubeadmFiles, true},
		{StepPodLogs, r.podLogs, true},
		{StepImages, r.images, r.plan.Semantics == Reclaim},
		{StepStagedArtifacts, r.stagedArtifacts, r.plan.Semantics == Reclaim},
		{StepLocalVolumes, r.localVolumes, r.plan.Semantics == Reclaim},
		{StepRestartContainerd, r.restartContainerd, true},
	}
	for _, s := range steps {
		if !s.when {
			continue
		}
		if err := ctx.Err(); err != nil {
			r.interrupt(err)
			return r.report
		}
		r.begin(s.step)
		if err := s.fn(ctx); err != nil {
			if ctx.Err() != nil {
				r.interrupt(ctx.Err())
				return r.report
			}
			r.cur.Error = err.Error()
			if s.step == StepStopKubelet || s.step == StepRemoveContainers {
				r.workloadSteps = append(r.workloadSteps, s.step)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		r.interrupt(err)
		return r.report
	}
	r.progress(StepResidue, "scanning for residue")
	snap := r.collect(ctx)
	if err := ctx.Err(); err != nil {
		r.interrupt(err)
		return r.report
	}
	r.report.Residue = Judge(r.plan, snap)
	return r.report
}

func (r *runner) interrupt(err error) {
	r.report.Interrupted = true
	r.report.errs = append(r.report.errs, fmt.Errorf("cleanup interrupted: %w", err))
}

func (r *runner) begin(step Step) {
	r.report.Steps = append(r.report.Steps, StepResult{Step: step})
	r.cur = &r.report.Steps[len(r.report.Steps)-1]
	r.progress(step, "")
}

func (r *runner) progress(step Step, msg string) {
	if r.env.Progress != nil {
		r.env.Progress(step, msg)
	}
}

func (r *runner) note(format string, a ...any) {
	r.cur.Notes = append(r.cur.Notes, fmt.Sprintf(format, a...))
}

func (r *runner) changed(event, kind, name string) {
	if r.env.OnChange != nil {
		r.env.OnChange(Change{Event: event, Kind: kind, Name: name})
	}
}

// exec 运行一条命令，时限为 timeout（为零时取 CommandTimeout）。
func (r *runner) exec(ctx context.Context, timeout time.Duration, stdin []byte, name string, args ...string) (Output, error) {
	if timeout <= 0 {
		timeout = r.env.CommandTimeout
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c := Command{Name: name, Args: args, Stdin: stdin}
	out, err := r.env.Exec.Run(cctx, c)
	if err != nil {
		if notFound(err) {
			return out, err
		}
		if cctx.Err() != nil && ctx.Err() == nil {
			return out, fmt.Errorf("%s: did not finish within %s", c, timeout)
		}
		return out, commandError(c, out, err)
	}
	return out, nil
}

func crictlArgs(args ...string) []string {
	return append([]string{"--runtime-endpoint", kubeadm.CRISocket}, args...)
}

func ctrArgs(args ...string) []string {
	return append([]string{"--namespace", k8sNamespace}, args...)
}

// removePods 是第一遍：在 kubeadm reset 之前停掉并删掉全部 Pod 沙箱（原型清理第 4 版的第一步）。
func (r *runner) removePods(ctx context.Context) error {
	_, err := r.exec(ctx, r.env.PodRemovalTimeout, nil, kubeadm.CrictlBinary, crictlArgs("rmp", "--force", "--all")...)
	switch {
	case notFound(err):
		r.note("%s is not installed; no CRI pods to remove", kubeadm.CrictlBinary)
	case err != nil:
		r.note("best effort, retried after kubelet stops: %v", err)
	}
	return nil
}

// kubeadmReset 运行 kubeadm reset：删它生成的文件、卸载 /var/lib/kubelet 下的挂载、摘除 etcd 成员（重入时
// 成员已由 KubeadmControlPlane 摘除）。失败只记说明：它负责的文件与挂载后面的步骤照样处理，残留扫描
// 最后核对。
func (r *runner) kubeadmReset(ctx context.Context) error {
	_, err := r.exec(ctx, r.env.KubeadmResetTimeout, nil, kubeadm.KubeadmBinary, "reset", "-f", "--cleanup-tmp-dir")
	switch {
	case notFound(err):
		r.note("%s is not installed; skipped", kubeadm.KubeadmBinary)
	case err != nil:
		r.note("best effort, its files are removed by the whitelist steps: %v", err)
	}
	return nil
}

// stopKubelet 停掉 kubelet：之后 Pod 不会再被重建。单元不存在或本来就没在运行时不算失败。
func (r *runner) stopKubelet(ctx context.Context) error {
	_, err := r.exec(ctx, 0, nil, "systemctl", "stop", kubeletUnit)
	if err == nil {
		return nil
	}
	if notFound(err) {
		return err
	}
	out, _ := r.exec(ctx, 0, nil, "systemctl", "is-active", kubeletUnit)
	switch state := strings.TrimSpace(string(out.Stdout)); state {
	case "inactive", "failed", "unknown":
		r.note("kubelet is %s: %v", state, err)
		return nil
	}
	return err
}

// removeContainers 在 kubelet 停下之后再删一遍 Pod，然后杀掉、删掉 containerd 的 k8s.io 名字空间里剩下的
// 容器（连同快照：ctr containers rm 默认清理快照）。镜像不动。
func (r *runner) removeContainers(ctx context.Context) error {
	var errs []error
	if _, err := r.exec(ctx, r.env.PodRemovalTimeout, nil, kubeadm.CrictlBinary, crictlArgs("rmp", "--force", "--all")...); err != nil {
		if notFound(err) {
			r.note("%s is not installed; no CRI pods to remove", kubeadm.CrictlBinary)
		} else {
			errs = append(errs, err)
		}
	}
	out, err := r.exec(ctx, 0, nil, ctrBinary, ctrArgs("containers", "list", "--quiet")...)
	if notFound(err) {
		r.note("%s is not installed; no containers to remove", ctrBinary)
		return errors.Join(errs...)
	}
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, id := range strings.Fields(string(out.Stdout)) {
		if !identifierRE(id) {
			errs = append(errs, fmt.Errorf("unexpected container ID %q from ctr", truncate(id, 80)))
			continue
		}
		// 任务可能已经不在：这两步失败不算，容器删不掉才算。
		_, _ = r.exec(ctx, 0, nil, ctrBinary, ctrArgs("tasks", "kill", "--signal", "SIGKILL", id)...)
		_, _ = r.exec(ctx, 0, nil, ctrBinary, ctrArgs("tasks", "delete", "--force", id)...)
		if _, err := r.exec(ctx, 0, nil, ctrBinary, ctrArgs("containers", "delete", id)...); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// identifierRE 核对 containerd 的容器 ID 与租约 ID（会作为参数交给 ctr）：CRI 用 64 位十六进制，别的客户端
// 可以用别的写法，所以只要求是 containerd 允许的标识符字符（identifiers.Validate：字母数字开头，之后是
// 字母数字与 . _ -，至多 76 个字符）。
var identifierRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,75}$`).MatchString

// netNamespaces 删名字匹配的网络命名空间（cni-* 与 CNI 登记的 cilium-*）。
func (r *runner) netNamespaces(ctx context.Context) error {
	out, err := r.exec(ctx, 0, nil, "ip", "-json", "netns", "list")
	if err != nil {
		return err
	}
	names, err := ParseNetNamespaces(out.Stdout)
	if err != nil {
		return fmt.Errorf("ip netns list: %w", err)
	}
	var errs []error
	for _, n := range names {
		if !matchAny(r.plan.NetNamespaces, n) {
			continue
		}
		if _, err := r.exec(ctx, 0, nil, "ip", "netns", "delete", n); err != nil {
			errs = append(errs, err)
			continue
		}
		r.changed(EventNetRule, "netns", n)
	}
	return errors.Join(errs...)
}

// tcAndXDP 删名字匹配的 tc 过滤器（逐个按优先级与句柄删，不删同一挂载点上别人的过滤器），卸下名字
// 匹配的 XDP 程序。
func (r *runner) tcAndXDP(ctx context.Context) error {
	if len(r.plan.TCFilters) == 0 && len(r.plan.XDPPrograms) == 0 {
		r.note("no tc filter or XDP program names are registered")
		return nil
	}
	var errs []error
	if len(r.plan.TCFilters) > 0 {
		filters, err := r.listTCFilters(ctx)
		if err != nil {
			errs = append(errs, err)
		}
		for _, f := range filters {
			if !f.Matches(r.plan.TCFilters) {
				continue
			}
			args := []string{"filter", "delete", "dev", f.Dev, f.Direction, "protocol", f.Protocol, "pref", strconv.Itoa(f.Pref)}
			if f.Chain != 0 {
				args = append(args, "chain", strconv.Itoa(f.Chain))
			}
			args = append(args, "handle", f.Handle, "bpf")
			if _, err := r.exec(ctx, 0, nil, "tc", args...); err != nil {
				errs = append(errs, err)
				continue
			}
			r.changed(EventNetRule, "tc-filter", f.Dev+" "+f.Direction+" "+filterName(f))
		}
	}
	if len(r.plan.XDPPrograms) > 0 {
		links, err := r.listLinks(ctx)
		if err != nil {
			errs = append(errs, err)
		}
		for _, l := range links {
			for _, x := range l.XDP {
				if !matchAny(r.plan.XDPPrograms, x.Name) {
					continue
				}
				kw, ok := xdpOffKeyword(x.Mode)
				if !ok {
					errs = append(errs, fmt.Errorf("XDP program %s on %s has unknown attach mode %d", x.Name, l.Name, x.Mode))
					continue
				}
				if _, err := r.exec(ctx, 0, nil, "ip", "link", "set", "dev", l.Name, kw, "off"); err != nil {
					errs = append(errs, err)
					continue
				}
				r.changed(EventNetRule, "xdp-program", l.Name+" "+x.Name)
			}
		}
	}
	return errors.Join(errs...)
}

func filterName(f TCFilter) string {
	if f.BPFName != "" {
		return f.BPFName
	}
	return f.ProgName
}

// listTCFilters 列出挂着 clsact 或 ingress 排队规则的接口上的 BPF 过滤器。接口在列的过程中消失（lxc 接口
// 随 Pod 删除）时只记说明。
func (r *runner) listTCFilters(ctx context.Context) ([]TCFilter, error) {
	out, err := r.exec(ctx, 0, nil, "tc", "-json", "qdisc", "show")
	if err != nil {
		return nil, err
	}
	devs, err := ParseClsactDevices(out.Stdout)
	if err != nil {
		return nil, fmt.Errorf("tc qdisc show: %w", err)
	}
	names := make([]string, 0, len(devs))
	for d := range devs {
		names = append(names, d)
	}
	slices.Sort(names)
	var all []TCFilter
	var errs []error
	for _, d := range names {
		for _, dir := range devs[d] {
			out, err := r.exec(ctx, 0, nil, "tc", "-json", "filter", "show", "dev", d, dir)
			if err != nil {
				if strings.Contains(string(out.Stderr), "Cannot find device") {
					r.note("%s disappeared while listing tc filters", d)
					continue
				}
				errs = append(errs, err)
				continue
			}
			fs, err := ParseTCFilters(out.Stdout, d, dir)
			if err != nil {
				errs = append(errs, fmt.Errorf("tc filter show dev %s %s: %w", d, dir, err))
				continue
			}
			all = append(all, fs...)
		}
	}
	return all, errors.Join(errs...)
}

func (r *runner) listLinks(ctx context.Context) ([]Link, error) {
	out, err := r.exec(ctx, 0, nil, "ip", "-json", "link", "show")
	if err != nil {
		return nil, err
	}
	links, err := ParseLinks(out.Stdout)
	if err != nil {
		return nil, fmt.Errorf("ip link show: %w", err)
	}
	return links, nil
}

// bpffs 删 bpffs 里登记的钉住对象与目录（在卸下 tc 与 XDP 之后，顺序同 cilium-dbg post-uninstall-cleanup）。
func (r *runner) bpffs(ctx context.Context) error {
	return r.removeTargets(ctx, r.plan.BPF)
}

// mounts 卸载登记的挂载点（如 Cilium 的 /run/cilium/cgroupv2）。卸不掉时它所在的目录在后面的步骤里
// 不会被删进去（删目录树从不进到挂载点里）。
func (r *runner) mounts(ctx context.Context) error {
	if len(r.plan.Mounts) == 0 {
		return nil
	}
	table, err := r.env.Mounter.Mounts()
	if err != nil {
		return err
	}
	var errs []error
	for _, pattern := range r.plan.Mounts {
		rp, err := r.fs.real(pattern)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var points []string
		for _, m := range table {
			if mountMatches(rp, m.Point) && !slices.Contains(points, m.Point) {
				points = append(points, m.Point)
			}
		}
		for _, p := range points {
			if err := r.unmountAll(ctx, p, false); err != nil {
				errs = append(errs, err)
				continue
			}
			r.changed(EventNetRule, "mount", p)
		}
	}
	return errors.Join(errs...)
}

// mountMatches 表示（已解析的）登记的挂载点或模式 pattern 匹配挂载点 point。
func mountMatches(pattern, point string) bool {
	if !strings.Contains(filepath.Base(pattern), "*") {
		return pattern == point
	}
	return filepath.Dir(pattern) == filepath.Dir(point) && matchName(filepath.Base(pattern), filepath.Base(point))
}

// unmountAll 卸载挂载点 p，直到挂载表里不再有它（叠加的挂载要卸多次），至多 maxUnmountAttempts 次。
//
// detachOnly 为假时（登记的挂载点，如 Cilium 的 cgroup2）每次先普通卸载，失败（EBUSY）时懒卸载
// （MNT_DETACH，挂载立即从路径上摘下）。为真时（kubelet 给 Pod 的卷挂载，/var/lib/kubelet 下）直接懒
// 卸载：那里可能是服务端已经不可达的 hard NFS 卷，普通卸载会在内核里等服务端；懒卸载不等，摘下之后
// 删掉的只是底下的空挂载点目录，卷里的数据不受影响（kubeadm reset 同样只是把它们摘掉）。
//
// 一次卸载超时（见 unmount）或 ctx 取消就不再试：再调用只会多一个卡在内核里的调用。
func (r *runner) unmountAll(ctx context.Context, p string, detachOnly bool) error {
	var last error
	for range maxUnmountAttempts {
		var err error
		if !detachOnly {
			err = r.unmount(ctx, p, false)
		}
		if detachOnly || (err != nil && !errors.Is(err, errUnmountTimeout) && ctx.Err() == nil) {
			if err2 := r.unmount(ctx, p, true); err2 != nil {
				err = errors.Join(err, err2)
			} else {
				err = nil
			}
		}
		if err != nil {
			last = err
			if errors.Is(err, errUnmountTimeout) || ctx.Err() != nil {
				return fmt.Errorf("%s is not unmounted: %w", p, err)
			}
		}
		table, err := r.env.Mounter.Mounts()
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(table, func(m Mount) bool { return m.Point == p }) {
			return nil
		}
	}
	if last != nil {
		return fmt.Errorf("%s is still mounted after %d attempts: %w", p, maxUnmountAttempts, last)
	}
	return fmt.Errorf("%s is still mounted after %d attempts", p, maxUnmountAttempts)
}

// errUnmountTimeout 表示一次卸载在 CommandTimeout 之内没有返回。
var errUnmountTimeout = errors.New("did not return in time")

// unmount 卸载一次，时限为 CommandTimeout。umount2(2) 不看 ctx，也不像 kubeadm reset 那样是可以杀掉的
// 子进程：卡住的一次调用会让 Reset 永远停在这一步，主机一直是 Releasing。超时算这次卸载失败（调用方
// 跳过这棵子树并报失败）；那次调用留在后台的 goroutine 里，内核返回之后退出。
func (r *runner) unmount(ctx context.Context, p string, detach bool) error {
	done := make(chan error, 1)
	go func() { done <- r.env.Mounter.Unmount(p, detach) }()
	t := time.NewTimer(r.env.CommandTimeout)
	defer t.Stop()
	select {
	case err := <-done:
		return err
	case <-t.C:
		return fmt.Errorf("unmount %s (detach %v): %w within %s", p, detach, errUnmountTimeout, r.env.CommandTimeout)
	case <-ctx.Done():
		return fmt.Errorf("unmount %s: %w", p, ctx.Err())
	}
}

// families 是策略路由的两个地址族。平台只用 IPv4（Cilium 的 IPv6 关着）；IPv6 那一遍尽力而为，主机关了
// IPv6 时只记说明。
var families = []string{"-4", "-6"}

// policyRouting 删登记优先级上的策略路由规则，清空登记的路由表（Cilium 的代理路由：优先级 9、10，
// 表 2004、2005）。
func (r *runner) policyRouting(ctx context.Context) error {
	var errs []error
	fail := func(fam string, err error) {
		if fam == "-6" {
			r.note("IPv6 (best effort): %v", err)
			return
		}
		errs = append(errs, err)
	}
	for _, fam := range families {
		if len(r.plan.IPRulePrefs) > 0 {
			rules, err := r.listRules(ctx, fam)
			if err != nil {
				fail(fam, err)
			}
			for _, pref := range r.plan.IPRulePrefs {
				n := 0
				for _, ru := range rules {
					if ru.Priority == pref {
						n++
					}
				}
				for range n {
					if _, err := r.exec(ctx, 0, nil, "ip", fam, "rule", "delete", "pref", strconv.Itoa(pref)); err != nil {
						fail(fam, err)
						break
					}
					r.changed(EventNetRule, "ip-rule", fam+" pref "+strconv.Itoa(pref))
				}
			}
		}
		for _, t := range r.plan.RouteTables {
			n, err := r.routeCount(ctx, fam, t)
			if err != nil {
				fail(fam, err)
				continue
			}
			if n == 0 {
				continue
			}
			table := strconv.FormatUint(uint64(t), 10)
			if _, err := r.exec(ctx, 0, nil, "ip", fam, "route", "flush", "table", table); err != nil {
				fail(fam, err)
				continue
			}
			r.changed(EventNetRule, "route-table", fam+" table "+table)
		}
	}
	return errors.Join(errs...)
}

func (r *runner) listRules(ctx context.Context, fam string) ([]Rule, error) {
	out, err := r.exec(ctx, 0, nil, "ip", "-json", fam, "rule", "show")
	if err != nil {
		return nil, err
	}
	rules, err := ParseRules(out.Stdout, fam)
	if err != nil {
		return nil, fmt.Errorf("ip %s rule show: %w", fam, err)
	}
	return rules, nil
}

// routeCount 返回路由表里的路由条数；表不存在（内核开了严格的转储检查时 ip 报 “FIB table does not
// exist”）算 0。
func (r *runner) routeCount(ctx context.Context, fam string, t uint32) (int, error) {
	table := strconv.FormatUint(uint64(t), 10)
	out, err := r.exec(ctx, 0, nil, "ip", "-json", fam, "route", "show", "table", table)
	if err != nil {
		if strings.Contains(string(out.Stderr), "table does not exist") {
			return 0, nil
		}
		return 0, err
	}
	n, err := ParseRouteCount(out.Stdout)
	if err != nil {
		return 0, fmt.Errorf("ip %s route show table %s: %w", fam, table, err)
	}
	return n, nil
}

// links 删名字匹配的接口（cilium_*、lxc*）。veth 删一端另一端随之消失，所以删失败时重新列一次，
// 已经不在的不算失败。
func (r *runner) links(ctx context.Context) error {
	if len(r.plan.Links) == 0 {
		return nil
	}
	links, err := r.listLinks(ctx)
	if err != nil {
		return err
	}
	var failed []error
	var failedNames []string
	for _, l := range links {
		if !matchAny(r.plan.Links, l.Name) {
			continue
		}
		if _, err := r.exec(ctx, 0, nil, "ip", "link", "delete", "dev", l.Name); err != nil {
			failed = append(failed, err)
			failedNames = append(failedNames, l.Name)
			continue
		}
		r.changed(EventNetRule, "link", l.Name)
	}
	if len(failed) == 0 {
		return nil
	}
	now, err := r.listLinks(ctx)
	if err != nil {
		return errors.Join(append(failed, err)...)
	}
	var errs []error
	for i, n := range failedNames {
		if slices.ContainsFunc(now, func(l Link) bool { return l.Name == n }) {
			errs = append(errs, failed[i])
		} else {
			r.changed(EventNetRule, "link", n)
		}
	}
	return errors.Join(errs...)
}

// vipAddresses 从任何接口上删掉 <VIP>/32（kube-vip 宣告的形状；lifecycle F-8：VIP 在 kube-vip 停下后可能
// 留在网卡上）。前缀长度不是 32 的同一地址不是 kube-vip 加的，不动。
func (r *runner) vipAddresses(ctx context.Context) error {
	if len(r.plan.VIPs) == 0 {
		return nil
	}
	addrs, err := r.listAddresses(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, a := range addrs {
		if a.Prefix.Bits() != 32 || !slices.Contains(r.plan.VIPs, a.Prefix.Addr()) {
			continue
		}
		if _, err := r.exec(ctx, 0, nil, "ip", "address", "delete", a.Prefix.String(), "dev", a.Link); err != nil {
			errs = append(errs, err)
			continue
		}
		r.changed(EventNetRule, "address", a.Prefix.String()+" dev "+a.Link)
	}
	return errors.Join(errs...)
}

func (r *runner) listAddresses(ctx context.Context) ([]Address, error) {
	out, err := r.exec(ctx, 0, nil, "ip", "-json", "-4", "address", "show")
	if err != nil {
		return nil, err
	}
	addrs, err := ParseAddresses(out.Stdout)
	if err != nil {
		return nil, fmt.Errorf("ip address show: %w", err)
	}
	return addrs, nil
}

// cniFiles 删 CNI 登记的文件与目录（/var/run/cilium、/var/lib/cilium、/opt/cni/bin/cilium-cni、sysctl
// 覆盖文件、/etc/cni/net.d 下 Cilium 写的配置与 .cilium_bak）。/etc/cni/net.d 里别的文件不动。
func (r *runner) cniFiles(ctx context.Context) error {
	return r.removeTargets(ctx, r.plan.CNIFiles)
}

// iptables 删登记的链与 kubelet 的链（见 iptables.go）。
func (r *runner) iptables(ctx context.Context) error {
	var errs []error
	for _, b := range iptablesBackends {
		if b.procNames != "" && !r.legacyTablesPresent(b.procNames) {
			continue
		}
		out, err := r.exec(ctx, 0, nil, b.save())
		if notFound(err) {
			if b.procNames == "" {
				r.note("%s is not installed", b.save())
			}
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		tables, err := ParseIPTablesSave(out.Stdout)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", b.save(), err))
			continue
		}
		var script strings.Builder
		var deleted []IPTablesChain
		for _, t := range tables {
			s, chains := chainDeletion(t, r.plan.IPTablesChains)
			script.WriteString(s)
			for _, c := range chains {
				deleted = append(deleted, IPTablesChain{Backend: b.Name, Table: t.Name, Name: c})
			}
		}
		if script.Len() == 0 {
			continue
		}
		if _, err := r.exec(ctx, 0, []byte(script.String()), b.restore(), "--noflush", "--wait"); err != nil {
			errs = append(errs, err)
			continue
		}
		for _, c := range deleted {
			r.changed(EventNetRule, "iptables-chain", c.String())
		}
	}
	return errors.Join(errs...)
}

// legacyTablesPresent 表示内核里有 legacy 的表（/proc/net/ip_tables_names 不为空）。
func (r *runner) legacyTablesPresent(procNames string) bool {
	data, err := os.ReadFile(r.fs.os(procNames))
	return err == nil && len(strings.TrimSpace(string(data))) > 0
}

// kubeadmFiles 删 kubeadm 拥有的目录树（跳过 /etc/kubernetes/matrspace、node-feature-discovery 与本地卷；
// /var/lib/kubelet 下 kubelet 的卷挂载先卸载）与登记的节点配置，去掉 /etc/hosts 里登记要删的那一段。
// kubelet 或容器可能还在时（workloadsGone），/var/lib/kubelet 那棵树与登记在它下面的项不删、记为失败。
func (r *runner) kubeadmFiles(ctx context.Context) error {
	var errs []error
	kubeletErr := r.workloadsGone(ctx)
	for _, t := range r.plan.Trees {
		if t.Path == kubeletDir && kubeletErr != nil {
			errs = append(errs, fmt.Errorf("%s not removed: %w", t.Path, kubeletErr))
			continue
		}
		rp, err := r.fs.real(t.Path)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		fi, err := r.fs.lstat(rp)
		switch {
		case err != nil:
			errs = append(errs, err)
			continue
		case fi == nil:
			continue
		case fi.Mode()&fs.ModeSymlink != 0:
			// D-04 要求 kubelet 与 etcd 的数据目录是标准路径或挂载点；符号链接指向别处，不跟随，也不删掉
			// 管理员的链接。
			errs = append(errs, fmt.Errorf("%s is a symbolic link; cleanup does not follow it", t.Path))
			continue
		}
		if err := r.removeTree(ctx, rp, t.UnmountBelow, false, r.treeSkip); err != nil {
			errs = append(errs, err)
		}
	}
	nodeFiles := r.plan.NodeFiles
	if kubeletErr != nil {
		nodeFiles = nil
		for _, t := range r.plan.NodeFiles {
			if under(t.Path, kubeletDir) {
				errs = append(errs, fmt.Errorf("%s not removed: %w", t.Path, kubeletErr))
				continue
			}
			nodeFiles = append(nodeFiles, t)
		}
	}
	if err := r.removeTargets(ctx, nodeFiles); err != nil {
		errs = append(errs, err)
	}
	if r.plan.HostsBlock {
		if err := r.removeHostsBlock(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// workloadsGone 核对 kubelet 与容器都已不在，之后才删 /var/lib/kubelet 里的东西、清空本地卷：
// StopKubelet 与 RemoveContainers 都没有失败，而且 kubelet 现在不在运行（systemctl is-active）。删目录树
// 只在开始时读一次挂载表，还在运行的 kubelet 可能随后在 /var/lib/kubelet/pods 下挂上 CSI、NFS 或本地卷
// 的绑定挂载，删目录树就会删进去（重入时丢掉租户的数据）；容器还在时租户可能正往本地卷里写，回收
// 清空的同时又写进新的东西。不满足时返回原因：这一部分不做，Reset 失败，主机上的东西留到下一次 Reset。
func (r *runner) workloadsGone(ctx context.Context) error {
	if len(r.workloadSteps) > 0 {
		names := make([]string, 0, len(r.workloadSteps))
		for _, s := range r.workloadSteps {
			names = append(names, string(s))
		}
		return fmt.Errorf("not run: kubelet or containers may still be present (%s failed)", strings.Join(names, ", "))
	}
	out, err := r.exec(ctx, 0, nil, "systemctl", "is-active", kubeletUnit)
	state := strings.TrimSpace(string(out.Stdout))
	switch state {
	case "inactive", "failed", "unknown":
		return nil
	case "":
		return fmt.Errorf("not run: cannot tell whether kubelet is stopped: %w", err)
	}
	return fmt.Errorf("not run: kubelet is %s", truncate(state, 32))
}

// podLogs 删 kubelet 的 Pod 日志（两种语义；RFC 0004 §11.2 “kubelet 的 Pod 目录”，检查点 1 的 S17）：
// /var/log/pods 里的全部东西，与 /var/log/containers 里 kubelet 建的、指向 /var/log/pods 的符号链接。
//
// kubeadm reset 不碰这两处，安装清单也登记不了。不删的话，前一个集群的租户写到标准输出的东西（口令、
// 个人信息）在回收之后、主机空闲时、先回收再报废之后都留在盘上；主机再被另一个集群认领，那个集群的
// 管理员用挂 /var/log 的特权 DaemonSet 或跟着 /var/log/containers 的日志采集器就能读到，kubelet 回收
// 孤儿日志目录之前一直在。重入同样删：日志属于被删掉的 Pod，新 kubelet 本来也会当孤儿回收。
//
// /var/log/pods 目录本身留下：RHEL 系上它带 container-selinux 的文件上下文，kubelet 重建的目录未必带，
// containerd 就写不进日志；它是挂载点时也只能删里面的东西。它不是目录（符号链接不跟随）、里面有别的
// 挂载点时不删进去，报失败。kubelet 或容器可能还在时一项都不删（workloadsGone）：容器还在写日志，
// kubelet 还在建链接。
//
// 解析后的 /var/log/pods 落在保留的位置里（/var/log 是指向声明的本地卷里的符号链接，例如
// /var/log → /data/vol1/log）时同样不删、报失败：保留的位置从不删，RFC 又要求两种语义都删 Pod 日志，
// 两条冲突只能交给人。不能交给 removeTree：remover 遇到在保留子树里的树根什么都不做、也不报错，这一步
// 就会报成功、日志原样留下（失败放行）；登记项落在保留的位置里时 removeTargetsExempt 也是这样拒绝并
// 报告的。回收时 LocalVolumes 之后会把整个本地卷连同日志清掉，但这一步照样报失败：主机的布局不对，要人
// 看过（重入时本地卷不动，日志就一直在）。
func (r *runner) podLogs(ctx context.Context) error {
	if err := r.workloadsGone(ctx); err != nil {
		return fmt.Errorf("pod logs not removed: %w", err)
	}
	var errs []error
	rp, err := r.fs.real(r.plan.PodLogDir)
	if err != nil {
		errs = append(errs, err)
	} else if fi, err := r.fs.lstat(rp); err != nil {
		errs = append(errs, err)
	} else if fi != nil {
		switch {
		case r.kept(rp):
			errs = append(errs, fmt.Errorf("%s resolves to %s inside a kept location; not removed", r.plan.PodLogDir, rp))
		case fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir():
			errs = append(errs, fmt.Errorf("%s is not a directory (symbolic links are not followed); not removed", r.plan.PodLogDir))
		default:
			if err := r.removeTree(ctx, rp, false, true, r.keep); err != nil {
				errs = append(errs, err)
			}
		}
	}
	links, err := r.containerLogLinks()
	if err != nil {
		errs = append(errs, err)
	}
	for _, l := range links {
		if err := os.Remove(r.fs.os(l)); err != nil && !missing(err) {
			errs = append(errs, err)
			continue
		}
		r.changed(EventFileDelete, "", l)
	}
	return errors.Join(errs...)
}

// containerLogLinks 返回 ContainerLogDir 里 kubelet 建的符号链接（真实路径）：名字以 .log 结尾，链接的
// 目标落在 PodLogDir 之内（只读链接本身，不跟随；相对的目标按链接所在的目录解析）。kubelet 用的是
// 绝对路径的 /var/log/pods/…；/var/log 是指向别处的链接时也认它解析后的位置。别的文件、别的链接不算。
// 目录不存在时没有；是符号链接或不是目录时报错：不跟随，也就核对不了。
//
// 解析后的目录落在保留的位置里时也报错、不列：PodLogs 一步与残留扫描共用这里，一步因此不删保留的
// 位置里的链接（原来逐个 os.Remove，不经 remover 的 skip，会删进声明的本地卷），扫描因此报核对不了，
// 而不是在一步没删的情况下报干净。
func (r *runner) containerLogLinks() ([]string, error) {
	rp, err := r.fs.real(r.plan.ContainerLogDir)
	if err != nil {
		return nil, err
	}
	fi, err := r.fs.lstat(rp)
	switch {
	case err != nil:
		return nil, err
	case fi == nil:
		return nil, nil
	case r.kept(rp):
		return nil, fmt.Errorf("%s resolves to %s inside a kept location; not entered", r.plan.ContainerLogDir, rp)
	case fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir():
		return nil, fmt.Errorf("%s is not a directory (symbolic links are not followed)", r.plan.ContainerLogDir)
	}
	logDirs := []string{r.plan.PodLogDir}
	if resolved, err := r.fs.real(r.plan.PodLogDir); err == nil && resolved != r.plan.PodLogDir {
		logDirs = append(logDirs, resolved)
	}
	names, err := r.fs.entries(rp)
	if err != nil {
		return nil, err
	}
	var out []string
	var errs []error
	for _, n := range names {
		if !strings.HasSuffix(n, ".log") {
			continue
		}
		p := filepath.Join(rp, n)
		fi, err := r.fs.lstat(p)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if fi == nil || fi.Mode()&fs.ModeSymlink == 0 {
			continue
		}
		target, err := os.Readlink(r.fs.os(p))
		if err != nil {
			if !missing(err) {
				errs = append(errs, err)
			}
			continue
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(rp, target)
		}
		target = filepath.Clean(target)
		if slices.ContainsFunc(logDirs, func(d string) bool { return strictlyUnder(target, d) }) {
			out = append(out, p)
		}
	}
	return out, errors.Join(errs...)
}

// kept 表示真实路径 rp 是 Keep 里的一项或在它下面。固定名字的删除项（Pod 日志）要在删之前显式核对：
// remover 与 leftovers 对在保留子树里的树根什么都不做、也不报，那样会把“没删”报成“删了”。
func (r *runner) kept(rp string) bool {
	return slices.ContainsFunc(r.keep, func(k string) bool { return under(rp, k) })
}

func (r *runner) removeHostsBlock() error {
	const hosts = "/etc/hosts"
	p := r.fs.os(hosts)
	fi, err := os.Lstat(p)
	if missing(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", hosts)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	out, changed, err := stripManagedBlock(string(data))
	if err != nil {
		return fmt.Errorf("%s: %w", hosts, err)
	}
	if !changed {
		return nil
	}
	if err := writeFileAtomic(p, []byte(out), fi.Mode().Perm()); err != nil {
		return fmt.Errorf("%s: %w", hosts, err)
	}
	r.changed(EventFileDelete, "", hosts+" (managed block)")
	return nil
}

// images 删 containerd 的 k8s.io 名字空间里的全部镜像（只在回收时），然后同步地做一次垃圾回收。
//
// 删全部，不只是安装清单里登记的（RFC 0004 §11.2 “containerd 的镜像：回收 删”；决定 L-28；lc §9.7.6
// 写成“每个登记的 Image”是收窄，S16）：登记的只有 StageArtifacts 暂存的平台镜像，kubelet 为租户的 Pod
// 拉下的镜像（私有仓库的、按 digest 引用的）从不登记。留下它们，主机回到池里再被另一个集群认领时，
// 那个集群可以用 imagePullPolicy: IfNotPresent 或 Never 不带拉取凭据直接运行前一个租户的私有镜像
// （kubelet 记的拉取凭据随 /var/lib/kubelet 删掉了，留下的镜像就像预装的一样），或者用特权 Pod 读出
// 镜像层。暂存的平台镜像同样删掉，下一次认领之前重新 StageArtifacts（L-28）。
//
// 只删镜像记录不够：镜像层的 blob 与解开的快照要等 containerd 下一次垃圾回收才从磁盘上消失，什么时候
// 回收不由我们定。所以删完镜像再删这个名字空间里的租约（中断的拉取或导入留下的租约让内容一直留着；
// 这时 kubelet 已停、容器已删，没有进行中的拉取），最后经 collectGarbage 同步回收。残留扫描另核对这个
// 名字空间里不再有镜像，也不再有内容（collect、Judge）。
//
// ctr 给出的名字原样作为一个参数（不经 shell，名字里可以有空格）；以 - 开头的会被 ctr 当成选项，不交给
// 它，记为失败（CRI 起的名字不会这样，只能是别人放进来的）。containerd 在而 ctr 不在时删不了，算失败；
// 两者都不在（StageArtifacts 之前）时没有可删的。
func (r *runner) images(ctx context.Context) error {
	out, err := r.exec(ctx, 0, nil, ctrBinary, ctrArgs("images", "list", "--quiet")...)
	if notFound(err) {
		return r.ctrMissing(err, "no images to remove")
	}
	if err != nil {
		return err
	}
	var errs []error
	images := 0
	for _, ref := range outputLines(out.Stdout) {
		if strings.HasPrefix(ref, "-") {
			errs = append(errs, fmt.Errorf("unexpected image name %q from ctr; not removed", truncate(ref, 200)))
			continue
		}
		if _, err := r.exec(ctx, 0, nil, ctrBinary, ctrArgs("images", "delete", ref)...); err != nil {
			errs = append(errs, err)
			continue
		}
		images++
	}
	leases := 0
	out, err = r.exec(ctx, 0, nil, ctrBinary, ctrArgs("leases", "list", "--quiet")...)
	if err != nil {
		errs = append(errs, err)
	} else {
		for _, id := range outputLines(out.Stdout) {
			if !identifierRE(id) {
				errs = append(errs, fmt.Errorf("unexpected lease ID %q from ctr; not removed", truncate(id, 80)))
				continue
			}
			if _, err := r.exec(ctx, 0, nil, ctrBinary, ctrArgs("leases", "delete", id)...); err != nil {
				errs = append(errs, err)
				continue
			}
			leases++
		}
	}
	if err := r.collectGarbage(ctx); err != nil {
		errs = append(errs, err)
	} else {
		r.note("removed %d images and %d leases from the %s namespace; garbage collected", images, leases, k8sNamespace)
	}
	return errors.Join(errs...)
}

// collectGarbage 让 containerd 同步做一次垃圾回收：建一个租约，再带 --sync 删掉它。ctr 删租约时带 --sync，
// 要等 containerd 回收完没有引用的内容与快照（连同磁盘上的 blob 与快照目录）才返回；ctr 没有单独触发
// 回收的命令，删镜像的 --sync 又只在真删了一个镜像时才有，中断之后重跑（镜像已经删光）就没有了。
// 前面已经删掉了这个名字空间里的全部租约，上一次中断留下的同名租约也在其中，所以这里建得出来。
func (r *runner) collectGarbage(ctx context.Context) error {
	if _, err := r.exec(ctx, 0, nil, ctrBinary, ctrArgs("leases", "create", "--id", gcLease)...); err != nil {
		return fmt.Errorf("garbage collection not started: %w", err)
	}
	if _, err := r.exec(ctx, r.env.GCTimeout, nil, ctrBinary, ctrArgs("leases", "delete", "--sync", gcLease)...); err != nil {
		return fmt.Errorf("garbage collection: %w", err)
	}
	return nil
}

// ctrMissing 处理 ctr 不存在：节点运行时（containerd 与 ctr 同属 StageArtifacts 装的运行时）也不在时没有
// containerd 的数据，记说明；containerd 在而 ctr 不在时删不了、也核对不了，返回错误。
func (r *runner) ctrMissing(err error, what string) error {
	installed, ierr := r.containerdInstalled()
	switch {
	case ierr != nil:
		return errors.Join(err, ierr)
	case installed:
		return fmt.Errorf("%s is installed but %s is not: %w", containerdBinary, ctrBinary, err)
	}
	r.note("%s is not installed; %s", ctrBinary, what)
	return nil
}

// containerdInstalled 表示节点运行时装着（containerd 的程序在）。
func (r *runner) containerdInstalled() (bool, error) {
	fi, err := r.fs.lstat(containerdBinary)
	return fi != nil, err
}

// outputLines 按行切开 ctr --quiet 的输出（每行一个名字），去掉空行。名字里可以有空格，所以不按空白切。
func outputLines(b []byte) []string {
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

// stagedArtifacts 删登记的已落盘制品（只在回收时；之后的下一次认领之前会重新 StageArtifacts，决定 L-28）。
// 它们在 agent 的数据目录里，那是 Keep 的一项：这里只对 artifacts/ 之下的路径放开这一项，身份、状态、
// 安装清单与审计照样不进去。
func (r *runner) stagedArtifacts(ctx context.Context) error {
	data, err := r.fs.real(agentDataDir)
	if err != nil {
		return err
	}
	artifacts, err := r.fs.real(agentArtifactsDir)
	if err != nil {
		return err
	}
	return r.removeTargetsExempt(ctx, r.plan.StagedArtifacts, data, artifacts)
}

// localVolumes 删声明的本地卷目录里的内容（只在回收时），目录本身留下。Run 开始之前已经经
// VerifyLocalVolumes 按 D-04 校验过；这里另核对目录存在、不是符号链接、真实路径同样满足 checkLocalVolume，
// 任何一项不满足都不删这一卷。卷里的挂载点不进去（报失败）。kubelet 或容器可能还在时（workloadsGone）
// 一卷都不清。
func (r *runner) localVolumes(ctx context.Context) error {
	if len(r.plan.LocalVolumes) == 0 {
		return nil
	}
	if err := r.workloadsGone(ctx); err != nil {
		return fmt.Errorf("local volumes not wiped: %w", err)
	}
	var errs []error
	for _, lv := range r.plan.LocalVolumes {
		rp, err := r.fs.real(lv)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		fi, err := r.fs.lstat(rp)
		switch {
		case err != nil:
			errs = append(errs, err)
			continue
		case fi == nil:
			r.note("local volume %s does not exist", lv)
			continue
		case fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir():
			errs = append(errs, fmt.Errorf("local volume %s is not a directory (symbolic links are not followed); not wiped", lv))
			continue
		}
		if err := checkLocalVolume(rp); err != nil {
			errs = append(errs, fmt.Errorf("local volume %s resolves to %s: %w; not wiped", lv, rp, err))
			continue
		}
		skip := slices.DeleteFunc(slices.Clone(r.keep), func(k string) bool { return k == rp })
		if err := r.removeTree(ctx, rp, false, true, skip); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// restartContainerd 重启 containerd（清掉它内存里的沙箱与网络状态）。没有装节点运行时的主机跳过。
func (r *runner) restartContainerd(ctx context.Context) error {
	if fi, err := r.fs.lstat(containerdBinary); err == nil && fi == nil {
		r.note("%s is not installed; skipped", containerdBinary)
		return nil
	}
	_, err := r.exec(ctx, 2*r.env.CommandTimeout, nil, "systemctl", "restart", containerdUnit)
	return err
}

// removeTargets 删一组登记的路径：文件（模式只匹配文件，目录不删）与目录（连同内容，跳过保留的子树与
// 挂载点）。
func (r *runner) removeTargets(ctx context.Context, targets []PathTarget) error {
	return r.removeTargetsExempt(ctx, targets, "", "")
}

// removeTargetsExempt 同 removeTargets；另外，真实路径严格在 within 之下的项不受 Keep 里的 exempt 一项
// 约束（回收删 agent 数据目录 artifacts/ 下的制品）。
func (r *runner) removeTargetsExempt(ctx context.Context, targets []PathTarget, exempt, within string) error {
	var errs []error
	for _, t := range targets {
		paths, err := r.fs.expand(t.Path)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, rp := range paths {
			keep := r.keep
			if exempt != "" && strictlyUnder(rp, within) {
				keep = slices.DeleteFunc(slices.Clone(r.keep), func(k string) bool { return k == exempt })
			}
			if slices.ContainsFunc(keep, func(k string) bool { return under(rp, k) }) {
				errs = append(errs, fmt.Errorf("%s resolves to %s inside a kept location; not removed", t.Path, rp))
				continue
			}
			fi, err := r.fs.lstat(rp)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if fi == nil {
				continue
			}
			switch {
			case !t.Dir && fi.IsDir():
				errs = append(errs, fmt.Errorf("%s is registered as a file but is a directory; not removed", rp))
			case t.Dir && fi.Mode()&fs.ModeSymlink != 0:
				errs = append(errs, fmt.Errorf("%s is registered as a directory but is a symbolic link; not followed", rp))
			case !t.Dir || !fi.IsDir():
				if err := os.Remove(r.fs.os(rp)); err != nil && !missing(err) {
					errs = append(errs, err)
					continue
				}
				r.changed(EventFileDelete, "", rp)
			default:
				if err := r.removeTree(ctx, rp, false, false, keep); err != nil {
					errs = append(errs, err)
				}
			}
		}
	}
	return errors.Join(errs...)
}

// removeTree 删目录树 rp（真实路径），不进到 skip 里的子树与挂载点里：unmountBelow 为真时先卸载树里的
// 挂载点（直接懒卸载，见 unmountAll），卸不掉的跳过并报失败；为假时树里的挂载点一律跳过并报失败。rp 本身
// 是挂载点时只删里面的东西。挂载表读不出时不删。挂载表只在开始时读一次，之后才出现的挂载点由删除本身
// 挡住（removeAllSameFS 不进到别的挂载里）。
func (r *runner) removeTree(ctx context.Context, rp string, unmountBelow, keepRoot bool, skip []string) error {
	table, err := r.env.Mounter.Mounts()
	if err != nil {
		return fmt.Errorf("%s not removed: %w", rp, err)
	}
	below, rootIsMount := mountsUnder(table, rp)
	rm := remover{fs: r.fs, skip: slices.Clone(skip)}
	var errs []error
	for _, m := range below {
		if rm.skipped(m) {
			continue
		}
		if !unmountBelow {
			errs = append(errs, fmt.Errorf("%s is a mount point inside %s; not removed", m, rp))
			rm.skip = append(rm.skip, m)
			continue
		}
		if err := r.unmountAll(ctx, m, true); err != nil {
			errs = append(errs, err)
			rm.skip = append(rm.skip, m)
			continue
		}
		r.changed(EventNetRule, "mount", m)
	}
	if err := rm.removeAll(rp, keepRoot || rootIsMount); err != nil {
		errs = append(errs, err)
	}
	for _, p := range rm.removed {
		r.changed(EventFileDelete, "", p)
	}
	return errors.Join(errs...)
}

// writeFileAtomic 写临时文件、fsync、改权限、改名、fsync 目录。
func writeFileAtomic(path string, data []byte, mode fs.FileMode) (err error) {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Chmod(mode); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp, path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	return d.Sync()
}
