// RFC 0003 §9.5：插件产物不写死资源基路径，由宿主在运行时注入 /plugins/<名>/<digest>/，懒加载的分块与字体都从
// 这个路径取到。另核对 §9.2 的单例：插件拿到的 React、SDK、ui 是宿主的那一份。
import { readdirSync, readFileSync, statSync } from 'node:fs';
import { join } from 'node:path';

import { expect, test } from '@playwright/test';

import { digest, observe, OUT, path1, plugin, record, setState, violations, waitHost } from './helpers';

function walk(dir: string): string[] {
  return readdirSync(dir).flatMap((e) => {
    const p = join(dir, e);
    return statSync(p).isDirectory() ? walk(p) : [p];
  });
}

test('产物里没有写死的基路径', () => {
  const findings: Record<string, string[]> = {};
  for (const name of ['p1-list', 'p1-form', 'p1-cards']) {
    const d = digest(name, 'default');
    const files = walk(join(OUT, 'plugins', name, d)).filter((p) => /\.(js|css|json)$/.test(p));
    const hits = files.filter((f) => {
      const text = readFileSync(f, 'utf8');
      return text.includes('/plugins/') || text.includes(d.slice('sha256:'.length)) || text.includes('/console/');
    });
    findings[name] = hits.map((h) => h.slice(OUT.length));
  }
  record('basepath', { case: 'static-scan', findings });
  // plugin.json 的 files 里有每个文件的 sha256，但不含目录 digest，也不含基路径。
  for (const hits of Object.values(findings)) expect(hits).toEqual([]);
});

test('懒加载的分块、样式与字体都从 /plugins/<名>/<digest>/ 取到', async ({ page }) => {
  setState({ plugins: path1() });
  const o = observe(page);
  await page.goto('/console/widgets');
  await expect(page.getByRole('heading', { level: 1, name: 'Widgets' })).toBeVisible();
  await page.getByRole('link', { name: 'bravo' }).click();
  await expect(page.getByTestId('p1-detail-title')).toHaveText('bravo');
  await page.evaluate(() => document.fonts.ready);
  const base = `/plugins/p1-list/${encodeURIComponent(digest('p1-list', 'default'))}/`;
  const pluginReqs = o.requests.filter((p) => p.includes('/plugins/p1-list/'));
  const font = pluginReqs.filter((p) => p.endsWith('.woff2'));
  const css = pluginReqs.filter((p) => p.endsWith('.css'));
  const js = pluginReqs.filter((p) => p.endsWith('.js'));
  const fontLoaded = await page.evaluate(() => [...document.fonts].filter((f) => f.family.includes('p1-list-inter')).map((f) => f.status));
  record('basepath', { case: 'runtime', base, font, css, js, fontLoaded, failed: o.failed });
  expect(pluginReqs.every((p) => p.startsWith(base))).toBe(true);
  expect(font.length).toBe(1);
  expect(css.length).toBeGreaterThan(0);
  expect(js.length).toBeGreaterThanOrEqual(3);
  expect(fontLoaded).toContain('loaded');
  expect(o.failed).toEqual([]);
  expect(await violations(page)).toEqual([]);
});

test('同一份产物放在另一个 digest 路径下照样工作', async ({ page }) => {
  const copy = 'sha256:0000000000000000000000000000000000000000000000000000000000000000';
  setState({ plugins: [{ name: 'p1-list', digest: copy }] });
  const o = observe(page);
  await page.goto('/console/widgets/alpha');
  await expect(page.getByTestId('p1-detail-title')).toHaveText('alpha');
  await page.evaluate(() => document.fonts.ready);
  const pluginReqs = o.requests.filter((p) => p.includes('/plugins/'));
  record('basepath', { case: 'copy', pluginReqs: pluginReqs.length, sample: pluginReqs.slice(0, 4), failed: o.failed });
  expect(pluginReqs.every((p) => p.startsWith(`/plugins/p1-list/${encodeURIComponent(copy)}/`))).toBe(true);
  expect(o.failed).toEqual([]);
});

test('反例：Module Federation 的 getPublicPath 在 CSP 下不能用', async ({ page }) => {
  setState({ plugins: [plugin('p1-list', 'getpublicpath')] });
  const o = observe(page);
  await page.goto('/console/widgets');
  await waitHost(page);
  await page.waitForTimeout(1500);
  const v = await violations(page);
  const rendered = await page.getByRole('heading', { level: 1, name: 'Widgets' }).isVisible();
  record('basepath', { case: 'getPublicPath', rendered, violations: v, pageErrors: o.pageErrors, consoleErrors: o.consoleErrors.slice(0, 5), failed: o.failed });
  expect(v.some((x) => x.directive === 'script-src')).toBe(true);
});

test('单例：插件拿到的 React、SDK、ui 与宿主是同一实例', async ({ page }) => {
  setState({ plugins: path1() });
  const o = observe(page);
  await page.goto('/console/widgets');
  await expect(page.getByRole('heading', { level: 1, name: 'Widgets' })).toBeVisible();
  const nav = page.getByRole('navigation', { name: '主导航' });
  await nav.getByRole('link', { name: '创建部件' }).click();
  await expect(page.getByRole('heading', { level: 1, name: '创建部件' })).toBeVisible();
  await nav.getByRole('link', { name: '机群' }).click();
  await expect(page.getByRole('heading', { level: 1, name: '机群' })).toBeVisible();
  const report = await page.evaluate(() => {
    const host = window.__SPIKE_HOST__;
    const out: Record<string, unknown> = {};
    for (const [name, p] of Object.entries(window.__SPIKE_PLUGINS__ ?? {})) {
      out[name] = { sameReact: (p.react as { useState?: unknown }).useState === (host?.react as { useState?: unknown }).useState, sameSdk: p.sdkInstanceId === host?.sdkInstanceId, sameUi: p.uiInstanceId === host?.uiInstanceId };
    }
    // Module Federation 共享作用域里各模块登记了哪些版本、由谁提供。
    const share = (globalThis as unknown as { __FEDERATION__?: { __SHARE__?: Record<string, Record<string, Record<string, Record<string, { from?: string; loaded?: boolean }>>>> } }).__FEDERATION__?.__SHARE__ ?? {};
    const scopes: Record<string, string[]> = {};
    for (const inst of Object.values(share)) {
      for (const [, mods] of Object.entries(inst)) {
        for (const [mod, versions] of Object.entries(mods)) {
          scopes[mod] = [...new Set([...(scopes[mod] ?? []), ...Object.entries(versions).map(([v, s]) => `${v} from ${s.from ?? '?'}`)])];
        }
      }
    }
    return { plugins: out, scopes };
  });
  record('singletons', { case: 'default', ...report });
  for (const r of Object.values(report.plugins)) expect(r).toEqual({ sameReact: true, sameSdk: true, sameUi: true });
  expect(Object.keys(report.plugins).sort()).toEqual(['p1-cards', 'p1-form', 'p1-list']);
  expect(o.pageErrors).toEqual([]);
  expect(o.consoleErrors).toEqual([]);
});

test('单例（反例）：插件自带回退副本时，loaded-first 下仍用宿主的实例', async ({ page }) => {
  setState({ plugins: [plugin('p1-list', 'fallback')] });
  const o = observe(page);
  await page.goto('/console/widgets');
  await expect(page.getByRole('heading', { level: 1, name: 'Widgets' })).toBeVisible();
  await page.getByRole('link', { name: 'alpha' }).click();
  await expect(page.getByTestId('p1-detail-title')).toHaveText('alpha');
  const r = await page.evaluate(() => {
    const host = window.__SPIKE_HOST__;
    const p = window.__SPIKE_PLUGINS__?.['p1-list'];
    return { sameReact: (p?.react as { useState?: unknown } | undefined)?.useState === (host?.react as { useState?: unknown }).useState, sameSdk: p?.sdkInstanceId === host?.sdkInstanceId, sameUi: p?.uiInstanceId === host?.uiInstanceId };
  });
  const fallbackChunks = o.requests.filter((p) => p.includes('/plugins/p1-list/')).length;
  record('singletons', { case: 'fallback-loaded-first', ...r, pluginRequests: fallbackChunks });
  expect(r).toEqual({ sameReact: true, sameSdk: true, sameUi: true });
});

test('单例（反例）：插件不声明共享时拿到自己的 React，hooks 跨实例报错', async ({ page }) => {
  setState({ plugins: [plugin('p1-list', 'noshared')] });
  const o = observe(page);
  await page.goto('/console/widgets');
  await waitHost(page);
  await page.waitForTimeout(1500);
  const r = await page.evaluate(() => {
    const host = window.__SPIKE_HOST__;
    const p = window.__SPIKE_PLUGINS__?.['p1-list'];
    return { loaded: p !== undefined, sameReact: (p?.react as { useState?: unknown } | undefined)?.useState === (host?.react as { useState?: unknown }).useState, sameSdk: p?.sdkInstanceId === host?.sdkInstanceId };
  });
  const text = await page.locator('main').innerText();
  record('singletons', { case: 'noshared', ...r, failed: o.failed, pageErrors: o.pageErrors.slice(0, 3), consoleErrors: o.consoleErrors.slice(0, 3), main: text.slice(0, 200) });
  expect(r.sameReact).toBe(false);
});

// ---- 复核后补 ----

/** 共享作用域里各模块登记的版本、由谁提供、是否已加载。 */
async function shareScope(page: import('@playwright/test').Page) {
  return page.evaluate(() => {
    const share = (globalThis as unknown as { __FEDERATION__?: { __SHARE__?: Record<string, Record<string, Record<string, Record<string, { from?: string; loaded?: boolean; useIn?: string[] }>>>> } }).__FEDERATION__?.__SHARE__ ?? {};
    const scopes: Record<string, string[]> = {};
    for (const inst of Object.values(share)) {
      for (const [, mods] of Object.entries(inst)) {
        for (const [mod, versions] of Object.entries(mods)) {
          scopes[mod] = [...new Set([...(scopes[mod] ?? []), ...Object.entries(versions).map(([v, s]) => `${v} from ${s.from ?? '?'}${s.loaded === true ? ' (loaded)' : ''}`)])];
        }
      }
    }
    return scopes;
  });
}

/** 进入插件列表页、宿主资源详情页上插件的页签，读探针与 SDK、ui 的副本计数。 */
async function visitP1List(page: import('@playwright/test').Page) {
  await page.goto('/console/widgets');
  await waitHost(page);
  await page.waitForTimeout(1500);
  const widgets = (await page.locator('main').innerText()).slice(0, 160);
  await page.goto('/console/gadgets/gadget-b');
  await waitHost(page);
  const tab = page.getByRole('tab', { name: '部件关联' });
  if (await tab.isVisible()) await tab.click();
  await page.waitForTimeout(1500);
  const tabText = (await page.locator('main').innerText()).slice(-160);
  const r = await page.evaluate(() => {
    const host = window.__SPIKE_HOST__;
    const p = window.__SPIKE_PLUGINS__?.['p1-list'];
    return {
      probeLoaded: p !== undefined,
      sameReact: (p?.react as { useState?: unknown } | undefined)?.useState === (host?.react as { useState?: unknown }).useState,
      sameSdk: p?.sdkInstanceId === host?.sdkInstanceId,
      sameUi: p?.uiInstanceId === host?.uiInstanceId,
      copies: (globalThis as unknown as { __MATR_MODULE_COPIES__?: Record<string, number> }).__MATR_MODULE_COPIES__ ?? {},
    };
  });
  return { ...r, widgets, tabText };
}

test('单例（反例，复核后补）：共享清单里只漏一项时插件拿到的实例', async ({ page }) => {
  test.setTimeout(120_000);
  const o = observe(page);
  const out: Record<string, unknown> = {};
  for (const v of ['omit-sdk', 'omit-ui', 'omit-react', 'omit-jsx-runtime']) {
    o.consoleErrors.length = 0;
    o.pageErrors.length = 0;
    setState({ plugins: [plugin('p1-list', v)] });
    const r = await visitP1List(page);
    out[v] = r;
    record('singletons', { case: v, ...r, pageErrors: o.pageErrors.slice(0, 2), consoleErrors: o.consoleErrors.slice(0, 2).map((e) => e.slice(0, 240)) });
  }
  // 漏掉哪一项，插件就拿到它自己的那一份
  expect((out['omit-sdk'] as { sameSdk: boolean }).sameSdk).toBe(false);
  expect((out['omit-ui'] as { sameUi: boolean }).sameUi).toBe(false);
  expect((out['omit-react'] as { sameReact: boolean }).sameReact).toBe(false);
});

test('单例（反例，复核后补）：回退副本宣称更高版本，loaded-first 与 version-first 两种策略', async ({ page }) => {
  test.setTimeout(120_000);
  const o = observe(page);
  const out: Record<string, { sameReact: boolean; sameSdk: boolean; sameUi: boolean }> = {};
  for (const host of ['tw-4.3.5', 'version-first']) {
    for (const v of ['default', 'fallback', 'fallback-higher']) {
      o.consoleErrors.length = 0;
      o.pageErrors.length = 0;
      o.requests.length = 0;
      setState({ host, plugins: [plugin('p1-list', v)] });
      const r = await visitP1List(page);
      const scopes = await shareScope(page);
      const pluginRequests = o.requests.filter((p) => p.includes('/plugins/p1-list/')).length;
      const key = `${v}@${host === 'tw-4.3.5' ? 'loaded-first' : 'version-first'}`;
      out[key] = r;
      record('singletons', { case: key, ...r, pluginRequests, scopes, pageErrors: o.pageErrors.slice(0, 2), consoleErrors: o.consoleErrors.slice(0, 2).map((e) => e.slice(0, 240)) });
    }
  }
  expect(out['fallback-higher@loaded-first']).toMatchObject({ sameReact: true, sameSdk: true, sameUi: true });
});
