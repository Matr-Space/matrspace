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

import { decodeBase64, MASK, maskSecret } from './secret';

describe('Secret', () => {
  it('base64 解码成 UTF-8', () => {
    expect(decodeBase64('c2hvcA==')).toBe('shop');
    expect(decodeBase64('czNjcjN0LeWvhueggQ==')).toBe('s3cr3t-密码');
    expect(decodeBase64('c2h v\ncA==')).toBe('shop');
    expect(decodeBase64('%%%')).toBeUndefined();
  });

  it('遮住 data 与 stringData 的值，不改原对象；不是 Secret 时原样返回', () => {
    const secret = {
      apiVersion: 'v1',
      kind: 'Secret',
      metadata: { name: 's' },
      data: { a: 'YQ==' },
      stringData: { b: 'plain' },
    };
    expect(maskSecret(secret)).toMatchObject({ data: { a: MASK }, stringData: { b: MASK } });
    expect(secret.data.a).toBe('YQ==');
    const cm = { apiVersion: 'v1', kind: 'ConfigMap', metadata: { name: 'c' } };
    expect(maskSecret(cm)).toBe(cm);
  });
});
