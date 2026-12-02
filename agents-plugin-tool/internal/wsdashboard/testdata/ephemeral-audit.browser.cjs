// Run by TestEphemeralAuditBrowser against a live disposable dashboard daemon:
// exercises the shell's bottom-bar EphemeralPool trigger, upward matrix popover,
// and separate floating Audit Log popup against real /rail/events ephemeral-calls
// pushes, /api/ephemeral/calls[?session=], /api/ephemeral/calls/<id>, and
// /s/ephemeral-audit-<hash>.mjs.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base, ctlBase, shots, mockup] = process.argv.slice(2);

async function ctl(endpoint, body) {
  const res = await fetch(ctlBase + endpoint, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
  assert.equal(res.status, 204, `ctl ${endpoint} status ${res.status}`);
}

function shot(target, name) {
  if (!shots) return Promise.resolve();
  fs.mkdirSync(shots, { recursive: true });
  return target.screenshot({ path: path.join(shots, name + '.png'), animations: 'disabled' });
}

function makeRichCalls(now) {
  const sec = n => now - n * 1000;
  const min = n => now - n * 60000;
  const longPromptLines = [];
  for (let i = 1; i <= 18; i++) {
    longPromptLines.push(`line ${String(i).padStart(2, '0')}: route ticket context with key=[REDACTED:api_key] segment ${i}`);
  }
  const longPromptText = longPromptLines.join('\n');
  const longPromptBytes = Buffer.byteLength(longPromptText, 'utf8');

  return [
    {
      id: 'ep_run_1',
      seq: 58,
      status: 'running',
      role: 'tier-router',
      tier: 'classifier',
      session: 'livesession',
      harness: 'codex',
      model: 'gpt-5.4-mini',
      effort: 'low',
      mode: 'pure_one_shot',
      created_at: sec(4),
      started_at: sec(3.8),
      ended_at: null,
      error_code: null,
      usage: null,
      flags: { truncated: false, redacted: false, rotated: false },
      system_prompt: { text: 'Classify incoming task complexity into a routing tier.', original_bytes: 54, truncated: false, redactions: 0 },
      prompt: { text: 'Classify: implement ephemeral pool audit UI phase 2', original_bytes: 51, truncated: false, redactions: 0 },
      output: { text: '', original_bytes: 0, truncated: false, redactions: 0 },
      error: null,
    },
    {
      id: 'ep_rst_2',
      seq: 57,
      status: 'resetting',
      role: 'companion-director',
      tier: 'director',
      session: 'livesession',
      harness: 'claude',
      model: 'claude-haiku-4-5',
      effort: 'low',
      mode: 'bounded_rotation',
      created_at: sec(9),
      started_at: sec(8.2),
      ended_at: null,
      error_code: null,
      usage: null,
      flags: { truncated: false, redacted: false, rotated: true },
      system_prompt: { text: 'Direct the companion persona for the active session.', original_bytes: 52, truncated: false, redactions: 0 },
      prompt: { text: 'Session status update: worker running verification suite.', original_bytes: 57, truncated: false, redactions: 0 },
      output: { text: '', original_bytes: 0, truncated: false, redactions: 0 },
      error: null,
    },
    {
      id: 'ep_err_3',
      seq: 56,
      status: 'failed',
      role: 'tier-router',
      tier: 'classifier',
      session: 'livesession',
      harness: 'codex',
      model: 'gpt-5.4-mini',
      effort: 'low',
      mode: 'pure_one_shot',
      created_at: min(1),
      started_at: min(1) + 120,
      ended_at: min(1) + 1480,
      error_code: 'schema_invalid',
      usage: { input: 612, output: 148, cached_input: 128 },
      flags: { truncated: true, redacted: true, rejected: true },
      system_prompt: { text: 'Return strict JSON matching {"tier":"small|medium|large"}.', original_bytes: 58, truncated: false, redactions: 0 },
      prompt: { text: longPromptText, original_bytes: longPromptBytes + 4096, truncated: true, redactions: 18 },
      output: { text: '```json\n{"tier":"xl-invalid","reason":"raw rejected payload"}\n```', original_bytes: 65, truncated: false, redactions: 0 },
      error: { text: 'schema_invalid: unknown tier "xl-invalid" in classifier response', original_bytes: 64, truncated: false, redactions: 0 },
    },
    {
      id: 'ep_ok_4',
      seq: 55,
      status: 'succeeded',
      role: 'supervisor',
      tier: 'small',
      session: 'boardsession',
      harness: 'claude',
      model: 'claude-haiku-4-5',
      effort: 'medium',
      mode: 'bounded_rotation',
      created_at: min(2),
      started_at: min(2) + 80,
      ended_at: min(2) + 920,
      error_code: null,
      usage: { input: 1420, output: 310, cached_input: 900 },
      flags: { truncated: false, redacted: false, rotated: true },
      system_prompt: { text: 'Evaluate worker progress and detect stall loops.', original_bytes: 48, truncated: false, redactions: 0 },
      prompt: { text: 'Worker boardsession has 3 passing checks and 0 errors.', original_bytes: 54, truncated: false, redactions: 0 },
      output: { text: '{"action":"continue","note":"healthy progress"}', original_bytes: 47, truncated: false, redactions: 0 },
      error: null,
    },
    {
      id: 'ep_tmo_5',
      seq: 54,
      status: 'timed_out',
      role: 'companion-director',
      tier: 'director',
      session: 'boardsession',
      harness: 'codex',
      model: 'gpt-5.4-mini',
      effort: 'low',
      mode: 'pure_one_shot',
      created_at: min(4),
      started_at: min(4) + 100,
      ended_at: min(4) + 15100,
      error_code: 'timeout',
      usage: null,
      flags: { truncated: false, redacted: false, rotated: false },
      system_prompt: { text: 'Direct the companion reply within 15s.', original_bytes: 38, truncated: false, redactions: 0 },
      prompt: { text: 'Summarize long diff for boardsession.', original_bytes: 37, truncated: false, redactions: 0 },
      output: { text: '', original_bytes: 0, truncated: false, redactions: 0 },
      error: { text: 'context deadline exceeded after 15.0s', original_bytes: 37, truncated: false, redactions: 0 },
    },
    {
      id: 'ep_ok_6',
      seq: 53,
      status: 'succeeded',
      role: 'tier-router',
      tier: 'classifier',
      session: 'livesession',
      harness: 'codex',
      model: 'gpt-5.4-mini',
      effort: 'low',
      mode: 'pure_one_shot',
      created_at: min(6),
      started_at: min(6) + 90,
      ended_at: min(6) + 640,
      error_code: null,
      usage: { input: 480, output: 64 },
      flags: { truncated: false, redacted: false, rotated: false },
      system_prompt: { text: 'Classify routing tier.', original_bytes: 22, truncated: false, redactions: 0 },
      prompt: { text: 'Small typo fix in README.', original_bytes: 25, truncated: false, redactions: 0 },
      output: { text: '{"tier":"small"}', original_bytes: 16, truncated: false, redactions: 0 },
      error: null,
    },
  ];
}

async function captureMockups(browser) {
  if (!mockup || !shots) return;
  const page = await browser.newPage({ viewport: { width: 1560, height: 980 } });
  await page.goto(pathToFileURL(mockup).href);
  const runs = [
    { theme: 'dark', vp: 'desktop', tag: 'dark-1440' },
    { theme: 'light', vp: 'desktop', tag: 'light-1440' },
    { theme: 'dark', vp: 'medium', tag: 'dark-900' },
    { theme: 'light', vp: 'medium', tag: 'light-900' },
    { theme: 'dark', vp: 'compact', tag: 'dark-580' },
    { theme: 'light', vp: 'compact', tag: 'light-580' },
  ];
  for (const r of runs) {
    await page.locator(`.mock-seg-btn[data-ctrl="theme"][data-val="${r.theme}"]`).click();
    await page.locator(`.mock-seg-btn[data-ctrl="vp"][data-val="${r.vp}"]`).click();
    if (await page.locator('#ep-pop').isHidden()) {
      await page.locator('#ephemeral-trigger').click();
    }
    // Open an error row in the audit popup if not already open so both popover + audit window are visible
    if (await page.locator('#ep-au-win').isHidden()) {
      const errRow = page.locator('#ep-tbody tr.ep-mrow').filter({ hasText: 'ERR' }).first();
      if (await errRow.count()) {
        await errRow.click();
      }
    }
    await page.waitForTimeout(150);
    await shot(page.locator('#sim-viewport'), `mockup-${r.tag}`);
  }
  await page.close();
}

async function newShellContext(browser, theme, width, height) {
  const context = await browser.newContext({
    viewport: { width, height },
    colorScheme: theme,
  });
  await context.addCookies([{ name: 'ws_dashboard_theme', value: theme, url: base }]);
  await context.addInitScript(() => {
    if (self !== top) return;
    const workers = navigator.serviceWorker;
    if (workers) {
      Object.getPrototypeOf(workers).register = async () => {
        throw new Error('No service workers in fixture');
      };
    }
    // Track 500ms intervals for minimal-update duration timer verification.
    const activeIntervals = new Map();
    const origSet = window.setInterval.bind(window);
    const origClear = window.clearInterval.bind(window);
    window.__epIntervals = () => Array.from(activeIntervals.values()).filter(ms => ms === 500).length;
    window.setInterval = function (fn, ms, ...args) {
      const id = origSet(fn, ms, ...args);
      activeIntervals.set(id, ms);
      return id;
    };
    window.clearInterval = function (id) {
      activeIntervals.delete(id);
      return origClear(id);
    };
    // Allow deterministic visibilitychange testing.
    let fakeHidden = false;
    Object.defineProperty(document, 'hidden', {
      configurable: true,
      get() { return fakeHidden; },
    });
    window.__setDocHidden = function (v) {
      fakeHidden = !!v;
      document.dispatchEvent(new Event('visibilitychange'));
    };
  });
  return context;
}

async function runCoreBehaviorTests(browser) {
  await ctl('/reset', { calls: [], total_recorded: 0, evicted_count: 0 });
  const context = await newShellContext(browser, 'dark', 1640, 860);
  const page = await context.newPage();
  const errors = [];
  const apiReqs = [];
  page.on('pageerror', e => errors.push(e.message));
  page.on('request', req => {
    const u = new URL(req.url());
    if (u.origin === base && u.pathname.startsWith('/api/ephemeral/')) {
      apiReqs.push(u.pathname + u.search);
    }
  });

  await page.goto(base + '/s/livesession');
  await page.frameLocator('.sframe.on').locator('#grid').waitFor();
  await page.evaluate(() => { window.__shellToken = 'shell-alive-1'; });

  const trig = page.locator('#ephemeral-trigger');
  await trig.waitFor();

  // 1. Trigger placement and exact #slot-bot-right order: usage -> ephemeral -> holders
  const order = await page.evaluate(() => {
    const slot = document.querySelector('#slot-bot-right');
    const children = Array.from(slot.children).map(el => el.id || el.className);
    const bar = document.querySelector('#shell-bottom').getBoundingClientRect();
    const tb = document.querySelector('#ephemeral-trigger').getBoundingClientRect();
    return { children, bar, tb, vw: innerWidth };
  });
  const idxUsage = order.children.findIndex(c => c.includes('usage-toggle'));
  const idxEp = order.children.indexOf('ephemeral-trigger');
  const idxHd = order.children.indexOf('holders-trigger');
  assert.ok(idxUsage >= 0 && idxEp > idxUsage && idxHd > idxEp, `unexpected #slot-bot-right order: ${JSON.stringify(order.children)}`);
  assert.ok(order.tb.y >= order.bar.y - 0.5 && order.tb.bottom <= order.bar.bottom + 0.5, 'trigger sits inside bottom bar');
  assert.ok(order.tb.right <= order.vw + 0.5 && order.tb.right > order.vw - 260, 'trigger sits at right end of bottom bar');

  // 2. Minimal-update check 1: closed popover updates badge via SSE with ZERO /api/ephemeral fetches
  await page.waitForFunction(() => document.querySelector('#ephemeral-trigger').dataset.state === 'idle');
  assert.equal(await page.locator('#ep-count').textContent(), '0');
  assert.equal(apiReqs.length, 0, 'initial idle load must not fetch /api/ephemeral/*');
  assert.equal(await page.evaluate(() => window.__epIntervals()), 0, 'closed popover must run zero 500ms intervals');

  const now = Date.now();
  await ctl('/add', {
    id: 'ep_push_closed',
    seq: 1,
    status: 'running',
    role: 'tier-router',
    tier: 'classifier',
    session: 'livesession',
    harness: 'codex',
    model: 'gpt-5.4-mini',
    effort: 'low',
    mode: 'pure_one_shot',
    created_at: now - 1000,
    started_at: now - 900,
    flags: {},
  });
  await page.waitForFunction(() => {
    const t = document.querySelector('#ephemeral-trigger');
    return t && t.dataset.state === 'on' && document.querySelector('#ep-count').textContent === '1';
  });
  await page.waitForTimeout(300);
  assert.equal(apiReqs.length, 0, 'closed popover must issue 0 /api/ephemeral/* fetches on ephemeral-calls SSE push');
  assert.equal(await page.evaluate(() => window.__epIntervals()), 0, 'closed popover must still run zero 500ms intervals');

  // Seed rich dataset (2 ON: running + resetting, 2 ERR: failed + timed_out, 2 OK, 8 evicted)
  const calls = makeRichCalls(Date.now());
  await ctl('/reset', { calls, total_recorded: 58, evicted_count: 8 });
  await page.waitForFunction(() => {
    const t = document.querySelector('#ephemeral-trigger');
    return t && t.dataset.state === 'on' && t.dataset.hasErr === 'true' && document.querySelector('#ep-count').textContent === '2';
  });
  assert.equal(apiReqs.length, 0, 'closed popover still issues 0 fetches after reset');

  // 3. Open popover: lazy module import + 1 list fetch + matrix populated + geometry valid
  await trig.click();
  const pop = page.locator('#ep-pop');
  await pop.waitFor({ state: 'visible' });
  await page.waitForFunction(() => document.querySelectorAll('#ep-tbody tr.ep-mrow').length === 6);
  assert.equal(await trig.getAttribute('aria-expanded'), 'true');
  assert.ok(apiReqs.filter(u => u === '/api/ephemeral/calls').length >= 1, 'opening popover fetches /api/ephemeral/calls');
  assert.equal(apiReqs.filter(u => u.startsWith('/api/ephemeral/calls/')).length, 0, 'opening popover does not eagerly fetch details');

  // Minimal-update check 2: duration timer active while open with live call, stops when document.hidden=true
  await page.waitForFunction(() => window.__epIntervals() === 1);
  await page.evaluate(() => window.__setDocHidden(true));
  await page.waitForFunction(() => window.__epIntervals() === 0);
  await page.evaluate(() => window.__setDocHidden(false));
  await page.waitForFunction(() => window.__epIntervals() === 1);

  // Geometry check: above bar, inside viewport, no horizontal overflow
  const geom = await page.evaluate(() => {
    const p = document.querySelector('#ep-pop').getBoundingClientRect();
    const b = document.querySelector('#shell-bottom').getBoundingClientRect();
    const wrap = document.querySelector('#ep-pop .ep-table-wrap');
    return {
      p: { l: p.left, t: p.top, r: p.right, b: p.bottom, w: p.width },
      barTop: b.top,
      vw: innerWidth,
      over: wrap.scrollWidth - wrap.clientWidth,
    };
  });
  assert.ok(geom.p.b <= geom.barTop + 0.5, `popover must stand above bar (${geom.p.b} > ${geom.barTop})`);
  assert.ok(geom.p.t >= 7.5 && geom.p.l >= 7.5 && geom.p.r <= geom.vw - 7.5, `popover inside viewport: ${JSON.stringify(geom.p)}`);
  assert.ok(geom.over <= 1, `popover table must not overflow horizontally (${geom.over}px)`);

  // 4. Minimal-update check 3: in-place row patching without replacing sibling DOM nodes
  await page.evaluate(() => {
    const map = {};
    for (const tr of document.querySelectorAll('#ep-tbody tr.ep-mrow')) {
      map[tr.getAttribute('data-call-id')] = tr;
    }
    window.__rowRefs = map;
  });
  await ctl('/update', {
    id: 'ep_run_1',
    status: 'succeeded',
    ended_at: Date.now(),
    usage: { input: 910, output: 205 },
    output: { text: '{"tier":"medium"}', original_bytes: 17, truncated: false, redactions: 0 },
  });
  await page.waitForFunction(() => {
    const row = document.querySelector('#ep-tbody tr.ep-mrow[data-call-id="ep_run_1"]');
    return row && row.querySelector('.ep-st').textContent === 'OK';
  });
  const patchCheck = await page.evaluate(() => {
    const same = {};
    for (const tr of document.querySelectorAll('#ep-tbody tr.ep-mrow')) {
      const id = tr.getAttribute('data-call-id');
      same[id] = tr === window.__rowRefs[id];
    }
    return same;
  });
  for (const [id, isSame] of Object.entries(patchCheck)) {
    assert.equal(isSame, true, `row ${id} DOM node must be patched in-place without replacement`);
  }

  // Restore ep_run_1 back to running for remaining filter/detail tests
  await ctl('/reset', { calls: makeRichCalls(Date.now()), total_recorded: 58, evicted_count: 8 });
  await page.waitForFunction(() => {
    const row = document.querySelector('#ep-tbody tr.ep-mrow[data-call-id="ep_run_1"]');
    return row && row.querySelector('.ep-st').textContent === 'ON';
  });

  // 5. Client-side filters: Running (includes resetting!) and Errors (failed + timed_out)
  await pop.locator('[data-filter="on"]').click();
  assert.equal(await pop.locator('#ep-tbody tr.ep-mrow').count(), 2, 'Running filter includes running and resetting');
  await pop.locator('[data-filter="err"]').click();
  assert.equal(await pop.locator('#ep-tbody tr.ep-mrow').count(), 2, 'Errors filter includes failed and timed_out');
  await pop.locator('[data-filter="all"]').click();
  assert.equal(await pop.locator('#ep-tbody tr.ep-mrow').count(), 6, 'All filter restores 6 rows');

  // 6. Mutual exclusion with Holders and Usage popovers
  const hdTrig = page.locator('#holders-trigger');
  await hdTrig.click();
  await page.locator('#holders-pop').waitFor({ state: 'visible' });
  await pop.waitFor({ state: 'hidden' });
  assert.equal(await trig.getAttribute('aria-expanded'), 'false');

  await trig.click();
  await pop.waitFor({ state: 'visible' });
  await page.locator('#holders-pop').waitFor({ state: 'hidden' });

  const usageTrig = page.locator('#shell-bottom .usage-toggle');
  if (await usageTrig.count() && await usageTrig.isVisible()) {
    await usageTrig.click();
    await pop.waitFor({ state: 'hidden' });
    await trig.click();
    await pop.waitFor({ state: 'visible' });
  }

  // 7. Row click opens separate floating #ep-au-win, lazily fetches detail, NO #ep-au-cancel
  const detailReqsBefore = apiReqs.filter(u => u.startsWith('/api/ephemeral/calls/')).length;
  await pop.locator('#ep-tbody tr.ep-mrow[data-call-id="ep_err_3"]').click();
  const auWin = page.locator('#ep-au-win');
  await auWin.waitFor({ state: 'visible' });
  await page.waitForFunction(() => {
    const b = document.querySelector('#ep-au-panel .ep-au-banner.ep-au-is-err');
    return b && b.textContent.includes('schema_invalid');
  });
  assert.equal(apiReqs.filter(u => u === '/api/ephemeral/calls/ep_err_3').length, 1, 'row click lazily fetches detail once');
  assert.ok(apiReqs.filter(u => u.startsWith('/api/ephemeral/calls/')).length > detailReqsBefore);
  assert.equal(await page.locator('#ep-au-cancel').count(), 0, 'cancel button (#ep-au-cancel) must NOT be shipped');

  // Default tab for failed call with rejected output is "output"
  assert.equal(await auWin.locator('[data-ep-tab="output"]').getAttribute('aria-selected'), 'true');
  assert.ok((await auWin.locator('#ep-au-panel').textContent()).includes('raw rejected payload'), 'rejected raw output is visible');

  // Prompt tab: redaction chips + redaction banner + truncation omission notice
  await auWin.locator('[data-ep-tab="prompt"]').click();
  assert.ok((await auWin.locator('#ep-au-panel .ep-au-banner.ep-au-is-warn').count()) === 1, 'redaction banner visible');
  assert.ok((await auWin.locator('#ep-au-panel .au-red').count()) >= 1, 'redacted token highlighted');
  assert.ok((await auWin.locator('#ep-au-panel .au-trunc-row').count()) === 1, 'truncation omission notice visible');

  // Wrap toggle & copy button
  const wrapBtn = auWin.locator('#ep-au-wrap');
  assert.equal(await wrapBtn.getAttribute('aria-pressed'), 'true');
  await wrapBtn.click();
  assert.equal(await wrapBtn.getAttribute('aria-pressed'), 'false');
  await wrapBtn.click();
  assert.equal(await wrapBtn.getAttribute('aria-pressed'), 'true');
  await auWin.locator('#ep-au-copy').click();

  // Prev / Next navigation across filtered list
  await auWin.locator('#ep-au-next').click();
  await page.waitForFunction(() => document.querySelector('#ep-au-id').textContent.includes('ep_ok_4'));
  await auWin.locator('#ep-au-next').click();
  await page.waitForFunction(() => document.querySelector('#ep-au-id').textContent.includes('ep_tmo_5'));
  // Meta tab on ep_tmo_5 verifies N/A for null usage and mode label
  await auWin.locator('[data-ep-tab="meta"]').click();
  const metaText = await auWin.locator('#ep-au-panel').textContent();
  assert.ok(metaText.includes('N/A'), `Meta tab should show N/A for null usage, got: ${metaText}`);
  assert.ok(metaText.includes('boardsession'), 'Meta tab shows owning session');

  // 8. Warm session swap persistence: navigate via rail link to boardsession while #ep-au-win is open
  await page.locator('.rs[data-rid="boardsession"] a').first().click();
  await page.waitForFunction(() => document.documentElement.getAttribute('data-rid') === 'boardsession');
  assert.equal(await page.evaluate(() => window.__shellToken), 'shell-alive-1', 'warm swap did not reload shell');
  assert.ok(await auWin.isVisible(), '#ep-au-win persists open across warm session swap');

  // Re-open popover on boardsession, enable current-session filter, then warm-swap back via history.back()
  await trig.click();
  await pop.waitFor({ state: 'visible' });
  const curSessBtn = pop.locator('[data-cur-sess="1"]');
  await curSessBtn.click();
  await page.waitForFunction(() => document.querySelectorAll('#ep-tbody tr.ep-mrow').length === 2);
  assert.ok(apiReqs.includes('/api/ephemeral/calls?session=boardsession'), 'session filter queried boardsession');

  // Warm swap via popstate (Back) keeps #ep-pop open AND automatically follows livesession
  await page.goBack();
  await page.waitForFunction(() => document.documentElement.getAttribute('data-rid') === 'livesession');
  assert.ok(await pop.isVisible(), '#ep-pop stays open across warm popstate session swap');
  await page.waitForFunction(() => document.querySelectorAll('#ep-tbody tr.ep-mrow').length === 4);
  assert.ok(apiReqs.includes('/api/ephemeral/calls?session=livesession'), 'session filter followed warm swap to livesession');

  // Turn off session filter before eviction test
  await curSessBtn.click();
  await page.waitForFunction(() => document.querySelectorAll('#ep-tbody tr.ep-mrow').length === 6);

  // 9. Evicted record (404): evict ep_tmo_5 and click refresh -> inline evicted notice, 0 pageerrors
  await ctl('/evict', { id: 'ep_tmo_5' });
  await pop.locator('#ep-refresh-btn').click();
  await page.waitForFunction(() => {
    const st = document.querySelector('#ep-au-panel .au-state');
    return st && st.textContent.toLowerCase().includes('evicted');
  });
  const evictedText = await auWin.locator('#ep-au-panel .au-state').textContent();
  assert.ok(evictedText.toLowerCase().includes('evicted'), `expected evicted notice, got: ${evictedText}`);

  // 10. Close both windows -> duration timer stops
  await auWin.locator('#ep-au-close').click();
  await auWin.waitFor({ state: 'hidden' });
  await pop.locator('#ep-close-btn').click();
  await pop.waitFor({ state: 'hidden' });
  await page.waitForFunction(() => window.__epIntervals() === 0);

  assert.deepEqual(errors, [], `core behavior page errors: ${errors.join('; ')}`);
  await context.close();
}

async function runVisualAndResponsiveSweep(browser) {
  const configs = [
    { theme: 'dark', width: 1440, height: 860, alert: false, tag: 'dark-1440' },
    { theme: 'light', width: 1440, height: 860, alert: false, tag: 'light-1440' },
    { theme: 'dark', width: 900, height: 860, alert: true, tag: 'dark-900' },
    { theme: 'light', width: 900, height: 860, alert: true, tag: 'light-900' },
    { theme: 'dark', width: 580, height: 860, alert: false, tag: 'dark-580' },
    { theme: 'light', width: 580, height: 860, alert: false, tag: 'light-580' },
  ];

  for (const cfg of configs) {
    await ctl('/reset', { calls: makeRichCalls(Date.now()), total_recorded: 58, evicted_count: 8 });
    const context = await newShellContext(browser, cfg.theme, cfg.width, cfg.height);
    const page = await context.newPage();
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));

    await page.goto(base + '/s/livesession');
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    await page.locator('#ephemeral-trigger').waitFor();

    if (cfg.alert) {
      await page.evaluate(() => {
        const el = document.querySelector('#talert');
        if (el) {
          el.textContent = '1 worker delayed · 94s';
          el.hidden = false;
        }
      });
    }

    await page.locator('#ephemeral-trigger').click();
    await page.locator('#ep-pop').waitFor({ state: 'visible' });
    await page.waitForFunction(() => document.querySelectorAll('#ep-tbody tr.ep-mrow').length === 6);

    // Open failed row so both popover and audit popup are visible in captures
    await page.locator('#ep-tbody tr.ep-mrow[data-call-id="ep_err_3"]').click();
    await page.locator('#ep-au-win').waitFor({ state: 'visible' });
    await page.waitForFunction(() => !!document.querySelector('#ep-au-panel .ep-au-banner.ep-au-is-err'));
    await page.waitForTimeout(150);

    const layout = await page.evaluate(() => {
      const p = document.querySelector('#ep-pop').getBoundingClientRect();
      const a = document.querySelector('#ep-au-win').getBoundingClientRect();
      const b = document.querySelector('#shell-bottom').getBoundingClientRect();
      return {
        vw: innerWidth,
        vh: innerHeight,
        pop: { l: p.left, t: p.top, r: p.right, b: p.bottom, w: p.width },
        au: { l: a.left, t: a.top, r: a.right, b: a.bottom, w: a.width },
        barTop: b.top,
      };
    });

    assert.ok(layout.pop.l >= -1 && layout.pop.r <= layout.vw + 1, `${cfg.tag}: popover inside viewport width ${JSON.stringify(layout.pop)}`);
    assert.ok(layout.pop.b <= layout.barTop + 1, `${cfg.tag}: popover above bottom bar`);
    assert.ok(layout.au.l >= -1 && layout.au.r <= layout.vw + 1, `${cfg.tag}: audit popup inside viewport width ${JSON.stringify(layout.au)}`);
    assert.ok(layout.au.t >= -1 && layout.au.b <= layout.vh + 1, `${cfg.tag}: audit popup inside viewport height ${JSON.stringify(layout.au)}`);

    if (cfg.width <= 580) {
      // Narrow layout docks #ep-au-win to the bottom and disables pointer drag.
      const beforeTop = layout.au.t;
      const whd = await page.locator('#ep-au-whd').boundingBox();
      await page.mouse.move(whd.x + whd.width / 2, whd.y + whd.height / 2);
      await page.mouse.down();
      await page.mouse.move(whd.x + whd.width / 2 + 40, whd.y + whd.height / 2 - 80);
      await page.mouse.up();
      const afterTop = await page.evaluate(() => document.querySelector('#ep-au-win').getBoundingClientRect().top);
      assert.ok(Math.abs(afterTop - beforeTop) <= 1, `${cfg.tag}: narrow bottom sheet must not drag`);
    }

    await shot(page, `live-${cfg.tag}`);
    assert.deepEqual(errors, [], `${cfg.tag} page errors: ${errors.join('; ')}`);
    await context.close();
  }
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    await captureMockups(browser);
    await runCoreBehaviorTests(browser);
    await runVisualAndResponsiveSweep(browser);
    console.log('PASS ephemeral audit browser suite (core + responsive dark/light 1440/900/580)');
  } finally {
    await browser.close();
  }
})().catch(e => {
  console.error(e);
  process.exitCode = 1;
});
