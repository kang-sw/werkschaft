const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const source = name => fs.readFileSync(path.join(__dirname, '../assets', name + '.js'), 'utf8');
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
const cancelKey = row => JSON.stringify(['cancel', row]);
const copy = value => JSON.parse(JSON.stringify(value));

function storage() {
  const local = new Map(), rows = new Map();
  const state = { local, rows, writes: null, refusal: null, started: 0 };
  const db = {
    transaction(name, mode) {
      let writes = [], requests = [], aborted = false;
      const tx = {
        abort() { aborted = true; },
        objectStore: () => ({
          get(key) {
            const req = {};
            requests.push([key, req]);
            return req;
          },
          put(value, key) { writes.push([key, structuredClone(value)]); },
          delete(key) { writes.push([key, undefined]); }
        })
      };
      queueMicrotask(async () => {
        for (const [key, req] of requests) {
          req.result = structuredClone(rows.get(JSON.stringify(key)));
          req.onsuccess?.();
        }
        if (mode === 'readwrite' && writes.length) {
          state.started++;
          if (state.writes) await state.writes.promise;
          if (state.refusal === 'abort') aborted = true;
        }
        if (aborted) { tx.onabort(); return; }
        for (const [key, value] of writes) {
          if (value === undefined) rows.delete(JSON.stringify(key));
          else rows.set(JSON.stringify(key), value);
        }
        tx.oncomplete();
      });
      return tx;
    }
  };
  state.indexedDB = { open() {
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
  const topic = { value: '', dispatchEvent: noop, getAttribute: () => 'board' };
  let epoch = 0, timer = 0;
  const c = {
    rid, mode: 'live', framed: true, shell: false, worktree: '', swapGen: 0, swapReset: false, swapping: false,
    live: false, root: { getAttribute: () => 'session' }, history: { replaceState: noop }, WsShell: { src: m => m.path },
    doc: { addEventListener: noop }, grid: {}, Blob, URL, Event, TextEncoder,
    addEventListener: (name, cb) => events.set(name, cb),
    setTimeout(cb, ms) { timers.set(++timer, { cb, ms }); return timer; },
    clearTimeout: id => timers.delete(id),
    indexedDB: state.indexedDB, crypto: globalThis.crypto,
    localStorage: {
      getItem: k => state.local.get(k) ?? null,
      setItem(k, v) {
        if (state.denyLocal) throw new Error('QuotaExceededError');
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
    async fetch() { return network.get('fragment').promise; },
    post(route, body, done) { network.set(body.id, done); },
    location: { replace: path => navigation.push(path), reload: () => navigation.push('reload') },
    boardIncarnation: null, inlineEditor: () => null, region: name => name === 'board' ? topic : null, openState: {},
    cchips: {}, ccmd: {}, restoreDeliveries: noop,
    IMG_MAX: 16, allNums: () => c.markerNums(c.ctext.value),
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
      imgs: [], imgSeq: 0, outbox: [], bselections: [], mentions: [], bmentions: [], wpicks: [], wconsoles: [],
      closeRequests: [], chips: {}, chipOrder: [], cmdSel: null,
      ctext: { value: '', focus: noop, selectionStart: 0, selectionEnd: 0, setSelectionRange: noop }
    });
  }
  resetComposer();
  c.window = c;
  vm.createContext(c);
  const run = code => vm.runInContext(code, c);
  const dashboard = source('dashboard');
  run(dashboard.slice(dashboard.indexOf('  var store = null;'), dashboard.indexOf('  var STAGE_FILL_KEY')) +
    '\nvar railStore = { load: load, save: save };');
  for (const name of ['rail', 'dashboard-bundles', 'dashboard-composer-references', 'dashboard-composer-restore', 'dashboard-drafts']) run(source(name));
  const swap = source('dashboard-session-swap');
  run(fn(swap, 'swapCapable') + '\n' + fn(swap, 'swapSession'));
  const delivery = source('dashboard-composer-delivery');
  run(delivery.slice(delivery.indexOf('  // Keep successful cancellations'), delivery.indexOf('  function outboxSync(')));
  c.composerInputEpoch = 0;
  return {
    c, events, navigation, posted, timers, topic,
    async open() { c.startDraftRecovery(); await c.draftReady; await turn(); },
    swap() {
      const fragment = deferred();
      network.set('fragment', fragment);
      c.swapSession({ rid: 'B', path: '/s/B?frame=1' });
      return fragment;
    },
    queue(id, result) {
      c.cancelEntry(id, () => assert.fail('unexpected cancel refusal'));
      network.get(id)(true, result);
    }
  };
}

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
  assert.deepEqual(copy(p.posted), [['swapped', { ok: false, rid: 'B' }]]);
  assert.deepEqual(p.navigation, ['/s/B?frame=1']);
  assert.equal(p.c.wsPendingCancelRestores.size, 0);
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
  p.c.wsPendingCancelRestores.set('A', [{ images: ['a.png'], nums: [1], mentions: rich.mentions }]);
  p.c.wsPendingCancelRestores.set('C', [{ command: { name: 'test', args: 'arg' } }]);
  const event = { preventDefault() { assert.fail('a durable unload should not be blocked'); } };
  p.events.get('beforeunload')(event);
  p.events.get('pagehide')();
  assert.equal(p.c.wsPendingCancelRestores.size, 0);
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
  assert.equal(state.rows.has(cancelKey('A')), false);
  p.queue('late', { text: 'another cancel' });
  state.writes.resolve();
  await turn();
  assert.deepEqual(p.navigation, ['/s/B?frame=1']);
  assert.deepEqual(copy(Object.values(state.rows.get(cancelKey('A')).entries)), [rich, { text: 'another cancel' }]);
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
    assert.equal(p.c.wsPendingCancelRestores.size, 1);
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

test('a saved receipt prevents duplicate replay if retiring the journal is refused', async () => {
  const state = storage(), p = page(state);
  await p.open();
  p.c.wsPendingCancelRestores.set('A', [{ text: 'once' }]);
  p.events.get('pagehide')();
  state.refuseLocalRemoval = true;
  const a = page(state);
  await a.open();
  assert.equal(a.c.ctext.value, 'once');
  assert.ok(state.local.has('ws.dashboard.draft-cancel.A'));
  const b = page(state);
  await b.open();
  assert.equal(b.c.ctext.value, 'once');
});
