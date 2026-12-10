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

import { describe, expect, it } from 'vitest';

import {
  environmentRows,
  isEnvironmentNamespace,
  validateDnsLabel,
  validateEnvironmentNamespace,
  workspaceNamespace,
  type Project,
} from './tenant';

describe('名字校验', () => {
  it('DNS-1123 标签', () => {
    expect(validateDnsLabel('shop')).toBeUndefined();
    expect(validateDnsLabel('a-1')).toBeUndefined();
    expect(validateDnsLabel('')?.key).toBe('shell.validation.required');
    expect(validateDnsLabel('Shop')?.key).toBe('shell.validation.dnsLabel');
    expect(validateDnsLabel('-a')?.key).toBe('shell.validation.dnsLabel');
    expect(validateDnsLabel('a_b')?.key).toBe('shell.validation.dnsLabel');
    expect(validateDnsLabel('a'.repeat(64))).toEqual({ key: 'shell.validation.tooLong', params: { max: 63 } });
  });

  it('环境命名空间可以留空，不能是保留的', () => {
    expect(validateEnvironmentNamespace('')).toBeUndefined();
    expect(validateEnvironmentNamespace('shop-dev')).toBeUndefined();
    expect(validateEnvironmentNamespace('default')?.key).toBe('shell.validation.reservedNamespace');
    expect(validateEnvironmentNamespace('kube-x')?.key).toBe('shell.validation.reservedNamespace');
    expect(validateEnvironmentNamespace('matr-x')?.key).toBe('shell.validation.reservedNamespace');
  });
});

describe('企业空间与项目', () => {
  it('企业空间的命名空间：status 优先，否则按约定', () => {
    expect(workspaceNamespace('shop')).toBe('matr-ws-shop');
    expect(
      workspaceNamespace('shop', {
        apiVersion: 'tenant.matrspace.com/v1alpha1',
        kind: 'Workspace',
        metadata: { name: 'shop' },
        status: { namespace: 'custom' },
      }),
    ).toBe('custom');
  });

  it('环境行合并 spec 与 status，命名空间缺省取默认名', () => {
    const project: Project = {
      apiVersion: 'tenant.matrspace.com/v1alpha1',
      kind: 'Project',
      metadata: { name: 'web', namespace: 'matr-ws-shop' },
      spec: {
        environments: [
          { name: 'dev', cluster: 'host' },
          { name: 'prod', cluster: 'host', namespace: 'web-prod' },
        ],
      },
      status: {
        environments: [
          { name: 'prod', cluster: 'host', namespace: 'web-prod', phase: 'Ready' },
          { name: 'old', cluster: 'host', namespace: 'shop-web-old', phase: 'Pending' },
        ],
      },
    };
    expect(environmentRows('shop', project)).toEqual([
      { name: 'dev', cluster: 'host', namespace: 'shop-web-dev', phase: undefined, message: undefined },
      { name: 'prod', cluster: 'host', namespace: 'web-prod', phase: 'Ready', message: undefined },
      { name: 'old', cluster: 'host', namespace: 'shop-web-old', phase: 'Pending' },
    ]);
  });

  it('环境命名空间的标签', () => {
    expect(isEnvironmentNamespace({ 'matrspace.com/project-environment': 'true' })).toBe(true);
    expect(isEnvironmentNamespace({ 'matrspace.com/project-environment': 'false' })).toBe(false);
    expect(isEnvironmentNamespace(undefined)).toBe(false);
  });
});
