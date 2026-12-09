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

// Package scheme 是已有主机 provider 自己的 runtime.Scheme：Kubernetes 内置类型、本 provider 的
// infrastructure.cluster.x-k8s.io，以及按 RFC 0004 §17.7 的权限例外它的控制器要读写的两个内核组。
//
//   - ops.matrspace.com：UpgradePlan、NodeMaintenance、EtcdBackupPolicy、EtcdRestore 的 status 与
//     终结器的写，HubEpoch 与 Recovery 的读（§17.7 例外第 6 项）；
//   - cluster.matrspace.com：matr-hosts 与 matr-registration 里 Enrollment 的读（§17.7 例外第 4 项）。
//
// provider 属于集群生命周期系统扩展，不注册内核的其余组（iam、tenant、delivery、extension），也不
// 依赖内核的 internal/scheme（总体设计 3.2；RFC 0004 §17.7）。
//
// TODO(RFC 0004 §17.7、§23)：例外清单按 §17.7 已知的 7 项定稿，完整清单按 RFC 0004 §23 原型与评估第 6 行的
// 时点补齐（阶段一试跑，阶段二接管之前写定，决定 H-4），届时按清单增减组。
package scheme

import (
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	opsv1alpha1 "matrspace.com/matrspace/api/ops/v1alpha1"
	infrav1alpha1 "matrspace.com/matrspace/providers/host/api/v1alpha1"
)

var builder = runtime.NewSchemeBuilder(
	clientgoscheme.AddToScheme,
	infrav1alpha1.AddToScheme,
	opsv1alpha1.AddToScheme,
	clusterv1alpha1.AddToScheme,
)

// AddToScheme 注册以上各组。
var AddToScheme = builder.AddToScheme

// New 返回注册了以上各组的新 Scheme。
func New() (*runtime.Scheme, error) {
	s := runtime.NewScheme()
	if err := AddToScheme(s); err != nil {
		return nil, err
	}
	return s, nil
}
