// 总体设计 4.8 的 CSP（script-src 'self'，不放开 unsafe-eval）下，表单库、编辑器、终端与 Perses 是否可用。
// 每页记录：功能结果、页面内的 securitypolicyviolation、控制台错误与未捕获异常。网关另把违规报告写进
// out/logs/csp-reports.jsonl（含 worker 里的违规）。
import { readFileSync } from 'node:fs';
import { join } from 'node:path';

import { expect, test, type Page } from '@playwright/test';

import { observe, OUT, path1, record, setState, violations, waitHost } from './helpers';

async function labResult(page: Page): Promise<unknown> {
  const text = await page.getByTestId('lab-result').innerText();
  return JSON.parse(text) as unknown;
}

function reportsSince(start: number): unknown[] {
  try {
    return readFileSync(join(OUT, 'logs', 'csp-reports.jsonl'), 'utf8')
      .trim()
      .split('\n')
      .map((l) => JSON.parse(l) as { at: string })
      .filter((r) => Date.parse(r.at) >= start);
  } catch {
    return [];
  }
}

test.beforeEach(() => {
  setState({ plugins: path1() });
});

test('响应头带 CSP：script-src self，不含 unsafe-eval', async ({ request }) => {
  const r = await request.get('/console/');
  const csp = r.headers()['content-security-policy'] ?? '';
  record('csp', { case: 'header', csp });
  expect(csp).toContain("script-src 'self'");
  expect(csp).not.toContain('unsafe-eval');
});

test('RJSF + validator-ajv8：ajv 运行时编译被 CSP 拦下', async ({ page }) => {
  const start = Date.now();
  const o = observe(page);
  await page.goto('/console/lab/rjsf-ajv8');
  await expect(page.getByTestId('lab-result')).toBeVisible();
  await page.waitForTimeout(500);
  const result = await labResult(page);
  const crashed = await page.getByTestId('form-crashed').count();
  const formErrors = await page.locator('[data-testid="ajv8-form"] .error-detail, [data-testid="ajv8-form"] .errors li').allInnerTexts();
  const v = await violations(page);
  record('csp', { case: 'rjsf-ajv8', result, crashed, formErrors, violations: v, pageErrors: o.pageErrors.slice(0, 3), consoleErrors: o.consoleErrors.slice(0, 3), reports: reportsSince(start).length });
  expect(v.some((x) => x.directive === 'script-src' && x.blockedURI === 'eval')).toBe(true);
});

test('对照：去掉 CSP 后，RJSF + validator-ajv8 的校验正常', async ({ page }) => {
  setState({ plugins: path1(), cspOff: true });
  const o = observe(page);
  await page.goto('/console/lab/rjsf-ajv8');
  await expect(page.getByTestId('lab-result')).toBeVisible();
  const r = await page.request.get('/console/lab/rjsf-ajv8');
  const result = await labResult(page);
  record('csp', { case: 'rjsf-ajv8-no-csp', cspHeader: r.headers()['content-security-policy'] ?? null, result, consoleErrors: o.consoleErrors.slice(0, 3) });
  expect(JSON.stringify(result)).toContain('must match pattern');
});

test('SchemaForm（RJSF v6 + 解释执行的校验器）：字段错误正确，无 CSP 违规', async ({ page }) => {
  const start = Date.now();
  const o = observe(page);
  await page.goto('/console/lab/schema-form');
  const form = page.getByTestId('schema-form');
  await expect(form.locator('form')).toBeVisible();
  // liveValidate：初始数据含两处非法值（name 的 pattern、replicas 的 minimum）。改一下触发校验。
  await form.getByLabel('Replicas').fill('5');
  await form.getByLabel('Replicas').fill('0');
  await expect(form.locator('.error-detail').first()).toBeVisible();
  const errors = await form.locator('.error-detail').allInnerTexts();
  await page.getByRole('button', { name: '填入合法值' }).click();
  await form.getByLabel('Replicas').fill('3');
  await form.getByRole('button', { name: '提交' }).click();
  const result = (await labResult(page)) as { submitted: unknown };
  const v = await violations(page);
  record('csp', { case: 'schema-form', errors, submitted: result.submitted, violations: v, pageErrors: o.pageErrors, consoleErrors: o.consoleErrors, reports: reportsSince(start) });
  expect(errors.length).toBeGreaterThanOrEqual(2);
  expect(result.submitted).not.toBeNull();
  expect(v).toEqual([]);
  expect(o.pageErrors).toEqual([]);
});

test('Monaco + monaco-yaml：同源 worker，schema 校验与补全可用，无 CSP 违规', async ({ page }) => {
  const start = Date.now();
  const o = observe(page);
  await page.goto('/console/lab/monaco');
  const editor = page.locator('[data-yaml-editor]');
  await expect(editor).toHaveAttribute('data-ready', 'true');
  await expect.poll(async () => Number((await editor.getAttribute('data-marker-count')) ?? '0'), { timeout: 15_000 }).toBeGreaterThanOrEqual(2);
  // 补全：在 spec 下新起一行，触发建议，应出现 schema 里的 paused。
  await page.locator('.monaco-editor .view-line').nth(6).click();
  await page.keyboard.press('End');
  await page.keyboard.press('Enter');
  await page.keyboard.type('pa');
  await page.keyboard.press('Control+Space');
  const suggest = page.locator('.suggest-widget .monaco-list-row');
  await expect(suggest.first()).toBeVisible({ timeout: 10_000 });
  const suggestions = await suggest.allInnerTexts();
  const result = await labResult(page);
  const workerReqs = o.requests.filter((p) => p.startsWith('/console/static/') && /worker|\/js\/async\//.test(p));
  const v = await violations(page);
  const reports = reportsSince(start);
  record('csp', { case: 'monaco', result, suggestions, workerReqs: workerReqs.length, workers: o.workers, violations: v, reports, pageErrors: o.pageErrors, consoleErrors: o.consoleErrors });
  expect(suggestions.join(' ')).toContain('paused');
  expect(o.workers.length).toBeGreaterThanOrEqual(2);
  expect(o.workers.every((w) => w.startsWith('/console/static/'))).toBe(true);
  expect(v).toEqual([]);
  expect(reports).toEqual([]);
  expect(o.pageErrors).toEqual([]);
});

test('对照：不替换 monaco-worker-manager 时，去掉 CSP 也一样不工作', async ({ page }) => {
  setState({ host: 'noshim', plugins: [], cspOff: true });
  const o = observe(page);
  await page.goto('/console/lab/monaco');
  const editor = page.locator('[data-yaml-editor]');
  await expect(editor).toHaveAttribute('data-ready', 'true');
  await page.waitForTimeout(4000);
  const markerCount = Number((await editor.getAttribute('data-marker-count')) ?? '0');
  record('csp', { case: 'monaco-noshim-no-csp', markerCount, workers: o.workers, pageErrors: o.pageErrors.slice(0, 3) });
  expect(markerCount).toBe(0);
  expect(o.pageErrors.join(' ')).toContain('Missing requestHandler or method');
});

test('xterm.js 6：渲染文本，无 CSP 违规', async ({ page }) => {
  const o = observe(page);
  await page.goto('/console/lab/xterm');
  await expect.poll(async () => ((await labResult(page)) as { ok?: boolean } | null)?.ok, { timeout: 10_000 }).toBe(true);
  const v = await violations(page);
  record('csp', { case: 'xterm', result: await labResult(page), violations: v, pageErrors: o.pageErrors, consoleErrors: o.consoleErrors });
  expect(v).toEqual([]);
});

test('Perses 看板（React 19 下嵌入）：面板渲染、取数，记录 CSP 违规', async ({ page }) => {
  const start = Date.now();
  const o = observe(page);
  await page.goto('/console/lab/perses');
  const root = page.getByTestId('perses-root');
  const rendered = await root
    .getByText('CPU usage')
    .first()
    .waitFor({ timeout: 20_000 })
    .then(() => true)
    .catch(() => false);
  const canvas = await root.locator('canvas').first().waitFor({ timeout: 20_000 }).then(() => true).catch(() => false);
  await page.waitForTimeout(1500);
  const queried = o.requests.filter((p) => p.startsWith('/spike/prom/'));
  const v = await violations(page);
  const text = (await root.innerText()).slice(0, 300);
  record('csp', { case: 'perses', rendered, canvas, queried, text, violations: v, reports: reportsSince(start), pageErrors: o.pageErrors.slice(0, 5), consoleErrors: o.consoleErrors.slice(0, 8) });
  await page.screenshot({ path: join(OUT, 'shots', 'lab', 'perses.png'), fullPage: true });
  expect(rendered).toBe(true);
});

test('宿主与插件的主要页面：无 CSP 违规、无未捕获异常', async ({ page }) => {
  const start = Date.now();
  const o = observe(page);
  const visited: Record<string, unknown[]> = {};
  for (const url of ['/console/', '/console/gadgets', '/console/gadgets/gadget-a', '/console/gadgets/new', '/console/overview', '/console/widgets', '/console/widgets/alpha', '/console/widget-wizard', '/console/fleet']) {
    await page.goto(url);
    await waitHost(page);
    await page.waitForLoadState('networkidle');
    visited[url] = await violations(page);
  }
  // 详情页的插件页签与 YAML 页签（Monaco）。
  await page.goto('/console/gadgets/gadget-a');
  await page.getByRole('tab', { name: '部件关联' }).click();
  await expect(page.getByText('Related widgets')).toBeVisible();
  await page.getByRole('tab', { name: 'YAML' }).click();
  await expect(page.locator('[data-yaml-editor]')).toHaveAttribute('data-ready', 'true');
  visited['detail-tabs'] = await violations(page);
  const reports = reportsSince(start);
  record('csp', { case: 'pages', visited, reports, pageErrors: o.pageErrors, consoleErrors: o.consoleErrors });
  for (const v of Object.values(visited)) expect(v).toEqual([]);
  expect(reports).toEqual([]);
  expect(o.pageErrors).toEqual([]);
});

test('观察：style-src 不放开 unsafe-inline 时（只报告不拦截）哪些组件插入内联样式', async ({ page }) => {
  setState({ plugins: path1(), cspReportOnlyStyle: true });
  const start = Date.now();
  const perPage: Record<string, { directive: string; source: string }[]> = {};
  for (const url of ['/console/gadgets', '/console/gadgets/new', '/console/widgets/alpha', '/console/lab/monaco', '/console/lab/xterm', '/console/lab/perses', '/console/lab/schema-form']) {
    await page.goto(url);
    await waitHost(page);
    await page.waitForTimeout(2500);
    const v = await violations(page);
    perPage[url] = v
      .filter((x) => x.disposition === 'report')
      .map((x) => ({ directive: x.directive, source: x.sourceFile.replace(/^https?:\/\/[^/]+/, '') }))
      .filter((x, i, a) => a.findIndex((y) => y.directive === x.directive && y.source === x.source) === i);
  }
  record('csp', { case: 'report-only-style', perPage, reports: reportsSince(start).length });
});
