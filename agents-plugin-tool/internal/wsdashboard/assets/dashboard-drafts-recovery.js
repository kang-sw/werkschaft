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
  function unloadActiveParts(active) {
    return { images: active && active.images || [], mine: active && Array.isArray(active.mine) ? new Set(active.mine) : null,
      textFiles: active && active.textFiles || [], textMine: active && Array.isArray(active.textMine) ? new Set(active.textMine) : null };
  }
  // Whether the row's active version, not the legacy draft, is what restores.
  // A stamped legacy draft is a new page's mirror, which may have landed
  // after a newer window's: between new pages the row decides. An older
  // page writes it without a stamp, and an edit it made shows as a
  // projection matching neither the row's base nor its projection.
  function draftUseActive(active, legacy, projection) {
    var stampedLegacy = !!(legacy && typeof legacy.stamp === "string") &&
      !(active && active.draft.captureTransfer && projection !== active.projection);
    return !!(active && (stampedLegacy || projection === active.base || projection === active.projection));
  }
  // Applies the entries of pages that are gone, while the editor is still
  // inert. One page at a time replays a row, against what is stored by then.
  // True when the editor is committed, so the boot save has nothing to do.
  async function replayUnloadJournal(row, live, boot) {
    pruneUnloadJournal(Date.now());
    function blocked() {
      return !live() || !ctext || draftDetached || draftExitHeld || draftRecoveryAction || draftCaptureReadFailed && draftCaptureObserved;
    }
    if (blocked() || !readUnloadJournal(row).length) return false;
    return captureLock("unload-replay:" + row, async function () {
      if (blocked()) return false;
      var stored = await captureLock(row, async function () {
        var regular = await captureReadRegular(row, draftDB, draftStore, false), db = null, record = null;
        try {
          db = await captureDatabase();
          record = db && await draftTransaction(false, null, row, db);
        } catch (error) {
          if (draftCaptureObserved) { draftCaptureReadFailed = true; throw error; }
        }
        return { regular: regular, record: record };
      });
      // A capture draft that appeared since this page read its row waits for
      // the next load, which starts from it.
      if (blocked() || !!stored.record !== draftCaptureProtected) return false;
      var parts = boot.parts, saved, synced = false;
      var active = (stored.record || stored.regular.record || {}).active || null;
      var receipts = new Set(draftCancelReceipts.concat(cancelReceipts(active && active.draft)));
      if (stored.record) saved = draftUnloadNormalized(active && active.draft);
      else {
        var legacy = stored.regular.draft, projection = stored.regular.proof.projection;
        var useActive = draftUseActive(active, legacy, projection);
        var prepared = useActive ? active.draft : legacy;
        cancelReceipts(legacy).forEach(function (id) { receipts.add(id); });
        saved = draftUnloadNormalized(prepared);
        if (saved !== boot.saved) {
          // Another window committed since this untouched editor was read.
          parts = unloadActiveParts(active);
          if (parts.images.some(function (p) { return !p.id; })) return false;
          parts.images.concat(parts.textFiles).forEach(function (p) { draftKnow(p.id); });
          unloadApplyReplacement(prepared || {}, parts);
          draftLegacy = projection;
          draftCommitted = active ? draftRecoveryKey(active, draftDeliveryState) : null;
          draftCancelReceipts = Array.from(receipts);
          draftCancelDeferred = prepared && prepared.cancelDeferred || "";
          draftCaptureBase = structuredClone(readDraft());
          draftUnloadBase = draftUnloadCommitted = hasWindowCapture(prepared) ? "" : saved;
          synced = true;
        }
      }
      for (var item of readUnloadJournal(row)) {
        var entry = item.entry, norm = draftUnloadNormalized(entry.draft), base = entry.base || "";
        if (receipts.has(entry.id)) { removeUnloadJournalKey(item.key, entry.id); continue; }
        if (await isUnloadPageLive(entry.pageId)) continue;
        if (blocked()) return synced;
        // The page may have cleared or rewritten its entry before it went.
        var latest = readUnloadEntryByKey(item.key);
        if (!latest || latest.id !== entry.id) continue;
        // A save in flight at unload may have landed since: check it before
        // the base, or a clear made over that save would look unchanged.
        var landed = !stored.record && Array.isArray(entry.inFlight) && entry.inFlight.indexOf(saved) >= 0;
        if (saved === norm || !landed && norm === base) { removeUnloadJournalKey(item.key, entry.id); continue; }
        if (landed || !stored.record && saved === base) unloadApplyReplacement(entry.draft, parts, saved);
        else if (!unloadMergeEntry(entry)) continue;
        // The receipt commits with the content, so a key that cannot be
        // removed never applies twice. A failed save leaves both to the retry,
        // and the entry in place. A new array: retiring compares identity.
        draftCancelReceipts = draftCancelReceipts.concat([entry.id]);
        draftLoaded = true;
        if (!await saveDraft()) {
          if (live()) draftUnsaved = true;
          return false;
        }
        receipts.add(entry.id);
        removeUnloadJournalKey(item.key, entry.id);
        if (!live()) return false;
        saved = draftUnloadNormalized(readDraft());
        // A later entry replaces what was just committed, not what boot read.
        var now = draftInputSnapshot(readDraft(), row);
        var ids = function (list) { return new Set(list.map(function (p) { return p.id; })); };
        parts = { images: now.images, mine: ids(now.images), textFiles: now.savedTFiles, textMine: ids(now.savedTFiles) };
        synced = true;
      }
      return synced;
    }).catch(function (error) {
      console.warn("[ws-draft] unload journal replay failed:", error);
      return false;
    });
  }
  function startDraftRecovery() {
    if (!draftStore) return;
    // A recovery a session swap overtook stops where it is: what it read is
    // the old session's, and the next session's boot runs its own.
    var row = rid, live = typeof sessionCurrent === "function" ? sessionCurrent() : function () { return true; };
    var legacy = null, store = draftStore, regularDB = null, unloadBoot = null, unloadSynced = false;
    draftCancelReceipts = [];
    draftCancelDeferred = "";
    draftCancelRetry = false;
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
      var useActive = draftUseActive(active, legacy, draftLegacy);
      var prepared = useActive ? active.draft : legacy;
      draftCancelDeferred = prepared && prepared.cancelDeferred || "";
      if (!ctext) {
        draftRetained = prepared && boardDraft(JSON.parse(JSON.stringify(prepared)));
        draftRetainedImages = active ? active.images : [];
        draftRetainedTextFiles = active && Array.isArray(active.textFiles) ? active.textFiles : [];
      }
      var activeTextFiles = active && Array.isArray(active.textFiles) ? active.textFiles : [];
      activeTextFiles.forEach(function (f) { draftKnow(f.id); });
      var preparedNorm = draftUnloadNormalized(prepared);
      draftUnloadBase = draftUnloadCommitted = draftCaptureProtected || draftCaptureRow || hasWindowCapture(prepared) ? "" : preparedNorm;
      unloadBoot = { saved: preparedNorm, parts: unloadActiveParts(active) };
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
        if (activeTextFiles.length) restoreDraftFiles({}, activeTextFiles, new Set(), attachmentMarkerNums(ctext.value, TEXT_MARKER));
        renderImgs();
      }
      var deliveries = ctext ? Object.values(record && record.deliveries || {}) : [];
      deliveries.forEach(function (m) {
        draftDeliveryState.set(m.id, m.state);
        // Moving a file into the outbox tombstones its active ID. Carry the
        // right to undo that removal across reload until an explicit return.
        (m.tfiles || []).forEach(function (p) {
          if (p.blob && removed.has(p.id)) draftTombstoned.add(p.id);
        });
      });
      restoreDeliveries(deliveries);
      if (record) draftCommitted = draftRecoveryKey(active || null, draftDeliveryState);
      draftCancelReceipts = Array.from(new Set(cancelReceipts(legacy).concat(cancelReceipts(active && active.draft))));
      if (ctext) {
        var editor = draftCaptureBase ? null : readDraft();
        if (editor) draftCaptureBase = structuredClone(editor);
        var cancels = readLocalCancels(row, loaded.cancels || new Map());
        // Keep even ordinary cold-start entries available for a later
        // clear or send. Flush once the session's draft is fully loaded.
        if (cancels.size) {
          var pending = pendingCancelRestores.get(row);
          if (!pending) pendingCancelRestores.set(row, pending = new Map());
          cancels.forEach(function (payload, id) { if (!pending.has(id)) pending.set(id, { payload: payload, saved: true }); });
          if (Array.from(cancels.values()).some(protectedCancelPayload)) return captureModule();
        }
        // With no stored or pending content, an untouched empty editor already
        // matches storage. Seed before the boot save, never after a user clear.
        if (!legacy && !active && !deliveries.length && !outbox.length && !draftCaptureRow &&
            !(draftCaptureReadFailed && draftCaptureObserved) && !pendingCancelRestores.has(row) &&
            !draftExitHeld && !draftActiveAmbiguity) {
          var d = editor || readDraft();
          if (WsRail.emptyDraft(d) && !d.selections.length && !d.capsules.length && !d.mentions.length && !imgs.length)
            draftCommittedContent = draftInputSnapshot(d, row).contentKey;
        }
      }
    }).then(function () {
      return unloadBoot && replayUnloadJournal(row, live, unloadBoot);
    }).then(function (synced) { unloadSynced = synced === true; }).finally(function () {
      if (!live()) return;
      draftLoaded = true;
      if (grid) grid.inert = false;
      if (!unloadSynced && !draftDetached && ctext && !draftCaptureRow && !(draftCaptureReadFailed && draftCaptureObserved) && !pendingCancelRestores.has(row)) saveDraft();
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
      return Object.assign({}, d, { boardIncarnation: boardIncarnation, text: text, capsules: ranges, selections: [], answers: {}, chips: [], bmentions: [], closeRequests: [], stagedActions: [] });
    }
    // An action needs the board it was staged on. A draft naming none has no claim.
    if (d && d.stagedActions && typeof d.boardIncarnation !== "string") return Object.assign({}, d, { stagedActions: [] });
    return d;
  }
  // Foreign attachments restore under fresh marker numbers.
  function restoreDraft(saved, recoveredImages, mine) {
    var textMine = arguments[4];
    var d = saved && Object.assign({}, boardDraft(saved));
    recoveredImages = recoveredImages || [];
    var recoveredTextFiles = Array.isArray(arguments[3]) ? arguments[3] : [];
    var stripLostTxt = typeof stripLostTextMarkers === "function" ? stripLostTextMarkers : function (t, m) { return { text: t, mentions: (m || []).slice() }; };
    var stripLostTxtCap = typeof stripLostTextCapsules === "function" ? stripLostTextCapsules : function (_t, r) { return r || []; };
    if (!d) return;
    // The editor now holds the restored draft, not this renderer's last commit.
    draftCommittedContent = null;
    var lossless = false;
    var savedText = typeof d.text === "string" ? d.text : "";
    restoring = true;
    var bound = function (p) { return !mine || mine.has(p.id); };
    try {
      var available = new Set(recoveredImages.filter(bound).map(function (p) { return p.n; }));
      var lost = (Array.isArray(d.lost) ? d.lost : []).filter(function (n) { return !available.has(n); });
      var lostTF = {
        text: (Array.isArray(d.lostTextFiles) ? d.lostTextFiles : []).filter(function (n) { return !draftHasFile(recoveredTextFiles, textMine, false, n); }),
        binary: (Array.isArray(d.lostBinFiles) ? d.lostBinFiles : []).filter(function (n) { return !draftHasFile(recoveredTextFiles, textMine, true, n); })
      };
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
      var staged = cchips && !stagedActions.length ? validStagedActions(d.stagedActions) : [];
      if (staged.length) {
        stagedActions = staged;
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
        var s = WsRail.stripMarkers(d.text, Array.isArray(d.mentions) ? d.mentions : [], lost, d.sel);
        var s2 = stripLostTxt(s.text, s.mentions, lostTF, s.sel);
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
        var selection = s2.sel || s.sel || d.sel;
        if (Array.isArray(selection)) { try { ctext.setSelectionRange(selection[0], selection[1]); } catch (e) { /* out of range */ } }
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
          var haveTxt = attachmentMarkerNums(ctext.value, TEXT_MARKER);
          (Array.isArray(d.textRefs) ? d.textRefs : []).forEach(function (r) {
            if (!r || !(r.n >= 1) || typeof r.body !== "string" || !haveTxt[r.n] || textRefs.some(function (x) { return x.n === r.n; })) return;
            textRefs.push({ n: r.n, body: r.body, bytes: utf8ByteLen(r.body), lines: countTextRefLines(r.body) });
            txtSeq = Math.max(txtSeq, r.n);
          });
          textRefs.sort(function (a, b) { return a.n - b.n; });
          if (typeof textFiles !== "undefined") restoreDraftFiles(d, recoveredTextFiles, textMine, haveTxt);
        }
        renderImgs();
      }
      if (live && d.tab === "board") setTab("board");
      if (lost.length) noteWarn(wsT("js.draft.imgslost", lost.length));
      if (lostTF.text.length) noteWarn(wsT("js.draft.textfileslost", lostTF.text.length));
      if (lostTF.binary.length) noteWarn(wsT("js.draft.binfileslost", lostTF.binary.length));
      lossless = !lost.length && !lostTF.text.length && !lostTF.binary.length;
    } finally {
      restoring = false;
    }
    draftSeedRestored(saved, lossless);
  }
  // A restore that put the stored draft back whole leaves the editor at
  // committed content: its untouched re-save is no unsaved change. Any
  // stripping, renumbering, merge with typed input, board reset or held
  // version shows as a serialized difference, and the seed stays empty.
  function draftSeedRestored(saved, lossless) {
    if (!lossless || draftExitHeld || draftActiveAmbiguity || draftCaptureRow && captureHeldItems(draftCaptureRow).length) return;
    if (boardDraft(saved) !== saved) return;
    var editor = draftInputSnapshot(readDraft(), rid);
    var stored = draftInputSnapshot(Object.assign({}, saved), rid);
    if (editor.contentKey === stored.contentKey) draftCommittedContent = editor.contentKey;
  }
  if (draftStore) {
    ["input", "change", "click", "toggle"].forEach(function (t) { doc.addEventListener(t, queueDraft, true); });
    acquireUnloadLiveLock();
    window.addEventListener("pagehide", function () { persistCancelRestores(true); saveDraft(); writeUnloadJournal(); releaseUnloadLiveLock(); });
    window.addEventListener("pageshow", function (e) { if (e.persisted) acquireUnloadLiveLock(); });
    doc.addEventListener("visibilitychange", function () { if (doc.hidden) { saveDraft(); writeUnloadJournal(); } });
    window.addEventListener("beforeunload", WsRail.leaveGuard(function () {
      persistCancelRestores(true); saveDraft(); writeUnloadJournal();
      if (draftDetached || !draftUnsaved) return false;
      if (draftExitHeld) return true;
      // Only an in-flight re-save of exactly the last cleanly committed content is exempt.
      return !(draftWrite && draftWriteContent !== null && draftWriteContent === draftCommittedContent);
    }));
  }
  async function persistForWindowClose() {
    await draftReady;
    return (await saveDraft()) && !draftUnsaved;
  }
  if (framed) {
    // The shell drops or navigates this frame right after the call.
    window.wsSaveSessionDraft = function () { var saved = saveDraft(); writeUnloadJournal(); return saved; };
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
      clearOwnUnloadJournal(rid);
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

