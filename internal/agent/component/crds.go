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

package component

import (
	"context"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"matrspace.com/matrspace/internal/delivery/helmx"
)

// applyCRDs 是实现规格 X3 §7.3 第 8 步（RFC 0003 §12.3 第 2 条；总体设计 4.7“CRD 先于 chart”）：chart 与
// 子 chart 的 crds/ 由平台以 matr-extension 先应用并等 Established，Helm 一律 SkipCRDs。存储版本被去掉
// 时不写任何 CRD（CRDStoredVersionRemoved，RFC 0002 §6.7）。返回应用过的 CRD 名，记进 Record。CRD 不随
// 卸载删除（总体设计 4.7 第 1 条）。
//
// 只应用 Helm 实际会带上的 CRD：按最终的 values 处理依赖之后，condition 或 tags 关掉的子 chart 的 crds/
// 不算（helmx.EnabledCRDs；复核修正：否则关掉 gpu 里的 NFD 的集群，管理员自己装的 NFD CRD 会被强制接管）。
// 处理依赖会就地改 chart，所以这里从 archive 另载一份，交给 Helm 的那一份保持原样。
func (e *Engine) applyCRDs(ctx context.Context, c client.Client, bundle string, archive []byte, vals map[string]any) ([]string, error) {
	ch, err := loadChartArchive(archive)
	if err != nil {
		return nil, err
	}
	crds, err := helmx.EnabledCRDs(ch, vals)
	if err != nil {
		return nil, failDefault(reasonChartInvalid, err)
	}
	if len(crds) == 0 {
		return nil, nil
	}
	if err := helmx.ApplyCRDs(ctx, c, bundle, crds); err != nil {
		return nil, failDefault(ReasonCRDApplyFailed, err)
	}
	names := make([]string, 0, len(crds))
	for _, u := range crds {
		names = append(names, u.GetName())
	}
	return names, nil
}
