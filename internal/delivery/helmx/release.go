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

package helmx

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-logr/logr"
	"helm.sh/helm/v4/pkg/action"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	"helm.sh/helm/v4/pkg/kube"
	rcommon "helm.sh/helm/v4/pkg/release/common"
	release "helm.sh/helm/v4/pkg/release/v1"
	"helm.sh/helm/v4/pkg/storage"
	"helm.sh/helm/v4/pkg/storage/driver"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/rest"
)

// 默认值（实现规格 X3 §6.3、§7.4）。
const (
	// DefaultTimeout 是一次 Helm 动作（含等待就绪）的时限。
	DefaultTimeout = 10 * time.Minute
	// MaxTimeout 是时限的上限（发布清单与 Bundle 的 CEL 同样限制）。
	MaxTimeout = 30 * time.Minute
	// maxHistory 是每个 release 保留的 Helm 版本数。
	maxHistory = 10
	// helmDriver 是 Helm 的存储驱动：release 记录是 release 命名空间里的 Secret。
	helmDriver = "secret"
)

// Release 是一个平台 release 的身份（名字取自 componentname.Release，RFC 0003 §5.12）。
type Release struct {
	// Extension 是扩展名（Bundle 名），即 extension.matrspace.com/name 的值。
	Extension string
	// Name 是 Helm release 名。
	Name string
	// Namespace 是 release 命名空间，在 matr-ext- 之下。
	Namespace string
	// PodSecurity 是命名空间的 Pod 安全级别（EnsureNamespace 用）。
	PodSecurity string
}

func (r Release) String() string { return r.Namespace + "/" + r.Name }

// Options 是一次 Helm 动作的选项。
type Options struct {
	// Config 返回执行身份的 rest.Config：agent 与 hub 上的进程内 agent 是 matr-installer，bootstrap 是 hub
	// 管理员的 kubeconfig。每个动作调用一次，拿到的令牌在整个动作期间有效即可（TokenRequest 的令牌 10 分钟，
	// tokens.Source 的传输层会在过期前换新）。
	Config func(ctx context.Context) (*rest.Config, error)
	// OwnerBD 是驱动这次应用的 BundleDeployment 名 component.<名>：作为 delivery.matrspace.com/owner 加在
	// chart 的对象上，并作为 release 记录的标签 delivery.matrspace.com/bundledeployment。非空时，已经存在的
	// release 的最新记录必须带着同一个标签，否则动作之前返回 ReasonReleaseNotOwned：BundleDeployment 驱动
	// 的应用不接管别人装的 release（例如 bootstrap 装的 hub 侧 release；hub 写错 BD 时这一条挡住它）。
	// bootstrap 为空，不加归属标签（决定 XK11），也不做这项核对。
	OwnerBD string
	// TrustedRecords 是调用方在自己上一次 Helm 动作之后记下的 release 记录内容摘要（RecordDigests）。非空时，
	// 动作之前 release 现有的每一条记录的内容摘要都必须在其中，否则返回 ReasonReleaseRecordChanged，什么也
	// 不做。release 的记录是 release 命名空间里的 Secret，能在那里建 Secret 的人都能写；Helm 升级时按记录里
	// 的清单决定删什么，失败回滚、漂移纠正与卸载按记录里的清单与钩子建对象，执行身份是 cluster-admin 一级
	// 的 matr-installer，所以只能按调用方自己写下的记录动手。只核对最新一条不够：最新一条不是 deployed
	// 时 Helm 用更早的记录，状态（不在摘要里）又谁都能改。为空时不核对（bootstrap；调用方还没有记录时）。
	//
	// 非空时还核对 Helm 按 Secret 名读到的记录与按标签列出来的是同一批（每个版本号只有一条，名为
	// sh.helm.release.v1.<release>.v<N> 的 Secret 解出来正是第 N 版，见 checkKeys）：历史按标签列、按记录里的
	// 版本号排序，回滚却按 Secret 名读目标，两者对不上时 Helm 恢复的不是列出来的那一条（复核 S13 的复核）。
	//
	// 这项核对只回答“每条记录都是调用方写过的内容”，不回答“最新一条是调用方最后部署的那一版”：把更早的
	// 一版复制成版本号更大的 deployed 记录照样通过（摘要不含版本号与状态，见 RecordDigest）。对升级与卸载
	// 这已足够（Helm 据以删除、建对象的清单都是调用方写过的），漂移纠正与“输入不变就不动”还要另外核对
	// 最新一条就是调用方最后一次成功动作写下的那条（Result.Record，复核修正 S13）。
	//
	// 核对在动作开始之前读一次记录，Helm 随后自己再读（升级失败的回滚在等待就绪、至多 Timeout 之后才按
	// Secret 名读目标）。所以动作期间存储驱动换成 recordGuard，在 Helm 每次读的那一刻按同样的规则再核对，
	// 并记下 Helm 自己写下的记录（Result.Written）；调用方读回记录时只认 TrustedRecords 与 Written，动作结束到
	// 读回之间别人写进的记录也不会变成可信。做不到的部分：TrustedRecords 为空时（bootstrap、第一次安装）什么
	// 都不核对。
	TrustedRecords []string
	// ImageRegistry 是 values 里的 matrspace.imageRegistry，PostRenderer 按它检查镜像。
	ImageRegistry string
	// ForceConflicts 让 server-side apply 在字段冲突时强制接管（内置组件为真：平台是它们唯一的写者）。
	ForceConflicts bool
	// RollbackOnFailure：安装失败时卸载，升级失败时回滚到上一个成功的版本（Helm 4 的 --rollback-on-failure）。
	RollbackOnFailure bool
	// Timeout 为零时取 DefaultTimeout，不得超过 MaxTimeout。
	Timeout time.Duration
	// Wait 是等待策略：kube.StatusWatcherStrategy（kstatus，按健康检查等就绪）或 kube.HookOnlyStrategy
	// （只等钩子）。为空时取 StatusWatcherStrategy。RollbackOnFailure 为真时 Helm 自己会把 hookOnly 换成
	// watcher：回滚要以就绪判定成败。
	Wait kube.WaitStrategy
	// UserAgent 为空时取 matrspace/<版本> helmx。
	UserAgent string
	// Log 接收 Helm 的日志；零值时丢弃。
	Log logr.Logger
}

func (o Options) timeout() (time.Duration, error) {
	switch {
	case o.Timeout == 0:
		return DefaultTimeout, nil
	case o.Timeout < 0 || o.Timeout > MaxTimeout:
		return 0, fmt.Errorf("helmx: timeout %s is outside (0, %s]", o.Timeout, MaxTimeout)
	}
	return o.Timeout, nil
}

func (o Options) wait() kube.WaitStrategy {
	if o.Wait == "" {
		return kube.StatusWatcherStrategy
	}
	return o.Wait
}

// Action 是 InstallOrUpgrade 做的动作。
type Action string

const (
	ActionInstall Action = "install"
	ActionUpgrade Action = "upgrade"
	// ActionReapply 是 Reapply：把最新一版原样再应用一次。
	ActionReapply Action = "reapply"
)

// Result 是 InstallOrUpgrade、Reapply 的结果。出错时也返回：Action 非空表示动作已经开始（核对都已通过），
// 之后的失败可能已经写了 Helm 记录，调用方要重新读一次记录（ReadRecords）；Action 为空表示动作之前就
// 停下了，记录没有变。
type Result struct {
	Action Action
	// Revision 是动作完成后部署着的 Helm 版本号。
	Revision int
	// Manifest 是这一版渲染并经 PostRenderer 处理后的清单（不含钩子）。
	Manifest string
	// Record 是这一版 Helm 记录内容的摘要（RecordDigest），动作成功时才有。InstallOrUpgrade 取自 Helm 动作
	// 返回的那条记录本身（按存储驱动的编码规范化，与存进 Secret 再读出来的摘要相同），不是事后读回的：
	// 调用方拿它与读回的最新一条比，就知道部署着的正是自己这次写下的内容，而不是动作结束到读回之间别人
	// 写进的一条（复核修正 S13，见 ReadRecords）。Reapply 取自动作之后读回的最新一条（Helm 的回滚动作不
	// 交回记录），并且只在它等于调用方交来的 record 时才成功返回。
	Record string
	// Written 是这次动作里 Helm 写下的每条记录的内容摘要（排序去重），动作开始之后不论成败都有（升级失败时
	// 包括失败的那一版与回滚写的那一版）。调用方读回记录时只认动作之前就可信的（TrustedRecords）与这些：
	// 动作进行中、以及动作结束到读回之间别人写进的记录不会因此变成可信（复核 S13 的复核，见 recordGuard）。
	Written []string
}

// configure 为一个动作建 Helm 的 Configuration：新的 RESTClientGetter、release 命名空间里的 secret 驱动。
func configure(ctx context.Context, r Release, o Options) (*action.Configuration, error) {
	if err := r.validate(); err != nil {
		return nil, err
	}
	if o.Config == nil {
		return nil, errors.New("helmx: Options.Config is required")
	}
	rc, err := o.Config(ctx)
	if err != nil {
		return nil, err
	}
	log := o.Log
	if log.GetSink() == nil {
		log = logr.Discard()
	}
	cfg := action.NewConfiguration(action.ConfigurationSetLogger(logr.ToSlogHandler(log.WithValues("release", r.String()))))
	if err := cfg.Init(newRESTGetter(rc, r.Namespace, o.UserAgent), r.Namespace, helmDriver); err != nil {
		return nil, fmt.Errorf("helmx: init Helm configuration for %s: %w", r, err)
	}
	return cfg, nil
}

// history 返回 release 的全部 Helm 记录，按版本号从小到大；没有记录时返回 nil。
func history(cfg *action.Configuration, name string) ([]*release.Release, error) {
	hist, err := action.NewHistory(cfg).Run(name)
	if errors.Is(err, driver.ErrReleaseNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read history of release %s: %w", name, err)
	}
	out := make([]*release.Release, 0, len(hist))
	for _, h := range hist {
		r, ok := h.(*release.Release)
		if !ok || r == nil {
			return nil, fmt.Errorf("release %s: unsupported release record %T", name, h)
		}
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b *release.Release) int { return a.Version - b.Version })
	return out, nil
}

func lastOf(hist []*release.Release) *release.Release {
	if len(hist) == 0 {
		return nil
	}
	return hist[len(hist)-1]
}

// latest 返回 release 版本号最大的那条记录；没有记录时返回 (nil, nil)。
func latest(cfg *action.Configuration, name string) (*release.Release, error) {
	hist, err := history(cfg, name)
	if err != nil {
		return nil, err
	}
	return lastOf(hist), nil
}

// Latest 返回 release 最新的一条 Helm 记录（任何状态），不做核对；release 不存在时返回 (nil, nil)。
func Latest(ctx context.Context, r Release, o Options) (*release.Release, error) {
	cfg, err := configure(ctx, r, o)
	if err != nil {
		return nil, err
	}
	return latest(cfg, r.Name)
}

// LatestChecked 与 Latest 相同，但先按 o 核对 release 的全部记录（OwnerBD、TrustedRecords，见 Options），
// 核对不过时返回 ReasonReleaseNotOwned 或 ReasonReleaseRecordChanged。
func LatestChecked(ctx context.Context, r Release, o Options) (*release.Release, error) {
	cfg, err := configure(ctx, r, o)
	if err != nil {
		return nil, err
	}
	hist, err := history(cfg, r.Name)
	if err != nil {
		return nil, err
	}
	if err := checkRecords(cfg.Releases, r, hist, o); err != nil {
		return nil, err
	}
	return lastOf(hist), nil
}

// recordContent 是 RecordDigest 摘要的内容：一条记录里决定 Helm 会对集群做什么的部分。
type recordContent struct {
	Name        string          `json:"name"`
	Namespace   string          `json:"namespace"`
	Chart       *chart.Chart    `json:"chart"`
	Config      map[string]any  `json:"config"`
	Manifest    string          `json:"manifest"`
	Hooks       []*release.Hook `json:"hooks"`
	ApplyMethod string          `json:"applyMethod"`
}

// RecordDigest 返回一条 release 记录内容的摘要 sha256:<十六进制>：release 名与命名空间、chart、values、渲染
// 出的清单、钩子（不含钩子上次执行的时间与结果）与应用方式。不含版本号、状态与时间（Info）和标签：
// helm rollback 把同样的内容复制成新的一版时摘要不变，Helm 改状态（superseded 等）时也不变。
//
// 正因为不含版本号与状态，摘要只说明“这是调用方写过的某一版内容”，不说明“这是调用方最后部署的那一版”：
// 把更早的一版复制成版本号更大的 deployed 记录（或 helm rollback 到更早的一版），每条记录的摘要都还在
// TrustedRecords 里。部署着的是哪一版，调用方要另外记下最后一次成功动作写下的那条的摘要（Result.Record）
// 并与最新一条比（复核修正 S13）。
func RecordDigest(rel *release.Release) (string, error) {
	if rel == nil {
		return "", errors.New("helmx: no release record")
	}
	hooks := make([]*release.Hook, 0, len(rel.Hooks))
	for _, h := range rel.Hooks {
		if h == nil {
			continue
		}
		c := *h
		c.LastRun = release.HookExecution{}
		hooks = append(hooks, &c)
	}
	b, err := json.Marshal(recordContent{
		Name: rel.Name, Namespace: rel.Namespace, Chart: rel.Chart, Config: rel.Config,
		Manifest: rel.Manifest, Hooks: hooks, ApplyMethod: rel.ApplyMethod,
	})
	if err != nil {
		return "", fmt.Errorf("helmx: digest of release %s revision %d: %w", rel.Name, rel.Version, err)
	}
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func recordDigests(hist []*release.Release) ([]string, error) {
	var out []string
	for _, rel := range hist {
		d, err := RecordDigest(rel)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// producedDigest 返回 Helm 动作交回的那条记录（内存里的对象）的摘要，与它存进 Secret 再读出来之后的摘要
// 相同。Helm 的 secret 驱动用 encoding/json 编码记录，往返会改掉一些内存里的形状：空的 values 因为
// omitempty 读回来是 nil（摘要里 {} 变成 null），整数读回来是 float64，时间丢掉单调时钟与时区名。所以先按
// 驱动的编码走一遍往返，再算摘要。
func producedDigest(rel *release.Release) (string, error) {
	if rel == nil {
		return "", errors.New("helmx: no release record")
	}
	b, err := json.Marshal(rel)
	if err != nil {
		return "", fmt.Errorf("helmx: encode release %s revision %d: %w", rel.Name, rel.Version, err)
	}
	var stored release.Release
	if err := json.Unmarshal(b, &stored); err != nil {
		return "", fmt.Errorf("helmx: decode release %s revision %d: %w", rel.Name, rel.Version, err)
	}
	return RecordDigest(&stored)
}

// RecordDigests 返回 release 现有全部记录内容的摘要，排序去重；release 不存在时返回 nil。调用方在自己的
// 每次 Helm 动作之后读一次记下来，下一次动作前作为 Options.TrustedRecords 交回。
func RecordDigests(ctx context.Context, r Release, o Options) ([]string, error) {
	recs, err := ReadRecords(ctx, r, o)
	return recs.Digests, err
}

// Records 是 ReadRecords 读到的 release 现有记录。
type Records struct {
	// Digests 是全部记录内容的摘要，排序去重（即 RecordDigests 的结果），下一次动作前作为
	// Options.TrustedRecords 交回。
	Digests []string
	// Latest 是版本号最大的那条记录；release 不存在时为 nil。
	Latest *RecordInfo
}

// RecordInfo 描述一条 release 记录。
type RecordInfo struct {
	// Version 是 Helm 版本号。
	Version int
	// Status 是记录的状态。它不在摘要里，谁能写 release 命名空间里的 Secret 谁就能改，只能作为参考。
	Status rcommon.Status
	// Digest 是 RecordDigest。
	Digest string
}

// Deployed 报告记录的状态是不是 deployed。
func (i *RecordInfo) Deployed() bool { return i != nil && i.Status == rcommon.StatusDeployed }

// ReadRecords 读 release 的全部记录（不做核对），返回各条内容的摘要与最新一条的版本号、状态和摘要；
// release 不存在时返回零值。调用方在自己的每次 Helm 动作之后读一次：Digests 记作下一次的
// TrustedRecords（动手之前的核对），Latest 用来确认部署着的就是自己这次写下的那一版（Result.Record）。
func ReadRecords(ctx context.Context, r Release, o Options) (Records, error) {
	cfg, err := configure(ctx, r, o)
	if err != nil {
		return Records{}, err
	}
	hist, err := history(cfg, r.Name)
	if err != nil {
		return Records{}, err
	}
	ds, err := recordDigests(hist)
	if err != nil {
		return Records{}, err
	}
	out := Records{Digests: ds}
	if last := lastOf(hist); last != nil {
		d, err := RecordDigest(last)
		if err != nil {
			return Records{}, err
		}
		out.Latest = &RecordInfo{Version: last.Version, Digest: d}
		if last.Info != nil {
			out.Latest.Status = last.Info.Status
		}
	}
	return out, nil
}

// checkRecords 按 o 核对 release 的现有记录：OwnerBD 非空时最新一条要带本 BundleDeployment 的标签，
// TrustedRecords 非空时每一条的内容都要在其中，并且 Helm 按 Secret 名读到的记录与按标签列出来的是同一批
// （checkKeys，见 Options）。没有记录时总是通过。st 是这次动作的 Helm 存储（cfg.Releases）。
func checkRecords(st *storage.Storage, r Release, hist []*release.Release, o Options) error {
	last := lastOf(hist)
	if last == nil {
		return nil
	}
	if o.OwnerBD != "" && last.Labels[LabelBundleDeployment] != o.OwnerBD {
		return newError(ReasonReleaseNotOwned, "release %s exists, but its latest record (revision %d) was not written for bundle deployment %s (%s=%q); "+
			"the platform does not take over a release it did not install", r, last.Version, o.OwnerBD, LabelBundleDeployment, last.Labels[LabelBundleDeployment])
	}
	if len(o.TrustedRecords) == 0 {
		return nil
	}
	var changed []string
	for _, rel := range hist {
		d, err := RecordDigest(rel)
		if err != nil {
			return err
		}
		if !slices.Contains(o.TrustedRecords, d) {
			changed = append(changed, strconv.Itoa(rel.Version))
		}
	}
	if len(changed) > 0 {
		return newError(ReasonReleaseRecordChanged, "release %s: Helm record revision(s) %s hold content the platform did not write "+
			"(Secrets in %s were created or edited outside the platform); the platform does not upgrade, correct or uninstall from such records: "+
			"check `helm history %s -n %s`, delete the records you do not recognize (Secret sh.helm.release.v1.%s.v<revision>) "+
			"or run `helm uninstall %s -n %s`, then the next retry proceeds",
			r, strings.Join(changed, ", "), r.Namespace, r.Name, r.Namespace, r.Name, r.Name, r.Namespace)
	}
	return checkKeys(st, r, hist)
}

// checkKeys 核对 Helm 按 Secret 名读到的记录与按标签列出来的历史是同一批（复核修正 S13 的补充）：每个版本号
// 只有一条记录，名为 sh.helm.release.v1.<release>.v<N> 的 Secret 解出来正是历史里版本号为 N 的那条。
//
// 为什么要核对：history（以及 Helm 的 Last、Deployed）按标签列出 Secret、按解出来的版本号排序，回滚却按
// Secret 名读目标（Releases.Get），而 Secret 名与里面记录的版本号之间没有任何约束。能写组件命名空间里
// Secret 的人可以把部署着的那条复制到别的名字下（解出来仍是第 N 版、内容是平台最后部署的那一版），再把名为
// .vN 的 Secret 改写成更早的内容（或去掉它的 owner=helm 标签、让它不出现在历史里）。这时每条列出来的记录都
// 是平台写过的内容、最新一条也正是平台最后部署的那一版，Helm 回滚到第 N 版时读到的却是另一条：漂移纠正
// 把组件退回旧版本还报 Corrected，升级失败的回滚同样会按这条恢复。核对不过时什么也不做，交给人清理。
//
// 代价是每条记录按名字多读一次 Secret（历史最多 maxHistory 条，另加别人塞进来的），只在 TrustedRecords 非空
// 时做（bootstrap 不做）。
func checkKeys(st *storage.Storage, r Release, hist []*release.Release) error {
	byVersion := make(map[int]string, len(hist))
	var dup []string
	for _, rel := range hist {
		d, err := RecordDigest(rel)
		if err != nil {
			return err
		}
		if _, ok := byVersion[rel.Version]; ok {
			if v := strconv.Itoa(rel.Version); !slices.Contains(dup, v) {
				dup = append(dup, v)
			}
			continue
		}
		byVersion[rel.Version] = d
	}
	if len(dup) > 0 {
		// Helm 每个版本号只写一个 Secret（名字就是 .v<版本号>），同一个版本号的第二条只能是别人放在别的名字下的。
		return newError(ReasonReleaseRecordChanged, "release %s: several Helm records claim revision(s) %s "+
			"(a record was copied under another Secret name in %s); Helm picks one of them arbitrarily, so the platform does not upgrade, correct or uninstall from such records: "+
			"list the Secrets labeled owner=helm,name=%s in %s and delete the ones not named sh.helm.release.v1.%s.v<revision of the record they hold>, then the next retry proceeds",
			r, strings.Join(dup, ", "), r.Namespace, r.Name, r.Namespace, r.Name)
	}
	var mismatched []string
	for _, rel := range hist {
		same, err := keyHolds(st, r, rel.Version, byVersion[rel.Version])
		if err != nil {
			return err
		}
		if !same {
			mismatched = append(mismatched, strconv.Itoa(rel.Version))
		}
	}
	if len(mismatched) == 0 {
		return nil
	}
	return newError(ReasonReleaseRecordChanged, "release %s: the Secret named for Helm revision(s) %s (sh.helm.release.v1.%s.v<revision> in %s) "+
		"does not hold the record listed under that revision (records were renamed, overwritten or unlabeled outside the platform); "+
		"Helm reads rollback targets by that name, so the platform does not upgrade, correct or uninstall from such records: "+
		"list the Secrets labeled owner=helm,name=%s, delete the ones whose name does not match the revision of the record they hold, then the next retry proceeds",
		r, strings.Join(mismatched, ", "), r.Name, r.Namespace, r.Name)
}

// byKey 按 Helm 读回滚目标的方式（Releases.Get，Secret sh.helm.release.v1.<release>.v<version>）读第 version 版；
// Secret 不存在时返回 (nil, nil)，读不出来时返回错误（调用方据此停下，不动手）。
func byKey(st *storage.Storage, r Release, version int) (*release.Release, error) {
	got, err := st.Get(r.Name, version)
	if errors.Is(err, driver.ErrReleaseNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read Helm record %s revision %d by name: %w", r, version, err)
	}
	rel, ok := got.(*release.Release)
	if !ok || rel == nil {
		return nil, fmt.Errorf("release %s: unsupported release record %T", r, got)
	}
	return rel, nil
}

// holds 报告 rel 是不是 release r 的第 version 版、内容摘要等于 digest。
func holds(r Release, rel *release.Release, version int, digest string) (bool, error) {
	if rel == nil || rel.Version != version || rel.Name != r.Name {
		return false, nil
	}
	d, err := RecordDigest(rel)
	if err != nil {
		return false, err
	}
	return d == digest, nil
}

// keyHolds 报告 Helm 按名字读第 version 版时读到的记录是不是第 version 版、属于这个 release、内容摘要等于
// digest。Secret 不存在时为假。
func keyHolds(st *storage.Storage, r Release, version int, digest string) (bool, error) {
	rel, err := byKey(st, r, version)
	if err != nil {
		return false, err
	}
	return holds(r, rel, version, digest)
}

// checkTarget 在 Reapply 交给 Helm 之前，按 Helm 回滚读记录的方式再读一次（复核修正 S13 的补充）：
// prepareRollback 用 Releases.Last 取当前一版（据以算新的版本号与要删的对象），用 Releases.Get 按 Secret 名
// 读回滚目标。两者都必须是第 version 版、内容摘要等于 record，目标还必须是 deployed，否则返回
// ReasonReleaseRecordChanged。与调用方之前读的历史分开再读一次，是为了不依赖 TrustedRecords 是否为空
// （checkKeys 只在它非空时做），也把核对与 Helm 自己读之间的窗口压到最短。
func checkTarget(st *storage.Storage, r Release, version int, record string) error {
	changed := func(what string) error {
		return newError(ReasonReleaseRecordChanged, "release %s: %s is not revision %d with the content the platform deployed last "+
			"(Helm records were renamed, copied or overwritten outside the platform); not re-applying it", r, what, version)
	}
	target, err := byKey(st, r, version)
	if err != nil {
		return err
	}
	ok, err := holds(r, target, version, record)
	if err != nil {
		return err
	}
	// 状态不在摘要里，Helm 的回滚也不看目标的状态；这里仍要求它是 deployed，与调用方读到的历史一致。
	if !ok || target.Info == nil || target.Info.Status != rcommon.StatusDeployed {
		return changed(fmt.Sprintf("the record Helm would roll back to (Secret sh.helm.release.v1.%s.v%d)", r.Name, version))
	}
	cur, err := st.Last(r.Name)
	if err != nil {
		return fmt.Errorf("read the latest Helm record of %s: %w", r, err)
	}
	c, isRel := cur.(*release.Release)
	if !isRel {
		return fmt.Errorf("release %s: unsupported release record %T", r, cur)
	}
	if ok, err := holds(r, c, version, record); err != nil {
		return err
	} else if !ok {
		return changed("the record Helm takes as the current revision")
	}
	return nil
}

// pendingError 判断最新记录是否卡在进行中的状态（决定 X3-D12）：pending-install、pending-upgrade、
// pending-rollback，以及卸载中途停下的 uninstalling。这几种状态 Helm 自己拒绝再动（升级报
// “another operation is in progress”，安装报名字已被占用），平台也不自动解锁：解锁要么回滚要么卸载，
// 都可能丢掉集群管理员想保留的东西，交给人判断。
func pendingError(r Release, rel *release.Release) error {
	if rel == nil || rel.Info == nil {
		return nil
	}
	st := rel.Info.Status
	if !st.IsPending() && st != rcommon.StatusUninstalling {
		return nil
	}
	since := ""
	if !rel.Info.LastDeployed.IsZero() {
		since = " since " + rel.Info.LastDeployed.UTC().Format(time.RFC3339)
	}
	e := newError(ReasonHelmPending, "release %s revision %d is %s%s; the platform does not unlock it automatically: "+
		"run `helm rollback %s -n %s` or `helm uninstall %s -n %s` on this cluster, then the next retry proceeds",
		r, rel.Version, st, since, r.Name, r.Namespace, r.Name, r.Namespace)
	e.Revision = rel.Version
	return e
}

// Plan 报告 InstallOrUpgrade 将做的动作，不改任何东西。release 的记录核对不过时返回
// ReasonReleaseNotOwned 或 ReasonReleaseRecordChanged（见 Options），卡住时返回 ReasonHelmPending。调用方
// 在写命名空间与 CRD 之前调它：这几种情况下集群里什么都不该动。
func Plan(ctx context.Context, r Release, o Options) (Action, *release.Release, error) {
	cfg, err := configure(ctx, r, o)
	if err != nil {
		return "", nil, err
	}
	return plan(cfg, r, o)
}

func plan(cfg *action.Configuration, r Release, o Options) (Action, *release.Release, error) {
	hist, err := history(cfg, r.Name)
	if err != nil {
		return "", nil, err
	}
	last := lastOf(hist)
	if err := checkRecords(cfg.Releases, r, hist, o); err != nil {
		return "", last, err
	}
	if err := pendingError(r, last); err != nil {
		return "", last, err
	}
	if last == nil || last.Info == nil || last.Info.Status == rcommon.StatusUninstalled {
		return ActionInstall, last, nil
	}
	return ActionUpgrade, last, nil
}

// InstallOrUpgrade 安装或升级 release（实现规格 X3 §7.4）。调用方先做 EnsureNamespace 与 ApplyCRDs：Helm
// 一律 SkipCRDs，也不建命名空间。
//
//   - 先按 o 核对 release 的记录（OwnerBD、TrustedRecords，见 Options），不过时什么也不做；
//   - 没有记录（或只剩已卸载的记录）时安装，否则升级；最新记录卡在进行中时返回 ReasonHelmPending，不动它；
//   - server-side apply，字段管理者 matr-helm；不做 values schema 校验（RFC 0003 §3.2）；
//   - PostRenderer 检查组件 chart 契约并加标签，违反时返回的错误里带 *PostRenderError，集群不变；
//   - 升级失败且开了 RollbackOnFailure 时，Helm 回滚到上一个成功的版本，本函数返回 ReasonRolledBack，
//     Error.Revision 是回滚后部署着的版本；其余失败返回 ReasonHelmFailed。
//
// ctx 取消时 Helm 把这一版记为 failed（而不是留在 pending-*）后返回，agent 收到 SIGTERM 时靠这一点避免
// 下次启动遇到 HelmPending（实现规格 X3 §7.4 末条）。
func InstallOrUpgrade(ctx context.Context, r Release, ch *chart.Chart, vals map[string]any, o Options) (Result, error) {
	if ch == nil || ch.Metadata == nil {
		return Result{}, newError(ReasonChartInvalid, "no chart")
	}
	if ch.Metadata.APIVersion != chart.APIVersionV2 {
		return Result{}, newError(ReasonChartInvalid, "chart %s has apiVersion %q, want %q", ch.Name(), ch.Metadata.APIVersion, chart.APIVersionV2)
	}
	timeout, err := o.timeout()
	if err != nil {
		return Result{}, err
	}
	cfg, err := configure(ctx, r, o)
	if err != nil {
		return Result{}, err
	}
	act, prev, err := plan(cfg, r, o)
	if err != nil {
		return Result{}, err
	}
	prevVersion := 0
	if prev != nil {
		prevVersion = prev.Version
	}
	// 核对（plan 里的 checkRecords）读的是原来的驱动；之后 Helm 自己的每次读都经 recordGuard 再核对一次。
	g := guardRecords(cfg, r, o)
	what := fmt.Sprintf("%s of %s", act, r)
	pr := &PostRenderer{Extension: r.Extension, Namespace: r.Namespace, ImageRegistry: o.ImageRegistry, Owner: o.OwnerBD}
	ws := o.wait()
	waitOpts := []kube.WaitOption{kube.WithWaitContext(ctx)}
	labels := releaseLabels(r, o)

	switch act {
	case ActionInstall:
		i := action.NewInstall(cfg)
		i.ReleaseName, i.Namespace = r.Name, r.Namespace
		i.SkipCRDs = true
		i.ServerSideApply = true
		i.ForceConflicts = o.ForceConflicts
		i.CreateNamespace = false
		i.TakeOwnership = false
		// 上一次卸载保留了历史（KeepHistory）时，同名的已卸载记录要被替换才能重装。
		i.Replace = true
		i.PostRenderer = pr
		i.SkipSchemaValidation = true
		i.WaitStrategy, i.WaitOptions = ws, waitOpts
		i.WaitForJobs = ws == kube.StatusWatcherStrategy
		i.Timeout = timeout
		i.RollbackOnFailure = o.RollbackOnFailure
		i.Labels = labels
		rel, err := i.RunWithContext(ctx, ch, vals)
		if err != nil {
			return Result{Action: act, Written: g.writtenDigests()}, g.stopped(what, classify(cfg, r, act, prevVersion, err, o.RollbackOnFailure))
		}
		return resultOf(act, rel, g)
	default:
		u := action.NewUpgrade(cfg)
		u.Namespace = r.Namespace
		u.SkipCRDs = true
		u.ServerSideApply = "true"
		u.ForceConflicts = o.ForceConflicts
		u.PostRenderer = pr
		u.SkipSchemaValidation = true
		// values 每次都是完整的一份（hub 渲染的 values Secret），不与上一版合并。
		u.ResetValues = true
		u.WaitStrategy, u.WaitOptions = ws, waitOpts
		u.WaitForJobs = ws == kube.StatusWatcherStrategy
		u.Timeout = timeout
		u.RollbackOnFailure = o.RollbackOnFailure
		u.CleanupOnFail = true
		u.MaxHistory = maxHistory
		u.Labels = labels
		rel, err := u.RunWithContext(ctx, r.Name, ch, vals)
		if err != nil {
			return Result{Action: act, Written: g.writtenDigests()}, g.stopped(what, classify(cfg, r, act, prevVersion, err, o.RollbackOnFailure))
		}
		return resultOf(act, rel, g)
	}
}

// Reapply 把 release 最新的一版原样再应用一次（漂移纠正，实现规格 X3 §7.8：不需要 hub，断连时也能做）。
//
// 用 Helm 的回滚动作“回滚到当前这一版”：清单取自这一版的记录（应用时已经过 PostRenderer），不重新渲染。
// 不按记录里的 chart 与 values 重新升级：Helm 存记录时不存子 chart（chart.Chart 的 dependencies 是未导出
// 字段，JSON 里没有），重新渲染会少掉全部子 chart 的对象，升级随即把它们删掉。钩子不跑（DisableHooks）：
// 纠正只是把缺了的对象补回来，不是一次新的发布。成功后 Helm 记一版新的（内容与上一版相同，描述写明是漂移
// 纠正）。
//
// 动作之前按 o 核对全部记录（OwnerBD、TrustedRecords），最新一版必须是 deployed；卡在进行中时返回
// ReasonHelmPending，没有 deployed 的最新一版或回滚失败时返回 ReasonHelmFailed。
//
// record 是调用方最后部署的那一版记录的摘要（它最后一次成功动作的 Result.Record），必填：最新一版的摘要
// 不等于它时返回 ReasonReleaseRecordChanged，什么也不做（复核修正 S13）。TrustedRecords 只说明每条记录都是
// 调用方写过的；有人把更早的一版复制成最新一版、或集群管理员 helm rollback 到更早的一版时，原样再应用
// 就是把组件退回旧版本，而且之后看起来像是纠正成功。调用方在决定纠正之前已经比过一次，这里在 Helm 动作
// 之前再比一次，两次读之间写进的记录也不会被再应用。
//
// 只比按标签列出来的最新一条还不够（复核 S13 的复核）：Helm 的回滚按 Secret 名读目标，名字与记录里的版本号
// 之间没有约束，把部署着的那条复制到别的名字下、再把名为 .vN 的 Secret 改写成更早的内容，列出来的最新一条
// 仍等于 record，Helm 再应用的却是更早的内容。所以 checkRecords 另核对 Secret 名与版本号一一对应
// （checkKeys），交给 Helm 之前再按 Helm 读的方式读一次回滚目标与当前一版（checkTarget）；动作之后读回的
// 新一条也必须是这份内容（Helm 原样复制目标），不是时同样返回 ReasonReleaseRecordChanged（Result.Action
// 非空：动作已经做了，调用方不能把它报成纠正成功）。
func Reapply(ctx context.Context, r Release, record string, o Options) (Result, error) {
	if record == "" {
		return Result{}, errors.New("helmx: Reapply needs the digest of the record the caller deployed last")
	}
	timeout, err := o.timeout()
	if err != nil {
		return Result{}, err
	}
	cfg, err := configure(ctx, r, o)
	if err != nil {
		return Result{}, err
	}
	hist, err := history(cfg, r.Name)
	if err != nil {
		return Result{}, err
	}
	if err := checkRecords(cfg.Releases, r, hist, o); err != nil {
		return Result{}, err
	}
	last := lastOf(hist)
	if err := pendingError(r, last); err != nil {
		return Result{}, err
	}
	if last == nil || last.Info == nil || last.Info.Status != rcommon.StatusDeployed {
		return Result{}, newError(ReasonHelmFailed, "release %s has no deployed revision to re-apply", r)
	}
	d, err := RecordDigest(last)
	if err != nil {
		return Result{}, err
	}
	if d != record {
		return Result{}, newError(ReasonReleaseRecordChanged, "release %s: the latest Helm record (revision %d) is not the revision the platform deployed last "+
			"(it holds other content the platform wrote earlier, e.g. after `helm rollback` or a copied record); not re-applying it", r, last.Version)
	}
	if err := checkTarget(cfg.Releases, r, last.Version, record); err != nil {
		return Result{}, err
	}
	g := guardRecords(cfg, r, o)
	what := fmt.Sprintf("re-apply of revision %d of %s", last.Version, r)
	rb := action.NewRollback(cfg)
	rb.Version = last.Version
	rb.DisableHooks = true
	rb.ServerSideApply = "true"
	rb.ForceConflicts = o.ForceConflicts
	rb.WaitStrategy, rb.WaitOptions = o.wait(), []kube.WaitOption{kube.WithWaitContext(ctx)}
	rb.WaitForJobs = rb.WaitStrategy == kube.StatusWatcherStrategy
	rb.Timeout = timeout
	rb.MaxHistory = maxHistory
	rb.Description = fmt.Sprintf("matrspace drift correction: re-applied revision %d", last.Version)
	if err := rb.Run(r.Name); err != nil {
		return Result{Action: ActionReapply, Written: g.writtenDigests()}, g.stopped(what, newError(ReasonHelmFailed, "re-apply revision %d of %s: %v", last.Version, r, err))
	}
	// 读回同样经过 recordGuard：动作之后有人塞进的记录让读回失败，原因是 ReasonReleaseRecordChanged。
	now, err := latest(cfg, r.Name)
	if err != nil || now == nil {
		return Result{Action: ActionReapply, Written: g.writtenDigests()}, g.stopped(what,
			newError(ReasonHelmFailed, "re-applied revision %d of %s, but reading the new record failed: %v", last.Version, r, err))
	}
	written := g.writtenDigests()
	nd, err := RecordDigest(now)
	if err != nil {
		return Result{Action: ActionReapply, Written: written}, newError(ReasonHelmFailed, "re-applied revision %d of %s, but the new record cannot be digested: %v", last.Version, r, err)
	}
	// Helm 把目标原样复制成第 last.Version+1 版（deployed）。读回的最新一条不是这样时，要么 Helm 再应用的不是
	// record 那份内容，要么动作之后有人又写了记录：都不能当作纠正成功。
	if nd != record || now.Version != last.Version+1 || now.Info == nil || now.Info.Status != rcommon.StatusDeployed {
		return Result{Action: ActionReapply, Written: written}, newError(ReasonReleaseRecordChanged, "re-applied revision %d of %s, but the latest Helm record afterwards (revision %d) "+
			"is not a deployed copy of the content the platform deployed last; not treating it as corrected", last.Version, r, now.Version)
	}
	return Result{Action: ActionReapply, Revision: now.Version, Manifest: now.Manifest, Record: nd, Written: written}, nil
}

// Uninstall 卸载 release（删除策略 Delete，实现规格 X3 §7.6）：不留历史，release 不存在时什么也不做，
// 等对象删完。CRD、命名空间与 release 之外的对象不动；Helm 删的是最新一条记录清单里的对象，并跑它的
// pre-delete、post-delete 钩子，所以动作之前同样按 o 核对全部记录（OwnerBD、TrustedRecords），不过时返回
// ReasonReleaseNotOwned 或 ReasonReleaseRecordChanged，什么也不删。
func Uninstall(ctx context.Context, r Release, o Options) error {
	timeout, err := o.timeout()
	if err != nil {
		return err
	}
	cfg, err := configure(ctx, r, o)
	if err != nil {
		return err
	}
	hist, err := history(cfg, r.Name)
	if err != nil {
		return err
	}
	if len(hist) == 0 {
		return nil
	}
	if err := checkRecords(cfg.Releases, r, hist, o); err != nil {
		return err
	}
	g := guardRecords(cfg, r, o)
	un := action.NewUninstall(cfg)
	un.KeepHistory = false
	un.IgnoreNotFound = true
	un.DeletionPropagation = "background"
	un.WaitStrategy = kube.StatusWatcherStrategy
	un.WaitOptions = []kube.WaitOption{kube.WithWaitContext(ctx)}
	un.Timeout = timeout
	if _, err := un.Run(r.Name); err != nil && !errors.Is(err, driver.ErrReleaseNotFound) {
		return g.stopped("uninstall of "+r.String(), newError(ReasonHelmFailed, "uninstall %s: %v", r, err))
	}
	return nil
}

func releaseLabels(r Release, o Options) map[string]string {
	l := map[string]string{LabelExtensionName: r.Extension}
	if o.OwnerBD != "" {
		l[LabelBundleDeployment] = o.OwnerBD
	}
	return l
}

// resultOf 把 Helm 成功交回的记录变成 Result。Helm 读记录时若有一次被 g 挡下而 Helm 自己吞掉了那个错误
// （例如安装时查名字是否可用），动作仍按调用方的 chart 完成，照常返回成功；那些记录不在 Written 里，调用方
// 下一次动手之前的核对会报告它们。
func resultOf(act Action, rel any, g *recordGuard) (Result, error) {
	written := g.writtenDigests()
	r, ok := rel.(*release.Release)
	if !ok || r == nil {
		return Result{Action: act, Written: written}, fmt.Errorf("helmx: unexpected release record %T", rel)
	}
	d, err := producedDigest(r)
	if err != nil {
		// Helm 存记录时用的是同一个编码，存得下就编得出来；真出错时按失败报告，调用方不会把这一版当作自己
		// 部署的。
		return Result{Action: act, Revision: r.Version, Manifest: r.Manifest, Written: written}, err
	}
	return Result{Action: act, Revision: r.Version, Manifest: r.Manifest, Record: d, Written: written}, nil
}

// classify 把 Helm 动作的错误归类。PostRenderError 原样带出（调用方经 ReasonOf 得到 PostRenderRejected）；
// 升级失败后查一次历史：失败的一版是 prevVersion+1，回滚再写一版，所以最新记录是 deployed 且版本号至少
// prevVersion+2 才说明 Helm 已回滚。渲染等在写记录之前就失败的升级没有新版本，不算回滚。
func classify(cfg *action.Configuration, r Release, act Action, prevVersion int, err error, rollback bool) error {
	var pe *PostRenderError
	if errors.As(err, &pe) {
		return err
	}
	if act == ActionUpgrade && rollback {
		if last, herr := latest(cfg, r.Name); herr == nil && last != nil && last.Info != nil &&
			last.Info.Status == rcommon.StatusDeployed && last.Version >= prevVersion+2 {
			return &Error{Reason: ReasonRolledBack, Revision: last.Version,
				Err: fmt.Errorf("upgrade of %s failed and was rolled back (revision %d is deployed): %w", r, last.Version, err)}
		}
	}
	// 安装失败且开了 RollbackOnFailure 时 Helm 已把 release 卸掉，它自己的错误文本会写明；没有可回滚的版本，
	// 所以归为 HelmFailed。
	return &Error{Reason: ReasonHelmFailed, Err: fmt.Errorf("%s of %s failed: %w", act, r, err)}
}

// ManifestObjects 把 release 清单（不含钩子）拆成对象引用，按清单里的顺序（Helm 写清单时已按安装顺序
// 排好）。漂移与健康检查按它逐个 GET；命名空间为空的命名空间级对象由调用方补上 release 命名空间。
func ManifestObjects(manifest string) ([]ObjectRef, error) {
	dec := utilyaml.NewYAMLOrJSONDecoder(strings.NewReader(manifest), 4096)
	var refs []ObjectRef
	for {
		var obj map[string]any
		if err := dec.Decode(&obj); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("helmx: parse release manifest: %w", err)
		}
		if len(obj) == 0 {
			continue
		}
		u := unstructured.Unstructured{Object: obj}
		if u.GetKind() == "" {
			continue
		}
		refs = append(refs, ObjectRef{APIVersion: u.GetAPIVersion(), Kind: u.GetKind(), Namespace: u.GetNamespace(), Name: u.GetName()})
	}
	return refs, nil
}

// ObjectRef 标识 release 清单里的一个对象。
type ObjectRef struct {
	APIVersion, Kind, Namespace, Name string
}

func (o ObjectRef) String() string {
	if o.Namespace == "" {
		return o.APIVersion + "/" + o.Kind + " " + o.Name
	}
	return o.APIVersion + "/" + o.Kind + " " + o.Namespace + "/" + o.Name
}
