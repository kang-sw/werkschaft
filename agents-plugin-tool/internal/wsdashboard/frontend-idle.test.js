const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./testdata/asset-source.cjs');

const dashboard = path.join(__dirname, 'assets');
const whiteboard = path.join(__dirname, '../wswhiteboard/assets');
function read(dir, file) { return fs.readFileSync(path.join(dir, file), 'utf8'); }
function readDashboardCoreCss() {
  return ['dashboard.css', 'dashboard-status.css', 'dashboard-user-alert.css']
    .map(file => read(dashboard, file))
    .join('');
}
function readRailCss() {
  return ['dashboard-rail.css', 'dashboard-rail-tree.css', 'dashboard-rail-overlays.css', 'dashboard-rail-popovers.css']
    .map(file => read(dashboard, file))
    .concat(['dashboard-rail-leads.css', 'dashboard-gallery.css'].map(file => readAssetSource('wsdashboard', file)))
    .join('');
}
function readConversationCss() {
  return ['dashboard-conversation.css', 'dashboard-composer.css', 'dashboard-composer-input.css', 'dashboard-conv-trace.css', 'dashboard-conv-turns.css'].map(f => readAssetSource('wsdashboard', f)).join('');
}

test('whiteboard clock skips hidden pages and catches up once shown', () => {
  const code = read(whiteboard, 'ago.js');
  let now = 61000, paused = false, queries = 0, timer, starts = 0, stops = 0;
  const handlers = {};
  const clock = { textContent: '', getAttribute() { return '1000'; } };
  const document = {
    hidden: false,
    documentElement: { hasAttribute(name) { return name === 'data-animation-paused' && paused; } },
    querySelectorAll(selector) { queries++; return selector === 'time.tago[data-at]' ? [clock] : []; },
    addEventListener(type, fn) { (handlers[type] ||= []).push(fn); }
  };
  const window = { wsT: true, wbBodyAgeHover: true };
  const context = { window, document, wsT: (key, n) => key + (n === undefined ? '' : ':' + n), Date: { now: () => now }, setInterval(fn) { starts++; timer = fn; return starts; }, clearInterval() { stops++; timer = null; } };
  vm.createContext(context);
  vm.runInContext(code, context);
  assert.equal(clock.textContent, 'js.wb.ago.min:1');
  document.hidden = true;
  now = 181000;
  const before = queries;
  handlers.visibilitychange[0]();
  assert.equal(timer, null);
  assert.equal(stops, 1);
  window.wbAgo(document);
  assert.equal(queries, before);
  assert.equal(clock.textContent, 'js.wb.ago.min:1');
  document.hidden = false; paused = true;
  handlers.visibilitychange[0]();
  assert.equal(timer, null);
  assert.equal(queries, before);
  paused = false;
  handlers['ws-page-visibility'][0]();
  assert.equal(starts, 2);
  assert.equal(clock.textContent, 'js.wb.ago.min:3');
  vm.runInContext(code, context);
  assert.equal(handlers.visibilitychange.length, 1);
  assert.equal(handlers['ws-page-visibility'].length, 1);
  assert.equal(starts, 2, 're-executing the asset does not add a clock');
  paused = true; handlers['ws-page-visibility'][0]();
  assert.equal(timer, null);
});

test('dashboard tick interval stops and restarts across visibility changes', () => {
  const code = read(dashboard, 'dashboard-ticks.js');
  const block = code.match(/  var tickTimer = null;[\s\S]*?  syncTickTimer\(\);/)[0];
  const handlers = {}, active = new Map(); let id = 0, ticks = 0;
  const doc = { hidden: false, addEventListener(type, fn) { handlers[type] = fn; } };
  const ctx = { doc, tickSets: null, tickLast: 0, shHidden: false, docHidden() { return doc.hidden; }, tickTimes() { ticks++; },
    setInterval(fn) { active.set(++id, fn); return id; }, clearInterval(n) { active.delete(n); } };
  vm.runInNewContext(block, ctx);
  assert.equal(active.size, 1); assert.equal(ticks, 1);
  ctx.shHidden = true; handlers['ws-page-visibility']();
  assert.equal(active.size, 0);
  doc.hidden = true; ctx.shHidden = false; handlers['ws-page-visibility']();
  assert.equal(active.size, 0);
  doc.hidden = false; handlers['ws-page-visibility'](); handlers['ws-page-visibility']();
  assert.equal(active.size, 1); assert.equal(ticks, 3);
});

test('idle CSS bounds animation rates and contains without paint or size containment', () => {
  const base = readDashboardCoreCss();
  const rail = readRailCss();
  const conversation = readConversationCss();
  const layout = readAssetSource('wsdashboard', 'dashboard-layout.css');
  const clocks = readAssetSource('wswhiteboard', 'page-items.css');
  assert.match(read(dashboard, 'dashboard-motion.css'), /ws-step-rot var\(--T6\) steps\(6, end\) infinite/);
  assert.doesNotMatch(base, /@keyframes dash-(?:spin|pulse)/);
  assert.match(read(dashboard, 'dashboard-motion.css'), /animation: ws-ring-chase/);
  assert.doesNotMatch(rail, /sbn-breathe-soft|drop-shadow\(/);
  assert.match(conversation, /ws-step-rot var\(--T6\) steps\(6, end\) infinite/);
  assert.match(read(dashboard, 'dashboard-motion.css'), /:root\[data-animation-paused\][^{]+\{\s*animation-play-state: paused/);
  assert.match(conversation, /\.composer \{ contain: layout style;/);
  // The board column takes no containment: the descendant :has() that
  // released it re-matched the whole board on every DOM change. Uncontained,
  // fixed sheets and popovers use the viewport, and Files, portaled to body,
  // keeps its toolbar controls above the body-level scrim.
  assert.doesNotMatch(layout, /#bcol[^{]*\{[^}]*contain/);
  assert.doesNotMatch(layout, /#bcol:has\(/);
  const board = read(dashboard, 'dashboard-board-mount.js');
  assert.match(board, /sheet\.id = "toolbar-files"/);
  assert.match(board, /doc\.body\.appendChild\(sheet\)/);
  assert.match(clocks, /time\.tago, time\.entry-at\[data-at\] \{[^}]*contain: layout style;/);
});

test('SVG perimeter chase uses stepped compositor transforms and freezes descendants visibly', () => {
  const motion = read(dashboard, 'dashboard-motion.css') + read(whiteboard, 'page.css');
  const all = readDashboardCoreCss() + readConversationCss() + read(dashboard, 'dashboard-exec-hud.css') + readRailCss();
  assert.doesNotMatch(all, /@keyframes (?:hbspin|hud-spin|xh-spin|hud-hold-breathe|hud-perm-pulse|sbn-breathe-soft)\b/);
  assert.doesNotMatch(all, /@property --d-hud-ring-(?:arc|tip)/);
  assert.match(motion, /@keyframes ws-ring-chase\s*\{\s*to\s*\{\s*transform: rotate\(360deg\);/);
  assert.match(motion, /animation: ws-ring-chase var\(--T8\) steps\(8, end\) infinite/);
  assert.match(motion, /\.ws-ring-tail\s*\{[^}]*stroke-dasharray: 30 50;[^}]*opacity: \.5;/);
  assert.match(motion, /\.ws-ring-head\s*\{[^}]*stroke-dasharray: 10 70;[^}]*stroke-width: 2;/);
  assert.match(motion, /:root\[data-animation-paused\]/);
  assert.match(motion, /@media \(prefers-reduced-motion: reduce\)/);
  assert.match(motion, /animation-play-state: paused !important/);
});

test('continuous motion stays off the main thread: hidden subtrees pause and no bar animates width', () => {
  const rail = readRailCss();
  const drawer = read(dashboard, 'dashboard-drawer.css');
  const tracker = readAssetSource('wsdashboard', 'tracker.css');
  const conversation = readConversationCss();
  const diff = read(whiteboard, 'page-panel-diff.css');
  // An animation under a visibility: hidden target cannot be composited and ticks every frame.
  const pause = ' { animation-play-state: paused !important; }';
  assert(rail.includes(':root:not(.rail-open) .rail *::after' + pause), 'closed rail drawer pauses');
  assert.doesNotMatch(drawer, /\.dr-clip/, 'retired drawer has no animated subtree');
  assert(tracker.includes('.tk.tk-drawer:not(.open) .tk-dr-clip *::after' + pause), 'closed tracker drawer pauses');
  assert(conversation.includes('.agisland:not([data-mode="compact"]):not([data-mode="full"].agp-has-run) > .agcompact *::after' + pause), 'hidden compact HUD pauses');
  assert(conversation.includes('.agisland:not([data-mode="loading"]) > .agloading *::after' + pause), 'hidden loading HUD pauses');
  const media = rail.indexOf('@media (max-width: 1599.98px) {');
  assert(media >= 0 && rail.indexOf(':root:not(.rail-open) .rail *,', media) > media, 'the rail pauses only where it is a hidden drawer');
  // Bars and fills grow by transform, never by an animated width or left.
  assert.match(rail, /\.gal-pullfill \{[^}]*width: 100%;[^}]*transform: scaleX\(0\);[^}]*transition: transform \.06s linear;/);
  assert.match(diff, /\.pdg-bar \{[^}]*transition: transform \.1s;/);
  assert.match(diff, /\.pdg-hit:hover \.pdg-bar[^{]*\{ transform: scaleX\(1\.6667\); \}/);
  assert.doesNotMatch(diff + rail + conversation, /transition: [^;}]*\b(width|left) \.(06|1|12)s/);
  assert.doesNotMatch(conversation.match(/\.sb-bar \.fill \{[^}]*\}/)[0], /transition/);
  assert.match(readAssetSource('wsdashboard', 'cards.js'), /fill\.style\.transform = f/);
});

test('HUD node animations pause when hidden and disable under reduced motion', () => {
  const base = readDashboardCoreCss();
  const conversation = readConversationCss();
  const motion = read(dashboard, 'dashboard-motion.css') + read(whiteboard, 'page.css');
  assert.match(motion, /@media \(prefers-reduced-motion: reduce\)[\s\S]*animation-play-state: paused !important/);

  const voice = read(dashboard, 'dashboard-voice.css');
  const pulse = read(whiteboard, 'page.css').match(/@keyframes ws-led-blink\s*\{[^}]+\}[^}]+\}/);
  assert(pulse, 'missing shared stepped voice LED');
  assert.doesNotMatch(pulse[0], /box-shadow|width|height|left|top|--[a-z]/, 'cvox-pulse animates only opacity/transform');
  assert.match(voice, /:root\[data-animation-paused\]\s+\.cvox-cap\[data-state\]\s+\.cvox-dot\s*\{\s*animation-play-state:\s*paused !important;\s*\}/);
  assert.match(voice, /@media \(prefers-reduced-motion: reduce\)\s*\{[^@]*\.cvox-cap\[data-state\]\s+\.cvox-dot\s*\{\s*animation:\s*none !important;\s*\}/);

  const ep = read(dashboard, 'dashboard-ephemeral.css');
  const epPulse = ep.match(/^@keyframes ep-pulse\b[\s\S]*?\n\}/m);
  assert(epPulse, 'missing @keyframes ep-pulse');
  assert.doesNotMatch(epPulse[0], /box-shadow|width|height|left|top|--[a-z]/, 'ep-pulse animates only opacity/transform');
  assert.match(ep, /\.ep-trigger\[data-state="on"\] \.ep-dot\s*\{[^}]*animation:\s*none;/);
  assert.match(ep, /:root\[data-animation-paused\] \.ep-trigger\[data-state="on"\] \.ep-dot,\s*:root\[data-animation-paused\] \.ep-st\.ep-st-on::before,[\s\S]*?animation-play-state:\s*paused !important;/);
  assert.match(ep, /@media \(prefers-reduced-motion: reduce\)\s*\{[\s\S]*?\.ep-trigger\[data-state="on"\] \.ep-dot,\s*\.ep-st\.ep-st-on::before[\s\S]*?animation:\s*none !important;/);
});

function findForbiddenHas(css, file) {
  const src = css.replace(/\/\*[\s\S]*?\*\//g, '');
  const violations = [];
  const highAncestorRe = /(?:^|(?<![a-zA-Z0-9_-]))(:root|html|body|\.dash|\.dbody|\.dwrap|\.dgrid)(?![a-zA-Z0-9_-])/;
  const stripBrackets = s => {
    let out = '', depth = 0, open = '';
    for (let i = 0; i < s.length; i++) {
      const ch = s[i];
      if (!depth && (ch === '[' || ch === '(')) { depth = 1; open = ch; continue; }
      if (depth) {
        if (ch === open) depth++;
        else if ((open === '[' && ch === ']') || (open === '(' && ch === ')')) depth--;
        continue;
      }
      out += ch;
    }
    return out;
  };
  const topBranches = body => {
    const out = []; let depth = 0, start = 0;
    for (let i = 0; i < body.length; i++) {
      const ch = body[i];
      if (ch === '(' || ch === '[') depth++;
      else if (ch === ')' || ch === ']') depth--;
      else if (depth === 0 && ch === ',') { out.push(body.slice(start, i)); start = i + 1; }
    }
    out.push(body.slice(start));
    return out;
  };
  const compoundBefore = pos => {
    let i = pos - 1;
    const parts = [];
    while (i >= 0) {
      const ch = src[i];
      if (ch === ')' || ch === ']') {
        const close = ch, open = ch === ')' ? '(' : '[';
        let depth = 1, end = i;
        i--;
        while (i >= 0 && depth > 0) {
          if (src[i] === close) depth++;
          else if (src[i] === open) depth--;
          i--;
        }
        parts.unshift(src.slice(i + 1, end + 1));
        continue;
      }
      if (ch === '(') {
        i--;
        while (i >= 0 && /[a-zA-Z0-9_-]/.test(src[i])) i--;
        if (i >= 0 && src[i] === ':') i--;
        continue;
      }
      if (/[\s,>+~{};]/.test(ch)) {
        if (ch === ',' || /\s/.test(ch)) {
          let j = i, depth = 0, foundOpen = -1;
          while (j >= 0) {
            const c = src[j];
            if (c === ')' || c === ']') depth++;
            else if (c === '(' || c === '[') {
              if (depth === 0) { foundOpen = j; break; }
              depth--;
            } else if (depth === 0 && (c === '{' || c === '}' || c === ';')) break;
            j--;
          }
          if (foundOpen >= 0 && src[foundOpen] === '(') {
            const branch = src.slice(foundOpen + 1, pos);
            const cur = topBranches(branch).at(-1).trim();
            if (cur === '' || !/[\s>+~]/.test(cur)) { i = foundOpen; continue; }
          }
        }
        break;
      }
      parts.unshift(ch);
      i--;
    }
    return parts.join('');
  };
  const re = /:has\(/g;
  let m;
  while ((m = re.exec(src))) {
    const start = m.index, bodyStart = start + 5;
    let depth = 1, end = bodyStart;
    while (end < src.length && depth > 0) {
      if (src[end] === '(') depth++;
      else if (src[end] === ')') depth--;
      end++;
    }
    const body = src.slice(bodyStart, end - 1);
    const expr = src.slice(start, end);
    if (topBranches(body).some(b => /^\s*[+~]/.test(b))) {
      violations.push(`${file}: sibling ${expr}`);
    }
    if (/:empty\b/.test(body)) {
      violations.push(`${file}: :empty inside ${expr}`);
    }
    const compound = stripBrackets(compoundBefore(start));
    if (highAncestorRe.test(compound)) {
      violations.push(`${file}: high-ancestor ${compound}${expr}`);
    }
  }
  return violations;
}

test('CSS avoids high-cost :has() selectors across dashboard and whiteboard assets', () => {
  // Verify the detector catches each forbidden class while permitting local component :has().
  assert.equal(findForbiddenHas('.a:has(+ .b) {}', 'x.css').length, 1);
  assert.equal(findForbiddenHas('.a:has(~ .b) {}', 'x.css').length, 1);
  assert.equal(findForbiddenHas('.a:has(> .b:empty) {}', 'x.css').length, 1);
  assert.equal(findForbiddenHas(':root[data-x]:has(.b) {}', 'x.css').length, 1);
  assert.equal(findForbiddenHas('body:has(.b) {}', 'x.css').length, 1);
  assert.equal(findForbiddenHas('.dgrid:is(.live, :has(> #c)) {}', 'x.css').length, 1);
  assert.equal(findForbiddenHas('.dgrid.live > .bcol:has(> .r-board > .empty) {}', 'x.css').length, 0);
  assert.equal(findForbiddenHas('.dgrid.live > .agisland[data-mode="compact"]:is(:hover, :has(> .agcompact:focus-visible)) {}', 'x.css').length, 0);

  const violations = [];
  for (const [label, dir] of [['wsdashboard', dashboard], ['wswhiteboard', whiteboard]]) {
    for (const file of fs.readdirSync(dir).filter(f => f.endsWith('.css')).sort()) {
      violations.push(...findForbiddenHas(read(dir, file), `${label}/${file}`));
    }
  }
  assert.deepEqual(
    violations,
    [],
    'Forbidden :has() selectors violate ai-docs/manuals/performance.md (replace with explicit data-* / hidden / :empty):\n' + violations.join('\n')
  );
});

test('exec HUD 1-second tick skips layout when elapsed digit length is unchanged', () => {
  const css = read(dashboard, 'dashboard-exec-hud.css');
  assert.match(css, /^\.xel\s*\{[^}]*font-variant-numeric:\s*tabular-nums;/m);

  const js = readAssetSource('wsdashboard', 'dashboard-exec-hud.js');
  const fmtFn = js.match(/\n  function xhFmtElapsed\([\s\S]*?\n  \}/)[0];
  const renderFn = js.match(/\n  function xhRender\([\s\S]*?\n  \}/)[0];
  const tickFn = js.match(/\n  function xhTickText\([\s\S]*?\n  \}/)[0];

  let now = 5000, layouts = 0, textWrites = 0, textVal = '';
  const elapsedNode = {
    getAttribute(k) { return k === 'data-xsince' ? '0' : null; },
    get textContent() { return textVal; },
    set textContent(v) { textWrites++; textVal = v; }
  };
  const group = {
    contains() { return false; },
    appendChild() {},
    firstChild: null,
    insertBefore() {},
    removeChild() {},
    set textContent(_) {}
  };
  const job = { id: 'j1', started_at: 0 };
  // The owner model's strip view (exec-hud-model.ts) for one running job.
  const strip = { jobs: [job], total: 1, quiet: 0, attention: 0, worst: '', lead: null, first: job, ticking: true, nextDeadline: 0 };
  const ctx = {
    Date: { now: () => now },
    window: {},
    doc: { activeElement: null },
    xhEnabled: true, xhAbsent: false, xhSig: '', xhHidden: false,
    xhVis: [], xhSlots: [], xhJobs: [job], xhGroup: group, xhMore: {}, xhAgg: {},
    xhTip: null, xhPeekEl: null, XH_MAX_CHIPS: 3,
    xoModel: { size: 1 }, xhStrip: null, xhSlotById: Object.create(null), xhPeekSince: null,
    xhPendingHeld: null, xhPendingHeldFrom: null, xhTipFollowPending: false,
    xhVisible() { ctx.xhStrip = strip; return [job]; },
    xhChipSig: (j) => j.id + ':running:' + j.started_at,
    xhChipExpanded() {},
    xhTipFollow() {},
    xhGroupEl: () => group,
    xhSt: () => 'running',
    xhPeekOpen: () => false,
    xhPeekId: () => '',
    xhBuildChip: () => { textVal = '0:05'; return {}; },
    xhLayout() { layouts++; },
    xhSchedule() {},
    xhPeekSync() {},
    xhButtons: () => [],
    q(sel, root) { return root === group && sel === '[data-xsince]' ? [elapsedNode] : []; }
  };
  vm.createContext(ctx);
  vm.runInContext(fmtFn + '\n' + renderFn + '\n' + tickFn, ctx);

  ctx.xhRender(false);
  assert.equal(layouts, 1, 'initial build lays out once');
  assert.equal(textVal, '0:05');

  now = 6000;
  ctx.xhRender(false);
  assert.equal(textVal, '0:06');
  assert.equal(textWrites, 1);
  assert.equal(layouts, 1, 'same-length tick skips xhLayout');

  ctx.xhRender(false);
  assert.equal(textWrites, 1, 'unchanged elapsed string skips DOM textContent write');
  assert.equal(layouts, 1);

  now = 600000;
  ctx.xhRender(false);
  assert.equal(textVal, '10:00');
  assert.equal(layouts, 2, 'digit-length change triggers xhLayout');
});

test('explicit state attributes sync across consent banner, settings popover, audit badges, and whiteboard gaps', () => {
  const makeAttrs = () => {
    const map = new Map();
    return {
      setAttribute(k, v) { map.set(k, String(v)); },
      removeAttribute(k) { map.delete(k); },
      hasAttribute(k) { return map.has(k); },
      getAttribute(k) { return map.has(k) ? map.get(k) : null; }
    };
  };

  // 1. Account consent banner -> :root[data-account-banner]
  const schedulerSource = require('./testdata/scheduler-source.cjs');
  const streamJs = readAssetSource('wsdashboard', 'dashboard-stream.js');
  const consentFn = streamJs.match(/\n  function setConsentBannerHidden\([\s\S]*?\n  \}/)[0];
  class BannerEl {
    constructor(h) { this._h = h; this.hidden = true; }
    get offsetHeight() { return this._h; }
    set offsetHeight(v) { this._h = v; }
    getBoundingClientRect() { return { height: this._h }; }
  }
  const styleProps = new Map();
  let styleWriteCount = 0;
  const root = Object.assign(makeAttrs(), {
    style: {
      setProperty(k, v) { styleWriteCount++; styleProps.set(k, v); },
      removeProperty(k) { styleProps.delete(k); },
      getPropertyValue(k) { return styleProps.get(k) || ''; }
    }
  });
  const consentBanner = new BannerEl(42);
  const consentROs = [];
  class BannerResizeObserver {
    constructor(cb) { this.cb = cb; this.disconnected = 0; consentROs.push(this); }
    observe() {}
    disconnect() { this.disconnected++; }
  }
  const consentWin = {
    Element: BannerEl,
    HTMLElement: BannerEl,
    requestAnimationFrame: () => 1,
    cancelAnimationFrame: () => {},
    wsLayoutPhaseAssert: 'record'
  };
  const consentCtx = {
    window: consentWin, root, consentBanner, consentResize: null,
    consentBannerHeight: '', consentBannerPending: '', consentBannerDirty: false, consentPhaseOwner: {},
    doc: { hidden: false },
    ResizeObserver: BannerResizeObserver
  };
  vm.createContext(consentCtx);
  vm.runInContext(schedulerSource(), consentCtx);
  vm.runInContext(consentFn, consentCtx);
  // Sanity-check that BannerEl prototype instrumentation catches write-phase geometry reads.
  consentCtx.wsWritePhase(() => { void consentBanner.offsetHeight; }, { owner: {}, key: 'sanity' });
  consentCtx.wsLayoutFlush();
  assert.ok(consentWin.wsLayoutScheduler.violations.length > 0, 'instrumented BannerEl catches write-phase reads');
  consentWin.wsLayoutScheduler.violations.length = 0;
  consentCtx.setConsentBannerHidden(false);
  assert.equal(root.hasAttribute('data-account-banner'), true);
  // Burst / unrounded / identical / missing-entry observer callbacks coalesce onto wsWritePhase.
  const cRo = consentROs[0];
  cRo.cb([]);
  cRo.cb([{}]);
  cRo.cb([{ borderBoxSize: [] }]);
  assert.equal(styleWriteCount, 0, 'missing entry/borderBoxSize[0] writes nothing without throwing');
  cRo.cb([{ borderBoxSize: [{ blockSize: 41.2 }] }]);
  cRo.cb([{ borderBoxSize: [{ blockSize: 41.8 }] }]);
  assert.equal(styleWriteCount, 0, 'banner height write defers to wsWritePhase');
  consentCtx.wsLayoutFlush();
  assert.equal(styleProps.get('--account-banner-height'), '42px', 'banner height rounds with Math.ceil');
  assert.equal(styleWriteCount, 1, 'burst callbacks coalesce to a single write');
  // Identical rounded height writes nothing.
  cRo.cb([{ borderBoxSize: [{ blockSize: 41.3 }] }]);
  consentCtx.wsLayoutFlush();
  assert.equal(styleWriteCount, 1, 'identical rounded banner height performs zero redundant writes');
  // Same-frame A -> B -> A oscillation cancels the stale B write and performs zero DOM writes.
  cRo.cb([{ borderBoxSize: [{ blockSize: 60 }] }]);
  cRo.cb([{ borderBoxSize: [{ blockSize: 42 }] }]);
  consentCtx.wsLayoutFlush();
  assert.equal(styleProps.get('--account-banner-height'), '42px', 'same-frame revert keeps 42px');
  assert.equal(styleWriteCount, 1, 'same-frame A->B->A revert performs zero redundant writes');
  // Hidden tab suppresses ResizeObserver work and marks dirty.
  consentCtx.doc.hidden = true;
  cRo.cb([{ borderBoxSize: [{ blockSize: 60 }] }]);
  assert.equal(consentWin.wsLayoutScheduler.pending().writes, 0, 'hidden tab queues no consent banner write');
  assert.equal(consentCtx.consentBannerDirty, true, 'hidden tab marks consent banner dirty');
  consentCtx.doc.hidden = false;
  consentCtx.setConsentBannerHidden(true);
  assert.equal(root.hasAttribute('data-account-banner'), false);
  assert.equal(cRo.disconnected, 1, 'hiding disconnects consentResize');
  assert.deepEqual(Array.from(consentWin.wsLayoutScheduler.violations), [], 'zero phase violations on consent banner');

  // 1b. Dash banner ResizeObserver coalesces, deduplicates, guards hidden tabs, and preserves initial height.
  const dashFn = streamJs.match(/\n  var dashBannerResize[\s\S]*?\n  function clearBanner\(/)[0].replace(/\n  function clearBanner\($/, '');
  const dashProps = new Map();
  let dashWriteCount = 0;
  const dashRoot = Object.assign(makeAttrs(), {
    style: {
      setProperty(k, v) { dashWriteCount++; dashProps.set(k, v); },
      removeProperty(k) { dashProps.delete(k); },
      getPropertyValue(k) { return dashProps.get(k) || ''; }
    }
  });
  const dashEl = new BannerEl(36);
  dashEl.hidden = false;
  const dashROs = [];
  class DashRO {
    constructor(cb) { this.cb = cb; this.disconnected = 0; dashROs.push(this); }
    observe() {}
    disconnect() { this.disconnected++; }
  }
  const dashListeners = Object.create(null);
  const dashDoc = {
    hidden: false,
    addEventListener(k, f) { (dashListeners[k] ||= []).push(f); }
  };
  const dashWin = { Element: BannerEl, HTMLElement: BannerEl, requestAnimationFrame: () => 1, cancelAnimationFrame: () => {}, wsLayoutPhaseAssert: 'record' };
  const dashCtx = {
    window: dashWin, doc: dashDoc, root: dashRoot, $: (id) => (id === 'dash-banner' ? dashEl : null),
    consentBanner: new BannerEl(0),
    consentBannerHeight: '', consentBannerPending: '', consentBannerDirty: false, consentPhaseOwner: {},
    ResizeObserver: DashRO
  };
  vm.createContext(dashCtx);
  vm.runInContext(schedulerSource(), dashCtx);
  vm.runInContext(dashFn, dashCtx);
  dashCtx.setDashBannerSpace(true);
  assert.equal(dashProps.get('--dash-banner-height'), '36px', 'initial banner height ready immediately');
  assert.equal(dashWriteCount, 1);
  const dRo = dashROs[0];
  // Identical height from observer produces zero writes.
  dRo.cb([{ borderBoxSize: [{ blockSize: 35.4 }] }]);
  dashCtx.wsLayoutFlush();
  assert.equal(dashWriteCount, 1, 'identical rounded dash banner height writes nothing');
  // Burst updates coalesce to a single write on flush.
  dRo.cb([{ borderBoxSize: [{ blockSize: 44.1 }] }]);
  dRo.cb([{ borderBoxSize: [{ blockSize: 48.2 }] }]);
  assert.equal(dashWriteCount, 1, 'dash banner RO defers to wsWritePhase');
  dashCtx.wsLayoutFlush();
  assert.equal(dashProps.get('--dash-banner-height'), '49px');
  assert.equal(dashWriteCount, 2, 'dash banner burst coalesces to 1 write');
  // Hidden tab suppresses RO and replays once on ws-page-visibility restore.
  dashDoc.hidden = true;
  dashEl.offsetHeight = 58;
  dRo.cb([{ borderBoxSize: [{ blockSize: 58 }] }]);
  assert.equal(dashWin.wsLayoutScheduler.pending().writes, 0, 'hidden tab suppresses dash banner RO');
  dashDoc.hidden = false;
  (dashListeners['ws-page-visibility'] || []).forEach((f) => f());
  dashCtx.wsLayoutFlush();
  assert.equal(dashProps.get('--dash-banner-height'), '58px', 'visibility restore resyncs dash banner height');
  assert.equal(dashWriteCount, 3);
  dashCtx.setDashBannerSpace(false);
  assert.equal(dRo.disconnected, 1, 'hiding disconnects dashBannerResize');
  assert.equal(dashRoot.hasAttribute('data-dash-banner'), false);
  assert.deepEqual(Array.from(dashWin.wsLayoutScheduler.violations), [], 'zero phase violations on dash banner');

  // 2. Settings popover -> :root[data-settings-open]
  const popJs = readAssetSource('wsdashboard', 'dashboard-rail-popovers.js');
  const popBlock = popJs.match(/\n  function railPopClose\([\s\S]*?\n  function railPopOpen\([\s\S]*?\n  \}/)[0];
  const gmenu = { style: {}, hidden: true, parentNode: {}, focus() {} };
  const btn = Object.assign(makeAttrs(), { closest() { return null; }, getBoundingClientRect() { return { top: 0, left: 0, bottom: 20, right: 20 }; }, focus() {} });
  const popCtx = {
    wsReadPhase(fn) { fn(); }, q() { return []; }, window: {}, root, doc: { body: { appendChild() {} } }, gmenu,
    rp: { P: null, kind: '', ws: '', btn: null },
    layoutMode: 'auto', inputMode: 'enter',
    rpKey: () => 'settings',
    railPopBtn: () => btn,
    railPopPlace() {},
    railPopScrim() {},
    setLayout() {}, setInput() {}, markTheme() {}, markLang() {}
  };
  vm.createContext(popCtx);
  vm.runInContext(popBlock, popCtx);
  popCtx.railPopOpen('settings', btn);
  assert.equal(root.hasAttribute('data-settings-open'), true);
  popCtx.railPopClose(false);
  assert.equal(root.hasAttribute('data-settings-open'), false);

  // 3. Audit boundary badge -> .boundary-badge[data-has-audit]
  const auditJs = readAssetSource('wsdashboard', 'dashboard-audit-rows.js');
  assert.match(auditJs, /badge\.setAttribute\("data-has-audit", ""\)/);
  assert.match(auditJs, /badge\.removeAttribute\("data-has-audit"\)/);

  // 4. Whiteboard history gap -> data-gap-dir and .gap-sep[hidden]
  const wbStreamJs = readAssetSource('wswhiteboard', 'stream.js');
  const gapFn = wbStreamJs.match(/\n  function syncGapAttrs\([\s\S]*?\n  \}/)[0];
  const gapCtx = {};
  vm.createContext(gapCtx);
  vm.runInContext(gapFn, gapCtx);
  const up = { hidden: false }, down = { hidden: true }, sep = { hidden: false }, range = { textContent: '1–5' };
  const gap = Object.assign(makeAttrs(), {
    querySelector(sel) {
      if (sel === '[data-load="up"]') return up;
      if (sel === '[data-load="down"]') return down;
      if (sel === '.gap-sep') return sep;
      if (sel === '.gap-range') return range;
      return null;
    }
  });
  gapCtx.syncGapAttrs(gap);
  assert.equal(gap.getAttribute('data-gap-dir'), 'up');
  assert.equal(sep.hidden, false);
  down.hidden = false;
  gapCtx.syncGapAttrs(gap);
  assert.equal(gap.getAttribute('data-gap-dir'), 'both');
  up.hidden = true; range.textContent = '';
  gapCtx.syncGapAttrs(gap);
  assert.equal(gap.getAttribute('data-gap-dir'), 'down');
  assert.equal(sep.hidden, true);
});

test('meeting UI installs without idle frames, clocks, polling or native requests', () => {
  const listeners = [];
  const window = { location: { origin: 'http://127.0.0.1:8787' },
    addEventListener(type) { listeners.push(type); }, removeEventListener() {} };
  window.top = window;
  const document = { documentElement: {}, getElementById() { return null; } };
  window.document = document;
  let frames = 0, timers = 0, native = 0;
  window.werkschaftMeetingRecording = { start() { native++; } };
  const context = { window, document,
    requestAnimationFrame() { frames++; }, setInterval() { timers++; }, setTimeout() { timers++; } };
  vm.runInNewContext(read(dashboard, 'dashboard-voice-meeting.js'), context);
  assert.equal(frames, 0); assert.equal(timers, 0); assert.equal(native, 0);
  assert.deepEqual(listeners, ['message', 'pagehide']);
  assert.equal(typeof window.WsVoiceMeeting.attach, 'function');
});
