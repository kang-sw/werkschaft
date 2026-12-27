'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');

const desktop = { width: 1440, height: 900 };
const phone = { width: 390, height: 844 };
const warning = '.d-hold-reject-badge';

async function capture(page, name) {
  const dir = process.env.WS_HOLD_SHOTS;
  if (!dir) return;
  assert.ok(path.isAbsolute(dir), 'WS_HOLD_SHOTS must be absolute');
  fs.mkdirSync(dir, { recursive: true });
  const { width, height } = page.viewportSize();
  await page.screenshot({ path: path.join(dir, `${name}-${width}x${height}.png`) });
}

async function clean(scope, selector) {
  assert.equal(await scope.locator(warning).count(), 0, 'no orphaned warning');
  assert.equal(await scope.locator(selector).evaluate(el =>
    el.matches('.d-hold-rejected, .d-hold-progress, [data-hold-state]')), false);
}

async function feedback(scope, selector, name, {
  text = 'Hold 0.5s to interrupt', sizes = [desktop, phone], check, afterTap,
} = {}) {
  const button = scope.locator(selector);
  const page = button.page();
  applyDefaultTimeouts(page);
  const viewport = page.viewportSize();
  const original = await scope.evaluate(() => ({
    theme: document.documentElement.dataset.theme,
    reducedMotion: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'reduce' : 'no-preference',
  }));
  await scope.evaluate(() => {
    window.holdPulses = [];
    Object.defineProperty(navigator, 'vibrate', { configurable: true,
      value(ms) { window.holdPulses.push(ms); return true; } });
  });
  // A cancelled pointer and a cancelled keyboard hold both stay silent.
  await button.hover();
  await page.mouse.down();
  assert.equal(await button.getAttribute('data-hold-state'), 'holding', selector);
  const box = await button.boundingBox();
  await page.mouse.move(box.x + box.width / 2, box.y + box.height + 3);
  await clean(scope, selector);
  // Re-enter before releasing so the native click stays in the open popover.
  await button.hover();
  await page.mouse.up();
  await clean(scope, selector);
  await button.focus();
  await page.keyboard.down('Space');
  assert.equal(await button.getAttribute('data-hold-state'), 'holding', selector);
  await page.keyboard.press('Escape');
  await page.keyboard.up('Space');
  await clean(scope, selector);
  assert.deepEqual(await scope.evaluate(() => window.holdPulses), []);
  await check();

  for (const size of sizes) {
    await page.setViewportSize(size);
    for (const theme of ['light', 'dark']) {
      await scope.evaluate(theme => { document.documentElement.dataset.theme = theme; }, theme);
      for (const reduced of [false, true]) {
        await page.emulateMedia({ reducedMotion: reduced ? 'reduce' : 'no-preference' });
        if (reduced) await button.press('Enter');
        else await button.click();
        const badge = scope.locator(warning);
        await badge.waitFor();
        const result = await button.evaluate(el => {
          const b = document.querySelector('.d-hold-reject-badge');
          const r = b.getBoundingClientRect(), target = el.getBoundingClientRect();
          const style = getComputedStyle(b);
          // Temporarily include the pointer-transparent portal in hit testing.
          // Probe both ends and the middle to catch clipping or higher overlays.
          b.style.pointerEvents = 'auto';
          const front = [r.left + 6, r.left + r.width / 2, r.right - 6].every(x =>
            [r.top + 6, r.bottom - 6].every(y => document.elementFromPoint(x, y) === b));
          b.style.removeProperty('pointer-events');
          return {
            box: r.toJSON(), target: target.toJSON(), front,
            portal: b.parentElement === document.body && style.position === 'fixed',
            inside: r.left >= 0 && r.top >= 0 && r.right <= innerWidth && r.bottom <= innerHeight,
            above: r.bottom <= target.top && r.right > target.left && r.left < target.right,
            background: style.backgroundColor, text: b.textContent, theme: document.documentElement.dataset.theme,
            shake: getComputedStyle(el).animationName.includes('d-hold-shake'),
            rejected: el.classList.contains('d-hold-rejected'), pulses: window.holdPulses.splice(0),
          };
        });
        const label = `${name}-${theme}${reduced ? '-reduced' : ''}`;
        await capture(page, label);
        assert.ok(result.portal && result.inside && result.above && result.front,
          `${label} ${size.width} warning must be fully visible above its control ${JSON.stringify(result)}`);
        assert.notEqual(result.background, 'rgba(0, 0, 0, 0)');
        assert.equal(result.theme, theme);
        assert.equal(result.text, text);
        assert.equal(result.rejected, true);
        assert.equal(result.shake, !reduced);
        assert.deepEqual(result.pulses, [40]);
        await check();
        // Observe natural expiry once per surface, and blur cleanup on other taps.
        if (size === sizes[0] && theme === 'light' && reduced) await badge.waitFor({ state: 'detached' });
        else await button.blur();
        await clean(scope, selector);
        if (!reduced && afterTap) await afterTap(theme);
      }
    }
  }
  await page.setViewportSize(viewport);
  await page.emulateMedia({ reducedMotion: original.reducedMotion });
  await scope.evaluate(theme => {
    if (theme === undefined) delete document.documentElement.dataset.theme;
    else document.documentElement.dataset.theme = theme;
    delete navigator.vibrate;
    delete window.holdPulses;
  }, original.theme);
}

// Keep the native pointer/key down until the production timer marks it ready.
// Repeat the key at readiness so an accidental restart fails immediately.
async function hold(scope, selector, { key, ready, duration = 500, progress } = {}) {
  const button = scope.locator(selector);
  const page = button.page();
  if (key) {
    await button.focus();
    await page.keyboard.down(key);
  } else {
    await button.hover();
    await page.mouse.down();
  }
  const timing = await button.evaluate(el => {
    const style = getComputedStyle(el, '::before');
    return { state: el.dataset.holdState, duration: el.style.getPropertyValue('--d-hold-dur'),
      animation: style.animationName, seconds: style.animationDuration,
      reduced: matchMedia('(prefers-reduced-motion: reduce)').matches };
  });
  assert.equal(timing.state, 'holding', selector);
  assert.equal(timing.duration, duration + 'ms');
  if (!timing.reduced) {
    // Session Controls rows fill a bar; every other control keeps the shared fill.
    const bar = selector === '#wbonly' || /whiteboard(Only|Sidecar)/.test(selector);
    assert.equal(timing.animation, bar ? 'd-hold-bar' : 'd-hold-progress');
    assert.equal(timing.seconds, duration / 1000 + 's');
  }
  if (progress && process.env.WS_HOLD_SHOTS) {
    await scope.waitForFunction(sel => {
      const el = document.querySelector(sel);
      const fill = new DOMMatrix(getComputedStyle(el, '::before').transform).a;
      return el.dataset.holdState !== 'holding' || fill >= .35;
    }, selector);
    await capture(page, progress);
    assert.equal(await button.getAttribute('data-hold-state'), 'holding');
  }
  await scope.locator(selector + '[data-hold-state="ready"]').waitFor();
  if (key) {
    await page.keyboard.down(key);
    assert.equal(await button.getAttribute('data-hold-state'), 'ready');
  }
  await ready();
  if (key) await page.keyboard.up(key);
  else await page.mouse.up();
  await button.dispatchEvent('click');
  await clean(scope, selector);
}

async function busy(scope, selector) {
  const button = scope.locator(selector);
  assert.ok(await button.isDisabled(), selector + ' disabled during pending interrupt');
  await button.dispatchEvent('pointerdown', { button: 0, isPrimary: true });
  await button.dispatchEvent('keydown', { key: 'Enter' });
  assert.equal(await button.getAttribute('data-hold-state'), null, 'pending action cannot rearm');
  await button.dispatchEvent('click');
}

// Gate the real HTTP boundary to exercise the pending state deterministically.
async function interruptPost(scope, selector, pathname, { key, name, response, ready } = {}) {
  const page = scope.locator(selector).page();
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  const requests = [];
  const match = url => url.pathname === pathname;
  const handler = async route => {
    requests.push(route.request().method());
    await gate;
    if (response) await route.fulfill({ json: response });
    else await route.continue();
  };
  await page.route(match, handler);
  try {
    const check = async () => {
      assert.deepEqual(requests, [], 'no premature POST ' + pathname);
      if (ready) await ready();
    };
    if (name) await feedback(scope, selector, name, { check });
    const [request] = await Promise.all([
      page.waitForRequest(r => match(new URL(r.url()))),
      hold(scope, selector, { key, ready: check }),
    ]);
    await busy(scope, selector);
    release();
    const result = await request.response();
    assert.ok(result?.ok(), pathname);
    assert.deepEqual(requests, ['POST'], pathname + ' exactly once');
  } finally {
    release();
    await page.unroute(match, handler);
  }
}

// Both headers delegate to a compact frame, then fall back to HTTP only if
// its window is gone. Call immediately before navigating away from the page.
async function headerInterrupt(page, frameSelector, selector, name, { sizes, text, live }) {
  const iframe = page.locator(frameSelector);
  const frame = await (await iframe.elementHandle()).contentFrame();
  await frame.locator('#ctext').waitFor({ state: 'attached' });
  const rid = new URL(frame.url()).pathname.split('/').pop();
  const posts = [];
  const watch = r => {
    if (r.method() === 'POST' && r.url().endsWith('/interrupt')) posts.push(new URL(r.url()).pathname);
  };
  page.on('request', watch);
  await frame.evaluate(({ rid, selector }) => {
    window.holdMessages = 0;
    addEventListener('message', event => {
      if (event.source !== parent || event.origin !== location.origin || event.data?.wsCompanionCompact !== 'interrupt') return;
      window.holdMessages++;
      window.holdDisabled = parent.document.querySelector(selector).disabled;
    }, true);
    parent.postMessage({ wsCompanionCompact: 'agent-state', rid, status: 'running',
      running: true, process: true, canControl: true }, location.origin);
  }, { rid, selector });
  await page.locator(selector + ':enabled').waitFor();
  const check = async () => {
    assert.equal(await frame.evaluate(() => window.holdMessages), 0);
    assert.deepEqual(posts, []);
  };
  await feedback(page, selector, name, { sizes, text, check });
  if (live) {
    await interruptPost(page, selector, '/s/' + rid + '/interrupt', { response: { held: [] }, ready: check });
    assert.deepEqual(posts, ['/s/' + rid + '/interrupt']);
  } else {
    // Studio's retained frame replies "already idle" immediately. Observe
    // the pending state at delivery, before that reply reaches the parent.
    await iframe.evaluate(el => {
      function result(event) {
        if (event.source !== el.contentWindow || event.origin !== location.origin ||
            event.data?.wsCompanionCompact !== 'interrupt-result') return;
        window.holdReply = event.data;
        removeEventListener('message', result);
      }
      addEventListener('message', result);
    });
    await hold(page, selector, { ready: check });
    await page.waitForFunction(() => !!window.holdReply);
    assert.equal(await frame.evaluate(() => window.holdDisabled), true, selector + ' disabled during delegation');
    assert.equal(await page.evaluate(() => window.holdReply.ok), true);
    assert.deepEqual(posts, []);
  }
  await page.locator(selector + ':enabled').waitFor();
  assert.equal(await frame.evaluate(() => window.holdMessages), 1);

  // Drop just the child window. Keep the running header and its actual handler.
  await iframe.evaluate(el => el.remove());
  const state = { id: rid, status: 'idle', process: true, can_control: true };
  const agent = '/agents/' + rid;
  const hydrate = url => url.pathname === agent;
  await page.route(hydrate, route => route.fulfill({ json: state }));
  posts.length = 0;
  await page.locator(selector).click();
  await page.locator(warning).waitFor();
  await page.locator(selector).blur();
  await interruptPost(page, selector, agent + '/interrupt', {
    key: 'Space', response: state, ready: async () => assert.deepEqual(posts, []),
  });
  // With no agent service the Studio fixture skips rehydration and simply
  // re-enables the button. Messenger consumes the idle response directly.
  await page.locator(selector + ':enabled').waitFor({ state: 'attached' });
  if (live) assert.ok(await page.locator(selector).isHidden());
  assert.deepEqual(posts, [agent + '/interrupt']);
  page.off('request', watch);
  await page.unroute(hydrate);
}

module.exports = { desktop, phone, feedback, hold, busy, interruptPost, headerInterrupt };
