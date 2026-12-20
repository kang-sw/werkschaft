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
// The slot badge controls live in a popover opened from the row's badge chip.
const tierChip = (d, size) => slotRow(d, size).querySelector('.bm-tier-badge-chip');
const tierPop = (d, size) => {
  const open = d.querySelector('.bm-tier-badge-pop');
  if (!open || open.dataset.size !== size) tierChip(d, size).click();
  const pops = d.querySelectorAll('.bm-tier-badge-pop');
  assert.equal(pops.length, 1, 'one badge popover is open');
  assert.equal(pops[0].dataset.size, size);
  return pops[0];
};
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
  if (badge.text) {
    assert.equal(span.getAttribute('data-hb-text'), badge.text);
  } else {
    assert.equal(span.getAttribute('data-hb-text'), null);
  }
  if (badge.color) {
    assert.equal(span.getAttribute('data-hb-bg'), '1');
    assert.equal(span.style.getPropertyValue('--hb-bg'), badge.color);
    assert.equal(span.style.getPropertyValue('--hb-fg'), BB.foreground(badge.color));
  } else {
    assert.equal(span.getAttribute('data-hb-bg'), null);
    assert.equal(span.style.getPropertyValue('--hb-bg'), '');
    assert.equal(span.style.getPropertyValue('--hb-fg'), '');
  }
  assert.equal(span.getAttribute('title'), slug + ' bundle · runs on ' + titleHarness);
};
const assertDefault = (span, harness = 'codex') => {
  assert.ok(span, 'span.hb exists');
  assert.equal(span.getAttribute('data-h'), harness);
  assert.equal(span.getAttribute('data-hb-text'), null);
  assert.equal(span.getAttribute('data-hb-bg'), null);
  assert.equal(span.getAttribute('data-tier-bundle'), null);
  assert.equal(span.getAttribute('data-tier-bundle-tier'), null);
  assert.equal(span.style.getPropertyValue('--hb-bg'), '');
  assert.equal(span.style.getPropertyValue('--hb-fg'), '');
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
  assertPainted(span, 'a', ax, 'codex', null);
  follows(span, f.card.querySelector('[data-bare="small"] .bsel'));
  assertHiddenRef(refBadge(f.card, '[data-bare="medium"] .tr-ref-badge'));
  change(f.card.querySelector('[data-bare="small"] .bsel'), 'codex.small');
  await tick();
  assertHiddenRef(refBadge(f.card, '[data-bare="small"] .tr-ref-badge'));
});

test('without the shared badge module the editor hides and spans keep their harness badge', async () => {
  const f = await mountEditor({bundleBadge: false, storedGlobal: {bundles: {a: single(), p: {harness: 'pi-rpc', model: 'pi-m'}}}});
  assert.equal(f.win.WsBundleBadge, undefined);
  assertDefault(rowBadge(f, 'a'));
  assertDefault(rowBadge(f, 'p'), 'pi-rpc');
  assert.equal(rowBadge(f, 'p').title, 'pi-rpc');
  assert.equal(rowBadge(f, 'p').getAttribute('aria-label'), 'pi-rpc');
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
        small: {mode: 'harness', future: 'keep'},
        medium: {mode: 'custom', text: 'M2', color: '#1d7348'},
        xlarge: {mode: 'custom', text: 'XL', color: '#c0262d'}
      },
      gone: {small: {mode: 'harness'}}
    },
    storedGlobal: {bundles: {m: multi(bundleSlots), u: multi(bundleSlots)}}
  });
  const s = f.state.scopes.global;
  assert.deepEqual(plain(s.tierBadges), {
    m: {small: {mode: 'harness'}, medium: {mode: 'custom', color: '#1d7348'}}
  }, 'strips legacy text, prunes absent bundles and unconfigured xlarge slot on seed without dirtying');
  assert.equal(f.card.querySelector('.tr-save').disabled, true);

  const d = openBundle(f, 'm');
  assert.equal(d.querySelector('.bm-tier-badge-text'), null, 'no per-slot text input rendered in modal');
  assert.equal(slotRow(d, 'xlarge').querySelector('.bm-tier-badge-chip'), null, 'unset slot gets no tier badge editor');

  assert.equal(tierPop(d, 'small').querySelector('.bm-tier-badge-mode').value, 'harness');
  assert.equal(tierPop(d, 'small').querySelector('.bm-tier-badge-color').hidden, true);
  assertPainted(slotRow(d, 'small').querySelector('.bm-tier-badge-preview'), 'm', {text: 'MB'}, 'codex', 'small');

  assert.equal(tierPop(d, 'medium').querySelector('.bm-tier-badge-mode').value, 'custom');
  assert.equal(tierPop(d, 'medium').querySelector('.bm-tier-badge-color').hidden, false);
  assert.equal(tierPop(d, 'medium').querySelector('.bm-tier-badge-color').value, '#1d7348');
  assertPainted(slotRow(d, 'medium').querySelector('.bm-tier-badge-preview'), 'm', {text: 'MB', color: '#1d7348'}, 'claude', 'medium');

  assert.equal(tierPop(d, 'large').querySelector('.bm-tier-badge-mode').value, 'inherit');
  assert.equal(tierPop(d, 'large').querySelector('.bm-tier-badge-color').hidden, true);
  assertPainted(slotRow(d, 'large').querySelector('.bm-tier-badge-preview'), 'm', {text: 'MB', color: '#2457c5'}, 'agy', 'large');

  // Updating the bundle-level badge refreshes inherit slots live while leaving overrides intact.
  d.querySelector('.bm-badge-swatch[data-color="#9a3a73"]').click();
  assertPainted(slotRow(d, 'large').querySelector('.bm-tier-badge-preview'), 'm', {text: 'MB', color: '#9a3a73'}, 'agy', 'large');
  assertPainted(slotRow(d, 'small').querySelector('.bm-tier-badge-preview'), 'm', {text: 'MB'}, 'codex', 'small');
  assertPainted(slotRow(d, 'medium').querySelector('.bm-tier-badge-preview'), 'm', {text: 'MB', color: '#1d7348'}, 'claude', 'medium');
  change(d.querySelector('.bm-badge-text'), 'MX');
  assertPainted(slotRow(d, 'small').querySelector('.bm-tier-badge-preview'), 'm', {text: 'MX'}, 'codex', 'small');
  assertPainted(slotRow(d, 'medium').querySelector('.bm-tier-badge-preview'), 'm', {text: 'MX', color: '#1d7348'}, 'claude', 'medium');

  // Switching small from harness -> custom -> inherit updates preview and control visibility live.
  change(tierPop(d, 'small').querySelector('.bm-tier-badge-mode'), 'custom');
  assert.equal(tierPop(d, 'small').querySelector('.bm-tier-badge-color').hidden, false);
  change(tierPop(d, 'small').querySelector('.bm-tier-badge-color'), '#0e7a83');
  assertPainted(slotRow(d, 'small').querySelector('.bm-tier-badge-preview'), 'm', {text: 'MX', color: '#0e7a83'}, 'codex', 'small');
  change(tierPop(d, 'small').querySelector('.bm-tier-badge-mode'), 'inherit');
  assert.equal(tierPop(d, 'small').querySelector('.bm-tier-badge-color').hidden, true);
  assertPainted(slotRow(d, 'small').querySelector('.bm-tier-badge-preview'), 'm', {text: 'MX', color: '#9a3a73'}, 'codex', 'small');
  d.querySelector('.bm-cancel-btn').click();
  await tick();

  // Unset bundle badge + custom slot renders bg-only (native harness glyph + tier custom color).
  const du = openBundle(f, 'u');
  change(tierPop(du, 'small').querySelector('.bm-tier-badge-mode'), 'custom');
  change(tierPop(du, 'small').querySelector('.bm-tier-badge-color'), '#6a4fc4');
  assertPainted(slotRow(du, 'small').querySelector('.bm-tier-badge-preview'), 'u', {color: '#6a4fc4'}, 'codex', 'small');
  change(tierPop(du, 'small').querySelector('.bm-tier-badge-mode'), 'harness');
  assertDefault(slotRow(du, 'small').querySelector('.bm-tier-badge-preview'), 'codex');
  du.querySelector('.bm-cancel-btn').click();
  await tick();
});

test('per-tier custom validation blocks Apply and clears on fix or mode switch', async () => {
  const f = await mountEditor({
    badges: {m: {text: 'MB', color: '#2457c5'}},
    tierBadges: {},
    storedGlobal: {bundles: {m: multi({small: {harness: 'codex', model: 'm-s'}, medium: {harness: 'claude', model: 'm-m'}})}}
  });
  const d = openBundle(f, 'm');
  assert.equal(d.querySelectorAll('.bm-tier-badge-text').length, 0);
  const smRow = slotRow(d, 'small');

  // Switching to custom seeds presets[0] color immediately and retains bundle text.
  change(tierPop(d, 'small').querySelector('.bm-tier-badge-mode'), 'custom');
  assert.equal(d.querySelector('.bm-apply-btn').disabled, false);
  assert.equal(tierPop(d, 'small').querySelector('.bm-tier-badge-err').hidden, true);
  assertPainted(slotRow(d, 'small').querySelector('.bm-tier-badge-preview'), 'm', {text: 'MB', color: BB.PRESETS[0].color}, 'codex', 'small');

  change(tierPop(d, 'small').querySelector('.bm-tier-badge-color'), 'not-hex');
  assert.equal(d.querySelector('.bm-apply-btn').disabled, true, 'invalid tier hex blocks Apply');
  assert.equal(tierPop(d, 'small').querySelector('.bm-tier-badge-err').hidden, false);
  assert.ok(tierPop(d, 'small').querySelector('.bm-tier-badge-color').classList.contains('is-invalid'));
  assert.ok(smRow.classList.contains('is-invalid-row'));

  change(tierPop(d, 'small').querySelector('.bm-tier-badge-color'), '#1d7348');
  assert.equal(d.querySelector('.bm-apply-btn').disabled, false);
  assert.equal(tierPop(d, 'small').querySelector('.bm-tier-badge-err').hidden, true);
  assert.equal(tierPop(d, 'small').querySelector('.bm-tier-badge-color').classList.contains('is-invalid'), false);

  // Switching back to harness clears validation block without needing valid custom inputs.
  change(tierPop(d, 'small').querySelector('.bm-tier-badge-color'), 'not-hex');
  assert.equal(d.querySelector('.bm-apply-btn').disabled, true);
  change(tierPop(d, 'small').querySelector('.bm-tier-badge-mode'), 'harness');
  assert.equal(d.querySelector('.bm-apply-btn').disabled, false);
  assert.equal(tierPop(d, 'small').querySelector('.bm-tier-badge-err').hidden, true);
  assert.equal(tierPop(d, 'small').querySelector('.bm-tier-badge-color').hidden, true);
});

test('row moves and Copy/Paste carry the slot badge together with the slot', async () => {
  const GREEN = {mode: 'custom', color: '#1d7348'};
  const slots = {small: {harness: 'codex', model: 'm-s'}, medium: {harness: 'claude', model: 'm-m'}, large: {harness: 'agy', model: 'm-l'}};
  const f = await mountEditor({
    badges: {m: {text: 'MB', color: '#2457c5'}},
    tierBadges: {m: {small: {mode: 'harness'}, medium: GREEN}},
    storedGlobal: {bundles: {m: multi(slots)}}
  });
  const s = f.state.scopes.global;
  const d = openBundle(f, 'm');
  const handle = size => slotRow(d, size).querySelector('.bm-drag-handle');
  const preview = size => slotRow(d, size).querySelector('.bm-tier-badge-preview');
  // Drag small below large: medium and large shift up with their badges.
  ['small', 'medium', 'large', 'xlarge'].forEach((size, i) => {
    slotRow(d, size)._rect = {left: 0, right: 700, width: 700, top: 40 * i + 20, bottom: 40 * i + 55, height: 35};
  });
  handle('small').dispatchEvent({type: 'pointerdown', button: 0, pointerId: 1, clientY: 37, bubbles: true});
  f.win.dispatchEvent({type: 'pointermove', pointerId: 1, clientY: 125});
  f.win.dispatchEvent({type: 'pointerup', pointerId: 1, clientY: 125});
  assertPainted(preview('small'), 'm', {text: 'MB', color: '#1d7348'}, 'claude', 'small');
  assertPainted(preview('medium'), 'm', {text: 'MB', color: '#2457c5'}, 'agy', 'medium');
  assertPainted(preview('large'), 'm', {text: 'MB'}, 'codex', 'large');
  handle('large').dispatchEvent({type: 'keydown', key: 'End', bubbles: true});
  assert.equal(tierChip(d, 'large'), null, 'the unset row moved up as a gap');
  assertPainted(preview('xlarge'), 'm', {text: 'MB'}, 'codex', 'xlarge');
  // Paste onto an unset row brings the badge; a source without one clears the target's.
  slotRow(d, 'small').querySelector('.bm-row-copy').click();
  slotRow(d, 'large').querySelector('.bm-row-paste').click();
  assertPainted(preview('large'), 'm', {text: 'MB', color: '#1d7348'}, 'claude', 'large');
  slotRow(d, 'medium').querySelector('.bm-row-copy').click();
  slotRow(d, 'small').querySelector('.bm-row-paste').click();
  assertPainted(preview('small'), 'm', {text: 'MB', color: '#2457c5'}, 'agy', 'small');
  change(tierPop(d, 'large').querySelector('.bm-tier-badge-mode'), 'harness');
  await applyBundle(f);
  assert.equal(s.undo.length, 1);
  assert.deepEqual(plain(s.cur.bundles.m.slots), {small: slots.large, medium: slots.large, large: slots.medium, xlarge: slots.small});
  assert.deepEqual(plain(s.tierBadges), {m: {large: {mode: 'harness'}, xlarge: {mode: 'harness'}}});
  f.card.querySelector('.tr-undo').click();
  await tick();
  assert.deepEqual(plain(s.cur.bundles.m.slots), slots);
  assert.deepEqual(plain(s.tierBadges), {m: {small: {mode: 'harness'}, medium: GREEN}});
});

test('the badge popover closes alone and returns focus to its chip', async () => {
  const f = await mountEditor({badges: {}, storedGlobal: {bundles: {m: multi({small: {harness: 'codex', model: 'm-s'}, medium: {harness: 'claude', model: 'm-m'}})}}});
  const d = openBundle(f, 'm');
  const closed = (size, how) => {
    assert.equal(d.querySelectorAll('.bm-tier-badge-pop').length, 0, how + ' closes the popover');
    assert.equal(d.open, true, how + ' keeps the dialog');
    assert.equal(tierChip(d, size).getAttribute('aria-expanded'), 'false');
    assert.ok(f.doc.activeElement === tierChip(d, size), how + ' returns focus to the chip');
  };
  const mode = size => tierPop(d, size).querySelector('.bm-tier-badge-mode');
  const first = mode('small');
  assert.ok(f.doc.activeElement === first, 'opening focuses the mode select');
  assert.equal(tierChip(d, 'small').getAttribute('aria-expanded'), 'true');
  first.dispatchEvent({type: 'keydown', key: 'Escape', bubbles: true});
  closed('small', 'Escape');
  mode('small').dispatchEvent({type: 'keydown', key: 'Tab', bubbles: true});
  closed('small', 'Tab');
  tierPop(d, 'small');
  tierChip(d, 'small').click();
  closed('small', 'the chip');
  tierPop(d, 'small').dispatchEvent({type: 'pointerdown', bubbles: true});
  assert.equal(d.querySelectorAll('.bm-tier-badge-pop').length, 1, 'a press inside keeps it open');
  d.querySelector('.bm-modal-title').dispatchEvent({type: 'pointerdown', bubbles: true});
  closed('small', 'a press outside');
  tierPop(d, 'small');
  tierPop(d, 'medium');
  assert.equal(tierChip(d, 'small').getAttribute('aria-expanded'), 'false', 'one popover at a time');
  d.querySelector('.bm-cancel-btn').click();
  assert.equal(f.card.querySelectorAll('.bm-tier-badge-pop').length, 0);
});

test('per-tier modal Cancel discards edits while Apply stages atomically without saving', async () => {
  const f = await mountEditor({
    badges: {},
    tierBadges: {m: {small: {mode: 'harness'}}},
    storedGlobal: {bundles: {m: multi({small: {harness: 'codex', model: 'm-s'}, medium: {harness: 'claude', model: 'm-m'}})}}
  });
  const s = f.state.scopes.global;
  let d = openBundle(f, 'm');
  change(tierPop(d, 'medium').querySelector('.bm-tier-badge-mode'), 'custom');
  change(tierPop(d, 'medium').querySelector('.bm-tier-badge-color'), '#6a4fc4');
  d.querySelector('.bm-cancel-btn').click();
  await tick();
  assert.deepEqual(plain(s.tierBadges), {m: {small: {mode: 'harness'}}});
  assert.equal(f.card.querySelector('.tr-save').disabled, true);
  assert.equal(f.saves.length, 0);

  d = openBundle(f, 'm');
  change(tierPop(d, 'medium').querySelector('.bm-tier-badge-mode'), 'custom');
  change(tierPop(d, 'medium').querySelector('.bm-tier-badge-color'), '#6a4fc4');
  await applyBundle(f);
  assert.equal(f.saves.length, 0, 'Apply stages in draft without writing to server');
  assert.equal(f.card.querySelector('.tr-save').disabled, false);
  assert.deepEqual(plain(s.tierBadges), {
    m: {small: {mode: 'harness'}, medium: {mode: 'custom', color: '#6a4fc4'}}
  });
  assertDefault(slotCellBadge(f, 'm', 1), 'codex');
  assertPainted(slotCellBadge(f, 'm', 2), 'm', {color: '#6a4fc4'}, 'claude', 'medium');
});

test('readOnly, Project, legacy, and single-slot bundles hide tier editor; multi-to-single clears tier overrides', async () => {
  const slots = {small: {harness: 'codex', model: 'm-s'}, medium: {harness: 'claude', model: 'm-m'}};
  const fRo = await mountEditor({
    editable: false,
    badges: {m: {text: 'MB', color: '#2457c5'}},
    tierBadges: {m: {small: {mode: 'harness'}, medium: {mode: 'custom', color: '#1d7348'}}},
    storedGlobal: {bundles: {m: multi(slots)}}
  });
  assertPainted(slotCellBadge(fRo, 'm', 1), 'm', {text: 'MB'}, 'codex', 'small');
  assertPainted(slotCellBadge(fRo, 'm', 2), 'm', {text: 'MB', color: '#1d7348'}, 'claude', 'medium');
  openBundle(fRo, 'm');
  assert.equal(modal(fRo).querySelector('.bm-tier-badge-chip'), null, 'read-only Global hides tier badge editor');

  const fProj = await mountEditor({
    scope: 'project',
    badges: {m: {text: 'MB', color: '#2457c5'}},
    tierBadges: {m: {small: {mode: 'harness'}, medium: {mode: 'custom', color: '#1d7348'}}},
    storedGlobal: {bundles: {m: multi(slots)}},
    storedProject: {bundles: {leg: multi({small: {harness: 'agy', model: 'leg-s'}})}}
  });
  assertPainted(slotCellBadge(fProj, 'm', 1), 'm', {text: 'MB'}, 'codex', 'small');
  assertPainted(slotCellBadge(fProj, 'm', 2), 'm', {text: 'MB', color: '#1d7348'}, 'claude', 'medium');
  const legacyOpener = fProj.card.querySelector('[data-bundle-row="leg"] .bm-name-btn');
  legacyOpener.click();
  assert.equal(modal(fProj).querySelector('.bm-badge'), null, 'legacy project modal has no bundle badge editor');
  assert.equal(modal(fProj).querySelector('.bm-tier-badge-chip'), null, 'legacy project modal has no tier badge editor');

  const fSingle = await mountEditor({
    badges: {},
    tierBadges: {m: {small: {mode: 'harness'}, medium: {mode: 'custom', color: '#1d7348'}}},
    storedGlobal: {bundles: {s: single(), m: multi(slots)}}
  });
  let d = openBundle(fSingle, 's');
  assert.equal(d.querySelector('.bm-tier-badge-chip'), null, 'single-slot bundle hides tier badge editor');
  d.querySelector('.bm-cancel-btn').click();
  await tick();

  d = openBundle(fSingle, 'm');
  d.querySelectorAll('.bm-mode-seg button')[0].click();
  const confirmApply = d.querySelector('.bm-inline-confirm .bm-confirm-acts .pri');
  assert.ok(confirmApply, 'multi-to-single confirmation shown');
  confirmApply.click();
  assert.equal(modal(fSingle).querySelector('.bm-tier-badge-chip'), null);
  await applyBundle(fSingle);
  assert.deepEqual(plain(fSingle.state.scopes.global.tierBadges), {});
  const request = await saveRouting(fSingle);
  assert.equal(Object.hasOwn(request, 'tier_badges'), false, 'switching multi to single lets daemon prune tier_badges');
  assert.deepEqual(plain(fSingle.storedTierBadges()), {});
});

test('matrix, graph terminal tier cubes, inspector refCarriers, and project bare rows reflect 3-level precedence', async () => {
  const slots = {
    small: {harness: 'codex', model: 'm-s'},
    medium: {harness: 'claude', model: 'm-m'},
    large: {harness: 'agy', model: 'm-l'}
  };
  const mb = {text: 'MB', color: '#2457c5'};
  const mTextOnly = {text: 'MB'};
  const mCustomBg = {text: 'MB', color: '#1d7348'};
  const f = await mountEditor({
    badges: {m: mb},
    tierBadges: {m: {small: {mode: 'harness'}, medium: {mode: 'custom', color: '#1d7348'}}},
    storedGlobal: {
      bundles: {m: multi(slots), u: multi(slots)},
      nodes: {review: {'*': 'm', small: 'm:small', medium: 'm:medium', large: 'm:large'}}
    }
  });

  // Matrix columns: 1=small (harness override retains glyph), 2=medium (custom bg), 3=large (inherit bundle).
  assertPainted(slotCellBadge(f, 'm', 1), 'm', mTextOnly, 'codex', 'small');
  assertPainted(slotCellBadge(f, 'm', 2), 'm', mCustomBg, 'claude', 'medium');
  assertPainted(slotCellBadge(f, 'm', 3), 'm', mb, 'agy', 'large');

  // Graph bundle terminal: the tier cube replaces the old letter chips while
  // the bundle-level badge carrier keeps its own precedence.
  const term = f.card.querySelector('.term.bundle[data-bundle="m"]');
  const topCarrier = term.children.find(c => c.classList && c.classList.contains('tr-ref-badge'));
  assert.equal(topCarrier.hidden, false);
  assertPainted(topCarrier, 'm', mb, null, null, 'codex / claude / agy');

  const cube = term.querySelector('.tcube.multi');
  assert.ok(cube, 'bundle terminal renders a 2x2 tier cube');
  assert.equal(cube.querySelectorAll('.tcq').length, 4);
  assert.equal(term.querySelector('.tchip'), null, 'letter chips are gone');
  assert.equal(term.querySelector('[data-drop="bundle:m:small"]').classList.contains('on'), true);
  assert.equal(term.querySelector('[data-drop="bundle:m:medium"]').classList.contains('on'), true);
  assert.equal(term.querySelector('[data-drop="bundle:m:large"]').classList.contains('on'), true);
  assert.equal(term.querySelector('[data-drop="bundle:m:xlarge"]').classList.contains('off'), true);

  // Inspector pointer rows show refCarrier precedence (including retained-glyph span on harness override).
  selectNode(f.card, 'review');
  const insp = f.card.querySelector('[data-tier-inspector]');
  const starSpan = insp.querySelector('.prow .tr-ref-badge');
  assert.equal(starSpan.hidden, false);
  assertPainted(starSpan, 'm', mb, null, null, 'codex / claude / agy');

  const excSmall = insp.querySelector('[data-exception="small"] .tr-ref-badge');
  assert.equal(excSmall.hidden, false);
  assertPainted(excSmall, 'm', mTextOnly, 'codex', 'small');

  const excMed = insp.querySelector('[data-exception="medium"] .tr-ref-badge');
  assert.equal(excMed.hidden, false);
  assertPainted(excMed, 'm', mCustomBg, 'claude', 'medium');

  const excLarge = insp.querySelector('[data-exception="large"] .tr-ref-badge');
  assert.equal(excLarge.hidden, false);
  assertPainted(excLarge, 'm', mb, 'agy', 'large');

  // Project bare rows resolve bare bundle target against the row's size and pinned size against the pinned slot.
  const fProj = await mountEditor({
    scope: 'project',
    badges: {m: mb},
    tierBadges: {m: {small: {mode: 'harness'}, medium: {mode: 'custom', color: '#1d7348'}}, u: {small: {mode: 'harness'}, medium: {mode: 'custom', color: '#c0262d'}}},
    storedGlobal: {bundles: {m: multi(slots), u: multi(slots)}},
    storedProject: {bare: {small: 'm', medium: 'm:medium', large: 'm'}}
  });
  const bareSmall = refBadge(fProj.card, '[data-bare="small"] .tr-ref-badge');
  assert.equal(bareSmall.hidden, false);
  assertPainted(bareSmall, 'm', mTextOnly, 'codex', 'small');
  const bareMed = refBadge(fProj.card, '[data-bare="medium"] .tr-ref-badge');
  assert.equal(bareMed.hidden, false);
  assertPainted(bareMed, 'm', mCustomBg, 'claude', 'medium');
  const bareLarge = refBadge(fProj.card, '[data-bare="large"] .tr-ref-badge');
  assert.equal(bareLarge.hidden, false);
  assertPainted(bareLarge, 'm', mb, 'agy', 'large');
  change(fProj.card.querySelector('[data-bare="large"] .bsel'), 'm:small');
  await tick();
  assert.equal(bareLarge.hidden, false);
  assertPainted(bareLarge, 'm', mTextOnly, 'codex', 'small');

  // Unset bundle + harness shows default span; unset bundle + custom shows bg-only span.
  change(fProj.card.querySelector('[data-bare="small"] .bsel'), 'u:small');
  await tick();
  const bareSmallU = refBadge(fProj.card, '[data-bare="small"] .tr-ref-badge');
  assert.equal(bareSmallU.hidden, false);
  assertDefault(bareSmallU, 'codex');
  change(fProj.card.querySelector('[data-bare="medium"] .bsel'), 'u:medium');
  await tick();
  const bareMedU = refBadge(fProj.card, '[data-bare="medium"] .tr-ref-badge');
  assert.equal(bareMedU.hidden, false);
  assertPainted(bareMedU, 'u', {color: '#c0262d'}, 'claude', 'medium');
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
  change(tierPop(d, 'medium').querySelector('.bm-tier-badge-mode'), 'custom');
  change(tierPop(d, 'medium').querySelector('.bm-tier-badge-color'), '#1d7348');
  await applyBundle(f);
  assert.equal(s.undo.length, 1);
  assert.equal(f.card.querySelector('.tr-save').disabled, false);

  f.card.querySelector('.tr-undo').click();
  await tick();
  assert.deepEqual(plain(s.tierBadges), {m: {small: {mode: 'harness'}}});
  assert.equal(f.card.querySelector('.tr-save').disabled, true);

  d = openBundle(f, 'm');
  change(tierPop(d, 'medium').querySelector('.bm-tier-badge-mode'), 'custom');
  change(tierPop(d, 'medium').querySelector('.bm-tier-badge-color'), '#1d7348');
  await applyBundle(f);
  f.card.querySelector('.tr-discard').click();
  await tick();
  assert.deepEqual(plain(s.tierBadges), {m: {small: {mode: 'harness'}}});
  assert.equal(f.card.querySelector('.tr-save').disabled, true);

  // 2. Tier-only Save sends tier_badges and omits unchanged badges.
  d = openBundle(f, 'm');
  change(tierPop(d, 'medium').querySelector('.bm-tier-badge-mode'), 'custom');
  change(tierPop(d, 'medium').querySelector('.bm-tier-badge-color'), '#1d7348');
  await applyBundle(f);
  let req = await saveRouting(f);
  assert.deepEqual(req.tier_badges, {m: {small: {mode: 'harness'}, medium: {mode: 'custom', color: '#1d7348'}}});
  assert.equal(Object.hasOwn(req, 'badges'), false);
  assert.deepEqual(plain(f.storedTierBadges()), req.tier_badges);

  // 3. Routing-only Save omits tier_badges and preserves stored tier_badges.
  d = openBundle(f, 'm');
  change(slotRow(d, 'small').querySelector('.tr-bundle-model'), 'm-s-v2');
  await applyBundle(f);
  req = await saveRouting(f);
  assert.equal(Object.hasOwn(req, 'tier_badges'), false, 'routing-only edit omits tier_badges');
  assert.deepEqual(plain(f.storedTierBadges()), {m: {small: {mode: 'harness'}, medium: {mode: 'custom', color: '#1d7348'}}});

  // 4. Rename-only moves tierBadges locally and leaves server move to daemon.
  d = openBundle(f, 'm');
  rename(f, 'm2');
  await applyBundle(f);
  assert.deepEqual(plain(s.tierBadges), {m2: {small: {mode: 'harness'}, medium: {mode: 'custom', color: '#1d7348'}}});
  req = await saveRouting(f);
  assert.deepEqual(req.bundle_rename, {from: 'm', to: 'm2'});
  assert.equal(Object.hasOwn(req, 'tier_badges'), false, 'rename-only leaves tier_badges sync to daemon');
  assert.deepEqual(plain(f.storedTierBadges()), {m2: {small: {mode: 'harness'}, medium: {mode: 'custom', color: '#1d7348'}}});

  // 5. Rename + tier edit in one modal sends bundle_rename and post-rename tier_badges.
  d = openBundle(f, 'm2');
  rename(f, 'm3');
  change(tierPop(d, 'medium').querySelector('.bm-tier-badge-color'), '#0e7a83');
  await applyBundle(f);
  req = await saveRouting(f);
  assert.deepEqual(req.bundle_rename, {from: 'm2', to: 'm3'});
  assert.deepEqual(req.tier_badges, {m3: {small: {mode: 'harness'}, medium: {mode: 'custom', color: '#0e7a83'}}});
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
  change(tierPop(d, 'small').querySelector('.bm-tier-badge-mode'), 'inherit');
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
    tierBadges: {a: {small: {mode: 'harness'}}, b: {medium: {mode: 'custom', color: '#2457c5'}}},
    storedGlobal: {nodes: {review: {'*': 'b:*'}}, bundles: {a: multi(slots), b: multi(slots)}}
  });
  const s = f.state.scopes.global;

  openBundle(f, 'a');
  await tick();
  modal(f).querySelector('.tr-delete')._holdConfirm.confirm();
  await tick();
  assert.deepEqual(plain(s.tierBadges), {b: {medium: {mode: 'custom', color: '#2457c5'}}});
  let req = await saveRouting(f);
  assert.equal(Object.hasOwn(req, 'tier_badges'), false, 'bundle delete leaves tier_badges pruning to daemon');
  assert.deepEqual(plain(f.storedTierBadges()), {b: {medium: {mode: 'custom', color: '#2457c5'}}});

  f.card.querySelector('[data-tier-reset="global"]').click();
  await tick();
  assert.deepEqual(plain(s.cur), {bundles: {b: multi(slots)}}, 'retained bundle survives route reset');
  assert.deepEqual(plain(s.tierBadges), {b: {medium: {mode: 'custom', color: '#2457c5'}}}, 'retained bundle keeps its tier badges');
  assertPainted(slotCellBadge(f, 'b', 2), 'b', {color: '#2457c5'}, 'claude', 'medium');
  req = await saveRouting(f);
  assert.equal(Object.hasOwn(req, 'tier_badges'), false, 'synchronized tier_badges stay omitted on reset save');
  assert.deepEqual(plain(f.storedTierBadges()), {b: {medium: {mode: 'custom', color: '#2457c5'}}});
});

test('Global reset keeps retained bundle badges locally after preview and omits synchronized maps with raw fields', async () => {
  const slots = {small: {harness: 'codex', model: 'm-s'}, medium: {harness: 'claude', model: 'm-m'}};
  const rawBadges = {m: {text: 'MB', color: '#ABCDEF', futureBadge: 'keep'}};
  const rawTiers = {m: {
    small: {mode: 'harness', futureHarness: 'keep'},
    medium: {mode: 'custom', color: '#ABCDEF', text: 'LG', futureCustom: 1}
  }};
  const f = await mountEditor({
    badges: rawBadges,
    tierBadges: rawTiers,
    storedGlobal: {nodes: {review: {'*': 'm:*'}}, bundles: {m: multi(slots)}}
  });
  const s = f.state.scopes.global;
  f.card.querySelector('[data-tier-reset="global"]').click();
  await tick();
  assert.deepEqual(plain(s.cur), {bundles: {m: multi(slots)}});
  assert.deepEqual(plain(s.badges), {m: {text: 'MB', color: '#ABCDEF'}}, 'draft badge map retained');
  assert.deepEqual(plain(s.tierBadges), {m: {
    small: {mode: 'harness'},
    medium: {mode: 'custom', color: '#ABCDEF'}
  }}, 'draft tier badge map retained');
  assertPainted(slotCellBadge(f, 'm', 1), 'm', {text: 'MB'}, 'codex', 'small');
  assertPainted(slotCellBadge(f, 'm', 2), 'm', {text: 'MB', color: '#ABCDEF'}, 'claude', 'medium');
  const req = await saveRouting(f);
  assert.equal(f.savePaths[f.savePaths.length - 1], '/api/config/set');
  assert.deepEqual(req.value, {bundles: {m: multi(slots)}});
  assert.equal(Object.hasOwn(req, 'badges'), false, 'synchronized badges omitted');
  assert.equal(Object.hasOwn(req, 'tier_badges'), false, 'synchronized tier_badges omitted');
  assert.deepEqual(plain(f.storedBadges()), rawBadges, 'server raw badge fields retained');
  assert.deepEqual(plain(f.storedTierBadges()), rawTiers, 'server raw tier badge fields retained');
  assert.equal(f.card.querySelector('[data-tier-reset="global"]').disabled, true);
});

test('Global reset keeps an independently edited badge map and badge-only edits leave Reset disabled', async () => {
  const slots = {small: {harness: 'codex', model: 'm-s'}, medium: {harness: 'claude', model: 'm-m'}};
  const f = await mountEditor({
    badges: {m: {text: 'MB', color: '#2457c5'}},
    tierBadges: {m: {small: {mode: 'harness'}}},
    storedGlobal: {nodes: {review: {'*': 'm:*'}}, bundles: {m: multi(slots)}}
  });
  const s = f.state.scopes.global;
  const d = openBundle(f, 'm');
  change(d.querySelector('.bm-badge-text'), 'M2');
  await applyBundle(f);
  assert.equal(f.card.querySelector('[data-tier-reset="global"]').disabled, false, 'route override still enables reset');
  f.card.querySelector('[data-tier-reset="global"]').click();
  await tick();
  assert.deepEqual(plain(s.cur), {bundles: {m: multi(slots)}});
  assert.deepEqual(plain(s.badges), {m: {text: 'M2', color: '#2457c5'}}, 'edited badge survives reset');
  assert.deepEqual(plain(s.tierBadges), {m: {small: {mode: 'harness'}}});
  const req = await saveRouting(f);
  assert.equal(f.savePaths[f.savePaths.length - 1], '/api/config/set');
  assert.deepEqual(req.value, {bundles: {m: multi(slots)}});
  assert.deepEqual(req.badges, {m: {text: 'M2', color: '#2457c5'}}, 'independent dirty badge map sent complete');
  assert.equal(Object.hasOwn(req, 'tier_badges'), false, 'synchronized tier_badges omitted');
  assert.deepEqual(plain(f.storedBadges()), {m: {text: 'M2', color: '#2457c5'}});
  assert.deepEqual(plain(f.storedTierBadges()), {m: {small: {mode: 'harness'}}});

  const only = await mountEditor({badges: {a: {text: 'AA', color: '#2457c5'}}, storedGlobal: {bundles: {a: single()}}});
  const os = only.state.scopes.global;
  openBundle(only, 'a');
  change(modal(only).querySelector('.bm-badge-text'), 'ZZ');
  await applyBundle(only);
  const reset = only.card.querySelector('[data-tier-reset="global"]');
  assert.equal(reset.disabled, true, 'retained bundle with badge edit does not enable reset');
  assert.equal(reset.title, only.win.wsT('js.settings.tier_routing.reset_all.none'));
  assert.equal(only.card.querySelector('.tr-save').disabled, false, 'badge-only edit enables Save');
  reset.click();
  await tick();
  assert.deepEqual(plain(os.badges), {a: {text: 'ZZ', color: '#2457c5'}});
  assert.equal(os.undo.length, 1, 'disabled reset click adds no undo');
  const save = await saveRouting(only);
  assert.deepEqual(save.value, {bundles: {a: single()}});
  assert.deepEqual(save.badges, {a: {text: 'ZZ', color: '#2457c5'}});
});

test('routing-only model edit and rename with uppercase #ABCDEF colors and future fields omit badges and tier_badges', async () => {
  const slots = {small: {harness: 'codex', model: 'm-s'}, medium: {harness: 'claude', model: 'm-m'}};
  const rawBadges = {m: {text: 'MB', color: '#ABCDEF', futureBadge: 'keep'}};
  const rawTiers = {
    m: {
      small: {mode: 'harness', futureHarness: 'keep'},
      medium: {mode: 'custom', color: '#ABCDEF', text: 'LG', futureCustom: 1}
    }
  };
  const f = await mountEditor({
    badges: rawBadges,
    tierBadges: rawTiers,
    storedGlobal: {bundles: {m: multi(slots)}, nodes: {review: {'*': 'm'}}}
  });
  const s = f.state.scopes.global;
  assert.equal(s.badges.m.color, '#ABCDEF', 'raw uppercase bundle color preserved in draft');
  assert.equal(s.tierBadges.m.medium.color, '#ABCDEF', 'raw uppercase tier color preserved in draft');

  // Opening and applying without edits stays clean despite uppercase #ABCDEF and lowercase <input type="color">.
  let d = openBundle(f, 'm');
  assert.equal(d.querySelector('.bm-tier-badge-text'), null);
  assert.equal(d.querySelector('.bm-badge-picker').value, '#abcdef');
  assert.equal(tierPop(d, 'medium').querySelector('.bm-tier-badge-color').value, '#abcdef');
  await applyBundle(f);
  assert.equal(f.card.querySelector('.tr-save').disabled, true, 'no-op apply keeps save disabled');

  // Model-only routing edit omits both badges and tier_badges and retains raw server entries.
  d = openBundle(f, 'm');
  change(slotRow(d, 'small').querySelector('.tr-bundle-model'), 'm-s-v2');
  await applyBundle(f);
  assert.equal(s.badges.m.color, '#ABCDEF');
  assert.equal(s.tierBadges.m.medium.color, '#ABCDEF');
  let req = await saveRouting(f);
  assert.equal(Object.hasOwn(req, 'badges'), false, 'model-only save omits badges');
  assert.equal(Object.hasOwn(req, 'tier_badges'), false, 'model-only save omits tier_badges');
  assert.deepEqual(plain(f.storedBadges()), rawBadges);
  assert.deepEqual(plain(f.storedTierBadges()), rawTiers);

  // Rename-only with uppercase #ABCDEF custom and unrelated future field on harness omits both on wire.
  d = openBundle(f, 'm');
  rename(f, 'm2');
  await applyBundle(f);
  assert.equal(s.badges.m2.color, '#ABCDEF');
  assert.equal(s.tierBadges.m2.medium.color, '#ABCDEF');
  req = await saveRouting(f);
  assert.deepEqual(req.bundle_rename, {from: 'm', to: 'm2'});
  assert.equal(Object.hasOwn(req, 'badges'), false, 'rename save omits badges');
  assert.equal(Object.hasOwn(req, 'tier_badges'), false, 'rename save omits tier_badges');
  assert.deepEqual(plain(f.storedBadges()), {m2: rawBadges.m});
  assert.deepEqual(plain(f.storedTierBadges()), {m2: rawTiers.m});
  assert.equal(f.card.querySelector('.tr-save').disabled, true);
});

test('inspector exact selector -> budget:*, pinned, absent slot, wildcards -> default, and Project single-slot shadow vs Global matrix', async () => {
  const budgetSlots = {
    small: {harness: 'codex', model: 'b-s'},
    medium: {harness: 'claude', model: 'b-m'},
    large: {harness: 'agy', model: 'b-l'}
  };
  const bg = {text: 'BG', color: '#2457c5'};
  const f = await mountEditor({
    badges: {budget: bg},
    tierBadges: {
      budget: {small: {mode: 'custom', color: '#1d7348'}, medium: {mode: 'custom', color: '#d95d16'}, large: {mode: 'harness'}},
      quiet: {small: {mode: 'custom', color: '#c0262d'}, medium: {mode: 'harness'}}
    },
    storedGlobal: {
      bundles: {budget: multi(budgetSlots), quiet: multi(budgetSlots)},
      nodes: {
        review: {'*': 'budget:*', small: 'budget:*', medium: 'budget:large', large: 'budget:medium', xlarge: 'budget:*'},
        explore: {'*': 'quiet:*', small: 'quiet:*', medium: 'quiet:*', large: 'quiet:*', xlarge: 'quiet:*'}
      }
    }
  });

  // Badged bundle in inspector: exact small -> budget:*, pinned, absent slot, indeterminate wildcard -> default.
  selectNode(f.card, 'review');
  let insp = f.card.querySelector('[data-tier-inspector]');
  assertPainted(refBadge(insp, '.prow .tr-ref-badge'), 'budget', bg, null, null, 'codex / claude / agy');
  assertPainted(refBadge(insp, '[data-exception="small"] .tr-ref-badge'), 'budget', {text: 'BG', color: '#1d7348'}, 'codex', 'small');
  assertPainted(refBadge(insp, '[data-exception="medium"] .tr-ref-badge'), 'budget', {text: 'BG'}, 'agy', 'large');
  assertPainted(refBadge(insp, '[data-exception="large"] .tr-ref-badge'), 'budget', {text: 'BG', color: '#d95d16'}, 'claude', 'medium');
  assertPainted(refBadge(insp, '[data-exception="xlarge"] .tr-ref-badge'), 'budget', bg, null, null, 'codex / claude / agy');

  // Unbadged bundle in inspector: indeterminate wildcard / inherit / absent slot -> hidden default; exact small -> custom color.
  selectNode(f.card, 'explore');
  insp = f.card.querySelector('[data-tier-inspector]');
  assertHiddenRef(refBadge(insp, '.prow .tr-ref-badge'));
  assertPainted(refBadge(insp, '[data-exception="small"] .tr-ref-badge'), 'quiet', {color: '#c0262d'}, 'codex', 'small');
  const qMed = refBadge(insp, '[data-exception="medium"] .tr-ref-badge');
  assert.equal(qMed.hidden, false);
  assertDefault(qMed, 'claude');
  assertHiddenRef(refBadge(insp, '[data-exception="large"] .tr-ref-badge'));
  assertHiddenRef(refBadge(insp, '[data-exception="xlarge"] .tr-ref-badge'));

  // Project single-slot shadows suppress Global per-tier overrides on bare & inspector while Global matrix stays accurate.
  const fProj = await mountEditor({
    scope: 'project',
    badges: {budget: bg},
    tierBadges: {
      budget: {small: {mode: 'custom', color: '#1d7348'}, medium: {mode: 'harness'}},
      quiet: {small: {mode: 'custom', color: '#c0262d'}, medium: {mode: 'harness'}}
    },
    storedGlobal: {bundles: {budget: multi(budgetSlots), quiet: multi(budgetSlots)}},
    storedProject: {
      bundles: {
        budget: {harness: 'werk', model: 'p-b', effort: 'low'},
        quiet: {harness: 'agy', model: 'p-q', effort: 'medium'}
      },
      bare: {small: 'budget', medium: 'quiet'},
      nodes: {review: {'*': 'budget', small: 'budget', medium: 'quiet'}}
    }
  });

  // Bare rows resolve against single-slot Project shadows (no Global per-tier override).
  assertPainted(refBadge(fProj.card, '[data-bare="small"] .tr-ref-badge'), 'budget', bg, 'werk', null);
  assertHiddenRef(refBadge(fProj.card, '[data-bare="medium"] .tr-ref-badge'));

  // Inspector rows resolve against single-slot Project shadows (no Global per-tier override).
  selectNode(fProj.card, 'review');
  const projInsp = fProj.card.querySelector('[data-tier-inspector]');
  assertPainted(refBadge(projInsp, '.prow .tr-ref-badge'), 'budget', bg, 'werk', null);
  assertPainted(refBadge(projInsp, '[data-exception="small"] .tr-ref-badge'), 'budget', bg, 'werk', null);
  assertHiddenRef(refBadge(projInsp, '[data-exception="medium"] .tr-ref-badge'));

  // Global matrix in the same Project view still paints multi-tier Global overrides accurately.
  const globalMatrix = fProj.card.querySelector('[data-bundle-matrix="global"]');
  assertPainted(globalMatrix.querySelectorAll('[data-bundle-row="budget"] td')[1].querySelector('.hb'), 'budget', {text: 'BG', color: '#1d7348'}, 'codex', 'small');
  assertPainted(globalMatrix.querySelectorAll('[data-bundle-row="budget"] td')[2].querySelector('.hb'), 'budget', {text: 'BG'}, 'claude', 'medium');
  assertPainted(globalMatrix.querySelectorAll('[data-bundle-row="quiet"] td')[1].querySelector('.hb'), 'quiet', {color: '#c0262d'}, 'codex', 'small');
  assertDefault(globalMatrix.querySelectorAll('[data-bundle-row="quiet"] td')[2].querySelector('.hb'), 'claude');
});

test('palette renders 1000 unbadged bundles and four overrides with linear O(N) lookups', async () => {
  const slots = {small: {harness: 'codex', model: 'm-s'}, medium: {harness: 'claude', model: 'm-m'}};
  const f = await mountEditor({
    badges: {},
    tierBadges: {},
    storedGlobal: {bundles: {seed: multi(slots)}}
  });
  const TB = f.win.WsTierBadges;
  const BBWin = f.win.WsBundleBadge;
  const Graph = f.win.WsTierGraph;

  const makeBundles = n => Array.from({length: n}, (_, i) => ({
    name: 'b-' + String(i).padStart(4, '0'),
    slots,
    refs: 0
  }));

  function measurePalette(n, tierOverrides) {
    const rawBundles = makeBundles(n);
    let bundleIndexReads = 0;
    let bundleFindCalls = 0;
    const bundlesProxy = new Proxy(rawBundles, {
      get(target, prop, receiver) {
        if (prop === 'find') {
          return function () { bundleFindCalls++; return Array.prototype.find.apply(target, arguments); };
        }
        if (typeof prop === 'string' && /^\d+$/.test(prop)) bundleIndexReads++;
        return Reflect.get(target, prop, receiver);
      }
    });

    let badgeReads = 0;
    let tierBadgeReads = 0;
    const badgesProxy = new Proxy({}, {
      get(target, prop, receiver) { badgeReads++; return Reflect.get(target, prop, receiver); },
      getOwnPropertyDescriptor(target, prop) { badgeReads++; return Reflect.getOwnPropertyDescriptor(target, prop); }
    });
    const tierBadgesProxy = new Proxy(tierOverrides, {
      get(target, prop, receiver) { tierBadgeReads++; return Reflect.get(target, prop, receiver); },
      getOwnPropertyDescriptor(target, prop) { tierBadgeReads++; return Reflect.getOwnPropertyDescriptor(target, prop); }
    });

    let syncRefCalls = 0;
    let resolveTierCalls = 0;
    const origSyncRef = TB.syncRef;
    const origResolveTier = BBWin.resolveTier;
    TB.syncRef = function (...args) { syncRefCalls++; return origSyncRef.apply(this, args); };
    f.win.WsBundleBadge = new Proxy(BBWin, {
      get(target, prop, receiver) {
        if (prop === 'resolveTier') {
          return function (...args) { resolveTierCalls++; return origResolveTier.apply(target, args); };
        }
        return Reflect.get(target, prop, receiver);
      }
    });

    try {
      const host = {
        S: {
          ...f.state,
          scopes: {
            ...f.state.scopes,
            global: {...f.state.scopes.global, badges: badgesProxy, tierBadges: tierBadgesProxy}
          },
          view: {...f.state.view, bundles: bundlesProxy, global_bundles: bundlesProxy}
        },
        root: f.card
      };
      const el = Graph.graph(host);
      assert.equal(el.querySelectorAll('.term.bundle').length, n);
      return {bundleIndexReads, bundleFindCalls, badgeReads, tierBadgeReads, syncRefCalls, resolveTierCalls};
    } finally {
      TB.syncRef = origSyncRef;
      f.win.WsBundleBadge = BBWin;
    }
  }

  const m100 = measurePalette(100, {});
  const m1000 = measurePalette(1000, {});
  assert.equal(m100.bundleFindCalls, 0);
  assert.equal(m1000.bundleFindCalls, 0);
  assert.equal(m100.syncRefCalls, 100);
  assert.equal(m1000.syncRefCalls, 1000, 'exactly 1 syncRef per unbadged bundle');
  assert.equal(m1000.resolveTierCalls, 1000);
  assert.equal(m1000.bundleIndexReads, m100.bundleIndexReads * 10, '10x bundles -> exact 10x bundle array reads');
  assert.equal(m1000.badgeReads, m100.badgeReads * 10);
  assert.equal(m1000.tierBadgeReads, m100.tierBadgeReads * 10);

  const fourOverrides = {
    'b-0001': {small: {mode: 'custom', color: '#c0262d'}},
    'b-0250': {medium: {mode: 'harness'}},
    'b-0500': {small: {mode: 'custom', color: '#1d7348'}},
    'b-0999': {medium: {mode: 'custom', color: '#2457c5'}}
  };
  const m1000Four = measurePalette(1000, fourOverrides);
  assert.equal(m1000Four.bundleFindCalls, 0);
  assert.equal(m1000Four.bundleIndexReads, m1000.bundleIndexReads, 'overrides add zero extra bundle array scans');
  assert.equal(m1000Four.syncRefCalls, 1000, '1000 bundle headers; the tier cube replaces per-slot badge carriers');
  assert.equal(m1000Four.resolveTierCalls, 1000);
});

test('100 unrelated pointer edits cap undo at 50, reuse badge/slot maps by identity, and restore cleanly across badge, rename, discard, reset, and undo', async () => {
  const slots = {
    small: {harness: 'codex', model: 'm-s'},
    medium: {harness: 'claude', model: 'm-m'},
    large: {harness: 'agy', model: 'm-l'}
  };
  const initialBadgesData = {
    m: {text: 'MB', color: '#2457c5'},
    other: {text: 'OT', color: '#0e7a83'}
  };
  const initialTiersData = {
    m: {small: {mode: 'harness'}, medium: {mode: 'custom', color: '#1d7348'}},
    other: {small: {mode: 'custom', color: '#c0262d'}, large: {mode: 'harness'}}
  };
  const f = await mountEditor({
    badges: initialBadgesData,
    tierBadges: initialTiersData,
    storedGlobal: {
      bundles: {m: multi(slots), other: multi(slots)},
      nodes: {review: {'*': 'm:*'}, explore: {'*': 'other:*'}}
    }
  });
  const s = f.state.scopes.global;
  const initialBadges = s.badges;
  const initialTierBadges = s.tierBadges;
  const initialMSlots = s.tierBadges.m;
  const initialOtherSlots = s.tierBadges.other;

  // 100 unrelated pointer edits on review: capped at 50 most recent, sharing badge/slot maps by identity.
  selectNode(f.card, 'review');
  for (let i = 1; i <= 100; i++) {
    const sel = f.card.querySelector('[data-tier-inspector] .prow select');
    const target = i === 1 ? 'harness:agy' : i === 51 ? 'harness:werk' : (i % 2 === 0 ? 'harness:claude' : 'harness:codex');
    change(sel, target);
    await tick();
  }
  assert.equal(s.undo.length, 50, 'undo stack capped at 50');
  assert.match(f.card.querySelector('.tr-undo').textContent, /\(50\)/);
  assert.equal(s.cur.nodes.review['*'], 'claude.*');
  assert.equal(s.undo[0].cur.nodes.review['*'], 'claude.*', 'evicted oldest edits 1..50; oldest retained snapshot is pre-edit-51');
  assert.equal(s.undo[1].cur.nodes.review['*'], 'werk.*', 'second retained snapshot captures edit 51 marker');
  assert.equal(s.undo[49].cur.nodes.review['*'], 'codex.*', 'most recent snapshot is pre-edit-100');
  assert.equal(s.badges, initialBadges);
  assert.equal(s.tierBadges, initialTierBadges);
  assert.equal(s.tierBadges.m, initialMSlots);
  assert.equal(s.tierBadges.other, initialOtherSlots);
  for (const snap of s.undo) {
    assert.equal(snap.badges, initialBadges, 'snapshot shares unchanged badges map by identity');
    assert.equal(snap.tierBadges, initialTierBadges, 'snapshot shares unchanged tierBadges map by identity');
    assert.equal(snap.tierBadges.m, initialMSlots, 'snapshot shares unchanged m slot map');
    assert.equal(snap.tierBadges.other, initialOtherSlots, 'snapshot shares unchanged other slot map');
  }

  // Per-tier badge edit replaces only the edited bundle slot map and preserves prior snapshots.
  let d = openBundle(f, 'm');
  change(tierPop(d, 'small').querySelector('.bm-tier-badge-mode'), 'custom');
  change(tierPop(d, 'small').querySelector('.bm-tier-badge-color'), '#6a4fc4');
  await applyBundle(f);
  assert.equal(s.undo.length, 50);
  assert.equal(s.badges, initialBadges, 'unchanged bundle badges map keeps identity');
  assert.notEqual(s.tierBadges, initialTierBadges, 'tierBadges top-level map replaced immutably');
  assert.notEqual(s.tierBadges.m, initialMSlots, 'edited bundle slot map replaced');
  assert.equal(s.tierBadges.other, initialOtherSlots, 'unrelated bundle slot map reused by identity');
  assert.equal(s.undo[49].tierBadges, initialTierBadges, 'prior undo snapshot remains untouched');
  assert.equal(s.undo[49].tierBadges.m, initialMSlots);

  // Bundle-level badge edit replaces badges map while reusing unchanged tierBadges by identity.
  const tierAfterSlotEdit = s.tierBadges;
  const mSlotsAfterEdit = s.tierBadges.m;
  d = openBundle(f, 'm');
  change(d.querySelector('.bm-badge-text'), 'M2');
  await applyBundle(f);
  assert.equal(s.undo.length, 50);
  assert.notEqual(s.badges, initialBadges);
  assert.equal(s.badges.other, initialBadges.other, 'unchanged bundle badge entry reused by identity');
  assert.equal(s.tierBadges, tierAfterSlotEdit, 'unchanged tierBadges map reused by identity');

  // Rename moves badges/tierBadges while preserving unrelated slot map and prior undo snapshot, then Undo restores.
  const badgesBeforeRename = s.badges;
  d = openBundle(f, 'm');
  rename(f, 'm2');
  await applyBundle(f);
  assert.equal(s.undo.length, 50);
  assert.deepEqual(plain(s.pendingRename), {from: 'm', to: 'm2'});
  assert.equal(s.badges.m, undefined);
  assert.deepEqual(plain(s.badges.m2), {text: 'M2', color: '#2457c5'});
  assert.equal(s.tierBadges.m, undefined);
  assert.equal(s.tierBadges.m2, mSlotsAfterEdit, 'renamed bundle slot map reused by identity');
  assert.equal(s.tierBadges.other, initialOtherSlots);
  assert.equal(s.undo[49].badges, badgesBeforeRename);
  assert.equal(s.undo[49].tierBadges, tierAfterSlotEdit);
  assert.equal(s.undo[49].pendingRename, null);

  f.card.querySelector('.tr-undo').click();
  await tick();
  assert.equal(s.undo.length, 49);
  assert.equal(s.pendingRename, null);
  assert.equal(s.badges, badgesBeforeRename, 'undo restores badges map by identity');
  assert.equal(s.tierBadges, tierAfterSlotEdit, 'undo restores tierBadges map by identity');

  // Re-apply rename, then Discard protects saved state and Undo restores pre-discard live state.
  d = openBundle(f, 'm');
  rename(f, 'm2');
  await applyBundle(f);
  const preDiscardCur = plain(s.cur);
  const preDiscardRename = plain(s.pendingRename);
  const preDiscardBadges = s.badges;
  const preDiscardTiers = s.tierBadges;
  f.card.querySelector('.tr-discard').click();
  await tick();
  assert.equal(s.undo.length, 50);
  assert.equal(s.pendingRename, null);
  assert.deepEqual(plain(s.cur), plain(s.saved));
  assert.deepEqual(plain(s.badges), initialBadgesData);
  assert.deepEqual(plain(s.tierBadges), initialTiersData);
  assert.notEqual(s.cur, s.saved, 'discard clones saved routing to protect s.saved');
  assert.notEqual(s.badges, s.savedBadges, 'discard clones savedBadges to protect s.savedBadges');
  assert.notEqual(s.tierBadges, s.savedTierBadges, 'discard clones savedTierBadges to protect s.savedTierBadges');
  assert.equal(f.card.querySelector('.tr-save').disabled, true);

  f.card.querySelector('.tr-undo').click();
  await tick();
  assert.equal(s.undo.length, 49);
  assert.deepEqual(plain(s.cur), preDiscardCur);
  assert.deepEqual(plain(s.pendingRename), preDiscardRename);
  assert.equal(s.badges, preDiscardBadges);
  assert.equal(s.tierBadges, preDiscardTiers);

  // Undo protects popped snapshot cur if edited afterward, and Reset -> Undo restores cleanly.
  const topSnap = s.undo[s.undo.length - 1];
  const topSnapCurBefore = plain(topSnap.cur);
  f.card.querySelector('.tr-undo').click();
  await tick();
  selectNode(f.card, 'review');
  change(f.card.querySelector('[data-tier-inspector] .prow select'), 'bundle:other');
  await tick();
  assert.deepEqual(plain(topSnap.cur), topSnapCurBefore, 'editing after undo does not mutate snapshot cur');

  const preResetCur = plain(s.cur);
  const preResetBadges = s.badges;
  const preResetTiers = s.tierBadges;
  f.card.querySelector('[data-tier-reset="global"]').click();
  await tick();
  assert.equal(s.undo.length, 50);
  assert.deepEqual(plain(s.cur), {bundles: {m: multi(slots), other: multi(slots)}}, 'routes clear, retained bundles stay');
  assert.equal(s.pendingRename, null);
  assert.equal(s.badges, preResetBadges, 'retained bundle badges keep identity');
  assert.equal(s.tierBadges, preResetTiers, 'retained tier badges keep identity');
  assert.equal(s.undo[49].badges, preResetBadges, 'reset snapshot retains pre-reset badges');
  assert.equal(s.undo[49].tierBadges, preResetTiers, 'reset snapshot retains pre-reset tierBadges');

  f.card.querySelector('.tr-undo').click();
  await tick();
  assert.deepEqual(plain(s.cur), preResetCur);
  assert.equal(s.badges, preResetBadges);
  assert.equal(s.tierBadges, preResetTiers);

  // Project scope has its own independent 50-entry undo cap.
  const fProj = await mountEditor({
    scope: 'project',
    badges: initialBadgesData,
    tierBadges: initialTiersData,
    storedGlobal: {bundles: {m: multi(slots), other: multi(slots)}},
    storedProject: {nodes: {review: {'*': 'm:*'}}}
  });
  const sp = fProj.state.scopes.project;
  selectNode(fProj.card, 'review');
  for (let i = 1; i <= 55; i++) {
    const sel = fProj.card.querySelector('[data-tier-inspector] .prow select');
    change(sel, i === 1 ? 'harness:agy' : i === 6 ? 'harness:werk' : (i % 2 === 0 ? 'harness:claude' : 'harness:codex'));
    await tick();
  }
  assert.equal(sp.undo.length, 50, 'project scope undo stack capped at 50');
  assert.equal(fProj.state.scopes.global.undo.length, 0);
  assert.equal(sp.undo[0].cur.nodes.review['*'], 'codex.*');
  assert.equal(sp.undo[1].cur.nodes.review['*'], 'werk.*');
  fProj.card.querySelector('.tr-undo').click();
  await tick();
  assert.equal(sp.undo.length, 49);
  assert.equal(sp.cur.nodes.review['*'], 'claude.*');
});

test('tier badges format pi-rpc as Pi in title and aria-label across matrix, refs, and read-only previews while saving canonical payloads', async () => {
  const piSingle = {harness: 'pi-rpc', model: 'pi-m', effort: 'high'};
  const piMixSlots = {
    small: {harness: 'pi-rpc', model: 'pi-s'},
    medium: {harness: 'pi-rpc', model: 'pi-m'},
    large: {harness: 'pi-rpc', model: 'pi-l'},
    xlarge: {harness: 'codex', model: 'cx-xl'}
  };
  const f = await mountEditor({
    badges: {'pi-single': {text: 'PS', color: '#2457c5'}, 'pi-mix': {text: 'PM', color: '#0e7a83'}},
    tierBadges: {
      'pi-mix': {small: {mode: 'harness'}, medium: {mode: 'custom', color: '#c0262d'}},
      'pi-plain': {small: {mode: 'harness'}}
    },
    storedGlobal: {
      bundles: {'pi-single': piSingle, 'pi-mix': multi(piMixSlots), 'pi-plain': multi({small: {harness: 'pi-rpc', model: 'pi-p'}})},
      nodes: {review: {'*': 'pi-mix:*', small: 'pi-plain:small', medium: 'pi-mix:medium'}}
    }
  });
  assertPainted(rowBadge(f, 'pi-single'), 'pi-single', {text: 'PS', color: '#2457c5'}, 'pi-rpc', null, 'Pi');
  assert.equal(rowBadge(f, 'pi-single').getAttribute('aria-label'), 'pi-single bundle · runs on Pi');
  assertPainted(slotCellBadge(f, 'pi-mix', 1), 'pi-mix', {text: 'PM'}, 'pi-rpc', 'small', 'Pi');
  assertPainted(slotCellBadge(f, 'pi-mix', 2), 'pi-mix', {text: 'PM', color: '#c0262d'}, 'pi-rpc', 'medium', 'Pi');
  assertPainted(slotCellBadge(f, 'pi-mix', 3), 'pi-mix', {text: 'PM', color: '#0e7a83'}, 'pi-rpc', 'large', 'Pi');
  assertDefault(slotCellBadge(f, 'pi-plain', 1), 'pi-rpc');
  assert.equal(slotCellBadge(f, 'pi-plain', 1).getAttribute('title'), 'Pi');
  assert.equal(slotCellBadge(f, 'pi-plain', 1).getAttribute('aria-label'), 'Pi');

  selectNode(f.card, 'review');
  const insp = f.card.querySelector('[data-tier-inspector]');
  const refMix = insp.querySelector('.prow .tr-ref-badge');
  assertPainted(refMix, 'pi-mix', {text: 'PM', color: '#0e7a83'}, null, null, 'Pi / codex');
  assert.equal(refMix.getAttribute('aria-label'), 'pi-mix bundle · runs on Pi / codex');
  const smallRef = insp.querySelector('[data-exception="small"] .tr-ref-badge');
  assertDefault(smallRef, 'pi-rpc');
  assert.equal(smallRef.getAttribute('title'), 'Pi');
  assert.equal(smallRef.getAttribute('aria-label'), 'Pi');

  openBundle(f, 'pi-single');
  change(modal(f).querySelector('.bm-badge-text'), 'P2');
  await applyBundle(f);
  const request = await saveRouting(f);
  assert.deepEqual(request.badges, {'pi-single': {text: 'P2', color: '#2457c5'}, 'pi-mix': {text: 'PM', color: '#0e7a83'}});
  assert.equal(request.value.bundles['pi-single'].harness, 'pi-rpc');
  assert.equal(request.value.bundles['pi-mix'].slots.small.harness, 'pi-rpc');

  const fProj = await mountEditor({
    scope: 'project',
    badges: {'pi-mix': {text: 'PM', color: '#0e7a83'}},
    tierBadges: {'pi-mix': {small: {mode: 'harness'}, large: {mode: 'custom', color: '#1d7348'}}, 'pi-plain': {small: {mode: 'harness'}}},
    storedGlobal: {bundles: {'pi-mix': multi(piMixSlots), 'pi-plain': multi({small: {harness: 'pi-rpc', model: 'pi-p'}})}}
  });
  openBundle(fProj, 'pi-plain');
  const roSmall = slotRow(modal(fProj), 'small').querySelector('.bm-tier-badge-preview');
  assertDefault(roSmall, 'pi-rpc');
  assert.equal(roSmall.getAttribute('title'), 'Pi');
  assert.equal(roSmall.getAttribute('aria-label'), 'Pi');
  modal(fProj).querySelector('.bm-cancel-btn').click();
  openBundle(fProj, 'pi-mix');
  const roLarge = slotRow(modal(fProj), 'large').querySelector('.bm-tier-badge-preview');
  assertPainted(roLarge, 'pi-mix', {text: 'PM', color: '#1d7348'}, 'pi-rpc', 'large', 'Pi');
});

test('Harness Mode hides badge editors, omits badges and tier_badges on atomic save, and preserves drafts and painted badges', async () => {
  const sizes = ['small', 'medium', 'large', 'xlarge'];
  const tierEntry = (tier) => ({
    key: 'agents.tier', selectors: {harness: 'werk', tier},
    default: {}, value: {backend: 'werk', model: 'old-' + tier},
    source_scope: 'builtin', source_bucket: '', conditional: false,
    layers: [{scope: 'global', bucket: 'werk', evaluated: true, status: 'default'}],
    editable: true, disabled_reason: '', type: 'object'
  });
  const rawBadges = {m: {text: 'MB', color: '#2457c5'}};
  const rawTiers = {m: {small: {mode: 'custom', color: '#0e7a83', text: 'HS'}}};
  const reply = body => {
    const slots = {};
    sizes.forEach(size => {
      const edit = body.slots[size];
      if (edit.action === 'reset') { slots[size] = {stored: null, resolved: {}}; return; }
      const stored = {};
      ['backend', 'model', 'effort', 'provider'].forEach(key => { if (Object.hasOwn(edit, key)) stored[key] = edit[key]; });
      slots[size] = {stored, resolved: Object.assign({}, stored)};
    });
    return {scope: body.scope, target: body.target, context: body.context, harness: body.harness, slots};
  };
  const f = await mountEditor({
    badges: rawBadges,
    tierBadges: rawTiers,
    storedGlobal: {bundles: {m: multi({small: single('m-s')})}},
    snapshot: {entries: sizes.map(tierEntry)},
    harnessTiers: reply
  });
  const s = f.state.scopes.global;
  const badgesRef = s.badges;
  const tiersRef = s.tierBadges;
  const beforeBadges = plain(s.badges);
  const beforeTiers = plain(s.tierBadges);
  assertPainted(rowBadge(f, 'm'), 'm', {text: 'MB', color: '#0e7a83'}, 'codex', 'small');
  const harnessRow = f.card.querySelector('[data-harness-row="werk"]');
  assert.ok(harnessRow, 'built-in harness matrix row exists');
  harnessRow.click();
  const d = modal(f);
  assert.equal(d.dataset.harnessMode, 'werk');
  assert.equal(d.querySelector('.bm-badge'), null, 'bundle badge editor hidden in Harness Mode');
  assert.equal(d.querySelector('.bm-tier-badge-chip'), null, 'tier badge chips hidden in Harness Mode');
  assert.equal(d.querySelector('.bm-tier-badge-pop'), null);
  change(slotRow(d, 'small').querySelector('.tr-bundle-model'), 'harness-model');
  d.querySelector('.bm-harness-apply').click();
  for (let i = 0; i < 40 && f.card.querySelector('dialog.bm-dialog[open]'); i++) await tick();
  assert.equal(f.card.querySelector('dialog.bm-dialog[open]'), null);
  assert.equal(f.harnessRequests.length, 1);
  const request = f.harnessRequests[0];
  assert.equal(request.slots.small.model, 'harness-model');
  assert.equal(Object.hasOwn(request, 'badges'), false, 'atomic save omits badges');
  assert.equal(Object.hasOwn(request, 'tier_badges'), false, 'atomic save omits tier_badges');
  assert.equal(f.saves.length, 0, 'no legacy routing save');
  assert.equal(s.badges, badgesRef, 'badge draft map identity retained');
  assert.equal(s.tierBadges, tiersRef, 'tierBadge draft map identity retained');
  assert.deepEqual(plain(s.badges), beforeBadges);
  assert.deepEqual(plain(s.tierBadges), beforeTiers);
  assert.deepEqual(plain(f.storedBadges()), rawBadges);
  assert.deepEqual(plain(f.storedTierBadges()), rawTiers);
  assertPainted(rowBadge(f, 'm'), 'm', {text: 'MB', color: '#0e7a83'}, 'codex', 'small');
});
