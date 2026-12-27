import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test, { afterEach } from 'node:test';
import { createRequire } from 'node:module';
import vm from 'node:vm';
import { createDraft } from './session-controls-draft.ts';
import { mount } from './session-controls-panel.ts';
import { composer, ownerFor, rail } from './session-controls-live.ts';
import type { PanelOptions, PanelState } from './session-controls.ts';

const require = createRequire(import.meta.url);
const fixture = require('../../../internal/wsdashboard/testdata/session-controls-fixture.cjs');

const tr = (key: string, ...args: unknown[]) => args.length ? key + '(' + args.join('|') + ')' : key;
const flush = async (turns = 40) => {
  for (let i = 0; i < turns; i++) await Promise.resolve();
};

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

const preRouterSupport = [{
  harness: 'claude', lead: true, available: true, user_message_pre_router: true,
  dashboard_control: true, computer_use_access: true, whiteboard_sidecar: true,
}];

function baseState(over: Partial<PanelState> = {}): PanelState {
  return {
    capable: true, whiteboardOnly: false, revision: 1, whiteboardSidecar: false,
    sidecarSupported: true, sidecarBusy: false, userMessagePreRouter: false,
    preRouterSupported: true, dashboardSupported: true, dashboardControl: false,
    computerSupported: true, computerUse: false, computerUseRemote: false, curlSupported: true, curlAccess: false, readOnly: false, convHistory: false,
    extChat: [], plugins: [], hiring: false, hiringDisabled: false, hiringReason: '',
    safeStop: false, pending: [], busy: false, notice: '', ...over,
  };
}

function mountPanel(state: PanelState, over: Partial<PanelOptions> = {}, opts: any = {}) {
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
  const panel = mount(host, {
    surface: 'composer', tr,
    change: (key, value) => { changes.push([key, value]); },
    stop: () => {}, close: () => {}, resize: () => {}, ...over,
  });
  panel.update(state);
  const root = host.querySelector('.d-session-controls');
  return { dom, panel, root, changes };
}

function setupLive(opts: any = {}) {
  const dom = fixture.createDom({
    ...opts,
    support: opts.support === undefined ? preRouterSupport : opts.support,
  });
  fixture.installHoldConfirm(dom);
  setGlobal('window', dom.window);
  setGlobal('document', dom.document);
  setGlobal('localStorage', dom.localStorage);
  setGlobal('Node', fixture.FakeNode);
  setGlobal('Element', fixture.El);
  const pending: Array<{ url: string; body: any; resolve: (response: any) => void }> = [];
  const base = dom.fetch;
  const fetch = (url: string, init: any = {}) => {
    const pathname = new URL(String(url), 'http://127.0.0.1').pathname;
    if (init.method === 'POST' && pathname.endsWith('/pre-router')) {
      return new Promise(resolve => pending.push({
        url: String(url), body: JSON.parse(init.body), resolve,
      }));
    }
    return base(url, init);
  };
  setGlobal('fetch', fetch);
  const warn: string[] = [];
  const makeHooks = () => ({
    id: dom.agent.id, tr,
    refresh() {}, saved() {}, warn(message: string) { warn.push(message); },
    blocked: () => false, needsHold: () => false, markHold() {}, hidden: () => false,
  });
  return { dom, hooks: makeHooks(), pending, warn, makeHooks };
}

async function openPanel(dom: any) {
  dom.trigger.click();
  await flush();
  const pop = dom.document.querySelector('.d-sc-popover');
  assert.ok(pop, 'composer panel must open');
  return pop;
}

test('draft defaults pre-router off, gates capability, validates and blocks Claude import without losing selection', () => {
  const fresh = createDraft({});
  assert.equal(fresh.state.userMessagePreRouter, false);
  assert.equal(fresh.state.preRouterSupported, false);
  fresh.change('userMessagePreRouter', true);
  assert.equal(fresh.state.userMessagePreRouter, false, 'unsupported switch refuses');
  assert.equal(createDraft({ userMessagePreRouter: 'true' as unknown as boolean }).state.userMessagePreRouter, false);

  const draft = createDraft({ whiteboardOnly: true, userMessagePreRouter: true });
  assert.equal(draft.state.userMessagePreRouter, true);
  assert.equal(draft.update({ lead: true, available: true, user_message_pre_router: true }, false, false), false);
  assert.equal(draft.state.preRouterSupported, true);
  assert.equal(draft.snapshot().userMessagePreRouter, true);
  assert.equal(draft.snapshot().needsCheck, true, 'pre-router requires a fresh capability check');
  assert.equal(draft.importBlocked(), true);
  assert.equal(draft.state.userMessagePreRouter, true, 'blocked import keeps the selection');

  const selections = {
    whiteboardOnly: true, whiteboardSidecar: false, userMessagePreRouter: true,
    dashboardControl: false, convHistory: false, extChat: [], computerUse: false, computerUseRemote: false, curlAccess: false, hiring: false,
  };
  const modern = { lead: true, available: true, approval_capabilities: {}, user_message_pre_router: true };
  assert.equal(draft.validate(selections, modern, [], '', undefined), '');
  assert.equal(draft.validate(selections, { ...modern, user_message_pre_router: false }, [], '', undefined), 'js.controls.changed');

  draft.change('whiteboardOnly', false);
  assert.equal(draft.state.userMessagePreRouter, true, 'whiteboardOnly off never clamps pre-router off');
  assert.equal(draft.update({ lead: true, available: true, user_message_pre_router: false }, false, false), true);
  assert.equal(draft.state.userMessagePreRouter, false, 'confirmed capability loss clears the switch');
  assert.equal(draft.importBlocked(), false);

  const agy = { harness: 'agy', lead: true, available: true, user_message_pre_router: true };
  const agyDraft = createDraft({ whiteboardOnly: false });
  assert.equal(agyDraft.update(agy, false, false), false);
  agyDraft.change('userMessagePreRouter', true);
  assert.equal(agyDraft.state.userMessagePreRouter, true, 'Agy lead advertises the same pre-router mode');
  assert.equal(agyDraft.validate({ ...selections, whiteboardOnly: false, userMessagePreRouter: true }, agy, [], '', undefined), '');
});

test('panel renders an independent pre-router card gated by capability and privileged busy only', () => {
  const h = mountPanel(baseState({ userMessagePreRouter: true, preRouterSupported: true }));
  const modes = h.root.querySelectorAll('.d-sc-column')[0];
  const row = modes.querySelector('[data-control="userMessagePreRouter"]');
  assert.ok(row, 'pre-router row renders');
  assert.equal(modes.lastElementChild, row.parentNode, 'row sits at the bottom of the modes column');
  assert.equal(row.parentNode.querySelector('.d-sc-name').textContent, 'js.controls.pre_router');
  assert.equal(row.parentNode.querySelector('.lmenu-tooltip').textContent, 'js.controls.pre_router_hint');
  assert.equal(row.parentNode.hidden, false);
  assert.equal(row.getAttribute('aria-checked'), 'true');
  assert.equal(h.root.querySelector('.d-sc-empty').hidden, true, 'no empty mode label while router is on');
  const chips = h.root.querySelector('.d-sc-chips').children;
  assert.equal(chips[chips.length - 1].textContent, 'js.controls.pre_router');
  assert.equal(chips[chips.length - 1].hidden, false);
  assert.equal([...h.root.querySelectorAll('.d-sc-restart')].every((band: any) => band.hidden), true,
    'pre-router never adds a pending restart band');
  assert.equal([...h.root.querySelectorAll('.d-sc-badge')].some((badge: any) => badge.getAttribute('data-restart') === 'userMessagePreRouter'), false);

  row.click();
  assert.deepEqual(h.changes, [['userMessagePreRouter', false]], 'normal click toggles without a hold');
  assert.equal(h.dom.timers.length, 0);

  h.panel.update(baseState({ userMessagePreRouter: false, preRouterSupported: true, boardBusy: true, busy: false, revision: 2 }));
  assert.equal(row.disabled, false, 'boardBusy does not gate the privileged pre-router control');
  h.panel.update(baseState({ userMessagePreRouter: false, preRouterSupported: true, boardBusy: false, busy: true, revision: 3 }));
  assert.equal(row.disabled, true, 'privileged busy gates pre-router');
  h.panel.update(baseState({ userMessagePreRouter: false, preRouterSupported: false, capable: true, revision: 4 }));
  assert.equal(row.parentNode.hidden, true, 'unsupported harness hides the row');
  h.panel.update(baseState({ userMessagePreRouter: false, preRouterSupported: true, capable: false, revision: 5 }));
  assert.equal(row.parentNode.hidden, true, 'non-lead or companion session hides the row');

  const draft = mountPanel(baseState({ userMessagePreRouter: false, preRouterSupported: true }), { surface: 'new' });
  const draftModes = draft.root.querySelectorAll('.d-sc-column')[0];
  const draftRow = draftModes.querySelector('[data-control="userMessagePreRouter"]');
  assert.ok(draftRow);
  assert.equal(draftModes.lastElementChild, draftRow.parentNode, 'new-session draft card sits at the bottom of modes');
  assert.equal(draftRow.disabled, false);
  draftRow.click();
  assert.deepEqual(draft.changes, [['userMessagePreRouter', true]], 'draft toggles pre-router instantly without a hold');
  assert.equal(draft.root.querySelectorAll('.d-sc-restart').length, 0);
});

test('live pre-router toggles optimistically across panel, posts independently, reconciles revisions, and hides on 404', async () => {
  const env = setupLive({
    id: 'pre-router-a',
    agent: { whiteboard_only: false, whiteboard_only_rev: 5, user_message_pre_router: false, user_message_pre_router_rev: 5 },
  });
  const control = composer(env.hooks as any, env.dom.trigger as any, { on: false, rev: 5, preRouter: { on: false, rev: 5 } });
  control.sync({ ...env.dom.agent });
  await flush();
  const pop = await openPanel(env.dom);
  const row = pop.querySelector('[data-control="userMessagePreRouter"]');
  assert.ok(row);
  assert.equal(row.parentNode.hidden, false);

  row.click();
  assert.equal(control.on(), false, 'whiteboard mode stays independent');
  assert.equal(ownerFor('pre-router-a').preRouterOn, true, 'optimistic state before the POST resolves');
  assert.equal(row.getAttribute('aria-checked'), 'true');
  assert.equal(pop.querySelector('.d-sc-empty').hidden, true);
  const chip = pop.querySelector('.d-sc-chips').children[pop.querySelector('.d-sc-chips').children.length - 1];
  assert.equal(chip.textContent, 'js.controls.pre_router');
  assert.equal(chip.hidden, false);
  assert.equal([...pop.querySelectorAll('.d-sc-restart')].every((band: any) => band.hidden), true,
    'pre-router never adds a pending restart band');
  assert.equal(env.pending.length, 1);
  const first = env.pending[0]!;
  assert.equal(first.url, '/s/pre-router-a/pre-router');
  assert.deepEqual(first.body, { user_message_pre_router: true });

  first.resolve(fixture.makeResponse(200, { user_message_pre_router: true, user_message_pre_router_rev: 6 }));
  await flush();
  assert.equal(ownerFor('pre-router-a').preRouterOn, true);

  // Stale page and stale read revisions never undo the newer save.
  ownerFor('pre-router-a').page({ on: false, rev: 5, preRouter: { on: false, rev: 5 } });
  assert.equal(ownerFor('pre-router-a').preRouterOn, true);
  const apply1 = control.beginRead();
  const apply2 = control.beginRead();
  apply2({ ...env.dom.agent, user_message_pre_router: true, user_message_pre_router_rev: 7, dashboard_control_access: true });
  apply1({ ...env.dom.agent, user_message_pre_router: false, user_message_pre_router_rev: 6, dashboard_control_access: false });
  await flush();
  assert.equal(ownerFor('pre-router-a').preRouterOn, true, 'older read still reconciles a newer pre-router revision');

  // Newer page revision turns it off; a failed toggle rolls back and a 404 hides it.
  ownerFor('pre-router-a').page({ on: false, rev: 5, preRouter: { on: false, rev: 8 } });
  assert.equal(ownerFor('pre-router-a').preRouterOn, false);
  row.click();
  await flush();
  assert.equal(env.pending.length, 2);
  env.pending[1]!.resolve(fixture.makeResponse(404, 'pre-router unavailable'));
  await flush();
  assert.equal(ownerFor('pre-router-a').preRouterOn, false, '404 rolls back optimistic state');
  assert.equal(ownerFor('pre-router-a').preRouterUnsupported, true);
  assert.equal(row.parentNode.hidden, true, '404 hides the pre-router row');
  assert.deepEqual(env.warn, ['pre-router unavailable'], 'latest 404 surfaces the daemon error');
  control.destroy();
});

test('live pre-router ignores stale POST failures and stays capability and permission gated', async () => {
  const env = setupLive({
    id: 'pre-router-b',
    agent: { user_message_pre_router: false, user_message_pre_router_rev: 1 },
  });
  const control = composer(env.hooks as any, env.dom.trigger as any, { on: false, rev: 1, preRouter: { on: false, rev: 1 } });
  control.sync({ ...env.dom.agent });
  await flush();
  const pop = await openPanel(env.dom);
  const row = pop.querySelector('[data-control="userMessagePreRouter"]');
  row.click();
  row.click();
  await flush();
  assert.equal(env.pending.length, 2);
  env.pending[1]!.resolve(fixture.makeResponse(200, { user_message_pre_router: false, user_message_pre_router_rev: 3 }));
  await flush();
  assert.equal(ownerFor('pre-router-b').preRouterOn, false);
  env.pending[0]!.resolve(fixture.makeResponse(404, 'stale unsupported response'));
  await flush();
  assert.equal(ownerFor('pre-router-b').preRouterOn, false, 'stale 404 does not undo the newer answer');
  assert.equal(ownerFor('pre-router-b').preRouterUnsupported, false, 'stale 404 does not hide a supported row');
  assert.equal(row.parentNode.hidden, false, 'supported row remains visible after stale 404');
  assert.deepEqual(env.warn, [], 'stale 404 is not reported as the latest error');
  control.destroy();

  const unsupported = setupLive({
    id: 'pre-router-c',
    agent: { user_message_pre_router: false, user_message_pre_router_rev: 1 },
    support: [{ harness: 'claude', lead: true, available: true, dashboard_control: true, computer_use_access: true, whiteboard_sidecar: true }],
  });
  const c2 = composer(unsupported.hooks as any, unsupported.dom.trigger as any, { on: false, rev: 1 });
  c2.sync({ ...unsupported.dom.agent });
  await flush();
  const pop2 = await openPanel(unsupported.dom);
  const row2 = pop2.querySelector('[data-control="userMessagePreRouter"]');
  assert.equal(row2.parentNode.hidden, true, 'missing capability hides the row');
  ownerFor('pre-router-c').change('userMessagePreRouter', true, tr);
  await flush();
  assert.equal(unsupported.pending.length, 0, 'unsupported capability refuses the write');
  c2.destroy();

  const lan = setupLive({
    id: 'pre-router-d',
    agent: { can_control: false, user_message_pre_router: false, user_message_pre_router_rev: 1 },
  });
  const c3 = composer(lan.hooks as any, lan.dom.trigger as any, { on: false, rev: 1 });
  c3.sync({ ...lan.dom.agent });
  await flush();
  const pop3 = await openPanel(lan.dom);
  const row3 = pop3.querySelector('[data-control="userMessagePreRouter"]');
  assert.equal(row3.disabled, true, 'can_control false gates the privileged pre-router control');
  row3.click();
  await flush();
  assert.equal(lan.pending.length, 0, 'privileged busy refuses the LAN write');
  assert.equal(ownerFor('pre-router-d').preRouterOn, false);
  c3.destroy();
});

test('LAN viewer keeps whiteboard-only holds while pre-router stays denied', async () => {
  const env = setupLive({
    id: 'pre-router-lan',
    agent: { can_control: false, whiteboard_only: false, whiteboard_only_rev: 1, user_message_pre_router: false, user_message_pre_router_rev: 1 },
  });
  const control = composer(env.hooks as any, env.dom.trigger as any, { on: false, rev: 1, preRouter: { on: false, rev: 1 } });
  control.sync({ ...env.dom.agent });
  await flush();
  const pop = await openPanel(env.dom);
  const preRow = pop.querySelector('[data-control="userMessagePreRouter"]');
  const board = pop.querySelector('[data-control="whiteboardOnly"]');
  assert.equal(preRow.disabled, true, 'LAN viewer cannot change the privileged pre-router mode');
  assert.equal(board.disabled, false, 'LAN viewer still controls whiteboard-only');
  board.dispatchEvent(fixture.makeEvent('pointerdown', { button: 0, isPrimary: true, pointerId: 1, clientX: 10, clientY: 10 }));
  const timer = env.dom.timers.find((entry: any) => entry.ms === 500);
  assert.ok(timer, 'whiteboard-only ON hold timer armed for LAN viewer');
  env.dom.timers.splice(env.dom.timers.indexOf(timer), 1);
  timer.fn();
  env.dom.window.dispatchEvent(fixture.makeEvent('pointerup', { pointerId: 1, clientX: 10, clientY: 10 }));
  board.click();
  await flush();
  assert.equal(control.on(), true, 'LAN whiteboard-only hold still applies');
  assert.equal(env.dom.trigger.getAttribute('data-wbonly'), '1');
  const posts = env.dom.fetchCalls.filter((call: any) => call.method === 'POST');
  assert.deepEqual(posts.map((call: any) => call.url), ['/s/pre-router-lan/whiteboard-only']);
  assert.deepEqual(posts[0].body, { whiteboard_only: true });
  assert.equal(env.pending.length, 0, 'no pre-router write is attempted');
  control.destroy();
});

test('Agy lead advertises and toggles the pre-router card like any other harness', async () => {
  const agySupport = [{
    harness: 'agy', lead: true, available: true, user_message_pre_router: true,
    dashboard_control: true, computer_use_access: true, whiteboard_sidecar: true,
  }];
  const env = setupLive({ id: 'pre-router-agy', backend: 'agy', support: agySupport });
  const control = composer(env.hooks as any, env.dom.trigger as any, { on: false, rev: 1, preRouter: { on: false, rev: 1 } });
  control.sync({ ...env.dom.agent });
  await flush();
  const pop = await openPanel(env.dom);
  const row = pop.querySelector('[data-control="userMessagePreRouter"]');
  assert.equal(row.parentNode.hidden, false, 'Agy mode exposes the pre-router card without a harness exclusion');
  assert.equal(row.disabled, false);
  row.click();
  await flush();
  assert.equal(env.pending.length, 1);
  assert.equal(env.pending[0]!.url, '/s/pre-router-agy/pre-router');
  assert.deepEqual(env.pending[0]!.body, { user_message_pre_router: true });
  assert.equal(ownerFor('pre-router-agy').preRouterOn, true);
  control.destroy();
});

test('rail and composer synchronize pre-router state and hide it for non-lead sessions', async () => {
  const env = setupLive({
    id: 'pre-router-rail',
    agent: { whiteboard_only: false, whiteboard_only_rev: 2, user_message_pre_router: false, user_message_pre_router_rev: 2 },
  });
  env.dom.trigger.setAttribute('data-pre-router', '0');
  env.dom.trigger.setAttribute('data-pre-router-rev', '2');
  const control = composer(env.hooks as any, env.dom.trigger as any, { on: false, rev: 2, preRouter: { on: false, rev: 2 } });
  control.sync({ ...env.dom.agent });
  const railHost = env.dom.document.createElement('div');
  env.dom.body.appendChild(railHost);
  const railControl = rail(env.makeHooks() as any, railHost as any, () => {}, () => {});
  railControl.sync({ ...env.dom.agent });
  await flush();
  const railRow = railHost.querySelector('[data-control="userMessagePreRouter"]');
  assert.ok(railRow, 'rail panel renders the pre-router card');
  assert.equal(railRow.getAttribute('aria-checked'), 'false');
  const pop = await openPanel(env.dom);
  const compRow = pop.querySelector('[data-control="userMessagePreRouter"]');
  compRow.click();
  await flush();
  assert.equal(env.pending.length, 1);
  assert.equal(railRow.getAttribute('aria-checked'), 'true', 'composer toggle mirrors into rail');
  assert.equal(compRow.getAttribute('aria-checked'), 'true');
  assert.equal(env.dom.trigger.getAttribute('data-pre-router'), '1');
  env.pending[0]!.resolve(fixture.makeResponse(200, { user_message_pre_router: true, user_message_pre_router_rev: 3 }));
  await flush();
  railRow.click();
  await flush();
  assert.equal(env.pending.length, 2);
  assert.equal(compRow.getAttribute('aria-checked'), 'false', 'rail toggle mirrors into composer');
  assert.equal(railRow.getAttribute('aria-checked'), 'false');
  assert.equal(env.dom.trigger.getAttribute('data-pre-router'), '0');
  env.pending[1]!.resolve(fixture.makeResponse(200, { user_message_pre_router: false, user_message_pre_router_rev: 4 }));
  await flush();
  assert.equal(env.dom.trigger.getAttribute('data-pre-router-rev'), '4');
  for (const surface of [pop, railHost]) {
    assert.equal([...surface.querySelectorAll('.d-sc-restart')].every((band: any) => band.hidden), true,
      'pre-router toggling never shows a restart prompt');
    assert.equal([...surface.querySelectorAll('.d-sc-restart')].filter((band: any) => !band.hidden).length, 0);
  }
  railControl.sync({ ...env.dom.agent, is_child: true });
  assert.equal(railHost.querySelector('.d-session-controls'), null, 'non-lead child rail hides shared controls');
  railControl.destroy();
  control.destroy();
});

test('whiteboard adapter reads data-pre-router independently of data-wbonly and forwards it to the shared owner', async () => {
  const h = fixture.createSessionHarness({
    id: 'pre-router-js', serverOn: null,
    support: preRouterSupport,
    agent: { user_message_pre_router: false, user_message_pre_router_rev: 2 },
  });
  assert.equal(h.clive.hasAttribute('data-wbonly'), false);
  h.reset();
  h.trigger.setAttribute('data-pre-router', '1');
  h.trigger.setAttribute('data-pre-router-rev', '4');
  h.boot();
  await h.flush();
  await h.openPanel();
  const row = h.row('userMessagePreRouter', h.panel());
  assert.ok(row, 'pre-router row renders from the initial trigger fallback');
  assert.equal(row.getAttribute('aria-checked'), 'true');
  assert.equal(h.wbOnlyOn(), false, 'whiteboard mode remains off');
  h.reset();

  const h2 = fixture.createSessionHarness({
    id: 'pre-router-js-clive', serverOn: null,
    support: preRouterSupport,
    agent: { user_message_pre_router: false, user_message_pre_router_rev: 2 },
  });
  h2.clive.setAttribute('data-pre-router', '1');
  h2.clive.setAttribute('data-pre-router-rev', '4');
  h2.reset();
  h2.boot();
  await h2.flush();
  await h2.openPanel();
  const row2 = h2.row('userMessagePreRouter', h2.panel());
  assert.ok(row2, 'pre-router row renders without a data-wbonly attribute');
  assert.equal(row2.parentNode.hidden, false);
  assert.equal(row2.getAttribute('aria-checked'), 'true');
  assert.equal(h2.wbOnlyOn(), false, 'whiteboard mode remains off');
  h2.reset();
});

test('composer mirrors eligible pre-router trigger state and revision independently while closed', async () => {
  const env = setupLive({
    id: 'pre-router-trigger',
    agent: { user_message_pre_router: false, user_message_pre_router_rev: 2 },
  });
  env.dom.trigger.setAttribute('data-pre-router', '0');
  env.dom.trigger.setAttribute('data-pre-router-rev', '4');
  const control = composer(env.hooks as any, env.dom.trigger as any, {
    on: false, rev: 10, preRouter: { on: false, rev: 4 },
  });
  control.sync({ ...env.dom.agent });
  await flush();

  const owner = ownerFor('pre-router-trigger');
  owner.page({ on: true, rev: 11, preRouter: { on: true, rev: 5 } });
  assert.equal(env.dom.trigger.getAttribute('data-pre-router'), '1');
  assert.equal(env.dom.trigger.getAttribute('data-pre-router-rev'), '5');
  assert.equal(env.dom.trigger.getAttribute('data-wbonly'), '1');

  owner.page({ on: false, rev: 12, preRouter: { on: true, rev: 5 } });
  assert.equal(env.dom.trigger.getAttribute('data-pre-router'), '1', 'whiteboard updates do not roll back pre-router');
  assert.equal(env.dom.trigger.getAttribute('data-pre-router-rev'), '5');
  control.destroy();
});

test('live session-controls pre-router toggle drives composer X-WS-Router marker and 305s vs 30s watchdog together', async () => {
  const env = setupLive({
    id: 'pre-router-watchdog',
    agent: { user_message_pre_router: false, user_message_pre_router_rev: 1 },
  });
  env.dom.trigger.setAttribute('data-pre-router', '0');
  env.dom.trigger.setAttribute('data-pre-router-rev', '1');
  const control = composer(env.hooks as any, env.dom.trigger as any, {
    on: false, rev: 1, preRouter: { on: false, rev: 1 },
  });
  control.sync({ ...env.dom.agent });
  await flush();

  const inputSrc = readFileSync(new URL('../../../internal/wsdashboard/assets/dashboard-composer-input.js', import.meta.url), 'utf8');
  const deliverySrc = require('../../../internal/wsdashboard/testdata/asset-source.cjs').readAssetSource('wsdashboard', 'dashboard-composer-delivery.js');
  const outboxSection = deliverySrc.match(/\n  \/\/ --- outbox [^]*?\n  function outboxSync\([^]*?\n  \}\n/)?.[0];
  assert.ok(outboxSection, 'outbox section must exist');
  const animSrc = readFileSync(new URL('../../../internal/wsdashboard/assets/dashboard-animation.js', import.meta.url), 'utf8');
  const bubbleSrc = readFileSync(new URL('../../../internal/wsdashboard/assets/dashboard-composer-outbox-bubble.js', import.meta.url), 'utf8');

  const crow = env.dom.document.createElement('div');
  crow.className = 'crow';
  env.dom.body.appendChild(crow);
  const liveEl = env.dom.document.createElement('div');
  const dockEl = env.dom.document.createElement('div');
  dockEl.id = 'erouter-dock';
  env.dom.body.appendChild(dockEl);

  let now = 0, nextTimer = 0, availableCalls = 0;
  const timers = new Map<number, { fn: () => void; ms: number; at: number }>();
  const requests: Array<{ headers: Record<string, string>; resolve: (payload: Record<string, unknown>) => void }> = [];
  const createEl = (tag: string) => {
    const el = env.dom.document.createElement(tag);
    if (typeof el.append !== 'function') {
      el.append = (...nodes: any[]) => { for (const n of nodes) el.appendChild(n); };
    }
    if (typeof el.replaceChildren !== 'function') {
      el.replaceChildren = (...nodes: any[]) => {
        for (const c of [...el.children]) el.removeChild(c);
        for (const n of nodes) el.appendChild(n);
      };
    }
    return el;
  };
  const docProxy = {
    documentElement: env.dom.document.documentElement,
    createElement: createEl,
    getElementById: (id: string) => {
      if (id === 'erouter-dock') return dockEl;
      return env.dom.document.getElementById(id);
    },
    querySelector: (sel: string) => (sel === '#r-convlive .clive' ? liveEl : null),
  };
  const winProxy = { CSS: null, fetch: true, addEventListener() {} };
  const ctx = vm.createContext({
    window: winProxy,
    doc: docProxy,
    document: docProxy,
    root: docProxy.documentElement,
    rid: 'pre-router-watchdog',
    compact: false,
    liveMode: true,
    assetsSkewed: false,
    routerStack: { available: (id: string) => { availableCalls++; return id === 'pre-router-watchdog'; } },
    q: () => [],
    ctext: { value: '', closest: (sel: string) => (sel === '.crow' ? crow : null), focus() {} },
    chl: null,
    imgs: [], imgTrash: {}, imgSeq: 0, textFiles: [], binFiles: [], txtSeq: 0, binSeq: 0,
    Date: { now: () => now },
    Math,
    setTimeout(fn: () => void, ms: number) {
      const id = ++nextTimer;
      timers.set(id, { fn, ms, at: now + ms });
      return id;
    },
    clearTimeout(id: number) { timers.delete(id); },
    requestAnimationFrame: () => 0,
    cancelAnimationFrame() {},
    fetch(_url: string, init: { headers: Record<string, string> }) {
      return new Promise(resolve => {
        requests.push({
          headers: init.headers,
          resolve: payload => resolve({ ok: true, status: 200, text: () => Promise.resolve(JSON.stringify(payload)) }),
        });
      });
    },
    release() {}, saveDraft: () => Promise.resolve(true), followConvo() {}, boardFlushViewed() {},
    cancelComposerFlush() {}, pumpComposerFlush() {}, chipList: () => [], topicNotes: () => [],
    wsT: (k: string) => k, boardOwn: {}, draftDetached: false, noteWarn() {}, noteOk() {},
    onSessionReset() {},
  });
  vm.runInContext(animSrc + '\n' + inputSrc + '\n' + outboxSection + '\n' + bubbleSrc, ctx);

  const enqueue = async (text: string) => {
    const m: any = { body: { text }, pics: [], tfiles: [], own: [], user: '', back: { text, chips: [], topics: [], mentions: [] } };
    ctx.outboxAdd(m);
    await flush(10);
    return m;
  };
  const advance = (ms: number) => {
    now += ms;
    for (const [id, t] of [...timers]) {
      if (t.at <= now) { timers.delete(id); t.fn(); }
    }
  };

  // 1. Initially disabled (data-pre-router="0"): 30s watchdog, no X-WS-Router header.
  const mOff = await enqueue('before toggle');
  assert.equal(requests[0]!.headers['X-WS-Router'], undefined);
  assert.equal([...timers.values()][0]!.ms, 30000);
  assert.equal(availableCalls, 0);
  advance(30000);
  assert.equal(mOff.paused, true);
  assert.equal(mOff.recoveryState, 'unknown');
  ctx.outboxDrop(mOff);

  // 2. Toggle ON in live panel -> trigger optimistically flips to data-pre-router="1" -> 305s + X-WS-Router: 1.
  const pop = await openPanel(env.dom);
  const row = pop.querySelector('[data-control="userMessagePreRouter"]');
  row.click();
  await flush();
  assert.equal(env.dom.trigger.getAttribute('data-pre-router'), '1');

  const mOn = await enqueue('after toggle on');
  assert.equal(requests[1]!.headers['X-WS-Router'], '1');
  assert.equal([...timers.values()][0]!.ms, 305000);
  assert.equal(availableCalls, 1);
  advance(30000);
  assert.equal(mOn.paused, undefined, 'pre-router send must survive 30s ordinary watchdog');
  requests[1]!.resolve({ id: '20261223T100000.000000010Z-00000010', routed: true });
  await flush(10);
  assert.equal(ctx.outbox.length, 0);

  // Confirm 200 on toggle ON, then toggle OFF -> reverts trigger to "0" -> 30s + no marker.
  env.pending[0]!.resolve(fixture.makeResponse(200, { user_message_pre_router: true, user_message_pre_router_rev: 2 }));
  await flush();
  row.click();
  await flush();
  assert.equal(env.dom.trigger.getAttribute('data-pre-router'), '0');

  const mOff2 = await enqueue('after toggle off');
  assert.equal(requests[2]!.headers['X-WS-Router'], undefined);
  assert.equal([...timers.values()][0]!.ms, 30000);
  assert.equal(availableCalls, 1);
  advance(30000);
  assert.equal(mOff2.paused, true);
  assert.equal(mOff2.recoveryState, 'unknown');
  control.destroy();
});
