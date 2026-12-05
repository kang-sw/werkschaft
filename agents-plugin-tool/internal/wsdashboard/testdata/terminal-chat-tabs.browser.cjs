const assert = require('node:assert/strict');
const fs = require('node:fs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, controlURL] = process.argv.slice(2);
const shots = process.env.WS_CHAT_TERM_SHOTS;

// Terminals beside the conversation live in the conversation gallery: the
// strip's persistent + page opens one in a new tab (a terminal card on its own page),
// the strip's dots switch pages and their x closes a tab.
const CONV_TERM = '#conv-pages .bcard[data-kind="terminal"]';
const ACTIVE_TERM = '#conv-pages .conv-page-panel:not([data-cv-off]) .bcard[data-kind="terminal"]';
const BOARD_TERM = '.bcard[data-kind="terminal"]:not(#conv-pages *)';
const DOTS = '#conv-user-dots .gal-dot.page';
const CLOSES = '#conv-user-dots .conv-dot-close';
const MAIN_DOT = '#conv-sys-group [data-tab-id="main"]';

async function until(fn, what, ms = 10000) {
  const limit = Date.now() + ms;
  for (;;) {
    try { const v = await fn(); if (v) return v; } catch (e) {}
    if (Date.now() > limit) throw new Error('timed out: ' + what);
    await new Promise(r => setTimeout(r, 40));
  }
}

async function addTerm(p) {
  await p.locator('#conv-tab-add').click();
  await p.locator('#conv-plus .gl-card[data-launch="term"]').click();
}

(async () => {
  if (shots) fs.mkdirSync(shots, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'ko-KR' });
    await context.addInitScript(() => {
      const Native = window.WebSocket;
      window.__terminalSockets = [];
      window.WebSocket = class extends Native {
        constructor(url, protocols) {
          super(url, protocols);
          if (String(url).includes('/terminals/')) window.__terminalSockets.push(this);
        }
      };
    });
    await context.addCookies([
      { name: 'ws_dashboard_theme', value: 'dark', url: base },
      { name: 'ws_dashboard_lang', value: 'ko', url: base }
    ]);
    const tab = await context.newPage(), errors = [], termPosts = [], termCloses = [], wsOpens = [];
    async function capture(name) { if (shots) await tab.screenshot({ path: shots + '/' + name }); }
    async function setTheme(theme) {
      await tab.evaluate(theme => {
        const button = document.querySelector('[data-theme-set="' + theme + '"]');
        if (!button) throw new Error('missing theme toggle: ' + theme);
        button.click();
      }, theme);
      await until(() => tab.evaluate(theme => document.documentElement.getAttribute('data-theme') === theme, theme), theme + ' shell theme');
      await until(() => page.evaluate(theme => document.documentElement.getAttribute('data-theme') === theme, theme), theme + ' session theme');
    }
    function recordError(e) { errors.push(e.message); console.error('pageerror:', e.stack); }
    tab.on('pageerror', recordError);
    context.on('page', p => p.on('pageerror', recordError));
    tab.on('request', r => {
      const u = new URL(r.url());
      if (u.pathname === '/s/livesession/terminals' && r.method() === 'POST') termPosts.push(r.postDataJSON());
      if (/^\/s\/livesession\/terminals\/[^/]+\/close$/.test(u.pathname) && r.method() === 'POST') termCloses.push(u.pathname);
    });
    tab.on('websocket', ws => {
      if (ws.url().includes('/terminals/')) wsOpens.push(ws.url());
    });
    const noCterm = p => p.evaluate(() => Object.keys(localStorage).every(k => !k.startsWith('ws.dashboard.cterm.')));

    await tab.goto(base + '/s/livesession');
    const frameHandle = await tab.locator('iframe.sframe.on').elementHandle();
    const page = await frameHandle.contentFrame();
    await page.locator('#conv-tab-add').waitFor({ state: 'visible' });

    assert.equal(await page.locator('#ctabs').count(), 0, 'the column tabs are retired');
    assert.equal(await page.locator(DOTS).count(), 0, 'no user tab before a launch');
    assert.equal(await page.locator(MAIN_DOT).getAttribute('aria-selected'), 'true');
    assert.equal(await page.evaluate(() => window.wsCanCacheSession()), true);
    assert.equal(await page.locator('#agisland').isVisible(), true);
    assert.equal(await page.locator('#conv-strip .csum, #conv-wheel-hint, .modelhistory-trigger').count(), 0);
    for (const id of ['conv-tab-strip-meta', 'conv-tab-strip-prev', 'conv-tab-strip-next', 'conv-tab-strip-dots']) {
      assert.equal(await page.locator('#' + id).count(), 0, 'retired header element is absent: ' + id);
    }
    assert.equal(await page.locator('#conv-tab-add').count(), 1, 'header cleanup preserves the launcher');
    assert.equal(await page.locator('.bcard[data-kind="terminal"]').count(), 0);
    await capture('default-ctabs.png');
    await setTheme('light');
    await capture('default-ctabs-light.png');
    await setTheme('dark');

    // 1. + -> Terminal opens Terminal 1 on its own gallery page, as one card.
    await addTerm(page);
    await page.locator(DOTS).waitFor({ state: 'visible' });
    assert.equal(await page.locator('#conv-plus').isHidden(), true, 'the launcher page yields to the new terminal');
    assert.equal(await page.locator('#conv-plus').count(), 1, 'launcher stays mounted after creation');
    assert.equal(await page.locator('#conv-tab-add').isVisible(), true, 'launcher remains available after terminal creation');
    assert.equal(termPosts.length, 1);
    assert.equal(termPosts[0].folder, 'worktree');
    const tabId1 = await page.evaluate(() => window.WsCards.convo.active());
    assert.notEqual(tabId1, 'main');
    assert.equal(await page.locator('#conv-gal').getAttribute('data-cv-active'), tabId1);
    assert.equal(await page.locator('#agisland').isVisible(), false);
    assert.equal(await page.locator('#convo').isVisible(), false);
    assert.equal(await page.evaluate(() => window.wsCanCacheSession()), false);
    assert.equal(await page.locator('.bcard[data-kind="terminal"]').count(), 1, 'one terminal card, no board duplicate');
    assert.equal(await page.locator(CONV_TERM).count(), 1);
    assert.match(await page.locator(DOTS).first().getAttribute('data-icon'), /terminal/);

    await until(() => page.evaluate(sel => !!document.querySelector(sel + ' .xterm-helper-textarea'), ACTIVE_TERM), 'tab 1 xterm mount');
    await page.evaluate(sel => { window.__xtermEl1 = document.querySelector(sel + ' .xterm'); }, ACTIVE_TERM);

    const input1 = page.locator(ACTIVE_TERM + ' textarea.xterm-helper-textarea');
    await input1.focus();
    await input1.pressSequentially('echo TAB1-OK', { delay: 10 });
    await input1.press('Enter');
    await until(() => page.evaluate(sel => (document.querySelector(sel)?.textContent || '').includes('TAB1-OK'), ACTIVE_TERM), 'TAB1-OK output');

    // 2. Switch to the conversation -> xterm DOM/WS preserved; the main dot
    // lights on an incoming entry while the terminal page shows.
    await page.locator(MAIN_DOT).click();
    assert.equal(await page.locator('#conv-gal').getAttribute('data-cv-active'), 'main');
    assert.equal(await page.locator('#convo').isVisible(), true);
    assert.equal(await page.locator(CONV_TERM).isVisible(), false);
    assert.equal(await page.locator('#agisland').isVisible(), true);
    assert.equal(await page.evaluate(sel => document.querySelector(sel + ' .xterm') === window.__xtermEl1, CONV_TERM), true);

    const dot1 = page.locator(`${DOTS}[data-tab-id="${tabId1}"]`);
    await dot1.click();
    assert.equal(await page.locator('#conv-gal').getAttribute('data-cv-active'), tabId1);
    assert.equal(await page.evaluate(sel => document.querySelector(sel + ' .xterm') === window.__xtermEl1, ACTIVE_TERM), true);
    assert.equal(wsOpens.length, 1, 'switching back must reuse the existing WebSocket');
    assert.equal(await dot1.evaluate(b => b === document.activeElement && b.getAttribute('aria-selected') === 'true'), true, 'the re-activated tab dot is selected and keeps focus');

    // A resize re-syncs the visible terminal page without taking focus.
    await tab.setViewportSize({ width: 1400, height: 880 });
    await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    await tab.setViewportSize({ width: 1440, height: 900 });
    await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    assert.equal(await page.locator('#conv-gal').getAttribute('data-cv-active'), tabId1);
    assert.equal(await dot1.evaluate(b => b === document.activeElement), true, 'resize keeps focus');

    await fetch(controlURL, { method: 'POST' });
    await until(() => page.evaluate(sel => !!document.querySelector(sel + ' .tdot.on'), MAIN_DOT), 'main dot lights up while the terminal page shows');

    // 3. Add Terminal 2 + capture active-term-tabs.png
    await addTerm(page);
    await until(() => page.evaluate(sel => document.querySelectorAll(sel).length === 2, DOTS), 'tab 2 added');
    const tabId2 = await page.evaluate(() => window.WsCards.convo.active());
    assert.notEqual(tabId2, tabId1);
    assert.equal(await page.locator(CONV_TERM).count(), 2);
    assert.equal(await page.locator('.bcard[data-kind="terminal"]').count(), 2);
    assert.deepEqual(await page.evaluate(sel => [...document.querySelectorAll(sel)].map(n => !!n.getAttribute('aria-label')), DOTS), [true, true], 'each tab dot is named by its card');
    await until(() => page.evaluate(sel => !!document.querySelector(sel + ' .xterm-helper-textarea'), ACTIVE_TERM), 'tab 2 xterm mount');
    const input2 = page.locator(ACTIVE_TERM + ' textarea.xterm-helper-textarea');
    await input2.focus();
    await input2.pressSequentially('echo TAB2-OK', { delay: 10 });
    await input2.press('Enter');
    await until(() => page.evaluate(sel => (document.querySelector(sel)?.textContent || '').includes('TAB2-OK'), ACTIVE_TERM), 'TAB2-OK output');
    await capture('active-term-tabs.png');
    await setTheme('light');
    await capture('active-term-tabs-light.png');
    await setTheme('dark');

    // 4. Coexistence with board terminal card + reload persistence
    await page.locator('#board-term-slot .tnew').click();
    await page.locator('#board-term-slot .tpop .topt').first().click();
    await until(() => page.evaluate(sel => document.querySelectorAll(sel).length === 1, BOARD_TERM), 'board terminal card created');
    assert.equal(await page.locator(CONV_TERM).count(), 2);

    await tab.reload();
    const page2 = await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await until(() => page2.evaluate(([c, b, d]) => document.querySelectorAll(c).length === 2 && document.querySelectorAll(b).length === 1 && document.querySelectorAll(d).length === 2, [CONV_TERM, BOARD_TERM, DOTS]), 'reload restores 2 tabs and 1 card');
    await page2.locator(`${DOTS}[data-tab-id="${tabId1}"]`).click();
    await until(() => page2.evaluate(sel => (document.querySelector(sel)?.textContent || '').includes('TAB1-OK'), ACTIVE_TERM), 'reloaded tab 1 replays scrollback');

    // 5. Close tabs via x (tab 2, then tab 1 -> back to the conversation)
    const dialog = page2.locator('dialog.ws-confirm');
    const cancelClose = dialog.getByRole('button', { name: '취소', exact: true });
    const acceptClose = dialog.getByRole('button', { name: '확인', exact: true });
    const closeSecond = page2.locator(`#conv-user-dots .conv-dot-wrap:has([data-tab-id="${tabId2}"]) .conv-dot-close`);
    await page2.locator(`${DOTS}[data-tab-id="${tabId2}"]`).focus();
    await until(() => closeSecond.evaluate(el => +getComputedStyle(el).opacity === 1), 'focus exposes terminal close');
    await page2.locator(`${DOTS}[data-tab-id="${tabId2}"]`).hover();
    await until(() => closeSecond.evaluate(el => +getComputedStyle(el).opacity === 1), 'hover exposes terminal close');
    await closeSecond.click();
    await cancelClose.waitFor({ state: 'visible' });
    assert.equal(await cancelClose.evaluate(b => b === document.activeElement), true);
    await cancelClose.press('Escape');
    await dialog.waitFor({ state: 'detached' });
    assert.equal(await closeSecond.evaluate(b => b === document.activeElement), true);
    assert.equal(termCloses.length, 0);
    await closeSecond.click();
    await cancelClose.click();
    await dialog.waitFor({ state: 'detached' });
    assert.equal(await page2.locator(DOTS).count(), 2, 'cancelled close keeps running tab');
    assert.equal(termCloses.length, 0);
    await closeSecond.click();
    await closeSecond.evaluate(b => b.click());
    assert.equal(await dialog.count(), 1);
    await acceptClose.press('Enter');
    await until(() => page2.evaluate(sel => document.querySelectorAll(sel).length === 1, DOTS), 'tab 2 closed');
    assert.equal(await page2.locator('#conv-gal').getAttribute('data-cv-active'), tabId1);
    await page2.locator(CLOSES).first().click();
    await acceptClose.click();
    await until(() => page2.evaluate(sel => document.querySelectorAll(sel).length === 0, DOTS), 'tab 1 closed');
    assert.equal(await page2.locator('#conv-gal').getAttribute('data-cv-active'), 'main');
    assert.equal(await page2.locator('#convo').isVisible(), true);
    assert.equal(await page2.evaluate(() => window.WsTerm.cacheSafe()), true);
    assert.equal(await page2.evaluate(() => window.wsCanCacheSession()), false, 'board terminal card still keeps session uncached');
    await page2.locator(BOARD_TERM + ' .bc-close').click();
    await cancelClose.press('Escape');
    await dialog.waitFor({ state: 'detached' });
    assert.equal(await page2.locator(BOARD_TERM).count(), 1);
    await page2.locator(BOARD_TERM + ' .bc-close').click();
    await acceptClose.click();
    await until(() => page2.evaluate(() => document.querySelectorAll('.bcard[data-kind="terminal"]').length === 0), 'board terminal card closed');
    assert.equal(await page2.evaluate(() => window.wsCanCacheSession()), true);
    assert.equal(termCloses.length, 3);

    async function open(kind) {
      if (kind === 'tab') await addTerm(page2);
      else {
        await page2.locator('#board-term-slot .tnew').click();
        await page2.locator('#board-term-slot .tpop .topt').first().click();
      }
      return kind === 'tab' ? CONV_TERM : BOARD_TERM;
    }

    // Explicit close removes a running terminal from every browser viewer.
    for (const kind of ['tab', 'card']) {
      const selector = await open(kind);
      await page2.locator(selector + ' textarea').waitFor();
      const peer = await context.newPage();
      await peer.goto(base + '/s/livesession');
      const other = await (await peer.locator('iframe.sframe.on').elementHandle()).contentFrame();
      await other.locator(selector).waitFor({ state: 'attached' });
      if (kind === 'tab') await other.locator(DOTS).click();
      await other.locator(selector + ' textarea').waitFor();
      await page2.locator(kind === 'tab' ? CLOSES : selector + ' .bc-close').click();
      await acceptClose.click();
      await until(async () => await other.locator(selector).count() === 0 && await page2.locator(selector).count() === 0, kind + ' explicit close removes both viewers');
      await peer.close();
    }

    // A disconnected view that misses exit must reconcile away.
    for (const kind of ['tab', 'card']) {
      const selector = await open(kind);
      await page2.locator(selector + ' textarea').waitFor();
      await page2.evaluate(async () => {
        const viewer = window.__terminalSockets.at(-1);
        const controller = new WebSocket(viewer.url);
        await new Promise((resolve, reject) => { controller.onopen = resolve; controller.onerror = reject; });
        viewer.close();
        controller.send(JSON.stringify({ t: 'in', data: 'exit\r' }));
        await new Promise(resolve => { controller.onclose = resolve; });
      });
      await page2.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
      await until(async () => await page2.locator(selector).count() === 0, kind + ' missed exit drops');
      const opens = wsOpens.length;
      await new Promise(r => setTimeout(r, 1800));
      assert.equal(wsOpens.length, opens, kind + ' missing view stops retrying');
    }
    assert.equal(await page2.locator(DOTS).count(), 0, 'a dropped terminal takes its tab along');
    // Reaped terminals remain readable until Close, for both placements.
    for (const kind of ['tab', 'card']) {
      const selector = await open(kind);
      const view = page2.locator(selector);
      const input = view.locator('textarea.xterm-helper-textarea');
      await input.waitFor(); await input.focus();
      await input.pressSequentially('echo FINAL-REAP; exit 7', { delay: 5 });
      await input.press('Enter');
      await view.locator('.tm-end').waitFor({ state: 'visible' });
      await until(() => page2.evaluate(async () => (await (await fetch('/s/livesession/terminals')).json()).terminals.length === 0), kind + ' reaped');
      const opens = wsOpens.length;
      await page2.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
      await new Promise(r => setTimeout(r, 1800));
      assert.equal(wsOpens.length, opens, kind + ' does not reconnect after exit');
      assert.ok((await view.textContent()).includes('FINAL-REAP'));
      await view.locator('.tm-end button').click();
      await until(async () => await view.count() === 0, kind + ' closes without confirmation');
      assert.equal(await page2.locator('dialog.ws-confirm').count(), 0);
    }
    // Close synchronously with xterm viewport work still queued. The
    // constructor timeout and reset frame in 5.5 both call syncScrollArea
    // after dispose unless the viewer guards them.
    await page2.evaluate(() => {
      const Native = window.Terminal;
      window.Terminal = class extends Native {
        constructor(options) { super(options); window.__disposalTerm = this; }
      };
    });
    for (const kind of ['tab', 'card']) {
      const selector = await open(kind);
      await page2.locator(selector + ' textarea').waitFor();
      const closePath = await page2.evaluate(() => {
        const term = window.__disposalTerm, viewport = term._core.viewport;
        const ws = window.__terminalSockets.at(-1);
        viewport.syncScrollArea(true);
        setTimeout(() => viewport.syncScrollArea(), 0);
        viewport.reset();
        viewport._refresh();
        if (viewport._refreshAnimationFrame == null) throw new Error('viewport refresh was not queued');
        // Use the ordinary server-close handler for both placements.
        ws.onmessage({ data: JSON.stringify({ t: 'closed' }) });
        if (!term._core._isDisposed) throw new Error('terminal was not disposed');
        if (viewport._refreshAnimationFrame != null) throw new Error('viewport refresh was not cancelled');
        return new URL(ws.url).pathname.replace(/\/ws$/, '/close');
      });
      await until(async () => await page2.locator(selector).count() === 0, kind + ' disposed with pending callbacks');
      await page2.evaluate(() => new Promise(resolve => setTimeout(() => requestAnimationFrame(() => requestAnimationFrame(resolve)), 100)));
      assert.equal(errors.length, 0, kind + ' pending callbacks produce zero page errors');
      assert.equal(await page2.evaluate(async path => (await fetch(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{}' })).ok, closePath), true);
    }
    // Reload prunes a retained tab's card instead of resurrecting it.
    await addTerm(page2);
    const lastInput = page2.locator(CONV_TERM + ' textarea');
    await lastInput.waitFor(); await lastInput.focus();
    await lastInput.pressSequentially('exit'); await lastInput.press('Enter');
    await page2.locator(CONV_TERM + ' .tm-end').waitFor({ state: 'visible' });
    await until(() => page2.evaluate(async () => (await (await fetch('/s/livesession/terminals')).json()).terminals.length === 0), 'reload tab reaped');
    await page2.locator('#board-term-slot .tnew').click();
    await page2.locator('#board-term-slot .tpop .topt').first().click();
    const reloadCard = page2.locator(BOARD_TERM);
    const cardInput = reloadCard.locator('textarea');
    await cardInput.waitFor(); await cardInput.focus();
    await cardInput.pressSequentially('exit'); await cardInput.press('Enter');
    await reloadCard.locator('.tm-end').waitFor({ state: 'visible' });
    await until(() => page2.evaluate(async () => (await (await fetch('/s/livesession/terminals')).json()).terminals.length === 0), 'reload card reaped');
    await tab.reload();
    const restored = await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await restored.locator('#conv-tab-add').waitFor();
    // Card restoration can finish after the first list request began; its
    // birth guard leaves pruning to the next reconciliation. Await the UI too.
    await until(async () => await restored.locator(`${DOTS}, .bcard[data-kind="terminal"]`).count() === 0, 'stale terminal views pruned');
    await until(() => restored.evaluate(() => {
      const k = Object.keys(localStorage).find(k => k.startsWith('ws.dashboard.cards.') && k.endsWith('.convo'));
      const rec = k && JSON.parse(localStorage.getItem(k));
      return !!rec && !rec.cards.some(c => c.kind === 'terminal');
    }), 'stale conversation-gallery record pruned');
    assert.equal(await noCterm(restored), true, 'the retired column-tab store is never written');
    assert.equal(errors.length, 0, 'unexpected pageerrors: ' + errors.join('; '));
  } finally {
    await browser.close();
  }
})();
