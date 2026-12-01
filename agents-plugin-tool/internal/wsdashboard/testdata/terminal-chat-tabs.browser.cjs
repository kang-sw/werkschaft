const assert = require('node:assert/strict');
const fs = require('node:fs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, controlURL] = process.argv.slice(2);
const shots = process.env.WS_CHAT_TERM_SHOTS;

async function until(fn, what, ms = 10000) {
  const limit = Date.now() + ms;
  for (;;) {
    try { const v = await fn(); if (v) return v; } catch (e) {}
    if (Date.now() > limit) throw new Error('timed out: ' + what);
    await new Promise(r => setTimeout(r, 40));
  }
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

    await tab.goto(base + '/s/livesession');
    const frameHandle = await tab.locator('iframe.sframe.on').elementHandle();
    const page = await frameHandle.contentFrame();
    await page.locator('#ctabs [data-ctab-add-term]').waitFor({ state: 'visible' });

    const initialTabs = await page.evaluate(() => [...document.querySelectorAll('#ctabs > *')].map(el => el.getAttribute('data-ctab') || (el.hasAttribute('data-ctab-add-term') ? 'add-term' : el.className)));
    assert.deepEqual(initialTabs, ['convo', 'files', 'add-term']);
    assert.equal(await page.evaluate(() => window.wsCanCacheSession()), true);
    assert.equal(await page.locator('#agisland').isVisible(), true);
    assert.equal(await page.locator('#chead .csum').isVisible(), true);
    assert.equal(await page.locator('.bcard[data-kind="terminal"]').count(), 0);
    await capture('default-ctabs.png');
    await setTheme('light');
    await capture('default-ctabs-light.png');
    await setTheme('dark');

    // 1. One-click + opens Terminal 1 in grid-area: convo without duplicating a .bcard
    await page.locator('#ctabs [data-ctab-add-term]').click();
    await page.locator('#ctabs .d-ctab-term').waitFor({ state: 'visible' });
    assert.equal(termPosts.length, 1);
    assert.equal(termPosts[0].folder, 'worktree');
    assert.equal(await page.locator('#grid').getAttribute('data-ctab'), 'term');
    assert.equal(await page.locator('#chead .csum').isVisible(), false);
    assert.equal(await page.locator('#chead .fsum').isVisible(), false);
    assert.equal(await page.locator('#agisland').isVisible(), false);
    assert.equal(await page.evaluate(() => window.wsCanCacheSession()), false);
    assert.equal(await page.locator('.bcard[data-kind="terminal"]').count(), 0);

    await until(() => page.evaluate(() => {
      const pane = document.querySelector('#cterm-panes .d-tpane[data-active]');
      return !!(pane && pane.querySelector('.xterm-helper-textarea'));
    }), 'tab 1 xterm mount');
    const tid1 = await page.locator('#ctabs .d-ctab-term').first().getAttribute('data-ctab-tid');
    await page.evaluate(() => {
      const pane = document.querySelector('#cterm-panes .d-tpane[data-active]');
      window.__xtermEl1 = pane.querySelector('.xterm');
    });

    const input1 = page.locator('#cterm-panes .d-tpane[data-active] textarea.xterm-helper-textarea');
    await input1.focus();
    await input1.pressSequentially('echo TAB1-OK', { delay: 10 });
    await input1.press('Enter');
    await until(() => page.evaluate(() => (document.querySelector('#cterm-panes .d-tpane[data-active]')?.textContent || '').includes('TAB1-OK')), 'TAB1-OK output');

    // 2. Switch to 대화 -> verify xterm DOM/WS preserved + tdot lights up on incoming entry while on terminal tab
    await page.locator('#ctabs [data-ctab="convo"]').click();
    assert.equal(await page.locator('#grid').getAttribute('data-ctab'), 'convo');
    assert.equal(await page.locator('#convo').isVisible(), true);
    assert.equal(await page.locator('#cterm-panes').isVisible(), false);
    assert.equal(await page.locator('#agisland').isVisible(), true);
    assert.equal(await page.evaluate(() => document.querySelector('#cterm-panes .d-tpane .xterm') === window.__xtermEl1), true);

    await page.locator('#ctabs [data-ctab-term]').first().click();
    assert.equal(await page.locator('#grid').getAttribute('data-ctab'), 'term');
    assert.equal(await page.evaluate(() => document.querySelector('#cterm-panes .d-tpane[data-active] .xterm') === window.__xtermEl1), true);
    assert.equal(wsOpens.length, 1, 'switching back must reuse the existing WebSocket');
    assert.equal(await page.evaluate(() => document.activeElement === document.querySelector('#cterm-panes .d-tpane[data-active] textarea.xterm-helper-textarea')), true, 're-activating terminal tab focuses xterm');

    // A resize re-syncs the visible terminal pane without taking focus from the composer.
    await page.locator('#composer .cfield').click();
    assert.equal(await page.evaluate(() => !!document.activeElement.closest('#composer')), true, 'composer took focus');
    await tab.setViewportSize({ width: 1400, height: 880 });
    await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    await tab.setViewportSize({ width: 1440, height: 900 });
    await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    assert.equal(await page.locator('#grid').getAttribute('data-ctab'), 'term');
    assert.equal(await page.evaluate(() => !!document.activeElement.closest('#composer')), true, 'resize keeps composer focus');

    await fetch(controlURL, { method: 'POST' });
    await until(() => page.evaluate(() => !!document.querySelector('#ctabs [data-ctab="convo"] .tdot.on')), 'convo tdot lights up while terminal tab active');

    // 3. Add Terminal 2 + capture active-term-tabs.png
    const storeKey = await page.evaluate(() => Object.keys(localStorage).find(k => k.startsWith('ws.dashboard.cterm.')));
    assert.ok(storeKey, 'chat terminal tab placement is saved');
    await page.evaluate(key => {
      const tabs = JSON.parse(localStorage.getItem(key));
      tabs.push({ id: 'other-window-tab', num: 1 });
      localStorage.setItem(key, JSON.stringify(tabs));
    }, storeKey);
    await page.locator('#ctabs [data-ctab-add-term]').click();
    await until(() => page.evaluate(() => document.querySelectorAll('#ctabs .d-ctab-term').length === 2), 'tab 2 added');
    assert.equal(await page.evaluate(key => JSON.parse(localStorage.getItem(key)).some(x => x.id === 'other-window-tab'), storeKey), true, 'adding a tab preserves another window\'s saved tab');
    await page.evaluate(key => localStorage.setItem(key, JSON.stringify(JSON.parse(localStorage.getItem(key)).filter(x => x.id !== 'other-window-tab'))), storeKey);
    assert.deepEqual(await page.evaluate(() => [...document.querySelectorAll('#ctabs .d-ctab-btn .d-ctab-label')].map(n => n.textContent)), ['터미널 1', '터미널 2']);
    assert.equal(await page.locator('.bcard[data-kind="terminal"]').count(), 0);
    await until(() => page.evaluate(() => {
      const pane = document.querySelector('#cterm-panes .d-tpane[data-active]');
      return !!(pane && pane.querySelector('.xterm-helper-textarea'));
    }), 'tab 2 xterm mount');
    const input2 = page.locator('#cterm-panes .d-tpane[data-active] textarea.xterm-helper-textarea');
    await input2.focus();
    await input2.pressSequentially('echo TAB2-OK', { delay: 10 });
    await input2.press('Enter');
    await until(() => page.evaluate(() => (document.querySelector('#cterm-panes .d-tpane[data-active]')?.textContent || '').includes('TAB2-OK')), 'TAB2-OK output');
    await capture('active-term-tabs.png');
    await setTheme('light');
    await capture('active-term-tabs-light.png');
    await setTheme('dark');

    // 4. Coexistence with board terminal card + reload persistence
    await page.locator('#board-term-slot .tnew').click();
    await page.locator('#board-term-slot .tpop .topt').first().click();
    await until(() => page.evaluate(() => document.querySelectorAll('.bcard[data-kind="terminal"]').length === 1), 'board terminal card created');
    assert.equal(await page.locator('#ctabs .d-ctab-term').count(), 2);

    await tab.reload();
    const page2 = await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await until(() => page2.evaluate(() => document.querySelectorAll('#ctabs .d-ctab-term').length === 2 && document.querySelectorAll('.bcard[data-kind="terminal"]').length === 1), 'reload restores 2 tabs and 1 card');
    await page2.locator(`#ctabs [data-ctab-term="${tid1}"]`).click();
    await until(() => page2.evaluate(() => (document.querySelector('#cterm-panes .d-tpane[data-active]')?.textContent || '').includes('TAB1-OK')), 'reloaded tab 1 replays scrollback');

    // 5. Close tabs via × (tab 2 -> switches to tab 1, then tab 1 -> switches to convo)
    const dialog = page2.locator('dialog.ws-confirm');
    const cancelClose = dialog.getByRole('button', { name: '취소', exact: true });
    const acceptClose = dialog.getByRole('button', { name: '확인', exact: true });
    const closeSecond = page2.locator('#ctabs .d-ctab-close').nth(1);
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
    assert.equal(await page2.locator('#ctabs .d-ctab-term').count(), 2, 'cancelled close keeps running tab');
    assert.equal(termCloses.length, 0);
    await closeSecond.click();
    await closeSecond.evaluate(b => b.click());
    assert.equal(await dialog.count(), 1);
    await acceptClose.press('Enter');
    await until(() => page2.evaluate(() => document.querySelectorAll('#ctabs .d-ctab-term').length === 1), 'tab 2 closed');
    assert.equal(await page2.locator('#grid').getAttribute('data-ctab'), 'term');
    await page2.locator('#ctabs .d-ctab-close').first().click();
    await acceptClose.click();
    await until(() => page2.evaluate(() => document.querySelectorAll('#ctabs .d-ctab-term').length === 0), 'tab 1 closed');
    assert.equal(await page2.locator('#grid').getAttribute('data-ctab'), 'convo');
    assert.equal(await page2.evaluate(() => window.WsTerm.cacheSafe()), true);
    assert.equal(await page2.evaluate(() => window.wsCanCacheSession()), false, 'board terminal card still keeps session uncached');
    await page2.locator('.bcard[data-kind="terminal"] .bc-close').click();
    await cancelClose.press('Escape');
    await dialog.waitFor({ state: 'detached' });
    assert.equal(await page2.locator('.bcard[data-kind="terminal"]').count(), 1);
    await page2.locator('.bcard[data-kind="terminal"] .bc-close').click();
    await acceptClose.click();
    await until(() => page2.evaluate(() => document.querySelectorAll('.bcard[data-kind="terminal"]').length === 0), 'board terminal card closed');
    assert.equal(await page2.evaluate(() => window.wsCanCacheSession()), true);
    assert.equal(termCloses.length, 3);


    // Explicit close removes a running terminal from every browser viewer.
    for (const kind of ['tab', 'card']) {
      if (kind === 'tab') await page2.locator('#ctabs [data-ctab-add-term]').click();
      else {
        await page2.locator('#board-term-slot .tnew').click();
        await page2.locator('#board-term-slot .tpop .topt').first().click();
      }
      const selector = kind === 'tab' ? '#cterm-panes .d-tpane' : '.bcard[data-kind="terminal"]';
      await page2.locator(selector + ' textarea').waitFor();
      const peer = await context.newPage();
      await peer.goto(base + '/s/livesession');
      const other = await (await peer.locator('iframe.sframe.on').elementHandle()).contentFrame();
      await other.locator(selector).waitFor({ state: 'attached' });
      if (kind === 'tab') await other.locator('#ctabs [data-ctab-term]').click();
      await other.locator(selector + ' textarea').waitFor();
      await page2.locator(kind === 'tab' ? '#ctabs .d-ctab-close' : selector + ' .bc-close').click();
      await acceptClose.click();
      await until(async () => await other.locator(selector).count() === 0 && await page2.locator(selector).count() === 0, kind + ' explicit close removes both viewers');
      await peer.close();
    }

    // A disconnected view that misses exit must reconcile away.
    for (const kind of ['tab', 'card']) {
      if (kind === 'tab') await page2.locator('#ctabs [data-ctab-add-term]').click();
      else {
        await page2.locator('#board-term-slot .tnew').click();
        await page2.locator('#board-term-slot .tpop .topt').first().click();
      }
      const selector = kind === 'tab' ? '#cterm-panes .d-tpane' : '.bcard[data-kind="terminal"]';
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
    // Reaped terminals remain readable until Close, for both placements.
    for (const kind of ['tab', 'card']) {
      if (kind === 'tab') await page2.locator('#ctabs [data-ctab-add-term]').click();
      else {
        await page2.locator('#board-term-slot .tnew').click();
        await page2.locator('#board-term-slot .tpop .topt').first().click();
      }
      const selector = kind === 'tab' ? '#cterm-panes .d-tpane' : '.bcard[data-kind="terminal"]';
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
      if (kind === 'tab') await page2.locator('#ctabs [data-ctab-add-term]').click();
      else {
        await page2.locator('#board-term-slot .tnew').click();
        await page2.locator('#board-term-slot .tpop .topt').first().click();
      }
      const selector = kind === 'tab' ? '#cterm-panes .d-tpane' : '.bcard[data-kind="terminal"]';
      await page2.locator(selector + ' textarea').waitFor();
      const closePath = await page2.evaluate(() => {
        const term = window.__disposalTerm, viewport = term._core.viewport;
        const ws = window.__terminalSockets.at(-1);
        viewport.syncScrollArea(true);
        setTimeout(() => viewport.syncScrollArea(), 0);
        viewport.reset();
        viewport._refresh();
        if (viewport._refreshAnimationFrame == null) throw new Error('viewport refresh was not queued');
        // Use the ordinary server-close handler for both card and tab.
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
    // Reload prunes a retained tab's placement instead of resurrecting it.
    await page2.locator('#ctabs [data-ctab-add-term]').click();
    const lastInput = page2.locator('#cterm-panes .d-tpane textarea');
    await lastInput.waitFor(); await lastInput.focus();
    await lastInput.pressSequentially('exit'); await lastInput.press('Enter');
    await page2.locator('#cterm-panes .tm-end').waitFor({ state: 'visible' });
    await until(() => page2.evaluate(async () => (await (await fetch('/s/livesession/terminals')).json()).terminals.length === 0), 'reload tab reaped');
    await page2.locator('#board-term-slot .tnew').click();
    await page2.locator('#board-term-slot .tpop .topt').first().click();
    const reloadCard = page2.locator('.bcard[data-kind="terminal"]');
    const cardInput = reloadCard.locator('textarea');
    await cardInput.waitFor(); await cardInput.focus();
    await cardInput.pressSequentially('exit'); await cardInput.press('Enter');
    await reloadCard.locator('.tm-end').waitFor({ state: 'visible' });
    await until(() => page2.evaluate(async () => (await (await fetch('/s/livesession/terminals')).json()).terminals.length === 0), 'reload card reaped');
    await tab.reload();
    const restored = await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await restored.locator('#ctabs [data-ctab-add-term]').waitFor();
    await until(() => restored.evaluate(() => !localStorage.getItem('ws.dashboard.cterm.livesession')), 'stale storage pruned');
    // Card restoration can finish after the first list request began; its
    // birth guard leaves pruning to the next reconciliation. Await the UI too.
    await until(async () => await restored.locator('.d-ctab-term, .bcard[data-kind="terminal"]').count() === 0, 'stale terminal views pruned');
    assert.equal(errors.length, 0, 'unexpected pageerrors: ' + errors.join('; '));
  } finally {
    await browser.close();
  }
})();
