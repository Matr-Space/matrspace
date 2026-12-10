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

import { isPlatformNavActive, scopeFromParams } from './scope';

describe('作用域', () => {
  it('由路由参数推出', () => {
    expect(scopeFromParams({})).toEqual({ kind: 'platform' });
    expect(scopeFromParams({ cluster: 'host' })).toEqual({ kind: 'cluster', cluster: 'host' });
    expect(scopeFromParams({ workspace: 'shop' })).toEqual({ kind: 'workspace', workspace: 'shop' });
    expect(scopeFromParams({ workspace: 'shop', project: 'web' })).toEqual({
      kind: 'project',
      workspace: 'shop',
      project: 'web',
    });
  });
});

describe('平台导航的当前项', () => {
  it('概览只在首页', () => {
    expect(isPlatformNavActive('/', '/')).toBe(true);
    expect(isPlatformNavActive('/', '/users')).toBe(false);
  });

  it('子页面也算，集群里的资源页不算', () => {
    expect(isPlatformNavActive('/clusters', '/clusters')).toBe(true);
    expect(isPlatformNavActive('/clusters', '/clusters/$cluster')).toBe(true);
    expect(isPlatformNavActive('/clusters', '/clusters/$cluster/$resource')).toBe(false);
    expect(isPlatformNavActive('/workspaces', '/workspaces/$workspace/projects/$project')).toBe(true);
    expect(isPlatformNavActive('/users', undefined)).toBe(false);
  });
});
