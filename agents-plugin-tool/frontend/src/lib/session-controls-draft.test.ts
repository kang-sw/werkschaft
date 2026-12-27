import assert from 'node:assert/strict';
import test, { afterEach } from 'node:test';
import { createDraft, settle, sidecarSettings, support } from './session-controls-draft.ts';

const savedFetch = globalThis.fetch;
afterEach(() => {
  globalThis.fetch = savedFetch;
});

function harness(over: Record<string, unknown> = {}) {
  return { lead: true, available: true, ...over };
}

function jsonResponse(status: number, data: unknown) {
  return {
    ok: status >= 200 && status < 300,
    status,
    async json() { return data; },
  } as unknown as Response;
}

test('draft resets high-impact grants, seeds only mode preferences, and gates unsupported switches', () => {
  const draft = createDraft({ whiteboardOnly: true, whiteboardSidecar: true });
  assert.equal(draft.state.whiteboardOnly, true);
  assert.equal(draft.state.whiteboardSidecar, false, 'sidecar waits for known capability');
  for (const key of ['dashboardControl', 'convHistory', 'computerUse', 'curlAccess'] as const) {
    assert.equal(draft.state[key], false, key + ' resets OFF on a new draft');
  }
  assert.deepEqual(draft.state.extChat, []);
  assert.equal(draft.state.hiring, false);

  const off = createDraft({ whiteboardOnly: false, whiteboardSidecar: true });
  assert.equal(off.state.whiteboardOnly, false);
  assert.equal(off.state.whiteboardSidecar, false, 'sidecar cannot seed without whiteboardOnly');

  draft.change('dashboardControl', true);
  draft.change('whiteboardSidecar', true);
  draft.change('computerUse', true);
  draft.change('curlAccess', true);
  assert.equal(draft.state.dashboardControl, false, 'unsupported dashboard grant is refused');
  assert.equal(draft.state.computerUse, false, 'unsupported computer grant is refused');
  assert.equal(draft.state.curlAccess, false, 'unsupported curl grant is refused');
  draft.update(harness({ whiteboard_sidecar: true, dashboard_control: true, computer_use_access: true, curl_access: true }), false, false);
  draft.change('dashboardControl', true);
  draft.change('convHistory', true);
  draft.change('computerUse', true);
  draft.change('curlAccess', true);
  draft.change('extChat', ['plug-a', 'plug-a']);
  assert.equal(draft.state.dashboardControl, true);
  assert.equal(draft.state.convHistory, true);
  assert.equal(draft.state.computerUse, true);
  assert.equal(draft.state.curlAccess, true);
  assert.deepEqual(draft.state.extChat, ['plug-a', 'plug-a']);
  draft.change('hiring', true);
  assert.equal(draft.state.hiring, false, 'hiring is never toggled in the creation draft');
  assert.equal(draft.state.whiteboardSidecar, true, 'known sidecar capability applies the default');
  draft.change('whiteboardOnly', false);
  assert.equal(draft.state.whiteboardSidecar, false, 'turning whiteboardOnly off clears sidecar');
  draft.change('whiteboardOnly', true);
  assert.equal(draft.state.whiteboardSidecar, true, 'turning whiteboardOnly on re-applies the default');
  draft.update(harness({ whiteboard_sidecar: false, dashboard_control: false, computer_use_access: false, curl_access: false }), false, false);
  assert.equal(draft.state.dashboardControl, false, 'confirmed loss clears dashboard');
  assert.equal(draft.state.computerUse, false, 'confirmed loss clears computer use');
  assert.equal(draft.state.curlAccess, false, 'confirmed loss clears curl access');
  draft.change('dashboardControl', true);
  assert.equal(draft.state.dashboardControl, false, 'unsupported grant stays refused after loss');
  draft.change('curlAccess', true);
  assert.equal(draft.state.curlAccess, false, 'unsupported curl grant stays refused after loss');
  const busy = createDraft({ whiteboardOnly: true });
  busy.update(harness({ dashboard_control: true }), true, false);
  busy.change('dashboardControl', true);
  assert.equal(busy.state.dashboardControl, false, 'busy draft ignores switch changes');
  busy.update(harness({ dashboard_control: true }), false, true);
  assert.equal(busy.state.busy, false);
  assert.equal(busy.state.readOnly, true);
  busy.change('dashboardControl', true);
  assert.equal(busy.state.dashboardControl, true);
});

test('draft update reports confirmed capability loss while unknown support keeps intent', () => {
  const draft = createDraft({ whiteboardOnly: true });
  const full = harness({ whiteboard_sidecar: true, dashboard_control: true, computer_use_access: true, curl_access: true });
  draft.update(full, false, false);
  draft.change('whiteboardSidecar', true);
  draft.change('dashboardControl', true);
  draft.change('computerUse', true);
  draft.change('curlAccess', true);
  assert.equal(draft.update(undefined, false, false), false, 'unknown support is not a confirmed loss');
  assert.equal(draft.state.dashboardControl, true);
  assert.equal(draft.state.whiteboardSidecar, true);
  assert.equal(draft.state.computerUse, true);
  assert.equal(draft.state.curlAccess, true);
  assert.equal(draft.update(harness({ dashboard_control: true }), false, false), true);
  assert.equal(draft.state.dashboardControl, true);
  assert.equal(draft.state.whiteboardSidecar, false, 'lost sidecar support clears the grant');
  assert.equal(draft.state.computerUse, false, 'lost computer support clears the grant');
  assert.equal(draft.state.curlAccess, false, 'lost curl support clears the grant');
  assert.equal(draft.update(undefined, true, false), false, 'busy update leaves intent untouched');
  draft.change('dashboardControl', true);
  assert.equal(draft.state.dashboardControl, true);
});

test('draft snapshot is immutable and needs a fresh check for native grants', () => {
  const draft = createDraft({ whiteboardOnly: true });
  draft.update(harness({ whiteboard_sidecar: true, dashboard_control: true, computer_use_access: true, curl_access: true }), false, false);
  assert.equal(draft.snapshot().needsCheck, true, 'a default sidecar check still needs a fresh check');
  draft.change('whiteboardSidecar', false);
  const plain = draft.snapshot();
  assert.equal(Object.isFrozen(plain), true);
  assert.equal(plain.needsCheck, false, 'whiteboardOnly alone keeps the plain fast path');
  assert.equal(plain.hiring, false);
  assert.equal(plain.curlAccess, false);
  assert.equal(draft.importBlocked(), false);

  draft.change('curlAccess', true);
  assert.equal(draft.importBlocked(), true, 'curlAccess blocks Claude import');
  assert.equal(draft.snapshot().curlAccess, true);
  assert.equal(draft.snapshot().needsCheck, true, 'curlAccess requires a fresh native check');
  draft.change('curlAccess', false);
  assert.equal(draft.importBlocked(), false);

  draft.change('extChat', ['plug-a']);
  const snap = draft.snapshot();
  assert.equal(Object.isFrozen(snap), true);
  assert.equal(Object.isFrozen(snap.extChat), true);
  assert.equal(snap.needsCheck, true);
  draft.change('extChat', ['plug-a', 'plug-b']);
  assert.deepEqual(snap.extChat, ['plug-a'], 'a snapshot keeps the submitted plugin list');
  assert.equal(draft.state.whiteboardSidecar, false);
  draft.change('whiteboardSidecar', true);
  assert.equal(draft.snapshot().needsCheck, true, 'sidecar requires a fresh native check');
  draft.change('whiteboardSidecar', false);
  draft.change('extChat', []);
  draft.change('dashboardControl', true);
  assert.equal(draft.snapshot().needsCheck, true, 'dashboard control requires a fresh check');
  draft.change('dashboardControl', false);
  draft.change('convHistory', true);
  assert.equal(draft.snapshot().needsCheck, true, 'conversation history requires a fresh check');
});

test('draft discovery fetches plugins, filters ids, aborts superseded reads, and destroy prevents callbacks', async () => {
  const requests: Array<{ url: string; init: RequestInit }> = [];
  const resolvers: Array<(value: Response) => void> = [];
  globalThis.fetch = ((url: string, init: RequestInit) => {
    // The slot read rides along with every discovery; its own test covers it.
    if (String(url) === '/api/http-auth/slots') return Promise.resolve(jsonResponse(200, { slots: [] }));
    requests.push({ url: String(url), init });
    return new Promise<Response>((resolve) => {
      resolvers.push(resolve);
      init.signal?.addEventListener('abort', () => resolve(jsonResponse(200, { plugins: [] })));
    });
  }) as typeof fetch;

  const draft = createDraft({ whiteboardOnly: true });
  const pending = draft.discover();
  assert.equal(requests.length, 1);
  assert.equal(requests[0]!.url, '/api/ext/chat/plugins');
  assert.equal(requests[0]!.init.credentials, 'same-origin');
  assert.equal(requests[0]!.init.cache, 'no-store');
  assert.ok(requests[0]!.init.signal);
  resolvers[0]!(jsonResponse(200, {
    plugins: [{ plugin_id: 'plug-a', display_name: 'A' }, { plugin_id: '  ' }, { display_name: 'no id' }, null],
  }));
  assert.equal(await pending, true);
  assert.deepEqual(draft.state.plugins, [{ plugin_id: 'plug-a', display_name: 'A' }]);

  const first = draft.discover();
  const firstSignal = requests[1]!.init.signal!;
  const second = draft.discover();
  assert.equal(firstSignal.aborted, true, 'a new discovery aborts the previous one');
  resolvers[2]!(jsonResponse(200, { plugins: [{ plugin_id: 'plug-b' }] }));
  assert.equal(await first, false);
  assert.equal(await second, true);
  assert.deepEqual(draft.state.plugins, [{ plugin_id: 'plug-b' }]);

  const beforeDestroy = draft.state.plugins;
  const late = draft.discover();
  const lateSignal = requests[3]!.init.signal!;
  draft.destroy();
  assert.equal(lateSignal.aborted, true);
  resolvers[3]!(jsonResponse(200, { plugins: [{ plugin_id: 'plug-c' }] }));
  assert.equal(await late, false);
  assert.equal(draft.state.plugins, beforeDestroy, 'destroyed discovery never mutates state');
});

test('draft validate enforces supported grants, plugin presence, and fresh metadata', () => {
  const draft = createDraft({ whiteboardOnly: true });
  const modern = harness({ approval_capabilities: {}, whiteboard_sidecar: true, dashboard_control: true, computer_use_access: true, curl_access: true });
  draft.update(modern, false, false);
  (draft.state as { plugins: unknown }).plugins = [{ plugin_id: 'plug-a' }];
  const base = { whiteboardOnly: true, whiteboardSidecar: false, userMessagePreRouter: false, dashboardControl: false, convHistory: false, computerUse: false, computerUseRemote: false, curlAccess: false, extChat: [], hiring: false };
  assert.equal(draft.validate(base, modern, [], '', undefined), '');
  assert.equal(draft.validate({ ...base, whiteboardSidecar: true }, modern, [], '', undefined), '');
  assert.equal(draft.validate({ ...base, whiteboardSidecar: true }, { ...modern, whiteboard_sidecar: false }, [], '', undefined), 'js.controls.changed');
  assert.equal(draft.validate({ ...base, whiteboardSidecar: true, whiteboardOnly: false }, modern, [], '', undefined), 'js.controls.changed');
  assert.equal(draft.validate({ ...base, dashboardControl: true }, { ...modern, dashboard_control: false }, [], '', undefined), 'js.controls.changed');
  assert.equal(draft.validate({ ...base, computerUse: true }, { ...modern, computer_use_access: false }, [], '', undefined), 'js.controls.changed');
  assert.equal(draft.validate({ ...base, curlAccess: true }, modern, [], '', undefined), '');
  assert.equal(draft.validate({ ...base, curlAccess: true }, { ...modern, curl_access: false }, [], '', undefined), 'js.controls.changed');
  assert.equal(draft.validate({ ...base, curlAccess: true }, { ...modern, curl_access: undefined }, [], '', undefined), 'js.controls.changed');
  assert.equal(draft.validate({ ...base, extChat: ['plug-a'] }, modern, [], '', undefined), '');
  assert.equal(draft.validate({ ...base, extChat: ['missing'] }, modern, [], '', undefined), 'js.controls.changed');

  // v0.55.0-style catalog: no approval_capabilities, no bundle metadata, no labels.
  const legacy = harness({});
  draft.update(legacy, false, false);
  assert.equal(draft.validate(base, legacy, [], 'Label', undefined), 'js.controls.label_unsupported');
  assert.equal(draft.validate(base, legacy, [], '', undefined), '', 'plain concrete launch stays valid');
  assert.equal(draft.validate(base, legacy, [{ name: 'legacy-tier', bundle: 'legacy-b' }], 'Label', { name: 'legacy-tier', bundle: 'legacy-b' }), '', 'offered bundle metadata authorizes label');
  assert.equal(draft.validate(base, legacy, [{ name: 'legacy-tier', bundle: 'legacy-b' }], '', { name: 'legacy-tier' }), '', 'legacy resolved concrete tier needs no provenance fields');
  assert.equal(draft.validate(base, legacy, [{ name: 'legacy-tier', bundle: 'legacy-b' }], '', { name: 'legacy-tier', bundle: 'other' }), 'js.controls.changed');
  assert.equal(draft.validate(base, legacy, [{ name: 'legacy-tier' }], 'Label', { name: 'legacy-tier' }), 'js.controls.label_unsupported', 'a concrete tier without bundle metadata does not authorize labels');

  // v0.55.5 added approval_capabilities and label/tier_bundle; true support flags also prove modern metadata.
  const modernEmpty = harness({ approval_capabilities: {} });
  draft.update(modernEmpty, false, false);
  assert.equal(draft.validate(base, modernEmpty, [], 'Label', undefined), '');
  for (const flag of [{ whiteboard_sidecar: true }, { computer_use_access: true }, { curl_access: true }]) {
    const flagged = harness(flag);
    assert.equal(draft.validate(base, flagged, [], 'Label', undefined), '', JSON.stringify(flag) + ' authorizes label');
    for (const falseFlag of [{ whiteboard_sidecar: false }, { computer_use_access: false }, { curl_access: false }]) {
      const old = harness(falseFlag);
      assert.equal(draft.validate(base, old, [], 'Label', undefined), 'js.controls.label_unsupported', JSON.stringify(falseFlag) + ' does not authorize label');
    }
  }

  // v0.55.9 added tier_bundle_tier: old catalogs reject it, new catalogs accept exact matches.
  const tiersNew = [{ name: 'review-small', bundle: 'review', tier_bundle_tier: 'small' }];
  const tiersOld = [{ name: 'review-small', bundle: 'review' }];
  const resolvedNew = { name: 'review-small', bundle: 'review', tier_bundle_tier: 'small' };
  assert.equal(draft.validate(base, modernEmpty, tiersNew, '', resolvedNew), '');
  assert.equal(draft.validate(base, modernEmpty, tiersNew, '', { ...resolvedNew, tier_bundle_tier: 'large' }), 'js.controls.changed');
  assert.equal(draft.validate(base, modernEmpty, tiersOld, '', resolvedNew), 'js.controls.changed');
  assert.equal(draft.validate(base, modernEmpty, undefined, '', resolvedNew), 'js.controls.changed');
});

test('support reports workflowModeSupported only for available leads advertising workflow_mode', () => {
  assert.equal(support(undefined).workflowModeSupported, false);
  assert.equal(support(null).workflowModeSupported, false);
  assert.equal(support({ lead: true, available: true }).workflowModeSupported, false);
  assert.equal(support({ lead: true, available: true, workflow_mode: false }).workflowModeSupported, false);
  assert.equal(support({ lead: false, available: true, workflow_mode: true }).workflowModeSupported, false);
  assert.equal(support({ lead: true, available: false, workflow_mode: true }).workflowModeSupported, false);
  assert.equal(support({ lead: true, available: true, workflow_mode: true }).workflowModeSupported, true);

  const draft = createDraft({ whiteboardOnly: true });
  assert.equal(draft.state.workflowModeSupported, false);
  draft.update(harness({ workflow_mode: true }), false, false);
  assert.equal(draft.state.workflowModeSupported, true);
  draft.update(harness({ workflow_mode: false }), false, false);
  assert.equal(draft.state.workflowModeSupported, false);
});

test('draft validate rejects explicit workflowMode when workflow_mode capability is absent or false', () => {
  const draft = createDraft({ whiteboardOnly: true });
  const base = { whiteboardOnly: true, whiteboardSidecar: false, userMessagePreRouter: false, dashboardControl: false, convHistory: false, computerUse: false, computerUseRemote: false, curlAccess: false, extChat: [], hiring: false };
  const capable = harness({ workflow_mode: true });
  const disabled = harness({ workflow_mode: false });
  const absent = harness({});

  assert.equal(draft.validate(base, capable, [], '', undefined, 'vanilla'), '');
  assert.equal(draft.validate(base, capable, [], '', undefined, 'wsflow'), '');
  assert.equal(draft.validate(base, disabled, [], '', undefined, 'vanilla'), 'js.controls.changed');
  assert.equal(draft.validate(base, absent, [], '', undefined, 'vanilla'), 'js.controls.changed');
  assert.equal(draft.validate(base, disabled, [], '', undefined, 'wsflow'), 'js.controls.changed');
  assert.equal(draft.validate(base, absent, [], '', undefined, 'wsflow'), 'js.controls.changed');
  assert.equal(draft.validate(base, absent, [], '', undefined, ''), '');
  assert.equal(draft.validate(base, absent, [], '', undefined), '');
});

const sidecarHarness = () => harness({ approval_capabilities: {}, whiteboard_sidecar: true });
const plainHarness = () => harness({ approval_capabilities: {} });

test('sidecar defaults ON for Whiteboard with known capability unless explicitly unchecked', () => {
  const cases: Array<[string, Record<string, unknown>, boolean, boolean]> = [
    ['unset', {}, true, false],
    ['legacy false without marker', { whiteboardSidecar: false }, true, false],
    ['saved true without marker', { whiteboardSidecar: true }, true, false],
    ['explicit uncheck', { whiteboardSidecar: false, whiteboardSidecarExplicit: true }, false, true],
    ['explicit check', { whiteboardSidecar: true, whiteboardSidecarExplicit: true }, true, true],
    ['non-boolean marker', { whiteboardSidecar: false, whiteboardSidecarExplicit: 'true' }, true, false],
    ['marker without a boolean choice', { whiteboardSidecarExplicit: true }, true, false],
    ['marker with a non-boolean choice', { whiteboardSidecar: 'false', whiteboardSidecarExplicit: true }, true, false],
  ];
  for (const [name, saved, checked, explicit] of cases) {
    const draft = createDraft({ whiteboardOnly: true, ...saved });
    assert.equal(draft.state.whiteboardSidecar, false, name + ': no default before capability is known');
    assert.equal(draft.update(sidecarHarness(), false, false), false, name + ': applying the default is no loss');
    assert.equal(draft.state.whiteboardSidecar, checked, name);
    assert.equal(draft.snapshot().whiteboardSidecarExplicit, explicit, name + ' marker');
    assert.equal(draft.snapshot().sidecarSupported, true, name);
  }

  const off = createDraft({ whiteboardOnly: false });
  off.update(sidecarHarness(), false, false);
  assert.equal(off.state.whiteboardSidecar, false, 'Whiteboard OFF keeps the sidecar off');
  const absent = createDraft({ whiteboardOnly: true });
  absent.update(plainHarness(), false, false);
  assert.equal(absent.state.whiteboardSidecar, false, 'absent capability keeps the sidecar off');
  assert.equal(absent.snapshot().sidecarSupported, false);
});

test('sidecar default is applied only once capability is known and survives reconnects', () => {
  const draft = createDraft({ whiteboardOnly: true });
  assert.equal(draft.update(undefined, false, false), false);
  assert.equal(draft.state.whiteboardSidecar, false, 'unknown support applies no default');
  assert.equal(draft.update(sidecarHarness(), true, false), false);
  assert.equal(draft.state.whiteboardSidecar, false, 'busy update applies no default');
  draft.update(sidecarHarness(), false, false);
  assert.equal(draft.state.whiteboardSidecar, true);
  assert.equal(draft.update(undefined, false, false), false, 'reconnect is no loss');
  assert.equal(draft.state.whiteboardSidecar, true, 'reconnect keeps the default check');
  assert.equal(draft.update(sidecarHarness(), false, false), false);
  assert.equal(draft.state.whiteboardSidecar, true);
  assert.equal(draft.snapshot().whiteboardSidecarExplicit, false, 'reconnect never makes the default explicit');

  draft.change('whiteboardSidecar', false);
  draft.update(undefined, false, false);
  draft.update(sidecarHarness(), false, false);
  assert.equal(draft.state.whiteboardSidecar, false, 'reconnect never re-checks an explicit uncheck');
});

test('default sidecar check is cleared silently while an explicit check reports its loss', () => {
  const first = createDraft({ whiteboardOnly: true });
  assert.equal(first.update(plainHarness(), false, false), false, 'first-known-unsupported is no loss');
  assert.equal(first.state.whiteboardSidecar, false);

  const restored = createDraft({ whiteboardOnly: true, whiteboardSidecar: true, whiteboardSidecarExplicit: true });
  assert.equal(restored.update(undefined, false, false), false, 'unknown support keeps the saved check pending');
  assert.equal(restored.update(plainHarness(), false, false), true, 'a saved explicit check reports its loss on the first confirmed answer');
  assert.equal(restored.state.whiteboardSidecar, false);
  assert.equal(restored.update(plainHarness(), false, false), false, 'the saved-check loss is reported once');
  assert.equal(restored.update(sidecarHarness(), false, false), false);
  assert.equal(restored.state.whiteboardSidecar, true, 'regained capability restores the explicit check');

  for (const [name, saved] of [
    ['saved true without marker', { whiteboardSidecar: true }],
    ['marker without a boolean choice', { whiteboardSidecarExplicit: true }],
  ] as const) {
    const quiet = createDraft({ whiteboardOnly: true, ...saved });
    assert.equal(quiet.update(plainHarness(), false, false), false, name + ' clears silently');
    assert.equal(quiet.state.whiteboardSidecar, false);
  }
  const savedOff = createDraft({ whiteboardOnly: false, whiteboardSidecar: true, whiteboardSidecarExplicit: true });
  assert.equal(savedOff.update(plainHarness(), false, false), false, 'a saved check with Whiteboard OFF is no loss');

  const supportedFirst = createDraft({ whiteboardOnly: true, whiteboardSidecar: true, whiteboardSidecarExplicit: true });
  assert.equal(supportedFirst.update(sidecarHarness(), false, false), false, 'a supported first answer applies the saved check');
  assert.equal(supportedFirst.state.whiteboardSidecar, true);
  assert.equal(supportedFirst.update(plainHarness(), false, false), true, 'a later harness switch reports the applied explicit check');

  const draft = createDraft({ whiteboardOnly: true });
  draft.update(sidecarHarness(), false, false);
  assert.equal(draft.state.whiteboardSidecar, true);
  assert.equal(draft.update(plainHarness(), false, false), false, 'harness switch clears the default silently');
  assert.equal(draft.state.whiteboardSidecar, false);
  assert.equal(draft.update(sidecarHarness(), false, false), false);
  assert.equal(draft.state.whiteboardSidecar, true, 'returning to a supporting harness re-applies the default');

  draft.change('whiteboardSidecar', false);
  draft.change('whiteboardSidecar', true);
  assert.equal(draft.update(plainHarness(), false, false), true, 'an explicit check reports a confirmed loss');
  assert.equal(draft.state.whiteboardSidecar, false);
  assert.equal(draft.update(plainHarness(), false, false), false, 'the loss is reported once');
});

test('whiteboardOnly off to on auto-checks the sidecar unless explicitly unchecked', () => {
  const draft = createDraft({ whiteboardOnly: false });
  draft.update(sidecarHarness(), false, false);
  assert.equal(draft.state.whiteboardSidecar, false);
  draft.change('whiteboardSidecar', true);
  assert.equal(draft.state.whiteboardSidecar, false, 'sidecar cannot be checked with Whiteboard OFF');
  draft.change('whiteboardSidecar', false);
  assert.equal(draft.snapshot().whiteboardSidecarExplicit, false, 'a toggle while ineligible sets no marker');
  draft.change('whiteboardOnly', true);
  assert.equal(draft.state.whiteboardSidecar, true, 'Whiteboard ON auto-checks the default');
  draft.change('whiteboardSidecar', false);
  assert.equal(draft.snapshot().whiteboardSidecarExplicit, true, 'an eligible toggle sets the marker');
  draft.change('whiteboardOnly', false);
  draft.change('whiteboardOnly', true);
  assert.equal(draft.state.whiteboardSidecar, false, 'an in-draft explicit uncheck is respected');

  const saved = createDraft({ whiteboardOnly: false, whiteboardSidecar: false, whiteboardSidecarExplicit: true });
  saved.update(sidecarHarness(), false, false);
  saved.change('whiteboardOnly', true);
  assert.equal(saved.state.whiteboardSidecar, false, 'a saved explicit uncheck is respected');

  const unknown = createDraft({ whiteboardOnly: false });
  unknown.update(undefined, false, false);
  unknown.change('whiteboardOnly', true);
  assert.equal(unknown.state.whiteboardSidecar, false, 'no auto-check before capability is known');
  unknown.update(sidecarHarness(), false, false);
  assert.equal(unknown.state.whiteboardSidecar, true);
});

test('Claude import ignores a default sidecar check and keeps refusing an explicit one', () => {
  const draft = createDraft({ whiteboardOnly: true });
  draft.update(sidecarHarness(), false, false);
  assert.equal(draft.state.whiteboardSidecar, true);
  assert.equal(draft.importBlocked(), false, 'default-derived sidecar does not block import');
  const snap = draft.snapshot();
  assert.equal(snap.needsCheck, true, 'a default sidecar launch still needs a fresh check');
  assert.equal(snap.whiteboardSidecarExplicit, false, 'import leaves the marker unset');
  draft.change('whiteboardSidecar', false);
  draft.change('whiteboardSidecar', true);
  assert.equal(draft.importBlocked(), true, 'an explicit sidecar check blocks import');

  const restored = createDraft({ whiteboardOnly: true, whiteboardSidecar: true, whiteboardSidecarExplicit: true });
  restored.update(sidecarHarness(), false, false);
  assert.equal(restored.importBlocked(), true, 'a saved explicit check blocks import');
});

test('preflight accepts a default sidecar the answer lost and settle drops it without a disabled save', () => {
  const draft = createDraft({ whiteboardOnly: true });
  draft.update(sidecarHarness(), false, false);
  const snap = draft.snapshot();
  const lost = plainHarness();
  assert.equal(draft.validate(snap, lost, [], '', undefined), '', 'a lost default is no refusal');
  const settled = settle(snap, lost);
  assert.equal(Object.isFrozen(settled), true);
  assert.equal(Object.isFrozen(settled.extChat), true);
  assert.equal(settled.whiteboardSidecar, false, 'settle drops the lost default');
  assert.equal(settled.sidecarSupported, false);
  assert.equal(snap.whiteboardSidecar, true, 'settle never mutates the launch snapshot');
  assert.deepEqual(sidecarSettings({ whiteboardSidecar: true }, settled), { whiteboardSidecar: true },
    'a dropped default carries the stored value instead of saving false');
  assert.deepEqual(sidecarSettings({}, settled), {}, 'a dropped default saves nothing');

  const kept = settle(snap, sidecarHarness());
  assert.equal(kept.whiteboardSidecar, true, 'a supported default stays checked');
  assert.equal(kept.sidecarSupported, true);
  assert.equal(draft.validate(kept, sidecarHarness(), [], '', undefined), '');

  draft.change('whiteboardSidecar', false);
  draft.change('whiteboardSidecar', true);
  const explicit = draft.snapshot();
  assert.equal(draft.validate(explicit, lost, [], '', undefined), 'js.controls.changed', 'an explicit sidecar loss refuses');
  assert.equal(settle(explicit, lost).whiteboardSidecar, true, 'settle never drops an explicit check');
  assert.equal(draft.validate({ ...snap, whiteboardOnly: false }, sidecarHarness(), [], '', undefined), 'js.controls.changed',
    'a sidecar without Whiteboard is always refused');
  assert.equal(settle({ ...snap, whiteboardOnly: false }, sidecarHarness()).whiteboardSidecar, false);
});

test('sidecarSettings writes only Whiteboard-ON supported launches and never overwrites an explicit choice', () => {
  const base = { whiteboardOnly: true, whiteboardSidecar: true, userMessagePreRouter: false, dashboardControl: false, convHistory: false, computerUse: false, computerUseRemote: false, curlAccess: false, extChat: [], hiring: false };
  const explicitOff = { whiteboardSidecar: false, whiteboardSidecarExplicit: true };
  const explicitOn = { whiteboardSidecar: true, whiteboardSidecarExplicit: true };

  assert.deepEqual(sidecarSettings(explicitOn, { ...base, whiteboardOnly: false, whiteboardSidecar: false, whiteboardSidecarExplicit: true, sidecarSupported: true }), explicitOn,
    'a Whiteboard-OFF launch carries the saved check and marker');
  assert.deepEqual(sidecarSettings(explicitOff, { ...base, whiteboardOnly: false, whiteboardSidecar: false, sidecarSupported: true }), explicitOff);
  assert.deepEqual(sidecarSettings(explicitOn, { ...base, whiteboardSidecar: false, whiteboardSidecarExplicit: true, sidecarSupported: false }), explicitOn,
    'an unsupported launch carries the saved choice');
  assert.deepEqual(sidecarSettings({ whiteboardSidecar: false }, { ...base, whiteboardSidecarExplicit: false, sidecarSupported: true }), { whiteboardSidecar: true },
    'a default launch replaces a legacy false without setting the marker');
  assert.deepEqual(sidecarSettings({}, { ...base, whiteboardSidecar: false, whiteboardSidecarExplicit: true, sidecarSupported: true }), explicitOff,
    'an explicit uncheck persists with its marker');
  assert.deepEqual(sidecarSettings(explicitOff, { ...base, whiteboardSidecarExplicit: false, sidecarSupported: true }), explicitOff,
    'a default-derived value never replaces a stored explicit choice');
  assert.deepEqual(sidecarSettings(null, { ...base, sidecarSupported: undefined }), {}, 'missing metadata never writes');
  assert.deepEqual(sidecarSettings({ whiteboardSidecar: 'yes' as unknown as boolean, whiteboardSidecarExplicit: 1 as unknown as boolean }, { ...base, whiteboardOnly: false }), {},
    'malformed stored fields are not carried');
  assert.deepEqual(sidecarSettings({ whiteboardSidecarExplicit: true }, { ...base, whiteboardSidecarExplicit: false, sidecarSupported: true }), { whiteboardSidecar: true },
    'a marker without a boolean choice never blocks the default write');
  assert.deepEqual(sidecarSettings({ whiteboardSidecarExplicit: true }, { ...base, whiteboardOnly: false, whiteboardSidecar: false, sidecarSupported: true }), {},
    'a marker without a boolean choice is not carried');
  assert.deepEqual(sidecarSettings({ whiteboardSidecar: true, whiteboardSidecarExplicit: 'true' as unknown as boolean }, { ...base, whiteboardOnly: false }), { whiteboardSidecar: true },
    'a forced-off launch carries a legacy value without inventing a marker');

  const draft = createDraft({ whiteboardOnly: true, ...explicitOn });
  draft.update(sidecarHarness(), false, false);
  draft.change('whiteboardOnly', false);
  assert.deepEqual(draft.sidecarSettings(explicitOn, draft.snapshot()), explicitOn, 'draft helper matches the export');
});

test('support reports workflowPreferSubagentSupported only for available leads advertising it', () => {
  assert.equal(support(undefined).workflowPreferSubagentSupported, false);
  assert.equal(support(null).workflowPreferSubagentSupported, false);
  assert.equal(support({ lead: true, available: true }).workflowPreferSubagentSupported, false);
  assert.equal(support({ lead: true, available: true, workflow_prefer_subagent: false }).workflowPreferSubagentSupported, false);
  assert.equal(support({ lead: false, available: true, workflow_prefer_subagent: true }).workflowPreferSubagentSupported, false);
  assert.equal(support({ lead: true, available: false, workflow_prefer_subagent: true }).workflowPreferSubagentSupported, false);
  assert.equal(support({ lead: true, available: true, workflow_prefer_subagent: true }).workflowPreferSubagentSupported, true);
  assert.equal(support({ lead: true, available: true, workflow_mode: true }).workflowPreferSubagentSupported, false, 'workflow_mode is a separate bit');
});

test('delegation toggle initializes from the workspace snapshot and emits only after a touch', () => {
  const draft = createDraft({ whiteboardOnly: true });
  assert.equal(draft.state.workflowPreferSubagentSupported, false);
  assert.equal(draft.state.workflowPreferSubagent, 'on', 'builtin on before the snapshot arrives');
  draft.setWorkflowPreferSubagentDefault('off');
  assert.equal(draft.state.workflowPreferSubagent, 'off');
  draft.toggleWorkflowPreferSubagent();
  assert.equal(draft.state.workflowPreferSubagent, 'off', 'toggle is refused before capability is known');
  assert.equal(draft.snapshot().workflowPreferSubagent, undefined);
  draft.setWorkflowPreferSubagentDefault(undefined);
  assert.equal(draft.state.workflowPreferSubagent, 'on', 'an absent snapshot field means builtin on');
  draft.setWorkflowPreferSubagentDefault('off');

  const h = harness({ workflow_prefer_subagent: true });
  draft.update(h, true, false);
  draft.toggleWorkflowPreferSubagent();
  assert.equal(draft.state.workflowPreferSubagent, 'off', 'busy draft refuses the toggle');
  assert.equal(draft.update(h, false, false), false);
  assert.equal(draft.state.workflowPreferSubagentSupported, true);
  const untouched = draft.snapshot();
  assert.equal(untouched.workflowPreferSubagent, undefined, 'untouched launches inherit the cascade');
  assert.equal(untouched.needsCheck, false);
  assert.equal(draft.importBlocked(), false);

  draft.toggleWorkflowPreferSubagent();
  assert.equal(draft.state.workflowPreferSubagent, 'on');
  assert.equal(draft.snapshot().workflowPreferSubagent, 'on');
  draft.toggleWorkflowPreferSubagent();
  assert.equal(draft.state.workflowPreferSubagent, 'off', 'toggled back to the workspace value');
  const pinned = draft.snapshot();
  assert.equal(pinned.workflowPreferSubagent, 'off', 'a toggle back is an explicit session pin');
  assert.equal(pinned.needsCheck, true, 'an explicit delegation needs a fresh check');
  assert.equal(draft.importBlocked(), true, 'an explicit delegation blocks Claude import');
  draft.setWorkflowPreferSubagentDefault('on');
  assert.equal(draft.state.workflowPreferSubagent, 'off', 'a late snapshot never overwrites a touch');
  assert.equal(draft.snapshot().workflowPreferSubagent, 'off');

  const next = createDraft({ whiteboardOnly: true });
  next.update(h, false, false);
  assert.equal(next.snapshot().workflowPreferSubagent, undefined, 'a new draft per open resets the touch');
  assert.equal(next.state.workflowPreferSubagent, 'on');
});

test('delegation touch survives reconnects and a confirmed capability loss is reported and reset', () => {
  const draft = createDraft({ whiteboardOnly: true });
  draft.setWorkflowPreferSubagentDefault('on');
  const h = harness({ workflow_prefer_subagent: true });
  draft.update(h, false, false);
  draft.toggleWorkflowPreferSubagent();
  assert.equal(draft.update(undefined, false, false), false, 'reconnect is no loss');
  assert.equal(draft.state.workflowPreferSubagentSupported, false);
  assert.equal(draft.snapshot().workflowPreferSubagent, 'off', 'reconnect keeps the explicit value');
  draft.toggleWorkflowPreferSubagent();
  assert.equal(draft.state.workflowPreferSubagent, 'off', 'reconnect disables the toggle');
  assert.equal(draft.update(h, false, false), false);
  assert.equal(draft.snapshot().workflowPreferSubagent, 'off');

  assert.equal(draft.update(harness({}), false, false), true, 'confirmed loss of an explicit delegation');
  assert.equal(draft.snapshot().workflowPreferSubagent, undefined, 'a lost delegation is never emitted');
  assert.equal(draft.state.workflowPreferSubagent, 'on', 'display returns to the workspace value');
  assert.equal(draft.importBlocked(), false);
  assert.equal(draft.update(harness({}), false, false), false, 'the loss is reported once');
  assert.equal(draft.update(h, false, false), false);
  assert.equal(draft.snapshot().workflowPreferSubagent, undefined, 'regained capability needs a new touch');

  const quiet = createDraft({ whiteboardOnly: true });
  assert.equal(quiet.update(harness({}), false, false), false, 'untouched delegation never reports a loss');
});

test('draft validate refuses an explicit delegation without capability, separately from workflowMode', () => {
  const draft = createDraft({ whiteboardOnly: true });
  const base = { whiteboardOnly: true, whiteboardSidecar: false, userMessagePreRouter: false, dashboardControl: false, convHistory: false, computerUse: false, computerUseRemote: false, curlAccess: false, extChat: [], hiring: false };
  const capable = harness({ workflow_prefer_subagent: true });
  for (const value of ['on', 'off'] as const) {
    assert.equal(draft.validate({ ...base, workflowPreferSubagent: value }, capable, [], '', undefined), '');
    assert.equal(draft.validate({ ...base, workflowPreferSubagent: value }, harness({ workflow_prefer_subagent: false }), [], '', undefined), 'js.controls.changed');
    assert.equal(draft.validate({ ...base, workflowPreferSubagent: value }, harness({}), [], '', undefined), 'js.controls.changed');
    assert.equal(draft.validate({ ...base, workflowPreferSubagent: value }, harness({ workflow_mode: true }), [], '', undefined, 'vanilla'), 'js.controls.changed',
      'workflow_mode support never authorizes delegation');
  }
  assert.equal(draft.validate({ ...base, workflowPreferSubagent: 'direct' as unknown as 'on' }, capable, [], '', undefined), 'js.controls.changed');
  assert.equal(draft.validate(base, harness({}), [], '', undefined), '', 'untouched delegation needs no capability');
  assert.equal(draft.validate({ ...base, workflowPreferSubagent: 'on' }, capable, [], '', undefined, 'vanilla'), 'js.controls.changed',
    'workflowMode still needs its own capability');

  draft.update(capable, false, false);
  draft.toggleWorkflowPreferSubagent();
  const snap = draft.snapshot();
  assert.equal(draft.validate(snap, capable, [], '', undefined), '', 'validate accepts the draft snapshot');
  assert.equal(draft.validate(snap, harness({}), [], '', undefined), 'js.controls.changed', 'preflight loss refuses');
});
const REMOTE = [
  { name: 'wsl-build', host: 'pc.lan', os: 'windows' },
  { name: 'mac-mini', host: 'mini.lan' },
];

function remoteHarness(profiles: unknown = REMOTE, over: Record<string, unknown> = {}) {
  return harness({ computer_use_access: true, computer_use_remote_access: true, computer_use_remote_profiles: profiles, ...over });
}

test('support exposes remote control only for a daemon advertising computer_use_remote_access === true', () => {
  assert.equal(support(harness({ computer_use_access: true })).computerRemoteSupported, false, 'old daemon: field absent');
  assert.deepEqual(support(harness({ computer_use_access: true })).computerRemoteProfiles, []);
  assert.equal(support(harness({ computer_use_remote_access: false, computer_use_remote_profiles: REMOTE })).computerRemoteSupported, false);
  assert.deepEqual(support(harness({ computer_use_remote_access: false, computer_use_remote_profiles: REMOTE })).computerRemoteProfiles, []);
  assert.equal(support({ lead: true, available: false, computer_use_remote_access: true }).computerRemoteSupported, false, 'unavailable lead');
  // omitempty: a supporting daemon with no configured profile omits the list.
  const empty = support(harness({ computer_use_remote_access: true }));
  assert.equal(empty.computerRemoteSupported, true);
  assert.deepEqual(empty.computerRemoteProfiles, []);
  // Sanitized: first name wins, blank names dropped, os optional, extras dropped.
  const raw = [...REMOTE, { name: 'wsl-build', host: 'dupe' }, { name: '  ', host: 'blank' }, { host: 'nameless' }, 'junk',
    { name: 'pi', host: ' pi.lan ', os: '', user: 'secret' }];
  assert.deepEqual(support(remoteHarness(raw)).computerRemoteProfiles, [...REMOTE, { name: 'pi', host: 'pi.lan' }]);
});

test('draft remote control needs an offered profile, picks never grant, and the snapshot carries the pair', () => {
  const draft = createDraft({ whiteboardOnly: false });
  draft.change('computerUseRemote', true);
  assert.equal(draft.state.computerUseRemote, false, 'unknown support refuses the remote grant');
  draft.update(remoteHarness(), false, false);
  assert.equal(draft.state.computerRemoteSupported, true);
  assert.equal(draft.state.computerRemoteProfile, '', 'two profiles: nothing is preselected');
  draft.change('computerUseRemote', true);
  assert.equal(draft.state.computerUseRemote, false, 'no profile chosen refuses the grant');

  draft.pickProfile('not-offered');
  assert.equal(draft.state.computerRemoteProfile, '');
  draft.pickProfile('mac-mini');
  assert.equal(draft.state.computerRemoteProfile, 'mac-mini');
  assert.equal(draft.state.computerUseRemote, false, 'a pick never grants');
  let snap = draft.snapshot();
  assert.equal(snap.computerUseRemote, false);
  assert.equal(snap.computerUseRemoteProfile, undefined, 'off never carries a profile');
  assert.equal(draft.importBlocked(), false);

  draft.change('computerUseRemote', true);
  assert.equal(draft.state.computerUseRemote, true);
  assert.equal(draft.state.computerUse, false, 'the remote grant leaves the local bit alone');
  snap = draft.snapshot();
  assert.equal(snap.computerUseRemote, true);
  assert.equal(snap.computerUseRemoteProfile, 'mac-mini');
  assert.equal(snap.needsCheck, true, 'remote control requires a fresh native check');
  assert.equal(draft.importBlocked(), true, 'remote control blocks Claude import');

  draft.pickProfile('wsl-build');
  assert.equal(draft.snapshot().computerUseRemoteProfile, 'wsl-build', 'a draft rebinds locally');
  const busy = createDraft({ whiteboardOnly: false });
  busy.update(remoteHarness(), true, false);
  busy.pickProfile('mac-mini');
  assert.equal(busy.state.computerRemoteProfile, '', 'busy draft ignores picks');
});

test('draft preselects a sole profile and never switches when the chosen one vanishes', () => {
  const sole = createDraft({ whiteboardOnly: false });
  sole.update(remoteHarness([REMOTE[0]]), false, false);
  assert.equal(sole.state.computerRemoteProfile, 'wsl-build', 'a sole offered profile is preselected');
  assert.equal(sole.state.computerUseRemote, false, 'preselecting never grants');

  const draft = createDraft({ whiteboardOnly: false });
  draft.update(remoteHarness(), false, false);
  draft.pickProfile('mac-mini');
  draft.change('computerUseRemote', true);
  assert.equal(draft.update(undefined, false, false), false, 'unknown support keeps the grant');
  assert.equal(draft.state.computerUseRemote, true);
  assert.equal(draft.state.computerRemoteProfile, 'mac-mini');

  // The bound profile leaves the config while another remains.
  assert.equal(draft.update(remoteHarness([REMOTE[0]]), false, false), true, 'a vanished bound profile is a reported loss');
  assert.equal(draft.state.computerUseRemote, false);
  assert.equal(draft.state.computerRemoteProfile, '', 'the choice is cleared, never moved to the remaining profile');
  assert.equal(draft.snapshot().computerUseRemoteProfile, undefined);
  // A later quiet update may preselect the sole profile, but never grants.
  draft.update(remoteHarness([REMOTE[0]]), false, false);
  assert.equal(draft.state.computerRemoteProfile, 'wsl-build');
  assert.equal(draft.state.computerUseRemote, false);

  // Support withdrawn entirely.
  draft.change('computerUseRemote', true);
  assert.equal(draft.update(harness({ computer_use_access: true }), false, false), true);
  assert.equal(draft.state.computerUseRemote, false);
  assert.equal(draft.state.computerRemoteProfile, '');
  draft.change('computerUseRemote', true);
  assert.equal(draft.state.computerUseRemote, false, 'old daemon refuses the grant');
  assert.equal(draft.snapshot().computerUseRemote, false);
});

test('draft validate requires the remote pair against a fresh catalog', () => {
  const draft = createDraft({ whiteboardOnly: false });
  const modern = remoteHarness(REMOTE, { approval_capabilities: {} });
  draft.update(modern, false, false);
  const base = {
    whiteboardOnly: false, whiteboardSidecar: false, userMessagePreRouter: false, dashboardControl: false, convHistory: false,
    computerUse: false, computerUseRemote: false, curlAccess: false, extChat: [], hiring: false,
  };
  assert.equal(draft.validate(base, modern, [], '', undefined), '');
  assert.equal(draft.validate({ ...base, computerUseRemote: true, computerUseRemoteProfile: 'mac-mini' }, modern, [], '', undefined), '');
  assert.equal(draft.validate({ ...base, computerUseRemote: true }, modern, [], '', undefined), 'js.controls.changed', 'bit without profile');
  assert.equal(draft.validate({ ...base, computerUseRemoteProfile: 'mac-mini' }, modern, [], '', undefined), 'js.controls.changed', 'profile without bit');
  assert.equal(draft.validate({ ...base, computerUseRemote: true, computerUseRemoteProfile: 'gone' }, modern, [], '', undefined), 'js.controls.changed');
  assert.equal(draft.validate({ ...base, computerUseRemote: true, computerUseRemoteProfile: 'mac-mini' },
    remoteHarness([REMOTE[0]]), [], '', undefined), 'js.controls.changed', 'profile vanished before launch');
  assert.equal(draft.validate({ ...base, computerUseRemote: true, computerUseRemoteProfile: 'mac-mini' },
    harness({ computer_use_access: true }), [], '', undefined), 'js.controls.changed', 'support withdrawn before launch');
  // computer_use_remote_access === true also proves modern label metadata.
  assert.equal(draft.validate(base, harness({ computer_use_remote_access: true }), [], 'Label', undefined), '');
  assert.equal(draft.validate(base, harness({ computer_use_remote_access: false }), [], 'Label', undefined), 'js.controls.label_unsupported');
});

const draftSlots = [
  { id: 'or', slot: 'default', target_url: 'https://openrouter.ai/api', visibility: 'default-shared', auth_method: 'bearer' },
  { id: 'gh:ci', slot: 'ci', target_url: 'https://api.github.com/', visibility: 'explicit-grant', auth_method: 'bearer', secret: 'never-kept' },
];

function slotFetch(answers: Array<() => Promise<Response>>) {
  const urls: string[] = [];
  globalThis.fetch = ((url: string) => {
    urls.push(String(url));
    if (String(url) === '/api/ext/chat/plugins') return Promise.resolve(jsonResponse(200, { plugins: [] }));
    const next = answers.shift();
    return next ? next() : Promise.resolve(jsonResponse(404, {}));
  }) as typeof fetch;
  return urls;
}

test('draft curl slot grants follow one fresh slot read, curl access, and support', async () => {
  const urls = slotFetch([() => Promise.resolve(jsonResponse(200, { slots: draftSlots }))]);
  const draft = createDraft({ whiteboardOnly: false });
  assert.deepEqual(draft.state.curlSlotGrants, [], 'a draft never seeds slot grants');
  assert.equal(draft.state.curlSlotsStatus, 'idle');
  const pending = draft.discover();
  assert.equal(draft.state.curlSlotsStatus, 'loading');
  assert.equal(await pending, true);
  assert.ok(urls.includes('/api/http-auth/slots'));
  assert.equal(draft.state.curlSlotsStatus, 'ready');
  assert.deepEqual((draft.state.curlSlots ?? []).map(x => x.id), ['or', 'gh:ci']);
  assert.equal('secret' in (draft.state.curlSlots?.[1] ?? {}), false, 'secret-like fields are never retained');

  const modern = harness({ approval_capabilities: {}, curl_access: true });
  draft.update(modern, false, false);
  draft.change('curlSlotGrants', ['gh:ci']);
  assert.deepEqual(draft.state.curlSlotGrants, [], 'no grant without curl access');
  draft.change('curlAccess', true);
  draft.change('curlSlotGrants', ['or']);
  draft.change('curlSlotGrants', ['missing']);
  assert.deepEqual(draft.state.curlSlotGrants, [], 'default-shared and unlisted slots are refused');
  draft.change('curlSlotGrants', ['gh:ci', 'gh:ci']);
  assert.deepEqual(draft.state.curlSlotGrants, ['gh:ci']);
  assert.deepEqual([...draft.snapshot().curlSlotGrants], ['gh:ci']);
  assert.ok(Object.isFrozen(draft.snapshot().curlSlotGrants));

  const base = { whiteboardOnly: false, whiteboardSidecar: false, userMessagePreRouter: false, dashboardControl: false, convHistory: false, computerUse: false, computerUseRemote: false, curlAccess: true, extChat: [], hiring: false };
  assert.equal(draft.validate({ ...base, curlSlotGrants: ['gh:ci'] }, modern, [], '', undefined), '');
  assert.equal(draft.validate({ ...base, curlSlotGrants: ['or'] }, modern, [], '', undefined), 'js.controls.changed');
  assert.equal(draft.validate({ ...base, curlSlotGrants: ['gone'] }, modern, [], '', undefined), 'js.controls.changed');
  assert.equal(draft.validate({ ...base, curlAccess: false, curlSlotGrants: ['gh:ci'] }, modern, [], '', undefined), 'js.controls.changed');

  draft.change('curlAccess', false);
  assert.deepEqual([...draft.snapshot().curlSlotGrants], [], 'a snapshot without curl access carries no grants');
  draft.change('curlAccess', true);
  draft.change('curlSlotGrants', ['gh:ci']);
  draft.update(harness({ approval_capabilities: {}, curl_access: false }), false, false);
  assert.equal(draft.state.curlAccess, false);
  assert.deepEqual(draft.state.curlSlotGrants, [], 'confirmed curl support loss clears grants');
  draft.destroy();
});

test('draft curl slot read failure offers nothing and refuses launch grants', async () => {
  slotFetch([
    () => Promise.resolve(jsonResponse(200, { slots: draftSlots })),
    () => Promise.resolve(jsonResponse(500, {})),
  ]);
  const draft = createDraft({ whiteboardOnly: false });
  const modern = harness({ approval_capabilities: {}, curl_access: true });
  draft.update(modern, false, false);
  await draft.discover();
  draft.change('curlAccess', true);
  draft.change('curlSlotGrants', ['gh:ci']);
  assert.deepEqual(draft.state.curlSlotGrants, ['gh:ci']);
  await draft.discover();
  assert.equal(draft.state.curlSlotsStatus, 'error');
  assert.deepEqual(draft.state.curlSlots, []);
  const base = { whiteboardOnly: false, whiteboardSidecar: false, userMessagePreRouter: false, dashboardControl: false, convHistory: false, computerUse: false, computerUseRemote: false, curlAccess: true, extChat: [], hiring: false };
  assert.equal(draft.validate({ ...base, curlSlotGrants: ['gh:ci'] }, modern, [], '', undefined), 'js.controls.changed', 'a failed re-read cannot authorize a grant');
  assert.equal(draft.validate({ ...base, curlSlotGrants: [] }, modern, [], '', undefined), '');
  draft.change('curlSlotGrants', []);
  assert.deepEqual(draft.state.curlSlotGrants, [], 'revoking stays allowed while the list is unavailable');
  draft.destroy();
});

test('draft curl slot reads abort superseded answers and destroy drops late ones', async () => {
  const resolvers: Array<(r: Response) => void> = [];
  slotFetch([
    () => new Promise<Response>(resolve => { resolvers.push(resolve); }),
    () => Promise.resolve(jsonResponse(200, { slots: draftSlots.slice(0, 1) })),
    () => new Promise<Response>(resolve => { resolvers.push(resolve); }),
  ]);
  const draft = createDraft({ whiteboardOnly: false });
  const first = draft.discover();
  const second = draft.discover();
  assert.equal(await second, true);
  resolvers[0]!(jsonResponse(200, { slots: draftSlots }));
  assert.equal(await first, false, 'the superseded read reports no answer');
  assert.deepEqual((draft.state.curlSlots ?? []).map(x => x.id), ['or'], 'the latest read wins');
  const third = draft.discover();
  draft.destroy();
  resolvers[1]!(jsonResponse(200, { slots: draftSlots }));
  assert.equal(await third, false);
  assert.deepEqual((draft.state.curlSlots ?? []).map(x => x.id), ['or'], 'a late answer after destroy is ignored');
});
