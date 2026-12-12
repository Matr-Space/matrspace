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
	"fmt"
	"slices"

	"github.com/google/uuid"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
)

// IndexClusterID 是 Cluster 上按 spec.clusterID 建的字段索引名（RFC 0002 §4.1“唯一性”）。准入策略看不到别的对象，
// 做不了全平台唯一，所以由集群控制器按这个索引找出声明同一 ID 的 Cluster。网关按证书里的 ID 找 Cluster 时可以注册
// 同一个索引（IndexClusterIDFunc）。
const IndexClusterID = "spec.clusterID"

// IndexClusterIDFunc 是 IndexClusterID 的取值函数：没有 ID 的 Cluster 不进索引。
func IndexClusterIDFunc(o client.Object) []string {
	c, ok := o.(*clusterv1alpha1.Cluster)
	if !ok || c.Spec.ClusterID == "" {
		return nil
	}
	return []string{c.Spec.ClusterID}
}

// NewClusterID 返回一个新的集群 ID：小写的第 4 版随机 UUID（RFC 0002 §4.1）。随机数取自 crypto/rand；
// v0.3.0-alpha.1 分配的 c-<12 位十六进制> 照旧有效，不改写。
func NewClusterID() (string, error) {
	id, err := uuid.NewRandom()
	if err != nil {
		return "", fmt.Errorf("generate cluster ID: %w", err)
	}
	return id.String(), nil
}

// clustersWithID 列出声明 id 的全部 Cluster 的名字（含 c 自己），按名字排序。
func clustersWithID(ctx context.Context, r client.Reader, id string) ([]string, error) {
	var list clusterv1alpha1.ClusterList
	if err := r.List(ctx, &list, client.MatchingFields{IndexClusterID: id}); err != nil {
		return nil, fmt.Errorf("list clusters by ID: %w", err)
	}
	out := make([]string, 0, len(list.Items))
	for i := range list.Items {
		// 索引在缓存里，按取值函数再核对一遍，免得测试替身的索引与真实的不一致时误判。
		if list.Items[i].Spec.ClusterID == id {
			out = append(out, list.Items[i].Name)
		}
	}
	slices.Sort(out)
	return out, nil
}

// IDConflicts 返回与 c 声明同一集群 ID 的其他 Cluster 的名字（按名字排序）；没有 ID 时返回 nil。r 要带 IndexClusterID
// 索引：在 matr-controller-manager 里，集群控制器的 SetupWithManager 已经在 Manager 的缓存上注册了它，同一 Manager
// 里的注册控制器直接用 mgr.GetClient() 即可，不能再注册一次（controller-runtime 对同名索引报 indexer conflict，
// Manager 起不来）。别的进程（例如网关）在自己的缓存上注册：
// mgr.GetFieldIndexer().IndexField(ctx, &Cluster{}, IndexClusterID, IndexClusterIDFunc)。
//
// Cluster 上的 ClusterIDConflict 条件要等集群控制器下一次调谐才更新；注册控制器在签发、网关在认证机器证书时，
// 应当用它直接查一遍，不只看条件（RFC 0002 §4.1：冲突期间这个 ID 的证书一律拒绝）。
func IDConflicts(ctx context.Context, r client.Reader, c *clusterv1alpha1.Cluster) ([]string, error) {
	if c.Spec.ClusterID == "" {
		return nil, nil
	}
	peers, err := clustersWithID(ctx, r, c.Spec.ClusterID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(peers, func(n string) bool { return n == c.Name }), nil
}
