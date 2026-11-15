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

import { createRequire } from 'node:module';

import { pluginModuleFederation } from '@module-federation/rsbuild-plugin';
import { defineConfig } from '@rsbuild/core';
import { pluginReact } from '@rsbuild/plugin-react';

const require = createRequire(import.meta.url);

/**
 * 控制台页面与静态资源的前缀，与网关 internal/gateway/console 的 Prefix 一致：它不与网关的任何其他路径
 * （/apis、/clusters、/query、/ext、/plugins 等）重合，所以页面深链接不会落进成员集群的 API（RFC 0001 §4.1）。
 * 与 SDK 的 gatewayPaths.console 保持一致。
 */
const consoleBase = '/console';

/**
 * dev server 把这些网关路径代理到开发 hub（RFC 0001 §4.1 的 URL 空间），控制台与网关因此同源：
 * 会话 cookie、CSRF 双重提交与 Origin 校验都按同源工作（RFC 0001 §6.2、总体设计 4.8）。
 */
const gatewayPathFilter = [
  '/apis',
  '/clusters',
  '/query',
  '/ext',
  '/oauth',
  '/.well-known',
  '/login',
  '/logout',
  '/plugins',
  '/mcp',
  '/registration',
  '/ops',
];

/**
 * 开发 hub 的网关地址：默认是 kind 的 hub（make dev，NodePort 30443）；本机运行网关时
 * （make run-apiserver）设 MATR_DEV_HUB=https://127.0.0.1:9443。开发环境也走 TLS：make console-dev 用
 * NODE_EXTRA_CA_CERTS 让 Node 信任 hack/.pki/ca.crt（hack/devpki 签发的开发 CA），所以这里不关掉证书校验。
 */
const devHub = process.env.MATR_DEV_HUB ?? 'https://127.0.0.1:30443';

/** 读取已安装包的版本。package.json 里写的是 catalog: 与 workspace:*，不能直接当版本范围用。 */
function installedVersion(packageName: string): string {
  return (require(`${packageName}/package.json`) as { version: string }).version;
}

/** 宿主以单例提供的共享模块：版本取已安装的那一份，要求范围取同一主版本。 */
function singleton(packageName: string) {
  const version = installedVersion(packageName);
  return { singleton: true, version, requiredVersion: `^${version}` };
}

export default defineConfig({
  plugins: [
    pluginReact(),
    // Module Federation 2.x 的宿主（总体设计 4.8：用 Module Federation 2.x 插件，不用 Rspack 内建的 1.5 版）。
    pluginModuleFederation({
      name: 'matr_console',
      // 共享协商取“已加载的优先”（RFC 0003 §9.2、§9.5，验证 7）。默认的 version-first 会先加载全部已登记
      // remote 的入口，单例在版本不一致时取最高的那个：插件自带的回退能顶替宿主的单例（违反 §9.2），某个
      // 插件的入口返回 503 也会拖住宿主（违反 §9.5）。loaded-first 下宿主已加载的单例优先，运行时登记的
      // 插件只在首次用到时才加载。
      // TODO(RFC 0003 §17 验证 7)：在参照插件用例里断言 react、react-dom、@matrspace/sdk、@matrspace/ui 的
      // 单例版本恒为宿主的版本。
      shareStrategy: 'loaded-first',
      // 宿主不在构建时声明任何 remote：受信插件由 UIPlugin 登记，运行时从
      // /plugins/<扩展名>/<digest>/ 加载（RFC 0003 §9.5）。
      // TODO(RFC 0003 §9.5、§17 验证 7)：运行时注册 remote 与注入资源基路径，见 src/plugins/loader.ts。
      remotes: {},
      // 类型随 npm 包发布，不用 Module Federation 的 dts 插件在运行时拉取（RFC 0003 §9.3）。
      dts: false,
      // 共享模块清单（RFC 0003 §9.2）：只共享必须单例才能正确运行的模块。
      // react-dom 用前缀匹配，否则 react-dom/client 会被插件打包第二份（RFC 0003 附录 A 第 15 条）。
      // TODO(RFC 0003 §9.2、§9.6)：RFC 建议路由库不进共享清单、由 SDK 导出路由原语；
      // 这里按脚手架任务暂时共享 @tanstack/react-router，评审定稿后再删。
      // TODO(RFC 0003 §9.2)：清单改由 @matrspace/sdk/shared-modules.json 生成，宿主与插件构建预设共用。
      shared: {
        react: singleton('react'),
        'react/jsx-runtime': singleton('react'),
        'react/jsx-dev-runtime': singleton('react'),
        'react-dom': singleton('react-dom'),
        'react-dom/': singleton('react-dom'),
        '@tanstack/react-router': singleton('@tanstack/react-router'),
        '@matrspace/sdk': singleton('@matrspace/sdk'),
        '@matrspace/ui': singleton('@matrspace/ui'),
      },
    }),
  ],
  source: {
    // 入口只做一次动态导入，给共享模块的协商留出异步边界（见 src/index.ts）。
    entry: { index: './src/index.ts' },
  },
  html: {
    template: './index.html',
    title: 'MatrSpace',
  },
  output: {
    distPath: { root: 'dist' },
    // 生产环境由网关下发 CSP，script-src 限 'self'（总体设计 4.8）：不内联任何脚本。
    inlineScripts: false,
  },
  server: {
    // 页面与静态资源都在 /console/ 之下（output.assetPrefix 默认取它），与网关一致。
    base: consoleBase,
    // 前端路由：直接打开 /console/ 之下的任意深链接都返回 index.html（RFC 0003 §9.6 判定标准第 1 项）；
    // 前缀之外的路径不回退，与网关的控制台处理器一致。
    historyApiFallback: {
      rewrites: [{ from: new RegExp(`^${consoleBase}(/|$)`), to: `${consoleBase}/index.html` }],
    },
    proxy: [
      {
        pathFilter: gatewayPathFilter,
        target: devHub,
        // watch、exec、日志流等走 WebSocket。
        ws: true,
        // 校验开发 hub 的证书（信任开发 CA，见上）。
        secure: true,
        // changeOrigin 只改 Host，不改 Origin。浏览器发来的 Origin 是 dev server 的源，网关的 Origin 校验
        // 只认 --external-url 推出的源与 --dev-allowed-origins；这里把 Origin 改写成开发 hub 的源，
        // 免得在网关上放行 dev server 的源。只用于本机开发。
        changeOrigin: true,
        on: {
          proxyReq: (proxyReq) => {
            if (proxyReq.getHeader('origin') !== undefined) {
              proxyReq.setHeader('origin', new URL(devHub).origin);
            }
          },
          proxyReqWs: (proxyReq) => {
            if (proxyReq.getHeader('origin') !== undefined) {
              proxyReq.setHeader('origin', new URL(devHub).origin);
            }
          },
        },
      },
    ],
  },
});
