// 验证 7 的宿主：Module Federation 2.x 宿主 + TanStack Router + 运行时插件加载器。
//
// 与脚手架 console/apps/shell 的区别（按 RFC 0003 §9.2、§9.6）：
// - 共享清单只有五项（react、react-dom 含前缀、react/jsx-runtime、@matrspace/sdk、@matrspace/ui），路由库不共享；
// - Tailwind 经 toolchains/tw-<版本> 构建，SPIKE_HOST_TW 切换版本（第二条样式路的“宿主升级补丁版本”用例）；
// - 产物目录可由 SPIKE_HOST_DIST 指定，网关按状态文件选用哪一份宿主产物；
// - SPIKE_HOST_SHARE_STRATEGY=version-first 只用于对照（验证 7 复核后补）：看高版本的回退副本在这一策略下会不会顶替宿主的实例。
import { createRequire } from 'node:module';

import { monacoAliases, tailwindPostcssPlugins } from '@matrspace/plugin-build';
import { pluginModuleFederation } from '@module-federation/rsbuild-plugin';
import { defineConfig } from '@rsbuild/core';
import { pluginReact } from '@rsbuild/plugin-react';

const require = createRequire(import.meta.url);

function singleton(packageName: string) {
  const version = (require(`${packageName}/package.json`) as { version: string }).version;
  return { singleton: true, version, requiredVersion: `^${version}` };
}

const tailwind = process.env.SPIKE_HOST_TW ?? '4.3.5';

export default defineConfig({
  // 只在排查时用 development（不压缩、保留 React 的完整报错）；验证用的产物一律是 production。
  mode: process.env.SPIKE_HOST_MODE === 'development' ? 'development' : 'production',
  plugins: [
    pluginReact({ fastRefresh: false }),
    pluginModuleFederation({
      name: 'matr_console',
      shareStrategy: process.env.SPIKE_HOST_SHARE_STRATEGY === 'version-first' ? 'version-first' : 'loaded-first',
      remotes: {},
      dts: false,
      shared: {
        react: singleton('react'),
        'react/jsx-runtime': singleton('react'),
        'react-dom': singleton('react-dom'),
        'react-dom/': singleton('react-dom'),
        '@matrspace/sdk': singleton('@matrspace/sdk'),
        '@matrspace/ui': singleton('@matrspace/ui'),
      },
    }),
  ],
  source: {
    entry: { index: './src/index.ts' },
    define: { 'process.env.SPIKE_HOST_TW': JSON.stringify(tailwind) },
  },
  resolve: { alias: monacoAliases() },
  html: { template: './index.html', title: 'MatrSpace spike' },
  tools: {
    postcss: (_config, { addPlugins }) => {
      addPlugins(tailwindPostcssPlugins(tailwind) as never[]);
    },
    rspack: (config) => {
      // Perses 的包声明 "type": "module"，Rspack 按严格 ESM 处理，`import X from 'mdi-material-ui/PencilOutline'`
      // 拿到的是 CommonJS 的 module.exports 对象而不是组件（React 报 #130）。对这些包改用宽松的互操作。
      // 与 CSP 无关，是嵌入 Perses 时构建上要处理的一点（RFC 0003 §10.4）。
      config.module ??= {};
      config.module.rules ??= [];
      config.module.rules.push({ test: /[\\/]@perses-dev[\\/].*\.js$/, type: 'javascript/auto' });
      return config;
    },
  },
  output: {
    distPath: { root: process.env.SPIKE_HOST_DIST ?? 'dist' },
    assetPrefix: '/console/',
    inlineScripts: false,
    cleanDistPath: true,
    legalComments: 'inline',
  },
  dev: { assetPrefix: '/console/', hmr: false, liveReload: false },
  performance: { printFileSize: false },
});
