  // Deferred cancels stay with their origin across warm swaps. Each journal
  // entry is an independent recovery delta, keyed by the daemon's message ID.
  var pendingCancelRestores = new Map(), cancelRequests = new Set(), cancelWrites = new Map();
  var cancelRestoreBooted = true, cancelDBOpening = null;
  var draftCancelReceipts = [], retiringCancelReceipts = null;
  if (typeof onSessionReset === "function") onSessionReset(function () { cancelRestoreBooted = false; });
  if (typeof onSessionBoot === "function") onSessionBoot(function () { cancelRestoreBooted = true; flushCancelRestores(); });

  function trackCancelResponse(done) {
    var finish;
    var request = new Promise(function (resolve) { finish = resolve; });
    cancelRequests.add(request);
    return function (ok, res) {
      try { done(ok, res); }
      finally { cancelRequests.delete(request); finish(); }
    };
  }
  function queueCancelRestore(row, id, payload) {
    var entries = pendingCancelRestores.get(row);
    if (!entries) pendingCancelRestores.set(row, entries = new Map());
    var entry = { payload: payload, saved: false };
    entries.set(id, entry);
    var saved = persistCancelRestore(row, id, entry, false);
    if (hasWindowCapture(payload)) {
      Promise.resolve(saved).then(function () {
        if (entry.saved && row === rid && cancelRestoreBooted) return captureModule().then(flushCancelRestores);
      }).catch(function () { if (row === rid) { draftUnsaved = true; noteWarn(wsT("js.delivery.savefailed")); } });
    } else if (row === rid && cancelRestoreBooted) flushCancelRestores();
  }
  function flushCancelRestores() {
    var row = rid, epoch = composerInputEpoch;
    function run() {
      if (!cancelRestoreBooted || row !== rid || epoch !== composerInputEpoch || !pendingCancelRestores.has(row)) return;
      applyCancelRestores(row, new Map());
      if (typeof saveDraft === "function") return saveDraft();
    }
    return Promise.resolve(typeof draftReady === "undefined" ? null : draftReady).then(run, run);
  }
  function applyCancelRestores(row, entries) {
    var pending = pendingCancelRestores.get(row);
    if (pending) pending.forEach(function (entry, id) {
      if (!hasWindowCapture(entry.payload) || entry.saved) entries.set(id, entry.payload);
    });
    if (!entries.size) return;
    var receipts = new Set(draftCancelReceipts), replay = [];
    entries.forEach(function (payload, id) {
      if (!receipts.has(id)) replay.push(payload);
      receipts.add(id);
    });
    var protectedReplay = replay.some(hasWindowCapture);
    if (protectedReplay && (!windowCaptureProtectionReady() || !window.WsCaptureSerialization)) return;
    if (replay.length) restoreHeld(replay);
    draftCancelReceipts = Array.from(receipts);
    if (pending) {
      entries.forEach(function (_payload, id) { pending.delete(id); });
      if (!pending.size) pendingCancelRestores.delete(row);
    }
  }

  function cancelLocalPrefix(row) { return "ws.dashboard.draft-cancel-entry." + encodeURIComponent(row) + ":"; }
  function cancelLocalKey(row, id) { return cancelLocalPrefix(row) + encodeURIComponent(id); }
  function legacyCancelKey(row) { return "ws.dashboard.draft-cancel." + row; }
  function cancelRecordKey(row, id) { return ["cancel", row, id]; }
  function cancelReceipts(draft) { return draft && Array.isArray(draft.cancelReceipts) ? draft.cancelReceipts : []; }

  function parseCancelRecord(raw) {
    try { return JSON.parse(raw); }
    catch (e) { return null; }
  }
  function readLocalCancels(row, entries) {
    try {
      var storage = window.localStorage, prefix = cancelLocalPrefix(row);
      var legacy = parseCancelRecord(storage.getItem(legacyCancelKey(row)));
      Object.entries(legacy || {}).forEach(function (pair) { entries.set(pair[0], pair[1]); });
      for (var i = 0; i < storage.length; i++) {
        var key = storage.key(i);
        if (!key || !key.startsWith(prefix)) continue;
        var payload = parseCancelRecord(storage.getItem(key));
        if (payload) entries.set(decodeURIComponent(key.slice(prefix.length)), payload);
      }
    } catch (e) { /* storage denied */ }
    return entries;
  }
  function readCancelRecords(store, row) {
    var legacy = store.get(["cancel", row]);
    // String IDs sort below array keys. Bound the read to this RID.
    var records = store.getAll(IDBKeyRange.bound(cancelRecordKey(row, ""), cancelRecordKey(row, []), false, true));
    var completed = 0, callback = null;
    function ready() { completed++; if (completed === 2 && callback) callback(); }
    legacy.onsuccess = records.onsuccess = ready;
    function read() {
      var entries = new Map(Object.entries(legacy.result && legacy.result.entries || {}));
      records.result.forEach(function (record) {
        if (record && typeof record.id === "string" && record.payload) entries.set(record.id, record.payload);
      });
      return entries;
    }
    read.ready = function (done) { callback = done; if (completed === 2) done(); };
    return read;
  }
  function cancelDatabase() {
    if (draftDB) return Promise.resolve(draftDB);
    if (!cancelDBOpening) cancelDBOpening = draftDatabase().then(function (db) {
      if (!db) cancelDBOpening = null;
      return db;
    });
    return cancelDBOpening;
  }
  function writeCancelRecords(db, write, protectedChange) {
    return new Promise(function (resolve, reject) {
      var protectedWrite = db === draftCaptureDB;
      if (protectedWrite && !protectedChange) { reject(new Error("Capture journal needs session metadata")); return; }
      var tx = db.transaction(protectedWrite ? ["drafts", "sessions"] : "drafts", "readwrite");
      tx.oncomplete = resolve;
      tx.onabort = function () { reject(tx.error || new Error("Capture recovery full or unavailable")); };
      function persist() { write(tx.objectStore("drafts")); }
      if (protectedWrite) captureUpdateIndex(tx, protectedChange.row, undefined, protectedChange, persist);
      else persist();
    });
  }
  function persistCancelRestore(row, id, entry, syncOnly) {
    if (typeof draftStore === "undefined" || !draftStore || !row || entry.saved) return;
    var key = cancelLocalKey(row, id);
    if (cancelWrites.has(key)) return cancelWrites.get(key);
    if (hasWindowCapture(entry.payload)) {
      if (syncOnly) return;
      // Structured clone is deliberate: protected cancel returns may carry
      // response-owned PNG Blobs. JSON would destroy their durable bytes.
      var protectedWrite = captureLock(row, function () {
        return captureDatabase().then(function (db) {
          if (!db) throw new Error("Capture cancel recovery unavailable");
          return writeCancelRecords(db, function (store) {
            store.put({ id: id, payload: entry.payload }, cancelRecordKey(row, id));
          }, { row: row, add: [id] });
        });
      }).then(function () { entry.saved = true; }).catch(function () {
        if (row === rid) draftUnsaved = true;
      }).finally(function () { cancelWrites.delete(key); });
      cancelWrites.set(key, protectedWrite);
      return protectedWrite;
    }
    try { entry.saved = railStore.save(key, JSON.stringify(entry.payload)) !== false; }
    catch (e) { /* Try IndexedDB if the browser refuses localStorage. */ }
    if (entry.saved || syncOnly) return;
    var write = cancelDatabase().then(function (db) {
      if (!db) return;
      return writeCancelRecords(db, function (store) {
        store.put({ id: id, payload: entry.payload }, cancelRecordKey(row, id));
      }).then(function () { entry.saved = true; });
    }).catch(function () {}).finally(function () { cancelWrites.delete(key); });
    cancelWrites.set(key, write);
  }
  function persistCancelRestores(syncOnly) {
    pendingCancelRestores.forEach(function (entries, row) {
      entries.forEach(function (entry, id) { persistCancelRestore(row, id, entry, syncOnly); });
    });
  }

  function clearRegularCancelJournal(row, ids, regularDB) {
    if (!ids.length) return Promise.resolve([]);
    function removeLegacy(entries) {
      return Object.fromEntries(Object.entries(entries).filter(function (pair) { return !ids.includes(pair[0]); }));
    }
    var local = cancelLocalRemoval(row, ids, removeLegacy);
    // A warm boot can apply a payload from memory while its IDB write is
    // pending. Wait for that write so it cannot recreate a retired entry.
    return Promise.all(ids.map(function (id) { return cancelWrites.get(cancelLocalKey(row, id)); })).then(function () { return regularDB || cancelDatabase(); }).then(function (db) {
      if (!db) return [];
      return writeCancelRecords(db, function (store) {
        ids.forEach(function (id) { store.delete(cancelRecordKey(row, id)); });
        var key = ["cancel", row], legacy = store.get(key);
        legacy.onsuccess = function () {
          var entries = legacy.result && legacy.result.entries;
          if (!entries || !ids.some(function (id) { return Object.hasOwn(entries, id); })) return;
          var rest = removeLegacy(entries);
          if (Object.keys(rest).length) store.put({ entries: rest }, key);
          else store.delete(key);
        };
      }).then(function () { return local; });
    });
  }
  function clearCancelJournal(row, ids) {
    if (!ids.length) return Promise.resolve([]);
    return Promise.all(ids.map(function (id) { return cancelWrites.get(cancelLocalKey(row, id)); })).then(function () {
      return captureDatabase();
    }).then(function (db) {
      if (!db) return;
      return writeCancelRecords(db, function (store) {
        ids.forEach(function (id) { store.delete(cancelRecordKey(row, id)); });
      }, { row: row, remove: ids });
    }).then(function () { return clearRegularCancelJournal(row, ids); });
  }
  function cancelLocalRemoval(row, ids, removeLegacy) {
    try {
      var storage = window.localStorage, failed = new Set();
      ids.forEach(function (id) {
        var key = cancelLocalKey(row, id);
        if (storage.getItem(key) !== null && railStore.save(key, null) === false) failed.add(id);
      });
      var key = legacyCancelKey(row), entries = JSON.parse(storage.getItem(key));
      if (entries && ids.some(function (id) { return Object.hasOwn(entries, id); })) {
        var rest = removeLegacy(entries);
        if (railStore.save(key, Object.keys(rest).length ? JSON.stringify(rest) : null) === false) {
          ids.forEach(function (id) { if (Object.hasOwn(entries, id)) failed.add(id); });
        }
      }
      return ids.filter(function (id) { return !failed.has(id); });
    } catch (e) { return []; }
  }
  function retireSavedCancels(saved) {
    var receipts = draftCancelReceipts;
    if (!receipts.length || retiringCancelReceipts === receipts) return;
    var row = rid, live = sessionCurrent();
    retiringCancelReceipts = receipts;
    saved.then(function (ok) {
      if (ok) return clearCancelJournal(row, receipts);
    }).then(function (cleared) {
      if (cleared && cleared.length && live() && draftCancelReceipts === receipts) {
        draftCancelReceipts = receipts.filter(function (id) { return !cleared.includes(id); });
        return saveDraft();
      }
    }).catch(function () {}).finally(function () {
      if (retiringCancelReceipts === receipts) retiringCancelReceipts = null;
    });
  }

  function waitForCancelLeave(save) {
    cancelRestoreBooted = false;
    function drain() {
      var work = Array.from(cancelRequests).concat(Array.from(cancelWrites.values()));
      if (work.length) return Promise.all(work).then(drain);
    }
    var ready = Promise.resolve().then(function () {
      persistCancelRestores(false);
      return Promise.allSettled([Promise.resolve().then(save), drain()]);
    }).then(drain);
    var timer;
    return Promise.race([ready.catch(function () {}), new Promise(function (resolve) {
      timer = setTimeout(resolve, 1500);
    })]).finally(function () { clearTimeout(timer); });
  }
