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
      await page.goto(base + '/s/discuss');
      await page.waitForFunction(() => document.querySelector('#r-rail .rs[data-rid="discuss"]')?.dataset.remoteBinding === 'remote_bound');
      assert.equal(moduleRequests, 0, 'rail boot directory does not import the module');
      assert.equal(sockets, 0, 'rail boot directory does not open a transport');
      console.log(theme + ': initial directory marks, no eager module or socket');
      if (theme === 'light') {
        await page.locator(row('cirow')).evaluate(source => source.dispatchEvent(new DragEvent('dragstart', { bubbles: true, cancelable: true, dataTransfer: new DataTransfer() })));
        await page.locator('.rc-rail-btn[data-rc-tab="serve"]').waitFor({ state: 'attached' });
        await page.locator(row('cirow')).evaluate(source => source.dispatchEvent(new DragEvent('dragend', { bubbles: true })));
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
        const result = { clearance: right - rect.right, slot: getComputedStyle(slot).pointerEvents, button: getComputedStyle(trigger).pointerEvents };
        root.setAttribute('data-fdim', '1'); result.dim = getComputedStyle(trigger).pointerEvents; root.removeAttribute('data-fdim');
        window.__remoteRoot = document.querySelector('.rc-root');
        return result;
      });
      assert.ok(geometry.clearance >= 146); assert.equal(geometry.slot, 'none'); assert.equal(geometry.button, 'auto'); assert.equal(geometry.dim, 'none');
      assert.equal(await page.locator('.rc-shell').evaluate(el => getComputedStyle(el).gridTemplateColumns.split(' ').length), 3);
      // Keyboard hiding retains the same mounted root and socket; a frame can reopen it.
      await page.keyboard.press('Alt+r'); assert.equal(await page.locator('#rc-drawer').isVisible(), false);
      const frame = page.frameLocator('.sframe.on');
      await frame.locator('body').press('Alt+r');
      await page.locator('#rc-drawer').waitFor();
      assert.equal(await page.evaluate(() => window.__remoteRoot === document.querySelector('.rc-root')), true);
      assert.equal(sockets, 1);
      console.log(theme + ': mounted drawer, hit testing, frame shortcut');
      // Multi-level payloads select only active rows, even under nested groups.
      await page.locator('#rc-trigger-btn').click();
      for (const [selector, kind] of [[row('cirow'), 'session'], ['#r-rail .wthd', 'branch'], ['#r-rail .wsbar', 'workspace']]) {
        const payload = await page.locator(selector).first().evaluate((source) => {
          const dt = new DataTransfer();
          source.dispatchEvent(new DragEvent('dragstart', { bubbles: true, cancelable: true, dataTransfer: dt }));
          const raw = dt.getData('application/x-ws-drag');
          source.dispatchEvent(new DragEvent('dragend', { bubbles: true, dataTransfer: dt }));
          return JSON.parse(raw);
        });
        assert.equal(payload.kind, kind); assert.ok(payload.sessionIds.includes('cirow'));
        if (kind === 'session') assert.deepEqual(payload.sessionIds, ['cirow']);
      }
      await page.locator('#rc-trigger-btn').click();
      // A real horizontal mouse drag must reach native dragstart despite pointer reordering.
      const sourceBox = await page.locator(row('cirow') + ' .rid').boundingBox();
      await page.mouse.move(sourceBox.x + 8, sourceBox.y + sourceBox.height / 2); await page.mouse.down();
      await page.mouse.move(sourceBox.x + 50, sourceBox.y + sourceBox.height / 2, { steps: 8 });
      await page.locator('.rc-new-room-dropzone').waitFor();
      const target = await page.locator('.rc-new-room-dropzone').boundingBox();
      await page.mouse.move(target.x + 50, target.y + target.height / 2, { steps: 12 }); await page.mouse.up();
      await page.locator('.rc-conv-item').first().waitFor();
      assert.ok(mutations.some(m => m.id === 'cirow' && m.mode === 'local_only'), 'local drag keeps Serve off');
      console.log(theme + ': multi-level and native drop');
      // Existing row context menu and the more button share the binding switch.
      await page.locator(row('cirow') + ' .rc-rail-more').click();
      const toggle = page.getByRole('menuitemcheckbox', { name: 'Remote Chat Exposure (Remote Serve)' });
      await toggle.click();
      await page.waitForFunction(() => document.querySelector('#r-rail .rs[data-rid="cirow"]')?.dataset.remoteBinding === 'remote_bound');
      await page.locator('.rc-rail-btn[data-rc-tab="serve"]').click();
      await page.getByRole('switch', { name: 'cirow Remote exposure', exact: true }).waitFor();
      await page.waitForFunction(() => document.querySelector('input[role="switch"][aria-label="cirow Remote exposure"]')?.checked === true);
      await page.getByRole('switch', { name: 'cirow Remote exposure', exact: true }).click();
      await page.waitForFunction(() => document.querySelector('#r-rail .rs[data-rid="cirow"]')?.dataset.remoteBinding === 'local_only');
      // A backend rail region replacement must reapply marks from shell state.
      await page.locator(row('discuss')).evaluate(source => { window.__markedRow = source; });
      await page.evaluate(async after => {
        const response = await fetch('/rail/layout', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ op: 'move', rid: 'cirow', after }) });
        if (!response.ok) throw new Error('Rail fixture update failed');
      }, theme === 'dark' ? 'discuss' : 'sosterm');
      await page.waitForFunction(() => document.querySelector('#r-rail .rs[data-rid="discuss"]') !== window.__markedRow);
      await page.waitForFunction(() => document.querySelector('#r-rail .rs[data-rid="discuss"]')?.dataset.remoteBinding === 'remote_bound');
      // Shell state stays alive after a real session iframe swap.
      await page.locator(row('mainlead') + ' .rl').click();
      await page.waitForURL('**/s/mainlead');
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
    console.log('PASS: lazy shell drawer, hit testing, persistent mount, frame shortcut, multi-level/native DnD, binding/Serve sync, dark/light');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
