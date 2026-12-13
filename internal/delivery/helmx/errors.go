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
	"errors"
	"fmt"
)

// 失败原因。名字与组件类 BundleDeployment 的条件原因相同（实现规格 X3 §7.7），调用方原样写进状态。
const (
	// ReasonChartInvalid：chart 不是 apiVersion v2，或 crds/ 里有不是 apiextensions.k8s.io/v1 CRD 的文档。
	ReasonChartInvalid = "ChartInvalid"
	// ReasonPostRenderRejected：渲染结果违反组件 chart 契约（PostRenderError 给出具体的一条）。
	ReasonPostRenderRejected = "PostRenderRejected"
	// ReasonCRDStoredVersionRemoved：新 CRD 去掉了集群里仍存着数据的版本（RFC 0002 §6.7）。
	ReasonCRDStoredVersionRemoved = "CRDStoredVersionRemoved"
	// ReasonCRDNotEstablished：CRD 在时限内没有 Established。
	ReasonCRDNotEstablished = "CRDNotEstablished"
	// ReasonCRDConflict：集群里同名 CRD 的 installation-uid 注解属于别的扩展。
	ReasonCRDConflict = "CRDConflict"
	// ReasonNamespaceFailed：release 命名空间或其中的拉取凭据写不进去。
	ReasonNamespaceFailed = "NamespaceFailed"
	// ReasonHelmPending：release 的最新记录处在 pending-* 或 uninstalling，需要集群管理员处理（决定 X3-D12）。
	ReasonHelmPending = "HelmPending"
	// ReasonHelmFailed：Helm 动作失败，没有回滚（或没有可回滚的版本）。
	ReasonHelmFailed = "HelmFailed"
	// ReasonRolledBack：升级失败，已回滚到上一个成功的版本（RFC 0002 §6.7“状态报告 Failed 并注明已回滚”）。
	ReasonRolledBack = "RolledBack"
	// ReasonReleaseNotOwned：release 已经存在，最新记录却不是驱动这次应用的 BundleDeployment 写的（没有
	// delivery.matrspace.com/bundledeployment=<BD 名>，例如 bootstrap 装的 release）。平台不接管它。
	ReasonReleaseNotOwned = "ReleaseNotOwned"
	// ReasonReleaseRecordChanged：release 的 Helm 记录里有调用方最后一次动作之后别人写进或改过的内容
	// （Options.TrustedRecords），或 Helm 按 Secret 名读到的记录与按标签列出来的对不上（checkKeys）。平台不按
	// 这样的记录升级、纠正或卸载。Reapply 另在最新一版不是调用方最后部署的那一版、回滚目标或动作之后读回的
	// 新一条不是这份内容时返回它（复核修正 S13 及其复核）。
	ReasonReleaseRecordChanged = "ReleaseRecordChanged"
)

// Error 是带原因的失败。Helm 自己的错误包在 Err 里。
type Error struct {
	Reason string
	Err    error
	// Revision 对 ReasonRolledBack 是回滚后在集群里生效的 Helm 版本号，对 ReasonHelmPending 是卡住的那一版；
	// 其余原因为零。
	Revision int
}

func (e *Error) Error() string {
	if e.Err == nil {
		return e.Reason
	}
	return e.Reason + ": " + e.Err.Error()
}

func (e *Error) Unwrap() error { return e.Err }

func newError(reason string, format string, a ...any) *Error {
	return &Error{Reason: reason, Err: fmt.Errorf(format, a...)}
}

// ReasonOf 返回错误链里第一个 *Error 或 *PostRenderError 的原因；都没有时为空。
func ReasonOf(err error) string {
	var pe *PostRenderError
	if errors.As(err, &pe) {
		return ReasonPostRenderRejected
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Reason
	}
	return ""
}
