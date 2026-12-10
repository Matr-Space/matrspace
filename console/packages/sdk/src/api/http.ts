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

/**
 * 控制台到网关的传输层。控制台与网关同源，浏览器只持有 HttpOnly 会话 cookie（总体设计 4.8；
 * RFC 0001 §6.2），所以这里只做同源请求：带 cookie、非安全方法带 CSRF 头、把 metav1.Status 解析成错误、
 * 401 交给宿主处理跳转、503 带出 Retry-After（集群没有隧道会话时，RFC 0002 §9.6）。
 */

import type { Status } from './types';

/**
 * CSRF 令牌所在的请求头（双重提交，RFC 0001 §6.2）。
 * 头名与 cookie 名按 RFC 0001 §6.2（决定 H-7）；网关一侧随过滤器链第 7 步实现。
 */
export const CSRF_HEADER_NAME = 'X-CSRF-Token';

/**
 * 双重提交所用 cookie 的名字：网关种下、脚本可读（不是 HttpOnly 的会话 cookie）。
 * 名字按 RFC 0001 §6.2（决定 H-7）。
 */
export const CSRF_COOKIE_NAME = '__Host-matr-csrf';

/** 不需要 CSRF 令牌的安全方法。 */
const SAFE_METHODS = new Set(['GET', 'HEAD', 'OPTIONS']);

/** 网关返回的错误：HTTP 状态码加 Kubernetes Status 里的 reason 与 message。 */
export class ApiError extends Error {
  /** HTTP 状态码。 */
  readonly status: number;
  /** Status.reason，例如 NotFound、Forbidden；响应体不是 Status 时为空串。 */
  readonly reason: string;
  /** Retry-After 的秒数；没有这个头时为 undefined。 */
  readonly retryAfter: number | undefined;

  constructor(status: number, reason: string, message: string, retryAfter?: number) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.reason = reason;
    this.retryAfter = retryAfter;
  }
}

export interface RequestOptions {
  /** 查询参数；值为 undefined 的项不出现。 */
  query?: Record<string, string | number | boolean | undefined>;
  /** 请求体，按 JSON 编码。 */
  body?: unknown;
  /** Content-Type；有请求体时默认 application/json。PATCH 按补丁类型填写，例如 application/merge-patch+json。 */
  contentType?: string;
  /** Accept；默认 application/json。读日志等文本响应时改为通配类型（日志接口不接受 text/plain）。 */
  accept?: string;
  signal?: AbortSignal;
}

/** 同源的网关客户端。 */
export interface HttpClient {
  /** 发出请求并把响应体按 JSON 解析；非 2xx 抛 ApiError。 */
  request<T>(method: string, path: string, options?: RequestOptions): Promise<T>;
  get<T>(path: string, options?: RequestOptions): Promise<T>;
  /**
   * 发出请求并返回原始响应，不解析响应体，供流式读取（例如 Pod 日志的 follow）。
   * 与 request 一样带 cookie 与 CSRF 头；非 2xx 同样抛 ApiError，401 同样交给宿主。
   */
  raw(method: string, path: string, options?: RequestOptions): Promise<Response>;
}

export interface HttpClientOptions {
  /** 替换 fetch，供测试使用；默认用全局的 fetch。 */
  fetch?: typeof fetch;
  /** CSRF 令牌所在的请求头，默认 CSRF_HEADER_NAME。 */
  csrfHeaderName?: string;
  /** 取 CSRF 令牌；默认读 CSRF_COOKIE_NAME 这个 cookie。 */
  csrfToken?: () => string | undefined;
  /** 收到 401 时调用，由宿主决定怎样跳转登录（插件不处理登录）。 */
  onUnauthorized?: (error: ApiError) => void;
}

/** 读一个 cookie 的值；不在浏览器里时返回 undefined。 */
function readCookie(name: string): string | undefined {
  if (typeof document === 'undefined') {
    return undefined;
  }
  for (const part of document.cookie.split(';')) {
    const [key, ...rest] = part.trim().split('=');
    if (key === name) {
      return decodeURIComponent(rest.join('='));
    }
  }
  return undefined;
}

/** 解析 Retry-After：秒数或 HTTP 日期。 */
function parseRetryAfter(value: string | null): number | undefined {
  if (value === null || value.trim() === '') {
    return undefined;
  }
  const seconds = Number(value);
  if (Number.isFinite(seconds)) {
    return Math.max(0, Math.round(seconds));
  }
  const date = Date.parse(value);
  return Number.isNaN(date) ? undefined : Math.max(0, Math.round((date - Date.now()) / 1000));
}

function isStatus(value: unknown): value is Status {
  return typeof value === 'object' && value !== null && (value as { kind?: unknown }).kind === 'Status';
}

async function toError(response: Response): Promise<ApiError> {
  const retryAfter = parseRetryAfter(response.headers.get('Retry-After'));
  let reason = '';
  let message = `${response.status} ${response.statusText}`.trim();
  if ((response.headers.get('Content-Type') ?? '').includes('json')) {
    try {
      const body: unknown = await response.json();
      if (isStatus(body)) {
        reason = body.reason ?? '';
        message = body.message ?? message;
      }
    } catch {
      // 响应体不是 JSON 时保留状态行。
    }
  }
  return new ApiError(response.status, reason, message, retryAfter);
}

function withQuery(path: string, query: RequestOptions['query']): string {
  if (query === undefined) {
    return path;
  }
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(query)) {
    if (value !== undefined) {
      params.set(key, String(value));
    }
  }
  const qs = params.toString();
  return qs === '' ? path : `${path}?${qs}`;
}

/** 创建同源的网关客户端。 */
export function createHttpClient(options: HttpClientOptions = {}): HttpClient {
  const doFetch = options.fetch ?? ((input: RequestInfo | URL, init?: RequestInit) => fetch(input, init));
  const csrfHeaderName = options.csrfHeaderName ?? CSRF_HEADER_NAME;
  const csrfToken = options.csrfToken ?? (() => readCookie(CSRF_COOKIE_NAME));

  async function raw(method: string, path: string, opts: RequestOptions = {}): Promise<Response> {
    const upper = method.toUpperCase();
    const headers = new Headers({ Accept: opts.accept ?? 'application/json' });
    let body: string | undefined;
    if (opts.body !== undefined) {
      headers.set('Content-Type', opts.contentType ?? 'application/json');
      body = JSON.stringify(opts.body);
    }
    if (!SAFE_METHODS.has(upper)) {
      const token = csrfToken();
      if (token !== undefined) {
        headers.set(csrfHeaderName, token);
      }
    }
    const response = await doFetch(withQuery(path, opts.query), {
      method: upper,
      headers,
      body,
      credentials: 'same-origin',
      signal: opts.signal,
    });
    if (!response.ok) {
      const error = await toError(response);
      if (response.status === 401) {
        options.onUnauthorized?.(error);
      }
      throw error;
    }
    return response;
  }

  async function request<T>(method: string, path: string, opts: RequestOptions = {}): Promise<T> {
    const response = await raw(method, path, opts);
    if (response.status === 204) {
      return undefined as T;
    }
    return (await response.json()) as T;
  }

  return {
    request,
    get: (path, opts) => request('GET', path, opts),
    raw,
  };
}
