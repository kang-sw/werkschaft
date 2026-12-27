// Chromium acceptance for the global /insights page (insights_browser_test.go):
// the shell frames the page, the page draws Tab 1 from a fixture
// /api/insights/overview under its own nonce CSP with no console error, the
// controls re-query, and a breakdown row selects its workspace. Phase 2: the
// Gallery and Viewer start empty, a deep link opens the generate drawer, a
// static report generates end to end against the test daemon and opens in the
// sandboxed Viewer frame, the variant toggle reaches it, the Gallery lists it,
// and a 1.5 s hold deletes it (a short press and Escape cancel). Phase 3, with
// the LLM routing stubbed: the switch stays disabled with a reason when no
// harness is offered, turns on with its estimate and harness picker when two
// are, and an LLM Generate shows its running line and the failure reason
// without reaching the daemon. With a shots
// directory it also writes Tab 1, Tab 2 (drawer open, LLM on) and Tab 3 in both themes
// at 1280px and 760px, and the stored report opened standalone from file://.
const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const path = require('node:path');
const os = require('node:os');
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
  page.on('response', r => { if (r.status() >= 400) console.log('HTTP ' + r.status() + ' ' + r.url()); });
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
  const cta = frame.locator('.d-ins-hdr [data-act="new"]');
  assert.equal(await cta.isEnabled(), true, 'the report CTA is enabled');
  assert.equal(await cta.getAttribute('aria-expanded'), 'false');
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

  // Gallery and Viewer start empty: every run deletes the report it makes.
  for (const tab of ['gallery', 'viewer']) {
    await frame.click(`[data-act="tab"][data-v="${tab}"]`);
    await frame.waitForSelector(`#d-ins-p-${tab}:not([hidden]) .d-ins-empty`);
    assert.equal(await frame.locator('#d-ins-p-insights').isHidden(), true);
  }
  await phase2(page, { width, theme, shot });
  assert.deepEqual(errors, [], 'no console or page error');
  await context.close();
}

async function insightsFrame(page) {
  const el = page.locator('iframe[src^="/insights?frame=1"]');
  await el.waitFor({ state: 'attached' });
  const frame = await (await el.elementHandle()).contentFrame();
  await frame.waitForSelector('#insights[aria-busy="false"]');
  return frame;
}

const hashIs = (want) => (u) => u.pathname === '/insights' && u.search === '' && u.hash === want;

// The LLM routing answers are stubbed: no test run ever spends a token.
const EST = { input_tokens: 38000, output_cap_tokens: 8000, seconds: 90 };
const NO_ROUTE = { harnesses: [], default: '', estimate: EST };
const TWO_ROUTES = {
  harnesses: [
    { id: 'claude', label: 'Claude', model: 'opus', effort: 'high' },
    { id: 'codex', label: 'Codex', model: 'gpt-5', effort: 'medium' },
  ],
  default: 'codex',
  estimate: EST,
};
const LLM_JOB = 'f'.repeat(32);

async function phase2(page, { width, theme, shot }) {
  const name = (kind) => path.join(shots, `${kind}-${theme}-${width}.png`);
  let offer = NO_ROUTE;
  const optionQueries = [];
  const jobBodies = [];
  await page.route('**/api/insights/llm/options?*', async (route) => {
    optionQueries.push(new URL(route.request().url()).searchParams.toString());
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(offer) });
  });
  // A static job reaches the daemon; an LLM one is answered here.
  await page.route('**/api/insights/jobs', async (route) => {
    const body = route.request().postDataJSON();
    jobBodies.push(body);
    if (!body.llm) return route.continue();
    await route.fulfill({ status: 202, contentType: 'application/json', body: JSON.stringify({ job_id: LLM_JOB }) });
  });
  let releaseJob;
  const jobGate = new Promise((resolve) => { releaseJob = resolve; });
  await page.route(`**/api/insights/jobs/${LLM_JOB}`, async (route) => {
    await jobGate;
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ job_id: LLM_JOB, status: 'failed', reason: 'stub: harness exited 1' }) });
  });

  // A top-level deep link reaches the frame, which moves its state to the hash.
  await page.goto(origin + '/insights?tab=gallery&drawer=1');
  const frame = await insightsFrame(page);
  await frame.waitForSelector('#d-ins-p-gallery:not([hidden]) #d-ins-drawer');
  await page.waitForURL(hashIs('#tab=gallery&drawer=1'));
  assert.equal(await frame.getAttribute('.d-ins-hdr [data-act="new"]', 'aria-expanded'), 'true');
  // No routing offered: the switch stays off and says why; a static report
  // can still be generated once the answer is in.
  await frame.waitForSelector('#d-ins-drawer [data-act="generate"]:not([disabled])');
  const toggle = frame.locator('#d-ins-drawer [role="switch"]');
  assert.equal(await toggle.getAttribute('aria-checked'), 'false', 'the LLM switch is off');
  assert.equal(await toggle.getAttribute('aria-disabled'), 'true', 'the LLM switch is unavailable');
  assert.ok(await toggle.getAttribute('title'), 'the unavailable LLM switch says why');
  assert.deepEqual(optionQueries, ['range=7d'], 'one options read for the drawer scope');
  assert.deepEqual(await frame.$$eval('#d-ins-drawer [data-act="d-sec"]', (els) => els.map((e) => e.checked)), [true, true, true, true, false]);
  assert.equal(await frame.locator('[data-act="d-sec"][data-v="narrative"]').isDisabled(), true);
  assert.match(await frame.textContent('#d-ins-drawer .d-ins-size'), /insights-\d{4}-\d{2}-\d{2}-.*-full\.html/);
  // The estimate follows the drawer's range.
  await frame.click('#d-ins-drawer [data-act="d-range"][data-v="30d"]');
  await frame.waitForSelector('#d-ins-drawer [data-act="generate"]:not([disabled])');
  assert.deepEqual(optionQueries, ['range=7d', 'range=30d']);

  // Shareable drops the snapshot section; Personal Full restores it.
  await frame.click('[data-act="d-preset"][data-v="shareable"]');
  await frame.waitForSelector('[data-act="d-sec"][data-v="snapshot"]:not(:checked)');
  await frame.click('[data-act="d-preset"][data-v="personal_full"]');
  await frame.waitForSelector('[data-act="d-sec"][data-v="snapshot"]:checked');

  // Generate a static report end to end (the daemon's own overview, machine-wide).
  await frame.click('#d-ins-drawer [data-act="generate"]');
  await frame.waitForSelector('#d-ins-p-viewer:not([hidden]) iframe.d-ins-frame', { timeout: 20000 });
  await page.waitForURL((u) => /^#tab=viewer&report=[0-9a-f]{32}$/.test(u.hash));
  const id = new URL(page.url()).hash.slice('#tab=viewer&report='.length);
  assert.deepEqual(jobBodies, [{ range: '30d', workspace: '', preset: 'personal_full', sections: ['01', '03', '05', 'snapshot'], llm: false }]);
  const ifr = frame.locator('iframe.d-ins-frame');
  assert.equal(await ifr.getAttribute('src'), `/api/insights/reports/${id}/frame`);
  assert.equal(await ifr.getAttribute('sandbox'), 'allow-scripts', 'the report frame runs scripts only, with no same-origin');
  assert.equal(await ifr.getAttribute('allow'), 'clipboard-write');
  assert.equal(await ifr.getAttribute('referrerpolicy'), 'no-referrer');
  assert.equal(await frame.getAttribute('#d-ins-p-viewer a[target="_blank"]', 'href'), `/api/insights/reports/${id}/frame`, 'print opens the report on its own');
  assert.deepEqual(await frame.$$eval('#d-ins-p-viewer a[download]', (els) => els.map((e) => e.getAttribute('href'))),
    [`/api/insights/reports/${id}/download?variant=full`, `/api/insights/reports/${id}/download?variant=shareable`]);
  const report = await (await ifr.elementHandle()).contentFrame();
  await report.waitForSelector('[data-section="01"]');
  assert.equal(await report.evaluate(() => { try { return String(window.parent.document.title); } catch (e) { return 'blocked'; } }), 'blocked', 'the report cannot reach the page');
  assert.equal(await report.isChecked('#d-report-shareable'), false);
  assert.equal(await report.locator('[data-report-print]').first().isDisabled(), true);
  assert.ok(await report.locator('[data-report-print]').first().getAttribute('title'));
  assert.equal(await report.locator('[data-report-save]').isDisabled(), true);

  if (width === 1280 && theme === 'dark') {
    const solo = await page.context().newPage();
    const soloErrors = [];
    solo.on('console', (m) => { if (m.type() === 'error') soloErrors.push(m.text()); });
    solo.on('pageerror', (e) => soloErrors.push(String(e)));
    const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'insights-save-'));
    try {
      await solo.goto(origin + `/api/insights/reports/${id}/frame`);
      await solo.waitForSelector('[data-report-save]:not(:disabled)');
      const download = solo.waitForEvent('download');
      await solo.click('[data-report-save]');
      const saved = path.join(dir, 'report.html');
      await (await download).saveAs(saved);
      await solo.goto('file://' + saved);
      await solo.waitForSelector('[data-report-save]:not(:disabled)');
      await solo.check('#d-report-shareable');
      await solo.waitForFunction(() => document.querySelector('[data-report-save]').disabled);
      assert.deepEqual(soloErrors, [], 'standalone saved report preserves its CSP runtime');
    } finally {
      await solo.close();
      await fs.rm(dir, { recursive: true, force: true });
    }
  }
  if (shot) await page.screenshot({ path: name('tab3') });

  // The variant toggle reaches the sandboxed report by postMessage.
  await frame.click('[data-act="variant"][data-v="shareable"]');
  await report.waitForFunction(() => document.querySelector('#d-report-shareable').checked &&
    [...document.querySelectorAll('[data-variant="full-only"]')].every((n) => n.hidden));
  await frame.click('[data-act="variant"][data-v="full"]');
  await report.waitForFunction(() => !document.querySelector('#d-report-shareable').checked);

  // The Gallery lists it; its card opens it again.
  await frame.click('#d-ins-p-viewer [data-act="tab"][data-v="gallery"]');
  const card = frame.locator(`.d-ins-rc[data-report="${id}"]`);
  await card.waitFor();
  assert.equal(await frame.locator('.d-ins-rc').count(), 1);
  assert.equal(await card.locator('a[download]').getAttribute('href'), `/api/insights/reports/${id}/download?variant=full`);
  await card.locator('[data-act="open"]').click();
  await page.waitForURL(hashIs(`#tab=viewer&report=${id}`));
  await frame.click('#d-ins-p-viewer [data-act="tab"][data-v="gallery"]');
  await card.waitFor();

  // The header CTA opens the drawer beside the gallery. With routing offered,
  // Personal Full turns the LLM on and shows the estimate before any spend.
  offer = TWO_ROUTES;
  await frame.click('.d-ins-hdr [data-act="new"]');
  await frame.waitForSelector('#d-ins-drawer [role="switch"][aria-checked="true"]');
  await page.waitForURL(hashIs('#tab=gallery&drawer=1'));
  assert.equal(await toggle.getAttribute('aria-disabled'), null);
  assert.equal(await toggle.getAttribute('title'), null);
  assert.match(await toggle.locator('small').textContent(), /38(\.0)?K.*8(\.0)?K/,'the estimate shows before Generate');
  const pick = frame.locator('#d-ins-drawer select[data-act="d-harness"]');
  assert.equal(await pick.inputValue(), 'codex', 'the default harness is selected');
  assert.match(await frame.textContent('#d-ins-drawer'), /Codex · gpt-5 · medium/);
  assert.equal(await frame.locator('[data-act="d-sec"][data-v="narrative"]:checked').isEnabled(), true);
  assert.equal(jobBodies.length, 1, 'opening the drawer spends nothing');
  if (shot) await page.screenshot({ path: name('tab2') });
  await pick.selectOption('claude');
  await frame.waitForFunction(() => /Claude · opus · high/.test(document.getElementById('d-ins-drawer').textContent));
  // The switch flips by keyboard; off drops the narrative, on restores it.
  await toggle.focus();
  await page.keyboard.press('Space');
  await frame.waitForSelector('#d-ins-drawer [role="switch"][aria-checked="false"]');
  assert.equal(await pick.count(), 0);
  await toggle.click();
  await frame.waitForSelector('#d-ins-drawer [role="switch"][aria-checked="true"]');
  // Generate: the running line names the routing; the failure reads out.
  await frame.click('#d-ins-drawer [data-act="generate"]');
  await frame.waitForSelector('#d-ins-drawer[aria-busy="true"] [role="status"]');
  assert.match(await frame.textContent('#d-ins-drawer [role="status"]'), /Claude · opus · high/);
  assert.equal(await toggle.getAttribute('aria-disabled'), 'true', 'the switch locks while the job runs');
  releaseJob();
  await frame.waitForSelector('#d-ins-drawer [role="alert"]');
  assert.match(await frame.textContent('#d-ins-drawer [role="alert"]'), /stub: harness exited 1/);
  assert.equal(await frame.locator('#d-ins-drawer [role="status"]').count(), 0);
  assert.deepEqual(jobBodies.at(-1), {
    range: '7d', workspace: '', preset: 'personal_full', sections: ['01', '02', '03', '04', '05', '06', '07', '08', 'snapshot'], llm: true, harness: 'claude',
  });
  // Shareable turns the LLM off.
  await frame.click('[data-act="d-preset"][data-v="shareable"]');
  await frame.waitForSelector('#d-ins-drawer [role="switch"][aria-checked="false"]:not([aria-disabled])');
  await frame.click('[data-act="drawer-close"]');
  await frame.waitForSelector('#d-ins-drawer', { state: 'detached' });
  await page.waitForURL(hashIs('#tab=gallery'));

  if (shot) {
    // The stored report, downloaded and opened standalone from file://.
    const res = await page.request.get(`${origin}/api/insights/reports/${id}/download?variant=full`);
    assert.equal(res.status(), 200);
    const file = path.join(shots, `report-${theme}-${width}.html`);
    await fs.writeFile(file, await res.body());
    const solo = await page.context().newPage();
    await solo.goto('file://' + file);
    await solo.waitForSelector('[data-section="01"]');
    await solo.screenshot({ path: name('standalone'), fullPage: true });
    await solo.close();
  }

  // Delete holds for 1.5 s: a short press and Escape cancel, a full hold deletes.
  const del = card.locator('[data-hold]');
  const held = (state) => frame.waitForSelector(state ? `[data-hold="${id}"][data-hold-state="${state}"]` : `[data-hold="${id}"]:not([data-hold-state])`);
  const box = await del.boundingBox();
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await page.mouse.down();
  await held('holding');
  await page.mouse.up();
  await held(null);
  await del.focus();
  await page.keyboard.down('Space');
  await held('holding');
  await page.keyboard.press('Escape');
  await held(null);
  await page.keyboard.up('Space');
  assert.equal(await card.count(), 1, 'a cancelled hold keeps the report');
  if (width === 760) {
    await page.keyboard.down('Enter');
    await held('ready');
    await page.keyboard.up('Enter');
  } else {
    await page.mouse.down();
    await held('ready');
    await page.mouse.up();
  }
  await card.waitFor({ state: 'detached' });
  await frame.waitForSelector('#d-ins-p-gallery .d-ins-empty');
}

(async () => {
  const browser = await chromium.launch();
  require('./browser-diagnostics.cjs').observe(browser);
  try {
    for (const theme of ['dark', 'light']) {
      for (const width of [1280, 760]) {
        await run(browser, { width, theme, shot: !!shots });
        console.log(`ok ${theme} ${width}`);
      }
    }
  } catch (error) {
    await require('./browser-diagnostics.cjs').dump(browser);
    throw error;
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
