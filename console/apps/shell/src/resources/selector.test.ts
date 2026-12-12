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
  labelSelectorString,
  matchesLabelSelector,
  matchesSelectorTerms,
  parseLabelSelector,
  type LabelSelector,
  type LabelSelectorRequirement,
} from './selector';

describe('labelSelectorString', () => {
  it.each<[string, LabelSelector, string | undefined]>([
    ['matchLabels', { matchLabels: { app: 'web', tier: 'fe' } }, 'app=web,tier=fe'],
    ['按键排序', { matchLabels: { z: '1', a: '2' } }, 'a=2,z=1'],
    ['In 的值排序', { matchExpressions: [{ key: 'env', operator: 'In', values: ['prod', 'dev'] }] }, 'env in (dev,prod)'],
    ['NotIn', { matchExpressions: [{ key: 'env', operator: 'NotIn', values: ['x'] }] }, 'env notin (x)'],
    ['Exists', { matchExpressions: [{ key: 'gpu', operator: 'Exists' }] }, 'gpu'],
    ['DoesNotExist', { matchExpressions: [{ key: 'gpu', operator: 'DoesNotExist' }] }, '!gpu'],
    [
      '混合，键带前缀',
      {
        matchLabels: { 'app.kubernetes.io/name': 'web' },
        matchExpressions: [{ key: 'controller-revision-hash', operator: 'Exists', values: [] }],
      },
      'app.kubernetes.io/name=web,controller-revision-hash',
    ],
    ['空选择器即全部', {}, ''],
    ['In 没有值', { matchExpressions: [{ key: 'a', operator: 'In', values: [] }] }, undefined],
    ['Exists 带了值', { matchExpressions: [{ key: 'a', operator: 'Exists', values: ['x'] }] }, undefined],
    ['未知运算符', { matchExpressions: [{ key: 'a', operator: 'Gt', values: ['1'] }] }, undefined],
  ])('%s', (_name, selector, expected) => {
    expect(labelSelectorString(selector)).toBe(expected);
  });

  it('没有选择器时返回 undefined', () => {
    expect(labelSelectorString(undefined)).toBeUndefined();
  });
});

describe('parseLabelSelector', () => {
  it.each<[string, Record<string, string>, boolean]>([
    ['app=web', { app: 'web' }, true],
    ['app==web', { app: 'web' }, true],
    ['app = web', { app: 'web' }, true],
    ['app!=web', { app: 'web' }, false],
    ['app!=web', {}, true],
    ['env in (dev,prod)', { env: 'prod' }, true],
    ['env in (dev, prod)', { env: 'qa' }, false],
    ['env notin (dev)', {}, true],
    ['env notin (dev)', { env: 'dev' }, false],
    ['gpu', { gpu: '' }, true],
    ['!gpu', { gpu: '' }, false],
    ['app=web,env in (a,b),!x', { app: 'web', env: 'b' }, true],
    ['', { any: 'thing' }, true],
  ])('%s 匹配 %o：%s', (text, labels, expected) => {
    const terms = parseLabelSelector(text);
    expect(terms).toBeDefined();
    expect(matchesSelectorTerms(labels, terms ?? [])).toBe(expected);
  });

  it.each(['app in (a,b', 'app in ()', 'a=b)', '=b', 'app=b=c', 'app in (a b)', '-bad', 'a,,b'])('不合法：%s', (text) => {
    expect(parseLabelSelector(text)).toBeUndefined();
  });
});

/** 确定性的伪随机数（mulberry32），失败时可复现。 */
function rng(seed: number) {
  let a = seed;
  return () => {
    a |= 0;
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

describe('双向核对（性质测试）', () => {
  const keys = ['app', 'tier', 'example.com/role', 'pod-template-hash'];
  const values = ['a', 'b', 'c-1', 'x.y'];
  const operators = ['In', 'NotIn', 'Exists', 'DoesNotExist'] as const;

  it('labelSelectorString 再解析的匹配结果，与按 LabelSelector 直接匹配一致', () => {
    const random = rng(20261212);
    const pick = <T,>(list: readonly T[]): T => list[Math.floor(random() * list.length)] as T;
    for (let i = 0; i < 2000; i += 1) {
      const matchLabels: Record<string, string> = {};
      for (let j = Math.floor(random() * 3); j > 0; j -= 1) {
        matchLabels[pick(keys)] = pick(values);
      }
      const matchExpressions: LabelSelectorRequirement[] = [];
      for (let j = Math.floor(random() * 3); j > 0; j -= 1) {
        const operator = pick(operators);
        const set = operator === 'In' || operator === 'NotIn' ? values.filter(() => random() < 0.5) : [];
        matchExpressions.push({
          key: pick(keys),
          operator,
          values: (operator === 'In' || operator === 'NotIn') && set.length === 0 ? [pick(values)] : set,
        });
      }
      const selector: LabelSelector = { matchLabels, matchExpressions };
      const labels: Record<string, string> = {};
      for (const key of keys) {
        if (random() < 0.6) {
          labels[key] = pick(values);
        }
      }
      const text = labelSelectorString(selector);
      expect(text).toBeDefined();
      const terms = parseLabelSelector(text ?? '');
      expect(terms, text).toBeDefined();
      expect(matchesSelectorTerms(labels, terms ?? []), `${text} ${JSON.stringify(labels)}`).toBe(
        matchesLabelSelector(labels, selector),
      );
    }
  });

  it('任意输入都不抛异常（解析不受信任的查询串）', () => {
    const random = rng(7);
    const alphabet = 'ab=!(), \tin notin-./_x9';
    for (let i = 0; i < 5000; i += 1) {
      let text = '';
      for (let j = Math.floor(random() * 24); j > 0; j -= 1) {
        text += alphabet.charAt(Math.floor(random() * alphabet.length));
      }
      expect(() => parseLabelSelector(text)).not.toThrow();
    }
  });
});
