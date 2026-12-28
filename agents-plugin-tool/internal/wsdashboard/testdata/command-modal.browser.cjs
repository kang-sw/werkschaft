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
    require('../../wstestutil/js/testwait.cjs').applyDefaultTimeouts(page);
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
    // The fixture has no scheduled-prompt service.
    await page.route('**/s/*/cron', r => r.fulfill({ json: { jobs: [] } }));
    await page.route('**/api/alerts/history**', r => r.fulfill({ json: { rev: 0, entries: [], total_unread: 0, alarm_unread: 0, armed: [] } }));
    // The shell polls the lock badge and execution HUD even without their services.
    await page.route('**/api/locks?history=0', r => r.request().method() === 'GET' ? r.fulfill({ json: {
      rev: 0, can_fence: false, hosts: [], active: [], queued: [], history: [],
      summary: { active: 0, remote_active: 0, queued: 0, has_suspect: false, has_fencing: false },
    } }) : r.continue());
    await page.route('**/s/*/exec/changes*', r => r.request().method() === 'GET' ? r.fulfill({ json: {
      cursor: 'empty', reset: true, upserts: [], removed: [], can_control: false,
      self_running: 0, descendant_running: 0, total_running: 0, total_finished: 0,
    } }) : r.continue());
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
    // Wait for initial viewport requests before measuring the modal. An
    // evicted stub can stay in the DOM after its response has arrived.
    await page.waitForFunction(() => {
      const win = window.WsShellHost.activeLead().win;
      const loaded = new Set();
      for (const entry of win.performance.getEntriesByType('resource')) {
        const url = new URL(entry.name);
        if (url.pathname.endsWith('/board/topics')) {
          for (const name of url.searchParams.getAll('name')) loaded.add(name);
        }
      }
      return win.document.querySelector('button.closed-more') &&
        [...win.document.querySelectorAll('section.topic[data-wb-stub]')].every(section => loaded.has(section.dataset.topic));
    });
    const beforeOpen = requests.length;
    const hydration = from => requests.slice(from).filter(path => /^\/s\/[^/]+\/(board\/topics|topic|closed)(\?|$)/.test(path));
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

    // Both modes must find real hits beyond the projected tail and closed
    // page without downloading history or mounting the destination.
    const cold = 'section.topic[data-topic="ClosedArchive"]';
    const mounted = () => page.evaluate(selector =>
      !!window.WsShellHost.activeLead().win.document.querySelector(selector), cold);
    assert.equal(await mounted(), false);
    for (const term of ['OlderArchive', 'LegacyPanel', 'AncientEntry', '2542', 'ClosedArchive', 'ClosedPanel', 'ClosedEntry', '2541']) {
      for (const mode of ['board', 'quick']) {
        const start = requests.length;
        if (mode === 'board') await query(`@ ${term}`, term);
        else {
          await input.fill(term);
          await quick.getByText(term, { exact: false }).first().waitFor();
        }
        assert(requests.slice(start).some(path => {
          const url = new URL(path, cfg.base);
          return url.pathname === `/s/${cfg.leadA}/board/search` &&
            url.searchParams.get('mode') === mode && url.searchParams.get('q') === term;
        }), `daemon ${mode} search for ${term}`);
      }
    }
    await query(': e7657', 'ClosedEntry');
    assert.equal(await mounted(), false);
    assert.deepEqual(hydration(beforeOpen), [], 'opening and searching never hydrate topics or history');
    const beforePick = requests.length;
    async function landed(topic, id) {
      await page.waitForFunction(({ topic, id }) => {
        if (window.WsCommandModal.isOpen()) return false;
        const doc = window.WsShellHost.activeLead().win.document;
        const node = doc.getElementById(id);
        if (node?.closest('section.topic')?.dataset.topic !== topic || doc.activeElement !== node) return false;
        // Hit testing also catches clipping by a nested board scroller.
        const rect = node.getBoundingClientRect();
        return node.contains(doc.elementFromPoint(rect.left + rect.width / 2, rect.top + rect.height / 2));
      }, { topic, id });
    }
    await input.press('Enter');
    await landed('ClosedArchive', 'e7657');
    assert.equal(hydration(beforePick)[0], `/s/${cfg.leadA}/board/topics?name=ClosedArchive`);
    await open();
    await query(': (2541)', '2541');
    await result.locator('.cq-row .uc-body').first().click();
    await landed('ClosedArchive', 'item-2541');
    const loads = hydration(beforePick);
    for (const path of loads.slice(1)) {
      const url = new URL(path, cfg.base);
      assert.equal(url.pathname, `/s/${cfg.leadA}/topic`);
      assert.deepEqual(url.searchParams.getAll('name'), ['ClosedArchive']);
      assert(url.searchParams.has('tail') || url.searchParams.has('before'), `bounded history: ${path}`);
    }
    console.log('Selected topic requests', loads);

    await open();
    await query(': (2542)', '2542');
    assert.equal(await page.evaluate(() =>
      !!window.WsShellHost.activeLead().win.document.getElementById('item-2542')), false);
    const beforeSeek = requests.length;
    await input.press('Enter');
    await landed('OlderArchive', 'item-2542');
    const ranges = hydration(beforeSeek);
    assert(ranges.includes(`/s/${cfg.leadA}/topic?name=OlderArchive&before=100&limit=50&stubs=1`),
      'Enter seeks the settled transition e99');
    for (const path of ranges) {
      const url = new URL(path, cfg.base);
      assert.equal(url.pathname, `/s/${cfg.leadA}/topic`);
      assert.deepEqual(url.searchParams.getAll('name'), ['OlderArchive']);
      assert(url.searchParams.has('before') || url.searchParams.has('after'), `bounded seek: ${path}`);
    }
    const archive = `/s/${cfg.leadA}/topic?name=OlderArchive`;
    assert.deepEqual(ranges.filter(path => path.includes('&fold=')), [archive + '&fold=e98&through=e99&before=100&limit=200'],
      'the incoming page expands just the settled item fold');
    console.log('Settled item requests', ranges);

    // The same page delivered a second, still closed fold. Selecting a
    // server result inside it must use its exact bounds without a new page.
    assert(await page.evaluate(() => {
      const doc = window.WsShellHost.activeLead().win.document;
      const stub = doc.querySelector('details[data-stub="1"][data-entries~="e96"]');
      return stub && !stub.open && !stub.querySelector('.wb-entry');
    }));
    const beforeSibling = requests.length;
    await open();
    await query('@ SiblingNeedle', 'SiblingNeedle');
    assert(requests.slice(beforeSibling).some(path => path.startsWith(`/s/${cfg.leadA}/board/search?`) &&
      new URL(path, cfg.base).searchParams.get('q') === 'SiblingNeedle'));
    assert.deepEqual(hydration(beforeSibling), []);
    await result.locator('.cq-row .uc-body').first().click();
    await landed('OlderArchive', 'e96');
    assert.deepEqual(hydration(beforeSibling), [archive + '&fold=e95&through=e96&before=97&limit=200']);
    await open();
    console.log('PASS daemon quick and board history search without hydration, cold single-topic pick, focus and scroll, ID jumps');

    await query('# cross-session-needle', 'cross-session-needle');
    assert(requests.some(path => path.startsWith('/api/conv/search?')));
    assert((await result.textContent()).includes('Other-session cross-search transcript'), 'cross-session hit');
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

    // The counter is process-wide. Drain pending fixture work before taking
    // the baseline, just as the command modal operation-count tests do.
    await control('barrier');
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
        // A local match may commit before the daemon quick response.
        if (hybrid) await quick.getByText('Alpha architecture', { exact: false }).first().waitFor();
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
      'hybrid and all four prefix searches committed non-empty current results inside the I/O interval');
    const afterTyping = await (await control('file-ops')).json();
    const typingOps = (afterTyping.file_io_total || 0) - (beforeTyping.file_io_total || 0);
    if (typingOps) console.error('File operations during typing',
      Object.entries(afterTyping).filter(([key, value]) => value !== beforeTyping[key]));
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
    if (page) console.error('STATE', await page.evaluate(() => {
      const doc = window.WsShellHost?.activeLead()?.win?.document;
      const node = doc?.activeElement;
      return { value: document.querySelector('.cq .cc-input')?.value, focus: node?.id,
        stubs: Array.from(doc.querySelectorAll('[data-wb-stub]'), el => el.dataset.topic),
        gaps: Array.from(doc.querySelectorAll('.history-gap'), el => ({ ...el.dataset })),
        items: Array.from(doc.querySelectorAll('[id^="item-"]'), el => el.id),
        rect: node?.getBoundingClientRect().toJSON(), topic: node?.closest('.topic')?.dataset.topic };
    }));
    if (page) console.error((await page.locator('body').innerText()).slice(0, 4000));
    throw error;
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
