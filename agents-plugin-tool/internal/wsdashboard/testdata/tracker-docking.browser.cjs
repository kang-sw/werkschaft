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
    members: { me: { id: 'me', name: 'Me', leads: [], keys: [], revoked: [], profile: { given: 'Me' } } },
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
  const mount = WsTracker.mount;
  WsTracker.mount = function (adapter, options) {
    const subscribe = adapter.onChange, render = options.onRender;
    adapter.onChange = function (fn) { c.subscribed++; return subscribe.call(this, fn); };
    options.onRender = function (u) { p.unread = u; return render.call(this, u); };
    return mount.call(this, adapter, options);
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
  const state = { rev: 1, available: stores, details: 0 };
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
      return route.fulfill({ json: { rev, stores: available } });
    }
    if (op === 'delta' && url.searchParams.get('since') === String(rev)) return route.fulfill({ status: 304 });
    if (op === 'summary' || op === 'delta') return route.fulfill({ json: projection(stores.find(s => s.id === name), rev) });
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
  const draft = 'Draft for north';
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
  console.log(theme, 'open drawer and dock');
  await loc('#tkh-north').click();
  await active('drawer');
  assert.equal(await zones.getAttribute('data-layout'), 'd');
  await capture('drawer-controls', sheet.locator('#tkbody > .tk-title'));
  await work.click();
  await dock.click();
  await active('global');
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
    for (const control of [back, store, float]) await control.click({ trial: true });
    await capture('detail-' + px);
    await capture('controls-' + px, sheet.locator('#tkbody > .tk-title'));
    const [client, scroll] = await loc('#tkwinbody').evaluate(el => [el.clientWidth, el.scrollWidth]);
    if (scroll > client) errors.push(theme + ' detail ' + client + 'px has scrollWidth ' + scroll);
    await back.click();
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
    await toggle(false);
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
  state.available = stores.slice(1);
  await nudge();
  const placeholder = loc('#bgal .gal-global-page[data-active] .gal-global-unavail');
  await placeholder.waitFor();
  assert.equal(await placeholder.getAttribute('data-reason'), 'unavailable');
  assert.equal(await target('north').count(), 0);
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

  async function remove(panel) {
    assert.equal(await frame.evaluate(id => WsCards.removeGlobalPanel(id), panel), true);
    await flush();
    await catalog(null);
    assert.deepEqual(await resources(), idle);
    assert.equal(await loc('#bgal .gal-global-page').count(), 0);
    assert.equal(await loc('#tkclip > #tksheet').count(), 1);
  }
  await remove(id);
  console.log(theme, 'new card via picker');
  await remove(await pick('south'));
  const c = await frame.evaluate(() => probe.counts);
  assert.deepEqual([c.installed, c.subscribed, c.mounted, c.unmounted, c.peak], [1, 1, 3, 3, 1]);
  assert.equal(c.shown, c.resumed);
  assert.equal(c.hidden, c.released);
  assert.equal(c.resumed, c.released);
  console.log(theme, 'final', c, await resources());
  await original.dispose();
  return errors;
  await context.close();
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
