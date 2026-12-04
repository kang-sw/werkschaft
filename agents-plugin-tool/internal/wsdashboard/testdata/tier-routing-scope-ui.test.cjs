'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const { mountEditor, selectNode, tick } = require('./tier-routing-ui-harness.cjs');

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
    assert.equal(res.card.querySelector('.scope-bar').hidden, true);
    assert.equal(res.card.querySelector('.tool-bar').hidden, true);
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
