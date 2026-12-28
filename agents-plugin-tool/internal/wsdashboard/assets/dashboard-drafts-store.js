  function captureClearEntry(row, regular, db, store) {
    // Recheck inside the write transaction, even when Web Locks are absent.
    // Journals and deliveries are cleared together, only after the complete
    // protected snapshot (including journals) has committed.
    return new Promise(function (resolve, reject) {
      var tx = db.transaction("drafts", "readwrite"), drafts = tx.objectStore("drafts");
      var request = drafts.get(row), read = readCancelRecords(drafts, row), count = 0;
      tx.oncomplete = resolve;
      tx.onabort = function () { reject(tx.error || new Error("Capture source changed")); };
      function ready() {
        if (++count !== 2) return;
        try {
          var value = request.result || null;
          var cancels = readLocalCancels(row, read());
          if ((value && value.stamp || null) !== regular.proof.stamp ||
              JSON.stringify(value) !== JSON.stringify(regular.record) ||
              draftProjection(store.load(row)) !== regular.proof.projection ||
              JSON.stringify(Array.from(cancels)) !== JSON.stringify(Array.from(regular.cancels)))
            throw new Error("Capture source changed");
          drafts.delete(row);
          regular.cancels.forEach(function (_payload, id) { drafts.delete(cancelRecordKey(row, id)); });
          drafts.delete(["cancel", row]);
        } catch (error) { tx.abort(); }
      }
      request.onsuccess = ready;
      read.ready(ready);
    }).then(function () {
      if (draftProjection(store.load(row)) !== regular.proof.projection || store.clear(row) === false)
        throw new Error("Capture handoff clear failed");
      var ids = Array.from(regular.cancels.keys());
      if (ids.length && cancelLocalRemoval(row, ids, function (entries) {
        return Object.fromEntries(Object.entries(entries).filter(function (pair) { return !ids.includes(pair[0]); }));
      }).length !== ids.length)
        throw new Error("Capture journal clear failed");
    });
  }
  function captureFinishEntry(row, record, regularDB, store, db) {
    var source, expected = record.stamp;
    return captureReadRegular(row, regularDB, store).then(function (regular) {
      source = regular;
      if (!captureSameProof(record.supersedes, source.proof)) throw new Error("Capture handoff changed");
      if (record.entryComplete) return record;
      // Upgrade a pending entry written by an interrupted earlier renderer
      // before touching its source. Protected delivery state wins by ID.
      var next = structuredClone(record);
      return captureEntrySnapshot(next, source, null, [], []).then(function () {
        next.deliveries = Object.assign({}, source.record && source.record.deliveries, next.deliveries);
        next.stamp = nextDeliveryID();
        return draftTransaction(true, function (value) {
          if (!value || value.stamp !== expected) throw new Error("Capture handoff superseded");
          return next;
        }, row, db, false, source.cancels);
      });
    }).then(function (record) {
      expected = record.stamp;
      return draftTransaction(false, null, row, db).then(function (latest) {
        if (!latest || latest.stamp !== expected) throw new Error("Capture handoff superseded");
        return captureClearEntry(row, source, regularDB, store);
      }).then(function () {
        return draftTransaction(true, function (value) {
          if (!value || value.stamp !== expected) throw new Error("Capture handoff superseded");
          return Object.assign({}, value, { handoff: "done" });
        }, row, db);
      });
    });
  }
  function captureRetireTransaction(row, expected, db, action, projection, store, regularDB) {
    // Finite positive CAS checks supplement the Web Lock for older WebViews.
    // Never keep a transaction alive by repeatedly deserializing complete rows.
    return draftTransaction(false, null, row, db, true).then(function (parts) {
      var value = parts[0];
      if (parts[1].size || !value || value.stamp !== expected.stamp || value.transferId !== expected.transferId ||
          value.transferHash !== expected.transferHash || value.handoff !== "retiring")
        throw new Error("Capture retirement superseded");
      return action();
    }).then(function () {
      return draftTransaction(true, function (value) {
        if (!value || value.stamp !== expected.stamp || value.transferId !== expected.transferId ||
            value.transferHash !== expected.transferHash || value.handoff !== "retiring" ||
            draftProjection(store.load(row)) !== projection)
          throw new Error("Capture retirement superseded");
        return null;
      }, row, db);
    }).then(function () {
      return captureCleanupEmptyTransfer(row, expected.transferId, regularDB, store, projection);
    });
  }
  function captureCleanupEmptyTransfer(row, token, db, store, projection) {
    var d = store.load(row);
    if (!d || d.captureTransfer !== token || draftProjection(d) !== projection ||
        !WsRail.emptyDraft(Object.assign({}, d, { captureTransfer: null }))) return Promise.resolve();
    // Keep the exact empty proof until protected deletion commits. A crash
    // before deletion can still correlate; one after deletion can finish here.
    return draftTransaction(true, function (value) {
      if (draftProjection(store.load(row)) !== projection ||
          value && (value.stamp !== token || !value.active || value.active.projection !== projection ||
            Object.keys(value.deliveries || {}).length)) throw new Error("Empty transfer changed");
      return null;
    }, row, db).then(function () {
      if (draftProjection(store.load(row)) === projection && store.clear(row) === false)
        throw new Error("Empty capture transfer cleanup failed");
    });
  }
  function captureTransferComplete(record, regular) {
    if (!record || record.handoff !== "retiring" || !record.transferId ||
        !regular.draft || regular.draft.captureTransfer !== record.transferId ||
        regular.proof.hash !== record.transferHash || regular.proof.projection === null ||
        regular.cancels.size || Object.keys(record.deliveries || {}).length ||
        (record.held || []).length || regular.proof.deliveries.length) return false;
    // New exits correlate their regular IDB commit as well as the LS token.
    // A partial write or a later legacy row cannot authorize protected deletion.
    return !record.transferActive || !!(regular.record && regular.record.stamp === record.transferId &&
      regular.record.active && regular.record.active.projection === regular.proof.projection &&
      JSON.stringify(regular.record.active.draft) === regular.proof.projection);
  }
  function captureHoldSnapshot(record, regular, classification) {
    var next = structuredClone(record), changed = false, ambiguity = record.transferProof || record.supersedes;
    return Promise.all((next.held || []).map(function (item) {
      if (!/^[a-f0-9]{64}$/.test(item.active.versionKey || "")) changed = true;
      return captureHeldVersionKey(item.active);
    }).concat([captureVersionKey(next.active), captureVersionKey(next.transferActive)])).then(function () { return captureRegularVersion(regular); }).then(function (version) {
      if (classification === "held" && next.active) {
        captureKeepVersion(next, next.active, "protected", ambiguity);
        next.active = null; next.handoff = "done"; changed = true;
      }
      if (classification === "held" && next.transferActive) {
        captureKeepVersion(next, next.transferActive, "protected", ambiguity);
        delete next.transferActive; next.handoff = "done"; changed = true;
      }
      var independent = version && (classification === "held" || regular.proof.projection !== next.supersedes.projection ||
        regular.proof.stamp !== next.supersedes.stamp ||
        JSON.stringify(regular.proof.deliveries) !== JSON.stringify(next.supersedes.deliveries) ||
        (version.active.images || []).length || (version.active.textFiles || []).length);
      (next.held || []).forEach(function (item) {
        if (item.regularKey && (!version || item.regularKey !== version.key)) {
          // A fresh load detaches an older complete copy from the changed
          // source. Old on-screen controls still fail their protected stamp.
          delete item.regularKey; changed = true;
        }
      });
      if (independent && next.regularVersion !== version.key) {
        captureKeepVersion(next, version.active, "regular", classification === "held" ? ambiguity : null);
        // Remember consumed/discarded versions as well. An unchanged regular
        // row must never recreate a version the user explicitly disposed of.
        next.regularVersion = version.key;
        changed = true;
        var linked = next.held.find(function (item) { return item.source === "regular" && item.active.versionKey === version.active.versionKey; });
        if (linked) linked.regularKey = version.key;
        if (version.other) captureKeepVersion(next, version.other, "regular", classification === "held" ? ambiguity : null);
      }
      return { record: next, changed: changed, regularKey: version && version.key };
    });
  }
  function captureClearRegular(row, regular) {
    var marker = nextDeliveryID(), wrote = false, cleared = false;
    function restore() {
      return (wrote && draftDB ? draftTransaction(true, function (value) {
        if (!value || value.stamp !== marker) throw new Error("Regular recovery changed during rollback");
        return regular.record;
      }, row, draftDB) : Promise.resolve()).then(function () {
        if (cleared) {
          if (draftProjection(draftStore.load(row)) !== null || draftStore.save(row, regular.draft) === false)
            throw new Error("Regular recovery rollback unavailable; retained version is held");
        }
      });
    }
    return (draftDB ? draftTransaction(true, function (value) {
      if ((value && value.stamp || null) !== regular.proof.stamp ||
          draftProjection(draftStore.load(row)) !== regular.proof.projection) throw new Error("Regular recovery changed");
      // Only this source's draft moves. Paused deliveries, removed IDs and
      // cancel journal keys remain owned by their original store.
      return Object.assign({}, value, { active: null, stamp: marker });
    }, row, draftDB).then(function () { wrote = true; }) : Promise.resolve()).then(function () {
      if (draftProjection(draftStore.load(row)) !== regular.proof.projection || draftStore.clear(row) === false)
        throw new Error("Regular recovery clear failed");
      cleared = true;
      return {
        rollback: restore,
        finish: function () {
          return draftDB ? draftTransaction(true, function (value) {
            if (!value || value.stamp !== marker) return undefined;
            return Object.keys(value.deliveries || {}).length ? value : null;
          }, row, draftDB) : Promise.resolve();
        }
      };
    }).catch(function (error) { return restore().then(function () { throw error; }); });
  }
  function captureEditorVersion() {
    var images = imgs.filter(function (p) { return !p.ref && p.blob; }).map(savedImage);
    var files = savedDraftFiles();
    var d = captureBindDraft(structuredClone(readDraft()), images);
    return { draft: d, images: images, textFiles: files, mine: images.map(function (p) { return p.id; }),
      textMine: files.map(function (p) { return p.id; }), ambiguity: draftActiveAmbiguity };
  }
  function captureEditorKey(active) {
    // Caret movement is not an edit, but every persisted composer field is.
    var d = Object.assign({}, active.draft);
    delete d.sel;
    return JSON.stringify([d, active.images.map(function (p) { return [p.id, p.n, p.blob && p.blob.size]; }),
      active.textFiles.map(function (p) { return [p.id, p.n, p.binary, p.blob && p.blob.size]; })]);
  }
  function captureInstallVersion(active) {
    var d = structuredClone(active.draft), wasSync = syncingInline, wasHold = holdSync, wasRestore = restoring;
    syncingInline = holdSync = restoring = true;
    try {
      // Reuse the complete draft restore, with empty destination collections.
      // Never run a second restore against equal-number foreign attachments.
      ctext.value = ""; ctext.wsc.restore([]);
      imgs = []; imgSeq = 0;
      if (typeof textRefs !== "undefined") textRefs = [];
      if (typeof textFiles !== "undefined") textFiles = [];
      if (typeof txtSeq !== "undefined") txtSeq = 0;
      binFiles = []; binSeq = 0; clearBinFileTrash();
      chips = {}; chipOrder = []; bselections = []; bmentions = []; closeRequests = []; stagedActions = []; wpicks = []; wconsoles = [];
      cmdSel = null; mentions = [];
      restoreDraft(d, active.images || [], new Set(active.mine || []), active.textFiles || [], new Set(active.textMine || []));
      // An installed version is not this renderer's own commit.
      draftCommittedContent = null;
      renderImgs(); grow();
    } finally { syncingInline = wasSync; holdSync = wasHold; restoring = wasRestore; }
  }
  function captureShowHeld(record, row, current) {
    if (draftHeldView) { draftHeldView.dispose(); draftHeldView = null; }
    if (!ctext || !record || !captureHeldItems(record).length || !draftCaptureModule) return;
    var versions = captureHeldItems(record), expected = record.stamp;
    draftHeldView = draftCaptureModule.renderHeldRecovery(doc, versions.map(function (item) {
      return { id: item.id, source: item.source, text: item.active.draft.text || "",
        sharedText: item.ambiguity && item.ambiguity.text || "", possiblyDelivered: !!item.ambiguity,
        evidence: captureEvidence(item.ambiguity) };
    }), { t: wsT, hold: window.WsHoldConfirm, onAction: function (id, action) {
      if (draftRecoveryAction) return;
      draftRecoveryAction = true;
      var composer = ctext.closest("#composer"), wasInert = composer && composer.inert;
      if (composer) composer.inert = true;
      clearTimeout(draftTimer);
      var own = captureEditorVersion(), ownKey = captureEditorKey(own), installed = false, oldImages = imgs.slice();
      var sourceClear = null, succeeded = false, discardEditor = false;
      // Wait for saves already in flight before acquiring their row lock.
      Promise.resolve(draftWrite).then(function () {
        return captureLock(row, function () {
          if (!current() || outboxInFlight() || mpend) throw new Error("Finish the current edit or delivery before recovery");
          return Promise.all([draftTransaction(false, null, row, draftCaptureDB),
            captureReadRegular(row, draftDB, draftStore)]).then(function (parts) {
            var latest = parts[0], regular = parts[1];
            if (!current() || !latest || latest.stamp !== expected) throw new Error("Recovery changed in another window");
            var item = captureHeldItems(latest).find(function (v) { return v.id === id; });
            if (!item) throw new Error("Recovery no longer available");
            return Promise.all([captureRegularVersion(regular), captureVersionKey(own), captureVersionKey(latest.active),
              action === "discard" ? captureHash(captureDraftIdentity(item.active.draft)) : Promise.resolve(null)]).then(function (prepared) {
              var regularVersion = prepared[0];
              if (item.regularKey && (!regularVersion || regularVersion.key !== item.regularKey))
                throw new Error("Regular recovery changed in another window");
              if (captureEditorKey(captureEditorVersion()) !== ownKey) throw new Error("Composer changed during recovery");
              var next = structuredClone(latest);
              next.held = (next.held || []).filter(function (v) { return v.id !== id; });
              if (action === "discard") {
                var tombstones = next.removedVersions || [];
                if (tombstones.length >= CAPTURE_HELD_CAP) throw new Error("Too many recovery decisions; preserve the remaining versions");
                next.removedVersions = tombstones.concat([prepared[3]]);
              }
              if (id === "active:" + expected) { next.active = null; next.handoff = "done"; }
              if (action === "discard" && draftExitHeld) {
                discardEditor = item.active.versionKey === own.versionKey;
                if (discardEditor) {
                  captureInstallVersion({ draft: {}, images: [], textFiles: [], mine: [], textMine: [] });
                  installed = true;
                } else {
                  // Preserve edits entered after the ambiguous save as their
                  // own choice; discarding another item grants no send consent.
                  captureKeepVersion(next, own, "protected", own.ambiguity);
                }
              }
              if (action !== "discard") {
                // Explicitly selecting a complete version swaps the editor.
                // Keep the entire destination as another version; never merge
                // possibly delivered text, nor silently discard unsaved input.
                if (next.active && next.active.versionKey !== own.versionKey && next.active.versionKey !== item.active.versionKey)
                  captureKeepVersion(next, next.active, "protected", next.active.ambiguity);
                if (own.versionKey !== item.active.versionKey &&
                    !WsRail.emptyDraft(Object.assign({}, own.draft, { open: {}, tab: "" })))
                  captureKeepVersion(next, own, "protected", own.ambiguity);
                next.active = structuredClone(item.active);
                next.handoff = "done";
                if (JSON.stringify(own.draft.answers || {}) !== JSON.stringify(next.active.draft.answers || {}) &&
                    Object.keys(own.draft.answers || {}).length)
                  throw new Error("Keep both versions held until the current board edits are resolved");
                var missing = (next.active.draft.lost || []).some(function (n) { return !(next.active.images || []).some(function (p) { return p.n === n && p.blob; }); });
                var missingFiles = draftFilesIncomplete(next.active.draft, next.active.textFiles);
                if (missing || missingFiles) throw new Error("Recovery attachment bytes unavailable");
                // Stage synchronously in memory. A failed durable commit rolls
                // this back before restoring controls, with no async IPC gap.
                captureInstallVersion(next.active); installed = true;
                // restoreDraft assigns fresh numbers to foreign ownership. Persist
                // exactly that installed result, including all metadata and bytes.
                next.active = captureEditorVersion();
                next.active.ambiguity = item.ambiguity || null;
                next.active.base = draftProjection(next.active.draft);
                next.active.projection = next.active.base;
              }
              next.stamp = nextDeliveryID();
              return (item.regularKey ? captureClearRegular(row, regular).then(function (clear) { sourceClear = clear; }) : Promise.resolve()).then(function () {
              return draftTransaction(true, function (value) {
                if (!current() || !value || value.stamp !== expected ||
                    draftProjection(draftStore.load(row)) !== (sourceClear ? null : regular.proof.projection)) throw new Error("Recovery changed");
                if (!next.active && !next.held.length && !Object.keys(next.deliveries || {}).length &&
                    (!regularVersion || sourceClear)) return null;
                return next;
              }, row, draftCaptureDB);
              }).then(function (saved) {
                succeeded = true;
                // The protected decision is already durable. Finalize only
                // the empty source shell; its unrelated deliveries stay put.
                if (sourceClear) sourceClear.finish().catch(function () { noteWarn(wsT("js.delivery.savefailed")); });
                if (!current()) return;
                draftCaptureRow = saved;
                draftActiveAmbiguity = draftExitHeld && action === "discard" && !discardEditor ? own.ambiguity :
                  saved && saved.active && saved.active.ambiguity || null;
                draftCaptureBase = structuredClone(readDraft());
                draftCaptureKnown = new Set(draftCaptureModule.captureKeys(draftCaptureBase));
                draftCaptureRefs = new Set((draftCaptureBase.refs || []).map(function (p) { return p.id || "ref:" + p.ref; }));
                draftInputKey = null; draftUnsaved = false; draftCommittedContent = null;
                if (action !== "discard" || discardEditor) draftExitHeld = false;
                // A lifted gate must not expose an older or captured base.
                draftUnloadBase = draftUnloadCommitted = !saved && action === "discard" && discardEditor && !draftCaptureProtected && !draftActiveAmbiguity && !hasWindowCapture(draftCaptureBase) ? draftUnloadNormalized(draftCaptureBase) : "";
                if (action !== "discard") {
                  oldImages.forEach(release);
                  draftKnownImages = new Map();
                  // Blob ownership matches ordinary recovery; references have
                  // their own removal tracking through draftCaptureRefs.
                  imgs.concat(textFiles, binFiles).filter(function (p) { return !p.ref && p.blob; }).forEach(function (p) { draftKnow(p.id); });
                  if (action === "edit") ctext.focus();
                }
                captureBroadcast(row);
                captureShowHeld(saved, row, current);
              });
            });
          });
        });
      }).catch(function (error) {
        return (sourceClear && !succeeded ? sourceClear.rollback() : Promise.resolve()).catch(function () {}).then(function () {
        if (!current()) return;
        if (installed) { imgs.forEach(release); captureInstallVersion(own); }
        draftUnsaved = true; draftCommittedContent = null;
        noteWarn(wsT("js.delivery.savefailed") + " " + error.message);
        // Keep the same reviewable actions on failure. A refreshed load may
        // show a changed version; it must never silently activate stale data.
        captureShowHeld(record, row, current);
        });
      }).finally(function () {
        draftRecoveryAction = false;
        // The node belongs to this operation even when a session swap has
        // reused its parent. Never leave an old operation's inert latch set.
        if (composer) composer.inert = wasInert;
        if (current() && action === "edit") ctext.focus();
      });
    } });
    var composer = ctext.closest("#composer") || ctext.parentNode;
    composer.appendChild(draftHeldView.el);
  }
  if (typeof onSessionReset === "function") onSessionReset(function () {
    if (draftHeldView) draftHeldView.dispose();
    draftHeldView = null; draftCaptureRow = draftCaptureBase = draftInputKey = draftActiveAmbiguity = draftCommittedContent = null;
    draftCaptureKnown = new Set(); draftCaptureRefs = new Set(); draftCaptureReadFailed = draftCaptureObserved = draftCaptureProtected = false; draftExitHeld = false;
    draftCaptureBlobs.clear(); draftCaptureBlobBytes = 0;
  });

  function draftDatabase() {
    return new Promise(function (resolve) {
      var request;
      try { request = window.indexedDB.open("ws.dashboard.recovery", 1); }
      catch (e) { resolve(null); return; }
      request.onupgradeneeded = function () { request.result.createObjectStore("drafts"); };
      request.onerror = request.onblocked = function () { resolve(null); };
      request.onsuccess = function () { resolve(request.result); };
    });
  }
  // row is the session the caller read when it started (rid then): a page
  // that swapped sessions (dashboard-session-swap.js) since never reads or
  // writes the next session's row with it.
  function draftTransaction(write, update, row, db, withCancels, entryCancels) {
    var key = row || rid;
    return new Promise(function (resolve, reject) {
      var protectedStore = db && db === draftCaptureDB, protectedWrite = write && protectedStore;
      var tx = (db || draftDB).transaction(protectedWrite ? ["drafts", "sessions"] : "drafts", write ? "readwrite" : "readonly");
      var store = tx.objectStore("drafts"), request = store.get(key), result;
      var cancels = withCancels && readCancelRecords(store, key);
      request.onsuccess = function () {
        if (protectedStore) captureHydrateRecord(store, request.result || null, loaded);
        else loaded(request.result || null);
      };
      function loaded(value) {
        result = value;
        if (!write) return;
        try {
          var previousKeys = new Set();
          if (protectedWrite) captureMapParts(result, function (p) { if (p.blobKey) previousKeys.add(JSON.stringify(p.blobKey)); return p; });
          // undefined leaves the row as it is.
          var next = update(result);
          if (next === undefined) return;
          result = next;
          function persist() {
            if (protectedWrite) captureStoreRecord(store, key, result, previousKeys);
            else if (result) store.put(result, key);
            else store.delete(key);
            // Entry journals and the complete pending row share admission,
            // pinning and commit. A failed request aborts the entire transfer.
            if (entryCancels) entryCancels.forEach(function (payload, id) {
              var journalKey = cancelRecordKey(key, id), prior = store.get(journalKey);
              prior.onsuccess = function () {
                if (!prior.result) store.put({ id: id, payload: payload }, journalKey);
              };
            });
          }
          if (protectedWrite) captureUpdateIndex(tx, key, result,
            entryCancels && entryCancels.size ? { add: Array.from(entryCancels.keys()) } : null, persist);
          else persist();
        } catch (e) { tx.abort(); }
      }
      tx.oncomplete = function () { resolve(cancels ? [result, cancels()] : result); };
      tx.onabort = function () { reject(tx.error || new Error("Draft transaction aborted")); };
    });
  }
  function draftProjection(d) { return WsRail.emptyDraft(d) ? null : JSON.stringify(d); }
  function savedImage(p) {
    if (!p.id) p.id = Date.now().toString(36) + "-" + Math.random().toString(36).slice(2);
    return { id: p.id, n: p.n, name: p.name, ref: p.ref, blob: p.blob };
  }
  function loadDraftImage(p) {
    var id = p.id || "";
    return p.ref ? { id: id, n: p.n, name: p.name, ref: p.ref, url: attachSrc(p.ref), data: null } :
      { id: id, n: p.n, name: p.name, ref: "", blob: p.blob, url: URL.createObjectURL(p.blob), data: null };
  }
  function savedTextFile(f) {
    if (!f.id) f.id = (f.binary ? "bin:" : "") + Date.now().toString(36) + "-" + Math.random().toString(36).slice(2);
    return loadDraftTextFile(f);
  }
  function loadDraftTextFile(f) {
    var file = { id: f.id || "", n: f.n, name: f.name || "",
      bytes: f.bytes || (f.blob ? f.blob.size : 0),
      ref: f.ref || "", blob: f.ref ? null : (f.blob || null) };
    if (f.binary) file.binary = true;
    else file.lines = f.lines || 0;
    return file;
  }
  function draftHasFile(parts, mine, binary, n) {
    return (parts || []).some(function (p) {
      return p && !!p.binary === binary && p.n === n && p.blob && (!mine || mine.has(p.id));
    });
  }
  function draftFilesIncomplete(d, parts) {
    return (d.lostTextFiles || []).some(function (n) { return !draftHasFile(parts, null, false, n); }) ||
      (d.lostBinFiles || []).some(function (n) { return !draftHasFile(parts, null, true, n); });
  }
  function imageData(blob) {
    return new Promise(function (resolve, reject) {
      var reader = new FileReader();
      reader.onload = function () { var value = String(reader.result); resolve(value.slice(value.indexOf(",") + 1)); };
      reader.onerror = reject;
      reader.readAsDataURL(blob);
    });
  }
  // The running turn's fold (k:turn-live, one key for every live turn) is
  // transient: a draft never stores it, and loading one drops a stale copy.
  function draftOpenKeep(k) { return k.indexOf("k:history:") !== 0 && k !== "k:turn-live"; }
  function draftOpenOut(state) {
    var out = {};
    Object.keys(state).forEach(function (k) { if (state[k] && draftOpenKeep(k)) out[k] = true; });
    return out;
  }
  function draftOpenIn(state, saved, folded) {
    delete state["k:turn-live"];
    Object.keys(saved).forEach(function (k) {
      if (draftOpenKeep(k) && !Object.prototype.hasOwnProperty.call(state, k) && !folded(k)) state[k] = true;
    });
  }
  function readDraft() {
    if (typeof snapshotSelectionMemo === "function") snapshotSelectionMemo();
    var b = region("board"), open = draftOpenOut(openState);
    var prefix = inlineEditor() ? "" : selectionPrefix(bselections);
    var shift = function (r) { return Object.assign({}, r, { start: r.start + prefix.length, end: r.end + prefix.length }); };
    var d = {
      boardIncarnation: typeof boardIncarnation === "string" ? boardIncarnation : null,
      text: prefix + (ctext ? ctext.value : ""),
      capsules: ctext && ctext.wsc ? ctext.wsc.snapshot().map(shift) : [],
      selections: bselections.map(function (s) { return { key: s.key, mentions: s.mentions, comment: s.comment, images: s.images, voiceInput: !!s.voiceInput }; }),
      cmd: cmdSel ? { name: cmdSel.name, args: cmdSel.args } : null,
      mentions: mentions.map(function (m) { return shift({ start: m.start, end: m.end, text: m.text }); }),
      answers: b ? boardRead(readAnswers) : {},
      chips: chipList(),
      bmentions: bmentions.slice(),
      closeRequests: closeRequests.map(function (r) { return { topic: r.topic, reason: r.reason, voiceInput: !!r.voiceInput }; }),
      wpicks: wpicks.slice(),
      wconsoles: wconsoles.slice(),
      voiceInput: !!voiceInput,
      composerVoiceInput: !!composerVoiceInput,
      voiceInputDismissed: !!voiceInputDismissed,
      refs: imgs.filter(function (p) { return !!p.ref; }).map(function (p) { return { id: p.id || (p.id = "ref:" + p.ref), ref: p.ref, name: p.name, n: p.n }; }),
      textRefs: typeof textRefs !== "undefined" ? textRefs.map(function (r) { return { n: r.n, body: r.body }; }) : [],
      txtSeq: typeof txtSeq === "number" ? txtSeq : 0,
      lost: imgs.filter(function (p) { return !p.ref; }).map(function (p) { return p.n; }),
      open: open,
      tab: live ? grid.getAttribute("data-tab") || "" : ""
    };
    // Absent when empty, so a draft without one still equals an older page's.
    if (stagedActions.length) d.stagedActions = stagedActions.map(function (a) { return { kind: a.kind, topic: a.topic, on: a.on, title: a.title }; });
    if (typeof textFiles !== "undefined") {
      projectDraftFiles(d, textFiles.concat(binFiles));
      d.binSeq = binSeq;
    }
    if (ctext && d.text) d.sel = [ctext.selectionStart + prefix.length, ctext.selectionEnd + prefix.length];
    // A board-only view still edits answers and open details. Its DOM
    // cannot represent composer fields from this session's live draft.
    if (!ctext && draftRetained) {
      return Object.assign({}, draftRetained, { boardIncarnation: d.boardIncarnation, answers: d.answers, open: d.open });
    }
    return d;
  }
  // The key leaves out record.projection, which carries a fresh stamp each write.
  function draftRecoveryKey(record, states) {
    var images = record ? record.images : [];
    var tfiles = record && Array.isArray(record.textFiles) ? record.textFiles : [];
    return JSON.stringify([record && draftProjection(record.draft), images.map(function (p) { return [p.n, p.name]; }), tfiles.map(function (f) { return [f.id, f.binary, f.n, f.name, f.bytes]; }), [...states]]);
  }
  function emptyCancelDraft(d) {
    return WsRail.emptyDraft(Object.assign({}, d, { open: {}, tab: "", cancelReceipts: [], captureTransfer: null }));
  }
  function saveDraft() {
    if (draftExitHeld) return Promise.resolve(false);
    if (!draftStore || !draftLoaded || restoring || draftDetached || draftRecoveryAction) return Promise.resolve(!draftUnsaved);
    var d = readDraft(), saved = commitDraft(d);
    retireSavedCancels(saved);
    // Releasing one slot is still an edit to the preceding batch.
    if (draftCancelRetry && emptyCancelDraft(d)) {
      draftCancelRetry = false;
      flushCancelRestores();
    }
    return saved;
  }
