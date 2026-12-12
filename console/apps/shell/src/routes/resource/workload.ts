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

import type { KubeObject, Pod, ResourceRef } from '@matrspace/sdk';

import { useResourceList } from '../../api/queries';
import type { ResourceKind } from '../../resources/kinds';
import { labelSelectorString, type LabelSelector } from '../../resources/selector';

/*
 * 工作负载的容器组与版本记录共用的查询（长连接规格 W11）：都按工作负载的 spec.selector 列，与 kubectl 一致。
 */

/**
 * 工作负载的标签选择器写成查询串。没有选择器、选择器不合法或为空时返回 undefined：空选择器匹配命名空间里的
 * 一切对象，拿它去列 Pod 会把别的工作负载的 Pod 也算进来（apps/v1 本来也不允许空选择器）。
 */
export function workloadSelector(owner: KubeObject): string | undefined {
  const selector = (owner as KubeObject & { spec?: { selector?: LabelSelector } }).spec?.selector;
  const text = labelSelectorString(selector);
  return text === undefined || text === '' ? undefined : text;
}

/** 工作负载的 Pod。 */
export function useWorkloadPods(cluster: string, owner: KubeObject) {
  const labelSelector = workloadSelector(owner);
  const ref: ResourceRef = { cluster, group: '', version: 'v1', resource: 'pods', namespace: owner.metadata.namespace };
  return {
    labelSelector,
    query: useResourceList<Pod>(ref, { labelSelector, refresh: true, enabled: labelSelector !== undefined }),
  };
}

/** 版本记录所在的资源：Deployment 的 ReplicaSet，StatefulSet 与 DaemonSet 的 ControllerRevision。 */
export function historyRef(cluster: string, kind: ResourceKind, namespace: string | undefined): ResourceRef {
  return {
    cluster,
    group: 'apps',
    version: 'v1',
    resource: kind.rollout === 'replicaSet' ? 'replicasets' : 'controllerrevisions',
    namespace,
  };
}

export interface WorkloadHistoryOptions {
  /** 自动刷新；默认刷新（版本记录页签）。 */
  refresh?: boolean;
  /** 挂载时总是重读（回滚对话框要的是打开之后读到的历史）。 */
  refetchOnMount?: boolean;
}

/** 工作负载的历史（ReplicaSet 或 ControllerRevision，未按属主过滤；rollout.ts 按属主与版本号整理）。 */
export function useWorkloadHistory(cluster: string, kind: ResourceKind, owner: KubeObject, options: WorkloadHistoryOptions = {}) {
  const labelSelector = workloadSelector(owner);
  return {
    labelSelector,
    query: useResourceList<KubeObject>(historyRef(cluster, kind, owner.metadata.namespace), {
      labelSelector,
      refresh: options.refresh ?? true,
      refetchOnMount: options.refetchOnMount,
      enabled: kind.rollout !== undefined && labelSelector !== undefined,
    }),
  };
}
