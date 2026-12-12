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

import type { UserInfo } from './iam';
import { labelEnvironment, labelProject, labelProjectEnvironment, labelWorkspace } from './tenant';

/*
 * 模拟网关的种子数据：hub（集群 host），一个企业空间 shop、一个项目 storefront、它的 dev 环境命名空间
 * shop-storefront-dev，以及 hub 上常见的系统命名空间与工作负载；另有一个纳管集群 member-1，供“切换集群”
 * 的用例（长连接规格 W11、W12）。只用于测试与显式的模拟模式（PUBLIC_MATR_MOCK_API=true）。
 */

export const mockUser: UserInfo = {
  sub: 'matr:user:admin',
  name: 'admin',
  preferred_username: 'admin',
  displayName: '管理员',
  email: '',
  groups: ['matr:authenticated', 'matr:global:platform-admin'],
  globalRoles: ['platform-admin'],
};

/** 种子对象：hub 上的平台资源，与各集群（键为平台 Cluster 的名字）里的 Kubernetes 资源。 */
export interface MockSeed {
  hub: KubeObject[];
  clusters: Record<string, KubeObject[]>;
}

/** 模拟的纳管集群的名字。 */
export const mockMemberCluster = 'member-1';

type Obj = KubeObject & Record<string, unknown>;

export function mockSeed(now: number = Date.now()): MockSeed {
  const ago = (seconds: number) => new Date(now - seconds * 1000).toISOString().replace(/\.\d{3}Z$/, 'Z');
  const day = 86400;
  const meta = (name: string, namespace: string | undefined, age: number, extra: Record<string, unknown> = {}) => ({
    name,
    ...(namespace === undefined ? {} : { namespace }),
    creationTimestamp: ago(age),
    ...extra,
  });
  const ready = (reason = 'Probed') => ({
    type: 'Ready',
    status: 'True',
    reason,
    message: '',
    lastTransitionTime: ago(4 * day),
  });

  const hub: Obj[] = [
    {
      apiVersion: 'cluster.matrspace.com/v1alpha1',
      kind: 'Cluster',
      metadata: meta('host', undefined, 5 * day, { generation: 1 }),
      spec: {
        type: 'Hub',
        clusterID: 'c-3f2a9d1e',
        displayName: 'hub',
        description: '',
        impersonation: { mode: 'Constrained' },
      },
      status: {
        observedGeneration: 1,
        kubernetesVersion: 'v1.36.6',
        nodeCount: 1,
        readyNodeCount: 1,
        lastProbeTime: ago(20),
        conditions: [ready()],
      },
    },
    {
      apiVersion: 'cluster.matrspace.com/v1alpha1',
      kind: 'Cluster',
      metadata: meta(mockMemberCluster, undefined, 2 * day, { generation: 1 }),
      spec: {
        type: 'Managed',
        clusterID: 'c-8b41e07c',
        displayName: 'member-1',
        description: '',
        impersonation: { mode: 'Constrained' },
      },
      status: {
        observedGeneration: 1,
        kubernetesVersion: 'v1.35.4',
        nodeCount: 1,
        readyNodeCount: 1,
        lastProbeTime: ago(15),
        conditions: [ready()],
      },
    },
    {
      apiVersion: 'tenant.matrspace.com/v1alpha1',
      kind: 'Workspace',
      metadata: meta('shop', undefined, 3 * day),
      spec: { displayName: '商城', description: '线上商城的各个应用' },
      status: { namespace: 'matr-ws-shop', conditions: [ready('Reconciled')] },
    },
    {
      apiVersion: 'tenant.matrspace.com/v1alpha1',
      kind: 'Project',
      metadata: meta('storefront', 'matr-ws-shop', 3 * day),
      spec: {
        displayName: '店面',
        description: '',
        environments: [{ name: 'dev', cluster: 'host', namespace: 'shop-storefront-dev' }],
      },
      status: {
        conditions: [ready('Reconciled')],
        environments: [{ name: 'dev', cluster: 'host', namespace: 'shop-storefront-dev', phase: 'Ready', message: '' }],
      },
    },
    {
      apiVersion: 'iam.matrspace.com/v1alpha1',
      kind: 'User',
      metadata: meta('admin', undefined, 5 * day),
      spec: { displayName: '管理员', email: '', disabled: false },
      status: { conditions: [ready('Reconciled')], lastLoginTime: ago(300) },
    },
    {
      apiVersion: 'iam.matrspace.com/v1alpha1',
      kind: 'User',
      metadata: meta('alice', undefined, 2 * day),
      spec: { displayName: 'Alice', email: 'alice@example.com', disabled: false },
      status: { conditions: [ready('Reconciled')] },
    },
    {
      apiVersion: 'iam.matrspace.com/v1alpha1',
      kind: 'User',
      metadata: meta('bob', undefined, day),
      spec: { displayName: '', email: '', disabled: true },
      status: { conditions: [ready('Reconciled')] },
    },
    {
      apiVersion: 'iam.matrspace.com/v1alpha1',
      kind: 'GlobalRoleBinding',
      metadata: meta('admin-platform-admin', undefined, 5 * day),
      spec: { roleRef: { name: 'platform-admin' }, subjects: [{ kind: 'User', name: 'admin' }] },
    },
    {
      apiVersion: 'iam.matrspace.com/v1alpha1',
      kind: 'GlobalRoleBinding',
      metadata: meta('alice-platform-viewer', undefined, 2 * day),
      spec: { roleRef: { name: 'platform-viewer' }, subjects: [{ kind: 'User', name: 'alice' }] },
    },
  ];

  const namespace = (name: string, labels: Record<string, string> = {}, age = 5 * day): Obj => ({
    apiVersion: 'v1',
    kind: 'Namespace',
    metadata: meta(name, undefined, age, { labels: { 'kubernetes.io/metadata.name': name, ...labels } }),
    spec: { finalizers: ['kubernetes'] },
    status: { phase: 'Active' },
  });

  /** 属主：控制它的工作负载（uid 用种子里约定的写法，与下面各工作负载的 uid 一致）。 */
  interface Owner {
    kind: string;
    name: string;
    uid?: string;
  }
  interface PodSpec {
    /** 容器：名字，或名字加镜像（不给镜像时用 image）。 */
    containers: (string | { name: string; image: string })[];
    image: string;
    ready?: boolean;
    restarts?: number;
    waiting?: string;
    /** 已正常结束（Job 的 Pod）。 */
    completed?: boolean;
    owner?: Owner;
    app?: string;
    labels?: Record<string, string>;
  }
  let ip = 10;
  const pod = (ns: string, name: string, spec: PodSpec, age = 4 * day): Obj => {
    ip += 1;
    const isReady = spec.completed !== true && (spec.ready ?? true);
    const containers = spec.containers.map((c) => (typeof c === 'string' ? { name: c, image: spec.image } : c));
    return {
      apiVersion: 'v1',
      kind: 'Pod',
      metadata: meta(name, ns, age, {
        labels: { ...(spec.app === undefined ? {} : { app: spec.app }), ...spec.labels },
        ...(spec.owner === undefined
          ? {}
          : {
              ownerReferences: [
                {
                  apiVersion: spec.owner.kind === 'Job' ? 'batch/v1' : 'apps/v1',
                  kind: spec.owner.kind,
                  name: spec.owner.name,
                  uid: spec.owner.uid ?? `uid-${spec.owner.name}`,
                  controller: true,
                },
              ],
            }),
      }),
      spec: { nodeName: 'matr-node-1', containers },
      status: {
        phase: spec.completed === true ? 'Succeeded' : 'Running',
        podIP: `10.244.0.${ip}`,
        conditions: [{ type: 'Ready', status: isReady ? 'True' : 'False' }],
        containerStatuses: containers.map((c) => ({
          name: c.name,
          image: c.image,
          ready: isReady,
          restartCount: spec.restarts ?? 0,
          state:
            spec.completed === true
              ? { terminated: { exitCode: 0, reason: 'Completed' } }
              : spec.waiting === undefined
                ? { running: { startedAt: ago(age - 10) } }
                : { waiting: { reason: spec.waiting, message: 'back-off 5m0s restarting failed container' } },
        })),
      },
    };
  };

  const podTemplate = (labels: Record<string, string>, containers: { name: string; image: string }[]) => ({
    metadata: { labels },
    spec: { containers },
  });

  /** Deployment 的 uid（ReplicaSet 的属主引用要用）。 */
  const deploymentUid = (ns: string, name: string) => `uid-deployment-${ns}-${name}`;

  const deployment = (
    ns: string,
    name: string,
    replicas: number,
    readyReplicas: number,
    image: string,
    extra: { revision?: number; changeCause?: string } = {},
  ): Obj => ({
    apiVersion: 'apps/v1',
    kind: 'Deployment',
    metadata: meta(name, ns, 4 * day, {
      uid: deploymentUid(ns, name),
      generation: 1,
      labels: { app: name },
      annotations: {
        'deployment.kubernetes.io/revision': String(extra.revision ?? 1),
        ...(extra.changeCause === undefined ? {} : { 'kubernetes.io/change-cause': extra.changeCause }),
      },
    }),
    spec: {
      replicas,
      selector: { matchLabels: { app: name } },
      template: podTemplate({ app: name }, [{ name, image }]),
    },
    status: {
      observedGeneration: 1,
      replicas,
      readyReplicas,
      updatedReplicas: replicas,
      availableReplicas: readyReplicas,
    },
  });

  /** Deployment 的一个历史版本：名字 <deployment>-<hash>，uid 为 uid-<名字>（种子里 Pod 的属主引用按此写）。 */
  const replicaSet = (
    ns: string,
    deploymentName: string,
    hash: string,
    revision: number,
    image: string,
    replicas: number,
    age: number,
    changeCause?: string,
  ): Obj => {
    const name = `${deploymentName}-${hash}`;
    const labels = { app: deploymentName, 'pod-template-hash': hash };
    return {
      apiVersion: 'apps/v1',
      kind: 'ReplicaSet',
      metadata: meta(name, ns, age, {
        uid: `uid-${name}`,
        labels,
        annotations: {
          'deployment.kubernetes.io/revision': String(revision),
          'deployment.kubernetes.io/desired-replicas': String(replicas),
          ...(changeCause === undefined ? {} : { 'kubernetes.io/change-cause': changeCause }),
        },
        ownerReferences: [
          { apiVersion: 'apps/v1', kind: 'Deployment', name: deploymentName, uid: deploymentUid(ns, deploymentName), controller: true },
        ],
      }),
      spec: {
        replicas,
        selector: { matchLabels: labels },
        template: podTemplate(labels, [{ name: deploymentName, image }]),
      },
      status: { replicas, readyReplicas: replicas, availableReplicas: replicas, observedGeneration: 1 },
    };
  };

  /** StatefulSet、DaemonSet 的一个历史版本：data 是控制器写入的策略合并补丁。 */
  const controllerRevision = (
    ns: string,
    owner: Required<Owner>,
    hash: string,
    revision: number,
    template: Record<string, unknown>,
    age: number,
    selectorLabels: Record<string, string>,
  ): Obj => ({
    apiVersion: 'apps/v1',
    kind: 'ControllerRevision',
    metadata: meta(`${owner.name}-${hash}`, ns, age, {
      labels: { ...selectorLabels, 'controller.kubernetes.io/hash': hash },
      ownerReferences: [{ apiVersion: 'apps/v1', kind: owner.kind, name: owner.name, uid: owner.uid, controller: true }],
    }),
    revision,
    data: { spec: { template: { ...template, $patch: 'replace' } } },
  });

  const service = (ns: string, name: string, spec: Record<string, unknown>): Obj => ({
    apiVersion: 'v1',
    kind: 'Service',
    metadata: meta(name, ns, 4 * day),
    spec,
  });

  const env = 'shop-storefront-dev';
  const event = (
    ns: string,
    name: string,
    type: string,
    reason: string,
    kind: string,
    objName: string,
    message: string,
    age: number,
    count = 1,
  ): Obj => ({
    apiVersion: 'v1',
    kind: 'Event',
    metadata: meta(name, ns, age),
    type,
    reason,
    message,
    count,
    involvedObject: { kind, name: objName, namespace: ns },
    source: { component: 'kubelet' },
    firstTimestamp: ago(age),
    lastTimestamp: ago(Math.max(5, age - 30)),
  });

  const host: Obj[] = [
    {
      apiVersion: 'v1',
      kind: 'Node',
      metadata: meta('matr-node-1', undefined, 5 * day, {
        labels: {
          'kubernetes.io/hostname': 'matr-node-1',
          'kubernetes.io/arch': 'amd64',
          'node-role.kubernetes.io/control-plane': '',
        },
      }),
      spec: { podCIDR: '10.244.0.0/24' },
      status: {
        conditions: [
          { type: 'Ready', status: 'True', reason: 'KubeletReady', message: 'kubelet is posting ready status' },
        ],
        nodeInfo: {
          kubeletVersion: 'v1.36.6',
          osImage: 'Ubuntu 24.04.3 LTS',
          kernelVersion: '6.8.0-88-generic',
          containerRuntimeVersion: 'containerd://2.3.0',
          architecture: 'amd64',
        },
        addresses: [
          { type: 'InternalIP', address: '10.0.0.11' },
          { type: 'Hostname', address: 'matr-node-1' },
        ],
        capacity: { cpu: '8', memory: '16374304Ki', pods: '110' },
      },
    },
    namespace('default'),
    namespace('kube-system'),
    namespace('kube-public'),
    namespace('kube-node-lease'),
    namespace('matr-system'),
    namespace('matr-identity'),
    namespace('matr-ws-shop', { [labelWorkspace]: 'shop' }, 3 * day),
    namespace(
      env,
      {
        [labelProjectEnvironment]: 'true',
        [labelWorkspace]: 'shop',
        [labelProject]: 'storefront',
        [labelEnvironment]: 'dev',
      },
      3 * day,
    ),

    deployment('kube-system', 'coredns', 2, 2, 'registry.k8s.io/coredns/coredns:v1.13.1'),
    replicaSet('kube-system', 'coredns', '7db6d8ff4d', 1, 'registry.k8s.io/coredns/coredns:v1.13.1', 2, 4 * day),
    deployment('matr-system', 'matr-apiserver', 1, 1, 'ghcr.io/matrspace/matr-apiserver:v0.3.0-alpha.1'),
    replicaSet('matr-system', 'matr-apiserver', '6c9f8b7d5', 1, 'ghcr.io/matrspace/matr-apiserver:v0.3.0-alpha.1', 1, 4 * day),
    deployment('matr-system', 'matr-controller-manager', 1, 1, 'ghcr.io/matrspace/matr-controller-manager:v0.3.0-alpha.1'),
    replicaSet('matr-system', 'matr-controller-manager', '5d8c7f9b4', 1, 'ghcr.io/matrspace/matr-controller-manager:v0.3.0-alpha.1', 1, 4 * day),
    // web 有三个版本（1.27 → 1.28 → 1.29），供版本记录与回滚。
    deployment(env, 'web', 2, 2, 'nginx:1.29', { revision: 3, changeCause: 'kubectl set image deployment/web web=nginx:1.29' }),
    replicaSet(env, 'web', '6b8f4c9d7', 1, 'nginx:1.27', 0, 4 * day, 'kubectl create deployment web --image=nginx:1.27'),
    replicaSet(env, 'web', '7d5c8f6b9', 2, 'nginx:1.28', 0, 3 * day, 'kubectl set image deployment/web web=nginx:1.28'),
    replicaSet(env, 'web', '5f7d9c8b6', 3, 'nginx:1.29', 2, 2 * day, 'kubectl set image deployment/web web=nginx:1.29'),
    deployment(env, 'worker', 1, 0, 'busybox:1.37'),
    replicaSet(env, 'worker', '8c4b6d9f7', 1, 'busybox:1.37', 1, 3600),
    pod('kube-system', 'coredns-7db6d8ff4d-5kq2x', { containers: ['coredns'], image: 'registry.k8s.io/coredns/coredns:v1.13.1', app: 'coredns', labels: { 'pod-template-hash': '7db6d8ff4d' }, owner: { kind: 'ReplicaSet', name: 'coredns-7db6d8ff4d' } }),
    pod('kube-system', 'coredns-7db6d8ff4d-v8w9n', { containers: ['coredns'], image: 'registry.k8s.io/coredns/coredns:v1.13.1', app: 'coredns', labels: { 'pod-template-hash': '7db6d8ff4d' }, owner: { kind: 'ReplicaSet', name: 'coredns-7db6d8ff4d' } }),
    pod('kube-system', 'kube-apiserver-matr-node-1', { containers: ['kube-apiserver'], image: 'registry.k8s.io/kube-apiserver:v1.36.6' }, 5 * day),
    pod('kube-system', 'etcd-matr-node-1', { containers: ['etcd'], image: 'registry.k8s.io/etcd:3.6.6-0' }, 5 * day),
    pod('kube-system', 'cilium-x7k2p', { containers: ['cilium-agent'], image: 'quay.io/cilium/cilium:v1.20.0', labels: { 'k8s-app': 'cilium', 'controller-revision-hash': '6d8f5b7c9' }, owner: { kind: 'DaemonSet', name: 'cilium', uid: 'uid-daemonset-kube-system-cilium' } }, 5 * day),
    pod('matr-system', 'matr-apiserver-6c9f8b7d5-qwz8r', { containers: ['apiserver'], image: 'ghcr.io/matrspace/matr-apiserver:v0.3.0-alpha.1', app: 'matr-apiserver', labels: { 'pod-template-hash': '6c9f8b7d5' }, owner: { kind: 'ReplicaSet', name: 'matr-apiserver-6c9f8b7d5' } }),
    pod('matr-system', 'matr-controller-manager-5d8c7f9b4-m2n4p', { containers: ['manager'], image: 'ghcr.io/matrspace/matr-controller-manager:v0.3.0-alpha.1', app: 'matr-controller-manager', labels: { 'pod-template-hash': '5d8c7f9b4' }, owner: { kind: 'ReplicaSet', name: 'matr-controller-manager-5d8c7f9b4' } }),
    pod(env, 'web-5f7d9c8b6-2xkzq', { containers: ['web'], image: 'nginx:1.29', app: 'web', labels: { 'pod-template-hash': '5f7d9c8b6' }, owner: { kind: 'ReplicaSet', name: 'web-5f7d9c8b6' } }, 2 * day),
    pod(env, 'web-5f7d9c8b6-h8m4t', { containers: ['web'], image: 'nginx:1.29', app: 'web', restarts: 2, labels: { 'pod-template-hash': '5f7d9c8b6' }, owner: { kind: 'ReplicaSet', name: 'web-5f7d9c8b6' } }, 2 * day),
    pod(env, 'worker-8c4b6d9f7-p5r2w', { containers: ['worker'], image: 'busybox:1.37', app: 'worker', ready: false, restarts: 14, waiting: 'CrashLoopBackOff', labels: { 'pod-template-hash': '8c4b6d9f7' }, owner: { kind: 'ReplicaSet', name: 'worker-8c4b6d9f7' } }, 3600),
    pod(env, 'redis-0', { containers: [{ name: 'redis', image: 'redis:8.2' }, { name: 'exporter', image: 'oliver006/redis_exporter:v1.80.0' }], image: 'redis:8.2', app: 'redis', labels: { 'controller-revision-hash': 'redis-5d4f8b7c6', 'statefulset.kubernetes.io/pod-name': 'redis-0' }, owner: { kind: 'StatefulSet', name: 'redis', uid: `uid-statefulset-${env}-redis` } }, 2 * day),
    // redis 有两个版本（8.0 → 8.2）。
    {
      apiVersion: 'apps/v1',
      kind: 'StatefulSet',
      metadata: meta('redis', env, 3 * day, {
        uid: `uid-statefulset-${env}-redis`,
        generation: 2,
        annotations: { 'kubernetes.io/change-cause': 'upgrade redis to 8.2' },
      }),
      spec: {
        replicas: 1,
        serviceName: 'redis',
        selector: { matchLabels: { app: 'redis' } },
        template: podTemplate({ app: 'redis' }, [
          { name: 'redis', image: 'redis:8.2' },
          { name: 'exporter', image: 'oliver006/redis_exporter:v1.80.0' },
        ]),
      },
      status: {
        observedGeneration: 2,
        replicas: 1,
        readyReplicas: 1,
        updatedReplicas: 1,
        availableReplicas: 1,
        currentRevision: 'redis-5d4f8b7c6',
        updateRevision: 'redis-5d4f8b7c6',
      },
    },
    controllerRevision(
      env,
      { kind: 'StatefulSet', name: 'redis', uid: `uid-statefulset-${env}-redis` },
      '7b9c5d8f4',
      1,
      podTemplate({ app: 'redis' }, [
        { name: 'redis', image: 'redis:8.0' },
        { name: 'exporter', image: 'oliver006/redis_exporter:v1.80.0' },
      ]),
      3 * day,
      { app: 'redis' },
    ),
    controllerRevision(
      env,
      { kind: 'StatefulSet', name: 'redis', uid: `uid-statefulset-${env}-redis` },
      '5d4f8b7c6',
      2,
      podTemplate({ app: 'redis' }, [
        { name: 'redis', image: 'redis:8.2' },
        { name: 'exporter', image: 'oliver006/redis_exporter:v1.80.0' },
      ]),
      2 * day,
      { app: 'redis' },
    ),
    {
      apiVersion: 'apps/v1',
      kind: 'DaemonSet',
      metadata: meta('cilium', 'kube-system', 5 * day, { uid: 'uid-daemonset-kube-system-cilium' }),
      spec: {
        selector: { matchLabels: { 'k8s-app': 'cilium' } },
        template: podTemplate({ 'k8s-app': 'cilium' }, [{ name: 'cilium-agent', image: 'quay.io/cilium/cilium:v1.20.0' }]),
      },
      status: {
        desiredNumberScheduled: 1,
        currentNumberScheduled: 1,
        numberReady: 1,
        updatedNumberScheduled: 1,
        numberAvailable: 1,
      },
    },
    controllerRevision(
      'kube-system',
      { kind: 'DaemonSet', name: 'cilium', uid: 'uid-daemonset-kube-system-cilium' },
      '6d8f5b7c9',
      1,
      podTemplate({ 'k8s-app': 'cilium' }, [{ name: 'cilium-agent', image: 'quay.io/cilium/cilium:v1.20.0' }]),
      5 * day,
      { 'k8s-app': 'cilium' },
    ),
    {
      apiVersion: 'batch/v1',
      kind: 'Job',
      metadata: meta('db-migrate', env, 2 * day, { uid: 'uid-job-db-migrate' }),
      spec: {
        completions: 1,
        parallelism: 1,
        selector: { matchLabels: { 'batch.kubernetes.io/controller-uid': 'uid-job-db-migrate' } },
        template: podTemplate(
          { 'batch.kubernetes.io/controller-uid': 'uid-job-db-migrate', 'batch.kubernetes.io/job-name': 'db-migrate' },
          [{ name: 'migrate', image: 'ghcr.io/example/shop-migrate:1.4.0' }],
        ),
      },
      status: {
        succeeded: 1,
        startTime: ago(2 * day),
        completionTime: ago(2 * day - 42),
        conditions: [{ type: 'Complete', status: 'True' }],
      },
    },
    pod(env, 'db-migrate-x7k2p', {
      containers: ['migrate'],
      image: 'ghcr.io/example/shop-migrate:1.4.0',
      completed: true,
      labels: { 'batch.kubernetes.io/controller-uid': 'uid-job-db-migrate', 'batch.kubernetes.io/job-name': 'db-migrate' },
      owner: { kind: 'Job', name: 'db-migrate', uid: 'uid-job-db-migrate' },
    }, 2 * day),
    {
      apiVersion: 'batch/v1',
      kind: 'CronJob',
      metadata: meta('nightly-report', env, 2 * day),
      spec: { schedule: '0 2 * * *', suspend: false, jobTemplate: { spec: {} } },
      status: { lastScheduleTime: ago(6 * 3600) },
    },
    service('default', 'kubernetes', {
      type: 'ClusterIP',
      clusterIP: '10.96.0.1',
      ports: [{ name: 'https', port: 443, targetPort: 6443, protocol: 'TCP' }],
    }),
    service('kube-system', 'kube-dns', {
      type: 'ClusterIP',
      clusterIP: '10.96.0.10',
      ports: [
        { name: 'dns', port: 53, protocol: 'UDP' },
        { name: 'dns-tcp', port: 53, protocol: 'TCP' },
        { name: 'metrics', port: 9153, protocol: 'TCP' },
      ],
    }),
    service('matr-system', 'matr-apiserver', {
      type: 'NodePort',
      clusterIP: '10.96.120.7',
      ports: [{ name: 'https', port: 443, targetPort: 9443, nodePort: 30443, protocol: 'TCP' }],
    }),
    service(env, 'web', {
      type: 'ClusterIP',
      clusterIP: '10.96.33.21',
      selector: { app: 'web' },
      ports: [{ name: 'http', port: 80, targetPort: 80, protocol: 'TCP' }],
    }),
    service(env, 'redis', {
      type: 'ClusterIP',
      clusterIP: 'None',
      selector: { app: 'redis' },
      ports: [{ name: 'redis', port: 6379, protocol: 'TCP' }],
    }),
    {
      apiVersion: 'v1',
      kind: 'ConfigMap',
      metadata: meta('coredns', 'kube-system', 5 * day),
      data: { Corefile: '.:53 {\n    errors\n    health\n    kubernetes cluster.local in-addr.arpa ip6.arpa\n    forward . /etc/resolv.conf\n    cache 30\n}\n' },
    },
    {
      apiVersion: 'v1',
      kind: 'ConfigMap',
      metadata: meta('web-config', env, 2 * day),
      data: { 'app.properties': 'greeting=hello\nfeature.cart=true\n', 'LOG_LEVEL': 'info' },
    },
    {
      apiVersion: 'v1',
      kind: 'Secret',
      metadata: meta('db-credentials', env, 2 * day),
      type: 'Opaque',
      // username: shop，password: s3cr3t-密码
      data: { username: 'c2hvcA==', password: 'czNjcjN0LeWvhueggQ==' },
    },
    {
      apiVersion: 'v1',
      kind: 'Secret',
      metadata: meta('bootstrap-token-abcdef', 'kube-system', 5 * day),
      type: 'bootstrap.kubernetes.io/token',
      data: { 'token-id': 'YWJjZGVm' },
    },
    {
      apiVersion: 'v1',
      kind: 'PersistentVolumeClaim',
      metadata: meta('data-redis-0', env, 2 * day),
      spec: { accessModes: ['ReadWriteOnce'], storageClassName: 'local-path', volumeName: 'pvc-8f1c2a7e', resources: { requests: { storage: '1Gi' } } },
      status: { phase: 'Bound', capacity: { storage: '1Gi' }, accessModes: ['ReadWriteOnce'] },
    },
    // 一个 CRD 与它的对象，供通用资源浏览器与按发现结果“从 YAML 创建”（长连接规格 W13）。
    {
      apiVersion: 'apiextensions.k8s.io/v1',
      kind: 'CustomResourceDefinition',
      metadata: meta('widgets.example.com', undefined, 3 * day),
      spec: {
        group: 'example.com',
        names: { kind: 'Widget', listKind: 'WidgetList', plural: 'widgets', singular: 'widget', shortNames: ['wd'] },
        scope: 'Namespaced',
        versions: [
          {
            name: 'v1',
            served: true,
            storage: true,
            schema: { openAPIV3Schema: { type: 'object', 'x-kubernetes-preserve-unknown-fields': true } },
            additionalPrinterColumns: [
              { name: 'Color', type: 'string', jsonPath: '.spec.color' },
              { name: 'Size', type: 'integer', jsonPath: '.spec.size', priority: 1 },
              { name: 'Age', type: 'date', jsonPath: '.metadata.creationTimestamp' },
            ],
          },
        ],
      },
    },
    { apiVersion: 'example.com/v1', kind: 'Widget', metadata: meta('blue', env, day), spec: { color: 'blue', size: 3 } },
    { apiVersion: 'example.com/v1', kind: 'Widget', metadata: meta('green', 'default', 2 * day), spec: { color: 'green', size: 1 } },
    event(env, 'worker-8c4b6d9f7-p5r2w.1', 'Warning', 'BackOff', 'Pod', 'worker-8c4b6d9f7-p5r2w', 'Back-off restarting failed container worker in pod worker-8c4b6d9f7-p5r2w', 3500, 61),
    event(env, 'web-5f7d9c8b6-h8m4t.1', 'Normal', 'Pulled', 'Pod', 'web-5f7d9c8b6-h8m4t', 'Container image "nginx:1.29" already present on machine', 7200),
    event(env, 'web.1', 'Normal', 'ScalingReplicaSet', 'Deployment', 'web', 'Scaled up replica set web-5f7d9c8b6 from 1 to 2', 2 * day),
    event('kube-system', 'cilium-x7k2p.1', 'Normal', 'Started', 'Pod', 'cilium-x7k2p', 'Started container cilium-agent', 5 * day),
  ];

  const member: Obj[] = [
    {
      apiVersion: 'v1',
      kind: 'Node',
      metadata: meta('member-1-node-1', undefined, 2 * day, {
        labels: { 'kubernetes.io/hostname': 'member-1-node-1', 'kubernetes.io/arch': 'amd64', 'node-role.kubernetes.io/control-plane': '' },
      }),
      spec: { podCIDR: '10.245.0.0/24' },
      status: {
        conditions: [{ type: 'Ready', status: 'True', reason: 'KubeletReady', message: 'kubelet is posting ready status' }],
        nodeInfo: {
          kubeletVersion: 'v1.35.4',
          osImage: 'Rocky Linux 9.6 (Blue Onyx)',
          kernelVersion: '5.14.0-570.el9.x86_64',
          containerRuntimeVersion: 'containerd://2.3.0',
          architecture: 'amd64',
        },
        addresses: [
          { type: 'InternalIP', address: '10.0.0.12' },
          { type: 'Hostname', address: 'member-1-node-1' },
        ],
        capacity: { cpu: '4', memory: '8025012Ki', pods: '110' },
      },
    },
    namespace('default', {}, 2 * day),
    namespace('kube-system', {}, 2 * day),
    namespace('matr-system', {}, 2 * day),
    namespace('payments', {}, day),
    deployment('kube-system', 'coredns', 2, 2, 'registry.k8s.io/coredns/coredns:v1.12.1'),
    replicaSet('kube-system', 'coredns', '6f9d7c5b8', 1, 'registry.k8s.io/coredns/coredns:v1.12.1', 2, 2 * day),
    deployment('payments', 'api', 1, 1, 'ghcr.io/example/payments-api:2.4.0'),
    replicaSet('payments', 'api', '7c9b8d6f5', 1, 'ghcr.io/example/payments-api:2.4.0', 1, day),
    pod('kube-system', 'coredns-6f9d7c5b8-4tq7x', { containers: ['coredns'], image: 'registry.k8s.io/coredns/coredns:v1.12.1', app: 'coredns', labels: { 'pod-template-hash': '6f9d7c5b8' }, owner: { kind: 'ReplicaSet', name: 'coredns-6f9d7c5b8' } }, 2 * day),
    pod('kube-system', 'coredns-6f9d7c5b8-9wq2l', { containers: ['coredns'], image: 'registry.k8s.io/coredns/coredns:v1.12.1', app: 'coredns', labels: { 'pod-template-hash': '6f9d7c5b8' }, owner: { kind: 'ReplicaSet', name: 'coredns-6f9d7c5b8' } }, 2 * day),
    pod('payments', 'api-7c9b8d6f5-k2m8z', { containers: ['api'], image: 'ghcr.io/example/payments-api:2.4.0', app: 'api', labels: { 'pod-template-hash': '7c9b8d6f5' }, owner: { kind: 'ReplicaSet', name: 'api-7c9b8d6f5' } }, day),
    service('payments', 'api', {
      type: 'ClusterIP',
      clusterIP: '10.97.14.3',
      selector: { app: 'api' },
      ports: [{ name: 'http', port: 80, targetPort: 8080, protocol: 'TCP' }],
    }),
  ];

  return { hub, clusters: { host, [mockMemberCluster]: member } };
}
