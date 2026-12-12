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

import { useI18n, type ApiResource, type ResourceTableColumn, type ResourceTableRow } from '@matrspace/sdk';
import { Button, Callout, Page, Select, Stack, Table, type TableColumn } from '@matrspace/ui';
import { getRouteApi, Link } from '@tanstack/react-router';
import { useState } from 'react';

import { useCan } from '../../api/access';
import { useDiscovery, useResourceTable } from '../../api/queries';
import { ErrorView } from '../../components/error-view';
import { Empty, Loading } from '../../components/states';
import { RelativeTime } from '../../components/time';
import { createAttributes } from '../../resources/actions';
import { skeletonManifest } from '../../resources/manifest';
import { CreateFromYamlDialog } from '../resource/create-dialog';
import { NamespaceLink } from '../resource/links';
import { namespaceOptions, useNamespaces } from '../resource/namespaces';
import { cellText, findApiResource, groupFromParam, groupParam, nameColumnIndex, visibleColumns } from './model';

const route = getRouteApi('/clusters/$cluster/api-resources/$group/$version/$resource');

/** “全部资源”的列表页：按发现结果确认这类资源存在、作用范围与动词，再以 Table 列出（长连接规格 W13）。 */
export function ApiResourceListPage() {
  const { t } = useI18n();
  const params = route.useParams();
  const group = groupFromParam(params.group);
  const discovery = useDiscovery(params.cluster);
  const resource = findApiResource(discovery.data, group, params.version, params.resource);
  return (
    <Page
      title={resource?.kind ?? params.resource}
      breadcrumb={
        <span className="flex flex-wrap gap-1">
          <Link to="/clusters/$cluster" params={{ cluster: params.cluster }} className="hover:underline">
            {t('shell.nav.cluster', { name: params.cluster })}
          </Link>
          <span aria-hidden="true">/</span>
          <Link to="/clusters/$cluster/api-resources" params={{ cluster: params.cluster }} className="hover:underline">
            {t('shell.apiResources.title')}
          </Link>
        </span>
      }
      description={`${params.resource}${group === '' ? '' : `.${group}`} · ${resource?.version ?? params.version}`}
    >
      {discovery.isPending ? (
        <Loading />
      ) : discovery.error !== null ? (
        <ErrorView
          error={discovery.error}
          title={t('shell.apiResources.discoveryFailed')}
          cluster
          onRetry={() => {
            void discovery.refetch();
          }}
        />
      ) : resource === undefined ? (
        <Empty>{t('shell.apiResources.notFound', { resource: params.resource, group: group === '' ? 'core' : group, version: params.version })}</Empty>
      ) : (
        <ApiResourceTable key={`${params.cluster}/${group}/${resource.version}/${resource.resource}`} cluster={params.cluster} resource={resource} />
      )}
    </Page>
  );
}

function Cell({ value, column }: { value: unknown; column: ResourceTableColumn }) {
  return column.type === 'date' && typeof value === 'string' && value !== '' ? <RelativeTime iso={value} /> : <>{cellText(value)}</>;
}

function ApiResourceTable({ cluster, resource }: { cluster: string; resource: ApiResource }) {
  const { t } = useI18n();
  const search = route.useSearch();
  const navigate = route.useNavigate();
  const namespace = resource.namespaced ? search.namespace : undefined;
  const ref = { cluster, group: resource.group, version: resource.version, resource: resource.resource, namespace };
  const query = useResourceTable(ref, { refresh: true });
  const namespaces = useNamespaces(cluster, resource.namespaced);
  const [creating, setCreating] = useState(false);
  const createCheck =
    !resource.verbs.includes('create') || (resource.namespaced && namespace === undefined)
      ? undefined
      : createAttributes({ cluster, group: resource.group, resource: resource.resource, namespace });
  const canCreate = useCan(createCheck);
  const showCreate = resource.verbs.includes('create') && (createCheck === undefined || canCreate === true);

  const pages = query.data?.pages ?? [];
  const definitions = pages[0]?.columnDefinitions ?? [];
  const rows = pages.flatMap((page) => page.rows);
  const nameIndex = nameColumnIndex(definitions);

  const columns: TableColumn<ResourceTableRow>[] = [
    ...visibleColumns(definitions).map(
      ({ column, index }): TableColumn<ResourceTableRow> => ({
        id: `c${index}`,
        header: column.name,
        align: column.type === 'integer' || column.type === 'number' ? 'end' : undefined,
        cell: (row) => {
          const metadata = row.object?.metadata;
          if (index === nameIndex && metadata !== undefined) {
            return (
              <Link
                to="/clusters/$cluster/api-resources/$group/$version/$resource/$name"
                params={{ cluster, group: groupParam(resource.group), version: resource.version, resource: resource.resource, name: metadata.name }}
                search={{ namespace: metadata.namespace }}
                className="font-medium text-primary hover:underline"
              >
                {metadata.name}
              </Link>
            );
          }
          return <Cell value={row.cells[index]} column={column} />;
        },
      }),
    ),
  ];
  if (resource.namespaced && namespace === undefined) {
    // Table 本身不带命名空间列（kubectl get -A 也是自己加的）。
    columns.splice(1, 0, {
      id: 'namespace',
      header: t('shell.col.namespace'),
      cell: (row) => {
        const ns = row.object?.metadata.namespace;
        return ns === undefined ? '—' : <NamespaceLink cluster={cluster} namespace={ns} />;
      },
    });
  }

  return (
    <Stack gap={4}>
      <div className="flex flex-wrap items-end gap-3">
        {resource.namespaced && (
          <div className="w-72">
            <Select
              label={t('shell.col.namespace')}
              value={namespace ?? ''}
              options={namespaceOptions(t, namespaces.data?.items, namespace, t('shell.list.allNamespaces'))}
              onChange={(value) => {
                void navigate({ search: { namespace: value === '' ? undefined : value }, replace: true });
              }}
            />
          </div>
        )}
        {query.data !== undefined && (
          <p className="pb-1.5 text-sm text-fg-muted" aria-live="polite">
            {query.hasNextPage ? t('shell.apiResources.loaded', { count: rows.length }) : t('shell.list.count', { count: rows.length })}
          </p>
        )}
        <div className="ml-auto pb-0.5">
          {showCreate && (
            <Button
              variant="primary"
              onClick={() => {
                setCreating(true);
              }}
            >
              {t('shell.create.button')}
            </Button>
          )}
        </div>
      </div>
      {resource.namespaced && namespace !== undefined && canCreate === false && (
        <Callout tone="info">{t('shell.list.readOnlyNamespace', { namespace, resource: resource.kind })}</Callout>
      )}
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
      ) : rows.length === 0 ? (
        <Empty>
          {namespace === undefined
            ? t('shell.list.empty', { resource: resource.kind })
            : t('shell.list.emptyInNamespace', { resource: resource.kind, namespace })}
        </Empty>
      ) : (
        <>
          <Table
            aria-label={resource.kind}
            columns={columns}
            rows={rows}
            rowKey={(row) => `${row.object?.metadata.namespace ?? ''}/${row.object?.metadata.name ?? JSON.stringify(row.cells)}`}
          />
          {query.hasNextPage && (
            <div>
              <Button
                disabled={query.isFetchingNextPage}
                onClick={() => {
                  void query.fetchNextPage();
                }}
              >
                {query.isFetchingNextPage ? t('shell.state.loading') : t('shell.apiResources.loadMore')}
              </Button>
            </div>
          )}
        </>
      )}
      {creating && (
        <CreateFromYamlDialog
          cluster={cluster}
          initialText={skeletonManifest(resource)}
          defaultNamespace={namespace}
          namespaces={resource.namespaced ? namespaces.data?.items : []}
          onClose={() => {
            setCreating(false);
          }}
        />
      )}
    </Stack>
  );
}
