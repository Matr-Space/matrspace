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

// 回滚（长连接规格 W11）：模拟网关里 web 有 1.27、1.28、1.29 三个版本，当前是 1.29。
test('Deployment 回滚到上一个版本后，版本记录的当前版本与镜像变回旧值', async ({ page }) => {
  await page.goto('clusters/host/namespaces/shop-storefront-dev/deployments/web?tab=revisions');
  const revisions = page.getByRole('table', { name: '版本记录' });
  await expect(revisions.getByRole('row').nth(1)).toContainText('nginx:1.29');
  await expect(revisions.getByRole('row').nth(1)).toContainText('当前');

  await page.getByRole('button', { name: '回滚', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: '回滚 web' });
  await expect(dialog.getByText('从版本 3 回滚到版本 2。')).toBeVisible();
  await expect(dialog.getByRole('table', { name: '镜像的变化' })).toContainText('nginx:1.28');
  await dialog.getByRole('button', { name: '回滚', exact: true }).click();
  await expect(dialog).toBeHidden();

  // 版本 2 的 ReplicaSet 沿用并成为版本 4（kube-controller-manager 同法），是当前版本。
  await expect(revisions.getByRole('row').nth(1)).toContainText('4');
  await expect(revisions.getByRole('row').nth(1)).toContainText('nginx:1.28');
  await expect(revisions.getByRole('row').nth(1)).toContainText('当前');

  // 容器组里的 Pod 也换成了旧镜像。
  await page.getByRole('tab', { name: '容器组' }).click();
  await page.getByRole('table', { name: '容器组' }).getByRole('link').first().click();
  await expect(page.getByRole('tabpanel')).toContainText('nginx:1.28');
});

test('StatefulSet 按 ControllerRevision 回滚', async ({ page }) => {
  await page.goto('clusters/host/namespaces/shop-storefront-dev/statefulsets/redis');
  await page.getByRole('button', { name: '回滚', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: '回滚 redis' });
  await expect(dialog.getByText('从版本 2 回滚到版本 1。')).toBeVisible();
  await dialog.getByRole('button', { name: '回滚', exact: true }).click();
  await expect(dialog).toBeHidden();
  await page.getByRole('tab', { name: '版本记录' }).click();
  await expect(page.getByRole('table', { name: '版本记录' }).getByRole('row').nth(1)).toContainText('redis:8.0');
});
