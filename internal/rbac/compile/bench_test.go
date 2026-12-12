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

package compile

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
)

// largeFixture 是性能表的场景（tenancy 规格 §19.5；RFC 0002 §6.4 的容量估算）：一个完整档集群上 20 个企业空间、
// 每个 100 个项目、每个项目一个环境，共 2,000 个环境命名空间；每个企业空间绑两个企业空间角色，每个项目绑三个
// 项目角色（企业空间 admin 的绑定另带平台管理员的组），每个命名空间 5 个 RoleBinding。
func largeFixture(b *testing.B) *Snapshot {
	f := newFixture(b)
	f.cluster("prod", clusterv1alpha1.ClusterTypeManaged, memberClusterID)
	f.grb("admins", iamv1alpha1.GlobalRolePlatformAdmin, "root")
	for w := range 20 {
		ws := fmt.Sprintf("ws%02d", w)
		f.workspace(ws, "prod")
		f.wrb(ws, "admins", "admin", "a")
		f.wrb(ws, "viewers", "viewer", "v")
		for p := range 100 {
			project := fmt.Sprintf("p%03d", p)
			f.project(ws, project, env{"prod", "prod", ""})
			f.prb(ws, project, "admins", "admin", "a")
			f.prb(ws, project, "devs", "developer", "d")
			f.prb(ws, project, "viewers", "viewer", "v")
		}
	}
	return f.s
}

// BenchmarkRenderCluster2000 记录 2,000 个环境命名空间时一个集群的渲染耗时（性能表的目标是 2 秒以内），以及
// 租户内容 gzip 后的体积（V-R5：按企业空间分片，每片的体积决定是否要分桶，RFC 0002 §6.5）。
func BenchmarkRenderCluster2000(b *testing.B) {
	s := largeFixture(b)
	c, err := Compile(s, DefaultOptions())
	if err != nil {
		b.Fatal(err)
	}
	var p *ClusterProducts
	for b.Loop() {
		if p, err = c.Cluster("prod"); err != nil {
			b.Fatal(err)
		}
	}
	if p.RBAC.RoleBindings != 2000*5 {
		b.Fatalf("role bindings = %d, want %d", p.RBAC.RoleBindings, 2000*5)
	}
	var maxShard, total int
	for i := range p.Workspaces {
		n := gzipSize(b, p.Workspaces[i].Objects())
		total += n
		maxShard = max(maxShard, n)
	}
	var roles []runtime.Object
	for _, r := range p.Roles {
		roles = append(roles, r)
	}
	b.ReportMetric(float64(gzipSize(b, roles)), "tenant.roles-gzip-bytes")
	b.ReportMetric(float64(maxShard), "max-ws-shard-gzip-bytes")
	b.ReportMetric(float64(total), "all-ws-shards-gzip-bytes")
}

// BenchmarkCompileAndRenderHub2000 记录同一场景下展平全部角色并渲染 hub 产物的耗时。
func BenchmarkCompileAndRenderHub2000(b *testing.B) {
	s := largeFixture(b)
	for b.Loop() {
		c, err := Compile(s, DefaultOptions())
		if err != nil {
			b.Fatal(err)
		}
		if _, err := c.Hub(); err != nil {
			b.Fatal(err)
		}
	}
}

func gzipSize(b *testing.B, objs []runtime.Object) int {
	us, err := Unstructured(objs...)
	if err != nil {
		b.Fatal(err)
	}
	raw, err := json.Marshal(us)
	if err != nil {
		b.Fatal(err)
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		b.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		b.Fatal(err)
	}
	return buf.Len()
}
