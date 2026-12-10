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

import { useApiClient, useI18n } from '@matrspace/sdk';
import { Badge, Button, Card, Page, Stack, Table, type TableColumn, type Tone } from '@matrspace/ui';
import { useQueryClient } from '@tanstack/react-query';
import { getRouteApi, Link, useNavigate } from '@tanstack/react-router';
import { useState } from 'react';

import { kindKey, useResource } from '../api/queries';
import { environmentRows, projectResource, workspaceNamespace, type EnvironmentRow, type Project } from '../api/tenant';
import { CellView } from '../components/cell';
import { ConfirmDialog } from '../components/confirm-dialog';
import { DetailList } from '../components/detail-list';
import { ErrorView } from '../components/error-view';
import { Loading } from '../components/states';
import { RelativeTime } from '../components/time';
import { nonEmpty } from '../lib/text';
import { readyConditionCell } from '../resources/columns';
import { ConditionsTable } from './cluster-detail';

const route = getRouteApi('/workspaces/$workspace/projects/$project');

function phaseTone(phase: string | undefined): Tone {
  switch (phase) {
    case 'Ready':
      return 'success';
    case 'Failed':
      return 'danger';
    case undefined:
      return 'neutral';
    default:
      return 'warning';
  }
}

/** 项目详情：各环境的（集群, 命名空间）与状态，一键进入环境命名空间里的工作负载。 */
export function ProjectDetailPage() {
  const { t } = useI18n();
  const client = useApiClient();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const { workspace, project } = route.useParams();
  const namespace = workspaceNamespace(workspace);
  const ref = { ...projectResource(namespace), name: project };
  const query = useResource<Project>(ref, { refresh: true });
  const [deleting, setDeleting] = useState(false);

  const columns: TableColumn<EnvironmentRow>[] = [
    { id: 'name', header: t('shell.projects.envName'), cell: (e) => <span className="font-medium">{e.name}</span> },
    { id: 'cluster', header: t('shell.projects.envCluster'), cell: (e) => e.cluster },
    { id: 'namespace', header: t('shell.projects.envNamespace'), cell: (e) => e.namespace, mono: true },
    {
      id: 'phase',
      header: t('shell.col.phase'),
      cell: (e) => <Badge tone={phaseTone(e.phase)}>{e.phase ?? t('shell.status.pending')}</Badge>,
    },
    { id: 'message', header: t('shell.col.message'), cell: (e) => nonEmpty(e.message) ?? '—', wrap: true },
    {
      id: 'actions',
      header: <span className="sr-only">{t('shell.col.actions')}</span>,
      align: 'end',
      cell: (e) => (
        <span className="flex justify-end gap-1">
          <Button asChild size="sm">
            <Link
              to="/clusters/$cluster/$resource"
              params={{ cluster: e.cluster, resource: 'deployments' }}
              search={{ namespace: e.namespace }}
            >
              {t('shell.projects.viewWorkloads')}
            </Link>
          </Button>
          <Button asChild size="sm" variant="ghost">
            <Link
              to="/clusters/$cluster/$resource"
              params={{ cluster: e.cluster, resource: 'pods' }}
              search={{ namespace: e.namespace }}
            >
              {t('shell.resource.pods')}
            </Link>
          </Button>
        </span>
      ),
    },
  ];

  const p = query.data;
  return (
    <Page
      title={nonEmpty(p?.spec?.displayName) ?? project}
      breadcrumb={
        <span className="flex gap-1">
          <Link to="/workspaces" className="hover:underline">
            {t('shell.workspaces.title')}
          </Link>
          <span aria-hidden="true">/</span>
          <Link to="/workspaces/$workspace" params={{ workspace }} className="hover:underline">
            {workspace}
          </Link>
        </span>
      }
      description={nonEmpty(p?.spec?.description)}
      actions={
        <Button
          variant="danger"
          onClick={() => {
            setDeleting(true);
          }}
        >
          {t('shell.projects.delete')}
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
          <Card title={t('shell.detail.basic')}>
            <DetailList
              items={[
                { label: t('shell.col.name'), value: project },
                { label: t('shell.col.displayName'), value: p?.spec?.displayName },
                { label: t('shell.nav.workspaces'), value: workspace },
                { label: t('shell.col.ready'), value: <CellView cell={readyConditionCell(p?.status?.conditions)} /> },
                { label: t('shell.col.created'), value: <RelativeTime iso={p?.metadata.creationTimestamp} /> },
              ]}
            />
          </Card>
          <Card title={t('shell.projects.environments')}>
            <Table
              aria-label={t('shell.projects.environments')}
              columns={columns}
              rows={environmentRows(workspace, query.data)}
              rowKey={(e) => e.name}
              empty={t('shell.projects.noEnvironments')}
            />
          </Card>
          <Card title={t('shell.detail.conditions')}>
            <ConditionsTable conditions={p?.status?.conditions} />
          </Card>
        </Stack>
      )}
      <ConfirmDialog
        open={deleting}
        onOpenChange={setDeleting}
        title={t('shell.projects.deleteTitle')}
        message={t('shell.projects.deleteMessage', { name: project })}
        onConfirm={() => client.resources.delete(ref)}
        onDone={() => {
          void queryClient.invalidateQueries({ queryKey: kindKey(ref) });
          void navigate({ to: '/workspaces/$workspace', params: { workspace } });
        }}
      />
    </Page>
  );
}
