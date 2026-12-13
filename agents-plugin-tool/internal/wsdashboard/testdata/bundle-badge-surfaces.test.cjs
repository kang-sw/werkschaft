// Custom tier bundle badges on the client-built session surfaces: the HUD
// node emblem and tooltip (from HUD JSON tier_bundle + badge) and the live
// composer emblem (lead.st.tier_bundle names the slug, the head region's
// #head-hb carrier supplies the current badge payload or its absence).
'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const { makeEl, makeFakeDoc } = require('./session-test-dom.cjs');
const WsBundleBadge = require('../../../frontend/src/bundle-badge.ts');

const animSrc = readAssetSource('wsdashboard', 'dashboard-animation.js');
const hudSrc = readAssetSource('wsdashboard', 'dashboard-hud.js');
const popSrc = readAssetSource('wsdashboard', 'dashboard-harness-popover.js');
const leadsSrc = readAssetSource('wsdashboard', 'dashboard-leads.js');
const composerAt = leadsSrc.indexOf('  var composerTrigger');
const composerSrc = leadsSrc.slice(composerAt, leadsSrc.indexOf('  if (typeof onSessionReset', composerAt));
assert.ok(composerAt >= 0 && composerSrc.includes('function composerSync('), 'composer slice markers');

const wsT = (k, ...a) => k + (a.length ? ':' + a.join(',') : '');
const OM = { text: 'OM', color: '#6a4fc4', fg: '#ffffff' };

function carrier(el) {
  return {
    h: el.getAttribute('data-h'),
    bundle: el.getAttribute('data-tier-bundle'),
    text: el.getAttribute('data-hb-text'),
    bg: el.style.getPropertyValue('--hb-bg'),
    fg: el.style.getPropertyValue('--hb-fg'),
    title: el.getAttribute('title'),
  };
}
const custom = (h, title) => ({ h, bundle: 'opus-max', text: 'OM', bg: '#6a4fc4', fg: '#ffffff', title });
const plain = h => ({ h, bundle: null, text: null, bg: '', fg: '', title: null });

function hudContext(withBadge) {
  const root = makeEl('html');
  const doc = makeFakeDoc(root);
  const tooltip = makeEl('div', 'hud-tooltip'); tooltip.id = 'hud-tooltip'; tooltip.hidden = true;
  doc.body.appendChild(tooltip); doc._register(tooltip);
  const ctx = {
    console, Object, Array, Map, Set, Number, String, JSON, Date, Math,
    SVGNS: 'http://www.w3.org/2000/svg', doc, document: doc, root,
    $: id => doc.$(id), q: (sel, inside) => (inside || doc).querySelectorAll(sel),
    wsT, wsTn: (k, n) => k + ':' + n,
    requestAnimationFrame: () => 1, cancelAnimationFrame: () => {},
    window: { innerWidth: 1200, innerHeight: 800, addEventListener() {} },
  };
  if (withBadge) ctx.window.WsBundleBadge = WsBundleBadge;
  vm.createContext(ctx);
  vm.runInContext(animSrc + '\n' + hudSrc + '\nvar hudTest = { build: hudBuildNode, update: hudUpdateNode, tip: hudShowTooltip, reg: function () { return hudRegistry; } };\n', ctx);
  return { ctx, tooltip, hud: ctx.hudTest };
}

test('HUD node emblem and tooltip paint the HUD JSON badge and clear it when the node loses it', () => {
  const { tooltip, hud } = hudContext(true);
  const wrap = hud.build();
  const emb = wrap.querySelector('.hud-emblem');
  const node = { id: 'w1', label: 'worker', harness: 'codex', state: 'thinking', tierRank: 'large', tier_bundle: 'opus-max', badge: OM };
  hud.update(wrap, node, {}, false);
  const title = 'js.hb.bundle.title:opus-max,codex';
  assert.deepEqual(carrier(emb), custom('codex', title), 'emblem keeps data-h on the actual harness');
  assert.equal(emb.className, 'hud-emblem hb', 'no bespoke chip class');
  assert.equal(hud.reg().w1.data.tierBundle, 'opus-max');

  hud.tip('w1');
  assert.equal(tooltip.hidden, false);
  const tipHb = tooltip.querySelector('.hb.sm');
  assert.ok(tipHb, 'tooltip head badge');
  assert.deepEqual(carrier(tipHb), custom('codex', title));

  // A repeated identical update writes nothing on the emblem.
  const writes = [];
  const set = emb.setAttribute, prop = emb.style.setProperty;
  emb.setAttribute = (k, v) => { if (k !== 'data-h') writes.push(k); return set.call(emb, k, v); };
  emb.style.setProperty = function (k, v) { writes.push(k); return prop.call(this, k, v); };
  hud.update(wrap, node, {}, false);
  assert.deepEqual(writes, [], 'unchanged badge causes no attribute writes');
  emb.setAttribute = set; emb.style.setProperty = prop;

  // The badge map entry went away (or never loaded): the node keeps its bundle
  // slug but carries no badge, so the default harness badge shows.
  hud.update(wrap, { ...node, badge: undefined }, {}, false);
  assert.deepEqual(carrier(emb), plain('codex'));
  hud.tip('w1');
  assert.deepEqual(carrier(tooltip.querySelector('.hb.sm')), plain('codex'));

  // A manual override cleared tier_bundle server-side; the badge stays default.
  hud.update(wrap, { ...node, harness: 'claude', tier_bundle: undefined, badge: undefined }, {}, false);
  assert.deepEqual(carrier(emb), plain('claude'));
  // Back on a bundle with a badge.
  hud.update(wrap, { ...node, harness: 'claude' }, {}, false);
  assert.deepEqual(carrier(emb), custom('claude', 'js.hb.bundle.title:opus-max,claude'));
});

test('HUD without the shared module keeps the default badge', () => {
  const { hud } = hudContext(false);
  const wrap = hud.build();
  hud.update(wrap, { id: 'w1', harness: 'codex', state: 'idle', tier_bundle: 'opus-max', badge: OM }, {}, false);
  assert.deepEqual(carrier(wrap.querySelector('.hud-emblem')), plain('codex'));
});

function composerContext() {
  const root = makeEl('html');
  const doc = makeFakeDoc(root);
  const trigger = makeEl('button', 'harness-trigger'); trigger.id = 'composer-harness';
  const emblem = makeEl('span', 'hud-emblem hb');
  // Server-rendered carrier from the shared {{template "hb"}}.
  emblem.setAttribute('data-h', 'claude');
  emblem.setAttribute('data-tier-bundle', 'opus-max');
  emblem.setAttribute('data-hb-text', 'OM');
  emblem.style.setProperty('--hb-bg', '#6a4fc4');
  emblem.style.setProperty('--hb-fg', '#ffffff');
  emblem.setAttribute('title', 'opus-max bundle · runs on claude');
  const value = makeEl('span', 'harness-value');
  trigger.appendChild(emblem); trigger.appendChild(value);
  doc.body.appendChild(trigger); doc._register(trigger);
  // The head region's hidden carrier, re-rendered when the badge map changes.
  const head = makeEl('i'); head.id = 'head-hb'; head.hidden = true;
  WsBundleBadge.apply(head, { slug: 'opus-max', text: 'OM', color: '#6a4fc4', title: 'opus-max bundle · runs on claude' });
  doc.body.appendChild(head); doc._register(head);
  const posts = [], fetches = [];
  const ctx = {
    console, Object, Array, Map, Set, Number, String, JSON, Date, Math, encodeURIComponent,
    doc, document: doc, root, rid: 'sess1', wsT,
    $: id => doc.$(id),
    leadActions: new Set(), supChoices: { harnesses: [{ harness: 'claude' }, { harness: 'codex' }] },
    lead: { st: { id: 'sess1', lead: true, can_control: true, backend: 'claude', model: 'opus', effort: 'max', status: 'idle', tier_bundle: 'opus-max' }, gone: false },
    leadGone: st => st.status === 'closed', leadErr: (s, t) => t || 'HTTP ' + s, harnessSwitchErr: (s, t) => t || 'HTTP ' + s, toast: () => {},
    leadFetch: () => fetches.push(1), leadEpoch: 0, lmenuHide: () => {}, lmenuFloat: () => {},
    harnessSwitchCurrentSupported: () => true, harnessSwitchChoices: () => [{ harness: 'codex' }],
    supHarness: () => null, leadModelEntries: () => [], leadEfforts: () => [], leadChoices: () => {},
    railPost: (url, body, done) => posts.push({ url, body, done }),
    window: { WsBundleBadge, addEventListener() {} },
  };
  vm.createContext(ctx);
  vm.runInContext(popSrc + '\nfunction leadDraw() { composerSync(lead.st); }\n' + composerSrc +
    '\nvar composerTest = { adapter: composerAdapter, sync: composerSync };\n', ctx);
  return { ctx, emblem, head, posts, fetches };
}

test('composer emblem follows the head carrier when the badge is edited or deleted', () => {
  const { ctx, emblem, head } = composerContext();
  const title = 'js.hb.bundle.title:opus-max,claude';
  ctx.leadDraw();
  assert.deepEqual(carrier(emblem), custom('claude', title));
  // Recolor and retext in Settings: the head region re-renders its carrier.
  WsBundleBadge.apply(head, { slug: 'opus-max', text: 'OX', color: '#d95d16' });
  ctx.leadDraw();
  assert.deepEqual(carrier(emblem), { h: 'claude', bundle: 'opus-max', text: 'OX', bg: '#d95d16', fg: '#000000', title });
  // The badge entry is deleted: the carrier keeps only data-h.
  WsBundleBadge.clear(head);
  ctx.leadDraw();
  assert.deepEqual(carrier(emblem), plain('claude'), 'deleted badge falls back without a reload');
  // A cold cache warms later: the carrier gains the badge again.
  WsBundleBadge.apply(head, { slug: 'opus-max', text: 'OM', color: '#6a4fc4' });
  ctx.leadDraw();
  assert.deepEqual(carrier(emblem), custom('claude', title));
  // A carrier for another bundle never paints this session's slug.
  WsBundleBadge.apply(head, { slug: 'other', text: 'OT', color: '#6a4fc4' });
  ctx.leadDraw();
  assert.deepEqual(carrier(emblem), plain('claude'));
});

test('composer emblem clears on a manual model/effort override and restores on failure', () => {
  const { ctx, emblem, posts } = composerContext();
  const title = 'js.hb.bundle.title:opus-max,claude';
  ctx.leadDraw();
  assert.deepEqual(carrier(emblem), custom('claude', title), 'server carrier kept, title from the shared key');

  ctx.composerTest.adapter.apply({ model: 'sonnet' });
  assert.equal(posts.length, 1);
  assert.deepEqual(carrier(emblem), plain('claude'), 'override in flight drops the badge at once');
  posts.shift().done(500, null, 'boom');
  assert.deepEqual(carrier(emblem), custom('claude', title), 'failed override restores the carried badge');

  ctx.composerTest.adapter.apply({ effort: 'low' });
  assert.deepEqual(carrier(emblem), plain('claude'));
  // The server cleared tier_bundle with the override.
  posts.shift().done(200, { id: 'sess1', lead: true, can_control: true, backend: 'claude', model: 'opus', effort: 'low', status: 'idle' });
  assert.deepEqual(carrier(emblem), plain('claude'), 'accepted override stays on the default badge');
  assert.equal(emblem.getAttribute('data-h'), 'claude');
});

test('composer emblem clears on a harness switch, follows data-h, and restores on rollback', () => {
  const { ctx, emblem, posts, fetches } = composerContext();
  ctx.leadDraw();
  const done = [];
  ctx.composerTest.adapter.commit('codex', '', '', (msg, live) => done.push([msg, live]));
  assert.equal(posts.length, 1);
  assert.equal(posts[0].url, '/agents/sess1/harness');
  assert.deepEqual(carrier(emblem), plain('claude'), 'switch in flight drops the badge at once');

  // Rollback: the switch fails, the session stays on its bundle.
  posts.shift().done(409, null, 'rolled back');
  assert.equal(fetches.length, 1, 'failure refetches the session');
  ctx.leadDraw();
  assert.deepEqual(carrier(emblem), custom('claude', 'js.hb.bundle.title:opus-max,claude'), 'rollback restores the badge');

  ctx.composerTest.adapter.commit('codex', '', '', (msg, live) => done.push([msg, live]));
  posts.shift().done(200, { id: 'sess1', lead: true, can_control: true, backend: 'codex', model: 'gpt', effort: 'high', status: 'idle' });
  assert.deepEqual(carrier(emblem), plain('codex'), 'switched session shows the default badge of the new harness');
  assert.deepEqual(done.map(d => d[0]), ['rolled back', '']);

  // A slug the head carrier does not name never invents a badge.
  ctx.lead.st = { ...ctx.lead.st, tier_bundle: 'other-bundle' };
  ctx.leadDraw();
  assert.deepEqual(carrier(emblem), plain('codex'));
});
