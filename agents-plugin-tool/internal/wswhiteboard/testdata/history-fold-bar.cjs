// args: three.html four.html resize.html mockup.html [shots]. Fold Bar B and
// the compact reply card (history_fold_bar_browser_test.go): window accounting
// at the expanded height (also across resizes), keyboard toggles with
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

// Tags the live folds (B, C and the live tail's run L) and returns the
// topic's shape.
const shape = p => p.evaluate(sel => {
  const t = document.querySelector(sel), live = t.querySelector('.history-live');
  const folds = [...live.querySelectorAll('details.wb-lfold')];
  folds.forEach((f, i) => f.setAttribute('data-tf', 'BCL'[i + 3 - folds.length] || 'X'));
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

// The live rows with closed folds at their expanded height (the window's
// own accounting), and the cut rule: whole rows to >= 1000px, no more.
const windowed = p => p.evaluate(sel => {
  const live = document.querySelector(sel + ' .history-live');
  const shut = [...live.querySelectorAll('details.wb-lfold:not([open])')];
  shut.forEach(f => { f.open = true; });
  const rows = [...live.children].filter(n => n.matches('.timeline-row')).map(n => n.getBoundingClientRect().height);
  shut.forEach(f => { f.open = false; });
  const collapsed = [...live.children].filter(n => n.matches('.timeline-row')).reduce((s, n) => s + n.getBoundingClientRect().height, 0);
  return { full: rows.reduce((s, h) => s + h, 0), top: rows[0], collapsed };
}, T);

async function open(b, file, scheme) {
  const p = await b.newPage({ viewport: { width: 1280, height: 900 }, colorScheme: scheme });
  p.__errors = [];
  p.on('pageerror', e => p.__errors.push(e.message));
  await p.addInitScript(() => {
    const raf = window.requestAnimationFrame.bind(window);
    window.__raf = 0;
    window.requestAnimationFrame = fn => { window.__raf++; return raf(fn); };
  });
  await p.goto(pathToFileURL(file).href);
  await p.evaluate(value => document.documentElement.setAttribute('data-theme', value), scheme);
  await p.waitForTimeout(600);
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
      // Structure: B fills the window at its expanded height, so A and R0
      // stay in the gap; every log folds (no latest logs show outside a
      // fold): C holds the older part's logs, L the live batch's tail.
      const s = await shape(p);
      assert.deepEqual(s.folds.map(f => [f.tf, f.open, f.aria, f.n, f.sys]), [['B', false, 'false', 61, true], ['C', false, 'false', 5, false], ['L', false, 'false', 1, false]], scheme + ' live folds ' + JSON.stringify(s));
      assert(s.gapRows >= 2, scheme + ': fold A and R0 stay in the gap');
      assert.deepEqual(s.shown, [], scheme + ': no log shows outside a fold');
      assert(/^5 events · /.test(s.folds[1].lbl) && s.folds[1].pv.startsWith('log 105: '), scheme + ' fold C bar ' + JSON.stringify(s.folds[1]));
      assert(/^1 events · /.test(s.folds[2].lbl) && s.folds[2].pv.startsWith('log 106: '), scheme + ' live tail bar ' + JSON.stringify(s.folds[2]));
      assert.deepEqual(s.fall, { text: 'Expand all', aria: 'false', shown: true }, scheme + ' expand-all control');
      const w = res.window = await windowed(p);
      assert(w.full >= 1000 && w.full - w.top < 1000 && w.collapsed < 1000, scheme + ' window cut at expanded heights ' + JSON.stringify(w));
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
      assert.deepEqual(await all(), { open: [true, true, true], text: 'Collapse all', aria: 'true' }, scheme + ': expand all');
      if (shots) await p.locator(T + ' details[data-tf="C"]').screenshot({ path: path.join(shots, `fold-open-${scheme}.png`) });
      await p.click(T + ' .wb-fall');
      assert.deepEqual(await all(), { open: [false, false, false], text: 'Expand all', aria: 'false' }, scheme + ': collapse all');
      // Load older: fold A and R0 come in, A counted at its expanded height.
      res.loadOlder = await measure(b, p, () => p.click(T + ' .history-gap [data-load="up"]'));
      const loaded = await shape(p);
      assert(loaded.folds.length === 4 && loaded.gapRows === 0, scheme + ' load older admits fold A ' + JSON.stringify(loaded));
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
      assert.deepEqual(back.filter(r => r[0] !== 'X'), [['B', true, 'true', true], ['C', true, 'true', false], ['L', false, 'false', false]], scheme + ' restore ' + JSON.stringify(back));
      await p.close();
      // A jump into a folded log, then into a folded system event.
      for (const [what, find] of [['log', e => e.matches('.agent') && /log 5:/.test(e.textContent)], ['system', e => e.matches('.system')]]) {
        p = await open(b, three, scheme);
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
        await p.waitForTimeout(300);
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
    // Width transitions: the initial fill (and each load) caches expanded
    // heights on rows it hands back to the gap. Narrow, load older, widen,
    // load older: each load's rows meet the whole-row 1000px cut at fresh
    // expanded geometry, so no height cached at the old width decided it.
    {
      const p = await open(b, resize, 'dark');
      const cut = () => p.evaluate(sel => {
        const live = document.querySelector(sel + ' .history-live');
        const shut = [...live.querySelectorAll('details.wb-lfold:not([open])')];
        shut.forEach(f => { f.open = true; });
        const rows = [...live.children].filter(n => n.matches('.timeline-row') && !n.hasAttribute('data-pre')).map(n => n.getBoundingClientRect().height);
        const width = live.getBoundingClientRect().width;
        shut.forEach(f => { f.open = false; });
        live.querySelectorAll(':scope > .timeline-row').forEach(n => n.setAttribute('data-pre', ''));
        const gapRows = [...live.querySelectorAll('.history-gap template')].reduce((s, tpl) => s + tpl.content.querySelectorAll('.timeline-row').length, 0);
        return { n: rows.length, full: rows.reduce((s, h) => s + h, 0), top: rows[0], width, gapRows };
      }, T);
      const first = await cut();
      assert(first.full >= 1000 && first.full - first.top < 1000 && first.gapRows > 0, 'resize fixture initial window ' + JSON.stringify(first));
      out.resize = [first];
      for (const width of [640, 1280]) {
        await p.setViewportSize({ width, height: 900 });
        await settle(p);
        await p.click(T + ' .history-gap [data-load="up"]');
        await p.waitForTimeout(300);
        await settle(p);
        const c = await cut();
        out.resize.push(c);
        assert(c.gapRows > 0 && c.full >= 1000 && c.full - c.top < 1000, `load older after resizing to ${width}px cuts at fresh expanded heights ${JSON.stringify(out.resize)}`);
      }
      assert(out.resize[1].width < out.resize[0].width && out.resize[2].width > out.resize[1].width, 'the live column narrowed then widened ' + JSON.stringify(out.resize));
      assert.deepEqual(p.__errors, [], 'resize: browser errors');
      await p.close();
    }
    console.log(JSON.stringify(out));
  } finally { await b.close(); }
})().catch(e => { console.error(e); process.exit(1); });
