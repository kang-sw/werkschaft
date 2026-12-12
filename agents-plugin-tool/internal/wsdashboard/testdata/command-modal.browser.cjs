const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const lifecycle = require('./command-modal-lifecycle.browser.cjs');
const visuals = require('./command-modal-visual.browser.cjs');

const cfg = JSON.parse(process.argv[2]);
const prefixes = ['?', '>', '@', ':', '#', '/', '"', '!'];

(async () => {
  const browser = await chromium.launch({ headless: true });
  let page;
  const errors = [], httpErrors = [], failed = [], requests = [];
  try {
    page = await browser.newPage({ viewport: { width: 1280, height: 820 }, reducedMotion: 'reduce' });
    page.setDefaultTimeout(25000);
    if (cfg.cookie) await page.context().addCookies([{ name: 'ws_dashboard_localhost', value: cfg.cookie, url: cfg.base }]);
    const expected = new Map();
    page.on('pageerror', e => errors.push(e.stack || e.message));
    page.on('console', msg => {
      if (msg.type() === 'error' && !msg.text().startsWith('Failed to load resource:')) errors.push(msg.text());
    });
    page.on('response', async response => {
      if (response.status() < 400) return;
      const key = `${response.status()} ${new URL(response.url()).pathname}`;
      const left = expected.get(key) || 0;
      if (left) expected.set(key, left - 1);
      else httpErrors.push(`${response.status()} ${response.url()} ${(await response.text().catch(() => '')).slice(0, 800)}`);
    });
    page.on('request', request => requests.push(new URL(request.url()).pathname + new URL(request.url()).search));
    page.on('requestfailed', request => {
      if (request.failure()?.errorText === 'net::ERR_ABORTED') return;
      const key = `FAIL ${new URL(request.url()).pathname}`;
      const left = expected.get(key) || 0;
      if (left) expected.set(key, left - 1);
      else failed.push(`${request.url()} ${request.failure()?.errorText}`);
    });
    // Only services outside this acceptance surface are stubbed. Search,
    // mini lifecycle, board history and transcripts always reach the daemon.
    await page.route('**/support/choices', r => r.fulfill({ json: { choices: [] } }));
    await page.route('**/alarms', r => r.fulfill({ json: { alarms: [] } }));
    await page.route('**/api/alerts/history**', r => r.fulfill({ json: { rev: 0, entries: [], total_unread: 0, alarm_unread: 0, armed: [] } }));
    await page.route('**/exec/jobs**', r => r.fulfill({ json: { jobs: [] } }));
    await page.route('**/composer-exec**', r => r.fulfill({ json: { jobs: [], enabled: false } }));

    const input = page.locator('.cq .wsc-editor');
    const result = page.locator('.cq-res-list');
    const quick = page.locator('.cq-qstrip');
    async function open(prefix = '') {
      await page.evaluate(prefix => window.WsCommandModal.open(prefix || undefined), prefix);
      await page.locator('.cq-modal').waitFor({ state: 'visible' });
      await input.fill(prefix);
    }
    async function query(text, needle) {
      await input.fill(text);
      assert.equal(await page.locator('.cq .cc-input').inputValue(), text, 'canonical shared input mirrors visible editing');
      if (text === '?') {
        await page.waitForFunction(() => {
          const stage = document.querySelector('.cq-prefix-stage');
          const badges = [...document.querySelectorAll('.cq-res-list .ucmd-src')].map(n => n.textContent);
          return stage && !stage.hidden && JSON.stringify(badges) === JSON.stringify(['?', '>', '@', ':', '#', '/', '"', '!']);
        });
      }
      if (needle) await result.getByText(needle, { exact: false }).first().waitFor();
    }
    async function miniFrame() {
      await page.waitForFunction(() => {
        const el = document.querySelector('.cq-frame-host > iframe');
        if (!el || !el.isConnected) return false;
        try {
          return Boolean(el.contentWindow && el.contentWindow.WsMiniFrameEmitter);
        } catch {
          return false;
        }
      });
      const handle = await page.locator('.cq-frame-host > iframe').elementHandle();
      assert(handle, 'mini iframe mounted');
      const frame = await handle.contentFrame();
      assert(frame, 'mini iframe contentFrame');
      return frame;
    }
    async function control(op, values = {}) {
      const response = await page.request.post(`${cfg.ctrl}/${op}?${new URLSearchParams(values)}`);
      assert(response.ok(), `${op}: ${response.status()} ${await response.text()}`);
      return response;
    }
    async function switchLead(rid) {
      await page.evaluate(rid => {
        window.WsCommandModal.close();
        window.WsShellHost.navigate(`/s/${rid}`);
      }, rid);
      await page.waitForFunction(rid => {
        const lead = window.WsShellHost.activeLead();
        // Shell metadata changes before a reused iframe finishes swapping.
        // The document RID changes with the board in one synchronous step.
        return lead?.rid === rid && lead.win?.document.documentElement.dataset.rid === rid
          && lead.win.document.readyState === 'complete' && !!lead.win.WsBoardPaletteBridge;
      }, rid);
      await open();
      await page.waitForFunction(rid => window.WsCommandModal.activeLeadRid() === rid, rid);
    }
    await page.goto(`${cfg.base}/s/${cfg.leadA}`);
    await page.waitForFunction(() => !!window.WsCommandModal && !!window.WsShellHost?.activeLead()?.win?.WsBoardPaletteBridge);
    await open();
    const frame = await miniFrame();
    assert.equal(await frame.locator('#composer, #ctext, #csend').count(), 0, 'no duplicate composer');
    assert.equal(await page.locator('.cq-frame-host > iframe').getAttribute('src'), `/s/${cfg.miniA}?frame=1&compact=1&hide_composer=1`);
    await frame.locator('.conv').first().waitFor();
    await frame.locator('details.turnline').first().waitFor();
    await frame.locator('.doc-frame').first().waitFor();
    console.log('PASS literal composer/card/transcript mounts');

    await query('?');
    assert.deepEqual(await result.locator('.ucmd-src').allTextContents(), prefixes);
    for (const prefix of prefixes) {
      await query('?');
      await result.locator('.cq-row').nth(prefixes.indexOf(prefix)).locator('.uc-body').click();
      assert.equal(await input.textContent(), prefix);
      await page.locator('.cq-prefix-stage:not([hidden])').waitFor();
    }
    await query('>');
    await result.locator('.ucmd-list > .uc-item.ucmd-card > .uc-row > .uc-body').first().waitFor();
    assert(await result.locator('.ucmd-acts').count() > 0);
    await query('> appearance', 'Appearance & Fonts');
    await result.locator('.cq-row').filter({ has: page.getByText('Appearance & Fonts', { exact: true }) }).first().locator('.uc-body').click();
    await page.waitForFunction(() => !!document.querySelector('#workflow-settings[open] iframe[src*="settings"], #settings-frame, iframe[src*="settings"]'));
    await page.evaluate(() => {
      const dlg = document.querySelector('#workflow-settings');
      if (dlg && typeof dlg.close === 'function' && dlg.open) dlg.close();
    });
    await switchLead(cfg.leadA);
    console.log('PASS all 8 help insertions, real command cards and settings action');

    // Completeness is checked against a genuinely projected initial board,
    // closed-page route and unbounded explicit history route, never fake rows.
    for (const term of ['OlderArchive', 'LegacyPanel', 'AncientEntry', '2542', 'ClosedArchive', 'ClosedPanel', 'ClosedEntry', '2541']) {
      console.log('BOARD query', term);
      await query(`@ ${term}`, term);
      await input.fill(term);
      await quick.getByText(term, { exact: false }).first().waitFor();
    }
    assert(requests.some(path => path.startsWith(`/s/${cfg.leadA}/closed?`)), 'closed topics fetched');
    assert(requests.some(path => path.startsWith(`/s/${cfg.leadA}/topic?`) && !/[?&](tail|before|after|entry)=/.test(path)), 'explicit full-history hydration fetched');
    await query(': (2541)');
    await result.getByText('2541', { exact: false }).first().waitFor();
    await result.locator('.cq-row .uc-body').first().click();
    await page.waitForFunction(() => !window.WsCommandModal.isOpen());
    await open();
    await query(': e7657', 'ClosedEntry');
    await result.locator('.cq-row .uc-body').first().click();
    await page.waitForFunction(() => !window.WsCommandModal.isOpen());
    await open();
    console.log('PASS units-first closed/older topics, explicit panels, items and entries; ID jumps');

    await query('# cross-session-needle', 'cross-session-needle');
    assert(requests.some(path => path.startsWith('/api/conv/search?')));
    assert((await result.textContent()).includes(cfg.leadB), 'cross-session hit');
    await query('# private-mini-needle');
    await result.locator('.cq-empty').waitFor();
    assert.equal(await page.locator(`#rail [data-rid="${cfg.miniA}"], #rail [data-rid="${cfg.miniB}"]`).count(), 0, 'private minis absent from rail');
    await query('/ needle', 'needle.txt');
    await query('" needle', 'needle');
    assert(requests.some(path => path.startsWith(`/s/${cfg.leadA}/fs/find?`)));
    assert(requests.some(path => path.startsWith(`/s/${cfg.leadA}/fs/search?`)));
    await query('! needle', 'needle');
    await result.getByText('audit', { exact: false }).first().waitFor();
    await result.getByText('needle tracker', { exact: false }).first().waitFor();
    assert(requests.some(path => path.startsWith(`/s/${cfg.leadA}/audit/search?`)));
    console.log('PASS real cross-session FTS/privacy, workspace path/content, tracker and audit adapters');

    const beforeTyping = await (await control('file-ops')).json();
    const completedSearches = [];
    for (const text of ['Alpha', '@ Alpha', ': 2541', '?', '>']) {
      const hybrid = text === 'Alpha';
      // Observe the actual result-list commit, rather than elapsed animation
      // frames: every measured query must finish its debounced search.
      await page.evaluate(hybrid => {
        window.__budgetResultObserved = false;
        const list = document.querySelector(hybrid ? '.cq-qstrip-list' : '.cq-res-list');
        window.__budgetResultObserver = new MutationObserver(() => {
          window.__budgetResultObserved = true;
        });
        window.__budgetResultObserver.observe(list, { childList: true });
      }, hybrid);
      try {
        await input.fill(text);
        await page.waitForFunction(({ text, hybrid }) => {
          const selector = hybrid
            ? '.cq-qstrip:not([hidden]) .cq-qitem'
            : '.cq-prefix-stage:not([hidden]) .cq-res-list [role="option"]';
          return window.__budgetResultObserved &&
            document.querySelector('.cq .cc-input').value === text &&
            document.querySelectorAll(selector).length > 0;
        }, { text, hybrid });
        completedSearches.push(text);
      } finally {
        await page.evaluate(() => {
          window.__budgetResultObserver.disconnect();
          delete window.__budgetResultObserver;
          delete window.__budgetResultObserved;
        });
      }
    }
    assert.deepEqual(completedSearches, ['Alpha', '@ Alpha', ': 2541', '?', '>'],
      'hybrid and all four local prefix searches committed non-empty current results inside the I/O interval');
    const afterTyping = await (await control('file-ops')).json();
    const typingOps = (afterTyping.file_io_total || 0) - (beforeTyping.file_io_total || 0);
    assert.equal(typingOps, 0, 'interactive plain/@/:/?/> keystrokes use zero counted file operations');
    console.log(`BUDGET completed-searches=${completedSearches.length} interactive-keystrokes file_io_total=${typingOps} (wsstate wrapper coverage; HTTP state measured separately)`);

    await input.fill('');
    await input.evaluate(node => {
      for (const value of ['A', 'Al', 'Alp', 'Alph', 'Alpha']) {
        node.textContent = value;
        node.dispatchEvent(new Event('input', { bubbles: true }));
      }
      if (document.querySelectorAll('.cq-qitem').length) throw new Error('synchronous quick rendering');
    });
    await quick.locator('.cq-qitem').nth(2).waitFor();
    assert(await quick.locator('.cq-qitem').count() <= 4);
    assert.equal(await quick.locator('.ucmd-src').first().textContent(), 'topic');
    await input.press('ArrowDown');
    await input.press('Enter');
    await page.waitForFunction(() => !window.WsCommandModal.isOpen());
    await open();
    const same = await page.locator('.cq-frame-host iframe').elementHandle();
    for (const text of ['?', '@ Alpha', '# cross-session-needle', 'Alpha']) {
      await input.fill(text);
      assert(await same.evaluate(node => node.isConnected), 'prefix changes preserve iframe');
    }
    await input.press('Enter');
    await page.waitForFunction(() => document.querySelector('.cq .ccomp')?.dataset.running === 'true');
    await control('settle', { rid: cfg.miniA, text: 'lookup answer no automail' });
    await (await miniFrame()).locator('.conv .bub').filter({ hasText: 'lookup answer no automail' }).first().waitFor();
    await input.fill('zzzznomatchesqzx');
    await page.waitForFunction(() => document.querySelectorAll('.cq-qitem').length === 0);
    await input.press('Enter');
    await control('barrier');
    const mails = await (await control('mail-count')).json();
    assert.equal(mails.count, 0, 'pure lookup causes zero owner-mail');
    await control('settle', { rid: cfg.miniA, text: 'zero match chat answer' });
    console.log('PASS hybrid title priority, Down/Enter jump, plain Enter/zero-match chat, persistent iframe and zero automail');

    await lifecycle({ page, cfg, input, result, open, query, miniFrame, control, switchLead, expected, requests });

    const primaryFgCheck = await page.evaluate(() => {
      const cq = document.querySelector('.cq');
      if (!cq) throw new Error('missing .cq root');
      const prevTheme = document.documentElement.getAttribute('data-theme');
      const results = {};
      try {
        for (const theme of ['light', 'dark']) {
          document.documentElement.setAttribute('data-theme', theme);
          const probe = document.createElement('button');
          probe.style.color = 'var(--wb-primary-fg)';
          const bannerAct = document.createElement('button');
          bannerAct.className = 'cq-banner-act';
          const primaryBtn = document.createElement('button');
          primaryBtn.className = 'cq-btn-primary';
          cq.append(probe, bannerAct, primaryBtn);
          try {
            results[theme] = {
              probe: getComputedStyle(probe).color,
              bannerAct: getComputedStyle(bannerAct).color,
              primaryBtn: getComputedStyle(primaryBtn).color,
            };
          } finally {
            probe.remove();
            bannerAct.remove();
            primaryBtn.remove();
          }
        }
      } finally {
        if (prevTheme === null) document.documentElement.removeAttribute('data-theme');
        else document.documentElement.setAttribute('data-theme', prevTheme);
      }
      return results;
    });
    for (const theme of ['light', 'dark']) {
      assert(primaryFgCheck[theme].probe, `${theme} var(--wb-primary-fg) resolves`);
      assert.equal(primaryFgCheck[theme].bannerAct, primaryFgCheck[theme].probe, `${theme} .cq-banner-act uses var(--wb-primary-fg)`);
      assert.equal(primaryFgCheck[theme].primaryBtn, primaryFgCheck[theme].probe, `${theme} .cq-btn-primary uses var(--wb-primary-fg)`);
    }
    console.log('PASS computed primary foreground matches var(--wb-primary-fg) in light and dark themes');

    await visuals({ page, browser, cfg, input, open, query, miniFrame, control });
    assert.deepEqual(errors, [], 'zero unexpected console/page errors');
    assert.deepEqual(httpErrors, [], 'zero unexpected HTTP errors');
    assert.deepEqual(failed, [], 'zero unexpected failed requests');
    assert([...expected.values()].every(n => n === 0), 'all expected error injections observed exactly once');
    console.log('PASS TestCommandModalBrowser: zero unexpected console/page/HTTP/request errors');
  } catch (error) {
    console.error(JSON.stringify({ errors, httpErrors, failed, url: page?.url(), requests: requests.slice(-15) }));
    if (page) console.error('STATE', await page.evaluate(() => ({ value: document.querySelector('.cq .cc-input')?.value, editor: document.querySelector('.cq .wsc-editor')?.textContent, board: window.WsShellHost?.activeLead()?.win?.WsBoardPaletteBridge?.rows().filter(r => (r.topic || '').includes('ClosedArchive')) })));
    if (page) console.error((await page.locator('body').innerText()).slice(0, 4000));
    throw error;
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
