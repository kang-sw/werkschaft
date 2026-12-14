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
const multi = (slots = {}) => ({slots});
const slotRow = (d, size) => d.querySelector('[data-editor-row="' + size + '"]');
const slotCellBadge = (f, name, colIdx) => {
  const tds = f.card.querySelectorAll('[data-bundle-row="' + name + '"] td');
  return tds[colIdx] ? tds[colIdx].querySelector('.hb') : null;
};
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
const assertPainted = (span, slug, badge, harness = 'codex', tier = null, titleHarness = harness) => {
  assert.ok(span, 'span.hb exists');
  assert.ok(span.className.split(' ').includes('hb'));
  assert.equal(span.getAttribute('data-h'), harness, 'data-h keeps the actual harness');
  assert.equal(span.getAttribute('data-tier-bundle'), slug);
  assert.equal(span.getAttribute('data-tier-bundle-tier'), tier);
  assert.equal(span.getAttribute('data-hb-text'), badge.text);
  assert.equal(span.style.getPropertyValue('--hb-bg'), badge.color);
  assert.equal(span.style.getPropertyValue('--hb-fg'), BB.foreground(badge.color));
  assert.equal(span.getAttribute('title'), slug + ' bundle · runs on ' + titleHarness);
};
const assertDefault = (span, harness = 'codex') => {
  assert.ok(span, 'span.hb exists');
  assert.equal(span.getAttribute('data-h'), harness);
  assert.equal(span.getAttribute('data-hb-text'), null);
  assert.equal(span.getAttribute('data-tier-bundle'), null);
  assert.equal(span.getAttribute('data-tier-bundle-tier'), null);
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
  assertPainted(span, 'a', ax, 'codex', 'small');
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

test('multi-tier badge editor modes, live modal previews, and bundle-level inheritance', async () => {
  const bundleSlots = {
    small: {harness: 'codex', model: 'm-s'},
    medium: {harness: 'claude', model: 'm-m'},
    large: {harness: 'agy', model: 'm-l'}
  };
  const f = await mountEditor({
    badges: {m: {text: 'MB', color: '#2457c5'}},
    tierBadges: {
      m: {
        small: {mode: 'harness'},
        medium: {mode: 'custom', text: 'M2', color: '#1d7348'},
        xlarge: {mode: 'custom', text: 'XL', color: '#c0262d'}
      },
      gone: {small: {mode: 'harness'}}
    },
    storedGlobal: {bundles: {m: multi(bundleSlots)}}
  });
  const s = f.state.scopes.global;
  assert.deepEqual(plain(s.tierBadges), {
    m: {small: {mode: 'harness'}, medium: {mode: 'custom', text: 'M2', color: '#1d7348'}}
  }, 'prunes absent bundles and unconfigured xlarge slot on seed without dirtying');
  assert.equal(f.card.querySelector('.tr-save').disabled, true);

  const d = openBundle(f, 'm');
  assert.equal(slotRow(d, 'xlarge').querySelector('.bm-tier-badge-editor'), null, 'unset slot gets no tier badge editor');

  const smEd = slotRow(d, 'small').querySelector('.bm-tier-badge-editor');
  assert.equal(smEd.querySelector('.bm-tier-badge-mode').value, 'harness');
  assert.equal(smEd.querySelector('.bm-tier-badge-text').hidden, true);
  assert.equal(smEd.querySelector('.bm-tier-badge-color').hidden, true);
  assertDefault(smEd.querySelector('.bm-tier-badge-preview'), 'codex');

  const mdEd = slotRow(d, 'medium').querySelector('.bm-tier-badge-editor');
  assert.equal(mdEd.querySelector('.bm-tier-badge-mode').value, 'custom');
  assert.equal(mdEd.querySelector('.bm-tier-badge-text').hidden, false);
  assert.equal(mdEd.querySelector('.bm-tier-badge-text').value, 'M2');
  assert.equal(mdEd.querySelector('.bm-tier-badge-color').hidden, false);
  assert.equal(mdEd.querySelector('.bm-tier-badge-color').value, '#1d7348');
  assertPainted(mdEd.querySelector('.bm-tier-badge-preview'), 'm', {text: 'M2', color: '#1d7348'}, 'claude', 'medium');

  const lgEd = slotRow(d, 'large').querySelector('.bm-tier-badge-editor');
  assert.equal(lgEd.querySelector('.bm-tier-badge-mode').value, 'inherit');
  assert.equal(lgEd.querySelector('.bm-tier-badge-text').hidden, true);
  assertPainted(lgEd.querySelector('.bm-tier-badge-preview'), 'm', {text: 'MB', color: '#2457c5'}, 'agy', 'large');

  // Updating the bundle-level badge refreshes inherit slots live while leaving overrides intact.
  d.querySelector('.bm-badge-swatch[data-color="#9a3a73"]').click();
  assertPainted(lgEd.querySelector('.bm-tier-badge-preview'), 'm', {text: 'MB', color: '#9a3a73'}, 'agy', 'large');
  assertDefault(smEd.querySelector('.bm-tier-badge-preview'), 'codex');
  assertPainted(mdEd.querySelector('.bm-tier-badge-preview'), 'm', {text: 'M2', color: '#1d7348'}, 'claude', 'medium');

  // Switching small from harness -> custom -> inherit updates preview and control visibility live.
  change(smEd.querySelector('.bm-tier-badge-mode'), 'custom');
  assert.equal(smEd.querySelector('.bm-tier-badge-text').hidden, false);
  change(smEd.querySelector('.bm-tier-badge-text'), 'S9');
  change(smEd.querySelector('.bm-tier-badge-color'), '#0e7a83');
  assertPainted(smEd.querySelector('.bm-tier-badge-preview'), 'm', {text: 'S9', color: '#0e7a83'}, 'codex', 'small');
  change(smEd.querySelector('.bm-tier-badge-mode'), 'inherit');
  assert.equal(smEd.querySelector('.bm-tier-badge-text').hidden, true);
  assertPainted(smEd.querySelector('.bm-tier-badge-preview'), 'm', {text: 'MB', color: '#9a3a73'}, 'codex', 'small');
});

test('per-tier custom validation blocks Apply and clears on fix or mode switch', async () => {
  const f = await mountEditor({
    badges: {m: {text: 'MB', color: '#2457c5'}},
    tierBadges: {},
    storedGlobal: {bundles: {m: multi({small: {harness: 'codex', model: 'm-s'}, medium: {harness: 'claude', model: 'm-m'}})}}
  });
  const d = openBundle(f, 'm');
  const smRow = slotRow(d, 'small');
  const smEd = smRow.querySelector('.bm-tier-badge-editor');

  change(smEd.querySelector('.bm-tier-badge-mode'), 'custom');
  assert.equal(d.querySelector('.bm-apply-btn').disabled, true, 'empty custom text blocks Apply');
  assert.equal(smEd.querySelector('.bm-tier-badge-err').hidden, false);
  assert.ok(smEd.querySelector('.bm-tier-badge-text').classList.contains('is-invalid'));
  assert.ok(smRow.classList.contains('is-invalid-row'));
  assertPainted(smEd.querySelector('.bm-tier-badge-preview'), 'm', {text: 'MB', color: '#2457c5'}, 'codex', 'small');

  for (const bad of ['A', 'ABC', 'A-', '한글']) {
    change(smEd.querySelector('.bm-tier-badge-text'), bad);
    assert.equal(d.querySelector('.bm-apply-btn').disabled, true, 'invalid tier text ' + bad);
    assert.equal(smEd.querySelector('.bm-tier-badge-err').hidden, false);
  }

  change(smEd.querySelector('.bm-tier-badge-text'), 'S1');
  assert.equal(d.querySelector('.bm-apply-btn').disabled, false);
  assert.equal(smEd.querySelector('.bm-tier-badge-err').hidden, true);
  assert.equal(smEd.querySelector('.bm-tier-badge-text').classList.contains('is-invalid'), false);

  change(smEd.querySelector('.bm-tier-badge-color'), 'not-hex');
  assert.equal(d.querySelector('.bm-apply-btn').disabled, true, 'invalid tier hex blocks Apply');
  assert.ok(smEd.querySelector('.bm-tier-badge-color').classList.contains('is-invalid'));

  // Switching back to harness clears validation block without needing valid custom inputs.
  change(smEd.querySelector('.bm-tier-badge-mode'), 'harness');
  assert.equal(d.querySelector('.bm-apply-btn').disabled, false);
  assert.equal(smEd.querySelector('.bm-tier-badge-err').hidden, true);
});

test('per-tier modal Cancel discards edits while Apply stages atomically without saving', async () => {
  const f = await mountEditor({
    badges: {},
    tierBadges: {m: {small: {mode: 'harness'}}},
    storedGlobal: {bundles: {m: multi({small: {harness: 'codex', model: 'm-s'}, medium: {harness: 'claude', model: 'm-m'}})}}
  });
  const s = f.state.scopes.global;
  let d = openBundle(f, 'm');
  change(slotRow(d, 'medium').querySelector('.bm-tier-badge-mode'), 'custom');
  change(slotRow(d, 'medium').querySelector('.bm-tier-badge-text'), 'M2');
  d.querySelector('.bm-cancel-btn').click();
  await tick();
  assert.deepEqual(plain(s.tierBadges), {m: {small: {mode: 'harness'}}});
  assert.equal(f.card.querySelector('.tr-save').disabled, true);
  assert.equal(f.saves.length, 0);

  d = openBundle(f, 'm');
  change(slotRow(d, 'medium').querySelector('.bm-tier-badge-mode'), 'custom');
  change(slotRow(d, 'medium').querySelector('.bm-tier-badge-text'), 'M2');
  change(slotRow(d, 'medium').querySelector('.bm-tier-badge-color'), '#6a4fc4');
  await applyBundle(f);
  assert.equal(f.saves.length, 0, 'Apply stages in draft without writing to server');
  assert.equal(f.card.querySelector('.tr-save').disabled, false);
  assert.deepEqual(plain(s.tierBadges), {
    m: {small: {mode: 'harness'}, medium: {mode: 'custom', text: 'M2', color: '#6a4fc4'}}
  });
  assertPainted(slotCellBadge(f, 'm', 2), 'm', {text: 'M2', color: '#6a4fc4'}, 'claude', 'medium');
});

test('readOnly, Project, legacy, and single-slot bundles hide tier editor; multi-to-single clears tier overrides', async () => {
  const slots = {small: {harness: 'codex', model: 'm-s'}, medium: {harness: 'claude', model: 'm-m'}};
  const fRo = await mountEditor({
    editable: false,
    badges: {m: {text: 'MB', color: '#2457c5'}},
    tierBadges: {m: {small: {mode: 'harness'}, medium: {mode: 'custom', text: 'M2', color: '#1d7348'}}},
    storedGlobal: {bundles: {m: multi(slots)}}
  });
  assertDefault(slotCellBadge(fRo, 'm', 1), 'codex');
  assertPainted(slotCellBadge(fRo, 'm', 2), 'm', {text: 'M2', color: '#1d7348'}, 'claude', 'medium');
  openBundle(fRo, 'm');
  assert.equal(modal(fRo).querySelector('.bm-tier-badge-editor'), null, 'read-only Global hides tier badge editor');

  const fProj = await mountEditor({
    scope: 'project',
    badges: {m: {text: 'MB', color: '#2457c5'}},
    tierBadges: {m: {small: {mode: 'harness'}, medium: {mode: 'custom', text: 'M2', color: '#1d7348'}}},
    storedGlobal: {bundles: {m: multi(slots)}},
    storedProject: {bundles: {leg: multi({small: {harness: 'agy', model: 'leg-s'}})}}
  });
  assertDefault(slotCellBadge(fProj, 'm', 1), 'codex');
  assertPainted(slotCellBadge(fProj, 'm', 2), 'm', {text: 'M2', color: '#1d7348'}, 'claude', 'medium');
  const legacyOpener = fProj.card.querySelector('[data-bundle-row="leg"] .bm-name-btn');
  legacyOpener.click();
  assert.equal(modal(fProj).querySelector('.bm-badge'), null, 'legacy project modal has no bundle badge editor');
  assert.equal(modal(fProj).querySelector('.bm-tier-badge-editor'), null, 'legacy project modal has no tier badge editor');

  const fSingle = await mountEditor({
    badges: {},
    tierBadges: {m: {small: {mode: 'harness'}, medium: {mode: 'custom', text: 'M2', color: '#1d7348'}}},
    storedGlobal: {bundles: {s: single(), m: multi(slots)}}
  });
  let d = openBundle(fSingle, 's');
  assert.equal(d.querySelector('.bm-tier-badge-editor'), null, 'single-slot bundle hides tier badge editor');
  d.querySelector('.bm-cancel-btn').click();
  await tick();

  d = openBundle(fSingle, 'm');
  d.querySelectorAll('.bm-mode-seg button')[0].click();
  const confirmApply = d.querySelector('.bm-inline-confirm .bm-confirm-acts .pri');
  assert.ok(confirmApply, 'multi-to-single confirmation shown');
  confirmApply.click();
  assert.equal(modal(fSingle).querySelector('.bm-tier-badge-editor'), null);
  await applyBundle(fSingle);
  assert.deepEqual(plain(fSingle.state.scopes.global.tierBadges), {});
  const request = await saveRouting(fSingle);
  assert.equal(Object.hasOwn(request, 'tier_badges'), false, 'switching multi to single lets daemon prune tier_badges');
  assert.deepEqual(plain(fSingle.storedTierBadges()), {});
});

test('matrix, graph terminal .tchip badges, inspector refCarriers, and project bare rows reflect 3-level precedence', async () => {
  const slots = {
    small: {harness: 'codex', model: 'm-s'},
    medium: {harness: 'claude', model: 'm-m'},
    large: {harness: 'agy', model: 'm-l'}
  };
  const mb = {text: 'MB', color: '#2457c5'};
  const m2 = {text: 'M2', color: '#1d7348'};
  const f = await mountEditor({
    badges: {m: mb},
    tierBadges: {m: {small: {mode: 'harness'}, medium: {mode: 'custom', text: 'M2', color: '#1d7348'}}},
    storedGlobal: {
      bundles: {m: multi(slots)},
      nodes: {review: {'*': 'm', small: 'm:small', medium: 'm:medium', large: 'm:large'}}
    }
  });

  // Matrix columns: 1=small (harness override), 2=medium (custom override), 3=large (inherit bundle).
  assertDefault(slotCellBadge(f, 'm', 1), 'codex');
  assertPainted(slotCellBadge(f, 'm', 2), 'm', m2, 'claude', 'medium');
  assertPainted(slotCellBadge(f, 'm', 3), 'm', mb, 'agy', 'large');

  // Graph bundle terminal and .tchip badges.
  const term = f.card.querySelector('.term.bundle[data-bundle="m"]');
  const topCarrier = term.children.find(c => c.classList && c.classList.contains('tr-ref-badge'));
  assert.equal(topCarrier.hidden, false);
  assertPainted(topCarrier, 'm', mb, null, null, 'codex / claude / agy');

  const chipSmall = term.querySelector('.tchip[data-drop="bundle:m:small"] .tr-ref-badge');
  assert.ok(chipSmall, 'harness override renders native span.hb in .tchip');
  assert.equal(chipSmall.hidden, false);
  assertDefault(chipSmall, 'codex');

  const chipMed = term.querySelector('.tchip[data-drop="bundle:m:medium"] .tr-ref-badge');
  assert.ok(chipMed, 'custom override renders custom span.hb in .tchip');
  assert.equal(chipMed.hidden, false);
  assertPainted(chipMed, 'm', m2, 'claude', 'medium');

  assert.equal(term.querySelector('.tchip[data-drop="bundle:m:large"] .tr-ref-badge'), null, 'inherit slot adds no .tchip badge');

  // Inspector pointer rows show refCarrier precedence (including native harness span on harness override).
  selectNode(f.card, 'review');
  const insp = f.card.querySelector('[data-tier-inspector]');
  const starSpan = insp.querySelector('.prow .tr-ref-badge');
  assert.equal(starSpan.hidden, false);
  assertPainted(starSpan, 'm', mb, null, null, 'codex / claude / agy');

  const excSmall = insp.querySelector('[data-exception="small"] .tr-ref-badge');
  assert.equal(excSmall.hidden, false);
  assertDefault(excSmall, 'codex');

  const excMed = insp.querySelector('[data-exception="medium"] .tr-ref-badge');
  assert.equal(excMed.hidden, false);
  assertPainted(excMed, 'm', m2, 'claude', 'medium');

  const excLarge = insp.querySelector('[data-exception="large"] .tr-ref-badge');
  assert.equal(excLarge.hidden, false);
  assertPainted(excLarge, 'm', mb, 'agy', 'large');

  // Project bare rows resolve bare bundle target against the row's size and pinned size against the pinned slot.
  const fProj = await mountEditor({
    scope: 'project',
    badges: {m: mb},
    tierBadges: {m: {small: {mode: 'harness'}, medium: {mode: 'custom', text: 'M2', color: '#1d7348'}}},
    storedGlobal: {bundles: {m: multi(slots)}},
    storedProject: {bare: {small: 'm', medium: 'm:medium', large: 'm'}}
  });
  const bareSmall = refBadge(fProj.card, '[data-bare="small"] .tr-ref-badge');
  assert.equal(bareSmall.hidden, false);
  assertDefault(bareSmall, 'codex');
  const bareMed = refBadge(fProj.card, '[data-bare="medium"] .tr-ref-badge');
  assert.equal(bareMed.hidden, false);
  assertPainted(bareMed, 'm', m2, 'claude', 'medium');
  const bareLarge = refBadge(fProj.card, '[data-bare="large"] .tr-ref-badge');
  assert.equal(bareLarge.hidden, false);
  assertPainted(bareLarge, 'm', mb, 'agy', 'large');
  change(fProj.card.querySelector('[data-bare="large"] .bsel'), 'm:small');
  await tick();
  assert.equal(bareLarge.hidden, false);
  assertDefault(bareLarge, 'codex');
});

test('per-tier Undo, Discard, Save, Omit, Clear, and Rename lifecycle', async () => {
  const slots = {small: {harness: 'codex', model: 'm-s'}, medium: {harness: 'claude', model: 'm-m'}};
  const f = await mountEditor({
    badges: {m: {text: 'MB', color: '#2457c5'}},
    tierBadges: {m: {small: {mode: 'harness'}}},
    storedGlobal: {bundles: {m: multi(slots)}, nodes: {review: {'*': 'm'}}}
  });
  const s = f.state.scopes.global;

  // 1. Tier-only Apply is one undo step; Undo & Discard restore tierBadges.
  let d = openBundle(f, 'm');
  change(slotRow(d, 'medium').querySelector('.bm-tier-badge-mode'), 'custom');
  change(slotRow(d, 'medium').querySelector('.bm-tier-badge-text'), 'M2');
  await applyBundle(f);
  assert.equal(s.undo.length, 1);
  assert.equal(f.card.querySelector('.tr-save').disabled, false);

  f.card.querySelector('.tr-undo').click();
  await tick();
  assert.deepEqual(plain(s.tierBadges), {m: {small: {mode: 'harness'}}});
  assert.equal(f.card.querySelector('.tr-save').disabled, true);

  d = openBundle(f, 'm');
  change(slotRow(d, 'medium').querySelector('.bm-tier-badge-mode'), 'custom');
  change(slotRow(d, 'medium').querySelector('.bm-tier-badge-text'), 'M2');
  await applyBundle(f);
  f.card.querySelector('.tr-discard').click();
  await tick();
  assert.deepEqual(plain(s.tierBadges), {m: {small: {mode: 'harness'}}});
  assert.equal(f.card.querySelector('.tr-save').disabled, true);

  // 2. Tier-only Save sends tier_badges and omits unchanged badges.
  d = openBundle(f, 'm');
  change(slotRow(d, 'medium').querySelector('.bm-tier-badge-mode'), 'custom');
  change(slotRow(d, 'medium').querySelector('.bm-tier-badge-text'), 'M2');
  change(slotRow(d, 'medium').querySelector('.bm-tier-badge-color'), '#1d7348');
  await applyBundle(f);
  let req = await saveRouting(f);
  assert.deepEqual(req.tier_badges, {m: {small: {mode: 'harness'}, medium: {mode: 'custom', text: 'M2', color: '#1d7348'}}});
  assert.equal(Object.hasOwn(req, 'badges'), false);
  assert.deepEqual(plain(f.storedTierBadges()), req.tier_badges);

  // 3. Routing-only Save omits tier_badges and preserves stored tier_badges.
  d = openBundle(f, 'm');
  change(slotRow(d, 'small').querySelector('.tr-bundle-model'), 'm-s-v2');
  await applyBundle(f);
  req = await saveRouting(f);
  assert.equal(Object.hasOwn(req, 'tier_badges'), false, 'routing-only edit omits tier_badges');
  assert.deepEqual(plain(f.storedTierBadges()), {m: {small: {mode: 'harness'}, medium: {mode: 'custom', text: 'M2', color: '#1d7348'}}});

  // 4. Rename-only moves tierBadges locally and leaves server move to daemon.
  d = openBundle(f, 'm');
  rename(f, 'm2');
  await applyBundle(f);
  assert.deepEqual(plain(s.tierBadges), {m2: {small: {mode: 'harness'}, medium: {mode: 'custom', text: 'M2', color: '#1d7348'}}});
  req = await saveRouting(f);
  assert.deepEqual(req.bundle_rename, {from: 'm', to: 'm2'});
  assert.equal(Object.hasOwn(req, 'tier_badges'), false, 'rename-only leaves tier_badges sync to daemon');
  assert.deepEqual(plain(f.storedTierBadges()), {m2: {small: {mode: 'harness'}, medium: {mode: 'custom', text: 'M2', color: '#1d7348'}}});

  // 5. Rename + tier edit in one modal sends bundle_rename and post-rename tier_badges.
  d = openBundle(f, 'm2');
  rename(f, 'm3');
  change(slotRow(d, 'medium').querySelector('.bm-tier-badge-text'), 'M3');
  await applyBundle(f);
  req = await saveRouting(f);
  assert.deepEqual(req.bundle_rename, {from: 'm2', to: 'm3'});
  assert.deepEqual(req.tier_badges, {m3: {small: {mode: 'harness'}, medium: {mode: 'custom', text: 'M3', color: '#1d7348'}}});
  assert.deepEqual(plain(f.storedTierBadges()), req.tier_badges);

  // 6. Clearing a configured slot prunes its tier badge locally and on save via omission.
  d = openBundle(f, 'm3');
  slotRow(d, 'medium').querySelector('.bm-row-actions .danger-ico').click();
  await applyBundle(f);
  assert.deepEqual(plain(s.tierBadges), {m3: {small: {mode: 'harness'}}});
  req = await saveRouting(f);
  assert.equal(Object.hasOwn(req, 'tier_badges'), false, 'slot removal lets daemon prune tier_badges');
  assert.deepEqual(plain(f.storedTierBadges()), {m3: {small: {mode: 'harness'}}});

  // 7. Resetting the last override to inherit sends empty tier_badges: {} and clears storage.
  d = openBundle(f, 'm3');
  change(slotRow(d, 'small').querySelector('.bm-tier-badge-mode'), 'inherit');
  await applyBundle(f);
  assert.deepEqual(plain(s.tierBadges), {});
  req = await saveRouting(f);
  assert.deepEqual(req.tier_badges, {}, 'clearing the last tier override sends an empty map');
  assert.deepEqual(plain(f.storedTierBadges()), {});
});

test('deleting a bundle or resetting Global scope prunes tierBadges locally and on the server', async () => {
  const slots = {small: {harness: 'codex', model: 'm-s'}, medium: {harness: 'claude', model: 'm-m'}};
  const f = await mountEditor({
    badges: {},
    tierBadges: {a: {small: {mode: 'harness'}}, b: {medium: {mode: 'custom', text: 'B2', color: '#2457c5'}}},
    storedGlobal: {bundles: {a: multi(slots), b: multi(slots)}}
  });
  const s = f.state.scopes.global;

  openBundle(f, 'a');
  await tick();
  modal(f).querySelector('.tr-delete')._holdConfirm.confirm();
  await tick();
  assert.deepEqual(plain(s.tierBadges), {b: {medium: {mode: 'custom', text: 'B2', color: '#2457c5'}}});
  let req = await saveRouting(f);
  assert.equal(Object.hasOwn(req, 'tier_badges'), false, 'bundle delete leaves tier_badges pruning to daemon');
  assert.deepEqual(plain(f.storedTierBadges()), {b: {medium: {mode: 'custom', text: 'B2', color: '#2457c5'}}});

  f.card.querySelector('[data-tier-reset="global"]').click();
  await tick();
  assert.deepEqual(plain(s.tierBadges), {});
  req = await saveRouting(f);
  assert.equal(Object.hasOwn(req, 'tier_badges'), false);
  assert.deepEqual(plain(f.storedTierBadges()), {});
});
