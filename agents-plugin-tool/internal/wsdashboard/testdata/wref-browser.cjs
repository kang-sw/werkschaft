// Invoked only by the disposable production Go fixture, never the shared daemon.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, mockup, artifacts] = process.argv.slice(2);
for (const address of [base, mockup]) {
  const u = new URL(address);
  assert(['127.0.0.1', 'localhost', '[::1]'].includes(u.hostname));
  assert(u.port && u.port !== '29417');
}
async function until(check, why) {
  const end = Date.now() + 12000;
  while (Date.now() < end) {
    if (await check()) return;
    await new Promise(resolve => setTimeout(resolve, 30));
  }
  assert.fail(why);
}
(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, reducedMotion: 'reduce' });
    context.setDefaultTimeout(12000);
    const host = await context.newPage();
    const errors = [];
    const consoleMessages = [];
    host.on('pageerror', e => errors.push(e.message));
    host.on('console', message => {
      consoleMessages.push({ type: message.type(), text: message.text() });
      if (consoleMessages.length > 50) consoleMessages.shift();
    });
    // A frame=1 document intentionally redirects when opened at top level
    // (dashboard.js). Match the real shell and the working reply-split gate.
    await host.route('**/__wref-host', route => route.fulfill({ contentType: 'text/html',
      body: '<!doctype html><body style="margin:0"><iframe id="session" style="position:absolute;inset:0;width:100%;height:100%;border:0"></iframe>' }));
    await host.goto(`${base}/__wref-host`);
    const page = await (await host.locator('#session').elementHandle()).contentFrame();

    async function waitForLead() {
      try {
        await page.locator('.fromlead .wbref').first().waitFor({ state: 'attached' });
      } catch (error) {
        const frames = await Promise.all(host.frames().map(async frame => ({ url: frame.url(),
          state: await frame.evaluate(() => ({ title: document.title, ready: document.readyState,
            fromlead: document.querySelectorAll('.fromlead').length,
            refs: document.querySelectorAll('.fromlead .wbref').length,
            conversation: [...document.querySelectorAll('.conv, #convo, #r-entries')].map(n => ({
              id: n.id, className: n.className, hidden: n.hidden, html: n.outerHTML.slice(0, 6000) })),
            body: document.body && document.body.innerText.slice(0, 1500) })).catch(e => ({ error: e.message })) })));
        console.error('wref startup diagnostics', JSON.stringify({ hostURL: host.url(), sessionURL: page.url(),
          frames, consoleMessages, pageErrors: errors }, null, 2));
        throw error;
      }
    }

    async function load(mode) {
      await page.goto(`${base}/s/wref${mode}?frame=1`);
      await waitForLead();
      await until(() => page.evaluate(() => !!window.wbHistory && !!window.WsCards), 'production owners initialized');
    }
    async function tab(name) {
      const pane = page.locator(name === 'board' ? '#bcol' : '#convo');
      if (!(await pane.isVisible())) await page.locator(`[data-tab="${name}"]`).first().click();
      await pane.waitFor({ state: 'visible' });
    }
    async function source(surface, target) {
      await tab(surface === 'chat' || surface === 'update' || surface === 'preview' ? 'chat' : 'board');
      const suffix = `.wbref[data-wb-nav="${target}"]`;
      if (surface === 'board') return page.locator('#e200 .entry-text ' + suffix).first();
      if (surface === 'chat') return page.locator('.fromlead .bub ' + suffix).first();
      if (surface === 'update') return page.locator('.wbupdate-log ' + suffix).first();
      if (surface === 'preview') return page.locator('.wbupdate-panel-body ' + suffix).first();
      const panel = page.locator('#p3');
      await panel.evaluate(n => { n.open = true; });
      await panel.scrollIntoViewIfNeeded();
      // mountFrame replaces the placeholder; the key belongs to the iframe.
      const frameEl = page.locator('iframe[data-doc-key="entry:e201"]');
      await frameEl.waitFor();
      const frame = await (await frameEl.elementHandle()).contentFrame();
      return frame.locator(suffix).first();
    }
    const targets = ['item-42', 'p2', 'topic-706c616e', 'e8'];
    let activations = 0;
    for (const mode of ['open', 'closed', 'lazy']) {
      for (const surface of ['board', 'iframe', 'chat', 'update', 'preview']) {
        for (const target of targets) {
          for (const action of ['click', 'Enter', 'Space']) {
            await load(mode);
            if (mode === 'closed') assert.equal(await page.locator('section#topic-706c616e').count(), 0, 'closed target starts beyond cap');
            if (mode === 'lazy') assert(await page.locator('#topic-706c616e .history-gap').count(), 'real lazy history gaps exist');
            const chip = await source(surface, target);
            assert.equal(await chip.getAttribute('data-wb-topic'), 'topic-706c616e');
            if (action === 'click') await chip.click();
            else { await chip.focus(); await chip.press(action); }
            await until(() => page.evaluate(id => document.activeElement && document.activeElement.id === id, target), `${mode}/${surface}/${target}/${action}: exact target focus`);
            const landed = await page.locator(`[id="${target}"]`).evaluate(n => {
              const r = n.getBoundingClientRect();
              return { topic: n.closest('section.topic').getAttribute('data-topic'), visible: r.height > 0 && r.bottom > 0 && r.top < innerHeight,
                folds: [...function* () { for (let p=n.parentElement;p;p=p.parentElement) if(p.tagName==='DETAILS')yield p.open; }()] };
            });
            assert.equal(landed.topic, 'plan');
            assert(landed.visible, `${mode}/${surface}/${target}/${action}: target scrolls into viewport`);
            assert(landed.folds.every(Boolean), 'all containing folds open');
            activations++;
          }
        }
        console.log(`${mode}/${surface}: q,p,topic,e x click,Enter,Space exact targets passed`);
      }
    }
    assert.equal(activations, 180);
    await load('open');
    const missing = page.locator('.fromlead .wbref[data-missing="true"]').first();
    assert.equal(await missing.getAttribute('href'), null);
    assert.equal(await missing.getAttribute('data-wb-nav'), null);
    assert.equal(await missing.getAttribute('tabindex'), null);
    await missing.click();
    assert.notEqual(await page.evaluate(() => document.activeElement.id), 'item-999');
    // The main page is not a recognized document source, even with a real key.
    await page.evaluate(() => window.postMessage({ wbDoc: 'jump', docKey: 'entry:e201', topic: 'topic-706c616e', id: 'e8' }, '*'));
    await page.waitForTimeout(100);
    assert.notEqual(await page.evaluate(() => document.activeElement.id), 'e8');
    const iframeChip = await source('iframe', 'e8');
    await iframeChip.evaluate(() => parent.postMessage({ wbDoc: 'jump', docKey: 'forged', topic: 'topic-706c616e', id: 'e8' }, '*'));
    await page.waitForTimeout(100);
    assert.notEqual(await page.evaluate(() => document.activeElement.id), 'e8', 'recognized iframe still requires matching docKey');
    await page.goto(`${base}/s/wrefboardless?frame=1`);
    await waitForLead();
    assert.equal(await page.locator('.fromlead .wbref[data-missing="true"]').count(), 4, 'another session has no borrowed lookup');
    assert.equal(await page.locator('.fromlead [data-wb-nav]').count(), 0);
    await load('open');
    assert.equal(await page.locator('.fromlead .wbref[data-wb-nav]').count(), 5, 'returning session restores its own lookup');
    assert((await page.locator('.fromlead').textContent()).includes('{{42}} {{p2}}'));
    assert.equal(await page.locator('.fromlead code .wbref').count(), 0, 'code remains literal');
    assert(await page.locator('.card.policy .cbar .wbref').count(), 'real policy cbar includes common chips');
    for (const theme of ['dark', 'light']) {
      await page.evaluate(theme => document.documentElement.setAttribute('data-theme', theme), theme);
      await tab('board');
      await page.locator('#p3').evaluate(n => { n.open = true; });
      const production = [
        ['1-topic-question', '#topic-736f75726365'],
        ['2-panel-options', '#e201'],
        ['3-lead-chat', '.fromlead'],
        ['4-update-card', '.wbeffects'],
        ['5-edge-cases', '.card.policy'],
      ];
      for (const [name, selector] of production) {
        await tab(name.startsWith('3') || name.startsWith('4') ? 'chat' : 'board');
        await page.locator(selector).first().screenshot({ path: path.join(artifacts, `production-${theme}-${name}.png`) });
      }
    }
    const design = await context.newPage();
    await design.goto(mockup);
    await design.locator('#ctx-5').waitFor();
    assert.equal(await design.locator('[data-style="tonal"]').getAttribute('aria-selected'), 'true', 'actual linked Variant A selected');
    for (const theme of ['dark', 'light']) {
      await design.evaluate(theme => document.documentElement.setAttribute('data-theme', theme), theme);
      for (let i = 1; i <= 5; i++) await design.locator(`#ctx-${i}`).screenshot({ path: path.join(artifacts, `mockup-${theme}-context-${i}.png`) });
    }
    assert.deepEqual(errors, [], 'production page has no uncaught errors');
    console.log(`PASS ${activations} exact production activations; missing/session/code/provenance guards; 20 dark/light production + actual mockup screenshots`);
    await context.close();
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
