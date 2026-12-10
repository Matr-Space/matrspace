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

import { describe, expect, it, vi } from 'vitest';

import { ApiError, createHttpClient, CSRF_HEADER_NAME } from './http';

function jsonResponse(status: number, body: unknown, headers: Record<string, string> = {}): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json', ...headers },
  });
}

describe('同源的网关客户端', () => {
  it('GET 带 cookie 与 Accept，不带 CSRF 头；查询参数跳过 undefined', async () => {
    const fetchMock = vi.fn(() => Promise.resolve(jsonResponse(200, { ok: true })));
    const http = createHttpClient({ fetch: fetchMock, csrfToken: () => 'tok' });
    await expect(http.get('/apis/x', { query: { limit: 10, continue: undefined } })).resolves.toEqual({ ok: true });

    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe('/apis/x?limit=10');
    expect(init.credentials).toBe('same-origin');
    const headers = new Headers(init.headers);
    expect(headers.get('Accept')).toBe('application/json');
    expect(headers.has(CSRF_HEADER_NAME)).toBe(false);
  });

  it('非安全方法带 CSRF 头（双重提交）与 JSON 请求体', async () => {
    const fetchMock = vi.fn(() => Promise.resolve(jsonResponse(201, {})));
    const http = createHttpClient({ fetch: fetchMock, csrfToken: () => 'tok' });
    await http.request('post', '/apis/x', { body: { a: 1 } });

    const [, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    const headers = new Headers(init.headers);
    expect(init.method).toBe('POST');
    expect(headers.get(CSRF_HEADER_NAME)).toBe('tok');
    expect(headers.get('Content-Type')).toBe('application/json');
    expect(init.body).toBe('{"a":1}');
  });

  it('把 Status 解析成 ApiError；401 交给宿主', async () => {
    const onUnauthorized = vi.fn();
    const http = createHttpClient({
      fetch: () => Promise.resolve(jsonResponse(401, { kind: 'Status', apiVersion: 'v1', reason: 'Unauthorized', message: 'login' })),
      onUnauthorized,
    });
    const error = await http.get('/apis/x').catch((e: unknown) => e);
    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({ status: 401, reason: 'Unauthorized', message: 'login' });
    expect(onUnauthorized).toHaveBeenCalledTimes(1);
  });

  it('集群没有隧道会话时的 503 带出 Retry-After（RFC 0002 §9.6）', async () => {
    const http = createHttpClient({
      fetch: () =>
        Promise.resolve(
          jsonResponse(503, { kind: 'Status', apiVersion: 'v1', reason: 'ServiceUnavailable', message: 'no session' }, { 'Retry-After': '5' }),
        ),
    });
    await expect(http.get('/clusters/prod-1/api/v1/pods')).rejects.toMatchObject({ status: 503, retryAfter: 5 });
  });

  it('raw 返回原始响应，Accept 可改；非 2xx 同样抛 ApiError', async () => {
    const fetchMock = vi.fn(() => Promise.resolve(new Response('line\n', { status: 200 })));
    const http = createHttpClient({ fetch: fetchMock });
    const response = await http.raw('GET', '/clusters/host/api/v1/namespaces/a/pods/b/log', { accept: 'text/plain' });
    expect(await response.text()).toBe('line\n');
    const [, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(new Headers(init.headers).get('Accept')).toBe('text/plain');

    const failing = createHttpClient({
      fetch: () => Promise.resolve(jsonResponse(403, { kind: 'Status', apiVersion: 'v1', reason: 'Forbidden', message: 'no' })),
    });
    await expect(failing.raw('GET', '/x')).rejects.toMatchObject({ status: 403, reason: 'Forbidden' });
  });

  it('PATCH 用调用方给的 Content-Type；204 返回 undefined', async () => {
    const fetchMock = vi.fn(() => Promise.resolve(new Response(null, { status: 204 })));
    const http = createHttpClient({ fetch: fetchMock, csrfToken: () => 'tok' });
    await expect(
      http.request('PATCH', '/x', { body: { spec: { replicas: 1 } }, contentType: 'application/merge-patch+json' }),
    ).resolves.toBeUndefined();
    const [, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(new Headers(init.headers).get('Content-Type')).toBe('application/merge-patch+json');
  });

  it('响应体不是 Status 时保留状态行', async () => {
    const http = createHttpClient({ fetch: () => Promise.resolve(new Response('oops', { status: 502, statusText: 'Bad Gateway' })) });
    await expect(http.get('/x')).rejects.toMatchObject({ status: 502, reason: '', message: '502 Bad Gateway' });
  });
});
