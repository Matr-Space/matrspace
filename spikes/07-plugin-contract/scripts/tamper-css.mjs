#!/usr/bin/env node
// 反例用（验证 7 复核后补）：把一份插件产物拷到新目录，在每个 .css 文件末尾追加一段 CSS，改写 plugin.json 里对应的 sha256。
// 模拟“产物在构建之后被改过”或“作者绕过构建预设”，只用来核对控制器的 css 一项。
// 用法：node scripts/tamper-css.mjs <源产物目录> <目标目录> <追加的 CSS>
import { createHash } from 'node:crypto';
import { appendFileSync, cpSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

const [src, dst, extra] = process.argv.slice(2);
if (src === undefined || dst === undefined || extra === undefined) {
  console.error('usage: tamper-css.mjs <src> <dst> <css>');
  process.exit(2);
}
rmSync(dst, { recursive: true, force: true });
cpSync(src, dst, { recursive: true });
const pj = JSON.parse(readFileSync(join(dst, 'plugin.json'), 'utf8'));
for (const f of pj.files) {
  if (!f.path.endsWith('.css')) continue;
  appendFileSync(join(dst, f.path), extra);
  f.sha256 = createHash('sha256').update(readFileSync(join(dst, f.path))).digest('hex');
}
writeFileSync(join(dst, 'plugin.json'), JSON.stringify(pj, null, 2) + '\n');
console.log(`tampered ${pj.files.filter((f) => f.path.endsWith('.css')).length} css files`);
