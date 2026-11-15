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

// Package pull 是 agent 的拉取与应用（连接 (2)）：经 /agent/v1/hub/ watch 本集群命名空间里的
// BundleDeployment，取回内容，按类与顺序应用，上报状态。
//
// 设计依据：总体设计 3.3 连接 (2)、4.4“拉取”；RFC 0002 §6.1（拉取连接上的内容）、§6.3
// （BundleDeployment）、§6.8（agent 侧的应用）、§6.9（断连自治与恢复后对账）、§6.10（状态上报）。
//
// TODO(RFC 0002 §3)：自研薄 agent 还是以 OCM 为内核，待总体设计 11.1 第 2 项验证。
package pull

import (
	"context"

	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
)

// Name 是本模块的名字。
const Name = "pull"

// Puller 是拉取模块。Start 一直运行到 ctx 取消。
type Puller interface {
	// Name 返回模块名。
	Name() string
	// Start 运行拉取循环，直到 ctx 取消。
	Start(ctx context.Context) error
	// Paused 报告下发是否暂停及原因：契约版本超出范围、hub 纪元变化后的恢复暂停等（RFC 0002 §6.1、§12.2）。
	Paused() (paused bool, reason string)
}

// Applier 应用一个 BundleDeployment 的内容。
//
// TODO(RFC 0002 §6.8)：按 System → Tenant → Component → Extension 的顺序、先收窄后新增、
// 清单类用 server-side apply、chart 类用 Helm 4 SDK；脚手架不引入 Helm。
type Applier interface {
	Apply(ctx context.Context, bd *deliveryv1alpha1.BundleDeployment) error
}

// Noop 是空实现：不连接 hub，不应用任何内容，只等待 ctx 取消。
type Noop struct{}

var _ Puller = Noop{}

// Name 实现 Puller。
func (Noop) Name() string { return Name }

// Start 实现 Puller。
//
// TODO(RFC 0002 §6.1)：list 与 watch BundleDeployment、取公钥集与信任包、心跳 Lease、时钟偏差。
// TODO(RFC 0002 §6.9)：断连自治、重连后按顺序对账（先系统类与租户类，再接受隧道请求）。
func (Noop) Start(ctx context.Context) error {
	<-ctx.Done()
	return nil
}

// Paused 实现 Puller。空实现从不暂停。
func (Noop) Paused() (bool, string) { return false, "" }
