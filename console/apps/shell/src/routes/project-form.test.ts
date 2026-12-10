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

import { hasErrors, projectFromForm, validateProjectForm, type ProjectForm } from './project-form';

const base: ProjectForm = {
  name: 'storefront',
  displayName: '店面',
  description: '',
  environments: [{ name: 'dev', cluster: 'host', namespace: '' }],
};

describe('创建项目的表单', () => {
  it('合法的表单没有错误', () => {
    expect(hasErrors(validateProjectForm('shop', base))).toBe(false);
  });

  it('名字、环境名、命名空间按 DNS 标签与保留名校验', () => {
    const errors = validateProjectForm('shop', {
      ...base,
      name: 'Store',
      environments: [
        { name: 'dev', cluster: 'host', namespace: 'kube-dev' },
        { name: 'dev', cluster: '', namespace: '' },
        { name: 'a-very-long-environment', cluster: 'host', namespace: 'default' },
      ],
    });
    expect(errors.name?.key).toBe('shell.validation.dnsLabel');
    expect(errors.environments[0]?.namespace?.key).toBe('shell.validation.reservedNamespace');
    expect(errors.environments[1]?.name?.key).toBe('shell.validation.duplicate');
    expect(errors.environments[1]?.cluster?.key).toBe('shell.validation.required');
    expect(errors.environments[2]?.name).toEqual({ key: 'shell.validation.tooLong', params: { max: 20 } });
    expect(errors.environments[2]?.namespace?.key).toBe('shell.validation.reservedNamespace');
    expect(hasErrors(errors)).toBe(true);
  });

  it('命名空间留空时检查默认名的长度', () => {
    const errors = validateProjectForm('w'.repeat(30), { ...base, name: 'p'.repeat(30) });
    expect(errors.environments[0]?.namespace?.key).toBe('shell.validation.defaultNamespaceTooLong');
  });

  it('环境至多 16 个', () => {
    const environments = Array.from({ length: 17 }, (_, i) => ({ name: `e${i}`, cluster: 'host', namespace: '' }));
    expect(validateProjectForm('shop', { ...base, environments }).environmentList?.key).toBe('shell.validation.tooMany');
  });

  it('生成 Project：留空的命名空间不写', () => {
    const project = projectFromForm('matr-ws-shop', {
      ...base,
      environments: [
        { name: 'dev', cluster: 'host', namespace: '' },
        { name: 'prod', cluster: 'host', namespace: 'shop-prod' },
      ],
    });
    expect(project.metadata).toEqual({ name: 'storefront', namespace: 'matr-ws-shop' });
    expect(project.spec?.environments).toEqual([
      { name: 'dev', cluster: 'host' },
      { name: 'prod', cluster: 'host', namespace: 'shop-prod' },
    ]);
  });
});
