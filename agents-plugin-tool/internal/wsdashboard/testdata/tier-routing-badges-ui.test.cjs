'use strict';

// Custom Global bundle badges in the settings tier routing editor: the modal
// badge editor, page-draft staging (undo / discard / rename / delete), the
// save body, and canonical span.hb painting on the matrix and modal.
const test = require('node:test');
const assert = require('node:assert/strict');
const { mountEditor, selectNode, tick } = require('./tier-routing-ui-harness.cjs');
const BB = require('../../../frontend/src/bundle-badge.ts');

const plain = value => JSON.parse(JSON.stringify(value));
const single = (model = 'model-a') => ({harness: 'codex', model, effort: 'high'});
const modal = f => {
  const dialog = f.card.querySelector('dialog.bm-dialog[open]');
  assert.ok(dialog, 'bundle dialog is open');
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
const saveRouting = async f => {
  const button = f.card.querySelector('.tr-save');
  assert.equal(button.disabled, false, 'save enabled');
  button.click();
  await tick();
  await tick();
  return f.saves[f.saves.length - 1];
};
const rowBadge = (f, name) => f.card.querySelector('[data-bundle-row="' + name + '"] .hb');
const assertPainted = (span, slug, badge, harness = 'codex') => {
  assert.ok(span, 'span.hb exists');
  assert.ok(span.className.split(' ').includes('hb'));
  assert.equal(span.getAttribute('data-h'), harness, 'data-h keeps the actual harness');
  assert.equal(span.getAttribute('data-tier-bundle'), slug);
  assert.equal(span.getAttribute('data-hb-text'), badge.text);
  assert.equal(span.style.getPropertyValue('--hb-bg'), badge.color);
  assert.equal(span.style.getPropertyValue('--hb-fg'), BB.foreground(badge.color));
  assert.equal(span.getAttribute('title'), slug + ' bundle · runs on ' + harness);
};
const assertDefault = (span, harness = 'codex') => {
  assert.ok(span, 'span.hb exists');
  assert.equal(span.getAttribute('data-h'), harness);
  assert.equal(span.getAttribute('data-hb-text'), null);
  assert.equal(span.getAttribute('data-tier-bundle'), null);
  assert.equal(span.style.getPropertyValue('--hb-bg'), '');
};

test('seeded Global badge paints the matrix and the modal preview on canonical span.hb', async () => {
  const f = await mountEditor({badges: {a: {text: 'Ax', color: '#2457c5'}, gone: {text: 'GG', color: '#c0262d'}},
    storedGlobal: {bundles: {a: single(), b: single()}}});
  assert.deepEqual(plain(f.state.scopes.global.badges), {a: {text: 'Ax', color: '#2457c5'}}, 'a badge without its bundle is not drafted');
  assertPainted(rowBadge(f, 'a'), 'a', {text: 'Ax', color: '#2457c5'});
  assertDefault(rowBadge(f, 'b'));
  const d = openBundle(f, 'a');
  const editor = d.querySelector('.bm-badge');
  assert.ok(editor, 'Global modal shows the badge editor');
  assert.equal(d.querySelector('.bm-badge-text').value, 'Ax');
  assert.equal(d.querySelector('.bm-badge-hex').value, '#2457c5');
  assert.equal(d.querySelector('.bm-badge-picker').value, '#2457c5');
  assert.equal(d.querySelectorAll('.bm-badge-swatch').length, 8);
  assert.equal(d.querySelector('.bm-badge-swatch[data-color="#2457c5"]').getAttribute('aria-pressed'), 'true');
  assertPainted(d.querySelector('.bm-badge-preview'), 'a', {text: 'Ax', color: '#2457c5'});
  assert.equal(d.querySelector('.bm-badge-reset').disabled, false);
  d.querySelector('.bm-cancel-btn').click();
  assert.equal(f.saves.length, 0);
  assert.equal(f.card.querySelector('.tr-save').disabled, true, 'stale badge for a missing bundle alone is not a draft edit');
});

test('inline validation blocks Apply; presets, picker and hex stay in sync', async () => {
  const f = await mountEditor({badges: {}, storedGlobal: {bundles: {'deep-review': single()}}});
  const d = openBundle(f, 'deep-review');
  assert.equal(d.querySelector('.bm-badge-reset').disabled, true, 'no badge yet');
  assertDefault(d.querySelector('.bm-badge-preview'));
  // A preset turns the badge on and suggests the initials of the slug.
  d.querySelector('.bm-badge-swatch[data-color="#1d7348"]').click();
  assert.equal(d.querySelector('.bm-badge-text').value, 'DR');
  assert.equal(d.querySelector('.bm-badge-hex').value, '#1d7348');
  assert.equal(d.querySelector('.bm-badge-picker').value, '#1d7348');
  assert.equal(d.querySelector('.bm-badge-swatch[data-color="#1d7348"]').getAttribute('aria-pressed'), 'true');
  assertPainted(d.querySelector('.bm-badge-preview'), 'deep-review', {text: 'DR', color: '#1d7348'});
  for (const bad of ['A', 'ABC', ' A', '', '한글', 'A-']) {
    change(d.querySelector('.bm-badge-text'), bad);
    assert.equal(d.querySelector('.bm-apply-btn').disabled, true, 'text ' + JSON.stringify(bad));
    assert.equal(d.querySelector('.bm-badge-err').hidden, false);
    assert.match(d.querySelector('.bm-badge-err').textContent, /exactly 2 letters or digits/);
    assert.ok(d.querySelector('.bm-badge-text').classList.contains('is-invalid'));
    assertDefault(d.querySelector('.bm-badge-preview'));
  }
  change(d.querySelector('.bm-badge-text'), 'q7');
  assert.equal(d.querySelector('.bm-badge-err').hidden, true);
  for (const bad of ['#12345', 'blue', '#GGGGGG']) {
    change(d.querySelector('.bm-badge-hex'), bad);
    assert.equal(d.querySelector('.bm-apply-btn').disabled, true, 'hex ' + bad);
    assert.match(d.querySelector('.bm-badge-err').textContent, /#RRGGBB/);
    assert.ok(d.querySelector('.bm-badge-hex').classList.contains('is-invalid'));
  }
  change(d.querySelector('.bm-badge-hex'), '6A4FC4');
  assert.equal(d.querySelector('.bm-badge-picker').value, '#6a4fc4', 'bare hex is accepted and syncs the picker');
  assert.equal(d.querySelector('.bm-badge-swatch[data-color="#6a4fc4"]').getAttribute('aria-pressed'), 'true');
  change(d.querySelector('.bm-badge-picker'), '#123abc');
  assert.equal(d.querySelector('.bm-badge-hex').value, '#123abc');
  assertPainted(d.querySelector('.bm-badge-preview'), 'deep-review', {text: 'q7', color: '#123abc'});
  assert.equal(d.querySelector('.bm-badge-preview').style.getPropertyValue('--hb-fg'), '#ffffff');
  assert.deepEqual(plain(f.state.scopes.global.badges), {}, 'typing stays in the modal');
  await applyBundle(f);
  assert.deepEqual(plain(f.state.scopes.global.badges), {'deep-review': {text: 'q7', color: '#123abc'}});
  assertPainted(rowBadge(f, 'deep-review'), 'deep-review', {text: 'q7', color: '#123abc'});
  const request = await saveRouting(f);
  assert.deepEqual(request.badges, {'deep-review': {text: 'q7', color: '#123abc'}});
  assert.equal(request.scope, 'global');
  assert.deepEqual(plain(f.storedBadges()), {'deep-review': {text: 'q7', color: '#123abc'}});
  assert.deepEqual(plain(f.state.scopes.global.savedBadges), {'deep-review': {text: 'q7', color: '#123abc'}}, 'reload reseeds');
  assert.equal(f.card.querySelector('.tr-save').disabled, true);
});

test('badge-only Apply is one undo step; Undo and Discard restore the badges', async () => {
  const f = await mountEditor({badges: {a: {text: 'AA', color: '#c0262d'}}, storedGlobal: {bundles: {a: single()}}});
  const s = f.state.scopes.global;
  openBundle(f, 'a');
  change(modal(f).querySelector('.bm-badge-text'), 'ZZ');
  await applyBundle(f);
  assert.equal(s.undo.length, 1);
  assert.deepEqual(plain(s.badges), {a: {text: 'ZZ', color: '#c0262d'}});
  assert.equal(f.card.querySelector('.tr-save').disabled, false, 'badge edit dirties the page');
  f.card.querySelector('.tr-undo').click();
  await tick();
  assert.deepEqual(plain(s.badges), {a: {text: 'AA', color: '#c0262d'}});
  assert.equal(f.card.querySelector('.tr-save').disabled, true);
  openBundle(f, 'a');
  modal(f).querySelector('.bm-badge-reset').click();
  assert.equal(modal(f).querySelector('.bm-badge-text').value, '');
  assertDefault(modal(f).querySelector('.bm-badge-preview'));
  await applyBundle(f);
  assert.deepEqual(plain(s.badges), {});
  assertDefault(rowBadge(f, 'a'));
  f.card.querySelector('.tr-discard').click();
  await tick();
  assert.deepEqual(plain(s.badges), {a: {text: 'AA', color: '#c0262d'}});
  assertPainted(rowBadge(f, 'a'), 'a', {text: 'AA', color: '#c0262d'});
  openBundle(f, 'a');
  modal(f).querySelector('.bm-badge-reset').click();
  await applyBundle(f);
  const request = await saveRouting(f);
  assert.deepEqual(request.badges, {}, 'removing the last badge sends an empty map');
  assert.deepEqual(plain(f.storedBadges()), {});
});

test('rename moves the badge with the bundle and the save leaves the move to the daemon', async () => {
  const f = await mountEditor({badges: {a: {text: 'AA', color: '#0e7a83'}, keep: {text: 'KP', color: '#9a3a73'}},
    storedGlobal: {bundles: {a: single(), keep: single()}, nodes: {review: {'*': 'a'}}}});
  openBundle(f, 'a');
  rename(f, 'b');
  assertPainted(modal(f).querySelector('.bm-badge-preview'), 'b', {text: 'AA', color: '#0e7a83'});
  await applyBundle(f);
  const s = f.state.scopes.global;
  assert.deepEqual(plain(s.badges), {b: {text: 'AA', color: '#0e7a83'}, keep: {text: 'KP', color: '#9a3a73'}});
  assertPainted(rowBadge(f, 'b'), 'b', {text: 'AA', color: '#0e7a83'});
  const request = await saveRouting(f);
  assert.deepEqual(request.bundle_rename, {from: 'a', to: 'b'});
  assert.equal(Object.hasOwn(request, 'badges'), false, 'unchanged badges ride the server-side rename sync');
  assert.deepEqual(plain(f.storedBadges()), {b: {text: 'AA', color: '#0e7a83'}, keep: {text: 'KP', color: '#9a3a73'}});
  assert.deepEqual(plain(s.savedBadges), plain(f.storedBadges()));
});

test('rename plus recolor sends the post-rename map in one save', async () => {
  const f = await mountEditor({badges: {a: {text: 'AA', color: '#0e7a83'}}, storedGlobal: {bundles: {a: single()}}});
  openBundle(f, 'a');
  rename(f, 'b');
  modal(f).querySelector('.bm-badge-swatch[data-color="#d95d16"]').click();
  await applyBundle(f);
  const request = await saveRouting(f);
  assert.deepEqual(request.bundle_rename, {from: 'a', to: 'b'});
  assert.deepEqual(request.badges, {b: {text: 'AA', color: '#d95d16'}});
});

test('deleting a bundle drops its badge from the draft; a new bundle can take one', async () => {
  const f = await mountEditor({badges: {a: {text: 'AA', color: '#c27a00'}, other: {text: 'OT', color: '#2457c5'}},
    storedGlobal: {bundles: {a: single(), other: single()}}});
  const s = f.state.scopes.global;
  openBundle(f, 'a');
  const del = modal(f).querySelector('.tr-delete');
  await tick();
  del._holdConfirm.confirm();
  await tick();
  assert.equal(s.cur.bundles.a, undefined);
  assert.deepEqual(plain(s.badges), {other: {text: 'OT', color: '#2457c5'}});
  f.card.querySelector('.addb').click();
  assert.ok(modal(f).querySelector('.bm-badge'), 'new Global bundles get the editor');
  rename(f, 'fresh-one');
  change(modal(f).querySelector('.tr-bundle-model'), 'new-model');
  change(modal(f).querySelector('.bm-badge-text'), 'F1');
  await applyBundle(f);
  assert.equal(s.badges.fresh, undefined);
  assert.deepEqual(plain(s.badges['fresh-one']), {text: 'F1', color: BB.PRESETS[0].color});
  const request = await saveRouting(f);
  assert.deepEqual(request.badges, {other: {text: 'OT', color: '#2457c5'}, 'fresh-one': {text: 'F1', color: BB.PRESETS[0].color}});
  assert.deepEqual(plain(f.storedBadges()), request.badges);
});

test('a delete alone is a routing change and the save leaves badge pruning to the daemon', async () => {
  const f = await mountEditor({badges: {a: {text: 'AA', color: '#c27a00'}}, storedGlobal: {bundles: {a: single(), other: single()}}});
  openBundle(f, 'a');
  await tick();
  modal(f).querySelector('.tr-delete')._holdConfirm.confirm();
  await tick();
  const request = await saveRouting(f);
  assert.equal(Object.hasOwn(request, 'badges'), false);
  assert.deepEqual(plain(f.storedBadges()), {});
});

test('Project scope shows no badge editor but projects Global badges by flat slug', async () => {
  const f = await mountEditor({scope: 'project', badges: {a: {text: 'AA', color: '#6a4fc4'}},
    storedGlobal: {bundles: {a: single(), b: single()}}});
  assert.deepEqual(plain(f.state.scopes.global.badges), {a: {text: 'AA', color: '#6a4fc4'}});
  const span = rowBadge(f, 'a');
  assertPainted(span, 'a', {text: 'AA', color: '#6a4fc4'});
  assertDefault(rowBadge(f, 'b'));
  const opener = f.card.querySelector('[data-bundle-row="a"] .bm-name-btn');
  if (opener) {
    opener.click();
    const d = f.card.querySelector('dialog.bm-dialog[open]');
    if (d) assert.equal(d.querySelector('.bm-badge'), null, 'project modal has no editor');
  }
  assert.equal(f.card.querySelector('.bm-badge'), null);
  assert.equal(f.saves.length, 0);
});

// A native <option> cannot hold a span, so every bundle reference <select>
// carries one span.hb beside it for the selected bundle's Global badge.
const refBadge = (root, sel) => {
  const span = root.querySelector(sel);
  assert.ok(span, 'carrier ' + sel);
  return span;
};
// The carrier is the element right after the select (indices, not elements:
// a failed equal on fake DOM nodes would render their whole circular tree).
const follows = (span, select) => {
  const kids = span.parentNode.children;
  assert.equal(kids.indexOf(span) - kids.indexOf(select), 1, 'the carrier sits right beside the reference select');
};
const assertHiddenRef = span => {
  assert.equal(span.hidden, true, 'carrier hides without a custom badge');
  assert.equal(span.getAttribute('data-hb-text'), null);
  assert.equal(span.getAttribute('data-tier-bundle'), null);
};

test('bundle reference selects, the group form and bundle terminals carry the Global badge from the draft', async () => {
  const ax = {text: 'Ax', color: '#2457c5'};
  const f = await mountEditor({badges: {a: ax}, storedGlobal: {bundles: {a: single(), b: single()}, nodes: {review: {'*': 'a'}}}});
  const term = refBadge(f.card, '.term.bundle[data-bundle="a"] .tr-ref-badge');
  assert.equal(term.hidden, false);
  assertPainted(term, 'a', ax);
  assertHiddenRef(refBadge(f.card, '.term.bundle[data-bundle="b"] .tr-ref-badge'));
  selectNode(f.card, 'review');
  const row = () => f.card.querySelector('[data-tier-inspector] .prow');
  let span = refBadge(row(), '.tr-ref-badge');
  assert.equal(span.hidden, false);
  assertPainted(span, 'a', ax);
  follows(span, row().querySelector('select'));
  change(row().querySelector('select'), 'bundle:b');
  await tick();
  assertHiddenRef(refBadge(row(), '.tr-ref-badge'));
  change(row().querySelector('select'), 'harness:codex');
  await tick();
  assertHiddenRef(refBadge(row(), '.tr-ref-badge'));
  change(row().querySelector('select'), 'bundle:b');
  await tick();
  // A staged (unsaved) badge edit on b shows beside the reference at once.
  const d = openBundle(f, 'b');
  d.querySelector('.bm-badge-swatch[data-color="#1d7348"]').click();
  change(d.querySelector('.bm-badge-text'), 'Bx');
  await applyBundle(f);
  selectNode(f.card, 'review');
  span = refBadge(row(), '.tr-ref-badge');
  assert.equal(span.hidden, false);
  assertPainted(span, 'b', {text: 'Bx', color: '#1d7348'});
  assert.equal(f.saves.length, 0, 'nothing written before Save');
  // The new-group form's target select carries the same span.
  f.card.querySelector('.tr-add-group').click();
  const form = f.card.querySelector('.grp-form');
  const target = form.querySelector('.grp-target');
  const groupSpan = refBadge(form, '.tr-ref-badge');
  assertHiddenRef(groupSpan);
  change(target, target.options.find(o => o.textContent === 'a').value);
  assert.equal(groupSpan.hidden, false);
  assertPainted(groupSpan, 'a', ax);
  change(target, '');
  assertHiddenRef(groupSpan);
});

test('Project bare rows carry the Global badge of the selected bundle by flat slug', async () => {
  const ax = {text: 'Ax', color: '#2457c5'};
  const f = await mountEditor({scope: 'project', badges: {a: ax}, storedGlobal: {bundles: {a: single()}}, storedProject: {bare: {small: 'a'}}});
  const span = refBadge(f.card, '[data-bare="small"] .tr-ref-badge');
  assert.equal(span.hidden, false);
  assertPainted(span, 'a', ax);
  follows(span, f.card.querySelector('[data-bare="small"] .bsel'));
  assertHiddenRef(refBadge(f.card, '[data-bare="medium"] .tr-ref-badge'));
  change(f.card.querySelector('[data-bare="small"] .bsel'), 'codex.small');
  await tick();
  assertHiddenRef(refBadge(f.card, '[data-bare="small"] .tr-ref-badge'));
});

test('without the shared badge module the editor hides and spans keep their harness badge', async () => {
  const f = await mountEditor({storedGlobal: {bundles: {a: single()}}});
  assert.equal(f.win.WsBundleBadge, undefined);
  assertDefault(rowBadge(f, 'a'));
  const d = openBundle(f, 'a');
  assert.equal(d.querySelector('.bm-badge'), null);
  change(d.querySelector('.tr-bundle-model'), 'changed');
  await applyBundle(f);
  const request = await saveRouting(f);
  assert.equal(Object.hasOwn(request, 'badges'), false);
});

test('read-only Global editor never mounts the badge editor', async () => {
  const f = await mountEditor({editable: false, badges: {a: {text: 'AA', color: '#2457c5'}}, storedGlobal: {bundles: {a: single()}}});
  assertPainted(rowBadge(f, 'a'), 'a', {text: 'AA', color: '#2457c5'});
  const opener = f.card.querySelector('[data-bundle-row="a"] .bm-name-btn');
  if (opener) opener.click();
  assert.equal(f.card.querySelector('.bm-badge'), null);
});

test('suggested text uses slug initials and presets meet AA against their foreground', async () => {
  const f = await mountEditor({badges: {}, storedGlobal: {bundles: {a: single()}}});
  const TB = f.win.WsTierBadges;
  assert.equal(TB.suggest('deep-review'), 'DR');
  assert.equal(TB.suggest('opus'), 'Op');
  assert.equal(TB.suggest('x'), '');
  assert.equal(BB.PRESETS.length, 8);
  for (const p of BB.PRESETS) assert.ok(BB.contrastRatio(p.color, BB.foreground(p.color)) >= 4.5, p.id);
});
