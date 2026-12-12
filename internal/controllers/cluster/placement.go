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
	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
)

// AllowsNewEnvironments 报告新的项目环境能否落到 target 上（RFC 0002 §13.3、§13.4；多集群规格 MC-04 第 8 步）。
// all 是 hub 上现有的全部平台 Cluster（含 target 自己与删除中的）。规则：
//
//   - target 删除中：否。它不再接收任何新内容（RFC 0002 §8.3 不变量 1），显式设的值也不例外；
//   - spec.tenancy.allowNewEnvironments 显式设了：按设的值；
//   - Hub 类型未设：存在任何非 Hub、还没删除完的 Cluster（含尚未入网的）时为否，否则为是。单集群部署里 hub 是租户
//     工作负载唯一的落点；多集群部署默认不承载，新环境落到成员集群（决定 H-2）；
//   - 其他类型未设：是。
//
// 只管新环境，已有的环境不受影响；CRD 不给这个字段设默认值，这里求值、不改写 spec。放置还要另满足企业空间的
// 授权（租户准入 13.3），由项目控制器一并判断。
func AllowsNewEnvironments(target *clusterv1alpha1.Cluster, all []clusterv1alpha1.Cluster) bool {
	if target.DeletionTimestamp != nil {
		return false
	}
	if t := target.Spec.Tenancy; t != nil && t.AllowNewEnvironments != nil {
		return *t.AllowNewEnvironments
	}
	if target.Spec.Type != clusterv1alpha1.ClusterTypeHub {
		return true
	}
	for i := range all {
		if all[i].Spec.Type != clusterv1alpha1.ClusterTypeHub {
			return false
		}
	}
	return true
}
