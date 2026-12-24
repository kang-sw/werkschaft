'use strict';
// Real daemon, shell, session frame, mail archive, event stream and mock mail
// adapter. The control listener acts for the linked session and for the remote
// image host. Everything a person does happens through the page.
const assert = require('node:assert/strict');
const crypto = require('node:crypto');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');

const [scenario, base, cookie, control, cdnPort] = process.argv.slice(2);
const captures = process.env.WS_EXT_CHAT_CAPTURES && path.resolve(process.env.WS_EXT_CHAT_CAPTURES);
assert.ok(!captures || captures.startsWith(path.resolve(os.tmpdir()) + path.sep), 'WS_EXT_CHAT_CAPTURES must be inside the system temporary directory');
const referencePage = path.resolve(__dirname, '../../../../ai-docs/assets/mockups/261221/mail-extension/index.html');
const plugin = 'mock-chat', cdnHost = 'cdn.example';
const sandbox = 'allow-popups allow-popups-to-escape-sandbox';
const policy = "default-src 'none'; style-src 'unsafe-inline'; img-src blob: data:";
// Fixed for every width check: only the host column changes.
const wide = { width: 2560, height: 1000 };
const pass = message => console.log('PASS', message);

// Observes the product from inside each document without changing it: mail API
// calls, delivered events and the 120ms visible-read debounce.
function instrument() {
  const probe = window.__probe = { calls: [], pending: 0, events: [], settles: new Set() };
  const nativeFetch = window.fetch;
  window.fetch = function (input, init) {
    const url = new URL(typeof input === 'string' ? input : input.url || String(input), location.href);
    if (!url.pathname.startsWith('/api/ext/chat/')) return nativeFetch.apply(this, arguments);
    probe.calls.push({ method: (init && init.method) || 'GET', path: decodeURIComponent(url.pathname), body: init && typeof init.body === 'string' ? init.body : '' });
    probe.pending++;
    const reply = nativeFetch.apply(this, arguments), settle = () => { probe.pending--; };
    reply.then(settle, settle);
    return reply;
  };
  const NativeSource = window.EventSource;
  window.EventSource = class extends NativeSource {
    constructor(url, options) { super(url, options); this.chat = new URL(url, location.href).pathname === '/api/ext/chat/events'; }
    addEventListener(type, listener, options) {
      super.addEventListener(type, listener, options);
      if (this.chat) super.addEventListener(type, e => { probe.events.push(type + ' ' + e.data); });
    }
  };
  const nativeSet = window.setTimeout, nativeClear = window.clearTimeout;
  window.setTimeout = function (run, delay, ...args) {
    if (delay !== 120 || typeof run !== 'function') return nativeSet.call(window, run, delay, ...args);
    const id = nativeSet.call(window, () => { probe.settles.delete(id); run(...args); }, delay);
    probe.settles.add(id);
    return id;
  };
  window.clearTimeout = function (id) { probe.settles.delete(id); nativeClear.call(window, id); };
}

const ready = () => !!(window.WsCards?.bound() && WsCards.gallery() && window.WsExtChat && !window.wsDashboardBooting);

async function openTab(browser, theme, viewport, storage = {}) {
  const context = await browser.newContext({ viewport, colorScheme: theme, locale: 'en-US', reducedMotion: 'reduce' });
  applyDefaultTimeouts(context);
  await context.addCookies([
    { name: 'ws_dashboard_localhost', value: cookie, url: base, httpOnly: true, sameSite: 'Strict' },
    { name: 'ws_dashboard_theme', value: theme, url: base },
  ]);
  await context.addInitScript(instrument);
  await context.addInitScript(values => { try { for (const [key, value] of Object.entries(values)) localStorage.setItem(key, value); } catch { /* An opaque frame has no storage. */ } }, storage);
  const page = await context.newPage(), errors = [], remote = [];
  page.on('pageerror', e => errors.push(e.stack || e.message));
  page.on('request', r => { if (new URL(r.url()).hostname === cdnHost) remote.push(r.url()); });
  const tab = { context, page, errors, remote, frame: null };
  await page.goto(base + '/s/livesession', { waitUntil: 'domcontentloaded' });
  await waitUntil('session frame ready', async () => {
    const node = await page.locator('iframe.sframe.on').elementHandle(), frame = node && await node.contentFrame();
    if (!frame || frame.isDetached() || !await frame.evaluate(ready).catch(() => false)) return false;
    tab.frame = frame;
    return true;
  });
  return tab;
}

// Page object of one Mail target in one session frame.
function client(tab, mail) {
  const { page, frame } = tab;
  const root = frame.locator(`.ec-sheet[data-drawer-id="${mail.drawer_id}"]`), $ = selector => root.locator(selector);
  const api = async (url, method = 'GET', body) => {
    const answer = await tab.context.request.fetch(base + url, { method, headers: { Origin: base }, data: body });
    assert.ok(answer.ok(), `${method} ${url}: ${answer.status()} ${await answer.text()}`);
    return answer.status() === 204 ? null : answer.json();
  };
  const scope = { plugin_id: plugin, workspace_id: mail.workspace_ext_id };
  let lastCalls = -1;
  const c = {
    root, $, api, scope, scoped: new URLSearchParams(scope).toString(),
    word: key => frame.evaluate(key => window.wsT(key), 'js.extchat.' + key),
    session: () => frame.evaluate(() => document.documentElement.dataset.rid),
    async ask(name, query = {}) {
      const params = new URLSearchParams();
      for (const [key, value] of Object.entries(query)) for (const one of [value].flat()) params.append(key, one);
      return tab.context.request.post(`${control}/${name}?${params}`);
    },
    async act(name, query) {
      const answer = await c.ask(name, query);
      assert.ok(answer.ok(), `${name}: ${await answer.text()}`);
      return answer.json();
    },
    async pick() {
      await frame.locator('#bgal .gal-dot.empty').click();
      await frame.locator('#bgal .gal-plus[data-active]').waitFor();
      await frame.locator('#bgal .gal-plus .gl-target-btn[data-target="global"]:enabled').press('Enter');
      await frame.locator('#bgal .gal-plus button[data-launch]').filter({ hasText: mail.label }).press('Enter');
      await $('.em-shell[data-bp]').waitFor(); await $('.em-tree-row-group').first().waitFor();
    },
    async float() {
      await frame.locator(`.ec-handle[data-ext-chat-drawer="${mail.drawer_id}"]`).click();
      await frame.locator('#ecdrawer[open] .ec-title').waitFor(); await $('.em-shell[data-bp]').waitFor(); await $('.em-tree-row-group').first().waitFor();
    },
    // Every request answered and every armed visible-read fired, twice in a
    // row across frames, so follow-up work has had its turn as well.
    async idle() {
      let calm = 0;
      await waitUntil('mail client idle', async () => {
        const state = await frame.evaluate(async () => {
          await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
          const { pending, settles, calls } = window.__probe;
          return { pending, settles: settles.size, calls: calls.length };
        });
        calm = state.pending || state.settles || state.calls !== lastCalls ? 0 : calm + 1; lastCalls = state.calls;
        return { ok: calm >= 2, detail: JSON.stringify(state) };
      });
    },
    mark: () => frame.evaluate(() => window.__probe.calls.length),
    calls: (from, pattern) => frame.evaluate(({ from, source }) => window.__probe.calls.slice(from).filter(call => new RegExp(source).test(call.method + ' ' + call.path)), { from, source: pattern.source }),
    // The viewport stays fixed. Only the gallery column preference changes.
    async width(width) {
      await root.evaluate((node, width) => {
        const column = WsCards.gallery().getBoundingClientRect().width;
        localStorage.setItem('ws.dashboard.bgal.w', String(Math.round(width + column - node.getBoundingClientRect().width)));
        WsCards.relayout({ syncPrefs: true });
      }, width);
      await waitUntil(`panel width ${width}`, async () => { const at = await root.evaluate(node => Math.round(node.getBoundingClientRect().width)); return { ok: at === width, detail: String(at) }; });
      await c.at(width);
    },
    async at(width) {
      const bp = width < 720 ? 'compact' : width < 1280 ? 'medium' : 'wide', density = width < 720 ? 'compact' : width < 960 ? 'medium' : 'wide';
      await $(`.em-shell[data-bp="${bp}"][data-row-density="${density}"]`).waitFor();
      return { bp, density };
    },
    layout: async name => { await $(`.em-view-seg button[data-layout="${name}"]`).click(); await $(`.em-mail-workspace[data-layout="${name}"]`).waitFor(); },
    group: id => $(`.em-tree-row-group[data-thread="${id}"]`),
    row: id => $(`.em-tree-row-group[data-thread="${id}"] > .em-tree-row-inner > :first-child`),
    message: id => $(`.em-msg-thread-item[data-message="${id}"]`),
    subject: id => c.row(id).locator('.em-cell-subj-text'),
    async toggle(id) { await c.subject(id).click(); },
    async folder(id) {
      if (await $('.em-shell').getAttribute('data-bp') !== 'wide') await $('.em-sidebar-toggle').click();
      await $(`.em-folder-row[data-folder="${id}"] .em-folder-btn`).click();
    },
    tab: id => $(`.em-draft-tab[data-draft="${id}"]`),
    input: name => $(`.em-draft-composer-panel .em-comp-field`).nth(['to', 'cc', 'bcc', 'subject'].indexOf(name)).locator('input'),
    body: $('.em-comp-body-area'), panel: $('.em-draft-composer-panel'), strip: $('.em-draft-dock'),
    drafts: async () => (await api('/api/ext/chat/mail/drafts?' + c.scoped)).drafts,
    draft: async id => (await api(`/api/ext/chat/mail/drafts/${id}?${c.scoped}`)).draft,
    selected: () => $('.em-draft-tab.active').getAttribute('data-draft'),
    // A new draft made by a person.
    async compose() {
      const known = new Set((await c.drafts()).map(d => d.draft_id)); let id = '';
      // The strip only exists once a draft is open. Before that the sidebar has the button.
      if (await c.strip.isVisible()) await $('.em-draft-new-btn').click();
      else { if (await $('.em-shell').getAttribute('data-bp') !== 'wide') await $('.em-sidebar-toggle').click(); await $('.em-compose-btn').click(); }
      await waitUntil('new draft tab', async () => { id = (await c.drafts()).find(d => !known.has(d.draft_id))?.draft_id || ''; return !!id && await c.tab(id).evaluate(n => n.classList.contains('active')).catch(() => false); });
      await waitUntil('new draft loaded', () => c.body.evaluate(n => !n.readOnly));
      return id;
    },
    async saved(id, check) { let last; await waitUntil('draft saved', async () => { last = await c.draft(id); return { ok: check(last), detail: JSON.stringify(last) }; }); await waitUntil('leave guard released', async () => !await c.dirty()); return last; },
    // The linked session's own calls. `delivered` waits for the stream.
    async delivered(kind, id) { await waitUntil(`${kind} for ${id}`, () => frame.evaluate(({ kind, id }) => window.__probe.events.some(e => e.startsWith(kind + ' ') && e.includes(id)), { kind, id })); },
    async ai(focus, subject, session) {
      const { draft } = await c.act('draft', { session: session || await c.session(), focus, subject, body: 'Written by the linked session.', to: 'riley.chen@example.invalid' });
      await c.delivered('mail.draft.created', draft.draft_id); await c.tab(draft.draft_id).waitFor(); return draft.draft_id;
    },
    suggestion: async (id, change) => ({ session: await c.session(), draft: id, revision: (await c.draft(id)).revision, summary: 'Suggested edit', ...change }),
    propose: async (id, change) => c.act('propose', await c.suggestion(id, change)),
    minimize: async () => { await $('.em-comp-minimize-btn').click(); await c.panel.waitFor({ state: 'hidden' }); },
    // A draft belongs to the folder it was started in, and a folder is closed to sessions until a person opens it.
    // The open composer covers the toolbar, so it is minimized meanwhile.
    async allowFolder() { const box = $('.em-ai-perm-input:not(.em-folder-row *)'), id = await c.selected(); await c.minimize(); assert.equal(await box.isChecked(), false, 'a folder starts closed to sessions'); await box.click(); await waitUntil('folder open to sessions', async () => (await api('/api/ext/chat/mail/folders?' + c.scoped)).folders.find(f => f.folder_ext_id === 'mock-inbox').agent_read_opt_in); await c.tab(id).locator('.em-draft-tab-main').click(); await c.panel.waitFor(); },
    dirty: () => page.evaluate(() => window.ExtDockHub.hasUnsavedDrafts()),
    closeReady: () => page.evaluate(() => window.wsNativeCloseReady()),
    guarded: async expected => { assert.equal(await c.dirty(), expected); assert.equal(await c.closeReady(), !expected); },
    cdn: () => c.act('cdn-log'),
  };
  return c;
}

/** Holds a confirm button until it is ready, and lets go. */
async function hold(page, button, done) {
  await button.hover(); await page.mouse.down();
  try { await waitUntil('hold ready', async () => await button.getAttribute('data-hold-state') === 'ready'); } finally { await page.mouse.up(); }
  await done();
}

/** Holds matching requests at the network edge until release(). */
async function gate(page, method, pattern) {
  let open; const opened = new Promise(done => { open = done; }), held = [];
  const handler = route => {
    if (route.request().method() !== method) return route.fallback();
    const run = opened.then(() => route.continue()); held.push(run); return run;
  };
  await page.route(pattern, handler);
  return {
    arrived: () => waitUntil(`${method} request held`, () => held.length > 0),
    release: async () => { open(); await Promise.all(held); await page.unroute(pattern, handler); },
  };
}

const boxOf = locator => locator.evaluate(node => { const { left, top, right, bottom, width, height } = node.getBoundingClientRect(); return { left, top, right, bottom, width, height }; });
const near = (a, b, message, slack = 1) => assert.ok(Math.abs(a - b) <= slack, `${message}: ${a} vs ${b}`);

/** Collisions between the visible text and controls of each listed row. */
const rowProblems = scroll => {
  const problems = [], edge = scroll.getBoundingClientRect(), visible = r => r.width > 0.5 && r.height > 0.5;
  for (const row of scroll.querySelectorAll('.em-mail-row-table, .em-mail-row-card')) {
    const frame = row.getBoundingClientRect(); if (frame.bottom <= edge.top || frame.top >= edge.bottom) continue;
    const id = row.closest('.em-tree-row-group').dataset.thread, items = [];
    const clip = (node, rect) => {
      let { left, right, top, bottom } = rect;
      for (let n = node; n && n !== row; n = n.parentElement) if (getComputedStyle(n).overflow !== 'visible') { const b = n.getBoundingClientRect(); left = Math.max(left, b.left); right = Math.min(right, b.right); top = Math.max(top, b.top); bottom = Math.min(bottom, b.bottom); }
      return { left, right, top, bottom, width: right - left, height: bottom - top };
    };
    const walker = document.createTreeWalker(row, NodeFilter.SHOW_TEXT);
    while (walker.nextNode()) {
      const text = walker.currentNode; if (!text.textContent.trim() || !text.parentElement.checkVisibility()) continue;
      const range = document.createRange(); range.selectNodeContents(text);
      const full = range.getBoundingClientRect(), shown = clip(text.parentElement, full); if (!visible(shown)) { problems.push(`${id}: hidden text "${text.textContent.slice(0, 30)}"`); continue; }
      if (full.height - shown.height > 4) problems.push(`${id}: text cut in height "${text.textContent.slice(0, 30)}" ${full.height} > ${shown.height}`);
      if (text.parentElement.classList.contains('em-cell-subj-text') && shown.width < Math.min(full.width, 96) - 1) problems.push(`${id}: subject squeezed to ${shown.width}`);
      items.push({ name: text.textContent.slice(0, 30), node: text.parentElement, ...shown });
    }
    for (const node of row.querySelectorAll('input, svg')) if (node.checkVisibility()) { const r = node.getBoundingClientRect(); if (visible(r)) items.push({ name: node.tagName + '.' + node.getAttribute('class'), node, left: r.left, right: r.right, top: r.top, bottom: r.bottom }); }
    for (const [i, a] of items.entries()) {
      if (a.left < frame.left - 1 || a.right > frame.right + 1) problems.push(`${id}: ${a.name} leaves the row`);
      for (const b of items.slice(i + 1)) if (Math.min(a.right, b.right) - Math.max(a.left, b.left) > 1 && Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top) > 2) problems.push(`${id}: ${a.name} overlaps ${b.name}`);
    }
  }
  if (scroll.scrollWidth > scroll.clientWidth) problems.push(`list scrolls sideways ${scroll.scrollWidth} > ${scroll.clientWidth}`);
  return problems;
};

/** Left edge and width of every shown column of a heading or row. */
const columns = node => Object.fromEntries([...node.querySelectorAll('[class*="em-col-"]')].filter(n => n.parentElement === node && getComputedStyle(n).display !== 'none').map(n => { const r = n.getBoundingClientRect(); return [[...n.classList].find(c => c.startsWith('em-col-')), [r.left, r.width]]; }));
function sameColumns(actual, expected, message) {
  assert.deepEqual(Object.keys(actual).sort(), Object.keys(expected).sort(), message);
  for (const [name, [left, width]] of Object.entries(expected)) { near(actual[name][0], left, `${message}: ${name} left`, 0.6); near(actual[name][1], width, `${message}: ${name} width`, 0.6); }
}

const run = {
  async layout({ page, frame }, c) {
    await c.pick();
    await c.width(1280); await c.$('.em-mail-workspace[data-layout="split-right"]').waitFor();
    await c.toggle('ux-long'); await c.$('.em-reader-pane .em-msg-card.expanded').first().waitFor(); await c.idle();
    for (const width of [1440, 1280, 1279, 960, 959, 900, 720, 719, 640]) {
      await c.width(width);
      const isWide = width >= 1280, effective = isWide ? 'split-right' : 'split-bottom';
      await c.$(`.em-mail-workspace[data-layout="${effective}"]`).waitFor(); await c.idle();
      assert.equal(await c.$('.em-view-seg button[data-layout="split-right"]').isVisible(), isWide, `${width}: horizontal split offered`);
      for (const layout of ['list-only', 'split-bottom']) assert.ok(await c.$(`.em-view-seg button[data-layout="${layout}"]`).isVisible(), `${width}: ${layout} offered`);
      const list = await boxOf(c.$('.em-list-pane')), reader = await boxOf(c.$('.em-reader-pane')), panel = await boxOf(c.root);
      for (const [name, pane] of [['list', list], ['reader', reader]]) {
        assert.ok(pane.width >= 200 && pane.height >= 120, `${width}: the ${name} stays on screen beside the other pane: ${JSON.stringify(pane)}`);
        assert.ok(pane.left >= panel.left - 1 && pane.right <= panel.right + 1 && pane.bottom <= panel.bottom + 1, `${width}: the ${name} stays inside the panel`);
      }
      assert.ok(isWide ? reader.left >= list.right - 1 : reader.top >= list.bottom - 1, `${width}: panes do not overlap`);
      assert.deepEqual(await c.$('.em-list-scroll').evaluate(rowProblems), [], `${width}: ${effective} rows`);
      assert.equal(await c.$('.em-mail-toolbar-row').evaluate(n => n.scrollWidth <= n.clientWidth + 1 && n.getBoundingClientRect().right <= n.closest('.ec-sheet').getBoundingClientRect().right + 1), true, `${width}: toolbar fits`);
      assert.equal(await c.$('.em-reader-pane .em-msg-card.expanded').count() > 0, true, `${width}: the opened mail stays open`);
    }
    pass('both panes at every width, horizontal split below 1280px falls back');
    await c.width(1280); await c.$('.em-mail-workspace[data-layout="split-right"]').waitFor();
    pass('the chosen horizontal split returns at 1280px');
    await c.layout('list-only');
    for (const width of [1280, 900, 640]) {
      await c.width(width); await c.$('.em-mail-workspace[data-layout="list-only"]').waitFor(); await c.idle();
      assert.equal(await c.$('.em-reader-pane').isVisible(), false);
      await c.row('ux-long').scrollIntoViewIfNeeded();
      assert.deepEqual(await c.$('.em-list-scroll').evaluate(rowProblems), [], `${width}: list-only rows`);
      sameColumns(await c.row('ux-remote').evaluate(columns), await c.$('.em-list-table-head').evaluate(columns), `${width}: row under its heading`);
    }
    assert.equal(await frame.evaluate(() => window.innerWidth <= 2560), true); assert.equal(page.viewportSize().width, wide.width);
    pass('list-only at every width without text overlap');
    // Person actions stay reachable in a compact, clipped list reader.
    await c.width(520); await c.group('ux-long').scrollIntoViewIfNeeded();
    const person = c.group('ux-long').locator('.em-msg-card.expanded .em-person-menu').first();
    assert.equal(await person.locator('.em-pop-item').count(), 0, 'actions are lazy');
    await person.locator('summary').click();
    const popover = person.locator('.em-popover'); await popover.waitFor();
    const menuBox = await boxOf(popover), panelBox = await boxOf(c.root);
    assert.ok(menuBox.left >= panelBox.left && menuBox.right <= panelBox.right, 'person menu fits at 520px');
    assert.equal(await popover.evaluate(n => n.matches(':popover-open')), true, 'menu escapes reader clipping');
    await person.locator('summary').press('Escape'); await popover.waitFor({ state: 'hidden' });
    // Copying closes the menu, so its result has to be visible outside of it.
    const card = c.group('ux-long').locator('.em-msg-card.expanded'), to = card.locator('.em-msg-rcpt-details .em-person').filter({ hasText: 'reader@example.invalid' });
    await card.locator('.em-msg-rcpt-summary').click();
    const copyAddress = async () => { await to.locator('summary').click(); await to.getByRole('button', { name: await c.word('mail_person_copy'), exact: true }).click(); };
    const copyResult = async key => to.locator('.em-person-feedback').filter({ hasText: await c.word(key) }).waitFor();
    await frame.evaluate(() => { Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async text => { window.__copied = text; } } }); });
    await copyAddress(); await copyResult('mail_copied'); assert.equal(await frame.evaluate(() => window.__copied), 'reader@example.invalid');
    await frame.evaluate(() => { navigator.clipboard.writeText = async () => { throw new Error('denied'); }; document.execCommand = () => false; });
    await copyAddress(); await copyResult('mail_copy_failed');
    await frame.evaluate(() => { delete navigator.clipboard; delete document.execCommand; delete window.__copied; });
    await card.locator('.em-msg-rcpt-summary').click();
    pass('person menu: a copied address, and a failed copy, say so visibly');
    await person.locator('summary').click();
    await popover.getByRole('button', { name: await c.word('mail_person_any'), exact: true }).click();
    const pill = c.$('.em-filter-remove'); await pill.waitFor();
    assert.ok((await pill.getAttribute('aria-label')).includes(await c.word('mail_related')));
    await pill.click(); await pill.waitFor({ state: 'detached' });
    pass('person menu: lazy actions, compact top-layer bounds, Escape and removable related filter');
  },

  async list({ frame }, c) {
    await c.pick(); await c.width(900); await c.layout('list-only'); await c.idle();
    const scroll = c.$('.em-list-scroll'), row = c.row('ux-long');
    for (const width of [640, 900, 1280]) {
      await c.width(width); await row.scrollIntoViewIfNeeded(); await c.idle();
      const closed = await row.evaluate(columns), look = await row.evaluate(n => n.getBoundingClientRect().height);
      await c.toggle('ux-long'); await c.group('ux-long').locator('.em-msg-card.expanded').first().waitFor(); await c.idle();
      assert.equal(await row.getAttribute('aria-expanded'), 'true');
      sameColumns(await row.evaluate(columns), closed, `${width}: expanded heading`);
      near(await row.evaluate(n => n.getBoundingClientRect().height), look, `${width}: heading height`, 4);
      assert.equal(await row.evaluate(n => n.querySelectorAll('button, a, [role="button"]').length), 0, 'the heading has no buttons');
      assert.equal(await row.evaluate(n => getComputedStyle(n).position), 'sticky');
      // Scroll into the middle of the tall body: its heading stays at the top.
      await scroll.evaluate((n, id) => { const g = n.querySelector(`[data-thread="${id}"].em-tree-row-group`); n.scrollTop += g.getBoundingClientRect().top - n.getBoundingClientRect().top + 400; }, 'ux-long');
      const [view, head, group] = [await boxOf(scroll), await boxOf(row), await boxOf(c.group('ux-long'))];
      assert.ok(group.top < view.top - 100 && group.bottom > view.bottom, 'the body is taller than the list');
      near(head.top, view.top, `${width}: heading sticks to the list top`);
      assert.equal(await row.evaluate(n => { const b = n.getBoundingClientRect(); return n.contains(document.elementFromPoint(b.left + b.width / 2, b.top + b.height / 2)); }), true, 'the heading covers the body');
      const jump = c.$('.em-list-pane .em-jump-pill'); await jump.waitFor(); await jump.click(); await jump.waitFor({ state: 'hidden' });
      const end = await boxOf(c.group('ux-long').locator('.em-tree-action-bar'));
      assert.ok(end.bottom <= view.bottom + 1 && end.top >= view.top, 'the jump shows the end of the mail and its actions');
      for (const name of ['reply', 'reply-all', 'forward']) assert.ok(await c.group('ux-long').locator(`.em-tree-action-bar .em-act-${name}`).isVisible());
      // The heading is the way back, from inside the body too.
      await scroll.evaluate(n => { n.scrollTop -= 500; }); await c.toggle('ux-long');
      assert.equal(await row.getAttribute('aria-expanded'), 'false'); assert.equal(await c.group('ux-long').locator('.em-tree-indented-body').count(), 0);
      const back = await boxOf(row); assert.ok(back.top >= view.top - 1 && back.bottom <= view.bottom + 1, 'the closed row stays in view');
    }
    pass('sticky heading: same columns, no buttons, jump, collapse');

    await c.width(900); await c.idle();
    for (const id of ['mock-mail-1', 'ux-remote', 'ux-row-00']) { await c.row(id).focus(); await c.row(id).press('Enter'); await c.group(id).locator('.em-tree-indented-body .em-msg-card.expanded').first().waitFor(); }
    assert.deepEqual(await c.$('.is-expanded-head').evaluateAll(all => all.map(n => n.closest('.em-tree-row-group').dataset.thread)), ['mock-mail-1', 'ux-remote', 'ux-row-00'], 'several mails stay open together');
    await c.group('ux-remote').locator('.em-tree-collapse-link').click();
    assert.equal(await c.$('.is-expanded-head').count(), 2);
    await c.$('.em-tb-collapse-all-pill').click(); await c.$('.is-expanded-head').first().waitFor({ state: 'detached' });
    assert.equal(await c.$('.em-tb-collapse-all-pill').isVisible(), false);
    pass('several mails open, one and all collapse');

    // Reading needs an expanded body on screen, with nothing over it.
    const reads = from => c.calls(from, /^POST .*\/mail\/actions\/mark-read$/), id = 'mock-mail-report';
    let from = await c.mark(); await scroll.evaluate(n => { n.scrollTop = 0; }); await c.idle();
    assert.deepEqual(await reads(from), [], 'listing a mail does not read it'); assert.ok(await c.row(id).evaluate(n => n.classList.contains('unread')));
    await c.compose();
    from = await c.mark(); await c.row(id).focus(); await c.row(id).press('Enter'); await c.group(id).locator('.em-msg-card.expanded').first().waitFor(); await c.idle();
    assert.deepEqual(await reads(from), [], 'a composer over the list holds reading back');
    // Move the opened body off screen before the composer goes away.
    await scroll.evaluate(n => { n.scrollTop = n.scrollHeight; });
    await c.$('.em-comp-minimize-btn').click(); await c.panel.waitFor({ state: 'hidden' }); await c.idle();
    assert.deepEqual(await reads(from), [], 'an expanded mail off screen stays unread'); assert.ok(await c.row(id).evaluate(n => n.classList.contains('unread')));
    await c.group(id).evaluate(n => n.scrollIntoView({ block: 'start' }));
    await waitUntil('the visible mail is read', async () => (await reads(from)).length > 0); await c.idle();
    assert.deepEqual((await reads(from)).map(call => JSON.parse(call.body).ext_msg_ids), [[id]], 'exactly the shown mail is read');
    assert.equal(await c.row(id).evaluate(n => n.classList.contains('unread')), false);
    assert.ok(await c.row('mock-mail-large').evaluate(n => n.classList.contains('unread')), 'other mail stays unread');
    pass('reading follows visibility');

    assert.equal(await frame.evaluate(() => document.querySelectorAll('.em-shell').length), 1);
  },

  async rail({ page, frame }, c) {
    await c.pick(); await c.width(900); await c.layout('list-only'); await c.idle();
    const slot = c.$('.ec-rail > .ec-rail-mail-shortcuts'), at = key => slot.locator(`[data-shortcut="${key}"]`), pane = c.$('.em-sidebar-toggle'), scrim = c.$('.em-sidebar-scrim');
    const order = () => slot.locator('[data-shortcut]').evaluateAll(all => all.map(n => n.dataset.shortcut)), emptied = async why => { await slot.waitFor({ state: 'hidden' }); assert.equal(await slot.locator('*').count(), 0, why); };
    const folders = (await c.api('/api/ext/chat/mail/folders?' + c.scoped)).folders, roles = ['inbox', 'sent', 'drafts', 'archive', 'junk', 'trash'], rank = f => { const n = roles.indexOf(f.folder_role); return n < 0 ? roles.length : n; };
    await slot.waitFor(); assert.deepEqual(await order(), ['starred', 'unread', ...folders.toSorted((a, b) => rank(a) - rank(b)).map(f => 'folder:' + f.folder_ext_id)]);
    // Everything fits the narrow rail, and what does not fit its height is scrolled to.
    const fits = () => slot.evaluate(n => { const rail = n.parentElement.getBoundingClientRect(), box = n.getBoundingClientRect(); return { width: rail.width, sideways: n.scrollWidth - n.clientWidth, inside: box.bottom <= rail.bottom + 1 && box.top >= rail.top, cut: [...n.querySelectorAll('button, .ec-rail-badge:not([hidden])')].filter(b => { const r = b.getBoundingClientRect(); return r.left < rail.left || r.right > rail.right || r.width < 12; }).length }; });
    assert.deepEqual(await fits(), { width: 52, sideways: 0, inside: true, cut: 0 });
    await page.setViewportSize({ width: wide.width, height: 480 }); await c.idle();
    assert.ok(await slot.evaluate(n => n.scrollHeight > n.clientHeight + 40), 'a low panel scrolls the shortcuts'); assert.deepEqual(await fits(), { width: 52, sideways: 0, inside: true, cut: 0 });
    // News from the server changes a badge. The reader's place in the rail stays.
    const last = (await order()).at(-1), unread = async () => Number(await at('folder:mock-inbox').locator('.ec-rail-badge').textContent()), before = await unread(); assert.ok(before > 1, 'unread mail to begin with');
    await at(last).focus(); const top = await slot.evaluate(n => { window.__rail = [n.parentElement, ...n.children]; n.scrollTop = n.scrollHeight; return n.scrollTop; }); assert.ok(top > 0);
    await c.api('/api/ext/chat/mail/actions/mark-read', 'POST', { ...c.scope, ext_msg_ids: ['mock-mail-large'], unread: false });
    await waitUntil('unread badge', async () => { const now = await unread(); return { ok: now === before - 1, detail: `${before} -> ${now}` }; }); await c.idle();
    assert.deepEqual(await slot.evaluate((n, key) => ({ same: [n.parentElement, ...n.children].every((x, i) => x === window.__rail[i]) && window.__rail.length === n.children.length + 1, focus: document.activeElement?.dataset.shortcut === key, top: n.scrollTop }), last), { same: true, focus: true, top });
    assert.equal(await at('folder:mock-inbox').getAttribute('aria-label'), await frame.evaluate(([name, count]) => window.wsT('js.extchat.mail_shortcut_unread', name, count), [folders.find(f => f.folder_role === 'inbox').name, before - 1]));
    await page.setViewportSize(wide); await c.idle(); await at('unread').press('Tab');
    assert.deepEqual(await at('folder:mock-inbox').evaluate(n => [document.activeElement === n, getComputedStyle(n).outlineStyle]), [true, 'solid'], 'the keyboard focus shows');
    pass('rail shortcuts: order, fit, scroll, and an unread update in place');

    await at('unread').click(); await c.group('ux-remote').waitFor({ state: 'detached' }); await c.group('mock-mail-report').waitFor(); assert.equal(await at('unread').getAttribute('aria-pressed'), 'true');
    await at('unread').click(); await c.group('ux-remote').waitFor(); assert.equal(await at('unread').getAttribute('aria-pressed'), 'false');
    await at('folder:mock-archive').click(); await c.group('mock-mail-archive-1').waitFor(); assert.equal(await at('folder:mock-archive').getAttribute('aria-current'), 'true'); assert.equal(await slot.locator('[aria-current]').count(), 1);
    await at('folder:mock-drafts').click(); await c.$('.em-draft-menu').waitFor(); await c.$('.em-draft-menu').press('Escape'); await at('folder:mock-inbox').click(); await c.group('ux-remote').waitFor(); await c.idle();
    pass('rail shortcuts filter the list and open folders');

    // The folder pane and the shortcuts are never on screen together.
    for (const width of [900, 640]) { await c.width(width); await slot.waitFor(); await pane.click(); await emptied(width + ': the drawer is open'); await scrim.click({ position: { x: 380, y: 200 } }); await slot.waitFor(); assert.equal(await slot.locator('[data-shortcut]').count(), folders.length + 2); }
    await c.width(1300); await emptied('a wide panel shows the pane'); await pane.click(); await slot.waitFor();
    await c.$('.ec-nav[data-tab="search"]').click(); await emptied('search has no mail shortcuts'); await c.$('.ec-nav[data-tab="mail"]').click(); await slot.waitFor(); assert.equal(await c.$('.ec-rail-mail-shortcuts').count(), 1);
    await pane.click(); await emptied('the pane is back'); pass('rail shortcuts stand in for a hidden folder pane only');
  },

  async drafts({ page, frame }, c) {
    await c.pick(); await c.width(900); await c.layout('list-only'); await c.idle();
    const first = await c.compose(), place = () => c.strip.evaluate(n => { const r = n.getBoundingClientRect(); return [r.top, r.height, r.left, r.width]; });
    const anchor = await place(), still = async when => { await c.idle(); assert.deepEqual(await place(), anchor, 'the tab strip moved: ' + when); };
    await c.input('to').fill('riley.chen@example.invalid'); await c.input('subject').fill('First draft'); await c.body.fill('First body');
    await c.saved(first, d => d.subject === 'First draft' && d.body === 'First body');
    assert.match(await c.$('.em-privacy-toggle-pill').textContent(), /🔒/); assert.equal((await c.draft(first)).ai_linked_session_key || '', '', 'a new draft is private');
    const panel = await boxOf(c.panel), dock = await boxOf(c.strip); assert.ok(panel.bottom <= dock.top + 1, 'the composer opens above the strip');
    const second = await c.compose(); await still('new tab');
    await c.input('subject').fill('Second draft'); await c.saved(second, d => d.subject === 'Second draft');
    await c.tab(first).locator('.em-draft-tab-main').click(); await waitUntil('first draft shown', async () => await c.input('subject').inputValue() === 'First draft'); await still('switch');
    await c.tab(first).locator('.em-draft-tab-main').click(); await c.panel.waitFor({ state: 'hidden' }); await still('active tab collapses');
    assert.equal(await c.$('.em-draft-expand-btn').getAttribute('aria-expanded'), 'false');
    await c.tab(first).locator('.em-draft-tab-main').click(); await c.panel.waitFor(); await still('same tab expands');
    await c.$('.em-comp-minimize-btn').click(); await c.panel.waitFor({ state: 'hidden' }); await still('minimize');
    pass('tab strip keeps its exact position');

    // --- arrivals from the linked session ----------------------------------------
    await c.tab(first).locator('.em-draft-tab-main').click(); await c.panel.waitFor(); await c.body.click();
    await c.body.evaluate(n => n.setSelectionRange(2, 5));
    const quiet = await c.ai('background', 'Quiet suggestion'); await still('background arrival');
    assert.equal(await c.selected(), first, 'a background draft does not take the panel');
    assert.deepEqual(await c.body.evaluate(n => [document.activeElement === n, n.selectionStart, n.selectionEnd, n.value]), [true, 2, 5, 'First body']);
    assert.ok(await c.tab(quiet).locator('.em-draft-tab-dot').isVisible(), 'a background draft is marked'); assert.ok(await c.tab(quiet).locator('.em-draft-tab-origin.ai').isVisible());
    const search = c.$('.em-search-input'); await c.$('.em-comp-minimize-btn').click(); await c.panel.waitFor({ state: 'hidden' }); await search.click(); await page.keyboard.type('unfinished');
    const asked = await c.ai('requested', 'Requested draft'); await waitUntil('requested draft opens', async () => await c.panel.isVisible() && await c.selected() === asked); await still('requested arrival');
    assert.equal(await search.evaluate(n => document.activeElement === n && n.value), 'unfinished', 'typing elsewhere keeps the focus');
    await search.fill(''); await search.evaluate(n => n.blur());
    const wanted = await c.ai('requested', 'Second request'); await waitUntil('requested draft takes free focus', async () => await c.selected() === wanted && await c.body.evaluate(n => document.activeElement === n)); await still('focused arrival');
    assert.match(await c.$('.em-privacy-toggle-pill').textContent(), /🔗/); assert.ok(await c.$('.em-privacy-toggle-pill').evaluate(n => n.classList.contains('linked')));
    pass('requested drafts open, background drafts wait');

    // --- closing, overflow and deletion -------------------------------------------
    await c.tab(second).locator('.em-draft-tab-close').click(); await c.tab(second).waitFor({ state: 'detached' });
    await waitUntil('closed tab stored', async () => (await c.drafts()).some(d => d.draft_id === second && !d.tab_open)); await still('close tab');
    for (let n = 0; n < 5; n++) await c.ai('background', `Queued suggestion number ${n}`);
    await c.width(640); await c.$('.em-draft-overflow-btn').waitFor();
    assert.ok(await c.strip.evaluate(n => n.scrollWidth <= n.clientWidth), 'more tabs never widen the strip');
    await c.$('.em-draft-overflow-btn').click(); await waitUntil('all open tabs listed', async () => await c.$('.em-draft-menu-row').count() === await c.$('.em-draft-tab').count()); await page.keyboard.press('Escape');
    await c.width(900);
    await c.minimize(); await c.$('.em-sidebar-toggle').click(); await c.$('.em-drafts-btn').click();
    await c.$('.em-draft-menu-row').filter({ hasText: 'Second draft' }).click(); await c.tab(second).waitFor(); await waitUntil('closed draft reopened', async () => await c.input('subject').inputValue() === 'Second draft');
    await hold(page, c.$('.em-comp-delete-btn'), () => waitUntil('draft deleted', async () => !(await c.drafts()).some(d => d.draft_id === second)));
    await c.tab(second).waitFor({ state: 'detached' }); pass('close keeps a draft, holding delete removes it');

    // --- link and unlink ------------------------------------------------------------
    await c.tab(first).locator('.em-draft-tab-main').click(); await waitUntil('first draft shown', async () => await c.input('subject').inputValue() === 'First draft');
    const pill = c.$('.em-privacy-toggle-pill'), linked = async () => (await c.draft(first)).ai_linked_session_key || '';
    await pill.click(); await waitUntil('draft linked here', async () => await linked() === await c.session()); await c.$('.em-ai-ask').waitFor();
    await pill.click(); await waitUntil('draft private again', async () => await linked() === ''); await c.$('.em-ai-coauthor-locked').waitFor();
    pass('privacy toggles by hand only');

    // --- sending ----------------------------------------------------------------------
    assert.deepEqual(await c.calls(0, /\/send$/), [], 'nothing was sent without the button');
    await waitUntil('send enabled', () => c.$('.em-comp-send-btn').isEnabled()); await c.$('.em-comp-send-btn').click(); await c.tab(first).waitFor({ state: 'detached' });
    assert.equal((await c.calls(0, /^POST .*\/send$/)).length, 1);
    await waitUntil('mail in the sent folder', async () => (await c.api(`/api/ext/chat/mail/threads?${c.scoped}&folder_ext_id=mock-sent&limit=50`)).threads.some(t => t.subject === 'First draft'));
    assert.equal((await c.drafts()).some(d => d.draft_id === first), false); await c.guarded(false); pass('only a person sends');
    assert.ok(await frame.evaluate(() => !document.querySelector('.ec-error:not(:empty)')));
  },

  async suggestions({ context }, c) {
    await c.pick(); await c.width(900); await c.layout('list-only'); await c.idle();
    const id = await c.compose(); const original = 'Keep this line\nReplace this line\nKeep the end';
    await c.input('to').fill('riley.chen@example.invalid'); await c.input('subject').fill('Budget review'); await c.body.fill(original);
    await c.saved(id, d => d.subject === 'Budget review' && d.body === original);
    await c.$('.em-privacy-toggle-pill').click(); await c.$('.em-ai-ask').waitFor(); await waitUntil('draft linked', async () => (await c.draft(id)).ai_linked_session_key === await c.session());
    const change = { subject: 'Budget review for Q3', body: 'Keep this line\nA better line\nKeep the end', to: ['morgan@example.invalid'] }, card = c.$('.em-ai-diff-card'), apply = card.locator('.em-ai-diff-apply');
    const denied = await c.ask('propose', await c.suggestion(id, change)); assert.equal(denied.ok(), false); assert.match(await denied.text(), /access denied/); assert.equal((await c.draft(id)).pending_ai ?? null, null, 'linking alone does not open the folder');
    await c.allowFolder(); assert.equal((await c.propose(id, change)).direct_fill, false, 'a draft edited by a person is never overwritten'); await card.waitFor();
    assert.equal(await c.body.inputValue(), original); assert.equal(await c.input('to').inputValue(), 'riley.chen@example.invalid');
    assert.match(await card.locator('.em-ai-rcpt-diff-warn').textContent(), /⚠/); assert.ok(await card.locator('.em-ai-rcpt-diff-warn').isVisible());
    assert.deepEqual(await card.locator('.em-ai-rcpt-diff-warn .em-rcpt-chip-add').allTextContents(), ['+ morgan@example.invalid']); assert.deepEqual(await card.locator('.em-ai-rcpt-diff-warn .em-rcpt-chip-del').allTextContents(), ['- riley.chen@example.invalid']);
    assert.deepEqual(await card.locator('.em-diff-line.add').allTextContents(), ['+ A better line']); assert.deepEqual(await card.locator('.em-diff-line.del').allTextContents(), ['- Replace this line']);
    const hue = await card.locator('.em-ai-rcpt-diff-warn').evaluate(n => { const g = document.createElement('canvas').getContext('2d', { willReadFrequently: true }); g.fillStyle = getComputedStyle(n).color; g.fillRect(0, 0, 1, 1); return [...g.getImageData(0, 0, 1, 1).data].slice(0, 3); });
    assert.ok(hue[0] > hue[2] && hue[1] > hue[2], 'the recipient warning is amber: ' + hue); pass('inline diff with recipient warning');

    await apply.click(); await c.saved(id, d => d.body === change.body && d.subject === change.subject && !d.pending_ai); await waitUntil('applied text shown', async () => await c.body.inputValue() === change.body);
    assert.equal(await c.input('to').inputValue(), change.to[0]); assert.equal(await card.isVisible(), false);
    await c.$('.em-draft-composer-panel').locator('.em-undo-pill-btn:visible, .em-ai-filled-undo:visible').first().click();
    await c.saved(id, d => d.body === original && d.subject === 'Budget review'); await waitUntil('undone text shown', async () => await c.body.inputValue() === original); assert.equal(await c.input('to').inputValue(), 'riley.chen@example.invalid'); pass('apply and undo');

    // An edit made after the suggestion makes it stale, in the page and on the server.
    await c.propose(id, change); await card.waitFor(); await waitUntil('fresh suggestion', () => apply.isEnabled());
    const pending = await c.draft(id); await c.body.fill(original + '\nMy own addition');
    await card.locator('.em-ai-diff-stale').waitFor(); assert.equal(await apply.isDisabled(), true);
    const newer = await c.saved(id, d => d.body.endsWith('My own addition')); assert.ok(newer.revision > pending.revision);
    if (newer.pending_ai) { await card.locator('.em-ai-diff-stale').waitFor(); assert.equal(await apply.isDisabled(), true, 'saving the edit does not revive the suggestion'); }
    for (const revision of new Set([pending.revision, newer.revision])) {
      const refused = await context.request.post(`${base}/api/ext/chat/mail/drafts/${id}/apply-diff`, { headers: { Origin: base }, data: { ...c.scope, expected_revision: revision } });
      assert.ok(refused.status() >= 400 && refused.status() < 500, `stale apply at ${revision}: ${refused.status()} ${await refused.text()}`);
    }
    assert.equal((await c.draft(id)).body, original + '\nMy own addition'); assert.equal(await c.body.inputValue(), original + '\nMy own addition');
    if (newer.pending_ai) { await card.locator('.em-ai-diff-discard').click(); await waitUntil('suggestion discarded', async () => !(await c.draft(id)).pending_ai); } await card.waitFor({ state: 'hidden' }); pass('stale suggestions are refused');

    // A draft the session wrote and nobody touched is filled in place, with an undo.
    const own = await c.ai('requested', 'Session draft'); await waitUntil('session draft shown', async () => await c.selected() === own && await c.input('subject').inputValue() === 'Session draft');
    assert.equal((await c.propose(own, { body: 'Filled in place' })).direct_fill, true); await waitUntil('filled text shown', async () => await c.body.inputValue() === 'Filled in place');
    await c.$('.em-ai-filled-banner').waitFor(); assert.equal(await card.isVisible(), false); await c.$('.em-ai-filled-undo').click(); await waitUntil('fill undone', async () => await c.body.inputValue() === 'Written by the linked session.');
    assert.deepEqual(await c.calls(0, /\/send$/), []); pass('untouched session drafts fill directly');
  },

  async guard({ page }, c) {
    await c.pick(); await c.width(900); await c.layout('list-only'); const id = await c.compose(); await c.idle(); await c.guarded(false);
    const draftPath = '**/api/ext/chat/mail/drafts/' + id;
    let held = await gate(page, 'PATCH', draftPath + '*'); await c.input('to').fill('riley.chen@example.invalid'); await c.guarded(true); await c.input('subject').fill('Guarded'); await c.body.fill('Guarded body');
    await held.arrived(); await c.guarded(true); assert.ok(await c.tab(id).evaluate(n => n.classList.contains('unsaved')));
    await held.release(); await c.saved(id, d => d.subject === 'Guarded' && d.body === 'Guarded body'); await c.idle(); await c.guarded(false); pass('edits guard until they are saved');

    held = await gate(page, 'POST', draftPath + '/attachments*'); await c.$('.em-comp-file-input').setInputFiles({ name: 'agenda.txt', mimeType: 'text/plain', buffer: Buffer.from('Agenda for the budget review') });
    await held.arrived(); await c.guarded(true); assert.equal(await c.$('.em-comp-att-pill').getAttribute('data-state'), 'uploading'); assert.equal(await c.$('.em-comp-send-btn').isDisabled(), true, 'an upload holds sending');
    await held.release(); const uploaded = await c.saved(id, d => d.attachments?.length === 1); assert.equal(uploaded.attachments[0].filename, 'agenda.txt'); await c.idle(); await c.guarded(false);
    await c.$('.em-comp-minimize-btn').click(); await c.idle(); await c.guarded(false); await c.tab(id).locator('.em-draft-tab-main').click(); pass('uploads guard, saved drafts do not');

    held = await gate(page, 'POST', draftPath + '/send*'); await waitUntil('send enabled', () => c.$('.em-comp-send-btn').isEnabled()); await c.$('.em-comp-send-btn').click();
    await held.arrived(); await c.guarded(true); assert.equal(await c.tab(id).locator('.em-draft-tab-close').isDisabled(), true); assert.equal(await c.body.evaluate(n => n.readOnly), true);
    await held.release(); await c.tab(id).waitFor({ state: 'detached' }); await c.idle(); await c.guarded(false); assert.equal((await c.calls(0, /^POST .*\/send$/)).length, 1); pass('sending guards until it is settled');
  },

  async html({ page, frame, remote }, c) {
    await c.pick(); await c.width(900); await c.layout('list-only'); await c.idle();
    const part = id => { const host = c.group(id).locator('.em-html'); return { host, banner: host.locator('.em-html-banner'), images: host.locator('.em-html-images'), retry: host.locator('.em-html-retry'), iframe: host.locator('iframe.em-html-frame'), inside: host.frameLocator('iframe.em-html-frame') }; };
    const open = async id => { await c.row(id).evaluate(n => n.scrollIntoView({ block: 'start' })); await c.toggle(id); const p = part(id); await p.iframe.waitFor(); return p; };
    const state = (p, value) => p.host.locator(`.em-html-banner[data-state="${value}"]`).waitFor();
    const paths = async () => (await c.cdn()).map(r => r.path);
    const sealed = async p => {
      const got = await p.iframe.evaluate(n => ({ sandbox: n.getAttribute('sandbox'), referrer: n.referrerPolicy, src: n.getAttribute('src'), policies: [...new DOMParser().parseFromString(n.srcdoc, 'text/html').querySelectorAll('meta[http-equiv="Content-Security-Policy" i]')].map(m => m.content), opaque: n.contentDocument === null }));
      assert.deepEqual(got, { sandbox, referrer: 'no-referrer', src: null, policies: [policy], opaque: true });
    };
    const pictures = p => p.inside.locator('img').evaluateAll(all => all.map(n => ({ alt: n.alt, source: (n.getAttribute('src') || '').slice(0, 22), width: n.complete ? n.naturalWidth : -1 })));
    const loaded = (p, expected) => waitUntil('images inside the frame', async () => { const got = (await pictures(p)).filter(i => i.alt); return { ok: JSON.stringify(got) === JSON.stringify(expected), detail: JSON.stringify(got) }; });
    const inert = alt => ({ alt, source: '', width: 0 }), raster = alt => ({ alt, source: 'data:image/png;base64,', width: 240 });

    const hostile = await open('ux-hostile'); await state(hostile, 'blocked'); await sealed(hostile); await hostile.inside.locator('h2').waitFor(); await c.idle();
    const markup = await hostile.iframe.evaluate(n => { const doc = new DOMParser().parseFromString(n.srcdoc, 'text/html'); return { banned: doc.body.querySelectorAll('script, iframe, object, embed, form, input, link, style, svg, base, meta').length, handlers: [...doc.body.querySelectorAll('*')].flatMap(e => e.getAttributeNames()).filter(a => a.startsWith('on')), hrefs: [...doc.body.querySelectorAll('a[href]')].map(a => a.getAttribute('href')), urls: [...doc.body.querySelectorAll('[style]')].map(e => e.getAttribute('style')).filter(s => /url\(/i.test(s)), sources: doc.body.querySelectorAll('[src], [srcset], [background]').length }; });
    assert.deepEqual(markup, { banned: 0, handlers: [], hrefs: ['https://example.invalid/digest'], urls: [], sources: 0 });
    assert.deepEqual([await page.evaluate(() => window.__xss), await frame.evaluate(() => window.__xss)], [undefined, undefined], 'no mail script ran');
    assert.deepEqual(await paths(), [], 'no remote request before the choice'); assert.deepEqual(remote, []);
    await loaded(hostile, ['Allowed', 'Refused', 'Vector', 'Disguised'].map(inert)); pass('hostile mail is inert and asks for nothing');

    await hostile.images.click(); await state(hostile, 'partial'); await sealed(hostile);
    await loaded(hostile, [raster('Allowed'), inert('Refused'), inert('Vector'), inert('Disguised')]);
    const asked = await c.cdn(); assert.deepEqual(asked.map(r => r.path).sort(), ['/allowed.png', '/disguised.png', '/plain.png', '/vector.svg']);
    for (const r of asked) assert.deepEqual([r.cookie, r.referer, r.origin, r.authorization], ['', '', '', ''], r.path + ' carries nothing about the reader');
    assert.deepEqual(remote, [], 'the browser never talks to the image host');
    await hostile.host.locator('.em-html-banner').getByText('3', { exact: false }).first().waitFor(); pass('a raster loads through the host without CORS, vector and disguised stay inert');
    await hostile.retry.click(); await waitUntil('retry answered', async () => (await paths()).length === 7); await state(hostile, 'partial');
    await loaded(hostile, [raster('Allowed'), raster('Refused'), inert('Vector'), inert('Disguised')]);
    assert.deepEqual((await paths()).slice().sort(), ['/allowed.png', '/disguised.png', '/disguised.png', '/plain.png', '/plain.png', '/vector.svg', '/vector.svg'], 'only the three failed images are retried');
    for (const r of await c.cdn()) assert.deepEqual([r.cookie, r.referer, r.origin, r.authorization], ['', '', '', ''], r.path + ' carries nothing about the reader');
    assert.deepEqual(remote, [], 'the browser never talks to the image host, even on retry');
    await hostile.images.click(); await state(hostile, 'blocked'); await loaded(hostile, ['Allowed', 'Refused', 'Vector', 'Disguised'].map(inert)); assert.equal((await paths()).length, 7, 'hiding asks for nothing'); await sealed(hostile);
    await c.toggle('ux-hostile'); await hostile.host.waitFor({ state: 'detached' }); pass('retry and hide');

    // The choice belongs to one message and ends with its view.
    const chart = await open('ux-remote'); await state(chart, 'blocked'); await c.idle(); assert.equal((await paths()).length, 7, 'the choice is per message');
    await chart.images.click(); await state(chart, 'shown'); await loaded(chart, [raster('Launch chart')]); assert.equal((await paths()).length, 8); assert.deepEqual(remote, []);
    const shown = await chart.host.locator('.em-html-stage').elementHandle();
    await frame.evaluate(() => WsCards.open('scratchpad', { title: 'Session notes', text: '' }).pin(true)); await frame.locator('#bgal .gal-dot.page').first().click();
    await waitUntil('a hidden view drops its frames', async () => await shown.evaluate(n => n.childElementCount) === 0);
    await frame.locator(`.ec-handle[data-ext-chat-drawer]`).first().click(); await chart.iframe.waitFor(); await state(chart, 'shown'); await loaded(chart, [raster('Launch chart')]);
    await c.toggle('ux-remote'); await waitUntil('a closed body drops its frame', async () => await shown.evaluate(n => !n.isConnected && n.childElementCount === 0));
    const slow = await open('ux-slow'); await slow.images.click(); await state(slow, 'loading'); await waitUntil('slow image requested', async () => (await paths()).includes('/slow.png'));
    await c.toggle('ux-slow'); await waitUntil('a closed body cancels its download', async () => (await c.cdn()).some(r => r.path === '/slow.png' && r.aborted)); assert.equal(await c.$('iframe.em-html-frame').count(), 0);
    pass('images and downloads are released with the view');

    // Inline cid: images resolve from the owned archive blob on open: no
    // opt-in click, no CDN traffic, no browser request to the image host.
    const beforeCid = (await paths()).length;
    const cid = await open('ux-cid'); await sealed(cid); await loaded(cid, [raster('Inline logo')]);
    assert.deepEqual(remote, [], 'cid resolution stays local');
    assert.equal((await paths()).length, beforeCid, 'cid resolution asks the CDN for nothing');
    pass('inline cid image renders from the archive');
  },

  async archive({ page, context }, c) {
    await c.pick(); await c.width(1280); await c.layout('list-only'); await c.idle();
    // --- attachments ----------------------------------------------------------------
    await c.toggle('mock-mail-large'); const chip = c.group('mock-mail-large').locator('.em-attach-chip'); await chip.waitFor();
    const href = await chip.getAttribute('href'), sha = /\/mail\/archive\/blobs\/([0-9a-f]{64})\?/.exec(href)?.[1]; assert.ok(sha, 'the large file comes from the archive: ' + href);
    const file = await context.request.get(base + href), bytes = await file.body(); assert.equal(file.status(), 200); assert.equal(bytes.length, 25 * 2 ** 20 + 8191); assert.equal(crypto.createHash('sha256').update(bytes).digest('hex'), sha);
    await c.toggle('mock-mail-sharelink'); const external = c.group('mock-mail-sharelink').locator('.em-attach-chip.external'); await external.waitFor();
    assert.deepEqual(await external.evaluate(n => [n.getAttribute('href'), n.target, n.rel]), ['https://files.example.invalid/atlas/launch-recording.mp4', '_blank', 'noopener noreferrer']); await c.$('.em-tb-collapse-all-pill').click(); pass('streamed and external attachments');

    // --- backfill --------------------------------------------------------------------
    const dialog = c.$('dialog.em-archive-dialog'), openArchive = async () => { await c.$('.em-act-more').first().evaluate(n => { (n.matches('summary') ? n : n.querySelector('summary')).click(); }); await c.$('.em-open-archive').click(); await dialog.locator('.em-archive-path').waitFor(); };
    const close = async () => { await dialog.getByRole('button', { name: await c.word('close'), exact: true }).click(); await dialog.waitFor({ state: 'detached' }); };
    await openArchive(); assert.match(await dialog.locator('.em-archive-path').textContent(), /mail-archive\.sqlite$/); await dialog.locator('.em-backfill-start').click();
    const backfill = status => c.$(`.em-backfill[data-state="${status}"]`).waitFor({ state: 'attached' }), toggle = c.$('.em-backfill-toggle');
    await backfill('running'); assert.equal(await dialog.locator('.em-backfill-start').isVisible(), false); await close();
    await toggle.click(); await backfill('paused'); await toggle.click(); await backfill('running'); await toggle.click(); await backfill('paused');
    assert.equal(await toggle.textContent(), await c.word('mail_backfill_resume')); await c.act('backfill-unthrottle'); await toggle.click();
    await c.$('.em-backfill').waitFor({ state: 'hidden' }); await c.$('.em-tb-refresh').click();
    await c.api(`/api/ext/chat/mail/archive/backfill?plugin_id=${plugin}&workspace_ext_id=${c.scope.workspace_id}&folder_ext_id=mock-inbox`).then(s => assert.equal(s.status, 'completed'));
    await c.group('mock-mail-old-1').waitFor(); await c.group('mock-mail-old-2').waitFor(); pass('backfill runs, pauses, resumes and completes');

    // --- local copy and trim ------------------------------------------------------------
    await c.folder('mock-archive'); await c.group('mock-mail-archive-1').waitFor();
    await c.api('/api/ext/chat/mail/actions/delete', 'POST', { ...c.scope, ext_msg_ids: ['mock-mail-archive-1'], permanent: true });
    await c.$('.em-tb-refresh').click(); const badge = c.row('mock-mail-archive-1').locator('.em-local-copy'); await badge.waitFor(); assert.equal(await badge.textContent(), await c.word('mail_local_copy'));
    await c.toggle('mock-mail-archive-1'); await c.message('mock-mail-archive-1').locator('.em-local-copy').waitFor(); assert.match(await c.message('mock-mail-archive-1').textContent(), /FY24 audit/); assert.equal(await c.row('mock-mail-archive-1').locator('.em-star-input').isDisabled(), true); pass('a mail deleted on the server stays as a marked local copy');
    await openArchive(); const preview = dialog.locator('.em-trim-preview'), erase = dialog.locator('.em-trim-actions .ec-button.danger'), result = dialog.locator('.em-trim-result');
    const deletedOnly = dialog.locator('.em-trim-form input[type="checkbox"]:not(.em-trim-folder input)').first(), trims = from => c.calls(from, /^POST .*\/archive\/trim$/), from = await c.mark();
    await dialog.locator('.em-trim-folder').filter({ hasText: /^Archive$/ }).locator('input').check(); await deletedOnly.check(); assert.equal(await erase.isDisabled(), true, 'nothing is erased without a preview');
    await preview.click(); await waitUntil('trim preview', () => erase.isEnabled()); assert.match(await result.textContent(), /\b1\b/);
    await deletedOnly.uncheck(); assert.equal(await erase.isDisabled(), true, 'a changed selection needs a new preview'); await deletedOnly.check(); await preview.click(); await waitUntil('second preview', () => erase.isEnabled());
    assert.equal(await c.group('mock-mail-archive-1').count(), 1, 'a preview erases nothing'); assert.ok((await trims(from)).every(call => JSON.parse(call.body).dry_run === true));
    await hold(page, erase, () => waitUntil('trim run', async () => (await trims(from)).some(call => JSON.parse(call.body).dry_run === false)));
    await c.group('mock-mail-archive-1').waitFor({ state: 'detached' }); const sent = (await trims(from)).map(call => JSON.parse(call.body)); assert.deepEqual({ ...sent.at(-1), dry_run: true }, sent.at(-2), 'the run repeats the previewed request'); assert.deepEqual(sent.at(-1).folder_ext_ids, ['mock-archive']); assert.equal(sent.at(-1).deleted_on_server_only, true);
    assert.equal((await c.api('/api/ext/chat/mail/archive/stats')).deleted_on_server_count, 0); await close(); await c.folder('mock-inbox'); await c.group('mock-mail-large').waitFor(); pass('trim previews, then erases exactly that');
  },
};

/** Saves the whole Mail surface and the approved mockup in matching states. */
async function shoot(browser, mail) {
  fs.mkdirSync(captures, { recursive: true });
  const save = async (locator, name) => { const file = `mail-v3-${name}.png`; await locator.screenshot({ path: path.join(captures, file) }); console.log('CAPTURE', path.join(captures, file)); };
  const tall = { width: 2560, height: 1500 };
  let made = false;
  // Docking is remembered, so the drawer comes first in both themes.
  for (const [name, width] of [['900-drawer', 900], ['640-docked', 640], ['1280-wide', 1280]]) {
    for (const theme of ['dark', 'light']) {
      const drawer = name === '900-drawer', tab = await openTab(browser, theme, tall, drawer ? { 'ws.extchat.drawerWidth': '900' } : {}), c = client(tab, mail);
      if (drawer) { await c.float(); await waitUntil('drawer width', async () => { const at = Math.round((await boxOf(c.root)).width); return { ok: at === 900, detail: String(at) }; }); await c.at(900); }
      else { if (await tab.frame.locator('#bgal .gal-dot.global').count()) await tab.frame.locator('#bgal .gal-dot.global').first().click(); else await c.pick(); await c.$('.em-tree-row-group').first().waitFor(); await c.width(width); }
      await c.layout('list-only'); await c.idle();
      if (!made) {
        made = true; const id = await c.compose(); await c.input('to').fill('riley.chen@example.invalid'); await c.input('subject').fill('Atlas owners'); await c.body.fill('Hi Riley,\n\nThe owners below are confirmed.\n\nBest regards'); await c.saved(id, d => d.subject === 'Atlas owners' && d.body.includes('Best regards'));
        await c.$('.em-privacy-toggle-pill').click(); await waitUntil('draft linked', async () => (await c.draft(id)).ai_linked_session_key === await c.session());
        await c.allowFolder(); await c.propose(id, { to: ['riley.chen@example.invalid', 'ops@example.invalid'], body: 'Hi Riley,\n\nThe owners below are confirmed for both sprints.\n\nBest regards' });
        await c.ai('background', 'Weekly sync agenda'); await c.ai('background', 'Reply to the board'); await c.$('.em-comp-minimize-btn').click();
      }
      if (await c.panel.isVisible()) await c.$('.em-comp-minimize-btn').click();
      await c.row('ux-remote').evaluate(n => n.scrollIntoView({ block: 'start' })); if (await c.row('ux-remote').getAttribute('aria-expanded') !== 'true') await c.toggle('ux-remote');
      const body = c.group('ux-remote').locator('.em-html'); await body.locator('iframe').waitFor(); if (await body.locator('.em-html-banner[data-state="blocked"]').count()) await body.locator('.em-html-images').click(); await body.locator('.em-html-banner[data-state="shown"]').waitFor(); await c.idle();
      await save(c.root, `${name}.${theme}.expanded.actual`);
      await c.$('.em-draft-tab').filter({ hasText: 'Atlas owners' }).locator('.em-draft-tab-main').click(); await c.panel.waitFor(); await c.$('.em-ai-diff-card').waitFor(); await c.row('ux-remote').evaluate(n => n.scrollIntoView({ block: 'start' })); await c.idle();
      await save(c.root, `${name}.${theme}.composer.actual`);
      assert.deepEqual(tab.errors, []); await tab.context.close();
    }
  }
  for (const theme of ['dark', 'light']) {
    for (const [name, preset, width] of [['640-docked', 'dock640', 640], ['900-drawer', 'drawer900', 900], ['1280-wide', 'full', 1280]]) {
      const context = await browser.newContext({ viewport: { width: preset === 'full' ? 1300 : 1400, height: 1500 }, colorScheme: theme, reducedMotion: 'reduce' }); applyDefaultTimeouts(context);
      const page = await context.newPage(); await page.goto(pathToFileURL(referencePage).href);
      // The mockup may define one palette only. Its light capture is still saved,
      // and the log says that its colors did not change.
      const palette = value => page.evaluate(value => { document.documentElement.dataset.theme = value; const s = getComputedStyle(document.body); return s.backgroundColor + s.color; }, value);
      const themed = await palette('dark') !== await palette('light'); await palette(theme); if (theme === 'light' && !themed) console.log('REFERENCE has no light palette: light was requested, and the capture shows its unchanged dark colors');
      const shell = page.locator('.ws-shell'); await page.locator(`.sim-btn[data-preset="${preset}"]`).click(); await waitUntil('mockup width', async () => { const at = Math.round((await boxOf(shell)).width); return { ok: at === width, detail: String(at) }; });
      await page.locator('.view-seg [data-layout="list-only"]').click(); await page.locator('#mailWorkspace[data-layout="list-only"]').waitFor(); await page.locator('#mailListScroll [data-thread-id]').first().click(); await page.locator('.is-expanded-head').first().waitFor();
      const panel = page.locator('#draftComposerBody'); if (await panel.isVisible()) await page.locator('#draftExpandToggleBtn').click(); await panel.waitFor({ state: 'hidden' }); await save(shell, `${name}.${theme}.expanded.reference`);
      await page.locator('#draftTabsScroll [data-draft-tab]').first().click(); await panel.waitFor();
      // The client is captured with a linked draft and a recipient suggestion.
      await page.locator('#aiCoauthorBar .ai-coauthor-locked button').click(); await page.locator('#aiCoauthorBar [data-ai-chip]').nth(1).click(); await page.locator('#aiDiffCard .ai-rcpt-diff-warn').waitFor(); await save(shell, `${name}.${theme}.composer.reference`); await context.close();
    }
  }
}

(async () => {
  const browser = await chromium.launch({ args: [`--host-resolver-rules=MAP ${cdnHost} 127.0.0.1`] });
  try {
    assert.match(cdnPort, /^\d+$/);
    const seed = await browser.newContext(); applyDefaultTimeouts(seed);
    await seed.addCookies([{ name: 'ws_dashboard_localhost', value: cookie, url: base, httpOnly: true, sameSite: 'Strict' }]);
    const answer = await seed.request.post(base + '/api/ext/chat/drawers', { headers: { Origin: base }, data: { plugin_id: plugin, domain: 'mail', workspace_ext_id: 'mock-workspace', label: 'Work Mail', accent: 'amber' } });
    assert.equal(answer.status(), 201, await answer.text()); const mail = (await answer.json()).drawer; await seed.close();
    if (scenario === 'captures') { assert.ok(captures, 'WS_EXT_CHAT_CAPTURES names the output directory'); await shoot(browser, mail); }
    else {
      assert.ok(Object.hasOwn(run, scenario), 'unknown scenario ' + scenario);
      const tab = await openTab(browser, 'dark', wide), c = client(tab, mail);
      try { await run[scenario](tab, c); } catch (error) { if (captures) { fs.mkdirSync(captures, { recursive: true }); await tab.page.screenshot({ path: path.join(captures, `failure-${scenario}.png`) }).catch(() => {}); } throw error; }
      assert.deepEqual(tab.errors, []); await tab.context.close();
    }
    console.log('PASS TestExtMailUXBrowser/' + scenario);
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
