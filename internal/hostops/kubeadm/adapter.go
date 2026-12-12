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
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"regexp"
	"slices"

	"k8s.io/apimachinery/pkg/util/validation"
)

// 引导数据 Secret 的 format（CABPK 的 bootstrapv1.Format）。
const (
	FormatCloudConfig = "cloud-config"
	FormatIgnition    = "ignition"
)

// MaxBootstrapDataBytes 是引导数据的上限。它来自一个 Secret，Secret 本身不超过 1 MiB。
const MaxBootstrapDataBytes = 1 << 20

// 主机上的路径与固定值（RFC 0004 §5.6；lc §9.6、L-25）。
const (
	// InitConfigPath 是首台控制面的 kubeadm 配置（ClusterConfiguration 与 InitConfiguration）。
	InitConfigPath = "/run/kubeadm/kubeadm.yaml"
	// JoinConfigPath 是其余节点的 kubeadm 配置（JoinConfiguration）。
	JoinConfigPath = "/run/kubeadm/kubeadm-join-config.yaml"
	// PlaceholderPath 是 CABPK 用来建出 /run/cluster-api 的占位文件。
	PlaceholderPath = "/run/cluster-api/placeholder"
	// SentinelPath 是引导成功的哨兵文件：CABPK 的 runcmd 在 kubeadm 成功后写它，适配器不执行 runcmd，
	// 由 Run 在同样的时机写。
	SentinelPath = "/run/cluster-api/bootstrap-success.complete"
	// PKIDir 是 kubeadm 的证书目录（certificatesDir 的默认值，也是 RFC 路径表里的目录）。
	PKIDir = "/etc/kubernetes/pki"
	// CRISocket 是 containerd 的 CRI 端点（StageArtifacts 装的 containerd，lc §9.7.3）。
	CRISocket = "unix:///run/containerd/containerd.sock"
	// ImageRepository 是系统镜像的规范仓库：镜像以规范名钉住导入，成员不配镜像源（lc L-4）。
	ImageRepository = "registry.k8s.io"
	// ProviderIDPrefix 是 kubelet --provider-id 的前缀，后接主机 ID（RFC 0004 §5.6 确定性补全）。
	ProviderIDPrefix = "matr-host://"
	// ImagePullPolicy 是离线节点上 kubeadm 的拉取策略（lc L-25）。
	ImagePullPolicy = "Never"
	// EtcdDataDir 是内置 etcd 的数据目录（kubeadm 默认值；清理白名单按它删）。
	EtcdDataDir = "/var/lib/etcd"
	// KubeProxyPhase 是 init 必须跳过的阶段：Cilium 替代 kube-proxy（RFC 0004 §8.1，lc L-25）。
	KubeProxyPhase = "addon/kube-proxy"
)

// IgnorePreflightErrors 是调用 kubeadm 时忽略的预检项：宿主依赖不含 conntrack、socat 等（决定 T-2），
// kubeadm 对它们的检查只告警；与 alpha 离线 hub 的 install.sh 相同（lc L-25）。
var IgnorePreflightErrors = []string{
	"FileExisting-conntrack", "FileExisting-socat", "FileExisting-ethtool",
	"FileExisting-tc", "FileExisting-ebtables", "FileExisting-iptables",
}

// pkiFiles 是控制面引导数据里 CABPK 写的证书与密钥（RFC 0004 §5.6 路径表；CABPK v1.15.0
// util/secret Certificates.AsFiles 的顺序与权限：证书 0640，私钥 0600）。工作节点一个也不该有。
var pkiFiles = []pkiFile{
	{PKIDir + "/ca.crt", pemCertificate},
	{PKIDir + "/ca.key", pemPrivateKey},
	{PKIDir + "/etcd/ca.crt", pemCertificate},
	{PKIDir + "/etcd/ca.key", pemPrivateKey},
	{PKIDir + "/front-proxy-ca.crt", pemCertificate},
	{PKIDir + "/front-proxy-ca.key", pemPrivateKey},
	{PKIDir + "/sa.pub", pemPublicKey},
	{PKIDir + "/sa.key", pemPrivateKey},
}

type pkiFile struct {
	path string
	kind pemKind
}

// forbiddenPrefixes 下的路径任何时候都拒绝（RFC 0004 §5.6 第 3 条）：写进 manifests 的就是以 root 运行的
// 静态 Pod；matrspace 是平台配置目录（§15.3）。
var forbiddenPrefixes = []string{"/etc/kubernetes/manifests/", "/etc/kubernetes/matrspace/"}

// Mode 是引导数据对应的 kubeadm 动作。
type Mode string

// Mode 的取值。
const (
	// ModeInit 是首台控制面的 kubeadm init。
	ModeInit Mode = "Init"
	// ModeJoinControlPlane 是其余控制面的 kubeadm join（JoinConfiguration 带 controlPlane）。
	ModeJoinControlPlane Mode = "JoinControlPlane"
	// ModeJoinWorker 是工作节点的 kubeadm join。
	ModeJoinWorker Mode = "JoinWorker"
)

// ControlPlane 报告这种动作是否在控制面上。
func (m Mode) ControlPlane() bool { return m == ModeInit || m == ModeJoinControlPlane }

// Taint 是 kubelet 注册节点时带的污点（Host.spec.nodeAttributes.taints）。
type Taint struct {
	Key    string `json:"key"`
	Value  string `json:"value,omitempty"`
	Effect string `json:"effect"`
}

// String 返回 kubelet --register-with-taints 的写法：key[=value]:effect。
func (t Taint) String() string {
	if t.Value == "" {
		return t.Key + ":" + t.Effect
	}
	return t.Key + "=" + t.Value + ":" + t.Effect
}

// AdapterOptions 是解析与补全用到的、来自 Bootstrap 操作与 Host 的参数（lc §6.6 BootstrapOp）。
// 这些值同样来自 hub，进补全之前逐项校验。
type AdapterOptions struct {
	// AllowCustomCommands 对应池的 allowCustomCommands。v0.3.0 只支持 false（CEL 拒绝 true，lc §1.2），
	// 为 true 时直接报参数错误，不去执行用户命令。
	AllowCustomCommands bool
	// ControlPlane 是操作声明的角色；与引导数据判出的角色不同即拒绝。
	ControlPlane bool
	// KubernetesVersion 是该 Machine 的 spec.version（决定 H-6），例如 v1.36.8。init 的 ClusterConfiguration
	// 必须是同一个版本；Run 用它核对已落盘的 kubeadm。
	KubernetesVersion string
	// EtcdImageTag 是版本元组里的 etcd 镜像 tag（RFC 0004 §8.2；lc L-6）。
	EtcdImageTag string
	// NodeName 是 Host.spec.hostname，也是节点名。
	NodeName string
	// HostID 是主机 ID（UUID），进 provider-id。
	HostID string
	// NodeIP 是预检 N-02 选定的节点 IP（IPv4）。
	NodeIP string
	// NodeLabels 是 Host.spec.nodeAttributes.labels，只能是 kubelet 可以自设的标签（RFC 0004 §11.4）。
	NodeLabels map[string]string
	// NodeTaints 是 Host.spec.nodeAttributes.taints。
	NodeTaints []Taint
}

// File 是要写到主机上的一个文件。
type File struct {
	// Path 是主机上的绝对路径。
	Path string
	// Mode 是文件权限。属主总是 root（主机 agent 以 root 运行）。
	Mode fs.FileMode
	// Content 是解码后的内容；kubeadm 配置文件是补全之后的内容。
	Content []byte
}

// Plan 是一份校验并补全过的引导数据。
type Plan struct {
	// Mode 是 kubeadm 动作。
	Mode Mode
	// Files 是要写的文件，顺序同引导数据里的 write_files。
	Files []File
	// ConfigPath 是 kubeadm --config 的路径（InitConfigPath 或 JoinConfigPath）。
	ConfigPath string
	// Endpoint 是控制面端点 host:port：init 取 controlPlaneEndpoint，join 取发现用的 apiServerEndpoint。
	Endpoint string
	// KubernetesVersion 是 AdapterOptions 给出的版本。
	KubernetesVersion string
	// NodeName 是补全后的节点名。
	NodeName string
	// Verbosity 是 runcmd 里 kubeadm 的冗长级别，没有时为 -1。只作记录：Run 总用 --v=2（executionVerbosity），
	// 引导数据定不了 kubeadm 的日志级别。
	Verbosity int
}

// File 返回路径为 p 的文件。
func (p *Plan) File(path string) (File, bool) {
	i := slices.IndexFunc(p.Files, func(f File) bool { return f.Path == path })
	if i < 0 {
		return File{}, false
	}
	return p.Files[i], true
}

// Validate 核对 Plan 仍是 ParseCloudConfig 能产生的形状，Run 在写任何文件之前调用它。Plan 的字段是导出的，
// 主机 agent 可能把它存下来跨重启再用，也可能在调用 Run 之前改过；解析契约（RFC 0004 §5.6）的保证不能只靠
// “Plan 只来自 ParseCloudConfig”。这里不重做 kubeadm 配置的约束与补全（那要原始引导数据与参数），只核对
// 决定往主机哪里写、写成什么权限、调用哪份配置的几项：路径在 RFC 的精确路径表里且不在禁止前缀下、不重复，
// 权限不超过 0640、私钥只有属主可读，配置文件与模式一致，CA 文件随角色，端点、版本与节点名的写法。
func (p *Plan) Validate() error {
	bad := func(format string, args ...any) error {
		return fmt.Errorf("kubeadm: invalid plan: "+format, args...)
	}
	var configPath, otherConfig string
	switch p.Mode {
	case ModeInit:
		configPath, otherConfig = InitConfigPath, JoinConfigPath
	case ModeJoinControlPlane, ModeJoinWorker:
		configPath, otherConfig = JoinConfigPath, InitConfigPath
	default:
		return bad("mode %q is not %s, %s or %s", p.Mode, ModeInit, ModeJoinControlPlane, ModeJoinWorker)
	}
	if p.ConfigPath != configPath {
		return bad("config path %q does not match mode %s (want %s)", p.ConfigPath, p.Mode, configPath)
	}
	if err := checkHostPort(p.Endpoint, "endpoint"); err != nil {
		return bad("%s", rejectDetail(err))
	}
	if !versionPattern.MatchString(p.KubernetesVersion) {
		return bad("kubernetes version %q is not a version like v1.36.8", p.KubernetesVersion)
	}
	if errs := validation.IsDNS1123Label(p.NodeName); len(errs) > 0 {
		return bad("node name %q is not a DNS-1123 label", p.NodeName)
	}
	seen := map[string]bool{}
	for i, f := range p.Files {
		if err := checkFilePath(f.Path, fmt.Sprintf("files[%d]", i)); err != nil {
			return bad("%s", rejectDetail(err))
		}
		if seen[f.Path] {
			return bad("%s is listed twice", f.Path)
		}
		seen[f.Path] = true
		if f.Mode&^maxPermissions != 0 {
			return bad("%s has mode %#o, which exceeds %#o", f.Path, f.Mode, maxPermissions)
		}
		if len(f.Content) > maxFileBytes {
			return bad("%s is %d bytes, over the %d byte limit", f.Path, len(f.Content), maxFileBytes)
		}
	}
	if !seen[configPath] {
		return bad("the kubeadm configuration %s is missing", configPath)
	}
	if seen[otherConfig] {
		return bad("the plan carries both init and join configurations")
	}
	for _, pf := range pkiFiles {
		f, ok := p.File(pf.path)
		switch {
		case p.Mode.ControlPlane() && !ok:
			return bad("%s is missing; a control plane needs the cluster CA files", pf.path)
		case !p.Mode.ControlPlane() && ok:
			return bad("a worker must not receive %s", pf.path)
		case ok && pf.kind == pemPrivateKey && f.Mode&0o077 != 0:
			return bad("private key %s has mode %#o; it must not be readable by group or others", pf.path, f.Mode)
		}
	}
	return nil
}

// rejectDetail 取拒绝的字段与原因，不带 “bootstrap data rejected” 的前缀（Plan 不是引导数据）。
func rejectDetail(err error) string {
	var re *RejectError
	if errors.As(err, &re) {
		if re.Field == "" {
			return re.Detail
		}
		return re.Field + ": " + re.Detail
	}
	return err.Error()
}

// Rule 是拒绝所依据的规则，稳定的英文名，进 HostTask 的状态消息。
type Rule string

// Rule 的取值。
const (
	// RuleOptions：操作或主机给出的参数本身不合法（任务的 InvalidParameters）。
	RuleOptions Rule = "Options"
	// RuleInput：引导数据不是合法的、大小在上限内的 YAML（重复键、类型不对也算）。
	RuleInput Rule = "Input"
	// RuleFormat：解析契约第 1 条，format 不是 cloud-config。
	RuleFormat Rule = "Format"
	// RuleTopLevelKey：第 2 条，顶层出现了 write_files、runcmd 以外的键，或缺了其中之一。
	RuleTopLevelKey Rule = "TopLevelKey"
	// RuleWriteFiles：第 3 条，write_files 的条目、路径、编码或权限不合规。
	RuleWriteFiles Rule = "WriteFiles"
	// RuleRunCmd：第 4 条，runcmd 不是恰好一条固定形式的 kubeadm 命令。
	RuleRunCmd Rule = "RunCmd"
	// RuleKubeadmConfig：kubeadm 配置的文档、apiVersion、kind 或字段类型不对。
	RuleKubeadmConfig Rule = "KubeadmConfig"
	// RuleConstraint：kubeadm 配置违反约束表（镜像仓库、etcd、extraArgs、extraVolumes、skipPhases 等）。
	RuleConstraint Rule = "Constraint"
	// RuleCompletion：模板显式填了与确定性补全不同的值。
	RuleCompletion Rule = "Completion"
)

// RejectError 是适配器拒绝一份引导数据（或一组参数）的原因。Detail 不含引导数据里的密钥、令牌与证书内容。
type RejectError struct {
	Rule   Rule
	Field  string
	Detail string
}

func (e *RejectError) Error() string {
	if e.Field == "" {
		return fmt.Sprintf("bootstrap data rejected (%s): %s", e.Rule, e.Detail)
	}
	return fmt.Sprintf("bootstrap data rejected (%s): %s: %s", e.Rule, e.Field, e.Detail)
}

func reject(rule Rule, field, format string, args ...any) error {
	return &RejectError{Rule: rule, Field: field, Detail: fmt.Sprintf(format, args...)}
}

var (
	versionPattern = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)
	hostIDPattern  = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	etcdTagPattern = regexp.MustCompile(`^\d+\.\d+\.\d+-\d+$`)
)

// validate 检查参数。它们会进 kubeadm 配置与 kubelet 参数，所以和引导数据一样严格。
func (o AdapterOptions) validate() error {
	if o.AllowCustomCommands {
		return reject(RuleOptions, "allowCustomCommands", "custom bootstrap commands are not supported in v0.3.0")
	}
	if !versionPattern.MatchString(o.KubernetesVersion) {
		return reject(RuleOptions, "kubernetesVersion", "%q is not a version like v1.36.8", o.KubernetesVersion)
	}
	if !etcdTagPattern.MatchString(o.EtcdImageTag) {
		return reject(RuleOptions, "etcdImageTag", "%q is not an etcd image tag like 3.6.17-0", o.EtcdImageTag)
	}
	if errs := validation.IsDNS1123Label(o.NodeName); len(errs) > 0 {
		return reject(RuleOptions, "nodeName", "%q is not a DNS-1123 label", o.NodeName)
	}
	if !hostIDPattern.MatchString(o.HostID) {
		return reject(RuleOptions, "hostID", "%q is not a lowercase UUID", o.HostID)
	}
	ip, err := netip.ParseAddr(o.NodeIP)
	if err != nil || !ip.Is4() || ip.String() != o.NodeIP || ip.IsUnspecified() || ip.IsLoopback() || ip.IsMulticast() {
		return reject(RuleOptions, "nodeIP", "%q is not a unicast IPv4 address in canonical form", o.NodeIP)
	}
	if err := validateLabels(o.NodeLabels); err != nil {
		return err
	}
	return validateTaints(o.NodeTaints)
}
