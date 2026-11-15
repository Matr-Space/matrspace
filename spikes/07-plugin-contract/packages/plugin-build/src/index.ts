// 插件构建预设（RFC 0003 §9.3 的 @matrspace/plugin-build 的原型）。
//
// - Module Federation 2.x（@module-federation/rsbuild-plugin，不用 Rspack 内建的 1.5 版）。
// - 共享清单（RFC 0003 §9.2）：五项都是单例、import: false，插件不带自己的副本。
// - 资源基路径不写进产物：assetPrefix 为 'auto'，运行时由加载它的 URL 决定（§9.5）。
// - CSS Modules 的类名带插件名前缀，不同插件的同名文件与同名类不会撞名。
// - dts: false：类型随 npm 包发布，不在运行时拉取（§9.3）。
// - 第二条样式路：tailwind 选项指定工具链版本，CSS 里的 tailwindcss/* 导入改指该版本的文件。

import { realpathSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { pluginModuleFederation } from '@module-federation/rsbuild-plugin';
import { defineConfig, type RsbuildConfig } from '@rsbuild/core';
import { pluginReact } from '@rsbuild/plugin-react';

/** 共享清单：与宿主一致（RFC 0003 §9.2）。版本范围取宿主实现的主版本。 */
export const sharedModules = {
  react: '^19.3.1',
  'react/jsx-runtime': '^19.3.1',
  'react-dom': '^19.3.1',
  'react-dom/': '^19.3.1',
  '@matrspace/sdk': '^0.0.0',
  '@matrspace/ui': '^0.0.0',
} as const;

const here = dirname(fileURLToPath(import.meta.url));
/** 原型 workspace 的根目录（toolchains/ 在它下面）。 */
export const spikeRoot = resolve(here, '../../..');

export interface PluginBuildOptions {
  /** 扩展名，即 /plugins/<扩展名>/ 里的那一段。 */
  name: string;
  /** Module Federation 暴露的模块：键是 plugin.json 里 component 引用的名字（如 "./WidgetsPage"）。 */
  exposes: Record<string, string>;
  /** 产物目录，默认 dist。 */
  distDir?: string;
  /** 只用于反例：为真时共享模块不写 import: false，插件会打包自己的回退副本。 */
  bundleSharedFallback?: boolean;
  /** 只用于反例：完全不声明共享模块，react 等被当作普通依赖打进插件。 */
  noShared?: boolean;
  /** 只用于反例：用 Module Federation 的 getPublicPath 代替 'auto'。 */
  getPublicPath?: string;
  /** 只用于反例：CSS Modules 用构建工具的默认类名（不带插件名）。 */
  defaultCssModuleNames?: boolean;
  /**
   * 第二条样式路：插件自带 Tailwind 产物时用的工具链版本（toolchains/tw-<版本>）。
   * 不填表示插件不用 Tailwind（第一条路）。
   */
  tailwind?: string;
}

/**
 * monaco-yaml 5.5.1（2026-06）依赖的 monaco-worker-manager 2.0.1 导入 'monaco-editor/esm/vs/editor/editor.worker.js'，
 * monaco-editor 0.56（2026-07）起改了 exports（"./*" 映射到 "./esm/vs/*.js"），这个路径解析不到。按文件路径补一个别名；
 * 公开的 editor.createWebWorker 也改了参数，另用一个适配文件替换 'monaco-worker-manager'（主线程端）。
 * 宿主与插件构建都要用（插件只在打包了 ui 的反例里用到）。
 */
export function monacoAliases(): Record<string, string> {
  // monaco-editor 的 exports 不导出 package.json，按 ui 包的 node_modules 取真实路径。
  const monacoRoot = realpathSync(join(spikeRoot, 'packages', 'ui', 'node_modules', 'monaco-editor'));
  return {
    'monaco-editor/esm/vs/editor/editor.worker.js$': join(monacoRoot, 'esm', 'vs', 'editor', 'editor.worker.js'),
    // 主线程端按 monaco 0.56 起的 createWebWorker 接口重写，见该文件的说明。SPIKE_NO_MONACO_SHIM=true 时不替换（对照实验）。
    ...(process.env.SPIKE_NO_MONACO_SHIM === 'true'
      ? {}
      : { 'monaco-worker-manager$': join(spikeRoot, 'packages', 'ui', 'src', 'internal', 'monaco-worker-manager.js') }),
  };
}

/** Module Federation 容器名必须是合法的标识符。 */
export function containerName(name: string): string {
  return `matr_plugin_${name.replace(/[^a-zA-Z0-9]/g, '_')}`;
}

/**
 * 把 CSS 里的 `@import 'tailwindcss...'` 改指某个工具链目录里的同名文件，嵌套的导入随之在该目录里解析，
 * 这样同一个 workspace 里可以按不同的 Tailwind 版本构建。只用于原型。
 */
export function tailwindPostcssPlugins(version: string): unknown[] {
  const toolchain = join(spikeRoot, 'toolchains', `tw-${version}`);
  const req = createRequire(join(toolchain, 'package.json'));
  const twRoot = dirname(req.resolve('tailwindcss/package.json'));
  const rewrite = {
    postcssPlugin: 'spike-tailwind-toolchain',
    AtRule: {
      import(atRule: { params: string }) {
        atRule.params = atRule.params.replace(
          /^(['"])tailwindcss(\/[^'"]*)?\1/,
          (_m: string, q: string, sub: string | undefined) => {
            const file = sub === undefined || sub === '' ? 'index.css' : sub.slice(1);
            return `${q}${join(twRoot, file.endsWith('.css') ? file : `${file}.css`)}${q}`;
          },
        );
      },
    },
  };
  // eslint-disable-next-line @typescript-eslint/no-require-imports
  const tailwind = req('@tailwindcss/postcss') as (opts?: object) => unknown;
  return [rewrite, tailwind({ base: process.cwd() })];
}

/**
 * 原型里的反例与版本矩阵经环境变量切换，插件自己的 rsbuild.config.ts 只写名字、暴露的模块与默认的 Tailwind 版本：
 * SPIKE_DIST、SPIKE_BUNDLE_SHARED、SPIKE_NO_SHARED、SPIKE_DEFAULT_CSS_NAMES、SPIKE_GET_PUBLIC_PATH、SPIKE_PLUGIN_TW。
 */
function withEnv(options: PluginBuildOptions): PluginBuildOptions {
  const env = process.env;
  return {
    ...options,
    distDir: env.SPIKE_DIST ?? options.distDir,
    bundleSharedFallback: env.SPIKE_BUNDLE_SHARED === 'true' || options.bundleSharedFallback,
    noShared: env.SPIKE_NO_SHARED === 'true' || options.noShared,
    defaultCssModuleNames: env.SPIKE_DEFAULT_CSS_NAMES === 'true' || options.defaultCssModuleNames,
    getPublicPath: env.SPIKE_GET_PUBLIC_PATH ?? options.getPublicPath,
    tailwind: options.tailwind === undefined ? undefined : (env.SPIKE_PLUGIN_TW ?? options.tailwind),
  };
}

export function definePluginConfig(input: PluginBuildOptions): RsbuildConfig {
  const options = withEnv(input);
  const shared: Record<string, object> = {};
  for (const [mod, range] of options.noShared ? [] : Object.entries(sharedModules)) {
    shared[mod] = options.bundleSharedFallback
      ? { singleton: true, requiredVersion: range }
      : { singleton: true, import: false, requiredVersion: range };
  }
  const prefix = options.name.replace(/[^a-zA-Z0-9]/g, '_');
  // 构建信息交给 postbuild 写进 plugin.json（控制器据此核对 Tailwind 版本，RFC 0003 §17 验证 7 第二条路）。
  writeFileSync(
    '.matr-build.json',
    JSON.stringify({
      tailwind: options.tailwind ?? null,
      bundleSharedFallback: options.bundleSharedFallback === true,
      noShared: options.noShared === true,
    }) + '\n',
  );
  return defineConfig({
    plugins: [
      pluginReact(),
      pluginModuleFederation({
        name: containerName(options.name),
        exposes: options.exposes,
        filename: 'remoteEntry.js',
        manifest: true,
        dts: false,
        shared,
        ...(options.getPublicPath !== undefined ? { getPublicPath: options.getPublicPath } : {}),
      }),
    ],
    source: { entry: { index: './src/index.ts' } },
    resolve: { alias: monacoAliases() },
    tools: {
      htmlPlugin: false,
      ...(options.tailwind !== undefined
        ? {
            postcss: (_config: unknown, { addPlugins }: { addPlugins: (p: unknown[]) => void }) => {
              addPlugins(tailwindPostcssPlugins(options.tailwind as string));
            },
          }
        : {}),
      rspack: {
        output: {
          // 每个插件的分块加载全局变量互不相同。
          uniqueName: containerName(options.name),
        },
      },
    },
    output: {
      distPath: { root: options.distDir ?? 'dist' },
      assetPrefix: 'auto',
      inlineScripts: false,
      cleanDistPath: true,
      // 字体与图片一律输出为文件，用来核对它们从 /plugins/<名>/<digest>/ 取到（§9.5）。
      dataUriLimit: 0,
      // 同名字体在不同插件里不冲突：产物文件名带哈希，路径在 /plugins/<名>/<digest>/ 之下。
      filenameHash: true,
      legalComments: 'inline',
      cssModules: options.defaultCssModuleNames ? {} : { localIdentName: `${prefix}__[local]-[hash:base64:6]` },
    },
  }) as RsbuildConfig;
}
