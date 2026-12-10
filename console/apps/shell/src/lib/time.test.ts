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

import { formatDuration, formatRelativeTime, relativeParts } from './time';

const now = Date.parse('2026-12-10T08:00:00Z');

describe('相对时间', () => {
  it('取最大的整单位', () => {
    expect(relativeParts(3)).toEqual({ value: 0, unit: 'second' });
    expect(relativeParts(-30)).toEqual({ value: 0, unit: 'second' });
    expect(relativeParts(45)).toEqual({ value: 45, unit: 'second' });
    expect(relativeParts(150)).toEqual({ value: 2, unit: 'minute' });
    expect(relativeParts(3 * 3600 + 59)).toEqual({ value: 3, unit: 'hour' });
    expect(relativeParts(2 * 86400)).toEqual({ value: 2, unit: 'day' });
    expect(relativeParts(400 * 86400)).toEqual({ value: 1, unit: 'year' });
  });

  it('中英文', () => {
    expect(formatRelativeTime('2026-12-10T07:55:00Z', now, 'zh-CN')).toBe('5分钟前');
    expect(formatRelativeTime('2026-12-10T07:55:00Z', now, 'en')).toBe('5 minutes ago');
    expect(formatRelativeTime('2026-12-10T05:00:00Z', now, 'en')).toBe('3 hours ago');
    expect(formatRelativeTime('2026-12-10T08:00:02Z', now, 'en')).toBe('now');
  });

  it('缺失或无法解析时返回 undefined', () => {
    expect(formatRelativeTime(undefined, now, 'en')).toBeUndefined();
    expect(formatRelativeTime('', now, 'en')).toBeUndefined();
    expect(formatRelativeTime('not a time', now, 'en')).toBeUndefined();
  });
});

describe('耗时', () => {
  it('与 kubectl 的写法一致', () => {
    expect(formatDuration(-1)).toBe('0s');
    expect(formatDuration(45)).toBe('45s');
    expect(formatDuration(180)).toBe('3m');
    expect(formatDuration(192)).toBe('3m12s');
    expect(formatDuration(2 * 3600 + 5 * 60 + 9)).toBe('2h5m');
    expect(formatDuration(3 * 86400 + 4 * 3600)).toBe('3d4h');
    expect(formatDuration(86400)).toBe('1d');
  });
});
