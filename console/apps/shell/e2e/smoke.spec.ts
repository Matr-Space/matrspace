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

// baseURL 是 /console/，相对路径都落在控制台的前缀之下。
test('深链接直接打开集群列表', async ({ page }) => {
  await page.goto('clusters');
  await expect(page.getByRole('heading', { level: 1, name: '集群' })).toBeVisible();
  await expect(page.getByRole('cell', { name: 'member-a' })).toBeVisible();
});

test('未知路径显示宿主的“页面不存在”', async ({ page }) => {
  await page.goto('no-such-page');
  await expect(page.getByRole('heading', { level: 1, name: '页面不存在' })).toBeVisible();
});
