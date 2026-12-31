// Invoked only by the disposable production Go fixture, never the shared daemon.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const [base, mockup, artifacts, suite = 'production'] = process.argv.slice(2);
assert(['production', 'topic-bottom'].includes(suite));
const topicOnly = suite === 'topic-bottom';
for (const address of [base, mockup]) {
  const u = new URL(address);
  assert(['127.0.0.1', 'localhost', '[::1]'].includes(u.hostname));
  assert(u.port && u.port !== '29417');
}
async function until(check, why) {
  if (topicOnly) return waitUntil(why, check);
  const end = Date.now() + 12000;
  while (Date.now() < end) {
    if (await check()) return;
    await new Promise(resolve => setTimeout(resolve, 30));
  }
  assert.fail(why);
}
async function assertTopicBottom(page, target, label) {
  // Each activation loads a fresh document. An initially correct landing can
  // drift when a visible predecessor replaces its virtual placeholder.
  const settled = await page.waitForFunction(id => {
    const col = document.getElementById('bcol'), topic = document.getElementById(id);
    if (!topic || document.activeElement !== topic || topic.matches('[data-wb-virtual],[data-wb-stub]') ||
        !WsBoardScroll.ready() || WsBoardViewport.scrolling() || Object.values(wsLayoutScheduler.pending()).some(Boolean)) {
      window.wrefLanding = null;
      return false;
    }
    const box = col.getBoundingClientRect(), css = getComputedStyle(col), card = topic.getBoundingClientRect();
    const reply = col.querySelector('.r-board > .reply')?.offsetHeight || 0;
    // The destination footer is in flow and already included in card.height.
    const top = box.top + col.clientTop + parseFloat(css.paddingTop) + parseFloat(css.getPropertyValue('--board-toolbar'));
    const bottom = Math.min(innerHeight, box.bottom - 6 - (reply ? reply + 14 : 0));
    // The viewport can include an offscreen neighbor whose frame stays deferred.
    // Track its geometry and mount state without forcing that frame to load.
    const visible = WsBoardViewport.visibleNodes().map(n => {
      const r = n.getBoundingClientRect();
      return [n.id, r.top, r.height, n.matches('[data-wb-virtual],[data-wb-stub],[data-wb-pending-frame]')];
    });
    const sample = { top, bottom, cardTop: card.top, cardBottom: card.bottom, height: card.height,
      y: col.scrollTop, max: col.scrollHeight - col.clientHeight, visible };
    const key = JSON.stringify(sample), last = window.wrefLanding;
    const frames = last?.key === key ? last.frames + 1 : 1;
    window.wrefLanding = { key, frames };
    return frames >= 5 && sample;
  }, target);
  const m = await settled.jsonValue();
  await settled.dispose();
  const expectedY = Math.min(m.max, Math.max(0, m.y + m.cardBottom - m.bottom));
  const expectedBottom = m.cardBottom + m.y - expectedY;
  const detail = `${label} expected bottom ${expectedBottom}, measured ${JSON.stringify(m)}`;
  assert(m.top < m.bottom && m.height > 0, detail);
  assert(Math.abs(m.cardBottom - expectedBottom) <= 2, detail);
  if (m.height <= m.bottom - m.top) {
    assert(m.cardTop >= m.top - 2 && m.cardBottom <= m.bottom + 2, detail);
  }
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, reducedMotion: 'reduce' });
    if (topicOnly) applyDefaultTimeouts(context);
    else context.setDefaultTimeout(12000);
    const host = await context.newPage();
    const errors = [];
    const consoleMessages = [];
    const failedRequests = [];
    host.on('requestfailed', r => failedRequests.push({ url: r.url(), error: r.failure() }));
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
          frames, consoleMessages, failedRequests, pageErrors: errors }, null, 2));
        throw error;
      }
    }

    async function frameDiagnostics(error) {
      const frames = await Promise.all(host.frames().map(async frame => ({ url: frame.url(),
        state: await frame.evaluate(() => ({ ready: document.readyState,
          nodes: [...document.querySelectorAll('div.doc-frame[data-doc-key="entry:e201"], iframe[data-doc-key="entry:e201"]')].map(n => ({
            tag: n.tagName, attrs: [...n.attributes].map(a => [a.name, a.value.slice(0, 120)]),
            rect: n.getBoundingClientRect().toJSON(),
            ancestors: [...function* () { for (let p=n.parentElement;p;p=p.parentElement) if (p.tagName === 'DETAILS' || p.tagName === 'SECTION' || p.id === 'bcol' || p === document.documentElement) yield {
              tag: p.tagName, id: p.id, cls: p.className, open: p.open, hidden: p.hidden,
              attrs: [...p.attributes].filter(a => /shell|staged|hidden/.test(a.name)).map(a => [a.name,a.value]),
              near: p.wbNear, banded: !!p.wbBand, display: getComputedStyle(p).display, rect: p.getBoundingClientRect().toJSON() }; }()] }))
        })).catch(e => ({ error: e.message })) })));
      console.error('wref panel diagnostics', JSON.stringify({ error: error.message, frames,
        consoleMessages, failedRequests, pageErrors: errors }, null, 2));
    }
    async function navigate(session) {
      await page.goto(`${base}/s/${session}?frame=1`);
      await waitForLead();
      // Framed sessions stay staged until their shell first shows them.
      await host.evaluate(() => document.getElementById('session').contentWindow.postMessage(
        { wsShell: 'shown', shown: true }, location.origin));
    }
    async function load(mode) {
      await navigate(`wref${mode}`);
      await until(() => page.evaluate(() => !!window.wbHistory && !!window.WsCards), 'production owners initialized');
    }
    async function tab(name) {
      const pane = page.locator(name === 'board' ? '#bcol' : '#convo');
      if (!(await pane.isVisible())) await page.locator(`#tabbar [data-tab="${name}"], ${name === 'board' ? '#conv-right-group [data-cv-right="board"]' : '#conv-sys-group [data-tab-id="main"]'}`).first().click();
      await pane.waitFor({ state: 'visible' });
    }
    async function source(surface, target) {
      await tab(surface === 'chat' || surface === 'update' || surface === 'preview' ? 'chat' : 'board');
      const suffix = `.wbref[data-wb-nav="${target}"]`;
      if (surface === 'board') {
        // Log entries fold into one-line system runs; open the run holding #e200.
        await page.locator('details.system-run:has(#e200)').evaluateAll(runs => runs.forEach(d => { d.open = true; }));
        return page.locator('#e200 .entry-text ' + suffix).first();
      }
      if (surface === 'chat') return page.locator('.fromlead .bub ' + suffix).first();
      if (surface === 'update') return page.locator('.wbupdate-log ' + suffix).first();
      if (surface === 'preview') return page.locator('.wbupdate-panel-body ' + suffix).first();
      const panel = page.locator('#p3');
      await panel.evaluate(n => { n.open = true; });
      await panel.scrollIntoViewIfNeeded();
      // mountFrame replaces the placeholder; the key belongs to the iframe.
      const frameEl = page.locator('iframe[data-doc-key="entry:e201"]');
      try { await frameEl.waitFor(); }
      catch (error) { await frameDiagnostics(error); throw error; }
      const frame = await (await frameEl.elementHandle()).contentFrame();
      return frame.locator(suffix).first();
    }
    const targets = topicOnly ? ['topic-706c616e'] : ['item-42', 'p2', 'topic-706c616e', 'e8'];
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
            if (topicOnly) await assertTopicBottom(page, target, `${mode}/${surface}/${target}/${action}`);
            activations++;
          }
        }
        console.log(`${mode}/${surface}: ${topicOnly ? 'topic' : 'q,p,topic,e'} x click,Enter,Space exact targets passed`);
      }
    }
    if (topicOnly) {
      assert.equal(activations, 45);
      assert.deepEqual(errors, [], 'production page has no uncaught errors');
      console.log(`PASS ${activations} topic activations with exact focus and settled bottom alignment`);
      await context.close();
      return;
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
    await navigate('wrefboardless');
    assert.equal(await page.locator('.fromlead .wbref[data-missing="true"]').count(), 4, 'another session has no borrowed lookup');
    assert.equal(await page.locator('.fromlead [data-wb-nav]').count(), 0);
    await load('open');
    assert.equal(await page.locator('.fromlead .wbref[data-wb-nav]').count(), 5, 'returning session restores its own lookup');
    assert((await page.locator('.fromlead').textContent()).includes('{{42}} {{p2}}'));
    assert.equal(await page.locator('.fromlead code .wbref').count(), 0, 'code remains literal');
    assert(await page.locator('.card.policy .cbar .wbref').count(), 'real policy cbar includes common chips');
    const design = await context.newPage();
    await design.goto(mockup);
    await design.locator('#ctx-5').waitFor();
    assert.equal(await design.locator('[data-style="tonal"]').getAttribute('aria-selected'), 'true', 'linked Variant A selected');
    const visualEvidence = [];
    function style(n) {
      const c = getComputedStyle(n), i = getComputedStyle(n.querySelector('svg'));
      return { background: c.backgroundColor, color: c.color, border: c.borderWidth,
        radius: c.borderRadius, padding: c.padding, font: c.fontFamily, weight: c.fontWeight,
        icon: [i.width, i.height, i.strokeWidth] };
    }
    for (const theme of ['dark', 'light']) {
      await host.evaluate(theme => document.getElementById('session').contentWindow.postMessage(
        { wsShell: 'theme', theme }, location.origin), theme);
      await until(() => page.evaluate(t => document.documentElement.getAttribute('data-theme') === t, theme), 'production theme applied');
      await design.evaluate(theme => document.documentElement.setAttribute('data-theme', theme), theme);
      // Both pages animate chip palette changes for 130 ms. Compare settled colors.
      await page.waitForTimeout(180);
      const production = [
        ['1-topic-question', '#topic-736f75726365'],
        ['2-panel-options', '#e201'],
        ['3-lead-chat', '.fromlead'],
        ['4-update-card', '.wbeffects'],
        ['5-edge-cases', '.card.policy'],
      ];
      for (const [name, selector] of production) {
        await tab(name.startsWith('3') || name.startsWith('4') ? 'chat' : 'board');
        if (name.startsWith('2')) await source('iframe', 'e8');
        const owner = page.locator(selector).first();
        await host.mouse.move(0, 0);
        await owner.screenshot({ path: path.join(artifacts, `production-${theme}-${name}.png`) });
        const chip = owner.locator('.wbref[data-kind="q"]:not([data-missing])').first();
        // The panel's reference lives inside its opaque-origin document.
        const actual = name.startsWith('2') ? await source('iframe', 'item-42') : chip;
        const expected = design.locator(name.startsWith('5') ? '.cbar .wbref[data-kind="q"]' : '#ctx-3 .wbref[data-kind="q"]').first();
        assert.deepEqual(await actual.evaluate(style), await expected.evaluate(style), `${theme}/${name}: tonal style matches approved context`);
        await actual.focus();
        assert.equal(await actual.evaluate(n => getComputedStyle(n).outlineWidth), '2px');
        await owner.screenshot({ path: path.join(artifacts, `production-${theme}-${name}-focus.png`) });
        await actual.hover();
        await page.waitForTimeout(180);
        assert.notEqual(await actual.evaluate(n => getComputedStyle(n).transform), 'none');
        await owner.screenshot({ path: path.join(artifacts, `production-${theme}-${name}-hover.png`) });
        visualEvidence.push(`${theme}/${name}: tonal/icon/focus/hover parity`);
      }
      for (let i = 1; i <= 5; i++) await design.locator(`#ctx-${i}`).screenshot({ path: path.join(artifacts, `mockup-${theme}-context-${i}.png`) });
    }
    fs.writeFileSync(path.join(artifacts, 'visual-evidence.json'), JSON.stringify(visualEvidence, null, 2));
    assert.deepEqual(errors, [], 'production page has no uncaught errors');
    console.log(`PASS ${activations} exact production activations; missing/session/code/provenance guards; dark/light five-context tonal/icon/focus/hover parity and production + approved mockup screenshots`);
    await context.close();
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
