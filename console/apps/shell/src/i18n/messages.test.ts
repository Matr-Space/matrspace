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

import { supportedLocales } from '@matrspace/sdk';
import { describe, expect, it } from 'vitest';

import { builtinGlobalRoles } from '../api/iam';
import { clusterTypes } from '../api/cluster';
import { builtinNav, builtinNavGroups } from '../builtin';
import { browsableResources, resourceTitleKey } from '../resources/kinds';
import type { SkipReason } from '../resources/rollout';
import { detectLocale } from './locale';
import { shellMessages } from './messages';

describe('外壳的消息表', () => {
  const zhKeys = Object.keys(shellMessages['zh-CN']).sort();

  it('每种受支持的语言都有消息表，键一一对应', () => {
    for (const locale of supportedLocales) {
      expect(Object.keys(shellMessages[locale]).sort()).toEqual(zhKeys);
    }
  });

  it('键一律以 shell. 开头，文本不为空', () => {
    for (const locale of supportedLocales) {
      for (const [key, text] of Object.entries(shellMessages[locale])) {
        expect(key.startsWith('shell.')).toBe(true);
        expect(text.trim()).not.toBe('');
      }
    }
  });
});

describe('代码拼出的键都在消息表里', () => {
  const keys = new Set(Object.keys(shellMessages['zh-CN']));
  const expected = [
    ...builtinNav.map((item) => item.title),
    ...Object.values(builtinNavGroups),
    ...browsableResources.flatMap((kind) => [resourceTitleKey(kind.resource), ...kind.columns.map((c) => c.title)]),
    ...clusterTypes.map((type) => `shell.cluster.type.${type}`),
    ...builtinGlobalRoles.map((role) => `shell.role.${role}`),
    ...['unauthorized', 'forbidden', 'notFound', 'conflict', 'invalid', 'unavailable', 'network', 'other'].map(
      (kind) => `shell.error.${kind}`,
    ),
    ...(['paused', 'noHistory', 'notFound', 'alreadyCurrent'] satisfies SkipReason[]).map((reason) => `shell.rollback.skip.${reason}`),
  ];

  it.each(expected)('%s', (key) => {
    expect(keys.has(key)).toBe(true);
  });
});

describe('detectLocale', () => {
  it('用户选过的语言优先', () => {
    expect(detectLocale(['zh-CN'], 'en')).toBe('en');
  });

  it('忽略无效的已存值，按浏览器偏好选择', () => {
    expect(detectLocale(['en-US', 'zh-CN'], 'fr')).toBe('en');
    expect(detectLocale(['zh-TW'], null)).toBe('zh-CN');
  });

  it('没有可用偏好时用默认语言中文', () => {
    expect(detectLocale(['fr-FR'], null)).toBe('zh-CN');
    expect(detectLocale([], null)).toBe('zh-CN');
  });
});
