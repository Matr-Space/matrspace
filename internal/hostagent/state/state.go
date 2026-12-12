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

package state

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"time"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/opencontainers/go-digest"
	"golang.org/x/mod/semver"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
)

// CurrentVersion 是状态文件格式的版本。读到别的版本按损坏处理（失败关闭），不猜测怎样迁移。
const CurrentVersion = 1

// State 是状态文件的内容。字段的含义与不变量见包文档与 Validate。
type State struct {
	// Version 恒为 CurrentVersion。
	Version int `json:"version"`

	// HostID 是入网签发时分配的主机 ID（证书 URI SAN matr:host:<ID>），HostName 是对应的 Host 对象名。
	// 两者同时写入，之后不变。
	HostID   string `json:"hostID,omitempty"`
	HostName string `json:"hostName,omitempty"`

	// TaskUID 是基线里的任务对象（HostTask）UID。
	TaskUID types.UID `json:"taskUID,omitempty"`
	// Epoch 是最后见到的 hub 纪元；Released 表示本主机已在这个纪元下被放行，此时（TaskUID, Epoch）
	// 就是当前基线。见到更新的纪元而还没放行时 Released 为 false，基线作废，等放行时重置。
	Epoch    *EpochRef `json:"epoch,omitempty"`
	Released bool      `json:"released,omitempty"`
	// Completed 是基线下已完成的最大序号；新的操作序号必须大于它。
	Completed int64 `json:"completed"`
	// InProgress 是开始执行、还没有结果的操作；重启后发现它，按操作类型的“中断后的处理”办。
	InProgress *InProgress `json:"inProgress,omitempty"`

	// Binding 是当前绑定：只由 Bootstrap 成功建立，只由 Reset 成功解除。
	Binding *Binding `json:"binding,omitempty"`
	// PendingBinding 在 Bootstrap 开始时写入、成功后转为 Binding。引导失败或中断后它仍在，Reset 的
	// 前置条件可以与它相符（实现规格 lifecycle §9.7.6），这样半途而废的引导也能被清理。
	PendingBinding *Binding `json:"pendingBinding,omitempty"`
	// KubeVIP 在本机运行 kube-vip 期间存在（VIP 探测、交接、Reset 删除 VIP 地址时用）。
	KubeVIP *KubeVIPConfig `json:"kubeVIP,omitempty"`

	// HighestVersion 是接受过的最高平台版本，PreviousVersion 是它之前的那个（RFC 0004 §7.3 第 3 步，
	// 防降级与 UpgradeHostAgent 的回退）。比较规则由版本清单的 CheckDowngrade 定，这里只存。
	HighestVersion  string `json:"highestVersion,omitempty"`
	PreviousVersion string `json:"previousVersion,omitempty"`
	// Staged 是已落盘、已核对的制品（RFC 0004 §7.3 第 4 步：只保留当前与目标两个版本）。
	Staged *StagedArtifacts `json:"staged,omitempty"`
	// Baseline 是入网时记录的系统基线（RFC 0004 §6.2 S-06）。
	Baseline *SystemBaseline `json:"baseline,omitempty"`
	// Retired 表示身份已退役（Retire 执行过）：之后不再执行任何操作（实现规格 lifecycle §9.7.7）。
	Retired bool `json:"retired,omitempty"`
}

// EpochRef 是 hub 纪元（RFC 0002 §12.1）。两个字段有一个不同即视为纪元变化。
type EpochRef struct {
	// Sequence 只增不减，首次安装为 1。
	Sequence int64 `json:"sequence"`
	// ID 是每次恢复重新生成的 12 位小写十六进制。
	ID string `json:"id"`
}

// Binding 是与集群的绑定，也是与集群绑定的操作所带前置条件的形状（RFC 0004 §5.5）。
type Binding struct {
	ClusterID  string    `json:"clusterID"`
	MachineUID types.UID `json:"machineUID"`
	NodeName   string    `json:"nodeName"`
}

// InProgress 是“进行中”记录（RFC 0004 §5.5“开始与中断”）。
type InProgress struct {
	TaskUID  types.UID `json:"taskUID"`
	Epoch    EpochRef  `json:"epoch"`
	Sequence int64     `json:"sequence"`
	// Type 是操作类型（Preflight、Bootstrap、Reset 等）。
	Type string `json:"type"`
	// Semantics 是 Reset 的语义（Reentry、Reclaim），其余类型为空：两种语义中断后的处理不同
	// （Reentry 重新核对后续做，Reclaim 报 Interrupted）。
	Semantics string `json:"semantics,omitempty"`
	// ParamsSHA256 是操作参数的 SHA-256（sha256:<hex>），与审计里的记录对得上。
	ParamsSHA256 string `json:"paramsSHA256,omitempty"`
	// Preconditions 是与集群绑定的操作所带的前置条件。
	Preconditions *Binding `json:"preconditions,omitempty"`
	// StartTime 是开始时间（本机时钟，UTC）。
	StartTime time.Time `json:"startTime"`
}

// KubeVIPConfig 是本机 kube-vip 的配置。
type KubeVIPConfig struct {
	// Address 是控制面 VIP。
	Address string `json:"address"`
	// Port 是 VIP 上 apiserver 的端口。
	Port int32 `json:"port"`
	// Interface 是绑定 VIP 的网卡。
	Interface string `json:"interface"`
	// Image 是 kube-vip 镜像引用（带标签或 digest）。
	Image string `json:"image"`
}

// StagedArtifacts 是已落盘的制品，最多两个版本（当前与目标），按落盘先后排列，旧的在前。
type StagedArtifacts struct {
	Releases []StagedRelease `json:"releases"`
	// Current 是主机正在用的那一份的清单 digest（宿主二进制装自它，Bootstrap 从它取），必须是
	// Releases 里的一份；还没有启用过任何一份时为空。RecordStaged 从不去掉它。
	Current string `json:"current,omitempty"`
}

// MaxStagedReleases 是保留的已落盘版本数（RFC 0004 §7.3 第 4 步）。
const MaxStagedReleases = 2

// StagedRelease 是按一份已验签的版本清单落盘的制品。
type StagedRelease struct {
	// ManifestDigest 是版本清单的 digest。
	ManifestDigest string `json:"manifestDigest"`
	// Version 是清单里的平台版本。
	Version string `json:"version"`
	// Artifacts 是按清单解析出 digest 的制品。
	Artifacts []StagedArtifact `json:"artifacts"`
	// StagedAt 是落盘完成的时间。
	StagedAt time.Time `json:"stagedAt"`
}

// StagedArtifact 是一个已落盘的制品。
type StagedArtifact struct {
	// Name 是清单里的制品名。
	Name string `json:"name"`
	// Kind 是制品类型：ArtifactHostBinaries 或 ArtifactHostImages。
	Kind string `json:"kind"`
	// Digest 取自已验签的清单（RFC 0004 §5.5“制品的来源”）。
	Digest string `json:"digest"`
}

// 制品类型（实现规格 lifecycle §9.7.3 第 3 步：StageArtifacts 只接受这两种）。
const (
	ArtifactHostBinaries = "host-binaries"
	ArtifactHostImages   = "host-images"
)

// 各列表的上限：状态文件要小，读写都在每个操作的关键路径上。
const (
	maxStagedArtifacts = 32
	maxBaselineEntries = 4096
)

// ErrInvalid 表示状态不满足不变量。
var ErrInvalid = errors.New("invalid host agent state")

var (
	epochIDRE   = regexp.MustCompile(`^[0-9a-f]{12}$`)
	opTypeRE    = regexp.MustCompile(`^[A-Z][A-Za-z]{1,63}$`)
	semanticsRE = regexp.MustCompile(`^[A-Z][A-Za-z]{0,31}$`)
	uidRE       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,127}$`)
	ifnameRE    = regexp.MustCompile(`^[A-Za-z0-9_.:@-]{1,15}$`)
	artifactRE  = regexp.MustCompile(`^[a-z0-9]([a-z0-9._-]{0,126}[a-z0-9])?$`)
)

// Validate 核对不变量，返回第一组违反项（errors.Join，都包着 ErrInvalid）。
func (s *State) Validate() error {
	var errs []error
	add := func(format string, a ...any) {
		errs = append(errs, fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, a...)...))
	}
	if s.Version != CurrentVersion {
		add("version %d, want %d", s.Version, CurrentVersion)
	}
	if (s.HostID == "") != (s.HostName == "") {
		add("hostID and hostName are set together")
	}
	if s.HostID != "" {
		if msgs := validation.IsDNS1123Label(s.HostID); len(msgs) > 0 {
			add("hostID %q: %v", s.HostID, msgs)
		}
		if msgs := validation.IsDNS1123Subdomain(s.HostName); len(msgs) > 0 {
			add("hostName %q: %v", s.HostName, msgs)
		}
	}
	if s.Epoch != nil {
		if err := s.Epoch.validate(); err != nil {
			add("epoch: %v", err)
		}
	}
	if s.TaskUID != "" {
		if !uidRE.MatchString(string(s.TaskUID)) {
			add("taskUID %q", s.TaskUID)
		}
		if s.HostID == "" || s.Epoch == nil {
			add("taskUID needs hostID and epoch")
		}
	}
	if s.Released && s.TaskUID == "" {
		add("released needs a baseline taskUID")
	}
	if s.Completed < 0 {
		add("completed %d < 0", s.Completed)
	}
	if s.Completed > 0 && s.TaskUID == "" {
		add("completed needs a baseline taskUID")
	}
	if ip := s.InProgress; ip != nil {
		if err := ip.validate(); err != nil {
			add("inProgress: %v", err)
		}
		switch {
		case !s.Released || s.Epoch == nil:
			add("inProgress needs a released baseline")
		case ip.TaskUID != s.TaskUID || ip.Epoch != *s.Epoch:
			add("inProgress (%s, %+v) is not for the baseline (%s, %+v)", ip.TaskUID, ip.Epoch, s.TaskUID, *s.Epoch)
		case ip.Sequence <= s.Completed:
			add("inProgress sequence %d <= completed %d", ip.Sequence, s.Completed)
		}
	}
	if s.Binding != nil && s.PendingBinding != nil {
		add("binding and pendingBinding are never set together")
	}
	if s.Binding != nil {
		if err := s.Binding.validate(); err != nil {
			add("binding: %v", err)
		}
	}
	if s.PendingBinding != nil {
		if err := s.PendingBinding.validate(); err != nil {
			add("pendingBinding: %v", err)
		}
	}
	if (s.Binding != nil || s.PendingBinding != nil) && s.HostID == "" {
		add("a binding needs a host identity")
	}
	if s.KubeVIP != nil {
		if err := s.KubeVIP.validate(); err != nil {
			add("kubeVIP: %v", err)
		}
		if s.Binding == nil && s.PendingBinding == nil {
			add("kubeVIP only while bound or bootstrapping")
		}
	}
	if s.HighestVersion != "" && !semver.IsValid(s.HighestVersion) {
		add("highestVersion %q is not a semantic version", s.HighestVersion)
	}
	if s.PreviousVersion != "" {
		if !semver.IsValid(s.PreviousVersion) {
			add("previousVersion %q is not a semantic version", s.PreviousVersion)
		}
		if s.HighestVersion == "" {
			add("previousVersion needs highestVersion")
		}
	}
	if s.Staged != nil {
		if err := s.Staged.validate(); err != nil {
			add("staged: %v", err)
		}
	}
	if s.Baseline != nil {
		if err := s.Baseline.validate(); err != nil {
			add("baseline: %v", err)
		}
	}
	return errors.Join(errs...)
}

func (e EpochRef) validate() error {
	if e.Sequence < 1 {
		return fmt.Errorf("sequence %d < 1", e.Sequence)
	}
	if !epochIDRE.MatchString(e.ID) {
		return fmt.Errorf("id %q is not 12 lowercase hex digits", e.ID)
	}
	return nil
}

func (b *Binding) validate() error {
	var errs []error
	if msgs := validation.IsDNS1123Label(b.ClusterID); len(msgs) > 0 {
		errs = append(errs, fmt.Errorf("clusterID %q: %v", b.ClusterID, msgs))
	}
	if !uidRE.MatchString(string(b.MachineUID)) {
		errs = append(errs, fmt.Errorf("machineUID %q", b.MachineUID))
	}
	if msgs := validation.IsDNS1123Subdomain(b.NodeName); len(msgs) > 0 {
		errs = append(errs, fmt.Errorf("nodeName %q: %v", b.NodeName, msgs))
	}
	return errors.Join(errs...)
}

func (ip *InProgress) validate() error {
	var errs []error
	if !uidRE.MatchString(string(ip.TaskUID)) {
		errs = append(errs, fmt.Errorf("taskUID %q", ip.TaskUID))
	}
	if err := ip.Epoch.validate(); err != nil {
		errs = append(errs, fmt.Errorf("epoch: %w", err))
	}
	if ip.Sequence < 1 {
		errs = append(errs, fmt.Errorf("sequence %d < 1", ip.Sequence))
	}
	if !opTypeRE.MatchString(ip.Type) {
		errs = append(errs, fmt.Errorf("type %q", ip.Type))
	}
	if ip.Semantics != "" && !semanticsRE.MatchString(ip.Semantics) {
		errs = append(errs, fmt.Errorf("semantics %q", ip.Semantics))
	}
	if ip.ParamsSHA256 != "" {
		if err := validateDigest(ip.ParamsSHA256); err != nil {
			errs = append(errs, fmt.Errorf("paramsSHA256: %w", err))
		}
	}
	if ip.Preconditions != nil {
		if err := ip.Preconditions.validate(); err != nil {
			errs = append(errs, fmt.Errorf("preconditions: %w", err))
		}
	}
	if ip.StartTime.IsZero() {
		errs = append(errs, errors.New("startTime is zero"))
	}
	return errors.Join(errs...)
}

func (k *KubeVIPConfig) validate() error {
	var errs []error
	if a, err := netip.ParseAddr(k.Address); err != nil || a.Zone() != "" || a.IsUnspecified() || a.IsMulticast() {
		errs = append(errs, fmt.Errorf("address %q is not a unicast IP address", k.Address))
	}
	if k.Port < 1 || k.Port > 65535 {
		errs = append(errs, fmt.Errorf("port %d", k.Port))
	}
	if !ifnameRE.MatchString(k.Interface) || k.Interface == "." || k.Interface == ".." {
		errs = append(errs, fmt.Errorf("interface %q", k.Interface))
	}
	if _, err := name.ParseReference(k.Image, name.StrictValidation); err != nil {
		errs = append(errs, fmt.Errorf("image %q: %w", k.Image, err))
	}
	return errors.Join(errs...)
}

func (sa *StagedArtifacts) validate() error {
	if len(sa.Releases) > MaxStagedReleases {
		return fmt.Errorf("%d releases, at most %d", len(sa.Releases), MaxStagedReleases)
	}
	seen := map[string]bool{}
	for i, r := range sa.Releases {
		if err := validateDigest(r.ManifestDigest); err != nil {
			return fmt.Errorf("releases[%d].manifestDigest: %w", i, err)
		}
		if seen[r.ManifestDigest] {
			return fmt.Errorf("releases[%d]: manifest %s listed twice", i, r.ManifestDigest)
		}
		seen[r.ManifestDigest] = true
		if !semver.IsValid(r.Version) {
			return fmt.Errorf("releases[%d].version %q is not a semantic version", i, r.Version)
		}
		if r.StagedAt.IsZero() {
			return fmt.Errorf("releases[%d].stagedAt is zero", i)
		}
		if len(r.Artifacts) > maxStagedArtifacts {
			return fmt.Errorf("releases[%d]: %d artifacts, at most %d", i, len(r.Artifacts), maxStagedArtifacts)
		}
		names := map[string]bool{}
		for j, a := range r.Artifacts {
			if !artifactRE.MatchString(a.Name) || names[a.Name] {
				return fmt.Errorf("releases[%d].artifacts[%d].name %q is invalid or repeated", i, j, a.Name)
			}
			names[a.Name] = true
			if a.Kind != ArtifactHostBinaries && a.Kind != ArtifactHostImages {
				return fmt.Errorf("releases[%d].artifacts[%d].kind %q", i, j, a.Kind)
			}
			if err := validateDigest(a.Digest); err != nil {
				return fmt.Errorf("releases[%d].artifacts[%d].digest: %w", i, j, err)
			}
		}
	}
	if sa.Current != "" && !seen[sa.Current] {
		return fmt.Errorf("current %q is not one of the releases", sa.Current)
	}
	return nil
}

// validateDigest 只接受规范的 sha256:<64 位小写十六进制>。
func validateDigest(s string) error {
	d, err := digest.Parse(s)
	if err != nil {
		return err
	}
	if d.Algorithm() != digest.SHA256 {
		return fmt.Errorf("digest %q is not sha256", s)
	}
	return nil
}

// Clone 返回深拷贝。
func (s *State) Clone() *State {
	c := *s
	c.Epoch = clonePtr(s.Epoch)
	if s.InProgress != nil {
		ip := *s.InProgress
		ip.Preconditions = clonePtr(s.InProgress.Preconditions)
		c.InProgress = &ip
	}
	c.Binding = clonePtr(s.Binding)
	c.PendingBinding = clonePtr(s.PendingBinding)
	c.KubeVIP = clonePtr(s.KubeVIP)
	if s.Staged != nil {
		st := StagedArtifacts{Releases: make([]StagedRelease, len(s.Staged.Releases)), Current: s.Staged.Current}
		for i, r := range s.Staged.Releases {
			r.Artifacts = slices.Clone(r.Artifacts)
			st.Releases[i] = r
		}
		c.Staged = &st
	}
	if s.Baseline != nil {
		b := *s.Baseline
		b.Units = slices.Clone(b.Units)
		b.Modules = slices.Clone(b.Modules)
		c.Baseline = &b
	}
	return &c
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
