#!/usr/bin/env node
// 原型网关：只做验证 7 需要的部分（RFC 0003 §9.5；总体设计 4.8 的 CSP）。
//
// - /console/...：宿主产物；不在 static/ 下的路径回退到 index.html（前端路由的深链接）。
// - /plugins/<名>/<digest>/<文件>：只提供状态文件里已启用、未暂停的插件，且只提供该 digest 的 plugin.json 的 files
//   列出的文件（加 plugin.json 本身）；Content-Type 按扩展名白名单；带 nosniff；路径带 digest，长期缓存。
// - /apis/extension.matrspace.com/v1alpha1/uiplugins：已登记的 UIPlugin 列表（原型的形状）。
// - /spike/prom/api/v1/query_range：模拟的可观测访问代理（给 Perses 看板）。
// - /csp-report：CSP 违规报告，逐行写进 out/logs/csp-reports.jsonl。
// - 全部响应带同一份 CSP：script-src 'self'，不含 'unsafe-eval'。
//
// 环境变量：SPIKE_OUT（默认 ../out）、PORT（默认 20700）、SPIKE_STATE（默认 $SPIKE_OUT/state.json）。
import { appendFileSync, existsSync, mkdirSync, readFileSync, statSync } from 'node:fs';
import { createServer } from 'node:http';
import { dirname, join, normalize, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const OUT = resolve(process.env.SPIKE_OUT ?? join(here, '..', 'out'));
const PORT = Number(process.env.PORT ?? 20700);
const STATE = process.env.SPIKE_STATE ?? join(OUT, 'state.json');
mkdirSync(join(OUT, 'logs'), { recursive: true });

export const CSP = [
  "default-src 'self'",
  "script-src 'self'",
  "style-src 'self' 'unsafe-inline'",
  "img-src 'self' data:",
  "font-src 'self'",
  "connect-src 'self'",
  "worker-src 'self'",
  "object-src 'none'",
  "base-uri 'none'",
  "frame-ancestors 'none'",
  'report-uri /csp-report',
].join('; ');

// 只用于观察：哪些库在运行时插入 <style>（style-src 不放开 'unsafe-inline' 时会被拦）。
const CSP_REPORT_ONLY_STYLE = "style-src 'self'; report-uri /csp-report?mode=report-only-style";

const types = {
  '.js': 'text/javascript; charset=utf-8',
  '.mjs': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.woff2': 'font/woff2',
  '.woff': 'font/woff',
  '.ttf': 'font/ttf',
  '.png': 'image/png',
  '.svg': 'image/svg+xml',
  '.html': 'text/html; charset=utf-8',
};

function state() {
  try {
    return JSON.parse(readFileSync(STATE, 'utf8'));
  } catch {
    return { host: 'tw-4.3.5', plugins: [] };
  }
}

function ext(p) {
  const i = p.lastIndexOf('.');
  return i < 0 ? '' : p.slice(i);
}

function send(res, status, body, headers = {}) {
  res.writeHead(status, headers);
  res.end(body);
}

function baseHeaders(st) {
  // cspOff 只用于对照实验：同一页面去掉 CSP，区分“CSP 拦下”与“本身不兼容”。
  const h = st.cspOff === true ? { 'X-Content-Type-Options': 'nosniff' } : { 'Content-Security-Policy': CSP, 'X-Content-Type-Options': 'nosniff' };
  if (st.cspReportOnlyStyle === true) h['Content-Security-Policy-Report-Only'] = CSP_REPORT_ONLY_STYLE;
  return h;
}

function serveFile(res, file, st, extra = {}) {
  const type = types[ext(file)];
  if (type === undefined || !existsSync(file) || !statSync(file).isFile()) {
    send(res, 404, 'not found', baseHeaders(st));
    return;
  }
  send(res, 200, readFileSync(file), { ...baseHeaders(st), 'Content-Type': type, ...extra });
}

/** 把 URL 路径的剩余部分解码并规范化；含 .. 或空段的拒绝。 */
function safeRel(parts) {
  const decoded = parts.map((p) => decodeURIComponent(p));
  if (decoded.some((p) => p === '' || p === '.' || p === '..' || p.includes('/') || p.includes('\\'))) return null;
  return decoded.join('/');
}

function promMatrix(body) {
  const params = new URLSearchParams(body);
  const start = Number(params.get('start') ?? Math.floor(Date.now() / 1000) - 3600);
  const end = Number(params.get('end') ?? Math.floor(Date.now() / 1000));
  const step = Math.max(15, Number(params.get('step') ?? 60));
  const series = ['node-a', 'node-b'].map((instance, k) => {
    const values = [];
    for (let t = start; t <= end; t += step) values.push([t, String(0.4 + 0.3 * Math.sin(t / 600 + k) + 0.05 * k)]);
    return { metric: { __name__: 'cpu', instance }, values };
  });
  return JSON.stringify({ status: 'success', data: { resultType: 'matrix', result: series } });
}

const server = createServer((req, res) => {
  const st = state();
  const url = new URL(req.url ?? '/', 'http://localhost');
  const path = url.pathname;
  const chunks = [];
  req.on('data', (c) => chunks.push(c));
  req.on('end', () => {
    const body = Buffer.concat(chunks).toString('utf8');

    if (path === '/csp-report' && req.method === 'POST') {
      appendFileSync(join(OUT, 'logs', 'csp-reports.jsonl'), JSON.stringify({ at: new Date().toISOString(), mode: url.searchParams.get('mode') ?? 'enforce', report: safeJson(body) }) + '\n');
      send(res, 204, '');
      return;
    }

    if (path === '/favicon.ico') {
      send(res, 204, '', baseHeaders(st));
      return;
    }

    if (path === '/' || path === '/console') {
      send(res, 302, '', { Location: '/console/' });
      return;
    }

    if (path.startsWith('/console/')) {
      const hostDir = join(OUT, 'host', st.host ?? 'tw-4.3.5');
      const rest = path.slice('/console/'.length);
      if (rest.startsWith('static/') || rest === 'mf-manifest.json') {
        const rel = safeRel(rest.split('/'));
        if (rel === null) return send(res, 404, 'not found', baseHeaders(st));
        return serveFile(res, join(hostDir, rel), st, { 'Cache-Control': 'public, max-age=31536000, immutable' });
      }
      return serveFile(res, join(hostDir, 'index.html'), st, { 'Cache-Control': 'no-cache' });
    }

    if (path === '/apis/extension.matrspace.com/v1alpha1/uiplugins') {
      const items = (st.plugins ?? []).map((p) => ({
        apiVersion: 'extension.matrspace.com/v1alpha1',
        kind: 'UIPlugin',
        metadata: { name: p.name },
        spec: { uiDigest: p.digest, enabled: p.enabled !== false, suspended: p.suspended === true },
      }));
      send(res, 200, JSON.stringify({ kind: 'UIPluginList', items }), { ...baseHeaders(st), 'Content-Type': types['.json'], 'Cache-Control': 'no-store' });
      return;
    }

    if (path.startsWith('/plugins/')) {
      const [name, digest, ...rest] = path.slice('/plugins/'.length).split('/');
      const n = decodeURIComponent(name ?? '');
      const d = decodeURIComponent(digest ?? '');
      const entry = (st.plugins ?? []).find((p) => p.name === n && p.digest === d);
      if (entry === undefined || entry.enabled === false || entry.suspended === true) {
        return send(res, 404, 'not found', baseHeaders(st));
      }
      if (entry.unavailable === true) {
        return send(res, 503, 'unavailable', { ...baseHeaders(st), 'Retry-After': '30' });
      }
      const rel = safeRel(rest);
      const root = join(OUT, 'plugins', n, d);
      if (rel === null) return send(res, 404, 'not found', baseHeaders(st));
      let listed = rel === 'plugin.json';
      if (!listed) {
        try {
          const manifest = JSON.parse(readFileSync(join(root, 'plugin.json'), 'utf8'));
          listed = manifest.files.some((f) => f.path === rel);
        } catch {
          listed = false;
        }
      }
      const file = normalize(join(root, rel));
      if (!listed || !file.startsWith(root + sep)) return send(res, 404, 'not found', baseHeaders(st));
      return serveFile(res, file, st, { 'Cache-Control': 'public, max-age=31536000, immutable' });
    }

    if (path === '/spike/prom/api/v1/query_range') {
      send(res, 200, promMatrix(req.method === 'POST' ? body : url.search.slice(1)), { ...baseHeaders(st), 'Content-Type': types['.json'] });
      return;
    }
    if (path.startsWith('/spike/prom/api/v1/')) {
      send(res, 200, JSON.stringify({ status: 'success', data: [] }), { ...baseHeaders(st), 'Content-Type': types['.json'] });
      return;
    }

    send(res, 404, 'not found', baseHeaders(st));
  });
});

function safeJson(s) {
  try {
    return JSON.parse(s);
  } catch {
    return s;
  }
}

server.listen(PORT, '127.0.0.1', () => {
  console.log(`spike gateway on http://127.0.0.1:${PORT} (out=${OUT})`);
});
