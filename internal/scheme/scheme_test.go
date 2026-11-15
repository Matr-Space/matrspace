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

package scheme

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	deliveryv1alpha1 "matrspace.com/matrspace/api/delivery/v1alpha1"
	extensionv1alpha1 "matrspace.com/matrspace/api/extension/v1alpha1"
	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	opsv1alpha1 "matrspace.com/matrspace/api/ops/v1alpha1"
	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
)

func TestNewRegistersKernelGroups(t *testing.T) {
	s, err := New()
	if err != nil {
		t.Fatalf("New() 失败：%v", err)
	}

	for _, gv := range []schema.GroupVersion{
		corev1.SchemeGroupVersion,
		iamv1alpha1.GroupVersion,
		tenantv1alpha1.GroupVersion,
		clusterv1alpha1.GroupVersion,
		deliveryv1alpha1.GroupVersion,
		extensionv1alpha1.GroupVersion,
		opsv1alpha1.GroupVersion,
	} {
		if !s.IsVersionRegistered(gv) {
			t.Errorf("%s 没有注册", gv)
		}
	}

	// 抽查几个代表性的类型。
	for _, gvk := range []schema.GroupVersionKind{
		clusterv1alpha1.GroupVersion.WithKind("Cluster"),
		deliveryv1alpha1.GroupVersion.WithKind("BundleDeployment"),
		opsv1alpha1.GroupVersion.WithKind("UpgradePlan"),
	} {
		if !s.Recognizes(gvk) {
			t.Errorf("%s 没有注册", gvk)
		}
	}

	// 内核不注册系统扩展与扩展的组（总体设计 3.2、第 6 节；RFC 0004 §17.7）。
	for _, gv := range []schema.GroupVersion{
		{Group: "infrastructure.cluster.x-k8s.io", Version: "v1alpha1"},
		{Group: "app.matrspace.com", Version: "v1alpha1"},
		{Group: "ai.matrspace.com", Version: "v1alpha1"},
	} {
		if s.IsVersionRegistered(gv) {
			t.Errorf("内核的 Scheme 不应注册 %s", gv)
		}
	}
}
