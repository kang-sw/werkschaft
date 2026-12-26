'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const base = process.argv[2];
const captures = process.env.WS_DOCKING_CAPTURES;
const fixture = fs.readFileSync(path.join(__dirname, 'global-docking-fixture.js'), 'utf8');

async function catalog(frame) {
  return frame.evaluate(async () => {
    const response = await fetch('/api/gallery/global-panels', { cache: 'no-store' });
    if (!response.ok) throw new Error('Catalog read failed ' + response.status);
    return (await response.json()).panels.map(({ id, kind, data }) => ({ id, kind, data }));
  });
}

// The outer Go budget can expire before Playwright's. Print each phase on
// entry and use the shared stall diagnostic for state that changes in-frame.
async function waitForDock(frame, label, ready) {
  console.log(label);
  await waitUntil(label, async () => {
    const state = await frame.evaluate(() => {
      const { current, counts } = window.dockingExample;
      const gallery = WsCards.gallery();
      return {
        rid: WsSessionState().rid, bound: WsCards.bound(), inert: gallery.inert,
        active: WsCards.activeGlobal(), host: current?.host.mode, counts,
        column: gallery.clientWidth, preferred: WsCards.galleryWidth(),
        rendered: current?.root.getBoundingClientRect().width, observed: current?.width,
        paused: document.documentElement.hasAttribute('data-animation-paused'),
      };
    });
    return { ok: ready(state), detail: JSON.stringify(state) };
  });
}

// Dispatch a real feed event on either side of each visibility boundary.
// An extra subscription, including one from an old controller, gets counted.
async function lease(frame, active) {
  await waitForDock(frame, 'producer lease ' + active, ({ counts }) => counts.resumed - counts.released === active);
  const c = await frame.evaluate(() => {
    const { counts, publish } = window.dockingExample;
    const before = counts.updates;
    publish();
    return { ...counts, delivered: counts.updates - before };
  });
  assert.equal(c.delivered, active);
  assert.equal(c.shown, c.resumed);
  assert.equal(c.hidden, c.released);
  return c;
}

async function exercise(browser, theme) {
  const context = await browser.newContext({
    viewport: { width: 2560, height: 960 }, locale: 'en-US', colorScheme: theme, reducedMotion: 'reduce',
  });
  applyDefaultTimeouts(context);
  await context.addCookies([{ name: 'ws_dashboard_theme', value: theme, url: base }]);
  const tab = await context.newPage();
  const errors = [], actions = [];
  tab.on('response', r => { if (r.status() >= 400) console.log('HTTP ' + r.status() + ' ' + r.url()); });
  const phase = (...args) => console.log(theme, ...args);
  function report(error) {
    console.error(theme, error);
    errors.push(error);
  }
  tab.on('pageerror', e => report(e.stack || e.message));
  tab.on('console', msg => {
    if (msg.type() !== 'error') return;
    const detail = msg.text() + ' ' + msg.location().url;
    if (/DockLifecycle|Global docking/.test(msg.text())) report(detail);
    else console.error(theme, detail);
  });
  const panelRequest = req => new URL(req.url()).pathname === '/api/gallery/global-panels';
  tab.on('request', req => {
    if (panelRequest(req) && req.method() === 'POST') {
      const { action, id } = req.postDataJSON();
      actions.push(action);
      phase('panel write', action, id);
    }
  });
  tab.on('response', res => {
    if (res.status() >= 500 || (panelRequest(res.request()) && !res.ok())) {
      report(res.status() + ' ' + res.url());
    } else if (panelRequest(res.request()) && res.request().method() === 'POST') {
      phase('panel reply', res.status());
    }
  });
  tab.on('requestfailed', req => {
    if (panelRequest(req)) report(req.url() + ' ' + req.failure().errorText);
  });
  async function capture(name) {
    if (captures) await tab.screenshot({ path: path.join(captures, theme + '-' + name + '.png') });
  }

  phase('mount session');
  await tab.goto(base + '/s/livesession', { waitUntil: 'domcontentloaded' });
  const host = tab.locator('iframe.sframe.on');
  await host.waitFor();
  const frame = await (await host.elementHandle()).contentFrame();
  await frame.waitForFunction(() => window.WsCards?.bound() && WsCards.gallery() &&
    !window.wsDashboardBooting && typeof window.wsCanSwapSession === 'function');
  assert.equal(await frame.locator('html').getAttribute('data-theme'), theme);
  assert.equal(await frame.evaluate(() => typeof WsCards.registerGlobalTarget), 'function');
  await frame.evaluate(fixture);
  await frame.evaluate(() => WsCards.open('scratchpad', { title: 'Session notes', text: '' }).pin(true));

  phase('open global picker');
  const plus = frame.locator('#bgal .gal-plus');
  const field = plus.locator('button[data-launch]').filter({ hasText: 'Field notes' });
  await frame.locator('#bgal .gal-dot.empty').click();
  await frame.locator('#bgal .gal-plus[data-active]').waitFor();
  const globalTarget = plus.locator('.gl-target-btn[data-target="global"]:enabled');
  await globalTarget.press('Enter');
  assert.equal(await globalTarget.getAttribute('aria-checked'), 'true');
  await field.waitFor();
  await field.focus();
  await capture('picker');
  phase('press Enter on Field notes');
  await field.press('Enter');
  // The launcher clears data-busy when its async action settles, including
  // rejection or rollback. Check the write before waiting on visibility.
  phase('wait for picker completion', actions);
  await field.and(plus.locator('button:enabled:not([data-busy])')).waitFor({ state: 'attached' });
  const launched = await catalog(frame);
  phase('picker settled', actions, launched, await frame.evaluate(() => dockingExample.counts));
  assert.deepEqual(actions, ['add'], 'keyboard launch must add exactly one panel');
  assert.equal(launched.length, 1);
  const [{ id }] = launched;
  const record = (store, panelID = id) => [{ id: panelID, kind: 'tracker', data: { store_id: store } }];
  assert.deepEqual(launched, record('Field'));
  assert.equal(await frame.evaluate(() => WsCards.activeGlobal()), id);
  const initial = await lease(frame, 1);
  assert.deepEqual(await catalog(frame), record('Field'));
  phase('verify draft focus and scroll');
  const original = await frame.evaluateHandle(() => {
    const view = window.dockingExample.current;
    return { view, root: view.root, editor: document.activeElement };
  });
  const editor = frame.getByRole('textbox', { name: 'Field notes draft' });
  assert.ok(await editor.evaluate(el => el === document.activeElement), 'keyboard launch focuses the draft');
  await editor.fill('Keep this draft');
  const list = frame.locator('.example-notes [data-store="Field"] ol');
  assert.equal(await list.evaluate(el => { el.scrollTop = 137; return el.scrollTop; }), 137);

  // Account for the rail and card chrome using the live gallery measurements.
  assert.ok(await frame.evaluate(() => WsCards.isFourCol()), 'gallery must be in column mode');
  await waitForDock(frame, 'initial notebook measurement', state =>
    state.observed > 0 && Math.round(state.observed) === Math.round(state.rendered));
  for (const width of [350, 540, 640]) {
    phase('resize notebook', width);
    const pref = await frame.evaluate(width => {
      const column = WsCards.gallery().getBoundingClientRect().width;
      const current = dockingExample.current.root.getBoundingClientRect().width;
      const requested = Math.round(width + column - current);
      localStorage.setItem('ws.dashboard.bgal.w', String(requested));
      WsCards.relayout({ syncPrefs: true });
      return { requested, applied: WsCards.galleryWidth() };
    }, width);
    assert.equal(pref.applied, pref.requested, 'gallery reloaded the column preference');
    await waitForDock(frame, 'notebook width ' + width + ' in column ' + pref.requested, state =>
      Math.round(state.rendered) === width && Math.round(state.observed) === width);
    const layout = await editor.evaluate(el => {
      const pane = el.parentElement, root = pane.parentElement;
      return [Math.round(root.getBoundingClientRect().width), pane.scrollWidth <= pane.clientWidth,
        el.getBoundingClientRect().top === pane.querySelector('ol').getBoundingClientRect().top];
    });
    assert.deepEqual(layout, [width, true, width === 640]);
    await capture('docked-' + width);
  }

  const sessionDot = frame.locator('#bgal .gal-dot.page').first();
  const globalDot = frame.locator(`#bgal .gal-dot.global[data-global="${id}"]`);
  for (let i = 0; i < 3; i++) {
    phase('switch to session and back', i + 1);
    await sessionDot.click();
    await lease(frame, 0);
    assert.equal(await frame.evaluate(() => WsCards.activeGlobal()), null);
    await globalDot.click();
    await lease(frame, 1);
  }
  assert.equal((await lease(frame, 1)).shown, initial.shown + 3);

  for (const rid of ['livepeer', 'livesession']) {
    const before = await lease(frame, 1);
    phase('warm swap', rid);
    // bindSession changes the id before the deferred mount hooks have run.
    const reply = await tab.evaluate(rid => new Promise(resolve => {
      const target = document.querySelector('iframe.sframe.on').contentWindow;
      function onSwap({ source, origin, data }) {
        if (source !== target || origin !== location.origin || data?.wsShell !== 'swapped' || data.rid !== rid) return;
        window.removeEventListener('message', onSwap);
        resolve(data);
      }
      window.addEventListener('message', onSwap);
      target.postMessage({ wsShell: 'swap', rid, path: '/s/' + rid, hash: '', anchor: '' }, location.origin);
    }), rid);
    assert.equal(reply.ok, true, reply.reason);
    await waitForDock(frame, 'remount ' + rid, state => state.rid === rid && state.bound && !state.inert &&
      state.active === id && state.counts.hidden > before.hidden);
    await lease(frame, 1);
    assert.ok(await original.evaluate(({ view, root }) => view === dockingExample.current && view.root === root));
  }

  // The second store updates this same persisted singleton in place.
  phase('switch stores');
  const select = i => frame.evaluate(i => WsCards.focusOrCreateGlobal(dockingExample.notes[i]), i);
  assert.ok(await select(1));
  assert.deepEqual(await catalog(frame), record('Studio'));
  await frame.getByRole('textbox', { name: 'Studio notes draft' }).fill('Independent');
  assert.ok(await select(0));
  assert.deepEqual(await catalog(frame), record('Field'));
  assert.deepEqual(actions, ['add', 'update', 'update']);
  await editor.evaluate(el => el.setSelectionRange(2, 9, 'backward'));

  async function checkOwner(mode, focus) {
    const c = await lease(frame, 1);
    assert.equal(c.mounted, 1);
    assert.equal(c.unmounted, 0);
    const state = await original.evaluate(({ view, root, editor }) => {
      const inCard = !!root.closest('#bgal .gal-global-page[data-active]');
      return {
        same: view === dockingExample.current && root === view.root && root.contains(editor),
        host: inCard ? 'global' : root.closest('.example-drawer') ? 'drawer' : 'missing',
        focus: document.activeElement === editor ? 'draft' : document.activeElement === view.move ? 'button' : 'lost',
        draft: editor.value, selection: [editor.selectionStart, editor.selectionEnd, editor.selectionDirection],
        anchor: editor.parentElement.querySelector('ol').scrollTop,
      };
    });
    assert.deepEqual(state, { same: true, host: mode, focus, draft: 'Keep this draft', selection: [2, 9, 'backward'], anchor: 137 });
    assert.equal(await frame.locator('.example-notes').count(), 1);
    assert.equal(await frame.locator('.example-drawer').count(), Number(mode === 'drawer'));
  }

  await checkOwner('global', 'draft');
  phase('composition guard');
  await editor.dispatchEvent('compositionstart');
  assert.equal(await frame.evaluate(() => WsCards.floatGlobal(dockingExample.notes[0])), false);
  await editor.dispatchEvent('compositionend');
  await checkOwner('global', 'draft');
  for (const focus of ['draft', 'button']) {
    for (const mode of ['drawer', 'global']) {
      phase('transfer to', mode, 'with focus on', focus);
      const floating = mode === 'drawer';
      if (focus === 'draft') {
        assert.ok(await frame.evaluate(name => WsCards[name](dockingExample.notes[0]), floating ? 'floatGlobal' : 'dockGlobal'));
      } else {
        await frame.locator('.example-notes button').press('Enter');
        assert.ok(await frame.evaluate(() => dockingExample.current.pending));
      }
      await checkOwner(mode, focus);
      const currentID = await frame.evaluate(() => WsCards.activeGlobal());
      assert.deepEqual(await catalog(frame), floating ? [] : record('Field', currentID));
      if (floating && focus === 'draft') await capture('floating');
    }
  }
  await original.dispose();

  phase('withdraw Field notes');
  const retained = await catalog(frame);
  await frame.evaluate(() => dockingExample.withdraw());
  const unavailable = frame.locator('#bgal .gal-global-page[data-active] .gal-global-unavail');
  await unavailable.waitFor();
  assert.equal(await unavailable.getAttribute('data-reason'), 'unavailable');
  assert.equal((await lease(frame, 0)).unmounted, 1);
  assert.equal(await field.count(), 0);
  assert.deepEqual(await catalog(frame), retained);
  await capture('unavailable');
  phase('restore Field notes');
  await frame.evaluate(() => dockingExample.restore());
  assert.equal((await lease(frame, 1)).mounted, 2);
  assert.equal(await field.count(), 1);
  assert.equal(await frame.locator('.example-notes').count(), 1);
  assert.deepEqual(await catalog(frame), retained);
  phase('remove Field notes');
  assert.ok(await frame.evaluate(() => WsCards.removeGlobalPanel(dockingExample.notes[0])));
  const final = await lease(frame, 0);
  assert.equal(final.unmounted, 2);
  assert.equal(await frame.locator('.example-notes, .example-drawer, #bgal .gal-global-page').count(), 0);
  assert.deepEqual(await catalog(frame), []);
  assert.deepEqual(actions, ['add', 'update', 'update', 'remove', 'add', 'remove', 'add', 'remove']);

  phase('unknown kind custom-widget');
  const customTitle = 'Custom Widget';
  const customData = {
    target_id: 'custom-a',
    extras: { nested: { unknown: [1, true, null, 'value'] } },
  };
  const beforeUnknownActions = actions.length;
  const addedCustom = await frame.evaluate(async ({ title, data }) => {
    const res = await fetch('/api/gallery/global-panels', {
      method: 'POST',
      credentials: 'same-origin',
      cache: 'no-store',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ action: 'add', kind: 'custom-widget', title, data }),
    });
    if (!res.ok) throw new Error('Custom widget add failed ' + res.status);
    return (await res.json()).panel;
  }, { title: customTitle, data: customData });
  assert.equal(addedCustom.kind, 'custom-widget');
  assert.equal(addedCustom.title, customTitle);
  assert.deepEqual(addedCustom.data, customData);
  const customId = addedCustom.id;
  const customDot = frame.locator(`#bgal .gal-dot.global[data-global="${customId}"]`);
  await customDot.waitFor();
  await customDot.click();
  const customPage = frame.locator(`#bgal .gal-global-page[data-global="${customId}"][data-active]`);
  await customPage.waitFor();
  const customUnavail = customPage.locator('.gal-global-unavail');
  await customUnavail.waitFor({ state: 'visible' });
  assert.equal(await customUnavail.getAttribute('data-reason'), 'unavailable');
  assert.ok((await customUnavail.locator('.gal-global-unavail-t').textContent()).trim().length > 0);
  await frame.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
  assert.deepEqual(actions.slice(beforeUnknownActions), ['add']);
  assert.deepEqual(await catalog(frame), [{ id: customId, kind: 'custom-widget', data: customData }]);

  phase('reload custom-widget');
  await tab.reload({ waitUntil: 'domcontentloaded' });
  let reloadedFrame = null;
  await waitUntil('reloaded session frame ready', async () => {
    const h = await tab.locator('iframe.sframe.on').elementHandle();
    const f = h && await h.contentFrame();
    if (!f || f.isDetached()) return false;
    const ok = await f.evaluate(() => !!(window.WsCards?.bound() && WsCards.gallery() &&
      !window.wsDashboardBooting && typeof window.wsCanSwapSession === 'function')).catch(() => false);
    if (!ok) return false;
    reloadedFrame = f;
    return true;
  });
  const reloadedDot = reloadedFrame.locator(`#bgal .gal-dot.global[data-global="${customId}"]`);
  await reloadedDot.waitFor();
  await reloadedDot.click();
  const reloadedPage = reloadedFrame.locator(`#bgal .gal-global-page[data-global="${customId}"][data-active]`);
  await reloadedPage.waitFor();
  const reloadedUnavail = reloadedPage.locator('.gal-global-unavail');
  await reloadedUnavail.waitFor({ state: 'visible' });
  assert.equal(await reloadedUnavail.getAttribute('data-reason'), 'unavailable');
  assert.ok((await reloadedUnavail.locator('.gal-global-unavail-t').textContent()).trim().length > 0);
  await reloadedFrame.waitForFunction(() =>
    performance.getEntriesByType('resource').some(e => e.name.includes('/api/gallery/global-panels') && e.responseEnd > 0)
  );
  await reloadedFrame.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
  assert.deepEqual(actions.slice(beforeUnknownActions), ['add']);
  assert.deepEqual(await catalog(reloadedFrame), [{ id: customId, kind: 'custom-widget', data: customData }]);
  const reloadedPanel = await reloadedFrame.evaluate(async id => {
    const res = await fetch('/api/gallery/global-panels', { cache: 'no-store' });
    if (!res.ok) throw new Error('Catalog read failed ' + res.status);
    return (await res.json()).panels.find(p => p.id === id) || null;
  }, customId);
  assert.equal(reloadedPanel.id, customId);
  assert.equal(reloadedPanel.kind, 'custom-widget');
  assert.equal(reloadedPanel.title, customTitle);
  assert.deepEqual(reloadedPanel.data, customData);

  phase('cleanup custom-widget');
  await reloadedPage.locator('button.bc-close').click();
  await waitUntil('custom-widget cleaned up', async () => {
    const count = await reloadedDot.count();
    const panels = await catalog(reloadedFrame);
    return { ok: count === 0 && panels.length === 0, detail: JSON.stringify({ count, panels }) };
  });
  assert.deepEqual(actions.slice(beforeUnknownActions), ['add', 'remove']);
  assert.deepEqual(errors, []);
  console.log(theme, '350/540/640px, warm A/B/A, Float/Dock, recovery, unknown-kind reload', actions, final);
  await context.close();
}

(async () => {
  const browser = await chromium.launch();
  try {
    for (const theme of ['dark', 'light']) await exercise(browser, theme);
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
