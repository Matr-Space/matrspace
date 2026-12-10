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

import { useI18n, type Condition, type ContainerStatus, type KubeObject, type Pod } from '@matrspace/sdk';
import { Badge, Button, Card, Stack, Table, type TableColumn } from '@matrspace/ui';
import { useState } from 'react';

import { CellView } from '../../components/cell';
import { DetailList, KeyValueChips } from '../../components/detail-list';
import { useNow } from '../../components/now';
import { RelativeTime } from '../../components/time';
import { podStatusText } from '../../resources/columns';
import type { ResourceKind } from '../../resources/kinds';
import { decodeBase64, MASK } from '../../resources/secret';
import { ConditionsTable } from '../cluster-detail';
import { NamespaceLink } from './links';

/** 注解里 kubectl apply 留下的整份对象：太长，概要里不显示（YAML 里仍在）。 */
const hiddenAnnotations = new Set(['kubectl.kubernetes.io/last-applied-configuration']);

function visibleAnnotations(annotations: Readonly<Record<string, string>> | undefined) {
  return Object.fromEntries(Object.entries(annotations ?? {}).filter(([key]) => !hiddenAnnotations.has(key)));
}

function containerState(status: ContainerStatus | undefined): string | undefined {
  const state = status?.state;
  if (state?.running !== undefined) {
    return 'Running';
  }
  if (state?.waiting !== undefined) {
    return state.waiting.reason ?? 'Waiting';
  }
  if (state?.terminated !== undefined) {
    return state.terminated.reason ?? `ExitCode:${state.terminated.exitCode}`;
  }
  return undefined;
}

interface ContainerRow {
  name: string;
  image?: string;
  init: boolean;
  status?: ContainerStatus;
}

function PodContainers({ pod }: { pod: Pod }) {
  const { t } = useI18n();
  const statuses = new Map(
    [...(pod.status?.containerStatuses ?? []), ...(pod.status?.initContainerStatuses ?? [])].map((s) => [s.name, s]),
  );
  const rows: ContainerRow[] = [
    ...(pod.spec?.initContainers ?? []).map((c) => ({ name: c.name, image: c.image, init: true, status: statuses.get(c.name) })),
    ...(pod.spec?.containers ?? []).map((c) => ({ name: c.name, image: c.image, init: false, status: statuses.get(c.name) })),
  ];
  const columns: TableColumn<ContainerRow>[] = [
    {
      id: 'name',
      header: t('shell.col.name'),
      cell: (c) => (
        <span className="flex items-center gap-2">
          {c.name}
          {c.init && <Badge>{t('shell.pod.init')}</Badge>}
        </span>
      ),
    },
    { id: 'image', header: t('shell.col.image'), cell: (c) => c.image ?? '—', mono: true },
    {
      id: 'ready',
      header: t('shell.col.ready'),
      cell: (c) => (c.status === undefined ? '—' : <Badge tone={c.status.ready ? 'success' : 'warning'}>{String(c.status.ready)}</Badge>),
    },
    { id: 'restarts', header: t('shell.col.restarts'), cell: (c) => c.status?.restartCount ?? 0, align: 'end' },
    { id: 'state', header: t('shell.col.state'), cell: (c) => containerState(c.status) ?? '—' },
  ];
  return <Table columns={columns} rows={rows} rowKey={(c) => `${c.init ? 'init' : 'app'}/${c.name}`} />;
}

function ConfigData({ object }: { object: KubeObject & { data?: Record<string, string>; binaryData?: Record<string, string> } }) {
  const { t } = useI18n();
  const entries = Object.entries(object.data ?? {});
  const binary = Object.keys(object.binaryData ?? {});
  if (entries.length === 0 && binary.length === 0) {
    return <p className="text-md text-fg-muted">{t('shell.detail.noData')}</p>;
  }
  return (
    <Stack gap={3}>
      {entries.map(([key, value]) => (
        <div key={key} className="flex flex-col gap-1">
          <span className="font-mono text-sm font-medium">{key}</span>
          <pre className="max-h-64 overflow-auto rounded-md border border-border bg-bg p-2 font-mono text-sm whitespace-pre-wrap">
            {value}
          </pre>
        </div>
      ))}
      {binary.map((key) => (
        <div key={key} className="flex items-center gap-2">
          <span className="font-mono text-sm font-medium">{key}</span>
          <Badge>{t('shell.detail.binary')}</Badge>
        </div>
      ))}
    </Stack>
  );
}

/** Secret 的数据：默认只列键，点“显示”才 base64 解码。 */
function SecretData({ object }: { object: KubeObject & { data?: Record<string, string> } }) {
  const { t } = useI18n();
  const [revealed, setRevealed] = useState<ReadonlySet<string>>(new Set());
  const entries = Object.entries(object.data ?? {});
  if (entries.length === 0) {
    return <p className="text-md text-fg-muted">{t('shell.detail.noData')}</p>;
  }
  const toggle = (key: string) => {
    const next = new Set(revealed);
    if (next.has(key)) {
      next.delete(key);
    } else {
      next.add(key);
    }
    setRevealed(next);
  };
  return (
    <Stack gap={3}>
      {entries.map(([key, value]) => {
        const shown = revealed.has(key);
        const decoded = shown ? decodeBase64(value) : undefined;
        return (
          <div key={key} className="flex flex-col gap-1">
            <span className="flex items-center gap-2">
              <span className="font-mono text-sm font-medium">{key}</span>
              <Button
                size="sm"
                variant="ghost"
                aria-label={t(shown ? 'shell.secret.hideKey' : 'shell.secret.showKey', { key })}
                onClick={() => {
                  toggle(key);
                }}
              >
                {shown ? t('shell.secret.hide') : t('shell.secret.show')}
              </Button>
            </span>
            <pre className="max-h-64 overflow-auto rounded-md border border-border bg-bg p-2 font-mono text-sm whitespace-pre-wrap break-all">
              {shown ? (decoded ?? t('shell.secret.notBase64')) : MASK}
            </pre>
          </div>
        );
      })}
    </Stack>
  );
}

/** 概要页签：基本信息、按资源定制的状态字段、条件，以及 Pod 的容器、ConfigMap 与 Secret 的数据。 */
export function OverviewTab({ cluster, kind, object }: { cluster: string; kind: ResourceKind; object: KubeObject }) {
  const { t } = useI18n();
  const now = useNow();
  const conditions = (object as { status?: { conditions?: Condition[] } }).status?.conditions;
  const owners = object.metadata.ownerReferences ?? [];
  return (
    <Stack gap={4}>
      <div className="grid grid-cols-1 gap-4 xl:grid-cols-2">
        <Card title={t('shell.detail.basic')}>
          <DetailList
            items={[
              { label: t('shell.col.name'), value: <span className="break-all">{object.metadata.name}</span> },
              ...(object.metadata.namespace === undefined
                ? []
                : [
                    {
                      label: t('shell.col.namespace'),
                      value: <NamespaceLink cluster={cluster} namespace={object.metadata.namespace} />,
                    },
                  ]),
              { label: t('shell.col.kind'), value: `${object.apiVersion} ${object.kind}` },
              { label: t('shell.col.created'), value: <RelativeTime iso={object.metadata.creationTimestamp} /> },
              { label: 'UID', value: <span className="font-mono text-sm">{object.metadata.uid}</span> },
              ...(owners.length === 0
                ? []
                : [{ label: t('shell.col.owners'), value: owners.map((o) => `${o.kind}/${o.name}`).join(', ') }]),
              { label: t('shell.col.labels'), value: <KeyValueChips values={object.metadata.labels} /> },
              { label: t('shell.col.annotations'), value: <KeyValueChips values={visibleAnnotations(object.metadata.annotations)} /> },
            ]}
          />
        </Card>
        {kind.columns.length > 0 && (
          <Card title={t('shell.detail.status')}>
            <DetailList
              items={[
                ...(kind.kind === 'Pod' ? [{ label: t('shell.col.status'), value: podStatusText(object as Pod) }] : []),
                ...kind.columns
                  .filter((column) => !(kind.kind === 'Pod' && column.id === 'status'))
                  .map((column) => ({ label: t(column.title), value: <CellView cell={column.value(object, now)} /> })),
              ]}
            />
          </Card>
        )}
      </div>
      {kind.kind === 'Pod' && (
        <Card title={t('shell.detail.containers')}>
          <PodContainers pod={object as Pod} />
        </Card>
      )}
      {kind.kind === 'ConfigMap' && (
        <Card title={t('shell.detail.data')}>
          <ConfigData object={object} />
        </Card>
      )}
      {kind.sensitive === true && (
        <Card title={t('shell.detail.data')}>
          <SecretData object={object} />
        </Card>
      )}
      {conditions !== undefined && conditions.length > 0 && (
        <Card title={t('shell.detail.conditions')}>
          <ConditionsTable conditions={conditions} />
        </Card>
      )}
    </Stack>
  );
}
