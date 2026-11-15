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

package controllers

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	infrav1alpha1 "matrspace.com/matrspace/providers/host/api/v1alpha1"
)

func TestReconcileSkeletons(t *testing.T) {
	s := runtime.NewScheme()
	if err := infrav1alpha1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	clusterScoped := metav1.ObjectMeta{Name: "demo", Generation: 1}
	namespaced := metav1.ObjectMeta{Name: "demo", Namespace: "matr-capi-demo", Generation: 1}
	objs := []client.Object{
		&infrav1alpha1.Host{ObjectMeta: clusterScoped},
		&infrav1alpha1.HostCluster{ObjectMeta: namespaced},
		&infrav1alpha1.HostMachine{ObjectMeta: namespaced},
		&infrav1alpha1.HostRemediation{ObjectMeta: namespaced},
	}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).Build()

	for _, tc := range []struct {
		name string
		r    reconcile.Reconciler
		key  types.NamespacedName
	}{
		{HostControllerName, &HostReconciler{Client: c}, types.NamespacedName{Name: "demo"}},
		{HostClusterControllerName, &HostClusterReconciler{Client: c}, types.NamespacedName{Namespace: "matr-capi-demo", Name: "demo"}},
		{HostMachineControllerName, &HostMachineReconciler{Client: c}, types.NamespacedName{Namespace: "matr-capi-demo", Name: "demo"}},
		{HostRemediationControllerName, &HostRemediationReconciler{Client: c}, types.NamespacedName{Namespace: "matr-capi-demo", Name: "demo"}},
	} {
		for _, key := range []types.NamespacedName{tc.key, {Namespace: tc.key.Namespace, Name: "missing"}} {
			res, err := tc.r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key})
			if err != nil {
				t.Fatalf("%s: Reconcile(%s) 返回错误：%v", tc.name, key, err)
			}
			if !res.IsZero() {
				t.Fatalf("%s: Reconcile(%s) 不应重新入队，得到 %+v", tc.name, key, res)
			}
		}
	}
}
