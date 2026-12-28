// args: page.html [shots-dir]. The open-question jump bar (pill-pager.js):
// every ask renders expanded inline in .wb-asks (normal flow, nothing
// clipped), and a client-only 36px bar sits right before the stack. While
// the topic body above the stack is read the bar sticks to the scrollport
// bottom above the reply bar and the bottom capsule (data-wb-pg-stuck, the
// board's bottom reserve); scrolled down, it docks flush above the stack
// and never covers an ask. A bar click smoothly lands on the first open,
// unheld ask (the stack when none is left), a dot on its own ask; the dots
// and the M/N counter follow answers and holds live. A maximized topic
// sheet is the bar's own scroller (no board reserve), and the bar leaves
// with its stack. Dark and light, desktop 1280x800 and mobile 390x844.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { waitUntil } = require('../../wstestutil/js/testwait.cjs');

const url = pathToFileURL(process.argv[2]).href, shots = process.argv[3] || '';
if (shots) fs.mkdirSync(shots, { recursive: true });
const TOPIC = 'section.topic[data-topic="t"]';
const IDS = ['item-1', 'item-2', 'item-3', 'item-4', 'item-5', 'item-6', 'item-7'];
const HELD = 'item-5';
// pill-pager.js ITEM_SEL: the asks a stack's bar counts.
const ITEM_SEL = '.card.policy[id^="item-"], .arow[id^="item-"], .ckrow[data-id]:not([data-assumed])';
// The bar's own classes; any other wb-pg-* class in the page is a leftover
// of the retired paged dock.
const BAR_CLASSES = ['wb-pg-ans', 'wb-pg-bar', 'wb-pg-dot', 'wb-pg-go', 'wb-pg-held', 'wb-pg-jump', 'wb-pg-prog', 'wb-pg-sp', 'wb-pg-strip', 'wb-pg-t', 'wb-pg-ui'];

async function shot(p, name) {
  if (!shots) return;
  await p.mouse.move(0, 0); // no hover tint in a capture
  await waitUntil(`${name}: transitions settled`, () => p.evaluate(() => document.getAnimations().every(a => a.playState !== 'running')));
  await p.screenshot({ path: path.join(shots, name + '.png') });
}

// The bar, its stack and scroller as a reader sees them, plus the pager's
// registry and the bottom capsule.
const model = p => p.evaluate(TOPIC => {
  const topic = document.querySelector(TOPIC);
  const asks = topic && topic.querySelector(':scope > .wb-asks');
  const bar = topic && topic.querySelector(':scope > .wb-pg-bar');
  const rect = n => {
    if (!n) return null;
    const r = n.getBoundingClientRect();
    return { top: r.top, bottom: r.bottom, left: r.left, right: r.right, h: r.height, w: r.width };
  };
  const sheet = !!topic && topic.hasAttribute('data-max');
  let portTop = 0, portBottom = document.documentElement.clientHeight;
  if (sheet) { const r = topic.getBoundingClientRect(); portTop = r.top + topic.clientTop; portBottom = portTop + topic.clientHeight; }
  const reply = document.querySelector('.r-board .reply');
  const pill = document.querySelector('.wb-oq-bot .oq-pill');
  const pg = window.wbAskPager || {};
  const recs = (pg.bars || []).filter(r => !r.stopped);
  const rec = recs.find(r => r.bar === bar);
  const txt = s => { const n = bar && bar.querySelector(s); return n ? n.textContent : null; };
  const cards = asks ? [...asks.querySelectorAll('[id^="item-"]')] : [];
  let hit = null;
  if (bar) {
    const b = bar.getBoundingClientRect(), x = b.left + b.width / 2, y = b.top + b.height / 2;
    if (y > 0 && y < innerHeight) { const n = document.elementFromPoint(x, y); hit = !!n && bar.contains(n); }
  }
  const focus = document.activeElement;
  return {
    scrollY, sheet, sheetTop: sheet ? topic.scrollTop : 0, sheetMax: sheet ? topic.scrollHeight - topic.clientHeight : 0,
    portTop, portBottom, vh: innerHeight,
    asks: rect(asks), bar: rect(bar), barNext: !!bar && bar.nextElementSibling === asks, barParent: !!bar && bar.parentNode === topic,
    barUI: !!bar && bar.classList.contains('wb-pg-ui'), stuckAttr: !!bar && bar.hasAttribute('data-wb-pg-stuck'),
    pgBot: bar ? parseFloat(bar.style.getPropertyValue('--wb-pg-bot')) || 0 : 0, hit,
    bg: bar ? getComputedStyle(bar).backgroundColor : '', position: bar ? getComputedStyle(bar).position : '',
    title: txt('.wb-pg-t'), prog: txt('.wb-pg-prog'),
    dots: bar ? [...bar.querySelectorAll('.wb-pg-strip > .wb-pg-dot')].map(d => ({
      ask: d.getAttribute('data-ask'), label: d.getAttribute('aria-label') || '',
      state: d.classList.contains('wb-pg-ans') ? 'ans' : d.classList.contains('wb-pg-held') ? 'held' : 'open' })) : [],
    cards: cards.map(c => ({ id: c.id, key: c.getAttribute('data-id'), ...rect(c), shown: getComputedStyle(c).visibility === 'visible' })),
    reply: reply && !reply.hidden ? rect(reply) : null,
    pill: pill && !pill.hidden && pill.getClientRects().length ? rect(pill) : null,
    reg: { n: recs.length, stuck: !!rec && rec.stuck, height: rec ? rec.height : 0, root: rec ? (rec.root ? (rec.root === topic ? 'topic' : rec.root.id || rec.root.className) : 'document') : null },
    reserve: typeof pg.dockReserve === 'function' ? pg.dockReserve() : null,
    focus: focus ? (focus.id || (focus.classList.contains('wb-asks') ? 'wb-asks' : focus.tagName)) : null,
  };
}, TOPIC);

// The stuck state the geometry calls for: the bar sits above its own slot
// with its bottom on the sticky line (the scrollport bottom minus the reply
// clearance).
const line = m => m.portBottom - m.pgBot;
const geomStuck = m => !!m.bar && m.bar.bottom < m.asks.top - 0.5 && Math.abs(m.bar.bottom - line(m)) <= 1.5;
const near = (a, b, what, tol = 1.5) => assert(Math.abs(a - b) <= tol, `${what}: ${a} vs ${b}`);

// The bar never overlaps an ask card, and the pager's stuck flag agrees
// with the geometry once it commits.
async function consistent(p, what) {
  let m;
  await waitUntil(`${what}: stuck state matches the geometry`, async () => {
    m = await model(p);
    return { ok: !!m.bar && m.stuckAttr === geomStuck(m) && m.reg.stuck === m.stuckAttr, detail: JSON.stringify({ bar: m.bar, asks: m.asks && m.asks.top, line: line(m), attr: m.stuckAttr, reg: m.reg }) };
  });
  for (const c of m.cards) {
    const overlap = Math.min(c.bottom, m.bar.bottom) - Math.max(c.top, m.bar.top);
    assert(overlap <= 0.5, `${what}: the bar covers ${c.id} by ${overlap}px ${JSON.stringify({ bar: m.bar, card: c })}`);
  }
  return m;
}

// Scroll stops moving for three frames in a row.
async function scrollSettled(p, what) {
  await waitUntil(`${what}: scroll settled`, () => p.evaluate(async TOPIC => {
    const topic = document.querySelector(TOPIC);
    const pos = () => scrollY + ':' + (topic ? topic.scrollTop : 0);
    const first = pos();
    for (let i = 0; i < 3; i++) await new Promise(requestAnimationFrame);
    return pos() === first;
  }, TOPIC));
}

async function scrollDoc(p, y) {
  await p.evaluate(y => window.scrollTo({ top: y, behavior: 'instant' }), y);
  await scrollSettled(p, `scroll to ${y}`);
}

// Puts the stack's top at a fraction of the viewport height.
async function asksAt(p, frac) {
  await p.evaluate(({ TOPIC, frac }) => {
    const a = document.querySelector(TOPIC + ' > .wb-asks');
    window.scrollTo({ top: scrollY + a.getBoundingClientRect().top - innerHeight * frac, behavior: 'instant' });
  }, { TOPIC, frac });
  await scrollSettled(p, `asks at ${frac}`);
}

// The stuck bar at the top of the document: on the sticky line, above the
// reply bar and below the bottom capsule, reserving its height.
async function stuckAtTop(p, what) {
  await scrollDoc(p, 0);
  let m;
  await waitUntil(`${what}: bar stuck and capsule above it`, async () => {
    m = await model(p);
    return { ok: m.stuckAttr && geomStuck(m) && m.reserve > 0 && (!m.pill || m.pill.bottom <= m.bar.top + 0.5), detail: JSON.stringify({ bar: m.bar, pill: m.pill, reserve: m.reserve, attr: m.stuckAttr }) };
  });
  return m;
}

// A bar or dot click scrolls smoothly (nothing moves in the click's own
// task) and focuses the landing ask, which ends in view above the bar line.
async function jump(p, sel, want, what) {
  const start = await model(p);
  const click = await p.evaluate(({ TOPIC, sel }) => {
    const y0 = scrollY;
    document.querySelector(TOPIC + ' > .wb-pg-bar ' + sel).click();
    return { y0, y1: scrollY };
  }, { TOPIC, sel });
  assert.equal(click.y1, click.y0, `${what}: the jump is smooth, not instant`);
  await waitUntil(`${what}: scroll started`, async () => (await model(p)).scrollY !== start.scrollY);
  await scrollSettled(p, what);
  const m = await model(p);
  assert.equal(m.focus, want, `${what}: focus lands on ${want}`);
  const target = want === 'wb-asks' ? m.asks : m.cards.find(c => c.id === want);
  assert(target.top >= -1 && target.top < line(m) - 0.5, `${what}: ${want} in view above the bar line ${JSON.stringify({ target, line: line(m) })}`);
  return m;
}

const dotStates = m => m.dots.map(d => d.state);
const answer = (p, sel) => p.click(`${TOPIC} > .wb-asks ${sel}`);
const lum = bg => { const m = bg.match(/[\d.]+/g); return m ? (Number(m[0]) + Number(m[1]) + Number(m[2])) / 3 : -1; };

async function checkRailOverlap(browser) {
  const p = await browser.newPage({ viewport: { width: 960, height: 300 } });
  await p.goto(url);
  await stuckAtTop(p, 'rail overlap');
  await p.evaluate(TOPIC => {
    document.querySelector('#bcol').classList.add('wb-rail');
    document.querySelector(TOPIC + ' > .tophead').insertAdjacentHTML('afterend',
      '<div class="entry-panel" data-open><button type="button" class="entry-panel-head" aria-expanded="true">Panel</button><span class="entry-panel-tools"><button type="button" class="pchev" aria-expanded="true"></button></span><div class="entry-body" style="height:800px">Body</div></div>');
  }, TOPIC);
  await scrollDoc(p, 180);
  const hit = () => p.evaluate(() => {
    const head = document.querySelector('.tophead'), body = document.querySelector('.entry-body');
    const bar = document.querySelector('.wb-pg-bar'), r = bar.getBoundingClientRect();
    const x = r.left + 48, y = r.top + r.height / 2;
    const nodes = document.elementsFromPoint(x, y);
    return { layers: [body, bar, head].map(n => getComputedStyle(n).zIndex),
      front: document.elementFromPoint(x, y).closest('.tophead, .wb-pg-bar')?.className,
      overBody: nodes.includes(body), overBar: nodes.includes(bar),
      shortHeight: Math.round(innerHeight - y + head.getBoundingClientRect().bottom - 8) };
  });
  const tall = await hit();
  assert.deepEqual(tall.layers, ['0', '1', '2']);
  assert.ok(tall.overBody && tall.front?.includes('wb-pg-bar'), JSON.stringify(tall));
  await p.setViewportSize({ width: 960, height: tall.shortHeight });
  await scrollDoc(p, 220);
  const short = await hit();
  assert.ok(short.overBar && short.front?.includes('tophead'), JSON.stringify(short));
  await p.close();
}

(async () => {
  const b = await chromium.launch();
  const errors = [], out = {};
  try {
    await checkRailOverlap(b);
    for (const theme of ['dark', 'light']) for (const [device, size] of [['desktop', { width: 1280, height: 800 }], ['mobile', { width: 390, height: 844 }]]) {
      const tag = `${theme}-${device}`;
      const p = await b.newPage({ viewport: size, colorScheme: theme, reducedMotion: 'no-preference' });
      p.on('pageerror', e => errors.push(`${tag}: ${e.message}`));
      await p.goto(url);
      await p.evaluate(theme => document.documentElement.setAttribute('data-theme', theme), theme);
      await waitUntil(`${tag}: jump bar rendered`, async () => { const m = await model(p); return !!m.bar && m.dots.length === IDS.length && !!m.prog; });

      // Inline: every ask mounted in creation order, expanded in normal flow,
      // nothing clipped or offset by pager state; only the bar's own client
      // UI and its stuck flag exist.
      const s = await p.evaluate(TOPIC => {
        const asks = document.querySelector(TOPIC + ' > .wb-asks');
        const classes = new Set(), attrs = [];
        document.querySelectorAll('*').forEach(n => {
          n.classList.forEach(c => { if (c.startsWith('wb-pg-')) classes.add(c); });
          for (const a of n.attributes) if (a.name.startsWith('data-wb-pg')) attrs.push(a.name + '@' + (n.classList.contains('wb-pg-bar') ? 'bar' : n.tagName));
        });
        const cards = [...asks.querySelectorAll('[id^="item-"]')];
        return {
          classes: [...classes].sort(), attrs: [...new Set(attrs)],
          styled: [asks, ...asks.querySelectorAll('*')].filter(n => /--wb-pg/.test(n.getAttribute('style') || '')).map(n => n.id || n.className),
          ui: asks.querySelectorAll('.wb-pg-ui').length,
          clipX: asks.scrollWidth - asks.clientWidth, clipY: asks.scrollHeight - asks.clientHeight,
          overflow: getComputedStyle(asks).overflowY, position: getComputedStyle(asks).position,
          cards: cards.map(c => ({ id: c.id, pos: getComputedStyle(c).position, vis: getComputedStyle(c).visibility, h: c.getBoundingClientRect().height,
            inside: (() => { const r = c.getBoundingClientRect(), a = asks.getBoundingClientRect(); return r.left >= a.left - 0.5 && r.right <= a.right + 0.5 && r.top >= a.top - 0.5 && r.bottom <= a.bottom + 0.5; })(),
            held: c.classList.contains('wb-held') })),
          jumpLabel: (document.querySelector(TOPIC + ' > .wb-pg-bar > button.wb-pg-jump') || {}).ariaLabel || '',
          markup: [...document.querySelector(TOPIC + ' > .wb-pg-bar').children].map(n => n.tagName.toLowerCase() + '.' + [...n.classList].join('.')),
          jumpParts: [...document.querySelector(TOPIC + ' > .wb-pg-bar > .wb-pg-jump').children].map(n => n.tagName.toLowerCase() + '.' + n.getAttribute('class')),
        };
      }, TOPIC);
      assert.deepEqual(s.cards.map(c => c.id), IDS, `${tag}: every ask stays mounted in creation order`);
      assert(s.classes.every(c => BAR_CLASSES.includes(c)), `${tag}: no retired pager UI ${JSON.stringify(s.classes)}`);
      assert(s.attrs.every(a => a === 'data-wb-pg-stuck@bar'), `${tag}: no pager attribute outside the bar's stuck flag ${JSON.stringify(s.attrs)}`);
      assert.deepEqual(s.styled, [], `${tag}: no pager variables on the stack or its asks`);
      assert.equal(s.ui, 0, `${tag}: the bar is a sibling, never inside the stack`);
      assert(s.clipX <= 1 && s.clipY <= 1, `${tag}: the stack clips nothing ${JSON.stringify(s)}`);
      assert.notEqual(s.position, 'sticky', `${tag}: the stack itself does not stick`);
      for (const c of s.cards) {
        assert(c.pos === 'static' || c.pos === 'relative', `${tag}: ${c.id} in normal flow (${c.pos})`);
        assert(c.vis === 'visible' && c.h > 0 && c.inside, `${tag}: ${c.id} expanded inside the stack ${JSON.stringify(c)}`);
      }
      assert.deepEqual(s.cards.filter(c => c.held).map(c => c.id), [HELD], `${tag}: fixture holds ${HELD}`);
      assert.deepEqual(s.markup, ['button.wb-pg-jump', 'span.wb-pg-strip', 'span.wb-pg-prog', 'span.wb-pg-sp'], `${tag}: bar markup`);
      assert.deepEqual(s.jumpParts, ['svg.wb-pg-go', 'span.wb-pg-t'], `${tag}: jump target markup`);
      assert.equal(s.jumpLabel, '열린 질문으로 이동', `${tag}: jump label`);

      // Stuck while reading the body above the stack.
      const m0 = await stuckAtTop(p, tag);
      assert(m0.barParent && m0.barNext && m0.barUI, `${tag}: the bar is a client-only sibling right before the stack`);
      assert.equal(m0.position, 'sticky', `${tag}: sticky bar`);
      near(m0.bar.h, 36, `${tag}: bar height`, 0.5);
      assert.equal(m0.title, '열린 질문 7건', `${tag}: title`);
      assert.equal(m0.prog, '0/7 응답', `${tag}: progress`);
      assert.deepEqual(dotStates(m0), ['open', 'open', 'open', 'open', 'held', 'open', 'open'], `${tag}: one flat dot per ask`);
      assert.deepEqual(m0.dots.map(d => d.ask), m0.cards.map(c => c.key), `${tag}: dots name their asks`);
      m0.dots.forEach((d, i) => assert.equal(d.label, `질문 ${i + 1}/7`, `${tag}: dot ${i} label`));
      assert(m0.reply && m0.pgBot >= m0.reply.h + 16 - 0.5, `${tag}: the bar clears the reply bar ${JSON.stringify({ pgBot: m0.pgBot, reply: m0.reply })}`);
      assert(m0.bar.bottom <= m0.reply.top + 0.5, `${tag}: the stuck bar sits above the reply bar`);
      assert(m0.pill, `${tag}: the bottom capsule shows the asks below`);
      assert(m0.pill.bottom <= m0.bar.top + 0.5, `${tag}: the capsule rides above the stuck bar ${JSON.stringify({ pill: m0.pill, bar: m0.bar })}`);
      assert.equal(m0.hit, true, `${tag}: the stuck bar paints over the body`);
      assert.deepEqual(m0.reg, { n: 1, stuck: true, height: m0.bar.h, root: 'document' }, `${tag}: registry`);
      near(m0.reserve, m0.bar.h, `${tag}: a stuck bar reserves its height`, 0.5);
      const bgMatch = m0.bg.match(/[\d.]+/g);
      assert(bgMatch && (bgMatch.length < 4 || Number(bgMatch[3]) >= 0.999), `${tag}: opaque bar ${m0.bg}`);
      out[tag] = { bg: m0.bg, pgBot: m0.pgBot };
      await shot(p, `${theme}-stuck-${device}`);

      // Docking: sweep the stack's top through the viewport. The bar never
      // covers an ask; it sticks only while the stack is below the line and
      // docks flush above the stack once the stack reaches it.
      for (const frac of [1.4, 1.02, 0.97, 0.9, 0.6, 0.4, 0.1, -0.2]) {
        await asksAt(p, frac);
        const m = await consistent(p, `${tag} asks at ${frac}`);
        if (m.asks.top < line(m) - 1) {
          assert(!m.stuckAttr, `${tag} asks at ${frac}: docked, not stuck`);
          near(m.bar.bottom, m.asks.top, `${tag} asks at ${frac}: the bar docks flush above the stack`, 1);
          assert.equal(m.reserve, 0, `${tag} asks at ${frac}: a docked bar reserves nothing`);
        } else assert(m.stuckAttr, `${tag} asks at ${frac}: stuck while the stack is below the line`);
      }
      await asksAt(p, 0.4);
      await consistent(p, `${tag} docked`);
      await shot(p, `${theme}-docked-${device}`);
      // At the very bottom the bar scrolls with the stack.
      await scrollDoc(p, 1e7);
      const end = await consistent(p, `${tag} bottom`);
      assert(!end.stuckAttr && Math.abs(end.bar.bottom - end.asks.top) <= 1, `${tag}: the bar rides with the stack at the bottom`);

      // A bar click lands on the first open ask; a dot on its own ask.
      await stuckAtTop(p, `${tag} before jump`);
      await jump(p, '.wb-pg-t', 'item-1', `${tag} bar jump`);
      await stuckAtTop(p, `${tag} before dot`);
      await jump(p, '.wb-pg-dot:nth-child(6)', 'item-6', `${tag} dot jump`);

      // Live progress: an answer and a hold update the dots and counter; a
      // bar click skips answered and held asks.
      await answer(p, '#item-1 .opt[data-opt]');
      await waitUntil(`${tag}: answer counted`, async () => { const m = await model(p); return m.prog === '1/7 응답' && m.dots[0].state === 'ans'; });
      await answer(p, '#item-2 .wb-hold-toggle');
      await waitUntil(`${tag}: hold shown`, async () => { const m = await model(p); return m.dots[1].state === 'held'; });
      const held = await model(p);
      assert.equal(held.prog, '1/7 응답', `${tag}: a hold is not an answer`);
      assert.deepEqual(dotStates(held), ['ans', 'held', 'open', 'open', 'held', 'open', 'open'], `${tag}: dots after an answer and a hold`);
      await stuckAtTop(p, `${tag} before skip`);
      await jump(p, '.wb-pg-t', 'item-3', `${tag} bar jump skips answered and held`);
      await answer(p, '#item-2 .wb-hold-toggle');
      await waitUntil(`${tag}: hold released`, async () => (await model(p)).dots[1].state === 'open');

      // All answered or held: the bar falls back to the stack.
      for (const sel of ['#item-2 label.ck', '#item-3 label.ck', '#item-4 label.ack', '#item-6 .opt[data-opt]', '#item-7 label.ck']) await answer(p, sel);
      await waitUntil(`${tag}: all but the held ask answered`, async () => {
        const m = await model(p);
        return m.prog === '6/7 응답' && dotStates(m).join() === 'ans,ans,ans,ans,held,ans,ans';
      });
      await stuckAtTop(p, `${tag} before fallback`);
      await jump(p, '.wb-pg-t', 'wb-asks', `${tag} bar jump falls back to the stack`);

      // Maximized: the topic sheet is the bar's scroller. The bar sticks to
      // the sheet's bottom, reserves nothing on the board, and docks once the
      // sheet scrolls to its stack.
      await scrollDoc(p, 0);
      await p.evaluate(TOPIC => { const t = document.querySelector(TOPIC); t.setAttribute('data-max', ''); t.scrollTop = 0; }, TOPIC);
      let mx;
      await waitUntil(`${tag}: bar stuck to the maximized sheet`, async () => {
        mx = await model(p);
        return { ok: mx.sheet && mx.reg.root === 'topic' && mx.pgBot === 0 && mx.stuckAttr && geomStuck(mx), detail: JSON.stringify({ bar: mx.bar, port: [mx.portTop, mx.portBottom], reg: mx.reg, attr: mx.stuckAttr, pgBot: mx.pgBot }) };
      });
      assert(mx.sheetMax > 0, `${tag}: the sheet scrolls its overflow`);
      assert.equal(mx.reserve, 0, `${tag}: a bar stuck in a sheet reserves nothing on the board`);
      assert(mx.bar.bottom <= mx.portBottom + 0.5 && mx.bar.top >= mx.portTop, `${tag}: the bar stays inside the sheet`);
      // The sheet covers the board's reply bar, so no reply clearance applies:
      // the bar sits on the sheet's own bottom edge.
      assert(Math.abs(mx.bar.bottom - mx.portBottom) <= 1.5, `${tag}: the bar sits on the sheet's bottom edge, not above a reply clearance`);
      await shot(p, `${theme}-max-${device}`);
      await p.evaluate(TOPIC => { const t = document.querySelector(TOPIC); t.scrollTop = t.scrollHeight; }, TOPIC);
      await scrollSettled(p, `${tag} sheet end`);
      const mxEnd = await consistent(p, `${tag} sheet end`);
      assert(!mxEnd.stuckAttr && Math.abs(mxEnd.bar.bottom - mxEnd.asks.top) <= 1, `${tag}: the bar docks above the stack in the sheet`);
      await p.evaluate(TOPIC => document.querySelector(TOPIC).removeAttribute('data-max'), TOPIC);
      await waitUntil(`${tag}: back on the document scroller`, async () => (await model(p)).reg.root === 'document');
      await stuckAtTop(p, `${tag} restored`);

      // An empty stack shows no bar; an ask returning to it brings the bar
      // back, right before the stack.
      const parked = await p.evaluate(({ TOPIC, ITEM_SEL }) => {
        const asks = document.querySelector(TOPIC + ' > .wb-asks');
        const items = [...asks.querySelectorAll(ITEM_SEL)].filter((el, _, all) => !all.some(o => o !== el && o.contains(el)));
        window.__parkedAsks = items.map(el => ({ el, parent: el.parentNode }));
        items.forEach(el => el.remove());
        return { n: items.length, left: asks.querySelectorAll(ITEM_SEL).length };
      }, { TOPIC, ITEM_SEL });
      assert(parked.n > 0 && parked.left === 0, `${tag}: every ask left the stack ${JSON.stringify(parked)}`);
      await waitUntil(`${tag}: no bar for an empty stack`, async () => {
        const m = await model(p);
        return { ok: !m.bar && !m.stuckAttr && m.reserve === 0 && !m.reg.stuck, detail: JSON.stringify({ bar: m.bar, reserve: m.reserve, reg: m.reg }) };
      });
      await p.evaluate(() => { const { el, parent } = window.__parkedAsks[0]; parent.appendChild(el); });
      await waitUntil(`${tag}: the bar returns with an ask`, async () => {
        const m = await model(p);
        return { ok: m.barParent && m.barNext && m.barUI && m.dots.length === 1 && m.title === '열린 질문 1건', detail: JSON.stringify({ bar: m.bar, next: m.barNext, dots: m.dots, title: m.title }) };
      });

      // The bar leaves with its stack.
      await p.evaluate(TOPIC => document.querySelector(TOPIC + ' > .wb-asks').remove(), TOPIC);
      await waitUntil(`${tag}: bar pruned with its stack`, () => p.evaluate(() =>
        !document.querySelector('.wb-pg-bar') && window.wbAskPager.bars.length === 0 && window.wbAskPager.dockReserve() === 0));
      await p.close();
    }
    // The bar's surface follows the theme.
    for (const device of ['desktop', 'mobile']) assert(lum(out[`dark-${device}`].bg) < lum(out[`light-${device}`].bg), `${device}: dark bar darker than light ${JSON.stringify(out)}`);
    assert.deepEqual(errors, [], 'browser script errors');
    console.log(JSON.stringify(out));
  } finally { await b.close(); }
})().catch(e => { console.error(e); process.exit(1); });
