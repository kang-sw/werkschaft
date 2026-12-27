  // Deferred cancels stay with their origin across warm swaps. Each journal
  // entry is an independent recovery delta, keyed by the daemon's message ID.
  var pendingCancelRestores = new Map(), cancelRequests = new Set(), cancelWrites = new Map();
  var cancelRestoreBooted = true, cancelDBOpening = null, cancelHydrations = new Map();
  var draftCancelReceipts = [], draftCancelDeferred = "", retiringCancelReceipts = null, cancelQueueOrder = 0;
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
  function protectedCancelPayload(payload) {
    return hasWindowCapture(payload) || !!(payload && payload.windowCaptureCancelGroup);
  }
  function cancelPNG(p) {
    return p && p.blob instanceof Blob && p.blob.type === "image/png" && p.blob.size > 0 && p.blob.size <= IMG_BYTES;
  }
  function cancelSlots(payload) {
    return Array.from(new Set(returnedWindowCaptureSlots(payload).reduce(function (slots, block) { return slots.concat(block.imageSlots); }, [])));
  }
  function cancelImage(payload, slot) {
    return (payload.windowCaptureImages || []).find(function (p) {
      return p.slot === slot && p.ref === payload.images[slot] && p.n === (payload.nums[slot] || slot + 1) && cancelPNG(p);
    });
  }
  // Originals live only in the existing delivery/draft lifetime. A response
  // must identify the same message and exact canonical text before using one.
  function cancelOriginals(row) {
    return row === rid ? outbox.filter(function (m) { return m.acked; }).map(function (m) {
      return { id: m.id, text: m.back.text, sentAt: m.back.sentAt, pics: m.pics.slice() };
    }) : [];
  }
  function queueCancelRestore(row, id, payload, originals) {
    return queueCancelRestoreList(row, [{ id: id, payload: payload }], originals);
  }
  function queueCancelRestoreList(row, list, originals) {
    var protectedList = list.some(function (item) { return protectedCancelPayload(item.payload); });
    if (row === rid && draftCancelReceipts.length) {
      var applied = new Set(draftCancelReceipts);
      list = list.filter(function (item) { return !applied.has(item.id); });
    }
    if (!list.length) return;
    var group = protectedList ? list.map(function (item) { return item.id; }) : null;
    var entries = pendingCancelRestores.get(row);
    if (!entries) pendingCancelRestores.set(row, entries = new Map());
    list.forEach(function (item, order) {
      if (entries.has(item.id)) return;
      // IDB sorts by key and localStorage enumeration is unspecified. A
      // steered message can precede an older ID in this response.
      var payload = Object.assign({}, item.payload);
      if (list.length > 1 || payload.id) {
        cancelQueueOrder = Math.max(Date.now(), cancelQueueOrder + 1);
        payload.cancelQueueOrder = cancelQueueOrder;
      }
      if (protectedList) {
        payload.windowCaptureCancelID = item.id;
        payload.windowCaptureCancelGroup = group;
        payload.windowCaptureCancelOrder = order;
        var original = (originals || []).find(function (m) {
          return m.id === item.id && m.text === payload.text;
        });
        if (original && window.WsCaptureSerialization) {
          payload.windowCaptureImages = cancelSlots(payload).map(function (slot) {
            var n = payload.nums[slot] || slot + 1, pics = original.pics.filter(function (p) { return p.n === n; });
            return pics.length === 1 && cancelPNG(pics[0]) ? { slot: slot, ref: payload.images[slot], n: n, blob: pics[0].blob } : null;
          }).filter(Boolean);
        }
      }
      var entry = { payload: payload, saved: false };
      entries.set(item.id, entry);
      persistCancelRestore(row, item.id, entry, false);
    });
    if (protectedList) {
      var work = Promise.all(Array.from(entries.keys()).map(function (id) { return cancelWrites.get(cancelLocalKey(row, id)); })).then(async function () {
        await captureModule();
        for (var item of list) {
          var entry = entries.get(item.id);
          if (!entry) continue;
          try {
            var hydrated = await (entry.saved ? hydrateCancel(row, item.id, entry.payload) : hydrateCancelImages(row, entry.payload));
            if (hydrated) entry.payload = hydrated;
          } catch (error) {
            if (error.payload) { entry.payload = error.payload; entry.saved = false; }
            if (row === rid) { draftUnsaved = true; noteWarn(wsT("js.delivery.savefailed")); }
          }
        }
      }).catch(function () { if (row === rid) { draftUnsaved = true; noteWarn(wsT("js.delivery.savefailed")); } });
      var key = cancelLocalKey(row, list[0].id);
      cancelHydrations.set(key, work);
      return work.finally(function () { cancelHydrations.delete(key); }).then(function () {
        if (row === rid && cancelRestoreBooted) return flushCancelRestores();
      });
    }
    if (row === rid && cancelRestoreBooted) return flushCancelRestores();
  }
  async function readCancelPNG(row, name) {
    if (typeof row !== "string" || !/^[A-Za-z0-9_-]+$/.test(row) || !/^[0-9a-f]{16}-[1-9][0-9]?\.png$/.test(name)) throw new Error("Invalid capture attachment");
    var url = new URL("/s/" + encodeURIComponent(row) + "/attachment/" + encodeURIComponent(name), location.origin);
    var response = await fetch(url.href, { mode: "same-origin", credentials: "same-origin", redirect: "error", cache: "no-store" });
    if (!response.ok || response.redirected || response.url !== url.href || response.headers.get("Content-Type") !== "image/png" ||
        +response.headers.get("Content-Length") > IMG_BYTES || !response.body) throw new Error("Capture attachment unavailable");
    var reader = response.body.getReader(), chunks = [], size = 0;
    try {
      for (;;) {
        var part = await reader.read();
        if (part.done) break;
        size += part.value.byteLength;
        if (size > IMG_BYTES) throw new Error("Capture attachment too large");
        chunks.push(part.value);
      }
    } finally { await reader.cancel(); reader.releaseLock(); }
    var blob = new Blob(chunks, { type: "image/png" });
    if (!size) throw new Error("Empty capture attachment");
    var decoded = await createImageBitmap(blob);
    decoded.close();
    return blob;
  }
  function hydrateCancel(row, id, payload) {
    if (!hasWindowCapture(payload)) return Promise.resolve(payload);
    return captureLock(row, function () {
      return captureDatabase().then(async function (db) {
        var records = await draftTransaction(false, null, row, db, true), latest = records[1].get(id);
        if (!latest) return null; // A peer retired it while the read was pending.
        var identity = JSON.stringify(Object.assign({}, latest, { windowCaptureImages: null }));
        if (identity !== JSON.stringify(Object.assign({}, payload, { windowCaptureImages: null }))) throw new Error("Capture cancellation changed");
        var slots = cancelSlots(latest);
        if (latest.images.length > IMG_MAX || latest.nums.length !== latest.images.length || !returnedWindowCaptureSlots(latest).length) throw new Error("Invalid capture cancellation");
        var copies = [];
        for (var slot of slots) {
          var copy = cancelImage(latest, slot) || cancelImage(payload, slot);
          if (!copy) copy = { slot: slot, ref: latest.images[slot], n: latest.nums[slot] || slot + 1, blob: await readCancelPNG(row, latest.images[slot]) };
          copies.push(copy);
        }
        if (slots.every(function (slot) { return !!cancelImage(latest, slot); })) return latest;
        var next = Object.assign({}, latest, { windowCaptureImages: copies });
        try { await writeCancelRecords(db, function (store) {
          var req = store.get(cancelRecordKey(row, id));
          req.onsuccess = function () {
            if (!req.result) return;
            if (JSON.stringify(Object.assign({}, req.result.payload, { windowCaptureImages: null })) !== identity) { store.transaction.abort(); return; }
            store.put({ id: id, payload: next }, cancelRecordKey(row, id));
          };
        }, { row: row }); }
        catch (error) { error.payload = next; throw error; }
        return next;
      });
    });
  }
  async function hydrateCancelImages(row, payload) {
    if (!hasWindowCapture(payload)) return payload;
    var slots = cancelSlots(payload), copies = [];
    if (payload.images.length > IMG_MAX || payload.nums.length !== payload.images.length || !returnedWindowCaptureSlots(payload).length)
      throw new Error("Invalid capture cancellation");
    for (var slot of slots) {
      var copy = cancelImage(payload, slot);
      if (!copy) copy = { slot: slot, ref: payload.images[slot], n: payload.nums[slot] || slot + 1, blob: await readCancelPNG(row, payload.images[slot]) };
      copies.push(copy);
    }
    return Object.assign({}, payload, { windowCaptureImages: copies });
  }
  function flushCancelRestores(boot) {
    var row = rid, epoch = composerInputEpoch;
    function current() { return cancelRestoreBooted && row === rid && epoch === composerInputEpoch; }
    function run() {
      if (!current()) return;
      var pending = pendingCancelRestores.get(row);
      if (!pending || !Array.from(pending.values()).some(function (entry) { return protectedCancelPayload(entry.payload); })) {
        if (pending) applyCancelRestores(row, new Map());
        if (typeof saveDraft === "function") return saveDraft();
        return;
      }
      // A separate replay lock spans apply AND its ordinary save. The save
      // acquires the storage lock itself, so no nested lock or boot re-entry.
      return captureLock("cancel-replay:" + row, async function () {
        await captureModule();
        await Promise.all(Array.from(cancelWrites.values()));
        var db = await captureDatabase(), records = await draftTransaction(false, null, row, db, true);
        var entries = records[1];
        pending.forEach(function (entry, id) { if (!entry.saved && !entries.has(id)) entries.set(id, entry.payload); });
        var receiptsBefore = cancelReceipts(records[0] && records[0].active && records[0].active.draft);
        entries.forEach(function (payload) {
          if ((payload.windowCaptureCancelGroup || []).some(function (id) { return !entries.has(id) && !receiptsBefore.includes(id); })) throw new Error("Incomplete cancellation response");
        });
        pending.forEach(function (entry, id) { if (protectedCancelPayload(entry.payload) && !entries.has(id) && entry.saved) pending.delete(id); });
        for (var pair of entries) {
          var memory = pending.get(pair[0]);
          if (memory && !memory.saved) { entries.set(pair[0], memory.payload); continue; }
          var hydrated = await hydrateCancel(row, pair[0], pair[1]);
          if (hydrated) entries.set(pair[0], hydrated); else entries.delete(pair[0]);
        }
        if (!current()) return;
        // Use the current receipts as well as this window's, including when a
        // peer already applied the journal. Do not resurrect a removed return.
        records = await draftTransaction(false, null, row, db, true);
        if (!current()) return;
        var receipts = new Set(cancelReceipts(records[0] && records[0].active && records[0].active.draft));
        entries.forEach(function (payload, id) {
          var memory = pending.get(id);
          if (receipts.has(id) || !records[1].has(id) && !(memory && !memory.saved)) {
            entries.delete(id);
            pending.delete(id);
            return;
          }
          // Retirement may have shortened the group during hydration.
          var latest = records[1].get(id) || payload;
          if (latest.windowCaptureCancelGroup) {
            payload.windowCaptureCancelGroup = latest.windowCaptureCancelGroup.filter(function (key) { return !receipts.has(key); });
          }
          if (!memory) pending.set(id, { payload: payload, saved: true });
        });
        if (applyCancelRestores(row, entries) === false) return;
        var saved = await saveDraft();
        if (current() && !saved) { draftUnsaved = true; noteWarn(wsT("js.delivery.savefailed")); }
      }).catch(function () {
        if (!current()) return;
        // A failed protected journal must not hide the daemon's cancelled
        // message. Replay only unsaved memory entries; durable entries still
        // need the peer-receipt checks above before they can be restored.
        var memory = new Map();
        pending.forEach(function (entry, id) { if (!entry.saved) memory.set(id, entry.payload); });
        if (memory.size && window.WsCaptureSerialization) applyCancelRestores(row, memory);
        draftUnsaved = true; noteWarn(wsT("js.delivery.savefailed"));
      });
    }
    return (boot === true ? Promise.resolve() : Promise.resolve(typeof draftReady === "undefined" ? null : draftReady)).then(run, run);
  }
  function applyCancelRestores(row, entries) {
    if (row !== rid || !cancelRestoreBooted) return false;
    var pending = pendingCancelRestores.get(row);
    if (pending) pending.forEach(function (entry, id) {
      if ((!protectedCancelPayload(entry.payload) || !entry.saved) && !entries.has(id)) entries.set(id, entry.payload);
    });
    if (!entries.size) return;
    var receipts = new Set(draftCancelReceipts), replay = [];
    entries.forEach(function (payload, id) {
      cancelQueueOrder = Math.max(cancelQueueOrder, payload.cancelQueueOrder || 0);
      if (!receipts.has(id)) replay.push([id, payload]);
    });
    // Older protected journals carry only the response order. Keep their
    // members contiguous even when another response interleaves by ID.
    replay.sort(function (a, b) {
      return (a[1].cancelQueueOrder || 0) - (b[1].cancelQueueOrder || 0);
    });
    var ordered = new Map();
    for (var pair of replay) {
      if (ordered.has(pair[0])) continue;
      var group = pair[1].windowCaptureCancelGroup || [pair[0]];
      for (var id of group) {
        if (receipts.has(id)) continue;
        if (!entries.has(id)) return false;
        ordered.set(id, entries.get(id));
      }
    }
    // restoreHeld prepends and treats existing answers as newer. Never
    // merge a suffix into its prefix, even if edits raced a queued retry
    // or protected hydration. Fresh cancellations still merge normally.
    if (ordered.has(draftCancelDeferred) && !emptyCancelDraft(readDraft())) {
      draftCancelRetry = true;
      return false;
    }
    var list = Array.from(ordered.values()), keys = Array.from(ordered.keys());
    var fit = list.length > 1 ? heldFilePrefix(list) : list.length;
    var batch = list.slice(0, fit), ids = keys.slice(0, fit);
    var unsaved = ids.some(function (id) {
      var entry = pending && pending.get(id);
      return entry && !entry.saved && protectedCancelPayload(entry.payload);
    });
    if (batch.some(protectedCancelPayload) && (!(unsaved || windowCaptureProtectionReady()) || !window.WsCaptureSerialization)) return false;
    if (list.length && (!fit || restoreHeld(batch, unsaved) === false)) {
      if (sharedAttachmentCount()) {
        draftCancelDeferred = keys[0];
        draftCancelRetry = true;
      }
      return false;
    }
    draftCancelDeferred = keys[fit] || "";
    draftCancelRetry = !!draftCancelDeferred;
    if (unsaved) { draftUnsaved = true; noteWarn(wsT("js.delivery.savefailed")); }
    if (fit) {
      ids.forEach(function (id) { receipts.add(id); });
      draftCancelReceipts = Array.from(receipts);
      // Only interrupt responses carry the daemon ID in the payload.
      if (batch.some(function (res) { return res.id; })) {
        noteOk(fit < list.length ? wsT("js.interrupt.partial", fit, list.length) : wsT("js.interrupt.restored"));
      }
    }
    if (pending) {
      receipts.forEach(function (id) { var entry = pending.get(id); if (entry && entry.saved) pending.delete(id); });
      if (!pending.size) pendingCancelRestores.delete(row);
    }
    return true;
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
    if (protectedCancelPayload(entry.payload)) {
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
      return captureLock(row, function () {
        return draftTransaction(false, null, row, db, true).then(function (records) {
          var present = ids.filter(function (id) { return records[1].has(id); });
          if (!present.length) return;
          return writeCancelRecords(db, function (store) {
            // A response larger than one send can span saves. Shrink its
            // manifest in the same transaction as prefix retirement so the
            // next boot never mistakes the durable suffix for a torn group.
            var removed = new Set(present);
            records[1].forEach(function (payload, id) {
              var group = payload.windowCaptureCancelGroup;
              if (removed.has(id) || !group || !group.some(function (key) { return removed.has(key); })) return;
              payload.windowCaptureCancelGroup = group.filter(function (key) { return !removed.has(key); });
              payload.windowCaptureCancelOrder = payload.windowCaptureCancelGroup.indexOf(id);
              store.put({ id: id, payload: payload }, cancelRecordKey(row, id));
            });
            present.forEach(function (id) { store.delete(cancelRecordKey(row, id)); });
          }, { row: row, remove: present });
        });
      });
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
      // An applied unload entry whose key remains still needs its receipt.
      if (typeof unloadKeys === "function") unloadKeys(unloadJournalRowPrefix(row)).forEach(function (key) {
        var entry = readUnloadEntryByKey(key);
        if (entry && ids.indexOf(entry.id) >= 0 && !removeUnloadJournalKey(key, entry.id)) failed.add(entry.id);
      });
      return ids.filter(function (id) { return !failed.has(id); });
    } catch (e) { return []; }
  }
  function retireSavedCancels(saved) {
    var receipts = draftCancelReceipts;
    if (!receipts.length || retiringCancelReceipts === receipts) return;
    var row = rid, live = sessionCurrent();
    retiringCancelReceipts = receipts;
    saved.then(function (ok) {
      if (ok) {
        // The complete applied payload now lives in the durable draft. Do
        // not later journal an unsaved memory entry and replay it a second time.
        var pending = pendingCancelRestores.get(row);
        if (pending) { receipts.forEach(function (id) { pending.delete(id); }); if (!pending.size) pendingCancelRestores.delete(row); }
        return clearCancelJournal(row, receipts);
      }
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
      var work = Array.from(cancelRequests).concat(Array.from(cancelWrites.values()), Array.from(cancelHydrations.values()));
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
