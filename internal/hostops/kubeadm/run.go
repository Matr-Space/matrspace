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

package kubeadm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"matrspace.com/matrspace/internal/hostops/cni"
	"matrspace.com/matrspace/internal/hostops/kubevip"
)

// Step 是 Bootstrap 操作在 HostTask 状态里报告的步骤（lc §9.7.4）。FetchData 与 Validate 由主机 agent 的
// 操作在取引导数据与调用 ParseCloudConfig 时报告，Run 报告其余几步（Validate 里另有 Run 自己的前置检查）。
type Step string

// Step 的取值。
const (
	StepFetchData  Step = "FetchData"
	StepValidate   Step = "Validate"
	StepWriteFiles Step = "WriteFiles"
	StepKubeVIP    Step = "KubeVIP"
	StepKubeadm    Step = "Kubeadm"
	StepFinalize   Step = "Finalize"
)

// 主机上的程序（StageArtifacts 安装的，lc §9.7.3 第 4 步）。
const (
	KubeadmBinary = "/usr/local/bin/kubeadm"
	CrictlBinary  = "/usr/local/bin/crictl"
)

// 安装清单的条目种类与类别（lc §9.2.4）。
const (
	KindFile = "File"
	// CategoryKubeadmGenerated 是引导数据写的文件与哨兵：重置时随 /etc/kubernetes、/run/kubeadm、
	// /run/cluster-api 一起删。
	CategoryKubeadmGenerated = "KubeadmGenerated"
	// CategoryNodeConfig 是平台写的节点配置：kube-vip 清单（RFC 0004 §9.3 第 4 条：两次写入都登记）。
	CategoryNodeConfig = "NodeConfig"
	// CategoryCNI 是 CNI 在主机上留下的名字（cni.CleanupSpec.Patterns）：重置时按名字删。
	CategoryCNI = "CNI"
)

// 默认的时限（lc §9.6）。
const (
	DefaultKubeadmTimeout = 20 * time.Minute
	DefaultVIPWaitTimeout = 120 * time.Second
	DefaultPollInterval   = 2 * time.Second
	// executionVerbosity 是调用 kubeadm 时固定的 --v（lc §9.6 “Execution”）。不取引导数据里的级别：那是
	// KubeadmConfigSpec 的 verbosity，hub 的准入策略不管它，能写 KCP 或 KubeadmConfig 的人（或失守的 hub）
	// 都能改。级别到 8 以上时 client-go 打印请求体，kubeadm init 的 bootstrap-token 阶段创建的引导令牌
	// Secret（token-secret 的 base64）就会进输出，而输出要进本地审计与 HostTask 的状态消息；级别高了，
	// 保留的输出末尾也几乎都是请求日志。
	executionVerbosity = 2
)

// nodeIdentityFiles 存在即说明这台主机已经是某个集群的节点：在它们旁边再写一套集群 CA 会换掉活着的集群的
// 密钥，所以 Run 在写任何文件之前先查。正常情况下前置条件（没有绑定，lc §9.7.4）与预检 S-03 已经挡住。
var nodeIdentityFiles = []string{
	"/etc/kubernetes/kubelet.conf",
	"/etc/kubernetes/admin.conf",
	"/etc/kubernetes/super-admin.conf",
	"/etc/kubernetes/manifests/kube-apiserver.yaml",
	"/etc/kubernetes/manifests/etcd.yaml",
}

// Executor 在主机上运行一条命令，返回合并的输出。实现要服从 ctx 的取消。
type Executor interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
}

// Entry 是登记进安装清单的一条（lc §9.2.4 的 Item；Op 由主机 agent 的操作层补上）。Kind 是 KindFile，或者
// （类别 CNI 时）cni.Pattern 的种类；CNI 的条目是名字模式，没有摘要，登记时主机上通常还没有它们。
type Entry struct {
	Kind     string
	Path     string
	Category string
	Digest   string
}

// Recorder 登记本包写到主机上的东西。主机 agent 用安装清单（internal/hostagent/inventory）实现它。
type Recorder interface {
	Record(ctx context.Context, e Entry) error
}

// EndpointProbe 检查控制面端点的 /readyz。
type EndpointProbe interface {
	Readyz(ctx context.Context, endpoint string, caPEM []byte) error
}

// Env 是 Run 对主机的全部依赖。
type Env struct {
	// Root 是主机根目录，生产为 "/"；测试里换成临时目录。只影响文件，不影响 Exec 运行的命令。
	Root string
	// Exec 运行 kubeadm 与 crictl。
	Exec Executor
	// Recorder 登记写下的文件。
	Recorder Recorder
	// Probe 检查端点；为空时用 HTTPS 的 /readyz（HTTPSProbe）。
	Probe EndpointProbe
	// Progress 报告步骤，可以为空。
	Progress func(step Step, message string)
	// KubeadmTimeout 是 kubeadm init/join 的时限，默认 20 分钟。
	KubeadmTimeout time.Duration
	// VIPWaitTimeout 是首台控制面换 kubeconfig 后等 kube-vip 重启、端点恢复的时限，默认 120 秒。
	VIPWaitTimeout time.Duration
	// PollInterval 是等待时的轮询间隔，默认 2 秒。
	PollInterval time.Duration
}

// RunOptions 是 Bootstrap 操作里与 kubeadm 配置无关的参数。
type RunOptions struct {
	// KubeVIP 只在控制面且端点方式为 KubeVIPARP 时给出（lc §6.6 BootstrapOp.kubeVIP）。
	KubeVIP *kubevip.Config
	// CNI 是成员集群所选 CNI 的适配器（1.0 只有 cni/cilium），必填。Run 在 kubeadm 运行之前把它的
	// CleanupNames 按 Patterns 登记进安装清单（类别 CNI，lc §9.2.4）：CNI 之后由 provider 装进成员集群，
	// 它在主机上留下的接口、规则与文件只有登记过，重置的“只删登记项”才覆盖得到。
	CNI cni.Adapter
}

// Result 是一次成功的引导。主机 agent 据此建立绑定（lc §9.2.2）。
type Result struct {
	Mode     Mode
	NodeName string
	// KubeadmOutput 是 kubeadm 输出的末尾，令牌与证书密钥已经抹去，进本地审计。
	KubeadmOutput string
}

// Run 执行一份 Plan（lc §9.6 “Execution”）：
//
//  1. 前置检查：Plan 仍满足解析契约（Plan.Validate）；kube-vip 参数与端点一致；CNI 适配器的名字合规；
//     主机上还没有节点身份；已落盘的 kubeadm 是 Machine 的版本；
//  2. 写文件（权限按引导数据，属主 root），逐个登记；登记 CNI 的名字模式；
//  3. 首台控制面且用 kube-vip：先写引用 super-admin.conf 的清单（RFC 0004 §9.3 第 1 步）；
//  4. kubeadm init|join --config <补全后的配置> --ignore-preflight-errors=<L-25> --v=2，时限 20 分钟；
//  5. 首台控制面：清单换成 admin.conf，等 kube-vip 重启、端点的 /readyz 恢复，至多 120 秒（第 2 步）；
//     其余控制面：join 成功后才写 admin.conf 的清单（lc L-9：join 之前 admin.conf 还不存在，kubeadm 的 join
//     预检也要求 manifests 目录为空）；
//  6. 写哨兵文件。
//
// 失败时不回滚已经写下的文件：Bootstrap 失败后不重试，由管理员删 Machine 触发 Reset(Reentry)，
// 白名单清理会删掉它们（RFC 0004 §5.5）。
func Run(ctx context.Context, env Env, plan *Plan, o RunOptions) (*Result, error) {
	r, err := newRunner(env, plan, o)
	if err != nil {
		return nil, err
	}
	return r.run(ctx)
}

type runner struct {
	env         Env
	plan        *Plan
	vip         *kubevip.Config
	superConf   []byte
	adminConf   []byte
	cniPatterns []cni.Pattern
}

func newRunner(env Env, plan *Plan, o RunOptions) (*runner, error) {
	if plan == nil {
		return nil, errors.New("kubeadm: nil plan")
	}
	// Run 不信任传进来的 Plan：它可能被调用方改过，或者是从存储里读回的。
	if err := plan.Validate(); err != nil {
		return nil, err
	}
	if o.CNI == nil {
		return nil, errors.New("kubeadm: RunOptions.CNI is required; the CNI's host names are registered at Bootstrap")
	}
	if err := cni.Validate(o.CNI); err != nil {
		return nil, err
	}
	if env.Exec == nil || env.Recorder == nil {
		return nil, errors.New("kubeadm: Env.Exec and Env.Recorder are required")
	}
	if env.Root == "" || !filepath.IsAbs(env.Root) {
		return nil, fmt.Errorf("kubeadm: root %q is not an absolute path", env.Root)
	}
	if env.Probe == nil {
		env.Probe = HTTPSProbe{}
	}
	if env.KubeadmTimeout <= 0 {
		env.KubeadmTimeout = DefaultKubeadmTimeout
	}
	if env.VIPWaitTimeout <= 0 {
		env.VIPWaitTimeout = DefaultVIPWaitTimeout
	}
	if env.PollInterval <= 0 {
		env.PollInterval = DefaultPollInterval
	}
	r := &runner{env: env, plan: plan, vip: o.KubeVIP, cniPatterns: o.CNI.CleanupNames().Patterns()}
	if r.vip != nil {
		if !plan.Mode.ControlPlane() {
			return nil, fmt.Errorf("kubeadm: kube-vip is only written on control planes, but the plan is %s", plan.Mode)
		}
		// 清单在写任何文件之前生成，参数不合法时什么也不写。
		var err error
		if r.superConf, err = kubevip.Manifest(*r.vip, kubevip.SuperAdmin); err != nil {
			return nil, err
		}
		if r.adminConf, err = kubevip.Manifest(*r.vip, kubevip.Admin); err != nil {
			return nil, err
		}
		// kube-vip 宣告的地址必须就是 kubeadm 用的控制面端点，否则 VIP 宣告了也没人用，端点却连不上。
		if ep := r.vip.Endpoint(); ep != plan.Endpoint {
			return nil, fmt.Errorf("kubeadm: kube-vip announces %s but the bootstrap data uses control plane endpoint %s", ep, plan.Endpoint)
		}
	}
	return r, nil
}

func (r *runner) progress(step Step, format string, args ...any) {
	if r.env.Progress != nil {
		r.env.Progress(step, fmt.Sprintf(format, args...))
	}
}

func (r *runner) run(ctx context.Context) (*Result, error) {
	r.progress(StepValidate, "checking host state and staged kubeadm")
	if err := r.precheck(ctx); err != nil {
		return nil, err
	}

	r.progress(StepWriteFiles, "writing %d files from the bootstrap data and registering %d CNI names", len(r.plan.Files), len(r.cniPatterns))
	for _, f := range r.plan.Files {
		if err := r.writeAndRecord(ctx, f.Path, f.Content, f.Mode, CategoryKubeadmGenerated); err != nil {
			return nil, err
		}
	}
	// CNI 的名字在 kubeadm 之前登记：kubeadm 失败后的 Reset(Reentry) 照样按它们清理，名字不在主机上时
	// 清理什么也不做。
	for _, p := range r.cniPatterns {
		if err := r.env.Recorder.Record(ctx, Entry{Kind: p.Kind, Path: p.Path, Category: CategoryCNI}); err != nil {
			return nil, fmt.Errorf("record %s %s: %w", p.Kind, p.Path, err)
		}
	}

	if r.vip != nil && r.plan.Mode == ModeInit {
		r.progress(StepKubeVIP, "writing the kube-vip manifest with super-admin.conf for kubeadm init")
		if err := r.writeAndRecord(ctx, kubevip.ManifestPath, r.superConf, kubevip.ManifestMode, CategoryNodeConfig); err != nil {
			return nil, err
		}
	}

	action := "join"
	if r.plan.Mode == ModeInit {
		action = "init"
	}
	r.progress(StepKubeadm, "running kubeadm %s", action)
	out, err := r.kubeadm(ctx, action)
	if err != nil {
		return nil, err
	}

	if r.vip != nil {
		if r.plan.Mode == ModeInit {
			r.progress(StepKubeVIP, "switching kube-vip to admin.conf and waiting for %s", r.plan.Endpoint)
			if err := r.switchKubeVIP(ctx); err != nil {
				return nil, err
			}
		} else {
			r.progress(StepKubeVIP, "writing the kube-vip manifest after kubeadm join")
			if err := r.writeAndRecord(ctx, kubevip.ManifestPath, r.adminConf, kubevip.ManifestMode, CategoryNodeConfig); err != nil {
				return nil, err
			}
		}
	}

	r.progress(StepFinalize, "writing the bootstrap sentinel")
	// CABPK 的 runcmd 用 echo success > 写它（umask 022 下是 0644）。
	if err := r.writeAndRecord(ctx, SentinelPath, []byte("success\n"), 0o644, CategoryKubeadmGenerated); err != nil {
		return nil, err
	}
	return &Result{Mode: r.plan.Mode, NodeName: r.plan.NodeName, KubeadmOutput: out}, nil
}

// precheck 是写任何文件之前的检查。
func (r *runner) precheck(ctx context.Context) error {
	for _, p := range nodeIdentityFiles {
		if _, err := os.Lstat(r.hostPath(p)); err == nil {
			return fmt.Errorf("kubeadm: %s exists; this host already has a Kubernetes node identity and must be reset first", p)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("kubeadm: check %s: %w", p, err)
		}
	}
	// 决定 H-6：join 的引导数据里没有版本，主机按 Machine.spec.version 用已落盘的二进制；版本不对就不引导。
	out, err := r.env.Exec.Run(ctx, KubeadmBinary, "version", "-o", "short")
	if err != nil {
		return fmt.Errorf("kubeadm: cannot run staged kubeadm: %w: %s", err, tail(redact(out), 512))
	}
	if got := strings.TrimSpace(string(out)); got != r.plan.KubernetesVersion {
		return fmt.Errorf("kubeadm: staged kubeadm is %q but the Machine version is %s; stage the matching host binaries first", got, r.plan.KubernetesVersion)
	}
	return nil
}

// KubeadmArgs 返回调用 kubeadm 的参数（不含程序名）。冗长级别总是 executionVerbosity，与 plan.Verbosity 无关。
func KubeadmArgs(plan *Plan) []string {
	action := "join"
	if plan.Mode == ModeInit {
		action = "init"
	}
	return []string{
		action, "--config", plan.ConfigPath,
		"--ignore-preflight-errors=" + strings.Join(IgnorePreflightErrors, ","),
		"--v=" + strconv.Itoa(executionVerbosity),
	}
}

func (r *runner) kubeadm(ctx context.Context, action string) (string, error) {
	kctx, cancel := context.WithTimeout(ctx, r.env.KubeadmTimeout)
	defer cancel()
	out, err := r.env.Exec.Run(kctx, KubeadmBinary, KubeadmArgs(r.plan)...)
	summary := tail(redact(out), 4096)
	if err != nil {
		if kctx.Err() != nil && ctx.Err() == nil {
			return summary, fmt.Errorf("kubeadm %s did not finish within %s: %s", action, r.env.KubeadmTimeout, summary)
		}
		return summary, fmt.Errorf("kubeadm %s failed: %w: %s", action, err, summary)
	}
	return summary, nil
}

// switchKubeVIP 把首台控制面的 kube-vip 从 super-admin.conf 换到 admin.conf（RFC 0004 §9.3 第 2 步），
// 等 kubelet 用新清单重建 kube-vip、端点的 /readyz 恢复。kubeadm init 成功意味着 kube-vip 正在持有 VIP
// （init 经控制面端点上传配置），所以先记下已有的 kube-vip Pod：换清单之后，出现一个运行着的、属于别的
// Pod 的 kube-vip 容器才算重启过，再查端点，免得旧的 kube-vip 还没停就被当成成功。
//
// 比的是 Pod 而不是容器：旧 Pod 的容器自己重启（崩溃、丢了租约后退出）也会换容器 ID，却仍引用
// super-admin.conf。kubelet 按清单内容算静态 Pod 的 UID，清单一换 UID 就变，同一个 Pod 里容器重启 UID 不变。
// 换之前列出所有状态的容器，旧 Pod 恰好在重启、没有运行中的容器时也记得住它。首台控制面时集群里没有
// 别的控制面，VIP 只能在本机，端点可达就是“VIP 仍在本机”。
func (r *runner) switchKubeVIP(ctx context.Context) error {
	before, err := r.kubeVIPPods(ctx, false)
	if err != nil {
		return fmt.Errorf("kube-vip: cannot list containers before the kubeconfig switch: %w", err)
	}
	if err := r.writeAndRecord(ctx, kubevip.ManifestPath, r.adminConf, kubevip.ManifestMode, CategoryNodeConfig); err != nil {
		return err
	}
	ca, ok := r.plan.File(PKIDir + "/ca.crt")
	if !ok {
		return errors.New("kube-vip: the plan has no cluster CA to verify the endpoint with")
	}
	wctx, cancel := context.WithTimeout(ctx, r.env.VIPWaitTimeout)
	defer cancel()
	restarted := false
	last := errors.New("no check has completed yet")
	for {
		if !restarted {
			pods, err := r.kubeVIPPods(wctx, true)
			switch {
			case err != nil:
				last = err
			case slices.ContainsFunc(pods, func(uid string) bool { return !slices.Contains(before, uid) }):
				restarted = true
			default:
				last = errors.New("kube-vip has not been restarted with admin.conf yet")
			}
		}
		if restarted {
			if err := r.env.Probe.Readyz(wctx, r.plan.Endpoint, ca.Content); err == nil {
				return nil
			} else {
				last = err
			}
		}
		select {
		case <-wctx.Done():
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("kube-vip: endpoint %s not ready within %s after switching to admin.conf: %w", r.plan.Endpoint, r.env.VIPWaitTimeout, last)
		case <-time.After(r.env.PollInterval):
		}
	}
}

// podUIDLabel 是 kubelet 给每个容器打的 Pod UID 标签。
const podUIDLabel = "io.kubernetes.pod.uid"

// kubeVIPPods 返回 kube-vip 容器（kube-system 里名为 kube-vip 的容器）所属的 Pod UID，去重。running 为真时
// 只看运行中的容器，否则看所有状态的容器。
func (r *runner) kubeVIPPods(ctx context.Context, running bool) ([]string, error) {
	args := []string{"--runtime-endpoint", CRISocket, "ps",
		"--name", "^" + kubevip.PodName + "$", "--label", "io.kubernetes.pod.namespace=kube-system"}
	if running {
		args = append(args, "--state", "running")
	} else {
		args = append(args, "--all")
	}
	out, err := r.env.Exec.Run(ctx, CrictlBinary, append(args, "-o", "json")...)
	if err != nil {
		return nil, fmt.Errorf("crictl ps: %w: %s", err, tail(string(out), 512))
	}
	var list struct {
		Containers []struct {
			ID     string            `json:"id"`
			Labels map[string]string `json:"labels"`
		} `json:"containers"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("crictl ps: unexpected output: %w", err)
	}
	var uids []string
	for _, c := range list.Containers {
		uid := c.Labels[podUIDLabel]
		if uid == "" {
			// kubelet 建的容器总带这个标签；没有就判断不了它属于哪个 Pod，不猜。
			return nil, fmt.Errorf("crictl ps: kube-vip container %s has no %s label", c.ID, podUIDLabel)
		}
		if !slices.Contains(uids, uid) {
			uids = append(uids, uid)
		}
	}
	return uids, nil
}

func (r *runner) hostPath(p string) string {
	return filepath.Join(r.env.Root, filepath.FromSlash(p))
}

// writeAndRecord 原子地写一个文件（临时文件、fsync、改权限、rename、fsync 目录），写成之后登记。先写后登记：
// 这些路径都在重置的白名单目录里，登记缺一条不会留下删不掉的东西；反过来登记了一个没写成的文件，预检
// S-05 会报告“清单与实际不符”。
func (r *runner) writeAndRecord(ctx context.Context, p string, data []byte, mode fs.FileMode, category string) error {
	// Plan.Validate 已经按路径表查过；这里只守住一条：路径是干净的绝对路径，拼到 Root 下不会跑出 Root。
	if !path.IsAbs(p) || path.Clean(p) != p {
		return fmt.Errorf("write %s: not a clean absolute path", p)
	}
	full := r.hostPath(p)
	dirMode := fs.FileMode(0o755)
	// kubeadm 自己建 manifests 目录时用 0700（WriteStaticPodToDisk）；先于它建的也一样。
	if filepath.Dir(p) == filepath.Dir(kubevip.ManifestPath) {
		dirMode = 0o700
	}
	if err := ensureDir(filepath.Dir(full), dirMode); err != nil {
		return fmt.Errorf("write %s: %w", p, err)
	}
	if err := writeFileAtomic(full, data, mode); err != nil {
		return fmt.Errorf("write %s: %w", p, err)
	}
	sum := sha256.Sum256(data)
	if err := r.env.Recorder.Record(ctx, Entry{Kind: KindFile, Path: p, Category: category, Digest: "sha256:" + hex.EncodeToString(sum[:])}); err != nil {
		return fmt.Errorf("record %s: %w", p, err)
	}
	return nil
}

// ensureDir 建目录：上级目录 0755，最后一级用 mode。已经存在的目录不改权限。
func ensureDir(dir string, mode fs.FileMode) error {
	if _, err := os.Stat(dir); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	if err := os.Mkdir(dir, mode); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}

// writeFileAtomic 写临时文件（创建时就是 0600，私钥没有更宽的窗口），fsync，改成目标权限，rename，再 fsync
// 目录：主机在任何时刻断电，路径上要么是旧文件，要么是完整的新文件。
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

// tail 返回 s 的最后 n 个字节（从一个完整的行开始）。
func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	s = s[len(s)-n:]
	if i := strings.IndexByte(s, '\n'); i >= 0 && i < len(s)-1 {
		s = s[i+1:]
	}
	return "…" + s
}
