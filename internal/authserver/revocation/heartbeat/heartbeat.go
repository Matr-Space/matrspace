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

// Package heartbeat 是撤销列表的心跳（MCP 规格 10.3；RFC 0001 §8.3“缓存的新鲜度”；决定 K-40）：
// matr-controller-manager 每 15 秒改一次 matr-identity 里 Revocation/heartbeat 的注解，网关的撤销列表
// 缓存据此知道自己的 watch 还活着。
//
// 为什么要心跳：撤销条目平时很少变，安静期里网关分不清“没有新撤销”与“watch 断了、看不到新撤销”。
// 后一种情况下带着旧列表放行，等于让刚撤销的会话与令牌继续有效。有了一个定期变化的对象，网关超过
// MaxAge 没看到它变化就按落后处理（依赖撤销列表的认证一律 503），不放行。
//
// 写法（MCP 规格 10.3 的取舍）：心跳对象是一条 Token 类撤销条目（subject heartbeat，reason Heartbeat）。
// spec 不可变，所以不改 spec，只改注解 matrspace.com/beat=<Unix 秒>；spec.expiresAt 是创建时的“现在加
// 5 分钟”，之后就过期了，回收控制器按名字跳过它。网关的撤销列表索引也按名字跳过它，不把它当撤销。
//
// 本包只依赖 API 类型与 controller-runtime 的客户端：controller-manager 引用它，不因此链入网关与授权
// 服务器的代码。
package heartbeat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/go-logr/logr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
)

const (
	// Name 是心跳对象的名字。
	Name = iamv1alpha1.RevocationHeartbeatName
	// AnnotationBeat 是心跳写的注解：最近一次心跳的 Unix 秒。
	AnnotationBeat = "matrspace.com/beat"
	// Interval 是心跳的间隔（MCP 规格 10.3：15 秒）。
	Interval = 15 * time.Second
	// MaxAge 是网关容忍的最长无心跳时间（MCP 规格 10.3、RFC 0001 §8.3：60 秒）：超过它，依赖撤销列表的
	// 认证返回 503。是 Interval 的 4 倍，偶尔丢一两次心跳（apiserver 抖动、controller-manager 换主）不至于
	// 让 MCP 中断。
	MaxAge = 60 * time.Second
	// TTL 是创建心跳对象时写的 spec.expiresAt 距创建的时长（MCP 规格 10.3：5 分钟）。spec 不可变，之后不再改。
	TTL = 5 * time.Minute
)

// BeatTime 返回对象上心跳注解的时刻；没有或解析不了时 ok 为 false。
func BeatTime(obj metav1.Object) (t time.Time, ok bool) {
	v, found := obj.GetAnnotations()[AnnotationBeat]
	if !found {
		return time.Time{}, false
	}
	sec, err := strconv.ParseInt(v, 10, 64)
	if err != nil || sec <= 0 {
		return time.Time{}, false
	}
	return time.Unix(sec, 0), true
}

// Writer 在 controller-manager 里定期写心跳。它满足 controller-runtime 的 manager.Runnable 与
// LeaderElectionRunnable：只在选主的持有者上运行，多副本时不会几处同时写。
type Writer struct {
	// Client 直接写 apiserver（不经缓存读）。
	Client client.Client
	// Namespace 是身份状态的命名空间；为空时取 matr-identity。
	Namespace string
	// Interval 是心跳间隔；为 0 时取 Interval。
	Interval time.Duration
	// Now 供测试替换时钟。
	Now func() time.Time
	// Log 记录写失败。
	Log logr.Logger

	// started 是 Start 开始运行的时刻，lastOK 是最近一次写成功的时刻（都是 Unix 纳秒，0 表示没有）。
	started atomic.Int64
	lastOK  atomic.Int64
}

func (w *Writer) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

func (w *Writer) namespace() string {
	if w.Namespace != "" {
		return w.Namespace
	}
	return iamv1alpha1.IdentityNamespace
}

// NeedLeaderElection 返回 true：只在选主的持有者上写心跳。
func (w *Writer) NeedLeaderElection() bool { return true }

// Start 立即写一次心跳，之后每隔 Interval 写一次，直到 ctx 取消。写失败只记日志、下一轮重试：心跳
// 断了的后果由网关一侧承担（503），这里退出只会让 controller-manager 整个重启。
func (w *Writer) Start(ctx context.Context) error {
	every := w.Interval
	if every <= 0 {
		every = Interval
	}
	w.started.Store(w.now().UnixNano())
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		if err := w.Beat(ctx); err != nil && ctx.Err() == nil {
			w.Log.Error(err, "write revocation heartbeat; the gateway answers 503 for MCP and token refresh if this persists",
				"namespace", w.namespace(), "name", Name)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// Beat 写一次心跳：改注解；对象不存在时创建（首次安装，或被人删了）。
func (w *Writer) Beat(ctx context.Context) error {
	now := w.now()
	beat := strconv.FormatInt(now.Unix(), 10)
	patch, err := json.Marshal(map[string]any{"metadata": map[string]any{"annotations": map[string]string{AnnotationBeat: beat}}})
	if err != nil {
		return err
	}
	key := &iamv1alpha1.Revocation{ObjectMeta: metav1.ObjectMeta{Name: Name, Namespace: w.namespace()}}
	err = w.Client.Patch(ctx, key, client.RawPatch(types.MergePatchType, patch))
	if apierrors.IsNotFound(err) {
		obj := &iamv1alpha1.Revocation{
			ObjectMeta: metav1.ObjectMeta{
				Name: Name, Namespace: w.namespace(),
				Annotations: map[string]string{AnnotationBeat: beat},
			},
			Spec: iamv1alpha1.RevocationSpec{
				Type:      iamv1alpha1.RevocationToken,
				Subject:   Name,
				ExpiresAt: metav1.NewTime(now.Add(TTL)),
				Reason:    iamv1alpha1.RevocationReasonHeartbeat,
			},
		}
		err = w.Client.Create(ctx, obj)
		if apierrors.IsAlreadyExists(err) {
			// 别的副本（换主的间隙）刚建了：改注解即可。
			err = w.Client.Patch(ctx, key, client.RawPatch(types.MergePatchType, patch))
		}
	}
	if err != nil {
		return fmt.Errorf("revocation heartbeat %s/%s: %w", w.namespace(), Name, err)
	}
	w.lastOK.Store(now.UnixNano())
	return nil
}

// LastSuccess 返回最近一次写成功的时刻；还没有成功过时为零值。
func (w *Writer) LastSuccess() time.Time {
	if v := w.lastOK.Load(); v != 0 {
		return time.Unix(0, v)
	}
	return time.Time{}
}

// ReadyCheck 是 controller-manager 的就绪检查（MCP 规格 §23“心跳写入方故障”的缓解）：本副本在写心跳
// （选主的持有者），而超过 MaxAge 没有写成功（从开始运行算起）时不就绪，故障在 Pod 状态上看得见。
// 没有运行心跳的副本（不是持有者）总是就绪。签名与 controller-runtime 的 healthz.Checker 相同。
func (w *Writer) ReadyCheck(_ *http.Request) error {
	started := w.started.Load()
	if started == 0 {
		return nil
	}
	ref := w.lastOK.Load()
	if ref == 0 {
		ref = started
	}
	if silent := w.now().Sub(time.Unix(0, ref)); silent > MaxAge {
		return fmt.Errorf("revocation heartbeat not written for %s (gateway treats the revocation list as stale after %s)",
			silent.Truncate(time.Second), MaxAge)
	}
	return nil
}
