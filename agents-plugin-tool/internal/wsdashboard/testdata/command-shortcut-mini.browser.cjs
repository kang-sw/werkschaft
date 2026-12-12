const assert = require('node:assert/strict');

const pixel = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=';

async function whole(locator, viewport) {
  assert.deepEqual(await locator.boundingBox(), { x: 0, y: 0, ...viewport });
}

async function mountMiniBridge(tab, miniRid) {
  await tab.evaluate(rid => {
    const f = window.__cmdFixture;
    f.reset();
    f.setOpen(true);
    const events = { ready: [], state: [], settled: [], digest: [], shortcut: [], escape: [], all: [] };
    const bridge = window.WsMiniFrameBridge.createMiniFrameBridge({
      host: f.host,
      miniRid: rid,
      isActive: () => f.state().open,
      onReady: m => events.ready.push(m),
      onState: m => events.state.push(m),
      onTurnSettled: m => events.settled.push(m),
      onDigestSent: m => events.digest.push(m),
      onShortcut: m => {
        events.shortcut.push(m);
        window.WsCommandModalOwner.trigger(m.key, m.mode);
      },
      onEscape: m => {
        events.escape.push(m);
        window.WsCommandModalOwner.close();
      },
      onMessage: m => events.all.push(m),
    });
    Object.assign(bridge.iframe.style, { width: '100%', height: '100%', border: '0', flex: '1' });
    f.setBridge(bridge);
    window.__miniBridge = bridge;
    window.__miniEvents = events;
  }, miniRid);
}

async function waitMiniReady(tab, expectedRid, content) {
  await tab.waitForFunction(
    rid => !!window.__miniBridge && window.__miniBridge.isReady() && window.__miniBridge.getMiniRid() === rid,
    expectedRid
  );
  const frameLoc = tab.locator('#test-cmd-mini-host iframe.ws-mini-chat-frame');
  const frame = await content(frameLoc);
  await frame.waitForFunction(() => !!window.WsMiniFrameEmitter && !!window.WsCommandShortcut);
  return { frameLoc, frame };
}

async function waitMiniConnected(tab) {
  await tab.waitForFunction(() => {
    const st = window.__miniBridge?.getLastState?.();
    return !!st && st.connected === true && st.reconnecting === false;
  });
}

module.exports = async function runMiniSuite(ctx) {
  const {
    tab, base, ctrl, leadA, leadB, miniA, miniB, viewport,
    content, waitForLogCount, assertNoNewTriggers, assertExclusionsInDoc,
  } = ctx;

  // 7. Mount hide_composer=1 mini frame via WsMiniFrameBridge.createMiniFrameBridge.
  await mountMiniBridge(tab, miniA);
  let { frameLoc: miniLoc, frame: miniFrame } = await waitMiniReady(tab, miniA, content);

  const iframeAttrs = await miniLoc.evaluate(el => ({
    overlayChild: el.getAttribute('data-ws-overlay-child'),
    miniRid: el.getAttribute('data-mini-rid'),
    src: el.getAttribute('src'),
  }));
  assert.equal(iframeAttrs.overlayChild, '1', 'mini iframe marks data-ws-overlay-child=1');
  assert.equal(iframeAttrs.miniRid, miniA, 'mini iframe sets data-mini-rid');
  assert.equal(iframeAttrs.src, `/s/${miniA}?frame=1&compact=1&hide_composer=1`, 'miniFrameURL format');

  const readyState = await tab.evaluate(() => ({
    readyCount: window.__miniEvents.ready.length,
    firstReady: window.__miniEvents.ready[0],
    lastState: window.__miniBridge.getLastState(),
  }));
  assert.equal(readyState.readyCount, 1, 'exactly one ready event on initial mount');
  assert.equal(readyState.firstReady.wsMiniFrame, 'ready');
  assert.equal(readyState.firstReady.rid, miniA);
  assert.equal(readyState.firstReady.active, true);
  assert.equal(typeof readyState.firstReady.connected, 'boolean', 'ready reports boolean connected');
  assert.equal(typeof readyState.firstReady.reconnecting, 'boolean', 'ready reports boolean reconnecting');
  assert.equal(readyState.firstReady.contextKnown, true);
  assert.equal(readyState.firstReady.contextPct, 42);
  assert.equal(readyState.lastState.contextPct, 42);
  // Ready fires at hydration (before stream open); wait for real WS state to settle connected.
  await waitMiniConnected(tab);

  // Verify hide_composer=1 DOM contract: #composer and controls omitted; .mini-ctx-host keeps #r-ctx.
  const hideDom = await miniFrame.evaluate(() => ({
    frame: document.documentElement.getAttribute('data-frame'),
    compact: document.documentElement.getAttribute('data-compact'),
    hideComposer: document.documentElement.getAttribute('data-hide-composer'),
    gridHasComposer: document.getElementById('grid')?.hasAttribute('data-has-composer') ?? false,
    composer: !!document.getElementById('composer'),
    ctext: !!document.getElementById('ctext'),
    csend: !!document.getElementById('csend'),
    cchips: !!document.getElementById('cchips'),
    cimgs: !!document.getElementById('cimgs'),
    ibadge: !!document.getElementById('ibadge'),
    ctxHost: !!document.querySelector('.mini-ctx-host[hidden][aria-hidden="true"] #r-ctx'),
    ctxPctText: document.querySelector('#r-ctx .sb-pct')?.textContent?.trim() || '',
  }));
  assert.deepEqual(hideDom, {
    frame: '1',
    compact: '1',
    hideComposer: '1',
    gridHasComposer: false,
    composer: false,
    ctext: false,
    csend: false,
    cchips: false,
    cimgs: false,
    ibadge: false,
    ctxHost: true,
    ctxPctText: '42%',
  }, 'hide_composer=1 omits composer DOM while preserving hidden #r-ctx');

  // Shortcuts inside hide_composer=1 mini iframe relay through WsMiniFrameEmitter -> bridge -> owner (1 toggle each).
  const focusMiniBody = async () => {
    await tab.evaluate(() => {
      window.__cmdFixture.setOpen(true);
      window.__miniBridge?.iframe?.focus?.({ preventScroll: true });
    });
    await miniFrame.evaluate(() => {
      const el = document.querySelector('#r-entries') || document.body;
      el.tabIndex = -1;
      el.focus({ preventScroll: true });
    });
  };
  await tab.evaluate(() => {
    window.__cmdFixture.log.length = 0;
    window.__miniEvents.shortcut.length = 0;
  });

  for (const [chord, key, op, expectOpen] of [
    ['Control+Space', 'ctrl-space', 'toggle', false],
    ['Control+k', 'cmd-k', 'toggle', false],
    ['Meta+k', 'cmd-k', 'toggle', false],
    ['/', 'slash', 'open', true],
  ]) {
    const prev = await tab.evaluate(() => window.__cmdFixture.log.length);
    await focusMiniBody();
    await tab.keyboard.press(chord);
    const ev = await waitForLogCount(tab, prev + 1, `mini-frame ${chord}`);
    assert.equal(ev.op, op, `mini-frame ${chord} op`);
    assert.equal(ev.source, key, `mini-frame ${chord} source`);
    assert.equal(ev.open, expectOpen, `mini-frame ${chord} open state`);
  }
  const relayedShortcuts = await tab.evaluate(() => window.__miniEvents.shortcut.map(m => ({ rid: m.rid, mode: m.mode, key: m.key })));
  assert.deepEqual(relayedShortcuts, [
    { rid: miniA, mode: 'toggle', key: 'ctrl-space' },
    { rid: miniA, mode: 'toggle', key: 'cmd-k' },
    { rid: miniA, mode: 'toggle', key: 'cmd-k' },
    { rid: miniA, mode: 'open', key: 'slash' },
  ], 'mini frame emitter relayed exact shortcut packets');

  await focusMiniBody();
  await assertExclusionsInDoc(tab, miniFrame, 'mini-frame');
  console.log('PASS hide_composer=1 DOM contract + mini-frame shortcut relay + exclusions');

  // 8. Bridge security validation: reject invalid origin, invalid source, wrong rid, unknown/mutation packets.
  // Reopen fixture modal after assertExclusionsInDoc's reset() so bridge isActive() and visibility are active.
  await tab.evaluate(() => window.__cmdFixture.setOpen(true));
  const secRes = await tab.evaluate(({ miniA, miniB }) => {
    const beforeAll = window.__miniEvents.all.length;
    const beforeCmd = window.__cmdFixture.log.length;
    const iframe = window.__miniBridge.iframe;
    const realWin = iframe.contentWindow;
    const decoy = document.createElement('iframe');
    decoy.src = 'about:blank';
    document.body.appendChild(decoy);
    const decoyWin = decoy.contentWindow;

    const validShortcut = { wsMiniFrame: 'shortcut', rid: miniA, mode: 'toggle', key: 'cmd-k' };
    const validState = { wsMiniFrame: 'state', rid: miniA, active: true, running: true, connected: true, reconnecting: false };

    const forged = [
      // Wrong origin.
      { origin: 'https://evil.test', source: realWin, data: validShortcut },
      { origin: 'null', source: realWin, data: validState },
      // Wrong source.
      { origin: location.origin, source: window, data: validShortcut },
      { origin: location.origin, source: decoyWin, data: validShortcut },
      { origin: location.origin, source: null, data: validShortcut },
      // Wrong or invalid rid.
      { origin: location.origin, source: realWin, data: { ...validShortcut, rid: miniB } },
      { origin: location.origin, source: realWin, data: { ...validShortcut, rid: '../escape' } },
      // Unknown / mutation commands (strict read-only allowlist).
      { origin: location.origin, source: realWin, data: { wsMiniFrame: 'send', rid: miniA, text: 'inject' } },
      { origin: location.origin, source: realWin, data: { wsMiniFrame: 'stop', rid: miniA } },
      { origin: location.origin, source: realWin, data: { wsMiniFrame: 'interrupt', rid: miniA } },
      { origin: location.origin, source: realWin, data: { wsMiniFrame: 'harness', rid: miniA, harness: 'codex' } },
      { origin: location.origin, source: realWin, data: { wsMiniFrame: 'digest', rid: miniA } },
      // Legacy / malformed discriminant.
      { origin: location.origin, source: realWin, data: { wsMiniFrame: 1, type: 'shortcut', rid: miniA, mode: 'toggle', key: 'cmd-k' } },
      { origin: location.origin, source: realWin, data: { wsMiniFrame: 'shortcut', rid: miniA, mode: 'open', key: 'cmd-k' } },
    ];

    const validatorResults = forged.map(ev =>
      window.WsMiniFrameBridge.validateMiniFrameEvent(ev, location.origin, realWin, miniA)
    );
    for (const ev of forged) {
      window.dispatchEvent(new MessageEvent('message', ev));
    }
    decoy.remove();
    return {
      allNull: validatorResults.every(r => r === null),
      afterAll: window.__miniEvents.all.length,
      beforeAll,
      afterCmd: window.__cmdFixture.log.length,
      beforeCmd,
    };
  }, { miniA, miniB });
  assert.equal(secRes.allNull, true, 'validateMiniFrameEvent rejected all forged packets');
  assert.equal(secRes.afterAll, secRes.beforeAll, 'live bridge ignored all forged messages');
  assert.equal(secRes.afterCmd, secRes.beforeCmd, 'owner ignored all forged shortcut messages');

  // Hidden mini iframe rejects shortcut/escape relays while still permitting state updates.
  const hiddenRes = await tab.evaluate(rid => {
    window.__cmdFixture.setOpen(true);
    const iframe = window.__miniBridge.iframe;
    const preOpen = window.__cmdFixture.state().open;
    const preVisible = iframe.getBoundingClientRect().width > 0;
    const prevState = window.__miniBridge.getLastState();
    const beforeShortcut = window.__miniEvents.shortcut.length;
    const beforeEscape = window.__miniEvents.escape.length;
    const beforeStateCount = window.__miniEvents.state.length;
    const beforeCmd = window.__cmdFixture.log.length;
    iframe.hidden = true;
    try {
      window.dispatchEvent(new MessageEvent('message', {
        origin: location.origin,
        source: iframe.contentWindow,
        data: { wsMiniFrame: 'shortcut', rid, mode: 'toggle', key: 'cmd-k' },
      }));
      window.dispatchEvent(new MessageEvent('message', {
        origin: location.origin,
        source: iframe.contentWindow,
        data: { wsMiniFrame: 'escape', rid },
      }));
      window.dispatchEvent(new MessageEvent('message', {
        origin: location.origin,
        source: iframe.contentWindow,
        data: { wsMiniFrame: 'state', rid, active: true, running: false, connected: true, reconnecting: false, contextPct: prevState?.contextPct ?? 42, contextKnown: true },
      }));
    } finally {
      iframe.hidden = false;
    }
    return {
      preOpen,
      preVisible,
      shortcutDelta: window.__miniEvents.shortcut.length - beforeShortcut,
      escapeDelta: window.__miniEvents.escape.length - beforeEscape,
      cmdDelta: window.__cmdFixture.log.length - beforeCmd,
      stateDelta: window.__miniEvents.state.length - beforeStateCount,
      modalStillOpen: window.__cmdFixture.state().open,
    };
  }, miniA);
  assert.deepEqual(hiddenRes, {
    preOpen: true,
    preVisible: true,
    shortcutDelta: 0,
    escapeDelta: 0,
    cmdDelta: 0,
    stateDelta: 1,
    modalStillOpen: true,
  }, 'hidden mini iframe blocks shortcut/escape while allowing state');
  console.log('PASS mini-frame bridge security (origin, source, rid, read-only allowlist, hidden visibility guard)');

  // 8b. Parent->mini read-only controls (ping-state, focus-scroll, sync-theme) + inbound mini auth.
  const stateBeforePing = await tab.evaluate(() => window.__miniEvents.state.length);
  assert.equal(await tab.evaluate(() => window.__miniBridge.pingState()), true, 'pingState returns true');
  await tab.waitForFunction(n => window.__miniEvents.state.length > n, stateBeforePing);
  const pingedState = await tab.evaluate(() => window.__miniEvents.state[window.__miniEvents.state.length - 1]);
  assert.equal(pingedState.wsMiniFrame, 'state');
  assert.equal(pingedState.rid, miniA);
  assert.equal(pingedState.connected, true);
  assert.equal(pingedState.contextPct, 42);

  // sync-theme updates data-theme + data-cm-theme cleanly and rejects invalid themes.
  const initTheme = await miniFrame.evaluate(() => document.documentElement.getAttribute('data-theme') || 'light');
  const altTheme = initTheme === 'dark' ? 'light' : 'dark';
  assert.equal(await tab.evaluate(t => window.__miniBridge.syncTheme(t, 'mint'), altTheme), true, 'syncTheme returns true');
  await miniFrame.waitForFunction(
    ({ t, cm }) => document.documentElement.getAttribute('data-theme') === t && document.documentElement.getAttribute('data-cm-theme') === cm,
    { t: altTheme, cm: 'mint' }
  );
  assert.equal(await tab.evaluate(() => window.__miniBridge.postControl({ wsMiniFrame: 'sync-theme', theme: 'neon' })), false, 'postControl rejects invalid theme');
  assert.equal(await tab.evaluate(() => window.__miniBridge.postControl({ wsMiniFrame: 'send', text: 'inject' })), false, 'postControl rejects mutation command');

  // Inbound mini iframe control receiver rejects wrong origin, wrong source, wrong rid, and unknown/mutation packets.
  const stateBeforeForgedCtrl = await tab.evaluate(() => window.__miniEvents.state.length);
  const forgedCtrlTheme = altTheme === 'dark' ? 'light' : 'dark';
  await miniFrame.evaluate(({ miniA, miniB, badTheme }) => {
    const forged = [
      { origin: 'https://evil.test', source: window.parent, data: { wsMiniFrame: 'sync-theme', rid: miniA, theme: badTheme } },
      { origin: location.origin, source: window, data: { wsMiniFrame: 'sync-theme', rid: miniA, theme: badTheme } },
      { origin: location.origin, source: null, data: { wsMiniFrame: 'ping-state', rid: miniA } },
      { origin: location.origin, source: window.parent, data: { wsMiniFrame: 'sync-theme', rid: miniB, theme: badTheme } },
      { origin: location.origin, source: window.parent, data: { wsMiniFrame: 'sync-theme', rid: miniA, theme: 'neon' } },
      { origin: location.origin, source: window.parent, data: { wsMiniFrame: 'send', rid: miniA, text: 'inject' } },
    ];
    for (const ev of forged) {
      window.dispatchEvent(new MessageEvent('message', ev));
    }
  }, { miniA, miniB, badTheme: forgedCtrlTheme });
  assert.equal(await miniFrame.evaluate(() => document.documentElement.getAttribute('data-theme')), altTheme, 'forged parent controls did not alter theme');
  assert.equal(await tab.evaluate(() => window.__miniEvents.state.length), stateBeforeForgedCtrl, 'forged ping-state did not emit state');

  // Restore original theme cleanly.
  const restoreTheme = initTheme === 'dark' ? 'dark' : 'light';
  assert.equal(await tab.evaluate(t => window.__miniBridge.syncTheme(t, 'default'), restoreTheme), true, 'restore syncTheme returns true');
  await miniFrame.waitForFunction(
    ({ t, cm }) => document.documentElement.getAttribute('data-theme') === t && document.documentElement.getAttribute('data-cm-theme') === cm,
    { t: restoreTheme, cm: 'default' }
  );

  // focus-scroll focuses #convo with tabindex=-1 and scrolls to bottom when toBottom !== false.
  const scrollable = await miniFrame.evaluate(() => {
    const convo = document.getElementById('convo');
    const pad = document.createElement('div');
    pad.id = 'test-scroll-pad';
    Object.assign(pad.style, { height: '1200px', flex: '0 0 auto' });
    convo.appendChild(pad);
    convo.scrollTop = 0;
    convo.dispatchEvent(new Event('scroll'));
    if (document.activeElement && document.activeElement.blur) document.activeElement.blur();
    return convo.scrollHeight > convo.clientHeight;
  });
  assert.equal(scrollable, true, 'mini #convo scrollable with pad');
  try {
    assert.equal(await tab.evaluate(() => window.__miniBridge.focusScroll({ toBottom: true })), true, 'focusScroll(toBottom:true) returns true');
    await miniFrame.waitForFunction(() => {
      const convo = document.getElementById('convo');
      return document.activeElement === convo && convo.getAttribute('tabindex') === '-1' && convo.scrollTop > 0;
    });
    await miniFrame.evaluate(() => new Promise(resolve => {
      const convo = document.getElementById('convo');
      convo.scrollTop = 0;
      convo.dispatchEvent(new Event('scroll'));
      if (document.activeElement && document.activeElement.blur) document.activeElement.blur();
      requestAnimationFrame(() => resolve());
    }));
    assert.equal(await tab.evaluate(() => window.__miniBridge.focusScroll({ toBottom: false })), true, 'focusScroll(toBottom:false) returns true');
    await miniFrame.waitForFunction(() => document.activeElement === document.getElementById('convo'));
    assert.equal(await miniFrame.evaluate(() => document.getElementById('convo').scrollTop), 0, 'focusScroll(toBottom:false) preserved scrollTop');
  } finally {
    await miniFrame.evaluate(() => { document.getElementById('test-scroll-pad')?.remove(); });
  }
  console.log('PASS parent->mini read-only controls (ping-state, sync-theme, focus-scroll + inbound auth)');

  // 9. Mini-frame real session features: tool turns, <ws:view>, live streaming, stop, digest, WS reconnect.
  await focusMiniBody();
  assert(await miniFrame.locator('#r-entries details.turnline').count() >= 1, 'initial mini transcript renders a flat turn footer');
  const miniDocFrameLoc = miniFrame.locator('#r-entries iframe.doc-frame').first();
  await miniDocFrameLoc.waitFor({ state: 'visible' });
  const miniDocFrame = await content(miniDocFrameLoc);
  await miniDocFrame.locator('[data-cam="zoom"]').waitFor({ state: 'visible' });

  // Live streaming via real production POST /s/<leadA>/mini-chat/send.
  const sendRes = await tab.evaluate(async ({ leadA }) => {
    const res = await fetch(`/s/${encodeURIComponent(leadA)}/mini-chat/send`, {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ prompt: 'Inspect mini live stream' }),
    });
    return { status: res.status, body: await res.json() };
  }, { leadA });
  assert.equal(sendRes.status, 200, `mini-chat/send status: ${JSON.stringify(sendRes)}`);
  assert.equal(sendRes.body.mini_reply_id, miniA);
  assert.equal(sendRes.body.running, true);

  await miniFrame.locator('#r-convlive').filter({ hasText: 'Live streaming token alpha-' }).waitFor();
  await tab.waitForFunction(() => window.__miniBridge.getLastState()?.running === true);
  assert.equal(await tab.evaluate(() => window.__miniBridge.getLastState().phase), 'replying');

  // Stop / cancel via real production POST /s/<leadA>/mini-chat/stop.
  const settledBeforeStop = await tab.evaluate(() => window.__miniEvents.settled.length);
  const stopRes = await tab.evaluate(async ({ leadA }) => {
    const res = await fetch(`/s/${encodeURIComponent(leadA)}/mini-chat/stop`, {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: '{}',
    });
    return { status: res.status, body: await res.json() };
  }, { leadA });
  assert.equal(stopRes.status, 200, `mini-chat/stop status: ${JSON.stringify(stopRes)}`);
  assert.equal(stopRes.body.running, false);

  await tab.waitForFunction(() => window.__miniBridge.getLastState()?.running === false);
  await tab.waitForFunction(n => window.__miniEvents.settled.length > n, settledBeforeStop);

  // Live settled reply + new tool turn + context meter update.
  const turnsBefore = await miniFrame.locator('#r-entries details.turnline').count();
  assert.equal((await fetch(`${ctrl}/mini/settle?rid=${encodeURIComponent(miniA)}`)).status, 204);
  await miniFrame.locator('#r-entries').filter({ hasText: 'Settled live reply alpha-live-03' }).waitFor();
  await miniFrame.waitForFunction(n => document.querySelectorAll('#r-entries details.turnline').length > n, turnsBefore);
  await tab.waitForFunction(() => window.__miniBridge.getLastState()?.contextPct === 55);

  // Live digest-sent notification.
  const digestBefore = await tab.evaluate(() => window.__miniEvents.digest.length);
  assert.equal((await fetch(`${ctrl}/mini/digest?rid=${encodeURIComponent(miniA)}`)).status, 204);
  await tab.waitForFunction(n => window.__miniEvents.digest.length > n, digestBefore);
  const lastDigest = await tab.evaluate(() => window.__miniEvents.digest[window.__miniEvents.digest.length - 1]);
  assert.equal(lastDigest.wsMiniFrame, 'digest-sent');
  assert.equal(lastDigest.rid, miniA);

  // Real WS drop + automatic reconnect recovery (no duplicate subscriptions or duplicate entries).
  const stateBeforeDrop = await tab.evaluate(() => window.__miniEvents.state.length);
  const wsBeforeDrop = await miniFrame.evaluate(rid => window.__wsTrack.stats(`/s/${rid}/events`), miniA);
  assert.equal(wsBeforeDrop.active, 1, `expected exactly 1 active mini WS before drop, got ${JSON.stringify(wsBeforeDrop)}`);
  const dropped = await miniFrame.evaluate(rid => window.__wsTrack.closeMatching(`/s/${rid}/events`), miniA);
  assert.equal(dropped, 1, 'closed active mini WS');

  await tab.waitForFunction(
    n => window.__miniEvents.state.slice(n).some(s => s.connected === false && s.reconnecting === true),
    stateBeforeDrop
  );
  await miniFrame.waitForFunction(
    ({ rid, prevTotal, prevOpened }) => {
      const st = window.__wsTrack.stats(`/s/${rid}/events`);
      return st.total > prevTotal && st.active === 1 && st.opened > prevOpened;
    },
    { rid: miniA, prevTotal: wsBeforeDrop.total, prevOpened: wsBeforeDrop.opened }
  );
  await tab.waitForFunction(() => window.__miniBridge.getLastState()?.connected === true && window.__miniBridge.getLastState()?.reconnecting === false);

  assert.equal((await fetch(`${ctrl}/mini/post-reconnect?rid=${encodeURIComponent(miniA)}`)).status, 204);
  await miniFrame.locator('#r-entries').filter({ hasText: 'Post-reconnect live message alpha-04' }).waitFor();
  const postReconnectOccurrences = await miniFrame.evaluate(() => {
    const txt = document.getElementById('r-entries')?.textContent || '';
    return txt.split('Post-reconnect live message alpha-04').length - 1;
  });
  assert.equal(postReconnectOccurrences, 1, 'post-reconnect message appears exactly once');
  console.log('PASS mini-frame tool turns, <ws:view>, live streaming, stop, digest-sent, WS reconnect');

  // 10. Lifecycle: close/reopen twice + lead switch (Lead A -> Lead B -> Lead A), no duplicates or mixed histories.
  for (let cycle = 1; cycle <= 2; cycle++) {
    await tab.evaluate(() => {
      window.__miniBridge.destroy();
      window.__cmdFixture.setBridge(null);
      window.__cmdFixture.setOpen(false);
    });
    assert.equal(await tab.locator('#test-cmd-mini-host iframe').count(), 0, `close cycle ${cycle} removed mini iframe`);

    await mountMiniBridge(tab, miniA);
    ({ frameLoc: miniLoc, frame: miniFrame } = await waitMiniReady(tab, miniA, content));
    await waitMiniConnected(tab);
    const wsStats = await miniFrame.evaluate(rid => window.__wsTrack.stats(`/s/${rid}/events`), miniA);
    assert.equal(wsStats.active, 1, `reopen cycle ${cycle} has exactly 1 active WS`);
    const textA = await miniFrame.locator('#r-entries').innerText();
    assert(textA.includes('unique-alpha-01'), `reopen cycle ${cycle} retains Lead A mini history`);
    assert(!textA.includes('unique-beta-01'), `reopen cycle ${cycle} has no Lead B history`);

    const prev = await tab.evaluate(() => window.__cmdFixture.log.length);
    await focusMiniBody();
    await tab.keyboard.press('Control+Space');
    await waitForLogCount(tab, prev + 1, `reopen cycle ${cycle} single toggle`);
    await tab.evaluate(() => window.__cmdFixture.setOpen(true));
  }

  // Lead switch in shell (Lead A -> Lead B): primary handler must survive shCommandFallback on frame ready!
  await tab.evaluate(() => window.__cmdFixture.setOpen(false));
  await tab.locator(`#rail a[href="/s/${leadB}"]`).first().click();
  await tab.waitForFunction(rid => {
    const el = document.querySelector('iframe.sframe.on');
    if (!el || location.pathname !== `/s/${rid}` || document.documentElement.getAttribute('data-rid') !== rid) return false;
    try { return el.contentWindow?.location?.pathname === `/s/${rid}`; } catch (_) { return false; }
  }, leadB);
  const leadBFrame = await content(tab.locator('iframe.sframe.on'));
  await leadBFrame.waitForFunction(() => !!window.WsCommandShortcut);

  // Verify real mini-chat/ensure for Lead B resolves miniB.
  const ensureB = await tab.evaluate(async ({ leadB }) => {
    const res = await fetch(`/s/${encodeURIComponent(leadB)}/mini-chat/ensure`, {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: '{}',
    });
    return { status: res.status, body: await res.json() };
  }, { leadB });
  assert.equal(ensureB.status, 200);
  assert.equal(ensureB.body.mini_reply_id, miniB);

  // Switch bridge to Lead B's mini via setMiniRid(miniB).
  await tab.evaluate(rid => {
    window.__cmdFixture.setOpen(true);
    window.__miniBridge.setMiniRid(rid);
  }, miniB);
  ({ frameLoc: miniLoc, frame: miniFrame } = await waitMiniReady(tab, miniB, content));
  await waitMiniConnected(tab);
  const stateB = await tab.evaluate(() => window.__miniBridge.getLastState());
  assert.equal(stateB.contextPct, 18, 'Lead B mini reports Lead B context');
  const textB = await miniFrame.locator('#r-entries').innerText();
  assert(textB.includes('unique-beta-01') && textB.includes('unique-beta-02'), 'Lead B mini shows Lead B history');
  assert(!textB.includes('unique-alpha-01'), 'Lead B mini does not mix Lead A history');
  const wsB = await miniFrame.evaluate(rid => window.__wsTrack.stats(`/s/${rid}/events`), miniB);
  assert.equal(wsB.active, 1, 'Lead B mini has exactly 1 active WS');

  // Stale message claiming miniA is rejected while switched to miniB.
  const beforeStale = await tab.evaluate(() => window.__miniEvents.all.length);
  await tab.evaluate(staleRid => {
    window.dispatchEvent(new MessageEvent('message', {
      origin: location.origin,
      source: window.__miniBridge.iframe.contentWindow,
      data: { wsMiniFrame: 'shortcut', rid: staleRid, mode: 'toggle', key: 'cmd-k' },
    }));
  }, miniA);
  await assertNoNewTriggers(tab, await tab.evaluate(() => window.__cmdFixture.log.length), 'stale miniA shortcut ignored');
  assert.equal(await tab.evaluate(() => window.__miniEvents.all.length), beforeStale, 'stale miniA packet dropped');

  // Switch back to Lead A (Lead B -> Lead A) and confirm single handler still active (not clobbered by fallback).
  await tab.evaluate(() => window.__cmdFixture.setOpen(false));
  await tab.locator(`#rail a[href="/s/${leadA}"]`).first().click();
  await tab.waitForFunction(rid => {
    const el = document.querySelector('iframe.sframe.on');
    if (!el || location.pathname !== `/s/${rid}` || document.documentElement.getAttribute('data-rid') !== rid) return false;
    try { return el.contentWindow?.location?.pathname === `/s/${rid}`; } catch (_) { return false; }
  }, leadA);
  await tab.evaluate(rid => {
    window.__cmdFixture.setOpen(true);
    window.__miniBridge.setMiniRid(rid);
  }, miniA);
  ({ frameLoc: miniLoc, frame: miniFrame } = await waitMiniReady(tab, miniA, content));
  await waitMiniConnected(tab);
  const textABack = await miniFrame.locator('#r-entries').innerText();
  assert(textABack.includes('unique-alpha-01'), 'returned to Lead A mini history');
  assert(!textABack.includes('unique-beta-01'), 'no Lead B history leaked after return');
  const prevSwitch = await tab.evaluate(() => window.__cmdFixture.log.length);
  await focusMiniBody();
  await tab.keyboard.press('Control+k');
  await waitForLogCount(tab, prevSwitch + 1, 'after Lead A->B->A switch single toggle');
  console.log('PASS close/reopen + Lead A->B->A switch lifecycle (no duplicates, no mixed history)');

  // 11. Broker overlay from mini child: 1st Escape closes broken-out overlay ONLY, 2nd Escape closes popup.
  // Subcase A: Image viewer (.wbv) broken out from mini child.
  await tab.evaluate(() => window.__cmdFixture.setOpen(true));
  await miniFrame.evaluate(src => {
    const box = document.createElement('div');
    box.className = 'bub';
    box.id = 'mini-broker-image';
    const img = document.createElement('img');
    img.src = src;
    img.tabIndex = 0;
    Object.assign(img.style, { width: '60px', height: '60px' });
    box.appendChild(img);
    Object.assign(box.style, { position: 'fixed', left: '12px', bottom: '12px', zIndex: '100' });
    document.body.appendChild(box);
  }, pixel);
  await miniFrame.locator('#mini-broker-image img').evaluate(async img => { await img.decode(); });
  await miniFrame.locator('#mini-broker-image img').click();

  await tab.locator('.wbv:not([hidden])').waitFor();
  await whole(tab.locator('.wbv'), viewport);
  assert.equal(await miniFrame.locator('.wbv:visible').count(), 0, 'image viewer broke out to top viewport');

  // First Escape: closes broken-out image viewer ONLY; command popup MUST stay open.
  await tab.keyboard.press('Escape');
  await tab.locator('.wbv[hidden]').waitFor({ state: 'attached' });
  assert.equal(await tab.evaluate(() => window.__cmdFixture.state().open), true, '1st Escape closed .wbv only; modal stayed open');

  // Second Escape from inside mini iframe: closes command popup via wsMiniFrame escape.
  await focusMiniBody();
  await tab.keyboard.press('Escape');
  await tab.waitForFunction(() => window.__cmdFixture.state().open === false);
  assert.equal(await tab.evaluate(() => window.__miniEvents.escape.length >= 1), true, 'mini frame relayed Escape to close modal');

  // Subcase B: <ws:view> fullscreen (.wsv-fullscreen) broken out from mini child's doc-frame.
  await tab.evaluate(() => window.__cmdFixture.setOpen(true));
  await miniFrame.evaluate(() => {
    const imgBox = document.getElementById('mini-broker-image');
    if (imgBox) imgBox.style.display = 'none';
  });
  const zoomDoc = await content(miniFrame.locator('#r-entries iframe.doc-frame').first());
  await zoomDoc.locator('[data-cam="zoom"]').click();
  const fsOverlay = tab.locator('.wsv-fullscreen');
  await fsOverlay.waitFor();
  await whole(fsOverlay, viewport);
  assert.equal(await miniFrame.locator('.wsv-fullscreen').count(), 0, 'ws:view fullscreen broke out to top viewport');
  const fsModalFrame = await content(fsOverlay.locator('iframe'));
  await fsModalFrame.waitForFunction(() => document.documentElement.classList.contains('wsv-focused'));

  // First Escape: closes .wsv-fullscreen ONLY; command popup MUST stay open and focus returns to [data-cam="zoom"].
  const escapeCountBeforeSubB = await tab.evaluate(() => window.__miniEvents.escape.length);
  await tab.keyboard.press('Escape');
  await fsOverlay.waitFor({ state: 'detached' });
  await zoomDoc.waitForFunction(() => document.activeElement?.matches('[data-cam="zoom"]'));
  assert.equal(await tab.evaluate(() => window.__cmdFixture.state().open), true, '1st Escape closed .wsv-fullscreen only; modal stayed open');
  assert.equal(await tab.evaluate(() => window.__miniEvents.escape.length), escapeCountBeforeSubB, '1st Escape did not emit mini escape');

  // Second Escape DIRECTLY from restored sandboxed zoomDoc (no focusMiniBody): relays wbDoc:"escape" -> wsMiniFrame:"escape" once to close modal.
  await tab.keyboard.press('Escape');
  await tab.waitForFunction(() => window.__cmdFixture.state().open === false);
  assert.equal(
    await tab.evaluate(() => window.__miniEvents.escape.length),
    escapeCountBeforeSubB + 1,
    '2nd Escape from restored zoomDoc emitted single mini escape packet',
  );

  // Subcase C: 3-step handleCommandModalEscape order (overlay -> picker -> modal) verified via bridge.handleEscape.
  await tab.evaluate(() => window.__cmdFixture.setOpen(true));
  await miniFrame.evaluate(() => {
    const imgBox = document.getElementById('mini-broker-image');
    if (imgBox) imgBox.style.display = '';
  });
  await miniFrame.locator('#mini-broker-image img').click();
  await tab.locator('.wbv:not([hidden])').waitFor();
  const escapeSteps = await tab.evaluate(() => {
    let picker = true;
    let modalClosed = 0;
    const deps = {
      closePicker: () => {
        if (!picker) return false;
        picker = false;
        return true;
      },
      closeModal: () => {
        modalClosed++;
        window.WsCommandModalOwner.close();
      },
    };
    const r1 = window.__miniBridge.handleEscape(deps);
    const openAfter1 = window.__cmdFixture.state().open;
    const r2 = window.__miniBridge.handleEscape(deps);
    const openAfter2 = window.__cmdFixture.state().open;
    const r3 = window.__miniBridge.handleEscape(deps);
    const openAfter3 = window.__cmdFixture.state().open;
    return { r1, openAfter1, r2, openAfter2, r3, openAfter3, modalClosed };
  });
  assert.deepEqual(escapeSteps, {
    r1: 'overlay',
    openAfter1: true,
    r2: 'picker',
    openAfter2: true,
    r3: 'modal',
    openAfter3: false,
    modalClosed: 1,
  }, 'handleCommandModalEscape enforces overlay -> picker -> modal order');

  // Clean up bridge cleanly and verify post-destroy controls are no-ops.
  const postDestroy = await tab.evaluate(() => {
    window.__miniBridge.destroy();
    const res = {
      ping: window.__miniBridge.pingState(),
      focus: window.__miniBridge.focusScroll(),
      theme: window.__miniBridge.syncTheme('dark'),
    };
    window.__cmdFixture.setBridge(null);
    window.__cmdFixture.unregister();
    window.__cmdFixture.modal.remove();
    return res;
  });
  assert.deepEqual(postDestroy, { ping: false, focus: false, theme: false }, 'post-destroy controls return false');
  console.log('PASS mini-child broker overlay Escape chain (image + ws:view fullscreen + 3-step picker order)');
};
