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

package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// HostSpec 是 Host 的期望状态（RFC 0004 §4.3；生命周期规格 §6.1）。
//
// 字段按写入者分两组。hostID、identity、claim、reservation、reclaim、lastCluster 只有 provider 的
// 控制器写：它们不能由别处重建（总体设计 4.6，备份恢复时会丢 status），所以放在 spec，由扩展的
// 准入策略 P1 限定写入者（生命周期规格 §10.4）；其余字段由平台管理员写。
//
// 下面几条规则只看本对象，所以写在 CRD 里，对谁都生效；按写入者区分的规则（谁能写哪个字段、
// Retired 只由 provider 写、被认领期间不能改 pool 与 storage）要看请求者，归准入策略 P1。规则放在
// spec 这一层而不是各字段上：可选字段上的转换规则不作用于设置或删除这个字段的更新（RFC 0002
// 附录 A 第 19 条）。
//
//   - hostID 一经写入不可变：它是主机 agent 的身份 matr:host:<ID>、providerID 与审计的依据。
//   - identity 只写一次。v0.3.0 的重新入网是“确认报废、删除 Host、以新的主机 ID 重新入网”
//     （决定 L-12），同一个对象上不会合法地改写身份；原 ID 重新入网（RFC 0002 §11.3）在 v0.6
//     随这条规则一起放宽。
//   - hostID 与 identity 一起写入：网关凭 hostID 认主机证书（决定 L-13），没有 identity 的已入网
//     主机就无从核对指纹。
//   - hostID 写入后 hostname 不可变：它就是节点名，也是 kubelet 的注册名。
//   - claim、reservation、reclaim 只能出现在已入网的主机上。
//   - 控制面资格要求已有 identity（RFC 0004 §5.3：spec.identity 为空时拒绝设置 enabled）。
//   - Retired 是终态（决定 L-12）：hub 上的主机身份随之删除，改回别的处置状态也不会恢复身份。
//   - certificatesNotBefore 只能往后移：往前移就会让已吊销的证书重新有效（RFC 0002 §11.3）。
//
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.hostID) || (has(self.hostID) && self.hostID == oldSelf.hostID)",message="hostID is immutable once set"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.identity) || (has(self.identity) && self.identity == oldSelf.identity)",message="identity is written once; re-enroll with a new Host (decision L-12)"
// +kubebuilder:validation:XValidation:rule="has(self.hostID) == has(self.identity)",message="hostID and identity are written together"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.hostID) || self.hostname == oldSelf.hostname",message="hostname is immutable once the host is enrolled"
// +kubebuilder:validation:XValidation:rule="has(self.hostID) || (!has(self.claim) && !has(self.reservation) && !has(self.reclaim))",message="claim, reservation and reclaim need an enrolled host"
// +kubebuilder:validation:XValidation:rule="!has(self.roles) || !has(self.roles.controlPlane) || !has(self.roles.controlPlane.enabled) || !self.roles.controlPlane.enabled || has(self.identity)",message="roles.controlPlane.enabled needs spec.identity"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.disposition) || oldSelf.disposition != 'Retired' || (has(self.disposition) && self.disposition == 'Retired')",message="a Retired host stays Retired; re-enroll with a new Host (decision L-12)"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.certificatesNotBefore) || (has(self.certificatesNotBefore) && self.certificatesNotBefore >= oldSelf.certificatesNotBefore)",message="certificatesNotBefore can only move forward once set"
type HostSpec struct {
	// HostID 是注册控制器批准入网时分配的主机 ID（小写 UUID，Enrollment 的 status.hostID；RFC 0002
	// §11.2 第 6 步，决定 L-21），provider 据 Enrollment 写入。只有 provider 写。
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`
	// +optional
	HostID string `json:"hostID,omitempty"`

	// Identity 是入网获批时按 Enrollment 上报的事实写下的身份指纹，只写一次。之后主机 agent 的上报
	// 与它不一致即 IdentityVerified 为假（隔离候选，RFC 0004 §5.2）。它只用于变化检测，本身不授予
	// 任何能力。只有 provider 写。
	// +optional
	Identity *HostIdentity `json:"identity,omitempty"`

	// Claim 是认领者（RFC 0004 §4.4 认领规则）。只有 provider 写。
	// +optional
	Claim *HostClaim `json:"claim,omitempty"`

	// Reservation 是预留给哪个节点池（RFC 0004 §4.4“预留”）。只有 provider 写。
	// +optional
	Reservation *HostReservation `json:"reservation,omitempty"`

	// Reclaim 是待回收的记录，清理成功后清空。只有 provider 写。
	// +optional
	Reclaim *HostReclaim `json:"reclaim,omitempty"`

	// LastCluster 是最近一次服务过的集群；跨集群复用的判定用它（RFC 0004 §4.4 认领规则 5）。只有
	// provider 写。
	// +optional
	LastCluster *ClusterRef `json:"lastCluster,omitempty"`

	// Hostname 是期望的主机名，也是节点名（kubeadm 的 nodeRegistration.name）：小写 DNS 标签。预检
	// N-05 核对主机的实际主机名与它一致。脚本入网时由 provider 按 Enrollment 填写。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Hostname string `json:"hostname"`

	// Pool 是所属 HostPool 的名字；一台主机只属于一个池。主机被认领、预留或待回收期间不能改
	// （准入策略 P1）。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Pool string `json:"pool"`

	// Roles 是主机的资格。只有平台管理员能改（provider 只在身份不一致或重新入网时清除）。
	// +optional
	Roles HostRoles `json:"roles,omitzero"`

	// Network 是节点 IP 与网卡；为空时按预检 N-02 选取。
	// +optional
	Network *HostNetwork `json:"network,omitempty"`

	// Storage 是声明的数据目录。§11.2 的清理语义按它区分保留与清除。被认领、预留或待回收期间不能改
	// （准入策略 P1）。
	// +optional
	Storage *HostStorage `json:"storage,omitempty"`

	// NodeAttributes 是这台主机特有的节点标签与注册污点（RFC 0004 §11.4）。
	// +optional
	NodeAttributes *NodeAttributes `json:"nodeAttributes,omitempty"`

	// Bootstrap 是入网方式（RFC 0004 §5.4）。
	Bootstrap HostBootstrap `json:"bootstrap"`

	// Preflight 是管理员对预检的授权。
	// +optional
	Preflight *HostPreflightSpec `json:"preflight,omitempty"`

	// Disposition 是处置状态（RFC 0004 §5.2）。管理员写 Active、Cordoned、Quarantined；Retired 只由
	// provider 在执行确认报废时写（准入策略 P1）。
	// +kubebuilder:default=Active
	// +optional
	Disposition HostDisposition `json:"disposition,omitempty"`

	// CertificatesNotBefore 吊销此刻之前签出的全部主机证书（RFC 0002 §11.3）：网关拒绝 NotBefore
	// 早于它的证书。只能往后移。
	// +optional
	CertificatesNotBefore *metav1.Time `json:"certificatesNotBefore,omitempty"`
}

// HostRoles 是主机的资格。
type HostRoles struct {
	// ControlPlane 是控制面资格（RFC 0004 §5.3）。
	// +optional
	ControlPlane ControlPlaneRole `json:"controlPlane,omitzero"`
}

// ControlPlaneRole 是控制面资格：绑定到管理员核对过的身份指纹，而不是管理员事先写在 Host 上的期望。
// identityDigest 与当前 spec.identity 的摘要（IdentityDigest）不同时资格无效；CEL 算不了哈希，这一条
// 由 provider 与 matrctl 用 ControlPlaneQualified 判定（生命周期规格 §6.8）。
//
// +kubebuilder:validation:XValidation:rule="!has(self.enabled) || !self.enabled || (has(self.identityDigest) && size(self.identityDigest) > 0)",message="an enabled control-plane role names the identityDigest it was granted for"
type ControlPlaneRole struct {
	// Enabled 表示授予控制面资格。
	// +optional
	Enabled bool `json:"enabled,omitempty"`

	// IdentityDigest 是授予资格时核对的 spec.identity 的摘要："sha256:<64 位十六进制>"。
	// +kubebuilder:validation:Pattern=`^(sha256:[0-9a-f]{64})?$`
	// +optional
	IdentityDigest string `json:"identityDigest,omitempty"`
}

// HostNetwork 是节点的网络参数。
type HostNetwork struct {
	// NodeIP 是节点 IP（IPv4），也是 kubelet 的 node-ip；为空时按预检 N-02 选取。
	// +kubebuilder:validation:MaxLength=15
	// +kubebuilder:validation:XValidation:rule="isIP(self) && ip(self).family() == 4",message="nodeIP must be an IPv4 address"
	// +optional
	NodeIP string `json:"nodeIP,omitempty"`

	// Interface 是节点网卡的名字。
	// +kubebuilder:validation:MaxLength=15
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9_.:-]+$`
	// +optional
	Interface string `json:"interface,omitempty"`
}

// HostStorage 是声明的数据目录。
type HostStorage struct {
	// DataPaths 是数据目录，按路径唯一；containerd、kubelet、etcd 各至多一个。
	// +listType=map
	// +listMapKey=path
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:XValidation:rule="self.filter(p, p.class == 'Containerd').size() <= 1 && self.filter(p, p.class == 'Kubelet').size() <= 1 && self.filter(p, p.class == 'Etcd').size() <= 1",message="at most one data path each for Containerd, Kubelet and Etcd"
	// +optional
	DataPaths []DataPath `json:"dataPaths,omitempty"`
}

// DataPathClass 是数据目录的类别，决定重入与回收时保留还是清除（RFC 0004 §11.2）。
//
// +kubebuilder:validation:Enum=LocalVolume;Containerd;Kubelet;Etcd
type DataPathClass string

const (
	// DataPathLocalVolume 是本地卷：重入保留，回收清除。
	DataPathLocalVolume DataPathClass = "LocalVolume"
	// DataPathContainerd 是 containerd 的数据目录。
	DataPathContainerd DataPathClass = "Containerd"
	// DataPathKubelet 是 kubelet 的数据目录。
	DataPathKubelet DataPathClass = "Kubelet"
	// DataPathEtcd 是 etcd 的数据目录。
	DataPathEtcd DataPathClass = "Etcd"
)

// DataPath 是一个声明的数据目录。v0.3.0 只收目录：整块设备与卷组的声明及块级清除推迟到 v0.6
// （决定 L-22，实验室证明不了擦除）。device 与 volumeGroup 两个字段留在 schema 里只为显式拒绝：
// 不在 schema 里的字段会被静默裁掉，管理员会以为设备已经声明了。
// 路径规则是 RFC 0004 §6.2 D-04 里不必上主机就能判的那一半（绝对、规范、不是系统目录）；路径存在、
// containerd、kubelet、etcd 的路径是标准路径或挂载点，仍由主机上的 D-04 检查。
//
// +kubebuilder:validation:XValidation:rule="!has(self.device)",message="device declarations are not supported in v0.3.0 (decision L-22)"
// +kubebuilder:validation:XValidation:rule="!has(self.volumeGroup)",message="volume group declarations are not supported in v0.3.0 (decision L-22)"
type DataPath struct {
	// Path 是目录的绝对路径（规范形式，不以 / 结尾），不能是 /、/etc、/usr、/var、/boot、/home。
	// +kubebuilder:validation:MinLength=2
	// +kubebuilder:validation:MaxLength=255
	// +kubebuilder:validation:Pattern=`^(/[A-Za-z0-9._@+-]+)+$`
	// +kubebuilder:validation:XValidation:rule="!self.matches('(^|/)[.][.]?(/|$)')",message="path must not contain . or .. segments"
	// +kubebuilder:validation:XValidation:rule="!(self in ['/etc', '/usr', '/var', '/boot', '/home'])",message="path must not be a system directory (RFC 0004 §6.2 D-04)"
	Path string `json:"path"`

	// Class 是类别。
	Class DataPathClass `json:"class"`

	// Device 不支持（决定 L-22）。
	// +kubebuilder:validation:MaxLength=255
	// +optional
	Device string `json:"device,omitempty"`

	// VolumeGroup 不支持（决定 L-22）。
	// +kubebuilder:validation:MaxLength=255
	// +optional
	VolumeGroup string `json:"volumeGroup,omitempty"`
}

// NodeAttributes 是这台主机特有的节点属性，在 Bootstrap 时由确定性补全写进 kubelet 的注册参数
// （RFC 0004 §5.6、§11.4）。v0.3.0 只收 kubelet 自己能设的标签：kubernetes.io 与 k8s.io 名下只允许
// NodeRestriction 准入放行给 kubelet 的那些（kubelet.kubernetes.io/、node.kubernetes.io/ 前缀与
// 下面列出的几个），否则节点注册会被拒，重入后节点也拿不回这些标签。
//
// 标签值的语法在 CRD 里查（NodeLabelValue），用的是 OpenAPI 的长度与正则，不占 CEL 的预算：值原样
// 拼进 kubelet 的 --node-labels（逗号分隔的 k=v），带 ',' 或 '=' 的值会多塞进别的标签。标签键的语法
// （限定名）不在 CRD 里查：map 的键没有长度上限可声明，逐个正则匹配的估算代价超出 CEL 的预算
// （envtest 实测超出 12 倍）。语法不对的键让 kubelet 拒绝启动，表现为 Bootstrap 失败并带原因；下发
// 之前的核对归使用它的确定性补全（生命周期规格 §9.6）。
type NodeAttributes struct {
	// Labels 是节点标签。
	// +kubebuilder:validation:MaxProperties=32
	// +kubebuilder:validation:XValidation:rule="self.all(k, !k.matches('^([^/]*[.])?(kubernetes|k8s)[.]io/') || k.matches('^(kubelet|node)[.]kubernetes[.]io/') || k in ['kubernetes.io/arch', 'kubernetes.io/os', 'kubernetes.io/hostname', 'beta.kubernetes.io/arch', 'beta.kubernetes.io/os', 'beta.kubernetes.io/instance-type', 'topology.kubernetes.io/region', 'topology.kubernetes.io/zone', 'failure-domain.beta.kubernetes.io/region', 'failure-domain.beta.kubernetes.io/zone'])",message="kubernetes.io and k8s.io labels must be ones the kubelet may set (NodeRestriction)"
	// +optional
	Labels map[string]NodeLabelValue `json:"labels,omitempty"`

	// Taints 是 kubelet 注册时带的污点。timeAdded 只由节点控制器为 NoExecute 写，这里不收。
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:XValidation:rule="self.all(t, t.effect in ['NoSchedule', 'PreferNoSchedule', 'NoExecute'] && !has(t.timeAdded))",message="taints need an effect of NoSchedule, PreferNoSchedule or NoExecute and no timeAdded"
	// +optional
	Taints []corev1.Taint `json:"taints,omitempty"`
}

// NodeLabelValue 是一个节点标签的值：Kubernetes 标签值的语法，至多 63 个字符，可以为空。
//
// +kubebuilder:validation:MaxLength=63
// +kubebuilder:validation:Pattern=`^(([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9])?$`
type NodeLabelValue string

// BootstrapMethod 是入网方式。
//
// +kubebuilder:validation:Enum=SSH;Script
type BootstrapMethod string

const (
	// BootstrapSSH 是 SSH 引导：provider 用管理员给的凭据装主机 agent（RFC 0004 §5.4）。
	BootstrapSSH BootstrapMethod = "SSH"
	// BootstrapScript 是脚本入网：管理员在主机上执行 matrctl host enroll-command 生成的一行命令。
	BootstrapScript BootstrapMethod = "Script"
)

// HostBootstrap 是入网方式与参数。
//
// +kubebuilder:validation:XValidation:rule="self.method == 'SSH' ? has(self.ssh) : !has(self.ssh)",message="ssh is required for method SSH and not allowed otherwise"
type HostBootstrap struct {
	// Method 是入网方式。
	Method BootstrapMethod `json:"method"`

	// SSH 是 SSH 引导的参数。
	// +optional
	SSH *SSHBootstrap `json:"ssh,omitempty"`
}

// SSHBootstrap 是 SSH 引导的参数（RFC 0004 §5.4 第 1、2 步）。主机密钥指纹必填，没有默认的
// “首次连接即信任”：acceptOnFirstUse 只让 provider 读出指纹写进 status 并停下，管理员核对后
// 写进 hostKeyFingerprints 才继续。
//
// +kubebuilder:validation:XValidation:rule="self.acceptOnFirstUse || (has(self.hostKeyFingerprints) && size(self.hostKeyFingerprints) > 0)",message="hostKeyFingerprints are required unless acceptOnFirstUse is set"
type SSHBootstrap struct {
	// Address 是 SSH 地址：IPv4 地址或 DNS 名。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:XValidation:rule="self.matches('^[0-9.]+$') ? (isIP(self) && ip(self).family() == 4) : self.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?([.][a-z0-9]([-a-z0-9]*[a-z0-9])?)*$')",message="address must be an IPv4 address or a DNS name"
	Address string `json:"address"`

	// Port 是 SSH 端口。
	// +kubebuilder:default=22
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	// +optional
	Port int32 `json:"port,omitempty"`

	// User 是登录用户。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=32
	// +kubebuilder:validation:Pattern=`^[a-z_][a-z0-9_-]*$`
	User string `json:"user"`

	// HostKeyFingerprints 是事先核对过的主机密钥指纹："SHA256:<无填充 base64>"（ssh-keygen -lf 的
	// 格式），1 至 4 个。
	// +listType=set
	// +kubebuilder:validation:MaxItems=4
	// +kubebuilder:validation:items:Pattern=`^SHA256:[A-Za-z0-9+/]{43}$`
	// +optional
	HostKeyFingerprints []string `json:"hostKeyFingerprints,omitempty"`

	// AcceptOnFirstUse 让 provider 在没有配置指纹时读出指纹写进 status.ssh.observedHostKey 并停下。
	// +optional
	AcceptOnFirstUse bool `json:"acceptOnFirstUse,omitempty"`

	// CredentialsSecretRef 是凭据 Secret（私钥或密码，需要时另含 sudo 密码），一律在
	// matr-host-bootstrap 命名空间。
	CredentialsSecretRef SecretNameRef `json:"credentialsSecretRef"`
}

// HostPreflightSpec 是管理员对预检的授权。
type HostPreflightSpec struct {
	// AllowedFixes 是授权主机 agent 执行的修复项（RFC 0004 §6.1）；Remediate 只执行这里列出的项，
	// 主机 agent 执行前另经 hub 代理再读一次核对。
	// +listType=set
	// +kubebuilder:validation:MaxItems=16
	// +optional
	AllowedFixes []PreflightFixID `json:"allowedFixes,omitempty"`
}

// HostDisposition 是处置状态（RFC 0004 §5.2）。
//
// +kubebuilder:validation:Enum=Active;Cordoned;Quarantined;Retired
type HostDisposition string

const (
	// DispositionActive 是正常。
	DispositionActive HostDisposition = "Active"
	// DispositionCordoned 是不接受新认领，现有认领照常。
	DispositionCordoned HostDisposition = "Cordoned"
	// DispositionQuarantined 是不派发任何任务（只读的预检除外），不可认领。
	DispositionQuarantined HostDisposition = "Quarantined"
	// DispositionRetired 是报废（身份退役），只由 provider 写，不可逆（决定 L-12）。
	DispositionRetired HostDisposition = "Retired"
)

// HostIdentity 是主机的身份指纹（RFC 0004 §5.2）。摘要的规范形式见 IdentityDigest。
type HostIdentity struct {
	// MachineID 是 /etc/machine-id：32 位小写十六进制。
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{32}$`
	MachineID string `json:"machineID"`

	// ProductUUID 是 /sys/class/dmi/id/product_uuid。内核按 SMBIOS 版本输出大写或小写，原样保存。
	// +kubebuilder:validation:Pattern=`^[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}$`
	ProductUUID string `json:"productUUID"`

	// MACs 是入网时物理网卡的硬件地址（veth、cilium_*、lxc*、vxlan*、br-*、virbr*、docker* 除外），
	// 小写。6 至 20 个八位组：以太网的 6 个，InfiniBand 的 20 个。
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:items:MaxLength=59
	// +kubebuilder:validation:items:Pattern=`^[0-9a-f]{2}(:[0-9a-f]{2}){5,19}$`
	MACs []string `json:"macs"`

	// SSHHostKeys 是 SSH 主机密钥的 SHA256 指纹。
	// +listType=set
	// +kubebuilder:validation:MaxItems=8
	// +kubebuilder:validation:items:Pattern=`^SHA256:[A-Za-z0-9+/]{43}$`
	// +optional
	SSHHostKeys []string `json:"sshHostKeys,omitempty"`
}

// HostClaim 是认领关系。
//
// +kubebuilder:validation:XValidation:rule="has(self.hostMachine.namespace) && has(self.hostMachine.uid)",message="hostMachine names its namespace and uid"
type HostClaim struct {
	// HostMachine 是认领这台主机的 HostMachine。
	HostMachine ObjectRef `json:"hostMachine"`

	// MachineUID 是拥有该 HostMachine 的 Machine 的 UID，解析出 Machine 之后写入。
	// +kubebuilder:validation:Type=string
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`
	// +optional
	MachineUID types.UID `json:"machineUID,omitempty"`

	// Cluster 是所属集群。
	Cluster ClusterRef `json:"cluster"`

	// NodePool 是所属节点池。
	NodePool NodePoolRef `json:"nodePool"`

	// ControlPlane 表示认领者是控制面 Machine。
	// +optional
	ControlPlane bool `json:"controlPlane,omitempty"`
}

// HostReservation 是预留：Machine 被删除后主机留给原节点池，数据保留（RFC 0004 §4.4“预留”）。
type HostReservation struct {
	// Cluster 是原集群。
	Cluster ClusterRef `json:"cluster"`

	// NodePool 是原节点池；按 UID 匹配。
	NodePool NodePoolRef `json:"nodePool"`

	// Since 是开始预留的时间。
	Since metav1.Time `json:"since"`

	// ReleaseAfter 是到期时间；到期后转入待回收（生命周期规格 §8.5.5）。
	// +optional
	ReleaseAfter *metav1.Time `json:"releaseAfter,omitempty"`
}

// ReclaimReason 是待回收的原因。
//
// +kubebuilder:validation:Enum=ReservationExpired;PoolDeleted;Released;MachineForceRemoved
type ReclaimReason string

const (
	// ReclaimReservationExpired 是预留到期（节点池已满足期望副本数）。
	ReclaimReservationExpired ReclaimReason = "ReservationExpired"
	// ReclaimPoolDeleted 是原节点池已删除。
	ReclaimPoolDeleted ReclaimReason = "PoolDeleted"
	// ReclaimReleased 是管理员以 HostAction ReleaseReservation 解除了预留。
	ReclaimReleased ReclaimReason = "Released"
	// ReclaimMachineForceRemoved 是 Machine 在主机不可达时被移除，等人决定（阶段 PendingDecision）。
	ReclaimMachineForceRemoved ReclaimReason = "MachineForceRemoved"
)

// HostReclaim 是待回收的记录。
//
// 原因是 MachineForceRemoved 时必带 binding，其余原因不带。这条路径上 provider 清掉 claim、写下
// reclaim（RFC 0004 §4.3 转移表），之后 hub 上再没有别处记着那个 Machine 的 UID：lastCluster 只有
// 集群，reservation 在这条路径上不写。主机重新上线时 provider 下发 Reset(Reentry)（§5.2），它与集群
// 绑定，必须带前置条件（§5.5），前置条件只能取自这里。
//
// claim 还没有 machineUID 时不会走到这里：主机 agent 要求 Bootstrap 的 machineUID 等于 claim 里的
// （生命周期规格 §9.7.4），没有 machineUID 的认领从没执行过 Bootstrap，主机上没有要解除的绑定，
// provider 按半写的认领清掉 claim（§8.5.4），不写 reclaim。
//
// +kubebuilder:validation:XValidation:rule="!has(self.confirmation) || has(self.confirmation.uid)",message="confirmation names the HostAction uid"
// +kubebuilder:validation:XValidation:rule="has(self.binding) == (self.reason == 'MachineForceRemoved')",message="binding is set exactly when the reason is MachineForceRemoved"
type HostReclaim struct {
	// Reason 是原因。
	Reason ReclaimReason `json:"reason"`

	// Since 是进入待回收的时间。
	Since metav1.Time `json:"since"`

	// Policy 是进入待回收时从池上复制的回收策略。
	Policy ReclaimPolicy `json:"policy"`

	// Confirmation 是确认回收的 HostAction；AutoWipe 时为空。
	// +optional
	Confirmation *ObjectRef `json:"confirmation,omitempty"`

	// Binding 是被移除的 Machine 留在主机上的绑定，只在原因是 MachineForceRemoved 时有。provider 在
	// 清掉 claim 的同一次写入里按 claim.cluster.id、claim.machineUID 与 spec.hostname 填写；之后对这台
	// 主机下发的 Reset 以它为前置条件（HostTaskSpec 的说明）。不能改取主机 agent 自报的
	// status.agent.binding：那样核对永远通过，RFC 0004 §5.5、§17.5 的主机一侧防线就没了。
	// +optional
	Binding *TaskPreconditions `json:"binding,omitempty"`
}

// HostPhase 是 Host 的生命周期阶段，由 spec 与主机 agent 的上报推出，可以重建（RFC 0004 §4.3 阶段表；
// 推导顺序见生命周期规格 §8.4.2）。可达性不进阶段，用条件表达。
//
// +kubebuilder:validation:Enum=Enrolling;Available;Provisioning;Provisioned;Releasing;Reserved;PendingReclaim;PendingDecision;Reclaiming;Retired
type HostPhase string

const (
	HostPhaseEnrolling       HostPhase = "Enrolling"
	HostPhaseAvailable       HostPhase = "Available"
	HostPhaseProvisioning    HostPhase = "Provisioning"
	HostPhaseProvisioned     HostPhase = "Provisioned"
	HostPhaseReleasing       HostPhase = "Releasing"
	HostPhaseReserved        HostPhase = "Reserved"
	HostPhasePendingReclaim  HostPhase = "PendingReclaim"
	HostPhasePendingDecision HostPhase = "PendingDecision"
	HostPhaseReclaiming      HostPhase = "Reclaiming"
	HostPhaseRetired         HostPhase = "Retired"
)

// Host 的条件类型与为假时的原因（RFC 0004 §4.3 条件表；生命周期规格 §8.4.2）。
const (
	// HostAgentConnected：主机的心跳 Lease matr-hosts/<名> 在 15 分钟内续过约。
	HostAgentConnected = "AgentConnected"
	// HostIdentityVerified：上报的 machine-id、product_uuid、节点网卡 MAC 与 spec.identity 一致。
	HostIdentityVerified = "IdentityVerified"
	// HostPreflightPassed：最近一次预检（在有效期内）没有 Reject、Fixable、Error，hub 侧预检没有 Reject。
	HostPreflightPassed = "PreflightPassed"
	// HostReuseAllowed：池的跨集群复用策略允许本次认领。
	HostReuseAllowed = "ReuseAllowed"
	// HostClockInSync：与 hub 的时钟偏差在 0.5 秒以内。
	HostClockInSync = "ClockInSync"

	HostReasonLeaseExpired        = "LeaseExpired"
	HostReasonIdentityRevoked     = "IdentityRevoked"
	HostReasonFingerprintMismatch = "FingerprintMismatch"
	HostReasonPreflightRejected   = "Rejected"
	HostReasonReenrollRequired    = "ReenrollRequired"
	HostReasonSkewExceeded        = "SkewExceeded"
)

// HostStatus 是 Host 的观测状态。phase、conditions、hubPreflight 由 provider 写；ssh 由 SSH 引导组件
// 写；agent、facts、preflight 由主机 agent 写（主机身份只能改这三个，准入策略 H1；SSH 引导时的
// preflight 由 SSH 引导组件写）。
type HostStatus struct {
	// ObservedGeneration 是 provider 最近一次处理的 metadata.generation。
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Phase 是生命周期阶段。
	// +optional
	Phase HostPhase `json:"phase,omitempty"`

	// Conditions 是标准条件，按 type 合并。
	// +listType=map
	// +listMapKey=type
	// +kubebuilder:validation:MaxItems=16
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// HubPreflight 是 provider 在 hub 侧做的检查（I-01…I-05 的唯一性、N-05、N-08、N-10、T-02；
	// 决定 L-14）：一台主机看不到别的主机，这几项只能在 hub 上判。
	// +listType=map
	// +listMapKey=id
	// +kubebuilder:validation:MaxItems=16
	// +optional
	HubPreflight []PreflightResult `json:"hubPreflight,omitempty"`

	// SSH 是 SSH 引导的进展（生命周期规格 §8.7）。
	// +optional
	SSH *HostSSHStatus `json:"ssh,omitempty"`

	// Agent 是主机 agent 的状态。
	// +optional
	Agent *HostAgentStatus `json:"agent,omitempty"`

	// Facts 是主机上报的硬件与系统事实；只用于核对与展示，不作授权依据（总体设计 4.5）。
	// +optional
	Facts *HostFacts `json:"facts,omitempty"`

	// Preflight 是最近一次主机本地预检的报告。
	// +optional
	Preflight *HostPreflightReport `json:"preflight,omitempty"`
}

// SSHBootstrapPhase 是 SSH 引导的阶段。
//
// +kubebuilder:validation:Enum=Connecting;AwaitingHostKeyConfirmation;PreflightRejected;Installing;Enrolling;Enrolled;Failed
type SSHBootstrapPhase string

const (
	SSHPhaseConnecting                  SSHBootstrapPhase = "Connecting"
	SSHPhaseAwaitingHostKeyConfirmation SSHBootstrapPhase = "AwaitingHostKeyConfirmation"
	SSHPhasePreflightRejected           SSHBootstrapPhase = "PreflightRejected"
	SSHPhaseInstalling                  SSHBootstrapPhase = "Installing"
	SSHPhaseEnrolling                   SSHBootstrapPhase = "Enrolling"
	SSHPhaseEnrolled                    SSHBootstrapPhase = "Enrolled"
	SSHPhaseFailed                      SSHBootstrapPhase = "Failed"
)

// Failed 时 status.ssh.reason 的取值。
const (
	SSHReasonHostKeyMismatch   = "HostKeyMismatch"
	SSHReasonEnrollmentTimeout = "EnrollmentTimeout"
)

// HostSSHStatus 是 SSH 引导的进展，由 SSH 引导组件写。
type HostSSHStatus struct {
	// Phase 是阶段。
	// +optional
	Phase SSHBootstrapPhase `json:"phase,omitempty"`

	// Reason 是 Failed 的原因（HostKeyMismatch、EnrollmentTimeout 等）。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	Reason string `json:"reason,omitempty"`

	// ObservedHostKey 是 acceptOnFirstUse 时读到的主机密钥指纹，等管理员核对后写进 spec。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	ObservedHostKey string `json:"observedHostKey,omitempty"`

	// CredentialsDeletedTime 是入网后删除凭据 Secret 的时间（RFC 0004 §5.4 第 5 步）。
	// +optional
	CredentialsDeletedTime *metav1.Time `json:"credentialsDeletedTime,omitempty"`

	// RotationRequired 表示凭据平台撤销不了（密码，或不是入网专用的密钥），要人工轮换。
	// +optional
	RotationRequired bool `json:"rotationRequired,omitempty"`

	// Message 是给人看的说明。
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	Message string `json:"message,omitempty"`
}

// HostAgentStatus 是主机 agent 的状态。
type HostAgentStatus struct {
	// Version 是主机 agent 的版本。
	// +kubebuilder:validation:MaxLength=64
	Version string `json:"version"`

	// Contract 是主机 agent 的契约版本（/host/v1/info 的 hostAgentContract）。
	// +kubebuilder:validation:Minimum=0
	// +optional
	Contract int32 `json:"contract,omitempty"`

	// CertificateNotAfter 是当前主机证书的到期时间。
	// +optional
	CertificateNotAfter *metav1.Time `json:"certificateNotAfter,omitempty"`

	// ClockSkewMillis 是经认证通道测得的与 hub 的时钟偏差（毫秒，本机减 hub）。
	// +optional
	ClockSkewMillis int64 `json:"clockSkewMillis,omitempty"`

	// LastReportTime 是这份状态的上报时间。
	LastReportTime metav1.Time `json:"lastReportTime"`

	// Epoch 是主机 agent 最后在 /host/v1/info 见到的 hub 纪元。
	// +optional
	Epoch *EpochRef `json:"epoch,omitempty"`

	// Released 表示本主机已在这个纪元下被放行（RFC 0004 §5.5“恢复纪元”）。
	// +optional
	Released bool `json:"released,omitempty"`

	// Binding 是主机 agent 状态文件里的当前绑定。
	// +optional
	Binding *HostBinding `json:"binding,omitempty"`

	// Staged 是已落盘并导入的制品。
	// +optional
	Staged *StagedArtifacts `json:"staged,omitempty"`

	// Journal 是本地审计最新一条记录的检查点（RFC 0004 §5.8）。
	// +optional
	Journal *JournalCheckpoint `json:"journal,omitempty"`

	// VIPProbe 是最近一次对控制面 VIP 的 ARP 探测（控制面且 KubeVIPARP 时，RFC 0004 §9.1）。
	// +optional
	VIPProbe *VIPProbeStatus `json:"vipProbe,omitempty"`

	// Message 是给人看的说明，例如状态文件丢失后只接受预检（RFC 0004 §5.8）。
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	Message string `json:"message,omitempty"`
}

// HostBinding 是主机与一个集群节点的绑定：只有 Bootstrap 成功才建立，只有 Reset 成功才解除
// （RFC 0004 §5.5“绑定的状态机”）。与集群绑定的操作的前置条件对着它核对。
type HostBinding struct {
	// ClusterID 是平台的集群 ID。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	ClusterID string `json:"clusterID"`

	// MachineUID 是 Machine 的 UID。
	// +kubebuilder:validation:Type=string
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`
	MachineUID types.UID `json:"machineUID"`

	// NodeName 是节点名。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	NodeName string `json:"nodeName"`
}

// StagedArtifacts 是已落盘并导入的制品（决定 L-28、L-29）。
type StagedArtifacts struct {
	// ManifestDigest 是所依据的版本清单的 digest。
	// +kubebuilder:validation:Pattern=`^sha256:[0-9a-f]{64}$`
	ManifestDigest string `json:"manifestDigest"`

	// Version 是版本清单的平台版本。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	Version string `json:"version,omitempty"`

	// Kubernetes 是落盘的主机二进制与系统镜像的 Kubernetes 版本。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	Kubernetes string `json:"kubernetes,omitempty"`

	// Artifacts 是已核对的制品。
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=20
	// +optional
	Artifacts []VerifiedArtifact `json:"artifacts,omitempty"`
}

// VerifiedArtifact 是一个已按签名清单核对过的制品。
type VerifiedArtifact struct {
	// Name 是版本清单里的制品名，如 host-binaries/v1.36.8。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	Name string `json:"name"`

	// Digest 是制品的 digest。
	// +kubebuilder:validation:Pattern=`^sha256:[0-9a-f]{64}$`
	Digest string `json:"digest"`
}

// JournalCheckpoint 是本地审计链的检查点：最新一条记录的（序号, 哈希）。本机 root 能重算整条链，
// 但重算出的链对不上此前上报过的检查点（RFC 0004 §5.8）。
type JournalCheckpoint struct {
	// Sequence 是记录序号。
	// +kubebuilder:validation:Minimum=0
	Sequence int64 `json:"sequence"`

	// Hash 是该记录的链式哈希。
	// +kubebuilder:validation:Pattern=`^sha256:[0-9a-f]{64}$`
	Hash string `json:"hash"`
}

// VIPProbeStatus 是一次对控制面 VIP 的 ARP 探测结果。
type VIPProbeStatus struct {
	// Address 是 VIP。
	// +kubebuilder:validation:MaxLength=15
	Address string `json:"address"`

	// ResponderMAC 是应答者的硬件地址；没有应答时为空。
	// +kubebuilder:validation:MaxLength=59
	// +optional
	ResponderMAC string `json:"responderMAC,omitempty"`

	// Time 是探测时间。
	Time metav1.Time `json:"time"`
}

// HostFacts 是主机上报的事实。它们是自报的，只按长度设界，不按格式拒绝：格式不对的事实与
// spec.identity 对不上，表现为 IdentityVerified 为假，而不是整份上报被拒。
type HostFacts struct {
	// OS 是 /etc/os-release 的几项。
	// +optional
	OS OSFacts `json:"os,omitzero"`

	// Hostname 是主机的实际主机名（hub 侧 N-05 与 spec.hostname 比对）。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	Hostname string `json:"hostname,omitempty"`

	// Kernel 是 uname -r。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	Kernel string `json:"kernel,omitempty"`

	// Arch 是 Go 的架构名（amd64）。
	// +kubebuilder:validation:MaxLength=32
	// +optional
	Arch string `json:"arch,omitempty"`

	// CPUs 是逻辑 CPU 数。
	// +kubebuilder:validation:Minimum=0
	// +optional
	CPUs int32 `json:"cpus,omitempty"`

	// MemoryBytes 是物理内存字节数。
	// +kubebuilder:validation:Minimum=0
	// +optional
	MemoryBytes int64 `json:"memoryBytes,omitempty"`

	// MachineID 是 /etc/machine-id。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	MachineID string `json:"machineID,omitempty"`

	// ProductUUID 是 /sys/class/dmi/id/product_uuid。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	ProductUUID string `json:"productUUID,omitempty"`

	// Interfaces 是网卡，至多 16 个。
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=16
	// +optional
	Interfaces []InterfaceFacts `json:"interfaces,omitempty"`

	// SSHHostKeys 是 SSH 主机密钥的 SHA256 指纹。
	// +kubebuilder:validation:MaxItems=8
	// +kubebuilder:validation:items:MaxLength=64
	// +optional
	SSHHostKeys []string `json:"sshHostKeys,omitempty"`

	// CgroupV2 表示 /sys/fs/cgroup 是 cgroup v2 统一层级。
	// +optional
	CgroupV2 bool `json:"cgroupV2,omitempty"`

	// DefaultRoute 表示存在默认路由。
	// +optional
	DefaultRoute bool `json:"defaultRoute,omitempty"`
}

// OSFacts 是 /etc/os-release 的几项。
type OSFacts struct {
	// ID 是 ID=。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	ID string `json:"id,omitempty"`

	// VersionID 是 VERSION_ID=。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	VersionID string `json:"versionID,omitempty"`

	// PrettyName 是 PRETTY_NAME=。
	// +kubebuilder:validation:MaxLength=256
	// +optional
	PrettyName string `json:"prettyName,omitempty"`
}

// InterfaceFacts 是一块网卡。
type InterfaceFacts struct {
	// Name 是网卡名。
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=15
	Name string `json:"name"`

	// MAC 是硬件地址（小写）。
	// +kubebuilder:validation:MaxLength=59
	// +optional
	MAC string `json:"mac,omitempty"`

	// MTU 是 MTU。
	// +kubebuilder:validation:Minimum=0
	// +optional
	MTU int32 `json:"mtu,omitempty"`

	// Addresses 是网卡上的地址，带前缀长度（如 10.20.3.17/24），至多 16 个。
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:items:MaxLength=49
	// +optional
	Addresses []string `json:"addresses,omitempty"`

	// Virtual 表示虚拟网卡（不计入身份指纹的那几类）。
	// +optional
	Virtual bool `json:"virtual,omitempty"`
}

// HostPreflightReport 是一次主机本地预检的报告。基本档位恰好一个；带 GPU 附加档位时，GPU 的检查
// 结果（G-01…G-06）与基本档位的结果在同一份报告里（计划 XK27“结果并入 Host.status.preflight”）。
//
// +kubebuilder:validation:XValidation:rule="self.profile != 'GPU'",message="profile is Install or ControlPlane; GPU is an additional profile"
type HostPreflightReport struct {
	// Profile 是基本档位。
	Profile PreflightProfile `json:"profile"`

	// AdditionalProfiles 是附加档位，v0.3.0 只有 GPU。
	// +listType=set
	// +kubebuilder:validation:MaxItems=2
	// +kubebuilder:validation:XValidation:rule="self.all(p, p == 'GPU')",message="only GPU is an additional profile"
	// +optional
	AdditionalProfiles []PreflightProfile `json:"additionalProfiles,omitempty"`

	// ObservedTime 是预检完成的时间；provider 按它判断结果是否过期（--preflight-max-age）。
	ObservedTime metav1.Time `json:"observedTime"`

	// AgentVersion 是执行预检的主机 agent 的版本。
	// +kubebuilder:validation:MaxLength=64
	// +optional
	AgentVersion string `json:"agentVersion,omitempty"`

	// Results 是各项检查的结果，按编号唯一，至多 80 项。
	// +listType=map
	// +listMapKey=id
	// +kubebuilder:validation:MaxItems=80
	// +optional
	Results []PreflightResult `json:"results,omitempty"`
}

// Host 是一台已登记的主机：平台资产，在不同集群之间回收与再认领。认领关系、预留、待回收、
// 上次服务的集群、身份指纹不能由外部重建，所以放在 spec，由扩展的准入策略 P1 限定只有 provider
// 的控制器能写；人要改变它们只能创建 HostAction。
//
// 范围：集群级（RFC 0004 §4.1）。名字是小写 DNS 标签、至多 63 个字符：它同时是 HostTask 与心跳
// Lease 的名字，也作为标签值 hosts.matrspace.com/host 写在入网令牌上（标签值至多 63 个字符）。
//
// 依据：总体设计 4.5、第 6 节；RFC 0004 §4.1、§4.3、§5.2、§5.3、§21、附录 B.1；生命周期规格 §6.1。
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=hst
// +kubebuilder:metadata:labels="cluster.x-k8s.io/v1beta2=v1alpha1"
// +kubebuilder:printcolumn:name="Hostname",type="string",JSONPath=".spec.hostname"
// +kubebuilder:printcolumn:name="Pool",type="string",JSONPath=".spec.pool"
// +kubebuilder:printcolumn:name="Phase",type="string",JSONPath=".status.phase"
// +kubebuilder:printcolumn:name="CP",type="boolean",JSONPath=".spec.roles.controlPlane.enabled"
// +kubebuilder:printcolumn:name="Agent",type="string",JSONPath=".status.conditions[?(@.type==\"AgentConnected\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
// +kubebuilder:validation:XValidation:rule="size(self.metadata.name) <= 63 && self.metadata.name.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$')",message="host name must be a DNS label of at most 63 characters"
type Host struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec 是期望状态。必填：spec 层的转换规则只在新旧两边都有 spec 时求值。
	Spec HostSpec `json:"spec"`

	// Status 是观测状态。
	// +optional
	Status HostStatus `json:"status,omitzero"`
}

// HostList 是 Host 的列表。
//
// +kubebuilder:object:root=true
type HostList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Host `json:"items"`
}

func init() {
	SchemeBuilder.Register(knownTypes(&Host{}, &HostList{}))
}
