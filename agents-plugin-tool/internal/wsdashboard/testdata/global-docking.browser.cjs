'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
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

// Dispatch a real feed event on either side of each visibility boundary.
// An extra subscription, including one from an old controller, gets counted.
async function lease(frame, active) {
  await frame.waitForFunction(n => {
    const c = window.dockingExample.counts;
    return c.resumed - c.released === n;
  }, active);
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
  tab.on('pageerror', e => errors.push(e.message));
  tab.on('console', msg => {
    if (msg.type() === 'error' && /DockLifecycle|Global docking/.test(msg.text())) errors.push(msg.text());
  });
  tab.on('request', req => {
    if (req.method() === 'POST' && new URL(req.url()).pathname === '/api/gallery/global-panels') {
      actions.push(req.postDataJSON().action);
    }
  });
  async function capture(name) {
    if (captures) await tab.screenshot({ path: path.join(captures, theme + '-' + name + '.png') });
  }

  await tab.goto(base + '/s/livesession', { waitUntil: 'domcontentloaded' });
  const host = tab.locator('iframe.sframe.on');
  await host.waitFor();
  const frame = await (await host.elementHandle()).contentFrame();
  await frame.waitForFunction(() => window.WsCards?.gallery() && window.wsCanSwapSession);
  assert.equal(await frame.locator('html').getAttribute('data-theme'), theme);
  assert.equal(await frame.evaluate(() => typeof WsCards.registerGlobalTarget), 'function');
  await frame.evaluate(fixture);
  await frame.evaluate(() => WsCards.open('scratchpad', { title: 'Session notes', text: '' }).pin(true));

  const plus = frame.locator('#bgal .gal-plus');
  const field = plus.locator('button[data-launch]').filter({ hasText: 'Field notes' });
  await frame.locator('#bgal .gal-dot.empty').click();
  await plus.locator('[data-target="global"].gl-target-btn:enabled').press('Enter');
  await field.waitFor();
  await field.focus();
  await capture('picker');
  await tab.keyboard.press('Enter');
  const initial = await lease(frame, 1);
  const [{ id }] = await catalog(frame);
  const record = (store, panelID = id) => [{ id: panelID, kind: 'tracker', data: { store_id: store } }];
  assert.deepEqual(await catalog(frame), record('Field'));
  const original = await frame.evaluateHandle(() => {
    const view = window.dockingExample.current;
    return { view, root: view.root, editor: document.activeElement };
  });
  const editor = frame.getByRole('textbox', { name: 'Field notes draft' });
  assert.ok(await editor.evaluate(el => el === document.activeElement), 'keyboard launch focuses the draft');
  await editor.fill('Keep this draft');
  await frame.locator('.example-notes [data-store="Field"] ol').evaluate(list => { list.scrollTop = 137; });

  // Account for the rail and card chrome using the live gallery measurements.
  for (const width of [350, 540, 640]) {
    await frame.evaluate(width => {
      const current = document.querySelector('.example-notes').getBoundingClientRect().width;
      localStorage.setItem('ws.dashboard.bgal.w', String(WsCards.galleryWidth() + width - current));
      WsCards.relayout({ syncPrefs: true });
    }, width);
    await frame.waitForFunction(width => Math.round(dockingExample.current.width) === width, width);
    const layout = await editor.evaluate(el => {
      const pane = el.parentElement, root = pane.parentElement;
      return [Math.round(root.getBoundingClientRect().width), pane.scrollWidth <= pane.clientWidth,
        el.getBoundingClientRect().top === pane.querySelector('ol').getBoundingClientRect().top];
    });
    assert.deepEqual(layout, [width, true, width === 640]);
    await capture('docked-' + width);
  }

  const sessionDot = frame.locator('#bgal .gal-dot.page').first();
  const globalDot = frame.locator('#bgal .gal-dot.global');
  for (let i = 0; i < 3; i++) {
    await sessionDot.click();
    await lease(frame, 0);
    assert.equal(await frame.evaluate(() => WsCards.activeGlobal()), null);
    await globalDot.click();
    await lease(frame, 1);
  }
  assert.equal((await lease(frame, 1)).shown, initial.shown + 3);

  for (const rid of ['livepeer', 'livesession']) {
    const before = await lease(frame, 1);
    await tab.evaluate(rid => {
      document.querySelector('iframe.sframe.on').contentWindow.postMessage(
        { wsShell: 'swap', rid, path: '/s/' + rid, hash: '', anchor: '' }, location.origin);
    }, rid);
    await frame.waitForFunction(({ rid, id, hidden }) => WsSessionState().rid === rid &&
      WsCards.activeGlobal() === id && dockingExample.counts.hidden > hidden, { rid, id, hidden: before.hidden });
    await lease(frame, 1);
    assert.ok(await original.evaluate(({ view, root }) => view === dockingExample.current && view.root === root));
  }

  // The second store updates this same persisted singleton in place.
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
  await editor.dispatchEvent('compositionstart');
  assert.equal(await frame.evaluate(() => WsCards.floatGlobal(dockingExample.notes[0])), false);
  await editor.dispatchEvent('compositionend');
  await checkOwner('global', 'draft');
  for (const focus of ['draft', 'button']) {
    for (const mode of ['drawer', 'global']) {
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

  const retained = await catalog(frame);
  await frame.evaluate(() => dockingExample.withdraw());
  await frame.locator('#bgal .gal-global-page[data-active] .gal-global-unavail').waitFor();
  assert.equal((await lease(frame, 0)).unmounted, 1);
  assert.equal(await field.count(), 0);
  assert.deepEqual(await catalog(frame), retained);
  await capture('unavailable');
  await frame.evaluate(() => dockingExample.restore());
  assert.equal((await lease(frame, 1)).mounted, 2);
  assert.equal(await field.count(), 1);
  assert.equal(await frame.locator('.example-notes').count(), 1);
  assert.deepEqual(await catalog(frame), retained);
  assert.ok(await frame.evaluate(() => WsCards.removeGlobalPanel(dockingExample.notes[0])));
  const final = await lease(frame, 0);
  assert.equal(final.unmounted, 2);
  assert.equal(await frame.locator('.example-notes, .example-drawer, #bgal .gal-global-page').count(), 0);
  assert.deepEqual(await catalog(frame), []);
  assert.deepEqual(actions, ['add', 'update', 'update', 'remove', 'add', 'remove', 'add', 'remove']);
  assert.deepEqual(errors, []);
  console.log(theme, '350/540/640px, warm A/B/A, Float/Dock, recovery', actions, final);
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
