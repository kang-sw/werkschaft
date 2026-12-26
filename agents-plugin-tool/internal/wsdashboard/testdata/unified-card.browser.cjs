// Chromium non-regression of the conversation's Page 0 under the unified card
// dashboard (ticket 261204), run by TestUnifiedCardPageZeroBrowser on the
// gallery fixture: streaming follow and older-history prepend
// (createConvoScroll), Page 0's offset and draft across user-tab switches and
// cross-zone moves/splits, /slash selection and #composer submit, #agisland,
// the one-column strip selecting the board, system and pinned pages
// (placeGallery), two columns at 1280, the docked toolbar Files sheet
// (sizeFilesSheet), an explicit "tabs" layout, Brain compact and the saved
// conversation's tab bar.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const base = process.env.UC_BASE, updates = process.env.UC_UPDATES, savedURL = process.env.UC_SAVED;
const shots = process.env.WS_L5_SHOTS, mockup = process.env.UC_MOCKUP;

async function until(fn, what, ms = 8000) {
  const limit = Date.now() + ms;
  let v;
  for (;;) {
    try { v = await fn(); } catch (e) { v = false; }
    if (v) return v;
    if (Date.now() > limit) throw new Error('timed out: ' + what);
    await new Promise(r => setTimeout(r, 40));
  }
}
const sleep = ms => new Promise(r => setTimeout(r, ms));
const BASELINE = /favicon|\/tracker\/stores|\/tickets\/graph/;
const bad = m => m.type() === 'error' && !BASELINE.test(m.text() + ' ' + m.location().url);
const stage = async name => { const r = await fetch(updates + '?stage=' + name); assert.equal(r.status, 204, 'stage ' + name); };

// conv reads Page 0's scroll state: offset, distance to the bottom, mode.
const conv = page => page.evaluate(() => {
  const c = document.getElementById('convo');
  return { st: Math.round(c.scrollTop), gap: Math.round(c.scrollHeight - c.scrollTop - c.clientHeight), mode: c.getAttribute('data-scroll'), text: c.textContent };
});
// tailShown: the streamed tail's line is inside #convo's box.
const tailShown = (page, tail) => page.evaluate(t => {
  const c = document.getElementById('convo'), box = c.getBoundingClientRect();
  const w = document.createTreeWalker(c, NodeFilter.SHOW_TEXT);
  for (let n = w.nextNode(); n; n = w.nextNode()) {
    if (!n.data.includes(t)) continue;
    const range = document.createRange(); range.selectNodeContents(n);
    const r = range.getBoundingClientRect();
    return r.height > 0 && r.top >= box.top - 1 && r.bottom <= box.bottom + 1;
  }
  return false;
}, tail);
const visible = (page, sel) => page.evaluate(s => {
  const e = document.querySelector(s);
  if (!e) return false;
  const r = e.getBoundingClientRect(), cs = getComputedStyle(e);
  return r.width > 0 && r.height > 0 && cs.visibility !== 'hidden' && cs.display !== 'none';
}, sel);
const box = (page, sel) => page.evaluate(s => { const e = document.querySelector(s), r = e && e.getBoundingClientRect(); return r && { l: r.left, r: r.right, t: r.top, b: r.bottom, w: r.width, h: r.height }; }, sel);
const convo = page => page.evaluate(() => {
  const C = window.WsCards.convo;
  return { active: C.active(), tabs: C.tabs().map(t => t.id === 'main' ? ['main'] : window.WsGallery.leaves(t.root)), ids: C.tabs().map(t => t.id) };
});
const unified = page => page.evaluate(() => document.getElementById('grid').hasAttribute('data-cv-unified'));
const mainDot = '#conv-sys-group [data-tab-id="main"]';
// probe/offOf: the reader's first two laid-out entries and one entry's offset.
const probe = () => {
  const c = document.getElementById('convo'), top = c.getBoundingClientRect().top + c.clientTop, seen = [];
  const all = Array.from(c.querySelectorAll('[data-entry]'));
  for (const e of all) {
    const r = e.getBoundingClientRect();
    if (r.height && r.bottom > top + 1) { seen.push({ key: e.getAttribute('data-entry'), off: Math.round(r.top - top) }); if (seen.length === 2) break; }
  }
  return { st: Math.round(c.scrollTop), n: all.length, seen };
};
const offOf = key => {
  const c = document.getElementById('convo'), top = c.getBoundingClientRect().top + c.clientTop;
  const e = c.querySelector('[data-entry="' + key + '"]'), r = e && e.getBoundingClientRect();
  return r && r.height ? Math.round(r.top - top) : null;
};

(async () => {
  const browser = await chromium.launch({ headless: true });
  const done = [];
  try {
    const errors = [];
    const context = await browser.newContext({ viewport: { width: 1600, height: 900 }, colorScheme: 'dark', locale: 'en-US', reducedMotion: 'reduce' });
    await context.addCookies([{ name: 'ws_dashboard_theme', value: 'dark', url: base }]);
    await context.addInitScript(() => {
      try {
        if (localStorage.getItem('uc-seeded')) return;
        localStorage.setItem('uc-seeded', '1');
        localStorage.setItem('ws.dashboard.cards.livesession', '{}');
        localStorage.removeItem('ws.dashboard.layout');
      } catch (e) { /* opaque-origin frames */ }
    });
    // Older history pages are held while armed; sends are captured.
    let armed = false, held = null;
    await context.route(/\/history\?/, route => {
      if (armed && !held) { held = route; return; }
      route.continue();
    });
    const sent = [];
    await context.route('**/s/livesession/message', route => {
      sent.push(route.request().postDataJSON());
      return route.fulfill({ status: 200, contentType: 'application/json', body: '{}' });
    });
    const tab = await context.newPage();
    tab.on('pageerror', e => errors.push('pageerror: ' + e.message));
    tab.on('console', m => { if (bad(m)) errors.push('console: ' + m.text() + ' ' + m.location().url); });
    tab.on('response', r => { if (r.status() >= 400) console.log('HTTP ' + r.status() + ' ' + r.url()); });
    await tab.goto(base + '/s/livesession');
    const host = tab.locator('iframe.sframe.on');
    await host.waitFor({ state: 'visible' });
    let page = await (await host.elementHandle()).contentFrame();
    page.on('console', m => { if (bad(m)) errors.push('frame console: ' + m.text() + ' ' + m.location().url); });
    await page.locator('section.topic[data-topic="alpha"]').waitFor({ state: 'attached' });
    await page.waitForFunction(() => window.WsCards && window.WsCards.gallery && window.WsCards.gallery() && window.WsCards.convo);
    await page.locator('#convo [data-entry]').first().waitFor({ state: 'attached' });
    assert.equal(await unified(page), false, '1600: two columns');

    // The agents island, Page 0's own overlay.
    const island = async what => {
      await until(() => visible(page, '#agisland'), what + ': the island shows');
      await until(async () => await page.getAttribute('#agisland', 'data-mode') === 'compact', what + ': compact island');
      await page.click('#agcompact', { position: { x: 3, y: 20 } });
      await until(() => visible(page, '#agpop'), what + ': the full view opens');
      assert.equal(await page.getAttribute('#agcompact', 'aria-expanded'), 'true', what + ': expanded');
      await page.click('#agclose');
      await until(async () => !(await visible(page, '#agpop')), what + ': the full view closes');
    };
    await island('1600 at load');
    done.push('#agisland shows and opens on Page 0');

    // 1. Streaming follows the bottom.
    await page.evaluate(() => { const c = document.getElementById('convo'); c.scrollTop = c.scrollHeight; });
    await stage('first');
    await until(async () => { const s = await conv(page); return s.text.includes('TAIL-first') && s.gap <= 4; }, 'the first reply streams at the bottom');
    await until(() => tailShown(page, 'TAIL-first'), 'the first tail in view');
    done.push('a streamed reply follows the bottom');

    // 2. Cross-zone moves: alpha into a new conversation tab, beta split
    // beside it; gamma pinned on the board gallery for the one-column check.
    await page.evaluate(() => {
      const W = window.WsCards, el = n => document.querySelector('#bcol section.topic[data-topic="' + n + '"]');
      W.move(el('alpha'), { convo: true });
      const id = W.convo.tabs().filter(t => t.id !== 'main')[0].id;
      W.move(el('beta'), { convo: true, tab: id, target: 't:alpha', zone: 'right' });
      W.move(el('gamma'), { pin: true });
    });
    let cv = await convo(page);
    assert.deepEqual(cv.tabs, [['main'], ['t:alpha', 't:beta']], 'alpha and beta split in one conversation tab');
    const userTab = cv.ids[1];
    await page.evaluate(id => window.WsCards.convo.activate(id), userTab);
    await until(() => page.evaluate(() => document.getElementById('convo-shell').hasAttribute('data-cv-off')), 'Page 0 is out of view');
    assert.equal(await visible(page, '#agisland'), false, 'the island hides with Page 0');
    assert.equal(await visible(page, '#composer'), false, 'the composer hides with Page 0');

    // 3. A reply streamed while the user tab shows is followed on return.
    await stage('away');
    await until(async () => (await conv(page)).text.includes('TAIL-away'), 'the reply streams into hidden Page 0');
    await page.locator(mainDot).click();
    await until(() => page.evaluate(() => !document.getElementById('convo-shell').hasAttribute('data-cv-off')), 'Page 0 returns');
    await until(async () => (await conv(page)).gap <= 4, 'Page 0 still follows the bottom');
    await until(() => tailShown(page, 'TAIL-away'), 'the tail streamed away is in view');
    done.push('a reply streamed behind a split user tab is followed on return');

    // 4. Page 0's reading offset and draft survive a tab round trip.
    const cbox = await box(page, '#convo');
    await tab.mouse.move(cbox.l + cbox.w / 2, cbox.t + cbox.h / 2);
    for (let i = 0; i < 6; i++) { await tab.mouse.wheel(0, -240); await sleep(30); }
    await until(async () => { const a = await conv(page); await sleep(150); const b = await conv(page); return a.st === b.st && b.gap > 200 && b; }, 'a settled reading offset');
    const reading = await conv(page);
    // The visible field is WsInput's editor over the backing #ctext.
    const editor = page.locator('#ctext + .wsc-editor');
    await editor.click();
    await tab.keyboard.type('page zero draft');
    await until(async () => (await page.evaluate(() => document.getElementById('ctext').value)).includes('page zero draft'), 'the draft is typed');
    await page.locator(`#conv-user-dots [data-tab-id="${userTab}"]`).click();
    await until(async () => (await convo(page)).active === userTab, 'the user tab shows');
    await sleep(200);
    await page.locator(mainDot).click();
    await until(async () => (await convo(page)).active === 'main', 'Page 0 shows');
    await sleep(200);
    const back = await conv(page);
    assert(Math.abs(back.st - reading.st) <= 1, `Page 0 keeps its reading offset: ${reading.st} -> ${back.st}`);
    assert.equal(await page.evaluate(() => document.getElementById('ctext').value), 'page zero draft', 'the draft survives');
    done.push('Page 0 keeps its scrollTop and draft across a user-tab round trip');

    // 5. An older history page lands with the reader's row held.
    armed = true;
    await tab.mouse.move(cbox.l + cbox.w / 2, cbox.t + cbox.h / 2);
    for (let i = 0; i < 600 && !held; i++) { await tab.mouse.wheel(0, -90); await sleep(16); }
    assert(held, 'no older page requested');
    await sleep(100);
    const before = await page.evaluate(probe);
    assert.equal(before.seen.length, 2, 'two entries in view: ' + JSON.stringify(before));
    const route = held;
    armed = false;
    await route.continue();
    await page.waitForFunction(n => document.querySelectorAll('#convo [data-entry]').length > n, before.n, { timeout: 5000 });
    await sleep(400);
    const kept = [];
    for (const s of before.seen) kept.push({ key: s.key, was: s.off, now: await page.evaluate(offOf, s.key) });
    const watch = kept.find(k => k.now !== null);
    assert(watch && Math.abs(watch.now - watch.was) <= 2, 'the reader\'s row moved on prepend: ' + JSON.stringify(kept));
    done.push('an older history page prepends with the reader held after the tab round trip');

    // 6. /compact is picked and sent; then a plain message.
    await editor.click();
    await tab.keyboard.press(process.platform === 'darwin' ? 'Meta+A' : 'Control+A');
    await tab.keyboard.press('Backspace');
    await tab.keyboard.type('/comp');
    await page.locator('.wsm-pop:not([hidden]) .wsm-opt').filter({ hasText: 'compact' }).first().waitFor();
    await tab.keyboard.press('Enter');
    await until(async () => !(await page.locator('.wsm-pop:not([hidden])').count()), 'the slash popup closes');
    await page.locator('#csend').click();
    await until(() => sent.length >= 1, 'the command is sent');
    assert.equal(sent[0].command, 'compact', 'the picked command is sent: ' + JSON.stringify(sent[0]));
    await until(async () => (await page.evaluate(() => document.getElementById('ctext').value)) === '', 'the composer clears');
    await editor.click();
    await tab.keyboard.type('hello unified page zero');
    await page.locator('#csend').click();
    await until(() => sent.length >= 2, 'the message is sent');
    assert.match(sent[1].text || '', /hello unified page zero/, 'the plain message is sent: ' + JSON.stringify(sent[1]));
    await island('1600 after the round trip and split');
    done.push('/slash selection and #composer submit after the split and tab switches');

    // 6b. boardJump to a topic held by a conversation tab shows that tab.
    const jumped = await page.evaluate(() => {
      const t = document.querySelector('#conv-pages section.topic[data-topic="alpha"]');
      return !!(t && t.id && window.wbBoardJump(t.id));
    });
    assert(jumped, 'boardJump finds the conversation-held topic');
    await until(async () => (await convo(page)).active === userTab, 'boardJump activates the topic\'s conversation tab');
    assert.equal(await page.evaluate(() => document.getElementById('grid').getAttribute('data-tab')), 'convo', 'boardJump stays on the conversation side');
    await page.locator(mainDot).click();
    await until(async () => (await convo(page)).active === 'main', 'Page 0 after the jump');
    done.push('boardJump reveals a topic held in a conversation tab');

    // 7. The docked toolbar Files sheet covers the conversation column.
    await page.locator('#bcol .board-files').evaluate(b => b.click());
    await until(() => page.evaluate(() => { const s = document.getElementById('toolbar-files'); return s && !s.hidden && s.hasAttribute('data-docked'); }), 'the docked Files sheet');
    await sleep(100);
    const sheet = await box(page, '#toolbar-files'), gal = await box(page, '#conv-gal');
    assert(Math.abs(sheet.l - gal.l) <= 1 && Math.abs(sheet.w - gal.w) <= 1, 'the sheet docks over the conversation column: ' + JSON.stringify({ sheet, gal }));
    await tab.keyboard.press('Escape');
    await until(() => page.evaluate(() => document.getElementById('toolbar-files').hidden), 'Escape dismisses the sheet');
    done.push('sizeFilesSheet docks the toolbar Files sheet over #conv-gal');

    // 8. An explicit "tabs" layout is one column.
    await page.evaluate(() => document.getElementById('grid').setAttribute('data-layout', 'tabs'));
    await until(() => unified(page), 'tabs: one column');
    await until(() => page.locator('#conv-right-group').isVisible(), 'tabs: the right group shows');
    assert.equal(await page.evaluate(() => getComputedStyle(document.querySelector('#bgal > .gal-rail')).display), 'none', 'tabs: the rail is hidden');
    const g = await box(page, '#conv-gal'), grid = await box(page, '#grid');
    assert(g.w >= grid.w - 24, 'tabs: the conversation spans the grid: ' + JSON.stringify({ g, grid }));
    await page.evaluate(() => document.getElementById('grid').setAttribute('data-layout', 'auto'));
    await until(async () => !(await unified(page)), 'auto: two columns again');
    done.push('data-layout="tabs" behaves as one column');

    // 9. One column at 900x900: board, system, user and pinned pages from the strip.
    await tab.setViewportSize({ width: 900, height: 900 });
    await until(() => unified(page), '900: one column');
    await until(() => page.locator('#conv-right-group').isVisible(), '900: the right group shows');
    await page.locator('#conv-right-group [data-cv-right="board"]').click();
    await until(() => page.evaluate(() => document.getElementById('grid').getAttribute('data-tab') === 'board'), '900: the board shows');
    await page.locator('#conv-right-group [data-cv-right="sys"][data-sys="git"]').click();
    await until(() => page.evaluate(() => document.getElementById('bgal').getAttribute('data-sys-active') === 'git'), '900: the git page shows');
    await page.locator('#conv-right-group [data-cv-right="page"]').first().click();
    await until(() => page.evaluate(() => {
      const g = document.getElementById('bgal');
      return document.getElementById('grid').getAttribute('data-tab') === 'board' && !g.hasAttribute('data-away') && !g.hidden && !g.getAttribute('data-sys-active');
    }), '900: the pinned page shows');
    const one = await page.evaluate(() => {
      const g = document.getElementById('bgal'), r = g.getBoundingClientRect(), t = g.querySelector('section.topic[data-topic="gamma"]');
      const tr = t && t.getBoundingClientRect();
      const rails = [...document.querySelectorAll('.gal-rail')].filter(n => getComputedStyle(n).display !== 'none' && n.getBoundingClientRect().width > 0).length;
      return { l: r.left, r: r.right, w: r.width, vw: innerWidth, topic: !!tr && tr.width > 0 && tr.left >= 0 && tr.right <= innerWidth + 1, rails };
    });
    assert(one.w > 0 && one.l >= 0 && one.r <= one.vw + 1, '900: the page lies in the viewport: ' + JSON.stringify(one));
    assert(one.topic, '900: the pinned topic is in view: ' + JSON.stringify(one));
    assert.equal(one.rails, 0, '900: no rail besides the strip');
    await page.locator(`#conv-user-dots [data-tab-id="${userTab}"]`).click();
    await until(() => page.evaluate(id => document.getElementById('grid').getAttribute('data-tab') === 'convo' && window.WsCards.convo.active() === id, userTab), '900: the user tab shows');
    await page.locator(mainDot).click();
    await until(() => page.evaluate(() => document.getElementById('grid').getAttribute('data-tab') === 'convo' && window.WsCards.convo.active() === 'main'), '900: Page 0 returns');
    await until(() => visible(page, '#composer'), '900: the composer shows');
    await editor.click();
    await tab.keyboard.type('narrow send');
    await page.locator('#csend').click();
    await until(() => sent.length >= 3, '900: the message is sent');
    assert.match(sent[2].text || '', /narrow send/);
    await island('900 after the board, system and pinned pages');
    done.push('900x900: board, system, user and pinned pages from the strip; composer and island on return');

    // 10. Two columns at 1280x900, the board gallery's page over the board column.
    await tab.setViewportSize({ width: 1280, height: 900 });
    await until(async () => !(await unified(page)), '1280: two columns');
    assert.equal(await page.locator('#conv-right-group').isHidden(), true, '1280: the right group hides');
    const two = await page.evaluate(() => {
      const b = s => document.querySelector(s).getBoundingClientRect();
      return { gal: b('#conv-gal'), col: b('#bcol'), rail: getComputedStyle(document.querySelector('#bgal > .gal-rail')).display, band: document.documentElement.getAttribute('data-gal') };
    });
    assert(two.gal.width > 300 && two.col.width > 300 && two.gal.right <= two.col.left + 1, '1280: both columns side by side: ' + JSON.stringify(two));
    assert.notEqual(two.rail, 'none', '1280: the rail shows');
    assert.equal(two.band, 'narrow', '1280: the narrow gallery band');
    await page.locator('#bgal .gal-rail .gal-dot[data-pos="0"]').click();
    await until(() => page.evaluate(() => +document.getElementById('bgal').getAttribute('data-pos') === 0 && !document.getElementById('bgal').hasAttribute('data-away')), '1280: the page shows');
    const over = await page.evaluate(() => ({ g: document.getElementById('bgal').getBoundingClientRect().toJSON(), c: document.getElementById('bcol').getBoundingClientRect().toJSON(), vw: innerWidth }));
    assert(over.g.width > 300 && over.g.left >= over.c.left - 2 && over.g.right <= over.vw + 1, '1280: the page overlays the board column: ' + JSON.stringify(over));
    await island('1280');
    done.push('1280x900: two columns, the rail and the overlay page');

    // 11. Brain compact shows Page 0 alone while the full layout selected a user tab.
    await tab.setViewportSize({ width: 1600, height: 900 });
    await page.evaluate(id => window.WsCards.convo.activate(id), userTab);
    await until(() => page.evaluate(() => JSON.parse(Object.keys(localStorage).filter(k => k.endsWith('.convo')).map(k => localStorage.getItem(k))[0] || '{}').activeTabId !== 'main'), 'the user tab is stored active');
    // The Brain frame mounts in a host iframe, as the companion does.
    const brain = await context.newPage();
    brain.on('pageerror', e => errors.push('compact pageerror: ' + e.message));
    await brain.route('**/uc-compact-host', route => route.fulfill({ contentType: 'text/html',
      body: '<!doctype html><body style="margin:0"><iframe id="frame" style="border:0;width:520px;height:800px" src="/s/livesession?frame=1&compact=1"></iframe></body>' }));
    await brain.goto(base + '/uc-compact-host');
    const compact = await (await brain.locator('#frame').elementHandle()).contentFrame();
    await compact.locator('#grid:not([inert])').waitFor();
    await compact.locator('#ctext').waitFor({ state: 'attached' });
    await until(() => compact.evaluate(() => document.documentElement.getAttribute('data-compact') === '1'), 'compact frame');
    const cmp = await compact.evaluate(() => {
      const r = s => { const e = document.querySelector(s), b = e.getBoundingClientRect(); return { h: b.height, w: b.width, vis: getComputedStyle(e).visibility, disp: getComputedStyle(e).display }; };
      return { strip: r('#conv-strip'), shell: r('#convo-shell'), convo: r('#convo'), composer: r('#composer'), vh: innerHeight, vw: innerWidth };
    });
    assert.equal(cmp.strip.disp, 'none', 'compact: the strip is hidden');
    assert(cmp.shell.vis === 'visible' && cmp.convo.vis === 'visible' && cmp.composer.vis === 'visible', 'compact: Page 0 shows: ' + JSON.stringify(cmp));
    assert(cmp.shell.h >= cmp.vh * 0.8 && cmp.shell.w >= cmp.vw * 0.9, 'compact: Page 0 fills the frame: ' + JSON.stringify(cmp));
    // F2: Brain compact mount must NOT overwrite stored .convo.activeTabId to "main".
    const storedAfterCompact = await page.evaluate(() => JSON.parse(Object.keys(localStorage).filter(k => k.endsWith('.convo')).map(k => localStorage.getItem(k))[0] || '{}').activeTabId);
    assert.equal(storedAfterCompact, userTab, 'compact mount preserves stored .convo.activeTabId');
    await brain.close();
    // F2: Full reload must restore persisted .convo.activeTabId instead of wiping it in bootPanes.
    await tab.reload();
    await host.waitFor({ state: 'visible' });
    page = await (await host.elementHandle()).contentFrame();
    page.on('console', m => { if (bad(m)) errors.push('frame console: ' + m.text() + ' ' + m.location().url); });
    await page.locator('section.topic[data-topic="alpha"]').waitFor({ state: 'attached' });
    await page.waitForFunction(() => window.WsCards && window.WsCards.bound && window.WsCards.bound() && window.WsCards.convo);
    const afterReload = await page.evaluate(() => ({
      active: window.WsCards.convo.active(),
      attr: document.getElementById('conv-gal').getAttribute('data-cv-active'),
      stored: JSON.parse(Object.keys(localStorage).filter(k => k.endsWith('.convo')).map(k => localStorage.getItem(k))[0] || '{}').activeTabId,
    }));
    assert.deepEqual(afterReload, { active: userTab, attr: userTab, stored: userTab }, 'reload preserves persisted .convo.activeTabId');
    await page.locator(mainDot).click();
    done.push('Brain compact + reload: strip hidden in compact, activeTabId preserved across compact mount and full reload');

    // WS_L5_SHOTS=<dir>: live and mockup captures at 1600x900 (Page 0, the
    // split user tab, the + page, a dot preview) and 900x900 (Page 0, the
    // board, a system page) in both themes, for the visual comparison.
    if (shots) {
      const settle = () => page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)))).then(() => sleep(300));
      const snap = async n => { await settle(); await tab.screenshot({ path: shots + '/live-' + n + '.png' }); };
      const popShown = () => page.evaluate(() => [...document.querySelectorAll('.gal-pop')].some(p => !p.hidden && p.getBoundingClientRect().width > 0));
      const userDot = page.locator(`#conv-user-dots [data-tab-id="${userTab}"]`);
      for (const theme of ['dark', 'light']) {
        await tab.evaluate(t => document.querySelector('[data-theme-set="' + t + '"]').click(), theme);
        await until(() => page.evaluate(t => document.documentElement.getAttribute('data-theme') === t, theme), theme + ' theme');
        await tab.setViewportSize({ width: 1600, height: 900 });
        await until(async () => !(await unified(page)), 'shots: two columns');
        await page.locator(mainDot).click();
        await snap(theme + '-wide-page0');
        await userDot.click();
        await snap(theme + '-wide-split');
        await page.locator('#conv-tab-add').click();
        await until(() => visible(page, '#conv-plus'), 'shots: the + page');
        await snap(theme + '-wide-add');
        await userDot.click();
        await until(async () => !(await visible(page, '#conv-plus')), 'shots: the + page yields to user page');
        await userDot.hover();
        await until(popShown, 'shots: the dot preview');
        await snap(theme + '-wide-preview');
        await tab.mouse.move(800, 700);
        await tab.setViewportSize({ width: 900, height: 900 });
        await until(() => unified(page), 'shots: one column');
        await page.locator(mainDot).click();
        await snap(theme + '-narrow-convo');
        await page.locator('#conv-right-group [data-cv-right="board"]').click();
        await snap(theme + '-narrow-board');
        await page.locator('#conv-right-group [data-cv-right="sys"][data-sys="git"]').click();
        await snap(theme + '-narrow-sys');
        await page.locator(mainDot).click();
      }
      if (mockup) {
        const ref = await context.newPage();
        await ref.setViewportSize({ width: 1600, height: 900 });
        await ref.goto('file://' + mockup);
        // A split user tab as the live one has: Files beside Term #1.
        await ref.evaluate(() => {
          const k = 'ws.dashboard.cards.mock-rid-261204', s = JSON.parse(localStorage.getItem(k));
          s.convoPane.tabs.find(t => t.id === 'tab-files').root = { axis: 'row', ratio: 0.5, a: { card: 'c-files-1' }, b: { card: 'c-term-1' } };
          s.convoPane.tabs = s.convoPane.tabs.filter(t => t.id !== 'tab-term-1');
          localStorage.setItem(k, JSON.stringify(s));
        });
        await ref.reload();
        const rsnap = async n => { await sleep(300); await ref.screenshot({ path: shots + '/mockup-' + n + '.png' }); };
        for (const theme of ['dark', 'light']) {
          await ref.locator(`[data-theme-btn="${theme}"]`).click();
          await ref.locator('[data-vp="wide"]').click();
          await ref.locator('#conv-sys-group [data-tab-id]').first().click();
          await rsnap(theme + '-wide-page0');
          await ref.locator('#conv-tabs-scroll .gal-dot[data-tab-id="tab-files"]').click();
          await rsnap(theme + '-wide-split');
          await ref.locator('#conv-tab-add').click();
          await rsnap(theme + '-wide-add');
          await ref.locator('#conv-tab-add').click();
          await ref.locator('#conv-tabs-scroll .gal-dot[data-tab-id="tab-files"]').hover();
          await rsnap(theme + '-wide-preview');
          await ref.mouse.move(800, 700);
          await ref.setViewportSize({ width: 900, height: 900 });
          await ref.locator('[data-vp="narrow"]').click();
          await ref.locator('#conv-sys-group [data-tab-id]').first().click();
          await rsnap(theme + '-narrow-convo');
          await ref.locator('[data-narrow-id="right:board"]').click();
          await rsnap(theme + '-narrow-board');
          await ref.locator('[data-narrow-id*="git"]').first().click();
          await rsnap(theme + '-narrow-sys');
          await ref.setViewportSize({ width: 1600, height: 900 });
        }
        await ref.close();
      }
    }

    assert.deepEqual(errors, [], 'no page or console errors');
    await context.close();

    // 12. The saved conversation keeps its tab bar and has no gallery.
    const savedCtx = await browser.newContext({ viewport: { width: 900, height: 800 }, serviceWorkers: 'block' });
    const saved = await savedCtx.newPage();
    await saved.goto(savedURL + '/');
    await saved.locator('#tabbar').waitFor({ state: 'visible' });
    assert.equal(await saved.locator('#conv-gal, #conv-strip').count(), 0, 'saved: no conversation gallery');
    assert.equal(await saved.locator('#convo').count(), 1, 'saved: its conversation');
    await savedCtx.close();
    done.push('SavedConversation keeps #tabbar without the gallery');
  } finally {
    await browser.close();
  }
  console.log(done.map(d => 'ok - ' + d).join('\n'));
})().catch(e => { console.error(e); process.exit(1); });
