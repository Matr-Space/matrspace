// 运行时插件加载器（RFC 0003 §9.1、§9.4、§9.5）。
//
// 1. 从网关取已启用、未暂停的 UIPlugin 列表（原型里是 /apis/extension.matrspace.com/v1alpha1/uiplugins）。
// 2. 逐个取 /plugins/<名>/<digest>/plugin.json，按 pluginAPI 范围核对宿主的插件 API 版本，不兼容的不加载。
// 3. 经 Module Federation 运行时登记 remote，入口是 /plugins/<名>/<digest>/mf-manifest.json：资源基路径由这个 URL
//    决定，产物里不写死（§9.5）。登记不发请求，组件只在首次用到时加载（§9.6 判定标准第 3 项）。
// 4. 把 contributions 转成扩展点登记项，component 解析成按需加载的组件。
import { registerRemotes, loadRemote } from '@module-federation/enhanced/runtime';
import {
  gatewayPaths,
  PLUGIN_API_VERSION,
  type ComponentLoader,
  type Contribution,
  type MessageCatalog,
  type PluginManifest,
} from '@matrspace/sdk';
import type { ComponentType } from 'react';

export interface UIPluginItem {
  metadata: { name: string };
  spec: { uiDigest: string; enabled: boolean; suspended: boolean; pluginAPI?: string };
}

export interface LoadedPlugin {
  name: string;
  digest: string;
  base: string;
  manifest: PluginManifest & { messages?: MessageCatalog };
  contributions: Contribution[];
}

export interface PluginLoadFailure {
  name: string;
  reason: string;
}

/** Module Federation 容器名：与 @matrspace/plugin-build 的 containerName 相同的约定。 */
export function containerName(name: string): string {
  return `matr_plugin_${name.replace(/[^a-zA-Z0-9]/g, '_')}`;
}

function parseVersion(v: string): [number, number, number] {
  const [a = 0, b = 0, c = 0] = v.split('.').map(Number);
  return [a, b, c];
}

function cmp(a: [number, number, number], b: [number, number, number]): number {
  for (let i = 0; i < 3; i++) {
    if (a[i] !== b[i]) return (a[i] ?? 0) - (b[i] ?? 0);
  }
  return 0;
}

/** 只支持 ">=a.b.c <x.y.z"（RFC 0003 §9.4 的写法）。 */
export function rangeContains(range: string, version: string): boolean {
  const m = /^>=(\S+)\s+<(\S+)$/.exec(range.trim());
  if (m === null) return false;
  const v = parseVersion(version);
  return cmp(v, parseVersion(m[1] ?? '')) >= 0 && cmp(v, parseVersion(m[2] ?? '')) < 0;
}

/** 每个 (插件, 组件) 只建一个加载函数，React.lazy 据此只加载一次。 */
function componentLoader<P>(plugin: string, component: string): ComponentLoader<P> {
  const id = `${plugin}/${component.replace(/^\.\//, '')}`;
  return async () => {
    window.__SPIKE_LOADS__?.push(id);
    const mod = await loadRemote<{ default: ComponentType<P> }>(id);
    if (mod === null || mod === undefined) {
      throw new Error(`plugin module ${id} is not available`);
    }
    return mod;
  };
}

declare global {
  interface Window {
    __SPIKE_LOADS__?: string[];
  }
}
window.__SPIKE_LOADS__ = [];

export async function loadEnabledPlugins(): Promise<{ plugins: LoadedPlugin[]; failures: PluginLoadFailure[] }> {
  const failures: PluginLoadFailure[] = [];
  let items: UIPluginItem[] = [];
  try {
    const res = await fetch('/apis/extension.matrspace.com/v1alpha1/uiplugins', { credentials: 'same-origin' });
    items = ((await res.json()) as { items: UIPluginItem[] }).items;
  } catch (e) {
    failures.push({ name: '*', reason: `list uiplugins: ${String(e)}` });
  }
  const plugins: LoadedPlugin[] = [];
  for (const item of items) {
    const name = item.metadata.name;
    if (!item.spec.enabled || item.spec.suspended) continue;
    const base = gatewayPaths.plugin(name, item.spec.uiDigest);
    try {
      const res = await fetch(`${base}plugin.json`, { credentials: 'same-origin' });
      if (!res.ok) {
        failures.push({ name, reason: `plugin.json: HTTP ${res.status}` });
        continue;
      }
      const manifest = (await res.json()) as LoadedPlugin['manifest'];
      if (!rangeContains(manifest.pluginAPI, PLUGIN_API_VERSION)) {
        failures.push({ name, reason: `pluginAPI ${manifest.pluginAPI} excludes ${PLUGIN_API_VERSION}` });
        continue;
      }
      const contributions: Contribution[] = [];
      for (const c of manifest.contributions) {
        if ('component' in c && typeof c.component === 'string') {
          contributions.push({ ...c, component: componentLoader(name, c.component) } as Contribution);
        } else {
          contributions.push(c as Contribution);
        }
      }
      plugins.push({ name, digest: item.spec.uiDigest, base, manifest, contributions });
    } catch (e) {
      failures.push({ name, reason: String(e) });
    }
  }
  if (plugins.length > 0) {
    registerRemotes(
      plugins.map((p) => ({ name: containerName(p.name), alias: p.name, entry: `${p.base}mf-manifest.json` })),
    );
  }
  return { plugins, failures };
}

/** 合并插件的消息：键必须以 "<扩展名>." 开头，否则拒绝合并（RFC 0003 §10.5）。 */
export function mergeMessages(target: Record<string, Record<string, string>>, plugin: LoadedPlugin): string[] {
  const rejected: string[] = [];
  for (const [locale, messages] of Object.entries(plugin.manifest.messages ?? {})) {
    const into = (target[locale] ??= {});
    for (const [key, value] of Object.entries(messages ?? {})) {
      if (!key.startsWith(`${plugin.name}.`)) {
        rejected.push(key);
        continue;
      }
      into[key] = value;
    }
  }
  return rejected;
}
