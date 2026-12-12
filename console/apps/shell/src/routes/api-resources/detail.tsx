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

import { useApiClient, useI18n, type ApiResource, type KubeObject, type ObjectRef } from '@matrspace/sdk';
import { Button, Page } from '@matrspace/ui';
import { useQueryClient } from '@tanstack/react-query';
import { getRouteApi, Link } from '@tanstack/react-router';
import { useState, type ReactNode } from 'react';

import { useCan } from '../../api/access';
import { kindKey, objectKey, useDiscovery, useResource } from '../../api/queries';
import { ConfirmDialog } from '../../components/confirm-dialog';
import { ErrorView } from '../../components/error-view';
import { Empty, Loading } from '../../components/states';
import { objectActionAttributes } from '../../resources/actions';
import { YamlTab } from '../resource/yaml-tab';
import { findApiResource, groupFromParam, groupParam } from './model';

const route = getRouteApi('/clusters/$cluster/api-resources/$group/$version/$resource/$name');

function Breadcrumb({ kind }: { kind: string | undefined }) {
  const { t } = useI18n();
  const params = route.useParams();
  const search = route.useSearch();
  return (
    <span className="flex flex-wrap gap-1">
      <Link to="/clusters/$cluster" params={{ cluster: params.cluster }} className="hover:underline">
        {t('shell.nav.cluster', { name: params.cluster })}
      </Link>
      <span aria-hidden="true">/</span>
      <Link to="/clusters/$cluster/api-resources" params={{ cluster: params.cluster }} className="hover:underline">
        {t('shell.apiResources.title')}
      </Link>
      <span aria-hidden="true">/</span>
      <Link
        to="/clusters/$cluster/api-resources/$group/$version/$resource"
        params={{ cluster: params.cluster, group: params.group, version: params.version, resource: params.resource }}
        search={{ namespace: search.namespace }}
        className="hover:underline"
      >
        {kind ?? params.resource}
      </Link>
      {search.namespace !== undefined && (
        <>
          <span aria-hidden="true">/</span>
          <span>{search.namespace}</span>
        </>
      )}
    </span>
  );
}

/** “全部资源”的详情页：YAML 查看与编辑（PUT）、删除（长连接规格 W13）。 */
export function ApiResourceDetailPage() {
  const { t } = useI18n();
  const params = route.useParams();
  const search = route.useSearch();
  const group = groupFromParam(params.group);
  const discovery = useDiscovery(params.cluster);
  const resource = findApiResource(discovery.data, group, params.version, params.resource);
  const shell = (body: ReactNode) => (
    <Page title={params.name} breadcrumb={<Breadcrumb kind={resource?.kind} />}>
      {body}
    </Page>
  );
  if (discovery.isPending) {
    return shell(<Loading />);
  }
  if (discovery.error !== null) {
    return shell(<ErrorView error={discovery.error} title={t('shell.apiResources.discoveryFailed')} cluster />);
  }
  if (resource === undefined) {
    return shell(
      <Empty>{t('shell.apiResources.notFound', { resource: params.resource, group: group === '' ? 'core' : group, version: params.version })}</Empty>,
    );
  }
  if (resource.namespaced && search.namespace === undefined) {
    return shell(<Empty>{t('shell.apiResources.needNamespace')}</Empty>);
  }
  return (
    <ApiObjectPage
      key={`${params.cluster}/${group}/${resource.resource}/${search.namespace ?? ''}/${params.name}`}
      cluster={params.cluster}
      resource={resource}
      namespace={resource.namespaced ? search.namespace : undefined}
      name={params.name}
    />
  );
}

interface ApiObjectPageProps {
  cluster: string;
  resource: ApiResource;
  namespace?: string;
  name: string;
}

function ApiObjectPage({ cluster, resource, namespace, name }: ApiObjectPageProps) {
  const { t } = useI18n();
  const client = useApiClient();
  const queryClient = useQueryClient();
  const navigate = route.useNavigate();
  const objectRef: ObjectRef = { cluster, group: resource.group, version: resource.version, resource: resource.resource, namespace, name };
  const query = useResource<KubeObject>(objectRef, { refresh: true });
  // 操作 = 发现里有这个动词 ∩ 访问检查允许（W12）。
  const target = { cluster, group: resource.group, resource: resource.resource, namespace };
  const canUpdate = useCan(resource.verbs.includes('update') ? objectActionAttributes(target, name, 'update') : undefined) === true;
  const canDelete = useCan(resource.verbs.includes('delete') ? objectActionAttributes(target, name, 'delete') : undefined) === true;
  const [deleting, setDeleting] = useState(false);

  return (
    <Page
      title={name}
      breadcrumb={<Breadcrumb kind={resource.kind} />}
      description={`${resource.kind} · ${resource.group === '' ? resource.version : `${resource.group}/${resource.version}`}`}
      actions={
        query.data !== undefined && canDelete ? (
          <Button
            variant="danger"
            onClick={() => {
              setDeleting(true);
            }}
          >
            {t('shell.action.delete')}
          </Button>
        ) : undefined
      }
    >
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
        <YamlTab
          objectRef={objectRef}
          object={query.data}
          reload={async () => (await query.refetch()).data}
          canEdit={canUpdate}
          // Secret 在“全部资源”里同样默认遮住值。
          sensitive={resource.group === '' && resource.resource === 'secrets'}
        />
      )}
      <ConfirmDialog
        open={deleting}
        onOpenChange={setDeleting}
        cluster
        title={t('shell.delete.title', { kind: resource.kind })}
        message={
          namespace === undefined
            ? t('shell.delete.message', { kind: resource.kind, name })
            : t('shell.delete.messageNamespaced', { kind: resource.kind, name, namespace })
        }
        onConfirm={() => client.resources.delete(objectRef)}
        onDone={() => {
          queryClient.removeQueries({ queryKey: objectKey(objectRef) });
          void queryClient.invalidateQueries({ queryKey: kindKey(objectRef) });
          void navigate({
            to: '/clusters/$cluster/api-resources/$group/$version/$resource',
            params: { cluster, group: groupParam(resource.group), version: resource.version, resource: resource.resource },
            search: { namespace },
          });
        }}
      />
    </Page>
  );
}
