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

import { useI18n, type ApiResource } from '@matrspace/sdk';
import { Badge, Card, Page, Stack, Table, TextField, type TableColumn } from '@matrspace/ui';
import { getRouteApi, Link } from '@tanstack/react-router';

import { useDiscovery } from '../../api/queries';
import { ErrorView } from '../../components/error-view';
import { Empty, Loading } from '../../components/states';
import { curatedKind, groupParam, groupResources } from './model';

const route = getRouteApi('/clusters/$cluster/api-resources');

const linkClass = 'font-medium text-primary hover:underline';

/** 资源名：有精修页的链到精修页，其余链到通用的 Table 列表。 */
function ResourceLink({ cluster, resource }: { cluster: string; resource: ApiResource }) {
  const curated = curatedKind(resource);
  if (curated !== undefined) {
    return (
      <Link to="/clusters/$cluster/$resource" params={{ cluster, resource: curated.resource }} className={linkClass}>
        {resource.resource}
      </Link>
    );
  }
  return (
    <Link
      to="/clusters/$cluster/api-resources/$group/$version/$resource"
      params={{ cluster, group: groupParam(resource.group), version: resource.version, resource: resource.resource }}
      className={linkClass}
    >
      {resource.resource}
    </Link>
  );
}

/**
 * “全部资源”（长连接规格 W13）：这个集群的 API 发现里全部可以列出的资源（含 CRD 与聚合 API），按 API 组分组、
 * 可搜索。平台资源组不列。
 */
export function ApiResourcesPage() {
  const { t } = useI18n();
  const { cluster } = route.useParams();
  const search = route.useSearch();
  const navigate = route.useNavigate();
  const query = useDiscovery(cluster);
  const sections = groupResources(query.data ?? [], search.q ?? '');
  const total = sections.reduce((n, s) => n + s.resources.length, 0);

  const columns: TableColumn<ApiResource>[] = [
    {
      id: 'resource',
      header: t('shell.col.resource'),
      cell: (r) => (
        <span className="flex items-center gap-2">
          <ResourceLink cluster={cluster} resource={r} />
          {curatedKind(r) !== undefined && <Badge tone="info">{t('shell.apiResources.curated')}</Badge>}
        </span>
      ),
    },
    { id: 'kind', header: t('shell.col.apiKind'), cell: (r) => r.kind },
    { id: 'scope', header: t('shell.col.scope'), cell: (r) => (r.namespaced ? t('shell.apiResources.namespaced') : t('shell.apiResources.clusterScoped')) },
    { id: 'shortNames', header: t('shell.col.shortNames'), cell: (r) => (r.shortNames.length === 0 ? '—' : r.shortNames.join(', ')), mono: true },
  ];

  return (
    <Page
      title={t('shell.apiResources.title')}
      breadcrumb={
        <Link to="/clusters/$cluster" params={{ cluster }} className="hover:underline">
          {t('shell.nav.cluster', { name: cluster })}
        </Link>
      }
      description={t('shell.apiResources.description')}
    >
      <Stack gap={4}>
        <div className="flex flex-wrap items-end gap-3">
          <div className="w-72">
            <TextField
              label={t('shell.apiResources.search')}
              type="search"
              value={search.q ?? ''}
              placeholder={t('shell.apiResources.searchPlaceholder')}
              onChange={(value) => {
                void navigate({ search: { q: value === '' ? undefined : value }, replace: true });
              }}
            />
          </div>
          {query.data !== undefined && (
            <p className="pb-1.5 text-sm text-fg-muted" aria-live="polite">
              {t('shell.apiResources.count', { count: total })}
            </p>
          )}
        </div>
        {query.isPending ? (
          <Loading />
        ) : query.error !== null ? (
          <ErrorView
            error={query.error}
            title={t('shell.apiResources.discoveryFailed')}
            cluster
            onRetry={() => {
              void query.refetch();
            }}
          />
        ) : sections.length === 0 ? (
          <Empty>{t('shell.apiResources.noMatch', { q: search.q ?? '' })}</Empty>
        ) : (
          sections.map((section) => {
            const title = section.group === '' ? t('shell.apiResources.coreGroup', { version: section.version }) : `${section.group}/${section.version}`;
            return (
              <Card key={section.group} title={title}>
                <Table aria-label={title} columns={columns} rows={section.resources} rowKey={(r) => r.resource} />
              </Card>
            );
          })
        )}
        <p className="text-sm text-fg-muted">{t('shell.apiResources.platformHidden')}</p>
      </Stack>
    </Page>
  );
}
