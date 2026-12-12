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
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/go-logr/logr"
	"helm.sh/helm/v4/pkg/action"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	"helm.sh/helm/v4/pkg/kube"
	rcommon "helm.sh/helm/v4/pkg/release/common"
	release "helm.sh/helm/v4/pkg/release/v1"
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
	// chart 的对象上，并作为 release 记录的标签。bootstrap 为空，不加归属标签（决定 XK11）。
	OwnerBD string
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
)

// Result 是 InstallOrUpgrade、Reapply 的结果。
type Result struct {
	Action Action
	// Revision 是动作完成后部署着的 Helm 版本号。
	Revision int
	// Manifest 是这一版渲染并经 PostRenderer 处理后的清单（不含钩子）。
	Manifest string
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

// latest 返回 release 版本号最大的那条记录；没有记录时返回 (nil, nil)。
func latest(cfg *action.Configuration, name string) (*release.Release, error) {
	hist, err := action.NewHistory(cfg).Run(name)
	if errors.Is(err, driver.ErrReleaseNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read history of release %s: %w", name, err)
	}
	var newest *release.Release
	for _, h := range hist {
		r, ok := h.(*release.Release)
		if !ok {
			return nil, fmt.Errorf("release %s: unsupported release record %T", name, h)
		}
		if newest == nil || r.Version > newest.Version {
			newest = r
		}
	}
	return newest, nil
}

// Latest 返回 release 最新的一条 Helm 记录（任何状态）；release 不存在时返回 (nil, nil)。
func Latest(ctx context.Context, r Release, o Options) (*release.Release, error) {
	cfg, err := configure(ctx, r, o)
	if err != nil {
		return nil, err
	}
	return latest(cfg, r.Name)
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
	return newError(ReasonHelmPending, "release %s revision %d is %s%s; the platform does not unlock it automatically: "+
		"run `helm rollback %s -n %s` or `helm uninstall %s -n %s` on this cluster, then the next retry proceeds",
		r, rel.Version, st, since, r.Name, r.Namespace, r.Name, r.Namespace)
}

// Plan 报告 InstallOrUpgrade 将做的动作，不改任何东西；release 卡住时返回 ReasonHelmPending。
func Plan(ctx context.Context, r Release, o Options) (Action, *release.Release, error) {
	cfg, err := configure(ctx, r, o)
	if err != nil {
		return "", nil, err
	}
	return plan(cfg, r)
}

func plan(cfg *action.Configuration, r Release) (Action, *release.Release, error) {
	last, err := latest(cfg, r.Name)
	if err != nil {
		return "", nil, err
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
	act, prev, err := plan(cfg, r)
	if err != nil {
		return Result{}, err
	}
	prevVersion := 0
	if prev != nil {
		prevVersion = prev.Version
	}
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
			return Result{Action: act}, classify(cfg, r, act, prevVersion, err, o.RollbackOnFailure)
		}
		return resultOf(act, rel)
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
			return Result{Action: act}, classify(cfg, r, act, prevVersion, err, o.RollbackOnFailure)
		}
		return resultOf(act, rel)
	}
}

// Reapply 用 release 自己记录的 chart 与 values 再升级一次（漂移纠正，实现规格 X3 §7.8：不需要 hub，
// 断连时也能做）。最新记录不是 deployed 时不做，返回 ReasonHelmFailed（卡在进行中时是 ReasonHelmPending）。
func Reapply(ctx context.Context, r Release, o Options) (Result, error) {
	cfg, err := configure(ctx, r, o)
	if err != nil {
		return Result{}, err
	}
	last, err := latest(cfg, r.Name)
	if err != nil {
		return Result{}, err
	}
	if err := pendingError(r, last); err != nil {
		return Result{}, err
	}
	if last == nil || last.Info == nil || last.Info.Status != rcommon.StatusDeployed || last.Chart == nil {
		return Result{}, newError(ReasonHelmFailed, "release %s has no deployed revision to re-apply", r)
	}
	return InstallOrUpgrade(ctx, r, last.Chart, last.Config, o)
}

// Uninstall 卸载 release（删除策略 Delete，实现规格 X3 §7.6）：不留历史，release 不存在时什么也不做，
// 等对象删完。CRD、命名空间与 release 之外的对象不动；Helm 只删带本 release 注解的对象。
func Uninstall(ctx context.Context, r Release, o Options) error {
	timeout, err := o.timeout()
	if err != nil {
		return err
	}
	cfg, err := configure(ctx, r, o)
	if err != nil {
		return err
	}
	un := action.NewUninstall(cfg)
	un.KeepHistory = false
	un.IgnoreNotFound = true
	un.DeletionPropagation = "background"
	un.WaitStrategy = kube.StatusWatcherStrategy
	un.WaitOptions = []kube.WaitOption{kube.WithWaitContext(ctx)}
	un.Timeout = timeout
	if _, err := un.Run(r.Name); err != nil && !errors.Is(err, driver.ErrReleaseNotFound) {
		return newError(ReasonHelmFailed, "uninstall %s: %v", r, err)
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

func resultOf(act Action, rel any) (Result, error) {
	r, ok := rel.(*release.Release)
	if !ok || r == nil {
		return Result{Action: act}, fmt.Errorf("helmx: unexpected release record %T", rel)
	}
	return Result{Action: act, Revision: r.Version, Manifest: r.Manifest}, nil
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
