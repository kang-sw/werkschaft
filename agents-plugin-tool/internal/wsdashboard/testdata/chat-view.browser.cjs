// Disposable production daemon fixture; the hook only observes closure state.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, artifacts] = process.argv.slice(2);
assert.equal(new URL(base).hostname, '127.0.0.1');
assert.notEqual(new URL(base).port, '29417');
(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, reducedMotion: 'reduce' });
    const host = await context.newPage(), errors = [];
    host.on('pageerror', e => { errors.push(e.message); console.error('PAGE ERROR',e.message); });
    context.setDefaultTimeout(15000);
    await host.route('**/*.js', async route => {
      const response = await route.fetch();
      let body = await response.text();
      if (body.includes('var convoBand = null;')) {
        body = body.replace('var convoBand = null;', `var convoBand = null;
window.__chatView = {
 stats: function () { return { nodes: convoBand ? convoBand.nodes.size : 0,
   detached: convoBand ? Array.from(convoBand.nodes.keys()).filter(function(f){return !f.isConnected;}).length : 0,
   pending: mountList.length, task: !!mountTask, sizing: !!frameSizeFrame, band: !!convoBand }; },
 clone: convoFrameClone, allowed: convoFrameAllowed, place: ConvoScroll.place,
 heights: function(f,h) { queueFrameHeight(f,h); },
 fold: function(on) { wbApply(on, false); },
 jumps: [], links: []
};
var originalChatJump = effectJump, originalChatLink = openLinkMenu;
effectJump = function() { window.__chatView.jumps.push(arguments[0]); return originalChatJump.apply(this,arguments); };
openLinkMenu = function() { window.__chatView.links.push(arguments[0]); return originalChatLink.apply(this,arguments); };
`);
      }
      await route.fulfill({ response, body });
    });
    await host.route('**/__chat-view-host', route => route.fulfill({ contentType: 'text/html',
      body: '<!doctype html><body style="margin:0"><iframe id="session" style="position:absolute;inset:0;width:100%;height:100%;border:0"></iframe></body>' }));
    await host.goto(base + '/__chat-view-host');
    const page = await (await host.locator('#session').elementHandle()).contentFrame();
    const send = message => host.evaluate(message => document.getElementById('session').contentWindow.postMessage(message, location.origin), message);
    async function tabChat() {
      if (!(await page.locator('#convo').isVisible())) await page.locator('[data-tab="chat"]').first().click();
    }
    async function load(compact) {
      await host.locator('#session').evaluate((n, compact) => { n.style.width = compact ? '360px' : '100%'; }, compact);
      await page.goto(base + '/s/chatview?frame=1' + (compact ? '&compact=1' : ''));
      try { await page.waitForFunction(compact => !!window.__chatView && (compact || !!window.wsCanSwapSession), compact); }
      catch(e) { console.error('LOAD STATE', await page.evaluate(() => ({
        url: location.href, ready: document.readyState, hook: typeof __chatView, swap: typeof wsCanSwapSession,
        body: document.body.innerText.slice(0,1000), scripts: [...document.scripts].map(n=>n.src)
      }))); throw e; }
      await send({ wsShell: 'shown', shown: true });
      await tabChat();
      await page.waitForFunction(() => document.querySelector('#r-entries iframe.doc-frame'));
      await page.waitForFunction(() => [...document.querySelectorAll('#r-entries iframe.doc-frame')].some(n => parseFloat(n.style.height) > 300));
    }
    async function viewFrame() {
      const locator = page.locator('#r-entries iframe.doc-frame').last();
      await locator.scrollIntoViewIfNeeded();
      return { locator, frame: await (await locator.elementHandle()).contentFrame() };
    }
    async function settled() {
      const state = await page.waitForFunction(() => {
        const stats = window.__chatView.stats();
        return !stats.task && !stats.sizing && stats.pending === 0 ? stats : false;
      });
      return state.jsonValue();
    }
    console.log('START normal session');
    await load(false);
    console.log('LOADED normal session');
    let v = await viewFrame();
    await v.frame.locator('.wsv-view').waitFor();
    assert.equal(await v.locator.getAttribute('data-entry'), null);
    assert.equal(await v.locator.getAttribute('data-topic'), null);
    assert(!(await v.locator.getAttribute('sandbox')).includes('allow-same-origin'));
    for (const theme of ['light', 'dark']) {
      await send({ wsShell: 'theme', theme });
      await v.frame.waitForFunction(t => document.documentElement.dataset.theme === t, theme);
    }
    // A height message from the verified source grows the real iframe.
    console.log('PASS initial frame and theme');
    const oldHeight = await v.locator.evaluate(n => parseFloat(n.style.height));
    await v.frame.evaluate(() => { const n = document.createElement('div'); n.style.height = '140px'; document.querySelector('.doc-body').append(n); });
    await page.waitForFunction(old => [...document.querySelectorAll('#r-entries iframe.doc-frame')].some(n => parseFloat(n.style.height) > old + 100), oldHeight);
    // Native wheel chaining must reach #convo despite ignored wbDoc:wheel.
    await v.locator.scrollIntoViewIfNeeded();
    const beforeWheel = await page.locator('#convo').evaluate(n => n.scrollTop);
    const card = v.frame.locator('.wsv-card').first();
    await card.hover();
    await host.mouse.wheel(0, -180);
    await page.waitForFunction(old => document.getElementById('convo').scrollTop < old - 50, beforeWheel);
    console.log('PASS verified height/theme and native wheel chaining');

    // Resolved pointer/keyboard chips use the existing effectJump owner.
    for (const keyboard of [false, true]) {
      await tabChat();
      v = await viewFrame();
      const chip = v.frame.locator('.wbref[data-wb-nav="item-42"]').first();
      const count = await page.evaluate(() => __chatView.jumps.length);
      if (keyboard) { await chip.focus(); await chip.press('Enter'); } else await chip.click();
      await page.waitForFunction(n => __chatView.jumps.length === n + 1, count);
      await page.waitForFunction(() => document.activeElement?.id === 'item-42');
    }
    await tabChat(); v = await viewFrame();
    const unresolved = v.frame.locator('.wbref[data-missing="true"]').first();
    const count = await page.evaluate(() => __chatView.jumps.length);
    await unresolved.dispatchEvent('click');
    assert.equal(await page.evaluate(() => __chatView.jumps.length), count);
    await v.frame.evaluate(() => parent.postMessage({
      docKey: document.querySelector('meta[name="wb-doc-key"]').content,
      wbDoc: 'link', kind: 'url', href: 'https://example.com/view', x: 20, y: 20
    }, '*'));
    await page.waitForFunction(() => __chatView.links.length > 0 && document.querySelector('.lmenu[role="menu"]'));
    await host.keyboard.press('Escape');
    // Board geometry callbacks must never receive conversation messages.
    await page.evaluate(() => {
      window.__boardCalls = [];
      for (const key of ['openFor', 'onFrameResult', 'onFrameScroll', 'setHoveredFrame']) {
        if (window.wbCardFind) window.wbCardFind[key] = () => __boardCalls.push(key);
      }
      if (window.WsCards) window.WsCards.onFrameWheel = () => __boardCalls.push('wheel');
    });
    await v.frame.evaluate(() => {
      const docKey = document.querySelector('meta[name="wb-doc-key"]').content;
      for (const wbDoc of ['sel', 'find-open', 'find-res', 'find-scroll', 'hover', 'wheel', 'middleclick'])
        parent.postMessage({ docKey, wbDoc, text: 'forged selection', dy: 999, on: true }, '*');
      parent.postMessage({ docKey: 'wrong', wbDoc: 'height', height: 1 }, '*');
    });
    await settled();
    assert.deepEqual(await page.evaluate(() => __boardCalls), []);
    assert.deepEqual(await page.evaluate(() =>
      ['sel','find-open','find-res','find-scroll','hover','wheel','middleclick'].map(wbDoc => __chatView.allowed({wbDoc}))),
      [false,false,false,false,false,false,false]);
    assert(await v.locator.evaluate(n => parseFloat(n.style.height) > 300));
    console.log('PASS resolved/unresolved chips, link menu, source/key checks, board message rejection');

    // Load older rows through the production history owner.
    for (let i = 0; i < 8; i++) {
      if (await page.locator('#r-entries .msg.fromlead[data-entry]').count() >= 40) break;
      const oldCount = await page.locator('#r-entries .msg.fromlead[data-entry]').count();
      await page.locator('#convo').evaluate(n => { n.scrollTop = 0; n.dispatchEvent(new Event('scroll')); });
      await page.waitForFunction(old => document.querySelectorAll('#r-entries .msg.fromlead[data-entry]').length > old, oldCount);
    }
    assert.equal(await page.locator('#r-entries .msg.fromlead[data-entry]').count(), 40);
    await page.locator('#convo').evaluate(n => { n.scrollTop = 0; });
    const first = page.locator('#r-entries .msg.fromlead[data-entry]').first();
    await first.evaluate(n => __chatView.place(n, 100));
    const firstKey = await first.locator('.doc-frame').getAttribute('data-doc-key');
    await page.waitForFunction(key => parseFloat(document.querySelector('iframe[data-doc-key="' + key + '"]')?.style.height) > 300, firstKey);
    await page.locator('#r-entries .msg.fromlead[data-entry]').last().evaluate(n => __chatView.place(n, 100));
    await page.waitForFunction(key => document.querySelector('div.doc-frame[data-doc-key="' + key + '"]')?.style.height, firstKey);
    assert(await page.locator('#r-entries iframe.doc-frame').count() < 25, 'live frames bounded by viewport bands');
    const anchor = page.locator('#r-entries .msg.fromlead[data-entry]').nth(35);
    await anchor.scrollIntoViewIfNeeded();
    await anchor.evaluate(n => __chatView.place(n, 100));
    const anchorBefore = await anchor.evaluate(n => n.getBoundingClientRect().top);
    await page.evaluate(() => {
      const frames = [...document.querySelectorAll('#r-entries iframe.doc-frame')];
      const f = frames.find(n => n.getBoundingClientRect().bottom < document.getElementById('convo').getBoundingClientRect().top);
      if (!f) throw Error('expected a retained frame above the reading anchor');
      __chatView.heights(f, parseFloat(f.style.height) + 100);
    });
    await settled();
    const anchorAfter = await anchor.evaluate(n => n.getBoundingClientRect().top);
    assert(Math.abs(anchorAfter - anchorBefore) < 2, 'height update preserves reading anchor: ' + [anchorBefore, anchorAfter]);
    await first.evaluate(n => __chatView.place(n, 100));
    await page.waitForFunction(key => document.querySelector('iframe.doc-frame[data-doc-key="' + key + '"]'), firstKey);
    assert.equal(await page.evaluate(() => __chatView.stats().detached), 0);
    console.log('PASS history insertion, bounded bands, retained heights, remount and reading anchor');

    // Cloned live frames become inert before insertion; folded originals demount.
    await first.scrollIntoViewIfNeeded();
    await page.waitForFunction(key => document.querySelector('iframe.doc-frame[data-doc-key="' + key + '"]'), firstKey);
    await first.evaluate(n => {
      const copy = n.cloneNode(true);
      __chatView.clone(copy);
      if (copy.querySelector('iframe')) throw Error('clone committed an unmanaged document');
      copy.removeAttribute('data-entry');
      const fold = document.createElement('details'); fold.id = 'test-fold';
      fold.innerHTML = '<summary>Folded reply</summary>';
      fold.append(copy); n.after(fold);
      n.dataset.wbFolded = '1';
    });
    await page.waitForFunction(key => !document.querySelector('.msg[data-wb-folded="1"] iframe[data-doc-key="' + key + '"]'), firstKey);
    assert.equal(await page.locator('#test-fold iframe').count(), 0);
    await page.locator('#test-fold').evaluate(n => { n.open = true; });
    await page.waitForFunction(() => document.querySelector('#test-fold iframe.doc-frame'));
    assert.equal(await page.locator('iframe[data-doc-key="' + firstKey + '"]').count(), 1);
    console.log('PASS folded originals and clone open hold one managed live frame');

    // Real compact session in the default 360px Messenger-sized iframe.
    await load(true); v = await viewFrame();
    // Flowcharts use overlay tiles; data-wsv-target belongs to native diagrams.
    await v.frame.locator('.wsv-tile').filter({ hasText: 'Alpha' }).click();
    await v.frame.locator('.wsv-glass-popover:not([hidden])').waitFor();
    const geometry = await v.frame.evaluate(() => {
      const width = document.documentElement.clientWidth;
      const boxes = [...document.querySelectorAll('.wsv-nav-dock,.wsv-glass-popover:not([hidden])')].map(n => {
        const r = n.getBoundingClientRect(); return { name: n.className, left: r.left, right: r.right, width: r.width };
      });
      return { width, scrollWidth: document.documentElement.scrollWidth, boxes };
    });
    const bubble = await v.locator.evaluate(n => ({ frame: n.getBoundingClientRect().width, bubble: n.parentElement.clientWidth,
      convo: document.getElementById('convo').clientWidth, scroll: document.getElementById('convo').scrollWidth }));
    assert(geometry.width >= 250 && geometry.width <= 330, JSON.stringify(geometry));
    assert(geometry.scrollWidth <= geometry.width, 'inner frame has no horizontal overflow');
    assert(bubble.scroll <= bubble.convo, 'compact conversation has no horizontal overflow');
    for (const box of geometry.boxes) assert(box.left >= -1 && box.right <= geometry.width + 1, JSON.stringify(box));
    await host.screenshot({ path: path.join(artifacts, 'compact-360.png') });
    console.log('PASS compact Messenger geometry', JSON.stringify({ geometry, bubble }));

    // Repeated real fragment swaps preserve the session document, clear band nodes,
    // and discard pending mounts even when a swap interrupts frame work.
    await load(false);
    await page.evaluate(() => { window.__documentIdentity = {}; window.__savedIdentity = window.__documentIdentity; });
    for (let i = 0; i < 3; i++) {
      await send({ wsShell: 'swap', rid: 'chatempty', path: '/s/chatempty', hash: '', anchor: '' });
      await page.waitForFunction(() => location.pathname === '/s/chatempty' && document.querySelectorAll('#r-entries .doc-frame').length === 0);
      const emptyStats = await settled();
      assert.deepEqual(emptyStats, { nodes: 0, detached: 0, pending: 0, task: false, sizing: false, band: true });
      assert.equal(await page.locator('iframe.doc-frame[data-doc-key^="reply:"]').count(), 0);
      assert(await page.evaluate(() => __savedIdentity === __documentIdentity));
      await send({ wsShell: 'swap', rid: 'chatview', path: '/s/chatview', hash: '', anchor: '' });
      await page.waitForFunction(() => location.pathname === '/s/chatview' && document.querySelector('#r-entries iframe.doc-frame'));
      await settled();
      assert.equal(await page.evaluate(() => __chatView.stats().detached), 0);
    }
    assert.deepEqual(errors, []);
    console.log('PASS three warm swaps: no stale frames, observed nodes or pending mounts; no page errors');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
