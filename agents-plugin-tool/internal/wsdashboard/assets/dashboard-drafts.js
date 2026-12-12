  // --- per-session drafts ---------------------------------------------------------
  // Keep the legacy text projection readable by older dashboard pages.
  // Blobs and delivery records live separately in browser-owned IndexedDB.
  var draftStore = WsRail && rid && !shell && mode !== "history" ? WsRail.drafts(railStore) : null;
  var draftTimer = null, restoring = false, draftUnsaved = false, draftDetached = false;
  var draftDB = null, draftReady = null, draftLoaded = false;
  var draftLegacy = null, draftCommitted = null, draftWrite = null, draftWriteKey = "";
  var draftDeliveryState = new Map(), draftRetained = null, draftRetainedImages = [], draftRetainedTextFiles = [];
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
      var cancels = withCancels && readCancelRecords(store, key);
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
    if (!f.id) f.id = Date.now().toString(36) + "-" + Math.random().toString(36).slice(2);
    return { id: f.id, n: f.n, name: f.name || "", bytes: f.bytes || 0, lines: f.lines || 0, ref: f.ref || "", blob: f.ref ? null : (f.blob || null) };
  }
  function loadDraftTextFile(f) {
    return {
      id: f.id || "", n: f.n, name: f.name || "",
      bytes: f.bytes || (f.blob ? f.blob.size : 0),
      lines: f.lines || 0, ref: f.ref || "",
      blob: f.ref ? null : (f.blob || null)
    };
  }
  function stripLostTextMarkers(text, mentionList, lostNums) {
    if (!lostNums || !lostNums.length) return { text: text, mentions: (mentionList || []).slice() };
    var want = {};
    lostNums.forEach(function (n) { want[n] = true; });
    var re = /\[Text #([1-9][0-9]{0,5})\] ?/g, m, cuts = [];
    while ((m = re.exec(text))) if (want[+m[1]]) cuts.push([m.index, m.index + m[0].length]);
    if (!cuts.length) return { text: text, mentions: (mentionList || []).slice() };
    var out = "", at = 0;
    cuts.forEach(function (c) { out += text.slice(at, c[0]); at = c[1]; });
    out += text.slice(at);
    var kept = [];
    (mentionList || []).forEach(function (mn) {
      var shift = 0, cut = false;
      cuts.forEach(function (c) {
        if (c[1] <= mn.start) shift += c[1] - c[0];
        else if (c[0] < mn.end) cut = true;
      });
      if (!cut) kept.push({ start: mn.start - shift, end: mn.end - shift, text: mn.text });
    });
    return { text: out, mentions: kept };
  }
  function stripLostTextCapsules(text, ranges, lostNums) {
    if (!lostNums || !lostNums.length || !window.WsCapsules) return ranges || [];
    var out = window.WsCapsules.valid(text, ranges);
    var want = {};
    lostNums.forEach(function (n) { want[n] = true; });
    var re = /\[Text #([1-9][0-9]{0,5})\] ?/g, m, cuts = [];
    while ((m = re.exec(text))) if (want[+m[1]]) cuts.push([m.index, m.index + m[0].length]);
    cuts.reverse().forEach(function (cut) {
      out = out.filter(function (r) { return r.end <= cut[0] || r.start >= cut[1]; }).map(function (r) {
        r = Object.assign({}, r);
        if (r.start >= cut[1]) { r.start -= cut[1] - cut[0]; r.end -= cut[1] - cut[0]; }
        return r;
      });
    });
    return out;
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
      refs: imgs.filter(function (p) { return !!p.ref; }).map(function (p) { return { ref: p.ref, name: p.name, n: p.n }; }),
      textRefs: typeof textRefs !== "undefined" ? textRefs.map(function (r) { return { n: r.n, body: r.body }; }) : [],
      textFiles: typeof textFiles !== "undefined" ? textFiles.map(function (f) {
        var o = { n: f.n, name: f.name || "", bytes: f.bytes || 0, lines: f.lines || 0 };
        if (f.ref) o.ref = f.ref;
        return o;
      }) : [],
      txtSeq: typeof txtSeq === "number" ? txtSeq : 0,
      lost: imgs.filter(function (p) { return !p.ref; }).map(function (p) { return p.n; }),
      lostTextFiles: typeof textFiles !== "undefined" ? textFiles.filter(function (f) { return !f.ref; }).map(function (f) { return f.n; }) : [],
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
    var tfiles = record && Array.isArray(record.textFiles) ? record.textFiles : [];
    return JSON.stringify([record && draftProjection(record.draft), images.map(function (p) { return [p.n, p.name]; }), tfiles.map(function (f) { return [f.n, f.name, f.bytes]; }), [...states]]);
  }
  function saveDraft() {
    if (!draftStore || !draftLoaded || restoring || draftDetached) return Promise.resolve(!draftUnsaved);
    var saved = commitDraft();
    retireSavedCancels(saved);
    return saved;
  }
  function commitDraft() {
    clearTimeout(draftTimer);
    draftTimer = null;
    var row = rid, live = typeof sessionCurrent === "function" ? sessionCurrent() : function () { return true; };
    var d = readDraft(), previous = draftLegacy;
    delete d.stamp;
    delete d.cancelReceipts;
    if (draftCancelReceipts.length) d.cancelReceipts = draftCancelReceipts;
    var projection = draftProjection(d);
    var stamp = Date.now().toString(36) + "-" + Math.random().toString(36).slice(2);
    var images = ctext ? imgs.filter(function (p) { return !p.ref && p.blob; }).map(savedImage) : draftRetainedImages;
    var savedTFiles = ctext && typeof textFiles !== "undefined" ? textFiles.filter(function (f) { return !f.ref && f.blob; }).map(savedTextFile) : draftRetainedTextFiles;
    images.concat(savedTFiles).forEach(function (p) {
      draftKnow(p.id);
      draftContentKey(p).then(function (key) { if (live()) draftKnow(p.id, key); });
    });
    var deliveries = outbox.filter(function (m) { return !m.acked; }).map(function (m) {
      var body = Object.assign({}, m.body);
      delete body.images;
      delete body.textFiles;
      return { entryID: m.id, id: m.recoveryID, state: m.recoveryState === "queued" ? "queued" : "unknown",
        body: body, back: m.back, pics: m.pics.map(savedImage), tfiles: (m.tfiles || []).map(savedTextFile) };
    });
    // Commit blob recovery before allowing the POST.
    var mirrorNow = !deliveries.length && !images.length && !savedTFiles.length;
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
    }) || (d.lostTextFiles || []).some(function (number) {
      return !savedTFiles.some(function (tf) { return tf.n === number; });
    });
    var hasDraft = !WsRail.emptyDraft(Object.assign({}, d, { open: {}, tab: "" }));
    var rich = !!(images.length || savedTFiles.length || deliveries.length || mirrorNow && !textSaved && hasDraft);
    // mine lists the images this draft saved: only they answer its
    // markers on restore; another window's images come back loose.
    var record = rich ? {
      base: previous, projection: written, draft: d, images: images, textFiles: savedTFiles,
      textMine: savedTFiles.map(function (f) { return f.id; }),
      mine: images.map(function (p) { return p.id; })
    } : null;
    var states = new Map(deliveries.map(function (m) { return [m.id, m.state]; }));
    var key = draftRecoveryKey(record, states) + (deliveries.length ? JSON.stringify(deliveries.map(function (m) { return m.entryID; })) : "");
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
    function mergeImages(existing, looseKeys, ownKeys) {
      var current = existing && existing.active, active = record;
      if (active) active = Object.assign({}, active, { images: active.images.concat(active.textFiles || []) });
      var imageOnly = images;
      images = images.concat(savedTFiles);
      if (current) current = Object.assign({}, current, { images: (current.images || []).concat(current.textFiles || []) });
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
      if (foreign.length || active && !active.images.every(kept)) {
        active = Object.assign({}, active || { base: previous, projection: written, draft: d, images: [], mine: [] });
        active.images = (active.images || []).filter(kept).concat(foreign);
      }
      // Two windows' images may merge past what one message carries
      // (IMG_MAX, wsinbox.MaxImages). Nothing saved is dropped to fit: the
      // row keeps its images and this save reports failure, so this window
      // holds its draft as unsaved until images are removed.
      var full = !!(foreign.length && active.images.length > IMG_MAX);
      if (full) active = Object.assign({}, current, { images: current.images.filter(function (p) { return !p || !p.id || kept(p); }) });
      if (active) {
        var all = active.images;
        active = Object.assign({}, active, {
          images: all.filter(function (p) { return !Object.prototype.hasOwnProperty.call(p, "bytes"); }),
          textFiles: all.filter(function (p) { return Object.prototype.hasOwnProperty.call(p, "bytes"); })
        });
      }
      images = imageOnly;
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
        if (m.state === previous && merged[m.id] && merged[m.id].entryID === m.entryID) return;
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
    var superseded = false;
    // A session swap since leaves the write its own row and nothing else:
    // the tombstones and state it would settle are the next session's.
    var write = first.then(function () {
      if (!live()) return pass;
      settleTombstones(pass);
      if (!pass.loose.length) return pass;
      return Promise.all([Promise.all(pass.loose.map(draftContentKey)), Promise.all(images.concat(savedTFiles).map(draftContentKey))]).then(function (keys) {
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
      draftCommitted = key;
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
        draftRetainedTextFiles = active && Array.isArray(active.textFiles) ? active.textFiles : [];
      }
      var activeTextFiles = active && Array.isArray(active.textFiles) ? active.textFiles : [];
      activeTextFiles.forEach(function (f) { draftKnow(f.id); });
      restoreDraft(prepared, useActive ? active.images : [], useActive && Array.isArray(active.mine) ? new Set(active.mine) : null, useActive ? activeTextFiles : [], useActive && Array.isArray(active.textMine) ? new Set(active.textMine) : null);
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
        if (typeof textFiles !== "undefined" && activeTextFiles.length && typeof insertTextMarker === "function") {
          activeTextFiles.forEach(function (f) {
            if (!f || !f.blob) return;
            var tf = loadDraftTextFile(f);
            tf.n = nextTextNum();
            textFiles.push(tf);
            var start = ctext.selectionStart, end = ctext.selectionEnd, len = ctext.value.length;
            ctext.setSelectionRange(len, len);
            insertTextMarker(tf.n);
            ctext.setSelectionRange(start, end);
          });
        }
        renderImgs();
      }
      var deliveries = ctext ? Object.values(record && record.deliveries || {}) : [];
      deliveries.forEach(function (m) { draftDeliveryState.set(m.id, m.state); });
      restoreDeliveries(deliveries);
      if (record) draftCommitted = draftRecoveryKey(active || null, draftDeliveryState);
      draftCancelReceipts = Array.from(new Set(cancelReceipts(legacy).concat(cancelReceipts(active && active.draft))));
      if (ctext) {
        var cancels = readLocalCancels(row, loaded.cancels || new Map());
        applyCancelRestores(row, cancels);
      }
    }).finally(function () {
      if (!live()) return;
      draftLoaded = true;
      if (grid) grid.inert = false;
      if (!draftDetached && ctext) saveDraft();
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
  // Foreign attachments restore under fresh marker numbers.
  function restoreDraft(saved, recoveredImages, mine) {
    var textMine = arguments[4];
    var d = boardDraft(saved);
    recoveredImages = recoveredImages || [];
    var recoveredTextFiles = Array.isArray(arguments[3]) ? arguments[3] : [];
    var stripLostTxt = typeof stripLostTextMarkers === "function" ? stripLostTextMarkers : function (t, m) { return { text: t, mentions: (m || []).slice() }; };
    var stripLostTxtCap = typeof stripLostTextCapsules === "function" ? stripLostTextCapsules : function (_t, r) { return r || []; };
    if (!d) return;
    var savedText = typeof d.text === "string" ? d.text : "";
    restoring = true;
    var bound = function (p) { return !mine || mine.has(p.id); };
    try {
      var available = new Set(recoveredImages.filter(bound).map(function (p) { return p.n; }));
      var lost = (Array.isArray(d.lost) ? d.lost : []).filter(function (n) { return !available.has(n); });
      var availableTF = new Set(recoveredTextFiles.filter(function (f) { return f && f.blob; }).map(function (f) { return f.n; }));
      var lostTF = (Array.isArray(d.lostTextFiles) ? d.lostTextFiles : []).filter(function (n) { return !availableTF.has(n); });
      var named = "";
      var split = splitSelectionText(typeof d.text === "string" ? d.text : "");
      d.text = split.text;
      d.mentions = selectionRanges(d.mentions, split.cuts);
      d.capsules = selectionRanges(d.capsules, split.cuts);
      if (Array.isArray(d.selections)) bselections = d.selections.filter(function (s) { return s && s.key && Array.isArray(s.mentions) && Array.isArray(s.images); });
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
        var imgStripped0 = WsRail.stripMarkers(d.text, [], lost).text;
        var capStripped0 = window.WsCapsules.stripMarkers(d.text, d.capsules, lost).ranges;
        ctext.value = stripLostTxt(imgStripped0, [], lostTF).text;
        ctext.wsc.restore(stripLostTxtCap(imgStripped0, capStripped0, lostTF));
      }
      composerVoiceInput = typeof d.composerVoiceInput === "boolean" ? d.composerVoiceInput : !!d.voiceInput;
      voiceInputDismissed = typeof d.composerVoiceInput === "boolean" && !!d.voiceInputDismissed;
      recomputeVoiceInput({ skipRender: true, skipDraft: true });
      if (cchips) renderChips();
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
      recomputeVoiceInput({ skipRender: true, skipDraft: true });
      if (cchips) renderChips();
      if (cchips && !closeRequests.length && validCloseRequests(d.closeRequests).length) {
        closeRequests = validCloseRequests(d.closeRequests);
        recomputeVoiceInput({ skipRender: true, skipDraft: true });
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
        var s2 = stripLostTxt(s.text, s.mentions, lostTF);
        ctext.value = s2.text;
        if (ctext.wsc) {
          var cap1 = window.WsCapsules.stripMarkers(d.text, d.capsules, lost).ranges;
          ctext.wsc.restore(stripLostTxtCap(s.text, cap1, lostTF));
        }
        mentions = s2.mentions.filter(function (m) { return liveMention(m, s2.text); });
        mentionWas = ctext.value;
        named += "\n" + s2.text;
        grow();
        paintMentions();
        if (typeof syncAutoMultilineFromValue === "function") syncAutoMultilineFromValue();
        if (Array.isArray(d.sel)) { try { ctext.setSelectionRange(d.sel[0], d.sel[1]); } catch (e) { /* out of range */ } }
      }
      if (ctext) {
        var captureNums = {};
        inlineRows("capture").forEach(function (r) {
          var c = r.payload && r.payload.capture;
          if (c && Number.isSafeInteger(c.image) && c.image > 0) captureNums[c.image] = true;
        });
        lost.forEach(function (n) { deleteMarkers(n); delete captureNums[n]; });
        (Array.isArray(d.refs) ? d.refs : []).forEach(function (p) {
          if (!p || !p.ref || !(markerNums(named)[p.n] || captureNums[p.n]) || imgs.some(function (q) { return q.n === p.n; })) return;
          imgs.push({ name: p.name || p.ref, url: attachSrc(p.ref), data: null, ref: p.ref, n: p.n });
          imgSeq = Math.max(imgSeq, p.n);
        });
        var loose = [];
        // Another window's image never takes a number the draft names, even
        // one whose own image is gone: it comes back past all of them.
        if (mine) Object.keys(Object.assign(markerNums(savedText + named), captureNums)).concat(Array.isArray(d.lost) ? d.lost : []).forEach(function (n) { imgSeq = Math.max(imgSeq, +n || 0); });
        recoveredImages.filter(bound).concat(recoveredImages.filter(function (p) { return !bound(p); })).forEach(function (p) {
          var image = loadDraftImage(p), occupied = !bound(p) || imgs.some(function (other) { return other.n === p.n; });
          if (occupied) image.n = nextNum();
          // A paste may still belong to an open selection editor. Reattach
          // unreferenced blobs to the composer when restoring the session.
          if (occupied || !(markerNums(named)[p.n] || captureNums[p.n])) loose.push(image.n);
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
          if (typeof textFiles !== "undefined") {
            (Array.isArray(d.textFiles) ? d.textFiles : []).forEach(function (f) {
              if (!f || !f.ref || !(f.n >= 1) || !haveTxt[f.n] || textFiles.some(function (x) { return x.n === f.n; }) || textRefs.some(function (x) { return x.n === f.n; })) return;
              textFiles.push({ id: "", n: f.n, name: f.name || "", bytes: +f.bytes || 0, lines: +f.lines || 0, ref: f.ref, blob: null });
              txtSeq = Math.max(txtSeq, f.n);
            });
            var looseTF = [];
            Object.keys(haveTxt).forEach(function (n) { txtSeq = Math.max(txtSeq, +n || 0); });
            recoveredTextFiles.slice().sort(function (a, b) { return Number(!textMine || textMine.has(b.id)) - Number(!textMine || textMine.has(a.id)); }).forEach(function (f) {
              if (!f || !f.blob) return;
              var tf = loadDraftTextFile(f);
              var occupied = textMine && !textMine.has(f.id) || !(tf.n >= 1) || textFiles.some(function (x) { return x.n === tf.n; }) || textRefs.some(function (x) { return x.n === tf.n; });
              if (occupied) tf.n = nextTextNum();
              if (occupied || !haveTxt[tf.n]) looseTF.push(tf.n);
              textFiles.push(tf);
              txtSeq = Math.max(txtSeq, tf.n);
            });
            if (looseTF.length && typeof insertTextMarker === "function") {
              var st0 = ctext.selectionStart, en0 = ctext.selectionEnd, ln0 = ctext.value.length;
              ctext.setSelectionRange(ln0, ln0);
              looseTF.forEach(function (n) { insertTextMarker(n); });
              ctext.setSelectionRange(st0, en0);
            }
            textFiles.sort(function (a, b) { return a.n - b.n; });
          }
        }
        renderImgs();
      }
      if (live && d.tab === "board") setTab("board");
      if (lost.length) noteWarn(wsT("js.draft.imgslost", lost.length));
      if (lostTF.length) noteWarn(wsT("js.draft.textfileslost", lostTF.length));
    } finally {
      restoring = false;
    }
  }
  if (draftStore) {
    ["input", "change", "click", "toggle"].forEach(function (t) { doc.addEventListener(t, queueDraft, true); });
    window.addEventListener("pagehide", function () { persistCancelRestores(true); saveDraft(); });
    doc.addEventListener("visibilitychange", function () { if (doc.hidden) saveDraft(); });
    window.addEventListener("beforeunload", WsRail.leaveGuard(function () {
      persistCancelRestores(true); saveDraft();
      return !draftDetached && draftUnsaved;
    }));
  }
  async function persistForWindowClose() {
    await draftReady;
    return (await saveDraft()) && !draftUnsaved;
  }
  if (framed) {
    window.wsSaveSessionDraft = saveDraft;
    window.wsPersistDraftForWindowClose = persistForWindowClose;
    window.wsPrepareSessionLeave = async function (options) {
      await draftReady;
      // Capture again after every write: input or a cancel restore may arrive
      // while IndexedDB (including protected draft stores) is committing.
      var before, saved;
      do {
        before = JSON.stringify(readDraft());
        saved = await saveDraft();
      } while (saved && before !== JSON.stringify(readDraft()));
      var answers = readDraft().answers;
      var unrepresented = window.WsBoardNotes && window.WsBoardNotes.entries().some(function (entry) {
        if (!entry.text.trim()) return false;
        var key = entry.key.indexOf("item:") === 0 ? entry.key.slice(5) : entry.key.indexOf("topic:") === 0 ? "t:" + entry.key.slice(6) : entry.key;
        return !answers[key] || answers[key].note !== entry.text;
      });
      var needsDecision = !saved || draftUnsaved || outboxUnsent() || unrepresented ||
        !!(window.BoardPopupComposer && window.BoardPopupComposer.shared().isOpen()) ||
        !!(window.WsPreview && window.WsPreview.hasDirty && window.WsPreview.hasDirty());
      return options && options.status ? { saved: saved === true && !draftUnsaved, needsDecision: needsDecision, answers: answers } : needsDecision;
    };
    window.wsFinishSessionLeave = function () {
      draftDetached = true;
      clearTimeout(draftTimer);
      if (window.WsPreview && window.WsPreview.allowUnload) window.WsPreview.allowUnload(true);
    };
    window.wsCanCacheSession = function () {
      saveDraft();
      // Tool runtimes cannot be frozen by ordinary page code.
      return !!rid && draftLoaded && !draftUnsaved && !outboxInFlight() &&
        !(window.WsPreview && window.WsPreview.hasDirty && window.WsPreview.hasDirty()) &&
        !q('iframe:not(.doc-frame), .bcard, .fpane[data-max]').length && !visible(fpane) && !tkBusy &&
        (!window.WsTerm || (window.WsTerm.cacheSafe && window.WsTerm.cacheSafe())) && !Object.keys(supChats).length;
    };
  }

