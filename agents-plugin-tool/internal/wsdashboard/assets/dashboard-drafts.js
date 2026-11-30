  // --- per-session drafts ---------------------------------------------------------
  // Keep the legacy text projection readable by older dashboard pages.
  // Blobs and delivery records live separately in browser-owned IndexedDB.
  var draftStore = WsRail && rid && !shell && mode !== "history" ? WsRail.drafts(railStore) : null;
  var draftTimer = null, restoring = false, draftUnsaved = false, draftDetached = false;
  var draftDB = null, draftReady = null, draftLoaded = false;
  var draftLegacy = null, draftCommitted = null, draftWrite = null, draftWriteKey = "";
  var draftCancelReceipts = [];
  var draftDeliveryState = new Map(), draftRetained = null, draftRetainedImages = [];
  // Image IDs this renderer has loaded or written, each with its content
  // key ("" until its bytes are read). Another window's image in the shared
  // active record is carried over, never dropped. An older page writes
  // images without an ID (and strips the IDs it restored); such an entry is
  // only ever matched by its bytes (draftContentKey), never by metadata.
  var draftKnownImages = new Map(), draftDigests = new WeakMap();
  function draftDigest(blob) {
    var subtle = window.crypto && window.crypto.subtle;
    if (!blob || typeof blob.arrayBuffer !== "function" || !subtle) return Promise.resolve("");
    var known = draftDigests.get(blob);
    if (known) return known;
    known = blob.arrayBuffer().then(function (bytes) { return subtle.digest("SHA-256", bytes); }).then(function (hash) {
      return Array.from(new Uint8Array(hash), function (b) { return (b + 256).toString(16).slice(1); }).join("");
    }).catch(function () { return ""; });
    draftDigests.set(blob, known);
    return known;
  }
  // The slot, name, type and SHA-256 of an image's bytes; "" when they cannot
  // be read. A legacy ID-less image gets "legacy:" + its key as its ID, the
  // same in every renderer that restores it.
  function draftContentKey(p) {
    if (!p || !p.blob) return Promise.resolve("");
    return draftDigest(p.blob).then(function (digest) {
      return digest ? "c:" + [p.n, p.name, p.blob.type, p.blob.size, digest].join("\u0000") : "";
    });
  }
  function draftKnow(id, key) {
    if (id) draftKnownImages.set(id, key || draftKnownImages.get(id) || "");
  }
  // Removal wins: an image ID this renderer knew and no longer holds goes in
  // the row's removed set (with its content key, which matches the same
  // bytes written back without an ID), so a stale window cannot bring it
  // back. Only the renderer that removed it lifts it again (an undo, a
  // returned send). The set changes only once a write commits.
  var draftTombstoned = new Set(), DRAFT_TOMBSTONES = 64;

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
  function draftTransaction(write, update, row, db, withCancels) {
    var key = row || rid;
    return new Promise(function (resolve, reject) {
      var tx = (db || draftDB).transaction("drafts", write ? "readwrite" : "readonly");
      var store = tx.objectStore("drafts"), request = store.get(key), result;
      var cancels = withCancels ? store.get(["cancel", key]) : null;
      request.onsuccess = function () {
        result = request.result || null;
        if (!write) return;
        try {
          // undefined leaves the row as it is.
          var next = update(result);
          if (next === undefined) return;
          result = next;
          if (result) store.put(result, key);
          else store.delete(key);
        } catch (e) { tx.abort(); }
      };
      tx.oncomplete = function () { resolve(cancels ? [result, cancels.result] : result); };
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
  function imageData(blob) {
    return new Promise(function (resolve, reject) {
      var reader = new FileReader();
      reader.onload = function () { var value = String(reader.result); resolve(value.slice(value.indexOf(",") + 1)); };
      reader.onerror = reject;
      reader.readAsDataURL(blob);
    });
  }
  function saveLegacyDraft(d, projection, row) {
    if (projection === draftLegacy) return true;
    if (draftStore.save(row || rid, d) === false) return false;
    draftLegacy = projection;
    return true;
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
    var b = region("board"), open = draftOpenOut(openState);
    var prefix = inlineEditor() ? "" : selectionPrefix(bselections);
    var shift = function (r) { return Object.assign({}, r, { start: r.start + prefix.length, end: r.end + prefix.length }); };
    var d = {
      boardIncarnation: typeof boardIncarnation === "string" ? boardIncarnation : null,
      text: prefix + (ctext ? ctext.value : ""),
      capsules: ctext && ctext.wsc ? ctext.wsc.snapshot().map(shift) : [],
      selections: inlineEditor() ? bselections.map(function (s) { return { key: s.key, mentions: s.mentions, comment: s.comment, images: s.images }; }) : [],
      cmd: cmdSel ? { name: cmdSel.name, args: cmdSel.args } : null,
      mentions: mentions.map(function (m) { return shift({ start: m.start, end: m.end, text: m.text }); }),
      answers: b ? boardRead(readAnswers) : {},
      chips: chipList(),
      bmentions: bmentions.slice(),
      closeRequests: closeRequests.map(function (r) { return { topic: r.topic, reason: r.reason }; }),
      wpicks: wpicks.slice(),
      wconsoles: wconsoles.slice(),
      refs: imgs.filter(function (p) { return !!p.ref; }).map(function (p) { return { ref: p.ref, name: p.name, n: p.n }; }),
      textRefs: typeof textRefs !== "undefined" ? textRefs.map(function (r) { return { n: r.n, body: r.body }; }) : [],
      txtSeq: typeof txtSeq === "number" ? txtSeq : 0,
      lost: imgs.filter(function (p) { return !p.ref; }).map(function (p) { return p.n; }),
      open: open,
      tab: live ? grid.getAttribute("data-tab") || "" : ""
    };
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
    return JSON.stringify([record && draftProjection(record.draft),images.map(function (p) { return [p.n, p.name]; }), [...states]]);
  }
  function saveDraft() {
    if (!draftStore || !draftLoaded || restoring || draftDetached) return Promise.resolve(!draftUnsaved);
    clearTimeout(draftTimer);
    draftTimer = null;
    var row = rid, live = typeof sessionCurrent === "function" ? sessionCurrent() : function () { return true; };
    var d = readDraft(), previous = draftLegacy;
    delete d.stamp;
    if (draftCancelReceipts.length) d.cancelReceipts = draftCancelReceipts;
    var projection = draftProjection(d);
    var stamp = Date.now().toString(36) + "-" + Math.random().toString(36).slice(2);
    var images = ctext ? imgs.filter(function (p) { return !p.ref && p.blob; }).map(savedImage) : draftRetainedImages;
    images.forEach(function (p) {
      draftKnow(p.id);
      draftContentKey(p).then(function (key) { if (live()) draftKnow(p.id, key); });
    });
    var deliveries = outbox.filter(function (m) { return !m.acked; }).map(function (m) {
      var body = Object.assign({}, m.body);
      delete body.images;
      return { id: m.recoveryID, state: m.recoveryState === "queued" ? "queued" : "unknown",
        body: body, back: m.back, pics: m.pics.map(savedImage) };
    });
    // Keep the old pre-send projection until the recovery record commits.
    // A POST starts only after this transaction (including its mirror).
    // A completed send may be the last IndexedDB record for this session.
    // Confirm the new legacy projection before dropping that recovery copy.
    // A draft with images mirrors only once its record is accepted: a
    // refused merge must leave the committed record's projection in place.
    var mirrorNow = !deliveries.length && !images.length;
    var textSaved = mirrorNow && saveLegacyDraft(d, projection, row);
    // A mirror written after its commit carries that write's stamp: its
    // completion can reach this renderer after another window committed and
    // mirrored, and a restore then trusts the row over the stamped mirror.
    // record.projection is the exact mirror string, so pages that compare it
    // with the legacy draft still match.
    var mirror = Object.assign({}, d, { stamp: stamp }), written = mirrorNow ? projection : draftProjection(mirror);
    function mirrorLegacy() { return mirrorNow ? saveLegacyDraft(d, projection, row) : saveLegacyDraft(mirror, written, row); }
    var missingBlob = (d.lost || []).some(function (number) {
      return !images.some(function (image) { return image.n === number; });
    });
    var hasDraft = !WsRail.emptyDraft(Object.assign({}, d, { open: {}, tab: "" }));
    var rich = !!(images.length || deliveries.length || mirrorNow && !textSaved && hasDraft);
    // mine lists the images this draft saved: only they answer its
    // markers on restore; another window's images come back loose.
    var record = rich ? {
      base: previous, projection: written, draft: d, images: images,
      mine: images.map(function (p) { return p.id; })
    } : null;
    var states = new Map(deliveries.map(function (m) { return [m.id, m.state]; }));
    var key = draftRecoveryKey(record, states);
    var clean = draftRecoveryKey(null, new Map());
    if (key === draftCommitted && !draftWrite) {
      draftUnsaved = missingBlob || !(textSaved || rich || !hasDraft || saveLegacyDraft(d, projection, row));
      return Promise.resolve(!draftUnsaved);
    }
    if (draftWrite) {
      if (key === draftWriteKey) return draftWrite;
      return draftWrite.then(saveDraft);
    }
    if (key === clean && draftCommitted === null && !draftWrite) {
      draftUnsaved = missingBlob || !textSaved && hasDraft;
      return Promise.resolve(!draftUnsaved);
    }
    draftUnsaved = true;
    if (!draftDB) {
      // No recovery record can hold the images: keep the text at least.
      if (!deliveries.length) saveLegacyDraft(d, projection, row);
      return Promise.resolve(false);
    }
    var before = draftDeliveryState, conflicts = [], pass = null;
    draftDeliveryState = states;
    // mergeImages merges this renderer's images into the row's active
    // record. Another window may have committed images this one never
    // loaded: their bytes are kept, and a restore reattaches them as loose
    // markers. looseKeys are the content keys of the row's ID-less entries in
    // order, and ownKeys those of images; without them (null) every ID-less
    // entry is carried over as it is.
    function mergeImages(existing, looseKeys, ownKeys) {
      var current = existing && existing.active, active = record;
      var removed = new Set(existing && Array.isArray(existing.removed) ? existing.removed : []);
      var own = new Set(), lift = [], bury = [], loose = [], foreign = [], held = new Set(), at = 0;
      images.forEach(function (p) {
        own.add(p.id);
        if (!draftTombstoned.has(p.id)) return;
        lift.push(p.id);
        removed.delete(p.id);
        removed.delete(draftKnownImages.get(p.id));
      });
      draftKnownImages.forEach(function (key, id) {
        if (own.has(id)) return;
        if (!draftTombstoned.has(id)) { bury.push(id); removed.add(id); }
        if (key && removed.has(id)) removed.add(key);
      });
      var kept = function (p) { return !removed.has(p.id); };
      images.forEach(function (p, i) { if (ownKeys && ownKeys[i] && kept(p)) held.add(ownKeys[i]); });
      (current && Array.isArray(current.images) ? current.images : []).forEach(function (p) {
        if (!p) return;
        if (p.id) {
          if (!draftKnownImages.has(p.id) && kept(p)) foreign.push(p);
          return;
        }
        loose.push(p);
        var key = looseKeys && looseKeys[at++] || "";
        if (!key) { foreign.push(p); return; }
        // The same bytes this renderer's record holds (a restored copy keeps
        // the legacy ID of its first slot after a renumber), or removed bytes.
        if (held.has(key) || own.has("legacy:" + key) || removed.has(key)) return;
        held.add(key);
        foreign.push(Object.assign({}, p, { id: "legacy:" + key }));
      });
      if (foreign.length || record && !record.images.every(kept)) {
        active = Object.assign({}, record || { base: previous, projection: written, draft: d, images: [], mine: [] });
        active.images = active.images.filter(kept).concat(foreign);
      }
      // Two windows' images may merge past what one message carries
      // (IMG_MAX, wsinbox.MaxImages). Nothing saved is dropped to fit: the
      // row keeps its images and this save reports failure, so this window
      // holds its draft as unsaved until images are removed.
      var full = !!(foreign.length && active.images.length > IMG_MAX);
      if (full) active = Object.assign({}, current, { images: current.images.filter(function (p) { return !p || !p.id || kept(p); }) });
      return { active: active, removed: Array.from(removed).slice(-DRAFT_TOMBSTONES), full: full, lift: lift, bury: bury, loose: loose };
    }
    function settleTombstones(merge) {
      merge.lift.forEach(function (id) { draftTombstoned.delete(id); });
      merge.bury.forEach(function (id) { draftTombstoned.add(id); });
    }
    var first = draftTransaction(true, function (existing) {
      var merged = Object.assign({}, existing && existing.deliveries);
      before.forEach(function (state, id) {
        if (!states.has(id) && merged[id] && merged[id].state === state) delete merged[id];
      });
      deliveries.forEach(function (m) {
        var previous = before.get(m.id);
        if (m.state === previous) return;
        // Another renderer may have started or already finished this queued
        // request. Only one transaction may claim its shared queued row.
        if (previous === "queued" && (!merged[m.id] || merged[m.id].state !== "queued")) {
          conflicts.push(m.id);
          states.delete(m.id);
          return;
        }
        merged[m.id] = m;
      });
      pass = mergeImages(existing, null, null);
      if (!pass.active && !Object.keys(merged).length && !pass.removed.length) return null;
      // stamp marks this write: a second pass applies only to the row as
      // this one left it (an older page's write drops the field).
      return { active: pass.active, deliveries: merged, removed: pass.removed, stamp: stamp };
    }, row);
    // The first write starts at once (it may run on pagehide) and carries
    // every ID-less entry over. Then their bytes are read and, while no
    // other write came between, a second pass drops the copies of this
    // renderer's own or removed bytes and gives the rest their legacy ID.
    // superseded is set when another write replaced the row while this one
    // read bytes: that writer has mirrored its own newer projection, which
    // this renderer's late mirror must not overwrite.
    var superseded = false;
    // A session swap since leaves the write its own row and nothing else:
    // the tombstones and state it would settle are the next session's.
    var write = first.then(function () {
      if (!live()) return pass;
      settleTombstones(pass);
      if (!pass.loose.length) return pass;
      return Promise.all([Promise.all(pass.loose.map(draftContentKey)), Promise.all(images.map(draftContentKey))]).then(function (keys) {
        var second = null;
        return draftTransaction(true, function (existing) {
          if (!existing || existing.stamp !== stamp) { superseded = true; return undefined; }
          if (!keys[0].some(Boolean)) return undefined;
          second = mergeImages(existing, keys[0], keys[1]);
          return { active: second.active, deliveries: existing.deliveries, removed: second.removed, stamp: stamp };
        }, row).then(function () {
          if (!second || !live()) return pass;
          settleTombstones(second);
          return second;
        }, function () { return pass; });
      });
    }).then(function (merge) {
      // Overtaken by a swap, the committed row still gets its mirror (under
      // row), and nothing of the next session's changes.
      if (!live()) { if (!merge.full && !superseded) draftStore.save(row, mirrorNow ? d : mirror); return true; }
      if (draftWrite !== write) return true;
      draftWrite = null;
      conflicts.forEach(function (id) {
        var delivery = outbox.find(function (m) { return m.recoveryID === id; });
        if (delivery) delivery.recoveryConflict = true;
      });
      if (merge.full) { draftUnsaved = true; return false; }
      draftCommitted = draftRecoveryKey(record, states);
      // A superseded save's mirror would only be outranked by the row.
      draftUnsaved = missingBlob || !superseded && !mirrorLegacy() && !rich && hasDraft;
      return !draftUnsaved;
    }, function () {
      if (draftWrite === write && live()) {
        draftWrite = null;
        draftDeliveryState = before;
      }
      return false;
    });
    draftWrite = write;
    draftWriteKey = key;
    return write;
  }
  function queueDraft() {
    if (!draftStore || restoring || draftDetached) return;
    clearTimeout(draftTimer);
    draftTimer = setTimeout(saveDraft, 400);
  }
  function restoreDraftMarkers(nums) {
    if (!nums.length) return;
    var start = ctext.selectionStart, end = ctext.selectionEnd, length = ctext.value.length;
    ctext.setSelectionRange(length, length);
    insertMarkers(nums);
    ctext.setSelectionRange(start, end);
  }
  function startDraftRecovery() {
    if (!draftStore) return;
    // A recovery a session swap overtook stops where it is: what it read is
    // the old session's, and the next session's boot runs its own.
    var row = rid, live = typeof sessionCurrent === "function" ? sessionCurrent() : function () { return true; };
    var legacy = draftStore.load(row);
    draftCancelReceipts = [];
    draftLegacy = draftProjection(legacy);
    if (grid) grid.inert = true;
    draftReady = draftDatabase().then(function (db) {
      if (!live()) return null;
      draftDB = db;
      return db ? draftTransaction(false, null, row, db, true).catch(function () {
        if (live()) draftDB = null;
        return null;
      }) : null;
    }).then(function (records) {
      if (!records) return { record: null, keys: [] };
      var record = records[0];
      var stored = live() && record && record.active && Array.isArray(record.active.images) ? record.active.images : [];
      return Promise.all(stored.map(draftContentKey)).then(function (keys) { return { record: record, keys: keys, cancels: records[1] }; });
    }).then(function (loaded) {
      if (!live()) return;
      var record = loaded.record, active = record && record.active, removed = new Set(record && Array.isArray(record.removed) ? record.removed : []);
      if (active && Array.isArray(active.images)) {
        // An ID-less entry takes its legacy ID from its bytes; one that
        // repeats a kept image's bytes, or matches removed bytes, is a copy.
        var seen = new Set(), images = [];
        active.images.forEach(function (p, i) {
          if (p && p.id && !removed.has(p.id)) { seen.add(p.id); if (loaded.keys[i]) seen.add(loaded.keys[i]); }
        });
        active.images.forEach(function (p, i) {
          var key = loaded.keys[i];
          if (!p || (p.id ? removed.has(p.id) : key && (removed.has(key) || seen.has(key) || seen.has("legacy:" + key)))) return;
          if (!p.id && key) seen.add(key);
          var image = Object.assign({}, p, { id: p.id || (key ? "legacy:" + key : "") });
          if (!image.id && !ctext) savedImage(image);
          draftKnow(image.id, key);
          images.push(image);
        });
        active = Object.assign({}, active, { images: images });
      }
      // A stamped legacy draft is a new page's mirror, which may have landed
      // after a newer window's: between new pages the row decides. An older
      // page writes it without a stamp, and an edit it made shows as a
      // projection matching neither the row's base nor its projection.
      var stampedLegacy = !!(legacy && typeof legacy.stamp === "string");
      var useActive = active && (stampedLegacy || draftLegacy === active.base || draftLegacy === active.projection);
      var prepared = useActive ? active.draft : legacy;
      if (!ctext) {
        draftRetained = prepared && boardDraft(JSON.parse(JSON.stringify(prepared)));
        draftRetainedImages = active ? active.images : [];
      }
      restoreDraft(prepared, useActive ? active.images : [], useActive && Array.isArray(active.mine) ? new Set(active.mine) : null);
      if (active && !useActive && ctext) {
        // An older page used the legacy draft in the meantime. Keep its
        // current text and put the retained blobs back under new markers.
        var nums = active.images.map(function (p) {
          var image = loadDraftImage(p);
          image.n = nextNum();
          imgs.push(image);
          return image.n;
        });
        restoreDraftMarkers(nums);
        renderImgs();
      }
      var deliveries = ctext ? Object.values(record && record.deliveries || {}) : [];
      deliveries.forEach(function (m) { draftDeliveryState.set(m.id, m.state); });
      restoreDeliveries(deliveries);
      if (record) draftCommitted = draftRecoveryKey(active || null, draftDeliveryState);
      if (ctext) {
        var storedCancels = loaded.cancels && loaded.cancels.entries;
        var cancels = Object.assign({}, storedCancels, readCancelJournal(row));
        var ids = Object.keys(cancels);
        var applied = prepared && Array.isArray(prepared.cancelReceipts) ? prepared.cancelReceipts : [];
        var replay = ids.filter(function (id) { return !applied.includes(id); });
        if (replay.length) restoreHeld(replay.map(function (id) { return cancels[id]; }));
        draftCancelReceipts = ids;
      }
    }).finally(function () {
      if (!live()) return;
      draftLoaded = true;
      if (grid) grid.inert = false;
      if (!draftDetached && ctext) {
        var receipts = draftCancelReceipts, db = draftDB;
        var saved = saveDraft();
        if (receipts.length) saved.then(function (ok) {
          if (!ok) return;
          return clearCancelJournal(row, receipts, db).then(function (cleared) {
            if (cleared && live() && draftCancelReceipts === receipts) draftCancelReceipts = [];
          });
        }).catch(function () {});
      }
    });
  }
  function boardDraft(d) {
    if (d && typeof d.boardIncarnation === "string" && d.boardIncarnation !== boardIncarnation) {
      // Keep free text and image references, never reattach replaced IDs.
      var text = d.text || "", ranges = Array.isArray(d.capsules) ? d.capsules.slice() : [];
      ranges.filter(function (r) { return /^(answer|topic-note|mention)$/.test(r.kind); }).reverse().forEach(function (cut) {
        text = text.slice(0, cut.start) + text.slice(cut.end);
        ranges = ranges.filter(function (r) { return r !== cut && (r.end <= cut.start || r.start >= cut.end); }).map(function (r) {
          return r.start >= cut.end ? Object.assign({}, r, { start: r.start - (cut.end - cut.start), end: r.end - (cut.end - cut.start) }) : r;
        });
      });
      return Object.assign({}, d, { boardIncarnation: boardIncarnation, text: text, capsules: ranges, selections: [], answers: {}, chips: [], bmentions: [], closeRequests: [] });
    }
    return d;
  }
  // restoreDraft restores saved with recoveredImages. With mine (the IDs
  // the draft saved; an older page's record has none) only those images
  // answer the draft's markers by number, the rest come back loose.
  function restoreDraft(saved, recoveredImages, mine) {
    var d = boardDraft(saved);
    recoveredImages = recoveredImages || [];
    if (!d) return;
    var savedText = typeof d.text === "string" ? d.text : "";
    restoring = true;
    var bound = function (p) { return !mine || mine.has(p.id); };
    try {
      var available = new Set(recoveredImages.filter(bound).map(function (p) { return p.n; }));
      var lost = (Array.isArray(d.lost) ? d.lost : []).filter(function (n) { return !available.has(n); });
      var named = "";
      // Keep bundles in existing text storage. Extract before stripping lost
      // markers so quoted source and memo markers are never touched.
      var split = splitSelectionText(typeof d.text === "string" ? d.text : "");
      d.text = split.text;
      d.mentions = selectionRanges(d.mentions, split.cuts);
      d.capsules = selectionRanges(d.capsules, split.cuts);
      if (inlineEditor() && Array.isArray(d.selections)) bselections = d.selections.filter(function (s) { return s && s.key && Array.isArray(s.mentions) && Array.isArray(s.images); });
      if (Array.isArray(d.sel)) {
        var caret = selectionRanges([{ start: d.sel[0], end: d.sel[1] }], split.cuts)[0];
        d.sel = caret ? [caret.start, caret.end] : [0, 0];
      }
      if (!bselections.length) bselections = split.groups.map(function (s) {
        s.images = s.images.filter(function (n) { return lost.indexOf(n) < 0; });
        return s;
      });
      bselections.forEach(function (s) { named += "\n" + s.images.map(marker).join(" "); });
      // Restore the editor before board controls reconcile their answers;
      // otherwise their upserts would consume the empty composer caret.
      if (ctext && typeof d.text === "string" && d.text && inlineEditor()) {
        ctext.value = WsRail.stripMarkers(d.text, [], lost).text;
        ctext.wsc.restore(window.WsCapsules.stripMarkers(d.text, d.capsules, lost).ranges);
      }
      if (cchips) renderChips();
      // A lost image's marker leaves the notes as it leaves the text; what
      // the restored notes still name may bring a reference image back.
      var unlost = function (note) { return typeof note === "string" && note ? WsRail.stripMarkers(note, [], lost).text : note; };
      if (d.answers && typeof d.answers === "object") Object.keys(d.answers).forEach(function (k) {
        var a = d.answers[k];
        if (a && a.note) {
          if (a.capsules && window.WsCapsules) a.capsules = window.WsCapsules.stripMarkers(a.note, a.capsules, lost).ranges;
          a.note = unlost(a.note); named += "\n" + a.note;
        }
      });
      if (Array.isArray(d.chips)) d.chips.forEach(function (c) { if (c && c.note) { c.note = unlost(c.note); named += "\n" + c.note; } });
      if (d.open && typeof d.open === "object") {
        // A panel folded by hand outranks a draft saved while it was open.
        draftOpenIn(openState, d.open, function (k) { return (k.indexOf("k:entry:") === 0 || k.indexOf("k:panel:") === 0) && shutHas(rid + "/" + k.slice(2)); });
        restoreOpen(doc);
      }
      var b = region("board");
      if (b && d.answers && typeof d.answers === "object") {
        boardBoxes().forEach(function (box) { writeAnswers(box, d.answers); });
        if (window.wbForm) window.wbForm();
      }
      if (cchips && Array.isArray(d.chips)) {
        d.chips.forEach(function (c) { if (c && c.id && !chips[c.id]) { putChip(c); setItem(c.id, c); } });
        syncChips();
      }
      if (cchips && !closeRequests.length && validCloseRequests(d.closeRequests).length) {
        closeRequests = validCloseRequests(d.closeRequests);
        renderChips();
      }
      if (cchips && !bmentions.length && validMentions(d.bmentions).length) {
        bmentions = validMentions(d.bmentions);
        renderChips();
      }
      if (cchips && !wpicks.length && !wconsoles.length && (validPicks(d.wpicks).length || validConsoles(d.wconsoles).length)) {
        wpicks = validPicks(d.wpicks);
        wconsoles = validConsoles(d.wconsoles);
        renderChips();
      }
      if (ccmd && !cmdSel && d.cmd && typeof d.cmd.name === "string" && d.cmd.name) setCommand(d.cmd.name, d.cmd.args);
      if (ctext && typeof d.text === "string" && d.text && (!ctext.value || inlineEditor())) {
        var s = WsRail.stripMarkers(d.text, Array.isArray(d.mentions) ? d.mentions : [], lost);
        ctext.value = s.text;
        if (ctext.wsc) ctext.wsc.restore(window.WsCapsules.stripMarkers(d.text, d.capsules, lost).ranges);
        mentions = s.mentions.filter(function (m) { return liveMention(m, s.text); });
        mentionWas = ctext.value;
        named += "\n" + s.text;
        grow();
        paintMentions();
        if (typeof syncAutoMultilineFromValue === "function") syncAutoMultilineFromValue();
        if (Array.isArray(d.sel)) { try { ctext.setSelectionRange(d.sel[0], d.sel[1]); } catch (e) { /* out of range */ } }
      }
      if (ctext) {
        (Array.isArray(d.refs) ? d.refs : []).forEach(function (p) {
          if (!p || !p.ref || !markerNums(named)[p.n] || imgs.some(function (q) { return q.n === p.n; })) return;
          imgs.push({ name: p.name || p.ref, url: attachSrc(p.ref), data: null, ref: p.ref, n: p.n });
          imgSeq = Math.max(imgSeq, p.n);
        });
        var loose = [];
        // Another window's image never takes a number the draft names, even
        // one whose own image is gone: it comes back past all of them.
        if (mine) Object.keys(markerNums(savedText + named)).concat(Array.isArray(d.lost) ? d.lost : []).forEach(function (n) { imgSeq = Math.max(imgSeq, +n || 0); });
        recoveredImages.filter(bound).concat(recoveredImages.filter(function (p) { return !bound(p); })).forEach(function (p) {
          var image = loadDraftImage(p), occupied = !bound(p) || imgs.some(function (other) { return other.n === p.n; });
          if (occupied) image.n = nextNum();
          // A paste may still belong to an open selection editor. Reattach
          // unreferenced blobs to the composer when restoring the session.
          if (occupied || !markerNums(named)[p.n]) loose.push(image.n);
          imgs.push(image);
          imgSeq = Math.max(imgSeq, image.n);
        });
        restoreDraftMarkers(loose);
        imgs.sort(function (a, b) { return a.n - b.n; });
        if (typeof textRefs !== "undefined" && typeof textMarkerNums === "function") {
          if (typeof d.txtSeq === "number" && d.txtSeq > txtSeq) txtSeq = d.txtSeq;
          var haveTxt = textMarkerNums(ctext.value);
          (Array.isArray(d.textRefs) ? d.textRefs : []).forEach(function (r) {
            if (!r || !(r.n >= 1) || typeof r.body !== "string" || !haveTxt[r.n] || textRefs.some(function (x) { return x.n === r.n; })) return;
            textRefs.push({ n: r.n, body: r.body, bytes: utf8ByteLen(r.body), lines: countTextRefLines(r.body) });
            txtSeq = Math.max(txtSeq, r.n);
          });
          textRefs.sort(function (a, b) { return a.n - b.n; });
        }
        renderImgs();
      }
      if (live && d.tab === "board") setTab("board");
      if (lost.length) noteWarn(wsT("js.draft.imgslost", lost.length));
    } finally {
      restoring = false;
    }
  }
  // Cancels are recovery deltas, separate from the stamped draft mirror.
  // Replay against the authoritative draft, which can still hold IDB blobs.
  // Keep a receipt in that draft until the journal entries can be removed.
  var cancelJournalIDs = new WeakMap();
  function cancelJournalKey(row) { return "ws.dashboard.draft-cancel." + row; }
  function readCancelJournal(row) {
    try { return JSON.parse(railStore.load(cancelJournalKey(row))) || {}; }
    catch (e) { return {}; }
  }
  function writeCancelJournal(row, entries) {
    try { return railStore.save(cancelJournalKey(row), Object.keys(entries).length ? JSON.stringify(entries) : null) !== false; }
    catch (e) { return false; }
  }
  function clearCancelJournal(row, ids, db) {
    function rest(entries) {
      var next = Object.assign({}, entries);
      ids.forEach(function (id) { delete next[id]; });
      return next;
    }
    var entries = readCancelJournal(row);
    var local = !ids.some(function (id) { return Object.hasOwn(entries, id); }) || writeCancelJournal(row, rest(entries));
    if (!db) return Promise.resolve(local);
    return draftTransaction(true, function (stored) {
      if (!stored) return undefined;
      var next = rest(stored.entries);
      return Object.keys(next).length ? { entries: next } : null;
    }, ["cancel", row], db).then(function () { return local; }, function () { return false; });
  }
  function persistCancelRestores(syncOnly, attempted) {
    var pending = window.wsPendingCancelRestores;
    if (!draftStore || !pending || !pending.size) return Promise.resolve();
    attempted = attempted || new Set();
    var writes = [], database;
    pending.forEach(function (list, row) {
      var batch = list.filter(function (res) { return !attempted.has(res); }), entries = {};
      if (!batch.length) return;
      batch.forEach(function (res) {
        attempted.add(res);
        var id = cancelJournalIDs.get(res);
        if (!id) {
          id = Date.now().toString(36) + "-" + Math.random().toString(36).slice(2);
          cancelJournalIDs.set(res, id);
        }
        entries[id] = res;
      });
      function committed() {
        if (pending.get(row) !== list) return;
        batch.forEach(function (res) {
          var i = list.indexOf(res);
          if (i >= 0) list.splice(i, 1);
        });
        if (!list.length) pending.delete(row);
      }
      if (writeCancelJournal(row, Object.assign(readCancelJournal(row), entries))) { committed(); return; }
      if (syncOnly) return;
      database = database || (draftDB ? Promise.resolve(draftDB) : draftDatabase());
      writes.push(database.then(function (db) {
        if (!db) return;
        return draftTransaction(true, function (stored) {
          return { entries: Object.assign({}, stored && stored.entries, entries) };
        }, ["cancel", row], db).then(committed);
      }).catch(function () {}));
    });
    // A cancel can complete while another RID's transaction is in flight.
    return writes.length ? Promise.all(writes).then(function () {
      return persistCancelRestores(syncOnly, attempted);
    }) : Promise.resolve();
  }
  window.wsPersistCancelRestores = persistCancelRestores;
  if (draftStore) {
    ["input", "change", "click", "toggle"].forEach(function (t) { doc.addEventListener(t, queueDraft, true); });
    window.addEventListener("pagehide", function () { persistCancelRestores(true); saveDraft(); });
    doc.addEventListener("visibilitychange", function () { if (doc.hidden) saveDraft(); });
    window.addEventListener("beforeunload", WsRail.leaveGuard(function () {
      persistCancelRestores(true); saveDraft();
      return draftUnsaved;
    }));
  }
  async function persistForWindowClose() {
    await draftReady;
    return (await saveDraft()) && !draftUnsaved;
  }
  if (framed) {
    window.wsSaveSessionDraft = saveDraft;
    window.wsPersistDraftForWindowClose = persistForWindowClose;
    window.wsPrepareSessionLeave = async function () {
      await draftReady;
      await saveDraft();
      return draftUnsaved || outboxInFlight();
    };
    window.wsFinishSessionLeave = function () {
      draftDetached = true;
      clearTimeout(draftTimer);
    };
    window.wsCanCacheSession = function () {
      saveDraft();
      // Tool runtimes cannot be frozen by ordinary page code.
      return !!rid && draftLoaded && !draftUnsaved && !outboxInFlight() &&
        !q('iframe:not(.doc-frame), .bcard, .fpane[data-max]').length && !visible(fpane) && !tkBusy &&
        (!window.WsTerm || (window.WsTerm.cacheSafe && window.WsTerm.cacheSafe())) && !Object.keys(supChats).length;
    };
  }

