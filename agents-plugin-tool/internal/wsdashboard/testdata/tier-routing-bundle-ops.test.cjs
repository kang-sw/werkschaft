const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { createFakeDOM, readAsset } = require('../frontend-fake-dom.testutil.js');
const window = {};
vm.runInNewContext(readAsset('dashboard-settings-tiers-bundle-ops.js'), { window });
const O = window.WsTierBundleOps;
const plain = v => JSON.parse(JSON.stringify(v));
const eq = (a, b) => assert.deepEqual(plain(a), plain(b));
const slot = (model = 'm', effort = '') => ({ harness: 'claude', provider: '', model, effort });
const slots = () => ({ small: slot('s', 'low'), medium: null, large: slot('l', 'high'), xlarge: slot('x', 'retired') });

test('standalone defaults and both persisted shapes round trip without extra fields', () => {
  eq(O.SIZES, ['small', 'medium', 'large', 'xlarge']);
  assert.equal(O.isMulti({ slots: {} }), true);
  assert.equal(O.isMulti({}), false);
  assert.equal(O.cleanSlot(null), null);
  eq(O.fromPersisted(null), O.toMulti(null));
  for (const harness of ['claude', 'werk']) for (const provider of [' p ', ' ']) for (const effort of [' high ', ' ']) {
    const input = { harness: ' ' + harness + ' ', model: ' m ', provider, effort };
    const expected = { harness, model: 'm' };
    if (harness === 'werk' && provider.trim()) expected.provider = 'p';
    if (effort.trim()) expected.effort = 'high';
    eq(O.toPersisted(O.fromPersisted(input)), expected);
    eq(O.toPersisted(O.fromPersisted({ slots: { large: input } })), { slots: { large: expected } });
  }
  const single = O.fromPersisted(slot());
  eq(O.toSingle(O.toMulti(single)).single, single.single);
  eq(O.toPersisted({ single: slot() }), { harness: 'claude', model: 'm' });
  const withModel = {};
  vm.runInNewContext(readAsset('dashboard-settings-tiers-model.js'), { window: withModel });
  vm.runInNewContext(readAsset('dashboard-settings-tiers-bundle-ops.js'), { window: withModel });
  eq(withModel.WsTierBundleOps.SIZES, O.SIZES);
});

test('swap and copy move in every direction with isolated clones and invalid no-ops', () => {
  const input = slots(), before = plain(input);
  eq(O.swap(input, 'small', 'large').small, input.large);
  const moved = O.swap(input, 'small', 'medium');
  assert.equal(moved.small, null);
  eq(moved.medium, input.small);
  for (const [from, to] of [['small', 'large'], ['large', 'small'], ['small', 'xlarge']]) {
    const copy = O.copyTo(input, from, to);
    eq(copy[to], input[from]);
    copy[to].model = 'changed';
    eq(input, before);
    assert.notEqual(copy[to], copy[from]);
  }
  for (const result of [O.swap(input, 'bad', 'small'), O.swap(input, 'small', 'small'), O.copyTo(input, 'medium', 'small'), O.copyTo(input, 'small', 'bad'), O.copyTo(input, 'small', 'small')]) eq(result, input);
  moved.medium.model = 'changed';
  eq(input, before);
});

test('fill models preserves only supported target effort; fill effort reaches unset tiers', () => {
  const input = slots(), before = plain(input);
  const out = O.fillAll(input, 'small', { supportedEfforts: ['high'], withEffort: false });
  assert.equal(out.large.effort, 'high');
  assert.equal(out.xlarge.effort, '');
  assert.equal(out.medium.effort, '');
  O.SIZES.forEach(s => assert.equal(out[s].model, 's'));
  const all = O.fillAll(input, 'small', { withEffort: true });
  O.SIZES.forEach(s => eq(all[s], input.small));
  all.medium.model = 'other';
  assert.equal(all.large.model, 's');
  assert.equal(O.fillAll(input, 'small').large.effort, '');
  eq(O.fillAll(input, 'medium'), input);
  eq(input, before);
});

test('clear, nearest distance, lower-index ties and mode switch selection', () => {
  const input = slots();
  assert.equal(O.clear(input, 'small').small, null);
  assert.ok(input.small);
  assert.equal(O.nearestConfigured(input, 'medium'), 'small');
  assert.equal(O.nearestConfigured({ small: slot(), xlarge: slot() }, 'large'), 'xlarge');
  assert.equal(O.nearestConfigured({}, 'large'), '');
  assert.equal(O.nearestConfigured({ large: slot() }, 'large'), '');
  eq(O.toMulti({ single: slot('seed') }).slots.large, slot('seed'));
  assert.equal(O.toMulti(null, 'codex').slots.large.harness, 'codex');
  eq(O.toSingle({ slots: input }, 'small').single, input.small);
  eq(O.toSingle({ slots: { xlarge: slot('only') } }).single, slot('only'));
  eq(O.toSingle({ slots: input }).single, input.large);
  eq(O.toSingle({ slots: { small: slot('first'), xlarge: slot() } }).single, slot('first'));
  eq(O.toSingle({ slots: {} }).single, { harness: '', provider: '', model: '', effort: '' });
  eq(O.toSingle(null).slots, O.emptySlots());
  assert.equal(O.defaultKeepTier({}), '');
});

test('clone names accept sets, arrays, maps and predicates including pending from', () => {
  assert.equal(O.cloneName(' a '), 'a-copy');
  assert.equal(O.cloneName(''), 'bundle-copy');
  for (const taken of [new Set(['a-copy', 'a-copy-2']), ['a-copy', 'a-copy-2'], { 'a-copy': true, 'a-copy-2': true }, name => ['a-copy', 'a-copy-2'].includes(name)]) {
    assert.equal(O.cloneName('a', taken), 'a-copy-3');
  }
  const pending = { from: 'a-copy', to: 'b' };
  assert.equal(O.cloneName('a', [pending.from]), 'a-copy-2');
});

test('validation name precedence, rename reservations and slot errors', () => {
  const base = { isNew: true, draftName: 'fresh', mode: 'single', single: slot() };
  const ctx = { nodeNames: new Set(['node']), bundleNames: ['taken'], savedBundleNames: { saved: true }, pendingRename: { from: 'old', to: 'new' } };
  for (const [draftName, expected] of [['', 'empty'], ['Bad!', 'slug'], ['large', 'reserved'], ['node', 'taken_node'], ['taken', 'taken_bundle'], ['old', 'pending_rename_from_taken']]) {
    assert.equal(O.validate({ ...base, draftName }, ctx).nameErrorCode, expected);
  }
  assert.equal(O.validate({ ...base, draftName: 'custom' }, { reservedTiers: ['CuStOm'] }).nameErrorCode, 'reserved');
  assert.equal(O.validate({ ...base, isNew: false, originalName: 'other', draftName: 'old' }, ctx).nameErrorCode, 'pending_rename_from_taken');
  assert.equal(O.validate({ ...base, isNew: false, originalName: 'new', draftName: 'old' }, ctx).ok, true);
  assert.equal(O.validate({ ...base, isNew: false, originalName: 'saved' }, ctx).nameErrorCode, 'pending_rename_conflict');
  assert.equal(O.validate({ ...base, isNew: false, originalName: 'draft' }, ctx).ok, true);
  assert.equal(O.validate({ ...base, single: null }).slotErrors['*'], 'missing_harness');
  assert.equal(O.validate({ ...base, single: slot(' ') }).slotErrors['*'], 'missing_model');
  const multi = { ...base, mode: 'multi', slots: { small: {}, large: { harness: 'codex' } } };
  eq(O.validate(multi).slotErrors, { small: 'missing_harness', large: 'missing_model' });
  assert.equal(O.validate({ ...multi, slots: {} }).generalErrorCode, 'no_slots');
  assert.equal(O.validate(multi).ok, false);
});

test('staged renames collapse, revert, delete and invert all global references for save', () => {
  const pending = O.applyRenameState(null, { originalName: 'a', finalName: 'b', savedBundleNames: ['a'] });
  eq(pending, { from: 'a', to: 'b' });
  eq(O.applyRenameState(pending, { originalName: 'b', finalName: 'c' }), { from: 'a', to: 'c' });
  assert.equal(O.applyRenameState(pending, { originalName: 'b', finalName: 'a' }), null);
  eq(O.applyRenameState(pending, { originalName: 'draft', finalName: 'other' }), pending);
  eq(O.applyRenameState(pending, { originalName: 'b', finalName: 'b' }), pending);
  assert.equal(O.dropRenameOnDelete(pending, 'b'), null);
  eq(O.dropRenameOnDelete(pending, 'other'), pending);
  const routing = { bundles: { a: slot() }, nodes: { n: { '*': 'a', small: 'a:*', large: 'a:large', medium: 'a-extra' } }, bare: { small: 'a', large: 'a:large' } };
  const before = plain(routing);
  const rewritten = O.rewriteBundleRefs(routing, 'a', 'b');
  eq(rewritten.nodes.n, { '*': 'b', small: 'b:*', large: 'b:large', medium: 'a-extra' });
  eq(rewritten.bare, { small: 'b', large: 'b:large' });
  const renamed = O.applyRenameToRouting(routing, 'a', 'b');
  assert.equal(renamed.bundles.a, undefined);
  eq(renamed.bundles.b, slot());
  eq(O.invertForSave(renamed, pending), routing);
  eq(routing, before);
  assert.equal(O.invertForSave(routing, null), routing);
  const noop = O.rewriteBundleRefs(routing, 'a', 'a');
  eq(noop, routing);
  assert.notEqual(noop, routing);
});

test('combobox popup minimum defaults to 176, accepts 380 and clamps to viewport', () => {
  const { doc } = createFakeDOM();
  const proto = Object.getPrototypeOf(doc.body);
  proto.insertBefore = function (node, ref) {
    if (node.parentNode) node.remove();
    node.parentNode = this;
    const i = ref ? this.childNodes.indexOf(ref) : -1;
    if (i < 0) this.childNodes.push(node); else this.childNodes.splice(i, 0, node);
    return node;
  };
  proto.removeChild = function (node) { node.remove(); return node; };
  proto.getBoundingClientRect = () => ({ left: 10, top: 10, bottom: 42, width: 120, height: 32 });
  const win = { innerWidth: 1024, innerHeight: 768, wsT: k => k, addEventListener() {}, removeEventListener() {} };
  doc.defaultView = win;
  vm.runInNewContext(readAsset('dashboard-settings-combobox.js'), { window: win, document: doc });
  for (const [minimum, viewport, expected] of [[undefined, 1024, 176], [380, 1024, 380], [380, 300, 284], [0, 1024, 176]]) {
    win.innerWidth = viewport;
    const input = doc.createElement('input');
    doc.body.append(input);
    const ctrl = win.WsSettingsCombobox.attach(input, { popupMinWidth: minimum, getOptions: () => [{ id: 'm' }] });
    ctrl.button.click();
    assert.equal(ctrl.popup.style.width, expected + 'px');
    ctrl.close();
  }
});
