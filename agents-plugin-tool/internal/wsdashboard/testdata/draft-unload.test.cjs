// Offline VM contract only: node internal/wsdashboard/testdata/draft-unload.test.cjs
// The unload journal of the per-session draft block: what a page that may go
// away writes synchronously to localStorage, and how the next load applies it.
// Pages are VMs over one fake localStorage, one fake Web Locks manager and one
// fake IndexedDB "drafts" store. A page that reloads dies: whatever it still
// had in flight never reaches storage.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const test = require('node:test');
const { readAssetSource } = require('./asset-source.cjs');

const src = readAssetSource('wsdashboard', 'dashboard-drafts.js');
const start = src.indexOf('  // --- per-session drafts ---');
const end = src.indexOf('  if (draftStore) {\n    ["input"');
assert.ok(start >= 0 && end > start, 'the draft block is found');
const asset = name => fs.readFileSync(path.join(__dirname, '../assets', name), 'utf8');
const deliverySource = readAssetSource('wsdashboard', 'dashboard-composer-delivery.js');
const captureClassifier = /  function hasWindowCapture\(.*?\n  \}/s.exec(deliverySource)[0];
// The composer's binary and text attachment code, for the pages that need it.
const attachments = [
  /  var MARKER = .*?\n  function markerNums\(text\) \{.*?\n  \}\n  function attachmentMarkerNums.*?\n  \}/s.exec(asset('dashboard-composer-images.js'))[0],
  /  var textRefs = .*?\n  var TEXT_MARKER = [^\n]*/s.exec(asset('dashboard-composer-textrefs.js'))[0],
  /  function textMarkerNums.*?\n  function insertTextMarker[^\n]*/s.exec(asset('dashboard-composer-textrefs.js'))[0],
  asset('dashboard-composer-binfiles.js'),
].join('\n');
const block = asset('dashboard-bundles.js') + '\n' + captureClassifier + '\n' + asset('dashboard-cancel-journal.js') + '\n' + src.slice(start, end);
const railWindow = {};
vm.runInNewContext(readAssetSource('wsdashboard', 'rail.js'), { window: railWindow });
const WsRail = railWindow.WsRail;

const PREFIX = 'ws.dashboard.draft-unload.';
const DAY = 24 * 60 * 60 * 1000;
const legacyKey = rid => 'ws.dashboard.draft.' + rid;
const liveLock = pageId => 'ws.dashboard.unload-live.' + pageId;
const journalKey = (row, pageId) => PREFIX + encodeURIComponent(row) + ':' + encodeURIComponent(pageId);
const settle = async () => { for (let i = 0; i < 80; i++) await new Promise(r => setImmediate(r)); };

// sharedStorage is one origin's localStorage. quota(key) makes setItem throw;
// failRemove(key) makes removeItem throw.
function sharedStorage() {
  const map = new Map();
  return {
    map, quota: null, failRemove: null,
    get length() { return map.size; },
    key: i => Array.from(map.keys())[i] ?? null,
    getItem(k) { return map.has(k) ? map.get(k) : null; },
    setItem(k, v) {
      if (this.quota && this.quota(k)) { const e = new Error('full'); e.name = 'QuotaExceededError'; throw e; }
      map.set(k, String(v));
    },
    removeItem(k) {
      if (this.failRemove && this.failRemove(k)) throw new Error('blocked');
      map.delete(k);
    },
  };
}

// sharedLocks is the origin's Web Locks manager (exclusive locks only).
function sharedLocks() {
  const held = new Map(), queues = new Map();
  function grant(name, owner, callback) {
    let release;
    held.set(name, { owner, release: () => release() });
    return new Promise((resolve, reject) => {
      let done = false;
      const finish = () => {
        if (done) return false;
        done = true;
        held.delete(name);
        const next = (queues.get(name) || []).shift();
        if (next) next();
        return true;
      };
      release = () => { if (finish()) resolve(); };
      Promise.resolve().then(() => callback({ name })).then(
        value => { if (finish()) resolve(value); },
        error => { if (finish()) reject(error); });
    });
  }
  return {
    held,
    for(owner) {
      return {
        request(name, options, callback) {
          if (typeof options === 'function') { callback = options; options = {}; }
          if (!held.has(name)) return grant(name, owner, callback);
          if (options.ifAvailable) return Promise.resolve().then(() => callback(null));
          return new Promise((resolve, reject) => {
            if (!queues.has(name)) queues.set(name, []);
            queues.get(name).push(() => grant(name, owner, callback).then(resolve, reject));
          });
        },
      };
    },
    // A dead document's locks are released by the browser.
    drop(owner) {
      for (const [name, lock] of Array.from(held)) if (lock.owner === owner) { held.delete(name); const next = (queues.get(name) || []).shift(); if (next) next(); }
    },
  };
}

function keyedDB() {
  const db = { rows: new Map() };
  const copy = v => (v === undefined ? undefined : structuredClone(v));
  db.transaction = () => {
    let pending = null;
    const tx = { error: null, abort() { tx.aborted = true; } };
    tx.objectStore = () => ({
      get(key) {
        const req = {};
        setImmediate(() => {
          req.result = copy(db.rows.get(key));
          if (req.onsuccess) req.onsuccess();
          setImmediate(() => {
            if (tx.aborted) { if (tx.onabort) tx.onabort(); return; }
            if (pending) {
              if (pending.del) db.rows.delete(pending.key); else db.rows.set(pending.key, pending.value);
            }
            if (tx.oncomplete) tx.oncomplete();
          });
        });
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

const env = () => ({ storage: sharedStorage(), locks: sharedLocks(), db: keyedDB() });

// page is one framed dashboard page showing rid. Its composer fields are
// ctext.value plus ctx.fields, which readDraft projects as the dashboard does.
function page(world, { rid = 'session', locks = true, live = false, attachments: withAttachments = false } = {}) {
  const listeners = new Map();
  const on = (type, fn) => { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); };
  const owner = { dead: false };
  const storage = {
    get length() { return world.storage.length; },
    key: i => world.storage.key(i),
    getItem: k => world.storage.getItem(k),
    setItem: (k, v) => { if (!owner.dead) world.storage.setItem(k, v); },
    removeItem: k => { if (!owner.dead) world.storage.removeItem(k); },
  };
  const ctx = {
    IDBKeyRange: { bound() {} }, Blob, URL, TextEncoder, structuredClone, crypto: globalThis.crypto,
    setTimeout, clearTimeout,
    warns: [],
    console: { log() {}, info() {}, debug() {}, error() {}, warn: (...args) => ctx.warns.push(args) },
    WsRail, localStorage: storage,
    railStore: {
      load: k => storage.getItem(k),
      save: (k, v) => { try { if (v === null) storage.removeItem(k); else storage.setItem(k, v); return true; } catch (e) { return false; } },
    },
    navigator: locks ? { locks: world.locks.for(owner) } : {},
    rid, shell: false, mode: 'live', live, framed: true,
    grid: {
      inert: false, tab: 'convo',
      getAttribute(name) { return name === 'data-tab' ? this.tab : null; },
      setAttribute(name, value) { if (name === 'data-tab') this.tab = value; },
    },
    doc: { hidden: false, addEventListener: on },
    addEventListener: on,
    imgs: [], imgSeq: 0, outbox: [], mentions: [], bselections: [], openState: {}, warnings: [], restoredLists: [], restoreOK: true,
    ctext: { value: '', selectionStart: 0, selectionEnd: 0, setSelectionRange(a, b) { this.selectionStart = a; this.selectionEnd = b; } },
    cchips: null, ccmd: null, cmdSel: null, boardIncarnation: null, IMG_MAX: 8,
    marker: n => '[Image #' + n + ']', markerNums: () => ({}), inlineRows: () => [], inlineEditor: () => null,
    region: () => null, attachSrc: ref => ref,
    splitSelectionText: text => ({ text, cuts: [], groups: [] }), selectionRanges: r => r,
    liveMention: () => true, grow() {}, paintMentions() {}, renderImgs() {}, renderChips() {},
    setTab(tab) { ctx.setTabs.push(tab); ctx.grid.setAttribute('data-tab', tab); }, restoreOpen() {},
    deleteMarkers: n => { ctx.ctext.value = ctx.ctext.value.split('[Image #' + n + ']').join('').trim(); },
    insertMarkers() {}, nextNum: () => ++ctx.imgSeq, wsT: k => k, noteWarn(m) { ctx.warnings.push(m); },
    boardBoxes: () => [], writeAnswers() {}, commitOpenMention() {}, boardPopup: null,
    restoreDeliveries(list) {
      list.forEach(m => ctx.outbox.push({ recoveryID: m.id, recoveryState: m.state, body: m.body, back: m.back, pics: [], acked: false }));
    },
    // The composer's held-restore entry point: record what it is handed and
    // append each returned text, as the dashboard's composer does.
    restoreHeld(list) {
      ctx.restoredLists.push(structuredClone(list));
      if (!ctx.restoreOK) return false;
      list.forEach(res => { if (res.text) ctx.ctext.value = ctx.ctext.value ? res.text + '\n\n' + ctx.ctext.value : res.text; });
      return true;
    },
    composerVoiceInput: false, voiceInputDismissed: false,
    recomputeVoiceInput() {},
    sessionEpoch: 0,
    setTabs: [],
    fields: {},
  };
  ctx.sessionCurrent = () => () => true;
  ctx.window = ctx;
  vm.createContext(ctx);
  if (withAttachments) {
    Object.assign(ctx, {
      textFiles: [], holdSync: false, textMarker: n => '[Text #' + n + ']',
      insertAttachmentMarker: mark => { ctx.ctext.value += ' ' + mark; },
    });
    vm.runInContext(attachments, ctx);
  }
  vm.runInContext(block, ctx);
  ctx.readDraft = () => {
    const d = Object.assign({
      text: ctx.ctext.value, capsules: [], selections: [], cmd: null, mentions: [], answers: {}, chips: [],
      bmentions: [], closeRequests: [], wpicks: [], wconsoles: [], refs: [], textRefs: [], lost: [], open: {}, tab: '',
    }, structuredClone(ctx.fields));
    if (withAttachments) {
      ctx.projectDraftFiles(d, [...ctx.textFiles, ...ctx.binFiles]);
      d.lost = Array.from(ctx.imgs, p => p.n);
    }
    return d;
  };
  vm.runInContext(src.slice(end), ctx);

  const fire = (type, event = {}) => (listeners.get(type) || []).forEach(fn => fn(Object.assign({ type, preventDefault() {} }, event)));
  const handle = {
    ctx,
    async load() {
      ctx.draftDatabase = () => Promise.resolve(world.db);
      ctx.startDraftRecovery();
      await ctx.draftReady;
      await settle();
      return handle;
    },
    get text() { return ctx.ctext.value; },
    type(value) { ctx.ctext.value = value; },
    save: () => ctx.saveDraft(),
    pagehide(persisted = false) { fire('pagehide', { persisted }); },
    pageshow(persisted) { fire('pageshow', { persisted }); },
    visibility(hidden) { ctx.doc.hidden = hidden; fire('visibilitychange'); },
    // What a browser fires on a reload, after which the document is gone.
    reload() {
      fire('beforeunload');
      fire('pagehide', { persisted: false });
      ctx.doc.hidden = true;
      fire('visibilitychange');
      handle.die();
    },
    die() {
      owner.dead = true;
      clearTimeout(ctx.draftTimer);
      world.locks.drop(owner);
    },
    // Hold every save at its protected-store gate until released.
    holdSaves() {
      const waiting = [];
      const original = ctx.captureDatabase;
      ctx.captureDatabase = () => new Promise(resolve => waiting.push(() => resolve(null)));
      return () => { ctx.captureDatabase = original; waiting.splice(0).forEach(f => f()); };
    },
  };
  return handle;
}
const boot = (world, options) => page(world, options).load();

const journalKeys = world => Array.from(world.storage.map.keys()).filter(k => k.startsWith(PREFIX));
const entries = world => journalKeys(world).map(k => JSON.parse(world.storage.getItem(k)));
const savedText = (world, rid = 'session') => {
  const raw = world.storage.getItem(legacyKey(rid));
  return raw === null ? '' : JSON.parse(raw).text || '';
};
// landed writes the shared draft directly: another window's, or this page's
// in-flight write, committing.
const landed = (world, draft, rid = 'session') => world.storage.map.set(legacyKey(rid), JSON.stringify(draft));
function plant(world, draft, { pageId = 'deadpage', seq = 1, at = Date.now(), row = 'session', base = '', inFlight = [] } = {}) {
  const id = 'unload:' + pageId + ':' + seq;
  world.storage.map.set(journalKey(row, pageId), JSON.stringify({ v: 1, row, id, pageId, at, draft, base, inFlight }));
  return id;
}
function normalize(p, draft) {
  assert.equal(typeof p.ctx.draftUnloadNormalized, 'function', 'draftUnloadNormalized is not implemented');
  return p.ctx.draftUnloadNormalized(draft);
}
const onlyEntry = (world, message) => {
  const all = entries(world);
  assert.equal(all.length, 1, message || 'one unload entry is written');
  return all[0];
};

test('normalization ignores view state and treats sparse and full drafts alike', async () => {
  const p = await boot(env());
  const sparse = { text: 'hello' };
  const full = p.ctx.readDraft();
  Object.assign(full, { text: 'hello', sel: [1, 2], stamp: 's', open: { x: true }, tab: 'board', cancelReceipts: ['c1'], captureTransfer: { id: 't' }, voiceInput: false, boardIncarnation: null, txtSeq: 3, binSeq: 4 });
  assert.equal(normalize(p, full), normalize(p, sparse));
  assert.notEqual(normalize(p, { text: 'hello!' }), normalize(p, sparse));
  assert.notEqual(normalize(p, { text: 'hello', chips: [{ id: 'c' }] }), normalize(p, sparse));
  assert.equal(normalize(p, p.ctx.readDraft()), '');
  assert.equal(normalize(p, { open: { x: true }, tab: 'board', stamp: 's', sel: [0, 0] }), '');
});

test('a reload before any save commits keeps the typed text', async () => {
  const world = env(), a = await boot(world);
  a.holdSaves();
  a.type('typed just now');
  a.reload();
  const entry = onlyEntry(world);
  assert.equal(entry.v, 1);
  assert.equal(entry.row, 'session');
  assert.equal(entry.draft.text, 'typed just now');
  assert.equal(entry.id.startsWith('unload:' + entry.pageId + ':'), true);
  assert.equal(journalKeys(world)[0], journalKey('session', entry.pageId));
  const b = await boot(world);
  assert.equal(b.text, 'typed just now');
  assert.equal(savedText(world), 'typed just now', 'the entry is committed as the draft');
  assert.deepEqual(journalKeys(world), [], 'a committed entry is removed');
});

test('a replacement unload entry restores conversation after a saved board draft', async () => {
  for (const replacementTab of ['convo', 'board']) {
    const world = env();
    const replayed = page(world, { live: true });
    replayed.ctx.restoreDraft({ text: 'saved', tab: 'board' });
    assert.equal(replayed.ctx.grid.getAttribute('data-tab'), 'board', 'the saved board draft selects the board');

    replayed.ctx.unloadApplyReplacement({ text: 'replacement', tab: replacementTab }, {
      images: [], mine: null, textFiles: [], textMine: null,
    });
    assert.deepEqual(replayed.ctx.setTabs, ['board', replacementTab], 'replay restores the replacement tab');
    assert.equal(replayed.ctx.grid.getAttribute('data-tab'), replacementTab);
  }
});

for (const [name, gate, lift] of [
  ['before the draft is loaded', c => { c.draftLoaded = false; }, c => { c.draftLoaded = true; }],
  ['while restoring', c => { c.restoring = true; }, c => { c.restoring = false; }],
  ['once detached', c => { c.draftDetached = true; }, c => { c.draftDetached = false; }],
  ['during a recovery action', c => { c.draftRecoveryAction = true; }, c => { c.draftRecoveryAction = false; }],
]) {
  test('no entry is written ' + name, async () => {
    const world = env(), a = await boot(world);
    a.holdSaves();
    a.type('gated');
    gate(a.ctx);
    a.pagehide();
    assert.deepEqual(journalKeys(world), []);
    lift(a.ctx);
    a.pagehide();
    onlyEntry(world, 'the same page writes once the gate lifts');
  });
}

test('no entry while a delivery awaits its first durable commit', async () => {
  const world = env(), a = await boot(world);
  a.type('message on its way');
  await a.save();
  const release = a.holdSaves();
  // sendMessageNow: composer cleared, delivery queued, persistOutbox not yet committed.
  const delivery = { id: 'e1', recoveryID: 'm1', recoveryState: 'queued', body: { text: 'message on its way' }, back: { text: 'message on its way' }, pics: [], acked: false };
  a.type('');
  a.ctx.outbox.push(delivery);
  a.reload();
  assert.deepEqual(journalKeys(world), [], 'an empty entry would wipe the draft and lose the message');
  release();
  await settle();
  const b = await boot(world);
  const recovered = b.ctx.outbox.some(m => m.body && m.body.text === 'message on its way');
  assert.ok(b.text === 'message on its way' || recovered, 'the text survives as a draft or a delivery');

  // A committed delivery no longer gates the journal.
  b.ctx.outbox.splice(0, b.ctx.outbox.length, Object.assign({}, delivery, { acked: false, recoveryCommitted: true }));
  b.holdSaves();
  b.type('typed after the commit');
  b.pagehide();
  onlyEntry(world);
});

test('unchanged content writes nothing, so another window\'s send stays sent', async () => {
  const world = env();
  landed(world, { text: 'shared' });
  const a = await boot(world), b = await boot(world);
  assert.equal(a.text, 'shared');
  // Positive control: an edit is journaled; undoing it removes the entry.
  a.holdSaves();
  a.type('shared, edited');
  a.pagehide();
  onlyEntry(world);
  a.die();
  world.storage.map.delete(journalKeys(world)[0]);
  const c = await boot(world);
  b.type('');
  assert.equal(await b.save(), true);
  c.reload();
  assert.deepEqual(journalKeys(world), []);
  assert.equal((await boot(world)).text, '');
});

test('a genuine clear writes an empty entry that empties the composer', async () => {
  const world = env();
  landed(world, { text: 'saved' });
  const a = await boot(world);
  a.holdSaves();
  a.type('');
  a.reload();
  const entry = onlyEntry(world);
  assert.equal(entry.draft.text, '');
  assert.equal(entry.base, normalize(a, { text: 'saved' }));
  const b = await boot(world);
  assert.equal(b.text, '');
  assert.equal(savedText(world), '');
  assert.deepEqual(journalKeys(world), []);
});

test('a clear made while a save is in flight survives that save landing', async () => {
  const world = env(), a = await boot(world);
  a.holdSaves();
  a.type('typed');
  a.save();
  await settle();
  a.type('');
  a.reload();
  const entry = onlyEntry(world);
  assert.equal(entry.draft.text, '');
  assert.equal(entry.base, '');
  assert.deepEqual(entry.inFlight, [normalize(a, { text: 'typed' })]);
  landed(world, { text: 'typed' });
  const b = await boot(world);
  assert.equal(b.text, '', 'the in-flight match is checked before entry == base');
  assert.equal(savedText(world), '');
});

test('commit keeps a matching own entry until the save succeeds', async () => {
  const world = env(), a = await boot(world);
  const release = a.holdSaves();
  a.type('kept');
  a.visibility(true);
  onlyEntry(world);
  a.save();
  onlyEntry(world, 'entering a commit of the same content keeps the entry');
  release();
  await settle();
  assert.equal(savedText(world), 'kept');
  assert.deepEqual(journalKeys(world), [], 'the successful commit removes it');
});

test('commit removes a differing own entry synchronously', async () => {
  const world = env(), a = await boot(world);
  a.holdSaves();
  a.type('typed');
  a.visibility(true);
  onlyEntry(world);
  a.visibility(false);
  a.type('');
  a.save();
  assert.deepEqual(journalKeys(world), [], 'removed before any await');
  a.die();
  assert.equal((await boot(world)).text, '');
});

test('discarding the session removes the own entry synchronously', async () => {
  const world = env(), a = await boot(world);
  a.holdSaves();
  a.type('discarded');
  a.visibility(true);
  onlyEntry(world);
  a.ctx.wsFinishSessionLeave();
  assert.deepEqual(journalKeys(world), []);
});

test('wsSaveSessionDraft journals before the frame may be dropped', async () => {
  const world = env(), a = await boot(world);
  a.holdSaves();
  a.type('switching away');
  a.ctx.wsSaveSessionDraft();
  assert.equal(onlyEntry(world).draft.text, 'switching away');
});

test('a concurrent save merges the entry through every restore field', async () => {
  const world = env();
  landed(world, { text: 'from the other window' });
  const at = Date.now() - 1000;
  const chips = [{ id: 'chip-1', note: 'chip note' }];
  const draft = {
    text: 'unsaved here', chips, closeRequests: [{ topic: 'review', reason: 'done' }],
    bmentions: [{ topic: 'review', text: 'entry' }], wpicks: [{ selector: '#a', text: 'a' }],
    wconsoles: [{ url: 'http://x', lines: ['l'] }],
    refs: [{ id: 'ref:one.png', ref: 'one.png', name: 'one.png', n: 1 }],
    textRefs: [{ n: 1, body: 'referenced body' }],
    lost: [3], cmd: { name: 'go', args: 'now' },
    answers: { 't:review': { note: 'topic note' }, 'item-1': { note: 'item note' } },
    voiceInput: true,
  };
  const id = plant(world, draft);
  const a = page(world);
  const written = [];
  Object.assign(a.ctx, {
    serializeTextRefs: (text, list) => text + ' <' + list.map(r => r.body).join(',') + '>',
    boardBoxes: () => ['box'],
    writeAnswers: (box, answers) => written.push(structuredClone(answers)),
  });
  await a.load();
  assert.equal(a.ctx.restoredLists.length, 1, 'the entry merges once through restoreHeld');
  const list = a.ctx.restoredLists[0];
  const back = list.find(item => !item.command);
  assert.equal(back.text, 'unsaved here <referenced body>');
  assert.equal(back.fromOutbox, true);
  assert.equal(back.sentAt >= at, true);
  assert.deepEqual(back.chips, chips);
  assert.deepEqual(back.closeRequests, draft.closeRequests);
  assert.deepEqual(back.mentions, draft.bmentions);
  assert.deepEqual(back.picks, draft.wpicks);
  assert.deepEqual(back.consoles, draft.wconsoles);
  assert.deepEqual(back.images, ['one.png']);
  assert.deepEqual(back.nums, [1]);
  assert.equal(back.voiceInput, true);
  assert.deepEqual(back.noteEntries.map(n => [n.key, n.note]), [['topic:review', 'topic note']]);
  assert.deepEqual(list.filter(item => item.command).map(item => item.command), [draft.cmd], 'the command travels beside the text');
  assert.equal(written.some(answers => 't:review' in answers), false, 'a topic note is never written twice');
  assert.deepEqual(written, [{ 'item-1': { note: 'item note' } }]);
  assert.match(a.text, /from the other window/);
  assert.match(a.text, /unsaved here/);
  assert.match(a.text, /\[item-1\] item note/, 'a note no board row took stays as text');
  assert.ok(a.ctx.warnings.includes('js.draft.imgslost'), 'the image without a server ref is reported');
  assert.match(savedText(world), /unsaved here/);
  assert.deepEqual(journalKeys(world), []);
  assert.ok(id);
});

test('staged topic actions survive a reload only on the board they were staged on', async () => {
  const staged = [{ kind: 'topic_rubber_stamp', topic: 'review', on: true, title: 'Review' }];
  const outcome = async (token, now) => {
    const world = env(), a = await boot(world);
    a.ctx.fields = { stagedActions: staged, boardIncarnation: token };
    a.reload();
    assert.deepEqual(onlyEntry(world).draft.stagedActions, staged, 'an action alone is unsaved work');
    const b = page(world), taken = [];
    Object.assign(b.ctx, { boardIncarnation: now, cchips: {}, chips: {}, chipOrder: [], bmentions: [], closeRequests: [], stagedActions: [],
      wpicks: [], wconsoles: [], syncChips() {}, validMentions: () => [], validPicks: () => [], validConsoles: () => [],
      validCloseRequests: () => [], validStagedActions: list => { taken.push(structuredClone(list || [])); return list || []; } });
    await b.load();
    assert.ok(taken.length, 'the restore reached the staged actions');
    return structuredClone(b.ctx.stagedActions);
  };
  assert.deepEqual(await outcome('board-1', 'board-1'), staged);
  assert.deepEqual(await outcome('', ''), staged, 'an empty token names a board');
  assert.deepEqual(await outcome('board-1', 'board-2'), []);
  assert.deepEqual(await outcome(null, 'board-1'), [], 'a draft naming no board has no claim');
});

test('a concurrent save hands staged actions and their board to restoreHeld', async () => {
  const world = env();
  landed(world, { text: 'from the other window' });
  const stagedActions = [{ kind: 'topic_rubber_stamp', topic: 'review', on: false, title: 'Review' }];
  plant(world, { text: '', stagedActions, boardIncarnation: 'board-1' });
  const a = page(world);
  a.ctx.boardIncarnation = 'board-1';
  await a.load();
  const back = a.ctx.restoredLists.flat().find(item => item.stagedActions && item.stagedActions.length);
  assert.deepEqual(back.stagedActions, stagedActions);
  assert.equal(back.boardIncarnation, 'board-1');
});

test('a draft from a page without staged actions equals one with none', async () => {
  const a = await boot(env());
  assert.equal(normalize(a, { text: 'same' }), normalize(a, { text: 'same', stagedActions: [] }));
  assert.notEqual(normalize(a, { text: 'same' }),
    normalize(a, { text: 'same', stagedActions: [{ kind: 'topic_rubber_stamp', topic: 'review', on: true }] }));
});

test('a merge keeps inline capsules and selections', async () => {
  const world = env();
  landed(world, { text: 'other' });
  const capsules = [{ start: 0, end: 4, kind: 'mention' }];
  const selections = [{ key: 'sel-1', comment: 'memo', mentions: [], images: [] }];
  plant(world, { text: 'mine', capsules, selections });
  const a = page(world);
  a.ctx.WsCapsules = { stripMarkers: (text, ranges) => ({ text, capsules: ranges, ranges }) };
  await a.load();
  assert.equal(a.ctx.restoredLists.length, 1);
  assert.deepEqual(a.ctx.restoredLists[0][0].inline, { text: 'mine', capsules, selections });
});

test('a merge the composer cannot take keeps the entry', async () => {
  const world = env();
  landed(world, { text: 'other' });
  plant(world, { text: 'mine' });
  const a = page(world);
  a.ctx.restoreOK = false;
  await a.load();
  assert.equal(a.ctx.restoredLists.length, 1, 'the merge was attempted');
  assert.equal(journalKeys(world).length, 1);
  assert.equal(savedText(world), 'other');
});

test('the entry replacing the draft keeps lost images only while the entry names them', async () => {
  for (const [lost, expected] of [[[1], ['kept.png']], [[], []]]) {
    const world = env(), base = { text: 'base', lost: [1] };
    landed(world, base);
    world.db.rows.set('session', { active: { draft: base, images: [{ id: 'i1', n: 1, name: 'kept.png', ref: '', blob: new Blob(['png'], { type: 'image/png' }) }] } });
    const probe = await boot(env());
    plant(world, { text: lost.length ? 'edited [Image #1]' : 'edited', lost }, { base: normalize(probe, base) });
    const a = await boot(world);
    assert.match(a.text, /edited/);
    assert.deepEqual(Array.from(a.ctx.imgs, p => p.name), expected, 'a removed attachment is never put back');
  }
});

test('an entry equal to the saved draft or to its base is dropped untouched', async () => {
  const world = env();
  landed(world, { text: 'saved' });
  const probe = await boot(env());
  plant(world, { text: 'saved' }, { pageId: 'same' });
  plant(world, { text: 'old' }, { pageId: 'stale', base: normalize(probe, { text: 'old' }) });
  const a = await boot(world);
  assert.equal(a.text, 'saved');
  assert.equal(a.ctx.restoredLists.length, 0);
  assert.deepEqual(journalKeys(world), []);
});

test('a live page\'s entry is skipped until the page goes away', async () => {
  const world = env(), a = await boot(world);
  const liveNames = Array.from(world.locks.held.keys()).filter(name => name.startsWith(liveLock('')));
  assert.equal(liveNames.length, 1, 'a live page holds its lock');
  const pageId = liveNames[0].slice(liveLock('').length);
  // The entry a hidden page leaves while it stays alive.
  plant(world, { text: 'still alive' }, { pageId });
  const b = await boot(world);
  assert.equal(b.text, '');
  onlyEntry(world, 'the live page keeps its entry');
  b.die();

  a.pagehide(true);
  await settle();
  assert.equal(world.locks.held.has(liveLock(pageId)), false, 'pagehide releases the lock');
  a.pageshow(true);
  await settle();
  assert.ok(world.locks.held.has(liveLock(pageId)), 'a restored page takes it again');
  plant(world, { text: 'still alive' }, { pageId, seq: 1000 });
  const c = await boot(world);
  assert.equal(c.text, '');
  c.die();

  a.die();
  assert.equal((await boot(world)).text, 'still alive');
  assert.deepEqual(journalKeys(world), []);
});

test('without Web Locks an entry applies, once, by its receipt', async () => {
  const world = env();
  const id = plant(world, { text: 'no locks' });
  const a = await boot(world, { locks: false });
  assert.equal(a.text, 'no locks');
  assert.deepEqual(journalKeys(world), []);
  a.type('');
  await a.save();
  assert.ok(id);
  assert.equal((await boot(world, { locks: false })).text, '');
});

test('two pages reopening a dead page\'s entry apply it at most once', async () => {
  const world = env();
  plant(world, { text: 'once' });
  const a = page(world), b = page(world);
  await Promise.all([a.load(), b.load()]);
  assert.equal(savedText(world), 'once', 'neither page overwrites the other\'s commit');
  assert.equal(a.ctx.restoredLists.length + b.ctx.restoredLists.length, 0, 'no self-merge');
  for (const p of [a, b]) assert.equal(p.text, 'once');
  assert.deepEqual(journalKeys(world), []);
});

test('a failed removal keeps the receipt so the entry is not applied again', async () => {
  const world = env();
  world.storage.failRemove = k => k.startsWith(PREFIX);
  const id = plant(world, { text: 'applied once' });
  const a = await boot(world);
  assert.equal(a.text, 'applied once');
  assert.equal(journalKeys(world).length, 1);
  assert.ok((JSON.parse(world.storage.getItem(legacyKey('session'))).cancelReceipts || []).includes(id),
    'the receipt stays while the key remains');
  a.type('');
  await a.save();
  a.die();
  assert.equal((await boot(world)).text, '');
});

const captureGates = [
  ['a window capture in the editor', c => { c.hasWindowCapture = () => true; }],
  ['a protected draft', c => { c.draftCaptureProtected = true; }],
  ['a capture row', c => { c.draftCaptureRow = { handoff: 'done' }; }],
  ['an ambiguous active version', c => { c.draftActiveAmbiguity = {}; }],
  ['a held exit', c => { c.draftExitHeld = true; }],
  ['a recovery action', c => { c.draftRecoveryAction = true; }],
  ['a pending protected cancel', c => vm.runInContext('pendingCancelRestores.set(rid, new Map([["c1", { payload: { windowCaptureCancelGroup: true }, saved: true }]]))', c)],
  ['an observed capture read failure', c => { c.draftCaptureReadFailed = c.draftCaptureObserved = true; }],
];
for (const [name, gate] of captureGates) {
  test('capture gate: ' + name + ' writes nothing and removes the own entry', async () => {
    const world = env(), a = await boot(world);
    a.holdSaves();
    a.type('plain text');
    a.visibility(true);
    onlyEntry(world, 'ungated control');
    gate(a.ctx);
    a.type('plain text, then protected');
    a.pagehide();
    assert.deepEqual(journalKeys(world), []);
  });
}

test('an observed capture read failure leaves entries unapplied on load', async () => {
  const world = env();
  plant(world, { text: 'must wait' });
  const a = page(world);
  a.ctx.captureDatabase = () => { a.ctx.draftCaptureObserved = true; return Promise.reject(new Error('capture store broken')); };
  await a.load();
  assert.equal(a.text, '');
  assert.equal(journalKeys(world).length, 1);
  // Positive control: the same entry applies once the store reads.
  a.die();
  assert.equal((await boot(world)).text, 'must wait');
});

test('entries are capped per origin, oldest first, and expire after seven days', async () => {
  const world = env(), now = Date.now();
  for (let i = 0; i < 60; i++) plant(world, { text: 'orphan ' + i }, { row: 'other-' + i, pageId: 'p' + i, at: now - 1000 * (60 - i) });
  plant(world, { text: 'expired' }, { row: 'old', pageId: 'old', at: now - 8 * DAY });
  const a = await boot(world);
  assert.equal(journalKeys(world).includes(journalKey('old', 'old')), false, 'the expired entry is pruned');
  a.holdSaves();
  a.type('newest');
  a.pagehide();
  assert.equal(journalKeys(world).length, 50);
  assert.ok(entries(world).some(e => e.draft.text === 'newest'));
  assert.equal(journalKeys(world).includes(journalKey('other-0', 'p0')), false, 'the oldest is evicted');
  assert.equal(journalKeys(world).includes(journalKey('other-59', 'p59')), true);
});

test('a full or blocked localStorage fails open with a diagnostic', async () => {
  const world = env(), a = await boot(world);
  world.storage.quota = k => k.startsWith(PREFIX);
  a.type('no room for the journal');
  assert.doesNotThrow(() => a.pagehide());
  await settle();
  assert.deepEqual(journalKeys(world), []);
  assert.equal(savedText(world), 'no room for the journal', 'the normal save is unaffected');
  const diagnosed = p => p.ctx.warns.some(args => args[0] === '[ws-draft] unload journal write failed:');
  assert.ok(diagnosed(a), 'the failure is diagnosed');

  const b = await boot(env());
  Object.defineProperty(b.ctx, 'localStorage', { get() { throw Object.assign(new Error('denied'), { name: 'SecurityError' }); } });
  b.type('storage denied');
  assert.doesNotThrow(() => b.pagehide());
  assert.ok(diagnosed(b));
});

const captureRow = { kind: 'capture', start: 0, end: 0, payload: { capture: { card: 'window', note: 'capture-private-note' } } };

test('a capture commit in flight gates the journal after the capture is removed', async () => {
  const world = env(), a = await boot(world);
  const release = a.holdSaves();
  a.type('plain note');
  a.ctx.fields = { capsules: [captureRow] };
  const commit = a.save();
  await settle();
  a.ctx.fields = {};
  const own = journalKey('session', a.ctx.draftPageID);
  plant(world, { text: 'prior own entry' }, { pageId: a.ctx.draftPageID });
  assert.equal(a.ctx.writeUnloadJournal(), false);
  assert.equal(world.storage.getItem(own), null, 'the prior own entry is cleared');
  assert.equal(JSON.stringify(Array.from(world.storage.map)).includes('capture-private-note'), false);
  release();
  await commit;
  await settle();
  assert.equal(a.ctx.writeUnloadJournal(), true, 'a settled commit no longer gates');
  assert.deepEqual(onlyEntry(world).inFlight, []);
});

test('a commit that finds a protected row gates the journal while in flight', async () => {
  const world = env(), a = await boot(world);
  a.ctx.draftCommitPrepareStore = s => { s.protectedMeta = {}; return Promise.resolve(); };
  a.ctx.captureMapParts = (record, map) => map({});
  a.ctx.captureImageDigest = () => new Promise(() => {});
  a.type('plain edit');
  a.save();
  await settle();
  assert.equal(a.ctx.writeUnloadJournal(), false);
  assert.deepEqual(journalKeys(world), []);
});

test('a replacement keeps another window\'s images and files and drops the ones the draft removed', async () => {
  const world = env(), probe = await boot(env());
  const draft = { text: 'base [Image #1] [Text #1]', lost: [1], lostTextFiles: [1], lostBinFiles: [] };
  landed(world, draft);
  const image = (id, n, name) => ({ id, n, name, ref: '', blob: new Blob([name], { type: 'image/png' }) });
  const file = (id, n, name, binary) => Object.assign({ id, n, name, ref: '', bytes: name.length, blob: new Blob([name]) }, binary ? { binary: true } : { lines: 1 });
  world.db.rows.set('session', { active: {
    base: JSON.stringify(draft), draft,
    images: [image('i1', 1, 'removed.png'), image('i2', 2, 'foreign.png')],
    textFiles: [file('t1', 1, 'removed.txt'), file('t2', 2, 'foreign.txt'), file('b1', 1, 'foreign.bin', true)],
    mine: ['i1'], textMine: ['t1'],
  } });
  plant(world, { text: 'edited', lost: [], lostTextFiles: [], lostBinFiles: [] }, { base: normalize(probe, draft) });
  const a = page(world, { attachments: true });
  await a.load();
  assert.match(a.text, /edited/);
  assert.equal(a.ctx.restoredLists.length, 0, 'the entry replaces the draft');
  assert.deepEqual(Array.from(a.ctx.imgs, p => p.name), ['foreign.png']);
  assert.deepEqual(Array.from(a.ctx.textFiles, p => p.name), ['foreign.txt']);
  assert.deepEqual(Array.from(a.ctx.binFiles, p => p.name), ['foreign.bin']);
  const row = world.db.rows.get('session');
  assert.deepEqual(row.active.images.map(p => p.id), ['i2']);
  assert.deepEqual(row.active.textFiles.map(p => p.id).sort(), ['b1', 't2']);
  for (const id of ['i2', 't2', 'b1']) assert.equal(row.removed.includes(id), false, id + ' is not tombstoned');
  for (const id of ['i1', 't1']) assert.equal(row.removed.includes(id), true, id + ' is tombstoned');
  assert.deepEqual(journalKeys(world), []);
});

test('a replacement numbers attachments past paused deliveries', async () => {
  const a = await boot(env(), { attachments: true });
  a.ctx.outbox.push({ paused: true, pics: [{ n: 7 }], tfiles: [{ n: 4 }, { n: 9, binary: true }] });
  a.ctx.unloadApplyReplacement({ text: 'replacement' }, { images: [], mine: null, textFiles: [], textMine: null });
  assert.ok(a.ctx.imgSeq >= 7, 'image ' + a.ctx.imgSeq);
  assert.ok(a.ctx.txtSeq >= 4, 'text ' + a.ctx.txtSeq);
  assert.ok(a.ctx.binSeq >= 9, 'binary ' + a.ctx.binSeq);
});

test('a failed replayed save keeps the entry and a retry applies it once', async () => {
  const world = env();
  landed(world, { text: 'other' });
  const id = plant(world, { text: 'mine' });
  const a = page(world);
  const transaction = a.ctx.draftTransaction;
  let broken = true;
  a.ctx.draftTransaction = (write, ...rest) => write && broken ? Promise.reject(new Error('quota')) : transaction(write, ...rest);
  world.storage.quota = k => broken && k === legacyKey('session');
  await a.load();
  assert.equal(a.ctx.restoredLists.length, 1, 'the merge was attempted');
  assert.equal(savedText(world), 'other');
  assert.equal(journalKeys(world).length, 1);
  assert.ok(a.ctx.draftCancelReceipts.includes(id));
  broken = false;
  assert.equal(await a.save(), true);
  assert.match(savedText(world), /mine/);
  assert.ok(JSON.parse(world.storage.getItem(legacyKey('session'))).cancelReceipts.includes(id));
  a.die();
  const b = await boot(world);
  assert.equal(b.text.split('mine').length, 2, 'the entry is not merged twice');
  assert.equal(b.ctx.restoredLists.length, 0);
  assert.deepEqual(journalKeys(world), []);
});

test('a merge with inline content keeps board mentions, picks and consoles', async () => {
  const world = env();
  landed(world, { text: 'other' });
  const draft = {
    text: 'mine', capsules: [{ start: 0, end: 4, kind: 'mention' }],
    selections: [{ key: 'sel-1', comment: 'memo', mentions: [], images: [] }],
    bmentions: [{ topic: 'review', text: 'entry' }], wpicks: [{ selector: '#a', text: 'a' }],
    wconsoles: [{ url: 'http://x', lines: ['l'] }],
  };
  plant(world, draft);
  const a = page(world);
  a.ctx.WsCapsules = { stripMarkers: (text, ranges) => ({ text, capsules: ranges, ranges }) };
  await a.load();
  assert.equal(a.ctx.restoredLists.length, 1);
  const list = a.ctx.restoredLists[0];
  assert.equal(list.length, 2);
  assert.deepEqual(list[1].mentions, draft.bmentions);
  assert.deepEqual(list[1].picks, draft.wpicks);
  assert.deepEqual(list[1].consoles, draft.wconsoles);
});

test('a committed delivery stops gating the journal', async () => {
  const world = env(), a = await boot(world);
  a.ctx.outbox.push({ id: 'e1', recoveryID: 'm1', recoveryState: 'queued', body: { text: 'sent' }, back: { text: 'sent' }, pics: [], acked: false });
  assert.equal(a.ctx.writeUnloadJournal(), false);
  assert.equal(await a.save(), true);
  assert.equal(a.ctx.outbox[0].recoveryCommitted, true);
  a.type('typed after the commit');
  assert.equal(a.ctx.writeUnloadJournal(), true);
  assert.equal(onlyEntry(world).draft.text, 'typed after the commit');
});

const windowCapsule = { capsules: [captureRow] };
const flattenedCapture = 'Window capture v1 (10x10 at 0,0 css px) [raster omitted: image removed]\n' +
  'Note (JSON): "capture-private-note"\n' +
  'Context (JSON): {"v":1,"source":"main","hits":[],"nodes":[],"partial":false,"truncated":false}\n' +
  'End window capture v1';
const stored = world => JSON.stringify(Array.from(world.storage.map));

test('a completed-transfer commit settles the capture-free snapshot as the base', async () => {
  const world = env(), a = await boot(world);
  a.ctx.ctext.wsc = { restore: capsules => { a.ctx.fields = { capsules }; } };
  a.ctx.draftCaptureModule = {
    removeCaptureVersions: d => Object.assign({}, d, { capsules: [] }),
    captureKeys: () => [],
  };
  // What the completed-transfer branch leaves: no protected row, and the
  // removed capture stripped from this editor's snapshot.
  a.ctx.draftCommitPrepareStore = s => {
    s.removedForWrite.add('capture-1');
    s.ownSnapshot = a.ctx.draftCaptureModule.removeCaptureVersions(s.ownSnapshot);
    s.d = structuredClone(s.ownSnapshot);
    s.projection = s.written = a.ctx.draftProjection(s.d);
    s.mirror = Object.assign({}, s.d, { stamp: s.stamp });
    return Promise.resolve();
  };
  a.type('plain note');
  a.ctx.fields = structuredClone(windowCapsule);
  assert.equal(await a.save(), true);
  await settle();
  const clean = normalize(a, { text: 'plain note' });
  assert.equal(a.ctx.draftUnloadBase, clean);
  assert.equal(a.ctx.draftUnloadCommitted, clean);
  assert.equal(a.ctx.writeUnloadJournal(), false, 'the unedited editor writes nothing');
  assert.deepEqual(journalKeys(world), []);
  a.type('plain note, edited');
  assert.equal(a.ctx.writeUnloadJournal(), true);
  assert.equal(onlyEntry(world).base, clean);
  assert.equal(stored(world).includes('capture-private-note'), false);
});

test('a boot never seeds capture or protected content as the base', async () => {
  for (const [name, draft, prepare] of [
    ['a capture capsule', Object.assign({ text: 'note' }, windowCapsule)],
    ['flattened capture text', { text: flattenedCapture }],
    ['a capture row', { text: 'note' }, c => { c.draftCaptureRow = { handoff: 'done' }; }],
    ['a protected draft', { text: 'note' }, c => { c.draftCaptureProtected = true; }],
  ]) {
    const world = env();
    // Capsules live in the recovery row, not in the plain mirror.
    landed(world, { text: draft.text });
    world.db.rows.set('session', { active: { base: JSON.stringify({ text: draft.text }), draft, images: [] } });
    const a = page(world);
    // Observe what boot seeds, before any save settles a base of its own.
    a.ctx.saveDraft = () => Promise.resolve(true);
    if (prepare) prepare(a.ctx);
    await a.load();
    assert.equal(a.ctx.draftUnloadBase, '', name);
    assert.equal(a.ctx.draftUnloadCommitted, '', name);
  }
  const world = env();
  landed(world, { text: 'note' });
  const a = await boot(world);
  assert.equal(a.ctx.draftUnloadBase, normalize(a, { text: 'note' }), 'control: a plain draft is the base');
});

for (const [name, exitHeld, ownVersion] of [
  ['the editor\'s own version after a failed retirement', true, true],
  ['another version while the exit is held', true, false],
  ['a held version with no held exit', false, false],
]) {
  test('discarding ' + name + ' leaves no stale base', async () => {
    const world = env(), a = await boot(world, { attachments: true });
    let act;
    const record = { stamp: 's1', handoff: 'done', active: null, held: [{ id: 'h1', source: 'protected',
      active: { draft: { text: 'held' }, images: [], textFiles: [], versionKey: 'other-version' } }] };
    // The protected store's index and blob tables are beyond the shared fake;
    // only the capture row's read and replace matter here.
    const captureDB = { rows: new Map([['session', record]]) };
    const transaction = a.ctx.draftTransaction;
    a.ctx.draftTransaction = (write, update, row, db, ...rest) => {
      if (db !== captureDB) return transaction(write, update, row, db, ...rest);
      const value = structuredClone(captureDB.rows.get(row) || null);
      if (!write) return Promise.resolve(value);
      const next = update(value);
      if (next) captureDB.rows.set(row, next); else captureDB.rows.delete(row);
      return Promise.resolve(next);
    };
    Object.assign(a.ctx, {
      draftCaptureDB: captureDB, mpend: null, outboxInFlight: () => false,
      draftCaptureModule: {
        captureKeys: () => [],
        renderHeldRecovery: (doc, versions, options) => { act = options.onAction; return { el: {}, dispose() {} }; },
      },
      captureInstallVersion: () => { a.type(''); a.ctx.fields = {}; },
      captureEvidence: () => '', nextDeliveryID: () => 's2',
    });
    a.ctx.ctext.closest = () => ({ inert: false, appendChild() {} });
    a.type('editor text');
    a.ctx.draftExitHeld = exitHeld;
    if (ownVersion) record.held[0].active.versionKey = (await a.ctx.captureVersionKey(a.ctx.captureEditorVersion())).versionKey;
    a.ctx.draftUnloadBase = a.ctx.draftUnloadCommitted = normalize(a, windowCapsule);
    a.ctx.captureShowHeld(record, 'session', () => true);
    act('h1', 'discard');
    // The action digests off-thread; it drops this latch when it is over.
    while (a.ctx.draftRecoveryAction) await new Promise(r => setImmediate(r));
    const held = (captureDB.rows.get('session') || { held: [] }).held;
    assert.equal(held.some(item => item.id === 'h1'), false, 'the discard committed: ' + a.ctx.warnings);
    assert.equal(a.text, ownVersion ? '' : 'editor text', 'only the editor\'s own discard empties it');
    assert.equal(a.ctx.draftUnloadBase, '');
    assert.equal(a.ctx.draftUnloadCommitted, '');
    a.type('typed after the discard');
    a.pagehide();
    assert.equal(stored(world).includes('capture-private-note'), false);
  });
}

for (const [name, captured] of [['a capture capsule', windowCapsule], ['flattened capture text', { text: flattenedCapture }]]) {
  for (const route of ['base', 'inFlight']) {
    test('the journal refuses ' + name + ' in ' + route + ' and clears its own entry', async () => {
      const world = env(), a = await boot(world);
      a.type('plain');
      assert.equal(a.ctx.writeUnloadJournal(), true, 'control');
      const norm = normalize(a, captured);
      assert.ok(norm.includes('capture-private-note'));
      if (route === 'base') a.ctx.draftUnloadBase = norm;
      else a.ctx.draftUnloadInFlight.set({}, { norm, capture: false });
      a.type('plain, edited');
      assert.equal(a.ctx.writeUnloadJournal(), false);
      assert.deepEqual(journalKeys(world), []);
    });
  }
}
