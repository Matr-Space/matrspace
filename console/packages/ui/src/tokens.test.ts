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

import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import { describe, expect, it } from 'vitest';

import { designTokens, tokenVar } from './tokens';

const here = dirname(fileURLToPath(import.meta.url));
const tokensCss = readFileSync(join(here, 'styles', 'tokens.css'), 'utf8');

/** 取出 :root 第一段规则里声明的全部 --matr-* 变量名。 */
function declaredInRoot(css: string): Set<string> {
  const rootBlock = /:root\s*\{([^}]*)\}/.exec(css)?.[1] ?? '';
  return new Set(Array.from(rootBlock.matchAll(/(--matr-[a-z0-9-]+)\s*:/g), (m) => m[1] ?? ''));
}

describe('设计令牌', () => {
  const declared = declaredInRoot(tokensCss);
  const registered = new Set<string>(Object.values(designTokens));

  it('designTokens 登记的每个变量都在 tokens.css 的 :root 里有取值', () => {
    const missing = [...registered].filter((name) => !declared.has(name));
    expect(missing).toEqual([]);
  });

  it('tokens.css 的 :root 里声明的每个变量都登记在 designTokens 里', () => {
    const unregistered = [...declared].filter((name) => !registered.has(name));
    expect(unregistered).toEqual([]);
  });

  it('变量名一律以 --matr- 开头且不重复', () => {
    const names = Object.values(designTokens);
    expect(names.every((name) => name.startsWith('--matr-'))).toBe(true);
    expect(new Set(names).size).toBe(names.length);
  });

  it('tokenVar 生成 var() 引用', () => {
    expect(tokenVar('colorPrimary')).toBe('var(--matr-color-primary)');
  });
});
