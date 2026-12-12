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

package cluster

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	opsv1alpha1 "matrspace.com/matrspace/api/ops/v1alpha1"
)

// HubEpochName 是 HubEpochInitializer 的日志名。
const HubEpochName = "hub-epoch"

// HubEpochInitializer 在 HubEpoch/current 不存在时创建它：{sequence: 1, id: <12 位十六进制随机>}（多集群规格
// MC-04；RFC 0002 §12.1“首次安装时由 matrctl（或用 Helm 安装时由集群控制器）创建”）。之后只有恢复围栏改它，
// 这里从不改已有的纪元：改了就等于对全部 agent 宣布一次恢复。
//
// 它是 manager.Runnable，只在选主成功的副本上跑；建好或已存在即返回。
type HubEpochInitializer struct {
	// Client 用来建 HubEpoch。
	Client client.Client
	// Reader 读 HubEpoch；用不经缓存的读者（mgr.GetAPIReader()），matr-controller-manager 对 hubepochs 只有
	// get 与 create。
	Reader client.Reader
	// Rand 供测试替换随机源；为空时用 crypto/rand。
	Rand io.Reader
	// RetryInterval 是失败后的重试间隔；为零时 5 秒。
	RetryInterval time.Duration
}

// +kubebuilder:rbac:groups=ops.matrspace.com,resources=hubepochs,verbs=get;create

// Start 实现 manager.Runnable。
func (e *HubEpochInitializer) Start(ctx context.Context) error {
	log := logf.FromContext(ctx).WithName(HubEpochName)
	retry := e.RetryInterval
	if retry <= 0 {
		retry = 5 * time.Second
	}
	for {
		created, err := e.ensure(ctx)
		if err == nil {
			if created != nil {
				log.Info("created the hub epoch", "sequence", created.Spec.Sequence, "id", created.Spec.ID)
			}
			return nil
		}
		log.Error(err, "ensure the hub epoch; retrying")
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(retry):
		}
	}
}

// NeedLeaderElection 实现 manager.LeaderElectionRunnable。
func (e *HubEpochInitializer) NeedLeaderElection() bool { return true }

// ensure 返回新建的纪元；已存在时返回 nil。
func (e *HubEpochInitializer) ensure(ctx context.Context) (*opsv1alpha1.HubEpoch, error) {
	var cur opsv1alpha1.HubEpoch
	err := e.Reader.Get(ctx, client.ObjectKey{Name: opsv1alpha1.HubEpochName}, &cur)
	if err == nil {
		return nil, nil
	}
	if !apierrors.IsNotFound(err) {
		return nil, fmt.Errorf("get hub epoch: %w", err)
	}
	id, err := newEpochID(e.Rand)
	if err != nil {
		return nil, err
	}
	ep := &opsv1alpha1.HubEpoch{
		ObjectMeta: metav1.ObjectMeta{Name: opsv1alpha1.HubEpochName},
		Spec:       opsv1alpha1.HubEpochSpec{EpochRef: opsv1alpha1.EpochRef{Sequence: 1, ID: id}},
	}
	if err := e.Client.Create(ctx, ep, client.FieldOwner(FieldManager)); err != nil {
		if apierrors.IsAlreadyExists(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("create hub epoch: %w", err)
	}
	return ep, nil
}

// newEpochID 返回 12 位小写十六进制随机数（HubEpoch 的 id，RFC 0002 §12.1）。
func newEpochID(r io.Reader) (string, error) {
	if r == nil {
		r = rand.Reader
	}
	var b [6]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return "", fmt.Errorf("generate hub epoch id: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}
