import assert from 'node:assert/strict';
import test, { afterEach, type TestContext } from 'node:test';
import vm from 'node:vm';
import { createRequire } from 'node:module';
import { composer, ownerFor, rail } from './session-controls-live.ts';

const require = createRequire(import.meta.url);
const fixture = require('../../../internal/wsdashboard/testdata/session-controls-fixture.cjs');

const tr = (key: string, ...args: unknown[]) => args.length ? key + '(' + args.join('|') + ')' : key;

const savedGlobals = new Map<string, PropertyDescriptor | undefined>();
function setGlobal(name: string, value: unknown) {
  if (!savedGlobals.has(name)) savedGlobals.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
  Object.defineProperty(globalThis, name, { value, writable: true, configurable: true, enumerable: true });
}
afterEach(() => {
  for (const [name, desc] of savedGlobals) {
    if (desc) Object.defineProperty(globalThis, name, desc);
    else Reflect.deleteProperty(globalThis, name);
  }
  savedGlobals.clear();
});

const flush = async (turns = 40) => {
  for (let i = 0; i < turns; i++) await Promise.resolve();
};

function loadHireModel(dom: any) {
  const sandbox: any = { window: dom.window };
  vm.createContext(sandbox);
  fixture.loadClassic(sandbox, 'generated/session-hire-model-classic.mjs');
  return dom.window.WsSessionHireModel;
}

function trustedClick(el: any) {
  el.dispatchEvent(fixture.makeEvent('click', { isTrusted: true, detail: 1 }));
}

function instrumentFetch(dom: any) {
  const textCalls: string[] = [];
  const base = dom.fetch;
  const fetch = (url: string, init: any = {}) => base(url, init).then((response: any) => {
    const original = response.text.bind(response);
    response.text = async () => {
      textCalls.push(String(url));
      return original();
    };
    return response;
  });
  return { fetch, textCalls };
}

function makeHooks(id: string) {
  const state = {
    warn: [] as string[],
    saved: [] as any[],
    refresh: 0,
    blocked: false,
    needsHold: false,
    hidden: false,
    markHold: [] as boolean[],
  };
  const hooks = {
    id,
    tr,
    refresh() { state.refresh++; },
    saved(st: any) { state.saved.push(st); },
    warn(message: string) { state.warn.push(message); },
    blocked() { return state.blocked; },
    needsHold() { return state.needsHold; },
    markHold(on: boolean) {
      state.markHold.push(on);
      state.needsHold = on;
    },
    hidden() { return state.hidden; },
  };
  return { hooks, state };
}

function setupLive(opts: any = {}) {
  const dom = fixture.createDom(opts);
  if (opts.hold !== false) fixture.installHoldConfirm(dom);
  setGlobal('window', dom.window);
  setGlobal('document', dom.document);
  setGlobal('localStorage', dom.localStorage);
  setGlobal('Node', fixture.FakeNode);
  setGlobal('Element', fixture.El);
  const inst = instrumentFetch(dom);
  setGlobal('fetch', inst.fetch);
  if (opts.model !== false) loadHireModel(dom);
  const first = makeHooks(dom.agent.id);
  return {
    dom, inst, hooks: first.hooks, hookState: first.state,
    makeHooks: () => makeHooks(dom.agent.id),
  };
}

function pointer(dom: any, el: any, type: string) {
  el.dispatchEvent(fixture.makeEvent(type, { button: 0, isPrimary: true, pointerId: 1, clientX: 10, clientY: 10 }));
}

async function holdRow(dom: any, row: any, ms: number) {
  pointer(dom, row, 'pointerdown');
  assert.equal(row.getAttribute('data-hold-state'), 'holding');
  const timer = dom.timers.find((entry: any) => entry.ms === ms);
  assert.ok(timer, ms + 'ms hold timer must be armed');
  dom.timers.splice(dom.timers.indexOf(timer), 1);
  timer.fn();
  assert.equal(row.getAttribute('data-hold-state'), 'ready');
  dom.window.dispatchEvent(fixture.makeEvent('pointerup', { pointerId: 1, clientX: 10, clientY: 10 }));
  row.click();
  await flush();
}

async function openPanel(dom: any) {
  dom.trigger.click();
  await flush();
  const pop = dom.document.querySelector('.d-sc-popover');
  assert.ok(pop, 'composer panel must open');
  return pop;
}

function addGrid(dom: any, left: number, top = 0) {
  const grid = dom.document.createElement('main');
  grid.setAttribute('id', 'grid');
  grid.setRect({ left, right: left + 400, top, bottom: 800, width: 400, height: 800 - top });
  dom.body.appendChild(grid);
  return grid;
}

function addTopBar(dom: any, height: number, top = 0) {
  const wrap = dom.document.createElement('div');
  wrap.className = 'dwrap';
  const bar = dom.document.createElement('div');
  bar.className = 'top';
  bar.setRect({ left: 0, right: dom.window.innerWidth, top, bottom: top + height, width: dom.window.innerWidth, height });
  wrap.appendChild(bar);
  dom.body.appendChild(wrap);
  return bar;
}

// Rendered width is the CSS width capped by the inline maxWidth place() sets.
function placedLeft(dom: any, pop: any) {
  const right = Number(String(pop.style.right).replace(/px$/, ''));
  const width = Number(String(pop.style.maxWidth).replace(/px$/, ''));
  return dom.window.innerWidth - right - width;
}

function rowIn(scope: any, key: string) {
  const row = scope.querySelector('[data-control="' + key + '"]');
  assert.ok(row, key + ' row must exist');
  return row;
}

function postCalls(dom: any, url: string) {
  return dom.fetchCalls.filter((call: any) => call.method === 'POST' && call.url === url);
}

test('composer binds shared whiteboard state, trigger summary, storage, and panel routes', async () => {
  const env = setupLive({ id: 'live-a', agent: { whiteboard_only_rev: 1, dashboard_control_access: false } });
  const { dom, inst, hooks, hookState } = env;
  const control = composer(hooks as any, dom.trigger as any, { on: false, rev: 1 });
  control.sync({ ...dom.agent });
  await flush();

  assert.equal(control.on(), false);
  assert.equal(dom.trigger.getAttribute('data-wbonly'), '0');
  assert.equal(dom.root.hasAttribute('data-wb-only'), false);
  assert.equal(dom.localStorage.getItem('ws.dashboard.whiteboardFirst.live-a'), null);
  assert.equal(dom.trigger.getAttribute('aria-label'), 'js.controls.trigger · js.controls.whiteboard js.dc.off');
  const badge = dom.trigger.querySelector('.d-sc-trigger-count');
  assert.ok(badge);
  assert.equal(badge.hidden, true);
  assert.equal(badge.textContent, '');

  control.sync({ ...dom.agent, dashboard_control_access: true });
  await flush();
  assert.equal(badge.hidden, false);
  assert.equal(badge.textContent, 'js.controls.count(1)');
  assert.equal(dom.trigger.getAttribute('aria-label'), 'js.controls.trigger · js.controls.whiteboard js.dc.off · js.controls.count(1)');
  assert.equal(dom.trigger.hasAttribute('title'), false);

  const baseline = {
    doc: dom.document.listenerCount(),
    win: dom.window.listenerCount(),
    trigger: dom.trigger.listenerCount(),
  };
  const pop = await openPanel(dom);
  assert.equal(dom.trigger.getAttribute('aria-expanded'), 'true');
  assert.equal(dom.trigger.getAttribute('aria-controls'), 'session-controls-popover');
  assert.equal(dom.document.listenerCount(), baseline.doc + 3);
  assert.equal(dom.window.listenerCount(), baseline.win + 1);
  assert.equal(hookState.refresh, 1);

  const urls = dom.fetchCalls.map((call: any) => call.method + ' ' + call.url);
  assert.ok(urls.includes('GET /s/live-a/hiring'));
  assert.ok(urls.includes('GET /api/ext/chat/plugins'));
  assert.ok(urls.includes('GET /support/choices'));
  assert.equal(urls.includes('GET /agents/live-a'), false, 'discovery uses individual routes');
  for (const url of ['/s/live-a/hiring', '/api/ext/chat/plugins', '/support/choices']) {
    assert.ok(inst.textCalls.includes(url), url + ' response text must be consumed');
  }

  const board = rowIn(pop, 'whiteboardOnly');
  await holdRow(dom, board, 500);
  const [post] = postCalls(dom, '/s/live-a/whiteboard-only');
  assert.ok(post, 'whiteboard-only POST sent');
  assert.deepEqual(post.body, { whiteboard_only: true });
  assert.equal(post.init.credentials, 'same-origin');
  assert.equal(post.init.cache, 'no-store');
  assert.ok(inst.textCalls.includes('/s/live-a/whiteboard-only'));
  assert.equal(control.on(), true);
  assert.equal(dom.trigger.getAttribute('data-wbonly'), '1');
  assert.equal(dom.root.hasAttribute('data-wb-only'), true);
  assert.equal(dom.localStorage.getItem('ws.dashboard.whiteboardFirst.live-a'), 'on');
  assert.equal(badge.textContent, 'js.controls.count(1)');

  // Escape closes and releases every popover-scoped listener.
  dom.document.dispatchEvent(fixture.makeEvent('keydown', { key: 'Escape' }));
  await flush();
  assert.equal(dom.document.querySelector('.d-sc-popover'), null);
  assert.equal(dom.trigger.getAttribute('aria-expanded'), 'false');
  assert.equal(dom.trigger.getAttribute('aria-controls'), null);
  assert.equal(dom.document.listenerCount(), baseline.doc);
  assert.equal(dom.window.listenerCount(), baseline.win);
  assert.equal(dom.trigger.listenerCount(), baseline.trigger);

  // Closed-panel page sync updates trigger, storage, and badge.
  const rev = dom.agent.whiteboard_only_rev;
  control.page({ on: false, rev: rev + 1 });
  await flush();
  assert.equal(control.on(), false);
  assert.equal(dom.trigger.getAttribute('data-wbonly'), '0');
  assert.equal(dom.root.hasAttribute('data-wb-only'), false);
  assert.equal(dom.localStorage.getItem('ws.dashboard.whiteboardFirst.live-a'), null);
  assert.equal(badge.textContent, 'js.controls.count(1)');

  control.destroy();
  assert.equal(dom.trigger.listenerCount(), 0);
  control.sync({ ...dom.agent });
  assert.equal(control.on(), false);
});

test('composer closes on hidden and places the popover through wsLayoutScheduler', async () => {
  const env = setupLive({ id: 'live-b', agent: { whiteboard_only_rev: 1 } });
  const { dom, hooks, hookState } = env;
  dom.trigger.setRect({ left: 1000, right: 1120, top: 740, bottom: 764, width: 120, height: 24 });
  const control = composer(hooks as any, dom.trigger as any, { on: false, rev: 1 });
  control.sync({ ...dom.agent });
  await flush();
  const baseline = { doc: dom.document.listenerCount(), win: dom.window.listenerCount() };

  const pop = await openPanel(dom);
  dom.scheduler.flush();
  assert.equal(pop.style.right, '160px');
  assert.equal(pop.style.bottom, '68px');
  assert.equal(pop.style.maxHeight, 'calc(100dvh - 76px)');

  dom.trigger.setRect({ left: 800, right: 920, top: 500, bottom: 524, width: 120, height: 24 });
  dom.window.innerWidth = 900;
  dom.window.innerHeight = 600;
  dom.window.dispatchEvent(fixture.makeEvent('resize'));
  dom.scheduler.flush();
  assert.equal(pop.style.right, '8px');
  assert.equal(pop.style.bottom, '108px');
  assert.equal(pop.style.maxHeight, 'calc(100dvh - 116px)');

  // Closing while a hold is armed cancels its timer and posts nothing.
  const board = rowIn(pop, 'whiteboardOnly');
  pointer(dom, board, 'pointerdown');
  assert.ok(dom.timers.some((entry: any) => entry.ms === 500));
  hookState.hidden = true;
  control.visibility();
  await flush();
  assert.equal(dom.document.querySelector('.d-sc-popover'), null);
  assert.equal(dom.timers.some((entry: any) => entry.ms === 500), false);
  dom.window.dispatchEvent(fixture.makeEvent('pointerup', { pointerId: 1, clientX: 10, clientY: 10 }));
  board.click();
  await flush();
  assert.equal(postCalls(dom, '/s/live-b/whiteboard-only').length, 0);
  assert.equal(dom.document.listenerCount(), baseline.doc);
  assert.equal(dom.window.listenerCount(), baseline.win);

  // Hidden blocks opening until visible again.
  dom.trigger.click();
  await flush();
  assert.equal(dom.document.querySelector('.d-sc-popover'), null);
  hookState.hidden = false;
  await openPanel(dom);
  control.destroy();
  assert.equal(dom.document.querySelector('.d-sc-popover'), null);
  assert.equal(dom.document.listenerCount(), baseline.doc);
  assert.equal(dom.window.listenerCount(), baseline.win);
});

test('composer popover stays right of the docked rail grid edge', async () => {
  const env = setupLive({ id: 'live-place-rail', agent: { whiteboard_only_rev: 1 } });
  const { dom, hooks } = env;
  addGrid(dom, 280);
  dom.trigger.setRect({ left: 320, right: 440, top: 740, bottom: 764, width: 120, height: 24 });
  const control = composer(hooks as any, dom.trigger as any, { on: false, rev: 1 });
  control.sync({ ...dom.agent });
  await flush();

  const pop = await openPanel(dom);
  dom.scheduler.flush();
  // Cap is innerWidth - stageLeft - width = 1280 - 280 - 600, not the old
  // viewport-only 672, so the left edge lands on the grid edge, not under the rail.
  assert.equal(pop.style.right, '400px');
  assert.equal(pop.style.maxWidth, '600px');
  assert.ok(placedLeft(dom, pop) >= 280);
  assert.equal(placedLeft(dom, pop), 280);
  control.destroy();
});

test('composer popover shrinks maxWidth to the narrow stage instead of overflowing', async () => {
  const env = setupLive({ id: 'live-place-narrow', agent: { whiteboard_only_rev: 1 } });
  const { dom, hooks } = env;
  addGrid(dom, 280);
  dom.window.innerWidth = 700;
  dom.trigger.setRect({ left: 380, right: 500, top: 740, bottom: 764, width: 120, height: 24 });
  const control = composer(hooks as any, dom.trigger as any, { on: false, rev: 1 });
  control.sync({ ...dom.agent });
  await flush();

  const pop = await openPanel(dom);
  dom.scheduler.flush();
  // availW = 700 - 280 - 8 = 412 (< 600): maxWidth shrinks to fit the stage.
  assert.equal(pop.style.maxWidth, '412px');
  assert.equal(pop.style.right, '8px');
  assert.equal(placedLeft(dom, pop), 280);
  assert.ok(placedLeft(dom, pop) + 412 <= dom.window.innerWidth - 8);

  // Ultra-narrow stage: availW must not be forced back up to a wider floor.
  dom.window.innerWidth = 400;
  dom.window.dispatchEvent(fixture.makeEvent('resize'));
  dom.scheduler.flush();
  assert.equal(pop.style.maxWidth, '112px');
  assert.equal(pop.style.right, '8px');
  assert.equal(placedLeft(dom, pop), 280);
  control.destroy();
});

test('composer popover keeps the 8px gutter when no docked rail grid is present', async () => {
  const env = setupLive({ id: 'live-place-wide', agent: { whiteboard_only_rev: 1 } });
  const { dom, hooks } = env;
  dom.trigger.setRect({ left: 320, right: 440, top: 740, bottom: 764, width: 120, height: 24 });
  const control = composer(hooks as any, dom.trigger as any, { on: false, rev: 1 });
  control.sync({ ...dom.agent });
  await flush();

  const pop = await openPanel(dom);
  dom.scheduler.flush();
  // No #grid: stageLeft falls back to 8, so the cap is 1280 - 8 - 600 = 672.
  assert.equal(pop.style.right, '672px');
  assert.equal(pop.style.maxWidth, '600px');
  assert.equal(placedLeft(dom, pop), 8);

  // A #grid at left <= 8 falls back to the same 8px gutter on re-place.
  addGrid(dom, 0);
  dom.window.dispatchEvent(fixture.makeEvent('resize'));
  dom.scheduler.flush();
  assert.equal(pop.style.right, '672px');
  assert.equal(pop.style.maxWidth, '600px');
  assert.equal(placedLeft(dom, pop), 8);
  control.destroy();
});

test('composer popover reserves top clearance for #grid, parent top chrome, and short viewports', async () => {
  const env = setupLive({ id: 'live-place-top', agent: { whiteboard_only_rev: 1 } });
  const { dom, hooks } = env;
  dom.window.innerWidth = 390;
  dom.window.innerHeight = 818;
  const grid = addGrid(dom, 0, 48);
  dom.trigger.setRect({ left: 260, right: 374, top: 770, bottom: 794, width: 114, height: 24 });
  const control = composer(hooks as any, dom.trigger as any, { on: false, rev: 1 });
  control.sync({ ...dom.agent });
  await flush();

  const pop = await openPanel(dom);
  dom.scheduler.flush();
  // bottom = 818 - 770 + 8 = 56, stageTop = 48 -> calc(100dvh - 104px) keeps top >= 48.
  assert.equal(pop.style.bottom, '56px');
  assert.equal(pop.style.maxHeight, 'calc(100dvh - 104px)');

  // Fractional #grid top rounds up so subpixels never overlap top chrome.
  grid.setRect({ top: 48.25 });
  dom.window.dispatchEvent(fixture.makeEvent('resize'));
  dom.scheduler.flush();
  assert.equal(pop.style.maxHeight, 'calc(100dvh - 105px)');

  // Framed session: parent shell .dwrap > .top still reserves clearance even if #grid scrolls above it.
  const parentDom = fixture.createDom({ id: 'parent-shell' });
  addTopBar(parentDom, 36, 0);
  const frameEl = parentDom.document.createElement('iframe');
  frameEl.clientTop = 0;
  frameEl.setRect({ left: 0, right: 390, top: 0, bottom: 818, width: 390, height: 818 });
  dom.window.parent = parentDom.window;
  dom.window.frameElement = frameEl;
  grid.setRect({ top: 0 });
  dom.window.dispatchEvent(fixture.makeEvent('resize'));
  dom.scheduler.flush();
  // parentTop = 36 - 0 + 8 = 44 -> bottom (56) + 44 = 100.
  assert.equal(pop.style.bottom, '56px');
  assert.equal(pop.style.maxHeight, 'calc(100dvh - 100px)');

  // An iframe positioned below the parent top bar adds no phantom parent clearance.
  frameEl.setRect({ left: 0, right: 390, top: 60, bottom: 460, width: 390, height: 400 });
  dom.window.dispatchEvent(fixture.makeEvent('resize'));
  dom.scheduler.flush();
  assert.equal(pop.style.maxHeight, 'calc(100dvh - 64px)');

  // Short viewport with a high trigger relaxes bottom to preserve 112px below stageTop.
  frameEl.setRect({ left: 0, right: 390, top: 0, bottom: 200, width: 390, height: 200 });
  grid.setRect({ top: 48 });
  dom.window.innerHeight = 200;
  dom.trigger.setRect({ left: 260, right: 374, top: 100, bottom: 124, width: 114, height: 24 });
  dom.window.dispatchEvent(fixture.makeEvent('resize'));
  dom.scheduler.flush();
  // bottom = min(200 - (48 + 112), 200 - 100 + 8) = 40; maxHeight leaves 200 - 88 = 112px below y=48.
  assert.equal(pop.style.bottom, '40px');
  assert.equal(pop.style.maxHeight, 'calc(100dvh - 88px)');

  // Extreme short viewport floors bottom at 8 while still honoring stageTop clearance.
  dom.window.innerHeight = 140;
  dom.trigger.setRect({ left: 260, right: 374, top: 90, bottom: 114, width: 114, height: 24 });
  dom.window.dispatchEvent(fixture.makeEvent('resize'));
  dom.scheduler.flush();
  assert.equal(pop.style.bottom, '8px');
  assert.equal(pop.style.maxHeight, 'calc(100dvh - 56px)');
  control.destroy();
});

test('composer and rail share one owner; rail closes on pagehide/reset and destroy unsubscribes', async () => {
  const env = setupLive({ id: 'live-c', agent: { whiteboard_only_rev: 1 } });
  const { dom } = env;
  const base = { doc: dom.document.listenerCount(), win: dom.window.listenerCount() };
  const control = composer(env.hooks as any, dom.trigger as any, { on: false, rev: 1 });
  const railHost = dom.document.createElement('div');
  dom.body.appendChild(railHost);
  const rh = env.makeHooks();
  let railClose = 0;
  const railControl = rail(rh.hooks as any, railHost as any, () => { railClose++; }, () => {});
  const agent = { ...dom.agent };
  control.sync(agent);
  railControl.sync(agent);
  await flush();

  const owner = ownerFor('live-c');
  assert.equal(ownerFor('live-c'), owner);
  assert.ok(railHost.querySelector('.d-session-controls[data-surface="rail"]'));
  assert.equal(railHost.querySelector('.d-session-controls').getAttribute('role'), 'group');
  assert.ok(railHost.querySelector('[data-control="whiteboardOnly"]'));

  const pop = await openPanel(dom);
  await holdRow(dom, rowIn(pop, 'whiteboardOnly'), 500);
  assert.equal(control.on(), true);
  assert.equal(rowIn(railHost, 'whiteboardOnly').getAttribute('aria-checked'), 'true');
  assert.equal(dom.trigger.getAttribute('data-wbonly'), '1');
  dom.document.dispatchEvent(fixture.makeEvent('keydown', { key: 'Escape' }));
  await flush();

  dom.window.dispatchEvent(fixture.makeEvent('pagehide'));
  assert.equal(railClose, 1);
  dom.document.dispatchEvent(fixture.makeEvent('ws-session-reset'));
  assert.equal(railClose, 2);
  rh.state.hidden = true;
  dom.document.dispatchEvent(fixture.makeEvent('ws-page-visibility'));
  assert.equal(railClose, 3);
  rh.state.hidden = false;

  railControl.destroy();
  dom.window.dispatchEvent(fixture.makeEvent('pagehide'));
  dom.document.dispatchEvent(fixture.makeEvent('ws-session-reset'));
  dom.document.dispatchEvent(fixture.makeEvent('ws-page-visibility'));
  assert.equal(railClose, 3, 'rail listeners abort on destroy');
  assert.equal(railHost.children.length, 0);
  assert.equal(dom.document.listenerCount(), base.doc);
  assert.equal(dom.window.listenerCount(), base.win);

  const liveOwner = ownerFor('live-c');
  assert.equal(liveOwner, owner, 'composer still holds the owner subscription');
  assert.equal(liveOwner.on, true);
  control.destroy();
  assert.notEqual(ownerFor('live-c'), owner, 'last unsubscribe releases the owner');
  const reborn = ownerFor('live-c');
  assert.equal(reborn.on, true, 'released owner state is seeded into its successor');
  assert.equal(reborn.info().rev, 2);
  assert.equal(dom.trigger.listenerCount(), 0);
  assert.equal(dom.document.listenerCount(), base.doc);
  assert.equal(dom.window.listenerCount(), base.win);
});

test('panel discovery and settings write individual routes and update shared state', async () => {
  const env = setupLive({
    id: 'live-d',
    agent: {
      whiteboard_only_rev: 1,
      dashboard_control_access: false,
      conv_history_access: false,
      whiteboard_sidecar: false,
      ext_chat_access: [],
      computer_use_access: false,
      process: true,
    },
    plugins: [
      { plugin_id: 'p1', display_name: 'Plugin One', status: 'ready' },
      { plugin_id: 'p2', display_name: 'Plugin Two', status: 'stopped' },
    ],
  });
  const { dom, inst, hooks, hookState } = env;
  const control = composer(hooks as any, dom.trigger as any, { on: false, rev: 1 });
  control.sync({ ...dom.agent });
  await flush();
  const pop = await openPanel(dom);

  for (const url of ['/s/live-d/hiring', '/api/ext/chat/plugins', '/support/choices']) {
    assert.ok(inst.textCalls.includes(url), url + ' must be fetched via text()');
  }

  // Dashboard control: dedicated route with optimistic busy state.
  const dashboard = rowIn(pop, 'dashboardControl');
  dashboard.click();
  const [dashPost] = postCalls(dom, '/agents/live-d/settings/dashboard-control');
  assert.ok(dashPost);
  assert.deepEqual(dashPost.body, { dashboard_control_access: true });
  await flush();
  assert.equal(rowIn(pop, 'dashboardControl').getAttribute('aria-checked'), 'true');
  assert.equal(hookState.saved.length, 1);
  assert.equal(hookState.refresh, 2);

  // Conversation history: generic settings route.
  rowIn(pop, 'convHistory').click();
  const [historyPost] = postCalls(dom, '/agents/live-d/settings');
  assert.deepEqual(historyPost.body, { conv_history_access: true });
  await flush();
  assert.equal(rowIn(pop, 'convHistory').getAttribute('aria-checked'), 'true');

  // Plugins expand and toggle grants.
  rowIn(pop, 'extChat').click();
  const pluginList = rowIn(pop, 'extChat').parentNode.parentNode.querySelector('.d-sc-sub[role="group"]');
  assert.equal(pluginList.hidden, false);
  const p2 = pluginList.querySelector('[data-plugin-id="p2"]');
  p2.click();
  await flush();
  let settingsPosts = postCalls(dom, '/agents/live-d/settings');
  assert.deepEqual(settingsPosts[settingsPosts.length - 1].body, { ext_chat_access: ['p2'] });
  assert.equal(rowIn(pop, 'extChat').querySelector('.d-sc-disclosure').textContent, '1');
  pluginList.querySelector('[data-plugin-id="p2"]').click();
  await flush();
  settingsPosts = postCalls(dom, '/agents/live-d/settings');
  assert.deepEqual(settingsPosts[settingsPosts.length - 1].body, { ext_chat_access: [] });

  // Whiteboard-only ON unlocks the sidecar switch.
  await holdRow(dom, rowIn(pop, 'whiteboardOnly'), 500);
  assert.equal(control.on(), true);
  const sidecar = rowIn(pop, 'whiteboardSidecar');
  assert.equal(sidecar.disabled, false);
  await holdRow(dom, sidecar, 500);
  settingsPosts = postCalls(dom, '/agents/live-d/settings');
  assert.deepEqual(settingsPosts[settingsPosts.length - 1].body, { whiteboard_sidecar: true });
  assert.equal(rowIn(pop, 'whiteboardSidecar').getAttribute('aria-checked'), 'true');

  // Computer use writes through the generic settings route.
  rowIn(pop, 'computerUse').click();
  await flush();
  settingsPosts = postCalls(dom, '/agents/live-d/settings');
  assert.deepEqual(settingsPosts[settingsPosts.length - 1].body, { computer_use_access: true });
  assert.equal(rowIn(pop, 'computerUse').getAttribute('aria-checked'), 'true');

  assert.equal(pop.querySelector('[data-control="curlAccess"]'), null);

  // Hiring GET/POST use /s/:id/hiring and the real hire model.
  assert.equal(rowIn(pop, 'hiring').disabled, false);
  rowIn(pop, 'hiring').click();
  await flush();
  const hirePosts = postCalls(dom, '/s/live-d/hiring');
  assert.deepEqual(hirePosts[0].body, { enabled: true });
  assert.equal(rowIn(pop, 'hiring').getAttribute('aria-checked'), 'true');
  rowIn(pop, 'hiring').click();
  await flush();
  assert.deepEqual(postCalls(dom, '/s/live-d/hiring')[1].body, { enabled: false });
  assert.equal(rowIn(pop, 'hiring').getAttribute('aria-checked'), 'false');

  for (const url of [
    '/agents/live-d/settings/dashboard-control', '/agents/live-d/settings',
    '/agents/live-d/stop', '/s/live-d/hiring',
  ]) {
    if (url.endsWith('/stop')) continue;
    assert.ok(inst.textCalls.includes(url), url + ' response text must be consumed');
  }
  assert.equal(hookState.warn.length, 0);
});

test('stop buttons send held and safe_only bodies and mark holds on refusal', async () => {
  const pending = ['dashboardControl', 'convHistory', 'extChat', 'computerUse'];
  const env = setupLive({
    id: 'live-e',
    agent: {
      whiteboard_only_rev: 1,
      process: true,
      safe_stop: false,
      dashboard_control_access: true,
      dashboard_control_access_effective: false,
      conv_history_access: true,
      conv_history_access_effective: false,
      ext_chat_access: ['p1'],
      ext_chat_access_effective: [],
      computer_use_access: true,
      computer_use_access_effective: false,
    },
  });
  const { dom, hooks, hookState } = env;
  const control = composer(hooks as any, dom.trigger as any, { on: false, rev: 1 });
  control.sync({ ...dom.agent });
  await flush();
  const pop = await openPanel(dom);

  // The remote band exists but stays hidden while its grant is not pending.
  const bands = pop.querySelectorAll('.d-sc-restart').filter((band: any) => !band.hidden);
  assert.equal(bands.length, 4);
  assert.deepEqual(bands.map((band: any) => band.querySelector('.d-sc-badge').getAttribute('data-restart')), pending);
  const stops = pop.querySelectorAll('[data-stop]');
  assert.deepEqual(stops.map((stop: any) => stop.getAttribute('data-stop')), [pending[0]]);
  for (const stop of stops) {
    assert.equal(stop.getAttribute('data-safe'), '0');
    assert.equal(stop.textContent, 'js.dc.stop_now · js.hold.hint');
    assert.equal(stop.disabled, false);
  }

  // Unsafe stop requires the hold gesture; a plain click does nothing.
  stops[0].click();
  assert.equal(postCalls(dom, '/agents/live-e/stop').length, 0);
  pointer(dom, stops[0], 'pointerdown');
  const holdTimer = dom.timers.find((entry: any) => entry.ms === 1500);
  assert.ok(holdTimer);
  dom.timers.splice(dom.timers.indexOf(holdTimer), 1);
  holdTimer.fn();
  dom.window.dispatchEvent(fixture.makeEvent('pointerup', { pointerId: 1, clientX: 10, clientY: 10 }));
  await flush();
  const [unsafeStop] = postCalls(dom, '/agents/live-e/stop');
  assert.ok(unsafeStop);
  assert.deepEqual(unsafeStop.body, {});
  assert.deepEqual(hookState.markHold, [false]);
  assert.equal(hookState.saved.length, 1);
  assert.equal(hookState.refresh, 2);

  // Safe stop clicks immediately with safe_only.
  const safeEnv = setupLive({
    id: 'live-e2',
    agent: {
      whiteboard_only_rev: 1,
      process: true,
      safe_stop: true,
      dashboard_control_access: true,
      dashboard_control_access_effective: false,
    },
  });
  const safeControl = composer(safeEnv.hooks as any, safeEnv.dom.trigger as any, { on: false, rev: 1 });
  safeControl.sync({ ...safeEnv.dom.agent });
  await flush();
  const safePop = await openPanel(safeEnv.dom);
  const safeStop = rowIn(safePop, 'dashboardControl').parentNode.nextElementSibling.querySelector('[data-stop]');
  assert.ok(safeStop);
  assert.equal(safeStop.getAttribute('data-safe'), '1');
  assert.equal(safeStop.textContent, 'js.dc.stop_now');
  safeStop.click();
  await flush();
  const [safePost] = postCalls(safeEnv.dom, '/agents/live-e2/stop');
  assert.ok(safePost);
  assert.deepEqual(safePost.body, { safe_only: true });
  assert.deepEqual(safeEnv.hookState.markHold, [false]);

  // 409 refusal asks for a hold and shows the hold hint.
  const refusedEnv = setupLive({
    id: 'live-e3',
    stopStatus: 409,
    stopBody: { error: 'unsafe stop' },
    agent: {
      whiteboard_only_rev: 1,
      process: true,
      safe_stop: true,
      dashboard_control_access: true,
      dashboard_control_access_effective: false,
    },
  });
  const refused = composer(refusedEnv.hooks as any, refusedEnv.dom.trigger as any, { on: false, rev: 1 });
  refused.sync({ ...refusedEnv.dom.agent });
  await flush();
  const refusedPop = await openPanel(refusedEnv.dom);
  const refusedStop = rowIn(refusedPop, 'dashboardControl').parentNode.nextElementSibling.querySelector('[data-stop]');
  assert.ok(refusedStop);
  refusedStop.click();
  await flush();
  assert.deepEqual(postCalls(refusedEnv.dom, '/agents/live-e3/stop')[0].body, { safe_only: true });
  assert.deepEqual(refusedEnv.hookState.markHold, [true]);
  assert.equal(refusedEnv.hookState.refresh, 2);
  const retryStop = rowIn(refusedPop, 'dashboardControl').parentNode.nextElementSibling.querySelector('[data-stop]');
  assert.equal(retryStop.getAttribute('data-safe'), '0');
  assert.equal(retryStop.textContent, 'js.dc.stop_now · js.hold.hint');
  assert.equal(refusedPop.querySelector('.d-sc-notice').textContent, 'js.hold.hint');
});

test('live owner reconciles revision/SSE races, stale callbacks, and rollback', async () => {
  const pending: any[] = [];
  const env = setupLive({
    id: 'live-f',
    agent: { whiteboard_only_rev: 100, whiteboard_only: false },
    boardPost(call: any) {
      return new Promise((resolve) => pending.push({ call, resolve }));
    },
  });
  const { dom, hooks, hookState } = env;
  const control = composer(hooks as any, dom.trigger as any, { on: false, rev: 100 });
  control.sync({ ...dom.agent });
  await flush();
  const pop = await openPanel(dom);
  const snapshot = () => ({
    trigger: dom.trigger.getAttribute('data-wbonly'),
    title: dom.trigger.getAttribute('aria-label'),
    root: dom.root.hasAttribute('data-wb-only'),
    storage: dom.localStorage.getItem('ws.dashboard.whiteboardFirst.live-f'),
  });

  // Same/stale revisions are write-free; a newer revision syncs the composer.
  const initial = snapshot();
  control.page({ on: false, rev: 100 });
  await flush();
  assert.deepEqual(snapshot(), initial);
  control.page({ on: true, rev: 101 });
  await flush();
  assert.equal(control.on(), true);
  assert.equal(dom.trigger.getAttribute('data-wbonly'), '1');
  const onSnap = snapshot();
  control.page({ on: false, rev: 100 });
  control.page({ on: true, rev: 101 });
  await flush();
  assert.deepEqual(snapshot(), onSnap, 'stale and same-rev page ticks are write-free');
  control.page({ on: false, rev: 102 });
  await flush();
  assert.equal(control.on(), false);
  assert.equal(dom.trigger.getAttribute('data-wbonly'), '0');

  // In-flight optimistic ON waits for POST settlement against a newer SSE rev.
  const board = rowIn(pop, 'whiteboardOnly');
  pointer(dom, board, 'pointerdown');
  let timer = dom.timers.find((entry: any) => entry.ms === 500);
  assert.ok(timer);
  dom.timers.splice(dom.timers.indexOf(timer), 1);
  timer.fn();
  dom.window.dispatchEvent(fixture.makeEvent('pointerup', { pointerId: 1, clientX: 10, clientY: 10 }));
  await flush();
  assert.equal(control.on(), true, 'optimistic ON applies immediately');
  assert.equal(dom.trigger.getAttribute('data-wbonly'), '1');
  assert.equal(pending.length, 1);
  control.page({ on: false, rev: 103 });
  await flush();
  assert.equal(control.on(), true, 'newer SSE does not clobber an in-flight optimistic toggle');
  pending.shift().resolve(fixture.makeResponse(200, { whiteboard_only: true, whiteboard_only_rev: 102 }));
  await flush();
  assert.equal(control.on(), false, 'POST settles to the newer SSE revision');
  assert.equal(dom.trigger.getAttribute('data-wbonly'), '0');
  assert.equal(dom.localStorage.getItem('ws.dashboard.whiteboardFirst.live-f'), null);

  // Rapid flips resolved out of order settle to the highest revision.
  pointer(dom, rowIn(pop, 'whiteboardOnly'), 'pointerdown');
  timer = dom.timers.find((entry: any) => entry.ms === 500);
  assert.ok(timer);
  dom.timers.splice(dom.timers.indexOf(timer), 1);
  timer.fn();
  dom.window.dispatchEvent(fixture.makeEvent('pointerup', { pointerId: 1, clientX: 10, clientY: 10 }));
  await flush();
  assert.equal(pending.length, 1);
  pointer(dom, rowIn(pop, 'whiteboardOnly'), 'pointerdown');
  timer = dom.timers.find((entry: any) => entry.ms === 1500);
  assert.ok(timer);
  dom.timers.splice(dom.timers.indexOf(timer), 1);
  timer.fn();
  dom.window.dispatchEvent(fixture.makeEvent('pointerup', { pointerId: 1, clientX: 10, clientY: 10 }));
  await flush();
  assert.equal(pending.length, 2);
  const firstDone = pending.shift();
  const secondDone = pending.shift();
  secondDone.resolve(fixture.makeResponse(200, { whiteboard_only: false, whiteboard_only_rev: 104 }));
  await flush();
  assert.equal(control.on(), false);
  firstDone.resolve(fixture.makeResponse(200, { whiteboard_only: true, whiteboard_only_rev: 105 }));
  await flush();
  assert.equal(control.on(), true);
  assert.equal(dom.trigger.getAttribute('data-wbonly'), '1');
  assert.equal(dom.localStorage.getItem('ws.dashboard.whiteboardFirst.live-f'), 'on');

  // Latest failure warns and rolls back to confirmed state.
  pointer(dom, rowIn(pop, 'whiteboardOnly'), 'pointerdown');
  timer = dom.timers.find((entry: any) => entry.ms === 1500);
  assert.ok(timer);
  dom.timers.splice(dom.timers.indexOf(timer), 1);
  timer.fn();
  dom.window.dispatchEvent(fixture.makeEvent('pointerup', { pointerId: 1, clientX: 10, clientY: 10 }));
  await flush();
  assert.equal(pending.length, 1);
  pending.shift().resolve(fixture.makeResponse(500, 'conversation closed'));
  await flush();
  assert.equal(control.on(), true, 'failure rolls back to confirmed true');
  assert.deepEqual(hookState.warn, ['conversation closed']);
  assert.equal(pop.querySelector('.d-sc-notice').textContent, 'conversation closed');

  // A pending callback after destroy must not touch state or DOM.
  pointer(dom, rowIn(pop, 'whiteboardOnly'), 'pointerdown');
  timer = dom.timers.find((entry: any) => entry.ms === 1500);
  assert.ok(timer);
  dom.timers.splice(dom.timers.indexOf(timer), 1);
  timer.fn();
  dom.window.dispatchEvent(fixture.makeEvent('pointerup', { pointerId: 1, clientX: 10, clientY: 10 }));
  await flush();
  assert.equal(pending.length, 1);
  const late = pending.shift();
  const oldOwner = ownerFor('live-f');
  const beforeDestroy = snapshot();
  control.destroy();
  assert.notEqual(ownerFor('live-f'), oldOwner);
  late.resolve(fixture.makeResponse(200, { whiteboard_only: true, whiteboard_only_rev: 106 }));
  await flush();
  assert.deepEqual(snapshot(), beforeDestroy);
  assert.deepEqual(hookState.warn, ['conversation closed']);
  assert.equal(dom.document.querySelector('.d-sc-popover'), null);
});

test('owner reconciles whiteboard revision across racing reads', async () => {
  const env = setupLive({ id: 'live-g', agent: { whiteboard_only_rev: 100 } });
  const { dom, hooks } = env;
  const control = composer(hooks as any, dom.trigger as any, { on: false, rev: 100 });
  control.sync({ ...dom.agent });
  await flush();

  const apply1 = control.beginRead();
  const apply2 = control.beginRead();
  const newer = { ...dom.agent, whiteboard_only: false, whiteboard_only_rev: 101, dashboard_control_access: true };
  const older = { ...dom.agent, whiteboard_only: true, whiteboard_only_rev: 102, dashboard_control_access: false };
  const second = apply2(newer);
  await flush();
  assert.equal(second?.dashboard_control_access, true);
  assert.equal(control.on(), false);
  const first = apply1(older);
  await flush();
  assert.equal(control.on(), true, 'older read still reconciles its newer whiteboard revision');
  assert.equal(first?.dashboard_control_access, true, 'older read returns the current snapshot');
  assert.equal(dom.trigger.getAttribute('data-wbonly'), '1');

  const apply3 = control.beginRead();
  const apply4 = control.beginRead();
  apply4({ ...dom.agent, whiteboard_only: true, whiteboard_only_rev: 105 });
  await flush();
  assert.equal(control.on(), true);
  apply3({ ...dom.agent, whiteboard_only: false, whiteboard_only_rev: 104 });
  await flush();
  assert.equal(control.on(), true, 'stale read with lower whiteboard revision is ignored');
});

test('LAN can_control:false live owner and panel keep whiteboardOnly holds while privileged controls stay denied', async () => {
  const env = setupLive({
    id: 'live-lan',
    agent: {
      can_control: false,
      whiteboard_only_rev: 1,
      process: true,
      safe_stop: true,
      dashboard_control_access: true,
      dashboard_control_access_effective: false,
      whiteboard_sidecar: false,
      ext_chat_access: [],
      ext_chat_access_effective: [],
    },
  });
  const { dom, hooks } = env;
  const control = composer(hooks as any, dom.trigger as any, { on: false, rev: 1 });
  control.sync({ ...dom.agent });
  await flush();
  const pop = await openPanel(dom);
  const owner = ownerFor('live-lan');
  const board = rowIn(pop, 'whiteboardOnly');
  assert.equal(board.disabled, false, 'same-origin LAN whiteboardOnly stays editable');
  for (const keyName of ['whiteboardSidecar', 'dashboardControl', 'convHistory', 'extChat', 'computerUse', 'hiring']) {
    assert.equal(rowIn(pop, keyName).disabled, true, keyName + ' stays privileged-busy');
  }
  const stop = pop.querySelector('[data-stop="dashboardControl"]');
  assert.ok(stop);
  assert.equal(stop.disabled, true, 'stop stays privileged-busy');

  owner.change('dashboardControl', true, tr);
  owner.change('convHistory', true, tr);
  owner.change('extChat', ['p1'], tr);
  owner.change('computerUse', true, tr);
  owner.change('curlSlotGrants', [], tr);
  owner.change('hiring', true, tr);
  owner.change('whiteboardSidecar', true, tr);
  owner.stop('dashboardControl', true, tr);
  await flush();
  assert.equal(dom.fetchCalls.filter((call: any) => call.method === 'POST').length, 0, 'privileged dispatch stays denied');

  await holdRow(dom, board, 500);
  let boardPosts = postCalls(dom, '/s/live-lan/whiteboard-only');
  assert.equal(boardPosts.length, 1);
  assert.deepEqual(boardPosts[0].body, { whiteboard_only: true });
  assert.equal(control.on(), true);
  assert.equal(rowIn(pop, 'whiteboardOnly').getAttribute('aria-checked'), 'true');
  assert.equal(rowIn(pop, 'whiteboardSidecar').disabled, true, 'sidecar stays privileged-busy while visible');

  await holdRow(dom, rowIn(pop, 'whiteboardOnly'), 1500);
  boardPosts = postCalls(dom, '/s/live-lan/whiteboard-only');
  assert.equal(boardPosts.length, 2);
  assert.deepEqual(boardPosts[1].body, { whiteboard_only: false });
  assert.equal(control.on(), false);
  assert.equal(rowIn(pop, 'whiteboardOnly').getAttribute('aria-checked'), 'false');
});

test('live slots require current support, even with a legacy toggle and an existing grant', async () => {
  const support = { harness: 'claude', lead: true, available: true, curl_access: true };
  const { dom, hooks } = setupLive({
    id: 'live-curl-disc', agent: { curl_access: true, curl_slot_grants: ['gh:ci'] },
    curlSlots: liveSlots, support: [support],
  });
  const control = composer(hooks as any, dom.trigger as any, { on: false, rev: 1 });
  control.sync({ ...dom.agent });
  const pop = await openPanel(dom);
  const checkHidden = () => {
    assert.equal(pop.querySelector('.d-sc-curl').hidden, true);
    assert.equal(pop.querySelector('[data-curl-slot]'), null);
    ownerFor('live-curl-disc').change('curlSlotGrants', [], tr);
    assert.equal(postCalls(dom, '/agents/live-curl-disc/settings').length, 0);
  };
  checkHidden();
  assert.equal(slotReads(dom), 0);
  dom.state.support = [{ ...support, curl_slots: true }];
  control.support(true);
  await flush();
  assert.equal(pop.querySelector('[data-curl-slot="gh:ci"]').getAttribute('aria-checked'), 'true');
  control.support(false);
  checkHidden();
  dom.state.support = [{ ...support, curl_slots: false }];
  control.support(true);
  await flush();
  checkHidden();
  assert.equal(slotReads(dom), 1);
  control.destroy();
});

test('live child sessions cannot read or change HTTP auth slots even with lead harness support', async () => {
  for (const child of [{ lead: false }, { is_child: true }, { parent: {} }, { parent_id: 'lead' }]) {
    const { dom, hooks } = setupLive({
      id: 'child-slots', agent: { ...child, curl_slot_grants: ['gh:ci'] }, curlSlots: liveSlots,
    });
    const control = composer(hooks as any, dom.trigger as any, { on: false, rev: 1 });
    control.sync({ ...dom.agent });
    const pop = await openPanel(dom);
    assert.equal(pop.querySelector('.d-sc-curl').hidden, true);
    assert.equal(slotReads(dom), 0);
    ownerFor('child-slots').change('curlSlotGrants', [], tr);
    assert.equal(postCalls(dom, '/agents/child-slots/settings').length, 0);
    control.destroy();
  }
});

const REMOTE_PROFILES = [
  { name: 'wsl-build', host: 'pc.lan', os: 'windows' },
  { name: 'mac-mini', host: 'mini.lan' },
];

// Mirrors the daemon's remote validation on POST /agents/<id>/settings: the
// pair binds only a configured profile, false clears the binding, and a
// profile without the bit (or an unknown profile) is HTTP 400. The shared
// fixture route handles every other key.
function remoteSettingsRoute(env: () => any, configured: () => string[]) {
  return (_url: string, _init: any, call: any) => {
    const dom = env();
    const body = call.body || {};
    const settings = '/agents/' + encodeURIComponent(dom.agent.id) + '/settings';
    const remote = 'computer_use_remote_access' in body || 'computer_use_remote_profile' in body;
    if (call.method !== 'POST' || new URL(call.url, 'http://127.0.0.1').pathname !== settings || !remote) return dom.route(call);
    const access = body.computer_use_remote_access;
    const profile = body.computer_use_remote_profile;
    if (typeof access !== 'boolean') return dom.makeResponse(400, { error: 'computer_use_remote_profile requires computer_use_remote_access' });
    if (access) {
      if (typeof profile !== 'string' || !configured().includes(profile)) {
        return dom.makeResponse(400, { error: 'unknown SSH profile ' + JSON.stringify(profile) });
      }
      dom.agent.computer_use_remote_access = true;
      dom.agent.computer_use_remote_profile = profile;
    } else {
      delete dom.agent.computer_use_remote_access;
      delete dom.agent.computer_use_remote_profile;
    }
    return dom.makeResponse(200, { ...dom.agent });
  };
}

function remoteSupport(profiles: unknown[] = REMOTE_PROFILES) {
  return [{
    harness: 'claude', lead: true, available: true, dashboard_control: true, computer_use_access: true,
    curl_slots: true, whiteboard_sidecar: true, computer_use_remote_access: true, computer_use_remote_profiles: profiles,
  }];
}

function remotePosts(dom: any, id: string) {
  return postCalls(dom, '/agents/' + id + '/settings')
    .map((call: any) => call.body)
    .filter((body: any) => 'computer_use_remote_access' in body || 'computer_use_remote_profile' in body);
}

function profileRadios(pop: any) {
  return pop.querySelector('[data-remote-profiles]').querySelectorAll('[data-remote-profile]');
}

test('live remote control picks a profile locally, binds the pair in one write, rebinds, and off clears server-side', async () => {
  let configured = REMOTE_PROFILES.map(p => p.name);
  let ref: any;
  const env = setupLive({
    id: 'live-remote',
    agent: { whiteboard_only_rev: 1, process: true, computer_use_remote_access_effective: false },
    // Malformed, duplicate, and extra members are sanitized away.
    support: remoteSupport([...REMOTE_PROFILES, { name: '', host: 'blank' }, { name: 'wsl-build', host: 'dupe' }, { host: 'nameless' }]),
    fetchImpl: remoteSettingsRoute(() => ref, () => configured),
  });
  ref = env.dom;
  const { dom, hooks, hookState } = env;
  const control = composer(hooks as any, dom.trigger as any, { on: false, rev: 1 });
  control.sync({ ...dom.agent });
  await flush();
  const pop = await openPanel(dom);

  assert.equal(rowIn(pop, 'computerUse').parentNode.querySelector('.d-sc-name').textContent, 'js.controls.computer_local');
  let remote = rowIn(pop, 'computerUseRemote');
  assert.equal(remote.parentNode.hidden, false);
  assert.equal(remote.disabled, true, 'two offered profiles: nothing is preselected');
  assert.equal(remote.parentNode.querySelector('.d-sc-hint').textContent, 'js.controls.computer_remote_pick');
  assert.deepEqual(profileRadios(pop).map((r: any) => r.dataset.remoteProfile), ['wsl-build', 'mac-mini']);
  assert.deepEqual(profileRadios(pop).map((r: any) => r.parentNode.querySelector('.d-sc-hint').textContent), ['pc.lan · windows', 'mini.lan']);
  assert.equal(pop.querySelector('.d-sc-count').textContent, '0 / 7');

  // A pick while off only selects.
  profileRadios(pop)[1].click();
  await flush();
  assert.deepEqual(remotePosts(dom, 'live-remote'), []);
  assert.deepEqual(profileRadios(pop).map((r: any) => r.getAttribute('aria-checked')), ['false', 'true']);
  remote = rowIn(pop, 'computerUseRemote');
  assert.equal(remote.disabled, false);

  // Enabling sends the pair together.
  remote.click();
  await flush();
  assert.deepEqual(remotePosts(dom, 'live-remote'), [{ computer_use_remote_access: true, computer_use_remote_profile: 'mac-mini' }]);
  assert.equal(rowIn(pop, 'computerUseRemote').getAttribute('aria-checked'), 'true');
  assert.equal(pop.querySelector('.d-sc-count').textContent, '1 / 7');
  const band = pop.querySelectorAll('.d-sc-restart').filter((b: any) => !b.hidden);
  assert.deepEqual(band.map((b: any) => b.querySelector('.d-sc-badge').getAttribute('data-restart')), ['computerUseRemote'],
    'remote grant pending until the launch snapshot catches up');

  // A different profile while on rebinds in one write.
  profileRadios(pop)[0].click();
  await flush();
  assert.deepEqual(remotePosts(dom, 'live-remote').slice(1), [{ computer_use_remote_access: true, computer_use_remote_profile: 'wsl-build' }]);
  assert.deepEqual(profileRadios(pop).map((r: any) => r.getAttribute('aria-checked')), ['true', 'false']);

  // Off sends only the bit; the server clears the profile.
  rowIn(pop, 'computerUseRemote').click();
  await flush();
  assert.deepEqual(remotePosts(dom, 'live-remote').slice(2), [{ computer_use_remote_access: false }]);
  assert.equal(dom.agent.computer_use_remote_profile, undefined);
  assert.equal(rowIn(pop, 'computerUseRemote').getAttribute('aria-checked'), 'false');
  assert.deepEqual(profileRadios(pop).map((r: any) => r.getAttribute('aria-checked')), ['true', 'false'], 'the last pick stays selected locally');

  // The profile leaves the config between discovery and the click: 400, no grant, support re-read.
  configured = ['mac-mini'];
  dom.state.support = remoteSupport([REMOTE_PROFILES[1]]);
  const supportReads = dom.fetchCalls.filter((call: any) => call.url === '/support/choices').length;
  rowIn(pop, 'computerUseRemote').click();
  await flush();
  assert.deepEqual(remotePosts(dom, 'live-remote').slice(3), [{ computer_use_remote_access: true, computer_use_remote_profile: 'wsl-build' }]);
  assert.equal(dom.agent.computer_use_remote_access, undefined, 'a refused bind grants nothing');
  assert.ok(dom.fetchCalls.filter((call: any) => call.url === '/support/choices').length > supportReads, 'refusal re-reads support');
  assert.equal(hookState.warn.length > 0 || pop.querySelector('.d-sc-notice').textContent !== '', true, 'refusal is surfaced');
  await flush();
  remote = rowIn(pop, 'computerUseRemote');
  assert.equal(remote.getAttribute('aria-checked'), 'false');
  assert.deepEqual(profileRadios(pop).map((r: any) => r.dataset.remoteProfile), ['mac-mini']);
  assert.deepEqual(profileRadios(pop).map((r: any) => r.getAttribute('aria-checked')), ['true'],
    'only the sole remaining profile is preselected, never the vanished one');

  // Every remote write is a pair or a bare false; never profile-only or null.
  for (const body of remotePosts(dom, 'live-remote')) {
    assert.equal(typeof body.computer_use_remote_access, 'boolean');
    if (body.computer_use_remote_access) assert.equal(typeof body.computer_use_remote_profile, 'string');
    else assert.equal('computer_use_remote_profile' in body, false);
  }
  control.destroy();
});

test('stale live remote grant stays revocable when its profile vanishes or support is missing', async () => {
  let ref: any;
  const env = setupLive({
    id: 'live-remote-stale',
    agent: {
      whiteboard_only_rev: 1, process: true,
      computer_use_remote_access: true, computer_use_remote_profile: 'gone-host', computer_use_remote_access_effective: true,
    },
    support: remoteSupport([REMOTE_PROFILES[0]]),
    fetchImpl: remoteSettingsRoute(() => ref, () => ['wsl-build']),
  });
  ref = env.dom;
  const { dom, hooks } = env;
  const control = composer(hooks as any, dom.trigger as any, { on: false, rev: 1 });
  control.sync({ ...dom.agent });
  await flush();
  const pop = await openPanel(dom);

  const remote = rowIn(pop, 'computerUseRemote');
  assert.equal(remote.getAttribute('aria-checked'), 'true');
  assert.equal(remote.disabled, false);
  assert.equal(remote.parentNode.querySelector('.d-sc-hint').textContent, 'js.controls.computer_remote_missing(gone-host)');
  assert.deepEqual(profileRadios(pop).map((r: any) => [r.dataset.remoteProfile, r.getAttribute('aria-checked'), r.disabled]),
    [['wsl-build', 'false', false], ['gone-host', 'true', true]]);
  assert.deepEqual(remotePosts(dom, 'live-remote-stale'), [], 'opening never rebinds to another profile');
  remote.click();
  await flush();
  assert.deepEqual(remotePosts(dom, 'live-remote-stale'), [{ computer_use_remote_access: false }]);
  assert.equal(rowIn(pop, 'computerUseRemote').getAttribute('aria-checked'), 'false');
  control.destroy();

  // A daemon that no longer advertises the remote grant still lets a stale grant be revoked.
  let oldRef: any;
  const old = setupLive({
    id: 'live-remote-old',
    agent: { whiteboard_only_rev: 1, process: true, computer_use_remote_access: true, computer_use_remote_profile: 'wsl-build' },
    support: [{ harness: 'claude', lead: true, available: true, computer_use_access: true, curl_slots: true }],
    fetchImpl: remoteSettingsRoute(() => oldRef, () => ['wsl-build']),
  });
  oldRef = old.dom;
  const c2 = composer(old.hooks as any, old.dom.trigger as any, { on: false, rev: 1 });
  c2.sync({ ...old.dom.agent });
  await flush();
  const pop2 = await openPanel(old.dom);
  const staleRow = rowIn(pop2, 'computerUseRemote');
  assert.equal(staleRow.parentNode.hidden, false);
  assert.equal(staleRow.disabled, false);
  assert.equal(profileRadios(pop2)[0].disabled, true, 'without support a profile cannot be rebound');
  profileRadios(pop2)[0].click();
  ownerFor('live-remote-old').pickProfile('wsl-build', tr);
  await flush();
  assert.deepEqual(remotePosts(old.dom, 'live-remote-old'), []);
  staleRow.click();
  await flush();
  assert.deepEqual(remotePosts(old.dom, 'live-remote-old'), [{ computer_use_remote_access: false }]);
  assert.equal(rowIn(pop2, 'computerUseRemote').parentNode.hidden, true, 'revoked on an old daemon: the row hides again');
  ownerFor('live-remote-old').change('computerUseRemote', true, tr);
  await flush();
  assert.deepEqual(remotePosts(old.dom, 'live-remote-old'), [{ computer_use_remote_access: false }], 'no grant without support');
  c2.destroy();
});

test('old daemon hides remote control and never sends remote keys', async () => {
  const env = setupLive({ id: 'live-remote-none', agent: { whiteboard_only_rev: 1, process: true } });
  const { dom, hooks } = env;
  const control = composer(hooks as any, dom.trigger as any, { on: false, rev: 1 });
  control.sync({ ...dom.agent });
  await flush();
  const pop = await openPanel(dom);
  assert.equal(rowIn(pop, 'computerUseRemote').parentNode.hidden, true);
  assert.equal(pop.querySelector('[data-remote-profiles]').hidden, true);
  assert.equal(rowIn(pop, 'computerUse').parentNode.querySelector('.d-sc-name').textContent, 'js.computer_use.title');
  assert.equal(pop.querySelector('.d-sc-count').textContent, '0 / 6');
  ownerFor('live-remote-none').change('computerUseRemote', true, tr);
  ownerFor('live-remote-none').pickProfile('wsl-build', tr);
  await flush();
  rowIn(pop, 'computerUse').click();
  await flush();
  const bodies = postCalls(dom, '/agents/live-remote-none/settings').map((call: any) => call.body);
  assert.deepEqual(bodies, [{ computer_use_access: true }], 'local toggle writes only the local bit');
  control.destroy();
});

function listen(env: any, id: string) {
  return ownerFor(id).subscribe({ ...env.hooks, id, draw() {} } as any);
}

const eligible = (id: string) => ({
  id, backend: 'claude', status: 'idle', lead: true, can_control: true,
});

test('a released owner keeps its confirmed versioned state for the next owner', () => {
  const env = setupLive({ id: 'live-mem' });
  const first = ownerFor('live-mem');
  const off = listen(env, 'live-mem');
  first.page({ on: true, rev: 7, preRouter: { on: true, rev: 4 } });
  off();

  const next = ownerFor('live-mem');
  assert.notEqual(next, first, 'the owner object is released');
  assert.deepEqual(next.info(), { on: true, rev: 7, preRouter: { on: true, rev: 4 } });
  assert.equal(next.on, true);
  assert.equal(next.preRouterOn, true);
  const offNext = next.subscribe({ ...env.hooks, draw() {} } as any);

  next.page({ on: false, rev: 0, preRouter: { on: false, rev: 0 } });
  next.page({ on: false, rev: 6 });
  next.accept({ ...eligible('live-mem'), whiteboard_only: false, whiteboard_only_rev: 5 } as any);
  assert.deepEqual(next.info(), { on: true, rev: 7, preRouter: { on: true, rev: 4 } },
    'rev-0 and lower-rev state cannot roll the restored state back');
  next.page({ on: false, rev: 8 });
  assert.deepEqual(next.info(), { on: false, rev: 8, preRouter: { on: true, rev: 4 } },
    'a higher revision applies, the pre-router axis stays');
  offNext();

  const again = ownerFor('live-mem');
  assert.equal(again.info().rev, 8, 'the seed is consumed and re-recorded on the next release');
});

test('axes without a positive revision are not remembered', () => {
  const env = setupLive({ id: 'live-axis' });
  const off = listen(env, 'live-axis');
  ownerFor('live-axis').page({ on: true, rev: 3 });
  off();
  assert.deepEqual(ownerFor('live-axis').info(), { on: true, rev: 3, preRouter: { on: false, rev: 0 } });

  const unversioned = setupLive({ id: 'live-none' });
  const offNone = listen(unversioned, 'live-none');
  ownerFor('live-none').page({ on: true, rev: 0 });
  offNone();
  assert.deepEqual(ownerFor('live-none').info(), { on: false, rev: 0, preRouter: { on: false, rev: 0 } });
});

test('an in-flight optimistic value is never remembered', () => {
  const env = setupLive({ id: 'live-opt' });
  setGlobal('fetch', () => new Promise(() => {}));
  const first = ownerFor('live-opt');
  const off = listen(env, 'live-opt');
  first.accept(eligible('live-opt') as any);
  first.page({ on: false, rev: 2 });
  first.change('whiteboardOnly', true, tr);
  assert.equal(first.on, true, 'optimistic value is shown');
  assert.equal(first.info().on, false, 'info reports the confirmed value');
  off();

  const next = ownerFor('live-opt');
  assert.equal(next.on, false);
  assert.deepEqual(next.info(), { on: false, rev: 2, preRouter: { on: false, rev: 0 } });
});

test('released state is bounded and evicts the oldest session', () => {
  const env = setupLive({ id: 'live-cap' });
  for (let i = 0; i < 40; i++) {
    const id = 'live-cap-' + i;
    const off = listen(env, id);
    ownerFor(id).page({ on: true, rev: 1 });
    off();
  }
  assert.equal(ownerFor('live-cap-0').info().rev, 0, 'oldest entry was evicted');
  assert.equal(ownerFor('live-cap-7').info().rev, 0);
  assert.equal(ownerFor('live-cap-8').info().rev, 1, 'the most recent 32 survive');
  assert.equal(ownerFor('live-cap-39').info().rev, 1);
});

function addSessionGear(dom: any, id: string, worktree?: string) {
  let root = dom.body.querySelector('#rail');
  if (!root) {
    root = dom.document.createElement('aside');
    root.id = 'rail';
    dom.body.appendChild(root);
  }
  const gear = dom.document.createElement('button');
  gear.className = 'r-config-gear';
  gear.dataset.scopeEntry = 'session';
  gear.dataset.settingsTarget = id;
  if (worktree !== undefined) gear.dataset.settingsWorktree = worktree;
  root.appendChild(gear);
  return gear;
}

function prepareEntry(value: string, source_scope = 'session', source_inherited?: boolean) {
  return { key: 'prepare.mode', value, source_scope, ...(source_inherited === undefined ? {} : { source_inherited }) };
}

function prepareLive(t: TestContext, surface: 'composer' | 'rail', id: string, replies: unknown[]) {
  const env = setupLive({
    id, model: false,
    fetchImpl(url: string, _init: unknown, call: any) {
      if (!url.startsWith('/api/config/')) return env.dom.route(call);
      const reply = replies.shift();
      if (reply instanceof Error) throw reply;
      return reply;
    },
  });
  const { dom, hooks } = env;
  addSessionGear(dom, id + '-other', 'wrong-worktree');
  const host = dom.document.createElement('div');
  dom.body.appendChild(host);
  const control = surface === 'rail'
    ? rail(hooks, host, () => {}, () => {})
    : composer(hooks, dom.trigger, { on: false, rev: 0 });
  t.after(() => control.destroy());
  const owner = ownerFor(id);
  const calls = () => dom.fetchCalls.filter((c: any) => c.url.startsWith('/api/config/'));
  async function open(agent = dom.agent) {
    control.sync(agent);
    if (surface === 'composer') return openPanel(dom);
    await flush();
    return host;
  }
  return { ...env, owner, control, calls, open };
}

function assertPrepareRead(call: any, session: string, worktree: string) {
  assert.equal(call.method, 'GET');
  const url = new URL(call.url, 'http://localhost');
  assert.equal(url.pathname, '/api/config/snapshot');
  assert.equal(url.searchParams.size, 4);
  assert.deepEqual(Object.fromEntries(url.searchParams), { scope: 'session', target: session, session, worktree });
}

for (const surface of ['composer', 'rail'] as const) {
  test(surface + ' prepare mode binds exact session metadata, sets and resets to an ancestor override', async t => {
    const id = 'prepare-' + surface;
    const worktree = surface === 'rail' ? 'folder:plain+one' : 'git:branch&two';
    const context = { session: id, worktree };
    const { dom, open, owner, calls, hookState } = prepareLive(t, surface, id, [
      { scope: 'session', target: id, context, entries: [
        { key: 'workflow.mode', value: 'wsflow' }, prepareEntry('warn'),
      ] },
      { entry: prepareEntry('enforce', 'session', false) },
      { entry: prepareEntry('shadow', 'session', true) },
    ]);
    addSessionGear(dom, id, worktree);
    const pop = await open();
    assertPrepareRead(calls()[0], id, worktree);
    const group = rowIn(pop, 'prepareMode');
    const reset = group.querySelector('[data-prepare-reset]');
    assert.equal(reset.hidden, false, 'session source with omitted false is an own override');
    assert.deepEqual(owner.view(tr).prepare, { mode: 'warn', overridden: true });
    group.querySelector('[data-prepare-mode="enforce"]').click();
    await flush();
    assert.deepEqual(owner.view(tr).prepare, { mode: 'enforce', overridden: true, changed: true });
    reset.click();
    await flush();
    assert.deepEqual(owner.view(tr).prepare, { mode: 'shadow', overridden: false, changed: true });
    assert.equal(group.querySelector('[data-prepare-mode="shadow"]').getAttribute('aria-checked'), 'true');
    assert.equal(reset.hidden, true);
    owner.prepare('');
    owner.prepare('shadow');
    const body = { scope: 'session', target: id, context, key: 'prepare.mode' };
    assert.deepEqual(calls().slice(1).map((c: any) => [c.method, c.url, c.body]), [
      ['POST', '/api/config/set', { ...body, value: 'enforce' }],
      ['POST', '/api/config/reset', body],
    ]);
    assert.deepEqual(hookState.warn, []);
  });

  test(surface + ' prepare mode waits for exact late rail metadata and retires a missing gear', async t => {
    const id = 'late-' + surface;
    const { dom, open, owner, calls, control, hookState } = prepareLive(t, surface, id, [
      { entries: [prepareEntry('off', 'builtin')] },
    ]);
    const pop = await open();
    const gear = addSessionGear(dom, id);
    control.sync(dom.agent);
    owner.prepare('warn');
    assert.equal(calls().length, 0);
    assert.equal(pop.querySelector('[data-control="prepareMode"]'), null);
    gear.dataset.settingsWorktree = 'late-folder';
    control.sync(dom.agent);
    await flush();
    assertPrepareRead(calls()[0], id, 'late-folder');
    const group = rowIn(pop, 'prepareMode');
    assert.equal(group.hidden, false);
    assert.equal(group.querySelector('[data-prepare-reset]').hidden, true);
    gear.remove();
    group.querySelector('[data-prepare-mode="warn"]').click();
    assert.equal(group.hidden, true);
    assert.equal(owner.view(tr).prepare, undefined);
    assert.equal(calls().length, 1);
    assert.deepEqual(hookState.warn, []);
  });

  test(surface + ' prepare mode skips read-only viewers, child, companion and inactive sessions', async t => {
    const id = 'ineligible-' + surface;
    const { dom, open, owner, calls, control } = prepareLive(t, surface, id, []);
    addSessionGear(dom, id, 'listed');
    const pop = await open({ ...dom.agent, can_control: false });
    for (const change of [
      { can_control: false }, { lead: false }, { is_child: true }, { parent: {} }, { parent_id: 'parent' },
      { companion_role: 'sidecar' }, { status: 'closed' }, { status: 'handed_off' },
    ]) {
      control.sync({ ...dom.agent, ...change });
      owner.prepare('warn');
      assert.equal(pop.querySelector('[data-control="prepareMode"]'), null);
    }
    assert.equal(calls().length, 0);
  });

  for (const [reason, reply, warn] of [
    ['missing entry', { entries: [{ key: 'workflow.mode', value: 'off' }] }, false],
    ['404', { status: 404 }, false],
    ['400', { status: 400 }, true],
    ['503', { status: 503 }, true],
    ['transport error', new Error('offline'), true],
    ['invalid mode', { entries: [prepareEntry('unknown')] }, true],
    ['mismatched target', { target: 'other', entries: [prepareEntry('warn')] }, true],
  ] as const) {
    test(surface + ' prepare mode stays unavailable on snapshot ' + reason, async t => {
      const id = 'snapshot-' + surface + '-' + reason;
      const { dom, open, owner, calls, control, hookState } = prepareLive(t, surface, id, [reply]);
      addSessionGear(dom, id, 'listed');
      const pop = await open();
      control.sync({ ...dom.agent });
      owner.prepare('enforce');
      owner.prepare('');
      assert.equal(pop.querySelector('[data-control="prepareMode"]'), null);
      assert.equal(calls().length, 1, 'no writes or retry on ordinary agent polls');
      assertPrepareRead(calls()[0], id, 'listed');
      assert.deepEqual(hookState.warn, warn ? ['js.controls.prepare.read_error'] : []);
      if (warn) assert.equal(pop.querySelector('.d-sc-notice').textContent, hookState.warn[0]);
    });
  }

  test(surface + ' prepare mode rolls back refused set and reset with readable diagnostics', async t => {
    const id = 'refused-' + surface;
    const refusal = (message: string) => ({ status: 400, body: { error: { code: 'invalid', message } } });
    const { dom, open, owner, calls, hookState } = prepareLive(t, surface, id, [
      { entries: [prepareEntry('off', 'project')] },
      refusal('Cannot set'), { entry: prepareEntry('warn') }, refusal('Cannot reset'),
      { status: 502, body: '<html>gateway</html>' }, new Error('offline'),
    ]);
    addSessionGear(dom, id, 'listed');
    const group = rowIn(await open(), 'prepareMode');
    const warn = group.querySelector('[data-prepare-mode="warn"]');
    const reset = group.querySelector('[data-prepare-reset]');
    warn.click();
    assert.equal(warn.getAttribute('aria-checked'), 'true');
    assert.equal(warn.getAttribute('aria-disabled'), 'true');
    reset.click();
    owner.prepare('shadow');
    await flush();
    assert.equal(calls().length, 2, 'pending set suppresses duplicate actions');
    assert.equal(warn.getAttribute('aria-checked'), 'false');
    assert.equal(warn.getAttribute('aria-disabled'), 'false');
    assert.equal(reset.hidden, true);
    assert.deepEqual(owner.view(tr).prepare, { mode: 'off', overridden: false });
    assert.deepEqual(hookState.warn, ['Cannot set']);
    warn.click();
    await flush();
    for (const diagnostic of ['Cannot reset', 'js.controls.prepare.write_error', 'js.controls.prepare.write_error']) {
      reset.click();
      assert.equal(reset.getAttribute('aria-disabled'), 'true');
      await flush();
      assert.equal(reset.hidden, false);
      assert.equal(reset.getAttribute('aria-disabled'), 'false');
      assert.equal(hookState.warn.at(-1), diagnostic);
      assert.deepEqual(owner.view(tr).prepare, { mode: 'warn', overridden: true, changed: true });
    }
    assert.equal(hookState.warn.length, 4);
    assert.equal(calls().length, 6);
  });

  test(surface + ' prepare mode ignores a late snapshot after the gear changes', async t => {
    let finish!: (data: unknown) => void;
    const late = new Promise(resolve => { finish = resolve; });
    const id = 'stale-read-' + surface;
    const { dom, open, owner, calls, control, hookState } = prepareLive(t, surface, id, [
      late, { entries: [prepareEntry('shadow', 'global')] },
    ]);
    const gear = addSessionGear(dom, id, 'old');
    const pop = await open();
    owner.prepare('warn');
    assert.equal(calls().length, 1);
    assert.equal(pop.querySelector('[data-control="prepareMode"]'), null);
    gear.dataset.settingsWorktree = 'current';
    control.sync(dom.agent);
    await flush();
    assertPrepareRead(calls()[1], id, 'current');
    assert.equal(calls()[0].init.signal.aborted, true);
    finish({ entries: [prepareEntry('enforce')] });
    await flush();
    assert.deepEqual(owner.view(tr).prepare, { mode: 'shadow', overridden: false });
    assert.deepEqual(hookState.warn, []);
  });

  test(surface + ' prepare mode reads fresh state after control returns during a pending write', async t => {
    let finish!: (data: unknown) => void;
    const late = new Promise(resolve => { finish = resolve; });
    const id = 'stale-write-' + surface;
    const { dom, open, owner, calls, control, hookState } = prepareLive(t, surface, id, [
      { entries: [prepareEntry('warn')] }, late, { entries: [prepareEntry('off', 'project')] },
    ]);
    addSessionGear(dom, id, 'listed');
    const pop = await open();
    rowIn(pop, 'prepareMode').querySelector('[data-prepare-mode="enforce"]').click();
    control.sync({ ...dom.agent, can_control: false });
    control.sync(dom.agent);
    await flush();
    assert.equal(owner.view(tr).prepare, undefined);
    assert.equal(calls().length, 2, 'a new read must wait for the old write');
    finish({ status: 500, body: { error: { message: 'stale warning' } } });
    await flush();
    assertPrepareRead(calls()[2], id, 'listed');
    assert.deepEqual(owner.view(tr).prepare, { mode: 'off', overridden: false });
    assert.deepEqual(hookState.warn, []);
  });
}

test('composer prepare mode reopens against the same-origin shell owner and ignores frame gears', async t => {
  const id = 'prepare-frame';
  const shell = fixture.createDom();
  shell.root.dataset.mode = 'shell';
  const gear = addSessionGear(shell, id, 'shell-folder');
  let finish!: (data: unknown) => void;
  const late = new Promise(resolve => { finish = resolve; });
  const replies = [{ entries: [prepareEntry('warn')] }, late];
  const { dom, hooks, hookState } = setupLive({
    id, model: false,
    fetchImpl: (url: string, _init: unknown, call: any) => url.startsWith('/api/config/')
      ? replies.shift() : dom.route(call),
  });
  addSessionGear(dom, id, 'frame-folder');
  const owner = ownerFor(id);
  const lookups: string[] = [];
  shell.window.WsSessionControls = {
    ownerFor(target: string) { lookups.push(target); return owner; },
  };
  dom.window.parent = shell.window;
  const control = composer(hooks, dom.trigger, { on: false, rev: 0 });
  t.after(() => control.destroy());
  control.sync(dom.agent);
  assert.deepEqual(lookups, [id]);
  const reads = () => dom.fetchCalls.filter((c: any) => c.url.startsWith('/api/config/'));
  assert.equal(reads().length, 0);
  await openPanel(dom);
  assertPrepareRead(reads()[0], id, 'shell-folder');
  assert.equal(owner.view(tr).prepare?.mode, 'warn');
  dom.trigger.click();
  gear.dataset.settingsWorktree = 'moved';
  const reopened = await openPanel(dom);
  assertPrepareRead(reads()[1], id, 'moved');
  assert.equal(reopened.querySelector('[data-control="prepareMode"]'), null);
  dom.trigger.click();
  assert.equal(reads()[1].init.signal.aborted, true);
  finish({ status: 500 });
  await flush();
  assert.equal(owner.view(tr).prepare, undefined);
  assert.deepEqual(hookState.warn, []);
  assert.equal(reads().length, 2);
});

const workflowHarness = {
  harness: 'claude', lead: true, available: true, computer_use_access: false,
  workflow_mode: true, workflow_prefer_subagent: true,
};

const workflowAgent = {
  workflow_mode_effective: 'wsflow', workflow_mode_workspace: 'wsflow',
  workflow_prefer_subagent: 'on', workflow_prefer_subagent_workspace: 'on',
} as const;

async function openWorkflow(id: string, replies: unknown[] = [], support: object = workflowHarness) {
  const path = '/agents/' + encodeURIComponent(id) + '/workflow-settings';
  const env = setupLive({
    id, model: false, agent: workflowAgent, support: [support],
    fetchImpl: (url: string, _init: unknown, call: any) => {
      if (call.method !== 'POST' || url !== path) return env.dom.route(call);
      const reply = replies.shift();
      if (reply instanceof Error) throw reply;
      return reply;
    },
  });
  const { dom, hooks } = env;
  const control = composer(hooks, dom.trigger, { on: false, rev: 0 });
  control.sync({ ...dom.agent });
  const pop = await openPanel(dom);
  const owner = ownerFor(id);
  const posts = () => dom.fetchCalls.filter((call: any) => call.method === 'POST')
    .map((call: any) => [call.url, call.body]);
  return { ...env, control, owner, pop, path, posts };
}

test('live workflow actions post exactly one field each and reconcile the response before the next poll', async t => {
  const { dom, control, owner, hookState, pop, path, posts } = await openWorkflow('live-workflow', [
    { ok: true, workflow_mode: { status: 'queued', from_mode: 'wsflow', to_mode: 'vanilla' } },
    { ok: true, workflow_prefer_subagent: 'off' },
    // Clearing an own value can uncover a parent override instead of the workspace default.
    { ok: true, workflow_mode: { status: 'already_applied', mode: 'vanilla' } },
    { ok: true, workflow_prefer_subagent: 'off' },
  ]);
  t.after(() => control.destroy());
  const vanilla = pop.querySelector('[data-workflow-mode="vanilla"]');
  const posture = rowIn(pop, 'workflowPreferSubagent');
  const modeReset = pop.querySelector('[data-workflow-reset="mode"]');
  const postureReset = pop.querySelector('[data-workflow-reset="posture"]');
  const before = hookState.refresh;
  const oldRead = control.beginRead();
  await holdRow(dom, vanilla, 500);
  oldRead({ ...dom.agent });
  assert.equal(vanilla.getAttribute('aria-pressed'), 'true');
  assert.equal(modeReset.disabled, false);
  assert.equal(postureReset.disabled, true);
  posture.click();
  await flush();
  assert.equal(posture.getAttribute('aria-checked'), 'false');
  assert.equal(postureReset.disabled, false);
  await holdRow(dom, modeReset, 500);
  assert.equal(modeReset.disabled, true);
  assert.equal(vanilla.getAttribute('aria-pressed'), 'true');
  assert.equal(postureReset.disabled, false);
  postureReset.click();
  await flush();
  assert.equal(postureReset.disabled, true);
  assert.equal(posture.getAttribute('aria-checked'), 'false');
  assert.equal(hookState.saved.length, 4);
  assert.equal(hookState.refresh, before + 4);
  assert.deepEqual(hookState.warn, []);

  await owner.workflow({ workflow_mode: '' }, tr);
  await owner.workflow({ workflow_prefer_subagent: '' }, tr);
  assert.deepEqual(posts(), [
    [path, { workflow_mode: 'vanilla' }], [path, { workflow_prefer_subagent: 'off' }],
    [path, { workflow_mode: '' }], [path, { workflow_prefer_subagent: '' }],
  ]);
  assert.equal(dom.fetchCalls.some((call: any) => call.url.startsWith('/api/config/')), false);

  control.beginRead()({ ...dom.agent });
  assert.equal(vanilla.getAttribute('aria-pressed'), 'false');
  assert.equal(posture.getAttribute('aria-checked'), 'true');
});

test('live workflow rows require independent harness capabilities and effective and workspace evidence', async t => {
  const { dom, control, owner, pop, posts } = await openWorkflow('workflow-support', [], {
    harness: 'claude', lead: true, available: true, computer_use_access: false,
  });
  t.after(() => control.destroy());
  assert.equal(pop.querySelector('[data-control="workflowMode"]'), null);
  assert.equal(pop.querySelector('.d-sc-workflow-posture'), null);
  await owner.workflow({ workflow_mode: 'vanilla' }, tr);
  await owner.workflow({ workflow_prefer_subagent: 'off' }, tr);

  function supported(mode: boolean, posture: boolean) {
    const s = owner.view(tr);
    assert.deepEqual([s.workflowModeSupported, s.workflowPreferSubagentSupported], [mode, posture]);
  }
  owner.support([{ ...workflowHarness, workflow_prefer_subagent: false }]);
  supported(true, false);
  const mode = rowIn(pop, 'workflowMode');
  assert.equal(mode.hidden, false);
  owner.support([{ ...workflowHarness, workflow_mode: false }]);
  supported(false, true);
  assert.equal(mode.hidden, true);
  const posture = pop.querySelector('.d-sc-workflow-posture');
  assert.equal(posture.hidden, false);
  owner.support([workflowHarness]);
  for (const field of ['workflow_mode_effective', 'workflow_mode_workspace']) {
    control.sync({ ...dom.agent, [field]: undefined });
    supported(false, true);
    await owner.workflow({ workflow_mode: 'vanilla' }, tr);
  }
  for (const field of ['workflow_prefer_subagent', 'workflow_prefer_subagent_workspace']) {
    control.sync({ ...dom.agent, [field]: undefined });
    supported(true, false);
    await owner.workflow({ workflow_prefer_subagent: 'off' }, tr);
  }
  control.sync({ ...dom.agent });
  supported(true, true);
  control.support(false);
  supported(false, false);
  assert.equal(mode.hidden, true);
  assert.equal(posture.hidden, true);
  assert.deepEqual(posts(), []);
});

test('workflow writes require an available lead harness and a top-level live lead', async t => {
  const { dom, control, owner, posts } = await openWorkflow('workflow-eligibility');
  t.after(() => control.destroy());
  async function denied() {
    const s = owner.view(tr);
    assert.equal(s.workflowModeSupported, false);
    assert.equal(s.workflowPreferSubagentSupported, false);
    await owner.workflow({ workflow_mode: 'vanilla' }, tr);
    await owner.workflow({ workflow_prefer_subagent: 'off' }, tr);
    assert.deepEqual(posts(), []);
  }
  for (const change of [{ available: false }, { available: undefined }, { lead: false }, { harness: 'other' }]) {
    owner.support([{ ...workflowHarness, ...change }]);
    await denied();
  }
  owner.support([workflowHarness]);
  for (const change of [
    { lead: false }, { is_child: true }, { parent: {} }, { parent_id: 'other' },
    { companion_role: 'sidecar' }, { status: 'closed' }, { status: 'handed_off' },
  ]) {
    control.sync({ ...dom.agent, ...change });
    await denied();
  }
});

test('workflow actions respect can_control, active values and plain folder restrictions', async t => {
  const { dom, control, owner, pop, posts } = await openWorkflow('workflow-access');
  t.after(() => control.destroy());
  const state = {
    ...dom.agent, workflow_mode_effective: 'vanilla', workflow_mode_workspace: 'vanilla',
    workflow_mode_session_override: true, workflow_prefer_subagent_session_override: true,
  };
  control.sync({ ...state, can_control: false });
  const wsflow = pop.querySelector('[data-workflow-mode="wsflow"]');
  const posture = rowIn(pop, 'workflowPreferSubagent');
  const modeReset = pop.querySelector('[data-workflow-reset="mode"]');
  const postureReset = pop.querySelector('[data-workflow-reset="posture"]');
  for (const button of [wsflow, posture, modeReset, postureReset]) assert.equal(button.disabled, true);
  await owner.workflow({ workflow_mode: 'wsflow' }, tr);
  await owner.workflow({ workflow_prefer_subagent: 'off' }, tr);
  await owner.workflow({ workflow_mode: '' }, tr);
  await owner.workflow({ workflow_prefer_subagent: '' }, tr);
  control.sync({ ...state, workflow_mode_plain_folder: true });
  assert.equal(wsflow.disabled, true);
  for (const button of [posture, modeReset, postureReset]) assert.equal(button.disabled, false);
  await owner.workflow({ workflow_mode: 'wsflow' }, tr);
  await owner.workflow({ workflow_mode: 'vanilla' }, tr);
  await owner.workflow({ workflow_prefer_subagent: 'on' }, tr);
  assert.deepEqual(posts(), []);
});

test('a pending workflow write blocks duplicate actions and keeps unrelated changes from intervening polls', async t => {
  let finish!: (response: unknown) => void;
  const reply = new Promise(resolve => { finish = resolve; });
  const { dom, control, owner, pop, posts, path } = await openWorkflow('workflow-busy', [reply]);
  t.after(() => control.destroy());
  const pending = owner.workflow({ workflow_mode: 'vanilla' }, tr);
  const posture = rowIn(pop, 'workflowPreferSubagent');
  assert.equal(posture.disabled, true);
  await owner.workflow({ workflow_mode: 'vanilla' }, tr);
  await owner.workflow({ workflow_prefer_subagent: 'off' }, tr);
  control.beginRead()({ ...dom.agent, workflow_prefer_subagent: 'off' });
  finish({ ok: true, workflow_mode: { status: 'queued', from_mode: 'wsflow', to_mode: 'vanilla' } });
  await pending;
  assert.equal(owner.view(tr).workflowModeEffective, 'vanilla');
  assert.equal(posture.disabled, false);
  assert.equal(posture.getAttribute('aria-checked'), 'false');
  assert.deepEqual(posts(), [[path, { workflow_mode: 'vanilla' }]]);
});

test('failed workflow writes preserve confirmed values, map busy conflicts and request fresh state', async t => {
  const { control, owner, hookState, pop, posts, path } = await openWorkflow('workflow-refused', [
    { status: 409, body: 'conversation_busy\n' },
    { status: 409, body: 'other_conflict' },
    { status: 500, body: 'write failed' },
    { ok: true },
    new Error('offline'),
  ]);
  t.after(() => control.destroy());
  const before = hookState.refresh;
  const mode = { workflow_mode: 'vanilla' } as const;
  const posture = { workflow_prefer_subagent: 'off' } as const;
  const errors = [
    'js.workflow_mode.banner.conflict_busy', 'other_conflict', 'write failed', 'HTTP 200', 'js.post.unreachable',
  ];
  for (const [i, patch] of [mode, posture, posture, mode, posture].entries()) {
    await owner.workflow(patch, tr);
    const s = owner.view(tr);
    assert.equal(s.busy, false);
    assert.equal(s.notice, errors[i]);
    assert.equal(pop.querySelector('.d-sc-notice').textContent, errors[i]);
    assert.equal(s.workflowModeEffective, 'wsflow');
    assert.equal(s.workflowPreferSubagent, 'on');
    assert.equal(s.workflowModeSessionOverride, false);
    assert.equal(s.workflowPreferSubagentSessionOverride, false);
  }
  assert.deepEqual(hookState.warn, errors);
  assert.deepEqual(hookState.saved, []);
  assert.equal(hookState.refresh, before + errors.length);
  assert.deepEqual(posts(), [mode, posture, posture, mode, posture].map(patch => [path, patch]));
});

const liveSlots = [
  { id: 'slt_or', slot: 'openrouter', target_url: 'https://openrouter.ai/', visibility: 'explicit-grant', auth_method: 'bearer', linked_provider: 'openrouter' },
  { id: 'or', slot: 'default', target_url: 'https://openrouter.ai/api', visibility: 'default-shared', auth_method: 'bearer', linked_provider: 'openrouter' },
  { id: 'gh:ci', slot: 'ci', target_url: 'https://api.github.com/', visibility: 'explicit-grant', auth_method: 'bearer' },
  { id: 'gh:bot', slot: 'bot', target_url: 'https://api.github.com/repos', visibility: 'explicit-grant', auth_method: 'header' },
];

function slotReads(dom: any) {
  return dom.fetchCalls.filter((call: any) => call.method === 'GET' && String(call.url) === '/api/http-auth/slots').length;
}

test('live curl slot grants read owner metadata and write only trusted, listed grants', async () => {
  let refuse = false;
  const env = setupLive({
    id: 'live-slots',
    agent: { whiteboard_only_rev: 1, process: true, curl_slot_grants: ['gh:ci'] },
    curlSlots: liveSlots,
    fetchImpl: (_url: string, _init: any, call: any) => {
      if (refuse && call.method === 'POST' && call.body && 'curl_slot_grants' in call.body) {
        return env.dom.makeResponse(400, { error: 'unknown slot' });
      }
      return env.dom.route(call);
    },
  });
  const { dom, hooks } = env;
  const control = composer(hooks as any, dom.trigger as any, { on: false, rev: 1 });
  control.sync({ ...dom.agent });
  await flush();
  const pop = await openPanel(dom);
  assert.equal(slotReads(dom), 1, 'an eligible lead reads the slot list once on open');
  const slot = (id: string) => pop.querySelector('[data-curl-slot="' + id + '"]');
  assert.equal(slot('gh:ci').getAttribute('aria-checked'), 'true');
  assert.equal(slot('gh:bot').getAttribute('aria-checked'), 'false');
  assert.equal(slot('or'), null, 'default-shared slots stay read-only chips');

  slot('gh:bot').click();
  await flush();
  assert.equal(postCalls(dom, '/agents/live-slots/settings').length, 0, 'a synthetic click never writes a grant');
  trustedClick(slot('gh:bot'));
  await flush();
  let posts = postCalls(dom, '/agents/live-slots/settings');
  assert.deepEqual(posts[posts.length - 1].body, { curl_slot_grants: ['gh:bot', 'gh:ci'] });
  assert.equal(slot('gh:bot').getAttribute('aria-checked'), 'true');

  // Unlisted or default-shared additions never reach the wire.
  ownerFor('live-slots').change('curlSlotGrants', ['gh:bot', 'gh:ci', 'or'], tr);
  ownerFor('live-slots').change('curlSlotGrants', ['gh:bot', 'gh:ci', 'nope'], tr);
  await flush();
  assert.equal(postCalls(dom, '/agents/live-slots/settings').length, posts.length);

  assert.equal(slot('slt_or').getAttribute('aria-checked'), 'false');
  trustedClick(slot('slt_or'));
  await flush();
  assert.deepEqual(postCalls(dom, '/agents/live-slots/settings').at(-1).body, { curl_slot_grants: ['gh:bot', 'gh:ci', 'slt_or'] });
  assert.equal(slot('slt_or').getAttribute('aria-checked'), 'true');

  // A refused write rolls back and re-reads the list.
  refuse = true;
  const before = slotReads(dom);
  trustedClick(slot('gh:ci'));
  await flush();
  posts = postCalls(dom, '/agents/live-slots/settings');
  assert.deepEqual(posts[posts.length - 1].body, { curl_slot_grants: ['gh:bot', 'slt_or'] });
  assert.equal(slot('gh:ci').getAttribute('aria-checked'), 'true', 'refused revoke rolls back');
  assert.ok(slotReads(dom) > before, 'a refused grant write re-reads the slot list');
  control.destroy();
});

test('live curl slot list is never read without control and a late answer after losing it is dropped', async () => {
  const lan = setupLive({
    id: 'live-slots-lan',
    agent: { can_control: false, whiteboard_only_rev: 1, process: true, curl_slot_grants: ['gh:ci'] },
    curlSlots: liveSlots,
  });
  const c1 = composer(lan.hooks as any, lan.dom.trigger as any, { on: false, rev: 1 });
  c1.sync({ ...lan.dom.agent });
  await flush();
  const pop1 = await openPanel(lan.dom);
  assert.equal(slotReads(lan.dom), 0, 'no slot read without can_control');
  assert.equal(pop1.querySelector('[data-curl-slot]'), null);
  ownerFor('live-slots-lan').change('curlSlotGrants', [], tr);
  await flush();
  assert.equal(postCalls(lan.dom, '/agents/live-slots-lan/settings').length, 0, 'no grant write without can_control');
  c1.destroy();

  let release: () => void = () => {};
  const gate = new Promise<void>((resolve) => { release = resolve; });
  const late = setupLive({
    id: 'live-slots-late',
    agent: { whiteboard_only_rev: 1, process: true, curl_slot_grants: [] },
    curlSlots: liveSlots,
    fetchImpl: (_url: string, _init: any, call: any) => String(call.url) === '/api/http-auth/slots'
      ? gate.then(() => late.dom.route(call)) : late.dom.route(call),
  });
  const c2 = composer(late.hooks as any, late.dom.trigger as any, { on: false, rev: 1 });
  c2.sync({ ...late.dom.agent });
  await flush();
  const pop2 = await openPanel(late.dom);
  assert.equal(slotReads(late.dom), 1);
  assert.equal(pop2.querySelector('.d-sc-curl-empty').textContent, 'js.controls.curl_loading');
  c2.sync({ ...late.dom.agent, can_control: false });
  await flush();
  release();
  await flush();
  assert.equal(pop2.querySelector('[data-curl-slot]'), null, 'a late slot list after losing control is discarded');
  ownerFor('live-slots-late').change('curlSlotGrants', ['gh:ci'], tr);
  await flush();
  assert.equal(postCalls(late.dom, '/agents/live-slots-late/settings').length, 0);
  c2.destroy();
});
