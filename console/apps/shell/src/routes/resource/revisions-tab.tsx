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
import { Badge, Button, Stack, Table, type TableColumn } from '@matrspace/ui';

import { ErrorView } from '../../components/error-view';
import { Empty, Loading } from '../../components/states';
import { RelativeTime } from '../../components/time';
import type { ResourceKind } from '../../resources/kinds';
import { workloadRevisions, type Revision } from '../../resources/rollout';
import { useWorkloadHistory } from './workload';

export interface RevisionsTabProps {
  cluster: string;
  kind: ResourceKind;
  owner: KubeObject;
  /** 显示“回滚到此版本”（访问检查：工作负载的 patch）。 */
  canRollback: boolean;
  /** 打开回滚的确认对话框。 */
  onRollback: (toRevision: number) => void;
}

/**
 * “版本记录”页签（长连接规格 W11）：Deployment 列受它控制的 ReplicaSet，StatefulSet 与 DaemonSet 列
 * ControllerRevision；每行“回滚到此版本”（当前版本不可用），确认在对话框里（rollback-dialog.tsx）。
 */
export function RevisionsTab({ cluster, kind, owner, canRollback, onRollback }: RevisionsTabProps) {
  const { t } = useI18n();
  const { labelSelector, query } = useWorkloadHistory(cluster, kind, owner);
  if (kind.rollout === undefined) {
    return null;
  }
  if (labelSelector === undefined) {
    return <Empty>{t('shell.pods.noSelector')}</Empty>;
  }
  const source = kind.rollout;
  const columns: TableColumn<Revision>[] = [
    {
      id: 'revision',
      header: t('shell.col.revision'),
      cell: (r) => (
        <span className="flex items-center gap-2">
          {r.revision}
          {r.current && <Badge tone="success">{t('shell.revisions.current')}</Badge>}
          {r.updating === true && <Badge tone="warning">{t('shell.revisions.updating')}</Badge>}
        </span>
      ),
    },
    { id: 'name', header: t('shell.col.name'), cell: (r) => r.name, mono: true },
    {
      id: 'images',
      header: t('shell.col.images'),
      mono: true,
      cell: (r) => (r.images.length === 0 ? '—' : <span className="flex flex-col">{r.images.map((image, i) => <span key={i}>{image}</span>)}</span>),
    },
    { id: 'changeCause', header: t('shell.col.changeCause'), cell: (r) => r.changeCause ?? '—', wrap: true },
    { id: 'age', header: t('shell.col.age'), cell: (r) => <RelativeTime iso={r.created} /> },
    ...(canRollback
      ? [
          {
            id: 'actions',
            header: t('shell.col.actions'),
            cell: (r: Revision) => (
              <Button
                size="sm"
                disabled={r.current}
                aria-label={t('shell.rollback.toRevision', { revision: r.revision })}
                onClick={() => {
                  onRollback(r.revision);
                }}
              >
                {t('shell.rollback.toThis')}
              </Button>
            ),
          },
        ]
      : []),
  ];
  return (
    <Stack gap={3}>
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
          aria-label={t('shell.detail.revisions')}
          columns={columns}
          rows={workloadRevisions(source, owner, query.data.items)}
          rowKey={(r) => r.name}
          empty={t('shell.revisions.empty')}
        />
      )}
    </Stack>
  );
}
