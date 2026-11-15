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
	opsv1alpha1 "matrspace.com/matrspace/api/ops/v1alpha1"
	infrav1alpha1 "matrspace.com/matrspace/providers/host/api/v1alpha1"
)

func TestNew(t *testing.T) {
	s, err := New()
	if err != nil {
		t.Fatalf("New() 失败：%v", err)
	}
	for _, gv := range []schema.GroupVersion{
		corev1.SchemeGroupVersion,
		infrav1alpha1.GroupVersion,
		opsv1alpha1.GroupVersion,
		clusterv1alpha1.GroupVersion,
	} {
		if !s.IsVersionRegistered(gv) {
			t.Errorf("%s 没有注册", gv)
		}
	}
	// 内核的其余组不在 provider 的 Scheme 里（RFC 0004 §17.7）。
	for _, group := range []string{"iam.matrspace.com", "tenant.matrspace.com", "delivery.matrspace.com", "extension.matrspace.com"} {
		if s.IsVersionRegistered(schema.GroupVersion{Group: group, Version: "v1alpha1"}) {
			t.Errorf("provider 的 Scheme 不应注册 %s", group)
		}
	}
}
