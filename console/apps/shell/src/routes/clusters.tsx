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

import { useI18n } from '@matrspace/sdk';
import { Badge, Page, Table, type TableColumn } from '@matrspace/ui';
import { Link } from '@tanstack/react-router';

import { clusterResource, clusterTypeKey, type Cluster } from '../api/cluster';
import { useResourceList } from '../api/queries';
import { CellView } from '../components/cell';
import { ErrorView } from '../components/error-view';
import { Empty, Loading } from '../components/states';
import { RelativeTime } from '../components/time';
import { readyConditionCell } from '../resources/columns';

/** 集群类型的标签：hub、自建集群、纳管集群。 */
export function ClusterTypeBadge({ type }: { type: string | undefined }) {
  const { t } = useI18n();
  if (type === undefined) {
    return <span className="text-fg-muted">—</span>;
  }
  const key = clusterTypeKey(type);
  return <Badge tone={type === 'Hub' ? 'info' : 'neutral'}>{key === undefined ? type : t(key)}</Badge>;
}

/**
 * 集群列表：经网关的 /apis/cluster.matrspace.com/v1alpha1/clusters 读平台 Cluster。
 * 单集群模式（alpha.1）只有 hub 自己注册成的 host。
 * TODO(总体设计 4.8 通用资源浏览器；RFC 0003 §10.3)：列由 ColumnSet 定义，分页、排序与过滤走 /query。
 */
export function ClustersPage() {
  const { t } = useI18n();
  const query = useResourceList<Cluster>(clusterResource, { refresh: true });

  const columns: TableColumn<Cluster>[] = [
    {
      id: 'name',
      header: t('shell.col.name'),
      cell: (c) => (
        <Link
          to="/clusters/$cluster"
          params={{ cluster: c.metadata.name }}
          className="font-medium text-primary hover:underline"
        >
          {c.metadata.name}
        </Link>
      ),
    },
    { id: 'displayName', header: t('shell.col.displayName'), cell: (c) => c.spec?.displayName ?? '—' },
    { id: 'type', header: t('shell.col.clusterType'), cell: (c) => <ClusterTypeBadge type={c.spec?.type} /> },
    {
      id: 'version',
      header: t('shell.col.kubernetesVersion'),
      cell: (c) => c.status?.kubernetesVersion ?? '—',
      mono: true,
    },
    {
      id: 'nodes',
      header: t('shell.col.nodesReady'),
      cell: (c) =>
        c.status?.nodeCount === undefined ? '—' : `${c.status.readyNodeCount ?? 0}/${c.status.nodeCount}`,
    },
    { id: 'ready', header: t('shell.col.ready'), cell: (c) => <CellView cell={readyConditionCell(c.status?.conditions)} /> },
    { id: 'age', header: t('shell.col.age'), cell: (c) => <RelativeTime iso={c.metadata.creationTimestamp} /> },
  ];

  return (
    <Page title={t('shell.clusters.title')} description={t('shell.clusters.description')}>
      {query.isPending ? (
        <Loading />
      ) : query.error !== null ? (
        <ErrorView
          error={query.error}
          onRetry={() => {
            void query.refetch();
          }}
        />
      ) : query.data.items.length === 0 ? (
        <Empty>{t('shell.clusters.empty')}</Empty>
      ) : (
        <Table
          aria-label={t('shell.clusters.title')}
          columns={columns}
          rows={query.data.items}
          rowKey={(c) => c.metadata.name}
        />
      )}
    </Page>
  );
}
