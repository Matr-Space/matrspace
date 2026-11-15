#!/usr/bin/env node
// 控制器在安装时对 ui 子制品做的核对（RFC 0003 §9.2、§9.4、§9.7 第二条路）的原型。只读产物目录，不执行其中的代码。
//
// 用法：matr-plugin-check <产物目录> [--host-api 0.0.0] [--host-tailwind 4.3.5] [--json]
//
// 核对项：
//   api        plugin.json 的 pluginAPI 范围含宿主的插件 API 版本
//   exposes    contributions 里的每个 component 都是 Module Federation 清单里暴露的模块
//   files      plugin.json 的 files 与产物一致（sha256）
//   shared     （清单法）五个共享模块若出现在清单的 shared 里，都不带自己的副本（version 为空、assets 为空）
//   signature  （产物法）JS 产物里没有这五个模块的特征字符串
//   tailwind   插件带 Tailwind 产物时，它的 主.次 与宿主相同；声明的版本与 CSS 注释里的版本一致
//   css        （第一条样式路）样式产物里只有带 "<插件名>__" 前缀的类选择器（@font-face 等 at 规则除外），
//              即没有全局选择器，也不会与别的插件同名的类相撞
//   publicpath 清单的 publicPath 为 auto，且没有 getPublicPath（它在运行时经 new Function 求值，CSP 下不能用，
//              也意味着基路径写死在产物里，RFC 0003 §9.5）
import { createHash } from 'node:crypto';
import { readdirSync, readFileSync, statSync } from 'node:fs';
import { join, relative, sep } from 'node:path';

const args = process.argv.slice(2);
const dist = args[0];
if (dist === undefined) {
  console.error('usage: matr-plugin-check <dist> [--host-api X] [--host-tailwind X] [--json]');
  process.exit(2);
}
const opt = (name, def) => {
  const i = args.indexOf(name);
  return i >= 0 ? args[i + 1] : def;
};
const hostApi = opt('--host-api', '0.0.0');
const hostTailwind = opt('--host-tailwind', '4.3.5');
const asJson = args.includes('--json');

const plugin = JSON.parse(readFileSync(join(dist, 'plugin.json'), 'utf8'));
const mf = JSON.parse(readFileSync(join(dist, plugin.remote), 'utf8'));
const results = [];
const add = (id, ok, detail) => results.push({ id, ok, detail });

// --- api：只支持 ">=a.b.c <x.y.z" 这一种写法（RFC 0003 §9.4 的示例） ---
const parse = (v) => v.split('.').map(Number);
const cmp = (a, b) => {
  for (let i = 0; i < 3; i++) if (a[i] !== b[i]) return a[i] - b[i];
  return 0;
};
{
  const m = /^>=(\S+)\s+<(\S+)$/.exec(plugin.pluginAPI ?? '');
  const ok = m !== null && cmp(parse(hostApi), parse(m[1])) >= 0 && cmp(parse(hostApi), parse(m[2])) < 0;
  add('api', ok, `pluginAPI ${plugin.pluginAPI} vs host ${hostApi}`);
}

// --- publicpath ---
{
  const meta = mf.metaData ?? {};
  const ok = meta.publicPath === 'auto' && meta.getPublicPath === undefined;
  add('publicpath', ok, ok ? 'publicPath auto' : `publicPath=${JSON.stringify(meta.publicPath)} getPublicPath=${JSON.stringify(meta.getPublicPath)}`);
}

// --- exposes ---
{
  const exposed = new Set(mf.exposes.map((e) => e.path));
  const missing = plugin.contributions.filter((c) => c.component !== undefined && !exposed.has(c.component));
  add('exposes', missing.length === 0, missing.length === 0 ? `${exposed.size} exposed` : `missing: ${missing.map((c) => c.component).join(', ')}`);
}

// --- files ---
function walk(dir) {
  const out = [];
  for (const entry of readdirSync(dir)) {
    const p = join(dir, entry);
    if (statSync(p).isDirectory()) out.push(...walk(p));
    else out.push(p);
  }
  return out;
}
{
  const bad = plugin.files.filter(
    (f) => createHash('sha256').update(readFileSync(join(dist, f.path))).digest('hex') !== f.sha256,
  );
  add('files', bad.length === 0, bad.length === 0 ? `${plugin.files.length} files ok` : `digest mismatch: ${bad.map((f) => f.path).join(', ')}`);
}

// --- shared（清单法） ---
const singletonModules = ['react', 'react-dom', 'react/jsx-runtime', '@matrspace/sdk', '@matrspace/ui'];
const isSingleton = (name) => singletonModules.includes(name) || name.startsWith('react-dom/');
{
  const offenders = [];
  const seen = [];
  for (const s of mf.shared ?? []) {
    if (!isSingleton(s.name)) continue;
    seen.push(s.name);
    const assets = [...s.assets.js.sync, ...s.assets.js.async, ...s.assets.css.sync, ...s.assets.css.async];
    if (s.version !== '' || assets.length > 0) offenders.push(`${s.name}@${s.version} (${assets.length} assets)`);
  }
  add('shared', offenders.length === 0, offenders.length === 0 ? `declared without copy: ${seen.join(', ') || '-'}` : `bundles own copy: ${offenders.join('; ')}`);
}

// --- signature（产物法）：只看 JS 产物 ---
// 特征取“定义处”的写法：react-dom 会读 react 的内部对象，所以 react 的特征是对它赋值，而不是出现这个名字。
const signatures = {
  react: /__CLIENT_INTERNALS_DO_NOT_USE_OR_WARN_USERS_THEY_CANNOT_UPGRADE\s*=[^=]/,
  'react/jsx-runtime': /\.jsxs\s*=/,
  'react-dom': /__DOM_INTERNALS_DO_NOT_USE_OR_WARN_USERS_THEY_CANNOT_UPGRADE\s*=[^=]/,
  'react-dom/client': /__reactContainer\$/,
  '@matrspace/sdk': /useScope must be used within a ScopeProvider/,
  '@matrspace/ui': /inline-flex items-center justify-center gap-2 rounded-md border font-medium/,
};
{
  const js = walk(dist)
    .filter((p) => p.endsWith('.js'))
    .map((p) => ({ path: relative(dist, p).split(sep).join('/'), text: readFileSync(p, 'utf8') }));
  const found = [];
  for (const [mod, sig] of Object.entries(signatures)) {
    const hit = js.find((f) => sig.test(f.text));
    if (hit !== undefined) found.push(`${mod} in ${hit.path}`);
  }
  add('signature', found.length === 0, found.length === 0 ? 'no known module signatures' : found.join('; '));
}

// --- tailwind ---
{
  const declared = plugin.build?.tailwind ?? null;
  const fromCss = plugin.build?.tailwindFromCss ?? [];
  if (declared === null && fromCss.length === 0) {
    add('tailwind', true, 'plugin ships no Tailwind output');
  } else {
    const mm = (v) => v.split('.').slice(0, 2).join('.');
    const versions = new Set([...(declared === null ? [] : [declared]), ...fromCss]);
    const consistent = versions.size === 1;
    const sameMinor = [...versions].every((v) => mm(v) === mm(hostTailwind));
    add('tailwind', consistent && sameMinor, `plugin ${[...versions].join(',')} vs host ${hostTailwind}${consistent ? '' : ' (declared and css disagree)'}`);
  }
}

// --- css（第一条样式路）：只对不带 Tailwind 产物的插件核对 ---
{
  const usesTailwind = (plugin.build?.tailwind ?? null) !== null || (plugin.build?.tailwindFromCss ?? []).length > 0;
  if (usesTailwind) {
    add('css', true, 'skipped (plugin ships Tailwind output)');
  } else {
    const prefix = `.${plugin.name.replace(/[^a-zA-Z0-9]/g, '_')}__`;
    const bad = [];
    for (const f of walk(dist).filter((p) => p.endsWith('.css'))) {
      const text = readFileSync(f, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
      for (const m of text.matchAll(/([^{};]+)\{/g)) {
        const sel = m[1].trim();
        if (sel === '' || sel.startsWith('@') || /^(from|to|\d+%)$/.test(sel)) continue;
        for (const part of sel.split(',').map((x) => x.trim())) if (!part.startsWith(prefix)) bad.push(part);
      }
    }
    add('css', bad.length === 0, bad.length === 0 ? `all selectors start with ${prefix}` : `selectors without ${prefix}: ${[...new Set(bad)].slice(0, 5).join(' ')}`);
  }
}

const ok = results.every((r) => r.ok);
if (asJson) {
  console.log(JSON.stringify({ plugin: plugin.name, dist, ok, results }, null, 2));
} else {
  for (const r of results) console.log(`${r.ok ? 'PASS' : 'FAIL'}  ${r.id.padEnd(9)} ${r.detail}`);
  console.log(ok ? 'ACCEPT' : 'REJECT');
}
process.exit(ok ? 0 : 1);
