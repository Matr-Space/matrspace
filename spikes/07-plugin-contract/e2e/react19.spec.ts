// React 19 单例下计划复用的第三方组件是否兼容（总体设计 4.8、11.1 第 7 项）：用开发模式的宿主（React 开发版）
// 打开各页面，记录 React 与各库在控制台给出的错误与警告（弃用 API、无效 hook 调用等），以及页面是否正常渲染。
import { expect, test } from '@playwright/test';

import { observe, path1, record, setState, waitHost } from './helpers';

const pages: { url: string; check: string }[] = [
  { url: '/console/gadgets', check: 'Gadget' },
  { url: '/console/gadgets/gadget-a', check: 'gadget-a' },
  { url: '/console/gadgets/new', check: '创建 Gadget' },
  { url: '/console/widgets/alpha', check: 'alpha' },
  { url: '/console/widget-wizard', check: '创建部件' },
  { url: '/console/fleet', check: '机群' },
  { url: '/console/lab/schema-form', check: 'SchemaForm（RJSF + cfworker）' },
  { url: '/console/lab/monaco', check: 'Monaco + monaco-yaml' },
  { url: '/console/lab/xterm', check: 'xterm.js' },
  { url: '/console/lab/perses', check: 'Perses 看板' },
];

test('开发模式下各页面的 React 警告与错误', async ({ page }) => {
  test.setTimeout(300_000);
  setState({ host: 'dev', plugins: path1() });
  const perPage: Record<string, { warnings: string[]; errors: string[]; pageErrors: string[] }> = {};
  for (const p of pages) {
    const warnings: string[] = [];
    const errors: string[] = [];
    const handler = (m: import('@playwright/test').ConsoleMessage) => {
      const text = m.text().replace(/\s+/g, ' ').slice(0, 300);
      if (m.type() === 'warning') warnings.push(text);
      if (m.type() === 'error') errors.push(text);
    };
    page.on('console', handler);
    const o = observe(page);
    await page.goto(p.url);
    await waitHost(page);
    await expect(page.getByRole('heading', { level: 1, name: p.check })).toBeVisible();
    await page.waitForTimeout(p.url.includes('perses') || p.url.includes('monaco') ? 4000 : 1500);
    if (p.url.endsWith('gadget-a')) {
      await page.getByRole('tab', { name: '部件关联' }).click();
      await page.getByRole('tab', { name: 'YAML' }).click();
      await page.waitForTimeout(1500);
    }
    page.off('console', handler);
    perPage[p.url] = { warnings: [...new Set(warnings)], errors: [...new Set(errors)], pageErrors: o.pageErrors };
  }
  record('react19', { host: 'development', perPage });
  for (const r of Object.values(perPage)) expect(r.pageErrors).toEqual([]);
});
