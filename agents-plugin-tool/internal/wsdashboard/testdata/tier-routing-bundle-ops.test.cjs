const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { createFakeDOM, readAsset } = require('../frontend-fake-dom.testutil.js');
const Pins = require('../../../frontend/src/tier-pins.ts');
const window = { WsTierPins: Pins };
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
  vm.runInNewContext(readAsset('dashboard-settings-tiers-model-reach.js'), { window: withModel });
  vm.runInNewContext(readAsset('dashboard-settings-tiers-model.js'), { window: withModel });
  vm.runInNewContext(readAsset('dashboard-settings-tiers-bundle-ops.js'), { window: withModel });
  eq(withModel.WsTierBundleOps.SIZES, O.SIZES);
});

test('insert shifts the rows in between in both directions and never swaps', () => {
  const input = slots(), before = plain(input);
  const { small, large, xlarge } = input;
  eq(O.insert(input, 'small', 'large'), { small: null, medium: large, large: small, xlarge });
  eq(O.insert(input, 'xlarge', 'small'), { small: xlarge, medium: small, large: null, xlarge: large });
  eq(O.insert(input, 'small', 'medium'), { small: null, medium: small, large, xlarge });
  eq(O.insert(input, 'medium', 'xlarge'), { small, medium: large, large: xlarge, xlarge: null }, 'an unset row moves as a gap');
  for (const [from, to] of [['bad', 'small'], ['small', 'bad'], ['small', 'small']]) eq(O.insert(input, from, to), input);
  eq(O.insert(null, 'small', 'large'), O.emptySlots());
  const moved = O.insert(input, 'small', 'large');
  moved.large.model = 'changed';
  eq(input, before);
});

test('permute moves a sparse tier badge map by the same rule as the slots', () => {
  const badges = { small: { mode: 'harness' }, xlarge: { mode: 'custom', color: '#1d7348' } };
  const before = plain(badges);
  const down = O.permute(badges, 'small', 'xlarge');
  eq(down, { large: badges.xlarge, xlarge: badges.small });
  eq(O.permute(down, 'xlarge', 'small'), badges, 'the opposite move restores the map');
  eq(O.permute(badges, 'medium', 'small'), { medium: badges.small, xlarge: badges.xlarge });
  eq(O.permute(null, 'small', 'large'), {});
  down.xlarge.mode = 'changed';
  eq(badges, before);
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

test('reserved pin names are refused unless an existing bundle keeps its name', () => {
  const reserved = Pins.PIN_PREFIX + 'mine';
  const base = { isNew: true, draftName: reserved, mode: 'single', single: slot() };
  assert.equal(O.validate(base, {}).nameErrorCode, 'reserved_prefix');
  assert.equal(O.validate(base, { nodeNames: [reserved] }).nameErrorCode, 'reserved_prefix', 'reported before a name collision');
  assert.equal(O.validate({ ...base, isNew: false, originalName: 'plain' }, {}).nameErrorCode, 'reserved_prefix');
  assert.equal(O.validate({ ...base, isNew: false, originalName: reserved }, { bundleNames: [reserved] }).ok, true);
  assert.equal(O.validate({ ...base, isNew: false, originalName: reserved, draftName: 'plain' }, { bundleNames: [reserved] }).ok, true);
  const proposed = O.cloneName(reserved);
  assert.equal(proposed.startsWith(Pins.PIN_PREFIX), false);
  assert.equal(O.validate({ ...base, draftName: proposed }, {}).ok, true);
  assert.notEqual(O.cloneName(reserved, [proposed]), proposed);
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
