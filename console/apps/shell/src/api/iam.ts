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

import type { Condition, KubeObject, ResourceRef } from '@matrspace/sdk';

/*
 * 外壳内部的用户与全局角色类型（iam.matrspace.com/v1alpha1），以及 /oauth/userinfo 的响应，不进 SDK。
 * 字段与 Go 一侧的 api/iam/v1alpha1 及 alpha.1 的前后端契约一致。
 * TODO(总体设计 4.1“契约”；RFC 0003 §9.3)：改由 CRD 的 OpenAPI 生成。
 */

const group = 'iam.matrspace.com';
const version = 'v1alpha1';

export const userResource: ResourceRef = { group, version, resource: 'users' };
export const globalRoleBindingResource: ResourceRef = { group, version, resource: 'globalrolebindings' };

/** 内置的全局角色。 */
export const builtinGlobalRoles = ['platform-admin', 'platform-viewer'] as const;

export interface User extends KubeObject {
  apiVersion: 'iam.matrspace.com/v1alpha1';
  kind: 'User';
  spec?: { displayName?: string; email?: string; disabled?: boolean };
  status?: {
    observedGeneration?: number;
    conditions?: Condition[];
    /** 契约里写了这个字段；Go 类型尚未定义时为空，控制台显示“—”。 */
    lastLoginTime?: string;
  };
}

export interface GlobalRoleBinding extends KubeObject {
  apiVersion: 'iam.matrspace.com/v1alpha1';
  kind: 'GlobalRoleBinding';
  spec: {
    roleRef: { name: string };
    subjects: { kind: 'User' | 'Group'; name: string }[];
  };
}

/** GET /oauth/userinfo 的响应（契约）。 */
export interface UserInfo {
  sub: string;
  name: string;
  preferred_username?: string;
  displayName?: string;
  email?: string;
  groups?: string[];
  globalRoles?: string[];
}

/** 顶栏显示的名字：显示名优先，其次登录名。 */
export function userDisplayName(user: UserInfo): string {
  return user.displayName !== undefined && user.displayName !== ''
    ? user.displayName
    : (user.preferred_username ?? user.name);
}

/** 由 GlobalRoleBinding 汇总出每个用户的全局角色（只计 kind 为 User 的主体），角色去重并排序。 */
export function globalRolesByUser(bindings: readonly GlobalRoleBinding[]): Map<string, string[]> {
  const roles = new Map<string, Set<string>>();
  for (const binding of bindings) {
    const role = binding.spec.roleRef.name;
    for (const subject of binding.spec.subjects) {
      if (subject.kind !== 'User') {
        continue;
      }
      const set = roles.get(subject.name) ?? new Set<string>();
      set.add(role);
      roles.set(subject.name, set);
    }
  }
  return new Map([...roles].map(([user, set]) => [user, [...set].sort()]));
}

/** 全局角色的 i18n 键；自定义角色返回 undefined，由调用方原样显示。 */
export function globalRoleKey(role: string): string | undefined {
  return (builtinGlobalRoles as readonly string[]).includes(role) ? `shell.role.${role}` : undefined;
}
