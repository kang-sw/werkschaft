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
    tier: el.getAttribute('data-tier-bundle-tier'),
    text: el.getAttribute('data-hb-text'),
    bg: el.style.getPropertyValue('--hb-bg'),
    fg: el.style.getPropertyValue('--hb-fg'),
    title: el.getAttribute('title'),
  };
}
const custom = (h, title, tier = null) => ({ h, bundle: 'opus-max', tier, text: 'OM', bg: '#6a4fc4', fg: '#ffffff', title });
const plain = h => ({ h, bundle: null, tier: null, text: null, bg: '', fg: '', title: null });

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
  assert.deepEqual(carrier(emblem), { h: 'claude', bundle: 'opus-max', tier: null, text: 'OX', bg: '#d95d16', fg: '#000000', title });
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

test('HUD transitions across same-slug sizes and clears cleanly on native harness overrides', () => {
  const { tooltip, hud } = hudContext(true);
  const wrap = hud.build();
  const emb = wrap.querySelector('.hud-emblem');
  const title = 'js.hb.bundle.title:opus-max,codex';
  const s1 = { text: 'S1', color: '#c0262d' };
  const m2 = { text: 'M2', color: '#1d7348' };

  const smallNode = { id: 'w1', label: 'worker', harness: 'codex', state: 'thinking', tierRank: 'small', tier_bundle: 'opus-max', tier_bundle_tier: 'small', badge: s1 };
  hud.update(wrap, smallNode, {}, false);
  assert.deepEqual(carrier(emb), { h: 'codex', bundle: 'opus-max', tier: 'small', text: 'S1', bg: '#c0262d', fg: '#ffffff', title });
  assert.equal(hud.reg().w1.data.tierBundleTier, 'small');
  hud.tip('w1');
  assert.deepEqual(carrier(tooltip.querySelector('.hb.sm')), { h: 'codex', bundle: 'opus-max', tier: 'small', text: 'S1', bg: '#c0262d', fg: '#ffffff', title });

  // Repeated identical slot update emits zero attribute/style writes.
  const writes = [];
  const set = emb.setAttribute, prop = emb.style.setProperty;
  emb.setAttribute = (k, v) => { if (k !== 'data-h') writes.push(k); return set.call(emb, k, v); };
  emb.style.setProperty = function (k, v) { writes.push(k); return prop.call(this, k, v); };
  hud.update(wrap, smallNode, {}, false);
  assert.deepEqual(writes, []);
  emb.setAttribute = set; emb.style.setProperty = prop;

  // Same slug and harness, different size updates emblem and tooltip.
  hud.update(wrap, { ...smallNode, tierRank: 'medium', tier_bundle_tier: 'medium', badge: m2 }, {}, false);
  assert.deepEqual(carrier(emb), { h: 'codex', bundle: 'opus-max', tier: 'medium', text: 'M2', bg: '#1d7348', fg: '#ffffff', title });
  hud.tip('w1');
  assert.deepEqual(carrier(tooltip.querySelector('.hb.sm')), { h: 'codex', bundle: 'opus-max', tier: 'medium', text: 'M2', bg: '#1d7348', fg: '#ffffff', title });

  // Same slug, native harness slot (server omits badge) clears all custom attributes and tier.
  hud.update(wrap, { ...smallNode, tierRank: 'large', tier_bundle_tier: 'large', badge: undefined }, {}, false);
  assert.deepEqual(carrier(emb), plain('codex'));
  assert.equal(hud.reg().w1.data.tierBundleTier, 'large');
  hud.tip('w1');
  assert.deepEqual(carrier(tooltip.querySelector('.hb.sm')), plain('codex'));

  // Bundle-level fallback without tier_bundle_tier paints without data-tier-bundle-tier.
  hud.update(wrap, { ...smallNode, tierRank: 'xlarge', tier_bundle_tier: undefined, badge: OM }, {}, false);
  assert.deepEqual(carrier(emb), custom('codex', title, null));
  assert.equal(hud.reg().w1.data.tierBundleTier, '');
});

test('composerSync matches slug, tier, and backend across same-slug size transitions and native harness clears', () => {
  const { ctx, emblem, head } = composerContext();
  const title = 'js.hb.bundle.title:opus-max,claude';

  // Matching slug + small tier + backend paints small custom badge.
  head.setAttribute('data-h', 'claude');
  WsBundleBadge.apply(head, { slug: 'opus-max', tier: 'small', text: 'S1', color: '#c0262d', title });
  ctx.lead.st = { ...ctx.lead.st, tier_bundle: 'opus-max', tier_bundle_tier: 'small' };
  ctx.leadDraw();
  assert.deepEqual(carrier(emblem), { h: 'claude', bundle: 'opus-max', tier: 'small', text: 'S1', bg: '#c0262d', fg: '#ffffff', title });

  // Transition to medium on lead state while head still holds small: mismatch clears instead of reusing small.
  ctx.lead.st = { ...ctx.lead.st, tier_bundle_tier: 'medium' };
  ctx.leadDraw();
  assert.deepEqual(carrier(emblem), plain('claude'), 'stale small carrier is never reused for medium');

  // Head updates to medium: paints medium badge.
  WsBundleBadge.apply(head, { slug: 'opus-max', tier: 'medium', text: 'M2', color: '#1d7348', title });
  ctx.leadDraw();
  assert.deepEqual(carrier(emblem), { h: 'claude', bundle: 'opus-max', tier: 'medium', text: 'M2', bg: '#1d7348', fg: '#ffffff', title });

  // Head renders native harness for large (no custom badge): clears emblem cleanly.
  WsBundleBadge.clear(head);
  head.setAttribute('data-h', 'claude');
  ctx.lead.st = { ...ctx.lead.st, tier_bundle_tier: 'large' };
  ctx.leadDraw();
  assert.deepEqual(carrier(emblem), plain('claude'));

  // Cross-backend carrier mismatch refuses to paint even when slug and tier match.
  head.setAttribute('data-h', 'codex');
  WsBundleBadge.apply(head, { slug: 'opus-max', tier: 'small', text: 'S1', color: '#c0262d', title });
  ctx.lead.st = { ...ctx.lead.st, backend: 'claude', tier_bundle: 'opus-max', tier_bundle_tier: 'small' };
  ctx.leadDraw();
  assert.deepEqual(carrier(emblem), plain('claude'));
});

test('compact composer emblem handles same-slug size transitions and native harness clears', () => {
  const compactSrc = readAssetSource('wsdashboard', 'dashboard-compact-composer.js');
  const root = makeEl('html');
  const doc = makeFakeDoc(root);
  const patchEl = el => {
    if (el && !el.append) {
      el.append = function (...args) {
        args.forEach(a => this.appendChild(typeof a === 'string' ? doc.createTextNode(a) : a));
      };
    }
    return el;
  };
  const origCreate = doc.createElement, origCreateNS = doc.createElementNS;
  doc.createElement = tag => patchEl(origCreate(tag));
  doc.createElementNS = (ns, tag) => patchEl(origCreateNS(ns, tag));
  const ctx = {
    console, Object, Array, Map, Set, Number, String, JSON, Date, Math,
    SVGNS: 'http://www.w3.org/2000/svg',
    wsT,
    window: { WsBundleBadge, addEventListener() {} },
    WsBundleBadge,
    requestAnimationFrame: fn => { fn(); return 1; },
    cancelAnimationFrame: () => {},
    setTimeout: fn => { fn(); return 1; },
    clearTimeout: () => {},
  };
  vm.createContext(ctx);
  vm.runInContext(compactSrc, ctx);
  const comp = ctx.window.WsCompactComposer.create(doc, {});
  const emb = comp.emblem;
  assert.ok(emb, 'compact composer emblem exists');

  comp.setSelection({ harness: 'codex', model: 'gpt-5', effort: 'high', tier_bundle: 'opus-max', tier_bundle_tier: 'small', badge: { text: 'S1', color: '#c0262d' } });
  assert.equal(emb.dataset.h, 'codex');
  assert.equal(emb.getAttribute('data-tier-bundle'), 'opus-max');
  assert.equal(emb.getAttribute('data-tier-bundle-tier'), 'small');
  assert.equal(emb.getAttribute('data-hb-text'), 'S1');

  comp.setSelection({ harness: 'codex', model: 'gpt-5', effort: 'high', tier_bundle: 'opus-max', tier_bundle_tier: 'medium', badge: { text: 'M2', color: '#1d7348' } });
  assert.equal(emb.getAttribute('data-tier-bundle'), 'opus-max');
  assert.equal(emb.getAttribute('data-tier-bundle-tier'), 'medium');
  assert.equal(emb.getAttribute('data-hb-text'), 'M2');

  comp.setSelection({ harness: 'codex', model: 'gpt-5', effort: 'high', tier_bundle: 'opus-max', tier_bundle_tier: 'large' });
  assert.equal(emb.dataset.h, 'codex');
  assert.equal(emb.getAttribute('data-tier-bundle'), null);
  assert.equal(emb.getAttribute('data-tier-bundle-tier'), null);
  assert.equal(emb.getAttribute('data-hb-text'), null);
});
