// Pure-model checks for the Tier Routing editor: drop validity, cycle and hop
// refusal, pointer storage, default normalization, and the staged diff count.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const reachSource = fs.readFileSync(path.join(__dirname, '..', 'assets', 'dashboard-settings-tiers-model-reach.js'), 'utf8');
const source = fs.readFileSync(path.join(__dirname, '..', 'assets', 'dashboard-settings-tiers-model.js'), 'utf8');
const sandbox = {};
sandbox.window = { wsT: (key, ...args) => key + (args.length ? ':' + args.join('|') : '') };
vm.createContext(sandbox);
vm.runInContext(reachSource, sandbox, { filename: 'dashboard-settings-tiers-model-reach.js' });
vm.runInContext(source, sandbox, { filename: 'dashboard-settings-tiers-model.js' });
const M = sandbox.window.WsTierModel;
// Objects made inside the vm context differ in prototype from this realm's.
const plain = value => JSON.parse(JSON.stringify(value));

function node(name, edges, extra) {
  return Object.assign({ name, kind: 'user', edges, inbound: [], depth: 0, defaults: {}, overrides: {} }, extra || {});
}
function edge(to, kind, selector) { return { to, kind: kind || 'node', selector: selector || '*' }; }

// a -> b -> c, plus a built-in "review" whose packaged default routes to a harness.
function view() {
  const v = {
    max_hops: 8,
    nodes: [
      node('a', [edge('b')], { depth: 2 }),
      node('b', [edge('c')], { inbound: ['a'], depth: 1 }),
      node('c', [edge('claude', 'harness')], { inbound: ['b'] }),
      node('review', [edge('codex', 'harness')], { kind: 'builtin', defaults: { '*': 'codex.*' } })
    ]
  };
  return v;
}

test('pointers round-trip through decode and encode', () => {
  for (const p of ['impl:*', 'impl:small', 'claude.large', 'claude.*', 'deep-design']) {
    assert.equal(M.encode(M.decode(p)), p);
  }
  assert.equal(M.decode('').kind, 'none');
  assert.equal(M.decode('deep-design').kind, 'bundle');
});

test('node drops refuse a self pointer, a cycle, and a chain beyond the hop limit', () => {
  const v = view();
  assert.equal(M.evalDrop(v, { type: 'node', name: 'a' }, 'node:a', 'claude').ok, false);
  const cycle = M.evalDrop(v, { type: 'node', name: 'c' }, 'node:a', 'claude');
  assert.equal(cycle.ok, false);
  assert.match(cycle.reason, /drop\.cycle/);
  assert.equal(M.evalDrop(v, { type: 'node', name: 'c' }, 'harness:codex:*', 'claude').ok, true);
  assert.equal(M.evalDrop(v, { type: 'node', name: 'c' }, 'bundle:deep', 'claude').ptr, 'deep');
  v.max_hops = 2;
  const deep = M.evalDrop(v, { type: 'node', name: 'review' }, 'node:a', 'claude');
  assert.equal(deep.ok, false);
  assert.match(deep.reason, /drop\.depth/);
});

test('size drops store a pinned pointer and star drops store the harness wildcard', () => {
  const v = view();
  assert.equal(M.evalDrop(v, { type: 'node', name: 'c' }, 'harness:agy:medium', 'claude').ptr, 'agy.medium');
  assert.equal(M.evalDrop(v, { type: 'node', name: 'c' }, 'harness:agy:*', 'claude').ptr, 'agy.*');
});

test('a bare size may point at a harness or bundle but never at a node', () => {
  const v = view();
  assert.equal(M.evalDrop(v, { type: 'bare', name: 'small' }, 'node:a', 'claude').ok, false);
  assert.equal(M.evalDrop(v, { type: 'bare', name: 'small' }, 'harness:codex:*', 'claude').ok, true);
});

test('dropping a built-in on caller explicitly overrides its packaged default and size-exception drops always store @caller.*', () => {
  const v = view();
  const refused = M.evalDrop(v, { type: 'node', name: 'review' }, 'caller');
  assert.equal(refused.ok, true);
  assert.equal(refused.ptr, '@caller.*');
  assert.equal(M.evalDrop(v, { type: 'node', name: 'c' }, 'caller').ptr, '');
  assert.equal(M.evalDrop(v, { type: 'node', name: 'c' }, 'caller').ok, true);
  assert.equal(M.evalDrop(v, { type: 'node', name: 'c', selector: 'large' }, 'caller').ptr, '@caller.*');
  assert.equal(M.evalDrop(v, { type: 'node', name: 'review', selector: 'small' }, 'caller').ptr, '@caller.*');
  assert.equal(M.evalDrop(v, { type: 'bare', name: 'small' }, 'caller').ptr, '');
});

test('setPtr never stores an empty pointer', () => {
  const routing = { nodes: { c: { '*': 'claude.*', small: 'codex.small' } } };
  M.setPtr(routing, 'c', 'small', '');
  assert.deepEqual(plain(routing.nodes.c), { '*': 'claude.*' });
  M.setPtr(routing, 'new', '*', 'agy.*');
  assert.deepEqual(plain(routing.nodes.new), { '*': 'agy.*' });
  M.setPtr(routing, 'new', '*', '');
  assert.deepEqual(plain(routing.nodes.new), {});
});

test('normalize drops pointers equal to the packaged default and empties to no value', () => {
  const v = view();
  const routing = { nodes: { review: { '*': 'codex.*' }, c: { '*': 'agy.*' } } };
  M.normalize(v, routing);
  assert.deepEqual(plain(routing), { nodes: { c: { '*': 'agy.*' } } });
  const none = { nodes: { review: { '*': 'codex.*' } }, bundles: {}, bare: {} };
  M.normalize(v, none);
  assert.equal(M.norm(none), null);
});

test('diffCount counts changed pointers, bundles, bare entries, and a cleared value', () => {
  const a = { nodes: { x: { '*': 'claude.*' } }, bare: { small: 'codex.small' } };
  assert.equal(M.diffCount(a, M.clone(a)), 0);
  const b = M.clone(a);
  b.nodes.x['*'] = 'agy.*';
  b.bundles = { deep: { harness: 'claude', model: 'opus' } };
  delete b.bare.small;
  assert.equal(M.diffCount(a, b), 3);
  assert.equal(M.diffCount(a, null), 2);
  assert.equal(M.diffCount(null, null), 0);
});

test('edge classes tell caller, exception, bundle, user, and default apart', () => {
  const n = node('x', [], { overrides: { '*': 'claude.*' } });
  assert.equal(M.edgeClass(n, edge('', 'caller')), 'fall');
  assert.equal(M.edgeClass(n, edge('claude', 'harness', 'small')), 'exc');
  assert.equal(M.edgeClass(n, edge('deep', 'bundle')), 'bundle');
  assert.equal(M.edgeClass(n, edge('claude', 'harness')), 'user');
  assert.equal(M.edgeClass(node('y', []), edge('claude', 'harness')), 'default');
});

test('RESERVED_TIERS covers legacy tier spellings and evalDrop onto an empty caller group annotates caller passthrough', () => {
  for (const s of ['small', 'light', 'haiku', 'medium', 'core', 'sonnet', 'large', 'deep', 'opus', 'xlarge']) {
    assert.ok(M.RESERVED_TIERS.includes(s), `missing reserved tier ${s}`);
  }
  const v = {
    max_hops: 8,
    nodes: [
      node('my-caller', [edge('claude', 'caller')], { kind: 'user' }),
      node('ticket-impl', [edge('my-caller', 'node')], { kind: 'role', defaults: { '*': 'implement:*' } })
    ]
  };
  const drop = M.evalDrop(v, { type: 'node', name: 'ticket-impl' }, 'node:my-caller');
  assert.equal(drop.ok, true);
  assert.equal(drop.ptr, 'my-caller:*');
  assert.equal(drop.text, 'js.settings.tier_routing.drop.node_caller:my-caller:*');
});

for (const terminal of ['caller', 'h:codex', 'b:deep']) {
  test('bidirectional hover paths to ' + terminal, () => {
    const target = terminal === 'caller' ? edge('', 'caller')
      : terminal.startsWith('h:') ? edge('codex', 'harness') : edge('deep', 'bundle');
    const v = { nodes: [
      node('role', [edge('group')], { routes: [] }),
      node('sibling', [edge('group')], { routes: [] }),
      node('group', [target], { routes: [] }),
      node('unrelated', [edge('agy', 'harness')], { routes: [] })
    ] };
    for (const [focus, ids, keys] of [
      [{ type: 'node', name: 'role' }, ['n:role', 'n:group', terminal], ['role>n:group>*', 'group>' + terminal + '>*']],
      [{ type: 'node', name: 'group' }, ['n:role', 'n:sibling', 'n:group', terminal], ['role>n:group>*', 'sibling>n:group>*', 'group>' + terminal + '>*']],
      [{ type: 'terminal', id: terminal }, ['n:role', 'n:sibling', 'n:group', terminal], ['role>n:group>*', 'sibling>n:group>*', 'group>' + terminal + '>*']]
    ]) {
      const lit = M.litFor(v, focus);
      assert.deepEqual(Object.keys(lit.ids).sort(), ids.sort());
      assert.deepEqual(Object.keys(lit.keys).sort(), keys.sort());
    }
  });
}
test('hover walks terminate on cycles and keep disconnected nodes dark', () => {
  const v = { nodes: [node('a', [edge('b')], { routes: [] }),
    node('b', [edge('a')], { routes: [] }), node('other', [], { routes: [] })] };
  const lit = M.litFor(v, { type: 'node', name: 'a' });
  assert.deepEqual(Object.keys(lit.ids).sort(), ['n:a', 'n:b']);
  assert.deepEqual(Object.keys(lit.keys).sort(), ['a>n:b>*', 'b>n:a>*']);
});
test('multi-tier bundle pointers keep or pin the requested size', () => {
  const v = { bundles: [{ name: 'cost-saver', slots: { small: { harness: 'claude', model: 'haiku' } } }] };
  const source = { type: 'bare', size: 'medium' };
  for (const size of ['*', 'large']) {
    const ptr = 'cost-saver:' + size;
    const drop = M.evalDrop(v, source, 'bundle:cost-saver' + (size === '*' ? '' : ':' + size), 'claude');
    assert.equal(drop.ok, true);
    assert.equal(drop.ptr, ptr);
    const target = M.decode(ptr, v);
    assert.equal(target.kind, 'bundle');
    assert.equal(target.size, size);
    assert.equal(M.encode(target), ptr);
  }
  assert.equal(M.edgeTargetId({ kind: 'bundle', to: 'cost-saver', dangling: true }), 'missing:cost-saver');
});

test('a group:size hop is a node unless the source edge selects the same-named legacy bundle', () => {
  const route = { size: 'medium', harness: 'codex', hops: [{ from: 'mockup-writer:medium', to: 'design:medium', via: 'default' }] };
  for (const [kind, id] of [['node', 'n:design'], ['bundle', 'b:design']]) {
    const v = { bundles: [{ name: 'design', slots: {} }], nodes: [
      node('mockup-writer', [edge('design', kind)], { kind: 'role', routes: [route] }),
      node('design', [edge('codex', 'harness')], { kind: 'group', routes: [] })
    ] };
    const focus = { type: 'node', name: 'mockup-writer' };
    assert.equal(M.decode('design:medium', v, v.nodes[0].edges[0]).kind, kind);
    const lit = M.litFor(v, focus);
    assert.ok(lit.ids[id], kind + ' lit ' + id);
    assert.ok(!lit.ids[kind === 'node' ? 'b:design' : 'n:design'], 'the other target stays dark');
    assert.ok(lit.keys['mockup-writer>' + id + '>*']);
  }
});

test('either supervisor role can be dragged back to Caller after a stage override', () => {
  for (const [name, size] of [['worker-supervisor-triage', 'small'], ['worker-supervisor-alert', 'medium']]) {
    const v = view();
    v.nodes.push(node(name, [edge('agy', 'harness')], {kind: 'role', size, overrides: {'*': 'agy.*'}}));
    const result = M.evalDrop(v, {type: 'node', name}, 'caller', 'codex');
    assert.equal(result.ok, true);
    assert.equal(result.ptr, '');
  }
});

test('dynamic targets round-trip without reserving ordinary caller and lead names', () => {
  for (const kind of ['caller', 'lead']) {
    for (const size of ['*', ...M.SIZES]) {
      const ptr = '@' + kind + '.' + size;
      const d = M.decode(ptr);
      assert.equal(d.kind, kind);
      assert.equal(d.size, size);
      assert.equal(M.encode(d), ptr);
    }
    assert.equal(M.decode(kind + '.large').kind, 'harness');
    assert.ok(M.SLUG.test(kind));
    assert.ok(!M.SLUG.test('@' + kind));
    assert.ok(!M.RESERVED_TIERS.includes(kind));
    assert.equal(M.edgeTargetId({kind: '@' + kind, to: 'codex'}), kind === 'caller' ? 'caller' : '@lead');
  }
  const v = view();
  for (const src of [{type:'node',name:'review'}, {type:'node',name:'c',selector:'small'}, {type:'bare',size:'large'}]) {
    assert.equal(M.evalDrop(v, src, '@lead').ptr, '@lead.*');
    assert.equal(M.evalDrop(v, src, '@caller').ptr, '@caller.*');
  }
});
test('unified caller terminal joins implicit and explicit @caller while @lead stays distinct', () => {
  const v = {nodes: [
    node('lead-node', [{kind:'@lead',to:'claude',selector:'*'}], {
      routes:[{size:'large',harness:'claude',hops:[{from:'lead-node:large',to:'claude.large',via:'@lead'}]}]
    }),
    node('caller-explicit', [{kind:'@caller',to:'claude',selector:'*'}], {
      routes:[{size:'medium',harness:'claude',hops:[{from:'caller-explicit:medium',to:'claude.medium',via:'@caller'}]}]
    }),
    node('caller-implicit', [{kind:'caller',to:'caller',selector:'*'}], {
      routes:[{size:'medium',harness:'claude',caller_fallthrough:true,hops:[{from:'caller-implicit:medium',to:'medium',via:'fallthrough'},{from:'medium',to:'claude.medium',via:'caller'}]}]
    })
  ], bare: [{pointer:'@caller.small'}]};
  assert.equal(M.termId(v.nodes[0].routes[0]), '@lead');
  assert.equal(M.termId(v.nodes[1].routes[0]), 'caller');
  assert.equal(M.termId(v.nodes[2].routes[0]), 'caller');
  assert.equal(M.dynamicKind(v.nodes[0].routes[0]), '@lead');
  assert.equal(M.dynamicKind(v.nodes[1].routes[0]), '@caller');
  assert.equal(M.dynamicKind(v.nodes[2].routes[0]), 'caller');
  assert.equal(M.layout(v).terms.includes('@caller'), false);
  assert.deepEqual(plain(M.layout(v).terms.slice(0, 2)), ['caller', '@lead']);
  const lit = M.litFor(v, {type:'node',name:'lead-node'});
  assert.ok(lit.ids['@lead']);
  assert.ok(lit.keys['lead-node>@lead>*']);
  assert.ok(!lit.ids.caller);
  assert.equal(M.usage(v)['@lead'], 1);
  assert.equal(M.usage(v)['@caller'], 2);
  assert.equal(M.usage(v).caller, 3);
});

test('per-route dynamic classification keeps project bare-remapped concrete routes concrete', () => {
  const v = {
    harnesses: ['claude', 'codex', 'agy', 'werk'],
    nodes: [
      node('explore', [edge('caller', 'caller')], {
        kind: 'group',
        routes: ['small', 'medium', 'large', 'xlarge'].map(s => ({
          size: s, harness: 'codex', model: 'gpt-5.4', caller_fallthrough: false,
          hops: [{ from: 'explore:' + s, to: s, via: 'fallthrough' }, { from: s, to: 'codex.' + s, via: 'bare' }]
        }))
      }),
      node('triage', [edge('caller', 'caller')], {
        kind: 'group',
        routes: ['small', 'medium', 'large', 'xlarge'].map(s => ({
          size: s, harness: 'claude', model: 'sonnet', caller_fallthrough: true,
          hops: [{ from: 'triage:' + s, to: s, via: 'fallthrough' }, { from: s, to: 'claude.' + s, via: 'caller' }]
        }))
      })
    ],
    bare: [{ size: 'medium', pointer: 'codex.medium', effective: 'codex.medium', route: { size: 'medium', harness: 'codex', model: 'gpt-5.4', hops: [{ from: 'medium', to: 'codex.medium', via: 'bare' }] } }]
  };
  assert.equal(M.isDynamicRoute(v.nodes[0].routes[1]), false);
  assert.equal(M.isDynamicRoute(v.nodes[1].routes[1]), true);
  assert.equal(M.destOfNode(v, v.nodes[0]), 'codex');
  assert.equal(M.destOfNode(v, v.nodes[1]), 'caller');
  const fams = M.destFamilies(v);
  assert.equal(fams.find(f => f.key === 'codex').count, 1);
  assert.equal(fams.find(f => f.key === 'caller').count, 1);
  const codexLit = M.litFor(v, { type: 'dest', dest: 'codex' });
  assert.ok(codexLit.ids['n:explore']);
  assert.ok(!codexLit.ids['n:triage']);
  assert.ok(codexLit.ids['bare:medium']);
  const callerLit = M.litFor(v, { type: 'dest', dest: 'caller' });
  assert.ok(callerLit.ids['n:triage']);
  assert.ok(!callerLit.ids['n:explore']);
});

test('dest focus excludes unrelated size-exception branches from other destinations', () => {
  const v = {
    harnesses: ['claude', 'codex'],
    nodes: [
      node('design', [edge('caller', 'caller')], {
        kind: 'group',
        routes: ['small', 'medium', 'large', 'xlarge'].map(s => ({
          size: s, caller_fallthrough: true,
          hops: [{ from: 'design:' + s, to: s, via: 'fallthrough' }, { from: s, to: 'codex.' + s, via: 'caller' }]
        }))
      }),
      node('critique', [edge('@lead', '@lead')], {
        kind: 'group',
        routes: ['small', 'medium', 'large', 'xlarge'].map(s => ({
          size: s, hops: [{ from: 'critique:' + s, to: 'codex.' + s, via: '@lead' }]
        }))
      }),
      node('review', [edge('critique', 'node'), edge('design', 'node', 'xlarge')], {
        kind: 'group',
        routes: ['small', 'medium', 'large'].map(s => ({
          size: s, hops: [{ from: 'review:' + s, to: 'critique:' + s, via: 'node' }, { from: 'critique:' + s, to: 'codex.' + s, via: '@lead' }]
        })).concat([{
          size: 'xlarge', caller_fallthrough: true,
          hops: [{ from: 'review:xlarge', to: 'design:xlarge', via: 'node' }, { from: 'design:xlarge', to: 'xlarge', via: 'fallthrough' }, { from: 'xlarge', to: 'codex.xlarge', via: 'caller' }]
        }])
      }),
      node('outer', [edge('review', 'node')], {
        kind: 'user',
        routes: ['small', 'medium', 'large'].map(s => ({
          size: s, hops: [{ from: 'outer:' + s, to: 'review:' + s, via: 'node' }, { from: 'review:' + s, to: 'critique:' + s, via: 'node' }, { from: 'critique:' + s, to: 'codex.' + s, via: '@lead' }]
        })).concat([{
          size: 'xlarge', caller_fallthrough: true,
          hops: [{ from: 'outer:xlarge', to: 'review:xlarge', via: 'node' }, { from: 'review:xlarge', to: 'design:xlarge', via: 'node' }, { from: 'design:xlarge', to: 'xlarge', via: 'fallthrough' }, { from: 'xlarge', to: 'codex.xlarge', via: 'caller' }]
        }])
      }),
      node('xl-role', [edge('outer', 'node')], {
        kind: 'role', size: 'xlarge',
        routes: [{ size: 'xlarge', caller_fallthrough: true, hops: [{ from: 'xl-role:xlarge', to: 'outer:xlarge', via: 'node' }, { from: 'outer:xlarge', to: 'review:xlarge', via: 'node' }, { from: 'review:xlarge', to: 'design:xlarge', via: 'node' }, { from: 'design:xlarge', to: 'xlarge', via: 'fallthrough' }, { from: 'xlarge', to: 'codex.xlarge', via: 'caller' }] }]
      }),
      node('reviewer', [edge('review', 'node')], {
        kind: 'role', size: 'large',
        routes: [{ size: 'large', hops: [{ from: 'reviewer:large', to: 'review:large', via: 'node' }, { from: 'review:large', to: 'critique:large', via: 'node' }, { from: 'critique:large', to: 'codex.large', via: '@lead' }] }]
      })
    ]
  };
  const leadLit = M.litFor(v, { type: 'dest', dest: 'lead' });
  assert.ok(leadLit.ids['n:reviewer'] && leadLit.ids['n:outer'] && leadLit.ids['n:review'] && leadLit.ids['n:critique'] && leadLit.ids['@lead']);
  assert.ok(leadLit.keys['outer>n:review>*'], 'lead pin lights upstream group chain reaching lead');
  assert.ok(!leadLit.ids['n:design'], 'lead pin must not light unrelated caller exception target');
  assert.ok(!leadLit.keys['review>n:design>xlarge'], 'lead pin must not light caller exception wire');
  assert.ok(!leadLit.ids['n:xl-role'], 'lead pin must not light xlarge role routed to caller');
  const callerLit = M.litFor(v, { type: 'dest', dest: 'caller' });
  assert.ok(callerLit.ids['n:outer'] && callerLit.ids['n:xl-role'] && callerLit.ids['n:review'] && callerLit.ids['n:design'] && callerLit.ids.caller);
  assert.ok(callerLit.keys['outer>n:review>*'], 'caller pin must light upstream group inheriting downstream xlarge exception');
  assert.ok(callerLit.keys['xl-role>n:outer>*'], 'caller pin must light xlarge role routed through outer and review exception');
  assert.ok(callerLit.keys['review>n:design>xlarge'], 'caller pin must light caller exception wire');
  assert.ok(!callerLit.ids['n:reviewer'], 'caller pin must not light large role routed to lead');
  assert.ok(!callerLit.ids['n:critique'], 'caller pin must not light lead-only critique group');
});

function pinView() {
  const pin = { name: 'ws-pin-one', harness: 'custom', model: 'model-a', effort: 'high' };
  return { nodes: [node('a', [edge(pin.name, 'bundle')], { routes: [{ bundle: pin.name, harness: 'custom', model: 'model-a', hops: [{ from: 'a:*', to: pin.name, via: 'bundle' }] }] })], bundles: [pin], bare: [{ size: 'small', pointer: pin.name, effective: pin.name, route: { bundle: pin.name, harness: 'custom' } }], harnesses: [] };
}

test('annotated pins use harness terminals, usage and trace without becoming bundle choices', () => {
  sandbox.window.WsTierPins = require('../../../frontend/src/tier-pins.ts');
  try {
    const v = M.annotate(pinView()), e = v.nodes[0].edges[0], r = v.nodes[0].routes[0];
    assert.equal(M.edgeTargetId(e), 'h:custom');
    assert.equal(M.destOfRoute(r), 'other');
    assert.equal(M.destOfEdge(v, v.nodes[0], e), 'other');
    assert.equal(M.edgeClass(v.nodes[0], e), 'user');
    assert.equal(M.edgeClass(v.nodes[0], { ...e, selector: 'small' }), 'exc');
    assert.equal(M.termId(r), 'h:custom');
    assert.ok(M.layout(v).terms.includes('h:custom'));
    assert.ok(!M.layout(v).terms.includes('b:ws-pin-one'));
    assert.equal(M.usage(v).harness.custom.total, 2);
    assert.deepEqual(plain(M.visibleBundles(v.bundles)), []);
    assert.ok(!M.destFamilies(v).some(x => x.key === 'bundle'));
    const lit = M.litFor(v, { type: 'node', name: 'a' });
    assert.equal(lit.ids['h:custom'], true);
    assert.equal(lit.ids['b:ws-pin-one'], undefined);
    assert.equal(M.findBundle(v, 'ws-pin-one').model, 'model-a');
    assert.equal(M.decode('ws-pin-one', v).kind, 'bundle');
  } finally { delete sandbox.window.WsTierPins; }
});

test('without the pin module bundles remain ordinary and unmodified', () => {
  const v = pinView();
  assert.equal(M.annotate(v), v);
  assert.equal(M.visibleBundles(v.bundles).length, 1);
  assert.ok(M.layout(v).terms.includes('b:ws-pin-one'));
  assert.equal(M.edgeTargetId(v.nodes[0].edges[0]), 'b:ws-pin-one');
});

test('pin displays filter palette, matrix and bare options while retaining a readable saved pointer', async () => {
  const { mountEditor } = require('./tier-routing-ui-harness.cjs');
  const bundles = { 'ws-pin-one': { harness: 'codex', model: 'model-a', effort: 'high' }, ordinary: { harness: 'claude', model: 'model-b' }, 'ws-pin-multi': { slots: { small: { harness: 'codex', model: 'model-c' } } } };
  const { card, win, doc, state } = await mountEditor({ storedGlobal: { bundles, nodes: { a: { '*': 'ws-pin-one' } } } });
  assert.equal(card.querySelector('[data-id="b:ws-pin-one"]'), null);
  assert.ok(card.querySelector('[data-id="b:ordinary"]'));
  assert.ok(card.querySelector('[data-id="b:ws-pin-multi"]'));
  const matrix = card.querySelector('[data-bundle-matrix="global"]');
  assert.equal(matrix.querySelector('.bm-count').textContent, '2');
  assert.equal(matrix.querySelector('[data-bundle-row="ws-pin-one"]'), null);
  const G = win.WsTierGraph, label = 'codex · model-a · high';
  const route = state.view.nodes.find(n => n.name === 'a').routes[0];
  const text = G.routeChips(route).textContent;
  assert.ok(text.includes(label));
  assert.ok(!text.includes('ws-pin-one'));
  assert.equal(text.split('model-a').length - 1, 1);
  assert.equal(G.text('missing.key', 'Fallback {0}', 'value'), 'Fallback value');
  const host = { S: state, editable: false, root: card };
  const select = doc.createElement('select');
  G.bareOptions(host, select, 'small');
  assert.ok(!Array.from(select.options).some(o => o.value === 'ws-pin-one'));
  state.view.bare = [{ size: 'small', pointer: 'ws-pin-one', effective: 'ws-pin-one', pin: route.pin, route }];
  const bare = G.bareCard(host), saved = Array.from(bare.querySelector('select').options).find(o => o.value === 'ws-pin-one');
  assert.equal(saved.textContent, label);
  delete win.WsTierPins;
  const fallback = doc.createElement('select');
  G.bareOptions(host, fallback, 'small');
  assert.ok(Array.from(fallback.options).some(o => o.value === 'ws-pin-one'));
  const fallbackMatrix = win.WsTierBundleMatrix.render(host, false);
  assert.equal(fallbackMatrix.querySelector('[data-bundle-matrix="global"] .bm-count').textContent, '3');
});

test('disabled harness helpers distinguish single/multiple, retired pi->werk, and direct pi-rpc', () => {
  const disabledView = names => ({ disabled_harnesses: names });
  assert.equal(M.harnessTarget('pi'), 'werk');
  assert.equal(M.harnessTarget(' PI '), 'werk');
  assert.equal(M.harnessTarget('pi-rpc'), 'pi-rpc');
  assert.equal(M.harnessTarget('werk'), 'werk');
  for (const [names, name, want] of [
    [['codex'], 'codex', true],
    [['codex'], 'agy', false],
    [['codex', 'agy'], 'codex', true],
    [['codex', 'agy'], 'agy', true],
    [['codex', 'agy'], 'claude', false],
    [['werk'], 'werk', true],
    [['werk'], 'pi', true],
    [['werk'], 'pi-rpc', false],
    [['pi-rpc'], 'pi-rpc', true],
    [['pi-rpc'], 'pi', false],
    [['pi-rpc'], 'werk', false],
    [['pi'], 'werk', true],
    [['pi'], 'pi', true],
    [['pi'], 'pi-rpc', false],
    [[], 'codex', false]
  ]) assert.equal(M.harnessDisabled(disabledView(names), name), want, names.join(',') + ' -> ' + name);
  assert.equal(M.harnessDisabled(null, 'codex'), false);
  assert.equal(M.harnessDisabled({}, 'codex'), false);
});

test('routeDisabledHarness follows live policy, clears stale refusals after re-enable, and keeps retired Pi distinct', () => {
  const live = { disabled_harnesses: ['codex', 'agy'] };
  assert.equal(M.routeDisabledHarness(live, { harness: 'codex' }), 'codex');
  assert.equal(M.routeDisabledHarness(live, { harness: 'claude' }), '');
  assert.equal(M.routeDisabledHarness({ disabled_harnesses: [] }, { harness: 'codex', binding_error: 'disabled_harness: harness "codex" is disabled' }), '');
  assert.equal(M.routeDisabledHarness({ disabled_harnesses: ['codex'] }, { binding_error: 'disabled_harness: harness "codex" is disabled' }), 'codex');
  assert.equal(M.routeDisabledHarness({}, { harness: 'agy', unavailable: 'disabled_harness: harness "agy" is disabled' }), 'agy');
  assert.equal(M.routeDisabledHarness({ disabled_harnesses: ['codex'] }, { harness: 'agy', unavailable: 'disabled_harness: harness "agy" is disabled' }), '');
  assert.equal(M.routeDisabledHarness({ disabled_harnesses: ['werk'] }, { harness: 'pi' }), 'pi');
  assert.equal(M.routeDisabledHarness({ disabled_harnesses: ['werk'] }, { harness: 'pi-rpc' }), '');
  assert.equal(M.routeDisabledHarness({ disabled_harnesses: ['pi-rpc'] }, { harness: 'pi-rpc' }), 'pi-rpc');
  assert.equal(M.routeDisabledHarness({ disabled_harnesses: ['pi-rpc'] }, { harness: 'pi' }), '');
});

test('evalDrop refuses disabled harness targets with localized reason while preserving retired Pi and direct Pi', () => {
  const v = { max_hops: 8, nodes: [], harnesses: ['claude', 'codex', 'agy', 'werk', 'pi-rpc'], disabled_harnesses: ['codex', 'agy', 'werk'] };
  for (const zone of ['harness:codex:*', 'harness:codex:medium', 'harness:agy:*']) {
    const drop = M.evalDrop(v, { type: 'node', name: 'a' }, zone);
    assert.equal(drop.ok, false, zone);
    assert.match(drop.reason, /js\.settings\.tier_routing\.drop\.disabled:/);
  }
  assert.match(M.evalDrop(v, { type: 'node', name: 'a' }, 'harness:codex:medium').reason, /:codex$/);
  const bareDrop = M.evalDrop(v, { type: 'bare', name: 'small' }, 'harness:agy:*');
  assert.equal(bareDrop.ok, false);
  assert.match(bareDrop.reason, /:agy$/);
  assert.equal(M.evalDrop(v, { type: 'node', name: 'a' }, 'harness:claude:*').ok, true);
  const retired = M.evalDrop(v, { type: 'node', name: 'a' }, 'harness:pi:*');
  assert.equal(retired.ok, false);
  assert.match(retired.reason, /:werk$/);
  const direct = M.evalDrop(v, { type: 'node', name: 'a' }, 'harness:pi-rpc:*');
  assert.equal(direct.ok, true);
  assert.equal(direct.ptr, 'pi-rpc.*');
  const directOnly = Object.assign({}, v, { disabled_harnesses: ['pi-rpc'] });
  assert.equal(M.evalDrop(directOnly, { type: 'node', name: 'a' }, 'harness:pi-rpc:*').ok, false);
  assert.equal(M.evalDrop(directOnly, { type: 'node', name: 'a' }, 'harness:pi:*').ok, true);
  assert.equal(M.evalDrop(directOnly, { type: 'node', name: 'a' }, 'harness:werk:*').ok, true);
});

test('layout hides disabled harness terminals unless a stored route still references them', () => {
  const empty = { nodes: [], harnesses: ['claude', 'codex', 'agy', 'werk', 'pi-rpc'], disabled_harnesses: ['codex', 'agy'] };
  const terms = M.layout(empty).terms;
  assert.ok(terms.includes('h:claude') && terms.includes('h:werk') && terms.includes('h:pi-rpc'));
  assert.ok(!terms.includes('h:codex') && !terms.includes('h:agy'));
  const stored = { nodes: [node('review', [edge('codex', 'harness')], { routes: [{ harness: 'codex' }] })], harnesses: ['claude', 'codex', 'agy', 'werk', 'pi-rpc'], disabled_harnesses: ['codex', 'agy'] };
  const storedTerms = M.layout(stored).terms;
  assert.ok(storedTerms.includes('h:codex'), 'stored reference keeps a warning terminal');
  assert.ok(!storedTerms.includes('h:agy'), 'unused disabled harness stays hidden');
});

test('bundleDisabledHarness mirrors TierBundle.slot and retired Pi policy', () => {
  const bundles = [
    { name: 'single-codex', harness: 'codex', model: 'm' },
    { name: 'single-pi', harness: 'pi', model: 'old' },
    { name: 'single-direct', harness: 'pi-rpc', model: 'p' },
    { name: 'mixed', slots: { small: { harness: 'codex', model: 'm' }, large: { harness: 'claude', model: 'c' } } },
    { name: 'all-off', slots: { small: { harness: 'codex' }, medium: { harness: 'werk' } } }
  ];
  const view = { disabled_harnesses: ['codex', 'werk'], bundles };
  assert.equal(M.bundleDisabledHarness(view, 'single-codex'), 'codex');
  assert.equal(M.bundleDisabledHarness(view, 'single-pi'), 'pi');
  assert.equal(M.bundleDisabledHarness(view, 'single-direct'), '');
  assert.equal(M.bundleDisabledHarness(view, 'missing'), '');
  assert.equal(M.bundleDisabledHarness(view, 'mixed', 'small'), 'codex');
  assert.equal(M.bundleDisabledHarness(view, 'mixed', 'large'), '');
  assert.equal(M.bundleDisabledHarness(view, 'mixed', 'medium'), '', 'missing slot stays dynamic');
  assert.equal(M.bundleDisabledHarness(view, 'mixed', '*', 'small'), 'codex', ': * takes known source size');
  assert.equal(M.bundleDisabledHarness(view, 'mixed', '*', 'large'), '');
  assert.equal(M.bundleDisabledHarness(view, 'mixed', '', ''), '', 'unknown size on a mixed bundle with an enabled slot');
  assert.equal(M.bundleDisabledHarness(view, 'mixed', 'small', 'large'), 'codex', 'concrete selector size wins over source size');
  assert.equal(M.bundleDisabledHarness(view, 'all-off', '', ''), 'codex', 'unknown size disabled only when every stored slot is');
  const directOff = Object.assign({}, view, { disabled_harnesses: ['pi-rpc'] });
  assert.equal(M.bundleDisabledHarness(directOff, 'single-direct'), 'pi-rpc');
  assert.equal(M.bundleDisabledHarness(directOff, 'single-pi'), '');
  const enabled = { disabled_harnesses: [], bundles };
  assert.equal(M.bundleDisabledHarness(enabled, 'single-codex'), '');
  assert.equal(M.bundleDisabledHarness(enabled, 'mixed', 'small'), '');
});

test('evalDrop rejects disabled concrete bundle selectors while preserving mixed enabled and missing slots', () => {
  const view = {
    max_hops: 8, nodes: [], harnesses: ['claude', 'codex', 'agy', 'werk', 'pi-rpc'],
    disabled_harnesses: ['codex', 'werk'],
    bundles: [
      { name: 'single-off', harness: 'codex', model: 'm' },
      { name: 'single-pi', harness: 'pi', model: 'old' },
      { name: 'single-direct', harness: 'pi-rpc', model: 'p' },
      { name: 'mixed', slots: { small: { harness: 'codex', model: 'm' }, large: { harness: 'claude', model: 'c' } } }
    ]
  };
  const nodeSrc = { type: 'node', name: 'a' };
  for (const zone of ['bundle:single-off', 'bundle:single-pi']) {
    const drop = M.evalDrop(view, nodeSrc, zone);
    assert.equal(drop.ok, false, zone);
    assert.match(drop.reason, /js\.settings\.tier_routing\.drop\.disabled:/);
  }
  assert.match(M.evalDrop(view, nodeSrc, 'bundle:single-off').reason, /:codex$/);
  assert.match(M.evalDrop(view, nodeSrc, 'bundle:single-pi').reason, /:werk$/);
  assert.equal(M.evalDrop(view, nodeSrc, 'bundle:single-direct').ok, true);
  const smallSlot = M.evalDrop(view, nodeSrc, 'bundle:mixed:small');
  assert.equal(smallSlot.ok, false);
  assert.match(smallSlot.reason, /:codex$/);
  assert.equal(M.evalDrop(view, nodeSrc, 'bundle:mixed:large').ok, true);
  assert.equal(M.evalDrop(view, nodeSrc, 'bundle:mixed:medium').ok, true, 'missing slot unchanged');
  assert.equal(M.evalDrop(view, { type: 'bare', size: 'small' }, 'bundle:mixed').ok, false, ': * takes known bare source size');
  assert.equal(M.evalDrop(view, { type: 'bare', size: 'large' }, 'bundle:mixed').ok, true);
  assert.equal(M.evalDrop(view, { type: 'node', name: 'a', selector: 'small' }, 'bundle:mixed').ok, false, ': * takes known selector size');
  assert.equal(M.evalDrop(view, { type: 'node', name: 'a', selector: '*' }, 'bundle:mixed').ok, true, 'mixed bundle keeps enabled slots');
  const directOff = Object.assign({}, view, { disabled_harnesses: ['pi-rpc'] });
  assert.equal(M.evalDrop(directOff, nodeSrc, 'bundle:single-direct').ok, false);
  assert.equal(M.evalDrop(directOff, nodeSrc, 'bundle:single-pi').ok, true);
  const allOff = { max_hops: 8, nodes: [], disabled_harnesses: ['codex'], bundles: [{ name: 'all-off', slots: { small: { harness: 'codex' }, medium: { harness: 'codex' } } }] };
  assert.equal(M.evalDrop(allOff, { type: 'node', name: 'a', selector: '*' }, 'bundle:all-off').ok, false);
});

// ---- v1 multiplex graph: ports, wire plans, pin focus, and the 5-split drop matrix
function mixedView() {
  const v = {
    max_hops: 8,
    bundles: [
      { name: 'muse-ember', slots: { small: { harness: 'codex', model: 's' }, medium: { harness: 'codex', model: 'm' }, large: { harness: 'codex', model: 'l' }, xlarge: { harness: 'codex', model: 'x' } } },
      { name: 'solo', harness: 'codex', model: 'qwen4-35b-a3b' }
    ],
    nodes: [
      node('decision', [edge('claude', 'harness')], { kind: 'role', size: 'small', depth: 2, single_slot: true, nominal_tier: 'small',
        single_route: { token: 'decision:small', size: 'small', resolved: 'small', harness: 'claude', model: 'claude-model' } }),
      node('ticket-impl', [edge('implement', 'node')], { kind: 'role', size: 'large', depth: 2 }),
      node('review', [{ selector: '*', kind: 'harness', to: 'codex', size: '*' }, { selector: 'xlarge', kind: 'bundle', to: 'muse-ember', size: 'large' }], { kind: 'group', depth: 1 }),
      node('explore', [{ selector: '*', kind: 'harness', to: 'codex', size: '*' }, { selector: 'medium', kind: 'harness', to: 'claude', size: 'large' }], { kind: 'group', depth: 1 }),
      node('converge', [{ selector: '*', kind: 'harness', to: 'codex', size: 'small' }], { kind: 'group', depth: 1 }),
      node('implement', [edge('caller', 'caller')], { kind: 'group', depth: 1 })
    ]
  };
  v.nodes.forEach(n => { n.routes = []; });
  return v;
}

test('tier port specs: single source 1 out, leaf and tunnel 4 out, 4-slot terminals, 1x1 bundle single', () => {
  const v = mixedView();
  const byName = name => v.nodes.find(n => n.name === name);
  assert.deepEqual(plain(M.nodePortSpec(v, byName('decision'))), { input: 0, output: 1, singleIn: false, singleOut: true });
  assert.equal(M.nodeIsSingleSource(byName('decision')), true);
  assert.equal(M.nodeIsSingleSource(byName('ticket-impl')), false);
  assert.deepEqual(plain(M.nodePortSpec(v, byName('ticket-impl'))), { input: 0, output: 4, singleIn: false, singleOut: false });
  assert.deepEqual(plain(M.nodePortSpec(v, byName('review'))), { input: 4, output: 4, singleIn: false, singleOut: false });
  for (const id of ['caller', '@lead', 'h:claude', 'b:muse-ember']) {
    assert.deepEqual(plain(M.terminalPortSpec(v, id)), { input: 4, single: false }, id);
  }
  assert.deepEqual(plain(M.terminalPortSpec(v, 'b:solo')), { input: 1, single: true });
  assert.deepEqual(plain(M.terminalPortSpec(v, 'b:missing')), { input: 4, single: false });
});

test('wirePlan v2: pure *->* collapses to one center fallback lane and no tier satellites', () => {
  const v = {
    max_hops: 8,
    nodes: [
      node('pure', [{ selector: '*', kind: 'harness', to: 'codex', size: '*' }]),
      node('group', [{ selector: '*', kind: 'harness', to: 'codex', size: '*' }], { kind: 'group' }),
      node('fixed', [{ selector: '*', kind: 'harness', to: 'codex', size: 'large' }], { kind: 'group' })
    ]
  };
  for (const name of ['pure', 'group']) {
    const n = v.nodes.find(x => x.name === name);
    const plan = M.wirePlan(v, n);
    assert.equal(plan.lanes.length, 1, name + ' draws one fallback lane, not four pass-through lanes');
    assert.deepEqual(plain(plan.groups), [], name + ' has no ribbon/converge groups');
    const lane = plan.lanes[0];
    assert.equal(lane.id, name + '>h:codex>*');
    assert.equal(lane.kind, 'fallback');
    assert.equal(lane.neutral, true);
    assert.equal(lane.exception, false);
    assert.equal(lane.passThrough, true);
    assert.equal(lane.sourceTier, '*');
    assert.equal(lane.sourcePin, '*');
    assert.equal(lane.targetTier, '*');
    assert.equal(lane.tier, '*');
    assert.deepEqual(plain(M.sourcePinState(v, n)), {}, name + ' has no visible wildcard output pin');
  }
  // Pure fallback adds no input pin; only the fixed slot adds its destination slot.
  assert.deepEqual(plain(M.targetPinState(v, 'h:codex')), { large: true }, 'fixed slot adds only its destination slot');
  const pureOnly = { max_hops: 8, nodes: [v.nodes[0], v.nodes[1]] };
  assert.deepEqual(plain(M.targetPinState(pureOnly, 'h:codex')), {}, 'wildcard fallback lands on the card edge, not a star pin');
  const st = M.sourcePinState(pureOnly, v.nodes[0]);
  for (const tier of M.SIZES) assert.equal(st[tier], undefined, 'no idle ' + tier + ' output satellite');
  // Single-source lanes stay calm neutral with one center pin.
  const single = node('decision', [{ selector: '*', kind: 'harness', to: 'claude', size: '*' }], { kind: 'role', size: 'small', single_slot: true, nominal_tier: 'small',
    single_route: { token: 'decision:small', size: 'small', resolved: 'small', harness: 'claude', model: 'claude-model' } });
  const sv = { max_hops: 8, nodes: [single] };
  assert.deepEqual(plain(M.sourcePinState(sv, single)), { single: true });
  const slane = M.wirePlan(sv, single).lanes[0];
  assert.equal(slane.kind, 'single');
  assert.equal(slane.neutral, true);
  assert.equal(slane.single, true);
  assert.equal(slane.sourcePin, 'single');
  assert.equal(slane.targetTier, 'small');
});

test('wirePlan v2: mixed fallback plus exceptions exposes only overridden tier satellites', () => {
  const v = mixedView();
  const byName = name => v.nodes.find(n => n.name === name);
  // review: * -> codex.* (one neutral fallback) + xlarge -> muse-ember:large (one vivid exception).
  const review = M.wirePlan(v, byName('review'));
  assert.deepEqual(plain(review.lanes.map(l => l.id)), ['review>h:codex>*', 'review>b:muse-ember>xlarge']);
  const fb = review.lanes[0];
  assert.equal(fb.kind, 'fallback');
  assert.ok(fb.neutral && fb.passThrough && !fb.exception);
  assert.equal(fb.targetId, 'h:codex');
  assert.equal(fb.targetTier, '*');
  const exc = review.lanes[1];
  assert.equal(exc.kind, 'exception');
  assert.ok(!exc.neutral && exc.exception && !exc.passThrough);
  assert.equal(exc.sourceTier, 'xlarge');
  assert.equal(exc.sourcePin, 'xlarge');
  assert.equal(exc.targetId, 'b:muse-ember');
  assert.equal(exc.targetTier, 'large', 'cross-tier exception pins the destination slot');
  assert.equal(exc.tier, 'xlarge', 'exception is colored by its source tier');
  assert.deepEqual(plain(M.sourcePinState(v, byName('review'))), { xlarge: true });
  // explore: fallback to codex + medium -> claude:large.
  const explore = M.wirePlan(v, byName('explore'));
  assert.deepEqual(plain(explore.lanes.map(l => l.id)), ['explore>h:codex>*', 'explore>h:claude>medium']);
  assert.equal(explore.lanes[1].targetTier, 'large');
  assert.equal(explore.lanes[1].tier, 'medium');
  assert.deepEqual(plain(M.sourcePinState(v, byName('explore'))), { medium: true });
  // Target pin state: only concrete incoming slots; wildcard fallbacks have no pin.
  assert.deepEqual(plain(M.targetPinState(v, 'h:codex')), { small: true }, 'fixed slot only');
  assert.deepEqual(plain(M.targetPinState(v, 'b:muse-ember')), { large: true });
  assert.deepEqual(plain(M.targetPinState(v, 'h:claude')), { small: true, large: true }, 'single-source small + cross-tier large');
  assert.deepEqual(plain(M.targetPinState(v, 'caller')), {}, 'caller fallback lands on the card edge');
});

test('wirePlan v2: *->slot fixed lanes and tierA->tierB lanes pin exact destination slots', () => {
  const v = mixedView();
  const byName = name => v.nodes.find(n => n.name === name);
  // * -> slot: fixed lane from the center * pin to the target slot pin, vivid by slot.
  const conv = M.wirePlan(v, byName('converge'));
  assert.equal(conv.lanes.length, 1);
  const fixed = conv.lanes[0];
  assert.equal(fixed.id, 'converge>h:codex>*');
  assert.equal(fixed.kind, 'fixed');
  assert.equal(fixed.sourceTier, '*');
  assert.equal(fixed.sourcePin, '*');
  assert.equal(fixed.targetId, 'h:codex');
  assert.equal(fixed.targetTier, 'small');
  assert.equal(fixed.targetPin, 'small');
  assert.equal(fixed.neutral, false);
  assert.equal(fixed.exception, true);
  assert.equal(fixed.tier, 'small', 'fixed slot is colored by the destination tier');
  assert.deepEqual(plain(M.sourcePinState(v, byName('converge'))), {}, 'fixed *->slot drags from the outer card margin');
  // tierA -> tierB: source medium pin crosses to destination large pin.
  const cross = M.wirePlan(v, byName('explore')).lanes.find(l => l.sourceTier === 'medium');
  assert.equal(cross.sourcePin, 'medium');
  assert.equal(cross.targetPin, 'large');
  assert.equal(cross.targetTier, 'large');
  assert.equal(cross.kind, 'exception');
  assert.deepEqual(plain(M.pinAnchor('small')), 0.25);
  assert.deepEqual(plain(M.pinAnchor('medium')), 0.42);
  assert.deepEqual(plain(M.pinAnchor('large')), 0.58);
  assert.deepEqual(plain(M.pinAnchor('xlarge')), 0.75);
  assert.equal(M.pinAnchor('single'), 0.5);
  assert.equal(M.pinAnchor('*'), 0.5, 'wildcard has no pin; card edge center anchor');
  assert.equal(M.pinAnchor('unknown'), 0.5);
  // Caller fallthrough stays one neutral fallback lane with the dynamic dash flag.
  const impl = M.wirePlan(v, byName('implement'));
  assert.equal(impl.lanes.length, 1);
  assert.equal(impl.lanes[0].id, 'implement>caller>*');
  assert.equal(impl.lanes[0].targetId, 'caller');
  assert.equal(impl.lanes[0].targetTier, '*');
  assert.equal(impl.lanes[0].kind, 'fallback');
  assert.ok(impl.lanes[0].dynamic && impl.lanes[0].neutral);
});

test('litFor pin focus isolates the exact output or input tier lane', () => {
  const v = mixedView();
  const unused = M.litFor(v, { type: 'pin', owner: 'n:review', tier: 'medium', io: 'out' });
  assert.deepEqual(Object.keys(unused.lanes), [], 'no medium satellite when no explicit medium override');
  const cross = M.litFor(v, { type: 'pin', owner: 'n:review', tier: 'xlarge', io: 'out' });
  assert.deepEqual(Object.keys(cross.lanes), ['review>b:muse-ember>xlarge']);
  assert.ok(cross.ids['b:muse-ember'] && !cross.ids['h:codex']);
  assert.deepEqual(Object.keys(cross.keys), [], 'pin focus uses lanes, not whole-edge keys');
  const inLarge = M.litFor(v, { type: 'pin', owner: 'b:muse-ember', tier: 'large', io: 'in' });
  assert.deepEqual(Object.keys(inLarge.lanes), ['review>b:muse-ember>xlarge']);
  const inSmall = M.litFor(v, { type: 'pin', owner: 'b:muse-ember', tier: 'small', io: 'in' });
  assert.deepEqual(Object.keys(inSmall.lanes), [], 'no lane lands on the unused small pin');
  const inCallerSmall = M.litFor(v, { type: 'pin', owner: 'caller', tier: 'small', io: 'in' });
  assert.deepEqual(Object.keys(inCallerSmall.lanes), [], 'wildcard caller fallback has no concrete input pin');
  const inCodexSmall = M.litFor(v, { type: 'pin', owner: 'h:codex', tier: 'small', io: 'in' });
  assert.deepEqual(Object.keys(inCodexSmall.lanes), ['converge>h:codex>*'], 'fixed *->small lands on the small slot only');
  const inCodexMedium = M.litFor(v, { type: 'pin', owner: 'h:codex', tier: 'medium', io: 'in' });
  assert.deepEqual(Object.keys(inCodexMedium.lanes), [], 'wildcard fallbacks do not light any concrete input pin');
  const singleOut = M.litFor(v, { type: 'pin', owner: 'n:decision', tier: 'single', io: 'out' });
  assert.deepEqual(Object.keys(singleOut.lanes), ['decision>h:claude>small']);
  const nodeFocus = M.litFor(v, { type: 'node', name: 'review' });
  assert.ok(nodeFocus.keys['review>h:codex>*'], 'node hover still lights the wildcard fallback');
  assert.ok(nodeFocus.keys['review>b:muse-ember>xlarge'], 'node hover lights explicit exceptions too');
});

test('evalDrop covers the full 4-split + outer-margin wildcard matrix: *->*, *->slot, tier->*, tier->slot', () => {
  const v = mixedView();
  const star = { type: 'node', name: 'review', selector: '*' };
  const tier = { type: 'node', name: 'review', selector: 'medium' };
  const dropPtr = (src, zone) => {
    const r = M.evalDrop(v, src, zone);
    assert.equal(r.ok, true, zone + ' ' + (r.reason || ''));
    return r.ptr;
  };
  // * -> *: pass through to the target's wildcard pointer
  assert.equal(dropPtr(star, 'harness:codex:*'), 'codex.*');
  assert.equal(dropPtr(star, 'bundle:muse-ember:*'), 'muse-ember:*');
  assert.equal(dropPtr(star, 'node:implement:*'), 'implement:*');
  assert.equal(dropPtr(star, 'caller:*'), '@caller.*');
  assert.equal(dropPtr(star, '@lead:*'), '@lead.*');
  assert.equal(dropPtr(star, 'bundle:solo'), 'solo');
  // * -> slot: converge every tier onto one fixed destination slot
  assert.equal(dropPtr(star, 'harness:codex:large'), 'codex.large');
  assert.equal(dropPtr(star, 'bundle:muse-ember:large'), 'muse-ember:large');
  assert.equal(dropPtr(star, 'node:implement:large'), 'implement:large');
  assert.equal(dropPtr(star, 'caller:large'), '@caller.large');
  assert.equal(dropPtr(star, '@lead:large'), '@lead.large');
  // tier -> *: override that exact source tier, preserving the requested tier
  assert.equal(M.evalDrop(v, tier, 'harness:codex:*').ok, true);
  assert.equal(dropPtr(tier, 'harness:codex:*'), 'codex.*');
  assert.equal(dropPtr(tier, 'bundle:muse-ember:*'), 'muse-ember:*');
  assert.equal(dropPtr(tier, 'node:implement:*'), 'implement:*');
  assert.equal(dropPtr(tier, 'caller'), '@caller.*');
  assert.equal(dropPtr(tier, 'caller:*'), '@caller.*');
  assert.equal(dropPtr(tier, '@lead:*'), '@lead.*');
  // tier -> slot: cross-tier exception mapping (source medium -> target large)
  assert.equal(dropPtr(tier, 'harness:codex:large'), 'codex.large');
  assert.equal(dropPtr(tier, 'bundle:muse-ember:large'), 'muse-ember:large');
  assert.equal(dropPtr(tier, 'node:implement:large'), 'implement:large');
  assert.equal(dropPtr(tier, 'caller:large'), '@caller.large');
  assert.equal(dropPtr(tier, '@lead:small'), '@lead.small');
  // stored keys follow the existing routing value shape
  const routing = {};
  M.setPtr(routing, 'review', '*', dropPtr(star, 'harness:codex:*'));
  M.setPtr(routing, 'review', 'medium', dropPtr(tier, 'bundle:muse-ember:large'));
  assert.deepEqual(plain(routing.nodes.review), { '*': 'codex.*', medium: 'muse-ember:large' });
  // bare card zones are the outer-margin wildcard drop targets
  assert.equal(M.evalDrop(v, star, 'node:implement').ptr, 'implement:*');
  assert.equal(M.evalDrop(v, star, 'bundle:muse-ember').ptr, 'muse-ember:*');
  assert.equal(M.evalDrop(v, tier, 'node:implement').ptr, 'implement:*');
  // legacy zones keep their old meaning
  assert.equal(M.evalDrop(v, { type: 'node', name: 'ticket-impl' }, 'caller').ptr, '');
  assert.equal(M.evalDrop(v, { type: 'bare', name: 'small' }, 'node:implement').ok, false);
  assert.equal(M.evalDrop(v, { type: 'node', name: 'review', selector: 'large' }, 'node:review:large').ok, false, 'self drop refused');
});

test('single-slot classification follows only single_slot DTO truth and never infers missing routes or role names', () => {
  const legacy = node('decision', [edge('claude', 'harness'), Object.assign(edge('agy', 'harness'), { selector: 'small' })], {
    kind: 'role', size: 'small', depth: 2, routes: [{ size: 'small', harness: 'claude', model: 'legacy-model', token: 'decision:small' }]
  });
  const explicitFalse = Object.assign(node('decision', [edge('claude', 'harness'), Object.assign(edge('agy', 'harness'), { selector: 'small' })], {
    kind: 'role', size: 'small', depth: 2, routes: [{ size: 'small', harness: 'claude', model: 'legacy-model', token: 'decision:small' }]
  }), { single_slot: false, nominal_tier: 'small' });
  const view = { max_hops: 8, nodes: [legacy, explicitFalse] };
  for (const item of [legacy, explicitFalse]) {
    assert.equal(M.nodeIsSingleSource(item), false);
    assert.equal(M.resolvedSingleRoute(item), null);
    assert.deepEqual(plain(M.nodePortSpec(view, item)), { input: 0, output: 4, singleIn: false, singleOut: false });
    assert.deepEqual(plain(M.sourcePinState(view, item)), { small: true }, 'legacy role keeps its explicit size pins');
    assert.equal(M.primaryRoute(item).model, 'legacy-model');
    assert.deepEqual(plain(M.routesFor(view, { type: 'node', name: 'decision' }).map(r => r.model)), ['legacy-model']);
    const pin = (tier, io = 'out', owner = 'n:decision') => plain(M.routesFor(view, { type: 'pin', owner, tier, io }));
    assert.deepEqual(pin('small').map(r => r.model), ['legacy-model'], 'center segment focus traces its own tier');
    assert.deepEqual([pin('large'), pin('small', 'in'), pin('small', 'out', 'h:claude')], [[], [], []]);
  }
  // Missing single_route on a single_slot role stays unresolved and never falls
  // back to legacy routes; qualified nominal_tier supplies the tier size.
  const unresolved = node('decision', [edge('claude', 'harness'), Object.assign(edge('agy', 'harness'), { selector: 'small' })], {
    kind: 'role', size: 'small', depth: 2, single_slot: true, nominal_tier: '@lead.medium',
    routes: [{ size: 'small', harness: 'claude', model: 'legacy-model', token: 'decision:small' }]
  });
  const singleView = { max_hops: 8, nodes: [unresolved] };
  assert.equal(M.nodeIsSingleSource(unresolved), true);
  assert.equal(M.resolvedSingleRoute(unresolved), null);
  assert.equal(M.singleSourceTier(unresolved), 'medium');
  assert.equal(M.primaryRoute(unresolved), null, 'absent single_route is not replaced by a legacy route');
  assert.deepEqual(plain(M.routesFor(singleView, { type: 'node', name: 'decision' })), []);
  assert.deepEqual(plain(M.nodePortSpec(singleView, unresolved)), { input: 0, output: 1, singleIn: false, singleOut: true });
  assert.deepEqual(plain(M.sourcePinState(singleView, unresolved)), { single: true });
  const lanes = M.wirePlan(singleView, unresolved).lanes;
  assert.equal(lanes.length, 1, 'legacy size edges do not add second lanes');
  assert.equal(lanes[0].kind, 'single');
  assert.equal(lanes[0].sourcePin, 'single');
  assert.equal(lanes[0].sourceTier, 'medium');
  assert.equal(lanes[0].targetTier, 'medium');
  assert.equal(lanes[0].edge.selector, '*');
  // Any role name is single-source when the DTO says so; no role table is inferred.
  const customRoute = { token: 'custom-role:xlarge', size: 'xlarge', resolved: 'xlarge', harness: 'agy', model: 'custom-model' };
  const custom = node('custom-role', [edge('agy', 'harness')], {
    kind: 'role', size: 'small', single_slot: true, nominal_tier: 'xlarge', single_route: customRoute
  });
  const customView = { max_hops: 8, nodes: [custom] };
  assert.equal(M.nodeIsSingleSource(custom), true);
  assert.equal(M.singleSourceTier(custom), 'xlarge');
  assert.equal(M.resolvedSingleRoute(custom), customRoute);
  assert.equal(M.primaryRoute(custom), customRoute);
  assert.deepEqual(plain(M.routesFor(customView, { type: 'node', name: 'custom-role' }).map(r => r.model)), ['custom-model']);
  // Route error evidence is exposed verbatim; error routes never contribute a
  // nominal size when nominal_tier is absent.
  const errored = node('compaction-summary', [edge('codex', 'harness')], {
    kind: 'role', size: 'large', single_slot: true, nominal_tier: 'small',
    single_route: { token: 'compaction-summary:small', size: 'small', error: 'parse boom' }
  });
  const erroredView = { max_hops: 8, nodes: [errored] };
  assert.equal(M.resolvedSingleRoute(errored).error, 'parse boom');
  assert.equal(M.singleSourceTier(errored), 'small');
  assert.equal(M.destOfNode(erroredView, errored), 'other');
  const errorOnly = node('compaction-summary', [edge('codex', 'harness')], {
    kind: 'role', size: 'large', single_slot: true,
    single_route: { token: 'compaction-summary:small', size: 'small', error: 'parse boom' }
  });
  assert.equal(M.singleSourceTier(errorOnly), 'large', 'error route size is not trusted as nominal');
});

test('normalize preserves legacy non-* selectors on single-source roles and trims only default star overrides', () => {
  const view = { max_hops: 8, nodes: [node('decision', [], {
    kind: 'role', size: 'small', single_slot: true, nominal_tier: 'small', defaults: { '*': 'codex.*' }
  })] };
  const routing = { nodes: { decision: { '*': 'codex.*', small: 'agy.large', medium: 'claude.*' } } };
  M.normalize(view, routing);
  assert.deepEqual(plain(routing), { nodes: { decision: { small: 'agy.large', medium: 'claude.*' } } });
  const customStar = { nodes: { decision: { '*': 'agy.*', small: 'claude.large' } } };
  M.normalize(view, customStar);
  assert.deepEqual(plain(customStar), { nodes: { decision: { '*': 'agy.*', small: 'claude.large' } } });
});
