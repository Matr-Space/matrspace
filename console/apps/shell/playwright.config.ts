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

import { defineConfig, devices } from '@playwright/test';

/*
 * 控制台的 Playwright 配置（总体设计 10.2 测试分层的最后一层）。
 *
 * 脚手架阶段只留配置与一条冒烟用例，不下载浏览器，也不进 pnpm test；
 * 需要时先在本机或 CI 里安装浏览器，再运行 pnpm --filter @matrspace/shell run e2e。
 * 用例针对构建产物（rsbuild preview）：webServer 先以模拟客户端（PUBLIC_MATR_MOCK_API=true）构建，
 * 再 preview；页面都在 /console/ 之下（与网关一致）。
 * TODO(总体设计 10.2、11.1 第 7 项)：接入 make dev 的 kind 环境；补上验证 7 的截图对比
 * （三类页面 × 两种视口 × 两种主题，RFC 0003 §17）。
 */

const port = 4391;

export default defineConfig({
  testDir: './e2e',
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 2 : 0,
  reporter: 'list',
  use: {
    baseURL: `http://127.0.0.1:${port}/console/`,
    trace: 'on-first-retry',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
  webServer: {
    command: `rsbuild build && rsbuild preview --host 127.0.0.1 --port ${port}`,
    env: { PUBLIC_MATR_MOCK_API: 'true' },
    url: `http://127.0.0.1:${port}/console/`,
    reuseExistingServer: !process.env.CI,
  },
});
