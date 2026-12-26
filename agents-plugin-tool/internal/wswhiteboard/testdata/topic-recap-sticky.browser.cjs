// args: base-url [shots-dir]. The sticky stacking invariant: the topic recap
// bar lives inside .tophead (clamped to two lines) so the rail's
// --wb-topic-head-h covers it, and a stuck unpaired summary or paired
// head/tools row sits directly below the topic head with its designed stuck
// actions visible. The topic holds an open question, so its jump bar
// (pill-pager.js) makes the topic overflow: clip: neither sticky head may be
// trapped by it, and the bar sticks to the bottom clear of the stuck heads.
// Dark and light, desktop and short viewports.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { waitUntil } = require('../../wstestutil/js/testwait.cjs');

const base = process.argv[2], shots = process.argv[3] || '';
if (shots) fs.mkdirSync(shots, { recursive: true });
const errors = [];

async function open(b, theme, size) {
  const p = await b.newPage({ viewport: size, colorScheme: theme });
  p.on('pageerror', e => errors.push(e.message));
  await p.goto(base + '/');
  await p.evaluate(theme => {
    document.documentElement.setAttribute('data-theme', theme);
    // The dashboard mounts body frames once their disclosure is open and
    // sizes them from their messages; reproduce that here.
    function closed(n) { return n.tagName === 'DETAILS' ? !n.open : n.hasAttribute('hidden'); }
    function mount(root) {
      root.querySelectorAll('div.doc-frame[data-srcdoc]').forEach(p => {
        for (let n = p.parentElement; n; n = n.parentElement) if (closed(n)) return;
        const f = document.createElement('iframe');
        for (const a of p.attributes) if (a.name !== 'data-sandbox') f.setAttribute(a.name, a.value);
        f.setAttribute('sandbox', p.dataset.sandbox);
        f.srcdoc = p.dataset.srcdoc;
        p.replaceWith(f);
      });
    }
    window.addEventListener('message', e => {
      if (!e.data || e.data.wbDoc !== 'height') return;
      const f = [...document.querySelectorAll('iframe.doc-frame')].find(f => f.contentWindow === e.source);
      if (f) f.style.height = e.data.height + 'px';
      if (f) e.source.postMessage({ wbDoc: 'theme', docKey: e.data.docKey, theme }, '*');
    });
    mount(document);
  }, theme);
  const ready = () => p.evaluate(() => {
    const frames = [...document.querySelectorAll('.entry-panel iframe.doc-frame')];
    return { rail: !!document.querySelector('.wb-rail .topic > .tophead'), frames: frames.map(f => f.style.height),
      placeholders: document.querySelectorAll('.entry-panel div.doc-frame').length,
      panels: [...document.querySelectorAll('.entry-panel')].map(n => n.tagName + '#' + n.id + (n.open || n.hasAttribute('data-open') ? ':open' : ':closed')) };
  });
  try {
    await waitUntil('rail installed and panel frames sized', async () => {
      const s = await ready();
      return s.rail && s.frames.length >= 2 && s.frames.every(h => parseFloat(h) > 400);
    });
  } catch (e) {
    console.error('setup state', JSON.stringify(await ready()));
    throw e;
  }
  await settle(p);
  return p;
}

// Resolves once the topic head and both panel heads keep the same geometry
// and stuck class for three consecutive frames.
async function settle(p) {
  await p.evaluate(async () => {
    const els = () => [document.querySelector('.topic > .tophead'),
      ...document.querySelectorAll('.entry-panel > summary, .entry-panel > .entry-panel-head, .entry-panel > .entry-panel-tools')];
    let last = '', stable = 0;
    for (let i = 0; i < 240; i++) {
      await new Promise(requestAnimationFrame);
      const key = els().map(n => {
        const r = n.getBoundingClientRect();
        return [r.top, r.height, n.classList.contains('wb-panel-stuck')].join(':');
      }).join('|') + '@' + scrollY;
      stable = key === last ? stable + 1 : 0;
      if (stable >= 3) return;
      last = key;
    }
    throw new Error('heads never settled');
  });
}

async function capture(p, name) {
  if (!shots) return;
  await p.mouse.move(0, 0); // no hover tint in a capture
  await p.screenshot({ path: path.join(shots, name + '.png') });
}

// Geometry and action visibility for one card's head row.
function probe(p, which) {
  return p.evaluate(which => {
    const topic = document.querySelector('.topic[data-topic="s"]');
    const head = topic.querySelector(':scope > .tophead');
    const tsub = head.querySelector(':scope > .tsub'), recap = tsub && tsub.querySelector(':scope > .trecap');
    const panel = which === 'paired'
      ? topic.querySelector('.wb-paired-b > div.entry-panel')
      : [...topic.querySelectorAll('details.entry-panel:not(.msg)')].find(d => !d.closest('.wb-paired-b'));
    const sum = panel.querySelector(which === 'paired' ? ':scope > .entry-panel-head' : ':scope > summary');
    const tools = which === 'paired' ? panel.querySelector(':scope > .entry-panel-tools') : sum;
    const rect = n => { const r = n.getBoundingClientRect(); return { top: r.top, bottom: r.bottom, height: r.height }; };
    const shown = n => {
      if (!n) return false;
      const r = n.getBoundingClientRect(), cs = getComputedStyle(n);
      return r.width > 0 && r.height > 0 && cs.visibility !== 'hidden';
    };
    const lh = recap ? parseFloat(getComputedStyle(recap).lineHeight) : 0;
    const bar = topic.querySelector(':scope > .wb-pg-bar'), asks = topic.querySelector(':scope > .wb-asks');
    return {
      overflow: getComputedStyle(topic).overflowY, headPos: getComputedStyle(head).position,
      bar: bar && rect(bar), barNext: !!bar && bar.nextElementSibling === asks, barStuck: !!bar && bar.hasAttribute('data-wb-pg-stuck'),
      vh: document.documentElement.clientHeight,
      head: rect(head), tsub: tsub && rect(tsub), recap: recap && rect(recap), recapLine: lh,
      recapClamped: !!recap && recap.scrollHeight > recap.clientHeight + 1,
      sum: rect(sum), tools: rect(tools), stuck: sum.classList.contains('wb-panel-stuck'),
      stuckBg: [...new Set([sum, tools])].map(n => getComputedStyle(n).backgroundColor),
      headH: parseFloat(getComputedStyle(sum).getPropertyValue('--wb-topic-head-h')) || 0,
      present: ['.pfmention', '.mref', '.pchev'].filter(s => panel.querySelector(s)),
      visible: ['.pmark', '.pfmention', '.pchev', '.mref', '.pdg-chip', '.d-zoom-grp']
        .filter(s => shown(sum.querySelector(s)) || shown(tools.querySelector(s))),
    };
  }, which);
}

// Computed colors serialize alpha as `/ a)` (oklab, color()) or rgba(..., a).
function opaque(bg) {
  if (bg === 'transparent') return false;
  const m = bg.match(/\/\s*([\d.]+)\s*\)$/) || bg.match(/^rgba\(.*,\s*([\d.]+)\)$/);
  return !m || parseFloat(m[1]) >= 0.999;
}

async function stick(p, which) {
  await p.evaluate(which => {
    const topic = document.querySelector('.topic[data-topic="s"]');
    const head = topic.querySelector(':scope > .tophead');
    const panel = which === 'paired'
      ? topic.querySelector('.wb-paired-b > div.entry-panel')
      : [...topic.querySelectorAll('details.entry-panel:not(.msg)')].find(d => !d.closest('.wb-paired-b'));
    // Place the panel start 150px above the topic head's bottom edge.
    const y = scrollY + panel.getBoundingClientRect().top - head.getBoundingClientRect().height + 150;
    window.scrollTo({ top: y, behavior: 'instant' });
  }, which);
  const sel = which === 'paired' ? '.wb-paired-b > div.entry-panel > .entry-panel-head' : 'details.entry-panel:not(.msg) > summary';
  await waitUntil(which + ' head stuck', () => p.evaluate(sel =>
    [...document.querySelectorAll(sel)].some(n => n.classList.contains('wb-panel-stuck')), sel));
  await settle(p);
}

(async () => {
  const b = await chromium.launch();
  try {
    for (const theme of ['dark', 'light']) {
      for (const size of [{ width: 1440, height: 900 }, { width: 1280, height: 600 }]) {
        const label = `${theme} ${size.width}x${size.height}`;
        const p = await open(b, theme, size);
        const tag = `board-${theme}-${size.width}x${size.height}`;
        await capture(p, tag);

        // Rest: the recap bar sits inside the topic head, clamped to two lines;
        // full header actions show while unstuck.
        for (const which of ['unpaired', 'paired']) {
          const r = await probe(p, which);
          assert.ok(r.tsub && r.recap, `${label} ${which}: .tsub > .trecap inside .tophead`);
          assert.ok(r.tsub.top >= r.head.top - 0.5 && r.tsub.bottom <= r.head.bottom + 0.5, `${label}: recap bar within .tophead ${JSON.stringify(r)}`);
          assert.ok(r.recap.height <= 2 * r.recapLine + 2, `${label}: recap clamps to two lines ${JSON.stringify(r)}`);
          assert.equal(r.stuck, false, `${label} ${which}: unstuck at rest`);
          assert.deepEqual(r.present, ['.pfmention', '.mref', '.pchev'], `${label} ${which}: header actions kept`);
          for (const s of ['.pfmention', '.mref', '.pchev']) assert.ok(r.visible.includes(s), `${label} ${which}: ${s} visible at rest ${JSON.stringify(r.visible)}`);
        }
        const rest = await probe(p, 'unpaired');
        assert.ok(rest.recapClamped, `${label}: long recap is clamped`);
        // The jump bar's topic clips instead of hiding its overflow, so it is
        // no scroll container and the heads stick to the page.
        assert.ok(rest.bar && rest.barNext, `${label}: jump bar right before the open question ${JSON.stringify(rest.bar)}`);
        assert.equal(rest.overflow, 'clip', `${label}: a topic holding a jump bar clips its overflow`);
        assert.equal(rest.headPos, 'sticky', `${label}: sticky topic head`);
        if (shots) {
          // The paired turn (head, about quote, reply band) just below the topic head, unstuck.
          await p.evaluate(() => {
            const card = document.querySelector('.wb-paired-b');
            const head = document.querySelector('.topic > .tophead');
            window.scrollTo({ top: scrollY + card.getBoundingClientRect().top - head.getBoundingClientRect().height - 120, behavior: 'instant' });
          });
          await settle(p);
          await capture(p, `${tag}-turn`);
          await p.evaluate(() => window.scrollTo({ top: 0, behavior: 'instant' }));
          await settle(p);
        }

        // Stuck: the panel head row sits directly below the topic head, whose
        // measured height (recap bar included) the rail publishes.
        for (const which of ['unpaired', 'paired']) {
          await stick(p, which);
          const r = await probe(p, which);
          assert.equal(r.stuck, true, `${label} ${which}: stuck`);
          assert.ok(Math.abs(r.head.top) <= 1, `${label} ${which}: topic head pinned at the top ${JSON.stringify(r)}`);
          assert.ok(Math.abs(r.headH - r.head.height) <= 1, `${label} ${which}: --wb-topic-head-h covers the recap bar ${JSON.stringify(r)}`);
          assert.ok(r.sum.top >= r.head.bottom - 1 && r.sum.top <= r.head.bottom + 1, `${label} ${which}: stuck head directly below the topic head ${JSON.stringify(r)}`);
          assert.ok(r.tools.top >= r.head.bottom - 1, `${label} ${which}: stuck tools below the topic head ${JSON.stringify(r)}`);
          assert.ok(r.recap.bottom <= r.sum.top + 0.5, `${label} ${which}: recap bar not covered ${JSON.stringify(r)}`);
          const want = which === 'paired' ? ['.pfmention', '.pchev'] : ['.pmark', '.pfmention', '.pchev'];
          for (const s of want) assert.ok(r.visible.includes(s), `${label} ${which}: ${s} visible while stuck ${JSON.stringify(r.visible)}`);
          for (const s of ['.mref', '.pdg-chip', '.d-zoom-grp']) assert.ok(!r.visible.includes(s), `${label} ${which}: ${s} compacts away while stuck`);
          assert.deepEqual(r.present, ['.pfmention', '.mref', '.pchev'], `${label} ${which}: stuck keeps the action nodes`);
          // The stuck row must cover the scrolled body at once: an opaque
          // background with no fade-in from a transparent rest.
          for (const bg of r.stuckBg) assert.ok(opaque(bg), `${label} ${which}: stuck row background opaque, got ${bg}`);
          // Under overflow: clip the jump bar sticks to the page bottom while
          // the heads stick to its top, and the two never meet.
          assert.equal(r.overflow, 'clip', `${label} ${which}: topic still clips`);
          await waitUntil(`${label} ${which}: jump bar stuck`, async () => (await probe(p, which)).barStuck);
          const jb = await probe(p, which);
          assert.ok(Math.abs(jb.bar.bottom - jb.vh) <= 1.5, `${label} ${which}: jump bar on the bottom edge ${JSON.stringify(jb.bar)}`);
          assert.ok(jb.bar.top >= Math.max(jb.head.bottom, jb.sum.bottom, jb.tools.bottom) - 0.5, `${label} ${which}: jump bar clear of the stuck heads ${JSON.stringify(jb)}`);
          await capture(p, `${tag}-stuck-${which}`);
        }
        await p.close();
      }
    }
  } finally {
    await b.close();
  }
  assert.deepEqual(errors, [], 'page errors');
  console.log('topic recap sticky: ok');
})().catch(e => { console.error(e); process.exit(1); });
