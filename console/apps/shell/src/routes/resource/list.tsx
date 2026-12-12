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

import { useI18n, type KubeObject } from '@matrspace/sdk';
import { Button, Callout, Page, Select, Stack, Table, TextField, type TableColumn } from '@matrspace/ui';
import { getRouteApi, Link } from '@tanstack/react-router';
import { useState } from 'react';

import { useCan } from '../../api/access';
import { hubClusterName } from '../../api/cluster';
import { useResourceList } from '../../api/queries';
import { CellView } from '../../components/cell';
import { ErrorView } from '../../components/error-view';
import { useNow } from '../../components/now';
import { Empty, Loading } from '../../components/states';
import { RelativeTime } from '../../components/time';
import { createAttributes } from '../../resources/actions';
import { filterAndSort, findResourceKind, kindRef, resourceTitleKey, type ResourceKind } from '../../resources/kinds';
import { NotFoundPage } from '../not-found';
import { CreateFromYamlDialog } from './create-dialog';
import { NamespaceLink, ObjectLink } from './links';
import { namespaceOptions, useNamespaces } from './namespaces';

const route = getRouteApi('/clusters/$cluster/$resource');

/** 资源列表页：按 resources/kinds.ts 的配置渲染，未知的资源显示“页面不存在”。 */
export function ResourceListPage() {
  const { cluster, resource } = route.useParams();
  const kind = findResourceKind(resource);
  if (kind === undefined) {
    return <NotFoundPage />;
  }
  return <ResourceList key={`${cluster}/${resource}`} cluster={cluster} kind={kind} />;
}

function ResourceList({ cluster, kind }: { cluster: string; kind: ResourceKind }) {
  const { t } = useI18n();
  const now = useNow();
  const search = route.useSearch();
  const navigate = route.useNavigate();
  const namespace = kind.namespaced ? search.namespace : undefined;
  const query = useResourceList(kindRef(kind, cluster, namespace), { refresh: true });
  const namespaces = useNamespaces(cluster, kind.namespaced);
  const [creating, setCreating] = useState(false);

  // 按权限显示“从 YAML 创建”（W12）。带命名空间的资源没选命名空间时不检查：创建到哪里由对话框里选，
  // 无从预检，按钮照常显示，由服务端裁决。
  const createCheck =
    kind.readOnly === true || (kind.namespaced && namespace === undefined)
      ? undefined
      : createAttributes({ cluster, group: kind.group, resource: kind.resource, namespace });
  const canCreate = useCan(createCheck);
  const showCreate = kind.readOnly !== true && (createCheck === undefined || canCreate === true);
  const readOnlyNamespace = kind.namespaced && namespace !== undefined && canCreate === false;
  const readOnlyKind = !kind.namespaced && canCreate === false;
  const rows = filterAndSort(kind, query.data?.items ?? [], search.q ?? '');
  const title = t(resourceTitleKey(kind.resource));

  const columns: TableColumn<KubeObject>[] = [
    {
      id: 'name',
      header: t('shell.col.name'),
      cell: (o) => <ObjectLink cluster={cluster} kind={kind} object={o} />,
    },
    ...(kind.namespaced && namespace === undefined
      ? [
          {
            id: 'namespace',
            header: t('shell.col.namespace'),
            cell: (o: KubeObject) =>
              o.metadata.namespace === undefined ? '—' : <NamespaceLink cluster={cluster} namespace={o.metadata.namespace} />,
          },
        ]
      : []),
    ...kind.columns.map(
      (column): TableColumn<KubeObject> => ({
        id: column.id,
        header: t(column.title),
        align: column.align,
        mono: column.mono,
        wrap: column.wrap,
        cell: (o) => <CellView cell={column.value(o, now)} />,
      }),
    ),
    { id: 'age', header: t('shell.col.age'), cell: (o) => <RelativeTime iso={o.metadata.creationTimestamp} /> },
  ];

  const createButton = !showCreate ? undefined : (
    <Button
      variant="primary"
      onClick={() => {
        setCreating(true);
      }}
    >
      {t('shell.create.button')}
    </Button>
  );

  return (
    <Page
      title={title}
      breadcrumb={
        <Link to="/clusters/$cluster" params={{ cluster }} className="hover:underline">
          {t('shell.nav.cluster', { name: cluster })}
        </Link>
      }
      description={
        kind.readOnly === true ? t('shell.list.generatedKind') : readOnlyKind ? t('shell.list.readOnlyKind') : undefined
      }
      actions={createButton}
    >
      <Stack gap={4}>
        <div className="flex flex-wrap items-end gap-3">
          {kind.namespaced && (
            <div className="w-72">
              <Select
                label={t('shell.col.namespace')}
                value={namespace ?? ''}
                options={namespaceOptions(t, namespaces.data?.items, namespace, t('shell.list.allNamespaces'))}
                onChange={(value) => {
                  void navigate({
                    search: (prev) => ({ ...prev, namespace: value === '' ? undefined : value }),
                    replace: true,
                  });
                }}
              />
            </div>
          )}
          <div className="w-64">
            <TextField
              label={t('shell.list.search')}
              type="search"
              value={search.q ?? ''}
              placeholder={t('shell.list.searchPlaceholder')}
              onChange={(value) => {
                void navigate({ search: (prev) => ({ ...prev, q: value === '' ? undefined : value }), replace: true });
              }}
            />
          </div>
          {query.data !== undefined && (
            <p className="pb-1.5 text-sm text-fg-muted" aria-live="polite">
              {t('shell.list.count', { count: rows.length })}
            </p>
          )}
        </div>
        {readOnlyNamespace && (
          <Callout tone="info">
            {t(cluster === hubClusterName ? 'shell.list.readOnlyNamespaceHub' : 'shell.list.readOnlyNamespace', {
              namespace,
              resource: title,
            })}
          </Callout>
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
            {(search.q ?? '') !== ''
              ? t('shell.list.noMatch', { q: search.q ?? '' })
              : namespace === undefined
                ? t('shell.list.empty', { resource: title })
                : t('shell.list.emptyInNamespace', { resource: title, namespace })}
          </Empty>
        ) : (
          <Table aria-label={title} columns={columns} rows={rows} rowKey={(o) => `${o.metadata.namespace ?? ''}/${o.metadata.name}`} />
        )}
      </Stack>
      {creating && (
        <CreateFromYamlDialog
          cluster={cluster}
          template={kind.template}
          defaultNamespace={namespace}
          namespaces={namespaces.data?.items}
          onClose={() => {
            setCreating(false);
          }}
        />
      )}
    </Page>
  );
}
