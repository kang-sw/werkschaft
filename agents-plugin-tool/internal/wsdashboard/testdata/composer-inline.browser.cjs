const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { readAssetSource } = require('./asset-source.cjs');
const assets = path.join(__dirname, '../assets');
const source = readAssetSource('wsdashboard', 'dashboard.js');
function fn(name) {
  const m = source.match(new RegExp('\\n  function ' + name + '\\([^]*?\\n  \\}\\n'));
  assert.ok(m, name); return m[0];
}
const listener = source.slice(source.indexOf('  if (ctext) ctext.addEventListener("wsc:change"'), source.indexOf('  function chipList()', source.indexOf('  if (ctext) ctext.addEventListener("wsc:change"')));
assert(listener.includes('e.detail.removed'));

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const page = await browser.newPage();
    const pageErrors = [];
    page.on('pageerror', error => pageErrors.push(error.message));
    await page.setContent('<div class="composer"><textarea id="ctext"></textarea><button id="other">other</button><div id="board"><section class="topic" data-topic="topic-a"><div class="card policy" data-id="51"><button class="opt" data-opt="a" aria-pressed="false">a</button><button class="opt" data-opt="b" aria-pressed="false">b</button></div></section></div><div class="reply"><textarea id="reply-text"></textarea><span id="reply-hint"></span></div></div>');
    await page.addScriptTag({ content: readAssetSource('wsdashboard', 'capsules.js') });
    await page.addScriptTag({ content: readAssetSource('wswhiteboard', 'board-popup-composer.js') });
    const setup = `
      var doc = document, ctext = document.getElementById('ctext'), chips = {}, chipOrder = [], bselections = [], syncingInline = false, restoringInlineBack = false;
      var q = (s, root) => Array.from(root.querySelectorAll(s));
      var boardItem = id => document.querySelector('.card[data-id="' + id + '"]');
      var boardQ = s => Array.from(document.querySelectorAll('#board ' + s));
      var region = () => document.getElementById('board');
      var queueDraft = () => {}, renderChips = () => {}, setCheckNo = () => {}, dropSelection = () => {};
      var inlineEditor = () => ctext.wsc;
      var inlineRows = kind => ctext.wsc.ordered().filter(r => r.kind === kind);
      var windowComposer = window.WsComposer || {};
      WsCapsules.attach(ctext);
      ${fn('hasBoardTopicSection')}
      ${fn('parseTypedNoteKey')}
      ${fn('boardNoteMeta')}
      ${fn('boardNoteKey')}
      ${fn('topicNote')}
      ${fn('topicNoteEntries')}
      ${fn('topicNotes')}
      ${fn('syncBoardNote')}
      ${fn('wbTopicTarget')}
      ${source.match(/  var chipNavigation = new WeakMap\(\);/)[0]}
      ${fn('answerNav')}
      ${fn('answerCapsule')}
      ${fn('topicNoteCapsuleKey')}
      ${fn('capsuleNoteRef')}
      ${fn('topicNoteCapsule')}
      ${fn('syncInlineTopics')}
      ${fn('clearTopicNote')}
      ${fn('putChip')}
      ${fn('dropChip')}
      ${fn('setItem')}
      ${listener}
      ${fn('addPanelMention')}
      ${fn('addTicketMention')}
    `;
    await page.addScriptTag({ content: setup });
    await page.addScriptTag({ content: readAssetSource('wswhiteboard', 'answers.js') });
    await page.addScriptTag({ content: '(function(){' + readAssetSource('wswhiteboard', 'form.js') + '})();' });
    await page.evaluate(() => {
      window.noteChanges = [];
      document.addEventListener('wb:note-change', event => noteChanges.push({
        detail: event.detail, tag: event.target.tagName
      }));
    });
    await page.evaluate(() => {
      ctext.value = 'before after'; ctext.focus(); ctext.setSelectionRange(7, 7);
      putChip({ id: '51', answer: 'a', note: '' });
    });
    let state = await page.evaluate(() => ({ text: ctext.value, ranges: ctext.wsc.ordered(), caret: [ctext.selectionStart, ctext.selectionEnd], boardA: document.querySelector('[data-opt="a"]').getAttribute('aria-pressed') }));
    assert.equal(state.text, 'before (51)=a after', 'focused composer inserts at the caret');
    assert.deepEqual(state.caret, [state.ranges[0].end + 1, state.ranges[0].end + 1], 'focused click advances the live caret past the answer and its space');
    assert.equal(state.ranges[0].kind, 'answer');
    await page.evaluate(() => {
      ctext.focus(); ctext.setSelectionRange(0, 0);
      document.getElementById('other').focus();
      putChip({ id: '52', answer: 'a', note: '' });
      putChip({ id: '53', answer: 'b', note: '' });
    });
    state = await page.evaluate(() => ({ text: ctext.value, rows: ctext.wsc.ordered() }));
    assert.equal(state.text.trim(), '(52)=a (53)=b before (51)=a after', 'unfocused answer clicks land in click order at the saved caret, advancing it');
    assert.deepEqual(state.rows.filter(r => r.kind === 'answer').map(r => r.key), ['52', '53', '51']);
    await page.evaluate(() => {
      putChip({ id: '52', answer: 'b', note: '' });
    });
    state = await page.evaluate(() => ({ text: ctext.value, rows: ctext.wsc.ordered() }));
    assert.equal(state.text.trim(), '(52)=b (53)=b before (51)=a after', 'same-key update replaces the capsule in place');
    assert.deepEqual(state.rows.filter(r => r.kind === 'answer').map(r => r.key), ['52', '53', '51'], 'same-key update keeps order without duplicating');
    await page.evaluate(() => {
      ctext.wsc.remove('answer', '52');
      ctext.wsc.remove('answer', '53');
      putChip({ id: '51', answer: 'b', note: '' });
      addPanelMention({ topic: 'topic-a', panel: 'p3', recap: 'Recap' });
      addTicketMention({ stem: '261120-feat-example', title: 'Example', status: 'ready', path: 'ready/261120-feat-example.md' });
    });
    state = await page.evaluate(() => ({ text: ctext.value, rows: ctext.wsc.ordered(), badges: Array.from(ctext.wsc.editor.querySelectorAll('.wsc-capsule'), n => n.textContent) }));
    assert.equal(state.rows.filter(r => r.kind === 'answer').length, 1, 'board answer updates in place');
    assert(state.text.includes('(51)=b'));
    assert(state.rows.some(r => r.kind === 'mention' && r.payload.panel === 'p3'));
    assert(state.rows.some(r => r.kind === 'ticket' && r.payload.stem === '261120-feat-example'));

    const clip = await page.evaluate(() => {
      const mention = ctext.wsc.ordered().find(r => r.kind === 'mention');
      ctext.focus(); ctext.setSelectionRange(mention.start, mention.end);
      const data = new DataTransfer();
      ctext.wsc.editor.dispatchEvent(new ClipboardEvent('cut', { clipboardData: data, bubbles: true, cancelable: true }));
      const plain = data.getData('text/plain'), structured = data.getData('application/x-wsc-capsules+json');
      ctext.wsc.editor.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
      return { plain, structured, rows: ctext.wsc.ordered() };
    });
    assert(clip.plain.includes('p3 · Recap'));
    assert(clip.structured.includes('"panel":"p3"'));
    assert(clip.rows.some(r => r.kind === 'mention' && r.payload.panel === 'p3'), 'cut/paste restores metadata');

    await page.evaluate(() => { const answer = ctext.wsc.ordered().find(r => r.kind === 'answer'); ctext.focus(); ctext.setSelectionRange(answer.end, answer.end); });
    await page.keyboard.press('Backspace');
    state = await page.evaluate(() => ({ rows: ctext.wsc.ordered(), boardA: document.querySelector('[data-opt="a"]').getAttribute('aria-pressed'), boardB: document.querySelector('[data-opt="b"]').getAttribute('aria-pressed') }));
    assert.equal(state.rows.filter(r => r.kind === 'answer').length, 0);
    assert.equal(state.boardA, 'false'); assert.equal(state.boardB, 'false');
    await page.evaluate(() => {
      const at = ctext.value.indexOf('after');
      ctext.focus(); ctext.setSelectionRange(at, at);
      document.getElementById('other').focus();
      WsBoardNotes.set('topic:topic-a', {note:'note text'}); syncBoardNote(null, {topic:'topic-a'}); syncInlineTopics();
    });
    state = await page.evaluate(() => ({ text: ctext.value, note: ctext.wsc.ordered().find(r => r.kind === 'topic-note'), focus: document.activeElement.id }));
    assert(state.text.includes('[note:topic-a] after'));
    assert.equal(state.note.payload.note, 'note text');
    assert.equal(state.focus, 'other', 'board note editing does not steal focus');
    assert.equal(await page.locator('#reply-text').inputValue(), '<wb:answers>\n[topic-a]^note text\n</wb:answers>', 'actual form listener rebuilds stored topic notes');
    assert.deepEqual(await page.evaluate(() => noteChanges.at(-1)), {
      detail: {key:'topic:topic-a',topic:'topic-a',itemId:'',reason:'change'},tag:'SECTION'
    });
    await page.evaluate(() => { ctext.focus(); ctext.setSelectionRange(stateNote().end, stateNote().end); function stateNote() { return ctext.wsc.ordered().find(r => r.kind === 'topic-note'); } });
    await page.keyboard.press('Backspace');
    assert.equal(await page.evaluate(() => topicNote('topic-a')), null, 'atomic deletion clears the board topic note');
    assert.equal(await page.locator('#reply-text').inputValue(), '', 'actual form listener clears the serialized reply');
    assert.deepEqual(await page.evaluate(() => noteChanges.at(-1)), {
      detail: {key:'topic:topic-a',topic:'topic-a',itemId:'',reason:'clear'},tag:'SECTION'
    });
    await page.evaluate(() => setItem('51', {id:'51',answer:'',note:'card note'}));
    assert.equal(await page.locator('#reply-text').inputValue(), '<wb:answers>\n51=^card note\n</wb:answers>');
    assert.deepEqual(await page.evaluate(() => noteChanges.at(-1)), {
      detail: {key:'item:51',topic:'topic-a',itemId:'51',reason:'change'},tag:'DIV'
    });
    await page.evaluate(() => setItem('51', null));
    await page.evaluate(() => { const ticket = ctext.wsc.ordered().find(r => r.kind === 'ticket'); ctext.focus(); ctext.setSelectionRange(ticket.start, ticket.start); });
    await page.keyboard.press('Delete');
    assert.equal(await page.evaluate(() => ctext.wsc.ordered().some(r => r.kind === 'ticket')), false, 'forward Delete removes a ticket atomically');
    await page.evaluate(() => {
      const board = document.getElementById('board');
      ['review#p1', 'review'].forEach(t => {
        const sec = document.createElement('section');
        sec.className = 'topic';
        sec.setAttribute('data-topic', t);
        board.appendChild(sec);
      });
      WsBoardNotes.set('topic:review#p1', { note: 'stemless inline' });
      WsBoardNotes.set('panel:review:p1', { note: 'panel inline' });
      syncBoardNote(null, { key: 'topic:review#p1', topic: 'review#p1' });
      syncBoardNote(null, { key: 'panel:review:p1', topic: 'review' });
      syncInlineTopics();
    });
    state = await page.evaluate(() => ({
      rows: ctext.wsc.ordered().filter(r => r.kind === 'topic-note').map(r => [r.key, r.payload.noteKey, r.payload.boardTopic, r.payload.note]).sort((a, b) => a[0].localeCompare(b[0])),
      reply: document.getElementById('reply-text').value
    }));
    assert.deepEqual(state.rows, [
      ['panel:review:p1', 'panel:review:p1', 'review', 'panel inline'],
      ['review#p1', 'topic:review#p1', 'review#p1', 'stemless inline']
    ], 'Chromium inline editor keeps topic:review#p1 and panel:review:p1 capsules distinct');
    assert.equal(state.reply, '<wb:answers>\n[review#p1]^stemless inline\\npanel inline\n</wb:answers>', 'Chromium wbAnswers merges colliding wire topics without data loss');
    await page.evaluate(() => {
      const cap = ctext.wsc.ordered().find(r => r.kind === 'topic-note' && r.key === 'review#p1');
      ctext.focus(); ctext.setSelectionRange(cap.end, cap.end);
    });
    await page.keyboard.press('Backspace');
    assert.deepEqual(await page.evaluate(() => ({
      entries: topicNoteEntries().map(e => [e.key, e.value]),
      rows: ctext.wsc.ordered().filter(r => r.kind === 'topic-note').map(r => r.key)
    })), {
      entries: [['panel:review:p1', 'panel inline']],
      rows: ['panel:review:p1']
    }, 'Chromium atomic Backspace deletes only topic:review#p1 and keeps panel:review:p1');
    await page.evaluate(() => {
      ctext.focus(); ctext.setSelectionRange(3, 3);
      document.getElementById('other').focus();
      ctext.value = ''; ctext.value = 'next draft ';
      putChip({ id: '61', answer: 'a', note: '' });
      putChip({ id: '62', answer: 'b', note: '' });
      addPanelMention({ topic: 'topic-a', panel: 'p9', recap: 'Later' });
    });
    state = await page.evaluate(() => ({ text: ctext.value, rows: ctext.wsc.ordered().map(r => [r.kind, r.kind === 'mention' ? r.payload.panel : r.key]), caret: [ctext.selectionStart, ctext.selectionEnd] }));
    assert.deepEqual(state.rows, [['answer', '61'], ['answer', '62'], ['mention', 'p9']], 'a sent/cleared composer drops the pre-send caret and appends in click order');
    assert.equal(state.text.indexOf('next draft (61)=a (62)=b '), 0, 'no stale pre-send caret splits the new draft');
    assert.deepEqual(state.caret, [state.text.length, state.text.length], 'saved caret follows the last insert');
    assert.deepEqual(pageErrors, [], 'real board note listeners never throw');
    console.log('composer inline browser: saved caret, board answer/note update and deletion, panel/ticket, cut/paste metadata passed');
  } finally { await browser.close(); }
})().catch(err => { console.error(err); process.exitCode = 1; });
