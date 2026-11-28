import fs from 'node:fs';
import path from 'node:path';
import { createSharedActions } from './shared-actions.mjs';
import { createToolbarCompact } from './toolbar-compact.mjs';
import { createToolbarActions } from './toolbar-actions.mjs';
import { createOverviewFocus } from './overview-focus.mjs';
import { createOverviewFlow } from './overview-flow.mjs';

export function createToolbarOverview({ assert, log, sleep, openBoard, waitQuiet, waitFor, assertChanged, IN_PAGE, loadPlaywright, BROWSERS, run, REPO }) {
// --- toolbar / overview QA ----------------------------------------------------

// Browser-local fixtures deliberately use the real cards framework and stream
// region path. They do not replace overview, keep, placement, or input handlers.
const OVERVIEW_PAGE = () => {
  const bh = window.__bh, root = document.documentElement;
  const items = () => [...new Set([...document.querySelectorAll('#r-board section.topic[data-topic], #r-board .bcard[data-card], #bpins section.topic[data-topic], #bpins .bcard[data-card]')])];
  const id = (n) => n && (n.dataset.card ? 'card:' + n.dataset.card : 'topic:' + n.dataset.topic);
  const rect = (n) => { const r = n.getBoundingClientRect(); return { top: r.top, left: r.left, width: r.width, height: r.height, bottom: r.bottom }; };
  bh.ovItems = items;
  bh.ovId = id;
  bh.ovFind = (key) => items().find((n) => id(n) === key);
  bh.ovScroller = (n) => {
    for (let p = n.parentElement; p && p !== document.body && p !== root; p = p.parentElement) {
      if (/auto|scroll|overlay/.test(getComputedStyle(p).overflowY) && p.scrollHeight > p.clientHeight) return p;
    }
    return document.scrollingElement;
  };
  bh.ovViewport = (s) => s === document.scrollingElement ? { top: 0, bottom: innerHeight } :
    { top: s.getBoundingClientRect().top + s.clientTop, bottom: s.getBoundingClientRect().top + s.clientTop + s.clientHeight };
  bh.ovLandingError = (n) => {
    const s = bh.ovScroller(n), v = bh.ovViewport(s), pad = parseFloat(getComputedStyle(s).scrollPaddingTop) || 0;
    return n.getBoundingClientRect().top - v.top - pad;
  };
  bh.ovHeadState = (n = document.activeElement) => {
    const s = bh.ovScroller(n), v = bh.ovViewport(s), pad = parseFloat(getComputedStyle(s).scrollPaddingTop) || 0;
    const head = n.querySelector('.tophead > .tbar, .bc-hd'), h = head.getBoundingClientRect(), face = document.querySelector('.board-toolbar-face').getBoundingClientRect();
    const owner = document.elementFromPoint((h.left + h.right) / 2, (h.top + h.bottom) / 2);
    const overlapsFaceX = Math.min(h.right, face.right) > Math.max(h.left, face.left);
    return { key: id(n), focused: document.activeElement === n, scroller: s === document.scrollingElement ? 'document' : s.id, viewport: v, pad,
      item: rect(n), head: rect(head), face: rect(document.querySelector('.board-toolbar-face')), owner: owner && { tag: owner.tagName, cls: owner.className },
      ownsCenter: !!owner && (owner === head || head.contains(owner)),
      exposed: h.top >= v.top + pad - 1 && h.bottom <= v.bottom + 1 && (!overlapsFaceX || h.top >= face.bottom - 1) };
  };
  bh.ovState = () => {
    const s = bh.scroller(), t = document.querySelector('.board-toolbar'), v = bh.viewTop(s), b = bh.viewBottom(s), tr = rect(t.querySelector('.board-toolbar-face'));
    const floating = t.hasAttribute('data-floating'), line = floating ? Math.max(v, tr.bottom) : v;
    const anchor = !floating && tr.bottom > v && tr.top < b ? null : items().find((n) => bh.board_().contains(n) && rect(n).bottom > line && rect(n).top < b);
    return { st: s.scrollTop, top: v, bottom: b, toolbar: tr, key: id(anchor), y: anchor && rect(anchor).top,
      width: rect(bh.board_()).width, pinTop: document.querySelector('#bpins').scrollTop,
      pincol: root.hasAttribute('data-pincol'), here: id(document.querySelector('.overview-here')), hereY: document.querySelector('.overview-here') && rect(document.querySelector('.overview-here')).top,
      active: WsOverview.active(), holding: WsOverview.holding(), order: items().map(id),
      storage: JSON.stringify(Object.entries(localStorage).filter(([k]) => k.startsWith('ws.dashboard.cards.'))) };
  };
  bh.ovPosition = (where) => {
    const flow = [...bh.board_().children].filter((n) => n.matches('section.topic:not(.closed)'));
    if (where === 'top') bh.scroller().scrollTop = 0;
    else {
      const n = flow[where === 'bottom' ? flow.length - 2 : Math.floor(flow.length / 2)];
      if (!n) throw new Error('fixture needs at least two unpinned topics');
      bh.scroller().scrollTop += rect(n).top - bh.viewTop(bh.scroller()) + 36;
    }
  };
  bh.ovSeed = (pins = 2, cards = true) => {
    if (cards) {
      for (const kind of ['terminal', 'file', 'preview', 'web']) {
        const name = 'bh-' + kind;
        WsCards.register(name, { base: 180, open(c) { c.title({ name: 'QA ' + kind, icon: 'file' }); c.body.textContent = 'Browser-local ' + kind + ' body'; } });
        WsCards.open(name, {});
      }
    }
    const ts = bh.topics().slice(-pins);
    ts.forEach((n, i) => WsCards.move(n, { pin: true, index: i }));
    // The serving fixture has body-only topics. Add a real-shaped recap to
    // one, so the max-four-line clamp and content-sized header are exercised.
    const n = bh.topics().find((n) => !n.closest('#bpins'));
    if (n && !n.querySelector('.tsub')) {
      const sub = document.createElement('div'); sub.className = 'tsub';
      sub.innerHTML = '<div class="trecap"><div class="rtext md">' + 'Long current-state recap text with several wrapped lines. '.repeat(18) + '</div></div>';
      n.querySelector('.tophead').appendChild(sub);
    }
  };
  bh.ovFold = () => items().map((n) => {
    const head = n.querySelector('.tophead, .bc-hd'), text = n.querySelector('.trecap .rtext'), slot = n.querySelector('.tsub > .trecap');
    const bodies = n.matches('.bcard') ? [...n.querySelectorAll('.bc-body, .bc-grip, .bc-folded')] : [...n.children].filter((x) => x !== head);
    return { id: id(n), h: rect(n).height, head: rect(head).height, cv: getComputedStyle(n).contentVisibility,
      hidden: bodies.every((x) => getComputedStyle(x).display === 'none'),
      recap: text && rect(text).height, line: text && parseFloat(getComputedStyle(text).lineHeight),
      clamp: text && getComputedStyle(text).webkitLineClamp,
      slot: slot && rect(slot).height, slotLine: slot && parseFloat(getComputedStyle(slot).lineHeight),
      slotClamp: slot && getComputedStyle(slot).webkitLineClamp };
  });
  bh.ovRegion = (html) => {
    const hash = 'bhqa' + Date.now().toString(16), ws = bh.sockets.find((s) => s.readyState === 1 && typeof s.onmessage === 'function');
    if (!ws) throw new Error('no live board socket');
    ws.onmessage({ data: JSON.stringify({ event: 'region', data: { name: 'board', hash, html } }) });
    bh.board = { hash, html };
    return hash;
  };
  bh.ovLands = [];
  document.addEventListener('ws-overview-land', (e) => {
    const { target, from, to } = e.detail;
    const r = (x) => ({ top: x.top, left: x.left, width: x.width, height: x.height });
    const land = { id: id(target), from: r(from), to: r(to), connected: e.target.isConnected };
    bh.ovLands.push(land);
    requestAnimationFrame(() => { land.next = rect(target); });
  });
  bh.ovMotion = (entering) => new Promise((resolve) => {
    const before = items().map((n) => ({ id: id(n), r: rect(n) })), samples = [], landsAt = bh.ovLands.length;
    let start;
    const take = (now = performance.now()) => ({ t: Math.max(0, now - start), active: WsOverview.active(), holding: WsOverview.holding(),
      st: bh.scroller().scrollTop, here: document.querySelector('.overview-here') && rect(document.querySelector('.overview-here')).top,
      rows: items().map((n) => ({ id: id(n), r: rect(n), motion: n.hasAttribute('data-overview-motion'), height: n.style.height,
        transition: getComputedStyle(n).transitionDuration })),
      slot: rect(document.querySelector('.overview-slot') || document.querySelector('#bpins')),
      ghosts: [...document.querySelectorAll('.overview-ghost')].map((n) => ({ r: rect(n), target: (() => { const key = JSON.parse(n.dataset.overviewTarget); return rect(bh.ovFind(key.card ? 'card:' + key.card : 'topic:' + key.topic)); })(), opacity: getComputedStyle(n).opacity,
        unsafe: !!n.querySelector('iframe, .bc-body, .xterm, .doc-body, input, textarea'), children: [...n.children].map((x) => x.className) })) });
    const t0 = performance.now(), nativeNow = performance.now;
    // Observe (never change) the implementation clock origin. Sampling with
    // the rAF timestamp below avoids treating callback/layout latency as a
    // different easing, even on a 120Hz browser.
    let clockStart = null;
    performance.now = function () {
      const now = nativeNow.call(performance);
      if (clockStart === null && /at motion\b/.test(new Error().stack || '')) clockStart = now;
      return now;
    };
    try { if (entering) WsOverview.toggle(); else WsOverview.exit(); }
    finally { performance.now = nativeNow; }
    start = clockStart === null ? performance.now() : clockStart;
    const initial = take(); initial.t = 0; samples.push(initial);
    // A click while the one clock runs must not invoke an underlying control.
    if (initial.rows.some((r) => r.motion)) {
      bh.ovDuringClick = 0;
      const b = document.querySelector('.board-search');
      const listener = () => { bh.ovDuringClick++; };
      b.addEventListener('click', listener, { once: true });
      b.click(); b.removeEventListener('click', listener);
    }
    let tail = 0;
    function frame(now) {
      const s = take(now); samples.push(s);
      if (!s.rows.some((r) => r.motion) && !s.ghosts.length && (entering ? s.active : !s.holding)) tail++; else tail = 0;
      if (tail >= 3) resolve({ before, samples, lands: bh.ovLands.slice(landsAt), setupMs: start - t0, clockObserved: clockStart !== null, clicks: bh.ovDuringClick || 0 });
      else if (s.t > 2000) resolve({ before, samples, lands: bh.ovLands.slice(landsAt), timeout: true });
      else requestAnimationFrame(frame);
    }
    requestAnimationFrame(frame);
  });
};

function qa(cond, label, detail) {
  assert(cond, label + (detail === undefined ? '' : ': ' + JSON.stringify(detail)));
  log('ok: ' + label);
}
async function overviewReady(ctx, options = {}) {
  const p = await openBoard(ctx);
  await p.page.evaluate(OVERVIEW_PAGE);
  if (options.seed !== false) { await p.page.evaluate(([pins, cards]) => window.__bh.ovSeed(pins, cards), [options.pins || 2, options.cards !== false]); await waitQuiet(p.page); }
  log(`page kind: ${p.kind}; viewport ${ctx.width}x${ctx.height}; PIN_WIDE=1600`);
  return p;
}
async function ovDone(page, on) {
  await page.waitForFunction((on) => WsOverview.active() === on && !document.querySelector('[data-overview-motion], .overview-ghost') && (on || !WsOverview.holding()), on, { timeout: 4000, polling: 'raf' });
}
async function ovEnter(page) { await page.evaluate(() => WsOverview.toggle()); await ovDone(page, true); }
async function ovExit(page) { await page.evaluate(() => WsOverview.exit()); await ovDone(page, false); }
async function ovAt(page, where) { await page.evaluate((w) => window.__bh.ovPosition(w), where); await waitQuiet(page); return page.evaluate(() => window.__bh.ovState()); }
async function capture(ctx, tab, name, data) {
  if (!ctx.args['capture-dir']) return;
  const dir = path.resolve(ctx.args['capture-dir']); fs.mkdirSync(dir, { recursive: true });
  const stem = `${ctx.args._[0]}-${ctx.width}-${name}`;
  if (data) fs.writeFileSync(path.join(dir, stem + '.json'), JSON.stringify(data, null, 2));
  await tab.screenshot({ path: path.join(dir, stem + '.png') });
}
async function checkRestore(page, before, label) {
  await ovDone(page, false);
  // Frames hidden by the fold can report their restored heights after the
  // instant exit. The keep contract covers those late reports too.
  await waitQuiet(page);
  const after = await page.evaluate(() => window.__bh.ovState());
  qa(Math.abs(before.st - after.st) <= 1, label + ' restores scroll within 1px', { before: before.st, after: after.st });
  qa(before.storage === after.storage, label + ' never persists overview in card storage');
}
async function checkFold(page) {
  const rows = await page.evaluate(() => window.__bh.ovFold());
  qa(rows.length > 0 && rows.every((r) => r.hidden && r.h <= r.head + 2.01 && r.cv === 'visible'), 'all topics/cards (including offscreen) fold to their headers', rows.filter((r) => !r.hidden || r.h > r.head + 2.01 || r.cv !== 'visible'));
  const recaps = rows.filter((r) => r.recap !== null);
  qa(recaps.length > 0 && recaps.every((r) => r.clamp === '4' && r.recap <= r.line * 4 + 1), 'existing recap is clamped to at most four lines', recaps);
  const slots = rows.filter((r) => r.slot !== null);
  qa(slots.length > 0 && slots.every((r) => r.slotClamp === '4' && r.slot > 0 && r.slot <= r.slotLine * 4 + 1), 'header recap uses at most four lines', slots);
}
async function setOverviewFace(page, width) {
  if (!width) return;
  await page.evaluate((width) => {
    const bar = document.querySelector('.board-toolbar'); bar.style.width = width + 'px'; bar.style.maxWidth = '100%';
  }, +width);
  await page.waitForFunction(() => {
    const bar = document.querySelector('.board-toolbar');
    return !bar.hasAttribute('data-floating') && Math.abs(bar.getBoundingClientRect().height - bar.firstElementChild.getBoundingClientRect().height) < .1;
  }, null, { polling: 'raf' });
}
function locationRid(url) { return new URL(url).pathname.split('/').filter(Boolean).pop(); }

const shared = createSharedActions({ overviewReady, assert, qa, capture, assertChanged, waitQuiet, IN_PAGE, OVERVIEW_PAGE });
const { readWebPopover, assertWebContainment, compactToolbar, scenarioWebContainment } = createToolbarCompact({ overviewReady, waitQuiet, assert, capture, qa, log, ovAt, ovDone });
const { scenarioToolbar } = createToolbarActions({ overviewReady, qa, compactToolbar, waitQuiet, ovAt, capture, readWebPopover, assertWebContainment });
const { scenarioRecapJitter, scenarioOverviewFocus, scenarioOverviewFinal } = createOverviewFocus({ overviewReady, waitQuiet, capture, qa, log, setOverviewFace, assert, ovDone, run, REPO, loadPlaywright, BROWSERS, openBoard });
const { scenarioOverview, scenarioOverviewMotion } = createOverviewFlow({ overviewReady, setOverviewFace, ovEnter, ovExit, ovDone, ovAt, checkFold, checkRestore, capture, qa, assert, log, sleep, waitQuiet, waitFor, locationRid, IN_PAGE, OVERVIEW_PAGE });

return { ...shared, qa, scenarioToolbar, scenarioWebContainment, scenarioRecapJitter,
  scenarioOverviewFocus, scenarioOverviewFinal, scenarioOverview, scenarioOverviewMotion };
}
