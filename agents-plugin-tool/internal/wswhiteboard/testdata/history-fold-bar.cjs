// args: three.html four.html resize.html mockup.html [shots]. Fold Bar B and
// the compact reply card (history_fold_bar_browser_test.go): window accounting
// at the visible height (also across resizes), keyboard toggles with
// aria-expanded, expand/collapse all, the system toggle, jump reveal, swap
// restore, the live-tail run, the reply insets and inline clocks, plus
// measurements of each toggle and load.
const assert = require('node:assert/strict');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [three, four, resize, mockup, shots] = process.argv.slice(2);
const T = '.topic[data-topic="t"]';
const settle = p => p.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));

// Forced layouts in a devtools.timeline trace: Layout events that start
// inside script execution on the same thread.
function forced(buf) {
  const ev = JSON.parse(buf.toString()).traceEvents, spans = (names) => {
    const out = [], open = new Map();
    ev.forEach(e => {
      if (!names.includes(e.name)) return;
      const k = e.pid + ':' + e.tid + ':' + e.name;
      if (e.ph === 'X') out.push({ k: e.pid + ':' + e.tid, a: e.ts, b: e.ts + (e.dur || 0) });
      else if (e.ph === 'B') open.set(k, e.ts);
      else if (e.ph === 'E' && open.has(k)) { out.push({ k: e.pid + ':' + e.tid, a: open.get(k), b: e.ts }); open.delete(k); }
    });
    return out;
  };
  const js = spans(['FunctionCall', 'EventDispatch', 'EvaluateScript', 'TimerFire', 'FireAnimationFrame', 'v8.callFunction']);
  return spans(['Layout']).filter(l => js.some(s => s.k === l.k && l.a >= s.a && l.a < s.b)).length;
}

async function measure(b, p, act) {
  await p.evaluate(sel => {
    window.__mut = 0;
    window.__mo = new MutationObserver(r => { window.__mut += r.length; });
    window.__mo.observe(document.querySelector(sel), { subtree: true, childList: true, attributes: true, characterData: true });
  }, T);
  const reqs = [], on = r => reqs.push(r.url());
  p.on('request', on);
  await b.startTracing(p, { categories: ['devtools.timeline'] });
  await act();
  await settle(p);
  const trace = await b.stopTracing();
  p.off('request', on);
  const mutations = await p.evaluate(() => { window.__mo.disconnect(); return window.__mut; });
  return { mutations, forcedLayouts: forced(trace), requests: reqs.length };
}

// Tags the live folds (A, B, C and the live tail's run L) and returns the
// topic's shape.
const shape = p => p.evaluate(sel => {
  const t = document.querySelector(sel), live = t.querySelector('.history-live');
  const folds = [...live.querySelectorAll('details.wb-lfold')];
  folds.forEach((f, i) => f.setAttribute('data-tf', 'ABCL'[i + 4 - folds.length] || 'X'));
  const fall = t.querySelector('.wb-fall');
  return {
    folds: folds.map(f => ({ tf: f.getAttribute('data-tf'), open: f.open, aria: f.querySelector('summary').getAttribute('aria-expanded'), n: f.querySelectorAll('.wb-entry').length,
      lbl: f.querySelector('.lbl').textContent, pv: f.querySelector('.wb-fpv').textContent, sys: !!f.querySelector('.wb-fsys') })),
    gapRows: [...live.querySelectorAll('.history-gap template')].reduce((s, tpl) => s + tpl.content.querySelectorAll('.timeline-row').length, 0),
    shown: [...live.querySelectorAll('.wb-entry.agent')].filter(e => !e.closest('details.wb-lfold') && !e.querySelector('.wb-reply')).map(e => (e.textContent.match(/log \d+/) || ['?'])[0]),
    replies: live.querySelectorAll('.wb-reply').length,
    fall: fall && { text: fall.textContent, aria: fall.getAttribute('aria-expanded'), shown: getComputedStyle(fall).display !== 'none' },
  };
}, T);

const ready = p => p.waitForFunction(() => {
  const h = document.querySelector('.wb-history');
  return h?._wbHistoryBound && !h._wbHistoryFilling && !h._wbHistoryPending.length;
});

async function open(b, file, scheme, tall = false) {
  const p = await b.newPage({ viewport: { width: 1280, height: 900 }, colorScheme: scheme });
  p.__errors = [];
  p.on('pageerror', e => p.__errors.push(e.message));
  await p.addInitScript(() => {
    const raf = window.requestAnimationFrame.bind(window);
    window.__raf = 0;
    window.requestAnimationFrame = fn => { window.__raf++; return raf(fn); };
  });
  // For jump tests leave an older fold behind the gap even at closed
  // heights. The ordinary fixture below uses the unmodified stylesheet.
  if (tall) await p.addInitScript(() => {
    const sheet = new CSSStyleSheet();
    sheet.replaceSync('.timeline-row:has(.wb-fsys) { min-height: 1000px }');
    document.adoptedStyleSheets = [sheet];
  });
  await p.goto(pathToFileURL(file).href);
  await p.evaluate(value => document.documentElement.setAttribute('data-theme', value), scheme);
  await ready(p);
  return p;
}

async function rails(p) {
  return p.evaluate(sel => {
    const r = n => n.getBoundingClientRect();
    const replies = [...document.querySelectorAll(sel + ' .history-live .wb-reply')];
    const about = replies.find(n => n.querySelector('.wb-rabout')), plain = replies.find(n => !n.querySelector('.wb-rabout'));
    const card = r(about.querySelector('.wb-rcard')), body = about.querySelector('.wb-rbody'), raq = about.querySelector('.wb-raq');
    const icon = r(about.querySelector('.wb-rqi'));
    const stamp = r(about.querySelector('.wb-rabout > .wb-rstamp .entry-at'));
    const pcard = r(plain.querySelector('.wb-rcard'));
    const plainStamp = r(plain.querySelector('.wb-rrow > .wb-rstamp .entry-at'));
    return {
      pad: getComputedStyle(about).paddingLeft,
      qi: icon.left + icon.width / 2 - card.left,
      body: r(body).left - card.left,
      right: card.right - r(body).right,
      plain: r(plain.querySelector('.wb-rbody')).left - pcard.left,
      plainRight: pcard.right - r(plain.querySelector('.wb-rbody')).right,
      clock: stamp.width > 0 && icon.right < stamp.left && stamp.right < r(raq).left &&
        stamp.top < icon.bottom && stamp.bottom > icon.top,
      plainClock: plainStamp.width > 0 && Math.abs(plainStamp.left - pcard.left - 16) <= 1,
      clocks: replies.map(n => n.querySelectorAll('.entry-at').length),
      italic: getComputedStyle(raq).fontStyle,
      aboutText: raq.textContent, aboutMarkup: raq.children.length,
      aboutKids: [...about.querySelector('.wb-rabout').children].map(n => n.tagName.toLowerCase()),
      md: { strong: !!body.querySelector('strong'), li: body.querySelectorAll('li').length, wref: !!body.querySelector('a') },
    };
  }, T);
}

(async () => {
  const b = await chromium.launch();
  const out = {};
  try {
    for (const scheme of ['dark', 'light']) {
      const res = out[scheme] = {};
      let p = await open(b, three, scheme);
      // A and B hold over 100 entries, but the entire closed history fits.
      const s = await shape(p);
      assert.deepEqual(s.folds.map(f => [f.tf, f.open, f.aria, f.n, f.sys]),
        [['A', false, 'false', 42, true], ['B', false, 'false', 61, true], ['C', false, 'false', 5, false], ['L', false, 'false', 1, false]],
        scheme + ' live folds ' + JSON.stringify(s));
      assert.equal(s.gapRows, 0);
      assert.deepEqual(s.shown, [], scheme + ': no log shows outside a fold');
      const [, , c, tail] = s.folds;
      assert(/^5 events · /.test(c.lbl) && c.pv.startsWith('log 105: '), scheme + ' fold C bar ' + JSON.stringify(c));
      assert(/^1 events · /.test(tail.lbl) && tail.pv.startsWith('log 106: '), scheme + ' live tail bar ' + JSON.stringify(tail));
      assert.deepEqual(s.fall, { text: 'Expand all', aria: 'false', shown: true }, scheme + ' expand-all control');
      res.window = await p.evaluate(sel => [...document.querySelectorAll(sel + ' .history-live > .timeline-row')]
        .reduce((sum, r) => sum + r.getBoundingClientRect().height, 0), T);
      assert(res.window > 0 && res.window < 1000, scheme + ' short visible window ' + res.window);
      if (shots) {
        await p.mouse.move(0, 0);
        await p.locator(T + ' .history-live').screenshot({ path: path.join(shots, `fold-bar-${scheme}.png`) });
      }
      // Keyboard: Enter opens, Space closes, aria-expanded follows.
      await p.focus(T + ' details[data-tf="C"] > summary');
      res.toggle = await measure(b, p, () => p.keyboard.press('Enter'));
      assert.deepEqual(await p.evaluate(() => { const f = document.querySelector('details[data-tf="C"]'); return [f.open, f.querySelector('summary').getAttribute('aria-expanded')]; }), [true, 'true'], scheme + ': Enter opens');
      await p.keyboard.press(' ');
      await settle(p);
      assert.deepEqual(await p.evaluate(() => { const f = document.querySelector('details[data-tf="C"]'); return [f.open, f.querySelector('summary').getAttribute('aria-expanded')]; }), [false, 'false'], scheme + ': Space closes');
      // The system toggle: hidden by default, independent, reversible.
      await p.click(T + ' details[data-tf="B"] > summary');
      const sys = () => p.evaluate(() => {
        const f = document.querySelector('details[data-tf="B"]'), bt = f.querySelector('.wb-fsys');
        return { open: f.open, shown: [...f.querySelectorAll('.wb-entry.system')].filter(e => e.getBoundingClientRect().height > 0).length, aria: bt.getAttribute('aria-expanded'), text: bt.textContent };
      });
      const hidden = await sys();
      assert(hidden.open && hidden.shown === 0 && hidden.aria === 'false' && /^Show 1 /.test(hidden.text), scheme + ' system events hidden by default ' + JSON.stringify(hidden));
      res.system = await measure(b, p, () => p.click(T + ' details[data-tf="B"] .wb-fsys'));
      const on = await sys();
      assert(on.open && on.shown === 1 && on.aria === 'true', scheme + ' system toggle shows ' + JSON.stringify(on));
      await p.click(T + ' details[data-tf="B"] .wb-fsys');
      const off = await sys();
      assert(off.open && off.shown === 0 && off.aria === 'false', scheme + ' system toggle reverses ' + JSON.stringify(off));
      await p.click(T + ' details[data-tf="B"] > summary');
      // Expand all / collapse all.
      res.expandAll = await measure(b, p, () => p.click(T + ' .wb-fall'));
      const all = () => p.evaluate(sel => ({ open: [...document.querySelectorAll(sel + ' .history-live details.wb-lfold')].map(f => f.open && f.querySelector('summary').getAttribute('aria-expanded') === 'true'),
        text: document.querySelector(sel + ' .wb-fall').textContent, aria: document.querySelector(sel + ' .wb-fall').getAttribute('aria-expanded') }), T);
      assert.deepEqual(await all(), { open: [true, true, true, true], text: 'Collapse all', aria: 'true' }, scheme + ': expand all');
      if (shots) await p.locator(T + ' details[data-tf="C"]').screenshot({ path: path.join(shots, `fold-open-${scheme}.png`) });
      await p.click(T + ' .wb-fall');
      assert.deepEqual(await all(), { open: [false, false, false, false], text: 'Expand all', aria: 'false' }, scheme + ': collapse all');
      // Prose aligns with the icon centre. The clock leads the quote or plain text.
      const rl = res.rails = await rails(p);
      assert.equal(rl.pad, '12px', scheme + ' card padding');
      [['qi', rl.qi], ['body', rl.body], ['right', rl.right], ['plain', rl.plain], ['plainRight', rl.plainRight]].forEach(([k, v]) => assert(Math.abs(v - 16) <= 1, `${scheme} ${k} rail ${v}px != 16px`));
      assert.deepEqual(rl.clocks, [1, 1], scheme + ' one clock per reply');
      assert(rl.clock && rl.plainClock, scheme + ' inline clocks ' + JSON.stringify(rl));
      assert(rl.italic === 'italic' && rl.aboutText.includes('<b>fold</b>') && rl.aboutMarkup === 0, scheme + ' escaped italic about ' + JSON.stringify(rl));
      assert.deepEqual(rl.aboutKids, ['svg', 'span', 'span'], scheme + ': question icon, clock and question');
      assert.deepEqual(rl.md, { strong: true, li: 2, wref: true }, scheme + ' compact Markdown with a wref');
      if (shots) {
        await p.mouse.move(0, 0);
        await p.locator(T + ' .history-live .wb-reply:has(.wb-rabout)').screenshot({ path: path.join(shots, `reply-${scheme}.png`) });
      }
      // Long unbroken text wraps within the quote and clips after four lines.
      const quote = await p.evaluate(sel => {
        const well = document.querySelector(sel + ' .wb-rabout'), text = well.querySelector('.wb-raq');
        const original = text.textContent;
        text.textContent = 'x'.repeat(1024);
        const css = getComputedStyle(well);
        const lines = (well.clientHeight - parseFloat(css.paddingTop)) / parseFloat(css.lineHeight);
        const clipped = well.scrollHeight > well.clientHeight && well.scrollWidth <= well.clientWidth;
        text.textContent = original;
        return { lines, clipped };
      }, T);
      assert(quote.clipped && Math.abs(quote.lines - 4) < 0.1, scheme + ' quote clamp ' + JSON.stringify(quote));
      // No idle frame loop once settled.
      await p.waitForTimeout(300);
      const raf0 = await p.evaluate(() => window.__raf);
      await p.waitForTimeout(500);
      res.idleFrames = await p.evaluate(() => window.__raf) - raf0;
      assert.deepEqual(p.__errors, [], scheme + ': browser errors');
      // A swap restores open folds and the system toggle.
      await p.click(T + ' details[data-tf="C"] > summary');
      await p.click(T + ' details[data-tf="B"] > summary');
      await p.click(T + ' details[data-tf="B"] .wb-fsys');
      const snap = await p.evaluate(() => window.wbHistory.capture(document));
      await p.close();
      p = await open(b, three, scheme);
      await p.evaluate(s => window.wbHistory.restore(document, s), snap);
      await settle(p);
      await shape(p);
      const back = await p.evaluate(() => [...document.querySelectorAll('details[data-tf]')].map(f => [f.getAttribute('data-tf'), f.open, f.querySelector('summary').getAttribute('aria-expanded'), f.classList.contains('wb-show-sys')]));
      assert.deepEqual(back, [['A', false, 'false', false], ['B', true, 'true', true], ['C', true, 'true', false], ['L', false, 'false', false]], scheme + ' restore ' + JSON.stringify(back));
      await p.close();
      // A jump into a folded log, then into a folded system event.
      for (const [what, find] of [['log', e => e.matches('.agent') && /log 5:/.test(e.textContent)], ['system', e => e.matches('.system')]]) {
        p = await open(b, three, scheme, true);
        const id = await p.evaluate(src => {
          const find = eval(src);
          for (const tpl of document.querySelectorAll('.history-gap template')) {
            const e = [...tpl.content.querySelectorAll('details.wb-lfold .wb-entry')].find(find);
            if (e) return e.id;
          }
          return null;
        }, find.toString());
        assert(id, `${scheme} ${what}: a folded target in the gap`);
        await p.evaluate(id => window.wbHistory.loadTarget(document, id), id);
        await p.waitForFunction(id => document.getElementById(id)?.getBoundingClientRect().height > 0, id);
        const at = await p.evaluate(id => {
          const n = document.getElementById(id), f = n && n.closest('details.wb-lfold');
          return n && { live: !!n.closest('.history-live'), visible: n.getBoundingClientRect().height > 0, open: !!f && f.open, aria: f && f.querySelector('summary').getAttribute('aria-expanded') };
        }, id);
        assert.deepEqual(at, { live: true, visible: true, open: true, aria: 'true' }, `${scheme} ${what} jump reveals ${id}`);
        await p.close();
      }
      // A further log becomes the live tail's run; the prior tail joins C.
      p = await open(b, four, scheme);
      const s4 = await shape(p);
      assert.deepEqual(s4.shown, [], scheme + ': a further log folds too');
      assert.deepEqual(s4.folds.slice(-2).map(f => [f.n, f.pv.slice(0, 9)]), [[6, 'log 106: '], [1, 'log 107: ']], scheme + ' log 106 moved into fold C ' + JSON.stringify(s4.folds));
      await p.close();
      // Mockup references (v3 padding, rail guide off).
      if (shots) {
        const m = await b.newPage({ viewport: { width: 1280, height: 900 } });
        await m.goto(pathToFileURL(mockup).href);
        await m.click(`[data-group="theme"] [data-v="${scheme}"]`);
        await m.locator('#padHost').screenshot({ path: path.join(shots, `ref-reply-${scheme}.png`) });
        await m.click('[data-group="view"] [data-v="stream"]');
        await m.waitForTimeout(200);
        await m.locator('#hist').screenshot({ path: path.join(shots, `ref-stream-${scheme}.png`) });
        await m.close();
      }
    }
    // Resize between loads and measure each new set of whole rows using
    // the visible boxes at that width.
    {
      const p = await open(b, resize, 'dark');
      const cut = () => p.evaluate(sel => {
        const live = document.querySelector(sel + ' .history-live');
        const rows = [...live.children].filter(n => n.matches('.timeline-row') && !n.hasAttribute('data-pre')).map(n => n.getBoundingClientRect().height);
        const width = live.getBoundingClientRect().width;
        live.querySelectorAll(':scope > .timeline-row').forEach(n => n.setAttribute('data-pre', ''));
        const gapRows = [...live.querySelectorAll('.history-gap template')].reduce((s, tpl) => s + tpl.content.querySelectorAll('.timeline-row').length, 0);
        return { n: rows.length, visible: rows.reduce((s, h) => s + h, 0), top: rows[0], width, gapRows };
      }, T);
      const first = await cut();
      assert(first.visible >= 1000 && first.visible - first.top < 1000 && first.gapRows > 0, 'resize fixture initial window ' + JSON.stringify(first));
      out.resize = [first];
      for (const width of [640, 1280]) {
        await p.setViewportSize({ width, height: 900 });
        await settle(p);
        const load = await measure(b, p, () => p.click(T + ' .history-gap [data-load="up"]'));
        await ready(p);
        const c = await cut();
        out.resize.push({ ...c, load });
        assert(c.gapRows > 0 && c.visible >= 1000 && c.visible - c.top < 1000, `load older after resizing to ${width}px cuts at fresh visible heights ${JSON.stringify(out.resize)}`);
      }
      // A live append on this bound host must leave the user's open fold,
      // loaded nodes and remaining gap in place, even after a size change.
      await p.evaluate(() => {
        const live = document.querySelector('.history-live');
        const fold = live.querySelector('details.wb-lfold');
        fold.open = true;
        const prior = [...live.children], gap = live.querySelector('.history-gap');
        const count = gap.dataset.count;
        const added = document.createElement('div');
        added.className = 'timeline-row';
        added.dataset.row = 'live-append';
        added.style.height = '1200px';
        live.append(added);
        window.wbHistory.init(document);
        window.__retained = () => fold.open && gap.dataset.count === count &&
          prior.every((n, i) => live.children[i] === n) && live.lastElementChild === added;
      });
      await settle(p);
      await ready(p);
      assert(await p.evaluate(() => window.__retained()), 'live append preserves the visible window and open rows');
      assert(out.resize[1].width < out.resize[0].width && out.resize[2].width > out.resize[1].width, 'the live column narrowed then widened ' + JSON.stringify(out.resize));
      assert.deepEqual(p.__errors, [], 'resize: browser errors');
      await p.close();
    }
    console.log(JSON.stringify(out));
  } finally { await b.close(); }
})().catch(e => { console.error(e); process.exit(1); });
