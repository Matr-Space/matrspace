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

import { renderHook } from '@testing-library/react';
import type { ReactNode } from 'react';
import { describe, expect, it } from 'vitest';

import { platformScope, ScopeProvider, useScope, type ScopeContextValue } from './scope';

function wrapperFor(value: ScopeContextValue) {
  return function Wrapper({ children }: { children: ReactNode }) {
    return <ScopeProvider value={value}>{children}</ScopeProvider>;
  };
}

describe('作用域上下文', () => {
  it('在 ScopeProvider 之外调用 useScope 时抛错', () => {
    expect(() => renderHook(() => useScope())).toThrow(/ScopeProvider/);
  });

  it('返回宿主提供的作用域', () => {
    const { result } = renderHook(() => useScope(), { wrapper: wrapperFor({ scope: platformScope }) });
    expect(result.current.scope).toEqual({ kind: 'platform' });
    expect(result.current.installedVersion).toBeUndefined();
  });

  it('项目作用域带环境与扩展的已装版本', () => {
    const value: ScopeContextValue = {
      scope: {
        kind: 'project',
        workspace: 'team-a',
        project: 'shop',
        environment: { cluster: 'member-a', namespace: 'shop-prod' },
      },
      installedVersion: '1.2.0',
    };
    const { result } = renderHook(() => useScope(), { wrapper: wrapperFor(value) });
    expect(result.current).toEqual(value);
  });
});
