#!/usr/bin/env node
// 控制器在安装时对 ui 子制品做的核对（RFC 0003 §9.2、§9.4、§9.7 第二条路）的原型。只读产物目录，不执行其中的代码。
//
// 用法：matr-plugin-check <产物目录> [--host-api 0.0.0] [--host-tailwind 4.3.5] [--host-tokens tokens.css] [--json]
//
// 核对项：
//   api        plugin.json 的 pluginAPI 范围含宿主的插件 API 版本
//   exposes    contributions 里的每个 component 都是 Module Federation 清单里暴露的模块
//   files      plugin.json 的 files 与产物一致（sha256）
//   shared     （清单法）五个共享模块若出现在清单的 shared 里，都不带自己的副本（version 为空、assets 为空）。
//              漏声明的模块不出现在清单里，这一项看不到它们
//   bundled    （构建记录法，复核后补）plugin.json 的 build.bundledPackages（构建预设按打包器的模块图写出，
//              与摇树无关）里没有 react、react-dom、@matrspace/sdk、@matrspace/ui；没有这份记录即拒绝
//   signature  （产物法）JS 产物里没有这五个模块的特征。sdk、ui 用入口里的副本标记（入口有副作用，摇树去不掉）；
//              react 系用模块顶层必然留下的写法（尽力而为：取决于压缩器，复核后换掉了会被摇树去掉的旧特征）
//   tailwind   插件带 Tailwind 产物时，它的 主.次 与宿主相同；声明的版本与 CSS 注释里的版本一致
//   css        （第一条样式路）见 css-rules.mjs：选择器的每个复合部分都带 .<插件名>__ 类；at 规则白名单
//              （@media、@supports、@container、@starting-style 递归；@font-face、@keyframes 名字带插件名；
//              @property、@layer、@import 等一律拒绝）；自定义属性只能声明插件自己的；var() 只引用 --matr-* 令牌
//   publicpath 清单的 publicPath 为 auto，且没有 getPublicPath（它在运行时经 new Function 求值，CSP 下不能用，
//              也意味着基路径写死在产物里，RFC 0003 §9.5）
import { createHash } from 'node:crypto';
import { readdirSync, readFileSync, statSync } from 'node:fs';
import { dirname, join, relative, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

import { checkPluginCss, readTokenNames } from './css-rules.mjs';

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
const tokensFile = opt('--host-tokens', join(dirname(fileURLToPath(import.meta.url)), '..', '..', 'ui', 'src', 'styles', 'tokens.css'));
const hostTokens = readTokenNames(readFileSync(tokensFile, 'utf8'));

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

// --- bundled（构建记录法） ---
const singletonPackages = ['react', 'react-dom', '@matrspace/sdk', '@matrspace/ui'];
{
  const bundled = plugin.build?.bundledPackages;
  if (!Array.isArray(bundled)) {
    add('bundled', false, 'no build.bundledPackages in plugin.json (not built with @matrspace/plugin-build)');
  } else {
    const hits = bundled.filter((p) => singletonPackages.includes(p.replace(/@[^@]*$/, '')));
    add('bundled', hits.length === 0, hits.length === 0 ? `${bundled.length} packages bundled, none shared-only` : `bundles ${hits.join(', ')}`);
  }
}

// --- signature（产物法）：只看 JS 产物 ---
// sdk、ui：入口里的副本标记（入口列在 package.json 的 sideEffects 里，只要包里任何代码被打进来，标记就在）。
// react 系：取模块顶层必然执行、压缩器不会删的写法，而不是可能被摇树去掉的导出或报错文字（复核前的特征
// __CLIENT_INTERNALS...= 与 useScope 的报错文字都会在插件不用相应导出时消失）。仍是尽力而为。
const signatures = {
  react: [
    /isPureReactComponent=(?:!0|true)/, // react 顶层：PureComponent 原型上的标记（react-dom 只读它）
    /\{H:null(?:,[A-Z]:null)*\}/, // react 顶层：hooks 的分派对象（压缩器会删掉没用到的字段，只认 H 开头）
    /__CLIENT_INTERNALS_DO_NOT_USE_OR_WARN_USERS_THEY_CANNOT_UPGRADE\s*=[^=]/,
  ],
  'react/jsx-runtime': [
    /\$\$typeof:[\w$]+,type:[\w$]+,key:[\w$]+,ref:void 0!==/, // 元素对象的字面量（jsx-runtime 与 react 的 createElement 都有）
    /\.jsxs\s*=/,
  ],
  'react-dom': [/__DOM_INTERNALS_DO_NOT_USE_OR_WARN_USERS_THEY_CANNOT_UPGRADE\s*=[^=]/, /__reactContainer\$/, /__reactFiber\$/],
  '@matrspace/sdk': [/matr-module-copy:@matrspace\/sdk/, /useScope must be used within a ScopeProvider/],
  '@matrspace/ui': [/matr-module-copy:@matrspace\/ui/, /inline-flex items-center justify-center gap-2 rounded-md border font-medium/],
};
{
  const js = walk(dist)
    .filter((p) => p.endsWith('.js'))
    .map((p) => ({ path: relative(dist, p).split(sep).join('/'), text: readFileSync(p, 'utf8') }));
  const found = [];
  for (const [mod, sigs] of Object.entries(signatures)) {
    for (const sig of sigs) {
      const hit = js.find((f) => sig.test(f.text));
      if (hit !== undefined) {
        found.push(`${mod} in ${hit.path} (${sig.source.slice(0, 32)})`);
        break;
      }
    }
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

// --- css（第一条样式路）：只对不带 Tailwind 产物的插件核对，规则见 css-rules.mjs ---
{
  const usesTailwind = (plugin.build?.tailwind ?? null) !== null || (plugin.build?.tailwindFromCss ?? []).length > 0;
  if (usesTailwind) {
    add('css', true, 'skipped (plugin ships Tailwind output)');
  } else {
    const problems = [];
    const counts = { files: 0, rules: 0, selectors: 0, atRules: {}, varRefs: 0 };
    for (const f of walk(dist).filter((p) => p.endsWith('.css'))) {
      const r = checkPluginCss(readFileSync(f, 'utf8'), { name: plugin.name, tokens: hostTokens, file: relative(dist, f).split(sep).join('/') });
      problems.push(...r.problems);
      counts.files++;
      counts.rules += r.counts.rules;
      counts.selectors += r.counts.selectors;
      counts.varRefs += r.counts.varRefs;
      for (const [k, v] of Object.entries(r.counts.atRules)) counts.atRules[k] = (counts.atRules[k] ?? 0) + v;
    }
    const at = Object.entries(counts.atRules).map(([k, v]) => `@${k}×${v}`).join(' ') || 'no at-rules';
    add(
      'css',
      problems.length === 0,
      problems.length === 0
        ? `${counts.files} files, ${counts.selectors} selectors all scoped to .${plugin.name.replace(/[^a-zA-Z0-9]/g, '_')}__, ${at}, ${counts.varRefs} var() all --matr-* tokens`
        : `${problems.length} problems: ${[...new Set(problems)].slice(0, 6).join(' | ')}`,
    );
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
