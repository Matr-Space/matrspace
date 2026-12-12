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

// 切换集群（长连接规格 W12）：模拟网关里另有纳管集群 member-1，平台管理员在那里是 cluster-admin。
test('在 Deployment 详情页切换到 member-1：跳到同类资源列表，详情与扩缩可用', async ({ page }) => {
  await page.goto('clusters/host/namespaces/shop-storefront-dev/deployments/web');
  await expect(page.getByRole('heading', { level: 1, name: 'web' })).toBeVisible();
  await page.getByLabel('当前集群').selectOption('member-1');
  await expect(page).toHaveURL(/\/console\/clusters\/member-1\/deployments$/);
  await expect(page.getByRole('heading', { level: 1, name: 'Deployment' })).toBeVisible();
  await page.getByRole('link', { name: 'api', exact: true }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'api' })).toBeVisible();
  await page.getByRole('button', { name: '扩缩' }).click();
  await page.getByRole('dialog').getByLabel('副本数').fill('3');
  await page.getByRole('dialog').getByRole('button', { name: '确定' }).click();
  await expect(page.getByRole('dialog')).toBeHidden();
  await expect(page.getByRole('tabpanel')).toContainText('3/3');
});

test('hub 的节点只读，member-1 的节点可以创建与删除', async ({ page }) => {
  await page.goto('clusters/host/nodes');
  await expect(page.getByText('你在这个集群里对这类资源只有只读权限。')).toBeVisible();
  await expect(page.getByRole('button', { name: '从 YAML 创建' })).toHaveCount(0);
  await page.getByLabel('当前集群').selectOption('member-1');
  await expect(page).toHaveURL(/\/console\/clusters\/member-1\/nodes$/);
  await expect(page.getByRole('button', { name: '从 YAML 创建' })).toBeVisible();
  await page.getByRole('link', { name: 'member-1-node-1' }).click();
  await expect(page.getByRole('button', { name: '删除' })).toBeVisible();
});
