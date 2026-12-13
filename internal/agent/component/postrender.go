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

	"helm.sh/helm/v4/pkg/kube"
	"k8s.io/client-go/rest"

	"matrspace.com/matrspace/internal/delivery/helmx"
)

// helmOptions 组出一次 Helm 动作的选项：
//   - PostRenderer（helmx.PostRenderer，实现规格 X3 §7.5）要求镜像是 <imageRegistry>/…@sha256:<digest>，
//     imageRegistry 取自已核对过的 values（loadValues 保证它等于本集群仓库端点加 /images）；
//   - PostRenderer 给每个顶层对象加 extension.matrspace.com/name=<Bundle 名> 与
//     delivery.matrspace.com/owner=<BD 名>：组件类的应用总由 BundleDeployment 驱动，归属标签一定要加（决定
//     XK11 只对 bootstrap 免加）；
//   - 健康检查为 Default 时用 kstatus 等就绪（watcher），为 None 时只等钩子；RollbackOnFailure 为真时 Helm
//     仍会改用 watcher，因为回滚要以就绪判定成败；
//   - release 的记录按 trusted（Record.ReleaseRecords）与本 BundleDeployment 的标签核对之后才动手（见
//     helmx.Options 的 OwnerBD 与 TrustedRecords）。
//
// cfg 是这一次 Apply 取到的 matr-installer 配置：整个动作用同一个令牌来源。
func (e *Engine) helmOptions(cfg *rest.Config, owner, imageRegistry string, o ApplyOptions, trusted []string) helmx.Options {
	ws := kube.HookOnlyStrategy
	if o.HealthChecks {
		ws = kube.StatusWatcherStrategy
	}
	return helmx.Options{
		Config:            func(context.Context) (*rest.Config, error) { return cfg, nil },
		OwnerBD:           owner,
		TrustedRecords:    trusted,
		ImageRegistry:     imageRegistry,
		ForceConflicts:    o.ForceConflicts,
		RollbackOnFailure: o.RollbackOnFailure,
		Timeout:           o.Timeout,
		Wait:              ws,
		UserAgent:         e.o.UserAgent,
		Log:               e.o.Log,
	}
}
