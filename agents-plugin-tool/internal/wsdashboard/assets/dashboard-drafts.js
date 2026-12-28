  // --- per-session drafts ---------------------------------------------------------
  // Keep the legacy text projection readable by older dashboard pages.
  // Blobs and delivery records live separately in browser-owned IndexedDB.
  var draftStore = WsRail && rid && !shell && mode !== "history" ? WsRail.drafts(railStore) : null;
  var draftTimer = null, restoring = false, draftUnsaved = false, draftDetached = false;
  var draftDB = null, draftReady = null, draftLoaded = false, draftCancelRetry = false;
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
      return digest ? (p.binary ? "bin:" : "c:") + [p.n, p.name, p.blob.type, p.blob.size, digest].join("\u0000") : "";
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
  // Content keys (draftInputSnapshot; the caret is not content) of the last
  // write that committed cleanly and of the write in flight. The leave guard
  // exempts only an in-flight re-save of exactly that committed content.
  var draftCommittedContent = null, draftWriteContent = null;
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
    function rename(mark, n) { return renum[+n] ? marker(renum[+n]) : mark; }
    function rn(text) { return window.WsCapsules.replaceAttachmentMarkers(text || "", new RegExp(MARKER, "g"), rename); }
    var moved = renumberDraftMarkers(d, MARKER, rename);
    var ranges = (moved.capsules || []).map(function (r) {
      var c = r.kind === "capture" && r.payload && r.payload.capture;
      if (!c) return r;
      var n = numbers.get(r.payload.captureImageId);
      return Object.assign({}, r, { payload: Object.assign({}, r.payload, { capture: Object.assign({}, c,
        { image: c.image == null || !n ? null : n, raster: c.image == null || !n ? "image-removed" : c.raster }) }) });
    });
    var next = Object.assign({}, moved, { capsules: ranges,
      refs: (d.refs || []).map(function (p) { return Object.assign({}, p, { id: p.id || "ref:" + p.ref, n: renum[p.n] || p.n }); }),
      lost: (d.lost || []).map(function (n) { return renum[n] || n; }),
      selections: (d.selections || []).map(function (v) { return Object.assign({}, v, { images: (v.images || []).map(function (n) { return renum[n] || n; }) }); })
    });
    if (d.answers) {
      next.answers = {};
      Object.keys(d.answers).forEach(function (key) { next.answers[key] = Object.assign({}, d.answers[key], { note: rn(d.answers[key].note) }); });
    }
    if (d.chips) next.chips = d.chips.map(function (v) { return Object.assign({}, v, { note: rn(v.note) }); });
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
        var key = [p.id, p.n, p.name, p.ref, p.blob && p.blob.type, p.blob && p.blob.size, digest];
        if (p.binary) key.push("binary");
        return key;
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
  // --- unload journal ----------------------------------------------------------
  // A page that may go away cannot wait for a save, so it writes its draft
  // synchronously to its own localStorage entry. The next load applies entries
  // of pages that are gone through the normal gated commit, then removes them.
  // An entry never holds a capture draft: those live only in their own database.
  var UNLOAD_JOURNAL_PREFIX = "ws.dashboard.draft-unload.";
  var UNLOAD_JOURNAL_CAP = 50, UNLOAD_JOURNAL_TTL_MS = 7 * 24 * 60 * 60 * 1000;
  var UNLOAD_LISTS = ["capsules", "selections", "mentions", "chips", "bmentions", "closeRequests", "stagedActions", "wpicks", "wconsoles",
    "refs", "textRefs", "textFiles", "lostTextFiles", "binFiles", "lostBinFiles", "lost"];
  // Normalized content of the saved draft this page last saw, of its last
  // clean commit, and of each of its commits still in flight.
  var draftUnloadBase = "", draftUnloadCommitted = "", draftUnloadInFlight = new Map();
  var draftPageID = nextUnloadPageID(), draftUnloadSeq = 0, draftLiveLockRelease = null;
  function nextUnloadPageID() {
    return window.crypto && typeof window.crypto.randomUUID === "function" ? window.crypto.randomUUID() :
      Date.now().toString(36) + "-" + Math.random().toString(36).slice(2);
  }
  function unloadJournalRowPrefix(row) { return UNLOAD_JOURNAL_PREFIX + encodeURIComponent(row) + ":"; }
  function unloadJournalKey(row, pageId) { return unloadJournalRowPrefix(row) + encodeURIComponent(pageId); }
  // The content two drafts are compared by: "" when nothing is worth keeping,
  // and never the caret, view state, stamps or receipts.
  function draftUnloadNormalized(d) {
    if (!d || typeof d !== "object") return "";
    var norm = {};
    if (d.text) norm.text = d.text;
    UNLOAD_LISTS.forEach(function (key) { if (Array.isArray(d[key]) && d[key].length) norm[key] = d[key]; });
    if (d.cmd && d.cmd.name) norm.cmd = { name: d.cmd.name, args: typeof d.cmd.args === "string" ? d.cmd.args : null };
    var answers = Object.keys(d.answers || {}).sort();
    if (answers.length) {
      norm.answers = {};
      answers.forEach(function (key) { norm.answers[key] = d.answers[key]; });
    }
    if (!Object.keys(norm).length) return "";
    ["voiceInput", "composerVoiceInput", "voiceInputDismissed"].forEach(function (key) { if (d[key]) norm[key] = true; });
    if (d.boardIncarnation) norm.boardIncarnation = d.boardIncarnation;
    return JSON.stringify(norm);
  }
  // A page holds this lock while it is active, so another load leaves its
  // entry alone. pagehide releases it before a reload's next document looks.
  function acquireUnloadLiveLock() {
    var locks = window.navigator && window.navigator.locks;
    if (!locks || !locks.request || draftLiveLockRelease) return;
    var held = new Promise(function (resolve) { draftLiveLockRelease = resolve; });
    locks.request("ws.dashboard.unload-live." + draftPageID, function () { return held; }).catch(function () {});
  }
  function releaseUnloadLiveLock() {
    if (draftLiveLockRelease) draftLiveLockRelease();
    draftLiveLockRelease = null;
  }
  function isUnloadPageLive(pageId) {
    var locks = window.navigator && window.navigator.locks;
    if (!locks || !locks.request || pageId === draftPageID) return Promise.resolve(false);
    return locks.request("ws.dashboard.unload-live." + pageId, { ifAvailable: true }, function (lock) { return !lock; })
      .catch(function () { return false; });
  }
  function unloadStorage() {
    try { return window.localStorage || null; } catch (e) { return null; }
  }
  function unloadKeys(prefix) {
    var storage = unloadStorage(), keys = [];
    try {
      for (var i = 0; storage && i < storage.length; i++) {
        var key = storage.key(i);
        if (key && key.startsWith(prefix)) keys.push(key);
      }
    } catch (e) { /* storage denied */ }
    return keys;
  }
  function readUnloadEntryByKey(key) {
    try {
      var storage = unloadStorage(), entry = storage && JSON.parse(storage.getItem(key));
      return entry && entry.v === 1 && typeof entry.row === "string" && typeof entry.id === "string" &&
        typeof entry.pageId === "string" && typeof entry.at === "number" && entry.draft && typeof entry.draft === "object" ? entry : null;
    } catch (e) { return null; }
  }
  // With expectedId, a newer entry its page wrote since stays. False means
  // the key could not be removed.
  function removeUnloadJournalKey(key, expectedId) {
    try {
      var storage = unloadStorage();
      if (!storage || storage.getItem(key) === null) return true;
      var entry = expectedId && readUnloadEntryByKey(key);
      if (entry && entry.id !== expectedId) return true;
      return railStore.save(key, null) !== false;
    } catch (e) { return false; }
  }
  function clearOwnUnloadJournal(row) { return removeUnloadJournalKey(unloadJournalKey(row, draftPageID)); }
  // The entries of row, oldest first.
  function readUnloadJournal(row) {
    return unloadKeys(unloadJournalRowPrefix(row)).map(function (key) {
      return { key: key, entry: readUnloadEntryByKey(key) };
    }).filter(function (item) { return item.entry && item.entry.row === row; }).sort(function (a, b) {
      return a.entry.at - b.entry.at || (a.entry.id < b.entry.id ? -1 : 1);
    });
  }
  // Entries of sessions nobody reopens expire, and the oldest go past the
  // cap. ownKey, about to be written, is kept and takes one place.
  function pruneUnloadJournal(now, ownKey) {
    var kept = [];
    unloadKeys(UNLOAD_JOURNAL_PREFIX).forEach(function (key) {
      if (key === ownKey) return;
      var entry = readUnloadEntryByKey(key);
      if (!entry || now - entry.at > UNLOAD_JOURNAL_TTL_MS) removeUnloadJournalKey(key);
      else kept.push({ key: key, at: entry.at });
    });
    var excess = kept.length - (ownKey ? UNLOAD_JOURNAL_CAP - 1 : UNLOAD_JOURNAL_CAP);
    if (excess > 0) kept.sort(function (a, b) { return a.at - b.at; }).slice(0, excess).forEach(function (item) { removeUnloadJournalKey(item.key); });
  }
  // Any sign of a capture draft keeps the whole draft out of the journal.
  function unloadCaptureState(desktop, row) {
    var pending = pendingCancelRestores.get(row);
    return !!(desktop || draftCaptureProtected || draftCaptureRow || draftActiveAmbiguity || draftExitHeld || draftRecoveryAction ||
      pending && Array.from(pending.values()).some(function (entry) { return protectedCancelPayload(entry.payload); }) ||
      draftCaptureReadFailed && draftCaptureObserved ||
      Array.from(draftUnloadInFlight.values()).some(function (item) { return item && item.capture; }));
  }
  function unloadJournalCaptureGated(d, row) {
    return unloadCaptureState(draftInputSnapshot(Object.assign({}, d), row).desktop, row);
  }
  // Until a sent message is durable, the saved draft is its only copy: an
  // entry for the emptied composer would wipe it.
  function outboxAwaitingFirstCommit() {
    return outbox.some(function (m) { return !m.acked && !m.recoveryConflict && !m.recoveryCommitted; });
  }
  // Last guard: a normalized draft holding a window capture never reaches
  // localStorage. hasWindowCapture also reads flattened capture text.
  function unloadNormHasCapture(norm) {
    if (!norm) return false;
    try { return hasWindowCapture(JSON.parse(norm)); } catch (e) { return true; }
  }
  function writeUnloadJournal() {
    if (!draftStore || !draftLoaded || restoring || draftDetached) return false;
    var row = rid;
    if (draftRecoveryAction) { clearOwnUnloadJournal(row); return false; }
    var d = readDraft();
    if (unloadJournalCaptureGated(d, row)) { clearOwnUnloadJournal(row); return false; }
    if (outboxAwaitingFirstCommit()) return false;
    var norm = draftUnloadNormalized(d), inFlight = [];
    draftUnloadInFlight.forEach(function (item) { if (item && !item.capture && item.norm !== norm && inFlight.indexOf(item.norm) < 0) inFlight.push(item.norm); });
    if (unloadNormHasCapture(draftUnloadBase) || inFlight.some(unloadNormHasCapture)) { clearOwnUnloadJournal(row); return false; }
    if ((norm === draftUnloadCommitted || norm === draftUnloadBase) && !inFlight.length) { clearOwnUnloadJournal(row); return false; }
    try {
      var storage = window.localStorage;
      // There but unreadable is a denial; a page without one has no journal.
      if (storage === undefined && "localStorage" in window) throw new Error("localStorage is unreadable");
      if (!storage) return false;
      var now = Date.now(), key = unloadJournalKey(row, draftPageID);
      pruneUnloadJournal(now, key);
      storage.setItem(key, JSON.stringify({ v: 1, row: row, id: "unload:" + draftPageID + ":" + ++draftUnloadSeq,
        pageId: draftPageID, at: now, draft: d, base: draftUnloadBase, inFlight: inFlight }));
      return true;
    } catch (err) {
      console.warn("[ws-draft] unload journal write failed:", err);
      return false;
    }
  }
  // Makes draft the whole editor and board state. baseNorm is the saved
  // content draft replaces: a blob it named and draft no longer names was
  // removed. Every other blob stays, unbound, so it comes back loose. Without
  // baseNorm the draft is the stored one and every blob passes through.
  function unloadApplyReplacement(draft, active, baseNorm) {
    var d = JSON.parse(JSON.stringify(draft));
    var images = active.images, mine = active.mine, files = active.textFiles, textMine = active.textMine;
    if (typeof baseNorm === "string") {
      var prev = null;
      try { prev = baseNorm ? JSON.parse(baseNorm) : {}; } catch (e) { prev = {}; }
      var narrow = function (parts, owner, isFile) {
        var keptMine = new Set();
        var kept = (parts || []).filter(function (p) {
          var list = isFile ? (p.binary ? "lostBinFiles" : "lostTextFiles") : "lost";
          var ownedByBase = (!owner || owner.has(p.id)) && (prev[list] || []).indexOf(p.n) >= 0;
          if (!ownedByBase) return true;
          if ((d[list] || []).indexOf(p.n) < 0) return false;
          keptMine.add(p.id);
          return true;
        });
        return { parts: kept, mine: keptMine };
      };
      var keptImages = narrow(images, mine, false), keptFiles = narrow(files, textMine, true);
      images = keptImages.parts; mine = keptImages.mine;
      files = keptFiles.parts; textMine = keptFiles.mine;
    }
    restoring = true;
    try {
      if (typeof chipOrder !== "undefined") chipOrder.slice().forEach(function (id) { dropChip(id, false, true, setItem(id, null)); });
      if (typeof release === "function") imgs.forEach(release);
      imgs.length = 0; imgSeq = 0;
      if (typeof textRefs !== "undefined") { textRefs = []; txtSeq = 0; }
      if (typeof textFiles !== "undefined") { textFiles = []; binFiles = []; binSeq = 0; }
      ctext.value = "";
      if (ctext.wsc) ctext.wsc.restore([]);
      mentions = []; mentionWas = ""; bselections = [];
      // Paused and unsent deliveries still own their attachment numbers.
      outbox.forEach(function (m) {
        (m.pics || []).forEach(function (p) { imgSeq = Math.max(imgSeq, p.n || 0); });
        (m.tfiles || []).forEach(function (f) {
          if (f.binary) { if (typeof binSeq !== "undefined") binSeq = Math.max(binSeq, f.n || 0); }
          else if (typeof txtSeq !== "undefined") txtSeq = Math.max(txtSeq, f.n || 0);
        });
      });
      if (typeof bmentions !== "undefined") { bmentions = []; closeRequests = []; stagedActions = []; wpicks = []; wconsoles = []; }
      if (cmdSel) clearCommand();
      if (window.WsBoardNotes) window.WsBoardNotes.clear();
      composerVoiceInput = voiceInputDismissed = false;
      if (typeof voiceInput !== "undefined") voiceInput = false;
    } finally { restoring = false; }
    restoreDraft(d, images, mine, files, textMine);
    if (typeof live !== "undefined" && live && d.tab !== "board" && typeof setTab === "function" &&
        typeof grid !== "undefined" && grid && typeof grid.getAttribute === "function" &&
        grid.getAttribute("data-tab") === "board") setTab("convo");
    // What the editor holds now is not this page's committed content.
    draftCommittedContent = null;
    grow();
    if (cchips) renderChips();
    renderImgs();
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
        textFiles: (textFiles || []).filter(function (p) { return ((p.binary ? base.lostBinFiles : base.lostTextFiles) || []).indexOf(p.n) >= 0; }) };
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
