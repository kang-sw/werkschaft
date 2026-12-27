// Run by TestHostMentionSyncBrowser: the board selection mention chip
// (dashboard-composer-selections.js syncHostMention / follow) on a large
// board document. Each path is traced in Chromium and counted:
//   - traversal: Range.intersectsNode and TreeWalker.nextNode calls,
//     element/range client-rect and computed-style reads;
//   - forced layouts: Layout trace events script asked for, attributed by
//     stack to the mention path, and whether the document scheduler's flush
//     (wswhiteboard layout-phase.js) ran them;
//   - script time of the frames' animation callbacks.
// Paths: typing and caret moves, a pointer drag across entries, shift
// extension, a rapid burst of selection changes, scroll follow, resize
// follow, insert/edit/remove of the mention, and one sync plus the drag
// after the board grows fourfold (traversal must not scale with the board).
// HOST_MENTION_MEASURE=1 prints the numbers without enforcing the gates.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);
const MEASURE = process.env.HOST_MENTION_MEASURE === '1';
// Bounded per-path traversal: a sync visits the selected nodes, never the
// board. Base (6f52372caf) cost 2602 intersectsNode / 1202 nextNode for one
// three-entry sync and up to 26010 / 12020 per path; 400 keeps each path
// under 2% of that baseline (ticket 261215 Result).
const MAX_INTERSECTS = 400;
const MAX_NEXT_NODE = 400;
// Functions of the mention path, by name (the bundle is one served file).
const MENTION_FNS = new Set(['syncHostMention', 'hostMention', 'selectionMentions', 'endRect', 'placeMention', 'follow',
  'copySelected', 'readHostMention', 'writeHostMention', 'placeAt', 'adoptMention', 'requestHostMention', 'mentionPoint',
  'textVerdict', 'within', 'ensureMentionChip']);
const JS = new Set(['FunctionCall', 'EvaluateScript', 'EventDispatch', 'TimerFire', 'FireAnimationFrame', 'FireIdleCallback', 'RunMicrotasks', 'v8.run', 'v8.callFunction', 'V8.Execute', 'v8.evaluateModule']);

function spans(events) {
  const out = [], open = new Map();
  for (const e of events) {
    if (e.ph === 'X') out.push([e.ts, e.ts + (e.dur || 0), e]);
    else if (e.ph === 'B') { if (!open.has(e.name)) open.set(e.name, []); open.get(e.name).push(e); }
    else if (e.ph === 'E') { const s = open.get(e.name); const b = s && s.pop(); if (b) out.push([b.ts, e.ts, b]); }
  }
  return out;
}

async function trace(cdp, run) {
  const events = [];
  const onData = d => { for (const e of d.value) events.push(e); };
  cdp.on('Tracing.dataCollected', onData);
  await cdp.send('Tracing.start', { categories: 'devtools.timeline,disabled-by-default-devtools.timeline,disabled-by-default-devtools.timeline.stack', transferMode: 'ReportEvents' });
  await run();
  const done = new Promise(r => cdp.once('Tracing.tracingComplete', r));
  await cdp.send('Tracing.end');
  await done;
  cdp.off('Tracing.dataCollected', onData);
  return events;
}

// layouts lists the script-forced Layouts between two marks, with their
// stack, whether the mention path asked for them, and whether the layout
// scheduler's flush ran them (grouped per animation-frame task).
function layouts(events, from, to) {
  const mark = n => events.find(e => e.name === 'TimeStamp' && e.args && e.args.data && e.args.data.message === n);
  const a = mark(from), b = mark(to);
  assert.ok(a && b, 'the trace holds both marks');
  const threads = new Map();
  for (const e of events) { const k = e.pid + ':' + e.tid; if (!threads.has(k)) threads.set(k, []); threads.get(k).push(e); }
  const found = [];
  let scrollMs = 0;
  for (const evs of threads.values()) {
    const all = spans(evs.sort((x, y) => x.ts - y.ts));
    const js = all.filter(s => JS.has(s[2].name));
    const frames = all.filter(s => s[2].name === 'FireAnimationFrame');
    for (const s of all) {
      if (s[0] < a.ts || s[0] > b.ts) continue;
      const d = s[2].args && s[2].args.data;
      if (s[2].name === 'EventDispatch' && d && d.type === 'scroll') scrollMs += (s[1] - s[0]) / 1000;
      if (s[2].name !== 'Layout') continue;
      const st = (s[2].args && s[2].args.beginData && s[2].args.beginData.stackTrace) || [];
      if (!st.length && !js.some(j => j[0] <= s[0] && j[1] >= s[1])) continue;
      const task = frames.find(f => f[0] <= s[0] && f[1] >= s[1]);
      found.push({
        stack: st.slice(0, 6).map(f => (f.functionName || '(anon)') + '@' + String(f.url || '').split('/').pop().split('?')[0] + ':' + f.lineNumber).join(' < '),
        mention: st.slice(0, 6).some(f => MENTION_FNS.has(f.functionName)),
        scheduled: st.some(f => f.functionName === 'flush') && st.some(f => f.functionName === 'run'),
        task: task ? s[2].tid + '@' + task[0] : null,
      });
    }
  }
  const perFlush = new Map();
  for (const l of found) if (l.scheduled && l.task) perFlush.set(l.task, (perFlush.get(l.task) || 0) + 1);
  const mention = found.filter(l => l.mention);
  return {
    total: found.length,
    mention: mention.length,
    mentionUnscheduled: mention.filter(l => !l.scheduled).length,
    schedulerMaxPerFlush: Math.max(0, ...perFlush.values()),
    scrollDispatchMs: +scrollMs.toFixed(2),
    stacks: mention.map(l => (l.scheduled ? '[flush] ' : '') + l.stack),
  };
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  const report = {};
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'en-US' });
    const tab = await context.newPage();
    const errors = [];
    tab.on('pageerror', e => errors.push(e.message));
    await tab.goto(base + '/s/livesession');
    const host = tab.locator('iframe.sframe.on');
    await host.waitFor({ state: 'visible' });
    const page = await (await host.elementHandle()).contentFrame();
    await page.locator('section.topic[data-topic]').first().waitFor();
    await page.locator('#ctext + .wsc-editor').waitFor();
    const cdp = await context.newCDPSession(tab);

    // Counters wrap the DOM entry points the mention path traverses with;
    // the harness's own geometry reads use the saved originals.
    await page.evaluate(() => {
      const c = window.__hm = { intersectsNode: 0, nextNode: 0, elementRects: 0, rangeRects: 0, computedStyle: 0, querySelectorAll: 0, frameMs: [] };
      const orig = window.__hmOrig = { rangeRects: Range.prototype.getClientRects, rangeBox: Range.prototype.getBoundingClientRect, style: window.getComputedStyle.bind(window), raf: window.requestAnimationFrame.bind(window) };
      const wrap = (proto, name, key) => { const o = proto[name]; proto[name] = function () { c[key]++; return o.apply(this, arguments); }; };
      wrap(Range.prototype, 'intersectsNode', 'intersectsNode');
      wrap(TreeWalker.prototype, 'nextNode', 'nextNode');
      wrap(Element.prototype, 'getClientRects', 'elementRects');
      wrap(Range.prototype, 'getClientRects', 'rangeRects');
      wrap(Element.prototype, 'querySelectorAll', 'querySelectorAll');
      window.getComputedStyle = function () { c.computedStyle++; return orig.style.apply(null, arguments); };
      window.requestAnimationFrame = function (fn) {
        return orig.raf(function (t) { const s = performance.now(); try { fn(t); } finally { c.frameMs.push(performance.now() - s); } });
      };
      window.__hmReset = () => { for (const k of Object.keys(c)) c[k] = Array.isArray(c[k]) ? [] : 0; };
      window.__hmTake = () => {
        const out = {};
        for (const k of Object.keys(c)) if (!Array.isArray(c[k])) out[k] = c[k];
        out.frameMaxMs = +Math.max(0, ...c.frameMs).toFixed(2);
        out.frameSumMs = +c.frameMs.reduce((x, y) => x + y, 0).toFixed(2);
        return out;
      };
      // A frame barrier (rendering-ordered, not wall time) on the original rAF.
      window.__hmFrames = n => new Promise(r => { let k = 0; const step = () => (++k >= n ? r() : orig.raf(step)); orig.raf(step); });
      window.__hmExpect = () => {
        const sel = getSelection();
        if (!sel.rangeCount || sel.isCollapsed) return null;
        const r = sel.getRangeAt(0), rs = orig.rangeRects.call(r), e = rs.length ? rs[rs.length - 1] : orig.rangeBox.call(r);
        const b = document.querySelector('.wbsel-chip');
        return { left: Math.max(4, Math.min(innerWidth - b.offsetWidth - 4, e.right + 4)), top: Math.max(4, Math.min(innerHeight - b.offsetHeight - 4, e.bottom + 6)) };
      };
      // The chip shows at its selection's end (placeMention's clamp).
      window.__hmSettled = () => {
        const b = document.querySelector('.wbsel-chip');
        if (!b || b.hidden || orig.style(b).visibility === 'hidden') return false;
        const x = window.__hmExpect();
        return !!x && Math.abs(parseFloat(b.style.left) - x.left) < 1 && Math.abs(parseFloat(b.style.top) - x.top) < 1;
      };
    });

    // A large board: one selectable topic of many entries first, then bulk
    // topics the selection never touches.
    await page.evaluate(() => {
      const board = document.querySelector('section.topic[data-topic]').parentElement;
      const entry = (i, tag) => '<div class="entry" data-entry="e' + i + '" data-entry-item="' + (i % 900 + 1) + '"><p>' + tag + ' entry ' + i +
        ' opens with <b>bold words</b> and <code>inline code</code> here.</p><p>Second paragraph of ' + tag + ' entry ' + i + ' alpha beta gamma.</p></div>';
      const topic = (key, from, n, tag) => {
        const s = document.createElement('section');
        s.className = 'topic'; s.setAttribute('data-topic', key); s.setAttribute('data-hm-fixture', '');
        let html = '<h3>' + key + ' heading</h3>';
        for (let i = from; i < from + n; i++) html += entry(i, tag);
        s.innerHTML = html;
        return s;
      };
      board.prepend(topic('hm-sync', 1, 200, 'Selected'));
      for (let k = 0; k < 6; k++) board.append(topic('hm-bulk-' + k, 1000 + k * 200, 200, 'Bulk'));
      window.__hmGrow = () => { for (let k = 6; k < 30; k++) board.append(topic('hm-bulk-' + k, 1000 + k * 200, 200, 'Bulk')); };
      window.__hmText = (entryN, para) => document.querySelector('section[data-topic="hm-sync"] [data-entry="e' + entryN + '"] p:nth-of-type(' + para + ')').firstChild;
      document.querySelector('section[data-topic="hm-sync"]').scrollIntoView({ block: 'start' });
    });
    const frameBox = await host.boundingBox();
    const point = (entryN, para, offset) => page.evaluate(([n, p, o]) => {
      const t = window.__hmText(n, p), r = document.createRange();
      r.setStart(t, o); r.setEnd(t, o + 1);
      const b = window.__hmOrig.rangeBox.call(r);
      return { x: b.left + 0.5, y: b.top + b.height / 2 };
    }, [entryN, para, offset]).then(p => ({ x: frameBox.x + p.x, y: frameBox.y + p.y }));
    const counts = () => page.evaluate(() => window.__hmTake());

    async function measure(name, action, frames) {
      await page.evaluate(() => window.__hmReset());
      const events = await trace(cdp, async () => {
        await page.evaluate(() => console.timeStamp('hm-begin'));
        await action();
        await page.evaluate(n => window.__hmFrames(n), frames || 4);
        await page.evaluate(() => console.timeStamp('hm-end'));
      });
      const r = Object.assign(await counts(), layouts(events, 'hm-begin', 'hm-end'));
      report[name] = r;
      console.log(name + ': ' + JSON.stringify(r, null, 1).replace(/\n\s*/g, ' '));
      return r;
    }
    const settled = what => page.waitForFunction(() => window.__hmSettled(), null, { polling: 100 }).then(() => {}, async e => {
      const seen = await page.evaluate(() => { const b = document.querySelector('.wbsel-chip'); return { hidden: b && b.hidden, left: b && b.style.left, top: b && b.style.top, visibility: b && b.style.visibility, expect: window.__hmExpect(), sel: getSelection().toString().slice(0, 80), topic: (() => { const s = document.querySelector('section[data-topic="hm-sync"]'); const r = s.getBoundingClientRect(); return { attrs: Array.from(s.attributes).map(a => a.name + '=' + a.value).join(' '), top: r.top, height: r.height, display: getComputedStyle(s).display, parent: s.parentElement.id + '.' + s.parentElement.className, focus: getSelection().focusNode && getSelection().focusNode.parentNode.outerHTML.slice(0, 80) }; })() }; });
      throw new Error(what + ': chip never settled at the selection end: ' + JSON.stringify(seen) + ' ' + e.message);
    });

    // Typing and caret moves: the composer field and a collapsed board caret.
    await page.locator('#ctext + .wsc-editor').click();
    await measure('typing', async () => {
      await tab.keyboard.type('typing path text');
      for (let i = 0; i < 8; i++) await tab.keyboard.press('ArrowLeft');
      const p = await point(3, 1, 4);
      await tab.mouse.click(p.x, p.y);
      for (let i = 0; i < 8; i++) await page.evaluate(() => getSelection().modify('move', 'forward', 'character'));
    });
    assert.equal(await page.locator('.wbsel-chip').isVisible().catch(() => false), false, 'collapsed carets show no chip');

    // A pointer drag across three entries, backwards: the chip stands at the
    // range's end, which then stays away from the moving pointer.
    const drag = async () => {
      const a = await point(5, 2, 10), b = await point(3, 1, 6);
      await tab.mouse.move(a.x, a.y);
      await tab.mouse.down();
      await tab.mouse.move(b.x, b.y, { steps: 8 });
      await tab.mouse.up();
    };
    await measure('drag', drag);
    await settled('drag');
    const parts = await page.evaluate(() => getSelection().toString());
    assert.ok(parts.includes('entry 4'), 'the drag spans entry 4');

    // Shift-extension of the selection's focus, one keystroke at a time.
    const before = parts.length;
    await measure('shift-extend', async () => { for (let i = 0; i < 12; i++) await tab.keyboard.press('Shift+ArrowLeft'); });
    await settled('shift-extend');
    assert.ok((await page.evaluate(() => getSelection().toString())).length > before, 'shift+arrow extends the selection');
    assert.ok(!(await page.evaluate(() => document.querySelector('.wbsel-chip').contains(getSelection().focusNode))), 'the selection stays on the board');

    // A rapid burst: many selection changes inside one task coalesce.
    await measure('rapid', () => page.evaluate(() => {
      const a = window.__hmText(3, 1);
      for (let i = 0; i < 40; i++) getSelection().setBaseAndExtent(a, 2, window.__hmText(4 + (i % 3), 2), 5 + (i % 7));
      getSelection().setBaseAndExtent(a, 6, window.__hmText(5, 2), 10);
    }));
    await settled('rapid');

    // Scroll follow: the board's scroller moves under the selection.
    await measure('scroll', async () => {
      for (let i = 0; i < 10; i++) {
        await page.evaluate(() => {
          let s = document.querySelector('section[data-topic="hm-sync"]').parentElement;
          while (s && s !== document.body && !(s.scrollHeight > s.clientHeight && /(auto|scroll)/.test(window.__hmOrig.style(s).overflowY))) s = s.parentElement;
          (s && s !== document.body ? s : document.scrollingElement).scrollTop += 24;
        });
        await page.evaluate(() => window.__hmFrames(1));
      }
    });
    await settled('scroll');

    // Resize follow: a window resize event re-runs the follow path. A real
    // viewport resize re-lays out the board's regions, which collapses the
    // selection without a selectionchange on the base dashboard, so the
    // event is dispatched against a stable layout.
    await measure('resize', async () => {
      await page.evaluate(() => { for (let i = 0; i < 4; i++) window.dispatchEvent(new Event('resize')); });
    });
    await settled('resize');

    // Insert: the quote action attaches one ordered part per entry.
    const capsules = () => page.locator('#ctext + .wsc-editor .wsc-mention');
    const had = await capsules().count();
    await page.locator('[data-wbsel-quote]').click();
    await page.waitForFunction(n => document.querySelectorAll('#ctext + .wsc-editor .wsc-mention').length === n + 1, had, { polling: 100 });
    const bundle = await capsules().last().evaluate(el => JSON.parse(el.dataset.wscPayload).selection);
    assert.deepEqual(bundle.mentions.map(m => [m.topic, m.entry]).slice(0, 3), [['hm-sync', 'e3'], ['hm-sync', 'e4'], ['hm-sync', 'e5']], 'entry parts in document order');
    assert.ok(bundle.mentions.every(m => m.text.length > 0), 'every part carries its clipped text');
    assert.ok(bundle.mentions[0].text.startsWith('ed entry 3'), 'the first part starts at the range start: ' + bundle.mentions[0].text);
    assert.ok(bundle.mentions[2].text.endsWith('Second par'), 'the last part ends at the range end: ' + bundle.mentions[2].text);
    // Edit: the capsule reopens its memo; apply stores the memo on the bundle.
    await capsules().last().click();
    const popup = page.locator('.bpc-pop');
    await popup.waitFor({ state: 'visible' });
    await popup.locator('.wsc-editor').first().fill('edited memo');
    await popup.locator('.bpc-apply').click();
    await popup.waitFor({ state: 'hidden' });
    const edited = await capsules().last().evaluate(el => JSON.parse(el.dataset.wscPayload).selection.comment);
    assert.equal(edited, 'edited memo');
    // Remove: a new selection shows the chip; collapsing it hides the chip.
    await drag();
    await settled('reselect');
    await page.evaluate(() => getSelection().removeAllRanges());
    await page.locator('.wbsel-chip').waitFor({ state: 'hidden' });

    // Scale: one programmatic sync costs the same traversal on a fourfold
    // board, and the same drag stays bounded there. (A drag's sync count
    // follows frame timing, so only the single sync compares exactly.)
    const oneSync = () => page.evaluate(() => getSelection().setBaseAndExtent(window.__hmText(3, 1), 6, window.__hmText(5, 2), 10));
    const single = await measure('sync-1x', oneSync);
    await settled('sync-1x');
    await page.evaluate(() => { window.__hmGrow(); getSelection().removeAllRanges(); document.querySelector('section[data-topic="hm-sync"]').scrollIntoView({ block: 'start' }); });
    await page.locator('.wbsel-chip').waitFor({ state: 'hidden' });
    const grown = await measure('sync-4x', oneSync);
    await settled('sync-4x');
    await page.evaluate(() => getSelection().removeAllRanges());
    await page.locator('.wbsel-chip').waitFor({ state: 'hidden' });
    await measure('drag-4x', drag);
    await settled('drag-4x');

    assert.deepEqual(errors, []);
    if (MEASURE) { console.log('MEASURE ' + JSON.stringify(report)); return; }
    assert.equal(report.typing.intersectsNode + report.typing.nextNode, 0, 'typing and caret moves traverse nothing');
    for (const name of ['drag', 'shift-extend', 'rapid', 'scroll', 'resize', 'sync-1x', 'sync-4x', 'drag-4x']) {
      const r = report[name];
      assert.equal(r.mentionUnscheduled, 0, name + ': no unscheduled forced layout on the mention path\n  ' + r.stacks.join('\n  '));
      assert.ok(r.schedulerMaxPerFlush <= 1, name + ': at most one forced layout per scheduler flush, got ' + r.schedulerMaxPerFlush);
      assert.ok(r.intersectsNode <= MAX_INTERSECTS && r.nextNode <= MAX_NEXT_NODE, name + ': bounded traversal ' + JSON.stringify(r));
    }
    assert.ok(report.scroll.intersectsNode > 0 && report.resize.intersectsNode > 0, 'scroll and resize re-ran the follow sync');
    assert.ok(single.intersectsNode > 0, 'the single sync traverses its selection');
    // Small slack absorbs unrelated page walkers; a board sweep would grow
    // about fourfold here.
    const near = (a, b) => a <= b * 1.25 + 8;
    assert.ok(near(grown.intersectsNode, single.intersectsNode) && near(grown.nextNode, single.nextNode),
      'traversal does not scale with the board: 1x ' + JSON.stringify(single) + ' 4x ' + JSON.stringify(grown));
    console.log('PASS host mention sync');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
