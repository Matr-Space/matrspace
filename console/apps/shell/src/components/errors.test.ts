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

import { ApiError } from '@matrspace/sdk';
import { describe, expect, it } from 'vitest';

import { describeError, isConflict, isForbidden } from './errors';

describe('错误分类', () => {
  it('按状态码归类并保留原文', () => {
    expect(describeError(new ApiError(403, 'Forbidden', 'nope'))).toEqual({ kind: 'forbidden', status: 403, message: 'nope' });
    expect(describeError(new ApiError(404, 'NotFound', 'x')).kind).toBe('notFound');
    expect(describeError(new ApiError(409, 'Conflict', 'x')).kind).toBe('conflict');
    expect(describeError(new ApiError(422, 'Invalid', 'x')).kind).toBe('invalid');
    expect(describeError(new ApiError(401, 'Unauthorized', 'x')).kind).toBe('unauthorized');
    expect(describeError(new ApiError(503, 'ServiceUnavailable', 'x', 5))).toMatchObject({ kind: 'unavailable', retryAfter: 5 });
    expect(describeError(new ApiError(500, 'InternalError', 'x')).kind).toBe('other');
  });

  it('网络错误与其他错误', () => {
    expect(describeError(new TypeError('Failed to fetch'))).toEqual({ kind: 'network', message: 'Failed to fetch' });
    expect(describeError(new Error('boom'))).toEqual({ kind: 'other', message: 'boom' });
    expect(describeError('text')).toEqual({ kind: 'other', message: 'text' });
  });

  it('isForbidden 与 isConflict', () => {
    expect(isForbidden(new ApiError(403, '', ''))).toBe(true);
    expect(isForbidden(new Error('x'))).toBe(false);
    expect(isConflict(new ApiError(409, '', ''))).toBe(true);
  });
});
