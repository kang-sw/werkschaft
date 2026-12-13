#!/usr/bin/env node
// Dev-only live dashboard observer. No production auth or daemon changes (T0).
// node scripts/live-session-probe.mjs --max-sessions 5 [--json] [--quiet]
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { createRequire } from 'node:module';
import { execFileSync } from 'node:child_process';
import { performance } from 'node:perf_hooks';

const opts = { 'max-sessions': 40, 'settle-ms': 400, 'hop-timeout-ms': 15000 };
const usage = `Usage: node scripts/live-session-probe.mjs [options]

Options:
  -h, --help                         Show this help and exit.
  --json                             Emit the report as JSON.
  --quiet                            Suppress the human-readable summary.
  --endpoint PATH                    Read the dashboard endpoint from PATH.
  --channel NAME                     Use chrome, msedge, or chromium.
  --max-sessions N                   Visit at most N sessions (default: 40).
  --settle-ms N                      Wait for mutation quietness (default: 400).
  --hop-timeout-ms N                 Set the per-hop timeout (default: 15000).
  --append-jsonl PATH                Append a compact report record to PATH.`;
const safeJSON = value => JSON.stringify(value);
for (let i = 2; i < process.argv.length; i++) {
  const key = process.argv[i] === '-h' ? 'h' : process.argv[i].replace(/^--/, '');
  if (['h', 'help'].includes(key)) {
    console.log(usage);
    process.exit(0);
  } else if (['json', 'quiet'].includes(key)) opts[key] = true;
  else if (['endpoint', 'channel', 'max-sessions', 'settle-ms', 'hop-timeout-ms', 'append-jsonl'].includes(key) && process.argv[i + 1]) opts[key] = process.argv[++i];
  else throw new Error('Unknown flag or missing value');
}
for (const key of ['max-sessions', 'settle-ms', 'hop-timeout-ms']) {
  opts[key] = Number(opts[key]);
  if (!Number.isSafeInteger(opts[key]) || opts[key] < 1) throw new Error('Numeric options must be positive integers');
}
if (opts.channel && !['chrome', 'msedge', 'chromium'].includes(opts.channel)) throw new Error('Invalid browser channel');
const timeout = opts['hop-timeout-ms'];
const readJSON = async (url, init = {}) => {
  const r = await fetch(url, { ...init, redirect: 'error', signal: AbortSignal.timeout(timeout) });
  if (!r.ok) throw new Error(`Dashboard request failed (HTTP ${r.status})`);
  return r.json();
};
async function endpoint() {
  const explicit = opts.endpoint || process.env.WS_DASHBOARD_ENDPOINT;
  const cache = path.join(os.homedir(), '.cache');
  const files = explicit ? [explicit] : [
    ...(process.env.WS_CACHE_HOME ? [path.join(process.env.WS_CACHE_HOME, 'dashboard', 'endpoint.json')] : []),
    ...fs.readdirSync(cache).filter(n => n.startsWith('ws@')).map(n => path.join(cache, n, 'dashboard', 'endpoint.json')),
  ];
  const active = [];
  for (const file of files) {
    try {
      const ep = JSON.parse(fs.readFileSync(file, 'utf8'));
      if (!Number.isInteger(ep.port) || ep.port < 1 || ep.port > 65535 || typeof ep.token !== 'string' || !ep.token) continue;
      const origin = `http://127.0.0.1:${ep.port}`;
      const health = await readJSON(`${origin}/health`);
      active.push({ ep, origin, health });
    } catch { /* Missing/stale endpoint; never expose its contents or errors. */ }
  }
  const chosen = active.find(x => x.ep.port === 29417) || (active.length === 1 ? active[0] : null);
  if (!chosen) throw new Error('No unambiguous active dashboard endpoint; specify --endpoint');
  return chosen;
}
function playwright() {
  const roots = [path.join(os.homedir(), '.npm', '_npx'), ...(process.env.LOCALAPPDATA ? [path.join(process.env.LOCALAPPDATA, 'npm-cache', '_npx')] : [])];
  const dirs = [process.env.PLAYWRIGHT_DIR, ...roots.flatMap(root => fs.existsSync(root) ? fs.readdirSync(root).map(n => path.join(root, n, 'node_modules', 'playwright')) : [])].filter(Boolean);
  for (const d of dirs) {
    try { return createRequire(path.join(d, 'package.json'))(d); } catch { /* next cached copy */ }
  }
  throw new Error('Playwright unavailable; set PLAYWRIGHT_DIR');
}
const sum = xs => xs.reduce((a, b) => a + b, 0);
const max = xs => Math.max(0, ...xs);
const percentile = (xs, p) => xs.length ? [...xs].sort((a, b) => a - b)[Math.max(0, Math.ceil(xs.length * p) - 1)] : 0;
let stage = 'endpoint';
async function main() {
  const { ep, origin, health } = await endpoint();
  stage = 'playwright discovery';
  const pw = playwright();
  stage = 'browser launch';
  let browser, channel;
  for (const candidate of opts.channel ? [opts.channel] : process.platform === 'win32' ? ['chromium', 'msedge', 'chrome'] : ['chromium']) {
    try {
      browser = await pw.chromium.launch({ headless: true, ...(candidate !== 'chromium' ? { channel: candidate } : {}) });
      channel = candidate;
      break;
    } catch { /* Browser launch diagnostics may contain local paths; omit. */ }
  }
  if (!browser) throw new Error('No headless browser available');
  try {
    stage = 'browser context';
    const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, serviceWorkers: 'block' });
    // Auth follows scratchCookie: Bearer exchange with NO Origin header.
    stage = 'cookie exchange';
    const cookie = await readJSON(`${origin}/auth/cookie`, { method: 'POST', headers: { Authorization: `Bearer ${ep.token}` } });
    const secrets = [ep.token, cookie.value];
    ep.token = undefined;
    await context.addCookies([{ name: cookie.name, value: cookie.value, url: origin, httpOnly: true, sameSite: 'Strict' }]);
    // Fail closed: live pages may attempt preferences, acknowledgements, etc.
    const blocked = { writes: 0, websockets: 0 };
    stage = 'read-only interception';
    await context.route('**/*', route => {
      const r = route.request();
      if (!['GET', 'HEAD'].includes(r.method()) || new URL(r.url()).origin !== origin) {
        blocked.writes++;
        return route.abort('blockedbyclient');
      }
      return route.continue();
    });
    if (!context.routeWebSocket) throw new Error('Playwright must support routeWebSocket for read-only enforcement');
    await context.routeWebSocket('**/*', socket => { blocked.websockets++; socket.close(); });
    await context.addInitScript(() => {
      window.__sessionProbeLong = [];
      new PerformanceObserver(list => {
        for (const e of list.getEntries()) window.__sessionProbeLong.push({ at: performance.timeOrigin + e.startTime, duration: e.duration });
      }).observe({ type: 'longtask', buffered: true });
    });
    const page = await context.newPage();
    const errors = { console_errors: 0, page_errors: 0, http_errors: 0 };
    // Count only: arbitrary application error text can contain credentials.
    page.on('console', m => { if (m.type() === 'error') errors.console_errors++; });
    page.on('pageerror', () => errors.page_errors++);
    page.on('response', r => { if (r.status() >= 400) errors.http_errors++; });
    const cdp = await context.newCDPSession(page);
    await cdp.send('Performance.enable');
    const metrics = async () => Object.fromEntries((await cdp.send('Performance.getMetrics')).metrics.map(m => [m.name, m.value]));
    // Mutation quietness ignores the continuously ticking shell/rail clocks.
    async function settle(deadline) {
      const frame = page.frames().find(f => /[?&]frame=1/.test(f.url())) || page.mainFrame();
      await frame.evaluate(({ quiet, budget }) => new Promise(resolve => {
        let timer;
        const done = () => { clearTimeout(timer); clearTimeout(cap); observer.disconnect(); resolve(); };
        const reset = () => { clearTimeout(timer); timer = setTimeout(done, quiet); };
        const observer = new MutationObserver(reset);
        observer.observe(document.querySelector('[data-split-grid]') || document.body, { childList: true, subtree: true });
        const cap = setTimeout(done, budget);
        reset();
      }), { quiet: opts['settle-ms'], budget: Math.max(1, deadline - performance.now()) });
    }
    stage = 'metrics baseline';
    const t0 = await readJSON(`${origin}/api/self/metrics`);
    const start = performance.now();
    stage = 'rail discovery';
    await page.goto(origin, { waitUntil: 'domcontentloaded', timeout });
    await page.locator('#rail').waitFor({ timeout });
    await settle(performance.now() + timeout);
    // rrow template: a.rl is the lead link; .rkids contains descendants.
    const sessions = await page.locator('#rail .rs[data-rid] a.rl').evaluateAll(links => {
      const seen = new Set();
      return links.filter(a => !a.closest('.rkids') && a.getClientRects().length && !a.closest('[hidden]')).flatMap(a => {
        const match = /^\/s\/([^/?#]+)$/.exec(a.getAttribute('href'));
        if (!match || seen.has(match[1])) return [];
        seen.add(match[1]);
        return [{ session_id: match[1], label: a.querySelector('.rid')?.textContent.trim() || match[1] }];
      });
    });
    stage = 'session sweep';
    const hops = [];
    for (const session of sessions.slice(0, opts['max-sessions'])) {
      const before = await metrics(), err0 = { ...errors };
      const began = performance.now(), epoch = Date.now(), deadline = began + timeout;
      const responses = [];
      const onResponse = r => { if (['document', 'fetch', 'xhr'].includes(r.request().resourceType())) responses.push(r); };
      page.on('response', onResponse);
      let nav_mode = 'goto', failed = false;
      try {
        const href = `/s/${session.session_id}`;
        const target = page.locator('#rail a.rl').locator(`xpath=self::a[@href=${JSON.stringify(href)}]`).first();
        if (await target.isVisible()) {
          nav_mode = 'rail-click';
          await target.click({ timeout: Math.max(1, deadline - performance.now()) });
        } else await page.goto(origin + href, { waitUntil: 'domcontentloaded', timeout: Math.max(1, deadline - performance.now()) });
        await page.waitForFunction(id => location.pathname === '/s/' + id, session.session_id, { timeout: Math.max(1, deadline - performance.now()) });
        await settle(deadline);
      } catch { failed = true; }
      page.off('response', onResponse);
      const after = await metrics();
      const longs = (await Promise.all(page.frames().map(f => f.evaluate(() => window.__sessionProbeLong || []).catch(() => [])))).flat().filter(e => e.at >= epoch);
      const timings = responses.map(r => r.request().timing()).filter(t => t.responseStart >= 0);
      // Resource Timing retains decoded document sizes even without Content-Length.
      const doc_bytes = sum((await Promise.all(page.frames().map(f => f.evaluate(since => performance.getEntriesByType('navigation').filter(e => performance.timeOrigin + e.startTime >= since).map(e => e.decodedBodySize), epoch).catch(() => [])))).flat());
      hops.push({ ...session, nav_mode, failed, wall_ms: performance.now() - began,
        ttfb_ms: timings.length ? timings[0].responseStart : null, doc_bytes,
        dom_nodes: after.Nodes, js_heap_mb: after.JSHeapUsedSize / 1048576,
        ...Object.fromEntries(['Layout', 'RecalcStyle', 'Script', 'Task'].map(n => [n === 'RecalcStyle' ? 'recalc_style_ms' : n.toLowerCase() + '_ms', Math.max(0, after[n + 'Duration'] - before[n + 'Duration']) * 1000])),
        longtask_count: longs.length, longtask_max_ms: max(longs.map(e => e.duration)), tbt_ms: sum(longs.map(e => Math.max(0, e.duration - 50))),
        ...Object.fromEntries(Object.keys(errors).map(k => [k, errors[k] - err0[k]])) });
    }
    const t1 = await readJSON(`${origin}/api/self/metrics`), h1 = await readJSON(`${origin}/health`);
    if (t0.pid !== t1.pid || t0.started_at !== t1.started_at) throw new Error('Daemon restarted during sweep; deltas invalid');
    const a = t0.current, b = t1.current, elapsed_ms = performance.now() - start;
    const oldSites = new Map(a.top_file_io_sites.map(s => [s.site, s.count]));
    let head_sha;
    try { head_sha = execFileSync('git', ['rev-parse', '--short', 'HEAD'], { stdio: ['ignore', 'pipe', 'ignore'] }).toString().trim(); } catch { /* outside repo */ }
    const report = { schema_version: 1, at: new Date().toISOString(), channel,
      daemon: { version: health.version, pid: t0.pid, content_hash: health.content_hash, started_at: t0.started_at, head_sha },
      daemon_delta: { elapsed_ms, file_io_delta: b.totals.file_io_total - a.totals.file_io_total,
        file_io_ops_s: (b.totals.file_io_total - a.totals.file_io_total) * 1000 / elapsed_ms,
        top_file_io_deltas: b.top_file_io_sites.filter(s => oldSites.has(s.site)).map(s => ({ site: s.site, delta: s.count - oldSites.get(s.site) })).filter(s => s.delta > 0).sort((a, b) => b.delta - a.delta).slice(0, 10),
        top_file_io_deltas_limited: true,
        cpu_pct_t0: a.cpu_pct, cpu_pct_t1: b.cpu_pct, rss_mb_t0: a.rss_bytes / 1048576, rss_mb_t1: b.rss_bytes / 1048576,
        goroutines_t0: a.goroutines, goroutines_t1: b.goroutines,
        streams_delta: Object.fromEntries(['session_renders', 'rail_renders', 'live_renders', 'wake_live', 'snapshot_cache_hits', 'snapshot_cache_misses'].map(k => [k, (b.subsystems.streams[k] || 0) - (a.subsystems.streams[k] || 0)])) },
      baseline: { health_t0: { version: health.version, pid: health.pid }, health_t1: { version: h1.version, pid: h1.pid }, metrics_t0: a, metrics_t1: b },
      sessions, hops, blocked,
      summary: { sessions_discovered: sessions.length, sessions_visited: hops.length,
        wall_ms: { p50: percentile(hops.map(h => h.wall_ms), .5), p95: percentile(hops.map(h => h.wall_ms), .95), max: max(hops.map(h => h.wall_ms)), sum: sum(hops.map(h => h.wall_ms)) },
        longtask_total_count: sum(hops.map(h => h.longtask_count)), longtask_max_ms: max(hops.map(h => h.longtask_max_ms)), tbt_total_ms: sum(hops.map(h => h.tbt_ms)),
        dom_nodes_max: max(hops.map(h => h.dom_nodes)), js_heap_mb_max: max(hops.map(h => h.js_heap_mb)), error_count: sum(Object.values(errors)) + hops.filter(h => h.failed).length,
        slowest_hops: [...hops].sort((a, b) => b.wall_ms - a.wall_ms).slice(0, 5).map(({ session_id, label, wall_ms, longtask_max_ms, dom_nodes }) => ({ session_id, label, wall_ms, longtask_max_ms, dom_nodes })) } };
    // Never emit arbitrary browser text. Sanitize untrusted labels on every output.
    for (const entry of [...report.sessions, ...report.hops, ...report.summary.slowest_hops]) {
      entry.label = entry.label.replace(/\S*[?&]login=\S*/gi, '[redacted-login-url]').replace(/ws_dashboard_localhost=\S+/g, '[redacted-cookie]');
    }
    if (opts.json) process.stdout.write(JSON.stringify(report) + '\n');
    if (!opts.quiet) {
      console.error('session_id | mode | wall_ms | nodes | heap_mb | longtasks | errors');
      for (const h of hops) console.error(safeJSON([h.session_id, h.nav_mode, Math.round(h.wall_ms), h.dom_nodes, h.js_heap_mb.toFixed(1), h.longtask_count, h.console_errors + h.page_errors + h.http_errors]));
      console.error('Session probe:', safeJSON(report.summary));
      console.error('Daemon delta:', safeJSON(report.daemon_delta));
      console.error('Read-only blocked:', JSON.stringify(blocked));
    }
    if (opts['append-jsonl']) fs.appendFileSync(opts['append-jsonl'], safeJSON({ at: report.at, daemon: report.daemon, summary: report.summary, daemon_delta: report.daemon_delta }) + '\n');
  } finally { await browser.close(); }
}
main().catch(() => { console.error('Live session probe failed at ' + stage + '; check endpoint, browser availability, and dashboard health. No credentials logged.'); process.exitCode = 1; });
