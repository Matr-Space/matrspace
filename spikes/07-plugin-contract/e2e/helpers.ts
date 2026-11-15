import { appendFileSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import type { Page, Request } from '@playwright/test';
import pixelmatch from 'pixelmatch';
import { PNG } from 'pngjs';

const here = dirname(fileURLToPath(import.meta.url));
export const OUT = join(here, '..', 'out');

/** out/digests.tsv：名字 + 变体 → digest。 */
export function digest(name: string, variant: string): string {
  const rows = readFileSync(join(OUT, 'digests.tsv'), 'utf8').trim().split('\n').slice(1);
  for (const row of rows) {
    const [n, v, d] = row.split('\t');
    if (n === name && v === variant && d !== undefined) return d;
  }
  throw new Error(`no digest for ${name}/${variant}`);
}

export interface PluginState {
  name: string;
  digest: string;
  enabled?: boolean;
  suspended?: boolean;
  unavailable?: boolean;
}

export interface GatewayState {
  host?: string;
  plugins: PluginState[];
  cspReportOnlyStyle?: boolean;
  cspOff?: boolean;
}

/** 写网关的状态文件；网关每个请求都重新读它。 */
export function setState(state: GatewayState): void {
  writeFileSync(join(OUT, 'state.json'), JSON.stringify({ host: 'tw-4.3.5', ...state }, null, 2));
}

export function plugin(name: string, variant = 'default', extra: Partial<PluginState> = {}): PluginState {
  return { name, digest: digest(name, variant), ...extra };
}

export const path1 = () => [plugin('p1-list'), plugin('p1-form'), plugin('p1-cards')];

/** 记录一页的请求、控制台错误与未捕获异常。 */
export function observe(page: Page) {
  const requests: string[] = [];
  const failed: string[] = [];
  const consoleErrors: string[] = [];
  const pageErrors: string[] = [];
  const workers: string[] = [];
  page.on('worker', (w) => workers.push(new URL(w.url()).pathname));
  page.on('request', (r: Request) => requests.push(new URL(r.url()).pathname));
  page.on('requestfailed', (r: Request) => failed.push(`${new URL(r.url()).pathname} ${r.failure()?.errorText ?? ''}`));
  page.on('response', (r) => {
    if (r.status() >= 400) failed.push(`${new URL(r.url()).pathname} HTTP ${r.status()}`);
  });
  page.on('console', (m) => {
    if (m.type() === 'error') consoleErrors.push(m.text());
  });
  page.on('pageerror', (e) => pageErrors.push(`${e.name}: ${e.message}`));
  return { requests, failed, consoleErrors, pageErrors, workers };
}

export async function violations(page: Page) {
  return page.evaluate(() => window.__CSP_VIOLATIONS__ ?? []);
}

export async function waitHost(page: Page) {
  await page.waitForFunction(() => window.__SPIKE_HOST__?.ready === true);
}

/** 把结果追加到 out/logs/<名>.jsonl，报告引用。 */
export function record(name: string, value: unknown): void {
  mkdirSync(join(OUT, 'logs'), { recursive: true });
  appendFileSync(join(OUT, 'logs', `${name}.jsonl`), JSON.stringify(value) + '\n');
}

export interface DiffResult {
  width: number;
  height: number;
  diffPixels: number;
  ratio: number;
  sizeMismatch: boolean;
}

/** 逐像素比较两张 PNG（pixelmatch，阈值 0.1，忽略抗锯齿差异），差异图写到 diffPath。 */
export function comparePng(a: Buffer, b: Buffer, diffPath: string): DiffResult {
  const A = PNG.sync.read(a);
  const B = PNG.sync.read(b);
  const width = Math.max(A.width, B.width);
  const height = Math.max(A.height, B.height);
  const pad = (img: PNG) => {
    if (img.width === width && img.height === height) return img.data;
    const out = new PNG({ width, height });
    out.data.fill(0);
    PNG.bitblt(img, out, 0, 0, img.width, img.height, 0, 0);
    return out.data;
  };
  const diff = new PNG({ width, height });
  const diffPixels = pixelmatch(pad(A), pad(B), diff.data, width, height, { threshold: 0.1 });
  mkdirSync(dirname(diffPath), { recursive: true });
  if (diffPixels > 0) writeFileSync(diffPath, PNG.sync.write(diff));
  return { width, height, diffPixels, ratio: diffPixels / (width * height), sizeMismatch: A.width !== B.width || A.height !== B.height };
}

declare global {
  interface Window {
    __CSP_VIOLATIONS__?: { directive: string; blockedURI: string; sourceFile: string; line: number; sample: string; disposition: string }[];
    __SPIKE_HOST__?: { ready: boolean; plugins: string[]; failures: { name: string; reason: string }[]; react: unknown; sdkInstanceId: string; uiInstanceId: string; rejectedMessageKeys: string[] };
    __SPIKE_PLUGINS__?: Record<string, { react: unknown; sdkInstanceId: string; uiInstanceId: string }>;
    __SPIKE_LOADS__?: string[];
  }
}
