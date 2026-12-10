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

/*
 * 把请求错误归成几类，统一决定标题、说明与能否重试。纯函数，便于单测。
 */

export type ErrorKind =
  | 'unauthorized'
  | 'forbidden'
  | 'notFound'
  | 'conflict'
  | 'invalid'
  | 'unavailable'
  | 'network'
  | 'other';

export interface DescribedError {
  kind: ErrorKind;
  /** HTTP 状态码；网络错误与非请求错误没有。 */
  status?: number;
  /** 服务端（Status.message）或运行时给出的原文。 */
  message: string;
  /** 503 的 Retry-After 秒数。 */
  retryAfter?: number;
}

export function describeError(error: unknown): DescribedError {
  if (error instanceof ApiError) {
    const base = { status: error.status, message: error.message };
    switch (error.status) {
      case 401:
        return { kind: 'unauthorized', ...base };
      case 403:
        return { kind: 'forbidden', ...base };
      case 404:
        return { kind: 'notFound', ...base };
      case 409:
        return { kind: 'conflict', ...base };
      case 400:
      case 415:
      case 422:
        return { kind: 'invalid', ...base };
      case 502:
      case 503:
      case 504:
        return { kind: 'unavailable', ...base, retryAfter: error.retryAfter };
      default:
        return { kind: 'other', ...base };
    }
  }
  // fetch 在网络不通、被代理拒绝时抛 TypeError。
  if (error instanceof TypeError) {
    return { kind: 'network', message: error.message };
  }
  return { kind: 'other', message: error instanceof Error ? error.message : String(error) };
}

/** 是不是 403。 */
export function isForbidden(error: unknown): boolean {
  return error instanceof ApiError && error.status === 403;
}

/** 是不是 409（更新冲突、已存在）。 */
export function isConflict(error: unknown): boolean {
  return error instanceof ApiError && error.status === 409;
}
