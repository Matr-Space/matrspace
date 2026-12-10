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

import type { I18n, KubeObject } from '@matrspace/sdk';
import type { SelectOption } from '@matrspace/ui';

import { useResourceList } from '../../api/queries';
import { isEnvironmentNamespace } from '../../api/tenant';

/** 某个集群里的命名空间列表（命名空间筛选、创建对话框用）。 */
export function useNamespaces(cluster: string, enabled = true) {
  return useResourceList<KubeObject>({ cluster, group: '', version: 'v1', resource: 'namespaces' }, { enabled });
}

/** 命名空间排序：项目环境命名空间在前（可写），其余按名字。 */
export function sortNamespaces(items: readonly KubeObject[]): KubeObject[] {
  return [...items].sort((a, b) => {
    const ea = isEnvironmentNamespace(a.metadata.labels) ? 0 : 1;
    const eb = isEnvironmentNamespace(b.metadata.labels) ? 0 : 1;
    return ea - eb || a.metadata.name.localeCompare(b.metadata.name);
  });
}

/**
 * 命名空间下拉的选项；环境命名空间带“项目环境”的标注。当前值不在列表里（例如列表读取失败）时也列出它。
 * allLabel 给出时第一项是“全部”（值为空串）。
 */
export function namespaceOptions(
  t: I18n['t'],
  items: readonly KubeObject[] | undefined,
  current: string | undefined,
  allLabel?: string,
): SelectOption[] {
  const sorted = sortNamespaces(items ?? []);
  const options: SelectOption[] = sorted.map((ns) => ({
    value: ns.metadata.name,
    label: isEnvironmentNamespace(ns.metadata.labels)
      ? t('shell.namespace.envOption', { name: ns.metadata.name })
      : ns.metadata.name,
  }));
  if (current !== undefined && current !== '' && !options.some((o) => o.value === current)) {
    options.unshift({ value: current, label: current });
  }
  return allLabel === undefined ? options : [{ value: '', label: allLabel }, ...options];
}
