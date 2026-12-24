'use strict';
// Real daemon, shell, session frame, gallery core and panel store. The control
// listener changes only what the deterministic adapter reports.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');

const [base, cookie, control] = process.argv.slice(2);
const captures = process.env.WS_EXT_CHAT_CAPTURES && path.resolve(process.env.WS_EXT_CHAT_CAPTURES);
assert.ok(!captures || captures.startsWith(path.resolve(os.tmpdir()) + path.sep), 'WS_EXT_CHAT_CAPTURES must be inside the system temporary directory');
const referencePage = path.resolve(__dirname, '../../../../ai-docs/assets/mockups/261202/chat-drawer-client/index.html');
// Fixed for every width check: only the host column changes.
const wide = { width: 2560, height: 1000 };
const secret = 'memory-only-draft-7c1e';

// Observes the product from inside each document without changing it: chat API
// calls, delivered events, pending viewport-read debounces and leave listeners.
function instrument() {
  const probe = window.__probe = { calls: [], pending: 0, events: [], sources: 0, settles: new Set(), armed: 0, leave: 0 };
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
    constructor(url, options) {
      super(url, options);
      this.chat = new URL(url, location.href).pathname === '/api/ext/chat/events';
      if (this.chat) probe.sources++;
    }
    addEventListener(type, listener, options) {
      super.addEventListener(type, listener, options);
      if (this.chat) super.addEventListener(type, e => { probe.events.push(type + ' ' + e.data); });
    }
  };
  // Viewport reads settle through one 120ms debounce. Tracking it lets a
  // negative check wait for the debounce itself instead of for elapsed time.
  const nativeSet = window.setTimeout, nativeClear = window.clearTimeout;
  window.setTimeout = function (run, delay, ...args) {
    if (delay !== 120 || typeof run !== 'function') return nativeSet.call(window, run, delay, ...args);
    const id = nativeSet.call(window, () => { probe.settles.delete(id); run(...args); }, delay);
    probe.settles.add(id); probe.armed++;
    return id;
  };
  window.clearTimeout = function (id) { probe.settles.delete(id); nativeClear.call(window, id); };
  const add = window.addEventListener, remove = window.removeEventListener;
  window.addEventListener = function (type) { if (type === 'beforeunload') probe.leave++; return add.apply(this, arguments); };
  window.removeEventListener = function (type) { if (type === 'beforeunload') probe.leave--; return remove.apply(this, arguments); };
}

const ready = () => !!(window.WsCards?.bound() && WsCards.gallery() && window.WsExtChat && !window.wsDashboardBooting);

async function openTab(browser, theme, viewport) {
  const context = await browser.newContext({ viewport, colorScheme: theme, locale: 'en-US', reducedMotion: 'reduce' });
  applyDefaultTimeouts(context);
  await context.addCookies([
    { name: 'ws_dashboard_localhost', value: cookie, url: base, httpOnly: true, sameSite: 'Strict' },
    { name: 'ws_dashboard_theme', value: theme, url: base },
  ]);
  await context.addInitScript(instrument);
  const page = await context.newPage();
  const errors = [], dialogs = [];
  page.on('pageerror', e => errors.push(e.stack || e.message));
  page.on('console', m => { if (m.type() === 'error' && /DockLifecycle|Global docking/.test(m.text())) errors.push(m.text()); });
  const tab = { context, page, errors, dialogs, frame: null };
  tab.enter = async () => {
    await waitUntil('session frame ready', async () => {
      const node = await page.locator('iframe.sframe.on').elementHandle();
      const frame = node && await node.contentFrame();
      if (!frame || frame.isDetached() || !await frame.evaluate(ready).catch(() => false)) return false;
      tab.frame = frame;
      return true;
    });
    return tab.frame;
  };
  await page.goto(base + '/s/livesession', { waitUntil: 'domcontentloaded' });
  await tab.enter();
  return tab;
}

// Page objects for one session frame. A target is a drawer row from the API.
function client(tab) {
  const { page } = tab, frame = () => tab.frame;
  const api = async (url, method = 'GET', body) => {
    const answer = await tab.context.request.fetch(base + url, { method, headers: { Origin: base }, data: body });
    assert.ok(answer.ok(), `${method} ${url}: ${answer.status()} ${await answer.text()}`);
    return answer.status() === 204 ? null : answer.json();
  };
  const act = async (name, query = {}) => {
    const answer = await tab.context.request.post(`${control}/${name}?${new URLSearchParams(query)}`);
    assert.ok(answer.ok(), await answer.text());
  };
  const root = target => frame().locator(`.ec-sheet[data-drawer-id="${target.drawer_id}"]`);
  const card = target => frame().locator('#bgal .gal-global-page').filter({ has: root(target) });
  const cardBar = target => card(target).locator('.bc-hd .bc-acts');
  const cardMenu = target => card(target).locator('.bc-hd .bc-menu');
  const floatBtn = target => cardBar(target).locator('.ec-dock-chrome .ec-float');
  const handle = target => frame().locator(`.ec-handle[data-ext-chat-drawer="${target.drawer_id}"]`);
  const catalog = async () => (await api('/api/gallery/global-panels')).panels;
  const spec = target => ({ kind: target.domain === 'mail' ? 'ext-mail' : 'ext-chat', data: { drawer_id: target.drawer_id } });
  const dot = async target => {
    const panel = (await catalog()).find(p => p.data.drawer_id === target.drawer_id);
    assert.ok(panel, 'no card for ' + target.label);
    return frame().locator(`#bgal .gal-dot.global[data-global="${panel.id}"]`);
  };
  const word = key => frame().evaluate(key => window.wsT(key), 'js.extchat.' + key);
  const c = {
    api, act, root, card, cardBar, cardMenu, floatBtn, handle, catalog, spec, dot,
    composer: target => root(target).locator('.ec-room-slot > .ec-room .ec-compose-text'),
    timeline: target => root(target).locator('.ec-room-slot > .ec-room > .ec-timeline'),
    room: (target, name) => root(target).locator('.ec-sidebar .ec-room-link').filter({ hasText: name }),
    tool: target => frame().locator('#bgal .gal-plus button[data-launch]').filter({ hasText: target.label }),
    async docked(target) {
      await frame().locator(`#bgal .gal-global-page[data-active] .ec-sheet[data-host="global"][data-chrome="card"][data-drawer-id="${target.drawer_id}"]`).waitFor();
    },
    async floating(target) {
      await frame().locator(`#ecdrawer[open] .ec-sheet[data-host="drawer"][data-drawer-id="${target.drawer_id}"] .ec-title`).waitFor();
    },
    async openPicker() {
      await frame().locator('#bgal .gal-dot.empty').click();
      await frame().locator('#bgal .gal-plus[data-active]').waitFor();
      await frame().locator('#bgal .gal-plus .gl-target-btn[data-target="global"]:enabled').press('Enter');
    },
    async pick(target) { await c.openPicker(); await c.tool(target).press('Enter'); await c.docked(target); },
    async activate(target) { await (await dot(target)).click(); await c.docked(target); },
    // Every chat request answered and every armed viewport read fired, twice
    // in a row across frames, so follow-up work has had its turn as well.
    async idle() {
      let calm = 0;
      await waitUntil('extension client idle', async () => {
        const state = await frame().evaluate(async () => {
          await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
          const { pending, settles, calls } = window.__probe;
          return { pending, settles: settles.size, calls: calls.length };
        });
        calm = state.pending || state.settles || state.calls !== c.lastCalls ? 0 : calm + 1;
        c.lastCalls = state.calls;
        return { ok: calm >= 2, detail: JSON.stringify(state) };
      });
    },
    lastCalls: -1,
    mark: () => frame().evaluate(() => window.__probe.calls.length),
    calls: (from, pattern) => frame().evaluate(({ from, source }) => window.__probe.calls.slice(from)
      .filter(call => new RegExp(source).test(call.method + ' ' + call.path)), { from, source: pattern.source }),
    // Resolves after the shared stream delivered this very message.
    // With a subject it is unread mail.
    async deliver(plugin, room, id, ts, mail = {}) {
      const seen = await frame().evaluate(() => window.__probe.events.length);
      await act('message', { plugin, room, id, ts, text: 'Committed ' + id, ...mail });
      await frame().waitForFunction(({ seen, plugin }) =>
        window.__probe.events.slice(seen).some(e => e.startsWith('message.') && e.includes(plugin)), { seen, plugin });
    },
    // The viewport stays fixed. Only the gallery column preference changes.
    async width(target, width) {
      await frame().evaluate(({ id, width }) => {
        const column = WsCards.gallery().getBoundingClientRect().width;
        const current = document.querySelector(`.ec-sheet[data-drawer-id="${id}"]`).getBoundingClientRect().width;
        localStorage.setItem('ws.dashboard.bgal.w', String(Math.round(width + column - current)));
        WsCards.relayout({ syncPrefs: true });
      }, { id: target.drawer_id, width });
      await frame().waitForFunction(({ id, width }) => {
        const node = document.querySelector(`.ec-sheet[data-drawer-id="${id}"]`);
        return Math.round(node.getBoundingClientRect().width) === width && node.dataset.width === String(width);
      }, { id: target.drawer_id, width });
      assert.equal(await frame().evaluate(() => window.innerWidth), wide.width, 'the viewport never changes');
    },
    button: async (host, key) => host.getByRole('button', { name: await word(key), exact: true }),
    dirty: () => page.evaluate(() => window.ExtDockHub.hasUnsavedDrafts()),
    closeReady: () => page.evaluate(() => window.wsNativeCloseReady()),
  };
  return c;
}

// The Mail view of one target. Its panes, folders and drafts replace the Chat room parts above.
function mailbox(c, target) {
  const $ = selector => c.root(target).locator(selector), scope = new URLSearchParams({ plugin_id: target.plugin_id, workspace_id: target.workspace_ext_id });
  const drafts = async () => (await c.api('/api/ext/chat/mail/drafts?' + scope)).drafts || [];
  const m = {
    $, drafts,
    row: id => $(`.em-tree-row-group[data-thread="${id}"] .em-mail-row-table, .em-tree-row-group[data-thread="${id}"] .em-mail-row-card`),
    message: id => $(`.em-reader-pane .em-msg-thread-item[data-message="${id}"] .em-msg-card.expanded`),
    async open(id) { await m.row(id).locator('.em-cell-subj-text').click(); await m.message(id).waitFor(); },
    // Below 1280px the folders open over the list, and picking one closes them.
    async folders() { if (await $('.em-shell').getAttribute('data-bp') !== 'wide' && !await $('.em-sidebar-scrim.open').count()) await $('.em-sidebar-toggle').click(); await $('.em-folder-row[data-folder="inbox"]').waitFor(); },
    async folder(id) { await m.folders(); await $(`.em-folder-row[data-folder="${id}"] .em-folder-btn`).click(); },
    // Looked up on use, because a reload replaces the frame.
    get panel() { return $('.em-draft-composer-panel'); }, get body() { return $('.em-comp-body-area'); }, get tabs() { return $('.em-draft-tab'); },
    field: name => $('.em-draft-composer-panel .em-comp-field').nth(['to', 'cc', 'bcc', 'subject'].indexOf(name)).locator('input'),
    async expand() { await m.tabs.first().locator('.em-draft-tab-main').click(); await m.panel.waitFor(); await waitUntil('draft loaded', () => m.body.evaluate(n => !n.readOnly)); },
    async minimize() { await $('.em-comp-minimize-btn').click(); await m.panel.waitFor({ state: 'hidden' }); },
    text: async () => [await m.body.inputValue(), await m.field('subject').inputValue()],
    async saved(check) {
      await waitUntil('Mail draft saved', async () => { const all = await drafts(); return { ok: all.length === 1 && check(all[0]), detail: JSON.stringify(all) }; });
      await waitUntil('Mail guard released', async () => !await c.dirty());
    },
  };
  return m;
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

const pass = message => console.log('PASS', message);
const horizontallyFits = node => node.scrollWidth <= node.clientWidth;

async function exercise(browser, drawers) {
  const { chat, mail, second } = drawers;
  const tab = await openTab(browser, 'dark', wide), { page } = tab, c = client(tab);
  let { frame } = tab;
  await frame.evaluate(() => WsCards.open('scratchpad', { title: 'Session notes', text: '' }).pin(true));
  const sessionDot = () => frame.locator('#bgal .gal-dot.page').first();
  const owners = () => frame.evaluate(() => [...document.querySelectorAll('.ec-sheet[data-drawer-id]')].map(n => n.dataset.drawerId).sort());
  const identities = async () => (await c.catalog()).map(({ kind, data }) => ({ kind, data }));
  const ids = async () => (await c.catalog()).map(p => p.id);

  // --- picker, single ownership and simultaneous targets -----------------------
  await c.pick(chat);
  assert.deepEqual(await identities(), [c.spec(chat)], 'the card stores its canonical identity only');
  await c.width(chat, 700);
  const [chatPanel] = await ids();
  await c.pick(chat);
  assert.deepEqual(await ids(), [chatPanel], 'a repeated pick focuses the existing card');
  await sessionDot().click();
  assert.equal(await frame.evaluate(() => WsCards.activeGlobal()), null);
  await c.handle(chat).click(); await c.docked(chat);
  assert.deepEqual(await ids(), [chatPanel], 'the top handle reveals the docked card');
  assert.equal(await frame.locator('#ecdrawer[open]').count(), 0, 'a docked target never opens a second view');

  await c.handle(mail).click(); await c.floating(mail);
  await c.root(mail).locator('.ec-dock').click(); await c.docked(mail);
  await frame.locator('#ecdrawer[open]').waitFor({ state: 'detached' });
  await c.pick(second);
  assert.deepEqual(await identities(), [chat, mail, second].map(c.spec), 'one card per target');
  assert.deepEqual(await owners(), [chat, mail, second].map(d => d.drawer_id).sort());
  await c.activate(chat); await c.idle();
  const shape = await frame.evaluate(() => ({
    sheets: document.querySelectorAll('#ecdrawer').length, sources: window.__probe.sources,
    duplicates: [...document.querySelectorAll('[id]')].map(n => n.id).filter((id, i, all) => id.startsWith('ec') && all.indexOf(id) !== i),
  }));
  assert.deepEqual(shape, { sheets: 1, sources: 1, duplicates: [] }, 'one sheet and one event stream for every target');
  // Capability tabs do not change what a card is.
  await c.root(chat).locator('.ec-nav[data-tab="mail"]').click(); await mailbox(c, chat).row('mail').waitFor();
  assert.deepEqual(await identities(), [chat, mail, second].map(c.spec));
  await c.root(chat).locator('.ec-nav[data-tab="chat"]').click(); await c.timeline(chat).waitFor();
  pass('picker, focus-existing, three simultaneous targets, one stream');

  // --- docked bar, unified card menu, hold-to-confirm, and undock cleanup -----
  await c.activate(chat);
  await c.width(chat, 700);
  await c.idle();
  assert.equal(await c.root(chat).locator('.ec-title').isHidden(), true, 'docked inner title is hidden');
  assert.equal(await c.root(chat).locator('.ec-header').isHidden(), true, 'docked inner header is hidden');
  assert.equal(await c.card(chat).locator('.bc-hd .bc-kind').isHidden(), true, 'docked card kind label is hidden');
  const barSummary = await c.cardBar(chat).evaluate(bar => {
    const chrome = bar.querySelector('.ec-dock-chrome');
    const children = chrome ? [...chrome.children].map(el => el.className) : [];
    const head = bar.closest('.bc-hd');
    return {
      chromeCount: bar.querySelectorAll('.ec-dock-chrome').length,
      childCount: children.length,
      hasStatus: !!(chrome && chrome.querySelector('.ec-live, .ec-status')),
      hasFloat: !!(chrome && chrome.querySelector('.ec-float')),
      hasOverflow: !!head.querySelector('.ec-overflow'),
      hasWorkspace: !!head.querySelector('select, .ec-workspace'),
      hasBell: !!head.querySelector('.ec-bell'),
    };
  });
  assert.deepEqual(barSummary, {
    chromeCount: 1, childCount: 2, hasStatus: true, hasFloat: true,
    hasOverflow: false, hasWorkspace: false, hasBell: false,
  }, 'docked card bar holds only status and .ec-float');

  const openMenu = frame.locator('.lmenu.gal-card-menu');
  await c.cardMenu(chat).click();
  await openMenu.waitFor();
  const menuLayout = await openMenu.evaluate(menu => [...menu.children].map(el =>
    el.getAttribute('role') === 'separator' ? '---' : (el.dataset.act || el.tagName.toLowerCase())));
  const sepIndex = menuLayout.indexOf('---');
  assert.ok(sepIndex > 0 && sepIndex < menuLayout.length - 1, 'menu separates extension and gallery items: ' + JSON.stringify(menuLayout));
  assert.deepEqual(menuLayout.slice(0, sepIndex), ['rename', 'refresh', 'capabilities', 'notices', 'remove-drawer'], 'extension items appear before separator');
  assert.deepEqual(menuLayout.slice(sepIndex + 1), ['remove'], 'gallery items appear after separator');
  if (captures) {
    fs.mkdirSync(captures, { recursive: true });
    await page.screenshot({ path: path.join(captures, 'docked-menu.png') });
    console.log('CAPTURE docked-menu.png');
  }
  const removeDrawerBtn = openMenu.locator('[data-act="remove-drawer"]');
  const holdStyle = await removeDrawerBtn.evaluate(btn => {
    const s = getComputedStyle(btn), before = getComputedStyle(btn, '::before');
    return {
      isHold: btn.classList.contains('d-hold-btn'),
      isDanger: btn.classList.contains('danger'),
      hasTitle: !!btn.title,
      position: s.position,
      overflow: s.overflow,
      beforeContent: before.content,
      beforePointerEvents: before.pointerEvents,
      beforeBg: before.backgroundColor,
    };
  });
  assert.equal(holdStyle.isHold, true, 'remove-drawer has d-hold-btn class');
  assert.equal(holdStyle.isDanger, true, 'remove-drawer has danger class');
  assert.equal(holdStyle.hasTitle, true, 'remove-drawer has hold hint title');
  assert.equal(holdStyle.position, 'relative', 'hold button uses relative positioning');
  assert.equal(holdStyle.overflow, 'hidden', 'hold button clips progress fill');
  assert.equal(holdStyle.beforeContent, '""', 'hold button defines ::before progress layer');
  assert.equal(holdStyle.beforePointerEvents, 'none', 'hold progress layer ignores pointers');
  assert.notEqual(holdStyle.beforeBg, 'rgba(0, 0, 0, 0)', 'hold progress layer has a fill color');
  await removeDrawerBtn.click();
  await c.idle();
  assert.equal((await c.catalog()).some(p => p.data.drawer_id === chat.drawer_id), true, 'plain click on remove-drawer does not remove the card');
  assert.equal((await c.api('/api/ext/chat/drawers')).drawers.some(d => d.drawer_id === chat.drawer_id), true, 'plain click on remove-drawer does not remove the drawer');
  await page.keyboard.press('Escape');
  await openMenu.waitFor({ state: 'detached' });

  // Focus stays on .ec-float during the move to floating, and undocking strips
  // .ec-dock-chrome and extension menu items from the card before removal.
  const [chatPanelId] = await ids();
  const cardById = frame.locator(`#bgal .gal-global-page[data-global="${chatPanelId}"]`);
  const floatButton = c.floatBtn(chat);
  await floatButton.focus();
  const removeGate = await gate(page, 'POST', '**/api/gallery/global-panels');
  await floatButton.evaluate(btn => {
    window.__floatFocus = [];
    const obs = new MutationObserver(() => {
      window.__floatFocus.push({
        disabled: btn.disabled,
        ariaDisabled: btn.getAttribute('aria-disabled'),
        focused: document.activeElement === btn,
        connected: btn.isConnected,
      });
      obs.disconnect();
    });
    obs.observe(btn, { attributes: true, attributeFilter: ['aria-disabled'] });
  });
  await floatButton.press('Enter');
  await removeGate.arrived();
  await c.floating(chat);
  const focusDuringMove = await frame.evaluate(() => window.__floatFocus);
  assert.deepEqual(focusDuringMove, [{ disabled: false, ariaDisabled: 'true', focused: true, connected: true }], '.ec-float stays enabled, connected and focused while starting the move');
  assert.equal(await cardById.locator('.ec-dock-chrome').count(), 0, 'undocked card has no .ec-dock-chrome left');
  assert.equal(await cardById.locator('.bc-hd .bc-kind').isHidden(), false, 'undocked card restores its kind label');
  assert.equal(await c.root(chat).locator('.ec-header .ec-overflow').isVisible(), true, 'floating drawer keeps .ec-overflow');
  assert.equal(await c.root(chat).locator('.ec-header .ec-bell').isVisible(), true, 'floating drawer keeps .ec-bell');
  await c.timeline(chat).waitFor();
  if (captures) {
    await page.screenshot({ path: path.join(captures, 'floating-drawer.png') });
    console.log('CAPTURE floating-drawer.png');
  }
  // Close the floating drawer so it uncovers the card bar while the remove POST
  // is still held, allowing a real pointer click on the undocked card menu.
  await c.root(chat).locator('.ec-close').click();
  await frame.locator('#ecdrawer[open]').waitFor({ state: 'detached' });
  const undockedMenuBtn = cardById.locator('.bc-hd .bc-menu');
  assert.equal(await undockedMenuBtn.isHidden(), false, 'undocked card menu button remains visible');
  assert.equal(await undockedMenuBtn.isEnabled(), true, 'undocked card menu button remains enabled');
  await undockedMenuBtn.click();
  await openMenu.waitFor();
  const undockedMenu = await openMenu.evaluate(menu => [...menu.children].map(el =>
    el.getAttribute('role') === 'separator' ? '---' : (el.dataset.act || el.tagName.toLowerCase())));
  assert.deepEqual(undockedMenu, ['remove'], 'undocked card menu no longer lists extension items');
  await page.keyboard.press('Escape');
  await openMenu.waitFor({ state: 'detached' });
  await removeGate.release();
  await waitUntil('card removed after float', async () => (await c.catalog()).every(p => p.id !== chatPanelId));
  await c.handle(chat).click();
  await c.floating(chat);
  await c.root(chat).locator('.ec-dock').click();
  await c.docked(chat);
  await c.idle();
  pass('docked bar, unified menu, hold remove-drawer, float focus, and undock cleanup');

  // --- live Dock/Float moves ---------------------------------------------------
  await c.room(chat, '# history').click();
  await c.timeline(chat).locator('[data-message="history-65"]').waitFor(); await c.idle();
  await c.composer(chat).fill('Keep this draft');
  await c.composer(chat).evaluate(n => n.setSelectionRange(2, 9, 'backward'));
  assert.equal(await c.timeline(chat).evaluate(n => { n.scrollTop = 300; return n.scrollTop; }), 300);
  await c.idle();
  const live = await c.root(chat).evaluateHandle(node => ({ node, composer: node.querySelector('.ec-compose-text'), timeline: node.querySelector('.ec-timeline') }));
  // Samples the leave guard whenever the move touches the document.
  const move = (name, target) => frame.evaluate(async ({ name, spec }) => {
    const seen = [], sample = () => { seen.push(window.top.ExtDockHub?.hasUnsavedDrafts()); };
    const observer = new MutationObserver(sample); observer.observe(document.body, { childList: true, subtree: true });
    sample(); const ok = await WsCards[name](spec); sample(); observer.disconnect();
    return { ok, guarded: seen.every(dirty => dirty === true) };
  }, { name, spec: c.spec(target) });
  const kept = async mode => {
    const state = await live.evaluate(({ node, composer, timeline }) => ({
      host: node.isConnected ? node.dataset.host : 'detached', same: node.contains(composer) && node.contains(timeline),
      focused: document.activeElement === composer, draft: composer.value,
      selection: [composer.selectionStart, composer.selectionEnd, composer.selectionDirection], scroll: timeline.scrollTop,
      room: node.querySelector('.ec-room-link.active strong')?.textContent,
    }));
    assert.deepEqual(state, { host: mode, same: true, focused: true, draft: 'Keep this draft', selection: [2, 9, 'backward'], scroll: 300, room: '# history' });
  };
  for (let round = 0; round < 2; round++) {
    assert.deepEqual(await move('floatGlobal', chat), { ok: true, guarded: true });
    await c.floating(chat); await c.idle(); await kept('drawer');
    assert.deepEqual(await identities(), [mail, second].map(c.spec), 'Float removes the saved card');
    assert.deepEqual(await move('dockGlobal', chat), { ok: true, guarded: true });
    await c.docked(chat); await c.idle(); await kept('global');
    assert.equal((await identities()).length, 3);
  }
  // The same moves through the header controls, which must not strand focus.
  for (const [control, arrived] of [['float', 'floating'], ['dock', 'docked']]) {
    const trigger = control === 'float' ? c.floatBtn(chat) : c.root(chat).locator('.ec-dock');
    await trigger.press('Enter'); await c[arrived](chat); await c.idle();
    assert.equal(await live.evaluate(({ node, composer, timeline }) => node.isConnected && composer.value === 'Keep this draft' && timeline.scrollTop === 300), true);
    assert.equal(await live.evaluate(({ node }) => node.contains(document.activeElement)), true, `the ${control} button keeps keyboard focus in the client`);
  }
  pass('Dock/Float keep the live root, focus, selection, scroll, room and guard');

  // --- IME composition vetoes a move -------------------------------------------
  await c.composer(chat).fill(''); await c.composer(chat).focus();
  const input = await tab.context.newCDPSession(page);
  await input.send('Input.imeSetComposition', { text: '한', selectionStart: 1, selectionEnd: 1 });
  await frame.waitForFunction(id => document.querySelector(`.ec-sheet[data-drawer-id="${id}"] .ec-compose-text`).value === '한', chat.drawer_id);
  assert.equal(await frame.evaluate(spec => WsCards.floatGlobal(spec), c.spec(chat)), false, 'a composition blocks the move');
  assert.equal(await c.root(chat).getAttribute('data-host'), 'global');
  assert.equal(await live.evaluate(({ composer }) => document.activeElement === composer), true);
  await input.send('Input.insertText', { text: '한글' });
  assert.equal(await c.composer(chat).inputValue(), '한글');
  assert.equal(await frame.evaluate(spec => WsCards.floatGlobal(spec), c.spec(chat)), true, 'the move works once composition ends');
  await c.floating(chat);
  assert.equal(await c.composer(chat).inputValue(), '한글');
  assert.equal(await frame.evaluate(spec => WsCards.dockGlobal(spec), c.spec(chat)), true);
  await c.docked(chat); await input.detach(); await live.dispose();
  await c.composer(chat).fill('');
  pass('IME composition survives and blocks Dock/Float');

  // --- read gating and hidden cards --------------------------------------------
  const reads = async (from, room) => (await c.calls(from, /mark-read$/)).filter(r => r.path.includes(`/conversations/${room}/`));
  await c.room(chat, '# release-ops').click();
  await c.timeline(chat).locator('[data-message="unsafe"]').waitFor(); await c.idle();
  const watch = target => c.root(target).evaluate(node => {
    window.__watch?.observer.disconnect();
    const state = window.__watch = { seen: [] };
    state.note = records => { for (const r of records) state.seen.push([r.type, r.attributeName, r.target.className || r.target.nodeName, [...r.addedNodes].map(n => n.textContent).join('|').slice(0, 80)].join(' ')); };
    state.observer = new MutationObserver(state.note);
    state.observer.observe(node, { childList: true, subtree: true, attributes: true, characterData: true });
  });
  const churn = () => frame.evaluate(() => { window.__watch.note(window.__watch.observer.takeRecords()); return window.__watch.seen; });
  const visibleRead = async (id, ts) => {
    const from = await c.mark();
    await c.deliver('lv4', 'c', id, ts);
    await c.timeline(chat).locator(`[data-message="${id}"]`).waitFor();
    await c.timeline(chat).evaluate(n => { n.scrollTop = n.scrollHeight; });
    await waitUntil('visible read of ' + id, async () => (await reads(from, 'c')).some(r => r.body.includes(id)));
  };
  await visibleRead('seen-1', 1000);
  assert.ok(await frame.evaluate(() => window.__probe.armed) > 0, 'the read debounce is observable');
  const gated = async (label, id, ts, hide, show) => {
    await hide(); await c.idle(); await watch(chat);
    const from = await c.mark();
    await c.deliver('lv4', 'c', id, ts); await c.idle();
    assert.deepEqual(await reads(from, 'c'), [], label + ' settles no read');
    assert.deepEqual(await c.calls(from, /^GET .*\/conversations\/c\/messages$/), [], label + ' loads nothing');
    assert.deepEqual(await churn(), [], label + ' leaves the DOM alone');
    await show();
    await c.timeline(chat).locator(`[data-message="${id}"]`).waitFor();
    await c.timeline(chat).evaluate(n => { n.scrollTop = n.scrollHeight; });
    await waitUntil(label + ' catches up', async () => (await reads(from, 'c')).some(r => r.body.includes(id)));
  };
  await gated('another card', 'gate-card', 1001, () => c.activate(mail), () => c.activate(chat));
  await gated('the session page', 'gate-session', 1002, async () => { await sessionDot().click(); }, () => c.activate(chat));
  // The shell pauses a frame it hides through this attribute and event.
  const pause = paused => frame.evaluate(paused => {
    document.documentElement.toggleAttribute('data-animation-paused', paused);
    document.dispatchEvent(new CustomEvent('ws-page-visibility'));
  }, paused);
  await gated('a paused shell frame', 'gate-shell', 1003, () => pause(true), () => pause(false));
  pass('hidden cards, session pages and paused frames settle no reads and do no work');

  // Mail settles its selected body only while that body is on screen.
  const m = mailbox(c, mail), mailReads = async from => (await c.calls(from, /^POST .*mark-read$/)).filter(r => /\/conversations\/inbox\/|\/mail\//.test(r.path));
  await c.activate(mail); await m.folder('inbox'); await m.open('mail'); await c.idle();
  await c.activate(chat); await c.idle();
  let from = await c.mark();
  await c.deliver('lv4', 'inbox', 'mail-hidden', 2000, { subject: 'Arrived while hidden' }); await c.idle();
  assert.deepEqual(await mailReads(from), [], 'hidden Mail settles no read');
  await c.activate(mail);
  await m.row('mail-hidden').waitFor(); await c.idle();
  assert.deepEqual(await mailReads(from), [], 'a listed but unselected mail stays unread');
  assert.equal(await m.row('mail-hidden').evaluate(n => n.classList.contains('unread')), true);
  await m.open('mail-hidden');
  await waitUntil('selected mail body read', async () => (await mailReads(from)).some(r => r.body.includes('mail-hidden')));
  // The archive goes on reporting it as unread. What was read here stays read through a refresh.
  const unread = id => m.row(id).evaluate(n => n.classList.contains('unread')), hiddenReads = async () => (await mailReads(from)).filter(r => r.body.includes('mail-hidden')).length;
  await c.idle(); assert.equal(await unread('mail-hidden'), false, 'the selected mail is read once its position was accepted');
  const refreshed = await c.mark(); await m.$('.em-tb-refresh').click();
  await waitUntil('explicit refresh reads the rows again', async () => (await c.calls(refreshed, /^GET .*\/mail\/threads$/)).length > 0); await c.idle();
  const archived = (await c.api('/api/ext/chat/mail/threads?' + new URLSearchParams({ plugin_id: mail.plugin_id, workspace_id: mail.workspace_ext_id, folder_ext_id: 'inbox' }))).threads.find(t => t.thread_id === 'mail-hidden');
  assert.equal(archived.unread_count, 1, 'the archive itself never learned of the read');
  assert.equal(await unread('mail-hidden'), false, 'a refresh keeps the read'); assert.equal(await hiddenReads(), 1, 'one read is reported once');
  // An open composer covers the reader, so a body under it is not seen either.
  await c.deliver('lv4', 'inbox', 'mail-covered', 2001, { subject: 'Arrived under the composer' }); await m.row('mail-covered').waitFor();
  await m.folders(); await m.$('.em-compose-btn').click(); await m.panel.waitFor(); await waitUntil('draft loaded', () => m.body.evaluate(n => !n.readOnly)); await c.idle();
  from = await c.mark(); await m.row('mail-covered').locator('.em-cell-subj-text').evaluate(n => n.click()); await m.message('mail-covered').waitFor({ state: 'attached' }); await c.idle();
  assert.deepEqual(await mailReads(from), [], 'a body under the composer settles no read');
  await m.minimize(); await waitUntil('uncovered mail body read', async () => (await mailReads(from)).some(r => r.body.includes('mail-covered')));
  pass('Mail reads follow the selected visible body');

  // --- container widths in one fixed viewport ----------------------------------
  await c.activate(chat);
  const panes = () => c.root(chat).evaluate(node => {
    const shown = s => { const n = node.querySelector(s); return !!n && n.getClientRects().length > 0; };
    return { rooms: shown('.ec-sidebar'), timeline: shown('.ec-room-slot .ec-timeline'), back: shown('.ec-back'), mode: node.dataset.detailMode };
  });
  await c.composer(chat).fill('Survives resizing');
  for (const width of [360, 480]) {
    await c.width(chat, width);
    assert.deepEqual(await panes(), { rooms: false, timeline: true, back: true, mode: 'overlay' }, 'a draft keeps its timeline on screen');
    assert.equal(await c.root(chat).locator('.ec-main').evaluate(horizontallyFits), true);
    await c.root(chat).locator('.ec-back').press('Enter');
    assert.deepEqual(await panes(), { rooms: true, timeline: false, back: false, mode: 'overlay' });
    assert.equal(await c.room(chat, '# release-ops').evaluate(n => n === document.activeElement), true, 'Back moves focus to the open room');
    await c.idle(); from = await c.mark();
    await c.deliver('lv4', 'c', 'narrow-' + width, 3000 + width); await c.idle();
    assert.deepEqual(await reads(from, 'c'), [], 'the room list alone reads nothing');
    await c.room(chat, '# release-ops').press('Enter');
    assert.deepEqual(await panes(), { rooms: false, timeline: true, back: true, mode: 'overlay' });
    await c.timeline(chat).locator(`[data-message="narrow-${width}"]`).waitFor();
    await c.timeline(chat).evaluate(n => { n.scrollTop = n.scrollHeight; });
    await waitUntil('opened timeline read', async () => (await reads(from, 'c')).some(r => r.body.includes('narrow-' + width)));
  }
  await c.width(chat, 640);
  assert.deepEqual(await panes(), { rooms: true, timeline: true, back: false, mode: 'overlay' }, 'compact keeps both panes');
  await c.timeline(chat).evaluate(n => { n.scrollTop = 0; });
  const rootMessage = c.timeline(chat).locator('[data-message="root"]');
  await rootMessage.hover(); await (await c.button(rootMessage, 'thread')).click();
  const thread = c.root(chat).locator('.ec-thread');
  await thread.locator('[data-message="thread"]').waitFor();
  await c.width(chat, 1100);
  assert.equal((await panes()).mode, 'split');
  const [detail, main] = [await thread.boundingBox(), await c.timeline(chat).boundingBox()];
  assert.ok(detail.x >= main.x + main.width - 1, 'a wide card puts the thread beside the timeline');
  await thread.locator('.ec-detail-close').click();
  assert.equal(await c.composer(chat).inputValue(), 'Survives resizing');
  await c.composer(chat).fill('');

  await c.activate(mail);
  await m.expand();
  const written = ['Mail survives resizing', 'Width check'];
  await m.field('to').fill('team@example.dev'); await m.field('subject').fill(written[1]); await m.body.fill(written[0]);
  await m.saved(d => d.subject === written[1] && d.to_count === 1);
  for (const width of [640, 900, 1280, 360]) {
    await c.width(mail, width);
    const bp = width < 720 ? 'compact' : width < 1280 ? 'medium' : 'wide', density = width < 720 ? 'compact' : width < 960 ? 'medium' : 'wide', side = width >= 1280;
    await m.$(`.em-shell[data-bp="${bp}"][data-row-density="${density}"] .em-mail-workspace[data-layout="${side ? 'split-right' : 'split-bottom'}"]`).waitFor(); await c.idle();
    // Both panes stay on screen at every width, and nothing scrolls sideways.
    const layout = await c.root(mail).evaluate((node, side) => {
      const box = s => node.querySelector(s).getBoundingClientRect(), outer = node.getBoundingClientRect(), slack = 1;
      const [list, reader, panel, strip] = ['.em-list-pane', '.em-reader-pane', '.em-draft-composer-panel', '.em-draft-dock'].map(box);
      return {
        inside: [list, reader, panel, strip].every(r => r.width > 0 && r.height > 0 && r.left >= outer.left - slack && r.right <= outer.right + slack && r.bottom <= outer.bottom + slack),
        ordered: side ? list.right <= reader.left + slack : list.bottom <= reader.top + slack,
        docked: panel.bottom <= strip.top + slack,
        drill: node.querySelectorAll('.ec-back,[data-chat-pane]').length,
        sideways: ['.ec-sheet', '.em-shell', '.em-mail-workspace', '.em-list-scroll', '.em-reader-scroll', '.em-draft-composer-panel', '.em-composer-form'].filter(s => { const n = node.matches(s) ? node : node.querySelector(s); return n.scrollWidth > n.clientWidth + slack; }),
      };
    }, side);
    assert.deepEqual(layout, { inside: true, ordered: true, docked: true, drill: 0, sideways: [] }, 'Mail at ' + width);
    assert.deepEqual(await m.text(), written, 'the draft at ' + width);
    assert.equal(await m.$('.em-view-seg button[data-layout="split-right"]').isVisible(), side, 'side by side is offered from 1280px');
  }
  // Still at 360px. A trial click scrolls to the control and checks that it receives the pointer.
  for (const control of [m.field('subject'), m.body, m.$('.em-comp-attach-btn'), m.$('.em-comp-send-btn'), m.$('.em-comp-minimize-btn'), c.floatBtn(mail)]) await control.click({ trial: true });
  await m.minimize();
  for (const control of [m.$('.em-sidebar-toggle'), m.row('mail'), m.$('.em-reader-pane .em-msg-reply').first(), m.$('.em-view-seg button[data-layout="list-only"]'), m.$('.em-draft-expand-btn')]) await control.click({ trial: true });
  await m.folders(); await m.$('.em-folder-row[data-folder="a-sent"] .em-folder-btn').click({ trial: true }); await m.$('.em-folder-row[data-folder="inbox"] .em-folder-btn').click();
  // Another tab and another host keep the opened mail and the draft.
  await c.width(mail, 700); await c.idle(); from = await c.mark();
  await c.root(mail).locator('.ec-nav[data-tab="chat"]').click(); await c.timeline(mail).waitFor();
  await c.root(mail).locator('.ec-nav[data-tab="mail"]').click(); await m.message('mail-covered').waitFor();
  assert.equal(await frame.evaluate(spec => WsCards.floatGlobal(spec), c.spec(mail)), true); await c.floating(mail); await m.message('mail-covered').waitFor();
  assert.equal(await frame.evaluate(spec => WsCards.dockGlobal(spec), c.spec(mail)), true); await c.docked(mail); await m.message('mail-covered').waitFor();
  await c.idle(); assert.deepEqual([await unread('mail-hidden'), await unread('mail-covered')], [false, false], 'read mails stay read in a rebuilt view'); assert.deepEqual(await mailReads(from), [], 'and are not reported again');
  await m.expand(); assert.deepEqual(await m.text(), written, 'the draft returns with its view'); await c.idle();
  pass('Chat 360/480/640/1100 and Mail 360/640/900/1280 in a fixed viewport');

  // --- leave guard and native close --------------------------------------------
  // Chat drafts live in memory, so they guard as long as they exist. Mail
  // drafts are stored, so only work the server has not acknowledged guards.
  assert.deepEqual([await c.dirty(), await c.closeReady()], [false, true], 'a stored Mail draft holds nothing back');
  const held = await gate(page, 'PATCH', '**/api/ext/chat/mail/drafts/*');
  await m.field('subject').fill('Width check, edited');
  assert.deepEqual([await c.dirty(), await c.closeReady()], [true, false], 'an edit to the Mail heading alone guards');
  await held.arrived(); await c.activate(second);
  assert.deepEqual([await c.dirty(), await c.closeReady()], [true, false], 'a hidden card still guards its unacknowledged edit');
  await held.release(); await m.saved(d => d.subject === 'Width check, edited');
  assert.equal(await c.closeReady(), true, 'an acknowledged edit releases native close');
  await c.activate(chat); await c.composer(chat).fill('Unsent'); await c.activate(second);
  assert.deepEqual([await c.dirty(), await c.closeReady()], [true, false], 'a hidden card still guards its Chat draft');
  await c.activate(chat); await c.composer(chat).fill('');
  assert.deepEqual([await c.dirty(), await c.closeReady()], [false, true], 'clean targets release native close');
  await c.activate(chat); await c.composer(chat).fill(secret);
  await c.handle(second).click(); await c.docked(second);
  const stored = async () => {
    const dump = () => JSON.stringify([{ ...localStorage }, { ...sessionStorage }]);
    return [await page.evaluate(dump), await frame.evaluate(dump), JSON.stringify(await c.catalog())].some(s => s.includes(secret));
  };
  assert.equal(await stored(), false, 'a draft never reaches storage or the panel record');
  const leaving = page.waitForEvent('dialog');
  await page.close({ runBeforeUnload: true });
  const prompt = await leaving;
  assert.equal(prompt.type(), 'beforeunload'); await prompt.dismiss();
  assert.equal(page.isClosed(), false);
  await c.activate(chat);
  assert.equal(await c.composer(chat).inputValue(), secret, 'cancelling the leave keeps the draft');
  pass('leave guard covers Chat drafts and unacknowledged Mail edits, hidden or not, and survives cancellation');

  // --- service churn -----------------------------------------------------------
  const before = await c.catalog();
  await c.act('availability', { plugin: 'lv4', status: 'stopped' });
  await frame.locator('#bgal .gal-global-page[data-active] .gal-global-unavail').waitFor();
  assert.deepEqual(await c.catalog(), before, 'a stopped service keeps its cards');
  assert.equal(await c.dirty(), true, 'its draft stays guarded');
  await c.openPicker();
  assert.deepEqual([await c.tool(chat).count(), await c.tool(mail).count(), await c.tool(second).count()], [0, 0, 1]);
  await (await c.dot(chat)).click();
  await frame.locator('#bgal .gal-global-page[data-active] .gal-global-unavail').waitFor();
  await c.act('availability', { plugin: 'lv4', status: 'ready' });
  await c.docked(chat); await c.composer(chat).waitFor();
  assert.equal(await c.composer(chat).inputValue(), secret, 'the draft returns with the service');
  assert.deepEqual(await c.catalog(), before);
  assert.deepEqual([await c.tool(chat).count(), await c.tool(mail).count()], [1, 1]);
  assert.equal((await owners()).length, 3);
  pass('availability churn keeps cards and drafts');

  // --- full reload -------------------------------------------------------------
  const accepted = page.waitForEvent('dialog').then(async d => { assert.equal(d.type(), 'beforeunload'); await d.accept(); });
  await Promise.all([accepted, page.reload({ waitUntil: 'domcontentloaded' })]);
  frame = await tab.enter();
  await c.activate(chat); await c.composer(chat).waitFor(); await c.idle();
  assert.deepEqual(await c.catalog(), before, 'reload restores the saved cards');
  assert.equal(await c.composer(chat).inputValue(), '', 'a Chat draft ends with the document');
  assert.equal(await stored(), false);
  assert.equal(await c.dirty(), false); assert.equal(await c.closeReady(), true);
  assert.equal(await frame.evaluate(() => window.__probe.sources), 1);
  await c.activate(mail); await m.tabs.first().waitFor(); assert.equal(await m.tabs.count(), 1); await m.expand();
  assert.deepEqual(await m.text(), [written[0], 'Width check, edited'], 'a stored Mail draft outlives the document');
  assert.equal(await c.dirty(), false); await c.idle();
  let prompted = false; page.once('dialog', d => { prompted = true; void d.accept(); });
  await page.reload({ waitUntil: 'domcontentloaded' }); frame = await tab.enter();
  assert.equal(prompted, false, 'a clean page leaves without a prompt');
  pass('reload restores canonical cards and stored Mail drafts, and no transient state');

  // --- removal and teardown ----------------------------------------------------
  await c.activate(mail);
  await frame.locator('#bgal .gal-global-page[data-active] .bc-close').click();
  await waitUntil('Mail card removed', async () => (await c.catalog()).length === 2);
  await c.root(mail).waitFor({ state: 'detached' });
  await c.handle(mail).click(); await c.floating(mail);
  assert.equal((await c.catalog()).length, 2, 'a removed target opens in the drawer again');
  await c.root(mail).locator('.ec-close').click(); await frame.locator('#ecdrawer[open]').waitFor({ state: 'detached' });
  const guarded = await page.evaluate(() => ({ hub: !!window.ExtDockHub, leave: window.__probe.leave }));
  assert.equal(guarded.hub, true);
  await page.evaluate(() => document.querySelector('iframe.sframe.on').remove());
  await page.waitForFunction(() => !window.ExtDockHub);
  assert.equal(await page.evaluate(() => window.__probe.leave), guarded.leave - 1, 'the last frame takes its leave listener with it');
  assert.deepEqual(tab.errors, []);
  await tab.context.close();
  pass('card removal and frame teardown release the guard');
}

async function standalone(browser, { second }) {
  // A session document without the shell guards its own window.
  const tab = await openTab(browser, 'dark', wide);
  const page = await tab.context.newPage();
  // A framed page opened on its own returns to the shell, so drop that mark.
  await page.route('**/s/livesession?frame=1', async route => {
    const response = await route.fetch(), html = await response.text(), body = html.replace(' data-frame="1"', '');
    assert.notEqual(body, html); await route.fulfill({ response, body });
  });
  await page.goto(base + '/s/livesession?frame=1', { waitUntil: 'domcontentloaded' });
  await page.waitForFunction(ready);
  tab.frame = page.mainFrame();
  const alone = client({ ...tab, page });
  // The scenario left this target docked. Two panes keep the composer in view.
  await alone.handle(second).click(); await alone.docked(second); await alone.width(second, 700);
  await alone.composer(second).waitFor();
  assert.equal(await alone.closeReady(), true);
  await alone.composer(second).fill('Standalone draft');
  assert.equal(await alone.dirty(), true); assert.equal(await alone.closeReady(), false);
  await alone.composer(second).fill('');
  assert.equal(await alone.closeReady(), true);
  await tab.context.close();
  pass('a document without the shell guards itself');
}

// Real clicks on the top strip beside the centred shell search box.
async function strip(browser, drawers) {
  const targets = [drawers.chat, drawers.mail, drawers.second];
  for (const width of [1280, 1440, 1600]) {
    const tab = await openTab(browser, 'dark', { width, height: 1000 }), c = client(tab), { page, frame } = tab;
    await c.handle(drawers.second).waitFor(); await c.idle();
    const row = frame.locator('#tkhandles'), add = frame.locator('#tkadd'), tracker = row.locator('.tk-slot .tk-handle').first();
    const inside = async (locator, label) => {
      const box = await locator.boundingBox(), search = await page.locator('.top-center').boundingBox();
      assert.ok(box.x >= search.x + search.width, `${label} at ${width} starts after the search box: ${JSON.stringify({ box, search })}`);
      assert.ok(box.x + box.width <= width, `${label} at ${width} stays on screen`);
      // The shell sits above the frame, so both documents have to agree.
      for (const x of [box.x + 6, box.x + box.width / 2, box.x + box.width - 6]) {
        const at = { x, y: box.y + box.height / 2 };
        assert.equal(await page.evaluate(({ x, y }) => document.elementFromPoint(x, y)?.matches('iframe.sframe.on'), at), true, `the shell leaves ${label} free at ${width}`);
        assert.equal(await locator.evaluate((n, { x, y }) => n.contains(document.elementFromPoint(x, y)), at), true, `${label} takes its own pointer at ${width}`);
      }
      return box;
    };
    await inside(tracker, 'the Tracker handle'); await inside(add, 'the + button');
    if (captures) { await page.screenshot({ path: path.join(captures, `strip-${width}.png`) }); console.log('CAPTURE', `strip-${width}.png`); }
    for (const target of targets) {
      const box = await inside(c.handle(target), target.label);
      assert.equal(await row.getByRole('button', { name: target.label }).count(), 1, 'a shortened handle keeps its full name');
      await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2); await c.floating(target);
      await c.root(target).locator('.ec-close').click(); await frame.locator('#ecdrawer[open]').waitFor({ state: 'detached' });
    }
    if (width === 1280) {
      // More services than fit scroll inside the strip and stay reachable by keyboard.
      const extra = [];
      for (const label of ['Overflow one', 'Overflow two', 'Overflow three']) extra.push((await c.api('/api/ext/chat/drawers', 'POST', { plugin_id: 'lv3', domain: 'chat', workspace_ext_id: 'lv3', label, accent: 'teal' })).drawer);
      const last = extra.at(-1); await c.handle(last).waitFor();
      assert.equal(await row.locator('.ec-handles').evaluate(n => n.scrollWidth > n.clientWidth), true, 'six services overflow the strip');
      await inside(tracker, 'the Tracker handle'); await inside(add, 'the + button');
      await c.handle(last).press('Enter'); await c.floating(last); await inside(c.handle(last), last.label);
      await c.root(last).locator('.ec-close').click(); await frame.locator('#ecdrawer[open]').waitFor({ state: 'detached' });
      for (const { drawer_id } of extra) { await c.api('/api/ext/chat/drawers/' + drawer_id, 'DELETE'); await c.handle({ drawer_id }).waitFor({ state: 'detached' }); }
    }
    assert.deepEqual(tab.errors, []); await tab.context.close();
  }
  pass('top handles stay clickable beside the shell search at 1280/1440/1600');
}

// Text contrast against the painted background, with translucent layers composited.
const contrasts = nodes => nodes.map(node => {
  const pen = Object.assign(document.createElement('canvas'), { width: 1, height: 1 }).getContext('2d', { willReadFrequently: true });
  const layers = []; for (let n = node; n; n = n.parentElement) layers.unshift(getComputedStyle(n).backgroundColor);
  const paint = color => { pen.fillStyle = color; pen.fillRect(0, 0, 1, 1); return [...pen.getImageData(0, 0, 1, 1).data].slice(0, 3); };
  const light = rgb => { const [r, g, b] = rgb.map(v => { v /= 255; return v <= .04045 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4; }); return .2126 * r + .7152 * g + .0722 * b; };
  let back = paint('white'); for (const layer of layers) back = paint(layer);
  const [low, high] = [light(back), light(paint(getComputedStyle(node).color))].sort((a, b) => a - b);
  return { text: node.textContent.trim().slice(0, 30), ratio: Math.round((high + .05) / (low + .05) * 100) / 100 };
});

async function readable(browser, theme, { chat, mail }) {
  const tab = await openTab(browser, theme, { width: 1920, height: 1000 }), c = client(tab);
  const check = async (target, selectors) => {
    for (const selector of selectors) {
      await c.root(target).locator(selector).first().waitFor();
      const found = await c.root(target).locator(selector).evaluateAll(contrasts);
      assert.deepEqual(found.filter(({ ratio }) => ratio < 4.5), [], `${theme} ${selector} is readable`);
    }
  };
  await c.handle(chat).click(); await c.floating(chat); await c.timeline(chat).locator('[data-message="rich"]').waitFor(); await c.idle();
  await check(chat, ['.ec-room-link.active strong', '.ec-room-link.active .ec-room-preview', '.ec-room-link.active time', '.ec-proposal-header small']);
  await c.root(chat).locator('.ec-close').click(); await tab.frame.locator('#ecdrawer[open]').waitFor({ state: 'detached' });
  await c.handle(mail).click(); await c.floating(mail);
  const m = mailbox(c, mail);
  await m.folder('inbox'); await m.open('mail'); await c.idle();
  const row = '.em-mail-row-table.selected ';
  await check(mail, [row + '.em-cell-subj-text', row + '.em-cell-sender-name', row + '.em-date-cell time', '.em-reader-subject', '.em-msg-sender-name', '.em-msg-rcpt-summary']);
  await m.folders(); await check(mail, ['.em-folder-row.active .em-folder-name', '.em-folder-row:not(.active) .em-folder-name']); await m.folder('inbox');
  // A pending move marks its button with this attribute instead of disabling it.
  const dock = c.root(mail).locator('.ec-dock'), look = () => dock.evaluate(n => { const s = getComputedStyle(n); return { faded: Number(s.opacity) < 1, cursor: s.cursor, lifted: s.backgroundColor !== 'rgba(0, 0, 0, 0)' }; });
  await dock.hover(); assert.deepEqual(await look(), { faded: false, cursor: 'pointer', lifted: true });
  await dock.evaluate(n => n.setAttribute('aria-disabled', 'true')); assert.deepEqual(await look(), { faded: true, cursor: 'default', lifted: false }, 'a pending Dock looks pending');
  await dock.evaluate(n => n.removeAttribute('aria-disabled'));
  assert.deepEqual(tab.errors, []); await tab.context.close();
  pass(`${theme} selections, badges and the pending Dock are readable`);
}

async function shoot(browser, theme, { chat, mail }) {
  if (!captures) return;
  fs.mkdirSync(captures, { recursive: true });
  const save = async (page, name) => { const file = `docking-${name}.png`; await page.screenshot({ path: path.join(captures, file) }); console.log('CAPTURE', file); };
  const compose = async (c, target) => {
    if (target === chat) {
      await c.timeline(chat).locator('[data-message="rich"]').waitFor();
    } else {
      const m = mailbox(c, mail); await m.folder('inbox'); await m.open('mail');
    }
    await c.idle();
  };
  // The drawer and its reference share one viewport.
  const drawer = { width: 1920, height: 1000 };
  const tab = await openTab(browser, theme, drawer), c = client(tab);
  for (const [name, target] of [['chat', chat], ['mail', mail]]) {
    await c.handle(target).click(); await c.floating(target); await compose(c, target);
    await save(tab.page, `${name}-drawer.${theme}.actual`);
    await c.root(target).locator('.ec-close').click(); await tab.frame.locator('#ecdrawer[open]').waitFor({ state: 'detached' });
  }
  const reference = await tab.context.newPage();
  await reference.goto(pathToFileURL(referencePage).href);
  // The approved mockup may define one palette only. Its light capture is still
  // saved for the comparison, and the log says that its colors did not change.
  const palette = value => reference.evaluate(value => {
    document.documentElement.dataset.theme = value; const s = getComputedStyle(document.body); return s.backgroundColor + s.color;
  }, value);
  const themed = await palette('dark') !== await palette('light');
  await palette(theme);
  if (theme === 'light' && !themed) console.log('REFERENCE has no light palette: light was requested, and the light.reference captures show its unchanged dark colors');
  await reference.locator('[data-level="4"]').click(); await reference.locator('[data-policy="hide"]').click();
  // Its Mail predates the current one. TestExtMailUXBrowser captures Mail beside its own mockup.
  const pill = reference.locator('[data-handle-id="dr-team-chat"]');
  if (await pill.getAttribute('aria-pressed') !== 'true') await pill.click();
  await reference.waitForFunction(() => document.querySelector('#toast-host').childElementCount === 0);
  await reference.mouse.move(20, 500);
  await save(reference, `chat-drawer.${theme}.reference`);
  await tab.context.close();

  const cards = await openTab(browser, theme, wide), d = client(cards);
  for (const [name, target, widths] of [['chat', chat, [640, 480, 360]], ['mail', mail, [640, 360]]]) {
    await d.pick(target);
    await d.width(target, 700); await compose(d, target);
    for (const width of widths) {
      await d.width(target, width);
      if (name === 'chat' && width < 540 && !await d.composer(chat).isVisible()) await d.room(chat, '# release-ops').click();
      await d.idle(); await save(cards.page, `${name}-docked-${width}.${theme}.actual`);
    }
  }
  // Each theme, and the scenario after them, starts from an empty gallery.
  for (const { id } of await d.catalog()) await d.api('/api/gallery/global-panels', 'POST', { action: 'remove', id });
  assert.deepEqual([...tab.errors, ...cards.errors], []);
  await cards.context.close();
}

(async () => {
  const browser = await chromium.launch();
  try {
    const seed = await browser.newContext(); applyDefaultTimeouts(seed);
    await seed.addCookies([{ name: 'ws_dashboard_localhost', value: cookie, url: base, httpOnly: true, sameSite: 'Strict' }]);
    const add = async (plugin_id, domain, label, accent) => {
      const answer = await seed.request.post(base + '/api/ext/chat/drawers', { headers: { Origin: base }, data: { plugin_id, domain, workspace_ext_id: plugin_id, label, accent } });
      assert.equal(answer.status(), 201, await answer.text());
      return (await answer.json()).drawer;
    };
    const drawers = {
      chat: await add('lv4', 'chat', 'Team Messenger', 'blue'),
      mail: await add('lv4', 'mail', 'Work Mail', 'amber'),
      second: await add('lv3', 'chat', 'Second Messenger', 'green'),
    };
    await seed.close();
    for (const theme of ['dark', 'light']) await shoot(browser, theme, drawers);
    await strip(browser, drawers);
    for (const theme of ['dark', 'light']) await readable(browser, theme, drawers);
    await exercise(browser, drawers);
    await standalone(browser, drawers);
    console.log('PASS TestExtChatDockingBrowser');
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
