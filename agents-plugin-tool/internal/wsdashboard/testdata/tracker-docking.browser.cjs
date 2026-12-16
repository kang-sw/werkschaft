'use strict';

const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const base = process.argv[2], captures = process.env.WS_DOCKING_CAPTURES;
const stores = [{ id: 'north', label: 'Field notes' }, { id: 'south', label: 'Studio' }];
const now = '2026-12-16T12:00:00Z';

function projection(store, rev) {
  const items = {}, itemOrder = [], assignments = [];
  for (let i = 0; i < 36; i++) {
    const id = 'i' + i, a = 'a' + i;
    itemOrder.push(id);
    assignments.push(a);
    const item = { id, alias: id, kind: 'task', title: store.label + ' task ' + i + ' v' + rev,
      author: 'me', ts: now, lastActivity: now, status: 'todo', assignments: [a], priority: 0,
      mentions: [], cc: [], pending: [], thread: [], children: [], backrefs: [], chain: [id], depth: 0,
      labels: [], priorityLevel: 0, priorityName: 'Normal', concurrent: 0, project: '', due: null,
      rollup: { total: 0, counts: {}, blocked: [] }, requests: [], refs: [] };
    const assignment = { id: a, item: id, by: 'me', to: 'me', sender: 'me', state: 'live', status: 'todo',
      ts: now, lastUpdate: now, completion: 'assignee', chain: [] };
    items[id] = { detailVersion: String(rev), data: { item, assignments: { [a]: assignment },
      time: { recentlyClosed: false, recentAssignments: {} } } };
  }
  const key = 'mention-' + rev;
  const feed = rev > 1 ? [{ key, item: 'i0', kind: 'mention', ts: now, by: 'me', snippet: 'Review' }] : [];
  return { cursor: String(rev), reset: true, feed, items, globals: {
    store: { name: store.id, label: store.label }, itemOrder, now, sync: { online: true, unpushed: [], wikiWarnings: [] },
    viewer: { member: 'me', stream: 'me.pc', isMember: true, admin: true, reach: {}, followers: [] },
    members: { me: { id: 'me', name: 'Me', admin: true, leads: [], keys: [], revoked: [], profile: { given: 'Me' } } },
    priority: { names: ['Normal'], default: 0 }, attachments: { max_bytes: 1000000 },
    labels: [], orgs: [], clones: {}, admins: ['me'], rolesProblems: [], heads: {}, stats: { events: 0, commits: 0, flagged: 0, concurrent: 0 },
    my: { badge: feed.map(x => x.key), assignments, given: [], team: [], created: [], received: { pending: [], answered: [], sent: [] },
      today: { work: assignments.slice(0, -1), pending: [], confirms: [] }, requests: { incoming: [], outgoing: [] },
      related: { cc: [], mentioned: [], closed: [] }, ccNotices: [] },
  } };
}

// Observe the real subscription and renderer callbacks at registration, before
// the first registry response can mount the view. Keep every original receiver.
function instrument() {
  if (window.probe) return;
  const p = window.probe = { counts: { installed: 0, subscribed: 0, mounted: 0, shown: 0, hidden: 0,
    resumed: 0, released: 0, peak: 0, unmounted: 0 } };
  const c = p.counts;
  // Count only the width and row-detail producers. The core's root IO
  // intentionally remains armed off screen so it can detect re-entry.
  p.observers = new Map();
  for (const [Ctor, selector] of [[ResizeObserver, '#tksheet,#tkpage'], [IntersectionObserver, '#card-items .irow']]) {
    const proto = Ctor.prototype;
    for (const method of ['observe', 'unobserve', 'disconnect']) {
      const fn = proto[method];
      proto[method] = function (...args) {
        const result = fn.apply(this, args);
        if (method === 'observe' && args[0].matches(selector)) {
          if (!p.observers.has(this)) p.observers.set(this, new Set());
          p.observers.get(this).add(args[0]);
        } else if (method === 'unobserve') p.observers.get(this)?.delete(args[0]);
        if (method === 'disconnect' || !p.observers.get(this)?.size) p.observers.delete(this);
        return result;
      };
    }
  }
  p.geometry = 0;
  for (const key of ['getBoundingClientRect', 'clientWidth', 'clientHeight', 'scrollHeight', 'scrollWidth', 'scrollTop',
    'offsetHeight', 'offsetWidth']) {
    const proto = key.startsWith('offset') ? HTMLElement.prototype : Element.prototype;
    const desc = Object.getOwnPropertyDescriptor(proto, key), field = desc.get ? 'get' : 'value';
    const fn = desc[field];
    desc[field] = function (...args) {
      if (p.renderer?.root.contains(this)) p.geometry++;
      return fn.apply(this, args);
    };
    Object.defineProperty(proto, key, desc);
  }
  // Keep the socket for replaying messages queued just before suspension.
  p.streams = [];
  window.WebSocket = new Proxy(WebSocket, {
    construct(target, args) {
      const socket = new target(...args);
      if (/^\/support\/(north|south)\/events$/.test(new URL(args[0]).pathname)) p.streams.push(socket);
      return socket;
    },
  });
  const mount = WsTracker.mount;
  WsTracker.mount = function (adapter, options) {
    const subscribe = adapter.onChange, render = options.onRender, dispatch = adapter.dispatch;
    adapter.dispatch = function (store, events, done) {
      p.lastEvent = events[0];
      return dispatch.call(this, store, events, result => {
        done(result);
        p.lastWrite = result.results?.[0];
        if (p.afterWrite) p.afterWrite(result);
      });
    };
    adapter.onChange = function (fn) { c.subscribed++; return subscribe.call(this, fn); };
    options.onRender = function (u) { p.unread = u; return render.call(this, u); };
    p.api = mount.call(this, adapter, options);
    return p.api;
  };
  const install = window.installTrackerDocking;
  window.installTrackerDocking = function (cards, renderer) {
    c.installed++;
    p.renderer = renderer;
    for (const name of ['attach', 'shown', 'hidden', 'resume', 'unmount']) {
      const fn = renderer[name];
      renderer[name] = function (...args) {
        const result = fn.apply(this, args);
        if (name === 'attach' && args[1]) c.mounted++;
        if (name === 'unmount') c.unmounted++;
        if (name === 'shown' || name === 'hidden') c[name]++;
        if (name !== 'resume') return result;
        c.resumed++;
        c.peak = Math.max(c.peak, c.resumed - c.released);
        return () => { c.released++; result(); };
      };
    }
    return install.call(this, cards, renderer);
  };
}

async function mockTracker(page) {
  const state = { rev: 1, available: stores, details: 0, writes: [], verdicts: {} };
  for (const { id } of stores) {
    await page.route('**/support/stores/' + id, route => route.fulfill({ json: {
      conversation: { id: 'support-' + id, backend: 'alpha', page: '/support/' + id },
    } }));
  }
  await page.routeWebSocket(/\/support\/(north|south)\/events\?/, socket => {
    // Each new stream starts with overlapping history, never live UI commands.
    socket.send(JSON.stringify({ event: 'region', data: { name: 'entries', html:
      '<div class="centries"><div data-entry="01" style="height:1400px">Conversation history</div></div>' } }));
  });
  await page.addInitScript(() => {
    const send = WebSocket.prototype.send;
    WebSocket.prototype.send = function (...args) {
      if (/^\/s\/[^/]+\/events$/.test(new URL(this.url).pathname)) window.sessionStream = this;
      return send.apply(this, args);
    };
  });
  await page.route(/\/tracker\/stores(?:[/?]|$)/, async route => {
    const req = route.request(), url = new URL(req.url());
    const [, , , name, op] = url.pathname.split('/');
    const { rev, available } = state;
    if (!name) {
      await req.frame().evaluate(instrument);
      return route.fulfill({ json: { rev, stores: available, support: true } });
    }
    if (op === 'delta' && url.searchParams.get('since') === String(rev)) return route.fulfill({ status: 304 });
    if (op === 'summary' || op === 'delta') return route.fulfill({ json: projection(stores.find(s => s.id === name), rev) });
    if (op === 'dispatch') {
      const { events } = req.postDataJSON();
      state.writes.push({ name, events });
      if (state.hold) await state.hold;
      const ids = events.map(({ type }) => {
        const id = 'ev' + Object.keys(state.verdicts).length;
        state.verdicts[id] = { id, alias: id, type, status: 'applied' };
        return id;
      });
      return route.fulfill({ json: { ids } });
    }
    if (op === 'view') return route.fulfill({ json: { view: { events: Object.values(state.verdicts) } } });
    if (op === 'wiki') {
      const commit = 'c1';
      if (url.pathname.endsWith('/pages')) return route.fulfill({ json: { pages: ['guide.html'], commit } });
      if (!url.pathname.endsWith('/page')) return route.fulfill({ json: { wikis: [{ name: 'docs', tip: commit }] } });
      const content = "<body><script>document.body.dataset.ready = 'yes'</script>";
      const html = '<iframe title="docs/guide.html" sandbox="allow-scripts allow-popups allow-popups-to-escape-sandbox" srcdoc="' +
        content.replaceAll('<', '&lt;').replaceAll('>', '&gt;') + '"></iframe>';
      return route.fulfill({ json: { kind: 'html', path: 'guide.html', content, commit, html } });
    }
    if (op === 'detail') {
      state.details++;
      const items = {};
      for (const id of url.searchParams.getAll('id')) {
        const body = 'Review notes for ' + id;
        items[id] = { detailVersion: String(rev), data: { body, bodyRev: ['v1'], attachments: [], comments: {},
          events: [], html: { items: { [id]: '<p>' + body + '</p>' }, comments: {} } } };
      }
      return route.fulfill({ json: { items } });
    }
    return route.fulfill({ json: {} });
  });
  return state;
}

async function exercise(browser, theme) {
  const context = await browser.newContext({ viewport: { width: 2560, height: 960 }, locale: 'en-US',
    colorScheme: theme, reducedMotion: 'reduce' });
  try {
    return await exerciseTheme(context, theme);
  } finally {
    await context.close();
  }
}

async function exerciseTheme(context, theme) {
  applyDefaultTimeouts(context);
  await context.addCookies([{ name: 'ws_dashboard_theme', value: theme, url: base }]);
  const page = await context.newPage(), errors = [];
  page.on('pageerror', e => { console.error(e); errors.push(e.message); });
  page.on('console', e => {
    if (e.type() === 'error' && /DockLifecycle|Global docking|Activity lease/.test(e.text())) errors.push(e.text());
  });
  const state = await mockTracker(page);
  await page.goto(base + '/s/livesession', { waitUntil: 'domcontentloaded' });
  const frame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
  const loc = selector => frame.locator(selector);
  await frame.waitForFunction(() => window.WsCards?.bound() && WsCards.gallery() && !window.wsDashboardBooting &&
    typeof window.wsCanSwapSession === 'function' && window.__tracker?.vs()?.items.i0);
  assert.equal(await loc('html').getAttribute('data-theme'), theme);
  await frame.evaluate(() => WsCards.open('scratchpad', { title: 'Session notes', text: '' }).pin(true));
  const sheet = loc('#tksheet'), zones = sheet.locator('.tk-zones'), store = sheet.locator('#tk-store-switch');
  const dock = sheet.locator('[data-act="tk-dock"]'), float = sheet.locator('[data-act="tk-float"]');
  const list = sheet.locator('#card-items > .cbody'), editor = sheet.locator('#cbox');
  const back = sheet.locator('.tk-back[data-act="win-close"]');
  async function capture(name, target = sheet) {
    if (!captures) return;
    await page.mouse.move(1, 1);
    await target.screenshot({ path: path.join(captures, theme + '-' + name + '.png') });
  }

  const flush = () => frame.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))));
  async function catalog(id, name = 'north') {
    const rows = await frame.evaluate(async () => {
      const res = await fetch('/api/gallery/global-panels', { cache: 'no-store' });
      if (!res.ok) throw new Error('catalog ' + res.status);
      return (await res.json()).panels.map(({ id, kind, data }) => ({ id, kind, data }));
    });
    assert.deepEqual(rows, id ? [{ id, kind: 'tracker', data: { store_id: name } }] : []);
  }

  const original = await frame.evaluateHandle(() => ({
    controller: __tracker.ui.docking, renderer: probe.renderer, root: probe.renderer.root, win: document.getElementById('tkwin'),
  }));
  async function active(host, name = 'north') {
    await frame.waitForFunction(([host, name]) => {
      const u = __tracker.ui;
      return u.host === host && u.store === name && u.active && u.width &&
        document.querySelector('#tk-store-switch')?.value === name &&
        document.querySelector('#tksheet .tk-zones')?.dataset.layout === (u.width < 1000 ? 'narrow' : u.width >= 1600 ? 'd' : 'a');
    }, [host, name]);
    await flush();
    const global = host === 'global';
    const id = await frame.evaluate(() => WsCards.activeGlobal());
    assert.equal(!!id, global);
    await catalog(id, name);
    assert.ok(await original.evaluate(({ controller, renderer, root, win }, global) =>
      controller === __tracker.ui.docking && renderer === probe.renderer && renderer.root === root &&
      root === document.querySelector('#tksheet') && root.querySelector('#tkwin') === win &&
      !!root.closest(global ? '#bgal .gal-global-page[data-active]' : '#tkdrawer.open #tkclip'), global));
    assert.equal(await sheet.count(), 1);
    assert.ok(await store.isVisible() && await (global ? float : dock).isVisible());
    const c = await frame.evaluate(() => probe.counts);
    assert.deepEqual([c.installed, c.subscribed, c.mounted - c.unmounted, c.resumed - c.released, c.peak], [1, 1, 1, 1, 1]);
    return id;
  }

  const viewport = await frame.evaluate(() => innerWidth);
  assert.ok(viewport >= 1600);
  async function width(px) {
    await sheet.evaluate((s, px) => {
      const column = WsCards.gallery().getBoundingClientRect().width;
      localStorage.setItem('ws.dashboard.bgal.w', String(Math.round(px + column - s.getBoundingClientRect().width)));
      WsCards.relayout({ syncPrefs: true });
    }, px);
    await frame.waitForFunction(px => Math.round(__tracker.ui.width) === px, px);
    assert.deepEqual(await sheet.evaluate(s => [innerWidth, s.clientWidth, s.scrollWidth]), [viewport, px, px]);
    assert.equal(await zones.getAttribute('data-layout'), 'narrow');
    const detail = await sheet.evaluate(s => s.classList.contains('tk-detail'));
    assert.equal(await zones.locator('.tk-col').count(), detail ? 0 : 1);
  }

  const work = sheet.locator('.tch[data-set="work"]:not(.tclr)');
  const row = list.locator('.irow[data-item="i6"]');
  const draft = '\nDraft for north';
  const tab = name => sheet.locator('.ptab[data-tab="' + name + '"]');
  async function checkList() {
    assert.equal(await work.getAttribute('aria-pressed'), 'true');
    assert.equal(await sheet.locator('.ptab[aria-selected=true]').getAttribute('data-tab'), 'items');
    assert.equal(await list.locator('.irow').count(), 35);
    assert.deepEqual(await anchor(), saved);
  }
  async function checkDraft() {
    await editor.waitFor();
    assert.deepEqual(await editor.evaluate(e => [e.value, e === document.activeElement, e.selectionStart,
      e.selectionEnd, e.selectionDirection, __tracker.ui.item]), [draft, true, 2, 8, 'backward', 'i6']);
  }
  // Activate a real session pane without an outside pointer event completing
  // an open Tracker menu first.
  async function hideCard() {
    assert.ok(await frame.evaluate(() => WsCards.activate(WsCards.docked()[0])));
    await frame.waitForFunction(() => !__tracker.ui.active);
    await flush();
  }
  async function revealCard(panel) {
    await frame.evaluate(id => WsCards.showGlobal(id), panel);
    assert.equal(await active('global'), panel);
  }
  async function streams(total, live) {
    await frame.waitForFunction(([total, live]) => probe.streams.length >= total &&
      probe.streams.filter(s => s.readyState === WebSocket.CLOSED).length >= total - live &&
      probe.streams.filter(s => s.readyState === WebSocket.OPEN).length >= live, [total, live]);
    assert.equal(await frame.evaluate(() => probe.streams.length), total);
  }
  // Follow the actual backing field even after its chat leaves the document.
  async function watchEditor() {
    return sheet.locator('.supcomp textarea').evaluateHandle(field => {
      const input = field.wsInput, wsc = field.wsc, calls = [];
      if (!window.WsCapsules || !wsc || input?.wsc !== wsc || !wsc.editor.isConnected) {
        throw new Error('expected a live capsule editor');
      }
      for (const [owner, method] of [[input, 'destroy'], [wsc, 'detach']]) {
        const fn = owner[method];
        owner[method] = function (...args) { calls.push(method); return fn.apply(this, args); };
      }
      return { field, editor: wsc.editor, calls };
    });
  }
  async function disposed(handle) {
    assert.deepEqual(await handle.evaluate(({ field, editor, calls }) => [
      field.isConnected, editor.isConnected, !!field.wsInput, !!field.wsc, calls,
    ]), [false, false, false, false, ['destroy', 'detach']]);
  }
  async function supportChat() {
    console.log(theme, 'support stream');
    const log = sheet.locator('.suplog'), draft = 'Unsent support request';
    const history = log.locator('[data-entry="01"]');
    async function focusFrom(stream, item) {
      await frame.evaluate(([stream, item]) => {
        const html = '<div class="centries"><div data-entry="01"></div>' +
          '<div data-entry="02-' + item + '" class="uiline" data-ui-op="focus" data-ui-arg="' + item + '"></div></div>';
        probe.streams[stream].onmessage(new MessageEvent('message', {
          data: JSON.stringify({ event: 'region', data: { name: 'entries', html } }),
        }));
      }, [stream, item]);
      await flush();
    }
    async function restored() {
      await frame.waitForFunction(() => document.querySelector('.suplog')?.scrollTop === 120);
      assert.equal(await sheet.locator('.supcomp textarea').inputValue(), draft);
      assert.equal(await log.locator('[data-entry="02-i1"]').count(), 0);
    }
    await tab('chat').click();
    await history.waitFor();
    await streams(1, 1);
    const original = await watchEditor();
    await sheet.locator('.supcomp .wsc-editor').fill(draft);
    await flush();
    await log.evaluate(el => { el.scrollTop = 120; });
    await flush();
    await restored();
    // A live UI command opens a detail. The same transport must no longer
    // act on messages queued when the detail replaced the chat.
    await focusFrom(0, 'i0');
    await editor.waitFor();
    await streams(1, 0);
    await focusFrom(0, 'i1');
    assert.equal(await frame.evaluate(() => __tracker.ui.item), 'i0');
    assert.equal(await zones.locator('.tk-col').count(), 0);
    await back.click();
    await streams(2, 1);
    await restored();
    await dock.click();
    const panel = await active('global');
    await tab('chat').click();
    await history.waitFor();
    await restored();
    const total = await frame.evaluate(() => probe.streams.length);
    await streams(total, 1);
    await hideCard();
    await streams(total, 0);
    await focusFrom(total - 1, 'i1');
    assert.equal(await frame.evaluate(() => __tracker.ui.active), false);
    await revealCard(panel);
    await streams(total + 1, 1);
    await focusFrom(total - 1, 'i1');
    await restored();
    await tab('items').click();
    await streams(total + 1, 0);
    console.log(theme, 'support streams closed', total + 1);
    return original;
  }
  console.log(theme, 'open drawer and dock');
  await loc('#tkh-north').click();
  await active('drawer');
  assert.equal(await zones.getAttribute('data-layout'), 'd');
  await capture('drawer-controls', sheet.locator('#tkbody > .tk-title'));
  await work.click();
  const northEditor = await supportChat();
  await width(350);
  await flush();
  await list.evaluate(el => { el.scrollTop = 112; });
  await flush();
  const anchor = () => list.evaluate(el => {
    const rect = el.getBoundingClientRect();
    const row = document.elementFromPoint(rect.left + rect.width / 2, rect.top + 2).closest('[data-rk]');
    return [row.dataset.rk, Math.round(row.getBoundingClientRect().top - rect.top)];
  });
  const saved = await anchor();
  assert.equal(await list.evaluate(el => el.scrollTop), 112);
  for (const px of [350, 540, 640]) {
    console.log(theme, 'list/detail', px);
    if (px !== 350) await width(px);
    await flush();
    await capture('list-' + px);
    await checkList();
    await row.press('Enter');
    await editor.waitFor();
    if (px === 350) {
      await editor.fill(draft);
      await editor.evaluate(el => el.setSelectionRange(2, 8, 'backward'));
    }
    await checkDraft();
    assert.ok(await loc('#tksheet.tk-detail > #tkwin .iwin[role=region]').isVisible());
    assert.equal(await zones.isVisible(), false);
    assert.equal(await zones.locator('.tk-col').count(), 0);
    for (const control of [back, store, float]) await control.click({ trial: true });
    await capture('detail-' + px);
    await capture('controls-' + px, sheet.locator('#tkbody > .tk-title'));
    const [client, scroll] = await loc('#tkwinbody').evaluate(el => [el.clientWidth, el.scrollWidth]);
    if (scroll > client) errors.push(theme + ' detail ' + client + 'px has scrollWidth ' + scroll);
    await back.click();
    assert.equal(await zones.locator('.tk-col').count(), 1);
    await checkList();
  }
  await row.press('Enter');
  await checkDraft();
  console.log(theme, 'IME and transfers');
  await editor.dispatchEvent('compositionstart');
  assert.equal(await frame.evaluate(() => __tracker.ui.docking.float('north')), false);
  await editor.dispatchEvent('compositionend');
  await checkDraft();
  for (const method of ['float', 'dock']) {
    assert.ok(await frame.evaluate(method => __tracker.ui.docking[method]('north'), method));
    await active(method === 'float' ? 'drawer' : 'global');
    await checkDraft();
  }
  await float.click();
  await active('drawer');
  await checkDraft();
  await dock.click();
  const id = await active('global');
  await checkDraft();
  await width(540);
  console.log(theme, 'store switch');
  await store.selectOption('south');
  assert.equal(await active('global', 'south'), id);
  assert.equal(await work.getAttribute('aria-pressed'), 'false');
  await row.press('Enter');
  await editor.fill('Independent south draft');
  await back.click();
  await sheet.locator('.ptab[data-tab="org"]').click();
  await store.selectOption('north');
  assert.equal(await active('global'), id);
  await checkDraft();

  // The swap acknowledgement follows the deferred remount hooks. Simply
  // reading the new rid can observe the old gallery during a warm switch.
  for (const rid of ['livepeer', 'livesession']) {
    console.log(theme, 'warm swap', rid);
    const before = await frame.evaluate(() => probe.counts.released);
    const reply = await page.evaluate(rid => new Promise(resolve => {
      const target = document.querySelector('iframe.sframe.on').contentWindow;
      function onSwap({ source, origin, data }) {
        if (source !== target || origin !== location.origin || data?.wsShell !== 'swapped' || data.rid !== rid) return;
        window.removeEventListener('message', onSwap);
        resolve(data);
      }
      window.addEventListener('message', onSwap);
      target.postMessage({ wsShell: 'swap', rid, path: '/s/' + rid, hash: '', anchor: '' }, location.origin);
    }), rid);
    assert.equal(reply.ok, true, reply.reason);
    await frame.waitForFunction(rid => WsSessionState().rid === rid && WsCards.bound() && !WsCards.gallery().inert, rid);
    assert.equal(await active('global'), id);
    assert.equal(await frame.evaluate(() => probe.counts.released), before + 1);
    await checkDraft();
  }

  const plus = loc('#bgal .gal-plus');
  const target = name => plus.locator('button[data-launch]').filter({ hasText: name });
  async function pick(name) {
    console.log(theme, 'picker', name);
    await loc('#bgal .gal-dot.empty').click();
    await loc('#bgal .gal-plus[data-active]').waitFor();
    const global = plus.locator('.gl-target-btn[data-target="global"]:enabled');
    await global.press('Enter');
    await target(name).press('Enter');
    return active('global', name);
  }
  assert.equal(await pick('south'), id);
  assert.equal(await sheet.locator('.ptab[aria-selected=true]').getAttribute('data-tab'), 'org');
  await sheet.locator('.ptab[data-tab="items"]').click();
  await row.press('Enter');
  await editor.waitFor();
  assert.equal(await editor.inputValue(), 'Independent south draft');
  assert.equal(await pick('north'), id);
  await checkDraft();
  await back.click();
  await checkList();
  await loc('#tkh-north').click();
  assert.equal(await active('global'), id);

  async function nudge() {
    await frame.waitForFunction(() => window.sessionStream?.readyState === WebSocket.OPEN);
    await frame.evaluate(rev => sessionStream.dispatchEvent(new MessageEvent('message', {
      data: JSON.stringify({ event: 'tracker', data: { rev } }),
    })), ++state.rev);
  }
  async function resources() {
    return frame.evaluate(() => {
      const { owners } = wsActivityLease.snapshot();
      const t = owners.tracker, w = owners['tracker-view'], c = probe.counts;
      return { active: t.activeLeases + w.activeLeases, listeners: t.listeners, observers: t.observers + probe.observers.size,
        recurring: t.raf + t.timers + w.raf + w.timers, producers: c.resumed - c.released,
        dock: Object.keys(owners).filter(k => k.startsWith('global-dock:')).length };
    });
  }
  const idle = { active: 0, listeners: 0, observers: 0, recurring: 0, producers: 0, dock: 0 };
  const visible = { active: 2, listeners: 1, observers: 2, recurring: 0, producers: 1, dock: 1 };
  const documentHidden = hidden => frame.evaluate(hidden => {
    // Top-level focus corrects stale hidden bits in embedded dashboards.
    for (const doc of [top.document, document]) {
      if (hidden) Object.defineProperties(doc, {
        hidden: { configurable: true, value: true }, visibilityState: { configurable: true, value: 'hidden' },
        hasFocus: { configurable: true, value: () => false },
      });
      else { delete doc.hidden; delete doc.visibilityState; delete doc.hasFocus; }
      doc.dispatchEvent(new Event('visibilitychange'));
    }
  }, hidden);
  const offscreen = hidden => sheet.evaluate((s, hidden) => { s.style.transform = hidden ? 'translateX(300vw)' : ''; }, hidden);
  const switchCard = hidden => loc(hidden ? '#bgal .gal-dot.page' : '#bgal .gal-dot.global').first().click();

  // Warm swaps publish the scheduler globals again. Instrument only once
  // after the last swap, then verify the counters against a visible scroll.
  await frame.evaluate(() => {
    const p = probe;
    p.jobs = p.geometry = p.header = 0;
    for (const method of ['wsReadPhase', 'wsWritePhase']) {
      const fn = window[method];
      window[method] = function (job, options) {
        // The visible handle row measures itself and rechecks the header
        // when the first unread badge changes its width (tracker-render.js).
        if (options?.owner === 'tracker' && options.key === 'measure') p.header++;
        else if (options?.owner === 'tracker-view' || options?.owner === 'tracker') p.jobs++;
        return fn.apply(this, arguments);
      };
    }
  });
  await list.dispatchEvent('scroll');
  await flush();
  assert.ok(await frame.evaluate(() => probe.jobs > 0 && probe.geometry > 0));
  assert.ok(state.details > 0);
  for (const toggle of [switchCard, offscreen, documentHidden]) {
    console.log(theme, 'suspend', toggle.name);
    assert.deepEqual(await resources(), visible);
    const before = await frame.evaluate(() => probe.counts.resumed);
    await toggle(true);
    await frame.waitForFunction(() => !__tracker.ui.active);
    await flush();
    assert.deepEqual(await resources(), { ...idle, dock: 1 });
    const details = state.details;
    await frame.evaluate(() => {
      probe.jobs = probe.geometry = probe.header = 0;
      document.querySelector('#card-items > .cbody').dispatchEvent(new Event('scroll'));
      window.dispatchEvent(new Event('resize'));
    });
    await nudge();
    // A fresh unread notification is the barrier proving the semantic
    // subscriber processed this specific revision while paint was suspended.
    await frame.waitForFunction(rev => probe.unread.entries.some(x => x.key === 'mention-' + rev), state.rev);
    await flush();
    const { header, ...sample } = await frame.evaluate(() => ({ geometry: probe.geometry, jobs: probe.jobs, header: probe.header }));
    console.log(theme, toggle.name, sample, 'header', header, 'details', state.details - details, 'semantic', state.rev);
    assert.deepEqual(sample, { geometry: 0, jobs: 0 });
    assert.ok(header <= (toggle === switchCard ? 4 : 0));
    assert.equal(await loc('#tkh-north .tk-badge').textContent(), '1');
    assert.equal(state.details, details);
    assert.deepEqual(await resources(), { ...idle, dock: 1 });
    if (toggle === switchCard) {
      const title = 'Field notes task 0 v' + state.rev;
      const [seen] = await Promise.all([
        page.waitForRequest(req => req.method() === 'POST' && req.url().endsWith('/tracker/stores/north/seen') &&
          req.postDataJSON().read?.length),
        loc('.wstoast.notice').filter({ hasText: title }).click(),
      ]);
      assert.deepEqual(seen.postDataJSON().read, ['mention-' + state.rev]);
      assert.equal(await active('global'), id);
      assert.equal(await loc('#tksheet.tk-detail #iw-title').textContent(), title);
      await back.click();
    } else await toggle(false);
    assert.equal(await active('global'), id);
    await frame.waitForFunction(rev => document.querySelector('.irow[data-item=i0] .title')?.textContent.endsWith('v' + rev), state.rev);
    assert.deepEqual(await resources(), visible);
    // Replay the same scroll with the listener reattached, proving both
    // counters observe the renderer on the active side of the boundary.
    await list.dispatchEvent('scroll');
    await flush();
    assert.ok(await frame.evaluate(() => probe.jobs > 0 && probe.geometry > 0));
    assert.equal(await frame.evaluate(() => probe.counts.resumed), before + 1);
    await checkList();
  }

  console.log(theme, 'withdraw and restore');
  assert.equal(await frame.evaluate(() => probe.counts.mounted), 1);
  assert.deepEqual(await northEditor.evaluate(({ calls }) => calls), []);
  state.available = stores.slice(1);
  await nudge();
  const placeholder = loc('#bgal .gal-global-page[data-active] .gal-global-unavail');
  await placeholder.waitFor();
  assert.equal(await placeholder.getAttribute('data-reason'), 'unavailable');
  assert.equal(await target('north').count(), 0);
  await disposed(northEditor);
  await northEditor.dispose();
  await catalog(id);
  assert.deepEqual(await resources(), idle);
  state.available = stores;
  await nudge();
  assert.equal(await active('global'), id);
  assert.equal(await target('north').count(), 1);
  await row.press('Enter');
  await checkDraft();
  await back.click();

  console.log(theme, 'page route');
  await sheet.locator('.tk-title a[href="#/north"]').click();
  const full = loc('#tkpage');
  await full.locator('.tk-zones').waitFor();
  const pageWidth = await full.evaluate(el => el.clientWidth);
  assert.ok(pageWidth >= 1000);
  assert.equal(await full.locator('.tk-zones').getAttribute('data-layout'), pageWidth >= 1600 ? 'd' : 'a');
  assert.equal(await store.count(), 0);
  await full.locator('.irow[data-item="i6"]').press('Enter');
  await loc('body > #tkwin .iwin[role=dialog][aria-modal=true] #cbox').waitFor();
  assert.equal(await loc('#cbox').inputValue(), draft);
  await page.keyboard.press('Escape');
  await full.locator('[data-act="page-back"]').click();
  assert.equal(await active('global'), id);
  await checkList();

  async function lateComment() {
    console.log(theme, 'late comment acknowledgement');
    await row.press('Enter');
    await checkDraft();
    let release;
    state.hold = new Promise(resolve => { release = resolve; });
    try {
      const [request] = await Promise.all([
        page.waitForRequest(r => r.url().endsWith('/tracker/stores/north/dispatch')),
        sheet.locator('#tkcsend').click(),
      ]);
      const [event] = request.postDataJSON().events;
      assert.deepEqual([event.type, event.payload.item, event.payload.body], ['comment.add', 'i6', draft.trim()]);
      await store.selectOption('south');
      assert.equal(await active('global', 'south'), id);
      assert.equal(await editor.inputValue(), 'Independent south draft');
      await sheet.locator('[data-act=store-menu]').click();
      await loc('[data-act=m-s-label]').click();
      const label = loc('#tkdlg form[data-kind=relabel] input[name=label]');
      await label.fill('Studio in progress');
      const field = await label.elementHandle();
      release();
      await loc('.wstoast.info').filter({ hasText: 'comment.add' }).waitFor();
      await flush();
      assert.deepEqual(await field.evaluate(el => [el.closest('dialog')?.open, el === document.activeElement, el.value]),
        [true, true, 'Studio in progress']);
      await label.press('Escape');
      await loc('#tkdlg').waitFor({ state: 'hidden' });
      assert.equal(await editor.inputValue(), 'Independent south draft');
      assert.equal(state.writes.length, 1);
    } finally {
      release();
      state.hold = null;
    }
    await store.selectOption('north');
    assert.equal(await active('global'), id);
    assert.equal(await editor.inputValue(), '');
    await back.click();
  }

  async function returnedComment() {
    console.log(theme, 'late comment after returning to north');
    await row.press('Enter');
    await editor.fill('Submit once');
    const before = state.writes.length;
    let release;
    state.hold = new Promise(resolve => { release = resolve; });
    try {
      await Promise.all([
        page.waitForRequest(r => r.url().endsWith('/tracker/stores/north/dispatch')),
        sheet.locator('#tkcsend').click(),
      ]);
      await store.selectOption('south');
      assert.equal(await active('global', 'south'), id);
      await store.selectOption('north');
      assert.equal(await active('global'), id);
      assert.equal(await editor.inputValue(), 'Submit once');
      await editor.focus();
      // Type during the same callback, before even one queued frame can run.
      await editor.evaluate(box => {
        probe.afterWrite = result => {
          delete probe.afterWrite;
          probe.ack = [result.results[0].status, box.isConnected, document.activeElement === box, box.value, __tracker.ui.comment];
          box.dispatchEvent(new CompositionEvent('compositionstart', { bubbles: true }));
          box.setRangeText('다음 댓글', 0, 0, 'end');
          box.dispatchEvent(new InputEvent('input', { bubbles: true, isComposing: true }));
          probe.api.refresh();
          box.dispatchEvent(new CompositionEvent('compositionend', { bubbles: true }));
        };
      });
      release();
      await frame.waitForFunction(() => probe.ack);
      assert.deepEqual(await frame.evaluate(() => probe.ack), ['applied', true, true, '', '']);
      await flush();
      await frame.evaluate(() => probe.api.refresh());
      assert.equal(await editor.inputValue(), '다음 댓글');
      await store.selectOption('south');
      assert.equal(await active('global', 'south'), id);
      assert.equal(await editor.inputValue(), 'Independent south draft');
      await store.selectOption('north');
      assert.equal(await active('global'), id);
      assert.equal(await editor.inputValue(), '다음 댓글');
      assert.equal(state.writes.length, before + 1);
      await back.click();
    } finally {
      release();
      state.hold = null;
    }
  }

  async function retargetSouth() {
    await frame.evaluate(async id => {
      const response = await fetch('/api/gallery/global-panels', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ action: 'update', id, data: { store_id: 'south' } }),
      });
      if (!response.ok) throw new Error('catalog update ' + response.status);
    }, id);
    await frame.waitForFunction(() => __tracker.ui.dockStore === 'south');
    await flush();
  }

  async function lateDue() {
    console.log(theme, 'Due Back across catalog retarget');
    const before = state.writes.length;
    const date = loc('#tkrd');
    const submitted = async due => {
      const event = await frame.evaluate(() => probe.lastEvent);
      assert.deepEqual([event.type, event.payload], ['item.edit', { item: 'i6', due }]);
    };
    await row.dispatchEvent('contextmenu', { clientX: 200, clientY: 100 });
    const due = loc('#tkmenu [data-act=due]'), apply = loc('#tkmenu [data-act=m-back]');
    assert.ok(await due.isVisible());
    await due.dispatchEvent('click');
    assert.ok(await apply.isVisible());
    await date.fill('2027-01-02');
    assert.equal(await date.inputValue(), '2027-01-02');
    let release;
    state.hold = new Promise(resolve => { release = resolve; });
    try {
      await apply.dispatchEvent('click');
      await submitted('2027-01-02');
      console.log(theme, 'Due submitted, switching catalog');
      await retargetSouth();
      assert.equal(await active('global', 'south'), id);
      assert.equal(await loc('#tkmenu').isVisible(), false);
      release();
      await frame.waitForFunction(id => probe.lastWrite?.id === id, 'ev' + before);
      assert.equal(await frame.evaluate(() => probe.lastWrite.status), 'applied');
      console.log(theme, 'Due applied while south active');
    } finally {
      release();
      state.hold = null;
    }
    await store.selectOption('north');
    assert.equal(await active('global'), id);
    assert.equal(await loc('#tkmenu').isVisible(), false);
    await row.focus();
    const emptyDue = row.locator('.rpe[data-act=due]');
    assert.ok(await emptyDue.isVisible());
    await emptyDue.click();
    await date.fill('2027-01-03');
    await date.press('Enter');
    await submitted('2027-01-03');
    await frame.waitForFunction(id => probe.lastWrite?.id === id, 'ev' + (before + 1));
    assert.equal(await frame.evaluate(() => probe.lastWrite.status), 'applied');
    await loc('#tkmenu').waitFor({ state: 'hidden' });
    assert.deepEqual(state.writes.slice(before).map(({ name, events }) => [name, events.length, events[0].type, events[0].payload]), [
      ['north', 1, 'item.edit', { item: 'i6', due: '2027-01-02' }],
      ['north', 1, 'item.edit', { item: 'i6', due: '2027-01-03' }],
    ]);
  }

  async function settingsOwner(org) {
    const type = org ? 'roles.org_set' : 'roles.set_priority_levels';
    console.log(theme, 'catalog change during', type);
    await tab('org').click();
    await sheet.locator(org ? '[data-act=org-edit]' : '[data-act=sprio]').click();
    const dialog = loc(org ? '#tkorged' : '#tkdlg');
    if (org) await dialog.locator('[data-act=oe-org-new]').click();
    const input = dialog.locator(org ? '#tk-oe-rn' : 'form[data-kind=sprio] input[name=pname0]');
    const save = dialog.locator(org ? '[data-act=oe-save]' : 'button[type=submit]');
    const value = org ? 'Field team' : 'Field priority';
    await input.fill(value);
    const field = await input.elementHandle();
    // Another window updates persistence. Only the catalog stream can
    // select south here, while the modal still belongs to north.
    await retargetSouth();
    assert.deepEqual(await field.evaluate(el => [__tracker.ui.store, __tracker.vs().store.name,
      el.isConnected && el.closest('dialog').open, el.value]), ['north', 'north', true, value]);
    const before = state.writes.length;
    if (org) await input.press('Enter'); // commit the rename to the staged org
    else {
      state.available = stores.slice(1);
      await nudge();
      await loc('#tkh-north').waitFor({ state: 'detached' });
      await save.click();
      await loc('.wstoast.info').filter({ hasText: 'north' }).waitFor();
      assert.equal(await input.inputValue(), value);
      assert.equal(state.writes.length, before);
      state.available = stores;
      await nudge();
      await frame.waitForFunction(() => document.querySelector('#tkh-north .hl')?.textContent === 'Field notes');
    }
    await save.click();
    await dialog.waitFor({ state: 'hidden' });
    assert.equal(await active('global', 'south'), id);
    assert.equal(state.writes.length, before + 1);
    const { name, events } = state.writes[before];
    assert.deepEqual([name, events.length, events[0].type], ['north', 1, type]);
    assert.equal(org ? events[0].payload.name : events[0].payload.names[0], value);
    await store.selectOption('north');
    assert.equal(await active('global'), id);
  }

  async function suspendMenu(action, selector, value) {
    console.log(theme, 'park menu', action);
    const before = state.writes.length;
    await row.locator('[data-act=' + action + ']').click();
    const input = loc(selector);
    await input.fill(value);
    await hideCard();
    assert.equal(await loc('#tkmenu').isVisible(), false);
    await revealCard(id);
    assert.equal(await input.inputValue(), value);
    assert.equal(state.writes.length, before);
    if (action === 'due') await input.fill('');
    await input.press('Escape');
    await loc('#tkmenu').waitFor({ state: 'hidden' });
  }

  console.log(theme, 'inactive item and notification summary');
  await hideCard();
  assert.ok(await frame.evaluate(() => WsTracker.openItem('north', 'i0')));
  await editor.waitFor();
  assert.equal(await loc('#tksheet.tk-detail #iw-title').textContent(), 'Field notes task 0 v' + state.rev);
  await hideCard();
  await frame.evaluate(() => probe.api.openNotify('north'));
  await sheet.locator('#card-notify').waitFor();
  assert.equal(await sheet.evaluate(s => s.classList.contains('tk-detail')), false);
  await tab('items').click();

  await suspendMenu('mstatus', '#tkmnote', 'Keep this note');
  await suspendMenu('due', '#tkrd', '2027-01-02');
  await lateComment();
  await returnedComment();
  await lateDue();
  await settingsOwner(false);
  await settingsOwner(true);

  async function wikiClose() {
    console.log(theme, 'wide Wiki to narrow Items');
    await tab('items').click();
    await float.click();
    await active('drawer');
    await sheet.locator('[data-act=wk-mode][data-mode=wiki]').click();
    const running = frame.frameLocator('#tkframe iframe').locator('body[data-ready=yes]');
    await running.waitFor({ state: 'attached' });
    await dock.click();
    const panel = await active('global');
    await width(540);
    await tab('items').click();
    await row.waitFor();
    assert.equal(await loc('#tkframe iframe, .wk-fslot').count(), 0);
    await tab('wiki').click();
    await running.waitFor({ state: 'attached' });
    const script = await (await loc('#tkframe iframe').elementHandle()).contentFrame();
    await hideCard();
    assert.ok(script.isDetached());
    assert.equal(await loc('#tkframe iframe').count(), 0);
    await revealCard(panel);
    await running.waitFor({ state: 'attached' });
    await sheet.locator('[data-act=wk-edit]').click();
    const body = sheet.locator('#wk-ebody');
    await body.fill('Keep this edit');
    const original = await body.elementHandle();
    const before = await frame.evaluate(() => probe.counts.unmounted);
    async function decide(approve) {
      await frame.evaluate(id => { probe.removing = WsCards.removeGlobalPanel(id); }, panel);
      await loc('.ws-confirm ' + (approve ? '.danger' : 'button:not(.danger)')).click();
      assert.equal(await frame.evaluate(() => probe.removing), approve);
    }
    await decide(false);
    assert.equal(await active('global'), panel);
    assert.deepEqual(await original.evaluate(el => [el.isConnected, el.value]), [true, 'Keep this edit']);
    await body.fill('More changes');
    await decide(true);
    assert.equal(await frame.evaluate(() => probe.counts.unmounted), before + 1);
  }
  async function removed() {
    await flush();
    await catalog(null);
    assert.deepEqual(await resources(), idle);
    assert.equal(await loc('#bgal .gal-global-page').count(), 0);
    assert.equal(await loc('#tkclip > #tksheet').count(), 1);
    assert.equal(await loc('#tkbody > *, #tkwinbody > *, #tkframe > *, #tkmpop > *, .supchat').count(), 0);
  }
  await wikiClose();
  await removed();
  console.log(theme, 'remove and reopen registered south chat');
  let total = await frame.evaluate(() => probe.streams.length);
  await streams(total, 0);
  async function openSouth() {
    const panel = await pick('south');
    if (await back.isVisible()) await back.click();
    await tab('chat').click();
    await sheet.locator('.supslot[data-store="south"] .suplog [data-entry="01"]').waitFor();
    await streams(++total, 1);
    return { panel, handle: await watchEditor() };
  }
  async function closeSouth({ panel, handle }) {
    assert.equal(await frame.evaluate(id => WsCards.removeGlobalPanel(id), panel), true);
    await removed();
    await streams(total, 0);
    await disposed(handle);
  }
  const first = await openSouth();
  await sheet.locator('.supcomp .wsc-editor').fill('Review [south]');
  const capsules = [{ start: 7, end: 14, kind: 'topic', id: 'south', label: 'Studio' }];
  await first.handle.evaluate(({ field }, ranges) => field.wsc.restore(ranges), capsules);
  assert.deepEqual(await first.handle.evaluate(({ field }) => field.wsc.snapshot()), capsules);
  await closeSouth(first);
  const second = await openSouth();
  assert.deepEqual(await second.handle.evaluate(({ field, editor }, old) => [
    field !== old.field, editor !== old.editor, field.value, field.wsc.snapshot(),
  ], first.handle), [true, true, 'Review [south]', capsules]);
  await closeSouth(second);
  await first.handle.dispose();
  await second.handle.dispose();
  console.log(theme, 'support streams closed', total);
  const c = await frame.evaluate(() => probe.counts);
  assert.deepEqual([c.installed, c.subscribed, c.mounted, c.unmounted, c.peak], [1, 1, 4, 4, 1]);
  assert.equal(c.shown, c.resumed);
  assert.equal(c.hidden, c.released);
  assert.equal(c.resumed, c.released);
  console.log(theme, 'final', c, await resources());
  await original.dispose();
  return errors;
}

(async () => {
  const browser = await chromium.launch();
  try {
    const faults = [];
    for (const theme of ['dark', 'light']) faults.push(...await exercise(browser, theme));
    assert.deepEqual(faults, []);
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
