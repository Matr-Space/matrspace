// RFC 0003 §9.6 的四项判定标准：深链接、前进后退、懒加载、停用后移除（运行时注册的插件路由，TanStack Router）。
import { expect, test } from '@playwright/test';

import { digest, observe, path1, plugin, record, setState, violations, waitHost } from './helpers';

test.beforeEach(() => {
  setState({ plugins: path1() });
});

test('懒加载：插件的组件只在首次进入其路由时加载', async ({ page }) => {
  const o = observe(page);
  const d = digest('p1-list', 'default');
  const base = `/plugins/p1-list/${encodeURIComponent(d)}/`;
  await page.goto('/console/');
  await waitHost(page);
  await expect(page.getByRole('heading', { level: 1, name: '首页' })).toBeVisible();
  // 首页：只取了 plugin.json（画导航要用），没有取 Module Federation 清单、入口与分块。
  const beforeNav = o.requests.filter((p) => p.startsWith(base));
  expect(beforeNav).toEqual([`${base}plugin.json`]);
  expect(await page.evaluate(() => window.__SPIKE_LOADS__)).toEqual([]);
  await expect(page.getByRole('navigation', { name: '主导航' }).getByRole('link', { name: '部件', exact: true })).toBeVisible();

  await page.getByRole('navigation', { name: '主导航' }).getByRole('link', { name: '部件', exact: true }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Widgets' })).toBeVisible();
  const afterList = o.requests.filter((p) => p.startsWith(base)).map((p) => p.slice(base.length));
  expect(afterList).toContain('mf-manifest.json');
  expect(afterList).toContain('remoteEntry.js');
  expect(afterList.some((p) => p.includes('__federation_expose_WidgetsPage'))).toBe(true);
  // 列表页不需要详情页的分块，也不需要 resourceTab 的组件。
  expect(afterList.some((p) => p.includes('__federation_expose_GadgetTab'))).toBe(false);
  const listCount = afterList.length;

  await page.getByRole('link', { name: 'alpha' }).click();
  await expect(page.getByTestId('p1-detail-title')).toHaveText('alpha');
  const afterDetail = o.requests.filter((p) => p.startsWith(base)).map((p) => p.slice(base.length));
  const detailOnly = afterDetail.slice(listCount);
  expect(detailOnly.length).toBeGreaterThan(0);
  expect(detailOnly.every((p) => p.startsWith('static/'))).toBe(true);
  // 其他两个插件一个文件都没取（除了 plugin.json）。
  for (const other of ['p1-form', 'p1-cards']) {
    const ob = `/plugins/${other}/`;
    expect(o.requests.filter((p) => p.startsWith(ob) && !p.endsWith('/plugin.json'))).toEqual([]);
  }
  record('router', { case: 'lazy', beforeNav, afterList, detailOnly, loads: await page.evaluate(() => window.__SPIKE_LOADS__) });
  expect(await violations(page)).toEqual([]);
  expect(o.pageErrors).toEqual([]);
});

test('深链接：直接打开插件内的任一路径', async ({ page }) => {
  const o = observe(page);
  await page.goto('/console/widgets/bravo');
  await expect(page.getByTestId('p1-detail-title')).toHaveText('bravo');
  await page.goto('/console/widgets?q=ch');
  await expect(page.getByRole('heading', { level: 1, name: 'Widgets' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'charlie' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'alpha' })).toHaveCount(0);
  await page.goto('/console/widget-wizard');
  await expect(page.getByRole('heading', { level: 1, name: '创建部件' })).toBeVisible();
  await page.goto('/console/fleet');
  await expect(page.getByRole('heading', { level: 1, name: '机群' })).toBeVisible();
  // 插件内部不存在的子路径：落到插件 PluginRoutes 的兜底，即宿主经 SDK 提供的“页面不存在”。
  await page.goto('/console/widgets/a/b/c');
  await expect(page.getByTestId('host-not-found')).toBeVisible();
  record('router', { case: 'deep-link', ok: true });
  expect(o.pageErrors).toEqual([]);
});

test('前进后退：在宿主页面与插件页面之间往返，状态正确', async ({ page }) => {
  const o = observe(page);
  await page.goto('/console/gadgets');
  await expect(page.getByRole('heading', { level: 1, name: 'Gadget' })).toBeVisible();
  const nav = page.getByRole('navigation', { name: '主导航' });
  await nav.getByRole('link', { name: '部件', exact: true }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Widgets' })).toBeVisible();
  // 插件内的状态放在查询参数里（SDK 的 useNavigate，replace）。
  await page.getByRole('textbox', { name: 'Filter by name' }).fill('a');
  await expect(page).toHaveURL(/\/console\/widgets\?q=a$/);
  await page.getByRole('link', { name: 'delta' }).click();
  await expect(page.getByTestId('p1-detail-title')).toHaveText('delta');
  const steps: string[] = [];

  await page.goBack();
  await expect(page.getByRole('heading', { level: 1, name: 'Widgets' })).toBeVisible();
  await expect(page.getByRole('textbox', { name: 'Filter by name' })).toHaveValue('a');
  await expect(page).toHaveURL(/\/console\/widgets\?q=a$/);
  steps.push(new URL(page.url()).pathname + new URL(page.url()).search);

  await page.goBack();
  await expect(page.getByRole('heading', { level: 1, name: 'Gadget' })).toBeVisible();
  steps.push(new URL(page.url()).pathname);

  await page.goForward();
  await expect(page.getByRole('textbox', { name: 'Filter by name' })).toHaveValue('a');
  steps.push(new URL(page.url()).pathname + new URL(page.url()).search);

  await page.goForward();
  await expect(page.getByTestId('p1-detail-title')).toHaveText('delta');
  steps.push(new URL(page.url()).pathname);

  // 宿主页面 → 插件 A → 插件 B → 后退两次回到宿主页面。
  await nav.getByRole('link', { name: '机群' }).click();
  await expect(page.getByRole('heading', { level: 1, name: '机群' })).toBeVisible();
  await nav.getByRole('link', { name: '创建部件' }).click();
  await expect(page.getByRole('heading', { level: 1, name: '创建部件' })).toBeVisible();
  await page.goBack();
  await expect(page.getByRole('heading', { level: 1, name: '机群' })).toBeVisible();
  await page.goBack();
  await expect(page.getByTestId('p1-detail-title')).toHaveText('delta');
  steps.push(new URL(page.url()).pathname);
  record('router', { case: 'history', steps });
  expect(o.pageErrors).toEqual([]);
});

test('停用后移除：下一次页面加载时路由不再存在，得到宿主的“页面不存在”', async ({ page }) => {
  await page.goto('/console/widgets/alpha');
  await expect(page.getByTestId('p1-detail-title')).toHaveText('alpha');

  setState({ plugins: [plugin('p1-list', 'default', { enabled: false }), plugin('p1-form'), plugin('p1-cards')] });
  await page.reload();
  await waitHost(page);
  await expect(page.getByTestId('host-not-found')).toBeVisible();
  await expect(page.getByRole('navigation', { name: '主导航' }).getByRole('link', { name: '部件', exact: true })).toHaveCount(0);
  expect(await page.evaluate(() => window.__SPIKE_HOST__?.plugins)).toEqual(['p1-form', 'p1-cards']);
  // 网关同时拒绝提供它的文件。
  const d = digest('p1-list', 'default');
  const r = await page.request.get(`/plugins/p1-list/${encodeURIComponent(d)}/plugin.json`);
  expect(r.status()).toBe(404);
  // 其他插件不受影响。
  await page.goto('/console/fleet');
  await expect(page.getByRole('heading', { level: 1, name: '机群' })).toBeVisible();

  // 暂停（签名者或版本被撤销）的效果相同。
  setState({ plugins: [plugin('p1-list', 'default', { suspended: true }), plugin('p1-form'), plugin('p1-cards')] });
  await page.goto('/console/widgets');
  await waitHost(page);
  await expect(page.getByTestId('host-not-found')).toBeVisible();

  // 重新启用后恢复。
  setState({ plugins: path1() });
  await page.goto('/console/widgets');
  await expect(page.getByRole('heading', { level: 1, name: 'Widgets' })).toBeVisible();
  record('router', { case: 'disable', ok: true });
});

test('插件的文件返回 503 时，宿主其余部分不受影响', async ({ page }) => {
  setState({ plugins: [plugin('p1-list', 'default', { unavailable: true }), plugin('p1-form'), plugin('p1-cards')] });
  await page.goto('/console/gadgets');
  await waitHost(page);
  await expect(page.getByRole('heading', { level: 1, name: 'Gadget' })).toBeVisible();
  const failures = await page.evaluate(() => window.__SPIKE_HOST__?.failures);
  expect(failures).toEqual([{ name: 'p1-list', reason: 'plugin.json: HTTP 503' }]);
  await page.getByRole('navigation', { name: '主导航' }).getByRole('link', { name: '机群' }).click();
  await expect(page.getByRole('heading', { level: 1, name: '机群' })).toBeVisible();
  record('router', { case: 'unavailable', failures });
});
