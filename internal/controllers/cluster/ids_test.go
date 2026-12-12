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
	"regexp"
	"slices"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
)

// uuidV4 是小写的第 4 版 UUID：第 13 位是 4，第 17 位是变体 8、9、a、b（RFC 9562 §5.4）。
var uuidV4 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// clusterIDPattern 与 ClusterSpec.ClusterID 的 CRD 校验相同（DNS 标签，至多 63 个字符）。
var clusterIDPattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

func isUUIDv4(s string) bool { return uuidV4.MatchString(s) }

func TestNewClusterID(t *testing.T) {
	seen := map[string]bool{}
	for range 1000 {
		id, err := NewClusterID()
		if err != nil {
			t.Fatal(err)
		}
		if !isUUIDv4(id) {
			t.Fatalf("%q is not a lower-case UUIDv4", id)
		}
		// 集群 ID 要进证书的 URI SAN、Lease 持有者与 NamespaceClaim 名，CRD 限为 DNS 标签。
		if len(id) > 63 || !clusterIDPattern.MatchString(id) {
			t.Fatalf("%q does not pass the CRD pattern", id)
		}
		if seen[id] {
			t.Fatalf("duplicate ID %q", id)
		}
		seen[id] = true
	}
}

func TestClustersWithID(t *testing.T) {
	mk := func(name, id string) *clusterv1alpha1.Cluster {
		return &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec: clusterv1alpha1.ClusterSpec{Type: clusterv1alpha1.ClusterTypeManaged, ClusterID: id}}
	}
	c := newClient(t, mk("b", "x"), mk("a", "x"), mk("c", "y"), mk("d", ""))
	got, err := clustersWithID(context.Background(), c, "x")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("clustersWithID(x) = %v", got)
	}
	if v := IndexClusterIDFunc(mk("d", "")); v != nil {
		t.Fatalf("a Cluster without an ID must not be indexed: %v", v)
	}
	if v := IndexClusterIDFunc(&clusterv1alpha1.ClusterReport{}); v != nil {
		t.Fatalf("other kinds must not be indexed: %v", v)
	}
	var _ client.IndexerFunc = IndexClusterIDFunc

	b := &clusterv1alpha1.Cluster{}
	if err := c.Get(context.Background(), client.ObjectKey{Name: "b"}, b); err != nil {
		t.Fatal(err)
	}
	if got, err := IDConflicts(context.Background(), c, b); err != nil || !slices.Equal(got, []string{"a"}) {
		t.Fatalf("IDConflicts(b) = %v, %v", got, err)
	}
	if got, _ := IDConflicts(context.Background(), c, mk("c", "y")); len(got) != 0 {
		t.Fatalf("IDConflicts(c) = %v", got)
	}
	if got, _ := IDConflicts(context.Background(), c, mk("d", "")); got != nil {
		t.Fatalf("IDConflicts without an ID = %v", got)
	}
}
