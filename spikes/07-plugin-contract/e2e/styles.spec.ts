// RFC 0003 §17 验证 7 的样式取舍标准（草案，交 D 线确认）：
// - 截图对比：三类宿主页面（资源列表、资源详情、多步创建表单）× 两种视口（1440×900、390×844）× 两种主题（亮、暗），
//   共 12 张；逐张比较像素，差异像素占比不超过 0.1% 算“没有差异”。
// - 第一条路：加载三个参照插件（列表加详情、多步创建表单、概览卡片网格）前后，宿主页面 12 张都没有差异；
//   样式产物压缩后不超过 30 KiB；不写全局样式。
// - 第二条路：两个各自构建的 Tailwind 插件按两种顺序加载，宿主与两个插件的截图都没有差异；宿主升级 Tailwind 补丁版本后，
//   旧插件不需要重建。
//
// “加载前”= 插件已登记（导航里有它们的入口），但它们的代码与样式都没有加载；“加载后”= 先进入插件的页面把代码与样式
// 加载进来，再站内跳回宿主页面（不重新加载页面）。两者只差插件的样式与代码，导航等登记项相同。
import { readdirSync, readFileSync, statSync } from 'node:fs';
import { join } from 'node:path';

import { expect, test, type Browser, type Page } from '@playwright/test';

import { checkPluginCss } from '../packages/plugin-build/src/css-rules.mjs';
import { comparePng, digest, OUT, path1, plugin, record, setState, waitHost, type PluginState } from './helpers';

const LIMIT = 0.001;
const viewports = [
  { id: '1440x900', width: 1440, height: 900 },
  { id: '390x844', width: 390, height: 844 },
] as const;
const schemes = ['light', 'dark'] as const;

interface PageSpec {
  id: string;
  path: string;
  ready: (page: Page) => Promise<void>;
}

const hostPages: PageSpec[] = [
  {
    id: 'list',
    path: '/gadgets',
    ready: async (p) => {
      await expect(p.getByRole('heading', { level: 1, name: 'Gadget' })).toBeVisible();
      await expect(p.getByRole('table', { name: 'gadgets' })).toBeVisible();
    },
  },
  {
    id: 'detail',
    path: '/gadgets/gadget-a',
    ready: async (p) => {
      await expect(p.getByRole('heading', { level: 1, name: 'gadget-a' })).toBeVisible();
      await expect(p.getByRole('tabpanel')).toBeVisible();
    },
  },
  {
    id: 'create',
    path: '/gadgets/new',
    ready: async (p) => {
      await expect(p.getByRole('heading', { level: 1, name: '创建 Gadget' })).toBeVisible();
      await expect(p.getByTestId('create-step-form').locator('form')).toBeVisible();
    },
  },
];

const pluginPages: Record<string, PageSpec> = {
  p2a: { id: 'p2a', path: '/p2a', ready: async (p) => expect(p.getByRole('heading', { level: 1, name: '插件 A' })).toBeVisible() },
  p2b: { id: 'p2b', path: '/p2b', ready: async (p) => expect(p.getByRole('heading', { level: 1, name: '插件 B' })).toBeVisible() },
};

async function newPage(browser: Browser, vp: (typeof viewports)[number], scheme: (typeof schemes)[number]) {
  const context = await browser.newContext({ viewport: { width: vp.width, height: vp.height }, colorScheme: scheme, deviceScaleFactor: 1 });
  return { context, page: await context.newPage() };
}

/** 站内跳转（TanStack Router 的 navigate），不重新加载页面。 */
async function go(page: Page, path: string) {
  await page.evaluate(async (to) => {
    const r = (window as unknown as { __SPIKE_ROUTER__: { navigate: (o: { to: string }) => Promise<void> } }).__SPIKE_ROUTER__;
    await r.navigate({ to });
  }, path);
}

async function shot(page: Page, spec: PageSpec): Promise<Buffer> {
  await spec.ready(page);
  await page.evaluate(() => document.fonts.ready);
  await page.mouse.move(0, 0);
  await page.waitForTimeout(300);
  return page.screenshot({ fullPage: true, animations: 'disabled', caret: 'hide' });
}

async function pluginSheets(page: Page): Promise<string[]> {
  return page.evaluate(() =>
    [...document.styleSheets].map((s) => s.href ?? '').filter((h) => h.includes('/plugins/')).map((h) => new URL(h).pathname.split('/')[2] ?? ''),
  );
}

/** 宿主页面的“加载前”截图：直接打开，插件只登记、不加载。 */
async function baselineHost(browser: Browser, vp: (typeof viewports)[number], scheme: (typeof schemes)[number], spec: PageSpec) {
  const { context, page } = await newPage(browser, vp, scheme);
  await page.goto(`/console${spec.path}`);
  await waitHost(page);
  const buf = await shot(page, spec);
  const sheets = await pluginSheets(page);
  await context.close();
  expect(sheets).toEqual([]);
  return buf;
}

function compare(scenario: string, name: string, a: Buffer, b: Buffer) {
  const r = comparePng(a, b, join(OUT, 'shots', scenario, `${name}.diff.png`));
  record('styles', { scenario, name, ...r, pass: r.ratio <= LIMIT && !r.sizeMismatch });
  return r;
}

function cssFiles(name: string, variant: string): string[] {
  const root = join(OUT, 'plugins', name, digest(name, variant));
  const walk = (d: string): string[] => readdirSync(d).flatMap((e) => (statSync(join(d, e)).isDirectory() ? walk(join(d, e)) : [join(d, e)]));
  return walk(root).filter((f) => f.endsWith('.css'));
}

/** 取出 CSS 规则的选择器（去掉注释、@font-face、@property 与 at 规则的外壳）。原型用，够分辨类选择器与全局选择器。 */
function selectors(css: string): string[] {
  const text = css.replace(/\/\*[\s\S]*?\*\//g, '');
  const out: string[] = [];
  const re = /([^{};]+)\{/g;
  let m: RegExpExecArray | null;
  while ((m = re.exec(text)) !== null) {
    const sel = (m[1] ?? '').trim();
    if (sel.startsWith('@') || sel === '' || /^(from|to|\d+%)$/.test(sel)) continue;
    for (const part of sel.split(',')) out.push(part.trim());
  }
  return out;
}

test.describe.configure({ mode: 'serial' });

test('第一条路：插件样式只作用于插件自己的类（控制器的 css 规则），没有全局样式', () => {
  // 复核后改为与控制器同一套规则（packages/plugin-build/src/css-rules.mjs）：选择器的每个复合部分都带
  // .<插件名>__ 类；at 规则白名单；自定义属性只声明插件自己的；var() 只引用 --matr-* 令牌。
  const report: Record<string, { total: number; global: string[]; problems: string[]; atRules: Record<string, number> }> = {};
  for (const name of ['p1-list', 'p1-form', 'p1-cards']) {
    const prefix = `.${name.replace(/-/g, '_')}__`;
    const files = cssFiles(name, 'default');
    const sels = files.flatMap((f) => selectors(readFileSync(f, 'utf8')));
    const checks = files.map((f) => checkPluginCss(readFileSync(f, 'utf8'), { name }));
    const atRules: Record<string, number> = {};
    for (const c of checks) for (const [k, v] of Object.entries(c.counts.atRules)) atRules[k] = (atRules[k] ?? 0) + v;
    report[name] = { total: sels.length, global: sels.filter((s) => !s.startsWith(prefix)), problems: checks.flatMap((c) => c.problems), atRules };
  }
  record('styles', { scenario: 'path1-selectors', report });
  for (const r of Object.values(report)) {
    expect(r.global).toEqual([]);
    expect(r.problems).toEqual([]);
  }
});

test('第一条路（反例，复核后补）：带全局样式的插件对宿主页面的影响', async ({ browser }) => {
  test.setTimeout(120_000);
  const vp = viewports[0];
  const cases = [
    { id: 'p1-list-default', state: plugin('p1-list'), path: '/widgets', ready: (p: Page) => expect(p.getByRole('heading', { level: 1, name: 'Widgets' })).toBeVisible() },
    { id: 'p1-list-atrules', state: plugin('p1-list', 'atrules'), path: '/widgets', ready: (p: Page) => expect(p.getByRole('heading', { level: 1, name: 'Widgets' })).toBeVisible() },
    { id: 'px-globalcss', state: plugin('px-globalcss'), path: '/globalcss', ready: (p: Page) => expect(p.getByTestId('px-globalcss')).toBeVisible() },
  ];
  const measure = (p: Page) =>
    p.locator('main h1').first().evaluate((el) => {
      const cs = getComputedStyle(el);
      return { color: cs.color, letterSpacing: cs.letterSpacing };
    });
  const out: Record<string, { before: { color: string }; after: { color: string }; ratio: number }> = {};
  for (const c of cases) {
    setState({ plugins: [c.state] });
    const { context, page } = await newPage(browser, vp, 'light');
    await page.goto('/console/gadgets');
    await waitHost(page);
    const spec = hostPages[0] as PageSpec;
    const shotBefore = await shot(page, spec);
    const before = await measure(page);
    await go(page, c.path);
    await c.ready(page);
    await go(page, spec.path);
    const shotAfter = await shot(page, spec);
    const after = await measure(page);
    const r = comparePng(shotBefore, shotAfter, join(OUT, 'shots', 'path1-global-css', `${c.id}-list-1440x900-light.diff.png`));
    const sheets = await pluginSheets(page);
    out[c.id] = { before, after, ratio: r.ratio };
    record('styles', { scenario: 'path1-global-css', case: c.id, before, after, diffPixels: r.diffPixels, ratio: r.ratio, sheets });
    await context.close();
  }
  expect(out['p1-list-default']?.after).toEqual(out['p1-list-default']?.before);
  expect(out['p1-list-atrules']?.after.color).toBe('rgb(255, 0, 0)');
});

test('第二条路：插件的 Tailwind 产物里有哪些非类选择器（不含 preflight 时）', () => {
  const report: Record<string, string[]> = {};
  for (const name of ['p2-a', 'p2-b']) {
    const sels = cssFiles(name, 'tw-4.3.5').flatMap((f) => selectors(readFileSync(f, 'utf8')));
    report[name] = [...new Set(sels.filter((s) => !s.startsWith('.')))];
  }
  record('styles', { scenario: 'path2-selectors', report });
});

test('第一条路：加载三个参照插件前后，宿主页面 12 张截图', async ({ browser }) => {
  test.setTimeout(600_000);
  setState({ plugins: path1() });
  let failed = 0;
  for (const vp of viewports) {
    for (const scheme of schemes) {
      const base: Record<string, Buffer> = {};
      for (const spec of hostPages) base[spec.id] = await baselineHost(browser, vp, scheme, spec);

      const { context, page } = await newPage(browser, vp, scheme);
      await page.goto('/console/');
      await waitHost(page);
      // 加载三个插件的全部暴露模块与样式。
      await go(page, '/widgets');
      await expect(page.getByRole('heading', { level: 1, name: 'Widgets' })).toBeVisible();
      await go(page, '/widgets/alpha');
      await expect(page.getByTestId('p1-detail-title')).toHaveText('alpha');
      await go(page, '/widget-wizard');
      await expect(page.getByRole('heading', { level: 1, name: '创建部件' })).toBeVisible();
      await go(page, '/fleet');
      await expect(page.getByRole('heading', { level: 1, name: '机群' })).toBeVisible();
      await go(page, '/overview');
      await expect(page.getByTestId('p1-cards-health')).toBeVisible();
      await go(page, '/gadgets/gadget-b');
      await page.getByRole('tab', { name: '部件关联' }).click();
      await expect(page.getByText('Related widgets')).toBeVisible();
      const sheets = await pluginSheets(page);
      expect(new Set(sheets)).toEqual(new Set(['p1-list', 'p1-form', 'p1-cards']));

      for (const spec of hostPages) {
        await go(page, spec.path);
        const after = await shot(page, spec);
        const r = compare('path1', `${spec.id}-${vp.id}-${scheme}`, base[spec.id] as Buffer, after);
        if (r.ratio > LIMIT || r.sizeMismatch) failed++;
      }
      // 参照插件自己的页面也留一份截图（表达力的人工评审用）。
      for (const path of ['/widgets', '/widgets/alpha', '/widget-wizard', '/fleet', '/overview']) {
        await go(page, path);
        await page.waitForTimeout(400);
        await page.screenshot({ path: join(OUT, 'shots', 'path1-plugins', `${path.slice(1).replace(/\//g, '_')}-${vp.id}-${scheme}.png`), fullPage: true, animations: 'disabled', caret: 'hide' });
      }
      await context.close();
    }
  }
  record('styles', { scenario: 'path1-summary', failed, total: 12 });
  expect(failed).toBe(0);
});

async function path2Scenario(browser: Browser, scenario: string, hostVariant: string, plugins: PluginState[], orders: string[][]) {
  setState({ host: hostVariant, plugins });
  const results: { order: string; page: string; ratio: number; pass: boolean }[] = [];
  const shots: Record<string, Buffer> = {};
  for (const vp of viewports) {
    for (const scheme of schemes) {
      const key = `${vp.id}-${scheme}`;
      // 基线：宿主页面（插件只登记不加载），插件页面（只加载它自己）。
      const base: Record<string, Buffer> = {};
      for (const spec of hostPages) base[spec.id] = await baselineHost(browser, vp, scheme, spec);
      {
        const { context, page } = await newPage(browser, vp, scheme);
        await page.goto('/console/gadgets/gadget-a');
        await waitHost(page);
        await hostPages[1]?.ready(page);
        const dlCols = await page.locator('dl').first().evaluate((el) => getComputedStyle(el).gridTemplateColumns);
        record('styles', { scenario, order: 'baseline', key, detailDlGridTemplateColumns: dlCols });
        await context.close();
      }
      for (const spec of Object.values(pluginPages)) {
        const { context, page } = await newPage(browser, vp, scheme);
        await page.goto(`/console${spec.path}`);
        await waitHost(page);
        base[spec.id] = await shot(page, spec);
        await context.close();
      }
      for (const order of orders) {
        const { context, page } = await newPage(browser, vp, scheme);
        await page.goto('/console/');
        await waitHost(page);
        for (const id of order) {
          const spec = pluginPages[id] as PageSpec;
          await go(page, spec.path);
          await spec.ready(page);
        }
        expect((await pluginSheets(page)).length).toBe(2);
        for (const spec of [...hostPages, ...Object.values(pluginPages)]) {
          await go(page, spec.path);
          const after = await shot(page, spec);
          shots[`${order.join('')}-${spec.id}-${key}`] = after;
          const r = compare(scenario, `${order.join('')}-${spec.id}-${key}`, base[spec.id] as Buffer, after);
          results.push({ order: order.join('>'), page: `${spec.id}-${key}`, ratio: r.ratio, pass: r.ratio <= LIMIT && !r.sizeMismatch });
        }
        // 解释差异用：详情页 DescriptionList 与列表页筛选区网格的列数。
        await go(page, '/gadgets/gadget-a');
        await hostPages[1]?.ready(page);
        const dlCols = await page.locator('dl').first().evaluate((el) => getComputedStyle(el).gridTemplateColumns);
        record('styles', { scenario, order: order.join('>'), key, detailDlGridTemplateColumns: dlCols });
        await context.close();
      }
    }
  }
  return { results, shots };
}

test('第二条路：两个 Tailwind 插件按两种顺序加载，宿主与插件的截图', async ({ browser }) => {
  test.setTimeout(600_000);
  const { results } = await path2Scenario(browser, 'path2', 'tw-4.3.5', [plugin('p2-a', 'tw-4.3.5'), plugin('p2-b', 'tw-4.3.5')], [
    ['p2a', 'p2b'],
    ['p2b', 'p2a'],
  ]);
  const failed = results.filter((r) => !r.pass);
  record('styles', { scenario: 'path2-summary', total: results.length, failed: failed.length, failedPages: failed.map((f) => `${f.order} ${f.page} ${(f.ratio * 100).toFixed(3)}%`) });
});

test('第二条路：宿主升级 Tailwind 补丁版本，旧插件不重建', async ({ browser }) => {
  test.setTimeout(900_000);
  for (const from of ['4.3.4', '4.3.0']) {
    const plugins = [plugin('p2-a', `tw-${from}`), plugin('p2-b', `tw-${from}`)];
    const before = await path2Scenario(browser, `upgrade-${from}-before`, `tw-${from}`, plugins, [['p2a', 'p2b']]);
    const after = await path2Scenario(browser, `upgrade-${from}-after`, 'tw-4.3.5', plugins, [['p2a', 'p2b']]);
    let failed = 0;
    let total = 0;
    for (const [k, buf] of Object.entries(before.shots)) {
      const other = after.shots[k];
      if (other === undefined) continue;
      total++;
      const r = compare(`upgrade-${from}-to-4.3.5`, k, buf, other);
      if (r.ratio > LIMIT || r.sizeMismatch) failed++;
    }
    record('styles', { scenario: `upgrade-${from}-to-4.3.5-summary`, total, failed });
  }
});
