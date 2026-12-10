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

import { useI18n, type Condition } from '@matrspace/sdk';
import { Button, Card, Page, Stack, Table, type TableColumn } from '@matrspace/ui';
import { getRouteApi, Link } from '@tanstack/react-router';

import { clusterResource, type Cluster } from '../api/cluster';
import { useResource } from '../api/queries';
import { CellView } from '../components/cell';
import { DetailList, KeyValueChips } from '../components/detail-list';
import { ErrorView } from '../components/error-view';
import { Loading } from '../components/states';
import { RelativeTime } from '../components/time';
import { nonEmpty } from '../lib/text';
import { conditionTone, readyConditionCell } from '../resources/columns';
import { ClusterTypeBadge } from './clusters';

const route = getRouteApi('/clusters/$cluster');

/** 条件表：类型、状态、原因、说明、最近变化。 */
export function ConditionsTable({ conditions }: { conditions: readonly Condition[] | undefined }) {
  const { t } = useI18n();
  const columns: TableColumn<Condition>[] = [
    { id: 'type', header: t('shell.col.conditionType'), cell: (c) => c.type },
    { id: 'status', header: t('shell.col.status'), cell: (c) => <CellView cell={{ text: c.status, tone: conditionTone(c.status) }} /> },
    { id: 'reason', header: t('shell.col.reason'), cell: (c) => c.reason || '—' },
    { id: 'message', header: t('shell.col.message'), cell: (c) => c.message || '—', wrap: true },
    { id: 'time', header: t('shell.col.lastTransition'), cell: (c) => <RelativeTime iso={c.lastTransitionTime} /> },
  ];
  return (
    <Table
      columns={columns}
      rows={conditions ?? []}
      rowKey={(c) => c.type}
      empty={t('shell.conditions.empty')}
    />
  );
}

/** 平台 Cluster 的详情：规格、探测到的状态与条件，以及进入该集群资源浏览的入口。 */
export function ClusterDetailPage() {
  const { t } = useI18n();
  const { cluster: name } = route.useParams();
  const query = useResource<Cluster>({ ...clusterResource, name }, { refresh: true });
  const cluster = query.data;

  return (
    <Page
      title={name}
      breadcrumb={
        <Link to="/clusters" className="hover:underline">
          {t('shell.clusters.title')}
        </Link>
      }
      description={nonEmpty(cluster?.spec?.description)}
      actions={
        <Button asChild variant="primary" size="sm">
          <Link to="/clusters/$cluster/$resource" params={{ cluster: name, resource: 'nodes' }}>
            {t('shell.cluster.browse')}
          </Link>
        </Button>
      }
    >
      {query.isPending ? (
        <Loading />
      ) : query.error !== null ? (
        <ErrorView
          error={query.error}
          onRetry={() => {
            void query.refetch();
          }}
        />
      ) : (
        <Stack gap={4}>
          <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
            <Card title={t('shell.detail.basic')}>
              <DetailList
                items={[
                  { label: t('shell.col.name'), value: query.data.metadata.name },
                  { label: t('shell.col.displayName'), value: cluster?.spec?.displayName },
                  { label: t('shell.col.clusterType'), value: <ClusterTypeBadge type={cluster?.spec?.type} /> },
                  { label: t('shell.col.clusterID'), value: cluster?.spec?.clusterID },
                  { label: t('shell.col.impersonation'), value: cluster?.spec?.impersonation?.mode },
                  { label: t('shell.col.labels'), value: <KeyValueChips values={cluster?.metadata.labels} /> },
                  { label: t('shell.col.created'), value: <RelativeTime iso={cluster?.metadata.creationTimestamp} /> },
                ]}
              />
            </Card>
            <Card title={t('shell.detail.status')}>
              <DetailList
                items={[
                  { label: t('shell.col.ready'), value: <CellView cell={readyConditionCell(cluster?.status?.conditions)} /> },
                  { label: t('shell.col.kubernetesVersion'), value: cluster?.status?.kubernetesVersion },
                  { label: t('shell.col.nodes'), value: cluster?.status?.nodeCount },
                  { label: t('shell.col.readyNodes'), value: cluster?.status?.readyNodeCount },
                  { label: t('shell.col.lastProbe'), value: <RelativeTime iso={cluster?.status?.lastProbeTime} /> },
                ]}
              />
            </Card>
          </div>
          <Card title={t('shell.detail.conditions')}>
            <ConditionsTable conditions={cluster?.status?.conditions} />
          </Card>
        </Stack>
      )}
    </Page>
  );
}
