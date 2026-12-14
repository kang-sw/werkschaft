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

  // Desktop drafts are small mutable state plus opaque Blobs. The legacy
  // database stays at version 1; old pages never open this separate database.
  var draftCaptureDB = null, draftCaptureOpening = null, draftCaptureReadFailed = false, draftCaptureObserved = false;
  var draftCaptureRow = null, draftCaptureBase = null, draftInputKey = null, draftCaptureProtected = false;
  var draftCaptureBlobs = new Map(), draftCaptureBlobBytes = 0;
  var draftRecoveryAction = false, draftActiveAmbiguity = null, draftExitHeld = false;
  var draftCaptureModule = null, draftCaptureLoading = null, draftHeldView = null;
  var draftCaptureKnown = new Set(), draftCaptureRefs = new Set();
  var draftCaptureLocks = new Map(), draftCaptureChannel = null;
  var CAPTURE_SESSION_CAP = 50; // Independent of the legacy 50-session index.
  var CAPTURE_HELD_CAP = 64; // Refuse further edits rather than lose a retained version.
  function captureDatabase() {
    if (draftCaptureDB) return Promise.resolve(draftCaptureDB);
    if (draftCaptureOpening) return draftCaptureOpening;
    draftCaptureOpening = new Promise(function (resolve, reject) {
      if (!window.indexedDB) { resolve(null); return; }
      var req;
      try { req = window.indexedDB.open("ws.dashboard.recovery.capture", 1); }
      catch (e) { reject(e); return; }
      req.onupgradeneeded = function () {
        req.result.createObjectStore("drafts");
        req.result.createObjectStore("sessions");
      };
      req.onsuccess = function () { draftCaptureDB = req.result; resolve(req.result); };
      req.onerror = function () { reject(req.error || new Error("Capture recovery unavailable")); };
      // A blocked open is still pending; IDBRequest.error throws until done.
      req.onblocked = function () { reject(new Error("Capture recovery blocked")); };
    }).catch(function (error) { draftCaptureOpening = null; throw error; });
    return draftCaptureOpening;
  }
  function captureModule() {
    if (draftCaptureModule) return Promise.resolve(draftCaptureModule);
    if (!draftCaptureLoading) {
      var url = root.getAttribute("data-preview-region-module");
      draftCaptureLoading = (url ? import(url) : Promise.reject(new Error("Capture recovery module unavailable"))).then(function (mod) {
        if (!mod.classifyCaptureRecovery || !mod.mergeCaptureDraft) throw new Error("Capture recovery module unavailable");
        draftCaptureModule = mod;
        window.WsCaptureSerialization = mod;
        return mod;
      }).catch(function (error) { draftCaptureLoading = null; throw error; });
    }
    return draftCaptureLoading;
  }
  function captureReadForSave(row, protectedInput, live) {
    // Retry a failed open on each commit. Ordinary drafts retain the legacy
    // localStorage fallback, but a row once observed in this session must
    // never be mistaken for absence while its database is unreadable.
    var observed = draftCaptureObserved;
    return captureDatabase().then(function (db) {
      if (!db && (protectedInput || observed)) throw new Error("Capture recovery unavailable");
      return db ? draftTransaction(false, null, row, db) : null;
    }).then(function (record) {
      if (live()) { draftCaptureReadFailed = false; if (record) draftCaptureObserved = true; }
      return record;
    }, function (error) {
      if (live()) draftCaptureReadFailed = true;
      if (protectedInput || observed) throw error;
      return null;
    });
  }
  function captureLock(row, action) {
    var locks = window.navigator && window.navigator.locks;
    if (locks && locks.request) return locks.request("ws.dashboard.capture." + row, action);
    // IDB readwrite transactions still serialize CAS within each store in
    // older WebViews. Pending handoffs retain both versions across stores.
    var prior = draftCaptureLocks.get(row) || Promise.resolve();
    var next = prior.catch(function () {}).then(action);
    draftCaptureLocks.set(row, next);
    return next.finally(function () { if (draftCaptureLocks.get(row) === next) draftCaptureLocks.delete(row); });
  }
  function captureBroadcast(row) {
    if (draftCaptureChannel) draftCaptureChannel.postMessage({ row: row });
  }
  if (typeof BroadcastChannel === "function") {
    draftCaptureChannel = new BroadcastChannel("ws.dashboard.recovery.capture");
    draftCaptureChannel.onmessage = function (event) {
      if (!event.data || event.data.row !== rid) return;
      // Invalidate only the cached classification. An unchanged UI event
      // remains a no-op; an actual edit always rechecks under the row lock.
      draftCaptureRow = null;
    };
  }
  function captureHash(projection) {
    if (projection === null) return Promise.resolve("");
    var crypto = window.crypto && window.crypto.subtle;
    if (!crypto) return Promise.reject(new Error("Capture recovery digest unavailable"));
    return crypto.digest("SHA-256", new TextEncoder().encode(projection)).then(function (hash) {
      return Array.from(new Uint8Array(hash), function (b) { return b.toString(16).padStart(2, "0"); }).join("");
    });
  }
  function captureProof(regular, cancels, d, hashRequired) {
    // Token, text and hash come from this one projection snapshot. Never
    // reread localStorage after digesting and attach a different token.
    var projection = draftProjection(d);
    return (hashRequired === false ? Promise.resolve("") : captureHash(projection)).then(function (hash) {
      return { stamp: regular && regular.stamp || null, projection: projection, hash: hash,
        deliveries: Object.keys(regular && regular.deliveries || {}).sort(), cancels: Array.from(cancels.keys()).sort(),
        text: d && d.text || "", at: Date.now() };
    });
  }
  function captureSameProof(a, b) {
    return a.stamp === b.stamp && a.projection === b.projection && a.hash === b.hash &&
      JSON.stringify(a.deliveries) === JSON.stringify(b.deliveries) && JSON.stringify(a.cancels) === JSON.stringify(b.cancels);
  }
  function captureReadRegular(row, db, store, hashRequired) {
    if (!db && hashRequired !== false) return Promise.reject(new Error("Regular recovery unavailable"));
    var tries = 0;
    function read() {
      var before = draftProjection(store.load(row));
      return (db ? draftTransaction(false, null, row, db, true) : Promise.resolve([null, new Map()])).then(function (records) {
        var d = store.load(row);
        if (before !== draftProjection(d)) {
          // Legacy does not participate in Web Locks. A changing legacy
          // projection cannot serve as proof; bound retries under contention.
          if (++tries < 3) return read();
          throw new Error("Regular draft changed during capture recovery read");
        }
        var cancels = readLocalCancels(row, records[1]);
        return captureProof(records[0], cancels, d, hashRequired).then(function (proof) {
          return { record: records[0], cancels: cancels, proof: proof, draft: d };
        });
      });
    }
    return read();
  }
  function captureUpdateIndex(tx, row, record, cancelChange, done) {
    // Metadata and the payload mutate in the SAME IDB transaction. Admission
    // fails before writing any Blob if all 50 sessions are pinned. Cancel-only
    // sessions count and stay pinned until their last journal entry retires.
    var sessions = tx.objectStore("sessions"), drafts = tx.objectStore("drafts");
    var req = sessions.getAll();
    req.onsuccess = function () {
      try {
      var entries = req.result, old = entries.find(function (entry) { return entry.row === row; });
      var cancels = new Set(old && old.cancels || []);
      if (cancelChange) {
        (cancelChange.add || []).forEach(function (id) { cancels.add(id); });
        (cancelChange.remove || []).forEach(function (id) { cancels.delete(id); });
      }
      var hasDraft = record === undefined ? !!(old && old.hasDraft) : !!record;
      var dataPinned = record === undefined ? !!(old && (old.dataPinned === undefined ? old.pinned : old.dataPinned)) :
        !!(record && (record.handoff !== "done" || record.held && record.held.length ||
          Object.keys(record.deliveries || {}).length));
      var next = hasDraft || cancels.size ? {
        row: row, at: Date.now(), hasDraft: hasDraft, dataPinned: dataPinned,
        pinned: dataPinned || !!cancels.size, cancels: Array.from(cancels)
      } : null;
      var others = entries.filter(function (entry) { return entry.row !== row; });
      var excess = others.length + (next ? 1 : 0) - CAPTURE_SESSION_CAP;
      var victims = others.filter(function (entry) { return entry.pinned === false; }).sort(function (a, b) { return a.at - b.at; }).slice(0, Math.max(0, excess));
      if (victims.length < excess) { tx.abort(); return; }
      victims.forEach(function (entry) { drafts.delete(entry.row); captureDeleteBlobs(drafts, entry.row); sessions.delete(entry.row); });
      if (next) sessions.put(next, row);
      else if (old) sessions.delete(row);
      done();
      } catch (error) { tx.abort(); }
    };
  }
  function captureKeepVersion(record, active, source, ambiguity) {
    if (!active || !active.draft) return;
    var held = record.held || (record.held = []);
    var match = held.find(function (item) {
      var other = item.active;
      if (active.versionKey && other.versionKey) return active.versionKey === other.versionKey;
      return JSON.stringify(active.draft) === JSON.stringify(other.draft) &&
        JSON.stringify((active.images || []).map(function (p) { return [p.id, p.n, p.ref]; })) ===
          JSON.stringify((other.images || []).map(function (p) { return [p.id, p.n, p.ref]; })) &&
        (active.images || []).every(function (p, i) { return other.images[i] && p.blob === other.images[i].blob; }) &&
        !(active.textFiles || []).length && !(other.textFiles || []).length;
    });
    if (match) { if (ambiguity && !match.ambiguity) match.ambiguity = ambiguity; return; }
    if (held.length >= CAPTURE_HELD_CAP) throw new Error("Too many held capture versions");
    held.push({ id: nextDeliveryID(), source: source || "protected", active: active, ambiguity: ambiguity || null });
  }
  // Bind numbers only within the complete version that owns them. Once an ID
  // exists, another tab's equal number must never answer that association.
  function captureBindDraft(d, images) {
    if (!d) return d;
    var owned = (images || []).concat(d.refs || []);
    return Object.assign({}, d, { capsules: (d.capsules || []).map(function (r) {
      var c = r.kind === "capture" && r.payload && r.payload.capture;
      if (!c) return r;
      var id = r.payload.captureImageId;
      var image = c.image == null ? null : owned.find(function (p) { return id ? p.id === id : p.n === c.image; });
      return Object.assign({}, r, { payload: Object.assign({}, r.payload, {
        captureImageId: image ? image.id || "ref:" + image.ref : null,
        capture: Object.assign({}, c, { image: image ? image.n : null, raster: image ? c.raster : "image-removed" })
      }) });
    }) });
  }
  function captureNumberDraft(d, numbers, images) {
    if (!d) return d;
    var renum = {}, owned = (images || []).concat(d.refs || []);
    owned.forEach(function (p) { if (numbers.has(p.id || "ref:" + p.ref)) renum[p.n] = numbers.get(p.id || "ref:" + p.ref); });
    var rn = function (text) { return (text || "").replace(/\[Image #([1-9][0-9]{0,5})\]/g, function (mark, n) {
      return renum[+n] ? marker(renum[+n]) : mark;
    }); };
    // Rebuild gaps and ranges together, rather than adjusting offsets with a
    // global regexp (which would also rewrite note/context metadata).
    var text = "", cursor = 0, ranges = [];
    (d.capsules || []).forEach(function (r) {
      text += rn((d.text || "").slice(cursor, r.start));
      var c = r.kind === "capture" && r.payload && r.payload.capture;
      var anchor = (d.text || "").slice(r.start, r.end), payload = r.payload;
      if (c) {
        var n = numbers.get(payload.captureImageId);
        payload = Object.assign({}, payload, { capture: Object.assign({}, c,
          { image: c.image == null || !n ? null : n, raster: c.image == null || !n ? "image-removed" : c.raster }) });
      } else {
        anchor = rn(anchor);
        if (payload) payload = Object.assign({}, payload, { anchor: anchor });
      }
      ranges.push(Object.assign({}, r, { start: text.length, end: text.length + anchor.length, payload: payload }));
      text += anchor; cursor = r.end;
    });
    text += rn((d.text || "").slice(cursor));
    var next = Object.assign({}, d, { text: text, capsules: ranges,
      refs: (d.refs || []).map(function (p) { return Object.assign({}, p, { id: p.id || "ref:" + p.ref, n: renum[p.n] || p.n }); }),
      lost: (d.lost || []).map(function (n) { return renum[n] || n; }),
      selections: (d.selections || []).map(function (v) { return Object.assign({}, v, { images: (v.images || []).map(function (n) { return renum[n] || n; }) }); })
    });
    if (d.answers) {
      next.answers = {};
      Object.keys(d.answers).forEach(function (key) { next.answers[key] = Object.assign({}, d.answers[key], { note: rn(d.answers[key].note) }); });
    }
    if (d.chips) next.chips = d.chips.map(function (v) { return Object.assign({}, v, { note: rn(v.note) }); });
    // A merge moves the caret only on reopen. Do not retain stale mention
    // offsets after a marker's digit width changed.
    if (text !== d.text && window.WsCapsules) {
      function offset(at) { return rn((d.text || "").slice(0, at)).length; }
      next.mentions = (d.mentions || []).map(function (r) { return Object.assign({}, r, { start: offset(r.start), end: offset(r.end), text: rn(r.text) }); });
      next.sel = Array.isArray(d.sel) ? [offset(d.sel[0]), offset(d.sel[1])] : [text.length, text.length];
    }
    return next;
  }
  function captureNumberTextDraft(d, files, numbers) {
    if (!d) return d;
    var renum = {};
    (files || []).concat((d.textFiles || []).filter(function (f) { return f.ref; })).forEach(function (p) {
      var id = p.id || "ref:" + p.ref;
      if (numbers.has(id)) renum[p.n] = numbers.get(id);
    });
    var rn = function (text) { return (text || "").replace(/\[Text #([1-9][0-9]{0,5})\]/g, function (mark, n) {
      return renum[+n] ? "[Text #" + renum[+n] + "]" : mark;
    }); };
    var text = "", cursor = 0, ranges = [];
    (d.capsules || []).forEach(function (r) {
      text += rn((d.text || "").slice(cursor, r.start));
      var anchor = (d.text || "").slice(r.start, r.end), payload = r.payload;
      if (r.kind !== "capture") {
        anchor = rn(anchor);
        if (payload) payload = Object.assign({}, payload, { anchor: anchor });
      }
      ranges.push(Object.assign({}, r, { start: text.length, end: text.length + anchor.length, payload: payload }));
      text += anchor; cursor = r.end;
    });
    text += rn((d.text || "").slice(cursor));
    var next = Object.assign({}, d, { text: text, capsules: ranges,
      textFiles: (d.textFiles || []).map(function (p) { return Object.assign({}, p, { n: renum[p.n] || p.n }); }),
      lostTextFiles: (d.lostTextFiles || []).map(function (n) { return renum[n] || n; })
    });
    if (text !== d.text) {
      function offset(at) { return rn((d.text || "").slice(0, at)).length; }
      next.mentions = (d.mentions || []).map(function (r) { return Object.assign({}, r, { start: offset(r.start), end: offset(r.end), text: rn(r.text) }); });
      next.sel = Array.isArray(d.sel) ? [offset(d.sel[0]), offset(d.sel[1])] : [text.length, text.length];
    }
    return next;
  }
  function captureDraftIdentity(draft) {
    var d = Object.assign({}, draft);
    delete d.sel; delete d.stamp; delete d.captureTransfer;
    return JSON.stringify(d);
  }
  function captureVersionKey(active) {
    if (!active) return Promise.resolve(null);
    return Promise.all((active.images || []).concat(active.textFiles || []).map(function (p) {
      return captureImageDigest(p).then(function (digest) {
        if (p.blob && !digest) throw new Error("Capture image identity unavailable");
        return [p.id, p.n, p.name, p.ref, p.blob && p.blob.type, p.blob && p.blob.size, digest];
      });
    })).then(function (keys) {
      return captureHash(JSON.stringify([captureDraftIdentity(active.draft), keys, active.mine || [], active.textMine || []]));
    }).then(function (key) { active.versionKey = key; return active; });
  }
  function captureImageDigest(p) {
    var identity = JSON.stringify([p.id, p.blob && p.blob.size, p.blob && p.blob.type]);
    if (p.blobDigestIdentity === identity && /^[a-f0-9]{64}$/.test(p.blobDigest || "")) return Promise.resolve(p.blobDigest);
    return draftDigest(p.blob).then(function (digest) {
      if (digest) { p.blobDigest = digest; p.blobDigestIdentity = identity; }
      return digest;
    });
  }
  // Protected metadata is small mutable state; attachment bytes are immutable
  // Blobs under separate keys in the same database/transaction. Legacy never
  // opens this database. Inline rows from earlier renderers still load.
  function captureMapParts(record, map) {
    if (!record) return record;
    function active(value) {
      return value && Object.assign({}, value, { images: (value.images || []).map(map), textFiles: (value.textFiles || []).map(map) });
    }
    var deliveries = {};
    Object.keys(record.deliveries || {}).forEach(function (id) {
      var m = record.deliveries[id];
      deliveries[id] = Object.assign({}, m, { pics: (m.pics || []).map(map), tfiles: (m.tfiles || []).map(map) });
    });
    return Object.assign({}, record, { active: active(record.active), transferActive: active(record.transferActive),
      held: (record.held || []).map(function (v) { return Object.assign({}, v, { active: active(v.active) }); }), deliveries: deliveries });
  }
  function captureCacheBlob(key, blob) {
    var token = JSON.stringify(key), old = draftCaptureBlobs.get(token);
    if (old) { draftCaptureBlobs.delete(token); draftCaptureBlobBytes -= old.size; }
    // Bound this editor's hot working set independently of durable retention.
    if (blob.size <= 64 * 1024 * 1024) { draftCaptureBlobs.set(token, blob); draftCaptureBlobBytes += blob.size; }
    while (draftCaptureBlobs.size > 64 || draftCaptureBlobBytes > 64 * 1024 * 1024) {
      var first = draftCaptureBlobs.keys().next().value;
      draftCaptureBlobBytes -= draftCaptureBlobs.get(first).size; draftCaptureBlobs.delete(first);
    }
  }
  function captureHydrateRecord(store, record, done) {
    var parts = [];
    captureMapParts(record, function (p) { if (p.blobKey && !p.blob) parts.push(p); return p; });
    var left = parts.length;
    if (!left) { done(record); return; }
    parts.forEach(function (p) {
      function loaded(blob) {
        if (!(blob instanceof Blob)) { store.transaction.abort(); return; }
        p.blob = blob; captureCacheBlob(p.blobKey, blob);
        if (p.blobDigestIdentity === JSON.stringify([p.id, blob.size, blob.type]) && /^[a-f0-9]{64}$/.test(p.blobDigest || ""))
          draftDigests.set(blob, Promise.resolve(p.blobDigest));
        if (!--left) done(record);
      }
      var cached = draftCaptureBlobs.get(JSON.stringify(p.blobKey));
      if (cached) { loaded(cached); return; }
      var req = store.get(p.blobKey);
      req.onsuccess = function () { loaded(req.result && req.result.blob); };
    });
  }
  function captureDeleteBlobs(store, row) {
    store.delete(IDBKeyRange.bound(["blob", row, ""], ["blob", row, []], false, true));
  }
  function captureStoreRecord(store, row, record, previousKeys) {
    var keys = new Set();
    var packed = captureMapParts(record, function (p) {
      if (!p.blob) return p;
      var key = ["blob", row, JSON.stringify([p.id || p.ref, p.blob.size, p.blob.type, p.blobDigest || ""])];
      var token = JSON.stringify(key);
      if (!keys.has(token) && !previousKeys.has(token)) store.put({ blob: p.blob }, key);
      keys.add(token); captureCacheBlob(key, p.blob);
      return Object.assign({}, p, { blob: null, blobKey: key });
    });
    previousKeys.forEach(function (token) { if (!keys.has(token)) store.delete(JSON.parse(token)); });
    if (packed) store.put(packed, row);
    else { store.delete(row); captureDeleteBlobs(store, row); }
  }
  function captureHeldVersionKey(active) {
    // Only immutable held payloads may reuse their verified SHA-256. Current,
    // coerced and conflicting versions always go through captureVersionKey.
    // Older advisory keys were raw JSON; they are never trusted as a digest.
    return active && /^[a-f0-9]{64}$/.test(active.versionKey || "") ? Promise.resolve(active) : captureVersionKey(active);
  }
  function captureEvidence(proof) {
    var shared = proof && proof.text || "", messages = [];
    q("#r-entries .msg.user").slice(-100).forEach(function (el) {
      var wrap = el.closest(".user-batch[data-entry], [data-entry]"), body = el.querySelector(".bub");
      var time = el.querySelector(".mh time[data-ms]");
      var at = +(el.getAttribute("data-at") || time && time.getAttribute("data-ms")) || 0;
      messages.push({ text: body && body.textContent || "", at: at, id: el.getAttribute("data-entry") || wrap && wrap.getAttribute("data-entry") || "" });
    });
    return draftCaptureModule.exactCaptureEvidence(shared, proof && proof.at || 0, messages);
  }
  function captureHeldItems(record) {
    var versions = (record.held || []).slice();
    if (record.handoff !== "done" && record.active) versions.unshift({
      id: "active:" + record.stamp, source: "protected", active: record.active, ambiguity: record.transferProof || record.supersedes
    });
    return versions;
  }
  // A regular projection's text alone is not its identity: attachments, board
  // state and paused deliveries can differ while that text stays unchanged.
  function captureRegularVersion(regular) {
    var active = regular.record && regular.record.active;
    var draft = regular.draft || active && active.draft;
    if ((!draft || WsRail.emptyDraft(Object.assign({}, draft, { open: {}, tab: "" }))) &&
        !(active && ((active.images || []).length || (active.textFiles || []).length))) return Promise.resolve(null);
    var unstamped = Object.assign({}, regular.draft);
    delete unstamped.stamp;
    var useActive = active && (!regular.draft ||
      regular.draft.stamp && draftProjection(unstamped) === active.base ||
      regular.proof.projection === active.base || regular.proof.projection === active.projection ||
      captureDraftIdentity(draft) === captureDraftIdentity(active.draft));
    var separate = active && regular.draft && captureDraftIdentity(regular.draft) !== captureDraftIdentity(active.draft);
    // A changed projection is independent even if a legacy board writer kept
    // its old stamp. Never label stale IDB text as that fresh legacy edit.
    // Retain the other complete version without borrowing its Blobs.
    var mirror = { draft: regular.draft || {}, images: [], textFiles: [], mine: [], textMine: [] };
    var version = Object.assign({ images: [], textFiles: [], mine: [], textMine: [] }, useActive ? active : mirror);
    var other = separate ? (useActive ? mirror : active) : null;
    return Promise.all([captureVersionKey(version), captureVersionKey(other), Promise.all(Object.values(regular.record && regular.record.deliveries || {}).map(function (m) {
      return captureVersionKey({ draft: { body: m.body, back: m.back, state: m.state, id: m.id, entryID: m.entryID },
        images: m.pics || [], textFiles: m.tfiles || [] });
    }))]).then(function (parts) {
      return captureHash(JSON.stringify([regular.proof.stamp, regular.proof.projection,
        version.versionKey, other && other.versionKey, parts[2].map(function (v) { return v.versionKey; })])).then(function (key) {
        return { active: version, other: other, key: key };
      });
    });
  }
  function captureEntrySnapshot(record, regular, base, images, textFiles) {
    // Retain every complete source version that this editor cannot account
    // for. An unseen row is recovery, never silently adopted composer text.
    var source = structuredClone(regular);
    var active = source.record && source.record.active;
    var removed = new Set(source.record && source.record.removed || []);
    function normalize(parts) {
      return Promise.all((parts || []).map(function (p) {
        return draftContentKey(p).then(function (key) {
          if (removed.has(p.id) || key && removed.has(key)) return null;
          var id = p.id || (key ? "legacy:" + key : "");
          if (!id) throw new Error("Imported attachment identity unavailable");
          return Object.assign({}, p, { id: id });
        });
      })).then(function (parts) { return parts.filter(Boolean); });
    }
    return Promise.all([normalize(active && active.images), normalize(active && active.textFiles)]).then(function (parts) {
      if (active) {
        active.images = parts[0]; active.textFiles = parts[1];
        active.mine = (active.mine || []).concat(parts[0].filter(function (p) { return p.id.startsWith("legacy:"); }).map(function (p) { return p.id; }));
        active.textMine = (active.textMine || []).concat(parts[1].filter(function (p) { return p.id.startsWith("legacy:"); }).map(function (p) { return p.id; }));
      }
      var own = base && { draft: base,
        images: (images || []).filter(function (p) { return (base.lost || []).indexOf(p.n) >= 0; }),
        textFiles: (textFiles || []).filter(function (p) { return (base.lostTextFiles || []).indexOf(p.n) >= 0; }) };
      if (own) {
        own.mine = own.images.map(function (p) { return p.id; });
        own.textMine = own.textFiles.map(function (p) { return p.id; });
      }
      return Promise.all([captureRegularVersion(source), captureVersionKey(own)]);
    }).then(function (parts) {
      var version = parts[0], own = parts[1];
      if (version) [version.active, version.other].forEach(function (active) {
        if (active && (!own || active.versionKey !== own.versionKey))
          captureKeepVersion(record, active, "regular");
      });
      record.entryComplete = true;
    });
  }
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
    var files = typeof textFiles === "undefined" ? [] : textFiles.filter(function (p) { return !p.ref && p.blob; }).map(savedTextFile);
    var d = captureBindDraft(structuredClone(readDraft()), images);
    return { draft: d, images: images, textFiles: files, mine: images.map(function (p) { return p.id; }),
      textMine: files.map(function (p) { return p.id; }), ambiguity: draftActiveAmbiguity };
  }
  function captureEditorKey(active) {
    // Caret movement is not an edit, but every persisted composer field is.
    var d = Object.assign({}, active.draft);
    delete d.sel;
    return JSON.stringify([d, active.images.map(function (p) { return [p.id, p.n, p.blob && p.blob.size]; }),
      active.textFiles.map(function (p) { return [p.id, p.n, p.blob && p.blob.size]; })]);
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
      chips = {}; chipOrder = []; bselections = []; bmentions = []; closeRequests = []; wpicks = []; wconsoles = [];
      cmdSel = null; mentions = [];
      restoreDraft(d, active.images || [], new Set(active.mine || []), active.textFiles || [], new Set(active.textMine || []));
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
                var missingText = (next.active.draft.lostTextFiles || []).some(function (n) { return !(next.active.textFiles || []).some(function (p) { return p.n === n && p.blob; }); });
                if (missing || missingText) throw new Error("Recovery attachment bytes unavailable");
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
                draftInputKey = null; draftUnsaved = false;
                if (action !== "discard" || discardEditor) draftExitHeld = false;
                if (action !== "discard") {
                  oldImages.forEach(release);
                  draftKnownImages = new Map();
                  // Blob ownership matches ordinary recovery; references have
                  // their own removal tracking through draftCaptureRefs.
                  imgs.concat(textFiles).filter(function (p) { return !p.ref && p.blob; }).forEach(function (p) { draftKnow(p.id); });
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
        draftUnsaved = true;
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
    draftHeldView = null; draftCaptureRow = draftCaptureBase = draftInputKey = draftActiveAmbiguity = null;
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
    if (draftExitHeld) return Promise.resolve(false);
    if (!draftStore || !draftLoaded || restoring || draftDetached || draftRecoveryAction) return Promise.resolve(!draftUnsaved);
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
    var deliveries = outbox.filter(function (m) { return !m.acked && !m.recoveryConflict; }).map(function (m) {
      var body = Object.assign({}, m.body);
      delete body.images;
      delete body.textFiles;
      return { entryID: m.id, id: m.recoveryID, state: m.recoveryState === "queued" ? "queued" : "unknown",
        claim: m.recoveryClaim || null, body: body, back: m.back, pics: m.pics.map(savedImage), tfiles: (m.tfiles || []).map(savedTextFile) };
    });
    var desktop = hasWindowCapture(d) || deliveries.some(function (m) { return hasWindowCapture(m.back) || hasWindowCapture(m.body); });
    var inputDraft = Object.assign({}, d);
    // Protected caret motion has no recovery content change. Regular drafts
    // keep persisting selection so their historical caret restore is intact.
    if (desktop || draftCaptureProtected) delete inputDraft.sel;
    var inputKey = JSON.stringify([row, inputDraft, images.map(function (p) { return [p.id, p.n, p.name, p.blob && p.blob.size]; }),
      savedTFiles.map(function (p) { return [p.id, p.n, p.bytes]; }), deliveries]);
    if (inputKey === draftInputKey && !draftWrite) return Promise.resolve(!draftUnsaved);
    if (draftWrite) {
      if (inputKey === draftWriteKey) return draftWrite;
      return draftWrite.then(function () { return live() ? saveDraft() : false; });
    }
    images.concat(savedTFiles).forEach(function (p) {
      draftKnow(p.id);
      draftContentKey(p).then(function (key) { if (live()) draftKnow(p.id, key); });
    });
    // Commit blob recovery before allowing the POST.
    var mirrorNow = !deliveries.length && !images.length && !savedTFiles.length;
    var textSaved = false;
    // A mirror written after its commit carries that write's stamp: its
    // completion can reach this renderer after another window committed and
    // mirrored, and a restore then trusts the row over the stamped mirror.
    // record.projection is the exact mirror string, so pages that compare it
    // with the legacy draft still match.
    var mirror = Object.assign({}, d, { stamp: stamp }), written = mirrorNow ? projection : draftProjection(mirror);
    var missingBlob = (d.lost || []).some(function (number) {
      return !images.some(function (image) { return image.n === number; });
    }) || (d.lostTextFiles || []).some(function (number) {
      return !savedTFiles.some(function (tf) { return tf.n === number; });
    });
    var hasDraft = !WsRail.emptyDraft(Object.assign({}, d, { open: {}, tab: "" }));
    var rich = false, record = null, key = null, regularUnchanged = false;
    var states = new Map(deliveries.map(function (m) { return [m.id, m.state]; }));
    var clean = draftRecoveryKey(null, new Map());
    draftUnsaved = true;
    var before = draftDeliveryState, conflicts = [], pass = null, committedBefore = draftCommitted;
    var knownImages = new Map(draftKnownImages), tombstoned = new Set(draftTombstoned);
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
        if (!tombstoned.has(p.id)) return;
        lift.push(p.id);
        removed.delete(p.id);
        removed.delete(knownImages.get(p.id));
      });
      knownImages.forEach(function (key, id) {
        if (own.has(id)) return;
        if (!tombstoned.has(id)) { bury.push(id); removed.add(id); }
        if (key && removed.has(id)) removed.add(key);
      });
      var kept = function (p) { return !removed.has(p.id); };
      images.forEach(function (p, i) { if (ownKeys && ownKeys[i] && kept(p)) held.add(ownKeys[i]); });
      (current && Array.isArray(current.images) ? current.images : []).forEach(function (p) {
        if (!p) return;
        if (p.id) {
          if (!knownImages.has(p.id) && kept(p)) foreign.push(p);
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
    var targetDB = draftDB, regularDB = draftDB, captureDB = null, protectedMeta = null, regularRead = null;
    var store = draftStore;
    var ownBase = draftCaptureBase, ownCaptures = new Set(draftCaptureKnown), ownRefs = new Set(draftCaptureRefs);
    var ownSnapshot = structuredClone(d), sourceDraft = ownSnapshot, captureNumbers = null, protectedImages = null, completedTransfer = false;
    var removedForWrite = new Set(), removedImagesForWrite = new Set();
    var retiring = null, acknowledge = false, protectedTextFiles = null, textNumbers = null;
    var heldWrite = null, writtenProtected = null, protectedBefore = null, firstEntry = false, uncertainExit = false;
    var consumedClaims = new Map(), regularDeliveryMoves = new Map();
    function mirrorRegular(value, textKey) {
      // The lock has affirmed this destination is regular. A late save keeps
      // its own store and projection, and never settles the next session.
      textSaved = textKey === previous || store.save(row, value) !== false;
      if (textSaved && live()) draftLegacy = textKey;
    }
    function prepareStore() {
      if (draftExitHeld) return Promise.reject(new Error("Capture recovery decision required"));
      var pending = pendingCancelRestores.get(row);
      if (pending && Array.from(pending).some(function (pair) {
        return protectedCancelPayload(pair[1].payload) && !pair[1].saved && !cancelReceipts(d).includes(pair[0]);
      })) return Promise.reject(new Error("Capture cancellation not yet applied"));
      return captureReadForSave(row, desktop, live).then(function (existing) {
        captureDB = draftCaptureDB;
        if (!existing && !desktop) {
          var ordinary = store.load(row);
          if (d.captureTransfer && WsRail.emptyDraft(Object.assign({}, d, { captureTransfer: null }))) {
            delete d.captureTransfer; delete ownSnapshot.captureTransfer;
            projection = draftProjection(d); mirror = Object.assign({}, d, { stamp: stamp });
            written = mirrorNow ? projection : draftProjection(mirror);
          }
          if (ordinary && ordinary.captureTransfer && !WsRail.emptyDraft(Object.assign({}, d, { captureTransfer: null }))) {
            d.captureTransfer = ordinary.captureTransfer;
            ownSnapshot.captureTransfer = ordinary.captureTransfer;
            projection = draftProjection(d); mirror = Object.assign({}, d, { stamp: stamp });
            written = mirrorNow ? projection : draftProjection(mirror);
          }
          return;
        }
        if (!captureDB) throw new Error("Capture recovery unavailable");
        targetDB = captureDB;
        protectedBefore = existing && existing.stamp || null;
        firstEntry = !existing;
        return captureModule().then(function (mod) {
          return captureReadRegular(row, regularDB, store).then(function (regular) {
            regularRead = regular;
            protectedMeta = existing ? Object.assign({}, existing, { held: (existing.held || []).slice() }) :
              { handoff: "pending", supersedes: regular.proof, held: [], removedCapsules: [], removedRefs: [] };
            if (existing && existing.handoff !== "done") {
              var classification = mod.classifyCaptureRecovery(existing, regular.proof, regular.draft && regular.draft.captureTransfer || null);
              if (classification === "retired" && !captureTransferComplete(existing, regular)) classification = "held";
              if (classification === "held") {
                captureKeepVersion(protectedMeta, existing.active, "protected", existing.transferProof || existing.supersedes);
                captureKeepVersion(protectedMeta, existing.transferActive, "protected", existing.transferProof || existing.supersedes);
                delete protectedMeta.transferActive;
                protectedMeta.active = null;
                protectedMeta.handoff = "done";
                heldWrite = existing.transferProof || existing.supersedes;
                uncertainExit = existing.handoff === "retiring";
              } else if (classification === "retired") {
                // This renderer still owns pre-transfer editor state. Reopen
                // through correlated cleanup before accepting another commit;
                // otherwise a stale save could revive the removed capsules.
                throw new Error("Capture transfer completed; reopen before saving");
              }
            }
            completedTransfer = !existing && regular.draft && typeof regular.draft.captureTransfer === "string" &&
              ownBase && ownBase.captureTransfer !== regular.draft.captureTransfer && mod.captureKeys(ownBase).length > 0;
            return (firstEntry && !completedTransfer ? captureEntrySnapshot(protectedMeta, regular, ownBase, images, savedTFiles) : Promise.resolve()).then(function () {
            return Promise.all([Promise.all([captureVersionKey(protectedMeta.active)].concat(protectedMeta.held.map(function (v) { return captureHeldVersionKey(v.active); }))),
              (protectedMeta.removedVersions || []).length && ownBase ? captureHash(captureDraftIdentity(ownBase)) : Promise.resolve(null)]).then(function (prepared) {
              var current = protectedMeta.active;
              var baseKeys = new Set(mod.captureKeys(ownBase));
              var heldBase = (protectedMeta.held || []).find(function (v) {
                return v.ambiguity && (mod.captureKeys(v.active.draft).some(function (id) { return baseKeys.has(id); }) ||
                  ownBase && ownBase.text && ownBase.text === v.ambiguity.text);
              });
              // An explicit Keep/Edit already adopted this exact ambiguous
              // version. Its remaining sibling's shared-text warning must not
              // turn an unchanged pagehide back into another held copy.
              var adoptedBase = current && current.ambiguity && draftActiveAmbiguity &&
                JSON.stringify(current.ambiguity) === JSON.stringify(draftActiveAmbiguity) &&
                ownBase && captureDraftIdentity(current.draft) === captureDraftIdentity(ownBase);
              if (heldBase && !adoptedBase) heldWrite = heldBase.ambiguity;
              if (prepared[1] && (protectedMeta.removedVersions || []).indexOf(prepared[1]) >= 0)
                throw new Error("This recovery version was discarded in another window");
              if (!existing && ownCaptures.size && !completedTransfer)
                throw new Error("Capture recovery was removed in another window");
              if (completedTransfer) {
                current = regular.record && regular.record.active &&
                  regular.record.active.projection === regular.proof.projection ? regular.record.active :
                  { draft: regular.draft, images: [], textFiles: [], mine: [] };
                current = Object.assign({}, current, { draft: regular.draft });
              }
              var removedCapsules = new Set(protectedMeta.removedCapsules || []), currentKeys = new Set(mod.captureKeys(d));
              var deliveryImages = new Set();
              deliveries.forEach(function (m) {
                mod.captureKeys(m.back && m.back.inline || m.back).forEach(function (id) { currentKeys.add(id); });
                m.pics.forEach(function (p) { deliveryImages.add(p.id); });
              });
              ownCaptures.forEach(function (id) { if (!currentKeys.has(id)) removedCapsules.add(id); });
              if (completedTransfer) {
                var transferredKeys = new Set(mod.captureKeys(regular.draft));
                mod.captureKeys(ownBase).forEach(function (id) { if (!transferredKeys.has(id)) removedCapsules.add(id); });
              }
              removedForWrite = removedCapsules;
              var removedRefs = new Set(protectedMeta.removedRefs || []);
              // Returned text refs have no Blob ID. Track their ownership
              // separately so marker removal cannot leave hidden occupied slots.
              var removedTextRefs = new Set(protectedMeta.removedTextRefs || []);
              var textRefsNow = new Set((d.textFiles || []).filter(function (p) { return p.ref; }).map(function (p) { return p.ref; }));
              (ownBase && ownBase.textFiles || []).forEach(function (p) { if (p.ref && !textRefsNow.has(p.ref)) removedTextRefs.add(p.ref); });
              protectedMeta.removedTextRefs = Array.from(removedTextRefs).slice(-DRAFT_TOMBSTONES);
              var refs = new Set((d.refs || []).map(function (p) { return p.id || "ref:" + p.ref; }));
              ownRefs.forEach(function (id) { if (!refs.has(id)) removedRefs.add(id); });
              protectedMeta.removedCapsules = Array.from(removedCapsules).slice(-DRAFT_TOMBSTONES);
              protectedMeta.removedRefs = Array.from(removedRefs).slice(-DRAFT_TOMBSTONES);
              var missingImage = (d.lost || []).some(function (n) {
                if (images.some(function (p) { return p.n === n; })) return false;
                var r = (d.capsules || []).find(function (r) { return r.kind === "capture" && r.payload && r.payload.capture && r.payload.capture.image === n; });
                return !(r && (removedCapsules.has(r.key || r.id) || r.payload.captureImageId && (existing && existing.removed || []).indexOf(r.payload.captureImageId) >= 0));
              });
              var missingText = (d.lostTextFiles || []).some(function (n) { return !savedTFiles.some(function (p) { return p.n === n; }); });
              if (missingImage || missingText) throw new Error("Capture draft attachment bytes unavailable");
              ownSnapshot = captureBindDraft(ownSnapshot, images);
              d = captureBindDraft(d, images);
              var currentDraft = current && captureBindDraft(current.draft, current.images);
              if (current) {
                var availableIDs = new Set((current.images || []).concat(current.draft.refs || []).map(function (p) { return p.id || "ref:" + p.ref; }));
                var missingCurrent = (current.draft.capsules || []).some(function (r) {
                  var c = r.kind === "capture" && r.payload && r.payload.capture;
                  return c && c.image != null && r.payload.captureImageId && !availableIDs.has(r.payload.captureImageId) &&
                    !removedCapsules.has(r.key || r.id) && (existing && existing.removed || []).indexOf(r.payload.captureImageId) < 0;
                });
                if (missingCurrent) throw new Error("Stored capture attachment bytes unavailable");
              }
              var deadImages = new Set(existing && existing.removed || []);
              knownImages.forEach(function (_key, id) {
                if (!deliveryImages.has(id) && !images.concat(savedTFiles).some(function (p) { return p.id === id; })) deadImages.add(id);
              });
              [d, currentDraft, ownBase].forEach(function (version) {
                (version && version.capsules || []).forEach(function (r) {
                  if (removedCapsules.has(r.key || r.id) && r.payload && r.payload.captureImageId) deadImages.add(r.payload.captureImageId);
                });
              });
              removedImagesForWrite = deadImages;
              deliveries.forEach(function (m) {
                if (m.claim || before.has(m.id) || !hasWindowCapture(m.back)) return;
                var back = m.back && m.back.inline || m.back;
                if (mod.captureKeys(back).some(function (id) { return removedCapsules.has(id); }) ||
                    m.pics.some(function (p) { return deadImages.has(p.id); })) throw new Error("Capture removed in another window");
              });
              // Current row owns its numbers; imported images get collision-free
              // numbers by stable ID, and every imported range/marker follows.
              captureNumbers = new Map();
              var used = new Set(), top = 0, pool = new Map();
              function include(p) {
                if (!p) return;
                var id = p.id || (p.ref ? "ref:" + p.ref : "");
                if (!id || deadImages.has(id) || removedRefs.has(id)) return;
                if (pool.has(id)) {
                  if (!p.ref && p.blob && pool.get(id).ref) pool.set(id, Object.assign({}, p, { id: id, n: pool.get(id).n }));
                  return;
                }
                var n = p.n;
                if (!(n >= 1) || used.has(n)) { do { n = ++top; } while (used.has(n)); }
                top = Math.max(top, n); used.add(n); captureNumbers.set(id, n);
                pool.set(id, Object.assign({}, p, { id: id, n: n }));
              }
              if (current) (current.images || []).concat(current.draft.refs || []).forEach(include);
              images.concat(d.refs || []).forEach(include);
              d = captureNumberDraft(d, captureNumbers, images);
              var base = ownBase && captureNumberDraft(ownBase, captureNumbers, []);
              currentDraft = currentDraft && captureNumberDraft(currentDraft, captureNumbers, current.images);
              textNumbers = new Map();
              var textPool = new Map(), textUsed = new Set(), textTop = 0;
              [d, currentDraft].forEach(function (v) {
                (v && v.textRefs || []).forEach(function (p) { textUsed.add(p.n); textTop = Math.max(textTop, p.n); });
              });
              function includeText(p) {
                var id = p && (p.id || (p.ref ? "ref:" + p.ref : ""));
                if (!id || deadImages.has(id) || p.ref && removedTextRefs.has(p.ref) || textPool.has(id)) return;
                var n = p.n;
                if (!(n >= 1) || textUsed.has(n)) { do { n = ++textTop; } while (textUsed.has(n)); }
                textTop = Math.max(textTop, n); textUsed.add(n); textNumbers.set(id, n);
                textPool.set(id, Object.assign({}, p, { id: id, n: n }));
              }
              if (current) (current.textFiles || []).concat((current.draft.textFiles || []).filter(function (p) { return p.ref; })).forEach(includeText);
              savedTFiles.concat((d.textFiles || []).filter(function (p) { return p.ref; })).forEach(includeText);
              d = captureNumberTextDraft(d, savedTFiles, textNumbers);
              base = base && captureNumberTextDraft(base, savedTFiles, textNumbers);
              currentDraft = currentDraft && captureNumberTextDraft(currentDraft, current.textFiles, textNumbers);
              // All three versions must inhabit the same coordinate system.
              d = mod.removeCaptureVersions(d, Array.from(removedCapsules));
              base = base && mod.removeCaptureVersions(base, Array.from(removedCapsules));
              currentDraft = currentDraft && mod.removeCaptureVersions(currentDraft, Array.from(removedCapsules));
              var combined = current && captureDraftIdentity(currentDraft) !== captureDraftIdentity(base) ?
                mod.mergeCaptureDraft(currentDraft, d, base) : { draft: d, conflict: null };
              d = combined.draft;
              if (combined.conflict) {
                // Retain that version's own Blobs, never the incoming version's
                // equal-number image. Its ranges use the same normalized slots.
                var heldImages = (current.images || []).filter(function (p) { return pool.has(p.id); }).map(function (p) { return pool.get(p.id); });
                var heldActive = Object.assign({}, current, { draft: combined.conflict, images: heldImages,
                  textFiles: (current.textFiles || []).filter(function (p) { return textPool.has(p.id); }).map(function (p) { return textPool.get(p.id); }) });
                return captureVersionKey(heldActive).then(function () {
                  captureKeepVersion(protectedMeta, heldActive);
                  finishCaptureMerge(true);
                });
              }
              finishCaptureMerge(false);
              function finishCaptureMerge(conflict) {
                var permitted = conflict ? new Set(images.map(function (p) { return p.id; })) : null;
                protectedImages = Array.from(pool.values()).filter(function (p) { return !p.ref && (!permitted || permitted.has(p.id)); });
                d.refs = (d.refs || []).concat(!conflict && currentDraft ? currentDraft.refs || [] : []).filter(function (p, i, all) {
                  return pool.has(p.id || "ref:" + p.ref) && !!pool.get(p.id || "ref:" + p.ref).ref && all.findIndex(function (q) { return (q.id || "ref:" + q.ref) === (p.id || "ref:" + p.ref); }) === i;
                });
                // Associations whose IDs were tombstoned become image-removed;
                // neither a dangling number nor its stale PNG can reach send.
                d = captureBindDraft(d, protectedImages);
                d.lost = protectedImages.map(function (p) { return p.n; });
                var textPermitted = conflict ? new Set(savedTFiles.map(function (p) { return p.id; })) : null;
                protectedTextFiles = Array.from(textPool.values()).filter(function (p) { return !p.ref && (!textPermitted || textPermitted.has(p.id)); });
                var textRefs = Array.from(textPool.values()).filter(function (p) { return p.ref; });
                d.textFiles = protectedTextFiles.concat(textRefs).map(function (p) {
                  var meta = { n: p.n, name: p.name || "", bytes: p.bytes || 0, lines: p.lines || 0 };
                  if (p.ref) meta.ref = p.ref;
                  return meta;
                });
                d.lostTextFiles = protectedTextFiles.map(function (p) { return p.n; });
                record = { base: previous, projection: draftProjection(d), draft: d, images: protectedImages, textFiles: protectedTextFiles,
                  ambiguity: draftActiveAmbiguity,
                  mine: protectedImages.map(function (p) { return p.id; }), textMine: protectedTextFiles.map(function (p) { return p.id; }) };
                if (heldWrite) {
                  captureKeepVersion(protectedMeta, record, "protected", heldWrite);
                  record = current || { draft: {}, images: [], textFiles: [], mine: [], textMine: [] };
                  d = record.draft;
                }
              }
              if (completedTransfer && !hasWindowCapture(d) && !deliveries.length && !protectedMeta.held.length) {
                d.captureTransfer = regular.draft.captureTransfer;
                images = record.images;
                ownSnapshot = mod.removeCaptureVersions(ownSnapshot, Array.from(removedCapsules));
                savedTFiles = record.textFiles;
                ownSnapshot = captureBindDraft(ownSnapshot, images);
                ownSnapshot.captureTransfer = d.captureTransfer;
                ownSnapshot.lost = images.map(function (p) { return p.n; });
                protectedMeta = null; firstEntry = false; targetDB = regularDB;
                projection = draftProjection(d); mirror = Object.assign({}, d, { stamp: stamp });
                written = mirrorNow ? projection : draftProjection(mirror);
                return;
              }
              // User removal retains the PRE-exit version until a positively
              // correlated projection commits, even when that projection is empty.
              var removedLast = current && hasWindowCapture(current.draft) && !hasWindowCapture(d) && ownCaptures.size;
              acknowledge = !hasDraft && before.size > 0 && !deliveries.length && !protectedMeta.held.length;
              if (removedLast && !deliveries.length && !Object.keys(existing.deliveries || {}).length &&
                  !regular.cancels.size && !regular.proof.deliveries.length && !protectedMeta.held.length && ctext && !acknowledge) {
                retiring = Object.assign({}, existing, { handoff: "retiring", transferId: stamp,
                  stamp: stamp, transferOrigin: regular.proof });
                d = Object.assign({}, d, { captureTransfer: stamp });
                mirror = d; written = draftProjection(d); projection = written;
                record = Object.assign({}, record, { draft: d, projection: written });
                return captureHash(written).then(function (hash) {
                  retiring.transferHash = hash; retiring.transferActive = record;
                  // Ambiguous EXIT evidence concerns the outgoing text and time,
                  // which may differ completely from the original entry autosave.
                  retiring.transferProof = Object.assign({}, regular.proof, {
                    projection: written, hash: hash, text: d.text || "", at: Date.now()
                  });
                });
              }
            });
            });
          });
        });
      });
    }
    function finishDeliveryMoves() {
      if (!regularDeliveryMoves.size || firstEntry) return Promise.resolve();
      return draftTransaction(true, function (value) {
        if (!value) return undefined;
        if (value.stamp !== regularRead.proof.stamp) throw new Error("Regular delivery ownership changed");
        var merged = Object.assign({}, value.deliveries), changed = false;
        regularDeliveryMoves.forEach(function (delivery, id) {
          if (!merged[id]) return;
          if (JSON.stringify(merged[id]) !== JSON.stringify(delivery)) throw new Error("Regular delivery changed");
          delete merged[id]; changed = true;
        });
        if (!changed) return undefined;
        return !value.active && !Object.keys(merged).length && !(value.removed || []).length ? null :
          Object.assign({}, value, { deliveries: merged, stamp: nextDeliveryID() });
      }, row, regularDB);
    }
    function finishStore() {
      if (!protectedMeta) {
        if (!mirrorNow && !regularUnchanged && !superseded && !pass.full) mirrorRegular(mirror, written);
        return Promise.resolve();
      }
      if (retiring) {
        // updateRecord committed the single retiring mark with the PRE-exit
        // version intact. No regular write is allowed until its origin still
        // matches, including absence, deliveries, journals and the exact text.
        return captureRetireTransaction(row, retiring, captureDB, function () {
          return captureReadRegular(row, regularDB, store).then(function (latest) {
            if (latest.proof.projection !== null || latest.record && latest.record.active ||
                latest.cancels.size || latest.proof.deliveries.length ||
                !captureSameProof(latest.proof, regularRead.proof)) throw new Error("Capture transfer origin changed");
            return draftTransaction(true, function (value) {
              if (JSON.stringify(value) !== JSON.stringify(regularRead.record) ||
                  draftProjection(store.load(row)) !== regularRead.proof.projection)
                throw new Error("Capture transfer origin changed");
              return Object.assign({}, value, { active: record, stamp: stamp });
            }, row, regularDB);
          }).then(function () {
            if (draftProjection(store.load(row)) !== regularRead.proof.projection)
              throw new Error("Capture transfer projection changed");
            if (store.save(row, d) === false) throw new Error("Capture transfer mirror failed");
            return captureReadRegular(row, regularDB, store);
          }).then(function (latest) {
            if (!captureTransferComplete(retiring, latest)) throw new Error("Capture transfer changed");
          });
        }, written, store, regularDB).then(function () {
          if (live()) draftLegacy = draftProjection(store.load(row));
          captureBroadcast(row);
        }).catch(function () {
          // A racing legacy edit, delete or partial commit is never retried by
          // overwriting it. Keep both complete protected versions held; the
          // regular snapshot remains separate with explicit recovery controls.
          return captureReadRegular(row, regularDB, store).then(function (latest) {
            return captureHoldSnapshot(retiring, latest, "held").then(function (held) {
              held.record.stamp = nextDeliveryID();
              return draftTransaction(true, function (value) {
                if (!value || value.stamp !== stamp || value.transferId !== stamp ||
                    draftProjection(store.load(row)) !== latest.proof.projection)
                  throw new Error("Capture transfer recovery changed");
                return held.record;
              }, row, captureDB);
            });
          }).then(function (held) {
            writtenProtected = held;
            if (live()) { draftExitHeld = true; draftActiveAmbiguity = held.transferProof || held.supersedes; }
            captureBroadcast(row);
          });
        });
      }
      return draftTransaction(false, null, row, captureDB, true).then(function (parts) {
        var latest = parts[0];
        if (!latest || latest.stamp !== stamp) { superseded = true; return; }
        if (acknowledge && !latest.active && !(latest.held || []).length && !parts[1].size && !regularRead.cancels.size &&
            !Object.keys(latest.deliveries || {}).length &&
            !(latest.removedDeliveries || []).some(function (id) { return regularRead.record && regularRead.record.deliveries && regularRead.record.deliveries[id]; })) {
          return draftTransaction(true, function (value) { return value && value.stamp === stamp ? null : undefined; }, row, captureDB);
        }
        if (latest.handoff !== "pending") return;
        return captureFinishEntry(row, latest, regularDB, store, captureDB).then(function (done) {
          writtenProtected = done;
        });
      }).then(finishDeliveryMoves).then(function () {
        captureBroadcast(row);
        if (live()) draftLegacy = draftProjection(store.load(row));
      });
    }
    function updateRecord(existing) {
      if (protectedMeta && (existing && existing.stamp || null) !== protectedBefore)
        throw new Error("Capture recovery changed during merge");
      var sources = protectedMeta && regularRead.record && regularRead.record.deliveries || {};
      var gone = new Set(existing && existing.removedDeliveries || []);
      var imported = firstEntry ? Object.assign({}, sources) : {};
      if (protectedMeta && !firstEntry) before.forEach(function (state, id) {
        if (!sources[id]) return;
        var claim = deliveries.some(function (m) { return m.claim === id; });
        if (gone.has(id) || !states.has(id) || states.get(id) !== state || claim) {
          regularDeliveryMoves.set(id, sources[id]);
          if (!gone.has(id)) imported[id] = sources[id];
        }
      });
      var merged = Object.assign(imported, existing && existing.deliveries);
      gone.forEach(function (id) { delete merged[id]; });
      var claims = new Set(deliveries.map(function (m) { return m.claim; }));
      before.forEach(function (state, id) {
        // A resend consumes its old unknown delivery in the claim below.
        // Keep it until then so this transaction can validate ownership.
        if (!states.has(id) && !claims.has(id) && merged[id] && merged[id].state === state) {
          delete merged[id];
          if (protectedMeta && sources[id]) gone.add(id);
        }
      });
      deliveries.forEach(function (m) {
        if (m.claim) {
          var claimed = merged[m.id];
          // A pending clear may fail after our claim already committed. Only
          // this exact winner may retry the same ID, never mint another one.
          if (!(claimed && claimed.claim === m.claim && claimed.entryID === m.entryID)) {
            if (!merged[m.claim] || merged[m.claim].state !== "unknown") {
              conflicts.push(m.id); states.delete(m.id); return;
            }
            delete merged[m.claim];
            if (protectedMeta && sources[m.claim]) gone.add(m.claim);
          }
          consumedClaims.set(m.id, m.claim);
        }
        var previous = before.get(m.id), durable = merged[m.id];
        if (protectedMeta && !firstEntry && !durable && !gone.has(m.id) && sources[m.id] &&
            m.state === previous && sources[m.id].state === previous) return;
        // Observing an entry does not confer authority to recreate it after
        // a peer consumed it. This applies to unknown as well as queued.
        if (previous !== undefined && (!durable || durable.state !== previous) &&
            !(m.claim && consumedClaims.has(m.id))) {
          conflicts.push(m.id); states.delete(m.id); return;
        }
        if (m.state === previous && durable && durable.entryID === m.entryID) return;
        merged[m.id] = m;
      });
      pass = mergeImages(existing || firstEntry && regularRead.record, null, null);
      if (protectedMeta) {
        if (gone.size > DRAFT_TOMBSTONES) throw new Error("Too many delivery recovery decisions");
        protectedMeta.removedDeliveries = Array.from(gone);
        var removedImages = new Set(pass.removed.concat(Array.from(removedImagesForWrite)));
        // Capsule tombstones also own the old image ID, even when the stale
        // writer never loaded the Blob and so cannot infer its deletion.
        (protectedMeta.removedCapsules || []).forEach(function (id) {
          (existing && existing.active && existing.active.draft.capsules || []).forEach(function (r) {
            if ((r.key || r.id) === id && r.payload && r.payload.captureImageId) removedImages.add(r.payload.captureImageId);
          });
        });
        record.images = record.images.filter(function (p) { return !removedImages.has(p.id); });
        record.draft = captureBindDraft(record.draft, record.images);
        record.draft.lost = record.images.map(function (p) { return p.n; });
        record.mine = record.images.map(function (p) { return p.id; });
        record.textFiles = record.textFiles.filter(function (p) { return !removedImages.has(p.id); });
        record.textMine = record.textFiles.map(function (p) { return p.id; });
        record.draft.lostTextFiles = record.textFiles.map(function (p) { return p.n; });
        record.projection = draftProjection(record.draft);
        var refCount = (record.draft.refs || []).length +
          (record.draft.textFiles || []).filter(function (p) { return p.ref; }).length;
        if (record.images.length + record.textFiles.length + refCount > IMG_MAX) throw new Error("Merged capture attachments exceed limit");
        pass.active = WsRail.emptyDraft(Object.assign({}, record.draft, { open: {}, tab: "" })) &&
          !record.images.length && !record.textFiles.length ? null : record;
        pass.removed = Array.from(removedImages).slice(-DRAFT_TOMBSTONES);
        pass.loose = [];
        // The final canonical set above, including refs and text files, is
        // authoritative; legacy's foreign-image estimate may count duplicates.
        pass.full = false;
      }
      if (retiring) return Object.assign({}, retiring, { stamp: stamp });
      if (!pass.active && !Object.keys(merged).length && !pass.removed.length &&
          !(protectedMeta && (protectedMeta.held && protectedMeta.held.length || gone.size))) return null;
      // stamp marks this write: a second pass applies only to the row as
      // this one left it (an older page's write drops the field).
      var result = Object.assign({}, protectedMeta || {}, { active: pass.active, deliveries: merged, removed: pass.removed, stamp: stamp });
      if (protectedMeta) writtenProtected = result;
      return result;
    }
    var superseded = false;
    // A session swap since leaves the write its own row and nothing else:
    // the tombstones and state it would settle are the next session's.
    var write = captureLock(row, function () {
      // Legacy recovery deliberately commits before waiting on image hashes;
      // its second pass reconciles ID-less images. Only protected payloads
      // need their digests ready before storing immutable attachment keys.
      var parts = desktop || draftCaptureProtected ? images.concat(savedTFiles, deliveries.flatMap(function (m) { return m.pics.concat(m.tfiles); })) : [];
      return Promise.all(parts.map(captureImageDigest)).then(prepareStore).then(function () {
        if (!protectedMeta) return;
        var prepared = [];
        captureMapParts({ active: record, deliveries: Object.fromEntries(deliveries.map(function (m) { return [m.id, m]; })) }, function (p) { prepared.push(p); return p; });
        return Promise.all(prepared.map(captureImageDigest));
      }).then(function () {
        if (!protectedMeta) {
          // Plain text belongs only in the legacy projection when that save
          // succeeds. Decide recovery work after the protected-row gate and
          // the mirror attempt, including cleanup of a previous rich row.
          if (mirrorNow) mirrorRegular(d, projection);
          rich = !!(images.length || savedTFiles.length || deliveries.length || mirrorNow && !textSaved && hasDraft);
          // Only this draft's mine IDs answer its markers on restore;
          // another window's images come back loose.
          record = rich ? {
            base: previous, projection: written, draft: d, images: images, textFiles: savedTFiles,
            textMine: savedTFiles.map(function (f) { return f.id; }),
            mine: images.map(function (p) { return p.id; })
          } : null;
        }
        key = draftRecoveryKey(record, states) + (deliveries.length ? JSON.stringify(deliveries.map(function (m) { return m.entryID; })) : "");
        if (!targetDB) {
          if (desktop || protectedMeta || rich) throw new Error("Draft recovery unavailable");
          pass = { full: false, loose: [], lift: [], bury: [] };
          return null;
        }
        if (!protectedMeta && (key === committedBefore || key === clean && committedBefore === null)) {
          regularUnchanged = true;
          pass = { full: false, loose: [], lift: [], bury: [] };
          return null;
        }
        return (firstEntry ? captureReadRegular(row, regularDB, store).then(function (latest) {
          if (!captureSameProof(regularRead.proof, latest.proof)) throw new Error("Capture source changed");
        }) : Promise.resolve()).then(function () {
          return draftTransaction(true, updateRecord, row, targetDB, false, firstEntry ? regularRead.cancels : null);
        });
      }).then(function () {
      if (!live()) return pass;
      if (protectedMeta) draftCaptureObserved = true;
      settleTombstones(pass);
      if (retiring || !pass.loose.length) return pass;
      return Promise.all([Promise.all(pass.loose.map(draftContentKey)), Promise.all(images.concat(savedTFiles).map(draftContentKey))]).then(function (keys) {
        var second = null;
        return draftTransaction(true, function (existing) {
          if (!existing || existing.stamp !== stamp) { superseded = true; return undefined; }
          if (!keys[0].some(Boolean)) return undefined;
          second = mergeImages(existing, keys[0], keys[1]);
          return Object.assign({}, existing, { active: second.active, removed: second.removed });
        }, row, targetDB).then(function () {
          if (!second || !live()) return pass;
          settleTombstones(second);
          return second;
        });
      });
      }).then(function (merge) {
        return finishStore().then(function () { return merge; });
      });
    }).then(function (merge) {
      // Overtaken by a swap, the committed row still gets its mirror (under
      // row), and nothing of the next session's changes.
      if (!live()) return !merge.full;
      if (draftWrite !== write) return true;
      draftWrite = null;
      consumedClaims.forEach(function (claim, id) {
        var delivery = outbox.find(function (m) { return m.recoveryID === id; });
        if (delivery && delivery.recoveryClaim === claim) {
          delete delivery.recoveryClaim;
          delivery.recoveryClaimed = true;
        }
      });
      conflicts.forEach(function (id) {
        var delivery = outbox.find(function (m) { return m.recoveryID === id; });
        if (delivery) delivery.recoveryConflict = true;
      });
      if (merge.full) { draftUnsaved = true; return false; }
      draftCommitted = key;
      draftInputKey = inputKey;
      draftCaptureProtected = !!(protectedMeta && !retiring);
      // Apply only shared removals to a still-matching editor input. Foreign
      // text stays in the shared row; later edits compare against this tab's
      // own baseline. This also prevents a stale PNG being staged for send.
      if (ctext && draftCaptureModule && (removedForWrite.size || removedImagesForWrite.size) &&
          (readDraft().text || "") === (sourceDraft.text || "") &&
          JSON.stringify(readDraft().capsules) === JSON.stringify(sourceDraft.capsules)) {
        var localBefore = readDraft();
        var local = draftCaptureModule.removeCaptureVersions(localBefore, Array.from(removedForWrite));
        var gone = new Set(Array.from(removedImagesForWrite));
        imgs.slice().forEach(function (p) { if (gone.has(p.id)) { dropImg(p); release(p); } });
        local = captureBindDraft(local, imgs);
        if (local.text !== localBefore.text || JSON.stringify(local.capsules) !== JSON.stringify(localBefore.capsules)) {
          restoring = true; holdSync = true;
          try { ctext.value = local.text || ""; ctext.wsc.restore(local.capsules || []); renderImgs(); }
          finally { holdSync = false; restoring = false; }
          ownSnapshot = local;
          draftInputKey = null;
        }
      }
      // This renderer has seen its input, not foreign text merged into the
      // shared row. Reusing that unseen row as its next base loses edits.
      draftCaptureBase = ownSnapshot;
      if (uncertainExit) { draftExitHeld = true; draftActiveAmbiguity = heldWrite; }
      if (writtenProtected && !superseded) captureShowHeld(writtenProtected, row, live);
      if (protectedMeta) {
        draftCaptureKnown = new Set(draftCaptureModule.captureKeys(ownSnapshot));
        draftCaptureRefs = new Set((ownSnapshot.refs || []).map(function (p) { return p.id || "ref:" + p.ref; }));
      }
      // A superseded save's mirror would only be outranked by the row.
      if (draftExitHeld) { draftInputKey = null; draftUnsaved = true; return false; }
      draftUnsaved = !protectedMeta && missingBlob || !protectedMeta && !superseded && !textSaved && !rich && hasDraft;
      return !draftUnsaved;
    }, function () {
      if (draftWrite === write && live()) {
        draftWrite = null;
        draftDeliveryState = before;
        draftUnsaved = true;
        if (desktop || protectedMeta) noteWarn(wsT("js.delivery.savefailed"));
      }
      return false;
    });
    draftWrite = write;
    draftWriteKey = inputKey;
    return write;
  }
  function verifyRecoveryClaim(delivery) {
    var row = rid;
    var live = typeof sessionCurrent === "function" ? sessionCurrent() : function () { return true; };
    return captureLock(row, function () {
      return captureReadForSave(row, hasWindowCapture(delivery.back) || hasWindowCapture(delivery.body), live).then(function (protectedRow) {
        if (protectedRow) {
          if (protectedRow.handoff !== "done") throw new Error("Delivery handoff incomplete");
          if ((protectedRow.removedDeliveries || []).includes(delivery.recoveryID)) return null;
          return protectedRow;
        }
        if (!draftDB) throw new Error("Delivery ownership unavailable");
        return draftTransaction(false, null, row, draftDB);
      }).then(function (record) {
        var value = record && record.deliveries && record.deliveries[delivery.recoveryID];
        return !!(value && value.state === "unknown" && value.entryID === delivery.id);
      });
    });
  }
  function queueDraft(event) {
    // Recovery controls own their durable decision. Their click is not a
    // composer edit, and must not replace a pending hold-confirm target.
    if (event && event.target instanceof Element && event.target.closest(".wcr")) return;
    if (!draftStore || restoring || draftDetached || draftRecoveryAction) return;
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
    var legacy = null, store = draftStore, regularDB = null;
    draftCancelReceipts = [];
    if (grid) grid.inert = true;
    draftReady = draftDatabase().then(function (db) {
      if (!live()) return null;
      draftDB = regularDB = db;
      return captureLock(row, function () {
        if (!live()) return null;
        // Both legacy text and IDB journals belong to this locked snapshot.
        return captureReadRegular(row, regularDB, store, false).then(function (snapshot) {
          if (!live()) return null;
          legacy = snapshot.draft;
          draftLegacy = snapshot.proof.projection;
          var regular = [snapshot.record, new Map(snapshot.cancels)];
          return captureDatabase().then(function (db) {
            if (!db || !live()) return regular;
            return draftTransaction(false, null, row, db, true).then(function (protectedRecords) {
              var protectedRecord = protectedRecords[0];
              if (protectedRecord && live()) draftCaptureObserved = true;
              if (protectedRecord && live()) draftCaptureProtected = true;
              var combinedCancels = new Map(snapshot.cancels);
              protectedRecords[1].forEach(function (payload, id) { combinedCancels.set(id, payload); });
              if (!protectedRecord) {
                if (snapshot.draft && snapshot.draft.captureTransfer && !snapshot.cancels.size &&
                    WsRail.emptyDraft(Object.assign({}, snapshot.draft, { captureTransfer: null }))) {
                  return captureCleanupEmptyTransfer(row, snapshot.draft.captureTransfer, regularDB, store, snapshot.proof.projection).then(function () {
                    legacy = null; draftLegacy = null;
                    return [null, combinedCancels];
                  });
                }
                return [regular[0], combinedCancels];
              }
              if (!regularDB) throw new Error("Regular recovery unavailable");
              return captureModule().then(function (mod) {
                return captureProof(snapshot.record, snapshot.cancels, snapshot.draft).then(function (proof) {
                  if (draftProjection(store.load(row)) !== proof.projection) throw new Error("Regular draft changed during capture recovery read");
                  snapshot.proof = proof;
                  var classification = mod.classifyCaptureRecovery(protectedRecord, proof, snapshot.draft && snapshot.draft.captureTransfer || null);
                  if (classification === "retired" && (!captureTransferComplete(protectedRecord, snapshot) || protectedRecords[1].size)) classification = "held";
                  if (classification === "retired") {
                    return captureRetireTransaction(row, protectedRecord, db, function () {
                      return captureReadRegular(row, regularDB, store).then(function (latest) {
                        if (!captureTransferComplete(protectedRecord, latest) || !captureSameProof(proof, latest.proof))
                          throw new Error("Capture transfer changed during cleanup");
                      });
                    }, proof.projection, store, regularDB).then(function () {
                      if (WsRail.emptyDraft(Object.assign({}, snapshot.draft, { captureTransfer: null }))) {
                        legacy = null; draftLegacy = null;
                        regular[0] = null;
                      }
                      return regular;
                    });
                  }
                  function loaded(record) {
                    if (!live()) return regular;
                    return captureHoldSnapshot(record, snapshot, classification).then(function (held) {
                      if (!held.changed) return held.record;
                      held.record.stamp = nextDeliveryID();
                      return draftTransaction(true, function (value) {
                        if (!value || value.stamp !== record.stamp ||
                            draftProjection(store.load(row)) !== proof.projection) throw new Error("Recovery changed");
                        return held.record;
                      }, row, db);
                    }).then(function (record) {
                      if (!live()) return regular;
                      draftCaptureRow = record;
                      draftActiveAmbiguity = record.active && record.active.ambiguity || null;
                      var result = Object.assign({}, record);
                      captureShowHeld(record, row, live);
                      var hidden = new Set(record.removedDeliveries || []);
                      result.deliveries = Object.assign({}, regular[0] && regular[0].deliveries, record.deliveries);
                      hidden.forEach(function (id) { delete result.deliveries[id]; });
                      legacy = record.active ? record.active.draft : null;
                      draftLegacy = record.active ? record.active.base : null;
                      if (record.active) {
                        draftCaptureBase = structuredClone(record.active.draft);
                        draftCaptureKnown = new Set(mod.captureKeys(record.active.draft));
                        draftCaptureRefs = new Set((record.active.draft.refs || []).map(function (p) { return p.id || "ref:" + p.ref; }));
                      }
                      return [result, combinedCancels];
                    });
                  }
                  if (classification !== "finish") return loaded(protectedRecord);
                  if (!regularDB) throw new Error("Regular recovery unavailable");
                  return captureFinishEntry(row, protectedRecord, regularDB, store, db).then(function (record) {
                    // Completed entry owns its post-clear source, not the
                    // pre-clear PNG/text snapshot. A catch cannot restore it.
                    regular = [null, combinedCancels];
                    legacy = null;
                    return captureReadRegular(row, regularDB, store).then(function (after) {
                      snapshot = after; proof = after.proof;
                      regular = [after.record, combinedCancels];
                      return loaded(record);
                    });
                  });
                });
              }).catch(function () {
                if (live()) { draftCaptureReadFailed = true; noteWarn(wsT("js.delivery.savefailed")); }
                return regular;
              });
            });
          }).catch(function () {
            if (live()) draftCaptureReadFailed = true;
            return regular;
          });
        }).catch(function () {
          if (live()) {
            draftCaptureReadFailed = true;
            // A changing regular projection is not evidence of protection.
            // Restore its latest legacy snapshot even when the coherent IDB
            // recovery read could not complete.
            legacy = store.load(row); draftLegacy = draftProjection(legacy);
          }
          return null;
        });
      });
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
      var stampedLegacy = !!(legacy && typeof legacy.stamp === "string") &&
        !(active && active.draft.captureTransfer && draftLegacy !== active.projection);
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
      if (ctext && !draftCaptureBase) draftCaptureBase = structuredClone(readDraft());
      if (ctext) {
        var cancels = readLocalCancels(row, loaded.cancels || new Map());
        if (Array.from(cancels.values()).some(protectedCancelPayload)) {
          var pending = pendingCancelRestores.get(row);
          if (!pending) pendingCancelRestores.set(row, pending = new Map());
          cancels.forEach(function (payload, id) { if (!pending.has(id)) pending.set(id, { payload: payload, saved: true }); });
          return captureModule();
        }
        applyCancelRestores(row, cancels);
      }
    }).finally(function () {
      if (!live()) return;
      draftLoaded = true;
      if (grid) grid.inert = false;
      if (!draftDetached && ctext && !draftCaptureRow && !(draftCaptureReadFailed && draftCaptureObserved) && !pendingCancelRestores.has(row)) saveDraft();
    }).then(function () {
      if (live() && pendingCancelRestores.has(row)) return flushCancelRestores(true);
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
      var availableTF = new Set(recoveredTextFiles.filter(function (f) { return f && f.blob && (!textMine || textMine.has(f.id)); }).map(function (f) { return f.n; }));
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
          imgs.push({ id: p.id || "ref:" + p.ref, name: p.name || p.ref, url: attachSrc(p.ref), data: null, ref: p.ref, n: p.n });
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

