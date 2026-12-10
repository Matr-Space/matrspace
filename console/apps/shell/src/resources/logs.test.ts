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

import { appendLines, parseTailLines } from './logs';

describe('日志行缓冲', () => {
  it('追加，超过上限时丢掉最早的行并累计', () => {
    let state = { lines: [] as string[], dropped: 0 };
    state = appendLines(state, ['a', 'b'], 3);
    expect(state).toEqual({ lines: ['a', 'b'], dropped: 0 });
    state = appendLines(state, ['c', 'd', 'e'], 3);
    expect(state).toEqual({ lines: ['c', 'd', 'e'], dropped: 2 });
    state = appendLines(state, ['f'], 3);
    expect(state).toEqual({ lines: ['d', 'e', 'f'], dropped: 3 });
  });

  it('tailLines 只接受正整数', () => {
    expect(parseTailLines('500')).toBe(500);
    expect(parseTailLines(' 20 ')).toBe(20);
    expect(parseTailLines('0')).toBeUndefined();
    expect(parseTailLines('-1')).toBeUndefined();
    expect(parseTailLines('1.5')).toBeUndefined();
    expect(parseTailLines('')).toBeUndefined();
  });
});
