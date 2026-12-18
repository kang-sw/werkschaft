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


test('project scope reads Global concrete models, explains why it cannot author them and can leave them', async () => {
  const pin = 'ws-pin-aaaaaaaa', opened = [];
  const f = await mountEditor({
    scope: 'project',
    canOpenScope: s => s === 'global',
    openScope: s => { opened.push(s); return true; },
    storedGlobal: {bundles: {[pin]: {harness: 'claude', model: 'opus', effort: 'high'}}},
    storedProject: {nodes: {review: {'*': pin, small: pin, large: pin}, explore: {'*': 'codex.*'}}}
  });
  const control = key => f.card.querySelector('[data-tier-inspector] [data-insp-ctl="' + key + '"]');
  const stored = () => JSON.parse(JSON.stringify(f.state.scopes.project.cur));
  selectNode(f.card, 'review');
  const values = f.card.querySelectorAll('[data-tier-inspector] .tr-cx-value');
  assert.deepEqual(values.map(v => v.textContent), ['claude · opus · high', 'claude · opus · high', 'claude · opus · high']);
  assert.equal(f.card.querySelector('[data-tier-inspector] .tr-bundle-model'), null, 'no concrete inputs');
  assert.doesNotMatch(f.card.querySelector('[data-tier-inspector]').textContent, /ws-pin-/);
  const hint = f.card.querySelector('.tr-cx-scope');
  assert.ok(hint.textContent.startsWith(enTable['js.settings.tier_routing.insp.concrete.global_only']));
  for (const key of ['*:mode-concrete', 'small:mode-concrete']) {
    assert.equal(control(key).disabled, true);
    assert.equal(control(key).getAttribute('aria-describedby'), hint.id);
  }
  assert.equal(f.previews.length, 0);
  control('scope:global').click();
  assert.deepEqual(opened, ['global']);

  control('small:mode-follow').click();
  await tick();
  assert.equal(stored().nodes.review.small, undefined);
  control('large:mode-tier').click();
  await tick();
  control('*:mode-tier').click();
  await tick();
  assert.deepEqual(stored(), {nodes: {explore: {'*': 'codex.*'}}}, 'leaving clears pointers and writes no bundle');
  const target = control('*:target');
  target.value = 'harness:codex';
  target.dispatchEvent({type: 'change', bubbles: true});
  await tick();
  assert.deepEqual(stored(), {nodes: {review: {'*': 'codex.*'}, explore: {'*': 'codex.*'}}});
  assert.deepEqual(f.previews.map(p => p.scope), f.previews.map(() => 'project'));

  const plain = await mountEditor({scope: 'project', storedProject: {nodes: {review: {'*': 'codex.*'}}}});
  selectNode(plain.card, 'review');
  assert.ok(plain.card.querySelector('.tr-cx-scope'), 'the reason shows without a pin');
  assert.equal(plain.card.querySelector('.tr-open-scope'), null, 'no link without a Global page');
});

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
