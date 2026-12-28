const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const dashboardJS = readAssetSource('wsdashboard', 'dashboard.js');
const dashboardCSS = readAssetSource('wsdashboard', 'dashboard.css');

function slice(src, from, to) {
  const a = src.indexOf(from);
  const b = src.indexOf(to, a);
  assert(a >= 0 && b > a, 'production anchor exists: ' + from + ' .. ' + to);
  return src.slice(a, b);
}

const indentBlock = slice(dashboardJS, '  function indentLines(out) {', '    // The form script\'s own listeners');
const highlightBlock = slice(dashboardJS, '  var mdComposing = false, mdEditor = null;', '// Composer board selection mentions.');
const inlineSendBlock = slice(dashboardJS, '  function inlineSend() {', '  // --- outbox');

// The send guard runs whole, so a plain draft is cleared by production code.
const sendGuardBlock = ['inlineRows', 'hasWindowCapture', 'composerWindowSendError'].map(name => {
  const source = dashboardJS.match(new RegExp('\\n  function ' + name + '\\((?:[^\\n]*\\}\\n|[\\s\\S]*?\\n  \\}\\n)'));
  assert(source, 'production function exists: ' + name);
  return source[0];
}).join('');

function makeField() {
  const listeners = Object.create(null);
  return {
    value: '',
    selectionStart: 0,
    selectionEnd: 0,
    wsc: null,
    setSelectionRange(a, b) { this.selectionStart = a; this.selectionEnd = b; },
    addEventListener(type, fn) { (listeners[type] = listeners[type] || []).push(fn); },
    dispatch(type, ev) {
      const e = Object.assign({
        type,
        defaultPrevented: false,
        preventDefault() { this.defaultPrevented = true; },
      }, ev || {});
      (listeners[type] || []).forEach(fn => fn(e));
      return e;
    },
    focus() {},
  };
}

function createKeyboardHarness({ inputMode = 'mod', bang = false } = {}) {
  const ctext = makeField();
  let bangActive = bang;
  let sent = [];
  let warned = [];
  const ctx = {
    doc: { addEventListener() {} },
    $: () => null,
    ctext,
    inputMode,
    effectiveInputMode: () => inputMode,
    cmdSel: null,
    mention: null,
    slash: null,
    bangHistKey: null,
    bangMode: () => bangActive,
    bangLeave() {},
    uncommand() {},
    queueDraft() {},
    grow() {},
    syncMarkers() {},
    trackMentions() {},
    paintMentions() {},
    editText(start, end, s) {
      ctext.value = ctext.value.slice(0, start) + s + ctext.value.slice(end);
      ctext.selectionStart = ctext.selectionEnd = start + s.length;
    },
    // sendMessage & inlineSend dependencies:
    cexecSend: () => false,
    window: { WsCapsules: { command: () => null } },
    restoring: false,
    draftStore: null,
    draftLoaded: true,
    bselections: [],
    bmentions: [],
    imgs: [],
    textFiles: [],
    binFiles: [],
    allNums: () => ({}),
    composerComputerUseIntercept: () => false,
    mpend: null,
    wpicks: [],
    wconsoles: [],
    voiceInput: false,
    closeRequests: [], stagedActions: [], validStagedActions: x => x || [],
    boardOwn: {},
    outboxInFlight: () => false,
    inlineEditor: () => null,
    sendText: () => ctext.value,
    selectionPrefix: () => '',
    chipList: () => [],
    noteWarn(msg) { warned.push(msg); },
    wsT: k => k,
    saveDraft() {},
    dropImg() {},
    clearMentions() {},
    dropChip() {},
    setItem() {},
    closeTopicNotes() {},
    clearTrash() {},
    renderChips() {},
    renderImgs() {},
    lastUserEntry: () => '',
    outboxAdd(entry) { sent.push(entry.body.text); },
    Date,
    Math,
  };
  Object.assign(ctx, {
    commitOpenMention() {}, boardPopup: null,
    composerVoiceInput: false, voiceInputDismissed: false,
    recomputeVoiceInput() { ctx.voiceInput = !ctx.voiceInputDismissed && !!ctx.composerVoiceInput; }
  });
  vm.createContext(ctx);
  ctx.document = ctx.doc;
  vm.runInContext(readAssetSource('wsdashboard', 'ws-input.js'), ctx);
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-bundles.js'), ctx);
  vm.runInContext(require('./composer-note-source.cjs'), ctx);
  vm.runInContext(sendGuardBlock + inlineSendBlock + '\n' + indentBlock + '\n  }\n', ctx);

  function setState(value, a = value.length, b = a) {
    ctext.value = value;
    ctext.selectionStart = a;
    ctext.selectionEnd = b;
  }
  function pressEnter(opts = {}) {
    return ctext.dispatch('keydown', Object.assign({
      key: 'Enter',
      shiftKey: false,
      ctrlKey: false,
      metaKey: false,
      altKey: false,
      repeat: false,
      isComposing: false,
      keyCode: 13,
    }, opts));
  }
  function pressTab(opts = {}) {
    return ctext.dispatch('keydown', Object.assign({
      key: 'Tab',
      shiftKey: false,
      ctrlKey: false,
      metaKey: false,
      altKey: false,
      repeat: false,
      isComposing: false,
      keyCode: 9,
    }, opts));
  }
  return { ctx, ctext, sent, warned, setState, pressEnter, pressTab, setBang(v) { bangActive = v; } };
}

test('Enter preserves spaces/tabs indentation and continues unordered, ordered, task, and blockquote lines', () => {
  const h = createKeyboardHarness({ inputMode: 'mod' });

  // Leading spaces
  h.setState('    hello');
  h.pressEnter();
  assert.equal(h.ctext.value, '    hello\n    ');
  assert.equal(h.ctext.selectionStart, h.ctext.value.length);

  // Leading tab
  h.setState('\tcode');
  h.pressEnter();
  assert.equal(h.ctext.value, '\tcode\n\t');

  // Unordered list markers (-, *, +)
  for (const bullet of ['- ', '* ', '+ ']) {
    h.setState('  ' + bullet + 'item');
    h.pressEnter();
    assert.equal(h.ctext.value, '  ' + bullet + 'item\n  ' + bullet);
  }

  // Ordered list increments number
  h.setState('  1. first');
  h.pressEnter();
  assert.equal(h.ctext.value, '  1. first\n  2. ');

  h.setState('9. nine');
  h.pressEnter();
  assert.equal(h.ctext.value, '9. nine\n10. ');

  // Task list continues as unchecked preserving bullet
  h.setState('  - [x] done');
  h.pressEnter();
  assert.equal(h.ctext.value, '  - [x] done\n  - [ ] ');

  h.setState('* [X] ALSO');
  h.pressEnter();
  assert.equal(h.ctext.value, '* [X] ALSO\n* [ ] ');

  // Blockquote preserves prefix including nested quotes
  h.setState('> quoted');
  h.pressEnter();
  assert.equal(h.ctext.value, '> quoted\n> ');

  h.setState('> > nested');
  h.pressEnter();
  assert.equal(h.ctext.value, '> > nested\n> > ');

  // Caret in the middle of a list line splits content onto continued item
  h.setState('- hello world', 7);
  h.pressEnter();
  assert.equal(h.ctext.value, '- hello\n-  world');
});

test('Enter on empty list/quote marker exits list cleanly, and respects IME and bang-mode guards', () => {
  const h = createKeyboardHarness({ inputMode: 'mod' });

  for (const emptyLine of ['- ', '  * ', '  1.   ', '  - [ ] ', '> ', '  > > ']) {
    h.setState('prev\n' + emptyLine);
    const ev = h.pressEnter();
    assert.equal(ev.defaultPrevented, true);
    assert.equal(h.ctext.value, 'prev\n', 'empty marker exits cleanly: ' + JSON.stringify(emptyLine));
  }

  // Non-empty marker line with caret right after marker does NOT exit
  h.setState('- keep', 2);
  h.pressEnter();
  assert.equal(h.ctext.value, '- \n- keep');

  // IME isComposing and Safari keyCode 229 are skipped
  h.setState('- item');
  const eComp = h.pressEnter({ isComposing: true });
  assert.equal(eComp.defaultPrevented, false);
  assert.equal(h.ctext.value, '- item');

  const e229 = h.pressEnter({ keyCode: 229 });
  assert.equal(e229.defaultPrevented, false);
  assert.equal(h.ctext.value, '- item');

  // ! bang mode does not auto-indent or intercept newline
  h.setBang(true);
  h.setState('!  echo hi');
  const eBang = h.pressEnter();
  assert.equal(eBang.defaultPrevented, false);
  assert.equal(h.ctext.value, '!  echo hi');
});

test('Smart Tab nests list/quote lines and leading-whitespace carets, preserves mid-prose Tab and Shift+Tab', () => {
  const h = createKeyboardHarness({ inputMode: 'mod' });

  // Caret at end of list item -> indents line start and advances caret by +2
  h.setState('- item', 6);
  h.pressTab();
  assert.equal(h.ctext.value, '  - item');
  assert.equal(h.ctext.selectionStart, 8);
  assert.equal(h.ctext.selectionEnd, 8);

  // Caret mid-line on ordered list -> indents line start and advances caret by +2
  h.setState('  1. first', 7);
  h.pressTab();
  assert.equal(h.ctext.value, '    1. first');
  assert.equal(h.ctext.selectionStart, 9);

  // Blockquote line -> indents line start
  h.setState('> quote', 4);
  h.pressTab();
  assert.equal(h.ctext.value, '  > quote');
  assert.equal(h.ctext.selectionStart, 6);

  // Caret inside leading whitespace of plain text -> indents line start and advances caret by +2
  h.setState('  hello', 1);
  h.pressTab();
  assert.equal(h.ctext.value, '    hello');
  assert.equal(h.ctext.selectionStart, 3);

  // Mid-prose on plain text -> inserts 2 spaces at caret
  h.setState('hello world', 5);
  h.pressTab();
  assert.equal(h.ctext.value, 'hello   world');
  assert.equal(h.ctext.selectionStart, 7);

  // Shift+Tab outdents up to 2 leading spaces
  h.setState('  - item', 8);
  h.pressTab({ shiftKey: true });
  assert.equal(h.ctext.value, '- item');
  assert.equal(h.ctext.selectionStart, 6);
});

test('inlineSend and sendMessage fallback preserve line-1 leading indent while stripping blank lines and blocking whitespace-only', () => {
  const h = createKeyboardHarness({ inputMode: 'mod' });

  // Fallback sendMessage() path (no inlineEditor)
  h.setState('\n  \r\n  - nested\n    - child  \n\n');
  h.ctx.sendMessage();
  assert.deepEqual(h.sent, ['  - nested\n    - child']);

  // Whitespace-only is still rejected
  h.sent.length = 0;
  h.warned.length = 0;
  h.setState('   \n\t  ');
  h.ctx.sendMessage();
  assert.equal(h.sent.length, 0);
  assert.equal(h.warned.length, 1);

  // inlineSend() path preserves line-1 leading indent
  h.ctx.inlineEditor = () => ({ ordered: () => [], snapshot: () => [] });
  h.setState('\n\t  - item\n    - sub  ');
  const data = h.ctx.inlineSend();
  assert.equal(data.text, '\t  - item\n    - sub');

  h.setState('   \r\n  ');
  assert.equal(h.ctx.inlineSend().text, '');
});

function createHighlightHarness({ hasMdEditor = true, bang = false } = {}) {
  const ctext = makeField();
  let bangActive = bang;
  let attachCalls = 0;
  let reconcileCalls = 0;
  let scheduleCalls = 0;
  let bangPaintCalls = 0;
  let lastOpts = null;

  const editor = { nodeType: 1, nodeName: 'DIV', childNodes: [] };
  ctext.wsc = { editor };

  const win = hasMdEditor ? {
    WsMdEditor: {
      attach(el, opts) {
        attachCalls++;
        assert.equal(el, editor);
        lastOpts = opts;
        return {
          reconcile() { reconcileCalls++; if (opts.onReconciled) opts.onReconciled(); },
          schedule() { scheduleCalls++; },
          detach() {},
        };
      },
    },
  } : {};

  const ctx = {
    window: win,
    ctext,
    mentions: [],
    bangMode: () => bangActive,
    bangPaint: () => { bangPaintCalls++; },
  };
  Object.assign(ctx, {
    commitOpenMention() {}, boardPopup: null,
    composerVoiceInput: false, voiceInputDismissed: false,
    recomputeVoiceInput() { ctx.voiceInput = !ctx.voiceInputDismissed && !!ctx.composerVoiceInput; }
  });
  vm.createContext(ctx);
  vm.runInContext(highlightBlock, ctx);

  return {
    ctx,
    ctext,
    getCounts: () => ({ attachCalls, reconcileCalls, scheduleCalls, bangPaintCalls }),
    getOpts: () => lastOpts,
    setBang(v) { bangActive = v; },
  };
}

test('composer highlight bridge wires #ctext to WsMdEditor, pauses during IME composition, passes bang/mention getters, and no-ops without WsMdEditor', () => {
  const h = createHighlightHarness({ hasMdEditor: true });
  assert.equal(h.getCounts().attachCalls, 1);

  h.ctx.mentions = [{ start: 0, end: 5, text: '@a.js' }];
  assert.deepEqual(h.getOpts().getMentions(), [{ start: 0, end: 5, text: '@a.js' }]);
  assert.equal(h.getOpts().isBang(), false);
  assert.equal(h.getOpts().isComposing(), false);

  h.ctx.scheduleComposerHighlights();
  assert.equal(h.getCounts().scheduleCalls, 1);

  // IME composition pauses scheduling until compositionend
  h.ctext.dispatch('compositionstart');
  assert.equal(h.getOpts().isComposing(), true);
  h.ctx.scheduleComposerHighlights();
  assert.equal(h.getCounts().scheduleCalls, 1, 'no schedule while composing');
  h.ctext.dispatch('compositionend');
  assert.equal(h.getOpts().isComposing(), false);
  assert.equal(h.getCounts().scheduleCalls, 2, 'compositionend schedules refresh');

  // Bang mode triggers bangPaint on reconcile
  h.setBang(true);
  assert.equal(h.getOpts().isBang(), true);
  h.ctx.applyComposerHighlights();
  assert.equal(h.getCounts().reconcileCalls, 1);
  assert.equal(h.getCounts().bangPaintCalls, 1);

  // Missing WsMdEditor gracefully no-ops
  const noApi = createHighlightHarness({ hasMdEditor: false });
  assert.doesNotThrow(() => {
    noApi.ctx.scheduleComposerHighlights();
    noApi.ctx.applyComposerHighlights();
    noApi.ctx.clearComposerHighlights();
  });
});

test('dashboard CSS replaces ::highlight(ws-md-*) with structured .wsmd-* token-backed rules while keeping ::highlight(ws-bang)', () => {
  assert.match(dashboardCSS, /::highlight\(ws-bang\)/, 'shell-mode bang highlight preserved');
  assert.doesNotMatch(dashboardCSS, /::highlight\(ws-md-/, 'retired CSS.highlights ws-md-* rules removed');
  for (const cls of ['wsmd-h1', 'wsmd-h6', 'wsmd-code', 'wsmd-fence-body', 'wsmd-quote', 'wsmd-task-done', 'wsmd-table-head', 'wsmd-mention']) {
    assert.match(dashboardCSS, new RegExp(`\\.${cls}\\b`), `missing structured markdown rule .${cls}`);
  }
});

function orderedHarness() {
  const h = createKeyboardHarness({ inputMode: 'mod' });
  const edits = [], apply = h.ctx.editText;
  h.ctx.editText = (...args) => { edits.push(args); apply(...args); };
  return { edits, field: h.ctext, set: (v, a = v.length, b = a) => h.setState(v, a, b),
    enter: () => h.pressEnter(), tab: out => h.pressTab({ shiftKey: out }) };
}

test('ordered numbering follows indent siblings through the owner typing sequence', () => {
  const h = orderedHarness();
  h.set('1. a');
  const step = (out, text, expected) => {
    h.enter(); h.tab(out);
    assert.equal(h.field.value.split('\n').at(-1), expected);
    h.set(h.field.value + text);
  };
  step(false, 'b', '  1. ');
  step(true, 'c', '2. ');
  step(false, 'd', '  1. ');
  step(false, 'e', '    1. ');
  step(true, '', '  2. ');
  h.tab(true);
  assert.equal(h.field.value.split('\n').at(-1), '3. ');
  h.set(h.field.value + 'f');
  step(false, 'g', '  1. ');
  assert.equal(h.field.value, '1. a\n  1. b\n2. c\n  1. d\n    1. e\n3. f\n  1. g');
});

test('ordered edits preserve digit-width offsets, selection, delimiters and trailing siblings', () => {
  const h = orderedHarness();
  h.set('10. foo', 5); h.tab(false);
  assert.equal(h.field.value, '  1. foo');
  assert.equal(h.field.selectionStart, 6);
  h.set('9. sibling\n  9. foo', 17); h.tab(true);
  assert.equal(h.field.value, '9. sibling\n10. foo');
  assert.equal(h.field.selectionStart, 16);
  h.set('1. parent\n9) a\n10) b\n11) c\n99. untouched', 10, 26);
  h.tab(false);
  assert.equal(h.field.value, '1. parent\n  1) a\n  2) b\n  3) c\n2. untouched');
  assert.equal(h.field.selectionStart, 10);
  assert.equal(h.field.selectionEnd, 30);
  h.tab(true);
  assert.equal(h.field.value, '1. parent\n2) a\n3) b\n4) c\n5. untouched');
  assert.equal(h.field.selectionEnd, 24);
  for (const prefix of ['1. a\n  8. child\n2) b', '9) nine']) {
    h.set(prefix); h.enter();
    assert.equal(h.field.value, prefix.replace('8. child', '1. child') + (prefix.startsWith('9') ? '\n10) ' : '\n3) '));
  }
});

test('blank, parent, fence and prose boundaries restart ordered indent numbering', () => {
  const h = orderedHarness();
  for (const boundary of ['', 'parent', '```', '~~~', '  prose']) {
    h.set('  8. prior\n' + boundary + '\n9. next'); h.tab(false);
    assert.equal(h.field.value.split('\n').at(-1), boundary === '  prose' ? '  9. next' : boundary === '```' || boundary === '~~~' ? '  9. next' : '  1. next');
  }
  for (const marker of ['- ', '* ', '- [ ] ', '> ']) {
    h.set(marker + 'item'); h.enter();
    assert.equal(h.field.value, marker + 'item\n' + marker);
    h.enter();
    assert.equal(h.field.value, marker + 'item\n');
  }
});

test('middle structural edits canonically reindex the whole contiguous list block', () => {
  const h = orderedHarness();
  h.set('1. a\n  2. c\n3. e\n2. b\n3. d', 16);
  h.tab(false);
  assert.equal(h.field.value, '1. a\n  1. c\n  2. e\n2. b\n3. d');
  h.set('1. a\n2. b\n3. c', 4);
  h.enter();
  assert.equal(h.field.value, '1. a\n2. \n3. b\n4. c');
  assert.equal(h.field.selectionStart, 8);
  h.tab(false);
  assert.equal(h.field.value, '1. a\n  1. \n2. b\n3. c');
  assert.equal(h.field.selectionStart, 10);
  h.set('1. a\n  1. b\n  2. c\n  3. d\n2. e', 18);
  h.tab(true);
  assert.equal(h.field.value, '1. a\n  1. b\n2. c\n  1. d\n3. e');
  h.set('1. a\n2. b\n3. c\n4. d\n5. e', 5, 14);
  h.tab(false);
  assert.equal(h.field.value, '1. a\n  1. b\n  2. c\n2. d\n3. e');
  assert.equal(h.field.selectionEnd, 18);
  h.tab(true);
  assert.equal(h.field.value, '1. a\n2. b\n3. c\n4. d\n5. e');
  assert.equal(h.field.selectionEnd, 14);
});

test('block boundaries, bullets, intentional starts, continuations and digit widths', () => {
  const h = orderedHarness();
  for (const boundary of ['\n', '```\n', '~~~\n', 'prose\n']) {
    const value = '1. a\n2. b\n' + boundary + '8. other\n42. untouched';
    h.set(value, 4); h.enter();
    assert.equal(h.field.value, '1. a\n2. \n3. b\n' + boundary + '8. other\n42. untouched');
  }
  h.set('5) fifth\n99) next', 8); h.enter();
  assert.equal(h.field.value, '5) fifth\n6) \n7) next');
  h.set('- bullet\n  9) nested\n  continuation\n  4) sibling', 20); h.enter();
  assert.equal(h.field.value, '- bullet\n  1) nested\n  2) \n  continuation\n  3) sibling');
  h.set('9. a\n  10. foo\n2. trailing', 12); h.tab(true);
  assert.equal(h.field.value, '9. a\n10. foo\n11. trailing');
  assert.equal(h.field.selectionStart, 10);
  h.set('1. a\n  10. earlier\n2. foo', 23); h.tab(false);
  assert.equal(h.field.value, '1. a\n  1. earlier\n  2. foo');
  assert.equal(h.field.selectionStart, 24, 'caret includes digit shrink before selected line');
});


test('structural changes use one minimal replacement including trailing number changes', () => {
  const h = orderedHarness();
  const before = 'intro\n\n1. a\n2. b\n3. c\n\noutro';
  h.set(before, 11);
  h.enter();
  assert.equal(h.edits.length, 1);
  const [start, end, insert] = h.edits[0];
  assert.equal(h.field.value, before.slice(0, start) + insert + before.slice(end));
  assert.ok(start >= 7 && end <= before.indexOf('\n\noutro'));
  assert.notEqual(before[start], insert[0], 'common prefix excluded');
  assert.notEqual(before[end - 1], insert.at(-1), 'common suffix excluded');
});


test('composer and field editors share the exact structural engine in both modes', () => {
  const h = createKeyboardHarness();
  assert.equal(h.ctx.canonicalListEdit, h.ctx.window.WsInput.canonicalListEdit);
  assert.equal(h.ctx.listIndentEdit, h.ctx.window.WsInput.listIndentEdit);
  for (const smart of [true, false]) {
    const change = h.ctx.listIndentEdit('10. foo', 5, 5, false, smart);
    assert.equal('10. foo'.slice(0, change.start) + change.insert + '10. foo'.slice(change.end), '  1. foo');
    assert.equal(change.caret, 6);
    const plain = h.ctx.listIndentEdit('abc', 0, 3, false, smart);
    assert.equal('abc'.slice(0, plain.start) + plain.insert + 'abc'.slice(plain.end), smart ? '  ' : '  abc');
  }
});


test('a caret at the ordered marker follows the marker when indented', () => {
  const h = orderedHarness();
  h.set('10. foo', 0); h.tab(false);
  assert.equal(h.field.value, '  1. foo');
  assert.equal(h.field.selectionStart, 2);
});


test('empty-item exit and blank separator indentation never touch adjacent lists', () => {
  const h = orderedHarness();
  h.set('1. a\n2. \n8. b\n99. c', 8); h.enter();
  assert.equal(h.field.value, '1. a\n\n8. b\n99. c');
  assert.equal(h.field.selectionStart, 5);
  for (const separator of ['', '  ']) {
    const before = '1. a\n77. before\n' + separator + '\n8. b\n99. c';
    const caret = before.indexOf(separator + '\n8. b');
    h.set(before, caret); h.tab(false);
    assert.equal(h.field.value.split('\n').slice(0, 2).join('\n'), '1. a\n77. before');
    assert.equal(h.field.value.split('\n').slice(-2).join('\n'), '8. b\n99. c');
    h.tab(true);
    assert.equal(h.field.value.split('\n').slice(-2).join('\n'), '8. b\n99. c');
  }
});

test('structural edits inside enclosing code fences do not reindex numeric examples', () => {
  const h = orderedHarness();
  for (const [open, close] of [['```', '```'], ['~~~js', '~~~'], ['   ````js', '   `````'], ['````', '```'], ['~~~', '```']]) {
    const before = open + '\n1. a\n77. code\n' + close;
    h.set(before, open.length + 5); h.enter();
    assert.equal(h.field.value, open + '\n1. a\n2. \n77. code\n' + close);
    assert.equal(h.field.selectionStart, open.length + 9);
    h.set(before, open.length + 5); h.tab(false);
    assert.equal(h.field.value, open + '\n  1. a\n77. code\n' + close);
    h.tab(true);
    assert.equal(h.field.value, before);
  }
  // Short, wrong-character and suffixed delimiters cannot close a fence.
  for (const falseClose of ['```', '~~~~', '```` suffix']) {
    const before = '````js\n' + falseClose + '\n1. a\n77. code';
    h.set(before, before.indexOf('1. a') + 4); h.enter();
    assert.equal(h.field.value, before.replace('1. a', '1. a\n2. '));
  }
  // A valid close restores canonical list editing below the code example.
  const before = '~~~js\n77. code\n  ~~~~\n1. a\n77. b';
  h.set(before, before.indexOf('1. a') + 4); h.enter();
  assert.equal(h.field.value, '~~~js\n77. code\n  ~~~~\n1. a\n2. \n3. b');
});
