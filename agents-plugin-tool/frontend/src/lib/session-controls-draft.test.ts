import assert from 'node:assert/strict';
import test, { afterEach } from 'node:test';
import { createDraft, support } from './session-controls-draft.ts';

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
  assert.equal(draft.state.whiteboardSidecar, true);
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
  draft.change('whiteboardOnly', false);
  assert.equal(draft.state.whiteboardSidecar, false, 'turning whiteboardOnly off clears sidecar');
  draft.change('whiteboardOnly', true);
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
  const base = { whiteboardOnly: true, whiteboardSidecar: false, userMessagePreRouter: false, dashboardControl: false, convHistory: false, computerUse: false, curlAccess: false, extChat: [], hiring: false };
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
  const base = { whiteboardOnly: true, whiteboardSidecar: false, userMessagePreRouter: false, dashboardControl: false, convHistory: false, computerUse: false, curlAccess: false, extChat: [], hiring: false };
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
