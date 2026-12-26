// Run by TestDesktopUpdateBrowser against a disposable fixture daemon: the
// Desktop Shell part of the unified Updates popover (#upbtn -> #upop). A
// browser tab (no werkschaftDesktop) has no Desktop card, no Settings
// pointer, and no toast; a page with a stub of the shell's preload bridge
// shows the Desktop card (stable primary row, quiet one-shot canary link,
// Back to stable while a canary runs), the bottom-right toasts, and calls
// back into the bridge only from the click that asked for it. An older
// shell's bridge shows no canary or stable-return control. Every update
// route is answered by a fake (updates-browser-fakes.cjs); nothing reaches
// the network or a real updater. Copy is compared with the page's own wsT
// table entries, never pinned. With SHOTS set it writes the review
// screenshots there (CANARY_SHOTS: the channel captures; TAURI_SHOTS: the
// Tauri bridge captures).
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const F = require('./updates-browser-fakes.cjs');
const [base] = process.argv.slice(2);
const shots = process.env.SHOTS || '';
const tauriShots = process.env.TAURI_SHOTS || '';
const CANARY_SHOTS = process.env.CANARY_SHOTS || '';
const tauriBridge = fs.readFileSync(path.resolve(__dirname, 'tauri-0.54/update-bridge.js'), 'utf8');

const errors = [];
const T = (page, key, ...args) => page.evaluate(([k, a]) => window.wsT(k, ...a), [key, args]);
const calls = page => page.evaluate(() => window.__calls.slice());
const emit = (page, s) => page.evaluate(s => window.__emit(s), s);
const NONE = { phase: 'none', version: null, skipped: false };

async function openPage(browser, { width = 1800, height = 1000, locale = 'ko-KR', scheme = 'light', bridge = '', running, init } = {}) {
  const context = await browser.newContext({ viewport: { width, height }, locale, colorScheme: scheme });
  // The dashboard theme follows its own preference cookie, not the emulated
  // color scheme.
  await context.addCookies([{ name: 'ws_dashboard_theme', value: scheme, url: base }]);
  applyDefaultTimeouts(context);
  const api = await F.fakeUpdatesApi(context, () => F.quietPayload(Date.now()));
  const page = await context.newPage();
  F.watchErrors(page, errors);
  await page.addInitScript(F.toastSpy);
  if (bridge === 'older') await page.addInitScript(F.olderBridge);
  if (bridge === 'current') await page.addInitScript(F.currentBridge, running);
  if (init) await page.addInitScript(init);
  await page.goto(base + '/');
  await page.waitForFunction(() => window.wsUpdatesPopoverMounted === true && typeof window.wsT === 'function');
  if (bridge) await page.waitForFunction(() => window.__calls.includes('subscribe'));
  if (bridge === 'current') await page.waitForFunction(() => window.__calls.includes('channel'));
  return { page, api, close: () => context.close() };
}

async function openUpdates(page) {
  if (await page.locator('#upop').evaluate(e => e.hidden)) await page.locator('#upbtn').click();
  await page.locator('#upop[data-placed]').waitFor({ state: 'visible' });
}

async function deskCard(page) {
  const label = await T(page, 'js.updates.desktop');
  return page.locator('#upop section.upd-card').filter({ has: page.locator('h4', { hasText: label }) });
}

// The quiet links (canary, Back to stable) stay inside the Desktop card and
// the popover, no row of the card overflows, and no name or version is cut.
async function assertInside(page, label) {
  const desk = await deskCard(page);
  const card = await desk.boundingBox();
  const pop = await page.locator('#upop').boundingBox();
  const vw = page.viewportSize().width;
  for (const sel of ['[data-a="c-open"]', '[data-a="d-stable"]']) {
    const el = desk.locator(sel);
    if (!await el.count()) continue;
    const b = await el.boundingBox();
    assert.ok(b.x >= card.x - 0.5 && b.x + b.width <= card.x + card.width + 0.5, `${label}: ${sel} stays inside the card`);
    assert.ok(b.y >= card.y - 0.5 && b.y + b.height <= card.y + card.height + 0.5, `${label}: ${sel} stays inside the card vertically`);
  }
  assert.ok(pop.x >= 0 && pop.x + pop.width <= vw, `${label}: the popover fits the viewport`);
  const overflow = await desk.evaluate(card => Math.max(0, ...[...card.querySelectorAll('.upd-row, .upd-under')].map(e => e.scrollWidth - e.clientWidth)));
  assert.ok(overflow <= 0, `${label}: no Desktop card row overflows (${overflow}px)`);
  const clipped = await desk.evaluate(card => [...card.querySelectorAll('.upd-nm, .upd-vs')].filter(n => n.scrollWidth > n.clientWidth).map(n => n.textContent));
  assert.deepEqual(clipped, [], `${label}: no Desktop name or version is clipped`);
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    // A browser tab: no Desktop card, no Settings pointer, no toast. The
    // harness section still shows for a local viewer.
    {
      const { page, api, close } = await openPage(browser, { scheme: 'light', locale: 'en-US' });
      await page.locator('#gear').click();
      await page.locator('#gmenu').waitFor({ state: 'visible' });
      assert.equal(await page.locator('#gmenu .up-gnote').count(), 0, 'a browser tab has no Settings pointer');
      assert.equal(await page.locator('#dupd-check, #dupd-canary, #dupd-stable, #dupd-restart, .dupd-row').count(), 0, 'Settings has no update rows');
      if (shots) await page.screenshot({ path: path.join(shots, 'settings-browser-tab-light.png') });
      await page.keyboard.press('Escape');
      await openUpdates(page);
      assert.equal(await (await deskCard(page)).count(), 0, 'a browser tab has no Desktop card');
      assert.equal(await page.locator('#upop [data-a^="d-"], #upop [data-a^="c-"]').count(), 0, 'a browser tab has no Desktop controls');
      assert.equal(await page.locator('#upop .upd-card').count(), 1, 'only the harness card shows');
      assert.equal(await page.locator('.wstoast').count(), 0, 'a browser tab has no update toast');
      assert.equal(api.mutations().length, 0);
      if (shots) await page.screenshot({ path: path.join(shots, 'updates-browser-tab-light.png') });
      await close();
    }

    // An older shell: the Desktop card has the stable row only; the popover
    // is the sole status listener; toasts behave as before.
    for (const [scheme, locale] of [['dark', 'ko-KR'], ['light', 'ko-KR'], ['dark', 'en-US']]) {
      const { page, api, close } = await openPage(browser, { scheme, locale, bridge: 'older' });
      const shot = async name => { if (shots && locale === 'ko-KR') await page.screenshot({ path: path.join(shots, name) }); };
      await page.evaluate(() => {
        window.dispatchEvent(new Event('werkschaft-update-ready'));
        window.dispatchEvent(new Event('werkschaft-update-ready'));
      });
      assert.equal((await calls(page)).filter(c => c === 'subscribe').length, 1, 'repeated readiness subscribes once');

      // Settings keeps one quiet pointer and no update rows.
      await page.locator('#gear').click();
      await page.locator('#gmenu').waitFor({ state: 'visible' });
      assert.equal(await page.locator('#gmenu .up-gnote').count(), 1, 'Settings shows one pointer note');
      assert.equal(await page.locator('#gmenu .up-gnote').textContent(), await T(page, 'js.updates.gmenu.note'));
      assert.equal(await page.locator('#dupd-check, #dupd-canary, #dupd-stable, #dupd-restart, .dupd-row').count(), 0, 'Settings has no update rows');
      await shot(`settings-pointer-${scheme}.png`);

      // Opening Updates closes Settings; opening Settings closes Updates.
      await page.locator('#upbtn').click();
      await page.locator('#upop[data-placed]').waitFor({ state: 'visible' });
      await page.locator('#gmenu').waitFor({ state: 'hidden' });
      assert.equal(await page.locator('#upbtn').getAttribute('aria-expanded'), 'true');
      await page.locator('#gear').click();
      await page.locator('#gmenu').waitFor({ state: 'visible' });
      await page.locator('#upop').waitFor({ state: 'hidden' });
      assert.equal(await page.locator('#upbtn').getAttribute('aria-expanded'), 'false');
      await page.keyboard.press('Escape');
      await page.locator('#gmenu').waitFor({ state: 'hidden' });

      await openUpdates(page);
      const desk = await deskCard(page);
      await desk.waitFor({ state: 'visible' });
      assert.equal(await desk.locator('[data-a="c-open"], [data-a="d-stable"]').count(), 0, 'an older shell has no canary or stable-return control');
      assert.equal(await desk.locator('[data-a="d-restart"]').count(), 0, 'no restart before an update is ready');
      // Unchecked: the row's own check button calls the bridge and nothing else.
      await desk.locator('[data-a="d-check"]').click();
      assert.equal((await calls(page)).at(-1), 'check');
      assert.equal(api.posts('/api/updates/check').length, 0, 'the Desktop check does not force a harness check');
      await shot(`updates-check-button-${scheme}.png`);
      await emit(page, { state: 'phase', phase: NONE });
      await desk.locator('[data-a="d-check"]').waitFor({ state: 'detached' });
      assert.equal(await desk.locator('.upd-mut svg').count(), 1, 'the none phase reads up to date');
      assert.equal(await page.locator('#upcnt').evaluate(e => e.hidden), true, 'nothing to update: no count');
      await shot(`updates-state-none-${scheme}.png`);
      await emit(page, { state: 'phase', phase: { phase: 'available', version: '0.51.0', skipped: false } });
      await desk.locator('[data-a="d-download"]').waitFor({ state: 'visible' });
      assert.match(await desk.locator('.upd-row').first().textContent(), /0\.51\.0/);
      assert.equal(await page.locator('#upcnt').textContent(), '1', 'a stable offer counts');
      assert.equal(await page.locator('#upbtn').getAttribute('aria-label'), await T(page, 'js.updates.count', 1));
      await shot(`updates-state-available-${scheme}.png`);
      await desk.locator('[data-a="d-download"]').click();
      assert.equal((await calls(page)).at(-1), 'download');
      // Progress: the bar shows and the action waits.
      await emit(page, { state: 'downloading', version: '0.51.0', phase: { phase: 'available', version: '0.51.0', skipped: false } });
      await desk.locator('.upd-bar').waitFor({ state: 'visible' });
      assert.equal(await desk.locator('[data-a="d-download"]').isDisabled(), true, 'no second download while one runs');
      await emit(page, { state: 'phase', phase: { phase: 'ready', version: '0.51.0', skipped: false } });
      await desk.locator('[data-a="d-restart"]').waitFor({ state: 'visible' });
      assert.equal(await page.locator('#upcnt').textContent(), '1', 'a staged stable update counts');
      await shot(`updates-state-ready-${scheme}.png`);
      await desk.locator('[data-a="d-restart"]').click();
      assert.equal((await calls(page)).at(-1), 'restart');
      // Escape closes and hands focus back to the button.
      await page.keyboard.press('Escape');
      await page.locator('#upop').waitFor({ state: 'hidden' });
      assert.equal(await page.evaluate(() => document.activeElement && document.activeElement.id), 'upbtn');

      // Available: text, [Update], [Skip this version], and a dismiss button;
      // sticky until acted on.
      await emit(page, { state: 'available', version: '0.51.0', current: '0.50.0', skipped: false,
        phase: { phase: 'available', version: '0.51.0', skipped: false } });
      const toast = page.locator('.wstoast').first();
      await toast.waitFor({ state: 'visible' });
      assert.match(await toast.locator('.wst-body').textContent(), /v0\.51\.0/);
      assert.deepEqual(await toast.locator('.wst-act').allTextContents(), [await T(page, 'js.update.install'), await T(page, 'js.update.skip')]);
      assert.equal(await toast.locator('.wst-x').count(), 1);
      const box = await toast.boundingBox();
      assert.ok(box.x + box.width > 1800 - 40 && box.y + box.height > 1000 - 60, 'the toast sits bottom-right');
      assert.equal((await page.evaluate(() => window.__toasts.at(-1))).sticky, true, 'the update toast stays until acted on');
      await shot(`toast-new-${scheme}.png`);
      await toast.locator('.wst-act').nth(1).click();
      assert.equal((await calls(page)).at(-1), 'skip:0.51.0');
      assert.equal(await page.locator('.wstoast').count(), 0);
      await emit(page, { state: 'available', version: '0.51.0', skipped: true, phase: { phase: 'available', version: '0.51.0', skipped: true } });
      await page.locator('.wstoast .wst-act').first().click();
      assert.equal((await calls(page)).at(-1), 'download');

      // Ready: one restart action; a new status replaces the previous toast.
      await emit(page, { state: 'downloading', version: '0.51.0', phase: { phase: 'available', version: '0.51.0', skipped: false } });
      await emit(page, { state: 'ready', version: '0.51.0', phase: { phase: 'ready', version: '0.51.0', skipped: false } });
      assert.equal(await page.locator('.wstoast').count(), 1, 'a new status replaces the previous update toast');
      assert.equal(await page.locator('.wstoast .wst-body').textContent(), await T(page, 'js.update.ready', '0.51.0'));
      assert.deepEqual(await page.locator('.wstoast .wst-act').allTextContents(), [await T(page, 'js.update.restart')]);
      await shot(`toast-ready-${scheme}.png`);
      await page.locator('.wstoast .wst-act').click();
      assert.equal((await calls(page)).at(-1), 'restart');

      await emit(page, { state: 'current', version: '0.50.0', manual: true, phase: NONE });
      assert.equal(await page.locator('.wstoast .wst-body').textContent(), await T(page, 'js.update.current', '0.50.0'));
      assert.equal((await page.evaluate(() => window.__toasts.at(-1))).sticky, false, 'the up-to-date toast leaves on its own');
      await shot(`toast-uptodate-${scheme}.png`);
      await emit(page, { state: 'error', manual: true, phase: NONE });
      assert.equal(await page.locator('.wstoast.warn').count(), 1);
      assert.equal(await page.locator('.wstoast.warn .wst-body').textContent(), await T(page, 'js.update.failed'));
      await emit(page, { state: 'error', manual: true, message: 'feed unreachable', phase: NONE });
      assert.equal(await page.locator('.wstoast.warn .wst-body').textContent(), await T(page, 'js.update.failed_detail', 'feed unreachable'));
      await shot(`toast-error-${scheme}.png`);
      assert.equal(api.mutations().length, 0, 'the Desktop card never stops or updates a harness');
      assert.equal(api.posts().length, 0, 'no Desktop action posts to the daemon');
      await close();
    }

    // The download page: a shell that does not update itself (Windows) sends
    // downloadPage on available, which replaces [Update]; a failed download
    // or apply carries it too. The page opens through window.open, which the
    // shell's window-open handler hands to the system browser.
    const PAGE = 'https://github.com/kang-sw/werkschaft/releases/latest';
    const notice = { state: 'available', version: '0.51.0', current: '0.50.0', skipped: false, manual: false, downloadPage: PAGE };
    const manual = [
      ['win-ready', 'dark', 1440, notice],
      ['win-ready', 'light', 1440, notice],
      ['win-ready', 'dark', 700, notice],
      ['mac-ready', 'dark', 1440, { state: 'ready', version: '0.51.0' }],
      ['mac-applyfailed', 'dark', 1440, { state: 'apply-error', version: '0.51.0', downloadPage: PAGE,
        message: 'the app folder /Applications/Werkschaft.app is not writable' }],
      ['mac-downloadfailed', 'dark', 1440, { state: 'download-error', version: '0.51.0', downloadPage: PAGE,
        message: 'checksum mismatch for Werkschaft-darwin-arm64.zip' }],
    ];
    for (const [name, scheme, width, status] of manual) {
      const { page, close } = await openPage(browser, { width, height: 900, scheme, bridge: 'older',
        init: () => { window.open = (url, target) => { window.__calls.push('open:' + url + ' ' + target); return null; }; } });
      const phase = status.state === 'ready' ? 'ready' : 'available';
      await emit(page, { ...status, phase: { phase, version: '0.51.0', skipped: false } });
      const toast = page.locator('.wstoast').first();
      await toast.waitFor({ state: 'visible' });
      const labels = await toast.locator('.wst-act').allTextContents();
      if (status.state === 'available') assert.deepEqual(labels, [await T(page, 'js.update.downloadpage'), await T(page, 'js.update.skip')], name);
      else if (status.state === 'ready') assert.deepEqual(labels, [await T(page, 'js.update.restart')], name);
      else assert.deepEqual(labels, [await T(page, 'js.update.downloadpage')], name);
      const box = await toast.boundingBox();
      assert.ok(box.x >= 0 && box.x + box.width <= width && box.y + box.height <= 900, `${name}: the toast fits the viewport`);
      if (shots) await page.screenshot({ path: path.join(shots, `${name}-${scheme}-${width}.png`) });
      await toast.locator('.wst-act').first().click();
      const last = (await calls(page)).at(-1);
      assert.equal(last, status.state === 'ready' ? 'restart' : `open:${PAGE} _blank`, name);
      if (status.state === 'available') {
        await openUpdates(page);
        const desk = await deskCard(page);
        assert.equal(await desk.locator('[data-a="d-restart"]').count(), 0, `${name}: no restart before the update is ready`);
        assert.equal(await desk.locator('[data-a="d-download"]').count(), 1, `${name}: the offer stays on the stable row`);
      }
      await close();
    }
    // An older shell sends no downloadPage: the toasts stay as they were; a
    // non-https page is ignored.
    {
      const { page, close } = await openPage(browser, { width: 1440, height: 900, bridge: 'older' });
      await emit(page, { state: 'apply-error', version: '0.51.0', message: 'x' });
      await page.locator('.wstoast').first().waitFor({ state: 'visible' });
      assert.equal(await page.locator('.wstoast .wst-act').count(), 0);
      await emit(page, { state: 'available', version: '0.51.0', downloadPage: 'http://example.test/' });
      assert.deepEqual(await page.locator('.wstoast .wst-act').allTextContents(), [await T(page, 'js.update.install'), await T(page, 'js.update.skip')], 'a non-https page is ignored');
      await close();
    }

    // Current shell: stable primary, one-shot canary link, Back to stable.
    const STABLE = { canary: false, version: '0.51.0' };
    const CANARY = { canary: true, version: '0.52.0-canary.1' };
    const openShell = async (running, opts = {}) => {
      const r = await openPage(browser, { scheme: 'light', ...opts, bridge: 'current', running });
      await emit(r.page, { state: 'phase', phase: NONE });
      await openUpdates(r.page);
      return r;
    };
    const canaryShot = async (page, name) => { if (CANARY_SHOTS) await page.screenshot({ path: path.join(CANARY_SHOTS, name) }); };
    const noDropped = async (page, label) => assert.deepEqual((await calls(page)).filter(c => c.startsWith('dropped:')), [], `${label}: every command carried user activation`);

    for (const scheme of ['light', 'dark']) {
      // Stable running (also the state after a stable-return relaunch): the
      // canary link shows, Back to stable does not.
      const { page, api, close } = await openShell(STABLE, { scheme });
      const desk = await deskCard(page);
      const link = desk.locator('[data-a="c-open"]');
      await link.waitFor({ state: 'visible' });
      assert.equal(await link.textContent(), await T(page, 'js.updates.canary.link'));
      assert.equal(await link.getAttribute('title'), await T(page, 'js.update.canary.hint'));
      assert.equal(await desk.locator('[data-a="d-stable"]').count(), 0, 'a stable app has no Back to stable');
      assert.match(await desk.locator('.upd-row').first().textContent(), /0\.51\.0/, 'the stable row names the running build');
      await assertInside(page, `stable-${scheme}`);
      const look = await link.evaluate(e => ({ deco: getComputedStyle(e).textDecorationLine, bg: getComputedStyle(e).backgroundColor }));
      assert.match(look.deco, /underline/, 'the canary link is a quiet underlined link');
      assert.equal(look.bg, 'rgba(0, 0, 0, 0)', 'the canary link is not a filled button');
      await canaryShot(page, `after-stable-running-${scheme}.png`);
      // Keyboard: Tab from the header refresh reaches the link, which shows a
      // focus ring; Enter opens the disclosure without any IPC call.
      await page.locator('#upop [data-a="check"]').focus();
      await page.keyboard.press('Tab');
      assert.equal(await page.evaluate(() => document.activeElement.dataset.a), 'c-open');
      const ring = await link.evaluate(e => { const c = getComputedStyle(e); return { style: c.outlineStyle, width: parseFloat(c.outlineWidth) }; });
      assert.ok(ring.style !== 'none' && ring.width > 0, 'the focused link shows a focus ring');
      await canaryShot(page, `after-stable-running-focus-${scheme}.png`);
      await page.keyboard.press('Enter');
      const plan = desk.locator('.upd-plan');
      await plan.waitFor({ state: 'visible' });
      assert.equal(await plan.locator('.upd-q').textContent(), await T(page, 'js.updates.canary.q'));
      assert.equal(await plan.locator('.upd-q + div').textContent(), await T(page, 'js.updates.canary.note'), 'the disclosure states the one-shot install and the staged stable replacement');
      assert.equal(await desk.locator('[data-a="c-open"]').count(), 0, 'the link folds into the open disclosure');
      assert.equal((await calls(page)).some(c => c.startsWith('checkCanary')), false, 'opening the disclosure calls nothing');
      await canaryShot(page, `after-canary-disclosure-${scheme}.png`);
      await plan.locator('[data-a="c-cancel"]').click();
      await plan.waitFor({ state: 'detached' });
      assert.equal((await calls(page)).some(c => c.startsWith('checkCanary')), false, 'cancel calls nothing');
      await link.click();
      await desk.locator('[data-a="c-check"]').click();
      await plan.waitFor({ state: 'detached' });
      await link.focus();
      await page.keyboard.press('Space');
      await desk.locator('[data-a="c-check"]').press('Enter');
      assert.deepEqual((await calls(page)).filter(c => c.startsWith('checkCanary')), ['checkCanary', 'checkCanary']);
      assert.equal((await calls(page)).includes('check'), false, 'the canary path never runs the stable check');
      await noDropped(page, `stable-${scheme}`);

      // Canary statuses: none, cap-limited none, failure, available, ready.
      await emit(page, { state: 'current', version: '0.51.0', manual: true, action: 'canary', limited: false, phase: NONE });
      assert.equal(await page.locator('.wstoast .wst-body').textContent(), await T(page, 'js.update.canary.none'));
      await emit(page, { state: 'current', version: '0.51.0', manual: true, action: 'canary', limited: true, phase: NONE });
      assert.equal(await page.locator('.wstoast .wst-body').textContent(), await T(page, 'js.update.canary.limited'));
      assert.notEqual(await T(page, 'js.update.canary.limited'), await T(page, 'js.update.canary.none'), 'a cap-limited miss reads differently');
      await emit(page, { state: 'error', manual: true, action: 'canary', phase: NONE });
      assert.equal(await page.locator('.wstoast.warn').count(), 1);
      assert.equal(await page.locator('.wstoast .wst-body').textContent(), await T(page, 'js.update.canary.failed'));
      const CV = '0.52.0-canary.1';
      await emit(page, { state: 'available', version: CV, current: '0.51.0', manual: true, skipped: false, action: 'canary',
        phase: { phase: 'available', version: CV, skipped: false, action: 'canary' } });
      assert.equal(await page.locator('.wstoast .wst-body').textContent(), await T(page, 'js.update.canary.available', CV));
      assert.deepEqual(await page.locator('.wstoast .wst-act').allTextContents(), [await T(page, 'js.update.install'), await T(page, 'js.update.skip')]);
      await openUpdates(page);
      const offer = desk.locator('.upd-plan');
      await offer.waitFor({ state: 'visible' });
      assert.equal(await offer.locator('.upd-q').textContent(), await T(page, 'js.update.canary.state', CV));
      assert.equal(await offer.locator('[data-a="d-download"]').textContent(), await T(page, 'js.updates.canary.get'));
      assert.equal(await desk.locator('[data-a="d-download"]').count(), 1, 'the stable row keeps tracking stable');
      assert.equal(await page.locator('#upcnt').evaluate(e => e.hidden), true, 'a manual canary selection does not count');
      await canaryShot(page, `after-canary-available-${scheme}.png`);
      await offer.locator('[data-a="d-download"]').click();
      assert.equal((await calls(page)).at(-1), 'download');
      await emit(page, { state: 'downloading', version: CV, action: 'canary', phase: { phase: 'available', version: CV, skipped: false, action: 'canary' } });
      await offer.locator('.upd-bar').waitFor({ state: 'visible' });
      assert.equal(await offer.locator('[data-a="d-download"]').isDisabled(), true);
      await emit(page, { state: 'phase', phase: { phase: 'ready', version: CV, skipped: false, action: 'canary' } });
      await offer.locator('[data-a="d-restart"]').click();
      assert.equal((await calls(page)).at(-1), 'restart');
      await noDropped(page, `canary-${scheme}`);
      assert.equal(api.mutations().length, 0);
      await close();
    }

    for (const scheme of ['light', 'dark']) {
      // Canary running: Back to stable appears with the running version.
      const { page, close } = await openShell(CANARY, { scheme });
      const desk = await deskCard(page);
      const stable = desk.locator('[data-a="d-stable"]');
      await stable.waitFor({ state: 'visible' });
      assert.equal(await stable.textContent(), await T(page, 'js.updates.desktop.back_to_stable'));
      assert.equal(await stable.getAttribute('title'), await T(page, 'js.update.stable.hint', CANARY.version));
      assert.equal(await desk.locator('[data-a="c-open"]').isVisible(), true, 'a canary app can still check for a newer canary');
      await assertInside(page, `canary-${scheme}`);
      await canaryShot(page, `after-canary-running-${scheme}.png`);
      await stable.focus();
      await page.keyboard.press('Enter');
      assert.equal((await calls(page)).at(-1), 'backToStable');
      // The selection names the stable target and the downgrade before
      // anything installs; only an explicit action downloads it.
      await emit(page, { state: 'available', version: '0.51.0', current: CANARY.version, manual: true, skipped: false,
        action: 'stable-return', phase: { phase: 'available', version: '0.51.0', skipped: false, action: 'stable-return' } });
      assert.equal(await page.locator('.wstoast .wst-body').textContent(), await T(page, 'js.update.stable.available', '0.51.0', CANARY.version));
      assert.deepEqual(await page.locator('.wstoast .wst-act').allTextContents(), [await T(page, 'js.update.stable.install', '0.51.0')], 'no skip on an explicit return');
      assert.equal(await page.locator('.wstoast .wst-x').count(), 1, 'the return can be dismissed');
      const sel = desk.locator('.upd-plan');
      await sel.waitFor({ state: 'visible' });
      assert.equal(await sel.locator('.upd-q').textContent(), await T(page, 'js.update.stable.state', '0.51.0'));
      assert.equal(await desk.locator('[data-a="d-stable"]').count(), 0, 'Back to stable folds into the open selection');
      // A previously skipped stable is still an explicit return: no skipped suffix.
      await emit(page, { state: 'phase', phase: { phase: 'available', version: '0.51.0', skipped: true, action: 'stable-return' } });
      assert.equal((await desk.textContent()).includes(await T(page, 'js.update.skipped')), false);
      assert.equal((await calls(page)).includes('download'), false, 'nothing installs before the explicit action');
      await canaryShot(page, `after-stable-return-confirm-${scheme}.png`);
      await page.locator('.wstoast .wst-act').click();
      assert.equal((await calls(page)).at(-1), 'download');
      await emit(page, { state: 'downloading', version: '0.51.0', action: 'stable-return',
        phase: { phase: 'available', version: '0.51.0', skipped: false, action: 'stable-return' } });
      await emit(page, { state: 'ready', version: '0.51.0', action: 'stable-return',
        phase: { phase: 'ready', version: '0.51.0', skipped: false, action: 'stable-return' } });
      assert.equal(await page.locator('.wstoast .wst-body').textContent(), await T(page, 'js.update.stable.ready', '0.51.0'));
      // The toast click closed the popover; reopened, the restart is armed.
      await openUpdates(page);
      await desk.locator('.upd-plan [data-a="d-restart"]').waitFor({ state: 'visible' });
      await canaryShot(page, `after-stable-return-ready-${scheme}.png`);
      await page.locator('.wstoast .wst-act').click();
      assert.equal((await calls(page)).at(-1), 'restart');
      // A stable-return failure or no-op reads as its own message.
      await emit(page, { state: 'error', manual: true, action: 'stable-return', phase: NONE });
      assert.equal(await page.locator('.wstoast.warn .wst-body').textContent(), await T(page, 'js.update.stable.failed'));
      await emit(page, { state: 'current', version: '0.51.0', manual: true, action: 'stable-return', limited: false, phase: NONE });
      assert.equal(await page.locator('.wstoast .wst-body').textContent(), await T(page, 'js.update.stable.current'));
      // A windows shell that does not update itself offers only the page.
      await emit(page, { state: 'available', version: '0.51.0', current: CANARY.version, action: 'stable-return', downloadPage: PAGE,
        phase: { phase: 'available', version: '0.51.0', skipped: false, action: 'stable-return' } });
      assert.deepEqual(await page.locator('.wstoast .wst-act').allTextContents(), [await T(page, 'js.update.downloadpage')]);
      await noDropped(page, `stable-return-${scheme}`);
      await close();
    }

    // Every wsi18n table's labels at the shell's minimum window width: no
    // overflow, still inside the card, and every table translates the link.
    const narrow = [['ko-KR', 'light'], ['ko-KR', 'dark'], ['en-US', 'dark'], ['en-US', 'light'], ['ja-JP', 'light'], ['de-DE', 'light'],
      ['es-ES', 'light'], ['fr-FR', 'light'], ['it-IT', 'light'], ['pt-BR', 'light'], ['ru-RU', 'light'], ['zh-CN', 'light'], ['zh-TW', 'light']];
    const links = new Set();
    for (const [locale, scheme] of narrow) {
      const width = 760;
      const { page, close } = await openShell(CANARY, { scheme, locale, width, height: 900 });
      const desk = await deskCard(page);
      await desk.locator('[data-a="d-stable"]').waitFor({ state: 'visible' });
      await assertInside(page, `narrow-${locale}`);
      assert.equal(await desk.locator('[data-a="c-open"]').textContent(), await T(page, 'js.updates.canary.link'));
      links.add(await desk.locator('[data-a="c-open"]').textContent());
      if (['ko-KR', 'en-US'].includes(locale)) await canaryShot(page, `after-narrow-${locale}-${scheme}-${width}.png`);
      await close();
    }
    assert.equal(links.size, 11, 'every table translates the canary link');

    // At <=600px the button collapses to its icon and the popover spans the
    // window with an 8px inset.
    for (const scheme of ['light', 'dark']) {
      const { page, close } = await openShell(STABLE, { scheme, width: 420, height: 800 });
      assert.equal(await page.locator('#upop').getAttribute('data-narrow'), '', 'the narrow placement is marked');
      const pop = await page.locator('#upop').boundingBox();
      assert.ok(Math.abs(pop.x - 8) <= 1 && Math.abs(420 - (pop.x + pop.width) - 8) <= 1, `narrow popover keeps an 8px inset (${pop.x}, ${pop.width})`);
      assert.equal(await page.locator('#upbtn .bot-lbl').isVisible(), false, 'the label collapses to the icon');
      assert.equal(await page.locator('#upbtn').isVisible(), true);
      await assertInside(page, `collapse-${scheme}`);
      await canaryShot(page, `after-collapse-${scheme}-420.png`);
      await close();
    }

    // A shell whose channel query fails never shows Back to stable.
    {
      const { page, close } = await openPage(browser, { bridge: 'current', running: 'reject' });
      // The shell was asked for its channel; the rejection settles before the
      // next CDP round trip, so the following render sees the failed query.
      await page.waitForFunction(() => window.__calls.includes('channel'));
      await emit(page, { state: 'phase', phase: NONE });
      await openUpdates(page);
      const desk = await deskCard(page);
      await desk.locator('[data-a="c-open"]').waitFor({ state: 'visible' });
      assert.equal(await desk.locator('[data-a="d-stable"]').count(), 0);
      await close();
    }

    // The Tauri shell injects its real bridge after the verified document
    // finishes. Use a native-transport stub so Chromium can check both paths.
    for (const scheme of ['light', 'dark']) {
      for (const channel of [STABLE, CANARY]) {
        const { page, api, close } = await openPage(browser, { scheme });
        await page.evaluate(transport => {
          window.__calls = [];
          const postMessage = value => window.__calls.push(value);
          if (transport === 'light') window.webkit = { messageHandlers: { werkschaftUpdate: { postMessage } } };
          else (window.chrome ||= {}).webview = { postMessage };
        }, scheme);
        await page.addScriptTag({ content: tauriBridge });
        await page.evaluate(c => installWerkschaftUpdateBridge('http://127.0.0.1:1', c, {}), channel);
        assert.equal(await page.evaluate(() => typeof window.werkschaftDesktop), 'undefined');
        await page.evaluate(c => {
          installWerkschaftUpdateBridge(location.origin, c, { phase: 'none' });
          window.dispatchEvent(new Event('werkschaft-update-ready'));
        }, channel);
        await openUpdates(page);
        const desk = await deskCard(page);
        await desk.waitFor({ state: 'visible' });
        assert.equal(await desk.count(), 1, 'late and repeated readiness mounts one card');
        assert.equal(await page.locator('#gmenu .up-gnote').count(), 1, 'late and repeated readiness adds one pointer');
        await assertInside(page, `tauri-${scheme}`);
        assert.equal(await desk.locator('[data-a="d-stable"]').count(), channel.canary ? 1 : 0);
        const shot = async name => {
          if (tauriShots) await page.screenshot({ path: path.join(tauriShots, `${name}-${scheme}.png`) });
        };
        await shot(channel.canary ? 'after-canary-running' : 'after-stable-running');
        // The header refresh checks the shell and the harnesses together.
        await page.locator('#upop [data-a="check"]').click();
        assert.equal((await calls(page)).at(-1), 'werkschaft:update:check');
        await page.waitForFunction(() => !document.querySelector('#upop [data-a="check"]').disabled);
        assert.equal(api.posts('/api/updates/check').length, 1);

        if (channel.canary) {
          await desk.locator('[data-a="d-stable"]').click();
          assert.equal((await calls(page)).at(-1), 'werkschaft:update:stable-return');
          await page.evaluate(() => window.__werkschaftUpdateStatus({
            state: 'available', version: '0.51.0', current: '0.52.0-canary.1', action: 'stable-return',
            phase: { phase: 'available', version: '0.51.0', action: 'stable-return' }
          }));
          assert.deepEqual(await page.locator('.wstoast .wst-act').allTextContents(), [await T(page, 'js.update.stable.install', '0.51.0')]);
          await shot('after-stable-return-confirm');
          await desk.locator('.upd-plan [data-a="d-download"]').click();
          assert.equal((await calls(page)).at(-1), 'werkschaft:update:download');
          await page.evaluate(() => window.__werkschaftUpdateStatus({
            state: 'ready', version: '0.51.0', action: 'stable-return',
            phase: { phase: 'ready', version: '0.51.0', action: 'stable-return' }
          }));
          await shot('after-stable-return-ready');
          await page.locator('.wstoast .wst-act').click();
          assert.equal((await calls(page)).at(-1), 'werkschaft:update:restart');
        } else {
          await desk.locator('[data-a="c-open"]').click();
          await desk.locator('[data-a="c-check"]').click();
          assert.equal((await calls(page)).at(-1), 'werkschaft:update:canary');
          await page.evaluate(() => window.__werkschaftUpdateStatus({
            state: 'available', version: '0.52.0-canary.1', action: 'canary',
            phase: { phase: 'available', version: '0.52.0-canary.1', action: 'canary' }
          }));
          await shot('after-canary-available');
          await page.locator('.wstoast .wst-act').nth(1).click();
          assert.equal((await calls(page)).at(-1), 'werkschaft:update:skip', 'skip never sends a renderer version');
          assert.equal(await page.evaluate(source => {
            const iframe = document.createElement('iframe');
            document.body.append(iframe);
            iframe.contentWindow.eval(source);
            iframe.contentWindow.installWerkschaftUpdateBridge(location.origin, {}, {});
            const installed = Boolean(iframe.contentWindow.werkschaftDesktop);
            iframe.remove();
            return installed;
          }, tauriBridge), false, 'the bridge does not install in child frames');
        }
        assert.equal(api.mutations().length, 0);
        await close();
      }
    }
    assert.deepEqual(errors, []);
    console.log('desktop update browser acceptance ok');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exit(1); });
