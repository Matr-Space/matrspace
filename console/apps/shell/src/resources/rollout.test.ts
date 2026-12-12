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

import type { KubeObject } from '@matrspace/sdk';
import { describe, expect, it } from 'vitest';

import {
  ANNOTATIONS_TO_SKIP,
  controllerRevisions,
  deploymentRevisions,
  planControllerRevisionRollback,
  planDeploymentRollback,
  semanticEqual,
} from './rollout';

type Obj = KubeObject & Record<string, unknown>;

const template = (image: string, hash?: string) => ({
  metadata: { labels: { app: 'web', ...(hash === undefined ? {} : { 'pod-template-hash': hash }) } },
  spec: { containers: [{ name: 'web', image }] },
});

function deployment(image: string, extra: { annotations?: Record<string, string>; paused?: boolean; rv?: string } = {}): Obj {
  return {
    apiVersion: 'apps/v1',
    kind: 'Deployment',
    metadata: {
      name: 'web',
      namespace: 'shop',
      uid: 'uid-d',
      resourceVersion: extra.rv ?? '42',
      annotations: { 'deployment.kubernetes.io/revision': '3', ...extra.annotations },
    },
    spec: { replicas: 2, paused: extra.paused, selector: { matchLabels: { app: 'web' } }, template: template(image) },
  };
}

function replicaSet(revision: string | undefined, image: string, extra: { owner?: string; controller?: boolean; annotations?: Record<string, string> } = {}): Obj {
  const hash = `h${revision ?? 'x'}`;
  return {
    apiVersion: 'apps/v1',
    kind: 'ReplicaSet',
    metadata: {
      name: `web-${hash}`,
      namespace: 'shop',
      uid: `uid-rs-${hash}`,
      creationTimestamp: '2026-12-01T00:00:00Z',
      annotations: { ...(revision === undefined ? {} : { 'deployment.kubernetes.io/revision': revision }), ...extra.annotations },
      ownerReferences: [
        { apiVersion: 'apps/v1', kind: 'Deployment', name: 'web', uid: extra.owner ?? 'uid-d', controller: extra.controller ?? true },
      ],
    },
    spec: { replicas: 0, template: template(image, hash) },
  };
}

const history = () => [
  replicaSet('1', 'nginx:1.27', { annotations: { 'kubernetes.io/change-cause': 'v1', 'example.com/team': 'a' } }),
  replicaSet('3', 'nginx:1.29', { annotations: { 'kubernetes.io/change-cause': 'v3' } }),
  replicaSet('2', 'nginx:1.28', { annotations: { 'kubernetes.io/change-cause': 'v2', 'deployment.kubernetes.io/desired-replicas': '9' } }),
];

describe('Deployment 的版本记录', () => {
  it('只取受它控制、版本号合法的 ReplicaSet，按版本号从大到小，标出当前版本', () => {
    const revisions = deploymentRevisions(deployment('nginx:1.29'), [
      ...history(),
      replicaSet('7', 'other', { owner: 'uid-other' }),
      replicaSet('8', 'adopted-not-controller', { controller: false }),
      replicaSet(undefined, 'no-revision'),
      replicaSet('x1', 'bad-revision'),
    ]);
    expect(revisions.map((r) => [r.revision, r.images, r.changeCause, r.current])).toEqual([
      [3, ['nginx:1.29'], 'v3', true],
      [2, ['nginx:1.28'], 'v2', false],
      [1, ['nginx:1.27'], 'v1', false],
    ]);
  });

  it('Deployment 没有版本号注解时，按模板（忽略 pod-template-hash）认出当前版本', () => {
    const d = deployment('nginx:1.28');
    delete d.metadata.annotations?.['deployment.kubernetes.io/revision'];
    expect(deploymentRevisions(d, history()).find((r) => r.current)?.revision).toBe(2);
  });
});

describe('Deployment 回滚（kubectl rollout undo）', () => {
  it('回到上一个版本：JSON 补丁先带乐观并发项，替换模板（去掉 pod-template-hash），注解按 kubectl 合并', () => {
    const d = deployment('nginx:1.29', {
      annotations: {
        'kubectl.kubernetes.io/last-applied-configuration': '{"x":1}',
        'kubernetes.io/change-cause': 'v3',
        'example.com/only-on-deployment': 'dropped',
      },
    });
    const plan = planDeploymentRollback(d, history());
    expect(plan.kind).toBe('patch');
    if (plan.kind !== 'patch') {
      return;
    }
    expect(plan.type).toBe('json');
    expect([plan.from, plan.to]).toEqual([3, 2]);
    expect(plan.patch).toEqual([
      { op: 'replace', path: '/metadata/resourceVersion', value: '42' },
      { op: 'replace', path: '/spec/template', value: template('nginx:1.28') },
      {
        op: 'add',
        path: '/metadata/annotations',
        value: {
          // 跳过的键保留 Deployment 当前的值（版本号、last-applied），ReplicaSet 上的 desired-replicas 不拷。
          'kubectl.kubernetes.io/last-applied-configuration': '{"x":1}',
          'deployment.kubernetes.io/revision': '3',
          // 其余键取自 ReplicaSet：带回旧版本的 change-cause；Deployment 上独有的键不再保留（kubectl 同样整体替换）。
          'kubernetes.io/change-cause': 'v2',
        },
      },
    ]);
  });

  it('回到指定版本，带回该版本的注解', () => {
    const plan = planDeploymentRollback(deployment('nginx:1.29'), history(), 1);
    expect(plan.kind === 'patch' && plan.to).toBe(1);
    const ops = plan.kind === 'patch' ? (plan.patch as { path: string; value: unknown }[]) : [];
    expect(ops[2]?.value).toEqual({
      'deployment.kubernetes.io/revision': '3',
      'kubernetes.io/change-cause': 'v1',
      'example.com/team': 'a',
    });
  });

  it('pod-template-hash 不参与比较：模板相同即跳过（kubectl 的 skipped rollback）', () => {
    // 当前模板与版本 2 相同（Deployment 的模板没有 hash 标签，ReplicaSet 的有）。
    expect(planDeploymentRollback(deployment('nginx:1.28'), history(), 2)).toEqual({
      kind: 'skip',
      reason: 'alreadyCurrent',
      revision: 2,
    });
  });

  it('指定的版本不存在；历史不足两个', () => {
    expect(planDeploymentRollback(deployment('nginx:1.29'), history(), 9)).toEqual({ kind: 'skip', reason: 'notFound', revision: 9 });
    expect(planDeploymentRollback(deployment('nginx:1.29'), [replicaSet('3', 'nginx:1.29')])).toEqual({
      kind: 'skip',
      reason: 'noHistory',
      revision: undefined,
    });
    expect(planDeploymentRollback(deployment('nginx:1.29'), [])).toEqual({ kind: 'skip', reason: 'noHistory', revision: undefined });
  });

  it('暂停中的 Deployment 不回滚；先找目标版本再看暂停（与 kubectl 的检查顺序一致）', () => {
    expect(planDeploymentRollback(deployment('nginx:1.29', { paused: true }), history())).toEqual({
      kind: 'skip',
      reason: 'paused',
      revision: 2,
    });
    expect(planDeploymentRollback(deployment('nginx:1.29', { paused: true }), history(), 9)).toMatchObject({ reason: 'notFound' });
  });

  it('不改动传入的对象', () => {
    const d = deployment('nginx:1.29');
    const rs = history();
    const before = JSON.stringify([d, rs]);
    planDeploymentRollback(d, rs, 1);
    expect(JSON.stringify([d, rs])).toBe(before);
  });

  it('跳过的注解与 kubectl 的 annotationsToSkip 相同', () => {
    expect([...ANNOTATIONS_TO_SKIP].sort()).toEqual(
      [
        'deployment.kubernetes.io/desired-replicas',
        'deployment.kubernetes.io/max-replicas',
        'deployment.kubernetes.io/revision',
        'deployment.kubernetes.io/revision-history',
        'deprecated.deployment.rollback.to',
        'kubectl.kubernetes.io/last-applied-configuration',
      ].sort(),
    );
  });

  it('对象没有 resourceVersion 时宁可失败，不发没有乐观并发的补丁', () => {
    const d = deployment('nginx:1.29');
    delete d.metadata.resourceVersion;
    expect(() => planDeploymentRollback(d, history())).toThrow(/resourceVersion/);
  });
});

function statefulSet(image: string, status: { currentRevision?: string; updateRevision?: string } = {}): Obj {
  return {
    apiVersion: 'apps/v1',
    kind: 'StatefulSet',
    metadata: { name: 'redis', namespace: 'shop', uid: 'uid-s', resourceVersion: '77' },
    spec: { replicas: 1, selector: { matchLabels: { app: 'redis' } }, template: { metadata: { labels: { app: 'redis' } }, spec: { containers: [{ name: 'redis', image }] } } },
    status,
  };
}

function controllerRevision(name: string, revision: number, image: string, owner = 'uid-s'): Obj {
  return {
    apiVersion: 'apps/v1',
    kind: 'ControllerRevision',
    metadata: {
      name,
      namespace: 'shop',
      uid: `uid-${name}`,
      annotations: { 'kubernetes.io/change-cause': `r${revision}` },
      ownerReferences: [{ apiVersion: 'apps/v1', kind: 'StatefulSet', name: 'redis', uid: owner, controller: true }],
    },
    revision,
    data: {
      spec: {
        template: {
          $patch: 'replace',
          metadata: { creationTimestamp: null, labels: { app: 'redis' } },
          spec: { containers: [{ name: 'redis', image }] },
        },
      },
    },
  };
}

describe('StatefulSet、DaemonSet 的版本记录与回滚', () => {
  const revs = () => [
    controllerRevision('redis-a', 1, 'redis:8.0'),
    controllerRevision('redis-b', 2, 'redis:8.2'),
    controllerRevision('other', 5, 'x', 'uid-other'),
  ];

  it('StatefulSet 以 status.updateRevision 标当前版本，与 currentRevision 不同时标更新中', () => {
    const list = controllerRevisions(statefulSet('redis:8.2', { currentRevision: 'redis-a', updateRevision: 'redis-b' }), revs());
    expect(list.map((r) => [r.revision, r.name, r.images, r.current, r.updating ?? false, r.changeCause])).toEqual([
      [2, 'redis-b', ['redis:8.2'], true, true, 'r2'],
      [1, 'redis-a', ['redis:8.0'], false, false, 'r1'],
    ]);
  });

  it('DaemonSet 以版本号最大者为当前版本', () => {
    const ds = { ...statefulSet('redis:8.2'), kind: 'DaemonSet' };
    expect(controllerRevisions(ds, revs()).map((r) => r.current)).toEqual([true, false]);
  });

  it('策略合并补丁 = ControllerRevision 的 data 加上乐观并发项', () => {
    const plan = planControllerRevisionRollback(statefulSet('redis:8.2'), revs());
    expect(plan).toMatchObject({ kind: 'patch', type: 'strategic', to: 1 });
    expect(plan.kind === 'patch' && plan.patch).toEqual({
      metadata: { resourceVersion: '77' },
      spec: {
        template: {
          $patch: 'replace',
          metadata: { creationTimestamp: null, labels: { app: 'redis' } },
          spec: { containers: [{ name: 'redis', image: 'redis:8.0' }] },
        },
      },
    });
  });

  it('模板已是目标版本时跳过（$patch 与 creationTimestamp: null 不参与比较）', () => {
    expect(planControllerRevisionRollback(statefulSet('redis:8.0'), revs())).toEqual({ kind: 'skip', reason: 'alreadyCurrent', revision: 1 });
  });

  it('历史不足、指定版本不存在', () => {
    expect(planControllerRevisionRollback(statefulSet('redis:8.2'), [controllerRevision('redis-b', 2, 'redis:8.2')])).toMatchObject({
      reason: 'noHistory',
    });
    expect(planControllerRevisionRollback(statefulSet('redis:8.2'), revs(), 3)).toMatchObject({ reason: 'notFound', revision: 3 });
  });
});

describe('语义比较', () => {
  it('缺失、null、空对象、空数组相同；其余按值', () => {
    expect(semanticEqual({ a: {}, b: [], c: null }, {})).toBe(true);
    expect(semanticEqual({ a: [1, { x: undefined }] }, { a: [1, {}] })).toBe(true);
    expect(semanticEqual({ a: 0 }, {})).toBe(false);
    expect(semanticEqual({ a: '' }, { a: null })).toBe(false);
    expect(semanticEqual([1, 2], [2, 1])).toBe(false);
  });
});
