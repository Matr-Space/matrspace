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

import { useApiClient, useI18n, type ResourceRef } from '@matrspace/sdk';
import { Button, Card, Page, Stack } from '@matrspace/ui';
import { useQuery } from '@tanstack/react-query';
import { Link, type LinkProps } from '@tanstack/react-router';

import { clusterResource, clusterTypeKey, hubClusterName, type Cluster } from '../api/cluster';
import { countResources } from '../api/count';
import { listKey, useResource } from '../api/queries';
import { workspaceResource } from '../api/tenant';
import { CellView } from '../components/cell';
import { DetailList } from '../components/detail-list';
import { ErrorView } from '../components/error-view';
import { isForbidden } from '../components/errors';
import { Loading } from '../components/states';
import { RelativeTime } from '../components/time';
import { readyConditionCell } from '../resources/columns';

interface CountCardProps {
  title: string;
  target: ResourceRef;
  /** 卡片底部“查看”的链接。 */
  to: string;
}

/** 一类资源的数量。403 显示“无权限”而不是报错（成员路径上的读权限由集群的 RBAC 决定）。 */
function CountCard({ title, target, to }: CountCardProps) {
  const { t } = useI18n();
  const client = useApiClient();
  const query = useQuery({
    queryKey: ['count', ...listKey(target)],
    queryFn: () => countResources(client, target),
    refetchInterval: 30_000,
  });
  let body;
  if (query.isPending) {
    body = <span className="text-fg-muted">…</span>;
  } else if (query.error !== null) {
    body = isForbidden(query.error) ? (
      <span className="text-lg text-fg-muted" title={query.error.message}>
        {t('shell.overview.noPermission')}
      </span>
    ) : (
      <span className="text-lg text-danger" title={query.error.message}>
        {t('shell.overview.countFailed')}
      </span>
    );
  } else {
    body = <span className="text-3xl font-semibold tabular-nums">{query.data}</span>;
  }
  return (
    <Card title={title}>
      <div className="flex items-end justify-between gap-2">
        <div aria-live="polite">{body}</div>
        <Link to={to as LinkProps['to']} className="text-sm text-primary hover:underline">
          {t('shell.action.view')}
        </Link>
      </div>
    </Card>
  );
}

function HubCard() {
  const { t } = useI18n();
  const query = useResource<Cluster>({ ...clusterResource, name: hubClusterName }, { refresh: true });
  const cluster = query.data;
  const typeKey = clusterTypeKey(cluster?.spec?.type);
  return (
    <Card
      title={t('shell.overview.hub')}
      actions={
        <Button asChild size="sm">
          <Link to="/clusters/$cluster" params={{ cluster: hubClusterName }}>
            {t('shell.action.details')}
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
        <DetailList
          items={[
            { label: t('shell.col.name'), value: cluster?.spec?.displayName ?? cluster?.metadata.name },
            { label: t('shell.col.clusterType'), value: typeKey === undefined ? cluster?.spec?.type : t(typeKey) },
            { label: t('shell.col.kubernetesVersion'), value: cluster?.status?.kubernetesVersion },
            {
              label: t('shell.col.nodes'),
              value:
                cluster?.status?.nodeCount === undefined
                  ? undefined
                  : t('shell.overview.nodes', {
                      ready: cluster.status.readyNodeCount ?? 0,
                      total: cluster.status.nodeCount,
                    }),
            },
            { label: t('shell.col.ready'), value: <CellView cell={readyConditionCell(cluster?.status?.conditions)} /> },
            { label: t('shell.col.lastProbe'), value: <RelativeTime iso={cluster?.status?.lastProbeTime} /> },
          ]}
        />
      )}
    </Card>
  );
}

/** 平台概览：hub 集群的状态与几类资源的数量。 */
export function OverviewPage() {
  const { t } = useI18n();
  const host = (resource: string, group = '', version = 'v1'): ResourceRef => ({
    cluster: hubClusterName,
    group,
    version,
    resource,
  });
  return (
    <Page title={t('shell.overview.title')} description={t('shell.overview.description')}>
      <Stack gap={6}>
        <HubCard />
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
          <CountCard
            title={t('shell.resource.namespaces')}
            target={host('namespaces')}
            to={`/clusters/${hubClusterName}/namespaces`}
          />
          <CountCard title={t('shell.resource.pods')} target={host('pods')} to={`/clusters/${hubClusterName}/pods`} />
          <CountCard
            title={t('shell.resource.deployments')}
            target={host('deployments', 'apps')}
            to={`/clusters/${hubClusterName}/deployments`}
          />
          <CountCard title={t('shell.nav.workspaces')} target={workspaceResource} to="/workspaces" />
        </div>
      </Stack>
    </Page>
  );
}
