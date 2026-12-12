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
  createTargetFor,
  kindTable,
  lookupKind,
  manifestTemplates,
  parseManifests,
  parseSingleObject,
  planManifests,
  splitApiVersion,
  templateNames,
  toYaml,
} from './manifest';

const obj = (apiVersion: string, kind: string, name: string, namespace?: string): KubeObject => ({
  apiVersion,
  kind,
  metadata: { name, ...(namespace === undefined ? {} : { namespace }) },
});

describe('kind → 路径的映射', () => {
  it('拆开 apiVersion', () => {
    expect(splitApiVersion('v1')).toEqual({ group: '', version: 'v1' });
    expect(splitApiVersion('apps/v1')).toEqual({ group: 'apps', version: 'v1' });
    expect(splitApiVersion('rbac.authorization.k8s.io/v1')).toEqual({ group: 'rbac.authorization.k8s.io', version: 'v1' });
  });

  it('映射表里组与 kind 不重复', () => {
    const keys = kindTable.map((k) => `${k.group}/${k.kind}`);
    expect(new Set(keys).size).toBe(keys.length);
    expect(lookupKind('apps', 'Deployment')?.resource).toBe('deployments');
    expect(lookupKind('', 'Deployment')).toBeUndefined();
  });

  it('带命名空间的对象：命名空间取对象自己的，没有时取默认', () => {
    expect(createTargetFor(obj('apps/v1', 'Deployment', 'web', 'a'), { cluster: 'host', defaultNamespace: 'b' })).toEqual({
      ok: true,
      value: {
        ref: { cluster: 'host', group: 'apps', version: 'v1', resource: 'deployments', namespace: 'a' },
        display: 'Deployment/web',
      },
    });
    const target = createTargetFor(obj('v1', 'ConfigMap', 'c'), { cluster: 'host', defaultNamespace: 'b' });
    expect(target.ok && target.value.ref).toEqual({ cluster: 'host', group: '', version: 'v1', resource: 'configmaps', namespace: 'b' });
  });

  it('集群级对象不带命名空间；以对象的版本为准', () => {
    const target = createTargetFor(obj('rbac.authorization.k8s.io/v1', 'ClusterRole', 'r', 'ignored'), { cluster: 'host' });
    expect(target.ok && target.value.ref).toEqual({
      cluster: 'host',
      group: 'rbac.authorization.k8s.io',
      version: 'v1',
      resource: 'clusterroles',
    });
    const hpa = createTargetFor(obj('autoscaling/v1', 'HorizontalPodAutoscaler', 'h', 'n'), { cluster: 'host' });
    expect(hpa.ok && hpa.value.ref.version).toBe('v1');
  });

  it('未知 kind、平台资源、缺命名空间都给出明确错误', () => {
    expect(createTargetFor(obj('example.com/v1', 'Widget', 'w', 'n'), { cluster: 'host' })).toEqual({
      ok: false,
      error: { key: 'shell.manifest.unknownKind', params: { kind: 'Widget', apiVersion: 'example.com/v1' } },
    });
    expect(createTargetFor(obj('tenant.matrspace.com/v1alpha1', 'Project', 'p', 'n'), { cluster: 'host' })).toMatchObject({
      ok: false,
      error: { key: 'shell.manifest.platformKind' },
    });
    expect(createTargetFor(obj('v1', 'Service', 's'), { cluster: 'host' })).toEqual({
      ok: false,
      error: { key: 'shell.manifest.needNamespace', params: { object: 'Service/s' } },
    });
  });
});

describe('多文档 YAML', () => {
  it('按 --- 拆分，跳过空文档，JSON 也可以', () => {
    const text = `---
apiVersion: v1
kind: ConfigMap
metadata:
  name: a
---
# 只有注释的文档
---
{"apiVersion": "v1", "kind": "Service", "metadata": {"name": "b"}}
`;
    const parsed = parseManifests(text);
    expect(parsed.ok && parsed.value.map((o) => `${o.kind}/${o.metadata.name}`)).toEqual(['ConfigMap/a', 'Service/b']);
  });

  it('kind: List 展开成各项', () => {
    const parsed = parseManifests(
      'apiVersion: v1\nkind: List\nitems:\n  - {apiVersion: v1, kind: ConfigMap, metadata: {name: x}}\n  - {apiVersion: v1, kind: ConfigMap, metadata: {name: y}}\n',
    );
    expect(parsed.ok && parsed.value.map((o) => o.metadata.name)).toEqual(['x', 'y']);
  });

  it('语法错误、缺字段、空输入报出是第几个文档', () => {
    expect(parseManifests('')).toEqual({ ok: false, error: { key: 'shell.manifest.empty' } });
    expect(parseManifests('---\n# nothing\n')).toEqual({ ok: false, error: { key: 'shell.manifest.empty' } });
    const syntax = parseManifests('apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\n---\nkey: [unclosed\n');
    expect(!syntax.ok && syntax.error.key).toBe('shell.manifest.syntax');
    expect(!syntax.ok && syntax.error.params?.index).toBe(2);
    expect(parseManifests('- a\n- b\n')).toEqual({ ok: false, error: { key: 'shell.manifest.notObject', params: { index: 1 } } });
    expect(parseManifests('kind: ConfigMap\nmetadata: {name: a}\n')).toEqual({
      ok: false,
      error: { key: 'shell.manifest.missingKind', params: { index: 1 } },
    });
    expect(parseManifests('apiVersion: v1\nkind: ConfigMap\nmetadata: {}\n')).toEqual({
      ok: false,
      error: { key: 'shell.manifest.missingName', params: { index: 1 } },
    });
  });

  it('generateName 也算有名字', () => {
    const parsed = parseManifests('apiVersion: batch/v1\nkind: Job\nmetadata: {generateName: run-}\n');
    expect(parsed.ok).toBe(true);
  });

  it('计划：全部映射成功才返回；任何一个失败返回第一个错误', () => {
    const ok = planManifests(manifestTemplates.Deployment + '---\n' + manifestTemplates.Service, {
      cluster: 'host',
      defaultNamespace: 'shop-dev',
    });
    expect(ok.ok && ok.value.map((p) => p.target.display)).toEqual(['Deployment/web', 'Service/web']);
    const bad = planManifests(manifestTemplates.ConfigMap + '---\napiVersion: x/v1\nkind: Y\nmetadata: {name: z}\n', {
      cluster: 'host',
      defaultNamespace: 'n',
    });
    expect(!bad.ok && bad.error.key).toBe('shell.manifest.unknownKind');
  });

  it('模板都能解析、映射到集合路径，主对象是同名的 kind，且不写命名空间', () => {
    for (const name of templateNames) {
      const parsed = parseManifests(manifestTemplates[name]);
      expect(parsed.ok).toBe(true);
      const objects = parsed.ok ? parsed.value : [];
      expect(objects.at(-1)?.kind).toBe(name);
      for (const object of objects) {
        expect(object.metadata.namespace).toBeUndefined();
      }
      expect(planManifests(manifestTemplates[name], { cluster: 'host', defaultNamespace: 'n' }).ok).toBe(true);
    }
  });

  it('StatefulSet 模板带无头 Service，serviceName 指向它，不带 volumeClaimTemplates，单副本', () => {
    const parsed = parseManifests(manifestTemplates.StatefulSet);
    const [service, sts] = (parsed.ok ? parsed.value : []) as (KubeObject & { spec: Record<string, unknown> })[];
    expect(service?.kind).toBe('Service');
    expect(service?.spec.clusterIP).toBe('None');
    expect(sts?.spec.serviceName).toBe(service?.metadata.name);
    expect(sts?.spec.replicas).toBe(1);
    expect(sts?.spec.volumeClaimTemplates).toBeUndefined();
    expect((sts?.spec.selector as { matchLabels: unknown }).matchLabels).toEqual(service?.spec.selector);
  });

  it('Secret 模板是 Opaque，值写在 stringData（由服务端编码）', () => {
    const parsed = parseSingleObject(manifestTemplates.Secret);
    expect(parsed.ok && parsed.value).toMatchObject({ kind: 'Secret', type: 'Opaque', stringData: { username: 'web' } });
    expect(parsed.ok && (parsed.value as { data?: unknown }).data).toBeUndefined();
  });

  it('只能编辑一个对象', () => {
    expect(parseSingleObject(manifestTemplates.Service + '---\n' + manifestTemplates.ConfigMap)).toEqual({
      ok: false,
      error: { key: 'shell.manifest.single' },
    });
  });
});

describe('YAML 序列化', () => {
  it('略去 managedFields，往返不变', () => {
    const object = {
      apiVersion: 'v1',
      kind: 'ConfigMap',
      metadata: { name: 'a', namespace: 'n', resourceVersion: '7', managedFields: [{ manager: 'kubectl' }] },
      data: { 'app.properties': 'a=1\nb=2\n', on: 'yes', port: '8080' },
    };
    const text = toYaml(object);
    expect(text).not.toContain('managedFields');
    const parsed = parseSingleObject(text);
    const { managedFields: _ignored, ...metadata } = object.metadata;
    expect(parsed.ok && parsed.value).toEqual({ ...object, metadata });
  });
});
