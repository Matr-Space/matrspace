#!/usr/bin/env node
// 构建后生成 plugin.json（RFC 0003 §9.4）：取插件目录下的 plugin.src.json，补上 remote、files（每个文件的 sha256）
// 与 build（构建信息：Tailwind 版本、打进产物的包等，供控制器核对）。
// 第一条样式路的插件，再按控制器的同一套规则（css-rules.mjs）核对样式产物，不通过时退出码 3（构建失败），
// 让作者在构建时就看到；plugin.json 仍照写，便于用控制器的核对复现。
// 用法：matr-plugin-postbuild [产物目录，默认 dist；也可用环境变量 SPIKE_DIST]
import { createHash } from 'node:crypto';
import { existsSync, readdirSync, readFileSync, statSync, writeFileSync } from 'node:fs';
import { dirname, join, relative, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

import { checkPluginCss, readTokenNames } from './css-rules.mjs';

const dist = process.argv[2] ?? process.env.SPIKE_DIST ?? 'dist';
const src = JSON.parse(readFileSync('plugin.src.json', 'utf8'));
const buildInfo = existsSync('.matr-build.json') ? JSON.parse(readFileSync('.matr-build.json', 'utf8')) : {};
// 构建预设里的 BundledPackagesPlugin 写出的构建记录：产物分块里实际打进了哪些包（RFC 0003 §9.2）。
const bundledPackages = existsSync('.matr-bundled.json') ? JSON.parse(readFileSync('.matr-bundled.json', 'utf8')) : undefined;

function walk(dir) {
  const out = [];
  for (const entry of readdirSync(dir)) {
    const p = join(dir, entry);
    if (statSync(p).isDirectory()) out.push(...walk(p));
    else out.push(p);
  }
  return out;
}

const files = walk(dist)
  .map((p) => relative(dist, p).split(sep).join('/'))
  .filter((p) => p !== 'plugin.json' && !p.endsWith('.map') && !p.endsWith('.LICENSE.txt') && p !== 'mf-stats.json')
  .sort()
  .map((path) => ({ path, sha256: createHash('sha256').update(readFileSync(join(dist, path))).digest('hex') }));

// Tailwind 在产物 CSS 的开头写一行版权注释（/*! tailwindcss v4.x.y | MIT License | ... */）。
// 构建预设把 legalComments 设为 inline，这行注释保留在产物里，控制器可以直接从产物读出版本。
const bannerVersions = new Set();
for (const f of files) {
  if (!f.path.endsWith('.css')) continue;
  const css = readFileSync(join(dist, f.path), 'utf8');
  for (const m of css.matchAll(/tailwindcss v(\d+\.\d+\.\d+)/g)) bannerVersions.add(m[1]);
}

const manifest = {
  ...src,
  remote: 'mf-manifest.json',
  build: { ...buildInfo, tailwindFromCss: [...bannerVersions].sort(), ...(bundledPackages !== undefined ? { bundledPackages } : {}) },
  files,
};
writeFileSync(join(dist, 'plugin.json'), JSON.stringify(manifest, null, 2) + '\n');
console.log(`plugin.json: ${files.length} files, tailwind in css: ${[...bannerVersions].join(',') || '-'}, bundled packages: ${bundledPackages?.length ?? '-'}`);

// 第一条样式路：样式产物按控制器的规则核对。
if ((buildInfo.tailwind ?? null) === null && bannerVersions.size === 0) {
  const tokensFile = join(dirname(fileURLToPath(import.meta.url)), '..', '..', 'ui', 'src', 'styles', 'tokens.css');
  const tokens = readTokenNames(readFileSync(tokensFile, 'utf8'));
  const problems = files
    .filter((f) => f.path.endsWith('.css'))
    .flatMap((f) => checkPluginCss(readFileSync(join(dist, f.path), 'utf8'), { name: src.name, tokens, file: f.path }).problems);
  if (problems.length > 0) {
    console.error(`plugin css rejected by the build preset (${problems.length} problems):`);
    for (const p of [...new Set(problems)].slice(0, 20)) console.error(`  ${p}`);
    process.exit(3);
  }
  console.log('plugin css: ok');
}
