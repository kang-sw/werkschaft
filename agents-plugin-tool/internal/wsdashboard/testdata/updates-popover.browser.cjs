// Run by TestUpdatesPopoverBrowser against a disposable fixture daemon: the
// harness CLI part of the unified Updates popover (#upbtn -> #upop) and the
// rev3 comparison captures. Every /api/updates* and /api/harness/* request
// is answered by a Playwright route (updates-browser-fakes.cjs), so nothing
// reaches the network, stops a session, or runs an update; the Desktop
// Shell bridge is a page stub. Pins: the header count covers only available
// updates; nothing stops or updates without an explicit click on the plan
// the dry run returned; the confirming stop names exactly the planned
// external incarnations; failures render inline and retry only through a
// fresh plan; manual and macOS rows copy their command; refresh and partial
// or failed loads render softly. Copy is compared with the page's own wsT
// table entries, never pinned. With UPDATES_SHOTS set it writes
// live-{1100,420}-{dark,light}-{available,plan}.png there (Korean, 800px
// tall, the rev3 mockup's sample data without its Phase 2 cards).
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const F = require('./updates-browser-fakes.cjs');
const [base] = process.argv.slice(2);
const shots = process.env.UPDATES_SHOTS || '';

const errors = [];
const T = (page, key, ...args) => page.evaluate(([k, a]) => window.wsT(k, ...a), [key, args]);
const RUNNING = { canary: false, version: '0.56.2' };
const BIRTH = '133802304000000000';
const CLAUDE_EXE = 'C:\\Users\\dev\\AppData\\Roaming\\npm\\node_modules\\@anthropic-ai\\claude-code\\bin\\claude.exe';

async function openPage(browser, { width = 1100, height = 800, locale = 'ko-KR', scheme = 'dark', payload, respond, bridge = false, clipboard = false } = {}) {
  const context = await browser.newContext({ viewport: { width, height }, locale, colorScheme: scheme });
  applyDefaultTimeouts(context);
  // The dashboard theme follows its own preference cookie, not the emulated
  // color scheme.
  await context.addCookies([{ name: 'ws_dashboard_theme', value: scheme, url: base }]);
  if (clipboard) await context.grantPermissions(['clipboard-read', 'clipboard-write'], { origin: new URL(base).origin });
  const api = await F.fakeUpdatesApi(context, payload);
  // respond wraps the default answers before navigation, so even the
  // initial /api/updates fetch sees it.
  if (respond) api.respond = respond(api.respond);
  const page = await context.newPage();
  const pageErrors = [];
  F.watchErrors(page, pageErrors);
  if (bridge) await page.addInitScript(F.currentBridge, RUNNING);
  await page.goto(base + '/');
  await page.waitForFunction(() => window.wsUpdatesPopoverMounted === true && typeof window.wsT === 'function');
  await page.waitForFunction(s => (document.documentElement.getAttribute('data-theme') === 'light') === (s === 'light'), scheme);
  if (bridge) await page.waitForFunction(() => window.__calls.includes('subscribe') && window.__calls.includes('channel'));
  await waitUntil('the deferred initial /api/updates fetch', () => api.gets().length >= 1);
  return { page, api, pageErrors, close: async () => { errors.push(...pageErrors); await context.close(); } };
}

// The update count paints as its number, or as the ::after dot once the bar
// folds its labels (.bu-icons) and the number itself is hidden.
const countPainted = page => page.waitForFunction(() => {
  const el = document.getElementById('upcnt'), dot = getComputedStyle(el, '::after');
  if (!el.getClientRects().length) return false;
  return getComputedStyle(el).visibility === 'visible' || (dot.content !== 'none' && dot.visibility === 'visible' && parseFloat(dot.width) > 0);
});

async function openUpdates(page) {
  if (await page.locator('#upop').evaluate(e => e.hidden)) await page.locator('#upbtn').click();
  await page.locator('#upop[data-placed]').waitFor({ state: 'visible' });
}

const row = (page, name) => page.locator('#upop .upd-row').filter({ has: page.locator(`.hb[data-h="${name}"]:not(.sm)`) });
const act = (page, a, name) => page.locator(`#upop [data-a="${a}"]` + (name ? `[data-n="${name}"]` : ''));
const harnessCard = async page => page.locator('#upop section.upd-card').filter({ has: page.locator('h4', { hasText: await T(page, 'js.updates.harness') }) });

// Answers the matching request with a held promise; release(reply) answers it.
function hold(api, match) {
  const d = F.deferred();
  const prev = api.respond;
  api.respond = entry => {
    if (!match(entry)) return prev(entry);
    api.respond = prev;
    return d.promise;
  };
  return { release: reply => d.resolve(reply) };
}
const isPlan = name => e => e.method === 'POST' && e.path === `/api/harness/${name}/stop` && e.body && e.body.dry_run === true;
const isStop = name => e => e.method === 'POST' && e.path === `/api/harness/${name}/stop` && !(e.body && e.body.dry_run === true);
const isUpdate = name => e => e.method === 'POST' && e.path === `/api/harness/${name}/update`;
const isCheck = e => e.method === 'POST' && e.path === '/api/updates/check';
const count = (api, match) => api.log.filter(match).length;
const logged = (api, match, n, label) => waitUntil(label, () => ({ ok: count(api, match) >= n, detail: JSON.stringify(api.log.slice(-4)) }));

// Each affected session is one line: its small badge sits left of the title
// on the same row (page-wide usage styles once stacked them).
async function assertSessionsInline(page, label) {
  const lines = await page.locator('#upop .upd-plan .upd-sess').evaluateAll(els => els.map(e => {
    const b = e.querySelector('.hb.sm').getBoundingClientRect();
    const s = e.querySelector(':scope > span:last-child').getBoundingClientRect();
    return { bx: b.right, sx: s.left, by: b.top + b.height / 2, sy: s.top + s.height / 2, h: e.getBoundingClientRect().height };
  }));
  assert.ok(lines.length > 0, `${label}: the plan lists sessions`);
  for (const l of lines) {
    assert.ok(l.bx <= l.sx, `${label}: the session badge precedes its title (${l.bx} > ${l.sx})`);
    assert.ok(Math.abs(l.by - l.sy) <= 2, `${label}: the session badge and title share a line (${l.by} vs ${l.sy})`);
    assert.ok(l.h <= 24, `${label}: a session line stays one row tall (${l.h}px)`);
  }
}

// The popover has no visible outer ring, its header keeps no fill of its
// own, and no Desktop name or version is clipped.
async function assertCalmSurface(page, label) {
  const look = await page.locator('#upop').evaluate(e => {
    const hd = e.querySelector('.upd-hd');
    const clipped = [...e.querySelectorAll('.upd-card .upd-nm, .upd-card .upd-vs')].filter(n => n.scrollWidth > n.clientWidth).map(n => n.textContent);
    return { shadow: getComputedStyle(e).boxShadow, hdBg: getComputedStyle(hd).backgroundColor, clipped };
  });
  assert.ok(!/inset/.test(look.shadow), `${label}: the popover draws no outer ring (${look.shadow})`);
  assert.equal(look.hdBg, 'rgba(0, 0, 0, 0)', `${label}: the header has no fill of its own`);
  assert.deepEqual(look.clipped, [], `${label}: no name or version is clipped`);
}

function withHarness(payload, name, patch) {
  return { ...payload, harnesses: payload.harnesses.map(h => (h.name === name ? { ...h, ...patch } : h)) };
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    // rev3 comparison captures: Windows Desktop Shell with a stable offer,
    // Claude and Codex updatable, AGY current. Like the mockup, "available"
    // is the open popover before any plan, "plan" the same popover showing
    // the Claude stop plan.
    for (const width of [1100, 420]) {
      for (const scheme of ['dark', 'light']) {
        const sample = F.samplePayload(Date.now(), 'windows');
        const { page, api, pageErrors, close } = await openPage(browser, { width, scheme, bridge: true, payload: () => sample });
        await page.evaluate(() => window.__emit({ state: 'phase', phase: { phase: 'available', version: '0.57.0', skipped: false } }));
        await waitUntil('the header count of three', async () => (await page.locator('#upcnt').textContent()) === '3');
        for (const name of ['aria-label', 'title']) assert.equal(await page.locator('#upbtn').getAttribute(name), await T(page, 'js.updates.count', 3), name);
        await countPainted(page);
        assert.equal(await page.locator('#upop').isVisible(), false, 'the popover stays closed until clicked');
        await openUpdates(page);
        assert.equal(await page.locator('#upop').getAttribute('data-narrow'), width <= 600 ? '' : null);
        await page.locator('#upop [data-a="c-open"]').waitFor({ state: 'visible' });
        await page.locator('#upop [data-a="d-download"]').waitFor({ state: 'visible' });
        assert.equal(await page.locator('#upop .upd-chk').textContent(), await T(page, 'js.updates.checked.hour', 2));
        assert.equal(await page.locator('#upop .upd-card').count(), 2, 'Phase 1 renders the Desktop and harness cards only');
        assert.equal(await row(page, 'agy').evaluate(e => e.classList.contains('slim')), true, 'a current harness is a slim row');
        const pop = await page.locator('#upop').boundingBox();
        assert.ok(pop.y >= 0 && pop.y + pop.height <= 800, `${width}-${scheme}: the popover fits above the footer`);
        await assertCalmSurface(page, `${width}-${scheme}`);
        if (shots) await page.screenshot({ path: path.join(shots, `live-${width}-${scheme}-available.png`), animations: 'disabled' });
        api.respond = entry => (isPlan('claude')(entry) ? F.ok({ sessions: sample.harnesses[0].sessions, external_processes: [] }) : F.ok(sample));
        await act(page, 'h-plan', 'claude').click();
        await page.locator('#upop .upd-plan .upd-sess').nth(1).waitFor({ state: 'visible' });
        await act(page, 'h-go', 'claude').waitFor({ state: 'visible' });
        await assertSessionsInline(page, `${width}-${scheme}`);
        if (shots) await page.screenshot({ path: path.join(shots, `live-${width}-${scheme}-plan.png`), animations: 'disabled' });
        assert.equal(api.mutations().length, 0, 'the captures never stop or update');
        assert.deepEqual(pageErrors, [], `${width}-${scheme}: zero console errors`);
        await close();
      }
    }

    // Consent: the dry run fills the plan; only an explicit click confirms
    // exactly the planned incarnations; stop then update run in order with
    // progress, and the answered harness replaces the row.
    {
      let payload = F.samplePayload(Date.now(), 'windows');
      const { page, api, close } = await openPage(browser, { payload: () => payload });
      await waitUntil('the header count of two', async () => (await page.locator('#upcnt').textContent()) === '2');
      assert.equal(await page.locator('#upbtn').getAttribute('aria-label'), await T(page, 'js.updates.count', 2));
      assert.equal(api.posts().length, 0, 'loading the page posts nothing');
      // A visible page with a fresh fetch does not refetch.
      await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
      await openUpdates(page);
      await page.locator('#upop [data-a="check"]').click();
      await logged(api, isCheck, 1, 'the header refresh');
      const firstCheck = api.log.findIndex(isCheck);
      assert.equal(api.log.slice(0, firstCheck).filter(e => e.method === 'GET').length, 2, 'one GET after load and one on open, none on a fresh visibilitychange');
      assert.deepEqual(api.log[firstCheck].body, {}, 'the check body is empty');
      await page.waitForFunction(() => !document.querySelector('#upop [data-a="check"]').disabled);

      assert.equal(await act(page, 'h-plan', 'claude').textContent(), await T(page, 'js.updates.stop_update'));
      assert.equal(await act(page, 'h-plan', 'codex').count(), 1);
      assert.equal(await row(page, 'agy').locator('button').count(), 0, 'a current harness has no action');
      assert.equal(await row(page, 'agy').locator('.upd-mut').textContent(), await T(page, 'js.updates.latest'));

      const plan1 = hold(api, isPlan('claude'));
      await act(page, 'h-plan', 'claude').click();
      await logged(api, isPlan('claude'), 1, 'the claude dry run');
      assert.deepEqual(api.log.find(isPlan('claude')).body, { dry_run: true }, 'the plan is a dry run');
      assert.equal(await row(page, 'claude').locator('.upd-mut').textContent(), await T(page, 'js.updates.checking'));
      const external = [{ pid: 4242, birth: BIRTH, image_path: CLAUDE_EXE }];
      plan1.release(F.ok({ sessions: payload.harnesses[0].sessions, external_processes: external }));
      const plan = page.locator('#upop .upd-plan');
      await plan.waitFor({ state: 'visible' });
      assert.equal(await plan.locator('.upd-q').textContent(), await T(page, 'js.updates.plan.q'));
      assert.equal(await plan.locator('.upd-sess').count(), 2);
      assert.equal(await plan.locator('.upd-sess .hb.sm[data-h="claude"]').count(), 2, 'affected sessions carry small harness badges');
      assert.deepEqual(await plan.locator('.upd-sess > span:last-child').allTextContents(), payload.harnesses[0].sessions.map(s => s.title));
      assert.equal(await plan.locator('.upd-sub').textContent(), await T(page, 'js.updates.plan.external', 1));
      assert.equal(api.mutations().length, 0, 'showing the plan stops nothing');
      await act(page, 'h-cancel', 'claude').click();
      await plan.waitFor({ state: 'detached' });
      assert.equal(api.mutations().length, 0, 'cancel stops nothing');

      api.respond = (prev => entry => (isPlan('claude')(entry) ? F.ok({ sessions: payload.harnesses[0].sessions, external_processes: external }) : prev(entry)))(api.respond);
      await act(page, 'h-plan', 'claude').click();
      await act(page, 'h-go', 'claude').waitFor({ state: 'visible' });
      assert.equal(count(api, isPlan('claude')), 2, 'reopening asks for a fresh plan');
      const stop = hold(api, isStop('claude'));
      await act(page, 'h-go', 'claude').click();
      await logged(api, isStop('claude'), 1, 'the confirming stop');
      assert.deepEqual(api.log.find(isStop('claude')).body, { confirmed_processes: [{ pid: 4242, birth: BIRTH }] }, 'the stop confirms exactly the planned incarnations');
      await row(page, 'claude').locator('.upd-mut', { hasText: await T(page, 'js.updates.stopping') }).waitFor();
      assert.equal(await page.locator('#upop .upd-bar').count(), 1, 'stopping shows progress');
      assert.equal(count(api, isUpdate('claude')), 0, 'nothing updates before the stop answers');
      const update = hold(api, isUpdate('claude'));
      stop.release(F.ok({ stopped: 2 }));
      await logged(api, isUpdate('claude'), 1, 'the update after the stop');
      assert.deepEqual(api.log.find(isUpdate('claude')).body, {});
      await row(page, 'claude').locator('.upd-mut', { hasText: await T(page, 'js.updates.updating') }).waitFor();
      assert.equal(await page.locator('#upop .upd-bar').count(), 1, 'updating shows progress');
      const updated = { ...payload.harnesses[0], current: '2.1.7', current_raw: '2.1.7 (Claude Code)', update_available: false, sessions: [] };
      payload = withHarness(payload, 'claude', updated);
      update.release(F.ok({ harness: updated }));
      await waitUntil('the updated claude row turns slim', async () => (await row(page, 'claude').evaluate(e => e.classList.contains('slim')).catch(() => false)));
      await waitUntil('the header count drops to one', async () => (await page.locator('#upcnt').textContent()) === '1');
      await logged(api, e => e.method === 'GET', 3, 'the rescan after the update');

      // No external processes: an explicit empty confirmation. A lock after
      // the stop renders inline and retries only through a fresh plan.
      api.respond = (prev => entry => {
        if (isPlan('codex')(entry)) return F.ok({ sessions: [], external_processes: [] });
        if (isStop('codex')(entry)) return F.ok({ stopped: 0 });
        if (isUpdate('codex')(entry)) return F.fail(409, 'binary_locked', { binary_path: CLAUDE_EXE, pids: [77] });
        return prev(entry);
      })(api.respond);
      await act(page, 'h-plan', 'codex').click();
      await act(page, 'h-go', 'codex').waitFor({ state: 'visible' });
      assert.equal(await page.locator('#upop .upd-plan .upd-sub').textContent(), await T(page, 'js.updates.plan.none'));
      await act(page, 'h-go', 'codex').click();
      const warn = page.locator('#upop .upd-sub.upd-warn');
      await warn.waitFor({ state: 'visible' });
      assert.deepEqual(api.log.find(isStop('codex')).body, { confirmed_processes: [] }, 'an empty plan confirms an explicit empty list');
      assert.equal(await warn.textContent(), await T(page, 'js.updates.locked'));
      assert.equal(await act(page, 'h-plan', 'codex').textContent(), await T(page, 'js.updates.retry'));
      // Causal barrier: a later refresh is answered, yet nothing retried.
      await page.locator('#upop .upd-hd [data-a="check"]').click();
      await logged(api, isCheck, 2, 'the second refresh');
      await page.waitForFunction(() => !document.querySelector('#upop .upd-hd [data-a="check"]').disabled);
      assert.equal(count(api, isUpdate('codex')), 1, 'a lock never retries on its own');
      assert.equal(count(api, isStop('codex')), 1);
      assert.equal(await warn.textContent(), await T(page, 'js.updates.locked'), 'the failure stays until the user acts');
      await act(page, 'h-plan', 'codex').click();
      await act(page, 'h-go', 'codex').waitFor({ state: 'visible' });
      assert.equal(count(api, isPlan('codex')), 2, 'retry opens a fresh dry-run plan');
      assert.equal(count(api, isUpdate('codex')), 1, 'retry does not update directly');

      // update_failed with output, then a timeout, then a lock on the stop.
      const OUTPUT = 'npm ERR! code EACCES\nnpm ERR! path C:\\Users\\dev\\AppData\\Roaming\\npm';
      api.respond = (prev => entry => (isUpdate('codex')(entry)
        ? F.fail(500, 'update_failed', { output: OUTPUT, output_truncated: false, exit_code: 243, timed_out: false })
        : prev(entry)))(api.respond);
      await act(page, 'h-go', 'codex').click();
      await page.locator('#upop details.upd-out').waitFor({ state: 'visible' });
      assert.equal(await warn.textContent(), await T(page, 'js.updates.failed_code', '243'));
      assert.equal(await page.locator('#upop details.upd-out pre').textContent(), OUTPUT);
      await act(page, 'h-plan', 'codex').click();
      await act(page, 'h-go', 'codex').waitFor({ state: 'visible' });
      api.respond = (prev => entry => (isUpdate('codex')(entry)
        ? F.fail(500, 'update_failed', { output: '', output_truncated: false, exit_code: -1, timed_out: true })
        : prev(entry)))(api.respond);
      await act(page, 'h-go', 'codex').click();
      await waitUntil('the timeout failure', async () => (await warn.textContent().catch(() => '')) === await T(page, 'js.updates.timeout'));
      await act(page, 'h-plan', 'codex').click();
      await act(page, 'h-go', 'codex').waitFor({ state: 'visible' });
      const updatesBefore = count(api, isUpdate('codex'));
      api.respond = (prev => entry => (isStop('codex')(entry)
        ? F.fail(409, 'binary_locked', { binary_path: CLAUDE_EXE, pids: [77, 78] })
        : prev(entry)))(api.respond);
      await act(page, 'h-go', 'codex').click();
      await waitUntil('the stop lock failure', async () => (await warn.textContent().catch(() => '')) === await T(page, 'js.updates.locked'));
      assert.equal(count(api, isUpdate('codex')), updatesBefore, 'a locked stop never runs the update');
      // A busy harness answers the dry run softly.
      api.respond = (prev => entry => (isPlan('codex')(entry) ? F.fail(409, 'harness_busy', { operation: 'update' }) : prev(entry)))(api.respond);
      await act(page, 'h-plan', 'codex').click();
      await waitUntil('the busy notice', async () => (await warn.textContent().catch(() => '')) === await T(page, 'js.updates.busy'));
      assert.equal(await act(page, 'h-go', 'codex').count(), 0);

      // Outside click closes the popover.
      await page.locator('body').click({ position: { x: 900, y: 300 } });
      await page.locator('#upop').waitFor({ state: 'hidden' });
      assert.equal(await page.locator('#upbtn').getAttribute('aria-expanded'), 'false');
      await close();
    }

    // Manual paths on Windows: a channel without one-click update stops only
    // (no update request) and then shows the command; a server-side
    // manual_update_required shows the command to copy.
    {
      const CMD = 'npm i -g @openai/codex@latest';
      let payload = F.samplePayload(Date.now(), 'windows');
      payload = withHarness(payload, 'codex', { channel: 'unknown', can_auto_update: false, cmd: CMD });
      payload = withHarness(payload, 'agy', { latest: '1.9.0', update_available: true, channel: 'unknown', can_auto_update: false, cmd: '' });
      const { page, api, close } = await openPage(browser, { scheme: 'light', payload: () => payload, clipboard: true });
      await waitUntil('the header count of three', async () => (await page.locator('#upcnt').textContent()) === '3');
      await openUpdates(page);
      assert.equal(await act(page, 'h-plan', 'codex').textContent(), await T(page, 'js.updates.stop_only'));
      const card = await harnessCard(page);
      assert.equal(await card.locator('.upd-cmd').first().textContent(), CMD);
      assert.equal(await act(page, 'h-plan', 'agy').textContent(), await T(page, 'js.updates.stop_only'));
      assert.ok((await card.locator('.upd-sub').allTextContents()).includes(await T(page, 'js.updates.manual.unknown')), 'an unknown channel guides a manual update');
      api.respond = (prev => entry => {
        if (isPlan('codex')(entry)) return F.ok({ sessions: payload.harnesses[1].sessions, external_processes: [] });
        if (isStop('codex')(entry)) return F.ok({ stopped: 1 });
        return prev(entry);
      })(api.respond);
      await act(page, 'h-plan', 'codex').click();
      await act(page, 'h-go', 'codex').waitFor({ state: 'visible' });
      assert.equal(await page.locator('#upop .upd-plan .upd-q').textContent(), await T(page, 'js.updates.plan.q_manual'));
      assert.equal(await act(page, 'h-go', 'codex').textContent(), await T(page, 'js.updates.stop_only'));
      await act(page, 'h-go', 'codex').click();
      await card.locator('.upd-sub', { hasText: await T(page, 'js.updates.stopped') }).waitFor();
      assert.equal(count(api, isUpdate('codex')), 0, 'a manual channel never requests an update');
      assert.equal(await act(page, 'h-copy', 'codex').textContent(), await T(page, 'js.updates.copy'));

      api.respond = (prev => entry => {
        if (isPlan('claude')(entry)) return F.ok({ sessions: [], external_processes: [] });
        if (isStop('claude')(entry)) return F.ok({ stopped: 0 });
        if (isUpdate('claude')(entry)) return F.fail(409, 'manual_update_required', { channel: 'npm', cmd: payload.harnesses[0].cmd });
        return prev(entry);
      })(api.respond);
      await act(page, 'h-plan', 'claude').click();
      await act(page, 'h-go', 'claude').click();
      const copy = act(page, 'h-copy', 'claude');
      await copy.waitFor({ state: 'visible' });
      assert.ok((await card.locator('.upd-sub.upd-warn').allTextContents()).includes(await T(page, 'js.updates.manual')));
      assert.ok((await card.locator('.upd-cmd').allTextContents()).includes(payload.harnesses[0].cmd));
      await copy.click();
      await waitUntil('the copied label', async () => (await copy.textContent()) === await T(page, 'js.updates.copied'));
      assert.equal(await page.evaluate(() => navigator.clipboard.readText()), payload.harnesses[0].cmd);
      await waitUntil('the copy label returns', async () => (await copy.textContent()) === await T(page, 'js.updates.copy'));
      assert.equal(count(api, isUpdate('claude')), 1, 'a manual answer never retries');
      await close();
    }

    // macOS: copyable commands, never a stop or an update.
    {
      let payload = F.samplePayload(Date.now(), 'darwin');
      payload = withHarness(payload, 'agy', { latest: '', remote_check: 'unsupported' });
      const { page, api, close } = await openPage(browser, { width: 420, scheme: 'light', payload: () => payload, clipboard: true });
      await waitUntil('the header count of two', async () => (await page.locator('#upcnt').textContent()) === '2');
      await openUpdates(page);
      assert.equal(await page.locator('#upop [data-a="h-plan"]').count(), 0, 'macOS has no stop-and-update');
      const card = await harnessCard(page);
      assert.deepEqual(await card.locator('.upd-cmd').allTextContents(), [payload.harnesses[0].cmd, payload.harnesses[1].cmd]);
      assert.equal(await row(page, 'agy').locator('.upd-mut').textContent(), await T(page, 'js.updates.remote.unsupported'));
      const copy = act(page, 'h-copy', 'codex');
      assert.equal(await copy.textContent(), await T(page, 'js.updates.copy'));
      await copy.click();
      await waitUntil('the copied label', async () => (await copy.textContent()) === await T(page, 'js.updates.copied'));
      assert.equal(await page.evaluate(() => navigator.clipboard.readText()), payload.harnesses[1].cmd);
      assert.equal(await act(page, 'h-copy', 'claude').textContent(), await T(page, 'js.updates.copy'), 'only the clicked row reads copied');
      await waitUntil('the copy label returns', async () => (await copy.textContent()) === await T(page, 'js.updates.copy'));
      assert.equal(api.log.filter(e => e.path.startsWith('/api/harness/')).length, 0, 'macOS never calls the harness routes');
      await close();
    }

    // Partial errors, refresh, and a plan made stale by a rescan.
    {
      let payload = F.samplePayload(Date.now(), 'windows');
      payload = { ...withHarness(payload, 'codex', { latest: '', update_available: false, remote_check: 'error' }), check_error: 'remote check failed' };
      const { page, api, close } = await openPage(browser, { payload: () => payload });
      await waitUntil('the header count of one', async () => (await page.locator('#upcnt').textContent()) === '1');
      await openUpdates(page);
      const notice = page.locator('#upop .upd-notice');
      await notice.waitFor({ state: 'visible' });
      assert.equal(await notice.evaluate(e => e.firstChild.textContent), await T(page, 'js.updates.partial'));
      assert.equal(await row(page, 'codex').locator('.upd-mut').textContent(), await T(page, 'js.updates.remote.error'));
      const check = hold(api, isCheck);
      await notice.locator('[data-a="check"]').click();
      await logged(api, isCheck, 1, 'the recheck');
      assert.equal(await page.locator('#upop .upd-hd [data-a="check"]').isDisabled(), true, 'the refresh waits while checking');
      assert.equal(await page.locator('#upop .upd-hd .spin').count(), 1);
      assert.equal(await page.locator('#upop .upd-chk').textContent(), await T(page, 'js.updates.checking'));
      payload = { ...F.samplePayload(Date.now(), 'windows'), checked_at: Date.now() };
      check.release(F.ok(payload));
      await notice.waitFor({ state: 'detached' });
      await waitUntil('the fresh check label', async () => (await page.locator('#upop .upd-chk').textContent()) === await T(page, 'js.updates.checked.now'));
      await waitUntil('the header count of two', async () => (await page.locator('#upcnt').textContent()) === '2');

      api.respond = (prev => entry => (isPlan('claude')(entry) ? F.ok({ sessions: [], external_processes: [] }) : prev(entry)))(api.respond);
      await act(page, 'h-plan', 'claude').click();
      await act(page, 'h-go', 'claude').waitFor({ state: 'visible' });
      payload = withHarness(payload, 'claude', { latest: '2.1.8' });
      await page.locator('#upop .upd-hd [data-a="check"]').click();
      await page.locator('#upop .upd-sub.upd-warn', { hasText: await T(page, 'js.updates.plan.stale') }).waitFor();
      assert.equal(await act(page, 'h-go', 'claude').count(), 0, 'a rescan that moves the target discards the plan');
      assert.equal(api.mutations().length, 0);
      await close();
    }

    // A failed load renders softly and recovers on recheck; a disabled
    // remote check reads as such without a partial notice.
    {
      let mode = 'down';
      const disabled = () => {
        const p = { ...F.samplePayload(Date.now(), 'windows'), remote_check_enabled: false, check_error: 'ignored while disabled' };
        return { ...p, harnesses: p.harnesses.map(h => ({ ...h, latest: '', update_available: false, remote_check: 'disabled' })) };
      };
      const { page, api, close } = await openPage(browser, {
        scheme: 'light',
        payload: () => (mode === 'up' ? F.samplePayload(Date.now(), 'windows') : disabled()),
        respond: prev => entry => (mode === 'down' && entry.method === 'GET' ? F.fail(500, 'internal_error') : prev(entry)),
      });
      await openUpdates(page);
      const notice = page.locator('#upop .upd-notice');
      await notice.waitFor({ state: 'visible' });
      assert.equal(await notice.evaluate(e => e.firstChild.textContent), await T(page, 'js.updates.unavailable'));
      assert.equal(await (await harnessCard(page)).locator('.upd-sub').textContent(), await T(page, 'js.updates.unavailable'));
      assert.equal(await page.locator('#upcnt').evaluate(e => e.hidden), true, 'no count without a payload');
      for (const name of ['aria-label', 'title']) assert.equal(await page.locator('#upbtn').getAttribute(name), await T(page, 'js.updates.title'), name);
      mode = 'up';
      await notice.locator('[data-a="check"]').click();
      await notice.waitFor({ state: 'detached' });
      await act(page, 'h-plan', 'claude').waitFor({ state: 'visible' });
      await waitUntil('the recovered count', async () => (await page.locator('#upcnt').textContent()) === '2');
      mode = 'disabled';
      await page.locator('#upop .upd-hd [data-a="check"]').click();
      await row(page, 'claude').locator('.upd-mut', { hasText: await T(page, 'js.updates.remote.disabled') }).waitFor();
      assert.equal(await page.locator('#upop .upd-notice').count(), 0, 'a disabled remote check raises no partial notice');
      assert.equal(await page.locator('#upcnt').evaluate(e => e.hidden), true);
      assert.equal(api.mutations().length, 0);
      await close();
    }

    assert.deepEqual(errors, []);
    console.log('updates popover browser acceptance ok');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exit(1); });
