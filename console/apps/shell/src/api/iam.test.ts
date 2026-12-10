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

import { globalRoleKey, globalRolesByUser, userDisplayName, type GlobalRoleBinding } from './iam';

function binding(name: string, role: string, subjects: GlobalRoleBinding['spec']['subjects']): GlobalRoleBinding {
  return {
    apiVersion: 'iam.matrspace.com/v1alpha1',
    kind: 'GlobalRoleBinding',
    metadata: { name },
    spec: { roleRef: { name: role }, subjects },
  };
}

describe('全局角色汇总', () => {
  it('按用户汇总角色，去重排序，忽略 Group 主体', () => {
    const roles = globalRolesByUser([
      binding('a', 'platform-viewer', [{ kind: 'User', name: 'alice' }]),
      binding('b', 'platform-admin', [
        { kind: 'User', name: 'admin' },
        { kind: 'User', name: 'alice' },
        { kind: 'Group', name: 'ops' },
      ]),
      binding('c', 'platform-admin', [{ kind: 'User', name: 'admin' }]),
    ]);
    expect(Object.fromEntries(roles)).toEqual({
      alice: ['platform-admin', 'platform-viewer'],
      admin: ['platform-admin'],
    });
  });

  it('内置角色有 i18n 键，自定义角色没有', () => {
    expect(globalRoleKey('platform-admin')).toBe('shell.role.platform-admin');
    expect(globalRoleKey('auditor')).toBeUndefined();
  });

  it('显示名优先，其次登录名', () => {
    expect(userDisplayName({ sub: 's', name: 'admin', preferred_username: 'admin', displayName: '管理员' })).toBe('管理员');
    expect(userDisplayName({ sub: 's', name: 'admin', preferred_username: 'root', displayName: '' })).toBe('root');
    expect(userDisplayName({ sub: 's', name: 'admin' })).toBe('admin');
  });
});
