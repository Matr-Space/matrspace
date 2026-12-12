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

import { useI18n, type KubeObject, type Pod } from '@matrspace/sdk';
import { Stack, Table, type TableColumn } from '@matrspace/ui';
import { Link } from '@tanstack/react-router';

import { CellView } from '../../components/cell';
import { ErrorView } from '../../components/error-view';
import { Empty, Loading } from '../../components/states';
import { RelativeTime } from '../../components/time';
import { podNode, podReady, podRestarts, podStatus } from '../../resources/columns';
import { findResourceKind } from '../../resources/kinds';
import { ObjectLink } from './links';
import { useWorkloadPods } from './workload';

const podsKind = findResourceKind('pods');

/** Pod 的第一个普通容器（看日志时默认选中它）。 */
function firstContainer(pod: Pod): string | undefined {
  return pod.spec?.containers[0]?.name;
}

/**
 * “容器组”页签（长连接规格 W11）：按工作负载的选择器列出 Pod（名字、就绪、状态、重启、节点、创建时间），
 * 每行有“日志”入口，跳到 Pod 详情页的日志页签并选中第一个容器。Deployment、StatefulSet、DaemonSet、Job 共用。
 * TODO(长连接规格 W10，计划 P2.12)：每行加“终端”入口（Pod 详情页的终端页签）。
 */
export function PodsTab({ cluster, owner }: { cluster: string; owner: KubeObject }) {
  const { t } = useI18n();
  const { labelSelector, query } = useWorkloadPods(cluster, owner);
  if (podsKind === undefined) {
    return null;
  }
  if (labelSelector === undefined) {
    return <Empty>{t('shell.pods.noSelector')}</Empty>;
  }
  const columns: TableColumn<Pod>[] = [
    { id: 'name', header: t('shell.col.name'), cell: (p) => <ObjectLink cluster={cluster} kind={podsKind} object={p} /> },
    { id: 'ready', header: t('shell.col.ready'), cell: (p) => <CellView cell={podReady(p)} /> },
    { id: 'status', header: t('shell.col.status'), cell: (p) => <CellView cell={podStatus(p)} /> },
    { id: 'restarts', header: t('shell.col.restarts'), cell: (p) => podRestarts(p), align: 'end' },
    { id: 'node', header: t('shell.col.node'), cell: (p) => <CellView cell={podNode(p)} /> },
    { id: 'age', header: t('shell.col.age'), cell: (p) => <RelativeTime iso={p.metadata.creationTimestamp} /> },
    {
      id: 'actions',
      header: t('shell.col.actions'),
      cell: (p) => {
        const container = firstContainer(p);
        return p.metadata.namespace === undefined || container === undefined ? (
          '—'
        ) : (
          <Link
            to="/clusters/$cluster/namespaces/$namespace/$resource/$name"
            params={{ cluster, namespace: p.metadata.namespace, resource: 'pods', name: p.metadata.name }}
            search={{ tab: 'logs', container }}
            aria-label={t('shell.pods.logsFor', { name: p.metadata.name })}
            className="font-medium text-primary hover:underline"
          >
            {t('shell.pods.logs')}
          </Link>
        );
      },
    },
  ];
  return (
    <Stack gap={3}>
      <p className="text-sm text-fg-muted">
        {t('shell.pods.selector')} <code className="font-mono">{labelSelector}</code>
      </p>
      {query.isPending ? (
        <Loading />
      ) : query.error !== null ? (
        <ErrorView
          error={query.error}
          cluster
          onRetry={() => {
            void query.refetch();
          }}
        />
      ) : (
        <Table
          aria-label={t('shell.detail.pods')}
          columns={columns}
          rows={query.data.items}
          rowKey={(p) => p.metadata.name}
          empty={t('shell.pods.empty')}
        />
      )}
    </Stack>
  );
}
