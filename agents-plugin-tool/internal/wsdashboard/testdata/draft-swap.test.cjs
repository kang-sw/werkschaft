// Offline VM contract only: no server, browser, executable probe or child process.
// The per-session draft block of dashboard-drafts.js in one renderer that
// swaps sessions in place (A -> B -> C, dashboard-session-swap.js) while a
// recovery or a save still waits on IndexedDB: what lands late for A or B
// goes to its own row and legacy draft, and never restores, settles or
// mixes drafts or deliveries into the session the page shows by then.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const test = require('node:test');

const src = readAssetSource('wsdashboard', 'dashboard-drafts.js');
const start = src.indexOf('  // --- per-session drafts ---');
const end = src.indexOf('  if (draftStore) {\n    ["input"');
assert.ok(start >= 0 && end > start, 'the draft block is found');
const journal = fs.readFileSync(path.join(__dirname, '../assets/dashboard-cancel-journal.js'), 'utf8');
const deliverySource = readAssetSource('wsdashboard', 'dashboard-composer-delivery.js');
const captureClassifier = /  function hasWindowCapture\(.*?\n  \}/s.exec(deliverySource)[0];
const block = fs.readFileSync(path.join(__dirname, '../assets/dashboard-bundles.js'), 'utf8') + '\n' + captureClassifier + '\n' + journal + '\n' + src.slice(start, end);
const railWindow = {};
vm.runInNewContext(readAssetSource('wsdashboard', 'rail.js'), { window: railWindow });
const WsRail = railWindow.WsRail;

// keyedDB is the "drafts" store, one row per session. While gate is set,
// every transaction's read waits on it (a slow IndexedDB).
function keyedDB() {
  const db = { rows: new Map(), gate: null, writes: [] };
  const copy = v => (v === undefined ? undefined : JSON.parse(JSON.stringify(v)));
  db.transaction = () => {
    let pending = null;
    const tx = { error: null, abort() { tx.aborted = true; } };
    tx.objectStore = () => ({
      get(key) {
        const req = {};
        const run = () => setImmediate(() => {
          req.result = copy(db.rows.get(key));
          if (req.onsuccess) req.onsuccess();
          setImmediate(() => {
            if (tx.aborted) { if (tx.onabort) tx.onabort(); return; }
            if (pending) {
              assert.equal(pending.key, key, 'a transaction writes the row it read');
              db.writes.push(key);
              if (pending.del) db.rows.delete(key); else db.rows.set(key, pending.value);
            }
            if (tx.oncomplete) tx.oncomplete();
          });
        });
        if (db.gate) db.gate.then(run); else run();
        return req;
      },
      getAll() { return { result: [] }; },
      put(value, key) { pending = { key, value: copy(value) }; },
      delete(key) { pending = { key, del: true }; },
    });
    return tx;
  };
  return db;
}

// renderer is a framed page showing rid, with the session scope's epoch
// check (dashboard-session-scope.js). restoreDeliveries puts the restored
// deliveries back in the outbox, as the composer does.
function renderer(db, legacy, rid) {
  const ctx = {
    IDBKeyRange: { bound() {} }, Blob, URL, structuredClone, crypto: globalThis.crypto, setTimeout, clearTimeout, console,
    WsRail, railStore: { load: k => (legacy.has(k) ? legacy.get(k) : null), save: (k, v) => { if (v === null) legacy.delete(k); else legacy.set(k, v); return true; } },
    rid, shell: false, mode: 'live', live: false, grid: { inert: false }, doc: {},
    imgs: [], imgSeq: 0, outbox: [], mentions: [], bselections: [], openState: {}, warnings: [], restored: [],
    ctext: { value: '', selectionStart: 0, selectionEnd: 0, setSelectionRange(a, b) { this.selectionStart = a; this.selectionEnd = b; } },
    cchips: null, ccmd: null, cmdSel: null, boardIncarnation: null, IMG_MAX: 8,
    marker: n => '[Image #' + n + ']', markerNums: () => ({}), inlineRows: () => [], inlineEditor: () => null, region: () => null, attachSrc: ref => ref,
    splitSelectionText: text => ({ text, cuts: [], groups: [] }), selectionRanges: r => r,
    liveMention: () => true, grow() {}, paintMentions() {}, renderImgs() {}, setTab() {}, restoreOpen() {},
    insertMarkers() {}, nextNum: () => ++ctx.imgSeq, wsT: k => k, noteWarn(m) { ctx.warnings.push(m); },
    restoreDeliveries(list) {
      list.forEach(m => {
        ctx.restored.push(ctx.rid + ':' + m.id);
        ctx.outbox.push({ recoveryID: m.id, recoveryState: m.state, body: m.body, back: m.back, pics: [], acked: false });
      });
    },
    sessionEpoch: 0,
  };
  ctx.sessionCurrent = () => { const e = ctx.sessionEpoch; return () => e === ctx.sessionEpoch; };
  ctx.window = ctx;
  Object.assign(ctx, {
    commitOpenMention() {}, boardPopup: null,
    composerVoiceInput: false, voiceInputDismissed: false,
    recomputeVoiceInput() { ctx.voiceInput = !ctx.voiceInputDismissed && !!ctx.composerVoiceInput; }
  });
  vm.createContext(ctx);
  vm.runInContext(block, ctx);
  ctx.readDraft = () => ({ text: ctx.ctext.value, lost: [], refs: [],
    selections: [], capsules: [], mentions: [], open: {}, tab: '' });
  return ctx;
}
// swap ends the session the page shows and binds the next, as resetSession
// and bindSession (dashboard-session-reset.js) do for the drafts.
function swap(ctx, rid) {
  ctx.sessionEpoch++;
  vm.runInContext('clearTimeout(draftTimer); draftTimer = null; draftLoaded = false; draftReady = null; draftUnsaved = false;' +
    ' draftLegacy = draftCommitted = draftWrite = draftRetained = null; draftWriteKey = "";' +
    ' draftDeliveryState = new Map(); draftRetainedImages = []; draftKnownImages = new Map(); draftTombstoned = new Set();', ctx);
  ctx.ctext.value = '';
  ctx.outbox = [];
  ctx.rid = rid;
}
const delivery = (id, text) => ({ id, state: 'unknown', body: { text }, back: text, pics: [] });
const legacyKey = rid => 'ws.dashboard.draft.' + rid;
const settle = async () => { for (let i = 0; i < 40; i++) await new Promise(r => setImmediate(r)); };
// held hands out draftDatabase opens that answer only once released.
function held(db) {
  const waiting = [];
  return { open: () => new Promise(r => waiting.push(() => r(db))), release: () => waiting.splice(0).forEach(f => f()) };
}

test('recoveries a swap overtook never restore into the session shown', async () => {
  const db = keyedDB(), legacy = new Map();
  for (const s of ['A', 'B', 'C']) {
    legacy.set(legacyKey(s), JSON.stringify({ text: 'draft of ' + s }));
    db.rows.set(s, { deliveries: { [s.toLowerCase() + '1']: delivery(s.toLowerCase() + '1', 'sent from ' + s) } });
  }
  const page = renderer(db, legacy, 'A'), slow = held(db);
  page.draftDatabase = slow.open;
  page.startDraftRecovery();
  swap(page, 'B');
  page.startDraftRecovery();
  swap(page, 'C');
  page.draftDatabase = () => Promise.resolve(db);
  page.startDraftRecovery();
  await page.draftReady;
  await settle();
  assert.equal(page.ctext.value, 'draft of C');
  assert.deepEqual(page.restored, ['C:c1']);
  assert.equal(page.draftLoaded, true);
  assert.equal(page.grid.inert, false);
  const writes = db.writes.length;
  slow.release();
  await settle();
  assert.equal(page.ctext.value, 'draft of C', 'neither A\'s nor B\'s late recovery restores over C');
  assert.deepEqual(page.restored, ['C:c1'], 'no delivery restores twice or from another session');
  assert.deepEqual([...page.draftDeliveryState.keys()], ['c1']);
  assert.deepEqual(page.outbox.map(m => m.recoveryID), ['c1']);
  assert.equal(page.grid.inert, false, 'a late recovery never makes C inert again');
  assert.equal(db.writes.length, writes, 'a late recovery saves nothing');
  for (const s of ['A', 'B']) assert.equal(JSON.parse(legacy.get(legacyKey(s))).text, 'draft of ' + s, s + '\'s draft is left as it was');
});

test('a save a swap overtook writes only its own row and settles nothing after', async () => {
  const db = keyedDB(), legacy = new Map();
  legacy.set(legacyKey('C'), JSON.stringify({ text: 'draft of C' }));
  const page = renderer(db, legacy, 'A');
  page.draftDB = db;
  page.draftLoaded = true;
  page.ctext.value = 'typed in A';
  page.outbox.push({ recoveryID: 'a1', recoveryState: 'unknown', body: { text: 'sent from A' }, back: 'sent from A', pics: [], acked: false });
  let release;
  db.gate = new Promise(r => { release = r; });
  const saving = page.saveDraft();
  // B opens slowly too; C, shown by the time anything lands, opens at once.
  const slow = held(db);
  swap(page, 'B');
  page.draftDatabase = slow.open;
  page.startDraftRecovery();
  swap(page, 'C');
  db.gate = null;
  page.draftDatabase = () => Promise.resolve(db);
  page.startDraftRecovery();
  await page.draftReady;
  await settle();
  assert.equal(page.ctext.value, 'draft of C');
  release();
  slow.release();
  assert.equal(await saving, true, 'the overtaken save still commits');
  await settle();
  assert.deepEqual(Object.keys(db.rows.get('A').deliveries), ['a1'], 'A\'s delivery is in A\'s row');
  assert.equal(db.rows.get('A').active.draft.text, 'typed in A');
  assert.equal(JSON.parse(legacy.get(legacyKey('A'))).text, 'typed in A', 'A\'s mirror is A\'s legacy draft');
  assert.equal(db.rows.has('B'), false, 'B\'s row is never written');
  assert.equal(legacy.has(legacyKey('B')), false, 'nor B\'s legacy draft');
  assert.equal(db.rows.has('C'), false, 'nor C\'s row with A\'s save');
  assert.equal(JSON.parse(legacy.get(legacyKey('C'))).text, 'draft of C');
  assert.equal(page.ctext.value, 'draft of C', 'C\'s composer keeps C\'s draft');
  assert.deepEqual(page.restored, [], 'no delivery of A or B restores in C');
  assert.equal(page.draftWrite, null);
  assert.equal(page.draftUnsaved, false);
  assert.deepEqual([...page.draftDeliveryState.keys()], [], 'C\'s delivery state is C\'s');
  assert.deepEqual([...page.draftTombstoned], []);
});

test('plain saves wait for the protected gate, then stay out of regular IDB', async () => {
  const db = keyedDB(), legacy = new Map(), page = renderer(db, legacy, 'A');
  page.draftDB = db;
  page.draftLoaded = true;
  page.ctext.value = 'ordinary text';
  let copies = 0;
  page.structuredClone = value => { copies++; return structuredClone(value); };
  let release;
  page.captureDatabase = () => new Promise(resolve => { release = resolve; });
  const saving = page.saveDraft();
  await settle();
  assert.equal(legacy.has(legacyKey('A')), false, 'no mirror before destination gating');
  assert.equal(page.draftUnsaved, true, 'navigation sees the pending save immediately');
  release(null);
  assert.equal(await saving, true);
  assert.equal(JSON.parse(legacy.get(legacyKey('A'))).text, 'ordinary text');
  assert.deepEqual(db.writes, [], 'ordinary text creates no recovery row');
  page.captureDatabase = () => assert.fail('unchanged input must not reopen recovery');
  assert.equal(await page.saveDraft(), true);
  assert.equal(page.draftUnsaved, false);
  assert.equal(copies, 1, 'changed ordinary input snapshots metadata once; unchanged saves copy nothing');
});

test('failed legacy text uses regular IDB and a later ordinary edit clears that row', async () => {
  const db = keyedDB(), legacy = new Map(), page = renderer(db, legacy, 'A');
  page.draftDB = db;
  page.draftLoaded = true;
  page.ctext.value = 'fallback';
  const save = page.railStore.save;
  page.railStore.save = () => false;
  assert.equal(await page.saveDraft(), true);
  assert.equal(db.rows.get('A').active.draft.text, 'fallback');
  assert.equal(legacy.has(legacyKey('A')), false);
  page.railStore.save = save;
  page.ctext.value = 'ordinary edit';
  assert.equal(await page.saveDraft(), true);
  assert.equal(db.rows.has('A'), false, 'the old rich row is retired');
  assert.equal(JSON.parse(legacy.get(legacyKey('A'))).text, 'ordinary edit');
  const writes = db.writes.length;
  assert.equal(await page.saveDraft(), true);
  assert.equal(db.writes.length, writes, 'clean input causes no repeated cleanup');
});

test('IDB unavailable keeps ordinary fallback and fails closed for observed protection', async () => {
  const legacy = new Map(), page = renderer(null, legacy, 'A');
  page.draftLoaded = true;
  page.ctext.value = 'text without IDB';
  assert.equal(await page.saveDraft(), true);
  const save = page.railStore.save;
  page.railStore.save = () => false;
  page.ctext.value = 'unsaved edit';
  assert.equal(await page.saveDraft(), false);
  assert.equal(page.draftUnsaved, true);
  assert.equal(JSON.parse(legacy.get(legacyKey('A'))).text, 'text without IDB');
  page.railStore.save = save;
  page.draftCaptureReadFailed = true;
  assert.equal(await page.saveDraft(), true, 'an ordinary read failure keeps the legacy text fallback');
  page.ctext.value = 'previously protected session edit';
  page.draftCaptureObserved = true;
  assert.equal(await page.saveDraft(), false, 'observed protection cannot be bypassed by the text fallback');
  assert.equal(JSON.parse(legacy.get(legacyKey('A'))).text, 'unsaved edit');
  page.draftCaptureObserved = false;
  page.draftCaptureReadFailed = false;
  assert.equal(await page.saveDraft(), true, 'failed persistence remains retryable');
  assert.equal(JSON.parse(legacy.get(legacyKey('A'))).text, 'previously protected session edit');
});

test('input deduplication belongs to its session even when a swap leaves its key behind', async () => {
  const db = keyedDB(), legacy = new Map(), page = renderer(db, legacy, 'A');
  page.draftDB = db;
  page.draftLoaded = true;
  page.ctext.value = 'same text';
  assert.equal(await page.saveDraft(), true);
  swap(page, 'B');
  page.draftLoaded = true;
  page.ctext.value = 'same text';
  assert.equal(await page.saveDraft(), true);
  assert.equal(JSON.parse(legacy.get(legacyKey('B'))).text, 'same text');
  assert.deepEqual(db.writes, []);
});

// Hold the boot save at its row lock, leaving the recovery read free to finish.
async function recoverForUnload(setup = () => {}) {
  const db = keyedDB(), legacy = new Map(), page = renderer(db, legacy, 'A');
  swap(page, 'B');
  // The older swap helper deliberately leaves the input key behind.
  page.draftCommittedContent = page.draftInputKey = page.draftWriteContent = null;
  page.draftDatabase = async () => db;
  const gate = Promise.withResolvers(), lock = page.captureLock;
  page.captureLock = (row, action) => page.draftLoaded ? gate.promise.then(action) : lock(row, action);
  let unload;
  page.framed = false;
  page.doc.addEventListener = () => {};
  page.addEventListener = (name, fn) => { if (name === 'beforeunload') unload = fn; };
  vm.runInContext(src.slice(end), page);
  setup(page, db, legacy);
  page.startDraftRecovery();
  await page.draftReady;
  return { page, legacy, gate, vetoes() {
    let prevented = false;
    unload({ preventDefault() { prevented = true; } });
    return prevented;
  } };
}

test('empty recovery allows unload during the boot save until the first edit', async () => {
  const { page, gate, vetoes } = await recoverForUnload();
  assert.ok(page.draftWrite && page.draftUnsaved);
  assert.equal(vetoes(), false);
  page.ctext.value = 'x';
  assert.equal(vetoes(), true);
  gate.resolve();
  assert.ok(await page.saveDraft());
  assert.equal(vetoes(), false);
});

test('input already present when recovery starts still vetoes', async () => {
  const { page, gate, vetoes } = await recoverForUnload(page => { page.ctext.value = 'x'; });
  assert.equal(vetoes(), true);
  gate.resolve();
  assert.ok(await page.draftWrite);
});

test('clearing restored text vetoes until the empty draft commits', async () => {
  const { page, legacy, gate, vetoes } = await recoverForUnload((page, db, legacy) => {
    legacy.set(legacyKey(page.rid), JSON.stringify({ ...page.readDraft(), text: 'saved' }));
  });
  assert.equal(page.ctext.value, 'saved');
  page.ctext.value = '';
  assert.equal(vetoes(), true);
  assert.ok(legacy.has(legacyKey(page.rid)));
  gate.resolve();
  assert.ok(await page.saveDraft());
  assert.equal(legacy.has(legacyKey(page.rid)), false);
  assert.equal(vetoes(), false);
});

test('a failed empty boot save vetoes through the retry', async () => {
  const { page, gate, vetoes } = await recoverForUnload();
  gate.reject(new Error('lock failed'));
  assert.equal(await page.draftWrite, false);
  assert.equal(page.draftCommittedContent, null);
  page.captureLock = (row, action) => Promise.resolve().then(action);
  assert.equal(vetoes(), true);
  assert.ok(await page.draftWrite);
  assert.equal(vetoes(), false);
});

function withDraft(fields) {
  return page => {
    const read = page.readDraft;
    page.readDraft = () => ({ ...read(), ...fields });
  };
}

for (const [name, setup] of Object.entries({
  'active row without matching legacy text': (page, db) => {
    db.rows.set(page.rid, { active: { base: 'older', projection: 'other', draft: { text: 'other' }, images: [] } });
  },
  'recovered delivery': (page, db) => {
    db.rows.set(page.rid, { deliveries: { id: delivery('id', 'unsent') } });
    page.restoreDeliveries = () => {}; // Exercise the delivery check independently of outbox.
  },
  'outbox entry': page => { page.outbox.push({ acked: true }); },
  'image without a marker': page => { page.imgs.push({ n: 1, blob: new Blob(['image']) }); },
  'protected row': page => { page.draftCaptureRow = {}; },
  'failed read after observing protection': page => {
    page.draftCaptureReadFailed = page.draftCaptureObserved = true;
  },
  'pending cancel from a prior visit': page => {
    page.pendingCancelRestores.set(page.rid, new Map([['id', { saved: true }]]));
    page.flushCancelRestores = () => {};
  },
  'held exit': page => { page.draftExitHeld = true; },
  'ambiguous recovery': page => { page.draftActiveAmbiguity = {}; },
  selections: withDraft({ selections: [{}] }),
  capsules: withDraft({ capsules: [{}] }),
  mentions: withDraft({ mentions: [{}] }),
  'open details': withDraft({ open: { details: true } }),
  'board tab': withDraft({ tab: 'board' }),
})) {
  test('empty-looking recovery leaves the baseline unset for ' + name, async () => {
    const { page, gate } = await recoverForUnload(setup);
    assert.equal(page.ctext.value, '');
    assert.equal(page.draftCommittedContent, null);
    gate.resolve();
    await page.draftWrite;
  });
}

test('beforeunload vetoes a changed save synchronously and leaves clean input alone', async () => {
  const db = keyedDB(), legacy = new Map(), page = renderer(db, legacy, 'A'), listeners = new Map();
  page.draftDB = db;
  page.draftLoaded = true;
  page.framed = false;
  page.doc.addEventListener = () => {};
  page.addEventListener = (name, fn) => listeners.set(name, fn);
  vm.runInContext(src.slice(end), page);
  await page.saveDraft();
  let vetoes = 0;
  const event = () => ({ preventDefault() { vetoes++; } });
  listeners.get('beforeunload')(event());
  assert.equal(vetoes, 0, 'unchanged clean input does not become unsaved');
  page.ctext.value = 'changed now';
  const dirty = event();
  listeners.get('beforeunload')(dirty);
  assert.equal(vetoes, 1, 'a changed input vetoes navigation before the async gate');
  assert.equal(dirty.returnValue, '');
  await page.draftWrite;
  listeners.get('beforeunload')(event());
  assert.equal(vetoes, 1);
  assert.equal(db.rows.has('A'), false, 'plain bootstrap and edits create no row');
});
