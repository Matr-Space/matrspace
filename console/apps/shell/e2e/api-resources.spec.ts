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

import { expect, test } from '@playwright/test';

test.use({ locale: 'zh-CN' });

// 通用资源浏览器（长连接规格 W13）：发现 + Table，覆盖精修页之外的资源与 CRD。
test('从侧栏打开“全部资源”，进入 ReplicaSet 的 Table 列表与详情', async ({ page }) => {
  await page.goto('clusters/host/pods');
  await page.getByRole('navigation', { name: '主导航' }).getByRole('link', { name: '全部资源' }).click();
  await expect(page.getByRole('heading', { level: 1, name: '全部资源' })).toBeVisible();
  await page.getByRole('table', { name: 'apps/v1' }).getByRole('link', { name: 'replicasets' }).click();
  await expect(page).toHaveURL(/\/console\/clusters\/host\/api-resources\/apps\/v1\/replicasets$/);
  const table = page.getByRole('table', { name: 'ReplicaSet' });
  await expect(table.getByRole('columnheader', { name: 'Desired' })).toBeVisible();
  await expect(table.getByRole('columnheader', { name: 'Images' })).toHaveCount(0);
  await table.getByRole('link', { name: 'web-5f7d9c8b6' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'web-5f7d9c8b6' })).toBeVisible();
  await expect(page.getByLabel('YAML')).toContainText('kind: ReplicaSet');
});

test('搜索 CRD 的简称，在列表里从 YAML 创建一个对象', async ({ page }) => {
  await page.goto('clusters/host/api-resources');
  await page.getByLabel('搜索资源').fill('wd');
  await page.getByRole('link', { name: 'widgets' }).click();
  await page.getByLabel('命名空间').selectOption('shop-storefront-dev');
  await expect(page.getByRole('table', { name: 'Widget' }).getByRole('link', { name: 'blue' })).toBeVisible();
  await page.getByRole('button', { name: '从 YAML 创建' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('button', { name: '创建' }).click();
  await dialog.getByRole('button', { name: '完成' }).click();
  await expect(page.getByRole('table', { name: 'Widget' }).getByRole('link', { name: 'my-widget' })).toBeVisible();
});
