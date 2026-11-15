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

// Package scheme 汇总内核进程要用的 runtime.Scheme：Kubernetes 内置类型与内核的六个 API 组
// （api/ module 的 iam、tenant、cluster、delivery、extension、ops）。
//
// 分两组注册，供不同进程按需组合：
//
//   - Kubernetes：client-go 的内置类型；
//   - Platform：api/ 下内核的六个组（总体设计第 6 节）。
//
// 已有主机 provider 的 infrastructure.cluster.x-k8s.io 不在这里：provider 属于集群生命周期系统扩展
// （总体设计 3.2；RFC 0004 §17.7），内核不依赖它的类型；它的 Scheme 在 providers/host/scheme。
// 归扩展的 app、ai 两组同样不在内核（总体设计第 6 节）。
package scheme

import (
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	extensionv1alpha1 "matrspace.com/matrspace/api/extension/v1alpha1"
	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	opsv1alpha1 "matrspace.com/matrspace/api/ops/v1alpha1"
	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
)

// AddKubernetes 注册 Kubernetes 内置类型。
var AddKubernetes = clientgoscheme.AddToScheme

var platformBuilder = runtime.NewSchemeBuilder(
	iamv1alpha1.AddToScheme,
	tenantv1alpha1.AddToScheme,
	clusterv1alpha1.AddToScheme,
	deliveryv1alpha1.AddToScheme,
	extensionv1alpha1.AddToScheme,
	opsv1alpha1.AddToScheme,
)

// AddPlatform 注册内核的六个 API 组。
var AddPlatform = platformBuilder.AddToScheme

var allBuilder = runtime.NewSchemeBuilder(AddKubernetes, AddPlatform)

// AddAll 注册以上两组。
var AddAll = allBuilder.AddToScheme

// New 返回注册了以上两组的新 Scheme。
func New() (*runtime.Scheme, error) {
	s := runtime.NewScheme()
	if err := AddAll(s); err != nil {
		return nil, err
	}
	return s, nil
}
