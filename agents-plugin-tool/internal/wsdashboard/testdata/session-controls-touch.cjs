// Phone-size touch cases for TestSessionControlsBrowser: the live Sidecar row
// (rail menu and composer panel), workflow settings and banner Apply. Every
// gesture under test is real touch input sent through CDP
// Input.dispatchTouchEvent; only the contextmenu handler probe is synthetic.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');

const PHONE = { width: 390, height: 844 };
// Short enough that the panels and the conversation have something to scroll.
const SHORT = { width: 390, height: 480 };
// Longer than the platform long-press delay (about 500ms) plus the hold itself.
const LONG_PRESS_MS = 1200;

async function runPhoneTouch({ base, shots, S, serve, APPLY_PATH, workflowCase, prepareCase, browserErrors }) {
  const browser = await chromium.launch({
    headless: true, args: ['--disable-features=IsolateSandboxedIframes']
  });
  try {
    const context = await browser.newContext({
      viewport: PHONE, hasTouch: true, isMobile: true, deviceScaleFactor: 3,
      colorScheme: 'dark', locale: 'ko-KR', serviceWorkers: 'block'
    });
    await context.addCookies([{ name: 'ws_dashboard_lang', value: 'ko', url: base }]);
    // Every frame records what the browser raised for the finger.
    await context.addInitScript(() => {
      window.__touchLog = [];
      for (const type of ['pointerdown', 'pointerup', 'pointercancel', 'touchstart', 'scrollend', 'contextmenu', 'selectstart']) {
        window.addEventListener(type, event => window.__touchLog.push({ type, event }), true);
      }
    });
    await context.route('**/*', serve);
    const page = await context.newPage();
    applyDefaultTimeouts(page);
    const errors = browserErrors(page);
    const cdp = await context.newCDPSession(page);
    const touch = (type, point) => cdp.send('Input.dispatchTouchEvent', {
      type, touchPoints: point ? [{ x: point.x, y: point.y, id: 1 }] : []
    });
    const sidecarPosts = () => S.posts.filter(item => 'whiteboard_sidecar' in item.body).map(item => item.body);
    const shot = async name => { if (shots) await page.screenshot({ path: path.join(shots, name) }); };

    // Returns the control's center once the finger would really land on it.
    async function aim(scope, selector) {
      const button = scope.locator(selector);
      await button.scrollIntoViewIfNeeded();
      await scope.waitForFunction(sel => {
        const el = document.querySelector(sel);
        if (!el || el.disabled) return false;
        const r = el.getBoundingClientRect();
        const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
        return !!hit && el.contains(hit);
      }, selector);
      const box = await button.boundingBox();
      const point = { x: box.x + box.width / 2, y: box.y + box.height / 2, box };
      // The parent document must hit the control's own frame there, too.
      const owner = scope === page ? null : await page.evaluate(({ x, y }) => document.elementFromPoint(x, y)?.tagName, point);
      assert.ok(scope === page || owner === 'IFRAME', `${selector} is covered in the parent page by ${owner}`);
      return point;
    }
    const holdState = (scope, selector, value) => scope.waitForFunction(({ selector, value }) => {
      const el = document.querySelector(selector);
      return !!el && el.getAttribute('data-hold-state') === value;
    }, { selector, value });
    // Started, armed or not: a slow host may first look after the 500ms window.
    const holdStarted = (scope, selector) => scope.waitForFunction(sel =>
      ['holding', 'ready'].includes(document.querySelector(sel)?.getAttribute('data-hold-state')), selector);
    async function resetLog(scope) {
      for (const s of new Set([page, scope])) await s.evaluate(() => { window.__touchLog.length = 0; getSelection().removeAllRanges(); });
    }
    async function readLog(scope) {
      const out = { events: [], selection: '' };
      for (const s of new Set([page, scope])) {
        const got = await s.evaluate(() => ({
          events: window.__touchLog.map(({ type, event }) => type === 'contextmenu'
            ? `contextmenu(prevented=${event.defaultPrevented},trusted=${event.isTrusted})` : type),
          selection: String(getSelection())
        }));
        out.events.push(...got.events);
        out.selection += got.selection;
      }
      return out;
    }
    const scrollOffsets = (scope, selector) => scope.locator(selector).evaluate(el => {
      const offsets = [scrollY];
      for (let node = el.parentElement; node; node = node.parentElement) offsets.push(node.scrollTop);
      return offsets;
    });

    async function inspectStyles(scope, selector) {
      return scope.locator(selector).evaluate(el => {
        const all = [el, ...el.querySelectorAll('*')];
        const chain = [];
        for (let node = el; node; node = node.parentElement) chain.push(getComputedStyle(node).touchAction);
        // A probe of the page's own handlers, not a native long press.
        const probe = new MouseEvent('contextmenu', { bubbles: true, cancelable: true });
        el.dispatchEvent(probe);
        return {
          userSelect: [...new Set(all.map(n => getComputedStyle(n).userSelect))],
          touchCallout: getComputedStyle(el).getPropertyValue('-webkit-touch-callout') || '(not supported by Chromium)',
          touchAction: [...new Set(chain)],
          contextmenuProbePrevented: probe.defaultPrevented
        };
      });
    }

    // Freezes an armed hold half way so the screenshot cannot race the timer.
    async function midHoldShot(scope, selector, name) {
      await scope.evaluate(() => {
        const original = window.setTimeout;
        window.setTimeout = (fn, delay, ...args) => delay === 500 ? 0 : original.call(window, fn, delay, ...args);
        window.holdRestore = () => { window.setTimeout = original; delete window.holdRestore; };
      });
      try {
        const point = await aim(scope, selector);
        await touch('touchStart', point);
        await holdState(scope, selector, 'holding');
        await scope.locator(selector).evaluate(el => {
          const animation = el.getAnimations({ subtree: true })
            .find(a => a.effect.target === el && a.effect.pseudoElement === '::before');
          animation.pause();
          animation.currentTime = 250;
        });
        await shot(name);
        await touch('touchCancel');
        await holdState(scope, selector, null);
      } finally {
        await scope.evaluate(() => window.holdRestore());
      }
    }

    // Drags from the control's center and reports how the hold was lost.
    async function cancelByDrag(scope, selector, dx, dy, label, { scrolls = false } = {}) {
      const point = await aim(scope, selector);
      await resetLog(scope);
      const before = await scrollOffsets(scope, selector);
      await touch('touchStart', point);
      await holdStarted(scope, selector);
      for (let step = 1; step <= 8; step++) {
        await touch('touchMove', { x: point.x + dx * step / 8, y: point.y + dy * step / 8 });
      }
      // Checked with the finger still down: the move itself cancelled.
      await holdState(scope, selector, null);
      // The compositor's offset can reach the main thread after pointercancel.
      if (scrolls) {
        await scope.waitForFunction(({ selector, before }) => {
          const offsets = [scrollY];
          for (let node = document.querySelector(selector)?.parentElement; node; node = node.parentElement) offsets.push(node.scrollTop);
          return JSON.stringify(offsets) !== before;
        }, { selector, before: JSON.stringify(before) });
      }
      await touch('touchEnd');
      // The taller rail menu can keep scrolling after lift. Wait for that
      // scroller to settle before resizing and aiming the next finger.
      if (scrolls) {
        await scope.waitForFunction(sel => window.__touchLog.some(({ type, event }) =>
          type === 'scrollend' && event.target.contains(document.querySelector(sel))), selector);
      }
      const log = await readLog(scope);
      const scrolled = JSON.stringify(await scrollOffsets(scope, selector)) !== JSON.stringify(before);
      assert.equal(log.selection, '', label + ' selects no text');
      return { scrolled, events: log.events };
    }

    // Holds past readiness and the platform long-press delay, then lifts.
    async function touchHold(scope, selector, postsSoFar, expected) {
      const point = await aim(scope, selector);
      await resetLog(scope);
      await scope.locator(selector).evaluate(el => {
        window.__hold = {};
        const seen = new MutationObserver(() => {
          const state = el.getAttribute('data-hold-state');
          if (state === 'holding') window.__hold.start = performance.now();
          if (state === 'ready') { window.__hold.ready = performance.now(); seen.disconnect(); }
        });
        seen.observe(el, { attributes: true, attributeFilter: ['data-hold-state'] });
      });
      await touch('touchStart', point);
      await holdStarted(scope, selector);
      assert.equal(await scope.locator(selector).evaluate(el => el.style.getPropertyValue('--d-hold-dur')), '500ms');
      // A resting finger wobbles; a few pixels must not drop the hold.
      await touch('touchMove', { x: point.x + 3, y: point.y + 2 });
      await holdState(scope, selector, 'ready');
      // Keep the finger down past the long-press delay, so a native menu or
      // selection has had its chance to appear before the checks below.
      await scope.waitForFunction(ms => performance.now() - window.__hold.start > ms, LONG_PRESS_MS);
      assert.deepEqual(postsSoFar(), expected, 'no POST while the finger is down');
      assert.equal(await scope.locator(selector).getAttribute('data-hold-state'), 'ready');
      const during = await readLog(scope);
      assert.equal(during.selection, '', 'no text is selected during the hold');
      const armed = await scope.evaluate(() => window.__hold.ready - window.__hold.start);
      assert.ok(armed >= 490, 'the hold arms no earlier than 500ms: ' + armed);
      await touch('touchEnd');
      return async () => {
        const after = await readLog(scope);
        assert.equal(after.selection, '', 'no text is selected after the hold');
        return { armedMs: Math.round(armed), events: after.events };
      };
    }
    const report = (name, value) => console.log('phone-touch ' + name + ' ' + JSON.stringify(value));
    const assertLifted = result => assert.ok(!result.events.some(e => e.startsWith('contextmenu') && e.includes('prevented=false')),
      'no unhandled native contextmenu: ' + result.events);

    Object.assign(S.state, {
      status: 'idle', process: true, whiteboard_only: true, whiteboard_sidecar: false, whiteboard_sidecar_busy: false,
      // Newer than the server-rendered revision, so the page adopts the value.
      whiteboard_only_rev: 2
    });
    S.posts.length = 0;
    S.applyPosts.length = 0;
    S.applyGate = null;

    async function openSession() {
      await page.goto(base + '/s/livesession');
      await page.locator('iframe.sframe.on').waitFor();
      const frame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
      await frame.waitForFunction(() => document.readyState === 'complete' && !!window.WsSessionControls && !!window.WsHoldConfirm);
      return frame;
    }
    async function tap(scope, selector) {
      const point = await aim(scope, selector);
      await touch('touchStart', point);
      await touch('touchEnd');
    }

    // One scenario per Sidecar surface: tap, mid-hold shot, move, scroll, hold.
    async function sidecarCase(scope, selector, name, on) {
      const before = sidecarPosts();
      const row = scope.locator(selector);
      await page.setViewportSize(PHONE);
      await aim(scope, selector);
      const styles = await inspectStyles(scope, selector);
      assert.deepEqual(styles.userSelect, ['none'], name + ' text cannot be selected');

      await tap(scope, selector);
      await scope.locator('.d-hold-reject-badge').waitFor();
      await shot(`phone-${name}-short-tap.png`);
      await row.evaluate(el => el.blur());
      await scope.locator('.d-hold-reject-badge').waitFor({ state: 'detached' });

      await midHoldShot(scope, selector, `phone-${name}-mid.png`);
      const move = await cancelByDrag(scope, selector, 90, 0, name + ' move');
      await page.setViewportSize(SHORT);
      const scroll = await cancelByDrag(scope, selector, 0, -140, name + ' scroll', { scrolls: true });
      assert.equal(scroll.scrolled, true, name + ' drag really scrolls');
      report(name + ' drag', { move, scroll });
      await page.setViewportSize(PHONE);

      // Also closes the negative checks: the list holds this one POST only.
      const response = page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === '/agents/livesession/settings');
      const finish = await touchHold(scope, selector, sidecarPosts, before);
      assert.deepEqual((await response).request().postDataJSON(), { whiteboard_sidecar: on });
      await scope.waitForFunction(({ selector, on }) => document.querySelector(selector)?.getAttribute('aria-checked') === String(on),
        { selector, on });
      const held = await finish();
      assertLifted(held);
      assert.deepEqual(sidecarPosts(), [...before, { whiteboard_sidecar: on }], name + ' one hold posts once');
      report(name, { styles, hold: held });
    }

    const frame = await openSession();
    await tap(frame, '#session-controls-trigger');
    await frame.locator('#session-controls-popover [data-surface="composer"]').waitFor();
    await prepareCase(frame, 'composer', selector => tap(frame, selector));
    await workflowCase(frame, S, selector => tap(frame, selector), async (selector, prior) => {
      const finish = await touchHold(frame, selector, () => S.workflowPosts, prior);
      const held = await finish();
      assertLifted(held);
      report(selector, held);
    });
    await sidecarCase(frame, '[data-surface="composer"] [data-control="whiteboardSidecar"]', 'composer-sidecar', true);
    await tap(frame, '#session-controls-trigger');
    await frame.waitForFunction(() => !document.querySelector('#session-controls-popover'));

    // The rail menu opens the way a phone opens it: a held touch on the row.
    await tap(page, '#railbtn');
    const rowSel = '.rail .rs[data-rid="livesession"] .rl';
    const rowPoint = await aim(page, rowSel);
    await touch('touchStart', rowPoint);
    await page.locator('.rmenu .lmenu-open-console').waitFor();
    // Headless Chromium has no long-press gesture, so lifting would still emit a
    // tap on whatever menu item opened under the finger. Cancel the touch instead.
    await touch('touchCancel');
    await tap(page, '.rmenu .lmenu-open-console');
    await prepareCase(page, 'rail', selector => tap(page, selector));
    await sidecarCase(page, '[data-surface="rail"] [data-control="whiteboardSidecar"]', 'rail-sidecar', false);

    // Workflow-mode banner Apply.
    Object.assign(S.state, {
      workflow_mode_applied: 'wsflow', workflow_mode_effective: 'vanilla', workflow_mode_stale: true
    });
    await page.setViewportSize(PHONE);
    const modeFrame = await openSession();
    const applySel = '[data-workflow-mode-banner] button[data-wm-act="apply"]';
    const card = modeFrame.locator('[data-workflow-mode-banner]');
    await modeFrame.locator(applySel + ':not([disabled])').waitFor();
    const styles = await inspectStyles(modeFrame, applySel);
    assert.deepEqual(styles.userSelect, ['none'], 'Apply text cannot be selected');
    await tap(modeFrame, applySel);
    await modeFrame.locator('.d-hold-reject-badge').waitFor();
    await shot('phone-banner-short-tap.png');
    await modeFrame.locator(applySel).evaluate(el => el.blur());
    await modeFrame.locator('.d-hold-reject-badge').waitFor({ state: 'detached' });
    await midHoldShot(modeFrame, applySel, 'phone-banner-mid.png');
    const move = await cancelByDrag(modeFrame, applySel, 120, 0, 'banner move');
    // The fixture conversation is too short to scroll, so pad it below the card.
    await page.setViewportSize(SHORT);
    await modeFrame.locator(applySel).evaluate(el => {
      let box = el.parentElement;
      while (box && !/(auto|scroll)/.test(getComputedStyle(box).overflowY)) box = box.parentElement;
      const pad = document.createElement('div');
      pad.id = 'touch-scroll-pad';
      pad.style.cssText = 'height:900px;flex:none';
      (box || document.body).appendChild(pad);
    });
    const scroll = await cancelByDrag(modeFrame, applySel, 0, -140, 'banner scroll', { scrolls: true });
    assert.equal(scroll.scrolled, true, 'banner drag really scrolls');
    await modeFrame.evaluate(() => document.getElementById('touch-scroll-pad')?.remove());
    await page.setViewportSize(PHONE);
    assert.deepEqual(S.applyPosts, [], 'no apply before the hold');

    let releaseApply;
    S.applyGate = new Promise(resolve => { releaseApply = resolve; });
    const applyRequest = page.waitForRequest(r => r.method() === 'POST' && new URL(r.url()).pathname === APPLY_PATH);
    const finish = await touchHold(modeFrame, applySel, () => S.applyPosts, []);
    await applyRequest;
    delete S.state.workflow_mode_stale;
    S.state.workflow_mode_applied = 'vanilla';
    releaseApply();
    await card.waitFor({ state: 'detached' });
    const held = await finish();
    assertLifted(held);
    assert.deepEqual(S.applyPosts, [{ expected_mode: 'vanilla' }], 'one touch hold applies exactly once');
    report('banner-apply', { styles, move, scroll, hold: held });

    // A late duplicate from an earlier surface would show up here.
    assert.deepEqual(sidecarPosts(), [{ whiteboard_sidecar: true }, { whiteboard_sidecar: false }], 'one Sidecar POST per held surface');
    assert.deepEqual(errors, [], 'phone console and page errors');
  } finally {
    await browser.close();
  }
}

module.exports = { runPhoneTouch };
