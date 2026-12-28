  function draftCommitFinishDeliveryMoves(s) {
    if (!s.regularDeliveryMoves.size || s.firstEntry) return Promise.resolve();
    return draftTransaction(true, function (value) {
      if (!value) return undefined;
      if (value.stamp !== s.regularRead.proof.stamp) throw new Error("Regular delivery ownership changed");
      var merged = Object.assign({}, value.deliveries), changed = false;
      s.regularDeliveryMoves.forEach(function (delivery, id) {
        if (!merged[id]) return;
        if (JSON.stringify(merged[id]) !== JSON.stringify(delivery)) throw new Error("Regular delivery changed");
        delete merged[id]; changed = true;
      });
      if (!changed) return undefined;
      return !value.active && !Object.keys(merged).length && !(value.removed || []).length ? null :
        Object.assign({}, value, { deliveries: merged, stamp: nextDeliveryID() });
    }, s.row, s.regularDB);
  }
  function draftCommitFinishStore(s) {
    if (!s.protectedMeta) {
      if (!s.mirrorNow && !s.regularUnchanged && !s.superseded && !s.pass.full) draftCommitMirrorRegular(s, s.mirror, s.written);
      return Promise.resolve();
    }
    if (s.retiring) {
      // updateRecord committed the single retiring mark with the PRE-exit
      // version intact. No regular write is allowed until its origin still
      // matches, including absence, deliveries, journals and the exact text.
      return captureRetireTransaction(s.row, s.retiring, s.captureDB, function () {
        return captureReadRegular(s.row, s.regularDB, s.store).then(function (latest) {
          if (latest.proof.projection !== null || latest.record && latest.record.active ||
              latest.cancels.size || latest.proof.deliveries.length ||
              !captureSameProof(latest.proof, s.regularRead.proof)) throw new Error("Capture transfer origin changed");
          return draftTransaction(true, function (value) {
            if (JSON.stringify(value) !== JSON.stringify(s.regularRead.record) ||
                draftProjection(s.store.load(s.row)) !== s.regularRead.proof.projection)
              throw new Error("Capture transfer origin changed");
            return Object.assign({}, value, { active: s.record, stamp: s.stamp });
          }, s.row, s.regularDB);
        }).then(function () {
          if (draftProjection(s.store.load(s.row)) !== s.regularRead.proof.projection)
            throw new Error("Capture transfer projection changed");
          if (s.store.save(s.row, s.d) === false) throw new Error("Capture transfer mirror failed");
          return captureReadRegular(s.row, s.regularDB, s.store);
        }).then(function (latest) {
          if (!captureTransferComplete(s.retiring, latest)) throw new Error("Capture transfer changed");
        });
      }, s.written, s.store, s.regularDB).then(function () {
        if (s.live()) draftLegacy = draftProjection(s.store.load(s.row));
        captureBroadcast(s.row);
      }).catch(function () {
        // A racing legacy edit, delete or partial commit is never retried by
        // overwriting it. Keep both complete protected versions held; the
        // regular snapshot remains separate with explicit recovery controls.
        return captureReadRegular(s.row, s.regularDB, s.store).then(function (latest) {
          return captureHoldSnapshot(s.retiring, latest, "held").then(function (held) {
            held.record.stamp = nextDeliveryID();
            return draftTransaction(true, function (value) {
              if (!value || value.stamp !== s.stamp || value.transferId !== s.stamp ||
                  draftProjection(s.store.load(s.row)) !== latest.proof.projection)
                throw new Error("Capture transfer recovery changed");
              return held.record;
            }, s.row, s.captureDB);
          });
        }).then(function (held) {
          s.writtenProtected = held;
          if (s.live()) { draftExitHeld = true; draftActiveAmbiguity = held.transferProof || held.supersedes; }
          captureBroadcast(s.row);
        });
      });
    }
    return draftTransaction(false, null, s.row, s.captureDB, true).then(function (parts) {
      var latest = parts[0];
      if (!latest || latest.stamp !== s.stamp) { s.superseded = true; return; }
      if (s.acknowledge && !latest.active && !(latest.held || []).length && !parts[1].size && !s.regularRead.cancels.size &&
          !Object.keys(latest.deliveries || {}).length &&
          !(latest.removedDeliveries || []).some(function (id) { return s.regularRead.record && s.regularRead.record.deliveries && s.regularRead.record.deliveries[id]; })) {
        return draftTransaction(true, function (value) { return value && value.stamp === s.stamp ? null : undefined; }, s.row, s.captureDB);
      }
      if (latest.handoff !== "pending") return;
      return captureFinishEntry(s.row, latest, s.regularDB, s.store, s.captureDB).then(function (done) {
        s.writtenProtected = done;
      });
    }).then(function () { return draftCommitFinishDeliveryMoves(s); }).then(function () {
      captureBroadcast(s.row);
      if (s.live()) draftLegacy = draftProjection(s.store.load(s.row));
    });
  }
  function draftCommitUpdateRecord(s, existing) {
    if (s.protectedMeta && (existing && existing.stamp || null) !== s.protectedBefore)
      throw new Error("Capture recovery changed during merge");
    var sources = s.protectedMeta && s.regularRead.record && s.regularRead.record.deliveries || {};
    var gone = new Set(existing && existing.removedDeliveries || []);
    var imported = s.firstEntry ? Object.assign({}, sources) : {};
    if (s.protectedMeta && !s.firstEntry) s.before.forEach(function (state, id) {
      if (!sources[id]) return;
      var claim = s.deliveries.some(function (m) { return m.claim === id; });
      if (gone.has(id) || !s.states.has(id) || s.states.get(id) !== state || claim) {
        s.regularDeliveryMoves.set(id, sources[id]);
        if (!gone.has(id)) imported[id] = sources[id];
      }
    });
    var merged = Object.assign(imported, existing && existing.deliveries);
    gone.forEach(function (id) { delete merged[id]; });
    var claims = new Set(s.deliveries.map(function (m) { return m.claim; }));
    s.before.forEach(function (state, id) {
      // A resend consumes its old unknown delivery in the claim below.
      // Keep it until then so this transaction can validate ownership.
      if (!s.states.has(id) && !claims.has(id) && merged[id] && merged[id].state === state) {
        delete merged[id];
        if (s.protectedMeta && sources[id]) gone.add(id);
      }
    });
    s.deliveries.forEach(function (m) {
      if (m.claim) {
        var claimed = merged[m.id];
        // A pending clear may fail after our claim already committed. Only
        // this exact winner may retry the same ID, never mint another one.
        if (!(claimed && claimed.claim === m.claim && claimed.entryID === m.entryID)) {
          if (!merged[m.claim] || merged[m.claim].state !== "unknown") {
            s.conflicts.push(m.id); s.states.delete(m.id); return;
          }
          delete merged[m.claim];
          if (s.protectedMeta && sources[m.claim]) gone.add(m.claim);
        }
        s.consumedClaims.set(m.id, m.claim);
      }
      var previous = s.before.get(m.id), durable = merged[m.id];
      if (s.protectedMeta && !s.firstEntry && !durable && !gone.has(m.id) && sources[m.id] &&
          m.state === previous && sources[m.id].state === previous) return;
      // Observing an entry does not confer authority to recreate it after
      // a peer consumed it. This applies to unknown as well as queued.
      if (previous !== undefined && (!durable || durable.state !== previous) &&
          !(m.claim && s.consumedClaims.has(m.id))) {
        s.conflicts.push(m.id); s.states.delete(m.id); return;
      }
      if (m.state === previous && durable && durable.entryID === m.entryID) return;
      merged[m.id] = m;
    });
    s.pass = draftCommitMergeImages(s, existing || s.firstEntry && s.regularRead.record, null, null);
    if (s.protectedMeta) {
      if (gone.size > DRAFT_TOMBSTONES) throw new Error("Too many delivery recovery decisions");
      s.protectedMeta.removedDeliveries = Array.from(gone);
      var removedImages = new Set(s.pass.removed.concat(Array.from(s.removedImagesForWrite)));
      // Capsule tombstones also own the old image ID, even when the stale
      // writer never loaded the Blob and so cannot infer its deletion.
      (s.protectedMeta.removedCapsules || []).forEach(function (id) {
        (existing && existing.active && existing.active.draft.capsules || []).forEach(function (r) {
          if ((r.key || r.id) === id && r.payload && r.payload.captureImageId) removedImages.add(r.payload.captureImageId);
        });
      });
      s.record.images = s.record.images.filter(function (p) { return !removedImages.has(p.id); });
      s.record.draft = captureBindDraft(s.record.draft, s.record.images);
      s.record.draft.lost = s.record.images.map(function (p) { return p.n; });
      s.record.mine = s.record.images.map(function (p) { return p.id; });
      s.record.textFiles = s.record.textFiles.filter(function (p) { return !removedImages.has(p.id); });
      s.record.textMine = s.record.textFiles.map(function (p) { return p.id; });
      var fileRefs = draftFileRefs(s.record.draft);
      projectDraftFiles(s.record.draft, s.record.textFiles.concat(fileRefs));
      s.record.projection = draftProjection(s.record.draft);
      var refCount = (s.record.draft.refs || []).length + fileRefs.length;
      if (s.record.images.length + s.record.textFiles.length + refCount > IMG_MAX) throw new Error("Merged capture attachments exceed limit");
      s.pass.active = WsRail.emptyDraft(Object.assign({}, s.record.draft, { open: {}, tab: "" })) &&
        !s.record.images.length && !s.record.textFiles.length ? null : s.record;
      s.pass.removed = Array.from(removedImages).slice(-DRAFT_TOMBSTONES);
      s.pass.loose = [];
      // The final canonical set above, including refs and text files, is
      // authoritative; legacy's foreign-image estimate may count duplicates.
      s.pass.full = false;
    }
    if (s.retiring) return Object.assign({}, s.retiring, { stamp: s.stamp });
    if (!s.pass.active && !Object.keys(merged).length && !s.pass.removed.length &&
        !(s.protectedMeta && (s.protectedMeta.held && s.protectedMeta.held.length || gone.size))) return null;
    // stamp marks this write: a second pass applies only to the row as
    // this one left it (an older page's write drops the field).
    var result = Object.assign({}, s.protectedMeta || {}, { active: s.pass.active, deliveries: merged, removed: s.pass.removed, stamp: s.stamp });
    if (s.protectedMeta) s.writtenProtected = result;
    return result;
  }
  // Normalizes d in place into the draft a write stores, with the parts it
  // carries. inputKey is the write's identity; contentKey also drops the
  // caret, which is never content. restoreDraft seeds through this same
  // serializer, so a restored editor and its re-save compare equal.
  function draftInputSnapshot(d, row) {
    delete d.stamp;
    delete d.cancelReceipts;
    if (draftCancelReceipts.length) d.cancelReceipts = draftCancelReceipts;
    // Receipts retire after the prefix is durable. Keep the next ID with
    // that draft so a cold boot can distinguish a suffix from a new return.
    if (pendingCancelRestores.has(row) && draftCancelDeferred) d.cancelDeferred = draftCancelDeferred;
    var images = ctext ? imgs.filter(function (p) { return !p.ref && p.blob; }).map(savedImage) : draftRetainedImages;
    var savedTFiles = ctext && typeof textFiles !== "undefined" ? savedDraftFiles() : draftRetainedTextFiles;
    var deliveries = outbox.filter(function (m) { return !m.acked && !m.recoveryConflict; }).map(function (m) {
      var body = Object.assign({}, m.body);
      delete body.images;
      delete body.textFiles;
      delete body.files;
      return { entryID: m.id, id: m.recoveryID, state: m.recoveryState === "queued" ? "queued" : "unknown",
        claim: m.recoveryClaim || null, body: body, back: m.back, pics: m.pics.map(savedImage), tfiles: (m.tfiles || []).map(savedTextFile) };
    });
    var desktop = hasWindowCapture(d) || deliveries.some(function (m) { return hasWindowCapture(m.back) || hasWindowCapture(m.body); });
    var inputDraft = Object.assign({}, d);
    // Protected caret motion has no recovery content change. Regular drafts
    // keep persisting selection so their historical caret restore is intact.
    if (desktop || draftCaptureProtected) delete inputDraft.sel;
    var sel = inputDraft.sel;
    delete inputDraft.sel;
    var parts = [images.map(function (p) { return [p.id, p.n, p.name, p.blob && p.blob.size]; }),
      savedTFiles.map(function (p) { return [p.id, p.binary, p.n, p.bytes]; }), deliveries];
    // Serialize the draft once (both keys are in-memory only): the input key
    // is the content key plus the caret. JSON output never holds a raw
    // newline, so the separator keeps the pair unambiguous.
    var contentKey = JSON.stringify([row, inputDraft].concat(parts));
    return { images: images, savedTFiles: savedTFiles, deliveries: deliveries, desktop: desktop,
      inputKey: contentKey + "\n" + JSON.stringify(sel), contentKey: contentKey };
  }
  function commitDraft(d) {
    clearTimeout(draftTimer);
    draftTimer = null;
    var row = rid, live = typeof sessionCurrent === "function" ? sessionCurrent() : function () { return true; };
    var previous = draftLegacy;
    var input = draftInputSnapshot(d, row);
    var projection = draftProjection(d);
    var stamp = Date.now().toString(36) + "-" + Math.random().toString(36).slice(2);
    var images = input.images, savedTFiles = input.savedTFiles, deliveries = input.deliveries, desktop = input.desktop;
    var inputKey = input.inputKey, contentKey = input.contentKey;
    // This page's unload entry goes at once when this commit outdates it (or
    // must not be there); an equal one stays until the content is durable.
    var unloadNorm = draftUnloadNormalized(d), unloadKey = unloadJournalKey(row, draftPageID), unloadToken = {};
    var ownUnload = readUnloadEntryByKey(unloadKey);
    if (ownUnload && (unloadCaptureState(desktop, row) || draftUnloadNormalized(ownUnload.draft) !== unloadNorm ||
        inputKey === draftInputKey && !draftWrite && !draftUnsaved && unloadNorm === draftUnloadCommitted)) removeUnloadJournalKey(unloadKey);
    if (inputKey === draftInputKey && !draftWrite) return Promise.resolve(!draftUnsaved);
    if (draftWrite) {
      if (inputKey === draftWriteKey) return draftWrite;
      // Newer content waits behind this write; it no longer settles the editor.
      if (contentKey !== draftWriteContent) draftWriteContent = null;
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
    }) || draftFilesIncomplete(d, savedTFiles);
    var hasDraft = !WsRail.emptyDraft(Object.assign({}, d, { open: {}, tab: "" }));
    var rich = false, key = null;
    var states = new Map(deliveries.map(function (m) { return [m.id, m.state]; }));
    var clean = draftRecoveryKey(null, new Map());
    draftUnsaved = true;
    var before = draftDeliveryState, committedBefore = draftCommitted;
    var knownImages = new Map(draftKnownImages), tombstoned = new Set(draftTombstoned);
    draftDeliveryState = states;
    var ownSnapshot = structuredClone(d);
    // sourceDraft retains this initial snapshot when helpers replace ownSnapshot.
    var s = {
      d: d, row: row, live: live, previous: previous, projection: projection, stamp: stamp,
      images: images, savedTFiles: savedTFiles, deliveries: deliveries, desktop: desktop,
      mirrorNow: mirrorNow, textSaved: textSaved, mirror: mirror, written: written, hasDraft: hasDraft,
      record: null, regularUnchanged: false, states: states, before: before, conflicts: [], pass: null,
      knownImages: knownImages, tombstoned: tombstoned,
      targetDB: draftDB, regularDB: draftDB, captureDB: null, protectedMeta: null, regularRead: null,
      store: draftStore, ownBase: draftCaptureBase, ownCaptures: new Set(draftCaptureKnown),
      ownRefs: new Set(draftCaptureRefs), ownSnapshot: ownSnapshot, sourceDraft: ownSnapshot,
      removedForWrite: new Set(), removedImagesForWrite: new Set(), retiring: null, acknowledge: false,
      heldWrite: null, writtenProtected: null, protectedBefore: null, firstEntry: false, uncertainExit: false,
      consumedClaims: new Map(), regularDeliveryMoves: new Map(), superseded: false
    };
    // What the journal may remember as saved: never capture or protected
    // content, and the editor's own version once a capture was removed.
    function settledUnloadNorm() {
      return (s.protectedMeta && !s.retiring || hasWindowCapture(s.ownSnapshot)) ? "" : draftUnloadNormalized(s.ownSnapshot);
    }
    function unloadSettled(settledNorm) {
      var done = readUnloadEntryByKey(unloadKey);
      if (done && (s.protectedMeta || draftUnloadNormalized(done.draft) === unloadNorm ||
          (settledNorm && draftUnloadNormalized(done.draft) === settledNorm))) removeUnloadJournalKey(unloadKey);
    }
    // A capture commit keeps the journal gated until it settles, even after
    // the editor no longer holds the capture.
    var unloadFlight = { norm: unloadNorm, capture: !!(desktop || draftCaptureProtected || draftCaptureRow) };
    draftUnloadInFlight.set(unloadToken, unloadFlight);
    // A session swap since leaves the write its own row and nothing else:
    // the tombstones and state it would settle are the next session's.
    var write = captureLock(s.row, function () {
      // Legacy recovery deliberately commits before waiting on image hashes;
      // its second pass reconciles ID-less images. Only protected payloads
      // need their digests ready before storing immutable attachment keys.
      var parts = s.desktop || draftCaptureProtected ? s.images.concat(s.savedTFiles, s.deliveries.flatMap(function (m) { return m.pics.concat(m.tfiles); })) : [];
      return Promise.all(parts.map(captureImageDigest)).then(function () { return draftCommitPrepareStore(s); }).then(function () {
        if (s.protectedMeta) unloadFlight.capture = true;
        if (!s.protectedMeta) return;
        var prepared = [];
        captureMapParts({ active: s.record, deliveries: Object.fromEntries(s.deliveries.map(function (m) { return [m.id, m]; })) }, function (p) { prepared.push(p); return p; });
        return Promise.all(prepared.map(captureImageDigest));
      }).then(function () {
        if (!s.protectedMeta) {
          // Plain text belongs only in the legacy projection when that save
          // succeeds. Decide recovery work after the protected-row gate and
          // the mirror attempt, including cleanup of a previous rich row.
          if (s.mirrorNow) draftCommitMirrorRegular(s, s.d, s.projection);
          rich = !!(s.images.length || s.savedTFiles.length || s.deliveries.length || s.mirrorNow && !s.textSaved && s.hasDraft);
          // Only this draft's mine IDs answer its markers on restore;
          // another window's images come back loose.
          s.record = rich ? {
            base: s.previous, projection: s.written, draft: s.d, images: s.images, textFiles: s.savedTFiles,
            textMine: s.savedTFiles.map(function (f) { return f.id; }),
            mine: s.images.map(function (p) { return p.id; })
          } : null;
        }
        key = draftRecoveryKey(s.record, s.states) + (s.deliveries.length ? JSON.stringify(s.deliveries.map(function (m) { return m.entryID; })) : "");
        if (!s.targetDB) {
          if (s.desktop || s.protectedMeta || rich) throw new Error("Draft recovery unavailable");
          s.pass = { full: false, loose: [], lift: [], bury: [] };
          return null;
        }
        if (!s.protectedMeta && (key === committedBefore || key === clean && committedBefore === null)) {
          s.regularUnchanged = true;
          s.pass = { full: false, loose: [], lift: [], bury: [] };
          return null;
        }
        return (s.firstEntry ? captureReadRegular(s.row, s.regularDB, s.store).then(function (latest) {
          if (!captureSameProof(s.regularRead.proof, latest.proof)) throw new Error("Capture source changed");
        }) : Promise.resolve()).then(function () {
          return draftTransaction(true, function (existing) { return draftCommitUpdateRecord(s, existing); }, s.row, s.targetDB, false, s.firstEntry ? s.regularRead.cancels : null);
        });
      }).then(function () {
      if (!s.live()) return s.pass;
      if (s.protectedMeta) draftCaptureObserved = true;
      draftCommitSettleTombstones(s.pass);
      if (s.retiring || !s.pass.loose.length) return s.pass;
      return Promise.all([Promise.all(s.pass.loose.map(draftContentKey)), Promise.all(s.images.concat(s.savedTFiles).map(draftContentKey))]).then(function (keys) {
        var second = null;
        return draftTransaction(true, function (existing) {
          if (!existing || existing.stamp !== s.stamp) { s.superseded = true; return undefined; }
          if (!keys[0].some(Boolean)) return undefined;
          second = draftCommitMergeImages(s, existing, keys[0], keys[1]);
          return Object.assign({}, existing, { active: second.active, removed: second.removed });
        }, s.row, s.targetDB).then(function () {
          if (!second || !s.live()) return s.pass;
          draftCommitSettleTombstones(second);
          return second;
        });
      });
      }).then(function (merge) {
        return draftCommitFinishStore(s).then(function () { return merge; });
      });
    }).then(function (merge) {
      draftUnloadInFlight.delete(unloadToken);
      // Overtaken by a swap, the committed row still gets its mirror (under
      // row), and nothing of the next session's changes.
      if (!s.live()) {
        if (!merge.full && !s.superseded && !s.uncertainExit && (s.protectedMeta || s.textSaved || rich)) unloadSettled(settledUnloadNorm());
        return !merge.full;
      }
      if (draftWrite !== write) return true;
      draftWrite = null; draftWriteContent = null;
      s.consumedClaims.forEach(function (claim, id) {
        var delivery = outbox.find(function (m) { return m.recoveryID === id; });
        if (delivery && delivery.recoveryClaim === claim) {
          delete delivery.recoveryClaim;
          delivery.recoveryClaimed = true;
        }
      });
      s.conflicts.forEach(function (id) {
        var delivery = outbox.find(function (m) { return m.recoveryID === id; });
        if (delivery) delivery.recoveryConflict = true;
      });
      if (merge.full) { draftUnsaved = true; draftCommittedContent = null; return false; }
      s.deliveries.forEach(function (dm) {
        var delivery = outbox.find(function (m) { return m.recoveryID === dm.id; });
        if (delivery && s.conflicts.indexOf(dm.id) < 0) delivery.recoveryCommitted = true;
      });
      draftCommitted = key;
      draftInputKey = inputKey;
      draftCaptureProtected = !!(s.protectedMeta && !s.retiring);
      // Apply only shared removals to a still-matching editor input. Foreign
      // text stays in the shared row; later edits compare against this tab's
      // own baseline. This also prevents a stale PNG being staged for send.
      if (ctext && draftCaptureModule && (s.removedForWrite.size || s.removedImagesForWrite.size) &&
          (readDraft().text || "") === (s.sourceDraft.text || "") &&
          JSON.stringify(readDraft().capsules) === JSON.stringify(s.sourceDraft.capsules)) {
        var localBefore = readDraft();
        var local = draftCaptureModule.removeCaptureVersions(localBefore, Array.from(s.removedForWrite));
        var gone = new Set(Array.from(s.removedImagesForWrite));
        imgs.slice().forEach(function (p) { if (gone.has(p.id)) { dropImg(p); release(p); } });
        local = captureBindDraft(local, imgs);
        if (local.text !== localBefore.text || JSON.stringify(local.capsules) !== JSON.stringify(localBefore.capsules)) {
          restoring = true; holdSync = true;
          try { ctext.value = local.text || ""; ctext.wsc.restore(local.capsules || []); renderImgs(); }
          finally { holdSync = false; restoring = false; }
          s.ownSnapshot = local;
          draftInputKey = null;
        }
      }
      // This renderer has seen its input, not foreign text merged into the
      // shared row. Reusing that unseen row as its next base loses edits.
      draftCaptureBase = s.ownSnapshot;
      if (s.uncertainExit) { draftExitHeld = true; draftActiveAmbiguity = s.heldWrite; }
      if (s.writtenProtected && !s.superseded) captureShowHeld(s.writtenProtected, s.row, s.live);
      if (s.protectedMeta) {
        draftCaptureKnown = new Set(draftCaptureModule.captureKeys(s.ownSnapshot));
        draftCaptureRefs = new Set((s.ownSnapshot.refs || []).map(function (p) { return p.id || "ref:" + p.ref; }));
      }
      // A superseded save's mirror would only be outranked by the row.
      if (draftExitHeld) { draftInputKey = null; draftUnsaved = true; draftCommittedContent = null; return false; }
      draftUnsaved = !s.protectedMeta && missingBlob || !s.protectedMeta && !s.superseded && !s.textSaved && !rich && s.hasDraft;
      // Another window's stamp overtook the row: this content may not be its own.
      draftCommittedContent = draftUnsaved || s.superseded ? null : contentKey;
      if (!draftUnsaved && !s.superseded) {
        var settledNorm = settledUnloadNorm();
        draftUnloadBase = draftUnloadCommitted = settledNorm;
        unloadSettled(settledNorm);
      }
      return !draftUnsaved;
    }, function () {
      draftUnloadInFlight.delete(unloadToken);
      if (draftWrite === write && s.live()) {
        draftWrite = null; draftWriteContent = null;
        draftDeliveryState = s.before;
        draftUnsaved = true;
        draftCommittedContent = null;
        if (s.desktop || s.protectedMeta) noteWarn(wsT("js.delivery.savefailed"));
      }
      return false;
    });
    draftWrite = write;
    draftWriteKey = inputKey;
    draftWriteContent = contentKey;
    return write;
  }
  // An entry that neither equals nor follows the saved draft joins it: its
  // draft becomes a returned message (sendMessageNow's back) that restoreHeld
  // puts ahead of the editor's own. False means the composer has no room.
  function unloadMergeEntry(entry) {
    var d = boardDraft(JSON.parse(JSON.stringify(entry.draft))), at = entry.at || Date.now();
    var lost = d.lost || [], lostFiles = { text: d.lostTextFiles || [], binary: d.lostBinFiles || [] };
    function filled(list) { return Array.isArray(list) && list.length > 0; }
    // Pasted bytes are not in the journal; their markers would name nothing.
    function clean(text, ranges) {
      var out = WsRail.stripMarkers(text || "", [], lost).text, kept = ranges || [];
      if (lost.length && window.WsCapsules) kept = window.WsCapsules.stripMarkers(text || "", kept, lost).ranges;
      if (typeof stripLostTextMarkers !== "function") return { text: out, ranges: kept };
      return { text: stripLostTextMarkers(out, [], lostFiles).text, ranges: stripLostTextCapsules(out, kept, lostFiles) };
    }
    var body = clean(d.text, d.capsules), notes = [], others = {};
    var selections = (d.selections || []).map(function (s) {
      return Object.assign({}, s, { images: (s.images || []).filter(function (n) { return lost.indexOf(n) < 0; }) });
    });
    Object.keys(d.answers || {}).forEach(function (key) {
      var a = Object.assign({}, d.answers[key]);
      if (a.note) {
        var note = clean(a.note, a.capsules);
        a.note = note.text;
        if (a.capsules) a.capsules = note.ranges;
      }
      if (key.indexOf("t:") !== 0) { others[key] = a; return; }
      var topic = key.slice(2);
      if (a.note) notes.push({ key: "topic:" + topic, kind: "topic", topic: topic, boardTopic: topic, id: "", note: a.note, voiceInput: !!a.voiceInput });
    });
    function refs(list) { return (list || []).filter(function (p) { return p && p.ref; }); }
    var images = refs(d.refs), inline = body.ranges.length || selections.length;
    var back = {
      text: filled(d.textRefs) && typeof serializeTextRefs === "function" ? serializeTextRefs(body.text, d.textRefs) : body.text,
      inline: inline ? { text: body.text, capsules: body.ranges, selections: selections } : null,
      chips: (d.chips || []).map(function (c) { return c.note ? Object.assign({}, c, { note: clean(c.note).text }) : c; }),
      noteEntries: notes, closeRequests: d.closeRequests || [],
      stagedActions: d.stagedActions || [], boardIncarnation: d.boardIncarnation, voiceInput: !!d.voiceInput,
      mentions: d.bmentions || [], picks: d.wpicks || [], consoles: d.wconsoles || [],
      images: images.map(function (p) { return p.ref; }), nums: images.map(function (p) { return p.n; }),
      textFiles: refs(d.textFiles), binFiles: refs(d.binFiles), sentAt: at, fromOutbox: true
    };
    var list = [back];
    // restoreHeld takes these three only from a message without inline
    // content, and nothing but the command from a message that has one.
    if (inline && (filled(back.mentions) || filled(back.picks) || filled(back.consoles)))
      list.push({ mentions: back.mentions, picks: back.picks, consoles: back.consoles, sentAt: at, fromOutbox: true });
    if (d.cmd && d.cmd.name) {
      if (!back.text && !inline && !Object.keys(back).some(function (key) { return filled(back[key]); })) list = [];
      list.push({ command: d.cmd, sentAt: at, fromOutbox: true });
    }
    if (restoreHeld(list, false) === false) return false;
    // Item and panel answers have no place in a returned message. Those the
    // editor has no answer for go on the board; other notes stay as text.
    var current = readDraft().answers || {}, absent = {}, stray = [];
    function keep(key, held) {
      var note = (others[key].note || "").trim();
      if (note && !(held[key] && (held[key].note || "").indexOf(note) >= 0)) stray.push("[" + key + "] " + note);
    }
    Object.keys(others).forEach(function (key) { if (current[key]) keep(key, current); else absent[key] = others[key]; });
    if (Object.keys(absent).length) {
      boardBoxes().forEach(function (box) { writeAnswers(box, absent); });
      if (window.wbForm) window.wbForm();
      if (cchips) { syncChips(); renderChips(); }
      current = readDraft().answers || {};
      Object.keys(absent).forEach(function (key) { keep(key, current); });
    }
    if (stray.length) {
      var ranges = inlineEditor() ? inlineEditor().snapshot() : null;
      ctext.value += (ctext.value ? "\n\n" : "") + stray.join("\n");
      if (ranges) inlineEditor().restore(ranges);
      grow();
    }
    if (lost.length) noteWarn(wsT("js.draft.imgslost", lost.length));
    if (lostFiles.text.length) noteWarn(wsT("js.draft.textfileslost", lostFiles.text.length));
    if (lostFiles.binary.length) noteWarn(wsT("js.draft.binfileslost", lostFiles.binary.length));
    return true;
  }
