const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const { waitUntil } = require('../../wstestutil/js/testwait.cjs');
const { between } = require('./between.cjs');
const { heldFilesSource } = require('./composer-files-harness.cjs');

const source = name => (name === 'dashboard-drafts' || name === 'rail' || name === 'dashboard-composer-delivery' || name === 'dashboard-composer-status') ? readAssetSource('wsdashboard', name + '.js') :
  fs.readFileSync(path.join(__dirname, '../assets', name + '.js'), 'utf8');
const fn = (source, name) => {
  const start = source.indexOf('  function ' + name + '(');
  assert.ok(start >= 0, name);
  return source.slice(start, source.indexOf('\n  }\n', start) + 4);
};
const turn = () => new Promise(resolve => setImmediate(resolve));
const deferred = () => {
  let resolve;
  const promise = new Promise(done => { resolve = done; });
  return { promise, resolve };
};
const status409 = { ok: false, status: 409 };
const cancelKey = (row, id) => JSON.stringify(['cancel', row, id]);
const localCancelKey = (row, id) => 'ws.dashboard.draft-cancel-entry.' + row + ':' + id;
const copy = value => JSON.parse(JSON.stringify(value));

// Drive the real shell arbitration with the real frame leave hook. Timers are
// callback barriers: no wall-clock delay is needed to choose either winner.
function shellFor(p) {
  const timers = [], loads = [];
  const ent = { el: { contentWindow: p.c, contentDocument: {} } };
  const c = { window: {}, shOn: ent, shFrames: [ent], shIndex: 0,
    location: { hash: '' }, SH_SWAP_MS: 4000,
    setTimeout: cb => { timers.push(cb); return timers.length; }, clearTimeout() {},
    shCamBump() {}, shRid() {}, shRailFlush() {}, shHistoryIndex: () => 0,
    shSend: (entry, name, message) => p.c.swapSession(message) };
  c.window.WsShell = p.c.WsShell;
  p.c.location.replace = src => loads.push(src);
  vm.createContext(c);
  const host = source('dashboard-shell-host');
  vm.runInContext(['shSwapFallback', 'shSwap', 'shLoadIn', 'shSwapLoad', 'shSwapped'].map(name => fn(host, name)).join('\n'), c);
  return { c, ent, timers, loads, start: () => c.shSwap(ent, { rid: 'B', path: '/s/B?frame=1' }, false) };
}

function storage(protectedDB = false) {
  const local = new Map(), rows = new Map();
  const sessions = new Map();
  const state = { local, rows, writes: null, refusal: null, started: 0 };
  const db = {
    transaction(name, mode) {
      let writes = [], requests = [], aborted = false;
      const tx = {
        abort() { aborted = true; },
        objectStore(storeName) {
          assert.ok(storeName === 'drafts' || protectedDB && storeName === 'sessions', 'only the protected database has a sessions store');
          const records = storeName === 'sessions' ? sessions : rows;
          return {
            get(key) {
              const req = {};
              requests.push([records, key, req, false]);
              return req;
            },
            getAll(range) {
              const req = {};
              requests.push([records, range, req, true]);
              return req;
            },
            put(value, key) { writes.push([key, structuredClone(value), records]); },
            delete(key) { writes.push([key, undefined, records]); }
          };
        }
      };
      queueMicrotask(async () => {
        for (const [records, key, req, all] of requests) {
          req.result = all
            ? [...records].sort().filter(([k]) => {
              if (key === undefined) return true;
              const parts = JSON.parse(k);
              return Array.isArray(parts) && parts[0] === 'cancel' && parts[1] === key.row && parts.length === 3;
            }).map(([, value]) => structuredClone(value))
            : structuredClone(records.get(JSON.stringify(key)));
          req.onsuccess?.();
        }
        if (mode === 'readwrite' && writes.length) {
          state.started++;
          if (state.writes) await state.writes.promise;
          if (state.refusal === 'abort' || state.refuseIDBRemoval && writes.some(([key, value]) => Array.isArray(key) && value === undefined)) aborted = true;
        }
        if (aborted) { tx.onabort(); return; }
        for (const [key, value, records] of writes) {
          if (value === undefined) records.delete(JSON.stringify(key));
          else records.set(JSON.stringify(key), value);
        }
        tx.oncomplete();
      });
      return tx;
    }
  };
  let protectedState;
  state.indexedDB = { open(name) {
    if (name === 'ws.dashboard.recovery.capture') {
      protectedState ||= storage(true);
      state.protectedRows = protectedState.rows;
      return protectedState.indexedDB.open('protected-fixture');
    }
    if (state.refusal === 'throw') throw new Error('SecurityError');
    const req = { result: db };
    queueMicrotask(() => req.onsuccess());
    return req;
  } };
  return state;
}

function page(state, rid = 'A') {
  const events = new Map(), timers = new Map(), navigation = [], posted = [], network = new Map();
  const noop = () => {};
  const topic = { value: '', dispatchEvent: noop, getAttribute: () => 'board',
    closest: selector => selector === 'section.topic[data-topic]' ? topic : null };
  let epoch = 0, timer = 0;
  const c = {
    rid, mode: 'live', framed: true, shell: false, worktree: '', swapGen: 0, swapReset: false, swapping: false,
    live: false, root: { getAttribute: () => 'session' }, history: { replaceState: noop }, WsShell: { src: m => m.path },
    doc: { readyState: "loading", addEventListener: noop }, grid: {}, Blob, URL, structuredClone, Event, TextEncoder,
    addEventListener: (name, cb) => events.set(name, cb),
    setTimeout(cb, ms) { timers.set(++timer, { cb, ms }); return timer; },
    clearTimeout: id => timers.delete(id),
    indexedDB: state.indexedDB, crypto: globalThis.crypto,
    IDBKeyRange: { bound(lower) { return { row: lower[1] }; } },
    localStorage: {
      get length() { return state.local.size; },
      key: i => [...state.local.keys()][i] ?? null,
      getItem: k => state.local.get(k) ?? null,
      setItem(k, v) {
        if (state.denyLocal) throw new Error('QuotaExceededError');
        state.beforeLocalWrite?.(k);
        state.local.set(k, v);
      },
      removeItem(k) {
        if (state.denyLocal || state.refuseLocalRemoval) throw new Error('SecurityError');
        state.local.delete(k);
      }
    },
    shPost: (...args) => posted.push(args),
    sessionCurrent: () => { const value = epoch; return () => value === epoch; },
    resetSession() { epoch++; c.draftLoaded = false; c.draftReady = null; resetComposer(); },
    fetch(url, options) {
      if (options.method !== 'POST') return network.get('fragment').promise;
      const response = deferred();
      network.set(JSON.parse(options.body).id, response);
      return response.promise;
    },
    location: { replace: path => navigation.push(path), reload: () => navigation.push('reload') },
    boardIncarnation: null, inlineRows: () => [], inlineEditor: () => null, region: name => name === 'board' ? topic : null, openState: {},
    cchips: {}, ccmd: {}, restoreDeliveries: noop,
    holdSync: false, allNums: () => c.markerNums(c.ctext.value),
    MARKER: '\\[Image #([0-9]+)\\]', marker: n => `[Image #${n}]`,
    markerNums: text => Object.fromEntries([...text.matchAll(/\[Image #(\d+)\]/g)].map(m => [m[1], true])),
    nextNum: () => ++c.imgSeq, insertMarkers: nums => { c.ctext.value += ' ' + nums.map(c.marker).join(' '); },
    attachSrc: name => '/attachment/' + name, wsT: key => key, noteWarn: noop, noteOk: noop,
    grow: noop, shiftMentions: noop, renderChips: noop, syncChips: noop, syncMarkers: noop, renderImgs: noop,
    paintMentions: noop, restoreOpen: noop, outboxDrop: noop, setItem: noop,
    chipList: () => Object.values(c.chips), putChip: chip => { c.chips[chip.id] = chip; },
    validCloseRequests: list => Array.isArray(list) ? list : [],
    clearMentions: noop, boardQ: () => [topic], openNote: (note, value) => { note.value = value.note; },
    boardRead: read => read(topic),
    readAnswers: note => note.value ? { 't:board': { note: note.value } } : {},
    boardBoxes: () => [topic],
    writeAnswers: (note, answers) => { note.value = answers['t:board']?.note ?? ''; },
    setCommand: (name, args) => { c.cmdSel = { name, args }; }
  };
  function resetComposer() {
    Object.assign(c, {
      imgs: [], imgSeq: 0, outbox: [], bselections: [], mentions: [], bmentions: [], wpicks: [], wconsoles: [], voiceInput: false,
      closeRequests: [], stagedActions: [], validStagedActions: x => x || [], chips: {}, chipOrder: [], cmdSel: null,
      ctext: { value: '', focus: noop, selectionStart: 0, selectionEnd: 0, setSelectionRange: noop }
    });
  }
  resetComposer();
  c.window = c;
  c.document = c.doc;
  c.WsBoardNotes = {
    syncPills: noop,
    get(key) { return topic.value ? { text: topic.value } : null; },
    set(key, entry) { topic.value = entry.note; }
  };
  c.CustomEvent = class extends Event { constructor(type, init) { super(type, init); this.detail = init.detail; } };
  Object.assign(c, {
    commitOpenMention() {}, boardPopup: null,
    composerVoiceInput: false, voiceInputDismissed: false,
    recomputeVoiceInput() { c.voiceInput = !c.voiceInputDismissed && !!c.composerVoiceInput; }
  });
  vm.createContext(c);
  const run = code => vm.runInContext(code, c);
  const dashboard = source('dashboard');
  run(dashboard.slice(dashboard.indexOf('  var store = null;'), dashboard.indexOf('  var STAGE_FILL_KEY')) +
    '\nvar railStore = { load: load, save: save };');
  run(heldFilesSource(c.window));
  run(fn(source('dashboard-composer-textrefs'), 'textMarkerNums'));
  for (const name of ['rail', 'dashboard-bundles', 'dashboard-composer-references', 'dashboard-composer-restore', 'dashboard-cancel-journal', 'dashboard-drafts']) {
    // Rail state is loaded without a mounted document; references need its listener stub.
    if (name === 'dashboard-composer-references') c.document = c.doc;
    run(source(name));
  }
  const swap = source('dashboard-session-swap');
  run(fn(swap, 'swapStepBegin') + String.fromCharCode(10) + fn(swap, 'swapStep'));
  run(fn(swap, 'swapCapable') + '\n' + swap.slice(swap.indexOf('  function prepareCancelLeave('), swap.indexOf('  function applySwap(')));
  run(fn(source('dashboard-composer-delivery'), 'hasWindowCapture') + fn(source('dashboard-composer-delivery'), 'returnedCaptureSlots') + fn(source('dashboard-composer-delivery'), 'returnedWindowCaptureSlots'));
  run(fn(source('dashboard-composer-input'), 'post') + '\n' + fn(source('dashboard-composer-delivery'), 'cancelEntry'));
  c.composerInputEpoch = 0;
  return {
    c, events, navigation, posted, timers, topic,
    async open() { c.startDraftRecovery(); await c.draftReady; await turn(); },
    fragment() {
      const fragment = deferred();
      network.set('fragment', fragment);
      return fragment;
    },
    swap() {
      const fragment = this.fragment();
      c.swapSession({ rid: 'B', path: '/s/B?frame=1' });
      return fragment;
    },
    cancel(id) {
      c.cancelEntry(id, () => assert.fail('unexpected cancel refusal'));
      return payload => network.get(id).resolve({ ok: true, text: async () => JSON.stringify(payload) });
    },
    queue(id, payload) { this.cancel(id)(payload); }
  };
}

const binaryRow = 'abc123';
function binaryMessage(id, label, first, count) {
  const refs = Array.from({ length: count }, (_, i) => '0123456789abcdef-' + (first + i) + '.bin');
  const prose = label + ' ' + refs.map((_, i) => '[File #' + (i + 1) + ']').join(' ');
  const tags = refs.map((ref, i) => '<file id="#' + (i + 1) + '" bytes="3" path="/cache/sessions/' +
    binaryRow + '/inbox/attachments/' + ref + '"/>');
  return { refs, label, held: { id, images: [], nums: [], text: [prose, ...tags].join('\n\n') } };
}
function interruptedPair() {
  // The steered message precedes the older message, opposite IDB key order.
  return [
    binaryMessage('20261201T000000.000000002Z-abcdef02', 'steered', 1, 5),
    binaryMessage('20261201T000000.000000001Z-abcdef01', 'older', 6, 4),
  ];
}
const binaryRefs = c => Array.from(c.binFiles, file => file.ref);
function checkBinaryDraft(c, message) {
  assert.deepEqual(binaryRefs(c), message.refs);
  const numbers = Array.from(c.binFiles, file => file.n);
  assert.equal(new Set(numbers).size, message.refs.length);
  assert.equal(c.ctext.value, message.label + ' ' + numbers.map(n => '[File #' + n + ']').join(' '));
}
async function interruptPage(state, protectedGroup = false) {
  const p = page(state, binaryRow), { c } = p, notices = [];
  Object.assign(c, {
    leadTurn: () => 'working', syncBadge() {}, interrupting: false,
    wsT: (...args) => args, noteOk: args => notices.push({ args, refs: binaryRefs(c) }),
  });
  vm.runInContext(fn(source('dashboard-composer-status'), 'interruptTurn'), c);
  if (protectedGroup) {
    c.WsCaptureSerialization = c.draftCaptureModule = require('../../../frontend/src/preview-region-capture.ts');
    const delivery = source('dashboard-composer-delivery');
    c.deliverySequence = 0;
    vm.runInContext(['windowCaptureProtectionReady', 'restoreWindowCaptureHeld', 'nextDeliveryID']
      .map(name => fn(delivery, name)).join('\n'), c);
  }
  await p.open();
  async function interrupt(messages) {
    const held = messages.map(m => m.held);
    c.fetch = async (url, opts) => {
      assert.equal(url, '/s/' + binaryRow + '/interrupt');
      assert.equal(opts.method, 'POST');
      return { ok: true, text: async () => JSON.stringify({ held }) };
    };
    const done = deferred();
    c.interruptTurn(ok => done.resolve({ ok, notices: notices.slice() }));
    const result = await done.promise;
    assert.equal(result.ok, true);
    await Promise.all([...c.cancelWrites.values(), ...c.cancelHydrations.values()]);
    return result.notices;
  }
  return { c, notices, interrupt };
}
async function clearBinaryDraft(c) {
  c.ctext.value = '';
  c.syncBinFileMarkers();
  assert.equal(c.sharedAttachmentCount(), 0);
  assert.equal(await c.saveDraft(), true);
}

test('interrupt restores whole messages in response order and retries the durable remainder after clearing', async () => {
  const state = storage(), [first, second] = interruptedPair();
  const origin = await interruptPage(state);
  // Simulate the response arriving between reset and boot. A denied local
  // write forces both rows through IDB's lexical ordering on cold recovery.
  origin.c.cancelRestoreBooted = false;
  state.denyLocal = true;
  assert.deepEqual(await origin.interrupt([first, second]), []);
  state.denyLocal = false;
  const key = m => cancelKey(binaryRow, m.held.id);
  for (const m of [first, second]) {
    const record = state.rows.get(key(m));
    assert.equal(record.id, m.held.id);
    assert.equal(record.payload.text, m.held.text);
  }
  const partial = await interruptPage(state);
  checkBinaryDraft(partial.c, first);
  assert.deepEqual(partial.notices, [{ args: ['js.interrupt.partial', 1, 2], refs: first.refs }]);
  assert.equal(state.rows.has(key(first)), false);
  assert.equal(state.rows.get(key(second)).payload.text, second.held.text);
  const cold = await interruptPage(state);
  checkBinaryDraft(cold.c, first);
  assert.deepEqual([...cold.c.pendingCancelRestores.get(binaryRow).keys()], [second.held.id]);
  assert.deepEqual(cold.notices, []);
  await clearBinaryDraft(cold.c);
  await waitUntil('remaining message saved and its IDB journal entry retired', () =>
    !state.rows.has(key(second)) && !cold.c.retiringCancelReceipts);
  checkBinaryDraft(cold.c, second);
  assert.deepEqual(cold.notices, [{ args: ['js.interrupt.restored'], refs: second.refs }]);
  assert.equal(cold.c.pendingCancelRestores.has(binaryRow), false);
  await cold.c.flushCancelRestores();
  checkBinaryDraft(cold.c, second);
  assert.equal(cold.notices.length, 1);
  const final = await interruptPage(state);
  checkBinaryDraft(final.c, second);
  assert.deepEqual(final.notices, []);
  assert.equal(final.c.pendingCancelRestores.has(binaryRow), false);
});

for (const count of [1, 2]) {
  test('full composer defers ' + count + ' interrupted message(s) without a success notice', async () => {
    const state = storage(), { c, notices, interrupt } = await interruptPage(state);
    const full = binaryMessage('current', 'current', 10, 8);
    assert.equal(c.restoreHeld([full.held]), true);
    assert.equal(await c.saveDraft(), true);
    const messages = interruptedPair().slice(0, count);
    assert.deepEqual(await interrupt(messages), []);
    await c.flushCancelRestores();
    checkBinaryDraft(c, full);
    assert.deepEqual(notices, []);
    assert.deepEqual([...c.pendingCancelRestores.get(binaryRow).keys()], messages.map(m => m.held.id));
    for (const m of messages) {
      assert.equal(JSON.parse(state.local.get(localCancelKey(binaryRow, m.held.id))).text, m.held.text);
    }
    await clearBinaryDraft(c);
    await waitUntil('first interrupt row retired after slots opened', () =>
      !state.local.has(localCancelKey(binaryRow, messages[0].held.id)) && !c.retiringCancelReceipts);
    checkBinaryDraft(c, messages[0]);
    const args = count === 1 ? ['js.interrupt.restored'] : ['js.interrupt.partial', 1, 2];
    assert.deepEqual(notices, [{ args, refs: messages[0].refs }]);
    if (count === 2) assert.ok(state.local.has(localCancelKey(binaryRow, messages[1].held.id)));
  });
}

test('live interrupt defers the second message without splitting its four file refs', async () => {
  const state = storage(), [first, second] = interruptedPair();
  first.held.sentAt = 100; first.held.chips = [{ id: '7', answer: 'a' }];
  second.held.sentAt = 200; second.held.chips = [{ id: '7', answer: 'b' }];
  const { c, notices, interrupt } = await interruptPage(state), secondKey = localCancelKey(binaryRow, second.held.id);
  assert.deepEqual(await interrupt([first, second]), []);
  await waitUntil('first committed', () =>
    !state.local.has(localCancelKey(binaryRow, first.held.id)) && !c.retiringCancelReceipts && !c.draftWrite);
  checkBinaryDraft(c, first);
  assert.equal(c.chips['7'].answer, 'a');
  assert.deepEqual(notices, [{ args: ['js.interrupt.partial', 1, 2], refs: first.refs }]);
  assert.deepEqual([...c.pendingCancelRestores.get(binaryRow).keys()], [second.held.id]);
  const saved = JSON.parse(state.local.get(secondKey));
  assert.equal(saved.id, second.held.id);
  assert.equal(saved.text, second.held.text);
  assert.equal(saved.chips[0].answer, 'b');
  const four = { ...first, refs: first.refs.slice(0, 4) };
  c.ctext.value = c.ctext.value.replace(' [File #5]', '');
  c.syncBinFileMarkers();
  assert.equal(await c.saveDraft(), true);
  await c.flushCancelRestores();
  checkBinaryDraft(c, four);
  assert.equal(c.chips['7'].answer, 'a');
  assert.equal(notices.length, 1);
  assert.ok(state.local.has(secondKey));
  const cold = await interruptPage(state), p = cold.c;
  checkBinaryDraft(p, four);
  assert.equal(p.chips['7'].answer, 'a');
  assert.deepEqual(cold.notices, []);
  assert.equal(JSON.parse(state.local.get(secondKey)).chips[0].answer, 'b');
  p.ctext.value = '';
  p.syncBinFileMarkers();
  assert.equal(await p.saveDraft(), true);
  await p.flushCancelRestores();
  assert.ok(!p.ctext.value);
  assert.equal(p.chips['7'].answer, 'a');
  assert.ok(p.pendingCancelRestores.get(binaryRow).size);
  p.chips = {};
  p.chipOrder = [];
  assert.equal(await p.saveDraft(), true);
  await waitUntil('second restored', () =>
    !state.local.has(secondKey) && !p.retiringCancelReceipts && !p.draftWrite);
  checkBinaryDraft(p, second);
  assert.equal(p.chips['7'].answer, 'b');
  assert.deepEqual(cold.notices, [{ args: ['js.interrupt.restored'], refs: second.refs }]);
  assert.ok(!p.pendingCancelRestores.has(binaryRow));
  const left = p.draftStore.load(binaryRow);
  assert.ok(!left.cancelDeferred && !left.cancelReceipts);
  const q = await interruptPage(storage());
  q.c.ctext.value = 'user prose';
  assert.deepEqual(await q.interrupt([first]), [{ args: ['js.interrupt.restored'], refs: first.refs }]);
  assert.equal(q.c.ctext.value.split('\n\n').pop(), 'user prose');
  assert.deepEqual(binaryRefs(q.c), first.refs);
});

test('live interrupt only announces the applied prefix and keeps the protected remainder intact', async () => {
  const state = storage(), [first, second] = interruptedPair();
  const { c, notices, interrupt } = await interruptPage(state, true);
  const capture = c.WsCaptureSerialization.windowCaptureBlock({
    card: 'window', rect: { x: 0, y: 0, width: 100, height: 100 }, image: null, raster: 'image-removed',
    lineage: null, lineageState: 'none', note: 'protected',
    context: { v: 1, source: 'main', hits: [], nodes: [], partial: false, truncated: false },
  });
  second.held.text = capture + '\n' + second.held.text;
  second.label = capture + '\n' + second.label;
  assert.ok(c.hasWindowCapture(second.held));
  const key = m => cancelKey(binaryRow, m.held.id);
  assert.deepEqual(await interrupt([first, second]), [], 'queuing alone cannot announce restoration');
  await waitUntil('protected prefix retired', () => !state.protectedRows.has(key(first)) && !c.retiringCancelReceipts);
  checkBinaryDraft(c, first);
  assert.deepEqual(notices, [{ args: ['js.interrupt.partial', 1, 2], refs: first.refs }]);
  const remainder = state.protectedRows.get(key(second)).payload;
  assert.equal(remainder.text, second.held.text);
  assert.deepEqual(remainder.windowCaptureCancelGroup, [second.held.id]);
  assert.equal(remainder.windowCaptureCancelOrder, 0);
  const cold = await interruptPage(state, true);
  checkBinaryDraft(cold.c, first);
  assert.deepEqual(cold.notices, []);
  await clearBinaryDraft(cold.c);
  await waitUntil('shortened protected group restored and saved', () =>
    !state.protectedRows.has(key(second)) && !cold.c.retiringCancelReceipts && !cold.c.draftWrite);
  checkBinaryDraft(cold.c, second);
  assert.deepEqual(cold.notices, [{ args: ['js.interrupt.restored'], refs: second.refs }]);
  const final = await interruptPage(state, true);
  checkBinaryDraft(final.c, second);
  assert.deepEqual(final.notices, []);
});

test('a protected group fitting an empty composer stays atomic until enough slots open', async () => {
  const { c } = await interruptPage(storage());
  const first = binaryMessage('z', 'first', 1, 3), second = binaryMessage('a', 'second', 4, 4);
  const group = [first.held, second.held].map(payload => ({ ...payload, windowCaptureCancelGroup: ['z', 'a'] }));
  assert.equal(c.restoreHeld([binaryMessage('draft', 'active', 10, 2).held]), true);
  assert.equal(c.heldFilePrefix(group), 0);
  await clearBinaryDraft(c);
  assert.equal(c.heldFilePrefix(group), 2);
});

const rich = {
  text: 'cancelled [Image #1]', images: ['held.png'], nums: [1], sentAt: Date.now(),
  chips: [{ id: 'answer', note: 'answer [Image #1]' }],
  topics: [{ topic: 'board', note: 'topic [Image #1]' }],
  mentions: [{ topic: 'board', text: 'mention', entry: 'e1' }],
  picks: [{ url: 'https://example.net/', selector: 'h1', text: 'Title' }],
  consoles: [{ url: 'https://example.net/', lines: ['log'] }],
  closeRequests: [{ topic: 'other', reason: 'done' }]
};

async function stampedDraft(state) {
  const p = page(state);
  await p.open();
  p.c.imgs.push({ n: 1, name: 'pasted.png', blob: new Blob(['pasted bytes'], { type: 'image/png' }) });
  p.c.ctext.value = 'existing [Image #1]';
  assert.equal(await p.c.saveDraft(), true);
  assert.equal(typeof p.c.draftStore.load('A').stamp, 'string');
}

test('409 recovers full cancelled payload over the authoritative stamped IDB draft', async () => {
  const state = storage();
  const p = page(state);
  await p.open();
  await stampedDraft(state); // A second renderer commits after this frame loaded.
  const fragment = p.swap();
  await turn();
  const selection = { mentions: [{ topic: 'board', text: 'quoted' }], comment: 'my comment', images: [1] };
  p.queue('held', { ...rich, text: p.c.selectionBlock(selection) + '\n\n' + rich.text });
  fragment.resolve(status409);
  await turn();
  assert.deepEqual(copy(p.posted), [['swapped', { ok: false, rid: 'B', reason: 'HTTP 409' }]]);
  assert.deepEqual(p.navigation, ['/s/B?frame=1']);
  assert.equal(p.c.pendingCancelRestores.size, 1, 'warm replay still has the durable payload in memory');
  assert.equal(p.c.draftStore.load('A').text, 'existing [Image #1]');
  const cold = page(state);
  await cold.open();
  assert.equal(cold.c.ctext.value, 'cancelled [Image #2]\n\nexisting [Image #1]');
  assert.deepEqual(Array.from(cold.c.imgs, p => [p.name, p.n]), [['pasted.png', 1], ['held.png', 2]]);
  assert.equal(cold.c.chips.answer.note, 'answer [Image #2]');
  assert.equal(cold.topic.value, 'topic [Image #2]');
  assert.deepEqual(copy(cold.c.bmentions), rich.mentions);
  assert.deepEqual(copy(cold.c.wpicks), rich.picks);
  assert.deepEqual(copy(cold.c.wconsoles), rich.consoles);
  assert.deepEqual(copy(cold.c.closeRequests), rich.closeRequests);
  assert.deepEqual(copy(cold.c.bselections), [{ ...selection, images: [2] }]);
  const again = page(state);
  await again.open();
  assert.equal(again.c.ctext.value, cold.c.ctext.value);
  assert.deepEqual(Array.from(again.c.imgs, p => p.name), ['pasted.png', 'held.png']);
  assert.equal(again.topic.value, 'topic [Image #2]');
  assert.deepEqual(copy(again.c.bselections), copy(cold.c.bselections));
});

test('beforeunload and pagehide retain structured-only cancels in separate session queues', async () => {
  const state = storage(), p = page(state);
  await p.open();
  await stampedDraft(state);
  state.denyLocal = true;
  state.refusal = 'abort';
  p.c.cancelRestoreBooted = false;
  p.c.queueCancelRestore('A', 'image', { images: ['a.png'], nums: [1], mentions: rich.mentions });
  p.c.queueCancelRestore('C', 'command', { command: { name: 'test', args: 'arg' } });
  await turn();
  state.denyLocal = false;
  const event = { preventDefault() { assert.fail('a durable unload should not be blocked'); } };
  p.events.get('beforeunload')(event);
  p.events.get('pagehide')();
  assert.ok(state.local.has(localCancelKey('A', 'image')));
  assert.ok(state.local.has(localCancelKey('C', 'command')));
  state.refusal = null;
  const b = page(state, 'B'), a = page(state), c = page(state, 'C');
  await b.open(); await a.open(); await c.open();
  assert.equal(b.c.ctext.value, '');
  assert.deepEqual(Array.from(a.c.imgs, img => img.name), ['pasted.png', 'a.png']);
  assert.deepEqual(copy(a.c.bmentions), rich.mentions);
  assert.equal(c.c.cmdSel.name, 'test');
  assert.equal(c.c.ctext.value, 'arg');
});

test('409 waits for IDB commit when localStorage throws, then cold recovery uses the journal', async () => {
  const state = storage(), p = page(state);
  await p.open();
  await stampedDraft(state);
  const fragment = p.swap();
  await turn();
  state.denyLocal = true;
  state.writes = deferred();
  p.queue('held', rich);
  fragment.resolve(status409);
  await turn();
  assert.deepEqual(p.navigation, []);
  assert.ok(state.started > 1, 'the journal transaction started');
  assert.equal(state.rows.has(cancelKey('A', 'held')), false);
  p.queue('late', { text: 'another cancel' });
  state.writes.resolve();
  await turn();
  assert.deepEqual(p.navigation, ['/s/B?frame=1']);
  assert.deepEqual(copy(state.rows.get(cancelKey('A', 'held')).payload), rich);
  assert.deepEqual(copy(state.rows.get(cancelKey('A', 'late')).payload), { text: 'another cancel' });
  const cold = page(state);
  await cold.open();
  assert.equal(cold.c.ctext.value, 'cancelled [Image #2]\n\nanother cancel\n\nexisting [Image #1]');
});

for (const refusal of ['throw', 'abort', 'timeout']) {
  test(`409 still navigates when localStorage throws and IDB fails by ${refusal}`, async () => {
    const state = storage(), p = page(state);
    const fragment = p.swap();
    await turn();
    state.denyLocal = true;
    state.refusal = refusal;
    if (refusal === 'timeout') state.writes = deferred();
    p.queue('held', rich);
    fragment.resolve(status409);
    await turn();
    if (refusal === 'timeout') {
      assert.deepEqual(p.navigation, []);
      [...p.timers.values()].filter(timer => timer.ms === 1500).forEach(timer => timer.cb());
      await turn();
    }
    assert.deepEqual(p.navigation, ['/s/B?frame=1']);
    assert.equal(p.c.pendingCancelRestores.size, 1);
    assert.doesNotThrow(() => p.events.get('beforeunload')({ preventDefault() {} }));
    assert.doesNotThrow(() => p.events.get('pagehide')());
    state.writes?.resolve();
  });
}

for (const postReset of [false, true]) {
  test(`${postReset ? 'post' : 'pre'}-reset empty-RID abort makes the cancel durable before reload`, async () => {
    const state = storage(), p = page(state);
    await p.open();
    const outgoing = deferred(), saveDraft = p.c.saveDraft;
    p.c.ctext.value = 'origin draft';
    await saveDraft();
    p.c.saveDraft = () => outgoing.promise;
    const fragment = p.swap();
    if (postReset) { outgoing.resolve(true); await turn(); }
    p.queue('held', { text: 'cancelled', images: ['a.png'] });
    const abort = p.c.swapSession({ rid: '' });
    await turn();
    assert.equal(p.c.draftLoaded, !postReset);
    if (!postReset) assert.deepEqual(p.navigation, []);
    outgoing.resolve(true);
    await abort;
    fragment.resolve(status409);
    await turn();
    assert.deepEqual(p.navigation, ['reload']);
    const cold = page(state);
    await cold.open();
    assert.equal(cold.c.ctext.value, 'cancelled\n[Image #1]\n\norigin draft');
    assert.equal(cold.c.imgs[0].ref, 'a.png');
  });
}

test('409 waits for an in-flight cancel response and its IDB commit', async () => {
  const state = storage(), p = page(state);
  await p.open();
  const respond = p.cancel('held'), fragment = p.swap();
  await turn();
  state.denyLocal = true;
  state.writes = deferred();
  fragment.resolve(status409);
  await turn();
  assert.deepEqual(p.navigation, [], 'the unanswered Cancel POST holds replacement');
  respond(rich);
  await turn();
  assert.equal(state.started, 1);
  assert.deepEqual(p.navigation, [], 'the IDB commit also holds replacement');
  state.writes.resolve();
  await turn();
  assert.deepEqual(p.navigation, ['/s/B?frame=1']);
  const cold = page(state);
  await cold.open();
  assert.equal(cold.c.ctext.value, rich.text);
  assert.deepEqual(Array.from(cold.c.imgs, img => img.name), ['held.png']);
});

test('pre-reset abort saves a cancel acknowledged during the outgoing draft write', async () => {
  const state = storage(), p = page(state);
  await p.open();
  p.c.ctext.value = 'outgoing draft';
  await p.c.saveDraft();
  const outgoing = deferred(), respond = p.cancel('held');
  p.c.saveDraft = () => outgoing.promise;
  p.swap();
  const abort = p.c.swapSession({ rid: '' });
  await turn();
  state.denyLocal = true;
  state.writes = deferred();
  respond({ text: 'during save' });
  await turn();
  assert.equal(p.c.draftLoaded, true, 'the abort preempts session reset');
  assert.equal(state.started, 1, 'journal writing starts before the draft write finishes');
  outgoing.resolve(true);
  await turn();
  assert.deepEqual(p.navigation, []);
  state.writes.resolve();
  await abort;
  assert.deepEqual(p.navigation, ['reload']);
  const cold = page(state);
  await cold.open();
  assert.equal(cold.c.ctext.value, 'during save\n\noutgoing draft');
});

test('the shipped shell 4s timer waits for a late acknowledged cancel with localStorage full', async () => {
  const state = storage(), p = page(state);
  await p.open();
  const fragment = p.fragment(), respond = p.cancel('held');
  const host = source('dashboard-shell-host') + source('dashboard-shell-controls'), timers = new Map();
  const ent = { el: { contentWindow: p.c }, f: { rid: 'A', path: '/s/A', hash: '' }, loaded: true };
  let timer = 0;
  const shell = {
    ent, shOn: ent, shFrames: [ent], shCamBtn: null, WsShell: { src: f => f.path },
    shHistoryIndex: () => 0, shRid: () => {},
    shSend: (_ent, type, message) => { assert.equal(type, 'swap'); p.c.swapSession(message); },
    setTimeout(cb, ms) { timers.set(++timer, { cb, ms }); return timer; },
    clearTimeout: id => timers.delete(id)
  };
  shell.window = shell;
  Object.assign(shell, {
    commitOpenMention() {}, boardPopup: null,
    composerVoiceInput: false, voiceInputDismissed: false,
    recomputeVoiceInput() { shell.voiceInput = !shell.voiceInputDismissed && !!shell.composerVoiceInput; }
  });
  vm.createContext(shell);
  // SH_SWAP_MS and the deferred rail-input state shSwapLoad flushes.
  vm.runInContext(between(host, '  var SH_SWAP_MS =', '\n  function shRailFlush(') + '\n' +
    ['shRailFlush', 'shSwapFallback', 'shCamBump', 'shCamSync', 'shSwap', 'shLoadIn', 'shSwapLoad'].map(name => fn(host, name)).join('\n'), shell);
  const target = { rid: 'B', path: '/s/B?frame=1', hash: '' };
  const beforeSwapGen = ent.camGen || 0;
  shell.shSwap(ent, target, false);
  await turn();
  assert.equal(ent.camGen, beforeSwapGen + 1, 'a warm swap invalidates the pinned camera generation');
  state.denyLocal = true;
  state.writes = deferred();
  respond({ text: 'latest' });
  await turn();
  assert.equal(state.started, 1, 'the cancel starts writing while the frame is still live');
  const timeout = timers.get(ent.swapTimer);
  assert.equal(timeout.ms, 4000);
  timeout.cb();
  assert.equal(ent.camGen, beforeSwapGen + 3, 'fallback navigation invalidates the generation before loading');
  await turn();
  assert.deepEqual(p.navigation, []);
  fragment.resolve(status409);
  await turn();
  assert.deepEqual(p.posted, [], 'the shell fallback owns navigation');
  state.writes.resolve();
  await turn();
  assert.deepEqual(p.navigation, [target.path]);
  const cold = page(state);
  await cold.open();
  assert.equal(cold.c.ctext.value, 'latest');
});

for (const backend of ['localStorage', 'IndexedDB']) {
  test(`a receipt survives clearing the composer until ${backend} journal retirement succeeds`, async () => {
    const state = storage(), origin = page(state);
    const useIDB = backend === 'IndexedDB';
    state.denyLocal = useIDB;
    origin.c.queueCancelRestore('A', 'held', { text: 'once' });
    await turn();
    state.denyLocal = false;
    state.refuseLocalRemoval = !useIDB;
    state.refuseIDBRemoval = useIDB;
    const journalHasEntry = () => useIDB ? state.rows.has(cancelKey('A', 'held')) : state.local.has(localCancelKey('A', 'held'));
    const a = page(state);
    await a.open();
    assert.equal(a.c.ctext.value, 'once');
    assert.ok(journalHasEntry());

    a.c.ctext.value = '';
    assert.equal(await a.c.saveDraft(), true);
    await turn();
    assert.deepEqual(copy(a.c.draftStore.load('A').cancelReceipts), ['held']);
    const b = page(state);
    await b.open();
    assert.equal(b.c.ctext.value, '');
    assert.ok(journalHasEntry());

    state.refuseLocalRemoval = state.refuseIDBRemoval = false;
    await b.c.saveDraft();
    await turn();
    assert.equal(journalHasEntry(), false);
    assert.equal(b.c.draftStore.load('A'), null);
    const c = page(state);
    await c.open();
    assert.equal(c.c.ctext.value, '');
  });

  test(`two windows append distinct same-RID cancels to ${backend} without clobbering`, async () => {
    const state = storage(), a = page(state), b = page(state);
    state.denyLocal = backend === 'IndexedDB';
    if (state.denyLocal) {
      state.writes = deferred();
      a.c.queueCancelRestore('A', 'one', { text: 'first' });
      b.c.queueCancelRestore('A', 'two', { text: 'second' });
      await turn();
      assert.equal(state.started, 2);
      state.writes.resolve();
      await turn();
      assert.ok(state.rows.has(cancelKey('A', 'one')));
      assert.ok(state.rows.has(cancelKey('A', 'two')));
    } else {
      state.beforeLocalWrite = () => {
        state.beforeLocalWrite = null;
        b.c.queueCancelRestore('A', 'two', { text: 'second' });
      };
      a.c.queueCancelRestore('A', 'one', { text: 'first' });
      assert.ok(state.local.has(localCancelKey('A', 'one')));
      assert.ok(state.local.has(localCancelKey('A', 'two')));
    }
    const cold = page(state);
    await cold.open();
    assert.deepEqual(cold.c.ctext.value.split('\n\n').sort(), ['first', 'second']);
  });
}

test('an empty-RID abort during 409 journal writing reloads and cancels replacement', async () => {
  const state = storage(), p = page(state);
  await p.open();
  const fragment = p.swap();
  await turn();
  state.denyLocal = true;
  state.writes = deferred();
  p.queue('held', { text: 'cancelled' });
  fragment.resolve(status409);
  await turn();
  assert.deepEqual(copy(p.posted), [['swapped', { ok: false, rid: 'B', reason: 'HTTP 409' }]]);
  assert.deepEqual(p.navigation, []);
  const abort = p.c.swapSession({ rid: '' });
  await turn();
  assert.deepEqual(p.navigation, []);
  state.writes.resolve();
  await abort;
  await turn();
  assert.deepEqual(p.navigation, ['reload']);
  const cold = page(state);
  await cold.open();
  assert.equal(cold.c.ctext.value, 'cancelled');
});

test('previous whole-RID journal entries still replay and retire from both stores', async () => {
  const state = storage(), legacyLocal = 'ws.dashboard.draft-cancel.A', legacyIDB = JSON.stringify(['cancel', 'A']);
  state.local.set(legacyLocal, JSON.stringify({ local: { text: 'local legacy' } }));
  state.rows.set(legacyIDB, { entries: { idb: { text: 'IDB legacy' } } });
  const cold = page(state);
  await cold.open();
  assert.equal(cold.c.ctext.value, 'IDB legacy\n\nlocal legacy');
  assert.equal(state.local.has(legacyLocal), false);
  assert.equal(state.rows.has(legacyIDB), false);
  assert.equal(cold.c.draftStore.load('A').cancelReceipts, undefined);
});

test('only receipts with unretired journal entries remain on a partial deletion', async () => {
  const state = storage();
  state.local.set(localCancelKey('A', 'one'), JSON.stringify({ text: 'removable' }));
  state.local.set(localCancelKey('A', 'two'), JSON.stringify({ text: 'blocked' }));
  const p = page(state), remove = p.c.localStorage.removeItem;
  p.c.localStorage.removeItem = key => {
    if (key === localCancelKey('A', 'two')) throw new Error('SecurityError');
    remove(key);
  };
  await p.open();
  assert.equal(state.local.has(localCancelKey('A', 'one')), false);
  assert.equal(state.local.has(localCancelKey('A', 'two')), true);
  assert.deepEqual(copy(p.c.draftStore.load('A').cancelReceipts), ['two']);
});

for (const winner of ['timeout', 'failure']) {
  test(`shell ${winner} wins competing fallback while body and draft callbacks are held`, async () => {
    const p = page(storage());
    await p.open();
    const fragment = p.fragment(), body = deferred(), entered = deferred();
    const controller = new AbortController();
    p.c.sessionAbort = () => controller;
    const shell = shellFor(p);
    shell.start();
    await turn();
    fragment.resolve({ ok: true, json() { entered.resolve(); return body.promise; } });
    await entered.promise;
    const leave = deferred();
    p.c.prepareCancelLeave = () => leave.promise;
    if (winner === 'timeout') {
      shell.timers[0]();
      assert.equal(controller.signal.aborted, true, 'timeout aborts even during body decoding');
      body.resolve(null);
    } else {
      body.resolve(null);
      await turn();
      assert.equal(controller.signal.aborted, false, 'decoded body no longer owns an active fetch');
      const failure = p.posted.find(([name, m]) => name === 'swapped' && !m.ok);
      assert.ok(failure);
      shell.c.shSwapped(shell.ent, failure[1]);
      assert.equal(await p.c.wsPrepareCancelLeave('B'), false, 'frame retains fallback ownership');
      shell.timers[0]();
    }
    await turn();
    assert.deepEqual(shell.loads, [], 'navigation waits for draft leave barrier');
    leave.resolve();
    await turn();
    assert.deepEqual(shell.loads, ['/s/B?frame=1']);
    shell.timers[0]();
    await turn();
    assert.equal(shell.loads.length, 1);
    assert.equal(p.posted.filter(([name, m]) => name === 'swapped' && m.ok).length, 0);
  });
}

test('superseding swap discards a delayed save and a late decoded body', async () => {
  const p = page(storage());
  await p.open();
  const save = deferred(), fragment = p.fragment(), body = deferred(), entered = deferred();
  p.c.saveDraft = () => save.promise;
  p.c.swapSession({ rid: 'B', path: '/s/B' });
  p.c.saveDraft = () => true;
  p.c.swapSession({ rid: 'C', path: '/s/C' });
  await turn();
  fragment.resolve({ ok: true, json() { entered.resolve(); return body.promise; } });
  await entered.promise;
  const next = p.fragment();
  p.c.swapSession({ rid: 'D', path: '/s/D' });
  await turn();
  save.resolve(true); body.resolve({ v: 1, kind: 'session', boot: { rid: 'C' } });
  await turn();
  assert.deepEqual(p.navigation, []);
  assert.deepEqual(p.posted, []);
  next.resolve(status409);
  await turn();
  assert.deepEqual(p.navigation, ['/s/D']);
  assert.equal(p.posted.length, 1);
  assert.equal(p.posted[0][1].rid, 'D');
});
