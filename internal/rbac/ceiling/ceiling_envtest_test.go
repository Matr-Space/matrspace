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

package ceiling

import (
	"testing"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"matrspace.com/matrspace/internal/envtestutil"
)

// TestResourceScopesMatchDiscovery 用真实 kube-apiserver 的发现文档核对 clusterScoped：表里每个资源（含子
// 资源）是集群级还是命名空间级，决定了 Namespaced 去掉哪些。envtest 没有 metrics-server，metrics.k8s.io
// 不在发现文档里，跳过。
func TestResourceScopesMatchDiscovery(t *testing.T) {
	if testing.Short() {
		t.Skip("-short：跳过 envtest")
	}
	env := &envtest.Environment{BinaryAssetsDirectory: envtestutil.Assets(t)}
	cfg, err := env.Start()
	if err != nil {
		t.Fatalf("启动 envtest 失败：%v", err)
	}
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Logf("停止 envtest 失败：%v", err)
		}
	})

	dc, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, lists, err := dc.ServerGroupsAndResources()
	if err != nil {
		t.Fatalf("discovery: %v", err)
	}
	namespaced := map[schema.GroupResource]bool{}
	for _, l := range lists {
		gv, err := schema.ParseGroupVersion(l.GroupVersion)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range l.APIResources {
			namespaced[schema.GroupResource{Group: gv.Group, Resource: r.Name}] = r.Namespaced
		}
	}

	checked := 0
	for _, rows := range [][]rule{nonSensitiveRead, tenantCeilingBuiltin} {
		for _, r := range rows {
			for _, res := range r.resources {
				gr := schema.GroupResource{Group: r.group, Resource: res}
				ns, served := namespaced[gr]
				if !served {
					if gr.Group != "metrics.k8s.io" {
						t.Errorf("%v is not served by kube-apiserver", gr)
					}
					continue
				}
				checked++
				if clusterScoped[gr] == ns {
					t.Errorf("%v: clusterScoped = %v, but discovery says namespaced = %v", gr, clusterScoped[gr], ns)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("nothing checked")
	}
}
