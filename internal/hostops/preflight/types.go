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
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"slices"
	"time"

	"matrspace.com/matrspace/internal/hostops"
)

// Profile 是预检的档位（RFC 0004 §6.1）。
type Profile string

// 档位的取值。
const (
	// ProfileInstall 是入池与认领前的档位。
	ProfileInstall Profile = "Install"
	// ProfileUpgrade 是升级前的档位（RFC 0004 §6.5 U-04）。
	ProfileUpgrade Profile = "Upgrade"
	// ProfileControlPlane 是控制面资格的主机：在 Install 的基础上附加更严的阈值（R-01 的 CPU、D-01 的
	// etcd 目录、D-05、N-06 的控制面端口）。它是基本档位，不能另加在 Install 上（见 RunChecks）。
	ProfileControlPlane Profile = "ControlPlane"
	// ProfileHub 是 hub 主机，由 matrctl 用同一套检查运行，等同 ControlPlane（RFC 0004 §6.1、§17.1）。
	ProfileHub Profile = "Hub"
	// ProfileGPU 是 GPU 节点的附加档位（RFC 0004 §19）。本目录里没有这一档的检查；G-01…G-06 由
	// hostops/gpucheck 提供（计划 XK26）。
	ProfileGPU Profile = "GPU"
)

// Profiles 是全部档位，按 RFC 0004 §6.1 的顺序。
func Profiles() []Profile {
	return []Profile{ProfileInstall, ProfileUpgrade, ProfileGPU, ProfileControlPlane, ProfileHub}
}

// Valid 报告是否是已知档位。
func (p Profile) Valid() bool { return slices.Contains(Profiles(), p) }

// ParseProfile 把命令行或任务里的档位名转成 Profile；大小写必须一致。
func ParseProfile(s string) (Profile, error) {
	p := Profile(s)
	if !p.Valid() {
		return "", fmt.Errorf("unknown preflight profile %q (want one of %v)", s, Profiles())
	}
	return p, nil
}

// Status 是一项检查的处置（RFC 0004 §6.1）。
type Status string

// 处置的取值。
const (
	// StatusPass：满足要求。
	StatusPass Status = "Pass"
	// StatusWarn：可以继续，结果进 Host 的 status 与支持包。
	StatusWarn Status = "Warn"
	// StatusReject：不能装、不能升级。
	StatusReject Status = "Reject"
	// StatusFixable：不满足，但有修复动作；管理员在 allowedFixes 里授权后由 Remediate 执行。修复之前
	// 主机不算通过。
	StatusFixable Status = "Fixable"
	// StatusSkipped：这项检查对本机不适用（如非 EL 系统上的 SELinux），或所需的输入这次没有（如 StageArtifacts
	// 之前的 S-02）。原因写明是哪一种。
	StatusSkipped Status = "Skipped"
	// StatusError：检查本身没能完成（读不到文件、命令失败）。不能证明主机合格，按失败关闭处理：与 Reject
	// 一样阻断（见 Blocking）。
	StatusError Status = "Error"
)

// Blocking 报告该处置是否阻断安装与认领：Reject，以及没能完成的检查（Error）。Fixable 不在这里：它在修复
// 之前同样不算通过，但“修了就行”与“不能装”是两回事，由调用方（provider 的 PreflightPassed 条件）另判。
func (s Status) Blocking() bool { return s == StatusReject || s == StatusError }

// MaxReasonBytes 是 Result.Reason 的上限（与 Host.status.preflight 的字段上限一致）。
const MaxReasonBytes = 256

// Result 是一项检查的结果。
type Result struct {
	// ID 是检查编号，如 K-01（RFC 0004 §6.2），稳定。
	ID string `json:"id"`
	// Status 是处置。
	Status Status `json:"status"`
	// Reason 是英文的原因，以 “<代码>: ” 开头，至多 MaxReasonBytes 字节。Pass 也可以带原因（如 N-01
	// 只记录事实）。
	Reason string `json:"reason,omitempty"`
	// Fix 是修复编号，Status 为 Fixable 时等于 ID（hostops/remedy 按它执行）。
	Fix string `json:"fix,omitempty"`
	// Details 是给人读与排障的细节（如 S-06 的完整差异），不进 Host 的 status。
	Details map[string]string `json:"details,omitempty"`
}

// Check 是一项预检。检查只读（见包文档的两处例外），不修改主机。
type Check interface {
	// ID 是稳定的编号。
	ID() string
	// Profiles 是这项检查所属的档位。
	Profiles() []Profile
	// Run 运行检查。e.Profile 是这次运行的基本档位，检查据它选阈值。
	Run(ctx context.Context, e *Env) Result
}

// Runner 运行主机上的命令并返回合并的标准输出与标准错误。命令失败（非零退出）时返回非 nil 的错误，
// 同时尽量返回已有的输出：有的命令（systemctl is-active）用退出码表达结果。
type Runner interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
}

// Space 是一个文件系统的容量（statfs）。
type Space struct {
	// Available 是非特权用户可用的字节数（f_bavail × f_bsize）。
	Available uint64
	// Total 是总字节数。
	Total uint64
}

// System 是预检里要用真实路径做的系统调用。path 都是 Env.Root 之下的真实路径。
type System interface {
	// Statfs 返回 path 所在文件系统的容量（D-01）。
	Statfs(path string) (Space, error)
	// OverlayProbe 在 dir 下建一个临时目录，做一次 overlay 挂载、写一个文件、卸载并删除（D-03）。
	OverlayProbe(ctx context.Context, dir string) error
	// FsyncProbe 在 dir 下建一个临时文件，写 n 次、每次 size 字节并各做一次 fdatasync，返回每次的耗时，
	// 然后删除文件（D-05）。
	FsyncProbe(ctx context.Context, dir string, n, size int) ([]time.Duration, error)
}

// Network 是预检里的网络操作。
type Network interface {
	// LookupHost 用主机的解析配置解析名字（N-04）。
	LookupHost(ctx context.Context, host string) ([]string, error)
	// DialTCP 在 timeout 内建立一条 TCP 连接后立即关闭（N-07）。
	DialTCP(ctx context.Context, address string, timeout time.Duration) error
	// ARPProbe 在接口 iface 上以 src 为发送方地址询问 target 的硬件地址，至多 tries 次、每次等 wait。
	// 有回应时返回回应方的硬件地址与 true（N-09）。
	ARPProbe(ctx context.Context, iface string, src, target netip.Addr, tries int, wait time.Duration) (net.HardwareAddr, bool, error)
}

// HubProbe 是到 hub 的两项连通检查。实现由主机 agent 提供：它持有入口信任锚与信任包（见 NewTLSProbe）。
type HubProbe interface {
	// DialHub 连 hub 入口并完成 TLS 握手：以入口信任锚为唯一信任锚做完整的路径与主机名校验；入口信任锚
	// 是平台根 CA 时，叶子另须由信任包列出的服务端中间 CA 签发（N-03；RFC 0002 §4.2 第 5 步、§4.3）。
	DialHub(ctx context.Context) error
	// ProbeRegistry 以平台根 CA 校验内置仓库的证书，GET /v2/ 并要求 401（N-11；RFC 0002 §4.3）。
	ProbeRegistry(ctx context.Context) error
}

// Env 是一次预检的输入。零值字段按说明取默认值；测试把各个接口换成假的。
type Env struct {
	// FS 是主机的根文件系统，路径不带前导 /。为空时用 os.DirFS(Root)。
	FS fs.FS
	// Root 是 FS 对应的真实目录，给必须用真实路径的系统调用（Sys）。为空时取 "/"。
	Root string
	// GOOS 是当前操作系统；为空时取 runtime.GOOS。不是 linux 时每项都是 Skipped。
	GOOS string
	// Arch 是 CPU 架构（GOARCH 的写法，如 amd64）；为空时取 runtime.GOARCH。
	Arch string
	// Exec 运行命令；为空时用 OSRunner。
	Exec Runner
	// Sys 做 statfs、overlay 与 fsync 的实测；为空时用本机实现（非 Linux 上返回 errors.ErrUnsupported）。
	Sys System
	// Net 做解析、连接与 ARP 探测；为空时用本机实现。
	Net Network
	// Hub 连 hub 与内置仓库；为空时 N-03、N-11 为 Skipped（独立运行的 matr-hostagent preflight 没有 hub 配置）。
	Hub HubProbe
	// Now 返回当前时间；为空时取 time.Now。
	Now func() time.Time
	// OS 是发行版；为空时读 FS 里的 os-release。
	OS *hostops.OSRelease
	// Params 是来自 Host、HostPool、HostCluster、任务与安装清单的参数。
	Params Params
	// Profile 是这次运行的基本档位；Run 与 RunChecks 会设置它。直接调用 Check.Run 时由调用方设置，
	// 为空按 Install。
	Profile Profile

	memo map[string]any
}

// Params 是预检的参数。为空的项使依赖它的检查变为 Skipped（原因写明缺什么），不会被当作“满足”。
type Params struct {
	// Hostname 是 Host.spec.hostname（N-05）。
	Hostname string
	// NodeIP 是 Host.spec.network.nodeIP（N-02）。为空时取到 hub 的路由的源地址。
	NodeIP string
	// Interface 是 Host.spec.network.interface（N-02、N-09）。
	Interface string
	// HubDialAddress 是到 hub 入口的地址 host:port（agent 配置的 hub.dialAddress，没有时为 hub.url 的
	// 主机与端口；决定 L-24），N-02 据此找路由的源地址。
	HubDialAddress string
	// Names 是主机上必须能解析的名字：仓库与控制面端点（是 IP 的不必列；N-04）。
	Names []string
	// HostsEntries 是可写进受管 hosts 条目的映射（agent 配置的 hostsEntries）。有映射的名字解析不对时
	// N-04 为 Fixable，没有映射时为 Reject。
	HostsEntries []HostsEntry
	// DataPaths 是 Host.spec.storage.dataPaths（D-01、D-02、D-04）。
	DataPaths []DataPath
	// DataPrefixes 是池声明的数据前缀（RFC 0004 §6.2 D-04）；v0.3.0 的 HostPool 没有这一项，为空。
	DataPrefixes []string
	// StagedKubelet 是 StageArtifacts 落盘的 kubelet 的绝对路径；为空时 S-02 为 Skipped。
	StagedKubelet string
	// PeerProbe 是 N-07 的探测目标（认领后、引导前由 provider 下发；决定 L-29）。
	PeerProbe []ProbeTarget
	// VIPProbe 是 N-09 要探测的 VIP（KubeVIPARP 的第一台控制面）。
	VIPProbe string
	// ClockSkew 是最近一次经 /host/v1/time 测得的与 hub 的偏差（取绝对值）；为空时 T-01 为 Skipped。
	ClockSkew *time.Duration
	// TimeSource 是集群的时间源（HostCluster.spec.time.source）：Site 时 T-01 超限可修复。
	TimeSource string
	// AllowOutOfMatrix 是池的 spec.preflight.allowOutOfMatrix（O-01）。
	AllowOutOfMatrix bool
	// Release 是已校验的版本清单里预检要用的部分（O-02、O-03、O-04）；为空时这几项为 Skipped 或 Error。
	Release *ReleaseInfo
	// Manifest 是主机的安装清单（S-03、S-04、S-05、S-06）；为 nil 时这几项不按清单排除平台自己的东西，
	// S-05 为 Skipped。
	Manifest []ManifestItem
	// Baseline 是入网时记录的系统基线（S-06）；为空时 S-06 为 Skipped。
	Baseline *Baseline
	// Bound 为真时主机正运行着平台的节点（agent 状态里有 Binding）：S-03 不把平台自己的 kubelet 与端口
	// 当成残留。
	Bound bool
	// CNI 是所选 CNI 对主机的要求（CNI 适配层，RFC 0004 §10；lifecycle §9.8）。为空时 K-02、K-04、K-05、
	// N-06、C-03、C-04 只按平台自己与 kubeadm 的要求判定，原因里注明没有 CNI 的要求。
	CNI *CNIRequirements
	// NoProxyTargets 是 C-05 要求 NO_PROXY 覆盖的目标：hub 入口、仓库的主机名或 IP，集群网段（CIDR）。
	NoProxyTargets []string
}

// HostsEntry 是受管 hosts 条目里的一行。
type HostsEntry struct {
	IP    string   `json:"ip"`
	Names []string `json:"names"`
}

// DataPathClass 是声明的数据目录的用途（lifecycle §6.1 Host.spec.storage.dataPaths）。
type DataPathClass string

// 数据目录用途的取值。
const (
	DataLocalVolume DataPathClass = "LocalVolume"
	DataContainerd  DataPathClass = "Containerd"
	DataKubelet     DataPathClass = "Kubelet"
	DataEtcd        DataPathClass = "Etcd"
)

// DataPath 是一个声明的数据目录。
type DataPath struct {
	Path  string        `json:"path"`
	Class DataPathClass `json:"class"`
}

// ProbeTarget 是 N-07 的一个探测目标。
type ProbeTarget struct {
	// Address 是对端的 IP。
	Address string `json:"address"`
	// TCPPorts 是要连的端口。
	TCPPorts []int `json:"tcpPorts"`
}

// ReleaseInfo 是版本清单里预检要用的部分（由调用方从 supplychain/manifest 的已校验清单取出）。
type ReleaseInfo struct {
	// OSRepos 是清单里的离线软件源。
	OSRepos []OSRepo
}

// OSRepo 是清单里的一个离线软件源（决定 K-102）。
type OSRepo struct {
	// Name 是制品名，如 osrepo/rocky9.6。
	Name string `json:"name"`
	// Distro 是 ubuntu、debian、rocky 或 almalinux（与 os-release 的 ID 相同）。
	Distro string `json:"distro"`
	// VersionID 是 os-release 的 VERSION_ID，如 24.04、9.6。
	VersionID string `json:"versionID"`
	// VendorKeyring 是主机上校验包签名用的厂商公钥或密钥环的绝对路径（O-04）。
	VendorKeyring string `json:"vendorKeyring"`
}

// ManifestItem 是安装清单里的一项（lifecycle §9.2.4；与 internal/hostagent/inventory.Item 的字段一致，
// 由调用方转换）。
type ManifestItem struct {
	Kind     string `json:"kind"`
	Path     string `json:"path"`
	Category string `json:"category"`
	Digest   string `json:"digest,omitempty"`
}

// Baseline 是入网时记录的系统基线（RFC 0004 §5.8；S-06）：持久的 systemd 单元名与已加载的内核模块名，
// 与 hostops.UnitFiles、hostops.LoadedModules 的读法相同。
type Baseline struct {
	Units   []string `json:"units"`
	Modules []string `json:"modules"`
}

// Severity 是一组内核配置项缺失时的处置。
type Severity string

// 内核配置组的处置。
const (
	// SeverityRequired：缺项时拒绝；能作为模块加载而没有加载时可修复（K-04）。
	SeverityRequired Severity = "Required"
	// SeverityWarn：缺项时只告警（Cilium 的 socket-LB 一组）。
	SeverityWarn Severity = "Warn"
)

// KernelOption 是一个内核配置项。
type KernelOption struct {
	// Name 是带 CONFIG_ 前缀的配置项名。
	Name string `json:"name"`
	// Module 是编为模块时的模块名；只能编入的项为空。
	Module string `json:"module,omitempty"`
}

// KernelGroup 是一组内核配置项，处置按组定。
type KernelGroup struct {
	Name     string         `json:"name"`
	Severity Severity       `json:"severity"`
	Options  []KernelOption `json:"options"`
}

// Port 是 CNI 用到的一个端口。
type Port struct {
	Number int `json:"number"`
	// Protocol 是 tcp 或 udp。
	Protocol string `json:"protocol"`
	// InterNode 为真时节点之间要通（C-03 放行）。
	InterNode bool `json:"interNode"`
}

// CNIRequirements 是所选 CNI 对主机的要求，与 hostops/cni 的 Adapter 一一对应（lifecycle §9.8）：
// 主机 agent 从所选 CNI 的适配器取值填进来，预检与修复只看这里，不各写一份清单。
type CNIRequirements struct {
	// Name 是 CNI 的名字与版本，如 cilium 1.20.5，进原因。
	Name string `json:"name"`
	// KernelMin 是 CNI 要求的最低内核版本（K-02 与平台下限取高者）。
	KernelMin string `json:"kernelMin,omitempty"`
	// KernelConfig 是 CNI 要求的内核配置项（K-04）。
	KernelConfig []KernelGroup `json:"kernelConfig,omitempty"`
	// Sysctls 是 CNI 要求在它启动前设好的 sysctl（K-05），键用点分写法（net.ipv4.ip_forward）。
	Sysctls map[string]string `json:"sysctls,omitempty"`
	// Ports 是 CNI 占用或要求节点间放通的端口（N-06、C-03）。
	Ports []Port `json:"ports,omitempty"`
	// NMUnmanaged 是 NetworkManager 不该接管的接口规格，如 interface-name:cilium_*（C-04）。
	NMUnmanaged []string `json:"nmUnmanaged,omitempty"`
	// HostBinaries 是 CNI 要求宿主上存在的程序（S-01）。
	HostBinaries []string `json:"hostBinaries,omitempty"`
}
