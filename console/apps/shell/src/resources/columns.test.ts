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

import type { KubeObject, Pod } from '@matrspace/sdk';
import { describe, expect, it } from 'vitest';

import * as col from './columns';

function pod(status: Pod['status'], extra: Partial<Pod['metadata']> = {}, containers = ['app']): Pod {
  return {
    apiVersion: 'v1',
    kind: 'Pod',
    metadata: { name: 'p', namespace: 'n', ...extra },
    spec: { nodeName: 'node-1', containers: containers.map((name) => ({ name })) },
    status,
  };
}

const running = (name: string, ready = true, restartCount = 0) => ({
  name,
  ready,
  restartCount,
  state: { running: { startedAt: '2026-12-10T00:00:00Z' } },
});

const as = (o: Record<string, unknown>) => o as unknown as KubeObject;

describe('Pod 的列', () => {
  it('就绪、重启次数与节点', () => {
    const p = pod({ phase: 'Running', containerStatuses: [running('a', true, 1), running('b', false, 2)] }, {}, ['a', 'b']);
    expect(col.podReady(p)).toEqual({ text: '1/2', tone: 'warning' });
    expect(col.podRestarts(p)).toBe(3);
    expect(col.podNode(p)).toBe('node-1');
  });

  it('状态：Running、CrashLoopBackOff、Terminating、Init、Completed', () => {
    expect(col.podStatus(pod({ phase: 'Running', containerStatuses: [running('app')] }))).toEqual({ text: 'Running', tone: 'success' });
    expect(
      col.podStatus(
        pod({
          phase: 'Running',
          containerStatuses: [{ name: 'app', ready: false, restartCount: 5, state: { waiting: { reason: 'CrashLoopBackOff' } } }],
        }),
      ),
    ).toEqual({ text: 'CrashLoopBackOff', tone: 'danger' });
    expect(col.podStatus(pod({ phase: 'Running' }, { deletionTimestamp: '2026-12-10T00:00:00Z' }))).toEqual({
      text: 'Terminating',
      tone: 'warning',
    });
    expect(
      col.podStatusText(
        pod({
          phase: 'Pending',
          initContainerStatuses: [{ name: 'init', ready: false, restartCount: 0, state: { waiting: { reason: 'PodInitializing' } } }],
        }),
      ),
    ).toBe('Init:0/1');
    expect(
      col.podStatusText(
        pod({
          phase: 'Pending',
          initContainerStatuses: [{ name: 'init', ready: false, restartCount: 0, state: { terminated: { exitCode: 1, reason: 'Error' } } }],
        }),
      ),
    ).toBe('Init:Error');
    expect(
      col.podStatus(
        pod({ phase: 'Succeeded', containerStatuses: [{ name: 'app', ready: false, restartCount: 0, state: { terminated: { exitCode: 0, reason: 'Completed' } } }] }),
      ),
    ).toEqual({ text: 'Completed', tone: 'neutral' });
    expect(col.podStatus(pod({ phase: 'Failed', reason: 'Evicted' }))).toEqual({ text: 'Evicted', tone: 'danger' });
    expect(col.podStatusText(pod(undefined))).toBe('Unknown');
  });
});

describe('工作负载的列', () => {
  it('Deployment 的就绪副本', () => {
    expect(col.replicasReady(as({ spec: { replicas: 3 }, status: { readyReplicas: 2 } }))).toEqual({ text: '2/3', tone: 'warning' });
    expect(col.replicasReady(as({ spec: { replicas: 2 }, status: { readyReplicas: 2 } }))).toEqual({ text: '2/2', tone: 'success' });
    expect(col.replicasReady(as({ spec: { replicas: 0 }, status: {} }))).toEqual({ text: '0/0', tone: 'neutral' });
    expect(col.replicasUpdated(as({ status: {} }))).toBe(0);
  });

  it('Job 的状态与耗时', () => {
    const job = as({
      spec: { completions: 1 },
      status: { succeeded: 1, startTime: '2026-12-10T00:00:00Z', completionTime: '2026-12-10T00:03:12Z', conditions: [{ type: 'Complete', status: 'True' }] },
    });
    expect(col.jobStatus(job)).toEqual({ text: 'Complete', tone: 'success' });
    expect(col.jobCompletions(job)).toEqual({ text: '1/1', tone: 'success' });
    expect(col.jobDuration(job, 0)).toBe('3m12s');
    const runningJob = as({ status: { active: 1, startTime: '2026-12-10T00:00:00Z' } });
    expect(col.jobStatus(runningJob)).toEqual({ text: 'Running', tone: 'warning' });
    expect(col.jobDuration(runningJob, Date.parse('2026-12-10T00:00:45Z'))).toBe('45s');
  });

  it('CronJob 的调度与上次调度', () => {
    const cj = as({ spec: { schedule: '0 2 * * *' }, status: { lastScheduleTime: '2026-12-10T02:00:00Z', active: [{}] } });
    expect(col.cronJobSchedule(cj)).toBe('0 2 * * *');
    expect(col.cronJobSuspend(cj)).toEqual({ text: 'False', tone: 'neutral' });
    expect(col.cronJobActive(cj)).toBe(1);
    expect(col.cronJobLastSchedule(cj)).toEqual({ time: '2026-12-10T02:00:00Z' });
  });
});

describe('Service、PVC、Node、Namespace、Event 的列', () => {
  it('Service 的类型、端口与外部 IP', () => {
    const svc = as({
      spec: {
        type: 'NodePort',
        clusterIP: '10.96.0.7',
        ports: [
          { port: 443, nodePort: 30443, protocol: 'TCP' },
          { port: 53, protocol: 'UDP' },
          { port: 80 },
        ],
      },
      status: { loadBalancer: { ingress: [{ ip: '1.2.3.4' }, { hostname: 'lb.example.com' }] } },
    });
    expect(col.serviceType(svc)).toBe('NodePort');
    expect(col.servicePorts(svc)).toBe('443:30443/TCP,53/UDP,80/TCP');
    expect(col.serviceExternalIP(svc)).toBe('1.2.3.4,lb.example.com');
    expect(col.serviceType(as({ spec: {} }))).toBe('ClusterIP');
    expect(col.servicePorts(as({ spec: {} }))).toBeUndefined();
  });

  it('PVC 的状态、容量与访问模式缩写', () => {
    const pvc = as({
      spec: { accessModes: ['ReadWriteOnce', 'ReadOnlyMany'], storageClassName: 'local-path' },
      status: { phase: 'Bound', capacity: { storage: '1Gi' } },
    });
    expect(col.pvcStatus(pvc)).toEqual({ text: 'Bound', tone: 'success' });
    expect(col.pvcCapacity(pvc)).toBe('1Gi');
    expect(col.pvcAccessModes(pvc)).toBe('RWO,ROX');
    expect(col.pvcStatus(as({ status: { phase: 'Pending' } }))).toEqual({ text: 'Pending', tone: 'warning' });
  });

  it('Node 的状态与角色', () => {
    const node = as({
      metadata: { name: 'n', labels: { 'node-role.kubernetes.io/control-plane': '', 'node-role.kubernetes.io/worker': '' } },
      spec: { unschedulable: true },
      status: { conditions: [{ type: 'Ready', status: 'True' }], addresses: [{ type: 'InternalIP', address: '10.0.0.1' }] },
    });
    expect(col.nodeStatus(node)).toEqual({ text: 'Ready,SchedulingDisabled', tone: 'warning' });
    expect(col.nodeRoles(node)).toBe('control-plane,worker');
    expect(col.nodeInternalIP(node)).toBe('10.0.0.1');
    expect(col.nodeRoles(as({ metadata: { name: 'n' } }))).toBeUndefined();
  });

  it('命名空间的企业空间/项目只对环境命名空间显示', () => {
    expect(
      col.namespaceProject(
        as({
          metadata: {
            name: 'x',
            labels: {
              'matrspace.com/project-environment': 'true',
              'matrspace.com/workspace': 'shop',
              'matrspace.com/project': 'web',
            },
          },
        }),
      ),
    ).toBe('shop/web');
    expect(col.namespaceProject(as({ metadata: { name: 'kube-system' } }))).toBeUndefined();
  });

  it('事件按最近发生时间倒序', () => {
    const a = as({ metadata: { name: 'a' }, lastTimestamp: '2026-12-10T01:00:00Z', type: 'Warning', count: 3 });
    const b = as({ metadata: { name: 'b', creationTimestamp: '2026-12-10T02:00:00Z' } });
    expect([a, b].sort(col.compareEventsDesc).map((e) => e.metadata.name)).toEqual(['b', 'a']);
    expect(col.eventType(a)).toEqual({ text: 'Warning', tone: 'warning' });
    expect(col.eventCount(a)).toBe(3);
    expect(col.eventCount(b)).toBe(1);
  });

  it('Ready 条件的单元格', () => {
    expect(col.readyConditionCell(undefined)).toEqual({ i18n: 'shell.status.unknown' });
    expect(
      col.readyConditionCell([{ type: 'Ready', status: 'False', reason: 'ProbeFailed', message: 'timeout', lastTransitionTime: '' }]),
    ).toEqual({ text: 'NotReady', tone: 'danger', title: 'ProbeFailed: timeout' });
  });
});
