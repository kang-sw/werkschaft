const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const runMiniSuite = require('./command-shortcut-mini.browser.cjs');

const cfg = JSON.parse(process.argv[2]);
const { base, ctrl, leadA, leadB, miniA, miniB, brain } = cfg;
const viewport = { width: 1680, height: 960 };

async function content(locator) {
  const handle = await locator.elementHandle();
  assert(handle, 'expected iframe element handle');
  const frame = await handle.contentFrame();
  assert(frame, 'expected iframe contentFrame');
  return frame;
}

async function waitForLogCount(tab, expected, label) {
  await tab.waitForFunction(
    n => (window.__cmdFixture && window.__cmdFixture.log.length) >= n,
    expected
  );
  // Allow one animation frame + microtask turn to catch accidental duplicate triggers.
  await tab.evaluate(() => new Promise(resolve => requestAnimationFrame(() => setTimeout(resolve, 40))));
  const log = await tab.evaluate(() => window.__cmdFixture.log.slice());
  assert.equal(log.length, expected, `${label}: expected exactly ${expected} owner call(s), got ${log.length}: ${JSON.stringify(log)}`);
  return log[log.length - 1];
}

async function assertNoNewTriggers(tab, beforeCount, label) {
  await tab.evaluate(() => new Promise(resolve => requestAnimationFrame(() => setTimeout(resolve, 40))));
  const log = await tab.evaluate(() => window.__cmdFixture.log.slice());
  assert.equal(log.length, beforeCount, `${label}: expected no trigger, got ${JSON.stringify(log.slice(beforeCount))}`);
}

async function assertContextChords(tab, focusTarget, ctxName) {
  const reset = () => tab.evaluate(() => window.__cmdFixture.reset());
  const state = () => tab.evaluate(() => window.__cmdFixture.state());

  await reset();
  // Ctrl+Space: open then close (1 toggle each).
  await focusTarget();
  await tab.keyboard.press('Control+Space');
  let ev = await waitForLogCount(tab, 1, `${ctxName} Ctrl+Space open`);
  assert.equal(ev.op, 'toggle', `${ctxName} Ctrl+Space op`);
  assert.equal(ev.source, 'ctrl-space', `${ctxName} Ctrl+Space source`);
  assert.equal((await state()).open, true, `${ctxName} Ctrl+Space opened`);

  await focusTarget();
  await tab.keyboard.press('Control+Space');
  ev = await waitForLogCount(tab, 2, `${ctxName} Ctrl+Space close`);
  assert.equal(ev.op, 'toggle', `${ctxName} Ctrl+Space close op`);
  assert.equal((await state()).open, false, `${ctxName} Ctrl+Space closed`);

  // Ctrl+K: open then close (1 toggle each).
  await focusTarget();
  await tab.keyboard.press('Control+k');
  ev = await waitForLogCount(tab, 3, `${ctxName} Ctrl+K open`);
  assert.equal(ev.op, 'toggle', `${ctxName} Ctrl+K op`);
  assert.equal(ev.source, 'cmd-k', `${ctxName} Ctrl+K source`);
  assert.equal((await state()).open, true, `${ctxName} Ctrl+K opened`);

  await focusTarget();
  await tab.keyboard.press('Control+k');
  ev = await waitForLogCount(tab, 4, `${ctxName} Ctrl+K close`);
  assert.equal(ev.op, 'toggle', `${ctxName} Ctrl+K close op`);
  assert.equal((await state()).open, false, `${ctxName} Ctrl+K closed`);

  // Cmd+K (Meta+K): open then close (1 toggle each).
  await focusTarget();
  await tab.keyboard.press('Meta+k');
  ev = await waitForLogCount(tab, 5, `${ctxName} Meta+K open`);
  assert.equal(ev.op, 'toggle', `${ctxName} Meta+K op`);
  assert.equal(ev.source, 'cmd-k', `${ctxName} Meta+K source`);
  assert.equal((await state()).open, true, `${ctxName} Meta+K opened`);

  await focusTarget();
  await tab.keyboard.press('Meta+k');
  ev = await waitForLogCount(tab, 6, `${ctxName} Meta+K close`);
  assert.equal(ev.op, 'toggle', `${ctxName} Meta+K close op`);
  assert.equal((await state()).open, false, `${ctxName} Meta+K closed`);

  // Bare / outside editable fields: opens modal (mode=open), does not toggle closed.
  await focusTarget();
  await tab.keyboard.press('/');
  ev = await waitForLogCount(tab, 7, `${ctxName} bare slash open`);
  assert.equal(ev.op, 'open', `${ctxName} bare slash op`);
  assert.equal(ev.source, 'slash', `${ctxName} bare slash source`);
  assert.equal((await state()).open, true, `${ctxName} bare slash opened`);

  await focusTarget();
  await tab.keyboard.press('/');
  ev = await waitForLogCount(tab, 8, `${ctxName} second bare slash stays open`);
  assert.equal(ev.op, 'open', `${ctxName} second bare slash op`);
  assert.equal((await state()).open, true, `${ctxName} second bare slash kept modal open`);

  await reset();
}

async function assertExclusionsInDoc(tab, frameOrPage, ctxName) {
  await tab.evaluate(() => window.__cmdFixture.reset());
  const before = await tab.evaluate(() => window.__cmdFixture.log.length);

  // Dispatch IME / keyCode 229 / Cmd+Space / extra modifiers / repeat / defaultPrevented.
  await frameOrPage.evaluate(() => {
    const fire = (init, opts = {}) => {
      const ev = new KeyboardEvent('keydown', { bubbles: true, cancelable: true, ...init });
      if (opts.keyCode !== undefined) {
        Object.defineProperty(ev, 'keyCode', { value: opts.keyCode });
      }
      if (opts.preventFirst) {
        const stop = e => e.preventDefault();
        window.addEventListener('keydown', stop, { capture: true, once: true });
      }
      document.body.dispatchEvent(ev);
    };
    // IME composition and keyCode 229.
    fire({ key: ' ', code: 'Space', ctrlKey: true, isComposing: true });
    fire({ key: 'k', code: 'KeyK', ctrlKey: true, isComposing: true });
    fire({ key: '/', code: 'Slash', isComposing: true });
    fire({ key: ' ', code: 'Space', ctrlKey: true }, { keyCode: 229 });
    fire({ key: 'k', code: 'KeyK', ctrlKey: true }, { keyCode: 229 });
    fire({ key: '/', code: 'Slash' }, { keyCode: 229 });
    // System Cmd+Space must never hijack.
    fire({ key: ' ', code: 'Space', metaKey: true });
    // Extra modifiers.
    fire({ key: ' ', code: 'Space', ctrlKey: true, shiftKey: true });
    fire({ key: ' ', code: 'Space', ctrlKey: true, altKey: true });
    fire({ key: 'k', code: 'KeyK', ctrlKey: true, shiftKey: true });
    fire({ key: 'k', code: 'KeyK', ctrlKey: true, altKey: true });
    fire({ key: 'k', code: 'KeyK', metaKey: true, shiftKey: true });
    fire({ key: 'k', code: 'KeyK', metaKey: true, altKey: true });
    fire({ key: '/', code: 'Slash', altKey: true });
    // Repeat.
    fire({ key: ' ', code: 'Space', ctrlKey: true, repeat: true });
    fire({ key: 'k', code: 'KeyK', ctrlKey: true, repeat: true });
    fire({ key: '/', code: 'Slash', repeat: true });
    // Already defaultPrevented before reaching owner.
    fire({ key: 'k', code: 'KeyK', ctrlKey: true }, { preventFirst: true });
    fire({ key: ' ', code: 'Space', ctrlKey: true }, { preventFirst: true });
  });

  await assertNoNewTriggers(tab, before, `${ctxName} IME/modifier/repeat/defaultPrevented exclusions`);
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const tab = await browser.newPage({ viewport, reducedMotion: 'reduce' });
    tab.setDefaultTimeout(20000);

    // Transparent WebSocket tracker in every frame (for leak detection and real reconnect test).
    await tab.addInitScript(() => {
      const NativeWS = window.WebSocket;
      if (!NativeWS || window.__wsTrackInstalled) return;
      window.__wsTrackInstalled = true;
      const records = [];
      function TrackedWebSocket(url, protocols) {
        const ws = protocols !== undefined ? new NativeWS(url, protocols) : new NativeWS(url);
        const rec = { url: String(url), ws, opened: false, closed: false };
        records.push(rec);
        ws.addEventListener('open', () => { rec.opened = true; });
        ws.addEventListener('close', () => { rec.closed = true; });
        return ws;
      }
      TrackedWebSocket.prototype = NativeWS.prototype;
      TrackedWebSocket.CONNECTING = NativeWS.CONNECTING;
      TrackedWebSocket.OPEN = NativeWS.OPEN;
      TrackedWebSocket.CLOSING = NativeWS.CLOSING;
      TrackedWebSocket.CLOSED = NativeWS.CLOSED;
      window.WebSocket = TrackedWebSocket;
      window.__wsTrack = {
        stats(substr) {
          const list = records.filter(r => !substr || r.url.includes(substr));
          const active = list.filter(r => !r.closed && (r.ws.readyState === NativeWS.CONNECTING || r.ws.readyState === NativeWS.OPEN)).length;
          return { total: list.length, opened: list.filter(r => r.opened).length, active };
        },
        closeMatching(substr) {
          let closed = 0;
          for (const r of records) {
            if ((!substr || r.url.includes(substr)) && !r.closed && r.ws.readyState === NativeWS.OPEN) {
              r.ws.close(4000, 'test-drop');
              closed++;
            }
          }
          return closed;
        }
      };
    });

    const errors = [];
    const requests = [];
    const httpErrors = [];
    tab.on('response', r => {
      if (r.status() >= 400) {
        const entry = `HTTP ${r.status()} ${r.url()}`;
        httpErrors.push(entry);
        console.error(entry);
      }
    });
    tab.on('pageerror', e => errors.push('pageerror: ' + e.message));
    tab.on('console', m => {
      if (m.type() === 'error') {
        errors.push('console.error: ' + m.text());
        console.error('BROWSER', m.text(), m.location());
      }
    });
    tab.on('requestfailed', r => {
      if (r.failure()?.errorText !== 'net::ERR_ABORTED') {
        requests.push(r.url() + ': ' + r.failure()?.errorText);
      }
    });

    await tab.route('**/api/locks', route => route.fulfill({ json: { hosts: [], active: [], recent: [] } }));
    await tab.route('**/support/choices', route => route.fulfill({ json: { choices: [] } }));
    await tab.route('**/tracker/stores', route => route.fulfill({ json: { stores: [] } }));
    await tab.route('**/api/alerts/history**', route => route.fulfill({ json: { rev: 0, entries: [], total_unread: 0, alarm_unread: 0, armed: [] } }));

    await tab.goto(`${base}/s/${leadA}`);
    await tab.waitForFunction(() =>
      !!window.WsCommandShortcut &&
      !!window.WsCommandModalOwner &&
      !!window.WsMiniFrameBridge &&
      !!window.WsOverlayBroker &&
      !!window.WsWhiteboardViewer
    );
    await tab.locator('#rail').waitFor({ state: 'visible' });

    // Confirm generated command-shortcut-classic installs canonical single owner and minis stay hidden from rail.
    const initCheck = await tab.evaluate(({ miniA, miniB }) => ({
      sameOwner: window.WsCommandShortcut === window.WsCommandModalOwner,
      miniAInRail: !!document.querySelector(`#rail [data-rid="${miniA}"]`),
      miniBInRail: !!document.querySelector(`#rail [data-rid="${miniB}"]`),
      hasBridge: typeof window.WsMiniFrameBridge.createMiniFrameBridge === 'function',
    }), { miniA, miniB });
    assert.equal(initCheck.sameOwner, true, 'WsCommandShortcut === WsCommandModalOwner');
    assert.equal(initCheck.miniAInRail, false, 'miniA hidden from rail');
    assert.equal(initCheck.miniBInRail, false, 'miniB hidden from rail');
    assert.equal(initCheck.hasBridge, true, 'WsMiniFrameBridge installed');

    const sessionFrameLoc = tab.locator('iframe.sframe.on');
    let session = await content(sessionFrameLoc);
    await session.waitForURL(url => url.pathname === `/s/${leadA}`);
    await session.waitForFunction(() => !!window.WsCommandShortcut && !!window.WsCards && !!window.WsOverlayBroker);

    // Install Phase 2 thin host modal fixture on the production shell registering WsCommandModalOwner.
    await tab.evaluate(() => {
      const modal = document.createElement('div');
      modal.id = 'test-cmd-modal';
      modal.hidden = true;
      modal.tabIndex = -1;
      modal.setAttribute('role', 'dialog');
      modal.setAttribute('aria-label', 'Phase 2 test command modal');
      Object.assign(modal.style, {
        position: 'fixed', left: '340px', top: '80px', width: '760px', height: '640px',
        zIndex: '60', background: '#16181d', border: '1px solid #394050',
        display: 'none', flexDirection: 'column', boxSizing: 'border-box', padding: '8px',
      });
      const host = document.createElement('div');
      host.id = 'test-cmd-mini-host';
      Object.assign(host.style, { flex: '1', display: 'flex', minHeight: '0' });
      modal.appendChild(host);
      document.body.appendChild(modal);

      let open = false;
      const log = [];
      let activeBridge = null;
      let pickerOpen = false;

      function syncModalVisibility() {
        modal.hidden = !open;
        modal.style.display = open ? 'flex' : 'none';
      }
      function doOpen(source) {
        open = true;
        syncModalVisibility();
        log.push({ op: 'open', source, open });
      }
      function doToggle(source) {
        open = !open;
        syncModalVisibility();
        log.push({ op: 'toggle', source, open });
      }
      function doClose() {
        open = false;
        pickerOpen = false;
        syncModalVisibility();
        log.push({ op: 'close', source: 'close', open });
      }

      const unregister = window.WsCommandModalOwner.registerHandler({
        open: doOpen,
        toggle: doToggle,
        close: doClose,
        isOpen: () => open,
      });

      // Host Escape handler delegates through overlay -> picker -> modal order.
      document.addEventListener('keydown', e => {
        if (!open || e.key !== 'Escape' || e.defaultPrevented || e.isComposing || e.keyCode === 229) return;
        const res = activeBridge
          ? activeBridge.handleEscape(() => doClose())
          : window.WsMiniFrameBridge.handleCommandModalEscape({
            broker: window.WsOverlayBroker,
            closePicker: () => {
              if (!pickerOpen) return false;
              pickerOpen = false;
              return true;
            },
            closeModal: () => doClose(),
          });
        if (res !== 'none') e.preventDefault();
      });

      window.__cmdFixture = {
        modal,
        host,
        log,
        unregister,
        state: () => ({ open, count: log.length, pickerOpen }),
        setOpen(next) {
          open = !!next;
          syncModalVisibility();
        },
        setPickerOpen(next) {
          pickerOpen = !!next;
        },
        setBridge(b) {
          activeBridge = b;
        },
        reset() {
          open = false;
          pickerOpen = false;
          syncModalVisibility();
          log.length = 0;
        },
      };
    });

    // 1. Shell top document context + exclusions.
    await assertContextChords(tab, async () => {
      await tab.evaluate(() => {
        const el = document.getElementById('rail');
        el.tabIndex = -1;
        el.focus({ preventScroll: true });
      });
    }, 'shell');
    await assertExclusionsInDoc(tab, tab, 'shell');
    console.log('PASS shell context chords + exclusions');

    // 2. Live session frame: chords, editable fields (/ stays text), terminals (.xterm / .tm-host), exclusions, rid check.
    await assertContextChords(tab, async () => {
      await tab.evaluate(() => document.querySelector('iframe.sframe.on')?.focus({ preventScroll: true }));
      await session.evaluate(() => {
        const el = document.querySelector('#r-entries') || document.body;
        el.tabIndex = -1;
        el.focus({ preventScroll: true });
      });
    }, 'live-session');
    await assertExclusionsInDoc(tab, session, 'live-session');

    // Editable inputs inside live session frame: / stays text, Ctrl+K still toggles.
    await tab.evaluate(() => window.__cmdFixture.reset());
    await session.evaluate(() => {
      const box = document.createElement('div');
      box.id = 'cmd-editable-fixture';
      Object.assign(box.style, { position: 'fixed', right: '16px', bottom: '16px', zIndex: '90', background: '#111', padding: '8px' });
      box.innerHTML = [
        '<input id="cmd-inp" type="text" value="">',
        '<textarea id="cmd-ta"></textarea>',
        '<select id="cmd-sel"><option value="a">A</option><option value="b">B</option></select>',
        '<div id="cmd-ce" contenteditable="true"></div>',
        '<div class="xterm"><div id="cmd-xterm-in" tabindex="0">xterm</div></div>',
        '<div class="tm-host"><div id="cmd-tmhost-in" tabindex="0">tm-host</div></div>',
      ].join('');
      document.body.appendChild(box);
    });

    for (const [sel, kind] of [
      ['#cmd-inp', 'input'],
      ['#cmd-ta', 'textarea'],
      ['#cmd-ce', 'contenteditable'],
      ['#cmd-sel', 'select'],
    ]) {
      const before = await tab.evaluate(() => window.__cmdFixture.log.length);
      await session.locator(sel).focus();
      await tab.keyboard.press('/');
      await assertNoNewTriggers(tab, before, `live-session editable ${kind} slash`);
      if (kind === 'input' || kind === 'textarea') {
        const val = await session.locator(sel).inputValue();
        assert.equal(val, '/', `live-session ${kind} kept typed slash`);
      } else if (kind === 'contenteditable') {
        const txt = await session.locator(sel).textContent();
        assert.equal(txt, '/', 'live-session contenteditable kept typed slash');
      }
    }
    // Inside live-session composer editor (#ctext + .wsc-editor): / stays text, Ctrl+K toggles.
    await tab.evaluate(() => window.__cmdFixture.reset());
    const liveEditor = session.locator('#ctext + .wsc-editor');
    await liveEditor.waitFor({ state: 'visible' });
    await tab.evaluate(() => document.querySelector('iframe.sframe.on')?.focus({ preventScroll: true }));
    await liveEditor.focus();
    assert.equal(
      await session.evaluate(() => !!document.activeElement?.classList?.contains('wsc-editor')),
      true,
      'live-session #ctext + .wsc-editor owns focus',
    );
    await tab.keyboard.press('/');
    await assertNoNewTriggers(tab, 0, 'live-session composer editor slash');
    assert.equal(
      await session.evaluate(() => document.getElementById('ctext').value),
      '/',
      'live-session composer backing #ctext kept slash',
    );
    await tab.keyboard.press('Control+k');
    await waitForLogCount(tab, 1, 'live-session composer editor Ctrl+K');
    await tab.evaluate(() => window.__cmdFixture.reset());
    await liveEditor.fill('');
    assert.equal(
      await session.evaluate(() => document.getElementById('ctext').value),
      '',
      'live-session composer backing #ctext cleared',
    );

    // Terminal / PTY pass-through for BOTH event.target AND document.activeElement.
    for (const termSel of ['#cmd-xterm-in', '#cmd-tmhost-in']) {
      const before = await tab.evaluate(() => window.__cmdFixture.log.length);
      // Case A: real keyboard events where BOTH target and activeElement are inside terminal.
      await session.locator(termSel).focus();
      for (const chord of ['Control+Space', 'Control+k', 'Meta+k', '/']) {
        await tab.keyboard.press(chord);
      }
      // Case B: event.target is document.body, while document.activeElement is inside terminal.
      await session.evaluate(sel => {
        const el = document.querySelector(sel);
        el.focus();
        for (const init of [
          { key: ' ', code: 'Space', ctrlKey: true },
          { key: 'k', code: 'KeyK', ctrlKey: true },
          { key: 'k', code: 'KeyK', metaKey: true },
          { key: '/', code: 'Slash' },
        ]) {
          document.body.dispatchEvent(new KeyboardEvent('keydown', { bubbles: true, cancelable: true, ...init }));
        }
        // Case C: document.activeElement is body, while event.target is inside terminal.
        document.body.tabIndex = -1;
        document.body.focus();
        for (const init of [
          { key: ' ', code: 'Space', ctrlKey: true },
          { key: 'k', code: 'KeyK', ctrlKey: true },
          { key: 'k', code: 'KeyK', metaKey: true },
          { key: '/', code: 'Slash' },
        ]) {
          el.dispatchEvent(new KeyboardEvent('keydown', { bubbles: true, cancelable: true, ...init }));
        }
      }, termSel);
      await assertNoNewTriggers(tab, before, `terminal pass-through ${termSel}`);
    }

    // Shell active-frame wsShell command-modal rid check rejects wrong rid.
    const beforeRid = await tab.evaluate(() => window.__cmdFixture.log.length);
    await session.evaluate(() => {
      window.parent.postMessage({ wsShell: 'key', key: 'command-modal', mode: 'toggle', shortcut: 'cmd-k', rid: 'wrongrid999' }, location.origin);
    });
    await assertNoNewTriggers(tab, beforeRid, 'shell rejects command-modal with wrong rid');

    await session.evaluate(() => document.getElementById('cmd-editable-fixture')?.remove());
    console.log('PASS live-session chords, editable /, .xterm/.tm-host target+activeElement, rid guard');

    // 3. Real Settings modal frame (/settings).
    await tab.evaluate(() => window.wsOpenSettings('/settings'));
    const settingsFrameLoc = tab.locator('#workflow-settings-card iframe');
    await settingsFrameLoc.waitFor({ state: 'visible' });
    const settingsFrame = await content(settingsFrameLoc);
    await settingsFrame.waitForFunction(() => !!window.WsCommandShortcut && document.readyState === 'complete');
    await assertContextChords(tab, async () => {
      await tab.evaluate(() => document.querySelector('#workflow-settings-card iframe')?.focus({ preventScroll: true }));
      await settingsFrame.evaluate(() => {
        document.body.tabIndex = -1;
        document.body.focus({ preventScroll: true });
      });
    }, 'settings-frame');
    // Inside settings search input: / stays text, Ctrl+K toggles.
    await tab.evaluate(() => window.__cmdFixture.reset());
    const settingsInput = settingsFrame.locator('input[type="search"], input[type="text"]').first();
    if (await settingsInput.count()) {
      await settingsInput.focus();
      await tab.keyboard.press('/');
      await assertNoNewTriggers(tab, 0, 'settings search input slash');
      await tab.keyboard.press('Control+k');
      await waitForLogCount(tab, 1, 'settings search input Ctrl+K');
      await settingsInput.fill('');
    }
    await tab.evaluate(() => window.__cmdFixture.reset());
    // Close Settings modal cleanly.
    await tab.evaluate(() => {
      const dlg = document.getElementById('workflow-settings');
      if (dlg && dlg.open) dlg.dispatchEvent(new Event('cancel', { cancelable: true }));
    });
    await tab.waitForFunction(() => !document.getElementById('workflow-settings')?.open);
    console.log('PASS settings modal frame chords + editable slash');

    // 4. Real Ticket Map expanded overlay inside live session frame.
    await session.evaluate(() => window.WsCards.showSys('ticketmap'));
    await session.locator('#tmdock .d-tm-exp').waitFor({ state: 'visible' });
    await session.locator('#tmdock .d-tm-exp').click();
    await session.locator('#tmback:not([hidden])').waitFor({ state: 'visible' });
    await assertContextChords(tab, async () => {
      await tab.evaluate(() => document.querySelector('iframe.sframe.on')?.focus({ preventScroll: true }));
      await session.evaluate(() => {
        const hdr = document.querySelector('#tmback .d-tm-hd') || document.querySelector('#tmback');
        hdr.tabIndex = -1;
        hdr.focus({ preventScroll: true });
      });
    }, 'ticketmap-expanded');
    // Ticket map search input: bare / stays text.
    const tmSearch = session.locator('#tmback input[type="search"], #tmback input[type="text"]').first();
    if (await tmSearch.count()) {
      await tab.evaluate(() => window.__cmdFixture.reset());
      await tmSearch.focus();
      await tab.keyboard.press('/');
      await assertNoNewTriggers(tab, 0, 'ticketmap search input slash');
      assert.equal(await tmSearch.inputValue(), '/', 'ticketmap search kept slash');
      await tmSearch.fill('');
    }
    await session.evaluate(() => {
      const hdr = document.querySelector('#tmback .d-tm-hd') || document.querySelector('#tmback');
      hdr.tabIndex = -1;
      hdr.focus({ preventScroll: true });
    });
    await tab.keyboard.press('Escape');
    await session.locator('#tmback[hidden]').waitFor({ state: 'attached' });
    console.log('PASS ticketmap expanded overlay chords + search slash');

    // 5. Real sandboxed doc-frame (board/convo iframe.doc-frame).
    if (!(await session.locator('#convo').isVisible())) {
      await session.locator('#conv-sys-group [data-tab-id="main"], #tabbar [data-tab="convo"]').first().click();
    }
    const docFrameLoc = session.locator('#r-entries iframe.doc-frame').first();
    await docFrameLoc.waitFor({ state: 'visible' });
    const docFrame = await content(docFrameLoc);
    await docFrame.waitForFunction(() => !!window.WsCommandShortcut && document.readyState === 'complete');
    // One initial real click while modal is hidden grants userActivation + focus inside sandboxed doc-frame.
    await docFrame.locator('body').click({ position: { x: 8, y: 8 } });
    await assertContextChords(tab, async () => {
      await tab.evaluate(() => document.querySelector('iframe.sframe.on')?.focus({ preventScroll: true }));
      await session.evaluate(() => document.querySelector('#r-entries iframe.doc-frame')?.focus({ preventScroll: true }));
      await docFrame.evaluate(() => {
        document.body.tabIndex = -1;
        document.body.focus({ preventScroll: true });
      });
    }, 'sandboxed-doc-frame');
    console.log('PASS sandboxed doc-frame chords (Ctrl+Space, Ctrl/Cmd+K, bare /)');

    // 6. Real Companion Brain messenger frame (default compact=1 WITHOUT hide_composer).
    await tab.evaluate(() => {
      document.dispatchEvent(new CustomEvent('ws-companion-config', { detail: { level: 'messenger', enabled: true } }));
    });
    await tab.waitForFunction(() => !!window.WsCompanionMessenger && window.WsCompanionMessenger.isMounted());
    await tab.evaluate(() => window.WsCompanionMessenger.open());
    const brainFrameLoc = tab.locator('iframe.ws-cm-frame');
    await brainFrameLoc.waitFor({ state: 'visible' });
    const brainFrame = await content(brainFrameLoc);
    await brainFrame.waitForURL(url => url.pathname === `/s/${brain}`);
    await brainFrame.waitForFunction(() => !!window.WsCommandShortcut && document.readyState === 'complete');

    // Default compact=1 layout invariants (composer MUST remain present and visible).
    const defaultCompactState = await brainFrame.evaluate(() => {
      const root = document.documentElement;
      const grid = document.getElementById('grid');
      const composer = document.getElementById('composer');
      const ctext = document.getElementById('ctext');
      return {
        compact: root.getAttribute('data-compact'),
        hideComposer: root.getAttribute('data-hide-composer'),
        hasComposerAttr: grid ? grid.hasAttribute('data-has-composer') : false,
        composerExists: !!composer,
        composerHidden: composer ? composer.hidden : true,
        composerDisplay: composer ? getComputedStyle(composer).display : 'none',
        ctextExists: !!ctext,
      };
    });
    assert.equal(defaultCompactState.compact, '1', 'default compact has data-compact=1');
    assert.equal(defaultCompactState.hideComposer, null, 'default compact omits data-hide-composer');
    assert.equal(defaultCompactState.hasComposerAttr, true, 'default compact keeps data-has-composer');
    assert.equal(defaultCompactState.composerExists, true, 'default compact renders #composer');
    assert.equal(defaultCompactState.composerHidden, false, 'default compact #composer not hidden');
    assert.notEqual(defaultCompactState.composerDisplay, 'none', 'default compact #composer visible');
    assert.equal(defaultCompactState.ctextExists, true, 'default compact renders #ctext');

    await assertContextChords(tab, async () => {
      await tab.evaluate(() => document.querySelector('iframe.ws-cm-frame')?.focus({ preventScroll: true }));
      await brainFrame.evaluate(() => {
        const el = document.querySelector('#r-entries') || document.body;
        el.tabIndex = -1;
        el.focus({ preventScroll: true });
      });
    }, 'companion-brain-compact');

    // Inside Brain frame composer editor (#ctext + .wsc-editor): / stays text, Ctrl+K toggles.
    await tab.evaluate(() => window.__cmdFixture.reset());
    const brainEditor = brainFrame.locator('#ctext + .wsc-editor');
    await brainEditor.waitFor({ state: 'visible' });
    await tab.evaluate(() => document.querySelector('iframe.ws-cm-frame')?.focus({ preventScroll: true }));
    await brainEditor.focus();
    assert.equal(
      await brainFrame.evaluate(() => !!document.activeElement?.classList?.contains('wsc-editor')),
      true,
      'brain compact #ctext + .wsc-editor owns focus',
    );
    await tab.keyboard.press('/');
    await assertNoNewTriggers(tab, 0, 'brain compact composer editor slash');
    assert.equal(
      await brainFrame.evaluate(() => document.getElementById('ctext').value),
      '/',
      'brain compact composer backing #ctext kept slash',
    );
    await tab.keyboard.press('Control+k');
    await waitForLogCount(tab, 1, 'brain compact composer editor Ctrl+K');
    await tab.evaluate(() => window.__cmdFixture.reset());
    await brainEditor.fill('');
    assert.equal(
      await brainFrame.evaluate(() => document.getElementById('ctext').value),
      '',
      'brain compact composer backing #ctext cleared',
    );

    // Brain command receiver rejects mismatched rid.
    await brainFrame.evaluate(() => {
      window.parent.postMessage({ wsShell: 'key', key: 'command-modal', mode: 'toggle', shortcut: 'cmd-k', rid: 'wrongbrainrid' }, location.origin);
    });
    await assertNoNewTriggers(tab, 0, 'brain receiver rejects wrong rid');

    await tab.evaluate(() => window.WsCompanionMessenger.close());
    console.log('PASS Companion Brain default compact=1 frame chords, composer intact, rid guard');

    // 7-10. Mini-frame bridge, hide_composer=1, security, live stream/stop/reconnect, lifecycle, overlay Escape chain.
    await runMiniSuite({
      tab,
      base,
      ctrl,
      leadA,
      leadB,
      miniA,
      miniB,
      viewport,
      content,
      waitForLogCount,
      assertNoNewTriggers,
      assertContextChords,
      assertExclusionsInDoc,
    });

    assert.deepEqual(httpErrors, [], 'zero unexpected HTTP >= 400 responses');
    assert.deepEqual(errors, [], 'zero browser console/page errors');
    assert.deepEqual(requests, [], 'zero unexpected failed network requests');
    await tab.close();
    console.log('ALL PASS Phase 2 command shortcut + mini-frame Chromium E2E');
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exitCode = 1;
});
