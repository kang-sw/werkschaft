const assert = require('node:assert/strict');

// Saved-caret contract for external composer insertions (ticket
// 261224-bug-composer-unfocused-caret-insertion-order, decision (7276)).
// Each helper mirrors one production call site's insertCapsule options;
// blur() stands in for the click on a board, toolbar or popover control.
exports.caretOrder = function ({ make }) {
  const blur = f => f.wsc.editor.blur();
  const ins = {
    // dashboard-composer.js putChip
    answer: (f, id) => f.wsc.insertCapsule('answer', { anchor: '[answer:' + id + ']', label: id }, { key: id, preserveCaret: true }),
    // dashboard-composer.js syncInlineTopics
    note: (f, id) => f.wsc.insertCapsule('topic-note', { anchor: '[note:' + id + ']', label: id, note: 'n' }, { key: 'note-' + id, preserveCaret: true }),
    // dashboard-composer-references.js addPanelMention / addTicketMention
    mention: (f, id) => f.wsc.insertCapsule('mention', { anchor: '[mention:' + id + ']', label: id }),
    // dashboard-composer-references.js inline picks
    pick: (f, id) => f.wsc.insertCapsule('pick', { anchor: '[pick:' + id + ']', label: id }),
    // dashboard-composer-selections-frames.js addPreviewRegionCapture
    capture: (f, id) => f.wsc.insertCapsule('capture', { anchor: '[capture:/' + id + ']', capture: { card: 'frame', path: '/' + id } }),
    // dashboard-composer-selections.js putSelectionCapsule (popover keeps focus)
    quote: (f, id) => f.wsc.insertCapsule('mention', { anchor: '[mention:' + id + ']', label: id }, { key: id, preserveCaret: true }),
    // dashboard-composer-textrefs.js insertAttachmentMarker -> editField
    marker: (f, id) => {
      const v = f.value, a = f.selectionStart, b = f.selectionEnd;
      let s = '[' + id + ']';
      if (a > 0 && !/\s/.test(v.charAt(a - 1))) s = ' ' + s;
      if (b >= v.length || !/\s/.test(v.charAt(b))) s += ' ';
      f.focus(); f.setSelectionRange(a, b); f.setRangeText(s, a, b, 'end');
    }
  };
  const order = ['answer', 'answer', 'note', 'mention', 'pick', 'capture', 'quote', 'marker'];
  const run = f => order.forEach((kind, i) => { blur(f); ins[kind](f, kind + i); });
  const tokens = order.map((kind, i) => kind === 'note' ? '[note:' + kind + i + ']'
    : kind === 'capture' ? '[capture:/' + kind + i + ']'
    : kind === 'quote' ? '[mention:' + kind + i + ']'
    : kind === 'marker' ? '[' + kind + i + ']' : '[' + kind + ':' + kind + i + ']');

  // 1. Focus -> blur -> cleared composer: strict click order, caret at the end.
  {
    const f = make('');
    f.focus(); f.setSelectionRange(0, 0); blur(f);
    f.value = 'draft that gets sent'; f.value = '';
    run(f); blur(f);
    assert.equal(f.value, tokens.join(' ') + ' ', 'cleared composer accumulates inserts in click order');
    assert.deepEqual([f.selectionStart, f.selectionEnd], [f.value.length, f.value.length], 'saved caret ends after the last insert');
  }
  // 2. A mid-sentence caret survives the blur; each insert lands after the previous one.
  {
    const f = make('prefix suffix');
    f.focus(); f.setSelectionRange(6, 6); blur(f);
    run(f); blur(f);
    assert.equal(f.value, 'prefix ' + tokens.join(' ') + ' suffix', 'inserts land in order at the saved caret');
    const end = f.value.indexOf(' suffix');
    assert.deepEqual([f.selectionStart, f.selectionEnd], [end, end], 'saved caret sits right after the last insert');
  }
  // 3. Send/clear forgets the pre-send caret, even a caret at 0 that the old end-append guarded.
  for (const caret of [0, 5]) {
    const f = make('hello world');
    f.focus(); f.setSelectionRange(caret, caret); blur(f);
    f.value = '';
    ins.answer(f, 'a'); ins.note(f, 'b'); ins.answer(f, 'c');
    assert.equal(f.value, '[answer:a] [note:b] [answer:c] ', 'caret ' + caret + ': no stale pre-send offset');
    f.value = 'next draft';
    assert.deepEqual([f.selectionStart, f.selectionEnd], [10, 10], 'without a remembered caret the saved caret tracks the end');
  }
  // 4. Unfocused preserveCaret inserts never pin the saved caret behind them.
  {
    const f = make('');
    f.focus(); f.setSelectionRange(0, 0); blur(f);
    ins.answer(f, '1'); ins.answer(f, '2'); ins.capture(f, 'shot'); blur(f);
    assert.equal(f.value, '[answer:1] [answer:2] [capture:/shot] ', 'a caret at 0 advances instead of freezing');
  }
  // 5. An explicit-offset rehydration (upsert miss) is not at the caret: it keeps
  // a remembered caret, focused or blurred, and without one the caret tracks the end.
  {
    const f = make('abc def');
    f.focus(); f.setSelectionRange(3, 3);
    f.wsc.upsert('answer', 'u1', { anchor: '[answer:u1]', label: 'u1' });
    assert.equal(f.value, 'abc def [answer:u1] ');
    assert.deepEqual([f.selectionStart, f.selectionEnd], [3, 3], 'live caret not yanked to the appended capsule');
    blur(f); f.wsc.upsert('answer', 'u2', { anchor: '[answer:u2]', label: 'u2' });
    assert.deepEqual([f.selectionStart, f.selectionEnd], [3, 3], 'blurred: remembered caret kept');
    const g = make('');
    g.wsc.upsert('answer', 'u3', { anchor: '[answer:u3]', label: 'u3' });
    ins.answer(g, 'u4');
    assert.equal(g.value, '[answer:u3] [answer:u4] ', 'no remembered caret: the end');
  }
  // 6. restoreHeld (dashboard-composer-restore.js) on a blurred composer: returned
  // answers and bundles append at the end via an explicit offset, then caret-anchored
  // rehydration (topic notes, mentions, picks) still lands at the user's caret.
  {
    const f = make('head tail');
    f.focus(); f.setSelectionRange(4, 4); blur(f);
    const end = () => ({ at: f.value.length });
    f.wsc.insertCapsule('answer', { anchor: '[answer:r1]', label: 'r1' }, { key: 'r1', preserveCaret: true, ...end() });
    f.wsc.insertCapsule('answer', { anchor: '[answer:r2]', label: 'r2' }, { key: 'r2', preserveCaret: true, ...end() });
    ins.note(f, 'n'); blur(f); ins.pick(f, 'p');
    assert.equal(f.value, 'head [note:n] [pick:p] tail [answer:r1] [answer:r2] ', 'end block plus caret-anchored rehydration');
  }
};
