// Chromium acceptance for the global /insights page (insights_browser_test.go):
// the shell frames the page, the page draws Tab 1 from a fixture
// /api/insights/overview under its own nonce CSP with no console error, the
// controls re-query, a breakdown row selects its workspace, the report CTA
// stays disabled, and Gallery/Viewer show their empty states. With a shots
// directory it also writes Tab 1 in both themes at 1280px and 760px.
const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [login, shots] = process.argv.slice(2);
const origin = new URL(login).origin;
const DAY = 86400000;
const UNTIL = Date.UTC(2026, 11, 5, 15, 0);
let auth = [];

const span = (days, partial = false) => ({ since_ms: UNTIL - days * DAY, until_ms: UNTIL, partial });
const metrics = (scale, over = {}) => {
  const n = (v) => Math.round(v * scale);
  const m = {
    sessions: n(812), inputs: n(6606), direct_inputs: n(425), answer_inputs: n(196), voice_inputs: n(38),
    tool_calls: n(78400), tool_failures: n(2390), other_tool_calls: n(1200), turns: n(4430), long_turns: n(212),
    turn_failures: n(410), compactions: n(430), compaction_failures: n(9), exec_wakes: n(2044), exec_failures: n(118),
    exec_unclassified: n(12), review_pass: n(140), review_needs_fix: n(13), latency: [], lead_sessions: n(26),
    worker_sessions: n(786), tool_failure_rate: 0.0305, p50_ms: 24000, p95_ms: 154000, lead_p50_ms: 31000,
    lead_p95_ms: 188000, output_tps: null, interrupt_ratio: null, compactions_per_session: 0.53, span: span(7),
  };
  return Object.assign(m, over);
};
const usage = (scale, scope) => ({
  available: true, scope, estimate: true, tokens: Math.round(2.2e9 * scale), input: Math.round(1.1e7 * scale),
  output: Math.round(6.4e6 * scale), cache_read: Math.round(2.18e9 * scale), cache_write: Math.round(2.1e7 * scale),
  cache_hit_ratio: 0.987, estimated_usd: 431.2 * scale, priced_tokens: 0, unpriced_tokens: 0, unmatched_model_rows: 0,
  span: span(7), by_workspace: [],
});
const days = (base) => Array.from({ length: 7 }, (_, i) => ({
  day: new Date(UNTIL - (6 - i) * DAY).toISOString().slice(0, 10),
  inputs: Math.round(base * (0.6 + ((i * 37) % 9) / 10)), turns: Math.round(base * 0.7 * (0.5 + ((i * 13) % 7) / 6)),
  compactions: Math.round(base * 0.07 * (0.4 + ((i * 5) % 6) / 5)),
}));
const project = (scale) => ({
  as_of_ms: UNTIL, stale: false, track: 'develop', role_scope: 'all', sources: 1,
  tickets: { idea: Math.round(42 * scale), todo: Math.round(18 * scale), ready: Math.round(9 * scale), done: Math.round(1203 * scale), dropped: Math.round(348 * scale), recent_done: Math.round(80 * scale) },
  git: { commits: Math.round(444 * scale), reverts: 0, hotfixes: 1, reset_backouts: 1, daily: days(60).map((d) => ({ day: d.day, commits: Math.round(d.inputs) })) },
  ledger: { pass: 120, needs_fix: 9, block: 2 }, span: span(7),
});
const workspaces = [
  { key: 'w-devenv', label: 'devenv', path: '/home/demo/src/devenv', scale: 0.82 },
  { key: 'w-notes', label: 'notes', path: '/home/demo/src/notes', scale: 0.12 },
  { key: 'w-site', label: 'site', path: '/home/demo/src/site', scale: 0.05 },
];

function overview(q) {
  const range = q.get('range') || '7d';
  const role = q.get('role') || 'all';
  const workspace = q.get('workspace') || '';
  const ws = workspaces.find((w) => w.key === workspace);
  const scale = (ws ? ws.scale : 1) * (range === '30d' ? 3.6 : range === 'all' ? 5.1 : 1) * (role === 'lead' ? 0.05 : role === 'worker' ? 0.95 : 1);
  const scope = workspace === '' && role === 'all' ? 'machine-wide' : 'workspace';
  const u = usage(scale, scope);
  if (scope === 'machine-wide') {
    u.by_workspace = workspaces.map((w) => ({ key: w.key, label: w.label, usage: usage(w.scale, 'workspace') }))
      .concat([{ key: '', label: '', usage: usage(0.01, 'workspace') }]);
  }
  const harness = (name, share, p50, p95, fail) => ({
    harness: name,
    metrics: metrics(scale * share, { p50_ms: p50, p95_ms: p95, turn_failures: Math.round(4430 * scale * share * fail) }),
    usage: usage(scale * share, scope), daily: days(400 * scale * share),
  });
  return {
    version: 1, range, role, workspace, since_ms: UNTIL - 7 * DAY, until_ms: UNTIL, timezone: 'Asia/Seoul',
    sync: { last_sync_ms: UNTIL - 120000, entries: 1184220, sessions_covered: 3458, sessions_known: 3458 },
    coverage_facts: [], harness_attribution: 'session', tool_role_scope: 'all',
    metrics: metrics(scale), usage: u,
    workspaces: workspaces.map((w) => ({ key: w.key, label: w.label, path: w.path, metrics: metrics(w.scale), last_activity_ms: UNTIL - 3600000 * (1 + w.scale * 10), project: project(w.scale) }))
      .concat([{ key: '', label: '', path: '', metrics: metrics(0.01), last_activity_ms: UNTIL - 7200000, project: project(0) }]),
    harnesses: [harness('claude', 0.71, 24000, 154000, 0.021), harness('codex', 0.24, 41000, 210000, 0.034), harness('agy', 0.05, 18000, 97000, 0.052)],
    hours: [12, 6, 3, 1, 0, 0, 2, 9, 31, 58, 77, 81, 64, 70, 88, 96, 101, 93, 84, 110, 141, 172, 188, 97].map((v) => Math.round(v * scale * 5)),
    days: days(900 * scale),
    tools: [['exec.shell', 21000, 1200], ['Read', 18800, 40], ['Edit', 12100, 310], ['Grep', 8800, 12], ['mailbox.send', 5200, 90], ['Write', 3100, 28], ['git.commit', 1900, 160], ['', 1200, 200]]
      .map(([name, calls, failed]) => ({ name, calls: Math.round(calls * scale), failed: Math.round(failed * scale), unattributed_failures: name === '' ? 14 : 0, failure_rate: calls ? failed / calls : null })),
    failure_hotspots: [],
    projects: project(ws ? ws.scale : 1),
    verdicts: { reviewer: { pass: 140, needs_fix: 13, block: 3 }, ledger: { pass: 120, needs_fix: 9, block: 2 }, total: { pass: 260, needs_fix: 22, block: 5 } },
    friction: [
      { kind: 'turn_failures', keyword: '', count: Math.round(410 * scale), capped: false },
      { kind: 'tool_failures', keyword: '', count: Math.round(2390 * scale), capped: false },
      { kind: 'compaction_failures', keyword: '', count: 9, capped: false },
      { kind: 'keyword', keyword: 'regression', count: 2, capped: false },
      { kind: 'needs_fix', keyword: '', count: 13, capped: false },
      { kind: 'block', keyword: '', count: 3, capped: false },
      { kind: 'long_turns', keyword: '', count: Math.round(212 * scale), capped: true },
    ],
    refresh_pending: false,
  };
}

async function run(browser, { width, theme, shot }) {
  const context = await browser.newContext({ viewport: { width, height: 1000 }, colorScheme: theme, locale: 'ko-KR' });
  await context.addCookies([
    { name: 'ws_dashboard_theme', value: theme, url: origin },
    { name: 'ws_dashboard_lang', value: 'ko', url: origin },
  ]);
  const page = await context.newPage();
  const errors = [];
  const queries = [];
  page.on('console', (m) => { if (m.type() === 'error') errors.push(m.text()); });
  page.on('pageerror', (e) => errors.push(String(e)));
  await page.route('**/api/insights/overview?*', async (route) => {
    const q = new URL(route.request().url()).searchParams;
    queries.push(q.toString());
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(overview(q)) });
  });
  // The login link is single-use: the first context spends it, later ones
  // carry its session cookies.
  if (auth.length) {
    await context.addCookies(auth);
    await page.goto(origin + '/insights');
  } else {
    await page.goto(login);
    await page.waitForURL((u) => u.pathname === '/insights' && !u.searchParams.has('login'));
    auth = (await context.cookies()).filter((c) => c.name !== 'ws_dashboard_theme' && c.name !== 'ws_dashboard_lang');
  }
  const frameEl = page.locator('iframe[src^="/insights?frame=1"]');
  await frameEl.waitFor({ state: 'attached' });
  const frame = await (await frameEl.elementHandle()).contentFrame();
  await frame.waitForSelector('#insights[aria-busy="false"] .d-ins-sec');
  await frame.waitForFunction(() => document.fonts.status === 'loaded');

  assert.equal(await frame.getAttribute('html', 'data-theme'), theme);
  assert.equal(await frame.locator('.d-ins-sec').count(), 4, 'Tab 1 draws sections A–D');
  assert.equal(await frame.locator('.d-ins-cta').isDisabled(), true, 'the report CTA stays disabled');
  assert.ok(await frame.locator('.d-ins-cta').locator('xpath=..').getAttribute('title'), 'the disabled CTA carries a tooltip');
  assert.ok((await frame.locator('.d-ins-est').count()) >= 3, 'cost figures carry the estimate badge');
  assert.ok(await frame.locator('[data-act="ws"] option[value="w-devenv"]').getAttribute('title'), 'workspace options carry their path');
  const external = await frame.evaluate(() => [...document.querySelectorAll('[src],[href]')].map((e) => e.getAttribute('src') || e.getAttribute('href')).filter((u) => /^(https?:)?\/\//.test(u)));
  assert.deepEqual(external, [], 'the page references no external URL');
  const bg = await frame.evaluate(() => getComputedStyle(document.documentElement).backgroundColor);
  assert.equal(bg, 'rgba(0, 0, 0, 0)', 'the frame canvas stays transparent over the shell');

  if (shot) {
    await fs.mkdir(shots, { recursive: true });
    await page.screenshot({ path: path.join(shots, `tab1-${theme}-${width}.png`) });
    // The whole tab: a viewport as tall as the page's scroll height.
    const tall = await frame.evaluate(() => document.getElementById('insights').scrollHeight);
    await page.setViewportSize({ width, height: tall + 80 });
    await frame.waitForFunction((h) => document.getElementById('insights').clientHeight >= h, tall);
    await page.screenshot({ path: path.join(shots, `tab1-${theme}-${width}-full.png`) });
    await page.setViewportSize({ width, height: 1000 });
  }

  // Controls re-query; a breakdown row selects its workspace.
  const before = queries.length;
  await frame.click('[data-act="range"][data-v="30d"]');
  await frame.waitForSelector('[data-act="range"][data-v="30d"][aria-pressed="true"]');
  await frame.click('[data-act="role"][data-v="lead"]');
  await frame.waitForSelector('[data-act="role"][data-v="lead"][aria-pressed="true"]');
  await frame.click('[data-act="role"][data-v="all"]');
  await frame.waitForSelector('#insights[aria-busy="false"] tr.d-ins-row[data-v="w-notes"]');
  await frame.click('tr.d-ins-row[data-v="w-notes"]');
  await frame.waitForFunction(() => document.querySelector('select[data-act="ws"]').value === 'w-notes');
  await frame.waitForSelector('#insights[aria-busy="false"]');
  assert.ok(queries.slice(before).some((q) => q.includes('range=30d') && q.includes('role=lead')), 'role change re-queries with the range');
  assert.ok(queries.at(-1).includes('workspace=w-notes'), 'row click re-queries the workspace');
  assert.equal(await frame.locator('tr.d-ins-row').count(), 0, 'a selected workspace hides the breakdown');
  await frame.selectOption('select[data-act="ws"]', '');
  await frame.waitForSelector('#insights[aria-busy="false"] tr.d-ins-row');

  // Gallery and Viewer are empty states.
  for (const tab of ['gallery', 'viewer']) {
    await frame.click(`[data-act="tab"][data-v="${tab}"]`);
    await frame.waitForSelector(`#d-ins-p-${tab}:not([hidden]) .d-ins-empty`);
    assert.equal(await frame.locator('#d-ins-p-insights').isHidden(), true);
    if (shot && width === 1280 && theme === 'dark') await page.screenshot({ path: path.join(shots, `tab-${tab}-${theme}-${width}.png`) });
  }
  await frame.click('[data-act="tab"][data-v="insights"]');
  await frame.waitForSelector('#d-ins-p-insights:not([hidden])');
  assert.deepEqual(errors, [], 'no console or page error');
  await context.close();
}

(async () => {
  const browser = await chromium.launch();
  try {
    for (const theme of ['dark', 'light']) {
      for (const width of [1280, 760]) {
        await run(browser, { width, theme, shot: !!shots });
        console.log(`ok ${theme} ${width}`);
      }
    }
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
