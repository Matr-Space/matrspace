#!/usr/bin/env node
// 构建后生成 plugin.json（RFC 0003 §9.4）：取插件目录下的 plugin.src.json，补上 remote、files（每个文件的 sha256）
// 与 build（构建信息：Tailwind 版本等，供控制器核对）。
// 用法：matr-plugin-postbuild [产物目录，默认 dist；也可用环境变量 SPIKE_DIST]
import { createHash } from 'node:crypto';
import { existsSync, readdirSync, readFileSync, statSync, writeFileSync } from 'node:fs';
import { join, relative, sep } from 'node:path';

const dist = process.argv[2] ?? process.env.SPIKE_DIST ?? 'dist';
const src = JSON.parse(readFileSync('plugin.src.json', 'utf8'));
const buildInfo = existsSync('.matr-build.json') ? JSON.parse(readFileSync('.matr-build.json', 'utf8')) : {};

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
  build: { ...buildInfo, tailwindFromCss: [...bannerVersions].sort() },
  files,
};
writeFileSync(join(dist, 'plugin.json'), JSON.stringify(manifest, null, 2) + '\n');
console.log(`plugin.json: ${files.length} files, tailwind in css: ${[...bannerVersions].join(',') || '-'}`);
