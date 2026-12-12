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

import { useApiClient, useI18n, type KubeObject, type ObjectRef, type Pod } from '@matrspace/sdk';
import { Button, Dialog, Page, Stack, Tab, TabList, TabPanel, Tabs, TextField } from '@matrspace/ui';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { useState } from 'react';

import { useCan } from '../../api/access';
import { kindKey, objectKey, useResource } from '../../api/queries';
import { ConfirmDialog } from '../../components/confirm-dialog';
import { ErrorView } from '../../components/error-view';
import { Loading } from '../../components/states';
import { objectActionAttributes } from '../../resources/actions';
import { findResourceKind, kindObjectRef, resourceTitleKey, type ResourceKind } from '../../resources/kinds';
import { NotFoundPage } from '../not-found';
import { LogsTab } from './logs-tab';
import type { ObjectSearch, ObjectTab } from './object-search';
import { OverviewTab } from './overview-tab';
import { PodsTab } from './pods-tab';
import { RevisionsTab } from './revisions-tab';
import { RollbackDialog } from './rollback-dialog';
import { YamlTab } from './yaml-tab';

/** 扩缩：对 /scale 子资源做 merge patch {"spec":{"replicas":N}}。只在打开时挂载。 */
function ScaleDialog({ objectRef, current, onClose }: { objectRef: ObjectRef; current: number; onClose: () => void }) {
  const { t } = useI18n();
  const client = useApiClient();
  const queryClient = useQueryClient();
  const [value, setValue] = useState(String(current));
  const replicas = /^\d+$/.test(value.trim()) ? Number(value.trim()) : undefined;
  const mutation = useMutation({
    mutationFn: (n: number) => client.resources.patch(objectRef, { spec: { replicas: n } }, { subresource: 'scale' }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: kindKey(objectRef) });
      onClose();
    },
  });
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) {
          onClose();
        }
      }}
      size="sm"
      title={t('shell.scale.title', { name: objectRef.name })}
      footer={
        <>
          <Button onClick={onClose}>{t('shell.action.cancel')}</Button>
          <Button
            variant="primary"
            disabled={replicas === undefined || mutation.isPending}
            onClick={() => {
              if (replicas !== undefined) {
                mutation.mutate(replicas);
              }
            }}
          >
            {mutation.isPending ? t('shell.action.working') : t('shell.action.confirm')}
          </Button>
        </>
      }
    >
      <Stack gap={3}>
        <TextField
          label={t('shell.scale.replicas')}
          type="number"
          min={0}
          value={value}
          autoFocus
          hint={t('shell.scale.current', { count: current })}
          error={replicas === undefined ? t('shell.validation.nonNegativeInteger') : undefined}
          onChange={setValue}
        />
        {mutation.error !== null && <ErrorView error={mutation.error} cluster />}
      </Stack>
    </Dialog>
  );
}

/** 这类资源有哪些页签。 */
export function availableTabs(kind: ResourceKind): ObjectTab[] {
  return [
    'overview',
    'yaml',
    ...(kind.logs === true ? (['logs'] as const) : []),
    ...(kind.pods === true ? (['pods'] as const) : []),
    ...(kind.rollout !== undefined ? (['revisions'] as const) : []),
  ];
}

/** 资源详情页：两条路由共用（集群级与带命名空间的对象）。 */
export function ResourceDetailPage() {
  const params = useParams({ strict: false });
  const kind = params.resource === undefined ? undefined : findResourceKind(params.resource);
  if (
    kind === undefined ||
    params.cluster === undefined ||
    params.name === undefined ||
    kind.namespaced !== (params.namespace !== undefined)
  ) {
    return <NotFoundPage />;
  }
  return (
    <ResourceDetail
      key={`${params.cluster}/${kind.resource}/${params.namespace ?? ''}/${params.name}`}
      cluster={params.cluster}
      kind={kind}
      namespace={params.namespace}
      name={params.name}
    />
  );
}

interface ResourceDetailProps {
  cluster: string;
  kind: ResourceKind;
  namespace: string | undefined;
  name: string;
}

function ResourceDetail({ cluster, kind, namespace, name }: ResourceDetailProps) {
  const { t } = useI18n();
  const client = useApiClient();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const objectRef = kindObjectRef(kind, cluster, name, namespace);
  const query = useResource<KubeObject>(objectRef, { refresh: true });
  // 页签与日志的容器在查询参数里（router.tsx 的 validateObjectSearch），容器组的“日志”链接直接打开它们。
  const search: ObjectSearch = useSearch({ strict: false });
  const tabs = availableTabs(kind);
  const tab: ObjectTab = search.tab !== undefined && tabs.includes(search.tab) ? search.tab : 'overview';
  const setTab = (next: string) => {
    void navigate({
      to: '.',
      search: (prev: ObjectSearch) => ({ ...prev, tab: next === 'overview' ? undefined : (next as ObjectTab), container: undefined }),
      replace: true,
    });
  };
  const [deleting, setDeleting] = useState(false);
  const [scaling, setScaling] = useState(false);
  /** 回滚的目标版本；0 是上一个版本，undefined 是对话框关着。 */
  const [rollbackTo, setRollbackTo] = useState<number | undefined>(undefined);
  const title = t(resourceTitleKey(kind.resource));
  const replicas = (query.data as { spec?: { replicas?: number } } | undefined)?.spec?.replicas ?? 1;
  // 按权限显示操作（W12）：只读资源不发访问检查；结果为 true 才显示，失败按允许处理（api/access.ts）。
  const target = { cluster, group: kind.group, resource: kind.resource, namespace };
  const writable = kind.readOnly !== true;
  const canUpdate = useCan(writable ? objectActionAttributes(target, name, 'update') : undefined) === true;
  const canDelete = useCan(writable ? objectActionAttributes(target, name, 'delete') : undefined) === true;
  const canScale = useCan(kind.scalable === true ? objectActionAttributes(target, name, 'scale') : undefined) === true;
  const canRollback = useCan(kind.rollout !== undefined ? objectActionAttributes(target, name, 'rollback') : undefined) === true;

  const backToList = () =>
    navigate({
      to: '/clusters/$cluster/$resource',
      params: { cluster, resource: kind.resource },
      search: { namespace },
    });

  return (
    <Page
      title={name}
      breadcrumb={
        <span className="flex flex-wrap gap-1">
          <Link to="/clusters/$cluster" params={{ cluster }} className="hover:underline">
            {t('shell.nav.cluster', { name: cluster })}
          </Link>
          <span aria-hidden="true">/</span>
          <Link
            to="/clusters/$cluster/$resource"
            params={{ cluster, resource: kind.resource }}
            search={{ namespace }}
            className="hover:underline"
          >
            {title}
          </Link>
          {namespace !== undefined && (
            <>
              <span aria-hidden="true">/</span>
              <span>{namespace}</span>
            </>
          )}
        </span>
      }
      actions={
        query.data === undefined ? undefined : (
          <>
            {canScale && (
              <Button
                onClick={() => {
                  setScaling(true);
                }}
              >
                {t('shell.scale.button')}
              </Button>
            )}
            {canRollback && (
              <Button
                onClick={() => {
                  setRollbackTo(0);
                }}
              >
                {t('shell.rollback.button')}
              </Button>
            )}
            {canDelete && (
              <Button
                variant="danger"
                onClick={() => {
                  setDeleting(true);
                }}
              >
                {kind.kind === 'Pod' ? t('shell.pod.delete') : t('shell.action.delete')}
              </Button>
            )}
          </>
        )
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
        <Tabs value={tab} onValueChange={setTab}>
          <TabList aria-label={t('shell.detail.tabs')}>
            <Tab value="overview">{t('shell.detail.overview')}</Tab>
            <Tab value="yaml">YAML</Tab>
            {kind.logs === true && <Tab value="logs">{t('shell.detail.logs')}</Tab>}
            {kind.pods === true && <Tab value="pods">{t('shell.detail.pods')}</Tab>}
            {kind.rollout !== undefined && <Tab value="revisions">{t('shell.detail.revisions')}</Tab>}
          </TabList>
          <TabPanel value="overview">
            <OverviewTab cluster={cluster} kind={kind} object={query.data} />
          </TabPanel>
          <TabPanel value="yaml">
            <YamlTab
              objectRef={objectRef}
              object={query.data}
              reload={async () => (await query.refetch()).data}
              canEdit={canUpdate}
              sensitive={kind.sensitive === true}
            />
          </TabPanel>
          {kind.logs === true && (
            <TabPanel value="logs">
              {/* 查询参数里的容器变了（例如从容器组的另一个链接进来）时重新挂载，按新容器读。 */}
              <LogsTab key={search.container ?? ''} cluster={cluster} pod={query.data as Pod} initialContainer={search.container} />
            </TabPanel>
          )}
          {kind.pods === true && (
            <TabPanel value="pods">
              <PodsTab cluster={cluster} owner={query.data} />
            </TabPanel>
          )}
          {kind.rollout !== undefined && (
            <TabPanel value="revisions">
              <RevisionsTab cluster={cluster} kind={kind} owner={query.data} canRollback={canRollback} onRollback={setRollbackTo} />
            </TabPanel>
          )}
        </Tabs>
      )}
      {rollbackTo !== undefined && query.data !== undefined && (
        <RollbackDialog
          cluster={cluster}
          kind={kind}
          owner={query.data}
          toRevision={rollbackTo}
          reloadOwner={() => query.refetch()}
          onClose={() => {
            setRollbackTo(undefined);
          }}
        />
      )}
      {scaling && (
        <ScaleDialog
          objectRef={objectRef}
          current={replicas}
          onClose={() => {
            setScaling(false);
          }}
        />
      )}
      <ConfirmDialog
        open={deleting}
        onOpenChange={setDeleting}
        cluster
        title={t('shell.delete.title', { kind: kind.kind })}
        message={
          namespace === undefined
            ? t('shell.delete.message', { kind: kind.kind, name })
            : t('shell.delete.messageNamespaced', { kind: kind.kind, name, namespace })
        }
        onConfirm={() => client.resources.delete(objectRef)}
        onDone={() => {
          queryClient.removeQueries({ queryKey: objectKey(objectRef) });
          void queryClient.invalidateQueries({ queryKey: kindKey(objectRef) });
          void backToList();
        }}
      />
    </Page>
  );
}
