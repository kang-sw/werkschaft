// Run by TestCompanionMessengerLevelBrowser (argv: base, shots dir, mode).
// mode "messenger": the Messenger-only host; "avatar-nopack": the avatar stage
// with no pack. Neither may load the VRM runtime or create a canvas; the
// messenger level also never posts focus nor activates a frame's companion
// gate. The Variant A entry's three places are measured against the ticket's
// geometry, and every state is captured in dark and light.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, shots, mode] = process.argv.slice(2);
const messenger = mode === 'messenger';

const near = (a, b, tol, label) => assert.ok(Math.abs(a - b) <= tol, `${label}: ${a} vs ${b} (±${tol})`);

async function run(browser, theme, counters) {
  const context = await browser.newContext({ viewport: { width: 1680, height: 900 }, colorScheme: theme });
  await context.addInitScript(() => {
    const T = (() => { try { return window.top; } catch (_) { return window; } })();
    const bump = key => { try { T[key] = (T[key] || 0) + 1; } catch (_) { /* cross-origin */ } };
    const orig = HTMLCanvasElement.prototype.getContext;
    HTMLCanvasElement.prototype.getContext = function (kind, ...rest) {
      if (/webgl/i.test(String(kind))) bump('__wsGl');
      return orig.call(this, kind, ...rest);
    };
    window.addEventListener('message', e => {
      const d = e.data;
      if (d && d.wsShell === 'companion-gate' && d.active) bump('__wsGate');
    }, true);
    if (self !== top) return;
    const workers = navigator.serviceWorker;
    if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
  });
  const blocked = [];
  await context.route('**/*', route => {
    const url = new URL(route.request().url());
    if (url.origin !== base) { blocked.push(url.href); return route.abort(); }
    return route.continue();
  });
  context.on('request', r => {
    const u = r.url();
    if (u.includes('companion-vrm-runtime')) counters.runtime.push(u);
    if (u.endsWith('/api/companion/focus') && r.method() === 'POST') counters.focus.push(r.postData() || '');
  });
  const page = await context.newPage();
  const errors = [], consoleErrors = [], failedUrls = [];
  page.on('pageerror', e => errors.push(e.message));
  page.on('console', m => { if (m.type() === 'error') consoleErrors.push(m.text()); });
  page.on('response', r => { if (r.status() >= 400) failedUrls.push(r.status() + ' ' + r.url()); });

  await page.goto(base + '/s/livesession');
  await page.frameLocator('.sframe.on').locator('#grid').waitFor();
  await page.locator('#companion-narrow-entry').waitFor({ state: 'visible' }).catch(error => {
    console.error(JSON.stringify({ errors, consoleErrors, failedUrls }));
    throw error;
  });
  await page.waitForTimeout(400);

  const shot = async (name, clip) => {
    if (!shots) return;
    fs.mkdirSync(shots, { recursive: true });
    await page.screenshot({ path: path.join(shots, `${theme}-${name}.png`), ...(clip ? { clip } : {}) });
  };
  const probe = () => page.evaluate(() => {
    const r = el => { if (!el) return null; const b = el.getBoundingClientRect(); return { left: b.left, top: b.top, right: b.right, bottom: b.bottom, width: b.width, height: b.height }; };
    const entry = document.querySelector('#companion-narrow-entry');
    const box = document.querySelector('.ws-companion-entry');
    const slot = document.querySelector('#rail-companion-slot');
    const gear = document.querySelector('.ws-companion-entry-gear:not(.ws-companion-remote)');
    const remote = document.querySelector('.ws-companion-entry .ws-companion-remote');
    const badge = entry?.querySelector('.ws-companion-unread') || null;
    const tip = document.querySelector('.ws-companion-fab-tip');
    const pop = document.querySelector('#companion-messenger');
    const frame = document.querySelector('.sframe.on');
    const fb = frame ? frame.getBoundingClientRect() : null;
    const inner = frame ? (() => { try { return frame.contentDocument; } catch (_) { return null; } })() : null;
    const fr = sel => {
      if (!inner || !fb) return null;
      const el = inner.querySelector(sel);
      if (!el) return null;
      const cs = inner.defaultView?.getComputedStyle(el);
      if (cs && (cs.display === 'none' || cs.visibility === 'hidden')) return null;
      const b = el.getBoundingClientRect();
      if (!(b.width > 0) || !(b.height > 0)) return null;
      return { left: b.left + fb.left, top: b.top + fb.top, right: b.right + fb.left, bottom: b.bottom + fb.top, width: b.width, height: b.height };
    };
    const docs = [document, ...[...document.querySelectorAll('iframe')].map(f => { try { return f.contentDocument; } catch (_) { return null; } }).filter(Boolean)];
    return {
      vw: innerWidth, vh: innerHeight,
      toph: parseFloat(getComputedStyle(document.documentElement).getPropertyValue('--toph')) || 36,
      place: box?.dataset.place || '',
      inSlot: !!(slot && box && slot.contains(box)),
      entries: document.querySelectorAll('#companion-narrow-entry').length,
      popups: document.querySelectorAll('#companion-messenger').length,
      stages: document.querySelectorAll('.ws-companion').length,
      // The session frame's conversation-motion overlay is a 2D canvas of its
      // own (dashboard-conv-motion.js); every other canvas counts.
      canvases: docs.flatMap(d => [...d.querySelectorAll('canvas:not(.d-conv-motion-canvas)')]).map(c => c.className || c.parentElement?.className || 'canvas'),
      entry: r(entry), slot: slot && !slot.hidden ? r(slot) : null,
      rightBoard: fr('#bcol'),
      composer: fr('.composer'),
      bottomBar: r(document.querySelector('#shell-bottom')),
      slotDisplay: slot ? getComputedStyle(slot).display : 'missing',
      entryBg: entry ? getComputedStyle(entry).backgroundColor : '',
      entryBorder: entry ? getComputedStyle(entry).borderTopWidth : '',
      gearOpacity: gear ? parseFloat(getComputedStyle(gear).opacity) : -1,
      gearDisplay: gear ? getComputedStyle(gear).display : 'missing',
      remoteDisplay: remote ? getComputedStyle(remote).display : 'missing',
      badgeHidden: badge ? badge.hidden : true,
      badgeText: badge ? badge.textContent : '',
      tipOpacity: tip ? parseFloat(getComputedStyle(tip).opacity) : -1,
      tipText: tip?.textContent || '',
      expanded: entry?.getAttribute('aria-expanded'),
      label: entry?.getAttribute('aria-label'),
      open: !!pop && !pop.classList.contains('is-closed'),
      popup: r(pop),
      brainSrc: pop?.querySelector('iframe.ws-cm-frame')?.getAttribute('src') || '',
      gl: window.__wsGl || 0,
      gate: window.__wsGate || 0
    };
  });
  const toggle = async open => {
    const cur = await probe();
    const covered = !open && cur.open && cur.popup && cur.entry &&
      cur.popup.left < cur.entry.right && cur.entry.left < cur.popup.right &&
      cur.popup.top < cur.entry.bottom && cur.entry.top < cur.popup.bottom;
    if (covered) await page.locator('#companion-messenger [data-action="close-messenger"]').click();
    else await page.locator('#companion-narrow-entry').click();
    if (open) await page.locator('#companion-messenger:not(.is-closed)').waitFor();
    else await page.waitForFunction(() => document.querySelector('#companion-messenger').classList.contains('is-closed'));
    await page.waitForTimeout(350);
    return probe();
  };
  const inside = (p, b, label) => assert.ok(b.left >= 0 && b.top >= 0 && b.right <= p.vw + 0.5 && b.bottom <= p.vh + 0.5, label + ' inside the viewport ' + JSON.stringify(b));
  const out = {};

  if (messenger) {
    const railHTML = await page.locator('#r-rail').innerHTML();
    for (const stageScene of ['off', 'meadow']) {
      await page.evaluate(stageScene => {
        document.dispatchEvent(new CustomEvent('ws-companion-config', {
          detail: { ...window.wsCompanionConfig, level: 'messenger', enabled: true, stageScene, windowMode: 'menu-full' }
        }));
      }, stageScene);
      await page.locator('#companion-narrow-entry').waitFor({ state: 'visible' });
      for (const open of [false, true]) {
        if (open) await toggle(true);
        await page.evaluate(railHTML => {
          const region = document.querySelector('#r-rail');
          const clone = document.createElement('div');
          clone.innerHTML = railHTML;
          clone.querySelector('.ws-companion-entry')?.remove();
          const slot = clone.querySelector('#rail-companion-slot');
          slot.replaceChildren();
          slot.hidden = true;
          delete slot.dataset.companionEntry;
          const rail = document.querySelector('#rail');
          rail.removeAttribute('data-companion-dock');
          rail.style.removeProperty('--companion-slot');
          // Match the rail region swap: replace its children, then notify the companion.
          region.replaceChildren(...clone.childNodes);
          window.WsCompanion.railSwapped();
        }, railHTML);
        await page.waitForFunction(() => {
          const slot = document.querySelector('#rail-companion-slot');
          const entry = document.querySelector('#companion-narrow-entry');
          const rect = entry?.getBoundingClientRect();
          return slot && !slot.hidden && slot.contains(entry) && rect.width > 0 && rect.height > 0 &&
            entry.closest('.ws-companion-entry').dataset.place === 'rail' &&
            document.querySelector('#rail').dataset.companionDock === 'rail-slot';
        });
        if (open) await page.waitForFunction(() => {
          const popup = document.querySelector('#companion-messenger').getBoundingClientRect();
          const slot = document.querySelector('#rail-companion-slot').getBoundingClientRect();
          return popup.left >= slot.right;
        });
        const state = await probe();
        assert.equal(state.open, open, `${stageScene}: rail replacement preserves popup state`);
        if (open) {
          inside(state, state.popup, `${stageScene} swapped popup`);
          assert.ok(state.popup.left >= state.slot.right, 'popup remains beside the new slot');
          await toggle(false);
        }
      }
    }
    // Start the original stage-free geometry checks with a fresh page.
    await page.reload();
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    await page.locator('#companion-narrow-entry').waitFor({ state: 'visible' });
  }

  await page.mouse.move(900, 300);
  await page.waitForFunction(() => {
    const gear = document.querySelector('.ws-companion-entry-gear');
    const tip = document.querySelector('.ws-companion-fab-tip');
    return gear && tip && parseFloat(getComputedStyle(gear).opacity) < 0.3 &&
      parseFloat(getComputedStyle(tip).opacity) === 0;
  });

  // Wide >= 1600px, rail expanded: the ~58px rail footer, icon left, gear beside it.
  let p = await probe();
  assert.equal(p.place, 'rail', `${theme} wide: the entry rides the rail footer`);
  assert.equal(p.inSlot, true, `${theme} wide: inside #rail-companion-slot`);
  assert.ok(p.slot, `${theme} wide: the slot shows`);
  near(p.slot.height, 58, 1, `${theme} wide: compact footer height`);
  near(p.entry.width, 44, 0.5, `${theme} wide: 44px icon`);
  near(p.entry.height, 44, 0.5, `${theme} wide: 44px icon`);
  near(p.entry.left, p.slot.left + 12, 1, `${theme} wide: icon aligned left`);
  near(p.entry.bottom, p.slot.bottom - 8, 1, `${theme} wide: icon sits 8px off the footer's foot`);
  assert.equal(p.entryBorder, '0px', 'borderless');
  assert.ok(p.gearOpacity > 0 && p.gearOpacity < 0.3, `${theme} wide: the gear rests quiet (${p.gearOpacity})`);
  assert.equal(p.tipOpacity, 0, 'tooltip hidden at rest');
  assert.equal(p.expanded, 'false');
  out.wide = p;
  await shot('wide-closed');
  await shot('wide-closed-crop', { x: 0, y: Math.max(0, p.slot.top - 90), width: 320, height: Math.min(p.vh, p.slot.bottom + 34) - Math.max(0, p.slot.top - 90) });
  await page.hover('#companion-narrow-entry');
  await page.waitForTimeout(300);
  const hover = await probe();
  assert.ok(hover.gearOpacity > 0.6, `${theme} wide hover: the gear is revealed (${hover.gearOpacity})`);
  assert.ok(hover.tipOpacity > 0.9, `${theme} wide hover: the tooltip shows`);
  assert.ok(hover.tipText.length > 0, 'the tooltip names the action');
  await shot('wide-hover-crop', { x: 0, y: Math.max(0, p.slot.top - 90), width: 320, height: Math.min(p.vh, p.slot.bottom + 34) - Math.max(0, p.slot.top - 90) });
  p = await toggle(true);
  assert.equal(p.open, true, `${theme} wide: the entry opens the messenger`);
  assert.equal(p.expanded, 'true');
  assert.equal(p.brainSrc, '/s/boardsession?frame=1&compact=1', 'the ready Brain frame mounts');
  assert.ok(p.popup.left >= p.slot.right, `${theme} wide: the popup opens beside the rail`);
  near(p.popup.width, 360, 1, 'popup width');
  near(p.popup.height, 540, 1, 'popup height');
  inside(p, p.popup, `${theme} wide popup`);
  await page.mouse.move(900, 300);
  await page.waitForTimeout(250);
  await shot('wide-open');

  if (messenger && theme === 'dark') {
    // A daemon-side Brain handoff reaches the open popup over SSE.
    console.log('@@handoff livesession');
    await page.waitForFunction(() => document.querySelector('#companion-messenger iframe.ws-cm-frame')?.getAttribute('src') === '/s/livesession?frame=1&compact=1', null, { timeout: 20000 });
    out.handoff = (await probe()).brainSrc;
    // Reset the daemon through the wrapper before the next theme reuses it.
    console.log('@@handoff boardsession');
    await page.waitForFunction(() => document.querySelector('#companion-messenger iframe.ws-cm-frame')?.getAttribute('src') === '/s/boardsession?frame=1&compact=1', null, { timeout: 20000 });
  }
  p = await toggle(false);
  assert.equal(p.open, false, `${theme} wide: a second click closes it`);

  // Collapsed rail at 1680 (the shell's own Ctrl+` toggle): the collapsed
  // rail beats the wide viewport.
  const toggleRail = async collapsed => {
    await page.evaluate(() => document.activeElement?.blur?.());
    await page.keyboard.press('Control+Backquote');
    await page.waitForFunction(want => (document.documentElement.getAttribute('data-rail-collapsed') === 'true') === want, collapsed, { timeout: 5000 });
    await page.waitForTimeout(350);
  };
  await page.mouse.move(900, 300);
  await toggleRail(true);
  p = await probe();
  assert.equal(p.place, 'float', `${theme} 1680 collapsed: floating launcher`);
  assert.ok(p.rightBoard, `${theme} 1680 collapsed: right board measured`);
  assert.ok(p.entry.left >= p.rightBoard.left && p.entry.left <= p.rightBoard.left + 40, `${theme} 1680 collapsed: lower-left of right board ${JSON.stringify({ entry: p.entry, board: p.rightBoard })}`);
  assert.ok(p.bottomBar && p.entry.bottom <= p.bottomBar.top, `${theme} 1680 collapsed: above bottom bar`);
  assert.equal(p.gearDisplay, 'none', `${theme} 1680 collapsed: gear hidden in float`);
  if (p.remoteDisplay !== 'missing') assert.equal(p.remoteDisplay, 'none', `${theme} 1680 collapsed: remote hidden in float`);
  await shot('collapsed-closed');
  await toggleRail(false);

  // Mid 1100-1599px: the rail is a drawer; floating launcher starts at lower-left of right board.
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.waitForTimeout(400);
  p = await probe();
  assert.equal(p.place, 'float', `${theme} 1280: floating launcher`);
  assert.ok(p.rightBoard, `${theme} 1280: right board measured`);
  assert.ok(p.entry.left >= p.rightBoard.left && p.entry.left <= p.rightBoard.left + 40, `${theme} 1280: lower-left of right board ${JSON.stringify({ entry: p.entry, board: p.rightBoard })}`);
  assert.ok(p.bottomBar && p.entry.bottom <= p.bottomBar.top, `${theme} 1280: above bottom bar`);
  assert.equal(p.gearDisplay, 'none', 'the gear rides only the rail footer');
  if (p.remoteDisplay !== 'missing') assert.equal(p.remoteDisplay, 'none', 'the remote toggle rides only the rail footer');
  out.mid = p;
  await shot('mid-closed');
  await shot('mid-closed-crop', { x: 0, y: p.vh - 140, width: 300, height: 140 });
  p = await toggle(true);
  assert.equal(p.open, true);
  assert.ok(p.popup.bottom <= p.entry.top + 1, `${theme} 1280: popup opens above the lower-left launcher`);
  inside(p, p.popup, `${theme} mid popup`);
  await page.mouse.move(900, 200);
  await page.waitForTimeout(250);
  await shot('mid-open');
  p = await toggle(false);
  assert.equal(p.open, false);

  // Mobile < 1100px: floating launcher starts lower-left above the composer; <=640px popup uses mobile sheet.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.waitForTimeout(400);
  p = await probe();
  assert.equal(p.place, 'float', `${theme} 390: floating launcher`);
  assert.ok(p.composer, `${theme} 390: composer measured`);
  near(p.entry.left, p.composer.left, 4, `${theme} 390: aligned to left edge of composer`);
  assert.ok(p.entry.bottom <= p.composer.top, `${theme} 390: above the composer ${JSON.stringify({ entry: p.entry, composer: p.composer })}`);
  assert.equal(p.gearDisplay, 'none', `${theme} 390: gear hidden in float`);
  if (p.remoteDisplay !== 'missing') assert.equal(p.remoteDisplay, 'none', `${theme} 390: remote hidden in float`);
  out.mobile = p;
  await shot('mobile-closed');
  p = await toggle(true);
  assert.equal(p.open, true);
  near(p.popup.left, 12, 1, 'mobile popup left');
  near(p.vw - p.popup.right, 12, 1, 'mobile popup right');
  near(p.popup.top, p.toph + 60, 2, 'mobile popup preserves mobile sheet top inset');
  near(p.vh - p.popup.bottom, 38, 1, 'mobile popup ends above #shell-bottom');
  await shot('mobile-open');
  p = await toggle(false);

  if (messenger && theme === 'dark') {
    // Runtime level switches tear down and remount cleanly.
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.evaluate(() => {
      const cfg = window.wsCompanionConfig;
      document.dispatchEvent(new CustomEvent('ws-companion-config', { detail: { ...cfg, level: 'off', enabled: false } }));
    });
    await page.waitForTimeout(200);
    p = await probe();
    assert.deepEqual([p.entries, p.popups, p.stages], [0, 0, 0], 'off removes the entry and the popup');
    await page.evaluate(() => {
      const cfg = window.wsCompanionConfig;
      document.dispatchEvent(new CustomEvent('ws-companion-config', { detail: { ...cfg, level: 'messenger', enabled: true } }));
    });
    await page.waitForTimeout(300);
    p = await probe();
    assert.deepEqual([p.entries, p.popups, p.stages], [1, 1, 0], 'messenger mounts exactly one entry and one popup, no stage');
    p = await toggle(true);
    assert.equal(p.open, true, 'the remounted entry still opens the messenger');
    p = await toggle(false);
  }

  p = await probe();
  if (messenger) {
    assert.equal(p.stages, 0, 'the messenger level builds no VRM stage');
    assert.equal(p.gate, 0, 'companion-gate never goes active in a frame');
  }
  assert.deepEqual(p.canvases, [], 'no companion canvas in any document');
  assert.equal(p.gl, 0, 'no WebGL context');

  const appFailedUrls = failedUrls.filter(u => !u.includes('/tracker/stores'));
  const trackerMissing = failedUrls.length - appFailedUrls.length;
  const appConsoleErrors = consoleErrors.filter(msg => !(trackerMissing > 0 && msg.includes('Failed to load resource') && msg.includes('404')));
  assert.deepEqual(blocked, [], 'no external requests left the daemon');
  assert.deepEqual(errors, [], `${theme}: zero page errors`);
  assert.deepEqual(appFailedUrls, [], `${theme}: zero failed requests`);
  assert.deepEqual(appConsoleErrors, [], `${theme}: zero console errors`);
  await context.close();
  return out;
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  const counters = { runtime: [], focus: [] };
  try {
    const dark = await run(browser, 'dark', counters);
    const light = await run(browser, 'light', counters);
    assert.deepEqual(counters.runtime, [], 'zero companion-vrm-runtime.mjs requests');
    if (messenger) assert.deepEqual(counters.focus, [], 'zero /api/companion/focus POSTs with director agent');
    if (messenger) assert.equal(dark.handoff, '/s/livesession?frame=1&compact=1', 'the handoff swapped the Brain frame');
    console.log(`companion ${mode} level browser: ok`, JSON.stringify({ focusPosts: counters.focus.length, runtime: counters.runtime.length, dark: { wide: dark.wide.entry, mid: dark.mid.entry, mobile: dark.mobile.entry, handoff: dark.handoff }, light: { wide: light.wide.entry } }));
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exit(1); });
