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

// Package component 是组件类 BundleDeployment 的应用器（内置 Bundle，扩展的阶段一形态）：按 digest 取
// chart、验签、核对 release 身份与 values，建命名空间、先应用 CRD，再以 Helm 4 SDK 安装或升级，卸载、
// 漂移与健康检查。成员集群上由 matr-agent 运行，hub 这个集群上由 matr-controller-manager 里的进程内
// agent 运行（Side 区分两者）。
//
// 依据：RFC 0002 §6.3（四类表、删除）、§6.4（按 digest、values Secret）、§6.7（集群内回滚）、§6.8（Helm 4
// SDK、就绪、漂移）、§6.9（断连自治）、§7.1（matr-installer）、§7.3（本地验签）；RFC 0003 §4.5（装过的
// digest 不重新验签）、§5.12（hub 上不验签）、§12.3；实现规格 X3 §7；决定 X3-D4、X3-D5、X3-D11、X3-D12。
//
// Helm 的部分在 internal/delivery/helmx（与 hub 安装时的 bootstrap 共用）。本包只把它们按 §7.3 的顺序串起来，
// 并把每一步的失败映射成 BundleDeployment 的阶段与条件（status.go）。
//
// 本包只依赖几个函数（Options），不依赖 BundleDeployment 的组件类字段与 agent 的拉取循环：
//   - 仓库配置、取 chart、验签由 registry.go、fetch.go、verify.go（工作项 X3-W2）实现，接线时填进 Options；
//   - BundleDeployment 到 Request 的转换、清单（inventory）里的 Record、重试与漂移的节奏由拉取循环
//     （工作项 X3-W7；hub 上是 X3-W8）负责。
//
// 身份：只有本包为 matr-installer 构造客户端（RFC 0002 §7.1 的静态检查，hack/verify-agent-identities.sh）。
package component

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/go-logr/logr"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	"helm.sh/helm/v4/pkg/chart/v2/loader"
	rcommon "helm.sh/helm/v4/pkg/release/common"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"matrspace.com/matrspace/internal/delivery/componentname"
	"matrspace.com/matrspace/internal/delivery/helmx"
	"matrspace.com/matrspace/internal/rbac/names"
	"matrspace.com/matrspace/internal/version"
)

// InstallerServiceAccount 是应用组件类内容的身份 matr-system/matr-installer（RFC 0002 §7.1；集成计划
// §12.2.3）。成员集群上它绑定 cluster-admin（完整档），hub 上只在 delivery.hubInstaller.enabled 时存在
// （决定 X3-D8）。名字取自 internal/rbac/names，hub 护栏放行的也是同一个常量，两处不会写岔。
const InstallerServiceAccount = names.ServiceAccountInstaller

// 取回内容的上限（实现规格 X3 §6.5、§7.3）。
const (
	// maxChartLayerBytes 是 chart 层（tar+gzip）的上限。
	maxChartLayerBytes = 10 << 20
	// maxValuesSecretBytes 是 values Secret 内容的上限。
	maxValuesSecretBytes = 256 << 10
	// maxVerifiedDigests 是 Record 里记住的已验签 chart digest 个数。
	maxVerifiedDigests = 20
)

// 删除策略（BundleDeployment spec.applyOptions.deletionPolicy）。
const (
	DeletionPolicyDelete = "Delete"
	DeletionPolicyOrphan = "Orphan"
)

// Request 里 chart 引用的写法。名字带 request 前缀：fetch.go（工作项 X3-W2）在同一个包里另有 chartDigestRE
// 与 repositoryRE，写法相同，两份各自核对自己的输入，合并后不重名。
var (
	requestChartDigestRE = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	// requestRepositoryRE 与 BundleDeployment 的 spec.source.oci.repository 的 CRD 校验相同（实现规格 X3 §4.2）：
	// 相对路径，没有 ..、冒号与 @，取 chart 时不会跳出本集群仓库的前缀。
	requestRepositoryRE = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*(/[a-z0-9]+([._-][a-z0-9]+)*)*$`)
)

// Side 是 engine 运行在哪一侧。
type Side int

const (
	// SideMember 是成员集群上的 matr-agent：chart 一律本地验签（RFC 0002 §7.3，决定 X3-D4）。
	SideMember Side = iota
	// SideHub 是 matr-controller-manager 里的进程内 agent，应用 hub 这个集群自己的组件：不验签，内容与
	// 签名都在 hub 自己的仓库里，hub 本来就信任它们（RFC 0003 §5.12 第 5 条）。
	SideHub
)

func (s Side) String() string {
	if s == SideHub {
		return "hub"
	}
	return "member"
}

// ApplyOptions 是 BundleDeployment 的 spec.applyOptions 取默认值之后的形态（实现规格 X3 §4.2；默认值见
// DefaultApplyOptions）。
type ApplyOptions struct {
	ForceConflicts bool `json:"forceConflicts"`
	// DriftCorrection 为真时漂移检查发现缺失的对象会把部署着的那一版原样再应用一次（决定 X3-D11；helmx.Reapply）。
	DriftCorrection bool `json:"driftCorrection"`
	// DeletionPolicy 是 Delete 或 Orphan。
	DeletionPolicy string `json:"deletionPolicy"`
	// Timeout 是一次 Helm 动作的时限，(0, 30m]。
	Timeout time.Duration `json:"timeout"`
	// HealthChecks 为假（spec 的 None）时不等就绪，Ready 报 HealthChecksDisabled。
	HealthChecks bool `json:"healthChecks"`
	// RollbackOnFailure：升级失败回滚、安装失败卸载（RFC 0002 §6.2 默认为真）。
	RollbackOnFailure bool `json:"rollbackOnFailure"`
}

// DefaultApplyOptions 返回 spec.applyOptions 全部缺省时的值（实现规格 X3 §4.2）。
func DefaultApplyOptions() ApplyOptions {
	return ApplyOptions{
		ForceConflicts:    false,
		DriftCorrection:   true,
		DeletionPolicy:    DeletionPolicyDelete,
		Timeout:           helmx.DefaultTimeout,
		HealthChecks:      true,
		RollbackOnFailure: true,
	}
}

func (o ApplyOptions) validate() error {
	if o.Timeout <= 0 || o.Timeout > helmx.MaxTimeout {
		return fmt.Errorf("timeout %s is outside (0, %s]", o.Timeout, helmx.MaxTimeout)
	}
	if o.DeletionPolicy != DeletionPolicyDelete && o.DeletionPolicy != DeletionPolicyOrphan {
		return fmt.Errorf("deletion policy %q is neither %s nor %s", o.DeletionPolicy, DeletionPolicyDelete, DeletionPolicyOrphan)
	}
	return nil
}

// hash 是应用选项的摘要（Record.OptionsHash）：选项变了也要重新执行 Helm（例如超时或强制接管）。
func (o ApplyOptions) hash() string {
	b, _ := json.Marshal(o)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// Request 是一次应用的输入，取自组件类 BundleDeployment（拉取循环负责转换，并给 applyOptions 填默认值）。
type Request struct {
	// Name 是 BundleDeployment 名 component.<Bundle 名>。
	Name string
	// Generation 是 BundleDeployment 的 metadata.generation，写进条件的 observedGeneration。
	Generation int64
	// Revision 是 spec.bundleRef.revision；应用成功后成为 status.appliedRevision。
	Revision string
	// Repository 与 ChartDigest 是 spec.source.oci：相对本集群仓库端点的仓库路径与 chart 制品的 digest。
	Repository  string
	ChartDigest string
	// Release 与 Namespace 是 spec.helm.releaseName 与 namespace；按决定 X3-D5 核对。
	Release   string
	Namespace string
	// Side 是 Bundle 的一侧（Bundle 的 delivery.matrspace.com/side：cluster 或 hub）。非空时只接受这一侧的
	// release 身份（决定 X3-D5：hub 侧的 (<名>, matr-ext-<名>) 只给 side: hub 的 Bundle）。为空时 hub 上两侧的
	// 身份都接受；hub 写错时靠 release 记录上的 BundleDeployment 标签挡住 bootstrap 装的 release（见
	// helmx.Options.OwnerBD）。拉取循环在 BundleDeployment 带上这一侧之后填它。
	Side componentname.Side
	// ValuesDigest 与 ValuesSecret 是 spec.helm.valuesDigest 与 valuesSecretRef。
	ValuesDigest string
	ValuesSecret string
	Options      ApplyOptions
}

// InProgress 是 Helm 动作进行中的标记。拉取循环把它写进本地清单（inventory），动作结束后清掉；agent 在
// 动作中途被强杀时它留下来，下一次遇到 HelmPending 时据此在消息里说明是 agent 自己被打断的（决定 X3-D12）。
type InProgress struct {
	Action    string      `json:"action"`
	StartedAt metav1.Time `json:"startedAt"`
}

// Record 是一个组件在本集群上已应用的状态，存在 agent 的本地清单里（实现规格 X3 §7.9 的 ComponentRecord）。
// 断连时漂移与健康检查只靠它与 Helm 自己的 release 记录。
type Record struct {
	Bundle       string `json:"bundle"`
	Release      string `json:"release"`
	Namespace    string `json:"namespace"`
	ChartDigest  string `json:"chartDigest"`
	ValuesDigest string `json:"valuesDigest"`
	Revision     string `json:"revision,omitempty"`
	// AppliedGeneration 是应用成功时 BundleDeployment 的 metadata.generation；漂移检查的条件用它作
	// observedGeneration（断连时拿不到当前的 BundleDeployment）。
	AppliedGeneration int64        `json:"appliedGeneration,omitempty"`
	Options           ApplyOptions `json:"options"`
	OptionsHash       string       `json:"optionsHash"`
	// HelmRevision 是集群里部署着的 Helm 版本号（status.helmRevision）。
	HelmRevision int32 `json:"helmRevision"`
	// ReleaseRecords 是本 engine 最后一次 Helm 动作（安装、升级、失败回滚、漂移纠正）之后 release 各条 Helm
	// 记录内容的摘要（helmx.RecordDigests），只含动作之前就可信的与动作里 Helm 写下的（见 Engine.rebind）。Helm 的记录是 release 命名空间里的 Secret，能在那里建 Secret 的
	// 人（例如组件工作负载的 ServiceAccount）都能写；Helm 又按记录里的清单与钩子以 matr-installer 的身份
	// 建对象、删对象。所以升级、漂移纠正与卸载之前都要求现有记录的内容都在这里，否则报
	// ReleaseRecordChanged、不动手（复核修正）。为空表示还没有可核对的记录（没执行过 Helm，或动作之后没
	// 读回来），这时只核对 release 是不是本 BundleDeployment 装的。
	ReleaseRecords []string `json:"releaseRecords,omitempty"`
	// DeployedRecord 是本 engine 最后一次成功的安装或升级写下的那条 Helm 记录的内容摘要（helmx.Result.Record，
	// 取自 Helm 交回的记录本身）。ReleaseRecords 只说明每条记录都是平台写过的，摘要又不含版本号与状态：
	// 把更早的一版复制成版本号更大的 deployed 记录、或集群管理员 helm rollback 到更早的一版之后，每条记录都
	// 还在其中（复核 S13）。所以漂移检查只在最新一条的摘要等于它时才把最新一版当作部署着的、按它纠正，输入
	// 不变的 Apply 也只在这时跳过 Helm；否则报 Drifted=True/ReleaseRecordChanged，由 Apply 升级回当前的输入
	// （升级之前的核对仍是 ReleaseRecords）。失败回滚与漂移纠正把同样的内容复制成新的一版，之后最新一条的
	// 摘要仍等于它时保留，否则清空（见 Engine.rebind）。为空表示不知道部署着的是不是平台最后部署的那一版
	// （还没成功应用过，或动作之后读回的最新一条不是自己写下的），这时不纠正、不跳过 Helm。
	DeployedRecord string `json:"deployedRecord,omitempty"`
	// PodSecurity 是应用时 values 给的命名空间 Pod 安全级别。输入不变时与漂移纠正时按它重写命名空间标签；
	// 为空时（还没应用成功过）不重写，免得按默认级别放宽。
	PodSecurity string `json:"podSecurity,omitempty"`
	// Verified 是本集群验签通过的 chart digest，新的在前，至多 20 个（RFC 0003 §4.5）。
	Verified []string `json:"verified,omitempty"`
	// CRDs 是这个组件应用过的 CRD 名（卸载时保留，只用于排查）。
	CRDs       []string    `json:"crds,omitempty"`
	InProgress *InProgress `json:"inProgress,omitempty"`
}

func (r *Record) verified(digest string) bool { return r != nil && slices.Contains(r.Verified, digest) }

func (r *Record) clone() *Record {
	if r == nil {
		return &Record{}
	}
	c := *r
	c.Verified = slices.Clone(r.Verified)
	c.CRDs = slices.Clone(r.CRDs)
	c.ReleaseRecords = slices.Clone(r.ReleaseRecords)
	c.InProgress = nil
	return &c
}

func (r *Record) addVerified(digest string) {
	r.Verified = slices.DeleteFunc(r.Verified, func(d string) bool { return d == digest })
	r.Verified = append([]string{digest}, r.Verified...)
	if len(r.Verified) > maxVerifiedDigests {
		r.Verified = r.Verified[:maxVerifiedDigests]
	}
}

// Options 是 engine 的依赖。函数都按需调用，engine 不缓存它们的结果（令牌、仓库配置、信任材料都可能变）。
type Options struct {
	// Side 是运行在哪一侧。
	Side Side
	// Installer 返回 matr-installer 的 rest.Config（成员集群上经 TokenRequest 取令牌，hub 上同样由
	// controller-manager 取）。返回的错误归为 Held/InstallerUnavailable（例如 hub 上没开
	// delivery.hubInstaller.enabled，或成员集群安装 agent 时没建这个身份）。
	Installer func(ctx context.Context) (*rest.Config, error)
	// Registry 返回本集群的仓库端点 host[:port]/<前缀> 与拉取凭据（.dockerconfigjson 的内容，可为空）。
	// 成员集群上来自 agent 安装时写的 matr-system/matr-registry，hub 上由 matr-release 合成（决定 X3-D10）。
	// 没有配置时返回原因为 RegistryNotConfigured 的错误（Fail）；其他错误也按这个原因报告。
	Registry func(ctx context.Context) (endpoint string, pullSecret []byte, err error)
	// Fetch 按 digest 从本集群仓库取 chart 制品，返回制品 manifest 的描述符（验签的 subject）与 chart 层的
	// 内容（application/vnd.cncf.helm.chart.content.v1.tar+gzip）。媒体类型与大小由实现核对。错误默认归为
	// ChartFetchFailed，实现可以用 Fail 给出更具体的原因（如 ChartInvalid）。
	Fetch func(ctx context.Context, repository, digest string) (manifest ocispec.Descriptor, chartArchive []byte, err error)
	// Verify 核对 chart 制品的签名（成员集群必填，hub 上必须为空）。返回 sigverify.ErrSignatureUnavailable
	// 或 sigverify.ErrSignatureInvalid 时报对应原因；其他错误（网络等）报 ChartFetchFailed 并重试。
	Verify func(ctx context.Context, repository string, manifest ocispec.Descriptor, bundle string) error
	// Values 读 hub 上 per-cluster 的 values Secret（agent 经 hub 读，hub 上读本地），返回 values.json 的内容。
	// 读不到时报 ValuesUnavailable。
	Values func(ctx context.Context, secretName string) ([]byte, error)
	// Progress 在每个 Helm 动作之前写进行中标记、之后以 nil 清掉（可为空：不记）。写失败时不执行 Helm。
	Progress func(ctx context.Context, bundleDeployment string, p *InProgress) error
	// UserAgent 为空时取 matr-agent/<版本> component（hub 上调用方给自己的名字）。
	UserAgent string
	Log       logr.Logger
	// Metrics 可为空。
	Metrics *Metrics
	// Now 为空时取 time.Now（测试用）。
	Now func() time.Time
}

// Engine 应用组件类内容。并发安全：不同 BundleDeployment 可以同时应用；同一个 BundleDeployment 由调用方
// 串行（实现规格 X3 §7.9）。
type Engine struct {
	o Options
}

// New 检查依赖并返回 engine。
func New(o Options) (*Engine, error) {
	switch {
	case o.Installer == nil:
		return nil, errors.New("component: Options.Installer is required")
	case o.Registry == nil:
		return nil, errors.New("component: Options.Registry is required")
	case o.Fetch == nil:
		return nil, errors.New("component: Options.Fetch is required")
	case o.Values == nil:
		return nil, errors.New("component: Options.Values is required")
	case o.Side == SideMember && o.Verify == nil:
		return nil, errors.New("component: members verify every chart (RFC 0002 §7.3); Options.Verify is required")
	case o.Side == SideHub && o.Verify != nil:
		return nil, errors.New("component: the hub does not verify its own charts (RFC 0003 §5.12); Options.Verify must be nil")
	}
	if o.Log.GetSink() == nil {
		o.Log = logr.Discard()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.UserAgent == "" {
		o.UserAgent = "matr-agent/" + version.Get().GitVersion + " component"
	}
	return &Engine{o: o}, nil
}

// identity 核对 Request 的 release 身份与引用（实现规格 X3 §7.3 第 1 步，决定 X3-D5），返回 Bundle 名。
func (e *Engine) identity(req Request) (string, error) {
	b, err := componentname.BundleFromBD(req.Name)
	if err != nil {
		return "", Fail(ReasonReleaseIdentityMismatch, err)
	}
	if err := e.checkRelease(b, req.Release, req.Namespace, req.Side); err != nil {
		return "", err
	}
	return b, nil
}

// checkRelease 核对 (release, namespace) 是 Bundle b 在本集群上允许的身份；side 非空时还必须是这一侧的。
func (e *Engine) checkRelease(b, release, namespace string, side componentname.Side) error {
	got, err := componentname.CheckRelease(b, release, namespace, e.o.Side == SideHub)
	if err != nil {
		return Fail(ReasonReleaseIdentityMismatch, err)
	}
	if side != "" && got != side {
		return Fail(ReasonReleaseIdentityMismatch, fmt.Errorf("release %q in namespace %q is the %s-side identity of bundle %q, but the bundle is %s-side",
			release, namespace, got, b, side))
	}
	return nil
}

func validateRequest(b string, req Request) error {
	if !requestChartDigestRE.MatchString(req.ChartDigest) {
		return Fail(reasonChartInvalid, fmt.Errorf("chart digest %q is not sha256:<64 hex>", req.ChartDigest))
	}
	if len(req.Repository) > 255 || !requestRepositoryRE.MatchString(req.Repository) {
		return Fail(reasonChartInvalid, fmt.Errorf("chart repository %q is not a relative repository path", req.Repository))
	}
	if err := componentname.CheckValuesSecret(b, req.ValuesDigest, req.ValuesSecret); err != nil {
		return Fail(ReasonValuesInvalid, err)
	}
	if err := req.Options.validate(); err != nil {
		return Fail(ReasonValuesInvalid, fmt.Errorf("apply options: %w", err))
	}
	return nil
}

// installer 取 matr-installer 的 rest.Config 并建一个客户端（只在本包里做，RFC 0002 §7.1）。
func (e *Engine) installer(ctx context.Context) (*rest.Config, client.Client, error) {
	cfg, err := e.o.Installer(ctx)
	if err != nil {
		return nil, nil, failDefault(ReasonInstallerUnavailable, err)
	}
	cfg = rest.CopyConfig(cfg)
	cfg.UserAgent = e.o.UserAgent
	c, err := client.New(cfg, client.Options{Scheme: scheme.Scheme})
	if err != nil {
		return nil, nil, Fail(ReasonInstallerUnavailable, err)
	}
	return cfg, c, nil
}

// Apply 应用一个组件类 BundleDeployment（实现规格 X3 §7.3）。prev 是本地清单里上一次的 Record（没有时为
// nil）。返回的 Result 总是可以直接写进 BundleDeployment 的状态；失败时同时返回错误，调用方据此按
// RetryAfter 安排重试。
func (e *Engine) Apply(ctx context.Context, req Request, prev *Record) (Result, error) {
	start := e.o.Now()
	st := newApplyStatus(e.o.Side, req.Generation, start)
	res, err := e.apply(ctx, req, prev, st)
	e.o.Metrics.observeApply(metricsBundleLabel(req.Name), res, err, e.o.Now().Sub(start))
	if err != nil {
		e.o.Log.Info("component apply failed", "bundleDeployment", req.Name, "reason", ReasonFor(err), "error", err.Error())
	}
	return res, err
}

func (e *Engine) apply(ctx context.Context, req Request, prev *Record, st *applyStatus) (Result, error) {
	rec := prev.clone()
	// 1. 身份。
	b, err := e.identity(req)
	if err != nil {
		return st.fail(err, rec), err
	}
	if err := validateRequest(b, req); err != nil {
		return st.fail(err, rec), err
	}
	rec.Bundle, rec.Release, rec.Namespace = b, req.Release, req.Namespace
	cfg, c, err := e.installer(ctx)
	if err != nil {
		return st.fail(err, rec), err
	}
	rel := helmx.Release{Extension: b, Name: req.Release, Namespace: req.Namespace}

	// 2. 输入与上次相同、release 仍是那一版且已部署：不执行 Helm，只对齐命名空间并刷新健康（实现规格 X3
	// §7.3 第 2 步）。这一步不需要 hub 与仓库，断连时照样成立。
	if res, ok, err := e.noop(ctx, cfg, c, req, prev, rel, st); ok {
		return res, err
	}

	// 3. 取 chart。
	endpoint, pullSecret, err := e.o.Registry(ctx)
	if err == nil && endpoint == "" {
		err = errors.New("the registry endpoint is empty")
	}
	if err != nil {
		err = failDefault(reasonRegistryNotConfigured, err)
		return st.fail(err, rec), err
	}
	manifest, archive, err := e.o.Fetch(ctx, req.Repository, req.ChartDigest)
	if err == nil && manifest.Digest.String() != req.ChartDigest {
		err = Fail(reasonChartInvalid, fmt.Errorf("registry returned %s for %s", manifest.Digest, req.ChartDigest))
	}
	if err == nil && len(archive) > maxChartLayerBytes {
		err = Fail(reasonChartInvalid, fmt.Errorf("chart layer is %d bytes, more than %d", len(archive), maxChartLayerBytes))
	}
	if err != nil {
		err = failDefault(reasonChartFetchFailed, err)
		return st.fail(err, rec), err
	}

	// 4. 验签（只在成员集群；本集群验过的 digest 不重新验，RFC 0003 §4.5）。
	if err := e.verify(ctx, req, b, manifest, rec, st); err != nil {
		return st.fail(err, rec), err
	}

	// 5. 载入 chart。
	ch, err := loadChartArchive(archive)
	if err != nil {
		return st.fail(err, rec), err
	}

	// 6. values。
	vals, platform, err := e.loadValues(ctx, req, b, endpoint)
	if err != nil {
		return st.fail(err, rec), err
	}
	rel.PodSecurity = platform.PodSecurity
	hopts := e.helmOptions(cfg, req.Name, platform.ImageRegistry, req.Options, rec.ReleaseRecords)

	// 7. release 的现状，在写命名空间与 CRD 之前看（复核修正）：卡在进行中（决定 X3-D12，HelmPending 时集群
	// 一点都不动，管理员手工回滚时面对的还是原来的 CRD）、不是本 BundleDeployment 装的、或记录里有平台没写
	// 过的内容（见 Record.ReleaseRecords）时都停在这里。
	act, _, err := helmx.Plan(ctx, rel, hopts)
	if err != nil {
		err = e.explainPending(failDefault(ReasonHelmFailed, err), prev)
		if ReasonFor(err) == ReasonHelmPending && prev != nil && prev.InProgress != nil {
			// 标记留着，直到集群管理员处理完、下一次动作成功：之后每次重试的消息都能说明是谁被打断的。
			p := *prev.InProgress
			rec.InProgress = &p
		}
		return st.fail(err, rec), err
	}

	// 8. 命名空间与拉取凭据；9. CRD。
	if err := e.ensureNamespace(ctx, c, rel, pullSecret); err != nil {
		return st.fail(err, rec), err
	}
	crds, err := e.applyCRDs(ctx, c, b, archive, vals)
	if err != nil {
		return st.fail(err, rec), err
	}
	rec.CRDs = crds

	// 10. Helm。
	if e.o.Progress != nil {
		mark := &InProgress{Action: string(act), StartedAt: metav1.NewTime(e.o.Now())}
		if err := e.o.Progress(ctx, req.Name, mark); err != nil {
			err = Fail(ReasonInventoryWriteFailed, fmt.Errorf("record in-progress marker: %w", err))
			return st.fail(err, rec), err
		}
	}
	hres, herr := helmx.InstallOrUpgrade(ctx, rel, ch, vals, hopts)
	if e.o.Progress != nil {
		// 动作已经结束（成功、失败或因 ctx 取消被 Helm 记为 failed），标记要清掉，即使 ctx 已取消。
		if err := e.o.Progress(context.WithoutCancel(ctx), req.Name, nil); err != nil {
			e.o.Log.Error(err, "clear in-progress marker", "bundleDeployment", req.Name)
		}
	}
	if hres.Action != "" {
		// 动作开始了（核对都已通过），不论成败都可能写了新的记录：记下现在的全部记录，下一次只认它们；
		// 成功时部署着的就是这次写下的那条（hres.Record），失败时只在恢复出来的仍是原来那一版时保留。
		produced := ""
		if herr == nil {
			produced = hres.Record
		}
		e.rebind(ctx, rel, hopts, req.Name, rec, produced, hres.Revision, hres.Written)
	}
	if herr != nil {
		var he *helmx.Error
		if errors.As(herr, &he) && he.Reason == helmx.ReasonRolledBack {
			// 回滚后部署着的是上一次的内容，版本号是回滚写的新一版。
			rec.HelmRevision = int32(he.Revision)
			st.helmRevision = rec.HelmRevision
		}
		err := failDefault(ReasonHelmFailed, herr)
		return st.fail(err, rec), err
	}

	// 11. 记录与健康。
	rec.ChartDigest, rec.ValuesDigest, rec.Revision = req.ChartDigest, req.ValuesDigest, req.Revision
	rec.AppliedGeneration = req.Generation
	rec.Options, rec.OptionsHash = req.Options, req.Options.hash()
	rec.HelmRevision = int32(hres.Revision)
	rec.PodSecurity = platform.PodSecurity
	refs, err := helmx.ManifestObjects(hres.Manifest)
	if err != nil {
		e.o.Log.Error(err, "parse release manifest", "bundleDeployment", req.Name)
	}
	h := e.health(ctx, c, rel.Namespace, refs, req.Options.HealthChecks)
	return st.applied(req, rec, h), nil
}

// rebind 在本 engine 的一次 Helm 动作之后读回 release 的全部记录，更新 rec.ReleaseRecords（下一次动手之前
// 只认这些内容）与 rec.DeployedRecord（复核修正 S13）：
//   - produced 非空（安装或升级成功，helmx.Result.Record）：最新一条正是这次写下的那条（版本号是 revision、
//     deployed、摘要等于 produced）时它成为 DeployedRecord；不是时（动作结束到读回之间有人写进了记录）清空。
//   - produced 为空（动作失败、失败后的回滚、漂移纠正）：最新一条 deployed 且摘要仍等于原来的
//     DeployedRecord 时保留，否则清空。失败回滚恢复的是“上一个 deployed 的版本”，那一版若是别人复制成
//     最新一版的更早内容，恢复出来的就不是平台最后部署的那一版，不能据此让输入不变的 Apply 跳过 Helm。
//
// ReleaseRecords 只认读回的记录里动作之前就可信的（原来的 rec.ReleaseRecords）与这次动作里 Helm 写下的
// （written，helmx.Result.Written），复核 S13 的复核：动作进行中、以及动作结束到读回之间别人写进的记录
// 若一并记下，下一次升级就会按它算要删的对象、失败回滚就会按它建对象。读回的记录里有别的内容时它们不在
// ReleaseRecords 里，下一次动手之前的核对报 ReleaseRecordChanged，交给人清理。原来的 rec.ReleaseRecords 为空
// （第一次安装，或上一次没读回来）时无从区分，照旧全部记下。
//
// 读不回来时两项都清空并记日志：下一次 Apply 只核对归属标签、照样升级一次并重新记下，漂移检查在那之前
// 不纠正，不至于因为一次读失败把组件永远卡在 ReleaseRecordChanged 上。
func (e *Engine) rebind(ctx context.Context, rel helmx.Release, o helmx.Options, bd string, rec *Record, produced string, revision int, written []string) {
	recs, err := helmx.ReadRecords(context.WithoutCancel(ctx), rel, o)
	if err != nil {
		e.o.Log.Error(err, "read back release records after a Helm action; the next apply only checks the owner label and upgrades again", "bundleDeployment", bd)
		rec.ReleaseRecords, rec.DeployedRecord = nil, ""
		return
	}
	rec.ReleaseRecords = trustedAfter(recs.Digests, rec.ReleaseRecords, written)
	if len(rec.ReleaseRecords) < len(recs.Digests) {
		e.o.Log.Info("Helm records written outside the platform during the action are not trusted; the next action stops until they are removed",
			"bundleDeployment", bd, "release", rel.String(), "untrusted", len(recs.Digests)-len(rec.ReleaseRecords))
	}
	last := recs.Latest
	switch {
	case produced != "":
		if last.Deployed() && last.Version == revision && last.Digest == produced {
			rec.DeployedRecord = produced
			return
		}
		e.o.Log.Info("the latest Helm record is not the one this action wrote; not treating it as deployed by the platform",
			"bundleDeployment", bd, "release", rel.String(), "revision", revision)
		rec.DeployedRecord = ""
	case rec.DeployedRecord != "" && last.Deployed() && last.Digest == rec.DeployedRecord:
		// 回滚或纠正把平台最后部署的那一版原样复制成了新的一版：仍是它。
	default:
		rec.DeployedRecord = ""
	}
}

// trustedAfter 返回一次 Helm 动作之后可信的记录摘要：读回的 digests 里属于 before（动作之前可信的）或
// written（Helm 在动作里写下的）的那些，排序去重。before 为空时返回 digests（无从区分，见 rebind）。
// 交集为空而读回的记录不为空时（别人删掉了平台的记录、只留下自己写的）返回 before 与 written 的并集：
// ReleaseRecords 为空意味着“不核对”，这里必须失败在关闭的一侧。
func trustedAfter(digests, before, written []string) []string {
	if len(before) == 0 {
		return digests
	}
	var kept []string
	for _, d := range digests {
		if slices.Contains(before, d) || slices.Contains(written, d) {
			kept = append(kept, d)
		}
	}
	if len(kept) == 0 && len(digests) > 0 {
		kept = append(slices.Clone(before), written...)
	}
	slices.Sort(kept)
	return slices.Compact(kept)
}

// noop 判断能否跳过 Helm：Record 的输入与 Request 相同，没有进行中的标记，release 的记录核对通过（见
// Record.ReleaseRecords），最新一版就是记录里的那一版、是 deployed，内容就是平台最后部署的那一条（见
// Record.DeployedRecord：复制成最新一版的更早内容不算，否则输入不变的 Apply 永远不会把它升级回来，复核
// 修正 S13）。跳过时照样按当前的仓库配置与记录的 Pod 安全级别对齐命名空间（refreshNamespace）：输入不变
// 时也要跟上 matr-registry 的凭据轮换，补回被删的 matr-registry-pull 与被改的 Pod 安全标签（复核修正）。
// 返回的 bool 为真时 Result 与错误就是这次 Apply 的结果。
func (e *Engine) noop(ctx context.Context, cfg *rest.Config, c client.Client, req Request, prev *Record, rel helmx.Release, st *applyStatus) (Result, bool, error) {
	refs, ok := e.unchanged(ctx, cfg, req, prev, rel)
	if !ok {
		return Result{}, false, nil
	}
	rec := prev.clone()
	rec.Revision, rec.AppliedGeneration = req.Revision, req.Generation
	st.verifiedCached()
	if err := e.refreshNamespace(ctx, c, rel, prev.PodSecurity, req.Name); err != nil {
		return st.fail(err, rec), true, err
	}
	h := e.health(ctx, c, rel.Namespace, refs, req.Options.HealthChecks)
	res := st.applied(req, rec, h)
	res.NoOp = true
	return res, true, nil
}

// unchanged 报告 noop 的前提是否成立，成立时返回 release 最新一版清单里的对象。任何一项不成立或读不出来
// 都返回假：交给完整的应用路径，核对不过的情况由它在动手之前报告。
func (e *Engine) unchanged(ctx context.Context, cfg *rest.Config, req Request, prev *Record, rel helmx.Release) ([]helmx.ObjectRef, bool) {
	if prev == nil || prev.InProgress != nil || prev.HelmRevision == 0 || prev.DeployedRecord == "" ||
		prev.ChartDigest != req.ChartDigest || prev.ValuesDigest != req.ValuesDigest ||
		prev.Release != req.Release || prev.Namespace != req.Namespace ||
		prev.OptionsHash != req.Options.hash() {
		return nil, false
	}
	if e.o.Side == SideMember && !prev.verified(req.ChartDigest) {
		return nil, false
	}
	last, err := helmx.LatestChecked(ctx, rel, e.helmOptions(cfg, req.Name, "", req.Options, prev.ReleaseRecords))
	if err != nil || last == nil || last.Info == nil || last.Info.Status != rcommon.StatusDeployed || last.Version != int(prev.HelmRevision) {
		return nil, false
	}
	if d, err := helmx.RecordDigest(last); err != nil || d != prev.DeployedRecord {
		return nil, false
	}
	refs, err := helmx.ManifestObjects(last.Manifest)
	if err != nil {
		return nil, false
	}
	return refs, true
}

func (e *Engine) verify(ctx context.Context, req Request, b string, manifest ocispec.Descriptor, rec *Record, st *applyStatus) error {
	if e.o.Side == SideHub {
		st.verifiedNotRequired()
		return nil
	}
	if rec.verified(req.ChartDigest) {
		st.verifiedCached()
		return nil
	}
	if err := e.o.Verify(ctx, req.Repository, manifest, b); err != nil {
		err = verifyFailure(err)
		e.o.Metrics.observeVerifyFailure(ReasonFor(err))
		return err
	}
	rec.addVerified(req.ChartDigest)
	st.verifiedNow()
	return nil
}

func loadChartArchive(archive []byte) (*chart.Chart, error) {
	ch, err := loader.LoadArchive(bytes.NewReader(archive))
	if err != nil {
		return nil, Fail(reasonChartInvalid, fmt.Errorf("load chart: %w", err))
	}
	if ch.Metadata == nil || ch.Metadata.APIVersion != chart.APIVersionV2 {
		v := ""
		if ch.Metadata != nil {
			v = ch.Metadata.APIVersion
		}
		return nil, Fail(reasonChartInvalid, fmt.Errorf("chart apiVersion is %q, want %q (component chart contract rule 1)", v, chart.APIVersionV2))
	}
	return ch, nil
}

// explainPending 在 HelmPending 的消息里补上两件事：进行中标记还在时，说明上一次是本 agent 自己在动作中途
// 被打断；平台已经记下了 release 的记录时（Record.ReleaseRecords），说明卡住的那一版记录（被打断的动作写的，
// 平台没来得及记下）在 helm rollback 之后也要删掉，否则下一次报 ReleaseRecordChanged。
func (e *Engine) explainPending(err error, prev *Record) error {
	var he *helmx.Error
	if !errors.As(err, &he) || he.Reason != helmx.ReasonHelmPending || prev == nil {
		return err
	}
	var notes []string
	if prev.InProgress != nil {
		notes = append(notes, fmt.Sprintf("this agent was interrupted during %s started at %s",
			prev.InProgress.Action, prev.InProgress.StartedAt.UTC().Format(time.RFC3339)))
	}
	if len(prev.ReleaseRecords) > 0 && he.Revision > 0 {
		notes = append(notes, fmt.Sprintf("after a rollback also delete the record of revision %d (Secret sh.helm.release.v1.%s.v%d): "+
			"the platform only acts on Helm records it wrote", he.Revision, prev.Release, he.Revision))
	}
	if len(notes) == 0 {
		return err
	}
	return Fail(ReasonHelmPending, fmt.Errorf("%w (%s)", err, strings.Join(notes, "; ")))
}

// Delete 按删除策略清理一个正在删除的组件类 BundleDeployment（实现规格 X3 §7.6）。返回 nil 后调用方删掉
// 清单记录并移除终结器。
//
//   - Orphan 策略什么都不动，也不看别的（复核修正：先看策略，身份不合规的 BD 不会因此删不掉）。
//   - Delete 策略卸载 release、给命名空间打 uninstalled 标签、删拉取凭据；CRD、命名空间与 release 之外的
//     对象保留。要卸载的 release 优先取记录里的（Apply 核对过身份之后才写进记录）；记录里没有时取 req 的，
//     它的身份不合规（Apply 从不接受这样的 BD，集群里没有它装的东西）就什么也不做、返回 nil，免得这样的
//     BD 永远删不掉。
//   - 卸载之前核对 release 的记录（Record.ReleaseRecords 与 BundleDeployment 标签，见 helmx.Uninstall）：
//     release 不是本 BD 装的（例如 bootstrap 装的同名 release）时不卸载、不动命名空间，返回 nil；记录里有
//     平台没写过的内容时返回 ReleaseRecordChanged，等集群管理员处理（Helm 按记录删对象、跑 pre-delete 钩子）。
func (e *Engine) Delete(ctx context.Context, req Request, rec *Record) error {
	if req.Options.DeletionPolicy == DeletionPolicyOrphan {
		return nil
	}
	b, err := componentname.BundleFromBD(req.Name)
	if err != nil {
		e.o.Log.Info("bundle deployment name is not a component name; nothing was installed under it", "bundleDeployment", req.Name, "error", err.Error())
		return nil
	}
	rel := helmx.Release{Extension: b}
	var trusted []string
	if rec != nil && rec.Release != "" {
		if err := e.checkRelease(b, rec.Release, rec.Namespace, ""); err != nil {
			return err
		}
		rel.Name, rel.Namespace, trusted = rec.Release, rec.Namespace, rec.ReleaseRecords
	} else {
		if err := e.checkRelease(b, req.Release, req.Namespace, req.Side); err != nil {
			e.o.Log.Info("release identity was never accepted; nothing was installed under this bundle deployment",
				"bundleDeployment", req.Name, "error", err.Error())
			return nil
		}
		rel.Name, rel.Namespace = req.Release, req.Namespace
	}
	cfg, c, err := e.installer(ctx)
	if err != nil {
		return err
	}
	timeout := req.Options.Timeout
	if timeout <= 0 || timeout > helmx.MaxTimeout {
		timeout = helmx.DefaultTimeout
	}
	o := e.helmOptions(cfg, req.Name, "", ApplyOptions{Timeout: timeout, HealthChecks: true}, trusted)
	if err := helmx.Uninstall(ctx, rel, o); err != nil {
		if helmx.ReasonOf(err) == helmx.ReasonReleaseNotOwned {
			e.o.Log.Info("release was not installed by this bundle deployment; leaving it and its namespace alone",
				"bundleDeployment", req.Name, "release", rel.String(), "error", err.Error())
			return nil
		}
		return failDefault(ReasonHelmFailed, err)
	}
	if err := helmx.MarkUninstalled(ctx, c, rel); err != nil {
		return failDefault(ReasonNamespaceFailed, err)
	}
	return nil
}

// metricsBundleLabel 是指标的 bundle 标签值；名字不合规时用 invalid，避免把任意字符串写进标签。
func metricsBundleLabel(bd string) string {
	b, err := componentname.BundleFromBD(bd)
	if err != nil {
		return "invalid"
	}
	return b
}
