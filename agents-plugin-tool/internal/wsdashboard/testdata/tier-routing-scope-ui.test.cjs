'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const { enTable, koTable, mountEditor, selectNode, tick } = require('./tier-routing-ui-harness.cjs');

test('transfer refresh at project scope rereads both global and targeted project scopes', async () => {
  const f = await mountEditor({
    scope: 'project',
    selection: { scope: 'project', target: 'ws-alpha', context: { worktree: 'wt-alpha' } },
    storedGlobal: { nodes: { review: { '*': 'codex.*' } } }
  });
  const baseline = f.scopeRequests.length;
  const urlBase = f.requestUrls.length;
  assert.equal(await f.card.wsRefreshAfterTransfer(), false);
  assert.deepEqual(f.scopeRequests.slice(baseline).sort(), ['global', 'project']);
  const projReq = f.requestUrls.slice(urlBase).find(u => u.includes('scope=project'));
  assert.ok(projReq && projReq.includes('target=ws-alpha'), 'project refresh carries workspace target');
});

test('page-scope unity: no per-card scope bar, header displays workspace/machine + save path, global sends context.worktree without target', async () => {
  const g = await mountEditor({
    scope: 'global',
    workspaceName: 'Alpha',
    globalContextWorktree: 'wt-alpha',
    projectOverride: true,
    viewPath: '/home/.config/ws/config.json'
  });
  assert.equal(g.card.querySelector('.scope-box'), null, 'per-card scope bar is removed');
  assert.deepEqual(g.scopeRequests, ['global'], 'global scope fetches global only');
  const gUrl = new URL('http://localhost' + g.requestUrls[0]);
  assert.equal(gUrl.searchParams.get('scope'), 'global');
  assert.equal(gUrl.searchParams.get('worktree'), 'wt-alpha', 'global sends active workspace worktree as context');
  assert.equal(gUrl.searchParams.get('target'), null, 'global never sends target');
  assert.match(g.card.querySelector('.tr-scope-ident').textContent, /Global \(machine\)/);
  assert.equal(g.card.querySelector('[data-tier-save-path]').textContent, '/home/.config/ws/config.json');
  assert.match(g.card.querySelector('[data-tier-shadowed="1"]').textContent, /Alpha overrides this graph/);

  const p = await mountEditor({
    scope: 'project',
    selection: { scope: 'project', target: 'ws-beta', context: { worktree: 'wt-beta' } },
    workspaceName: 'Beta',
    viewPath: '/cache/ws/projects/ws-beta/config.json'
  });
  assert.equal(p.card.querySelector('.scope-box'), null, 'per-card scope bar is removed on project');
  assert.deepEqual(p.scopeRequests.slice().sort(), ['global', 'project']);
  const pReq = new URL('http://localhost' + p.requestUrls.find(u => u.includes('scope=project')));
  const pGlobalReq = new URL('http://localhost' + p.requestUrls.find(u => u.includes('scope=global')));
  assert.equal(pReq.searchParams.get('target'), 'ws-beta');
  assert.equal(pReq.searchParams.get('worktree'), 'wt-beta');
  assert.equal(pGlobalReq.searchParams.get('target'), null);
  assert.match(p.card.querySelector('.tr-scope-ident').textContent, /Project.*Beta/);
  assert.equal(p.card.querySelector('[data-tier-save-path]').textContent, '/cache/ws/projects/ws-beta/config.json');

  selectNode(p.card, 'review');
  const sel = p.card.querySelector('[data-tier-inspector] .prow select');
  sel.value = 'harness:codex';
  sel.dispatchEvent({ type: 'change', bubbles: true });
  await tick();
  assert.equal(p.previews.at(-1).scope, 'project');
  assert.equal(p.previews.at(-1).target, 'ws-beta');
  assert.equal(p.previews.at(-1).context.worktree, 'wt-beta');
});

for (const unsupportedScope of ['repo', 'session']) {
  test(`${unsupportedScope} scope renders read-only unsupported banner with Global/Project links and zero tier-routing requests`, async () => {
    const opened = [];
    const res = await mountEditor({
      scope: unsupportedScope,
      editable: false,
      workspaceName: 'Alpha',
      canOpenScope: s => s === 'global' || s === 'project',
      openScope: s => { opened.push(s); return true; },
      scopeHref: s => (s === 'global' ? '/settings?scope=global&section=tier_routing' : '/settings?scope=project&target=ws-1&section=tier_routing')
    });
    assert.deepEqual(res.requestUrls, [], 'unsupported scope issues zero tier-routing API requests');
    const banner = res.card.querySelector(`[data-tier-unsupported="${unsupportedScope}"]`);
    assert.ok(banner, 'unsupported banner renders');
    assert.equal(res.card.querySelector('.tr-head-acts').hidden, true);
    assert.equal(res.card.querySelector('.legend-bar').hidden, true);
    assert.equal(res.card.querySelector('.dock').hidden, true);
    const globalLink = banner.querySelector('[data-tier-open-scope="global"]');
    const projectLink = banner.querySelector('[data-tier-open-scope="project"]');
    assert.ok(globalLink && globalLink.href.includes('scope=global'));
    assert.ok(projectLink && projectLink.href.includes('scope=project&target=ws-1'));
    globalLink.click();
    projectLink.click();
    assert.deepEqual(opened, ['global', 'project']);
  });
}


test('single slim header carries accessible precedence, path and attention-only status', async () => {
  for (const [scope, extra, attention] of [
    ['global', {}, null],
    ['project', {}, null],
    ['project', {storedProject: {nodes: {review: {'*': 'codex.*'}}}}, 'override'],
    ['global', {projectOverride: true}, 'shadowed']
  ]) {
    const {card} = await mountEditor({scope, ...extra});
    assert.equal(card.querySelectorAll('.tr-slim-head').length, 1);
    const ident = card.querySelector('.tr-scope-ident');
    assert.equal(ident.tabIndex, 0);
    assert.equal(ident.title, enTable['js.settings.tier_routing.prec.hint']);
    assert.ok(ident.querySelector('.tr-prec-i'));
    const path = card.querySelector('[data-tier-save-path]');
    assert.ok(path && path.title === path.textContent);
    assert.ok(card.querySelector('.skey'));
    const badge = card.querySelector('[data-tier-attention]');
    assert.equal(badge?.dataset.tierAttention || null, attention);
    for (const old of ['.scope-bar', '.tool-bar', '.prec', '.scope-badge.glob', '.scope-badge.inh', '.status.ok']) {
      assert.equal(card.querySelector(old), null, old);
    }
  }
  const invalid = await mountEditor({viewError: 'broken route'});
  assert.match(invalid.card.querySelector('.status.bad').textContent, /broken route/);
});


const pin = 'ws-pin-aaaaaaaa';
const opus = {harness: 'claude', model: 'opus', effort: 'high'};
const pinName = /^ws-pin-[a-z0-9]{8}$/;
const control = (f, key) => f.card.querySelector('[data-tier-inspector] [data-insp-ctl="' + key + '"]');
const draft = (f, scope = 'project') => JSON.parse(JSON.stringify(f.state.scopes[scope].cur));
const change = async (field, value) => {
  assert.equal(field.disabled, false);
  field.value = value;
  field.dispatchEvent({type: 'input', bubbles: true});
  field.dispatchEvent({type: 'change', bubbles: true});
  await tick();
};

test('inheriting Project authors a concrete default by copying only Global routes, then saves and resets with Undo', async () => {
  const global = {nodes: {review: {'*': 'codex.*'}, explore: {'*': pin}}, bundles: {[pin]: opus, named: opus}};
  const f = await mountEditor({scope: 'project', storedGlobal: global, canOpenScope: s => s === 'global'});
  assert.equal(f.state.view.inherits, true);
  selectNode(f.card, 'review');
  const concrete = control(f, '*:mode-concrete');
  assert.equal(concrete.disabled, false);
  assert.equal(concrete.getAttribute('aria-describedby'), null);
  assert.equal(f.card.querySelector('.tr-cx-scope'), null);
  assert.equal(control(f, 'scope:global'), null);
  concrete.click();
  await change(control(f, '*:harness'), 'codex');
  assert.equal(f.previews.length, 0, 'incomplete input does not fork');
  await change(control(f, '*:model'), 'gpt-5.6-luna');
  const local = draft(f).nodes.review['*'];
  assert.match(local, pinName);
  assert.notEqual(local, pin);
  const project = {
    nodes: {review: {'*': local}, explore: {'*': pin}},
    bundles: {[local]: {harness: 'codex', model: 'gpt-5.6-luna'}}
  };
  assert.deepEqual(draft(f), project);
  assert.deepEqual(f.previews.at(-1).value, project);
  assert.equal(f.previews.at(-1).scope, 'project');
  f.card.querySelector('.tr-save').click();
  await tick();
  assert.equal(f.saves.length, 1);
  assert.equal(f.saves[0].scope, 'project');
  assert.equal(f.saves[0].target, 'ws-1');
  assert.deepEqual(f.saves[0].value, project);
  assert.deepEqual(f.savePaths, ['/api/config/set']);
  assert.equal(f.state.view.bundles.find(b => b.name === local).legacy_project, false);
  assert.equal(f.card.querySelector('[data-bundle-matrix="legacy"]'), null);
  assert.equal(f.card.querySelector('.tr-cx-saved'), null);

  f.card.querySelector('[data-tier-reset="project"]').click();
  await tick();
  assert.equal(draft(f), null);
  assert.equal(f.state.view.inherits, true);
  assert.equal(f.state.view.bundles.some(b => b.name === local), false);
  f.card.querySelector('.tr-undo').click();
  await tick();
  assert.deepEqual(draft(f), project);
  assert.deepEqual(draft(f, 'global'), global);
  assert.equal(f.saves.length, 1);
});

test('overridden Project detaches an inherited pin and can leave concrete sizes and default independently', async () => {
  const global = {bundles: {[pin]: opus}};
  const f = await mountEditor({
    scope: 'project', storedGlobal: global,
    storedProject: {nodes: {review: {'*': pin, small: pin, large: pin}, explore: {'*': 'codex.*'}}}
  });
  selectNode(f.card, 'review');
  for (const selector of ['*', 'small', 'large']) {
    assert.equal(control(f, selector + ':mode-concrete').disabled, false);
    assert.equal(control(f, selector + ':model').value, 'opus');
  }
  assert.match(f.card.querySelector('.tr-cx-shared').textContent, /^3 pointers/);
  assert.doesNotMatch(f.card.querySelector('[data-tier-inspector]').textContent, /ws-pin-/);
  assert.equal(f.previews.length, 0);
  control(f, 'small:mode-follow').click();
  await tick();
  assert.equal(draft(f).nodes.review.small, undefined);
  control(f, 'large:mode-tier').click();
  await tick();
  assert.equal(f.card.querySelector('.tr-cx-shared, .tr-cx-saved'), null, 'a sole inherited pin still forks');
  await change(control(f, '*:effort'), 'low');
  const local = draft(f).nodes.review['*'];
  assert.match(local, pinName);
  assert.notEqual(local, pin);
  assert.deepEqual(draft(f).bundles, {[local]: {...opus, effort: 'low'}});
  assert.deepEqual(draft(f, 'global'), global);
  control(f, '*:mode-tier').click();
  await tick();
  assert.deepEqual(draft(f), {nodes: {explore: {'*': 'codex.*'}}}, 'unreferenced draft pin is removed');
  await change(control(f, '*:target'), 'harness:codex');
  assert.deepEqual(draft(f), {nodes: {review: {'*': 'codex.*'}, explore: {'*': 'codex.*'}}});
  assert.ok(f.previews.every(p => p.scope === 'project'));
});

test('Project edits its saved pin in place, hides both scopes’ pins and keeps legacy entries when pruning', async () => {
  const inherited = 'ws-pin-global';
  const legacy = {named: opus, 'ws-pin-multi': {slots: {small: opus}}};
  const f = await mountEditor({
    scope: 'project', storedGlobal: {bundles: {[inherited]: opus}},
    storedProject: {nodes: {review: {'*': pin, small: 'codex.*'}}, bundles: {[pin]: opus, ...legacy}}
  });
  selectNode(f.card, 'review');
  assert.equal(f.card.querySelector('.tr-cx-saved, .tr-cx-shared'), null);
  const options = control(f, 'small:target').options.map(o => o.value);
  assert.ok(options.includes('bundle:named'));
  for (const name of [pin, inherited]) {
    assert.equal(options.includes('bundle:' + name), false);
    assert.equal(f.card.querySelector('[data-bundle="' + name + '"]'), null);
    assert.ok(f.card.querySelectorAll('.bsel').every(s => !s.options.some(o => o.value === name)));
  }
  const matrix = f.card.querySelector('[data-bundle-matrix="legacy"]');
  assert.deepEqual(matrix.querySelectorAll('[data-bundle-row]').map(row => row.dataset.bundleRow).sort(), Object.keys(legacy));
  await change(control(f, '*:effort'), 'low');
  assert.deepEqual(draft(f).bundles, {[pin]: {...opus, effort: 'low'}, ...legacy});
  assert.equal(draft(f).nodes.review['*'], pin);
  control(f, '*:mode-tier').click();
  await tick();
  assert.deepEqual(draft(f).bundles, legacy);
  assert.deepEqual(f.previews.at(-1).value.bundles, legacy);
});

test('a bare reference shares a Project pin, keeps its original slot and releases it on clear', async () => {
  const f = await mountEditor({scope: 'project', storedProject: {
    nodes: {review: {'*': pin}}, bare: {large: pin}, bundles: {[pin]: opus}
  }});
  selectNode(f.card, 'review');
  assert.match(f.card.querySelector('.tr-cx-shared').textContent, /^2 pointers/);
  const bundle = f.state.view.bundles.find(b => b.name === pin);
  assert.deepEqual(bundle.references.map(r => [r.scope, r.node, r.selector]), [['project', 'review', '*'], ['project', '', 'large']]);
  await change(control(f, '*:effort'), 'low');
  const local = draft(f).nodes.review['*'];
  assert.match(local, pinName);
  assert.notEqual(local, pin);
  assert.deepEqual(draft(f).bundles, {[pin]: opus, [local]: {...opus, effort: 'low'}});
  assert.equal(f.card.querySelector('[data-bare="large"] .bsel').value, pin);
  assert.equal(f.state.view.bare.find(b => b.size === 'large').pin.model, 'opus');
  f.card.querySelector('[data-bare="large"] .x').click();
  await tick();
  assert.deepEqual(draft(f).bundles, {[local]: {...opus, effort: 'low'}});
  assert.equal(draft(f).bare, undefined);
});

test('after Project import into Global a sole Project reference detaches and prunes the old name', async () => {
  const project = {nodes: {review: {'*': pin}}, bundles: {[pin]: opus}};
  const global = structuredClone(project);
  const f = await mountEditor({scope: 'project', storedGlobal: global, storedProject: project});
  const local = f.state.view.bundles.find(b => b.name === pin);
  assert.equal(local.shadows_global_bundle, true);
  assert.equal(local.legacy_project, false);
  assert.deepEqual(local.references.map(r => r.scope), ['project']);
  assert.deepEqual(f.state.view.global_bundles.find(b => b.name === pin).references.map(r => r.scope), ['global']);
  selectNode(f.card, 'review');
  assert.equal(f.card.querySelector('.tr-cx-shared, .tr-cx-saved'), null);
  await change(control(f, '*:effort'), 'low');
  const copy = draft(f).nodes.review['*'];
  assert.match(copy, pinName);
  assert.notEqual(copy, pin);
  assert.deepEqual(draft(f).bundles, {[copy]: {...opus, effort: 'low'}});
  assert.deepEqual(draft(f, 'global'), global);
});

test('clearing the last Project pointer inherits again and the next edit starts with all Global routes', async () => {
  const global = {nodes: {explore: {'*': 'codex.*'}, review: {'*': 'ws-pin-base'}}, bundles: {'ws-pin-base': opus}};
  const f = await mountEditor({scope: 'project', storedGlobal: global,
    storedProject: {nodes: {review: {'*': pin}}, bundles: {[pin]: {...opus, effort: 'low'}}}});
  selectNode(f.card, 'review');
  control(f, '*:mode-tier').click();
  await tick();
  assert.equal(f.previews.at(-1).value, null);
  assert.equal(f.state.view.inherits, true);
  assert.equal(control(f, '*:effort').value, 'high');
  await change(control(f, '*:effort'), 'medium');
  const name = draft(f).nodes.review['*'];
  assert.match(name, pinName);
  assert.deepEqual(draft(f), {nodes: {explore: {'*': 'codex.*'}, review: {'*': name}}, bundles: {[name]: {...opus, effort: 'medium'}}});
  assert.deepEqual(draft(f, 'global'), global);
});

// Edits made while the preview for a null or emptied Project draft is still
// pending (or failed) must fork from Global, not from the stale Project view.
for (const pending of ['after Reset', 'after Undo to the reset draft', 'after a failed Reset preview', 'after clearing the last pointer']) {
  test('Project edit ' + pending + ' keeps the Global routes', async () => {
    const global = {nodes: {explore: {'*': 'codex.*'}, review: {'*': 'codex.small'}}, bundles: {named: opus}};
    const project = {nodes: {review: {'*': pin}}, bundles: {[pin]: opus}};
    let failPreview = false;
    const f = await mountEditor({scope: 'project', storedGlobal: global, storedProject: project,
      adjustView: (view, at) => { if (at.preview && failPreview) throw new Error('injected preview failure'); }});
    selectNode(f.card, 'review');
    const reset = () => f.card.querySelector('[data-tier-reset="project"]').click();
    const setBare = () => {
      const select = f.card.querySelector('[data-bare="large"] .bsel');
      select.value = 'codex.large';
      select.dispatchEvent({type: 'change', bubbles: true});
    };
    if (pending === 'after Reset') {
      reset();
    } else if (pending === 'after Undo to the reset draft') {
      reset();
      await tick();
      setBare();
      await tick();
      f.card.querySelector('.tr-undo').click();
    } else if (pending === 'after a failed Reset preview') {
      failPreview = true;
      reset();
      await tick();
      failPreview = false;
    } else {
      control(f, '*:mode-tier').click();
    }
    assert.equal(f.state.view.inherits, false, 'the view still shows a Project override');
    setBare();
    const expected = {nodes: global.nodes, bare: {large: 'codex.large'}};
    assert.deepEqual(draft(f), expected);
    await tick();
    assert.deepEqual(draft(f), expected);
    f.card.querySelector('.tr-save').click();
    await tick();
    assert.deepEqual(f.saves.map(s => [s.scope, s.value]), [['project', expected]]);
    assert.deepEqual(draft(f, 'global'), global);
  });
}

test('a stored empty Project override is not replaced by Global routes on edit', async () => {
  const f = await mountEditor({scope: 'project', storedGlobal: {nodes: {review: {'*': 'codex.*'}}},
    storedProject: {nodes: {}}, adjustView: (view, at) => { if (at.scope === 'project') view.inherits = false; }});
  const select = f.card.querySelector('[data-bare="large"] .bsel');
  select.value = 'codex.large';
  select.dispatchEvent({type: 'change', bubbles: true});
  await tick();
  assert.deepEqual(draft(f), {bare: {large: 'codex.large'}});
});

test('Global with a Project override shows only Global pins and retains saved pins after clearing', async () => {
  const global = {nodes: {review: {'*': pin}}, bundles: {[pin]: opus}};
  const project = {nodes: {review: {'*': 'ws-pin-local'}}, bundles: {'ws-pin-local': {harness: 'codex', model: 'other'}}};
  const f = await mountEditor({storedGlobal: global, storedProject: project, globalContextWorktree: 'wt-1'});
  assert.equal(f.state.view.project_override, true);
  assert.deepEqual(f.state.view.bundles.map(b => b.name), [pin]);
  assert.deepEqual(f.state.view.global_bundles.map(b => b.name), [pin]);
  selectNode(f.card, 'review');
  assert.equal(control(f, '*:model').value, 'opus');
  assert.ok(f.card.querySelector('.tr-cx-saved'));
  control(f, '*:mode-tier').click();
  await tick();
  assert.deepEqual(draft(f, 'global'), {bundles: {[pin]: opus}});
  assert.deepEqual(f.previews.at(-1).value, {bundles: {[pin]: opus}});
});

test('Global matrix keeps the shadow marker when a Project single-slot pin overrides a Global multi-slot pin, and the pin stays off the legacy card', async () => {
  const f = await mountEditor({
    scope: 'project',
    storedGlobal: {bundles: {[pin]: {slots: {small: opus}}, other: opus}},
    storedProject: {bundles: {[pin]: opus, named: opus}}
  });
  const local = f.state.view.bundles.find(b => b.name === pin);
  assert.equal(local.legacy_project, false);
  assert.equal(local.shadows_global_bundle, true);
  const shadowText = enTable['js.settings.tier_routing.matrix.shadowed'];
  const warnings = row => row.querySelectorAll('.tr-warning').map(t => t.textContent);
  const globalMatrix = f.card.querySelector('[data-bundle-matrix="global"]');
  const pinRow = globalMatrix.querySelector('[data-bundle-row="' + pin + '"]');
  assert.ok(pinRow, 'multi-slot Global pin stays visible on the Global matrix');
  assert.ok(warnings(pinRow).includes(shadowText), 'Global row shows the shadowed marker');
  assert.equal(warnings(globalMatrix.querySelector('[data-bundle-row="other"]')).includes(shadowText), false, 'unshadowed Global row has no marker');
  const legacy = f.card.querySelector('[data-bundle-matrix="legacy"]');
  assert.deepEqual(legacy.querySelectorAll('[data-bundle-row]').map(r => r.dataset.bundleRow), ['named']);
  assert.equal(legacy.querySelector('[data-bundle="' + pin + '"]'), null, 'valid Project pin is not a legacy row');
});

for (const missing of ['editable', 'buildSlotControls', 'WsTierPins']) {
  test('Project cannot author concrete models without ' + missing, async () => {
    const f = await mountEditor({scope: 'project', editable: missing !== 'editable',
      storedGlobal: {nodes: {review: {'*': pin}}, bundles: {[pin]: opus}}});
    if (missing === 'buildSlotControls') delete f.win.WsTierBundleModal.buildSlotControls;
    if (missing === 'WsTierPins') delete f.win.WsTierPins;
    selectNode(f.card, 'review');
    if (missing === 'WsTierPins') {
      assert.equal(control(f, '*:mode-concrete'), null);
      assert.equal(control(f, '*:target').value, 'bundle:' + pin);
    } else {
      assert.equal(control(f, '*:mode-concrete').disabled, true);
      assert.equal(f.card.querySelector('.tr-cx-value').textContent, 'claude · opus · high');
    }
    assert.equal(control(f, '*:model'), null);
    assert.equal(f.previews.length, 0);
  });
}

const bundleSlot = {harness: 'werk', provider: 'openai', model: 'model-a', effort: 'high'};
const readOnlyDialog = card => {
  const d = card.querySelector('dialog.bm-dialog[open]');
  assert.ok(d, 'read-only bundle opens native modal');
  assert.ok(d.querySelectorAll('input, select, .bm-mode-seg button').length > 0);
  for (const control of d.querySelectorAll('input, select, .bm-mode-seg button')) {
    assert.equal(control.disabled, true, control.className);
  }
  assert.equal(d.querySelector('.bm-apply-btn, .bm-clone-btn'), null);
  assert.equal(card.querySelector('[data-tier-inspector]'), null);
  return d;
};

test('Project Global bundle opens read-only with Edit in Global jump and one-shot modal landing', async () => {
  const opened = [];
  const f = await mountEditor({scope: 'project', storedGlobal: {bundles: {shared: bundleSlot}},
    canOpenScope: s => s === 'global', openScope: s => { opened.push(s); return true; }});
  f.card.querySelector('[data-bundle-matrix="global"] [data-bundle-row="shared"]').click();
  const d = readOnlyDialog(f.card);
  assert.equal(d.querySelector('.tr-bundle-model').value, 'openai model-a');
  assert.equal(d.querySelector('.tr-delete'), null);
  assert.equal(f.holdHandles.length, 0);
  const jump = d.querySelector('.bm-jump');
  assert.match(jump.textContent, /Edit in Global.*↗/);
  jump.click();
  assert.deepEqual(opened, ['global']);
  assert.equal(f.sessionStorage.getItem('ws.settings.tierEditBundle'), 'shared');
  assert.equal(f.card.querySelector('dialog.bm-dialog[open]'), null);
  const dest = await mountEditor({storedGlobal: {bundles: {shared: bundleSlot}}, sessionStorageSeed: f.sessionStorage.dump()});
  assert.ok(dest.card.querySelector('dialog.bm-dialog[open] .bm-apply-btn'));
  assert.equal(dest.sessionStorage.getItem('ws.settings.tierEditBundle'), null);
  assert.equal(f.previews.length, 0);
});

test('non-editable Global page opens bundle modal with disabled controls and no mutations', async () => {
  const f = await mountEditor({editable: false, storedGlobal: {bundles: {shared: bundleSlot}}});
  f.card.querySelector('[data-bundle-row="shared"]').click();
  const d = readOnlyDialog(f.card);
  assert.equal(d.querySelector('.tr-delete'), null);
  assert.equal(f.previews.length, 0);
});

for (const referenced of [false, true]) {
  test('legacy Project bundle stays read-only, hold-delete ' + (referenced ? 'refused with reason' : 'removes only Project draft'), async () => {
    const global = {bundles: {shared: bundleSlot}};
    const project = {bundles: {legacy: bundleSlot}, ...(referenced ? {nodes: {review: {'*': 'legacy'}}} : {})};
    const f = await mountEditor({scope: 'project', storedGlobal: global, storedProject: project});
    const matrix = f.card.querySelector('[data-bundle-matrix="legacy"]');
    assert.ok(matrix);
    matrix.querySelector('[data-bundle-row="legacy"]').click();
    const d = readOnlyDialog(f.card);
    assert.equal(d.querySelector('.bm-jump'), null);
    const del = d.querySelector('.tr-delete');
    assert.ok(del, 'legacy delete survives read-only controls');
    assert.equal(del.disabled, referenced);
    if (referenced) {
      assert.match(del.title, /review/);
      assert.match(d.querySelector('.bm-delete-reason').textContent, /review/);
      del.click();
      assert.ok(f.state.scopes.project.cur.bundles.legacy);
      assert.equal(f.previews.length, 0);
      assert.equal(f.holdHandles.length, 0);
    } else {
      assert.equal(f.holdHandles.length, 1);
      del.click();
      assert.ok(f.state.scopes.project.cur.bundles.legacy, 'click does not confirm');
      del._holdConfirm.confirm();
      await tick();
      assert.equal(f.state.scopes.project.cur.bundles?.legacy, undefined);
      assert.deepEqual(JSON.parse(JSON.stringify(f.state.scopes.global.cur)), global);
      assert.equal(f.state.scopes.project.undo.length, 1);
      assert.equal(f.holdHandles.length, 0);
      assert.equal(f.card.querySelector('dialog.bm-dialog[open]'), null);
      assert.equal(f.previews.at(-1).scope, 'project');
      f.card.querySelector('.tr-undo').click();
      await tick();
      assert.deepEqual(JSON.parse(JSON.stringify(f.state.scopes.project.cur)), project);
    }
  });
}

test('project scope warns and preserves stored disabled harness options natively disabled with localized retired labels, then restores on re-enable', async () => {
  for (const [loc, table] of [['en', enTable], ['ko', koTable]]) {
    const storedProject = {
      nodes: { review: { '*': 'codex.*' }, explore: { '*': 'pi.small' } },
      bare: { small: 'codex.small', medium: 'pi.medium', large: 'pi-rpc.large', xlarge: 'codex.large' }
    };
    const f = await mountEditor({ scope: 'project', table, storedProject: JSON.parse(JSON.stringify(storedProject)) });
    f.doc.dispatchEvent({ type: 'ws-account-changed', detail: { disabled_harnesses: ['codex', 'werk'] } });
    const ref = h => table['js.settings.tier_routing.disabled.reference'].replace('{0}', h);
    const optLabel = h => table['js.settings.tier_routing.disabled.option'].replace('{0}', h);
    const retired = table['js.settings.tier_routing.retired_pi'];
    const tag = table['js.settings.tier_routing.disabled.tag'];
    assert.equal(f.card.querySelector('[data-node="review"]').dataset.tierDisabled, 'codex');
    assert.equal(f.card.querySelector('[data-node="explore"]').dataset.tierDisabled, 'werk');
    const small = f.card.querySelector('[data-bare="small"] .bsel');
    assert.equal(small.value, 'codex.small', loc + ': stored codex value kept');
    const smallOpt = small.options.find(o => o.value === 'codex.small');
    assert.equal(smallOpt.disabled, true, loc + ': stored codex option natively disabled');
    assert.equal(smallOpt.dataset.tierDisabled, 'codex');
    assert.equal(smallOpt.textContent, optLabel('codex.small'));
    const smallRow = f.card.querySelector('[data-bare="small"]');
    assert.equal(smallRow.dataset.tierDisabled, 'codex');
    assert.equal(smallRow.querySelector('.tr-disabled-ref').textContent, ref('codex'));
    const medium = f.card.querySelector('[data-bare="medium"] .bsel');
    assert.equal(medium.value, 'pi.medium');
    const legacy = medium.options.find(o => o.value === 'pi.medium');
    assert.equal(legacy.disabled, true, loc + ': stored retired pi option natively disabled');
    assert.equal(legacy.dataset.tierDisabled, 'werk');
    assert.equal(legacy.textContent, retired + ' (pi.medium · ' + tag + ')');
    const mediumRow = f.card.querySelector('[data-bare="medium"]');
    assert.equal(mediumRow.dataset.tierDisabled, 'werk');
    assert.equal(mediumRow.querySelector('.tr-disabled-ref').textContent, ref('werk'));
    const large = f.card.querySelector('[data-bare="large"] .bsel');
    assert.equal(large.value, 'pi-rpc.large');
    const direct = large.options.find(o => o.value === 'pi-rpc.large');
    assert.equal(direct.disabled, false, loc + ': direct Pi alias stays enabled when werk disabled');
    assert.equal(direct.textContent, 'pi.large');
    assert.equal(f.card.querySelector('[data-bare="large"]').dataset.tierDisabled, undefined);
    for (const row of f.card.querySelectorAll('[data-bare]')) {
      const sel = row.querySelector('.bsel');
      assert.ok(!sel.options.some(o => o.value === 'codex.*' || o.value === 'werk.*'), loc + ': disabled harness groups filtered');
    }
    assert.ok(large.options.some(o => o.value === 'pi-rpc.*'));
    f.doc.dispatchEvent({ type: 'ws-account-changed', detail: { disabled_harnesses: [] } });
    const small2 = f.card.querySelector('[data-bare="small"] .bsel');
    assert.equal(small2.value, 'codex.small');
    assert.equal(small2.options.find(o => o.value === 'codex.small').disabled, false);
    assert.equal(f.card.querySelector('[data-bare="small"]').dataset.tierDisabled, undefined);
    const medium2 = f.card.querySelector('[data-bare="medium"] .bsel');
    assert.equal(medium2.value, 'pi.medium');
    assert.equal(medium2.options.find(o => o.value === 'pi.medium').disabled, false);
    assert.equal(medium2.options.find(o => o.value === 'pi.medium').textContent, retired + ' (pi.medium)');
    assert.equal(f.card.querySelector('[data-node="review"]').classList.contains('tr-disabled'), false);
    assert.equal(f.card.querySelector('[data-node="explore"]').classList.contains('tr-disabled'), false);
    f.doc.dispatchEvent({ type: 'ws-account-changed', detail: { disabled_harnesses: ['pi-rpc'] } });
    const large3 = f.card.querySelector('[data-bare="large"] .bsel');
    assert.equal(large3.value, 'pi-rpc.large');
    const directOff = large3.options.find(o => o.value === 'pi-rpc.large');
    assert.equal(directOff.disabled, true, loc + ': stored direct Pi option natively disabled');
    assert.equal(directOff.dataset.tierDisabled, 'pi-rpc');
    assert.equal(directOff.textContent, optLabel('pi-rpc.large'));
    const medium3 = f.card.querySelector('[data-bare="medium"] .bsel');
    assert.equal(medium3.value, 'pi.medium');
    assert.equal(medium3.options.find(o => o.value === 'pi.medium').disabled, false);
    assert.equal(f.card.querySelector('[data-bare="medium"]').dataset.tierDisabled, undefined);
  }
});

test('project read-only bundle modal keeps a stored disabled harness option natively disabled with its value', async () => {
  const f = await mountEditor({ scope: 'project', storedGlobal: { bundles: { shared: { harness: 'codex', model: 'm' } } } });
  f.doc.dispatchEvent({ type: 'ws-account-changed', detail: { disabled_harnesses: ['codex'] } });
  f.card.querySelector('[data-bundle-matrix="global"] [data-bundle-row="shared"]').click();
  const d = f.card.querySelector('dialog.bm-dialog[open]');
  assert.ok(d);
  const sel = d.querySelector('.tr-bundle-harness');
  assert.equal(sel.value, 'codex');
  assert.equal(sel.disabled, true, 'read-only control disabled');
  const opt = sel.options.find(o => o.value === 'codex');
  assert.equal(opt.disabled, true, 'stored disabled harness option natively disabled');
  assert.equal(opt.dataset.tierDisabled, 'codex');
  assert.equal(opt.textContent, enTable['js.settings.tier_routing.disabled.option'].replace('{0}', 'codex'));
  assert.equal(f.previews.length, 0);
});
