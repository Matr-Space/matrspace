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

import { afterEach, describe, expect, it, vi } from 'vitest';

import { loginUrl, redirectToLogin, resetRedirectForTest } from './login';

describe('登录页的地址', () => {
  it('then 带上当前的控制台页面与查询串', () => {
    expect(loginUrl('/console/clusters/host/pods', '?namespace=shop-dev')).toBe(
      `/login?then=${encodeURIComponent('/console/clusters/host/pods?namespace=shop-dev')}`,
    );
    expect(loginUrl('/console/')).toBe('/login?then=%2Fconsole%2F');
    expect(loginUrl('/console')).toBe('/login?then=%2Fconsole%2F');
  });

  it('不在控制台之下的路径回到控制台首页', () => {
    expect(loginUrl('/clusters/host/api/v1/pods')).toBe('/login?then=%2Fconsole%2F');
    expect(loginUrl('/consolex/evil')).toBe('/login?then=%2Fconsole%2F');
  });
});

describe('跳转登录', () => {
  afterEach(() => {
    resetRedirectForTest();
  });

  it('多个 401 只跳一次', () => {
    const assign = vi.fn();
    redirectToLogin({ pathname: '/console/users', search: '' }, assign);
    redirectToLogin({ pathname: '/console/users', search: '' }, assign);
    expect(assign).toHaveBeenCalledTimes(1);
    expect(assign).toHaveBeenCalledWith('/login?then=%2Fconsole%2Fusers');
  });
});
