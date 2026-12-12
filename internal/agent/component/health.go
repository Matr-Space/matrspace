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

package component

import (
	"context"
	"fmt"

	kstatus "github.com/fluxcd/cli-utils/pkg/kstatus/status"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	"matrspace.com/matrspace/internal/delivery/helmx"
)

// healthReport 是 release 清单里各对象的状况（实现规格 X3 §7.8）。就绪按 kstatus 计算（Helm 的 watcher
// 等待用的也是它），所以 Apply 之后与漂移检查时的判定一致。
type healthReport struct {
	// checked 为假时没有逐个检查（健康检查为 None），Ready 报 HealthChecksDisabled。
	checked bool
	objects int32
	ready   int32
	failed  int32
	// missing 是 GET 返回 NotFound 的对象。
	missing []helmx.ObjectRef
	// firstBad 是第一个不就绪的对象与原因，写进 Ready=False 的消息。
	firstBad string
	failures []deliveryv1alpha1.ApplyFailure
}

// uncheckedHealth 是不做健康检查时的报告：对象数照记，都算就绪。
func uncheckedHealth(refs []helmx.ObjectRef) healthReport {
	n := int32(len(refs))
	return healthReport{objects: n, ready: n}
}

func (h healthReport) condition(s *applyStatus) metav1.Condition {
	switch {
	case !h.checked:
		return s.cond(deliveryv1alpha1.ConditionReady, metav1.ConditionTrue, ReasonHealthChecksDisabled, "health checks are disabled (healthChecks: None)")
	case h.firstBad == "":
		return s.cond(deliveryv1alpha1.ConditionReady, metav1.ConditionTrue, ReasonReady, fmt.Sprintf("%d/%d objects ready", h.ready, h.objects))
	default:
		return s.cond(deliveryv1alpha1.ConditionReady, metav1.ConditionFalse, ReasonDegraded,
			fmt.Sprintf("%d/%d objects ready; first not ready: %s", h.ready, h.objects, h.firstBad))
	}
}

func (h *healthReport) fail(obj, msg string) {
	if h.firstBad == "" {
		h.firstBad = obj + ": " + msg
	}
	if len(h.failures) < statusMaxFailures {
		h.failures = append(h.failures, deliveryv1alpha1.ApplyFailure{Object: clipMessage(obj, statusMaxFailureBytes), Message: clipMessage(msg, statusMaxFailureBytes)})
	}
}

// inspectRelease 逐个 GET release 清单里的对象（以 matr-installer 的身份），记下缺失的对象；health 为真时再用
// kstatus 计算就绪。清单里没写命名空间的命名空间级对象落在 release 命名空间（Helm 安装时就是这样填的）。
func inspectRelease(ctx context.Context, c client.Client, ns string, refs []helmx.ObjectRef, health bool) (healthReport, error) {
	h := healthReport{checked: health, objects: int32(len(refs))}
	for _, ref := range refs {
		gv, err := schema.ParseGroupVersion(ref.APIVersion)
		if err != nil {
			h.fail(ref.String(), err.Error())
			continue
		}
		u := &unstructured.Unstructured{}
		u.SetGroupVersionKind(gv.WithKind(ref.Kind))
		key := types.NamespacedName{Namespace: ref.Namespace, Name: ref.Name}
		namespaced, err := c.IsObjectNamespaced(u)
		if err != nil {
			// 种类不认识了（例如 CRD 被人删了）：对象当然也不在。
			h.missing = append(h.missing, ref)
			h.fail(ref.String(), "kind is not served: "+err.Error())
			continue
		}
		if !namespaced {
			key.Namespace = ""
		} else if key.Namespace == "" {
			key.Namespace = ns
		}
		if err := c.Get(ctx, key, u); err != nil {
			if apierrors.IsNotFound(err) {
				h.missing = append(h.missing, ref)
				h.fail(ref.String(), "not found")
				continue
			}
			if ctx.Err() != nil {
				return h, ctx.Err()
			}
			return h, fmt.Errorf("get %s: %w", ref, err)
		}
		if !health {
			h.ready++
			continue
		}
		r, err := kstatus.Compute(u)
		if err != nil {
			h.fail(ref.String(), "compute status: "+err.Error())
			continue
		}
		switch r.Status {
		case kstatus.CurrentStatus:
			h.ready++
		case kstatus.FailedStatus:
			h.failed++
			h.fail(ref.String(), string(r.Status)+": "+r.Message)
		default:
			h.fail(ref.String(), string(r.Status)+": "+r.Message)
		}
	}
	if !health {
		// 只查存在性时，Ready 仍报 HealthChecksDisabled；缺失的对象由漂移条件报告。
		h.firstBad = ""
	}
	return h, nil
}

// health 是 Apply 之后的健康检查：Helm 的 watcher 已经等到就绪，这里再读一次，把计数与第一个不就绪的
// 对象写进状态。读失败时不让 Apply 失败（Helm 动作已经成功），报 Degraded。
func (e *Engine) health(ctx context.Context, c client.Client, ns string, refs []helmx.ObjectRef, enabled bool) healthReport {
	if !enabled {
		return uncheckedHealth(refs)
	}
	h, err := inspectRelease(ctx, c, ns, refs, true)
	if err != nil {
		h.fail("health check", err.Error())
	}
	return h
}
