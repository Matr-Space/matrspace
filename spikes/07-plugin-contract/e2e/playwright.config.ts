// 验证 7 的端到端用例。浏览器用本机已装的 Google Chrome（channel: 'chrome'），不下载浏览器。
// 网关由 webServer 启动；用例之间共用 out/state.json，所以串行执行。
import { defineConfig } from '@playwright/test';

const port = Number(process.env.SPIKE_PORT ?? 20700);

export default defineConfig({
  testDir: '.',
  outputDir: '../out/test-results',
  fullyParallel: false,
  workers: 1,
  timeout: 120_000,
  reporter: [['list'], ['json', { outputFile: '../out/logs/e2e-results.json' }]],
  use: {
    baseURL: `http://127.0.0.1:${port}`,
    channel: process.env.SPIKE_BROWSER_CHANNEL ?? 'chrome',
    headless: true,
    trace: 'off',
  },
  webServer: {
    command: `node ../gateway/server.mjs`,
    env: { PORT: String(port) },
    url: `http://127.0.0.1:${port}/favicon.ico`,
    reuseExistingServer: false,
    stdout: 'pipe',
  },
});
