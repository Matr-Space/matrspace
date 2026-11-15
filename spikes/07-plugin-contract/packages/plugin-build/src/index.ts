// 插件构建预设（RFC 0003 §9.3 的 @matrspace/plugin-build 的原型）。
//
// - Module Federation 2.x（@module-federation/rsbuild-plugin，不用 Rspack 内建的 1.5 版）。
// - 共享清单（RFC 0003 §9.2）：五项都是单例、import: false，插件不带自己的副本。
// - 资源基路径不写进产物：assetPrefix 为 'auto'，运行时由加载它的 URL 决定（§9.5）。
// - CSS Modules 的类名带插件名前缀，不同插件的同名文件与同名类不会撞名。
// - dts: false：类型随 npm 包发布，不在运行时拉取（§9.3）。
// - 第二条样式路：tailwind 选项指定工具链版本，CSS 里的 tailwindcss/* 导入改指该版本的文件。

import { existsSync, readFileSync, realpathSync, writeFileSync } from 'node:fs';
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
  /**
   * 只用于反例：共享清单里漏掉这几项（其余照常 import: false），漏掉的模块被当作普通依赖打进插件。
   * 写 'react-dom' 时连同前缀匹配 'react-dom/' 一起去掉。
   */
  omitShared?: string[];
  /**
   * 只用于反例：与 bundleSharedFallback 一起用，回退副本对外宣称比宿主高的版本
   * （react 系 19.99.0，sdk、ui 0.0.1），核对 loaded-first 下高版本的回退副本会不会顶替宿主的实例。
   */
  higherFallbackVersion?: boolean;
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

/**
 * 构建记录（RFC 0003 §9.2，验证 7 复核后补）：产物的分块里实际打进了哪些包。按每个模块的真实路径向上找带 name 的
 * package.json 取包名与版本（workspace 里的包经 pnpm 链接，真实路径在 packages/ 下，同样找得到）；插件自己的包不算。
 * 写到 .matr-bundled.json，postbuild 把它并进 plugin.json 的 build.bundledPackages，控制器据此核对五个共享模块
 * 没有被打进插件。它与摇树无关：模块只要进了分块就会列出，哪怕它的函数与报错文字都被压缩器去掉。
 */
export class BundledPackagesPlugin {
  apply(compiler: { context: string; hooks: { done: { tap: (name: string, fn: (stats: { toJson: (o: object) => unknown }) => void) => void } } }): void {
    compiler.hooks.done.tap('matr-bundled-packages', (stats) => {
      interface M { nameForCondition?: string; orphan?: boolean; chunks?: unknown[]; modules?: M[] }
      const json = stats.toJson({ all: false, modules: true, nestedModules: true, orphanModules: false, ids: true }) as { modules?: M[] };
      const own = realpathSync(compiler.context);
      const cache = new Map<string, string | null>();
      const pkgOf = (file: string): string | null => {
        let dir = dirname(file);
        const seen: string[] = [];
        let found: string | null = null;
        while (dir !== dirname(dir)) {
          if (cache.has(dir)) {
            found = cache.get(dir) ?? null;
            break;
          }
          seen.push(dir);
          const pj = join(dir, 'package.json');
          if (existsSync(pj)) {
            const j = JSON.parse(readFileSync(pj, 'utf8')) as { name?: string; version?: string };
            if (typeof j.name === 'string') {
              found = realpathSync(dir) === own ? null : `${j.name}@${j.version ?? ''}`;
              break;
            }
          }
          dir = dirname(dir);
        }
        for (const d of seen) cache.set(d, found);
        return found;
      };
      const packages = new Set<string>();
      const visit = (m: M, inChunk: boolean) => {
        if (inChunk && typeof m.nameForCondition === 'string' && m.nameForCondition.startsWith('/')) {
          const p = pkgOf(m.nameForCondition.split('?')[0] as string);
          if (p !== null) packages.add(p);
        }
        for (const n of m.modules ?? []) visit(n, inChunk);
      };
      for (const m of json.modules ?? []) visit(m, m.orphan !== true && (m.chunks?.length ?? 1) > 0);
      writeFileSync('.matr-bundled.json', JSON.stringify([...packages].sort(), null, 1) + '\n');
    });
  }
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
 * SPIKE_DIST、SPIKE_BUNDLE_SHARED、SPIKE_NO_SHARED、SPIKE_OMIT_SHARED、SPIKE_FALLBACK_HIGHER、SPIKE_DEFAULT_CSS_NAMES、
 * SPIKE_GET_PUBLIC_PATH、SPIKE_PLUGIN_TW。
 */
function withEnv(options: PluginBuildOptions): PluginBuildOptions {
  const env = process.env;
  return {
    ...options,
    distDir: env.SPIKE_DIST ?? options.distDir,
    bundleSharedFallback: env.SPIKE_BUNDLE_SHARED === 'true' || options.bundleSharedFallback,
    noShared: env.SPIKE_NO_SHARED === 'true' || options.noShared,
    omitShared: env.SPIKE_OMIT_SHARED !== undefined ? env.SPIKE_OMIT_SHARED.split(',').filter((x) => x !== '') : options.omitShared,
    higherFallbackVersion: env.SPIKE_FALLBACK_HIGHER === 'true' || options.higherFallbackVersion,
    defaultCssModuleNames: env.SPIKE_DEFAULT_CSS_NAMES === 'true' || options.defaultCssModuleNames,
    getPublicPath: env.SPIKE_GET_PUBLIC_PATH ?? options.getPublicPath,
    tailwind: options.tailwind === undefined ? undefined : (env.SPIKE_PLUGIN_TW ?? options.tailwind),
  };
}

export function definePluginConfig(input: PluginBuildOptions): RsbuildConfig {
  const options = withEnv(input);
  const shared: Record<string, object> = {};
  const omitted = new Set((options.omitShared ?? []).flatMap((m) => (m === 'react-dom' ? ['react-dom', 'react-dom/'] : [m])));
  const higher = (mod: string) => (mod.startsWith('@matrspace/') ? '0.0.1' : '19.99.0');
  for (const [mod, range] of options.noShared ? [] : Object.entries(sharedModules)) {
    if (omitted.has(mod)) continue;
    shared[mod] = options.bundleSharedFallback
      ? { singleton: true, requiredVersion: range, ...(options.higherFallbackVersion ? { version: higher(mod) } : {}) }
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
      omitShared: [...omitted],
      higherFallbackVersion: options.higherFallbackVersion === true,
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
        plugins: [new BundledPackagesPlugin()],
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
