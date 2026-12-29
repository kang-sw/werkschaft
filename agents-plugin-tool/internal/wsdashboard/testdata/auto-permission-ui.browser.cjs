// Run by TestAutoPermissionUIBrowser against an isolated page fixture.
// argv: <base> <failure shots dir|"">
// Only /support/choices and the viewed session's /agents routes are
// answered here; the daemon renders its own hosted session page and stream.
// The fixture's ring holds one permission_denied entry for livesession.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const path = require('node:path');
const [base, shots] = process.argv.slice(2);

const LEVELS = ['read-only', 'workdir-write', 'full'];
const MODES = ['auto', 'default', 'acceptEdits', 'plan', 'dontAsk', 'bypassPermissions'];
// caps false leaves approval_capabilities out, as an older daemon does.
function choices(caps) {
  const auto = ok => caps ? { approval_capabilities: { native_classification: ok } } : {};
  return { harnesses: [
    { harness: 'claude', lead: true, available: true, models: [{ id: 'opus-4.7' }], efforts: ['low', 'high'], permission_modes: MODES, permission_levels: LEVELS, ...auto(true) },
    { harness: 'werk', lead: true, available: true, model_providers: ['openrouter'], models: [{ id: 'vendor/fixture' }], efforts: ['low', 'high'], permission_modes: [], permission_levels: LEVELS, ...auto(false) }
  ], last: {} };
}
const lead = extra => ({ id: 'livesession', lead: true, backend: 'claude', can_control: true, status: 'idle', process: true, model: 'opus-4.7', effort: 'high', held: 0, page: '/s/livesession', created_at: '2026-12-09T00:00:00Z', ...extra });
const LEGACY_AUTO = lead({ permission_mode: 'auto', active_mode: 'auto', permission_level: 'workdir-write', permission_source: 'legacy-derived', permission_enforcement: 'advisory', approval_strategy_effective: 'native_auto' });
const MANUAL = lead({ permission_mode: 'default', permission_level: 'workdir-write', permission_source: 'explicit', permission_enforcement: 'advisory', approval_strategy: 'manual' });
const SAVED = { harness: 'claude', harnesses: { claude: { model: 'opus-4.7', effort: 'high', iso: 'default' } } };

(async () => {
  const browser = await chromium.launch({ headless: true });
  const failures = [];
  try {
    for (const [theme, width] of [['dark', 1440], ['light', 420]]) {
      const S = { choices: choices(true), state: LEGACY_AUTO, posts: [], answer: () => ({ status: 404, body: 'not found' }) };
      const context = await browser.newContext({ viewport: { width, height: 900 }, colorScheme: theme, locale: 'en-US', serviceWorkers: 'block' });
      await context.addInitScript(saved => {
        try { localStorage.setItem('ws.dashboard.newSession', JSON.stringify(saved)); } catch (_) {}
      }, SAVED);
      await context.route('**/*', async route => {
        const req = route.request(), url = new URL(req.url());
        if (url.origin !== base) return route.abort();
        if (url.pathname === '/rail/usage') return route.fulfill({ json: { entries: [], warnPercent: 80, critPercent: 95 } });
        if (url.pathname === '/support/choices') return route.fulfill({ json: S.choices, headers: { 'Cache-Control': 'no-store' } });
        if (url.pathname.startsWith('/agents/') || url.pathname === '/agents') {
          if (req.method() === 'GET' && url.pathname === '/agents/livesession') return route.fulfill({ json: S.state });
          if (req.method() === 'POST') {
            const body = req.postDataJSON();
            S.posts.push({ path: url.pathname, body });
            const a = S.answer(url.pathname, body);
            return a.json ? route.fulfill({ status: a.status, json: a.json }) : route.fulfill({ status: a.status, body: a.body });
          }
          return route.fulfill({ status: 404, body: 'not found' });
        }
        return route.continue();
      });
      const page = await context.newPage();
      applyDefaultTimeouts(page);
      const errors = [];
      page.on('pageerror', e => { if (!/serviceWorker/.test(e.message)) errors.push(e.stack || e.message); });
      const frame = () => page.frameLocator('.sframe.on');
      async function load(state, ch) {
        S.state = state; S.choices = ch || choices(true); S.posts = [];
        S.answer = () => ({ status: 404, body: 'not found' });
        await page.goto(base + '/s/livesession');
        await frame().locator('#grid').waitFor();
        await frame().locator('html[data-hosted]').waitFor({ state: 'attached' });
        await frame().locator('#sse:not(.off)').waitFor({ state: 'attached' });
      }
      async function railOpen() {
        if (await page.locator('#railbtn').isVisible() && !await page.locator('html').evaluate(el => el.classList.contains('rail-open'))) {
          await page.locator('#railbtn').click();
          await page.waitForFunction(() => document.documentElement.classList.contains('rail-open'));
        }
      }
      async function create() {
        await railOpen();
        const btn = page.locator('#rail .rnew').first();
        await btn.waitFor();
        const bar = btn.locator('xpath=ancestor::div[@class="wsbar"]');
        if (await bar.count()) await bar.hover();
        await btn.click();
        const pop = page.locator('.rpop:not([hidden])').filter({ has: page.locator('.pmsec') });
        await pop.waitFor();
        await pop.locator('.pmseg [data-level]').first().waitFor({ state: 'attached' });
        await pop.locator('.spseg [data-harness="claude"]:not([disabled])').waitFor();
        return pop;
      }
      async function menu() {
        await railOpen();
        const row = page.locator('.rail .rs[data-rid="livesession"] .rl');
        await row.waitFor();
        await row.click({ button: 'right' });
        // The session menu opens the permission dialog. A rail reconnect
        // invalidates its catalog, so wait for a settled stream first.
        const item = page.locator('.rmenu .lmenu-open-model');
        await item.waitFor();
        await page.waitForFunction(() => {
          const stream = window.WsStreamState();
          return stream.connected && stream.live && !stream.retryPending;
        });
        await item.click();
        const pop = page.locator('.rpop.lmenu-solo:has(.pmstate)');
        await pop.waitFor();
        await pop.locator('.pmchg:not([hidden]) .lmenu-sel:enabled').waitFor();
        await pop.locator('.lmenu-dd .pmseg [data-level]').first().waitFor({ state: 'attached' });
        await pop.locator('.pmstate:not([hidden])').waitFor({ state: 'attached' });
        return pop;
      }
      async function closePop() {
        await page.keyboard.press('Escape');
        // Returning focus to the rail may show a separate .rpop tooltip.
        await page.locator('.rpop:visible:has(.pmsec, .pmstate)').first().waitFor({ state: 'hidden' });
      }
      const checked = pop => pop.locator('.pmseg button[aria-checked="true"]').getAttribute('data-level');
      const step = async (label, fn) => {
        try { await fn(); } catch (e) { const m = `${theme}/${width} ${label}: ${e.message.split('\n').slice(0, 6).join(' | ')}`; failures.push(m); console.error(m);
          if (shots) await page.screenshot({ path: path.join(shots, `${label.replace(/\W+/g, '-')}-${theme}-${width}.png`) }).catch(() => {}); }
      };

      // A new Claude lead starts on Auto and asks for workdir-write under
      // the native classifier; the help says permissions.allow still applies.
      await step('create auto', async () => {
        await load(MANUAL);
        S.answer = () => ({ status: 500, body: 'fixture: no runner' });
        const pop = await create();
        assert.equal(await checked(pop), 'auto');
        assert.match(await pop.locator('.pmseg [data-level="auto"]').textContent(), /Auto/);
        assert.match(await pop.textContent(), /permissions\.allow/);
        await pop.locator('.ns-cta.go').click();
        await waitUntil('create auto POST recorded', () => S.posts.length > 0);
        await pop.locator('.spnote.err:not([hidden])').waitFor();
        assert.deepEqual(S.posts.map(p => [p.path, p.body.permission_level, p.body.approval_strategy]),
          [['/agents/leads/permission', 'workdir-write', 'native_auto']]);
        await closePop();
      });

      // A harness without the native classifier shows Auto disabled with the
      // reason; picking a plain level on Claude opts out of Auto.
      await step('create unsupported and opt-out', async () => {
        await load(MANUAL);
        S.answer = () => ({ status: 500, body: 'fixture: no runner' });
        const pop = await create();
        await pop.locator('.spseg [data-harness="werk"]').click();
        await pop.locator('.spseg [data-harness="werk"][aria-checked="true"]').waitFor();
        const auto = pop.locator('.pmseg [data-level="auto"]');
        await auto.waitFor({ state: 'attached' });
        await pop.locator('.pmseg [data-level="auto"]:disabled').waitFor({ state: 'attached' });
        assert.equal(await auto.isDisabled(), true);
        assert.match(await auto.getAttribute('title'), /unavailable/i);
        assert.notEqual(await checked(pop), 'auto');
        await pop.locator('.spseg [data-harness="claude"]').click();
        await pop.locator('.spseg [data-harness="claude"][aria-checked="true"]').waitFor();
        await pop.locator('.pmseg [data-level="workdir-write"]:not([disabled])').click();
        await pop.locator('.pmseg [data-level="workdir-write"][aria-checked="true"]').waitFor();
        assert.equal(await checked(pop), 'workdir-write');
        await pop.locator('.ns-cta.go').click();
        await waitUntil('opt-out POST recorded', () => S.posts.length > 0);
        await pop.locator('.spnote.err:not([hidden])').waitFor();
        assert.deepEqual(S.posts.map(p => [p.path, p.body.permission_level, 'approval_strategy' in p.body]),
          [['/agents/leads/permission', 'workdir-write', false]]);
        await closePop();
      });

      // An older daemon advertises no approval capabilities: no Auto at all.
      await step('old daemon', async () => {
        await load(MANUAL, choices(false));
        const pop = await create();
        assert.equal(await pop.locator('.pmseg [data-level="auto"]').count(), 0);
        await closePop();
      });

      // A legacy auto-mode lead reads as Auto in its menu; workdir-write
      // opts out with a plain level change.
      await step('menu legacy auto', async () => {
        await load(LEGACY_AUTO);
        S.answer = () => ({ status: 200, json: MANUAL });
        const pop = await menu();
        assert.match(await pop.locator('.lmenu-sel').textContent(), /Auto/);
        await pop.locator('.lmenu-sel').click();
        await pop.locator('.lmenu-dd:not([hidden])').waitFor();
        assert.equal(await pop.locator('.lmenu-dd .pmseg [data-level="auto"]').getAttribute('aria-checked'), 'true');
        await pop.locator('.lmenu-dd .pmseg [data-level="workdir-write"]').click();
        await waitUntil('menu opt-out POST recorded', () => S.posts.length > 0);
        await page.waitForFunction(() => document.querySelector('.rpop.lmenu-solo:not([hidden]) .lmenu-dd .pmseg [data-level="workdir-write"]')?.getAttribute('aria-checked') === 'true');
        assert.deepEqual(S.posts.map(p => [p.path, p.body]),
          [['/agents/livesession/settings/permission', { permission_level: 'workdir-write' }]]);
        await closePop();
      });

      // The classifier's refusal is a note in the conversation: tool,
      // command, reason, child, guidance, and nothing to answer.
      await step('denial notice', async () => {
        await load(MANUAL);
        const row = frame().locator('.d-pdeny[data-permission-denied="1"]');
        await row.waitFor();
        const text = await row.textContent();
        for (const want of ['Bash', 'rm -rf build/cache', 'Deletes files outside the task', 'cleanup worker']) assert.ok(text.includes(want), 'notice shows ' + want);
        assert.equal(await row.getAttribute('data-child'), 'child-7');
        assert.equal(await row.locator('button').count(), 0, 'a refusal has no Allow or Deny');
        assert.equal(await frame().locator('#apbox .apcard').count(), 0, 'a refusal opens no approval card');
        assert.equal(await page.locator('dialog[open]').count(), 0, 'a refusal opens no modal');
      });

      // A folded child escalation counts down, answers with its nonce, and
      // settles on a late answer with no live button left.
      await step('folded card', async () => {
        const fold = { id: 'fold-1', tool: 'Bash', input: { command: 'git push origin HEAD' }, started_at: Date.now(), escalation_kind: 'pending_operation',
          source_conv_id: 'child-7', source_label: 'cleanup worker', decision_reason_type: 'classifier', decision_reason: 'Pushes to a remote', nonce: 'n-fold-1', deadline_at: Date.now() + 90000 };
        await load(lead({ ...MANUAL, approvals: [fold] }));
        S.answer = () => ({ status: 409, body: 'already settled' });
        const card = frame().locator('#apbox .apcard[data-fold="1"]');
        await card.waitFor();
        assert.match(await card.locator('.d-apfrom').textContent(), /cleanup worker/);
        assert.match(await card.locator('.d-apwhy').textContent(), /Pushes to a remote/);
        assert.ok((await card.locator('.d-apone').textContent()).length > 0);
        const clock = card.locator('.d-apclock');
        assert.match(await clock.textContent(), /^1:[23]\d$/);
        assert.equal(await clock.evaluate(el => getComputedStyle(el).fontVariantNumeric), 'tabular-nums');
        await card.locator('button', { hasText: /^Allow/ }).click();
        await frame().locator('#apbox .apcard[data-settled="1"]').waitFor();
        assert.deepEqual(S.posts.map(p => [p.path, p.body.behavior, p.body.nonce]), [['/agents/livesession/approvals/fold-1', 'allow', 'n-fold-1']]);
        assert.equal(await card.locator('.d-apstate').isVisible(), true);
        for (const b of await card.locator('button').all()) assert.equal(await b.isDisabled(), true, 'a settled card keeps no live button');
      });

      // A card whose deadline passes disables itself without an answer.
      await step('expiry', async () => {
        const near = { id: 'fold-2', tool: 'Bash', input: { command: 'make deploy' }, started_at: Date.now(), escalation_kind: 'pending_operation',
          source_conv_id: 'child-8', nonce: 'n-fold-2', deadline_at: Date.now() + 2500 };
        await load(lead({ ...MANUAL, approvals: [near] }));
        const card = frame().locator('#apbox .apcard[data-fold="1"]');
        await card.waitFor();
        await frame().locator('#apbox .apcard[data-settled="1"]').waitFor();
        assert.equal(await card.locator('.d-apclock').textContent(), '0:00');
        for (const b of await card.locator('button').all()) assert.equal(await b.isDisabled(), true);
        assert.equal(S.posts.length, 0, 'expiry sends nothing');
      });

      if (errors.length) { const m = `${theme}/${width} page errors: ${errors.join(' | ')}`; failures.push(m); console.error(m); }
      await context.close();
    }
  } finally {
    await browser.close();
  }
  if (failures.length) {
    console.error(failures.length + ' failure(s)');
    process.exit(1);
  }
  console.log('auto permission UI ok');
})().catch(e => { console.error(e); process.exit(1); });
