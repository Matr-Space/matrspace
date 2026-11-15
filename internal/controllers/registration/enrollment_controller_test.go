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

package registration

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
)

func TestEnrollmentReconcilerSkeleton(t *testing.T) {
	s := runtime.NewScheme()
	if err := clusterv1alpha1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	existing := &clusterv1alpha1.Enrollment{ObjectMeta: metav1.ObjectMeta{Name: "demo", Namespace: "matr-cluster-demo", Generation: 1}}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(existing).Build()
	r := &EnrollmentReconciler{Client: c}

	for _, name := range []string{"demo", "missing"} {
		key := types.NamespacedName{Namespace: "matr-cluster-demo", Name: name}
		res, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key})
		if err != nil {
			t.Fatalf("Reconcile(%s) 返回错误：%v", name, err)
		}
		if !res.IsZero() {
			t.Fatalf("Reconcile(%s) 不应重新入队，得到 %+v", name, res)
		}
	}

	// 骨架不写入：对象保持原样。
	var got clusterv1alpha1.Enrollment
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "matr-cluster-demo", Name: "demo"}, &got); err != nil {
		t.Fatal(err)
	}
	if got.ResourceVersion != existing.ResourceVersion {
		t.Fatalf("骨架不应写入对象：resourceVersion 从 %s 变为 %s", existing.ResourceVersion, got.ResourceVersion)
	}
}
