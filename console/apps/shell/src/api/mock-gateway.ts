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

import type { AccessReviewAttributes, KubeObject, SelfSubjectAccessReview, Status } from '@matrspace/sdk';

import { splitApiVersion } from '../resources/manifest';
import { hubClusterName } from './cluster';
import type { UserInfo } from './iam';
import { matchesSelectorTerms, parseLabelSelector } from '../resources/selector';
import { defaultMockAuthorizer, forbiddenMessage, type MockAccessContext, type MockAuthorizer } from './mock-access';
import { collectWorkload, syncDaemonSet, syncDeployment, syncStatefulSet, type ControllerStore } from './mock-controllers';
import { mockSeed, mockUser, type MockSeed } from './mock-data';
import {
  aggregatedDiscovery,
  apiResourceList,
  findMockKind,
  findMockResource,
  legacyDiscovery,
  mockClusterResources,
  toTable,
  wantsAggregatedDiscovery,
  wantsTable,
} from './mock-discovery';
import { applyJsonPatch, mergePatch, PatchError, strategicMergePatch } from './mock-patch';
import {
  isEnvironmentNamespace,
  labelEnvironment,
  labelProject,
  labelProjectEnvironment,
  labelWorkspace,
  workspaceNamespacePrefix,
} from './tenant';

/*
 * 模拟网关：在浏览器里（或测试里）实现一个内存中的网关，以 fetch 的形式交给 SDK 的 createHttpClient。
 * 页面因此走与真实网关相同的路径：同源 HTTP 客户端、路径拼接、Status 解析与 401/403/409 的处理。
 *
 * 只在测试与显式的模拟开关（构建时 PUBLIC_MATR_MOCK_API=true）下使用；外壳默认用真实网关（app.tsx）。
 *
 * 模拟的行为按 v0.3.0-alpha.1 的前后端契约：
 * - /oauth/userinfo、/logout；非安全方法要带 X-CSRF-Token；
 * - /apis/<组>/<版本>/... 只放行 *.matrspace.com 的白名单组；
 * - /clusters/<集群>/... 的授权见 mock-access.ts：host（hub）按“hub 集群在成员路径上的权限”，成员集群
 *   member-1 上平台管理员是 cluster-admin；SelfSubjectAccessReview 由同一个授权函数回答；
 * - PUT 按 resourceVersion 检查冲突（409）；PATCH 接受 merge patch、JSON patch 与策略合并补丁（近似，见
 *   mock-patch.ts），补丁结果的 resourceVersion 与当前不等时 409；/scale 子资源改 spec.replicas；
 * - 工作负载的“控制器”：Deployment 的 ReplicaSet、StatefulSet 与 DaemonSet 的 ControllerRevision、Pod
 *   （mock-controllers.ts），供版本记录、回滚与容器组页签；labelSelector 支持完整的写法；
 * - 创建企业空间、项目时代替控制器补上 status 与命名空间；
 * - Pod 日志是 text/plain 的流，follow 时每秒追加一行，直到请求中止。
 */

const platformGroups = new Set([
  'iam.matrspace.com',
  'tenant.matrspace.com',
  'cluster.matrspace.com',
  'extension.matrspace.com',
  'delivery.matrspace.com',
  'ops.matrspace.com',
]);

/** hub 上的平台资源：组 → 资源 → kind 与作用范围。 */
const platformKinds: readonly { group: string; resource: string; kind: string; namespaced: boolean }[] = [
  { group: 'cluster.matrspace.com', resource: 'clusters', kind: 'Cluster', namespaced: false },
  { group: 'tenant.matrspace.com', resource: 'workspaces', kind: 'Workspace', namespaced: false },
  { group: 'tenant.matrspace.com', resource: 'projects', kind: 'Project', namespaced: true },
  { group: 'iam.matrspace.com', resource: 'users', kind: 'User', namespaced: false },
  { group: 'iam.matrspace.com', resource: 'globalroles', kind: 'GlobalRole', namespaced: false },
  { group: 'iam.matrspace.com', resource: 'globalrolebindings', kind: 'GlobalRoleBinding', namespaced: false },
];

const HUB = 'hub';

interface ResourceInfo {
  kind: string;
  namespaced: boolean;
}

/** 成员路径上的资源按模拟的 API 发现（mock-discovery.ts），含模拟的 CRD。 */
function resourceInfo(scope: string, group: string, resource: string): ResourceInfo | undefined {
  if (scope === HUB) {
    return platformKinds.find((k) => k.group === group && k.resource === resource);
  }
  return findMockResource(mockClusterResources(scope, hubClusterName), group, resource);
}

function resourceOfObject(scope: string, object: KubeObject): string | undefined {
  const { group } = splitApiVersion(object.apiVersion);
  if (scope === HUB) {
    return platformKinds.find((k) => k.group === group && k.kind === object.kind)?.resource;
  }
  return findMockKind(mockClusterResources(scope, hubClusterName), group, object.kind)?.resource;
}

/** 内存里的对象仓库。键：作用域（hub 或集群名）、组、资源、命名空间、名字。 */
export class MockStore implements ControllerStore {
  private readonly objects = new Map<string, KubeObject>();
  private revision = 1000;

  private static key(scope: string, group: string, resource: string, namespace: string, name: string): string {
    return [scope, group, resource, namespace, name].join('|');
  }

  nextRevision(): string {
    this.revision += 1;
    return String(this.revision);
  }

  currentRevision(): string {
    return String(this.revision);
  }

  /** 放入一个对象（按 apiVersion 与 kind 推出资源）；补上 uid 与 resourceVersion。 */
  add(scope: string, object: KubeObject): void {
    const resource = resourceOfObject(scope, object);
    if (resource === undefined) {
      throw new Error(`mock: unknown kind ${object.apiVersion} ${object.kind}`);
    }
    const { group } = splitApiVersion(object.apiVersion);
    this.set(scope, group, resource, object);
  }

  /** 对象没有 uid 时写入会给它的 uid（确定的，便于测试）。 */
  uidFor(scope: string, resource: string, object: KubeObject): string {
    return object.metadata.uid ?? `uid-${scope}-${resource}-${object.metadata.namespace ?? ''}-${object.metadata.name}`;
  }

  set(scope: string, group: string, resource: string, object: KubeObject): KubeObject {
    const stored = structuredClone(object);
    stored.metadata.uid = this.uidFor(scope, resource, stored);
    stored.metadata.resourceVersion = this.nextRevision();
    this.objects.set(MockStore.key(scope, group, resource, stored.metadata.namespace ?? '', stored.metadata.name), stored);
    return structuredClone(stored);
  }

  get(scope: string, group: string, resource: string, namespace: string | undefined, name: string): KubeObject | undefined {
    const object = this.objects.get(MockStore.key(scope, group, resource, namespace ?? '', name));
    return object === undefined ? undefined : structuredClone(object);
  }

  delete(scope: string, group: string, resource: string, namespace: string | undefined, name: string): boolean {
    return this.objects.delete(MockStore.key(scope, group, resource, namespace ?? '', name));
  }

  list(scope: string, group: string, resource: string, namespace?: string): KubeObject[] {
    const prefix = `${scope}|${group}|${resource}|`;
    const result: KubeObject[] = [];
    for (const [key, object] of this.objects) {
      if (key.startsWith(prefix) && (namespace === undefined || object.metadata.namespace === namespace)) {
        result.push(structuredClone(object));
      }
    }
    return result.sort(
      (a, b) =>
        (a.metadata.namespace ?? '').localeCompare(b.metadata.namespace ?? '') ||
        a.metadata.name.localeCompare(b.metadata.name),
    );
  }

  /** 删除某个命名空间里的全部对象。 */
  deleteNamespaceContents(scope: string, namespace: string): void {
    for (const [key, object] of [...this.objects]) {
      if (key.startsWith(`${scope}|`) && object.metadata.namespace === namespace) {
        this.objects.delete(key);
      }
    }
  }
}

export interface MockGatewayOptions {
  /** 未登录：全部请求返回 401。 */
  unauthenticated?: boolean;
  /** 当前用户；默认 admin（平台管理员）。 */
  user?: UserInfo;
  /** 替换种子数据。 */
  seed?: MockSeed;
  /** 每个请求的延迟（毫秒），在浏览器里看加载状态用；默认 0。 */
  latency?: number;
  /** follow 日志时追加一行的间隔（毫秒），默认 1000。 */
  logInterval?: number;
  /** 成员路径上的授权；默认 defaultMockAuthorizer（hub 按契约，成员集群按 cluster-admin）。 */
  authorize?: MockAuthorizer;
  /**
   * 只替换 SelfSubjectAccessReview 的回答，请求仍按 authorize 裁决：模拟自查说允许、服务端仍拒绝
   * （受限 impersonation 下 impersonator 的上限比用户的 RBAC 窄）。
   */
  review?: MockAuthorizer;
}

export interface MockGateway {
  fetch: typeof fetch;
  store: MockStore;
  /** 收到的请求（方法与路径，含查询串），供测试断言。 */
  requests: { method: string; url: string; body?: unknown }[];
}

function json(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

function statusResponse(code: number, reason: string, message: string): Response {
  const body: Status & { details?: unknown } = {
    kind: 'Status',
    apiVersion: 'v1',
    status: 'Failure',
    message,
    reason,
    code,
  };
  return json(code, body);
}

const verbs: Readonly<Record<string, string>> = { POST: 'create', PUT: 'update', PATCH: 'patch', DELETE: 'delete' };

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

/** UTF-8 字符串的 base64（浏览器与 Node 都有 btoa）。 */
function encodeBase64(text: string): string {
  let binary = '';
  for (const byte of new TextEncoder().encode(text)) {
    binary += String.fromCharCode(byte);
  }
  return btoa(binary);
}

/** 创建模拟网关。 */
export function createMockGateway(options: MockGatewayOptions = {}): MockGateway {
  const store = new MockStore();
  const seed = options.seed ?? mockSeed();
  for (const object of seed.hub) {
    store.add(HUB, object);
  }
  /** 模拟的集群：种子里有的那几个（host 即 hub 自己，另有成员集群 member-1 供“切换集群”）。 */
  const clusterNames = new Set(Object.keys(seed.clusters));
  for (const [cluster, objects] of Object.entries(seed.clusters)) {
    for (const object of objects) {
      store.add(cluster, object);
    }
  }
  const user = options.user ?? mockUser;
  const requests: MockGateway['requests'] = [];
  const logInterval = options.logInterval ?? 1000;

  const isEnvNamespace = (cluster: string, namespace: string | undefined) =>
    namespace !== undefined && isEnvironmentNamespace(store.get(cluster, '', 'namespaces', undefined, namespace)?.metadata.labels);
  const accessContext: MockAccessContext = { isEnvironmentNamespace: isEnvNamespace };
  const authorize = options.authorize ?? defaultMockAuthorizer;
  const review = options.review ?? authorize;

  /** SelfSubjectAccessReview：按 review 回答，不检查对象是否存在（与 kube-apiserver 一致）。 */
  function selfSubjectAccessReview(cluster: string, body: unknown): Response {
    const spec = isRecord(body) && isRecord(body.spec) && isRecord(body.spec.resourceAttributes) ? body.spec.resourceAttributes : undefined;
    if (spec === undefined || typeof spec.verb !== 'string' || typeof spec.resource !== 'string') {
      return statusResponse(400, 'BadRequest', 'spec.resourceAttributes is required');
    }
    const optional = (value: unknown) => (typeof value === 'string' && value !== '' ? value : undefined);
    const attrs: AccessReviewAttributes = {
      cluster,
      namespace: optional(spec.namespace),
      group: typeof spec.group === 'string' ? spec.group : '',
      resource: spec.resource,
      subresource: optional(spec.subresource),
      verb: spec.verb,
      name: optional(spec.name),
    };
    const allowed = review(attrs, accessContext);
    const result = {
      ...(body as SelfSubjectAccessReview),
      status: allowed ? { allowed: true, reason: 'mock: allowed' } : { allowed: false, reason: forbiddenMessage(user.name, attrs) },
    };
    return json(201, result);
  }

  /** 企业空间与项目的“控制器”：补 status，建命名空间。 */
  function reconcile(scope: string, resource: string, object: KubeObject): KubeObject {
    const now = new Date().toISOString().replace(/\.\d{3}Z$/, 'Z');
    const ready = { type: 'Ready', status: 'True', reason: 'Reconciled', message: '', lastTransitionTime: now };
    const o = object as KubeObject & Record<string, unknown>;
    if (scope === HUB && resource === 'workspaces') {
      const namespace = `${workspaceNamespacePrefix}${object.metadata.name}`;
      o.status = { namespace, conditions: [ready] };
      if (store.get('host', '', 'namespaces', undefined, namespace) === undefined) {
        store.add('host', {
          apiVersion: 'v1',
          kind: 'Namespace',
          metadata: { name: namespace, creationTimestamp: now, labels: { [labelWorkspace]: object.metadata.name } },
          status: { phase: 'Active' },
        } as KubeObject);
      }
    }
    if (scope === HUB && resource === 'projects') {
      const workspace = (object.metadata.namespace ?? '').slice(workspaceNamespacePrefix.length);
      const spec = (o.spec ?? {}) as { environments?: { name: string; cluster: string; namespace?: string }[] };
      const environments = (spec.environments ?? []).map((env) => {
        const namespace = env.namespace ?? `${workspace}-${object.metadata.name}-${env.name}`;
        if (!clusterNames.has(env.cluster)) {
          return { name: env.name, cluster: env.cluster, namespace, phase: 'Failed', message: `cluster "${env.cluster}" not found` };
        }
        if (store.get(env.cluster, '', 'namespaces', undefined, namespace) === undefined) {
          store.add(env.cluster, {
            apiVersion: 'v1',
            kind: 'Namespace',
            metadata: {
              name: namespace,
              creationTimestamp: now,
              labels: {
                [labelProjectEnvironment]: 'true',
                [labelWorkspace]: workspace,
                [labelProject]: object.metadata.name,
                [labelEnvironment]: env.name,
              },
            },
            status: { phase: 'Active' },
          } as KubeObject);
        }
        return { name: env.name, cluster: env.cluster, namespace, phase: 'Ready', message: '' };
      });
      o.status = { conditions: [ready], environments };
    }
    if (scope !== HUB && resource === 'deployments') {
      const replicas = ((o.spec ?? {}) as { replicas?: number }).replicas ?? 1;
      syncDeployment(store, scope, o);
      o.status = {
        observedGeneration: object.metadata.generation,
        replicas,
        readyReplicas: replicas,
        updatedReplicas: replicas,
        availableReplicas: replicas,
      };
    }
    if (scope !== HUB && resource === 'statefulsets') {
      syncStatefulSet(store, scope, o);
    }
    if (scope !== HUB && resource === 'secrets' && isRecord(o.stringData)) {
      // kube-apiserver 把 stringData 编码进 data（同名键以 stringData 为准），stringData 不落存储。
      const data: Record<string, unknown> = isRecord(o.data) ? { ...o.data } : {};
      for (const [key, value] of Object.entries(o.stringData)) {
        data[key] = encodeBase64(String(value));
      }
      o.data = data;
      delete o.stringData;
    }
    if (scope !== HUB && resource === 'daemonsets') {
      syncDaemonSet(store, scope, o);
    }
    return object;
  }

  /** 删除时的级联：命名空间连同其中的对象，企业空间连同项目与环境命名空间，项目连同环境命名空间。 */
  function cascade(scope: string, resource: string, object: KubeObject): void {
    if (scope !== HUB && (resource === 'deployments' || resource === 'statefulsets' || resource === 'daemonsets')) {
      collectWorkload(store, scope, object);
    }
    if (resource === 'namespaces') {
      store.deleteNamespaceContents(scope, object.metadata.name);
    }
    if (scope === HUB && resource === 'workspaces') {
      const namespace = `${workspaceNamespacePrefix}${object.metadata.name}`;
      for (const project of store.list(HUB, 'tenant.matrspace.com', 'projects', namespace)) {
        store.delete(HUB, 'tenant.matrspace.com', 'projects', namespace, project.metadata.name);
        cascade(HUB, 'projects', project);
      }
      store.delete('host', '', 'namespaces', undefined, namespace);
    }
    if (scope === HUB && resource === 'projects') {
      const workspace = (object.metadata.namespace ?? '').slice(workspaceNamespacePrefix.length);
      for (const cluster of clusterNames) {
        for (const ns of store.list(cluster, '', 'namespaces')) {
          const labels = ns.metadata.labels ?? {};
          if (labels[labelWorkspace] === workspace && labels[labelProject] === object.metadata.name) {
            store.delete(cluster, '', 'namespaces', undefined, ns.metadata.name);
            store.deleteNamespaceContents(cluster, ns.metadata.name);
          }
        }
      }
    }
  }

  function podLog(url: URL, signal: AbortSignal | null | undefined, pod: KubeObject): Response {
    const container = url.searchParams.get('container') ?? (pod as { spec?: { containers?: { name: string }[] } }).spec?.containers?.[0]?.name ?? '';
    const tail = Number(url.searchParams.get('tailLines') ?? '100');
    const follow = url.searchParams.get('follow') === 'true';
    const total = 60;
    const start = Date.now() - total * 5000;
    const line = (i: number, at: number) =>
      `${new Date(at).toISOString()} INFO [${container}] ${pod.metadata.name} handled request #${i} in ${(i * 7) % 90} ms`;
    const initial = Array.from({ length: total }, (_, i) => line(i + 1, start + i * 5000)).slice(-Math.max(0, tail));
    const encoder = new TextEncoder();
    let timer: ReturnType<typeof setInterval> | undefined;
    const stream = new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(encoder.encode(initial.map((l) => `${l}\n`).join('')));
        if (!follow) {
          controller.close();
          return;
        }
        let i = total;
        timer = setInterval(() => {
          i += 1;
          controller.enqueue(encoder.encode(`${line(i, Date.now())}\n`));
        }, logInterval);
        signal?.addEventListener('abort', () => {
          clearInterval(timer);
          controller.error(new DOMException('The operation was aborted.', 'AbortError'));
        });
      },
      cancel() {
        clearInterval(timer);
      },
    });
    return new Response(stream, { status: 200, headers: { 'Content-Type': 'text/plain; charset=utf-8' } });
  }

  function handle(method: string, url: URL, body: unknown, headers: Headers, signal?: AbortSignal | null): Response {
    if (options.unauthenticated === true) {
      return statusResponse(401, 'Unauthorized', 'Unauthorized');
    }
    if (method !== 'GET' && method !== 'HEAD' && (headers.get('X-CSRF-Token') ?? '') === '') {
      return statusResponse(403, 'Forbidden', 'CSRF token missing or invalid');
    }
    const path = url.pathname;
    if (path === '/oauth/userinfo' && method === 'GET') {
      return json(200, user);
    }
    if (path === '/logout' && method === 'POST') {
      return new Response(null, { status: 204 });
    }

    // 解析出作用域、组、版本与其余路径段。
    let scope: string;
    let group: string;
    let version: string;
    let segments: string[];
    const parts = path.split('/').slice(1).map(decodeURIComponent);
    if (parts[0] === 'apis') {
      scope = HUB;
      group = parts[1] ?? '';
      version = parts[2] ?? '';
      segments = parts.slice(3);
      if (!platformGroups.has(group)) {
        return statusResponse(403, 'Forbidden', `API group "${group}" is not served by the gateway`);
      }
    } else if (parts[0] === 'clusters') {
      scope = parts[1] ?? '';
      if (!clusterNames.has(scope)) {
        return statusResponse(404, 'NotFound', `clusters.cluster.matrspace.com "${scope}" not found`);
      }
      const rest = parts.slice(2);
      if (rest.join('/') === 'apis/authorization.k8s.io/v1/selfsubjectaccessreviews' && method === 'POST') {
        return selfSubjectAccessReview(scope, body);
      }
      if (rest[0] === 'version') {
        return json(200, { major: '1', minor: '36', gitVersion: 'v1.36.6', platform: 'linux/amd64' });
      }
      // API 发现（非资源路径，平台管理员与租户都可读）。
      const discovered = mockClusterResources(scope, hubClusterName);
      if (method === 'GET' && rest.length === 1 && (rest[0] === 'api' || rest[0] === 'apis')) {
        const core = rest[0] === 'api';
        return wantsAggregatedDiscovery(headers.get('Accept'))
          ? json(200, aggregatedDiscovery(discovered, core))
          : json(200, legacyDiscovery(discovered, core));
      }
      if (method === 'GET' && ((rest[0] === 'api' && rest.length === 2) || (rest[0] === 'apis' && rest.length === 3))) {
        const list = rest[0] === 'api' ? apiResourceList(discovered, '', rest[1] ?? '') : apiResourceList(discovered, rest[1] ?? '', rest[2] ?? '');
        return list === undefined ? statusResponse(404, 'NotFound', 'the server could not find the requested resource') : json(200, list);
      }
      if (rest[0] === 'api') {
        group = '';
        version = rest[1] ?? '';
        segments = rest.slice(2);
      } else if (rest[0] === 'apis') {
        group = rest[1] ?? '';
        version = rest[2] ?? '';
        segments = rest.slice(3);
      } else {
        return statusResponse(404, 'NotFound', 'the server could not find the requested resource');
      }
    } else {
      return statusResponse(404, 'NotFound', 'the server could not find the requested resource');
    }

    let namespace: string | undefined;
    if (segments[0] === 'namespaces' && segments.length >= 3) {
      namespace = segments[1];
      segments = segments.slice(2);
    }
    const [resource = '', name, subresource] = segments;
    const info = resourceInfo(scope, group, resource);
    if (info === undefined || version === '') {
      return statusResponse(404, 'NotFound', 'the server could not find the requested resource');
    }
    const groupResource = group === '' ? resource : `${resource}.${group}`;

    // 成员路径上的授权（mock-access.ts）。
    if (scope !== HUB) {
      const attrs: AccessReviewAttributes = {
        cluster: scope,
        namespace,
        group,
        resource,
        subresource,
        verb: verbs[method] ?? (name === undefined ? 'list' : 'get'),
        name,
      };
      if (!authorize(attrs, accessContext)) {
        return statusResponse(403, 'Forbidden', forbiddenMessage(user.name, attrs));
      }
    }

    if (info.namespaced && namespace === undefined && name !== undefined) {
      return statusResponse(404, 'NotFound', 'the server could not find the requested resource');
    }

    // 集合
    if (name === undefined) {
      if (method === 'GET') {
        const selector = parseLabelSelector(url.searchParams.get('labelSelector') ?? '');
        if (selector === undefined) {
          return statusResponse(400, 'BadRequest', `unable to parse requirement: ${url.searchParams.get('labelSelector') ?? ''}`);
        }
        const all = store
          .list(scope, group, resource, info.namespaced ? namespace : undefined)
          .filter((o) => matchesSelectorTerms(o.metadata.labels, selector));
        const limit = Number(url.searchParams.get('limit') ?? '0');
        const offset = Number(url.searchParams.get('continue') ?? '0');
        const items = limit > 0 ? all.slice(offset, offset + limit) : all;
        const more = limit > 0 && offset + limit < all.length;
        const listMeta = {
          resourceVersion: store.currentRevision(),
          ...(more ? { continue: String(offset + limit), remainingItemCount: all.length - offset - limit } : {}),
        };
        if (scope !== HUB && wantsTable(headers.get('Accept'))) {
          return json(200, toTable(resource, items, listMeta));
        }
        return json(200, {
          apiVersion: group === '' ? version : `${group}/${version}`,
          kind: `${info.kind}List`,
          metadata: listMeta,
          items,
        });
      }
      if (method === 'POST') {
        if (!isRecord(body) || !isRecord(body.metadata)) {
          return statusResponse(400, 'BadRequest', 'the body of the request was in an unknown format');
        }
        const object = structuredClone(body) as unknown as KubeObject;
        if (object.kind !== info.kind) {
          return statusResponse(400, 'BadRequest', `the API version in the data (${object.apiVersion}) does not match the expected API version`);
        }
        if (info.namespaced) {
          if (object.metadata.namespace !== undefined && object.metadata.namespace !== namespace) {
            return statusResponse(400, 'BadRequest', 'the namespace of the provided object does not match the namespace sent on the request');
          }
          object.metadata.namespace = namespace;
        }
        if (object.metadata.name === '') {
          if ((object.metadata.generateName ?? '') === '') {
            return statusResponse(422, 'Invalid', `${info.kind} "" is invalid: metadata.name: Required value: name or generateName is required`);
          }
          object.metadata.name = `${object.metadata.generateName ?? ''}${Math.random().toString(36).slice(2, 7)}`;
        }
        if (!/^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$/.test(object.metadata.name)) {
          return statusResponse(422, 'Invalid', `${info.kind} "${object.metadata.name}" is invalid: metadata.name: Invalid value: "${object.metadata.name}": a lowercase RFC 1123 subdomain must consist of lower case alphanumeric characters, '-' or '.'`);
        }
        if (store.get(scope, group, resource, namespace, object.metadata.name) !== undefined) {
          return statusResponse(409, 'AlreadyExists', `${groupResource} "${object.metadata.name}" already exists`);
        }
        object.metadata.creationTimestamp = new Date().toISOString().replace(/\.\d{3}Z$/, 'Z');
        object.metadata.generation = 1;
        return json(201, store.set(scope, group, resource, reconcile(scope, resource, object)));
      }
      return statusResponse(405, 'MethodNotAllowed', `method ${method} is not supported on collections`);
    }

    const existing = store.get(scope, group, resource, namespace, name);
    if (existing === undefined) {
      return statusResponse(404, 'NotFound', `${groupResource} "${name}" not found`);
    }

    if (subresource === 'log' && resource === 'pods' && method === 'GET') {
      return podLog(url, signal, existing);
    }
    if (subresource === 'scale') {
      const spec = ((existing as { spec?: { replicas?: number } }).spec ?? {});
      const scale = () => ({
        apiVersion: 'autoscaling/v1',
        kind: 'Scale',
        metadata: { name, namespace, resourceVersion: existing.metadata.resourceVersion },
        spec: { replicas: spec.replicas ?? 1 },
        status: { replicas: spec.replicas ?? 1 },
      });
      if (method === 'GET') {
        return json(200, scale());
      }
      if (method === 'PATCH') {
        if (!(headers.get('Content-Type') ?? '').startsWith('application/merge-patch+json')) {
          return statusResponse(415, 'UnsupportedMediaType', 'the body of the request was in an unknown format');
        }
        const replicas = isRecord(body) && isRecord(body.spec) ? body.spec.replicas : undefined;
        if (typeof replicas !== 'number' || !Number.isInteger(replicas) || replicas < 0) {
          return statusResponse(422, 'Invalid', 'spec.replicas: Invalid value: must be greater than or equal to 0');
        }
        spec.replicas = replicas;
        const updated = { ...existing, spec } as KubeObject;
        updated.metadata.generation = (existing.metadata.generation ?? 1) + 1;
        store.set(scope, group, resource, reconcile(scope, resource, updated));
        return json(200, { ...scale(), spec: { replicas }, status: { replicas } });
      }
    }
    if (subresource !== undefined) {
      return statusResponse(404, 'NotFound', 'the server could not find the requested resource');
    }

    if (method === 'GET') {
      return scope !== HUB && wantsTable(headers.get('Accept')) ? json(200, toTable(resource, [existing], {})) : json(200, existing);
    }
    if (method === 'PUT') {
      if (!isRecord(body) || !isRecord(body.metadata)) {
        return statusResponse(400, 'BadRequest', 'the body of the request was in an unknown format');
      }
      const object = structuredClone(body) as unknown as KubeObject;
      if (object.metadata.name !== name) {
        return statusResponse(400, 'BadRequest', 'the name of the object does not match the name on the URL');
      }
      if (object.metadata.resourceVersion !== undefined && object.metadata.resourceVersion !== existing.metadata.resourceVersion) {
        return statusResponse(
          409,
          'Conflict',
          `Operation cannot be fulfilled on ${groupResource} "${name}": the object has been modified; please apply your changes to the latest version and try again`,
        );
      }
      object.metadata.uid = existing.metadata.uid;
      object.metadata.namespace = existing.metadata.namespace;
      object.metadata.creationTimestamp = existing.metadata.creationTimestamp;
      object.metadata.generation = (existing.metadata.generation ?? 1) + 1;
      return json(200, store.set(scope, group, resource, reconcile(scope, resource, object)));
    }
    if (method === 'PATCH') {
      const contentType = (headers.get('Content-Type') ?? '').split(';')[0]?.trim() ?? '';
      let patched: KubeObject;
      try {
        if (contentType === 'application/merge-patch+json') {
          patched = mergePatch(existing, body) as KubeObject;
        } else if (contentType === 'application/json-patch+json') {
          patched = applyJsonPatch(existing, body) as KubeObject;
        } else if (contentType === 'application/strategic-merge-patch+json') {
          patched = strategicMergePatch(existing, body) as KubeObject;
        } else {
          return statusResponse(415, 'UnsupportedMediaType', `the body of the request was in an unknown format - accepted media types include: application/json-patch+json, application/merge-patch+json, application/strategic-merge-patch+json`);
        }
      } catch (error) {
        if (error instanceof PatchError) {
          return statusResponse(422, 'Invalid', error.message);
        }
        throw error;
      }
      if (!isRecord(patched) || !isRecord(patched.metadata)) {
        return statusResponse(422, 'Invalid', 'the patched object is not a Kubernetes object');
      }
      // 补丁可以带 resourceVersion（回滚的乐观并发项）：与当前不等时 409，与 kube-apiserver 一致。
      if (patched.metadata.resourceVersion !== undefined && patched.metadata.resourceVersion !== existing.metadata.resourceVersion) {
        return statusResponse(
          409,
          'Conflict',
          `Operation cannot be fulfilled on ${groupResource} "${name}": the object has been modified; please apply your changes to the latest version and try again`,
        );
      }
      patched.metadata.name = name;
      patched.metadata.namespace = existing.metadata.namespace;
      patched.metadata.uid = existing.metadata.uid;
      patched.metadata.generation = (existing.metadata.generation ?? 1) + 1;
      return json(200, store.set(scope, group, resource, reconcile(scope, resource, patched)));
    }
    if (method === 'DELETE') {
      store.delete(scope, group, resource, namespace, name);
      cascade(scope, resource, existing);
      return json(200, { kind: 'Status', apiVersion: 'v1', status: 'Success', details: { name, kind: resource } });
    }
    return statusResponse(405, 'MethodNotAllowed', `method ${method} is not supported`);
  }

  const mockFetch: typeof fetch = async (input, init) => {
    const request = input instanceof Request ? input : undefined;
    const href = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url;
    const url = new URL(href, 'http://mock.local');
    const method = (init?.method ?? request?.method ?? 'GET').toUpperCase();
    const headers = new Headers(init?.headers ?? request?.headers);
    const rawBody = init?.body;
    const body: unknown = typeof rawBody === 'string' && rawBody !== '' ? JSON.parse(rawBody) : undefined;
    requests.push({ method, url: url.pathname + url.search, body });
    if (options.latency !== undefined && options.latency > 0) {
      await new Promise((resolve) => setTimeout(resolve, options.latency));
    }
    if (init?.signal?.aborted === true) {
      throw new DOMException('The operation was aborted.', 'AbortError');
    }
    return handle(method, url, body, headers, init?.signal);
  };

  return { fetch: mockFetch, store, requests };
}
