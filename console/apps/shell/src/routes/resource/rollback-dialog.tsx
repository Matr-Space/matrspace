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
import { useMemo, useState } from 'react';

import { kindKey } from '../../api/queries';
import { ErrorView } from '../../components/error-view';
import { isConflict } from '../../components/errors';
import { Loading } from '../../components/states';
import { kindObjectRef, type ResourceKind } from '../../resources/kinds';
import { planRollback, workloadContainers, type RollbackPlan } from '../../resources/rollout';
import { historyRef, useWorkloadHistory, workloadSelector } from './workload';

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
  /** 工作负载（打开对话框时详情页读到的对象，带 resourceVersion）。之后的变化不影响对话框，见 RollbackDialog。 */
  owner: KubeObject;
  /** 目标版本；0 表示上一个版本（kubectl rollout undo 不带 --to-revision）。 */
  toRevision: number;
  onClose: () => void;
}

/** 对话框据以计算的快照：工作负载与其后读到的历史。 */
interface Snapshot {
  owner: KubeObject;
  /** 还没读到时为 undefined。 */
  history?: readonly KubeObject[];
}

/**
 * 回滚的确认对话框（长连接规格 W11）：在浏览器里按 kubectl rollout undo 的算法算出补丁（resources/rollout.ts），
 * 列出“从版本 A 回滚到版本 B”与两边镜像的差异，确认后以用户身份 PATCH 工作负载。
 * 不需要回滚的四种情形（暂停、没有上一个版本、版本不存在、已是该版本）只显示说明。
 *
 * 补丁带读取时的 resourceVersion：之后对象被改过时得到 409，提示重新加载后再确认。为此计划、镜像对比与补丁
 * 只由打开时的快照算出，详情页与版本记录页签每 10 秒的自动刷新都不改它；否则对话框开着时别人改了对象，
 * 下一次刷新会悄悄换上新的 resourceVersion 与新的“上一个版本”，确认时既不报 409、回到的也不是用户看到的版本。
 * 快照只在“重新加载”时更新。
 * 只在打开时挂载。
 */
export function RollbackDialog({ cluster, kind, owner, toRevision, onClose }: RollbackDialogProps) {
  const { t } = useI18n();
  const client = useApiClient();
  const queryClient = useQueryClient();
  const [snapshot, setSnapshot] = useState<Snapshot>(() => ({ owner }));
  const [reloading, setReloading] = useState(false);
  const [reloadError, setReloadError] = useState<unknown>(null);
  // 历史只取打开之后读到的那一份（挂载时总是重读，isFetchedAfterMount）：缓存里的可能比工作负载旧，
  // 缺了最新的版本时“上一个版本”会算错，而工作负载的 resourceVersion 没变，补丁不会被拒绝。
  // 之后不再刷新；版本记录页签对同一个键的刷新也不进快照。
  const { labelSelector, query: history } = useWorkloadHistory(cluster, kind, snapshot.owner, {
    refresh: false,
    refetchOnMount: true,
  });
  if (snapshot.history === undefined && history.status === 'success' && history.isFetchedAfterMount) {
    // 渲染时按条件更新自己的状态（React 推荐的“由上一次渲染得出的状态”写法），只在第一次读到时发生。
    setSnapshot({ owner: snapshot.owner, history: history.data.items });
  }
  const source = kind.rollout ?? 'replicaSet';
  const namespace = owner.metadata.namespace;
  const objectRef = kindObjectRef(kind, cluster, owner.metadata.name, namespace);

  const planned = useMemo((): { plan?: RollbackPlan; error?: unknown } => {
    if (snapshot.history === undefined) {
      return {};
    }
    try {
      return { plan: planRollback(source, snapshot.owner, snapshot.history, toRevision) };
    } catch (error) {
      return { error };
    }
  }, [snapshot, source, toRevision]);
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

  const rows = plan?.kind === 'patch' ? imageDiff(workloadContainers(snapshot.owner), plan.target.containers) : [];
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

  /**
   * 重新加载：先读工作负载、再读它的历史（与 kubectl 的顺序相同），历史不早于工作负载；两者一起换成新的快照。
   * 读完工作负载之后它若又被改过，新补丁里的 resourceVersion 照样让 kube-apiserver 返回 409。
   * 失败时保留原来的快照与冲突提示（确认仍不可用），显示错误。
   */
  const reload = async () => {
    setReloading(true);
    setReloadError(null);
    try {
      const fresh = await client.resources.get<KubeObject>(objectRef);
      const selector = workloadSelector(fresh);
      const list =
        selector === undefined || kind.rollout === undefined
          ? undefined
          : await client.resources.list<KubeObject>(historyRef(cluster, kind, namespace), { labelSelector: selector });
      setSnapshot({ owner: fresh, history: list?.items ?? [] });
      mutation.reset();
      // 页面上的详情与版本记录随之刷新（快照不受影响）。
      void queryClient.invalidateQueries({ queryKey: kindKey(objectRef) });
      void queryClient.invalidateQueries({ queryKey: kindKey(historyRef(cluster, kind, namespace)) });
    } catch (error) {
      setReloadError(error);
    } finally {
      setReloading(false);
    }
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) {
          onClose();
        }
      }}
      title={t('shell.rollback.title', { name: snapshot.owner.metadata.name })}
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
        ) : snapshot.history === undefined ? (
          // 还没有打开之后读到的历史；读失败时显示错误，重试（或背后版本记录页签的刷新）成功后进快照。
          history.error !== null && !history.isFetching ? (
            <ErrorView
              error={history.error}
              cluster
              onRetry={() => {
                void history.refetch();
              }}
            />
          ) : (
            <Loading />
          )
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
              <Button
                size="sm"
                disabled={reloading}
                onClick={() => {
                  void reload();
                }}
              >
                {t('shell.rollback.reload')}
              </Button>
            }
          >
            {t('shell.rollback.conflictHint', { kind: kind.kind })}
          </Callout>
        )}
        {reloadError !== null && <ErrorView error={reloadError} cluster />}
        {mutation.error !== null && !isConflict(mutation.error) && <ErrorView error={mutation.error} cluster />}
      </Stack>
    </Dialog>
  );
}
