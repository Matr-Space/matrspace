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

package iam

import (
	"context"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
)

func TestUserReadyCondition(t *testing.T) {
	s := runtime.NewScheme()
	if err := iamv1alpha1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	active := &iamv1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "alice", Generation: 1}}
	disabled := &iamv1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "bob", Generation: 1}, Spec: iamv1alpha1.UserSpec{Disabled: true}}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(active, disabled).WithStatusSubresource(&iamv1alpha1.User{}).Build()
	r := &UserReconciler{Client: c}
	for _, n := range []string{"alice", "bob", "missing"} {
		if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: n}}); err != nil {
			t.Fatalf("%s: %v", n, err)
		}
	}
	var got iamv1alpha1.User
	_ = c.Get(ctx, types.NamespacedName{Name: "alice"}, &got)
	if !meta.IsStatusConditionTrue(got.Status.Conditions, "Ready") {
		t.Fatalf("alice: %+v", got.Status)
	}
	_ = c.Get(ctx, types.NamespacedName{Name: "bob"}, &got)
	if c := meta.FindStatusCondition(got.Status.Conditions, "Ready"); c == nil || c.Reason != "Disabled" {
		t.Fatalf("bob: %+v", got.Status)
	}
}
