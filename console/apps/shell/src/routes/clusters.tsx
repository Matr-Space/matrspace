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

import { useApiClient, useI18n, type Condition } from '@matrspace/sdk';
import { Page, Stack } from '@matrspace/ui';
import { useQuery } from '@tanstack/react-query';

import { clusterResource, type Cluster } from '../api/cluster';

/** 取 AgentConnected 条件的状态；控制台只读条件，不读 phase（RFC 0002 §8.2）。 */
function agentStatus(cluster: Cluster): Condition['status'] {
  return cluster.status?.conditions?.find((c) => c.type === 'AgentConnected')?.status ?? 'Unknown';
}

/**
 * 集群列表占位页：经网关的 /apis/cluster.matrspace.com/v1alpha1/clusters 读平台 Cluster。
 * 平台 Cluster 的字段（RFC 0002 §8.1、§8.2）还没有实现，所以只显示名字与 AgentConnected 条件。
 * TODO(总体设计 4.8 通用资源浏览器；RFC 0003 §10.3)：列表改用设计系统的表格组件，
 * 列由 ColumnSet 定义，分页、排序与过滤走 /query；接入 OpenAPI 生成的客户端后去掉占位提示。
 */
export function ClustersPage() {
  const { t } = useI18n();
  const client = useApiClient();
  const { data, error, isPending } = useQuery({
    queryKey: ['clusters'],
    queryFn: () => client.apis.list<Cluster>(clusterResource),
  });

  return (
    <Page title={t('shell.clusters.title')} description={t('shell.clusters.description')}>
      <Stack gap={4}>
        <p role="note" className="rounded-md border border-border bg-surface px-3 py-2 text-sm text-fg-muted">
          {t('shell.clusters.placeholderNotice')}
        </p>
        {isPending ? (
          <p className="text-md text-fg-muted">{t('shell.clusters.loading')}</p>
        ) : error !== null ? (
          <p role="alert" className="text-md text-danger">
            {t('shell.clusters.error', { message: error.message })}
          </p>
        ) : data.items.length === 0 ? (
          <p className="text-md text-fg-muted">{t('shell.clusters.empty')}</p>
        ) : (
          <div className="overflow-x-auto rounded-lg border border-border bg-surface shadow-sm">
            <table className="w-full border-collapse text-left text-md">
              <thead className="border-b border-border text-sm text-fg-muted">
                <tr>
                  <th scope="col" className="px-4 py-2 font-medium">
                    {t('shell.clusters.col.name')}
                  </th>
                  <th scope="col" className="px-4 py-2 font-medium">
                    {t('shell.clusters.col.agent')}
                  </th>
                </tr>
              </thead>
              <tbody>
                {data.items.map((cluster) => (
                  <tr key={cluster.metadata.name} className="border-b border-border last:border-b-0">
                    <td className="px-4 py-2 font-medium">{cluster.metadata.name}</td>
                    <td className="px-4 py-2">{t(`shell.clusters.agent.${agentStatus(cluster)}`)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Stack>
    </Page>
  );
}
