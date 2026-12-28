// Static large-board harness: real CSS, capsule editor and inline composer note.
// WS_NOTE_BASELINE optionally reads pre-fix dashboard-composer.js/dashboard-rail.css.
// WS_NOTE_TRACE_DIR optionally retains the invalidation trace; otherwise memory only.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { readAssetSource } = require('./asset-source.cjs');
const assets = path.join(__dirname, '../assets');
const baseline = process.env.WS_NOTE_BASELINE;
const source = baseline ? fs.readFileSync(path.join(baseline, 'dashboard-composer.js'), 'utf8') : readAssetSource('wsdashboard', 'dashboard.js');
const composer = source.slice(source.indexOf('  // --- composer:'));
function func(name) {
  const match = composer.match(new RegExp('\\n  function ' + name + '\\([^\\n]*\\{[^\\n]*\\}\\n|\\n  function ' + name + '\\([\\s\\S]*?\\n  \\}\\n'));
  assert(match, 'missing production function ' + name);
  return match[0];
}
(async () => {
  const browser = await chromium.launch({ headless: true, ...(process.env.WS_CHROMIUM_EXECUTABLE ? { executablePath: process.env.WS_CHROMIUM_EXECUTABLE } : {}) });
  try {
    const page = await browser.newPage({ viewport: { width: 1920, height: 1080 } });
    const pageErrors = [];
    page.on('pageerror', (e) => pageErrors.push(e.message));
    await page.route('**/*', route => route.abort());
    let css = readAssetSource('wswhiteboard', 'page.css') + readAssetSource('wsdashboard', 'dashboard.css');
    if (baseline) css = css.replace(['dashboard-rail.css', 'dashboard-rail-tree.css', 'dashboard-rail-overlays.css', 'dashboard-rail-popovers.css', 'dashboard-rail-leads.css', 'dashboard-rail-leads-compact.css', 'dashboard-gallery.css', 'dashboard-gallery-dock.css'].map(f => fs.readFileSync(path.join(assets, f), 'utf8')).join(''), fs.readFileSync(path.join(baseline, 'dashboard-rail.css'), 'utf8'));
    // Fixed fixture geometry only; selectors/containment remain production-owned.
    css += ' #bcol{display:block!important;height:900px;overflow:auto} #grid{height:1000px!important}';
    const history = '<div class="msg user"><div class="bub">History <span>text</span></div></div>'.repeat(1500);
    const board = Array.from({ length: 100 }, (_, i) => '<section class="topic" data-topic="t' + i + '"><header class="tophead">Topic ' + i + '</header>' + '<div class="md"><p>Board text <b>bold</b><span> line</span></p></div>'.repeat(25) + (i === 0 ? '<button id="topic-note" class="tnote-toggle">Note</button><div class="card" data-id="1"><button id="item-note" class="note-toggle">Note</button></div>' : '') + '</section>').join('');
    await page.setContent('<!doctype html><html><head><style>' + css + '</style></head><body class="dash" data-dashboard-layout="split"><div class="dbody"><div id="grid" class="dgrid live" data-layout="split"><div class="convo">' + history + '</div><div id="bcol" class="bcol"><div id="r-board" class="r-board">' + board + '</div></div><div id="composer" class="composer"><div id="cchips" class="cchips"></div><textarea id="ctext"></textarea></div></div></div><div class="bpzone"></div></body></html>');
    await page.evaluate(() => { window.wsT = k => k; });
    await page.addScriptTag({ content: readAssetSource('wsdashboard', 'capsules.js') });
    await page.addScriptTag({ content: readAssetSource('wswhiteboard', 'board-popup-composer.js') });
    await page.addScriptTag({ content: `
      var doc=document,cimgs=null;
      function $(id){return doc.getElementById(id);}
      function q(s,el){return Array.from((el||doc).querySelectorAll(s));}
      function region(n){return $('r-'+n);}
      function boardQ(s){return q(s,region('board'));}
      function setCheckNo(){}
      var hideComposer=false, rid=''; function onSessionBoot(){}
      ` + composer.slice(0, composer.indexOf('  function renderSelectionChips()')) + func('topicNoteEntries') + func('topicNotes') + `
      function renderSelectionChips(){}
      const popup=BoardPopupComposer.shared({attachEditor:ta=>{
        WsCapsules.attach(ta);
        return {getValue:()=>ta.value,focus:()=>ta.focus()};
      }});
      function openNote(key,anchor){
        popup.open({key,anchorEl:anchor,onInput:state=>{
          WsBoardNotes.set(key,{text:state.text}); syncChips();
        },onClose:state=>{WsBoardNotes.set(key,{text:state.text}); syncChips();}});
      }
      document.getElementById('topic-note').onclick=e=>openNote('topic:t0',e.target);
      document.getElementById('item-note').onclick=e=>openNote('item:1',e.target);

    ` });
    assert.deepEqual(pageErrors, []);
    await page.evaluate(() => document.getElementById('topic-note').click());
    await page.keyboard.type('warmup');
    await page.waitForTimeout(100);
    assert(await page.evaluate(() => {
      const note = document.querySelector('#ctext').wsc.ordered().find(r => r.kind === 'topic-note' && r.key === 't0');
      return note?.payload.note === 'warmup';
    }), 'warmup note appears in inline composer');
    await page.evaluate(() => {
      window.__topicChip = document.querySelector('#ctext + .wsc-editor [data-wsc-kind="topic-note"][data-wsc-key="t0"]');
      window.__ctextTopicInputs = 0;
      document.querySelector('#ctext').addEventListener('input', () => { window.__ctextTopicInputs++; });
    });
    const cdp = await page.context().newCDPSession(page), events = [];
    cdp.on('Tracing.dataCollected', e => events.push(...e.value));
    await cdp.send('Tracing.start', { categories: 'toplevel,devtools.timeline,blink,disabled-by-default-devtools.timeline.invalidationTracking', transferMode: 'ReportEvents' });
    for (let i = 0; i < 50; i++) {
      await page.keyboard.type('x');
      await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    }
    const done = new Promise(resolve => cdp.once('Tracing.tracingComplete', resolve));
    await cdp.send('Tracing.end'); await done;
    if (process.env.WS_NOTE_TRACE_DIR) fs.writeFileSync(path.join(process.env.WS_NOTE_TRACE_DIR, baseline ? 'before.json' : 'after.json'), JSON.stringify({ traceEvents: events }));
    const style = events.filter(e => e.name === 'UpdateLayoutTree' && e.ph === 'X');
    const layout = events.filter(e => e.name === 'Layout' && e.ph === 'X');
    const tasks = events.filter(e => e.name === 'ThreadControllerImpl::RunTask' && e.ph === 'X' && e.tid === style[0].tid);
    const ms = list => list.reduce((total, e) => total + e.dur / 1000, 0);
    const counts = style.map(e => e.args.elementCount ?? e.args.data?.elementCount ?? 0);
    console.log(JSON.stringify({ mode: baseline ? 'before' : 'after', elements: await page.locator('*').count(), keys: 50,
      styleElements: [...new Set(counts)], styleTotalMs: ms(style), stylePerKeyMs: ms(style) / 50,
      layoutTotalMs: ms(layout), layoutPerKeyMs: ms(layout) / 50,
      mainTaskTotalMs: ms(tasks), mainTaskPerKeyMs: ms(tasks) / 50,
      mainTaskMaxMs: Math.max(...tasks.map(e => e.dur / 1000)) }, null, 2));
    assert.equal(await page.evaluate(() => BoardPopupComposer.shared().getTextarea().value), 'warmup' + 'x'.repeat(50));
    if (!baseline) {
      assert(style.length > 0, 'trace contains measured style work');
      assert(Math.max(...counts) < 100, 'typing never restyles the whole document');
      assert(await page.evaluate(() => {
        const rows = document.querySelector('#ctext').wsc.ordered().filter(r => r.kind === 'topic-note' && r.key === 't0');
        const chip = document.querySelector('#ctext + .wsc-editor [data-wsc-kind="topic-note"][data-wsc-key="t0"]');
        return rows.length === 1 && rows[0].payload.note === BoardPopupComposer.shared().getTextarea().value &&
          document.querySelectorAll('#ctext + .wsc-editor [data-wsc-kind="topic-note"][data-wsc-key="t0"]').length === 1 &&
          chip === window.__topicChip && window.__ctextTopicInputs === 0;
      }), 'inline topic note tracks all 50 inputs without recreating capsule DOM or firing #ctext input');
    }
    // The compact capsule label shows the first 40 characters. Start the
    // native IME probe with a short note so the composed text is visible.
    await page.keyboard.press('ControlOrMeta+a');
    await page.keyboard.type('warmup');
    // Native Korean IME composition follows the same board-input path.
    for (const text of ['ㅎ', '하', '한', '한ㄱ', '한그', '한글']) {
      await cdp.send('Input.imeSetComposition', { text, selectionStart: text.length, selectionEnd: text.length });
    }
    await cdp.send('Input.insertText', { text: '한글' });
    const state = await page.evaluate(() => {
      const field = BoardPopupComposer.shared().getTextarea();
      const rows = document.querySelector('#ctext').wsc.ordered().filter(r => r.kind === 'topic-note' && r.key === 't0');
      return { value: field.value, inlineNotes: rows, label: document.querySelector('#ctext + .wsc-editor [data-wsc-kind="topic-note"][data-wsc-key="t0"]')?.textContent, capsules: field.wsc.snapshot() };
    });
    assert(state.value.endsWith('한글'));
    assert.equal(state.inlineNotes.length, 1);
    assert.equal(state.inlineNotes[0].payload.note, state.value.trim());
    assert.equal(state.label, '[t0] ' + state.value.trim().slice(0, 40), 'inline topic note label stays capped at 40 chars');
    assert.deepEqual(state.capsules, []);
    // Short Korean IME composition also updates the displayed capsule label in place.
    await page.evaluate(() => {
      const field = BoardPopupComposer.shared().getTextarea();
      field.value = '짧은 ';
      field.focus();
      field.setSelectionRange(field.value.length, field.value.length);
    });
    for (const text of ['ㅎ', '하', '한', '한ㄱ', '한그', '한글']) {
      await cdp.send('Input.imeSetComposition', { text, selectionStart: text.length, selectionEnd: text.length });
    }
    await cdp.send('Input.insertText', { text: '한글' });
    const shortLabel = await page.evaluate(() => document.querySelector('#ctext + .wsc-editor [data-wsc-kind="topic-note"][data-wsc-key="t0"]')?.textContent);
    assert(shortLabel && shortLabel.includes('한글'), 'inline topic note displays composed text within the 40-char label');

    // Board item popup typing must preserve #ctext .wsc-capsule DOM node identity across keystrokes.
    await page.evaluate(() => document.getElementById('item-note').click());
    await page.keyboard.type('init');
    await page.evaluate(() => {
      window.__cardChip = document.querySelector('#ctext + .wsc-editor [data-wsc-kind="answer"][data-wsc-key="1"]');
      window.__ctextCardInputs = 0;
      document.querySelector('#ctext').addEventListener('input', () => { window.__ctextCardInputs++; });
    });
    assert(await page.evaluate(() => {
      const row = document.querySelector('#ctext').wsc.ordered().find(r => r.kind === 'answer' && r.key === '1');
      return !!window.__cardChip && row?.payload?.answer?.note === 'init';
    }), 'initial card note creates answer capsule in #ctext');
    for (const ch of 'abcdefghijklmnopqrst') {
      await page.keyboard.type(ch);
      if (!baseline) {
        const preserved = await page.evaluate(() => {
          const chip = document.querySelector('#ctext + .wsc-editor [data-wsc-kind="answer"][data-wsc-key="1"]');
          return chip === window.__cardChip;
        });
        assert(preserved, 'card note keystroke must not tear down or recreate #ctext .wsc-capsule DOM node');
      }
    }
    const cardState = await page.evaluate(() => {
      const field = BoardPopupComposer.shared().getTextarea();
      const rows = document.querySelector('#ctext').wsc.ordered().filter(r => r.kind === 'answer' && r.key === '1');
      const chip = document.querySelector('#ctext + .wsc-editor [data-wsc-kind="answer"][data-wsc-key="1"]');
      return {
        value: field.value,
        rows,
        sameNode: chip === window.__cardChip,
        domPayloadNote: chip ? JSON.parse(chip.getAttribute('data-wsc-payload'))?.answer?.note : null,
        ctextInputs: window.__ctextCardInputs
      };
    });
    assert.equal(cardState.value, 'initabcdefghijklmnopqrst');
    assert.equal(cardState.rows.length, 1);
    assert.equal(cardState.rows[0].payload.answer.note, 'initabcdefghijklmnopqrst');
    if (!baseline) {
      assert.equal(cardState.sameNode, true, 'card note typing keeps exact #ctext .wsc-capsule node');
      assert.equal(cardState.domPayloadNote, 'initabcdefghijklmnopqrst', 'DOM data-wsc-payload stays synced');
      assert.equal(cardState.ctextInputs, 0, 'card note typing dispatches zero synthetic input events on #ctext');
    }
    console.log('note typing: native input, backing value, inline composer note, card note identity and Korean IME passed');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
