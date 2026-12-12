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
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
)

func TestAllowsNewEnvironments(t *testing.T) {
	deleting := metav1.NewTime(testNow)
	mk := func(name string, typ clusterv1alpha1.ClusterType, allow *bool, isDeleting bool) clusterv1alpha1.Cluster {
		c := clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: clusterv1alpha1.ClusterSpec{Type: typ}}
		if allow != nil {
			c.Spec.Tenancy = &clusterv1alpha1.ClusterTenancy{AllowNewEnvironments: allow}
		}
		if isDeleting {
			c.DeletionTimestamp = &deleting
		}
		return c
	}
	hub := mk("host", clusterv1alpha1.ClusterTypeHub, nil, false)
	hubYes := mk("host", clusterv1alpha1.ClusterTypeHub, ptr.To(true), false)
	hubNo := mk("host", clusterv1alpha1.ClusterTypeHub, ptr.To(false), false)
	edge := mk("edge", clusterv1alpha1.ClusterTypeManaged, nil, false)
	edgeNo := mk("edge", clusterv1alpha1.ClusterTypeManaged, ptr.To(false), false)
	edgeDeleting := mk("edge", clusterv1alpha1.ClusterTypeManaged, nil, true)
	edgeDeletingYes := mk("edge", clusterv1alpha1.ClusterTypeManaged, ptr.To(true), true)
	built := mk("built", clusterv1alpha1.ClusterTypeSelfBuilt, nil, false)

	for _, tc := range []struct {
		name   string
		target clusterv1alpha1.Cluster
		all    []clusterv1alpha1.Cluster
		want   bool
	}{
		{"single-cluster hub", hub, []clusterv1alpha1.Cluster{hub}, true},
		{"hub with a managed cluster", hub, []clusterv1alpha1.Cluster{hub, edge}, false},
		{"hub with a self-built cluster", hub, []clusterv1alpha1.Cluster{hub, built}, false},
		// 删除完成前的其他集群照样算（RFC 0002 §13.3“删除完成后不计”）。
		{"hub with a cluster being deleted", hub, []clusterv1alpha1.Cluster{hub, edgeDeleting}, false},
		{"hub explicitly allowed", hubYes, []clusterv1alpha1.Cluster{hubYes, edge}, true},
		{"hub explicitly denied", hubNo, []clusterv1alpha1.Cluster{hubNo}, false},
		{"managed by default", edge, []clusterv1alpha1.Cluster{hub, edge}, true},
		{"self-built by default", built, []clusterv1alpha1.Cluster{hub, built}, true},
		{"managed explicitly denied", edgeNo, []clusterv1alpha1.Cluster{hub, edgeNo}, false},
		{"target being deleted", edgeDeleting, []clusterv1alpha1.Cluster{hub, edgeDeleting}, false},
		{"target being deleted ignores the explicit value", edgeDeletingYes, []clusterv1alpha1.Cluster{hub, edgeDeletingYes}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := AllowsNewEnvironments(&tc.target, tc.all); got != tc.want {
				t.Fatalf("AllowsNewEnvironments = %v, want %v", got, tc.want)
			}
		})
	}
}
