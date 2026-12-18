// Pure-model checks for the Tier Routing editor: drop validity, cycle and hop
// refusal, pointer storage, default normalization, and the staged diff count.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const source = fs.readFileSync(path.join(__dirname, '..', 'assets', 'dashboard-settings-tiers-model.js'), 'utf8');
const sandbox = {};
sandbox.window = { wsT: (key, ...args) => key + (args.length ? ':' + args.join('|') : '') };
vm.createContext(sandbox);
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
  assert.equal(fallbackMatrix.querySelector('.bm-count').textContent, '3');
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
