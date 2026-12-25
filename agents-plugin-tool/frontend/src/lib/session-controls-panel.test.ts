import assert from 'node:assert/strict';
import test, { afterEach } from 'node:test';
import { createRequire } from 'node:module';
import { mount, permissionCount } from './session-controls-panel.ts';
import type { PanelOptions, PanelState } from './session-controls.ts';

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
    else delete (globalThis as Record<string, unknown>)[name];
  }
  savedGlobals.clear();
});

function baseState(over: Partial<PanelState> = {}): PanelState {
  return {
    capable: true,
    whiteboardOnly: false,
    revision: 1,
    whiteboardSidecar: false,
    sidecarSupported: true,
    sidecarBusy: false,
    userMessagePreRouter: false,
    preRouterSupported: false,
    dashboardSupported: true,
    dashboardControl: false,
    computerSupported: true,
    computerUse: false,
    computerUseRemote: false,
    curlSupported: true,
    curlAccess: false,
    readOnly: false,
    convHistory: false,
    extChat: [],
    plugins: [],
    hiring: false,
    hiringDisabled: false,
    hiringReason: '',
    safeStop: false,
    pending: [],
    busy: false,
    notice: '',
    ...over,
  };
}

interface Harness {
  dom: any;
  host: any;
  panel: ReturnType<typeof mount>;
  root: any;
  changes: unknown[][];
  stops: unknown[][];
  counters: { closes: number; resizes: number };
}

function mountPanel(state: PanelState, over: Partial<PanelOptions> = {}, opts: any = {}): Harness {
  const dom = fixture.createDom(opts);
  if (opts.hold !== false) fixture.installHoldConfirm(dom);
  setGlobal('window', dom.window);
  setGlobal('document', dom.document);
  setGlobal('localStorage', dom.localStorage);
  setGlobal('fetch', dom.fetch);
  setGlobal('Node', fixture.FakeNode);
  setGlobal('Element', fixture.El);
  const host = dom.document.createElement('div');
  dom.body.appendChild(host);
  const changes: unknown[][] = [];
  const stops: unknown[][] = [];
  const counters = { closes: 0, resizes: 0 };
  const panel = mount(host, {
    surface: 'composer',
    tr,
    change: (key, value) => { changes.push([key, value]); },
    stop: (key, held) => { stops.push([key, held]); },
    close: () => { counters.closes++; },
    resize: () => { counters.resizes++; },
    ...over,
  });
  panel.update(state);
  const root = host.querySelector('.d-session-controls');
  return { dom, host, panel, root, changes, stops, counters };
}

function row(h: Harness, key: string, scope?: any): any {
  return (scope || h.root).querySelector('[data-control="' + key + '"]');
}

function pointer(dom: any, el: any, type: string) {
  el.dispatchEvent(fixture.makeEvent(type, { button: 0, isPrimary: true, pointerId: 1, clientX: 10, clientY: 10 }));
}

function fireTimer(dom: any, ms: number) {
  const timer = dom.timers.find((entry: any) => entry.ms === ms);
  assert.ok(timer, ms + 'ms hold timer must be armed');
  dom.timers.splice(dom.timers.indexOf(timer), 1);
  timer.fn();
}

function key(el: any, keyName: string, extra: any = {}) {
  el.dispatchEvent(fixture.makeEvent('keydown', Object.assign({
    key: keyName, ctrlKey: false, metaKey: false, altKey: false, repeat: false,
  }, extra)));
}

test('panel mounts Layout B columns, summary chips, counter meter, and controls', () => {
  const h = mountPanel(baseState());
  assert.equal(h.root.dataset.surface, 'composer');
  assert.equal(h.root.getAttribute('role'), 'dialog');
  assert.equal(h.root.getAttribute('aria-label'), 'js.controls.title');
  assert.equal(h.root.hidden, false);
  assert.equal(h.root.querySelectorAll('.d-sc-column').length, 2);
  assert.equal(h.root.querySelectorAll('.d-sc-column')[0].getAttribute('aria-label'), 'js.controls.modes');
  assert.equal(h.root.querySelectorAll('.d-sc-column')[1].getAttribute('aria-label'), 'js.controls.permissions');
  const chips = h.root.querySelector('.d-sc-chips').children;
  assert.equal(chips.length, 3);
  assert.equal(chips[0].hidden, false, 'empty chip shown when off');
  assert.equal(chips[1].hidden, true, 'whiteboard chip hidden when off');
  assert.equal(chips[2].hidden, true, 'sidecar chip hidden when off');
  assert.equal(h.root.querySelector('.d-sc-count').textContent, '0 / 6');
  assert.equal(h.root.querySelectorAll('.d-sc-segment').length, 6);
  for (const keyName of ['whiteboardOnly', 'whiteboardSidecar', 'dashboardControl', 'convHistory', 'extChat', 'computerUse', 'curlAccess', 'hiring']) {
    assert.ok(row(h, keyName), keyName + ' row must render');
  }
  assert.equal(row(h, 'whiteboardOnly').getAttribute('aria-checked'), 'false');
  assert.equal(row(h, 'whiteboardOnly').getAttribute('title'), 'js.wbonly.on.title');
  assert.equal(row(h, 'whiteboardOnly').querySelector('.d-sc-hint').textContent, 'js.wbonly.on.title');
  assert.equal(h.root.querySelector('.d-sc-footer').querySelectorAll('.d-sc-reminder').length, 2);
  assert.equal(h.root.querySelector('.d-sc-notice').getAttribute('role'), 'status');
});

test('permissionCount and summary meter count each enabled permission once', () => {
  assert.equal(permissionCount({
    whiteboardOnly: true, whiteboardSidecar: true, userMessagePreRouter: false, dashboardControl: true,
    convHistory: true, extChat: ['a', 'b'], computerUse: true, computerUseRemote: false, curlAccess: true, hiring: true,
  }), 6);
  assert.equal(permissionCount({
    whiteboardOnly: false, whiteboardSidecar: false, userMessagePreRouter: false, dashboardControl: false,
    convHistory: false, extChat: [], computerUse: true, computerUseRemote: true, curlAccess: false, hiring: false,
  }), 2, 'local and remote desktop control count separately');
  const h = mountPanel(baseState({
    whiteboardOnly: true, whiteboardSidecar: true, dashboardControl: true,
    convHistory: true, extChat: ['a', 'b'], computerUse: true, curlAccess: true, hiring: true,
  }));
  assert.equal(h.root.querySelector('.d-sc-count').textContent, '6 / 6');
  assert.equal(h.root.querySelectorAll('.d-sc-segment.is-on').length, 6);
  const chips = h.root.querySelector('.d-sc-chips').children;
  assert.equal(chips[0].hidden, true);
  assert.equal(chips[1].hidden, false);
  assert.equal(chips[2].hidden, false);
  assert.equal(row(h, 'whiteboardSidecar').parentNode.hidden, false, 'sidecar sub row is visible');
  assert.equal(row(h, 'whiteboardOnly').getAttribute('aria-checked'), 'true');
  assert.equal(row(h, 'whiteboardOnly').getAttribute('title'), 'js.wbonly.off.title');
  assert.equal(row(h, 'extChat').querySelector('.d-sc-disclosure').textContent, '2');
  assert.equal(row(h, 'curlAccess').getAttribute('aria-checked'), 'true');
  assert.equal(row(h, 'hiring').getAttribute('aria-checked'), 'true');
});

test('draft surface toggles whiteboard instantly and excludes hiring/restart holds', () => {
  const h = mountPanel(baseState({ hiring: true }), { surface: 'new' });
  assert.equal(h.root.dataset.surface, 'new');
  assert.equal(h.root.getAttribute('role'), 'group');
  const board = row(h, 'whiteboardOnly');
  assert.equal(board.disabled, false);
  assert.equal(board.getAttribute('title'), 'js.lead.wb_only.hint');
  assert.equal(board.querySelector('.d-sc-hint').textContent, 'js.controls.whiteboard_hint');
  board.click();
  assert.deepEqual(h.changes, [['whiteboardOnly', true]]);
  assert.equal(row(h, 'hiring'), null, 'a draft never shows the Hiring row');
  assert.equal(h.root.querySelector('.d-sc-count').textContent, '0 / 5', 'draft meter counts only visible rows');
  assert.equal(h.root.querySelectorAll('.d-sc-segment').length, 5, 'draft meter has one segment per visible permission');
  assert.equal(h.root.querySelector('.d-sc-total').textContent, '5');
  assert.equal(h.root.querySelectorAll('.d-sc-restart').length, 0);
  assert.equal(h.root.querySelectorAll('[data-stop]').length, 0);
  // Draft has no hold controller at all.
  board.click();
  assert.deepEqual(h.changes, [['whiteboardOnly', true], ['whiteboardOnly', true]]);
});

test('live whiteboardOnly uses 500ms ON and 1500ms OFF holds with silent OFF cancellation', () => {
  const h = mountPanel(baseState());
  let board = row(h, 'whiteboardOnly');
  board.click();
  assert.deepEqual(h.changes, [], 'plain click never toggles a live whiteboard switch');

  // Early release ON warns and posts nothing.
  pointer(h.dom, board, 'pointerdown');
  assert.equal(board.getAttribute('data-hold-state'), 'holding');
  h.dom.window.dispatchEvent(fixture.makeEvent('pointerup', { pointerId: 1, clientX: 10, clientY: 10 }));
  assert.equal(board.classList.contains('d-hold-rejected'), true);
  assert.equal(h.dom.body.querySelector('.d-hold-reject-badge').textContent, 'js.wbonly.on.reject');
  assert.deepEqual(h.changes, []);

  // New press clears rejection; 500ms readiness then release confirms ON once.
  pointer(h.dom, board, 'pointerdown');
  assert.equal(h.dom.body.querySelector('.d-hold-reject-badge'), null);
  fireTimer(h.dom, 500);
  assert.equal(board.getAttribute('data-hold-state'), 'ready');
  h.dom.window.dispatchEvent(fixture.makeEvent('pointerup', { pointerId: 1, clientX: 10, clientY: 10 }));
  assert.deepEqual(h.changes, [['whiteboardOnly', true]]);

  h.panel.update(baseState({ whiteboardOnly: true, revision: 2 }));
  board = row(h, 'whiteboardOnly');
  assert.equal(board.getAttribute('aria-checked'), 'true');
  assert.equal(board.getAttribute('title'), 'js.wbonly.off.title');

  // OFF early release is silent (no badge) and leaves state untouched.
  pointer(h.dom, board, 'pointerdown');
  h.dom.window.dispatchEvent(fixture.makeEvent('pointerup', { pointerId: 1, clientX: 10, clientY: 10 }));
  assert.equal(h.dom.body.querySelector('.d-hold-reject-badge'), null);
  assert.equal(board.classList.contains('d-hold-rejected'), false);
  assert.deepEqual(h.changes, [['whiteboardOnly', true]]);

  // A revision change cancels a ready OFF hold.
  pointer(h.dom, board, 'pointerdown');
  fireTimer(h.dom, 1500);
  assert.equal(board.getAttribute('data-hold-state'), 'ready');
  h.panel.update(baseState({ whiteboardOnly: true, revision: 3 }));
  assert.equal(row(h, 'whiteboardOnly').getAttribute('data-hold-state'), null);
  h.dom.window.dispatchEvent(fixture.makeEvent('pointerup', { pointerId: 1, clientX: 10, clientY: 10 }));
  assert.deepEqual(h.changes, [['whiteboardOnly', true]]);

  // A full 1500ms OFF hold confirms once.
  pointer(h.dom, row(h, 'whiteboardOnly'), 'pointerdown');
  fireTimer(h.dom, 1500);
  h.dom.window.dispatchEvent(fixture.makeEvent('pointerup', { pointerId: 1, clientX: 10, clientY: 10 }));
  assert.deepEqual(h.changes, [['whiteboardOnly', true], ['whiteboardOnly', false]]);
});

test('without WsHoldConfirm live whiteboardOnly fails closed', () => {
  const h = mountPanel(baseState(), {}, { hold: false });
  const board = row(h, 'whiteboardOnly');
  assert.equal(board.disabled, true);
  board.click();
  key(board, ' ');
  key(board, 'Enter');
  h.dom.window.dispatchEvent(fixture.makeEvent('keyup', { key: ' ' }));
  assert.deepEqual(h.changes, []);
});

test('sidecar gating, busy state, and unsupported hint', () => {
  const h = mountPanel(baseState());
  let sidecar = row(h, 'whiteboardSidecar');
  assert.equal(sidecar.disabled, true, 'sidecar requires whiteboard-only ON');
  assert.equal(sidecar.querySelector('.d-sc-hint').textContent, 'js.controls.sidecar_hint');

  h.panel.update(baseState({ whiteboardOnly: true, whiteboardSidecar: true, revision: 2 }));
  sidecar = row(h, 'whiteboardSidecar');
  assert.equal(sidecar.disabled, false);
  assert.equal(sidecar.getAttribute('aria-checked'), 'true');
  sidecar.click();
  assert.deepEqual(h.changes, [['whiteboardSidecar', false]]);

  h.panel.update(baseState({ whiteboardOnly: true, whiteboardSidecar: true, sidecarBusy: true, revision: 3 }));
  sidecar = row(h, 'whiteboardSidecar');
  assert.equal(sidecar.disabled, true);
  assert.equal(sidecar.querySelector('.d-sc-hint').textContent, 'js.controls.sidecar_busy');

  h.panel.update(baseState({ whiteboardOnly: true, whiteboardSidecar: true, sidecarSupported: false, revision: 4 }));
  sidecar = row(h, 'whiteboardSidecar');
  assert.equal(sidecar.disabled, true);
  assert.equal(sidecar.querySelector('.d-sc-hint').textContent, 'js.controls.unsupported');
  sidecar.click();
  assert.deepEqual(h.changes, [['whiteboardSidecar', false]]);
});

test('extChat expands plugins and preserves disappeared grants until revoked', () => {
  const plugins = [
    { plugin_id: 'p1', display_name: 'Plugin One', status: 'ready' },
    { plugin_id: 'p2', display_name: 'Plugin Two', status: 'stopped' },
  ];
  const h = mountPanel(baseState({ extChat: ['gone', 'p1'], plugins }));
  const chat = row(h, 'extChat');
  assert.equal(chat.getAttribute('aria-expanded'), 'false');
  assert.equal(chat.querySelector('.d-sc-disclosure').textContent, '2');
  const list = chat.parentNode.querySelector('.d-sc-sub[role="group"]');
  assert.equal(list.hidden, true);
  chat.click();
  assert.equal(chat.getAttribute('aria-expanded'), 'true');
  assert.equal(list.hidden, false);
  const rows = list.querySelectorAll('[data-plugin-id]');
  assert.equal(rows.length, 3);
  assert.deepEqual(rows.map((r: any) => r.dataset.pluginId), ['p1', 'p2', 'gone']);
  const gone = list.querySelector('[data-plugin-id="gone"]');
  assert.equal(gone.getAttribute('aria-checked'), 'true');
  assert.equal(gone.querySelector('.d-sc-hint').textContent, 'js.lead.ext_chat.status.unavailable');
  const p1 = list.querySelector('[data-plugin-id="p1"]');
  assert.equal(p1.getAttribute('aria-checked'), 'true');
  assert.equal(p1.querySelector('.d-sc-hint').textContent, '');
  const p2 = list.querySelector('[data-plugin-id="p2"]');
  assert.equal(p2.getAttribute('aria-checked'), 'false');
  assert.equal(p2.querySelector('.d-sc-hint').textContent, 'js.lead.ext_chat.status.stopped');
  p2.click();
  assert.deepEqual(h.changes, [['extChat', ['gone', 'p1', 'p2']]]);

  // Plugin p2 disappears from the catalog while still granted: keep its row.
  h.panel.update(baseState({ extChat: ['gone', 'p1', 'p2'], plugins: [plugins[0]!], revision: 2 }));
  const kept = list.querySelector('[data-plugin-id="p2"]');
  assert.ok(kept, 'disappeared grant row stays visible');
  assert.equal(kept.getAttribute('aria-checked'), 'true');
  assert.equal(kept.querySelector('.d-sc-hint').textContent, 'js.lead.ext_chat.status.unavailable');
  kept.click();
  assert.deepEqual(h.changes, [['extChat', ['gone', 'p1', 'p2']], ['extChat', ['gone', 'p1']]]);

  // Empty selection and empty catalog collapse the list.
  h.panel.update(baseState({ extChat: [], plugins: [], revision: 3 }));
  const collapsed = row(h, 'extChat');
  assert.equal(collapsed.getAttribute('aria-expanded'), 'false');
  assert.equal(collapsed.querySelector('.d-sc-disclosure').textContent, 'js.dc.off');
  const collapsedList = collapsed.parentNode.querySelector('.d-sc-sub[role="group"]');
  assert.equal(collapsedList.hidden, true);
  assert.equal(collapsedList.children.length, 0);
  assert.equal(collapsed.disabled, true);
  assert.equal(collapsed.querySelector('.d-sc-hint').textContent, 'js.lead.ext_chat.empty');
});

test('restart bands render all four pending keys with held and safe stop buttons', () => {
  const pending = ['dashboardControl', 'convHistory', 'extChat', 'computerUse'] as const;
  const h = mountPanel(baseState({ pending: [...pending] }));
  const all = h.root.querySelectorAll('.d-sc-restart');
  assert.equal(all.length, 5, 'one band per restart key, including computerUseRemote');
  assert.equal(all.filter((b: any) => b.hidden).length, 1, 'the remote band stays hidden while not pending');
  const bands = all.filter((b: any) => !b.hidden);
  assert.equal(bands.length, 4);
  assert.deepEqual(bands.map((b: any) => b.querySelector('.d-sc-badge').getAttribute('data-restart')), [...pending]);
  assert.equal(bands.every((b: any) => b.hidden === false), true);
  const stops = h.root.querySelectorAll('[data-stop]').filter((s: any) => !s.parentNode.hidden);
  assert.deepEqual(stops.map((s: any) => s.getAttribute('data-stop')), [...pending]);
  for (const stop of stops) {
    assert.equal(stop.getAttribute('data-safe'), '0');
    assert.equal(stop.title, 'js.dc.stop_now · js.hold.hint');
    assert.equal(stop.disabled, false);
  }

  // Unsafe stop needs the hold gesture; a plain click does nothing.
  const stop = stops[0];
  stop.click();
  assert.deepEqual(h.stops, []);
  pointer(h.dom, stop, 'pointerdown');
  fireTimer(h.dom, 1500);
  h.dom.window.dispatchEvent(fixture.makeEvent('pointerup', { pointerId: 1, clientX: 10, clientY: 10 }));
  assert.deepEqual(h.stops, [['dashboardControl', true]]);

  // Safe stop activates on click and drops the hold hint.
  h.panel.update(baseState({ pending: [...pending], safeStop: true, revision: 2 }));
  const safeStops = h.root.querySelectorAll('[data-stop]').filter((s: any) => !s.parentNode.hidden);
  for (const item of safeStops) {
    assert.equal(item.getAttribute('data-safe'), '1');
    assert.equal(item.title, 'js.dc.stop_now');
  }
  safeStops[1].click();
  assert.deepEqual(h.stops, [['dashboardControl', true], ['convHistory', false]]);

  // No stop callback disables every stop button.
  h.panel.update(baseState({ pending: [...pending], safeStop: true, revision: 3 }));
  const noStop = mountPanel(baseState({ pending: [...pending], safeStop: true }), { stop: undefined });
  assert.equal(noStop.root.querySelectorAll('[data-stop]')[0].disabled, true);
});

test('without WsHoldConfirm unsafe stops disable and safe stops still click', () => {
  const pending = ['dashboardControl'] as const;
  const h = mountPanel(baseState({ pending: [...pending] }), {}, { hold: false });
  const stop = h.root.querySelector('[data-stop]');
  assert.equal(stop.disabled, true);
  stop.click();
  assert.deepEqual(h.stops, []);

  h.panel.update(baseState({ pending: [...pending], safeStop: true, revision: 2 }));
  const safe = h.root.querySelector('[data-stop]');
  assert.equal(safe.disabled, false);
  safe.click();
  assert.deepEqual(h.stops, [['dashboardControl', false]]);
});

test('hiring toggle respects disabled reason, draft state, and capability', () => {
  const h = mountPanel(baseState({ hiring: false, hiringDisabled: false }));
  let hiring = row(h, 'hiring');
  assert.equal(hiring.disabled, false);
  hiring.click();
  assert.deepEqual(h.changes, [['hiring', true]]);

  h.panel.update(baseState({ hiring: false, hiringDisabled: true, hiringReason: 'js.hire.root.lock.nested', revision: 2 }));
  hiring = row(h, 'hiring');
  assert.equal(hiring.disabled, true);
  assert.equal(hiring.querySelector('.d-sc-hint').textContent, 'js.hire.root.lock.nested');
  assert.equal(hiring.getAttribute('title'), 'js.hire.root.lock.nested');
  hiring.click();
  assert.deepEqual(h.changes, [['hiring', true]]);

  // Unsupported capabilities and read-only computer use / curl access show disabled hints.
  h.panel.update(baseState({
    capable: false, whiteboardOnly: true,
    dashboardSupported: false, computerSupported: false, curlSupported: false, readOnly: true,
    revision: 3,
  }));
  assert.equal(row(h, 'whiteboardOnly').hidden, true);
  assert.equal(h.root.querySelector('.d-sc-unavailable').hidden, false);
  assert.equal(row(h, 'dashboardControl').disabled, true);
  assert.equal(row(h, 'dashboardControl').querySelector('.d-sc-hint').textContent, 'js.controls.unsupported');
  assert.equal(row(h, 'computerUse').disabled, true);
  assert.equal(row(h, 'computerUse').querySelector('.d-sc-hint').textContent, 'js.controls.unsupported');
  assert.equal(row(h, 'curlAccess').disabled, true);
  assert.equal(row(h, 'curlAccess').querySelector('.d-sc-hint').textContent, 'js.controls.unsupported');
  assert.equal(row(h, 'whiteboardSidecar').disabled, true);

  h.panel.update(baseState({ computerSupported: true, curlSupported: true, readOnly: true, revision: 4 }));
  assert.equal(row(h, 'computerUse').querySelector('.d-sc-hint').textContent, 'js.computer_use.read_only');
  assert.equal(row(h, 'curlAccess').disabled, false, 'read-only still allows changing curlAccess toggle');
  assert.equal(row(h, 'curlAccess').querySelector('.d-sc-hint').textContent, 'js.controls.curl_read_only');
  assert.equal(row(h, 'curlAccess').getAttribute('title'), 'js.controls.curl_read_only');
  row(h, 'curlAccess').click();
  assert.deepEqual(h.changes, [['hiring', true], ['curlAccess', true]]);
  assert.equal([...h.root.querySelectorAll('.d-sc-badge')].some((badge: any) => badge.getAttribute('data-restart') === 'curlAccess'), false, 'curlAccess has no restart band');

  h.panel.update(baseState({ curlSupported: true, readOnly: false, revision: 5 }));
  assert.equal(row(h, 'curlAccess').querySelector('.d-sc-name').textContent, 'js.controls.curl');
  assert.equal(row(h, 'curlAccess').querySelector('.d-sc-hint').textContent, 'js.controls.curl_hint');
  assert.equal(row(h, 'curlAccess').getAttribute('title'), 'js.controls.curl_desc');
});

test('busy state disables all controls and shows notice text', () => {
  const h = mountPanel(baseState({ busy: true, notice: 'js.lead.controls.host', revision: 1 }));
  for (const keyName of ['whiteboardOnly', 'whiteboardSidecar', 'dashboardControl', 'convHistory', 'extChat', 'computerUse', 'curlAccess', 'hiring']) {
    assert.equal(row(h, keyName).disabled, true, keyName + ' disabled while busy');
  }
  assert.equal(h.root.querySelector('.d-sc-notice').textContent, 'js.lead.controls.host');
});

test('boardBusy gates only live whiteboardOnly while privileged controls stay busy', () => {
  const h = mountPanel(baseState({ busy: true, boardBusy: false, notice: 'js.lead.controls.host', revision: 1 }));
  const board = row(h, 'whiteboardOnly');
  assert.equal(board.disabled, false, 'live whiteboardOnly bypasses only the privileged busy gate');
  for (const keyName of ['whiteboardSidecar', 'dashboardControl', 'convHistory', 'extChat', 'computerUse', 'curlAccess', 'hiring']) {
    assert.equal(row(h, keyName).disabled, true, keyName + ' stays disabled while busy');
  }
  pointer(h.dom, board, 'pointerdown');
  fireTimer(h.dom, 500);
  h.dom.window.dispatchEvent(fixture.makeEvent('pointerup', { pointerId: 1, clientX: 10, clientY: 10 }));
  assert.deepEqual(h.changes, [['whiteboardOnly', true]]);

  h.panel.update(baseState({ busy: true, boardBusy: false, whiteboardOnly: true, revision: 2 }));
  pointer(h.dom, row(h, 'whiteboardOnly'), 'pointerdown');
  fireTimer(h.dom, 1500);
  h.dom.window.dispatchEvent(fixture.makeEvent('pointerup', { pointerId: 1, clientX: 10, clientY: 10 }));
  assert.deepEqual(h.changes, [['whiteboardOnly', true], ['whiteboardOnly', false]]);

  h.panel.update(baseState({ busy: false, boardBusy: true, revision: 3 }));
  assert.equal(row(h, 'whiteboardOnly').disabled, true, 'live boardBusy still disables whiteboardOnly');

  // Drafts ignore boardBusy and keep the shared busy gate.
  const draft = mountPanel(baseState({ busy: false, boardBusy: true }), { surface: 'new' });
  assert.equal(row(draft, 'whiteboardOnly').disabled, false);
  draft.panel.update(baseState({ busy: true, boardBusy: false, revision: 2 }));
  assert.equal(row(draft, 'whiteboardOnly').disabled, true, 'draft keeps the shared busy gate');
});

test('close, Escape, focus, resize, and destroy remove listeners and DOM', () => {
  const h = mountPanel(baseState());
  assert.equal(h.counters.resizes, 1, 'initial update resizes once');
  h.panel.update(baseState());
  assert.equal(h.counters.resizes, 1, 'unchanged update does not resize again');
  h.panel.update(baseState({ notice: 'changed', revision: 2 }));
  assert.equal(h.counters.resizes, 2);

  h.panel.focus();
  assert.equal(h.dom.document.activeElement, row(h, 'whiteboardOnly'));

  h.root.querySelector('.d-sc-close').click();
  assert.equal(h.counters.closes, 1);

  const esc = fixture.makeEvent('keydown', { key: 'Escape' });
  h.root.dispatchEvent(esc);
  assert.equal(esc.defaultPrevented, true);
  assert.equal(h.counters.closes, 2);

  const prevented = fixture.makeEvent('keydown', { key: 'Escape' });
  prevented.preventDefault();
  h.root.dispatchEvent(prevented);
  assert.equal(h.counters.closes, 2, 'already handled Escape is ignored');

  // All rows disabled: focus falls back to the close button.
  h.panel.update(baseState({ busy: true, revision: 3 }));
  h.panel.focus();
  assert.equal(h.dom.document.activeElement, h.root.querySelector('.d-sc-close'));

  // An armed hold is cancelled when the panel is destroyed.
  h.panel.update(baseState({ revision: 4 }));
  const board = row(h, 'whiteboardOnly');
  pointer(h.dom, board, 'pointerdown');
  assert.ok(h.dom.timers.some((t: any) => t.ms === 500));
  const noticeBefore = h.root.querySelector('.d-sc-notice').textContent;
  h.panel.destroy();
  assert.equal(h.root.parentNode, null);
  assert.equal(h.dom.timers.some((t: any) => t.ms === 500), false);
  const changesBefore = h.changes.length;
  board.click();
  h.root.dispatchEvent(fixture.makeEvent('keydown', { key: 'Escape' }));
  assert.equal(h.changes.length, changesBefore);
  assert.equal(h.counters.closes, 2);
  // Updates after destroy are inert.
  h.panel.update(baseState({ notice: 'late', revision: 5 }));
  assert.equal(h.root.querySelector('.d-sc-notice').textContent, noticeBefore);
});

const PROFILES = [
  { name: 'wsl-build', host: 'pc.lan', os: 'windows' },
  { name: 'mac-mini', host: 'mini.lan' },
];

function profileRows(h: Harness): any[] {
  return h.root.querySelector('[data-remote-profiles]').querySelectorAll('[data-remote-profile]');
}

test('old daemon hides the remote row and keeps the single Computer Use row and 6-row meter', () => {
  const h = mountPanel(baseState());
  assert.equal(row(h, 'computerUseRemote').hidden, true);
  assert.equal(h.root.querySelector('[data-remote-profiles]').hidden, true);
  assert.equal(row(h, 'computerUse').querySelector('.d-sc-name').textContent, 'js.computer_use.title');
  assert.equal(row(h, 'computerUse').querySelector('.d-sc-hint').textContent, 'js.controls.computer_hint');
  assert.equal(h.root.querySelector('.d-sc-count').textContent, '0 / 6');
  assert.equal(h.root.querySelector('.d-sc-total').textContent, '6');
});

test('supporting daemon splits local and remote rows, offers profile radios, and grows the meter', () => {
  const profiles: string[] = [];
  const h = mountPanel(baseState({ computerRemoteSupported: true, computerRemoteProfiles: PROFILES }), {
    profile: name => { profiles.push(name); },
  });
  const local = row(h, 'computerUse');
  assert.equal(local.querySelector('.d-sc-name').textContent, 'js.controls.computer_local');
  assert.equal(local.getAttribute('aria-label'), 'js.controls.computer_local');
  assert.equal(local.querySelector('.d-sc-hint').textContent, 'js.controls.computer_local_hint');
  let remote = row(h, 'computerUseRemote');
  assert.equal(remote.hidden, false);
  assert.equal(remote.getAttribute('role'), 'switch');
  assert.equal(remote.querySelector('.d-sc-name').textContent, 'js.controls.computer_remote');
  assert.equal(remote.disabled, true, 'no profile chosen yet: turning on is impossible');
  assert.equal(remote.querySelector('.d-sc-hint').textContent, 'js.controls.computer_remote_pick');
  assert.equal(h.root.querySelector('.d-sc-count').textContent, '0 / 7');
  assert.equal(h.root.querySelectorAll('.d-sc-segment').length, 7);
  assert.equal(h.root.querySelector('.d-sc-total').textContent, '7');

  const group = h.root.querySelector('[data-remote-profiles]');
  assert.equal(group.hidden, false);
  assert.equal(group.getAttribute('role'), 'radiogroup');
  assert.equal(group.getAttribute('aria-label'), 'js.controls.computer_remote_profile');
  let radios = profileRows(h);
  assert.deepEqual(radios.map((r: any) => r.dataset.remoteProfile), ['wsl-build', 'mac-mini']);
  assert.deepEqual(radios.map((r: any) => r.getAttribute('role')), ['radio', 'radio']);
  assert.deepEqual(radios.map((r: any) => r.querySelector('.d-sc-hint').textContent), ['pc.lan · windows', 'mini.lan']);
  assert.deepEqual(radios.map((r: any) => r.getAttribute('aria-checked')), ['false', 'false']);

  // Picking a profile only selects it; it never grants.
  radios[1].click();
  assert.deepEqual(profiles, ['mac-mini']);
  assert.deepEqual(h.changes, []);

  h.panel.update(baseState({ computerRemoteSupported: true, computerRemoteProfiles: PROFILES, computerRemoteProfile: 'mac-mini', revision: 2 }));
  radios = profileRows(h);
  assert.deepEqual(radios.map((r: any) => r.getAttribute('aria-checked')), ['false', 'true']);
  radios[1].click();
  assert.deepEqual(profiles, ['mac-mini'], 're-picking the current profile is a no-op');
  remote = row(h, 'computerUseRemote');
  assert.equal(remote.disabled, false);
  assert.equal(remote.querySelector('.d-sc-hint').textContent, 'js.controls.computer_remote_hint');
  assert.equal(remote.getAttribute('title'), 'js.controls.computer_remote_desc');
  remote.click();
  assert.deepEqual(h.changes, [['computerUseRemote', true]]);

  // Both grants on: the hint tells callers each call must name its target.
  h.panel.update(baseState({
    computerRemoteSupported: true, computerRemoteProfiles: PROFILES, computerRemoteProfile: 'mac-mini',
    computerUse: true, computerUseRemote: true, revision: 3,
  }));
  remote = row(h, 'computerUseRemote');
  assert.equal(remote.getAttribute('aria-checked'), 'true');
  assert.equal(remote.querySelector('.d-sc-hint').textContent, 'js.controls.computer_target');
  assert.equal(h.root.querySelector('.d-sc-count').textContent, '2 / 7');
  assert.equal(h.root.querySelectorAll('.d-sc-segment.is-on').length, 2);

  // Busy locks the radios and the switch.
  h.panel.update(baseState({
    computerRemoteSupported: true, computerRemoteProfiles: PROFILES, computerRemoteProfile: 'mac-mini',
    computerUseRemote: true, busy: true, revision: 4,
  }));
  assert.equal(row(h, 'computerUseRemote').disabled, true);
  assert.deepEqual(profileRows(h).map((r: any) => r.disabled), [true, true]);
});

test('supporting daemon without configured profiles points at exec.lock_profiles setup', () => {
  const h = mountPanel(baseState({ computerRemoteSupported: true, computerRemoteProfiles: [] }));
  const remote = row(h, 'computerUseRemote');
  assert.equal(remote.hidden, false);
  assert.equal(remote.disabled, true);
  assert.equal(remote.querySelector('.d-sc-hint').textContent, 'js.controls.computer_remote_setup');
  assert.equal(h.root.querySelector('[data-remote-profiles]').hidden, true);
});

test('stale remote grant stays visible and revocable after its profile or support disappears', () => {
  const profiles: string[] = [];
  // Old or downgraded daemon, profile gone from config, grant still on.
  const h = mountPanel(baseState({ computerUseRemote: true, computerRemoteProfile: 'gone-host', computerRemoteProfiles: [] }), {
    profile: name => { profiles.push(name); },
  });
  const remote = row(h, 'computerUseRemote');
  assert.equal(remote.hidden, false, 'a granted remote row never disappears');
  assert.equal(remote.getAttribute('aria-checked'), 'true');
  assert.equal(remote.disabled, false, 'turning off stays possible');
  assert.equal(remote.querySelector('.d-sc-hint').textContent, 'js.controls.computer_remote_missing(gone-host)');
  assert.equal(h.root.querySelector('.d-sc-count').textContent, '1 / 7');
  const radios = profileRows(h);
  assert.deepEqual(radios.map((r: any) => r.dataset.remoteProfile), ['gone-host']);
  assert.equal(radios[0].getAttribute('aria-checked'), 'true');
  assert.equal(radios[0].disabled, true);
  assert.equal(radios[0].querySelector('.d-sc-hint').textContent, 'js.controls.computer_remote_gone');
  radios[0].click();
  assert.deepEqual(profiles, []);
  remote.click();
  assert.deepEqual(h.changes, [['computerUseRemote', false]]);

  // Support present, bound profile replaced by another one: never switched.
  h.panel.update(baseState({
    computerRemoteSupported: true, computerRemoteProfiles: [PROFILES[0]!],
    computerUseRemote: true, computerRemoteProfile: 'gone-host', revision: 2,
  }));
  const rows = profileRows(h);
  assert.deepEqual(rows.map((r: any) => r.dataset.remoteProfile), ['wsl-build', 'gone-host']);
  assert.deepEqual(rows.map((r: any) => r.getAttribute('aria-checked')), ['false', 'true']);
  assert.equal(rows[0].disabled, false, 'an offered profile can be picked to rebind explicitly');
  assert.equal(row(h, 'computerUseRemote').disabled, false);
});

test('draft surface with remote support counts six visible rows without Hiring', () => {
  const h = mountPanel(baseState({ computerRemoteSupported: true, computerRemoteProfiles: PROFILES, computerRemoteProfile: 'wsl-build', computerUseRemote: true }), { surface: 'new' });
  assert.equal(row(h, 'hiring'), null);
  assert.equal(row(h, 'computerUseRemote').hidden, false);
  assert.equal(h.root.querySelector('.d-sc-count').textContent, '1 / 6');
  assert.equal(h.root.querySelectorAll('.d-sc-segment').length, 6);
  assert.equal(h.root.querySelectorAll('.d-sc-restart').length, 0);
});

function pick(select: any, name: string) {
  select.value = name;
  select.dispatchEvent(fixture.makeEvent('change'));
}

test('draft surface picks the SSH profile with a select inside the remote cell, never a grant', () => {
  const profiles: string[] = [];
  const h = mountPanel(baseState({ computerRemoteSupported: true, computerRemoteProfiles: PROFILES }), {
    surface: 'new', profile: name => { profiles.push(name); },
  });
  let remote = row(h, 'computerUseRemote');
  const cell = h.root.querySelector('.d-sc-cell');
  const select = h.root.querySelector('[data-remote-profiles]');
  assert.equal(select.tagName, 'SELECT');
  assert.equal(select.getAttribute('aria-label'), 'js.controls.computer_remote_profile');
  assert.equal(remote.parentNode, cell, 'the switch row and the select share one cell');
  assert.equal(select.parentNode, cell);
  assert.equal(select.closest('button'), null, 'the select is never nested in the switch button');
  assert.equal(remote.getAttribute('role'), 'switch');
  assert.equal(h.root.querySelectorAll('[role="radio"]').length, 0, 'the draft offers no radio list');
  assert.equal(cell.hidden, false);
  assert.equal(select.hidden, false);
  assert.equal(cell.getAttribute('data-picker'), '1');
  assert.equal(remote.nextElementSibling, select);
  assert.equal(cell.nextElementSibling, row(h, 'curlAccess'), 'curl follows the remote cell');
  const options = select.children;
  assert.deepEqual(options.map((o: any) => o.value), ['', 'wsl-build', 'mac-mini']);
  assert.deepEqual(options.map((o: any) => o.textContent),
    ['js.controls.computer_remote_profile', 'wsl-build · pc.lan · windows', 'mac-mini · mini.lan']);
  assert.deepEqual(options.map((o: any) => o.disabled), [true, false, false], 'the no-choice placeholder is not pickable');
  assert.deepEqual(options.slice(1).map((o: any) => o.dataset.remoteProfile), ['wsl-build', 'mac-mini']);
  assert.equal(select.value, '', 'no pick shows the placeholder');
  assert.equal(select.getAttribute('title'), 'js.controls.computer_remote_profile');
  assert.equal(remote.disabled, true, 'two profiles and no pick');
  assert.equal(remote.querySelector('.d-sc-hint').textContent, 'js.controls.computer_remote_pick');

  // Picking a profile only selects it; it never grants.
  pick(select, 'mac-mini');
  assert.deepEqual(profiles, ['mac-mini']);
  assert.deepEqual(h.changes, []);
  h.panel.update(baseState({ computerRemoteSupported: true, computerRemoteProfiles: PROFILES, computerRemoteProfile: 'mac-mini', revision: 2 }));
  assert.equal(select.value, 'mac-mini');
  assert.equal(select.getAttribute('title'), 'mac-mini · mini.lan');
  pick(select, 'mac-mini');
  assert.deepEqual(profiles, ['mac-mini'], 're-picking the current profile is a no-op');
  remote = row(h, 'computerUseRemote');
  assert.equal(remote.disabled, false);
  remote.click();
  assert.deepEqual(h.changes, [['computerUseRemote', true]]);

  // Busy locks the select and the switch; a refused pick shows the choice again.
  h.panel.update(baseState({
    computerRemoteSupported: true, computerRemoteProfiles: PROFILES, computerRemoteProfile: 'mac-mini',
    computerUseRemote: true, busy: true, revision: 3,
  }));
  assert.equal(select.disabled, true);
  assert.equal(row(h, 'computerUseRemote').disabled, true);
  pick(select, 'wsl-build');
  assert.deepEqual(profiles, ['mac-mini']);
  assert.equal(select.value, 'mac-mini');
});

test('draft select keeps a vanished bound profile unpickable and hides with zero profiles or an old daemon', () => {
  const profiles: string[] = [];
  const h = mountPanel(baseState({
    computerRemoteSupported: true, computerRemoteProfiles: [PROFILES[0]!],
    computerUseRemote: true, computerRemoteProfile: 'gone-host',
  }), { surface: 'new', profile: name => { profiles.push(name); } });
  const select = h.root.querySelector('[data-remote-profiles]');
  const cell = h.root.querySelector('.d-sc-cell');
  assert.deepEqual(select.children.map((o: any) => o.value), ['', 'wsl-build', 'gone-host']);
  assert.equal(select.children[2].textContent, 'gone-host · js.controls.computer_remote_gone');
  assert.deepEqual(select.children.map((o: any) => o.disabled), [true, false, true]);
  assert.equal(select.value, 'gone-host', 'never moved to the remaining profile');
  assert.equal(row(h, 'computerUseRemote').disabled, false, 'turning off stays possible');
  pick(select, 'gone-host');
  assert.deepEqual(profiles, []);

  // Zero offered profiles: the select hides and the setup hint shows.
  h.panel.update(baseState({ computerRemoteSupported: true, computerRemoteProfiles: [], revision: 2 }));
  assert.equal(cell.hidden, false);
  assert.equal(select.hidden, true);
  assert.equal(cell.getAttribute('data-picker'), '0');
  assert.deepEqual(select.children.map((o: any) => o.value), ['']);
  assert.equal(row(h, 'computerUseRemote').querySelector('.d-sc-hint').textContent, 'js.controls.computer_remote_setup');

  // A returning profile repopulates the select without a stale pick.
  h.panel.update(baseState({ computerRemoteSupported: true, computerRemoteProfiles: PROFILES, revision: 3 }));
  assert.equal(select.hidden, false);
  assert.deepEqual(select.children.map((o: any) => o.value), ['', 'wsl-build', 'mac-mini']);
  assert.equal(select.value, '');

  // An old daemon hides the whole cell.
  h.panel.update(baseState({ revision: 4 }));
  assert.equal(cell.hidden, true);
  assert.equal(row(h, 'computerUseRemote').hidden, true);
});

test('a pending remote grant shows its own restart band and safe stop', () => {
  const h = mountPanel(baseState({
    computerRemoteSupported: true, computerRemoteProfiles: PROFILES, computerRemoteProfile: 'wsl-build',
    computerUseRemote: true, pending: ['computerUseRemote'], safeStop: true,
  }));
  const bands = h.root.querySelectorAll('.d-sc-restart').filter((b: any) => !b.hidden);
  assert.deepEqual(bands.map((b: any) => b.querySelector('.d-sc-badge').getAttribute('data-restart')), ['computerUseRemote']);
  assert.equal(row(h, 'computerUseRemote').nextElementSibling, bands[0], 'the band follows the remote row');
  const stop = bands[0].querySelector('[data-stop]');
  assert.equal(stop.getAttribute('data-stop'), 'computerUseRemote');
  stop.click();
  assert.deepEqual(h.stops, [['computerUseRemote', false]]);
});
