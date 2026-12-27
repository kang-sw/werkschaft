'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { assetsDir, enTable, koTable, mountEditor, selectNode, tick } = require('./tier-routing-ui-harness.cjs');
const { waitUntil: sharedWaitUntil } = require('../../wstestutil/js/testwait.cjs');

// Inspector controls by the name focus restore uses: "<selector>:<part>".
const control = (card, key) => card.querySelector('[data-tier-inspector] [data-insp-ctl="' + key + '"]');
const exceptionSwitch = card => card.querySelector('[data-tier-inspector] [data-tier-exceptions="1"]');
const openExceptions = card => {
  if (exceptionSwitch(card).getAttribute('aria-checked') !== 'true') exceptionSwitch(card).click();
};
// pickTier opens a size's tier target; a size with no pointer offers no select until then.
const pickTier = (card, size) => {
  openExceptions(card);
  control(card, size + ':mode-tier').click();
  return card.querySelector('[data-exception="' + size + '"] select');
};

test('Tier Routing reload models refreshes daemon choices and reports localized states', async () => {
  const f = await mountEditor({choices: {harnesses: []}});
  let reload = f.card.querySelector('[data-tier-reload-models="1"]');
  assert.equal(reload.textContent, enTable['js.settings.tier_routing.reload_models']);
  assert.equal(reload.title, enTable['js.settings.tier_routing.reload_models_hint']);
  reload.click();
  reload = f.card.querySelector('[data-tier-reload-models="1"]');
  assert.equal(reload.disabled, true);
  assert.equal(reload.textContent, enTable['js.settings.tier_routing.reload_models.loading']);
  assert.equal(f.choiceRefreshes.length, 1);
  assert.equal(f.choiceRefreshes[0].method, 'POST');
  assert.equal(f.choiceRefreshes[0].headers['Content-Type'], 'application/json');
  assert.equal(f.choiceRefreshes[0].body, '{}');
  assert.equal(f.choiceRefreshes[0].credentials, 'same-origin');
  assert.equal(f.choiceRefreshes[0].cache, 'no-store');
  await tick();
  reload = f.card.querySelector('[data-tier-reload-models="1"]');
  assert.equal(reload.textContent, enTable['js.settings.tier_routing.reload_models.success']);
  assert.equal(reload.title, enTable['js.settings.tier_routing.reload_models.success']);

  const failed = await mountEditor({refreshChoicesError: true});
  const failedReload = failed.card.querySelector('[data-tier-reload-models="1"]');
  failedReload.click();
  await tick();
  assert.equal(failed.card.querySelector('[data-tier-reload-models="1"]').textContent,
    enTable['js.settings.tier_routing.reload_models.error']);
});

test('Capability Tier Matrix header reload button shares one refresh and state with Tier Routing', async () => {
  const f = await mountEditor({choices: {harnesses: []}});
  const sandbox = f.win;
  const rowsCtx = sandbox.__ctx || vm.createContext(sandbox);
  vm.runInContext(fs.readFileSync(path.join(assetsDir, 'dashboard-settings-rows-controls.js'), 'utf8'), rowsCtx);
  vm.runInContext(fs.readFileSync(path.join(assetsDir, 'dashboard-settings-rows.js'), 'utf8'), rowsCtx);
  vm.runInContext(fs.readFileSync(path.join(assetsDir, 'dashboard-settings-tier-matrix.js'), 'utf8'), sandbox.__ctx || vm.createContext(sandbox));
  const doc = f.doc;
  const el = (tag, cls, text) => { const n = doc.createElement(tag); if (cls) n.className = cls; if (text) n.textContent = text; return n; };
  const matrix = f.win.WsSettingsTierMatrix.create({
    el, tr: k => enTable[k] || k,
    button: (cls, text, fn) => { const b = el('button', cls, text); b.addEventListener('click', fn); return b; },
    append: (p, ...c) => { c.forEach(x => p.append(x)); return p; },
    buckets: new Map(), rows: {}
  });
  const host = el('div'); doc.body.append(host);
  const mBtn = matrix.reloadModelsButton(); host.append(mBtn);
  assert.equal(mBtn.dataset.tierMatrixReloadModels, '1');
  assert.equal(mBtn.textContent, enTable['js.settings.tier_routing.reload_models']);
  assert.equal(mBtn.title, enTable['js.settings.tier_routing.reload_models_hint']);
  mBtn.click();
  assert.equal(f.choiceRefreshes.length, 1);
  assert.equal(mBtn.disabled, true);
  assert.equal(mBtn.getAttribute('aria-busy'), 'true');
  assert.equal(mBtn.textContent, enTable['js.settings.tier_routing.reload_models.loading']);
  assert.equal(f.card.querySelector('[data-tier-reload-models="1"]').disabled, true, 'routing button mirrors in-flight state');
  f.card.querySelector('[data-tier-reload-models="1"]').click();
  assert.equal(f.choiceRefreshes.length, 1, 'no duplicate request while in flight');
  await tick();
  assert.equal(mBtn.disabled, false);
  assert.equal(mBtn.textContent, enTable['js.settings.tier_routing.reload_models.success']);
  assert.equal(f.card.querySelector('[data-tier-reload-models="1"]').textContent, enTable['js.settings.tier_routing.reload_models.success']);
  // A disconnected button stops receiving updates (no leaked listener work).
  host.remove();
  f.card.querySelector('[data-tier-reload-models="1"]').click();
  await tick();
  assert.equal(f.choiceRefreshes.length, 2);
  assert.equal(mBtn.textContent, enTable['js.settings.tier_routing.reload_models.success']);
});

test('Capability Tier Matrix reload button survives detached registration, errors, and repeated renders', async () => {
  const f = await mountEditor({choices: {harnesses: []}});
  const sandbox = f.win;
  const rowsCtx = vm.createContext(sandbox);
  vm.runInContext(fs.readFileSync(path.join(assetsDir, 'dashboard-settings-rows-controls.js'), 'utf8'), rowsCtx);
  vm.runInContext(fs.readFileSync(path.join(assetsDir, 'dashboard-settings-rows.js'), 'utf8'), rowsCtx);
  vm.runInContext(fs.readFileSync(path.join(assetsDir, 'dashboard-settings-tier-matrix.js'), 'utf8'), vm.createContext(sandbox));
  const doc = f.doc;
  const el = (tag, cls, text) => { const n = doc.createElement(tag); if (cls) n.className = cls; if (text) n.textContent = text; return n; };
  const matrix = f.win.WsSettingsTierMatrix.create({
    el, tr: k => enTable[k] || k,
    button: (cls, text, fn) => { const b = el('button', cls, text); b.addEventListener('click', fn); return b; },
    append: (p, ...c) => { c.forEach(x => p.append(x)); return p; },
    buckets: new Map(), rows: {}
  });
  const key = s => enTable['js.settings.tier_routing.reload_models' + s];
  const host = el('div'); doc.body.append(host);
  // Built detached; a second render and a Tier Routing editor register before attach.
  const first = matrix.reloadModelsButton();
  const second = matrix.reloadModelsButton();
  const other = await mountEditor({choices: {harnesses: []}});
  host.append(first);
  first.click();
  assert.equal(first.textContent, key('.loading'));
  assert.equal(first.disabled, true);
  first.click();
  assert.equal(f.choiceRefreshes.length, 1, 'double click is one request');
  await tick();
  assert.equal(first.textContent, key('.success'));
  // Replace the first render: attached then detached => pruned, second still tracks.
  first.remove();
  host.append(second);
  second.click();
  await tick();
  assert.equal(second.textContent, key('.success'));
  assert.equal(first.textContent, key('.success'));
  assert.equal(f.choiceRefreshes.length, 2);
  // A fresh render after success starts idle.
  const fresh = matrix.reloadModelsButton();
  assert.equal(fresh.textContent, key(''));
  assert.equal(fresh.title, key('_hint'));
  assert.equal(fresh.disabled, false);
});

test('Capability Tier Matrix reload button shows error then recovers', async () => {
  const f = await mountEditor({refreshChoicesError: true});
  const rowsCtx = vm.createContext(f.win);
  vm.runInContext(fs.readFileSync(path.join(assetsDir, 'dashboard-settings-rows-controls.js'), 'utf8'), rowsCtx);
  vm.runInContext(fs.readFileSync(path.join(assetsDir, 'dashboard-settings-rows.js'), 'utf8'), rowsCtx);
  vm.runInContext(fs.readFileSync(path.join(assetsDir, 'dashboard-settings-tier-matrix.js'), 'utf8'), vm.createContext(f.win));
  const doc = f.doc;
  const el = (tag, cls, text) => { const n = doc.createElement(tag); if (cls) n.className = cls; if (text) n.textContent = text; return n; };
  const matrix = f.win.WsSettingsTierMatrix.create({
    el, tr: k => enTable[k] || k,
    button: (cls, text, fn) => { const b = el('button', cls, text); b.addEventListener('click', fn); return b; },
    append: (p, ...c) => { c.forEach(x => p.append(x)); return p; },
    buckets: new Map(), rows: {}
  });
  const host = el('div'); doc.body.append(host);
  const btn = matrix.reloadModelsButton(); host.append(btn);
  btn.click();
  await tick();
  assert.equal(btn.textContent, enTable['js.settings.tier_routing.reload_models.error']);
  assert.equal(btn.disabled, false, 'retry allowed after error');
  btn.click();
  assert.equal(btn.disabled, true);
  await tick();
  assert.equal(f.choiceRefreshes.length, 2);
});

test('role per-size rows follow "Inherit default (*)" and their tier targets never offer "Caller (no pointer)" across EN and KO', async () => {
  for (const [label, table, wantFollow, wantCaller] of [
    ['en', enTable, 'Inherit default (*)', 'Caller (no pointer)'],
    ['ko', koTable, '기본값(*) 따름', 'Caller (호출자 하네스 유지)']
  ]) {
    const { card } = await mountEditor({
      table,
      storedGlobal: { nodes: { review: { '*': 'codex.*' }, 'my-group': {} } }
    });
    selectNode(card, 'ticket-impl');
    assert.equal(card.querySelector('[data-exception="small"]'), null, `${label}: size rows wait behind the switch`);
    openExceptions(card);
    const follow = control(card, 'small:mode-follow');
    assert.equal(follow.textContent, table['js.settings.tier_routing.insp.mode.follow']);
    assert.equal(follow.title, wantFollow, `${label}: following reads as ${wantFollow}`);
    assert.equal(follow.getAttribute('aria-pressed'), 'true');
    assert.equal(card.querySelector('[data-exception="small"] select'), null, `${label}: a following row needs no target`);
    const opts = pickTier(card, 'small').options.map(o => ({ value: o.value, text: o.textContent }));
    assert.equal(opts.filter(o => o.value === 'none:' || o.value === 'inherit:').length, 0, `${label}: following is a mode, not a target`);
    assert.deepEqual(opts[0], { value: '', text: table['js.settings.tier_routing.insp.choose_target'] });
    assert.ok(!opts.some(o => o.text.includes(wantCaller)), `${label}: role per-size options never advertise Caller (no pointer)`);

    const optgroups = card.querySelector('[data-tier-inspector] .prow optgroup');
    assert.equal(optgroups.label, table['js.settings.tier_routing.group.nodes']);
    const myGroupOpt = opts.find(o => o.value === 'node:my-group');
    assert.ok(myGroupOpt && myGroupOpt.text.includes(table['js.settings.tier_routing.kind.user']));

    selectNode(card, 'my-group');
    const primaryOpts = card.querySelector('[data-tier-inspector] .prow select').options.map(o => ({ value: o.value, text: o.textContent }));
    assert.ok(primaryOpts.some(o => o.value === 'caller:' && o.text === table['js.settings.tier_routing.caller.title']), `${label}: primary * slot keeps Caller (no pointer)`);
    openExceptions(card);
    assert.equal(control(card, 'small:mode-follow').title, wantCaller, `${label}: unpointed node per-size slot shows Caller wording`);
    assert.ok(card.querySelector('.tr-caller-hint'), `${label}: caller hint renders when * has no pointer`);
  }
});

test('adding a * pointer to a custom Level 1 group switches its per-size label to Inherit default (*)', async () => {
  const { card } = await mountEditor({ storedGlobal: { nodes: { 'my-group': {} } } });
  selectNode(card, 'my-group');
  openExceptions(card);
  assert.equal(control(card, 'small:mode-follow').title, 'Caller (no pointer)');

  const primary = card.querySelector('[data-tier-inspector] .prow select');
  primary.value = 'harness:codex';
  primary.dispatchEvent({ type: 'change', bubbles: true });
  for (let i = 0; i < 10; i++) await Promise.resolve();

  assert.equal(control(card, 'small:mode-follow').title, 'Inherit default (*)');
  assert.equal(card.querySelector('.tr-caller-hint'), null, 'caller hint disappears once * targets codex.*');
});

test('role pointing to an empty custom Level 1 group keeps Inherit default (*) and shows effective caller parent hint', async () => {
  const { card } = await mountEditor({
    storedGlobal: { nodes: { 'my-l1': {}, 'ticket-impl': { '*': 'my-l1:*' } } }
  });
  selectNode(card, 'ticket-impl');
  openExceptions(card);
  assert.equal(control(card, 'small:mode-follow').title, 'Inherit default (*)');
  const hint = card.querySelector('.tr-caller-hint');
  assert.ok(hint, 'effective caller hint renders');
  assert.match(hint.textContent, /my-l1:\*/);
  assert.match(hint.textContent, /dynamic/);
});

test('Builtin read-only view exposes + Group and Global/Project switches and opens group creation after jumping', async () => {
  const jumped = [];
  const ro = await mountEditor({
    scope: 'builtin',
    editable: false,
    canOpenScope: s => s === 'global' || s === 'project',
    openScope: (s, opts) => { jumped.push({ scope: s, opts }); return true; }
  });
  const addBtn = ro.card.querySelector('.tr-add-group-ro');
  assert.ok(addBtn && !addBtn.disabled, '+ Group button is clickable from Builtin view');
  assert.ok(ro.card.querySelector('[data-tier-open-scope="global"]'));
  assert.ok(ro.card.querySelector('[data-tier-open-scope="project"]'));

  addBtn.click();
  assert.deepEqual(JSON.parse(JSON.stringify(jumped)), [{ scope: 'global', opts: { openGroup: true } }]);
  const savedSeed = ro.sessionStorage.dump();
  assert.equal(savedSeed['ws.settings.tierNewGroup'], 'global');

  const dest = await mountEditor({ scope: 'global', editable: true, sessionStorageSeed: savedSeed });
  assert.ok(dest.card.querySelector('.grp-form input'), '+ Group form opens automatically after jumping from Builtin');
  assert.equal(dest.sessionStorage.getItem('ws.settings.tierNewGroup'), null, 'pending flag is consumed once');
});

for (const scope of ['global', 'project']) {
  const key = 'ws.settings.tierNewGroup';
  test(`${scope} matching handoff opens once after Builtin navigation`, async () => {
    const source = await mountEditor({ scope: 'builtin', editable: false,
      canOpenScope: s => s === scope, openScope: () => true });
    source.card.querySelector('.tr-add-group-ro').click();
    assert.equal(source.sessionStorage.getItem(key), scope);
    const dest = await mountEditor({ scope, sessionStorageSeed: source.sessionStorage.dump() });
    assert.ok(dest.card.querySelector('.grp-form'));
    assert.equal(dest.sessionStorage.getItem(key), null);
    const revisit = await mountEditor({ scope, sessionStorageSeed: dest.sessionStorage.dump() });
    assert.equal(revisit.card.querySelector('.grp-form'), null);
  });
  for (const failScope of scope === 'project' ? ['global', 'project'] : ['global']) {
    test(`${scope} handoff expires when ${failScope} API fetch rejects`, async () => {
      const dest = await mountEditor({ scope, failScope, sessionStorageSeed: { [key]: scope } });
      assert.equal(dest.sessionStorage.getItem(key), null);
      assert.equal(dest.card.querySelector('.grp-form'), null);
      const revisit = await mountEditor({ scope, sessionStorageSeed: dest.sessionStorage.dump() });
      assert.equal(revisit.card.querySelector('.grp-form'), null);
    });
  }
  test(`${scope} mount expires another scope's handoff without opening creation`, async () => {
    const dest = await mountEditor({ scope, sessionStorageSeed: { [key]: scope === 'global' ? 'project' : 'global' } });
    assert.equal(dest.sessionStorage.getItem(key), null);
    assert.equal(dest.card.querySelector('.grp-form'), null);
  });
}

for (const throws of [false, true]) {
  test(`Builtin handoff expires when navigation ${throws ? 'throws' : 'returns false'}`, async () => {
    const source = await mountEditor({ scope: 'builtin', editable: false,
      canOpenScope: () => true,
      openScope: () => { if (throws) throw new Error('navigation failed'); return false; } });
    source.card.querySelector('.tr-add-group-ro').click();
    assert.equal(source.sessionStorage.getItem('ws.settings.tierNewGroup'), null);
  });
}

test('tier-matrix wires canOpenScope and openScope from ctx.scopeHref and ctx.navigate', () => {
  const calls = [];
  const sandbox = { window: { WsSettingsTierRouting: { render: opts => opts } } };
  vm.createContext(sandbox);
  vm.runInContext(fs.readFileSync(path.join(assetsDir, 'dashboard-settings-rows-controls.js'), 'utf8'), sandbox);
  vm.runInContext(fs.readFileSync(path.join(assetsDir, 'dashboard-settings-rows.js'), 'utf8'), sandbox);
  vm.runInContext(fs.readFileSync(path.join(assetsDir, 'dashboard-settings-tier-matrix.js'), 'utf8'), sandbox);
  const matrix = sandbox.window.WsSettingsTierMatrix.create({
    el: () => ({}),
    button: () => ({}),
    append: () => ({}),
    buckets: new Map(),
    tr: k => k,
    getScope: () => 'builtin',
    getSelection: () => ({}),
    getSnapshot: () => ({ entries: [] }),
    enabledWhenMet: () => true,
    scopeHref: s => (s === 'global' ? '/settings?scope=global&section=tier_routing' : ''),
    navigate: href => calls.push(href),
    rows: { reasonLabel: () => 'Builtin', entryID: e => e.key }
  });
  const renderedOpts = matrix.tierRoutingRow({ key: 'agent.tier_routing', editable: false, disabled_reason: 'builtin_read_only' }, { label: 'l', description: 'd' });
  assert.equal(renderedOpts.editable, false);
  assert.equal(renderedOpts.canOpenScope('global'), true);
  assert.equal(renderedOpts.canOpenScope('project'), false);
  assert.equal(renderedOpts.openScope('project'), false);
  assert.equal(renderedOpts.openScope('global'), true);
  assert.deepEqual(calls, ['/settings?scope=global&section=tier_routing']);
});

test('custom Level 1 group creation supports Caller {} and harness targets, rejects legacy tier names, and lets Level 2 roles attach with T0 JSON', async () => {
  const { card, previews } = await mountEditor({ scope: 'global', editable: true });

  card.querySelector('.tr-add-group').click();
  const form = card.querySelector('.grp-form');
  const input = form.querySelector('input');
  const targetSel = form.querySelector('.grp-target');
  const hint = form.querySelector('.grp-hint');
  assert.equal(targetSel.value, '');
  assert.match(hint.textContent, /Saves \{\}/);

  input.value = 'small';
  form.dispatchEvent({ type: 'submit', bubbles: true });
  assert.match(form.querySelector('.grp-err').textContent, /reserved tier size name/);
  assert.equal(previews.length, 0);

  input.value = 'l1-caller';
  form.dispatchEvent({ type: 'submit', bubbles: true });
  for (let i = 0; i < 10; i++) await Promise.resolve();
  assert.deepEqual(JSON.parse(JSON.stringify(previews.at(-1).value)), { nodes: { 'l1-caller': {} } });
  const callerNodeCard = card.querySelector('[data-node="l1-caller"]');
  assert.ok(callerNodeCard, 'custom group card renders');
  assert.equal(callerNodeCard.dataset.drop, 'node:l1-caller', 'custom group is a Level 1 drop target');
  assert.equal(callerNodeCard.querySelector('.tag.mine'), null);
  assert.ok(callerNodeCard.classList.contains('kind-user'));
  assert.ok(callerNodeCard.classList.contains('d-caller'));
  assert.equal(callerNodeCard.querySelector('.tag.caller-pill'), null);

  card.querySelector('.tr-add-group').click();
  const form2 = card.querySelector('.grp-form');
  form2.querySelector('input').value = 'l1-codex';
  const sel2 = form2.querySelector('.grp-target');
  sel2.value = 'codex.*';
  sel2.dispatchEvent({ type: 'change', bubbles: true });
  assert.match(form2.querySelector('.grp-hint').textContent, /codex\.\*/);
  form2.dispatchEvent({ type: 'submit', bubbles: true });
  for (let i = 0; i < 10; i++) await Promise.resolve();
  assert.deepEqual(JSON.parse(JSON.stringify(previews.at(-1).value)), {
    nodes: { 'l1-caller': {}, 'l1-codex': { '*': 'codex.*' } }
  });
  assert.equal(card.querySelector('[data-node="l1-codex"] .tag.caller-pill'), null, 'pointed group omits caller pill');

  selectNode(card, 'ticket-impl');
  const rolePrimary = card.querySelector('[data-tier-inspector] .prow select');
  rolePrimary.value = 'node:l1-caller';
  rolePrimary.dispatchEvent({ type: 'change', bubbles: true });
  for (let i = 0; i < 10; i++) await Promise.resolve();

  const savedDraft = JSON.parse(JSON.stringify(previews.at(-1).value));
  assert.deepEqual(savedDraft, {
    nodes: {
      'l1-caller': {},
      'l1-codex': { '*': 'codex.*' },
      'ticket-impl': { '*': 'l1-caller:*' }
    }
  });
  const serialized = JSON.stringify(savedDraft);
  assert.ok(!serialized.includes('caller.'), 'no non-T0 caller.* target');
  assert.ok(!serialized.includes('""'), 'no non-T0 empty string target');
  assert.match(card.querySelector('[data-tier-inspector] .tlines').textContent, /l1-caller:large/);
});

test('Project scope + Group hint notes Project bare caveat when {} is chosen', async () => {
  const { card } = await mountEditor({ scope: 'project', editable: true });
  card.querySelector('.tr-add-group').click();
  assert.match(card.querySelector('.grp-hint').textContent, /Project bare/);
});

test('terminal cards, size chips and bundles highlight upstream on hover and keyboard focus', async () => {
  const { card } = await mountEditor({ storedGlobal: {
    nodes: { review: { '*': 'codex.*' }, 'my-group': {} },
    bundles: { deep: { harness: 'claude', model: 'opus' } }
  } });
  for (const selector of ['[data-id="caller"]', '[data-id="h:codex"]',
    '[data-drop="harness:codex:small"]', '[data-id="b:deep"]']) {
    const target = card.querySelector(selector);
    assert.ok(target, selector);
    const term = target.closest('.term');
    for (const type of ['mouseover', 'focusin']) {
      target.dispatchEvent({ type, bubbles: true });
      assert.ok(term.classList.contains('lit'), selector + ' ' + type);
      if (term.dataset.id === 'h:codex') {
        assert.ok(card.querySelector('[data-node="review"]').classList.contains('lit'));
        assert.ok(!card.querySelector('[data-node="my-group"]').classList.contains('lit'));
      }
    }
    target.dispatchEvent({ type: 'focusout', bubbles: true, relatedTarget: null });
    assert.ok(!term.classList.contains('lit'));
  }
});

test('depth-0 tier cubes show 2x2 configured quadrants for harnesses and bundles plus a 1x1 single-tier cube', async () => {
  const entry = (h, size, model) => ({ key: 'agents.tier', selectors: { harness: h, tier: size }, value: { backend: h, model, effort: 'high' }, default: {}, layers: [] });
  const slot = model => ({ harness: 'codex', model, effort: 'high' });
  const snapshot = { entries: [
    ...['small', 'medium', 'large', 'xlarge'].map(s => entry('claude', s, 'claude-' + s)),
    entry('codex', 'small', 'luna'), entry('codex', 'large', 'sol'),
    entry('werk', 'small', ''), entry('werk', 'large', '')
  ] };
  const f = await mountEditor({
    snapshot,
    storedGlobal: { bundles: {
      allfour: { slots: { small: slot('s'), medium: slot('m'), large: slot('l'), xlarge: slot('x') } },
      partial: { slots: { small: slot('s'), large: slot('l') } },
      none: { slots: {} },
      solo: { harness: 'codex', model: 'qwen4-35b-a3b', effort: 'low' },
      solooff: { harness: '', model: '' }
    } }
  });
  const cube = id => f.card.querySelector('[data-id="' + id + '"] .tcube');
  const states = c => c.querySelectorAll('.tcq').map(q => q.dataset.size + ':' + (q.classList.contains('on') ? '1' : '0'));

  // Built-in harnesses: all four lit, partial, and unset tiers.
  const claude = cube('h:claude');
  assert.equal(claude.dataset.tierCube, 'multi');
  assert.deepEqual(states(claude), ['small:1', 'medium:1', 'large:1', 'xlarge:1']);
  assert.equal(claude.dataset.lit, 'small,medium,large,xlarge');
  assert.equal(claude.getAttribute('role'), 'img');
  assert.match(claude.getAttribute('aria-label'), /Multi-tier/);
  assert.match(claude.getAttribute('aria-label'), /S ✓ · M ✓ · L ✓ · XL ✓/);
  assert.equal(claude.title, claude.getAttribute('aria-label'));
  assert.equal(claude.textContent, '', 'cube carries no letter text');
  const codex = cube('h:codex');
  assert.deepEqual(states(codex), ['small:1', 'medium:0', 'large:1', 'xlarge:0']);
  assert.equal(codex.dataset.lit, 'small,large');
  assert.match(codex.getAttribute('aria-label'), /S ✓ · M ✕ · L ✓ · XL ✕/);
  const agy = cube('h:agy');
  assert.deepEqual(states(agy), ['small:0', 'medium:0', 'large:0', 'xlarge:0']);
  assert.equal(agy.dataset.lit, '');
  const werk = cube('h:werk');
  assert.deepEqual(states(werk), ['small:0', 'medium:0', 'large:0', 'xlarge:0']);
  assert.match(werk.getAttribute('aria-label'), /S ✕ · M ✕ · L ✕ · XL ✕/);
  assert.equal(werk.title, werk.getAttribute('aria-label'));

  // Bundles: all four slots, partial slots, empty slots; quadrants keep drop targets.
  assert.deepEqual(states(cube('b:allfour')), ['small:1', 'medium:1', 'large:1', 'xlarge:1']);
  assert.deepEqual(states(cube('b:partial')), ['small:1', 'medium:0', 'large:1', 'xlarge:0']);
  assert.equal(cube('b:partial').dataset.lit, 'small,large');
  assert.deepEqual(states(cube('b:none')), ['small:0', 'medium:0', 'large:0', 'xlarge:0']);
  assert.equal(f.card.querySelector('[data-drop="harness:claude:small"]').dataset.size, 'small');
  assert.equal(f.card.querySelector('[data-drop="harness:codex:small"]').title, 'Pin to codex.small');
  assert.equal(f.card.querySelector('[data-drop="bundle:partial:medium"]').dataset.size, 'medium');

  // Single-tier 1x1 cube: undivided same footprint, lit when configured.
  const solo = cube('b:solo');
  assert.equal(solo.dataset.tierCube, 'single');
  assert.equal(solo.querySelectorAll('.tcq').length, 0);
  assert.equal(solo.classList.contains('on'), true);
  assert.equal(solo.classList.contains('off'), false);
  assert.equal(solo.dataset.lit, 'small,medium,large,xlarge');
  assert.equal(solo.textContent, '');
  assert.equal(solo.getAttribute('role'), 'img');
  assert.match(solo.getAttribute('aria-label'), /Single model/);
  assert.match(solo.getAttribute('aria-label'), /S ✓ · M ✓ · L ✓ · XL ✓/);
  assert.equal(solo.title, solo.getAttribute('aria-label'));
  const soloOff = cube('b:solooff');
  assert.equal(soloOff.dataset.tierCube, 'single');
  assert.equal(soloOff.classList.contains('off'), true);
  assert.equal(soloOff.dataset.lit, '');
  assert.match(soloOff.getAttribute('aria-label'), /S ✕ · M ✕ · L ✕ · XL ✕/);
});

test('Add Group lives below depth-1 cards and retains the creation flow', async () => {
  for (const editable of [true, false]) {
    const { card } = await mountEditor({ editable });
    const add = card.querySelector('.tr-add-group');
    const col = add.closest('[data-depth="1"]');
    assert.ok(col, 'button belongs to depth 1');
    assert.equal(col.children.at(-1), add.parentNode, 'footer follows all cards');
    assert.equal(add.disabled, !editable);
    if (editable) {
      add.click();
      assert.ok(card.querySelector('.grp-form'));
    }
  }
});

test('node focus patches classes without rebuilding cards or measuring layout', async () => {
  const { card } = await mountEditor();
  const role = card.querySelector('[data-node="ticket-impl"]');
  const group = card.querySelector('[data-node="implement"]');
  const caller = card.querySelector('[data-id="caller"]');
  for (const n of card.querySelectorAll('[data-id]')) {
    n.getBoundingClientRect = () => { throw new Error('hover must not measure layout'); };
  }
  role.dispatchEvent({ type: 'focusin', bubbles: true });
  assert.ok(role.classList.contains('lit'));
  assert.ok(group.classList.contains('lit'));
  assert.ok(caller.classList.contains('lit'));
  group.dispatchEvent({ type: 'focusin', bubbles: true });
  assert.ok(role.classList.contains('lit'), 'incoming role stays lit');
  assert.ok(group.classList.contains('lit'));
  assert.ok(caller.classList.contains('lit'), 'outgoing terminal stays lit');
  assert.equal(card.querySelector('[data-node="ticket-impl"]'), role);
  assert.equal(card.querySelector('[data-node="implement"]'), group);
});

test('Project pointers can pin a Global bundle without copying its definition', async () => {
  const { card, previews } = await mountEditor({
    scope: 'project',
    storedGlobal: { bundles: { 'cost-saver': { slots: { small: { harness: 'claude', model: 'haiku' } } } } }
  });
  const matrix = card.querySelector('[data-bundle-matrix="global"]');
  assert.ok(matrix.textContent.includes('Read-only'));
  assert.equal(matrix.querySelectorAll('.tag.caller-pill').length, 3);
  assert.ok(card.querySelector('[data-id="h:pi-rpc"]'));
  selectNode(card, 'review');
  const [target, size] = card.querySelectorAll('[data-tier-inspector] .prow select');
  target.value = 'bundle:cost-saver';
  target.dispatchEvent({ type: 'change', bubbles: true });
  assert.equal(size.disabled, false);
  assert.equal(previews.at(-1).value.nodes.review['*'], 'cost-saver:*');
  assert.equal(previews.at(-1).value.bundles, undefined);
  size.value = 'large';
  size.dispatchEvent({ type: 'change', bubbles: true });
  assert.equal(previews.at(-1).value.nodes.review['*'], 'cost-saver:large');
});

for (const sessionHarness of ['claude', 'codex', 'agy', 'werk', 'pi-rpc', '']) {
  test('UI ignores session and persisted simulation context: ' + sessionHarness, async () => {
    const callerState = {manual: true, harness: 'agy', leadHarness: 'codex'};
    const f = await mountEditor({sessionHarness, callerState, storedCaller: 'pi', storedLead: 'codex'});
    assert.equal(f.card.querySelector('[data-tier-caller], [data-tier-lead]'), null);
    assert.deepEqual(f.requests, [null]);
    assert.deepEqual(f.leadRequests, [null]);
    selectNode(f.card, 'review');
    const target = f.card.querySelector('[data-tier-inspector] .prow select');
    target.value = 'lead:@lead';
    target.dispatchEvent({type: 'change'});
    await tick();
    assert.ok(f.previews.length);
    for (const body of f.previews) {
      assert.equal(Object.hasOwn(body, 'harness'), false);
      assert.equal(Object.hasOwn(body, 'lead_harness'), false);
    }
    assert.deepEqual(f.storageWrites, []);
    assert.equal(f.localStorage.getItem('ws.settings.tierCaller'), 'pi');
    assert.equal(f.localStorage.getItem('ws.settings.tierLead'), 'codex');
  });
}

for (const width of [1440, 800]) {
  test('node and group surfaces use one card-contained floating popover at ' + width, async () => {
    const { card, win, doc } = await mountEditor({storedGlobal: {
      nodes: { 'my-group': {} }, bundles: { deep: { harness: 'claude', model: 'opus' } }
    }});
    win.innerWidth = width;
    const openers = [
      () => selectNode(card, 'ticket-impl'),
      () => selectNode(card, 'review'),
      () => selectNode(card, 'my-group'),
      () => card.querySelector('.tr-add-group').click()
    ];
    for (const open of openers) {
      card.querySelector('.gscroll').scrollLeft = 170;
      open();
      const pop = card.querySelector('[data-tier-inspector]');
      assert.equal(pop.parentNode, card, 'popover stays in scoped card outside graph');
      assert.equal(pop.style.top, '32px', 'six pixels directly below trigger');
      assert.equal(card.querySelector('.gscroll').scrollLeft, 170, 'selection preserves horizontal pan');
      assert.equal(card.querySelector('.has-insp'), null, 'no reserved inspector column');
      assert.equal(card.querySelector('.tool-bar .grp-form'), null, 'creation never uses inline toolbar');
      assert.equal(doc.listeners.pointerdown.length, 1);
      assert.equal(win.listeners.resize.length, 2);
      assert.equal(win.listeners.scroll.length, 2);
      pop.querySelector('.close').click();
      assert.equal(card.querySelector('[data-tier-inspector]'), null);
      assert.equal(doc.listeners.pointerdown.length, 0);
      assert.equal(win.listeners.resize.length, 1);
      assert.equal(win.listeners.scroll.length, 1);
    }
  });
}

test('floating geometry flips, clamps, reacquires anchors and ignores internal scroll', async () => {
  const { card, win } = await mountEditor();
  selectNode(card, 'review');
  const pop = card.querySelector('[data-tier-inspector]');
  const target = card.querySelector('[data-node="review"]');
  target._rect = {left: 1400, top: 900, bottom: 926, width: 100, height: 26};
  win.dispatchEvent({type: 'scroll', target: card.querySelector('.gscroll')});
  assert.equal(pop.style.top, 'auto');
  assert.equal(pop.style.bottom, '106px');
  assert.equal(pop.style.left, '1072px');
  assert.equal(pop.style.maxHeight, '886px');
  win.innerWidth = 800;
  win.innerHeight = 320;
  target._rect = {left: -200, top: 140, bottom: 166, width: 100, height: 26};
  win.dispatchEvent({type: 'resize'});
  assert.equal(pop.style.left, '8px');
  assert.equal(pop.style.top, '172px', 'below wins when it has more room');
  assert.equal(pop.style.maxHeight, '140px');
  const before = pop.style.top;
  target._rect.top = 0;
  win.dispatchEvent({type: 'scroll', target: pop});
  assert.equal(pop.style.top, before, 'internal scroll does not cause layout');
});

test('outside dismissal preserves triggers; nested combobox and Escape close one layer', async () => {
  const { card, win, doc } = await mountEditor();
  card.querySelector('.tr-add-group').click();
  const pop = card.querySelector('[data-tier-inspector]');
  // A genuine portaled model picker is owned by the trigger inside the panel.
  const input = doc.createElement('input');
  pop.append(input);
  const picker = win.WsModelPicker.attach(input, {
    label: 'Model', tr: win.wsT, choices: () => [{harness: 'codex', id: 'model-a'}], onPick() {}
  });
  picker.open();
  const modelList = doc.body.querySelector('.ws-model-pop .ws-model-list');
  assert.ok(modelList, 'model popup portals to the body');
  assert.ok(win.WsModelPicker.owns(pop, modelList));
  assert.equal(win.WsModelPicker.owns(pop, doc.body), false);
  doc.dispatchEvent({type: 'pointerdown', target: modelList});
  assert.equal(card.querySelector('[data-tier-inspector]'), pop, 'owned portal does not dismiss the panel');
  picker.dispose();
  input.remove();
  let comboOpen = true;
  win.WsSettingsCombobox = { closeActive() { const wasOpen = comboOpen; comboOpen = false; return wasOpen; } };
  const escape = () => win.dispatchEvent({type: 'keydown', key: 'Escape', target: pop, preventDefault() {}, stopPropagation() {}});
  escape();
  assert.equal(comboOpen, false);
  assert.equal(card.querySelector('[data-tier-inspector]'), pop);
  escape();
  assert.equal(card.querySelector('[data-tier-inspector]'), null);
  selectNode(card, 'review');
  const target = card.querySelector('[data-node="ticket-impl"]');
  doc.dispatchEvent({type: 'pointerdown', target});
  assert.equal(card.querySelector('[data-tier-inspector]'), null);
  assert.equal(card.querySelector('[data-node="ticket-impl"]'), target, 'outside pointerdown preserves pending click/drag');
  card.querySelector('.tr-add-group').click();
  const saveTarget = card.querySelector('.dock .tr-save');
  doc.dispatchEvent({type: 'pointerdown', target: saveTarget});
  assert.equal(card.querySelector('[data-tier-inspector]'), null);
  assert.equal(card.querySelector('.dock .tr-save'), saveTarget, 'outside dismissal preserves pending Save click');
  card.querySelector('.tr-add-group').click();
  win.dispatchEvent({type: 'pagehide'});
  assert.equal(win.listeners.keydown.length, 0);
  assert.equal(win.listeners.pagehide.length, 1, 'combobox keeps its document lifetime listener');
  assert.equal(win.listeners.resize.length, 0);
  assert.equal(win.listeners.scroll.length, 0);
  assert.equal(doc.listeners.pointerdown.length, 0);
});

test('Settings section removal tears down popup and lifetime listeners immediately', async () => {
  const {card, win, doc, flushMutations} = await mountEditor();
  card.querySelector('.tr-add-group').click();
  card.remove();
  flushMutations();
  for (const name of ['keydown', 'resize', 'scroll']) assert.equal(win.listeners[name].length, 0, name);
  assert.equal(win.listeners.pagehide.length, 1, 'shared combobox survives card removal');
  assert.equal(doc.listeners.pointerdown.length, 0);
  assert.equal(card.querySelector('[data-tier-inspector]'), null);
});

test('dirty save bar floats while the bottom sentinel is out of sight and docks flat when it appears', async () => {
  const {card, ioObservers, flushMutations} = await mountEditor({storedGlobal: {nodes: {review: {'*': 'codex.*'}}}});
  const dock = card.querySelector('.dock');
  const trace = card.querySelector('.trace');
  const sentinel = card.querySelector('.tr-dock-sentinel');
  // The trace rides the card above the dock, so only the single-line dirty bar can float.
  assert.ok(trace && trace.parentNode === card, 'the trace is a direct card child');
  assert.equal(card.querySelector('.dock .trace'), null, 'no trace remains inside the dock');
  assert.ok(card.children.indexOf(trace) < card.children.indexOf(dock), 'the trace sits above the dock');
  assert.ok(sentinel && sentinel.parentNode === card, 'the bottom sentinel rides the card');
  assert.equal(sentinel.getAttribute('aria-hidden'), 'true');
  assert.ok(card.children.indexOf(dock) < card.children.indexOf(sentinel), 'the sentinel follows the dock');
  const io = ioObservers.find(o => o.targets.includes(sentinel));
  assert.ok(io, 'the sentinel is watched by an IntersectionObserver');
  assert.equal(io.opts.threshold, 0);
  assert.equal(io.opts.root, null, 'a detached card falls back to the viewport root');
  // Clean: the bar rests flat and never floats, even with the sentinel out of sight.
  io.fire(false);
  assert.equal(dock.classList.contains('tr-dock-float'), false, 'a clean bar does not float');
  assert.equal(card.querySelector('.dirty.on'), null);
  assert.match(card.querySelector('.dock .dinfo').textContent, /Saved/);
  // Dirty + sentinel out of sight: the transparent wrapper sticks and the capsule floats.
  selectNode(card, 'review');
  const primary = card.querySelector('[data-tier-inspector] .prow select');
  primary.value = 'lead:@lead';
  primary.dispatchEvent({type: 'change', bubbles: true});
  await tick();
  assert.ok(card.querySelector('.dirty.on'), 'the edit dirties the bar');
  assert.equal(dock.classList.contains('tr-dock-float'), true, 'a dirty bar floats while the sentinel is out of sight');
  // The sentinel becomes visible: the bar docks flat in its natural bottom slot.
  io.fire(true);
  assert.equal(dock.classList.contains('tr-dock-float'), false, 'a visible sentinel docks the bar flat');
  io.fire(false);
  assert.equal(dock.classList.contains('tr-dock-float'), true, 'scrolling away from the card bottom floats the bar again');
  // A clean bar never floats again, and teardown disconnects the sentinel observer.
  card.querySelector('.tr-discard').click();
  await tick();
  assert.equal(card.querySelector('.dirty.on'), null, 'discard cleans the draft');
  assert.equal(dock.classList.contains('tr-dock-float'), false, 'a clean bar docks even with the sentinel out of sight');
  card.remove();
  flushMutations();
  assert.equal(io.disconnected, true, 'teardown disconnects the sentinel observer');
});

test('read-only cards open anchored inspectors on click and keep editing disabled', async () => {
  const {card} = await mountEditor({editable:false});
  card.querySelector('[data-node="review"]').click();
  const pop = card.querySelector('[data-tier-inspector]');
  assert.ok(pop);
  assert.equal(pop.parentNode, card);
  assert.ok(pop.querySelectorAll('select').every(n => n.disabled));
  assert.equal(pop.querySelector('.close').disabled, false);
});

test('supervisor roles use localized stage titles with stable inspectable slugs', async () => {
  for (const table of [enTable, koTable]) {
    const { card } = await mountEditor({table});
    for (const [name, size] of [['worker-supervisor-triage', 'small'], ['worker-supervisor-alert', 'medium']]) {
      const node = card.querySelector('[data-node="' + name + '"]');
      assert.equal(node.querySelector('.nm').textContent, table['js.settings.tier_routing.role.' + name.replaceAll('-', '_')]);
      assert.equal(node.title.split(' — ')[0], name === 'worker-supervisor-triage' || name === 'worker-supervisor-alert' ? node.querySelector('.nm').textContent : name);
      assert.equal(node.dataset.singleSource, name);
      assert.equal(node.querySelector('.szl').dataset.tierIcon, size);
      assert.ok(node.querySelector('.szl svg.tier-svg'), 'tier insignia replaces the letter mark');
      assert.equal(node.querySelector('.szl').textContent, '');
      selectNode(card, name);
      const primary = card.querySelector('[data-tier-inspector] .prow select');
      assert.ok(primary.options.some(o => o.value === 'caller:'), name + ' can return to Caller');
    }
  }
});

test('transfer shortcut opens shared Export dialog with routing and fixed tiers', async () => {
  const opened = [];
  const {card} = await mountEditor({openTransfer: (...args) => opened.push(args)});
  const shortcut = card.querySelector('[data-tier-transfer]');
  assert.ok(shortcut);
  shortcut.click();
  assert.equal(opened[0][0], 'export');
  assert.deepEqual(Array.from(opened[0][1]), ['tier_routing', 'fixed_tiers']);
  assert.equal(opened[0][2], shortcut);
});

test('transfer refresh rereads active global scope and preserves dirty edits with a conflict', async () => {
  const f = await mountEditor({storedGlobal: {nodes: {review: {'*': 'codex.*'}}}});
  const baseline = f.scopeRequests.length;
  assert.equal(await f.card.wsRefreshAfterTransfer(), false);
  assert.deepEqual(f.scopeRequests.slice(baseline), ['global']);
  selectNode(f.card, 'review');
  const primary = f.card.querySelector('[data-tier-inspector] .prow select');
  primary.value = 'lead:@lead';
  primary.dispatchEvent({type: 'change', bubbles: true});
  await new Promise(r => setImmediate(r));
  f.replaceStored('global', {nodes: {review: {'*': 'agy.*'}}});
  const count = f.scopeRequests.length;
  assert.equal(await f.card.wsRefreshAfterTransfer(), true);
  assert.deepEqual(f.scopeRequests.slice(count), ['global']);
  assert.equal(f.previews.at(-1).value.nodes.review['*'], '@lead.*', 'local draft survives imported stored graph');
  assert.equal(Object.hasOwn(f.previews.at(-1), 'lead_harness'), false);
  assert.match(f.card.textContent, /draft_conflict|draft|Draft/);
});

test('transfer refresh preserves unfinished inspector input before it becomes a graph edit', async () => {
  const f = await mountEditor();
  f.card.querySelector('.tr-add-group').click();
  const name = f.card.querySelector('[data-tier-inspector] input');
  assert.ok(name);
  name.value = 'unfinished-group';
  f.replaceStored('global', {nodes: {review: {'*': 'agy.*'}}});
  assert.equal(await f.card.wsRefreshAfterTransfer(true), true);
  assert.equal(f.card.querySelector('[data-tier-inspector] input'), name);
  assert.equal(name.value, 'unfinished-group');
  assert.deepEqual(f.scopeRequests.slice(-1), ['global']);
});

test('transfer controls and dialog preserve the inspector and own their keyboard events', async () => {
  const {card, doc, win} = await mountEditor({openTransfer() {}});
  card.querySelector('.tr-add-group').click();
  const pop = card.querySelector('[data-tier-inspector]');
  const input = pop.querySelector('input');
  input.value = 'unfinished-draft';
  const toolbar = card.querySelector('[data-tier-transfer]');
  const header = doc.createElement('button');
  header.dataset.settingsTransfer = 'import';
  doc.body.append(header);
  const dialog = doc.createElement('dialog');
  dialog.className = 'settings-transfer';
  dialog.setAttribute("open", "");
  const control = doc.createElement('button');
  dialog.append(control);
  doc.body.append(dialog);
  for (const target of [toolbar, header, control]) {
    doc.dispatchEvent({type: 'pointerdown', target});
    assert.equal(card.querySelector('[data-tier-inspector]'), pop);
    assert.equal(input.value, 'unfinished-draft');
  }
  let intercepted = false;
  win.dispatchEvent({type: 'keydown', key: 'Escape', target: control,
    preventDefault() { intercepted = true; }, stopPropagation() { intercepted = true; }});
  win.dispatchEvent({type: 'keydown', key: 'Escape', target: doc.body,
    preventDefault() { intercepted = true; }, stopPropagation() { intercepted = true; }});
  assert.equal(intercepted, false, 'native transfer dialog receives Escape even when disabling Apply moved focus to body');
  assert.equal(card.querySelector('[data-tier-inspector]'), pop);
});

test('all node kinds and exception controls offer explicit caller/lead, keep sizes, and show bare hint', async () => {
  for (const name of ['review', 'ticket-impl', 'caller', 'lead']) {
    const {card, previews, win, state} = await mountEditor({storedGlobal:{nodes:{caller:{},lead:{}}}});
    selectNode(card, name);
    for (const size of SIZES) pickTier(card, size);
    const rows = card.querySelectorAll('[data-exception] .prow');
    assert.equal(rows.length, 4);
    for (const row of rows) {
      const [target, size] = row.querySelectorAll('select');
      for (const kind of ['caller','lead']) {
        assert.ok(target.options.some(o => o.value === kind + ':@' + kind));
      }
      assert.deepEqual(size.options.map(o => o.value), ['*','small','medium','large','xlarge']);
    }
    assert.match(card.querySelector('.tr-explicit-hint, .tr-bare-bypass-hint').textContent, /skip project bare/);
    const target = card.querySelector('[data-tier-inspector] .prow select');
    target.value = 'lead:@lead';
    target.dispatchEvent({type:'change'});
    await tick();
    assert.equal(previews.at(-1).value.nodes[name]['*'], '@lead.*');
    const size = card.querySelectorAll('[data-tier-inspector] .prow select')[1];
    size.value = 'large';
    size.dispatchEvent({type:'change'});
    await tick();
    assert.equal(previews.at(-1).value.nodes[name]['*'], '@lead.large');
    const exc = card.querySelector('[data-exception="small"] select');
    exc.value = 'caller:@caller';
    exc.dispatchEvent({type:'change'});
    await tick();
    assert.equal(previews.at(-1).value.nodes[name].small, '@caller.*');
    const exPin = card.querySelector('[data-node="' + name + '"] .pin[data-selector="small"]');
    assert.ok(exPin && !exPin.title, 'teeth carry no native title');
    const exNode = win.WsTierModel.findNode(state.view, name);
    assert.match(win.WsTierGraph.directTargetText(exNode, exNode.edges.find(e => e.selector === 'small')), /@caller/, 'smart-tip exception readout keeps the target');
  }
});
test('bare controls offer both dynamic targets at every size and explain clearing', async () => {
  const {card,previews} = await mountEditor({scope:'project'});
  for (const row of card.querySelectorAll('[data-bare]')) {
    for (const kind of ['caller','lead']) for (const size of ['*','small','medium','large','xlarge']) {
      assert.ok(row.querySelector('select').options.some(o => o.value === '@' + kind + '.' + size));
    }
  }
  assert.match(card.querySelector('.bare .tr-explicit-hint').textContent, /Clearing/);
  const select = card.querySelector('[data-bare="large"] select');
  select.value = '@lead.small';
  select.dispatchEvent({type:'change'});
  await tick();
  assert.equal(previews.at(-1).value.bare.large, '@lead.small');
});
test('caller/lead names remain valid for groups and bundles while sigil names are refused', async () => {
  for (const name of ['caller','lead']) {
    const {card,previews} = await mountEditor();
    card.querySelector('.tr-add-group').click();
    const form = card.querySelector('.grp-form');
    form.querySelector('input').value = '@' + name;
    form.dispatchEvent({type:'submit'});
    assert.equal(previews.length, 0);
    form.querySelector('input').value = name;
    form.dispatchEvent({type:'submit'});
    await tick();
    assert.deepEqual(JSON.parse(JSON.stringify(previews.at(-1).value.nodes[name])), {});
    const bundles = await mountEditor({storedGlobal:{bundles:{[name]:{harness:'claude',model:'opus'}}}});
    bundles.card.querySelector('[data-bundle="' + name + '"]').click();
    assert.equal(bundles.card.querySelector('dialog.bm-dialog[open]').getAttribute('aria-label'), 'Edit bundle · ' + name);
  }
});

test('playbook help localizes shared hover and inspector text, positions once and suppresses click/drag', async () => {
  const key = 'js.tiers.playbook.ticket-impl.description';
  const {card, win, doc} = await mountEditor({descriptions: {'ticket-impl': 'English fallback'},
    storedGlobal: {nodes: {'ticket-impl': {'*': 'implement:*', small: 'claude.small'}}},
    table: {...enTable, [key]: 'Localized description'}});
  let role = card.querySelector('[data-node="ticket-impl"]');
  const tip = card.querySelector('.tr-tip');
  let reads = 0;
  role.getBoundingClientRect = () => { reads++; return {left: 40, top: 100, bottom: 140}; };
  tip.getBoundingClientRect = () => { reads++; return {height: 60}; };
  role.dispatchEvent({type: 'pointerover', bubbles: true});
  assert.equal(tip.hidden, false);
  assert.match(tip.textContent, /ticket-impl/);
  assert.equal(tip.querySelector('.sz [data-tier-icon]').dataset.tierIcon, 'large');
  assert.ok(tip.querySelector('.sz svg.tier-svg'));
  assert.equal(tip.querySelector('p').textContent, 'Localized description');
  assert.equal(tip.style.left, '54px');
  assert.equal(tip.style.top, '146px');
  role.dispatchEvent({type: 'mouseover', bubbles: true});
  assert.equal(reads, 2, 'repeat hover neither rebuilds nor measures');
  role.querySelector('.tstrip.src [data-tier-grab="small"]').dispatchEvent({type: 'pointerover', bubbles: true});
  assert.equal(tip.hidden, false, 'center tier segments keep the card help (teeth are not hover targets)');
  win.dispatchEvent({type: 'scroll'});
  assert.equal(tip.hidden, true, 'scroll hides the help');
  win.innerHeight = 180;
  role.dispatchEvent({type: 'pointerover', bubbles: true});
  assert.equal(tip.style.top, '34px', 'flips above near viewport bottom');
  role.dispatchEvent({type: 'pointerdown', button: 0, clientX: 50, clientY: 110, bubbles: true});
  assert.equal(tip.hidden, true);
  doc.elementFromPoint = () => null;
  win.dispatchEvent({type: 'pointermove', clientX: 70, clientY: 130, target: role, preventDefault() {}});
  role.dispatchEvent({type: 'pointerover', bubbles: true});
  assert.equal(tip.hidden, true, 'drag suppresses re-entry');
  win.dispatchEvent({type: 'pointercancel'});
  role.dispatchEvent({type: 'pointerover', bubbles: true});
  role.click();
  assert.equal(tip.hidden, true);
  role.dispatchEvent({type: 'keydown', key: 'Enter', bubbles: true});
  const panel = card.querySelector('aside.insp');
  assert.equal(panel.children[1].className, 'playbook-description', 'directly after inspector header');
  assert.equal(panel.children[1].textContent, 'Localized description');
  card.querySelector('[data-node="implement"]').dispatchEvent({type: 'keydown', key: 'Enter', bubbles: true});
  assert.equal(card.querySelector('.playbook-description'), null, 'group has no playbook block');
});

test('optional playbook descriptions fall back safely and render text literally', async () => {
  for (const description of [undefined, '', '   ', 42, '<b>English fallback</b>']) {
    const {card, win, doc} = await mountEditor({editable: false, descriptions: {'ticket-impl': description},
      table: {}});
    const role = card.querySelector('[data-node="ticket-impl"]');
    role.dispatchEvent({type: 'mouseover', bubbles: true});
    const tip = card.querySelector('.tr-tip');
    const valid = typeof description === 'string' && !!description.trim();
    assert.equal(tip.hidden, false, 'all roles have route help even without a description');
    assert.equal(tip.querySelector('.tt-desc') !== null, valid);
    if (valid) assert.equal(tip.querySelector('p').textContent, description);
    role.click();
    assert.equal(card.querySelector('.playbook-description')?.textContent, valid ? description : undefined);
    win.dispatchEvent({type: 'pagehide'});
  }
});

test('click dismissal survives boundary events through empty graph until physical pointer departure', async () => {
  const {card, win} = await mountEditor({editable: false, descriptions: {'ticket-impl': 'Description'}});
  const original = card.querySelector('[data-node="ticket-impl"]');
  const tip = card.querySelector('.tr-tip');
  original.dispatchEvent({type: 'pointerover', bubbles: true});
  assert.equal(tip.hidden, false);
  original.click();
  const replacement = card.querySelector('[data-node="ticket-impl"]');
  assert.notEqual(replacement, original);
  const body = card.querySelector('.body');
  body.dispatchEvent({type: 'mouseleave'});
  for (const target of [body, replacement]) for (const type of ['pointerover', 'mouseover']) {
    target.dispatchEvent({type, bubbles: true});
    assert.equal(tip.hidden, true, 'redraw boundary events must not clear dismissal');
  }
  win.dispatchEvent({type: 'pointermove', target: body, clientX: 0, clientY: 0});
  replacement.dispatchEvent({type: 'pointerover', bubbles: true});
  assert.equal(tip.hidden, true, 'unchanged pointer coordinates preserve dismissal');
  win.dispatchEvent({type: 'keydown', key: 'Escape', preventDefault() {}, stopPropagation() {}});
  const unselected = card.querySelector('[data-node="ticket-impl"]');
  win.dispatchEvent({type: 'pointermove', target: body, clientX: 10, clientY: 10});
  unselected.dispatchEvent({type: 'pointerover', bubbles: true});
  assert.equal(tip.hidden, false, 'physical departure then re-entry restores help');
  win.dispatchEvent({type: 'pagehide'});
  assert.equal(win.listeners.pointermove.length, 0, 'global movement listener is disposed');
});

test('Option A resting anatomy preserves exception and operational warning signals', async () => {
  const {card} = await mountEditor({unavailable: {agy: 'agy missing'}, storedGlobal: {
    nodes: {review: {'*': 'agy.*', small: '@lead.large'}, 'my-group': {},
      'ticket-impl': {'*': 'my-group:*'}, 'opus-max': {}, dangling: {'*': 'missing:*'}},
    bundles: {'opus-max': {harness: 'codex', model: 'fixed'}}
  }});
  assert.equal(card.querySelector('.node .tag.mine, .node .tag.caller-pill'), null);
  for (const [name, kind, dest] of [['review','group','agy'], ['my-group','user','caller'], ['ticket-impl','role','caller']]) {
    const node = card.querySelector(`[data-node="${name}"]`);
    assert.ok(node.classList.contains('kind-' + kind));
    assert.ok(node.classList.contains('d-' + dest));
    if (kind === 'role') {
      // Leaf role cards carry a person (or circuit for single-source) SVG icon;
      // only non-leaf kinds keep the plain .dot marker.
      assert.ok(node.querySelector('[data-node-icon="person"] svg') || node.querySelector('[data-node-icon="circuit"] svg'), name + ' role icon');
      assert.ok(node.querySelector('[data-node-icon]'));
    } else {
      assert.ok(node.querySelector('.dot'));
    }
    assert.equal(node.querySelector('.nm').textContent, name);
    if (name === 'review') assert.ok(node.querySelector('[data-port]'), 'explicit tier pins carry the port marker');
    else assert.equal(node.querySelector('[data-port]'), null, 'wildcard-only cards keep no visible star port');
  }
  assert.equal(card.querySelector('[data-node="my-group"] .cnt').textContent, '1');
  assert.equal(card.querySelector('[data-node="ticket-impl"] .szl').dataset.tierIcon, 'large');
  const exception = card.querySelector('[data-node="review"] .pin[data-selector="small"]');
  assert.ok(exception.classList.contains('d-lead'));
  assert.ok(!exception.title, 'teeth carry no native title');
  card.querySelector('[data-node="review"]').dispatchEvent({type: 'pointerover', bubbles: true});
  assert.match(card.querySelector('.tr-tip dl').textContent, /@lead\.large/);
  assert.ok(card.querySelector('[data-node="opus-max"] .tag.warn.tr-warning'));
  assert.ok(card.querySelector('[data-node="dangling"] .unavail-mark'));
  assert.ok(card.querySelector('[data-node="review"].unavail'));
  assert.ok(card.querySelector('.wire.d-lead.exc'));
  assert.ok(card.querySelector('.wire.d-caller.dash'));
  assert.ok(card.querySelector('.wire.d-agy'));
});

test('stored pointer at a hidden packaged role keeps its raw label without dangling error or wire', async () => {
  // The backend omits hidden roles (deprecated implementer redirect) from the
  // card list but keeps them resolvable, so the edge is non-dangling and flagged
  // hidden_target.
  const {card, win, state} = await mountEditor({
    storedGlobal: {nodes: {legacy: {'*': 'implementer:*'}}},
    adjustView: v => {
      v.nodes = v.nodes.filter(n => n.name !== 'implementer');
      for (const n of v.nodes) for (const e of n.edges || []) {
        if (e.kind === 'node' && e.to === 'implementer') { e.dangling = false; e.hidden_target = true; }
      }
    }
  });
  const legacyCard = card.querySelector('[data-node="legacy"]');
  assert.ok(legacyCard, 'legacy card renders');
  assert.equal(card.querySelector('[data-node="implementer"]'), null, 'hidden role gets no card');
  assert.equal(legacyCard.querySelector('.unavail-mark'), null, 'hidden target is not a dangling error');
  const targets = Array.from(card.querySelectorAll('.wire')).map(w => w.dataset.target);
  assert.ok(!targets.some(t => t.endsWith(':implementer')), 'no wire into a hidden role');
  const node = win.WsTierModel.findNode(state.view, 'legacy');
  const edge = node.edges.find(e => e.selector === '*');
  assert.equal(win.WsTierModel.edgeTargetId(edge), 'hidden:implementer');
  assert.equal(win.WsTierGraph.directTargetText(node, edge), 'implementer');
});

const escape = win => win.dispatchEvent({type: 'keydown', key: 'Escape', preventDefault() {}, stopPropagation() {}});

test('destination legend removed; terminal hover previews, terminal click opens harness modal, wire pin and layered Escape still work', async () => {
  const {card, win} = await mountEditor({storedGlobal: {nodes: {review: {'*': 'codex.*'}}}});
  const legend = card.querySelector('.legend-bar');
  assert.equal(legend.hidden, true, 'legend row removed');
  assert.equal(card.querySelectorAll('.dlg[data-dest]').length, 0);
  const term = card.querySelector('[data-id="h:codex"]');
  assert.ok(term);
  assert.equal(card.querySelector('[data-harness-edit]'), null, 'no separate Depth-0 Edit button');
  term.dispatchEvent({type: 'mouseover', bubbles: true});
  assert.ok(card.querySelector('[data-node="review"]').classList.contains('lit'), 'hover previews connected edges');
  card.querySelector('.body').dispatchEvent({type: 'mouseleave'});
  const hit = card.querySelector('.whit[data-key]');
  assert.ok(hit);
  hit.dispatchEvent({type: 'mouseover', bubbles: true});
  const wire = () => card.querySelectorAll('.wire').find(w => w.dataset.key === hit.dataset.key);
  assert.ok(wire().classList.contains('lit'));
  hit.click();
  card.querySelector('.body').dispatchEvent({type: 'mouseleave'});
  assert.ok(wire().classList.contains('lit'), 'edge pin survives mouse departure');
  selectNode(card, 'review');
  escape(win);
  assert.ok(wire().classList.contains('lit'), 'first Escape leaves edge pin');
  escape(win);
  assert.equal(card.classList.contains('focusing'), false);
  card.querySelector('[data-id="h:codex"]').click();
  const dialog = card.querySelector('dialog.bm-dialog[open]');
  assert.ok(dialog, 'clicking Depth-0 harness card body opens Harness Mode');
  assert.equal(dialog.dataset.harnessMode, 'codex');
  dialog.dispatchEvent({type: 'keydown', key: 'Escape', bubbles: true});
  assert.equal(card.querySelector('dialog.bm-dialog[open]'), null);
});

for (const name of ['review', 'my-group', 'ticket-impl']) {
  test('unified Caller primary and bare bypass semantics for ' + name, async () => {
    const {card, previews} = await mountEditor({storedGlobal: {nodes: {'my-group': {}, [name]: {'*': 'codex.*'}}}});
    assert.equal(card.querySelectorAll('[data-id="caller"]').length, 1);
    assert.equal(card.querySelector('[data-id="@caller"]'), null);
    assert.ok(card.querySelector('[data-id="@lead"]'));
    selectNode(card, name);
    const target = card.querySelector('[data-tier-inspector] .prow select');
    assert.ok(target.options.some(o => o.value === 'caller:' && o.textContent === 'Caller'));
    assert.equal(target.options.some(o => ['none:', 'caller:@caller'].includes(o.value)), false);
    target.value = 'caller:';
    target.dispatchEvent({type: 'change'});
    await tick();
    let check = card.querySelector('[data-tier-bare-bypass="1"]');
    const locked = name === 'ticket-impl';
    assert.equal(check.checked, locked);
    assert.equal(check.disabled, locked);
    const pointer = () => previews.at(-1).value.nodes?.[name]?.['*'] || '';
    assert.equal(pointer(), locked ? '@caller.*' : '');
    if (locked) {
      assert.match(card.querySelector('.tr-bare-bypass-hint').textContent, /implement:\*/);
    } else {
      check.checked = true;
      check.dispatchEvent({type: 'change'});
      await tick();
      assert.equal(pointer(), '@caller.*');
      check = card.querySelector('[data-tier-bare-bypass="1"]');
      assert.equal(check.checked, true);
      check.checked = false;
      check.dispatchEvent({type: 'change'});
      await tick();
      assert.equal(pointer(), '');
      assert.equal(card.querySelector('[data-tier-bare-bypass="1"]').checked, false);
    }
  });
}

test('editing another selector preserves omitted and explicit caller/lead sizes verbatim', async () => {
  for (const pointer of ['', '@caller.*', '@caller.large', '@lead.*', '@lead.large']) {
    const original = pointer ? {'*': pointer} : {};
    const {card, previews, win} = await mountEditor({storedGlobal: {nodes: {'my-group': original}}});
    selectNode(card, 'my-group');
    const target = card.querySelector('[data-tier-inspector] .prow select');
    assert.equal(target.value, pointer.startsWith('@lead') ? 'lead:@lead' : 'caller:');
    const size = card.querySelectorAll('[data-tier-inspector] .prow select')[1];
    assert.equal(size.value, pointer.endsWith('.large') ? 'large' : '*');
    const exception = pickTier(card, 'small');
    for (const value of ['caller:@caller', 'lead:@lead']) assert.ok(exception.options.some(o => o.value === value));
    exception.value = 'lead:@lead';
    exception.dispatchEvent({type: 'change'});
    await tick();
    const excSize = card.querySelectorAll('[data-exception="small"] select')[1];
    excSize.value = 'large';
    excSize.dispatchEvent({type: 'change'});
    await tick();
    const saved = previews.at(-1).value.nodes['my-group'];
    assert.equal(saved['*'], original['*']);
    assert.equal(saved.small, '@lead.large');
    assert.equal(win.WsTierModel.encode(win.WsTierModel.decode(pointer, {nodes: [], bundles: []})), pointer);
    const callerSize = pickTier(card, 'medium');
    callerSize.value = 'caller:@caller';
    callerSize.dispatchEvent({type: 'change'});
    await tick();
    const pinSize = card.querySelectorAll('[data-exception="medium"] select')[1];
    pinSize.value = 'large';
    pinSize.dispatchEvent({type: 'change'});
    await tick();
    assert.equal(previews.at(-1).value.nodes['my-group'].medium, '@caller.large');
  }
});

for (const scope of ['global', 'project']) {
  test('dynamic surfaces suppress fallback models/unavailability while concrete routes remain inspectable: ' + scope, async () => {
    const routing = {nodes: {'implicit': {}, explicit: {'*': '@caller.*'}, lead: {'*': '@lead.*'},
      sink: {'*': 'partial'}, fixed: {'*': 'agy.*'}},
      bundles: {partial: {slots: {small: {harness: 'codex', model: 'fixed-small'}}}}};
    const {card, win} = await mountEditor({scope, unavailable: {claude: 'claude missing', agy: 'agy missing'},
      storedGlobal: routing});
    const neutral = text => assert.doesNotMatch(text, /claude(?:-model|-sonnet|\.)|fallback-model|claude missing/);
    assert.equal(card.querySelector('[data-id="caller"] .tsub').textContent, 'Caller (dynamic)');
    assert.equal(card.querySelector('[data-id="@lead"] .tsub').textContent, 'Root lead (@lead, dynamic)');
    for (const [name, label] of [['implicit', 'Caller (dynamic)'], ['explicit', 'Caller · bypass bare (@caller, dynamic)'],
      ['lead', 'Root lead (@lead, dynamic)'], ['sink', 'Caller default (dynamic)']]) {
      const node = card.querySelector(`[data-node="${name}"]`);
      assert.equal(node.classList.contains('unavail'), false, name);
      node.dispatchEvent({type: 'mouseover', bubbles: true});
      const tip = card.querySelector('.tr-tip');
      assert.equal(tip.hidden, false);
      assert.ok(tip.textContent.includes(label), tip.textContent);
      neutral(tip.textContent);
      neutral(card.querySelector('.trace').textContent);
      selectNode(card, name);
      neutral(card.querySelector('[data-tier-inspector]').textContent);
      escape(win);
    }
    const fixed = card.querySelector('[data-node="fixed"]');
    assert.ok(fixed.classList.contains('unavail'));
    assert.ok(fixed.classList.contains('d-agy'));
    fixed.dispatchEvent({type: 'mouseover', bubbles: true});
    assert.match(card.querySelector('.tr-tip').textContent, /agy-model.*agy missing/);
    card.querySelector('[data-bundle="partial"]').click();
    const sinks = card.querySelectorAll('dialog.bm-dialog[open] .tag.caller-pill');
    assert.ok(sinks.length);
    sinks.forEach(s => neutral(s.textContent));
    escape(win);
    card.querySelector('.tr-add-group').click();
    const form = card.querySelector('.grp-form');
    assert.equal(form.querySelector('.grp-target').options[0].textContent, 'Caller (dynamic)');
    neutral(form.querySelector('.grp-hint').textContent);
    if (scope === 'project') assert.equal(card.querySelector('[data-bare="large"] select').options[0].textContent, 'Follow caller (dynamic)');
  });
}

test('project bare-remapped implicit edges retain concrete destination/model/count and unavailable warning', async () => {
  const {card} = await mountEditor({scope: 'project', unavailable: {claude: 'claude missing', codex: 'codex missing'},
    storedProject: {bare: {small: 'codex.medium', medium: 'codex.medium', large: 'codex.medium', xlarge: 'codex.medium'}, nodes: {'remapped': {}, explicit: {'*': '@caller.*'}, lead: {'*': '@lead.*'}}}});
  const node = card.querySelector('[data-node="remapped"]');
  assert.ok(node.classList.contains('d-codex'));
  assert.ok(node.classList.contains('unavail'));
  assert.equal(node.dataset.tierUnavailable, 'codex');
  node.dispatchEvent({type: 'mouseover', bubbles: true});
  assert.match(card.querySelector('.tr-tip').textContent, /codex.medium.*codex-model/);
  assert.match(card.querySelector('.trace').textContent, /codex-model/);
  assert.equal(card.querySelector('.legend-bar').hidden, true);
  assert.equal(card.querySelectorAll('.dlg[data-dest]').length, 0);
  assert.ok(card.querySelector('[data-bare="large"].unavail'));
  for (const name of ['explicit', 'lead']) assert.equal(card.querySelector(`[data-node="${name}"]`).classList.contains('unavail'), false);
});

test('built-in group help includes child count and exception detail below its own column', async () => {
  const {card} = await mountEditor({storedGlobal: {nodes: {implement: {small: '@lead.large'}}}});
  const group = card.querySelector('[data-node="implement"]');
  group._rect = {left: 240, top: 80, bottom: 116, width: 232, height: 36};
  group.dispatchEvent({type: 'mouseover', bubbles: true});
  const tip = card.querySelector('.tr-tip');
  assert.equal(card.querySelector('.playbook-tip'), null);
  assert.equal(tip.hidden, false);
  assert.equal(tip.style.left, '254px');
  assert.equal(tip.style.top, '122px');
  assert.match(tip.querySelector('.tt-kind').textContent, /group/);
  assert.match(tip.textContent, /Child nodes1/);
  assert.match(tip.textContent, /@lead.large/);
  assert.match(tip.querySelector('.tt-route').textContent, /Caller \(dynamic\)/);
  assert.doesNotMatch(tip.textContent, /claude/);
});

test('one concrete project bare size colors its role while bypass and other sizes stay dynamic', async () => {
  const {card, win} = await mountEditor({scope: 'project', unavailable: {claude: 'claude missing', agy: 'agy missing'},
    storedProject: {bare: {large: 'agy.medium'}, nodes: {explicit: {'*': '@caller.large'}}}});
  const role = card.querySelector('[data-node="ticket-impl"]');
  assert.ok(role.classList.contains('d-agy'));
  assert.ok(role.classList.contains('unavail'));
  role.dispatchEvent({type: 'mouseover', bubbles: true});
  assert.match(card.querySelector('.tr-tip').textContent, /agy.medium.*agy-model/);
  assert.equal(card.querySelector('[data-node="worker-supervisor-alert"]').classList.contains('unavail'), false);
  assert.equal(card.querySelector('[data-node="explicit"]').classList.contains('unavail'), false);
  assert.ok(card.querySelector('[data-bare="large"].unavail'));
  assert.equal(card.querySelector('[data-bare="medium"]').classList.contains('unavail'), false);
  assert.equal(win.WsTierModel.isDynamicRoute({hops: [{via: 'caller_sink', to: 'claude.large'}]}), true);
});

test('drop previews stay harness-neutral for caller and empty-group fallthrough', async () => {
  const {win} = await mountEditor();
  const view = {harness: 'claude', max_hops: 8, nodes: [
    {name: 'source', kind: 'user', edges: [], inbound: [], defaults: {}, depth: 1},
    {name: 'empty', kind: 'user', edges: [{selector: '*', kind: 'caller', to: 'claude'}], inbound: [], defaults: {}, depth: 1}
  ]};
  for (const zone of ['caller', 'node:empty']) {
    const drop = win.WsTierModel.evalDrop(view, {type: 'node', name: 'source', selector: '*'}, zone);
    assert.equal(drop.ok, true);
    assert.match(drop.text, /caller/i);
    if (zone === 'caller') assert.match(drop.text, /dynamic/);
    assert.doesNotMatch(drop.text, /claude|codex|model/);
  }
});


const plain = value => JSON.parse(JSON.stringify(value));
const single = (model = 'model-a') => ({harness: 'codex', model, effort: 'high'});
const modal = f => {
  const dialog = f.card.querySelector('dialog.bm-dialog[open]');
  assert.ok(dialog, 'native bundle dialog is open');
  assert.equal(dialog.parentNode, f.card);
  assert.ok(dialog.matches('[open]'));
  return dialog;
};
const openBundle = (f, name) => {
  f.card.querySelector('[data-bundle-row="' + name + '"] .bm-name-btn').click();
  return modal(f);
};
const change = (node, value) => {
  assert.ok(node, 'control exists');
  node.value = value;
  node.dispatchEvent({type: 'input', bubbles: true});
  node.dispatchEvent({type: 'change', bubbles: true});
};
const rename = (f, name) => {
  const d = modal(f);
  if (!d.querySelector('.bm-name-input')) d.querySelector('.bm-rename-trigger').click();
  change(d.querySelector('.bm-name-input'), name);
};
const applyBundle = async f => {
  const button = modal(f).querySelector('.bm-apply-btn');
  assert.equal(button.disabled, false, button.title);
  button.click();
  await tick();
  assert.equal(f.card.querySelector('dialog.bm-dialog[open]'), null);
};
const SIZES = ['small', 'medium', 'large', 'xlarge'];
const rowNode = (f, size) => modal(f).querySelector('[data-editor-row="' + size + '"]');
const rowModels = f => SIZES.map(size => rowNode(f, size).querySelector('.tr-bundle-model')?.value ?? null);
const live = f => modal(f).querySelector('.bm-live').textContent;
const pressHandle = (f, size, key) => rowNode(f, size).querySelector('.bm-drag-handle').dispatchEvent({type: 'keydown', key, bubbles: true});
// Rows are 40px apart: row i spans 40i+20..40i+55, so gap g paints at 40g+16.
const rowCenter = size => 40 * SIZES.indexOf(size) + 37.5;
const startDrag = (f, size) => {
  SIZES.forEach((s, i) => { rowNode(f, s)._rect = {left: 0, right: 700, width: 700, top: 40 * i + 20, bottom: 40 * i + 55, height: 35}; });
  rowNode(f, size).querySelector('.bm-drag-handle').dispatchEvent({type: 'pointerdown', button: 0, pointerId: 1, clientY: rowCenter(size), bubbles: true});
};
const pointer = (f, type, clientY) => f.win.dispatchEvent({type, pointerId: 1, clientY});
const dragRow = (f, size, clientY) => {
  startDrag(f, size);
  pointer(f, 'pointermove', clientY);
  pointer(f, 'pointerup', clientY);
};
const saveRouting = async f => {
  const button = f.card.querySelector('.tr-save');
  assert.equal(button.disabled, false);
  button.click();
  await tick();
  await tick();
  assert.equal(f.saves.length, 1, 'one set request');
  return f.saves[0];
};

test('bundle matrix has seven columns, canonical badges and Edit/New entry points', async () => {
  const f = await mountEditor({storedGlobal: {bundles: {
    a: single(), partial: {slots: {small: single('small-model')}}
  }}});
  const matrix = f.card.querySelector('[data-bundle-matrix="global"]');
  assert.equal(matrix.querySelectorAll('th').length, 7);
  assert.equal(matrix.querySelector('[data-bundle-row="a"] td').parentNode.children[1].colSpan, 4);
  for (const selector of ['.hb.sm[data-h="codex"]', '.tag.bundle', '.tag.mine', '.tag.caller-pill']) {
    assert.ok(matrix.querySelector(selector), selector);
  }
  assert.ok(matrix.querySelectorAll('.tag').some(n => n.className === 'tag' && n.textContent === 'high'));
  const openers = [
    () => f.card.querySelector('[data-bundle-row="a"]').click(),
    ...['Enter', ' '].map(key => () => f.card.querySelector('[data-bundle-row="a"]').dispatchEvent({type: 'keydown', key, bubbles: true})),
    () => f.card.querySelector('[data-bundle-row="a"] .bm-act-btn').click()
  ];
  for (const open of openers) {
    open();
    assert.equal(modal(f).querySelector('.tr-bundle-model').value, 'model-a');
    assert.ok(modal(f).querySelector('.hb.sm[data-h="codex"]'));
    modal(f).querySelector('.bm-cancel-btn').click();
  }
  f.card.querySelector('.addb').click();
  assert.equal(modal(f).querySelector('.bm-name-input').value, '');
  assert.equal(modal(f).querySelector('.bm-apply-btn').disabled, true);
  assert.equal(f.card.querySelector('.bm-chip, .bm-effort-pill'), null);
  assert.equal(f.card.querySelector('[data-tier-inspector]'), null);
});

for (const operation of ['edit', 'add', 'rename']) {
  test('bundle ' + operation + ' Apply is exactly one atomic undo step and Undo restores everything', async () => {
    const initial = {bundles: {a: single()}, nodes: {review: {'*': 'a'}}};
    const f = await mountEditor({storedGlobal: initial});
    const s = f.state.scopes.global;
    const before = plain(s.cur);
    const undoLength = s.undo.length;
    if (operation === 'add') {
      f.card.querySelector('.addb').click();
      rename(f, 'fresh');
    } else {
      openBundle(f, 'a');
      if (operation === 'rename') rename(f, 'b');
    }
    change(modal(f).querySelector('.tr-bundle-model'), 'changed-model');
    assert.deepEqual(plain(s.cur), before, 'typing stays local');
    assert.equal(f.previews.length, 0, 'typing makes no preview request');
    await applyBundle(f);
    assert.equal(s.undo.length, undoLength + 1);
    const name = operation === 'add' ? 'fresh' : operation === 'rename' ? 'b' : 'a';
    assert.equal(s.cur.bundles[name].model, 'changed-model');
    if (operation === 'rename') {
      assert.equal(s.cur.nodes.review['*'], 'b');
      assert.deepEqual(plain(s.pendingRename), {from: 'a', to: 'b'});
    }
    f.card.querySelector('.tr-undo').click();
    await tick();
    assert.equal(s.undo.length, undoLength);
    assert.deepEqual(plain(s.cur), before);
    assert.equal(s.pendingRename, null);
  });
}

test('Cancel discards name, model, mode and row operations with zero draft or preview mutations', async () => {
  const f = await mountEditor({storedGlobal: {bundles: {a: single()}}});
  const s = f.state.scopes.global, before = plain(s.cur);
  openBundle(f, 'a');
  rename(f, 'changed');
  change(modal(f).querySelector('.tr-bundle-model'), 'unsaved-model');
  modal(f).querySelectorAll('.bm-mode-seg button')[1].click();
  rowNode(f, 'large').querySelector('.bm-row-copy').click();
  rowNode(f, 'small').querySelector('.bm-row-paste').click();
  pressHandle(f, 'small', 'ArrowDown');
  rowNode(f, 'large').querySelector('.bm-row-remove').click();
  assert.deepEqual(rowModels(f), [null, 'unsaved-model', null, null]);
  modal(f).querySelector('.bm-cancel-btn').click();
  assert.deepEqual(plain(s.cur), before);
  assert.equal(s.undo.length, 0);
  assert.equal(s.pendingRename, null);
  assert.equal(f.previews.length, 0);
  assert.equal(f.saves.length, 0);
  assert.equal(f.holdHandles.length, 0);
});

for (const chain of [['b'], ['b', 'c'], ['b', 'a']]) {
  test('staged saved rename ' + ['a', ...chain].join(' → ') + ' sends source-keyed value once', async () => {
    // Bare is included here to exercise save inversion on both pointer maps.
    const initial = {bundles: {a: single()}, nodes: {review: {'*': 'a', small: 'a:large'}}, bare: {medium: 'a:small'}};
    const f = await mountEditor({storedGlobal: initial});
    let name = 'a';
    for (const next of chain) {
      openBundle(f, name);
      rename(f, next);
      await applyBundle(f);
      name = next;
      assert.equal(f.state.scopes.global.cur.nodes.review['*'], name);
      assert.equal(f.state.scopes.global.cur.nodes.review.small, name + ':large');
      assert.equal(f.state.scopes.global.cur.bare.medium, name + ':small');
    }
    // Back-to-source is unchanged, so Save is normally disabled; edit a field
    // to make a real save observable without a pending rename.
    if (name === 'a') {
      assert.equal(f.state.scopes.global.pendingRename, null);
      openBundle(f, 'a');
      change(modal(f).querySelector('.tr-bundle-model'), 'updated');
      await applyBundle(f);
    }
    const request = await saveRouting(f);
    assert.deepEqual(Object.keys(request.value.bundles), ['a']);
    assert.deepEqual(request.value.nodes, initial.nodes);
    assert.deepEqual(request.value.bare, initial.bare);
    if (name === 'a') assert.equal(Object.hasOwn(request, 'bundle_rename'), false);
    else assert.deepEqual(request.bundle_rename, {from: 'a', to: name});
    assert.equal(f.state.scopes.global.pendingRename, null);
    assert.equal(f.state.scopes.global.cur.bundles[name].model, name === 'a' ? 'updated' : 'model-a');
  });
}

test('pending rename refuses another saved rename and reserves source for Add, Clone and draft-new rename', async () => {
  const f = await mountEditor({storedGlobal: {bundles: {a: single(), other: single()}}});
  openBundle(f, 'a');
  rename(f, 'b');
  await applyBundle(f);
  const refused = () => {
    const d = modal(f);
    assert.equal(d.querySelector('.bm-apply-btn').disabled, true);
    assert.match(d.querySelector('.bm-name-err').textContent, /save.*first/i);
    assert.equal(f.saves.length, 0);
    d.querySelector('.bm-cancel-btn').click();
  };
  openBundle(f, 'other');
  rename(f, 'another');
  refused();
  f.card.querySelector('.addb').click();
  rename(f, 'a');
  refused();
  f.card.querySelectorAll('[data-bundle-row="other"] .bm-act-btn')[1].click();
  rename(f, 'a');
  refused();
  f.card.querySelector('.addb').click();
  rename(f, 'draft-new');
  change(modal(f).querySelector('.tr-bundle-model'), 'new-model');
  await applyBundle(f);
  openBundle(f, 'draft-new');
  rename(f, 'a');
  refused();
  openBundle(f, 'b');
  rename(f, 'a');
  assert.equal(modal(f).querySelector('.bm-apply-btn').disabled, false, 'renamed bundle can reclaim source');
  await applyBundle(f);
  assert.equal(f.state.scopes.global.pendingRename, null);
  assert.ok(f.state.scopes.global.cur.bundles.a);
});

test('hold-to-delete renamed bundle drops pending rename and never confirms automatically', async () => {
  const f = await mountEditor({storedGlobal: {bundles: {a: single(), other: single()}}});
  openBundle(f, 'a');
  rename(f, 'b');
  await applyBundle(f);
  openBundle(f, 'b');
  const del = modal(f).querySelector('.tr-delete');
  assert.equal(f.holdHandles.length, 1);
  await tick();
  del.click();
  assert.ok(f.state.scopes.global.cur.bundles.b, 'ordinary click never confirms a hold');
  del._holdConfirm.cancel('early-release');
  assert.ok(f.state.scopes.global.cur.bundles.b);
  del.disabled = true;
  del._holdConfirm.confirm();
  assert.ok(f.state.scopes.global.cur.bundles.b, 'stub respects disabled');
  del.disabled = false;
  del._holdConfirm.confirm();
  await tick();
  assert.equal(f.state.scopes.global.cur.bundles.b, undefined);
  assert.equal(f.state.scopes.global.pendingRename, null);
  assert.equal(f.holdHandles.length, 0);
  const request = await saveRouting(f);
  assert.equal(Object.hasOwn(request, 'bundle_rename'), false);
  assert.deepEqual(Object.keys(request.value.bundles), ['other']);
});

for (const typedName of ['typed-name', '']) {
  test('Clone carries unapplied model and typed name (or original fallback): ' + typedName, async () => {
    const f = await mountEditor({storedGlobal: {bundles: {a: single()}}});
    openBundle(f, 'a');
    rename(f, typedName);
    change(modal(f).querySelector('.tr-bundle-model'), 'cloned-edit');
    modal(f).querySelector('.bm-clone-btn').click();
    assert.equal(modal(f).querySelector('.bm-name-input').value, (typedName || 'a') + '-copy');
    assert.equal(modal(f).querySelector('.tr-bundle-model').value, 'cloned-edit');
    assert.equal(f.state.scopes.global.cur.bundles.a.model, 'model-a');
    assert.equal(f.previews.length, 0);
    await applyBundle(f);
    assert.equal(f.state.scopes.global.cur.bundles[(typedName || 'a') + '-copy'].model, 'cloned-edit');
    assert.equal(f.state.scopes.global.cur.bundles.a.model, 'model-a');
    assert.equal(f.state.scopes.global.undo.length, 1);
    assert.equal(f.state.scopes.global.pendingRename, null);
  });
}

test('Escape closes combobox, badge popover, inline rename, then modal while graph pin and draft undo stay inert', async () => {
  const f = await mountEditor({choices: {harnesses: [{harness: 'codex', models: [{id: 'model-a'}, {id: 'new-model'}]}]}, badges: {},
    storedGlobal: {bundles: {a: {slots: {large: single()}}}}});
  // Give Ctrl+Z a real page edit it would undo if the window guard were missing.
  f.card.querySelector('.tr-add-group').click();
  const form = f.card.querySelector('.grp-form');
  form.querySelector('input').value = 'draft-group';
  form.dispatchEvent({type: 'submit', bubbles: true});
  await tick();
  const pinned = plain(f.state.pinDest), before = plain(f.state.scopes.global.cur);
  assert.equal(pinned, null, 'destination pinning removed');
  openBundle(f, 'a');
  rename(f, 'unapplied-rename');
  const d = modal(f);
  const key = (target, key, extra = {}) => target.dispatchEvent({type: 'keydown', key, bubbles: true, ...extra});
  const chip = rowNode(f, 'large').querySelector('.bm-tier-badge-chip');
  chip.click();
  assert.ok(d.querySelector('.bm-tier-badge-pop').parentNode === d, 'badge popover lives in top layer');
  assert.equal(chip.getAttribute('aria-expanded'), 'true');
  d.querySelector('.bm-model-wrap .scb-btn').click();
  await tick();
  const popup = d.querySelector('.ws-model-pop');
  assert.ok(popup);
  assert.ok(f.win.WsModelPicker.owns(d, popup.querySelector('.ws-model-list')), 'dialog owns its portaled picker');
  assert.equal(f.win.WsModelPicker.owns(d, f.doc.body), false);
  assert.equal(key(d.querySelector('.tr-bundle-model'), 'Escape'), false, 'Escape default prevented');
  assert.equal(f.win.WsSettingsCombobox.closeActive(), false, 'first Escape closed popup');
  assert.ok(d.querySelector('.bm-tier-badge-pop'));
  key(d.querySelector('.bm-name-input'), 'Escape');
  assert.equal(d.querySelectorAll('.bm-tier-badge-pop').length, 0);
  assert.equal(chip.getAttribute('aria-expanded'), 'false');
  assert.ok(f.doc.activeElement === chip, 'focus returns to the badge chip');
  assert.ok(d.querySelector('.bm-name-input'));
  key(d.querySelector('.bm-name-input'), 'Escape');
  assert.equal(d.querySelector('.bm-name-input'), null);
  assert.equal(d.querySelector('.bm-modal-title').textContent, 'a');
  key(d.querySelector('.tr-bundle-model'), 'z', {ctrlKey: true});
  assert.deepEqual(plain(f.state.scopes.global.cur), before);
  assert.equal(f.state.scopes.global.undo.length, 1);
  assert.deepEqual(plain(f.state.pinDest), pinned);
  key(d.querySelector('.tr-bundle-model'), 'Escape');
  assert.equal(f.card.querySelector('dialog.bm-dialog[open]'), null);
  assert.equal(d.matches('[open]'), false);
  assert.deepEqual(plain(f.state.pinDest), pinned);
  assert.deepEqual(plain(f.state.scopes.global.cur), before);
});

test('Edit-in-Global landing opens native modal directly and consumes intent', async () => {
  const f = await mountEditor({storedGlobal: {bundles: {a: single()}},
    sessionStorageSeed: {'ws.settings.tierEditBundle': 'a'}});
  assert.equal(modal(f).querySelector('.bm-modal-title').textContent, 'a');
  assert.equal(f.card.querySelector('[data-tier-inspector]'), null);
  assert.equal(f.sessionStorage.getItem('ws.settings.tierEditBundle'), null);
});

test('retired pi is selected only for stored pi slots, never offered on non-pi slots', async () => {
  const f = await mountEditor({storedGlobal: {bundles: {a: {slots: {
    small: {harness: 'pi', model: 'old-model'}, large: single()
  }}}}});
  openBundle(f, 'a');
  const retired = modal(f).querySelector('[data-editor-row="small"] select');
  assert.equal(retired.value, 'pi');
  assert.equal(retired.options.find(o => o.value === 'pi').textContent, 'pi (retired → werk)');
  assert.equal(modal(f).querySelector('[data-editor-row="large"] select').options.some(o => o.value === 'pi'), false);
});

test('matrix Refs uses its own hover/focus tooltip and leaves graph route tooltip intact', async () => {
  const f = await mountEditor({storedGlobal: {bundles: {a: single()}, nodes: {review: {'*': 'a'}}}});
  const graphTip = f.card.querySelector('.tr-tip');
  const pill = f.card.querySelector('[data-bundle-row="a"] .bm-refs-pill');
  assert.equal(pill.textContent, '1');
  for (const [show, hide] of [['mouseenter', 'mouseleave'], ['focus', 'blur']]) {
    pill.dispatchEvent({type: show});
    const tip = f.card.querySelector('.bm-refs-tip');
    assert.equal(tip.hidden, false);
    assert.match(tip.textContent, /review/);
    assert.equal(f.card.querySelector('.tr-tip'), graphTip);
    assert.equal(graphTip.hidden, true);
    pill.dispatchEvent({type: hide});
    assert.equal(tip.hidden, true);
  }
});

test('dialog fixture dispatches capture before bubble, supports prevention, stopPropagation and close', async () => {
  const f = await mountEditor();
  f.card.querySelector('.addb').click();
  const d = modal(f), input = d.querySelector('input'), order = [];
  for (const [name, target] of [['window', f.win], ['dialog', d], ['input', input]]) {
    target.addEventListener('probe', () => order.push(name + ':capture'), true);
    target.addEventListener('probe', () => order.push(name + ':bubble'));
  }
  input.dispatchEvent({type: 'probe', bubbles: true});
  assert.deepEqual(order, ['window:capture', 'dialog:capture', 'input:capture', 'input:bubble', 'dialog:bubble', 'window:bubble']);
  let parentReceived = false, closed = false;
  d.addEventListener('blocked', () => { parentReceived = true; });
  input.addEventListener('blocked', e => { e.preventDefault(); e.stopPropagation(); });
  assert.equal(input.dispatchEvent({type: 'blocked', bubbles: true}), false);
  assert.equal(parentReceived, false);
  d.addEventListener('close', () => { closed = true; });
  d.querySelector('.bm-cancel-btn').click();
  assert.equal(closed, true);
  assert.equal(d.open, false);
  assert.equal(d.attrs.open, undefined);
});


for (const action of ['discard', 'reset']) {
  test('pending rename participates in ' + action + ' and its Undo', async () => {
    const initial = {bundles: {a: single()}, nodes: {review: {'*': 'a'}}};
    const f = await mountEditor({storedGlobal: initial});
    openBundle(f, 'a');
    rename(f, 'b');
    await applyBundle(f);
    f.card.querySelector(action === 'discard' ? '.tr-discard' : '.reset-scope').click();
    await tick();
    if (action === 'discard') {
      assert.equal(f.state.scopes.global.pendingRename, null);
      assert.deepEqual(plain(f.state.scopes.global.cur), initial);
    } else {
      assert.deepEqual(plain(f.state.scopes.global.pendingRename), {from: 'a', to: 'b'}, 'surviving custom bundle keeps its staged rename');
      assert.deepEqual(plain(f.state.scopes.global.cur), {bundles: {b: single()}}, 'routes clear, renamed bundle stays');
    }
    f.card.querySelector('.tr-undo').click();
    await tick();
    assert.deepEqual(plain(f.state.scopes.global.pendingRename), {from: 'a', to: 'b'});
    assert.ok(f.state.scopes.global.cur.bundles.b);
    f.card.querySelector('.reset-scope').click();
    await tick();
    const request = await saveRouting(f);
    assert.deepEqual(request.bundle_rename, {from: 'a', to: 'b'});
    assert.ok(request.value.bundles.a, 'inverted payload restores the source key');
    assert.equal(request.value.bundles.b, undefined);
    assert.equal(request.value.nodes, undefined, 'routes are cleared');
    assert.equal(f.state.scopes.global.saved.bundles.b.model, 'model-a', 'final name after reload');
    assert.equal(f.state.scopes.global.saved.bundles.a, undefined);
    assert.equal(f.state.scopes.global.pendingRename, null);
    assert.equal(f.card.querySelector('[data-tier-reset="global"]').disabled, true, 'retained bundle alone is not reset-eligible');
  });
}

test('row Copy, Paste, Remove and arrow keys edit locally before one atomic Apply', async () => {
  const initial = {bundles: {a: {slots: {
    small: {harness: 'codex', model: 'source', effort: 'low'},
    large: {harness: 'codex', model: 'third', effort: 'high'}
  }}}};
  const f = await mountEditor({storedGlobal: initial,
    choices: {harnesses: [{harness: 'codex', models: [{id: 'source', efforts: ['low', 'high']}]}]}});
  openBundle(f, 'a');
  await tick();
  const button = (size, name) => rowNode(f, size).querySelector('.bm-row-' + name);
  for (const size of SIZES) {
    for (const name of ['copy', 'paste', 'remove']) assert.ok(button(size, name).getAttribute('aria-label') || button(size, name).title, size + ' ' + name + ' is named');
    assert.equal(button(size, 'paste').disabled, true, 'nothing copied yet');
    assert.equal(button(size, 'copy').disabled, size === 'medium' || size === 'xlarge', size + ' copy');
    assert.equal(button(size, 'remove').disabled, size === 'medium' || size === 'xlarge', size + ' remove');
  }
  button('small', 'copy').click();
  assert.match(live(f), /^Copied S\.$/);
  assert.equal(button('xlarge', 'paste').disabled, false, 'an unset row accepts a paste');
  button('xlarge', 'paste').click();
  assert.deepEqual(rowModels(f), ['source', null, 'third', 'source']);
  assert.equal(rowNode(f, 'xlarge').querySelector('.tr-bundle-effort').value, 'low', 'effort travels with the row');
  assert.match(live(f), /^Pasted into XL\.$/);
  change(rowNode(f, 'xlarge').querySelector('.tr-bundle-model'), 'edited');
  assert.equal(rowModels(f)[0], 'source', 'the pasted row is a copy');
  button('large', 'paste').click();
  assert.deepEqual(rowModels(f), ['source', null, 'source', 'edited'], 'the clipboard keeps the copied value');
  button('small', 'remove').click();
  assert.deepEqual(rowModels(f), [null, null, 'source', 'edited']);
  assert.ok(rowNode(f, 'small').querySelector('.tag.caller-pill'));
  assert.ok(f.doc.activeElement === rowNode(f, 'small').querySelector('.bm-assign-btn'));
  assert.deepEqual(plain(f.state.scopes.global.cur), initial);
  assert.equal(f.previews.length, 0);
  await applyBundle(f);
  assert.equal(f.state.scopes.global.undo.length, 1);
  assert.deepEqual(plain(f.state.scopes.global.cur.bundles.a.slots), {
    large: {harness: 'codex', model: 'source', effort: 'low'}, xlarge: {harness: 'codex', model: 'edited', effort: 'low'}
  });
  openBundle(f, 'a');
  assert.equal(button('small', 'paste').disabled, true, 'the clipboard ends with the dialog');
});

test('dragging a row inserts it at the marked gap in both directions and never swaps', async () => {
  const f = await mountEditor({storedGlobal: {bundles: {a: {slots: {small: single('s'), medium: single('m'), large: single('l')}}}}});
  openBundle(f, 'a');
  const marker = () => modal(f).querySelector('.bm-drop-marker');
  startDrag(f, 'small');
  assert.ok(!marker(), 'a press alone is not a drag');
  pointer(f, 'pointermove', rowCenter('small') + 2);
  assert.ok(!marker(), 'small movement is not a drag');
  pointer(f, 'pointermove', rowCenter('small') + 10);
  assert.equal(marker().hidden, true, 'the row\'s own gap shows no marker');
  assert.ok(rowNode(f, 'small').classList.contains('is-dragging'));
  pointer(f, 'pointermove', rowCenter('medium') + 5);
  assert.equal(marker().hidden, false);
  assert.equal(marker().style.top, '96px', 'between medium and large');
  pointer(f, 'pointermove', rowCenter('xlarge') + 30);
  assert.equal(marker().style.top, '176px', 'after the last row');
  pointer(f, 'pointermove', rowCenter('large') + 5);
  pointer(f, 'pointerup', rowCenter('large') + 5);
  assert.deepEqual(rowModels(f), ['m', 'l', 's', null], 'the rows in between shift up');
  assert.equal(live(f), 'Moved S to L.');
  assert.ok(!marker());
  // A drop that ends over the backdrop clicks the dialog; only a new press may close it.
  const d = modal(f);
  d.dispatchEvent({type: 'click', bubbles: true});
  assert.equal(d.open, true);
  dragRow(f, 'xlarge', rowCenter('small') - 10);
  assert.deepEqual(rowModels(f), [null, 'm', 'l', 's'], 'an unset row moves as a gap and the rest shift down');
  dragRow(f, 'xlarge', rowCenter('medium') - 5);
  assert.deepEqual(rowModels(f), [null, 's', 'm', 'l']);
  dragRow(f, 'medium', rowCenter('medium') + 10);
  assert.deepEqual(rowModels(f), [null, 's', 'm', 'l'], 'a drop on its own gap changes nothing');
  startDrag(f, 'medium');
  pointer(f, 'pointermove', rowCenter('xlarge') + 30);
  d.dispatchEvent({type: 'keydown', key: 'Escape', bubbles: true});
  pointer(f, 'pointerup', rowCenter('xlarge') + 30);
  assert.deepEqual(rowModels(f), [null, 's', 'm', 'l'], 'Escape cancels the drag');
  assert.equal(live(f), 'Move cancelled.');
  assert.equal(d.open, true, 'Escape stops at the drag');
  assert.equal(d.classList.contains('is-row-dragging'), false);
  startDrag(f, 'medium');
  pointer(f, 'pointermove', rowCenter('xlarge') + 30);
  pointer(f, 'pointercancel', 0);
  assert.deepEqual(rowModels(f), [null, 's', 'm', 'l']);
  await applyBundle(f);
  assert.equal(f.state.scopes.global.undo.length, 1);
  assert.deepEqual(plain(f.state.scopes.global.cur.bundles.a.slots), {medium: single('s'), large: single('m'), xlarge: single('l')});
});

test('the row handle moves with arrow keys, Home and End, keeps focus and announces the move', async () => {
  const f = await mountEditor({storedGlobal: {bundles: {a: {slots: {small: single('s'), medium: single('m'), large: single('l')}}}}});
  openBundle(f, 'a');
  const focused = size => assert.ok(f.doc.activeElement === rowNode(f, size).querySelector('.bm-drag-handle'), 'focus follows the row to ' + size);
  const region = modal(f).querySelector('.bm-live');
  assert.equal(region.getAttribute('aria-live'), 'polite');
  assert.equal(pressHandle(f, 'small', 'ArrowDown'), false, 'the key does not scroll the dialog');
  assert.deepEqual(rowModels(f), ['m', 's', 'l', null]);
  assert.equal(live(f), 'Moved S to M.');
  focused('medium');
  pressHandle(f, 'medium', 'End');
  assert.deepEqual(rowModels(f), ['m', 'l', null, 's']);
  focused('xlarge');
  pressHandle(f, 'xlarge', 'ArrowDown');
  assert.deepEqual(rowModels(f), ['m', 'l', null, 's'], 'the last row stays put');
  pressHandle(f, 'xlarge', 'ArrowUp');
  pressHandle(f, 'large', 'Home');
  assert.deepEqual(rowModels(f), ['s', 'm', 'l', null]);
  focused('small');
  assert.ok(modal(f).querySelector('.bm-live') === region, 'the live region survives the redraw');
  assert.equal(region.textContent, 'Moved L to S.');
});

test('reserved pin names are refused for new and renamed bundles while a fallback bundle keeps its own', async () => {
  const f = await mountEditor({storedGlobal: {bundles: {a: single(), 'ws-pin-team': {slots: {large: single()}}}}});
  const refused = () => {
    assert.equal(modal(f).querySelector('.bm-apply-btn').disabled, true);
    assert.equal(modal(f).querySelector('.bm-name-err').textContent, 'Names starting with ws-pin- are reserved. Pick another name.');
    modal(f).querySelector('.bm-cancel-btn').click();
  };
  f.card.querySelector('.addb').click();
  change(modal(f).querySelector('.tr-bundle-model'), 'new-model');
  rename(f, 'ws-pin-mine');
  refused();
  openBundle(f, 'a');
  rename(f, 'ws-pin-mine');
  refused();
  openBundle(f, 'ws-pin-team');
  modal(f).querySelector('.bm-clone-btn').click();
  assert.equal(modal(f).querySelector('.bm-name-input').value, 'pin-team-copy');
  assert.equal(modal(f).querySelector('.bm-apply-btn').disabled, false);
  modal(f).querySelector('.bm-cancel-btn').click();
  openBundle(f, 'ws-pin-team');
  change(modal(f).querySelector('.tr-bundle-model'), 'updated');
  await applyBundle(f);
  const request = await saveRouting(f);
  assert.equal(request.value.bundles['ws-pin-team'].slots.large.model, 'updated');
  assert.equal(Object.hasOwn(request, 'bundle_rename'), false);
});

test('buildSlotControls reports commit false only while a model is being typed', async () => {
  const f = await mountEditor();
  const slot = {harness: 'codex', provider: '', model: '', effort: ''}, calls = [];
  const ctrls = f.win.WsTierBundleModal.buildSlotControls(slot, {onChange: info => {
    assert.ok(info.slot === slot);
    calls.push([info.commit, info.needsRebuild]);
  }});
  ctrls.modelInput.value = 'mod';
  ctrls.modelInput.dispatchEvent({type: 'input', bubbles: true});
  ctrls.modelInput.dispatchEvent({type: 'change', bubbles: true});
  ctrls.effortSel.dispatchEvent({type: 'change', bubbles: true});
  ctrls.harnessSel.value = 'werk';
  ctrls.harnessSel.dispatchEvent({type: 'change', bubbles: true});
  ctrls.providerSel.dispatchEvent({type: 'change', bubbles: true});
  assert.deepEqual(calls, [[false, false], [true, false], [true, false], [true, true], [true, false]]);
});

for (const configured of [['small', 'large'], ['small', 'medium']]) {
  test('multi to single confirmation preselects configured large or first tier: ' + configured.join(','), async () => {
    const slots = Object.fromEntries(configured.map(size => [size, single(size + '-model')]));
    const f = await mountEditor({storedGlobal: {bundles: {a: {slots}}}});
    openBundle(f, 'a');
    modal(f).querySelectorAll('.bm-mode-seg button')[0].click();
    const banner = modal(f).querySelector('.bm-inline-confirm');
    assert.equal(banner.hidden, false);
    const kept = configured.includes('large') ? 'large' : 'small';
    assert.equal(banner.querySelectorAll('input').find(n => n.checked).value, kept);
    banner.querySelector('.bm-confirm-acts .pri').click();
    assert.equal(modal(f).querySelector('.tr-bundle-model').value, kept + '-model');
    modal(f).querySelectorAll('.bm-mode-seg button')[1].click();
    assert.equal(modal(f).querySelector('[data-editor-row="large"] .tr-bundle-model').value, kept + '-model');
    assert.equal(modal(f).querySelectorAll('.tr-bundle-model').length, 1, 'single seeds only large');
    await applyBundle(f);
    assert.deepEqual(Object.keys(f.state.scopes.global.cur.bundles.a.slots), ['large']);
  });
}

test('Add Group reserves staged bundle rename source until Save clears pendingRename', async () => {
  const f = await mountEditor({storedGlobal: {bundles: {a: single()}, nodes: {review: {'*': 'a'}}}});
  openBundle(f, 'a');
  rename(f, 'b');
  await applyBundle(f);
  assert.deepEqual(plain(f.state.scopes.global.pendingRename), {from: 'a', to: 'b'});

  // Open Add Group and try to reuse staged rename source "a".
  f.card.querySelector('.tr-add-group').click();
  const form = f.card.querySelector('[data-tier-inspector="newgroup"] .grp-form');
  assert.ok(form, 'newgroup form rendered');
  const inp = form.querySelector('input');
  inp.value = 'a';
  form.dispatchEvent({type: 'submit', bubbles: true});
  await tick();
  assert.match(form.querySelector('.grp-err').textContent, /reserved by a pending rename/i);
  assert.equal(f.state.scopes.global.cur.nodes.a, undefined, 'colliding group rejected before save');

  // A non-colliding group name succeeds and produces a collision-free inverted save payload.
  inp.value = 'post-rename-group';
  form.dispatchEvent({type: 'submit', bubbles: true});
  await tick();
  assert.ok(f.state.scopes.global.cur.nodes['post-rename-group'], 'distinct group added');

  const req = await saveRouting(f);
  assert.deepEqual(plain(req.bundle_rename), {from: 'a', to: 'b'});
  assert.ok(req.value.bundles.a, 'save payload restores source bundle key a');
  assert.equal(req.value.bundles.b, undefined);
  assert.equal(req.value.nodes.a, undefined, 'save payload has no node/bundle collision on a');
  assert.ok(req.value.nodes['post-rename-group']);
  assert.equal(f.state.scopes.global.pendingRename, null, 'pendingRename cleared after Save');

  // Once Save completes, "a" is free for a new group.
  f.card.querySelector('.tr-add-group').click();
  const afterForm = f.card.querySelector('[data-tier-inspector="newgroup"] .grp-form');
  afterForm.querySelector('input').value = 'a';
  afterForm.dispatchEvent({type: 'submit', bubbles: true});
  await tick();
  assert.ok(f.state.scopes.global.cur.nodes.a, 'source name usable after Save completes rename');
});

// ---- inspector: size exception switch, Tier/Concrete pointers
const PIN = /^ws-pin-[a-z0-9]{8}$/;
const opus = {harness: 'claude', model: 'opus', effort: 'high'};
const draft = f => plain(f.state.scopes.global.cur) || {};
const untouched = (f, label) => {
  assert.equal(f.previews.length, 0, label + ': no draft edit');
  assert.equal(f.state.scopes.global.undo.length, 0, label + ': nothing to undo');
};
const pressed = (f, selector) => ['follow', 'tier', 'concrete'].filter(mode => control(f.card, selector + ':mode-' + mode)?.getAttribute('aria-pressed') === 'true');
const type = (f, selector, model) => {
  const input = control(f.card, selector + ':model');
  input.value = model;
  input.dispatchEvent({type: 'input', bubbles: true});
  return input;
};
// authorPin enters a whole concrete model the way a user does.
const authorPin = async (f, selector, slot) => {
  control(f.card, selector + ':mode-concrete').click();
  change(control(f.card, selector + ':harness'), slot.harness);
  change(control(f.card, selector + ':model'), slot.model);
  await tick();
  if (slot.effort) { change(control(f.card, selector + ':effort'), slot.effort); await tick(); }
};
// rerenderHeader refreshes header controls from live state without editing the draft.
const rerenderHeader = async f => {
  f.card.querySelector('[data-tier-reload-models="1"]').click();
  await tick();
  await tick();
};

test('size exceptions wait behind an off switch, open without writing and ignore packaged size defaults', async () => {
  const f = await mountEditor({storedGlobal: {nodes: {review: {'*': 'codex.*'}}}});
  const role = f.state.view.nodes.find(n => n.name === 'ticket-impl');
  role.pointers.small = role.defaults.small = 'claude.small';
  for (const name of ['review', 'ticket-impl']) {
    selectNode(f.card, name);
    const toggle = exceptionSwitch(f.card);
    assert.equal(toggle.tagName, 'BUTTON');
    assert.equal(toggle.getAttribute('role'), 'switch');
    assert.equal(toggle.getAttribute('aria-label'), enTable['js.settings.tier_routing.exceptions']);
    assert.equal(toggle.getAttribute('aria-checked'), 'false', name + ' stores no exception');
    assert.equal(f.card.querySelectorAll('[data-exception]').length, 0);
    toggle.click();
    assert.equal(exceptionSwitch(f.card).getAttribute('aria-checked'), 'true');
    assert.deepEqual(f.card.querySelectorAll('[data-exception]').map(r => r.dataset.exception), SIZES);
    assert.deepEqual(pressed(f, 'small'), [name === 'review' ? 'follow' : 'tier'], 'a packaged pointer shows as it resolves');
    assert.deepEqual(pressed(f, 'medium'), ['follow']);
    exceptionSwitch(f.card).click();
    assert.equal(exceptionSwitch(f.card).getAttribute('aria-checked'), 'false', 'nothing stored closes at once');
    assert.equal(f.card.querySelector('.tr-exc-confirm').hidden, true);
    assert.equal(f.card.querySelectorAll('[data-exception]').length, 0);
  }
  untouched(f, 'switch');
});

test('turning off stored exceptions asks first, then clears them as one undoable edit', async () => {
  const stored = {nodes: {review: {'*': 'codex.*', small: 'claude.small', large: '@lead.*'}}};
  const f = await mountEditor({storedGlobal: stored});
  selectNode(f.card, 'review');
  assert.equal(exceptionSwitch(f.card).getAttribute('aria-checked'), 'true', 'stored exceptions keep the switch on');
  const banner = () => f.card.querySelector('.tr-exc-confirm');
  exceptionSwitch(f.card).click();
  assert.equal(banner().hidden, false);
  assert.match(banner().textContent, /S, L/);
  // Compared as booleans: printing two cyclic DOM trees on failure never ends.
  assert.ok(f.doc.activeElement === control(f.card, 'exc:cancel'), 'the safe answer takes focus');
  control(f.card, 'exc:cancel').click();
  assert.equal(banner().hidden, true);
  assert.ok(f.doc.activeElement === exceptionSwitch(f.card), 'cancel returns to the switch');
  untouched(f, 'cancel');

  exceptionSwitch(f.card).click();
  control(f.card, 'exc:clear').click();
  await tick();
  assert.deepEqual(draft(f), {nodes: {review: {'*': 'codex.*'}}});
  assert.equal(f.state.scopes.global.undo.length, 1);
  assert.equal(exceptionSwitch(f.card).getAttribute('aria-checked'), 'false');
  assert.ok(f.doc.activeElement === exceptionSwitch(f.card), 'focus lands on the switch that replaced the banner');
  f.card.querySelector('.tr-undo').click();
  await tick();
  assert.deepEqual(draft(f), stored);
  assert.equal(exceptionSwitch(f.card).getAttribute('aria-checked'), 'true');
});

test('mode picks and incomplete concrete input write nothing and survive rebuilds and node changes', async () => {
  const f = await mountEditor({storedGlobal: {nodes: {review: {'*': 'codex.*'}, explore: {'*': 'codex.*'}}}});
  selectNode(f.card, 'review');
  assert.deepEqual(pressed(f, '*'), ['tier']);
  assert.ok(!control(f.card, '*:mode-follow'), 'only a size can follow the default');
  control(f.card, '*:mode-concrete').click();
  assert.deepEqual(pressed(f, '*'), ['concrete']);
  pickTier(f.card, 'small');
  control(f.card, 'medium:mode-concrete').click();
  assert.deepEqual([pressed(f, 'small'), pressed(f, 'medium'), pressed(f, 'large')], [['tier'], ['concrete'], ['follow']], 'each pointer has its own mode');
  change(control(f.card, '*:harness'), 'claude');
  assert.equal(f.card.querySelector('.tr-row-msg').hidden, false, 'a harness alone is not complete');
  change(control(f.card, 'medium:harness'), 'codex');
  assert.match(f.card.querySelector('[data-exception="medium"] .tr-row-msg').textContent, /Not applied until complete/);
  untouched(f, 'incomplete input');

  selectNode(f.card, 'explore');
  assert.deepEqual(pressed(f, '*'), ['tier'], 'a held choice belongs to one pointer');
  untouched(f, 'selecting a node');
  selectNode(f.card, 'review');
  assert.equal(control(f.card, 'medium:harness').value, 'codex');
  assert.equal(control(f.card, 'medium:model').value, '');
  assert.deepEqual(pressed(f, 'small'), ['tier']);
  untouched(f, 'returning to the node');

  change(control(f.card, 'medium:model'), 'gpt-5.5');
  await tick();
  assert.equal(f.state.scopes.global.undo.length, 1, 'completing it is one edit');
  const name = draft(f).nodes.review.medium;
  assert.match(name, PIN);
  assert.deepEqual(draft(f), {
    nodes: {review: {'*': 'codex.*', medium: name}, explore: {'*': 'codex.*'}},
    bundles: {[name]: {harness: 'codex', model: 'gpt-5.5'}}
  });
  assert.deepEqual(pressed(f, 'small'), ['tier'], 'other held choices stay');
  f.card.querySelector('.tr-undo').click();
  await tick();
  assert.deepEqual(draft(f), {nodes: {review: {'*': 'codex.*'}, explore: {'*': 'codex.*'}}}, 'undo takes pointer and bundle together');
});

test('a typed model waits for the field to be left, and an unusable one is refused in place', async () => {
  const f = await mountEditor({storedGlobal: {nodes: {review: {'*': 'codex.*'}}}});
  selectNode(f.card, 'review');
  control(f.card, '*:mode-concrete').click();
  change(control(f.card, '*:harness'), 'claude');
  change(control(f.card, '*:model'), 'bad model!');
  assert.equal(control(f.card, '*:model').getAttribute('aria-invalid'), 'true');
  assert.ok(f.card.querySelector('.tr-row-msg').classList.contains('bad'));
  untouched(f, 'invalid model');
  const input = type(f, '*', 'opus');
  assert.equal(input.getAttribute('aria-invalid'), null);
  untouched(f, 'typing');
  input.dispatchEvent({type: 'blur'});
  await tick();
  assert.equal(f.state.scopes.global.undo.length, 1);
  assert.deepEqual(Object.values(draft(f).bundles), [{harness: 'claude', model: 'opus'}]);
  assert.equal(control(f.card, '*:model').value, 'opus');
});

test('leaving Concrete clears the override, never writes an explicit caller and restores defaults', async () => {
  for (const [name, before] of [['my-group', {'my-group': {}}], ['review', undefined], ['ticket-impl', undefined]]) {
    const f = await mountEditor(before ? {storedGlobal: {nodes: before}} : {});
    selectNode(f.card, name);
    await authorPin(f, '*', opus);
    const pin = draft(f).nodes[name]['*'];
    assert.match(pin, PIN);
    control(f.card, '*:mode-tier').click();
    await tick();
    assert.deepEqual(draft(f), before ? {nodes: before} : {}, name + ': no pointer, no unsaved bundle');
    assert.doesNotMatch(JSON.stringify(f.previews.at(-1).value), /@caller/);
    assert.deepEqual(pressed(f, '*'), ['tier']);
  }

  const stored = {nodes: {review: {'*': 'codex.*', small: 'ws-pin-aaaaaaaa', large: 'ws-pin-aaaaaaaa'}}, bundles: {'ws-pin-aaaaaaaa': opus}};
  const f = await mountEditor({storedGlobal: stored});
  selectNode(f.card, 'review');
  control(f.card, 'small:mode-tier').click();
  await tick();
  assert.equal(draft(f).nodes.review.small, undefined, 'the size clears instead of naming the caller');
  assert.deepEqual(pressed(f, 'small'), ['tier'], 'and waits for a target');
  const target = control(f.card, 'small:target');
  assert.equal(target.value, '');
  change(target, 'node:explore');
  await tick();
  assert.equal(draft(f).nodes.review.small, 'explore:*');
  control(f.card, 'large:mode-follow').click();
  await tick();
  assert.equal(draft(f).nodes.review.large, undefined);
  assert.deepEqual(draft(f).bundles, {'ws-pin-aaaaaaaa': opus}, 'a saved pin stays: an unloaded project may use it');
});

test('editing a shared pin copies it, so no other pointer changes', async () => {
  for (const shared of ['node', 'size', 'project']) {
    const pin = 'ws-pin-aaaaaaaa';
    const nodes = {review: {'*': pin}};
    if (shared === 'node') nodes.explore = {'*': pin};
    if (shared === 'size') nodes.review.large = pin;
    const f = await mountEditor({storedGlobal: {nodes, bundles: {[pin]: opus}},
      storedProject: shared === 'project' ? {nodes: {explore: {small: pin}}} : null});
    selectNode(f.card, 'review');
    assert.match(f.card.querySelector('.tr-cx-shared').textContent, /^2 pointers/);
    change(control(f.card, '*:effort'), 'low');
    await tick();
    const after = draft(f), copy = after.nodes.review['*'];
    assert.match(copy, PIN, shared);
    assert.notEqual(copy, pin, shared);
    assert.deepEqual(after.bundles, {[pin]: opus, [copy]: {...opus, effort: 'low'}});
    if (shared !== 'project') assert.equal(shared === 'node' ? after.nodes.explore['*'] : after.nodes.review.large, pin);
    assert.match(f.card.querySelector('.toast').textContent, /review now has its own copy/);
    assert.equal(f.state.scopes.global.undo.length, 1);
  }
  const f = await mountEditor({storedGlobal: {nodes: {review: {'*': 'ws-pin-aaaaaaaa'}}, bundles: {'ws-pin-aaaaaaaa': opus}}});
  selectNode(f.card, 'review');
  assert.ok(f.card.querySelector('.tr-cx-saved'), 'a saved pin warns about projects');
  change(control(f.card, '*:effort'), 'low');
  await tick();
  assert.deepEqual(draft(f), {nodes: {review: {'*': 'ws-pin-aaaaaaaa'}}, bundles: {'ws-pin-aaaaaaaa': {...opus, effort: 'low'}}}, 'a pin of its own is edited in place');
});

test('save sends pins as ordinary single-slot bundles and a reload shows them as concrete', async () => {
  const f = await mountEditor({storedGlobal: {nodes: {review: {'*': 'codex.*'}}, bundles: {deep: single()}}});
  selectNode(f.card, 'review');
  await authorPin(f, '*', opus);
  openExceptions(f.card);
  await authorPin(f, 'small', {harness: 'codex', model: 'gpt-5.5'});
  const req = await saveRouting(f);
  const {'*': star, small} = req.value.nodes.review;
  assert.match(star, PIN);
  assert.match(small, PIN);
  assert.notEqual(star, small);
  assert.deepEqual(plain(req.value), {
    nodes: {review: {'*': star, small}},
    bundles: {deep: single(), [star]: opus, [small]: {harness: 'codex', model: 'gpt-5.5'}}
  });
  assert.deepEqual(Object.keys(req).filter(key => /pin|concrete|mode/i.test(key)), []);

  const again = await mountEditor({storedGlobal: plain(req.value)});
  selectNode(again.card, 'review');
  assert.deepEqual([pressed(again, '*'), pressed(again, 'small'), pressed(again, 'large')], [['concrete'], ['concrete'], ['follow']]);
  assert.equal(control(again.card, '*:model').value, 'opus');
  assert.equal(control(again.card, '*:effort').value, 'high');
  untouched(again, 'reload');
});

test('undo, discard and scope reset never leave a pointer to a missing pin', async () => {
  const dangling = f => {
    const routing = draft(f);
    return Object.values(routing.nodes || {}).flatMap(p => Object.values(p)).filter(p => p.startsWith('ws-pin-') && !routing.bundles?.[p]);
  };
  const stored = {nodes: {review: {'*': 'ws-pin-aaaaaaaa'}}, bundles: {'ws-pin-aaaaaaaa': opus}};
  const f = await mountEditor({storedGlobal: stored});
  selectNode(f.card, 'review');
  openExceptions(f.card);
  await authorPin(f, 'small', {harness: 'codex', model: 'gpt-5.5'});
  change(control(f.card, '*:effort'), 'low');
  await tick();
  control(f.card, 'small:mode-follow').click();
  await tick();
  assert.deepEqual(Object.keys(draft(f).bundles), ['ws-pin-aaaaaaaa'], 'an unsaved pin leaves with its last pointer');
  for (let left = f.state.scopes.global.undo.length; left; left--) {
    assert.deepEqual(dangling(f), []);
    f.card.querySelector('.tr-undo').click();
    await tick();
  }
  assert.deepEqual(draft(f), stored);

  await authorPin(f, 'small', {harness: 'codex', model: 'gpt-5.5'});
  control(f.card, 'medium:mode-concrete').click();
  f.card.querySelector('.tr-discard').click();
  await tick();
  assert.deepEqual(draft(f), stored);
  openExceptions(f.card);
  assert.deepEqual(pressed(f, 'medium'), ['follow'], 'discard drops held input too');

  f.card.querySelector('[data-tier-reset="global"]').click();
  await tick();
  assert.deepEqual(draft(f), {bundles: {'ws-pin-aaaaaaaa': opus}}, 'saved pin survives while its route clears');
  f.card.querySelector('.tr-undo').click();
  await tick();
  assert.deepEqual(draft(f), stored);
});

test('global reset clears routes while keeping custom bundles, saved pins and fallback bundles', async () => {
  const savedPin = 'ws-pin-aaaaaaaa';
  const refPin = 'ws-pin-bbbbbbbb';
  const fallback = 'ws-pin-multi';
  const fallbackBundle = {slots: {small: {harness: 'codex', model: 'fb-s'}, large: {harness: 'claude', model: 'fb-l'}}};
  const stored = {
    nodes: {
      review: {'*': 'custom:*'},
      'my-group': {},
      explore: {'*': refPin}
    },
    bundles: {
      custom: single('custom-model'),
      [savedPin]: opus,
      [refPin]: opus,
      [fallback]: fallbackBundle
    }
  };
  const f = await mountEditor({storedGlobal: stored});
  const s = f.state.scopes.global;
  selectNode(f.card, 'review');
  await authorPin(f, '*', {harness: 'codex', model: 'gpt-5.5'});
  const unsavedPins = Object.keys(s.cur.bundles).filter(name => name.startsWith('ws-pin-') && name !== savedPin && name !== refPin && name !== fallback);
  assert.equal(unsavedPins.length, 1, 'one unsaved pin authored');
  const reset = f.card.querySelector('[data-tier-reset="global"]');
  assert.equal(reset.disabled, false);
  assert.equal(reset.title, enTable['js.settings.tier_routing.reset_all.hint']);
  reset.click();
  await tick();
  const kept = {
    custom: single('custom-model'),
    [savedPin]: opus,
    [refPin]: opus,
    [fallback]: fallbackBundle
  };
  assert.deepEqual(plain(s.cur), {bundles: kept}, 'routes, empty user node and unsaved pin removed; saved pins and fallback bundle kept');
  assert.deepEqual(f.previews[f.previews.length - 1].value, {bundles: kept}, 'dirty draft previews retained routing');
  assert.equal(s.label, enTable['js.settings.tier_routing.edit.reset_scope']);
  const req = await saveRouting(f);
  assert.equal(f.savePaths[f.savePaths.length - 1], '/api/config/set', 'surviving bundles save through set');
  assert.deepEqual(req.value, {bundles: kept});
  assert.equal(Object.hasOwn(req, 'bundle_rename'), false);
  assert.deepEqual(plain(s.saved), {bundles: kept}, 'reload shows retained bundles');
  assert.equal(f.card.querySelector('[data-tier-reset="global"]').disabled, true, 'retained bundles alone disable reset');
  assert.equal(f.card.querySelector('[data-tier-reset="global"]').title, enTable['js.settings.tier_routing.reset_all.none']);
});

test('saved pins survive route removal even without visible references and save through set', async () => {
  const pin = 'ws-pin-aaaaaaaa';
  const f = await mountEditor({storedGlobal: {nodes: {review: {'*': pin}}, bundles: {[pin]: opus}}});
  const s = f.state.scopes.global;
  f.card.querySelector('[data-tier-reset="global"]').click();
  await tick();
  assert.deepEqual(plain(s.cur), {bundles: {[pin]: opus}});
  assert.deepEqual(f.previews[f.previews.length - 1].value, {bundles: {[pin]: opus}});
  const req = await saveRouting(f);
  assert.equal(f.savePaths[f.savePaths.length - 1], '/api/config/set');
  assert.deepEqual(req.value, {bundles: {[pin]: opus}});
  assert.deepEqual(plain(s.saved), {bundles: {[pin]: opus}});
  const reset = f.card.querySelector('[data-tier-reset="global"]');
  assert.equal(reset.disabled, true, 'saved pin alone is retained, not reset-eligible');
  assert.equal(reset.title, enTable['js.settings.tier_routing.reset_all.none']);
});

test('global reset with no surviving bundles previews null and saves through reset', async () => {
  const stored = {nodes: {review: {'*': 'codex.*'}, 'my-group': {}}};
  const f = await mountEditor({storedGlobal: stored});
  const s = f.state.scopes.global;
  selectNode(f.card, 'review');
  await authorPin(f, '*', {harness: 'claude', model: 'opus'});
  assert.ok(Object.keys(s.cur.bundles).some(name => name.startsWith('ws-pin-')));
  f.card.querySelector('[data-tier-reset="global"]').click();
  await tick();
  assert.equal(s.cur, null);
  assert.equal(f.previews[f.previews.length - 1].value, null, 'preview carries explicit null');
  const req = await saveRouting(f);
  assert.equal(f.savePaths[f.savePaths.length - 1], '/api/config/reset');
  assert.equal(Object.hasOwn(req, 'value'), false, 'reset omits value');
  assert.equal(Object.hasOwn(req, 'bundle_rename'), false);
  assert.equal(Object.hasOwn(req, 'badges'), false);
  assert.equal(Object.hasOwn(req, 'tier_badges'), false);
  assert.equal(s.saved, null);
  assert.equal(f.card.querySelector('[data-tier-reset="global"]').disabled, true);
});

test('global reset returning to the saved value reuses the base view without a write', async () => {
  const f = await mountEditor({storedGlobal: {bundles: {a: single()}}});
  const s = f.state.scopes.global;
  selectNode(f.card, 'review');
  change(control(f.card, '*:target'), 'harness:codex');
  await tick();
  const previewsAfterEdit = f.previews.length;
  assert.ok(previewsAfterEdit >= 1);
  assert.ok(s.cur.nodes.review);
  f.card.querySelector('[data-tier-reset="global"]').click();
  await tick();
  assert.deepEqual(plain(s.cur), {bundles: {a: single()}});
  assert.equal(f.previews.length, previewsAfterEdit, 'clean reset reuses the base view');
  assert.equal(f.card.querySelector('.tr-save').disabled, true);
  assert.equal(f.card.querySelector('[data-tier-reset="global"]').disabled, true);
  f.card.querySelector('.tr-undo').click();
  await tick();
  assert.ok(s.cur.nodes.review, 'undo restores the staged route override');
});

test('global reset eligibility handles synthetic bare and unsaved-pin-only drafts without mutating ineligible clicks', async () => {
  const pin = 'ws-pin-aaaaaaaa';
  const bareF = await mountEditor({storedGlobal: {bundles: {a: single()}, bare: {large: 'claude.*'}}});
  assert.equal(bareF.card.querySelector('[data-tier-reset="global"]').disabled, false);
  bareF.card.querySelector('[data-tier-reset="global"]').click();
  await tick();
  assert.deepEqual(plain(bareF.state.scopes.global.cur), {bundles: {a: single()}});
  assert.deepEqual(bareF.previews[bareF.previews.length - 1].value, {bundles: {a: single()}});

  const pinF = await mountEditor({storedGlobal: null});
  const ps = pinF.state.scopes.global;
  ps.cur = {bundles: {[pin]: opus}};
  await rerenderHeader(pinF);
  const reset = pinF.card.querySelector('[data-tier-reset="global"]');
  assert.equal(reset.disabled, false, 'unsaved pin alone enables reset');
  assert.equal(reset.title, enTable['js.settings.tier_routing.reset_all.hint']);
  reset.click();
  await tick();
  assert.equal(ps.cur, null);
  assert.equal(ps.undo.length, 1);
  assert.equal(pinF.card.querySelector('[data-tier-reset="global"]').disabled, true);
  assert.equal(pinF.card.querySelector('[data-tier-reset="global"]').title, enTable['js.settings.tier_routing.reset_all.none']);
  const undoBefore = ps.undo.length, previewsBefore = pinF.previews.length;
  pinF.card.querySelector('[data-tier-reset="global"]').click();
  await tick();
  assert.equal(ps.cur, null, 'ineligible click leaves the draft untouched');
  assert.equal(ps.undo.length, undoBefore, 'ineligible click leaves undo history untouched');
  assert.equal(pinF.previews.length, previewsBefore, 'ineligible click issues no preview');

  const emptyF = await mountEditor({storedGlobal: null});
  const es = emptyF.state.scopes.global;
  const emptyReset = emptyF.card.querySelector('[data-tier-reset="global"]');
  assert.equal(emptyReset.disabled, true);
  assert.equal(emptyReset.title, enTable['js.settings.tier_routing.reset_all.none']);
  emptyReset.click();
  await tick();
  assert.equal(es.cur, null);
  assert.equal(es.undo.length, 0);
  assert.equal(emptyF.previews.length, 0);

  const guardF = await mountEditor({storedGlobal: {bundles: {a: single()}, nodes: {review: {'*': 'a'}}}});
  const gs = guardF.state.scopes.global;
  const guardBtn = guardF.card.querySelector('[data-tier-reset="global"]');
  assert.equal(guardBtn.disabled, false);
  gs.cur = {bundles: {a: single()}};
  const guardUndo = gs.undo.length, guardPreviews = guardF.previews.length;
  guardBtn.click();
  await tick();
  assert.deepEqual(plain(gs.cur), {bundles: {a: single()}});
  assert.equal(gs.undo.length, guardUndo);
  assert.equal(guardF.previews.length, guardPreviews);
});

test('global reset keeps staged bundle additions, edits and deletions, and the surviving rename saves inverted', async () => {
  const initial = {nodes: {review: {'*': 'a:*'}}, bundles: {a: single('a-m'), b: single('b-m'), drop: single('drop-m')}};
  const f = await mountEditor({storedGlobal: initial});
  const s = f.state.scopes.global;
  f.card.querySelector('.addb').click();
  rename(f, 'c');
  change(modal(f).querySelector('.tr-bundle-model'), 'c-m');
  await applyBundle(f);
  openBundle(f, 'b');
  change(modal(f).querySelector('.tr-bundle-model'), 'b-m2');
  await applyBundle(f);
  openBundle(f, 'drop');
  modal(f).querySelector('.tr-delete')._holdConfirm.confirm();
  await tick();
  openBundle(f, 'a');
  rename(f, 'a2');
  await applyBundle(f);
  assert.deepEqual(plain(s.pendingRename), {from: 'a', to: 'a2'});
  f.card.querySelector('[data-tier-reset="global"]').click();
  await tick();
  assert.deepEqual(plain(s.cur), {bundles: {
    a2: single('a-m'),
    b: single('b-m2'),
    c: {harness: 'claude', model: 'c-m'}
  }}, 'staged additions and edits kept, deletion stays deleted, routes cleared');
  assert.deepEqual(plain(s.pendingRename), {from: 'a', to: 'a2'}, 'rename survives with its bundle');
  const req = await saveRouting(f);
  assert.equal(f.savePaths[f.savePaths.length - 1], '/api/config/set');
  assert.deepEqual(req.bundle_rename, {from: 'a', to: 'a2'});
  assert.ok(req.value.bundles.a);
  assert.equal(req.value.bundles.a2, undefined);
  assert.equal(req.value.bundles.b.model, 'b-m2');
  assert.equal(req.value.bundles.c.model, 'c-m');
  assert.equal(req.value.bundles.drop, undefined);
  assert.equal(req.value.nodes, undefined);
  assert.deepEqual(Object.keys(s.saved.bundles).sort(), ['a2', 'b', 'c']);
  assert.equal(s.saved.bundles.a2.model, 'a-m');
  assert.equal(s.pendingRename, null);
  assert.equal(f.card.querySelector('[data-tier-reset="global"]').disabled, true);
});

test('global reset clears a pending rename when its target does not survive and project reset clears rename', async () => {
  const pin = 'ws-pin-aaaaaaaa';
  const f = await mountEditor({storedGlobal: null});
  const s = f.state.scopes.global;
  s.cur = {nodes: {review: {'*': pin}}, bundles: {[pin]: opus}};
  s.pendingRename = {from: 'a', to: pin};
  await rerenderHeader(f);
  f.card.querySelector('[data-tier-reset="global"]').click();
  await tick();
  assert.equal(s.cur, null, 'unsaved pin leaves with the routes');
  assert.equal(s.pendingRename, null, 'rename is cleared when its target does not survive');

  const proj = await mountEditor({
    scope: 'project',
    storedGlobal: {bundles: {a: single()}},
    storedProject: {nodes: {review: {'*': 'a:*'}}}
  });
  const ps = proj.state.scopes.project;
  ps.pendingRename = {from: 'a', to: 'b'};
  proj.card.querySelector('[data-tier-reset="project"]').click();
  await tick();
  assert.equal(ps.cur, null);
  assert.equal(ps.pendingRename, null);
  assert.deepEqual(plain(proj.state.scopes.global.cur), {bundles: {a: single()}}, 'project reset leaves Global draft alone');
});

test('undo restores the pre-reset draft including pin and rename; discard restores saved', async () => {
  const initial = {nodes: {review: {'*': 'a'}}, bundles: {a: single('a-m')}};
  const f = await mountEditor({storedGlobal: initial});
  const s = f.state.scopes.global;
  selectNode(f.card, 'review');
  await authorPin(f, '*', {harness: 'codex', model: 'gpt-5.5'});
  const pin = s.cur.nodes.review['*'];
  assert.match(pin, PIN);
  openBundle(f, 'a');
  rename(f, 'a2');
  await applyBundle(f);
  const preReset = plain(s.cur), preRename = plain(s.pendingRename);
  f.card.querySelector('[data-tier-reset="global"]').click();
  await tick();
  assert.deepEqual(plain(s.cur), {bundles: {a2: single('a-m')}}, 'unsaved pin dropped, renamed bundle kept');
  assert.deepEqual(plain(s.pendingRename), {from: 'a', to: 'a2'});
  f.card.querySelector('.tr-undo').click();
  await tick();
  assert.deepEqual(plain(s.cur), preReset, 'undo restores the unsaved pin and route');
  assert.deepEqual(plain(s.pendingRename), preRename);
  assert.ok(s.cur.bundles[pin], 'pin restored');
  f.card.querySelector('.tr-discard').click();
  await tick();
  assert.deepEqual(plain(s.cur), initial, 'discard restores the saved graph');
  assert.equal(s.pendingRename, null);
});

test('without the pin module global reset keeps every bundle as ordinary', async () => {
  const f = await mountEditor({storedGlobal: {nodes: {review: {'*': 'codex.*'}}, bundles: {custom: single()}}});
  const s = f.state.scopes.global;
  selectNode(f.card, 'review');
  await authorPin(f, '*', {harness: 'codex', model: 'gpt-5.5'});
  const pin = s.cur.nodes.review['*'];
  assert.match(pin, PIN);
  delete f.win.WsTierPins;
  f.card.querySelector('[data-tier-reset="global"]').click();
  await tick();
  assert.deepEqual(plain(s.cur), {bundles: {custom: single(), [pin]: {harness: 'codex', model: 'gpt-5.5'}}}, 'without pin recognition no bundle is pruned');
});

test('a pointer whose pin is already missing reads as unresolved and keeps its stored value', async () => {
  const f = await mountEditor({storedGlobal: {nodes: {review: {'*': 'ws-pin-gone0000', small: 'ws-pin-gone0000'}}}});
  selectNode(f.card, 'review');
  assert.deepEqual([pressed(f, '*'), pressed(f, 'small')], [['tier'], ['tier']]);
  assert.equal(f.card.querySelectorAll('.tr-dangling').length, 2);
  assert.match(f.card.querySelector('.tr-row-msg.bad').textContent, /Missing target: ws-pin-gone0000/);
  assert.equal(control(f.card, '*:target').getAttribute('aria-invalid'), 'true');
  untouched(f, 'showing it');
  change(pickTier(f.card, 'large'), 'harness:codex');
  await tick();
  assert.deepEqual(draft(f).nodes.review, {'*': 'ws-pin-gone0000', small: 'ws-pin-gone0000', large: 'codex.*'});
});

test('focus returns to the same inspector control after every rebuild', async () => {
  const f = await mountEditor({storedGlobal: {nodes: {review: {'*': 'codex.*'}}}});
  selectNode(f.card, 'review');
  const act = async (key, fn, next = key) => {
    const before = control(f.card, key);
    before.focus();
    fn(before);
    await tick();
    const now = f.doc.activeElement;
    assert.ok(now !== before, key + ' was rebuilt');
    assert.equal(now.isConnected, true);
    assert.equal(now.dataset.inspCtl, next);
  };
  const click = node => node.click();
  await act('exc:switch', click);
  await act('small:mode-tier', click);
  await act('small:target', node => change(node, 'harness:claude'));
  await act('small:size', node => change(node, 'large'));
  await act('*:target', node => change(node, 'harness:claude'));
  await act('*:mode-concrete', click);
  await act('*:harness', node => change(node, 'werk'));
  change(control(f.card, '*:harness'), 'claude');
  await act('*:model', node => change(node, 'opus'));
  await act('*:effort', node => change(node, 'high'));
  await act('*:mode-tier', click);
  await act('small:mode-follow', click);
});

test('target lists hide pins and a new group may not take a pin name', async () => {
  const f = await mountEditor({storedGlobal: {nodes: {review: {'*': 'ws-pin-aaaaaaaa'}}, bundles: {deep: single(), 'ws-pin-aaaaaaaa': opus}}});
  selectNode(f.card, 'explore');
  const values = [control(f.card, '*:target'), pickTier(f.card, 'small')].map(select => select.options.map(o => o.value).filter(v => v.startsWith('bundle:')));
  assert.deepEqual(values, [['bundle:deep'], ['bundle:deep']]);
  f.card.querySelector('.tr-add-group').click();
  const form = f.card.querySelector('.grp-form');
  assert.deepEqual(form.querySelector('.grp-target').options.map(o => o.value).filter(v => /deep|ws-pin/.test(v)), ['deep']);
  form.querySelector('input').value = 'ws-pin-mine';
  form.dispatchEvent({type: 'submit', bubbles: true});
  assert.equal(form.querySelector('.grp-err').textContent, 'Names starting with ws-pin- are reserved. Pick another name.');
  untouched(f, 'refused name');
});

test('without the pin module every pointer is a tier and stored pins act as ordinary bundles', async () => {
  const f = await mountEditor({storedGlobal: {nodes: {review: {'*': 'ws-pin-aaaaaaaa'}}, bundles: {'ws-pin-aaaaaaaa': opus}}});
  delete f.win.WsTierPins;
  selectNode(f.card, 'review');
  assert.ok(!f.card.querySelector('[data-tier-inspector] [data-mode="concrete"]'));
  assert.ok(!control(f.card, '*:mode-tier'), 'one kind needs no choice');
  assert.equal(control(f.card, '*:target').value, 'bundle:ws-pin-aaaaaaaa');
  openExceptions(f.card);
  assert.ok(!f.card.querySelector('[data-tier-inspector] [data-mode="concrete"]'));
  change(pickTier(f.card, 'small'), 'bundle:ws-pin-aaaaaaaa');
  await tick();
  assert.deepEqual(draft(f), {nodes: {review: {'*': 'ws-pin-aaaaaaaa', small: 'ws-pin-aaaaaaaa'}}, bundles: {'ws-pin-aaaaaaaa': opus}});
});

test('inspector text is translated in every table and falls back to English on an older one', async () => {
  const dir = path.join(assetsDir, '..', '..', 'wsi18n', 'tables');
  const added = ['edit.clear_exceptions', 'insp.choose_target', 'insp.concrete.detached',
    'insp.concrete.invalid', 'insp.concrete.not_applied', 'insp.concrete.saved_hint', 'insp.concrete.shared_hint',
    'insp.exc_confirm', 'insp.exc_confirm_ok', 'insp.mode', 'insp.mode.concrete', 'insp.mode.concrete_hint',
    'insp.mode.follow', 'insp.mode.tier', 'insp.mode.tier_hint'].map(key => 'js.settings.tier_routing.' + key);
  const tables = fs.readdirSync(dir).filter(name => name.endsWith('.json'));
  assert.equal(tables.length, 11);
  const slots = text => (text.match(/\{\d\}/g) || []).sort().join();
  for (const name of tables) {
    const table = JSON.parse(fs.readFileSync(path.join(dir, name), 'utf8'));
    for (const key of added) {
      assert.ok(table[key]?.trim(), name + ' ' + key);
      assert.equal(slots(table[key]), slots(enTable[key]), name + ' ' + key);
      if (name !== 'en.json' && /hint|confirm|detached|invalid|not_applied|choose_target/.test(key)) assert.notEqual(table[key], enTable[key], name + ' ' + key);
    }
  }
  const reserved = 'js.settings.tier_routing.modal.name_reserved_prefix';
  added.push(reserved);
  const older = Object.fromEntries(Object.entries(enTable).filter(([key]) => !added.includes(key)));
  const texts = [];
  for (const table of [older, enTable]) {
    const f = await mountEditor({table, storedGlobal: {nodes: {review: {'*': 'codex.*', small: 'codex.small'}}}});
    selectNode(f.card, 'review');
    control(f.card, '*:mode-concrete').click();
    const insp = f.card.querySelector('[data-tier-inspector]');
    texts.push(insp.textContent + insp.querySelectorAll('button').map(b => b.title + (b.getAttribute('aria-label') || '')).join());
    // The new-group form refuses a reserved name with a message that must not show its raw key.
    f.card.querySelector('.tr-add-group').click();
    const form = f.card.querySelector('.grp-form');
    form.querySelector('input').value = 'ws-pin-mine';
    form.dispatchEvent({type: 'submit', bubbles: true, cancelable: true});
    texts.push(form.querySelector('.grp-err').textContent);
  }
  assert.equal(texts[0], texts[2], 'the built-in English equals the table');
  assert.equal(texts[1], texts[3], 'the reserved-name message falls back to English too');
  assert.equal(texts[1], 'Names starting with ws-pin- are reserved. Pick another name.');
  assert.doesNotMatch(texts[0] + texts[1], /js\.settings/);
});

// ---- Round 1 review repairs: disposal, size-qualified pins, deferred drop, reduced motion
const hooks = f => f.win.WsSettingsCombobox.liveHookCount();

test('rebuilding a concrete inspector releases its refresh hooks and closing returns to the start', async () => {
  const f = await mountEditor({storedGlobal: {nodes: {review: {'*': 'ws-pin-aaaaaaaa'}}, bundles: {'ws-pin-aaaaaaaa': opus}}});
  await f.win.WsSettingsCombobox.loadChoices();
  await tick();
  const start = hooks(f);
  selectNode(f.card, 'review');
  assert.ok(control(f.card, '*:mode-concrete'), 'the pointer is a concrete pin');
  const opened = hooks(f);
  assert.ok(opened > start, 'the concrete controls subscribed');
  for (let i = 0; i < 8; i += 1) {
    exceptionSwitch(f.card).click();
    assert.equal(hooks(f), opened, 'rebuild ' + i + ' keeps the subscription count flat');
  }
  selectNode(f.card, 'explore');
  selectNode(f.card, 'review');
  assert.equal(hooks(f), opened, 'a node change replaces the panel without adding hooks');
  f.card.querySelector('[data-tier-inspector] .close').click();
  assert.equal(f.card.querySelector('[data-tier-inspector]'), null);
  assert.equal(hooks(f), start, 'closing drops every hook');
});

test('a size-qualified pointer to a single-slot pin shows the pin label and its binding in the graph and tip', async () => {
  const f = await mountEditor({storedGlobal: {nodes: {review: {'*': 'ws-pin-aaaaaaaa'}}, bundles: {'ws-pin-aaaaaaaa': opus}}});
  const G = f.win.WsTierGraph;
  const node = f.state.view.nodes.find(n => n.name === 'review');
  const route = node.routes.find(r => r.pin && r.bundle === 'ws-pin-aaaaaaaa');
  assert.ok(route, 'the review route resolves to the pin');
  const label = G.pinDisplay(route, route.bundle);
  assert.match(label, /claude · opus · high/);
  assert.doesNotMatch(label, /ws-pin-/);
  assert.equal(G.pinDisplay(route, route.bundle + ':small'), label, 'the size suffix keeps the label');
  assert.equal(G.pinDisplay(route, 'codex.small'), 'codex.small', 'another target keeps its own text');
  assert.equal(G.pinDisplay({}, 'ws-pin-bbbbbbbb:small'), 'ws-pin-bbbbbbbb:small', 'a route without a pin has nothing to relabel');
  route.token = route.bundle + ':small';
  (route.hops || []).forEach(hop => { if (hop.to) hop.to = route.bundle + ':small'; });
  const chips = G.routeChips(route).textContent;
  assert.match(chips, /claude · opus · high/);
  assert.doesNotMatch(chips, /ws-pin-/);
  node.routes = [route];
  f.card.querySelector('[data-node="review"]').dispatchEvent({type: 'pointerover', bubbles: true});
  const path = f.card.querySelector('.tr-tip .tt-path').textContent;
  assert.match(path, /claude · opus · high/);
  assert.doesNotMatch(path, /ws-pin-/);
});

// A queued read/write scheduler: reads run before writes at the flush, as in the
// page. starve() is a flush whose read budget other work used up: the reads stay
// queued, and the writes still run.
const installPhases = f => {
  const reads = [], writes = [];
  const queue = (list, fn, opt) => {
    const at = list.findIndex(x => x.opt && opt && x.opt.owner === opt.owner && x.opt.key === opt.key);
    if (at >= 0) list[at] = {fn, opt};
    else list.push({fn, opt});
  };
  f.win.wsReadPhase = (fn, opt) => queue(reads, fn, opt);
  f.win.wsWritePhase = (fn, opt) => queue(writes, fn, opt);
  return {
    starve() { writes.splice(0).forEach(x => x.fn()); },
    flush() {
      while (reads.length || writes.length) {
        reads.splice(0).forEach(x => x.fn());
        writes.splice(0).forEach(x => x.fn());
      }
    },
  };
};
const countRects = (f, counter) => {
  const nodes = SIZES.map(size => rowNode(f, size));
  nodes.push(nodes[0].parentNode);
  nodes.forEach(node => {
    const read = node.getBoundingClientRect;
    node.getBoundingClientRect = () => { counter.n += 1; return read(); };
  });
};

test('a drop reads no geometry in the pointer listener and a quick flick still lands at the right index', async () => {
  const f = await mountEditor({storedGlobal: {bundles: {a: {slots: {small: single('s'), medium: single('m'), large: single('l')}}}}});
  openBundle(f, 'a');
  const phases = installPhases(f);
  const counter = {n: 0};
  countRects(f, counter);
  startDrag(f, 'small');
  pointer(f, 'pointermove', rowCenter('large') + 5);
  pointer(f, 'pointerup', rowCenter('large') + 5);
  assert.equal(counter.n, 0, 'neither the move nor the release measured anything');
  assert.deepEqual(rowModels(f), ['s', 'm', 'l', null], 'nothing moves before the write phase');
  phases.flush();
  assert.ok(counter.n > 0, 'the rows were measured in the read phase');
  assert.deepEqual(rowModels(f), ['m', 'l', 's', null], 'the flick lands where the pointer ended');
  assert.equal(live(f), 'Moved S to L.');
  assert.equal(modal(f).classList.contains('is-row-dragging'), false);
  const d = modal(f);
  d.dispatchEvent({type: 'click', bubbles: true});
  assert.equal(d.open, true, 'the click after the release does not close the dialog');
});

test('a quick flick still lands when the read budget defers its measurement', async () => {
  const f = await mountEditor({storedGlobal: {bundles: {a: {slots: {small: single('s'), medium: single('m'), large: single('l')}}}}});
  openBundle(f, 'a');
  const phases = installPhases(f);
  startDrag(f, 'small');
  pointer(f, 'pointermove', rowCenter('large') + 5);
  pointer(f, 'pointerup', rowCenter('large') + 5);
  phases.starve();
  assert.deepEqual(rowModels(f), ['s', 'm', 'l', null], 'the drop waits for its measurement');
  assert.equal(modal(f).classList.contains('is-row-dragging'), true);
  phases.flush();
  assert.deepEqual(rowModels(f), ['m', 'l', 's', null], 'the flick lands where the pointer ended');
  assert.equal(live(f), 'Moved S to L.');
  assert.equal(modal(f).classList.contains('is-row-dragging'), false);
});

for (const measured of [false, true]) test('closing the modal before the deferred drop of ' + (measured ? 'a measured' : 'an unmeasured') + ' drag finishes cancels it without a write', async () => {
  const f = await mountEditor({storedGlobal: {bundles: {a: {slots: {small: single('s'), medium: single('m'), large: single('l')}}}}});
  openBundle(f, 'a');
  const phases = installPhases(f);
  startDrag(f, 'small');
  pointer(f, 'pointermove', rowCenter('large') + 5);
  if (measured) phases.flush();
  pointer(f, 'pointerup', rowCenter('large') + 5);
  modal(f).querySelector('.bm-cancel-btn').click();
  assert.equal(f.card.querySelector('dialog.bm-dialog[open]'), null);
  assert.doesNotThrow(() => phases.flush());
  assert.equal(f.state.scopes.global.undo.length, 0, 'the drop wrote nothing');
  assert.equal(f.card.querySelector('dialog.bm-dialog[open]'), null);
});

test('the switch and its knob stop animating under reduced motion', () => {
  const css = fs.readFileSync(path.join(assetsDir, 'dashboard-settings-tiers.css'), 'utf8');
  const blocks = css.match(/@media \(prefers-reduced-motion: reduce\) \{[^@]*?\n\}/g) || [];
  assert.ok(blocks.some(b => /\.tr-card \.tr-switch,\s*\.tr-card \.tr-switch::after \{ transition: none; \}/.test(b)), 'the switch and its pseudo-element are named');
});

test('the size column takes the width of its longest label', () => {
  const css = fs.readFileSync(path.join(assetsDir, 'dashboard-settings-tiers.css'), 'utf8');
  const badges = fs.readFileSync(path.join(assetsDir, 'dashboard-settings-tiers-bundle.css'), 'utf8');
  assert.match(css, /\.tr-card \.prow \{[^}]*grid-template-columns: minmax\(0, 1fr\) max-content;/);
  assert.match(css, /\.tr-card \.prow \.sizesel \{ max-width: none; \}/);
  assert.match(badges, /\.prow[^{]*\{[^}]*grid-template-columns: minmax\(0, 1fr\) auto max-content;/);
});

test('bundle matrix and modal format pi-rpc as Pi while preserving retired pi, arbitrary bundle names, and canonical saves', async () => {
  const f = await mountEditor({
    storedGlobal: {
      bundles: {
        'pi-rpc-custom': {harness: 'pi-rpc', model: 'pi-m', effort: 'high'},
        'pi-mix': {slots: {small: {harness: 'pi-rpc'}, medium: {harness: 'pi', model: 'old-m'}, large: {harness: 'pi-rpc', model: 'pi-l', effort: 'medium'}}}
      },
      nodes: {review: {'*': 'pi-rpc.*', small: 'pi-rpc.small'}, explore: {'*': 'pi-rpc-custom'}}
    }
  });
  const customBadge = f.card.querySelector('[data-bundle-row="pi-rpc-custom"] .hb.sm');
  assert.equal(f.card.querySelector('[data-bundle-row="pi-rpc-custom"] .bm-name-btn').textContent, 'pi-rpc-custom');
  assert.equal(customBadge.getAttribute('data-h'), 'pi-rpc');
  assert.equal(customBadge.title, 'Pi');
  assert.equal(customBadge.getAttribute('aria-label'), 'Pi');

  const mixRow = f.card.querySelector('[data-bundle-row="pi-mix"]');
  const cells = mixRow.querySelectorAll('.bm-tier-cell');
  assert.equal(cells[0].title, 'Pi');
  assert.equal(cells[0].querySelector('.hb.sm').getAttribute('data-h'), 'pi-rpc');
  assert.equal(cells[0].querySelector('.hb.sm').title, 'Pi');
  assert.equal(cells[0].querySelector('.hb.sm').getAttribute('aria-label'), 'Pi');
  assert.equal(cells[2].title, 'Pi · pi-l · medium');

  openBundle(f, 'pi-mix');
  const smallRow = rowNode(f, 'small');
  const smallSel = smallRow.querySelector('.tr-bundle-harness');
  assert.equal(smallSel.value, 'pi-rpc');
  assert.equal(smallSel.options.find(o => o.value === 'pi-rpc').textContent, 'Pi');
  assert.equal(smallRow.querySelector('.hb.sm').getAttribute('data-h'), 'pi-rpc');
  assert.equal(smallRow.querySelector('.hb.sm').getAttribute('title'), 'Pi');
  assert.equal(smallRow.querySelector('.hb.sm').getAttribute('aria-label'), 'Pi');
  const medSel = rowNode(f, 'medium').querySelector('.tr-bundle-harness');
  assert.equal(medSel.value, 'pi');
  assert.equal(medSel.options.find(o => o.value === 'pi').textContent, 'pi (retired → werk)');

  modal(f).querySelectorAll('.bm-mode-seg button')[0].click();
  const pillTexts = modal(f).querySelectorAll('.bm-inline-confirm label span').map(n => n.textContent);
  assert.ok(pillTexts.includes('S: Pi'));
  assert.ok(pillTexts.includes('L: pi-l'));
  modal(f).querySelector('.bm-cancel-btn').click();

  openBundle(f, 'pi-rpc-custom');
  const singleBadge = modal(f).querySelector('.hb.sm');
  assert.equal(singleBadge.getAttribute('data-h'), 'pi-rpc');
  assert.equal(singleBadge.getAttribute('title'), 'Pi');
  assert.equal(singleBadge.getAttribute('aria-label'), 'Pi');
  change(modal(f).querySelector('.tr-bundle-model'), 'pi-m2');
  await applyBundle(f);
  const request = await saveRouting(f);
  assert.equal(request.value.bundles['pi-rpc-custom'].harness, 'pi-rpc');
  assert.equal(request.value.bundles['pi-rpc-custom'].model, 'pi-m2');
  assert.equal(request.value.bundles['pi-mix'].slots.small.harness, 'pi-rpc');
  assert.equal(request.value.bundles['pi-mix'].slots.medium.harness, 'pi');
  assert.deepEqual(request.value.nodes.review, {'*': 'pi-rpc.*', small: 'pi-rpc.small'});
  assert.equal(request.value.nodes.explore['*'], 'pi-rpc-custom');
});

test('graph, palette, tip, traces, and inspector display Pi, pi.*, retired pi, and concrete pin labels while saving canonical pi-rpc payloads', async () => {
  const f = await mountEditor({
    storedGlobal: {
      bundles: {
        'pi-rpc-custom': {harness: 'pi-rpc', model: 'pi-m', effort: 'high'},
        'ws-pin-aaaaaaaa': {harness: 'pi-rpc', model: 'pi-concrete', effort: 'high'}
      },
      nodes: {
        review: {'*': 'pi-rpc.*', small: 'pi-rpc.small'},
        explore: {'*': 'ws-pin-aaaaaaaa'},
        implement: {'*': 'pi.small'}
      }
    }
  });

  const term = f.card.querySelector('[data-id="h:pi-rpc"]');
  assert.equal(term.dataset.drop, 'harness:pi-rpc:*');
  assert.equal(term.querySelector('.tn').textContent, 'Pi');
  for (const s of SIZES) {
    assert.equal(term.querySelector('[data-drop="harness:pi-rpc:' + s + '"]').title, 'Pin to pi.' + s);
  }
  assert.equal(f.card.querySelector('.legend-bar').hidden, true);

  const bTerm = f.card.querySelector('[data-id="b:pi-rpc-custom"]');
  assert.equal(bTerm.querySelector('.tn').textContent, 'pi-rpc-custom');
  assert.equal(bTerm.querySelector('.tsub').textContent, 'Pi · pi-m · high');

  assert.ok(!f.card.querySelector('[data-node="review"] .pin[data-selector="small"]').title, 'teeth carry no native title');
  f.card.querySelector('[data-node="review"]').dispatchEvent({type: 'pointerover', bubbles: true});
  const revTip = f.card.querySelector('.tr-tip');
  assert.match(revTip.querySelector('.tt-route').textContent, /pi\.medium/);
  assert.match(revTip.querySelector('dl').textContent, /pi\.\*/);
  assert.match(revTip.querySelector('dl').textContent, /pi\.small/);
  assert.match(revTip.querySelector('.tt-path').textContent, /pi\.medium/);

  f.card.querySelector('[data-node="explore"]').dispatchEvent({type: 'pointerover', bubbles: true});
  const expTip = f.card.querySelector('.tr-tip');
  assert.match(expTip.querySelector('.tt-route').textContent, /Pi · pi-concrete · high/);
  assert.match(expTip.querySelector('.tt-path').textContent, /Pi · pi-concrete · high/);
  assert.doesNotMatch(expTip.textContent, /ws-pin-aaaaaaaa/);

  selectNode(f.card, 'implement');
  const impOpts = control(f.card, '*:target').options;
  assert.equal(impOpts.find(o => o.value === 'harness:pi').textContent, 'pi (retired → werk)');
  assert.equal(impOpts.find(o => o.value === 'harness:pi-rpc').textContent, 'Pi');
  assert.match(f.card.querySelector('[data-tier-inspector] .itrace .tlines').textContent, /pi\.small/);

  selectNode(f.card, 'review');
  const revTarget = control(f.card, '*:target');
  assert.equal(revTarget.value, 'harness:pi-rpc');
  assert.equal(revTarget.options.find(o => o.value === 'harness:pi-rpc').textContent, 'Pi');
  assert.equal(revTarget.options.find(o => o.value === 'bundle:pi-rpc-custom').textContent, 'pi-rpc-custom');
  assert.equal(control(f.card, '*:size').value, '*');
  const inspTrace = f.card.querySelector('[data-tier-inspector] .itrace .tlines').textContent;
  for (const s of SIZES) assert.match(inspTrace, new RegExp('pi\\.' + s));
  assert.match(inspTrace, /Pi · pi-rpc-model/);
  assert.match(f.card.querySelector('.trace .tlines').textContent, /Pi · pi-rpc-model/);

  selectNode(f.card, 'explore');
  assert.match(f.card.querySelector('[data-tier-inspector] .itrace .tlines').textContent, /Pi · pi-concrete · high/);
  assert.equal(f.state.scopes.global.cur.bundles['ws-pin-aaaaaaaa'].harness, 'pi-rpc');

  selectNode(f.card, 'ticket-impl');
  change(control(f.card, '*:target'), 'harness:pi-rpc');
  await tick();
  change(control(f.card, '*:size'), 'medium');
  await tick();
  assert.equal(f.state.scopes.global.cur.nodes['ticket-impl']['*'], 'pi-rpc.medium');
  assert.match(f.card.querySelector('.dock .dl').textContent, /pi\.medium/);
  assert.match(f.card.querySelector('[data-tier-inspector] .itrace .tlines').textContent, /pi\.medium/);

  f.card.querySelector('.tr-add-group').click();
  const grpSel = f.card.querySelector('.grp-target');
  assert.equal(grpSel.options.find(o => o.value === 'pi-rpc.*').textContent, 'pi.*');
  assert.equal(grpSel.options.find(o => o.value === 'pi-rpc-custom').textContent, 'pi-rpc-custom');
  change(grpSel, 'pi-rpc.*');
  assert.match(f.card.querySelector('.grp-hint').textContent, /pi\.\*/);
  const grpForm = f.card.querySelector('.grp-form');
  grpForm.querySelector('input').value = 'pi-group';
  grpForm.dispatchEvent({type: 'submit', bubbles: true});
  await tick();

  const request = await saveRouting(f);
  assert.equal(request.value.nodes['pi-group']['*'], 'pi-rpc.*');
  assert.equal(request.value.nodes['ticket-impl']['*'], 'pi-rpc.medium');
  assert.equal(request.value.bundles['ws-pin-aaaaaaaa'].harness, 'pi-rpc');
  assert.deepEqual(request.value.nodes.review, {'*': 'pi-rpc.*', small: 'pi-rpc.small'});
});

test('project bare options and editable concrete pin inspector display Pi and pi.* while saving canonical pi-rpc.*', async () => {
  const f = await mountEditor({
    scope: 'project',
    storedGlobal: {
      bundles: {
        'pi-rpc-alias': {harness: 'pi-rpc', model: 'pi-m', effort: 'low'},
        'ws-pin-aaaaaaaa': {harness: 'pi-rpc', model: 'pi-concrete', effort: 'high'}
      },
      nodes: {explore: {'*': 'ws-pin-aaaaaaaa'}}
    },
    storedProject: {
      nodes: {explore: {'*': 'ws-pin-aaaaaaaa'}},
      bare: {small: 'pi-rpc.*', medium: 'pi-rpc.medium', large: 'pi-rpc-alias'}
    }
  });
  selectNode(f.card, 'explore');
  const harness = control(f.card, '*:harness');
  assert.equal(harness.disabled, false);
  assert.equal(harness.value, 'pi-rpc');
  assert.equal(harness.options.find(o => o.value === harness.value).textContent, 'Pi');
  assert.equal(control(f.card, '*:model').value, 'pi-concrete');
  assert.equal(control(f.card, '*:effort').value, 'high');
  assert.match(f.card.querySelector('[data-tier-inspector] .itrace .tlines').textContent, /Pi · pi-concrete · high/);
  assert.equal(f.state.view.bundles.find(b => b.name === 'ws-pin-aaaaaaaa').harness, 'pi-rpc');

  const smallBare = f.card.querySelector('[data-bare="small"] .bsel');
  assert.equal(smallBare.value, 'pi-rpc.*');
  const piGroup = smallBare.querySelectorAll('optgroup').find(g => g.label === 'Pi');
  assert.ok(piGroup, 'Pi optgroup exists');
  assert.equal(smallBare.options.find(o => o.value === 'pi-rpc.*').textContent, enTable['js.settings.tier_routing.bare.keep'].replace('{0}', 'pi'));
  for (const s of SIZES) {
    assert.equal(smallBare.options.find(o => o.value === 'pi-rpc.' + s).textContent, 'pi.' + s);
  }
  assert.equal(smallBare.options.find(o => o.value === 'pi-rpc-alias').textContent, 'pi-rpc-alias');
  assert.equal(f.card.querySelector('[data-bare="medium"] .bsel').value, 'pi-rpc.medium');
  assert.equal(f.card.querySelector('[data-bare="large"] .bsel').value, 'pi-rpc-alias');

  change(f.card.querySelector('[data-bare="xlarge"] .bsel'), 'pi-rpc.xlarge');
  await tick();
  const request = await saveRouting(f);
  assert.deepEqual(request.value.nodes.explore, {'*': 'ws-pin-aaaaaaaa'});
  assert.equal(request.value.bundles, undefined);
  assert.deepEqual(request.value.bare, {
    small: 'pi-rpc.*',
    medium: 'pi-rpc.medium',
    large: 'pi-rpc-alias',
    xlarge: 'pi-rpc.xlarge'
  });
});

test('project bare targets retain mixed legacy pi.* pointers with localized annotation while offering only active pi-rpc.* choices and saving cleanly', async () => {
  for (const [loc, table] of [['en', enTable], ['ko', koTable]]) {
    const keepLabel = table['js.settings.tier_routing.bare.keep'].replace('{0}', 'pi');
    const retiredPrefix = table['js.settings.tier_routing.retired_pi'];
    for (const [rowSize, legacyPtr] of [
      ['small', 'pi.*'],
      ['small', 'pi.small'],
      ['medium', 'pi.medium'],
      ['large', 'pi.large'],
      ['xlarge', 'pi.xlarge']
    ]) {
      const activeRow = rowSize === 'medium' ? 'small' : 'medium';
      const f = await mountEditor({
        scope: 'project',
        table,
        storedProject: {
          bare: { [rowSize]: legacyPtr, [activeRow]: 'pi-rpc.large' }
        }
      });
      const sel = f.card.querySelector(`[data-bare="${rowSize}"] .bsel`);
      assert.equal(sel.value, legacyPtr, `${loc}/${rowSize}: preserves exact legacy value`);
      const legacyOpt = sel.options.find(o => o.value === legacyPtr);
      assert.ok(legacyOpt, `${loc}/${rowSize}: visible fallback option exists`);
      assert.equal(legacyOpt.textContent, `${retiredPrefix} (${legacyPtr})`, `${loc}/${rowSize}: localized retired annotation`);

      const piGroup = sel.querySelectorAll('optgroup').find(g => g.label === 'Pi');
      assert.ok(piGroup, `${loc}/${rowSize}: Pi optgroup exists`);
      const keepOpt = sel.options.find(o => o.value === 'pi-rpc.*');
      assert.equal(keepOpt.textContent, keepLabel);
      assert.notEqual(keepOpt.textContent, legacyOpt.textContent);
      for (const s of SIZES) {
        const activeOpt = sel.options.find(o => o.value === 'pi-rpc.' + s);
        assert.equal(activeOpt.textContent, 'pi.' + s);
        assert.notEqual(activeOpt.textContent, legacyOpt.textContent);
      }
      assert.deepEqual(
        sel.options.filter(o => o.value === 'pi.*' || SIZES.some(s => o.value === 'pi.' + s)).map(o => o.value),
        [legacyPtr],
        `${loc}/${rowSize}: only the stored legacy value is present`
      );

      const activeSel = f.card.querySelector(`[data-bare="${activeRow}"] .bsel`);
      assert.equal(activeSel.value, 'pi-rpc.large');
      for (const otherSize of SIZES.filter(s => s !== rowSize)) {
        const otherSel = f.card.querySelector(`[data-bare="${otherSize}"] .bsel`);
        assert.equal(
          otherSel.options.some(o => o.value === 'pi.*' || o.value === 'pi' || SIZES.some(s => o.value === 'pi.' + s)),
          false,
          `${loc}/${otherSize}: no legacy pi choice exposed`
        );
      }
    }
  }

  // Mixed legacy + active project bare and route node case: unrelated save keeps legacy pointers intact.
  const mixedProject = {
    nodes: { review: { '*': 'pi.small' }, explore: { '*': 'pi-rpc.*' } },
    bare: { small: 'pi.*', medium: 'pi.medium', large: 'pi-rpc.large' }
  };
  const f1 = await mountEditor({
    scope: 'project',
    storedGlobal: { nodes: { review: { '*': 'pi.small' } } },
    storedProject: plain(mixedProject)
  });
  assert.equal(f1.card.querySelector('[data-id="h:pi"] [data-tier-retired="pi"]').textContent, enTable['js.settings.tier_routing.retired_pi']);
  assert.equal(f1.card.querySelector('[data-id="h:pi-rpc"] .tn').textContent, 'Pi');
  selectNode(f1.card, 'review');
  const revTarget = control(f1.card, '*:target');
  assert.equal(revTarget.value, 'harness:pi');
  assert.equal(control(f1.card, '*:size').value, 'small');
  assert.equal(revTarget.options.find(o => o.value === 'harness:pi').textContent, 'pi (retired → werk)');
  selectNode(f1.card, 'explore');
  const expTarget = control(f1.card, '*:target');
  assert.equal(expTarget.value, 'harness:pi-rpc');
  assert.equal(expTarget.options.some(o => o.value === 'harness:pi'), false);

  selectNode(f1.card, 'implement');
  change(control(f1.card, '*:target'), 'harness:codex');
  await tick();
  const req1 = await saveRouting(f1);
  assert.deepEqual(req1.value.bare, { small: 'pi.*', medium: 'pi.medium', large: 'pi-rpc.large' });
  assert.equal(req1.value.nodes.review['*'], 'pi.small');
  assert.equal(req1.value.nodes.explore['*'], 'pi-rpc.*');
  assert.equal(req1.value.nodes.implement['*'], 'codex.*');
  assert.equal(f1.card.querySelector('[data-bare="small"] .bsel').value, 'pi.*');
  assert.equal(f1.card.querySelector('[data-bare="medium"] .bsel').value, 'pi.medium');

  // Fresh active Pi bare selection writes canonical pi-rpc.small without altering existing legacy pointers.
  const f2 = await mountEditor({
    scope: 'project',
    storedProject: plain(mixedProject)
  });
  const xlargeSel = f2.card.querySelector('[data-bare="xlarge"] .bsel');
  assert.equal(xlargeSel.options.find(o => o.value === 'pi-rpc.small').textContent, 'pi.small');
  change(xlargeSel, 'pi-rpc.small');
  await tick();
  const req2 = await saveRouting(f2);
  assert.deepEqual(req2.value.bare, {
    small: 'pi.*',
    medium: 'pi.medium',
    large: 'pi-rpc.large',
    xlarge: 'pi-rpc.small'
  });
  assert.equal(req2.value.nodes.review['*'], 'pi.small');
});

const dispatchPolicy = (f, names) => f.doc.dispatchEvent({ type: 'ws-account-changed', detail: { disabled_harnesses: names } });
const disabledRef = (table, h) => table['js.settings.tier_routing.disabled.reference'].replace('{0}', h);
const disabledOpt = (table, h) => table['js.settings.tier_routing.disabled.option'].replace('{0}', h);
const retiredLabel = table => 'pi (' + table['js.settings.tier_routing.retired_pi'] + ')';

function mountComboboxVm(fetchImpl) {
  const listeners = {};
  const doc = {
    addEventListener(type, fn) { (listeners[type] ||= []).push(fn); },
    removeEventListener(type, fn) { listeners[type] = (listeners[type] || []).filter(f => f !== fn); },
    dispatchEvent(evt) { (listeners[evt.type] || []).slice().forEach(fn => fn(evt)); return true; }
  };
  const win = {
    wsT: (key, ...args) => String(enTable[key] !== undefined ? enTable[key] : key).replace(/\{(\d+)\}/g, (m, i) => args[Number(i)] !== undefined ? String(args[Number(i)]) : m),
    addEventListener() {}, removeEventListener() {}, document: doc
  };
  win.window = win;
  const sandbox = { window: win, document: doc, fetch: fetchImpl, setTimeout: () => 1, clearTimeout() {}, Promise };
  vm.createContext(sandbox);
  vm.runInContext(fs.readFileSync(path.join(assetsDir, 'dashboard-settings-combobox.js'), 'utf8'), sandbox, { filename: 'dashboard-settings-combobox.js' });
  return { win, doc, cb: win.WsSettingsCombobox };
}

test('single and multiple disabled harnesses warn across editor surfaces, filter new targets, preserve stored graph and restore on re-enable', async () => {
  const stored = {
    nodes: { review: { '*': 'codex.*', large: 'agy.large' }, explore: { '*': 'agy.*' } },
    bundles: { 'codex-bundle': { harness: 'codex', model: 'm' } }
  };
  const f = await mountEditor({ storedGlobal: plain(stored) });
  const before = plain(f.state.scopes.global.cur);
  assert.deepEqual(before, stored);
  dispatchPolicy(f, ['codex', 'agy']);
  assert.deepEqual(plain(f.state.scopes.global.cur), before, 'stored graph and drafts stay untouched');
  assert.deepEqual(plain(f.state.view.disabled_harnesses), ['codex', 'agy']);
  const review = f.card.querySelector('[data-node="review"]');
  assert.ok(review.classList.contains('tr-disabled'));
  assert.equal(review.dataset.tierDisabled, 'codex');
  assert.equal(review.dataset.tierUnavailable, 'codex');
  assert.equal(review.title, disabledRef(enTable, 'codex'));
  assert.equal(review.querySelector('.tr-disabled-tag').textContent, enTable['js.settings.tier_routing.disabled.tag']);
  const explore = f.card.querySelector('[data-node="explore"]');
  assert.equal(explore.dataset.tierDisabled, 'agy');
  assert.equal(explore.querySelector('.tr-disabled-tag').textContent, enTable['js.settings.tier_routing.disabled.tag']);
  const pin = review.querySelector('.pin[data-selector="large"]');
  assert.ok(pin.classList.contains('tr-disabled'));
  assert.equal(pin.dataset.tierDisabled, 'agy');
  for (const h of ['codex', 'agy']) {
    const term = f.card.querySelector('[data-id="h:' + h + '"]');
    assert.ok(term, 'stored ' + h + ' terminal stays visible');
    assert.ok(term.classList.contains('tr-disabled'));
    assert.equal(term.dataset.tierDisabled, h);
    assert.equal(term.title, disabledRef(enTable, h));
    assert.equal(term.querySelector('.tr-disabled-tag').textContent, enTable['js.settings.tier_routing.disabled.tag']);
  }
  assert.equal(f.card.querySelector('[data-id="h:claude"]').classList.contains('tr-disabled'), false);
  selectNode(f.card, 'review');
  const reviewTarget = control(f.card, '*:target');
  assert.equal(reviewTarget.value, 'harness:codex');
  const codexOpt = reviewTarget.options.find(o => o.value === 'harness:codex');
  assert.equal(codexOpt.disabled, true);
  assert.equal(codexOpt.dataset.tierDisabled, 'codex');
  assert.equal(codexOpt.textContent, disabledOpt(enTable, 'codex'));
  assert.equal(reviewTarget.options.some(o => o.value === 'harness:agy'), false, 'unused disabled harness filtered');
  assert.ok(reviewTarget.options.some(o => o.value === 'harness:claude' && !o.disabled));
  assert.equal(f.card.querySelector('[data-tier-inspector] .tr-disabled-ref').textContent, disabledRef(enTable, 'codex'));
  selectNode(f.card, 'explore');
  const exploreTarget = control(f.card, '*:target');
  assert.equal(exploreTarget.value, 'harness:agy');
  const agyOpt = exploreTarget.options.find(o => o.value === 'harness:agy');
  assert.equal(agyOpt.disabled, true);
  assert.equal(agyOpt.dataset.tierDisabled, 'agy');
  assert.equal(exploreTarget.options.some(o => o.value === 'harness:codex'), false);
  assert.equal(f.card.querySelector('[data-tier-inspector] .tr-disabled-ref').textContent, disabledRef(enTable, 'agy'));
  f.card.querySelector('.tr-add-group').click();
  const grp = f.card.querySelector('.grp-target');
  assert.ok(!grp.options.some(o => o.value === 'codex.*' || o.value === 'agy.*'));
  assert.ok(grp.options.some(o => o.value === 'claude.*'));
  assert.ok(grp.options.some(o => o.value === 'pi-rpc.*'));
  selectNode(f.card, 'implement');
  change(control(f.card, '*:target'), 'harness:claude');
  await tick();
  await tick();
  const req = await saveRouting(f);
  assert.equal(req.value.nodes.review['*'], 'codex.*');
  assert.equal(req.value.nodes.review.large, 'agy.large');
  assert.equal(req.value.nodes.explore['*'], 'agy.*');
  assert.equal(req.value.bundles['codex-bundle'].harness, 'codex');
  assert.deepEqual(plain(f.state.view.disabled_harnesses), ['codex', 'agy']);
  assert.equal(f.card.querySelector('[data-node="review"]').dataset.tierDisabled, 'codex');
  dispatchPolicy(f, []);
  assert.deepEqual(plain(f.state.view.disabled_harnesses), []);
  assert.equal(f.card.querySelector('[data-node="review"]').classList.contains('tr-disabled'), false);
  assert.equal(f.card.querySelector('[data-node="review"] .tr-disabled-tag'), null);
  assert.equal(f.card.querySelector('[data-id="h:codex"]').classList.contains('tr-disabled'), false);
  selectNode(f.card, 'review');
  const reTarget = control(f.card, '*:target');
  assert.equal(reTarget.value, 'harness:codex');
  assert.equal(reTarget.options.find(o => o.value === 'harness:codex').disabled, false);
  assert.ok(reTarget.options.some(o => o.value === 'harness:agy' && !o.disabled));
  assert.equal(f.card.querySelector('[data-tier-inspector] .tr-disabled-ref'), null);
  assert.deepEqual(plain(f.state.scopes.global.cur).nodes.review, { '*': 'codex.*', large: 'agy.large' });
});

test('stale preview responses cannot restore disabled warnings or block re-enable while drafts survive', async () => {
  const f = await mountEditor({ storedGlobal: { nodes: { review: { '*': 'codex.*' } } } });
  selectNode(f.card, 'review');
  change(control(f.card, '*:target'), 'harness:agy');
  dispatchPolicy(f, ['agy', 'codex']);
  assert.deepEqual(plain(f.state.scopes.global.cur).nodes.review, { '*': 'agy.*' }, 'draft stays local');
  await tick();
  await tick();
  assert.equal(f.previews.length, 1);
  assert.deepEqual(plain(f.state.view.disabled_harnesses), ['agy', 'codex']);
  assert.equal(f.card.querySelector('[data-node="review"]').dataset.tierDisabled, 'agy');
  assert.equal(f.card.querySelector('[data-tier-inspector] .tr-disabled-ref').textContent, disabledRef(enTable, 'agy'));
  assert.deepEqual(plain(f.state.scopes.global.cur).nodes.review, { '*': 'agy.*' });

  const g = await mountEditor({
    unavailable: { codex: 'disabled_harness: harness "codex" is disabled' },
    storedGlobal: { nodes: { review: { '*': 'codex.*' } } }
  });
  assert.equal(g.card.querySelector('[data-node="review"]').dataset.tierDisabled, 'codex', 'legacy refusal still warns before live policy');
  selectNode(g.card, 'implement');
  change(control(g.card, '*:target'), 'harness:claude');
  dispatchPolicy(g, []);
  await tick();
  await tick();
  assert.equal(g.previews.length, 1);
  assert.deepEqual(plain(g.state.view.disabled_harnesses), []);
  const node = g.card.querySelector('[data-node="review"]');
  assert.equal(node.classList.contains('tr-disabled'), false, 'stale preview refusal scrubbed');
  assert.equal(node.querySelector('.tr-disabled-tag'), null);
  assert.equal(g.state.view.nodes.find(n => n.name === 'review').routes[0].unavailable, undefined);
  assert.equal(Object.hasOwn(g.state.view.unavailable, 'codex'), false);
  assert.equal(g.card.querySelector('[data-id="h:codex"]').classList.contains('tr-disabled'), false);
  assert.deepEqual(plain(g.state.scopes.global.cur).nodes, { review: { '*': 'codex.*' }, implement: { '*': 'claude.*' } });
});

test('live bundle modal and matrix reflect disabled harnesses without losing stored values or modal drafts, and new bundles only seed enabled harnesses', async () => {
  const f = await mountEditor({ storedGlobal: {
    bundles: {
      a: { harness: 'codex', model: 'm' },
      multi: { slots: { small: { harness: 'codex', model: 'm' }, large: { harness: 'claude', model: 'c' } } },
      retired: { harness: 'pi', model: 'old' },
      direct: { harness: 'pi-rpc', model: 'direct' }
    },
    nodes: { review: { '*': 'codex.*' } }
  } });
  openBundle(f, 'multi');
  let d = modal(f);
  const smallInput = d.querySelector('[data-editor-row="small"] .tr-bundle-model');
  smallInput.value = 'edited-model';
  smallInput.dispatchEvent({ type: 'input', bubbles: true });
  dispatchPolicy(f, ['codex']);
  d = modal(f);
  assert.equal(d.querySelector('[data-editor-row="small"] .tr-bundle-model').value, 'edited-model', 'modal draft survives');
  assert.equal(d.querySelector('[data-editor-row="small"]').dataset.tierDisabled, 'codex');
  let sel = d.querySelector('[data-editor-row="small"] .tr-bundle-harness');
  assert.equal(sel.value, 'codex');
  let opt = sel.options.find(o => o.value === 'codex');
  assert.equal(opt.disabled, true);
  assert.equal(opt.dataset.tierDisabled, 'codex');
  assert.equal(opt.textContent, disabledOpt(enTable, 'codex'));
  const matrix = f.card.querySelector('[data-bundle-matrix="global"]');
  assert.equal(matrix.querySelector('[data-bundle-row="multi"]').dataset.tierDisabled, 'codex');
  assert.equal(matrix.querySelector('[data-bundle-row="a"]').dataset.tierDisabled, 'codex');
  assert.equal(matrix.querySelector('[data-bundle-row="direct"]').dataset.tierDisabled, undefined);
  dispatchPolicy(f, []);
  d = modal(f);
  assert.equal(d.querySelector('[data-editor-row="small"] .tr-bundle-model').value, 'edited-model');
  assert.equal(d.querySelector('[data-editor-row="small"]').dataset.tierDisabled, undefined);
  sel = d.querySelector('[data-editor-row="small"] .tr-bundle-harness');
  assert.equal(sel.value, 'codex');
  assert.equal(sel.options.find(o => o.value === 'codex').disabled, false);
  assert.equal(f.card.querySelector('[data-bundle-matrix="global"] [data-bundle-row="multi"]').dataset.tierDisabled, undefined);
  d.querySelector('.bm-cancel-btn').click();
  dispatchPolicy(f, ['werk']);
  openBundle(f, 'retired');
  d = modal(f);
  sel = d.querySelector('.tr-bundle-harness');
  assert.equal(sel.value, 'pi');
  opt = sel.options.find(o => o.value === 'pi');
  assert.equal(opt.disabled, true);
  assert.equal(opt.dataset.tierDisabled, 'werk');
  assert.equal(opt.textContent, retiredLabel(enTable) + ' (' + enTable['js.settings.tier_routing.disabled.tag'] + ')');
  assert.equal(sel.options.find(o => o.value === 'pi-rpc').disabled, false);
  d.querySelector('.bm-cancel-btn').click();
  openBundle(f, 'direct');
  d = modal(f);
  sel = d.querySelector('.tr-bundle-harness');
  assert.equal(sel.value, 'pi-rpc');
  assert.equal(sel.options.find(o => o.value === 'pi-rpc').disabled, false);
  d.querySelector('.bm-cancel-btn').click();
  dispatchPolicy(f, ['claude', 'codex', 'agy', 'werk']);
  f.card.querySelector('.addb').click();
  d = modal(f);
  sel = d.querySelector('.tr-bundle-harness');
  assert.equal(sel.value, 'pi-rpc');
  assert.deepEqual(sel.options.map(o => o.value), ['pi-rpc']);
  d.querySelector('.bm-cancel-btn').click();
});

test('retired Pi follows Werk disable while explicit Pi alias stays independent and stored values survive re-enable', async () => {
  const f = await mountEditor({ storedGlobal: {
    nodes: { review: { '*': 'pi.small' }, explore: { '*': 'pi-rpc.*' } },
    bundles: { old: { harness: 'pi', model: 'old' }, direct: { harness: 'pi-rpc', model: 'direct' } }
  } });
  dispatchPolicy(f, ['werk']);
  assert.equal(f.card.querySelector('[data-node="review"]').dataset.tierDisabled, 'werk');
  assert.equal(f.card.querySelector('[data-node="review"]').title, disabledRef(enTable, 'werk'));
  assert.equal(f.card.querySelector('[data-node="explore"]').dataset.tierDisabled, undefined);
  const piTerm = f.card.querySelector('[data-id="h:pi"]');
  assert.ok(piTerm.classList.contains('tr-disabled'));
  assert.equal(piTerm.dataset.tierDisabled, 'werk');
  assert.equal(f.card.querySelector('[data-id="h:pi-rpc"]').classList.contains('tr-disabled'), false);
  selectNode(f.card, 'review');
  let target = control(f.card, '*:target');
  assert.equal(target.value, 'harness:pi');
  let piOpt = target.options.find(o => o.value === 'harness:pi');
  assert.equal(piOpt.disabled, true);
  assert.equal(piOpt.dataset.tierDisabled, 'werk');
  assert.equal(piOpt.textContent, retiredLabel(enTable) + ' (' + enTable['js.settings.tier_routing.disabled.tag'] + ')');
  assert.equal(target.options.find(o => o.value === 'harness:pi-rpc').textContent, 'Pi');
  assert.equal(target.options.find(o => o.value === 'harness:pi-rpc').disabled, false);
  assert.equal(f.card.querySelector('[data-tier-inspector] .tr-disabled-ref').textContent, disabledRef(enTable, 'werk'));
  selectNode(f.card, 'explore');
  target = control(f.card, '*:target');
  assert.equal(target.value, 'harness:pi-rpc');
  assert.equal(target.options.find(o => o.value === 'harness:pi-rpc').textContent, 'Pi');
  assert.equal(target.options.find(o => o.value === 'harness:pi-rpc').disabled, false);
  assert.equal(f.card.querySelector('[data-tier-inspector] .tr-disabled-ref'), null);
  dispatchPolicy(f, ['pi-rpc']);
  assert.equal(f.card.querySelector('[data-node="review"]').dataset.tierDisabled, undefined);
  assert.equal(f.card.querySelector('[data-node="explore"]').dataset.tierDisabled, 'pi-rpc');
  target = control(f.card, '*:target');
  assert.equal(target.value, 'harness:pi-rpc');
  assert.equal(target.options.find(o => o.value === 'harness:pi-rpc').disabled, true);
  assert.equal(target.options.find(o => o.value === 'harness:pi-rpc').textContent, 'Pi (' + enTable['js.settings.tier_routing.disabled.tag'] + ')');
  selectNode(f.card, 'review');
  target = control(f.card, '*:target');
  assert.equal(target.value, 'harness:pi');
  assert.equal(target.options.find(o => o.value === 'harness:pi').disabled, false);
  assert.equal(target.options.find(o => o.value === 'harness:pi').textContent, retiredLabel(enTable));
  assert.equal(target.options.some(o => o.value === 'harness:pi-rpc'), false);
  dispatchPolicy(f, []);
  assert.equal(f.card.querySelector('[data-node="review"]').classList.contains('tr-disabled'), false);
  assert.equal(f.card.querySelector('[data-node="explore"]').classList.contains('tr-disabled'), false);
  assert.deepEqual(plain(f.state.scopes.global.cur).nodes, { review: { '*': 'pi.small' }, explore: { '*': 'pi-rpc.*' } });
});

test('stale combobox choices responses are rejected across policy generations and cached policy updates restore choices', async () => {
  const pending = [];
  const { doc, cb } = mountComboboxVm(url => new Promise(resolve => pending.push({ url, resolve })));
  const reply = payload => ({ ok: true, status: 200, json: async () => payload });
  const stale = cb.loadChoices();
  assert.equal(pending.length, 1);
  assert.equal(pending[0].url, '/support/choices');
  doc.dispatchEvent({ type: 'ws-account-changed', detail: { disabled_harnesses: ['claude'] } });
  assert.deepEqual(Array.from(cb.disabledHarnesses()), ['claude']);
  pending.shift().resolve(reply({ harnesses: [{ harness: 'claude', models: [{ id: 'c' }] }, { harness: 'codex', models: [{ id: 'x' }] }], disabled_harnesses: ['codex'] }));
  assert.equal(await stale, undefined, 'stale response resolves without committing');
  assert.deepEqual(Array.from(cb.disabledHarnesses()), ['claude'], 'stale payload policy ignored');
  assert.ok(cb.backendOptions('codex').some(o => o.id === 'codex' && !o.disabled));
  assert.ok(!cb.backendOptions('').some(o => o.id === 'claude'), 'current policy still filters claude');
  const fresh = cb.loadChoices();
  assert.equal(pending.length, 1);
  pending.shift().resolve(reply({ harnesses: [{ harness: 'claude', models: [{ id: 'c' }] }, { harness: 'codex', models: [{ id: 'x' }] }], disabled_harnesses: ['claude'] }));
  const data = await fresh;
  assert.deepEqual(Array.from(data.harnesses, h => h.harness), ['codex']);
  assert.deepEqual(Array.from(cb.modelOptions('codex'), o => o.id), ['x']);
  assert.deepEqual(Array.from(cb.modelOptions('claude')), []);
  const claudeOpt = cb.backendOptions('claude').find(o => o.id === 'claude');
  assert.equal(claudeOpt.disabled, true);
  assert.equal(claudeOpt.tag, enTable['js.settings.tier_routing.disabled.tag']);
  cb.setDisabledHarnesses(['codex']);
  assert.deepEqual(Array.from(cb.modelOptions('codex')), []);
  assert.equal(cb.backendOptions('codex').find(o => o.id === 'codex').disabled, true);
  assert.deepEqual(Array.from(cb.modelOptions('claude'), o => o.id), ['c']);
  cb.setDisabledHarnesses([]);
  assert.deepEqual(Array.from(cb.modelOptions('codex'), o => o.id), ['x']);
  assert.equal(cb.backendOptions('codex').find(o => o.id === 'codex').disabled, undefined);
  assert.equal(pending.length, 0);
});

test('bare options filter disabled bundle selectors while preserving stored references read-only and restoring on re-enable', async () => {
  const f = await mountEditor({
    scope: 'project',
    storedGlobal: { bundles: {
      'single-off': { harness: 'codex', model: 'm' },
      'single-on': { harness: 'claude', model: 'c' },
      retired: { harness: 'pi', model: 'old' },
      direct: { harness: 'pi-rpc', model: 'p' },
      mixed: { slots: { small: { harness: 'codex', model: 'ms' }, large: { harness: 'claude', model: 'ml' } } }
    } },
    storedProject: { bare: { small: 'single-off', medium: 'mixed:small', large: 'mixed:large', xlarge: 'mixed:medium' } }
  });
  const before = plain(f.state.scopes.project.cur);
  dispatchPolicy(f, ['codex', 'werk']);
  assert.deepEqual(plain(f.state.scopes.project.cur), before, 'stored bare draft preserved');
  const selectOf = size => f.card.querySelector('[data-bare="' + size + '"] .bsel');
  for (const row of f.card.querySelectorAll('[data-bare]')) {
    const opts = row.querySelector('.bsel').options;
    const vals = opts.map(o => o.value);
    for (const gone of ['single-off', 'retired', 'mixed:small']) {
      assert.ok(!opts.some(o => o.value === gone && !o.disabled), row.dataset.bare + ': disabled selector ' + gone + ' is not pickable');
    }
    assert.ok(vals.includes('single-on') && vals.includes('direct'), 'enabled bundles stay offered');
    assert.ok(vals.includes('mixed:large') && vals.includes('mixed:medium'), 'enabled and missing mixed slots stay offered');
  }
  for (const size of ['large', 'xlarge']) {
    const vals = selectOf(size).options.map(o => o.value);
    assert.ok(!vals.includes('single-off') && !vals.includes('retired') && !vals.includes('mixed:small'), size + ': unused disabled bundle selectors filtered');
  }
  assert.ok(!selectOf('small').options.some(o => o.value === 'mixed:*'), 'mixed :* filters a disabled source-size slot');
  for (const size of ['medium', 'large', 'xlarge']) assert.ok(selectOf(size).options.some(o => o.value === 'mixed:*'), size + ': mixed :* stays when source size is enabled or missing');
  for (const [size, ptr, harness] of [['small', 'single-off', 'codex'], ['medium', 'mixed:small', 'codex']]) {
    const sel = selectOf(size), opt = sel.options.find(o => o.value === ptr), row = f.card.querySelector('[data-bare="' + size + '"]');
    assert.equal(sel.value, ptr, size + ': stored value kept');
    assert.equal(opt.disabled, true, size + ': stored disabled option is read-only');
    assert.equal(opt.dataset.tierDisabled, harness);
    assert.equal(opt.textContent, disabledOpt(enTable, ptr));
    assert.ok(row.classList.contains('tr-disabled'));
    assert.equal(row.dataset.tierDisabled, harness);
    assert.equal(row.querySelector('.tr-disabled-ref').textContent, disabledRef(enTable, harness));
  }
  assert.equal(selectOf('large').value, 'mixed:large');
  assert.equal(selectOf('large').options.find(o => o.value === 'mixed:large').disabled, false);
  assert.equal(f.card.querySelector('[data-bare="large"]').classList.contains('tr-disabled'), false);
  assert.equal(selectOf('xlarge').value, 'mixed:medium');
  assert.equal(selectOf('xlarge').options.find(o => o.value === 'mixed:medium').disabled, false, 'missing slot stays selectable');
  assert.equal(f.card.querySelector('[data-bare="xlarge"]').classList.contains('tr-disabled'), false);
  dispatchPolicy(f, []);
  const small2 = selectOf('small'), medium2 = selectOf('medium');
  assert.equal(small2.options.find(o => o.value === 'single-off').disabled, false);
  assert.equal(f.card.querySelector('[data-bare="small"]').classList.contains('tr-disabled'), false);
  assert.equal(medium2.options.find(o => o.value === 'mixed:small').disabled, false);
  assert.equal(f.card.querySelector('[data-bare="medium"]').classList.contains('tr-disabled'), false);
  assert.ok(selectOf('small').options.some(o => o.value === 'mixed:*'));

  const r = await mountEditor({
    scope: 'project',
    storedGlobal: { bundles: { retired: { harness: 'pi', model: 'old' }, direct: { harness: 'pi-rpc', model: 'p' } } },
    storedProject: { bare: { small: 'retired', medium: 'direct' } }
  });
  dispatchPolicy(r, ['werk']);
  let retiredSel = r.card.querySelector('[data-bare="small"] .bsel'), directSel = r.card.querySelector('[data-bare="medium"] .bsel');
  assert.ok(!retiredSel.options.some(o => o.value === 'retired' && !o.disabled), 'disabled stored reference is not pickable');
  assert.equal(retiredSel.value, 'retired');
  assert.equal(retiredSel.options.find(o => o.value === 'retired').disabled, true);
  assert.equal(retiredSel.options.find(o => o.value === 'retired').dataset.tierDisabled, 'werk');
  assert.equal(r.card.querySelector('[data-bare="small"]').querySelector('.tr-disabled-ref').textContent, disabledRef(enTable, 'werk'));
  assert.equal(directSel.options.find(o => o.value === 'direct').disabled, false);
  dispatchPolicy(r, ['pi-rpc']);
  retiredSel = r.card.querySelector('[data-bare="small"] .bsel');
  directSel = r.card.querySelector('[data-bare="medium"] .bsel');
  assert.equal(retiredSel.options.find(o => o.value === 'retired').disabled, false);
  assert.equal(directSel.options.find(o => o.value === 'direct').disabled, true);
  assert.equal(directSel.options.find(o => o.value === 'direct').dataset.tierDisabled, 'pi-rpc');
  assert.equal(r.card.querySelector('[data-bare="medium"]').querySelector('.tr-disabled-ref').textContent, disabledRef(enTable, 'Pi'));
});

test('inspector and group filter disabled bundle selectors, preserve stored bundle warnings read-only, and keep bundle editing reachable', async () => {
  const stored = {
    bundles: {
      'single-off': { harness: 'codex', model: 'm' },
      'single-on': { harness: 'claude', model: 'c' },
      mixed: { slots: { small: { harness: 'codex', model: 'ms' }, large: { harness: 'claude', model: 'ml' } } },
      'sparse-off': { slots: { small: { harness: 'codex', model: 's' } } },
      'mixed-off': { slots: {
        small: { harness: 'codex', model: 's' }, medium: { harness: 'codex', model: 'm' },
        large: { harness: 'codex', model: 'l' }, xlarge: { harness: 'codex', model: 'xl' }
      } }
    },
    nodes: { review: { '*': 'single-off' }, explore: { '*': 'mixed:small' }, implement: { small: 'mixed:*' } }
  };
  const f = await mountEditor({ storedGlobal: plain(stored) });
  dispatchPolicy(f, ['codex']);
  assert.deepEqual(plain(f.state.scopes.global.cur), stored, 'stored graph preserved');
  selectNode(f.card, 'review');
  let target = control(f.card, '*:target');
  assert.equal(target.value, 'bundle:single-off');
  let opt = target.options.find(o => o.value === 'bundle:single-off');
  assert.equal(opt.disabled, true);
  assert.equal(opt.dataset.tierDisabled, 'codex');
  assert.equal(opt.textContent, disabledOpt(enTable, 'single-off'));
  assert.ok(!target.options.some(o => o.value === 'bundle:mixed-off'), 'all-disabled mixed bundle filtered');
  assert.ok(target.options.some(o => o.value === 'bundle:mixed'), 'mixed bundle with an enabled slot stays offered');
  assert.ok(target.options.some(o => o.value === 'bundle:single-on'));
  assert.equal(control(f.card, '*:size').disabled, true);
  assert.equal(f.card.querySelector('[data-tier-inspector] .tr-disabled-ref').textContent, disabledRef(enTable, 'codex'));

  selectNode(f.card, 'explore');
  target = control(f.card, '*:target');
  assert.equal(target.value, 'bundle:mixed');
  assert.equal(target.options.find(o => o.value === 'bundle:mixed').disabled, true, 'stored disabled bundle target option is read-only');
  let size = control(f.card, '*:size');
  assert.equal(size.value, 'small');
  opt = size.options.find(o => o.value === 'small');
  assert.equal(opt.disabled, true);
  assert.equal(opt.dataset.tierDisabled, 'codex');
  assert.equal(opt.textContent, disabledOpt(enTable, 'small'));
  assert.ok(size.options.some(o => o.value === 'large' && !o.disabled), 'enabled mixed slot stays selectable');
  assert.ok(size.options.some(o => o.value === 'medium' && !o.disabled), 'missing mixed slot unchanged');
  assert.equal(f.card.querySelector('[data-tier-inspector] .tr-disabled-ref').textContent, disabledRef(enTable, 'codex'));
  change(size, 'large');
  await tick();
  assert.equal(plain(f.state.scopes.global.cur).nodes.explore['*'], 'mixed:large', 'stored disabled pointer can be repaired to an enabled slot');

  selectNode(f.card, 'implement');
  target = control(f.card, '*:target');
  assert.ok(!target.options.some(o => o.value === 'bundle:single-off'));
  assert.ok(!target.options.some(o => o.value === 'bundle:mixed-off'));
  assert.ok(target.options.some(o => o.value === 'bundle:mixed'));
  change(target, 'bundle:mixed');
  await tick();
  size = control(f.card, '*:size');
  assert.ok(!size.options.some(o => o.value === 'small'), 'new mixed bundle choice filters disabled slot');
  assert.ok(size.options.some(o => o.value === 'large' && !o.disabled));
  change(size, 'large');
  await tick();
  assert.equal(plain(f.state.scopes.global.cur).nodes.implement['*'], 'mixed:large');
  openExceptions(f.card);
  const excTarget = control(f.card, 'small:target'), excSize = control(f.card, 'small:size');
  assert.equal(excTarget.value, 'bundle:mixed');
  assert.equal(excTarget.options.find(o => o.value === 'bundle:mixed').disabled, true, 'stored :* with known disabled source size is read-only');
  assert.equal(excSize.value, '*');
  assert.equal(excSize.options.find(o => o.value === '*').disabled, true);
  assert.ok(!excSize.options.some(o => o.value === 'small'), 'source-size slot filtered for exception');
  assert.equal(f.card.querySelector('[data-exception="small"] .tr-disabled-ref').textContent, disabledRef(enTable, 'codex'));

  f.card.querySelector('.tr-add-group').click();
  const grp = f.card.querySelector('.grp-target');
  for (const ptr of ['single-off', 'mixed-off:*', 'sparse-off:*']) {
    assert.ok(!grp.options.some(o => o.value === ptr), ptr + ' has no enabled target for the new group');
  }
  assert.ok(grp.options.some(o => o.value === 'mixed:*'));
  assert.ok(grp.options.some(o => o.value === 'single-on'));
  grp.value = 'mixed:*';
  f.card.querySelector('.grp-form input').value = 'new-group';
  f.card.querySelector('.grp-form').dispatchEvent({ type: 'submit', bubbles: true });
  await tick();
  assert.equal(plain(f.state.scopes.global.cur).nodes['new-group']['*'], 'mixed:*');

  openBundle(f, 'single-off');
  assert.equal(modal(f).querySelector('.tr-bundle-harness').value, 'codex', 'disabled bundle definition stays editable');
  modal(f).querySelector('.bm-cancel-btn').click();
  dispatchPolicy(f, []);
  selectNode(f.card, 'review');
  target = control(f.card, '*:target');
  assert.equal(target.options.find(o => o.value === 'bundle:single-off').disabled, false);
  assert.equal(f.card.querySelector('[data-tier-inspector] .tr-disabled-ref'), null);
});

// ---- v2 live-source prototype: tier insignia, active-only pins, calm/vivid wires, 5-split drag matrix
test('shared #agisland tier SVG insignia replaces letter marks on cards, strips, tooltips and inspector', async () => {
  const f = await mountEditor({storedGlobal: {
    nodes: {'ticket-impl': {'*': 'implement:*', small: 'claude.small'}, review: {'*': 'codex.*', xlarge: 'claude.large'}},
    bundles: {muse: {slots: {small: {harness: 'codex', model: 's'}, medium: {harness: 'codex', model: 'm'}, large: {harness: 'codex', model: 'l'}, xlarge: {harness: 'codex', model: 'x'}}}}
  }});
  const G = f.win.WsTierGraph;
  const shapes = size => G.tierBadgeSvg(size).children.map(c => [c.tagName.toLowerCase(), c.attrs]);
  assert.equal(G.tierBadgeSvg('small').getAttribute('viewBox'), '0 0 10 10');
  assert.deepEqual(shapes('small'), [['circle', {cx: '5', cy: '5', r: '1.5', fill: '#b9c0cb'}]]);
  assert.deepEqual(shapes('medium'), [
    ['circle', {cx: '3.4', cy: '5', r: '1.25', fill: '#6cbcf5'}],
    ['circle', {cx: '6.6', cy: '5', r: '1.25', fill: '#6cbcf5'}]
  ]);
  assert.deepEqual(shapes('large'), [
    ['circle', {cx: '5', cy: '3.1', r: '1.1', fill: '#f2bb4a'}],
    ['circle', {cx: '3.2', cy: '6.2', r: '1.1', fill: '#f2bb4a'}],
    ['circle', {cx: '6.8', cy: '6.2', r: '1.1', fill: '#f2bb4a'}]
  ]);
  assert.deepEqual(shapes('xlarge'), [
    ['circle', {cx: '5', cy: '5', r: '4.2', fill: 'none', stroke: '#ffd36b', 'stroke-width': '.7', opacity: '.8'}],
    ['path', {d: 'M5 1.4L6.08 3.92L8.6 5L6.08 6.08L5 8.6L3.92 6.08L1.4 5L3.92 3.92Z', fill: '#ffd36b'}]
  ]);
  const icon = G.tierIcon('medium');
  assert.equal(icon.dataset.tierIcon, 'medium');
  assert.ok(icon.classList.contains('tier-ico'));
  assert.equal(icon.querySelector('svg.tier-svg').dataset.tierSvg, 'medium');
  assert.equal(icon.getAttribute('aria-label'), 'Medium');

  // Cards: glyph replaces the S/M/L/XL text on leaves and single sources.
  const leaf = f.card.querySelector('[data-node="ticket-impl"] .szl');
  assert.equal(leaf.dataset.tierIcon, 'large');
  assert.equal(leaf.textContent, '');
  assert.equal(leaf.querySelectorAll('circle').length, 3);
  assert.equal(f.card.querySelector('[data-node="worker-supervisor-triage"] .szl').dataset.tierIcon, 'small');
  assert.equal(f.card.querySelector('[data-node="worker-supervisor-triage"] .szl').querySelectorAll('circle').length, 1);
  // Horizontal 4-split strips use the same glyphs for S/M/L/XL only; the outer
  // card margin handles the wildcard "*" interaction without a star segment.
  const segs = f.card.querySelectorAll('[data-node="review"] .tstrip.src .tseg');
  assert.deepEqual(Array.from(segs).map(s => s.dataset.tierGrab), ['small', 'medium', 'large', 'xlarge']);
  assert.equal(segs.length, 4);
  for (let i = 0; i < 4; i++) assert.equal(segs[i].querySelector('[data-tier-icon]').dataset.tierIcon, ['small', 'medium', 'large', 'xlarge'][i]);
  assert.equal(f.card.querySelector('[data-node="review"] .tstrip.src [data-tier-grab="*"]'), null);
  // Tooltip: header size, requested size row, and exception label all carry glyphs.
  const role = f.card.querySelector('[data-node="ticket-impl"]');
  role.dispatchEvent({type: 'pointerover', bubbles: true});
  const tip = f.card.querySelector('.tr-tip');
  assert.equal(tip.hidden, false);
  assert.equal(tip.querySelector('.sz [data-tier-icon]').dataset.tierIcon, 'large');
  assert.ok(tip.querySelector('dd [data-tier-icon="large"]'), 'requested size row uses the glyph');
  assert.equal(tip.querySelector('dt.tier-dt [data-tier-icon]').dataset.tierIcon, 'small');
  // Inspector: header and every size-exception row use the glyph.
  selectNode(f.card, 'ticket-impl');
  const insp = f.card.querySelector('[data-tier-inspector]');
  assert.equal(insp.querySelector('.sz [data-tier-icon]').dataset.tierIcon, 'large');
  openExceptions(f.card);
  for (const size of SIZES) {
    const row = f.card.querySelector('[data-tier-inspector] [data-exception="' + size + '"]');
    assert.equal(row.querySelector('.sz.big [data-tier-icon]').dataset.tierIcon, size);
    assert.equal(row.querySelector('.sz.big').textContent, '');
  }
});

test('v2 idle pins: four centered tier slots, active explicit output satellites, and outer-margin wildcard', async () => {
  const slot = model => ({harness: 'codex', model});
  const f = await mountEditor({storedGlobal: {
    bundles: {
      muse: {slots: {small: slot('s'), medium: slot('m'), large: slot('l'), xlarge: slot('x')}},
      solo: {harness: 'codex', model: 'qwen4-35b-a3b', effort: 'low'}
    },
    nodes: {
      review: {'*': 'codex.*', xlarge: 'claude.large'},
      explore: {'*': 'codex.*', medium: 'claude.large'},
      converge: {'*': 'codex.small'},
      pure: {'*': 'codex.*'},
      'to-bundle': {'*': 'codex.*', large: 'muse'},
      'ticket-impl': {'*': 'implement:*', small: 'review:large'}
    }
  }});
  const outs = sel => Array.from(f.card.querySelector(sel).querySelectorAll('[data-pin-out]')).map(p => p.dataset.pinOut);
  const ins = sel => Array.from(f.card.querySelector(sel).querySelectorAll('[data-pin-in]')).map(p => p.dataset.pinIn);
  const on = sel => Array.from(f.card.querySelector(sel).querySelectorAll('[data-pin-in].on')).map(p => p.dataset.pinIn);
  const dimIns = sel => Array.from(f.card.querySelector(sel).querySelectorAll('[data-pin-in].dim')).map(p => p.dataset.pinIn);
  const offIns = sel => Array.from(f.card.querySelector(sel).querySelectorAll('[data-pin-in].off')).map(p => p.dataset.pinIn);
  const outStates = sel => SIZES.map(tier => {
    const pin = f.card.querySelector(sel + ' [data-pin-out="' + tier + '"]');
    return pin ? (pin.classList.contains('on') ? 'on' : pin.classList.contains('dim') ? 'dim' : 'plain') : 'missing';
  });
  const SHORT_TIER = {small: 'S', medium: 'M', large: 'L', xlarge: 'XL'};
  // Single-tier-only sources: one centered solid pin, unified drag, no 5-split.
  for (const name of ['worker-supervisor-triage', 'worker-supervisor-alert']) {
    const sel = '[data-node="' + name + '"]';
    assert.deepEqual(outs(sel), ['single'], name);
    const single = f.card.querySelector(sel + ' [data-pin-out="single"]');
    assert.equal(single.dataset.pinTier, 'single');
    assert.ok(single.classList.contains('single') && single.classList.contains('on'));
    assert.equal(f.card.querySelector(sel + ' .tstrip.src'), null, name + ' has no tier strip');
    assert.equal(f.card.querySelectorAll(sel + ' .opins.single').length, 1);
  }
  // Pure fallback: no visible output pin at rest; the outer card margin carries
  // the wildcard grab, and fallback wires anchor at the card edge center.
  assert.deepEqual(outs('[data-node="pure"]'), []);
  assert.equal(f.card.querySelector('[data-node="pure"] [data-pin-out="*"]'), null);
  assert.equal(f.card.querySelectorAll('[data-node="pure"] .pin.star').length, 0);
  assert.equal(f.card.querySelectorAll('[data-node="pure"] .pin.rec').length, 0);
  for (const tier of SIZES) assert.equal(f.card.querySelector('[data-node="pure"] [data-pin-out="' + tier + '"]'), null, 'no idle ' + tier + ' output pin');
  assert.deepEqual(outs('[data-node="converge"]'), [], 'fixed *->slot also has no visible output pin');
  // Mixed nodes: an explicit tier override reveals the full four-tooth output
  // comb in fixed S/M/L/XL order with mapped teeth vivid (.on) and unmapped
  // teeth dim (.dim), all grabbable as explicit selectors.
  assert.deepEqual(outs('[data-node="review"]'), SIZES);
  assert.deepEqual(outs('[data-node="explore"]'), SIZES);
  assert.deepEqual(outs('[data-node="ticket-impl"]'), SIZES);
  assert.deepEqual(outStates('[data-node="review"]'), ['dim', 'dim', 'dim', 'on']);
  assert.deepEqual(outStates('[data-node="explore"]'), ['dim', 'on', 'dim', 'dim']);
  assert.deepEqual(outStates('[data-node="ticket-impl"]'), ['on', 'dim', 'dim', 'dim']);
  for (const [name, mapped] of [['review', 'xlarge'], ['explore', 'medium'], ['ticket-impl', 'small']]) {
    for (const tier of SIZES) {
      const pin = f.card.querySelector('[data-node="' + name + '"] [data-pin-out="' + tier + '"]');
      assert.ok(pin.classList.contains('sat') && !pin.classList.contains('rec'), name + ' ' + tier + ' comb tooth');
      assert.equal(pin.dataset.selector, tier, name + ' ' + tier + ' drag selector');
      assert.equal(pin.dataset.port, '1');
      assert.equal(pin.dataset.pinTier, tier);
      assert.equal(pin.dataset.pinOwner, 'n:' + name);
      assert.ok(!pin.title, name + ' ' + tier + ' tooth carries no native title');
    }
  }
  const sat = f.card.querySelector('[data-node="explore"] [data-pin-out="medium"]');
  assert.ok(sat.classList.contains('sat') && sat.classList.contains('on'));
  assert.equal(sat.dataset.pinTier, 'medium');
  assert.equal(sat.dataset.pinOwner, 'n:explore');
  assert.ok(!sat.title && !f.card.querySelector('[data-node="review"] [data-pin-out="xlarge"]').title);
  assert.deepEqual(Array.from(f.card.querySelectorAll('[data-node="review"] .tstrip.src .tseg')).map(s => s.title), SIZES.map(t => SHORT_TIER[t] + ' — ' + enTable['js.settings.tier_routing.drop.port']), 'center segments keep their titles');
  assert.equal(f.card.querySelectorAll('[data-node="review"] .pin.rec').length, 0);
  // Tunnels keep horizontal strips + 4 tier drop-slot pins [S,M,L,XL]; any
  // mapped input slot shows the comb (mapped on, unmapped dim).
  const tunnelSel = '[data-node="review"]';
  assert.equal(f.card.querySelectorAll(tunnelSel + ' .tstrip.src').length, 1);
  assert.deepEqual(Array.from(f.card.querySelector(tunnelSel + ' .tstrip.src').querySelectorAll('.tseg')).map(s => s.dataset.tierGrab), ['small', 'medium', 'large', 'xlarge']);
  assert.deepEqual(ins(tunnelSel), ['small', 'medium', 'large', 'xlarge']);
  assert.deepEqual(on(tunnelSel), ['large'], 'inbound cross-tier exception lands on the large slot only');
  assert.deepEqual(dimIns(tunnelSel), ['small', 'medium', 'xlarge'], 'unmapped input slots stay visible but dim');
  assert.deepEqual(offIns(tunnelSel), []);
  assert.deepEqual(Array.from(f.card.querySelector(tunnelSel + ' .tstrip.drop').querySelectorAll('.tseg')).map(s => s.dataset.dropSlot), ['small', 'medium', 'large', 'xlarge'].map(s => 'node:review:' + s));
  for (const tier of ['small', 'medium', 'large', 'xlarge']) {
    assert.equal(f.card.querySelector(tunnelSel + ' [data-pin-in="' + tier + '"]').dataset.dropSlot, 'node:review:' + tier);
  }
  // 4-slot terminals: 4 pins in DOM; inactive pins sit off until drag bloom.
  for (const [id, prefix] of [['h:claude', 'harness:claude'], ['h:codex', 'harness:codex'], ['caller', 'caller'], ['@lead', '@lead'], ['b:muse', 'bundle:muse']]) {
    const sel = '[data-id="' + id + '"]';
    assert.ok(f.card.querySelector(sel), id);
    assert.deepEqual(ins(sel), ['small', 'medium', 'large', 'xlarge'], id);
    assert.equal(f.card.querySelectorAll(sel + ' [data-pin-out]').length, 0, id);
    assert.deepEqual(Array.from(f.card.querySelector(sel + ' .tstrip.drop').querySelectorAll('.tseg')).map(s => s.dataset.dropSlot), ['small', 'medium', 'large', 'xlarge'].map(s => prefix + ':' + s), id);
    for (const tier of ['small', 'medium', 'large', 'xlarge']) {
      const pin = f.card.querySelector(sel + ' [data-pin-in="' + tier + '"]');
      assert.equal(pin.dataset.pinOwner, id);
      assert.equal(pin.dataset.dropSlot, prefix + ':' + tier);
    }
  }
  // Incoming lanes light only their exact concrete target satellite; wildcard fallbacks leave zero-mapped terminals clean (.off, no .dim comb).
  assert.deepEqual(on('[data-id="h:codex"]'), ['small'], 'wildcard fallbacks leave all codex pins off; fixed converge lights small');
  assert.deepEqual(dimIns('[data-id="h:codex"]'), ['medium', 'large', 'xlarge']);
  assert.deepEqual(on('[data-id="h:claude"]'), ['large'], 'cross-tier large exception only');
  assert.deepEqual(dimIns('[data-id="h:claude"]'), ['small', 'medium', 'xlarge']);
  assert.deepEqual(on('[data-id="b:muse"]'), ['large'], 'explicit large -> muse lands on the bundle large satellite');
  assert.deepEqual(dimIns('[data-id="b:muse"]'), ['small', 'medium', 'xlarge']);
  assert.deepEqual(on('[data-id="@lead"]'), []);
  assert.deepEqual(dimIns('[data-id="@lead"]'), [], 'zero-mapped targets have no dim comb');
  assert.deepEqual(offIns('[data-id="@lead"]'), ['small', 'medium', 'large', 'xlarge'], 'zero-mapped targets keep hidden bloom pins');
  // 1x1 single-model bundle: one centered input pin, no 5-split, unified card drop.
  const solo = f.card.querySelector('[data-id="b:solo"]');
  assert.equal(solo.querySelectorAll('[data-pin-in]').length, 1);
  const soloPin = solo.querySelector('[data-pin-in="single"]');
  assert.equal(soloPin.dataset.pinTier, 'single');
  assert.equal(soloPin.dataset.pinOwner, 'b:solo');
  assert.ok(soloPin.classList.contains('single') && soloPin.classList.contains('on'));
  assert.equal(solo.querySelectorAll('.ipins.single').length, 1);
  assert.equal(solo.querySelector('.tstrip'), null);
  assert.equal(solo.dataset.drop, 'bundle:solo');
});

test('v2 wires: pure *->* is one calm neutral curve, vivid exceptions draw above it, and endpoints pin exact anchors', async () => {
  const slot = model => ({harness: 'codex', model});
  const f = await mountEditor({storedGlobal: {
    bundles: {muse: {slots: {small: slot('s'), medium: slot('m'), large: slot('l'), xlarge: slot('x')}}},
    nodes: {
      review: {'*': 'codex.*', xlarge: 'claude.large'},
      explore: {'*': 'codex.*', medium: 'claude.large'},
      converge: {'*': 'codex.small'},
      pure: {'*': 'codex.*'}
    }
  }});
  const wires = Array.from(f.card.querySelectorAll('.wire'));
  const wireByLane = id => wires.find(w => w.dataset.lane === id);
  // Owner v2 tweak: neutral fallbacks stay thin solid lines; size exceptions are
  // soft dashed tier-tinted curves at rest and brighten when lit.
  const css = fs.readFileSync(path.join(assetsDir, 'dashboard-settings-tiers-graph.css'), 'utf8');
  const cssRule = prefix => css.split('\n').find(l => l.startsWith(prefix)) || '';
  const excRule = cssRule('.tr-card .wire.vivid, .tr-card .wire.fixed {');
  assert.match(excRule, /stroke-width: 1\.5;/);
  assert.match(excRule, /stroke-linecap: round;/);
  assert.match(excRule, /stroke-dasharray: 1\.5 4;/);
  assert.match(excRule, /opacity: \.68;/);
  assert.doesNotMatch(cssRule('.tr-card .wire.neutral {'), /stroke-dasharray/);
  assert.match(cssRule('.tr-card .wire.neutral.dash {'), /stroke-dasharray: none/);
  assert.match(cssRule('.tr-card .wire.vivid.lit, .tr-card .wire.fixed.lit {'), /opacity: 1/);
  assert.match(cssRule('.tr-card .wlabel {'), /opacity: \.58/);
  // No ribbon sheath or pass-through strands exist in v2.
  assert.equal(f.card.querySelectorAll('.wbus').length, 0);
  assert.equal(wires.filter(w => w.classList.contains('lane')).length, 0);
  for (const name of ['review', 'explore', 'pure']) {
    const own = wires.filter(w => w.dataset.source === 'n:' + name);
    assert.equal(own.length, name === 'pure' ? 1 : 2, name + ' has one fallback curve plus any exception');
    const fb = own.find(w => w.dataset.kind === 'fallback');
    assert.ok(fb, name + ' fallback');
    assert.equal(fb.dataset.lane, name + '>h:codex>*');
    assert.equal(fb.dataset.sourceTier, '*');
    assert.equal(fb.dataset.targetTier, '*');
    assert.equal(fb.dataset.tier, '*');
    assert.ok(fb.classList.contains('neutral') && fb.classList.contains('fallback'));
    assert.equal(fb.classList.contains('vivid') || fb.classList.contains('exc'), false);
    assert.equal(fb.parentNode.getAttribute('class'), 'gcalm');
  }
  // No four-strand rainbow: review contributes exactly two paths.
  assert.equal(wires.filter(w => w.dataset.source === 'n:review').length, 2);
  const reviewExc = wireByLane('review>h:claude>xlarge');
  assert.ok(reviewExc);
  assert.equal(reviewExc.dataset.kind, 'exception');
  assert.equal(reviewExc.dataset.sourceTier, 'xlarge');
  assert.equal(reviewExc.dataset.targetTier, 'large');
  assert.equal(reviewExc.dataset.tier, 'xlarge', 'exception colored by source tier');
  assert.ok(reviewExc.classList.contains('vivid') && reviewExc.classList.contains('exc') && reviewExc.classList.contains('exception'));
  assert.equal(reviewExc.parentNode.getAttribute('class'), 'gvivid');
  const exploreExc = wireByLane('explore>h:claude>medium');
  assert.ok(exploreExc);
  assert.equal(exploreExc.dataset.sourceTier, 'medium');
  assert.equal(exploreExc.dataset.targetTier, 'large', 'cross-tier exception lands on the large target pin');
  assert.equal(exploreExc.dataset.tier, 'medium');
  assert.ok(exploreExc.classList.contains('d-claude'));
  // * -> slot fixed lane: center * pin to fixed target slot, vivid by destination tier.
  const conv = wireByLane('converge>h:codex>*');
  assert.ok(conv);
  assert.equal(conv.dataset.kind, 'fixed');
  assert.equal(conv.dataset.sourceTier, '*');
  assert.equal(conv.dataset.targetTier, 'small');
  assert.equal(conv.dataset.tier, 'small');
  assert.ok(conv.classList.contains('vivid') && conv.classList.contains('exc') && conv.classList.contains('d-codex'));
  assert.equal(conv.parentNode.getAttribute('class'), 'gvivid');
  // SVG z-order: calm curves below vivid curves, then hit layer and glyph labels.
  const svg = f.card.querySelector('.wires');
  assert.deepEqual(Array.from(svg.children).map(g => g.getAttribute('class')), ['gcalm', 'gvivid', 'ghit', 'glbl']);
  assert.ok(Array.from(svg.children[0].children).every(p => p.classList.contains('neutral')));
  assert.ok(Array.from(svg.children[1].children).every(p => p.classList.contains('vivid')));
  // Exception/fixed labels use tier glyphs and source/slot color.
  const label = f.card.querySelector('.wlabel[data-lane="review>h:claude>xlarge"]');
  assert.ok(label);
  assert.equal(label.dataset.tier, 'xlarge');
  assert.equal(label.textContent, '');
  assert.ok(Array.from(label.children).some(c => c.tagName.toLowerCase() === 'path' && String(c.attrs.d).startsWith('M5 1.4')));
  const medLabel = f.card.querySelector('.wlabel[data-lane="explore>h:claude>medium"]');
  assert.ok(medLabel);
  assert.equal(medLabel.dataset.tier, 'medium');
  assert.equal(Array.from(medLabel.children).filter(c => c.tagName.toLowerCase() === 'circle' && c.attrs.r === '1.25').length, 2, 'medium glyph has two dots');
  const fixedLabel = f.card.querySelector('.wlabel[data-lane="converge>h:codex>*"]');
  assert.ok(fixedLabel);
  assert.equal(fixedLabel.dataset.tier, 'small', 'fixed *->slot label shows destination slot glyph');
  assert.ok(Array.from(fixedLabel.children).some(c => c.tagName.toLowerCase() === 'circle' && c.attrs.r === '1.5'));
  // Endpoint anchoring: explicit tier wires start and end at their exact pin
  // centers; wildcard fallbacks/fixed lanes anchor at the outer card edges.
  const pinRect = (el, left, top) => { el._rect = {left, top, right: left + 4, bottom: top + 4, width: 4, height: 4}; };
  const place = (sel, attr, tier, left, top) => {
    const card = f.card.querySelector(sel);
    assert.ok(card, sel);
    const pin = card.querySelector('[' + attr + '="' + tier + '"]');
    assert.ok(pin, sel + ' ' + attr + '=' + tier);
    pinRect(pin, left, top);
  };
  const grid = f.card.querySelector('.graph');
  grid._rect = {left: 0, top: 0, right: 1000, bottom: 600, width: 1000, height: 600};
  f.card.querySelector('[data-node="explore"]')._rect = {left: 100, top: 100, right: 332, bottom: 136, width: 232, height: 36};
  place('[data-node="explore"]', 'data-pin-out', 'small', 326, 103);
  place('[data-node="explore"]', 'data-pin-out', 'medium', 330, 119);
  place('[data-node="explore"]', 'data-pin-out', 'large', 326, 140);
  place('[data-node="explore"]', 'data-pin-out', 'xlarge', 326, 152);
  f.card.querySelector('[data-node="converge"]')._rect = {left: 100, top: 300, right: 332, bottom: 336, width: 232, height: 36};
  f.card.querySelector('[data-id="h:codex"]')._rect = {left: 400, top: 200, right: 632, bottom: 236, width: 232, height: 36};
  place('[data-id="h:codex"]', 'data-pin-in', 'small', 398, 220);
  place('[data-id="h:codex"]', 'data-pin-in', 'medium', 390, 240);
  place('[data-id="h:codex"]', 'data-pin-in', 'large', 390, 250);
  place('[data-id="h:codex"]', 'data-pin-in', 'xlarge', 390, 260);
  f.card.querySelector('[data-id="h:claude"]')._rect = {left: 400, top: 100, right: 632, bottom: 136, width: 232, height: 36};
  place('[data-id="h:claude"]', 'data-pin-in', 'small', 390, 100);
  place('[data-id="h:claude"]', 'data-pin-in', 'medium', 390, 102);
  place('[data-id="h:claude"]', 'data-pin-in', 'large', 398, 112);
  place('[data-id="h:claude"]', 'data-pin-in', 'xlarge', 390, 134);
  f.win.WsTierGraph.drawWires({root: f.card, S: f.state});
  const redrawn = Array.from(f.card.querySelectorAll('.wire'));
  const wire = id => redrawn.find(w => w.dataset.lane === id);
  const endsAt = (w, x1, y1, x2, y2) => {
    assert.ok(w, 'wire exists');
    const d = w.getAttribute('d');
    assert.ok(d.startsWith('M' + x1 + ',' + y1 + ' C'), w.dataset.lane + ' starts at ' + x1 + ',' + y1 + ': ' + d);
    assert.ok(d.endsWith(' ' + x2 + ',' + y2), w.dataset.lane + ' ends at ' + x2 + ',' + y2 + ': ' + d);
  };
  endsAt(wire('explore>h:codex>*'), 332, 118, 400, 218);
  endsAt(wire('explore>h:claude>medium'), 332, 121, 400, 114);
  endsAt(wire('converge>h:codex>*'), 332, 318, 400, 222);
});

test('v2 wire hit titles localize pin hints and prefix only size exceptions', async () => {
  for (const [locale, table] of [['en', enTable], ['ko', koTable]]) {
    const f = await mountEditor({table, storedGlobal: {nodes: {
      review: {'*': 'codex.*', xlarge: 'claude.large'},
      converge: {'*': 'codex.small'},
      pure: {'*': 'codex.*'}
    }}});
    const hitTitle = lane => {
      const hit = f.card.querySelector('.whit[data-lane="' + lane + '"]');
      assert.ok(hit, locale + ' ' + lane + ' hit path');
      const titles = Array.from(hit.children).filter(c => c.tagName.toLowerCase() === 'title');
      assert.equal(titles.length, 1, locale + ' ' + lane + ' has one native SVG title');
      return titles[0].textContent;
    };
    const hint = table['js.settings.tier_routing.legend.pin_hint'];
    assert.equal(hitTitle('review>h:claude>xlarge'),
      table['js.settings.tier_routing.legend.exception'] + ' XL — ' + hint, locale + ' size exception title');
    assert.equal(hitTitle('review>h:codex>*'), hint, locale + ' ordinary fallback wire title');
    assert.equal(hitTitle('converge>h:codex>*'), hint, locale + ' fixed *->slot wire is not prefixed as an exception');
    assert.equal(hitTitle('pure>h:codex>*'), hint, locale + ' pure fallback wire title');
  }
});

test('v2 horizontal 4-split + outer-margin drag matrix: all four quadrants, pin bloom, and exact-anchor live preview', async () => {
  const css = fs.readFileSync(path.join(assetsDir, 'dashboard-settings-tiers-graph.css'), 'utf8');
  assert.match(css, /\.tr-card \.pin\[data-pin-tier="small"\] \{ top: 25%/);
  assert.match(css, /\.tr-card \.pin\[data-pin-tier="medium"\] \{ top: 42%/);
  assert.match(css, /\.tr-card \.pin\[data-pin-tier="large"\] \{ top: 58%/);
  assert.match(css, /\.tr-card \.pin\[data-pin-tier="xlarge"\] \{ top: 75%/);
  assert.match(css, /\.tr-card \.tstrip \{ position: absolute; left: 16\.6%; right: 16\.6%;/);
  assert.match(css, /\.tr-card:not\(\.dragging\) \.node:not\(\.single-source\):not\(\.sel\):hover:not\(:has\(\.tstrip\.src:hover\)\) \{/);
  assert.doesNotMatch(css, /\.pin:hover|\.port:hover|\.node:hover \.port|\.pin\.dz-hot/);
  assert.match(css, /\.tr-card\.dragging \.node\.dz-hot\.dz-ok, \.tr-card\.dragging \.term\.dz-hot\.dz-ok \{ outline: 2px solid var\(--wb-primary\);/);
  assert.match(css, /\.tr-card\.dragging \.node\.dz-hot-parent:not\(\.dz-hot\), \.tr-card\.dragging \.term\.dz-hot-parent:not\(\.dz-hot\)/);
  assert.match(css, /\.tr-card\.dragging \.ipins \.pin \{ opacity: 1; transform: translate\(-50%, -50%\); \}/);
  assert.doesNotMatch(css.split('\n').filter(l => /\.pin\b|\.port\b/.test(l) && !/^\.tr-card \.(opins|ipins), /.test(l)).join('\n'), /pointer-events: auto|cursor: grab/, 'side teeth and ports never regain a hitbox');
  assert.doesNotMatch(css, /\.wbus|\.rubber-lane|\.pin\.rec|data-pin-tier="\*"|\.pin\.star|\.tseg-star/);
  const slot = model => ({harness: 'codex', model});
  const stored = {bundles: {
    muse: {slots: {small: slot('s'), medium: slot('m'), large: slot('l'), xlarge: slot('x')}},
    solo: {harness: 'codex', model: 'qwen4-35b-a3b', effort: 'low'}
  }};
  const f = await mountEditor({storedGlobal: stored});
  const curReview = () => plain((f.state.scopes.global.cur.nodes || {}).review || {});
  const reviewCard = () => f.card.querySelector('[data-node="review"]');
  const outerMargin = () => reviewCard();
  const starSeg = () => f.card.querySelector('[data-node="review"] .tstrip.src [data-tier-grab="*"]');
  const tierSeg = tier => f.card.querySelector('[data-node="review"] .tstrip.src [data-tier-grab="' + tier + '"]');
  const outPins = () => Array.from(reviewCard().querySelectorAll('[data-pin-out]')).map(p => p.dataset.pinOut);
  const outStates = () => SIZES.map(tier => {
    const pin = reviewCard().querySelector('[data-pin-out="' + tier + '"]');
    return pin && (pin.classList.contains('on') ? 'on' : pin.classList.contains('dim') ? 'dim' : 'plain');
  });
  const onPins = id => Array.from(f.card.querySelector('[data-id="' + id + '"]').querySelectorAll('[data-pin-in].on')).map(p => p.dataset.pinIn);
  const dimPins = id => Array.from(f.card.querySelector('[data-id="' + id + '"]').querySelectorAll('[data-pin-in].dim')).map(p => p.dataset.pinIn);
  const offPins = id => Array.from(f.card.querySelector('[data-id="' + id + '"]').querySelectorAll('[data-pin-in].off')).map(p => p.dataset.pinIn);
  const pinRect = (el, left, top) => { el._rect = {left, top, right: left + 4, bottom: top + 4, width: 4, height: 4}; };
  const placeReview = () => { reviewCard()._rect = {left: 100, top: 100, right: 332, bottom: 136, width: 232, height: 36}; };
  const placeCard = (sel, left, top, width = 232, height = 36) => {
    const el = f.card.querySelector(sel);
    assert.ok(el, sel);
    el._rect = {left, top, right: left + width, bottom: top + height, width, height};
  };
  const placePin = (sel, left, top) => { const el = f.card.querySelector(sel); assert.ok(el, sel); pinRect(el, left, top); };
  async function drag(sourceFn, zoneFn, during) {
    const src = sourceFn(), zone = zoneFn();
    assert.ok(src && zone, 'drag source and drop zone exist');
    f.doc.elementFromPoint = () => null;
    src.dispatchEvent({type: 'pointerdown', button: 0, clientX: 10, clientY: 10, bubbles: true});
    f.win.dispatchEvent({type: 'pointermove', clientX: 10, clientY: 18});
    assert.equal(f.card.classList.contains('dragging'), true, 'drag starts past the 5px threshold');
    assert.equal(f.card.querySelector('.rubber.on') !== null, true);
    assert.equal(f.card.querySelectorAll('.rubber-lane').length, 0, 'v2 drag preview is one snapped curve, not four lanes');
    f.doc.elementFromPoint = () => zone;
    f.win.dispatchEvent({type: 'pointermove', clientX: 120, clientY: 80});
    assert.equal(zone.classList.contains('dz-ok'), true, 'drop zone judged valid');
    assert.equal(zone.classList.contains('dz-hot'), true, 'hovered zone is hot');
    if (during) during(src, zone);
    f.win.dispatchEvent({type: 'pointerup', clientX: 120, clientY: 80});
    await tick();
    assert.equal(f.card.classList.contains('dragging'), false);
  }
  // Initial state: default caller fallback has no visible star pin or star strip segment.
  assert.deepEqual(outPins(), []);
  assert.equal(starSeg(), null, 'multi-tier strip has four S/M/L/XL segments only');
  // * -> *: drag the surrounding review card margin onto the codex card's outer margin.
  placeReview();
  placeCard('[data-id="h:codex"]', 400, 200);
  await drag(outerMargin, () => f.card.querySelector('[data-id="h:codex"]'), (src, zone) => {
    assert.equal(f.card.dataset.dragTier, '*', 'outer margin drags the wildcard route');
    assert.equal(f.card.querySelector('.drag-src'), reviewCard());
    const pins = Array.from(zone.querySelectorAll('[data-pin-in]'));
    assert.equal(pins.length, 4, 'four centered input pins');
    assert.ok(pins.every(p => p.classList.contains('dz-ok')), 'all 4 target pins bloom as valid zones');
    assert.equal(zone.querySelectorAll('[data-pin-in].off').length, 4, 'pins were off at rest before the drag');
    assert.equal(zone.classList.contains('dz-hot-parent'), false, 'outer-margin hover hot-spots the card itself');
    const d = f.card.querySelector('.rubber-path').getAttribute('d');
    assert.ok(d.startsWith('M332,118 C'), 'preview starts at the source outer edge center: ' + d);
    assert.ok(d.endsWith(' 400,218'), 'preview snaps to the target outer edge center: ' + d);
  });
  assert.equal(curReview()['*'], 'codex.*');
  assert.deepEqual(onPins('h:codex'), [], 'wildcard fallback leaves all 4 codex pins off');
  assert.deepEqual(outPins(), []);
  // * -> slot: outer margin to the harness L drop segment = fixed target slot.
  placeReview();
  placeCard('[data-id="h:codex"]', 400, 200);
  placePin('[data-id="h:codex"] [data-pin-in="large"]', 398, 218);
  await drag(outerMargin, () => f.card.querySelector('[data-id="h:codex"] .tstrip.drop [data-drop-slot="harness:codex:large"]'), (src, zone) => {
    const card = zone.closest('.term');
    assert.equal(card.classList.contains('dz-hot-parent'), true, 'nested segment highlights its terminal card');
    assert.equal(card.classList.contains('dz-hot'), false, 'segment hover is not whole-card wildcard hover');
    const d = f.card.querySelector('.rubber-path').getAttribute('d');
    assert.ok(d.startsWith('M332,118 C'));
    assert.ok(d.endsWith(' 400,220'), 'preview snaps to the target large slot pin: ' + d);
  });
  assert.equal(curReview()['*'], 'codex.large');
  assert.deepEqual(onPins('h:codex'), ['large'], 'fixed *->slot lights only the target slot pin');
  assert.deepEqual(dimPins('h:codex'), ['small', 'medium', 'xlarge'], 'mapped target shows the full dim/on comb');
  assert.deepEqual(offPins('h:codex'), []);
  assert.deepEqual(outPins(), []);
  // tier -> *: S segment to harness outer margin = override only S preserving tier.
  placeReview();
  placeCard('[data-id="h:codex"]', 400, 200);
  placePin('[data-id="h:codex"] [data-pin-in="small"]', 398, 226);
  await drag(() => tierSeg('small'), () => f.card.querySelector('[data-id="h:codex"]'), (src, zone) => {
    assert.equal(f.card.dataset.dragTier, 'small');
    const d = f.card.querySelector('.rubber-path').getAttribute('d');
    assert.ok(d.startsWith('M332,109 C'), 'virtual small anchor on the card edge: ' + d);
    assert.ok(d.endsWith(' 400,228'), 'outer margin previews the preserved small slot pin: ' + d);
  });
  assert.equal(curReview().small, 'codex.*');
  assert.deepEqual(outPins(), SIZES, 'explicit small reveals the full four-tooth output comb');
  assert.deepEqual(outStates(), ['on', 'dim', 'dim', 'dim']);
  assert.deepEqual(onPins('h:codex'), ['small', 'large'], 'fixed large + exception small both stay active');
  // tier -> slot: M segment to muse-ember L drop segment = cross-tier exception (M -> L).
  placeReview();
  placeCard('[data-id="b:muse"]', 400, 280);
  placePin('[data-id="b:muse"] [data-pin-in="large"]', 398, 298);
  placePin('[data-node="review"] [data-pin-out="medium"]', 330, 113.12);
  await drag(() => tierSeg('medium'), () => f.card.querySelector('[data-id="b:muse"] .tstrip.drop [data-drop-slot="bundle:muse:large"]'), (src, zone) => {
    const d = f.card.querySelector('.rubber-path').getAttribute('d');
    assert.ok(d.startsWith('M332,115.12 C'), 'dim comb tooth anchors at the medium slot: ' + d);
    assert.ok(d.endsWith(' 400,300'), 'preview snaps to muse large slot pin: ' + d);
    assert.ok(f.card.querySelectorAll('.rubber-lane').length === 0, 'single-pin drag has one live curve');
  });
  assert.equal(curReview().medium, 'muse:large');
  assert.deepEqual(outPins(), SIZES);
  assert.deepEqual(outStates(), ['on', 'on', 'dim', 'dim']);
  // tier -> @lead outer margin: XL segment overrides XL preserving tier (stored @lead.*).
  placeReview();
  placePin('[data-node="review"] [data-pin-out="xlarge"]', 330, 125);
  placePin('[data-id="@lead"] [data-pin-in="xlarge"]', 398, 402);
  await drag(() => tierSeg('xlarge'), () => f.card.querySelector('[data-id="@lead"]'), (src, zone) => {
    const d = f.card.querySelector('.rubber-path').getAttribute('d');
    assert.ok(d.startsWith('M332,127 C'), 'dim comb tooth anchors at the xlarge slot: ' + d);
    assert.ok(d.endsWith(' 400,404'), 'preview snaps to @lead xlarge pin: ' + d);
  });
  assert.equal(curReview().xlarge, '@lead.*');
  assert.deepEqual(outPins(), SIZES);
  assert.deepEqual(outStates(), ['on', 'on', 'dim', 'on']);
  assert.deepEqual(onPins('@lead'), ['xlarge']);
  assert.deepEqual(dimPins('@lead'), ['small', 'medium', 'large']);
  // * -> caller slot: outer margin to Caller L drop segment = explicit @caller.large fixed slot.
  placeReview();
  placePin('[data-id="caller"] [data-pin-in="large"]', 398, 504);
  await drag(outerMargin, () => f.card.querySelector('[data-id="caller"] .tstrip.drop [data-drop-slot="caller:large"]'), (src, zone) => {
    const d = f.card.querySelector('.rubber-path').getAttribute('d');
    assert.ok(d.startsWith('M332,118 C'));
    assert.ok(d.endsWith(' 400,506'), 'preview snaps to Caller large pin: ' + d);
  });
  assert.equal(curReview()['*'], '@caller.large');
  assert.ok(onPins('caller').includes('large'), 'Caller large pin is active');
  // 1x1 single-model bundle: single unified drop zone, no 4-split, snaps to its single pin.
  placeReview();
  placePin('[data-node="review"] [data-pin-out="large"]', 330, 118.88);
  placePin('[data-id="b:solo"] [data-pin-in="single"]', 398, 604);
  await drag(() => tierSeg('large'), () => f.card.querySelector('[data-id="b:solo"]'), (src, zone) => {
    assert.equal(zone.querySelectorAll('[data-pin-in]').length, 1);
    assert.equal(zone.classList.contains('dz-ok'), true, '1x1 bundle card is the unified drop zone');
    assert.equal(zone.querySelector('[data-pin-in="single"]').classList.contains('on'), true, '1x1 single pin stays visible (no off state)');
    assert.equal(zone.querySelector('.tstrip'), null, '1x1 bundle has no tier drop strip');
    const d = f.card.querySelector('.rubber-path').getAttribute('d');
    assert.ok(d.startsWith('M332,120.88 C'), 'dim comb tooth anchors at the large slot: ' + d);
    assert.ok(d.endsWith(' 400,606'), 'preview snaps to the single bundle pin: ' + d);
  });
  assert.equal(curReview().large, 'solo');
  assert.deepEqual(onPins('b:solo'), ['single']);
  // outer-margin * -> 1x1 bundle maps directly to the bundle pointer.
  placeReview();
  placePin('[data-id="b:solo"] [data-pin-in="single"]', 398, 604);
  await drag(outerMargin, () => f.card.querySelector('[data-id="b:solo"]'), (src, zone) => {
    const d = f.card.querySelector('.rubber-path').getAttribute('d');
    assert.ok(d.startsWith('M332,118 C'));
    assert.ok(d.endsWith(' 400,606'), 'wildcard drag snaps to the single bundle pin: ' + d);
  });
  assert.equal(curReview()['*'], 'solo');
  // tier -> * outer margin: concrete tier onto the target card body previews the preserved-tier pin.
  placeReview();
  placeCard('[data-id="h:codex"]', 400, 200);
  placePin('[data-node="review"] [data-pin-out="medium"]', 330, 118);
  placePin('[data-id="h:codex"] [data-pin-in="medium"]', 398, 240);
  await drag(() => tierSeg('medium'), () => f.card.querySelector('[data-id="h:codex"]'), (src, zone) => {
    assert.equal(zone.matches('[data-id="h:codex"]'), true, 'target card body is the outer-margin zone');
    assert.equal(zone.querySelector('.tstrip.drop') !== null, true, 'target drop strip exists on the card');
    const d = f.card.querySelector('.rubber-path').getAttribute('d');
    assert.ok(d.startsWith('M332,120 C'), 'preview starts at the active medium satellite pin: ' + d);
    assert.ok(d.endsWith(' 400,242'), 'wildcard margin drop previews the preserved medium pin, not center: ' + d);
  });
  assert.equal(curReview().medium, 'codex.*');
  // exact tier segment -> exact drop segment: the drag grabs the center
  // segment and drops on the target strip, while the preview still anchors on
  // the (non-hit-testable) source and target teeth.
  placePin('[data-node="review"] [data-pin-out="medium"]', 330, 118);
  placePin('[data-id="h:codex"] [data-pin-in="xlarge"]', 398, 238);
  await drag(() => tierSeg('medium'), () => f.card.querySelector('[data-id="h:codex"] .tstrip.drop [data-drop-tier="xlarge"]'), (src, zone) => {
    assert.ok(zone.classList.contains('dz-ok') && zone.classList.contains('dz-hot'));
    const d = f.card.querySelector('.rubber-path').getAttribute('d');
    assert.ok(d.startsWith('M332,120 C'), 'preview starts at the medium satellite pin: ' + d);
    assert.ok(d.endsWith(' 400,240'), 'target xlarge segment drop previews that exact slot pin: ' + d);
  });
  assert.equal(curReview().medium, 'codex.xlarge');
  assert.ok(onPins('h:codex').includes('xlarge'));
});

test('tooth pin comb: borderless non-hit-testable geometry, dim-tier segment drag creates a cross-tier override, and zero-mapped edges stay clean', async () => {
  const css = fs.readFileSync(path.join(assetsDir, 'dashboard-settings-tiers-graph.css'), 'utf8');
  const rule = prefix => css.split('\n').find(l => l.startsWith(prefix)) || '';
  assert.match(rule('.tr-card .pin {'), /width: 10px; height: 4px; border-radius: 1\.25px;/);
  assert.match(rule('.tr-card .pin {'), /box-shadow: none;/);
  assert.doesNotMatch(rule('.tr-card .pin {'), /border-radius: 50%|box-shadow: 0 0 0/);
  assert.match(rule('.tr-card .pin {'), /pointer-events: none;/);
  assert.doesNotMatch(rule('.tr-card .pin {'), /cursor: grab|pointer-events: auto/);
  assert.equal(rule('.tr-card .pin::before {'), '', 'no hit-expanding tooth pseudo-element');
  assert.equal(rule('.tr-card .port::before {'), '', 'no hit-expanding port pseudo-element');
  assert.match(rule('.tr-card .pin.dim {'), /opacity: \.24;/);
  assert.match(rule('.tr-card .pin.single {'), /width: 10px; height: 4px;/);
  assert.match(rule('.tr-card .pin.single {'), /box-shadow: none;/);
  assert.doesNotMatch(rule('.tr-card .pin.single {'), /border-radius: 50%/);
  assert.match(rule('.tr-card .port {'), /width: 10px; height: 4px; margin-top: -2px; border-radius: 1\.25px;/);
  assert.match(rule('.tr-card .port {'), /box-shadow: none; pointer-events: none;/);
  assert.match(rule('.tr-card.dragging .pin.dz-ok {'), /box-shadow: none;/);
  assert.match(rule('.tr-card.dragging .pin.dz-no {'), /box-shadow: none;/);
  const slot = model => ({harness: 'codex', model});
  const f = await mountEditor({storedGlobal: {
    nodes: {
      explore: {'*': 'codex.*', medium: 'claude.large'},
      pure: {'*': 'codex.*'}
    },
    bundles: {muse: {slots: {small: slot('s'), medium: slot('m'), large: slot('l'), xlarge: slot('x')}}}
  }});
  const exploreCard = () => f.card.querySelector('[data-node="explore"]');
  const curExplore = () => plain((f.state.scopes.global.cur.nodes || {}).explore || {});
  const outs = () => Array.from(exploreCard().querySelectorAll('[data-pin-out]')).map(p => p.dataset.pinOut);
  const state = tier => {
    const p = exploreCard().querySelector('[data-pin-out="' + tier + '"]');
    return p ? (p.classList.contains('on') ? 'on' : p.classList.contains('dim') ? 'dim' : 'plain') : 'missing';
  };
  assert.equal(f.card.querySelector('[data-node="pure"] [data-pin-out]'), null, 'zero-mapped output edge stays empty');
  assert.equal(f.card.querySelectorAll('[data-id="h:codex"] [data-pin-in].off').length, 4, 'zero-mapped input edge keeps hidden bloom pins');
  assert.equal(f.card.querySelectorAll('[data-id="h:codex"] [data-pin-in].dim').length, 0, 'zero-mapped input edge draws no dim comb');
  assert.deepEqual(outs(), SIZES);
  assert.deepEqual(SIZES.map(state), ['dim', 'on', 'dim', 'dim']);
  const dimSmall = exploreCard().querySelector('[data-pin-out="small"]');
  assert.equal(dimSmall.dataset.selector, 'small');
  assert.equal(dimSmall.dataset.port, '1');
  assert.ok(!dimSmall.title, 'teeth carry no native title');
  // Dragging the center small segment of a dim-tooth tier grabs that exact
  // tier selector and lands on the exact target drop segment, creating the
  // cross-tier override while the preview anchors on the dim tooth and the
  // target slot tooth.
  const rect = (el, left, top) => { el._rect = {left, top, right: left + 10, bottom: top + 4, width: 10, height: 4}; };
  exploreCard()._rect = {left: 100, top: 100, right: 332, bottom: 136, width: 232, height: 36};
  rect(dimSmall, 327, 107);
  const codex = f.card.querySelector('[data-id="h:codex"]');
  codex._rect = {left: 400, top: 200, right: 632, bottom: 236, width: 232, height: 36};
  const targetPin = codex.querySelector('[data-pin-in="xlarge"]');
  rect(targetPin, 393, 246);
  const targetSeg = codex.querySelector('.tstrip.drop [data-drop-tier="xlarge"]');
  f.doc.elementFromPoint = () => null;
  exploreCard().querySelector('.tstrip.src [data-tier-grab="small"]').dispatchEvent({type: 'pointerdown', button: 0, clientX: 10, clientY: 10, bubbles: true});
  f.win.dispatchEvent({type: 'pointermove', clientX: 10, clientY: 18});
  assert.equal(f.card.classList.contains('dragging'), true);
  assert.equal(f.card.dataset.dragTier, 'small', 'small segment drags its explicit tier selector');
  assert.equal(f.card.querySelector('.rubber.on') !== null, true);
  assert.equal(targetPin.classList.contains('dz-ok'), true, 'target tooth keeps its drag-start validity tint');
  f.doc.elementFromPoint = () => targetSeg;
  f.win.dispatchEvent({type: 'pointermove', clientX: 120, clientY: 80});
  assert.equal(targetSeg.classList.contains('dz-ok'), true);
  assert.equal(targetSeg.classList.contains('dz-hot'), true);
  assert.equal(targetPin.classList.contains('dz-hot'), false, 'teeth never become the hot zone');
  const d = f.card.querySelector('.rubber-path').getAttribute('d');
  assert.ok(d.startsWith('M332,109 C'), 'preview starts at the dim small tooth center: ' + d);
  assert.ok(d.endsWith(' 398,248'), 'preview snaps to the xlarge input slot: ' + d);
  f.win.dispatchEvent({type: 'pointerup', clientX: 120, clientY: 80});
  await tick();
  assert.equal(f.card.classList.contains('dragging'), false);
  assert.deepEqual(curExplore(), {'*': 'codex.*', medium: 'claude.large', small: 'codex.xlarge'});
  assert.deepEqual(outs(), SIZES);
  assert.deepEqual(SIZES.map(state), ['on', 'on', 'dim', 'dim']);
  const codexStates = SIZES.map(tier => {
    const p = f.card.querySelector('[data-id="h:codex"] [data-pin-in="' + tier + '"]');
    return p.classList.contains('on') ? 'on' : p.classList.contains('dim') ? 'dim' : 'off';
  });
  assert.deepEqual(codexStates, ['dim', 'dim', 'dim', 'on'], 'codex shows the full input comb after the override lands');
  f.win.WsTierGraph.drawWires({root: f.card, S: f.state});
  const wires = Array.from(f.card.querySelectorAll('.wire'));
  assert.ok(wires.some(w => w.dataset.lane === 'explore>h:codex>*' && w.classList.contains('neutral')));
  assert.ok(wires.some(w => w.dataset.lane === 'explore>h:codex>small' && w.classList.contains('vivid')));
  assert.ok(wires.some(w => w.dataset.lane === 'explore>h:claude>medium' && w.classList.contains('vivid')));
});

test('clicking the outer card margin or a tier strip segment of an active or dim tier without dragging past 5px still selects the card', async () => {
  const f = await mountEditor({storedGlobal: {nodes: {
    review: {'*': 'codex.*'},
    explore: {'*': 'codex.*', medium: 'claude.large'}
  }, bundles: {muse: {slots: {small: {harness: 'codex', model: 's'}}}}}});
  f.doc.elementFromPoint = () => null;
  assert.equal(f.card.querySelector('[data-node="review"] [data-pin-out="*"]'), null, 'no visible star pin');
  const seg = f.card.querySelector('[data-node="review"] .tstrip.src [data-tier-grab="small"]');
  assert.ok(seg);
  seg.dispatchEvent({type: 'pointerdown', button: 0, clientX: 10, clientY: 10, bubbles: true});
  f.win.dispatchEvent({type: 'pointermove', clientX: 12, clientY: 12});
  assert.equal(f.card.classList.contains('dragging'), false, '3px movement stays below the 5px threshold');
  f.win.dispatchEvent({type: 'pointerup', clientX: 12, clientY: 12});
  await tick();
  assert.deepEqual(plain(f.state.selected), {type: 'node', name: 'review'});
  assert.ok(f.card.querySelector('[data-tier-inspector]'), 'inspector opens for the clicked segment');
  assert.deepEqual(plain(f.state.scopes.global.cur.nodes.review), {'*': 'codex.*'}, 'click never edits the routing value');
  // Pressing the center segment of an active satellite tier without moving selects that card.
  assert.ok(f.card.querySelector('[data-node="explore"] [data-pin-out="medium"].on'));
  const activeSeg = f.card.querySelector('[data-node="explore"] .tstrip.src [data-tier-grab="medium"]');
  activeSeg.dispatchEvent({type: 'pointerdown', button: 0, clientX: 20, clientY: 20, bubbles: true});
  f.win.dispatchEvent({type: 'pointerup', clientX: 20, clientY: 20});
  await tick();
  assert.deepEqual(plain(f.state.selected), {type: 'node', name: 'explore'}, 'active tier segment click selects the node');
  assert.deepEqual(plain(f.state.scopes.global.cur.nodes.explore), {'*': 'codex.*', medium: 'claude.large'});
  assert.equal(f.card.querySelector('[data-tier-inspector]') !== null, true, 'segment click opens the inspector');
  // Pressing the center segment of a dim unmapped tier selects that card without edits
  // (select another card first so re-clicking does not toggle the selection off).
  selectNode(f.card, 'review');
  await tick();
  assert.deepEqual(plain(f.state.selected), {type: 'node', name: 'review'});
  const dimPin = f.card.querySelector('[data-node="explore"] [data-pin-out="small"]');
  assert.ok(dimPin && dimPin.classList.contains('dim'));
  f.card.querySelector('[data-node="explore"] .tstrip.src [data-tier-grab="small"]').dispatchEvent({type: 'pointerdown', button: 0, clientX: 22, clientY: 22, bubbles: true});
  f.win.dispatchEvent({type: 'pointermove', clientX: 24, clientY: 23});
  assert.equal(f.card.classList.contains('dragging'), false, '2px dim-tier segment movement stays below threshold');
  f.win.dispatchEvent({type: 'pointerup', clientX: 24, clientY: 23});
  await tick();
  assert.deepEqual(plain(f.state.selected), {type: 'node', name: 'explore'}, 'dim-tier segment click selects the node');
  assert.deepEqual(plain(f.state.scopes.global.cur.nodes.explore), {'*': 'codex.*', medium: 'claude.large'}, 'dim-tier segment click never edits');
  // Pressing the outer card margin with a sub-threshold move selects the card
  // cleanly without starting a wildcard drag or editing the routing value.
  const body = f.card.querySelector('[data-node="review"]');
  body.dispatchEvent({type: 'pointerdown', button: 0, clientX: 30, clientY: 30, bubbles: true});
  f.win.dispatchEvent({type: 'pointermove', clientX: 32, clientY: 31});
  assert.equal(f.card.classList.contains('dragging'), false, '2px margin movement stays below the 5px threshold');
  f.win.dispatchEvent({type: 'pointerup', clientX: 32, clientY: 31});
  await tick();
  assert.deepEqual(plain(f.state.selected), {type: 'node', name: 'review'}, 'outer-margin click selects the node');
  assert.deepEqual(plain(f.state.scopes.global.cur.nodes.review), {'*': 'codex.*'}, 'outer-margin click never edits');
});

test('hovering or focusing a center tier segment focuses that single outgoing tier and lights only its wires', async () => {
  const f = await mountEditor({storedGlobal: {nodes: {explore: {'*': 'codex.*', medium: 'claude.large'}}}});
  f.win.WsTierGraph.drawWires({root: f.card, S: f.state});
  const explore = f.card.querySelector('[data-node="explore"]');
  const seg = tier => explore.querySelector('.tstrip.src [data-tier-grab="' + tier + '"]');
  const litLanes = () => Array.from(f.card.querySelectorAll('.wire.lit')).map(w => w.dataset.lane).sort();
  const litIds = () => Array.from(f.card.querySelectorAll('[data-id].lit')).map(n => n.dataset.id).sort();
  assert.ok(f.card.querySelector('.wire[data-lane="explore>h:codex>*"]') && f.card.querySelector('.wire[data-lane="explore>h:claude>medium"]'));
  seg('medium').dispatchEvent({type: 'mouseover', bubbles: true});
  assert.deepEqual(plain(f.state.hover), {type: 'pin', owner: 'n:explore', tier: 'medium', io: 'out'}, 'segment wins over the enclosing card');
  assert.deepEqual(litLanes(), ['explore>h:claude>medium'], 'only the medium tier wire lights');
  assert.deepEqual(litIds(), ['h:claude', 'n:explore']);
  assert.match(f.card.querySelector('.trace').textContent, /claude\.large/, 'trace follows the focused tier route');
  assert.doesNotMatch(f.card.querySelector('.trace').textContent, /codex/, 'other tiers stay out of the segment trace');
  explore.dispatchEvent({type: 'mouseover', bubbles: true});
  assert.deepEqual(plain(f.state.hover), {type: 'node', name: 'explore'}, 'card body keeps card-level focus');
  seg('large').dispatchEvent({type: 'focusin', bubbles: true});
  assert.deepEqual(plain(f.state.hover), {type: 'pin', owner: 'n:explore', tier: 'large', io: 'out'});
  assert.deepEqual(litLanes(), [], 'a tier without its own outgoing lane lights no wire');
  assert.deepEqual(litIds(), ['n:explore'], 'only the owner card lights');
});

// A step-addressable Read -> Compute -> Write scheduler mirroring the page:
// owner/key coalescing, cancellable handles, one read batch then one write
// batch per frame, and reads queued by writes deferred to the next frame.
function installFrameScheduler(f) {
  let reads = new Map(), writes = new Map(), seq = 0, cancelled = 0;
  const queue = (map, fn, opt) => {
    const owner = opt && opt.owner ? opt.owner : '';
    const key = owner + ':' + (opt && opt.key !== undefined ? opt.key : '');
    const previous = map.get(key);
    if (previous) previous.active = false;
    const entry = {id: ++seq, fn, active: true};
    map.set(key, entry);
    return {
      queued: true,
      cancel() {
        if (!entry.active) return;
        entry.active = false;
        cancelled += 1;
        if (map.get(key) === entry) map.delete(key);
      }
    };
  };
  f.win.wsReadPhase = (fn, opt) => queue(reads, fn, opt);
  f.win.wsWritePhase = (fn, opt) => queue(writes, fn, opt);
  const step = () => {
    const batchReads = [...reads.entries()];
    reads = new Map();
    for (const [, entry] of batchReads) {
      if (!entry.active) continue;
      entry.active = false;
      entry.fn();
    }
    const batchWrites = [...writes.entries()];
    writes = new Map();
    for (const [, entry] of batchWrites) {
      if (!entry.active) continue;
      entry.active = false;
      entry.fn();
    }
  };
  return {
    step,
    flush(limit = 300) {
      let count = 0;
      while ((reads.size || writes.size) && count < limit) {
        step();
        count += 1;
      }
      assert.ok(count < limit, 'frame loop settles');
      return count;
    },
    pendingReads: () => reads.size,
    pendingWrites: () => writes.size,
    pending: () => reads.size + writes.size,
    cancelled: () => cancelled
  };
}

const placeGraphPan = (f, metrics = {}) => {
  const gscroll = f.card.querySelector('.gscroll');
  Object.assign(gscroll, {
    clientWidth: 400, clientHeight: 300, scrollWidth: 900, scrollHeight: 800,
    scrollLeft: 100, scrollTop: 50, ...metrics
  });
  gscroll._rect = {left: 100, top: 50, right: 500, bottom: 350, width: 400, height: 300};
  return gscroll;
};

test('renderBody preserves both horizontal and vertical graph scroll', async () => {
  const f = await mountEditor({storedGlobal: {nodes: {review: {'*': 'codex.*'}}}});
  const before = f.card.querySelector('.gscroll');
  before.scrollLeft = 170;
  before.scrollTop = 220;
  selectNode(f.card, 'review');
  const after = f.card.querySelector('.gscroll');
  assert.notEqual(after, before, 'selection rebuilt the graph viewport');
  assert.equal(after.scrollLeft, 170, 'horizontal pan survives the rebuild');
  assert.equal(after.scrollTop, 220, 'vertical pan survives the rebuild');
});

test('background drag pans both axes and activates on vertical-only overflow', async () => {
  const f = await mountEditor();
  const gscroll = placeGraphPan(f);
  gscroll.dispatchEvent({type: 'pointerdown', button: 0, pointerType: 'mouse', pointerId: 41, clientX: 350, clientY: 250, bubbles: true});
  f.win.dispatchEvent({type: 'pointermove', pointerId: 41, clientX: 320, clientY: 220});
  assert.equal(gscroll.classList.contains('tr-gscroll-panning'), true);
  assert.equal(gscroll.scrollLeft, 130, 'horizontal delta follows the pointer');
  assert.equal(gscroll.scrollTop, 80, 'vertical delta follows the pointer');
  f.win.dispatchEvent({type: 'pointerup', pointerId: 41, clientX: 320, clientY: 220});
  assert.equal(gscroll.classList.contains('tr-gscroll-panning'), false);

  const v = await mountEditor();
  const gv = placeGraphPan(v, {scrollWidth: 400, clientWidth: 400, scrollLeft: 0, scrollTop: 100});
  gv.dispatchEvent({type: 'pointerdown', button: 0, pointerType: 'mouse', pointerId: 42, clientX: 350, clientY: 250, bubbles: true});
  v.win.dispatchEvent({type: 'pointermove', pointerId: 42, clientX: 350, clientY: 220});
  assert.equal(gv.classList.contains('tr-gscroll-panning'), true, 'vertical overflow alone enables background pan');
  assert.equal(gv.scrollLeft, 0);
  assert.equal(gv.scrollTop, 130);
});

test('auto-pan plan ramps velocity on all four edges and clamps to scroll bounds', async () => {
  const f = await mountEditor();
  const D = f.win.WsTierDrag;
  assert.equal(D.HOTZONE, 52);
  assert.equal(D.MAX_PAN_STEP, 18);
  const box = {left: 100, top: 50, width: 400, height: 300, scrollWidth: 900, scrollHeight: 800, scrollLeft: 200, scrollTop: 200};
  assert.deepEqual(plain(D.panPlan(box, 300, 200)), {dx: 0, dy: 0});
  const nearLeft = D.panPlan(box, 104, 200), farLeft = D.panPlan(box, 145, 200);
  assert.ok(nearLeft.dx < 0 && farLeft.dx < 0, 'left edge pans left');
  assert.ok(-nearLeft.dx > -farLeft.dx, 'closer to the edge ramps faster');
  assert.equal(D.panPlan(box, 100, 200).dx, -D.MAX_PAN_STEP, 'edge velocity is capped per frame');
  assert.ok(D.panPlan(box, 497, 200).dx > 0, 'right edge pans right');
  assert.ok(D.panPlan(box, 300, 54).dy < 0, 'top edge pans up');
  assert.ok(D.panPlan(box, 300, 347).dy > 0, 'bottom edge pans down');
  assert.equal(D.panPlan(box, 300, 350).dy, D.MAX_PAN_STEP, 'vertical cap matches horizontal');
  const corner = D.panPlan(box, 103, 53);
  assert.ok(corner.dx < 0 && corner.dy < 0, 'corner pans both axes at once');
  const clamped = {...box, scrollWidth: 500, scrollHeight: 304, scrollLeft: 5, scrollTop: 4};
  assert.deepEqual(plain(D.panPlan(clamped, 100, 50)), {dx: -5, dy: -4}, 'clamps at the low scroll bound');
  const high = {...box, scrollLeft: 500, scrollTop: 500};
  assert.deepEqual(plain(D.panPlan(high, 500, 350)), {dx: 0, dy: 0}, 'clamps at the high scroll bound');
});

test('wire drag auto-pans at an edge and re-evaluates a stationary pointer', async () => {
  const f = await mountEditor({storedGlobal: {nodes: {review: {'*': 'codex.*'}}}});
  const scheduler = installFrameScheduler(f);
  const gscroll = placeGraphPan(f);
  const review = f.card.querySelector('[data-node="review"]');
  review._rect = {left: 140, top: 160, right: 372, bottom: 196, width: 232, height: 36};
  const codex = f.card.querySelector('[data-id="h:codex"]');
  codex._rect = {left: 400, top: 300, right: 632, bottom: 336, width: 232, height: 36};
  const probes = [];
  f.doc.elementFromPoint = (x, y) => {
    probes.push([x, y, gscroll.scrollTop]);
    return gscroll.scrollTop >= 150 ? codex : null;
  };
  review.dispatchEvent({type: 'pointerdown', button: 0, clientX: 300, clientY: 180, bubbles: true});
  f.win.dispatchEvent({type: 'pointermove', clientX: 300, clientY: 342});
  assert.equal(f.card.classList.contains('dragging'), true);
  assert.equal(scheduler.pendingReads() > 0, true, 'drag schedules a phased frame');
  scheduler.step();
  assert.equal(gscroll.scrollTop, 63, 'first frame advances the quadratic velocity step');
  assert.equal(gscroll.scrollLeft, 100, 'center x does not pan horizontally');
  assert.ok(scheduler.pendingReads() > 0, 'stationary pointer keeps the pan loop alive');
  scheduler.flush();
  assert.equal(gscroll.scrollTop, 500, 'auto-pan settles at the vertical scroll bound');
  assert.equal(scheduler.pending(), 0, 'loop stops at the bound');
  assert.ok(probes.length > 2 && probes.every(p => p[0] === 300 && p[1] === 342), 're-evaluation uses the stationary pointer position');
  assert.ok(new Set(probes.map(p => p[2])).size > 1, 'probes run again after scrollTop changes');
  assert.equal(codex.classList.contains('dz-ok'), true, 'scrolled-under card becomes a valid drop target');
  assert.equal(codex.classList.contains('dz-hot'), true, 'stationary pointer now hovers it');
  const d = f.card.querySelector('.rubber-path').getAttribute('d');
  assert.ok(d.endsWith(' 400,318'), 'live SVG preview re-snaps to the scrolled-under card: ' + d);
  f.win.dispatchEvent({type: 'pointerup', clientX: 300, clientY: 342});
  scheduler.flush();
});

test('wire drag pan stops when leaving the hotzone', async () => {
  const f = await mountEditor({storedGlobal: {nodes: {review: {'*': 'codex.*'}}}});
  const scheduler = installFrameScheduler(f);
  const gscroll = placeGraphPan(f);
  const review = f.card.querySelector('[data-node="review"]');
  review._rect = {left: 140, top: 160, right: 372, bottom: 196, width: 232, height: 36};
  f.doc.elementFromPoint = () => null;
  review.dispatchEvent({type: 'pointerdown', button: 0, clientX: 300, clientY: 180, bubbles: true});
  f.win.dispatchEvent({type: 'pointermove', clientX: 300, clientY: 342});
  scheduler.step();
  const moved = gscroll.scrollTop;
  assert.ok(moved > 50);
  f.win.dispatchEvent({type: 'pointermove', clientX: 300, clientY: 190});
  scheduler.flush();
  assert.equal(gscroll.scrollTop, moved, 'leaving the hotzone stops further scrolling');
  assert.equal(scheduler.pending(), 0, 'no frame loop remains queued');
  f.win.dispatchEvent({type: 'pointerup', clientX: 300, clientY: 190});
  scheduler.flush();
  assert.equal(f.card.classList.contains('dragging'), false);
});

test('wire drag auto-pan cancels cleanly on pointerup, Escape, and dispose', async () => {
  const setup = async () => {
    const f = await mountEditor({storedGlobal: {nodes: {review: {'*': 'codex.*'}}}});
    const scheduler = installFrameScheduler(f);
    const gscroll = placeGraphPan(f);
    const review = f.card.querySelector('[data-node="review"]');
    review._rect = {left: 140, top: 160, right: 372, bottom: 196, width: 232, height: 36};
    f.doc.elementFromPoint = () => null;
    review.dispatchEvent({type: 'pointerdown', button: 0, clientX: 300, clientY: 180, bubbles: true});
    f.win.dispatchEvent({type: 'pointermove', clientX: 300, clientY: 342});
    scheduler.step();
    assert.ok(scheduler.pendingReads() > 0, 'auto-pan loop is live before cancellation');
    return {f, scheduler, gscroll};
  };
  {
    const {f, scheduler, gscroll} = await setup();
    const before = scheduler.cancelled();
    f.win.dispatchEvent({type: 'pointerup', clientX: 300, clientY: 342});
    assert.ok(scheduler.cancelled() > before, 'pointerup cancels queued pan frames');
    scheduler.flush();
    assert.equal(f.card.classList.contains('dragging'), false);
    const stopped = gscroll.scrollTop;
    scheduler.flush();
    assert.equal(gscroll.scrollTop, stopped, 'no pan continues after release');
    assert.equal(scheduler.pending(), 0);
  }
  {
    const {f, scheduler, gscroll} = await setup();
    const before = scheduler.cancelled();
    f.win.dispatchEvent({type: 'keydown', key: 'Escape'});
    assert.equal(f.card.classList.contains('dragging'), false, 'Escape ends the drag immediately');
    assert.ok(scheduler.cancelled() > before, 'Escape cancels queued pan frames');
    assert.equal(scheduler.pending(), 0);
    const stopped = gscroll.scrollTop;
    scheduler.flush();
    assert.equal(gscroll.scrollTop, stopped);
  }
  {
    const {f, scheduler, gscroll} = await setup();
    const before = scheduler.cancelled();
    f.card.remove();
    f.flushMutations();
    assert.equal(f.card.classList.contains('dragging'), false, 'dispose tears the drag state down');
    assert.ok(scheduler.cancelled() > before, 'dispose cancels queued pan frames');
    assert.equal(scheduler.pending(), 0);
    const stopped = gscroll.scrollTop;
    scheduler.flush();
    assert.equal(gscroll.scrollTop, stopped);
  }
});

const tierSnapshotEntry = (harness, tier, selected, value, dflt = {}, opts = {}) => {
  const layer = {scope: opts.scope || 'global', bucket: harness, evaluated: true, status: selected === undefined ? 'default' : 'override'};
  if (selected !== undefined) layer.selected = selected;
  if (opts.present !== undefined) layer.present = opts.present;
  if (opts.legacy) layer.legacy = true;
  const entry = {
    key: 'agents.tier', selectors: {harness, tier}, default: dflt, value: value || {},
    source_scope: opts.sourceScope || 'builtin', source_bucket: opts.sourceBucket || '', conditional: false, layers: opts.layers || [layer],
    editable: true, disabled_reason: '', type: 'object'
  };
  if (opts.sourceInherited !== undefined) entry.source_inherited = opts.sourceInherited;
  return entry;
};
const waitModalClosed = async f => {
  for (let i = 0; i < 12 && f.card.querySelector('dialog.bm-dialog[open]'); i++) await tick();
  assert.equal(f.card.querySelector('dialog.bm-dialog[open]'), null);
};

test('Harness Mode atomic save sends one four-action POST and folds all stored/resolved pairs into the snapshot', async () => {
  const storedSmall = {backend: 'werk', model: 'stored-small', effort: 'low', provider: 'openrouter'};
  const snapshot = {entries: [
    tierSnapshotEntry('werk', 'small', storedSmall, {backend: 'werk', model: 'stored-small', effort: 'low', provider: 'openrouter'}, {}),
    tierSnapshotEntry('werk', 'medium', undefined, {backend: 'werk', model: 'inherited-med', effort: 'high', provider: 'openrouter'}, {model: 'default-med', effort: 'high', provider: 'openrouter'}),
    tierSnapshotEntry('werk', 'large', {backend: 'werk', model: 'stored-large', provider: 'openrouter'}, {backend: 'werk', model: 'stored-large', provider: 'openrouter'}, {}),
    tierSnapshotEntry('werk', 'xlarge', {backend: 'werk', model: 'stored-xl', provider: 'openrouter'}, {backend: 'werk', model: 'stored-xl', provider: 'openrouter'}, {})
  ]};
  const slotsResponse = {
    small: {stored: storedSmall, resolved: {backend: 'werk', model: 'stored-small', effort: 'low', provider: 'openrouter'}},
    medium: {stored: null, resolved: {backend: 'werk', model: 'default-med', effort: 'high', provider: 'openrouter'}},
    large: {stored: {backend: 'werk', model: 'new-large'}, resolved: {backend: 'werk', model: 'new-large'}},
    xlarge: {stored: null, resolved: {backend: 'werk', model: 'default-xl', provider: 'openrouter'}}
  };
  const response = {scope: 'global', target: '', context: {worktree: '', session: ''}, harness: 'werk', slots: slotsResponse};
  const f = await mountEditor({snapshot, harnessTiers: [response]});
  const beforeGets = f.requestUrls.length;
  f.card.querySelector('[data-id="h:werk"]').click();
  const d = modal(f);
  assert.equal(d.dataset.harnessMode, 'werk');
  const largeModel = rowNode(f, 'large').querySelector('.tr-bundle-model');
  assert.equal(largeModel.value, 'openrouter stored-large');
  change(largeModel, 'new-large');
  rowNode(f, 'xlarge').querySelector('[data-harness-reset="xlarge"]').click();
  const apply = d.querySelector('.bm-harness-apply');
  assert.equal(apply.disabled, false, apply.title);
  apply.click();
  assert.ok(modal(f), 'modal stays open while pending');
  assert.equal(d.getAttribute('aria-busy'), 'true');
  assert.equal(d.querySelector('.bm-harness-apply').disabled, true);
  assert.equal(rowNode(f, 'small').querySelector('.tr-bundle-model').disabled, true);
  d.dispatchEvent({type: 'keydown', key: 'Escape', bubbles: true});
  assert.ok(modal(f), 'pending Escape does not dismiss');
  await waitModalClosed(f);
  assert.equal(f.harnessRequests.length, 1, 'exactly one atomic POST');
  assert.equal(f.saves.length, 0, 'no legacy per-slot config writes');
  assert.deepEqual(plain(f.harnessRequests[0]), {
    scope: 'global', target: '', context: {worktree: '', session: ''}, harness: 'werk',
    slots: {
      small: {action: 'set', backend: 'werk', model: 'stored-small', effort: 'low', provider: 'openrouter'},
      medium: {action: 'reset'},
      large: {action: 'set', backend: 'werk', model: 'new-large', effort: ''},
      xlarge: {action: 'reset'}
    }
  });
  assert.equal(f.savedResults.length, 1);
  assert.equal(f.savedResults[0].written, 'global');
  assert.equal(f.savedResults[0].result.entry.key, 'agents.tier');
  assert.equal(f.savedResults[0].result.affected_entries.length, 4);
  const byTier = tier => f.getSnapshot().entries.find(entry => entry.key === 'agents.tier' && entry.selectors.tier === tier);
  assert.deepEqual(plain(byTier('small').layers.find(layer => layer.scope === 'global').selected), storedSmall);
  assert.equal(Object.hasOwn(byTier('medium').layers.find(layer => layer.scope === 'global'), 'selected'), false);
  assert.deepEqual(plain(byTier('medium').value), slotsResponse.medium.resolved);
  assert.deepEqual(plain(byTier('large').layers.find(layer => layer.scope === 'global').selected), {backend: 'werk', model: 'new-large'});
  assert.equal(Object.hasOwn(byTier('xlarge').layers.find(layer => layer.scope === 'global'), 'selected'), false);
  assert.equal(f.requestUrls.length, beforeGets + 1, 'clean graph reloads authoritative resolution');
  assert.equal(f.previews.length, 0, 'clean graph refresh does not reuse a stale preview');
});

test('Harness Mode omits Werk provider on model-only edits and preserves explicit empty provider selection', async () => {
  const snapshot = {entries: [
    tierSnapshotEntry('werk', 'small', undefined, {backend: 'werk', model: 'old-model', provider: 'openrouter'}, {}),
    tierSnapshotEntry('werk', 'medium', undefined, {}, {}),
    tierSnapshotEntry('werk', 'large', undefined, {}, {}),
    tierSnapshotEntry('werk', 'xlarge', undefined, {}, {})
  ]};
  const f = await mountEditor({snapshot, harnessTiers: body => {
    const slots = {};
    SIZES.forEach(size => {
      const edit = body.slots[size];
      if (edit.action === 'reset') { slots[size] = {stored: null, resolved: {}}; return; }
      const stored = {};
      ['backend', 'model', 'effort', 'provider'].forEach(key => { if (Object.hasOwn(edit, key)) stored[key] = edit[key]; });
      slots[size] = {stored, resolved: Object.assign({provider: 'openrouter'}, stored)};
    });
    return {scope: 'global', target: '', context: {worktree: '', session: ''}, harness: 'werk', slots};
  }});
  f.card.querySelector('[data-id="h:werk"]').click();
  change(rowNode(f, 'small').querySelector('.tr-bundle-model'), 'new-model');
  modal(f).querySelector('.bm-harness-apply').click();
  await waitModalClosed(f);
  assert.deepEqual(plain(f.harnessRequests[0].slots.small), {action: 'set', backend: 'werk', model: 'new-model', effort: ''});
  assert.equal(Object.hasOwn(f.harnessRequests[0].slots.small, 'provider'), false, 'model-only edit omits Werk provider');
  f.card.querySelector('[data-id="h:werk"]').click();
  const provider = rowNode(f, 'small').querySelector('.tr-bundle-provider');
  assert.equal(provider.value, 'openrouter');
  provider.value = '';
  provider.dispatchEvent({type: 'change', bubbles: true});
  change(rowNode(f, 'small').querySelector('.tr-bundle-model'), 'other-model');
  modal(f).querySelector('.bm-harness-apply').click();
  await waitModalClosed(f);
  assert.deepEqual(plain(f.harnessRequests[1].slots.small), {action: 'set', backend: 'werk', model: 'other-model', effort: '', provider: ''});
  assert.equal(Object.hasOwn(f.harnessRequests[1].slots.small, 'provider'), true, 'intentional empty provider selection is explicit');
});

// Shared testwait budget (no file-local tick loop or per-call timeout): adapt
// this file's predicate-first call sites to waitUntil(condition, predicate).
const waitUntil = (predicate, what) => sharedWaitUntil(what, predicate);
const deferred = () => {
  let resolve, reject;
  const promise = new Promise((res, rej) => { resolve = res; reject = rej; });
  return {promise, resolve, reject};
};
const harnessReply = body => {
  const slots = {};
  SIZES.forEach(size => {
    const edit = (body.slots && body.slots[size]) || {action: 'reset'};
    if (edit.action === 'reset') { slots[size] = {stored: null, resolved: {}}; return; }
    const stored = {};
    ['backend', 'model', 'effort', 'provider'].forEach(key => { if (Object.hasOwn(edit, key)) stored[key] = edit[key]; });
    slots[size] = {stored, resolved: Object.assign({}, stored)};
  });
  return {scope: body.scope, target: body.target, context: body.context, harness: body.harness, slots};
};

test('decision supports wildcard drag and inspector edits while saving preserves legacy size selectors', async () => {
  const f = await mountEditor({storedGlobal: {nodes: {decision: {small: 'agy.*', medium: 'codex.large'}}}});
  const decisionCard = () => f.card.querySelector('[data-node="decision"]');
  const card = decisionCard();
  assert.ok(card.classList.contains('single-source'));
  assert.equal(card.dataset.singleSource, 'decision');
  assert.equal(card.querySelectorAll('[data-pin-out]').length, 1);
  assert.equal(card.querySelector('[data-pin-out="single"]').dataset.pinTier, 'single');
  assert.equal(card.querySelector('.tstrip.src'), null, 'single-source role has no size comb');
  assert.equal(card.querySelector('[data-pin-out="small"]'), null);
  assert.equal(card.querySelector('[data-pin-out="medium"]'), null);

  // Wildcard drag from the decision card body onto the codex terminal writes only nodes.decision["*"].
  card._rect = {left: 0, top: 100, right: 232, bottom: 136, width: 232, height: 36};
  const zone = f.card.querySelector('[data-id="h:codex"]');
  zone._rect = {left: 400, top: 200, right: 632, bottom: 236, width: 232, height: 36};
  f.doc.elementFromPoint = () => null;
  card.dispatchEvent({type: 'pointerdown', button: 0, clientX: 10, clientY: 110, bubbles: true});
  f.win.dispatchEvent({type: 'pointermove', clientX: 10, clientY: 118});
  assert.equal(f.card.classList.contains('dragging'), true);
  f.doc.elementFromPoint = () => zone;
  f.win.dispatchEvent({type: 'pointermove', clientX: 120, clientY: 90});
  assert.equal(zone.classList.contains('dz-ok'), true, 'codex terminal accepts a single-source wildcard drop');
  assert.equal(f.card.dataset.dragTier, '*');
  f.win.dispatchEvent({type: 'pointerup', clientX: 120, clientY: 90});
  await waitUntil(() => f.previews.length === 1 && decisionCard().title.includes('codex-model'), 'first decision preview');
  assert.deepEqual(plain(f.state.scopes.global.cur.nodes.decision), {small: 'agy.*', medium: 'codex.large', '*': 'codex.*'});
  assert.deepEqual(plain(f.previews[0].value.nodes.decision), {small: 'agy.*', medium: 'codex.large', '*': 'codex.*'});
  assert.match(decisionCard().title, /codex-model/);
  assert.match(decisionCard().title, /codex/i);

  // The inspector exposes one wildcard pointer and no size exceptions; edits keep legacy sizes.
  selectNode(f.card, 'decision');
  let insp = f.card.querySelector('[data-tier-inspector]');
  assert.ok(insp.querySelector('.tr-single-info'));
  assert.ok(insp.querySelector('.tag.single-tag'));
  assert.equal(insp.querySelector('[data-exception]'), null);
  assert.equal(insp.querySelector('[data-tier-exceptions="1"]'), null);
  const target = control(f.card, '*:target');
  assert.equal(target.value, 'harness:codex');
  target.value = 'harness:claude';
  target.dispatchEvent({type: 'change', bubbles: true});
  await waitUntil(() => f.previews.length === 2 && decisionCard().title.includes('claude-model'), 'inspector decision preview');
  assert.deepEqual(plain(f.state.scopes.global.cur.nodes.decision), {small: 'agy.*', medium: 'codex.large', '*': 'claude.*'});
  assert.deepEqual(plain(f.previews[1].value.nodes.decision), {small: 'agy.*', medium: 'codex.large', '*': 'claude.*'});
  assert.match(decisionCard().title, /claude-model/);

  const request = await saveRouting(f);
  assert.equal(f.saves.length, 1);
  assert.equal(f.harnessRequests.length, 0);
  assert.deepEqual(plain(request.value.nodes.decision), {small: 'agy.*', medium: 'codex.large', '*': 'claude.*'});
  await waitUntil(() => Boolean(f.state.scopes.global.saved && f.state.scopes.global.saved.nodes && f.state.scopes.global.saved.nodes.decision), 'saved decision reloaded');
  assert.deepEqual(plain(f.state.scopes.global.saved.nodes.decision), {small: 'agy.*', medium: 'codex.large', '*': 'claude.*'});
  await waitUntil(() => decisionCard().title.includes('claude-model'), 'decision shows saved single route');
  assert.ok(decisionCard().querySelector('[data-pin-out="single"]'));
});

test('decision readout follows the authoritative single_route after a Claude harness edit and reset', async () => {
  // The harness POST flips the model the next authoritative graph GET returns
  // as decision.single_route.model (adjustView runs inside that GET handler);
  // the production card title/inspector must render it, not a local preview.
  let decisionModel = 'haiku';
  const snapshot = {entries: [
    tierSnapshotEntry('claude', 'small', undefined, {backend: 'claude', model: 'haiku'}, {backend: 'claude', model: 'haiku'}),
    tierSnapshotEntry('claude', 'medium', undefined, {backend: 'claude', model: 'claude-sonnet-4-6'}, {backend: 'claude', model: 'claude-sonnet-4-6'}),
    tierSnapshotEntry('claude', 'large', undefined, {backend: 'claude', model: 'claude-opus-4-6'}, {backend: 'claude', model: 'claude-opus-4-6'}),
    tierSnapshotEntry('claude', 'xlarge', undefined, {backend: 'claude', model: 'claude-opus-4-6'}, {backend: 'claude', model: 'claude-opus-4-6'})
  ]};
  const f = await mountEditor({
    storedGlobal: {nodes: {decision: {'*': 'claude.*'}}},
    snapshot,
    adjustView: (view, {preview}) => {
      if (preview) return;
      const decision = view.nodes.find(n => n.name === 'decision');
      if (decision && decision.single_route) decision.single_route = Object.assign({}, decision.single_route, {harness: 'claude', model: decisionModel});
    },
    harnessTiers: body => {
      const reply = harnessReply(body);
      const edit = body.slots.small;
      decisionModel = edit.action === 'reset' ? 'haiku' : edit.model;
      reply.slots.small = edit.action === 'reset'
        ? {stored: null, resolved: {backend: 'claude', model: decisionModel}}
        : {stored: {backend: 'claude', model: edit.model, effort: edit.effort || ''}, resolved: {backend: 'claude', model: edit.model, effort: edit.effort || ''}};
      return reply;
    }
  });
  const decisionCard = () => f.card.querySelector('[data-node="decision"]');
  const inspectorResolved = () => {
    selectNode(f.card, 'decision');
    return f.card.querySelector('[data-tier-inspector]').querySelector('.tr-single-resolved');
  };
  assert.match(decisionCard().title, /haiku/, 'initial decision readout shows the Claude small default');
  assert.doesNotMatch(decisionCard().title, /claude-sonnet-4-6/);
  assert.match(inspectorResolved().textContent, /haiku/);

  const getsBeforeEdit = f.requestUrls.length;
  f.card.querySelector('[data-id="h:claude"]').click();
  assert.equal(modal(f).dataset.harnessMode, 'claude');
  assert.equal(rowNode(f, 'small').querySelector('.tr-bundle-model').value, 'haiku');
  change(rowNode(f, 'small').querySelector('.tr-bundle-model'), 'claude-sonnet-4-6');
  modal(f).querySelector('.bm-harness-apply').click();
  await waitModalClosed(f);
  await waitUntil(() => decisionCard()?.title.includes('claude-sonnet-4-6'), 'decision readout shows edited Claude small model');
  assert.equal(f.harnessRequests.length, 1);
  assert.equal(f.harnessRequests[0].harness, 'claude');
  assert.equal(f.harnessRequests[0].slots.small.action, 'set');
  assert.equal(f.harnessRequests[0].slots.small.model, 'claude-sonnet-4-6');
  assert.ok(f.requestUrls.length > getsBeforeEdit, 'post-save graph GET supplied the new single_route');
  assert.match(decisionCard().title, /claude-sonnet-4-6/, 'decision readout renders the GET single_route model');
  assert.doesNotMatch(decisionCard().title, /haiku/);
  assert.match(inspectorResolved().textContent, /claude-sonnet-4-6/);

  const getsBeforeReset = f.requestUrls.length;
  f.card.querySelector('[data-id="h:claude"]').click();
  rowNode(f, 'small').querySelector('[data-harness-reset="small"]').click();
  modal(f).querySelector('.bm-harness-apply').click();
  await waitModalClosed(f);
  await waitUntil(() => decisionCard()?.title.includes('haiku'), 'decision readout returns to haiku after reset');
  assert.equal(f.harnessRequests.length, 2);
  assert.deepEqual(plain(f.harnessRequests[1].slots.small), {action: 'reset'});
  assert.ok(f.requestUrls.length > getsBeforeReset, 'post-reset graph GET supplied the restored single_route');
  assert.match(decisionCard().title, /haiku/, 'decision readout renders the restored GET single_route model');
  assert.doesNotMatch(decisionCard().title, /claude-sonnet-4-6/);
  assert.match(inspectorResolved().textContent, /haiku/);
});

test('absent single_slot metadata keeps legacy presentation and never synthesizes decision', async () => {
  const f = await mountEditor({omitSingleSlotMetadata: true, storedGlobal: {nodes: {decision: {small: 'agy.*'}}}});
  const legacy = f.card.querySelector('[data-node="decision"]');
  assert.ok(legacy, 'backend-returned legacy role stays visible');
  assert.equal(legacy.classList.contains('single-source'), false);
  assert.equal(legacy.dataset.singleSource, undefined);
  assert.equal(legacy.querySelector('[data-pin-out="single"]'), null);
  assert.ok(legacy.querySelector('[data-pin-out="small"]'), 'legacy role keeps size pins from its edges');
  assert.ok(legacy.querySelector('.szl'));
  selectNode(f.card, 'decision');
  const insp = f.card.querySelector('[data-tier-inspector]');
  assert.equal(insp.querySelector('.tr-single-info'), null);
  assert.equal(insp.querySelector('.tr-single-resolved'), null);
  assert.equal(insp.querySelector('.tag.single-tag'), null);
  assert.ok(insp.querySelector('[data-tier-exceptions="1"]'), 'legacy presentation keeps size exceptions');

  const missing = await mountEditor({
    omitSingleSlotMetadata: true,
    adjustView: view => { view.nodes = view.nodes.filter(n => n.name !== 'decision'); }
  });
  assert.equal(missing.card.querySelector('[data-node="decision"]'), null, 'missing decision is not synthesized');
  assert.equal(missing.card.querySelectorAll('.single-source').length, 0, 'no role names are inferred as single-source');
  assert.equal(missing.card.querySelectorAll('[data-pin-out="single"]').length, 0);
});

test('single_slot DTO truth drives single-source rendering, unresolved/error evidence, and explicit false', async () => {
  const f = await mountEditor({
    storedGlobal: {nodes: {decision: {'*': 'agy.*'}, 'ticket-impl': {'*': 'implement:*'}, 'compaction-summary': {'*': 'codex.*'}, 'whiteboard-executor': {'*': 'codex.*'}}},
    adjustView: view => {
      const decision = view.nodes.find(n => n.name === 'decision');
      decision.single_slot = true;
      decision.nominal_tier = '@lead.medium';
      delete decision.single_route;
      const impl = view.nodes.find(n => n.name === 'ticket-impl');
      impl.single_slot = true;
      impl.nominal_tier = 'xlarge';
      impl.edges = [{selector: '*', kind: 'harness', to: 'agy', size: '*'}, {selector: 'small', kind: 'harness', to: 'codex', size: '*'}, {selector: 'kind', kind: 'caller', to: 'claude', size: '*'}];
      impl.single_route = {token: 'ticket-impl:xlarge', size: 'xlarge', resolved: 'xlarge', harness: 'agy', model: 'custom-model', hops: [{from: 'ticket-impl:xlarge', to: 'agy.xlarge', via: 'harness'}]};
      const comp = view.nodes.find(n => n.name === 'compaction-summary');
      comp.single_slot = true;
      comp.nominal_tier = 'small';
      comp.single_route = {token: 'compaction-summary:small', size: 'small', error: 'route exploded'};
      const exec = view.nodes.find(n => n.name === 'whiteboard-executor');
      exec.single_slot = false;
      delete exec.nominal_tier;
      delete exec.single_route;
    }
  });
  const decision = f.card.querySelector('[data-node="decision"]');
  assert.ok(decision.classList.contains('single-source'));
  assert.match(decision.title, /decision/);
  assert.doesNotMatch(decision.title, /agy-model|codex-model/);
  assert.equal(decision.querySelector('.single-szl').dataset.tierIcon, 'medium', 'qualified nominal_tier selects the DTO tier');
  selectNode(f.card, 'decision');
  let insp = f.card.querySelector('[data-tier-inspector]');
  assert.equal(insp.querySelector('.tr-single-resolved').dataset.tierSingleUnresolved, '1');
  assert.equal(insp.querySelectorAll('.tlines .tline').length, 0, 'missing single_route never falls back to legacy routes');
  assert.doesNotMatch(insp.textContent, /agy-model|codex-model/);

  const impl = f.card.querySelector('[data-node="ticket-impl"]');
  assert.ok(impl.classList.contains('single-source'), 'single_slot true is authoritative for any role name');
  assert.equal(impl.dataset.singleSource, 'ticket-impl');
  assert.equal(impl.querySelector('.single-szl').dataset.tierIcon, 'xlarge');
  assert.match(impl.title, /custom-model/);
  assert.equal(impl.querySelectorAll('[data-pin-out]').length, 1);
  selectNode(f.card, 'ticket-impl');
  insp = f.card.querySelector('[data-tier-inspector]');
  assert.match(insp.querySelector('.tr-single-resolved').textContent, /custom-model/);
  assert.equal(insp.querySelector('.tr-single-resolved').dataset.tierSingleUnresolved, undefined);
  assert.equal(insp.querySelector('[data-exception]'), null);

  const comp = f.card.querySelector('[data-node="compaction-summary"]');
  assert.ok(comp.classList.contains('single-source'));
  assert.match(comp.title, /route exploded/);
  assert.doesNotMatch(comp.title, /codex-model/);
  selectNode(f.card, 'compaction-summary');
  insp = f.card.querySelector('[data-tier-inspector]');
  assert.match(insp.querySelector('.tr-single-resolved').textContent, /route exploded/);
  assert.doesNotMatch(insp.querySelector('.tr-single-resolved').textContent, /codex-model/);

  const exec = f.card.querySelector('[data-node="whiteboard-executor"]');
  assert.equal(exec.classList.contains('single-source'), false, 'single_slot false keeps legacy multi-tier presentation');
  assert.equal(exec.querySelector('[data-pin-out="single"]'), null);
  selectNode(f.card, 'whiteboard-executor');
  insp = f.card.querySelector('[data-tier-inspector]');
  assert.equal(insp.querySelector('.tr-single-info'), null);
  assert.ok(insp.querySelector('[data-tier-exceptions="1"]'));
});

test('Harness Mode is read-only when single-slot metadata is absent', async () => {
  const snapshot = {entries: [
    tierSnapshotEntry('werk', 'small', undefined, {backend: 'werk', model: 'old-small'}, {}),
    tierSnapshotEntry('werk', 'medium', undefined, {}, {}),
    tierSnapshotEntry('werk', 'large', undefined, {}, {}),
    tierSnapshotEntry('werk', 'xlarge', undefined, {}, {})
  ]};
  const f = await mountEditor({snapshot, omitSingleSlotMetadata: true, harnessTiers: [harnessReply({slots: {}})]});
  const row = f.card.querySelector('[data-harness-row="werk"]');
  assert.ok(row);
  row.click();
  const d = modal(f);
  assert.equal(d.dataset.harnessMode, 'werk');
  assert.equal(d.querySelector('.bm-harness-apply'), null, 'no submit control in read-only mode');
  assert.equal(d.querySelector('.bm-modal-foot .bm-harness-apply'), null);
  assert.match(d.textContent, new RegExp(enTable['js.settings.tier_routing.matrix.read_only']));
  const model = rowNode(f, 'small').querySelector('.tr-bundle-model');
  assert.equal(model.disabled, true);
  assert.equal(model.value, 'old-small');
  assert.equal(rowNode(f, 'small').querySelector('.bm-harness-reset').disabled, true);
  assert.equal(f.harnessRequests.length, 0);
  d.querySelector('.bm-cancel-btn').click();
  assert.equal(f.card.querySelector('dialog.bm-dialog[open]'), null);
  assert.equal(f.harnessRequests.length, 0);
  assert.equal(f.saves.length, 0);
});

test('Harness Mode pending save blocks duplicate submission and every dismissal path', async () => {
  const gate = deferred();
  const snapshot = {entries: [
    tierSnapshotEntry('werk', 'small', undefined, {backend: 'werk', model: 'old-small'}, {}),
    tierSnapshotEntry('werk', 'medium', undefined, {}, {}),
    tierSnapshotEntry('werk', 'large', undefined, {}, {}),
    tierSnapshotEntry('werk', 'xlarge', undefined, {}, {})
  ]};
  const f = await mountEditor({snapshot, harnessTiers: body => body.slots.small.model === 'pending-model' ? gate.promise : harnessReply(body)});
  f.card.querySelector('[data-id="h:werk"]').click();
  change(rowNode(f, 'small').querySelector('.tr-bundle-model'), 'pending-model');
  const d = modal(f);
  d.querySelector('.bm-harness-apply').click();
  await waitUntil(() => f.harnessRequests.length === 1, 'first harness POST starts');
  assert.ok(modal(f), 'modal stays open while pending');
  assert.equal(d.getAttribute('aria-busy'), 'true');
  assert.equal(d.querySelector('.bm-harness-apply').disabled, true);
  assert.equal(d.querySelector('.bm-cancel-btn').disabled, true);
  assert.equal(d.querySelector('.bm-modal-close').disabled, true);
  assert.equal(rowNode(f, 'small').querySelector('.tr-bundle-model').disabled, true);
  assert.equal(rowNode(f, 'small').querySelector('.bm-harness-reset').disabled, true);
  d.querySelector('.bm-harness-apply').dispatchEvent({type: 'click', bubbles: true});
  assert.equal(f.harnessRequests.length, 1, 'duplicate submit guarded');
  d.dispatchEvent({type: 'keydown', key: 'Escape', bubbles: true});
  assert.ok(modal(f), 'pending Escape does not dismiss');
  d.dispatchEvent({type: 'cancel'});
  assert.ok(modal(f), 'pending cancel event does not dismiss');
  d.querySelector('.bm-cancel-btn').dispatchEvent({type: 'click', bubbles: true});
  assert.ok(modal(f), 'pending Cancel button does not dismiss');
  d.querySelector('.bm-modal-close').dispatchEvent({type: 'click', bubbles: true});
  assert.ok(modal(f), 'pending close button does not dismiss');
  d.dispatchEvent({type: 'click', bubbles: true});
  assert.ok(modal(f), 'pending backdrop click does not dismiss');
  assert.equal(f.harnessRequests.length, 1);
  gate.resolve(harnessReply(f.harnessRequests[0]));
  await waitModalClosed(f);
  assert.equal(f.harnessRequests.length, 1, 'exactly one atomic POST');
  assert.equal(f.saves.length, 0);
  assert.equal(f.savedResults.length, 1);
});

for (const [status, code, message] of [
  [400, 'invalid_request', '400 bad slots'],
  [403, 'forbidden', '403 forbidden scope'],
  [409, 'config_error', '409 conflict while writing'],
  [500, 'config_error', '500 daemon failure']
]) {
  test('Harness Mode ' + status + ' error envelope preserves drafts/reset/provider intent and retries', async () => {
    const snapshot = {entries: [
      tierSnapshotEntry('werk', 'small', {backend: 'werk', model: 'stored-small', effort: 'low', provider: 'openrouter'}, {backend: 'werk', model: 'stored-small', effort: 'low', provider: 'openrouter'}, {}),
      tierSnapshotEntry('werk', 'medium', undefined, {backend: 'werk', model: 'inherited-med', effort: 'high', provider: 'openrouter'}, {backend: 'werk', model: 'def-med', effort: 'high', provider: 'openrouter'}),
      tierSnapshotEntry('werk', 'large', {backend: 'werk', model: 'stored-large', effort: 'low', provider: 'openrouter'}, {backend: 'werk', model: 'stored-large', effort: 'low', provider: 'openrouter'}, {}),
      tierSnapshotEntry('werk', 'xlarge', undefined, {backend: 'werk', model: 'inherited-xl', effort: 'high', provider: 'openrouter'}, {backend: 'werk', model: 'def-xl', effort: 'high', provider: 'openrouter'})
    ]};
    const f = await mountEditor({snapshot, harnessTiers: (body, {index}) => index === 0 ? {status, ok: false, body: {error: {code, message}}} : harnessReply(body)});
    const snapBefore = plain(f.getSnapshot());
    f.card.querySelector('[data-id="h:werk"]').click();
    change(rowNode(f, 'small').querySelector('.tr-bundle-model'), 'new-small');
    rowNode(f, 'medium').querySelector('[data-harness-reset="medium"]').click();
    const provider = rowNode(f, 'large').querySelector('.tr-bundle-provider');
    provider.value = '';
    provider.dispatchEvent({type: 'change', bubbles: true});
    change(rowNode(f, 'large').querySelector('.tr-bundle-model'), 'new-large-model');
    const d = modal(f);
    d.querySelector('.bm-harness-apply').click();
    await waitUntil(() => {
      const err = d.querySelector('.bm-global-err');
      return f.harnessRequests.length === 1 && err && !err.hidden && err.textContent === message;
    }, status + ' error envelope rendered');
    const err = d.querySelector('.bm-global-err');
    assert.equal(err.getAttribute('role'), 'alert');
    assert.equal(err.textContent, message);
    assert.equal(f.card.querySelector('.toast').textContent, message);
    assert.ok(modal(f), 'modal stays open after failure');
    assert.equal(d.getAttribute('aria-busy'), 'false');
    assert.equal(d.querySelector('.bm-harness-apply').disabled, false, 'retry is enabled');
    assert.equal(rowNode(f, 'small').querySelector('.tr-bundle-model').disabled, false);
    assert.match(rowNode(f, 'small').querySelector('.tr-bundle-model').value, /new-small/);
    assert.match(rowNode(f, 'large').querySelector('.tr-bundle-model').value, /new-large-model/);
    assert.equal(rowNode(f, 'large').querySelector('.tr-bundle-provider').value, '');
    const reset = rowNode(f, 'medium').querySelector('[data-harness-reset="medium"]');
    assert.equal(reset.classList.contains('is-default'), true, 'reset intent survives the error');
    assert.equal(reset.disabled, true);
    assert.match(rowNode(f, 'xlarge').querySelector('.tr-bundle-model').value, /inherited-xl/);
    assert.deepEqual(plain(f.getSnapshot()), snapBefore, 'no local snapshot mutation on failure');
    assert.equal(f.savedResults.length, 0);
    assert.equal(f.saves.length, 0);
    assert.equal(f.savePaths.length, 0);
    const firstPayload = plain(f.harnessRequests[0]);
    assert.equal(firstPayload.slots.small.action, 'set');
    assert.equal(firstPayload.slots.small.backend, 'werk');
    assert.equal(firstPayload.slots.small.model, 'new-small');
    assert.equal(Object.hasOwn(firstPayload.slots.small, 'provider'), false);
    assert.deepEqual(firstPayload.slots.medium, {action: 'reset'});
    assert.equal(firstPayload.slots.large.action, 'set');
    assert.equal(firstPayload.slots.large.backend, 'werk');
    assert.equal(firstPayload.slots.large.model, 'new-large-model');
    assert.equal(firstPayload.slots.large.provider, '');
    assert.deepEqual(firstPayload.slots.xlarge, {action: 'reset'});
    d.querySelector('.bm-harness-apply').click();
    await waitModalClosed(f);
    assert.equal(f.harnessRequests.length, 2);
    assert.deepEqual(plain(f.harnessRequests[1]), firstPayload, 'retry preserves exact draft, reset and provider intent');
    assert.equal(f.saves.length, 0);
    assert.equal(f.savedResults.length, 1);
  });
}

for (const [status, responseBody, rawExpected] of [
  [404, {}, 'js.settings.error.upgrade_required'],
  [405, {error: {code: 'config_error', message: 'atomic endpoint not allowed'}}, 'atomic endpoint not allowed']
]) {
  test('Harness Mode ' + status + ' unsupported atomic save preserves draft, disables submission, and recovers after refresh', async () => {
    const snapshot = {entries: [
      tierSnapshotEntry('werk', 'small', undefined, {backend: 'werk', model: 'old-small'}, {}),
      tierSnapshotEntry('werk', 'medium', undefined, {}, {}),
      tierSnapshotEntry('werk', 'large', undefined, {}, {}),
      tierSnapshotEntry('werk', 'xlarge', undefined, {}, {})
    ]};
    const expected = enTable[rawExpected] || rawExpected;
    const f = await mountEditor({snapshot, harnessTiers: (body, {index}) => index === 0 ? {status, ok: false, body: responseBody} : harnessReply(body)});
    f.card.querySelector('[data-id="h:werk"]').click();
    change(rowNode(f, 'small').querySelector('.tr-bundle-model'), 'unsupported-draft');
    const d = modal(f);
    d.querySelector('.bm-harness-apply').click();
    await waitUntil(() => {
      const err = d.querySelector('.bm-global-err');
      return f.harnessRequests.length === 1 && err && !err.hidden && err.textContent === expected;
    }, status + ' unsupported feedback');
    assert.equal(d.querySelector('.bm-global-err').textContent, expected);
    assert.equal(f.card.querySelector('.toast').textContent, expected);
    assert.ok(modal(f));
    const apply = d.querySelector('.bm-harness-apply');
    assert.equal(apply.disabled, true, 'further atomic submission disabled for this context');
    assert.equal(apply.title, enTable['js.settings.error.upgrade_required']);
    apply.dispatchEvent({type: 'click', bubbles: true});
    assert.equal(f.harnessRequests.length, 1);
    assert.match(rowNode(f, 'small').querySelector('.tr-bundle-model').value, /unsupported-draft/);
    assert.equal(f.saves.length, 0, 'never falls back to legacy leaf writes');
    assert.equal(f.savePaths.length, 0);
    d.querySelector('.bm-cancel-btn').click();
    assert.equal(f.card.querySelector('dialog.bm-dialog[open]'), null);
    await f.card.wsRefreshAfterTransfer(false);
    assert.equal(f.harnessRequests.length, 1);
    f.card.querySelector('[data-id="h:werk"]').click();
    change(rowNode(f, 'small').querySelector('.tr-bundle-model'), 'after-refresh');
    const retry = modal(f).querySelector('.bm-harness-apply');
    assert.equal(retry.disabled, false, 'refresh re-enables atomic submission');
    retry.click();
    await waitModalClosed(f);
    assert.equal(f.harnessRequests.length, 2);
    assert.match(plain(f.harnessRequests[1].slots.small).model, /after-refresh/);
    assert.equal(f.saves.length, 0);
    assert.equal(f.savedResults.length, 1);
  });
}

const harnessSnapshot = (harness, slots) => ({
  entries: SIZES.map(size => {
    const slot = slots[size] || {};
    return tierSnapshotEntry(harness, size, slot.selected, slot.value || {}, slot.default || {});
  })
});

test('Harness Mode transport retry requests a fresh snapshot before rewriting and preserves all draft actions', async () => {
  const snapshot = {entries: [
    tierSnapshotEntry('werk', 'small', {backend: 'werk', model: 'stored-small', effort: 'low', provider: 'openrouter'}, {backend: 'werk', model: 'stored-small', effort: 'low', provider: 'openrouter'}, {}),
    tierSnapshotEntry('werk', 'medium', undefined, {backend: 'werk', model: 'inherited-med', effort: 'high', provider: 'openrouter'}, {backend: 'werk', model: 'def-med', effort: 'high', provider: 'openrouter'}),
    tierSnapshotEntry('werk', 'large', {backend: 'werk', model: 'stored-large', effort: 'low', provider: 'openrouter'}, {backend: 'werk', model: 'stored-large', effort: 'low', provider: 'openrouter'}, {}),
    tierSnapshotEntry('werk', 'xlarge', undefined, {backend: 'werk', model: 'inherited-xl', effort: 'high', provider: 'openrouter'}, {backend: 'werk', model: 'def-xl', effort: 'high', provider: 'openrouter'})
  ]};
  const events = [];
  let f;
  f = await mountEditor({snapshot, harnessTiers: (body, {index}) => {
    events.push({index, snapshots: f ? f.snapshotRequests.length : -1, payload: plain(body)});
    return index === 0 ? 'throw' : harnessReply(body);
  }});
  const snapBefore = plain(f.getSnapshot());
  f.card.querySelector('[data-id="h:werk"]').click();
  change(rowNode(f, 'small').querySelector('.tr-bundle-model'), 'draft-small');
  rowNode(f, 'medium').querySelector('[data-harness-reset="medium"]').click();
  const provider = rowNode(f, 'large').querySelector('.tr-bundle-provider');
  provider.value = '';
  provider.dispatchEvent({type: 'change', bubbles: true});
  change(rowNode(f, 'large').querySelector('.tr-bundle-model'), 'draft-large');
  change(rowNode(f, 'xlarge').querySelector('.tr-bundle-model'), 'draft-xl');
  const d = modal(f);
  d.querySelector('.bm-harness-apply').click();
  await waitUntil(() => {
    const err = d.querySelector('.bm-global-err');
    return f.harnessRequests.length === 1 && err && !err.hidden && err.textContent === 'injected harness-tiers transport failure';
  }, 'transport failure surfaced');
  assert.equal(f.snapshotRequests.length, 0, 'no snapshot refresh before the retry');
  assert.ok(modal(f), 'modal stays open after transport failure');
  assert.equal(d.getAttribute('aria-busy'), 'false');
  assert.equal(d.querySelector('.bm-harness-apply').disabled, false);
  assert.match(rowNode(f, 'small').querySelector('.tr-bundle-model').value, /draft-small/);
  assert.equal(rowNode(f, 'medium').querySelector('[data-harness-reset="medium"]').classList.contains('is-default'), true);
  assert.equal(rowNode(f, 'large').querySelector('.tr-bundle-provider').value, '');
  assert.match(rowNode(f, 'xlarge').querySelector('.tr-bundle-model').value, /draft-xl/);
  assert.deepEqual(plain(f.getSnapshot()), snapBefore);
  assert.equal(f.savedResults.length, 0);
  d.querySelector('.bm-harness-apply').click();
  await waitModalClosed(f);
  assert.equal(events.length, 2);
  assert.equal(events[0].index, 0);
  assert.equal(events[0].snapshots, 0);
  assert.equal(events[1].index, 1);
  assert.equal(events[1].snapshots, 1, 'fresh snapshot was requested before the retried POST');
  assert.deepEqual(events[1].payload, events[0].payload, 'all four actions survive the refresh');
  assert.equal(f.harnessRequests.length, 2);
  assert.equal(f.snapshotRequests.length, 1);
  const snapUrl = new URL('http://localhost' + f.snapshotRequests[0]);
  assert.equal(snapUrl.pathname, '/api/config/snapshot');
  assert.equal(snapUrl.searchParams.get('scope'), 'global');
  assert.equal(f.saves.length, 0);
  assert.ok(f.savedResults.length >= 1, 'snapshot synchronized on refresh and success');
  assert.equal(f.savedResults.at(-1).written, 'global');
  assert.equal(f.savedResults.at(-1).result.affected_entries.length, 4);
  const byTier = tier => f.getSnapshot().entries.find(entry => entry.key === 'agents.tier' && entry.selectors.tier === tier);
  assert.equal(byTier('small').layers.find(layer => layer.scope === 'global').selected.model, 'draft-small');
  assert.equal(Object.hasOwn(byTier('medium').layers.find(layer => layer.scope === 'global'), 'selected'), false);
});

test('Harness Mode retry blocks the rewrite when the fresh snapshot fails and succeeds on the next attempt', async () => {
  const snapshot = {entries: [
    tierSnapshotEntry('werk', 'small', undefined, {backend: 'werk', model: 'inherited-small'}, {}),
    tierSnapshotEntry('werk', 'medium', undefined, {backend: 'werk', model: 'inherited-med'}, {model: 'def-med'}),
    tierSnapshotEntry('werk', 'large', undefined, {backend: 'werk', model: 'inherited-large'}, {}),
    tierSnapshotEntry('werk', 'xlarge', undefined, {backend: 'werk', model: 'inherited-xl'}, {model: 'def-xl'})
  ]};
  const f = await mountEditor({snapshot, snapshotFailures: [true, false], harnessTiers: (body, {index}) => index === 0 ? 'throw' : harnessReply(body)});
  const snapBefore = plain(f.getSnapshot());
  f.card.querySelector('[data-id="h:werk"]').click();
  change(rowNode(f, 'small').querySelector('.tr-bundle-model'), 'draft-s');
  rowNode(f, 'medium').querySelector('[data-harness-reset="medium"]').click();
  change(rowNode(f, 'large').querySelector('.tr-bundle-model'), 'draft-l');
  change(rowNode(f, 'xlarge').querySelector('.tr-bundle-model'), 'draft-xl');
  const d = modal(f);
  d.querySelector('.bm-harness-apply').click();
  await waitUntil(() => {
    const err = d.querySelector('.bm-global-err');
    return f.harnessRequests.length === 1 && err && !err.hidden && err.textContent === 'injected harness-tiers transport failure';
  }, 'first transport failure');
  const firstPayload = plain(f.harnessRequests[0]);
  d.querySelector('.bm-harness-apply').click();
  await waitUntil(() => f.snapshotRequests.length === 1 && d.getAttribute('aria-busy') === 'false' && !d.querySelector('.bm-global-err').hidden, 'snapshot failure settled');
  assert.equal(d.querySelector('.bm-global-err').textContent, 'injected snapshot failure');
  assert.equal(f.harnessRequests.length, 1, 'no rewrite when the authoritative snapshot refresh fails');
  assert.equal(d.getAttribute('aria-busy'), 'false');
  assert.equal(d.querySelector('.bm-harness-apply').disabled, false);
  assert.match(rowNode(f, 'small').querySelector('.tr-bundle-model').value, /draft-s/);
  assert.equal(rowNode(f, 'medium').querySelector('[data-harness-reset="medium"]').classList.contains('is-default'), true);
  assert.match(rowNode(f, 'large').querySelector('.tr-bundle-model').value, /draft-l/);
  assert.match(rowNode(f, 'xlarge').querySelector('.tr-bundle-model').value, /draft-xl/);
  assert.deepEqual(plain(f.getSnapshot()), snapBefore);
  assert.equal(f.savedResults.length, 0);
  d.querySelector('.bm-harness-apply').click();
  await waitModalClosed(f);
  assert.equal(f.snapshotRequests.length, 2);
  assert.equal(f.harnessRequests.length, 2);
  assert.deepEqual(plain(f.harnessRequests[1]), firstPayload);
  assert.equal(f.saves.length, 0);
  assert.ok(f.savedResults.length >= 1, 'snapshot synchronized on refresh and success');
  assert.equal(f.savedResults.at(-1).result.affected_entries.length, 4);
});

test('Harness Mode successful save with failed refresh closes and reports saved-but-refresh-failed', async () => {
  const snapshot = {entries: [
    tierSnapshotEntry('werk', 'small', undefined, {backend: 'werk', model: 'old-small'}, {}),
    tierSnapshotEntry('werk', 'medium', undefined, {}, {}),
    tierSnapshotEntry('werk', 'large', undefined, {}, {}),
    tierSnapshotEntry('werk', 'xlarge', undefined, {}, {})
  ]};
  const f = await mountEditor({snapshot, graphFailures: [false, true], harnessTiers: body => harnessReply(body)});
  const beforeGraph = f.requestUrls.length;
  f.card.querySelector('[data-id="h:werk"]').click();
  change(rowNode(f, 'small').querySelector('.tr-bundle-model'), 'saved-model');
  modal(f).querySelector('.bm-harness-apply').click();
  await waitModalClosed(f);
  assert.equal(f.harnessRequests.length, 1);
  assert.equal(f.saves.length, 0);
  assert.equal(f.savedResults.length, 1, 'snapshot synchronized even when graph refresh fails');
  assert.equal(f.card.querySelector('.toast').textContent, enTable['js.settings.transfer.refresh_error']);
  assert.match(f.card.querySelector('[data-harness-row="werk"] .bm-harness-model').textContent, /saved-model/, 'matrix renders the synced snapshot even when graph refresh fails');
  assert.equal(f.requestUrls.length, beforeGraph + 1, 'post-save graph reload was attempted and failed');
  const byTier = tier => f.getSnapshot().entries.find(entry => entry.key === 'agents.tier' && entry.selectors.tier === tier);
  assert.equal(byTier('small').layers.find(layer => layer.scope === 'global').selected.model, 'saved-model');
  assert.equal(Object.hasOwn(byTier('medium').layers.find(layer => layer.scope === 'global'), 'selected'), false);
  f.card.querySelector('[data-id="h:werk"]').click();
  assert.match(rowNode(f, 'small').querySelector('.tr-bundle-model').value, /saved-model/);
  modal(f).querySelector('.bm-cancel-btn').click();
});

test('Harness Mode project slots separate nullable selected layers from effective resolution and preserve leaf presence', async () => {
  const projectEntry = (tier, stored, resolved, dflt) => {
    const layers = [{scope: 'global', bucket: 'werk', evaluated: true, status: 'default'}];
    if (stored !== undefined) layers.push({scope: 'project', bucket: 'werk', evaluated: true, status: 'override', selected: stored});
    else layers.push({scope: 'project', bucket: 'werk', evaluated: true, status: 'default'});
    return {
      key: 'agents.tier', selectors: {harness: 'werk', tier}, default: dflt || {}, value: resolved || {},
      source_scope: stored !== undefined ? 'project' : 'inherited', source_bucket: '', conditional: false, layers,
      editable: true, disabled_reason: '', type: 'object'
    };
  };
  const defaultMed = {backend: 'werk', model: 'def-med', effort: 'high', provider: 'openrouter'};
  const snapshot = {entries: [
    projectEntry('small', undefined, {backend: 'werk', model: 'global-small', provider: 'openrouter'}, {}),
    projectEntry('medium', {backend: 'werk', model: 'def-med', effort: 'high', provider: 'openrouter'}, {backend: 'werk', model: 'def-med', effort: 'high', provider: 'openrouter'}, defaultMed),
    projectEntry('large', {backend: 'werk', model: 'partial'}, {backend: 'werk', model: 'partial', effort: 'high', provider: 'openrouter'}, {}),
    projectEntry('xlarge', {backend: 'werk', model: 'empty-prov', effort: 'low', provider: ''}, {backend: 'werk', model: 'empty-prov', effort: 'low', provider: 'openrouter'}, {})
  ]};
  const f = await mountEditor({scope: 'project', snapshot, harnessTiers: body => harnessReply(body)});
  f.card.querySelector('[data-harness-row="werk"]').click();
  const d = modal(f);
  assert.equal(d.dataset.harnessMode, 'werk');
  assert.equal(d.querySelector('.bm-harness-chip-scope').textContent, enTable['js.settings.tier_routing.prec.project']);
  assert.match(rowNode(f, 'small').querySelector('.tr-bundle-model').value, /global-small/);
  assert.equal(rowNode(f, 'medium').querySelector('.bm-harness-reset').disabled, false, 'stored leaf equal to default is still stored and actionable');
  assert.equal(rowNode(f, 'medium').querySelector('.bm-harness-reset').classList.contains('is-default'), false);
  d.querySelector('.bm-harness-apply').click();
  await waitModalClosed(f);
  assert.equal(f.harnessRequests.length, 1);
  assert.equal(f.saves.length, 0);
  assert.deepEqual(plain(f.harnessRequests[0]), {
    scope: 'project', target: 'ws-1', context: {worktree: 'wt-1', session: ''}, harness: 'werk',
    slots: {
      small: {action: 'reset'},
      medium: {action: 'set', backend: 'werk', model: 'def-med', effort: 'high', provider: 'openrouter'},
      large: {action: 'set', backend: 'werk', model: 'partial'},
      xlarge: {action: 'set', backend: 'werk', model: 'empty-prov', effort: 'low', provider: ''}
    }
  });
  const byTier = tier => f.getSnapshot().entries.find(entry => entry.selectors.harness === 'werk' && entry.selectors.tier === tier);
  const projectLayer = tier => byTier(tier).layers.find(layer => layer.scope === 'project');
  assert.equal(Object.hasOwn(projectLayer('small'), 'selected'), false, 'absent project selection stays null');
  assert.deepEqual(plain(projectLayer('medium').selected), {backend: 'werk', model: 'def-med', effort: 'high', provider: 'openrouter'});
  assert.deepEqual(plain(projectLayer('large').selected), {backend: 'werk', model: 'partial'});
  assert.deepEqual(plain(projectLayer('xlarge').selected), {backend: 'werk', model: 'empty-prov', effort: 'low', provider: ''});
  assert.equal(projectLayer('xlarge').selected.provider, '', 'explicit empty provider presence survives');
});

test('Harness Mode without ctx.onSaved synchronizes the matrix and reopened modal from the atomic response', async () => {
  const snapshot = harnessSnapshot('werk', {
    small: {value: {backend: 'werk', model: 'old-small'}},
    medium: {value: {}, default: {model: 'def-med'}},
    large: {value: {}},
    xlarge: {value: {}, default: {model: 'def-xl'}}
  });
  const responseSlots = {
    small: {stored: {backend: 'werk', model: 'new-small'}, resolved: {backend: 'werk', model: 'new-small'}},
    medium: {stored: null, resolved: {backend: 'werk', model: 'def-med'}},
    large: {stored: {backend: 'werk', model: 'new-large', effort: 'high'}, resolved: {backend: 'werk', model: 'new-large', effort: 'high'}},
    xlarge: {stored: null, resolved: {backend: 'werk', model: 'def-xl'}}
  };
  const f = await mountEditor({snapshot, omitOnSaved: true, harnessTiers: body => ({scope: body.scope, target: body.target, context: body.context, harness: body.harness, slots: responseSlots})});
  const snapBefore = plain(f.getSnapshot());
  f.card.querySelector('[data-id="h:werk"]').click();
  change(rowNode(f, 'small').querySelector('.tr-bundle-model'), 'new-small');
  rowNode(f, 'xlarge').querySelector('[data-harness-reset="xlarge"]').click();
  modal(f).querySelector('.bm-harness-apply').click();
  await waitModalClosed(f);
  assert.equal(f.harnessRequests.length, 1);
  assert.equal(f.savedResults.length, 0, 'no ctx.onSaved callback registered');
  assert.deepEqual(plain(f.getSnapshot()), snapBefore, 'fallback synchronization does not mutate the snapshot object');
  const cells = () => Array.from(f.card.querySelectorAll('[data-harness-row="werk"] .bm-harness-model')).map(n => n.textContent);
  await waitUntil(() => cells().join('|') === 'new-small|def-med|new-large|def-xl', 'matrix shows fallback saved slots');
  assert.deepEqual(cells(), ['new-small', 'def-med', 'new-large', 'def-xl']);
  f.card.querySelector('[data-harness-row="werk"]').click();
  assert.match(rowNode(f, 'small').querySelector('.tr-bundle-model').value, /new-small/);
  assert.match(rowNode(f, 'medium').querySelector('.tr-bundle-model').value, /def-med/);
  assert.match(rowNode(f, 'large').querySelector('.tr-bundle-model').value, /new-large/);
  assert.match(rowNode(f, 'xlarge').querySelector('.tr-bundle-model').value, /def-xl/);
  modal(f).querySelector('.bm-cancel-btn').click();
});

test('pending Harness Mode save blocks switching modal selection and settles its own modal', async () => {
  const gate = deferred();
  const snapshot = {entries: [
    ...SIZES.map(size => tierSnapshotEntry('werk', size, undefined, {backend: 'werk', model: 'werk-' + size}, {})),
    ...SIZES.map(size => tierSnapshotEntry('codex', size, undefined, {backend: 'codex', model: 'codex-' + size}, {}))
  ]};
  const f = await mountEditor({snapshot, harnessTiers: (body, {index}) => index === 0 ? gate.promise : harnessReply(body)});
  const beforeGraph = f.requestUrls.length;
  f.card.querySelector('[data-id="h:werk"]').click();
  change(rowNode(f, 'small').querySelector('.tr-bundle-model'), 'werk-draft');
  modal(f).querySelector('.bm-harness-apply').click();
  await waitUntil(() => f.harnessRequests.length === 1, 'werk POST pending');
  const codexRow = f.card.querySelector('[data-harness-row="codex"]');
  assert.ok(codexRow);
  codexRow.click();
  assert.equal(modal(f).dataset.harnessMode, 'werk', 'another harness selection cannot open while pending');
  gate.resolve(harnessReply(f.harnessRequests[0]));
  await waitModalClosed(f);
  assert.equal(f.harnessRequests.length, 1);
  assert.equal(f.savedResults.length, 1, 'successful werk save synchronizes the snapshot');
  assert.equal(f.requestUrls.length, beforeGraph + 1);
  f.card.querySelector('[data-harness-row="codex"]').click();
  const d = modal(f);
  assert.equal(d.dataset.harnessMode, 'codex');
  assert.equal(rowNode(f, 'small').querySelector('.tr-bundle-model').value, 'codex-small', 'newer modal opens with fresh codex data');
  d.querySelector('.bm-cancel-btn').click();
});

test('disposing while a Harness Mode save is pending ignores the late completion', async () => {
  const gate = deferred();
  const snapshot = harnessSnapshot('werk', {
    small: {value: {backend: 'werk', model: 'old-small'}},
    medium: {value: {}},
    large: {value: {}},
    xlarge: {value: {}}
  });
  const f = await mountEditor({snapshot, harnessTiers: () => gate.promise});
  const snapBefore = plain(f.getSnapshot());
  f.card.querySelector('[data-id="h:werk"]').click();
  change(rowNode(f, 'small').querySelector('.tr-bundle-model'), 'late-draft');
  modal(f).querySelector('.bm-harness-apply').click();
  await waitUntil(() => f.harnessRequests.length === 1, 'POST pending');
  f.card.remove();
  f.flushMutations();
  assert.equal(f.card.querySelector('dialog.bm-dialog[open]'), null, 'disposed host closes its modal');
  gate.resolve(harnessReply(f.harnessRequests[0]));
  for (let i = 0; i < 6; i++) await tick();
  assert.equal(f.savedResults.length, 0);
  assert.deepEqual(plain(f.getSnapshot()), snapBefore);
  assert.equal(f.harnessRequests.length, 1);
  assert.equal(f.saves.length, 0);
  assert.equal(f.card.querySelector('.toast').textContent, '', 'disposed host emits no toast');
});

test('disposing during an ambiguous snapshot refresh cancels the retry write', async () => {
  const gate = deferred();
  const snapshot = harnessSnapshot('werk', {
    small: {value: {backend: 'werk', model: 'old-small'}},
    medium: {value: {}},
    large: {value: {}},
    xlarge: {value: {}}
  });
  const f = await mountEditor({
    snapshot,
    harnessTiers: (body, {index}) => index === 0 ? 'throw' : harnessReply(body),
    snapshotHandler: () => gate.promise
  });
  const snapBefore = plain(f.getSnapshot());
  f.card.querySelector('[data-id="h:werk"]').click();
  change(rowNode(f, 'small').querySelector('.tr-bundle-model'), 'ambiguous-draft');
  const d = modal(f);
  d.querySelector('.bm-harness-apply').click();
  await waitUntil(() => {
    const err = d.querySelector('.bm-global-err');
    return f.harnessRequests.length === 1 && err && !err.hidden && err.textContent === 'injected harness-tiers transport failure';
  }, 'transport failure settled');
  assert.equal(f.snapshotRequests.length, 0);
  d.querySelector('.bm-harness-apply').click();
  await waitUntil(() => f.snapshotRequests.length === 1, 'snapshot refresh pending');
  f.card.remove();
  f.flushMutations();
  assert.equal(f.card.querySelector('dialog.bm-dialog[open]'), null);
  gate.resolve({entries: plain(snapBefore.entries)});
  for (let i = 0; i < 6; i++) await tick();
  assert.equal(f.harnessRequests.length, 1, 'no retry POST after dispose');
  assert.equal(f.snapshotRequests.length, 1);
  assert.equal(f.savedResults.length, 0);
  assert.deepEqual(plain(f.getSnapshot()), snapBefore);
  assert.equal(f.saves.length, 0);
});

test('Harness Mode clears stale reset and provider intent on edits and sends mixed reset/edit actions', async () => {
  const snapshot = {entries: [
    tierSnapshotEntry('werk', 'small', {backend: 'werk', model: 'stored-small', effort: 'low', provider: 'openrouter'}, {backend: 'werk', model: 'stored-small', effort: 'low', provider: 'openrouter'}, {}),
    tierSnapshotEntry('werk', 'medium', undefined, {backend: 'werk', model: 'inherited-med', effort: 'high', provider: 'openrouter'}, {backend: 'werk', model: 'def-med', effort: 'high', provider: 'openrouter'}),
    tierSnapshotEntry('werk', 'large', {backend: 'werk', model: 'stored-large', effort: 'low', provider: 'openrouter'}, {backend: 'werk', model: 'stored-large', effort: 'low', provider: 'openrouter'}, {}),
    tierSnapshotEntry('werk', 'xlarge', undefined, {backend: 'werk', model: 'inherited-xl', effort: 'high', provider: 'openrouter'}, {backend: 'werk', model: 'def-xl', effort: 'high', provider: 'openrouter'})
  ]};
  const f = await mountEditor({snapshot, harnessTiers: body => harnessReply(body)});
  f.card.querySelector('[data-id="h:werk"]').click();
  rowNode(f, 'small').querySelector('[data-harness-reset="small"]').click();
  change(rowNode(f, 'small').querySelector('.tr-bundle-model'), 'after-reset');
  const largeProvider = rowNode(f, 'large').querySelector('.tr-bundle-provider');
  largeProvider.value = '';
  largeProvider.dispatchEvent({type: 'change', bubbles: true});
  rowNode(f, 'large').querySelector('[data-harness-reset="large"]').click();
  rowNode(f, 'medium').querySelector('[data-harness-reset="medium"]').click();
  change(rowNode(f, 'xlarge').querySelector('.tr-bundle-model'), 'edited-xl');
  modal(f).querySelector('.bm-harness-apply').click();
  await waitModalClosed(f);
  assert.equal(f.harnessRequests.length, 1);
  const slots = plain(f.harnessRequests[0].slots);
  assert.equal(slots.small.action, 'set', 'editing after Reset removes the stale reset action');
  assert.equal(slots.small.backend, 'werk');
  assert.equal(slots.small.model, 'after-reset');
  assert.equal(Object.hasOwn(slots.small, 'provider'), false);
  assert.deepEqual(slots.medium, {action: 'reset'});
  assert.deepEqual(slots.large, {action: 'reset'}, 'Reset after provider clear sends reset without stale provider intent');
  assert.equal(slots.xlarge.action, 'set');
  assert.equal(slots.xlarge.backend, 'werk');
  assert.equal(slots.xlarge.model, 'edited-xl');
  assert.equal(Object.hasOwn(slots.xlarge, 'provider'), false);
  assert.equal(f.saves.length, 0);
  assert.equal(f.savedResults.length, 1);
});

test('Harness Mode ambiguous retry refreshes untouched stored leaves and keeps that baseline after a 400', async () => {
  const storedSmall = {backend: 'werk', model: 'stored-small', effort: 'low'};
  const storedMedium = {backend: 'werk', model: 'stored-medium', effort: 'high'};
  const storedLarge = {backend: 'werk', model: 'stored-large'};
  const externalSmall = {backend: 'werk', model: 'external-small', effort: 'high'};
  const externalMedium = {backend: 'werk', model: 'external-medium', effort: 'low'};
  const initial = {entries: [
    tierSnapshotEntry('werk', 'small', storedSmall, storedSmall, {}),
    tierSnapshotEntry('werk', 'medium', storedMedium, storedMedium, {}),
    tierSnapshotEntry('werk', 'large', storedLarge, storedLarge, {}),
    tierSnapshotEntry('werk', 'xlarge', undefined, {}, {})
  ]};
  const refreshedEntries = [
    tierSnapshotEntry('werk', 'small', externalSmall, externalSmall, {}),
    tierSnapshotEntry('werk', 'medium', externalMedium, externalMedium, {}),
    tierSnapshotEntry('werk', 'large', storedLarge, storedLarge, {}),
    tierSnapshotEntry('werk', 'xlarge', undefined, {}, {})
  ];
  const f = await mountEditor({
    snapshot: initial,
    snapshotHandler: (_url, {index}) => index === 0 ? {entries: plain(refreshedEntries)} : undefined,
    harnessTiers: (body, {index}) => index === 0 ? 'throw'
      : index === 1 ? {status: 400, ok: false, body: {error: {code: 'invalid_request', message: '400 retry refused'}}}
      : harnessReply(body)
  });
  f.card.querySelector('[data-id="h:werk"]').click();
  change(rowNode(f, 'large').querySelector('.tr-bundle-model'), 'draft-large');
  const d = modal(f);
  d.querySelector('.bm-harness-apply').click();
  await waitUntil(() => {
    const err = d.querySelector('.bm-global-err');
    return f.harnessRequests.length === 1 && err && !err.hidden && err.textContent === 'injected harness-tiers transport failure';
  }, 'transport failure surfaced');
  assert.equal(f.snapshotRequests.length, 0);
  d.querySelector('.bm-harness-apply').click();
  await waitUntil(() => {
    const err = d.querySelector('.bm-global-err');
    return f.snapshotRequests.length === 1 && f.harnessRequests.length === 2 && err && !err.hidden && err.textContent === '400 retry refused';
  }, 'refreshed retry 400 rendered');
  assert.ok(modal(f), 'modal stays open after the 400');
  const refreshedPayload = plain(f.harnessRequests[1]);
  assert.deepEqual(refreshedPayload.slots.small, {action: 'set', backend: 'werk', model: 'external-small', effort: 'high'}, 'untouched slot uses refreshed selected leaf');
  assert.deepEqual(refreshedPayload.slots.medium, {action: 'set', backend: 'werk', model: 'external-medium', effort: 'low'});
  assert.deepEqual(refreshedPayload.slots.large, {action: 'set', backend: 'werk', model: 'draft-large', effort: ''}, 'edited draft survives the authoritative refresh');
  assert.deepEqual(refreshedPayload.slots.xlarge, {action: 'reset'});
  assert.match(rowNode(f, 'small').querySelector('.tr-bundle-model').value, /external-small/);
  assert.match(rowNode(f, 'large').querySelector('.tr-bundle-model').value, /draft-large/);
  assert.ok(rowNode(f, 'small').querySelector('.bm-prov-dot').classList.contains('src-global'));
  d.querySelector('.bm-harness-apply').click();
  await waitModalClosed(f);
  assert.equal(f.snapshotRequests.length, 1, '400 clears ambiguity so the next retry reuses the refreshed baseline');
  assert.equal(f.harnessRequests.length, 3);
  assert.deepEqual(plain(f.harnessRequests[2]), refreshedPayload, 'no stale modal-opening action after 400 and retry');
  assert.equal(f.saves.length, 0);
  assert.ok(f.savedResults.length >= 1);
  assert.equal(f.savedResults.at(-1).written, 'global');
  assert.equal(f.savedResults.at(-1).result.affected_entries.length, 4);
});

for (const [label, firstReply] of [
  ['truncated 2xx JSON', {status: 200, ok: true, rejectJson: true}],
  ['2xx JSON with malformed slots', {status: 200, ok: true, body: {
    scope: 'global', target: '', context: {worktree: '', session: ''}, harness: 'werk',
    slots: {
      small: {stored: null, resolved: {}},
      medium: {stored: null},
      large: {stored: null, resolved: {}},
      xlarge: {stored: null, resolved: {}}
    }
  }}]
]) {
  test('Harness Mode treats ' + label + ' as ambiguous and refreshes before retry', async () => {
    const storedSmall = {backend: 'werk', model: 'stored-small'};
    const snapshot = {entries: [
      tierSnapshotEntry('werk', 'small', storedSmall, storedSmall, {}),
      tierSnapshotEntry('werk', 'medium', undefined, {}, {}),
      tierSnapshotEntry('werk', 'large', undefined, {}, {}),
      tierSnapshotEntry('werk', 'xlarge', undefined, {}, {})
    ]};
    const f = await mountEditor({snapshot, harnessTiers: (body, {index}) => index === 0 ? firstReply : harnessReply(body)});
    f.card.querySelector('[data-id="h:werk"]').click();
    change(rowNode(f, 'large').querySelector('.tr-bundle-model'), 'draft-large');
    const d = modal(f);
    d.querySelector('.bm-harness-apply').click();
    await waitUntil(() => {
      const err = d.querySelector('.bm-global-err');
      return f.harnessRequests.length === 1 && err && !err.hidden && err.textContent === enTable['js.settings.error.config_error'];
    }, 'ambiguous success surfaced');
    assert.equal(f.snapshotRequests.length, 0);
    assert.ok(modal(f));
    assert.match(rowNode(f, 'large').querySelector('.tr-bundle-model').value, /draft-large/);
    assert.equal(f.savedResults.length, 0);
    const firstPayload = plain(f.harnessRequests[0]);
    d.querySelector('.bm-harness-apply').click();
    await waitModalClosed(f);
    assert.equal(f.snapshotRequests.length, 1, 'ambiguous success refreshes the authoritative snapshot before retry');
    assert.equal(f.harnessRequests.length, 2);
    assert.deepEqual(plain(f.harnessRequests[1]), firstPayload);
    assert.equal(f.saves.length, 0);
    assert.ok(f.savedResults.length >= 1);
    assert.equal(f.savedResults.at(-1).result.affected_entries.length, 4);
  });
}

test('Harness Mode reset availability and source follow selected-layer presence, including stored-equal-default overrides', async () => {
  const defSmall = {backend: 'werk', model: 'def-small', effort: 'low', provider: 'openrouter'};
  const defMedium = {backend: 'werk', model: 'def-med', effort: 'high', provider: 'openrouter'};
  const defLarge = {backend: 'werk', model: 'def-large', effort: 'high', provider: 'openrouter'};
  const inheritedXlarge = {backend: 'werk', model: 'inherited-xl', effort: 'low', provider: 'openrouter'};
  const projectLayers = (tier, selected, globalSelected, globalValue) => {
    const layers = [{
      scope: 'global', bucket: 'werk', evaluated: true,
      status: globalSelected === undefined ? 'default' : 'override'
    }];
    if (globalSelected !== undefined) {
      layers[0].selected = globalSelected;
      layers[0].present = true;
      layers[0].value = globalValue;
    }
    const projectLayer = {scope: 'project', bucket: 'werk', evaluated: true, status: selected === undefined ? 'default' : 'override'};
    if (selected !== undefined) projectLayer.selected = selected;
    layers.push(projectLayer);
    return layers;
  };
  const snapshot = {entries: [
    tierSnapshotEntry('werk', 'small', undefined, defSmall, defSmall, {
      scope: 'project', sourceScope: 'global',
      layers: projectLayers('small', undefined, defSmall, defSmall)
    }),
    tierSnapshotEntry('werk', 'medium', defMedium, defMedium, defMedium, {
      scope: 'project', sourceScope: 'project',
      layers: projectLayers('medium', defMedium, undefined, undefined)
    }),
    tierSnapshotEntry('werk', 'large', defLarge, defLarge, defLarge, {
      scope: 'project', sourceScope: 'project',
      layers: projectLayers('large', defLarge, undefined, undefined)
    }),
    tierSnapshotEntry('werk', 'xlarge', undefined, inheritedXlarge, {model: 'def-xl'}, {
      scope: 'project', sourceScope: 'global',
      layers: projectLayers('xlarge', undefined, inheritedXlarge, inheritedXlarge)
    })
  ]};
  const f = await mountEditor({scope: 'project', snapshot, harnessTiers: body => harnessReply(body)});
  f.card.querySelector('[data-harness-row="werk"]').click();
  const sourceOf = size => rowNode(f, size).querySelector('.bm-prov-dot').title;
  assert.equal(sourceOf('small'), 'inherited', 'inherited value matching default is not mislabeled builtin');
  assert.equal(rowNode(f, 'small').querySelector('.bm-harness-reset').disabled, true);
  assert.equal(rowNode(f, 'small').querySelector('.bm-harness-reset').classList.contains('is-default'), true);
  assert.equal(sourceOf('medium'), 'project');
  assert.equal(rowNode(f, 'medium').querySelector('.bm-harness-reset').disabled, false, 'stored override equal to default can reset');
  assert.equal(rowNode(f, 'medium').querySelector('.bm-harness-reset').classList.contains('is-default'), false);
  assert.equal(sourceOf('large'), 'project');
  assert.equal(sourceOf('xlarge'), 'inherited');
  assert.equal(rowNode(f, 'xlarge').querySelector('.bm-harness-reset').disabled, true);
  change(rowNode(f, 'xlarge').querySelector('.tr-bundle-model'), 'edited-xl');
  assert.equal(rowNode(f, 'xlarge').querySelector('.bm-harness-reset').disabled, false, 'editing an inherited slot makes Reset actionable');
  rowNode(f, 'xlarge').querySelector('.bm-harness-reset').click();
  assert.equal(rowNode(f, 'xlarge').querySelector('.bm-harness-reset').disabled, true, 'pending reset disables repeat');
  rowNode(f, 'medium').querySelector('.bm-harness-reset').click();
  assert.equal(rowNode(f, 'medium').querySelector('.bm-harness-reset').disabled, true);
  assert.equal(rowNode(f, 'medium').querySelector('.bm-harness-reset').classList.contains('is-default'), true);
  modal(f).querySelector('.bm-harness-apply').click();
  await waitModalClosed(f);
  assert.equal(f.harnessRequests.length, 1);
  assert.deepEqual(plain(f.harnessRequests[0].slots), {
    small: {action: 'reset'},
    medium: {action: 'reset'},
    large: {action: 'set', backend: 'werk', model: 'def-large', effort: 'high', provider: 'openrouter'},
    xlarge: {action: 'reset'}
  });
  assert.equal(f.saves.length, 0);
  assert.equal(f.savedResults.length, 1);
});

// Realistic InspectTier/buildEntry shape for a Global selection carrying a
// worktree context: entry.value/provenance follow Project precedence while the
// layers keep each scope's own selected leaf and effective global value.
const shadowWerkEntry = (tier, globalLeaf, projectLeaf) => {
  const layers = [
    {scope: 'project', evaluated: true, status: 'evaluated', present: Boolean(projectLeaf)},
    {scope: 'global', evaluated: true, status: 'evaluated', present: Boolean(globalLeaf)},
    {scope: 'builtin', evaluated: true, status: 'evaluated', present: false}
  ];
  if (projectLeaf) {
    layers[0].bucket = 'werk';
    layers[0].selected = projectLeaf;
    layers[0].value = projectLeaf;
  }
  if (globalLeaf) {
    layers[1].bucket = 'werk';
    layers[1].selected = globalLeaf;
    layers[1].value = globalLeaf;
  }
  return {
    key: 'agents.tier', selectors: {harness: 'werk', tier}, default: {},
    value: projectLeaf || globalLeaf || {},
    source_scope: projectLeaf ? 'project' : (globalLeaf ? 'global' : 'builtin'),
    source_bucket: projectLeaf || globalLeaf ? 'werk' : '',
    conditional: false, layers, editable: true, disabled_reason: '', type: 'object'
  };
};
const globalShadowSelection = {scope: 'global', target: '', context: {worktree: 'wt-1', session: ''}};
const globalShadowMount = {scope: 'global', selection: globalShadowSelection, globalContextWorktree: 'wt-1'};
const werkEffortChoices = {harnesses: [{harness: 'werk', efforts: ['low', 'high', 'max'], models: []}]};
const shadowGlobalHandler = initial => {
  const storedBySize = Object.assign({}, initial);
  return body => {
    const slots = {};
    SIZES.forEach(size => {
      const edit = (body.slots && body.slots[size]) || {action: 'reset'};
      if (edit.action === 'reset') {
        delete storedBySize[size];
        slots[size] = {stored: null, resolved: {}};
        return;
      }
      const fields = {};
      ['backend', 'model', 'effort', 'provider'].forEach(key => {
        if (Object.hasOwn(edit, key) && edit[key] !== '') fields[key] = edit[key];
      });
      if (body.harness === 'werk' && !Object.hasOwn(fields, 'provider')) {
        const prev = storedBySize[size];
        if (prev && prev.provider) fields.provider = prev.provider;
      }
      storedBySize[size] = Object.assign({}, fields);
      const resolved = Object.assign({}, fields);
      if (body.harness === 'werk' && !resolved.provider) resolved.provider = 'openrouter';
      slots[size] = {stored: Object.assign({}, fields), resolved};
    });
    return {scope: body.scope, target: body.target, context: body.context, harness: body.harness, slots};
  };
};
const shadowFixtures = () => {
  const G = {backend: 'werk', model: 'global-small', effort: 'low', provider: 'openrouter'};
  const P = {backend: 'werk', model: 'project-small', effort: 'high', provider: 'openai'};
  const M = {backend: 'werk', model: 'global-medium', effort: 'low', provider: 'openrouter'};
  const L = {backend: 'werk', model: 'global-large', effort: 'high', provider: 'openrouter'};
  const XL = {backend: 'werk', model: 'global-xlarge', effort: 'high', provider: 'openrouter'};
  return {
    G, P, M, L, XL,
    entries: [
      shadowWerkEntry('small', G, P),
      shadowWerkEntry('medium', M, null),
      shadowWerkEntry('large', L, null),
      shadowWerkEntry('xlarge', XL, null)
    ],
    stored: {small: G, medium: M, large: L, xlarge: XL}
  };
};
const smallSnapshotEntry = f => f.getSnapshot().entries.find(entry =>
  entry.key === 'agents.tier' && entry.selectors.harness === 'werk' && entry.selectors.tier === 'small');
const layerOf = (entry, scope) => entry.layers.find(layer => layer.scope === scope);

test('Global Harness Mode reads Global layers through a project override and updates another slot without overwriting contextual provenance', async () => {
  const fx = shadowFixtures();
  const f = await mountEditor(Object.assign({}, globalShadowMount, {
    snapshot: {entries: fx.entries},
    choices: werkEffortChoices,
    harnessTiers: shadowGlobalHandler(fx.stored)
  }));
  assert.equal(f.card.querySelector('[data-harness-row="werk"] .bm-harness-model').textContent, 'global-small', 'matrix shows the Global leaf, not the Project override');
  assert.ok(f.card.querySelector('[data-harness-row="werk"] .bm-prov-dot').classList.contains('src-global'));
  f.card.querySelector('[data-id="h:werk"]').click();
  let d = modal(f);
  assert.equal(rowNode(f, 'small').querySelector('.tr-bundle-model').value, 'openrouter global-small', 'Global modal hydrates the Global leaf');
  assert.equal(rowNode(f, 'small').querySelector('.tr-bundle-provider').value, 'openrouter');
  change(rowNode(f, 'large').querySelector('.tr-bundle-model'), 'global-large-edited');
  d.querySelector('.bm-harness-apply').click();
  await waitModalClosed(f);
  assert.equal(f.harnessRequests.length, 1);
  assert.equal(f.snapshotRequests.length, 0, 'no extra snapshot request for a Global edit');
  const smallSent = plain(f.harnessRequests[0].slots.small);
  assert.equal(smallSent.model, 'global-small');
  assert.equal(smallSent.provider, 'openrouter');
  const after = smallSnapshotEntry(f);
  assert.deepEqual(plain(after.value), fx.P, 'contextual effective value remains the Project override');
  assert.equal(after.source_scope, 'project');
  assert.equal(after.source_bucket, 'werk');
  assert.deepEqual(plain(layerOf(after, 'project').selected), fx.P);
  assert.deepEqual(plain(layerOf(after, 'global').selected), fx.G);
  assert.equal(layerOf(after, 'global').present, true);
  const largeAfter = f.getSnapshot().entries.find(entry => entry.selectors.tier === 'large');
  assert.equal(largeAfter.value.model, 'global-large-edited');
  assert.equal(largeAfter.source_scope, 'global');
  const modelsAfter = Array.from(f.card.querySelectorAll('[data-harness-row="werk"] .bm-harness-model')).map(n => n.textContent);
  assert.deepEqual(modelsAfter, ['global-small', 'global-medium', 'global-large-edited', 'global-xlarge']);
  await tick();
  f.card.querySelector('[data-id="h:werk"]').click();
  d = modal(f);
  assert.equal(rowNode(f, 'small').querySelector('.tr-bundle-model').value, 'openrouter global-small');
  assert.equal(rowNode(f, 'large').querySelector('.tr-bundle-model').value, 'openrouter global-large-edited');
  d.querySelector('.bm-cancel-btn').click();
});

test('Global effort-only edit and reset stay on the Global leaf while preserving contextual Project provenance and reloading blank', async () => {
  const fx = shadowFixtures();
  const f = await mountEditor(Object.assign({}, globalShadowMount, {
    snapshot: {entries: fx.entries},
    choices: werkEffortChoices,
    harnessTiers: shadowGlobalHandler(fx.stored)
  }));
  f.card.querySelector('[data-id="h:werk"]').click();
  let d = modal(f);
  assert.equal(rowNode(f, 'small').querySelector('.tr-bundle-model').value, 'openrouter global-small');
  assert.equal(rowNode(f, 'small').querySelector('.tr-bundle-provider').value, 'openrouter');
  assert.ok(rowNode(f, 'small').querySelector('.bm-prov-dot').classList.contains('src-global'));
  const effort = rowNode(f, 'small').querySelector('.tr-bundle-effort');
  effort.value = 'max';
  effort.dispatchEvent({type: 'change', bubbles: true});
  d.querySelector('.bm-harness-apply').click();
  await waitModalClosed(f);
  assert.equal(f.harnessRequests.length, 1);
  assert.equal(f.snapshotRequests.length, 0);
  assert.deepEqual(plain(f.harnessRequests[0].slots.small), {action: 'set', backend: 'werk', model: 'global-small', effort: 'max'});
  assert.equal(Object.hasOwn(f.harnessRequests[0].slots.small, 'provider'), false, 'an untouched provider is not copied from the Project override');
  let entry = smallSnapshotEntry(f);
  assert.deepEqual(plain(entry.value), fx.P);
  assert.equal(entry.source_scope, 'project');
  assert.equal(entry.source_bucket, 'werk');
  assert.deepEqual(plain(layerOf(entry, 'project').selected), fx.P);
  assert.deepEqual(plain(layerOf(entry, 'global').selected), {
    backend: 'werk', model: 'global-small', effort: 'max', provider: 'openrouter'
  });
  f.card.querySelector('[data-id="h:werk"]').click();
  d = modal(f);
  assert.equal(rowNode(f, 'small').querySelector('.tr-bundle-model').value, 'openrouter global-small');
  assert.equal(rowNode(f, 'small').querySelector('.tr-bundle-effort').value, 'max');
  rowNode(f, 'small').querySelector('[data-harness-reset="small"]').click();
  d.querySelector('.bm-harness-apply').click();
  await waitModalClosed(f);
  assert.equal(f.harnessRequests.length, 2);
  assert.deepEqual(plain(f.harnessRequests[1].slots.small), {action: 'reset'});
  entry = smallSnapshotEntry(f);
  assert.deepEqual(plain(entry.value), fx.P, 'reset keeps the contextual Project effective value');
  assert.equal(entry.source_scope, 'project');
  assert.equal(entry.source_bucket, 'werk');
  assert.deepEqual(plain(layerOf(entry, 'project').selected), fx.P);
  assert.equal(Object.hasOwn(layerOf(entry, 'global'), 'selected'), false);
  assert.equal(layerOf(entry, 'global').present, false);
  assert.equal(f.card.querySelector('[data-harness-row="werk"] .bm-harness-model').textContent, '—', 'Global matrix is blank after reset');
  f.card.querySelector('[data-id="h:werk"]').click();
  d = modal(f);
  assert.equal(rowNode(f, 'small').querySelector('.tr-bundle-model').value, '', 'Global modal is blank after reset');
  assert.equal(rowNode(f, 'small').querySelector('.bm-prov-dot').title, 'builtin');
  d.querySelector('.bm-cancel-btn').click();
  const reloaded = {
    entries: [
      shadowWerkEntry('small', null, fx.P),
      shadowWerkEntry('medium', fx.M, null),
      shadowWerkEntry('large', fx.L, null),
      shadowWerkEntry('xlarge', fx.XL, null)
    ]
  };
  const reloadedF = await mountEditor(Object.assign({}, globalShadowMount, {
    snapshot: reloaded,
    choices: werkEffortChoices,
    harnessTiers: shadowGlobalHandler({medium: fx.M, large: fx.L, xlarge: fx.XL})
  }));
  const reloadedEntry = smallSnapshotEntry(reloadedF);
  assert.deepEqual(plain(reloadedEntry.value), fx.P, 'fresh contextual snapshot still carries Project P');
  assert.equal(reloadedEntry.source_scope, 'project');
  assert.equal(reloadedF.card.querySelector('[data-harness-row="werk"] .bm-harness-model').textContent, '—', 'Global matrix stays blank after reload');
  reloadedF.card.querySelector('[data-id="h:werk"]').click();
  const reloadedModal = modal(reloadedF);
  assert.equal(rowNode(reloadedF, 'small').querySelector('.tr-bundle-model').value, '', 'Global modal stays blank after reload');
  assert.equal(rowNode(reloadedF, 'small').querySelector('.bm-prov-dot').title, 'builtin');
  reloadedModal.querySelector('.bm-cancel-btn').click();
});

test('Global ambiguous retry baseline resolves through the Global layer instead of contextual Project P', async () => {
  const fx = shadowFixtures();
  const baseHandler = shadowGlobalHandler(fx.stored);
  const f = await mountEditor(Object.assign({}, globalShadowMount, {
    snapshot: {entries: fx.entries},
    choices: werkEffortChoices,
    harnessTiers: (body, {index}) => index === 0 ? 'throw'
      : index === 1 ? {status: 400, ok: false, body: {error: {code: 'invalid_request', message: '400 retry refused'}}}
      : baseHandler(body)
  }));
  f.card.querySelector('[data-id="h:werk"]').click();
  const d = modal(f);
  change(rowNode(f, 'large').querySelector('.tr-bundle-model'), 'draft-large');
  d.querySelector('.bm-harness-apply').click();
  await waitUntil(() => {
    const err = d.querySelector('.bm-global-err');
    return f.harnessRequests.length === 1 && err && !err.hidden && err.textContent === 'injected harness-tiers transport failure';
  }, 'transport failure surfaced');
  d.querySelector('.bm-harness-apply').click();
  await waitUntil(() => {
    const err = d.querySelector('.bm-global-err');
    return f.snapshotRequests.length === 1 && f.harnessRequests.length === 2 && err && !err.hidden && err.textContent === '400 retry refused';
  }, 'refreshed retry 400 rendered');
  assert.equal(f.snapshotRequests.length, 1);
  assert.equal(rowNode(f, 'small').querySelector('.tr-bundle-model').value, 'openrouter global-small', 'refreshed baseline keeps Global G, not context P');
  assert.equal(rowNode(f, 'small').querySelector('.tr-bundle-provider').value, 'openrouter');
  assert.ok(rowNode(f, 'small').querySelector('.bm-prov-dot').classList.contains('src-global'));
  const snapAfterRefresh = smallSnapshotEntry(f);
  assert.deepEqual(plain(snapAfterRefresh.value), fx.P, 'contextual snapshot still reports Project P');
  assert.equal(snapAfterRefresh.source_scope, 'project');
  const effort = rowNode(f, 'small').querySelector('.tr-bundle-effort');
  effort.value = 'max';
  effort.dispatchEvent({type: 'change', bubbles: true});
  d.querySelector('.bm-harness-apply').click();
  await waitModalClosed(f);
  assert.equal(f.snapshotRequests.length, 1, '400 clears ambiguity so the next retry reuses the refreshed baseline');
  assert.equal(f.harnessRequests.length, 3);
  assert.deepEqual(plain(f.harnessRequests[2].slots.small), {action: 'set', backend: 'werk', model: 'global-small', effort: 'max'}, 'effort edit after retry never copies Project model/provider');
  const finalEntry = smallSnapshotEntry(f);
  assert.deepEqual(plain(finalEntry.value), fx.P);
  assert.equal(finalEntry.source_scope, 'project');
  assert.deepEqual(plain(layerOf(finalEntry, 'global').selected), {
    backend: 'werk', model: 'global-small', effort: 'max', provider: 'openrouter'
  });
});

// Backend InspectTier snapshot for harness codex: an explicit Global
// model_aliases.<tier>.codex leaf overlays a Project legacy agents.tiers.<tier>
// seed, so both layers are present while entry.value/source follow the winner.
const codexDefaultTier = size => ({
  small: {backend: 'codex', model: 'gpt-5.6-luna', effort: 'high'},
  medium: {backend: 'codex', model: 'gpt-6.1-terra', effort: 'high'},
  large: {backend: 'codex', model: 'gpt-6.2-sol', effort: 'high'},
  xlarge: {backend: 'codex', model: 'gpt-6.2-sol', effort: 'xhigh'}
})[size];
const codexShadowEntry = (size, globalLeaf, projectLegacy) => {
  const dflt = codexDefaultTier(size);
  const projectLayer = {
    scope: 'project', bucket: projectLegacy ? 'tiers' : '', evaluated: true,
    status: projectLegacy ? 'override' : 'default', present: Boolean(projectLegacy)
  };
  if (projectLegacy) {
    projectLayer.value = projectLegacy;
    projectLayer.legacy = true;
  }
  return {
    key: 'agents.tier', selectors: {harness: 'codex', tier: size}, default: dflt,
    value: globalLeaf, source_scope: 'global', source_bucket: 'codex',
    conditional: false, editable: true, disabled_reason: '', type: 'object',
    layers: [
      projectLayer,
      {scope: 'global', bucket: 'codex', evaluated: true, status: 'override', present: true, value: globalLeaf, selected: globalLeaf},
      {scope: 'builtin', bucket: 'codex', evaluated: true, status: 'evaluated', present: true, value: dflt}
    ]
  };
};
const codexShadowFixture = () => {
  const G = {backend: 'codex', model: 'global-small-g', effort: 'high'};
  const G2 = {backend: 'codex', model: 'global-small-g2', effort: 'high'};
  const G3 = {backend: 'codex', model: 'global-small-g3', effort: 'high'};
  const P = {backend: 'codex', model: 'project-legacy-p', effort: 'high'};
  const M = {backend: 'codex', model: 'global-medium-m', effort: 'high'};
  const L = {backend: 'codex', model: 'global-large-l', effort: 'high'};
  const XL = {backend: 'codex', model: 'global-xlarge-xl', effort: 'xhigh'};
  return {
    G, G2, G3, P, M, L, XL,
    entries: [
      codexShadowEntry('small', G, P),
      codexShadowEntry('medium', M, null),
      codexShadowEntry('large', L, null),
      codexShadowEntry('xlarge', XL, null)
    ],
    stored: {small: G, medium: M, large: L, xlarge: XL}
  };
};
// Global writes resolve against the Global layer alone (backend
// WriteHarnessTiers reads inheritedCfg only for project writes), so a reset
// resolves the builtin default while the contextual snapshot still inherits
// the Project legacy seed.
const codexGlobalHandler = initial => {
  const storedBySize = Object.assign({}, initial);
  return body => {
    assert.equal(body.scope, 'global');
    assert.equal(body.harness, 'codex');
    const slots = {};
    SIZES.forEach(size => {
      const edit = (body.slots && body.slots[size]) || {action: 'reset'};
      if (edit.action === 'reset') {
        delete storedBySize[size];
        slots[size] = {stored: null, resolved: Object.assign({}, codexDefaultTier(size))};
        return;
      }
      const fields = {};
      ['backend', 'model', 'effort', 'provider'].forEach(key => {
        if (Object.hasOwn(edit, key)) fields[key] = edit[key];
      });
      storedBySize[size] = Object.assign({}, fields);
      slots[size] = {stored: Object.assign({}, fields), resolved: Object.assign({}, fields)};
    });
    return {scope: body.scope, target: body.target, context: body.context, harness: body.harness, slots};
  };
};

test('Global explicit codex leaf overlays a Project legacy tier across edit, reset, and explicit restore', async () => {
  const fx = codexShadowFixture();
  const f = await mountEditor(Object.assign({}, globalShadowMount, {
    snapshot: {entries: fx.entries},
    harnessTiers: codexGlobalHandler(fx.stored)
  }));
  const codexRow = () => f.card.querySelector('[data-harness-row="codex"]');
  const cells = () => Array.from(codexRow().querySelectorAll('.bm-harness-cell'));
  const matrixModel = size => cells()[SIZES.indexOf(size)].querySelector('.bm-harness-model').textContent;
  const matrixSource = size => {
    const dot = cells()[SIZES.indexOf(size)].querySelector('.bm-prov-dot');
    return dot ? dot.title : '';
  };
  const codexEntry = size => f.getSnapshot().entries.find(item =>
    item && item.key === 'agents.tier' && item.selectors &&
    item.selectors.harness === 'codex' && item.selectors.tier === size);
  const waitSettled = async (requestCount, what) => waitUntil(() =>
    !f.card.querySelector('dialog.bm-dialog[open]') &&
    f.harnessRequests.length === requestCount && f.savedResults.length === requestCount, what);

  let entry = codexEntry('small');
  assert.equal(matrixModel('small'), 'global-small-g');
  assert.equal(matrixSource('small'), 'global');
  assert.deepEqual(plain(entry.value), fx.G);
  assert.equal(entry.source_scope, 'global');
  assert.equal(entry.source_bucket, 'codex');
  assert.equal(layerOf(entry, 'project').legacy, true, 'Project legacy layer is present');
  assert.equal(layerOf(entry, 'project').bucket, 'tiers');
  assert.equal(Object.hasOwn(layerOf(entry, 'project'), 'selected'), false, 'Project has no own codex leaf');
  assert.deepEqual(plain(layerOf(entry, 'project').value), fx.P);
  assert.deepEqual(plain(layerOf(entry, 'global').selected), fx.G);

  codexRow().click();
  let d = modal(f);
  assert.equal(d.dataset.harnessMode, 'codex');
  assert.equal(rowNode(f, 'small').querySelector('.tr-bundle-model').value, 'global-small-g');
  assert.ok(rowNode(f, 'small').querySelector('.bm-prov-dot').classList.contains('src-global'));

  change(rowNode(f, 'small').querySelector('.tr-bundle-model'), 'global-small-g2');
  d.querySelector('.bm-harness-apply').click();
  await waitSettled(1, 'Global edit to G2 settles');
  assert.equal(f.snapshotRequests.length, 0, 'Global edit does not issue a snapshot request');
  assert.equal(f.saves.length, 0, 'Global edit stays atomic');
  assert.deepEqual(plain(f.harnessRequests[0].slots.small), {action: 'set', backend: 'codex', model: 'global-small-g2', effort: 'high'});
  assert.equal(JSON.stringify(f.harnessRequests[0]).includes('project-legacy-p'), false, 'Global action never copies the Project legacy leaf');
  entry = codexEntry('small');
  assert.deepEqual(plain(entry.value), fx.G2, 'contextual snapshot publishes the saved explicit Global leaf');
  assert.equal(entry.source_scope, 'global');
  assert.equal(entry.source_bucket, 'codex');
  assert.equal(entry.source_inherited, false);
  assert.deepEqual(plain(layerOf(entry, 'project').value), fx.P, 'Project legacy layer remains on the shared entry');
  assert.equal(layerOf(entry, 'project').legacy, true);
  assert.equal(layerOf(entry, 'project').bucket, 'tiers');
  assert.deepEqual(plain(layerOf(entry, 'global').selected), fx.G2);
  assert.deepEqual(plain(layerOf(entry, 'global').value), fx.G2);
  assert.equal(layerOf(entry, 'global').present, true);
  assert.equal(Object.hasOwn(layerOf(entry, 'global'), 'legacy'), false);
  assert.equal(matrixModel('small'), 'global-small-g2', 'Global matrix shows G2');
  assert.equal(matrixSource('small'), 'global');
  codexRow().click();
  d = modal(f);
  assert.equal(rowNode(f, 'small').querySelector('.tr-bundle-model').value, 'global-small-g2', 'Global modal reopens on G2');
  assert.equal(rowNode(f, 'small').querySelector('.bm-prov-dot').title, 'global');

  rowNode(f, 'small').querySelector('[data-harness-reset="small"]').click();
  d.querySelector('.bm-harness-apply').click();
  await waitSettled(2, 'Global reset settles');
  assert.deepEqual(plain(f.harnessRequests[1].slots.small), {action: 'reset'});
  assert.equal(JSON.stringify(f.harnessRequests[1]).includes('project-legacy-p'), false, 'Global reset never copies the Project legacy leaf');
  entry = codexEntry('small');
  assert.deepEqual(plain(entry.value), fx.P, 'contextual snapshot exposes Project legacy after Global reset');
  assert.equal(entry.source_scope, 'project');
  assert.equal(entry.source_bucket, 'codex', 'seeded legacy source bucket stays codex, not tiers');
  assert.equal(entry.source_inherited, false);
  assert.equal(layerOf(entry, 'project').legacy, true);
  assert.equal(layerOf(entry, 'project').bucket, 'tiers');
  assert.deepEqual(plain(layerOf(entry, 'project').value), fx.P);
  assert.equal(Object.hasOwn(layerOf(entry, 'global'), 'selected'), false);
  assert.equal(Object.hasOwn(layerOf(entry, 'global'), 'value'), false);
  assert.equal(layerOf(entry, 'global').present, false);
  assert.equal(Object.hasOwn(layerOf(entry, 'global'), 'legacy'), false);
  assert.equal(matrixModel('small'), 'gpt-5.6-luna', 'Global matrix falls back to builtin default, not Project P');
  assert.equal(matrixSource('small'), 'builtin');
  codexRow().click();
  d = modal(f);
  assert.equal(rowNode(f, 'small').querySelector('.tr-bundle-model').value, 'gpt-5.6-luna', 'Global modal hydrates builtin fallback, not Project P');
  assert.equal(rowNode(f, 'small').querySelector('.bm-prov-dot').title, 'builtin');
  assert.equal(rowNode(f, 'small').querySelector('.bm-harness-reset').disabled, true, 'Global reset baseline has no stored leaf');

  change(rowNode(f, 'small').querySelector('.tr-bundle-model'), 'global-small-g3');
  d.querySelector('.bm-harness-apply').click();
  await waitSettled(3, 'restoring an explicit Global leaf settles');
  assert.deepEqual(plain(f.harnessRequests[2].slots.small), {action: 'set', backend: 'codex', model: 'global-small-g3', effort: 'high'});
  assert.equal(JSON.stringify(f.harnessRequests[2]).includes('project-legacy-p'), false, 'restored Global action never copies Project legacy P');
  entry = codexEntry('small');
  assert.deepEqual(plain(entry.value), fx.G3, 'restored explicit Global leaf wins contextual resolution again');
  assert.equal(entry.source_scope, 'global');
  assert.equal(entry.source_bucket, 'codex');
  assert.equal(layerOf(entry, 'project').legacy, true);
  assert.deepEqual(plain(layerOf(entry, 'project').value), fx.P);
  assert.deepEqual(plain(layerOf(entry, 'global').selected), fx.G3);
  assert.equal(layerOf(entry, 'global').present, true);
  assert.equal(matrixModel('small'), 'global-small-g3');
  assert.equal(matrixSource('small'), 'global');
  codexRow().click();
  d = modal(f);
  assert.equal(rowNode(f, 'small').querySelector('.tr-bundle-model').value, 'global-small-g3', 'Global modal reopens on restored leaf');
  assert.ok(rowNode(f, 'small').querySelector('.bm-prov-dot').classList.contains('src-global'));
  d.querySelector('.bm-cancel-btn').click();
});

test('Tier Routing mode filter chips default to effective workspace mode, filter non-destructively, preserve hidden drafts, and clear hidden selection', async () => {
  const WsWorkflowModeUI = require('../../../frontend/src/workflow-mode-ui.ts');
  const tagModes = view => {
    for (const node of view.nodes) {
      if (node.kind !== 'role') continue;
      if (node.name === 'worker-supervisor-triage') node.modes = ['vanilla', 'wsflow'];
      else if (node.name === 'worker-supervisor-alert') node.modes = [];
      else if (node.name === 'ticket-impl') node.modes = ['wsflow'];
      else delete node.modes;
    }
  };
  const baseMount = await mountEditor({
    storedGlobal: {
      nodes: {
        'custom-grp': {},
        'ticket-impl': { '*': 'codex.*' },
        'worker-supervisor-triage': { '*': 'claude.*' }
      },
      bundles: { fast: { harness: 'codex', model: 'luna' } }
    },
    adjustView: tagModes
  });
  baseMount.card.remove();
  baseMount.flushMutations();

  const { win, doc, previews, saves } = baseMount;
  win.WsWorkflowModeUI = WsWorkflowModeUI;
  const plainFolderSnap = {
    global_workflow_mode: { configured_mode: 'wsflow' },
    workspace_workflow_mode: {
      configured_mode: 'wsflow',
      effective_mode: 'vanilla',
      fallback_reason: 'non_git_workspace'
    }
  };
  const globalSnap = {
    global_workflow_mode: { configured_mode: 'wsflow' }
  };
  const card = win.WsSettingsTierRouting.render({
    entry: { key: 'agent.tier_routing' },
    editable: true,
    scope: 'global',
    selection: { scope: 'global', context: {} },
    snapshot: () => globalSnap,
    workflowSnapshot: () => plainFolderSnap,
    label: 'Tier routing',
    description: 'desc'
  });
  doc.body.append(card);
  await tick();
  await tick();

  // Default filter follows workflowSnapshot effective mode (vanilla fallback).
  const chip = mode => card.querySelector('[data-tier-mode-filter="' + mode + '"]');
  const countOf = mode => Number(card.querySelector('[data-tier-mode-count="' + mode + '"]').textContent);
  assert.equal(chip('vanilla').getAttribute('aria-pressed'), 'true');
  assert.equal(chip('wsflow').getAttribute('aria-pressed'), 'false');
  assert.equal(chip('all').getAttribute('aria-pressed'), 'false');
  assert.equal(countOf('vanilla'), 1, 'only roles tagged vanilla count under vanilla');
  assert.ok(countOf('wsflow') >= 3, 'missing/empty modes default to wsflow');
  assert.equal(countOf('all'), countOf('wsflow'), 'all reflects total role count');

  // Vanilla hides wsflow-only & missing/empty-mode roles, keeps vanilla roles, custom groups, and bundles.
  assert.ok(card.querySelector('[data-node="worker-supervisor-triage"]'), 'vanilla-tagged role is visible');
  assert.equal(card.querySelector('[data-node="ticket-impl"]'), null, 'wsflow-only role is hidden in vanilla');
  assert.equal(card.querySelector('[data-node="worker-supervisor-alert"]'), null, 'empty modes defaults to wsflow');
  assert.ok(card.querySelector('[data-node="custom-grp"]'), 'custom user group stays visible in vanilla');
  assert.ok(card.querySelector('[data-id="b:fast"]'), 'bundle stays visible in vanilla');

  // No dangling wires reference hidden nodes.
  const wiresInVanilla = Array.from(card.querySelectorAll('.wires path.wire'));
  assert.ok(wiresInVanilla.length > 0, 'visible wires render');
  assert.ok(wiresInVanilla.every(w => w.dataset.source !== 'n:ticket-impl' && w.dataset.target !== 'n:ticket-impl'));

  // Editing a visible node under vanilla preserves hidden role overrides in draft preview & save.
  selectNode(card, 'custom-grp');
  const primary = card.querySelector('[data-tier-inspector] .prow select');
  primary.value = 'harness:agy';
  primary.dispatchEvent({ type: 'change', bubbles: true });
  await tick();
  await tick();
  const previewVal = JSON.parse(JSON.stringify(previews.at(-1).value));
  assert.equal(previewVal.nodes['ticket-impl']['*'], 'codex.*', 'hidden wsflow override preserved in preview draft');
  assert.equal(previewVal.nodes['custom-grp']['*'], 'agy.*', 'visible custom group edit applied');
  assert.equal(previewVal.bundles.fast.model, 'luna', 'bundle preserved in draft');

  // Switch to wsflow, select a wsflow-only role, then switch back to vanilla -> inspector closes cleanly.
  chip('wsflow').click();
  await tick();
  assert.equal(chip('wsflow').getAttribute('aria-pressed'), 'true');
  assert.ok(card.querySelector('[data-node="ticket-impl"]'), 'wsflow role appears under wsflow filter');
  assert.ok(card.querySelector('[data-node="worker-supervisor-alert"]'), 'empty modes role appears under wsflow');
  selectNode(card, 'ticket-impl');
  assert.ok(card.querySelector('[data-tier-inspector]'), 'inspector opens for selected wsflow role');

  chip('vanilla').click();
  await tick();
  assert.equal(chip('vanilla').getAttribute('aria-pressed'), 'true');
  assert.equal(card.querySelector('[data-node="ticket-impl"]'), null, 'hidden role removed from graph');
  assert.equal(card.querySelector('[data-tier-inspector]'), null, 'hidden selection closes inspector with no stale UI');

  // Save under vanilla preserves both the hidden override and visible edit.
  const saveCountBefore = saves.length;
  card.querySelector('.dock .tr-save').click();
  await tick();
  await tick();
  assert.equal(saves.length, saveCountBefore + 1);
  const savedVal = JSON.parse(JSON.stringify(saves.at(-1).value));
  assert.equal(savedVal.nodes['ticket-impl']['*'], 'codex.*', 'hidden wsflow override preserved on save');
  assert.equal(savedVal.nodes['custom-grp']['*'], 'agy.*', 'visible edit saved');
  card.remove();
});

test('tier-matrix forwards ctx.getEffectiveWorkflowSnapshot to workflowSnapshot while keeping ordinary snapshot', () => {
  const plainSnap = { workspace_workflow_mode: { configured_mode: 'wsflow', effective_mode: 'vanilla' } };
  const rawSnap = { entries: [{ key: 'agents.tier' }], global_workflow_mode: { configured_mode: 'wsflow' } };
  const sandbox = { window: { WsSettingsTierRouting: { render: opts => opts } } };
  vm.createContext(sandbox);
  vm.runInContext(fs.readFileSync(path.join(assetsDir, 'dashboard-settings-rows-controls.js'), 'utf8'), sandbox);
  vm.runInContext(fs.readFileSync(path.join(assetsDir, 'dashboard-settings-rows.js'), 'utf8'), sandbox);
  vm.runInContext(fs.readFileSync(path.join(assetsDir, 'dashboard-settings-tier-matrix.js'), 'utf8'), sandbox);
  const matrix = sandbox.window.WsSettingsTierMatrix.create({
    el: () => ({}),
    button: () => ({}),
    append: () => ({}),
    buckets: new Map(),
    tr: k => k,
    getScope: () => 'global',
    getSelection: () => ({ scope: 'global', context: {} }),
    getSnapshot: () => rawSnap,
    getEffectiveWorkflowSnapshot: () => plainSnap,
    enabledWhenMet: () => true,
    scopeHref: () => '',
    navigate: () => {},
    rows: { reasonLabel: () => '', entryID: e => e.key }
  });
  const opts = matrix.tierRoutingRow({ key: 'agent.tier_routing', editable: true }, { label: 'l', description: 'd' });
  assert.equal(opts.snapshot(), rawSnap, 'ordinary snapshot stays untouched for harness tier entries');
  assert.equal(opts.workflowSnapshot(), plainSnap, 'workflowSnapshot uses getEffectiveWorkflowSnapshot');
});

test('dashboard-onboarding-routing passes effective/project snapshot to Tier Routing and uses only real vanilla playbooks', async () => {
  const { doc } = await mountEditor();
  const captured = [];
  const win = {
    document: doc,
    wsT: k => enTable[k] || k,
    WsSettingsTierRouting: {
      render(opts) {
        captured.push(opts);
        const stub = doc.createElement('div');
        stub.className = 'tr-stub';
        return stub;
      }
    }
  };
  const sandbox = { window: win, document: doc };
  vm.createContext(sandbox);
  vm.runInContext(fs.readFileSync(path.join(assetsDir, 'dashboard-onboarding-routing.js'), 'utf8'), sandbox);

  const projectSnap = { path: '/tmp/ws', workspace_workflow_mode: { effective_mode: 'vanilla' } };
  const globalSnap = { path: '/tmp/global', global_workflow_mode: { configured_mode: 'wsflow' } };
  const host = doc.createElement('div');
  const makeEl = (tag, cls, text) => {
    const n = doc.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined) n.textContent = text;
    return n;
  };
  const makeBtn = (cls, text, fn) => {
    const b = makeEl('button', cls, text);
    if (fn) b.addEventListener('click', fn);
    return b;
  };
  const ctx = {
    state: {
      snapshot: globalSnap,
      projectSnapshot: projectSnap,
      workspaces: [],
      selectedWorkspace: '',
      tierRoutingScope: 'global'
    },
    t: k => enTable[k] || k,
    el: makeEl,
    button: makeBtn,
    entry: () => null,
    isNonSWCopy: () => true,
    effectiveSnapshot: () => projectSnap,
    selectedWorkspaceInfo: () => ({ id: '', name: '', worktree: '' }),
    hasAnyWorkspaces: () => false,
    renderProjectWorkspacePicker: () => doc.createElement('div'),
    openChapter: () => {},
    reloadSnapshot: () => Promise.resolve()
  };
  const handle = win.WsOnboarding['tier-routing'].mount(ctx, host);
  await tick();

  assert.equal(captured.length, 1, 'Hub Ch.4 mounts shared Tier Routing editor');
  assert.equal(typeof captured[0].snapshot, 'function');
  assert.equal(captured[0].snapshot(), projectSnap, 'Hub passes effective/project snapshot to shared editor');

  // Verify every non-SW scenario references a real vanilla playbook (no invented names).
  const pills = Array.from(host.querySelectorAll('[data-wob-scenario]'));
  const observedReqs = [];
  for (let i = 0; i < pills.length; i++) {
    pills[i].click();
    const reqNode = host.querySelector('.wob-rt-code');
    if (reqNode) observedReqs.push(reqNode.textContent);
  }
  const realVanillaPlaybooks = new Set([
    'playbook-explore:small',
    'file-editor:small',
    'prose-writer:medium',
    'whiteboard-executor:medium',
    'ops-runner:small'
  ]);
  assert.equal(pills.length, 5);
  assert.equal(observedReqs.length, 5);
  for (const req of observedReqs) {
    assert.ok(realVanillaPlaybooks.has(req), 'unexpected non-SW playbook request: ' + req);
  }
  handle.dispose();
});

test('dashboard-onboarding-tiers switches large and xlarge tier descriptions for Vanilla non-SW mode', async () => {
  const { doc } = await mountEditor();
  const win = { document: doc, wsT: k => enTable[k] || k };
  const sandbox = { window: win, document: doc };
  vm.createContext(sandbox);
  vm.runInContext(fs.readFileSync(path.join(assetsDir, 'dashboard-onboarding-tiers.js'), 'utf8'), sandbox);

  const makeEntry = tier => ({
    key: 'agents.tier',
    selectors: { harness: 'claude', tier },
    value: { backend: 'claude', model: 'm-' + tier, effort: 'high' },
    default: { backend: 'claude', model: 'm-' + tier, effort: 'high' },
    editable: true,
    layers: []
  });
  const snap = { entries: ['small', 'medium', 'large', 'xlarge'].map(makeEntry) };
  const makeEl = (tag, cls, text) => {
    const n = doc.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined) n.textContent = text;
    return n;
  };
  const makeBtn = (cls, text, fn) => {
    const b = makeEl('button', cls, text);
    if (fn) b.addEventListener('click', fn);
    return b;
  };
  const renderWith = nonSW => {
    const host = doc.createElement('div');
    const handle = win.WsOnboarding.tiers.mount({
      state: {
        snapshot: snap,
        projectSnapshot: null,
        choices: { harnesses: [{ id: 'claude', installed: true, models: [] }] },
        harnesses: [{ id: 'claude', installed: true }]
      },
      t: k => enTable[k] || k,
      el: makeEl,
      button: makeBtn,
      isNonSWCopy: () => nonSW,
      onSeen: () => () => {}
    }, host, { harnessId: 'claude' });
    const out = {
      large: host.querySelector('[data-onboarding-tier-row="large"] .wob-ht-desc').textContent,
      xlarge: host.querySelector('[data-onboarding-tier-row="xlarge"] .wob-ht-desc').textContent,
      small: host.querySelector('[data-onboarding-tier-row="small"] .wob-ht-desc').textContent
    };
    handle.dispose();
    return out;
  };

  const sw = renderWith(false);
  const nonSw = renderWith(true);
  assert.equal(sw.large, enTable['js.onboarding.tiers.large.desc']);
  assert.equal(sw.xlarge, enTable['js.onboarding.tiers.xlarge.desc']);
  assert.equal(nonSw.large, enTable['js.onboarding.tiers.non_sw.large.desc']);
  assert.equal(nonSw.xlarge, enTable['js.onboarding.tiers.non_sw.xlarge.desc']);
  assert.equal(nonSw.small, sw.small, 'small tier description stays shared');
  assert.notEqual(nonSw.large, sw.large);
  assert.notEqual(nonSw.xlarge, sw.xlarge);
});
