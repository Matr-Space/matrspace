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

// 工作负载 → 容器组 → 日志（长连接规格 W11）。终端入口随 W10（计划 P2.12）加上。
test('Deployment 的容器组里打开某个 Pod 的日志', async ({ page }) => {
  await page.goto('clusters/host/deployments?namespace=shop-storefront-dev');
  await page.getByRole('link', { name: 'web', exact: true }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'web' })).toBeVisible();
  await page.getByRole('tab', { name: '容器组' }).click();
  await expect(page).toHaveURL(/tab=pods/);
  const pods = page.getByRole('table', { name: '容器组' });
  await expect(pods.getByRole('row')).toHaveCount(3);
  await pods.getByRole('link', { name: '查看 web-5f7d9c8b6-2xkzq 的日志' }).click();
  await expect(page).toHaveURL(/\/pods\/web-5f7d9c8b6-2xkzq\?.*tab=logs/);
  await expect(page.getByRole('tab', { name: '日志' })).toHaveAttribute('aria-selected', 'true');
  await expect(page.getByLabel('日志内容')).toContainText('[web] web-5f7d9c8b6-2xkzq');
});

test('StatefulSet 的容器组按序号列出 Pod', async ({ page }) => {
  await page.goto('clusters/host/namespaces/shop-storefront-dev/statefulsets/redis?tab=pods');
  await expect(page.getByRole('table', { name: '容器组' }).getByRole('link', { name: 'redis-0', exact: true })).toBeVisible();
});
