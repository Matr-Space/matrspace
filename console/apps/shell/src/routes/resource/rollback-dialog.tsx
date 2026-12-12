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

import { useApiClient, useI18n, type KubeObject } from '@matrspace/sdk';
import { Button, Callout, Dialog, Stack, Table, type TableColumn } from '@matrspace/ui';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useMemo } from 'react';

import { kindKey } from '../../api/queries';
import { ErrorView } from '../../components/error-view';
import { isConflict } from '../../components/errors';
import { Loading } from '../../components/states';
import { kindObjectRef, type ResourceKind } from '../../resources/kinds';
import { planRollback, workloadContainers, type RollbackPlan } from '../../resources/rollout';
import { historyRef, useWorkloadHistory } from './workload';

interface ImageRow {
  container: string;
  current: string;
  target: string;
}

/** 按容器名对比当前与目标版本的镜像（目标里没有的容器、当前没有的容器都列出，镜像写“—”）。 */
export function imageDiff(current: readonly { name: string; image: string }[], target: readonly { name: string; image: string }[]): ImageRow[] {
  const names = [...new Set([...current.map((c) => c.name), ...target.map((c) => c.name)])];
  return names.map((name) => ({
    container: name,
    current: current.find((c) => c.name === name)?.image ?? '—',
    target: target.find((c) => c.name === name)?.image ?? '—',
  }));
}

export interface RollbackDialogProps {
  cluster: string;
  kind: ResourceKind;
  /** 工作负载（详情页当前读到的对象，带 resourceVersion）。 */
  owner: KubeObject;
  /** 目标版本；0 表示上一个版本（kubectl rollout undo 不带 --to-revision）。 */
  toRevision: number;
  onClose: () => void;
  /** 重新读取工作负载（冲突后“重新加载”）。 */
  reloadOwner: () => Promise<unknown>;
}

/**
 * 回滚的确认对话框（长连接规格 W11）：在浏览器里按 kubectl rollout undo 的算法算出补丁（resources/rollout.ts），
 * 列出“从版本 A 回滚到版本 B”与两边镜像的差异，确认后以用户身份 PATCH 工作负载。
 * 不需要回滚的四种情形（暂停、没有上一个版本、版本不存在、已是该版本）只显示说明。
 * 补丁带读取时的 resourceVersion：之后对象被改过时得到 409，提示重新加载后再确认。
 * 只在打开时挂载。
 */
export function RollbackDialog({ cluster, kind, owner, toRevision, onClose, reloadOwner }: RollbackDialogProps) {
  const { t } = useI18n();
  const client = useApiClient();
  const queryClient = useQueryClient();
  const { labelSelector, query: history } = useWorkloadHistory(cluster, kind, owner);
  const source = kind.rollout ?? 'replicaSet';
  const namespace = owner.metadata.namespace;
  const objectRef = kindObjectRef(kind, cluster, owner.metadata.name, namespace);

  const planned = useMemo((): { plan?: RollbackPlan; error?: unknown } => {
    if (history.data === undefined) {
      return {};
    }
    try {
      return { plan: planRollback(source, owner, history.data.items, toRevision) };
    } catch (error) {
      return { error };
    }
  }, [history.data, owner, source, toRevision]);
  const plan = planned.plan;

  const mutation = useMutation({
    mutationFn: (p: Extract<RollbackPlan, { kind: 'patch' }>) => client.resources.patch(objectRef, p.patch, { type: p.type }),
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: kindKey(objectRef) }),
        queryClient.invalidateQueries({ queryKey: kindKey(historyRef(cluster, kind, namespace)) }),
        queryClient.invalidateQueries({ queryKey: kindKey({ cluster, group: '', resource: 'pods' }) }),
      ]);
      onClose();
    },
  });

  const rows = plan?.kind === 'patch' ? imageDiff(workloadContainers(owner), plan.target.containers) : [];
  const columns: TableColumn<ImageRow>[] = [
    { id: 'container', header: t('shell.rollback.container'), cell: (r) => r.container },
    { id: 'current', header: t('shell.rollback.currentImage'), cell: (r) => r.current, mono: true },
    {
      id: 'target',
      header: t('shell.rollback.targetImage'),
      cell: (r) => (r.target === r.current ? r.target : <strong className="text-primary">{r.target}</strong>),
      mono: true,
    },
  ];

  const reload = () => {
    void Promise.all([reloadOwner(), history.refetch()]).then(() => {
      mutation.reset();
    });
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) {
          onClose();
        }
      }}
      title={t('shell.rollback.title', { name: owner.metadata.name })}
      footer={
        plan?.kind === 'patch' ? (
          <>
            <Button onClick={onClose}>{t('shell.action.cancel')}</Button>
            <Button
              variant="primary"
              disabled={mutation.isPending || (mutation.error !== null && isConflict(mutation.error))}
              onClick={() => {
                mutation.mutate(plan);
              }}
            >
              {mutation.isPending ? t('shell.action.working') : t('shell.rollback.confirm')}
            </Button>
          </>
        ) : (
          <Button onClick={onClose}>{t('shell.action.close')}</Button>
        )
      }
    >
      <Stack gap={3}>
        {labelSelector === undefined || kind.rollout === undefined ? (
          // 没有可用的选择器时历史查询不会发出，不能一直显示“加载中”。
          <Callout tone="warning" title={t('shell.pods.noSelector')} />
        ) : history.isPending ? (
          <Loading />
        ) : history.error !== null ? (
          <ErrorView error={history.error} cluster />
        ) : planned.error !== undefined ? (
          <ErrorView error={planned.error} />
        ) : plan === undefined ? (
          <Loading />
        ) : plan.kind === 'skip' ? (
          <Callout
            tone="info"
            title={t(`shell.rollback.skip.${plan.reason}`, { kind: kind.kind, revision: plan.revision ?? toRevision })}
          />
        ) : (
          <>
            <p className="text-md">
              {plan.from > 0
                ? t('shell.rollback.fromTo', { from: plan.from, to: plan.to })
                : t('shell.rollback.toOnly', { to: plan.to })}
            </p>
            <Table aria-label={t('shell.rollback.images')} columns={columns} rows={rows} rowKey={(r) => r.container} />
            <p className="text-sm text-fg-muted">{t('shell.rollback.hint', { kind: kind.kind })}</p>
          </>
        )}
        {mutation.error !== null && isConflict(mutation.error) && (
          <Callout
            tone="warning"
            title={t('shell.rollback.conflict')}
            actions={
              <Button size="sm" onClick={reload}>
                {t('shell.rollback.reload')}
              </Button>
            }
          >
            {t('shell.rollback.conflictHint', { kind: kind.kind })}
          </Callout>
        )}
        {mutation.error !== null && !isConflict(mutation.error) && <ErrorView error={mutation.error} cluster />}
      </Stack>
    </Dialog>
  );
}
