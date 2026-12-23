  function draftCommitMergeImages(s, existing, looseKeys, ownKeys) {
    var current = existing && existing.active, active = s.record;
    if (active) active = Object.assign({}, active, { images: active.images.concat(active.textFiles || []) });
    var allImages = s.images.concat(s.savedTFiles);
    if (current) current = Object.assign({}, current, { images: (current.images || []).concat(current.textFiles || []) });
    var removed = new Set(existing && Array.isArray(existing.removed) ? existing.removed : []);
    var own = new Set(), lift = [], bury = [], loose = [], foreign = [], held = new Set(), at = 0;
    allImages.forEach(function (p) {
      own.add(p.id);
      if (!s.tombstoned.has(p.id)) return;
      lift.push(p.id);
      removed.delete(p.id);
      removed.delete(s.knownImages.get(p.id));
    });
    s.knownImages.forEach(function (key, id) {
      if (own.has(id)) return;
      if (!s.tombstoned.has(id)) { bury.push(id); removed.add(id); }
      if (key && removed.has(id)) removed.add(key);
    });
    var kept = function (p) { return !removed.has(p.id); };
    allImages.forEach(function (p, i) { if (ownKeys && ownKeys[i] && kept(p)) held.add(ownKeys[i]); });
    (current && Array.isArray(current.images) ? current.images : []).forEach(function (p) {
      if (!p) return;
      if (p.id) {
        if (!s.knownImages.has(p.id) && kept(p)) foreign.push(p);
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
      active = Object.assign({}, active || { base: s.previous, projection: s.written, draft: s.d, images: [], mine: [] });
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
    return { active: active, removed: Array.from(removed).slice(-DRAFT_TOMBSTONES), full: full, lift: lift, bury: bury, loose: loose };
  }
  function draftCommitSettleTombstones(merge) {
    merge.lift.forEach(function (id) { draftTombstoned.delete(id); });
    merge.bury.forEach(function (id) { draftTombstoned.add(id); });
  }
  function draftCommitMirrorRegular(s, value, textKey) {
    // The lock has affirmed this destination is regular. A late save keeps
    // its own store and projection, and never settles the next session.
    s.textSaved = textKey === s.previous || s.store.save(s.row, value) !== false;
    if (s.textSaved && s.live()) draftLegacy = textKey;
  }
  function draftCommitPrepareStore(s) {
    var captureNumbers = null, protectedImages = null, completedTransfer = false;
    if (draftExitHeld) return Promise.reject(new Error("Capture recovery decision required"));
    var pending = pendingCancelRestores.get(s.row);
    if (pending && Array.from(pending).some(function (pair) {
      return protectedCancelPayload(pair[1].payload) && !pair[1].saved && !cancelReceipts(s.d).includes(pair[0]);
    })) return Promise.reject(new Error("Capture cancellation not yet applied"));
    return captureReadForSave(s.row, s.desktop, s.live).then(function (existing) {
      s.captureDB = draftCaptureDB;
      if (!existing && !s.desktop) {
        var ordinary = s.store.load(s.row);
        if (s.d.captureTransfer && WsRail.emptyDraft(Object.assign({}, s.d, { captureTransfer: null }))) {
          delete s.d.captureTransfer; delete s.ownSnapshot.captureTransfer;
          s.projection = draftProjection(s.d); s.mirror = Object.assign({}, s.d, { stamp: s.stamp });
          s.written = s.mirrorNow ? s.projection : draftProjection(s.mirror);
        }
        if (ordinary && ordinary.captureTransfer && !WsRail.emptyDraft(Object.assign({}, s.d, { captureTransfer: null }))) {
          s.d.captureTransfer = ordinary.captureTransfer;
          s.ownSnapshot.captureTransfer = ordinary.captureTransfer;
          s.projection = draftProjection(s.d); s.mirror = Object.assign({}, s.d, { stamp: s.stamp });
          s.written = s.mirrorNow ? s.projection : draftProjection(s.mirror);
        }
        return;
      }
      if (!s.captureDB) throw new Error("Capture recovery unavailable");
      s.targetDB = s.captureDB;
      s.protectedBefore = existing && existing.stamp || null;
      s.firstEntry = !existing;
      return captureModule().then(function (mod) {
        return captureReadRegular(s.row, s.regularDB, s.store).then(function (regular) {
          s.regularRead = regular;
          s.protectedMeta = existing ? Object.assign({}, existing, { held: (existing.held || []).slice() }) :
            { handoff: "pending", supersedes: regular.proof, held: [], removedCapsules: [], removedRefs: [] };
          if (existing && existing.handoff !== "done") {
            var classification = mod.classifyCaptureRecovery(existing, regular.proof, regular.draft && regular.draft.captureTransfer || null);
            if (classification === "retired" && !captureTransferComplete(existing, regular)) classification = "held";
            if (classification === "held") {
              captureKeepVersion(s.protectedMeta, existing.active, "protected", existing.transferProof || existing.supersedes);
              captureKeepVersion(s.protectedMeta, existing.transferActive, "protected", existing.transferProof || existing.supersedes);
              delete s.protectedMeta.transferActive;
              s.protectedMeta.active = null;
              s.protectedMeta.handoff = "done";
              s.heldWrite = existing.transferProof || existing.supersedes;
              s.uncertainExit = existing.handoff === "retiring";
            } else if (classification === "retired") {
              // This renderer still owns pre-transfer editor state. Reopen
              // through correlated cleanup before accepting another commit;
              // otherwise a stale save could revive the removed capsules.
              throw new Error("Capture transfer completed; reopen before saving");
            }
          }
          completedTransfer = !existing && regular.draft && typeof regular.draft.captureTransfer === "string" &&
            s.ownBase && s.ownBase.captureTransfer !== regular.draft.captureTransfer && mod.captureKeys(s.ownBase).length > 0;
          return (s.firstEntry && !completedTransfer ? captureEntrySnapshot(s.protectedMeta, regular, s.ownBase, s.images, s.savedTFiles) : Promise.resolve()).then(function () {
          return Promise.all([Promise.all([captureVersionKey(s.protectedMeta.active)].concat(s.protectedMeta.held.map(function (v) { return captureHeldVersionKey(v.active); }))),
            (s.protectedMeta.removedVersions || []).length && s.ownBase ? captureHash(captureDraftIdentity(s.ownBase)) : Promise.resolve(null)]).then(function (prepared) {
            var current = s.protectedMeta.active;
            var baseKeys = new Set(mod.captureKeys(s.ownBase));
            var heldBase = (s.protectedMeta.held || []).find(function (v) {
              return v.ambiguity && (mod.captureKeys(v.active.draft).some(function (id) { return baseKeys.has(id); }) ||
                s.ownBase && s.ownBase.text && s.ownBase.text === v.ambiguity.text);
            });
            // An explicit Keep/Edit already adopted this exact ambiguous
            // version. Its remaining sibling's shared-text warning must not
            // turn an unchanged pagehide back into another held copy.
            var adoptedBase = current && current.ambiguity && draftActiveAmbiguity &&
              JSON.stringify(current.ambiguity) === JSON.stringify(draftActiveAmbiguity) &&
              s.ownBase && captureDraftIdentity(current.draft) === captureDraftIdentity(s.ownBase);
            if (heldBase && !adoptedBase) s.heldWrite = heldBase.ambiguity;
            if (prepared[1] && (s.protectedMeta.removedVersions || []).indexOf(prepared[1]) >= 0)
              throw new Error("This recovery version was discarded in another window");
            if (!existing && s.ownCaptures.size && !completedTransfer)
              throw new Error("Capture recovery was removed in another window");
            if (completedTransfer) {
              current = regular.record && regular.record.active &&
                regular.record.active.projection === regular.proof.projection ? regular.record.active :
                { draft: regular.draft, images: [], textFiles: [], mine: [] };
              current = Object.assign({}, current, { draft: regular.draft });
            }
            var removedCapsules = new Set(s.protectedMeta.removedCapsules || []), currentKeys = new Set(mod.captureKeys(s.d));
            var deliveryImages = new Set();
            s.deliveries.forEach(function (m) {
              mod.captureKeys(m.back && m.back.inline || m.back).forEach(function (id) { currentKeys.add(id); });
              m.pics.forEach(function (p) { deliveryImages.add(p.id); });
            });
            s.ownCaptures.forEach(function (id) { if (!currentKeys.has(id)) removedCapsules.add(id); });
            if (completedTransfer) {
              var transferredKeys = new Set(mod.captureKeys(regular.draft));
              mod.captureKeys(s.ownBase).forEach(function (id) { if (!transferredKeys.has(id)) removedCapsules.add(id); });
            }
            s.removedForWrite = removedCapsules;
            var removedRefs = new Set(s.protectedMeta.removedRefs || []);
            var refs = new Set((s.d.refs || []).map(function (p) { return p.id || "ref:" + p.ref; }));
            s.ownRefs.forEach(function (id) { if (!refs.has(id)) removedRefs.add(id); });
            s.protectedMeta.removedCapsules = Array.from(removedCapsules).slice(-DRAFT_TOMBSTONES);
            s.protectedMeta.removedRefs = Array.from(removedRefs).slice(-DRAFT_TOMBSTONES);
            var missingImage = (s.d.lost || []).some(function (n) {
              if (s.images.some(function (p) { return p.n === n; })) return false;
              var r = (s.d.capsules || []).find(function (r) { return r.kind === "capture" && r.payload && r.payload.capture && r.payload.capture.image === n; });
              return !(r && (removedCapsules.has(r.key || r.id) || r.payload.captureImageId && (existing && existing.removed || []).indexOf(r.payload.captureImageId) >= 0));
            });
            var missingFiles = draftFilesIncomplete(s.d, s.savedTFiles);
            if (missingImage || missingFiles) throw new Error("Capture draft attachment bytes unavailable");
            s.ownSnapshot = captureBindDraft(s.ownSnapshot, s.images);
            s.d = captureBindDraft(s.d, s.images);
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
            // Match the regular transaction's lift before assigning slots.
            s.savedTFiles.forEach(function (p) { if (s.tombstoned.has(p.id)) deadImages.delete(p.id); });
            s.knownImages.forEach(function (_key, id) {
              if (!deliveryImages.has(id) && !s.images.concat(s.savedTFiles).some(function (p) { return p.id === id; })) deadImages.add(id);
            });
            [s.d, currentDraft, s.ownBase].forEach(function (version) {
              (version && version.capsules || []).forEach(function (r) {
                if (removedCapsules.has(r.key || r.id) && r.payload && r.payload.captureImageId) deadImages.add(r.payload.captureImageId);
              });
            });
            s.removedImagesForWrite = deadImages;
            s.deliveries.forEach(function (m) {
              if (m.claim || s.before.has(m.id) || !hasWindowCapture(m.back)) return;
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
            s.images.concat(s.d.refs || []).forEach(include);
            s.d = captureNumberDraft(s.d, captureNumbers, s.images);
            var base = s.ownBase && captureNumberDraft(s.ownBase, captureNumbers, []);
            currentDraft = currentDraft && captureNumberDraft(currentDraft, captureNumbers, current.images);
            var filePools = [false, true].map(function (binary) {
              var files = captureFilePool(s.protectedMeta, current, s.d, base, s.savedTFiles, deadImages, binary);
              s.d = files.number(s.d, s.savedTFiles);
              base = files.number(base, s.savedTFiles);
              currentDraft = files.number(currentDraft, current && current.textFiles);
              return files;
            });
            // All three versions must inhabit the same coordinate system.
            s.d = mod.removeCaptureVersions(s.d, Array.from(removedCapsules));
            base = base && mod.removeCaptureVersions(base, Array.from(removedCapsules));
            currentDraft = currentDraft && mod.removeCaptureVersions(currentDraft, Array.from(removedCapsules));
            var combined = current && captureDraftIdentity(currentDraft) !== captureDraftIdentity(base) ?
              mod.mergeCaptureDraft(currentDraft, s.d, base) : { draft: s.d, conflict: null };
            s.d = combined.draft;
            if (combined.conflict) {
              // Retain that version's own Blobs, never the incoming version's
              // equal-number image. Its ranges use the same normalized slots.
              var heldImages = (current.images || []).filter(function (p) { return pool.has(p.id); }).map(function (p) { return pool.get(p.id); });
              var heldActive = Object.assign({}, current, { draft: combined.conflict, images: heldImages,
                textFiles: filePools.flatMap(function (pool) { return pool.remote; }).filter(function (p) { return !p.ref; }) });
              return captureVersionKey(heldActive).then(function () {
                captureKeepVersion(s.protectedMeta, heldActive);
                finishCaptureMerge(true);
              });
            }
            finishCaptureMerge(false);
            function finishCaptureMerge(conflict) {
              var permitted = conflict ? new Set(s.images.map(function (p) { return p.id; })) : null;
              protectedImages = Array.from(pool.values()).filter(function (p) { return !p.ref && (!permitted || permitted.has(p.id)); });
              s.d.refs = (s.d.refs || []).concat(!conflict && currentDraft ? currentDraft.refs || [] : []).filter(function (p, i, all) {
                return pool.has(p.id || "ref:" + p.ref) && !!pool.get(p.id || "ref:" + p.ref).ref && all.findIndex(function (q) { return (q.id || "ref:" + q.ref) === (p.id || "ref:" + p.ref); }) === i;
              });
              // Associations whose IDs were tombstoned become image-removed;
              // neither a dangling number nor its stale PNG can reach send.
              s.d = captureBindDraft(s.d, protectedImages);
              s.d.lost = protectedImages.map(function (p) { return p.n; });
              var selected = filePools.flatMap(function (pool) { return conflict ? pool.local : pool.all; });
              projectDraftFiles(s.d, selected);
              var protectedTextFiles = selected.filter(function (p) { return !p.ref; });
              s.record = { base: s.previous, projection: draftProjection(s.d), draft: s.d, images: protectedImages, textFiles: protectedTextFiles,
                ambiguity: draftActiveAmbiguity,
                mine: protectedImages.map(function (p) { return p.id; }), textMine: protectedTextFiles.map(function (p) { return p.id; }) };
              if (s.heldWrite) {
                captureKeepVersion(s.protectedMeta, s.record, "protected", s.heldWrite);
                s.record = current || { draft: {}, images: [], textFiles: [], mine: [], textMine: [] };
                s.d = s.record.draft;
              }
            }
            if (completedTransfer && !hasWindowCapture(s.d) && !s.deliveries.length && !s.protectedMeta.held.length) {
              s.d.captureTransfer = regular.draft.captureTransfer;
              s.images = s.record.images;
              s.ownSnapshot = mod.removeCaptureVersions(s.ownSnapshot, Array.from(removedCapsules));
              s.savedTFiles = s.record.textFiles;
              s.ownSnapshot = captureBindDraft(s.ownSnapshot, s.images);
              s.ownSnapshot.captureTransfer = s.d.captureTransfer;
              s.ownSnapshot.lost = s.images.map(function (p) { return p.n; });
              s.protectedMeta = null; s.firstEntry = false; s.targetDB = s.regularDB;
              s.projection = draftProjection(s.d); s.mirror = Object.assign({}, s.d, { stamp: s.stamp });
              s.written = s.mirrorNow ? s.projection : draftProjection(s.mirror);
              return;
            }
            // User removal retains the PRE-exit version until a positively
            // correlated projection commits, even when that projection is empty.
            var removedLast = current && hasWindowCapture(current.draft) && !hasWindowCapture(s.d) && s.ownCaptures.size;
            s.acknowledge = !s.hasDraft && s.before.size > 0 && !s.deliveries.length && !s.protectedMeta.held.length;
            if (removedLast && !s.deliveries.length && !Object.keys(existing.deliveries || {}).length &&
                !regular.cancels.size && !regular.proof.deliveries.length && !s.protectedMeta.held.length && ctext && !s.acknowledge) {
              s.retiring = Object.assign({}, existing, { handoff: "retiring", transferId: s.stamp,
                stamp: s.stamp, transferOrigin: regular.proof });
              s.d = Object.assign({}, s.d, { captureTransfer: s.stamp });
              s.mirror = s.d; s.written = draftProjection(s.d); s.projection = s.written;
              s.record = Object.assign({}, s.record, { draft: s.d, projection: s.written });
              return captureHash(s.written).then(function (hash) {
                s.retiring.transferHash = hash; s.retiring.transferActive = s.record;
                // Ambiguous EXIT evidence concerns the outgoing text and time,
                // which may differ completely from the original entry autosave.
                s.retiring.transferProof = Object.assign({}, regular.proof, {
                  projection: s.written, hash: hash, text: s.d.text || "", at: Date.now()
                });
              });
            }
          });
          });
        });
      });
    });
  }
