// Run by TestCompanionBodyClickMessengerKnockBrowser against a live rich-rail
// Werkschaft dashboard with VRM 0.x and VRM 1.0 packs: the docked body is the
// messenger trigger and knocks on every click; the narrow entry covers every
// state with no docked VRM.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base, shots, vrm0ID, vrm1ID] = process.argv.slice(2);
const KNOCK_PATH = '/api/companion/knock';
const sleep = ms => new Promise(res => setTimeout(res, ms));

async function until(pred, label, timeout = 6000) {
  const t0 = Date.now();
  while (!(await pred())) {
    if (Date.now() - t0 > timeout) throw new Error('timed out waiting for ' + label);
    await sleep(25);
  }
}

async function composeGrid(browser, outPath, title, panels) {
  fs.mkdirSync(path.dirname(outPath), { recursive: true });
  const page = await browser.newPage({ viewport: { width: 2400, height: 1200 } });
  const items = panels.map(p => ({ label: p.label, src: 'data:image/png;base64,' + p.buf.toString('base64'), maxW: p.maxW }));
  await page.setContent(`<!doctype html><html><head><style>
    * { box-sizing: border-box; margin: 0; padding: 0; }
    body { background: #0f1116; color: #e8ecf4; font: 13px -apple-system, BlinkMacSystemFont, sans-serif; padding: 18px; display: inline-block; }
    h1 { font-size: 15px; margin-bottom: 12px; color: #c7d2fe; }
    .grid { display: grid; grid-template-columns: repeat(${panels.length}, auto); gap: 14px; align-items: start; }
    .card { background: #171a22; border: 1px solid #2b3140; border-radius: 10px; overflow: hidden; display: inline-flex; flex-direction: column; }
    .cap { padding: 7px 11px; font-weight: 600; border-bottom: 1px solid #262c3a; background: #1b1f29; }
    img { display: block; height: auto; }
  </style></head><body><h1></h1><div class="grid" id="g"></div></body></html>`);
  await page.evaluate(async ({ title, items }) => {
    document.querySelector('h1').textContent = title;
    const g = document.getElementById('g');
    for (const it of items) {
      const card = document.createElement('div');
      card.className = 'card';
      const cap = document.createElement('div');
      cap.className = 'cap';
      cap.textContent = it.label;
      const img = document.createElement('img');
      img.style.width = it.maxW + 'px';
      await new Promise((res, rej) => { img.onload = res; img.onerror = rej; img.src = it.src; });
      card.append(cap, img);
      g.append(card);
    }
  }, { title, items });
  const box = await page.locator('body').boundingBox();
  await page.setViewportSize({ width: Math.ceil(box.width), height: Math.ceil(box.height) });
  await page.screenshot({ path: outPath, fullPage: true });
  await page.close();
}

async function openDashboard(browser, opts, errors) {
  const context = await browser.newContext({
    viewport: { width: 1680, height: 960 },
    deviceScaleFactor: 2,
    colorScheme: 'dark',
    ...opts
  });
  await context.addInitScript(() => {
    const trace = window.__companionKeyTrace = [];
    const push = item => { trace.push({ at: performance.now(), ...item }); if (trace.length > 40) trace.shift(); };
    document.addEventListener('keydown', event => {
      if (event.key !== 'Escape') return;
      const item = { event: 'keydown', key: event.key, target: event.target?.id || event.target?.className || event.target?.tagName };
      push(item);
      queueMicrotask(() => push({ event: 'keydown-after', key: event.key, prevented: event.defaultPrevented }));
    }, true);
    for (const kind of ['focusin', 'focusout']) document.addEventListener(kind, event => push({ event: kind, target: event.target?.id || event.target?.className || event.target?.tagName }), true);
    window.addEventListener('message', event => {
      const data = event.data;
      if (data?.wsShell === 'key' || data?.wsShell === 'companion-focus') push({
        event: 'message', origin: event.origin, wsShell: data.wsShell, key: data.key,
        source: event.source === parent ? 'parent' : event.source === top ? 'top' :
          event.source === document.querySelector('.ws-cm-frame')?.contentWindow ? 'brain' : 'other'
      });
    });
    if (self !== top) return;
    const workers = navigator.serviceWorker;
    if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
  });
  const page = await context.newPage();
  // startPageFixture runs without a tracker store.
  await page.route('**/tracker/stores', route => route.fulfill({ json: { stores: [], rev: 0 } }));
  // This fixture seeds the unread view through the production event below;
  // its synthetic Brain has no registered daemon session to mark read.
  await page.route('**/api/companion/brain/read', route => route.fulfill({
    json: { epoch: 'body-click-fixture', seq: 0, replyId: 'fixture-brain', unread: 0 }
  }));
  page.on('pageerror', e => errors.page.push(e.message));
  page.on('console', msg => {
    if (msg.type() === 'error') errors.console.push(msg.text());
  });
  const knocks = [];
  const knockStatuses = [];
  page.on('request', req => {
    if (req.method() !== 'POST' || new URL(req.url()).pathname !== KNOCK_PATH) return;
    let body = null;
    try { body = req.postDataJSON(); } catch (_) { body = null; }
    knocks.push(body || {});
  });
  page.on('response', res => {
    if (new URL(res.url()).pathname === KNOCK_PATH) knockStatuses.push(res.status());
  });
  await page.goto(base + '/s/alpha01');
  await page.frameLocator('.sframe.on').locator('#grid').waitFor();
  // Every aria-expanded flip on the body / narrow entry, to catch a double
  // toggle. A record's new value is the next same-target record's oldValue
  // (the live attribute only for the last), so same-value writes never count.
  await page.evaluate(() => {
    window.__flips = [];
    new MutationObserver(records => {
      records.forEach((r, i) => {
        const next = records.slice(i + 1).find(o => o.target === r.target);
        const now = next ? next.oldValue : r.target.getAttribute('aria-expanded');
        if (r.oldValue !== now) window.__flips.push((r.target.id || r.target.className) + '=' + now);
      });
    }).observe(document.body, { subtree: true, attributes: true, attributeFilter: ['aria-expanded'], attributeOldValue: true });
  });
  return { context, page, knocks, knockStatuses };
}

async function applyPack(page, packId, vrm = true) {
  await page.evaluate(id => {
    document.dispatchEvent(new CustomEvent('ws-companion-config', {
      detail: { enabled: true, director: 'rules', pack: id, preset: '' }
    }));
  }, packId);
  await page.waitForFunction(({ id, vrm }) => {
    const st = window.WsCompanion?.debugStage?.();
    if (!st || st.pack !== id) return false;
    return vrm ? st.renderer === 'vrm' && st.vrm?.loaded && st.vrm.framesRendered >= 6 : st.renderer !== 'vrm';
  }, { id: packId, vrm }, { timeout: 60000 });
  await page.waitForTimeout(280);
}

// Park the pointer over the main page, clear of the rail and the companion.
const park = page => page.mouse.move(1200, 120);

const messengerDiagnostics = page => page.evaluate(() => {
    const describe = el => el ? { tag: el.tagName, id: el.id, cls: typeof el.className === 'string' ? el.className : '', src: el.getAttribute?.('src') } : null;
    const readFrame = frame => {
      try {
        const doc = frame.contentDocument;
        return { frame: describe(frame), href: doc?.location.href, ready: doc?.readyState,
          active: describe(doc?.activeElement), trace: frame.contentWindow?.__companionKeyTrace,
          nested: Array.from(doc?.querySelectorAll('iframe') || []).filter(f => f === doc.activeElement).map(f => ({ frame: describe(f), active: describe(f.contentDocument?.activeElement) })) };
      } catch (error) { return { frame: describe(frame), error: String(error) }; }
    };
    const messenger = window.WsCompanionMessenger, state = messenger?.getState?.();
    return { active: describe(document.activeElement), open: messenger?.isOpen?.(), pinned: messenger?.isPinned?.(),
      state: state && { open: state.open, pinned: state.pinned, brainMode: state.brainMode, brainInfo: state.brainInfo },
      trace: window.__companionKeyTrace, frames: Array.from(document.querySelectorAll('iframe.ws-cm-frame, iframe.sframe.on')).map(readFrame) };
  }).catch(error => ({ error: String(error) }));

const messengerOpen = page => page.evaluate(() => !!window.WsCompanionMessenger?.isOpen?.());
const waitMessenger = (page, open, label) => page.waitForFunction(want => {
  if (!!window.WsCompanionMessenger?.isOpen?.() !== want) return false;
  const panel = document.querySelector('.ws-cm-popup');
  return want ? !!panel && !panel.classList.contains('is-closed') : !panel || panel.classList.contains('is-closed');
}, open, { timeout: 6000 }).catch(async err => {
  const diagnostics = await messengerDiagnostics(page);
  throw new Error(`${label}: messenger never ${open ? 'opened' : 'closed'} (${err.message}); diagnostics=${JSON.stringify(diagnostics)}`);
});

// The silhouette's upper torso, clear of the projected laptop hit-zone, in
// viewport coordinates; the same box hitTestVrmPoint tests.
async function bodyTarget(page) {
  return page.evaluate(() => {
    const st = window.WsCompanion.debugStage();
    const b = st && st.projectedBounds;
    if (!st || !b || !(b.width > 0) || !(b.height > 0)) return null;
    const left = Number.isFinite(b.viewportX) ? b.viewportX : st.hitBox.x + b.x;
    const top = Number.isFinite(b.viewportY) ? b.viewportY : st.hitBox.y + b.y;
    const lapEl = document.querySelector('.ws-companion-laptop-hit');
    const lap = lapEl && !lapEl.hidden ? lapEl.getBoundingClientRect() : null;
    const x = Math.round(left + b.width * 0.5);
    let y = Math.round(top + b.height * 0.3);
    if (lap && lap.width > 0 && y >= lap.top - 6) y = Math.round(Math.max(top + 8, lap.top - 14));
    return {
      x, y,
      bounds: { left, top, right: left + b.width, bottom: top + b.height },
      slot: { ...st.hitBox },
      inSlot: x >= st.hitBox.x && x <= st.hitBox.x + st.hitBox.width && y >= st.hitBox.y && y <= st.hitBox.y + st.hitBox.height
    };
  });
}

// Scrolls #rlist until a row lies in the companion slot outside the
// silhouette's box, and returns a point on that row's body (clear of its drag
// grip and hover actions) that the hovered page still resolves to the row.
async function findRowBesideSilhouette(page) {
  let probe = { found: [] };
  for (const frac of [0.35, 0.3, 0.42, 0.5, 0.25]) {
    await page.evaluate(f => {
      const l = document.getElementById('rlist');
      l.scrollTop = Math.floor((l.scrollHeight - l.clientHeight) * f);
    }, frac);
    await park(page);
    await page.waitForTimeout(220);
    probe = await page.evaluate(() => {
      const st = window.WsCompanion.debugStage();
      const b = st.projectedBounds;
      const slot = st.hitBox;
      const left = Number.isFinite(b.viewportX) ? b.viewportX : slot.x + b.x;
      const top = Number.isFinite(b.viewportY) ? b.viewportY : slot.y + b.y;
      const right = left + b.width, bottom = top + b.height;
      const found = [];
      for (const row of document.querySelectorAll('#rlist > section.rws .rs')) {
        if (row.classList.contains('cur')) continue;
        const r = row.getBoundingClientRect();
        const y0 = Math.max(r.top + 3, slot.y + 3), y1 = Math.min(r.bottom - 3, slot.y + slot.height - 3);
        if (r.height <= 0 || y1 < y0) continue;
        // One y level with the silhouette, one in the slot above its head.
        const ys = [];
        if (Math.min(y1, bottom) >= Math.max(y0, top)) ys.push(Math.round((Math.max(y0, top) + Math.min(y1, bottom)) / 2));
        if (Math.min(y1, top - 5) >= y0) ys.push(Math.round((y0 + Math.min(y1, top - 5)) / 2));
        // The row's leading edge is its drag grip and its trailing edge
        // reveals hover actions: probe the row's body between them.
        const xMax = Math.min(r.left + r.width * 0.6, slot.x + slot.width - 2);
        for (const y of ys) {
          for (let x = Math.ceil(Math.max(r.left + 28, slot.x + 2)); x <= xMax; x += 3) {
            if (x >= left - 4 && x <= right + 4 && y >= top - 4 && y <= bottom + 4) continue;
            const el = document.elementFromPoint(x, y);
            if (!el || !row.contains(el)) continue;
            found.push({ x, y, rid: row.dataset.rid, beside: y >= top && y <= bottom });
            break;
          }
        }
      }
      // Points level with the silhouette (beside it) first, then above its head.
      found.sort((a, b) => Number(b.beside) - Number(a.beside));
      return { found, bounds: { left, top, right, bottom }, slot };
    });
    for (const cand of probe.found) {
      await page.mouse.move(cand.x, cand.y);
      await page.waitForTimeout(120);
      const ok = await page.evaluate(({ x, y, rid }) => {
        const el = document.elementFromPoint(x, y);
        const row = document.querySelector(`#rlist .rs[data-rid="${rid}"]`);
        return !!(el && row && row.contains(el) && !el.closest('.drgrip, button, input, textarea'));
      }, cand);
      if (ok) return { ...probe, pick: cand };
    }
  }
  return { ...probe, pick: null };
}

const stage = page => page.evaluate(() => window.WsCompanion.debugStage());
const flips = page => page.evaluate(() => window.__flips.splice(0));

// The body's hover pill (its ::after renders data-tip) and the label it
// mirrors; the body has no native title, so no browser tooltip doubles it.
const pillState = page => page.evaluate(() => {
  const ch = document.querySelector('.ws-companion-character');
  const after = getComputedStyle(ch, '::after');
  const hb = ch.getBoundingClientRect();
  const st = window.WsCompanion.debugStage();
  const b = st.projectedBounds;
  const tipX = parseFloat(ch.style.getPropertyValue('--companion-tip-x'));
  const tipY = parseFloat(ch.style.getPropertyValue('--companion-tip-y'));
  return {
    tip: ch.dataset.tip || '', label: ch.getAttribute('aria-label') || '', expanded: ch.getAttribute('aria-expanded'),
    hasTitle: ch.hasAttribute('title'), content: after.content, opacity: Number(after.opacity),
    // The anchor in viewport terms against the head's top center.
    anchor: { x: hb.left + tipX, y: hb.top + tipY },
    head: b ? { x: (Number.isFinite(b.viewportX) ? b.viewportX : st.hitBox.x + b.x) + b.width / 2, y: Number.isFinite(b.viewportY) ? b.viewportY : st.hitBox.y + b.y } : null
  };
});

// The anchor is taken on hover entry and on toggle; a knock reaction then
// moves the head, so an after-click check allows that drift.
function assertPill(p, text, label, tol = 3) {
  assert.equal(p.hasTitle, false, `${label}: the body carries no native title tooltip: ${JSON.stringify(p)}`);
  assert.equal(p.tip, text, `${label}: hover pill text: ${JSON.stringify(p)}`);
  assert.equal(p.label, text, `${label}: aria-label mirrors the pill: ${JSON.stringify(p)}`);
  assert.equal(p.expanded, text.includes('Close') || text.includes('닫기') ? 'true' : 'false', `${label}: aria-expanded matches the label`);
  assert.ok(p.content && p.content !== 'none' && p.content !== 'normal', `${label}: the pill renders: ${JSON.stringify(p)}`);
  assert.equal(p.opacity, 1, `${label}: the pill shows at once over the silhouette: ${JSON.stringify(p)}`);
  assert.ok(p.head && Math.abs(p.anchor.x - p.head.x) <= tol && Math.abs(p.anchor.y - p.head.y) <= tol,
    `${label}: the pill anchors at the head's top center: ${JSON.stringify(p)}`);
}

async function setUnread(page, seq, n) {
  await page.evaluate(({ seq, n }) => {
    document.dispatchEvent(new CustomEvent('ws-companion-brain-unread', {
      detail: { epoch: 'body-click-fixture', seq, replyId: 'fixture-brain', unread: n }
    }));
  }, { seq, n });
}

async function narrowEntryState(page) {
  return page.evaluate(() => {
    const btn = document.getElementById('companion-narrow-entry');
    const badge = btn && btn.querySelector('.ws-companion-unread');
    const r = btn ? btn.getBoundingClientRect() : null;
    return {
      display: btn ? getComputedStyle(btn).display : 'missing',
      rect: r ? { left: r.left, top: r.top, width: r.width, height: r.height } : null,
      expanded: btn ? btn.getAttribute('aria-expanded') : null,
      badge: badge && !badge.hidden ? badge.textContent : '',
      dock: document.querySelector('.ws-companion')?.dataset.dock || '',
      chatBtn: !!document.getElementById('companion-chat-btn') || !!document.querySelector('.ws-companion-chat-btn')
    };
  });
}

// The narrow entry is shown, carries the unread badge, and toggles the
// messenger without knocking; Escape returns focus to it.
let unreadSeq = 1e9;
async function checkNarrowEntry(ctx, label, panels) {
  const { page, knocks } = ctx;
  // Opening the messenger reads the inbox, so each state re-seeds unread.
  await setUnread(page, ++unreadSeq, 3);
  await page.waitForTimeout(120);
  const st = await narrowEntryState(page);
  assert.notEqual(st.dock, 'rail-slot', `${label}: no VRM may be docked: ${JSON.stringify(st)}`);
  assert.equal(st.display, 'grid', `${label}: narrow entry must show: ${JSON.stringify(st)}`);
  assert.ok(st.rect && st.rect.width >= 32 && st.rect.height >= 32, `${label}: narrow entry must be laid out: ${JSON.stringify(st)}`);
  assert.equal(st.chatBtn, false, `${label}: #companion-chat-btn must stay deleted`);
  assert.equal(st.badge, '3', `${label}: unread badge must ride the narrow entry: ${JSON.stringify(st)}`);
  const n = knocks.length;
  await flips(page);
  await page.click('#companion-narrow-entry');
  await waitMessenger(page, true, `${label} entry click`);
  assert.equal((await narrowEntryState(page)).expanded, 'true', `${label}: entry aria-expanded`);
  if (panels) {
    await page.waitForTimeout(420);
    panels.push({ label, buf: await page.screenshot(), maxW: 640 });
  }
  await page.click('#companion-narrow-entry');
  await waitMessenger(page, false, `${label} entry second click`);
  await page.click('#companion-narrow-entry');
  await waitMessenger(page, true, `${label} entry reopen`);
  await page.waitForFunction(() => {
    const state = window.WsCompanionMessenger?.getState?.();
    if (!state?.brainMode) return true;
    const frame = document.querySelector('iframe.ws-cm-frame');
    const doc = frame?.contentDocument;
    return doc?.readyState === 'complete';
  }, null, { timeout: 6000 }).catch(async error => {
    console.log('Escape focus readiness', await messengerDiagnostics(page));
    throw error;
  });
  await page.keyboard.press('Escape');
  await waitMessenger(page, false, `${label} Escape`);
  const focus = await page.evaluate(() => document.activeElement?.id || '');
  assert.equal(focus, 'companion-narrow-entry', `${label}: Escape must refocus the narrow entry; ${JSON.stringify(await messengerDiagnostics(page))}`);
  const f = (await flips(page)).filter(s => s.startsWith('companion-narrow-entry='));
  assert.deepEqual(f, ['companion-narrow-entry=true', 'companion-narrow-entry=false', 'companion-narrow-entry=true', 'companion-narrow-entry=false'],
    `${label}: each entry activation flips exactly once`);
  assert.equal(knocks.length, n, `${label}: the narrow entry never knocks`);
}

(async () => {
  const browser = await chromium.launch({
    headless: true,
    args: ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--ignore-gpu-blocklist']
  });
  const errors = { page: [], console: [] };
  const report = {};
  try {
    const ctx = await openDashboard(browser, {}, errors);
    const { page, knocks } = ctx;

    for (const [label, packId] of [['VRM 1.0', vrm1ID], ['VRM 0.x', vrm0ID]]) {
      await applyPack(page, packId);
      await park(page);
      await page.evaluate(() => {
        const unreg = document.querySelector('#rail details.rws-unreg');
        if (unreg) unreg.open = false;
        document.getElementById('rlist').scrollTop = 0;
      });
      await page.waitForTimeout(200);

      // --- Rest: no chat button; the body is the trigger. ---
      const rest = await page.evaluate(() => {
        const ch = document.querySelector('.ws-companion-character');
        return {
          chatBtn: !!document.getElementById('companion-chat-btn') || !!document.querySelector('.ws-companion-chat-btn'),
          dockKids: Array.from(document.querySelector('.ws-companion-dock').children).map(el => el.className),
          ariaControls: ch.getAttribute('aria-controls'),
          expanded: ch.getAttribute('aria-expanded'),
          entryDisplay: getComputedStyle(document.getElementById('companion-narrow-entry')).display,
          bodyHit: document.querySelector('.ws-companion').dataset.bodyHit || ''
        };
      });
      assert.equal(rest.chatBtn, false, `${label}: #companion-chat-btn must be deleted`);
      assert.deepEqual(rest.dockKids, ['ws-companion-gear', 'ws-companion-gear ws-companion-remote'],
        `${label}: dock holds only the corner gear and remote toggle; unread lives beside the laptop`);
      const restPill = await pillState(page);
      assert.equal(restPill.tip, 'Open messenger', `${label}: the closed body offers to open the messenger`);
      assert.equal(restPill.opacity, 0, `${label}: no pill while the pointer is off the silhouette`);
      assert.equal(rest.ariaControls, 'companion-messenger', `${label}: body aria-controls`);
      assert.equal(rest.expanded, 'false', `${label}: body starts collapsed`);
      assert.equal(rest.entryDisplay, 'none', `${label}: docked wide rail hides the narrow entry`);
      assert.notEqual(rest.bodyHit, '1', `${label}: parked pointer leaves the silhouette pass-through`);

      const pt = await bodyTarget(page);
      assert.ok(pt && pt.inSlot, `${label}: silhouette target inside the slot: ${JSON.stringify(pt)}`);
      await page.mouse.move(pt.x, pt.y);
      await page.waitForFunction(() => window.WsCompanion.debugStage().bodyHit === true, null, { timeout: 3000 });
      const hover = await page.evaluate(({ x, y }) => {
        const el = document.elementFromPoint(x, y);
        return { onBody: !!el?.closest?.('.ws-companion-character'), cursor: el ? getComputedStyle(el).cursor : '' };
      }, pt);
      assert.equal(hover.onBody, true, `${label}: hovering the silhouette hands the body the pointer`);
      assert.equal(hover.cursor, 'pointer', `${label}: silhouette cursor`);
      assertPill(await pillState(page), 'Open messenger', `${label} hover (closed)`);

      // --- First click: knock + open. ---
      await flips(page);
      let n = knocks.length;
      await page.mouse.click(pt.x, pt.y);
      await until(() => knocks.length >= n + 1, `${label} first knock POST`);
      await waitMessenger(page, true, `${label} first body click`);
      const first = knocks[n];
      assert.equal(first.kind, 'knock_startle', `${label}: first knock while awake`);
      const openState = await page.evaluate(() => ({
        expanded: document.querySelector('.ws-companion-character').getAttribute('aria-expanded'),
        rings: document.querySelectorAll('.ws-companion-knock-fx > *').length
      }));
      assert.equal(openState.expanded, 'true', `${label}: body aria-expanded after open`);
      assert.ok(openState.rings > 0, `${label}: the knock spawns its FX`);
      assertPill(await pillState(page), 'Close messenger', `${label} hover (open)`, 40);
      // Shot while the pointer still rests on the body, so the open-state pill shows.
      if (shots && label === 'VRM 1.0') {
        await page.waitForTimeout(160);
        fs.mkdirSync(shots, { recursive: true });
        await page.screenshot({ path: path.join(shots, '01-docked-body-click-open.png') });
      }
      // A press inside the open messenger (outside the stage) closes the quick
      // menu but must leave the messenger and the body's aria-expanded alone.
      await page.locator('.ws-cm-popup').dispatchEvent('pointerdown', { bubbles: true, button: 0 });
      await page.waitForTimeout(80);
      assert.equal(await messengerOpen(page), true, `${label}: a press inside the messenger keeps it open`);
      assert.equal(await page.evaluate(() => document.querySelector('.ws-companion-character').getAttribute('aria-expanded')), 'true',
        `${label}: a press inside the messenger keeps the body's aria-expanded`);

      // --- Second click: knock + close, no double toggle. ---
      await page.waitForTimeout(450);
      n = knocks.length;
      await page.mouse.click(pt.x, pt.y);
      await until(() => knocks.length >= n + 1, `${label} second knock POST`);
      await waitMessenger(page, false, `${label} second body click`);
      await page.waitForTimeout(350);
      assert.equal(await messengerOpen(page), false, `${label}: messenger stays closed`);
      assert.equal(knocks.length, n + 1, `${label}: one knock per click`);
      const bodyFlips = (await flips(page)).filter(s => s.includes('ws-companion-character'));
      assert.deepEqual(bodyFlips.map(s => s.split('=').pop()), ['true', 'false'], `${label}: open then close, no double toggle: ${bodyFlips}`);

      // --- Three rapid clicks: annoyed_tap. The co-lead counts knocks on its
      // frame-stepped sim clock, which lags wall time under swiftshader, so
      // the earlier clicks may still be in its 4s window. Any three rapid
      // knocks still escalate exactly once, since the counter resets on it.
      await page.waitForTimeout(450);
      n = knocks.length;
      for (let i = 0; i < 3; i++) {
        await page.mouse.click(pt.x, pt.y);
        await page.waitForTimeout(110);
      }
      await until(() => knocks.length >= n + 3, `${label} rapid knock POSTs`);
      const burst = knocks.slice(n, n + 3);
      const annoyed = burst.filter(k => k.kind === 'annoyed_tap');
      assert.equal(annoyed.length, 1, `${label}: three rapid taps escalate to annoyed_tap once: ${JSON.stringify(burst)}`);
      assert.equal(annoyed[0].count, 3, `${label}: annoyed_tap fires on the third tap in the window: ${JSON.stringify(burst)}`);
      assert.ok(burst.every(k => k.kind === 'annoyed_tap' || k.kind === 'knock_startle'), `${label}: the rest are knock_startle: ${JSON.stringify(burst)}`);
      await waitMessenger(page, true, `${label} odd toggles leave it open`);
      const burstFlips = (await flips(page)).filter(s => s.includes('ws-companion-character')).map(s => s.split('=').pop());
      assert.deepEqual(burstFlips, ['true', 'false', 'true'], `${label}: three clicks toggle three times`);
      await page.evaluate(() => window.WsCompanion.closeMessenger());
      await waitMessenger(page, false, `${label} close after burst`);

      // --- A click on the empty slot beside the silhouette activates the row. ---
      const probe = await findRowBesideSilhouette(page);
      assert.ok(probe.pick,`${label}: a row must lie in the empty slot beside the silhouette: ${JSON.stringify(probe)}`);
      assert.equal((await stage(page)).bodyHit, false, `${label}: the empty slot stays pass-through`);
      n = knocks.length;
      await page.mouse.click(probe.pick.x, probe.pick.y);
      await page.waitForFunction(rid => document.querySelector('#rlist .rs.cur')?.dataset.rid === rid, probe.pick.rid, { timeout: 5000 })
        .catch(() => { throw new Error(`${label}: clicking beside the silhouette must activate row ${probe.pick.rid}: ${JSON.stringify(probe)}`); });
      await page.waitForTimeout(250);
      assert.equal(knocks.length, n, `${label}: a row click beside the silhouette never knocks`);
      assert.equal(await messengerOpen(page), false, `${label}: a row click beside the silhouette never opens the messenger`);
      report[label] = { knocks: knocks.length, burst: burst.map(k => k.kind + '/' + k.count), rowBeside: probe.pick };
      await page.evaluate(() => { document.getElementById('rlist').scrollTop = 0; });
      await park(page);
    }
    assert.ok(ctx.knockStatuses.length > 0 && ctx.knockStatuses.every(s => s === 200), `knock POSTs answer 200: ${ctx.knockStatuses}`);

    // --- The gear holds the dock's bottom-left corner; the unread pop rides
    // beside/above the laptop and also mirrors onto the narrow entry. ---
    const gearCorner = () => page.evaluate(() => {
      const g = document.querySelector('.ws-companion-dock .ws-companion-gear:not(.ws-companion-remote)').getBoundingClientRect();
      const slot = document.getElementById('rail-companion-slot').getBoundingClientRect();
      return { left: g.left - slot.left, bottom: slot.bottom - g.bottom, width: g.width };
    });
    const gearAtRest = await gearCorner();
    await setUnread(page, 1e9, 3);
    await page.waitForTimeout(150);
    const gearBox = await page.locator('.ws-companion-dock .ws-companion-gear:not(.ws-companion-remote)').boundingBox();
    await page.mouse.move(gearBox.x + gearBox.width / 2, gearBox.y + gearBox.height / 2);
    // The reveal is a .15s opacity transition; a busy software-GL frame can
    // outlast a fixed wait, so poll for the settled value.
    await page.waitForFunction(() => Number(getComputedStyle(document.querySelector('.ws-companion-dock .ws-companion-gear:not(.ws-companion-remote)')).opacity) >= 0.9,
      null, { timeout: 4000 }).catch(() => {});
    const badge = await page.evaluate(() => {
      const el = document.querySelector('.ws-companion-unread-pop');
      const gearEl = document.querySelector('.ws-companion-dock .ws-companion-gear:not(.ws-companion-remote)');
      const gear = gearEl.getBoundingClientRect();
      const slot = document.getElementById('rail-companion-slot').getBoundingClientRect();
      const r = el.getBoundingClientRect();
      const nb = document.querySelector('#companion-narrow-entry .ws-companion-unread');
      const top = document.elementFromPoint((gear.left + gear.right) / 2, gear.bottom - gear.width / 2);
      return {
        under: top ? (top.id || top.className?.baseVal || top.className || top.tagName) : null,
        gearHover: gearEl.matches(':hover'),
        hidden: el.hidden, text: el.querySelector('.ws-companion-unread-pop-num').textContent, side: el.dataset.side,
        laptop: (() => { const b = document.querySelector('.ws-companion-laptop-hit').getBoundingClientRect(); return { left: b.left, right: b.right, top: b.top, bottom: b.bottom }; })(),
        rect: { left: r.left, top: r.top, right: r.right, bottom: r.bottom, width: r.width },
        gear: { left: gear.left, right: gear.right, bottom: gear.bottom, opacity: Number(getComputedStyle(gearEl).opacity) },
        slot: { left: slot.left, right: slot.right, bottom: slot.bottom, top: slot.top },
        bodyUnread: document.querySelector('.ws-companion-character').dataset.unread,
        narrowText: nb ? nb.textContent : '', narrowHidden: nb ? nb.hidden : true
      };
    });
    assert.ok(badge.gear.opacity >= 0.9, `the hovered gear is revealed: ${JSON.stringify(badge)}`);
    assert.ok(badge.gear.left - badge.slot.left <= 5 && badge.slot.bottom - badge.gear.bottom <= 5,
      `the gear sits flush in the slot's bottom-left corner: ${JSON.stringify(badge)}`);
    assert.deepEqual(await gearCorner(), gearAtRest, 'an unread count never shifts the gear');
    assert.equal(badge.hidden, false, 'laptop unread pop shows');
    assert.equal(badge.text, '3', 'unread pop count');
    assert.ok(badge.rect.width >= 26, `unread pop laid out: ${JSON.stringify(badge)}`);
    assert.ok(badge.rect.left >= badge.slot.left && badge.rect.right <= badge.slot.right,
      `unread pop stays inside the slot: ${JSON.stringify(badge)}`);
    assert.ok(badge.rect.bottom <= badge.slot.bottom - 29, `unread pop clears the gear band: ${JSON.stringify(badge)}`);
    assert.ok(badge.side === 'right'
      ? badge.rect.left >= badge.laptop.right + 8
      : badge.side === 'top' && badge.rect.bottom <= badge.laptop.top - 5,
      `unread pop sits beside/above the laptop without overlap: ${JSON.stringify(badge)}`);
    assert.equal(badge.bodyUnread, '1', 'body carries data-unread');
    assert.equal(badge.narrowText, '3', 'narrow entry badge mirrors the count');
    assert.equal(badge.narrowHidden, false, 'narrow entry badge is not hidden');
    if (shots) {
      await page.screenshot({
        path: path.join(shots, '02-dock-unread-badge.png'),
        clip: {
          x: Math.max(0, Math.floor(badge.slot.left - 12)),
          y: Math.max(0, Math.floor(badge.slot.top - 12)),
          width: Math.ceil(badge.slot.right - badge.slot.left + 24),
          height: Math.ceil(Math.min(960, badge.slot.bottom + 12) - Math.max(0, badge.slot.top - 12))
        }
      });
    }
    await park(page);

    // --- The narrow entry: <1600px, collapsed rail, full width with no VRM. ---
    const entryPanels = shots ? [] : null;
    await page.setViewportSize({ width: 1400, height: 900 });
    await page.waitForFunction(() => window.WsCompanion.debugStage().dock !== 'rail-slot', null, { timeout: 5000 });
    await page.waitForTimeout(250);
    await checkNarrowEntry(ctx, 'narrow 1400px', entryPanels);

    await page.setViewportSize({ width: 1680, height: 960 });
    await page.waitForFunction(() => {
      const st = window.WsCompanion.debugStage();
      return st.dock === 'rail-slot' && st.vrmRailVisible;
    }, null, { timeout: 8000 });
    assert.equal((await narrowEntryState(page)).display, 'none', 'redocked wide rail hides the entry again');
    // Ctrl+` collapses the wide shell rail (the rail button only shows narrow).
    const toggleRail = async () => {
      await page.evaluate(() => document.activeElement?.blur?.());
      await page.keyboard.press('Control+Backquote');
    };
    await toggleRail();
    await page.waitForFunction(() => document.documentElement.getAttribute('data-rail-collapsed') === 'true' &&
      window.WsCompanion.debugStage().dock !== 'rail-slot', null, { timeout: 5000 });
    await page.waitForTimeout(250);
    await checkNarrowEntry(ctx, 'wide · rail collapsed', entryPanels);
    await toggleRail();
    await page.waitForFunction(() => document.documentElement.getAttribute('data-rail-collapsed') !== 'true' &&
      window.WsCompanion.debugStage().dock === 'rail-slot', null, { timeout: 8000 });

    // Companion on with no model: the empty pack renders nothing to dock.
    await applyPack(page, '', false);
    assert.equal((await stage(page)).renderer, 'none', 'the empty pack docks no VRM');
    await page.waitForTimeout(150);
    await checkNarrowEntry(ctx, 'wide · no VRM (empty pack)', entryPanels);
    if (shots) {
      await composeGrid(browser, path.join(shots, '03-narrow-entry-states.png'),
        '(1826)=a narrow entry: messenger opened from the entry (unread 3) at <1600px, with the rail collapsed, and wide with no VRM',
        entryPanels);
    }
    await ctx.context.close();

    // --- Touch: a tap on the silhouette with no prior hover still toggles. ---
    const touch = await openDashboard(browser, { hasTouch: true, deviceScaleFactor: 1 }, errors);
    await applyPack(touch.page, vrm1ID);
    const tpt = await bodyTarget(touch.page);
    assert.ok(tpt && tpt.inSlot, `touch: silhouette target: ${JSON.stringify(tpt)}`);
    let n = touch.knocks.length;
    await touch.page.touchscreen.tap(tpt.x, tpt.y);
    await until(() => touch.knocks.length >= n + 1, 'touch knock POST');
    await waitMessenger(touch.page, true, 'touch tap');
    await touch.page.waitForTimeout(500);
    n = touch.knocks.length;
    await touch.page.touchscreen.tap(tpt.x, tpt.y);
    await until(() => touch.knocks.length >= n + 1, 'touch second knock POST');
    await waitMessenger(touch.page, false, 'touch second tap');
    await touch.page.waitForTimeout(300);
    assert.equal(touch.knocks.length, n + 1, 'touch: one knock per tap');
    await touch.context.close();

    // --- ko: the hover pill reads 메신저 열기 while closed, 메신저 닫기 while open. ---
    const ko = await openDashboard(browser, { locale: 'ko-KR' }, errors);
    await applyPack(ko.page, vrm1ID);
    await park(ko.page);
    await ko.page.evaluate(() => { document.getElementById('rlist').scrollTop = 0; });
    await ko.page.waitForTimeout(200);
    const kpt = await bodyTarget(ko.page);
    assert.ok(kpt && kpt.inSlot, `ko: silhouette target: ${JSON.stringify(kpt)}`);
    const pillPanels = [];
    const pillShot = async caption => {
      if (!shots) return;
      const slot = (await stage(ko.page)).hitBox;
      const y = Math.max(0, Math.floor(slot.y - 56));
      pillPanels.push({ label: caption, maxW: 420, buf: await ko.page.screenshot({
        clip: { x: 0, y, width: Math.ceil(slot.x + slot.width + 140), height: Math.ceil(Math.min(960, slot.y + slot.height + 8) - y) }
      }) });
    };
    await ko.page.mouse.move(kpt.x, kpt.y);
    await ko.page.waitForFunction(() => window.WsCompanion.debugStage().bodyHit === true, null, { timeout: 3000 });
    await ko.page.waitForTimeout(120);
    assertPill(await pillState(ko.page), '메신저 열기', 'ko hover (closed)');
    await pillShot('closed · hover → 메신저 열기');
    n = ko.knocks.length;
    await ko.page.mouse.click(kpt.x, kpt.y);
    await until(() => ko.knocks.length >= n + 1, 'ko knock POST');
    await waitMessenger(ko.page, true, 'ko body click');
    await ko.page.waitForTimeout(500);
    assertPill(await pillState(ko.page), '메신저 닫기', 'ko hover (open)', 40);
    await pillShot('open · hover → 메신저 닫기');
    await park(ko.page);
    await ko.page.waitForFunction(() => window.WsCompanion.debugStage().bodyHit === false, null, { timeout: 3000 });
    assert.equal((await pillState(ko.page)).opacity, 0, 'ko: the pill leaves with the pointer');
    if (shots) {
      await composeGrid(browser, path.join(shots, '04-body-hover-pill-ko.png'),
        '(1826)=a body hover pill (ko): the docked body names its toggle', pillPanels);
    }
    // Explicit doze exercises the localized wake cue with the real rig.
    await ko.page.waitForFunction(() => document.querySelector('.ws-companion')?.dataset.stateMachine === 'active', null, { timeout: 10000 });
    await ko.page.evaluate(() => {
      const sm = window.WsCompanion.stateMachine;
      sm.reportSignal('lead:state_change', { phase: 'idle', inactive: false });
      sm.reportSignal('ui:idle', { idleMs: 210000 });
    });
    await ko.page.waitForFunction(() => window.WsCompanion.debugStage()?.vrm?.expression === 'idle_doze', null, { timeout: 10000 });
    n = ko.knocks.length;
    const wakeWord = await ko.page.evaluate(() => {
      document.querySelector('.ws-companion-character').click();
      return document.querySelector('.ws-knock-word.is-wake')?.textContent;
    });
    await until(() => ko.knocks.length >= n + 1, 'sleepy knock POST');
    assert.equal(ko.knocks[n].kind, 'wakeup_jolt', 'a sleeping rig wakes on knock');
    assert.equal(wakeWord, '화들짝!', 'the wake ripple uses the localized cue');
    await waitMessenger(ko.page, false, 'sleepy knock closes messenger');
    await ko.context.close();

    assert.deepEqual(errors.page, [], `unexpected page errors: ${errors.page}`);
    assert.deepEqual(errors.console, [], `unexpected console errors: ${errors.console}`);
    console.log('companion body-click browser: ok ' + JSON.stringify(report));
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exit(1);
});
