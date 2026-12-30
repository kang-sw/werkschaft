import assert from 'node:assert/strict';
import test, { afterEach } from 'node:test';
import { createRequire } from 'node:module';
import { CURL_STORE_HREF, curlGrantAllowed, curlSlotsFrom, mount, permissionCount } from './session-controls-panel.ts';
import type { PanelOptions, PanelState, WorkflowPatch } from './session-controls.ts';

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
    curlSlotsSupported: true,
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

function trustedClick(el: any) {
  el.dispatchEvent(fixture.makeEvent('click', { isTrusted: true, detail: 1 }));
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
  for (const keyName of ['whiteboardOnly', 'whiteboardSidecar', 'dashboardControl', 'convHistory', 'extChat', 'computerUse', 'hiring']) {
    assert.ok(row(h, keyName), keyName + ' row must render');
  }
  assert.equal(row(h, 'whiteboardOnly').getAttribute('aria-checked'), 'false');
  assert.equal(h.root.querySelector('[title]'), null);
  assert.equal(h.root.querySelector('[aria-description]'), null);
  assert.equal(row(h, 'whiteboardOnly').parentNode.querySelector('.d-sc-hint').textContent, 'js.wbonly.on.title');
  assert.equal(h.root.querySelector('.d-sc-footer'), null);
  assert.equal(h.root.querySelector('.lmenu-tooltip').textContent, 'js.controls.footer_modes');
  assert.equal(h.root.querySelector('.d-sc-notice').getAttribute('role'), 'status');
});

test('permissionCount and summary meter count each enabled permission once', () => {
  assert.equal(permissionCount({
    whiteboardOnly: true, whiteboardSidecar: true, userMessagePreRouter: false, dashboardControl: true,
    convHistory: true, extChat: ['a', 'b'], computerUse: true, computerUseRemote: false, curlSlotGrants: ['ci', 'deploy'], hiring: true,
  }), 6);
  assert.equal(permissionCount({
    whiteboardOnly: false, whiteboardSidecar: false, userMessagePreRouter: false, dashboardControl: false,
    convHistory: false, extChat: [], computerUse: true, computerUseRemote: true, hiring: false,
  }), 2, 'local and remote desktop control count separately');
  const h = mountPanel(baseState({
    whiteboardOnly: true, whiteboardSidecar: true, dashboardControl: true,
    convHistory: true, extChat: ['a', 'b'], computerUse: true, curlSlotGrants: ['ci', 'deploy'], hiring: true,
  }));
  assert.equal(h.root.querySelector('.d-sc-count').textContent, '6 / 6');
  assert.equal(h.root.querySelectorAll('.d-sc-segment.is-on').length, 6);
  const chips = h.root.querySelector('.d-sc-chips').children;
  assert.equal(chips[0].hidden, true);
  assert.equal(chips[1].hidden, false);
  assert.equal(chips[2].hidden, false);
  assert.equal(row(h, 'whiteboardSidecar').parentNode.parentNode.hidden, false, 'sidecar sub row is visible');
  assert.equal(row(h, 'whiteboardOnly').getAttribute('aria-checked'), 'true');
  assert.equal(row(h, 'whiteboardOnly').parentNode.querySelector('.d-sc-hint').textContent, 'js.wbonly.off.title');
  assert.equal(row(h, 'extChat').querySelector('.d-sc-disclosure').textContent, '2');
  assert.equal(row(h, 'curlAccess'), null);
  assert.equal(row(h, 'hiring').getAttribute('aria-checked'), 'true');
});

test('draft surface toggles whiteboard instantly and excludes hiring/restart holds', () => {
  const h = mountPanel(baseState({ hiring: true }), { surface: 'new' });
  assert.equal(h.root.dataset.surface, 'new');
  assert.equal(h.root.getAttribute('role'), 'group');
  const board = row(h, 'whiteboardOnly');
  assert.equal(board.disabled, false);
  assert.equal(board.parentNode.querySelector('.lmenu-tooltip').textContent, 'js.lead.wb_only.hint');
  assert.equal(board.parentNode.querySelector('.d-sc-hint').hidden, true);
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
  assert.equal(board.parentNode.querySelector('.d-sc-hint').textContent, 'js.wbonly.off.title');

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
  assert.equal(sidecar.parentNode.querySelector('.d-sc-hint').textContent, '');

  h.panel.update(baseState({ whiteboardOnly: true, whiteboardSidecar: true, revision: 2 }));
  sidecar = row(h, 'whiteboardSidecar');
  assert.equal(sidecar.disabled, false);
  assert.equal(sidecar.getAttribute('aria-checked'), 'true');
  holdPointer(h.dom, sidecar);
  assert.deepEqual(h.changes, [['whiteboardSidecar', false]]);

  h.panel.update(baseState({ whiteboardOnly: true, whiteboardSidecar: true, sidecarBusy: true, revision: 3 }));
  sidecar = row(h, 'whiteboardSidecar');
  assert.equal(sidecar.disabled, true);
  assert.equal(sidecar.parentNode.querySelector('.d-sc-hint').textContent, 'js.controls.sidecar_busy');

  h.panel.update(baseState({ whiteboardOnly: true, whiteboardSidecar: true, sidecarSupported: false, revision: 4 }));
  sidecar = row(h, 'whiteboardSidecar');
  assert.equal(sidecar.disabled, true);
  assert.equal(sidecar.parentNode.querySelector('.d-sc-hint').textContent, 'js.controls.unsupported');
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
  const list = chat.parentNode.parentNode.querySelector('.d-sc-sub[role="group"]');
  assert.equal(list.hidden, true);
  chat.click();
  assert.equal(chat.getAttribute('aria-expanded'), 'true');
  assert.equal(list.hidden, false);
  const rows = list.querySelectorAll('[data-plugin-id]');
  assert.equal(rows.length, 3);
  assert.deepEqual(rows.map((r: any) => r.dataset.pluginId), ['p1', 'p2', 'gone']);
  const gone = list.querySelector('[data-plugin-id="gone"]');
  assert.equal(gone.getAttribute('aria-checked'), 'true');
  assert.equal(gone.parentNode.querySelector('.d-sc-hint').textContent, 'js.lead.ext_chat.status.unavailable');
  const p1 = list.querySelector('[data-plugin-id="p1"]');
  assert.equal(p1.getAttribute('aria-checked'), 'true');
  assert.equal(p1.parentNode.querySelector('.d-sc-hint').textContent, '');
  const p2 = list.querySelector('[data-plugin-id="p2"]');
  assert.equal(p2.getAttribute('aria-checked'), 'false');
  assert.equal(p2.parentNode.querySelector('.d-sc-hint').textContent, 'js.lead.ext_chat.status.stopped');
  p2.click();
  assert.deepEqual(h.changes, [['extChat', ['gone', 'p1', 'p2']]]);

  // Plugin p2 disappears from the catalog while still granted: keep its row.
  h.panel.update(baseState({ extChat: ['gone', 'p1', 'p2'], plugins: [plugins[0]!], revision: 2 }));
  const kept = list.querySelector('[data-plugin-id="p2"]');
  assert.ok(kept, 'disappeared grant row stays visible');
  assert.equal(kept.getAttribute('aria-checked'), 'true');
  assert.equal(kept.parentNode.querySelector('.d-sc-hint').textContent, 'js.lead.ext_chat.status.unavailable');
  kept.click();
  assert.deepEqual(h.changes, [['extChat', ['gone', 'p1', 'p2']], ['extChat', ['gone', 'p1']]]);

  // Empty selection and empty catalog collapse the list.
  h.panel.update(baseState({ extChat: [], plugins: [], revision: 3 }));
  const collapsed = row(h, 'extChat');
  assert.equal(collapsed.getAttribute('aria-expanded'), 'false');
  assert.equal(collapsed.querySelector('.d-sc-disclosure').textContent, 'js.dc.off');
  const collapsedList = collapsed.parentNode.parentNode.querySelector('.d-sc-sub[role="group"]');
  assert.equal(collapsedList.hidden, true);
  assert.equal(collapsedList.children.length, 0);
  assert.equal(collapsed.disabled, true);
  assert.equal(collapsed.parentNode.querySelector('.d-sc-hint').textContent, 'js.lead.ext_chat.empty');
});

test('four pending badges share one stop action with held and safe paths', () => {
  const pending = ['dashboardControl', 'convHistory', 'extChat', 'computerUse'] as const;
  const h = mountPanel(baseState({ pending: [...pending] }));
  const all = h.root.querySelectorAll('.d-sc-restart');
  assert.equal(all.length, 5, 'one band per restart key, including computerUseRemote');
  assert.equal(all.filter((b: any) => b.hidden).length, 1, 'the remote band stays hidden while not pending');
  const bands = all.filter((b: any) => !b.hidden);
  assert.equal(bands.length, 4);
  assert.deepEqual(bands.map((b: any) => b.querySelector('.d-sc-badge').getAttribute('data-restart')), [...pending]);
  assert.equal(bands.every((b: any) => b.hidden === false), true);
  const stops = h.root.querySelectorAll('[data-stop]');
  assert.deepEqual(stops.map((s: any) => s.getAttribute('data-stop')), [pending[0]]);
  for (const stop of stops) {
    assert.equal(stop.getAttribute('data-safe'), '0');
    assert.equal(stop.textContent, 'js.dc.stop_now · js.hold.hint');
    assert.equal(stop.disabled, false);
  }

  // Unsafe stop needs the hold gesture; a plain click does nothing.
  const stop = stops[0];
  stop.click();
  assert.deepEqual(h.stops, []);
  pointer(h.dom, stop, 'pointerdown');
  fireTimer(h.dom, 1500);
  h.dom.window.dispatchEvent(fixture.makeEvent('pointerup', { pointerId: 1, clientX: 10, clientY: 10 }));
  stop.click(); // Consume the trailing click from the confirmed pointer gesture.
  assert.deepEqual(h.stops, [['dashboardControl', true]]);

  // Safe stop activates on click and drops the hold hint.
  h.panel.update(baseState({ pending: [...pending], safeStop: true, revision: 2 }));
  const safeStops = h.root.querySelectorAll('[data-stop]').filter((s: any) => !s.parentNode.hidden);
  for (const item of safeStops) {
    assert.equal(item.getAttribute('data-safe'), '1');
    assert.equal(item.textContent, 'js.dc.stop_now');
  }
  safeStops[0].click();
  assert.deepEqual(h.stops, [['dashboardControl', true], ['dashboardControl', false]]);

  // No stop callback disables the shared action.
  h.panel.update(baseState({ pending: [...pending], safeStop: true, revision: 3 }));
  const noStop = mountPanel(baseState({ pending: [...pending], safeStop: true }), { stop: undefined });
  assert.equal(noStop.root.querySelectorAll('[data-stop]')[0].disabled, true);
});

test('the shared stop cancels a ready hold when its pending permission changes', () => {
  const h = mountPanel(baseState({ pending: ['dashboardControl', 'convHistory'] }));
  const stop = h.root.querySelector('[data-stop="dashboardControl"]');
  pointer(h.dom, stop, 'pointerdown');
  fireTimer(h.dom, 1500);
  assert.equal(stop.getAttribute('data-hold-state'), 'ready');
  h.panel.update(baseState({ pending: ['convHistory'] }));
  assert.equal(h.root.querySelector('[data-stop="convHistory"]'), stop);
  assert.equal(stop.getAttribute('data-hold-state'), null);
  release(h.dom);
  assert.deepEqual(h.stops, []);
  h.panel.destroy();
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
  assert.equal(hiring.parentNode.querySelector('.d-sc-hint').textContent, 'js.hire.root.lock.nested');
  assert.equal(hiring.getAttribute('aria-describedby'), hiring.parentNode.querySelector('.d-sc-hint').id);
  hiring.click();
  assert.deepEqual(h.changes, [['hiring', true]]);

  // Unsupported capabilities and read-only computer use show disabled hints.
  h.panel.update(baseState({
    capable: false, whiteboardOnly: true,
    dashboardSupported: false, computerSupported: false, curlSlotsSupported: false, readOnly: true,
    revision: 3,
  }));
  assert.equal(row(h, 'whiteboardOnly').parentNode.hidden, true);
  assert.equal(h.root.querySelector('.d-sc-unavailable').hidden, false);
  assert.equal(row(h, 'dashboardControl').disabled, true);
  assert.equal(row(h, 'dashboardControl').parentNode.querySelector('.d-sc-hint').textContent, 'js.controls.unsupported');
  assert.equal(row(h, 'computerUse').disabled, true);
  assert.equal(row(h, 'computerUse').parentNode.querySelector('.d-sc-hint').textContent, 'js.controls.unsupported');
  assert.equal(h.root.querySelector('.d-sc-curl').hidden, true);
  assert.equal(row(h, 'whiteboardSidecar').disabled, true);

  h.panel.update(baseState({ computerSupported: true, curlSlotsSupported: true, readOnly: true, revision: 4 }));
  assert.equal(row(h, 'computerUse').parentNode.querySelector('.d-sc-hint').textContent, 'js.computer_use.read_only');
  const hint = h.root.querySelector('.d-sc-curl').querySelector('.d-sc-hint');
  assert.equal(hint.textContent, 'js.controls.curl_read_only');
  assert.equal(hint.hidden, false);
  h.panel.update(baseState({ curlSlotsSupported: true, readOnly: false, revision: 5 }));
  assert.equal(hint.hidden, true);
});

test('busy state disables all controls and shows notice text', () => {
  const h = mountPanel(baseState({ busy: true, notice: 'js.lead.controls.host', revision: 1 }));
  for (const keyName of ['whiteboardOnly', 'whiteboardSidecar', 'dashboardControl', 'convHistory', 'extChat', 'computerUse', 'hiring']) {
    assert.equal(row(h, keyName).disabled, true, keyName + ' disabled while busy');
  }
  assert.equal(h.root.querySelector('.d-sc-notice').textContent, 'js.lead.controls.host');
});

test('boardBusy gates only live whiteboardOnly while privileged controls stay busy', () => {
  const h = mountPanel(baseState({ busy: true, boardBusy: false, notice: 'js.lead.controls.host', revision: 1 }));
  const board = row(h, 'whiteboardOnly');
  assert.equal(board.disabled, false, 'live whiteboardOnly bypasses only the privileged busy gate');
  for (const keyName of ['whiteboardSidecar', 'dashboardControl', 'convHistory', 'extChat', 'computerUse', 'hiring']) {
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
  assert.equal(row(h, 'computerUseRemote').parentNode.hidden, true);
  assert.equal(h.root.querySelector('[data-remote-profiles]').hidden, true);
  assert.equal(row(h, 'computerUse').parentNode.querySelector('.d-sc-name').textContent, 'js.computer_use.title');
  assert.equal(row(h, 'computerUse').parentNode.querySelector('.d-sc-hint').textContent, 'js.controls.computer_hint');
  assert.equal(h.root.querySelector('.d-sc-count').textContent, '0 / 6');
  assert.equal(h.root.querySelector('.d-sc-total').textContent, '6');
});

test('supporting daemon splits local and remote rows, offers profile radios, and grows the meter', () => {
  const profiles: string[] = [];
  const h = mountPanel(baseState({ computerRemoteSupported: true, computerRemoteProfiles: PROFILES }), {
    profile: name => { profiles.push(name); },
  });
  const local = row(h, 'computerUse');
  assert.equal(local.parentNode.querySelector('.d-sc-name').textContent, 'js.controls.computer_local');
  assert.equal(local.getAttribute('aria-label'), 'js.controls.computer_local');
  assert.equal(local.parentNode.querySelector('.d-sc-hint').textContent, 'js.controls.computer_local_hint');
  let remote = row(h, 'computerUseRemote');
  assert.equal(remote.parentNode.hidden, false);
  assert.equal(remote.getAttribute('role'), 'switch');
  assert.equal(remote.parentNode.querySelector('.d-sc-name').textContent, 'js.controls.computer_remote');
  assert.equal(remote.disabled, true, 'no profile chosen yet: turning on is impossible');
  assert.equal(remote.parentNode.querySelector('.d-sc-hint').textContent, 'js.controls.computer_remote_pick');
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
  assert.deepEqual(radios.map((r: any) => r.parentNode.querySelector('.d-sc-hint').textContent), ['pc.lan · windows', 'mini.lan']);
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
  assert.equal(remote.parentNode.querySelector('.d-sc-hint').textContent, 'js.controls.computer_remote_hint');
  assert.equal(remote.parentNode.querySelector('.d-sc-hint').hidden, true);
  assert.equal(remote.parentNode.querySelector('.lmenu-tooltip').textContent, 'js.controls.computer_remote_desc');
  remote.click();
  assert.deepEqual(h.changes, [['computerUseRemote', true]]);

  // Both grants on: the hint tells callers each call must name its target.
  h.panel.update(baseState({
    computerRemoteSupported: true, computerRemoteProfiles: PROFILES, computerRemoteProfile: 'mac-mini',
    computerUse: true, computerUseRemote: true, revision: 3,
  }));
  remote = row(h, 'computerUseRemote');
  assert.equal(remote.getAttribute('aria-checked'), 'true');
  assert.equal(remote.parentNode.querySelector('.d-sc-hint').textContent, 'js.controls.computer_target');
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
  assert.equal(remote.parentNode.hidden, false);
  assert.equal(remote.disabled, true);
  assert.equal(remote.parentNode.querySelector('.d-sc-hint').textContent, 'js.controls.computer_remote_setup');
  assert.equal(h.root.querySelector('[data-remote-profiles]').hidden, true);
});

test('stale remote grant stays visible and revocable after its profile or support disappears', () => {
  const profiles: string[] = [];
  // Old or downgraded daemon, profile gone from config, grant still on.
  const h = mountPanel(baseState({ computerUseRemote: true, computerRemoteProfile: 'gone-host', computerRemoteProfiles: [] }), {
    profile: name => { profiles.push(name); },
  });
  const remote = row(h, 'computerUseRemote');
  assert.equal(remote.parentNode.hidden, false, 'a granted remote row never disappears');
  assert.equal(remote.getAttribute('aria-checked'), 'true');
  assert.equal(remote.disabled, false, 'turning off stays possible');
  assert.equal(remote.parentNode.querySelector('.d-sc-hint').textContent, 'js.controls.computer_remote_missing(gone-host)');
  assert.equal(h.root.querySelector('.d-sc-count').textContent, '1 / 7');
  const radios = profileRows(h);
  assert.deepEqual(radios.map((r: any) => r.dataset.remoteProfile), ['gone-host']);
  assert.equal(radios[0].getAttribute('aria-checked'), 'true');
  assert.equal(radios[0].disabled, true);
  assert.equal(radios[0].parentNode.querySelector('.d-sc-hint').textContent, 'js.controls.computer_remote_gone');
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
  assert.equal(row(h, 'computerUseRemote').parentNode.hidden, false);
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
  assert.equal(remote.parentNode.parentNode, cell, 'the switch row and the select share one cell');
  assert.equal(select.parentNode, remote.parentNode.querySelector('.d-sc-meta'), 'the select sits in the row meta column beside the help tip and switch');
  assert.equal(select.closest('button'), null, 'the select is never nested in the switch button');
  assert.equal(remote.getAttribute('role'), 'switch');
  assert.equal(h.root.querySelectorAll('[role="radio"]').length, 0, 'the draft offers no radio list');
  assert.equal(cell.hidden, false);
  assert.equal(select.hidden, false);
  assert.equal(cell.getAttribute('data-picker'), '1');
  assert.equal(cell.nextElementSibling, h.root.querySelector('.d-sc-curl'), 'the slot picker follows the remote cell');
  const options = select.children;
  assert.deepEqual(options.map((o: any) => o.value), ['', 'wsl-build', 'mac-mini']);
  assert.deepEqual(options.map((o: any) => o.textContent),
    ['js.controls.computer_remote_profile', 'wsl-build · pc.lan · windows', 'mac-mini · mini.lan']);
  assert.deepEqual(options.map((o: any) => o.disabled), [true, false, false], 'the no-choice placeholder is not pickable');
  assert.deepEqual(options.slice(1).map((o: any) => o.dataset.remoteProfile), ['wsl-build', 'mac-mini']);
  assert.equal(select.value, '', 'no pick shows the placeholder');
  assert.equal(select.getAttribute('title'), 'js.controls.computer_remote_profile');
  assert.equal(remote.disabled, true, 'two profiles and no pick');
  assert.equal(remote.parentNode.querySelector('.d-sc-hint').textContent, 'js.controls.computer_remote_pick');
  assert.equal(remote.parentNode.querySelector('.d-sc-hint').hidden, true, 'picker occupies the hint line');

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
  assert.equal(row(h, 'computerUseRemote').parentNode.querySelector('.d-sc-hint').textContent, 'js.controls.computer_remote_setup');
  assert.equal(row(h, 'computerUseRemote').parentNode.querySelector('.d-sc-hint').hidden, false);

  // A returning profile repopulates the select without a stale pick.
  h.panel.update(baseState({ computerRemoteSupported: true, computerRemoteProfiles: PROFILES, revision: 3 }));
  assert.equal(select.hidden, false);
  assert.deepEqual(select.children.map((o: any) => o.value), ['', 'wsl-build', 'mac-mini']);
  assert.equal(select.value, '');

  // An old daemon hides the whole cell.
  h.panel.update(baseState({ revision: 4 }));
  assert.equal(cell.hidden, true);
  assert.equal(row(h, 'computerUseRemote').parentNode.hidden, true);
});

test('a pending remote grant shows its own restart band and safe stop', () => {
  const h = mountPanel(baseState({
    computerRemoteSupported: true, computerRemoteProfiles: PROFILES, computerRemoteProfile: 'wsl-build',
    computerUseRemote: true, pending: ['computerUseRemote'], safeStop: true,
  }));
  const bands = h.root.querySelectorAll('.d-sc-restart').filter((b: any) => !b.hidden);
  assert.deepEqual(bands.map((b: any) => b.querySelector('.d-sc-badge').getAttribute('data-restart')), ['computerUseRemote']);
  assert.equal(row(h, 'computerUseRemote').parentNode.nextElementSibling, bands[0], 'the band follows the remote row');
  const stop = bands[0].querySelector('[data-stop]');
  assert.equal(stop.getAttribute('data-stop'), 'computerUseRemote');
  stop.click();
  assert.deepEqual(h.stops, [['computerUseRemote', false]]);
});

function release(dom: any) {
  dom.window.dispatchEvent(fixture.makeEvent('pointerup', { pointerId: 1, clientX: 10, clientY: 10 }));
}

function holdPointer(dom: any, el: any) {
  pointer(dom, el, 'pointerdown');
  fireTimer(dom, 500);
  release(dom);
}

function keyUp(dom: any, keyName: string) {
  dom.window.dispatchEvent(fixture.makeEvent('keyup', { key: keyName }));
}

const liveOn = (over: Partial<PanelState> = {}) =>
  baseState({ whiteboardOnly: true, whiteboardSidecar: true, ...over });

test('live sidecar ignores a click and an early release shows the hold hint', () => {
  const h = mountPanel(liveOn());
  const sidecar = row(h, 'whiteboardSidecar');
  sidecar.click();
  assert.deepEqual(h.changes, []);

  pointer(h.dom, sidecar, 'pointerdown');
  assert.equal(sidecar.getAttribute('data-hold-state'), 'holding');
  release(h.dom);
  sidecar.click();
  assert.deepEqual(h.changes, []);
  assert.equal(sidecar.getAttribute('data-hold-state'), null);
  assert.equal(h.dom.body.querySelector('.d-hold-reject-badge').textContent, 'js.hold.hint');
});

for (const on of [true, false]) {
  test('live sidecar confirms once after a 500ms pointer hold from ' + (on ? 'on' : 'off'), () => {
    const h = mountPanel(liveOn({ whiteboardSidecar: on }));
    const sidecar = row(h, 'whiteboardSidecar');
    pointer(h.dom, sidecar, 'pointerdown');
    fireTimer(h.dom, 500);
    assert.equal(sidecar.getAttribute('data-hold-state'), 'ready');
    assert.deepEqual(h.changes, [], 'readiness alone does not confirm');
    release(h.dom);
    sidecar.click();
    assert.deepEqual(h.changes, [['whiteboardSidecar', !on]]);
    assert.equal(sidecar.getAttribute('data-hold-state'), null);
  });
}

for (const keyName of ['Enter', ' ']) {
  test('live sidecar confirms once after a 500ms ' + (keyName === ' ' ? 'Space' : keyName) + ' hold', () => {
    const h = mountPanel(liveOn());
    const sidecar = row(h, 'whiteboardSidecar');
    key(sidecar, keyName);
    fireTimer(h.dom, 500);
    key(sidecar, keyName, { repeat: true });
    assert.equal(sidecar.getAttribute('data-hold-state'), 'ready');
    assert.equal(h.dom.timers.some((t: any) => t.ms === 500), false, 'a repeat does not rearm');
    assert.deepEqual(h.changes, []);
    keyUp(h.dom, keyName);
    keyUp(h.dom, keyName);
    assert.deepEqual(h.changes, [['whiteboardSidecar', false]]);
  });
}

const interruptions: Array<[string, (h: Harness, sidecar: any) => void]> = [
  ['pointercancel', h => { h.dom.window.dispatchEvent(fixture.makeEvent('pointercancel', { pointerId: 1 })); }],
  // The controller listens for element blur in the document's capture phase.
  ['blur', (h, sidecar) => { h.dom.document.dispatchEvent(fixture.makeEvent('blur', { target: sidecar })); }],
  ['window blur', h => { h.dom.window.dispatchEvent(fixture.makeEvent('blur')); }],
  ['a disabling update', h => { h.panel.update(liveOn({ sidecarBusy: true })); }],
  ['Whiteboard-only turning off', h => { h.panel.update(liveOn({ whiteboardOnly: false })); }],
  ['a flipped sidecar value', h => { h.panel.update(liveOn({ whiteboardSidecar: false })); }],
  ['a changed revision', h => { h.panel.update(liveOn({ revision: 2 })); }],
  ['destroy()', h => { h.panel.destroy(); }],
];

for (const [name, interrupt] of interruptions) {
  for (const phase of ['holding', 'ready']) {
    test('live sidecar ' + phase + ' hold is dropped by ' + name, () => {
      const h = mountPanel(liveOn());
      const sidecar = row(h, 'whiteboardSidecar');
      pointer(h.dom, sidecar, 'pointerdown');
      if (phase === 'ready') fireTimer(h.dom, 500);
      assert.equal(sidecar.getAttribute('data-hold-state'), phase);
      interrupt(h, sidecar);
      assert.equal(sidecar.getAttribute('data-hold-state'), null);
      assert.equal(h.dom.timers.some((t: any) => t.ms === 500), false);
      release(h.dom);
      assert.deepEqual(h.changes, []);
    });
  }
}

test('live sidecar hold survives an unrelated update and confirms once', () => {
  for (const phase of ['holding', 'ready']) {
    const h = mountPanel(liveOn());
    const sidecar = row(h, 'whiteboardSidecar');
    pointer(h.dom, sidecar, 'pointerdown');
    if (phase === 'ready') fireTimer(h.dom, 500);
    h.panel.update(liveOn({ notice: 'unrelated', dashboardControl: true }));
    assert.equal(sidecar.getAttribute('data-hold-state'), phase);
    if (phase === 'holding') fireTimer(h.dom, 500);
    release(h.dom);
    assert.deepEqual(h.changes, [['whiteboardSidecar', false]], phase);
  }
});

test('live sidecar hold survives the curl slot list loading but not a grant being written', () => {
  const curl = { curlSlotsSupported: true };
  const slots = { ...curl, curlSlots: curlSlotsFixture, curlSlotsStatus: 'ready' as const };

  const loading = mountPanel(liveOn({ ...curl, curlSlotsStatus: 'loading' }));
  const kept = row(loading, 'whiteboardSidecar');
  pointer(loading.dom, kept, 'pointerdown');
  loading.panel.update(liveOn(slots));
  assert.equal(kept.getAttribute('data-hold-state'), 'holding');
  fireTimer(loading.dom, 500);
  release(loading.dom);
  assert.deepEqual(loading.changes, [['whiteboardSidecar', false]]);

  const writing = mountPanel(liveOn(slots));
  const dropped = row(writing, 'whiteboardSidecar');
  pointer(writing.dom, dropped, 'pointerdown');
  writing.panel.update(liveOn({ ...slots, busy: true }));
  assert.equal(dropped.getAttribute('data-hold-state'), null);
  writing.panel.update(liveOn(slots));
  release(writing.dom);
  assert.deepEqual(writing.changes, []);
});

test('without WsHoldConfirm live sidecar fails closed', () => {
  const h = mountPanel(liveOn(), {}, { hold: false });
  const sidecar = row(h, 'whiteboardSidecar');
  assert.equal(sidecar.disabled, true);
  sidecar.click();
  key(sidecar, ' ');
  key(sidecar, 'Enter');
  keyUp(h.dom, ' ');
  keyUp(h.dom, 'Enter');
  assert.deepEqual(h.changes, []);
});

test('only the live sidecar description carries the hold hint', () => {
  const live = mountPanel(liveOn());
  const sidecar = row(live, 'whiteboardSidecar');
  assert.equal(sidecar.parentNode.querySelector('.d-sc-hint').textContent, 'js.hold.hint');
  assert.equal(sidecar.parentNode.querySelector('.lmenu-tooltip').textContent, 'js.controls.sidecar_hint');
  const draft = mountPanel(liveOn(), { surface: 'new' });
  assert.equal(row(draft, 'whiteboardSidecar').parentNode.querySelector('.d-sc-hint').textContent, '');
});

test('draft sidecar emits on a single click even with WsHoldConfirm installed', () => {
  const h = mountPanel(liveOn(), { surface: 'new' });
  assert.ok((h.dom.window as any).WsHoldConfirm);
  row(h, 'whiteboardSidecar').click();
  assert.deepEqual(h.changes, [['whiteboardSidecar', false]]);
});

const draftInterruptions: Array<[string, (h: Harness) => void]> = [
  ['a busy update', h => { h.panel.update(liveOn({ busy: true })); }],
  ['destroy()', h => { h.panel.destroy(); }],
];

for (const [name, interrupt] of draftInterruptions) {
  test('draft sidecar press interrupted by ' + name + ' emits nothing', () => {
    const h = mountPanel(liveOn(), { surface: 'new' });
    const sidecar = row(h, 'whiteboardSidecar');
    assert.equal(sidecar.disabled, false);
    pointer(h.dom, sidecar, 'pointerdown');
    interrupt(h);
    release(h.dom);
    sidecar.click();
    assert.deepEqual(h.changes, []);
  });
}

const disabledSidecars: Array<[string, Partial<PanelState>, boolean, string]> = [
  ['unsupported', { sidecarSupported: false }, true, 'js.controls.unsupported'],
  ['busy', { sidecarBusy: true }, true, 'js.controls.sidecar_busy'],
  ['missing WsHoldConfirm', {}, false, ''],
];

for (const [name, over, hold, description] of disabledSidecars) {
  test('a live sidecar disabled by ' + name + ' does not advertise the hold', () => {
    const enabled = row(mountPanel(liveOn()), 'whiteboardSidecar');
    assert.equal(enabled.disabled, false);
    const sidecar = row(mountPanel(liveOn(over), {}, { hold }), 'whiteboardSidecar');
    assert.equal(sidecar.disabled, true);
    assert.equal(enabled.parentNode.querySelector('.d-sc-hint').textContent, 'js.hold.hint');
    assert.equal(sidecar.parentNode.querySelector('.d-sc-hint').textContent, description);
  });
}

const prepareModes = ['off', 'shadow', 'warn', 'enforce'] as const;

test('prepare mode stays out of the new-session draft even with a snapshot', t => {
  const h = mountPanel(baseState({ prepare: { mode: 'warn', overridden: true } }),
    { surface: 'new', prepare: () => assert.fail('draft write') });
  t.after(() => h.panel.destroy());
  assert.equal(row(h, 'prepareMode'), null);
  assert.equal(h.root.querySelector('[data-prepare-reset]'), null);
});

for (const surface of ['composer', 'rail'] as const) {
  test(surface + ' prepare mode pairs a help and source heading with four radios and the selected description', t => {
    const picks: string[] = [];
    const h = mountPanel(baseState(), { surface, prepare: mode => picks.push(mode) });
    t.after(() => h.panel.destroy());
    assert.equal(row(h, 'prepareMode'), null);
    h.panel.update(baseState({ prepare: { mode: 'off', overridden: false } }));

    const modes = h.root.querySelector('.d-sc-column');
    assert.equal(modes.getAttribute('aria-label'), 'js.controls.modes');
    const group = row(h, 'prepareMode', modes);
    const [heading, options, footer, hint] = group.children;
    const title = heading.querySelector('.d-sc-name');
    assert.equal(title.textContent, 'js.controls.prepare.title');
    const tip = heading.querySelector('.lmenu-tip');
    const help = tip.querySelector('button.lmenu-q');
    const tooltip = tip.querySelector('[role="tooltip"]');
    assert.equal(help.textContent, '?');
    assert.equal(help.getAttribute('aria-describedby'), tooltip.id);
    assert.equal(tooltip.textContent, 'js.controls.prepare.help');
    const source = heading.querySelector('.d-sc-prepare-source');
    assert.equal(source.textContent, 'js.controls.prepare.inherited');
    assert.equal(options.getAttribute('role'), 'radiogroup');
    assert.equal(options.getAttribute('aria-label'), title.textContent);
    const radios = options.querySelectorAll('button[role="radio"]');
    assert.deepEqual(radios.map((r: any) => r.dataset.prepareMode), prepareModes);
    const description = footer.querySelector('.d-sc-hint');
    assert.equal(options.getAttribute('aria-describedby'), description.id);
    const reset = footer.querySelector('[data-prepare-reset]');
    assert.equal(reset.textContent, 'js.controls.prepare.reset');
    assert.equal(reset.hidden, true);
    reset.click();
    assert.equal(hint.getAttribute('role'), 'status');
    assert.equal(hint.textContent, 'js.controls.prepare.hint');
    assert.equal(hint.hidden, true);

    for (const [index, mode] of prepareModes.entries()) {
      const radio = radios[index];
      assert.equal(radio.textContent, 'js.controls.prepare.' + mode);
      radio.click();
      if (index) h.panel.update(baseState({ prepare: { mode, overridden: true, changed: true } }));
      for (const r of radios) {
        assert.equal(r.getAttribute('aria-checked'), String(r === radio));
        assert.equal(r.getAttribute('tabindex'), r === radio ? '0' : '-1');
      }
      assert.equal(description.textContent, 'js.controls.prepare.' + mode + '_description');
    }
    assert.equal(source.textContent, 'js.controls.prepare.overridden');
    assert.equal(reset.hidden, false);
    assert.equal(hint.hidden, false);
    reset.focus();
    reset.click();
    assert.deepEqual(picks, ['shadow', 'warn', 'enforce', '']);
    assert.deepEqual(h.changes, []);
    h.panel.update(baseState({ prepare: { mode: 'shadow', overridden: false, changed: true } }));
    assert.equal(source.textContent, 'js.controls.prepare.inherited');
    assert.equal(reset.hidden, true);
    assert.equal(h.dom.document.activeElement, radios[1]);
    h.panel.update(baseState());
    assert.equal(group.hidden, true);
  });

  test(surface + ' prepare mode keyboard navigation wraps and preserves focus while pending', t => {
    const picks: string[] = [];
    const h = mountPanel(baseState({ prepare: { mode: 'off', overridden: false } }), {
      surface, prepare: mode => picks.push(mode),
    });
    t.after(() => h.panel.destroy());
    const group = row(h, 'prepareMode');
    const radio = (mode: string) => group.querySelector('[data-prepare-mode="' + mode + '"]');
    radio('off').focus();
    key(radio('off'), 'ArrowRight', { ctrlKey: true });
    key(radio('off'), 'Tab');
    assert.deepEqual(picks, []);
    for (const [press, mode] of [
      ['ArrowLeft', 'enforce'], ['ArrowRight', 'off'], ['ArrowDown', 'shadow'],
      ['End', 'enforce'], ['ArrowUp', 'warn'], ['Home', 'off'],
    ] as const) {
      key(h.dom.document.activeElement, press);
      assert.deepEqual(picks.splice(0), [mode]);
      assert.equal(h.dom.document.activeElement, radio(mode));
      h.panel.update(baseState({ prepare: { mode, overridden: true } }));
      assert.equal(radio(mode).getAttribute('aria-checked'), 'true');
    }
    h.panel.update(baseState({ prepare: { mode: 'off', overridden: true, pending: true } }));
    for (const el of group.querySelectorAll('[role="radio"], [data-prepare-reset]')) {
      assert.equal(el.getAttribute('aria-disabled'), 'true');
      assert.equal(el.disabled, false);
      el.click();
    }
    key(radio('off'), 'ArrowRight');
    assert.equal(h.dom.document.activeElement, radio('off'));
    assert.deepEqual(picks, []);
  });
}

const workflowState = (over: Partial<PanelState> = {}) => baseState({
  workflowModeSupported: true, workflowModeEffective: 'vanilla', workflowModeWorkspace: 'wsflow',
  workflowModeSessionOverride: true, workflowPreferSubagentSupported: true,
  workflowPreferSubagent: 'off', workflowPreferSubagentWorkspace: 'on',
  workflowPreferSubagentSessionOverride: true, ...over,
});

function workflowPanel(over: Partial<PanelState> = {}, surface: PanelOptions['surface'] = 'composer', hold = true) {
  const patches: WorkflowPatch[] = [];
  const h = mountPanel(workflowState(over), { surface, workflow: patch => patches.push(patch) }, { hold });
  return {
    ...h, patches,
    mode: row(h, 'workflowMode'),
    wsflow: h.root.querySelector('[data-workflow-mode="wsflow"]'),
    vanilla: h.root.querySelector('[data-workflow-mode="vanilla"]'),
    modeReset: h.root.querySelector('[data-workflow-reset="mode"]'),
    posture: h.root.querySelector('.d-sc-workflow-posture'),
    toggle: row(h, 'workflowPreferSubagent'),
    postureReset: h.root.querySelector('[data-workflow-reset="posture"]'),
  };
}

test('draft omits live workflow controls even with both capabilities', () => {
  const h = workflowPanel({}, 'new');
  assert.equal(h.mode, null);
  assert.equal(h.posture, null);
  assert.equal(h.root.querySelector('[data-workflow-reset]'), null);
});

for (const surface of ['composer', 'rail'] as const) {
  test(surface + ' shows effective workflow values and labels resets with workspace values', () => {
    const h = workflowPanel({}, surface);
    assert.equal(h.mode.hidden, false);
    assert.equal(h.mode.querySelectorAll('[data-workflow-mode]').length, 2);
    assert.equal(h.wsflow.textContent, 'js.workflow.mode.wsflow.title');
    assert.equal(h.wsflow.getAttribute('aria-pressed'), 'false');
    assert.equal(h.vanilla.getAttribute('aria-pressed'), 'true');
    assert.equal(h.vanilla.disabled, true);
    assert.equal(h.modeReset.textContent, tr('js.lead.workflow_mode.default', 'js.workflow.mode.wsflow.title'));
    assert.equal(h.posture.hidden, false);
    assert.equal(h.toggle.getAttribute('role'), 'switch');
    assert.equal(h.toggle.getAttribute('aria-checked'), 'false');
    assert.equal(h.postureReset.textContent, tr('js.lead.workflow_mode.default', 'js.dc.on'));
    assert.equal(h.root.querySelector('.d-sc-heading').querySelector('.lmenu-tip').hidden, true);
  });
}

test('badges compare effective and workspace values while resets require an own override', () => {
  const h = workflowPanel({ workflowModeSessionOverride: false, workflowPreferSubagentWorkspace: 'off' });
  const modeBadge = h.mode.querySelector('.d-sc-workflow-override');
  const postureBadge = h.posture.querySelector('.d-sc-workflow-override');
  assert.equal(modeBadge.hidden, false, 'inherited difference');
  assert.equal(h.modeReset.disabled, true);
  assert.equal(postureBadge.hidden, true, 'own value matches workspace');
  assert.equal(h.postureReset.disabled, false);

  h.panel.update(workflowState({ workflowModeWorkspace: 'vanilla', workflowPreferSubagentSessionOverride: false }));
  assert.equal(modeBadge.hidden, true);
  assert.equal(h.modeReset.disabled, false);
  assert.equal(postureBadge.hidden, false);
  assert.equal(h.postureReset.disabled, true);
  h.postureReset.click();
  assert.deepEqual(h.patches, []);
});

test('plain folder blocks wsflow even when vanilla is an explicit override', () => {
  const h = workflowPanel({ workflowModePlainFolder: true, workflowModeWorkspace: 'vanilla' });
  assert.equal(h.wsflow.disabled, true);
  assert.match(h.mode.querySelector('.d-sc-hint').textContent, /js\.lead\.workflow_mode\.plain_hint/);
  assert.equal(h.modeReset.disabled, false);
  assert.equal(h.toggle.disabled, false);
});

for (const action of ['wsflow', 'vanilla', 'modeReset'] as const) {
  test(action + ' rejects a click and early release, then confirms once on release after 500ms', () => {
    const state = workflowState(action === 'vanilla' ? { workflowModeEffective: 'wsflow' } : {});
    const h = workflowPanel(state);
    const button = h[action];
    assert.equal(button.disabled, false);
    assert.equal(button.getAttribute('aria-describedby'), h.mode.querySelector('.d-sc-hint').id);
    assert.match(h.mode.querySelector('.d-sc-hint').textContent, /js\.hold\.hint/);
    button.click();
    pointer(h.dom, button, 'pointerdown');
    release(h.dom);
    button.click();
    assert.deepEqual(h.patches, []);
    assert.equal(h.dom.body.querySelector('.d-hold-reject-badge').textContent, 'js.hold.hint');

    pointer(h.dom, button, 'pointerdown');
    h.panel.update({ ...state, notice: 'unrelated' });
    fireTimer(h.dom, 500);
    assert.equal(button.getAttribute('data-hold-state'), 'ready');
    assert.deepEqual(h.patches, []);
    release(h.dom);
    button.click();
    assert.deepEqual(h.patches, [{ workflow_mode: action === 'modeReset' ? '' : action }]);
    assert.deepEqual(h.changes, []);
  });
}

const workflowInterruptions: Array<[string, Partial<PanelState>]> = [
  ['busy', { busy: true }],
  ['hidden', { workflowModeSupported: false }],
  ['active mode changed', { workflowModeEffective: 'wsflow' }],
  ['workspace target changed', { workflowModeWorkspace: 'vanilla' }],
  ['revision changed', { revision: 2 }],
];

for (const action of ['wsflow', 'modeReset'] as const) {
  for (const [reason, update] of workflowInterruptions) {
    test(action + ' cancels a pending or ready hold when ' + reason, () => {
      for (const phase of ['holding', 'ready']) {
        const h = workflowPanel();
        const button = h[action];
        pointer(h.dom, button, 'pointerdown');
        if (phase === 'ready') fireTimer(h.dom, 500);
        assert.equal(button.getAttribute('data-hold-state'), phase);
        h.panel.update(workflowState(update));
        assert.equal(button.getAttribute('data-hold-state'), null);
        assert.equal(h.dom.timers.some((timer: any) => timer.ms === 500), false);
        if (h.wsflow.disabled && h.vanilla.disabled && h.modeReset.disabled) {
          assert.doesNotMatch(h.mode.querySelector('.d-sc-hint').textContent, /js\.hold\.hint/);
        }
        h.panel.update(workflowState());
        release(h.dom);
        assert.deepEqual(h.patches, []);
        h.panel.destroy();
      }
    });
  }
}

test('without WsHoldConfirm mode controls fail closed and posture still toggles and resets by click', () => {
  const h = workflowPanel({}, 'composer', false);
  for (const button of [h.wsflow, h.vanilla, h.modeReset]) {
    assert.equal(button.disabled, true);
    assert.doesNotMatch(h.mode.querySelector('.d-sc-hint').textContent, /js\.hold\.hint/);
    button.click();
  }
  h.toggle.click();
  h.panel.update(workflowState({ workflowPreferSubagent: 'on' }));
  assert.equal(h.toggle.getAttribute('aria-checked'), 'true');
  h.toggle.click();
  h.postureReset.click();
  assert.deepEqual(h.patches, [
    { workflow_prefer_subagent: 'on' }, { workflow_prefer_subagent: 'off' }, { workflow_prefer_subagent: '' },
  ]);
  assert.deepEqual(h.changes, []);
});

const curlSlotsFixture = [
  { id: 'or', slot: 'default', target_url: 'https://openrouter.ai/api', visibility: 'default-shared', auth_method: 'bearer', linked_provider: 'openrouter' },
  { id: 'gh:ci', slot: 'ci', target_url: 'https://api.github.com/', visibility: 'explicit-grant', auth_method: 'bearer', git_host: 'github.com' },
  { id: 'gh:bot', slot: 'bot', target_url: 'https://api.github.com/repos', visibility: 'explicit-grant', auth_method: 'header', alias: 'bot' },
];

test('curl slot selector shows chips, checkbox rows and hints only with slot support', () => {
  const h = mountPanel(baseState({ curlSlotsSupported: true, curlSlots: curlSlotsFixture, curlSlotsStatus: 'ready' }));
  const sub = h.root.querySelector('.d-sc-curl');
  assert.ok(sub, 'curl slot group renders');
  assert.equal(sub.hidden, false);
  assert.equal(sub.querySelector('.d-sc-name').textContent, 'js.controls.curl_slots');
  assert.equal(sub.getAttribute('data-ws-dom-exclude'), '1');
  assert.equal(sub.getAttribute('role'), 'group');
  assert.equal(sub.getAttribute('aria-label'), 'js.controls.curl_slots');

  h.panel.update(baseState({ curlSlotsSupported: false, curlSlots: curlSlotsFixture, curlSlotsStatus: 'ready', revision: 2 }));
  assert.equal(sub.hidden, true);
  assert.equal(sub.querySelector('[data-curl-slot]'), null);
  assert.equal(h.root.querySelector('.d-sc-count').textContent, '0 / 5');

  h.panel.update(baseState({ curlSlotGrants: ['gh:ci'], curlSlots: curlSlotsFixture, curlSlotsStatus: 'ready', revision: 3 }));
  assert.equal(sub.hidden, false);
  assert.equal(h.root.querySelector('.d-sc-count').textContent, '1 / 6');
  const chips = sub.querySelectorAll('.d-sc-curl-chip');
  assert.equal(chips.length, 1);
  assert.equal(chips[0].textContent, 'openrouter.ai · js.controls.curl_linked');
  assert.equal(sub.querySelector('[data-curl-slot="or"]'), null, 'default-shared slots are read-only chips');
  const ci = sub.querySelector('[data-curl-slot="gh:ci"]');
  const bot = sub.querySelector('[data-curl-slot="gh:bot"]');
  assert.equal(ci.getAttribute('role'), 'checkbox');
  assert.equal(ci.getAttribute('aria-checked'), 'true');
  assert.equal(bot.getAttribute('aria-checked'), 'false');
  assert.equal(ci.parentNode.querySelector('.d-sc-hint').textContent, 'js.controls.curl_method.bearer · js.controls.curl_git_host(github.com)');
  assert.equal(bot.parentNode.querySelector('.d-sc-hint').textContent, 'js.controls.curl_method.header · js.controls.curl_alias(bot)');
  assert.equal(sub.querySelector('.d-sc-curl-expand').textContent, tr('js.controls.curl_counts', 1, 2, 1));
  assert.equal(sub.querySelectorAll('.lmenu-q').length, 2, 'help buttons belong to the two key rows only');
  assert.doesNotMatch(sub.textContent, /default-shared|explicit-grant/);
  assert.equal(sub.querySelector('.d-sc-curl-collide'), null, 'no overlapping granted targets');
});

test('curl slot grants change only on trusted clicks for listed explicit-grant slots', () => {
  const h = mountPanel(baseState({ curlSlotGrants: ['gh:ci'], curlSlots: curlSlotsFixture, curlSlotsStatus: 'ready' }));
  const bot = () => h.root.querySelector('[data-curl-slot="gh:bot"]');
  bot().click();
  assert.deepEqual(h.changes, [], 'a synthetic click never grants a slot');
  trustedClick(bot());
  assert.deepEqual(h.changes, [['curlSlotGrants', ['gh:bot', 'gh:ci']]], 'trusted click emits sorted ids');
  trustedClick(h.root.querySelector('[data-curl-slot="gh:ci"]'));
  assert.deepEqual(h.changes[1], ['curlSlotGrants', []], 'revoking the last grant emits an empty list');

  h.panel.update(baseState({ curlSlotGrants: ['gh:ci'], curlSlots: curlSlotsFixture, curlSlotsStatus: 'ready', busy: true, revision: 2 }));
  assert.equal(bot().disabled, true, 'busy disables slot rows');
  trustedClick(bot());
  assert.equal(h.changes.length, 2, 'disabled rows ignore clicks');
});

test('curl slot selector keeps a missing held grant revoke-only and flags colliding targets', () => {
  const overlap = [
    ...curlSlotsFixture,
    { id: 'gh:ops', slot: 'ops', target_url: 'https://api.github.com/', visibility: 'explicit-grant', auth_method: 'bearer' },
  ];
  const h = mountPanel(baseState({ curlSlotGrants: ['gh:ci', 'gh:ops', 'gone'], curlSlots: overlap, curlSlotsStatus: 'ready' }));
  const gone = h.root.querySelector('[data-curl-slot="gone"]');
  assert.ok(gone, 'a held grant missing from the list stays visible');
  assert.equal(gone.disabled, false);
  assert.equal(gone.getAttribute('aria-checked'), 'true');
  assert.equal(gone.parentNode.querySelector('.d-sc-hint').textContent, 'js.controls.curl_slot_missing');
  trustedClick(gone);
  assert.deepEqual(h.changes, [['curlSlotGrants', ['gh:ci', 'gh:ops']]], 'a missing grant can be revoked');
  const boxes = h.root.querySelectorAll('.d-sc-curl-collide');
  assert.equal(boxes.length, 1);
  const body = h.root.querySelector('.d-sc-curl-body');
  assert.equal(body.hidden, true);
  assert.equal(body.contains(boxes[0]), false, 'collisions remain visible outside the fold');
  assert.equal(boxes[0].getAttribute('role'), 'status');
  assert.equal(boxes[0].querySelector('.d-sc-curl-collide-title').textContent, 'js.controls.curl_collision(api.github.com|2|ci, ops)');

  // Once revoked, the missing id is no longer offered and cannot be re-granted.
  h.panel.update(baseState({ curlSlotGrants: ['gh:ci'], curlSlots: overlap, curlSlotsStatus: 'ready', revision: 2 }));
  assert.equal(h.root.querySelector('[data-curl-slot="gone"]'), null);
});

test('curl slot selector shows loading, unavailable, and empty hints without offering grants', () => {
  const h = mountPanel(baseState({ curlSlotsStatus: 'loading' }));
  const empty = () => [...h.root.querySelectorAll('.d-sc-curl-empty')].map((n: any) => n.textContent);
  assert.deepEqual(empty(), ['js.controls.curl_loading']);
  assert.equal(h.root.querySelector('.d-sc-curl-expand').hidden, true, 'no summary before the list is ready');
  h.panel.update(baseState({ curlSlotGrants: ['gh:ci'], curlSlotsStatus: 'error', revision: 2 }));
  assert.deepEqual(empty(), ['js.controls.curl_unavailable']);
  assert.equal(h.root.querySelector('.d-sc-curl-empty').getAttribute('role'), 'status');
  assert.equal(h.root.querySelector('[data-curl-slot="gh:ci"]'), null, 'an unread list offers no rows');
  h.panel.update(baseState({ curlSlots: [], curlSlotsStatus: 'ready', revision: 3 }));
  assert.deepEqual(empty(), ['js.controls.curl_explicit_none', 'js.controls.curl_shared_none']);
});

const manyKeys = (n: number) => Array.from({ length: n }, (_, i) => ({
  id: 'k' + i, slot: 'slot' + i, target_url: `https://h${i}.example.test/`, visibility: 'explicit-grant', auth_method: 'bearer',
}));
const curlReady = (curlSlots: PanelState['curlSlots'], over: Partial<PanelState> = {}) =>
  baseState({ curlSlots, curlSlotsStatus: 'ready', ...over });

test('curl summary bar starts collapsed, toggles open, and keeps shared keys folded', () => {
  const h = mountPanel(curlReady(curlSlotsFixture));
  const q = (sel: string) => h.root.querySelector(sel);
  assert.equal(q('.d-sc-curl-body').hidden, true);
  assert.equal(q('.d-sc-curl-expand').getAttribute('aria-expanded'), 'false');
  const resizes = h.counters.resizes;
  q('.d-sc-curl-expand').click();
  assert.equal(q('.d-sc-curl-body').hidden, false);
  assert.equal(q('.d-sc-curl-expand').getAttribute('aria-expanded'), 'true');
  assert.equal(h.counters.resizes, resizes + 1);
  assert.equal(q('.d-sc-curl-shared').hidden, true, 'shared keys stay a count line');
  assert.equal(q('.d-sc-curl-shared-toggle').textContent, 'js.controls.curl_shared · 1');
  q('.d-sc-curl-shared-toggle').click();
  assert.equal(q('.d-sc-curl-shared').hidden, false);
  assert.equal(q('.d-sc-curl-shared').querySelector('[data-curl-slot]'), null);

  h.panel.update(curlReady(curlSlotsFixture, { curlSlotGrants: ['gh:ci'], revision: 2 }));
  assert.equal(q('.d-sc-curl-body').hidden, false, 'a redraw keeps the disclosure open');
  assert.equal(q('.d-sc-curl-shared').hidden, false);
  assert.equal(q('.d-sc-curl-expand').textContent, tr('js.controls.curl_counts', 1, 2, 1));
  q('.d-sc-curl-expand').click();
  assert.equal(q('.d-sc-curl-body').hidden, true);
  assert.deepEqual(h.changes, []);
});

test('curl key filter appears from six explicit keys and narrows rows', () => {
  const h = mountPanel(curlReady(manyKeys(5)));
  const filter = h.root.querySelector('.d-sc-curl-filter');
  const shown = () => [...h.root.querySelectorAll('[data-curl-slot]')]
    .filter((el: any) => !el.parentNode.hidden).map((el: any) => el.dataset.curlSlot);
  assert.equal(filter.hidden, true);
  assert.equal(filter.placeholder, tr('js.controls.curl_filter'));
  assert.equal(filter.getAttribute('aria-label'), filter.placeholder);
  h.panel.update(curlReady(manyKeys(5), { curlSlotGrants: ['gone'] }));
  assert.equal(filter.hidden, true, 'a missing grant is not an explicit key');
  h.panel.update(curlReady(manyKeys(6)));
  assert.equal(filter.hidden, false);
  h.panel.update(curlReady(manyKeys(12), { revision: 2 }));
  assert.equal(filter.hidden, false);
  filter.value = 'SLOT1';
  filter.dispatchEvent(fixture.makeEvent('input'));
  assert.deepEqual(shown(), ['k1', 'k10', 'k11']);
  h.panel.update(curlReady(manyKeys(12), { busy: true, revision: 3 }));
  assert.equal(h.root.querySelector('.d-sc-curl-filter'), filter, 'the input survives redraws');
  assert.deepEqual(shown(), ['k1', 'k10', 'k11']);
  filter.value = 'nothing';
  filter.dispatchEvent(fixture.makeEvent('input'));
  assert.deepEqual(shown(), []);
  assert.equal(h.root.querySelector('.d-sc-curl-nomatch').hidden, false);
  assert.equal(h.root.querySelector('.d-sc-curl-nomatch').textContent, tr('js.controls.curl_no_match'));
  key(filter, 'Escape');
  assert.equal(filter.value, '');
  assert.equal(h.counters.closes, 0, 'Escape clears the query before it closes the panel');
  assert.equal(shown().length, 12);
  filter.value = 'slot1';
  h.panel.update(curlReady(manyKeys(5), { revision: 4 }));
  assert.equal(filter.hidden, true);
  assert.equal(shown().length, 5, 'a hidden filter never narrows the list');
});

test('curl summary bar reports a held grant whose slot is missing and keeps it revoke-only', () => {
  const h = mountPanel(curlReady(curlSlotsFixture, { curlSlotGrants: ['gone'] }));
  assert.equal(h.root.querySelector('.d-sc-curl-expand').textContent, tr('js.controls.curl_counts', 1, 3, 1) + tr('js.controls.curl_missing', 1));
  trustedClick(h.root.querySelector('[data-curl-slot="gone"]'));
  assert.deepEqual(h.changes, [['curlSlotGrants', []]]);
});

test('a held slot that becomes default-shared appears only in the shared group', () => {
  const slots = manyKeys(1);
  const h = mountPanel(curlReady(slots, { curlSlotGrants: ['k0'] }));
  assert.ok(h.root.querySelector('[data-curl-slot="k0"]'));
  h.panel.update(curlReady([{ ...slots[0]!, visibility: 'default-shared' }], { curlSlotGrants: ['k0'], revision: 2 }));
  assert.equal(h.root.querySelector('[data-curl-slot="k0"]'), null);
  assert.equal(h.root.querySelectorAll('.d-sc-curl-chip').length, 1);
  assert.equal(h.root.querySelector('.d-sc-curl-expand').textContent, tr('js.controls.curl_counts', 0, 0, 1));
  assert.equal(h.root.querySelector('.d-sc-curl-missing').hidden, true);
  assert.deepEqual(h.changes, []);
});

test('unconfigured slots only offer revocation for a held grant', () => {
  const slots = [{ ...manyKeys(1)[0]!, auth_method: '' }];
  const h = mountPanel(curlReady(slots, { curlSlotGrants: ['k0'] }));
  const toggle = () => h.root.querySelector('[data-curl-slot="k0"]');
  assert.equal(toggle().getAttribute('aria-checked'), 'true');
  trustedClick(toggle());
  assert.deepEqual(h.changes, [['curlSlotGrants', []]]);
  h.panel.update(curlReady(slots, { curlSlotGrants: [] }));
  assert.equal(toggle(), null);
  assert.equal(curlGrantAllowed({ curlSlots: slots }, ['k0']), false);
});

test('curlSlotsFrom keeps display metadata only and curlGrantAllowed refuses unlisted additions', () => {
  assert.equal(curlSlotsFrom(null), undefined);
  assert.equal(curlSlotsFrom({ slots: 'x' }), undefined);
  const out = curlSlotsFrom({ slots: [
    { id: 'a', slot: 's', target_url: 'https://x.test/', visibility: 'explicit-grant', auth_method: 'bearer', secret: 'nope', token: 'nope' },
    { id: '', slot: 's', target_url: 'https://y.test/' },
    { id: 'b', slot: 3, target_url: 'https://y.test/' },
  ] });
  assert.equal(out?.length, 1);
  assert.deepEqual(Object.keys(out![0] ?? {}).filter(k => (out![0] as any)[k] !== undefined).sort(),
    ['allow_http_plaintext', 'auth_method', 'id', 'slot', 'target_url', 'visibility']);
  const s = { curlSlots: curlSlotsFixture, curlSlotGrants: ['zombie'] };
  assert.equal(curlGrantAllowed(s, ['gh:ci', 'zombie']), true);
  assert.equal(curlGrantAllowed(s, ['or']), false, 'default-shared slots are never granted');
  assert.equal(curlGrantAllowed(s, ['unknown']), false);
  assert.equal(curlGrantAllowed(s, []), true);
});

test('curl summary bar Manage store opens Settings HTTP Auth Store only on trusted clicks', () => {
  const opened: string[] = [];
  const h = mountPanel(baseState({ curlSlots: curlSlotsFixture, curlSlotsStatus: 'ready' }));
  h.dom.window.wsOpenSettings = (href: string) => { opened.push(href); };
  const store = h.root.querySelector('[data-curl-store]');
  assert.ok(store, 'Manage store link renders in the curl summary bar');
  assert.equal(store.textContent, 'js.controls.curl_manage_store');
  assert.equal(store.getAttribute('data-ws-dom-exclude'), '1');
  assert.ok(h.root.querySelector('.d-sc-curl-bar').contains(store));
  store.click();
  assert.deepEqual(opened, [], 'synthetic clicks are ignored');
  trustedClick(store);
  assert.deepEqual(opened, [CURL_STORE_HREF]);
  assert.equal(CURL_STORE_HREF, '/settings?section=http_auth');

  delete h.dom.window.wsOpenSettings;
  const tabs: unknown[][] = [];
  h.dom.window.open = (...args: unknown[]) => { tabs.push(args); return null; };
  trustedClick(h.root.querySelector('[data-curl-store]'));
  assert.deepEqual(tabs, [[CURL_STORE_HREF, '_blank', 'noopener']], 'outside the shell a new tab keeps any draft');
});

test('curl summary bar Manage store prefers the openStore callback', () => {
  const calls: number[] = [];
  const h = mountPanel(baseState({ curlSlots: curlSlotsFixture, curlSlotsStatus: 'ready' }), { openStore: () => calls.push(1) });
  h.dom.window.wsOpenSettings = () => { throw new Error('callback must win'); };
  trustedClick(h.root.querySelector('[data-curl-store]'));
  assert.deepEqual(calls, [1]);
});
