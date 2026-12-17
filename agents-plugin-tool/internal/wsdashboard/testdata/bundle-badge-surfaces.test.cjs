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
    hbBg: el.getAttribute('data-hb-bg'),
    bg: el.style.getPropertyValue('--hb-bg'),
    fg: el.style.getPropertyValue('--hb-fg'),
    title: el.getAttribute('title'),
  };
}
const custom = (h, title, tier = null) => ({ h, bundle: 'opus-max', tier, text: 'OM', hbBg: '1', bg: '#6a4fc4', fg: '#ffffff', title });
const plain = h => ({ h, bundle: null, tier: null, text: null, hbBg: null, bg: '', fg: '', title: null });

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
  emblem.setAttribute('data-hb-bg', '1');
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
  assert.deepEqual(carrier(emblem), { h: 'claude', bundle: 'opus-max', tier: null, text: 'OX', hbBg: '1', bg: '#d95d16', fg: '#000000', title });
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

test('HUD transitions across same-slug partial badges (text-only, color-only) and clears cleanly on native harness overrides', () => {
  const { tooltip, hud } = hudContext(true);
  const wrap = hud.build();
  const emb = wrap.querySelector('.hud-emblem');
  const title = 'js.hb.bundle.title:opus-max,codex';
  const s1 = { text: 'OM', color: '#c0262d' };
  const textOnly = { text: 'OM' };
  const colorOnly = { color: '#e0f2fe' };

  const smallNode = { id: 'w1', label: 'worker', harness: 'codex', state: 'thinking', tierRank: 'small', tier_bundle: 'opus-max', tier_bundle_tier: 'small', badge: s1 };
  hud.update(wrap, smallNode, {}, false);
  assert.deepEqual(carrier(emb), { h: 'codex', bundle: 'opus-max', tier: 'small', text: 'OM', hbBg: '1', bg: '#c0262d', fg: '#ffffff', title });
  assert.equal(hud.reg().w1.data.tierBundleTier, 'small');
  hud.tip('w1');
  assert.deepEqual(carrier(tooltip.querySelector('.hb.sm')), { h: 'codex', bundle: 'opus-max', tier: 'small', text: 'OM', hbBg: '1', bg: '#c0262d', fg: '#ffffff', title });

  // Repeated identical slot update emits zero attribute/style writes.
  const assertNoWrites = node => {
    const writes = [];
    const set = emb.setAttribute, rem = emb.removeAttribute, prop = emb.style.setProperty, remProp = emb.style.removeProperty;
    emb.setAttribute = (k, v) => { if (k !== 'data-h') writes.push('set:' + k); return set.call(emb, k, v); };
    emb.removeAttribute = k => { writes.push('rem:' + k); return rem.call(emb, k); };
    emb.style.setProperty = function (k, v) { writes.push('prop:' + k); return prop.call(this, k, v); };
    emb.style.removeProperty = function (k) { writes.push('remProp:' + k); return remProp.call(this, k); };
    hud.update(wrap, node, {}, false);
    assert.deepEqual(writes, []);
    emb.setAttribute = set; emb.removeAttribute = rem; emb.style.setProperty = prop; emb.style.removeProperty = remProp;
  };
  assertNoWrites(smallNode);

  // Full -> text-only (set bundle + harness mode): keeps data-hb-text, clears data-hb-bg and inline colors.
  const medNode = { ...smallNode, tierRank: 'medium', tier_bundle_tier: 'medium', badge: textOnly };
  hud.update(wrap, medNode, {}, false);
  assert.deepEqual(carrier(emb), { h: 'codex', bundle: 'opus-max', tier: 'medium', text: 'OM', hbBg: null, bg: '', fg: '', title });
  hud.tip('w1');
  assert.deepEqual(carrier(tooltip.querySelector('.hb.sm')), { h: 'codex', bundle: 'opus-max', tier: 'medium', text: 'OM', hbBg: null, bg: '', fg: '', title });
  assertNoWrites(medNode);

  // Text-only -> color-only (unset bundle + custom mode): clears data-hb-text, sets data-hb-bg and WCAG AA ink.
  const colorNode = { ...smallNode, tierRank: 'large', tier_bundle_tier: 'large', badge: colorOnly };
  hud.update(wrap, colorNode, {}, false);
  assert.deepEqual(carrier(emb), { h: 'codex', bundle: 'opus-max', tier: 'large', text: null, hbBg: '1', bg: '#e0f2fe', fg: '#000000', title });
  hud.tip('w1');
  assert.deepEqual(carrier(tooltip.querySelector('.hb.sm')), { h: 'codex', bundle: 'opus-max', tier: 'large', text: null, hbBg: '1', bg: '#e0f2fe', fg: '#000000', title });
  assertNoWrites(colorNode);

  // Color-only -> native harness (server omits badge) clears data-hb-bg and all bundle attributes.
  hud.update(wrap, { ...smallNode, tierRank: 'large', tier_bundle_tier: 'large', badge: undefined }, {}, false);
  assert.deepEqual(carrier(emb), plain('codex'));
  assert.equal(hud.reg().w1.data.tierBundleTier, 'large');
  hud.tip('w1');
  assert.deepEqual(carrier(tooltip.querySelector('.hb.sm')), plain('codex'));

  // Text-only -> native harness also clears cleanly.
  hud.update(wrap, medNode, {}, false);
  assert.equal(emb.getAttribute('data-hb-text'), 'OM');
  hud.update(wrap, { ...medNode, badge: undefined }, {}, false);
  assert.deepEqual(carrier(emb), plain('codex'));
  hud.tip('w1');
  assert.deepEqual(carrier(tooltip.querySelector('.hb.sm')), plain('codex'));

  // Bundle-level fallback without tier_bundle_tier paints without data-tier-bundle-tier.
  hud.update(wrap, { ...smallNode, tierRank: 'xlarge', tier_bundle_tier: undefined, badge: OM }, {}, false);
  assert.deepEqual(carrier(emb), custom('codex', title, null));
  assert.equal(hud.reg().w1.data.tierBundleTier, '');
});

test('composerSync matches slug, tier, and backend across partial (text-only, color-only) transitions and native clears', () => {
  const { ctx, emblem, head } = composerContext();
  const title = 'js.hb.bundle.title:opus-max,claude';

  // Matching slug + small tier + backend paints small custom badge.
  head.setAttribute('data-h', 'claude');
  WsBundleBadge.apply(head, { slug: 'opus-max', tier: 'small', text: 'OM', color: '#c0262d', title });
  ctx.lead.st = { ...ctx.lead.st, tier_bundle: 'opus-max', tier_bundle_tier: 'small' };
  ctx.leadDraw();
  assert.deepEqual(carrier(emblem), { h: 'claude', bundle: 'opus-max', tier: 'small', text: 'OM', hbBg: '1', bg: '#c0262d', fg: '#ffffff', title });

  // Transition to medium on lead state while head still holds small: mismatch clears instead of reusing small.
  ctx.lead.st = { ...ctx.lead.st, tier_bundle_tier: 'medium' };
  ctx.leadDraw();
  assert.deepEqual(carrier(emblem), plain('claude'), 'stale small carrier is never reused for medium');

  // Head updates to medium text-only (harness mode with bundle text): sets data-hb-text only, omits data-hb-bg.
  WsBundleBadge.apply(head, { slug: 'opus-max', tier: 'medium', text: 'OM', title });
  ctx.leadDraw();
  assert.deepEqual(carrier(emblem), { h: 'claude', bundle: 'opus-max', tier: 'medium', text: 'OM', hbBg: null, bg: '', fg: '', title });

  // Head updates to large color-only (unset bundle + custom mode): omits data-hb-text, sets data-hb-bg and WCAG AA ink.
  WsBundleBadge.apply(head, { slug: 'opus-max', tier: 'large', color: '#e0f2fe', title });
  ctx.lead.st = { ...ctx.lead.st, tier_bundle_tier: 'large' };
  ctx.leadDraw();
  assert.deepEqual(carrier(emblem), { h: 'claude', bundle: 'opus-max', tier: 'large', text: null, hbBg: '1', bg: '#e0f2fe', fg: '#000000', title });

  // Clearing from color-only removes data-hb-bg and inline vars cleanly.
  WsBundleBadge.clear(head);
  head.setAttribute('data-h', 'claude');
  ctx.leadDraw();
  assert.deepEqual(carrier(emblem), plain('claude'));

  // Cross-backend carrier mismatch refuses to paint even when slug and tier match.
  head.setAttribute('data-h', 'codex');
  WsBundleBadge.apply(head, { slug: 'opus-max', tier: 'small', color: '#c0262d', title });
  ctx.lead.st = { ...ctx.lead.st, backend: 'claude', tier_bundle: 'opus-max', tier_bundle_tier: 'small' };
  ctx.leadDraw();
  assert.deepEqual(carrier(emblem), plain('claude'));
});

test('leadSwapped head callback updates composer emblem from rendered head carrier before pending state fetch completes', () => {
  const root = makeEl('html');
  const doc = makeFakeDoc(root);
  const rHead = makeEl('div'); rHead.id = 'r-head';
  const tph = makeEl('span', 'tph tph-id');
  tph.setAttribute('data-h', 'claude');
  tph.setAttribute('data-process-running', '0');
  rHead.appendChild(tph);
  doc.body.appendChild(rHead);
  doc._register(rHead);

  const trigger = makeEl('button', 'harness-trigger'); trigger.id = 'composer-harness';
  const emblem = makeEl('span', 'hud-emblem hb');
  emblem.setAttribute('data-h', 'claude');
  trigger.appendChild(emblem);
  trigger.appendChild(makeEl('span', 'harness-value'));
  doc.body.appendChild(trigger);
  doc._register(trigger);

  function mountHeadCarrier(attrs) {
    for (const child of rHead.children.slice()) {
      if (child.id === 'head-hb') child.remove();
    }
    delete doc._byId['head-hb'];
    const el = makeEl('i');
    el.id = 'head-hb';
    el.hidden = true;
    for (const [k, v] of Object.entries(attrs)) {
      if (k === 'style') {
        for (const [pk, pv] of Object.entries(v)) el.style.setProperty(pk, pv);
      } else if (v !== null && v !== undefined) {
        el.setAttribute(k, v);
      }
    }
    rHead.appendChild(el);
    doc._register(el);
    return el;
  }

  const pendingFetches = [];
  const resets = [];
  const ctx = {
    console, Object, Array, Map, Set, Number, String, JSON, Date, Math, encodeURIComponent,
    doc, document: doc, root, rid: 'sess1', wsT, wsTn: (k, n) => k + ':' + n,
    $: id => doc.$(id),
    hostedPage: true, handedPage: false, compact: false, rp: {}, convo: null,
    subagentClosing: {},
    region: () => null,
    sessionCurrent: () => () => true,
    onSessionReset: fn => resets.push(fn),
    leadActions: new Set(), supChoices: { harnesses: [{ harness: 'claude' }, { harness: 'codex' }] },
    lead: {
      st: { id: 'sess1', lead: true, can_control: true, backend: 'claude', model: 'opus', effort: 'max', status: 'idle', tier_bundle: 'opus-max', tier_bundle_tier: 'small' },
      gone: false, busy: false, again: false, key: '', cards: {}, answered: {}, approvalChanged: false,
    },
    leadErr: (s, t) => t || 'HTTP ' + s, harnessSwitchErr: (s, t) => t || 'HTTP ' + s, toast: () => {},
    tkFetch: (url, _opts, done) => pendingFetches.push({ url, done }),
    lmenuHide: () => {}, lmenuFloat: () => {},
    harnessSwitchCurrentSupported: () => true, harnessSwitchChoices: () => [{ harness: 'codex' }],
    supHarness: () => null, leadModelEntries: () => [], leadEfforts: () => [], leadChoices: () => {},
    railPost: () => {},
    WsRail: { handedNotice: () => null },
    mk: (tag, cls, text) => makeEl(tag, cls, text),
    location: { origin: 'http://localhost:1234', href: '' },
    window: { WsBundleBadge, fetch: () => {}, addEventListener() {} },
  };
  vm.createContext(ctx);
  vm.runInContext(popSrc + '\n' + leadsSrc + '\nvar swapTest = { leadSwapped: leadSwapped, leadDraw: leadDraw };\n', ctx);

  const title = 'js.hb.bundle.title:opus-max,claude';
  mountHeadCarrier({
    'data-h': 'claude',
    'data-tier-bundle': 'opus-max',
    'data-tier-bundle-tier': 'small',
    'data-hb-text': 'OM',
    'data-hb-bg': '1',
    style: { '--hb-bg': '#c0262d', '--hb-fg': '#ffffff' },
    title: 'opus-max bundle · runs on claude',
  });
  ctx.swapTest.leadDraw();
  assert.deepEqual(carrier(emblem), { h: 'claude', bundle: 'opus-max', tier: 'small', text: 'OM', hbBg: '1', bg: '#c0262d', fg: '#ffffff', title });
  assert.equal(pendingFetches.length, 0);

  // Swap head carrier to text-only (harness mode) and fire real leadSwapped('head') before state fetch settles.
  mountHeadCarrier({
    'data-h': 'claude',
    'data-tier-bundle': 'opus-max',
    'data-tier-bundle-tier': 'small',
    'data-hb-text': 'OM',
    title: 'opus-max bundle · runs on claude',
  });
  ctx.swapTest.leadSwapped('head');
  assert.equal(pendingFetches.length, 1, 'leadSwapped("head") starts async /agents fetch');
  assert.equal(pendingFetches[0].url, '/agents/sess1');
  assert.equal(ctx.lead.busy, true);
  assert.deepEqual(carrier(emblem), { h: 'claude', bundle: 'opus-max', tier: 'small', text: 'OM', hbBg: null, bg: '', fg: '', title }, 'replacement to text-only takes effect before pending state fetch completes');

  // Swap head carrier to color-only (unset bundle + custom mode) while state fetch is still pending.
  mountHeadCarrier({
    'data-h': 'claude',
    'data-tier-bundle': 'opus-max',
    'data-tier-bundle-tier': 'small',
    'data-hb-bg': '1',
    style: { '--hb-bg': '#e0f2fe', '--hb-fg': '#000000' },
    title: 'opus-max bundle · runs on claude',
  });
  ctx.swapTest.leadSwapped('head');
  assert.equal(pendingFetches.length, 1, 'coalesces behind in-flight fetch');
  assert.deepEqual(carrier(emblem), { h: 'claude', bundle: 'opus-max', tier: 'small', text: null, hbBg: '1', bg: '#e0f2fe', fg: '#000000', title }, 'replacement to color-only takes effect before pending state fetch completes');

  // Swap head carrier to native fallback (no badge attributes) while state fetch is still pending.
  mountHeadCarrier({ 'data-h': 'claude' });
  ctx.swapTest.leadSwapped('head');
  assert.deepEqual(carrier(emblem), plain('claude'), 'clearing takes effect before pending state fetch completes');

  // Even when the pending fetch completes with the prior bundle metadata, the rendered head carrier keeps it cleared.
  pendingFetches[0].done(200, { ...ctx.lead.st });
  assert.deepEqual(carrier(emblem), plain('claude'));
});

test('compact composer emblem handles partial (text-only, color-only) transitions and native harness clears', () => {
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

  comp.setSelection({ harness: 'codex', model: 'gpt-5', effort: 'high', tier_bundle: 'opus-max', tier_bundle_tier: 'small', badge: { text: 'OM', color: '#c0262d' } });
  assert.equal(emb.dataset.h, 'codex');
  assert.equal(emb.getAttribute('data-tier-bundle'), 'opus-max');
  assert.equal(emb.getAttribute('data-tier-bundle-tier'), 'small');
  assert.equal(emb.getAttribute('data-hb-text'), 'OM');
  assert.equal(emb.getAttribute('data-hb-bg'), '1');
  assert.equal(emb.style.getPropertyValue('--hb-bg'), '#c0262d');
  assert.equal(emb.style.getPropertyValue('--hb-fg'), '#ffffff');

  // Same-slug transition to text-only (harness mode with bundle text).
  comp.setSelection({ harness: 'codex', model: 'gpt-5', effort: 'high', tier_bundle: 'opus-max', tier_bundle_tier: 'medium', badge: { text: 'OM' } });
  assert.equal(emb.getAttribute('data-tier-bundle'), 'opus-max');
  assert.equal(emb.getAttribute('data-tier-bundle-tier'), 'medium');
  assert.equal(emb.getAttribute('data-hb-text'), 'OM');
  assert.equal(emb.getAttribute('data-hb-bg'), null);
  assert.equal(emb.style.getPropertyValue('--hb-bg'), '');
  assert.equal(emb.style.getPropertyValue('--hb-fg'), '');

  // Same-slug/tier cache key also distinguishes text-only -> color-only transitions.
  comp.setSelection({ harness: 'codex', model: 'gpt-5', effort: 'high', tier_bundle: 'opus-max', tier_bundle_tier: 'medium', badge: { color: '#e0f2fe' } });
  assert.equal(emb.getAttribute('data-tier-bundle'), 'opus-max');
  assert.equal(emb.getAttribute('data-tier-bundle-tier'), 'medium');
  assert.equal(emb.getAttribute('data-hb-text'), null);
  assert.equal(emb.getAttribute('data-hb-bg'), '1');
  assert.equal(emb.style.getPropertyValue('--hb-bg'), '#e0f2fe');
  assert.equal(emb.style.getPropertyValue('--hb-fg'), '#000000');

  // Native harness override clears data-hb-bg and bundle attributes from color-only state.
  comp.setSelection({ harness: 'codex', model: 'gpt-5', effort: 'high', tier_bundle: 'opus-max', tier_bundle_tier: 'large' });
  assert.equal(emb.dataset.h, 'codex');
  assert.equal(emb.getAttribute('data-tier-bundle'), null);
  assert.equal(emb.getAttribute('data-tier-bundle-tier'), null);
  assert.equal(emb.getAttribute('data-hb-text'), null);
  assert.equal(emb.getAttribute('data-hb-bg'), null);
  assert.equal(emb.style.getPropertyValue('--hb-bg'), '');
  assert.equal(emb.style.getPropertyValue('--hb-fg'), '');

  // Text-only -> manual clear (no tier_bundle) also clears cleanly while keeping native harness.
  comp.setSelection({ harness: 'codex', model: 'gpt-5', effort: 'high', tier_bundle: 'opus-max', tier_bundle_tier: 'medium', badge: { text: 'OM' } });
  assert.equal(emb.getAttribute('data-hb-text'), 'OM');
  comp.setSelection({ harness: 'codex', model: 'o3', effort: 'high' });
  assert.equal(emb.dataset.h, 'codex');
  assert.equal(emb.getAttribute('data-tier-bundle'), null);
  assert.equal(emb.getAttribute('data-tier-bundle-tier'), null);
  assert.equal(emb.getAttribute('data-hb-text'), null);
  assert.equal(emb.getAttribute('data-hb-bg'), null);
});

test('compact composer formats pi-rpc as Pi in title and aria-label while keeping data-h canonical and falling back without WsBundleBadge', () => {
  const compactSrc = readAssetSource('wsdashboard', 'dashboard-compact-composer.js');
  function createComposer(withBadge) {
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
      window: withBadge ? { WsBundleBadge, addEventListener() {} } : { addEventListener() {} },
      requestAnimationFrame: fn => { fn(); return 1; },
      cancelAnimationFrame: () => {},
      setTimeout: fn => { fn(); return 1; },
      clearTimeout: () => {},
    };
    if (withBadge) ctx.WsBundleBadge = WsBundleBadge;
    vm.createContext(ctx);
    vm.runInContext(compactSrc, ctx);
    return ctx.window.WsCompactComposer.create(doc, {});
  }

  const withMod = createComposer(true);
  const hb = withMod.emblem.parentNode;
  withMod.setSelection({ harness: 'pi-rpc', model: 'pi-m', effort: 'high' });
  assert.equal(withMod.emblem.dataset.h, 'pi-rpc');
  assert.equal(hb.title, 'Harness: Pi');
  assert.equal(hb.getAttribute('aria-label'), 'Harness: Pi');

  withMod.setSelection({ harness: 'pi-rpc', model: 'pi-m', effort: 'high', tier_bundle: 'opus-max', tier_bundle_tier: 'small', badge: { text: 'OM', color: '#c0262d' } });
  assert.equal(withMod.emblem.dataset.h, 'pi-rpc');
  assert.equal(withMod.emblem.getAttribute('data-tier-bundle'), 'opus-max');
  assert.equal(withMod.emblem.getAttribute('data-tier-bundle-tier'), 'small');
  assert.equal(withMod.emblem.getAttribute('title'), 'opus-max bundle · runs on Pi');
  assert.equal(hb.title, 'Harness: Pi');
  assert.equal(hb.getAttribute('aria-label'), 'Harness: Pi');

  const noMod = createComposer(false);
  const noModHb = noMod.emblem.parentNode;
  noMod.setSelection({ harness: 'pi-rpc', model: 'pi-m', effort: 'high' });
  assert.equal(noMod.emblem.dataset.h, 'pi-rpc');
  assert.equal(noModHb.title, 'Harness: pi-rpc');
  assert.equal(noModHb.getAttribute('aria-label'), 'Harness: pi-rpc');
});
