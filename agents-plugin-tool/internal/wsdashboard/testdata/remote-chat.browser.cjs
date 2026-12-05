// Production shell and shared module against deterministic localhost transports.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const base = process.argv[2];
const row = id => `#r-rail .rs[data-rid="${id}"]`;
(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const theme of ['dark', 'light']) {
      const context = await browser.newContext({ viewport: { width: 1680, height: 1000 }, locale: 'en-US', colorScheme: theme });
      await context.addCookies([{ name: 'ws_dashboard_lang', value: 'en', url: base }, { name: 'ws_dashboard_theme', value: theme, url: base }]);
      const page = await context.newPage();
      const errors = []; page.on('pageerror', e => errors.push(e.message));
      let moduleRequests = 0, sockets = 0;
      page.on('request', request => { if (/\/s\/remote-chat-[a-f0-9]{24}\.mjs$/.test(request.url())) moduleRequests++; });
      const entries = ['discuss', 'mainlead', 'cirow', 'sosterm', 'execfour', 'execfive', 'execone', 'exectwo', 'execthree'].map((id, i) => ({
        session_reply_id: id, session_label: id, dir_name: 'Project', branch_name: 'topic', harness: 'claude', hosted: false,
        binding_mode: i === 0 ? 'remote_bound' : 'unbound', delivery_mode: 'auto-wake', turn_state: 'idle', status: 'active', updated_at: new Date().toISOString()
      }));
      const mutations = [];
      await page.route('**/api/remote/**', async route => {
        const request = route.request(), path = new URL(request.url()).pathname;
        let body;
        if (path.endsWith('/binding')) {
          const id = decodeURIComponent(path.split('/').at(-2)), entry = entries.find(e => e.session_reply_id === id);
          entry.binding_mode = request.postDataJSON().binding_mode; mutations.push({ id, mode: entry.binding_mode });
          body = { entry };
        } else if (path.endsWith('/sessions')) body = { entries };
        else if (path.endsWith('/serve/status')) body = { host_id: 'desktop', host_name: 'Desktop', transport_kind: 'local_only', relay_url: '', has_host_token: false, connection_state: 'disconnected', last_error: '', paired_count: 0 };
        else if (path.endsWith('/devices')) body = { devices: [] };
        else if (path.endsWith('/cf-deploy/status')) body = { job_id: '', state: 'idle', step: '' };
        else body = {};
        await route.fulfill({ contentType: 'application/json', body: JSON.stringify(body) });
      });
      await page.routeWebSocket('**/api/remote/local/ws', ws => {
        sockets++;
        ws.send(JSON.stringify({ v: 1, type: 'directory_snapshot', entries, ts: new Date().toISOString() }));
        ws.onMessage(raw => {
          const frame = JSON.parse(raw);
          if (frame.type === 'ping') ws.send(JSON.stringify({ type: 'pong' }));
        });
      });
      const noBridgeContext = await browser.newContext();
      const noBridgePage = await noBridgeContext.newPage();
      let directoryRequests = 0;
      noBridgePage.on('request', request => { if (new URL(request.url()).pathname === '/api/remote/sessions') directoryRequests++; });
      await noBridgePage.goto(base + '/s/discuss');
      assert.equal(directoryRequests, 0, 'no bridge performs no initial directory prefetch');
      await noBridgeContext.close();
      await page.bringToFront();
      // Keep server responses intact: fulfilling routed HTML changes Chromium's
      // local-network attribution and blocks the real rail WebSocket.
      await page.addInitScript(() => {
        const observer = new MutationObserver(() => {
          const trigger = document.getElementById('rc-trigger-wrap');
          if (trigger) { trigger.dataset.remoteBridge = '1'; observer.disconnect(); }
        });
        observer.observe(document, { childList: true, subtree: true });
      });
      await page.goto(base + '/s/discuss');
      await page.bringToFront();
      assert.equal(await page.evaluate(() => document.visibilityState), 'visible');
      await page.waitForFunction(() => document.querySelector('#r-rail .rs[data-rid="discuss"]')?.dataset.remoteBinding === 'remote_bound');
      assert.equal(moduleRequests, 0, 'rail boot directory does not import the module');
      assert.equal(sockets, 0, 'rail boot directory does not open a transport');
      console.log(theme + ': initial directory marks, no eager module or socket');
      if (theme === 'light') {
        const b = await page.locator(row('cirow') + ' .rid').boundingBox();
        await page.mouse.move(b.x + 5, b.y + 5); await page.mouse.down();
        await page.mouse.move(b.x + 25, b.y + 5);
        await page.locator('.rc-rail-btn[data-rc-tab="serve"]').waitFor({ state: 'attached' });
        await page.mouse.move(800, 950); await page.mouse.up();
        assert.equal(await page.locator('#rc-drawer').isVisible(), false, 'drag primes a hidden mounted drawer');
      }
      await page.locator('#rc-trigger-btn').click();
      await page.locator('.rc-root').waitFor();
      await page.waitForFunction(() => document.querySelector('.rc-rail-btn[data-rc-tab="serve"]'));
      assert.equal(moduleRequests, 1); assert.equal(sockets, 1);
      const geometry = await page.evaluate(() => {
        const root = document.documentElement; root.setAttribute('data-desktop-titlebar', '1'); document.querySelector('.dwrap > .top').style.setProperty('--sh-right-w', '140px');
        const trigger = document.getElementById('rc-trigger-btn'), slot = document.getElementById('slot-top-right');
        const rect = trigger.getBoundingClientRect(), right = slot.getBoundingClientRect().right;
        const result = { clearance: right - rect.right, viewportClearance: innerWidth - rect.right, x: rect.x, hit: trigger.contains(document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2)), frameInset: getComputedStyle(document.querySelector('.tb-frame-inset')).pointerEvents, slot: getComputedStyle(slot).pointerEvents, button: getComputedStyle(trigger).pointerEvents };
        root.setAttribute('data-fdim', '1'); result.dim = getComputedStyle(trigger).pointerEvents; root.removeAttribute('data-fdim');
        window.__remoteRoot = document.querySelector('.rc-root');
        return result;
      });
      assert.ok(Math.abs(geometry.clearance) < 1); assert.ok(Math.abs(geometry.viewportClearance - (8 + 138)) < 1); assert.equal(geometry.hit, true); assert.equal(geometry.frameInset, 'none'); assert.equal(geometry.slot, 'auto'); assert.equal(geometry.button, 'auto'); assert.equal(geometry.dim, 'none');
      assert.equal(await page.locator('#rc-drawer-host').getAttribute('data-remote-chat-mode'), 'desktop');
      assert.equal(await page.locator('#rc-drawer-host').getAttribute('data-remote-chat-layout'), 'tablet');
      for (const width of [1680, 1100]) {
        await page.setViewportSize({ width, height: 1000 });
        if (width === 1100 && !await page.evaluate(() => document.documentElement.classList.contains('rail-open'))) {
          await page.locator('#railbtn').click();
          await page.waitForFunction(() => document.documentElement.classList.contains('rail-open'));
        }
        await page.locator('#rail').evaluate(async e => { await Promise.all(e.getAnimations().map(a => a.finished)); });
        const rail = await page.locator('#rail').boundingBox();
        const scrim = await page.locator('#rc-scrim').boundingBox();
        const drawer = await page.locator('#rc-drawer').boundingBox();
        assert.ok(rail.x >= 0, JSON.stringify({ width, rail }));
        console.log(theme + ': rail geometry ' + JSON.stringify({ width, rail, scrim, drawer }));
        assert.ok(scrim.x >= rail.x + rail.width - 1, JSON.stringify({width,rail,scrim,drawer}));
        assert.ok(drawer.x >= rail.x + rail.width - 1);
        assert.equal(await page.locator(row('discuss')).evaluate(e => { const r = e.getBoundingClientRect(); return e.contains(document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2)); }), true);
      }
      await page.keyboard.press('Control+Backquote');
      await page.waitForFunction(() => !document.documentElement.classList.contains('rail-open'));
      await page.locator('#rail').evaluate(async e => { await Promise.all(e.getAnimations().map(a => a.finished)); });
      await page.setViewportSize({ width: 1680, height: 1000 });
      await page.locator('#rc-scrim').click({ position: { x: 5, y: 80 } });
      await page.locator('#rc-drawer').waitFor({ state: 'hidden' });
      assert.equal(await page.locator('#rc-scrim').isVisible(), false);
      for (const name of ['Chats', 'Address book', 'Serve']) {
        await page.locator('#rc-trigger-btn').click();
        await page.locator('.rc-icon-rail').getByRole('button', { name, exact: true }).click();
        await page.locator('.rc-drawer-close').click();
        await page.locator('#rc-drawer').waitFor({ state: 'hidden' });
        assert.equal(await page.locator('#rc-scrim').isVisible(), false);
      }
      await page.locator('#rc-trigger-btn').click();
      assert.equal(await page.locator('.rc-shell').evaluate(el => getComputedStyle(el).gridTemplateColumns.split(' ').length), 3);
      // Keyboard hiding retains the same mounted root and socket; a frame can reopen it.
      await page.keyboard.press('Alt+r'); assert.equal(await page.locator('#rc-drawer').isVisible(), false);
      const frame = page.frameLocator('.sframe.on');
      await frame.locator('body').press('Alt+r');
      await page.locator('#rc-drawer').waitFor();
      assert.equal(await page.evaluate(() => window.__remoteRoot === document.querySelector('.rc-root')), true);
      assert.equal(sockets, 1);
      console.log(theme + ': mounted drawer, hit testing, frame shortcut');
      await page.locator('#rc-trigger-btn').click();
      for (const caption of [0, 120]) {
        await page.evaluate(inset => document.documentElement.style.setProperty('--desktop-caption-inset', inset + 'px'), caption);
        await frame.locator('html').evaluate((el, inset) => el.style.setProperty('--desktop-caption-inset', inset + 'px'), caption);
        const trigger = await page.locator('#rc-trigger-btn').boundingBox();
        assert.ok(Math.abs(trigger.x + trigger.width - (1680 - 8 - caption)) < 1, 'trigger follows caption inset');
        for (const selector of ['.dr-handle', '#tkhandles']) {
          const handle = frame.locator(selector).first();
          if (!await handle.count() || !await handle.isVisible()) continue;
          const box = await handle.boundingBox();
          assert.ok(box.x + box.width <= trigger.x - 6, selector + ' sits left of trigger with gap');
          assert.equal(await handle.evaluate(el => {
            const rect = el.getBoundingClientRect();
            return el.contains(el.ownerDocument.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2));
          }), true, selector + ' receives pointer hits');
        }
      }
      await page.evaluate(() => document.documentElement.style.removeProperty('--desktop-caption-inset'));
      await frame.locator('html').evaluate(el => el.style.removeProperty('--desktop-caption-inset'));
      await page.locator('#rc-trigger-btn').click();

      for (const selector of ['.rc-mid-title', '.rc-rail-btn']) {
        const target = page.locator(selector).first();
        if (selector === '.rc-mid-title') await target.click();
        else await target.focus();
        await page.keyboard.press('Escape');
        await page.locator('#rc-drawer').waitFor({ state: 'hidden' });
        await page.locator('#rc-trigger-btn').click();
      }
      // A composer retains its native Escape before the document handler.
      await page.evaluate(() => {
        const composer = document.createElement('textarea'); composer.id = 'escape-test-composer';
        document.getElementById('rc-drawer').append(composer); composer.focus();
      });
      await page.keyboard.press('Escape');
      assert.equal(await page.locator('#rc-drawer').isVisible(), false, 'composer Escape');
      await page.locator('#escape-test-composer').evaluate(el => el.remove());
      await page.locator('#rc-trigger-btn').click();
      await page.evaluate(() => document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, isComposing: true })));
      assert.equal(await page.locator('#rc-drawer').isVisible(), true, 'composing Escape stays open');
      await page.evaluate(() => {
        const modal = document.createElement('dialog'); modal.id = 'escape-test-modal';
        document.getElementById('rc-drawer').append(modal); modal.showModal();
      });
      await page.keyboard.press('Escape');
      assert.equal(await page.locator('#escape-test-modal').evaluate(el => el.open), false);
      assert.equal(await page.locator('#rc-drawer').isVisible(), true, 'nested modal closes first');
      await page.keyboard.press('Escape');
      assert.equal(await page.locator('#rc-drawer').isVisible(), false, 'drawer closes second');
      await page.locator('#escape-test-modal').evaluate(el => el.remove());
      await page.locator('#rc-trigger-btn').click();
      await frame.locator('body').press('Escape');
      await page.locator('#rc-drawer').waitFor({ state: 'hidden' });
      await page.locator('#rc-trigger-btn').click();

      // A real rail layout update retains the shell-owned remote marks.
      await page.locator(row('discuss')).evaluate(source => { window.__railOrder = Array.from(document.querySelectorAll('#r-rail .rs[data-rid]'), el => el.dataset.rid).join(','); });
      await page.evaluate(async after => {
        const response = await fetch('/rail/layout', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ op: 'move', rid: 'cirow', after }) });
        const reply = await response.json();
        if (!response.ok || !reply.applied || !reply.gen) throw new Error('Rail fixture update failed: ' + JSON.stringify(reply));
      }, theme === 'dark' ? 'execfive' : 'sosterm');
      await page.waitForFunction(() => Array.from(document.querySelectorAll('#r-rail .rs[data-rid]'), el => el.dataset.rid).join(',') !== window.__railOrder);
      await page.waitForFunction(() => document.querySelector('#r-rail .rs[data-rid="discuss"]')?.dataset.remoteBinding === 'remote_bound');
      await page.locator('.rc-icon-rail').getByRole('button', { name: 'Chats', exact: true }).click();
      // Multi-level payloads select only active rows, even under nested groups.
      await page.locator('#rc-trigger-btn').click();
      for (const [selector, kind] of [[row('cirow') + ' .rid', 'session'], ['#r-rail .wthd .br', 'branch'], ['#r-rail .wsbar .nm', 'workspace']]) {
        const source = await page.locator(selector).first().boundingBox();
        await page.mouse.move(source.x + source.width / 2, source.y + source.height / 2);
        await page.mouse.down();
        await page.mouse.move(source.x + source.width / 2 + 12, source.y + source.height / 2);
        const payload = await page.evaluate(() => { const text = document.querySelector('.rc-drop-sub').textContent; return { label: text }; });
        await page.mouse.move(800, 950); await page.mouse.up();
        assert.ok(payload.label, kind + ' pointer payload shown');
      }
      await page.locator('#rc-trigger-btn').click();
      // A real horizontal pointer drag crosses into the drawer under pointer capture.
      const sourceBox = await page.locator(row('cirow') + ' .rid').boundingBox();
      await page.mouse.move(sourceBox.x + 8, sourceBox.y + sourceBox.height / 2); await page.mouse.down();
      await page.mouse.move(sourceBox.x + 50, sourceBox.y + sourceBox.height / 2, { steps: 8 });
      await page.locator('.rc-new-room-dropzone').waitFor();
      const target = await page.locator('.rc-new-room-dropzone').boundingBox();
      await page.mouse.move(target.x + 50, target.y + target.height / 2, { steps: 12 }); await page.mouse.up();
      await page.locator('.rc-conv-item').first().waitFor();
      assert.ok(mutations.some(m => m.id === 'cirow' && m.mode === 'local_only'), 'local drag keeps Serve off');
      console.log(theme + ': multi-level and pointer drop');
      // Existing row context menu and the more button share the binding switch.
      await page.locator(row('cirow')).hover();
      await page.locator(row('cirow') + ' .rc-rail-more').click();
      const toggle = page.getByRole('menuitemcheckbox', { name: 'Remote Chat Exposure (Remote Serve)' });
      await toggle.click();
      await page.waitForFunction(() => document.querySelector('#r-rail .rs[data-rid="cirow"]')?.dataset.remoteBinding === 'remote_bound');
      await page.locator('.rc-rail-btn[data-rc-tab="serve"]').click();
      await page.getByRole('switch', { name: 'cirow Remote exposure', exact: true }).waitFor();
      await page.waitForFunction(() => document.querySelector('input[role="switch"][aria-label="cirow Remote exposure"]')?.checked === true);
      await page.getByRole('switch', { name: 'cirow Remote exposure', exact: true }).click();
      await page.waitForFunction(() => document.querySelector('#r-rail .rs[data-rid="cirow"]')?.dataset.remoteBinding === 'local_only');
      // Shell state stays alive after a real session iframe swap.
      await page.locator(row('mainlead') + ' .rl').click();
      await page.waitForURL('**/s/mainlead');
      assert.ok(Math.abs((await page.locator('#rc-trigger-btn').boundingBox()).x - geometry.x) < 1, 'trigger X remains stable across pages');
      assert.equal(await page.evaluate(() => window.__remoteRoot === document.querySelector('.rc-root')), true);
      assert.equal(sockets, 1);
      await page.locator('.rc-rail-btn').first().click();
      if (process.env.WS_REMOTE_CHAT_SHOTS) {
        const fs = require('node:fs'), path = require('node:path'); fs.mkdirSync(process.env.WS_REMOTE_CHAT_SHOTS, { recursive: true });
        await page.screenshot({ path: path.join(process.env.WS_REMOTE_CHAT_SHOTS, `remote-chat-${theme}.png`) });
      }
      assert.deepEqual(errors, []);
      await context.close();
    }
    console.log('PASS: lazy shell drawer, hit testing, persistent mount, frame shortcut, multi-level/pointer DnD, binding/Serve sync, dark/light');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
